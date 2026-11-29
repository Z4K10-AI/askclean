package ui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/Z4K10-AI/askclean/internal/core"
	"github.com/Z4K10-AI/askclean/internal/fsutil"
	"github.com/Z4K10-AI/askclean/internal/rules"
)

// Promise is the first thing askclean says about itself.
const Promise = "askclean never deletes anything without asking you first."

// labelWidth is the width of the label column in an item's note.
const labelWidth = len("Comes back by itself:")

// maxPathsShown is how many paths an item's note shows before "…and N
// more". The summary before the confirmation always lists every path.
const maxPathsShown = 5

// ask prints a question and reads one answer. If the input is not a
// terminal (answers piped in), the answer is echoed so the output reads
// like a conversation.
func (e *Env) ask(ctx context.Context, prompt string) (string, error) {
	e.Term.Prompt(prompt)
	line, err := e.In.ReadLine(ctx)
	if err != nil {
		e.Term.Line("")
		return "", err
	}
	if e.In.echo {
		e.Term.Echo(line)
	}
	return line, nil
}

// yesNo reads a y/n answer: "y" or "yes" (any case) is yes, anything else
// (including the end of the input) is no.
func (e *Env) yesNo(ctx context.Context, prompt string) (bool, error) {
	ans, err := e.ask(ctx, prompt)
	if err != nil {
		return false, err
	}
	a := strings.ToLower(ans)
	return a == "y" || a == "yes", nil
}

// scanRoots is the home folder plus the extra --path folders, without
// folders already inside another root.
func scanRoots(home string, extra []string) []string {
	var all []string
	if home != "" {
		all = append(all, filepath.Clean(home))
	}
	for _, p := range extra {
		if p != "" {
			all = append(all, filepath.Clean(p))
		}
	}
	var out []string
	for i, p := range all {
		covered := false
		for j, q := range all {
			if i == j {
				continue
			}
			if fsutil.IsWithin(p, q) && (!fsutil.SamePath(p, q) || j < i) {
				covered = true
				break
			}
		}
		if !covered {
			out = append(out, p)
		}
	}
	return out
}

// extraRoots expands and checks the --path folders: each must be an
// existing folder.
func (e *Env) extraRoots(paths []string) ([]string, error) {
	var out []string
	for _, p := range paths {
		abs, err := e.expandArg(p)
		if err != nil {
			return nil, err
		}
		fi, err := os.Stat(abs)
		if err != nil {
			return nil, &UsageError{Msg: "--path " + p + ": that folder does not exist or cannot be read"}
		}
		if !fi.IsDir() {
			return nil, &UsageError{Msg: "--path " + p + ": that is not a folder"}
		}
		out = append(out, abs)
	}
	return out, nil
}

// minSizes turns --min-size into the thresholds for the known-item rules
// and for unknown folders (0 = each package's default).
func minSizes(opt Options) (rulesMin, unknownMin int64) {
	if opt.MinSize > 0 {
		return opt.MinSize, opt.MinSize
	}
	return 0, 0
}

// scanItems runs the known-junk rules and then looks for big unknown
// folders, with a progress line. It only reads.
func (e *Env) scanItems(ctx context.Context, opt Options, projectRoots, unknownRoots []string) ([]core.Item, error) {
	t := e.Term
	if !t.IsTerminal() {
		t.Say("Scanning (this only reads; nothing is changed) …")
	}
	sp := t.startSpinner("Scanning")
	rmin, umin := minSizes(opt)
	depth := opt.Depth
	// Ask for every match, however small: all of them are passed to Unknown
	// so their bytes are never reported again as "a folder askclean has no
	// rule for" (that would offer, for example, advice-only items or
	// archives that cannot be rebuilt as one big unknown folder). The size
	// threshold is applied here instead.
	all, err := e.Scan.Detect(ctx, rules.Options{
		Home:         e.Home,
		ProjectRoots: projectRoots,
		MaxDepth:     depth,
		MinSize:      -1,
		Progress:     sp.Update,
	})
	if err != nil {
		sp.Stop()
		return nil, err
	}
	known, small := e.splitBySize(all, rmin)
	if e.Scan.Apps != nil {
		sp.Update("looking for apps you have not opened for a long time")
		apps, err := e.Scan.Apps(ctx, rmin)
		if err != nil && isInterrupt(ctx, err) {
			sp.Stop()
			return nil, err
		}
		known = append(known, apps...) // an error other than Ctrl+C only means no apps are listed
	}
	sp.Update("looking for big folders askclean has no rule for")
	unknown, uerr := e.Scan.Unknown(ctx, unknownRoots, all, umin, sp.Update)
	elapsed := sp.Stop()
	// A small known item inside a big unknown folder that is listed goes
	// along when that folder is deleted or moved, so it is listed too: the
	// person sees it in the folder's note and in the summary.
	for _, it := range small {
		for _, u := range unknown {
			if anyWithin(it.Paths, u.Paths) {
				known = append(known, it)
				break
			}
		}
	}
	if uerr != nil {
		if isInterrupt(ctx, uerr) {
			return nil, uerr
		}
		t.Say(t.yellow("Could not look for big unknown folders: " + uerr.Error()))
	}
	t.Sayf("Scanned in %s: %d known %s and %d big %s askclean has no rule for.",
		elapsed.Round(1e8), len(known), plural(len(known), "item", "items"),
		len(unknown), plural(len(unknown), "folder or file", "folders or files"))
	return append(known, unknown...), nil
}

