package move

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Extended attributes (macOS, Linux, FreeBSD) and named data streams
// (Windows, also called alternate data streams) are extra pieces of data
// stored next to a file's main content. On macOS they hold Finder tags and
// comments, custom icons and resource forks (which for some old files are
// the actual content). askclean copies them, stores them in archives, and
// verifies them like the content itself.

// attrClass says how an attribute is treated.
type attrClass int

const (
	// attrData is information the person may need. It is copied, and the
	// copy is verified only if it has every one of them, unchanged.
	attrData attrClass = iota
	// attrMarker records where a file was downloaded from (the macOS
	// quarantine flag, the Windows "Mark of the Web", Linux download URLs).
	// It is copied when the destination can store it; when it cannot, a
	// Note says so. It does not affect Verified.
	attrMarker
	// attrSystem is managed by the operating system itself (such as macOS
	// provenance and privacy labels). It is copied when the system allows
	// it and silently left out otherwise. It does not affect Verified.
	attrSystem
)

// attr is one extended attribute or named data stream.
type attr struct {
	name  string
	value []byte
}

const (
	// maxAttrSize is the biggest single attribute askclean reads into
	// memory. Bigger ones stop the copy with an error rather than being
	// left out.
	maxAttrSize = 64 << 20
	// paxAttrPrefix is the PAX record prefix for extended attributes in a
	// .tar archive, understood by GNU tar and bsdtar.
	paxAttrPrefix = "SCHILY.xattr."
	// maxArchiveAttrs is the most attribute data one archive entry may hold.
	// All of an entry's PAX records must fit in 1 MiB to be read back.
	maxArchiveAttrs = 900 << 10
	// paxRecordOverhead is a generous estimate of a PAX record's framing.
	paxRecordOverhead = 32
)

// errAttrTooBig means one attribute is bigger than maxAttrSize.
var errAttrTooBig = fmt.Errorf("it is bigger than %d MB", maxAttrSize>>20)

// readAttrs reads every extended attribute (or named data stream) of path
// that askclean copies, without following links. One that disappears while
// it is being read is left out. A drive that cannot store attributes at all
// simply has none.
func readAttrs(path string, k kind) ([]attr, error) {
	names, err := listAttrNames(path, k)
	if err != nil {
		if attrUnsupported(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("can't list extended attributes: %w", err)
	}
	if len(names) == 0 {
		return nil, nil
	}
	slices.Sort(names)
	out := make([]attr, 0, len(names))
	for _, n := range names {
		v, err := getAttr(path, n)
		if err != nil {
			if attrMissing(err) {
				continue
			}
			return nil, fmt.Errorf("can't read extended attribute %s: %w", n, err)
		}
		out = append(out, attr{n, v})
	}
	return out, nil
}

// attrsSize is the total size of the names and values in list.
func attrsSize(list []attr) int64 {
	var n int64
	for _, a := range list {
		n += int64(len(a.name) + len(a.value))
	}
	return n
}

// hasDataAttr reports whether list holds an attribute that verification
// checks.
func hasDataAttr(list []attr) bool {
	for _, a := range list {
		if attrClassOf(a.name) == attrData {
			return true
		}
	}
	return false
}

// writeAttrs gives the copy at path the attributes in list. It stops at
// the first attrData attribute the destination does not take, so a copy
// without it is never mistaken for complete. Markers that do not stick are
// counted in m; system attributes that do not stick are ignored.
func writeAttrs(path, rel string, list []attr, m *metaResult) error {
	markerLost := false
	for _, a := range list {
		err := setAttrFn(path, a.name, a.value)
		if err == nil {
			continue
		}
		switch attrClassOf(a.name) {
		case attrMarker:
			markerLost = true
		case attrSystem:
		default:
			return attrErr(rel, a.name, err)
		}
	}
	if markerLost {
		m.markerFails++
	}
	return nil
}

// attrErr explains a failure to store an attribute at the destination.
func attrErr(rel, name string, err error) error {
	if isCtxErr(err) || isNoSpace(err) {
		return writeErr(rel, err)
	}
	return fmt.Errorf("can't keep the %s of %s on the destination (%s %q; the drive may not store them): %w",
		attrsWord, rel, attrWord, name, err)
}

// attrDiffs compares the attrData attributes of a source entry (src) with
// those of its copy (got) and returns the names missing from the copy and
// the names whose value differs.
func attrDiffs(src []attr, got map[string][]byte) (missing, differ []string) {
	for _, a := range src {
		if attrClassOf(a.name) != attrData {
			continue
		}
		v, ok := got[a.name]
		switch {
		case !ok:
			missing = append(missing, a.name)
		case !bytes.Equal(v, a.value):
			differ = append(differ, a.name)
		}
	}
	return missing, differ
}

// attrMap turns a list into a map from name to value.
func attrMap(list []attr) map[string][]byte {
	m := make(map[string][]byte, len(list))
	for _, a := range list {
		m[a.name] = a.value
	}
	return m
}

// paxAttrs turns attributes into PAX records for a .tar header.
func paxAttrs(list []attr) (map[string]string, error) {
	if len(list) == 0 {
		return nil, nil
	}
	recs := make(map[string]string, len(list))
	var total int64
	for _, a := range list {
		if a.name == "" || strings.ContainsAny(a.name, "=\x00") {
			return nil, fmt.Errorf("the %s %q has a name that can't be stored in an archive", attrWord, a.name)
		}
		recs[paxAttrPrefix+a.name] = string(a.value)
		total += int64(len(paxAttrPrefix)+len(a.name)+len(a.value)) + paxRecordOverhead
	}
	if total > maxArchiveAttrs {
		return nil, errArchiveAttrsTooBig
	}
	return recs, nil
}

// archiveAttrsSize estimates how much of an entry's PAX header its
// attributes take.
func archiveAttrsSize(list []attr) int64 {
	var total int64
	for _, a := range list {
		total += int64(len(paxAttrPrefix)+len(a.name)+len(a.value)) + paxRecordOverhead
	}
	return total
}

// errArchiveAttrsTooBig means one item's attributes do not fit in an
// archive entry.
var errArchiveAttrsTooBig = fmt.Errorf("its %s are too big to store in a .tar archive (an archive keeps up to %d kB per item)",
	attrsWord, maxArchiveAttrs>>10)

// archiveAttrList reads the attributes stored in an archive entry's PAX
// records.
func archiveAttrList(recs map[string]string) map[string][]byte {
	m := map[string][]byte{}
	for k, v := range recs {
		if name, ok := strings.CutPrefix(k, paxAttrPrefix); ok {
			m[name] = []byte(v)
		}
	}
	return m
}

// setAttrFn is a variable so tests can pretend a drive refuses attributes.
var setAttrFn = setAttr

// errNoAttrs is returned by the attribute functions on systems where
// askclean does not handle attributes.
var errNoAttrs = errors.ErrUnsupported
