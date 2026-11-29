//go:build !unix && !windows

package protect

import "io/fs"

// isMountPoint cannot be told on this system; drive roots are still caught
// by the path checks.
func isMountPoint(string) bool { return false }

// deviceOf is not known on this system.
func deviceOf(fs.FileInfo) (uint64, bool) { return 0, false }
