// Package dupes finds files with identical content, so the person can
// delete the extra copies. It only reads: nothing here changes, moves or
// deletes anything.
//
// Find works in stages so that most files are read as little as possible:
//
//  1. Walk the folders and group the files by length.
//  2. For lengths shared by two or more files, hash the first and the last
//     64 KiB of each.
//  3. For files that still match, hash the whole content with SHA-256
//     (at most 4 files are read at once).
//
// Only files whose full SHA-256 match are reported.
//
// The walk never follows symbolic links, stays on the filesystem each root
// is on, quietly skips folders it cannot read, and does not look inside
// folders where deleting a single file would break something or makes no
// sense (unless the folder is itself one of the roots given):
//
//   - app and library bundles (.app, .photoslibrary, .framework ...);
//   - hidden folders (names starting with "."), where apps and tools keep
//     their own data: .git, .cache, .config, .local/share ...;
//   - apps' own data: ~/Library on macOS, AppData on Windows, ~/snap, iPhone
//     and iPad backups (MobileSync), and installed packages (node_modules,
//     site-packages);
//   - every Trash: ~/.Trash, .Trashes, the freedesktop Trash
//     (~/.local/share/Trash, $XDG_DATA_HOME/Trash, .Trash-<uid>) and the
//     Recycle Bin. Files in a Trash are never compared, even when a Trash is
//     given as a root (that is an error): they are already deleted, and
//     emptying the Trash would destroy a copy that was kept there.
//
// Files whose content is only in the cloud (iCloud "Optimize Mac Storage",
// OneDrive online-only files) are never read, because reading them would
// download them.
//
// Known limitation: on macOS (APFS), copies made with Finder's Duplicate
// command or `cp -c` are clones that share their space on disk until one of
// them is changed. They look like duplicates here, but deleting one frees
// little or no space. Ordinary file information does not show whether two
// files are clones, so askclean cannot tell them apart from real copies.
package dupes

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/Z4K10-AI/askclean/internal/core"
	"github.com/Z4K10-AI/askclean/internal/fsutil"
)

// DefaultMinSize is the smallest file Find looks at when Options.MinSize is
// 0 or less: 1 MB. Smaller duplicates rarely free meaningful space.
const DefaultMinSize int64 = 1_000_000

const (
	edgeSize      = 64 << 10 // bytes hashed at each end in stage 2
	hashWorkers   = 4        // files read at once
	readBufSize   = 1 << 20
	ctxCheckEvery = 256 // walked entries between cancellation checks
)

// Group is a set of files with identical content.
type Group struct {
	Size int64  // length of each file in bytes
	Hash string // SHA-256 of the content, in hex
	// Paths has at least two entries, the best copy to keep first (see
	// comparePaths), so Paths[0] is the natural one to keep.
	Paths []string
}

// Wasted is the space taken by the extra copies: Size times (copies - 1).
func (g Group) Wasted() int64 {
	if len(g.Paths) < 2 {
		return 0
	}
	return g.Size * int64(len(g.Paths)-1)
}

// Options tune Find.
type Options struct {
	// MinSize: files smaller than this are ignored. 0 or less means
	// DefaultMinSize. Empty files are always ignored.
	MinSize int64
	// Progress, if not nil, receives short status messages. It is only ever
	// called from the goroutine that called Find.
	Progress func(string)
}

