package ui

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/Z4K10-AI/askclean/internal/core"
	"github.com/Z4K10-AI/askclean/internal/fsutil"
	"github.com/Z4K10-AI/askclean/internal/protect"
	"github.com/Z4K10-AI/askclean/internal/rules"
	"github.com/Z4K10-AI/askclean/internal/scan"
)

// ScanReport is `askclean scan [path]`: a read-only report. It never asks
// anything and never changes anything.
func ScanReport(ctx context.Context, env *Env, opt Options, path string) error {
	t := env.Term
	if env.Home == "" {
		return errors.New("cannot find your home folder")
	}
	root := env.Home
	if path != "" {
		p, err := env.expandArg(path)
		if err != nil {
			return err
		}
		fi, err := os.Stat(p)
		if err != nil {
			return fmt.Errorf("cannot read %s: %w", p, err)
		}
		if !fi.IsDir() {
			return fmt.Errorf("%s is not a folder", p)
		}
		root = p
	}
	extra, err := env.extraRoots(opt.Paths)
	if err != nil {
		return err
	}
	t.Say(t.bold(Promise) + " This report only reads.")
	disk, derr := env.FreeSpace(root)
	if derr == nil {
		label := "Your disk: "
		if path != "" {
			label = "Disk holding " + env.tilde(root) + ": "
		}
		t.Say(label + diskLine(disk))
		if last, ok := env.loadSizes(); ok && path == "" {
			if s := env.forecastText(last, disk); s != "" {
				t.Para("", t.yellow(s))
			}
		}
	}
	prot, err := env.LoadProtect()
	if err != nil {
		return fmt.Errorf("cannot read your protected list: %w", err)
	}
	env.showProblems(prot)
	t.Blank()

	projectRoots := scanRoots(env.Home, extra)
	unknownRoots := projectRoots
	if path != "" {
		projectRoots = scanRoots(root, extra)
		unknownRoots = projectRoots
	}
	// "Biggest folders" measures the same tree again. Measure it while the
	// items are being looked for, not after: the two walks overlap instead
	// of adding up (the second mostly reads what the first just cached).
	big := env.startLargest(ctx, root)
	defer big.stop()
	types := env.startTypes(ctx, root)
	defer types.stop()
	var space *spaceJob // where the whole disk's used space goes
	if path == "" {
		space = env.startSpace(ctx)
		defer space.stop()
	}
	items, err := env.scanItems(ctx, opt, projectRoots, unknownRoots)
	if err != nil {
		if isInterrupt(ctx, err) {
			t.Say("Interrupted.")
			return ErrInterrupted
		}
		return err
	}
	if path != "" {
		var in []core.Item
		hidden := 0
		for _, it := range items {
			if withinAnyRoot(it.Paths, unknownRoots) {
				in = append(in, it)
			} else {
				hidden++
			}
		}
		items = in
		if hidden > 0 {
			t.Sayf("(%d known %s outside %s %s not shown.)", hidden, plural(hidden, "item", "items"), env.tilde(root), plural(hidden, "is", "are"))
		}
	}
	es := buildEntries(prot.Apply(items))
	t.Blank()
	if len(es) == 0 {
		t.Say("askclean found nothing big enough to list.")
	} else {
		t.Say(t.bold("What askclean found, biggest first:"))
		t.printTable(es, tableOpts{})
		var total int64
		for _, e := range es {
			if e.size() > 0 {
				total += e.size()
			}
		}
		t.Say(t.bold(fmt.Sprintf("%d %s, %s in total.", len(es), plural(len(es), "item", "items"), fsutil.Human(total))))
		t.Para("", "To go through them one by one and choose what to do, run: askclean")
	}
	if prev, ok := env.loadSizes(); ok { // only read: this report never writes
		env.showGrowth(prev, items)
	}
	if hist, err := env.readHistory(); err == nil {
		env.showCameBack(hist, items)
	}

	t.Blank()
	sp := t.startSpinner("Measuring")
	ents, err := big.wait()
	sp.Stop()
	if err != nil {
		if isInterrupt(ctx, err) {
			t.Say("Interrupted.")
			return ErrInterrupted
		}
		t.Say("Could not measure the folders in " + env.tilde(root) + ": " + err.Error())
		return nil
	}
	t.Line(t.bold("Biggest folders in " + truncMiddle(env.tilde(root), t.Width()-30) + ":"))
	home := sumSizes(ents) // all of root
	unreadable := home.Errors
	for i, en := range ents {
		if i >= 15 {
			break
		}
		name := filepath.Base(en.Path)
		if en.IsDir {
			name += string(filepath.Separator)
		}
		t.Line("  " + padLeft(fsutil.Human(en.Size.Allocated), 8) + "  " + truncMiddle(name, t.Width()-12))
	}
	if len(ents) == 0 {
		t.Line("  (it is empty)")
	}
	if unreadable > 0 {
		t.Blank()
		t.Para("", fmt.Sprintf("%d %s could not be read, so some sizes may be larger than shown.", unreadable, plural(int(unreadable), "folder or file", "folders or files")))
		if env.GOOS == "darwin" {
			t.Para("", "macOS keeps some folders private. To include them, open System Settings > Privacy & Security > Full Disk Access and turn it on for your terminal app.")
		}
	}
	if err := env.showTypes(ctx, root, types); err != nil {
		t.Say("Interrupted.")
		return ErrInterrupted
	}
	if space != nil && derr == nil {
		if err := env.showSpace(ctx, disk.Used(), home, space); err != nil {
			t.Say("Interrupted.")
			return ErrInterrupted
		}
	}
	return nil
}

