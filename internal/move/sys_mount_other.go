//go:build !linux

package move

// mountID is not needed here: every mount inside a folder has its own
// device number (devOf), and on Windows mount points are reparse points,
// which askclean never enters.
func mountID(string) (uint64, bool) { return 0, false }
