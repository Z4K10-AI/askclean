package scan

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestLargestSortsAndLimits(t *testing.T) {
	root := t.TempDir()
	tree(t, root, map[string]int{
		"small.bin":     100 * kib,
		"mid/a.bin":     1 * mib,
		"mid/b.bin":     1 * mib,
		"big/x/y.bin":   3 * mib,
		"big/z.bin":     500 * kib,
		"empty/":        0,
		"single.bin":    1500 * kib,
		"nested/n/n/n/": 0,
	})

	tests := []struct {
		name  string
		limit int
		want  []string
	}{
		{"all", 0, []string{"big", "mid", "single.bin", "small.bin"}},
		{"negative means all", -1, []string{"big", "mid", "single.bin", "small.bin"}},
		{"limit", 2, []string{"big", "mid"}},
		{"limit above count", 50, []string{"big", "mid", "single.bin", "small.bin"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Largest(context.Background(), root, tc.limit)
			if err != nil {
				t.Fatal(err)
			}
			wantLen := 6 // includes the two folders holding no data
			if tc.limit > 0 && tc.limit < wantLen {
				wantLen = tc.limit
			}
			if len(got) != wantLen {
				t.Fatalf("got %d entries, want %d: %+v", len(got), wantLen, got)
			}
			for i, w := range tc.want {
				if filepath.Base(got[i].Path) != w {
					t.Errorf("entry %d = %s, want %s", i, filepath.Base(got[i].Path), w)
				}
			}
			for i := 1; i < len(got); i++ {
				if got[i-1].Size.Allocated < got[i].Size.Allocated {
					t.Errorf("not sorted: %d before %d", got[i-1].Size.Allocated, got[i].Size.Allocated)
				}
			}
		})
	}

	got, _ := Largest(context.Background(), root, 0)
	for _, e := range got {
		switch filepath.Base(e.Path) {
		case "big":
			if !e.IsDir || !near(e.Size.Allocated, 3*mib+500*kib) || e.Size.Files != 2 {
				t.Errorf("big = %+v", e)
			}
			if e.Size.Apparent != 3*mib+500*kib {
				t.Errorf("big apparent = %d", e.Size.Apparent)
			}
		case "single.bin":
			if e.IsDir || e.Size.Files != 1 {
				t.Errorf("single.bin = %+v", e)
			}
		}
		if filepath.Dir(e.Path) != root {
			t.Errorf("entry %s is not a direct child of root", e.Path)
		}
	}
}

func TestLargestDoesNotFollowSymlinks(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "huge.bin"), 4*mib)
	writeFile(t, filepath.Join(root, "real.bin"), 200*kib)
	symlinkOrSkip(t, outside, filepath.Join(root, "linkdir"))
	symlinkOrSkip(t, filepath.Join(outside, "huge.bin"), filepath.Join(root, "linkfile"))

	got, err := Largest(context.Background(), root, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("got %d entries, want 3", len(got))
	}
	if filepath.Base(got[0].Path) != "real.bin" {
		t.Errorf("biggest = %s, want real.bin", got[0].Path)
	}
	for _, e := range got[1:] {
		if e.IsDir {
			t.Errorf("%s: a symlink must not be reported as a folder", e.Path)
		}
		if e.Size.Allocated >= mib || e.Size.Apparent != 0 || e.Size.Files != 0 {
			t.Errorf("%s: followed the symlink: %+v", e.Path, e.Size)
		}
	}

	if _, err := Largest(context.Background(), filepath.Join(root, "linkdir"), 0); err == nil {
		t.Error("Largest on a symlink root should refuse")
	}
}

func TestLargestFileRootAndErrors(t *testing.T) {
	root := t.TempDir()
	f := filepath.Join(root, "one.bin")
	writeFile(t, f, 300*kib)

	got, err := Largest(context.Background(), f, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Path != f || got[0].IsDir || got[0].Size.Apparent != 300*kib {
		t.Errorf("file root: %+v", got)
	}

	if _, err := Largest(context.Background(), filepath.Join(root, "missing"), 0); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing root: err = %v, want not-exist", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Largest(ctx, root, 0); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: err = %v", err)
	}
}

