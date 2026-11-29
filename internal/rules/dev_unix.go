//go:build darwin || linux || freebsd || openbsd || netbsd || dragonfly

package rules

import (
	"io/fs"
	"syscall"
)

// deviceID returns the id of the volume that holds a file, so the project
// search can stay on one volume.
func deviceID(fi fs.FileInfo) (uint64, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return uint64(st.Dev), true
}
