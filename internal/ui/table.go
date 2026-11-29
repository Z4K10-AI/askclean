package ui

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/Z4K10-AI/askclean/internal/core"
)

// lockMark is shown in front of protected items.
const lockMark = "🔒"

// suggestionShort is the Suggestion column text.
func suggestionShort(it core.Item) string {
	if it.AdviceOnly {
		return "see advice"
	}
	switch it.Recommend {
	case core.RecDelete:
		return "delete"
	case core.RecKeep:
		return "keep"
	case core.RecMove:
		return "move"
	case core.RecAdvice:
		return "see advice"
	}
	return "review"
}

// statusText is the Status column text.
func statusText(e *entry, permanent bool) string {
	switch {
	case e.Item.Protected:
		return "protected"
	case e.Decision == core.MarkDelete:
		if permanent {
			return "delete for good"
		}
		return "delete"
	case e.Decision == core.MarkMove:
		return "move"
	case e.with != nil:
		// Not marked itself, but inside a marked item: it goes with it.
		return "with " + e.with.num()
	case e.Decision == core.Keep && e.keptBefore:
		return "keep (last time)"
	case e.Decision == core.Keep:
		return "keep"
	case e.skipped:
		return "skipped"
	}
	return "-"
}

func (t *Term) paintStatus(e *entry, s string) string {
	switch {
	case e.Item.Protected:
		return t.yellow(s)
	case e.Decision == core.MarkDelete:
		return t.red(s)
	case e.Decision == core.MarkMove, e.with != nil && e.with.Decision == core.MarkMove:
		return t.cyan(s)
	case e.with != nil:
		return t.red(s)
	case e.Decision == core.Keep, e.skipped:
		return t.dim(s)
	}
	return s
}

func (t *Term) paintRisk(r core.Risk, s string) string {
	switch r {
	case core.RiskSafe:
		return t.green(s)
	case core.RiskCaution:
		return t.yellow(s)
	case core.RiskCareful:
		return t.red(s)
	}
	return s
}

func itemCell(it core.Item) string {
	if it.Protected {
		return lockMark + " " + it.Title
	}
	return it.Title
}

// tableOpts tune the checklist table.
type tableOpts struct {
	status    bool   // show the Status column (the review); off for `askclean scan`
	current   *entry // the item being reviewed, marked with ">"
	permanent bool   // --permanent: deletions say "for good"
}

type column struct {
	name  string
	w     int
	right bool
	cells []string
	paint func(i int, s string) string
	// shorten cuts a cell that is too wide: paths and titles lose their
	// middle (keeping the start and the end), other cells their end.
	shorten func(s string, w int) string
}

// minItemWidth is the narrowest the Item column gets before other columns
// are dropped or shortened.
const minItemWidth = 12

// groupInfo describes items that share one number (#8a, #8b …): the place
// of the group in the list is decided by its total, so the table shows a
// heading with the group's name and total above its members.
type groupInfo struct {
	num         string // "8"
	name        string // "App updater leftovers"
	first, last string // "8a", "8c"
	count       int
	total       int64 // of the members whose size is known
	known       bool  // at least one member's size is known
}

// tabRow is one row of the table: an item, or the heading of a group.
type tabRow struct {
	e *entry     // nil for a heading
	g *groupInfo // the heading's group
}

// numPrefix is the number of a lettered item ("8" for "8a").
func numPrefix(num string) string {
	return strings.TrimRightFunc(num, unicode.IsLetter)
}

// groupOf returns the group e belongs to, or nil if it has a number of its
// own.
func groupOf(es []*entry, e *entry) *groupInfo {
	pre := numPrefix(e.Num)
	if pre == e.Num {
		return nil
	}
	g := &groupInfo{num: pre, name: safeText(e.Item.Group)}
	for _, o := range es {
		if numPrefix(o.Num) != pre || o.Num == pre {
			continue
		}
		if g.count == 0 {
			g.first = o.Num
		}
		g.last = o.Num
		g.count++
		if o.size() >= 0 {
			g.total += o.size()
			g.known = true
		}
	}
	if g.name == "" {
		g.name = "Group"
	}
	return g
}

// groupText describes e's group in a sentence part ("" if e has a number
// of its own): "#8 App updater leftovers: 3 items (#8a to #8c), 1.2 GB in
// total".
func groupText(es []*entry, e *entry) string {
	g := groupOf(es, e)
	if g == nil {
		return ""
	}
	s := fmt.Sprintf("#%s %s: %d %s (#%s to #%s)", g.num, g.name, g.count, plural(g.count, "item", "items"), g.first, g.last)
	if g.known {
		s += ", " + humanSize(g.total) + " in total"
	}
	return s
}

// tableRows puts a heading row above the members of every group.
func tableRows(es []*entry) []tabRow {
	var rows []tabRow
	prev := ""
	for _, e := range es {
		if pre := numPrefix(e.Num); pre != e.Num && pre != prev {
			rows = append(rows, tabRow{g: groupOf(es, e)})
		}
		prev = numPrefix(e.Num)
		rows = append(rows, tabRow{e: e})
	}
	return rows
}

