//go:build windows

package fsutil

import "golang.org/x/sys/windows"

func freeSpace(path string) (DiskSpace, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return DiskSpace{}, err
	}
	var avail, total, totalFree uint64
	if err := windows.GetDiskFreeSpaceEx(p, &avail, &total, &totalFree); err != nil {
		return DiskSpace{}, err
	}
	return DiskSpace{Total: int64(total), Free: int64(avail)}, nil
}
