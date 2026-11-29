package move

import (
	"archive/tar"
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

// diffs collects mismatches, keeping at most maxMismatches of them.
type diffs struct {
	list  []string
	extra int
}

func (d *diffs) add(format string, args ...any) {
	if len(d.list) < maxMismatches {
		d.list = append(d.list, fmt.Sprintf(format, args...))
		return
	}
	d.extra++
}

func (d *diffs) result() []string {
	out := d.list
	if d.extra > 0 {
		out = append(out, fmt.Sprintf("... and %d more %s", d.extra, plural(int64(d.extra), "difference", "differences")))
	}
	return out
}

// verify runs the comparison for r, reporting progress against total.
func verify(ctx context.Context, r *Result, fn func(done, total int64), total int64) error {
	r.Verified = false
	r.Mismatches = nil
	if r.Source == "" || r.Dest == "" {
		return errors.New("move: Verify needs Result.Source and Result.Dest")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	v := &verifier{
		ctx:  ctx,
		src:  filepath.Clean(r.Source),
		dest: filepath.Clean(r.Dest),
		base: filepath.Base(filepath.Clean(r.Source)),
		prog: newProgress(fn, total),
	}
	var err error
	if r.Archive {
		err = v.archive()
	} else {
		err = v.plain()
	}
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	v.prog.finish()
	r.Mismatches = v.d.result()
	r.Verified = len(r.Mismatches) == 0
	if v.cached > 0 {
		note := fmt.Sprintf("%d %s of the copy could only be read back through the computer's memory, not straight from the drive, "+
			"so a drive that loses data might not be noticed until later", v.cached, plural(v.cached, "file", "files"))
		if !slices.Contains(r.Notes, note) {
			r.Notes = append(r.Notes, note)
		}
	}
	return nil
}

type verifier struct {
	ctx  context.Context
	src  string
	dest string
	base string
	d    diffs
	prog *progress
	done int64 // bytes of source files fully compared
	// cached counts files of the copy that could not be read past the
	// system's memory cache.
	cached int64
	// drive is the source's drive (set for folders).
	drive sameDrive
}

// otherDrive reports (as a mismatch) a source entry that is on another
// drive than the source itself: a drive mounted inside it, which askclean
// never copies.
func (v *verifier) otherDrive(rel, p string, info fs.FileInfo) bool {
	if !v.drive.elsewhere(p, info) {
		return false
	}
	v.d.add("on another drive mounted inside the folder (not copied): %s", v.show(rel))
	return true
}

// show is how a relative path appears in mismatches.
func (v *verifier) show(rel string) string {
	if rel == "" || rel == "." {
		return v.base
	}
	return rel
}

// plain compares the source with a file-by-file copy.
func (v *verifier) plain() error {
	si, err := os.Lstat(v.src)
	if err != nil {
		v.d.add("can't read source: %s (%v)", v.base, err)
		return nil
	}
	if classify(si.Mode()) != kindDir {
		_, err := v.compareEntry(".", v.src, si, v.dest)
		return err
	}
	v.drive = newSameDrive(v.src, si)
	if _, err := os.Lstat(v.dest); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			v.d.add("missing on destination: %s", v.base)
		} else {
			v.d.add("can't read destination: %s (%v)", v.base, err)
		}
		return nil
	}

	// Pass 1: everything in the source must be at the destination.
	err = filepath.WalkDir(v.src, func(p string, d fs.DirEntry, werr error) error {
		if err := v.ctx.Err(); err != nil {
			return err
		}
		rel, _ := filepath.Rel(v.src, p)
		if werr != nil {
			v.d.add("can't read source: %s (%v)", v.show(rel), werr)
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				v.d.add("can't read source: %s (%v)", v.show(rel), err)
			}
			return nil
		}
		if v.otherDrive(rel, p, info) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		skip, err := v.compareEntry(rel, p, info, filepath.Join(v.dest, rel))
		if err != nil {
			return err
		}
		if (skip || classify(info.Mode()) != kindDir) && d.IsDir() {
			return fs.SkipDir
		}
		return nil
	})
	if err != nil {
		return err
	}

	// Pass 2: nothing extra may be at the destination.
	return filepath.WalkDir(v.dest, func(p string, d fs.DirEntry, werr error) error {
		if err := v.ctx.Err(); err != nil {
			return err
		}
		rel, _ := filepath.Rel(v.dest, p)
		if werr != nil {
			v.d.add("can't read destination: %s (%v)", v.show(rel), werr)
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if rel == "." {
			return nil
		}
		if _, err := os.Lstat(filepath.Join(v.src, rel)); err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				return nil // pass 1 already reported the unreadable source
			}
			if !osMetadata(d.Name()) {
				suffix := ""
				if d.IsDir() {
					suffix = string(filepath.Separator)
				}
				v.d.add("extra on destination: %s%s", rel, suffix)
			}
			if d.IsDir() {
				return fs.SkipDir
			}
		}
		return nil
	})
}