// splitBySize separates the items Detect found into those big enough to
// show and those below the size threshold (--min-size, or the rules'
// default). Items of unknown size (-1) are always shown. A rule's own
// minimum, which Detect already applied, takes precedence.
func (e *Env) splitBySize(items []core.Item, rmin int64) (shown, small []core.Item) {
	own := map[string]bool{}
	for _, r := range rules.CatalogFor(e.GOOS) {
		if r.MinSize > 0 {
			own[r.ID] = true
		}
	}
	limit := rmin
	if limit <= 0 {
		limit = rules.DefaultMinSize
	}
	for _, it := range items {
		if it.Size < 0 || own[it.RuleID] || it.Size >= limit {
			shown = append(shown, it)
		} else {
			small = append(small, it)
		}
	}
	return shown, small
}

// showProblems prints lines of the protected list that could not be used.
func (e *Env) showProblems(p Protector) {
	probs := p.Problems()
	if len(probs) == 0 {
		return
	}
	e.Term.Say(e.Term.yellow("Some lines of your protected list could not be used:"))
	for _, pr := range probs {
		e.Term.Para("  ", pr)
	}
}

// outcome is how a review ended.
type outcome int

const (
	outDone        outcome = iota // reviewed everything, or [q]
	outEOF                        // the input ended
	outInterrupted                // Ctrl+C
)

// reviewer runs the one-item-at-a-time review.
type reviewer struct {
	env      *Env
	opt      Options
	t        *Term
	es       []*entry
	lastDest string
}

// Review is the guided clean-up: `askclean` and `askclean review`.
func Review(ctx context.Context, env *Env, opt Options) error {
	t := env.Term
	if env.Home == "" {
		return errors.New("cannot find your home folder")
	}
	extra, err := env.extraRoots(opt.Paths)
	if err != nil {
		return err
	}
	t.Say(t.bold(Promise))
	if opt.DryRun {
		t.Say(t.yellow("DRY RUN: askclean shows what it would do and changes nothing."))
	}
	before, berr := env.FreeSpace(env.Home)
	lastSizes, haveLast := env.loadSizes()
	if berr == nil {
		t.Say("Your disk: " + diskLine(before))
		if s := env.forecastText(lastSizes, before); haveLast && s != "" {
			t.Para("", t.yellow(s))
		}
	} else {
		t.Say(t.yellow("Could not read the free space: " + berr.Error()))
	}
	prot, err := env.LoadProtect()
	if err != nil {
		return fmt.Errorf("askclean stops because it cannot read your protected list: %w", err)
	}
	env.showProblems(prot)
	t.Blank()

	roots := scanRoots(env.Home, extra)
	// Where the disk's used space goes is measured during the scan (the
	// walks overlap) and shown after it.
	var big *largestJob
	var space *spaceJob
	if berr == nil {
		big = env.startLargest(ctx, env.Home)
		defer big.stop()
		space = env.startSpace(ctx)
		defer space.stop()
	}
	items, err := env.scanItems(ctx, opt, roots, roots)
	if err != nil {
		if isInterrupt(ctx, err) {
			t.Say("Interrupted. Nothing was changed.")
			return ErrInterrupted
		}
		return err
	}
	if big != nil {
		ents, err := big.wait()
		if err == nil {
			err = env.showSpace(ctx, before.Used(), sumSizes(ents), space)
		}
		if isInterrupt(ctx, err) {
			t.Say("Interrupted. Nothing was changed.")
			return ErrInterrupted
		}
	}
	if haveLast {
		env.showGrowth(lastSizes, items)
	}
	if hist, err := env.readHistory(); err == nil {
		env.showCameBack(hist, items)
	}
	var disk *diskPoint
	if berr == nil {
		disk = &diskPoint{Time: env.Now(), Used: before.Used()}
	}
	var rate float64 // how fast the disk filled up, for askclean status
	if berr == nil {
		_, rate, _ = env.fullIn(lastSizes, before)
	}
	_ = env.saveSizes(items, disk, rate) // only for showing growth and the forecast next time
	es := buildEntries(prot.Apply(items))
	prev, serr := env.loadKeeps()
	if serr != nil {
		t.Say(t.yellow(serr.Error()))
	}
	kept := applyKeeps(prev, es)
	header := ""
	if berr == nil {
		header = "Disk: " + diskLine(before) + "."
	}
	if len(es) == 0 {
		t.Blank()
		t.Say("askclean found nothing big enough to show. Nothing was changed.")
		return nil
	}

	rv := &reviewer{env: env, opt: opt, t: t, es: es}
	t.Blank()
	t.Say(t.bold("Here is what askclean found, biggest first.") + " Nothing has been changed.")
	if kept > 0 {
		t.Para("", fmt.Sprintf("%d %s you kept last time %s as \"keep (last time)\" and %s skipped; use [j] to change one.",
			kept, plural(kept, "item", "items"), plural(kept, "starts", "start"), plural(kept, "is", "are")))
	}
	resumed := false
	for {
		out, err := rv.loop(ctx, resumed)
		if err != nil && out != outInterrupted && out != outEOF {
			return err
		}
		switch out {
		case outInterrupted:
			// The Keep choices were promised to be remembered.
			rv.saveKeeps(prev)
			t.Say("Interrupted. Nothing was changed.")
			return ErrInterrupted
		case outEOF:
			t.Say("The input ended, so askclean stops here. Nothing was changed.")
			rv.save(prev, header)
			return nil
		}

		plan := makePlan(es)
		if len(plan) == 0 {
			t.Blank()
			t.Say("Nothing is marked, so nothing will change.")
			rv.save(prev, header)
			return nil
		}
		rv.save(prev, header)
		act := newActor(env, opt, prot)
		act.printSummary(plan)
		if opt.DryRun {
			t.Blank()
			t.Say(t.yellow("DRY RUN: this is exactly what askclean would do. Nothing was changed."))
			return nil
		}
		ok, back, err := act.confirmOrBack(ctx)
		if err != nil && isInterrupt(ctx, err) {
			t.Say("Interrupted. Nothing was changed.")
			return ErrInterrupted
		}
		if back {
			resumed = true
			continue
		}
		if !ok {
			t.Say("Cancelled. Nothing was changed.")
			return nil
		}
		act.run(ctx, plan)
		act.finish(before, berr)
		env.saveDiskAfter()
		if hist, err := env.readHistory(); err == nil {
			if s := cleanedText(hist); s != "" {
				t.Para("", s)
			}
		}
		rv.save(prev, header)
		if act.interrupted {
			return ErrInterrupted
		}
		return nil
	}
}

