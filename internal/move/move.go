// Package move copies a file or folder to another drive and proves the copy
// is complete, so the person can then decide whether to delete the original.
//
// Moving is always three separate steps, and this package only does the
// first two:
//
//  1. Copy: write everything at the destination under a temporary name
//     ending in ".askclean-partial", flush it to the drive, and only then give
//     it its real name. Nothing that already exists at the destination is
//     ever overwritten.
//  2. Verify: read both sides back from the drives and compare every file's
//     size and SHA-256 hash, every link target and every folder, and look for
//     anything extra at the destination.
//  3. Delete the original. The caller (the UI) does this, and only after the
//     person agrees and only when Result.Verified is true.
//
// This package never deletes, renames or changes the source. The only things
// it ever removes are things it created itself: a partial copy when copying
// fails or is cancelled, and the small probe folder NeedsArchive makes.
//
// Some drive formats (exFAT, FAT32, NTFS on macOS) cannot store symbolic
// links or Unix permissions, some cannot store extended attributes, and
// some treat "a.txt" and "A.txt" as the same name. NeedsArchive detects
// that, and Copy with Options.Archive packs everything into one .tar file
// that keeps them.
package move

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Z4K10-AI/askclean/internal/fsutil"
)

// Phase names a pass of Copy, for Options.OnPhase.
type Phase string

const (
	// PhaseCopy is the first pass: writing the copy.
	PhaseCopy Phase = "copy"
	// PhaseVerify is the second pass: reading both sides back and comparing.
	PhaseVerify Phase = "verify"
)

// Options tune Copy.
type Options struct {
	// Archive packs the source into one "<name>.tar" file at the
	// destination instead of copying it file by file. Use it when
	// NeedsArchive says the destination cannot store links or permissions.
	Archive bool

	// Progress, if set, is called with the bytes of file content handled so
	// far and the total. It runs twice: once while copying and then again
	// from zero while verifying (OnPhase says which pass is running). It is
	// always called from the goroutine that called Copy, a few times per
	// second at most, and once more at the end of each pass.
	Progress func(done, total int64)

	// OnPhase, if set, is called when each pass starts: PhaseCopy, then
	// PhaseVerify.
	OnPhase func(Phase)
}

// Result describes a finished (or failed) copy.
type Result struct {
	// Source is the absolute path of what was copied.
	Source string
	// Dest is where the finished copy is: destDir/<name of source>, or
	// destDir/<name of source>.tar in archive mode. It is "" when Copy failed
	// before a finished copy existed (any partial copy was removed).
	Dest string
	// Archive is true when Dest is a .tar archive.
	Archive bool
	// Files is the number of regular files copied (hard links are copied
	// as separate files).
	Files int64
	// Bytes is the total length of the regular files copied. In archive
	// mode it is the content stored, not the size of the .tar file.
	Bytes int64
	// Verified is true only when verification compared everything and
	// found zero differences. Only then may the original be offered for
	// deletion.
	Verified bool
	// Mismatches lists every difference verification found, in plain words,
	// for example "content differs: photos/a.jpg". Paths are relative to the
	// source. Empty when Verified is true.
	Mismatches []string
	// Skipped lists entries that were not copied, with what they are, for
	// example "run/app.sock (socket)". Sockets, named pipes and device files
	// hold no data and do not affect Verified. Entries of an unusual type
	// (such as Windows junctions or cloud placeholder files) cannot be copied
	// safely; verification reports them as mismatches, so Verified is false.
	Skipped []string
	// Notes are non-fatal remarks: permissions, modification times or
	// "downloaded from" marks the destination drive did not keep,
	// unfinished copies an interrupted askclean run left in the
	// destination folder, or that the copy could only be read back
	// through the computer's memory rather than straight from the drive.
	Notes []string
}

