package protect

import (
	"strings"
	"testing"
)

// builtinList is a list with only the built-ins for goos and home, checked
// purely by path (no symlink resolution, no mount probe).
func builtinList(goos, home string) *List {
	return newList("", home, builtinsFor(goos, home, noSys()))
}

// envSys reads environment variables from env and nothing else.
func envSys(env func(string) string) sysInfo {
	s := noSys()
	s.getenv = env
	return s
}

func TestBuiltinsDarwin(t *testing.T) {
	skipWindows(t) // Unix path syntax
	l := builtinList("darwin", "/Users/bob")
	runChecks(t, l, []checkCase{
		// Whole system folders and credentials.
		{"/", true, "top folder of the disk"},
		{"/System", true, "system folder (/System)"},
		{"/System/Library/Caches/x", true, "system folder (/System)"},
		{"/usr/local/bin/brew", true, "system folder (/usr)"},
		{"/bin/ls", true, "system folder"},
		{"/private/etc/hosts", true, "system folder"},
		{"/etc/hosts", true, "system folder"},
		{"/private/var/db/receipts", true, "system folder"},
		{"/private/var/vm/swapfile0", true, "system folder"},
		{"/Library/Keychains/System.keychain", true, "credentials (keychains)"},
		{"/Users/bob/Library/Keychains/login.keychain-db", true, "credentials (keychains)"},
		{"/Users/bob/.ssh", true, "credentials (SSH keys)"},
		{"/Users/bob/.ssh/id_ed25519", true, "credentials (SSH keys)"},
		{"/Users/bob/.gnupg/pubring.kbx", true, "credentials (GPG keys)"},
		{"/Users/bob/Library/Mobile Documents/com~apple~CloudDocs/report.pdf", true, "iCloud Drive"},
		{"/Users/bob/Library/Mobile Documents", true, "iCloud Drive"},
		{"/Users/bob/Pictures/Photos Library.photoslibrary", true, "Photos library"},
		{"/Users/bob/Pictures/Photos Library.photoslibrary/originals/1.heic", true, "Photos library"},
		{"/Volumes/Old/Family.photoslibrary/database", true, "Photos library"},
		// Exact-only folders and everything above them.
		{"/Users", true, "system folder (/Users)"},
		{"/Users/bob", true, "your home folder"},
		{"/Users/bob/", true, "your home folder"},
		{"/Applications", true, ""},
		{"/Library", true, ""},
		{"/Library/Caches", true, ""},
		{"/Volumes", true, ""},
		{"/Volumes/Backup", true, "top folder of a drive"},
		{"/Users/bob/Library", true, "standard folder (~/Library)"},
		{"/Users/bob/Library/Caches", true, "standard folder (~/Library/Caches)"},
		{"/Users/bob/Library/Application Support", true, "standard folder"},
		{"/Users/bob/Library/Containers", true, "standard folder"},
		{"/Users/bob/Desktop", true, "standard folder (~/Desktop)"},
		{"/Users/bob/Documents", true, "standard folder (~/Documents)"},
		{"/Users/bob/Downloads", true, "standard folder (~/Downloads)"},
		{"/Users/bob/Pictures", true, "standard folder (~/Pictures)"},
		{"/Users/bob/Movies", true, ""},
		{"/Users/bob/Music", true, ""},
		{"/Users/bob/Applications", true, ""},
		{"/Users/bob/.config", true, ""},
		{"/Users/bob/.cache", true, ""},
		{"/Users/bob/.local", true, ""},
		{"/Users/bob/.local/share", true, ""},
		{"/Users/bob/Library/CloudStorage", true, ""},
		{"/Users/bob/Library/CloudStorage/Dropbox", true, "cloud storage folder"},
		// Things inside exact-only folders may be cleaned.
		{"/Users/bob/Library/Caches/com.google.Chrome", false, ""},
		{"/Users/bob/Library/Application Support/Slack/Cache", false, ""},
		{"/Users/bob/Library/Containers/com.docker.docker/Data", false, ""},
		{"/Users/bob/Library/Developer/Xcode/DerivedData", false, ""},
		{"/Users/bob/Downloads/big.dmg", false, ""},
		{"/Users/bob/Documents/old-project", false, ""},
		{"/Users/bob/Movies/clip.mov", false, ""},
		{"/Users/bob/.cache/pip", false, ""},
		{"/Users/bob/.local/share/virtualenvs", false, ""},
		{"/Users/bob/projects/app/node_modules", false, ""},
		{"/Volumes/Backup/old-stuff", false, ""},
		{"/Library/Caches/com.apple.something", false, ""},
		{"/Applications/Some App.app", false, ""},
		{"/private/var/folders/xy/T/tmpfile", false, ""},
		{"/Users/bob/Library/CloudStorage/Dropbox/file.zip", false, ""},
		{"/Users/alice", true, "a home folder"}, // askclean may run as root, or with HOME set elsewhere
		{"/Users/alice/projects/x", false, ""},
	})
	if pathsIgnoreCase {
		runChecks(t, l, []checkCase{
			{"/users/BOB/.SSH/id_rsa", true, "SSH keys"},
			{"/USERS/bob", true, "your home folder"},
			{"/Users/bob/pictures/x.photosLibrary", true, "Photos library"},
		})
	}
}