// saveKeeps remembers the Keep decisions, except in a dry run, which
// changes nothing, not even what askclean remembers.
func (rv *reviewer) saveKeeps(prev keepState) {
	if rv.opt.DryRun {
		return
	}
	if err := rv.env.saveKeeps(prev, rv.es); err != nil {
		rv.t.Say(rv.t.yellow("Could not remember your Keep choices: " + err.Error()))
	}
}

// save writes the checklist and the remembered Keep decisions (not in a dry
// run) and returns the checklist's path ("" if it could not be saved).
func (rv *reviewer) save(prev keepState, header string) string {
	t := rv.t
	rv.saveKeeps(prev)
	markGoesWith(rv.es)
	p, err := rv.env.saveChecklist(rv.es, rv.opt, header)
	if err != nil {
		t.Say(t.yellow("Could not save the checklist: " + err.Error()))
		return ""
	}
	t.labelPath("Checklist saved to", p)
	return p
}

// next returns the first item, in table order, that is not decided and was
// not skipped, or -1.
func (rv *reviewer) next() int {
	for i, e := range rv.es {
		if !e.skipped && e.Decision == core.Undecided {
			return i
		}
	}
	return -1
}

// parseKey splits an answer into its key and argument: "j 4b" -> ("j", "4b");
// "j4b" works too.
func parseKey(line string) (string, string) {
	line = strings.TrimSpace(line)
	if line == "" {
		return "", ""
	}
	key, arg, _ := strings.Cut(line, " ")
	key = strings.ToLower(key)
	if len(key) > 1 && key[0] == 'j' && (key[1] == '#' || unicode.IsDigit(rune(key[1]))) {
		return "j", strings.TrimSpace(line[1:])
	}
	return key, strings.TrimSpace(arg)
}

func (rv *reviewer) printTable(cur *entry) {
	t := rv.t
	markGoesWith(rv.es)
	t.Blank()
	t.printTable(rv.es, tableOpts{status: true, current: cur, permanent: rv.opt.Permanent})
	t.Line(t.bold(markedFooter(rv.es)))
}

// loop is the review: one item at a time, biggest first. When no item is
// left undecided (everything was decided last time), or when the person
// came back from the summary (resumed), it asks which item to change
// instead, and comes back to that question after each one.
func (rv *reviewer) loop(ctx context.Context, resumed bool) (outcome, error) {
	t := rv.t
	cur := rv.next()
	choosing := resumed || cur < 0
	intro := "Every item was decided before."
	if resumed {
		intro = "Back to the review."
	}
	if choosing {
		cur = -1
	}
	var trail []int
	full := true
	for {
		if cur < 0 {
			if !choosing {
				t.Blank()
				t.Say("That was the last item.")
				return outDone, nil
			}
			i, o, done, err := rv.choose(ctx, intro, resumed)
			if done {
				return o, err
			}
			if i < 0 {
				return outDone, nil
			}
			intro = "Change another item?"
			cur, full = i, true
		}
		e := rv.es[cur]
		if full {
			rv.printTable(e)
			rv.printNote(e)
		}
		full = true
		rv.printKeys()
		ans, err := rv.env.ask(ctx, "Your choice for "+e.num()+": ")
		if o, done := endOf(ctx, err); done {
			return o, err
		}
		key, arg := parseKey(ans)
		advance := func() {
			trail = append(trail, cur)
			if choosing {
				cur = -1
			} else {
				cur = rv.next()
			}
		}
		switch key {
		case "d":
			ok, err := rv.markDelete(ctx, e)
			if o, done := endOf(ctx, err); done {
				return o, err
			}
			if ok {
				advance()
			} else {
				full = false
			}
		case "k":
			ok, err := rv.markKeep(ctx, e)
			if o, done := endOf(ctx, err); done {
				return o, err
			}
			if ok {
				advance()
			} else {
				full = false
			}
		case "m":
			ok, err := rv.markMove(ctx, e)
			if o, done := endOf(ctx, err); done {
				return o, err
			}
			if ok {
				advance()
			} else {
				full = false
			}
		case "l":
			if err := rv.list(ctx, e); err != nil {
				if o, done := endOf(ctx, err); done {
					return o, err
				}
			}
			full = false
		case "o":
			rv.open(e)
			full = false
		case "s":
			rv.skip(e)
			advance()
		case "b":
			if len(trail) == 0 {
				t.Say("This is the first item you looked at.")
				full = false
				break
			}
			cur = trail[len(trail)-1]
			trail = trail[:len(trail)-1]
		case "j":
			i, err := rv.askJump(ctx, arg)
			if o, done := endOf(ctx, err); done {
				return o, err
			}
			if i < 0 {
				full = false
				break
			}
			trail = append(trail, cur)
			cur = i
		case "t":
			rv.printTable(e)
			full = false
		case "q":
			return outDone, nil
		case "?", "h", "help":
			rv.printHelp()
			full = false
		case "":
			t.Say("Type a letter, for example d, k or s. Type ? for help.")
			full = false
		default:
			// The number of an item ("4", "#4", "3a") goes to that item.
			if i, ok := findEntry(rv.es, ans); ok {
				trail = append(trail, cur)
				cur = i
				break
			}
			t.Say("Unknown choice " + quote(ans) + ". Type ? for help. To go to an item, type its number or j and its number, for example j 4.")
			full = false
		}
	}
}

