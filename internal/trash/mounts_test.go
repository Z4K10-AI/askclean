package trash

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Z4K10-AI/askclean/internal/fsutil"
)

// setMounts makes mountPoints return mps (or err) for the rest of the test.
func setMounts(t *testing.T, mps []string, err error) {
	t.Helper()
	old := mountPoints
	mountPoints = func() ([]string, error) { return mps, err }
	t.Cleanup(func() { mountPoints = old })
}

// mountFixture makes <tmp>/data with a file, a sub folder and a folder
// "nas" that stands for a mounted drive.
func mountFixture(t *testing.T) (data, nas string) {
	t.Helper()
	tmp := resolved(t, t.TempDir())
	data = filepath.Join(tmp, "data")
	nas = filepath.Join(data, "nas")
	writeFile(t, filepath.Join(data, "file.txt"), "mine")
	writeFile(t, filepath.Join(data, "dir", "x.txt"), "mine")
	writeFile(t, filepath.Join(nas, "precious.txt"), "on the other drive")
	writeFile(t, filepath.Join(nas, "sub", "deep.txt"), "on the other drive")
	return data, nas
}

func checkUntouched(t *testing.T, data, nas string) {
	t.Helper()
	for _, p := range []string{
		filepath.Join(data, "file.txt"), filepath.Join(data, "dir", "x.txt"),
		filepath.Join(nas, "precious.txt"), filepath.Join(nas, "sub", "deep.txt"),
	} {
		if !exists(p) {
			t.Fatalf("%s was deleted", p)
		}
	}
}

// A folder with another filesystem mounted inside it is refused by both
// Remove and MoveToTrash before anything is touched: the mounted drive's
// contents were never measured or shown (on Linux and FreeBSD os.RemoveAll
// would have emptied it).
func TestMountInsideIsRefused(t *testing.T) {
	data, nas := mountFixture(t)
	setMounts(t, []string{"/", nas}, nil)

	err := Remove(data)
	if !isRefused(err) || !strings.Contains(err.Error(), nas) {
		t.Fatalf("Remove = %v, want a refusal naming %s", err, nas)
	}
	checkUntouched(t, data, nas)
	// MoveToTrash is only called where the Trash is a test folder; on
	// Windows it would be the real Recycle Bin.
	if runtime.GOOS != "windows" {
		if _, err := MoveToTrash(data); !isRefused(err) {
			t.Fatalf("MoveToTrash = %v, want a refusal", err)
		}
		checkUntouched(t, data, nas)
	}
	// The parent of the parent is refused too, and so is the mount point
	// itself (also when it is the same filesystem, like a bind mount).
	if _, err := prepare(filepath.Dir(data)); !isRefused(err) {
		t.Fatalf("prepare(parent) = %v", err)
	}
	if _, err := prepare(nas); !isRefused(err) || !strings.Contains(err.Error(), "top folder") {
		t.Fatalf("prepare(mount point) = %v", err)
	}
	// Things next to the mount, or inside it, are fine.
	if _, err := prepare(filepath.Join(data, "dir")); err != nil {
		t.Fatalf("prepare(sibling) = %v", err)
	}
	if _, err := prepare(filepath.Join(nas, "sub")); err != nil {
		t.Fatalf("prepare(inside the mount) = %v", err)
	}
	// Files are never checked against the mount table.
	setMounts(t, nil, errors.New("must not be read for a file"))
	if _, err := prepare(filepath.Join(data, "file.txt")); err != nil {
		t.Fatalf("prepare(file) = %v", err)
	}
}

// Without a mount table, folders are walked and a folder on another device
// is found.
func TestMountInsideFoundByWalk(t *testing.T) {
	skipWindows(t)
	data, nas := mountFixture(t)
	setMounts(t, nil, errNoMountTable)
	if _, err := prepare(data); err != nil {
		t.Fatalf("no mounts: %v", err)
	}
	fakeVolume(t, nas)
	err := Remove(data)
	if !isRefused(err) || !strings.Contains(err.Error(), nas) {
		t.Fatalf("Remove = %v, want a refusal naming %s", err, nas)
	}
	checkUntouched(t, data, nas)
}

