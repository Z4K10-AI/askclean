package trash

// The freedesktop.org Trash specification, version 1.0
// (https://specifications.freedesktop.org/trash-spec/1.0/), used by GNOME,
// KDE, Xfce and most Linux and BSD file managers. This file has no build tag
// so it is unit-tested on every OS; it is used on Linux, FreeBSD and other
// Unix systems (see trash_xdg.go).

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// fdTrash trashes items following the freedesktop.org spec. Every field is
// set by the caller so tests can use temporary folders.
type fdTrash struct {
	home     string           // the home folder
	dataHome string           // $XDG_DATA_HOME; "" or relative means home/.local/share
	uid      int              // the current user's numeric id
	now      func() time.Time // the clock for DeletionDate
}

// homeTrash is the "home trash" folder: $XDG_DATA_HOME/Trash.
func (f fdTrash) homeTrash() string {
	d := f.dataHome
	if d == "" || !filepath.IsAbs(d) {
		d = filepath.Join(f.home, ".local", "share")
	}
	return filepath.Join(filepath.Clean(d), "Trash")
}

// trash moves t into the right trash folder and returns its new path.
//
// Order of work, as the spec requires: the info/<name>.trashinfo file is
// created first with O_EXCL (that atomically reserves the name), then the
// item is renamed to files/<name>. If the rename fails the .trashinfo file is
// removed again, so a failure leaves nothing behind.
func (f fdTrash) trash(t target) (string, error) {
	root, topdir, err := f.trashFor(t.path)
	if err != nil {
		return "", err
	}
	if err := checkNotTrash(t.path, root); err != nil {
		return "", err
	}
	filesDir := filepath.Join(root, "files")
	infoDir := filepath.Join(root, "info")
	for _, d := range []string{filesDir, infoDir} {
		if err := ensureDir(d, 0o700, f.uid); err != nil {
			return "", err
		}
	}

	// Path= is absolute for the home trash and relative to the top folder
	// of the volume for a volume trash.
	orig := t.path
	if topdir != "" {
		rel, err := filepath.Rel(topdir, t.path)
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			return "", fmt.Errorf("cannot express %s relative to %s", t.path, topdir)
		}
		orig = rel
	}
	info := trashInfo(orig, f.now())

	base := filepath.Base(t.path)
	for n := 1; n <= maxNameTries; n++ {
		name := fdName(base, n)
		infoPath := filepath.Join(infoDir, name+".trashinfo")
		fh, err := os.OpenFile(infoPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("could not write the trash record for %s: %w", t.path, err)
		}
		dst := filepath.Join(filesDir, name)
		if _, lerr := os.Lstat(dst); lerr == nil {
			// Something is in files/ without a record (left by another
			// program). Do not touch it; try the next name.
			fh.Close()
			os.Remove(infoPath)
			continue
		}
		_, werr := fh.WriteString(info)
		serr := fh.Sync()
		cerr := fh.Close()
		if werr = errors.Join(werr, serr, cerr); werr != nil {
			os.Remove(infoPath)
			return "", fmt.Errorf("could not write the trash record for %s: %w", t.path, werr)
		}
		if err := renameNoReplace(t.path, dst); err != nil {
			os.Remove(infoPath)
			if errors.Is(err, fs.ErrExist) {
				continue
			}
			return "", fmt.Errorf("could not move %s to the Trash: %w", t.path, err)
		}
		return dst, nil
	}
	return "", fmt.Errorf("too many items named like %s are already in %s", base, root)
}

