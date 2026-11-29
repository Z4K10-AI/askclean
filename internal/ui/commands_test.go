package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Z4K10-AI/askclean/internal/core"
	"github.com/Z4K10-AI/askclean/internal/fsutil"
	"github.com/Z4K10-AI/askclean/internal/move"
	"github.com/Z4K10-AI/askclean/internal/rules"
	"github.com/Z4K10-AI/askclean/internal/scan"
)

// noInput fails the test if anything tries to read an answer.
type noInput struct{ t *testing.T }

func (n noInput) Read([]byte) (int, error) {
	n.t.Error("the command asked a question; it must never prompt")
	return 0, errors.New("no input")
}

func TestScanReportIsReadOnlyAndNeverPrompts(t *testing.T) {
	for _, w := range []int{40, 100} {
		te := newTenv(t, nil, w)
		te.env.In = NewInput(noInput{t})
		a := te.dir("Library/Caches/A")
		te.dir("Movies/Big")
		te.known = []core.Item{item("a", "A cache", 3e9, a)}
		adv := item("msg", "Messages attachments", -1, te.dir("Library/Messages"))
		adv.AdviceOnly, adv.Recommend = true, core.RecAdvice
		te.known = append(te.known, adv)
		te.unknown = []core.Item{item("large|m", "Movies/Big", 2e9, filepath.Join(te.home, "Movies", "Big"))}
		if err := ScanReport(context.Background(), te.env, Options{}, ""); err != nil {
			t.Fatal(err)
		}
		if c := te.act.Calls(); len(c) != 0 {
			t.Fatalf("scan acted: %v", c)
		}
		out := flat(te.output())
		for _, want := range []string{"This report only reads", "500 GB total", "A cache", "Movies/Big", "unknown", "Biggest folders in ~", "Library", "Movies"} {
			if !strings.Contains(out, want) {
				t.Errorf("width %d: output lacks %q:\n%s", w, want, out)
			}
		}
		if strings.Contains(out, "Status") {
			t.Errorf("scan shows a Status column:\n%s", out)
		}
		checkWidth(t, te.output(), w)
		if _, err := os.Stat(te.cfg); err == nil {
			t.Error("scan wrote to the settings folder")
		}
	}
}

func TestScanReportUnreadableHint(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs unix permissions and a non-root user")
	}
	te := newTenv(t, nil, 100)
	te.env.In = NewInput(noInput{t})
	locked := te.dir("Private/inner")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(locked, 0o755) })
	if err := ScanReport(context.Background(), te.env, Options{}, ""); err != nil {
		t.Fatal(err)
	}
	out := flat(te.output())
	if !strings.Contains(out, "could not be read") || (runtime.GOOS == "darwin" && !strings.Contains(out, "Full Disk Access")) {
		t.Errorf("no unreadable note / Full Disk Access hint:\n%s", out)
	}
}

func TestScanReportWithPath(t *testing.T) {
	te := newTenv(t, nil, 100)
	te.env.In = NewInput(noInput{t})
	code := te.dir("code")
	nm := te.dir("code/app/node_modules")
	cache := te.dir("Library/Caches/A")
	var gotRoots []string
	te.env.Scan.Detect = func(ctx context.Context, opt rules.Options) ([]core.Item, error) {
		gotRoots = opt.ProjectRoots
		if opt.Home != te.home {
			t.Errorf("rules Home = %q, want the home folder", opt.Home)
		}
		return []core.Item{item("nm", "node_modules in 1 project", 1e9, nm), item("c", "A cache", 2e9, cache)}, nil
	}
	if err := ScanReport(context.Background(), te.env, Options{}, code); err != nil {
		t.Fatal(err)
	}
	if len(gotRoots) != 1 || gotRoots[0] != code {
		t.Errorf("project roots = %v, want [%s]", gotRoots, code)
	}
	out := te.output()
	if !strings.Contains(out, "node_modules in 1 project") || strings.Contains(out, "A cache") {
		t.Errorf("scan of a folder should list only what is inside it:\n%s", out)
	}
	if !strings.Contains(out, "Biggest folders in "+filepath.FromSlash("~/code")) {
		t.Errorf("largest not on the given path:\n%s", out)
	}
	if err := ScanReport(context.Background(), te.env, Options{}, filepath.Join(code, "missing")); err == nil {
		t.Error("a missing folder is not an error")
	}
}

func moveCmdTenv(t *testing.T, answers string) (*tenv, string, string) {
	te := newTenv(t, input(answers), 100)
	src := te.dir("Movies/Clips")
	return te, src, t.TempDir()
}

