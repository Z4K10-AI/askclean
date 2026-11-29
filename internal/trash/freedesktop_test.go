package trash

import (
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

var fixedTime = time.Date(2024, 3, 5, 14, 7, 9, 0, time.Local)

// fdSetup returns a trasher whose home trash is inside a temporary folder,
// plus a source folder on the same device.
func fdSetup(t *testing.T) (f fdTrash, src string) {
	t.Helper()
	skipWindows(t)
	tmp := resolved(t, t.TempDir())
	home := filepath.Join(tmp, "home")
	src = filepath.Join(tmp, "src")
	for _, d := range []string{home, src} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	f = fdTrash{
		home:     home,
		dataHome: filepath.Join(tmp, "data"),
		uid:      os.Getuid(),
		now:      func() time.Time { return fixedTime },
	}
	return f, src
}

func wantInfo(path string) string {
	return "[Trash Info]\nPath=" + path + "\nDeletionDate=2024-03-05T14:07:09\n"
}

func TestEncodeTrashPath(t *testing.T) {
	tests := []struct{ in, want string }{
		{"/home/me/file.txt", "/home/me/file.txt"},
		{"/a b/c", "/a%20b/c"},
		{"/x/ü.txt", "/x/%C3%BC.txt"},
		{"/100%/x", "/100%25/x"},
		{"/keep-_.~/A0z9", "/keep-_.~/A0z9"},
		{"/odd#?&=+;,@!$'()*[]", "/odd%23%3F%26%3D%2B%3B%2C%40%21%24%27%28%29%2A%5B%5D"},
		{"/new\nline", "/new%0Aline"},
		{`/back\slash`, "/back%5Cslash"},
		{"rel/path", "rel/path"},
	}
	for _, tc := range tests {
		if got := encodeTrashPath(tc.in); got != tc.want {
			t.Errorf("encodeTrashPath(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestFDName(t *testing.T) {
	if fdName("a.txt", 1) != "a.txt" || fdName("a.txt", 2) != "a.txt.2" || fdName("a", 13) != "a.13" {
		t.Fatal("basic names wrong")
	}
	long := strings.Repeat("é", 200) // 400 bytes
	for _, n := range []int{1, 2, 1234} {
		got := fdName(long, n)
		if len(got) > maxNameBytes || !utf8.ValidString(got) {
			t.Fatalf("n=%d: %d bytes, valid=%v", n, len(got), utf8.ValidString(got))
		}
		if n > 1 && !strings.HasSuffix(got, "."+strconv.Itoa(n)) {
			t.Fatalf("n=%d: suffix lost: %q", n, got[len(got)-8:])
		}
	}
}

func TestTrashInfoFormat(t *testing.T) {
	got := trashInfo("/home/me/a b.txt", fixedTime)
	if got != wantInfo("/home/me/a%20b.txt") {
		t.Fatalf("got %q", got)
	}
}

func TestFDHomeTrash(t *testing.T) {
	f, src := fdSetup(t)
	trash := filepath.Join(f.dataHome, "Trash")
	name := "a b ü%.txt"
	p := filepath.Join(src, name)
	writeFile(t, p, "hello")

	where, err := f.trash(mustPrepare(t, p))
	if err != nil {
		t.Fatal(err)
	}
	if where != filepath.Join(trash, "files", name) {
		t.Fatalf("where = %s", where)
	}
	if exists(p) || readFile(t, where) != "hello" {
		t.Fatal("file not moved")
	}
	info := readFile(t, filepath.Join(trash, "info", name+".trashinfo"))
	if info != wantInfo(encodeTrashPath(p)) {
		t.Fatalf("trashinfo:\n%s\nwant:\n%s", info, wantInfo(encodeTrashPath(p)))
	}
	if !strings.Contains(info, "%20") || !strings.Contains(info, "%C3%BC%25") {
		t.Fatalf("path not percent-encoded: %s", info)
	}
	for _, d := range []string{"files", "info"} {
		fi, err := os.Lstat(filepath.Join(trash, d))
		if err != nil || fi.Mode().Perm() != 0o700 {
			t.Fatalf("%s: %v %v", d, fi, err)
		}
	}
	fi, err := os.Lstat(filepath.Join(trash, "info", name+".trashinfo"))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("trashinfo mode: %v %v", fi, err)
	}
}

func TestFDDefaultDataHome(t *testing.T) {
	f, src := fdSetup(t)
	for _, dh := range []string{"", "relative/data"} {
		f.dataHome = dh
		p := filepath.Join(src, "x")
		writeFile(t, p, "x")
		where, err := f.trash(mustPrepare(t, p))
		if err != nil {
			t.Fatal(err)
		}
		want := filepath.Join(f.home, ".local", "share", "Trash", "files")
		if filepath.Dir(where) != want {
			t.Fatalf("dataHome %q: where = %s, want inside %s", dh, where, want)
		}
	}
}

func TestFDCollisions(t *testing.T) {
	f, src := fdSetup(t)
	trash := filepath.Join(f.dataHome, "Trash")
	for i, want := range []string{"report.pdf", "report.pdf.2", "report.pdf.3"} {
		p := filepath.Join(src, "report.pdf")
		writeFile(t, p, strconv.Itoa(i))
		where, err := f.trash(mustPrepare(t, p))
		if err != nil {
			t.Fatal(err)
		}
		if where != filepath.Join(trash, "files", want) || readFile(t, where) != strconv.Itoa(i) {
			t.Fatalf("where = %s", where)
		}
		info := readFile(t, filepath.Join(trash, "info", want+".trashinfo"))
		if info != wantInfo(encodeTrashPath(p)) {
			t.Fatalf("trashinfo for %s: %q", want, info)
		}
	}
}

func TestFDStrayEntryInFiles(t *testing.T) {
	f, src := fdSetup(t)
	trash := filepath.Join(f.dataHome, "Trash")
	stray := filepath.Join(trash, "files", "x")
	writeFile(t, stray, "someone else's")
	if err := os.MkdirAll(filepath.Join(trash, "info"), 0o700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(src, "x")
	writeFile(t, p, "mine")
	where, err := f.trash(mustPrepare(t, p))
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(where) != "x.2" {
		t.Fatalf("where = %s", where)
	}
	if readFile(t, stray) != "someone else's" {
		t.Fatal("stray entry was replaced")
	}
	if exists(filepath.Join(trash, "info", "x.trashinfo")) {
		t.Fatal("a record was left for the stray entry")
	}
}

func TestFDSymlinkAndFolder(t *testing.T) {
	f, src := fdSetup(t)
	tgt := filepath.Join(src, "target")
	writeFile(t, filepath.Join(tgt, "keep.txt"), "keep")
	link := filepath.Join(src, "link")
	if err := os.Symlink(tgt, link); err != nil {
		t.Fatal(err)
	}
	where, err := f.trash(mustPrepare(t, link))
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Lstat(where)
	if err != nil || fi.Mode()&fs.ModeSymlink == 0 {
		t.Fatalf("trashed item is not the link: %v %v", fi, err)
	}
	if readFile(t, filepath.Join(tgt, "keep.txt")) != "keep" {
		t.Fatal("link target touched")
	}
	// Now the folder itself.
	where, err = f.trash(mustPrepare(t, tgt))
	if err != nil {
		t.Fatal(err)
	}
	if readFile(t, filepath.Join(where, "keep.txt")) != "keep" || exists(tgt) {
		t.Fatal("folder not moved intact")
	}
}

func TestFDRenameFailureCleansUp(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root ignores folder permissions")
	}
	f, src := fdSetup(t)
	trash := filepath.Join(f.dataHome, "Trash")
	files := filepath.Join(trash, "files")
	if err := os.MkdirAll(files, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(files, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(files, 0o700) })
	p := filepath.Join(src, "doc")
	writeFile(t, p, "x")
	if _, err := f.trash(mustPrepare(t, p)); err == nil {
		t.Fatal("expected an error")
	}
	if !exists(p) {
		t.Fatal("source vanished")
	}
	if ents, _ := os.ReadDir(filepath.Join(trash, "info")); len(ents) != 0 {
		t.Fatalf("trashinfo left behind: %v", ents)
	}
}

func TestFDAlreadyInTrash(t *testing.T) {
	f, src := fdSetup(t)
	p := filepath.Join(src, "a")
	writeFile(t, p, "x")
	where, err := f.trash(mustPrepare(t, p))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.trash(mustPrepare(t, where)); !isRefused(err) {
		t.Fatalf("got %v, want a refusal", err)
	}
	if _, err := f.trash(mustPrepare(t, filepath.Join(f.dataHome, "Trash"))); !isRefused(err) {
		t.Fatalf("trashing the Trash: %v", err)
	}
	// A folder that contains the Trash.
	if _, err := f.trash(mustPrepare(t, f.dataHome)); !isRefused(err) {
		t.Fatalf("trashing a folder holding the Trash: %v", err)
	}
	if !exists(where) {
		t.Fatal("trashed item moved again")
	}
}

// volSetup makes a fake separate volume next to the home folder.
func volSetup(t *testing.T) (f fdTrash, vol, item string) {
	t.Helper()
	f, src := fdSetup(t)
	vol = filepath.Join(filepath.Dir(src), "vol")
	item = filepath.Join(vol, "sub dir", "f.txt")
	writeFile(t, item, "data")
	fakeVolume(t, vol)
	return f, vol, item
}

func checkVolumeTrash(t *testing.T, f fdTrash, root, item, where string) {
	t.Helper()
	if where != filepath.Join(root, "files", "f.txt") {
		t.Fatalf("where = %s, want inside %s", where, root)
	}
	if exists(item) || readFile(t, where) != "data" {
		t.Fatal("not moved")
	}
	info := readFile(t, filepath.Join(root, "info", "f.txt.trashinfo"))
	if info != wantInfo("sub%20dir/f.txt") {
		t.Fatalf("trashinfo = %q (Path= must be relative to the volume top)", info)
	}
	if exists(filepath.Join(f.dataHome, "Trash")) {
		t.Fatal("home trash used for another volume")
	}
}

func TestFDVolumeOwnTrash(t *testing.T) {
	f, vol, item := volSetup(t)
	where, err := f.trash(mustPrepare(t, item))
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(vol, ".Trash-"+strconv.Itoa(f.uid))
	checkVolumeTrash(t, f, root, item, where)
	fi, err := os.Lstat(root)
	if err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("%s: %v %v", root, fi, err)
	}
}

func TestFDVolumeSharedTrash(t *testing.T) {
	f, vol, item := volSetup(t)
	shared := filepath.Join(vol, ".Trash")
	if err := os.Mkdir(shared, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(shared, 0o777|fs.ModeSticky); err != nil {
		t.Fatal(err)
	}
	where, err := f.trash(mustPrepare(t, item))
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(shared, strconv.Itoa(f.uid))
	checkVolumeTrash(t, f, root, item, where)
	if exists(filepath.Join(vol, ".Trash-"+strconv.Itoa(f.uid))) {
		t.Fatal(".Trash-uid created although .Trash was usable")
	}
}

func TestFDVolumeSharedTrashNotSticky(t *testing.T) {
	f, vol, item := volSetup(t)
	shared := filepath.Join(vol, ".Trash")
	if err := os.Mkdir(shared, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(shared, 0o777); err != nil {
		t.Fatal(err)
	}
	where, err := f.trash(mustPrepare(t, item))
	if err != nil {
		t.Fatal(err)
	}
	checkVolumeTrash(t, f, filepath.Join(vol, ".Trash-"+strconv.Itoa(f.uid)), item, where)
	if exists(filepath.Join(shared, strconv.Itoa(f.uid))) {
		t.Fatal("a .Trash without the sticky bit was used")
	}
}

func TestFDVolumeSharedTrashIsLink(t *testing.T) {
	f, vol, item := volSetup(t)
	elsewhere := filepath.Join(filepath.Dir(vol), "elsewhere")
	if err := os.Mkdir(elsewhere, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(elsewhere, 0o777|fs.ModeSticky); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(vol, ".Trash")); err != nil {
		t.Fatal(err)
	}
	where, err := f.trash(mustPrepare(t, item))
	if err != nil {
		t.Fatal(err)
	}
	checkVolumeTrash(t, f, filepath.Join(vol, ".Trash-"+strconv.Itoa(f.uid)), item, where)
	if ents, _ := os.ReadDir(elsewhere); len(ents) != 0 {
		t.Fatal("wrote through a linked .Trash")
	}
}

func TestFDVolumeNoUsableTrash(t *testing.T) {
	f, vol, item := volSetup(t)
	elsewhere := filepath.Join(filepath.Dir(vol), "elsewhere")
	if err := os.Mkdir(elsewhere, 0o700); err != nil {
		t.Fatal(err)
	}
	// .Trash-uid exists but is a link: neither trash can be used.
	if err := os.Symlink(elsewhere, filepath.Join(vol, ".Trash-"+strconv.Itoa(f.uid))); err != nil {
		t.Fatal(err)
	}
	_, err := f.trash(mustPrepare(t, item))
	if err == nil || !strings.Contains(err.Error(), "different drive") {
		t.Fatalf("got %v", err)
	}
	if !exists(item) || readFile(t, item) != "data" {
		t.Fatal("item touched after a failure")
	}
	if exists(filepath.Join(f.dataHome, "Trash")) {
		t.Fatal("fell back to the home trash across devices")
	}
}

func TestFDUnknownHome(t *testing.T) {
	f, src := fdSetup(t)
	f.home, f.dataHome = "", ""
	p := filepath.Join(src, "x")
	writeFile(t, p, "x")
	if _, err := f.trash(mustPrepare(t, p)); err == nil || !exists(p) {
		t.Fatalf("got %v", err)
	}
}

// An item at the top of a drive whose name starts with two dots ("..notes")
// is inside the drive, not above it, and is trashed normally.
func TestFDVolumeDotDotName(t *testing.T) {
	f, vol, _ := volSetup(t)
	for _, name := range []string{"..notes", "...", "..x..y"} {
		item := filepath.Join(vol, name)
		writeFile(t, item, "dots")
		where, err := f.trash(mustPrepare(t, item))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		root := filepath.Join(vol, ".Trash-"+strconv.Itoa(f.uid))
		if where != filepath.Join(root, "files", name) || exists(item) || readFile(t, where) != "dots" {
			t.Fatalf("%s: where = %s", name, where)
		}
		info := readFile(t, filepath.Join(root, "info", name+".trashinfo"))
		if !strings.HasPrefix(info, "[Trash Info]\nPath="+name+"\n") {
			t.Fatalf("%s: trashinfo = %q", name, info)
		}
	}
}
