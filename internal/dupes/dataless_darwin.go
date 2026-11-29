//go:build darwin

package dupes

import (
	"io/fs"
	"syscall"

	"golang.org/x/sys/unix"
)

// cloudOnly reports whether the file's content is not on this Mac (an
// iCloud Drive file evicted by "Optimize Mac Storage"). Reading it would
// download it, so it is never hashed; it takes no space here anyway.
func cloudOnly(info fs.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Flags&unix.SF_DATALESS != 0
}