// choose asks which item to change when no item is left to review. It
// returns the item's index, or -1 to finish.
func (rv *reviewer) choose(ctx context.Context, intro string, resumed bool) (int, outcome, bool, error) {
	t := rv.t
	rv.printTable(nil)
	finish := "finish"
	if resumed {
		finish = "see the summary again"
	}
	for {
		ans, err := rv.env.ask(ctx, intro+" [j] jump to an item to change it, [t] table, [q] or Enter to "+finish+": ")
		if o, done := endOf(ctx, err); done {
			return -1, o, true, err
		}
		key, arg := parseKey(ans)
		switch key {
		case "", "q":
			return -1, outDone, false, nil
		case "t":
			rv.printTable(nil)
		case "j":
			i, err := rv.askJump(ctx, arg)
			if o, done := endOf(ctx, err); done {
				return -1, o, true, err
			}
			if i >= 0 {
				return i, outDone, false, nil
			}
		case "?", "h", "help":
			rv.printHelp()
		default:
			if i, ok := findEntry(rv.es, ans); ok {
				return i, outDone, false, nil
			}
			t.Say("Type j and an item number (for example j 2), t, or q.")
		}
	}
}

// skip is [s]: nothing happens to the item. A delete or move mark is taken
// off; a Keep stays.
func (rv *reviewer) skip(e *entry) {
	t := rv.t
	wasMarked := e.marked()
	if wasMarked {
		e.Decision, e.MoveTo, e.snaps = core.Undecided, "", nil
	}
	e.skipped = true
	markGoesWith(rv.es)
	switch {
	case e.with != nil:
		t.Say(t.dim("Skipped "+e.num()+".") + " It is inside " + e.with.num() + ", which is marked to " + markVerb(e.with) + ", so it goes with " + e.with.num() + " unless you change " + e.with.num() + ".")
	case wasMarked:
		t.Say(t.dim("Skipped " + e.num() + ": it is no longer marked, so nothing will happen to it."))
	default:
		t.Say(t.dim("Skipped " + e.num() + "; nothing will happen to it."))
	}
}

// markVerb is what a marked entry is marked to do: "delete" or "move".
func markVerb(e *entry) string {
	if e.Decision == core.MarkMove {
		return "move"
	}
	return "delete"
}

// unmark takes the delete or move mark off e, as if it was skipped.
func (rv *reviewer) unmark(e *entry) {
	e.Decision, e.MoveTo, e.snaps, e.keptBefore, e.skipped = core.Undecided, "", nil, false, true
}

// holders lists the marked entries (other than e) that hold at least one of
// e's paths, with the given decision.
func (rv *reviewer) holders(e *entry, d core.Decision) []*entry {
	var out []*entry
	for _, o := range rv.es {
		if o != e && o.Decision == d && anyWithin(e.Item.Paths, o.Item.Paths) {
			out = append(out, o)
		}
	}
	return out
}

// names lists entries as "#1 Title, #2 Title".
func names(es []*entry) string {
	var parts []string
	for _, e := range es {
		parts = append(parts, e.num()+" "+e.Item.Title)
	}
	return strings.Join(parts, ", ")
}

