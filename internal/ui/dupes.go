package ui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/Z4K10-AI/askclean/internal/dupes"
	"github.com/Z4K10-AI/askclean/internal/fsutil"
)

// dupState is what the person decided for a group of identical files.
type dupState int

const (
	dupUndecided dupState = iota
	dupMarked             // keep one copy and delete the copies in del
	dupKeepAll
	dupSkipped
)

// dupGroup is one set of identical files and the person's choice.
type dupGroup struct {
	num   int
	g     dupes.Group
	state dupState
	keep  int   // dupMarked: index into g.Paths of the copy to keep
	del   []int // dupMarked: indexes of the copies to delete
	est   int64 // dupMarked: about how much deleting them frees
	// snaps is what each copy was once the person had chosen (see
	// pathSnap), checked again right before each deletion.
	snaps []pathSnap
}

// choice is the group's decision in a few words, for the list of groups.
func (d *dupGroup) choice() string {
	switch d.state {
	case dupMarked:
		return fmt.Sprintf("keep [%d], delete %d", d.keep+1, len(d.del))
	case dupKeepAll:
		return "keep all"
	case dupSkipped:
		return "skipped"
	}
	return "-"
}

// Dupes is `askclean dupes <folder>...`: find identical files, let the
// person pick which copy to keep in each group, then delete the extra copies
// after confirmation. The copy being kept is never deleted, and right before
// each deletion both files are read again to make sure they are still
// identical and are not one file seen twice.
func Dupes(ctx context.Context, env *Env, opt Options, folders []string) error {
	t := env.Term
	if len(folders) == 0 {
		return &UsageError{Msg: "dupes needs at least one folder, for example: askclean dupes ~/Pictures"}
	}
	var roots []string
	for _, f := range folders {
		p, err := env.expandArg(f)
		if err != nil {
			return err
		}
		if _, err := os.Stat(p); err != nil {
			return fmt.Errorf("cannot read %s: %w", p, err)
		}
		roots = append(roots, p)
	}
	t.Say(t.bold(Promise))
	if opt.DryRun {
		t.Say(t.yellow("DRY RUN: askclean shows what it would do and changes nothing."))
	}
	prot, err := env.LoadProtect()
	if err != nil {
		return fmt.Errorf("cannot read your protected list: %w", err)
	}
	env.showProblems(prot)
	spaceAt := spaceDir(roots[0])
	before, berr := env.FreeSpace(spaceAt)

	if !t.IsTerminal() {
		t.Say("Looking for identical files (this only reads) …")
	}
	sp := t.startSpinner("Looking for identical files")
	groups, err := env.Scan.Dupes(ctx, roots, dupes.Options{MinSize: opt.MinSize, Progress: sp.Update})
	elapsed := sp.Stop()
	if err != nil {
		if isInterrupt(ctx, err) {
			t.Say("Interrupted. Nothing was changed.")
			return ErrInterrupted
		}
		return err
	}
	minSize := opt.MinSize
	if minSize <= 0 {
		minSize = dupes.DefaultMinSize
	}
	if len(groups) == 0 {
		t.Sayf("No identical files found (files of %s or more were compared, in %s).", fsutil.Human(minSize), elapsed.Round(1e8))
		return nil
	}
	var wasted, est int64
	dgs := make([]*dupGroup, len(groups))
	for i, g := range groups {
		dgs[i] = &dupGroup{num: i + 1, g: g, keep: -1}
		wasted += g.Wasted()
		for _, p := range g.Paths[1:] {
			n, _ := freedBy(p, g.Size)
			est += n
		}
	}
	t.Blank()
	t.Say(t.bold(fmt.Sprintf("Found %d %s of identical files; the extra copies take %s.",
		len(groups), plural(len(groups), "group", "groups"), fsutil.Human(wasted))))
	if est < wasted-wasted/10 {
		t.Para("", fmt.Sprintf("Deleting them would free only about %s: some copies share their space on the disk with another file, take less space than their length, or have other names (each group says which).", fsutil.Human(est)))
	}

	pairs := folderCopies(dgs, minSize)
	env.showFolderCopies(pairs, minSize)

	start, resumed := 0, false
	for {
		out, last, err := env.reviewDupes(ctx, dgs, pairs, prot, start, resumed)
		switch out {
		case outInterrupted:
			t.Say("Interrupted. Nothing was changed.")
			return ErrInterrupted
		case outEOF:
			t.Say("The input ended, so askclean stops here. Nothing was changed.")
			return nil
		}
		if err != nil {
			return err
		}

		var plan []*dupGroup
		for _, d := range dgs {
			if d.state == dupMarked && len(d.del) > 0 {
				d.snaps = make([]pathSnap, len(d.g.Paths))
				for j, p := range d.g.Paths {
					d.snaps[j] = snapPath(p)
				}
				plan = append(plan, d)
			}
		}
		if len(plan) == 0 {
			t.Blank()
			t.Say("Nothing is marked, so nothing will change.")
			return nil
		}
		a := newActor(env, opt, prot)
		a.spaceAt = spaceAt
		env.printDupesSummary(plan, opt)
		if opt.DryRun {
			t.Blank()
			t.Say(t.yellow("DRY RUN: this is exactly what askclean would do. Nothing was changed."))
			return nil
		}
		ok, back, err := a.confirmOrBack(ctx)
		if err != nil && isInterrupt(ctx, err) {
			t.Say("Interrupted. Nothing was changed.")
			return ErrInterrupted
		}
		if back {
			start, resumed = last, true
			continue
		}
		if !ok {
			t.Say("Cancelled. Nothing was changed.")
			return nil
		}
		env.deleteDupes(ctx, a, plan)
		a.finish(before, berr)
		if a.interrupted {
			return ErrInterrupted
		}
		return nil
	}
}

