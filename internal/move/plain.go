package move

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// copyPlain copies pl.src to pl.dest file by file.
func copyPlain(ctx context.Context, pl *plan, res *Result, prog *progress) error {
	switch pl.kind {
	case kindSymlink:
		return copyTopLink(pl, res)
	case kindFile:
		return copyTopFile(ctx, pl, res, prog)
	}
	return copyTree(ctx, pl, res, prog)
}

// copyTopLink recreates a top-level symbolic link (the link, not its
// target) and its extended attributes. os.Symlink never replaces an
// existing name.
func copyTopLink(pl *plan, res *Result) error {
	target, err := os.Readlink(pl.src)
	if err != nil {
		return fmt.Errorf("can't read link %s: %w", pl.src, err)
	}
	attrs, err := readAttrs(pl.src, kindSymlink)
	if err != nil {
		return fmt.Errorf("can't read %s: %w", pl.src, err)
	}
	if err := os.Symlink(target, pl.dest); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("%w: %s", ErrDestExists, pl.dest)
		}
		return linkErr(filepath.Base(pl.src), err)
	}
	var meta metaResult
	if err := writeAttrs(pl.dest, pl.name, attrs, &meta); err != nil {
		removeOwnLink(pl.dest, target)
		return err
	}
	res.Notes = append(res.Notes, meta.notes()...)
	syncDir(pl.destDir)
	syncVolume(pl.destDir)
	return nil
}

// copyTopFile copies a single file into "<name>.<random>.askclean-partial"
// and renames it to its real name once it is complete and flushed.
func copyTopFile(ctx context.Context, pl *plan, res *Result, prog *progress) (err error) {
	out, err := os.CreateTemp(pl.destDir, stagingPattern(pl.name))
	if err != nil {
		return fmt.Errorf("can't write to the destination folder %s: %w", pl.destDir, err)
	}
	tmp := out.Name()
	defer func() {
		if err != nil {
			_ = os.Remove(tmp)
		}
	}()
	var done int64
	buf := make([]byte, bufSize)
	n, err := copyInto(ctx, out, pl.src, pl.srcInfo, buf, func(k int64) {
		done += k
		prog.set(done)
	})
	if err != nil {
		return writeErr(pl.name, err)
	}
	res.Files, res.Bytes = 1, n
	attrs, err := readAttrs(pl.src, kindFile)
	if err != nil {
		return fmt.Errorf("can't read %s: %w", pl.src, err)
	}
	var meta metaResult
	if err := writeAttrs(tmp, pl.name, attrs, &meta); err != nil {
		return err
	}
	meta.setMeta(tmp, pl.srcInfo)
	if err := renameFn(tmp, pl.dest); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("%w: %s appeared while copying", ErrDestExists, pl.dest)
		}
		return fmt.Errorf("can't give the copy its final name %s: %w", pl.dest, err)
	}
	res.Notes = append(res.Notes, meta.notes()...)
	syncDir(pl.destDir)
	syncVolume(pl.destDir)
	return nil
}

// dirMeta remembers a copied folder whose attributes, permissions and time
// are set once everything inside it exists.
type dirMeta struct {
	path, rel string
	info      fs.FileInfo
	attrs     []attr
}

// linkTodo is a symbolic link to recreate after all files and folders exist
// (so that on Windows, a link to a folder is created as a folder link).
type linkTodo struct {
	path, target, rel string
	attrs             []attr
}

// removeOwnLink removes the link at path that askclean just created, if it
// is still that link.
func removeOwnLink(path, target string) {
	fi, err := os.Lstat(path)
	if err != nil || fi.Mode()&fs.ModeSymlink == 0 {
		return
	}
	if t, err := os.Readlink(path); err == nil && t == target {
		_ = os.Remove(path)
	}
}

