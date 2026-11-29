package ui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/Z4K10-AI/askclean/internal/core"
	"github.com/Z4K10-AI/askclean/internal/fsutil"
	"github.com/Z4K10-AI/askclean/internal/move"
	"github.com/Z4K10-AI/askclean/internal/trash"
)

// actor carries out approved actions, one at a time, re-checking each path
// right before touching it.
type actor struct {
	env  *Env
	opt  Options
	t    *Term
	prot Protector

	trashed     bool // something went to the Trash (its space comes back when emptied)
	interrupted bool // Ctrl+C: the remaining actions were not done
	// spaceAt is the folder whose drive's free space is reported at the
	// end ("" = the home folder).
	spaceAt    string
	histWarned bool
	done       int
	notDone    []string
}

func newActor(env *Env, opt Options, prot Protector) *actor {
	return &actor{env: env, opt: opt, t: env.Term, prot: prot}
}

// log appends to history.log right away, so the log is complete even if
// askclean is stopped later.
func (a *actor) log(action, path string, size int64, result string) {
	if err := a.env.appendHistory(histRec{action: action, path: path, size: size, result: result}); err != nil && !a.histWarned {
		a.histWarned = true
		a.t.Say(a.t.yellow("Could not write to the history log: " + err.Error()))
	}
}

// verb describes what will happen to a marked entry.
func (a *actor) verb(e *entry) string {
	switch {
	case e.Decision == core.MarkMove:
		return "Move to another drive"
	case a.opt.Permanent:
		return "Delete PERMANENTLY"
	}
	return "Move to the " + a.env.trashName()
}

// conflictText explains why a step with conflicts is not done.
func conflictText(s *step) string {
	var parts []string
	for _, c := range s.conflicts {
		what := "you chose to keep it"
		if c.Decision == core.MarkMove {
			what = "it is marked to be moved"
		}
		parts = append(parts, c.num()+" "+c.Item.Title+" ("+what+")")
	}
	return "it holds " + strings.Join(parts, ", ") + ", and deleting " + s.e.num() + " would delete that too"
}

// blockedText says why a blocked step is not done.
func blockedText(s *step) string {
	if len(s.conflicts) > 0 {
		return conflictText(s)
	}
	return s.includedIn.num() + " is not done, and this is inside it"
}

// printSummary lists exactly what will be done, with every path in full.
func (a *actor) printSummary(plan []*step) {
	t := a.t
	t.Blank()
	if a.opt.DryRun {
		t.Say(t.bold(t.yellow("DRY RUN")) + t.bold(": here is exactly what askclean would do."))
	} else {
		t.Say(t.bold("Here is exactly what askclean will do:"))
	}
	t.Blank()
	stepOf := planStepOf(plan)
	anyTrash, anyMove, anyBlocked := false, false, false
	const ind = "         "
	for _, s := range plan {
		e := s.e
		head := fmt.Sprintf("  %-6s ", e.num())
		if s.blocked(stepOf) {
			anyBlocked = true
			t.Line(head + fit(e.Item.Title, t.Width()-width(head)))
			t.Para(ind, t.yellow("NOT done: "+blockedText(s)+"."))
			continue
		}
		if s.includedIn != nil {
			t.Line(head + truncMiddle(e.Item.Title, t.Width()-width(head)-30) + t.dim("  already included in "+s.includedIn.num()))
			continue
		}
		verb := a.verb(e)
		if e.Decision == core.MarkMove {
			verb = t.cyan(verb)
			anyMove = true
		} else {
			verb = t.red(verb)
			anyTrash = anyTrash || !a.opt.Permanent
		}
		sz := humanSize(e.size())
		rest := t.Width() - width(head) - width(sz) - 2
		t.Line(head + fit(verb+t.dim(" · ")+e.Item.Title, rest) + "  " + sz)
		// Every path, in full: the person must see exactly what is acted on.
		for _, p := range s.paths {
			t.fullPath(ind, "", a.env.tilde(p))
		}
		if e.Decision == core.MarkMove {
			t.fullPath(ind, "to ", a.env.tilde(e.MoveTo))
			del := "it goes to the " + a.env.trashName()
			if a.opt.Permanent {
				del = "it is deleted permanently, and you type \"permanently\" for it"
			}
			t.Para(ind, "Copied there and checked file by file. Only if every file matches are you asked whether to delete the original ("+del+"). askclean will check the drive and may pack it into one .tar archive.")
		}
		how := "deleted"
		if e.Decision == core.MarkMove {
			how = "moved"
		}
		for _, in := range s.along {
			t.Para(ind, fmt.Sprintf("Also %s with it: %s %s (%s), which is inside it.", how, in.num(), in.Item.Title, humanSize(in.size())))
		}
		for _, in := range s.partly {
			n := 0
			for _, p := range in.Item.Paths {
				if withinAny(p, s.paths) {
					n++
				}
			}
			t.Para(ind, fmt.Sprintf("Also %s with it: %d of the %d paths of %s %s, which are inside it.", how, n, len(in.Item.Paths), in.num(), in.Item.Title))
		}
		for _, o := range s.partOf {
			t.Para(ind, "Some of its paths are inside "+o.num()+" and are handled there.")
		}
	}
	n, total, unknown := planTotals(plan)
	t.Blank()
	tot := fmt.Sprintf("%d %s, about %s will be freed", n, plural(n, "item", "items"), fsutil.Human(total))
	if unknown > 0 {
		tot += fmt.Sprintf(", plus %d of unknown size", unknown)
	}
	t.Say(t.bold("Total: " + tot + "."))
	if anyTrash {
		t.Para("", "Items moved to the "+a.env.trashName()+" keep using space until you empty it.")
	}
	if anyMove {
		t.Para("", "A moved item frees its space only once its original is deleted, after the copy has been verified.")
	}
	if anyBlocked {
		t.Para("", t.yellow("Some items will NOT be done (see above).")+" To change that, go back and change one of the items involved.")
	}
}

