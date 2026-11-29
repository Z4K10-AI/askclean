package rules

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Z4K10-AI/askclean/internal/core"
	"github.com/Z4K10-AI/askclean/internal/fsutil"
)

// measureWorkers is how many folders are measured at the same time.
const measureWorkers = 8

// Notes added to an item's Advice when its size could not be fully read.
const (
	noteUnknownSize = "askclean could not read this folder (it needs administrator rights or Full Disk Access), so its size is unknown."
	noteSomeUnread  = "Some of it could not be read without administrator rights, so it takes more space than shown."
	notePartial     = "Some files inside could not be read, so the real size may be bigger than shown."
)

// reasonUnreadable is the Reason of the item for a folder a rule could not
// look inside (Rule.Unreadable).
const reasonUnreadable = "askclean is not allowed to look inside this folder, so it cannot measure it or offer it for deleting."

// Detect finds known junk on this computer: the catalog rules for the
// running operating system, then project build folders under the project
// roots. It only reads; nothing is changed.
//
// Items come back biggest first. Symbolic links are never reported or
// followed, and no path is reported twice. A match that holds a place
// another rule looks at more closely is left to that rule, and any other
// match inside another match is left out (the outer one covers it). Items
// smaller than the minimum size are dropped, except advice-only items
// whose size cannot be read, which are kept with Size -1. If ctx is
// cancelled, Detect stops and returns ctx.Err().
func Detect(ctx context.Context, opt Options) ([]core.Item, error) {
	return detectWith(ctx, opt, CatalogFor(runtime.GOOS), ProjectRules())
}

// cand is one matched path before measuring.
type cand struct {
	rule    int    // index into the catalog rules, or -1
	proj    int    // index into the project rules, or -1
	root    string // project root (project matches only)
	project string // the project folder (project matches only)
	path    string
	owner   string // a file that goes with another match (Rule.Also): that match
	locked  bool   // a folder the rule looks in that cannot be listed (Rule.Unreadable)
	newest  bool   // the newest version of its app (Rule.Versions)
}

// group is the set of candidates that become one item.
type group struct {
	title string
	cands []int
}

// measured is the result of measuring one candidate.
type measured struct {
	ok         bool // still there, and not a link
	unreadable bool // a folder whose contents cannot be listed
	info       fsutil.SizeInfo
}

func detectWith(ctx context.Context, opt Options, catalog []Rule, projects []ProjectRule) ([]core.Item, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	progress := serialProgress(opt.Progress)
	x := expander{home: cleanAbs(opt.Home)}

	var cands []cand
	for i := range catalog {
		found, locked, err := x.matches(ctx, &catalog[i])
		if err != nil {
			return nil, err
		}
		for _, p := range found {
			cands = append(cands, cand{rule: i, proj: -1, path: p})
		}
		for _, p := range locked {
			cands = append(cands, cand{rule: i, proj: -1, path: p, locked: true})
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cands = yieldToDeeper(cands, x.places(catalog))
	markNewest(cands, catalog)
	cands = addCompanions(cands, catalog)

	var roots []string
	if opt.MaxDepth >= 0 && len(projects) > 0 {
		roots = projectRoots(opt.ProjectRoots, x.home)
		depth := opt.MaxDepth
		if depth == 0 {
			depth = DefaultMaxDepth
		}
		found, err := findProjects(ctx, roots, x.home, depth, projects, progress)
		if err != nil {
			return nil, err
		}
		cands = append(cands, found...)
	}

	cands = dedupe(cands)
	groups := makeGroups(cands, catalog, projects, x.home, len(roots) > 1)
	res, err := measureAll(ctx, cands, groups, progress)
	if err != nil {
		return nil, err
	}
	items := buildItems(cands, groups, res, catalog, projects, opt.MinSize, x.home, len(roots) > 1)
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Size != items[j].Size {
			return items[i].Size > items[j].Size
		}
		return items[i].Key < items[j].Key
	})
	return items, nil
}

// serialProgress wraps the callback so it is never called concurrently.
func serialProgress(f func(string)) func(string) {
	if f == nil {
		return func(string) {}
	}
	var mu sync.Mutex
	return func(s string) {
		mu.Lock()
		defer mu.Unlock()
		f(s)
	}
}

// cleanAbs returns p cleaned if it is absolute, else "".
func cleanAbs(p string) string {
	if p == "" || !filepath.IsAbs(p) {
		return ""
	}
	return filepath.Clean(p)
}

