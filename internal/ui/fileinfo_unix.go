//go:build darwin || linux || freebsd || netbsd || openbsd || dragonfly

package ui

import (
	"io/fs"
	"strconv"
	"syscall"
)

// statOf reads what the operating system says about a file beyond
// os.FileInfo: its drive and file number, how many names (hard links) it
// has, and the space it takes on the drive.
func statOf(fi fs.FileInfo) osStat {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return osStat{alloc: -1}
	}
	return osStat{
		dev:   uint64(st.Dev),
		ino:   uint64(st.Ino),
		nlink: uint64(st.Nlink),
		alloc: int64(st.Blocks) * 512,
		ok:    true,
	}
}

// driveIDOf identifies the filesystem that holds a file: its device number.
func driveIDOf(_ string, fi fs.FileInfo) string {
	s := statOf(fi)
	if !s.ok {
		return ""
	}
	return strconv.FormatUint(s.dev, 10)
}
