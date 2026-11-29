//go:build darwin || linux

package move

import (
	"bytes"
	"errors"

	"golang.org/x/sys/unix"
)

// listAttrNames returns the names of path's extended attributes that
// askclean copies (attrListed), without following a link.
func listAttrNames(path string, _ kind) ([]string, error) {
	buf, err := xattrBuf(func(b []byte) (int, error) { return unix.Llistxattr(path, b) })
	if err != nil {
		return nil, err
	}
	var names []string
	for n := range bytes.SplitSeq(buf, []byte{0}) {
		if len(n) > 0 && attrListed(string(n)) {
			names = append(names, string(n))
		}
	}
	return names, nil
}

// getAttr reads one extended attribute of path, without following a link.
func getAttr(path, name string) ([]byte, error) {
	return xattrBuf(func(b []byte) (int, error) { return unix.Lgetxattr(path, name, b) })
}

// setAttr sets one extended attribute of path, without following a link.
func setAttr(path, name string, value []byte) error {
	return unix.Lsetxattr(path, name, value, 0)
}

// attrUnsupported reports whether err means the drive stores no extended
// attributes.
func attrUnsupported(err error) bool {
	return errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.EOPNOTSUPP)
}