func TestLargestUnreadableChild(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("permissions cannot hide a folder here")
	}
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "locked", "secret.bin"), 100*kib)
	locked := filepath.Join(root, "locked")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })

	got, err := Largest(context.Background(), root, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Size.Errors == 0 {
		t.Errorf("unreadable child should be listed with Errors set: %+v", got)
	}
}

func TestLargeFiles(t *testing.T) {
	root := t.TempDir()
	tree(t, root, map[string]int{
		"a.bin":         1 * mib,
		"d1/b.bin":      2 * mib,
		"d1/d2/c.bin":   3 * mib,
		"d3/d.bin":      4 * mib,
		"d3/tiny.bin":   10 * kib,
		"d3/empty.bin":  0,
		"d4/deep/e.bin": 2*mib + 512*kib,
	})
	base := func(es []Entry) []string {
		var out []string
		for _, e := range es {
			out = append(out, filepath.Base(e.Path))
		}
		return out
	}
	tests := []struct {
		name    string
		minSize int64
		limit   int
		want    string
	}{
		{"threshold", 1500 * kib, 0, "d.bin c.bin e.bin b.bin"},
		{"limit uses the biggest", 1500 * kib, 2, "d.bin c.bin"},
		{"limit one", 0, 1, "d.bin"},
		{"everything", 0, 0, "d.bin c.bin e.bin b.bin a.bin tiny.bin empty.bin"},
		{"nothing big enough", 5 * mib, 0, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := LargeFiles(context.Background(), root, tc.minSize, tc.limit)
			if err != nil {
				t.Fatal(err)
			}
			if g := strings.Join(base(got), " "); g != tc.want {
				t.Errorf("got %q, want %q", g, tc.want)
			}
			for _, e := range got {
				if e.IsDir || e.Size.Files != 1 || e.Size.Allocated < tc.minSize {
					t.Errorf("bad entry %+v", e)
				}
			}
			if got == nil {
				t.Error("result should be an empty slice, not nil")
			}
		})
	}
}

func TestLargeFilesSymlinksAndHardLinks(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "huge.bin"), 3*mib)
	writeFile(t, filepath.Join(root, "real.bin"), 2*mib)
	symlinkOrSkip(t, outside, filepath.Join(root, "linkdir"))
	symlinkOrSkip(t, filepath.Join(outside, "huge.bin"), filepath.Join(root, "linkfile.bin"))
	hard := runtime.GOOS != "windows"
	if hard {
		if err := os.Link(filepath.Join(root, "real.bin"), filepath.Join(root, "z-hardlink.bin")); err != nil {
			t.Fatal(err)
		}
	}

	got, err := LargeFiles(context.Background(), root, mib, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || filepath.Base(got[0].Path) != "real.bin" {
		t.Errorf("want only real.bin (symlinks not followed, hard link once), got %+v", got)
	}
	if _, err := LargeFiles(context.Background(), filepath.Join(root, "linkdir"), 0, 0); err == nil {
		t.Error("LargeFiles on a symlink root should refuse")
	}
}

func TestLargeFilesSkipsUnreadableQuietly(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("permissions cannot hide a folder here")
	}
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "open", "a.bin"), 2*mib)
	writeFile(t, filepath.Join(root, "locked", "b.bin"), 2*mib)
	locked := filepath.Join(root, "locked")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })

	got, err := LargeFiles(context.Background(), root, mib, 0)
	if err != nil {
		t.Fatalf("unreadable sub-folder must be skipped quietly, got %v", err)
	}
	if len(got) != 1 || filepath.Base(got[0].Path) != "a.bin" {
		t.Errorf("got %+v", got)
	}

	// An unreadable root is an error.
	if _, err := LargeFiles(context.Background(), locked, 0, 0); err == nil {
		t.Error("unreadable root should be an error")
	}
}

