//go:build !windows

package fsutil

import "os"

// sameVolume compares the device numbers of a (not followed) and b.
func sameVolume(a, b string) (bool, error) {
	ai, err := os.Lstat(a)
	if err != nil {
		return false, err
	}
	bi, err := os.Stat(b)
	if err != nil {
		return false, err
	}
	da, ok := deviceOf(ai)
	if !ok {
		return false, errNoVolume(a)
	}
	db, ok := deviceOf(bi)
	if !ok {
		return false, errNoVolume(b)
	}
	return da == db, nil
}
