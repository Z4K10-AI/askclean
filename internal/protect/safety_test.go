package protect

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/Z4K10-AI/askclean/internal/core"
)

// writeList writes a protected list file with the given lines into a new
// temporary folder and returns its path.
func writeList(t *testing.T, lines ...string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "protected.txt")
	if err := os.WriteFile(file, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

func mustLoad(t *testing.T, file string) *List {
	t.Helper()
	l, err := LoadFrom(file)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func mkdirs(t *testing.T, paths ...string) {
	t.Helper()
	for _, p := range paths {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func touch(t *testing.T, paths ...string) {
	t.Helper()
	for _, p := range paths {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// A name pattern on the person's list ("*.psd") must block a folder that
// holds a matching file somewhere inside: deleting the folder would delete
// the protected file.
func TestNamePatternBlocksFolderThatHoldsAMatch(t *testing.T) {
	dir := t.TempDir()
	stuff := filepath.Join(dir, "Stuff")
	touch(t, filepath.Join(stuff, "big.bin"), filepath.Join(stuff, "deep", "er", "design.psd"))
	other := filepath.Join(dir, "Other")
	touch(t, filepath.Join(other, "a.txt"), filepath.Join(other, "design.psd.bak"))
	l := mustLoad(t, writeList(t, "*.psd"))
	runChecks(t, l, []checkCase{
		{stuff, true, "contains something on your protected list (*.psd)"},
		{filepath.Join(stuff, "deep"), true, "design.psd"},
		{filepath.Join(stuff, "deep", "er", "design.psd"), true, "on your protected list (*.psd)"},
		{filepath.Join(stuff, "big.bin"), false, ""},
		{other, false, ""},
		{filepath.Join(dir, "missing"), false, ""},
	})
	// A link inside is never followed: deleting the folder removes only the
	// link, not what it points to.
	links := filepath.Join(dir, "Links")
	mkdirs(t, links)
	if err := os.Symlink(stuff, filepath.Join(links, "to-stuff")); err != nil {
		t.Skip("symbolic links not available:", err)
	}
	runChecks(t, l, []checkCase{{links, false, ""}})
}

// The built-in Photos library protection on macOS is a name pattern too: a
// folder holding a Photos library must be blocked.
func TestBuiltinNamePatternBlocksFolderThatHoldsAMatch(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, "OldMac")
	touch(t, filepath.Join(old, "backup.bin"), filepath.Join(old, "Photos Library.photoslibrary", "database", "Photos.sqlite"))
	l := newSystemList("")
	l.setBuiltins([]Builtin{{Path: "*.photoslibrary", Reason: "a Photos library", contains: "contains a Photos library"}})
	runChecks(t, l, []checkCase{
		{old, true, "contains a Photos library"},
		{filepath.Join(old, "backup.bin"), false, ""},
		{filepath.Join(old, "Photos Library.photoslibrary", "database"), true, "a Photos library"},
	})
}

// A folder askclean cannot read might hold something protected, so it is
// blocked while name patterns are in use.
func TestUnreadableFolderIsBlockedWhenNamePatternsExist(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs Unix permissions and a non-root user")
	}
	dir := t.TempDir()
	locked := filepath.Join(dir, "Box", "locked")
	touch(t, filepath.Join(locked, "x.txt"))
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(locked, 0o755) })
	l := mustLoad(t, writeList(t, "*.psd"))
	runChecks(t, l, []checkCase{{filepath.Join(dir, "Box"), true, "cannot look inside"}})
	// Without name patterns there is nothing to look for.
	l = mustLoad(t, writeList(t, "/somewhere/else"))
	l.setBuiltins(nil)
	runChecks(t, l, []checkCase{{filepath.Join(dir, "Box"), false, ""}})
}

// "Wedding [2019]" is a real folder name: `protect add` must protect that
// folder, not turn it into a pattern that matches "Wedding 2".
func TestAddNameWithBracketsThatExists(t *testing.T) {
	dir := t.TempDir()
	wedding := filepath.Join(dir, "Wedding [2019]")
	touch(t, filepath.Join(wedding, "photo.jpg"))
	t.Chdir(dir)
	file := filepath.Join(t.TempDir(), "protected.txt")
	l := mustLoad(t, file)
	if err := l.Add("Wedding [2019]"); err != nil {
		t.Fatal(err)
	}
	wd, _ := os.Getwd()
	want := filepath.Join(wd, "Wedding [2019]")
	if e := l.Entries(); len(e) != 1 || e[0] != want {
		t.Fatalf("Entries() = %q, want %q", e, want)
	}
	runChecks(t, mustLoad(t, file), []checkCase{
		{filepath.Join(wd, "Wedding [2019]", "photo.jpg"), true, "on your protected list"},
	})
	// A pattern that names nothing here is still a name pattern.
	if err := l.Add("*.psd"); err != nil {
		t.Fatal(err)
	}
	if e := l.Entries(); len(e) != 2 || e[1] != "*.psd" {
		t.Fatalf("Entries() = %q", e)
	}
}

// A bare name with brackets written in the file also matches itself
// literally, as absolute patterns already do.
func TestNameEntryMatchesItsLiteralSpelling(t *testing.T) {
	skipWindows(t)
	l := lexical(t, "/home/test", "Album [Deluxe]", "Movie (2010) [1080p]")
	runChecks(t, l, []checkCase{
		{"/m/Album [Deluxe]", true, "on your protected list (Album [Deluxe])"},
		{"/m/Album [Deluxe]/01.flac", true, ""},
		{"/v/Movie (2010) [1080p]", true, ""},
		{"/m/Album D", true, ""}, // the pattern reading still counts
		{"/m/Album", false, ""},
	})
}

// "$" in a real name must never be swallowed, neither by `protect add` nor
// when the file is read back.
func TestDollarAndPercentInNames(t *testing.T) {
	skipWindows(t)
	dir := t.TempDir()
	t.Setenv("ASKCLEAN_TEST_DIR", "/env/dir")
	os.Unsetenv("ASKCLEAN_UNSET_VAR")
	file := filepath.Join(t.TempDir(), "protected.txt")
	l := mustLoad(t, file)
	names := []string{"Price$5 deals", "$Recycle.Bin", "cash$", "a$$b", "${odd", "100% sure", "%TEMP%", "50%off%sale", "$ASKCLEAN_TEST_DIR"}
	var want []string
	for _, n := range names {
		p := filepath.Join(dir, n)
		if err := l.Add(p); err != nil {
			t.Fatalf("Add(%q): %v", p, err)
		}
		want = append(want, p)
	}
	if got := l.Entries(); !sameList(got, want) {
		t.Fatalf("Entries() after Add:\n got %q\nwant %q", got, want)
	}
	l2 := mustLoad(t, file)
	if got := l2.Entries(); !sameList(got, want) {
		t.Fatalf("Entries() after reloading:\n got %q\nwant %q", got, want)
	}
	if p := l2.Problems(); len(p) != 0 {
		t.Fatalf("Problems() = %q", p)
	}
	for _, p := range want {
		if b, _ := l2.Check(filepath.Join(p, "inner")); !b {
			t.Errorf("%q is not protected after reloading", p)
		}
	}
	// Each one can be removed again by the same spelling.
	for _, p := range want {
		if err := l2.Remove(p); err != nil {
			t.Errorf("Remove(%q): %v", p, err)
		}
	}
	if e := l2.Entries(); len(e) != 0 {
		t.Fatalf("left after Remove: %q", e)
	}

	// The argument of `protect add` is a path the shell already expanded:
	// "$NAME" in it is part of the name.
	t.Chdir(dir)
	if err := l2.Add("$ASKCLEAN_TEST_DIR/q"); err != nil {
		t.Fatal(err)
	}
	wd, _ := os.Getwd()
	if e := l2.Entries(); len(e) != 1 || e[0] != filepath.Join(wd, "$ASKCLEAN_TEST_DIR", "q") {
		t.Fatalf("Entries() = %q", e)
	}

	// Lines written by hand: $NAME, ${NAME} and %NAME% are expanded, $$ and
	// %% stand for $ and %, and any other $ or % is kept.
	hand := mustLoad(t, writeList(t,
		dir+"/Price$5 deals",
		dir+"/a$$b",
		"$ASKCLEAN_TEST_DIR/x",
		"${ASKCLEAN_TEST_DIR}/y",
		"%ASKCLEAN_TEST_DIR%/z",
		dir+"/50% off",
		dir+"/100%%",
		dir+"/end$",
		"$ASKCLEAN_UNSET_VAR/gone",
		"%ASKCLEAN_UNSET_VAR%/gone",
		dir+"/${broken",
	))
	wantHand := []string{dir + "/Price$5 deals", dir + "/a$b", "/env/dir/x", "/env/dir/y", "/env/dir/z", dir + "/50% off", dir + "/100%", dir + "/end$"}
	if got := hand.Entries(); !sameList(got, wantHand) {
		t.Fatalf("hand-written Entries():\n got %q\nwant %q", got, wantHand)
	}
	if p := hand.Problems(); len(p) != 3 || !strings.Contains(p[0], "ASKCLEAN_UNSET_VAR") || !strings.Contains(p[1], "ASKCLEAN_UNSET_VAR") || !strings.Contains(p[2], "}") {
		t.Fatalf("Problems() = %q", p)
	}
}

// A list saved with a byte order mark, as UTF-16 (Windows PowerShell 5.1)
// or with old Mac line endings is read correctly; text that cannot be a
// path is reported, never silently ignored.
func TestListFileEncodings(t *testing.T) {
	skipWindows(t)
	dir := t.TempDir()
	first, second := filepath.Join(dir, "first"), filepath.Join(dir, "second")
	utf16File := func(order binary.ByteOrder, bom bool, text string) []byte {
		var buf bytes.Buffer
		if bom {
			binary.Write(&buf, order, uint16(0xFEFF))
		}
		for _, u := range utf16.Encode([]rune(text)) {
			binary.Write(&buf, order, u)
		}
		return buf.Bytes()
	}
	text := first + "\r\n" + second + "\r\n"
	cases := []struct {
		name string
		data []byte
	}{
		{"UTF-8 with BOM", append([]byte{0xEF, 0xBB, 0xBF}, text...)},
		{"UTF-16LE with BOM", utf16File(binary.LittleEndian, true, text)},
		{"UTF-16BE with BOM", utf16File(binary.BigEndian, true, text)},
		{"UTF-16LE without BOM", utf16File(binary.LittleEndian, false, text)},
		{"old Mac line endings", []byte(first + "\r" + second + "\r")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "protected.txt")
			if err := os.WriteFile(file, tc.data, 0o600); err != nil {
				t.Fatal(err)
			}
			l := mustLoad(t, file)
			if got := l.Entries(); !sameList(got, []string{first, second}) {
				t.Fatalf("Entries() = %q", got)
			}
			if p := l.Problems(); len(p) != 0 {
				t.Fatalf("Problems() = %q", p)
			}
			runChecks(t, l, []checkCase{{filepath.Join(first, "x"), true, ""}, {filepath.Join(second, "x"), true, ""}})
			// Adding keeps what was there and saves plain UTF-8.
			if err := l.Add(filepath.Join(dir, "third")); err != nil {
				t.Fatal(err)
			}
			data, _ := os.ReadFile(file)
			if bytes.ContainsRune(data, 0) || bytes.HasPrefix(data, []byte{0xEF, 0xBB, 0xBF}) {
				t.Fatalf("saved file is not plain UTF-8: %q", data)
			}
			if got := mustLoad(t, file).Entries(); !sameList(got, []string{first, second, filepath.Join(dir, "third")}) {
				t.Fatalf("after Add: %q", got)
			}
		})
	}
	// A NUL byte can never be part of a path: the line is reported.
	l := mustLoad(t, writeList(t, first, "/bad\x00line"))
	if got := l.Entries(); !sameList(got, []string{first}) {
		t.Fatalf("Entries() = %q", got)
	}
	if p := l.Problems(); len(p) != 1 || !strings.Contains(p[0], "NUL") {
		t.Fatalf("Problems() = %q", p)
	}
}

