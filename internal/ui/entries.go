package ui

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/Z4K10-AI/askclean/internal/core"
	"github.com/Z4K10-AI/askclean/internal/fsutil"
)

// entry is one checklist row while askclean runs.
type entry struct {
	core.Entry
	keptBefore bool // Keep carried over from the last run
	skipped    bool // the person chose [s]
	// snaps holds, for each path, what it was when the person marked the
	// item (see pathSnap). Acting re-checks it, so a folder swapped for a
	// link, or for another folder, is never touched.
	snaps []pathSnap
	// inside lists other entries whose paths all sit inside this entry's
	// paths (known items inside a big unknown folder). Deleting or moving
	// this entry takes them along.
	inside []*entry
	// with is the marked entry this one sits inside, when this one does not
	// act by itself: it goes along with that entry (shown in the table).
	with *entry
	// result is what happened when acting, for the saved checklist.
	result string
}

func (e *entry) num() string { return "#" + e.Num }

// size returns the item's size, or -1 when it is not known.
func (e *entry) size() int64 {
	if e.Item.Size < 0 {
		return -1
	}
	return e.Item.Size
}

// humanSize formats a size, writing "unknown" for -1.
func humanSize(n int64) string {
	if n < 0 {
		return "unknown"
	}
	return fsutil.Human(n)
}

// letters returns the letter suffix for the i-th member of a group: a … z,
// then aa, ab …
func letters(i int) string {
	s := ""
	for i++; i > 0; i = (i - 1) / 26 {
		s = string(rune('a'+(i-1)%26)) + s
	}
	return s
}

// buildEntries numbers items for the checklist: biggest first, items of
// the same Group share one number with letters (#4a, #4b …) sorted by size,
// a group's place is decided by its total size, and items whose size is not
// known go last.
func buildEntries(items []core.Item) []*entry {
	type bucket struct {
		members []core.Item
		total   int64
		known   bool // at least one member has a known size
	}
	var order []*bucket
	byGroup := map[string]*bucket{}
	for _, it := range items {
		if len(it.Paths) == 0 {
			continue
		}
		var b *bucket
		if it.Group != "" {
			b = byGroup[it.Group]
		}
		if b == nil {
			b = &bucket{}
			order = append(order, b)
			if it.Group != "" {
				byGroup[it.Group] = b
			}
		}
		b.members = append(b.members, it)
		if it.Size >= 0 {
			b.total += it.Size
			b.known = true
		}
	}
	bySize := func(a, b core.Item) int {
		if (a.Size < 0) != (b.Size < 0) {
			if a.Size < 0 {
				return 1
			}
			return -1
		}
		if c := cmp.Compare(b.Size, a.Size); c != 0 {
			return c
		}
		if c := cmp.Compare(a.Title, b.Title); c != 0 {
			return c
		}
		return cmp.Compare(a.Key, b.Key)
	}
	for _, b := range order {
		slices.SortStableFunc(b.members, bySize)
	}
	slices.SortStableFunc(order, func(a, b *bucket) int {
		if a.known != b.known {
			if a.known {
				return -1
			}
			return 1
		}
		if c := cmp.Compare(b.total, a.total); c != 0 {
			return c
		}
		return bySize(a.members[0], b.members[0])
	})
	var out []*entry
	for i, b := range order {
		n := strconv.Itoa(i + 1)
		for j, it := range b.members {
			num := n
			if len(b.members) > 1 {
				num += letters(j)
			}
			// Titles of unknown folders and projects are made from names on
			// the disk; never let one print terminal control characters.
			it.Title = safeText(it.Title)
			out = append(out, &entry{Entry: core.Entry{Num: num, Item: it}})
		}
	}
	linkInside(out)
	return out
}

// linkInside fills entry.inside: which entries sit entirely inside another
// entry's paths.
func linkInside(es []*entry) {
	for _, outer := range es {
		outer.inside = nil
	}
	for _, inner := range es {
		for _, outer := range es {
			if inner == outer {
				continue
			}
			if allWithin(inner.Item.Paths, outer.Item.Paths) && !samePaths(inner.Item.Paths, outer.Item.Paths) {
				outer.inside = append(outer.inside, inner)
			}
		}
	}
}

// allWithin reports whether every path in ps is inside (or is) one of outer.
func allWithin(ps, outer []string) bool {
	if len(ps) == 0 {
		return false
	}
	for _, p := range ps {
		if !withinAny(p, outer) {
			return false
		}
	}
	return true
}

// anyWithin reports whether at least one path in ps is inside (or is) one
// of outer.
func anyWithin(ps, outer []string) bool {
	for _, p := range ps {
		if withinAny(p, outer) {
			return true
		}
	}
	return false
}

func withinAny(p string, outer []string) bool {
	for _, o := range outer {
		if fsutil.IsWithin(p, o) {
			return true
		}
	}
	return false
}

func samePaths(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !fsutil.SamePath(a[i], b[i]) {
			return false
		}
	}
	return true
}

// findEntry finds an entry by its number, written as "4b", "#4b" or "4B".
func findEntry(es []*entry, s string) (int, bool) {
	s = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(s)), "#")
	if s == "" {
		return -1, false
	}
	for i, e := range es {
		if strings.EqualFold(e.Num, s) {
			return i, true
		}
	}
	return -1, false
}

// marked reports whether the entry is marked for deleting or moving.
func (e *entry) marked() bool {
	return e.Decision == core.MarkDelete || e.Decision == core.MarkMove
}

