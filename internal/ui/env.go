// Package ui is askclean's terminal interface: the guided review, the
// read-only scan report, the duplicate finder, moving to another drive,
// the protected list and the rules catalog.
//
// Everything that could change the person's files goes through the Actions
// interface, and everything that reads the disk goes through Scanners, so
// the whole flow can be tested on a fake home folder with scripted answers.
// Nothing is ever acted on unless the person marked it, saw the exact list
// of actions and typed the confirmation word.
package ui

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/Z4K10-AI/askclean/internal/core"
	"github.com/Z4K10-AI/askclean/internal/dupes"
	"github.com/Z4K10-AI/askclean/internal/fsutil"
	"github.com/Z4K10-AI/askclean/internal/move"
	"github.com/Z4K10-AI/askclean/internal/protect"
	"github.com/Z4K10-AI/askclean/internal/rules"
	"github.com/Z4K10-AI/askclean/internal/scan"
	"github.com/Z4K10-AI/askclean/internal/trash"
)

// ErrInterrupted is returned when the person pressed Ctrl+C. Whatever was
// already done has been reported; nothing else was changed.
var ErrInterrupted = errors.New("interrupted")

// UsageError is a mistake in how askclean was called (exit code 2).
type UsageError struct{ Msg string }

func (e *UsageError) Error() string { return e.Msg }

// Actions are the only operations that change files. Each is called only
// after the person approved that exact action.
type Actions interface {
	// Trash moves path to the Trash / Recycle Bin and says where it went.
	Trash(path string) (where string, err error)
	// Remove deletes path permanently.
	Remove(path string) error
	// NeedsArchive checks whether destDir's drive can store src as plain
	// files. It may create (and remove) a small probe folder in destDir.
	NeedsArchive(src, destDir string) (bool, string)
	// Copy copies src into destDir and verifies the copy. It never deletes src.
	Copy(ctx context.Context, src, destDir string, opt move.Options) (move.Result, error)
	// PutBack moves an item from the Trash (where) back to original. It
	// never replaces anything.
	PutBack(where, original string) error
}

// Scanners are the read-only finders.
type Scanners struct {
	Detect  func(ctx context.Context, opt rules.Options) ([]core.Item, error)
	Unknown func(ctx context.Context, roots []string, known []core.Item, minSize int64, progress func(string)) ([]core.Item, error)
	Largest func(ctx context.Context, root string, limit int) ([]scan.Entry, error)
	Dupes   func(ctx context.Context, roots []string, opt dupes.Options) ([]dupes.Group, error)
	DirSize func(ctx context.Context, path string, opt fsutil.SizeOptions) (fsutil.SizeInfo, error)
	// Apps lists big apps not opened for a long time (nil: none).
	Apps func(ctx context.Context, minSize int64) ([]core.Item, error)
	// Types adds up the files under a folder by kind (nil: not shown).
	Types func(ctx context.Context, root string) ([]scan.TypeTotal, error)
}

// Protector decides what may never be deleted or moved (see package protect).
type Protector interface {
	Check(path string) (blocked bool, reason string)
	Apply(items []core.Item) []core.Item
	Problems() []string
}

// Env is everything the commands need from the outside world.
type Env struct {
	Term *Term
	In   *Input

	Home      string // the person's home folder
	ConfigDir string // <UserConfigDir>/askclean; "" = nowhere to save
	GOOS      string

	// LoadProtect loads the protected list (built-ins plus the person's).
	LoadProtect func() (Protector, error)
	// ProtectFile is where the person's protected list is kept.
	ProtectFile string

	Actions Actions
	Scan    Scanners

	FreeSpace  func(path string) (fsutil.DiskSpace, error)
	SameVolume func(a, b string) (bool, error)
	Open       func(path string) error // show in the file manager (read-only)
	HowToEmpty func() string
	Now        func() time.Time
	// SpaceAreas lists the places outside the home folder that `askclean
	// scan` measures for its "where the used space goes" part (nil: none).
	SpaceAreas func() []SpaceArea
	// VolumeParts lists the volumes sharing the disk with path (macOS; nil:
	// none).
	VolumeParts func(ctx context.Context, path string) ([]fsutil.VolumePart, error)
}

// Options are the command-line options shared by the commands.
type Options struct {
	DryRun    bool     // show what would happen; change nothing
	Permanent bool     // delete for good instead of using the Trash
	MinSize   int64    // 0 = defaults (rules 50 MB, unknown 1 GB, dupes 1 MB)
	Paths     []string // extra folders to look in (projects and unknown)
	Depth     int      // project search depth; 0 = default, < 0 = off
}

