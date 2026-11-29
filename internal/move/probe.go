package move

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

// destCaps says what a destination drive can store.
type destCaps struct {
	symlinks bool
	perms    bool
	attrs    bool // extended attributes (named data streams on Windows)
	// caseSensitive means names that differ only in upper and lower case
	// ("a.txt" and "A.txt") are two different items there.
	caseSensitive bool
}

// wants says which capabilities the probe should test.
type wants struct {
	links, perms, attrs, cases bool
}

// probeFn is a variable so tests can pretend a drive lacks a capability.
var probeFn = probe

// NeedsArchive reports whether src should be packed into a .tar archive
// instead of copied file by file into destDir, and why, in plain words.
//
// It is true only when src (walked without following links) contains
// something the drive holding destDir cannot store: symbolic links or
// executable files (exFAT or FAT32 drives, or NTFS drives on macOS),
// extended attributes such as Finder tags (alternate data streams on
// Windows), or two names in one folder that differ only in upper and lower
// case ("a.txt" and "A.txt") when the drive treats them as the same name.
// The capability is tested for real: when (and only when) src has any of
// these, NeedsArchive creates a uniquely named hidden folder
// ".askclean-probe-*" in destDir, tries them inside it, and removes
// everything it created before returning. It never touches anything else
// in destDir.
//
// It returns false, "" when the drive can store everything src needs, or
// when the check cannot be made (src unreadable, destDir not writable);
// Copy then reports any real problem itself.
func NeedsArchive(src, destDir string) (bool, string) {
	n := countNeeds(src)
	w := wants{links: n.links > 0, perms: n.execs > 0, attrs: n.attrs > 0, cases: n.clashes > 0}
	if w == (wants{}) {
		return false, ""
	}
	caps, err := probeFn(destDir, w)
	if err != nil {
		return false, ""
	}
	var missing []string
	if w.links && !caps.symlinks {
		missing = append(missing, fmt.Sprintf("symbolic links (found %d)", n.links))
	}
	if w.perms && !caps.perms {
		missing = append(missing, fmt.Sprintf("file permissions (found %d %s)", n.execs, plural(n.execs, "executable", "executables")))
	}
	if w.attrs && !caps.attrs {
		missing = append(missing, fmt.Sprintf("%s (found on %d %s)", attrsNeedWord, n.attrs, plural(n.attrs, "item", "items")))
	}
	if w.cases && !caps.caseSensitive {
		missing = append(missing, fmt.Sprintf("names that differ only in upper and lower case (found %d %s, such as %q and %q)",
			n.clashes, plural(n.clashes, "pair", "pairs"), n.clash[0], n.clash[1]))
	}
	if len(missing) == 0 {
		return false, ""
	}
	return true, "the destination drive's format can't store " + strings.Join(missing, " or ") +
		", so askclean will pack it into one .tar archive that keeps them"
}

// needs is what countNeeds found.
type needs struct {
	links, execs int64
	attrs        int64     // items with extended attributes that are verified (attrData)
	clashes      int64     // pairs of names in one folder that differ only in case
	clash        [2]string // the first such pair
}

// countNeeds counts, under src and without following links, the symbolic
// links, the files with an executable, setuid, setgid or sticky bit, the
// items with extended attributes, and the names that differ from another
// name in the same folder only in upper and lower case. Unreadable parts,
// and folders on another drive, are skipped here; Copy refuses them later.
func countNeeds(src string) needs {
	var n needs
	info, err := os.Lstat(src)
	if err != nil {
		return n
	}
	n.tally(src, info)
	if classify(info.Mode()) == kindDir {
		n.walk(src, newSameDrive(src, info))
	}
	return n
}

// tally counts one entry.
func (n *needs) tally(p string, fi fs.FileInfo) {
	m := fi.Mode()
	k := classify(m)
	switch k {
	case kindSymlink:
		n.links++
	case kindFile:
		if m.Perm()&0o111 != 0 || m&(fs.ModeSetuid|fs.ModeSetgid|fs.ModeSticky) != 0 {
			n.execs++
		}
	case kindDir:
	default:
		return
	}
	if list, err := readAttrs(p, k); err == nil && hasDataAttr(list) {
		n.attrs++
	}
}

