package protect

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Z4K10-AI/askclean/internal/core"
)

// TestMain points the home folder and the config folder at a throwaway
// folder for the whole package, so no test can read or write the real
// protected list or depend on the real home folder.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "askclean-protect-test-")
	if err != nil {
		panic(err)
	}
	home := filepath.Join(dir, "home")
	cfg := filepath.Join(dir, "config")
	for _, d := range []string{home, cfg} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			panic(err)
		}
	}
	homeDir = func() string { return home }
	userConfigDir = func() (string, error) { return cfg, nil }
	// Nothing may come from the real person's settings (user-dirs.dirs).
	for _, v := range []string{"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME"} {
		os.Unsetenv(v)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func skipWindows(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("these cases use Unix-style paths")
	}
}

// lexical builds a list with only user entries and no filesystem probing.
func lexical(t *testing.T, home string, lines ...string) *List {
	t.Helper()
	l := newList("", home, nil)
	l.setLines(lines)
	if p := l.Problems(); len(p) > 0 {
		t.Fatalf("unexpected problems: %v", p)
	}
	return l
}

type checkCase struct {
	path    string
	blocked bool
	reason  string // substring the reason must contain ("" = any)
}

func runChecks(t *testing.T, l *List, cases []checkCase) {
	t.Helper()
	for _, c := range cases {
		blocked, reason := l.Check(c.path)
		if blocked != c.blocked {
			t.Errorf("Check(%q) = %v (%q), want %v", c.path, blocked, reason, c.blocked)
			continue
		}
		if blocked && reason == "" {
			t.Errorf("Check(%q): blocked without a reason", c.path)
		}
		if !blocked && reason != "" {
			t.Errorf("Check(%q): not blocked but reason %q", c.path, reason)
		}
		if c.reason != "" && !strings.Contains(reason, c.reason) {
			t.Errorf("Check(%q) reason = %q, want it to contain %q", c.path, reason, c.reason)
		}
	}
}

func TestUserEntryRelations(t *testing.T) {
	skipWindows(t)
	l := lexical(t, "/home/test", "/data/projects/app", "/srv/keep", "/home/test/work/site")
	runChecks(t, l, []checkCase{
		{"/data/projects/app", true, "on your protected list (/data/projects/app)"},
		{"/data/projects/app/", true, "on your protected list"},
		{"/data/projects/app/node_modules", true, "on your protected list (/data/projects/app)"},
		{"/data/projects/app/a/b/c.txt", true, ""},
		{"/data/projects", true, "contains something on your protected list (/data/projects/app)"},
		{"/data", true, "contains something"},
		{"/", true, "top folder"},
		{"/data/projects/apple", false, ""},
		{"/data/projects/ap", false, ""},
		{"/data/projects/other", false, ""},
		{"/data/other/app", false, ""},
		{"/srv/keep/x/y", true, "(/srv/keep)"},
		{"/srv/keeper", false, ""},
		{"/home/test/work/site/index.html", true, "on your protected list (~/work/site)"},
		{"/home/test/work", true, "contains something on your protected list (~/work/site)"},
		{"/home/test/other", false, ""},
		{"/data/projects/app/../other", false, ""},
		{"/data/projects/other/../app", true, ""},
	})
}

func TestCaseSensitivity(t *testing.T) {
	skipWindows(t)
	l := lexical(t, "/home/test", "/Data/Projects/App")
	if pathsIgnoreCase {
		runChecks(t, l, []checkCase{
			{"/data/projects/app", true, ""},
			{"/DATA/PROJECTS/APP/x", true, ""},
			{"/dAtA", true, "contains"},
			{"/data/projects/apps", false, ""},
		})
	} else {
		runChecks(t, l, []checkCase{
			{"/Data/Projects/App/x", true, ""},
			{"/data/projects/app", false, ""},
			{"/data", false, ""},
		})
	}
}

