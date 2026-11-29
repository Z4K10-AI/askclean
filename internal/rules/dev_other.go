//go:build !(darwin || linux || freebsd || openbsd || netbsd || dragonfly)

package rules

import "io/fs"

// deviceID is not available here (Windows reports mount points and
// junctions as reparse points, which the search skips anyway).
func deviceID(fs.FileInfo) (uint64, bool) { return 0, false }
