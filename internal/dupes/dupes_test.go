package dupes

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Z4K10-AI/askclean/internal/core"
)

const kib = 1 << 10

// content returns size bytes that depend only on seed.
func content(seed byte, size int) []byte {
	r := rand.New(rand.NewChaCha8([32]byte{seed}))
	b := make([]byte, size)
	for i := range b {
		b[i] = byte(r.Uint32())
	}
	return b
}

// put writes data to root/rel (creating folders) and returns the path.
func put(t *testing.T, root, rel string, data []byte) string {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func sum(data []byte) string {
	s := sha256.Sum256(data)
	return hex.EncodeToString(s[:])
}

func find(t *testing.T, roots []string, minSize int64) []Group {
	t.Helper()
	groups, err := Find(context.Background(), roots, Options{MinSize: minSize})
	if err != nil {
		t.Fatal(err)
	}
	return groups
}

// rel turns each group's paths into slash-separated paths relative to root.
func rel(t *testing.T, root string, groups []Group) [][]string {
	t.Helper()
	var out [][]string
	for _, g := range groups {
		var ps []string
		for _, p := range g.Paths {
			r, err := filepath.Rel(root, p)
			if err != nil {
				t.Fatal(err)
			}
			ps = append(ps, filepath.ToSlash(r))
		}
		out = append(out, ps)
	}
	return out
}

func equalGroups(a, b [][]string) bool {
	return slices.EqualFunc(a, b, func(x, y []string) bool { return slices.Equal(x, y) })
}

func symlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}
}

func TestFindIdenticalAndDifferent(t *testing.T) {
	root := t.TempDir()
	x := content(1, 200*kib)
	y := content(2, 200*kib) // same size as x, different content
	z := content(3, 150*kib)
	put(t, root, "a/photo.jpg", x)
	put(t, root, "b/photo-copy.jpg", x)
	put(t, root, "c/deep/x.jpg", x)
	put(t, root, "d/other.bin", y)
	put(t, root, "e/one.bin", z)
	put(t, root, "f/two.bin", z)
	put(t, root, "g/unique.bin", content(4, 300*kib))

	groups := find(t, []string{root}, 1)
	want := [][]string{
		{"a/photo.jpg", "c/deep/x.jpg", "b/photo-copy.jpg"}, // shortest path first
		{"e/one.bin", "f/two.bin"},
	}
	if got := rel(t, root, groups); !equalGroups(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	if groups[0].Size != 200*kib || groups[0].Hash != sum(x) || groups[0].Wasted() != 400*kib {
		t.Errorf("group 0 = size %d hash %s wasted %d", groups[0].Size, groups[0].Hash, groups[0].Wasted())
	}
	if groups[1].Hash != sum(z) || groups[1].Wasted() != 150*kib {
		t.Errorf("group 1 = %+v", groups[1])
	}
}

func TestFindSameEdgesDifferentMiddle(t *testing.T) {
	tests := []struct {
		name string
		size int
		flip int // byte offset that differs between the two files
	}{
		{"big file, middle differs", 1 << 20, 1<<19 + 7},
		{"big file, just past the head", 1 << 20, edgeSize},
		{"big file, just before the tail", 1 << 20, 1<<20 - edgeSize - 1},
		{"big file, in the head", 1 << 20, 10},
		{"big file, last byte", 1 << 20, 1<<20 - 1},
		{"small file hashed whole", 100 * kib, 50 * kib},
		{"exactly two edges long", 2 * edgeSize, edgeSize},
		{"one byte over two edges", 2*edgeSize + 1, edgeSize},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			a := content(9, tc.size)
			b := slices.Clone(a)
			b[tc.flip] ^= 0xff
			put(t, root, "a.bin", a)
			put(t, root, "b.bin", b)
			if g := find(t, []string{root}, 1); len(g) != 0 {
				t.Errorf("files that differ were grouped: %q", rel(t, root, g))
			}
			// A true copy of a is still found.
			put(t, root, "c.bin", a)
			g := find(t, []string{root}, 1)
			if want := [][]string{{"a.bin", "c.bin"}}; !equalGroups(rel(t, root, g), want) {
				t.Errorf("got %q, want %q", rel(t, root, g), want)
			}
			if len(g) == 1 && g[0].Hash != sum(a) {
				t.Errorf("hash = %s, want %s", g[0].Hash, sum(a))
			}
		})
	}
}

func TestFindHardLinksAreOneFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("hard links are checked after hashing on Windows")
	}
	root := t.TempDir()
	data := content(5, 200*kib)
	orig := put(t, root, "long-original-name.bin", data)
	if err := os.Link(orig, filepath.Join(root, "z.bin")); err != nil {
		t.Fatal(err)
	}
	if g := find(t, []string{root}, 1); len(g) != 0 {
		t.Errorf("hard links reported as copies: %q", rel(t, root, g))
	}

	put(t, root, "sub/real-copy.bin", data)
	g := find(t, []string{root}, 1)
	// The hard-linked file is listed once, under its shorter name.
	if want := [][]string{{"z.bin", "sub/real-copy.bin"}}; !equalGroups(rel(t, root, g), want) {
		t.Errorf("got %q, want %q", rel(t, root, g), want)
	}
}

func TestFindIgnoresSymlinks(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	data := content(6, 200*kib)
	a := put(t, root, "a.bin", data)
	put(t, outside, "copy.bin", data)
	symlinkOrSkip(t, a, filepath.Join(root, "link-to-a.bin"))
	symlinkOrSkip(t, outside, filepath.Join(root, "linkdir"))

	if g := find(t, []string{root}, 1); len(g) != 0 {
		t.Errorf("followed a symlink: %q", rel(t, root, g))
	}
	if _, err := Find(context.Background(), []string{filepath.Join(root, "linkdir")}, Options{MinSize: 1}); err == nil {
		t.Error("a symlink root should be refused")
	}
}

func TestFindOverlappingRoots(t *testing.T) {
	root := t.TempDir()
	data := content(7, 200*kib)
	put(t, root, "x.bin", data)
	y := put(t, root, "sub/y.bin", data)
	roots := []string{
		root,
		filepath.Join(root, "sub"),
		root + string(filepath.Separator),
		filepath.Join(root, "sub", "..", "sub"),
		y,
	}
	if upper := filepath.Join(root, "SUB"); runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		if _, err := os.Lstat(upper); err == nil {
			roots = append(roots, upper) // same folder, other case
		}
	}
	g := find(t, roots, 1)
	if want := [][]string{{"x.bin", "sub/y.bin"}}; !equalGroups(rel(t, root, g), want) {
		t.Errorf("got %q, want %q", rel(t, root, g), want)
	}
}

