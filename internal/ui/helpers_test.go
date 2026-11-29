package ui

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Z4K10-AI/askclean/internal/core"
	"github.com/Z4K10-AI/askclean/internal/dupes"
	"github.com/Z4K10-AI/askclean/internal/fsutil"
	"github.com/Z4K10-AI/askclean/internal/move"
	"github.com/Z4K10-AI/askclean/internal/rules"
	"github.com/Z4K10-AI/askclean/internal/scan"
)

// fakeActions records every call and changes nothing on disk, except that
// Copy creates an empty copy folder in the (temporary) destination.
type fakeActions struct {
	mu        sync.Mutex
	calls     []string
	trashErr  func(path string) error
	removeErr func(path string) error
	onTrash   func(path string)
	archive   bool
	archWhy   string
	copyFn    func(ctx context.Context, src, dest string, opt move.Options) (move.Result, error)
}

func (f *fakeActions) record(s string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, s)
}

func (f *fakeActions) Calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func (f *fakeActions) count(prefix string) int {
	n := 0
	for _, c := range f.Calls() {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

func (f *fakeActions) Trash(p string) (string, error) {
	f.record("trash " + p)
	if f.onTrash != nil {
		f.onTrash(p)
	}
	if f.trashErr != nil {
		if err := f.trashErr(p); err != nil {
			return "", err
		}
	}
	return "/fake/Trash/" + filepath.Base(p), nil
}

func (f *fakeActions) PutBack(where, original string) error {
	f.record("putback " + where + " -> " + original)
	return nil
}

func (f *fakeActions) Remove(p string) error {
	f.record("remove " + p)
	if f.removeErr != nil {
		return f.removeErr(p)
	}
	return nil
}

func (f *fakeActions) NeedsArchive(src, dst string) (bool, string) {
	f.record("needsarchive " + src)
	return f.archive, f.archWhy
}

func (f *fakeActions) Copy(ctx context.Context, src, dst string, opt move.Options) (move.Result, error) {
	f.record("copy " + src)
	if f.copyFn != nil {
		return f.copyFn(ctx, src, dst, opt)
	}
	if opt.OnPhase != nil {
		opt.OnPhase(move.PhaseCopy)
		opt.OnPhase(move.PhaseVerify)
	}
	// Like the real Copy, leave a finished copy at Dest (dst is always a
	// t.TempDir() in the tests): askclean checks it is still there before
	// deleting the original.
	dest := filepath.Join(dst, filepath.Base(src))
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return move.Result{}, err
	}
	return move.Result{Source: src, Dest: dest, Files: 3, Bytes: 3000, Verified: true}, nil
}

// fakeProtector blocks the given paths (is, inside or contains).
type fakeProtector struct{ blocked map[string]string }

func (f fakeProtector) Check(p string) (bool, string) {
	for k, why := range f.blocked {
		if fsutil.IsWithin(p, k) || fsutil.IsWithin(k, p) {
			return true, why
		}
	}
	return false, ""
}

func (f fakeProtector) Apply(items []core.Item) []core.Item {
	out := append([]core.Item(nil), items...)
	for i := range out {
		for _, p := range out[i].Paths {
			if b, why := f.Check(p); b {
				out[i].Protected, out[i].ProtectedBy = true, why
				break
			}
		}
	}
	return out
}

func (f fakeProtector) Problems() []string { return nil }

// scriptReader hands out one answer per Read and can run a hook right
// before a given answer is read (to change the disk between review and act).
type scriptReader struct {
	lines []string
	hooks map[int]func()
	i     int
}

func (r *scriptReader) Read(p []byte) (int, error) {
	if r.i >= len(r.lines) {
		return 0, io.EOF
	}
	if h := r.hooks[r.i]; h != nil {
		h()
	}
	s := r.lines[r.i] + "\n"
	r.i++
	return copy(p, s), nil
}

type tenv struct {
	t       *testing.T
	env     *Env
	out     *bytes.Buffer
	act     *fakeActions
	prot    fakeProtector
	home    string
	cfg     string
	known   []core.Item
	unknown []core.Item
	free    int64
	opened  []string
	same    func(a, b string) (bool, error)
}

// newTenv builds an environment on a fake home folder in t.TempDir():
// nothing here can touch real files, the real Trash or real settings.
func newTenv(t *testing.T, input io.Reader, width int) *tenv {
	t.Helper()
	root := t.TempDir()
	te := &tenv{
		t:    t,
		out:  &bytes.Buffer{},
		act:  &fakeActions{},
		prot: fakeProtector{blocked: map[string]string{}},
		home: filepath.Join(root, "home"),
		cfg:  filepath.Join(root, "config", "askclean"),
		free: 30_000_000_000,
	}
	if err := os.MkdirAll(te.home, 0o755); err != nil {
		t.Fatal(err)
	}
	te.same = func(a, b string) (bool, error) { return false, nil }
	te.env = &Env{
		Term:        NewPlainTerm(te.out, width),
		In:          NewInput(input),
		Home:        te.home,
		ConfigDir:   te.cfg,
		GOOS:        "darwin",
		LoadProtect: func() (Protector, error) { return te.prot, nil },
		ProtectFile: filepath.Join(te.cfg, "protected.txt"),
		Actions:     te.act,
		Scan: Scanners{
			Detect: func(ctx context.Context, opt rules.Options) ([]core.Item, error) {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				return append([]core.Item(nil), te.known...), nil
			},
			Unknown: func(ctx context.Context, roots []string, known []core.Item, minSize int64, progress func(string)) ([]core.Item, error) {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				return append([]core.Item(nil), te.unknown...), nil
			},
			Largest: scan.Largest,
			Dupes:   dupes.Find,
			DirSize: fsutil.DirSize,
		},
		FreeSpace: func(string) (fsutil.DiskSpace, error) {
			return fsutil.DiskSpace{Total: 500_000_000_000, Free: te.free}, nil
		},
		SameVolume: func(a, b string) (bool, error) { return te.same(a, b) },
		Open:       func(p string) error { te.opened = append(te.opened, p); return nil },
		HowToEmpty: func() string { return "empty it in the test" },
		Now:        func() time.Time { return time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC) },
	}
	return te
}

