//go:build linux

package move

import (
	"errors"
	"strings"

	"golang.org/x/sys/unix"
)

const (
	// attrsWord and attrWord name attributes in messages.
	attrsWord = "extended attributes"
	attrWord  = "extended attribute"
	// attrsNeedWord names them where NeedsArchive explains itself.
	attrsNeedWord = "extended attributes (extra information some apps attach to files, such as tags)"
	// attrProbeName is the attribute NeedsArchive's probe writes.
	attrProbeName = "user.askclean.probe"
)

// attrListed reports whether askclean copies the attribute called name:
// only the "user." namespace. Security labels (SELinux), capabilities,
// access lists and trusted attributes belong to the system and to the
// drive the file is on; the copy gets the destination's own.
func attrListed(name string) bool { return strings.HasPrefix(name, "user.") }

// attrClassOf sorts an attribute into data or marker.
func attrClassOf(name string) attrClass { return xdgAttrClass(name) }

// attrMissing reports whether err means the attribute does not exist.
func attrMissing(err error) bool { return errors.Is(err, unix.ENODATA) }