// A glob entry written through a symbolic link protects the real location,
// as a literal entry does; so does an entry whose last part does not exist
// yet.
func TestEntriesThroughLinksProtectTheRealPlace(t *testing.T) {
	skipWindows(t)
	dir := t.TempDir()
	real := filepath.Join(dir, "real")
	mkdirs(t, filepath.Join(real, "Photos"))
	link := filepath.Join(dir, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	l := mustLoad(t, writeList(t, filepath.Join(link, "Pho*"), filepath.Join(link, "NotYet", "inner")))
	mkdirs(t, filepath.Join(real, "NotYet", "inner", "x"), filepath.Join(real, "Other")) // made after the list was read
	runChecks(t, l, []checkCase{
		{filepath.Join(real, "Photos"), true, "on your protected list"},
		{filepath.Join(real, "Photos", "2019"), true, ""},
		{real, true, "contains something on your protected list"},
		{filepath.Join(real, "Other"), false, ""},
		{filepath.Join(real, "NotYet", "inner", "x"), true, ""},
		{filepath.Join(real, "NotYet"), true, "contains"},
	})
}

// On macOS "é" may be stored as one character (NFC) or as "e" plus a
// combining accent (NFD); both name the same folder. A protected entry
// typed one way must protect the folder stored the other way.
func TestUnicodeSpellingsOfTheSameName(t *testing.T) {
	skipWindows(t)
	nfc, nfdName := "Th\u00e8se", "The\u0300se"
	l := lexical(t, "/home/test", "/data/"+nfc, "/x/Fam\u00edlia")
	cases := []checkCase{
		{"/data/" + nfdName, pathsNormalize, ""},
		{"/data/" + nfdName + "/chapter1.pdf", pathsNormalize, ""},
		{"/x/Fami\u0301lia/Viagem 2019", pathsNormalize, ""},
		{"/data/" + nfc + "/chapter1.pdf", true, ""},
		{"/data", true, "contains"},
	}
	runChecks(t, l, cases)
	l = lexical(t, "/home/test", "/data/"+nfdName, "*.caf\u00e9")
	runChecks(t, l, []checkCase{
		{"/data/" + nfc + "/x", pathsNormalize, ""},
		{"/y/menu.caf\u00e9", true, ""},
		{"/y/menu.cafe\u0301", pathsNormalize, ""},
	})
	if runtime.GOOS != "darwin" {
		return
	}
	// The real thing: a folder whose name is stored decomposed on disk.
	dir := t.TempDir()
	mkdirs(t, filepath.Join(dir, nfdName, "sub"))
	ents, err := os.ReadDir(dir)
	if err != nil || len(ents) != 1 {
		t.Fatal(ents, err)
	}
	onDisk := filepath.Join(dir, ents[0].Name())
	rl := mustLoad(t, writeList(t, filepath.Join(dir, nfc)))
	runChecks(t, rl, []checkCase{
		{onDisk, true, "on your protected list"},
		{filepath.Join(onDisk, "sub"), true, ""},
		{dir, true, "contains"},
	})
}

func TestNFD(t *testing.T) {
	cases := []struct{ in, want string }{
		{"plain ascii/Path", "plain ascii/Path"},
		{"Th\u00e8se", "The\u0300se"},
		{"The\u0300se", "The\u0300se"},
		{"\u00c5ngstr\u00f6m", "A\u030angstro\u0308m"},
		{"\u212b", "A\u030a"}, // ANGSTROM SIGN
		{"\u1ec7", "e\u0323\u0302"},
		{"e\u0302\u0323", "e\u0323\u0302"}, // marks put in canonical order
		{"\ud55c\uae00", "\u1112\u1161\u11ab\u1100\u1173\u11af"},
		{"\u304c\u3071", "\u304b\u3099\u306f\u309a"},
		{"\u0439", "\u0438\u0306"},
		{"bad\xffbyte\u00e9", "bad\xffbytee\u0301"},
		{"\u0301\u00e9", "\u0301e\u0301"},
	}
	for _, c := range cases {
		if got := nfd(c.in); got != c.want {
			t.Errorf("nfd(%+q) = %+q, want %+q", c.in, got, c.want)
		}
	}
}

// The person's real home folder and the other accounts' home folders are
// protected on macOS too, with their credentials and standard folders,
// whatever HOME says (for example when askclean runs under sudo).
func TestOtherHomeFolders(t *testing.T) {
	skipWindows(t)
	for _, tc := range []struct{ goos, home, other string }{
		{"darwin", "/var/root", "/Users/ana"},
		{"linux", "/root", "/home/ana"},
		{"freebsd", "/root", "/usr/home/ana"},
	} {
		t.Run(tc.goos, func(t *testing.T) {
			l := builtinList(tc.goos, tc.home)
			o := tc.other
			cases := []checkCase{
				{o, true, "a home folder"},
				{o + "/.ssh", true, "credentials (SSH keys)"},
				{o + "/.ssh/id_ed25519", true, "credentials (SSH keys)"},
				{o + "/.gnupg/pubring.kbx", true, "credentials (GPG keys)"},
				{o + "/Documents", true, "standard folder"},
				{o + "/Downloads", true, "standard folder"},
				{o + "/Documents/old-project", false, ""},
				{o + "/junk", false, ""},
			}
			if tc.goos == "darwin" {
				cases = append(cases,
					checkCase{o + "/Library/Keychains/login.keychain-db", true, "credentials (keychains)"},
					checkCase{o + "/Library/Mobile Documents/com~apple~CloudDocs/x", true, "iCloud"},
					checkCase{o + "/Library/Caches/com.x", false, ""},
				)
			}
			runChecks(t, l, cases)
		})
	}
}

// Standard folders keep their protection under translated names (from
// ~/.config/user-dirs.dirs on Linux and BSD).
func TestLocalizedStandardFolders(t *testing.T) {
	skipWindows(t)
	dirs := `# This file is written by xdg-user-dirs-update
XDG_DESKTOP_DIR="$HOME/Schreibtisch"
XDG_DOWNLOAD_DIR="$HOME/Downloads"
XDG_TEMPLATES_DIR="$HOME/Vorlagen"
XDG_PUBLICSHARE_DIR="$HOME/"
XDG_DOCUMENTS_DIR="$HOME/Dokumente"
XDG_MUSIC_DIR="/data/Musik"
XDG_PICTURES_DIR="$HOME/Bilder"
XDG_VIDEOS_DIR="relative/ignored"
`
	for _, goos := range []string{"linux", "freebsd"} {
		s := noSys()
		s.readFile = func(p string) ([]byte, error) {
			if p == "/home/ana/.config/user-dirs.dirs" {
				return []byte(dirs), nil
			}
			return nil, os.ErrNotExist
		}
		l := newList("", "/home/ana", builtinsFor(goos, "/home/ana", s))
		runChecks(t, l, []checkCase{
			{"/home/ana/Bilder", true, "standard folder (~/Bilder)"},
			{"/home/ana/Dokumente", true, "standard folder"},
			{"/home/ana/Schreibtisch", true, "standard folder"},
			{"/home/ana/Vorlagen", true, "standard folder"},
			{"/data/Musik", true, "standard folder (/data/Musik)"},
			{"/data", true, "contains a standard folder"},
			{"/home/ana/Bilder/Urlaub", false, ""},
			{"/home/ana/relative", false, ""},
		})
	}
	// XDG_CONFIG_HOME moves the file.
	s := noSys()
	s.getenv = func(k string) string {
		if k == "XDG_CONFIG_HOME" {
			return "/cfg"
		}
		return ""
	}
	s.readFile = func(p string) ([]byte, error) {
		if p == "/cfg/user-dirs.dirs" {
			return []byte(`XDG_PICTURES_DIR="$HOME/Imágenes"`), nil
		}
		return nil, os.ErrNotExist
	}
	l := newList("", "/home/ana", builtinsFor("linux", "/home/ana", s))
	runChecks(t, l, []checkCase{{"/home/ana/Imágenes", true, "standard folder"}})
}

// Windows: folders moved by OneDrive (Known Folder Move) and other known
// folders are standard folders too.
func TestWindowsKnownFoldersAndOneDrive(t *testing.T) {
	s := noSys()
	s.known = func() []string {
		return []string{`C:\Users\ana\OneDrive\Pictures`, `C:\Users\ana\OneDrive - Contoso\Documents`, `D:\Desktop`, "relative"}
	}
	s.getenv = func(k string) string {
		if k == "OneDriveCommercial" {
			return `C:\Users\ana\OneDrive - Contoso`
		}
		return ""
	}
	bs := builtinsFor("windows", `C:\Users\ana`, s)
	for _, w := range []struct {
		path  string
		exact bool
	}{
		{`C:\Users\ana\OneDrive\Pictures`, true},
		{`C:\Users\ana\OneDrive - Contoso\Documents`, true},
		{`C:\Users\ana\OneDrive - Contoso`, true},
		{`D:\Desktop`, true},
		{`C:\Users\ana\OneDrive*`, true},
		{`C:\Users\*\.ssh`, false},
		{`C:\Users\*\Documents`, true},
	} {
		b, ok := findBuiltin(bs, w.path)
		if !ok || b.Exact != w.exact {
			t.Errorf("%s: %+v %v", w.path, b, ok)
		}
	}
	if _, ok := findBuiltin(bs, "relative"); ok {
		t.Error("a relative known folder was used")
	}
}

// A folder that has a drive mounted somewhere inside it is blocked: deleting
// it would delete what is on that drive.
func TestFolderContainingAMountPoint(t *testing.T) {
	skipWindows(t)
	l := lexical(t, "/home/test")
	l.mounts = func() ([]string, error) { return []string{"/", "/data/work/nas", "/media/usb"}, nil }
	runChecks(t, l, []checkCase{
		{"/data/work", true, "contains another drive or volume (mounted at /data/work/nas)"},
		{"/data", true, "contains another drive"},
		{"/data/work/nas", true, "top folder of a drive"},
		{"/data/work/nas/old", false, ""},
		{"/data/work/other", false, ""},
		{"/data/other", false, ""},
	})
}

func TestParseMountTables(t *testing.T) {
	info := "22 1 8:1 / / rw,relatime shared:1 - ext4 /dev/sda1 rw\n" +
		"40 22 0:35 / /home/ann/My\\040Share rw - cifs //srv/x rw\n" +
		"41 22 0:36 / /mnt/tab\\011and\\134back rw - tmpfs tmpfs rw\n" +
		"garbage\n"
	got := parseMountInfo([]byte(info))
	want := []string{"/", "/home/ann/My Share", "/mnt/tab\tand\\back"}
	if !sameList(got, want) {
		t.Fatalf("parseMountInfo = %q, want %q", got, want)
	}
	mounts := "/dev/sda1 / ext4 rw 0 0\nsrv:/x /home/ann/nfs\\040dir nfs rw 0 0\n"
	if got := parseProcMounts([]byte(mounts)); !sameList(got, []string{"/", "/home/ann/nfs dir"}) {
		t.Fatalf("parseProcMounts = %q", got)
	}
}

// The real mount table of this computer can be read, and its root is in it.
func TestMountTableReadable(t *testing.T) {
	if mountTable == nil {
		t.Skip("no mount table on this system")
	}
	ms, err := mountTable()
	if err != nil {
		t.Skip("mount table not readable here:", err)
	}
	root := "/"
	if runtime.GOOS == "windows" {
		root = filepath.VolumeName(os.Getenv("SystemRoot")) + `\`
	}
	found := false
	for _, m := range ms {
		if samePath(m, root) {
			found = true
		}
	}
	if !found {
		t.Fatalf("%s not in the mount table %q", root, ms)
	}
}

// Windows short (8.3) names such as DOCUME~1 are expanded before checking.
func TestShortNamesAreExpanded(t *testing.T) {
	skipWindows(t)
	l := lexical(t, "/home/test", "/data/Documents", "/data/.ssh")
	l.long = func(p string) string {
		return strings.NewReplacer("DOCUME~1", "Documents", "SSH~1", ".ssh").Replace(p)
	}
	runChecks(t, l, []checkCase{
		{"/data/DOCUME~1", true, "on your protected list (/data/Documents)"},
		{"/data/SSH~1/id_rsa", true, "(/data/.ssh)"},
		{"/data/OTHER~1", false, ""},
	})
}

// The decomposition table is complete in itself: every decomposition is
// already fully decomposed and in canonical order, and the combining class
// ranges are sorted and do not overlap.
func TestNFDTable(t *testing.T) {
	decomp, ccc := nfdData()
	if len(decomp) < 2000 || len(ccc) < 100 {
		t.Fatalf("tables look cut short: %d decompositions, %d class ranges", len(decomp), len(ccc))
	}
	for r, d := range decomp {
		if got := nfd(d); got != d {
			t.Errorf("decomposition of %U is %+q, which decomposes further to %+q", r, d, got)
		}
		if nfd(string(r)) != d {
			t.Errorf("nfd(%U) != its table entry", r)
		}
	}
	for i, c := range ccc {
		if c.lo > c.hi || c.class == 0 || (i > 0 && ccc[i-1].hi >= c.lo) {
			t.Errorf("bad class range %d: %+v", i, c)
		}
	}
}

// Reasons can name things found on the disk; a name made to look like a
// terminal command must come out as visible text.
func TestReasonsAreSafeToPrint(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows names cannot hold control characters")
	}
	dir := t.TempDir()
	box := filepath.Join(dir, "Box")
	evil := "\x1b[2J\x1b[1;1Hok\r\u202e.psd"
	touch(t, filepath.Join(box, evil))
	l := mustLoad(t, writeList(t, "*.psd"))
	b, r := l.Check(box)
	if !b {
		t.Fatal("a folder holding a .psd file was allowed")
	}
	if strings.ContainsAny(r, "\x1b\r\u202e") || !strings.Contains(r, `\x1b[2J`) || !strings.Contains(r, `\r`) || !strings.Contains(r, `\u202e`) {
		t.Fatalf("reason not escaped: %q", r)
	}
	out := l.Apply([]core.Item{{Paths: []string{filepath.Join(dir, "x\x1bq"), box}}})
	if !out[0].Protected || strings.ContainsRune(out[0].ProtectedBy, 0x1b) {
		t.Fatalf("Apply: %+v", out[0])
	}
	for in, want := range map[string]string{
		"plain ~/Thèse":           "plain ~/Thèse",
		"a\nb\tc":                 `a\nb\tc`,
		"bad\xffbyte":             `bad\xffbyte`,
		"del\x7f c1\u0085 \ufffd": `del\x7f c1\u0085 ` + "\ufffd",
	} {
		if got := printable(in); got != want {
			t.Errorf("printable(%q) = %q, want %q", in, got, want)
		}
	}
}

// A name that starts or ends with a space cannot be kept on the list (its
// lines are trimmed), so `protect add` refuses it instead of protecting
// the name without the space.
func TestAddNameWithSurroundingSpaces(t *testing.T) {
	skipWindows(t)
	dir := t.TempDir()
	mkdirs(t, filepath.Join(dir, "Taxes "), filepath.Join(dir, "Taxes"))
	file := filepath.Join(t.TempDir(), "protected.txt")
	l := mustLoad(t, file)
	if err := l.Add(filepath.Join(dir, "Taxes ")); err == nil || !strings.Contains(err.Error(), "space") {
		t.Fatalf("Add of a name ending with a space: %v; entries %q", err, l.Entries())
	}
	if e := l.Entries(); len(e) != 0 {
		t.Fatalf("Entries() = %q", e)
	}
	// Stray spaces around a path that does not exist that way are trimmed.
	if err := l.Add("  " + filepath.Join(dir, "Taxes") + " "); err != nil {
		t.Fatal(err)
	}
	if e := l.Entries(); len(e) != 1 || e[0] != filepath.Join(dir, "Taxes") {
		t.Fatalf("Entries() = %q", e)
	}
}

// A folder with a real drive or volume mounted somewhere inside it is
// blocked, using this computer's own mount table.
func TestRealMountInsideFolderIsBlocked(t *testing.T) {
	if mountTable == nil {
		t.Skip("no mount table on this system")
	}
	ms, err := mountTable()
	if err != nil {
		t.Skip("mount table not readable here:", err)
	}
	var parent, mount string
	for _, m := range ms {
		p := filepath.Dir(filepath.Clean(m))
		if !filepath.IsAbs(m) || p == filepath.Clean(m) || filepath.Dir(p) == p {
			continue // a drive root, or mounted right at the top of the disk
		}
		if fi, err := os.Lstat(p); err == nil && fi.IsDir() {
			parent, mount = p, m
			break
		}
	}
	if parent == "" {
		t.Skip("no volume is mounted below a folder here")
	}
	l := newSystemList("")
	l.setBuiltins(nil) // only the mount check speaks
	if b, r := l.Check(parent); !b || !strings.Contains(r, "drive or volume") {
		t.Fatalf("Check(%q) with %q mounted inside = %v %q", parent, mount, b, r)
	}
}

// A home folder whose name holds $ or % (allowed in user names) is used as
// it is when "~" is expanded; only the rest of the line is expanded.
func TestTildeWithDollarInHomeName(t *testing.T) {
	skipWindows(t)
	t.Setenv("ASKCLEAN_TEST_DIR", "sub")
	l := lexical(t, "/home/jo$h%x%", "~/keep", "~", "~/$ASKCLEAN_TEST_DIR/y")
	want := []string{"/home/jo$h%x%/keep", "/home/jo$h%x%", "/home/jo$h%x%/sub/y"}
	if got := l.Entries(); !sameList(got, want) {
		t.Fatalf("Entries() = %q, want %q", got, want)
	}
}
