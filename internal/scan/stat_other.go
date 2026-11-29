//go:build !(darwin || linux || freebsd || openbsd || netbsd || dragonfly)

package scan

import "io/fs"

// fileKey is empty here: on Windows hard links are rare in user folders and
// os.FileInfo does not carry a file ID, so every file is counted.
type fileKey struct{}

func linkKey(fs.FileInfo) (fileKey, bool) { return fileKey{}, false }

// deviceOf is unknown here. Staying on one filesystem is still ensured on
// Windows because volume mount points are reparse points, which Go reports
// as non-directories, so walks never enter them.
func deviceOf(fs.FileInfo) (uint64, bool) { return 0, false }

// allocatedOf uses the file length, because cluster usage is not exposed
// through os.FileInfo here. Folders count as 0.
func allocatedOf(info fs.FileInfo) int64 {
	if info.IsDir() {
		return 0
	}
	return info.Size()
}
