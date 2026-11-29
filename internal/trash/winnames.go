package trash

// Windows-specific checks that are plain string, byte and file work: path
// names, the Recycle Bin's limits, finding an item's record in the Recycle
// Bin folder, and the lists Windows returns. This file has no build tag so
// they are unit-tested on every OS; only the Windows code (sys_windows.go,
// trash_windows.go, mounts_windows.go) calls them.

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf16"

	"github.com/Z4K10-AI/askclean/internal/fsutil"
)

// windowsNameProblem explains why Windows would not take the clean,
// absolute path p (whose drive or share part is vol) to mean exactly the
// item it names, or returns "" when it would. The Windows path functions
// quietly drop a final dot or space from a name ("notes." is "notes") and
// read "name:stream" as a hidden stream of "name", so such a path could
// act on a different item than the one that was approved.
func windowsNameProblem(p, vol string) string {
	if strings.HasPrefix(p, `\\?\`) || strings.HasPrefix(p, `\\.\`) {
		return `paths starting with \\?\ or \\.\ are not used`
	}
	rest := strings.TrimPrefix(p, vol)
	for _, el := range strings.FieldsFunc(rest, func(r rune) bool { return r == '\\' || r == '/' }) {
		if strings.HasSuffix(el, ".") || strings.HasSuffix(el, " ") {
			return fmt.Sprintf("the name %q ends with a dot or a space, which Windows quietly drops, so askclean could act on a different item", el)
		}
		if strings.ContainsAny(el, `:*?"<>|`) || strings.ContainsFunc(el, func(r rune) bool { return r < 32 }) {
			return fmt.Sprintf("the name %q contains a character Windows does not allow in names (: * ? \" < > | or a control character)", el)
		}
	}
	return ""
}

// parseRecycleRecord reads the original path from a Windows Recycle Bin
// record (a $I file next to the $R file that holds the item).
//
//   - Version 1 (Windows Vista to 8.1): int64 version, int64 size, FILETIME
//     deletion time, then the path as 260 UTF-16 characters.
//   - Version 2 (Windows 10 and later): the same three fields, then a uint32
//     length in characters (with the final NUL) and the UTF-16 path.
func parseRecycleRecord(b []byte) (string, bool) {
	if len(b) < 24 {
		return "", false
	}
	var chars []byte
	switch binary.LittleEndian.Uint64(b[0:8]) {
	case 1:
		chars = b[24:]
		if len(chars) > 520 {
			chars = chars[:520]
		}
	case 2:
		if len(b) < 28 {
			return "", false
		}
		n := uint64(binary.LittleEndian.Uint32(b[24:28]))
		if n == 0 || 28+2*n > uint64(len(b)) {
			return "", false
		}
		chars = b[28 : 28+2*n]
	default:
		return "", false
	}
	u := make([]uint16, 0, len(chars)/2)
	for i := 0; i+1 < len(chars); i += 2 {
		c := binary.LittleEndian.Uint16(chars[i:])
		if c == 0 {
			break
		}
		u = append(u, c)
	}
	if len(u) == 0 {
		return "", false
	}
	return string(utf16.Decode(u)), true
}

// isRecycleRecord reports whether name is a Recycle Bin record ($I...).
func isRecycleRecord(name string) bool {
	return len(name) > 2 && strings.EqualFold(name[:2], "$I")
}

// recycledItemName is the name of the item that belongs to the record
// name: "$IAB12CD.zip" holds the details of "$RAB12CD.zip".
func recycledItemName(record string) string {
	return "$R" + record[2:]
}

// recycleRecords returns the names of the Recycle Bin records ($I files)
// already in the folder bin (none if it does not exist yet).
func recycleRecords(bin string) (map[string]bool, error) {
	out := map[string]bool{}
	entries, err := os.ReadDir(bin)
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if isRecycleRecord(e.Name()) {
			out[strings.ToUpper(e.Name())] = true
		}
	}
	return out, nil
}

