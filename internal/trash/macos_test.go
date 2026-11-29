package trash

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestFinderName(t *testing.T) {
	tests := []struct {
		name  string
		n     int
		isDir bool
		want  string
	}{
		{"photo.jpg", 1, false, "photo.jpg"},
		{"photo.jpg", 2, false, "photo 2.jpg"},
		{"photo.jpg", 3, false, "photo 3.jpg"},
		{"archive.tar.gz", 2, false, "archive.tar 2.gz"},
		{"noext", 2, false, "noext 2"},
		{".bashrc", 2, false, ".bashrc 2"},
		{"weird.", 2, false, "weird. 2"},
		{"notes.my backup", 2, false, "notes.my backup 2"},
		{"folder", 2, true, "folder 2"},
		{"my.folder", 2, true, "my.folder 2"},
		{"Foo.app", 2, true, "Foo 2.app"},
		{"Photos Library.photoslibrary", 4, true, "Photos Library 4.photoslibrary"},
		{"node_modules", 10, true, "node_modules 10"},
	}
	for _, tc := range tests {
		if got := finderName(tc.name, tc.n, tc.isDir); got != tc.want {
			t.Errorf("finderName(%q, %d, %v) = %q, want %q", tc.name, tc.n, tc.isDir, got, tc.want)
		}
	}
}

// macSetup makes a fake home folder (with no .Trash yet) and a source folder
// on the same device, both inside a temporary folder.
func macSetup(t *testing.T) (home, src string) {
	t.Helper()
	skipWindows(t)
	tmp := resolved(t, t.TempDir())
	home = filepath.Join(tmp, "home")
	src = filepath.Join(tmp, "src")
	for _, d := range []string{home, src} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return home, src
}

func mustPrepare(t *testing.T, p string) target {
	t.Helper()
	tg, err := prepare(p)
	if err != nil {
		t.Fatal(err)
	}
	return tg
}

func noFinder(t *testing.T) func(string) (string, error) {
	return func(p string) (string, error) {
		t.Errorf("Finder fallback called for %s", p)
		return "", errors.New("no finder in tests")
	}
}

func TestMacTrashHomeVolume(t *testing.T) {
	home, src := macSetup(t)
	m := macTrasher{home: home, uid: os.Getuid(), finder: noFinder(t)}
	trashDir := filepath.Join(home, ".Trash")

	// Three files with the same name, and two folders with the same name.
	wantNames := []string{"photo.jpg", "photo 2.jpg", "photo 3.jpg"}
	for i, want := range wantNames {
		p := filepath.Join(src, "photo.jpg")
		writeFile(t, p, "pic"+strconv.Itoa(i))
		where, err := m.trash(mustPrepare(t, p))
		if err != nil {
			t.Fatal(err)
		}
		if where != filepath.Join(trashDir, want) {
			t.Fatalf("where = %s, want %s", where, filepath.Join(trashDir, want))
		}
		if exists(p) {
			t.Fatal("source still there")
		}
		if got := readFile(t, where); got != "pic"+strconv.Itoa(i) {
			t.Fatalf("content %q", got)
		}
	}
	fi, err := os.Lstat(trashDir)
	if err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("~/.Trash was not created 0700: %v %v", fi, err)
	}
	for i, want := range []string{"stuff", "stuff 2"} {
		d := filepath.Join(src, "stuff")
		writeFile(t, filepath.Join(d, "inner.txt"), strconv.Itoa(i))
		where, err := m.trash(mustPrepare(t, d))
		if err != nil {
			t.Fatal(err)
		}
		if where != filepath.Join(trashDir, want) || readFile(t, filepath.Join(where, "inner.txt")) != strconv.Itoa(i) {
			t.Fatalf("folder went to %s", where)
		}
	}
}

func TestMacTrashSymlink(t *testing.T) {
	home, src := macSetup(t)
	tgt := filepath.Join(src, "real.txt")
	writeFile(t, tgt, "keep me")
	link := filepath.Join(src, "link")
	if err := os.Symlink(tgt, link); err != nil {
		t.Fatal(err)
	}
	m := macTrasher{home: home, uid: os.Getuid(), finder: noFinder(t)}
	where, err := m.trash(mustPrepare(t, link))
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Lstat(where)
	if err != nil || fi.Mode()&fs.ModeSymlink == 0 {
		t.Fatalf("the trashed item is not the link: %v %v", fi, err)
	}
	if exists(link) {
		t.Fatal("link still in place")
	}
	if readFile(t, tgt) != "keep me" {
		t.Fatal("link target was touched")
	}
}

func TestMacTrashAlreadyInTrash(t *testing.T) {
	home, _ := macSetup(t)
	inTrash := filepath.Join(home, ".Trash", "old.txt")
	writeFile(t, inTrash, "x")
	m := macTrasher{home: home, uid: os.Getuid(), finder: noFinder(t)}
	if _, err := m.trash(mustPrepare(t, inTrash)); !isRefused(err) {
		t.Fatalf("got %v, want a refusal", err)
	}
	if _, err := m.trash(mustPrepare(t, filepath.Join(home, ".Trash"))); !isRefused(err) {
		t.Fatalf("trashing the Trash itself: %v", err)
	}
	if !exists(inTrash) {
		t.Fatal("item in the Trash was moved")
	}
}

