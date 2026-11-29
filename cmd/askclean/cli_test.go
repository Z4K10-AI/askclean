package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Z4K10-AI/askclean/internal/core"
	"github.com/Z4K10-AI/askclean/internal/dupes"
	"github.com/Z4K10-AI/askclean/internal/fsutil"
	"github.com/Z4K10-AI/askclean/internal/move"
	"github.com/Z4K10-AI/askclean/internal/protect"
	"github.com/Z4K10-AI/askclean/internal/rules"
	"github.com/Z4K10-AI/askclean/internal/scan"
	"github.com/Z4K10-AI/askclean/internal/ui"
)

func TestParseArgsFlagsInEitherPosition(t *testing.T) {
	cases := []struct {
		args []string
		cmd  string
		rest []string
		dry  bool
		perm bool
	}{
		{nil, "review", nil, false, false},
		{[]string{"--dry-run"}, "review", nil, true, false},
		{[]string{"review", "--dry-run"}, "review", nil, true, false},
		{[]string{"--dry-run", "review"}, "review", nil, true, false},
		{[]string{"-dry-run", "--permanent"}, "review", nil, true, true},
		{[]string{"scan", "/x", "--dry-run"}, "scan", []string{"/x"}, true, false},
		{[]string{"scan", "--dry-run", "/x"}, "scan", []string{"/x"}, true, false},
		{[]string{"--permanent", "dupes", "/a", "/b"}, "dupes", []string{"/a", "/b"}, false, true},
		{[]string{"move", "/a", "--dry-run", "/b"}, "move", []string{"/a", "/b"}, true, false},
		{[]string{"protect", "add", "/a"}, "protect", []string{"add", "/a"}, false, false},
		{[]string{"PROTECT", "LIST"}, "protect", []string{"list"}, false, false},
		{[]string{"scan", "--", "-weird-folder"}, "scan", []string{"-weird-folder"}, false, false},
		{[]string{"-h"}, "help", nil, false, false},
		{[]string{"scan", "--help"}, "help", nil, false, false},
		{[]string{"help"}, "help", nil, false, false},
		{[]string{"version"}, "version", nil, false, false},
		{[]string{"rules", "--no-color"}, "rules", nil, false, false},
	}
	for _, c := range cases {
		got, err := parseArgs(c.args)
		if err != nil {
			t.Errorf("parseArgs(%q): %v", c.args, err)
			continue
		}
		if got.cmd != c.cmd || strings.Join(got.args, "|") != strings.Join(c.rest, "|") ||
			got.opt.DryRun != c.dry || got.opt.Permanent != c.perm {
			t.Errorf("parseArgs(%q) = %s %q dry=%v perm=%v", c.args, got.cmd, got.args, got.opt.DryRun, got.opt.Permanent)
		}
	}
}

func TestParseArgsValues(t *testing.T) {
	c, err := parseArgs([]string{"--min-size", "500MB", "scan", "--path", "/a", "--path=/b", "--depth", "3", "--no-color"})
	if err != nil {
		t.Fatal(err)
	}
	if c.opt.MinSize != 500_000_000 || strings.Join(c.opt.Paths, ",") != "/a,/b" || c.opt.Depth != 3 || !c.noColor {
		t.Errorf("parsed %+v noColor=%v", c.opt, c.noColor)
	}
	c, err = parseArgs([]string{"--depth=0"})
	if err != nil || c.opt.Depth >= 0 {
		t.Errorf("--depth 0 should turn the project search off: %+v %v", c.opt, err)
	}
}