// findRecycled looks for a record in bin that was not there before and
// that names p as the original place. It returns the item's new path
// (the $R file or folder next to the record).
func findRecycled(bin string, before map[string]bool, p string) (string, bool) {
	entries, err := os.ReadDir(bin)
	if err != nil {
		return "", false
	}
	for _, e := range entries {
		name := e.Name()
		if !isRecycleRecord(name) || before[strings.ToUpper(name)] || e.IsDir() {
			continue
		}
		if fi, err := e.Info(); err != nil || fi.Size() > 64*1024 {
			continue
		}
		b, err := os.ReadFile(filepath.Join(bin, name))
		if err != nil {
			continue
		}
		orig, ok := parseRecycleRecord(b)
		if ok && fsutil.SamePath(strings.TrimPrefix(orig, `\\?\`), p) {
			return filepath.Join(bin, recycledItemName(name)), true
		}
	}
	return "", false
}

// binSettings is what askclean could read about the Recycle Bin of one
// drive (see readBinSettings).
type binSettings struct {
	drive string // the drive's top folder, such as C:\, for messages
	// off: "Don't move files to the Recycle Bin" is chosen for the drive,
	// or a policy set by an administrator says so.
	off bool
	// maxBytes is the most the drive's Recycle Bin holds; 0 if unknown.
	maxBytes int64
}

// recycleProblem explains why Windows would delete the item p (described by
// info, from Lstat) permanently instead of moving it to the Recycle Bin, or
// returns "" when nothing says so. Windows would ask about that in a window
// of its own (FOF_WANTNUKEWARNING), outside askclean's confirmation; askclean
// says it here instead and changes nothing, so the person decides in
// askclean, where deleting permanently needs the word "permanently".
func recycleProblem(p string, info fs.FileInfo, s binSettings) string {
	if s.off {
		return fmt.Sprintf("the Recycle Bin is switched off for the drive %s (its Recycle Bin properties say \"Don't move files to the Recycle Bin\", or a policy says so), so Windows would delete %s permanently instead. Nothing was changed", s.drive, p)
	}
	if s.maxBytes > 0 {
		if size, over := sizeOver(p, info, s.maxBytes); over {
			return fmt.Sprintf("%s is too big for the Recycle Bin (it is at least %s, and the Recycle Bin on %s holds at most %s), so Windows would delete it permanently instead. Nothing was changed. To make the Recycle Bin bigger, right-click it, choose Properties and set a custom size",
				p, fsutil.Human(size), s.drive, fsutil.Human(s.maxBytes))
		}
	}
	return ""
}

// sizeOver adds up the sizes of the files in p (or of p itself, for a file)
// and reports whether they come to more than limit, stopping as soon as they
// do. Links, junctions and other special entries are not followed or
// counted, and folders that cannot be read count as empty: only a clear
// "too big" matters here.
func sizeOver(p string, info fs.FileInfo, limit int64) (int64, bool) {
	if !isPlainDir(info) {
		if !info.Mode().IsRegular() {
			return 0, false
		}
		return info.Size(), info.Size() > limit
	}
	var total int64
	var walk func(dir string) bool
	walk = func(dir string) bool {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return false
		}
		for _, e := range entries {
			fi, err := e.Info()
			if err != nil {
				continue
			}
			switch {
			case isPlainDir(fi):
				if walk(filepath.Join(dir, e.Name())) {
					return true
				}
			case fi.Mode().IsRegular():
				total += fi.Size()
				if total > limit {
					return true
				}
			}
		}
		return false
	}
	return total, walk(p)
}

// volumeGUIDName returns the "{...}" part of a volume name such as
// \\?\Volume{26a21bda-a627-11d7-9931-806e6f6e6963}\. The registry keeps
// each drive's Recycle Bin settings under that name.
func volumeGUIDName(vol string) (string, bool) {
	const prefix = `\\?\Volume`
	if len(vol) < len(prefix) || !strings.EqualFold(vol[:len(prefix)], prefix) {
		return "", false
	}
	g := strings.TrimSuffix(vol[len(prefix):], `\`)
	if len(g) != 38 || g[0] != '{' || g[37] != '}' || strings.ContainsAny(g[1:37], `\/{}`) {
		return "", false
	}
	return g, true
}

// splitMultiSZ splits a list Windows returns as NUL-terminated UTF-16
// strings, ended by an empty string.
func splitMultiSZ(b []uint16) []string {
	var out []string
	start := 0
	for i, c := range b {
		if c != 0 {
			continue
		}
		if i == start {
			break // the empty string that ends the list
		}
		out = append(out, string(utf16.Decode(b[start:i])))
		start = i + 1
	}
	return out
}
