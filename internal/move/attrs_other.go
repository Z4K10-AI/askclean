//go:build !darwin && !linux && !freebsd && !windows

package move

import "errors"

const (
	attrsWord     = "extended attributes"
	attrWord      = "extended attribute"
	attrsNeedWord = "extended attributes"
	attrProbeName = "user.askclean.probe"
)

// On this system askclean does not read or write extended attributes.

func listAttrNames(string, kind) ([]string, error) { return nil, nil }
func getAttr(string, string) ([]byte, error)       { return nil, errNoAttrs }
func setAttr(string, string, []byte) error         { return errNoAttrs }
func attrListed(string) bool                       { return false }
func attrClassOf(string) attrClass                 { return attrData }
func attrUnsupported(err error) bool               { return errors.Is(err, errNoAttrs) }
func attrMissing(error) bool                       { return false }
