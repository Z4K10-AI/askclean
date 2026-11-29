package ui

// Regression tests for problems found in review. Each one failed before
// its fix. They only use the public flow (Review, Dupes, Move) with fake
// actions on a fake home folder in t.TempDir().

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Z4K10-AI/askclean/internal/core"
	"github.com/Z4K10-AI/askclean/internal/fsutil"
	"github.com/Z4K10-AI/askclean/internal/move"
	"github.com/Z4K10-AI/askclean/internal/rules"
	"github.com/Z4K10-AI/askclean/internal/scan"
)

// A Trash failure is followed by [p] (delete permanently) after the kept
// copy disappeared: the extra copy, now the only one, must not be deleted.
func TestDupesPermanentAfterTrashFailureRechecksTheKeptCopy(t *testing.T) {
	te, root, paths := dupesTenv(t)
	te.act.trashErr = func(string) error { return errors.New("the Trash is not available") }
	script := []string{"1", "yes", "p", "permanently", "s"}
	hooks := map[int]func(){2: func() { os.Remove(paths[0]) }} // the kept copy goes away
	if err := te.dupes(Options{}, root, script, hooks); err != nil {
		t.Fatal(err)
	}
	if n := te.act.count("remove "); n != 0 {
		t.Fatalf("deleted permanently although the kept copy is gone: %v", te.act.Calls())
	}
	if !strings.Contains(te.output(), "the copy you keep") {
		t.Errorf("no reason given:\n%s", te.output())
	}
}

// [r] retries the Trash only if both copies are still identical.
func TestDupesRetryAfterTrashFailureRechecksTheContent(t *testing.T) {
	te, root, paths := dupesTenv(t)
	te.act.trashErr = func(string) error { return errors.New("the Trash is not available") }
	script := []string{"1", "yes", "r", "s"}
	hooks := map[int]func(){2: func() {
		// Same length, different bytes.
		os.WriteFile(paths[1], []byte(strings.Repeat("DIFF picture bytes ", 200)), 0o644)
	}}
	if err := te.dupes(Options{}, root, script, hooks); err != nil {
		t.Fatal(err)
	}
	if n := te.act.count("trash " + paths[1]); n != 1 {
		t.Fatalf("trash of the changed copy = %d, want 1 (no retry): %v", n, te.act.Calls())
	}
	if !strings.Contains(te.output(), "no longer identical") {
		t.Errorf("no reason given:\n%s", te.output())
	}
}

// Known items below --min-size are still passed to Unknown, so their bytes
// are not offered again as one big unknown folder; and a small known item
// inside an unknown folder that is listed is shown too.
func TestSmallKnownItemsAreGivenToUnknown(t *testing.T) {
	te := newTenv(t, input("q\n"), 120)
	sims := te.dir("Library/Developer/CoreSimulator/Devices")
	derived := te.dir("Library/Developer/Xcode/DerivedData")
	dev := filepath.Join(te.home, "Library", "Developer")
	adv := item("sims", "iOS Simulator devices", 40e6, sims)
	adv.AdviceOnly, adv.Recommend, adv.Advice = true, core.RecAdvice, "Use xcrun simctl delete unavailable."
	all := []core.Item{adv, item("derived", "Xcode DerivedData", 40e6, derived)}
	te.env.Scan.Detect = func(ctx context.Context, opt rules.Options) ([]core.Item, error) {
		limit := opt.MinSize
		if limit == 0 {
			limit = rules.DefaultMinSize
		}
		var out []core.Item
		for _, it := range all {
			if opt.MinSize < 0 || it.Size >= limit {
				out = append(out, it)
			}
		}
		return out, nil
	}
	var gotKnown []core.Item
	te.env.Scan.Unknown = func(ctx context.Context, roots []string, known []core.Item, minSize int64, progress func(string)) ([]core.Item, error) {
		gotKnown = known
		return []core.Item{item("large|dev", "Library/Developer", 2e9, dev)}, nil
	}
	if err := te.review(Options{MinSize: 1e9}); err != nil {
		t.Fatal(err)
	}
	if len(gotKnown) != 2 {
		t.Fatalf("Unknown was given %d known items, want both small ones: %v", len(gotKnown), gotKnown)
	}
	out := te.output()
	if !strings.Contains(out, "Inside it:") || !strings.Contains(out, "iOS Simulator devices") {
		t.Errorf("the small item inside the listed folder is not shown:\n%s", out)
	}
}

