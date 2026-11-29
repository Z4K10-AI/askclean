package move

import "io/fs"

// sameDrive tells whether the entries found inside a folder are on that
// folder's own drive. askclean never copies (and so never offers to delete)
// another drive's contents along with a folder: a network share, a USB
// drive or a disk image mounted somewhere inside it.
//
// A different device number means another drive or volume. On Linux a
// folder can also be mounted a second time somewhere else ("bind mount"),
// which keeps its device number, so there a different mount ID counts too.
type sameDrive struct {
	dev, mnt         uint64
	haveDev, haveMnt bool
}

// newSameDrive records the drive of root, described by info.
func newSameDrive(root string, info fs.FileInfo) sameDrive {
	var s sameDrive
	s.dev, s.haveDev = devOfFn(info)
	if info.IsDir() {
		s.mnt, s.haveMnt = mountIDFn(root)
	}
	return s
}

// elsewhere reports whether the entry at p, described by fi, is on another
// drive or mount than the root. Only folders are asked for their mount ID:
// only a folder can hold another drive's contents.
func (s sameDrive) elsewhere(p string, fi fs.FileInfo) bool {
	if s.haveDev {
		if dev, ok := devOfFn(fi); ok && dev != s.dev {
			return true
		}
	}
	if s.haveMnt && classify(fi.Mode()) == kindDir {
		if m, ok := mountIDFn(p); ok && m != s.mnt {
			return true
		}
	}
	return false
}