// confirm asks for the final go-ahead. Only the exact word (any case)
// counts; anything else, or the end of the input, cancels.
func (a *actor) confirm(ctx context.Context) (bool, error) {
	word, q := "yes", "Type yes to go ahead (anything else cancels): "
	if a.opt.Permanent {
		word, q = "permanently", "Type permanently to delete these for good (anything else cancels): "
	}
	a.t.Blank()
	ans, err := a.env.ask(ctx, q)
	if err != nil {
		return false, err
	}
	return strings.EqualFold(ans, word), nil
}

// confirmOrBack is confirm with a way back: "b" (or "back") returns to the
// review with every mark kept, so one wrong line in the summary does not
// mean starting over. Only the exact confirmation word goes ahead.
func (a *actor) confirmOrBack(ctx context.Context) (ok, back bool, err error) {
	word, q := "yes", "Type yes to go ahead, or b to go back and change something (anything else cancels): "
	if a.opt.Permanent {
		word, q = "permanently", "Type permanently to delete these for good, or b to go back and change something (anything else cancels): "
	}
	a.t.Blank()
	ans, err := a.env.ask(ctx, q)
	if err != nil {
		return false, false, err
	}
	switch {
	case strings.EqualFold(ans, word):
		return true, false, nil
	case strings.EqualFold(ans, "b"), strings.EqualFold(ans, "back"):
		return false, true, nil
	}
	return false, false, nil
}

// result is what happened to one path.
type result struct {
	ok    bool   // the approved action happened
	text  string // in words, for the screen and the checklist
	tried bool   // deleteOne: the Trash or a permanent delete was attempted
	where string // deleteOne: where the Trash put it ("" if not known or not trashed)
}

func okResult(text string) result      { return result{ok: true, text: text} }
func notDoneResult(text string) result { return result{text: text} }

// stoppedText is the result of anything not done because of Ctrl+C.
const stoppedText = "not done (stopped with Ctrl+C)"

// snapFor returns the snapshot taken of p when e was marked.
func (e *entry) snapFor(p string) pathSnap {
	for i, q := range e.Item.Paths {
		if q == p && i < len(e.snaps) {
			return e.snaps[i]
		}
	}
	return pathSnap{}
}

