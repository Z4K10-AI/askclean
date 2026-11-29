//go:build linux

package fsutil

import "golang.org/x/sys/unix"

func blockSize(st *unix.Statfs_t) int64 {
	if st.Frsize > 0 {
		return int64(st.Frsize)
	}
	return int64(st.Bsize)
}
