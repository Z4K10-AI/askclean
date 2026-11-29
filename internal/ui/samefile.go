package ui

import (
	"io/fs"
	"os"
	"path/filepath"
)

// osStat is what the operating system says about a file beyond
// os.FileInfo (see statOf). ok is false where it is not known (Windows).
type osStat struct {
	dev, ino uint64
	nlink    uint64
	alloc    int64 // bytes it takes on its drive; -1 = not known
	ok       bool
}

// These are variables so tests can pretend that files sit on different
// drives, on a network drive, have several names or share their space.
var (
	fileStat = statOf        // see statOf
	driveID  = driveIDOf     // which filesystem holds a file ("" = not known)
	remoteFS = sysRemoteFS   // the kind of network or virtual filesystem, or ""
	ownSpace = privateSizeOf // the space only this file uses (APFS clones)
)

// maybeOneFile reports whether a and b, two names that the system says are
// different files, might still be one and the same file seen twice, so that
// deleting one deletes the other too.
//
// That happens when the same files are reachable through two mounts: a
// network share mounted twice (macOS /Volumes/share and /Volumes/share-1),
// a FUSE view such as mergerfs or Unraid's /mnt/user next to the disks it
// shows (/mnt/disk1), bindfs, sshfs to this computer, or a snapshot of the
// same folder. Each mount has its own device number, so os.SameFile cannot
// tell, and the content is identical because it is the same data.
//
// So two files on different filesystems are treated as possibly one file
// when either is on a network or virtual filesystem, or when both have the
// same file number, length and modification time (as a second view of the
// same files shows them). Two files on the same filesystem are told apart
// reliably by os.SameFile, which the caller checks first.
func maybeOneFile(a, b string, ai, bi fs.FileInfo) (bool, string) {
	if ai == nil || bi == nil {
		return true, "askclean could not read both copies"
	}
	da, db := driveID(a, ai), driveID(b, bi)
	if da != "" && da == db {
		return false, ""
	}
	for _, p := range []string{a, b} {
		if k := remoteFS(p); k != "" {
			return true, "the two copies are on different drives and one of them is a network or virtual drive (" + safeText(k) + "); the same file can show up through two such drives, and then deleting one copy deletes the other"
		}
	}
	sa, sb := fileStat(ai), fileStat(bi)
	if sa.ok && sb.ok && sa.ino == sb.ino && ai.Size() == bi.Size() && ai.ModTime().Equal(bi.ModTime()) {
		return true, "the two copies are on different drives but have the same file number and time, so they are probably one file seen through two drives (a second mount or a snapshot); deleting one copy could delete the other"
	}
	return false, ""
}

// freedBy estimates the space deleting the file at p gives back: the space
// only it takes on its drive, or nothing when it has other names (hard
// links) that keep its content. why explains a difference from its length
// ("" if there is none worth mentioning). length is used when p cannot be
// read or the system does not say.
func freedBy(p string, length int64) (n int64, why string) {
	fi, err := os.Lstat(p)
	if err != nil || !fi.Mode().IsRegular() {
		return length, ""
	}
	s := fileStat(fi)
	if !s.ok || s.alloc < 0 {
		return fi.Size(), ""
	}
	if s.nlink > 1 {
		return 0, "it has other names (hard links) somewhere else, so its space is freed only when every name is deleted"
	}
	// Allocated size is rounded up to whole blocks, so it is often a little
	// more than the length; clearly less means it shares its space or is
	// sparse or compressed.
	little := func(v, of int64) bool { return v < of-of/10 }
	if own, ok := ownSpace(p); ok && little(own, s.alloc) {
		return own, "it shares its space on the disk with another file (it is a clone, as Finder's Duplicate command or cp -c makes)"
	}
	if little(s.alloc, fi.Size()) {
		return s.alloc, "it takes less space on the disk than its length (it is a sparse or compressed file)"
	}
	return s.alloc, ""
}

// spaceDir is the folder whose drive's free space is measured for p: p
// itself if it is a folder, else the folder holding it (Windows measures
// folders only).
func spaceDir(p string) string {
	if fi, err := os.Stat(p); err == nil && fi.IsDir() {
		return p
	}
	return filepath.Dir(p)
}

// existingFolder returns p if it still exists, else its nearest folder
// that does (for measuring the free space of the drive p was on after p
// was deleted).
func existingFolder(p string) string {
	for q := filepath.Clean(p); ; q = filepath.Dir(q) {
		if _, err := os.Lstat(q); err == nil || filepath.Dir(q) == q {
			return q
		}
	}
}