func TestBuiltinsLinux(t *testing.T) {
	skipWindows(t)
	l := builtinList("linux", "/home/ann")
	runChecks(t, l, []checkCase{
		{"/", true, "top folder of the disk"},
		{"/usr/bin/python3", true, "system folder (/usr)"},
		{"/etc", true, "system folder (/etc)"},
		{"/boot/vmlinuz", true, ""},
		{"/lib64/ld.so", true, ""},
		{"/proc/1/mem", true, ""},
		{"/sys/class", true, ""},
		{"/dev/sda", true, ""},
		{"/var/lib/dpkg/status", true, "system folder (/var/lib)"},
		{"/home/ann/.ssh/id_rsa", true, "credentials (SSH keys)"},
		{"/home/ann/.gnupg", true, "credentials (GPG keys)"},
		{"/home/ann/.local/share/keyrings/login.keyring", true, "credentials (keyrings)"},
		{"/home", true, ""},
		{"/home/ann", true, "your home folder"},
		{"/home/other", true, "a home folder"},
		{"/home/ann/.config", true, "standard folder (~/.config)"},
		{"/home/ann/.cache", true, ""},
		{"/home/ann/.local", true, ""},
		{"/home/ann/.local/share", true, "standard folder (~/.local/share)"},
		{"/home/ann/.local/share/keyrings/..", true, "standard folder"},
		{"/home/ann/Documents", true, ""},
		{"/home/ann/Videos", true, ""},
		{"/var", true, ""},
		{"/tmp", true, ""},
		{"/mnt", true, ""},
		{"/mnt/data", true, "top folder of a drive"},
		{"/media", true, ""},
		{"/media/ann", true, ""},
		{"/media/ann/USB", true, "top folder of a drive"},
		{"/run/media/ann/Disk", true, "top folder of a drive"},
		{"/run", true, ""},
		{"/home/ann/.cache/pip", false, ""},
		{"/home/ann/.config/Code/Cache", false, ""},
		{"/home/ann/Downloads/x.iso", false, ""},
		{"/home/ann/.local/share/Steam", false, ""},
		{"/home/ann/projects/app/target", false, ""},
		{"/home/other/junk", false, ""},
		{"/media/ann/USB/old", false, ""},
		{"/mnt/data/old", false, ""},
		{"/var/tmp/x", false, ""},
		{"/var/cache/apt/archives", false, ""},
		{"/var/log/journal", false, ""},
		{"/tmp/x", false, ""},
		{"/opt/someapp", false, ""},
	})
}

func TestBuiltinsFreeBSDHomeUnderUsr(t *testing.T) {
	skipWindows(t)
	l := builtinList("freebsd", "/usr/home/kim")
	runChecks(t, l, []checkCase{
		{"/usr/bin/x", true, "system folder"},
		{"/usr/share/misc", true, ""},
		{"/usr", true, ""},
		{"/usr/home", true, ""},
		{"/usr/home/kim", true, "your home folder"},
		{"/usr/home/kim/.ssh/id_rsa", true, "SSH keys"},
		{"/usr/home/kim/Downloads/x", false, ""},
		{"/usr/home/kim/.cache/pkg", false, ""},
		{"/usr/local/share/doc", false, ""},
		{"/var/db/pkg", true, ""},
	})
}

func TestBuiltinsDemoteWhenHomeInside(t *testing.T) {
	skipWindows(t)
	l := builtinList("linux", "/var/lib/svc")
	runChecks(t, l, []checkCase{
		{"/var/lib", true, ""},
		{"/var/lib/svc", true, "your home folder"},
		{"/var/lib/svc/Downloads/x", false, ""},
		{"/var/lib/svc/.ssh/id_rsa", true, "SSH keys"},
	})
}