func TestMoveCommand(t *testing.T) {
	ctx := context.Background()
	t.Run("dry run changes nothing", func(t *testing.T) {
		te, src, dest := moveCmdTenv(t, "yes\ny\n")
		if err := Move(ctx, te.env, Options{DryRun: true}, src, dest); err != nil {
			t.Fatal(err)
		}
		if c := te.act.Calls(); len(c) != 0 {
			t.Fatalf("dry run acted: %v", c)
		}
		if !strings.Contains(te.output(), "DRY RUN") || strings.Contains(te.output(), "Type yes") {
			t.Errorf("output:\n%s", te.output())
		}
	})
	t.Run("only yes goes ahead", func(t *testing.T) {
		for _, ans := range []string{"y\n", "", "YES please\n"} {
			te, src, dest := moveCmdTenv(t, ans)
			if err := Move(ctx, te.env, Options{}, src, dest); err != nil {
				t.Fatal(err)
			}
			if c := te.act.Calls(); len(c) != 0 {
				t.Fatalf("answer %q acted: %v", ans, c)
			}
		}
	})
	t.Run("copy verify then ask", func(t *testing.T) {
		te, src, dest := moveCmdTenv(t, "yes\ny\n")
		if err := Move(ctx, te.env, Options{}, src, dest); err != nil {
			t.Fatal(err)
		}
		want := "needsarchive " + src + "|copy " + src + "|trash " + src
		if got := strings.Join(te.act.Calls(), "|"); got != want {
			t.Fatalf("calls = %s, want %s", got, want)
		}
		if !strings.Contains(te.output(), "Copied and verified (3 files, 3.0 kB). Delete the original now? It goes to the Trash.") {
			t.Errorf("output:\n%s", te.output())
		}
	})
	t.Run("unverified keeps the original", func(t *testing.T) {
		te, src, dest := moveCmdTenv(t, "yes\ny\ny\n")
		te.act.copyFn = func(ctx context.Context, s, d string, opt move.Options) (move.Result, error) {
			return move.Result{Source: s, Dest: filepath.Join(d, "Clips"), Verified: false, Mismatches: []string{"size differs: x"}}, nil
		}
		err := Move(ctx, te.env, Options{}, src, dest)
		if err == nil {
			t.Fatal("an unverified move reported success")
		}
		if te.act.count("trash ") != 0 || te.act.count("remove ") != 0 {
			t.Fatalf("original deleted: %v", te.act.Calls())
		}
		if !strings.Contains(te.output(), "size differs: x") {
			t.Errorf("mismatch not shown:\n%s", te.output())
		}
	})
	t.Run("permanent needs the word for the original", func(t *testing.T) {
		te, src, dest := moveCmdTenv(t, "yes\ny\n")
		if err := Move(ctx, te.env, Options{Permanent: true}, src, dest); err != nil {
			t.Fatal(err)
		}
		if te.act.count("remove ") != 0 || te.act.count("trash ") != 0 {
			t.Fatalf("original deleted on y: %v", te.act.Calls())
		}
		te, src, dest = moveCmdTenv(t, "yes\npermanently\n")
		if err := Move(ctx, te.env, Options{Permanent: true}, src, dest); err != nil {
			t.Fatal(err)
		}
		if te.act.count("remove ") != 1 {
			t.Fatalf("calls = %v", te.act.Calls())
		}
	})
	t.Run("archive question", func(t *testing.T) {
		te, src, dest := moveCmdTenv(t, "yes\ny\nn\n")
		te.act.archive, te.act.archWhy = true, "the drive is exFAT"
		var gotArchive bool
		te.act.copyFn = func(ctx context.Context, s, d string, opt move.Options) (move.Result, error) {
			gotArchive = opt.Archive
			return move.Result{Source: s, Dest: filepath.Join(d, "Clips.tar"), Archive: true, Files: 1, Bytes: 10, Verified: true}, nil
		}
		if err := Move(ctx, te.env, Options{}, src, dest); err != nil {
			t.Fatal(err)
		}
		if !gotArchive || te.act.count("trash ") != 0 {
			t.Fatalf("archive %v, calls %v", gotArchive, te.act.Calls())
		}
	})
	t.Run("refusals", func(t *testing.T) {
		te, src, dest := moveCmdTenv(t, "yes\ny\n")
		te.prot.blocked[src] = "on your protected list (test)"
		if err := Move(ctx, te.env, Options{}, src, dest); err == nil || !strings.Contains(err.Error(), "protected") {
			t.Errorf("protected: err = %v", err)
		}
		te, src, dest = moveCmdTenv(t, "yes\ny\n")
		te.same = func(a, b string) (bool, error) { return true, nil }
		if err := Move(ctx, te.env, Options{}, src, dest); err == nil || !strings.Contains(err.Error(), "free no space") {
			t.Errorf("same drive: err = %v", err)
		}
		if err := Move(ctx, te.env, Options{}, filepath.Join(src, "missing"), dest); err == nil {
			t.Error("missing source accepted")
		}
		if runtime.GOOS != "windows" {
			link := filepath.Join(te.home, "link")
			os.Symlink(src, link)
			if err := Move(ctx, te.env, Options{}, link, dest); err == nil || !strings.Contains(err.Error(), "symbolic link") {
				t.Errorf("symlink: err = %v", err)
			}
		}
		if c := te.act.Calls(); len(c) != 0 {
			t.Fatalf("acted: %v", c)
		}
	})
}

