package rules

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestExpanderSplit(t *testing.T) {
	home := fakeEnv(t)
	other := t.TempDir()
	j := func(parts ...string) string { return filepath.Join(parts...) }

	tests := []struct {
		name     string
		env      map[string]string
		home     string
		pattern  string
		wantBase string // "" means not ok
		wantRel  string
	}{
		{name: "tilde", home: home, pattern: "~/Library/Caches/*", wantBase: home, wantRel: "Library/Caches/*"},
		{name: "tilde alone", home: home, pattern: "~", wantBase: home, wantRel: ""},
		{name: "no home", home: "", pattern: "~/x", wantBase: ""},
		{name: "xdg unset falls back", home: home, pattern: "$XDG_CACHE_HOME/pip", wantBase: j(home, ".cache"), wantRel: "pip"},
		{name: "xdg set", env: map[string]string{"XDG_CACHE_HOME": other}, home: home, pattern: "$XDG_CACHE_HOME/pip", wantBase: other, wantRel: "pip"},
		{name: "braces", env: map[string]string{"XDG_CACHE_HOME": other}, home: home, pattern: "${XDG_CACHE_HOME}/pip", wantBase: other, wantRel: "pip"},
		{name: "relative value ignored", env: map[string]string{"XDG_CACHE_HOME": "rel/cache"}, home: home, pattern: "$XDG_CACHE_HOME/pip", wantBase: j(home, ".cache"), wantRel: "pip"},
		{name: "value is home: ignored", env: map[string]string{"XDG_CACHE_HOME": home}, home: home, pattern: "$XDG_CACHE_HOME/*", wantBase: j(home, ".cache"), wantRel: "*"},
		{name: "value is parent of home: ignored", env: map[string]string{"XDG_CACHE_HOME": filepath.Dir(home)}, home: home, pattern: "$XDG_CACHE_HOME/*", wantBase: j(home, ".cache"), wantRel: "*"},
		{name: "chained default", home: home, pattern: "$HF_HOME/hub/*--*", wantBase: j(home, ".cache", "huggingface"), wantRel: "hub/*--*"},
		{name: "chained default follows override", env: map[string]string{"XDG_CACHE_HOME": other}, home: home, pattern: "$HF_HOME/hub", wantBase: j(other, "huggingface"), wantRel: "hub"},
		{name: "windows local app data default", home: home, pattern: "%LOCALAPPDATA%/Temp/*", wantBase: j(home, "AppData", "Local"), wantRel: "Temp/*"},
		{name: "windows local app data set", env: map[string]string{"LOCALAPPDATA": other}, home: home, pattern: "%LOCALAPPDATA%/Temp/*", wantBase: other, wantRel: "Temp/*"},
		{name: "windows roaming default", home: home, pattern: "%APPDATA%/Code/Cache", wantBase: j(home, "AppData", "Roaming"), wantRel: "Code/Cache"},
		{name: "variable without default unset", home: home, pattern: "%ProgramFiles(x86)%/Steam/steamapps", wantBase: ""},
		{name: "variable with parens set", env: map[string]string{"ProgramFiles(x86)": other}, home: home, pattern: "%ProgramFiles(x86)%/Steam/steamapps", wantBase: other, wantRel: "Steam/steamapps"},
		{name: "gopath list uses first", env: map[string]string{"GOPATH": other + string(os.PathListSeparator) + home}, home: home, pattern: "$GOPATH/pkg/mod", wantBase: other, wantRel: "pkg/mod"},
		{name: "gopath default", home: home, pattern: "$GOPATH/pkg/mod", wantBase: j(home, "go"), wantRel: "pkg/mod"},
		{name: "no-default variable may be anywhere", env: map[string]string{"GOCACHE": other}, home: home, pattern: "$GOCACHE", wantBase: other, wantRel: ""},
		{name: "absolute path uses system root", home: home, pattern: "/var/cache/apt/archives", wantBase: sysRoot, wantRel: "var/cache/apt/archives"},
		{name: "not a pattern", home: home, pattern: "Library/Caches", wantBase: ""},
		{name: "empty variable name", home: home, pattern: "$/x", wantBase: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			base, rel, ok := expander{home: tc.home}.split(tc.pattern)
			if tc.wantBase == "" {
				if ok {
					t.Fatalf("split(%q) = %q, %q; want not ok", tc.pattern, base, rel)
				}
				return
			}
			if !ok || base != tc.wantBase || rel != tc.wantRel {
				t.Fatalf("split(%q) = %q, %q, %v; want %q, %q", tc.pattern, base, rel, ok, tc.wantBase, tc.wantRel)
			}
		})
	}
}