func TestLargeFilesErrors(t *testing.T) {
	root := t.TempDir()
	if _, err := LargeFiles(context.Background(), filepath.Join(root, "missing"), 0, 0); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing root: %v", err)
	}
	writeFile(t, filepath.Join(root, "d", "a.bin"), 2*mib)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := LargeFiles(ctx, root, 0, 0); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: err = %v", err)
	}
}

func TestPseudoFS(t *testing.T) {
	switch runtime.GOOS {
	case "darwin", "freebsd", "linux":
	default:
		t.Skip("pseudo filesystems are not detected here")
	}
	// Only asks the kernel what kind of filesystem /dev is; reads no files.
	if !pseudoFS("/dev") {
		t.Error("/dev should be a pseudo filesystem")
	}
	if runtime.GOOS == "darwin" && pseudoFS(t.TempDir()) {
		t.Error("the temporary folder is on a real disk")
	}
	if pseudoFS(filepath.Join(t.TempDir(), "missing")) {
		t.Error("a missing path is not a pseudo filesystem")
	}
}

func TestMeasureChildVanished(t *testing.T) {
	root := t.TempDir()
	if _, ok := measureChild(context.Background(), root, filepath.Join(root, "gone"), 0, false); ok {
		t.Error("a child that vanished should not be listed")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	writeFile(t, filepath.Join(root, "d", "f.bin"), 10*kib)
	if _, ok := measureChild(ctx, root, filepath.Join(root, "d"), 0, false); ok {
		t.Error("a cancelled measurement should not be listed")
	}
}

// A child that is another filesystem mounted in the folder (a USB disk, a
// network share, an rclone mount) takes no space on this disk: Largest must
// not walk it, except below the top of a disk, where partitions such as
// /home are what the person wants to see.
func TestLargestLeavesOutOtherFilesystems(t *testing.T) {
	root := t.TempDir()
	child := filepath.Join(root, "nas")
	writeFile(t, filepath.Join(child, "f.bin"), 300*kib)
	fi, err := os.Lstat(child)
	if err != nil {
		t.Fatal(err)
	}
	dev, ok := deviceOf(fi)
	if !ok {
		t.Skip("device numbers are not available here")
	}
	otherDev := dev + 1 // pretend the root is on another filesystem than the child
	if e, ok := measureChild(context.Background(), root, child, otherDev, true); ok {
		t.Errorf("a mounted filesystem inside the folder was measured: %+v", e)
	}
	if _, ok := measureChild(context.Background(), root, child, dev, true); !ok {
		t.Error("a child on the same filesystem must be listed")
	}
	top := filepath.VolumeName(root) + string(filepath.Separator)
	if e, ok := measureChild(context.Background(), top, child, otherDev, true); !ok || !near(e.Size.Allocated, 300*kib) {
		t.Errorf("below the top of a disk, a partition must be measured: %+v %v", e, ok)
	}
	if !leaveOutMount(top, "/proc", func(string) bool { return true }) {
		t.Error("a pseudo filesystem below the top of a disk must be left out")
	}
	if leaveOutMount(top, "/home", func(string) bool { return false }) {
		t.Error("a partition below the top of a disk must be measured")
	}
}

func TestTopEntriesKeepsBest(t *testing.T) {
	top := newTopEntries(3)
	for i, sz := range []int64{5, 1, 9, 3, 7, 7, 2} {
		top.add(Entry{Path: string(rune('a' + i)), Size: sizeOf(sz)})
	}
	got := top.sorted()
	want := []string{"c", "e", "f"} // 9, then the two 7s by path
	if len(got) != 3 {
		t.Fatalf("got %d", len(got))
	}
	for i := range want {
		if got[i].Path != want[i] {
			t.Errorf("got[%d] = %s, want %s", i, got[i].Path, want[i])
		}
	}
}
