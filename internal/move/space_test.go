package move

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Z4K10-AI/askclean/internal/fsutil"
)

// smallFiles makes a folder of n one-byte files.
func smallFiles(t *testing.T, n int) string {
	t.Helper()
	src := filepath.Join(tempDir(t), "thumbs")
	for i := range n {
		writeFile(t, filepath.Join(src, fmt.Sprintf("f%03d", i)), []byte("x"), 0o644)
	}
	return src
}

// TestFreeSpaceCountsAllocationBlocks is the regression test for the
// free-space check assuming 4 KiB per file: on a drive with 128 KiB
// clusters (common on exFAT), 200 one-byte files take 25 MB, not 1 MB.
func TestFreeSpaceCountsAllocationBlocks(t *testing.T) {
	src := smallFiles(t, 200)
	destDir := tempDir(t)
	setVar(t, &freeSpace, func(string) (fsutil.DiskSpace, error) {
		return fsutil.DiskSpace{Total: 1 << 30, Free: 20e6}, nil
	})
	var asked string
	setVar(t, &blockSizeFn, func(p string) int64 { asked = p; return 128 << 10 })
	_, err := Copy(context.Background(), src, destDir, Options{})
	if !errors.Is(err, ErrNotEnoughSpace) || !strings.Contains(err.Error(), "blocks of 131 kB") {
		t.Fatalf("err = %v", err)
	}
	if asked != destDir {
		t.Fatalf("block size asked for %q, want %q", asked, destDir)
	}
	if got := names(t, destDir); len(got) != 0 {
		t.Fatalf("destination folder holds %v", got)
	}

	// One archive file needs no rounding per entry.
	if res, err := Copy(context.Background(), src, destDir, Options{Archive: true}); err != nil || !res.Verified {
		t.Fatalf("archive: %v %v", err, res.Mismatches)
	}

	// Blocks the drive cannot really have, or none reported, count as the
	// usual 4 KiB, and then the files fit.
	for _, bs := range []int64{0, -1, 512, 64 << 30} {
		setVar(t, &blockSizeFn, func(string) int64 { return bs })
		res, err := Copy(context.Background(), src, tempDir(t), Options{})
		if err != nil || !res.Verified {
			t.Fatalf("block size %d: %v %v", bs, err, res.Mismatches)
		}
	}
}

func TestMeasureRoundsToBlocks(t *testing.T) {
	src := smallFiles(t, 3)
	writeFile(t, filepath.Join(src, "big"), make([]byte, 5000), 0o644)
	putAttr(t, filepath.Join(src, "big"), testAttrName(""), make([]byte, 100))
	for _, c := range []struct{ bs, want int64 }{
		// 3 one-byte files and the 5000-byte file, plus the folder, plus
		// the attribute in blocks of its own.
		{4096, 3*4096 + 8192 + 4096 + 8192},
		{128 << 10, 3*(128<<10) + (128 << 10) + (128 << 10) + (128 << 10)},
	} {
		info, err := os.Lstat(src)
		if err != nil {
			t.Fatal(err)
		}
		tl, err := measure(context.Background(), src, info, c.bs)
		if err != nil {
			t.Fatal(err)
		}
		// Attributes the system itself put on the test files take their
		// own blocks too.
		var sys int64
		for _, n := range []string{".", "f000", "f001", "f002"} {
			fi, err := os.Lstat(filepath.Join(src, n))
			if err != nil {
				t.Fatal(err)
			}
			if list := mustAttrs(t, filepath.Join(src, n), classify(fi.Mode())); len(list) > 0 {
				sys += roundUp(attrsSize(list)+attrBlockExtra, c.bs)
			}
		}
		if tl.alloc != c.want+sys || tl.files != 4 || tl.bytes != 5003 || tl.entries != 5 {
			t.Errorf("bs %d: %+v, want alloc %d", c.bs, tl, c.want)
		}
	}
}

func mustAttrs(t *testing.T, p string, k kind) []attr {
	t.Helper()
	list, err := readAttrs(p, k)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// TestCopyMentionsLeftovers is the regression test for unfinished copies
// left by a crash or a second Ctrl+C never being reported.
func TestCopyMentionsLeftovers(t *testing.T) {
	destDir := tempDir(t)
	left := filepath.Join(destDir, "Photos.123.askclean-partial")
	writeFile(t, filepath.Join(left, "a.jpg"), []byte("half"), 0o644)
	src := smallFiles(t, 1)

	res, err := Copy(context.Background(), src, destDir, Options{})
	if err != nil || !res.Verified {
		t.Fatalf("Copy: %v %v", err, res.Mismatches)
	}
	if !slices.ContainsFunc(res.Notes, func(n string) bool {
		return strings.Contains(n, "an unfinished copy") && strings.Contains(n, left)
	}) {
		t.Fatalf("Notes = %q", res.Notes)
	}
	// It is only mentioned, never removed.
	if got := names(t, left); !slices.Equal(got, []string{"a.jpg"}) {
		t.Fatalf("leftover now holds %v", got)
	}

	// When the drive is too full, the message says where space may be.
	setVar(t, &freeSpace, func(string) (fsutil.DiskSpace, error) {
		return fsutil.DiskSpace{Total: 1 << 30, Free: 1 << 20}, nil
	})
	if _, err := Copy(context.Background(), src, tempDir(t), Options{}); err == nil || strings.Contains(err.Error(), "unfinished") {
		t.Fatalf("no leftovers: err = %v", err)
	}
	other := filepath.Join(tempDir(t), "other.txt")
	writeFile(t, other, []byte("x"), 0o644)
	_, err = Copy(context.Background(), other, destDir, Options{})
	if !errors.Is(err, ErrNotEnoughSpace) || !strings.Contains(err.Error(), left) {
		t.Fatalf("err = %v", err)
	}
}

func TestLeftoverHint(t *testing.T) {
	one := leftoverHint([]string{"/d/a.1.askclean-partial"})
	if !strings.Contains(one, "an unfinished copy") || !strings.Contains(one, "It is incomplete") || !strings.HasSuffix(one, "delete it") {
		t.Fatalf("one: %q", one)
	}
	many := leftoverHint([]string{"/d/1", "/d/2", "/d/3", "/d/4", "/d/5"})
	if !strings.Contains(many, "unfinished copies") || !strings.Contains(many, "/d/3 and 2 more") || strings.Contains(many, "/d/4") {
		t.Fatalf("many: %q", many)
	}
}