var (
	// ErrDestExists means something with the destination name already
	// exists. askclean never overwrites anything.
	ErrDestExists = errors.New("the destination already exists (askclean never overwrites anything)")
	// ErrNotEnoughSpace means the destination drive does not have room for
	// the copy.
	ErrNotEnoughSpace = errors.New("not enough free space on the destination drive")
	// ErrOverlap means the destination folder is inside the source, or the
	// source is inside the destination.
	ErrOverlap = errors.New("the source and the destination overlap")
	// ErrMountInside means another drive or volume (a network share, a USB
	// drive, a disk image) is mounted somewhere inside the source. askclean
	// never copies, and so never offers to delete, another drive's contents
	// along with a folder.
	ErrMountInside = errors.New("another drive is mounted inside it")
)

const (
	// bufSize is the copy and hash buffer size.
	bufSize = 1 << 20
	// partialSuffix marks anything this package is still writing.
	partialSuffix = ".askclean-partial"
	// probePrefix names the temporary folder NeedsArchive creates.
	probePrefix = ".askclean-probe-"
	// freeSlack is the fixed extra space required on top of the copy.
	freeSlack = 10 << 20
	// defaultBlock is the allocation unit assumed when the destination's is
	// unknown. It is also the smallest one assumed: drives that report less
	// (ZFS on FreeBSD says 512 bytes) still take about 4 KiB per file.
	// maxBlock is the biggest a drive may report (exFAT's largest cluster).
	defaultBlock = 4096
	maxBlock     = 32 << 20
	// perEntryMeta estimates the space each entry of a plain copy costs
	// beyond its blocks (names in folders, file records).
	perEntryMeta = 1024
	// attrBlockExtra is added to an entry's attributes before rounding them
	// up to whole blocks: on drives without native support (FAT, exFAT)
	// macOS keeps them in a separate "._" file.
	attrBlockExtra = 4096
	// perEntryArchive estimates the space each archive entry costs beyond
	// its content (tar headers and padding).
	perEntryArchive = 1536
)

// These are variables so tests can replace them.
var (
	freeSpace     = fsutil.FreeSpace
	blockSizeFn   = blockSize
	devOfFn       = devOf
	mountIDFn     = mountID
	renameFn      = renameNoReplace
	progressEvery = 100 * time.Millisecond
	maxMismatches = 1000
)

// Copy copies src (a file, folder or symbolic link) into the existing folder
// destDir, then verifies the copy by reading both sides back. It never
// deletes or changes src.
//
// The copy is named after src (or "<name>.tar" with opt.Archive). Copy
// refuses, before writing anything, when that name already exists
// (ErrDestExists), when destDir is inside src or the other way round
// (ErrOverlap), when another drive is mounted somewhere inside src
// (ErrMountInside; on Linux also a folder mounted there a second time, a
// "bind mount"), when destDir lacks about 5% + 10 MB more free space than
// the copy takes there (ErrNotEnoughSpace; every file is rounded up to the
// drive's allocation unit, which on exFAT drives is often 128 kB), or when
// something in src cannot be read. Symbolic links are copied as links and
// never followed. Extended attributes (Finder tags, resource forks; named
// data streams on Windows) are copied and verified too.
//
// Result.Notes also mentions unfinished copies an interrupted askclean run
// left in destDir (see Leftovers).
//
// While copying, everything is written under a name ending in
// ".askclean-partial" and renamed only when complete. If copying fails or
// ctx is cancelled, that partial copy is removed and Result.Dest is "".
//
// Copy returns a nil error once a finished copy exists and verification ran
// to the end, even if verification found differences: check
// Result.Verified and Result.Mismatches. If verification itself is
// cancelled, Copy returns ctx's error with Result.Dest set (the finished but
// unverified copy is left in place) and Verified false.
func Copy(ctx context.Context, src, destDir string, opt Options) (Result, error) {
	res := Result{Archive: opt.Archive}
	if err := ctx.Err(); err != nil {
		return res, err
	}
	pl, err := prepare(ctx, src, destDir, opt.Archive)
	if err != nil {
		return res, err
	}
	res.Source = pl.src
	res.Notes = append(res.Notes, pl.notes...)

	if opt.OnPhase != nil {
		opt.OnPhase(PhaseCopy)
	}
	prog := newProgress(opt.Progress, pl.t.bytes)
	if opt.Archive {
		err = writeArchive(ctx, pl, &res, prog)
	} else {
		err = copyPlain(ctx, pl, &res, prog)
	}
	if err != nil {
		// The partial copy is gone, so nothing was copied after all.
		res.Files, res.Bytes, res.Skipped = 0, 0, nil
		return res, err
	}
	prog.finish()
	res.Dest = pl.dest

	if opt.OnPhase != nil {
		opt.OnPhase(PhaseVerify)
	}
	if err := verify(ctx, &res, opt.Progress, res.Bytes); err != nil {
		return res, err
	}
	return res, nil
}

