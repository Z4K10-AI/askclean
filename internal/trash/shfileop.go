package trash

// Memory layouts of the Windows SHFILEOPSTRUCTW structure. They live in a
// file without a build tag so the layout is unit-tested on every OS; only
// trash_windows.go passes them to Windows.
//
// The C declaration (shellapi.h):
//
//	typedef struct _SHFILEOPSTRUCTW {
//	    HWND         hwnd;
//	    UINT         wFunc;
//	    PCZZWSTR     pFrom;
//	    PCZZWSTR     pTo;
//	    FILEOP_FLAGS fFlags;                 // WORD
//	    BOOL         fAnyOperationsAborted;
//	    LPVOID       hNameMappings;
//	    PCWSTR       lpszProgressTitle;
//	} SHFILEOPSTRUCTW;
//
// shellapi.h wraps its structures in pshpack1.h on 32-bit Windows (not on
// 64-bit), so the layout differs:
//
//   - 64-bit (amd64, arm64): natural alignment, 56 bytes. hwnd@0, wFunc@8,
//     pFrom@16, pTo@24, fFlags@32, fAnyOperationsAborted@36,
//     hNameMappings@40, lpszProgressTitle@48. A plain Go struct has exactly
//     this layout, so shFileOpStruct64 is used directly.
//   - 32-bit (386, arm): byte-packed, 30 bytes. hwnd@0, wFunc@4, pFrom@8,
//     pTo@12, fFlags@16, fAnyOperationsAborted@18, hNameMappings@22,
//     lpszProgressTitle@26. Go would insert padding after fFlags, so the
//     structure is written byte by byte into shFileOpPacked32 instead.

import (
	"encoding/binary"
	"fmt"
)

const (
	foDelete = 0x0003 // FO_DELETE

	fofSilent         = 0x0004 // FOF_SILENT: no progress dialog
	fofNoConfirmation = 0x0010 // FOF_NOCONFIRMATION: answer "yes" to "move to Recycle Bin?"
	fofAllowUndo      = 0x0040 // FOF_ALLOWUNDO: recycle instead of deleting
	fofNoErrorUI      = 0x0400 // FOF_NOERRORUI: no error dialogs
	// FOF_WANTNUKEWARNING: if an item cannot be recycled (too big for the
	// Recycle Bin, or the drive is set not to use it), Windows would
	// otherwise delete it permanently without asking, because
	// FOF_NOCONFIRMATION answers "yes" for us. This flag makes Windows ask
	// the person instead. moveToTrash checks the Recycle Bin's settings
	// first so this question should not come up, and if it does and the
	// answer is yes (the call still reports success), it checks the
	// Recycle Bin itself and never reports such an item as recycled.
	fofWantNukeWarning = 0x4000
	// FOF_NO_CONNECTED_ELEMENTS: Windows "connects" a saved web page
	// (Page.html) with its folder (Page_files) and would otherwise move both
	// when either one is deleted. Only the approved item may go.
	fofNoConnectedElements = 0x2000

	recycleFlags = fofAllowUndo | fofNoConfirmation | fofNoErrorUI | fofSilent |
		fofWantNukeWarning | fofNoConnectedElements
)

// shFileOpStruct64 is SHFILEOPSTRUCTW for 64-bit Windows.
type shFileOpStruct64 struct {
	hwnd                  uintptr
	wFunc                 uint32
	pFrom                 *uint16
	pTo                   *uint16
	fFlags                uint16
	fAnyOperationsAborted int32
	hNameMappings         uintptr
	lpszProgressTitle     *uint16
}

// Byte offsets of the packed 32-bit layout.
const (
	packed32Size    = 30
	off32Func       = 4
	off32From       = 8
	off32To         = 12
	off32Flags      = 16
	off32Aborted    = 18
	off32Mappings   = 22
	off32ProgressTx = 26
)

// shFileOpPacked32 is SHFILEOPSTRUCTW for 32-bit Windows (byte-packed).
type shFileOpPacked32 [packed32Size]byte

// newPacked32 builds the 32-bit structure. from is the address of the
// double-NUL-terminated UTF-16 source list; the caller must keep that
// buffer alive until the call returns. hwnd, pTo, hNameMappings and
// lpszProgressTitle stay zero.
func newPacked32(wFunc uint32, from uint32, flags uint16) shFileOpPacked32 {
	var b shFileOpPacked32
	binary.LittleEndian.PutUint32(b[off32Func:], wFunc)
	binary.LittleEndian.PutUint32(b[off32From:], from)
	binary.LittleEndian.PutUint16(b[off32Flags:], flags)
	return b
}

// setHwnd sets the window that owns any dialog Windows shows.
func (b *shFileOpPacked32) setHwnd(hwnd uint32) {
	binary.LittleEndian.PutUint32(b[0:], hwnd)
}

// aborted reads fAnyOperationsAborted after the call.
func (b *shFileOpPacked32) aborted() bool {
	return binary.LittleEndian.Uint32(b[off32Aborted:]) != 0
}

// doubleNULTerminated turns a UTF-16 string that already ends in one NUL
// (as returned by windows.UTF16FromString) into the double-NUL-terminated
// list SHFileOperationW expects.
func doubleNULTerminated(s []uint16) []uint16 {
	if len(s) == 0 || s[len(s)-1] != 0 {
		s = append(s, 0)
	}
	return append(s, 0)
}

// shErrorText explains the codes SHFileOperationW returns. They are a mix of
// Win32 error codes and the shell's own legacy DE_* codes.
func shErrorText(code uintptr) string {
	switch code {
	case 0x2, 0x3:
		return "the item was not found"
	case 0x5, 0x78: // ERROR_ACCESS_DENIED, DE_ACCESSDENIEDSRC
		return "access was denied"
	case 0x20: // ERROR_SHARING_VIOLATION
		return "the item is open in another program"
	case 0x71: // DE_SAMEFILE
		return "the source and destination are the same"
	case 0x75, 0x4C7: // DE_OPCANCELLED, ERROR_CANCELLED
		return "the operation was cancelled"
	case 0x79, 0x81, 0xB7, 0xCE, 0x6F: // DE_PATHTOODEEP, DE_FILENAMETOOLONG, DE_ERROR_MAX, ERROR_FILENAME_EXCED_RANGE, ERROR_BUFFER_OVERFLOW
		return "the path is too long for the Recycle Bin"
	case 0x74: // DE_ROOTDIR
		return "it is the top folder of a drive"
	case 0x7C: // DE_INVALIDFILES
		return "the path is not valid"
	case 0x85: // DE_FILE_TOO_LARGE
		return "the item is too large for the Recycle Bin's drive"
	case 0x86, 0x87, 0x88: // DE_SRC_IS_CDROM, DE_SRC_IS_DVD, DE_SRC_IS_CDRECORD
		return "the item is on a CD or DVD"
	case 0x402:
		return "an unknown error occurred (the path may not exist)"
	}
	return fmt.Sprintf("Windows error code 0x%X", uint64(code))
}
