// Package scan measures where disk space goes. It only reads: nothing in
// this package changes, moves or deletes anything.
//
//   - Largest lists the biggest things directly inside a folder.
//   - LargeFiles finds the biggest single files anywhere under a folder.
//   - Unknown looks for big folders and files that no askclean rule
//     explained, so the person can look at them and decide.
//
// Every walk here never follows symbolic links (a link counts as its own
// tiny size, never its target's), stays on the filesystem it started on,
// counts a hard-linked file once, and quietly skips folders it cannot read.
// Sizes are allocated bytes (what deleting frees) unless stated otherwise.
package scan

import (
	"container/heap"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/Z4K10-AI/askclean/internal/fsutil"
)

// Entry is one measured file or folder.
type Entry struct {
	Path  string
	IsDir bool
	Size  fsutil.SizeInfo
}

// largestWorkers bounds how many children Largest measures at once.
const largestWorkers = 8

// ctxCheckEvery is how many walked entries pass between cancellation checks.
const ctxCheckEvery = 256

// homeDir finds the home folder. Tests replace it so they never look at the
// real one.
var homeDir = fsutil.Home

// errSymlinkRoot explains why a symbolic link is not scanned.
func errSymlinkRoot(path string) error {
	return fmt.Errorf("%s is a symbolic link; askclean never follows links, so give the folder it points to instead", path)
}

// Largest measures each immediate child of root (files and folders) and
// returns them biggest first. limit <= 0 returns all of them.
//
// Children are measured concurrently (at most 8 at a time). Symbolic links
// are never followed: a link is listed with its own tiny size. Each child is
// measured without crossing into other filesystems mounted inside it. A
// child that is itself another filesystem mounted there (a USB disk, a
// network share, a FUSE mount such as sshfs or rclone) is left out, because
// it takes no space on root's disk and walking it can be very slow. The one
// exception is a root that is the top of a disk ("/", `C:\`), whose children
// are often separate partitions or volumes worth measuring (/home, macOS's
// /System/Volumes/Data); even there, pseudo filesystems with no disk behind
// them (such as /proc, /sys or /dev) are left out. A child that cannot be
// read is still listed, with Size.Errors set.
//
// If root is a file, the result is that one file. If root is a symbolic
// link, Largest returns an error instead of following it.
func Largest(ctx context.Context, root string, limit int) ([]Entry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	root = filepath.Clean(root)
	info, err := os.Lstat(root)
	if err != nil {
		return nil, err
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return nil, errSymlinkRoot(root)
	}
	if !info.IsDir() {
		si, err := fsutil.DirSize(ctx, root, fsutil.SizeOptions{OneFileSystem: true})
		if err != nil {
			return nil, err
		}
		return []Entry{{Path: root, Size: si}}, nil
	}
	ents, err := os.ReadDir(root)
	if err != nil && len(ents) == 0 {
		return nil, err
	}
	rootDev, haveDev := deviceOf(info)

	out := make([]Entry, len(ents))
	keep := make([]bool, len(ents))
	jobs := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < largestWorkers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				p := filepath.Join(root, ents[i].Name())
				out[i], keep[i] = measureChild(ctx, root, p, rootDev, haveDev)
			}
		}()
	}
feed:
	for i := range ents {
		select {
		case jobs <- i:
		case <-ctx.Done():
			break feed
		}
	}
	close(jobs)
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	res := make([]Entry, 0, len(out))
	for i, e := range out {
		if keep[i] {
			res = append(res, e)
		}
	}
	sortEntries(res)
	if limit > 0 && len(res) > limit {
		res = res[:limit]
	}
	return res, nil
}

// measureChild measures one child p of root for Largest. ok is false when
// the child should not be listed (it vanished, it is another filesystem, or
// the scan was cancelled).
func measureChild(ctx context.Context, root, p string, rootDev uint64, haveDev bool) (Entry, bool) {
	if ctx.Err() != nil {
		return Entry{}, false // the remaining children are skipped quickly
	}
	fi, err := os.Lstat(p)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return Entry{}, false
		}
		return Entry{Path: p, Size: fsutil.SizeInfo{Errors: 1}}, true
	}
	isDir := fi.IsDir()
	if isDir && haveDev {
		if dev, ok := deviceOf(fi); ok && dev != rootDev && leaveOutMount(root, p, pseudoFS) {
			return Entry{}, false
		}
	}
	si, err := fsutil.DirSize(ctx, p, fsutil.SizeOptions{OneFileSystem: true})
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, fs.ErrNotExist) {
			return Entry{}, false
		}
		si.Errors++
	}
	return Entry{Path: p, IsDir: isDir, Size: si}, true
}

// leaveOutMount decides about a child p of root that is another filesystem
// mounted there: Largest leaves it out unless root is the top of a disk, and
// always leaves out pseudo filesystems (pseudo is pseudoFS, replaceable in
// tests).
func leaveOutMount(root, p string, pseudo func(string) bool) bool {
	return !isVolumeRoot(root) || pseudo(p)
}