// deleteDupes deletes the approved extra copies, group by group.
func (e *Env) deleteDupes(ctx context.Context, a *actor, plan []*dupGroup) {
	t := e.Term
	t.Blank()
	for gi, d := range plan {
		if ctx.Err() != nil {
			a.interrupted = true
			for _, rest := range plan[gi:] {
				a.notDone = append(a.notDone, fmt.Sprintf("#%d: not done (stopped)", rest.num))
			}
			return
		}
		keep := d.g.Paths[d.keep]
		t.fullPath("", t.bold(fmt.Sprintf("#%d", d.num))+" keeping ", e.tilde(keep))
		allOK := true
		for _, i := range d.del {
			if ctx.Err() != nil {
				allOK = false
				break
			}
			extra := d.g.Paths[i]
			// Right before every attempt (also a retry after the Trash
			// failed, or a permanent delete instead), the kept copy must
			// still be there and both must still be identical.
			still := func() (bool, string) { return e.stillDuplicate(ctx, d.g, keep, extra) }
			r := a.deleteOne(ctx, extra, d.g.Size, d.snaps[i], still)
			if !r.ok {
				allOK = false
				continue
			}
			// If the two were one file seen twice in a way no check could
			// tell, the kept copy went with it. Say so at once, say where it
			// is, and stop: the other groups may be the same.
			if _, err := os.Lstat(keep); err != nil {
				msg := "The copy you keep, " + e.tilde(keep) + ", is gone too: it was probably the same file as " + e.tilde(extra) + ", seen twice."
				if r.where != "" {
					msg += " It is in the " + e.trashName() + " (" + e.tilde(r.where) + "): put it back from there."
				} else if a.opt.Permanent || strings.HasPrefix(r.text, "deleted permanently") {
					msg += " It was deleted permanently."
				}
				t.Para("  ", t.red("Warning: ")+msg+" askclean deletes nothing more.")
				a.log("kept-copy-gone", keep, d.g.Size, "gone after deleting "+extra+" ("+r.where+")")
				a.notDone = append(a.notDone, fmt.Sprintf("#%d: the copy you keep disappeared when %s was deleted (see above)", d.num, e.tilde(extra)))
				for _, rest := range plan[gi+1:] {
					a.notDone = append(a.notDone, fmt.Sprintf("#%d: not done (askclean stopped after the warning above)", rest.num))
				}
				return
			}
		}
		if allOK {
			a.done++
		} else {
			a.notDone = append(a.notDone, fmt.Sprintf("#%d: some copies were not deleted (see above)", d.num))
		}
	}
	if ctx.Err() != nil {
		a.interrupted = true
	}
}

