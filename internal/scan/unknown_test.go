package scan

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Z4K10-AI/askclean/internal/core"
)

// paths returns the first path of each item, relative to root, with "/".
func relPaths(t *testing.T, root string, items []core.Item) []string {
	t.Helper()
	var out []string
	for _, it := range items {
		if len(it.Paths) != 1 {
			t.Fatalf("item %q has %d paths, want 1", it.Key, len(it.Paths))
		}
		rel, err := filepath.Rel(root, it.Paths[0])
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, filepath.ToSlash(rel))
	}
	return out
}

func knownAt(paths ...string) core.Item {
	return core.Item{Key: "rule|" + paths[0], RuleID: "rule", Paths: paths}
}

func unknown(t *testing.T, roots []string, known []core.Item, minSize int64) []core.Item {
	t.Helper()
	items, err := Unknown(context.Background(), roots, known, minSize, nil)
	if err != nil {
		t.Fatal(err)
	}
	return items
}

func TestUnknownDrillDown(t *testing.T) {
	tests := []struct {
		name    string
		files   map[string]int
		minSize int64
		want    []string
	}{
		{
			name: "descends through dominant folders",
			files: map[string]int{
				"A/small.bin":       100 * kib,
				"A/B/b.bin":         200 * kib,
				"A/B/C/big1.bin":    3 * mib,
				"A/B/C/big2.bin":    3 * mib,
				"A/B/C/notes.txt":   10 * kib,
				"A/B/C/sub/x.bin":   300 * kib,
				"A/B/C/sub/y/z.bin": 10 * kib,
			},
			minSize: 2 * mib,
			want:    []string{"A/B/C"},
		},
		{
			name: "no dominant child: the folder itself",
			files: map[string]int{
				"P/x/a.bin": 3 * mib,
				"P/y/b.bin": 3 * mib,
			},
			minSize: 2 * mib,
			want:    []string{"P"},
		},
		{
			name: "dominant file: the folder, not the file",
			files: map[string]int{
				"P/big.bin":   3 * mib,
				"P/small.bin": 200 * kib,
			},
			minSize: 2 * mib,
			want:    []string{"P"},
		},
		{
			name: "big sibling of the dominant folder is kept",
			files: map[string]int{
				"P/D/a.bin": 4 * mib,
				"P/D/b.bin": 4 * mib,
				"P/S/c.bin": 2*mib + 512*kib,
				"P/t.bin":   100 * kib,
			},
			minSize: 2 * mib,
			want:    []string{"P/D", "P/S"},
		},
		{
			name: "dominant folder below minSize: the parent",
			files: map[string]int{
				"P/D/a.bin": 1800 * kib,
				"P/e.bin":   500 * kib,
			},
			minSize: 2 * mib,
			want:    []string{"P"},
		},
		{
			name: "small folders are ignored",
			files: map[string]int{
				"P/a.bin": 1 * mib,
				"Q/b.bin": 1 * mib,
			},
			minSize: 2 * mib,
			want:    nil,
		},
		{
			name: "big single files at the top",
			files: map[string]int{
				"big.bin":   3 * mib,
				"small.bin": 1 * mib,
			},
			minSize: 2 * mib,
			want:    []string{"big.bin"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			tree(t, root, tc.files)
			got := relPaths(t, root, unknown(t, []string{root}, nil, tc.minSize))
			if !slices.Equal(got, tc.want) {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestUnknownMaxDepth(t *testing.T) {
	root := t.TempDir()
	deep := "d1/d2/d3/d4/d5/d6/d7/d8/d9/big.bin"
	tree(t, root, map[string]int{deep: 3 * mib})
	got := relPaths(t, root, unknown(t, []string{root}, nil, 2*mib))
	want := []string{"d1/d2/d3/d4/d5/d6"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestUnknownSubtractsKnownItems(t *testing.T) {
	root := t.TempDir()
	tree(t, root, map[string]int{
		"P/cache/c1.bin": 3 * mib,
		"P/cache/c2.bin": 2 * mib,
		"P/other.bin":    1500 * kib,
		"Q/only/q.bin":   4 * mib, // Q holds nothing but a known item
		"R/r.bin":        4 * mib, // R itself is known
		"S/a/x.bin":      3 * mib, // one known item with two paths
		"S/b/y.bin":      3 * mib,
		"S/c.bin":        500 * kib,
	})
	j := func(p string) string { return filepath.Join(root, filepath.FromSlash(p)) }
	known := []core.Item{
		knownAt(j("P/cache")),
		knownAt(j("Q/only")),
		knownAt(j("R")),
		knownAt(j("S/a"), j("S/b")),
		knownAt(""), // ignored
		{Key: "relative", Paths: []string{"relative/path"}}, // ignored
	}

	t.Run("without known items everything shows", func(t *testing.T) {
		// P/cache is 77% of P, so Unknown looks inside P and reports the
		// cache folder and the big file next to it separately.
		got := relPaths(t, root, unknown(t, []string{root}, nil, 1*mib))
		want := []string{"S", "P/cache", "Q/only", "R", "P/other.bin"}
		if !slices.Equal(got, want) {
			t.Errorf("got %q, want %q", got, want)
		}
	})

	t.Run("remaining size below minSize", func(t *testing.T) {
		got := unknown(t, []string{root}, known, 2*mib)
		if len(got) != 0 {
			t.Errorf("want nothing, got %q", relPaths(t, root, got))
		}
	})

	t.Run("remaining size reported", func(t *testing.T) {
		got := unknown(t, []string{root}, known, 1*mib)
		if p := relPaths(t, root, got); !slices.Equal(p, []string{"P"}) {
			t.Fatalf("got %q, want [P]", p)
		}
		it := got[0]
		if !near(it.Size, 1500*kib) {
			t.Errorf("Size = %d, want about %d (known cache subtracted)", it.Size, 1500*kib)
		}
		if it.Files != 1 {
			t.Errorf("Files = %d, want 1", it.Files)
		}
		if !strings.Contains(it.What, "listed separately") {
			t.Errorf("What should mention known items inside: %q", it.What)
		}
	})

	t.Run("known paths compare like the OS does", func(t *testing.T) {
		if runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
			t.Skip("paths are case-sensitive here")
		}
		k := []core.Item{knownAt(j("p/CACHE")), knownAt(j("q/only")), knownAt(j("r")), knownAt(j("s/A"), j("s/B"))}
		if got := unknown(t, []string{root}, k, 2*mib); len(got) != 0 {
			t.Errorf("case differences broke matching: %q", relPaths(t, root, got))
		}
	})

	t.Run("known item covering the root", func(t *testing.T) {
		got := unknown(t, []string{j("P")}, []core.Item{knownAt(root)}, 1)
		if len(got) != 0 {
			t.Errorf("got %q", relPaths(t, root, got))
		}
	})

	t.Run("never inside or equal to a known path", func(t *testing.T) {
		for _, minSize := range []int64{1, 100 * kib, mib, 2 * mib} {
			for _, it := range unknown(t, []string{root}, known, minSize) {
				for _, k := range known {
					for _, kp := range k.Paths {
						if kp != "" && filepath.IsAbs(kp) && (it.Paths[0] == kp || strings.HasPrefix(it.Paths[0], kp+string(filepath.Separator))) {
							t.Errorf("minSize %d: %s is inside known %s", minSize, it.Paths[0], kp)
						}
					}
				}
			}
		}
	})
}

func TestUnknownNoDoubleCounting(t *testing.T) {
	root := t.TempDir()
	tree(t, root, map[string]int{
		"A/B/C/a.bin": 3 * mib,
		"A/B/C/b.bin": 3 * mib,
		"A/B/c.bin":   2 * mib,
		"A/d.bin":     2 * mib,
		"E/e.bin":     3 * mib,
		"top.bin":     2 * mib,
	})
	for _, minSize := range []int64{1, 512 * kib, 2 * mib, 3 * mib} {
		items := unknown(t, []string{root}, nil, minSize)
		var total int64
		for i, a := range items {
			total += a.Size
			for j, b := range items {
				if i != j && strings.HasPrefix(a.Paths[0]+string(filepath.Separator), b.Paths[0]+string(filepath.Separator)) {
					t.Errorf("minSize %d: %s overlaps %s", minSize, a.Paths[0], b.Paths[0])
				}
			}
		}
		if total > 15*mib+256*kib {
			t.Errorf("minSize %d: items add up to %d, more than the %d on disk", minSize, total, 15*mib)
		}
	}
}

func TestUnknownCategories(t *testing.T) {
	root := t.TempDir()
	tree(t, root, map[string]int{
		"Shoot/a.jpg":                          2 * mib,
		"Shoot/b.MOV":                          2 * mib,
		"Shoot/notes.txt":                      500 * kib,
		"Mixed/a.mp4":                          1 * mib,
		"Mixed/data.bin":                       2 * mib,
		"movie.mkv":                            3 * mib,
		"song.flac":                            3 * mib,
		"disk.iso":                             3 * mib,
		"Win11.VHDX":                           3 * mib,
		"plain.bin":                            3 * mib,
		"Lib.photoslibrary/originals/0/a.heic": 1500 * kib,
		"Lib.photoslibrary/originals/1/b.heic": 1500 * kib,
		"Lib.photoslibrary/database/db.sqlite": 100 * kib,
		"Ubuntu.utm/Data/disk.qcow2":           3 * mib,
		"Tool.app/Contents/MacOS/tool":         3 * mib,
	})
	items := unknown(t, []string{root}, nil, 2*mib)
	byName := map[string]core.Item{}
	for _, it := range items {
		byName[filepath.Base(it.Paths[0])] = it
	}
	want := map[string]struct {
		cat core.Category
		rec core.Recommendation
	}{
		"Shoot":             {core.CatMedia, core.RecMove},
		"Mixed":             {core.CatLarge, core.RecReview},
		"movie.mkv":         {core.CatMedia, core.RecMove},
		"song.flac":         {core.CatMedia, core.RecMove},
		"disk.iso":          {core.CatVM, core.RecReview},
		"Win11.VHDX":        {core.CatVM, core.RecReview},
		"plain.bin":         {core.CatLarge, core.RecReview},
		"Lib.photoslibrary": {core.CatMedia, core.RecMove},
		"Ubuntu.utm":        {core.CatVM, core.RecReview},
		"Tool.app":          {core.CatApp, core.RecReview},
	}
	if len(items) != len(want) {
		t.Errorf("got %d items, want %d: %q", len(items), len(want), relPaths(t, root, items))
	}
	for name, w := range want {
		it, ok := byName[name]
		if !ok {
			t.Errorf("%s: not reported", name)
			continue
		}
		if it.Category != w.cat || it.Recommend != w.rec {
			t.Errorf("%s: category %s / %s, want %s / %s", name, it.Category, it.Recommend, w.cat, w.rec)
		}
		if it.RuleID != "" || it.Risk != core.RiskCareful || it.Regenerates != core.RegenUnknown {
			t.Errorf("%s: RuleID %q Risk %s Regen %s", name, it.RuleID, it.Risk, it.Regenerates)
		}
		if it.Key != "large|"+it.Paths[0] {
			t.Errorf("%s: Key = %q", name, it.Key)
		}
		if it.What == "" || it.Effect == "" || it.Reason == "" || it.Advice == "" || it.Title == "" {
			t.Errorf("%s: missing text: %+v", name, it)
		}
	}
	if it := byName["Shoot"]; it.Reason != reasonMedia || !strings.Contains(it.What, "photos") {
		t.Errorf("media folder text: %+v", it)
	}
	if it := byName["Mixed"]; it.Reason != reasonUnknown || it.Advice != adviceFolder ||
		it.What != "A large folder that askclean has no rule for." {
		t.Errorf("unknown folder text: %+v", it)
	}
	if it := byName["plain.bin"]; it.Advice != adviceFile || it.What != "A large file that askclean has no rule for." {
		t.Errorf("unknown file text: %+v", it)
	}
	if it := byName["movie.mkv"]; it.What != "A large video file." {
		t.Errorf("video What = %q", it.What)
	}
	// The photo library is one thing: never split into its originals folder.
	for _, it := range items {
		if strings.Contains(it.Paths[0], "originals") || strings.Contains(it.Paths[0], "Contents") {
			t.Errorf("a bundle was split: %s", it.Paths[0])
		}
	}
}

func TestUnknownSymlinksNotFollowed(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "huge.bin"), 4*mib)
	writeFile(t, filepath.Join(root, "P", "small.bin"), 500*kib)
	symlinkOrSkip(t, outside, filepath.Join(root, "linkdir"))
	symlinkOrSkip(t, outside, filepath.Join(root, "P", "linkdir"))
	symlinkOrSkip(t, filepath.Join(outside, "huge.bin"), filepath.Join(root, "linkfile.bin"))

	if got := unknown(t, []string{root}, nil, 1*mib); len(got) != 0 {
		t.Errorf("followed a symlink: %q", relPaths(t, root, got))
	}
	// A symlinked root is skipped, not followed.
	items, err := Unknown(context.Background(), []string{filepath.Join(root, "linkdir")}, nil, 1, nil)
	if err == nil || len(items) != 0 {
		t.Errorf("symlink root: items %v err %v", items, err)
	}
}

func TestUnknownHardLinksCountedOnce(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("hard links are not tracked on Windows")
	}
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "P", "a.bin"), 1500*kib)
	if err := os.Link(filepath.Join(root, "P", "a.bin"), filepath.Join(root, "P", "b.bin")); err != nil {
		t.Fatal(err)
	}
	if got := unknown(t, []string{root}, nil, 2*mib); len(got) != 0 {
		t.Errorf("hard link counted twice: %+v", got)
	}
	got := unknown(t, []string{root}, nil, 1*mib)
	if len(got) != 1 || !near(got[0].Size, 1500*kib) || got[0].Files != 1 {
		t.Errorf("got %+v", got)
	}
}

func TestUnknownStandardFoldersAreSplit(t *testing.T) {
	home := t.TempDir()
	setHome(t, home)
	tree(t, home, map[string]int{
		"Documents/x/a.bin":                         3 * mib,
		"Documents/y/b.bin":                         3 * mib,
		"Library/Application Support/BigApp/d.bin":  5 * mib,
		"Library/Application Support/Other/e.bin":   1 * mib,
		"OneDrive - Contoso/Stuff/f.bin":            3 * mib,
		"Projects/one/g.bin":                        3 * mib,
		"Projects/two/h.bin":                        3 * mib,
		"Downloads/movie.mp4":                       3 * mib,
		"Downloads/small.bin":                       100 * kib,
		"AppData/Local/Vendor/i.bin":                3 * mib,
		"AppData/Local/Vendor2/j.bin":               3 * mib,
		".local/share/Steam/steamapps/common/k.bin": 3 * mib,
		".local/share/flatpak/l.bin":                3 * mib,
	})
	// nil roots means the home folder.
	got := relPaths(t, home, unknown(t, nil, nil, 2*mib))
	slices.Sort(got)
	want := []string{
		".local/share/Steam/steamapps/common",
		".local/share/flatpak",
		"AppData/Local/Vendor",
		"AppData/Local/Vendor2",
		"Documents/x",
		"Documents/y",
		"Downloads/movie.mp4",
		"Library/Application Support/BigApp",
		"OneDrive - Contoso/Stuff",
		"Projects",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

func TestUnknownSortedAndDeduplicated(t *testing.T) {
	root := t.TempDir()
	tree(t, root, map[string]int{
		"a/x.bin":   3 * mib,
		"b/x.bin":   5 * mib,
		"c/x.bin":   4 * mib,
		"d.bin":     2*mib + 512*kib,
		"c/sub/":    0,
		"e/f/g.bin": 6 * mib,
	})
	// The same root twice and a root inside another must not repeat items.
	roots := []string{root, root + string(filepath.Separator), filepath.Join(root, "c"), filepath.Join(root, "e", "..", "e")}
	items := unknown(t, roots, nil, 2*mib)
	got := relPaths(t, root, items)
	// c was given as a root, so it is never offered itself: its big file is.
	want := []string{"e/f", "b", "c/x.bin", "a", "d.bin"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	for i := 1; i < len(items); i++ {
		if items[i-1].Size < items[i].Size {
			t.Errorf("not sorted biggest first")
		}
	}
}

func TestUnknownGivenRootNeverOffered(t *testing.T) {
	root := t.TempDir()
	tree(t, root, map[string]int{
		"P/x/a.bin": 3 * mib,
		"P/y/b.bin": 3 * mib,
	})
	if got := relPaths(t, root, unknown(t, []string{root}, nil, 2*mib)); !slices.Equal(got, []string{"P"}) {
		t.Errorf("one root: got %q, want [P]", got)
	}
	// P is also a root now, so it is looked inside instead of offered.
	got := relPaths(t, root, unknown(t, []string{root, filepath.Join(root, "P")}, nil, 2*mib))
	if want := []string{"P/x", "P/y"}; !slices.Equal(got, want) {
		t.Errorf("P as a root too: got %q, want %q", got, want)
	}
}

func TestUnknownRootsAndErrors(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "P", "a.bin"), 3*mib)
	missing := filepath.Join(t.TempDir(), "missing")

	if _, err := Unknown(context.Background(), []string{missing}, nil, mib, nil); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("only a missing root: err = %v", err)
	}
	var msgs []string
	items, err := Unknown(context.Background(), []string{missing, root}, nil, mib, func(s string) { msgs = append(msgs, s) })
	if err != nil || len(items) != 1 {
		t.Errorf("a missing root next to a good one: items %d err %v", len(items), err)
	}
	if !slices.ContainsFunc(msgs, func(s string) bool { return strings.HasPrefix(s, "skipping ") }) {
		t.Errorf("no skipping message in %q", msgs)
	}
	if _, err := Unknown(context.Background(), []string{filepath.Join(root, "P", "a.bin")}, nil, mib, nil); err == nil {
		t.Error("a file root should be an error")
	}

	if _, err := Unknown(context.Background(), []string{"", ""}, nil, mib, nil); err == nil {
		t.Error("only empty roots should be an error")
	}
	setHome(t, "")
	if _, err := Unknown(context.Background(), nil, nil, mib, nil); err == nil {
		t.Error("no roots and no home folder should be an error")
	}
}

func TestUnknownDefaultMinSize(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "P", "a.bin"), 3*mib)
	if got := unknown(t, []string{root}, nil, 0); len(got) != 0 {
		t.Errorf("minSize 0 should mean 1 GB, got %+v", got)
	}
}

