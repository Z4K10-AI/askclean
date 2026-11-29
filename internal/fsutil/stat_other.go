//go:build !(darwin || linux || freebsd || openbsd || netbsd || dragonfly || windows)

package fsutil

import "io/fs"

type fileID struct{}

// Hard links cannot be told apart here; every file is counted.
func idOf(fs.FileInfo) (fileID, bool) { return fileID{}, false }

func deviceOf(fs.FileInfo) (uint64, bool) { return 0, false }

// allocated: the file length is all that is known. Directories count as 0.
func allocated(info fs.FileInfo) int64 {
	if info.IsDir() {
		return 0
	}
	return info.Size()
}
