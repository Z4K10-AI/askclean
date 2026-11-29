// Package trash deletes files and folders so they can be put back: it moves
// them to the Trash on macOS, the Recycle Bin on Windows, and the
// freedesktop.org trash on Linux, FreeBSD and other Unix desktops. It also has
// Remove, the guarded permanent deletion askclean uses only with --permanent.
//
// Safety:
//   - Nothing here ever follows a symbolic link. Trashing or removing a link
//     handles the link itself; its target is never touched.
//   - Both MoveToTrash and Remove refuse an empty or relative path, the top
//     folder of a disk, drive or volume, a folder with another drive, disk
//     image or network share mounted somewhere inside it, and the home folder
//     (or any folder that contains it), also when it is reached under
//     another name (a link, a macOS firmlink, a Windows short 8.3 name).
//     Those refusals are *RefusedError values.
//   - MoveToTrash never falls back to permanent deletion. If the item cannot
//     be moved to the Trash it returns an error and leaves the item alone; the
//     caller decides what to do next. On Windows that includes an item the
//     Recycle Bin cannot take (too big for it, or the Recycle Bin is switched
//     off for the drive): Windows would delete it permanently, so it is not
//     handed to Windows at all.
//   - Remove never goes into another filesystem: a folder on a different
//     device inside the item is left untouched and reported.
package trash

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Z4K10-AI/askclean/internal/fsutil"
)

// ErrUnavailable is returned by MoveToTrash on systems where askclean has no
// Trash or Recycle Bin it knows how to use.
var ErrUnavailable = errors.New("there is no Trash or Recycle Bin askclean can use on this system")

// RefusedError means askclean will not touch the path at all, whatever the
// person approved: it is empty, relative, the top folder of a drive, has
// another drive mounted inside it, or is the home folder (or contains it).
type RefusedError struct {
	Path   string
	Reason string
}

func (e *RefusedError) Error() string {
	if e.Path == "" {
		return "askclean will not delete this: " + e.Reason
	}
	return fmt.Sprintf("askclean will not delete %s: %s", e.Path, e.Reason)
}

// These are variables so tests can point them at temporary folders and fake
// devices. Production code never changes them.
var (
	// homeDir returns the current user's home folder ("" if unknown).
	homeDir = fsutil.Home
	// isVolumeRoot reports whether path (described by info) is the top folder
	// of a mounted drive or volume.
	isVolumeRoot = isMountPoint
	// devOfPath returns the device (filesystem) that holds path, without
	// following a final symlink.
	devOfPath = func(path string) (uint64, error) {
		info, err := os.Lstat(path)
		if err != nil {
			return 0, err
		}
		dev, ok := devOfInfo(info)
		if !ok {
			return 0, fmt.Errorf("cannot tell which drive %s is on", path)
		}
		return dev, nil
	}
)

// Available reports whether MoveToTrash can work on this system at all. A
// true result does not promise that every item can be trashed (an item on a
// drive without a Trash, for example, still fails).
func Available() bool { return available() }

// MoveToTrash moves path (a file, folder or symbolic link) to the Trash or
// Recycle Bin so it can be restored later. It returns where the item went:
// the full path inside the Trash when known, otherwise a description such as
// "the Recycle Bin". A symbolic link is trashed as the link itself.
//
// It never deletes anything permanently: if the item cannot be moved, the
// error says why and the item is left where it was.
func MoveToTrash(path string) (where string, err error) {
	t, err := prepare(path)
	if err != nil {
		return "", err
	}
	return moveToTrash(t)
}

// Remove permanently deletes path: a folder with everything inside it, a
// file, or a symbolic link (only the link; its target is never touched). It
// refuses the same paths MoveToTrash refuses. There is no undo.
func Remove(path string) error {
	t, err := prepare(path)
	if err != nil {
		return err
	}
	if !isPlainDir(t.info) {
		// A file, a symbolic link, a Windows junction or another special
		// entry: remove the entry itself and nothing it points to.
		return os.Remove(t.path)
	}
	return removeAll(t)
}

