package ui

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Z4K10-AI/askclean/internal/fsutil"
)

// maxUndoRecords bounds how many of the latest Trash records `askclean undo`
// looks at.
const maxUndoRecords = 200

// trashed is something askclean moved to the Trash, from history.log.
type trashed struct {
	when  time.Time
	path  string // where it was
	where string // where it is in the Trash
	size  int64  // -1 = not known
}

// Undo is `askclean undo`: it lists what askclean moved to the Trash that is
// still there, and puts back the ones the person chooses, after they type
// yes. It never replaces anything.
func Undo(ctx context.Context, env *Env, opt Options) error {
	t := env.Term
	t.Say(t.bold(Promise))
	recs, err := env.stillInTrash(ctx)
	if err != nil {
		if isInterrupt(ctx, err) {
			t.Say("Interrupted. Nothing was changed.")
			return ErrInterrupted
		}
		return err
	}
	if len(recs) == 0 {
		t.Para("", "Nothing that askclean moved to the Trash can be put back: it is no longer there, it changed, or something else is in its place now. Things deleted permanently cannot be put back.")
		return nil
	}
	t.Say("These are things askclean moved to the Trash that are still there, newest first:")
	for i, r := range recs {
		size := "?"
		if r.size >= 0 {
			size = fsutil.Human(r.size)
		}
		t.Line(fmt.Sprintf("  %2d  %s  %s", i+1, r.when.Local().Format("2006-01-02 15:04"), size))
		t.fullPath("      ", "", env.tilde(r.path))
	}
	t.Blank()
	ans, err := env.ask(ctx, "Which ones should askclean put back? Type their numbers (for example 1 3), all, or press Enter to cancel: ")
	if err != nil || strings.TrimSpace(ans) == "" {
		t.Say("Nothing was changed.")
		return nil
	}
	pick, ok := pickNumbers(ans, len(recs))
	if !ok {
		t.Say("askclean did not understand " + strconv.Quote(ans) + ". Nothing was changed.")
		return nil
	}
	t.Blank()
	t.Say("askclean will put these back where they were:")
	for _, i := range pick {
		t.fullPath("  ", "", env.tilde(recs[i].path))
	}
	if opt.DryRun {
		t.Blank()
		t.Say(t.yellow("DRY RUN: nothing was put back."))
		return nil
	}
	yes, err := (&actor{env: env, opt: Options{}, t: t}).confirm(ctx)
	if err != nil && isInterrupt(ctx, err) {
		t.Say("Interrupted. Nothing was changed.")
		return ErrInterrupted
	}
	if !yes {
		t.Say("Cancelled. Nothing was changed.")
		return nil
	}
	done := 0
	for _, i := range pick {
		r := recs[i]
		if err := env.Actions.PutBack(r.where, r.path); err != nil {
			t.Line("  not put back: " + env.tilde(r.path) + ": " + safeText(err.Error()))
			_ = env.appendHistory(histRec{"put-back-failed", r.path, r.size, err.Error()})
			continue
		}
		done++
		t.Line("  put back " + env.tilde(r.path))
		_ = env.appendHistory(histRec{"put-back", r.path, r.size, "from " + r.where})
	}
	t.Blank()
	t.Sayf("Done: %d of %d put back.", done, len(pick))
	return nil
}

// stillInTrash reads history.log and returns, newest first, what askclean
// moved to the Trash that can be put back: it is still at the place in the
// Trash askclean recorded, it is about as big as it was then (otherwise
// something else may now have that name in the Trash), and nothing is where
// it was.
func (e *Env) stillInTrash(ctx context.Context) ([]trashed, error) {
	hist, err := e.readHistory()
	if err != nil {
		return nil, err
	}
	var all []trashed
	for _, h := range hist {
		if h.action == "trash" && filepath.IsAbs(h.path) && filepath.IsAbs(h.result) {
			all = append(all, trashed{when: h.when, path: h.path, where: h.result, size: h.size})
		}
	}
	slices.Reverse(all) // newest first
	var out []trashed
	seen := map[string]bool{}
	for _, r := range all[:min(len(all), maxUndoRecords)] {
		if seen[r.where] {
			continue // a newer record has this place in the Trash
		}
		seen[r.where] = true
		if _, err := os.Lstat(r.where); err != nil {
			continue
		}
		if _, err := os.Lstat(r.path); !errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if r.size >= 0 {
			now, err := e.Scan.DirSize(ctx, r.where, fsutil.SizeOptions{OneFileSystem: true})
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if err != nil || !aboutTheSame(now.Allocated, r.size) {
				continue
			}
		}
		out = append(out, r)
	}
	return out, nil
}

// aboutTheSame reports whether a and b differ by at most 10% or 10 MB.
func aboutTheSame(a, b int64) bool {
	d := a - b
	if d < 0 {
		d = -d
	}
	return d <= max(10_000_000, max(a, b)/10)
}

// pickNumbers reads "all" or numbers from 1 to n (separated by spaces or
// commas) and returns the chosen indexes in order, each once.
func pickNumbers(ans string, n int) ([]int, bool) {
	if strings.EqualFold(strings.TrimSpace(ans), "all") {
		out := make([]int, n)
		for i := range out {
			out[i] = i
		}
		return out, true
	}
	var out []int
	for _, w := range strings.FieldsFunc(ans, func(r rune) bool { return r == ' ' || r == ',' }) {
		k, err := strconv.Atoi(strings.TrimPrefix(w, "#"))
		if err != nil || k < 1 || k > n {
			return nil, false
		}
		if !slices.Contains(out, k-1) {
			out = append(out, k-1)
		}
	}
	slices.Sort(out)
	return out, len(out) > 0
}
