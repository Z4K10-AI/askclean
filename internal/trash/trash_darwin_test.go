//go:build darwin

package trash

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The Finder fallback is disabled for every test in this package, so no test
// can ever reach the real Finder or the real Trash.
func init() {
	finderTrash = func(string) (string, error) { return "", errors.New("finder is disabled in tests") }
}

func TestMoveToTrashDarwin(t *testing.T) {
	tmp := resolved(t, t.TempDir())
	home := filepath.Join(tmp, "home")
	if err := os.Mkdir(home, 0o755); err != nil {
		t.Fatal(err)
	}
	setHome(t, home)
	var finderCalls int
	old := finderTrash
	finderTrash = func(string) (string, error) { finderCalls++; return "", errors.New("no") }
	t.Cleanup(func() { finderTrash = old })

	p := filepath.Join(tmp, "work", "big.iso")
	writeFile(t, p, "iso")
	where, err := MoveToTrash(p)
	if err != nil {
		t.Fatal(err)
	}
	if where != filepath.Join(home, ".Trash", "big.iso") {
		t.Fatalf("where = %s", where)
	}
	if exists(p) || readFile(t, where) != "iso" || finderCalls != 0 {
		t.Fatalf("moved=%v finderCalls=%d", !exists(p), finderCalls)
	}
	if !Available() {
		t.Fatal("Available() = false")
	}
	if !strings.Contains(HowToEmpty(), "Finder") {
		t.Fatalf("HowToEmpty = %q", HowToEmpty())
	}
	// Refusals go through the public API too.
	for _, bad := range []string{"", "x", "/", home, tmp} {
		if _, err := MoveToTrash(bad); !isRefused(err) {
			t.Errorf("MoveToTrash(%q) = %v, want a refusal", bad, err)
		}
	}
}

func TestFinderScriptPassesPathAsArgument(t *testing.T) {
	script := strings.Join(finderScript, "\n")
	if !strings.HasPrefix(script, "on run argv") || !strings.Contains(script, "item 1 of argv") {
		t.Fatal("the path must arrive through argv")
	}
	if strings.Contains(script, "%s") || strings.Contains(script, "%q") {
		t.Fatal("the script must not be built with string formatting")
	}
}

func TestFinderDeleteRefusesLinks(t *testing.T) {
	tmp := t.TempDir()
	tgt := filepath.Join(tmp, "t")
	writeFile(t, tgt, "keep")
	link := filepath.Join(tmp, "l")
	if err := os.Symlink(tgt, link); err != nil {
		t.Fatal(err)
	}
	// finderDelete itself (not the stub) must refuse a link before it ever
	// starts osascript.
	if _, err := finderDelete(link); err == nil {
		t.Fatal("finderDelete accepted a symbolic link")
	}
	if _, err := finderDelete(filepath.Join(tmp, "missing")); err == nil {
		t.Fatal("finderDelete accepted a missing path")
	}
	if !exists(link) || readFile(t, tgt) != "keep" {
		t.Fatal("touched")
	}
}

// The Finder fallback script must compile, and its variable must not be one
// of Finder's own words: as "target" it meant Finder's target property
// (four-letter code fvtg) and the script failed with -1728 every time.
// osacompile only compiles; it sends nothing to Finder.
func TestFinderScriptCompiles(t *testing.T) {
	if _, err := os.Stat("/usr/bin/osacompile"); err != nil {
		t.Skip("osacompile is not available")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "finder.applescript")
	out := filepath.Join(dir, "finder.scpt")
	writeFile(t, src, strings.Join(finderScript, "\n")+"\n")
	if b, err := exec.Command("/usr/bin/osacompile", "-o", out, src).CombinedOutput(); err != nil {
		t.Fatalf("osacompile: %v: %s", err, b)
	}
	compiled, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(compiled, []byte("fvtg")) {
		t.Fatal("the script refers to Finder's target property instead of its own variable")
	}
	if !bytes.Contains(compiled, []byte("askcleanItem")) {
		t.Fatal("the script's variable is not compiled as a variable")
	}
}

// On macOS the home folder and the folders above it can also be reached
// through /System/Volumes/Data (a firmlink: same file, different name, same
// device). Those names are refused too, and so is the Data volume itself.
// prepare only checks; nothing is deleted.
func TestPrepareRefusesDataVolumeNames(t *testing.T) {
	const data = "/System/Volumes/Data"
	if fi, err := os.Lstat(data); err != nil || !fi.IsDir() {
		t.Skip("no Data volume")
	}
	tmp := resolved(t, t.TempDir()) // /private/var/folders/..., firmlinked
	home := filepath.Join(tmp, "home")
	writeFile(t, filepath.Join(home, "precious.txt"), "precious")
	setHome(t, home)
	alias := data + home
	if fi, err := os.Stat(alias); err != nil || !fi.IsDir() {
		t.Skipf("%s is not reachable here", alias)
	}
	for _, p := range []string{alias, filepath.Dir(alias), data} {
		if _, err := prepare(p); !isRefused(err) {
			t.Errorf("prepare(%s) = %v, want a refusal", p, err)
		}
	}
	if err := Remove(alias); !isRefused(err) {
		t.Fatalf("Remove(%s) = %v", alias, err)
	}
	if _, err := MoveToTrash(alias); !isRefused(err) {
		t.Fatalf("MoveToTrash(%s) = %v", alias, err)
	}
	if readFile(t, filepath.Join(home, "precious.txt")) != "precious" {
		t.Fatal("the home folder was touched")
	}
	// Something inside the home folder, by either name, is still fine.
	if _, err := prepare(filepath.Join(alias, "precious.txt")); err != nil {
		t.Fatalf("a file in the home folder was refused: %v", err)
	}
}

// The Data volume's top folder has the same device number as / and the
// folders above it, so only the mount table showed it as a volume top. It is
// refused even when the mount table says nothing about it.
func TestPrepareRefusesDataVolumeWithoutMountTable(t *testing.T) {
	const data = "/System/Volumes/Data"
	if fi, err := os.Lstat(data); err != nil || !fi.IsDir() {
		t.Skip("no Data volume")
	}
	setMounts(t, []string{"/"}, nil)
	for _, p := range []string{data, data + "/", "/system/volumes/data"} {
		if _, err := prepare(p); !isRefused(err) {
			t.Errorf("prepare(%s) = %v, want a refusal", p, err)
		}
	}
}