// largestJob is a scan.Largest running in the background.
type largestJob struct {
	cancel context.CancelFunc
	wg     sync.WaitGroup
	ents   []scan.Entry
	err    error
}

// startLargest starts measuring the biggest things in root (read-only).
func (e *Env) startLargest(ctx context.Context, root string) *largestJob {
	ctx, cancel := context.WithCancel(ctx)
	j := &largestJob{cancel: cancel}
	j.wg.Add(1)
	go func() {
		defer j.wg.Done()
		j.ents, j.err = e.Scan.Largest(ctx, root, 0) // all of them: their sizes add up to root's
	}()
	return j
}

// wait returns the result once the measuring has finished.
func (j *largestJob) wait() ([]scan.Entry, error) {
	j.wg.Wait()
	return j.ents, j.err
}

// stop ends the measuring if it is still running and waits for it.
func (j *largestJob) stop() {
	j.cancel()
	j.wg.Wait()
}

func withinAnyRoot(paths, roots []string) bool {
	for _, p := range paths {
		if withinAny(p, roots) {
			return true
		}
	}
	return false
}

// Move is `askclean move <path> <destination-folder>`: copy, verify, then
// ask before deleting the original.
func Move(ctx context.Context, env *Env, opt Options, src, destDir string) error {
	t := env.Term
	s, err := env.expandArg(src)
	if err != nil {
		return err
	}
	fi, err := os.Lstat(s)
	if err != nil {
		return fmt.Errorf("cannot read %s: %w", s, err)
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%s is a symbolic link; moving it would free no space (askclean never follows links)", s)
	}
	// What the person named; checked again before the original is deleted.
	snap := snapPath(s)
	t.Say(t.bold(Promise))
	if opt.DryRun {
		t.Say(t.yellow("DRY RUN: askclean shows what it would do and changes nothing."))
	}
	prot, err := env.LoadProtect()
	if err != nil {
		return fmt.Errorf("cannot read your protected list: %w", err)
	}
	// A line of the list that could not be used may be the one meant to
	// protect this very folder: say so before anything is asked.
	env.showProblems(prot)
	if blocked, why := prot.Check(s); blocked {
		return fmt.Errorf("askclean will not move %s: it is protected (%s)", env.tilde(s), why)
	}
	sp := t.startSpinner("Measuring")
	si, err := env.Scan.DirSize(ctx, s, fsutil.SizeOptions{OneFileSystem: true})
	sp.Stop()
	if err != nil {
		if isInterrupt(ctx, err) {
			t.Say("Interrupted. Nothing was changed.")
			return ErrInterrupted
		}
		return fmt.Errorf("cannot measure %s: %w", s, err)
	}
	// The room a copy needs is the length of every file (each hard link is
	// written again), not the space it takes on this disk (sparse and
	// compressed files take less).
	need, linked, err := copyBytes(ctx, s)
	if err != nil {
		if isInterrupt(ctx, err) {
			t.Say("Interrupted. Nothing was changed.")
			return ErrInterrupted
		}
		need, linked = -1, 0
	}
	dest, err := env.checkDest(s, destDir, need)
	if err != nil {
		return err
	}
	t.labelPath("From:", env.tilde(s))
	t.Sayf("Size: %s on disk, %s of data in %d %s", fsutil.Human(si.Allocated), fsutil.Human(si.Apparent), si.Files, plural(int(si.Files), "file", "files"))
	if si.Errors > 0 {
		t.Linef("      (%d %s could not be read; the copy will stop if they still cannot be read)", si.Errors, plural(int(si.Errors), "entry", "entries"))
	}
	if linked > 0 {
		t.Para("      ", hardLinkNote(linked))
	}
	t.labelPath("To:  ", env.tilde(dest))
	if d, err := env.FreeSpace(dest); err == nil {
		t.Line("      " + fsutil.Human(d.Free) + " free there")
	}
	t.Blank()
	t.Para("", "askclean will copy it to "+env.tilde(filepath.Join(dest, filepath.Base(s)))+", read both sides back to check every file, and only then ask you whether to delete the original. askclean will check the drive and may pack it into one .tar archive.")
	if opt.DryRun {
		t.Blank()
		t.Say(t.yellow("DRY RUN: nothing was copied or changed."))
		return nil
	}
	ok, err := (&actor{env: env, opt: Options{}, t: t}).confirm(ctx)
	if err != nil && isInterrupt(ctx, err) {
		t.Say("Interrupted. Nothing was changed.")
		return ErrInterrupted
	}
	if !ok {
		t.Say("Cancelled. Nothing was changed.")
		return nil
	}
	// Measured on the folder holding it (or on it, if it is a folder) both
	// times: once the original is deleted, s itself is gone.
	spaceAt := spaceDir(s)
	before, berr := env.FreeSpace(spaceAt)
	a := newActor(env, opt, prot)
	t.Blank()
	r := a.moveOne(ctx, s, dest, si.Allocated, snap)
	if ctx.Err() != nil {
		a.interrupted = true
	}
	t.Blank()
	t.Say(t.bold("Result: ") + r.text)
	if after, err := env.FreeSpace(existingFolder(spaceAt)); err == nil && berr == nil {
		t.Say(fmt.Sprintf("Free space: %s before, %s now.", fsutil.Human(before.Free), fsutil.Human(after.Free)))
	}
	if a.trashed {
		t.Para("", "The space is freed when you empty the "+env.trashName()+": "+env.HowToEmpty())
	}
	if a.interrupted {
		return ErrInterrupted
	}
	if !r.ok {
		return errors.New("the move was not completed")
	}
	return nil
}