// numbers lists entries as "#1 and #2".
func numbers(es []*entry) string {
	var parts []string
	for _, e := range es {
		parts = append(parts, e.num())
	}
	if len(parts) <= 1 {
		return strings.Join(parts, "")
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
}

// freeFromDelete makes sure e (about to be kept or moved by itself) is not
// inside an item marked to be deleted, which would delete it too. If it is,
// it explains and asks whether to take that mark off. It reports whether e
// may go ahead and returns release, which takes the mark off: the caller
// runs it only once e is really kept or marked, so a move that then gets no
// usable folder leaves every mark as it was.
func (rv *reviewer) freeFromDelete(ctx context.Context, e *entry, want string) (ok bool, release func(), err error) {
	outer := rv.holders(e, core.MarkDelete)
	if len(outer) == 0 {
		return true, func() {}, nil
	}
	t := rv.t
	t.Para("", t.yellow(e.num()+" is inside "+names(outer)+", which you marked to delete.")+
		" Deleting "+numbers(outer)+" deletes everything inside it, "+e.num()+" too. To "+want+" "+e.num()+", "+numbers(outer)+" must not be deleted.")
	yes, err := rv.env.yesNo(ctx, "Take the delete mark off "+numbers(outer)+" and "+want+" "+e.num()+"? [y/n]: ")
	if err != nil {
		return false, nil, err
	}
	if !yes {
		t.Say("Nothing changed: " + e.num() + " still goes with " + numbers(outer) + ".")
		return false, nil, nil
	}
	return true, func() {
		for _, o := range outer {
			rv.unmark(o)
		}
		t.Say(numbers(outer) + " " + plural(len(outer), "is", "are") + " no longer marked.")
	}, nil
}

// markKeep is [k].
func (rv *reviewer) markKeep(ctx context.Context, e *entry) (bool, error) {
	ok, release, err := rv.freeFromDelete(ctx, e, "keep")
	if !ok || err != nil {
		return false, err
	}
	release()
	e.Decision, e.keptBefore, e.skipped, e.MoveTo, e.snaps = core.Keep, false, false, "", nil
	t := rv.t
	if rv.opt.DryRun {
		t.Say(t.dim("Keeping " + e.num() + ". (This is a dry run, so askclean does not remember it for next time.)"))
	} else {
		t.Say(t.dim("Keeping " + e.num() + ". askclean will remember this next time."))
	}
	if movers := rv.holders(e, core.MarkMove); len(movers) > 0 {
		t.Para("", "Note: it is inside "+names(movers)+", which is marked to move, so it is moved to the other drive with it.")
	}
	return true, nil
}

// endOf maps a read error to how the review ends.
func endOf(ctx context.Context, err error) (outcome, bool) {
	switch {
	case err == nil:
		return outDone, false
	case isInterrupt(ctx, err):
		return outInterrupted, true
	case errors.Is(err, io.EOF):
		return outEOF, true
	}
	return outDone, true
}

func quote(s string) string { return "\"" + truncEnd(s, 20) + "\"" }

func (rv *reviewer) askJump(ctx context.Context, arg string) (int, error) {
	if arg == "" {
		a, err := rv.env.ask(ctx, "Jump to which item? (for example 4b): ")
		if err != nil {
			return -1, err
		}
		arg = a
	}
	i, ok := findEntry(rv.es, arg)
	if !ok {
		rv.t.Say("There is no item " + quote(arg) + ". The numbers are in the first column of the table.")
		return -1, nil
	}
	return i, nil
}

var reviewKeys = []string{
	"[d] delete", "[k] keep", "[m] move to another drive", "[l] list contents",
	"[o] open in file manager", "[s] skip", "[b] back", "[j] jump to an item",
	"[t] show table", "[q] finish reviewing", "[?] help",
}

func (rv *reviewer) printKeys() { rv.t.keys(reviewKeys) }

// keys prints key hints such as "[d] delete" two spaces apart, starting a
// new line instead of splitting a hint.
func (t *Term) keys(hints []string) {
	var line string
	for _, k := range hints {
		key, rest, _ := strings.Cut(k, " ")
		tok := t.bold(key) + " " + rest
		if line != "" && width(line)+2+width(tok) > t.Width() {
			t.Line(line)
			line = ""
		}
		if line != "" {
			line += "  "
		}
		line += tok
	}
	if line != "" {
		t.Line(line)
	}
}

func (rv *reviewer) printHelp() {
	t := rv.t
	tn := rv.env.trashName()
	del := "mark it to be deleted (it goes to the " + tn + " after you confirm at the end)"
	if rv.opt.Permanent {
		del = "mark it to be deleted for good (--permanent; you confirm with \"permanently\" at the end)"
	}
	rows := [][2]string{
		{"d", del},
		{"k", "keep it; askclean remembers this and skips it next time"},
		{"m", "mark it to be moved to a folder on another drive: askclean copies it, checks every file, then asks before deleting the original"},
		{"l", "list what is inside it (the 15 biggest things), or all of its paths"},
		{"o", "show it in Finder / Explorer / your file manager"},
		{"s", "skip it for now; nothing happens to it (if it was marked to be deleted or moved, the mark is taken off)"},
		{"b", "go back to the previous item"},
		{"j", "jump to an item by its number, for example \"j 4b\" (typing just the number works too)"},
		{"t", "show the whole table again"},
		{"q", "finish reviewing and see the summary"},
		{"?", "this help"},
	}
	t.Blank()
	for _, r := range rows {
		t.Field("  ", "["+r[0]+"]", 3, r[1], nil)
	}
	t.Para("  ", "Nothing changes while you review. At the end askclean shows the exact list of actions and does nothing until you type the confirmation word.")
}

// regenText explains Regenerates.
func regenText(r core.Regen) string {
	switch r {
	case core.RegenYes:
		return "yes"
	case core.RegenPartly:
		return "partly (some of it comes back, the rest is gone)"
	case core.RegenNo:
		return "no, it is gone for good"
	}
	return "unknown"
}

// riskText explains Risk. It says only what may be lost; whether the item
// comes back by itself is the "Comes back by itself" line (regenText), and
// the two must never contradict each other.
func riskText(r core.Risk) string {
	switch r {
	case core.RiskSafe:
		return "safe (nothing you need is lost; at most it costs some time to rebuild or download things again)"
	case core.RiskCaution:
		return "caution (you may lose something, such as logins, settings, offline data or a long download)"
	case core.RiskCareful:
		return "careful (personal, or cannot be recreated; only delete it if you are sure)"
	}
	return r.String()
}

// suggestionLine is askclean's suggestion in words.
func suggestionLine(it core.Item) string {
	s := it.Recommend.String()
	if it.AdviceOnly {
		s = "see advice (askclean does not delete this itself)"
	}
	if it.Reason != "" {
		s += ". " + it.Reason
	}
	return s
}

// fieldList prints a label followed by several values (paths), one per
// line, shortened in the middle to fit.
func (t *Term) fieldList(indent, label string, values []string) {
	avail := t.Width() - width(indent) - labelWidth - 1
	if avail < 24 {
		t.Line(indent + t.bold(label))
		for _, v := range values {
			t.Line(indent + "  " + truncMiddle(v, t.Width()-width(indent)-2))
		}
		return
	}
	for i, v := range values {
		head := strings.Repeat(" ", labelWidth)
		if i == 0 {
			head = t.bold(pad(label, labelWidth))
		}
		t.Line(indent + head + " " + truncMiddle(v, avail))
	}
}

// printNote prints everything the person needs to decide about e.
func (rv *reviewer) printNote(e *entry) {
	t := rv.t
	it := e.Item
	t.Blank()
	sz := humanSize(e.size())
	head := e.num() + "  " + itemCell(it)
	t.Line(t.bold(truncMiddle(head, t.Width()-width(sz)-2)) + "  " + t.bold(sz))
	const ind = "  "

	var shown []string
	for i, p := range it.Paths {
		if i == maxPathsShown && len(it.Paths) > maxPathsShown+1 {
			shown = append(shown, fmt.Sprintf("…and %d more ([l] shows all)", len(it.Paths)-maxPathsShown))
			break
		}
		shown = append(shown, rv.env.tilde(p))
	}
	label := "Path:"
	if len(it.Paths) > 1 {
		label = fmt.Sprintf("Paths (%d):", len(it.Paths))
	}
	t.fieldList(ind, label, shown)

	sizeText := humanSize(e.size())
	if e.size() < 0 {
		sizeText = "unknown (askclean could not read it)"
	} else if it.Files > 0 {
		sizeText += fmt.Sprintf(" in %d %s", it.Files, plural(int(it.Files), "file", "files"))
	}
	t.Field(ind, "Size:", labelWidth, sizeText, nil)
	t.Field(ind, "Part of:", labelWidth, groupText(rv.es, e), nil)
	t.Field(ind, "What it is:", labelWidth, it.What, nil)
	t.Field(ind, "If you delete it:", labelWidth, it.Effect, nil)
	t.Field(ind, "Comes back by itself:", labelWidth, regenText(it.Regenerates), nil)
	t.Field(ind, "Risk:", labelWidth, riskText(it.Risk), func(s string) string { return t.paintRisk(it.Risk, s) })
	t.Field(ind, "Suggestion:", labelWidth, suggestionLine(it), nil)
	t.Field(ind, "Advice:", labelWidth, it.Advice, nil)
	if it.Protected {
		t.Field(ind, "Protected:", labelWidth, lockMark+" "+it.ProtectedBy+". askclean will not delete or move it.", t.yellow)
	}
	for _, o := range rv.es {
		if o == e || !o.marked() || !anyWithin(it.Paths, o.Item.Paths) {
			continue
		}
		how := "deleted"
		if o.Decision == core.MarkMove {
			how = "moved"
		}
		t.Field(ind, "Goes with:", labelWidth, fmt.Sprintf("%s %s is marked to %s, and this is inside it, so this is %s with %s unless you change %s.",
			o.num(), o.Item.Title, markVerb(o), how, o.num(), o.num()), t.yellow)
	}
	for i, in := range e.inside {
		l := ""
		if i == 0 {
			l = "Inside it:"
		}
		t.Field(ind, l, labelWidth, fmt.Sprintf("%s %s (%s) is listed separately and not counted in this size. Deleting or moving this takes it along.",
			in.num(), in.Item.Title, humanSize(in.size())), nil)
	}
	if e.Decision != core.Undecided || e.skipped {
		t.Field(ind, "Your choice:", labelWidth, decisionText(e, rv.opt.Permanent), nil)
	}
	t.Blank()
}

// canMark explains why e cannot be marked, if it cannot.
func (rv *reviewer) canMark(e *entry, verb string) bool {
	t := rv.t
	it := e.Item
	if it.Protected {
		t.Para("", t.yellow(lockMark+" askclean will not "+verb+" "+e.num()+": it is protected ("+it.ProtectedBy+").")+" You can [k] keep it or [s] skip it.")
		return false
	}
	if it.AdviceOnly {
		t.Para("", "askclean does not "+verb+" "+e.num()+" itself; it needs an app's own command or administrator rights. Here is what to do instead:")
		if it.Advice != "" {
			t.Para("  ", it.Advice)
		}
		t.Para("", "You can [k] keep it or [s] skip it.")
		return false
	}
	return true
}

// snapshot records what each path is right now, so acting can make sure
// nothing was swapped in the meantime. It reports false if none of the paths
// exist any more.
func (rv *reviewer) snapshot(e *entry) bool {
	e.snaps = make([]pathSnap, len(e.Item.Paths))
	n := 0
	for i, p := range e.Item.Paths {
		e.snaps[i] = snapPath(p)
		if e.snaps[i].existed {
			n++
		}
	}
	if n == 0 {
		rv.t.Say("It is no longer there, so there is nothing to mark.")
		return false
	}
	if missing := len(e.Item.Paths) - n; missing > 0 {
		rv.t.Sayf("%d of its paths are no longer there and will be left out.", missing)
	}
	return true
}

// markDelete is [d].
func (rv *reviewer) markDelete(ctx context.Context, e *entry) (bool, error) {
	if !rv.canMark(e, "delete") {
		return false, nil
	}
	if ok, err := rv.confirmTakesAlong(ctx, e); !ok || err != nil {
		return false, err
	}
	if !rv.snapshot(e) {
		return false, nil
	}
	e.Decision, e.keptBefore, e.skipped, e.MoveTo = core.MarkDelete, false, false, ""
	t := rv.t
	if rv.opt.Permanent {
		t.Say(t.red("Marked "+e.num()+" to be deleted for good") + " (you confirm at the end).")
	} else {
		t.Say(t.red("Marked "+e.num()+" to be deleted") + " (it goes to the " + rv.env.trashName() + " after you confirm at the end).")
	}
	if movers := rv.holders(e, core.MarkMove); len(movers) > 0 {
		t.Para("", "Note: it is inside "+names(movers)+", which is marked to move, so it is moved to the other drive with it instead of being deleted.")
	}
	return true, nil
}

// confirmTakesAlong is asked before marking e to be deleted when e holds
// other items the person chose to keep or to move, or items askclean does
// not delete by itself (advice-only): deleting e deletes them too. Only an
// explicit yes goes ahead; the items kept or marked to move are then no
// longer kept or marked.
func (rv *reviewer) confirmTakesAlong(ctx context.Context, e *entry) (bool, error) {
	var decided, advice []*entry
	for _, o := range rv.es {
		if o == e || !anyWithin(o.Item.Paths, e.Item.Paths) {
			continue
		}
		switch {
		case o.Decision == core.Keep || o.Decision == core.MarkMove:
			decided = append(decided, o)
		case o.Item.AdviceOnly:
			advice = append(advice, o)
		}
	}
	if len(decided) == 0 && len(advice) == 0 {
		return true, nil
	}
	t := rv.t
	t.Para("", t.yellow("Deleting "+e.num()+" also deletes what is inside it:"))
	for _, o := range decided {
		what := "you chose to keep it"
		if o.Decision == core.MarkMove {
			what = "you marked it to move to " + rv.env.tilde(o.MoveTo)
		} else if o.keptBefore {
			what = "you chose to keep it last time"
		}
		t.Para("  ", o.num()+" "+o.Item.Title+" ("+humanSize(o.size())+"): "+what+".")
	}
	for _, o := range advice {
		t.Para("  ", o.num()+" "+o.Item.Title+" ("+humanSize(o.size())+"): askclean does not delete this by itself. "+o.Item.Advice)
	}
	q := "Mark " + e.num() + " to be deleted anyway, with everything inside it? [y/n]: "
	ok, err := rv.env.yesNo(ctx, q)
	if err != nil {
		return false, err
	}
	if !ok {
		t.Say("Nothing was marked.")
		return false, nil
	}
	for _, o := range decided {
		rv.unmark(o)
	}
	if len(decided) > 0 {
		t.Say(numbers(decided) + " " + plural(len(decided), "goes", "go") + " with " + e.num() + " now and " + plural(len(decided), "is", "are") + " no longer kept or marked by " + plural(len(decided), "itself", "themselves") + ".")
	}
	return true, nil
}

// markMove asks for the destination and marks e to be moved there.
func (rv *reviewer) markMove(ctx context.Context, e *entry) (bool, error) {
	if !rv.canMark(e, "move") {
		return false, nil
	}
	t := rv.t
	if len(e.Item.Paths) > 1 {
		t.Para("", fmt.Sprintf("%s is made of %d separate places, so askclean cannot move it as one. You can [d] delete it, or move one folder at a time with: askclean move <path> <destination-folder>",
			e.num(), len(e.Item.Paths)))
		return false, nil
	}
	if movers := rv.holders(e, core.MarkMove); len(movers) > 0 {
		t.Para("", e.num()+" is inside "+names(movers)+", which is marked to move, so it is moved with it. To move "+e.num()+" somewhere else, change "+numbers(movers)+" first.")
		return false, nil
	}
	ok, release, err := rv.freeFromDelete(ctx, e, "move")
	if !ok || err != nil {
		return false, err
	}
	src := e.Item.Paths[0]
	q := "Move it to which folder? (an existing folder on another drive, for example " + exampleDrive(rv.env.GOOS) + "; you can also drag the folder here"
	if rv.lastDest != "" {
		q += "; Enter = " + rv.env.tilde(rv.lastDest)
	}
	q += "): "
	ans, err := rv.env.ask(ctx, q)
	if err != nil {
		return false, err
	}
	if ans == "" {
		if rv.lastDest == "" {
			t.Say("No folder given; nothing was marked.")
			return false, nil
		}
		ans = rv.lastDest
	}
	// The room a copy needs is the length of every file (each hard link is
	// written again), not the space the item takes on this disk.
	sp := t.startSpinner("Measuring")
	need, linked, err := copyBytes(ctx, src)
	sp.Stop()
	if err != nil {
		if isInterrupt(ctx, err) {
			return false, err
		}
		need, linked = -1, 0
	}
	dest, err := rv.env.checkDest(src, ans, need)
	if err != nil {
		t.Para("", t.yellow(err.Error()))
		return false, nil
	}
	if linked > 0 {
		t.Para("", hardLinkNote(linked))
	}
	// A destination inside another checklist item could be deleted (or
	// moved) together with that item, taking the fresh copy with it.
	for _, o := range rv.es {
		if withinAny(dest, o.Item.Paths) {
			t.Para("", t.yellow(rv.env.tilde(dest)+" is inside "+o.num()+" "+o.Item.Title+" in this checklist, so the copy could be deleted along with it. Pick a folder that is not in the checklist."))
			return false, nil
		}
	}
	if !rv.snapshot(e) {
		return false, nil
	}
	release()
	e.Decision, e.keptBefore, e.skipped, e.MoveTo = core.MarkMove, false, false, dest
	rv.lastDest = dest
	t.Para("", t.cyan("Marked "+e.num()+" to be moved to "+rv.env.tilde(dest)+".")+
		" askclean copies it there, checks every file, and only then asks you about deleting the original.")
	return true, nil
}

// exampleDrive is an example of a folder on another drive, for prompts.
func exampleDrive(goos string) string {
	switch goos {
	case "darwin":
		return "/Volumes/MyDrive"
	case "windows":
		return `E:\Backup`
	}
	return "/media/you/MyDrive"
}

// unquoteTyped undoes what a terminal adds when a folder is dragged into it
// or a path is copied with quotes: matching quotes around it, and (outside
// Windows, where \ is the path separator) a backslash before spaces and
// other characters, as in My\ Drive.
func unquoteTyped(s, goos string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && (s[0] == '\'' && s[len(s)-1] == '\'' || s[0] == '"' && s[len(s)-1] == '"') {
		return s[1 : len(s)-1]
	}
	if goos == "windows" || !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// copyBytes adds up the length of every regular file under p, counting each
// hard link again, as a copy writes it again, and counts the files that have
// more than one name (linked). Links are not followed and entries that
// cannot be read are left out (the copy itself checks them).
func copyBytes(ctx context.Context, p string) (total, linked int64, err error) {
	n := 0
	err = filepath.WalkDir(p, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if d != nil && d.IsDir() && path != p {
				return fs.SkipDir
			}
			return nil
		}
		if n++; n%1024 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		if d.Type().IsRegular() {
			if info, err := d.Info(); err == nil {
				total += info.Size()
				if s := fileStat(info); s.ok && s.nlink > 1 {
					linked++
				}
			}
		}
		return nil
	})
	if err != nil {
		return 0, 0, err
	}
	return total, linked, ctx.Err()
}

