//go:build linux

package move

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// renameNoReplace renames from to to, failing if to already exists.
func renameNoReplace(from, to string) error {
	err := unix.Renameat2(unix.AT_FDCWD, from, unix.AT_FDCWD, to, unix.RENAME_NOREPLACE)
	if err == nil {
		return nil
	}
	if errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EOPNOTSUPP) {
		return renameCheck(from, to) // old kernel, or the drive's format lacks RENAME_NOREPLACE
	}
	return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
}

// blockSize returns the allocation unit of the drive holding dir (the
// smallest amount of space any file or folder takes there; on FAT and
// exFAT drives the cluster size), or 0 when it is unknown or the reported
// block size says little about the space files take (network shares, ZFS).
func blockSize(dir string) int64 {
	var st unix.Statfs_t
	if unix.Statfs(dir, &st) != nil {
		return 0
	}
	switch uint32(st.Type) {
	case 0x6969, // NFS
		0x517b,     // SMB
		0xff534d42, // CIFS
		0xfe534d42, // SMB2
		0x5346414f, // AFS
		0x73757245, // Coda
		0x01021997, // 9P
		0x00c36400, // Ceph
		0x2fc12fc1: // ZFS, which reports its biggest block size, not its smallest
		return 0
	}
	if st.Frsize > 0 {
		return int64(st.Frsize)
	}
	return int64(st.Bsize)
}