// Verify re-reads the source and the copy described by r and compares them.
// It sets r.Mismatches (cleared first) and r.Verified, and never changes
// anything on disk.
//
// For a plain copy it walks the source and checks that every folder exists
// at r.Dest, every file has the same size and SHA-256 hash (the copy is read
// back from the drive, bypassing the memory cache where the OS allows it),
// every symbolic link has the same target, and that nothing extra is at
// r.Dest. For an archive it reads every entry of the .tar and compares it
// with the source (type, size, permissions, SHA-256, link target), and
// checks every source entry appears exactly once.
//
// Anything that stops a comparison (an unreadable file, a missing copy, a
// damaged archive) is a mismatch, not an error. The error is non-nil only
// for bad arguments or when ctx is cancelled; r.Verified is then false.
func Verify(ctx context.Context, r *Result) error {
	return VerifyProgress(ctx, r, nil)
}

// VerifyProgress is Verify with a progress callback, called like
// Options.Progress.
func VerifyProgress(ctx context.Context, r *Result, progress func(done, total int64)) error {
	if r == nil {
		return errors.New("move: Verify needs a Result")
	}
	var total int64
	if progress != nil && r.Source != "" {
		if info, err := os.Lstat(r.Source); err == nil {
			t, _ := measure(ctx, r.Source, info, 0)
			total = t.bytes
		}
	}
	return verify(ctx, r, progress, total)
}