// [s] on an item already marked takes the mark off, as it says.
func TestSkipTakesTheMarkOff(t *testing.T) {
	te := newTenv(t, input("d\nb\ns\nq\nyes\n"), 100)
	a := te.dir("Library/Caches/A")
	b := te.dir("Library/Caches/B")
	te.known = []core.Item{item("a", "Cache A", 3e9, a), item("b", "Cache B", 2e9, b)}
	if err := te.review(Options{}); err != nil {
		t.Fatal(err)
	}
	if c := te.act.Calls(); len(c) != 0 {
		t.Fatalf("a skipped item was acted on: %v", c)
	}
	if !strings.Contains(te.output(), "no longer marked") {
		t.Errorf("output:\n%s", te.output())
	}
}

func nestedTenv(t *testing.T, in string, outerSize, innerSize float64) (*tenv, string, string) {
	te := newTenv(t, input(in), 100)
	big := te.dir("Projects/Old")
	inner := te.dir("Projects/Old/photos")
	te.unknown = []core.Item{item("large|old", "Projects/Old", int64(outerSize), big)}
	te.known = []core.Item{item("photos", "Old photos", int64(innerSize), inner)}
	return te, big, inner
}

// [k] on an item inside a folder marked to be deleted: the kept item must
// never be deleted with that folder.
func TestKeepInsideAFolderMarkedToDelete(t *testing.T) {
	te, big, _ := nestedTenv(t, "d\nk\nyes\n", 9e9, 2e9)
	if err := te.review(Options{}); err != nil {
		t.Fatal(err)
	}
	if n := te.act.count("trash " + big); n != 0 {
		t.Fatalf("the folder holding a kept item was deleted: %v", te.act.Calls())
	}
	if !strings.Contains(te.output(), "which you marked to delete") {
		t.Errorf("no explanation:\n%s", te.output())
	}
}

// [m] on an item inside a folder marked to be deleted: it must not be
// deleted without ever being copied.
func TestMoveInsideAFolderMarkedToDelete(t *testing.T) {
	t.Run("mark kept on the folder", func(t *testing.T) {
		te, _, _ := nestedTenv(t, "d\nm\nn\nq\nyes\n", 9e9, 2e9)
		if err := te.review(Options{}); err != nil {
			t.Fatal(err)
		}
		// The person did not take the folder's mark off, so the item inside
		// goes with the folder, as the summary says, and is never moved.
		if !strings.Contains(te.output(), "which you marked to delete") {
			t.Errorf("no explanation:\n%s", te.output())
		}
		if te.act.count("copy ") != 0 {
			t.Fatalf("copied although it was not marked to move: %v", te.act.Calls())
		}
	})
	t.Run("mark taken off the folder", func(t *testing.T) {
		dest := t.TempDir()
		te, big, inner := nestedTenv(t, "d\nm\ny\n"+dest+"\nyes\ny\n", 9e9, 2e9)
		if err := te.review(Options{}); err != nil {
			t.Fatal(err)
		}
		if slices.Contains(te.act.Calls(), "trash "+big) {
			t.Fatalf("the folder holding an item marked to move was deleted: %v", te.act.Calls())
		}
		if te.act.count("copy "+inner) != 1 {
			t.Fatalf("the item was not copied: %v\n%s", te.act.Calls(), te.output())
		}
	})
}