// dir makes a folder (with one small file) under the fake home.
func (te *tenv) dir(rel string) string {
	te.t.Helper()
	p := filepath.Join(te.home, filepath.FromSlash(rel))
	if err := os.MkdirAll(p, 0o755); err != nil {
		te.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p, "data.bin"), []byte("some bytes"), 0o644); err != nil {
		te.t.Fatal(err)
	}
	return p
}

func item(key, title string, size int64, paths ...string) core.Item {
	return core.Item{
		Key: key, Title: title, Paths: paths, Size: size,
		RuleID: key, Category: core.CatCache, Risk: core.RiskSafe, Regenerates: core.RegenYes,
		Recommend: core.RecDelete, What: "A cache.", Effect: "It is rebuilt.", Reason: "It is only a cache.",
	}
}

func (te *tenv) review(opt Options) error {
	return Review(context.Background(), te.env, opt)
}

func (te *tenv) output() string { return te.out.String() }

func lines(s string) []string { return strings.Split(strings.TrimRight(s, "\n"), "\n") }

// checkWidth fails if any printed line is wider than w columns.
func checkWidth(t *testing.T, out string, w int) {
	t.Helper()
	for i, l := range lines(out) {
		if got := width(l); got > w {
			t.Errorf("line %d is %d columns wide (max %d): %q", i+1, got, w, l)
		}
	}
}

func input(s string) io.Reader { return strings.NewReader(s) }

func diskSpace(total, free int64) fsutil.DiskSpace { return fsutil.DiskSpace{Total: total, Free: free} }

func asUsage(err error, target **UsageError) bool { return errors.As(err, target) }

// flat joins wrapped lines, so tests can look for whole sentences.
func flat(s string) string { return strings.Join(strings.Fields(s), " ") }
