//go:build unix

package protect

import (
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// isMountPoint reports whether p is a real folder on a different device
// from its parent folder: the top folder of a mounted volume.
func isMountPoint(p string) bool {
	fi, err := os.Lstat(p)
	if err != nil || !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
		return false
	}
	parent, err := os.Lstat(filepath.Dir(p))
	if err != nil {
		return false
	}
	a, ok1 := deviceOf(fi)
	b, ok2 := deviceOf(parent)
	return ok1 && ok2 && a != b
}

// deviceOf returns the device number of the file system holding fi.
func deviceOf(fi fs.FileInfo) (uint64, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return uint64(st.Dev), true
}
