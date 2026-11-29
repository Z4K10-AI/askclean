//go:build !unix && !windows

package trash

import (
	"io/fs"
	"os"
)

func devOfInfo(fs.FileInfo) (uint64, bool)  { return 0, false }
func ownerOf(fs.FileInfo) (int, bool)       { return 0, false }
func isMountPoint(string, fs.FileInfo) bool { return false }
func removeAll(t target) error              { return os.RemoveAll(t.path) }

func checkPathName(string) error { return nil }
func checkLongName(string) error { return nil }
