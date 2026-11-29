//go:build darwin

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
	attrsNeedWord = "extended attributes such as Finder tags, comments and resource forks"
	// attrProbeName is the attribute NeedsArchive's probe writes.
	attrProbeName = "org.askclean.probe"
)

// attrListed reports whether askclean copies the attribute called name.
// On macOS every attribute the system lists is copied, as Finder does.
func attrListed(string) bool { return true }

// attrClassOf sorts an attribute into data, marker or system.
func attrClassOf(name string) attrClass {
	switch {
	case name == "com.apple.quarantine":
		return attrMarker
	case name == "com.apple.provenance", name == "com.apple.macl", name == "com.apple.rootless",
		strings.HasPrefix(name, "com.apple.system."):
		return attrSystem
	}
	return attrData
}

// attrMissing reports whether err means the attribute does not exist.
func attrMissing(err error) bool { return errors.Is(err, unix.ENOATTR) }
