//go:build windows

package move

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// openNoFollow opens path for reading without following a link. Windows
// follows links when opening, so the name is looked at first (a link or
// other reparse point is refused) and the opened file must be that same
// file, which catches a link swapped in between.
func openNoFollow(path string) (*os.File, error) {
	li, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if li.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
		return nil, fmt.Errorf("%s is a link; askclean does not follow links", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	if fi, err := f.Stat(); err != nil || !os.SameFile(li, fi) {
		f.Close()
		return nil, fmt.Errorf("%s changed while askclean was opening it", path)
	}
	return f, nil
}

// isNoSpace reports whether err means the drive is full.
func isNoSpace(err error) bool {
	return errors.Is(err, windows.ERROR_DISK_FULL) || errors.Is(err, windows.ERROR_HANDLE_DISK_FULL)
}

// isTooLarge reports whether err means one file is bigger than the drive's
// format allows (FAT32 stops at 4 GB).
func isTooLarge(err error) bool { return errors.Is(err, windows.ERROR_FILE_TOO_LARGE) }

// renameNoReplace renames from to to, failing if to already exists
// (MoveFileEx without MOVEFILE_REPLACE_EXISTING never replaces).
func renameNoReplace(from, to string) error {
	f, err := windows.UTF16PtrFromString(longPath(from))
	if err != nil {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
	}
	t, err := windows.UTF16PtrFromString(longPath(to))
	if err != nil {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
	}
	if err := windows.MoveFileEx(f, t, 0); err != nil {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
	}
	return nil
}

// longPath adds the \\?\ prefix to long absolute paths so Windows accepts
// paths over 260 characters.
func longPath(p string) string {
	if len(p) < 248 || !filepath.IsAbs(p) || strings.HasPrefix(p, `\\?\`) {
		return p
	}
	p = filepath.Clean(p)
	if strings.HasPrefix(p, `\\`) {
		return `\\?\UNC\` + p[2:]
	}
	return `\\?\` + p
}

// noCache does nothing on Windows: openUncached bypasses the cache when
// reading instead, and syncFile flushes what was written.
func noCache(*os.File) {}

// alignedReads says reads of a file opened by openUncached must use aligned
// buffers and whole sectors (newAlignedReader).
const alignedReads = true

// openUncached opens a file of the copy for verification with
// FILE_FLAG_NO_BUFFERING, so every read comes from the drive and not from
// the Windows file cache, where the data just written may still be. If the
// drive refuses that, it opens the file normally and direct is false.
func openUncached(path string) (f *os.File, direct bool, err error) {
	p, err := windows.UTF16PtrFromString(longPath(path))
	if err != nil {
		return nil, false, err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_NO_BUFFERING|windows.FILE_FLAG_SEQUENTIAL_SCAN, 0)
	if err == nil {
		return os.NewFile(uintptr(h), path), true, nil
	}
	f, err = os.Open(path)
	if err != nil {
		return nil, false, err
	}
	return f, false, nil
}

// devOf is not used on Windows: drives mounted inside a folder are reparse
// points, which askclean never enters (classify).
func devOf(fs.FileInfo) (uint64, bool) { return 0, false }

// procGetDiskFreeSpaceW reports a drive's cluster size.
var procGetDiskFreeSpaceW = modkernel32.NewProc("GetDiskFreeSpaceW")

// blockSize returns the allocation unit (cluster size) of the drive holding
// dir, or 0 when it is unknown or the drive is a network share.
func blockSize(dir string) int64 {
	p, err := windows.UTF16PtrFromString(longPath(dir))
	if err != nil {
		return 0
	}
	var root [windows.MAX_PATH + 1]uint16
	if windows.GetVolumePathName(p, &root[0], uint32(len(root))) != nil {
		return 0
	}
	if windows.GetDriveType(&root[0]) == windows.DRIVE_REMOTE {
		return 0
	}
	if procGetDiskFreeSpaceW.Find() != nil {
		return 0
	}
	var spc, bps, free, total uint32
	r, _, _ := procGetDiskFreeSpaceW.Call(uintptr(unsafe.Pointer(&root[0])),
		uintptr(unsafe.Pointer(&spc)), uintptr(unsafe.Pointer(&bps)),
		uintptr(unsafe.Pointer(&free)), uintptr(unsafe.Pointer(&total)))
	if r == 0 {
		return 0
	}
	return int64(spc) * int64(bps)
}
