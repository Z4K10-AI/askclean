//go:build linux || darwin || freebsd

package trash

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// setOtherFS makes the folder fake look like it is on another filesystem
// for the rest of the test.
func setOtherFS(t *testing.T, fake string) {
	t.Helper()
	old := otherFilesystem
	otherFilesystem = func(path string, dev, rootDev uint64) bool {
		return path == fake || old(path, dev, rootDev)
	}
	t.Cleanup(func() { otherFilesystem = old })
}

// Even when the mount check does not see a mount (it appeared a moment
// later, or it is a separate filesystem that is not in the mount table),
// Remove never goes into a folder on another filesystem: everything else is
// deleted, that folder is left exactly as it was, and the error says so.
func TestRemoveStaysOnOneFilesystem(t *testing.T) {
	data, nas := mountFixture(t)
	setMounts(t, []string{"/"}, nil)
	setOtherFS(t, nas)

	err := Remove(data)
	if err == nil || !strings.Contains(err.Error(), nas) || !strings.Contains(err.Error(), "not deleted completely") {
		t.Fatalf("Remove = %v, want an error naming %s", err, nas)
	}
	if readFile(t, filepath.Join(nas, "precious.txt")) != "on the other drive" ||
		readFile(t, filepath.Join(nas, "sub", "deep.txt")) != "on the other drive" {
		t.Fatal("the other filesystem was touched")
	}
	for _, p := range []string{filepath.Join(data, "file.txt"), filepath.Join(data, "dir")} {
		if exists(p) {
			t.Fatalf("%s was not deleted", p)
		}
	}
}

// The remover deletes deep trees, odd names, empty folders and links (only
// the links), and reports a folder swapped meanwhile instead of following
// it.
func TestRemoveAllTree(t *testing.T) {
	tmp := resolved(t, t.TempDir())
	outside := filepath.Join(tmp, "outside")
	writeFile(t, filepath.Join(outside, "keep.txt"), "keep")
	d := filepath.Join(tmp, "d")
	deep := d
	for i := 0; i < 40; i++ {
		deep = filepath.Join(deep, "level")
	}
	writeFile(t, filepath.Join(deep, "f.txt"), "x")
	writeFile(t, filepath.Join(d, "with space", "new\nline", "-dash"), "x")
	if err := os.MkdirAll(filepath.Join(d, "empty", "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 1500; i++ {
		writeFile(t, filepath.Join(d, "many", "f"+strings.Repeat("x", i%7)+strconv.Itoa(i)), "x")
	}
	if err := os.Symlink(outside, filepath.Join(d, "dirlink")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "keep.txt"), filepath.Join(d, "many", "filelink")); err != nil {
		t.Fatal(err)
	}
	// A folder that cannot be listed: its contents cannot be deleted.
	locked := filepath.Join(tmp, "locked")
	writeFile(t, filepath.Join(locked, "inner", "f.txt"), "x")

	if err := Remove(d); err != nil {
		t.Fatal(err)
	}
	if exists(d) {
		t.Fatal("tree still there")
	}
	if readFile(t, filepath.Join(outside, "keep.txt")) != "keep" {
		t.Fatal("a link target was touched")
	}

	if os.Getuid() != 0 {
		if err := os.Chmod(filepath.Join(locked, "inner"), 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(filepath.Join(locked, "inner"), 0o755) })
		if err := Remove(locked); err == nil {
			t.Fatal("a folder with an unreadable folder inside was reported deleted")
		}
		if !exists(locked) {
			t.Fatal("the folder is gone although something in it could not be deleted")
		}
	}
}

// removeAll checks that the folder is still the one prepare looked at.
func TestRemoveAllNoticesSwap(t *testing.T) {
	tmp := resolved(t, t.TempDir())
	a := filepath.Join(tmp, "a")
	writeFile(t, filepath.Join(a, "f.txt"), "first")
	tg, err := prepare(a)
	if err != nil {
		t.Fatal(err)
	}
	// Swap a for a different folder after the checks.
	if err := os.Rename(a, filepath.Join(tmp, "moved")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(a, "g.txt"), "second")
	if err := removeAll(tg); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("removeAll after a swap = %v", err)
	}
	if readFile(t, filepath.Join(a, "g.txt")) != "second" || readFile(t, filepath.Join(tmp, "moved", "f.txt")) != "first" {
		t.Fatal("something was deleted")
	}
	// A link swapped in is not followed either.
	os.RemoveAll(a)
	if err := os.Symlink(filepath.Join(tmp, "moved"), a); err != nil {
		t.Fatal(err)
	}
	if err := removeAll(tg); err == nil {
		t.Fatal("removeAll followed a link swapped in")
	}
	if readFile(t, filepath.Join(tmp, "moved", "f.txt")) != "first" {
		t.Fatal("the link target was touched")
	}
}
