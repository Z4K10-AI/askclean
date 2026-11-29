//go:build windows

package protect

import (
	"errors"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// mountTable lists the folders where volumes are mounted: drive letters
// and volumes mounted on NTFS folders.
var mountTable = func() ([]string, error) {
	name := make([]uint16, windows.MAX_PATH+1)
	h, err := windows.FindFirstVolume(&name[0], uint32(len(name)))
	if err != nil {
		return nil, err
	}
	defer windows.FindVolumeClose(h)
	var out []string
	for {
		paths, err := volumePaths(&name[0])
		if err != nil {
			return out, err
		}
		out = append(out, paths...)
		if err := windows.FindNextVolume(h, &name[0], uint32(len(name))); err != nil {
			if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
				return out, nil
			}
			return out, err
		}
	}
}

// volumePaths returns the folders a volume is mounted on.
func volumePaths(volume *uint16) ([]string, error) {
	buf := make([]uint16, 512)
	for {
		var need uint32
		err := windows.GetVolumePathNamesForVolumeName(volume, &buf[0], uint32(len(buf)), &need)
		if errors.Is(err, windows.ERROR_MORE_DATA) && need > uint32(len(buf)) {
			buf = make([]uint16, need)
			continue
		}
		if err != nil {
			return nil, err
		}
		var out []string
		for start := 0; start < len(buf) && buf[start] != 0; {
			end := start
			for end < len(buf) && buf[end] != 0 {
				end++
			}
			out = append(out, filepath.Clean(windows.UTF16ToString(buf[start:end])))
			start = end + 1
		}
		return out, nil
	}
}