// hardLinkNote tells the person that files with several names (hard links)
// are copied once per name.
func hardLinkNote(linked int64) string {
	return fmt.Sprintf("%d %s more than one name (hard links). The copy stores each name as a separate file, so it can take more room on the other drive than here, and the files there are no longer linked.",
		linked, plural(int(linked), "file here has", "files here have"))
}

// checkDest checks a destination folder for moving src there: it must
// exist, be a folder, not overlap src, be on another drive, and have room
// for need bytes (the length of every file to copy; -1 = not known). A path
// in quotes, or with backslash escapes as when a folder is dragged into the
// terminal, is understood too.
func (e *Env) checkDest(src, typed string, need int64) (string, error) {
	dest, err := e.expandArg(typed)
	if err != nil {
		return "", err
	}
	fi, err := os.Stat(dest)
	if err != nil {
		if u := unquoteTyped(typed, e.GOOS); u != typed {
			if d, uerr := e.expandArg(u); uerr == nil {
				if ufi, serr := os.Stat(d); serr == nil {
					dest, fi, err = d, ufi, nil
				}
			}
		}
	}
	if err != nil {
		return "", fmt.Errorf("that folder does not exist: %s", safeText(dest))
	}
	if !fi.IsDir() {
		return "", fmt.Errorf("that is not a folder: %s", safeText(dest))
	}
	if fsutil.IsWithin(dest, src) || fsutil.IsWithin(src, dest) {
		return "", fmt.Errorf("%s and %s overlap; pick a folder on another drive", e.tilde(dest), e.tilde(src))
	}
	same, err := e.SameVolume(src, dest)
	if err != nil {
		return "", fmt.Errorf("askclean could not tell which drive %s is on (%v), so it will not move anything there", e.tilde(dest), err)
	}
	if same {
		return "", fmt.Errorf("%s is on the same drive as %s, so moving it there would free no space. Pick a folder on another drive (for example a USB drive)", e.tilde(dest), e.tilde(src))
	}
	// The same margin the copy itself asks for before it starts (about 5%
	// and 10 MB for the drive's own bookkeeping), so a destination accepted
	// here is not refused after the person said yes.
	if need > 0 {
		need += need/20 + 10<<20
	}
	if ds, err := e.FreeSpace(dest); err == nil && need > 0 && ds.Free < need {
		return "", fmt.Errorf("there is only %s free on that drive, and this needs about %s", fsutil.Human(ds.Free), fsutil.Human(need))
	}
	return dest, nil
}