func TestProtectCommands(t *testing.T) {
	te := newTenv(t, nil, 300)
	keep := te.dir("Projects/keep-me")
	if err := ProtectList(te.env); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(te.output(), "Your own protected list is empty") || !strings.Contains(te.output(), te.env.ProtectFile) {
		t.Errorf("list:\n%s", te.output())
	}
	if err := ProtectAdd(te.env, keep); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(te.env.ProtectFile)
	if err != nil || !strings.Contains(string(data), "keep-me") {
		t.Fatalf("protected.txt = %q, %v", data, err)
	}
	te.out.Reset()
	if err := ProtectList(te.env); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(te.output(), "Your own protected list (1)") || !strings.Contains(te.output(), "keep-me") {
		t.Errorf("list after add:\n%s", te.output())
	}
	if err := ProtectRemove(te.env, keep); err != nil {
		t.Fatal(err)
	}
	if err := ProtectRemove(te.env, keep); err == nil {
		t.Error("removing an unlisted path is not an error")
	}
	checkWidth(t, te.output(), 300)
}

func TestProtectAddWarnsWhenNothingIsThere(t *testing.T) {
	te := newTenv(t, nil, 300)
	const note = "Note: nothing is at"
	for _, tc := range []struct {
		arg  string
		warn bool
	}{
		{te.dir("Projects/real"), false},
		{filepath.Join(te.home, "Projcts", "typo"), true},
		{"*.psd", false}, // a name pattern, not a path
	} {
		te.out.Reset()
		if err := ProtectAdd(te.env, tc.arg); err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(te.output(), note); got != tc.warn {
			t.Errorf("ProtectAdd(%q): warned = %v, want %v:\n%s", tc.arg, got, tc.warn, te.output())
		}
	}
}

func TestRulesCatalogFitsAndGroups(t *testing.T) {
	for _, goos := range []string{"darwin", "linux", "windows", "freebsd"} {
		for _, w := range []int{50, 100} {
			te := newTenv(t, nil, w)
			te.env.GOOS = goos
			if err := Rules(te.env); err != nil {
				t.Fatal(err)
			}
			out := te.output()
			checkWidth(t, out, w)
			if !strings.Contains(out, "Caches") || !strings.Contains(out, "Project build folders") {
				t.Errorf("%s: missing sections:\n%s", goos, out)
			}
			for _, r := range rules.CatalogFor(goos) {
				if !strings.Contains(out, truncEnd(r.Title, w-2)) {
					t.Errorf("%s: rule %q not listed", goos, r.Title)
				}
			}
		}
	}
}

func TestOtherCommandsFitNarrowTerminals(t *testing.T) {
	for _, w := range []int{30, 45, 70} {
		te, root, _ := dupesTenv(t)
		te.env.Term = NewPlainTerm(te.out, w)
		te.act.trashErr = func(string) error { return errors.New("the Trash failed for a very long and detailed reason") }
		if err := te.dupes(Options{}, root, []string{"?", "1", "yes", "x", "p", "permanently", "s"}, nil); err != nil {
			t.Fatal(err)
		}
		checkWidth(t, te.output(), w)

		te, src, dest := moveCmdTenv(t, "yes\ny\n")
		te.env.Term = NewPlainTerm(te.out, w)
		te.act.copyFn = func(ctx context.Context, s, d string, opt move.Options) (move.Result, error) {
			return move.Result{Source: s, Dest: filepath.Join(d, "Clips"), Files: 2, Bytes: 9, Verified: true,
				Skipped: []string{"run/some-long-socket-name.sock (socket)"}, Notes: []string{"the drive did not keep modification times of 2 folders"}}, nil
		}
		if err := Move(context.Background(), te.env, Options{}, src, dest); err != nil {
			t.Fatal(err)
		}
		checkWidth(t, te.output(), w)
		if !strings.Contains(flat(te.output()), "socket") || !strings.Contains(flat(te.output()), "modification times") {
			t.Errorf("skipped entries and notes not shown:\n%s", te.output())
		}
	}
}