// [m] inside a folder marked to delete, "y" to take that mark off, then no
// usable destination: nothing changed, so the folder is still marked and
// the person is not told otherwise.
func TestMoveInsideDeletedFolderWithBadDestinationKeepsTheMark(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-such-folder")
	te, big, _ := nestedTenv(t, "d\nm\ny\n"+missing+"\nq\nyes\n", 9e9, 2e9)
	if err := te.review(Options{}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(te.output(), "no longer marked") {
		t.Errorf("the delete mark was taken off although nothing was moved:\n%s", te.output())
	}
	if c := te.act.Calls(); len(c) != 1 || c[0] != "trash "+big {
		t.Fatalf("calls = %v, want the folder still marked and trashed once", c)
	}
}

// [d] on a folder holding an item kept just before asks first.
func TestDeleteFolderHoldingAKeptItemAsks(t *testing.T) {
	t.Run("not confirmed", func(t *testing.T) {
		te, big, _ := nestedTenv(t, "k\nd\nyes\n", 1e9, 6e9) // the item inside is bigger, so it comes first
		if err := te.review(Options{}); err != nil {
			t.Fatal(err)
		}
		if n := te.act.count("trash " + big); n != 0 {
			t.Fatalf("deleted the folder holding a kept item: %v", te.act.Calls())
		}
		if !strings.Contains(te.output(), "also deletes what is inside it") {
			t.Errorf("no question:\n%s", te.output())
		}
	})
	t.Run("confirmed", func(t *testing.T) {
		te, big, _ := nestedTenv(t, "k\nd\ny\nyes\n", 1e9, 6e9)
		if err := te.review(Options{}); err != nil {
			t.Fatal(err)
		}
		if c := te.act.Calls(); len(c) != 1 || c[0] != "trash "+big {
			t.Fatalf("calls = %v, want the folder once", c)
		}
		if !strings.Contains(te.output(), "Also deleted with it: #1 Old photos") {
			t.Errorf("summary hides the item inside:\n%s", te.output())
		}
	})
}

// The risk explanation never claims an item comes back; that is the
// "Comes back by itself" line's job, and it can say "no".
func TestRiskTextDoesNotClaimRegeneration(t *testing.T) {
	for _, r := range []core.Risk{core.RiskSafe, core.RiskCaution, core.RiskCareful} {
		if s := riskText(r); strings.Contains(s, "comes back") {
			t.Errorf("riskText(%v) = %q", r, s)
		}
	}
}

// --dry-run changes nothing, not even the remembered Keep choices.
func TestDryRunKeepsRememberedChoices(t *testing.T) {
	te := newTenv(t, input("k\nk\n"), 100)
	a := te.dir("Library/Caches/A")
	b := te.dir("Library/Caches/B")
	c := te.dir("Library/Caches/C")
	te.known = []core.Item{item("a", "A cache", 3e9, a), item("b", "B cache", 2e9, b)}
	if err := te.review(Options{}); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(te.cfg, stateFile))
	if err != nil {
		t.Fatal(err)
	}
	te.known = append(te.known, item("c", "C cache", 1e9, c))
	te.env.In = NewInput(input("j 1\nd\nk\n\n"))
	if err := te.review(Options{DryRun: true}); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(filepath.Join(te.cfg, stateFile))
	if string(after) != string(before) {
		t.Fatalf("a dry run changed state.json:\nbefore %s\nafter  %s", before, after)
	}
}

// "b" at the confirmation goes back to the review with the marks kept.
func TestBackFromTheSummary(t *testing.T) {
	te := newTenv(t, input("d\nd\nb\nj 2\ns\n\nyes\n"), 100)
	a := te.dir("Library/Caches/A")
	b := te.dir("Library/Caches/B")
	te.known = []core.Item{item("a", "A cache", 3e9, a), item("b", "B cache", 2e9, b)}
	if err := te.review(Options{}); err != nil {
		t.Fatal(err)
	}
	if c := te.act.Calls(); len(c) != 1 || c[0] != "trash "+a {
		t.Fatalf("calls = %v, want only A", c)
	}
}

// A destination dragged into the terminal (escaped spaces) or quoted.
func TestMoveDestinationAsDraggedIn(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("backslash escapes are not used on Windows")
	}
	dest := filepath.Join(t.TempDir(), "My Backups")
	os.MkdirAll(dest, 0o755)
	for name, typed := range map[string]string{
		"escaped": strings.ReplaceAll(dest, " ", `\ `),
		"quoted":  "'" + dest + "'",
	} {
		t.Run(name, func(t *testing.T) {
			te, src, _ := moveTenv(t, "")
			te.env.In = NewInput(input("m\n" + typed + "\nyes\nn\n"))
			if err := te.review(Options{}); err != nil {
				t.Fatal(err)
			}
			if te.act.count("copy "+src) != 1 {
				t.Fatalf("not accepted: %v\n%s", te.act.Calls(), te.output())
			}
		})
	}
}

