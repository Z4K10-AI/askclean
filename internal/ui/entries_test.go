package ui

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/Z4K10-AI/askclean/internal/core"
)

func nums(es []*entry) string {
	var s []string
	for _, e := range es {
		s = append(s, e.Num+"="+e.Item.Title)
	}
	return strings.Join(s, " ")
}

func TestNumberingGroupsAndUnknownSizeLast(t *testing.T) {
	g := func(it core.Item, group string) core.Item { it.Group = group; return it }
	items := []core.Item{
		item("u1", "Unknown A", -1, "/h/ua"),
		item("solo-small", "Small", 1e8, "/h/small"),
		g(item("avd1", "Pixel_5.avd", 3e9, "/h/avd/p5"), "Android emulators"),
		item("solo-big", "Big", 9e9, "/h/big"),
		g(item("avd2", "Pixel_7.avd", 4e9, "/h/avd/p7"), "Android emulators"),
		g(item("avd3", "Old.avd", -1, "/h/avd/old"), "Android emulators"),
		item("solo-mid", "Mid", 5e9, "/h/mid"),
		g(item("inst1", "a.dmg", 2e8, "/h/dl/a.dmg"), "Installers"),
		g(item("inst2", "b.dmg", 3e8, "/h/dl/b.dmg"), "Installers"),
		g(item("u2", "Unknown group member", -1, "/h/ug1"), "All unknown"),
		g(item("u3", "Unknown group member 2", -1, "/h/ug2"), "All unknown"),
		{Key: "nopaths", Title: "No paths", Size: 1e12}, // never shown
	}
	es := buildEntries(items)
	// Big 9e9, the emulator group totals 7e9, Mid 5e9, installers 5e8,
	// Small 1e8; then the groups and items whose size is not known.
	want := "1=Big 2a=Pixel_7.avd 2b=Pixel_5.avd 2c=Old.avd 3=Mid 4a=b.dmg 4b=a.dmg 5=Small " +
		"6=Unknown A 7a=Unknown group member 7b=Unknown group member 2"
	if got := nums(es); got != want {
		t.Fatalf("numbering:\n got %s\nwant %s", got, want)
	}
	for _, s := range []string{"2b", "#2B", " 2b ", "#2b"} {
		if i, ok := findEntry(es, s); !ok || es[i].Num != "2b" {
			t.Errorf("findEntry(%q) = %d, %v", s, i, ok)
		}
	}
	for _, s := range []string{"", "2", "#", "99", "2z"} {
		if _, ok := findEntry(es, s); ok {
			t.Errorf("findEntry(%q) found something", s)
		}
	}
}

func TestLetters(t *testing.T) {
	for i, want := range map[int]string{0: "a", 1: "b", 25: "z", 26: "aa", 27: "ab", 51: "az", 52: "ba"} {
		if got := letters(i); got != want {
			t.Errorf("letters(%d) = %q, want %q", i, got, want)
		}
	}
}

