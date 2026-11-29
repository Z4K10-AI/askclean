package move

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// mountTree builds "Data" holding own.txt and a folder "nas" with a file
// and an executable inside, and returns its path.
func mountTree(t *testing.T) string {
	t.Helper()
	root := filepath.Join(tempDir(t), "Data")
	writeFile(t, filepath.Join(root, "own.txt"), []byte("mine"), 0o644)
	writeFile(t, filepath.Join(root, "nas", "shared.txt"), []byte("someone else's"), 0o644)
	writeFile(t, filepath.Join(root, "nas", "tool"), []byte("#!/bin/sh\n"), 0o755)
	return root
}

// fakeMount makes the folder called name (and everything in it) look like
// another drive mounted there: by device number, or, with byMountID, by
// mount ID only, as a Linux bind mount looks. While *on is false nothing
// looks mounted.
func fakeMount(t *testing.T, name string, byMountID bool, on *bool) {
	t.Helper()
	inside := func(p string) bool {
		return *on && strings.Contains(filepath.ToSlash(p)+"/", "/Data/"+name+"/")
	}
	if byMountID {
		setVar(t, &devOfFn, func(fs.FileInfo) (uint64, bool) { return 1, true })
		setVar(t, &mountIDFn, func(p string) (uint64, bool) {
			if inside(p) {
				return 2, true
			}
			return 1, true
		})
		return
	}
	setVar(t, &mountIDFn, func(string) (uint64, bool) { return 0, false })
	// devOf only gets the FileInfo, so the folder is told apart by name;
	// the walk stops at it before anything inside is looked at.
	setVar(t, &devOfFn, func(fi fs.FileInfo) (uint64, bool) {
		if *on && fi.Name() == name {
			return 2, true
		}
		return 1, true
	})
}

// TestCopyRefusesMountInside is the regression test for copying (and then
// offering to delete) another drive's contents mounted inside a folder.
func TestCopyRefusesMountInside(t *testing.T) {
	for _, byMountID := range []bool{false, true} {
		for _, archive := range []bool{false, true} {
			src := mountTree(t)
			on := true
			fakeMount(t, "nas", byMountID, &on)
			destDir := tempDir(t)
			res, err := Copy(context.Background(), src, destDir, Options{Archive: archive})
			if !errors.Is(err, ErrMountInside) || !strings.Contains(err.Error(), filepath.Join(src, "nas")) {
				t.Fatalf("mountID=%v archive=%v: err = %v", byMountID, archive, err)
			}
			if res.Verified || res.Dest != "" {
				t.Fatalf("mountID=%v archive=%v: result %+v", byMountID, archive, res)
			}
			if got := names(t, destDir); len(got) != 0 {
				t.Fatalf("mountID=%v archive=%v: destination folder holds %v", byMountID, archive, got)
			}
		}
	}
}

// TestCopyRefusesMountAppearingWhileCopying: a drive mounted after the
// first look but before its folder is copied still stops the copy, and the
// partial copy is removed.
func TestCopyRefusesMountAppearingWhileCopying(t *testing.T) {
	for _, archive := range []bool{false, true} {
		src := mountTree(t)
		on := false
		fakeMount(t, "nas", false, &on)
		destDir := tempDir(t)
		_, err := Copy(context.Background(), src, destDir, Options{
			Archive: archive,
			OnPhase: func(p Phase) { on = p == PhaseCopy },
		})
		if !errors.Is(err, ErrMountInside) {
			t.Fatalf("archive=%v: err = %v", archive, err)
		}
		if got := names(t, destDir); len(got) != 0 {
			t.Fatalf("archive=%v: destination folder holds %v", archive, got)
		}
	}
}

// TestVerifyReportsMountInside: verification never calls a copy complete
// when the source has another drive mounted inside it.
func TestVerifyReportsMountInside(t *testing.T) {
	for _, archive := range []bool{false, true} {
		for _, byMountID := range []bool{false, true} {
			src := mountTree(t)
			on := false
			fakeMount(t, "nas", byMountID, &on)
			res, err := Copy(context.Background(), src, tempDir(t), Options{Archive: archive})
			if err != nil || !res.Verified {
				t.Fatalf("Copy: %v %v", err, res.Mismatches)
			}
			on = true
			if err := Verify(context.Background(), &res); err != nil {
				t.Fatal(err)
			}
			if res.Verified || !hasMismatch(res, "on another drive mounted inside the folder (not copied): nas") {
				t.Fatalf("archive=%v mountID=%v: Verified=%v Mismatches=%q", archive, byMountID, res.Verified, res.Mismatches)
			}
		}
	}
}

func TestNeedsArchiveIgnoresMountInside(t *testing.T) {
	src := mountTree(t)
	on := true
	fakeMount(t, "nas", false, &on)
	called := false
	setVar(t, &probeFn, func(string, wants) (destCaps, error) { called = true; return destCaps{}, nil })
	if ok, why := NeedsArchive(src, tempDir(t)); ok || called {
		t.Fatalf("NeedsArchive = %v %q, probe called %v", ok, why, called)
	}
}

func TestMountIDOfTempFolders(t *testing.T) {
	// Two folders on the same drive have the same mount ID, when the
	// system has one at all.
	a, b := tempDir(t), filepath.Join(tempDir(t), "b")
	writeFile(t, filepath.Join(b, "f"), nil, 0o644)
	ma, okA := mountID(a)
	mb, okB := mountID(b)
	if okA != okB || ma != mb {
		t.Fatalf("mountID = %d,%v and %d,%v", ma, okA, mb, okB)
	}
}