// step is one marked entry in the plan of what askclean will do.
type step struct {
	e *entry
	// paths are the paths actually acted on: the entry's paths minus those
	// already inside another marked entry.
	paths []string
	// includedIn is set when every path is already inside another marked
	// entry, which acts on it; this step then does nothing itself.
	includedIn *entry
	// partOf names other marked entries that cover some (not all) paths.
	partOf []*entry
	// along are other entries (marked or not) inside this one that are
	// deleted or moved together with it.
	along []*entry
	// partly are other entries that do not act by themselves and have some
	// (not all) of their paths inside this one: those paths go along too.
	partly []*entry
	// conflicts are entries the person chose to keep or to move that sit
	// (at least partly) inside this entry, which is marked to be deleted.
	// Deleting it would delete them too, so a step with conflicts is not
	// done. The review stops this from happening; this is the last guard.
	conflicts []*entry
}

// blocked reports whether the step is not done because of a conflict, its
// own or that of the step it is included in.
func (s *step) blocked(stepOf map[*entry]*step) bool {
	if len(s.conflicts) > 0 {
		return true
	}
	if s.includedIn != nil {
		if o := stepOf[s.includedIn]; o != nil && len(o.conflicts) > 0 {
			return true
		}
	}
	return false
}

// makePlan lists the marked entries in table order and works out which of
// them sit inside another marked entry, so nothing is acted on twice.
func makePlan(es []*entry) []*step {
	var marked []*entry
	for _, e := range es {
		if e.marked() {
			marked = append(marked, e)
		}
	}
	pos := map[*entry]int{}
	for i, e := range marked {
		pos[e] = i
	}
	// coverer returns the marked entry (other than e) whose path contains p,
	// preferring the outermost one; an identical path counts only when the
	// other entry comes first, so exactly one of two equal entries acts.
	coverer := func(e *entry, p string) *entry {
		var best *entry
		bestLen := 0
		for _, o := range marked {
			if o == e {
				continue
			}
			for _, q := range o.Item.Paths {
				if !fsutil.IsWithin(p, q) {
					continue
				}
				if fsutil.SamePath(p, q) && pos[o] > pos[e] {
					continue
				}
				if best == nil || len(q) < bestLen {
					best, bestLen = o, len(q)
				}
			}
		}
		return best
	}
	var plan []*step
	stepOf := map[*entry]*step{}
	for _, e := range marked {
		s := &step{e: e}
		var covers []*entry
		for _, p := range e.Item.Paths {
			if c := coverer(e, p); c != nil {
				if !slices.Contains(covers, c) {
					covers = append(covers, c)
				}
				continue
			}
			s.paths = append(s.paths, p)
		}
		if len(s.paths) == 0 && len(covers) > 0 {
			s.includedIn = covers[0]
		} else {
			s.partOf = covers
		}
		plan = append(plan, s)
		stepOf[e] = s
	}
	// The outermost acting step for an included one (A ⊃ B ⊃ C: C goes with A).
	for _, s := range plan {
		for guard := 0; s.includedIn != nil && guard < len(plan); guard++ {
			next := stepOf[s.includedIn]
			if next == nil || next.includedIn == nil || next.includedIn == s.e {
				break
			}
			s.includedIn = next.includedIn
		}
	}
	for _, s := range plan {
		if s.includedIn != nil {
			continue
		}
		for _, in := range es {
			if in == s.e {
				continue
			}
			if s.e.Decision == core.MarkDelete && (in.Decision == core.Keep || in.Decision == core.MarkMove) && anyWithin(in.Item.Paths, s.paths) {
				s.conflicts = append(s.conflicts, in)
			}
			if is := stepOf[in]; is != nil && is.includedIn == nil {
				continue // acts by itself (partly covered entries are counted there)
			}
			switch {
			case allWithin(in.Item.Paths, s.paths):
				s.along = append(s.along, in)
			case anyWithin(in.Item.Paths, s.paths):
				s.partly = append(s.partly, in)
			}
		}
	}
	return plan
}

// planStepOf maps each marked entry to its step.
func planStepOf(plan []*step) map[*entry]*step {
	m := make(map[*entry]*step, len(plan))
	for _, s := range plan {
		m[s.e] = s
	}
	return m
}

// markGoesWith sets entry.with for the entries that do not act by
// themselves but sit inside a marked entry that does. A step that will not
// be done (see step.blocked) takes nothing with it.
func markGoesWith(es []*entry) {
	for _, e := range es {
		e.with = nil
	}
	plan := makePlan(es)
	stepOf := planStepOf(plan)
	for _, s := range plan {
		if s.includedIn != nil || s.blocked(stepOf) {
			continue
		}
		for _, in := range s.along {
			if !in.marked() {
				in.with = s.e
			}
		}
	}
}

// planTotals adds up the space the plan frees: every acting entry plus the
// entries that go along with one. unknown counts entries whose size is not
// known.
func planTotals(plan []*step) (n int, total int64, unknown int) {
	counted := map[*entry]bool{}
	add := func(e *entry) {
		if counted[e] {
			return
		}
		counted[e] = true
		if e.size() < 0 {
			unknown++
			return
		}
		total += e.size()
	}
	stepOf := planStepOf(plan)
	for _, s := range plan {
		if s.blocked(stepOf) {
			continue
		}
		n++
		if s.includedIn != nil {
			continue
		}
		add(s.e)
		for _, a := range s.along {
			add(a)
		}
	}
	return n, total, unknown
}
