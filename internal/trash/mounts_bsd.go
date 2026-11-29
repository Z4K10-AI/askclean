//go:build darwin || freebsd

package trash

import "golang.org/x/sys/unix"

// systemMountPoints asks the kernel for every mounted filesystem
// (getfsstat). MNT_NOWAIT returns what the kernel already knows, so a
// network share that stopped answering cannot make this hang.
func systemMountPoints() ([]string, error) {
	n, err := unix.Getfsstat(nil, unix.MNT_NOWAIT)
	if err != nil || n <= 0 {
		return nil, errNoMountTable
	}
	for try := 0; try < 4; try++ {
		buf := make([]unix.Statfs_t, n+16)
		got, err := unix.Getfsstat(buf, unix.MNT_NOWAIT)
		if err != nil || got <= 0 {
			return nil, errNoMountTable
		}
		if got < len(buf) {
			out := make([]string, 0, got)
			for i := range buf[:got] {
				if m := cString(buf[i].Mntonname[:]); m != "" {
					out = append(out, m)
				}
			}
			return out, nil
		}
		// More filesystems were mounted meanwhile; ask again.
		n = got * 2
	}
	return nil, errNoMountTable
}
