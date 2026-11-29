//go:build !darwin

package move

import "os"

// syncFile pushes f's data to the drive.
func syncFile(f *os.File) error { return f.Sync() }

// syncVolume does nothing here: syncFile already asks the drive to store
// each file permanently.
func syncVolume(string) {}
