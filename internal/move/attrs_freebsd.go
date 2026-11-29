//go:build freebsd

package move

import (
	"errors"

	"golang.org/x/sys/unix"
)

const (
	// attrsWord and attrWord name attributes in messages.
	attrsWord = "extended attributes"
	attrWord  = "extended attribute"
	// attrsNeedWord names them where NeedsArchive explains itself.
	attrsNeedWord = "extended attributes (extra information some apps attach to files)"
	// attrProbeName is the attribute NeedsArchive's probe writes.
	attrProbeName = "user.askclean.probe"
)

// listAttrNames returns the names of path's attributes in the user
// namespace ("user.<name>"), without following a link. The system
// namespace belongs to the system and to the drive the file is on.
func listAttrNames(path string, _ kind) ([]string, error) {
	buf, err := xattrBuf(func(b []byte) (int, error) {
		return unix.LlistxattrNS(path, unix.EXTATTR_NAMESPACE_USER, b)
	})
	if err != nil {
		return nil, err
	}
	// Each name is one length byte followed by that many bytes.
	var names []string
	for i := 0; i < len(buf); {
		n := int(buf[i])
		i++
		if n == 0 || i+n > len(buf) {
			break
		}
		names = append(names, "user."+string(buf[i:i+n]))
		i += n
	}
	return names, nil
}

// getAttr reads one attribute of path, without following a link.
func getAttr(path, name string) ([]byte, error) {
	return xattrBuf(func(b []byte) (int, error) { return unix.Lgetxattr(path, name, b) })
}

// setAttr sets one attribute of path, without following a link.
func setAttr(path, name string, value []byte) error {
	return unix.Lsetxattr(path, name, value, 0)
}

// attrListed reports whether askclean copies the attribute called name
// (listAttrNames already lists only the user namespace).
func attrListed(string) bool { return true }

// attrClassOf sorts an attribute into data or marker.
func attrClassOf(name string) attrClass { return xdgAttrClass(name) }

// attrUnsupported reports whether err means the drive stores no extended
// attributes.
func attrUnsupported(err error) bool {
	return errors.Is(err, unix.EOPNOTSUPP) || errors.Is(err, unix.ENOTSUP)
}

// attrMissing reports whether err means the attribute does not exist.
func attrMissing(err error) bool { return errors.Is(err, unix.ENOATTR) }