// Ctrl+C during the review still remembers the Keep choices made.
func TestCtrlCDuringReviewRemembersKeeps(t *testing.T) {
	te := newTenv(t, nil, 100)
	var ps []string
	for _, n := range []string{"A", "B", "C"} {
		ps = append(ps, te.dir("Library/Caches/"+n))
	}
	te.known = []core.Item{item("a", "A", 3e9, ps[0]), item("b", "B", 2e9, ps[1]), item("c", "C", 1e9, ps[2])}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	te.env.In = NewInput(&scriptReader{lines: []string{"k", "d", "d"}, hooks: map[int]func(){1: cancel}})
	if err := Review(ctx, te.env, Options{}); !errors.Is(err, ErrInterrupted) {
		t.Fatalf("err = %v", err)
	}
	data, err := os.ReadFile(filepath.Join(te.cfg, stateFile))
	if err != nil || !strings.Contains(string(data), `"a"`) {
		t.Fatalf("Keep not remembered after Ctrl+C: %s %v", data, err)
	}
	if c := te.act.Calls(); len(c) != 0 {
		t.Fatalf("acted: %v", c)
	}
}

// The summary numbers items as #1, like everywhere else.
func TestSummaryNumbersHaveHash(t *testing.T) {
	te := oneItem(t, "d\nno\n")
	if err := te.review(Options{}); err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`\n  #1 +Move to the Trash`).MatchString(te.output()) {
		t.Errorf("summary line without #:\n%s", te.output())
	}
}

