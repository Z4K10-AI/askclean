//go:build windows

package trash

import (
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func shortPathName(p string) (string, error) {
	p16, err := windows.UTF16FromString(p)
	if err != nil {
		return "", err
	}
	buf := make([]uint16, len(p16)+64)
	n, err := windows.GetShortPathName(&p16[0], &buf[0], uint32(len(buf)))
	if err != nil {
		return "", err
	}
	return windows.UTF16ToString(buf[:n]), nil
}

// Names Windows would read as a different item are refused before
// anything happens: a final dot or space (dropped by Windows), a stream
// name, and a short 8.3 name (which also slipped past the home folder
// check). Only prepare and Remove are called: MoveToTrash would use the
// real Recycle Bin.
func TestPrepareRefusesWindowsAliases(t *testing.T) {
	tmp := resolved(t, t.TempDir())
	long := filepath.Join(tmp, "Long Folder Name")
	writeFile(t, filepath.Join(long, "precious.txt"), "precious")
	for _, p := range []string{long + ".", long + " ", filepath.Join(long, "precious.txt") + ":x", filepath.Join(long+".", "precious.txt")} {
		if _, err := prepare(p); !isRefused(err) {
			t.Errorf("prepare(%q) = %v, want a refusal", p, err)
		}
	}
	if _, err := prepare(long); err != nil {
		t.Fatalf("the long name was refused: %v", err)
	}
	short, err := shortPathName(long)
	if err != nil || strings.EqualFold(short, long) {
		t.Skipf("this drive has no 8.3 names (%v)", err)
	}
	if _, err := prepare(short); !isRefused(err) {
		t.Fatalf("prepare(%q) = %v, want a refusal", short, err)
	}
	setHome(t, long)
	if err := Remove(short); !isRefused(err) {
		t.Fatalf("Remove(%q) = %v, want a refusal", short, err)
	}
	if readFile(t, filepath.Join(long, "precious.txt")) != "precious" {
		t.Fatal("the home folder was touched")
	}
}

func TestRecycleBinFolder(t *testing.T) {
	tmp := resolved(t, t.TempDir())
	bin, err := recycleBinFolder(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(bin, `\$Recycle.Bin\S-1-`) || !strings.EqualFold(filepath.VolumeName(bin), filepath.VolumeName(tmp)) {
		t.Fatalf("recycleBinFolder = %s", bin)
	}
}

// The Recycle Bin settings of the temporary folder's drive can be read
// without changing anything; on a normal test machine the Recycle Bin is
// on, so a small file is not refused.
func TestReadBinSettings(t *testing.T) {
	tmp := resolved(t, t.TempDir())
	s := readBinSettings(tmp)
	if !strings.EqualFold(filepath.VolumeName(s.drive), filepath.VolumeName(tmp)) {
		t.Fatalf("drive = %q for %s", s.drive, tmp)
	}
	root, err := volumePath(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if g, ok := volumeGUID(root); !ok || len(g) != 38 {
		t.Fatalf("volumeGUID(%s) = %q, %v", root, g, ok)
	}
	f := filepath.Join(tmp, "small.txt")
	writeFile(t, f, "x")
	if !s.off {
		if why := recycleProblem(f, fileInfo(t, f), s); why != "" {
			t.Fatalf("a one-byte file was refused: %s", why)
		}
	}
}
