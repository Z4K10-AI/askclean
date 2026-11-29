//go:build windows

package protect

import (
	"io/fs"
	"os"
	"strings"

	"golang.org/x/sys/windows"

	"github.com/Z4K10-AI/askclean/internal/fsutil"
)

// isMountPoint reports whether the folder p is the top folder of a volume:
// a drive root or a volume mounted on an NTFS folder. A folder where a
// volume is mounted is a reparse point, which Go reports as irregular
// rather than as a folder, so those are asked about too.
func isMountPoint(p string) bool {
	fi, err := os.Lstat(p)
	if err != nil || (!fi.IsDir() && fi.Mode()&fs.ModeIrregular == 0) {
		return false
	}
	p16, err := windows.UTF16FromString(p)
	if err != nil {
		return false
	}
	buf := make([]uint16, len(p16)+64)
	if err := windows.GetVolumePathName(&p16[0], &buf[0], uint32(len(buf))); err != nil {
		return false
	}
	vol := windows.UTF16ToString(buf)
	return fsutil.SamePath(strings.TrimRight(vol, `\`), strings.TrimRight(p, `\`))
}

// deviceOf is not used on Windows: volumes mounted on folders are found in
// the list of volumes (see mountTable), or else with isMountPoint.
func deviceOf(fs.FileInfo) (uint64, bool) { return 0, false }
