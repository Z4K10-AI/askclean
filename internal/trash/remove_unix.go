//go:build linux || darwin || freebsd

package trash

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// otherFilesystem reports whether a folder whose device is dev is on a
// different filesystem from the item being removed (rootDev). It is a
// variable so tests can make a plain folder look like a mounted drive.
var otherFilesystem = func(path string, dev, rootDev uint64) bool { return dev != rootDev }

// removeAll permanently deletes the folder t.path with everything inside it,
// staying on the filesystem t.path is on.
//
// os.RemoveAll is not used: on Linux and FreeBSD it goes into any drive,
// disk image or network share mounted inside the folder and deletes what is
// on it. Here every folder is opened relative to its already-open parent
// (O_NOFOLLOW, so a folder swapped for a link is never followed) and checked
// with fstat before anything in it is touched; a folder on another device is
// left completely alone and reported. checkMounts has normally refused such
// a folder before anything was deleted; this is the second line.
func removeAll(t target) error {
	st, ok := t.info.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("cannot tell which drive %s is on, so it was not deleted", t.path)
	}
	parentPath := filepath.Dir(t.path)
	pfd, err := openDir(unix.AT_FDCWD, parentPath)
	if err != nil {
		return &fs.PathError{Op: "open", Path: parentPath, Err: err}
	}
	defer unix.Close(pfd)
	r := &fsRemover{rootDev: uint64(st.Dev)}
	r.removeDir(pfd, filepath.Base(t.path), t.path, uint64(st.Dev), uint64(st.Ino))
	return r.result(t.path)
}

// fsRemover holds the state of one removeAll.
type fsRemover struct {
	rootDev uint64
	first   error    // the first error met
	skipped []string // folders left alone because they are on another filesystem
}

func (r *fsRemover) fail(err error) {
	if r.first == nil {
		r.first = err
	}
}

// removeDir empties and removes the folder name inside the open folder
// parentFd. path is its full path (for messages); wantDev and wantIno are
// what Lstat/fstatat said it was, so a folder swapped meanwhile is noticed.
func (r *fsRemover) removeDir(parentFd int, name, path string, wantDev, wantIno uint64) {
	if otherFilesystem(path, wantDev, r.rootDev) {
		r.skipped = append(r.skipped, path)
		return
	}
	fd, err := openDir(parentFd, name)
	if err != nil {
		r.fail(&fs.PathError{Op: "open", Path: path, Err: err})
		return
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		unix.Close(fd)
		r.fail(&fs.PathError{Op: "fstat", Path: path, Err: err})
		return
	}
	if otherFilesystem(path, uint64(st.Dev), r.rootDev) {
		// Opening crossed into another filesystem (something was mounted
		// here): do not touch it.
		unix.Close(fd)
		r.skipped = append(r.skipped, path)
		return
	}
	if uint64(st.Dev) != wantDev || uint64(st.Ino) != wantIno {
		unix.Close(fd)
		r.fail(fmt.Errorf("%s changed while it was being deleted, so it was left alone", path))
		return
	}

	// The *os.File owns fd from here on and closes it.
	dir := os.NewFile(uintptr(fd), path)
	names, err := dir.Readdirnames(-1)
	if err != nil {
		r.fail(&fs.PathError{Op: "readdir", Path: path, Err: err})
	}
	for _, n := range names {
		child := filepath.Join(path, n)
		var cst unix.Stat_t
		if err := retryEINTR(func() error { return unix.Fstatat(fd, n, &cst, unix.AT_SYMLINK_NOFOLLOW) }); err != nil {
			if !errors.Is(err, unix.ENOENT) {
				r.fail(&fs.PathError{Op: "lstat", Path: child, Err: err})
			}
			continue
		}
		if uint32(cst.Mode)&unix.S_IFMT == unix.S_IFDIR {
			r.removeDir(fd, n, child, uint64(cst.Dev), uint64(cst.Ino))
			continue
		}
		// A file, a symbolic link (only the link goes) or another entry.
		if err := retryEINTR(func() error { return unix.Unlinkat(fd, n, 0) }); err != nil && !errors.Is(err, unix.ENOENT) {
			r.fail(&fs.PathError{Op: "remove", Path: child, Err: err})
		}
	}
	dir.Close()

	if err := retryEINTR(func() error { return unix.Unlinkat(parentFd, name, unix.AT_REMOVEDIR) }); err != nil && !errors.Is(err, unix.ENOENT) {
		// A folder that still holds something it could not delete (an error
		// above, or another filesystem) cannot be removed: report the cause,
		// not "folder not empty".
		if r.first == nil && len(r.skipped) == 0 {
			r.fail(&fs.PathError{Op: "remove", Path: path, Err: err})
		}
	}
}

// result is the error removeAll returns.
func (r *fsRemover) result(top string) error {
	if len(r.skipped) == 0 {
		return r.first
	}
	shown := r.skipped
	more := ""
	if len(shown) > 3 {
		more = fmt.Sprintf(" and %d more", len(shown)-3)
		shown = shown[:3]
	}
	err := fmt.Errorf("%s was not deleted completely: %s%s is another drive, disk image, network folder or separate filesystem, so askclean did not go into it (nothing on it was touched)",
		top, strings.Join(shown, ", "), more)
	if r.first != nil {
		return errors.Join(err, r.first)
	}
	return err
}

// openDir opens the folder name inside dirFd without following a symbolic
// link at name.
func openDir(dirFd int, name string) (int, error) {
	var fd int
	err := retryEINTR(func() error {
		var err error
		fd, err = unix.Openat(dirFd, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		return err
	})
	return fd, err
}

func retryEINTR(f func() error) error {
	for {
		err := f()
		if !errors.Is(err, unix.EINTR) {
			return err
		}
	}
}
