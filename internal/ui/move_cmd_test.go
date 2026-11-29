package ui

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Z4K10-AI/askclean/internal/fsutil"
)

// problemProtector is a protected list with lines that could not be used.
type problemProtector struct {
	fakeProtector
	problems []string
}

func (p problemProtector) Problems() []string { return p.problems }

// `askclean move` says which lines of the protected list could not be used,
// before asking for yes: one of them may be the line meant to protect the
// folder being moved.
func TestMoveCommandReportsUnusableProtectedLines(t *testing.T) {
	te, src, dest := moveCmdTenv(t, "no\n")
	pp := problemProtector{fakeProtector: te.prot, problems: []string{`line 1: "$PHOTOS/2019": PHOTOS is not set`}}
	te.env.LoadProtect = func() (Protector, error) { return pp, nil }
	if err := Move(context.Background(), te.env, Options{}, src, dest); err != nil {
		t.Fatal(err)
	}
	out := te.output()
	i, j := strings.Index(out, "PHOTOS is not set"), strings.Index(out, "Type yes")
	if i < 0 || j < 0 || i > j {
		t.Fatalf("the unusable line is not reported before the question:\n%s", out)
	}
}

// After a move whose original was deleted, the free space is still
// reported: it is measured on the folder that held the original, not on
// the original, which is gone by then.
func TestMoveCommandReportsFreeSpaceAfterDeletingTheOriginal(t *testing.T) {
	te, src, dest := moveCmdTenv(t, "yes\ny\n")
	te.act.onTrash = func(p string) { os.RemoveAll(p) }
	free := int64(1_000_000_000)
	te.env.FreeSpace = func(p string) (fsutil.DiskSpace, error) {
		if _, err := os.Lstat(p); err != nil {
			return fsutil.DiskSpace{}, err // like statfs on a path that is gone
		}
		free += 500_000_000
		return fsutil.DiskSpace{Total: 500_000_000_000, Free: free}, nil
	}
	if err := Move(context.Background(), te.env, Options{}, src, dest); err != nil {
		t.Fatal(err)
	}
	if te.act.count("trash ") != 1 {
		t.Fatalf("calls = %v", te.act.Calls())
	}
	if !strings.Contains(te.output(), "Free space:") {
		t.Errorf("no free-space line after the original was deleted:\n%s", te.output())
	}
}

// The room needed on the destination counts every name of a hard-linked
// file, because the copy writes each one out in full, plus the margin the
// copy itself asks for; the person is told about the links.
func TestMoveRoomCountsEveryHardLink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("link counts are not read on Windows")
	}
	const size = 1_000_000
	setup := func(t *testing.T, free int64) (*tenv, string, string) {
		te, src, dest := moveCmdTenv(t, "yes\nn\n")
		f := filepath.Join(src, "big.bin")
		if err := os.WriteFile(f, make([]byte, size), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Link(f, filepath.Join(src, "same-big.bin")); err != nil {
			t.Skip(err)
		}
		te.free = free
		return te, src, dest
	}
	// Each name once, plus the margin: about 12.6 MB. Counting the linked
	// file once would need only about 11.5 MB.
	te, src, dest := setup(t, 12_000_000)
	err := Move(context.Background(), te.env, Options{}, src, dest)
	if err == nil || !strings.Contains(err.Error(), "free on that drive") {
		t.Fatalf("err = %v, want not enough room", err)
	}
	if c := te.act.Calls(); len(c) != 0 {
		t.Fatalf("acted: %v", c)
	}

	te, src, dest = setup(t, 30_000_000_000)
	if err := Move(context.Background(), te.env, Options{}, src, dest); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(flat(te.output()), "more than one name (hard links)") {
		t.Errorf("hard links not mentioned:\n%s", te.output())
	}
}