// osMetadata reports names that macOS creates by itself on non-Apple
// drives (Finder settings and "._" resource-fork files). They are never
// reported as extra files, because they say nothing about whether the
// source was copied completely.
func osMetadata(name string) bool {
	return name == ".DS_Store" || strings.HasPrefix(name, "._")
}

// compareEntry compares one source entry with its copy at dst. skip says
// the caller should not descend into it (it is missing or not a folder at
// the destination).
func (v *verifier) compareEntry(rel, srcPath string, si fs.FileInfo, dst string) (skip bool, err error) {
	sk := classify(si.Mode())
	switch sk {
	case kindSpecial:
		return true, nil // never copied: holds no data
	case kindIrregular:
		v.d.add("can't be copied (unusual file type): %s", v.show(rel))
		return true, nil
	}
	di, err := os.Lstat(dst)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			suffix := ""
			if sk == kindDir {
				suffix = string(filepath.Separator)
			}
			v.d.add("missing on destination: %s%s", v.show(rel), suffix)
		} else {
			v.d.add("can't read destination: %s (%v)", v.show(rel), err)
		}
		return true, nil
	}
	if dk := classify(di.Mode()); dk != sk {
		v.d.add("type differs: %s (%s in source, %s on destination)", v.show(rel), describeMode(si.Mode()), describeMode(di.Mode()))
		return true, nil
	}
	switch sk {
	case kindSymlink:
		v.compareLinks(rel, srcPath, dst)
	case kindFile:
		if si.Size() != di.Size() {
			v.d.add("size differs: %s (%d bytes in source, %d on destination)", v.show(rel), si.Size(), di.Size())
			v.done += si.Size()
			v.prog.set(v.done)
			return false, nil
		}
		f, err := openFresh(dst, di)
		if err != nil {
			v.d.add("can't read destination: %s (%v)", v.show(rel), err)
			v.done += si.Size()
			v.prog.set(v.done)
			return false, nil
		}
		if !f.direct {
			v.cached++
		}
		c, err := v.compareContent(srcPath, si, f)
		f.Close()
		if err != nil {
			return false, err
		}
		v.reportContent(rel, c, "destination")
	}
	v.compareAttrs(rel, srcPath, sk, "on destination", func() (map[string][]byte, error) {
		list, err := readAttrs(dst, sk)
		return attrMap(list), err
	})
	return false, nil
}

// compareAttrs checks that the copy has every attrData attribute of the
// source entry at srcPath, unchanged. got reads the copy's attributes; it
// is only called when the source has some. where is "on destination" or
// "in archive".
func (v *verifier) compareAttrs(rel, srcPath string, k kind, where string, got func() (map[string][]byte, error)) {
	src, err := readAttrs(srcPath, k)
	if err != nil {
		v.d.add("can't read source: %s (%v)", v.show(rel), err)
		return
	}
	if !hasDataAttr(src) {
		return
	}
	have, err := got()
	if err != nil {
		v.d.add("can't read %s %s: %s (%v)", attrsWord, where, v.show(rel), err)
		return
	}
	missing, differ := attrDiffs(src, have)
	for _, n := range missing {
		v.d.add("%s missing %s: %s (%s)", attrWord, where, v.show(rel), n)
	}
	for _, n := range differ {
		v.d.add("%s differs: %s (%s)", attrWord, v.show(rel), n)
	}
}

