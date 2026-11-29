//go:build !(darwin || linux || freebsd || openbsd || netbsd || dragonfly)

package dupes

import "io/fs"

// fileKey is empty here: os.FileInfo from a directory walk carries no file
// ID on Windows. Hard links are instead caught after hashing, by comparing
// the opened files with os.SameFile.
type fileKey struct{}

func linkKey(fs.FileInfo) (fileKey, bool) { return fileKey{}, false }

// sameAsWalked compares length and modification time. File IDs from a
// directory listing are not reliably comparable with those of an opened
// file on every Windows filesystem (ReFS), and a false "different" here
// would silently hide every duplicate. Find also checks, just before
// opening, that the path is still a regular file and not a link.
func sameAsWalked(walked, opened fs.FileInfo) bool {
	return walked.Size() == opened.Size() && walked.ModTime().Equal(opened.ModTime())
}

// deviceOf is unknown here. Walks still stay on one volume on Windows,
// because mount points are reparse points, which Go never walks into.
func deviceOf(fs.FileInfo) (uint64, bool) { return 0, false }