// copyTree copies a folder into "<name>.<random>.askclean-partial" and
// renames that to its real name once everything inside is complete.
func copyTree(ctx context.Context, pl *plan, res *Result, prog *progress) (err error) {
	stage, err := os.MkdirTemp(pl.destDir, stagingPattern(pl.name))
	if err != nil {
		return fmt.Errorf("can't write to the destination folder %s: %w", pl.destDir, err)
	}
	renamed := false
	defer func() {
		if err != nil && !renamed {
			removeStaged(stage)
		}
	}()

	var (
		dirs     []dirMeta
		links    []linkTodo
		meta     metaResult
		done     int64
		buf      = make([]byte, bufSize)
		topAttrs []attr
	)
	drive := newSameDrive(pl.src, pl.srcInfo)
	onRead := func(k int64) {
		done += k
		prog.set(done)
	}
	err = filepath.WalkDir(pl.src, func(p string, d fs.DirEntry, werr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if werr != nil {
			return fmt.Errorf("can't read %s: %w", p, werr)
		}
		if p == pl.src {
			// The staging folder stands in for the top folder.
			var aerr error
			if topAttrs, aerr = readAttrs(p, kindDir); aerr != nil {
				return fmt.Errorf("can't read %s: %w", p, aerr)
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil // removed since its folder was listed
			}
			return fmt.Errorf("can't read %s: %w", p, err)
		}
		if drive.elsewhere(p, info) {
			return mountErr(p, pl.src) // mounted since measure looked
		}
		rel, err := filepath.Rel(pl.src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(stage, rel)
		k := classify(info.Mode())
		var attrs []attr
		if k == kindDir || k == kindFile || k == kindSymlink {
			if attrs, err = readAttrs(p, k); err != nil {
				return fmt.Errorf("can't read %s: %w", p, err)
			}
		}
		switch k {
		case kindDir:
			if err := os.Mkdir(target, 0o700); err != nil {
				return createErr(rel, err)
			}
			dirs = append(dirs, dirMeta{target, rel, info, attrs})
		case kindFile:
			out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
			if err != nil {
				return createErr(rel, err)
			}
			n, err := copyInto(ctx, out, p, info, buf, onRead)
			if err != nil {
				return writeErr(rel, err)
			}
			res.Files++
			res.Bytes += n
			if err := writeAttrs(target, rel, attrs, &meta); err != nil {
				return err
			}
			meta.setMeta(target, info)
		case kindSymlink:
			t, err := os.Readlink(p)
			if err != nil {
				return fmt.Errorf("can't read link %s: %w", p, err)
			}
			links = append(links, linkTodo{target, t, rel, attrs})
		default:
			res.Skipped = append(res.Skipped, skipNote(rel, info.Mode()))
		}
		if k != kindDir && d.IsDir() {
			return fs.SkipDir // never enter anything that is not a real folder
		}
		return nil
	})
	if err != nil {
		return err
	}

	for _, l := range links {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := os.Symlink(l.target, l.path); err != nil {
			if errors.Is(err, fs.ErrExist) {
				return createErr(l.rel, err)
			}
			return linkErr(l.rel, err)
		}
		if err := writeAttrs(l.path, l.rel, l.attrs, &meta); err != nil {
			return err
		}
	}

	// Deepest folders first: a parent made read-only must not stop its
	// children from getting their own attributes, permissions and times.
	for i := len(dirs) - 1; i >= 0; i-- {
		if err := writeAttrs(dirs[i].path, dirs[i].rel, dirs[i].attrs, &meta); err != nil {
			return err
		}
		syncDir(dirs[i].path)
		meta.setMeta(dirs[i].path, dirs[i].info)
	}
	if err := writeAttrs(stage, pl.name, topAttrs, &meta); err != nil {
		return err
	}
	syncDir(stage)

	if err := renameFn(stage, pl.dest); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("%w: %s appeared while copying", ErrDestExists, pl.dest)
		}
		return fmt.Errorf("can't give the copy its final name %s: %w", pl.dest, err)
	}
	renamed = true
	// The top folder gets its permissions only now, after the rename, so a
	// read-only source folder cannot block the rename.
	meta.setMeta(pl.dest, pl.srcInfo)
	res.Notes = append(res.Notes, meta.notes()...)
	syncDir(pl.destDir)
	syncVolume(pl.destDir)
	return nil
}

// linkErr explains a failure to create a symbolic link.
func linkErr(rel string, err error) error {
	if isCtxErr(err) || isNoSpace(err) {
		return writeErr(rel, err)
	}
	return fmt.Errorf("can't create the symbolic link %s on the destination (the drive may not support links; archive mode keeps them): %w", rel, err)
}
