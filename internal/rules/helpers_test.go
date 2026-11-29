package rules

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Z4K10-AI/askclean/internal/core"
	"github.com/Z4K10-AI/askclean/internal/fsutil"
)

// fakeEnv isolates a test from the real computer: every environment
// variable the catalog refers to is cleared, absolute patterns (such as
// /var/cache/apt) are pointed at an empty fake system root, and a fresh
// fake home folder is returned. Tests using it must not run in parallel.
func fakeEnv(t *testing.T) string {
	t.Helper()
	for _, name := range catalogVars() {
		t.Setenv(name, "")
	}
	old := sysRoot
	sysRoot = t.TempDir()
	t.Cleanup(func() { sysRoot = old })
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return home
}

// catalogVars lists every variable name used by a pattern or a default.
func catalogVars() []string {
	set := map[string]bool{"XDG_DOWNLOAD_DIR": true}
	for name := range envFallbacks {
		set[name] = true
	}
	for _, r := range allRules() {
		for _, p := range r.Paths {
			head, _, _ := strings.Cut(p, "/")
			if n, ok := varName(head); ok {
				set[n] = true
			}
		}
	}
	var out []string
	for n := range set {
		out = append(out, n)
	}
	return out
}

// write creates a file with size bytes of non-zero data (so it really
// takes space on disk), creating parent folders as needed. path uses "/".
func write(t *testing.T, path string, size int) string {
	t.Helper()
	path = filepath.FromSlash(path)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, bytes.Repeat([]byte{'x'}, size), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func mkdir(t *testing.T, path string) string {
	t.Helper()
	path = filepath.FromSlash(path)
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}
}

func allocated(t *testing.T, path string) int64 {
	t.Helper()
	si, err := fsutil.DirSize(context.Background(), path, fsutil.SizeOptions{OneFileSystem: true})
	if err != nil {
		t.Fatal(err)
	}
	return si.Allocated
}

// detectAll runs the detector with every size shown and no project search
// unless the options ask for one.
func detectAll(t *testing.T, opt Options, catalog []Rule, projects []ProjectRule) []core.Item {
	t.Helper()
	if opt.MinSize == 0 {
		opt.MinSize = -1
	}
	items, err := detectWith(context.Background(), opt, catalog, projects)
	if err != nil {
		t.Fatal(err)
	}
	checkItems(t, items)
	return items
}

// checkItems asserts the properties every Detect result must have.
func checkItems(t *testing.T, items []core.Item) {
	t.Helper()
	keys := map[string]bool{}
	var all []string
	for i, it := range items {
		if i > 0 && items[i-1].Size < it.Size {
			t.Errorf("not sorted by size: %q (%d) before %q (%d)", items[i-1].Title, items[i-1].Size, it.Title, it.Size)
		}
		if len(it.Paths) == 0 {
			t.Errorf("%q has no paths", it.Title)
			continue
		}
		if want := it.RuleID + "|" + it.Paths[0]; it.Key != want {
			t.Errorf("Key = %q, want %q", it.Key, want)
		}
		if keys[it.Key] {
			t.Errorf("duplicate key %q", it.Key)
		}
		keys[it.Key] = true
		if it.Title == "" || it.What == "" || it.Effect == "" || it.Reason == "" {
			t.Errorf("%q is missing text", it.Key)
		}
		if it.Size < 0 && !it.AdviceOnly {
			t.Errorf("%q has unknown size but is not advice-only", it.Key)
		}
		for _, p := range it.Paths {
			if !filepath.IsAbs(p) {
				t.Errorf("%q: path %q is not absolute", it.Key, p)
			}
			if li, err := os.Lstat(p); err != nil || isLink(li.Mode()) {
				t.Errorf("%q: path %q is missing or a link", it.Key, p)
			}
			all = append(all, p)
		}
	}
	for i, a := range all {
		for j, b := range all {
			if i != j && fsutil.IsWithin(a, b) {
				t.Errorf("path %q reported twice or inside %q", a, b)
			}
		}
	}
}

// byRule indexes items by rule ID.
func byRule(items []core.Item) map[string][]core.Item {
	m := map[string][]core.Item{}
	for _, it := range items {
		m[it.RuleID] = append(m[it.RuleID], it)
	}
	return m
}

// one returns the only item of a rule, failing the test otherwise.
func one(t *testing.T, items []core.Item, ruleID string) core.Item {
	t.Helper()
	got := byRule(items)[ruleID]
	if len(got) != 1 {
		var ids []string
		for _, it := range items {
			ids = append(ids, it.RuleID+" "+it.Title)
		}
		t.Fatalf("want exactly one %s item, got %d; all items:\n%s", ruleID, len(got), strings.Join(ids, "\n"))
	}
	return got[0]
}

func titles(items []core.Item) []string {
	var out []string
	for _, it := range items {
		out = append(out, it.Title)
	}
	return out
}

func hasPath(items []core.Item, path string) bool {
	for _, it := range items {
		for _, p := range it.Paths {
			if fsutil.SamePath(p, path) {
				return true
			}
		}
	}
	return false
}

// modTimesOnly makes Rule.MinAge look at modification times only, which
// tests can set (Windows creation times cannot be set with os.Chtimes).
func modTimesOnly(t *testing.T) {
	t.Helper()
	old := changedAt
	changedAt = func(fi fs.FileInfo) time.Time { return fi.ModTime() }
	t.Cleanup(func() { changedAt = old })
}

// oldTimes dates every given path, and everything inside it, 30 days back.
func oldTimes(t *testing.T, paths ...string) {
	t.Helper()
	then := time.Now().Add(-30 * 24 * time.Hour)
	for _, p := range paths {
		err := filepath.WalkDir(filepath.FromSlash(p), func(q string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			return os.Chtimes(q, then, then)
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