// projectRoots returns the absolute, de-duplicated project roots.
func projectRoots(given []string, home string) []string {
	if given == nil {
		if home == "" {
			return nil
		}
		return []string{home}
	}
	var out []string
	seen := map[string]bool{}
	for _, r := range given {
		if home != "" && (r == "~" || strings.HasPrefix(r, "~/") || strings.HasPrefix(r, `~\`)) {
			r = home + r[1:]
		}
		abs, err := filepath.Abs(r)
		if err != nil {
			continue
		}
		if k := normKey(abs); !seen[k] {
			seen[k] = true
			out = append(out, abs)
		}
	}
	return out
}

// matches expands one rule's patterns into existing paths. locked lists
// the folders the rule would look in that exist but cannot be listed; it
// is only filled for rules with Unreadable advice.
func (x expander) matches(ctx context.Context, r *Rule) (found, locked []string, err error) {
	seen := map[string]bool{}
	var cutoff time.Time
	if r.MinAge > 0 {
		cutoff = time.Now().Add(-r.MinAge)
	}
	for _, pat := range r.Paths {
		base, rel, ok := x.split(pat)
		if !ok {
			continue
		}
		if first, _, _ := strings.Cut(rel, "/"); isRoot(base) && hasMeta(first) {
			continue // never list a whole drive as junk
		}
		ms := globIn(base, rel, r.Kind)
		if len(ms) == 0 && r.Unreadable != "" {
			if dir, ok := lockedDir(base, rel); ok && !isRoot(dir) && (x.home == "" || !fsutil.IsWithin(x.home, dir)) {
				if k := normKey(dir); !seen[k] {
					seen[k] = true
					locked = append(locked, dir)
				}
			}
		}
		for _, m := range ms {
			if excluded(m, r.Exclude) || isRoot(m) || (x.home != "" && fsutil.IsWithin(x.home, m)) {
				continue // the home folder itself, or a folder that contains it
			}
			k := normKey(m)
			if seen[k] {
				continue
			}
			seen[k] = true
			if r.MinAge > 0 {
				recent, err := changedSince(ctx, m, cutoff)
				if err != nil {
					return nil, nil, err
				}
				if recent {
					continue
				}
			}
			found = append(found, m)
		}
	}
	return found, locked, nil
}

// lockedDir returns the folder a pattern lists to expand its first
// wildcard, when that folder exists (with no link on the way) but cannot
// be listed. A pattern without wildcards gives nothing: its folder is
// matched, and measuring it shows it cannot be read.
func lockedDir(base, rel string) (string, bool) {
	if rel == "" {
		return "", false
	}
	dir := base
	for _, seg := range strings.Split(rel, "/") {
		if hasMeta(seg) {
			var fi os.FileInfo
			var err error
			if dir == base {
				fi, err = os.Stat(base) // the base folder itself is trusted, as in globIn
			} else {
				fi, err = os.Lstat(dir)
			}
			if err != nil || !fi.IsDir() || isLink(fi.Mode()) || canList(dir) {
				return "", false
			}
			return dir, true
		}
		dir = filepath.Join(dir, seg)
		li, err := os.Lstat(dir)
		if err != nil || !li.IsDir() || isLink(li.Mode()) {
			return "", false
		}
	}
	return "", false
}

// changedSince reports whether path, or anything inside it, was created or
// changed after cutoff. A folder that cannot be read counts as changed:
// askclean cannot tell how old its contents are. Links are not followed.
func changedSince(ctx context.Context, path string, cutoff time.Time) (bool, error) {
	recent := false
	n := 0
	err := filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		n++
		if n%1024 == 0 {
			if cerr := ctx.Err(); cerr != nil {
				return cerr
			}
		}
		if err != nil {
			recent = true
			return fs.SkipAll
		}
		info, err := d.Info()
		if err != nil || changedAt(info).After(cutoff) {
			recent = true
			return fs.SkipAll
		}
		return nil
	})
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return false, cerr
		}
		return true, nil
	}
	return recent, nil
}

// place is where one catalog pattern points, split into path segments.
type place struct {
	rule int
	segs []string
	glob []bool // the segment is a wildcard pattern
}

// places lists where every pattern of the catalog points on this computer.
func (x expander) places(catalog []Rule) []place {
	var out []place
	for i := range catalog {
		for _, pat := range catalog[i].Paths {
			base, rel, ok := x.split(pat)
			if !ok {
				continue
			}
			pl := place{rule: i, segs: splitSegs(base)}
			pl.glob = make([]bool, len(pl.segs))
			if rel != "" {
				for _, seg := range strings.Split(rel, "/") {
					pl.segs = append(pl.segs, seg)
					pl.glob = append(pl.glob, hasMeta(seg))
				}
			}
			out = append(out, pl)
		}
	}
	return out
}

// splitSegs splits a path into its names. A root gives one name ("" for
// "/", "C:" for C:\), so "/var" is ["", "var"] like any path below "/".
func splitSegs(p string) []string {
	p = filepath.Clean(p)
	if isRoot(p) {
		p = strings.TrimSuffix(p, string(filepath.Separator))
	}
	return strings.Split(p, string(filepath.Separator))
}

// holdsDeeper reports whether path, a match of rule, holds a place where
// another rule's pattern looks deeper inside, such as ~/Library/Caches/Google
// (every folder in Caches) holding ~/Library/Caches/Google/Chrome.
func holdsDeeper(path string, rule int, places []place) bool {
	ps := splitSegs(path)
	for _, pl := range places {
		if pl.rule == rule || len(pl.segs) <= len(ps) {
			continue
		}
		inside := true
		for k, name := range ps {
			if pl.glob[k] && !matchName(pl.segs[k], name) || !pl.glob[k] && !sameName(pl.segs[k], name) {
				inside = false
				break
			}
		}
		if inside {
			return true
		}
	}
	return false
}

// yieldToDeeper leaves out catalog matches that hold a place another rule
// explains better: that rule's own matches inside are reported instead,
// and the rest of the folder is not reported at all. This keeps a broad
// match ("every folder in the cache folder", or a variable pointing at a
// big folder) from covering things that need their own warning, such as
// Hugging Face models and login token, wherever the variables point.
func yieldToDeeper(cands []cand, places []place) []cand {
	out := cands[:0:0]
	for _, c := range cands {
		if c.rule >= 0 && holdsDeeper(c.path, c.rule, places) {
			continue
		}
		out = append(out, c)
	}
	return out
}

// markNewest marks, for every rule with Versions, the match of the newest
// version of each app, and every match whose name has no version.
func markNewest(cands []cand, catalog []Rule) {
	type best struct {
		ci  int
		ver []int
	}
	top := map[string]best{}
	for ci, c := range cands {
		if c.rule < 0 || c.locked || catalog[c.rule].Versions == nil {
			continue
		}
		app, ver := catalog[c.rule].Versions(filepath.Base(c.path))
		if ver == nil {
			cands[ci].newest = true // cannot tell: treat it as the one in use
			continue
		}
		k := fmt.Sprintf("%d|%s", c.rule, strings.ToLower(app))
		if b, ok := top[k]; !ok || slices.Compare(ver, b.ver) > 0 {
			top[k] = best{ci, ver}
		}
	}
	for _, b := range top {
		cands[b.ci].newest = true
	}
}

// addCompanions puts the files that go with a match (Rule.Also) right
// after it.
func addCompanions(cands []cand, catalog []Rule) []cand {
	out := cands[:0:0]
	for _, c := range cands {
		out = append(out, c)
		if c.rule < 0 || c.locked {
			continue
		}
		r := &catalog[c.rule]
		if !r.Each || r.Also == nil {
			continue
		}
		for _, p := range r.Also(c.path) {
			if li, err := os.Lstat(p); err == nil && li.Mode().IsRegular() {
				out = append(out, cand{rule: c.rule, proj: -1, path: p, owner: c.path})
			}
		}
	}
	return out
}

// dedupe drops repeated paths (the first rule wins) and paths inside
// another candidate (the outer one covers them).
func dedupe(cands []cand) []cand {
	seen := map[string]bool{}
	uniq := cands[:0:0]
	for _, c := range cands {
		k := normKey(c.path)
		if seen[k] {
			continue
		}
		seen[k] = true
		uniq = append(uniq, c)
	}
	out := uniq[:0:0]
	for _, c := range uniq {
		nested := false
		for p := filepath.Clean(c.path); ; {
			parent := filepath.Dir(p)
			if parent == p {
				break
			}
			if seen[normKey(parent)] {
				nested = true
				break
			}
			p = parent
		}
		if !nested {
			out = append(out, c)
		}
	}
	return out
}

// makeGroups decides which candidates become one item: one per path for
// Each rules (with the files that go with it), one per rule otherwise, one
// per locked folder, and one per project rule and root (one per folder for
// Each project rules).
func makeGroups(cands []cand, catalog []Rule, projects []ProjectRule, home string, multiRoot bool) []group {
	var groups []group
	index := map[string]int{}
	present := map[string]bool{}
	for _, c := range cands {
		if c.owner == "" {
			present[normKey(c.path)] = true
		}
	}
	for ci, c := range cands {
		var key, title string
		switch {
		case c.owner != "":
			if !present[normKey(c.owner)] {
				continue // the match it goes with is not reported
			}
			key = fmt.Sprintf("r%d|%s", c.rule, c.owner)
			title = eachTitle(&catalog[c.rule], c.owner)
		case c.locked:
			key = fmt.Sprintf("l%d|%s", c.rule, c.path)
			title = catalog[c.rule].Title
		case c.rule >= 0 && catalog[c.rule].Each:
			key = fmt.Sprintf("r%d|%s", c.rule, c.path)
			title = eachTitle(&catalog[c.rule], c.path)
		case c.rule >= 0:
			key = fmt.Sprintf("r%d", c.rule)
			title = catalog[c.rule].Title
		case projects[c.proj].Each:
			key = fmt.Sprintf("q%d|%s", c.proj, c.path)
			title = projectEachTitle(&projects[c.proj], c, home)
		default:
			key = fmt.Sprintf("p%d|%s", c.proj, c.root)
			title = projects[c.proj].Title
		}
		gi, ok := index[key]
		if !ok {
			gi = len(groups)
			index[key] = gi
			groups = append(groups, group{title: title})
		}
		groups[gi].cands = append(groups[gi].cands, ci)
	}
	// Project groups get their final title ("node_modules in 3 projects").
	for gi := range groups {
		c := cands[groups[gi].cands[0]]
		if c.proj >= 0 && !projects[c.proj].Each {
			groups[gi].title = projectTitle(&projects[c.proj], cands, groups[gi].cands, c.root, home, multiRoot)
		}
	}
	return groups
}

// projectEachTitle names the item of one folder of an Each project rule:
// "Python virtual environment (.venv) in ~/code/web".
func projectEachTitle(r *ProjectRule, c cand, home string) string {
	one := r.One
	if one == "" {
		one = r.Title
	}
	return one + " (" + filepath.Base(c.path) + ") in " + tildify(c.project, home)
}

func eachTitle(r *Rule, path string) string {
	if r.Label != nil {
		if t := r.Label(path); t != "" {
			return t
		}
	}
	return filepath.Base(path)
}

func projectTitle(r *ProjectRule, cands []cand, idx []int, root, home string, multiRoot bool) string {
	projects := map[string]bool{}
	for _, ci := range idx {
		projects[normKey(cands[ci].project)] = true
	}
	n := len(projects)
	t := fmt.Sprintf("%s in %d %s", r.Title, n, projUnit(r, n))
	if multiRoot {
		t += " under " + tildify(root, home)
	}
	return t
}

// measureAll measures every candidate with a small pool of workers.
func measureAll(ctx context.Context, cands []cand, groups []group, progress func(string)) ([]measured, error) {
	res := make([]measured, len(cands))
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	jobs := make(chan int)
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		firstErr error
	)
	for range measureWorkers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				m, err := measure(ctx, cands[i].path)
				if err != nil {
					mu.Lock()
					if firstErr == nil {
						firstErr = err
					}
					mu.Unlock()
					cancel()
					continue
				}
				res[i] = m
			}
		}()
	}
feed:
	for _, g := range groups {
		progress("checking " + g.title)
		for _, ci := range g.cands {
			select {
			case jobs <- ci:
			case <-ctx.Done():
				break feed
			}
		}
	}
	close(jobs)
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return res, nil
}

// measure sizes one path without following links.
func measure(ctx context.Context, path string) (measured, error) {
	li, err := os.Lstat(path)
	if err != nil || isLink(li.Mode()) {
		return measured{}, nil
	}
	if li.IsDir() && !canList(path) {
		return measured{ok: true, unreadable: true}, nil
	}
	si, err := fsutil.DirSize(ctx, path, fsutil.SizeOptions{OneFileSystem: true})
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return measured{}, cerr
		}
		return measured{}, nil // vanished while measuring
	}
	return measured{ok: true, info: si}, nil
}

// canList reports whether a folder's contents can be read.
func canList(dir string) bool {
	f, err := os.Open(dir)
	if err != nil {
		return false
	}
	defer f.Close()
	_, err = f.Readdirnames(1)
	return err == nil || err == io.EOF
}

func minSizeFor(ruleMin, optMin int64) int64 {
	switch {
	case ruleMin > 0:
		return ruleMin
	case optMin > 0:
		return optMin
	case optMin < 0:
		return 1 // show everything that is not empty
	}
	return DefaultMinSize
}

// buildItems turns measured groups into checklist items.
func buildItems(cands []cand, groups []group, res []measured, catalog []Rule, projects []ProjectRule, optMin int64, home string, multiRoot bool) []core.Item {
	var items []core.Item
	for _, g := range groups {
		first := cands[g.cands[0]]
		var rule *Rule
		var proj *ProjectRule
		if first.rule >= 0 {
			rule = &catalog[first.rule]
		} else {
			proj = &projects[first.proj]
		}
		adviceOnly := rule != nil && rule.AdviceOnly

		var (
			paths, locked []string
			kept          []int
			mains         int // kept paths that are matches, not files going with one
			size, files   int64
			unknown       int
			partial       bool
		)
		for _, ci := range g.cands {
			m := res[ci]
			if !m.ok {
				continue
			}
			if m.unreadable {
				// Only advice-only items are shown without a size: nobody is
				// asked to delete something askclean could not even read.
				switch {
				case adviceOnly:
					paths = append(paths, cands[ci].path)
					unknown++
					if cands[ci].owner == "" {
						mains++
					}
				case rule != nil && rule.Unreadable != "" && cands[ci].owner == "":
					locked = append(locked, cands[ci].path)
				}
				continue
			}
			if cands[ci].locked {
				continue // it could be read after all: its contents were matched or not
			}
			paths = append(paths, cands[ci].path)
			kept = append(kept, ci)
			if cands[ci].owner == "" {
				mains++
			}
			size += m.info.Allocated
			files += m.info.Files
			partial = partial || m.info.Errors > 0
		}
		if len(locked) > 0 {
			items = append(items, lockedItem(rule, locked))
		}
		if len(paths) == 0 || mains == 0 {
			continue
		}
		var ruleMin int64
		if rule != nil {
			ruleMin = rule.MinSize
		}
		if unknown == len(paths) {
			size = -1
		} else if unknown == 0 && (files == 0 || size < minSizeFor(ruleMin, optMin)) {
			continue // nothing in it but empty folders, or too small
		}
		slices.SortFunc(paths, func(a, b string) int { return strings.Compare(normKey(a), normKey(b)) })

		var it core.Item
		if rule != nil {
			it = core.Item{
				RuleID: rule.ID, Group: rule.Group, Title: g.title,
				Category: rule.Category, Risk: rule.Risk, Regenerates: rule.Regen, Recommend: rule.Recommend,
				What: rule.What, Effect: rule.Effect, Reason: rule.Reason, Advice: rule.Advice,
				AdviceOnly: rule.AdviceOnly,
			}
			if v := rule.Newest; v != nil && first.newest {
				it.Risk, it.Regenerates, it.Recommend = v.Risk, v.Regen, v.Recommend
				it.Effect, it.Reason = v.Effect, v.Reason
			}
		} else {
			title := g.title
			if len(kept) != len(g.cands) && !proj.Each {
				title = projectTitle(proj, cands, kept, first.root, home, multiRoot)
			}
			it = core.Item{
				RuleID: proj.ID, Group: ProjectGroup, Title: title,
				Category: proj.Category, Risk: proj.Risk, Regenerates: proj.Regen, Recommend: proj.Recommend,
				What: proj.What, Effect: proj.Effect, Reason: proj.Reason, Advice: proj.Advice,
			}
		}
		it.Key = it.RuleID + "|" + paths[0]
		it.Paths = paths
		it.Size = size
		it.Files = files
		switch {
		case size < 0:
			it.Advice = addNote(it.Advice, noteUnknownSize)
		case unknown > 0:
			it.Advice = addNote(it.Advice, noteSomeUnread)
		case partial:
			it.Advice = addNote(it.Advice, notePartial)
		}
		items = append(items, it)
	}
	return items
}

// lockedItem is the advice-only item for folders a rule looks in that
// cannot be read (Rule.Unreadable): their size is unknown, and askclean
// never offers to delete them.
func lockedItem(r *Rule, paths []string) core.Item {
	slices.SortFunc(paths, func(a, b string) int { return strings.Compare(normKey(a), normKey(b)) })
	return core.Item{
		Key: r.ID + "|" + paths[0], RuleID: r.ID, Group: r.Group, Title: r.Title,
		Paths: paths, Size: -1,
		Category: r.Category, Risk: r.Risk, Regenerates: r.Regen, Recommend: core.RecAdvice, AdviceOnly: true,
		What:   "The folder that holds the " + r.Title + ". askclean cannot look inside it.",
		Effect: r.Effect, Reason: reasonUnreadable, Advice: r.Unreadable,
	}
}

func addNote(advice, note string) string {
	if advice == "" {
		return note
	}
	return advice + " " + note
}
