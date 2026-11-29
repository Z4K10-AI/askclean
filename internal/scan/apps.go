package scan

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Z4K10-AI/askclean/internal/core"
	"github.com/Z4K10-AI/askclean/internal/fsutil"
)

// DefaultAppMinSize is the smallest app UnusedApps lists when it is given
// minSize <= 0: 100 MB.
const DefaultAppMinSize int64 = 100_000_000

// unusedAfter is how long an app must not have been opened before it is
// listed.
const unusedAfter = 183 * 24 * time.Hour

// UnusedApps lists the installed apps (macOS: the .app folders in
// /Applications) of at least minSize that have not been opened for over six
// months, as items to review. If the system has no record of an app being
// opened, the day it was added counts instead. Apps the system itself
// protects (such as Safari) are left out. It only reads, and lists nothing on
// systems that do not record when an app was last opened.
func UnusedApps(ctx context.Context, minSize int64) ([]core.Item, error) {
	return unusedApps(ctx, appDirs(), minSize, appDates, systemApp)
}

// unusedApps is UnusedApps for the folders dirs, with dates reporting when
// an app was last opened and added (zero if unknown) and system reporting
// apps the system protects.
func unusedApps(ctx context.Context, dirs []string, minSize int64, dates func(ctx context.Context, app string) (used, added time.Time), system func(app string) bool) ([]core.Item, error) {
	if minSize <= 0 {
		minSize = DefaultAppMinSize
	}
	var items []core.Item
	for _, dir := range dirs {
		ents, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range ents {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if !e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".app") {
				continue // e.IsDir is false for a link, which is never followed
			}
			p := filepath.Join(dir, e.Name())
			if system(p) {
				continue
			}
			size, err := fsutil.DirSize(ctx, p, fsutil.SizeOptions{OneFileSystem: true})
			if err != nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				continue
			}
			if size.Allocated < minSize {
				continue
			}
			used, added := dates(ctx, p)
			last := used
			if last.IsZero() {
				last = added
			}
			if last.IsZero() || now().Sub(last) < unusedAfter {
				continue
			}
			name := strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))
			what := "The app " + name + ". You last opened it in " + last.Format("January 2006") + "."
			if used.IsZero() {
				what = "The app " + name + ", added in " + last.Format("January 2006") + ". There is no record of it being opened since."
			}
			items = append(items, core.Item{
				Key:         "app|" + p,
				Title:       name + " (app)",
				Paths:       []string{p},
				Size:        size.Allocated,
				Files:       size.Files,
				Category:    core.CatApp,
				Risk:        core.RiskCaution,
				Regenerates: core.RegenNo,
				Recommend:   core.RecReview,
				What:        what,
				Effect:      "The app goes to the Trash. Its settings and data stay in your Library folder, so installing it again later brings them back.",
				Reason:      "You have not used it for over six months. If you no longer need it, remove it; you can install it again later.",
				Advice:      "Quit it first. If it came with its own uninstaller (in its folder or on its website), use that instead: it also removes what the app installed elsewhere.",
			})
		}
	}
	return items, nil
}