// HowToEmpty tells the person how to empty the Trash, because trashed items
// keep using disk space until it is emptied.
func HowToEmpty() string { return howToEmpty() }

// target is a path that passed every refusal check.
type target struct {
	// path is absolute and clean, with any symbolic links in its parent
	// folders resolved. The final element is never resolved: if it is a
	// link, path names the link.
	path string
	// info describes path itself (from Lstat, so a link is reported as a link).
	info fs.FileInfo
}

// prepare runs the refusal checks shared by MoveToTrash and Remove and
// returns the item to act on.
func prepare(path string) (target, error) {
	if path == "" {
		return target{}, &RefusedError{Reason: "the path is empty"}
	}
	if strings.ContainsRune(path, 0) {
		return target{}, &RefusedError{Path: path, Reason: "the path contains a NUL character"}
	}
	if !filepath.IsAbs(path) {
		return target{}, &RefusedError{Path: path, Reason: "the path is relative; askclean only acts on full paths"}
	}
	clean := filepath.Clean(path)
	if err := checkPathName(clean); err != nil {
		return target{}, err
	}
	if isRoot(clean) {
		return target{}, &RefusedError{Path: clean, Reason: "it is the top folder of a disk or drive"}
	}
	if err := refuseHome(clean); err != nil {
		return target{}, err
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(clean))
	if err != nil {
		return target{}, fmt.Errorf("cannot reach the folder holding %s: %w", clean, err)
	}
	real := filepath.Join(parent, filepath.Base(clean))
	if isRoot(real) || isDarwinDataVolume(real) {
		return target{}, &RefusedError{Path: clean, Reason: "it is the top folder of a disk or drive"}
	}
	if real != clean {
		if err := refuseHome(real); err != nil {
			return target{}, err
		}
	}
	info, err := os.Lstat(real)
	if err != nil {
		return target{}, err
	}
	if err := checkLongName(real); err != nil {
		return target{}, err
	}
	if err := refuseHomeByIdentity(real, info); err != nil {
		return target{}, err
	}
	if isVolumeRoot(real, info) {
		return target{}, &RefusedError{Path: clean, Reason: "it is the top folder of a drive or volume"}
	}
	if err := checkMounts(real, info); err != nil {
		return target{}, err
	}
	return target{path: real, info: info}, nil
}

// isRoot reports whether p (clean, absolute) is the top of a filesystem
// tree: "/" on Unix, "C:\" or "\\server\share" on Windows.
func isRoot(p string) bool { return filepath.Dir(p) == p }

// refuseHome returns a *RefusedError if p is the home folder or contains it.
// Both the home folder as reported and its symlink-resolved form are checked.
func refuseHome(p string) error {
	h := homeDir()
	if h == "" || !filepath.IsAbs(h) {
		return nil
	}
	homes := []string{filepath.Clean(h)}
	if r, err := filepath.EvalSymlinks(h); err == nil && r != homes[0] {
		homes = append(homes, r)
	}
	for _, home := range homes {
		if fsutil.SamePath(p, home) {
			return &RefusedError{Path: p, Reason: "it is your home folder"}
		}
		if fsutil.IsWithin(home, p) {
			return &RefusedError{Path: p, Reason: "it contains your home folder"}
		}
	}
	return nil
}

// refuseHomeByIdentity refuses the real folder p (described by info, from
// Lstat) if it is the home folder or one of the folders above it, compared
// by file identity (device and inode, or the Windows file ID) instead of by
// name. That catches the names refuseHome cannot see: on macOS
// /System/Volumes/Data/Users/me is /Users/me, a Linux bind mount can show
// the home folder somewhere else, and on Windows C:\Users\JOHNSM~1 can be
// C:\Users\John Smith.
func refuseHomeByIdentity(p string, info fs.FileInfo) error {
	if !isPlainDir(info) {
		// Deleting a link, a junction or a file never touches the home
		// folder.
		return nil
	}
	h := homeDir()
	if h == "" || !filepath.IsAbs(h) {
		return nil
	}
	cur := filepath.Clean(h)
	if r, err := filepath.EvalSymlinks(cur); err == nil {
		cur = r
	}
	for first := true; ; first = false {
		if fi, err := os.Stat(cur); err == nil && os.SameFile(fi, info) {
			if first {
				return &RefusedError{Path: p, Reason: "it is your home folder"}
			}
			return &RefusedError{Path: p, Reason: "it contains your home folder"}
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return nil
		}
		cur = parent
	}
}

