// Package fsutil has the small filesystem helpers every other package uses:
// folder sizes, free space, human-readable sizes and path checks.
package fsutil

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

// SizeInfo is the result of measuring a file or folder.
type SizeInfo struct {
	Allocated int64 // bytes actually used on disk (what deleting frees); hard links counted once
	Apparent  int64 // sum of file lengths (what copying needs)
	Files     int64
	Dirs      int64
	Errors    int64 // entries that could not be read (permission denied etc.)
}

// SizeOptions tune DirSize.
type SizeOptions struct {
	// OneFileSystem: do not descend into folders on a different volume
	// (unix only; ignored on Windows).
	OneFileSystem bool
}

// DirSize measures path (a file or a folder). It never follows symbolic
// links (a link counts as its own tiny size, not its target), counts every
// hard-linked file once, and keeps going past unreadable entries (counted in
// Errors). It returns ctx.Err() if cancelled.
func DirSize(ctx context.Context, path string, opt SizeOptions) (SizeInfo, error) {
	var si SizeInfo
	root, err := os.Lstat(path)
	if err != nil {
		return si, err
	}
	seen := map[fileID]struct{}{}
	rootDev, _ := deviceOf(root)
	count := func(info fs.FileInfo) {
		if info.Mode().IsRegular() {
			if id, ok := idOf(info); ok {
				if _, dup := seen[id]; dup {
					return // another name of a file already counted
				}
				seen[id] = struct{}{}
			}
			si.Files++
			si.Apparent += info.Size()
		}
		si.Allocated += allocated(info)
	}
	if !root.IsDir() {
		count(root)
		return si, nil
	}
	n := 0
	err = filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		n++
		if n%2048 == 0 {
			if cerr := ctx.Err(); cerr != nil {
				return cerr
			}
		}
		if err != nil {
			si.Errors++
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			si.Errors++
			return nil
		}
		if d.IsDir() {
			if opt.OneFileSystem && p != path {
				if dev, ok := deviceOf(info); ok && dev != rootDev {
					return fs.SkipDir
				}
			}
			si.Dirs++
			si.Allocated += allocated(info)
			return nil
		}
		count(info) // symlinks are never followed: WalkDir reports them as entries
		return nil
	})
	if err != nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
		return si, err
	}
	return si, nil
}

// Allocated is the space one entry takes on this disk, counted the way
// DirSize counts it: the allocated blocks on Unix; on Windows the file's
// length, or 0 for folders and for cloud files whose data is not on this
// computer (OneDrive "online-only" files). Symbolic links are not followed.
func Allocated(info fs.FileInfo) int64 { return allocated(info) }

// DiskSpace describes one volume.
type DiskSpace struct {
	Total int64 // size of the volume
	Free  int64 // space available to the current user
}

// Used is Total - Free.
func (d DiskSpace) Used() int64 { return d.Total - d.Free }

// FreeSpace reports the volume that holds path.
func FreeSpace(path string) (DiskSpace, error) { return freeSpace(path) }

// Human formats bytes with decimal units, the way macOS Finder and most
// drive makers do: 1 GB = 1,000,000,000 bytes. Examples: "0 B", "999 B",
// "1.5 kB", "3.3 GB", "12 GB".
func Human(n int64) string {
	if n < 0 {
		return "-" + Human(-n)
	}
	const unit = 1000
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	units := []string{"kB", "MB", "GB", "TB", "PB", "EB"}
	v := float64(n)
	i := -1
	for v >= unit && i < len(units)-1 {
		v /= unit
		i++
	}
	if v >= 100 {
		return fmt.Sprintf("%.0f %s", v, units[i])
	}
	if v >= 10 {
		s := fmt.Sprintf("%.1f", v)
		s = strings.TrimSuffix(s, ".0")
		return s + " " + units[i]
	}
	return fmt.Sprintf("%.1f %s", v, units[i])
}

var winEnv = regexp.MustCompile(`%([A-Za-z_][A-Za-z0-9_()]*)%`)

// Expand turns "~", "~/x", "$HOME/x", "${XDG_CACHE_HOME}/x" and "%LOCALAPPDATA%\x"
// into an absolute, cleaned path. Unset variables expand to "" — callers
// should check Expand's result is absolute before using it.
func Expand(p string) string {
	if p == "" {
		return ""
	}
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if h, err := os.UserHomeDir(); err == nil {
			p = h + p[1:]
		}
	}
	p = winEnv.ReplaceAllStringFunc(p, func(m string) string { return os.Getenv(m[1 : len(m)-1]) })
	p = os.ExpandEnv(p)
	return filepath.Clean(p)
}

// caseInsensitive reports whether paths on this OS compare case-insensitively
// by default (Windows NTFS, macOS APFS default).
func caseInsensitive() bool { return runtime.GOOS == "windows" || runtime.GOOS == "darwin" }

// SamePath reports whether a and b name the same location (after cleaning,
// case-insensitive on Windows and macOS). It does not resolve symlinks.
func SamePath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if caseInsensitive() {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// IsWithin reports whether child is parent itself or somewhere inside it.
func IsWithin(child, parent string) bool {
	c, p := filepath.Clean(child), filepath.Clean(parent)
	if caseInsensitive() {
		c, p = strings.ToLower(c), strings.ToLower(p)
	}
	if c == p {
		return true
	}
	if !strings.HasSuffix(p, string(filepath.Separator)) {
		p += string(filepath.Separator)
	}
	return strings.HasPrefix(c, p)
}

// Exists reports whether path exists (without following a final symlink).
func Exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// Home returns the current user's home folder, or "" if unknown.
func Home() string {
	h, _ := os.UserHomeDir()
	return h
}

// OpenInFileManager shows path in Finder / Explorer / the Linux file manager.
func OpenInFileManager(path string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", "-R", path)
	case "windows":
		cmd = exec.Command("explorer", "/select,", path)
	default:
		dir := path
		if fi, err := os.Stat(path); err == nil && !fi.IsDir() {
			dir = filepath.Dir(path)
		}
		cmd = exec.Command("xdg-open", dir)
	}
	return cmd.Start()
}
