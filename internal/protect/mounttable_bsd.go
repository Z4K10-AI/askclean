//go:build darwin || freebsd

package protect

import "golang.org/x/sys/unix"

// mountTable lists the folders where drives and volumes are mounted.
var mountTable = func() ([]string, error) {
	for try := 0; try < 3; try++ {
		n, err := unix.Getfsstat(nil, unix.MNT_NOWAIT)
		if err != nil {
			return nil, err
		}
		buf := make([]unix.Statfs_t, n+8)
		got, err := unix.Getfsstat(buf, unix.MNT_NOWAIT)
		if err != nil {
			return nil, err
		}
		if got >= len(buf) {
			continue // more volumes appeared meanwhile: the list may be cut short
		}
		out := make([]string, 0, got)
		for i := 0; i < got; i++ {
			out = append(out, unix.ByteSliceToString(buf[i].Mntonname[:]))
		}
		return out, nil
	}
	return nil, unix.EAGAIN
}