// systemActions are the real operations.
type systemActions struct{}

func (systemActions) Trash(p string) (string, error) { return trash.MoveToTrash(p) }
func (systemActions) Remove(p string) error          { return trash.Remove(p) }
func (systemActions) PutBack(where, original string) error {
	return trash.PutBack(where, original)
}
func (systemActions) NeedsArchive(src, dst string) (bool, string) {
	return move.NeedsArchive(src, dst)
}
func (systemActions) Copy(ctx context.Context, src, dst string, opt move.Options) (move.Result, error) {
	return move.Copy(ctx, src, dst, opt)
}

// NewSystemEnv is the environment of a real run: the real disk, Trash,
// settings folder and terminal.
func NewSystemEnv(stdin io.Reader, stdout io.Writer, noColor bool) *Env {
	cfg := ""
	if d, err := os.UserConfigDir(); err == nil && d != "" {
		cfg = filepath.Join(d, "askclean")
	}
	return &Env{
		Term:        NewTerm(stdout, noColor),
		In:          NewInput(stdin),
		Home:        resolveHome(fsutil.Home()),
		ConfigDir:   cfg,
		GOOS:        runtime.GOOS,
		LoadProtect: func() (Protector, error) { return protect.Load() },
		ProtectFile: protect.Path(),
		Actions:     systemActions{},
		Scan: Scanners{
			Detect:  detect,
			Unknown: scan.Unknown,
			Largest: scan.Largest,
			Dupes:   dupes.Find,
			DirSize: fsutil.DirSize,
			Apps:    scan.UnusedApps,
			Types:   scan.FileTypes,
		},
		FreeSpace:   fsutil.FreeSpace,
		SameVolume:  fsutil.SameVolume,
		Open:        fsutil.OpenInFileManager,
		HowToEmpty:  trash.HowToEmpty,
		Now:         time.Now,
		SpaceAreas:  func() []SpaceArea { return spaceAreas(runtime.GOOS, os.Getenv) },
		VolumeParts: fsutil.VolumeParts,
	}
}

// isInterrupt reports whether err means the person pressed Ctrl+C.
func isInterrupt(ctx context.Context, err error) bool {
	if errors.Is(err, ErrInterrupted) {
		return true
	}
	if ctx.Err() != nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
		return true
	}
	return false
}

// trashName is what this system calls its Trash.
func (e *Env) trashName() string {
	if e.GOOS == "windows" {
		return "Recycle Bin"
	}
	return "Trash"
}

// resolveHome returns the real folder when the home folder is itself a
// symbolic link (some Linux and FreeBSD setups). The scanners never follow
// links, so a linked home would otherwise be refused as a scan root. The
// protected list covers both spellings of the home folder.
func resolveHome(h string) string {
	if h == "" {
		return h
	}
	fi, err := os.Lstat(h)
	if err != nil || fi.Mode()&os.ModeSymlink == 0 {
		return h
	}
	r, err := filepath.EvalSymlinks(h)
	if err != nil {
		return h
	}
	if ri, err := os.Stat(r); err != nil || !ri.IsDir() {
		return h
	}
	return r
}

// tilde writes p for display: with "~" for the home folder, and with any
// control character in it shown as a visible escape (see safeText).
func (e *Env) tilde(p string) string {
	h := e.Home
	if h == "" || !filepath.IsAbs(p) || !fsutil.IsWithin(p, h) {
		return safeText(p)
	}
	h = filepath.Clean(h)
	p = filepath.Clean(p)
	if len(p) < len(h) {
		return safeText(p)
	}
	if len(p) == len(h) {
		return "~"
	}
	return "~" + safeText(p[len(h):])
}

// expandArg turns a path the person typed into a clean absolute path,
// expanding a leading "~".
func (e *Env) expandArg(p string) (string, error) {
	if p == "~" || len(p) > 1 && p[0] == '~' && (p[1] == '/' || p[1] == '\\') {
		if e.Home == "" {
			return "", errors.New("cannot find your home folder to expand ~")
		}
		p = e.Home + p[1:]
	}
	return filepath.Abs(p)
}

// detect is rules.Detect with more useful notes for installers in
// Downloads (when each was downloaded, and on macOS whether its app is
// installed).
func detect(ctx context.Context, opt rules.Options) ([]core.Item, error) {
	items, err := rules.Detect(ctx, opt)
	scan.DescribeInstallers(items, opt.Home)
	return items, err
}
