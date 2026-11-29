//go:build windows

package protect

import (
	"strings"

	"golang.org/x/sys/windows"
)

// longPathName expands Windows short (8.3) names such as DOCUME~1 in p, so
// that C:\Users\ana\DOCUME~1 is checked as C:\Users\ana\Documents. Links are
// not followed. When p does not exist, or has no short names, p is returned.
var longPathName = func(p string) string {
	if !strings.Contains(p, "~") {
		return p // every short name has a ~
	}
	p16, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return p
	}
	buf := make([]uint16, windows.MAX_PATH)
	for {
		n, err := windows.GetLongPathName(p16, &buf[0], uint32(len(buf)))
		if err != nil || n == 0 {
			return p
		}
		if n < uint32(len(buf)) {
			return windows.UTF16ToString(buf[:n])
		}
		buf = make([]uint16, n)
	}
}
