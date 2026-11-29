//go:build !darwin

package dupes

import "io/fs"

// cloudOnly: on Windows, cloud placeholders (OneDrive "online-only" files)
// are reparse points that Go reports as irregular files, so the walk already
// skips them. Other systems have no such files.
func cloudOnly(fs.FileInfo) bool { return false }