// run acts on the plan, in table order.
func (a *actor) run(ctx context.Context, plan []*step) {
	t := a.t
	t.Blank()
	stepOf := planStepOf(plan)
	for si, s := range plan {
		if ctx.Err() != nil {
			a.stop(plan[si:])
			return
		}
		e := s.e
		if s.blocked(stepOf) {
			why := blockedText(s)
			t.Line(e.num() + " " + truncMiddle(e.Item.Title, t.Width()-30) + t.yellow(": NOT done"))
			t.Para("  ", why+".")
			for _, p := range s.paths {
				a.log("skip", p, -1, why)
			}
			e.result = "not done: " + why
			a.notDone = append(a.notDone, e.num()+" "+e.Item.Title+": not done ("+why+")")
			continue
		}
		if s.includedIn != nil {
			t.Line(e.num() + " " + truncMiddle(e.Item.Title, t.Width()-30) + t.dim(": already included in "+s.includedIn.num()))
			e.result = "included in " + s.includedIn.num()
			continue
		}
		t.Line(t.bold(e.num() + " " + truncMiddle(e.Item.Title, t.Width()-len(e.num())-1)))
		var res []result
		for pi, p := range s.paths {
			if ctx.Err() != nil {
				// Every path left, not just this one, was not done.
				for range s.paths[pi:] {
					res = append(res, notDoneResult(stoppedText))
				}
				break
			}
			snap := e.snapFor(p)
			size := int64(-1)
			if len(e.Item.Paths) == 1 {
				size = e.size()
			}
			switch e.Decision {
			case core.MarkDelete:
				res = append(res, a.deleteOne(ctx, p, size, snap, nil))
			case core.MarkMove:
				if ok, why := a.recheck(p, snap); !ok {
					t.Para("  ", t.yellow("skipped ")+a.env.tilde(p)+": "+why)
					a.log("skip", p, size, why)
					res = append(res, notDoneResult("skipped: "+why))
					continue
				}
				res = append(res, a.moveOne(ctx, p, e.MoveTo, size, snap))
			}
		}
		e.result = summarizeResults(res)
		if allOK(res) {
			a.done++
		} else {
			a.notDone = append(a.notDone, e.num()+" "+e.Item.Title+": "+e.result)
		}
		if ctx.Err() != nil {
			a.stop(plan[si+1:])
			return
		}
	}
}

func allOK(res []result) bool {
	if len(res) == 0 {
		return false
	}
	for _, r := range res {
		if !r.ok {
			return false
		}
	}
	return true
}

// summarizeResults folds per-path results into one line for an item.
func summarizeResults(res []result) string {
	if len(res) == 0 {
		return "nothing done"
	}
	if len(res) == 1 {
		return res[0].text
	}
	counts := map[string]int{}
	var order []string
	for _, r := range res {
		k := r.text
		if i := strings.Index(k, ":"); i > 0 {
			k = k[:i]
		}
		if counts[k] == 0 {
			order = append(order, k)
		}
		counts[k]++
	}
	var parts []string
	for _, k := range order {
		parts = append(parts, fmt.Sprintf("%d %s", counts[k], k))
	}
	return strings.Join(parts, ", ")
}

// stop reports the items that were not done because of Ctrl+C.
func (a *actor) stop(rest []*step) {
	a.interrupted = true
	for _, s := range rest {
		if s.includedIn != nil {
			continue
		}
		s.e.result = stoppedText
		a.notDone = append(a.notDone, s.e.num()+" "+s.e.Item.Title+": not done (stopped)")
	}
}

// kindName names a file type for messages.
func kindName(m fs.FileMode) string {
	switch {
	case m&fs.ModeSymlink != 0:
		return "a link"
	case m.IsDir():
		return "a folder"
	case m.IsRegular():
		return "a file"
	case m&fs.ModeIrregular != 0:
		return "a special entry"
	}
	return "a special file"
}

// pathSnap is what a path was when the person approved acting on it.
type pathSnap struct {
	existed bool
	mode    fs.FileMode // the Lstat type bits
	// info identifies the very file or folder (os.SameFile), so one that
	// was replaced by another under the same name is not touched.
	info fs.FileInfo
	// realDir is the folder holding the path with every link resolved
	// ("" if that could not be worked out), so a folder above the path
	// that was swapped for a link to somewhere else is noticed.
	realDir string
}

// snapPath records what p is right now (see pathSnap).
func snapPath(p string) pathSnap {
	fi, err := os.Lstat(p)
	if err != nil {
		return pathSnap{}
	}
	// On Windows os.SameFile reads a file's ID only when first asked. Ask
	// now, so the ID kept is that of what the person reviewed, not of
	// whatever has the name when acting.
	os.SameFile(fi, fi)
	s := pathSnap{existed: true, mode: fi.Mode().Type(), info: fi}
	if d, err := filepath.EvalSymlinks(filepath.Dir(filepath.Clean(p))); err == nil {
		s.realDir = d
	}
	return s
}

