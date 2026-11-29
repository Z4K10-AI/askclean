package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// dupesTenv makes three identical files (and one different one) under the
// fake home.
func dupesTenv(t *testing.T) (*tenv, string, []string) {
	te := newTenv(t, nil, 100)
	root := filepath.Join(te.home, "Pictures")
	content := []byte(strings.Repeat("same picture bytes ", 200))
	var paths []string
	for _, rel := range []string{"a.jpg", "sub/b.jpg", "sub/deeper/c.jpg"} {
		p := filepath.Join(root, filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, content, 0o644); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	os.WriteFile(filepath.Join(root, "other.jpg"), []byte(strings.Repeat("different ", 380)), 0o644)
	return te, root, paths
}

func (te *tenv) dupes(opt Options, root string, script []string, hooks map[int]func()) error {
	te.env.In = NewInput(&scriptReader{lines: script, hooks: hooks})
	if opt.MinSize == 0 {
		opt.MinSize = 1
	}
	return Dupes(context.Background(), te.env, opt, []string{root})
}

func TestDupesKeepsChosenCopyAndTrashesTheOthers(t *testing.T) {
	te, root, paths := dupesTenv(t)
	if err := te.dupes(Options{}, root, []string{"2", "yes"}, nil); err != nil {
		t.Fatal(err)
	}
	want := []string{"trash " + paths[0], "trash " + paths[2]}
	if got := te.act.Calls(); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("calls = %v, want %v", got, want)
	}
	out := te.output()
	for _, want := range []string{"(suggested to keep)", "keep: " + filepath.FromSlash("~/Pictures/sub/b.jpg"), "Type yes to go ahead", "Total: 2 copies"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	checkWidth(t, out, 100)
	if _, err := os.Stat(filepath.Join(te.cfg, historyFile)); err != nil {
		t.Errorf("no history written: %v", err)
	}
}

func TestDupesNothingWithoutYes(t *testing.T) {
	for name, script := range map[string][]string{
		"y":            {"1", "y"},
		"empty":        {"1", ""},
		"EOF at yes":   {"1"},
		"EOF in group": {},
		"keep all":     {"a", "yes"},
		"skip":         {"s", "yes"},
		"quit":         {"q", "yes"},
	} {
		t.Run(name, func(t *testing.T) {
			te, root, _ := dupesTenv(t)
			if err := te.dupes(Options{}, root, script, nil); err != nil {
				t.Fatal(err)
			}
			if c := te.act.Calls(); len(c) != 0 {
				t.Fatalf("acted: %v", c)
			}
		})
	}
}

func TestDupesDryRun(t *testing.T) {
	te, root, _ := dupesTenv(t)
	if err := te.dupes(Options{DryRun: true}, root, []string{"1", "yes"}, nil); err != nil {
		t.Fatal(err)
	}
	if c := te.act.Calls(); len(c) != 0 {
		t.Fatalf("dry run acted: %v", c)
	}
	if _, err := os.Stat(filepath.Join(te.cfg, historyFile)); err == nil {
		t.Error("dry run wrote history")
	}
	if !strings.Contains(te.output(), "DRY RUN") {
		t.Errorf("no DRY RUN label:\n%s", te.output())
	}
}

func TestDupesRecheckBeforeDeleting(t *testing.T) {
	t.Run("extra copy changed", func(t *testing.T) {
		te, root, paths := dupesTenv(t)
		hooks := map[int]func(){1: func() {
			b := []byte(strings.Repeat("same picture bytes ", 200))
			b[10] = 'X' // same size, different content
			os.WriteFile(paths[2], b, 0o644)
		}}
		if err := te.dupes(Options{}, root, []string{"1", "yes"}, hooks); err != nil {
			t.Fatal(err)
		}
		if got := te.act.Calls(); len(got) != 1 || got[0] != "trash "+paths[1] {
			t.Fatalf("calls = %v, want only the unchanged copy", got)
		}
		if !strings.Contains(te.output(), "no longer identical") {
			t.Errorf("no warning:\n%s", te.output())
		}
	})
	t.Run("kept copy gone", func(t *testing.T) {
		te, root, paths := dupesTenv(t)
		hooks := map[int]func(){1: func() { os.Remove(paths[0]) }}
		if err := te.dupes(Options{}, root, []string{"1", "yes"}, hooks); err != nil {
			t.Fatal(err)
		}
		if c := te.act.Calls(); len(c) != 0 {
			t.Fatalf("deleted copies although the kept one is gone: %v", c)
		}
		if !strings.Contains(te.output(), "the copy you keep") {
			t.Errorf("no warning:\n%s", te.output())
		}
	})
	t.Run("extra copy replaced by the kept file", func(t *testing.T) {
		te, root, paths := dupesTenv(t)
		hooks := map[int]func(){1: func() {
			os.Remove(paths[2])
			if err := os.Link(paths[0], paths[2]); err != nil {
				t.Skipf("hard links not available here: %v", err)
			}
		}}
		if err := te.dupes(Options{}, root, []string{"1", "yes"}, hooks); err != nil {
			t.Fatal(err)
		}
		if got := te.act.Calls(); len(got) != 1 || got[0] != "trash "+paths[1] {
			t.Fatalf("calls = %v, want only the copy that is a separate file", got)
		}
		if !strings.Contains(te.output(), "replaced since you reviewed it") {
			t.Errorf("no warning:\n%s", te.output())
		}
	})
}

func TestDupesShowsCautionForSyncedCopy(t *testing.T) {
	te := newTenv(t, nil, 100)
	content := []byte(strings.Repeat("same picture bytes ", 200))
	for _, rel := range []string{"Pictures/a.jpg", "Dropbox/a.jpg"} {
		p := filepath.Join(te.home, filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, content, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := te.dupes(Options{}, te.home, []string{"1", "no"}, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(te.output(), "It is in Dropbox, so deleting it also deletes it from Dropbox online") {
		t.Errorf("no caution for the Dropbox copy:\n%s", te.output())
	}
}

func TestDupesProtectedCopyIsNeverDeleted(t *testing.T) {
	te, root, paths := dupesTenv(t)
	te.prot.blocked[filepath.Dir(paths[2])] = "on your protected list (test)"
	if err := te.dupes(Options{}, root, []string{"1", "yes"}, nil); err != nil {
		t.Fatal(err)
	}
	if got := te.act.Calls(); len(got) != 1 || got[0] != "trash "+paths[1] {
		t.Fatalf("calls = %v, want only the unprotected extra copy", got)
	}
}

func TestDupesPermanentNeedsTheWord(t *testing.T) {
	te, root, _ := dupesTenv(t)
	if err := te.dupes(Options{Permanent: true}, root, []string{"1", "yes"}, nil); err != nil {
		t.Fatal(err)
	}
	if c := te.act.Calls(); len(c) != 0 {
		t.Fatalf("yes was enough with --permanent: %v", c)
	}
	te, root, _ = dupesTenv(t)
	if err := te.dupes(Options{Permanent: true}, root, []string{"1", "permanently"}, nil); err != nil {
		t.Fatal(err)
	}
	if te.act.count("remove ") != 2 || te.act.count("trash ") != 0 {
		t.Fatalf("calls = %v", te.act.Calls())
	}
}

func TestDupesNeedsAFolder(t *testing.T) {
	te := newTenv(t, input(""), 100)
	var ue *UsageError
	err := Dupes(context.Background(), te.env, Options{}, nil)
	if err == nil || !asUsage(err, &ue) {
		t.Fatalf("err = %v, want a usage error", err)
	}
}

func TestDupesWholeFolderCopies(t *testing.T) {
	te := newTenv(t, nil, 100)
	root := filepath.Join(te.home, "Pictures")
	for i, name := range []string{"a.jpg", "b.jpg"} {
		data := []byte(strings.Repeat(fmt.Sprintf("photo %d ", i), 300))
		for _, dir := range []string{"Holiday", "Holiday copy"} {
			p := filepath.Join(root, dir, name)
			os.MkdirAll(filepath.Dir(p), 0o755)
			if err := os.WriteFile(p, data, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := te.dupes(Options{}, root, []string{"f 1", "yes"}, nil); err != nil {
		t.Fatal(err)
	}
	out := flat(te.output())
	if !strings.Contains(out, "Whole folders that are copies of each other:") || !strings.Contains(out, "the same 2 files") {
		t.Errorf("folder copies not shown:\n%s", out)
	}
	calls := te.act.Calls()
	slices.Sort(calls)
	want := []string{"trash " + filepath.Join(root, "Holiday copy", "a.jpg"), "trash " + filepath.Join(root, "Holiday copy", "b.jpg")}
	if !slices.Equal(calls, want) {
		t.Errorf("calls = %v, want %v", calls, want)
	}
	checkWidth(t, te.output(), 100)
}