func TestMountRelation(t *testing.T) {
	sep := string(filepath.Separator)
	p := filepath.Join(sep+"u", "me", "data")
	tests := []struct {
		m            string
		self, inside bool
	}{
		{p, true, false},
		{p + sep, true, false},
		{filepath.Join(p, "nas"), false, true},
		{filepath.Join(p, "a", "b", "c"), false, true},
		{sep, false, false},
		{filepath.Join(sep+"u", "me"), false, false},
		{p + "2", false, false},
		{filepath.Join(sep+"u", "me", "dat"), false, false},
	}
	for _, tc := range tests {
		self, inside := mountRelation(p, tc.m)
		if self != tc.self || inside != tc.inside {
			t.Errorf("mountRelation(%q, %q) = %v, %v; want %v, %v", p, tc.m, self, inside, tc.self, tc.inside)
		}
	}
}

func TestDarwinAliases(t *testing.T) {
	tests := []struct {
		in   string
		want []string
	}{
		{"/System/Volumes/Data/Users/me", []string{"/System/Volumes/Data/Users/me", "/Users/me"}},
		{"/system/volumes/data/Users/me", []string{"/system/volumes/data/Users/me", "/Users/me"}},
		{"/System/Volumes/Data", []string{"/System/Volumes/Data"}},
		{"/System/Volumes/DataX/a", []string{"/System/Volumes/DataX/a"}},
		{"/Users/me", []string{"/Users/me"}},
	}
	for _, tc := range tests {
		got := darwinAliases(tc.in)
		if strings.Join(got, "|") != strings.Join(tc.want, "|") {
			t.Errorf("darwinAliases(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	if runtime.GOOS == "darwin" {
		// A mount listed under its /Users name is found inside the same
		// folder reached through /System/Volumes/Data, and the other way
		// round.
		if _, in := mountRelation("/System/Volumes/Data/Users/me/data", "/Users/me/data/nas"); !in {
			t.Error("mount not found through the Data volume name")
		}
		if _, in := mountRelation("/Users/me/data", "/System/Volumes/Data/Users/me/data/nas"); !in {
			t.Error("mount listed under the Data volume name not found")
		}
		if self, _ := mountRelation("/System/Volumes/Data", "/System/Volumes/Data"); !self {
			t.Error("the Data volume is not its own mount point")
		}
	}
}

func TestParseMountinfo(t *testing.T) {
	const info = `22 1 8:1 / / rw,relatime shared:1 - ext4 /dev/sda1 rw
36 22 0:31 / /home/me/my\040drive rw,nosuid shared:2 - fuse.sshfs me@nas:/ rw
37 22 8:1 /home/me/Documents /home/me/data/docs rw - ext4 /dev/sda1 rw
38 22 0:32 / /home/me/odd\134name\011tab rw - tmpfs tmpfs rw
bad line
`
	got, err := parseMountinfo(strings.NewReader(info))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"/", "/home/me/my drive", "/home/me/data/docs", "/home/me/odd\\name\ttab"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q, want %q", got, want)
	}
	if _, err := parseMountinfo(strings.NewReader("")); err == nil {
		t.Fatal("an empty mount table was accepted")
	}
}

func TestUnescapeOctal(t *testing.T) {
	for in, want := range map[string]string{
		`plain`:     "plain",
		`a\040b`:    "a b",
		`a\134`:     `a\`,
		`trail\04`:  `trail\04`,
		`not\999`:   `not\999`,
		`big\777x`:  `big\777x`,
		`\011\012x`: "\t\nx",
	} {
		if got := unescapeOctal(in); got != want {
			t.Errorf("unescapeOctal(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSystemMountPoints(t *testing.T) {
	mps, err := systemMountPoints()
	switch runtime.GOOS {
	case "linux", "darwin", "freebsd":
		if err != nil {
			t.Skipf("no mount table here: %v", err)
		}
		found := false
		for _, m := range mps {
			if m == "/" {
				found = true
			}
		}
		if !found {
			t.Fatalf("/ is not in the mount table: %q", mps)
		}
	case "windows":
		// Every local volume with its drive letters and mounted folders.
		if err != nil {
			t.Fatalf("windows: %v", err)
		}
		sys := os.Getenv("SystemDrive")
		if sys == "" {
			sys = "C:"
		}
		found := false
		for _, m := range mps {
			if fsutil.SamePath(m, sys+`\`) {
				found = true
			}
		}
		if !found {
			t.Fatalf("the system drive %s is not in the mount table: %q", sys, mps)
		}
	default:
		if !errors.Is(err, errNoMountTable) {
			t.Fatalf("got %v", err)
		}
	}
}
