//go:build !unix && !windows

package move

import (
	"io/fs"
	"os"
)

// openNoFollow opens path for reading. openSource then checks it is still
// the file that was listed, which catches a link swapped in.
func openNoFollow(path string) (*os.File, error) { return os.Open(path) }

// isTooLarge cannot recognise an over-sized file on this OS.
func isTooLarge(error) bool { return false }

// isNoSpace cannot recognise a full drive on this OS.
func isNoSpace(error) bool { return false }

// devOf cannot tell drives apart on this system.
func devOf(fs.FileInfo) (uint64, bool) { return 0, false }