// ProtectList is `askclean protect list`.
func ProtectList(env *Env) error {
	t := env.Term
	l, err := protect.LoadFrom(env.ProtectFile)
	if err != nil {
		return err
	}
	n := len(protect.Builtins())
	t.Para("", fmt.Sprintf("askclean always protects %d built-in places on this computer: system folders, your home folder itself, standard folders such as Documents and Downloads (their contents can still be cleaned), credentials such as SSH keys, and the top folder of every drive. These cannot be turned off.", n))
	t.Blank()
	file := env.ProtectFile
	if file == "" {
		file = "(no settings folder on this system)"
	}
	entries := l.Entries()
	if len(entries) == 0 {
		t.Say("Your own protected list is empty.")
	} else {
		t.Sayf("Your own protected list (%d):", len(entries))
		for _, e := range entries {
			t.fullPath("  ", "", env.tilde(e))
		}
	}
	t.labelPath("It is kept in", file)
	if probs := l.Problems(); len(probs) > 0 {
		t.Blank()
		t.Say(t.yellow("These lines could not be used:"))
		for _, p := range probs {
			t.Para("  ", p)
		}
	}
	t.Blank()
	t.Line("Add:    askclean protect add <path>")
	t.Line("Remove: askclean protect remove <path>")
	t.Say("Anything on the list, anything inside it, and any folder that contains it is never deleted or moved.")
	return nil
}

// ProtectAdd is `askclean protect add <path>`.
func ProtectAdd(env *Env, path string) error {
	l, err := protect.LoadFrom(env.ProtectFile)
	if err != nil {
		return err
	}
	before := len(l.Entries())
	if err := l.Add(path); err != nil {
		return err
	}
	shown := path
	if ents := l.Entries(); len(ents) > 0 {
		for _, e := range ents {
			if p, err := env.expandArg(path); err == nil && fsutil.SamePath(e, p) {
				shown = e
			}
		}
	}
	env.Term.Para("", "Protected "+env.tilde(shown)+". askclean will never delete or move it, anything inside it, or any folder that contains it.")
	env.Term.labelPath("Your list is kept in", env.ProtectFile)
	// Add stores a path that does not exist on purpose (it is protected if
	// it appears later), but a typo should not go unnoticed.
	if ents := l.Entries(); len(ents) > before {
		if e := ents[len(ents)-1]; filepath.IsAbs(e) {
			_, lerr := os.Lstat(e)
			if m, _ := filepath.Glob(e); errors.Is(lerr, fs.ErrNotExist) && len(m) == 0 {
				env.Term.Para("", "Note: nothing is at "+env.tilde(e)+" right now. Check the spelling; it will be protected if it appears later.")
			}
		}
	}
	return nil
}