// walk counts everything inside the folder dir.
func (n *needs) walk(dir string, drive sameDrive) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	seen := make(map[string]string, len(ents))
	for _, e := range ents {
		k := foldCase(e.Name())
		if other, dup := seen[k]; dup {
			if n.clashes == 0 {
				n.clash = [2]string{other, e.Name()}
			}
			n.clashes++
		} else {
			seen[k] = e.Name()
		}
		p := filepath.Join(dir, e.Name())
		fi, err := e.Info()
		if err != nil {
			continue
		}
		if drive.elsewhere(p, fi) {
			continue
		}
		n.tally(p, fi)
		if classify(fi.Mode()) == kindDir {
			n.walk(p, drive)
		}
	}
}

// foldCase maps name to a form in which names that differ only in upper and
// lower case are equal (Unicode simple case folding, as strings.EqualFold
// uses).
func foldCase(name string) string {
	return strings.Map(func(r rune) rune {
		lowest := r
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			if f < lowest {
				lowest = f
			}
		}
		return lowest
	}, name)
}

// Names of what the probe creates inside its folder.
const (
	probeLink      = "link"
	probeFile      = "file"
	probeAttr      = "attrs"
	probeCase      = "askclean-Case-Probe"
	probeCaseOther = "ASKCLEAN-cASE-pROBE"
)

// probe tests, inside a new temporary folder in destDir, whether the drive
// keeps symbolic links, permission bits, extended attributes and names
// that differ only in case. It removes only what it created (and the "._"
// files macOS makes by itself for attributes on drives without them).
func probe(destDir string, w wants) (caps destCaps, err error) {
	dir, err := os.MkdirTemp(destDir, probePrefix+"*")
	if err != nil {
		return caps, err
	}
	defer func() {
		for _, name := range []string{probeLink, probeFile, probeAttr, probeCase} {
			_ = os.Remove(filepath.Join(dir, name))
			_ = os.Remove(filepath.Join(dir, "._"+name))
		}
		_ = os.Remove(dir)
	}()

	if w.links {
		const target = "askclean-probe-target"
		lp := filepath.Join(dir, probeLink)
		if os.Symlink(target, lp) == nil {
			fi, err1 := os.Lstat(lp)
			t, err2 := os.Readlink(lp)
			caps.symlinks = err1 == nil && err2 == nil && fi.Mode()&fs.ModeSymlink != 0 && t == target
		}
	}
	if w.perms {
		fp := filepath.Join(dir, probeFile)
		if createEmpty(fp) == nil {
			// Two different modes, so a drive that shows every file as
			// 0755 (or 0777) by default is not mistaken for one that
			// stores permissions.
			caps.perms = keepsMode(fp, 0o755) && keepsMode(fp, 0o640)
			_ = os.Chmod(fp, 0o600)
		}
	}
	if w.attrs {
		fp := filepath.Join(dir, probeAttr)
		if createEmpty(fp) == nil {
			want := []byte("askclean probe")
			if setAttr(fp, attrProbeName, want) == nil {
				got, err := getAttr(fp, attrProbeName)
				caps.attrs = err == nil && bytes.Equal(got, want)
			}
		}
	}
	if w.cases {
		if createEmpty(filepath.Join(dir, probeCase)) == nil {
			_, err := os.Lstat(filepath.Join(dir, probeCaseOther))
			caps.caseSensitive = os.IsNotExist(err)
		}
	}
	return caps, nil
}

// createEmpty creates a new empty file at path.
func createEmpty(path string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	return f.Close()
}

// keepsMode sets path's permissions to mode and reports whether reading
// them back gives exactly mode.
func keepsMode(path string, mode fs.FileMode) bool {
	if os.Chmod(path, mode) != nil {
		return false
	}
	fi, err := os.Lstat(path)
	return err == nil && fi.Mode().Perm() == mode
}
