package trash

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unsafe"
)

// TestMain points the home folder and XDG_DATA_HOME at a throwaway folder
// for the whole package, so no test can ever reach the real home folder,
// the real Trash or real config, even by mistake.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "askclean-trash-test-home-")
	if err != nil {
		panic(err)
	}
	homeDir = func() string { return dir }
	os.Setenv("XDG_DATA_HOME", filepath.Join(dir, ".local", "share"))
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// setHome makes homeDir return dir for the rest of the test.
func setHome(t *testing.T, dir string) {
	t.Helper()
	old := homeDir
	homeDir = func() string { return dir }
	t.Cleanup(func() { homeDir = old })
}

// setDev replaces devOfPath for the rest of the test.
func setDev(t *testing.T, fn func(string) (uint64, error)) {
	t.Helper()
	old := devOfPath
	devOfPath = fn
	t.Cleanup(func() { devOfPath = old })
}

// fakeVolume makes every path inside vol look like it is on its own device.
func fakeVolume(t *testing.T, vol string) {
	t.Helper()
	real := devOfPath
	rvol, err := filepath.EvalSymlinks(vol)
	if err != nil {
		t.Fatal(err)
	}
	setDev(t, func(p string) (uint64, error) {
		if pathWithin(p, rvol) || pathWithin(p, vol) {
			return 0xFACE, nil
		}
		return real(p)
	})
}

func pathWithin(child, parent string) bool {
	return child == parent || strings.HasPrefix(child, parent+string(filepath.Separator))
}

func skipWindows(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Unix-only behaviour")
	}
}

