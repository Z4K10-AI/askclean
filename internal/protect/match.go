package protect

import (
	"path/filepath"
	"runtime"
	"strings"
)

// relation is how a candidate path relates to a protected entry.
type relation int

const (
	relNone     relation = iota
	relSame              // the candidate is the entry (or matches the pattern)
	relInside            // the candidate is inside the entry
	relContains          // the entry is inside the candidate (the candidate is an ancestor)
)

type ruleKind int

const (
	kindPath ruleKind = iota // a literal absolute path
	kindGlob                 // an absolute pattern with * ? or [...]
	kindName                 // a bare name or name pattern, matched against every path element
)

// rule is one compiled protection (built-in or from the person's list).
type rule struct {
	kind     ruleKind
	path     string   // clean absolute path or pattern; for kindName the folded name pattern
	folded   string   // fold(path) for kindPath and kindGlob; for kindName the folded name as written
	vol      string   // kindGlob: the volume name (Windows), "" elsewhere
	parts    []string // kindGlob: the pattern's path elements
	exact    bool     // only the entry itself (and its ancestors) is protected
	reason   string   // shown when the candidate is the entry or inside it
	contains string   // shown when the candidate contains the entry
}

// pathsIgnoreCase mirrors fsutil: paths compare case-insensitively on
// Windows and macOS.
var pathsIgnoreCase = runtime.GOOS == "windows" || runtime.GOOS == "darwin" || runtime.GOOS == "ios"

// pathsNormalize: on macOS a name such as "é" may be stored as one character
// (NFC, as typed in Terminal) or as "e" plus a combining accent (NFD, as
// Finder and older Macs write it). The file system treats both as the same
// name, so askclean compares names in one form.
var pathsNormalize = runtime.GOOS == "darwin" || runtime.GOOS == "ios"

// fold puts a path or name in the form used for comparing: decomposed on
// macOS, lower case where names ignore case.
func fold(s string) string {
	if pathsNormalize {
		s = nfd(s)
	}
	if pathsIgnoreCase {
		s = strings.ToLower(s)
	}
	return s
}

// samePath reports whether a and b name the same location, compared the way
// this system compares names (see fold). It does not look at the disk.
func samePath(a, b string) bool {
	return fold(filepath.Clean(a)) == fold(filepath.Clean(b))
}

// within reports whether child is parent itself or inside it (see samePath).
func within(child, parent string) bool {
	return foldedWithin(fold(filepath.Clean(child)), fold(filepath.Clean(parent)))
}

// foldedWithin is within for paths that are already clean and folded.
func foldedWithin(child, parent string) bool {
	if child == parent {
		return true
	}
	if !strings.HasSuffix(parent, string(filepath.Separator)) {
		parent += string(filepath.Separator)
	}
	return strings.HasPrefix(child, parent)
}

// hasMeta reports whether p contains pattern characters.
func hasMeta(p string) bool { return strings.ContainsAny(p, "*?[") }

// hasSep reports whether p contains a path separator for this OS.
func hasSep(p string) bool {
	if strings.ContainsRune(p, filepath.Separator) {
		return true
	}
	return runtime.GOOS == "windows" && strings.ContainsRune(p, '/')
}