// recheck makes sure p is still what the person approved: it is still
// there, is the same kind of thing (a folder has not been swapped for a
// link), is the very same file or folder, the folders above it still lead
// to the same place, it is not protected, and it is not the home folder or
// a drive's top.
func (a *actor) recheck(p string, s pathSnap) (bool, string) {
	if !s.existed {
		return false, "it was not there when you marked it"
	}
	fi, err := os.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return false, "it is no longer there"
	}
	if err != nil {
		return false, "askclean cannot check it: " + safeText(err.Error())
	}
	if now := fi.Mode().Type(); now != s.mode {
		return false, "it changed since you reviewed it (it was " + kindName(s.mode) + ", now it is " + kindName(now) + ")"
	}
	c := filepath.Clean(p)
	if s.realDir != "" {
		d, err := filepath.EvalSymlinks(filepath.Dir(c))
		if err != nil {
			return false, "askclean cannot check the folders above it: " + safeText(err.Error())
		}
		if !fsutil.SamePath(d, s.realDir) {
			return false, "a folder above it changed since you reviewed it (it now leads to " + safeText(d) + ")"
		}
	}
	if s.info != nil && !os.SameFile(s.info, fi) {
		return false, "it was replaced since you reviewed it (it is not the same " + strings.TrimPrefix(kindName(s.mode), "a ") + " any more)"
	}
	if blocked, why := a.prot.Check(p); blocked {
		return false, "it is protected (" + why + ")"
	}
	if filepath.Dir(c) == c {
		return false, "it is the top folder of a drive"
	}
	if h := a.env.Home; h != "" && (fsutil.SamePath(c, h) || fsutil.IsWithin(h, c)) {
		return false, "it is your home folder, or contains it"
	}
	return true, ""
}

// deleteOne deletes one approved path: to the Trash, or permanently with
// --permanent. Right before every attempt (the first, a retry, and a
// permanent delete after the Trash failed) it re-checks the path against
// snap and runs guard, if given (the duplicate finder checks that the kept
// copy still exists and both are still identical; a move checks that the
// original and the copy did not change). If the Trash fails, it asks what
// to do and never deletes permanently unless the person types
// "permanently" for this item.
func (a *actor) deleteOne(ctx context.Context, p string, size int64, snap pathSnap, guard func() (bool, string)) result {
	t := a.t
	shown := a.env.tilde(p)
	tried := false
	ready := func() (result, bool) {
		ok, why := a.recheck(p, snap)
		if ok && guard != nil {
			ok, why = guard()
		}
		if ok {
			return result{}, true
		}
		if ctx.Err() != nil {
			return result{text: stoppedText, tried: tried}, false
		}
		t.Para("  ", t.yellow("skipped ")+shown+": "+why)
		a.log("skip", p, size, why)
		return result{text: "skipped: " + why, tried: tried}, false
	}
	failed := func(err error) result {
		return result{text: "failed: " + safeText(err.Error()), tried: true}
	}
	if a.opt.Permanent {
		for {
			if r, ok := ready(); !ok {
				return r
			}
			err := a.env.Actions.Remove(p)
			tried = true
			if err == nil {
				t.Para("  ", t.green("deleted for good ")+shown)
				a.log("delete-permanently", p, size, "deleted")
				return result{ok: true, text: "deleted permanently", tried: true}
			}
			t.Para("  ", t.red("could not delete ")+shown+": "+safeText(err.Error()))
			a.log("delete-permanently-failed", p, size, err.Error())
			var re *trash.RefusedError
			if errors.As(err, &re) {
				return failed(err)
			}
			ans, rerr := a.env.ask(ctx, "  [r] try again  [s] skip: ")
			if rerr != nil || !strings.EqualFold(ans, "r") {
				return failed(err)
			}
		}
	}
	for {
		if r, ok := ready(); !ok {
			return r
		}
		where, err := a.env.Actions.Trash(p)
		tried = true
		if err == nil {
			a.trashed = true
			msg := "moved to the " + a.env.trashName()
			t.Para("  ", t.green(msg+" ")+shown)
			a.log("trash", p, size, where)
			return result{ok: true, text: msg, tried: true, where: where}
		}
		t.Para("  ", t.red("could not move to the "+a.env.trashName()+" ")+shown+": "+safeText(err.Error()))
		a.log("trash-failed", p, size, err.Error())
		var re *trash.RefusedError
		if errors.As(err, &re) {
			t.Para("  ", "askclean will not touch it.")
			return failed(err)
		}
	ask:
		for {
			ans, rerr := a.env.ask(ctx, "  What now? [r] try again  [p] delete it permanently instead  [s] skip: ")
			if rerr != nil {
				return result{text: "skipped (not deleted)", tried: true}
			}
			switch strings.ToLower(ans) {
			case "r":
				break ask // try the Trash again
			case "p":
				w, werr := a.env.ask(ctx, "  Type permanently to delete "+truncMiddle(shown, 40)+" for good (anything else skips it): ")
				if werr != nil || !strings.EqualFold(w, "permanently") {
					t.Para("  ", "Skipped; it was not deleted.")
					return result{text: "skipped (not deleted)", tried: true}
				}
				if r, ok := ready(); !ok {
					return r
				}
				if err := a.env.Actions.Remove(p); err != nil {
					t.Para("  ", t.red("could not delete ")+shown+": "+safeText(err.Error()))
					a.log("delete-permanently-failed", p, size, err.Error())
					return failed(err)
				}
				t.Para("  ", t.green("deleted for good ")+shown)
				a.log("delete-permanently", p, size, "deleted (the Trash failed)")
				return result{ok: true, text: "deleted permanently", tried: true}
			case "s":
				t.Para("  ", "Skipped; it was not deleted.")
				return result{text: "skipped (not deleted)", tried: true}
			default:
				t.Line("  Type r, p or s.")
			}
		}
	}
}

