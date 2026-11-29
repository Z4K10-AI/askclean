//go:build !linux && !android && !darwin && !freebsd && !windows

package protect

// mountTable is not read on this system; Check then notices other drives
// by their device numbers while looking inside a folder.
var mountTable func() ([]string, error)