func TestMacTrashOtherVolume(t *testing.T) {
	home, src := macSetup(t)
	vol := filepath.Join(filepath.Dir(src), "vol")
	item := filepath.Join(vol, "sub", "movie.mov")
	writeFile(t, item, "film")
	fakeVolume(t, vol)
	// .Trashes is created write-only (like macOS does); make it removable
	// again so the temporary folder can be cleaned up.
	t.Cleanup(func() { os.Chmod(filepath.Join(vol, ".Trashes"), 0o755) })

	m := macTrasher{home: home, uid: os.Getuid(), finder: noFinder(t)}
	where, err := m.trash(mustPrepare(t, item))
	if err != nil {
		t.Fatal(err)
	}
	uidDir := filepath.Join(vol, ".Trashes", strconv.Itoa(os.Getuid()))
	if where != filepath.Join(uidDir, "movie.mov") {
		t.Fatalf("where = %s, want inside %s", where, uidDir)
	}
	fi, err := os.Lstat(uidDir)
	if err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("uid folder: %v %v", fi, err)
	}
	fi, err = os.Lstat(filepath.Join(vol, ".Trashes"))
	if err != nil || fi.Mode()&fs.ModeSticky == 0 {
		t.Fatalf(".Trashes: %v %v", fi, err)
	}
	if exists(filepath.Join(home, ".Trash")) {
		t.Fatal("an item from another volume used the home Trash")
	}
	// Name collisions work there too.
	writeFile(t, item, "film 2")
	where, err = m.trash(mustPrepare(t, item))
	if err != nil || where != filepath.Join(uidDir, "movie 2.mov") {
		t.Fatalf("second trash: %s %v", where, err)
	}
}

func TestMacTrashOtherVolumeBadTrashes(t *testing.T) {
	home, src := macSetup(t)
	vol := filepath.Join(filepath.Dir(src), "vol")
	item := filepath.Join(vol, "f.txt")
	writeFile(t, item, "x")
	// .Trashes is a link somewhere else: it must not be used.
	elsewhere := filepath.Join(filepath.Dir(src), "elsewhere")
	if err := os.Mkdir(elsewhere, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(vol, ".Trashes")); err != nil {
		t.Fatal(err)
	}
	fakeVolume(t, vol)
	m := macTrasher{home: home, uid: os.Getuid()}
	if _, err := m.trash(mustPrepare(t, item)); err == nil {
		t.Fatal("a linked .Trashes was used")
	}
	if !exists(item) {
		t.Fatal("item was moved")
	}
	if ents, _ := os.ReadDir(elsewhere); len(ents) != 0 {
		t.Fatal("something was written through the link")
	}
}

func TestMacTrashFinderFallback(t *testing.T) {
	home, src := macSetup(t)
	// A file where ~/.Trash should be makes the direct rename impossible.
	writeFile(t, filepath.Join(home, ".Trash"), "not a folder")
	p := filepath.Join(src, "doc.txt")
	writeFile(t, p, "x")

	var called []string
	m := macTrasher{home: home, uid: os.Getuid(), finder: func(path string) (string, error) {
		called = append(called, path)
		return "/fake/Trash/doc.txt", nil
	}}
	where, err := m.trash(mustPrepare(t, p))
	if err != nil {
		t.Fatal(err)
	}
	if where != "/fake/Trash/doc.txt" || len(called) != 1 || called[0] != p {
		t.Fatalf("where=%s called=%v", where, called)
	}

	// Finder answers without a location.
	m.finder = func(string) (string, error) { return "", nil }
	if where, err := m.trash(mustPrepare(t, p)); err != nil || where != "the Trash" {
		t.Fatalf("where=%q err=%v", where, err)
	}

	// Both ways fail: an error mentioning both, and the item stays.
	m.finder = func(string) (string, error) { return "", errors.New("finder said no") }
	_, err = m.trash(mustPrepare(t, p))
	if err == nil || !strings.Contains(err.Error(), "finder said no") || !strings.Contains(err.Error(), "not a real folder") {
		t.Fatalf("got %v", err)
	}
	if !exists(p) {
		t.Fatal("item disappeared after a failed trash")
	}

	// No fallback configured.
	m.finder = nil
	if _, err := m.trash(mustPrepare(t, p)); err == nil || !exists(p) {
		t.Fatalf("got %v", err)
	}
}

func TestMacTrashNoFinderForLinks(t *testing.T) {
	home, src := macSetup(t)
	writeFile(t, filepath.Join(home, ".Trash"), "not a folder")
	tgt := filepath.Join(src, "real.txt")
	writeFile(t, tgt, "keep")
	link := filepath.Join(src, "link")
	if err := os.Symlink(tgt, link); err != nil {
		t.Fatal(err)
	}
	m := macTrasher{home: home, uid: os.Getuid(), finder: noFinder(t)}
	if _, err := m.trash(mustPrepare(t, link)); err == nil {
		t.Fatal("expected an error")
	}
	if !exists(link) || readFile(t, tgt) != "keep" {
		t.Fatal("link or target was touched")
	}
}

func TestMacTrashLinkedTrashRefused(t *testing.T) {
	home, src := macSetup(t)
	elsewhere := filepath.Join(filepath.Dir(src), "elsewhere")
	if err := os.Mkdir(elsewhere, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(home, ".Trash")); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(src, "f")
	writeFile(t, p, "x")
	m := macTrasher{home: home, uid: os.Getuid()}
	if _, err := m.trash(mustPrepare(t, p)); err == nil {
		t.Fatal("a linked ~/.Trash was used")
	}
	if !exists(p) {
		t.Fatal("item moved")
	}
}

func TestMoveIntoGivesUp(t *testing.T) {
	skipWindows(t)
	tmp := t.TempDir()
	dir := filepath.Join(tmp, "dir")
	writeFile(t, filepath.Join(dir, "same"), "x")
	src := filepath.Join(tmp, "src")
	writeFile(t, src, "y")
	_, err := moveInto(src, dir, func(int) string { return "same" })
	if err == nil || !exists(src) {
		t.Fatalf("got %v", err)
	}
}
