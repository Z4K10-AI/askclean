//go:build unix

package move

import (
	"errors"
	"io/fs"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// openNoFollow opens path for reading but fails if path is a symbolic link.
// O_NONBLOCK keeps a named pipe swapped in for a file from blocking the
// open; it has no effect on reading regular files.
func openNoFollow(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
}

// isTooLarge reports whether err means one file is bigger than the drive's
// format allows (FAT32 stops at 4 GB).
func isTooLarge(err error) bool { return errors.Is(err, unix.EFBIG) }

// isNoSpace reports whether err means the drive (or the user's quota) is full.
func isNoSpace(err error) bool {
	return errors.Is(err, unix.ENOSPC) || errors.Is(err, unix.EDQUOT)
}

// devOf returns the device (drive) number of the entry described by fi.
func devOf(fi fs.FileInfo) (uint64, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || st == nil {
		return 0, false
	}
	return uint64(st.Dev), true
}
