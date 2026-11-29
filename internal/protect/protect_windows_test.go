//go:build windows

package protect

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// Windows path syntax and case-insensitive matching, checked on Windows.
func TestBuiltinsWindowsCheck(t *testing.T) {
	l := newList("", `C:\Users\bob`, builtinsFor("windows", `C:\Users\bob`, noSys()))
	runChecks(t, l, []checkCase{
		{`C:\`, true, "top folder of drive C:"},
		{`D:\`, true, "top folder of drive D:"},
		{`C:\Windows\System32`, true, "system folder"},
		{`c:\windows`, true, "system folder"},
		{`C:\Program Files\App`, true, "installed programs"},
		{`C:\Users`, true, ""},
		{`C:\Users\bob`, true, "your home folder"},
		{`c:\users\BOB`, true, "your home folder"},
		{`C:\Users\alice`, true, "a home folder"},
		{`C:\Users\bob\.ssh\id_rsa`, true, "SSH keys"},
		{`C:\Users\bob\AppData\Roaming\Microsoft\Credentials\x`, true, "credentials"},
		{`C:\Users\bob\AppData\Roaming\Microsoft`, true, "contains credentials"},
		{`C:\Users\bob\AppData`, true, "standard folder"},
		{`C:\Users\bob\AppData\Local`, true, "standard folder"},
		{`C:\Users\bob\Documents`, true, "standard folder"},
		{`C:\Users\bob\AppData\Local\Temp\x`, false, ""},
		{`C:\Users\bob\AppData\Local\Google\Chrome\User Data\Default\Cache`, false, ""},
		{`C:\Users\bob\Downloads\setup.exe`, false, ""},
		{`C:\Users\bob\projects\app\node_modules`, false, ""},
	})
	u := newList("", `C:\Users\bob`, nil)
	u.setLines([]string{`~\work\site`, `C:\Data\*\secret`, "*.psd"})
	runChecks(t, u, []checkCase{
		{`c:\users\bob\WORK\site\index.html`, true, `on your protected list (~\work\site)`},
		{`C:\Users\bob\work`, true, "contains something on your protected list"},
		{`C:\data\x\SECRET\f`, true, ""},
		{`C:\Data\x`, true, "contains"},
		{`C:\Data\x\other`, false, ""},
		{`D:\art\Poster.PSD`, true, ""},
	})
}

// Folders that OneDrive or the person moved, and every account's
// credentials, are protected on Windows too.
func TestBuiltinsWindowsOneDriveAndOtherAccounts(t *testing.T) {
	s := noSys()
	s.known = func() []string { return []string{`C:\Users\bob\OneDrive\Pictures`, `E:\Docs`} }
	l := newList("", `C:\Users\bob`, builtinsFor("windows", `C:\Users\bob`, s))
	runChecks(t, l, []checkCase{
		{`C:\Users\bob\OneDrive\Pictures`, true, "standard folder"},
		{`C:\Users\bob\OneDrive\Pictures\2019`, false, ""},
		{`C:\Users\bob\OneDrive - Contoso`, true, "OneDrive"},
		{`C:\Users\bob\OneDrive - Contoso\Documents`, true, "standard folder"},
		{`C:\Users\bob\OneDrive - Contoso\Documents\old.zip`, false, ""},
		{`E:\Docs`, true, "standard folder"},
		{`E:\Docs\x`, false, ""},
		{`C:\Users\alice\.ssh\id_rsa`, true, "SSH keys"},
		{`C:\Users\alice\AppData\Roaming\Microsoft\Credentials\x`, true, "credentials"},
		{`C:\Users\alice\Documents`, true, "standard folder"},
		{`C:\Users\alice\Documents\x`, false, ""},
	})
}

// A real short (8.3) name of a protected folder is blocked like its long
// name.
func TestShortNameOnDisk(t *testing.T) {
	dir := t.TempDir()
	long := filepath.Join(dir, "Protected Folder With A Long Name")
	if err := os.Mkdir(long, 0o755); err != nil {
		t.Fatal(err)
	}
	p16, _ := windows.UTF16PtrFromString(long)
	buf := make([]uint16, 1024)
	n, err := windows.GetShortPathName(p16, &buf[0], uint32(len(buf)))
	short := windows.UTF16ToString(buf[:n])
	if err != nil || n == 0 || strings.EqualFold(short, long) || !strings.Contains(short, "~") {
		t.Skip("short names are switched off on this volume")
	}
	file := filepath.Join(t.TempDir(), "protected.txt")
	if err := os.WriteFile(file, []byte(long+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := LoadFrom(file)
	if err != nil {
		t.Fatal(err)
	}
	if b, r := l.Check(short); !b {
		t.Fatalf("Check(%q) = %v %q", short, b, r)
	}
}

// When the list of volumes cannot be read, a folder holding a reparse
// point where a volume is mounted is still blocked: each reparse point
// inside is asked about. A junction stands in for the mounted volume here
// (mounting a real one needs an administrator).
func TestMountInsideFolderWithoutVolumeList(t *testing.T) {
	dir := t.TempDir()
	parent := filepath.Join(dir, "work")
	target := filepath.Join(dir, "target")
	for _, d := range []string{parent, target} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(parent, "nas")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Skipf("cannot make a junction: %v %s", err, out)
	}
	fi, err := os.Lstat(link)
	if err != nil || fi.Mode()&fs.ModeIrregular == 0 {
		t.Skipf("a junction is not reported as irregular here: %v %v", fi, err)
	}
	l := newSystemList("")
	l.setBuiltins(nil)
	l.mounts = func() ([]string, error) { return nil, errors.New("no volume list") }
	l.mount = func(p string) bool { return samePath(p, link) }
	if b, r := l.Check(parent); !b || !strings.Contains(r, "drive or volume") {
		t.Fatalf("Check(%q) = %v %q", parent, b, r)
	}
	l.mount = func(string) bool { return false }
	if b, r := l.Check(parent); b {
		t.Fatalf("Check(%q) without a mounted volume = %v %q", parent, b, r)
	}
}
