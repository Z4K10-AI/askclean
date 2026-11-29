//go:build windows

package rules

import (
	"io/fs"
	"syscall"
	"time"
)

// entryTime is when an entry was last created or changed. On Windows a
// file unpacked from a zip keeps its old modification time, so the
// creation time counts too.
func entryTime(info fs.FileInfo) time.Time {
	t := info.ModTime()
	if d, ok := info.Sys().(*syscall.Win32FileAttributeData); ok {
		if c := time.Unix(0, d.CreationTime.Nanoseconds()); c.After(t) {
			t = c
		}
	}
	return t
}
