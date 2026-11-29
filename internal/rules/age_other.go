//go:build !windows

package rules

import (
	"io/fs"
	"time"
)

// entryTime is when an entry was last changed.
func entryTime(info fs.FileInfo) time.Time { return info.ModTime() }
