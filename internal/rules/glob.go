package rules

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// foldCase: file names compare case-insensitively on macOS and Windows
// (their default file systems do), so "*.dmg" also finds "App.DMG".
var foldCase = runtime.GOOS == "darwin" || runtime.GOOS == "windows"

// changedAt tells when an entry was last created or changed (Rule.MinAge).
// Tests replace it, because they cannot set a Windows creation time.
var changedAt = entryTime

// isLink reports whether mode is a symbolic link, or a Windows reparse
// point (junction, cloud placeholder ...) which Go reports as irregular.
// askclean never matches, measures or walks into these.
func isLink(mode fs.FileMode) bool {
	return mode&(fs.ModeSymlink|fs.ModeIrregular) != 0
}

func hasMeta(seg string) bool { return strings.ContainsAny(seg, `*?[`) }

// matchName matches one file name against a glob pattern.
func matchName(pattern, name string) bool {
	if foldCase {
		pattern, name = strings.ToLower(pattern), strings.ToLower(name)
	}
	ok, err := filepath.Match(pattern, name)
	return err == nil && ok
}

// sameName compares two file names the way this OS does.
func sameName(a, b string) bool {
	if foldCase {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// globIn finds every path below base that matches rel (forward-slash
// separated, wildcards allowed per segment). It never goes through or
// returns a symbolic link, and quietly skips folders it cannot read. The
// base folder itself is trusted (it is the home folder or a variable's
// value, which may legitimately be a link, e.g. /home on FreeBSD).
func globIn(base, rel string, kind Kind) []string {
	fi, err := os.Stat(base)
	if err != nil || !fi.IsDir() {
		return nil
	}
	if rel == "" {
		// The pattern is the variable's folder itself.
		li, err := os.Lstat(base)
		if err != nil || isLink(li.Mode()) || !kindOK(li.IsDir(), kind) {
			return nil
		}
		return []string{base}
	}
	segs := strings.Split(rel, "/")
	cur := []string{base}
	for i, seg := range segs {
		last := i == len(segs)-1
		var next []string
		for _, dir := range cur {
			if !hasMeta(seg) {
				p := filepath.Join(dir, seg)
				li, err := os.Lstat(p)
				if err != nil || isLink(li.Mode()) {
					continue
				}
				if (!last && !li.IsDir()) || (last && !kindOK(li.IsDir(), kind)) {
					continue
				}
				next = append(next, p)
				continue
			}
			entries, err := os.ReadDir(dir)
			if err != nil {
				continue
			}
			for _, e := range entries {
				if isLink(e.Type()) || !matchName(seg, e.Name()) {
					continue
				}
				if (!last && !e.IsDir()) || (last && !kindOK(e.IsDir(), kind)) {
					continue
				}
				next = append(next, filepath.Join(dir, e.Name()))
			}
		}
		cur = next
		if len(cur) == 0 {
			return nil
		}
	}
	slices.Sort(cur)
	return cur
}

func kindOK(isDir bool, k Kind) bool {
	switch k {
	case DirKind:
		return isDir
	case FileKind:
		return !isDir
	}
	return true
}

// excluded reports whether path's base name matches one of the patterns.
func excluded(path string, patterns []string) bool {
	name := filepath.Base(path)
	for _, p := range patterns {
		if matchName(p, name) {
			return true
		}
	}
	return false
}

// normKey is the form of a path used to spot duplicates.
func normKey(p string) string {
	p = filepath.Clean(p)
	if foldCase {
		p = strings.ToLower(p)
	}
	return p
}
