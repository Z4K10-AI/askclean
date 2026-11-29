//go:build unix

package trash

import (
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// devOfInfo returns the device number from a Unix stat result.
func devOfInfo(info fs.FileInfo) (uint64, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return uint64(st.Dev), true
}

// ownerOf returns the numeric owner from a Unix stat result.
func ownerOf(info fs.FileInfo) (int, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return int(st.Uid), true
}

// isMountPoint reports whether p is a real folder on a different device from
// its parent folder, which is what the top folder of a mounted volume is.
func isMountPoint(p string, info fs.FileInfo) bool {
	if !isPlainDir(info) {
		return false
	}
	parent, err := os.Lstat(filepath.Dir(p))
	if err != nil {
		return false
	}
	d1, ok1 := devOfInfo(info)
	d2, ok2 := devOfInfo(parent)
	return ok1 && ok2 && d1 != d2
}

// checkPathName and checkLongName are for Windows, where a name can stand
// for a differently named item. Unix names are taken as they are.
func checkPathName(string) error { return nil }
func checkLongName(string) error { return nil }