func TestDriveLetterValue(t *testing.T) {
	fakeEnv(t)
	t.Setenv("SystemDrive", "C:")
	got := expander{home: t.TempDir()}.resolve("SystemDrive", 0)
	if runtime.GOOS == "windows" {
		if got != `C:\` {
			t.Errorf("SystemDrive resolved to %q, want C:\\", got)
		}
	} else if got != "" {
		t.Errorf("a drive letter is not a path on %s, got %q", runtime.GOOS, got)
	}
}

func TestParseUserDirs(t *testing.T) {
	home := filepath.FromSlash("/home/sam")
	tests := []struct{ in, want string }{
		{"XDG_DOWNLOAD_DIR=\"$HOME/Téléchargements\"\n", filepath.Join(home, "Téléchargements")},
		{"# comment\nXDG_DESKTOP_DIR=\"$HOME/Desktop\"\nXDG_DOWNLOAD_DIR=\"$HOME/dl/stuff\"\n", filepath.Join(home, "dl", "stuff")},
		{"XDG_DOWNLOAD_DIR=\"/data/downloads\"\n", filepath.Clean("/data/downloads")},
		{"XDG_DOWNLOAD_DIR=\"$HOME\"\n", ""},
		{"XDG_DOWNLOAD_DIR=\"relative\"\n", ""},
		{"", ""},
	}
	for _, tc := range tests {
		if got := parseUserDirs(strings.NewReader(tc.in), home); got != tc.want {
			t.Errorf("parseUserDirs(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestDownloadDirFromUserDirs(t *testing.T) {
	home := fakeEnv(t)
	x := expander{home: home}
	if got, want := x.resolve("XDG_DOWNLOAD_DIR", 0), filepath.Join(home, "Downloads"); got != want {
		t.Errorf("default download dir = %q, want %q", got, want)
	}
	write(t, filepath.Join(home, ".config", "user-dirs.dirs"), 0)
	if err := os.WriteFile(filepath.Join(home, ".config", "user-dirs.dirs"), []byte("XDG_DOWNLOAD_DIR=\"$HOME/Telechargements\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, want := x.resolve("XDG_DOWNLOAD_DIR", 0), filepath.Join(home, "Telechargements"); got != want {
		t.Errorf("download dir = %q, want %q", got, want)
	}
	t.Setenv("XDG_DOWNLOAD_DIR", filepath.Join(home, "env-dl"))
	if got, want := x.resolve("XDG_DOWNLOAD_DIR", 0), filepath.Join(home, "env-dl"); got != want {
		t.Errorf("download dir from environment = %q, want %q", got, want)
	}
}

func TestGlobIn(t *testing.T) {
	root := t.TempDir()
	write(t, root+"/a/one.dmg", 1)
	write(t, root+"/a/two.DMG", 1)
	write(t, root+"/a/notes.txt", 1)
	mkdir(t, root+"/a/folder.dmg")
	write(t, root+"/b/c/x", 1)
	outside := t.TempDir()
	write(t, outside+"/evil.dmg", 1)
	symlink(t, filepath.Join(outside, "evil.dmg"), filepath.Join(root, "a", "link.dmg"))
	symlink(t, outside, filepath.Join(root, "linkdir"))

	old := foldCase
	defer func() { foldCase = old }()
	rel := func(ps []string) []string {
		var out []string
		for _, p := range ps {
			r, _ := filepath.Rel(root, p)
			out = append(out, filepath.ToSlash(r))
		}
		return out
	}

	foldCase = true
	if got, want := rel(globIn(root, "a/*.dmg", AnyKind)), []string{"a/folder.dmg", "a/one.dmg", "a/two.DMG"}; !slices.Equal(got, want) {
		t.Errorf("case-insensitive glob = %v, want %v", got, want)
	}
	if got, want := rel(globIn(root, "a/*.dmg", FileKind)), []string{"a/one.dmg", "a/two.DMG"}; !slices.Equal(got, want) {
		t.Errorf("files only = %v, want %v", got, want)
	}
	if got, want := rel(globIn(root, "a/*.dmg", DirKind)), []string{"a/folder.dmg"}; !slices.Equal(got, want) {
		t.Errorf("folders only = %v, want %v", got, want)
	}
	foldCase = false
	if got, want := rel(globIn(root, "a/*.dmg", AnyKind)), []string{"a/folder.dmg", "a/one.dmg"}; !slices.Equal(got, want) {
		t.Errorf("case-sensitive glob = %v, want %v", got, want)
	}
	if got := globIn(root, "linkdir/*.dmg", AnyKind); len(got) != 0 {
		t.Errorf("went through a symlinked folder: %v", got)
	}
	if got := globIn(root, "linkdir", AnyKind); len(got) != 0 {
		t.Errorf("returned a symlink: %v", got)
	}
	if got, want := rel(globIn(root, "b/*/x", AnyKind)), []string{"b/c/x"}; !slices.Equal(got, want) {
		t.Errorf("wildcard in the middle = %v, want %v", got, want)
	}
	if got := globIn(root, "a/one.dmg/x", AnyKind); len(got) != 0 {
		t.Errorf("treated a file as a folder: %v", got)
	}
	if got := globIn(filepath.Join(root, "missing"), "*", AnyKind); len(got) != 0 {
		t.Errorf("missing base: %v", got)
	}
}

func TestVarName(t *testing.T) {
	good := map[string]string{"$HOME": "HOME", "${XDG_CACHE_HOME}": "XDG_CACHE_HOME", "%LOCALAPPDATA%": "LOCALAPPDATA", "%ProgramFiles(x86)%": "ProgramFiles(x86)"}
	for in, want := range good {
		if got, ok := varName(in); !ok || got != want {
			t.Errorf("varName(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{"$Recycle.Bin", "$", "%%", "%X", "~", "name", "${}", "$1X"} {
		if got, ok := varName(in); ok {
			t.Errorf("varName(%q) = %q; want not a variable", in, got)
		}
	}
}