// compareLinks compares two symbolic links' targets.
func (v *verifier) compareLinks(rel, srcPath, dst string) {
	st, err := os.Readlink(srcPath)
	if err != nil {
		v.d.add("can't read source: %s (%v)", v.show(rel), err)
		return
	}
	dt, err := os.Readlink(dst)
	if err != nil {
		v.d.add("can't read destination: %s (%v)", v.show(rel), err)
		return
	}
	if st != dt {
		v.d.add("link target differs: %s (%q in source, %q on destination)", v.show(rel), st, dt)
	}
}

// contentResult is the outcome of hashing a source file and its copy.
type contentResult struct {
	srcErr, dstErr error
	same           bool
}

// reportContent records a content comparison's outcome as mismatches. A
// read error on the copy is reported as such, never as a problem with the
// original (compareContent drops the source side's error when it only
// stopped because the copy could not be read).
func (v *verifier) reportContent(rel string, c contentResult, where string) {
	if c.dstErr != nil {
		v.d.add("can't read %s: %s (%v)", where, v.show(rel), c.dstErr)
	}
	if c.srcErr != nil {
		v.d.add("can't read source: %s (%v)", v.show(rel), c.srcErr)
	}
	if c.srcErr == nil && c.dstErr == nil && !c.same {
		v.d.add("content differs: %s", v.show(rel))
	}
}

// hashResult is one side's SHA-256.
type hashResult struct {
	sum []byte
	n   int64
	err error
}

