package trash

// Mounted filesystems inside an item. A folder can have another drive, disk
// image, network share or bind mount attached somewhere inside it. Deleting
// or trashing such a folder would take that other filesystem's contents
// along, and askclean never measured or showed them (sizes are measured
// without crossing into other filesystems). So such a folder is refused.
//
// This file has no build tag so the path logic is tested on every OS; the
// mount tables themselves are read in mounts_linux.go, mounts_bsd.go and
// mounts_windows.go.

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/Z4K10-AI/askclean/internal/fsutil"
)

// errNoMountTable means this system has no list of mounted filesystems that
// askclean can read. Folders are then checked by walking them instead.
var errNoMountTable = errors.New("the list of mounted drives cannot be read on this system")

// mountPoints returns the folder of every mounted filesystem. It is a
// variable so tests can describe mounts without mounting anything.
var mountPoints = systemMountPoints

// checkMounts refuses the folder p (described by info, from Lstat) when it
// is itself the top folder of a mounted filesystem, or when another
// filesystem is mounted anywhere inside it. Files and links are not
// checked: they cannot hold anything.
func checkMounts(p string, info fs.FileInfo) error {
	if !isPlainDir(info) {
		return nil
	}
	mps, err := mountPoints()
	if err != nil {
		return checkMountsByWalk(p, info)
	}
	for _, m := range mps {
		self, inside := mountRelation(p, m)
		if self {
			return &RefusedError{Path: p, Reason: "it is the top folder of a drive or volume"}
		}
		if inside {
			return mountedInsideError(p, m)
		}
	}
	return nil
}

func mountedInsideError(p, m string) error {
	return &RefusedError{Path: p, Reason: fmt.Sprintf(
		"another drive, disk image or network folder is mounted inside it, at %s. askclean did not measure what is on it and will not delete it; eject or unmount it first", m)}
}

// checkMountsByWalk is used where no mount table can be read: it looks at
// every folder inside p and refuses p if one of them is on a different
// device. (Unlike the mount table it cannot see a bind mount of the same
// filesystem.) Folders it cannot read are passed over: nothing can delete
// inside them either.
func checkMountsByWalk(p string, info fs.FileInfo) error {
	if _, ok := devOfInfo(info); !ok {
		return nil
	}
	dev, err := devOfPath(p)
	if err != nil {
		return err
	}
	var found string
	err = filepath.WalkDir(p, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path == p {
				return err
			}
			return nil
		}
		if path == p || !d.IsDir() {
			return nil
		}
		if sub, err := devOfPath(path); err == nil && sub != dev {
			found = path
			return filepath.SkipAll
		}
		return nil
	})
	if found != "" {
		return mountedInsideError(p, found)
	}
	if err != nil {
		return fmt.Errorf("askclean could not check whether a drive is mounted inside %s: %w", p, err)
	}
	return nil
}

// mountRelation reports whether the mount point m is the folder p itself,
// or is somewhere inside p. Names are compared the way this system does
// (ignoring case on macOS and Windows).
//
// On macOS the Data volume is also reachable as /System/Volumes/Data (for
// example /System/Volumes/Data/Users/me is /Users/me), so both spellings are
// compared.
func mountRelation(p, m string) (self, inside bool) {
	for _, a := range pathAliases(p) {
		for _, b := range pathAliases(m) {
			if fsutil.SamePath(a, b) {
				return true, false
			}
			if fsutil.IsWithin(b, a) {
				inside = true
			}
		}
	}
	return false, inside
}

// darwinDataVolume is where macOS mounts the volume holding /Users and the
// other writable folders.
const darwinDataVolume = "/System/Volumes/Data"

// isDarwinDataVolume reports whether p is the top folder of the macOS Data
// volume. It shares its device number with / and the folders above it, so
// comparing devices cannot tell; the mount table can, and this does too
// when the mount table cannot be read.
func isDarwinDataVolume(p string) bool {
	return runtime.GOOS == "darwin" && fsutil.SamePath(p, darwinDataVolume)
}

// pathAliases returns p and, on macOS, the same place without the
// /System/Volumes/Data prefix.
func pathAliases(p string) []string {
	p = filepath.Clean(p)
	if runtime.GOOS != "darwin" {
		return []string{p}
	}
	return darwinAliases(p)
}

func darwinAliases(p string) []string {
	if len(p) > len(darwinDataVolume) && strings.EqualFold(p[:len(darwinDataVolume)+1], darwinDataVolume+"/") {
		return []string{p, p[len(darwinDataVolume):]}
	}
	return []string{p}
}

// parseMountinfo reads the mount points from a Linux /proc/self/mountinfo
// file. The fifth field of each line is the mount point, with spaces, tabs,
// newlines and backslashes written as octal escapes (\040 and so on).
func parseMountinfo(r io.Reader) ([]string, error) {
	var out []string
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 5 {
			continue
		}
		if m := unescapeOctal(fields[4]); strings.HasPrefix(m, "/") {
			out = append(out, m)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, errors.New("the list of mounted drives is empty")
	}
	return out, nil
}

// unescapeOctal turns the \NNN escapes the kernel writes in mount tables
// back into bytes.
func unescapeOctal(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) && '0' <= s[i+1] && s[i+1] <= '3' && isOctal(s[i+2]) && isOctal(s[i+3]) {
			b.WriteByte((s[i+1]-'0')<<6 | (s[i+2]-'0')<<3 | (s[i+3] - '0'))
			i += 3
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func isOctal(c byte) bool { return '0' <= c && c <= '7' }

// cString returns the text of a NUL-terminated byte array.
func cString(b []byte) string {
	for i, c := range b {
		if c == 0 {
			return string(b[:i])
		}
	}
	return string(b)
}