// list shows the biggest things inside e, or all its paths.
func (rv *reviewer) list(ctx context.Context, e *entry) error {
	t := rv.t
	paths := e.Item.Paths
	if len(paths) > 1 {
		t.Sayf("%s has %d paths:", e.num(), len(paths))
		for _, p := range paths {
			for i, piece := range hardWrap(rv.env.tilde(p), t.Width()-4) {
				if i == 0 {
					t.Line("  " + piece)
				} else {
					t.Line("    " + piece)
				}
			}
		}
		return nil
	}
	return rv.env.listInside(ctx, paths[0])
}

// listInside prints the 15 biggest things directly inside p.
func (e *Env) listInside(ctx context.Context, p string) error {
	t := e.Term
	fi, err := os.Lstat(p)
	if err != nil {
		t.Say("It is no longer there.")
		return nil
	}
	if !fi.IsDir() {
		t.Line("It is a single file: " + truncMiddle(e.tilde(p), t.Width()-30) + " (" + fsutil.Human(fi.Size()) + ")")
		return nil
	}
	sp := t.startSpinner("Measuring")
	ents, err := e.Scan.Largest(ctx, p, 15)
	sp.Stop()
	if err != nil {
		if isInterrupt(ctx, err) {
			return err
		}
		if errors.Is(err, fs.ErrPermission) {
			t.Say("askclean is not allowed to look inside it.")
			if e.GOOS == "darwin" {
				t.Para("", "macOS keeps some folders private. To let askclean look inside, open System Settings > Privacy & Security > Full Disk Access and turn it on for your terminal app, then run askclean again.")
			}
			return nil
		}
		t.Say("Could not list it: " + safeText(err.Error()))
		return nil
	}
	if len(ents) == 0 {
		t.Say("It is empty.")
		return nil
	}
	t.Line("The biggest things inside " + truncMiddle(e.tilde(p), t.Width()-30) + ":")
	var unreadable int64
	for _, en := range ents {
		name := filepath.Base(en.Path)
		if en.IsDir {
			name += string(filepath.Separator)
		}
		sz := padLeft(fsutil.Human(en.Size.Allocated), 8)
		t.Line("  " + sz + "  " + truncMiddle(name, t.Width()-12))
		unreadable += en.Size.Errors
	}
	if unreadable > 0 {
		t.Sayf("  (%d %s inside could not be read)", unreadable, plural(int(unreadable), "entry", "entries"))
	}
	return nil
}

func (rv *reviewer) open(e *entry) {
	t := rv.t
	p := e.Item.Paths[0]
	if err := rv.env.Open(p); err != nil {
		t.Say("Could not open it: " + err.Error())
		return
	}
	if len(e.Item.Paths) > 1 {
		t.Sayf("Showing the first of its %d paths in your file manager.", len(e.Item.Paths))
		return
	}
	t.Say("Shown in your file manager.")
}