func TestGlobEntries(t *testing.T) {
	skipWindows(t)
	tests := []struct {
		name  string
		entry string
		cases []checkCase
	}{
		{"star in the middle", "/data/*/secret", []checkCase{
			{"/data/x/secret", true, "on your protected list (/data/*/secret)"},
			{"/data/yy/secret/file.txt", true, ""},
			{"/data/x", true, "contains something on your protected list (/data/*/secret)"},
			{"/data", true, "contains"},
			{"/data/x/other", false, ""},
			{"/data/x/secrets", false, ""},
			{"/other/x/secret", false, ""},
			{"/other", false, ""},
		}},
		{"file pattern", "/data/photos/*.raw", []checkCase{
			{"/data/photos/a.raw", true, ""},
			{"/data/photos/a.jpg", false, ""},
			{"/data/photos", true, "contains"},
			{"/data/photos/sub/a.raw", false, ""},
		}},
		{"question mark and class", "/data/[ab]x?", []checkCase{
			{"/data/ax1", true, ""},
			{"/data/bxz/inner", true, ""},
			{"/data/cx1", false, ""},
			{"/data/ax", false, ""},
		}},
		{"brackets that are a real name", "/data/[draft]", []checkCase{
			{"/data/[draft]", true, ""},
			{"/data/[draft]/notes.txt", true, ""},
			{"/data/d", true, ""}, // the pattern reading: [draft] matches "d"
			{"/data/x", false, ""},
		}},
		{"malformed pattern is literal", "/data/[oops", []checkCase{
			{"/data/[oops", true, ""},
			{"/data/[oops/x", true, ""},
			{"/data", true, "contains"},
			{"/data/o", false, ""},
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runChecks(t, lexical(t, "/home/test", tc.entry), tc.cases)
		})
	}
}

func TestNameEntries(t *testing.T) {
	skipWindows(t)
	l := lexical(t, "/home/test", "*.psd", "secret-stuff")
	runChecks(t, l, []checkCase{
		{"/a/b/design.psd", true, "on your protected list (*.psd)"},
		{"/a/x.psd/inner.txt", true, ""},
		{"/x/secret-stuff", true, "(secret-stuff)"},
		{"/x/secret-stuff/y/z", true, ""},
		{"/a/b", false, ""}, // no looking at the disk in this list (see TestNamePatternBlocksFolderThatHoldsAMatch)
		{"/a/b/design.psd.bak", false, ""},
		{"/x/secret-stuff2", false, ""},
	})
	blocked, _ := l.Check("/a/b/design.PSD")
	if blocked != pathsIgnoreCase {
		t.Errorf("design.PSD blocked = %v, want %v on %s", blocked, pathsIgnoreCase, runtime.GOOS)
	}
}

func TestFileFormat(t *testing.T) {
	skipWindows(t)
	dir := t.TempDir()
	t.Setenv("ASKCLEAN_TEST_DIR", "/env/dir")
	os.Unsetenv("ASKCLEAN_UNSET_VAR")
	file := filepath.Join(dir, "protected.txt")
	content := strings.Join([]string{
		"# a comment",
		"",
		"   ",
		"~/proj",
		"$ASKCLEAN_TEST_DIR/a",
		"${ASKCLEAN_TEST_DIR}/b",
		"%ASKCLEAN_TEST_DIR%/c",
		"$ASKCLEAN_UNSET_VAR/z",
		"  /spaced/path  ",
		"relative/sub",
		"/dup",
		"/dup/",
		"#/commented/out",
		"/windows/line\r",
		"*.key",
		"~",
	}, "\n") + "\n"
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := LoadFrom(file)
	if err != nil {
		t.Fatal(err)
	}
	home := homeDir()
	want := []string{
		filepath.Join(home, "proj"),
		"/env/dir/a",
		"/env/dir/b",
		"/env/dir/c",
		"/spaced/path",
		filepath.Join(home, "relative", "sub"),
		"/dup",
		"/windows/line",
		"*.key",
		home,
	}
	got := l.Entries()
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("Entries():\n got %q\nwant %q", got, want)
	}
	probs := l.Problems()
	if len(probs) != 1 || !strings.Contains(probs[0], "ASKCLEAN_UNSET_VAR") {
		t.Fatalf("Problems() = %q", probs)
	}
	if b, _ := l.Check("/commented/out/x"); b {
		t.Fatal("a commented line protects something")
	}
	if b, _ := l.Check("/z"); b {
		t.Fatal("a line with an unset variable protects /z")
	}
	if b, r := l.Check("/env/dir/c/x"); !b || !strings.Contains(r, "/env/dir/c") {
		t.Fatalf("%%VAR%% line: %v %q", b, r)
	}
	if b, r := l.Check(filepath.Join(home, "proj", "x")); !b || !strings.Contains(r, "~/proj") {
		t.Fatalf("~ line: %v %q", b, r)
	}
}