func TestTableShowsUnknownLockAndAdvice(t *testing.T) {
	adv := item("adv", "Docker data", -1, "/h/docker")
	adv.AdviceOnly, adv.Recommend = true, core.RecAdvice
	prot := item("p", "Photos", 2e9, "/h/Pictures/Photos")
	prot.Protected, prot.ProtectedBy = true, "on your protected list"
	es := buildEntries([]core.Item{adv, prot, item("c", "Cache", 1e9, "/h/c")})
	es[1].Decision = core.MarkDelete
	var b strings.Builder
	tm := NewPlainTerm(&b, 120)
	tm.printTable(es, tableOpts{status: true, current: es[1]})
	out := b.String()
	for _, want := range []string{"# ", "Item", "Size", "Regenerates", "Risk", "Suggestion", "Status",
		lockMark + " Photos", "protected", "see advice", "unknown", "> 2"} {
		if !strings.Contains(out, want) {
			t.Errorf("table lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "-1") {
		t.Errorf("table prints -1:\n%s", out)
	}
	if got := markedFooter(es); got != "Marked: 1 item, 1.0 GB will be freed" {
		t.Errorf("footer = %q", got)
	}
}

func TestTableNeverWiderThanTerminal(t *testing.T) {
	long := strings.Repeat("node_modules-and-more ", 6)
	var items []core.Item
	for i, title := range []string{"A", long, "日本語のフォルダ名がとても長い場合のテスト", "Chrome cache", "x"} {
		it := item(title, title, int64(i+1)*1e9, filepath.Join("/h", title))
		it.Group = map[bool]string{true: "grp", false: ""}[i%2 == 0]
		items = append(items, it)
	}
	prot := item("p", long, -1, "/h/p")
	prot.Protected = true
	items = append(items, prot)
	es := buildEntries(items)
	es[0].Decision, es[0].keptBefore = core.Keep, true
	es[1].Decision = core.MarkMove
	for _, color := range []bool{false, true} {
		for w := 20; w <= 200; w++ {
			var b strings.Builder
			tm := NewPlainTerm(&b, w)
			tm.color = color
			for _, status := range []bool{true, false} {
				lines := tm.tableLines(es, tableOpts{status: status, current: es[2], permanent: true})
				limit := tm.Width()
				for _, l := range lines {
					if width(l) > limit {
						t.Fatalf("width %d (color %v, status %v): line is %d columns: %q", w, color, status, width(l), l)
					}
				}
				// Every row keeps its number and size visible (a group's
				// heading comes before its members).
				for i, r := range tableRows(es) {
					if r.e == nil {
						continue
					}
					e, row := r.e, lines[i+2]
					if !strings.Contains(row, e.Num) {
						t.Fatalf("width %d: row %q lost its number %s", w, row, e.Num)
					}
					if w >= 40 && !strings.Contains(row, humanSize(e.size())) {
						t.Fatalf("width %d: row %q lost its size", w, row)
					}
				}
			}
		}
	}
}

func TestPlanNestedAndDuplicates(t *testing.T) {
	outer := item("o", "Projects", 9e9, "/h/Projects")
	mid := item("m", "Projects/App", 3e9, "/h/Projects/App")
	inner := item("i", "App cache", 1e9, "/h/Projects/App/cache")
	other := item("x", "Elsewhere", 2e9, "/h/else")
	multi := item("mp", "node_modules in 2 projects", 5e8, "/h/Projects/a/node_modules", "/h/code/b/node_modules")
	es := buildEntries([]core.Item{outer, mid, inner, other, multi})
	byTitle := map[string]*entry{}
	for _, e := range es {
		byTitle[e.Item.Title] = e
		e.Decision = core.MarkDelete
	}
	plan := makePlan(es)
	steps := map[string]*step{}
	for _, s := range plan {
		steps[s.e.Item.Title] = s
	}
	if s := steps["Projects/App"]; s.includedIn != byTitle["Projects"] {
		t.Errorf("Projects/App included in %v, want #1", s.includedIn)
	}
	if s := steps["App cache"]; s.includedIn != byTitle["Projects"] {
		t.Errorf("App cache included in %v, want the outermost (#1)", s.includedIn)
	}
	if s := steps["Elsewhere"]; s.includedIn != nil || len(s.paths) != 1 {
		t.Errorf("Elsewhere: %+v", s)
	}
	ms := steps["node_modules in 2 projects"]
	if ms.includedIn != nil || len(ms.paths) != 1 || ms.paths[0] != "/h/code/b/node_modules" || len(ms.partOf) != 1 {
		t.Errorf("multi-path step: paths %v partOf %v", ms.paths, ms.partOf)
	}
	n, total, unknown := planTotals(plan)
	if n != 5 || unknown != 0 || total != 9e9+3e9+1e9+2e9+5e8 {
		t.Errorf("totals = %d, %d, %d", n, total, unknown)
	}

	// Two entries with the very same path: exactly one acts.
	a := item("a", "Same A", 1e9, "/h/same")
	b := item("b", "Same B", 1e9, "/h/same")
	es = buildEntries([]core.Item{a, b})
	for _, e := range es {
		e.Decision = core.MarkDelete
	}
	plan = makePlan(es)
	acting := 0
	for _, s := range plan {
		if s.includedIn == nil {
			acting++
		}
	}
	if acting != 1 {
		t.Errorf("%d steps act on the same path, want 1", acting)
	}
}

func TestParseKey(t *testing.T) {
	cases := map[string][2]string{
		"d":        {"d", ""},
		"  D  ":    {"d", ""},
		"j 4b":     {"j", "4b"},
		"J4B":      {"j", "4B"},
		"j#4b":     {"j", "#4b"},
		"j":        {"j", ""},
		"jump":     {"jump", ""},
		"help me":  {"help", "me"},
		"":         {"", ""},
		"q   now ": {"q", "now"},
	}
	for in, want := range cases {
		k, a := parseKey(in)
		if k != want[0] || a != want[1] {
			t.Errorf("parseKey(%q) = %q, %q; want %q, %q", in, k, a, want[0], want[1])
		}
	}
}

func TestScanRoots(t *testing.T) {
	got := scanRoots("/h", []string{"/h/code", "/data", "/data/x", "/data", ""})
	if strings.Join(got, ",") != filepath.FromSlash("/h")+","+filepath.FromSlash("/data") {
		t.Errorf("scanRoots = %v", got)
	}
}
