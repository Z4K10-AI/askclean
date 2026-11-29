//go:build windows

package ui

import (
	"io/fs"
	"strings"

	"golang.org/x/sys/windows"
)

// statOf: os.FileInfo on Windows carries no file number or link count.
func statOf(fs.FileInfo) osStat { return osStat{alloc: -1} }

// volumeOf returns the root of the volume that holds path (`C:\`,
// `\\server\share\`, or a folder another volume is mounted on), or "".
func volumeOf(path string) string {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return ""
	}
	buf := make([]uint16, 1024)
	if err := windows.GetVolumePathName(p, &buf[0], uint32(len(buf))); err != nil {
		return ""
	}
	return windows.UTF16ToString(buf)
}

// driveIDOf identifies the volume that holds a file.
func driveIDOf(path string, _ fs.FileInfo) string { return strings.ToLower(volumeOf(path)) }

// sysRemoteFS names the kind of drive path is on when it is a network
// drive, or returns "".
func sysRemoteFS(path string) string {
	v := volumeOf(path)
	if v == "" {
		return ""
	}
	p, err := windows.UTF16PtrFromString(v)
	if err != nil {
		return ""
	}
	if windows.GetDriveType(p) == windows.DRIVE_REMOTE {
		return "network drive"
	}
	return ""
}