// dupKeys are the answers in the duplicates review.
func dupKeys(n int) []string {
	return []string{
		fmt.Sprintf("[1-%d] keep that copy and delete the others", n), "[a] keep all", "[s] skip",
		"[b] back", "[j] jump to a group", "[t] show the list", "[q] finish", "[?] help",
	}
}

// copyNumber reads an answer that is the number of a copy ("2" or "#2").
func copyNumber(ans string) (int, bool) {
	k, err := strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(ans), "#"))
	return k, err == nil
}

// reviewDupes asks, group by group, which copy to keep, starting with the
// group at index start (resumed: coming back from the summary). It returns
// how the review ended and the index of the last group shown.
func (e *Env) reviewDupes(ctx context.Context, dgs []*dupGroup, pairs []*folderPair, prot Protector, start int, resumed bool) (outcome, int, error) {
	t := e.Term
	next := func() int {
		for i, d := range dgs {
			if d.state == dupUndecided {
				return i
			}
		}
		return -1
	}
	cur, last := start, start
	var trail []int
	if resumed {
		// [b] goes back one group at a time from where the person was.
		for i := 0; i < start; i++ {
			trail = append(trail, i)
		}
		t.Blank()
		t.Para("", "Back to the groups. Your choices are kept: change any of them ([b] back, [j] jump to a group), then [q] shows the summary again.")
	}
	full := true
	for {
		if cur < 0 || cur >= len(dgs) {
			return outDone, last, nil
		}
		last = cur
		d := dgs[cur]
		n := len(d.g.Paths)
		pair := pairOf(d, pairs)
		if full {
			e.printDupesTable(dgs, cur)
			e.showDupGroup(d, len(dgs), prot)
			if pair != nil {
				t.Para("      ", "These two folders are copies of each other: [f 1] or [f 2] keeps every file in that copy's folder and deletes their copies in the other folder.")
			}
		}
		full = true
		keys := dupKeys(n)
		if pair != nil {
			keys = append(keys, "[f 1-2] keep that copy's whole folder")
		}
		t.keys(keys)
		ans, err := e.ask(ctx, fmt.Sprintf("Your choice for #%d: ", d.num))
		if o, done := endOf(ctx, err); done {
			return o, last, err
		}
		advance := func() {
			trail = append(trail, cur)
			cur = next()
		}
		if k, ok := copyNumber(ans); ok {
			if k < 1 || k > n {
				t.Sayf("Pick a number from 1 to %d.", n)
				full = false
				continue
			}
			if e.markKeepCopy(d, k-1, prot) {
				advance()
			} else {
				full = false
			}
			continue
		}
		key, arg := parseKey(ans)
		switch key {
		case "a", "k":
			d.state, d.keep, d.del, d.est = dupKeepAll, -1, nil, 0
			t.Say(t.dim("Keeping all copies."))
			advance()
		case "s":
			d.state, d.keep, d.del, d.est = dupSkipped, -1, nil, 0
			t.Say(t.dim("Skipped; nothing in this group will be deleted."))
			advance()
		case "b":
			if len(trail) == 0 {
				t.Say("This is the first group you looked at.")
				full = false
				break
			}
			cur = trail[len(trail)-1]
			trail = trail[:len(trail)-1]
		case "j":
			if arg == "" {
				a, err := e.ask(ctx, fmt.Sprintf("Jump to which group? (1 to %d): ", len(dgs)))
				if o, done := endOf(ctx, err); done {
					return o, last, err
				}
				arg = a
			}
			k, ok := copyNumber(arg)
			if !ok || k < 1 || k > len(dgs) {
				t.Say("There is no group " + quote(arg) + ". The groups are numbered 1 to " + strconv.Itoa(len(dgs)) + ".")
				full = false
				break
			}
			trail = append(trail, cur)
			cur = k - 1
		case "t":
			e.printDupesTable(dgs, cur)
			full = false
		case "f":
			k, ok := copyNumber(arg)
			if pair == nil || !ok || k < 1 || k > n {
				t.Say("[f] works in a group from two folders that are copies of each other, with a copy's number (for example f 1).")
				full = false
				break
			}
			keepDir := filepath.Dir(d.g.Paths[k-1])
			m := e.keepFolder(dgs, pair, keepDir, prot)
			t.Say(t.dim(fmt.Sprintf("Marked %d %s: keeping the files in %s.", m, plural(m, "group", "groups"), e.tilde(keepDir))))
			advance()
		case "q":
			return outDone, last, nil
		case "?", "h", "help":
			t.Para("  ", "Type the number of the copy you want to keep; askclean then marks every other copy in this group to be deleted (to the "+e.trashName()+" unless you used --permanent). [a] keeps all copies, [s] skips this group, [f] and a copy's number (in a group from two folders that are copies of each other) keeps that copy's whole folder, [b] goes back to the group before, [j] and a number goes to that group (for example j 4), [t] shows the list of groups with your choices, and [q] finishes and shows the summary. You can change a choice by going back to its group. Nothing changes until you confirm at the end.")
			full = false
		case "":
			t.Say("Type a number, a, s or q. Type ? for help.")
			full = false
		default:
			t.Say("Unknown choice " + quote(ans) + ". Type ? for help.")
			full = false
		}
	}
}