// Leftovers lists partial copies and probe folders that an interrupted
// askclean run (a crash or power cut) may have left directly inside destDir.
// It only lists them; removing them is up to the person.
func Leftovers(destDir string) ([]string, error) {
	ents, err := os.ReadDir(destDir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range ents {
		n := e.Name()
		if strings.HasSuffix(n, partialSuffix) || strings.HasPrefix(n, probePrefix) {
			out = append(out, filepath.Join(destDir, n))
		}
	}
	return out, nil
}

// plan is everything Copy checked and measured before writing.
type plan struct {
	src     string // absolute, cleaned source path
	srcInfo fs.FileInfo
	kind    kind
	destDir string // absolute, cleaned destination folder
	name    string // name of the copy inside destDir
	dest    string // destDir/name
	t       tally
	notes   []string
}

// prepare checks everything that can be checked before writing.
func prepare(ctx context.Context, src, destDir string, archive bool) (*plan, error) {
	if src == "" || destDir == "" {
		return nil, errors.New("move: source and destination folder are required")
	}
	var err error
	pl := &plan{}
	if pl.src, err = filepath.Abs(src); err != nil {
		return nil, err
	}
	if pl.destDir, err = filepath.Abs(destDir); err != nil {
		return nil, err
	}
	if filepath.Dir(pl.src) == pl.src {
		return nil, fmt.Errorf("can't move %s: it is the top folder of a drive", pl.src)
	}
	base := filepath.Base(pl.src)

	if pl.srcInfo, err = os.Lstat(pl.src); err != nil {
		return nil, fmt.Errorf("can't read %s: %w", pl.src, err)
	}
	pl.kind = classify(pl.srcInfo.Mode())
	switch pl.kind {
	case kindDir, kindFile, kindSymlink:
	default:
		return nil, fmt.Errorf("can't move %s: it is a %s, not a file, folder or link", pl.src, describeMode(pl.srcInfo.Mode()))
	}

	di, err := os.Stat(pl.destDir)
	if err != nil {
		return nil, fmt.Errorf("can't use destination folder %s: %w", pl.destDir, err)
	}
	if !di.IsDir() {
		return nil, fmt.Errorf("the destination %s is not a folder", pl.destDir)
	}

	// Compare real locations so a symlinked destination folder pointing
	// into the source is caught too. The source itself is not resolved: a
	// top-level link is copied as a link.
	srcParent, err := filepath.EvalSymlinks(filepath.Dir(pl.src))
	if err != nil {
		return nil, fmt.Errorf("can't read %s: %w", filepath.Dir(pl.src), err)
	}
	srcReal := filepath.Join(srcParent, base)
	destReal, err := filepath.EvalSymlinks(pl.destDir)
	if err != nil {
		return nil, fmt.Errorf("can't use destination folder %s: %w", pl.destDir, err)
	}
	if pl.kind == kindDir && fsutil.IsWithin(destReal, srcReal) {
		return nil, fmt.Errorf("%w: the destination folder %s is inside %s", ErrOverlap, pl.destDir, pl.src)
	}

	pl.name = base
	if archive {
		pl.name += ".tar"
	}
	pl.dest = filepath.Join(pl.destDir, pl.name)
	if fsutil.IsWithin(srcReal, filepath.Join(destReal, pl.name)) {
		return nil, fmt.Errorf("%w: %s is inside the destination %s", ErrOverlap, pl.src, pl.dest)
	}
	if _, err := os.Lstat(pl.dest); err == nil {
		return nil, fmt.Errorf("%w: %s", ErrDestExists, pl.dest)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("can't check %s: %w", pl.dest, err)
	}

	bs := blockSizeFn(pl.destDir)
	if bs < defaultBlock || bs > maxBlock {
		bs = defaultBlock
	}
	if pl.t, err = measure(ctx, pl.src, pl.srcInfo, bs); err != nil {
		return nil, err
	}
	if archive && pl.t.archiveAttrs > maxArchiveAttrs {
		return nil, fmt.Errorf("can't pack %s into an archive: %w", pl.t.archiveAttrsPath, errArchiveAttrsTooBig)
	}

	var need int64
	if archive {
		need = pl.t.bytes + pl.t.bytes/20 + freeSlack + pl.t.entries*perEntryArchive + pl.t.archiveAttrsTotal
	} else {
		need = pl.t.alloc + pl.t.alloc/20 + freeSlack + pl.t.entries*perEntryMeta
	}
	left, _ := Leftovers(pl.destDir)
	if ds, err := freeSpace(pl.destDir); err != nil {
		pl.notes = append(pl.notes, fmt.Sprintf("could not check the free space on the destination drive (%v)", err))
	} else if ds.Free < need {
		msg := fmt.Sprintf("the copy needs about %s, but only %s is free on the drive holding %s",
			fsutil.Human(need), fsutil.Human(ds.Free), pl.destDir)
		if !archive && bs >= 64<<10 && pl.t.files > 0 {
			msg += fmt.Sprintf(" (that drive stores files in blocks of %s, so even a tiny file takes %s there)",
				fsutil.Human(bs), fsutil.Human(bs))
		}
		if len(left) > 0 {
			msg += "; " + leftoverHint(left)
		}
		return nil, fmt.Errorf("%w: %s", ErrNotEnoughSpace, msg)
	}
	if len(left) > 0 {
		pl.notes = append(pl.notes, leftoverHint(left))
	}
	return pl, nil
}

// leftoverHint tells the person about unfinished copies (from Leftovers)
// in the destination folder.
func leftoverHint(left []string) string {
	shown := left
	if len(shown) > 3 {
		shown = shown[:3]
	}
	s := fmt.Sprintf("the destination folder holds %s left by an askclean run that was stopped or crashed: %s",
		plural(int64(len(left)), "an unfinished copy", "unfinished copies"), strings.Join(shown, ", "))
	if len(left) > len(shown) {
		s += fmt.Sprintf(" and %d more", len(left)-len(shown))
	}
	return s + ". " + plural(int64(len(left)), "It is", "They are") + " incomplete and take up space; if no other askclean is running, you can delete " +
		plural(int64(len(left)), "it", "them")
}

// mountErr explains why a folder with another drive mounted inside it is
// not moved.
func mountErr(p, root string) error {
	return fmt.Errorf("%w: %s is on a different drive or volume, mounted inside %s. askclean only moves what is on one drive; "+
		"unmount it first, or move the other things in that folder one by one", ErrMountInside, p, root)
}

// tally is what measure found.
type tally struct {
	files   int64 // regular files
	bytes   int64 // their total length
	entries int64 // everything, folders and links included
	// alloc is the space a plain copy takes on a drive whose allocation
	// unit is the block size given to measure: every file rounded up to
	// whole blocks, every folder and link one block, and the attributes of
	// an entry in blocks of their own.
	alloc int64
	// archiveAttrsTotal is the archive space all attributes take;
	// archiveAttrs is the most one entry needs, for archiveAttrsPath.
	archiveAttrsTotal int64
	archiveAttrs      int64
	archiveAttrsPath  string
}

// add counts one entry at p.
func (t *tally) add(p string, fi fs.FileInfo, bs int64) error {
	k := classify(fi.Mode())
	t.entries++
	switch k {
	case kindFile:
		t.files++
		t.bytes += fi.Size()
		t.alloc += roundUp(fi.Size(), bs)
	case kindDir, kindSymlink:
		t.alloc += bs
	default:
		return nil
	}
	list, err := readAttrs(p, k)
	if err != nil {
		return fmt.Errorf("can't read %s: %w", p, err)
	}
	if len(list) > 0 {
		t.alloc += roundUp(attrsSize(list)+attrBlockExtra, bs)
		a := archiveAttrsSize(list)
		t.archiveAttrsTotal += a + perEntryArchive
		if a > t.archiveAttrs {
			t.archiveAttrs, t.archiveAttrsPath = a, p
		}
	}
	return nil
}

// roundUp rounds n up to a whole number of blocks of bs bytes.
func roundUp(n, bs int64) int64 {
	if n <= 0 {
		return 0
	}
	return (n + bs - 1) / bs * bs
}

// measure counts the regular files, their total length and all entries
// under root, and the space a copy takes on a drive with blocks of bs bytes
// (0 means the usual 4 KiB), without following links. Hard links are
// counted every time, because they are copied every time. Any entry or
// extended attribute that cannot be read is an error, and so is a folder
// inside root that is on another drive (ErrMountInside), so a move never
// starts on a folder it cannot copy completely, or that holds another
// drive's contents.
func measure(ctx context.Context, root string, info fs.FileInfo, bs int64) (t tally, err error) {
	if bs <= 0 {
		bs = defaultBlock
	}
	if classify(info.Mode()) != kindDir {
		return t, t.add(root, info, bs)
	}
	drive := newSameDrive(root, info)
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, werr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if werr != nil {
			return fmt.Errorf("can't read %s: %w", p, werr)
		}
		fi, err := d.Info()
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil // vanished since the folder was listed
			}
			return fmt.Errorf("can't read %s: %w", p, err)
		}
		if drive.elsewhere(p, fi) {
			return mountErr(p, root)
		}
		if err := t.add(p, fi, bs); err != nil {
			return err
		}
		if classify(fi.Mode()) != kindDir && d.IsDir() {
			return fs.SkipDir
		}
		return nil
	})
	return t, err
}

