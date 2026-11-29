package ui

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Z4K10-AI/askclean/internal/core"
	"github.com/Z4K10-AI/askclean/internal/move"
	"github.com/Z4K10-AI/askclean/internal/rules"
	"github.com/Z4K10-AI/askclean/internal/trash"
)

// oneItem is a fake home with one deletable cache.
func oneItem(t *testing.T, in string, opt ...func(*tenv)) *tenv {
	te := newTenv(t, input(in), 100)
	p := te.dir("Library/Caches/Big")
	te.known = []core.Item{item("cache-big", "Big cache", 5_000_000_000, p)}
	for _, o := range opt {
		o(te)
	}
	return te
}

func TestOnlyYesGoesAhead(t *testing.T) {
	for _, answer := range []string{"y", "YES please", "", "no", "yess", "ye s", "permanently"} {
		t.Run(answer, func(t *testing.T) {
			te := oneItem(t, "d\n"+answer+"\n")
			if err := te.review(Options{}); err != nil {
				t.Fatal(err)
			}
			if c := te.act.Calls(); len(c) != 0 {
				t.Fatalf("answer %q acted: %v", answer, c)
			}
			if !strings.Contains(te.output(), "Cancelled. Nothing was changed.") {
				t.Errorf("missing cancel message:\n%s", te.output())
			}
		})
	}
	t.Run("EOF at the confirmation", func(t *testing.T) {
		te := oneItem(t, "d\n")
		if err := te.review(Options{}); err != nil {
			t.Fatal(err)
		}
		if c := te.act.Calls(); len(c) != 0 {
			t.Fatalf("EOF acted: %v", c)
		}
	})
	for _, yes := range []string{"yes", "YES", "  Yes  ", "yes\r"} {
		t.Run("accepts "+yes, func(t *testing.T) {
			te := oneItem(t, "d\n"+yes+"\n")
			if err := te.review(Options{}); err != nil {
				t.Fatal(err)
			}
			if n := te.act.count("trash "); n != 1 {
				t.Fatalf("trash calls = %d, want 1 (%v)", n, te.act.Calls())
			}
			if n := te.act.count("remove "); n != 0 {
				t.Fatalf("remove called without --permanent")
			}
		})
	}
}

func TestEOFDuringReviewActsOnNothing(t *testing.T) {
	te := newTenv(t, input("d\n"), 100)
	a := te.dir("Library/Caches/A")
	b := te.dir("Library/Caches/B")
	te.known = []core.Item{item("a", "A cache", 3e9, a), item("b", "B cache", 2e9, b)}
	if err := te.review(Options{}); err != nil {
		t.Fatal(err)
	}
	if c := te.act.Calls(); len(c) != 0 {
		t.Fatalf("acted after EOF: %v", c)
	}
	if !strings.Contains(te.output(), "The input ended") {
		t.Errorf("no EOF message:\n%s", te.output())
	}
	if _, err := os.Stat(filepath.Join(te.cfg, historyFile)); err == nil {
		t.Error("history.log written although nothing was done")
	}
}