// isPlainDir reports whether info is a real folder: not a symbolic link, not
// a Windows junction or other reparse point, not any other special entry.
func isPlainDir(info fs.FileInfo) bool {
	m := info.Mode()
	return m.IsDir() && m&(fs.ModeSymlink|fs.ModeIrregular) == 0
}

// alreadyInTrashError explains why an item inside a Trash folder is not
// trashed again.
func alreadyInTrashError(p string) error {
	return &RefusedError{Path: p, Reason: "it is already in the Trash (" + howToEmpty() + ")"}
}

// checkNotTrash refuses an item that is inside the Trash folder root, or
// that contains it (moving a folder into a folder inside itself).
func checkNotTrash(p, root string) error {
	if fsutil.IsWithin(p, root) {
		return alreadyInTrashError(p)
	}
	if fsutil.IsWithin(root, p) {
		return &RefusedError{Path: p, Reason: "it contains the Trash folder itself (" + root + ")"}
	}
	return nil
}

// mountPoint returns the top folder of the volume that holds dir (an
// existing folder with no symbolic links in its path): it walks up while the
// device stays the same.
func mountPoint(dir string) (string, error) {
	dev, err := devOfPath(dir)
	if err != nil {
		return "", err
	}
	cur := dir
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return cur, nil
		}
		pdev, err := devOfPath(parent)
		if err != nil {
			return "", err
		}
		if pdev != dev {
			return cur, nil
		}
		cur = parent
	}
}

// ensureDir makes sure dir exists as a real folder (not a symbolic link),
// creating it with perm if it is missing. If owner >= 0 and the folder's
// owner can be read, it must belong to owner. It never lists the folder.
func ensureDir(dir string, perm fs.FileMode, owner int) error {
	info, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		if err := os.Mkdir(dir, perm); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
		// Mkdir is subject to the umask; set the exact permissions asked for
		// (best effort: some drives, like FAT, cannot store them).
		_ = os.Chmod(dir, perm)
		info, err = os.Lstat(dir)
	}
	if err != nil {
		return err
	}
	if info.Mode()&fs.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("%s is not a real folder (it is a link or a file), so it is not used as a Trash", dir)
	}
	if owner >= 0 {
		if uid, ok := ownerOf(info); ok && uid != owner {
			return fmt.Errorf("%s belongs to another user, so it is not used as a Trash", dir)
		}
	}
	return nil
}

// renameChecked renames from to to, but fails with an fs.ErrExist error
// instead of replacing something already at to. There is a small window
// between the check and the rename; the OS-specific renameNoReplace closes it
// where the system allows.
func renameChecked(from, to string) error {
	if _, err := os.Lstat(to); err == nil {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: fs.ErrExist}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return os.Rename(from, to)
}

// removeTree permanently deletes p. Unlike os.RemoveAll it decides by itself
// what is a folder: only real folders are descended into; every other entry
// (symbolic links, Windows junctions and other reparse points) is removed as
// the entry itself. It keeps going past errors and returns the first one.
func removeTree(p string) error {
	info, err := os.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !isPlainDir(info) {
		return os.Remove(p)
	}
	var first error
	entries, err := os.ReadDir(p)
	if err != nil {
		first = err
	}
	for _, e := range entries {
		if err := removeTree(filepath.Join(p, e.Name())); err != nil && first == nil {
			first = err
		}
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) && first == nil {
		first = err
	}
	return first
}