func TestFindMinSize(t *testing.T) {
	root := t.TempDir()
	small := content(8, 10*kib)
	big := content(9, 1_200_000)
	put(t, root, "s1.bin", small)
	put(t, root, "s2.bin", small)
	put(t, root, "e1.bin", nil)
	put(t, root, "e2.bin", nil)
	put(t, root, "b1.bin", big)
	put(t, root, "b2.bin", big)

	tests := []struct {
		name    string
		minSize int64
		want    [][]string
	}{
		{"default is 1 MB", 0, [][]string{{"b1.bin", "b2.bin"}}},
		{"negative means default", -5, [][]string{{"b1.bin", "b2.bin"}}},
		{"one byte: empty files still ignored", 1, [][]string{{"b1.bin", "b2.bin"}, {"s1.bin", "s2.bin"}}},
		{"exactly the small size", 10 * kib, [][]string{{"b1.bin", "b2.bin"}, {"s1.bin", "s2.bin"}}},
		{"just above the small size", 10*kib + 1, [][]string{{"b1.bin", "b2.bin"}}},
		{"above everything", 2_000_000, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := rel(t, root, find(t, []string{root}, tc.minSize)); !equalGroups(got, tc.want) {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestFindOrdering(t *testing.T) {
	root := t.TempDir()
	g1 := content(10, 100*kib) // 3 copies: wastes 200 KiB
	g2 := content(11, 300*kib) // 2 copies: wastes 300 KiB
	g3 := content(12, 50*kib)  // 2 copies: wastes 50 KiB
	g4 := content(13, 200*kib) // 2 copies: wastes 200 KiB, ties with g1 and wins on size
	for _, f := range []struct {
		rel  string
		data []byte
	}{
		{"g1/bb.bin", g1}, {"g1/a.bin", g1}, {"g1/cc/x.bin", g1},
		{"g2/zz.bin", g2}, {"g2/yy.bin", g2},
		{"g3/1.bin", g3}, {"g3/2.bin", g3},
		{"g4/1.bin", g4}, {"g4/2.bin", g4},
	} {
		put(t, root, f.rel, f.data)
	}
	got := rel(t, root, find(t, []string{root}, 1))
	want := [][]string{
		{"g2/yy.bin", "g2/zz.bin"},
		{"g4/1.bin", "g4/2.bin"},
		{"g1/a.bin", "g1/bb.bin", "g1/cc/x.bin"},
		{"g3/1.bin", "g3/2.bin"},
	}
	if !equalGroups(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

func TestFindSkipsBundlesAndInternalFolders(t *testing.T) {
	root := t.TempDir()
	data := content(14, 200*kib)
	put(t, root, "a.bin", data)
	put(t, root, ".git/objects/pack/a.bin", data)
	put(t, root, "Tool.app/Contents/Resources/a.bin", data)
	put(t, root, "Photos Library.photoslibrary/originals/a.bin", data)
	put(t, root, ".Trash/a.bin", data)
	put(t, root, "$RECYCLE.BIN/a.bin", data)
	if g := find(t, []string{root}, 1); len(g) != 0 {
		t.Errorf("looked inside a bundle or internal folder: %q", rel(t, root, g))
	}
	// Asked for explicitly, a bundle is looked at.
	put(t, root, "Tool.app/Contents/Resources/b.bin", data)
	g := find(t, []string{filepath.Join(root, "Tool.app")}, 1)
	if len(g) != 1 || len(g[0].Paths) != 2 {
		t.Errorf("explicit bundle root: %+v", g)
	}
}

func TestFindFileRoots(t *testing.T) {
	root := t.TempDir()
	data := content(15, 200*kib)
	a := put(t, root, "a.bin", data)
	b := put(t, root, "b.bin", data)
	g := find(t, []string{a, b}, 1)
	if len(g) != 1 || !slices.Equal(g[0].Paths, []string{a, b}) {
		t.Errorf("got %+v", g)
	}
}

func TestFindErrors(t *testing.T) {
	root := t.TempDir()
	tests := []struct {
		name  string
		roots []string
		is    error
	}{
		{"no roots", nil, nil},
		{"empty root", []string{""}, nil},
		{"missing root", []string{filepath.Join(root, "missing")}, os.ErrNotExist},
		{"one good, one missing", []string{root, filepath.Join(root, "missing")}, os.ErrNotExist},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			g, err := Find(context.Background(), tc.roots, Options{})
			if err == nil {
				t.Fatalf("want an error, got groups %+v", g)
			}
			if tc.is != nil && !errors.Is(err, tc.is) {
				t.Errorf("err = %v, want %v", err, tc.is)
			}
		})
	}
}

func TestFindUnreadable(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("permissions cannot hide files here")
	}
	root := t.TempDir()
	data := content(16, 200*kib)
	put(t, root, "a.bin", data)
	put(t, root, "b.bin", data)
	locked := put(t, root, "c.bin", data)
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	lockedDir := filepath.Join(root, "dir")
	put(t, root, "dir/d.bin", data)
	if err := os.Chmod(lockedDir, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(locked, 0o644)
		_ = os.Chmod(lockedDir, 0o755)
	})
	g := find(t, []string{root}, 1)
	if want := [][]string{{"a.bin", "b.bin"}}; !equalGroups(rel(t, root, g), want) {
		t.Errorf("got %q, want %q", rel(t, root, g), want)
	}
}

func TestFindCancel(t *testing.T) {
	root := t.TempDir()
	data := content(17, 300*kib)
	for i := range 6 {
		put(t, root, strings.Repeat("d", i+1)+"/f.bin", data)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Find(ctx, []string{root}, Options{MinSize: 1}); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled before: err = %v", err)
	}

	for _, at := range []string{"looking for files", "comparing", "compared", "checking", "checked"} {
		t.Run("cancel at "+at, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			hit := false
			g, err := Find(ctx, []string{root}, Options{MinSize: 1, Progress: func(s string) {
				if strings.HasPrefix(s, at) || strings.Contains(s, "; "+at) {
					hit = true
					cancel()
				}
			}})
			if !hit {
				t.Skipf("no %q message", at)
			}
			if !errors.Is(err, context.Canceled) || g != nil {
				t.Errorf("groups %v, err %v; want cancellation", g, err)
			}
		})
	}
}

func TestFindProgress(t *testing.T) {
	root := t.TempDir()
	data := content(18, 300*kib)
	for i := range 30 {
		put(t, root, strings.Repeat("x", i%7+1)+"/"+strings.Repeat("y", i+1)+".bin", data)
	}
	var mu sync.Mutex
	busy := false
	var msgs []string
	_, err := Find(context.Background(), []string{root}, Options{MinSize: 1, Progress: func(s string) {
		mu.Lock()
		if busy {
			t.Error("progress called concurrently")
		}
		busy = true
		mu.Unlock()
		msgs = append(msgs, s)
		mu.Lock()
		busy = false
		mu.Unlock()
	}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"looking for files in ", "compared beginnings", "checking the whole content of 30 files", "checked 30 of 30", "found 1 set of identical files"} {
		if !slices.ContainsFunc(msgs, func(s string) bool { return strings.Contains(s, want) }) {
			t.Errorf("no message containing %q in %q", want, msgs)
		}
	}
}

func TestHashOneRejectsChangedFiles(t *testing.T) {
	root := t.TempDir()
	data := content(19, 300*kib)
	buf := make([]byte, readBufSize)
	newFile := func(name string) *file {
		p := put(t, root, name, data)
		fi, err := os.Lstat(p)
		if err != nil {
			t.Fatal(err)
		}
		return &file{path: p, size: fi.Size(), info: fi}
	}

	f := newFile("ok.bin")
	hashOne(context.Background(), f, true, buf)
	if !f.ok || !f.hasFull || hex.EncodeToString(f.full[:]) != sum(data) {
		t.Errorf("plain file: ok %v full %v", f.ok, f.hasFull)
	}

	f = newFile("grown.bin")
	put(t, root, "grown.bin", append(slices.Clone(data), 1))
	hashOne(context.Background(), f, true, buf)
	if f.ok {
		t.Error("a file whose size changed must be dropped")
	}

	f = newFile("swapped.bin")
	if err := os.Remove(f.path); err != nil {
		t.Fatal(err)
	}
	other := put(t, root, "other.bin", data)
	symlinkOrSkip(t, other, f.path)
	hashOne(context.Background(), f, true, buf)
	if f.ok {
		t.Error("a file replaced by a symlink after the walk must be dropped")
	}

	f = newFile("gone.bin")
	_ = os.Remove(f.path)
	hashOne(context.Background(), f, false, buf)
	if f.ok {
		t.Error("a vanished file must be dropped")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f = newFile("cancelled.bin")
	hashOne(ctx, f, true, buf)
	if f.ok {
		t.Error("a cancelled hash must not count")
	}
}

func TestWasted(t *testing.T) {
	tests := []struct {
		g    Group
		want int64
	}{
		{Group{Size: 100}, 0},
		{Group{Size: 100, Paths: []string{"a"}}, 0},
		{Group{Size: 100, Paths: []string{"a", "b"}}, 100},
		{Group{Size: 100, Paths: []string{"a", "b", "c", "d"}}, 300},
	}
	for _, tc := range tests {
		if got := tc.g.Wasted(); got != tc.want {
			t.Errorf("Wasted(%d x %d) = %d, want %d", tc.g.Size, len(tc.g.Paths), got, tc.want)
		}
	}
}

func TestToItems(t *testing.T) {
	keep := filepath.FromSlash("/p/a.jpg")
	c1 := filepath.FromSlash("/p/old/a.jpg")
	c2 := filepath.FromSlash("/q/copy of a.jpg")
	groups := []Group{
		{Size: 1000, Hash: "abc", Paths: []string{keep, c1, c2}},
		{Size: 5, Hash: "lonely", Paths: []string{keep}}, // not a duplicate: skipped
	}
	items := ToItems(groups)
	if len(items) != 1 {
		t.Fatalf("got %d items, want 1", len(items))
	}
	it := items[0]
	checks := []struct {
		name string
		ok   bool
	}{
		{"Key", it.Key == "dup|abc"},
		{"Title", it.Title == "a.jpg (3 copies)"},
		{"Paths are the extra copies", slices.Equal(it.Paths, []string{c1, c2})},
		{"Size is Wasted", it.Size == 2000},
		{"Files", it.Files == 2},
		{"Category", it.Category == core.CatDuplicate},
		{"Recommend", it.Recommend == core.RecReview},
		{"Risk", it.Risk == core.RiskCaution},
		{"Regenerates", it.Regenerates == core.RegenNo},
		{"What", it.What == "Identical copies of a.jpg (checked byte for byte with SHA-256)."},
		{"Effect", it.Effect == "The copy at "+keep+" is kept."},
		{"Reason", it.Reason != ""},
		{"RuleID empty", it.RuleID == ""},
	}
	for _, c := range checks {
		if !c.ok {
			t.Errorf("%s wrong: %+v", c.name, it)
		}
	}
	// The item must not share memory with the group.
	it.Paths[0] = "changed"
	if groups[0].Paths[1] != c1 {
		t.Error("ToItems aliased the group's Paths")
	}
	if got := ToItems(nil); got == nil || len(got) != 0 {
		t.Errorf("ToItems(nil) = %#v, want empty", got)
	}
}

func TestComparePaths(t *testing.T) {
	in := []string{"bb", "a/b/c", "b", "ab", "a"}
	slices.SortFunc(in, comparePaths)
	if want := []string{"a", "b", "ab", "bb", "a/b/c"}; !slices.Equal(in, want) {
		t.Errorf("got %q, want %q", in, want)
	}
}