func TestScanReportShowsWhereTheSpaceGoes(t *testing.T) {
	te := newTenv(t, nil, 100)
	te.env.In = NewInput(noInput{t})
	apps, usb := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(apps, "big.bin"), make([]byte, 2<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	te.env.SpaceAreas = func() []SpaceArea {
		return []SpaceArea{{"Apps", apps}, {"On a USB disk", usb}, {"Missing", filepath.Join(apps, "nope")}}
	}
	te.same = func(a, b string) (bool, error) { return b != usb, nil }
	if err := ScanReport(context.Background(), te.env, Options{}, ""); err != nil {
		t.Fatal(err)
	}
	out := flat(te.output())
	for _, want := range []string{"Where the 470 GB used on this disk goes:", "Your home folder (~)", "Apps (", filepath.Base(apps) + ")", "macOS itself and system data", "(virtual memory, Time Machine snapshots"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	for _, not := range []string{"On a USB disk", "Missing ("} {
		if strings.Contains(out, not) {
			t.Errorf("output shows %q:\n%s", not, out)
		}
	}
	checkWidth(t, te.output(), 100)

	// On macOS the other volumes sharing the disk get rows of their own.
	te.out.Reset()
	te.env.VolumeParts = func(context.Context, string) ([]fsutil.VolumePart, error) {
		return []fsutil.VolumePart{
			{Name: "Macintosh HD", Role: "System", Used: 13e9},
			{Name: "Macintosh HD - Data", Role: "Data", Used: 400e9, Holds: true},
			{Name: "VM", Role: "VM", Used: 2e9},
			{Name: "xART", Role: "xART", Used: 6e6},
		}, nil
	}
	if err := ScanReport(context.Background(), te.env, Options{}, ""); err != nil {
		t.Fatal(err)
	}
	out = flat(te.output())
	for _, want := range []string{"13 GB macOS itself (its sealed system volume)", "2.0 GB Virtual memory and the sleep image (VM)", "Other data that askclean could not read", "system files only an administrator can read"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "xART") || strings.Contains(out, "Macintosh HD - Data") {
		t.Errorf("small volumes and the home folder's own volume get no row:\n%s", out)
	}
	checkWidth(t, te.output(), 100)

	te.out.Reset()
	if err := ScanReport(context.Background(), te.env, Options{}, te.dir("Movies")); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(te.output(), "Where the") {
		t.Errorf("a report on one folder shows the whole disk:\n%s", te.output())
	}
}

func TestScanReportListsUnusedApps(t *testing.T) {
	te := newTenv(t, nil, 100)
	te.env.In = NewInput(noInput{t})
	var gotMin int64 = -1
	te.env.Scan.Apps = func(_ context.Context, minSize int64) ([]core.Item, error) {
		gotMin = minSize
		app := item("app|/Applications/Old.app", "Old (app)", 2e9, "/Applications/Old.app")
		app.Category, app.Recommend = core.CatApp, core.RecReview
		return []core.Item{app}, nil
	}
	if err := ScanReport(context.Background(), te.env, Options{MinSize: 300e6}, ""); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(te.output(), "Old (app)") {
		t.Errorf("the unused app is not listed:\n%s", te.output())
	}
	if gotMin != 300e6 {
		t.Errorf("Apps got minSize %d, want the --min-size value", gotMin)
	}
}

func TestStatus(t *testing.T) {
	for _, tc := range []struct {
		free int64
		want string
	}{
		{300e9, "askclean: your disk is 40% full, 300 GB free."},
		{30e9, "askclean: your disk is 94% full, only 30 GB free. Run askclean to see what you can clean up."},
	} {
		te := newTenv(t, nil, 100)
		te.free = tc.free
		te.env.In = NewInput(noInput{t})
		if err := Status(te.env); err != nil {
			t.Fatal(err)
		}
		if got := strings.TrimSpace(te.output()); got != tc.want {
			t.Errorf("free %d: got %q, want %q", tc.free, got, tc.want)
		}
		if _, err := os.Stat(te.cfg); err == nil {
			t.Error("status wrote to the settings folder")
		}
	}
}

func TestScanReportShowsFileTypes(t *testing.T) {
	te := newTenv(t, nil, 100)
	te.env.In = NewInput(noInput{t})
	te.env.Scan.Types = scan.FileTypes
	if err := os.WriteFile(filepath.Join(te.dir("Movies"), "trip.mp4"), make([]byte, 1<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ScanReport(context.Background(), te.env, Options{}, ""); err != nil {
		t.Fatal(err)
	}
	out := flat(te.output())
	if !strings.Contains(out, "What kind of files fill ~:") || !strings.Contains(out, "Videos (1 file)") {
		t.Errorf("file types not shown:\n%s", out)
	}
	checkWidth(t, te.output(), 100)
}
