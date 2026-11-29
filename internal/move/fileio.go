package move

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"
)

// bufPool holds 1 MiB buffers for hashing.
var bufPool = sync.Pool{New: func() any {
	b := make([]byte, bufSize)
	return &b
}}

// openSource opens a regular file for reading without following a symbolic
// link, and checks it is still the very file that was listed (info), so a
// file swapped for a link or a pipe after listing is never read.
func openSource(path string, info fs.FileInfo) (*os.File, error) {
	f, err := openNoFollow(path)
	if err != nil {
		return nil, err
	}
	if err := checkOpened(f, path, info); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// checkOpened checks that f is a regular file and, if info is not nil, the
// very file info describes.
func checkOpened(f *os.File, path string, info fs.FileInfo) error {
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() || (info != nil && !os.SameFile(info, fi)) {
		return fmt.Errorf("%s changed while askclean was reading it", path)
	}
	return nil
}

// openUncachedFn is a variable so tests can pretend the cache cannot be
// bypassed.
var openUncachedFn = openUncached

// freshFile is a file of the copy opened for verification.
type freshFile struct {
	f *os.File
	r io.Reader
	// direct is true when reads come from the drive itself, not from the
	// copy of the data the system may still hold in memory.
	direct bool
}

func (f *freshFile) Read(p []byte) (int, error) { return f.r.Read(p) }
func (f *freshFile) Close() error               { return f.f.Close() }

// openFresh opens a file of the copy for verification, reading it from the
// drive rather than from memory where the system allows it (openUncached).
// Like openSource, it never follows a link and checks the file is the one
// listed.
func openFresh(path string, info fs.FileInfo) (*freshFile, error) {
	f, direct, err := openUncachedFn(path)
	if err != nil {
		return nil, err
	}
	if err := checkOpened(f, path, info); err != nil {
		f.Close()
		return nil, err
	}
	ff := &freshFile{f: f, r: f, direct: direct}
	if direct && alignedReads {
		ff.r = newAlignedReader(f)
	}
	return ff, nil
}

// copyInto copies the regular file srcPath into out, flushes out to the
// drive and closes it. out is always closed, even on error.
func copyInto(ctx context.Context, out *os.File, srcPath string, info fs.FileInfo, buf []byte, onRead func(int64)) (int64, error) {
	in, err := openSource(srcPath, info)
	if err != nil {
		out.Close()
		return 0, err
	}
	defer in.Close()
	noCache(out)
	n, err := io.CopyBuffer(writerOnly{out}, &ctxReader{ctx: ctx, r: in, onRead: onRead}, buf)
	if err != nil {
		out.Close()
		return n, err
	}
	if err := syncFile(out); err != nil {
		out.Close()
		return n, err
	}
	noCache(out) // after the flush the cached pages are clean and can be dropped
	if err := out.Close(); err != nil {
		return n, err
	}
	return n, nil
}

// metaResult counts metadata the destination did not accept.
type metaResult struct {
	permFails   int64
	timeFails   int64
	markerFails int64 // items whose download marks (attrMarker) were not kept
}

// setMeta gives a copied file or folder the source's modification time and
// permission bits. Failures (common on exFAT and FAT drives) are counted,
// not fatal. It must never be called on a symbolic link: both calls follow
// links.
func (m *metaResult) setMeta(path string, info fs.FileInfo) {
	if err := os.Chtimes(path, time.Time{}, info.ModTime()); err != nil {
		m.timeFails++
	}
	if err := os.Chmod(path, info.Mode().Perm()); err != nil {
		m.permFails++
	}
}

// notes turns the counts into Result.Notes.
func (m *metaResult) notes() []string {
	var out []string
	if m.permFails > 0 {
		out = append(out, fmt.Sprintf("could not keep the permissions of %d %s (the destination drive may not store them)",
			m.permFails, plural(m.permFails, "item", "items")))
	}
	if m.timeFails > 0 {
		out = append(out, fmt.Sprintf("could not keep the modification time of %d %s",
			m.timeFails, plural(m.timeFails, "item", "items")))
	}
	if m.markerFails > 0 {
		out = append(out, fmt.Sprintf("could not keep the note of where %d %s downloaded from (the destination drive can't store it; the files themselves are complete)",
			m.markerFails, plural(m.markerFails, "item was", "items were")))
	}
	return out
}

// removeStaged deletes a partial copy this package created. Folders inside
// it may already have their final, read-only permissions, so they are made
// writable first. It never follows symbolic links.
func removeStaged(path string) {
	if runtime.GOOS != "windows" {
		// WalkDir calls us for a folder before listing it, so each folder
		// is made readable and writable before it is entered.
		_ = filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				_ = os.Chmod(p, 0o700)
			}
			return nil
		})
	}
	_ = os.RemoveAll(path)
}

// syncDir flushes a folder's list of names to the drive (best effort; not
// possible on Windows).
func syncDir(path string) {
	if runtime.GOOS == "windows" {
		return
	}
	f, err := os.Open(path)
	if err != nil {
		return
	}
	_ = syncFile(f)
	f.Close()
}

// renameCheck is the portable fallback for renameNoReplace: it refuses if
// the target exists, then renames. A target appearing in between is
// possible but very unlikely, since names under construction are random.
func renameCheck(from, to string) error {
	if _, err := os.Lstat(to); err == nil {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: fs.ErrExist}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
	}
	return os.Rename(from, to)
}

// writeErr explains an error from writing rel at the destination.
func writeErr(rel string, err error) error {
	switch {
	case isCtxErr(err):
		return err
	case isNoSpace(err):
		return fmt.Errorf("%w: the drive ran out of space while copying %s", ErrNotEnoughSpace, rel)
	case isTooLarge(err):
		return fmt.Errorf("copying %s: the destination drive's format can't hold a file this big "+
			"(FAT32 drives stop at 4 GB; exFAT or NTFS drives don't have this limit): %w", rel, err)
	}
	return fmt.Errorf("copying %s: %w", rel, err)
}

// createErr explains an error from creating rel at the destination.
// NeedsArchive already detects names that differ only in upper and lower
// case, so this is what is left: names a drive treats as equal for other
// reasons (an accented letter written in two different ways, say), or an
// item that appeared in the copy while askclean was writing it.
func createErr(rel string, err error) error {
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("can't create %s on the destination: the drive treats it as the same name as another item in that folder "+
			"(it may ignore upper/lower case or accents); rename one of the two and try again: %w", rel, err)
	}
	return writeErr(rel, err)
}
