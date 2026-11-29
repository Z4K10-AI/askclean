package trash

// The macOS Trash. This file has no build tag so its logic is compiled and
// vetted everywhere; it is only used on macOS (see trash_darwin.go).

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
)

// macTrasher moves items into the macOS Trash the way Finder does. Every
// field is set by the caller so tests can use temporary folders and never
// the real ~/.Trash or Finder.
type macTrasher struct {
	// home is the person's home folder. Items on the same volume go to
	// home/.Trash.
	home string
	// uid owns the per-user Trash on other volumes (<volume>/.Trashes/<uid>).
	uid int
	// finder is the fallback used when a plain rename is not possible: it
	// asks Finder to move the item to the Trash and returns where it went.
	// nil means no fallback.
	finder func(path string) (string, error)
}

// maxNameTries bounds the "name 2", "name 3" ... search.
const maxNameTries = 10000

// trash moves t into the Trash of the volume that holds it.
func (m macTrasher) trash(t target) (string, error) {
	dir, err := m.trashDir(t.path)
	if err == nil {
		if rerr := checkNotTrash(t.path, dir); rerr != nil {
			return "", rerr
		}
		var where string
		where, err = moveInto(t.path, dir, func(n int) string {
			return finderName(filepath.Base(t.path), n, t.info.IsDir())
		})
		if err == nil {
			return where, nil
		}
	}
	// Asking Finder resolves a symbolic link to its target, so links are
	// never handed to Finder: the target must not be trashed by mistake.
	if m.finder == nil || t.info.Mode()&fs.ModeSymlink != 0 {
		return "", fmt.Errorf("could not move %s to the Trash: %w", t.path, err)
	}
	where, ferr := m.finder(t.path)
	if ferr != nil {
		return "", fmt.Errorf("could not move %s to the Trash (%v), and asking Finder to do it failed too: %w", t.path, err, ferr)
	}
	if where == "" {
		where = "the Trash"
	}
	return where, nil
}

// trashDir picks the Trash folder for p (an item path with no symbolic links
// in its parent folders): ~/.Trash for the home volume, otherwise
// <volume>/.Trashes/<uid>, creating what is missing. It never lists a Trash
// folder (macOS blocks listing ~/.Trash without Full Disk Access).
func (m macTrasher) trashDir(p string) (string, error) {
	if m.home == "" {
		return "", errors.New("the home folder is unknown")
	}
	home := m.home
	if r, err := filepath.EvalSymlinks(home); err == nil {
		home = r
	}
	parent := filepath.Dir(p)
	itemDev, err := devOfPath(parent)
	if err != nil {
		return "", err
	}
	homeDev, err := devOfPath(home)
	if err != nil {
		return "", err
	}
	if itemDev == homeDev {
		dir := filepath.Join(home, ".Trash")
		if err := ensureDir(dir, 0o700, -1); err != nil {
			return "", err
		}
		return dir, nil
	}
	top, err := mountPoint(parent)
	if err != nil {
		return "", err
	}
	return volumeTrash(top, m.uid)
}

// volumeTrash returns <top>/.Trashes/<uid>, the per-user Trash on a volume
// other than the home volume, creating it if needed: .Trashes the way macOS
// makes it (write-only for everyone, sticky) and the uid folder 0700.
func volumeTrash(top string, uid int) (string, error) {
	trashes := filepath.Join(top, ".Trashes")
	if err := ensureDir(trashes, 0o333|fs.ModeSticky, -1); err != nil {
		return "", err
	}
	dir := filepath.Join(trashes, strconv.Itoa(uid))
	if err := ensureDir(dir, 0o700, uid); err != nil {
		return "", err
	}
	return dir, nil
}

// moveInto renames src into dir under the first free name nameFor(1),
// nameFor(2), ... and returns the new path. A name is taken only if nothing
// exists there; the rename never replaces anything.
func moveInto(src, dir string, nameFor func(n int) string) (string, error) {
	for n := 1; n <= maxNameTries; n++ {
		dst := filepath.Join(dir, nameFor(n))
		err := renameNoReplace(src, dst)
		if err == nil {
			return dst, nil
		}
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		return "", err
	}
	return "", fmt.Errorf("too many items named like %s are already in %s", filepath.Base(src), dir)
}

// bundleExts are folder extensions Finder treats like file extensions when
// it makes a free name ("Photos 2.photoslibrary", "App 2.app").
var bundleExts = map[string]bool{
	".app": true, ".bundle": true, ".framework": true, ".plugin": true,
	".kext": true, ".photoslibrary": true, ".xcodeproj": true,
	".xcworkspace": true, ".playground": true, ".rtfd": true,
	".pages": true, ".numbers": true, ".key": true, ".band": true,
	".fcpbundle": true, ".logicx": true, ".imovielibrary": true,
	".musiclibrary": true, ".tvlibrary": true, ".pkg": true, ".mpkg": true,
}

// finderName is the n-th name Finder would try for an item called name:
// n == 1 is the name itself, then "name 2", "name 3" ... The number goes
// before the extension for files and bundles ("photo 2.jpg") and after the
// whole name for ordinary folders ("my.folder 2").
func finderName(name string, n int, isDir bool) string {
	if n <= 1 {
		return name
	}
	num := " " + strconv.Itoa(n)
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	usable := ext != "" && ext != "." && stem != "" && len(ext) <= 16 && !strings.ContainsAny(ext, " \t")
	if usable && isDir && !bundleExts[strings.ToLower(ext)] {
		usable = false
	}
	if !usable {
		return name + num
	}
	return stem + num + ext
}