// trashFor picks the trash folder for p (an item path with no symbolic links
// in its parent folders). It returns the trash root (holding files/ and
// info/) and, for a volume trash, the top folder of the volume ("" for the
// home trash).
//
//   - Same device as the home trash: the home trash.
//   - Otherwise, with topdir the top folder of p's volume:
//     $topdir/.Trash/$uid if $topdir/.Trash is a real folder (not a link)
//     with the sticky bit set; else $topdir/.Trash-$uid (created 0700).
//   - If neither can be used, an error: askclean never deletes permanently
//     instead.
func (f fdTrash) trashFor(p string) (root, topdir string, err error) {
	if f.home == "" && (f.dataHome == "" || !filepath.IsAbs(f.dataHome)) {
		return "", "", errors.New("the home folder is unknown, so there is no home trash")
	}
	parent := filepath.Dir(p)
	itemDev, err := devOfPath(parent)
	if err != nil {
		return "", "", err
	}
	home := f.homeTrash()
	homeDev, err := existingDev(home)
	if err != nil {
		return "", "", err
	}
	if itemDev == homeDev {
		if err := os.MkdirAll(home, 0o700); err != nil {
			return "", "", fmt.Errorf("could not create the Trash folder %s: %w", home, err)
		}
		if r, err := filepath.EvalSymlinks(home); err == nil {
			home = r
		}
		return home, "", nil
	}

	top, err := mountPoint(parent)
	if err != nil {
		return "", "", err
	}
	uid := strconv.Itoa(f.uid)
	var reasons []string
	shared := filepath.Join(top, ".Trash")
	if fi, err := os.Lstat(shared); err == nil {
		switch {
		case fi.Mode()&fs.ModeSymlink != 0 || !fi.IsDir():
			reasons = append(reasons, shared+" is not a real folder")
		case fi.Mode()&fs.ModeSticky == 0:
			reasons = append(reasons, shared+" does not have the sticky bit set")
		default:
			dir := filepath.Join(shared, uid)
			err := ensureDir(dir, 0o700, f.uid)
			if err == nil {
				return dir, top, nil
			}
			reasons = append(reasons, err.Error())
		}
	}
	own := filepath.Join(top, ".Trash-"+uid)
	err = ensureDir(own, 0o700, f.uid)
	if err == nil {
		return own, top, nil
	}
	reasons = append(reasons, err.Error())
	return "", "", fmt.Errorf("%s is on a different drive from your home folder, and that drive has no Trash folder askclean can use (%s)",
		p, strings.Join(reasons, "; "))
}

// existingDev returns the device of p, or of its nearest existing parent if
// p does not exist yet. Symbolic links are followed: what matters is where
// the trash folder really is.
func existingDev(p string) (uint64, error) {
	cur := p
	for {
		if r, err := filepath.EvalSymlinks(cur); err == nil {
			return devOfPath(r)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return 0, fmt.Errorf("cannot find any existing folder above %s", p)
		}
		cur = parent
	}
}

// trashInfo renders a .trashinfo file. orig is the original location
// (absolute, or relative to the volume's top folder).
func trashInfo(orig string, when time.Time) string {
	return "[Trash Info]\n" +
		"Path=" + encodeTrashPath(filepath.ToSlash(orig)) + "\n" +
		"DeletionDate=" + when.Format("2006-01-02T15:04:05") + "\n"
}

// encodeTrashPath percent-encodes p the way URLs are escaped (the spec
// points to RFC 2396): letters, digits, "-", "_", ".", "~" and "/" are kept,
// every other byte (spaces, "%", non-ASCII UTF-8 bytes, newlines ...) becomes
// %XX. This matches what GLib's gio writes.
func encodeTrashPath(p string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(p); i++ {
		c := p[i]
		switch {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9',
			c == '-', c == '_', c == '.', c == '~', c == '/':
			b.WriteByte(c)
		default:
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&15])
		}
	}
	return b.String()
}

// maxNameBytes keeps "<name>.trashinfo" within the usual 255-byte limit for
// one file name.
const maxNameBytes = 255 - len(".trashinfo")

// fdName is the n-th name tried in the trash for an item called base: base,
// base.2, base.3 ... Very long names are shortened (at a character boundary)
// so the .trashinfo name still fits; the full original path is kept in the
// .trashinfo file, so restoring is not affected.
func fdName(base string, n int) string {
	suffix := ""
	if n > 1 {
		suffix = "." + strconv.Itoa(n)
	}
	if len(base)+len(suffix) > maxNameBytes {
		cut := maxNameBytes - len(suffix)
		for cut > 0 && !utf8.RuneStart(base[cut]) {
			cut--
		}
		base = base[:cut]
	}
	return base + suffix
}