func TestParseArgsUsageErrors(t *testing.T) {
	for _, args := range [][]string{
		{"frobnicate"},
		{"--frob"},
		{"--min-size"},
		{"--min-size", "lots"},
		{"--min-size", "-5MB"},
		{"--min-size", "0"},
		{"--depth", "-1"},
		{"--depth", "x"},
		{"--path", ""},
		{"review", "extra"},
		{"scan", "/a", "/b"},
		{"dupes"},
		{"move", "/a"},
		{"move", "/a", "/b", "/c"},
		{"protect"},
		{"protect", "list", "x"},
		{"protect", "add"},
		{"protect", "zap", "/x"},
		{"version", "x"},
		{"rules", "x"},
	} {
		if _, err := parseArgs(args); err == nil {
			t.Errorf("parseArgs(%q) accepted", args)
		} else {
			var ue *usageError
			if !errors.As(err, &ue) {
				t.Errorf("parseArgs(%q): %T is not a usage error", args, err)
			}
		}
	}
}

func TestParseSize(t *testing.T) {
	ok := map[string]int64{
		"500MB":   500_000_000,
		"500mb":   500_000_000,
		"1GB":     1_000_000_000,
		"1G":      1_000_000_000,
		"2.5G":    2_500_000_000,
		"2.5 GB":  2_500_000_000,
		"100":     100,
		"100B":    100,
		"1_000":   1000,
		"750k":    750_000,
		"1kB":     1000,
		"1TB":     1_000_000_000_000,
		"1GiB":    1 << 30,
		"1.5MiB":  1572864,
		" 42 mb ": 42_000_000,
	}
	for in, want := range ok {
		got, err := parseSize(in)
		if err != nil || got != want {
			t.Errorf("parseSize(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"", "MB", "abc", "1XB", "-1", "0", "0.0000001", "1e3", "1.2.3GB", "99999999999TB"} {
		if _, err := parseSize(in); err == nil {
			t.Errorf("parseSize(%q) accepted", in)
		}
	}
}

func runCLI(t *testing.T, stdin string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errb bytes.Buffer
	code = run(args, strings.NewReader(stdin), &out, &errb)
	return code, out.String(), errb.String()
}

func TestVersion(t *testing.T) {
	defer func(v, c, d string, bv func() string) { version, commit, date, buildVersion = v, c, d, bv }(version, commit, date, buildVersion)
	buildVersion = func() string { return "" }
	version, commit, date = "dev", "", ""
	if code, out, _ := runCLI(t, "", "version"); code != 0 || out != "askclean dev\n" {
		t.Errorf("version = %d %q", code, out)
	}
	version, commit, date = "1.2.3", "abc1234", "2026-11-27T10:00:00Z"
	if code, out, _ := runCLI(t, "", "version"); code != 0 || out != "askclean 1.2.3 (abc1234, 2026-11-27T10:00:00Z)\n" {
		t.Errorf("version = %d %q", code, out)
	}
	version, commit, date = "dev", "", ""
	buildVersion = func() string { return "v0.4.0" }
	if _, out, _ := runCLI(t, "", "--no-color", "version"); out != "askclean 0.4.0\n" {
		t.Errorf("go install version = %q", out)
	}
}

func TestPseudoVersionsAreNotShown(t *testing.T) {
	for _, v := range []string{"v0.0.0-20261127120000-abcdef123456", "v1.2.4-0.20261127120000-abcdef123456", "v1.2.3+dirty"} {
		if !strings.Contains(v, "+") && !pseudoVersion.MatchString(v) {
			t.Errorf("%s not recognised as a development build", v)
		}
	}
	if pseudoVersion.MatchString("v1.2.3") {
		t.Error("a release tag looks like a pseudo-version")
	}
}

func TestHelp(t *testing.T) {
	for _, args := range [][]string{{"help"}, {"-h"}, {"--help"}, {"scan", "-h"}} {
		code, out, errOut := runCLI(t, "", args...)
		if code != 0 || errOut != "" {
			t.Errorf("%q: code %d, stderr %q", args, code, errOut)
		}
		first, _, _ := strings.Cut(out, "\n")
		if first != "askclean never deletes anything without asking you first." {
			t.Errorf("%q: first line = %q", args, first)
		}
		for _, want := range []string{"askclean scan", "askclean dupes", "askclean move", "askclean protect", "askclean rules",
			"--dry-run", "--permanent", "--min-size", "--path", "--depth", "--no-color", "[d] delete", "[j] jump", "Exit codes"} {
			if !strings.Contains(out, want) {
				t.Errorf("help lacks %q", want)
			}
		}
		for i, l := range strings.Split(out, "\n") {
			if len([]rune(l)) > 80 {
				t.Errorf("help line %d is wider than 80 columns: %q", i+1, l)
			}
		}
	}
}

func TestUsageErrorsExitTwo(t *testing.T) {
	for _, args := range [][]string{{"frobnicate"}, {"--nope"}, {"move", "/only-one"}, {"--min-size", "huge"}} {
		code, out, errOut := runCLI(t, "", args...)
		if code != exitUsage {
			t.Errorf("%q: exit %d, want %d", args, code, exitUsage)
		}
		if out != "" || !strings.Contains(errOut, "askclean help") {
			t.Errorf("%q: stdout %q stderr %q", args, out, errOut)
		}
	}
	if code, _, errOut := runCLI(t, "", "frobnicate"); code != 2 || !strings.Contains(errOut, `unknown command "frobnicate"`) {
		t.Errorf("unknown command: %d %q", code, errOut)
	}
}

func TestExitCodes(t *testing.T) {
	var discard bytes.Buffer
	cases := []struct {
		err  error
		want int
	}{
		{nil, 0},
		{errors.New("boom"), 1},
		{ui.ErrInterrupted, 130},
		{&ui.UsageError{Msg: "x"}, 2},
		{&usageError{msg: "x"}, 2},
	}
	for _, c := range cases {
		if got := exitCode(c.err, &discard); got != c.want {
			t.Errorf("exitCode(%v) = %d, want %d", c.err, got, c.want)
		}
	}
}

// fakeEnv is a complete environment on a fake home in t.TempDir(): it
// records actions instead of doing them and never reads real settings.
type recorder struct{ calls []string }

func (r *recorder) Trash(p string) (string, error) {
	r.calls = append(r.calls, "trash "+p)
	return "/fake", nil
}
func (r *recorder) Remove(p string) error { r.calls = append(r.calls, "remove "+p); return nil }
func (r *recorder) PutBack(where, original string) error {
	r.calls = append(r.calls, "putback "+where)
	return nil
}
func (r *recorder) NeedsArchive(src, dst string) (bool, string) {
	r.calls = append(r.calls, "needsarchive "+src)
	return false, ""
}
func (r *recorder) Copy(ctx context.Context, src, dst string, opt move.Options) (move.Result, error) {
	r.calls = append(r.calls, "copy "+src)
	return move.Result{Source: src, Dest: filepath.Join(dst, filepath.Base(src)), Verified: true}, nil
}

func useFakeEnv(t *testing.T) (*recorder, string, string) {
	t.Helper()
	root := t.TempDir()
	home := filepath.Join(root, "home")
	cfg := filepath.Join(root, "config", "askclean")
	cache := filepath.Join(home, "Library", "Caches", "Big")
	os.MkdirAll(cache, 0o755)
	os.WriteFile(filepath.Join(cache, "x"), []byte("x"), 0o644)
	rec := &recorder{}
	old := newEnv
	t.Cleanup(func() { newEnv = old })
	newEnv = func(stdin io.Reader, stdout io.Writer, noColor bool) *ui.Env {
		return &ui.Env{
			Term:        ui.NewPlainTerm(stdout, 100),
			In:          ui.NewInput(stdin),
			Home:        home,
			ConfigDir:   cfg,
			GOOS:        "linux",
			LoadProtect: func() (ui.Protector, error) { return protect.LoadFrom(filepath.Join(cfg, "protected.txt")) },
			ProtectFile: filepath.Join(cfg, "protected.txt"),
			Actions:     rec,
			Scan: ui.Scanners{
				Detect: func(ctx context.Context, opt rules.Options) ([]core.Item, error) {
					return []core.Item{{Key: "big", Title: "Big cache", Paths: []string{cache}, Size: 2e9,
						Category: core.CatCache, Risk: core.RiskSafe, Regenerates: core.RegenYes, Recommend: core.RecDelete,
						What: "A cache."}}, nil
				},
				Unknown: func(ctx context.Context, roots []string, known []core.Item, min int64, p func(string)) ([]core.Item, error) {
					return nil, nil
				},
				Largest: scan.Largest,
				Dupes:   dupes.Find,
				DirSize: fsutil.DirSize,
			},
			FreeSpace:  func(string) (fsutil.DiskSpace, error) { return fsutil.DiskSpace{Total: 100e9, Free: 10e9}, nil },
			SameVolume: func(a, b string) (bool, error) { return false, nil },
			Open:       func(string) error { return nil },
			HowToEmpty: func() string { return "empty it" },
			Now:        time.Now,
		}
	}
	return rec, cache, cfg
}

func TestRunReviewEndToEnd(t *testing.T) {
	t.Run("dry run in either position changes nothing", func(t *testing.T) {
		for _, args := range [][]string{{"--dry-run"}, {"review", "--dry-run"}} {
			rec, _, cfg := useFakeEnv(t)
			code, out, errOut := runCLI(t, "d\nyes\n", args...)
			if code != 0 || errOut != "" {
				t.Fatalf("%q: exit %d, stderr %q", args, code, errOut)
			}
			if len(rec.calls) != 0 {
				t.Fatalf("%q: dry run acted: %v", args, rec.calls)
			}
			if !strings.Contains(out, "DRY RUN") {
				t.Errorf("%q: no DRY RUN label:\n%s", args, out)
			}
			if _, err := os.Stat(filepath.Join(cfg, "history.log")); err == nil {
				t.Errorf("%q: dry run wrote history", args)
			}
		}
	})
	t.Run("yes trashes", func(t *testing.T) {
		rec, cache, _ := useFakeEnv(t)
		if code, out, _ := runCLI(t, "d\nyes\n"); code != 0 || strings.Join(rec.calls, "|") != "trash "+cache {
			t.Fatalf("exit %d calls %v\n%s", code, rec.calls, out)
		}
	})
	t.Run("permanent needs permanently", func(t *testing.T) {
		rec, cache, _ := useFakeEnv(t)
		if code, _, _ := runCLI(t, "d\nyes\n", "--permanent"); code != 0 || len(rec.calls) != 0 {
			t.Fatalf("exit %d calls %v", code, rec.calls)
		}
		if code, _, _ := runCLI(t, "d\npermanently\n", "review", "--permanent"); code != 0 || strings.Join(rec.calls, "|") != "remove "+cache {
			t.Fatalf("exit %d calls %v", code, rec.calls)
		}
	})
	t.Run("EOF changes nothing", func(t *testing.T) {
		rec, _, _ := useFakeEnv(t)
		if code, _, _ := runCLI(t, ""); code != 0 || len(rec.calls) != 0 {
			t.Fatalf("exit %d calls %v", code, rec.calls)
		}
	})
	t.Run("other commands", func(t *testing.T) {
		rec, _, cfg := useFakeEnv(t)
		for _, args := range [][]string{{"scan"}, {"rules"}, {"protect", "list"}, {"protect", "add", "/tmp/x", "--dry-run"}} {
			if code, _, errOut := runCLI(t, "", args...); code != 0 {
				t.Errorf("%q: exit %d: %s", args, code, errOut)
			}
		}
		if _, err := os.Stat(filepath.Join(cfg, "protected.txt")); err == nil {
			t.Error("protect add --dry-run changed the list")
		}
		if len(rec.calls) != 0 {
			t.Fatalf("acted: %v", rec.calls)
		}
		if code, _, errOut := runCLI(t, "", "scan", "/does/not/exist"); code != 1 || !strings.Contains(errOut, "askclean:") {
			t.Errorf("scan of a missing folder: exit %d %q", code, errOut)
		}
	})
}
