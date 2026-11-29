//go:build darwin

package ui

import (
	"encoding/binary"
	"unsafe"

	"golang.org/x/sys/unix"
)

// attrList is struct attrlist from <sys/attr.h>.
type attrList struct {
	bitmapCount uint16
	_           uint16
	common      uint32
	vol         uint32
	dir         uint32
	file        uint32
	fork        uint32 // with FSOPT_ATTR_CMN_EXTENDED: the ATTR_CMNEXT_* bits
}

// attrCmnExtPrivateSize is ATTR_CMNEXT_PRIVATESIZE: the bytes of a file
// that no other file shares (APFS, macOS 10.15 and later).
const attrCmnExtPrivateSize = 0x00000008

// privateSizeOf returns the space on the disk that only the file at p uses,
// so that deleting it gives back that much. On APFS a copy made with
// Finder's Duplicate command or `cp -c` is a clone that shares its blocks
// with the original until one of them is changed; its private size is then
// close to 0 although its allocated size (st_blocks) is its full length.
// ok is false when the system does not say (another filesystem, an older
// macOS).
func privateSizeOf(p string) (int64, bool) {
	path, err := unix.BytePtrFromString(p)
	if err != nil {
		return 0, false
	}
	al := attrList{bitmapCount: 5, common: unix.ATTR_CMN_RETURNED_ATTRS, fork: attrCmnExtPrivateSize}
	// u_int32_t length, attribute_set_t returned (5 × u_int32_t), off_t.
	var buf [64]byte
	_, _, e := unix.Syscall6(unix.SYS_GETATTRLIST,
		uintptr(unsafe.Pointer(path)), uintptr(unsafe.Pointer(&al)),
		uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)),
		uintptr(unix.FSOPT_NOFOLLOW|unix.FSOPT_ATTR_CMN_EXTENDED), 0)
	if e != 0 {
		return 0, false
	}
	if n := binary.LittleEndian.Uint32(buf[0:4]); n < 32 {
		return 0, false
	}
	if returned := binary.LittleEndian.Uint32(buf[20:24]); returned&attrCmnExtPrivateSize == 0 {
		return 0, false
	}
	v := int64(binary.LittleEndian.Uint64(buf[24:32]))
	if v < 0 {
		return 0, false
	}
	return v, true
}
