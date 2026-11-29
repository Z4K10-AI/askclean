//go:build !(darwin || linux || freebsd || dragonfly || windows)

package fsutil

import "errors"

func freeSpace(string) (DiskSpace, error) {
	return DiskSpace{}, errors.New("free space is not supported on this system")
}