// hashReader hashes r to the end, calling onRead after every chunk.
func hashReader(ctx context.Context, r io.Reader, onRead func(int64)) hashResult {
	bp := bufPool.Get().(*[]byte)
	defer bufPool.Put(bp)
	buf := *bp
	h := sha256.New()
	var n int64
	for {
		if err := ctx.Err(); err != nil {
			return hashResult{n: n, err: err}
		}
		k, err := r.Read(buf)
		if k > 0 {
			h.Write(buf[:k])
			n += int64(k)
			if onRead != nil {
				onRead(int64(k))
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return hashResult{n: n, err: err}
		}
	}
	return hashResult{sum: h.Sum(nil), n: n}
}

// compareContent hashes the source file and dst at the same time (they are
// usually on different drives, so this is close to twice as fast) and
// compares the SHA-256 sums. Progress is reported from this goroutine only.
// The returned error is non-nil only when ctx is cancelled.
func (v *verifier) compareContent(srcPath string, si fs.FileInfo, dst io.Reader) (contentResult, error) {
	ctx, cancel := context.WithCancel(v.ctx)
	defer cancel()

	var srcRead atomic.Int64
	ch := make(chan hashResult, 1)
	go func() {
		f, err := openSource(srcPath, si)
		if err != nil {
			ch <- hashResult{err: err}
			return
		}
		defer f.Close()
		ch <- hashReader(ctx, f, func(k int64) { srcRead.Add(k) })
	}()

	var dstRead int64
	report := func() { v.prog.set(v.done + (srcRead.Load()+dstRead)/2) }
	dr := hashReader(ctx, dst, func(k int64) {
		dstRead += k
		report()
	})
	if dr.err != nil {
		cancel() // no point finishing the source side
	}

	var sr hashResult
	if v.prog.fn == nil {
		sr = <-ch
	} else {
		t := time.NewTicker(progressEvery + time.Millisecond)
	wait:
		for {
			select {
			case sr = <-ch:
				break wait
			case <-t.C:
				report()
			}
		}
		t.Stop()
	}
	if err := v.ctx.Err(); err != nil {
		return contentResult{}, err
	}
	if dr.err != nil && isCtxErr(sr.err) {
		// The source side stopped because of the cancel above; the
		// problem is the copy, and only that may be reported.
		sr.err = nil
	}
	v.done += si.Size()
	v.prog.set(v.done)
	c := contentResult{srcErr: sr.err, dstErr: dr.err}
	if sr.err == nil && dr.err == nil {
		c.same = sr.n == dr.n && bytes.Equal(sr.sum, dr.sum)
	}
	return c, nil
}

// archive compares the source with a .tar made by writeArchive.
func (v *verifier) archive() error {
	si, err := os.Lstat(v.src)
	if err != nil {
		v.d.add("can't read source: %s (%v)", v.base, err)
		return nil
	}
	di, err := os.Lstat(v.dest)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			v.d.add("missing on destination: %s", filepath.Base(v.dest))
		} else {
			v.d.add("can't read destination: %s (%v)", filepath.Base(v.dest), err)
		}
		return nil
	}
	if !di.Mode().IsRegular() {
		v.d.add("type differs: %s (expected an archive file, found a %s)", filepath.Base(v.dest), describeMode(di.Mode()))
		return nil
	}
	f, err := openFresh(v.dest, di)
	if err != nil {
		v.d.add("can't read destination: %s (%v)", filepath.Base(v.dest), err)
		return nil
	}
	defer f.Close()
	if !f.direct {
		v.cached++
	}
	v.drive = newSameDrive(v.src, si)

	tr := tar.NewReader(bufio.NewReaderSize(f, bufSize))
	seen := map[string]kind{} // slash-separated paths relative to the source ("" is the source itself) -> entry kind
	damaged := false
	for {
		if err := v.ctx.Err(); err != nil {
			return err
		}
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			v.d.add("archive is damaged or incomplete: %s (%v)", filepath.Base(v.dest), err)
			damaged = true
			break
		}
		if err := v.archiveEntry(tr, hdr, seen); err != nil {
			if isCtxErr(err) {
				return err
			}
			v.d.add("archive is damaged or incomplete: %s (%v)", filepath.Base(v.dest), err)
			damaged = true
			break
		}
	}
	if damaged {
		return nil // everything after the damage would only repeat it as "missing"
	}

	// Every source entry must have appeared in the archive.
	if classify(si.Mode()) != kindDir {
		if _, ok := seen[""]; !ok && classify(si.Mode()) != kindSpecial && classify(si.Mode()) != kindIrregular {
			v.d.add("missing from archive: %s", v.base)
		}
		return nil
	}
	return filepath.WalkDir(v.src, func(p string, d fs.DirEntry, werr error) error {
		if err := v.ctx.Err(); err != nil {
			return err
		}
		rel, _ := filepath.Rel(v.src, p)
		if rel == "." {
			rel = ""
		}
		if werr != nil {
			v.d.add("can't read source: %s (%v)", v.show(rel), werr)
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				v.d.add("can't read source: %s (%v)", v.show(rel), err)
			}
			return nil
		}
		if v.otherDrive(rel, p, info) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		k := classify(info.Mode())
		switch {
		case k == kindIrregular:
			v.d.add("can't be copied (unusual file type): %s", v.show(rel))
		case k == kindSpecial:
		case !has(seen, filepath.ToSlash(rel)):
			suffix := ""
			if k == kindDir {
				suffix = string(filepath.Separator)
			}
			v.d.add("missing from archive: %s%s", v.show(rel), suffix)
			if k == kindDir {
				return fs.SkipDir
			}
		}
		if k != kindDir && d.IsDir() {
			return fs.SkipDir
		}
		return nil
	})
}

