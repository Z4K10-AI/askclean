//go:build linux

package ui

import "golang.org/x/sys/unix"

// remoteMagic names the network filesystems, and the filesystems that show
// other folders a second time, by their statfs magic number.
var remoteMagic = map[uint32]string{
	0x6969:     "NFS",
	0x517b:     "SMB",
	0xfe534d42: "SMB",
	0xff534d42: "CIFS",
	0x65735546: "FUSE", // sshfs, mergerfs, bindfs, rclone, Unraid's /mnt/user …
	0x01021997: "9P",   // WSL's Windows drives, virtual machine shares
	0x00c36400: "Ceph",
	0x5346414f: "AFS",
	0x6b414653: "AFS",
	0x73757245: "Coda",
	0x564c:     "NCP",
	0x794c7630: "overlay",
	0x786f4256: "VirtualBox shared folder",
	0x0bd00bd0: "Lustre",
	0x47504653: "GPFS",
}

// sysRemoteFS names the kind of filesystem path is on when it is a network
// filesystem or a view of other folders, or returns "" for an ordinary
// local drive.
func sysRemoteFS(path string) string {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return ""
	}
	return remoteMagic[uint32(st.Type)]
}
