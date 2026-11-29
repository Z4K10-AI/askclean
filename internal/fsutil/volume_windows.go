//go:build windows

package fsutil

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// sameVolume compares the volume mount points ("C:\", or a folder a volume
// is mounted on) that hold a and b.
func sameVolume(a, b string) (bool, error) {
	if _, err := os.Lstat(a); err != nil {
		return false, err
	}
	if _, err := os.Stat(b); err != nil {
		return false, err
	}
	va, err := volumePath(a)
	if err != nil {
		return false, err
	}
	vb, err := volumePath(b)
	if err != nil {
		return false, err
	}
	return strings.EqualFold(filepath.Clean(va), filepath.Clean(vb)), nil
}

func volumePath(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	in, err := windows.UTF16PtrFromString(abs)
	if err != nil {
		return "", err
	}
	buf := make([]uint16, windows.MAX_LONG_PATH)
	if err := windows.GetVolumePathName(in, &buf[0], uint32(len(buf))); err != nil {
		return "", errNoVolume(p)
	}
	return windows.UTF16ToString(buf), nil
}
