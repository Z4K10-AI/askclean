//go:build darwin || freebsd

package ui

import (
	"strings"

	"golang.org/x/sys/unix"
)

// sysRemoteFS names the kind of filesystem path is on when it is a network
// filesystem (SMB, NFS, AFP, WebDAV …) or a view of other folders (FUSE
// filesystems such as sshfs, bindfs or mergerfs, FreeBSD's nullfs and
// unionfs), or returns "" for an ordinary local drive.
func sysRemoteFS(path string) string {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return ""
	}
	name := unix.ByteSliceToString(st.Fstypename[:])
	if st.Flags&unix.MNT_LOCAL == 0 {
		if name == "" {
			name = "network"
		}
		return name
	}
	for _, v := range []string{"fuse", "macfuse", "osxfuse", "nullfs", "unionfs", "bindfs", "mergerfs", "sshfs", "rclone"} {
		if strings.HasPrefix(name, v) {
			return name
		}
	}
	return ""
}