func TestUnknownProgressAndCancel(t *testing.T) {
	root := t.TempDir()
	setHome(t, root)
	for _, d := range []string{"A", "B", "C", "D", "E", "F", "G", "H", "I", "J"} {
		writeFile(t, filepath.Join(root, d, "x", "f.bin"), 10*kib)
	}
	var mu sync.Mutex
	inside := 0
	var msgs []string
	progress := func(s string) {
		mu.Lock()
		inside++
		if inside > 1 {
			t.Error("progress called concurrently")
		}
		mu.Unlock()
		msgs = append(msgs, s)
		mu.Lock()
		inside--
		mu.Unlock()
	}
	if _, err := Unknown(context.Background(), nil, nil, mib, progress); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"A", "J"} {
		want := "measuring ~" + string(filepath.Separator) + d
		if !slices.Contains(msgs, want) {
			t.Errorf("missing progress %q in %q", want, msgs)
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Unknown(ctx, []string{root}, nil, mib, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: err = %v", err)
	}
	ctx2, cancel2 := context.WithCancel(context.Background())
	n := 0
	_, err := Unknown(ctx2, []string{root}, nil, mib, func(string) {
		n++
		if n == 2 {
			cancel2() // cancel in the middle of the walk
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled during walk: err = %v", err)
	}
}

func TestTitleFor(t *testing.T) {
	root := filepath.FromSlash("/home/u")
	j := func(s string) string { return filepath.FromSlash(s) }
	long := strings.Repeat("x", 60)
	tests := []struct{ path, want string }{
		{j("/home/u/Projects/old"), j("Projects/old")},
		{j("/home/u/big.iso"), "big.iso"},
		{j("/elsewhere/thing"), "thing"},
		{j("/home/u/abcdefghij/abcdefghij/abcdefghij/abcdefghij/abcdefghij/last"), j(".../abcdefghij/last")},
		{j("/home/u/a/" + long), long},
	}
	for _, tc := range tests {
		if got := titleFor(tc.path, root); got != tc.want {
			t.Errorf("titleFor(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}
}

func TestGuardProtects(t *testing.T) {
	home := filepath.FromSlash("/home/u")
	root := filepath.FromSlash("/data")
	g := newGuard([]string{root}, home)
	j := func(s string) string { return filepath.FromSlash(s) }
	tests := []struct {
		path string
		want bool
	}{
		{j("/"), true},
		{root, true},
		{home, true},
		{j("/home"), true},
		{j("/home/u/Documents"), true},
		{j("/home/u/Library/Application Support"), true},
		{j("/home/u/OneDrive - Contoso"), true},
		{j("/home/u/Documents/x"), false},
		{j("/home/u/Projects"), false},
		{j("/home/u/Projects/OneDrive"), false},
		{j("/data/x"), false},
	}
	for _, tc := range tests {
		if got := g.protects(tc.path); got != tc.want {
			t.Errorf("protects(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		if !g.protects(j("/home/u/documents")) {
			t.Error("comparison should ignore case here")
		}
	}
}

func TestKnownSet(t *testing.T) {
	j := func(s string) string {
		if runtime.GOOS == "windows" {
			return `C:` + filepath.FromSlash(s) // known paths are always absolute
		}
		return filepath.FromSlash(s)
	}
	k := newKnownSet([]core.Item{knownAt(j("/a/b/c"), j("/a/x/")), knownAt(j("/a/b/c"))})
	if len(k.paths) != 2 {
		t.Errorf("paths = %q", k.paths)
	}
	checks := []struct {
		name string
		got  bool
		want bool
	}{
		{"isKnown exact", k.isKnown(j("/a/b/c")), true},
		{"isKnown trailing slash cleaned", k.isKnown(j("/a/x")), true},
		{"isKnown parent", k.isKnown(j("/a/b")), false},
		{"mayContain parent", k.mayContain(j("/a/b")), true},
		{"mayContain root", k.mayContain(j("/")), true},
		{"mayContain itself", k.mayContain(j("/a/b/c")), false},
		{"mayContain unrelated", k.mayContain(j("/z")), false},
		{"covers inside", k.covers(j("/a/b/c/d")), true},
		{"covers equal", k.covers(j("/a/b/c")), true},
		{"covers parent", k.covers(j("/a/b")), false},
		{"covers sibling prefix", k.covers(j("/a/b/cd")), false},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s = %v, want %v", c.name, c.got, c.want)
		}
	}
}

func TestDisplay(t *testing.T) {
	home := filepath.FromSlash("/home/u")
	j := func(s string) string { return filepath.FromSlash(s) }
	tests := []struct{ in, want string }{
		{home, "~"},
		{j("/home/u/Library"), j("~/Library")},
		{j("/home/user2"), j("/home/user2")},
		{j("/tmp/x"), j("/tmp/x")},
	}
	for _, tc := range tests {
		if got := display(tc.in, home); got != tc.want {
			t.Errorf("display(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	if got := display(j("/x"), ""); got != j("/x") {
		t.Errorf("no home: %q", got)
	}
}