// archiveEntry compares one archive entry with the source. A returned error
// means the archive could not be read further (or ctx was cancelled).
func (v *verifier) archiveEntry(tr *tar.Reader, hdr *tar.Header, seen map[string]kind) error {
	name := strings.TrimSuffix(hdr.Name, "/")
	var rel string
	switch {
	case name == v.base:
		rel = ""
	case strings.HasPrefix(name, v.base+"/"):
		rel = name[len(v.base)+1:]
		if !validArchiveRel(rel) {
			v.d.add("unexpected entry in archive: %q", hdr.Name)
			return nil
		}
	default:
		v.d.add("unexpected entry in archive: %q", hdr.Name)
		return nil
	}
	shown := v.show(filepath.FromSlash(rel))
	if _, dup := seen[rel]; dup {
		v.d.add("appears more than once in the archive: %s", shown)
		return nil
	}
	if rel != "" {
		// askclean writes every folder before what is inside it, so an
		// entry whose folder came earlier as something else (a link, say)
		// was not written by askclean.
		parent := path.Dir(rel)
		if parent == "." {
			parent = ""
		}
		if k, ok := seen[parent]; !ok || k != kindDir {
			v.d.add("unexpected entry in archive (its folder is not in the archive before it): %s", shown)
			return nil
		}
	}

	srcPath := v.src
	if rel != "" {
		srcPath = filepath.Join(v.src, filepath.FromSlash(rel))
	}
	var ak kind
	switch hdr.Typeflag {
	case tar.TypeDir:
		ak = kindDir
	case tar.TypeSymlink:
		ak = kindSymlink
	case tar.TypeReg:
		ak = kindFile
	default:
		seen[rel] = kindIrregular
		v.d.add("unexpected entry type in archive: %s", shown)
		return nil
	}
	seen[rel] = ak
	si, err := os.Lstat(srcPath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			v.d.add("extra in archive (not in source): %s", shown)
		} else {
			v.d.add("can't read source: %s (%v)", shown, err)
		}
		return nil
	}
	sk := classify(si.Mode())
	if sk != ak {
		v.d.add("type differs: %s (%s in source, %s in archive)", shown, describeMode(si.Mode()), describeMode(hdr.FileInfo().Mode()))
		return nil
	}
	v.compareAttrs(filepath.FromSlash(rel), srcPath, sk, "in archive", func() (map[string][]byte, error) {
		return archiveAttrList(hdr.PAXRecords), nil
	})
	if sk == kindDir || sk == kindFile {
		if sp, ap := si.Mode().Perm(), hdr.FileInfo().Mode().Perm(); sp != ap {
			v.d.add("permissions differ: %s (%04o in source, %04o in archive)", shown, uint32(sp), uint32(ap))
		}
	}
	switch sk {
	case kindSymlink:
		st, err := os.Readlink(srcPath)
		if err != nil {
			v.d.add("can't read source: %s (%v)", shown, err)
		} else if st != hdr.Linkname {
			v.d.add("link target differs: %s (%q in source, %q in archive)", shown, st, hdr.Linkname)
		}
	case kindFile:
		if si.Size() != hdr.Size {
			v.d.add("size differs: %s (%d bytes in source, %d in archive)", shown, si.Size(), hdr.Size)
			v.done += si.Size()
			v.prog.set(v.done)
			return nil // tar.Reader skips the rest of this entry by itself
		}
		c, err := v.compareContent(srcPath, si, tr)
		if err != nil {
			return err
		}
		if c.dstErr != nil {
			return c.dstErr // the archive itself could not be read
		}
		v.reportContent(filepath.FromSlash(rel), c, "archive")
	}
	return nil
}

// validArchiveRel reports whether rel, the slash-separated name of an
// archive entry below the source's own entry, is one writeArchive could
// have written: clean, relative, and without "." or ".." parts. Names need
// not be valid UTF-8 (Linux allows any bytes in names, and the archive
// keeps them exactly), so fs.ValidPath is not used.
func validArchiveRel(rel string) bool {
	if rel == "" || strings.HasPrefix(rel, "/") || strings.ContainsRune(rel, 0) {
		return false
	}
	for part := range strings.SplitSeq(rel, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return path.Clean(rel) == rel && filepath.IsLocal(filepath.FromSlash(rel))
}

// has reports whether the archive had an entry at rel.
func has(seen map[string]kind, rel string) bool {
	_, ok := seen[rel]
	return ok
}