// Find looks for files with identical content under roots (folders, or
// single files). Files that are the same file under several names (hard
// links) or that are reached twice through overlapping roots are counted
// once. Groups are sorted by Wasted, biggest first.
//
// A root that does not exist, cannot be read, is a symbolic link, or is in
// a Trash is an error. Files that cannot be read, or that change while being
// read, are left out. Find returns ctx.Err() if it is cancelled.
//
// In each group the copy that is best kept comes first: a copy in a
// cloud-synced folder or an app's media library (deleting it there would
// delete it from the cloud or break the app) before an ordinary one, and an
// ordinary one before a copy in Downloads, on the Desktop or named like a
// copy ("x (1).jpg", "Copy of x", "x copy"); then the shortest path, then
// alphabetical.
func Find(ctx context.Context, roots []string, opt Options) ([]Group, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(roots) == 0 {
		return nil, errors.New("dupes: no folders to look in")
	}
	minSize := opt.MinSize
	if minSize <= 0 {
		minSize = DefaultMinSize
	}
	say := opt.Progress
	if say == nil {
		say = func(string) {}
	}

	c := &collector{ctx: ctx, min: minSize, byPath: map[string]int{}, byLink: map[fileKey]int{}}
	for _, r := range roots {
		if r == "" {
			return nil, errors.New("dupes: empty folder name")
		}
		root := filepath.Clean(r)
		if abs, err := filepath.Abs(root); err == nil {
			root = abs
		}
		say("looking for files in " + r)
		if err := c.walkRoot(root); err != nil {
			if cerr := ctx.Err(); cerr != nil {
				return nil, cerr
			}
			return nil, fmt.Errorf("dupes: %w", err)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	// Stage 1: same length.
	cands := sameSize(c.files)
	if len(cands) == 0 {
		say(fmt.Sprintf("no duplicates among %d files", len(c.files)))
		return []Group{}, nil
	}
	say(fmt.Sprintf("%d of %d files have the same size as another; comparing their beginnings and ends", len(cands), len(c.files)))

	// Stage 2: same first and last 64 KiB (small files are hashed whole).
	err := hashAll(ctx, cands, false, func(done, total int) {
		if step(done, total) {
			say(fmt.Sprintf("compared beginnings and ends of %d of %d files", done, total))
		}
	})
	if err != nil {
		return nil, err
	}
	cands = sameEdges(cands)

	// Stage 3: same full SHA-256.
	var need []*file
	var bytes int64
	for _, f := range cands {
		if !f.hasFull {
			need = append(need, f)
			bytes += f.size
		}
	}
	if len(need) > 0 {
		say(fmt.Sprintf("checking the whole content of %d files (%s)", len(need), fsutil.Human(bytes)))
		err := hashAll(ctx, need, true, func(done, total int) {
			if step(done, total) {
				say(fmt.Sprintf("checked %d of %d files", done, total))
			}
		})
		if err != nil {
			return nil, err
		}
	}

	groups := buildGroups(cands)
	var wasted int64
	for _, g := range groups {
		wasted += g.Wasted()
	}
	sets := "sets"
	if len(groups) == 1 {
		sets = "set"
	}
	say(fmt.Sprintf("found %d %s of identical files; the extra copies use %s", len(groups), sets, fsutil.Human(wasted)))
	return groups, nil
}

// step decides when a hashing stage reports progress: about every 5%.
func step(done, total int) bool {
	every := max(total/20, 1)
	return done == total || done%every == 0
}

// file is one candidate.
type file struct {
	path string
	size int64
	info fs.FileInfo // from the walk (not following links)

	// Set by hashing. ok is false when the file could not be read or
	// changed; such files are dropped.
	ok      bool
	edge    [sha256.Size]byte
	full    [sha256.Size]byte
	hasFull bool
	opened  fs.FileInfo // the opened file, for spotting other names of it
}

// collector gathers the files to compare.
type collector struct {
	ctx    context.Context
	min    int64
	files  []*file
	byPath map[string]int  // pathKey -> index, so a path is listed once
	byLink map[fileKey]int // hard-linked file -> index
	n      int
}

func (c *collector) walkRoot(root string) error {
	info, err := os.Lstat(root)
	if err != nil {
		return err
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return fmt.Errorf("%s is a symbolic link; askclean never follows links, so give the folder it points to instead", root)
	}
	if inTrash(root) {
		return fmt.Errorf("%s is in the Trash, so its files are not compared; emptying the Trash frees their space", root)
	}
	if !info.IsDir() {
		c.add(root, info)
		return nil
	}
	rootDev, haveDev := deviceOf(info)
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		c.n++
		if c.n%ctxCheckEvery == 0 {
			if cerr := c.ctx.Err(); cerr != nil {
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
			if p == root {
				return nil
			}
			if skipDir(p, d.Name()) {
				return fs.SkipDir
			}
			if haveDev {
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
		// Symlinks, devices and Windows cloud placeholders are never read.
		if !d.Type().IsRegular() {
			return nil
		}
		fi, ierr := d.Info()
		if ierr != nil {
			return nil
		}
		c.add(p, fi)
		return nil
	})
}

// add records one file, unless it is too small, already listed, or another
// name for a file already listed.
func (c *collector) add(p string, info fs.FileInfo) {
	if !info.Mode().IsRegular() {
		return
	}
	size := info.Size()
	if size <= 0 || size < c.min || cloudOnly(info) {
		return
	}
	key := pathKey(p)
	if _, dup := c.byPath[key]; dup {
		return
	}
	if k, ok := linkKey(info); ok {
		if i, dup := c.byLink[k]; dup {
			// The same file under another name: not a copy. Keep the name
			// that sorts first so the result does not depend on walk order.
			if pathBefore(p, c.files[i].path) {
				c.files[i].path, c.files[i].info = p, info
			}
			c.byPath[key] = i
			return
		}
		c.byLink[k] = len(c.files)
	}
	c.byPath[key] = len(c.files)
	c.files = append(c.files, &file{path: p, size: size, info: info})
}

// skipNames are folders whose insides are never offered for deletion
// (lowercase). Hidden folders, such as .git or .Trash, are skipped anyway.
var skipNames = map[string]bool{
	"system volume information": true,
	// apps' own data: Windows' AppData, iPhone and iPad backups
	"appdata": true, "mobilesync": true,
	// installed packages: deleting one file breaks the package
	"node_modules": true, "bower_components": true, "site-packages": true,
}

// skipExts are bundles: folders that apps treat as one document or program.
var skipExts = map[string]bool{
	".app": true, ".photoslibrary": true, ".photolibrary": true, ".aplibrary": true,
	".migratedphotolibrary": true, ".imovielibrary": true, ".fcpbundle": true,
	".tvlibrary": true, ".musiclibrary": true, ".lrdata": true, ".logicx": true,
	".band": true, ".framework": true, ".bundle": true, ".plugin": true,
	".kext": true, ".xcarchive": true, ".vmwarevm": true, ".pvm": true,
	".utm": true, ".sparsebundle": true,
}

// homeDir finds the home folder. Tests replace it so they never depend on
// the real one.
var homeDir = fsutil.Home

// getenv reads environment variables. Tests replace it.
var getenv = os.Getenv

// skipDir reports whether the walk must not look inside the folder at path,
// whose name is name. Roots are never passed here.
func skipDir(path, name string) bool {
	if strings.HasPrefix(name, ".") {
		return true // hidden: apps' and tools' own data, .git, .Trash, .Trash-1000 ...
	}
	lower := strings.ToLower(name)
	if skipNames[lower] || skipExts[filepath.Ext(lower)] || isTrashDir(path, name) {
		return true
	}
	switch lower {
	case "library": // ~/Library on macOS (and /Library): every app's own data
		parent := filepath.Dir(path)
		return isHomeFolder(parent) || filepath.Dir(parent) == parent
	case "snap": // ~/snap on Linux: the data of Snap apps
		return isHomeFolder(filepath.Dir(path))
	}
	return false
}

// isHomeFolder reports whether dir is the home folder, or looks like
// someone's home folder (/Users/<name>, /home/<name>, C:\Users\<name>).
func isHomeFolder(dir string) bool {
	if h := homeDir(); h != "" && fsutil.SamePath(dir, h) {
		return true
	}
	parent := filepath.Base(filepath.Dir(dir))
	return strings.EqualFold(parent, "Users") || parent == "home"
}

// trashUIDRe matches the freedesktop Trash at the top of a drive:
// .Trash-<user id>.
var trashUIDRe = regexp.MustCompile(`^\.(?i:trash)-\d+$`)

// isTrashDir reports whether the folder at path, named name, is a Trash.
func isTrashDir(path, name string) bool {
	switch strings.ToLower(name) {
	case ".trash", ".trashes", "$recycle.bin":
		return true
	case "recycler", "recycled": // the Recycle Bin of Windows XP and 98, at the top of a drive
		parent := filepath.Dir(path)
		return filepath.Dir(parent) == parent
	}
	if strings.HasPrefix(name, ".") && trashUIDRe.MatchString(name) {
		return true
	}
	if !strings.EqualFold(name, "Trash") {
		return false
	}
	// The freedesktop Trash in the home folder: $XDG_DATA_HOME/Trash, by
	// default ~/.local/share/Trash.
	parent := filepath.Dir(path)
	if strings.EqualFold(filepath.Base(parent), "share") && strings.EqualFold(filepath.Base(filepath.Dir(parent)), ".local") {
		return true
	}
	if x := getenv("XDG_DATA_HOME"); x != "" && filepath.IsAbs(x) && fsutil.SamePath(parent, x) {
		return true
	}
	return false
}

// inTrash reports whether p is a Trash or inside one.
func inTrash(p string) bool {
	for q := filepath.Clean(p); ; q = filepath.Dir(q) {
		if isTrashDir(q, filepath.Base(q)) {
			return true
		}
		if filepath.Dir(q) == q {
			return false
		}
	}
}

// sameSize keeps the files whose length is shared with another file.
func sameSize(files []*file) []*file {
	count := map[int64]int{}
	for _, f := range files {
		count[f.size]++
	}
	var out []*file
	for _, f := range files {
		if count[f.size] > 1 {
			out = append(out, f)
		}
	}
	return out
}

// sameEdges keeps the readable files whose length and edge hash are shared
// with another file.
func sameEdges(files []*file) []*file {
	type key struct {
		size int64
		edge [sha256.Size]byte
	}
	count := map[key]int{}
	for _, f := range files {
		if f.ok {
			count[key{f.size, f.edge}]++
		}
	}
	var out []*file
	for _, f := range files {
		if f.ok && count[key{f.size, f.edge}] > 1 {
			out = append(out, f)
		}
	}
	return out
}

// buildGroups makes the final groups from files with a full hash.
func buildGroups(files []*file) []Group {
	type key struct {
		size int64
		full [sha256.Size]byte
	}
	byKey := map[key][]*file{}
	var order []key
	for _, f := range files {
		if !f.ok || !f.hasFull {
			continue
		}
		k := key{f.size, f.full}
		if _, seen := byKey[k]; !seen {
			order = append(order, k)
		}
		byKey[k] = append(byKey[k], f)
	}
	groups := []Group{}
	for _, k := range order {
		list := byKey[k]
		slices.SortFunc(list, func(a, b *file) int { return comparePaths(a.path, b.path) })
		// Names of the same file (hard links on Windows) count once.
		var uniq []*file
		for _, f := range list {
			if !slices.ContainsFunc(uniq, func(u *file) bool { return os.SameFile(u.opened, f.opened) }) {
				uniq = append(uniq, f)
			}
		}
		if len(uniq) < 2 {
			continue
		}
		g := Group{Size: k.size, Hash: hex.EncodeToString(k.full[:])}
		for _, f := range uniq {
			g.Paths = append(g.Paths, f.path)
		}
		groups = append(groups, g)
	}
	slices.SortFunc(groups, func(a, b Group) int {
		if c := cmp.Compare(b.Wasted(), a.Wasted()); c != 0 {
			return c
		}
		if c := cmp.Compare(b.Size, a.Size); c != 0 {
			return c
		}
		return comparePaths(a.Paths[0], b.Paths[0])
	})
	return groups
}

// hashAll hashes files with a bounded number of workers. full selects the
// whole-content hash; otherwise the first and last 64 KiB are hashed (or the
// whole file, when it is no longer than that). report is called from this
// goroutine after each file.
func hashAll(ctx context.Context, files []*file, full bool, report func(done, total int)) error {
	jobs := make(chan *file)
	finished := make(chan struct{})
	var wg sync.WaitGroup
	for range hashWorkers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			buf := make([]byte, readBufSize)
			for f := range jobs {
				hashOne(ctx, f, full, buf)
				finished <- struct{}{}
			}
		}()
	}
	go func() {
		defer close(jobs)
		for _, f := range files {
			select {
			case jobs <- f:
			case <-ctx.Done():
				return
			}
		}
	}()
	go func() {
		wg.Wait()
		close(finished)
	}()
	done := 0
	for range finished {
		done++
		report(done, len(files))
	}
	return ctx.Err()
}

// hashOne fills in f's edge or full hash. The file must still be the one the
// walk found (same file, same length, still a regular file); otherwise, or
// on any read error, f.ok is false.
func hashOne(ctx context.Context, f *file, full bool, buf []byte) {
	f.ok = false
	if li, err := os.Lstat(f.path); err != nil || !li.Mode().IsRegular() {
		return // gone, or replaced by a link since the walk: never followed
	}
	fh, err := os.Open(f.path)
	if err != nil {
		return
	}
	defer fh.Close()
	st, err := fh.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() != f.size || !sameAsWalked(f.info, st) {
		return // replaced or changed since the walk
	}
	h := sha256.New()
	if !full && f.size > 2*edgeSize {
		if copyN(ctx, h, io.NewSectionReader(fh, 0, edgeSize), edgeSize, buf) != nil {
			return
		}
		if copyN(ctx, h, io.NewSectionReader(fh, f.size-edgeSize, edgeSize), edgeSize, buf) != nil {
			return
		}
		copy(f.edge[:], h.Sum(nil))
		f.ok = true
		return
	}
	if copyN(ctx, h, fh, f.size, buf) != nil {
		return
	}
	after, err := fh.Stat()
	if err != nil || after.Size() != f.size || !after.ModTime().Equal(st.ModTime()) {
		return // written to while it was read
	}
	copy(f.full[:], h.Sum(nil))
	f.hasFull = true
	f.opened = st
	if !full {
		f.edge = f.full
	}
	f.ok = true
}

// copyN copies exactly n bytes from src to dst, checking ctx between reads.
func copyN(ctx context.Context, dst io.Writer, src io.Reader, n int64, buf []byte) error {
	for n > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		chunk := buf
		if int64(len(chunk)) > n {
			chunk = chunk[:n]
		}
		m, err := io.ReadFull(src, chunk)
		if m > 0 {
			_, _ = dst.Write(chunk[:m]) // hash.Hash never fails
			n -= int64(m)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// pathBefore reports whether a is a better copy to keep than b (see
// comparePaths).
func pathBefore(a, b string) bool { return comparePaths(a, b) < 0 }

// comparePaths orders the copies of a file, the best one to keep first: by
// keepRank, then shorter paths first, then alphabetical.
func comparePaths(a, b string) int {
	if c := cmp.Compare(keepRank(a), keepRank(b)); c != 0 {
		return c
	}
	if c := cmp.Compare(len(a), len(b)); c != 0 {
		return c
	}
	return strings.Compare(a, b)
}

// keepRank says how good a place p is to keep a copy: 0 when an app or a
// cloud service expects the file there (deleting it would break the app's
// library or delete it from the cloud), 2 when p looks like an extra copy
// (in Downloads, on the Desktop, or named like a copy), and 1 otherwise.
func keepRank(p string) int {
	if _, ok := placeOf(p); ok {
		return 0
	}
	if looksLikeExtra(p) {
		return 2
	}
	return 1
}

// copyNameRe matches file names (without extension) that copying gives:
// "x (1)", "x(2)", "Copy of x", "x copy", "x copy 2", "x - Copy". A year in
// brackets, as in "Holiday (2024)", is not a copy's name.
var copyNameRe = regexp.MustCompile(`(?i)(^copy of |[ _-]copy( \d+)?$|\(\d{1,2}\)$)`)

// looksLikeExtra reports whether p is in a folder where copies pile up
// (Downloads, Desktop), or has a name that copying gives.
func looksLikeExtra(p string) bool {
	dir := filepath.Dir(filepath.Clean(p))
	for q := dir; ; q = filepath.Dir(q) {
		switch strings.ToLower(filepath.Base(q)) {
		case "downloads", "desktop":
			return true
		}
		if filepath.Dir(q) == q {
			break
		}
	}
	name := filepath.Base(p)
	return copyNameRe.MatchString(strings.TrimSuffix(name, filepath.Ext(name)))
}

// placeOf finds a folder above p whose files an app or a cloud service
// manages in place: a cloud-synced folder or an app's media library. It
// returns a sentence for the person.
func placeOf(p string) (string, bool) {
	for q := filepath.Dir(filepath.Clean(p)); ; q = filepath.Dir(q) {
		lower := strings.ToLower(filepath.Base(q))
		if s := syncService(lower); s != "" {
			return "It is in " + s + ", so deleting it also deletes it from " + s + " online and on your other devices.", true
		}
		if strings.HasSuffix(lower, "media.localized") || lower == "itunes media" || lower == "itunes music" {
			return "It is part of an app's media library (such as the Music or TV app's), which expects it in this place.", true
		}
		if filepath.Dir(q) == q {
			return "", false
		}
	}
}

// syncService names the cloud service whose synced folder is called lower
// (a lowercase folder name), or "".
func syncService(lower string) string {
	switch {
	case strings.HasPrefix(lower, "dropbox"):
		return "Dropbox"
	case strings.HasPrefix(lower, "onedrive"):
		return "OneDrive"
	case strings.HasPrefix(lower, "googledrive") || lower == "google drive":
		return "Google Drive"
	case lower == "icloud drive" || lower == "iclouddrive" || lower == "mobile documents":
		return "iCloud Drive"
	case strings.HasPrefix(lower, "creative cloud files"):
		return "Adobe Creative Cloud"
	case lower == "box" || lower == "box sync" || strings.HasPrefix(lower, "box-"):
		return "Box"
	case lower == "nextcloud":
		return "Nextcloud"
	case lower == "owncloud":
		return "ownCloud"
	case lower == "pcloud drive":
		return "pCloud"
	}
	return ""
}

// Caution returns a sentence to show next to a copy whose deletion has
// consequences beyond freeing space, or "" for an ordinary file:
//
//   - it is in a cloud-synced folder or an app's media library (such copies
//     are sorted first in a group, so they are the ones suggested to keep);
//   - it is inside a folder that the walk only enters when it is given as a
//     root (an app's own data such as ~/Library, a hidden folder, a bundle,
//     installed packages), where an app may need the file in its place.
func Caution(path string) string {
	if s, ok := placeOf(path); ok {
		return s
	}
	dir, bundle, ok := appDataOf(path)
	switch {
	case !ok:
		return ""
	case bundle:
		return "It is inside " + dir + ", which apps treat as one thing (an app, a library or a project), so deleting a file in it can break it."
	}
	return "It is inside " + dir + ", where an app or tool keeps its own data, so deleting it can break that app or tool."
}

// appDataOf finds the outermost folder above p, below the home folder it is
// in (if any), that the walk does not look into unless it is given as a root
// (see skipDir), and returns its name and whether it is a bundle.
func appDataOf(p string) (name string, bundle, ok bool) {
	for q := filepath.Dir(filepath.Clean(p)); filepath.Dir(q) != q && !isHomeFolder(q); q = filepath.Dir(q) {
		base := filepath.Base(q)
		if skipDir(q, base) {
			name, bundle, ok = base, skipExts[filepath.Ext(strings.ToLower(base))], true
		}
	}
	return name, bundle, ok
}

// pathKey is the form used to spot the same path given twice, matching how
// fsutil.SamePath compares paths (case-insensitive on Windows and macOS).
func pathKey(p string) string {
	p = filepath.Clean(p)
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		p = strings.ToLower(p)
	}
	return p
}

// ToItems turns groups into checklist items, one per group. Each item's
// Paths are the extra copies (every path but Paths[0], which is kept), and
// its Size is the space those copies take.
func ToItems(groups []Group) []core.Item {
	items := make([]core.Item, 0, len(groups))
	for _, g := range groups {
		if len(g.Paths) < 2 {
			continue
		}
		keep := g.Paths[0]
		name := filepath.Base(keep)
		extra := slices.Clone(g.Paths[1:])
		it := core.Item{
			Key:         "dup|" + g.Hash,
			Title:       fmt.Sprintf("%s (%d copies)", name, len(g.Paths)),
			Paths:       extra,
			Size:        g.Wasted(),
			Files:       int64(len(extra)),
			Category:    core.CatDuplicate,
			Risk:        core.RiskCaution,
			Regenerates: core.RegenNo,
			Recommend:   core.RecReview,
			What:        fmt.Sprintf("Identical copies of %s (checked byte for byte with SHA-256).", name),
			Effect:      fmt.Sprintf("The copy at %s is kept.", keep),
			Reason:      "The same content stays in the kept copy, but an app or project may expect a file in its exact place, so check where each copy is before deleting.",
		}
		if runtime.GOOS == "darwin" {
			it.Advice = "Copies made with Finder's Duplicate command may already share space on disk, so deleting them can free less than shown."
		}
		items = append(items, it)
	}
	return items
}