func TestLoadMissingAndUnreadable(t *testing.T) {
	dir := t.TempDir()
	l, err := LoadFrom(filepath.Join(dir, "nope", "protected.txt"))
	if err != nil || l == nil || len(l.Entries()) != 0 {
		t.Fatalf("missing file: %v %v", l, err)
	}
	if blocked, _ := l.Check(homeDir()); !blocked {
		t.Fatal("built-ins missing when the file is missing")
	}
	// A folder where the file should be cannot be read: error, no list.
	l, err = LoadFrom(dir)
	if err == nil || l != nil {
		t.Fatalf("unreadable file: %v %v", l, err)
	}
	l, err = LoadFrom("")
	if err != nil || l == nil {
		t.Fatalf("empty file name: %v %v", l, err)
	}
}

func TestPathAndLoad(t *testing.T) {
	cfg := t.TempDir()
	old := userConfigDir
	t.Cleanup(func() { userConfigDir = old })
	userConfigDir = func() (string, error) { return cfg, nil }
	want := filepath.Join(cfg, "askclean", "protected.txt")
	if Path() != want {
		t.Fatalf("Path() = %q, want %q", Path(), want)
	}
	if err := os.MkdirAll(filepath.Dir(want), 0o700); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(cfg, "keep-me")
	if err := os.WriteFile(want, []byte(entry+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if e := l.Entries(); len(e) != 1 || e[0] != entry {
		t.Fatalf("Entries() = %q", e)
	}
	userConfigDir = func() (string, error) { return "", errors.New("no config folder") }
	if Path() != "" {
		t.Fatalf("Path() = %q without a config folder", Path())
	}
	l, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Add(filepath.Join(cfg, "x")); err == nil {
		t.Fatal("Add worked with nowhere to save")
	}
}

func TestAddRemoveRoundTrip(t *testing.T) {
	skipWindows(t)
	dir := t.TempDir()
	cfgDir := filepath.Join(dir, "cfg", "askclean")
	file := filepath.Join(cfgDir, "protected.txt")
	home := homeDir()

	l, err := LoadFrom(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Add("~/projects/app"); err != nil {
		t.Fatal(err)
	}
	app := filepath.Join(home, "projects", "app")
	if e := l.Entries(); len(e) != 1 || e[0] != app {
		t.Fatalf("Entries() = %q", e)
	}
	if b, r := l.Check(filepath.Join(app, "node_modules")); !b || r != "on your protected list (~/projects/app)" {
		t.Fatalf("Check after Add: %v %q", b, r)
	}
	fi, err := os.Stat(cfgDir)
	if err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("config folder: %v %v", fi, err)
	}
	fi, err = os.Stat(file)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("list file: %v %v", fi, err)
	}
	data, _ := os.ReadFile(file)
	if !strings.HasPrefix(string(data), "# askclean protected list.") || !strings.HasSuffix(string(data), app+"\n") {
		t.Fatalf("file content:\n%s", data)
	}

	// Duplicates in another spelling change nothing.
	for _, dup := range []string{app, app + "/", "~/projects/./app", home + "/projects/../projects/app"} {
		if err := l.Add(dup); err != nil {
			t.Fatal(err)
		}
	}
	if data2, _ := os.ReadFile(file); string(data2) != string(data) {
		t.Fatalf("duplicate Add changed the file:\n%s", data2)
	}

	// Edits made to the file meanwhile are kept.
	f, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString("# hand-written note\n/hand/added\n")
	f.Close()
	if err := l.Add("*.psd"); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	if err := l.Add("relative-folder"); err != nil {
		t.Fatal(err)
	}
	wantEntries := []string{app, "/hand/added", "*.psd", filepath.Join(resolveOr(dir), "relative-folder")}
	if e := l.Entries(); !sameList(e, wantEntries) {
		t.Fatalf("Entries() = %q, want %q", e, wantEntries)
	}

	// Reloading gives the same entries.
	l2, err := LoadFrom(file)
	if err != nil {
		t.Fatal(err)
	}
	if !sameList(l2.Entries(), l.Entries()) {
		t.Fatalf("reloaded %q, had %q", l2.Entries(), l.Entries())
	}

	// Remove by another spelling; comments stay.
	if err := l.Remove(app + "/"); err != nil {
		t.Fatal(err)
	}
	if b, _ := l.Check(filepath.Join(app, "node_modules")); b {
		t.Fatal("still protected after Remove")
	}
	data, _ = os.ReadFile(file)
	if strings.Contains(string(data), app+"\n") || !strings.Contains(string(data), "# hand-written note") || !strings.Contains(string(data), "# askclean protected list.") {
		t.Fatalf("after Remove:\n%s", data)
	}
	if err := l.Remove("*.psd"); err != nil {
		t.Fatal(err)
	}
	if err := l.Remove("/not/there"); !errors.Is(err, ErrNotListed) {
		t.Fatalf("Remove of an unlisted path: %v", err)
	}
	if err := l.Remove("~/.ssh"); err == nil || !strings.Contains(err.Error(), "protected by askclean itself") {
		t.Fatalf("Remove of a built-in: %v", err)
	}
	if e := l.Entries(); !sameList(e, []string{"/hand/added", filepath.Join(resolveOr(dir), "relative-folder")}) {
		t.Fatalf("Entries() after removes = %q", e)
	}
	// No temporary files are left next to the list.
	ents, _ := os.ReadDir(cfgDir)
	if len(ents) != 1 {
		t.Fatalf("files in the config folder: %v", ents)
	}
}

// resolveOr resolves symlinks in p (t.Chdir + Getwd can report the real
// path, e.g. /private/var on macOS), or returns p.
func resolveOr(p string) string {
	wd, err := os.Getwd()
	if err == nil && (wd == p || strings.HasSuffix(wd, p)) {
		return wd
	}
	return p
}

func sameList(a, b []string) bool { return strings.Join(a, "\x00") == strings.Join(b, "\x00") }

func TestAddKeepsLinkedFile(t *testing.T) {
	skipWindows(t)
	dir := t.TempDir()
	real := filepath.Join(dir, "dotfiles", "protected.txt")
	if err := os.MkdirAll(filepath.Dir(real), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(real, []byte("/first\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "protected.txt")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	l, err := LoadFrom(link)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Add("/second"); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Lstat(link)
	if err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("the list file link was replaced")
	}
	data, _ := os.ReadFile(real)
	if string(data) != "/first\n/second\n" {
		t.Fatalf("real file = %q", data)
	}
}

func TestAddErrors(t *testing.T) {
	l, err := LoadFrom(filepath.Join(t.TempDir(), "p.txt"))
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "   ", "/a\nb", "/a\x00b"} {
		if err := l.Add(bad); err == nil {
			t.Errorf("Add(%q) worked", bad)
		}
	}
	var nl *List
	if err := nl.Add("/x"); err == nil {
		t.Fatal("Add on a nil list worked")
	}
	if err := nl.Remove("/x"); err == nil {
		t.Fatal("Remove on a nil list worked")
	}
}

func TestApply(t *testing.T) {
	skipWindows(t)
	l := lexical(t, "/home/test", "/data/keep")
	in := []core.Item{
		{Title: "free", Paths: []string{"/data/junk"}},
		{Title: "inside", Paths: []string{"/data/keep/cache"}},
		{Title: "parent", Paths: []string{"/data"}},
		{Title: "several", Paths: []string{"/data/junk2", "/data/keep/x"}},
		{Title: "no paths"},
		{Title: "already", Paths: []string{"/elsewhere"}, Protected: true, ProtectedBy: "set earlier"},
	}
	orig := append([]core.Item(nil), in...)
	out := l.Apply(in)
	if len(out) != len(in) {
		t.Fatal("length changed")
	}
	for i := range in {
		if in[i].Protected != orig[i].Protected || in[i].ProtectedBy != orig[i].ProtectedBy {
			t.Fatal("Apply changed its input")
		}
	}
	want := []struct {
		protected bool
		by        string
	}{
		{false, ""},
		{true, "on your protected list (/data/keep)"},
		{true, "contains something on your protected list (/data/keep)"},
		{true, "/data/keep/x: on your protected list (/data/keep)"},
		{false, ""},
		{true, "set earlier"},
	}
	for i, w := range want {
		if out[i].Protected != w.protected || out[i].ProtectedBy != w.by {
			t.Errorf("%s: Protected=%v ProtectedBy=%q, want %v %q", out[i].Title, out[i].Protected, out[i].ProtectedBy, w.protected, w.by)
		}
	}
}

func TestNilList(t *testing.T) {
	var l *List
	if b, _ := l.Check(homeDir()); !b {
		t.Fatal("nil list does not protect the home folder")
	}
	if len(l.Entries()) != 0 || len(l.Problems()) != 0 {
		t.Fatal("nil list has entries")
	}
	out := l.Apply([]core.Item{{Paths: []string{homeDir()}}})
	if !out[0].Protected {
		t.Fatal("nil list Apply did not protect the home folder")
	}
}

func TestCheckOddInput(t *testing.T) {
	l := lexical(t, "/home/test")
	for _, p := range []string{"", "a\x00b"} {
		if b, r := l.Check(p); !b || r == "" {
			t.Errorf("Check(%q) = %v %q", p, b, r)
		}
	}
	// A relative path is taken from the current folder.
	dir := t.TempDir()
	l.setLines([]string{dir})
	t.Chdir(dir)
	if b, _ := l.Check("sub"); !b {
		t.Fatal("relative path inside a protected current folder was allowed")
	}
}

func TestSymlinkResolution(t *testing.T) {
	skipWindows(t)
	dir := t.TempDir()
	realDir := filepath.Join(dir, "real")
	if err := os.MkdirAll(filepath.Join(realDir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(realDir, link); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "p.txt")
	if err := os.WriteFile(file, []byte(realDir+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := LoadFrom(file)
	if err != nil {
		t.Fatal(err)
	}
	// Reaching the protected folder through a link is still blocked ...
	if b, _ := l.Check(filepath.Join(link, "sub")); !b {
		t.Fatal("path through a link was allowed")
	}
	// ... but deleting the link itself only removes the link, so it is fine.
	if b, r := l.Check(link); b {
		t.Fatalf("the link itself was blocked: %q", r)
	}

	// An entry written through a link protects the real place too.
	if err := os.WriteFile(file, []byte(link+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	l, err = LoadFrom(file)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := l.Check(filepath.Join(realDir, "sub")); !b {
		t.Fatal("real location of a linked entry was allowed")
	}
}

func TestMountPointProbe(t *testing.T) {
	skipWindows(t)
	l := lexical(t, "/home/test")
	l.mount = func(p string) bool { return p == "/data/disk" }
	runChecks(t, l, []checkCase{
		{"/data/disk", true, "top folder of a drive"},
		{"/data/disk/x", false, ""},
		{"/data/other", false, ""},
	})
	// The real probe: the root of the disk is not on a different device
	// from its parent (it is its own parent), and a temp folder is no mount.
	if isMountPoint(t.TempDir()) {
		t.Fatal("a temp folder looks like a mount point")
	}
}

func TestConcurrentUse(t *testing.T) {
	skipWindows(t)
	l, err := LoadFrom(filepath.Join(t.TempDir(), "p.txt"))
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 50; i++ {
			l.Check("/data/x")
			l.Entries()
		}
	}()
	for i := 0; i < 20; i++ {
		if err := l.Add("/data/x" + string(rune('a'+i))); err != nil {
			t.Error(err)
		}
	}
	<-done
}