// markKeepCopy marks every copy in d except the one at index keep to be
// deleted, leaving out copies that are protected, cannot be read, or might
// be the kept copy itself seen a second time. It reports whether the group
// is decided.
func (e *Env) markKeepCopy(d *dupGroup, keep int, prot Protector) bool {
	t := e.Term
	paths := d.g.Paths
	ki, err := os.Lstat(paths[keep])
	if err != nil || !ki.Mode().IsRegular() {
		t.Para("", fmt.Sprintf("[%d] is no longer there or is no longer a plain file, so it cannot be the copy you keep. Pick another one.", keep+1))
		return false
	}
	var del []int
	var est int64
	for j, p := range paths {
		if j == keep {
			continue
		}
		if blocked, _ := prot.Check(p); blocked {
			continue // said when the group was shown
		}
		xi, err := os.Lstat(p)
		if err != nil {
			t.Para("", fmt.Sprintf("[%d] cannot be read any more, so it is not marked.", j+1))
			continue
		}
		if os.SameFile(ki, xi) {
			t.Para("", fmt.Sprintf("[%d] is the same file as [%d], so it is not marked: deleting it would delete the copy you keep.", j+1, keep+1))
			continue
		}
		if same, why := maybeOneFile(paths[keep], p, ki, xi); same {
			t.Para("", t.yellow(fmt.Sprintf("[%d] is not marked:", j+1))+" "+why+".")
			continue
		}
		del = append(del, j)
		n, _ := freedBy(p, d.g.Size)
		est += n
	}
	if len(del) == 0 {
		d.state, d.keep, d.del, d.est = dupKeepAll, -1, nil, 0
		t.Say("None of the other copies can be deleted, so all copies are kept.")
		return true
	}
	d.state, d.keep, d.del, d.est = dupMarked, keep, del, est
	t.Say(t.red(fmt.Sprintf("Marked %d %s to delete", len(del), plural(len(del), "copy", "copies"))) + fmt.Sprintf("; keeping [%d].", keep+1))
	return true
}

