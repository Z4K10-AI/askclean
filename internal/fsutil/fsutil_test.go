package fsutil

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
)

func TestHuman(t *testing.T) {
	cases := map[int64]string{
		0: "0 B", 999: "999 B", 1500: "1.5 kB", 3_300_000_000: "3.3 GB",
		12_000_000_000: "12 GB", 64_500_000_000: "64.5 GB", 120_000_000_000: "120 GB", -1500: "-1.5 kB",
	}
	for in, want := range cases {
		if got := Human(in); got != want {
			t.Errorf("Human(%d) = %q, want %q", in, got, want)
		}
	}
}

func TestDirSizeNoSymlinkFollowAndHardlinksOnce(t *testing.T) {
	d := t.TempDir()
	big := make([]byte, 100_000)
	if err := os.WriteFile(filepath.Join(d, "a"), big, 0o644); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "huge"), make([]byte, 1_000_000), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Symlink(outside, filepath.Join(d, "link"))
	if runtime.GOOS != "windows" {
		if err := os.Link(filepath.Join(d, "a"), filepath.Join(d, "a-hardlink")); err != nil {
			t.Fatal(err)
		}
	}
	si, err := DirSize(context.Background(), d, SizeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if si.Apparent != 100_000 {
		t.Errorf("Apparent = %d, want 100000 (symlink target excluded, hard link once)", si.Apparent)
	}
	if si.Allocated >= 1_000_000 {
		t.Errorf("Allocated = %d: followed the symlink", si.Allocated)
	}
}

func TestDirSizeCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	d := t.TempDir()
	for i := 0; i < 5000; i++ {
		_ = os.WriteFile(filepath.Join(d, "f"+strconv.Itoa(i)), nil, 0o644)
	}
	if _, err := DirSize(ctx, d, SizeOptions{}); err == nil {
		t.Error("expected cancellation error")
	}
}

func TestIsWithin(t *testing.T) {
	sep := string(filepath.Separator)
	root := sep + "a" + sep + "b"
	if !IsWithin(root+sep+"c", root) || !IsWithin(root, root) {
		t.Error("child not within parent")
	}
	if IsWithin(root+"c", root) {
		t.Error("prefix sibling counted as within")
	}
	if IsWithin(sep+"a", root) {
		t.Error("parent counted as within child")
	}
}

func TestExpand(t *testing.T) {
	h, _ := os.UserHomeDir()
	if got := Expand("~/x"); got != filepath.Join(h, "x") {
		t.Errorf("Expand(~/x) = %q", got)
	}
	t.Setenv("ASKCLEAN_T", "/tmp/q")
	if got := Expand("%ASKCLEAN_T%/z"); got != filepath.Clean("/tmp/q/z") {
		t.Errorf("windows-style expand = %q", got)
	}
	if got := Expand("$ASKCLEAN_T/z"); got != filepath.Clean("/tmp/q/z") {
		t.Errorf("unix-style expand = %q", got)
	}
}

func TestFreeSpace(t *testing.T) {
	ds, err := FreeSpace(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if ds.Total <= 0 || ds.Free < 0 || ds.Free > ds.Total {
		t.Errorf("odd disk space %+v", ds)
	}
}

func TestSameVolume(t *testing.T) {
	d := t.TempDir()
	sub := filepath.Join(d, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	same, err := SameVolume(sub, d)
	if err != nil || !same {
		t.Fatalf("SameVolume(sub, parent) = %v, %v; want true", same, err)
	}
	if _, err := SameVolume(filepath.Join(d, "missing"), d); err == nil {
		t.Error("SameVolume with a missing path: want an error")
	}
	if _, err := SameVolume(sub, filepath.Join(d, "missing")); err == nil {
		t.Error("SameVolume with a missing destination: want an error")
	}
}

// A file with several hard links is one file: its bytes and its count are
// both taken once.
func TestDirSizeCountsHardLinkedFileOnce(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("hard links are not told apart on Windows")
	}
	d := t.TempDir()
	if err := os.WriteFile(filepath.Join(d, "a"), make([]byte, 100_000), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"b", "c", "d"} {
		if err := os.Link(filepath.Join(d, "a"), filepath.Join(d, n)); err != nil {
			t.Fatal(err)
		}
	}
	si, err := DirSize(context.Background(), d, SizeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if si.Files != 1 || si.Apparent != 100_000 {
		t.Errorf("Files = %d, Apparent = %d; want 1 file of 100000 bytes", si.Files, si.Apparent)
	}
}

// On Windows, cloud files whose data is not on this computer (OneDrive
// "online-only" files) take no space here, so they must not be counted as
// if they did. Files that are downloaded are counted at their length.
func TestWindowsLocalBytes(t *testing.T) {
	const (
		readonly     = 0x1
		directory    = 0x10
		reparse      = 0x400
		offline      = 0x1000
		recallOpen   = 0x40000
		recallAccess = 0x400000
		pinned       = 0x80000
	)
	cases := []struct {
		name  string
		attrs uint32
		want  int64
	}{
		{"plain file", 0, 5000},
		{"read-only file", readonly, 5000},
		{"downloaded cloud file", reparse | pinned, 5000},
		{"online-only cloud file", reparse | recallAccess, 0},
		{"cloud file fetched when opened", reparse | recallOpen, 0},
		{"offline file", offline, 0},
		{"folder", directory, 0},
		{"junction", directory | reparse, 0},
	}
	for _, c := range cases {
		if got := windowsLocalBytes(c.attrs, 5000); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
}
