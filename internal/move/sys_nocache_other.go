//go:build !darwin && !linux && !freebsd && !windows

package move

import "os"

// noCache does nothing here: there is no portable way to bypass the cache.
func noCache(*os.File) {}

// alignedReads says reads of a file opened by openUncached need aligned
// buffers. Not here.
const alignedReads = false

// openUncached opens a file of the copy for verification. This system
// offers no way to read past the memory cache, so direct is false and
// verification says so in a note.
func openUncached(path string) (f *os.File, direct bool, err error) {
	f, err = openNoFollow(path)
	return f, false, err
}