func findBuiltin(bs []Builtin, p string) (Builtin, bool) {
	for _, b := range bs {
		if b.Path == p {
			return b, true
		}
	}
	return Builtin{}, false
}

func TestBuiltinsWindowsDefaults(t *testing.T) {
	bs := builtinsFor("windows", `C:\Users\bob`, noSys())
	want := []struct {
		path   string
		exact  bool
		reason string
	}{
		{`C:\Windows`, false, `system folder (C:\Windows)`},
		{`C:\Program Files`, false, `installed programs (C:\Program Files)`},
		{`C:\Program Files (x86)`, false, `installed programs`},
		{`C:\pagefile.sys`, false, "system file"},
		{`C:\Users\bob\.ssh`, false, "credentials (SSH keys)"},
		{`C:\Users\bob\AppData\Roaming\Microsoft\Credentials`, false, "credentials"},
		{`C:\Users\bob\AppData\Local\Microsoft\Credentials`, false, "credentials"},
		{`C:\Users\bob\AppData\Roaming\Microsoft\Protect`, false, "credentials"},
		{`C:\`, true, "top folder of drive C:"},
		{`C:\Users`, true, "system folder"},
		{`C:\Users\*`, true, "a home folder"},
		{`C:\ProgramData`, true, "system folder"},
		{`C:\Users\bob`, true, "your home folder"},
		{`C:\Users\bob\AppData`, true, `standard folder (~\AppData)`},
		{`C:\Users\bob\AppData\Local`, true, `standard folder (~\AppData\Local)`},
		{`C:\Users\bob\AppData\Roaming`, true, ""},
		{`C:\Users\bob\AppData\Local\Temp`, true, ""},
		{`C:\Users\bob\Documents`, true, `standard folder (~\Documents)`},
		{`C:\Users\bob\Downloads`, true, ""},
		{`C:\Users\bob\Videos`, true, ""},
		{`C:\Users\bob\.config`, true, ""},
		{`C:\Users\bob\.cache`, true, ""},
	}
	for _, w := range want {
		b, ok := findBuiltin(bs, w.path)
		if !ok {
			t.Errorf("missing %s", w.path)
			continue
		}
		if b.Exact != w.exact || !strings.Contains(b.Reason, w.reason) {
			t.Errorf("%s: exact=%v reason=%q, want exact=%v reason containing %q", w.path, b.Exact, b.Reason, w.exact, w.reason)
		}
	}
	for _, b := range bs {
		if strings.Contains(b.Path, "/") {
			t.Errorf("Windows entry with a forward slash: %q", b.Path)
		}
	}
}

func TestBuiltinsWindowsEnvironment(t *testing.T) {
	env := map[string]string{
		"SystemDrive":       "D:",
		"SystemRoot":        `D:\Win`,
		"ProgramFiles":      `D:/Apps/`,
		"ProgramFiles(x86)": "relative-is-ignored",
		"APPDATA":           `E:\Roam`,
		"LOCALAPPDATA":      `E:\Loc`,
		"ProgramData":       `D:\PD`,
	}
	bs := builtinsFor("windows", `D:\Users\bob`, envSys(func(k string) string { return env[k] }))
	for _, p := range []string{`D:\Win`, `D:\Apps`, `D:\Program Files (x86)`, `E:\Roam\Microsoft\Credentials`,
		`E:\Roam\Microsoft\Protect`, `E:\Loc\Microsoft\Credentials`, `D:\Users`, `D:\PD`, `D:\`, `E:\Roam`, `E:\Loc`} {
		if _, ok := findBuiltin(bs, p); !ok {
			t.Errorf("missing %s", p)
		}
	}
	if _, ok := findBuiltin(bs, `C:\Windows`); ok {
		t.Error("default used although SystemRoot is set")
	}
	// A bad SystemDrive falls back to C:.
	bs = builtinsFor("windows", `C:\Users\bob`, envSys(func(k string) string {
		if k == "SystemDrive" {
			return "nonsense"
		}
		return ""
	}))
	if _, ok := findBuiltin(bs, `C:\Windows`); !ok {
		t.Error("bad SystemDrive not replaced by C:")
	}
}

func TestBuiltinsCommon(t *testing.T) {
	for _, tc := range []struct{ goos, home string }{
		{"darwin", "/Users/bob"}, {"linux", "/home/ann"}, {"freebsd", "/home/kim"},
		{"openbsd", "/home/o"}, {"windows", `C:\Users\bob`},
	} {
		bs := BuiltinsFor(tc.goos, tc.home)
		if len(bs) < 10 {
			t.Errorf("%s: only %d built-ins", tc.goos, len(bs))
		}
		h, ok := findBuiltin(bs, tc.home)
		if !ok || !h.Exact || h.Reason != "your home folder" {
			t.Errorf("%s: home folder entry %+v %v", tc.goos, h, ok)
		}
		seen := map[string]bool{}
		for _, b := range bs {
			if b.Path == "" || b.Reason == "" {
				t.Errorf("%s: empty entry %+v", tc.goos, b)
			}
			key := strings.ToLower(b.Path)
			if seen[key] {
				t.Errorf("%s: duplicate %s", tc.goos, b.Path)
			}
			seen[key] = true
		}
	}
	// Unknown or relative home: no home-based entries at all.
	for _, home := range []string{"", "relative/home"} {
		for _, goos := range []string{"darwin", "linux", "windows"} {
			for _, b := range BuiltinsFor(goos, home) {
				if strings.Contains(b.Path, "relative") || strings.Contains(b.Reason, "~") || b.Reason == "your home folder" {
					t.Errorf("%s with home %q: %+v", goos, home, b)
				}
			}
		}
	}
	if len(Builtins()) == 0 {
		t.Fatal("no built-ins for this system")
	}
}

func TestPathHelpersForOS(t *testing.T) {
	clean := []struct{ in, want string }{
		{`C:/Users//bob\`, `C:\Users\bob`},
		{`C:\`, `C:\`},
		{`c:\a\.\b\..\c`, `c:\a\c`},
		{`C:\..`, `C:\`},
		{`\\srv\share\x\..\y`, `\\srv\share\y`},
	}
	for _, c := range clean {
		if got := cleanFor("windows", c.in); got != c.want {
			t.Errorf("cleanFor(windows, %q) = %q, want %q", c.in, got, c.want)
		}
	}
	if cleanFor("linux", "/a//b/../c/") != "/a/c" {
		t.Error("cleanFor linux")
	}
	abs := []struct {
		goos, p string
		want    bool
	}{
		{"windows", `C:\x`, true}, {"windows", `c:/x`, true}, {"windows", `C:x`, false},
		{"windows", `\\srv\share`, true}, {"windows", `/x`, false}, {"windows", "", false},
		{"linux", "/x", true}, {"linux", "x", false}, {"darwin", "", false},
	}
	for _, a := range abs {
		if got := isAbsFor(a.goos, a.p); got != a.want {
			t.Errorf("isAbsFor(%s, %q) = %v", a.goos, a.p, got)
		}
	}
	within := []struct {
		goos, child, parent string
		want                bool
	}{
		{"windows", `c:\users\BOB\x`, `C:\Users\bob`, true},
		{"windows", `C:\Users\bobby`, `C:\Users\bob`, false},
		{"linux", "/home/ANN", "/home/ann", false},
		{"linux", "/home/ann/x", "/home/ann", true},
		{"darwin", "/Users/BOB", "/Users/bob", true},
		{"linux", "/anything", "/", true},
	}
	for _, w := range within {
		if got := withinFor(w.goos, w.child, w.parent); got != w.want {
			t.Errorf("withinFor(%s, %q, %q) = %v", w.goos, w.child, w.parent, got)
		}
	}
	if joinFor("windows", `C:\Users\bob`, "AppData/Local") != `C:\Users\bob\AppData\Local` {
		t.Error("joinFor windows")
	}
}

func TestBuiltinContainsReasons(t *testing.T) {
	skipWindows(t)
	l := newList("", "/h", []Builtin{
		{Path: "/a/b/creds", Reason: "credentials (test keys)", contains: "contains credentials (test keys)"},
		{Path: "/x/y/z", Exact: true, Reason: "standard folder (/x/y/z)"},
	})
	runChecks(t, l, []checkCase{
		{"/a/b/creds/k", true, "credentials (test keys)"},
		{"/a/b", true, "contains credentials (test keys)"},
		{"/a", true, "contains credentials (test keys)"},
		{"/a/c", false, ""},
		{"/x/y/z", true, "standard folder (/x/y/z)"},
		{"/x/y", true, "contains standard folder (/x/y/z)"}, // default phrase: "contains " + Reason
		{"/x/y/z/inner", false, ""},
	})
}