// showDupGroup prints one group: every copy with its size, time and full
// path (never shortened: copies often differ only in one folder in the
// middle), what is protected, and copies whose deletion frees less than
// their length.
func (e *Env) showDupGroup(d *dupGroup, total int, prot Protector) {
	t := e.Term
	t.Blank()
	t.Say(t.bold(fmt.Sprintf("#%d of %d: %d identical copies, %s each (%s extra)",
		d.num, total, len(d.g.Paths), fsutil.Human(d.g.Size), fsutil.Human(d.g.Wasted()))))
	var notes []string
	for j, p := range d.g.Paths {
		when := "(cannot read)"
		if fi, err := os.Lstat(p); err == nil {
			when = fi.ModTime().Format("2006-01-02 15:04")
		}
		head := fmt.Sprintf("  [%d] %s  %s", j+1, padLeft(fsutil.Human(d.g.Size), 7), when)
		if j == 0 {
			head += t.dim("  (suggested to keep)")
		}
		if d.state == dupMarked {
			switch {
			case j == d.keep:
				head += "  " + t.green("keep")
			case slices.Contains(d.del, j):
				head += "  " + t.red("delete")
			}
		}
		t.Line(head)
		shown := e.tilde(p)
		if blocked, why := prot.Check(p); blocked {
			shown = lockMark + " " + shown
			notes = append(notes, fmt.Sprintf("[%d] is protected (%s), so it will not be deleted.", j+1, why))
		}
		t.fullPath("      ", "", shown)
		if n, why := freedBy(p, d.g.Size); why != "" {
			notes = append(notes, fmt.Sprintf("Deleting [%d] frees only about %s: %s.", j+1, fsutil.Human(n), why))
		}
		if c := dupes.Caution(p); c != "" {
			notes = append(notes, fmt.Sprintf("[%d] %s", j+1, safeText(c)))
		}
	}
	for _, s := range notes {
		t.Para("      ", s)
	}
	if d.state != dupUndecided {
		t.Para("  ", "Your choice: "+d.choice()+". Type another answer to change it.")
	}
}

// printDupesTable prints the list of groups with the choices made so far
// (around the current group when there are many) and the running total.
func (e *Env) printDupesTable(dgs []*dupGroup, cur int) {
	t := e.Term
	const window = 20
	from, to := 0, len(dgs)
	if len(dgs) > window {
		from = max(0, cur-5)
		to = from + window
		if to > len(dgs) {
			to = len(dgs)
			from = to - window
		}
	}
	numW, sizeW, choiceW := 0, 0, 0
	for _, d := range dgs[from:to] {
		numW = max(numW, width(fmt.Sprintf("#%d", d.num)))
		sizeW = max(sizeW, width(fmt.Sprintf("%d × %s", len(d.g.Paths), fsutil.Human(d.g.Size))))
		choiceW = max(choiceW, width(d.choice()))
	}
	t.Blank()
	if from > 0 {
		t.Linef("  …%d earlier %s", from, plural(from, "group", "groups"))
	}
	for i := from; i < to; i++ {
		d := dgs[i]
		mark := "  "
		if i == cur {
			mark = t.bold(">") + " "
		}
		choice := pad(d.choice(), choiceW)
		switch d.state {
		case dupMarked:
			choice = t.red(choice)
		case dupKeepAll, dupSkipped:
			choice = t.dim(choice)
		}
		left := mark + pad(fmt.Sprintf("#%d", d.num), numW) + "  " +
			padLeft(fmt.Sprintf("%d × %s", len(d.g.Paths), fsutil.Human(d.g.Size)), sizeW) + "  " + choice + "  "
		name := safeText(filepath.Base(d.g.Paths[0]))
		t.Line(left + truncMiddle(name, t.Width()-width(left)))
	}
	if to < len(dgs) {
		t.Linef("  …and %d more %s", len(dgs)-to, plural(len(dgs)-to, "group", "groups"))
	}
	copies, groups := 0, 0
	var freed int64
	for _, d := range dgs {
		if d.state == dupMarked {
			groups++
			copies += len(d.del)
			freed += d.est
		}
	}
	t.Line(t.bold(fmt.Sprintf("Marked: %d %s in %d %s, about %s will be freed",
		copies, plural(copies, "copy", "copies"), groups, plural(groups, "group", "groups"), fsutil.Human(freed))))
}

