//go:build darwin || linux || freebsd || openbsd || netbsd || dragonfly

package scan

import (
	"io/fs"
	"syscall"
)

// fileKey identifies a file on disk independent of its name, so a file with
// several hard links is counted once.
type fileKey struct{ dev, ino uint64 }

// linkKey returns the identity of a file that has more than one hard link.
// Files with a single link do not need tracking, so ok is false for them.
func linkKey(info fs.FileInfo) (fileKey, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Nlink <= 1 {
		return fileKey{}, false
	}
	return fileKey{uint64(st.Dev), uint64(st.Ino)}, true
}

// deviceOf returns the ID of the filesystem that holds the entry.
func deviceOf(info fs.FileInfo) (uint64, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return uint64(st.Dev), true
}

// allocatedOf returns the bytes the entry really uses on disk (blocks are
// always 512 bytes in st_blocks), which is what deleting it frees.
func allocatedOf(info fs.FileInfo) int64 {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return int64(st.Blocks) * 512
	}
	return info.Size()
}