func TestProtectedItemsCannotBeMarked(t *testing.T) {
	te := oneItem(t, "d\nm\n/somewhere\nq\nyes\n", func(te *tenv) {
		te.prot.blocked[te.known[0].Paths[0]] = "on your protected list (test)"
	})
	if err := te.review(Options{}); err != nil {
		t.Fatal(err)
	}
	if c := te.act.Calls(); len(c) != 0 {
		t.Fatalf("protected item acted on: %v", c)
	}
	out := te.output()
	for _, want := range []string{"askclean will not delete #1: it is protected (on your protected list (test))", "askclean will not move #1", lockMark, "protected", "Nothing is marked"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestAdviceOnlyItemsCannotBeMarked(t *testing.T) {
	te := oneItem(t, "d\nm\nk\n", func(te *tenv) {
		it := &te.known[0]
		it.AdviceOnly, it.Recommend, it.Advice = true, core.RecAdvice, "Run `docker system prune`."
	})
	if err := te.review(Options{}); err != nil {
		t.Fatal(err)
	}
	if c := te.act.Calls(); len(c) != 0 {
		t.Fatalf("advice-only item acted on: %v", c)
	}
	out := te.output()
	if strings.Count(out, "Run `docker system prune`.") < 2 {
		t.Errorf("advice not explained on refusal:\n%s", out)
	}
	if !strings.Contains(out, "see advice") || !strings.Contains(out, "askclean does not delete #1 itself") {
		t.Errorf("missing advice-only wording:\n%s", out)
	}
}

func TestDryRunChangesNothing(t *testing.T) {
	te := newTenv(t, nil, 250)
	a := te.dir("Library/Caches/A")
	b := te.dir("Movies/Clips")
	dest := t.TempDir()
	te.known = []core.Item{item("a", "A cache", 3e9, a)}
	te.unknown = []core.Item{item("large|b", "Movies/Clips", 2e9, b)}
	te.env.In = NewInput(input("d\nm\n" + dest + "\nyes\nyes\ny\n"))
	if err := te.review(Options{DryRun: true}); err != nil {
		t.Fatal(err)
	}
	if c := te.act.Calls(); len(c) != 0 {
		t.Fatalf("dry run called actions: %v", c)
	}
	if _, err := os.Stat(filepath.Join(te.cfg, historyFile)); err == nil {
		t.Fatal("dry run wrote history.log")
	}
	md, err := os.ReadFile(filepath.Join(te.cfg, checklistFile))
	if err != nil {
		t.Fatalf("dry run did not save the checklist: %v", err)
	}
	if !strings.Contains(string(md), "dry run") {
		t.Errorf("checklist does not say dry run:\n%s", md)
	}
	out := te.output()
	for _, want := range []string{"DRY RUN", "Move to the Trash", "Move to another drive", "to " + dest, "askclean will check the drive and may pack it into one .tar archive", "Nothing was changed"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Type yes") {
		t.Error("dry run asked for confirmation")
	}
}

func TestPermanentRequiresTheWordPermanently(t *testing.T) {
	t.Run("yes is not enough", func(t *testing.T) {
		te := oneItem(t, "d\nyes\n")
		if err := te.review(Options{Permanent: true}); err != nil {
			t.Fatal(err)
		}
		if c := te.act.Calls(); len(c) != 0 {
			t.Fatalf("acted on yes with --permanent: %v", c)
		}
		if !strings.Contains(te.output(), "Type permanently to delete these for good") {
			t.Errorf("wrong confirmation prompt:\n%s", te.output())
		}
	})
	t.Run("permanently", func(t *testing.T) {
		te := oneItem(t, "d\npermanently\n")
		if err := te.review(Options{Permanent: true}); err != nil {
			t.Fatal(err)
		}
		if te.act.count("remove ") != 1 || te.act.count("trash ") != 0 {
			t.Fatalf("calls = %v, want one remove and no trash", te.act.Calls())
		}
		if !strings.Contains(te.output(), "Delete PERMANENTLY") {
			t.Errorf("summary does not say PERMANENTLY:\n%s", te.output())
		}
	})
}

func TestTrashFailureNeverFallsBackSilently(t *testing.T) {
	failing := func(te *tenv) {
		te.act.trashErr = func(string) error { return errors.New("the Trash is full") }
	}
	cases := []struct {
		name, in   string
		wantRemove int
		wantTrash  int
	}{
		{"skip", "d\nyes\ns\n", 0, 1},
		{"permanent but not confirmed", "d\nyes\np\nyes\n", 0, 1},
		{"permanent then EOF", "d\nyes\np\n", 0, 1},
		{"EOF at the question", "d\nyes\n", 0, 1},
		{"unknown answer then skip", "d\nyes\nx\ns\n", 0, 1},
		{"retry then skip", "d\nyes\nr\ns\n", 0, 2},
		{"permanent confirmed", "d\nyes\np\npermanently\n", 1, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			te := oneItem(t, c.in, failing)
			if err := te.review(Options{}); err != nil {
				t.Fatal(err)
			}
			if got := te.act.count("remove "); got != c.wantRemove {
				t.Errorf("remove calls = %d, want %d (%v)", got, c.wantRemove, te.act.Calls())
			}
			if got := te.act.count("trash "); got != c.wantTrash {
				t.Errorf("trash calls = %d, want %d (%v)", got, c.wantTrash, te.act.Calls())
			}
			if !strings.Contains(te.output(), "the Trash is full") {
				t.Errorf("error not shown:\n%s", te.output())
			}
		})
	}
	t.Run("refused paths are never offered for permanent deletion", func(t *testing.T) {
		te := oneItem(t, "d\nyes\np\npermanently\n", func(te *tenv) {
			te.act.trashErr = func(p string) error { return &trash.RefusedError{Path: p, Reason: "it is your home folder"} }
		})
		if err := te.review(Options{}); err != nil {
			t.Fatal(err)
		}
		if te.act.count("remove ") != 0 {
			t.Fatalf("refused path removed: %v", te.act.Calls())
		}
	})
}

func TestNestedMarkedItemsActOnce(t *testing.T) {
	te := newTenv(t, input("d\nd\nyes\n"), 100)
	big := te.dir("Projects/Old")
	inner := te.dir("Projects/Old/build-cache")
	te.unknown = []core.Item{item("large|old", "Projects/Old", 9e9, big)}
	te.known = []core.Item{item("cache", "Old build cache", 2e9, inner)}
	if err := te.review(Options{}); err != nil {
		t.Fatal(err)
	}
	calls := te.act.Calls()
	if len(calls) != 1 || calls[0] != "trash "+big {
		t.Fatalf("calls = %v, want only the outer folder", calls)
	}
	out := te.output()
	if !strings.Contains(out, "already included in #1") {
		t.Errorf("nested item not reported as included:\n%s", out)
	}
	if !strings.Contains(out, "Total: 2 items, about 11 GB will be freed") {
		t.Errorf("total should count both sizes once:\n%s", out)
	}
	if !strings.Contains(out, "Inside it:") {
		t.Errorf("the outer note does not mention the item inside it:\n%s", out)
	}
}

func TestUnmarkedItemInsideMarkedFolderIsShown(t *testing.T) {
	te := newTenv(t, input("d\ns\nyes\n"), 100)
	big := te.dir("Projects/Old")
	inner := te.dir("Projects/Old/build-cache")
	te.unknown = []core.Item{item("large|old", "Projects/Old", 9e9, big)}
	te.known = []core.Item{item("cache", "Old build cache", 2e9, inner)}
	if err := te.review(Options{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(te.output(), "Also deleted with it: #2 Old build cache") {
		t.Errorf("summary hides that the item inside goes too:\n%s", te.output())
	}
}

func TestSwappedForSymlinkIsSkipped(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need extra rights on Windows")
	}
	te := newTenv(t, nil, 100)
	p := te.dir("Library/Caches/Big")
	te.known = []core.Item{item("big", "Big cache", 5e9, p)}
	target := t.TempDir()
	te.env.In = NewInput(&scriptReader{
		lines: []string{"d", "yes"},
		hooks: map[int]func(){1: func() {
			// Between the review and acting, the folder becomes a link.
			if err := os.RemoveAll(p); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, p); err != nil {
				t.Fatal(err)
			}
		}},
	})
	if err := te.review(Options{}); err != nil {
		t.Fatal(err)
	}
	if c := te.act.Calls(); len(c) != 0 {
		t.Fatalf("acted on a swapped path: %v", c)
	}
	if !strings.Contains(te.output(), "it changed since you reviewed it (it was a folder, now it is a link)") {
		t.Errorf("no warning about the swap:\n%s", te.output())
	}
}

func TestGoneOrProtectedAtActTimeIsSkipped(t *testing.T) {
	te := newTenv(t, nil, 100)
	a := te.dir("Library/Caches/A")
	b := te.dir("Library/Caches/B")
	te.known = []core.Item{item("a", "A", 3e9, a), item("b", "B", 2e9, b)}
	te.env.In = NewInput(&scriptReader{
		lines: []string{"d", "d", "yes"},
		hooks: map[int]func(){2: func() {
			os.RemoveAll(a)
			te.prot.blocked[b] = "added to the list meanwhile"
		}},
	})
	if err := te.review(Options{}); err != nil {
		t.Fatal(err)
	}
	if c := te.act.Calls(); len(c) != 0 {
		t.Fatalf("acted: %v", c)
	}
	out := te.output()
	if !strings.Contains(out, "it is no longer there") || !strings.Contains(out, "it is protected (added to the list meanwhile)") {
		t.Errorf("missing skip reasons:\n%s", out)
	}
}

func moveTenv(t *testing.T, in string) (*tenv, string, string) {
	te := newTenv(t, input(in), 100)
	src := te.dir("Movies/Clips")
	dest := t.TempDir()
	it := item("large|clips", "Movies/Clips", 4e9, src)
	it.Category, it.Recommend, it.Risk = core.CatMedia, core.RecMove, core.RiskCareful
	te.unknown = []core.Item{it}
	return te, src, dest
}

func TestMoveUnverifiedNeverDeletesOriginal(t *testing.T) {
	te, src, dest := moveTenv(t, "")
	te.env.In = NewInput(input("m\n" + dest + "\nyes\ny\ny\nyes\n"))
	te.act.copyFn = func(ctx context.Context, s, d string, opt move.Options) (move.Result, error) {
		return move.Result{Source: s, Dest: filepath.Join(d, "Clips"), Files: 2, Bytes: 20, Verified: false,
			Mismatches: []string{"content differs: a.mov"}}, nil
	}
	if err := te.review(Options{}); err != nil {
		t.Fatal(err)
	}
	if te.act.count("copy ") != 1 {
		t.Fatalf("copy not called: %v", te.act.Calls())
	}
	if te.act.count("trash ") != 0 || te.act.count("remove ") != 0 {
		t.Fatalf("original deleted after an unverified copy: %v", te.act.Calls())
	}
	out := te.output()
	if !strings.Contains(out, "content differs: a.mov") || !strings.Contains(out, "Nothing was deleted") {
		t.Errorf("mismatches not shown:\n%s", out)
	}
	_ = src
}

func TestMoveVerifiedAsksBeforeDeletingOriginal(t *testing.T) {
	t.Run("yes", func(t *testing.T) {
		te, src, dest := moveTenv(t, "")
		te.env.In = NewInput(input("m\n" + dest + "\nyes\ny\n"))
		if err := te.review(Options{}); err != nil {
			t.Fatal(err)
		}
		want := []string{"needsarchive " + src, "copy " + src, "trash " + src}
		if got := te.act.Calls(); strings.Join(got, "|") != strings.Join(want, "|") {
			t.Fatalf("calls = %v, want %v", got, want)
		}
		if !strings.Contains(te.output(), "Copied and verified (3 files, 3.0 kB). Delete the original now? It goes to the Trash.") {
			t.Errorf("missing question:\n%s", te.output())
		}
	})
	t.Run("no keeps both", func(t *testing.T) {
		te, src, dest := moveTenv(t, "")
		te.env.In = NewInput(input("m\n" + dest + "\nyes\nn\n"))
		if err := te.review(Options{}); err != nil {
			t.Fatal(err)
		}
		if te.act.count("trash ") != 0 {
			t.Fatalf("original trashed after no: %v", te.act.Calls())
		}
		_ = src
	})
	t.Run("permanent needs the word", func(t *testing.T) {
		te, _, dest := moveTenv(t, "")
		te.env.In = NewInput(input("m\n" + dest + "\npermanently\ny\n"))
		if err := te.review(Options{Permanent: true}); err != nil {
			t.Fatal(err)
		}
		if te.act.count("remove ") != 0 || te.act.count("trash ") != 0 {
			t.Fatalf("original deleted on y with --permanent: %v", te.act.Calls())
		}
	})
	t.Run("archive declined skips", func(t *testing.T) {
		te, _, dest := moveTenv(t, "")
		te.act.archive, te.act.archWhy = true, "it is exFAT"
		te.env.In = NewInput(input("m\n" + dest + "\nyes\nn\n"))
		if err := te.review(Options{}); err != nil {
			t.Fatal(err)
		}
		if te.act.count("copy ") != 0 {
			t.Fatalf("copied although the archive was declined: %v", te.act.Calls())
		}
		if !strings.Contains(te.output(), "it is exFAT") {
			t.Errorf("reason not shown:\n%s", te.output())
		}
	})
}

func TestMoveToSameVolumeIsRefused(t *testing.T) {
	te, _, dest := moveTenv(t, "")
	te.same = func(a, b string) (bool, error) { return true, nil }
	te.env.In = NewInput(input("m\n" + dest + "\nq\nyes\n"))
	if err := te.review(Options{}); err != nil {
		t.Fatal(err)
	}
	if c := te.act.Calls(); len(c) != 0 {
		t.Fatalf("acted: %v", c)
	}
	if !strings.Contains(te.output(), "would free no space") || !strings.Contains(te.output(), "Nothing is marked") {
		t.Errorf("same drive not refused:\n%s", te.output())
	}
}

func TestMoveDestinationChecks(t *testing.T) {
	te, src, dest := moveTenv(t, "")
	file := filepath.Join(dest, "file.txt")
	os.WriteFile(file, []byte("x"), 0o644)
	te.env.In = NewInput(input("m\n" + filepath.Join(dest, "missing") + "\nm\n" + file + "\nm\n" + filepath.Join(src, "inner") + "\nm\n\nq\n"))
	os.MkdirAll(filepath.Join(src, "inner"), 0o755)
	if err := te.review(Options{}); err != nil {
		t.Fatal(err)
	}
	out := te.output()
	for _, want := range []string{"that folder does not exist", "that is not a folder", "overlap", "No folder given"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if c := te.act.Calls(); len(c) != 0 {
		t.Fatalf("acted: %v", c)
	}
}

func TestMoveRemembersLastDestination(t *testing.T) {
	te := newTenv(t, nil, 100)
	a := te.dir("Movies/A")
	b := te.dir("Movies/B")
	dest := t.TempDir()
	te.unknown = []core.Item{item("large|a", "Movies/A", 3e9, a), item("large|b", "Movies/B", 2e9, b)}
	te.env.In = NewInput(input("m\n" + dest + "\nm\n\nyes\nn\nn\n"))
	if err := te.review(Options{}); err != nil {
		t.Fatal(err)
	}
	if te.act.count("copy ") != 2 {
		t.Fatalf("calls = %v, want two copies", te.act.Calls())
	}
}

func TestMultiPathItemsCannotBeMovedAsOne(t *testing.T) {
	te := newTenv(t, input("m\nq\n"), 100)
	a := te.dir("code/a/node_modules")
	b := te.dir("code/b/node_modules")
	te.known = []core.Item{item("nm", "node_modules in 2 projects", 1e9, a, b)}
	if err := te.review(Options{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(te.output(), "made of 2 separate places") {
		t.Errorf("not refused:\n%s", te.output())
	}
}

func TestKeepPersistsAndMarksDoNot(t *testing.T) {
	te := newTenv(t, input("k\nd\nno\n"), 100)
	a := te.dir("Library/Caches/A")
	b := te.dir("Library/Caches/B")
	te.known = []core.Item{item("a", "A cache", 3e9, a), item("b", "B cache", 2e9, b)}
	if err := te.review(Options{}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(te.cfg, stateFile))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"a"`) || strings.Contains(string(data), `"b"`) {
		t.Fatalf("state.json = %s, want only the kept item", data)
	}

	// Second run: A starts as "keep (last time)" and is skipped; B is
	// undecided again (the delete mark was not remembered).
	te.out.Reset()
	te.env.In = NewInput(input("q\n"))
	if err := te.review(Options{}); err != nil {
		t.Fatal(err)
	}
	out := te.output()
	if !strings.Contains(out, "keep (last time)") {
		t.Errorf("keep not carried over:\n%s", out)
	}
	if !strings.Contains(out, "Your choice for #2") || strings.Contains(out, "Your choice for #1") {
		t.Errorf("review should start at #2:\n%s", out)
	}
	if !strings.Contains(out, "Nothing is marked") {
		t.Errorf("delete mark was carried over:\n%s", out)
	}

	// Third run: change A with j, it is no longer remembered.
	te.out.Reset()
	te.env.In = NewInput(input("j 1\nd\nq\nno\n"))
	if err := te.review(Options{}); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(filepath.Join(te.cfg, stateFile))
	if strings.Contains(string(data), `"a"`) {
		t.Errorf("A still remembered after it was changed: %s", data)
	}
}

func TestAllKeptStillAllowsJump(t *testing.T) {
	te := newTenv(t, input("k\nno\n"), 100)
	a := te.dir("Library/Caches/A")
	te.known = []core.Item{item("a", "A cache", 3e9, a)}
	if err := te.review(Options{}); err != nil {
		t.Fatal(err)
	}
	te.out.Reset()
	// After changing #1, askclean asks again which item to change; Enter
	// finishes and shows the summary.
	te.env.In = NewInput(input("j 1\nd\n\nyes\n"))
	if err := te.review(Options{}); err != nil {
		t.Fatal(err)
	}
	if te.act.count("trash ") != 1 {
		t.Fatalf("calls = %v", te.act.Calls())
	}
	if !strings.Contains(te.output(), "Every item was decided before") {
		t.Errorf("missing message:\n%s", te.output())
	}
}

func TestNavigationBackJumpTableHelpListOpen(t *testing.T) {
	te := newTenv(t, input("s\nb\nk\n?\nt\nl\no\nj 3\nd\nzz\n\nq\nno\n"), 100)
	a := te.dir("Library/Caches/A")
	b := te.dir("Library/Caches/B")
	c := te.dir("Library/Caches/C")
	te.known = []core.Item{item("a", "A cache", 3e9, a), item("b", "B cache", 2e9, b), item("c", "C cache", 1e9, c)}
	if err := te.review(Options{}); err != nil {
		t.Fatal(err)
	}
	out := te.output()
	for _, want := range []string{
		"Skipped #1", "Keeping #1", "jump to an item by its number", "The biggest things inside",
		"data.bin", "Shown in your file manager", "Marked #3 to be deleted", "Unknown choice", "Type a letter",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q", want)
		}
	}
	if len(te.opened) != 1 || te.opened[0] != b {
		t.Errorf("opened %v, want %s (the item shown after keeping #1)", te.opened, b)
	}
	if c := te.act.Calls(); len(c) != 0 {
		t.Fatalf("acted: %v", c)
	}
}

func TestCtrlCDuringScanChangesNothing(t *testing.T) {
	te := oneItem(t, "d\nyes\n")
	ctx, cancel := context.WithCancel(context.Background())
	te.env.Scan.Detect = func(ctx context.Context, opt rules.Options) ([]core.Item, error) {
		cancel()
		return nil, ctx.Err()
	}
	err := Review(ctx, te.env, Options{})
	if !errors.Is(err, ErrInterrupted) {
		t.Fatalf("err = %v, want ErrInterrupted", err)
	}
	if c := te.act.Calls(); len(c) != 0 {
		t.Fatalf("acted: %v", c)
	}
	if !strings.Contains(te.output(), "Interrupted. Nothing was changed.") {
		t.Errorf("output:\n%s", te.output())
	}
}

func TestCtrlCDuringReviewChangesNothing(t *testing.T) {
	te := oneItem(t, "")
	ctx, cancel := context.WithCancel(context.Background())
	pr, pw := io.Pipe()
	defer pw.Close()
	te.env.In = NewInput(pr)
	done := make(chan error, 1)
	go func() { done <- Review(ctx, te.env, Options{}) }()
	pw.Write([]byte("d\n"))
	cancel() // Ctrl+C while waiting at the confirmation
	if err := <-done; !errors.Is(err, ErrInterrupted) {
		t.Fatalf("err = %v, want ErrInterrupted", err)
	}
	if c := te.act.Calls(); len(c) != 0 {
		t.Fatalf("acted: %v", c)
	}
}

func TestCtrlCMidActStopsFurtherActions(t *testing.T) {
	te := newTenv(t, input("d\nd\nd\nyes\n"), 100)
	var ps []string
	for _, n := range []string{"A", "B", "C"} {
		ps = append(ps, te.dir("Library/Caches/"+n))
	}
	te.known = []core.Item{item("a", "A", 3e9, ps[0]), item("b", "B", 2e9, ps[1]), item("c", "C", 1e9, ps[2])}
	ctx, cancel := context.WithCancel(context.Background())
	te.act.onTrash = func(string) { cancel() } // Ctrl+C during the first action
	err := Review(ctx, te.env, Options{})
	if !errors.Is(err, ErrInterrupted) {
		t.Fatalf("err = %v, want ErrInterrupted", err)
	}
	if got := te.act.Calls(); len(got) != 1 || got[0] != "trash "+ps[0] {
		t.Fatalf("calls = %v, want only the first item", got)
	}
	out := te.output()
	if !strings.Contains(out, "Stopped with Ctrl+C") || !strings.Contains(out, "#2 B: not done (stopped)") {
		t.Errorf("stop not reported:\n%s", out)
	}
	hist, err := os.ReadFile(filepath.Join(te.cfg, historyFile))
	if err != nil || !strings.Contains(string(hist), "\ttrash\t"+ps[0]) {
		t.Errorf("history = %q, %v", hist, err)
	}
}

func TestHistoryAndChecklistFiles(t *testing.T) {
	te := oneItem(t, "d\nyes\n")
	if err := te.review(Options{}); err != nil {
		t.Fatal(err)
	}
	hp := filepath.Join(te.cfg, historyFile)
	data, err := os.ReadFile(hp)
	if err != nil {
		t.Fatal(err)
	}
	fields := strings.Split(strings.TrimSpace(string(data)), "\t")
	if len(fields) != 5 || fields[0] != "2026-11-26T12:00:00Z" || fields[1] != "trash" || fields[2] != te.known[0].Paths[0] || fields[3] != "5000000000" || !strings.HasPrefix(fields[4], "/fake/Trash/") {
		t.Fatalf("history line = %q", data)
	}
	if runtime.GOOS != "windows" {
		if fi, _ := os.Stat(hp); fi.Mode().Perm() != 0o600 {
			t.Errorf("history.log mode = %v, want 0600", fi.Mode().Perm())
		}
		if fi, _ := os.Stat(te.cfg); fi.Mode().Perm() != 0o700 {
			t.Errorf("settings folder mode = %v, want 0700", fi.Mode().Perm())
		}
	}
	md, err := os.ReadFile(filepath.Join(te.cfg, checklistFile))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"| 1 | Big cache | 5.0 GB |", "delete (to the Trash)", "moved to the Trash", "### #1 Big cache", "- What it is: A cache."} {
		if !strings.Contains(string(md), want) {
			t.Errorf("checklist lacks %q:\n%s", want, md)
		}
	}
	out := te.output()
	for _, want := range []string{"Free space:", "The space is freed when you empty the Trash: empty it in the test", "Checklist saved to"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestReviewOutputFitsNarrowTerminals(t *testing.T) {
	for _, w := range []int{30, 40, 60, 80} {
		te := newTenv(t, input("?\nl\nt\nd\nd\nm\n/nonexistent/dest\nk\nyes\n"), w)
		a := te.dir("Library/Caches/" + strings.Repeat("VeryLongFolderName", 4))
		b := te.dir("code/project-with-a-really-long-name/node_modules")
		c := te.dir("Movies/Holiday 2024 – 日本語のフォルダ名")
		te.known = []core.Item{
			item("a", "A cache with a very long title that will not fit anywhere at all", 3e9, a),
			item("b", "node_modules in 1 project under ~/code/project-with-a-really-long-name", 2e9, b),
		}
		te.unknown = []core.Item{item("large|c", "Movies/Holiday 2024 – 日本語のフォルダ名", 1e9, c)}
		te.known[0].Advice = strings.Repeat("Quit the app first, then come back. ", 5)
		if err := te.review(Options{}); err != nil {
			t.Fatal(err)
		}
		checkWidth(t, te.output(), w)
	}
}

func TestReviewWithNothingFound(t *testing.T) {
	te := newTenv(t, input(""), 100)
	if err := te.review(Options{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(te.output(), "found nothing big enough") {
		t.Errorf("output:\n%s", te.output())
	}
}

func TestUnknownSizeItems(t *testing.T) {
	te := newTenv(t, input("q\n"), 100)
	a := te.dir("Library/Messages")
	b := te.dir("Library/Caches/B")
	adv := item("msg", "Messages attachments", -1, a)
	adv.AdviceOnly, adv.Recommend = true, core.RecAdvice
	te.known = []core.Item{adv, item("b", "B cache", 2e9, b)}
	if err := te.review(Options{}); err != nil {
		t.Fatal(err)
	}
	out := te.output()
	if strings.Contains(out, "-1 B") {
		t.Errorf("printed -1 B:\n%s", out)
	}
	if !strings.Contains(out, "unknown") {
		t.Errorf("unknown size not shown:\n%s", out)
	}
}

func TestMoveDestinationInsideAnotherItemIsRefused(t *testing.T) {
	te := newTenv(t, nil, 100)
	src := te.dir("Movies/Clips")
	ext := t.TempDir() // another drive, scanned with --path
	destParent := filepath.Join(ext, "OldBackups")
	dest := filepath.Join(destParent, "inbox")
	os.MkdirAll(dest, 0o755)
	te.unknown = []core.Item{item("large|clips", "Movies/Clips", 4e9, src), item("large|old", "OldBackups", 3e9, destParent)}
	te.env.In = NewInput(input("m\n" + dest + "\nq\nyes\n"))
	if err := te.review(Options{Paths: []string{ext}}); err != nil {
		t.Fatal(err)
	}
	if c := te.act.Calls(); len(c) != 0 {
		t.Fatalf("acted: %v", c)
	}
	if !strings.Contains(flat(te.output()), "is inside #2 OldBackups in this checklist") {
		t.Errorf("not refused:\n%s", te.output())
	}
}

func TestExtraPathsAreCheckedFirst(t *testing.T) {
	te := oneItem(t, "d\nyes\n")
	var ue *UsageError
	err := te.review(Options{Paths: []string{filepath.Join(te.home, "missing")}})
	if !asUsage(err, &ue) || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("err = %v, want a usage error", err)
	}
	if te.output() != "" || len(te.act.Calls()) != 0 {
		t.Errorf("printed or acted before checking --path: %q %v", te.output(), te.act.Calls())
	}
	ext := t.TempDir()
	var got []string
	te.env.Scan.Detect = func(ctx context.Context, opt rules.Options) ([]core.Item, error) {
		got = opt.ProjectRoots
		return nil, nil
	}
	te.env.In = NewInput(input(""))
	if err := te.review(Options{Paths: []string{ext, "~/sub"}}); err == nil {
		t.Fatal("~/sub does not exist but was accepted")
	}
	os.MkdirAll(filepath.Join(te.home, "sub"), 0o755)
	if err := te.review(Options{Paths: []string{ext, "~/sub"}}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != te.home+","+ext {
		t.Errorf("project roots = %v (the home folder, then --path; ~/sub is inside home)", got)
	}
}

func TestReviewShowsWhereTheSpaceGoes(t *testing.T) {
	te := newTenv(t, nil, 100)
	te.env.In = NewInput(strings.NewReader("q\n"))
	te.dir("Documents/Work")
	if err := te.review(Options{}); err != nil {
		t.Fatal(err)
	}
	out := flat(te.output())
	for _, want := range []string{"Where the 470 GB used on this disk goes:", "Your home folder (~)", "macOS itself and system data"} {
		if !strings.Contains(out, want) {
			t.Errorf("review output lacks %q:\n%s", want, out)
		}
	}
	checkWidth(t, te.output(), 100)
}

func TestReviewShowsWhatGrew(t *testing.T) {
	te := newTenv(t, nil, 100)
	cache := te.dir("Library/Caches/Big")
	small := te.dir("Library/Caches/Small")
	run := func(bigSize, smallSize int64) string {
		te.known = []core.Item{item("big", "Big cache", bigSize, cache), item("small", "Small cache", smallSize, small)}
		te.out.Reset()
		te.env.In = NewInput(strings.NewReader("q\n"))
		if err := te.review(Options{}); err != nil {
			t.Fatal(err)
		}
		return flat(te.output())
	}
	if out := run(1e9, 200e6); strings.Contains(out, "Grew the most") {
		t.Errorf("first review has nothing to compare with:\n%s", out)
	}
	now := te.env.Now()
	te.env.Now = func() time.Time { return now.Add(72 * time.Hour) }
	out := run(4e9, 250e6) // +3 GB, and +50 MB, which is too little to show
	if !strings.Contains(out, "Grew the most since your last review (3 days ago):") || !strings.Contains(out, "+3.0 GB Big cache (1.0 GB → 4.0 GB)") {
		t.Errorf("growth not shown:\n%s", out)
	}
	if strings.Contains(out, "Small cache (") {
		t.Errorf("growth under 100 MB is shown:\n%s", out)
	}
	checkWidth(t, te.output(), 100)

	// askclean scan shows it too, but never writes.
	te.known = []core.Item{item("big", "Big cache", 9e9, cache)}
	te.out.Reset()
	te.env.In = NewInput(noInput{t})
	before, _ := os.ReadFile(filepath.Join(te.cfg, sizesFile))
	if err := ScanReport(context.Background(), te.env, Options{}, ""); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(flat(te.output()), "+5.0 GB Big cache") {
		t.Errorf("scan does not show growth:\n%s", te.output())
	}
	if after, _ := os.ReadFile(filepath.Join(te.cfg, sizesFile)); string(after) != string(before) {
		t.Error("askclean scan changed sizes.json")
	}
}