// copyBar shows the progress of a copy and of its verification.
type copyBar struct {
	t     *Term
	phase move.Phase
}

func (b *copyBar) onPhase(p move.Phase) {
	b.phase = p
	if !b.t.IsTerminal() {
		if p == move.PhaseVerify {
			b.t.Line("  checking the copy against the original …")
		} else {
			b.t.Line("  copying …")
		}
	}
}

func (b *copyBar) progress(done, total int64) {
	if !b.t.IsTerminal() {
		return
	}
	label := "Copying "
	if b.phase == move.PhaseVerify {
		label = "Checking"
	}
	pct := 100
	if total > 0 {
		pct = int(done * 100 / total)
	}
	nums := fmt.Sprintf(" %3d%%  %s of %s", pct, fsutil.Human(done), fsutil.Human(total))
	barW := b.t.Width() - 1 - len("  "+label+" []") - width(nums)
	if barW > 40 {
		barW = 40
	}
	bar := ""
	if barW >= 5 {
		filled := barW * pct / 100
		bar = "[" + strings.Repeat("#", filled) + strings.Repeat("-", barW-filled) + "]"
	}
	b.t.Progress("  " + label + " " + bar + nums)
}

func (a *actor) showList(title string, list []string) {
	if len(list) == 0 {
		return
	}
	t := a.t
	t.Line("  " + title)
	for i, s := range list {
		if i == 10 && len(list) > 11 {
			t.Linef("    …and %d more", len(list)-10)
			break
		}
		t.Para("    ", safeText(s))
	}
}

// treeFingerprint sums up everything in root without reading file
// contents: the relative path, type, permissions, size and modification
// time of every entry, in a fixed order. Links are never followed. Two
// equal fingerprints mean nothing was added, removed, renamed or edited in
// between (editing a file changes its modification time). Any entry that
// cannot be read is an error, so "could not check" never passes as
// "unchanged".
func treeFingerprint(ctx context.Context, root string) (string, error) {
	h := sha256.New()
	n := 0
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if n++; n%512 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		// A folder's own time changes whenever anything in it changes, and
		// Windows shows it late in listings, so only the contents count.
		var size, mtime int64
		if !info.IsDir() {
			if runtime.GOOS == "windows" {
				// A Windows folder listing can show a file's size and time
				// late too; ask the file itself.
				if fi, err := os.Lstat(p); err == nil {
					info = fi
				}
			}
			size, mtime = info.Size(), info.ModTime().UnixNano()
		}
		fmt.Fprintf(h, "%q %o %d %d\n", filepath.ToSlash(rel), uint32(info.Mode()), size, mtime)
		return nil
	})
	if err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// moveOne copies src into destDir, verifies the copy and then asks whether