// Typing just an item's number goes to that item.
func TestTypingANumberJumps(t *testing.T) {
	te := newTenv(t, input("#3\nd\nq\nno\n"), 100)
	var ps []string
	for _, n := range []string{"A", "B", "C"} {
		ps = append(ps, te.dir("Library/Caches/"+n))
	}
	te.known = []core.Item{item("a", "A", 3e9, ps[0]), item("b", "B", 2e9, ps[1]), item("c", "C", 1e9, ps[2])}
	if err := te.review(Options{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(te.output(), "Marked #3 to be deleted") {
		t.Errorf("did not jump:\n%s", te.output())
	}
}

// [l] on a folder the system does not let askclean read explains why.
func TestListPermissionDeniedExplains(t *testing.T) {
	te := oneItem(t, "l\nq\n")
	te.env.Scan.Largest = func(ctx context.Context, root string, limit int) ([]scan.Entry, error) {
		return nil, &fs.PathError{Op: "open", Path: root, Err: fs.ErrPermission}
	}
	if err := te.review(Options{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(flat(te.output()), "Full Disk Access") {
		t.Errorf("no hint:\n%s", te.output())
	}
}

// A folder above a marked path that becomes a link to somewhere else
// between the review and acting: nothing is touched.
func TestParentSwappedForLinkIsSkipped(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need extra rights on Windows")
	}
	te := newTenv(t, nil, 100)
	nm := te.dir("code/app2/node_modules")
	app := filepath.Dir(nm)
	victim := filepath.Join(t.TempDir(), "victim")
	os.MkdirAll(filepath.Join(victim, "node_modules"), 0o755)
	os.WriteFile(filepath.Join(victim, "node_modules", "canary.txt"), []byte("keep me"), 0o644)
	te.known = []core.Item{item("nm", "node_modules in 1 project", 5e9, nm)}
	te.env.In = NewInput(&scriptReader{
		lines: []string{"d", "yes"},
		hooks: map[int]func(){1: func() {
			if err := os.Rename(app, app+".bak"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(victim, app); err != nil {
				t.Fatal(err)
			}
		}},
	})
	if err := te.review(Options{}); err != nil {
		t.Fatal(err)
	}
	if c := te.act.Calls(); len(c) != 0 {
		t.Fatalf("acted through a swapped parent folder: %v", c)
	}
}

// Moving: something saved into the original (or the copy removed) after
// the copy was verified, while askclean waits for the answer: the original
// is not deleted.
func TestMoveDoesNotDeleteAChangedOriginal(t *testing.T) {
	cases := map[string]func(src, dest string){
		"new file": func(src, dest string) {
			os.WriteFile(filepath.Join(src, "new-after-check.txt"), []byte("new work"), 0o644)
		},
		"edited file": func(src, dest string) {
			os.WriteFile(filepath.Join(src, "data.bin"), []byte("edited after the check, longer"), 0o644)
		},
		"copy removed": func(src, dest string) {
			os.RemoveAll(filepath.Join(dest, filepath.Base(src)))
		},
		"copy edited": func(src, dest string) {
			os.WriteFile(filepath.Join(dest, filepath.Base(src), "data.bin"), []byte("the copy was changed after the check"), 0o644)
		},
	}
	for name, change := range cases {
		for _, permanent := range []bool{false, true} {
			t.Run(name, func(t *testing.T) {
				te, src, dest := moveTenv(t, "")
				word, del := "yes", "y"
				if permanent {
					word, del = "permanently", "permanently"
				}
				te.env.In = NewInput(&scriptReader{
					lines: []string{"m", dest, word, del},
					hooks: map[int]func(){3: func() { change(src, dest) }},
				})
				if err := te.review(Options{Permanent: permanent}); err != nil {
					t.Fatal(err)
				}
				if te.act.count("trash ") != 0 || te.act.count("remove ") != 0 {
					t.Fatalf("the original was deleted after it changed: %v", te.act.Calls())
				}
			})
		}
	}
}

// A permanent delete of the original that fails part-way does not say the
// original was kept.
func TestMovePartlyDeletedOriginalIsReported(t *testing.T) {
	te, src, dest := moveTenv(t, "")
	te.act.removeErr = func(p string) error {
		os.Remove(filepath.Join(p, "data.bin")) // one file went, then it failed
		return errors.New("resource busy")
	}
	te.env.In = NewInput(input("m\n" + dest + "\npermanently\npermanently\ns\n"))
	if err := te.review(Options{Permanent: true}); err != nil {
		t.Fatal(err)
	}
	out := flat(te.output())
	if strings.Contains(out, "original kept") {
		t.Errorf("says the original was kept:\n%s", te.output())
	}
	if !strings.Contains(out, "PARTLY") {
		t.Errorf("does not say it was partly deleted:\n%s", te.output())
	}
	_ = src
}

// Entries of an unusual type that were not copied are not said to "hold no
// data".
func TestNotCopiedHeadingIsNeutral(t *testing.T) {
	te, _, dest := moveTenv(t, "")
	te.act.copyFn = func(ctx context.Context, s, d string, opt move.Options) (move.Result, error) {
		return move.Result{Source: s, Dest: filepath.Join(d, "Clips"), Verified: false,
			Skipped: []string{"cloud.docx (unusual file type; not copied)"}, Mismatches: []string{"not copied: cloud.docx"}}, nil
	}
	te.env.In = NewInput(input("m\n" + dest + "\nyes\n"))
	if err := te.review(Options{}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(te.output(), "hold no data") {
		t.Errorf("misleading heading:\n%s", te.output())
	}
}

// The summary lists every path of an item, however many.
func TestSummaryListsEveryPath(t *testing.T) {
	te := newTenv(t, input("d\nno\n"), 100)
	var ps []string
	for i := 0; i < 9; i++ {
		ps = append(ps, te.dir("code/p"+string(rune('a'+i))+"/node_modules"))
	}
	te.known = []core.Item{item("nm", "node_modules in 9 projects", 9e9, ps...)}
	if err := te.review(Options{}); err != nil {
		t.Fatal(err)
	}
	out := te.output()
	sum := out[strings.Index(out, "Here is exactly what askclean will do"):]
	for _, p := range ps {
		if !strings.Contains(sum, te.env.tilde(p)) {
			t.Errorf("summary lacks %s:\n%s", p, sum)
		}
	}
}

// Control characters in a name are shown as visible escapes, never sent to
// the terminal.
func TestControlCharactersInNamesAreEscaped(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not allow control characters in file names")
	}
	te := newTenv(t, input("d\nyes\n"), 200)
	name := "junk\r        ~/Library/Caches/com.example.cache\x1b[2K\t\n"
	p := filepath.Join(te.home, name)
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Skip("cannot make such a name here:", err)
	}
	te.unknown = []core.Item{item("large|junk", name, 3e9, p)}
	if err := te.review(Options{}); err != nil {
		t.Fatal(err)
	}
	out := te.output()
	if strings.ContainsAny(out, "\r") || strings.Contains(out, "\x1b[2K") {
		t.Fatalf("raw control characters printed: %q", out)
	}
	if !strings.Contains(out, `junk\r`) {
		t.Errorf("name not shown escaped:\n%s", out)
	}
	if c := te.act.Calls(); len(c) != 1 || c[0] != "trash "+p {
		t.Fatalf("the real path was not acted on: %q", c)
	}
	// The saved checklist and the history log hold no raw control
	// characters either, and the log keeps one line per action.
	md, err := os.ReadFile(filepath.Join(te.cfg, checklistFile))
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(string(md), "\r\x1b\t") {
		t.Errorf("checklist.md holds raw control characters: %q", md)
	}
	hist, err := os.ReadFile(filepath.Join(te.cfg, historyFile))
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(string(hist), "\r\x1b") || strings.Count(string(hist), "\n") != 1 {
		t.Errorf("history.log is not one clean line: %q", hist)
	}
	if !strings.Contains(string(hist), `junk\r`) {
		t.Errorf("history.log does not show the name escaped: %q", hist)
	}
}

// Ctrl+C in the middle of an item with several paths: every path left is
// reported as not done.
func TestCtrlCMidItemCountsEveryPathLeft(t *testing.T) {
	te := newTenv(t, input("d\nyes\n"), 100)
	var ps []string
	for i := 0; i < 4; i++ {
		ps = append(ps, te.dir("code/p"+string(rune('a'+i))+"/node_modules"))
	}
	te.known = []core.Item{item("nm", "node_modules in 4 projects", 4e9, ps...)}
	ctx, cancel := context.WithCancel(context.Background())
	te.act.onTrash = func(string) { cancel() }
	if err := Review(ctx, te.env, Options{}); !errors.Is(err, ErrInterrupted) {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(te.output(), "3 not done") {
		t.Errorf("remaining paths not counted:\n%s", te.output())
	}
}

// The room needed on the destination is the length of the files, not the
// space they take here (sparse files, hard links).
func TestMoveDestinationRoomUsesTheCopySize(t *testing.T) {
	te, src, dest := moveTenv(t, "")
	os.WriteFile(filepath.Join(src, "disk.img"), make([]byte, 50_000), 0o644)
	te.unknown[0].Size = 4096 // what it takes on this disk
	te.free = 20_000
	te.env.In = NewInput(input("m\n" + dest + "\nq\nyes\n"))
	if err := te.review(Options{}); err != nil {
		t.Fatal(err)
	}
	if te.act.count("copy ") != 0 {
		t.Fatalf("accepted a destination without room: %v", te.act.Calls())
	}
	if !strings.Contains(te.output(), "free on that drive") {
		t.Errorf("no reason:\n%s", te.output())
	}
}

// `askclean move` checks the destination's room against the length of the
// files too, before asking for yes.
func TestMoveCommandRoomUsesTheCopySize(t *testing.T) {
	te := newTenv(t, input("yes\ny\n"), 100)
	src := te.dir("Movies/Clips")
	os.WriteFile(filepath.Join(src, "disk.img"), make([]byte, 50_000), 0o644)
	te.env.Scan.DirSize = func(ctx context.Context, p string, opt fsutil.SizeOptions) (fsutil.SizeInfo, error) {
		return fsutil.SizeInfo{Allocated: 4096, Apparent: 50_010, Files: 2}, nil // sparse: little on disk
	}
	te.free = 20_000
	err := Move(context.Background(), te.env, Options{}, src, t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "free on that drive") {
		t.Fatalf("err = %v, want not enough room", err)
	}
	if c := te.act.Calls(); len(c) != 0 {
		t.Fatalf("acted: %v", c)
	}
	if strings.Contains(te.output(), "Type yes") {
		t.Errorf("asked for yes although the copy cannot fit:\n%s", te.output())
	}
}
