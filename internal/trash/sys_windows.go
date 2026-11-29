//go:build windows

package trash

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"

	"github.com/Z4K10-AI/askclean/internal/fsutil"
)

// Device numbers and owners are not needed on Windows: the Recycle Bin is
// reached through the shell, not by renaming.
func devOfInfo(fs.FileInfo) (uint64, bool) { return 0, false }
func ownerOf(fs.FileInfo) (int, bool)      { return 0, false }

// isMountPoint reports whether the folder p is the top folder of a volume:
// a drive root, or a volume mounted on an empty NTFS folder.
func isMountPoint(p string, info fs.FileInfo) bool {
	if !info.IsDir() {
		return false
	}
	vol, err := volumePath(p)
	if err != nil {
		return false
	}
	return fsutil.SamePath(strings.TrimRight(vol, `\`), strings.TrimRight(p, `\`))
}

// removeAll permanently deletes the folder p. It uses removeTree, which
// never descends into junctions or other reparse points: they are removed
// as links, so nothing they point to is touched.
func removeAll(t target) error { return removeTree(t.path) }

// checkPathName refuses names the Windows path functions would quietly
// change (see windowsNameProblem): askclean must act on exactly the item
// that was approved.
func checkPathName(p string) error {
	if why := windowsNameProblem(p, filepath.VolumeName(p)); why != "" {
		return &RefusedError{Path: p, Reason: why}
	}
	return nil
}

// checkLongName refuses an existing path that Windows knows by another
// name: a short 8.3 name such as C:\Users\JOHNSM~1 for C:\Users\John Smith.
// Every other check (protected places, the home folder) compares names, so
// such a path could slip past them.
func checkLongName(p string) error {
	long, err := longPathName(p)
	if err != nil {
		// Short names always contain "~". Without one there is nothing to
		// expand, so a failed check does not matter.
		if strings.Contains(strings.TrimPrefix(p, filepath.VolumeName(p)), "~") {
			return &RefusedError{Path: p, Reason: "askclean could not check whether the path uses a short 8.3 name (" + err.Error() + ")"}
		}
		return nil
	}
	if !strings.EqualFold(long, p) {
		return &RefusedError{Path: p, Reason: "Windows knows it by a different name, " + long + " (the path uses a short 8.3 name); use the full name"}
	}
	return nil
}

// longPathName returns the long form of the existing path p
// (GetLongPathNameW).
func longPathName(p string) (string, error) {
	p16, err := windows.UTF16FromString(p)
	if err != nil {
		return "", err
	}
	buf := make([]uint16, len(p16)+64)
	for try := 0; try < 4; try++ {
		n, err := windows.GetLongPathName(&p16[0], &buf[0], uint32(len(buf)))
		if err != nil {
			return "", err
		}
		if n == 0 {
			return "", errors.New("Windows returned an empty name")
		}
		if int(n) < len(buf) {
			return windows.UTF16ToString(buf[:n]), nil
		}
		buf = make([]uint16, n+1)
	}
	return "", errors.New("the name kept changing")
}