// splitPath splits a clean absolute path into its volume name ("C:" on
// Windows, "" elsewhere) and its elements. The root has no elements.
func splitPath(p string) (vol string, parts []string) {
	vol = filepath.VolumeName(p)
	rest := strings.Trim(p[len(vol):], `/\`)
	if rest == "" {
		return vol, nil
	}
	return vol, strings.Split(rest, string(filepath.Separator))
}

// validPattern reports whether every element of a pattern is well formed.
func validPattern(parts []string) bool {
	for _, part := range parts {
		if _, err := filepath.Match(part, ""); err != nil {
			return false
		}
	}
	return true
}

// newRule compiles p: a bare name (no separator, not absolute) becomes a
// name rule, an absolute path with pattern characters becomes a glob rule,
// anything else a literal path rule. A malformed pattern is treated as a
// literal path, so it still protects something rather than nothing.
func newRule(p string, exact bool, reason, contains string) rule {
	r := rule{path: p, folded: fold(p), exact: exact, reason: reason, contains: contains}
	if r.contains == "" {
		r.contains = "contains " + reason
	}
	switch {
	case !filepath.IsAbs(p) && !hasSep(p):
		r.kind = kindName
		r.path = r.folded
		if hasMeta(p) && !validPattern([]string{r.path}) {
			r.path = fold(escapeMeta(p))
		}
	case hasMeta(p):
		vol, parts := splitPath(p)
		for i := range parts {
			parts[i] = fold(parts[i])
		}
		if validPattern(parts) {
			r.kind, r.vol, r.parts = kindGlob, vol, parts
		}
	}
	return r
}

// escapeMeta makes a malformed name pattern match itself literally.
func escapeMeta(p string) string {
	if runtime.GOOS == "windows" {
		// Backslash is a separator on Windows, so wrap each special
		// character in a class instead.
		r := strings.NewReplacer("[", "[[]", "*", "[*]", "?", "[?]")
		return r.Replace(p)
	}
	r := strings.NewReplacer(`\`, `\\`, "[", `\[`, "*", `\*`, "?", `\?`)
	return r.Replace(p)
}

// candidate is a path being checked, split once for pattern matching.
type candidate struct {
	path   string
	folded string // fold(path)
	vol    string
	parts  []string // folded
}

func newCandidate(p string) candidate {
	vol, parts := splitPath(p)
	for i := range parts {
		parts[i] = fold(parts[i])
	}
	return candidate{path: p, folded: fold(p), vol: vol, parts: parts}
}

// matchName reports whether a folded name matches a name rule: as a pattern,
// or spelled exactly as written (a real name may contain brackets, such as
// "Wedding [2019]").
func (r *rule) matchName(name string) bool {
	if name == r.folded {
		return true
	}
	ok, _ := filepath.Match(r.path, name)
	return ok
}

// relate tells how c relates to r.
func (r *rule) relate(c candidate) relation {
	switch r.kind {
	case kindName:
		// A matching item itself, or something inside a matching folder.
		// Whether a folder contains a matching item somewhere deep down
		// cannot be told from the path alone: Check looks inside folders
		// for that (see lookInside).
		n := len(c.parts)
		if n == 0 {
			return relNone
		}
		if r.matchName(c.parts[n-1]) {
			return relSame
		}
		for _, part := range c.parts[:n-1] {
			if r.matchName(part) {
				return relInside
			}
		}
		return relNone
	case kindGlob:
		// A pattern might also be a real name with brackets or stars in it,
		// so the literal reading counts too; the stronger relation wins.
		return stronger(literalRelation(c.folded, r.folded), r.globRelation(c))
	default:
		return literalRelation(c.folded, r.folded)
	}
}

// globRelation compares c with the pattern element by element.
func (r *rule) globRelation(c candidate) relation {
	if !strings.EqualFold(c.vol, r.vol) {
		return relNone
	}
	n, m := len(c.parts), len(r.parts)
	for i := 0; i < n && i < m; i++ {
		if ok, _ := filepath.Match(r.parts[i], c.parts[i]); !ok {
			return relNone
		}
	}
	switch {
	case n == m:
		return relSame
	case n > m:
		return relInside
	default:
		// Every element of c matches the start of the pattern, so something
		// matching the whole pattern could be inside c.
		return relContains
	}
}

// stronger returns the relation that protects more: being the entry beats
// containing it, which beats being inside it (inside an exact-only entry is
// allowed).
func stronger(a, b relation) relation {
	rank := func(r relation) int {
		switch r {
		case relSame:
			return 3
		case relContains:
			return 2
		case relInside:
			return 1
		}
		return 0
	}
	if rank(b) > rank(a) {
		return b
	}
	return a
}

// literalRelation compares a clean, folded candidate with a clean, folded
// entry.
func literalRelation(c, entry string) relation {
	switch {
	case c == entry:
		return relSame
	case foldedWithin(c, entry):
		return relInside
	case foldedWithin(entry, c):
		return relContains
	}
	return relNone
}

// blocks reports whether relation rel to r means the candidate is protected.
func (r *rule) blocks(rel relation) bool {
	switch rel {
	case relSame, relContains:
		return true
	case relInside:
		return !r.exact
	}
	return false
}
