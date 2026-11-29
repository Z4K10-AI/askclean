//go:build darwin || linux || freebsd

package move

import "os"

// alignedReads says reads of a file opened by openUncached need aligned
// buffers. Not here.
const alignedReads = false

// openUncached opens a file of the copy for verification, without
// following a link, and asks the system to read it from the drive rather
// than from memory (noCache). direct is true: the request is best effort,
// but the data was flushed and dropped from memory right after writing.
func openUncached(path string) (f *os.File, direct bool, err error) {
	f, err = openNoFollow(path)
	if err != nil {
		return nil, false, err
	}
	noCache(f)
	return f, true, nil
}
