//go:build freebsd

package move

import "golang.org/x/sys/unix"

// blockSize returns the allocation unit of the drive holding dir (the
// smallest amount of space any file or folder takes there), or 0 when it is
// unknown or the drive is a network share.
func blockSize(dir string) int64 {
	var st unix.Statfs_t
	if unix.Statfs(dir, &st) != nil {
		return 0
	}
	switch unix.ByteSliceToString(st.Fstypename[:]) {
	case "nfs", "smbfs", "fusefs.sshfs":
		return 0
	}
	return int64(st.Bsize)
}
