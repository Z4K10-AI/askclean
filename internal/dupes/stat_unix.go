//go:build darwin || linux || freebsd || openbsd || netbsd || dragonfly

package dupes

import (
	"io/fs"
	"os"
	"syscall"
)

// fileKey identifies a file on disk independent of its name.
type fileKey struct{ dev, ino uint64 }

// linkKey returns the identity of a file that has more than one hard link:
// all its names are the same file, so they are never duplicates of each
// other.
func linkKey(info fs.FileInfo) (fileKey, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Nlink <= 1 {
		return fileKey{}, false
	}
	return fileKey{uint64(st.Dev), uint64(st.Ino)}, true
}

// sameAsWalked reports whether the opened file is the one the walk found
// (same device and inode), so a file swapped in after the walk is not read.
func sameAsWalked(walked, opened fs.FileInfo) bool { return os.SameFile(walked, opened) }

// deviceOf returns the ID of the filesystem that holds the entry.
func deviceOf(info fs.FileInfo) (uint64, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return uint64(st.Dev), true
}
