package move

import (
	"archive/tar"
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// tarInfo stops archive/tar from looking up user and group names, which
// is slow without cgo and repeats for every entry when the lookup fails.
// The numeric owner is still stored.
type tarInfo struct{ fs.FileInfo }

func (tarInfo) Uname() (string, error) { return "", nil }
func (tarInfo) Gname() (string, error) { return "", nil }

// tarHeader builds the header for one entry named name inside the archive.
// It uses the PAX format so long and non-ASCII names are stored exactly;
// times are kept to the second so ordinary entries need no extra PAX
// records. Extended attributes are stored as "SCHILY.xattr.<name>" records,
// which GNU tar and bsdtar restore with --xattrs.
func tarHeader(info fs.FileInfo, name, link string, attrs []attr) (*tar.Header, error) {
	hdr, err := tar.FileInfoHeader(tarInfo{info}, link)
	if err != nil {
		return nil, err
	}
	if hdr.PAXRecords, err = paxAttrs(attrs); err != nil {
		return nil, err
	}
	hdr.Name = name
	if hdr.Typeflag == tar.TypeDir {
		hdr.Name += "/"
	}
	hdr.Format = tar.FormatPAX
	hdr.ModTime = info.ModTime().Truncate(time.Second)
	hdr.AccessTime = time.Time{}
	hdr.ChangeTime = time.Time{}
	return hdr, nil
}

// tarName is the archive name of the entry at rel (relative to the source):
// the source's own name, then rel with forward slashes.
func tarName(base, rel string) string {
	if rel == "" || rel == "." {
		return base
	}
	return base + "/" + filepath.ToSlash(rel)
}

// writeArchive packs pl.src into "<name>.tar" at the destination. It writes
// "<name>.tar.<random>.askclean-partial", flushes it and only then renames
// it.
func writeArchive(ctx context.Context, pl *plan, res *Result, prog *progress) (err error) {
	out, err := os.CreateTemp(pl.destDir, stagingPattern(pl.name))
	if err != nil {
		return fmt.Errorf("can't write to the destination folder %s: %w", pl.destDir, err)
	}
	tmp := out.Name()
	closed := false
	defer func() {
		if err != nil {
			if !closed {
				out.Close()
			}
			_ = os.Remove(tmp)
		}
	}()
	noCache(out)

	bw := bufio.NewWriterSize(out, bufSize)
	tw := tar.NewWriter(bw)
	base := filepath.Base(pl.src)
	buf := make([]byte, bufSize)
	var done int64
	onRead := func(k int64) {
		done += k
		prog.set(done)
	}
	drive := newSameDrive(pl.src, pl.srcInfo)

	err = filepath.WalkDir(pl.src, func(p string, d fs.DirEntry, werr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if werr != nil {
			return fmt.Errorf("can't read %s: %w", p, werr)
		}
		var info fs.FileInfo
		var err error
		if p == pl.src {
			info = pl.srcInfo
		} else if info, err = d.Info(); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return fmt.Errorf("can't read %s: %w", p, err)
		}
		rel, err := filepath.Rel(pl.src, p)
		if err != nil {
			return err
		}
		shown := rel
		if rel == "." {
			shown = base
		}
		if drive.elsewhere(p, info) {
			return mountErr(p, pl.src) // mounted since measure looked
		}
		k := classify(info.Mode())
		var attrs []attr
		if k == kindDir || k == kindFile || k == kindSymlink {
			if attrs, err = readAttrs(p, k); err != nil {
				return fmt.Errorf("can't read %s: %w", p, err)
			}
		}
		switch k {
		case kindDir:
			hdr, err := tarHeader(info, tarName(base, rel), "", attrs)
			if err != nil {
				return fmt.Errorf("packing %s: %w", shown, err)
			}
			if err := tw.WriteHeader(hdr); err != nil {
				return entryWriteErr(pl.name, shown, err)
			}
		case kindSymlink:
			t, err := os.Readlink(p)
			if err != nil {
				return fmt.Errorf("can't read link %s: %w", p, err)
			}
			hdr, err := tarHeader(info, tarName(base, rel), t, attrs)
			if err != nil {
				return fmt.Errorf("packing %s: %w", shown, err)
			}
			if err := tw.WriteHeader(hdr); err != nil {
				return entryWriteErr(pl.name, shown, err)
			}
		case kindFile:
			n, err := packFile(ctx, tw, p, info, tarName(base, rel), attrs, buf, onRead)
			if err != nil {
				return entryWriteErr(pl.name, shown, err)
			}
			res.Files++
			res.Bytes += n
		default:
			res.Skipped = append(res.Skipped, skipNote(shown, info.Mode()))
		}
		if k != kindDir && d.IsDir() {
			return fs.SkipDir
		}
		return nil
	})
	if err != nil {
		return err
	}
	if err := tw.Close(); err != nil {
		return writeErr(pl.name, err)
	}
	if err := bw.Flush(); err != nil {
		return writeErr(pl.name, err)
	}
	if err := syncFile(out); err != nil {
		return writeErr(pl.name, err)
	}
	noCache(out)
	closed = true
	if err := out.Close(); err != nil {
		return writeErr(pl.name, err)
	}
	if err := renameFn(tmp, pl.dest); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("%w: %s appeared while copying", ErrDestExists, pl.dest)
		}
		return fmt.Errorf("can't give the archive its final name %s: %w", pl.dest, err)
	}
	syncDir(pl.destDir)
	syncVolume(pl.destDir)
	return nil
}

// entryWriteErr explains an error from writing the entry shown into the
// archive. When the drive refuses a file that big, the archive is what grew
// too big, so the archive is named, not the entry being written.
func entryWriteErr(archive, shown string, err error) error {
	if isTooLarge(err) {
		return writeErr(archive, err)
	}
	return writeErr(shown, err)
}

// packFile writes one regular file into the archive. The size recorded is
// the size of the opened file; if it shrinks while being read, packing
// stops with an error rather than storing a short file.
func packFile(ctx context.Context, tw *tar.Writer, path string, info fs.FileInfo, name string, attrs []attr, buf []byte, onRead func(int64)) (int64, error) {
	in, err := openSource(path, info)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	fi, err := in.Stat()
	if err != nil {
		return 0, err
	}
	hdr, err := tarHeader(fi, name, "", attrs)
	if err != nil {
		return 0, err
	}
	if err := tw.WriteHeader(hdr); err != nil {
		return 0, err
	}
	r := io.LimitReader(&ctxReader{ctx: ctx, r: in, onRead: onRead}, hdr.Size)
	n, err := io.CopyBuffer(writerOnly{tw}, r, buf)
	if err != nil {
		return n, err
	}
	if n != hdr.Size {
		return n, fmt.Errorf("%s got shorter while it was being packed; close any app using it and try again", path)
	}
	return n, nil
}