// ProtectRemove is `askclean protect remove <path>`.
func ProtectRemove(env *Env, path string) error {
	l, err := protect.LoadFrom(env.ProtectFile)
	if err != nil {
		return err
	}
	if err := l.Remove(path); err != nil {
		return err
	}
	env.Term.Para("", "Removed "+path+" from your protected list.")
	return nil
}

// osName is the friendly name of an operating system.
func osName(goos string) string {
	switch goos {
	case "darwin":
		return "macOS"
	case "windows":
		return "Windows"
	case "linux":
		return "Linux"
	case "freebsd":
		return "FreeBSD"
	}
	return goos
}

// categoryOrder is the order of the sections in `askclean rules`.
var categoryOrder = []core.Category{
	core.CatCache, core.CatBuild, core.CatInstaller, core.CatLogs, core.CatTrash,
	core.CatVM, core.CatApp, core.CatMedia, core.CatDuplicate, core.CatLarge,
}

var categoryTitle = map[core.Category]string{
	core.CatCache:     "Caches",
	core.CatBuild:     "Build output",
	core.CatInstaller: "Installers",
	core.CatLogs:      "Logs",
	core.CatTrash:     "Trash",
	core.CatVM:        "Virtual machines, emulators, containers and models",
	core.CatApp:       "Apps",
	core.CatMedia:     "Media",
	core.CatDuplicate: "Duplicates",
	core.CatLarge:     "Other big things",
}

// Rules is `askclean rules`: the catalog for this system, by category.
func Rules(env *Env) error {
	t := env.Term
	cat := rules.CatalogFor(env.GOOS)
	projs := rules.ProjectRules()
	t.Para("", t.bold(fmt.Sprintf("askclean knows %d places to look on %s, plus %d kinds of project build folders.", len(cat), osName(env.GOOS), len(projs))))
	t.Para("", "Each one is explained when it is found. askclean only suggests; you decide.")
	byCat := map[core.Category][]rules.Rule{}
	for _, r := range cat {
		byCat[r.Category] = append(byCat[r.Category], r)
	}
	seen := map[core.Category]bool{}
	order := append([]core.Category(nil), categoryOrder...)
	for _, r := range cat {
		if !seen[r.Category] && !containsCat(order, r.Category) {
			order = append(order, r.Category)
		}
		seen[r.Category] = true
	}
	const ind = "    "
	lw := len("Advice:")
	for _, c := range order {
		rs := byCat[c]
		if len(rs) == 0 {
			continue
		}
		title := categoryTitle[c]
		if title == "" {
			title = string(c)
		}
		t.Blank()
		t.Line(t.bold(t.blue(title)))
		for _, r := range rs {
			t.Line("  " + t.bold(truncEnd(r.Title, t.Width()-2)))
			where := strings.Join(r.Paths, ", ")
			if where == "" {
				where = "(a tip: askclean does not look for this itself)"
			}
			t.Field(ind, "Paths:", lw, where, nil)
			sug := r.Recommend.String()
			if r.AdviceOnly {
				sug = "see advice (askclean does not delete this itself)"
			}
			t.Field(ind, "Risk:", lw, t.ruleFacts(r.Risk, r.Regen, sug), nil)
			if r.AdviceOnly || len(r.Paths) == 0 {
				t.Field(ind, "Advice:", lw, r.Advice, nil)
			}
		}
	}
	t.Blank()
	t.Say(t.bold(t.blue("Project build folders")) + fmt.Sprintf(" (inside your projects, up to %d folder levels deep)", rules.DefaultMaxDepth))
	for _, p := range projs {
		t.Line("  " + t.bold(truncEnd(p.Title, t.Width()-2)))
		where := strings.Join(p.Names, ", ")
		if len(p.Markers) > 0 {
			where += " (next to " + strings.Join(p.Markers, " or ") + ")"
		}
		t.Field(ind, "Paths:", lw, where, nil)
		t.Field(ind, "Risk:", lw, t.ruleFacts(p.Risk, p.Regen, p.Recommend.String()), nil)
	}
	return nil
}

// ruleFacts is the one-line summary of a rule after its "Risk:" label:
// "safe · regenerates: yes · suggestion: delete".
func (t *Term) ruleFacts(risk core.Risk, regen core.Regen, suggestion string) string {
	return t.paintRisk(risk, risk.String()) + " · regenerates: " + regen.String() + " · suggestion: " + suggestion
}

func containsCat(cs []core.Category, c core.Category) bool {
	for _, x := range cs {
		if x == c {
			return true
		}
	}
	return false
}
