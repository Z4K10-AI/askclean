//go:build linux || freebsd

package move

// xdgAttrClass treats the freedesktop.org download attributes (which web
// browsers set to say where a file came from) as markers, and everything
// else as data.
func xdgAttrClass(name string) attrClass {
	switch name {
	case "user.xdg.origin.url", "user.xdg.referrer.url", "user.xdg.origin.email":
		return attrMarker
	}
	return attrData
}
