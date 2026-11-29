package ui

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Z4K10-AI/askclean/internal/core"
)

func TestSafeTextEscapesControlCharacters(t *testing.T) {
	cases := map[string]string{
		"plain/path":                        "plain/path",
		"日本語 ok":                            "日本語 ok",
		"a\rb":                              `a\rb`,
		"a\nb\tc":                           `a\nb\tc`,
		"x\x1b[2Ky":                         `x\x1b[2Ky`,
		"inv\u202efdp.exe":                  `inv\u202efdp.exe`,
		"bad\xffbyte":                       `bad\xffbyte`,
		"del\x7f":                           `del\x7f`,
		"c1\u0085":                          `c1\u0085`,
		"zero\u200bwidth":                   `zero\u200bwidth`,
		"line\u2028sep":                     `line\u2028sep`,
		"bom\ufeff":                         `bom\ufeff`,
		"family \U0001F468\u200d\U0001F469": "family \U0001F468\u200d\U0001F469",
		"replacement \uFFFD ok":             "replacement \uFFFD ok",
	}
	for in, want := range cases {
		if got := safeText(in); got != want {
			t.Errorf("safeText(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestScrubLineKeepsColoursOnly(t *testing.T) {
	in := ansiBold + "ok" + ansiReset + " name\r\x1b[1A\x1b[2K end"
	got := scrubLine(in)
	if !strings.HasPrefix(got, ansiBold+"ok"+ansiReset) {
		t.Errorf("colour codes lost: %q", got)
	}
	if strings.Contains(got, "\r") || strings.Contains(got, "\x1b[1A") || strings.Contains(got, "\x1b[2K") {
		t.Errorf("control sequences passed through: %q", got)
	}
	var b strings.Builder
	term := NewPlainTerm(&b, 80)
	term.Line("before\rafter")
	term.Prompt("q\x1b[2J? ")
	term.Echo("ans\r")
	if s := b.String(); strings.Contains(s, "\r") || strings.Contains(s, "\x1b") {
		t.Errorf("Term printed control characters: %q", s)
	}
}

func TestUnquoteTyped(t *testing.T) {
	cases := []struct{ in, goos, want string }{
		{`/Volumes/My\ Drive/Back\ up`, "darwin", "/Volumes/My Drive/Back up"},
		{`'/Volumes/My Drive'`, "darwin", "/Volumes/My Drive"},
		{`"/media/me/My Drive"`, "linux", "/media/me/My Drive"},
		{`"E:\My Backups"`, "windows", `E:\My Backups`},
		{`E:\Backups`, "windows", `E:\Backups`},
		{"/plain", "linux", "/plain"},
	}
	for _, c := range cases {
		if got := unquoteTyped(c.in, c.goos); got != c.want {
			t.Errorf("unquoteTyped(%q, %s) = %q, want %q", c.in, c.goos, got, c.want)
		}
	}
}

func TestResolveHomeFollowsALinkedHome(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need extra rights on Windows")
	}
	root := t.TempDir()
	real := filepath.Join(root, "home")
	os.MkdirAll(real, 0o755)
	link := filepath.Join(root, "homelink")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	want, _ := filepath.EvalSymlinks(real)
	if got := resolveHome(link); got != want {
		t.Errorf("resolveHome(link) = %q, want %q", got, want)
	}
	if got := resolveHome(real); got != real {
		t.Errorf("a home that is not a link changed: %q", got)
	}
	if got := resolveHome(filepath.Join(root, "missing")); got != filepath.Join(root, "missing") {
		t.Errorf("a missing home changed: %q", got)
	}
}

// The plan never deletes a folder holding an item the person chose to keep
// or to move, even if the review let that through.
func TestPlanBlocksDeletingKeptOrMovedItems(t *testing.T) {
	for _, d := range []core.Decision{core.Keep, core.MarkMove} {
		te := newTenv(t, input(""), 100)
		big := te.dir("Projects/Old")
		inner := te.dir("Projects/Old/photos")
		outer := &entry{Entry: core.Entry{Num: "1", Item: item("large|old", "Projects/Old", 9e9, big), Decision: core.MarkDelete}}
		in := &entry{Entry: core.Entry{Num: "2", Item: item("photos", "Old photos", 2e9, inner), Decision: d}}
		if d == core.MarkMove {
			in.MoveTo = t.TempDir()
		}
		outer.snaps = []pathSnap{snapPath(big)}
		in.snaps = []pathSnap{snapPath(inner)}
		es := []*entry{outer, in}
		plan := makePlan(es)
		if len(plan[0].conflicts) != 1 {
			t.Fatalf("decision %v: no conflict found", d)
		}
		if n, _, _ := planTotals(plan); n != 0 {
			t.Errorf("decision %v: blocked steps counted: %d", d, n)
		}
		a := newActor(te.env, Options{}, te.prot)
		a.printSummary(plan)
		a.run(context.Background(), plan)
		if c := te.act.Calls(); len(c) != 0 {
			t.Fatalf("decision %v: acted: %v", d, c)
		}
		if !strings.Contains(te.output(), "NOT done") {
			t.Errorf("decision %v: not reported:\n%s", d, te.output())
		}
	}
}

func TestPlanReportsPathsPartlyInside(t *testing.T) {
	te := newTenv(t, input(""), 100)
	big := te.dir("Projects/bigapp")
	nm1 := te.dir("Projects/bigapp/node_modules")
	nm2 := te.dir("code/other/node_modules")
	outer := &entry{Entry: core.Entry{Num: "1", Item: item("large|big", "Projects/bigapp", 9e9, big), Decision: core.MarkDelete}}
	nm := &entry{Entry: core.Entry{Num: "2", Item: item("nm", "node_modules in 2 projects", 2e9, nm1, nm2)}}
	plan := makePlan([]*entry{outer, nm})
	if len(plan) != 1 || len(plan[0].partly) != 1 {
		t.Fatalf("partly = %v", plan[0].partly)
	}
	newActor(te.env, Options{}, te.prot).printSummary(plan)
	if !strings.Contains(flat(te.output()), "Also deleted with it: 1 of the 2 paths of #2 node_modules in 2 projects") {
		t.Errorf("summary:\n%s", te.output())
	}
}

func TestTreeFingerprintNoticesChanges(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "sub"), 0o755)
	os.WriteFile(filepath.Join(root, "sub", "a.txt"), []byte("one"), 0o644)
	fp1, err := treeFingerprint(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if fp2, _ := treeFingerprint(ctx, root); fp2 != fp1 {
		t.Fatal("not stable")
	}
	os.WriteFile(filepath.Join(root, "sub", "b.txt"), []byte("two"), 0o644)
	if fp3, _ := treeFingerprint(ctx, root); fp3 == fp1 {
		t.Error("a new file was not noticed")
	}
	if _, err := treeFingerprint(ctx, filepath.Join(root, "missing")); err == nil {
		t.Error("a missing folder gave a fingerprint")
	}
}

// A folder replaced by another folder of the same name (not the one the
// person reviewed) is not touched.
func TestRecheckNoticesAReplacedFolder(t *testing.T) {
	te := newTenv(t, input(""), 100)
	p := te.dir("Library/Caches/Big")
	snap := snapPath(p)
	a := newActor(te.env, Options{}, te.prot)
	if ok, why := a.recheck(p, snap); !ok {
		t.Fatalf("unchanged folder refused: %s", why)
	}
	os.Rename(p, p+".old")
	os.MkdirAll(p, 0o755)
	if ok, _ := a.recheck(p, snap); ok {
		t.Fatal("a replaced folder passed the re-check")
	}
}

// An item inside a marked folder whose step will not be done (it holds a
// kept item) is not shown as going with that folder.
func TestGoesWithIgnoresBlockedSteps(t *testing.T) {
	te := newTenv(t, input(""), 100)
	big := te.dir("Projects/Old")
	kept := te.dir("Projects/Old/photos")
	cache := te.dir("Projects/Old/cache")
	outer := &entry{Entry: core.Entry{Num: "1", Item: item("large|old", "Projects/Old", 9e9, big), Decision: core.MarkDelete}}
	k := &entry{Entry: core.Entry{Num: "2", Item: item("photos", "Old photos", 2e9, kept), Decision: core.Keep}}
	c := &entry{Entry: core.Entry{Num: "3", Item: item("cache", "A cache", 1e9, cache)}}
	es := []*entry{outer, k, c}
	markGoesWith(es)
	if c.with != nil {
		t.Errorf("shown as going with %s, which will not be done", c.with.num())
	}
	k.Decision = core.Undecided
	markGoesWith(es)
	if c.with != outer {
		t.Errorf("with = %v, want #1", c.with)
	}
}