// tableLines lays out the checklist so that no line is wider than the
// terminal: the Item column takes the room that is left; on narrow
// terminals the Regenerates, Risk and Suggestion columns are left out (in
// that order), and then the Status column is shortened.
func (t *Term) tableLines(es []*entry, o tableOpts) []string {
	if len(es) == 0 {
		return nil
	}
	rows := tableRows(es)
	n := len(rows)
	// mk builds a column; heading rows show head (nil: an empty cell).
	mk := func(name string, right bool, cell func(e *entry) string, head func(g *groupInfo) string) *column {
		c := &column{name: name, right: right, w: width(name), cells: make([]string, n), shorten: truncEnd}
		for i, r := range rows {
			switch {
			case r.e != nil:
				c.cells[i] = cell(r.e)
			case head != nil:
				c.cells[i] = head(r.g)
			}
			if w := width(c.cells[i]); w > c.w {
				c.w = w
			}
		}
		return c
	}
	num := mk("#", false, func(e *entry) string { return e.Num }, func(g *groupInfo) string { return g.num })
	item := mk("Item", false, func(e *entry) string {
		if numPrefix(e.Num) != e.Num {
			return "  " + itemCell(e.Item) // under its group's heading
		}
		return itemCell(e.Item)
	}, func(g *groupInfo) string {
		return fmt.Sprintf("%s (%d %s)", g.name, g.count, plural(g.count, "item", "items"))
	})
	item.shorten = truncMiddle
	size := mk("Size", true, func(e *entry) string { return humanSize(e.size()) }, func(g *groupInfo) string {
		if !g.known {
			return "unknown"
		}
		return humanSize(g.total)
	})
	regen := mk("Regenerates", false, func(e *entry) string { return e.Item.Regenerates.String() }, nil)
	risk := mk("Risk", false, func(e *entry) string { return e.Item.Risk.String() }, nil)
	risk.paint = func(i int, s string) string {
		if rows[i].e == nil {
			return s
		}
		return t.paintRisk(rows[i].e.Item.Risk, s)
	}
	sugg := mk("Suggestion", false, func(e *entry) string { return suggestionShort(e.Item) }, nil)
	var status *column
	if o.status {
		status = mk("Status", false, func(e *entry) string { return statusText(e, o.permanent) }, nil)
		status.paint = func(i int, s string) string {
			if rows[i].e == nil {
				return s
			}
			return t.paintStatus(rows[i].e, s)
		}
	}

	const gap = 2
	const marker = 2 // "> " in front of the current row
	total := t.Width()
	natural := item.w
	optional := []*column{regen, risk, sugg} // dropped in this order when space is short
	var cols []*column
	fixed := 0
	for {
		cols = []*column{num, item, size}
		cols = append(cols, optional...)
		if status != nil {
			cols = append(cols, status)
		}
		fixed = marker + gap*(len(cols)-1)
		for _, c := range cols {
			if c != item {
				fixed += c.w
			}
		}
		if total-fixed >= min(natural, minItemWidth) || len(optional) == 0 {
			break
		}
		optional = optional[1:]
	}
	item.w = min(natural, total-fixed)
	if want := min(natural, minItemWidth); item.w < want && status != nil {
		// Still too narrow: shorten the Status column (to 6 columns at least).
		cut := min(want-item.w, status.w-6)
		if cut > 0 {
			status.w -= cut
			item.w += cut
		}
	}
	if item.w < 4 {
		item.w = 4
	}

	row := func(mark string, cell func(c *column) string, paint func(c *column, s string) string) string {
		var b strings.Builder
		b.WriteString(mark)
		for ci, c := range cols {
			if ci > 0 {
				b.WriteString(strings.Repeat(" ", gap))
			}
			s := cell(c)
			if width(s) > c.w {
				s = c.shorten(s, c.w)
			}
			fill := strings.Repeat(" ", max(0, c.w-width(s)))
			if paint != nil {
				s = paint(c, s)
			}
			switch {
			case c.right:
				b.WriteString(fill + s)
			case ci < len(cols)-1:
				b.WriteString(s + fill)
			default:
				b.WriteString(s)
			}
		}
		return strings.TrimRight(b.String(), " ")
	}

	header := row("  ", func(c *column) string { return c.name }, nil)
	lines := []string{t.bold(header), t.dim(strings.Repeat("─", width(header)))}
	for i, r := range rows {
		mark := "  "
		if r.e != nil && o.current == r.e {
			mark = t.bold(">") + " "
		}
		lines = append(lines, row(mark, func(c *column) string { return c.cells[i] }, func(c *column, s string) string {
			if r.e == nil || c.paint == nil {
				return s
			}
			return c.paint(i, s)
		}))
	}
	return lines
}

// printTable prints the checklist.
func (t *Term) printTable(es []*entry, o tableOpts) {
	for _, l := range t.tableLines(es, o) {
		t.Line(l)
	}
}

// markedFooter is the line under the review table.
func markedFooter(es []*entry) string {
	n, total, unknown := planTotals(makePlan(es))
	s := fmt.Sprintf("Marked: %d %s, %s will be freed", n, plural(n, "item", "items"), humanSize(total))
	if unknown > 0 {
		s += fmt.Sprintf(" (plus %d of unknown size)", unknown)
	}
	return s
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
