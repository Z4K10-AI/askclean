//go:build linux || freebsd

package move

import (
	"os"

	"golang.org/x/sys/unix"
)

// noCache tells the kernel f's cached pages are not needed
// (posix_fadvise DONTNEED). After a file is flushed this drops the written
// data from memory, and before verification it makes reads come from the
// drive. Best effort.
func noCache(f *os.File) {
	_ = unix.Fadvise(int(f.Fd()), 0, 0, unix.FADV_DONTNEED)
}