func (e *Env) printDupesSummary(plan []*dupGroup, opt Options) {
	t := e.Term
	t.Blank()
	if opt.DryRun {
		t.Say(t.bold(t.yellow("DRY RUN")) + t.bold(": here is exactly what askclean would do."))
	} else {
		t.Say(t.bold("Here is exactly what askclean will do:"))
	}
	verb := "move to the " + e.trashName()
	if opt.Permanent {
		verb = "delete PERMANENTLY"
	}
	var total int64
	n := 0
	for _, d := range plan {
		t.Blank()
		t.fullPath("  ", fmt.Sprintf("#%-3d keep: ", d.num), e.tilde(d.g.Paths[d.keep]))
		for _, i := range d.del {
			p := d.g.Paths[i]
			// Space freed is the space only this copy takes on the disk.
			freed, why := freedBy(p, d.g.Size)
			sz := fsutil.Human(d.g.Size)
			if why != "" {
				sz += ", frees about " + fsutil.Human(freed)
			}
			t.fullPath("       ", t.red(verb)+" ("+sz+"): ", e.tilde(p))
			if why != "" {
				t.Para("         ", "It frees only about "+fsutil.Human(freed)+": "+why+".")
			}
			total += freed
			n++
		}
	}
	t.Blank()
	t.Say(t.bold(fmt.Sprintf("Total: %d %s, about %s will be freed.", n, plural(n, "copy", "copies"), fsutil.Human(total))))
	if !opt.Permanent {
		t.Para("", "Copies moved to the "+e.trashName()+" keep using space until you empty it.")
	}
	t.Para("", "Right before each deletion askclean reads both files again and only deletes the extra copy if it is still identical to the one you keep.")
}

// stillDuplicate re-checks, right before deleting extra, that the copy
// being kept still exists, that the two are not one file seen twice, and
// that both are still byte-for-byte identical (both are hashed again). It
// never approves deleting the kept copy itself.
func (e *Env) stillDuplicate(ctx context.Context, g dupes.Group, keep, extra string) (bool, string) {
	if fsutil.SamePath(keep, extra) {
		return false, "it is the copy you keep"
	}
	ki, err := os.Lstat(keep)
	if err != nil || !ki.Mode().IsRegular() {
		return false, "the copy you keep (" + e.tilde(keep) + ") is no longer there or is no longer a plain file"
	}
	xi, err := os.Lstat(extra)
	if err != nil {
		return false, "it is no longer there"
	}
	if !xi.Mode().IsRegular() {
		return false, "it is no longer a plain file"
	}
	if os.SameFile(ki, xi) {
		return false, "it is the same file as the one you keep (deleting it would delete your copy)"
	}
	if same, why := maybeOneFile(keep, extra, ki, xi); same {
		return false, why
	}
	if ki.Size() != g.Size || xi.Size() != g.Size {
		return false, "its size changed since the scan"
	}
	hk, err := hashFile(ctx, keep, ki)
	if err != nil {
		return false, "could not read the copy you keep: " + safeText(err.Error())
	}
	hx, err := hashFile(ctx, extra, xi)
	if err != nil {
		return false, "could not read it: " + safeText(err.Error())
	}
	if hk != hx {
		return false, "it is no longer identical to the copy you keep"
	}
	if g.Hash != "" && !strings.EqualFold(hk, g.Hash) {
		return false, "its content changed since the scan"
	}
	return true, ""
}

// hashFile returns the SHA-256 of a regular file, making sure the file it
// opened is the one described by info (not something swapped in).
func hashFile(ctx context.Context, path string, info os.FileInfo) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !os.SameFile(fi, info) {
		return "", errors.New("the file changed while askclean was checking it")
	}
	h := sha256.New()
	buf := make([]byte, 1<<20)
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n, rerr := f.Read(buf)
		h.Write(buf[:n])
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return "", rerr
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
