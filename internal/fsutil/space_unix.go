//go:build darwin || linux || freebsd || dragonfly

package fsutil

import "golang.org/x/sys/unix"

func freeSpace(path string) (DiskSpace, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return DiskSpace{}, err
	}
	bs := blockSize(&st)
	return DiskSpace{
		Total: int64(st.Blocks) * bs,
		Free:  int64(st.Bavail) * bs,
	}, nil
}
