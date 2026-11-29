//go:build darwin || freebsd

package scan

import "golang.org/x/sys/unix"

// pseudoFS reports whether path is on a filesystem with no disk behind it
// (devfs, procfs ...) or on the automounter (autofs, which can try to reach
// network servers). Largest leaves those out when they are mounted below its
// root, because measuring them frees no disk space.
func pseudoFS(path string) bool {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return false
	}
	switch unix.ByteSliceToString(st.Fstypename[:]) {
	case "devfs", "autofs", "procfs", "linprocfs", "linsysfs", "fdescfs", "mqueuefs", "tmpfs":
		return true
	}
	return false
}
