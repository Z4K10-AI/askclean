//go:build darwin

package move

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// noCache turns off the macOS file cache for f (F_NOCACHE), so data written
// through f does not linger in memory and data read through f comes from
// the drive. Best effort.
func noCache(f *os.File) {
	_, _ = unix.FcntlInt(f.Fd(), unix.F_NOCACHE, 1)
}

// syncFile pushes f's data to the drive with a plain fsync. On macOS
// (*os.File).Sync uses F_FULLFSYNC, which also empties the drive's own
// cache and is very slow when repeated for every file; syncVolume does that
// once at the end instead.
func syncFile(f *os.File) error {
	return unix.Fsync(int(f.Fd()))
}

// syncVolume asks the drive holding dir to write its own cache to
// permanent storage (F_FULLFSYNC). Best effort.
func syncVolume(dir string) {
	f, err := os.Open(dir)
	if err != nil {
		return
	}
	_ = f.Sync()
	f.Close()
}

// renameNoReplace renames from to to, failing if to already exists.
func renameNoReplace(from, to string) error {
	err := unix.RenameatxNp(unix.AT_FDCWD, from, unix.AT_FDCWD, to, unix.RENAME_EXCL)
	if err == nil {
		return nil
	}
	if errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.EOPNOTSUPP) || errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOSYS) {
		return renameCheck(from, to) // the drive's format does not support RENAME_EXCL
	}
	return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
}

// blockSize returns the allocation unit of the drive holding dir (the
// smallest amount of space any file or folder takes there), or 0 when it is
// unknown or the reported block size says little about the space files take
// (network shares, ZFS).
func blockSize(dir string) int64 {
	var st unix.Statfs_t
	if unix.Statfs(dir, &st) != nil {
		return 0
	}
	switch unix.ByteSliceToString(st.Fstypename[:]) {
	case "nfs", "smbfs", "afpfs", "webdav", "ftp", "cifs", "zfs":
		return 0
	}
	return int64(st.Bsize)
}