// LargeFiles walks root and returns the regular files whose allocated size
// is at least minSize, biggest first. limit <= 0 returns all of them.
//
// It never follows symbolic links (links are not files, so they are never
// listed), does not enter other filesystems mounted below root, lists a file
// with several hard links once (under the first name found), and quietly
// skips folders it cannot read. Only an unreadable root is an error.
func LargeFiles(ctx context.Context, root string, minSize int64, limit int) ([]Entry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	root = filepath.Clean(root)
	info, err := os.Lstat(root)
	if err != nil {
		return nil, err
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return nil, errSymlinkRoot(root)
	}
	rootDev, haveDev := deviceOf(info)
	seen := map[fileKey]struct{}{}
	top := newTopEntries(limit)
	n := 0

	walkErr := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		n++
		if n%ctxCheckEvery == 0 {
			if cerr := ctx.Err(); cerr != nil {
				return cerr
			}
		}
		if err != nil {
			if p == root {
				return err
			}
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if p != root && haveDev {
				fi, ierr := d.Info()
				if ierr != nil {
					return fs.SkipDir
				}
				if dev, ok := deviceOf(fi); ok && dev != rootDev {
					return fs.SkipDir
				}
			}
			return nil
		}
		// Symlinks, devices, sockets and Windows cloud placeholders are not
		// regular files: they are never listed (and never read).
		if !d.Type().IsRegular() {
			return nil
		}
		fi, ierr := d.Info()
		if ierr != nil || !fi.Mode().IsRegular() {
			return nil
		}
		alloc := allocatedOf(fi)
		if alloc < minSize {
			return nil
		}
		if k, ok := linkKey(fi); ok {
			if _, dup := seen[k]; dup {
				return nil
			}
			seen[k] = struct{}{}
		}
		top.add(Entry{Path: p, Size: fsutil.SizeInfo{Allocated: alloc, Apparent: fi.Size(), Files: 1}})
		return nil
	})
	if cerr := ctx.Err(); cerr != nil {
		return nil, cerr
	}
	if walkErr != nil {
		return nil, walkErr
	}
	return top.sorted(), nil
}

// entryBefore reports whether a sorts before b: biggest allocated size first,
// then biggest length, then path, so results are always in the same order.
func entryBefore(a, b Entry) bool {
	if a.Size.Allocated != b.Size.Allocated {
		return a.Size.Allocated > b.Size.Allocated
	}
	if a.Size.Apparent != b.Size.Apparent {
		return a.Size.Apparent > b.Size.Apparent
	}
	return a.Path < b.Path
}

func compareEntries(a, b Entry) int {
	switch {
	case entryBefore(a, b):
		return -1
	case entryBefore(b, a):
		return 1
	}
	return 0
}

func sortEntries(es []Entry) { slices.SortStableFunc(es, compareEntries) }

// topEntries keeps the best limit entries seen so far (all of them when
// limit <= 0) without holding every candidate in memory.
type topEntries struct {
	limit int
	h     entryHeap
}

func newTopEntries(limit int) *topEntries { return &topEntries{limit: limit} }

func (t *topEntries) add(e Entry) {
	if t.limit <= 0 {
		t.h = append(t.h, e)
		return
	}
	if len(t.h) < t.limit {
		heap.Push(&t.h, e)
		return
	}
	if entryBefore(e, t.h[0]) {
		t.h[0] = e
		heap.Fix(&t.h, 0)
	}
}

func (t *topEntries) sorted() []Entry {
	out := []Entry(t.h)
	if out == nil {
		out = []Entry{}
	}
	sortEntries(out)
	return out
}

// entryHeap is a heap whose top is the entry that sorts last, so it is the
// first to be dropped when a better one arrives.
type entryHeap []Entry

func (h entryHeap) Len() int           { return len(h) }
func (h entryHeap) Less(i, j int) bool { return entryBefore(h[j], h[i]) }
func (h entryHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *entryHeap) Push(x any)        { *h = append(*h, x.(Entry)) }
func (h *entryHeap) Pop() any {
	old := *h
	e := old[len(old)-1]
	*h = old[:len(old)-1]
	return e
}

// caseInsensitive matches fsutil: paths compare case-insensitively on
// Windows and macOS.
func caseInsensitive() bool { return runtime.GOOS == "windows" || runtime.GOOS == "darwin" }

// pathKey turns a path into the form used for set lookups, matching how
// fsutil.SamePath compares paths.
func pathKey(p string) string {
	p = filepath.Clean(p)
	if caseInsensitive() {
		p = strings.ToLower(p)
	}
	return p
}

// isVolumeRoot reports whether p is the top of a volume ("/", `C:\`).
func isVolumeRoot(p string) bool {
	p = filepath.Clean(p)
	return filepath.Dir(p) == p
}

// display shortens a path inside the home folder to "~/...", for progress
// messages.
func display(p, home string) string {
	if home == "" {
		return p
	}
	if fsutil.SamePath(p, home) {
		return "~"
	}
	if fsutil.IsWithin(p, home) {
		if rel, err := filepath.Rel(home, p); err == nil && !strings.HasPrefix(rel, "..") {
			return "~" + string(filepath.Separator) + rel
		}
	}
	return p
}

// syncProgress wraps progress so it is never called by two goroutines at
// once, and so a nil progress is allowed.
func syncProgress(progress func(string)) func(string) {
	if progress == nil {
		return func(string) {}
	}
	var mu sync.Mutex
	return func(s string) {
		mu.Lock()
		defer mu.Unlock()
		progress(s)
	}
}
