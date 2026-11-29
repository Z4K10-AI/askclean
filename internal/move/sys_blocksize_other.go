//go:build !darwin && !linux && !freebsd && !windows

package move

// blockSize is unknown on this system.
func blockSize(string) int64 { return 0 }
