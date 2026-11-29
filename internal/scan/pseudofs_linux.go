//go:build linux

package scan

import "golang.org/x/sys/unix"

// pseudoFS reports whether path is on a filesystem with no disk behind it
// (/proc, /sys, /dev, /run, cgroups ...) or on an automounter. Measuring
// those is slow, can report absurd sizes (/proc/kcore) and frees no disk
// space, so Largest leaves them out when they are mounted below its root.
func pseudoFS(path string) bool {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return false
	}
	switch uint32(st.Type) {
	case uint32(unix.PROC_SUPER_MAGIC),
		uint32(unix.SYSFS_MAGIC),
		uint32(unix.DEVPTS_SUPER_MAGIC),
		uint32(unix.TMPFS_MAGIC),
		uint32(unix.RAMFS_MAGIC),
		uint32(unix.CGROUP_SUPER_MAGIC),
		uint32(unix.CGROUP2_SUPER_MAGIC),
		uint32(unix.DEBUGFS_MAGIC),
		uint32(unix.TRACEFS_MAGIC),
		uint32(unix.SECURITYFS_MAGIC),
		uint32(unix.PSTOREFS_MAGIC),
		uint32(unix.BPF_FS_MAGIC),
		uint32(unix.EFIVARFS_MAGIC),
		uint32(unix.HUGETLBFS_MAGIC),
		uint32(unix.BINFMTFS_MAGIC),
		uint32(unix.NSFS_MAGIC),
		uint32(unix.AUTOFS_SUPER_MAGIC):
		return true
	}
	return false
}