// to delete the original. The original is never deleted unless every file
// was verified, and, right before deleting it, askclean checks that neither
// the original nor the copy changed since: a file saved into the original
// after the check exists only there and would be lost.
func (a *actor) moveOne(ctx context.Context, src, destDir string, size int64, snap pathSnap) result {
	t := a.t
	t.Para("  ", "Copying "+a.env.tilde(src)+" to "+a.env.tilde(destDir))
	archive := false
	if need, why := a.env.Actions.NeedsArchive(src, destDir); need {
		t.Para("  ", "That drive cannot store everything as plain files: "+why)
		t.Para("  ", "askclean can pack it into one .tar archive instead, which keeps all of that; any archive tool can open it later.")
		ok, err := a.env.yesNo(ctx, "  Pack it into one .tar archive? [y/n]: ")
		if err != nil || !ok {
			t.Para("  ", "Skipped; nothing was copied and the original was not touched.")
			a.log("move-skipped", src, size, "the person chose not to pack a .tar archive")
			return notDoneResult("skipped (not copied)")
		}
		archive = true
	}
	// What the original is like before it is copied. It is deleted later
	// only if it is still exactly like this.
	srcFP, srcFPErr := treeFingerprint(ctx, src)
	if srcFPErr != nil && ctx.Err() != nil {
		t.Para("  ", t.yellow("Stopped.")+" Nothing was copied; the original was not touched.")
		a.log("copy-stopped", src, size, "stopped before copying")
		return notDoneResult(stoppedText)
	}
	bar := &copyBar{t: t}
	res, err := a.env.Actions.Copy(ctx, src, destDir, move.Options{Archive: archive, Progress: bar.progress, OnPhase: bar.onPhase})
	t.ProgressDone()
	if err != nil {
		if ctx.Err() != nil {
			if res.Dest != "" {
				t.Para("  ", t.yellow("Stopped while checking the copy.")+" The copy at "+a.env.tilde(res.Dest)+" was kept but NOT verified; the original was not touched.")
				a.log("copy-unverified", src, size, res.Dest+": stopped before verification finished")
			} else {
				t.Para("  ", t.yellow("Stopped.")+" The unfinished copy was removed; the original was not touched.")
				a.log("copy-stopped", src, size, "stopped; partial copy removed")
			}
			return notDoneResult(stoppedText)
		}
		t.Para("  ", t.red("Could not copy it: ")+safeText(err.Error())+". The original was not touched.")
		a.log("copy-failed", src, size, err.Error())
		return notDoneResult("failed: " + safeText(err.Error()))
	}
	t.Para("  ", fmt.Sprintf("Copied %d %s (%s) to %s", res.Files, plural(int(res.Files), "file", "files"), fsutil.Human(res.Bytes), a.env.tilde(res.Dest)))
	// Skipped holds both entries that hold no data (sockets, pipes, devices)
	// and entries of an unusual type that could not be copied; each says
	// which it is.
	a.showList("Not copied:", res.Skipped)
	a.showList("Notes:", res.Notes)
	if !res.Verified {
		t.Para("  ", t.red("The copy does not match the original:"))
		a.showList("Differences:", res.Mismatches)
		t.Para("  ", "Nothing was deleted. The original was not touched, and the copy at "+a.env.tilde(res.Dest)+" was kept so you can look at it.")
		a.log("copy-unverified", src, size, fmt.Sprintf("%s: %d differences", res.Dest, len(res.Mismatches)))
		return notDoneResult("copied but not verified; original kept")
	}
	a.log("copy-verified", src, size, res.Dest)
	kept := "copied to " + res.Dest + "; original kept"
	destFP, destFPErr := treeFingerprint(ctx, res.Dest)
	if destFPErr != nil && ctx.Err() != nil {
		t.Para("  ", t.yellow("Stopped.")+" The verified copy is at "+a.env.tilde(res.Dest)+"; the original was not touched.")
		return notDoneResult(kept + " (stopped with Ctrl+C)")
	}
	done := fmt.Sprintf("Copied and verified (%d %s, %s).", res.Files, plural(int(res.Files), "file", "files"), fsutil.Human(res.Bytes))
	var yes bool
	var aerr error
	if a.opt.Permanent {
		t.Para("  ", done+" Delete the original now? This deletes it permanently.")
		var ans string
		ans, aerr = a.env.ask(ctx, "  Type permanently to delete the original for good (anything else keeps it): ")
		yes = aerr == nil && strings.EqualFold(ans, "permanently")
	} else {
		yes, aerr = a.env.yesNo(ctx, "  "+done+" Delete the original now? It goes to the "+a.env.trashName()+". [y/n]: ")
	}
	if aerr != nil || !yes {
		t.Para("  ", "The original was kept at "+a.env.tilde(src)+"; the copy is at "+a.env.tilde(res.Dest)+".")
		a.log("keep-original", src, size, "copy at "+res.Dest)
		return okResult(kept)
	}
	// Run right before every attempt to delete the original.
	unchanged := func() (bool, string) {
		if srcFPErr != nil {
			return false, "askclean could not list everything in it before copying (" + safeText(srcFPErr.Error()) + "), so it cannot be sure nothing changed since"
		}
		fp, err := treeFingerprint(ctx, src)
		if err != nil {
			return false, "askclean could not check it again (" + safeText(err.Error()) + ")"
		}
		if fp != srcFP {
			return false, "something in it changed after askclean copied it (a file was added, removed or edited), so the copy does not have that change"
		}
		if destFPErr != nil {
			return false, "askclean could not check the copy (" + safeText(destFPErr.Error()) + ")"
		}
		dfp, err := treeFingerprint(ctx, res.Dest)
		if err != nil {
			return false, "the copy at " + a.env.tilde(res.Dest) + " cannot be read any more (" + safeText(err.Error()) + ")"
		}
		if dfp != destFP {
			return false, "the copy at " + a.env.tilde(res.Dest) + " changed after it was checked"
		}
		return true, ""
	}
	r := a.deleteOne(ctx, src, size, snap, unchanged)
	if r.ok {
		return okResult("copied to " + res.Dest + "; original " + r.text)
	}
	if r.tried {
		// The delete was attempted and failed: a permanent delete can stop
		// part-way, so say what is really left of the original.
		if _, err := os.Lstat(src); errors.Is(err, fs.ErrNotExist) {
			t.Para("  ", "The original is no longer there. The verified copy is at "+a.env.tilde(res.Dest)+".")
			a.log("original-gone", src, size, "copy at "+res.Dest)
			return okResult("copied to " + res.Dest + "; original no longer there (" + r.text + ")")
		}
		if fp, err := treeFingerprint(ctx, src); err != nil || fp != srcFP {
			t.Para("  ", t.yellow("Part of the original may already be deleted.")+" The complete, verified copy is at "+a.env.tilde(res.Dest)+"; keep it.")
			a.log("original-partly-deleted", src, size, "copy at "+res.Dest)
			return notDoneResult("copied to " + res.Dest + "; original PARTLY deleted (" + r.text + "); the complete copy is there")
		}
	}
	t.Para("  ", "The original was kept at "+a.env.tilde(src)+"; the copy is at "+a.env.tilde(res.Dest)+".")
	return okResult(kept + " (" + r.text + ")")
}

