//go:build windows

package fsutil

import (
	"io/fs"
	"syscall"
)

type fileID struct{}

// On Windows, hard links are rare in user folders; every file is counted.
func idOf(fs.FileInfo) (fileID, bool) { return fileID{}, false }

func deviceOf(fs.FileInfo) (uint64, bool) { return 0, false }

// allocated: Windows does not report cluster use without opening each
// file, so the file length is used, except for folders and for cloud files
// whose data is not on this computer (see windowsLocalBytes). The
// attributes come with the folder listing, so this costs nothing extra.
func allocated(info fs.FileInfo) int64 {
	if info.IsDir() {
		return 0
	}
	if d, ok := info.Sys().(*syscall.Win32FileAttributeData); ok {
		return windowsLocalBytes(d.FileAttributes, info.Size())
	}
	return info.Size()
}