func writeFile(t *testing.T, p, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

func resolved(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func isRefused(err error) bool {
	var r *RefusedError
	return errors.As(err, &r)
}

func TestPrepareRefusals(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home", "me")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	setHome(t, home)
	// A link to the folder above the home folder: <tmp>/up/me is the home
	// folder reached through a link and must be refused too.
	if err := os.Symlink(filepath.Join(tmp, "home"), filepath.Join(tmp, "up")); err != nil {
		t.Fatal(err)
	}
	root := string(filepath.Separator)
	if runtime.GOOS == "windows" {
		root = filepath.VolumeName(tmp) + `\`
	}
	tests := []struct {
		name string
		path string
	}{
		{"empty", ""},
		{"relative", filepath.Join("some", "folder")},
		{"dot", "."},
		{"root", root},
		{"home", home},
		{"home with trailing separator", home + string(filepath.Separator)},
		{"home not clean", filepath.Join(home, "x") + string(filepath.Separator) + ".."},
		{"parent of home", filepath.Join(tmp, "home")},
		{"grandparent of home", tmp},
		{"home through a link", filepath.Join(tmp, "up", "me")},
		{"nul", filepath.Join(tmp, "a\x00b")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := prepare(tc.path)
			if !isRefused(err) {
				t.Fatalf("prepare(%q) = %v, want a *RefusedError", tc.path, err)
			}
			if err.Error() == "" {
				t.Fatal("empty error message")
			}
		})
	}
}

func TestPrepareCaseInsensitiveHome(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		t.Skip("paths are case-sensitive here")
	}
	tmp := t.TempDir()
	home := filepath.Join(tmp, "Home")
	if err := os.Mkdir(home, 0o755); err != nil {
		t.Fatal(err)
	}
	setHome(t, home)
	if _, err := prepare(filepath.Join(tmp, "HOME")); !isRefused(err) {
		t.Fatalf("differently-cased home folder was not refused: %v", err)
	}
}

func TestPrepareVolumeRoot(t *testing.T) {
	tmp := t.TempDir()
	vol := filepath.Join(tmp, "vol")
	if err := os.Mkdir(vol, 0o755); err != nil {
		t.Fatal(err)
	}
	rvol := resolved(t, vol)
	old := isVolumeRoot
	isVolumeRoot = func(p string, _ fs.FileInfo) bool { return p == rvol }
	t.Cleanup(func() { isVolumeRoot = old })

	if _, err := prepare(vol); !isRefused(err) {
		t.Fatalf("volume root was not refused: %v", err)
	}
	if err := Remove(vol); !isRefused(err) || !exists(vol) {
		t.Fatalf("Remove(volume root) = %v", err)
	}
	if _, err := MoveToTrash(vol); !isRefused(err) || !exists(vol) {
		t.Fatalf("MoveToTrash(volume root) = %v", err)
	}
	inside := filepath.Join(vol, "f")
	writeFile(t, inside, "x")
	if _, err := prepare(inside); err != nil {
		t.Fatalf("a file inside a volume was refused: %v", err)
	}
}

func TestPrepareMissing(t *testing.T) {
	tmp := t.TempDir()
	for _, p := range []string{filepath.Join(tmp, "nope"), filepath.Join(tmp, "no", "such", "thing")} {
		_, err := prepare(p)
		if !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("prepare(%q) = %v, want not-exist", p, err)
		}
		if isRefused(err) {
			t.Errorf("a missing path should not be a refusal: %v", err)
		}
	}
}

func TestPrepareKeepsFinalLink(t *testing.T) {
	skipWindows(t)
	tmp := t.TempDir()
	tgt := filepath.Join(tmp, "target")
	writeFile(t, tgt, "data")
	link := filepath.Join(tmp, "link")
	if err := os.Symlink(tgt, link); err != nil {
		t.Fatal(err)
	}
	got, err := prepare(link)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(got.path) != "link" || got.info.Mode()&fs.ModeSymlink == 0 {
		t.Fatalf("prepare resolved the final link: %q %v", got.path, got.info.Mode())
	}
	if got.path != filepath.Join(resolved(t, tmp), "link") {
		t.Fatalf("parent folders were not resolved: %q", got.path)
	}
}

func TestRemove(t *testing.T) {
	tmp := t.TempDir()

	t.Run("file", func(t *testing.T) {
		p := filepath.Join(tmp, "file.txt")
		writeFile(t, p, "x")
		if err := Remove(p); err != nil {
			t.Fatal(err)
		}
		if exists(p) {
			t.Fatal("file still there")
		}
	})

	t.Run("folder tree", func(t *testing.T) {
		d := filepath.Join(tmp, "tree")
		writeFile(t, filepath.Join(d, "a", "b", "c.txt"), "x")
		writeFile(t, filepath.Join(d, "d.txt"), "x")
		if err := Remove(d); err != nil {
			t.Fatal(err)
		}
		if exists(d) {
			t.Fatal("folder still there")
		}
	})

	t.Run("missing", func(t *testing.T) {
		if err := Remove(filepath.Join(tmp, "missing")); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("got %v, want not-exist", err)
		}
	})

	t.Run("links", func(t *testing.T) {
		skipWindows(t)
		outside := filepath.Join(tmp, "outside")
		writeFile(t, filepath.Join(outside, "keep.txt"), "keep")
		outsideFile := filepath.Join(tmp, "outside.txt")
		writeFile(t, outsideFile, "keep")

		dirLink := filepath.Join(tmp, "dirlink")
		fileLink := filepath.Join(tmp, "filelink")
		if err := os.Symlink(outside, dirLink); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outsideFile, fileLink); err != nil {
			t.Fatal(err)
		}
		// A folder that contains a link to the outside folder.
		holder := filepath.Join(tmp, "holder")
		if err := os.Mkdir(holder, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(holder, "inner")); err != nil {
			t.Fatal(err)
		}

		for _, p := range []string{dirLink, fileLink, holder} {
			if err := Remove(p); err != nil {
				t.Fatalf("Remove(%s): %v", p, err)
			}
			if exists(p) {
				t.Fatalf("%s still there", p)
			}
		}
		if readFile(t, filepath.Join(outside, "keep.txt")) != "keep" || readFile(t, outsideFile) != "keep" {
			t.Fatal("a link's target was touched")
		}
	})

	t.Run("refusals", func(t *testing.T) {
		home := filepath.Join(tmp, "people", "me")
		writeFile(t, filepath.Join(home, "precious.txt"), "precious")
		setHome(t, home)
		for _, p := range []string{"", "rel", string(filepath.Separator), home, filepath.Join(tmp, "people")} {
			if err := Remove(p); !isRefused(err) {
				t.Errorf("Remove(%q) = %v, want a refusal", p, err)
			}
		}
		if readFile(t, filepath.Join(home, "precious.txt")) != "precious" {
			t.Fatal("home folder contents were touched")
		}
	})
}

func TestRemoveTree(t *testing.T) {
	skipWindows(t)
	tmp := t.TempDir()
	outside := filepath.Join(tmp, "outside")
	writeFile(t, filepath.Join(outside, "keep.txt"), "keep")
	d := filepath.Join(tmp, "d")
	writeFile(t, filepath.Join(d, "sub", "f.txt"), "x")
	if err := os.Symlink(outside, filepath.Join(d, "sub", "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "keep.txt"), filepath.Join(d, "flink")); err != nil {
		t.Fatal(err)
	}
	if err := removeTree(d); err != nil {
		t.Fatal(err)
	}
	if exists(d) {
		t.Fatal("tree still there")
	}
	if readFile(t, filepath.Join(outside, "keep.txt")) != "keep" {
		t.Fatal("link target touched")
	}
	if err := removeTree(filepath.Join(tmp, "missing")); err != nil {
		t.Fatalf("missing path: %v", err)
	}
	// A link given directly is removed as a link.
	link := filepath.Join(tmp, "toplink")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	if err := removeTree(link); err != nil || exists(link) || !exists(filepath.Join(outside, "keep.txt")) {
		t.Fatalf("removeTree(link) = %v", err)
	}
}

func TestMountPoint(t *testing.T) {
	skipWindows(t)
	tmp := t.TempDir()
	vol := filepath.Join(resolved(t, tmp), "vol")
	sub := filepath.Join(vol, "a", "b")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	fakeVolume(t, vol)
	for _, dir := range []string{sub, filepath.Join(vol, "a"), vol} {
		got, err := mountPoint(dir)
		if err != nil {
			t.Fatal(err)
		}
		if got != vol {
			t.Errorf("mountPoint(%s) = %s, want %s", dir, got, vol)
		}
	}
}

func TestEnsureDir(t *testing.T) {
	skipWindows(t)
	tmp := t.TempDir()
	d := filepath.Join(tmp, "new")
	if err := ensureDir(d, 0o700, os.Getuid()); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Lstat(d)
	if err != nil || !fi.IsDir() || fi.Mode().Perm() != 0o700 {
		t.Fatalf("created %v %v", fi.Mode(), err)
	}
	if err := ensureDir(d, 0o700, os.Getuid()); err != nil {
		t.Fatalf("existing folder: %v", err)
	}
	if err := ensureDir(d, 0o700, os.Getuid()+1); err == nil {
		t.Fatal("a folder owned by someone else was accepted")
	}
	f := filepath.Join(tmp, "file")
	writeFile(t, f, "x")
	if err := ensureDir(f, 0o700, -1); err == nil {
		t.Fatal("a file was accepted as a folder")
	}
	link := filepath.Join(tmp, "link")
	if err := os.Symlink(d, link); err != nil {
		t.Fatal(err)
	}
	if err := ensureDir(link, 0o700, -1); err == nil {
		t.Fatal("a symbolic link was accepted as a folder")
	}
}

func TestRenameNoReplace(t *testing.T) {
	skipWindows(t)
	tmp := t.TempDir()
	a := filepath.Join(tmp, "a")
	b := filepath.Join(tmp, "b")
	writeFile(t, a, "A")
	writeFile(t, b, "B")
	if err := renameNoReplace(a, b); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("rename over an existing file: %v, want ErrExist", err)
	}
	if readFile(t, b) != "B" || readFile(t, a) != "A" {
		t.Fatal("a file was replaced")
	}
	// An empty folder is also never replaced (plain rename would).
	d := filepath.Join(tmp, "d")
	e := filepath.Join(tmp, "e")
	if err := os.Mkdir(d, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(e, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := renameNoReplace(d, e); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("rename over an empty folder: %v, want ErrExist", err)
	}
	c := filepath.Join(tmp, "c")
	if err := renameNoReplace(a, c); err != nil || readFile(t, c) != "A" || exists(a) {
		t.Fatalf("plain rename failed: %v", err)
	}
	if err := renameChecked(c, b); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("renameChecked over an existing file: %v", err)
	}
}

func TestHowToEmptyAndAvailable(t *testing.T) {
	if HowToEmpty() == "" {
		t.Fatal("HowToEmpty is empty")
	}
	switch runtime.GOOS {
	case "darwin", "windows", "linux", "freebsd":
		if !Available() {
			t.Fatal("Available() = false on a supported system")
		}
	}
}

func TestSHFileOpLayout64(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		t.Skip("64-bit layout is checked on 64-bit hosts")
	}
	var s shFileOpStruct64
	checks := []struct {
		name      string
		got, want uintptr
	}{
		{"size", unsafe.Sizeof(s), 56},
		{"hwnd", unsafe.Offsetof(s.hwnd), 0},
		{"wFunc", unsafe.Offsetof(s.wFunc), 8},
		{"pFrom", unsafe.Offsetof(s.pFrom), 16},
		{"pTo", unsafe.Offsetof(s.pTo), 24},
		{"fFlags", unsafe.Offsetof(s.fFlags), 32},
		{"fAnyOperationsAborted", unsafe.Offsetof(s.fAnyOperationsAborted), 36},
		{"hNameMappings", unsafe.Offsetof(s.hNameMappings), 40},
		{"lpszProgressTitle", unsafe.Offsetof(s.lpszProgressTitle), 48},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s = %d, want %d", c.name, c.got, c.want)
		}
	}
}

func TestSHFileOpPacked32(t *testing.T) {
	b := newPacked32(foDelete, 0x11223344, recycleFlags)
	if len(b) != 30 {
		t.Fatalf("size %d, want 30", len(b))
	}
	want := map[int]byte{
		0: 0, 1: 0, 2: 0, 3: 0, // hwnd
		4: 3, 5: 0, 6: 0, 7: 0, // wFunc = FO_DELETE
		8: 0x44, 9: 0x33, 10: 0x22, 11: 0x11, // pFrom
		12: 0, 13: 0, 14: 0, 15: 0, // pTo
		16: byte(recycleFlags & 0xFF), 17: byte(recycleFlags >> 8), // fFlags (WORD)
	}
	for i, v := range want {
		if b[i] != v {
			t.Errorf("byte %d = %#x, want %#x", i, b[i], v)
		}
	}
	for i := 18; i < 30; i++ {
		if b[i] != 0 {
			t.Errorf("byte %d = %#x, want 0", i, b[i])
		}
	}
	if b.aborted() {
		t.Fatal("aborted before the call")
	}
	b.setHwnd(0xA1B2C3D4)
	if b[0] != 0xD4 || b[3] != 0xA1 || b[4] != 3 {
		t.Fatalf("hwnd not written at offset 0: % x", b[:8])
	}
	b[off32Aborted] = 1
	if !b.aborted() {
		t.Fatal("aborted flag not read from offset 18")
	}
}

func TestRecycleFlags(t *testing.T) {
	// FOF_NO_CONNECTED_ELEMENTS (0x2000) keeps Windows from also taking a
	// web page's "_files" folder (or the page, for the folder) along.
	if fofNoConnectedElements != 0x2000 || fofWantNukeWarning != 0x4000 {
		t.Fatal("wrong flag values")
	}
	for _, f := range []int{fofAllowUndo, fofNoConfirmation, fofNoErrorUI, fofSilent, fofWantNukeWarning, fofNoConnectedElements} {
		if recycleFlags&f == 0 {
			t.Errorf("flag %#x missing", f)
		}
	}
	if recycleFlags > 0xFFFF {
		t.Fatal("flags do not fit FILEOP_FLAGS (a WORD)")
	}
}

func TestDoubleNUL(t *testing.T) {
	tests := []struct{ in, want []uint16 }{
		{[]uint16{'a', 0}, []uint16{'a', 0, 0}},
		{[]uint16{'a'}, []uint16{'a', 0, 0}},
		{nil, []uint16{0, 0}},
	}
	for _, tc := range tests {
		got := doubleNULTerminated(append([]uint16(nil), tc.in...))
		if len(got) != len(tc.want) {
			t.Fatalf("%v -> %v, want %v", tc.in, got, tc.want)
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Fatalf("%v -> %v, want %v", tc.in, got, tc.want)
			}
		}
	}
}

func TestSHErrorText(t *testing.T) {
	for _, c := range []uintptr{2, 5, 0x20, 0x75, 0x78, 0x7C, 0x402, 0x12345} {
		if shErrorText(c) == "" {
			t.Errorf("no text for %#x", c)
		}
	}
	if got := shErrorText(0xABC); got != "Windows error code 0xABC" {
		t.Errorf("unknown code text = %q", got)
	}
	// Microsoft's table of SHFileOperation return values.
	for code, want := range map[uintptr]string{
		0x74: "top folder", 0x81: "too long", 0xB7: "too long", 0x85: "too large",
		0x86: "CD or DVD", 0x87: "CD or DVD", 0x88: "CD or DVD",
	} {
		if got := shErrorText(code); !strings.Contains(got, want) {
			t.Errorf("shErrorText(%#x) = %q, want it to mention %q", code, got, want)
		}
	}
}