// finish prints the end report: what was and was not done, the free space
// before and after, and how to empty the Trash.
func (a *actor) finish(before fsutil.DiskSpace, berr error) {
	t := a.t
	t.Blank()
	if a.interrupted {
		t.Say(t.yellow("Stopped with Ctrl+C.") + " The remaining actions were not done.")
	}
	t.Say(t.bold(fmt.Sprintf("Done: %d %s.", a.done, plural(a.done, "item", "items"))))
	if len(a.notDone) > 0 {
		t.Say(fmt.Sprintf("Not done (%d):", len(a.notDone)))
		for _, s := range a.notDone {
			t.Para("  ", s)
		}
	}
	at := a.spaceAt
	if at == "" {
		at = a.env.Home
	}
	// What was deleted may have been the folder measured before.
	if after, err := a.env.FreeSpace(existingFolder(at)); err == nil && berr == nil {
		diff := after.Free - before.Free
		change := fsutil.Human(diff) + " freed"
		if diff < 0 {
			change = fsutil.Human(-diff) + " less"
		}
		t.Say(fmt.Sprintf("Free space: %s before, %s now (%s).", fsutil.Human(before.Free), fsutil.Human(after.Free), change))
	}
	if a.trashed {
		t.Para("", "The space is freed when you empty the "+a.env.trashName()+": "+a.env.HowToEmpty())
	}
	if a.env.ConfigDir != "" {
		t.labelPath("Everything askclean did is logged in", filepath.Join(a.env.ConfigDir, historyFile))
	}
}