// kind is what an entry is, as far as copying is concerned.
type kind int

const (
	kindIrregular kind = iota // unusual: cannot be copied safely
	kindDir
	kindFile
	kindSymlink
	kindSpecial // socket, named pipe or device: holds no data, skipped
)

// classify sorts a mode into a kind. Windows mount points, junctions and
// other unusual reparse points carry ModeIrregular and are never treated as
// folders, so they are never followed.
func classify(m fs.FileMode) kind {
	switch {
	case m&fs.ModeSymlink != 0:
		return kindSymlink
	case m&fs.ModeIrregular != 0:
		return kindIrregular
	case m.IsDir():
		return kindDir
	case m.IsRegular():
		return kindFile
	case m&(fs.ModeNamedPipe|fs.ModeSocket|fs.ModeDevice|fs.ModeCharDevice) != 0:
		return kindSpecial
	}
	return kindIrregular
}

// describeMode names an entry's type in plain words.
func describeMode(m fs.FileMode) string {
	switch {
	case m&fs.ModeSymlink != 0:
		return "symbolic link"
	case m&fs.ModeIrregular != 0:
		return "unusual file type"
	case m.IsDir():
		return "folder"
	case m.IsRegular():
		return "file"
	case m&fs.ModeSocket != 0:
		return "socket"
	case m&fs.ModeNamedPipe != 0:
		return "named pipe"
	case m&fs.ModeDevice != 0:
		return "device file"
	}
	return "unusual file type"
}

