//go:build windows

package trash

import (
	"errors"

	"golang.org/x/sys/windows"
)

// systemMountPoints lists every drive letter and folder a local volume is
// mounted on (FindFirstVolume, GetVolumePathNamesForVolumeName; neither
// needs administrator rights). A volume can be mounted on an empty NTFS
// folder; a folder holding such a mount would otherwise go to the Recycle
// Bin with the other volume attached inside it.
func systemMountPoints() ([]string, error) {
	var name [windows.MAX_PATH + 1]uint16
	h, err := windows.FindFirstVolume(&name[0], uint32(len(name)))
	if err != nil {
		return nil, errNoMountTable
	}
	defer windows.FindVolumeClose(h)
	var out []string
	for {
		out = append(out, volumeMountPaths(&name[0])...)
		if err := windows.FindNextVolume(h, &name[0], uint32(len(name))); err != nil {
			if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
				break
			}
			return nil, errNoMountTable
		}
	}
	if len(out) == 0 {
		return nil, errNoMountTable
	}
	return out, nil
}

// volumeMountPaths returns the drive letters and folders the volume named
// vol (\\?\Volume{...}\) is mounted on. A volume it cannot ask about is
// left out.
func volumeMountPaths(vol *uint16) []string {
	buf := make([]uint16, 512)
	for try := 0; try < 4; try++ {
		var n uint32
		err := windows.GetVolumePathNamesForVolumeName(vol, &buf[0], uint32(len(buf)), &n)
		if err == nil {
			return splitMultiSZ(buf)
		}
		if !errors.Is(err, windows.ERROR_MORE_DATA) || int(n) <= len(buf) {
			return nil
		}
		buf = make([]uint16, n)
	}
	return nil
}
