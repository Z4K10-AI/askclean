package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Z4K10-AI/askclean/internal/fsutil"
)

func TestUndo(t *testing.T) {
	te := newTenv(t, nil, 100)
	bin := t.TempDir()
	put := func(name string, size int) string {
		p := filepath.Join(bin, name)
		if err := os.WriteFile(p, make([]byte, size), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	okWhere := put("A", 2<<20)
	changed := put("C", 1<<20)
	taken := put("D", 1<<20)
	si, err := fsutil.DirSize(context.Background(), okWhere, fsutil.SizeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	orig := func(name string) string { return filepath.Join(te.home, "Library", "Caches", name) }
	te.dir("Library/Caches/D") // something is where D was
	log := strings.Join([]string{
		fmt.Sprintf("2026-11-20T10:00:00Z\ttrash\t%s\t%d\t%s", orig("A"), si.Allocated, okWhere),
		fmt.Sprintf("2026-11-20T10:00:01Z\ttrash\t%s\t%d\t%s", orig("B"), 1000, filepath.Join(bin, "B")), // emptied from the Trash
		fmt.Sprintf("2026-11-20T10:00:02Z\ttrash\t%s\t%d\t%s", orig("C"), int64(5e9), changed),           // not the same item any more
		fmt.Sprintf("2026-11-20T10:00:03Z\ttrash\t%s\t%d\t%s", orig("D"), 1<<20, taken),
		fmt.Sprintf("2026-11-20T10:00:04Z\tdelete-permanently\t%s\t%d\tdeleted", orig("E"), 1000),
	}, "\n") + "\n"
	if err := os.MkdirAll(te.cfg, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(te.cfg, historyFile), []byte(log), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(opt Options, answers string) string {
		te.out.Reset()
		te.env.In = NewInput(strings.NewReader(answers))
		if err := Undo(context.Background(), te.env, opt); err != nil {
			t.Fatal(err)
		}
		return flat(te.output())
	}

	out := run(Options{}, "\n")
	if !strings.Contains(out, filepath.FromSlash("Library/Caches/A")) || strings.Count(out, filepath.FromSlash("Library/Caches/")) != 1 {
		t.Errorf("only A can be put back:\n%s", out)
	}
	if c := te.act.Calls(); len(c) != 0 {
		t.Fatalf("Enter cancels, but: %v", c)
	}
	run(Options{DryRun: true}, "1\n")
	run(Options{}, "1\nno\n")
	if c := te.act.Calls(); len(c) != 0 {
		t.Fatalf("a dry run and a no changed something: %v", c)
	}
	out = run(Options{}, "all\nyes\n")
	if c := te.act.Calls(); !slices.Equal(c, []string{"putback " + okWhere + " -> " + orig("A")}) {
		t.Fatalf("calls = %v", c)
	}
	if !strings.Contains(out, "Done: 1 of 1 put back.") {
		t.Errorf("output:\n%s", out)
	}
	if h, _ := os.ReadFile(filepath.Join(te.cfg, historyFile)); !strings.Contains(string(h), "\tput-back\t"+orig("A")) {
		t.Errorf("history.log lacks the put-back:\n%s", h)
	}
	checkWidth(t, te.output(), 100)
}

func TestPickNumbers(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want []int
		ok   bool
	}{
		{"all", []int{0, 1, 2}, true},
		{"3 1", []int{0, 2}, true},
		{"#2,2", []int{1}, true},
		{"4", nil, false},
		{"one", nil, false},
		{"0", nil, false},
	} {
		got, ok := pickNumbers(tc.in, 3)
		if ok != tc.ok || !slices.Equal(got, tc.want) {
			t.Errorf("pickNumbers(%q) = %v, %v; want %v, %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}