// skipNote is the Result.Skipped text for an entry that is not copied.
func skipNote(rel string, m fs.FileMode) string {
	if classify(m) == kindIrregular {
		return rel + " (unusual file type; not copied)"
	}
	return rel + " (" + describeMode(m) + ")"
}

// stagingPattern is the os.MkdirTemp / os.CreateTemp pattern for a partial
// copy of name: "<name>.<random>.askclean-partial", with name shortened so
// the result stays within the usual 255-byte limit for one name.
func stagingPattern(name string) string {
	const maxPrefix = 200
	if len(name) > maxPrefix {
		cut := maxPrefix
		for cut > 0 && !utf8.RuneStart(name[cut]) {
			cut--
		}
		name = name[:cut]
	}
	return name + ".*" + partialSuffix
}

// progress throttles Options.Progress calls.
type progress struct {
	fn       func(done, total int64)
	total    int64
	last     time.Time
	lastDone int64
	emitted  bool
}

// newProgress starts a pass and reports (0, total) right away.
func newProgress(fn func(done, total int64), total int64) *progress {
	p := &progress{fn: fn, total: total}
	if fn != nil {
		p.emit(0)
	}
	return p
}

// set reports done bytes if enough time has passed since the last report.
func (p *progress) set(done int64) {
	if p.fn == nil {
		return
	}
	if done > p.total {
		p.total = done
	}
	if p.emitted && done == p.lastDone {
		return
	}
	if !p.emitted || done == p.total || time.Since(p.last) >= progressEvery {
		p.emit(done)
	}
}

// finish reports the pass as complete.
func (p *progress) finish() {
	if p.fn == nil || (p.emitted && p.lastDone == p.total) {
		return
	}
	p.emit(p.total)
}

func (p *progress) emit(done int64) {
	p.last = time.Now()
	p.lastDone = done
	p.emitted = true
	p.fn(done, p.total)
}

// ctxReader stops reading once ctx is cancelled and reports bytes read.
type ctxReader struct {
	ctx    context.Context
	r      io.Reader
	onRead func(n int64)
}

func (c *ctxReader) Read(b []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := c.r.Read(b)
	if n > 0 && c.onRead != nil {
		c.onRead(int64(n))
	}
	return n, err
}

// writerOnly hides io.ReaderFrom so io.CopyBuffer uses our buffer.
type writerOnly struct{ io.Writer }

// plural picks the singular or plural word for n.
func plural(n int64, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// isCtxErr reports whether err is a context cancellation or deadline.
func isCtxErr(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}
