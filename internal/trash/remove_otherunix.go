//go:build unix && !linux && !darwin && !freebsd

package trash

import "os"

// removeAll permanently deletes the folder t.path. os.RemoveAll works
// relative to open folder handles and never follows symbolic links. These
// systems have no mount table askclean reads, so checkMounts has already
// walked the folder and refused it if another filesystem is mounted inside.
func removeAll(t target) error { return os.RemoveAll(t.path) }
