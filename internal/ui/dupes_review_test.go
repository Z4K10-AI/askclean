package ui

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// pretend replaces one of the package's system hooks for one test.
func pretend[T any](t *testing.T, v *T, fake T) {
	t.Helper()
	old := *v
	*v = fake
	t.Cleanup(func() { *v = old })
}

// onDrives pretends that every path under each given folder is on its own
// drive (by folder), and that paths under remote are on a network share.
func onDrives(t *testing.T, remote string, folders ...string) {
	pretend(t, &driveID, func(p string, _ fs.FileInfo) string {
		for _, f := range folders {
			if under(p, f) {
				return "drive:" + f
			}
		}
		return "drive:other"
	})
	pretend(t, &remoteFS, func(p string) string {
		if remote != "" && under(p, remote) {
			return "smbfs"
		}
		return ""
	})
}

func under(p, dir string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// twoPlaces makes the same content in two folders under the fake home, as
// when one share is mounted twice (/Volumes/share and /Volumes/share-1).
func twoPlaces(t *testing.T) (*tenv, string, string, string, string) {
	te := newTenv(t, nil, 100)
	a := filepath.Join(te.home, "share")
	b := filepath.Join(te.home, "share-1")
	content := []byte(strings.Repeat("the only photo ", 300))
	for _, d := range []string{a, b} {
		os.MkdirAll(d, 0o755)
		if err := os.WriteFile(filepath.Join(d, "photo.jpg"), content, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return te, a, b, filepath.Join(a, "photo.jpg"), filepath.Join(b, "photo.jpg")
}

func (te *tenv) dupesIn(opt Options, roots []string, script []string, hooks map[int]func()) error {
	te.env.In = NewInput(&scriptReader{lines: script, hooks: hooks})
	if opt.MinSize == 0 {
		opt.MinSize = 1
	}
	return Dupes(context.Background(), te.env, opt, roots)
}

// The same file reached through two mounts (each with its own device
// number) looks like two identical files; deleting the "extra copy" would
// delete the only one. A copy that might be the kept one seen again is never
// marked, and never deleted.
func TestDupesSameFileThroughTwoMountsIsNeverDeleted(t *testing.T) {
	t.Run("network share mounted twice", func(t *testing.T) {
		te, a, b, _, _ := twoPlaces(t)
		onDrives(t, b, a, b)
		if err := te.dupesIn(Options{}, []string{a, b}, []string{"1", "yes"}, nil); err != nil {
			t.Fatal(err)
		}
		if c := te.act.Calls(); len(c) != 0 {
			t.Fatalf("deleted a copy that may be the kept file itself: %v", c)
		}
		if out := flat(te.output()); !strings.Contains(out, "network or virtual drive") || !strings.Contains(out, "all copies are kept") {
			t.Errorf("no explanation:\n%s", te.output())
		}
	})
	t.Run("same file number on two local drives", func(t *testing.T) {
		te, a, b, _, _ := twoPlaces(t)
		onDrives(t, "", a, b)
		pretend(t, &fileStat, func(fi fs.FileInfo) osStat {
			return osStat{dev: 1, ino: 42, nlink: 1, alloc: fi.Size(), ok: true}
		})
		// Both views show the same time, as a second mount does.
		now := te.env.Now()
		filepath.WalkDir(te.home, func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				os.Chtimes(p, now, now)
			}
			return nil
		})
		if err := te.dupesIn(Options{}, []string{a, b}, []string{"2", "yes"}, nil); err != nil {
			t.Fatal(err)
		}
		if c := te.act.Calls(); len(c) != 0 {
			t.Fatalf("deleted a copy that may be the kept file itself: %v", c)
		}
		if !strings.Contains(flat(te.output()), "same file number") {
			t.Errorf("no explanation:\n%s", te.output())
		}
	})
	t.Run("noticed again right before deleting", func(t *testing.T) {
		te, a, b, _, _ := twoPlaces(t)
		// Marked while they looked like ordinary copies on one drive; by the
		// time askclean acts, the re-check sees two drives, one a share.
		hooks := map[int]func(){1: func() { onDrives(t, b, a, b) }}
		if err := te.dupesIn(Options{}, []string{a, b}, []string{"1", "yes"}, hooks); err != nil {
			t.Fatal(err)
		}
		if c := te.act.Calls(); len(c) != 0 {
			t.Fatalf("deleted a copy that may be the kept file itself: %v", c)
		}
		if !strings.Contains(flat(te.output()), "skipped") {
			t.Errorf("no skip reported:\n%s", te.output())
		}
	})
	t.Run("copies on two ordinary drives are still offered", func(t *testing.T) {
		te, a, b, _, pb := twoPlaces(t)
		onDrives(t, "", a, b)
		if err := te.dupesIn(Options{}, []string{a, b}, []string{"1", "yes"}, nil); err != nil {
			t.Fatal(err)
		}
		if got := te.act.Calls(); len(got) != 1 || got[0] != "trash "+pb {
			t.Fatalf("calls = %v, want the copy on the other drive trashed", got)
		}
	})
}

// If the kept copy disappears when an extra copy is deleted (they were one
// file seen twice in a way no check could tell), askclean says where it went
// and deletes nothing more.
func TestDupesStopsWhenTheKeptCopyDisappears(t *testing.T) {
	te, root, paths := dupesTenv(t)
	te.act.onTrash = func(p string) {
		if p == paths[1] {
			os.Remove(paths[1])
			os.Remove(paths[0]) // the kept copy goes too
		}
	}
	err := te.dupes(Options{}, root, []string{"1", "yes"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := te.act.Calls(); len(got) != 1 || got[0] != "trash "+paths[1] {
		t.Fatalf("calls = %v, want askclean to stop after the first copy", got)
	}
	out := flat(te.output())
	for _, want := range []string{"is gone too", "put it back from there", "deletes nothing more"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, te.output())
		}
	}
}

// Copies often differ only in one folder in the middle of a long path; each
// copy's path is shown in full, never shortened, while choosing.
func TestDupesShowsEveryPathInFull(t *testing.T) {
	te := newTenv(t, nil, 80)
	base := filepath.Join(te.home, "Documents", "Clients", "AcmeCorporation", "Contracts", "2025")
	content := []byte(strings.Repeat("signed ", 400))
	var paths []string
	for _, v := range []string{"Final", "Draft"} {
		p := filepath.Join(base, v, "SignedScans", "Master-services-agreement.pdf")
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, content, 0o644)
		paths = append(paths, p)
	}
	if err := te.dupesIn(Options{}, []string{te.home}, []string{"s"}, nil); err != nil {
		t.Fatal(err)
	}
	out := te.output()
	checkWidth(t, out, 80)
	var joined strings.Builder
	for _, l := range lines(out) {
		joined.WriteString(strings.TrimLeft(l, " "))
	}
	for _, p := range paths {
		if !strings.Contains(joined.String(), te.env.tilde(p)) {
			t.Errorf("path %s is not shown in full:\n%s", te.env.tilde(p), out)
		}
	}
}

// [b] goes back to a group to change its choice, [j] jumps to one, the list
// of groups shows every choice made so far, and b at the summary goes back
// with every choice kept.
func TestDupesBackJumpAndList(t *testing.T) {
	te, root, paths := dupesTenv(t)
	other := filepath.Join(root, "more")
	os.MkdirAll(other, 0o755)
	small := []byte(strings.Repeat("small ", 100))
	os.WriteFile(filepath.Join(other, "x.bin"), small, 0o644)
	os.WriteFile(filepath.Join(other, "y.bin"), small, 0o644)
	script := []string{
		"2",   // #1: keep [2] by mistake
		"b",   // back to #1
		"1",   // keep [1] instead
		"j 1", // jump to #1 again
		"t",   // the list shows the choice
		"j2",  // to #2
		"s",   // skip it: everything decided, so the summary follows
		"b",   // at the summary: back
		"q",   // summary again
		"yes",
	}
	if err := te.dupes(Options{}, root, script, nil); err != nil {
		t.Fatal(err)
	}
	want := []string{"trash " + paths[1], "trash " + paths[2]}
	if got := te.act.Calls(); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("calls = %v, want %v", got, want)
	}
	out := te.output()
	for _, w := range []string{"keep [1], delete 2", "skipped", "Back to the groups", "Marked: 2 copies in 1 group"} {
		if !strings.Contains(out, w) {
			t.Errorf("output lacks %q:\n%s", w, out)
		}
	}
	if strings.Contains(out, "Unknown choice") {
		t.Errorf("an answer was not understood:\n%s", out)
	}
	checkWidth(t, out, 100)
}

// The space freed is the space a copy takes on its own, not its length: a
// clone shares its blocks, and a file with another name keeps its content.
func TestDupesFreedSpaceIsTheSpaceOnDisk(t *testing.T) {
	t.Run("clone", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("Windows reports no space on disk per file, so askclean uses the length there")
		}
		te, root, paths := dupesTenv(t)
		pretend(t, &ownSpace, func(p string) (int64, bool) {
			if p == paths[1] || p == paths[2] {
				return 0, true
			}
			return 0, false
		})
		if err := te.dupes(Options{DryRun: true}, root, []string{"1"}, nil); err != nil {
			t.Fatal(err)
		}
		out := flat(te.output())
		if !strings.Contains(out, "about 0 B will be freed") || !strings.Contains(out, "clone") {
			t.Errorf("freed space ignores clones:\n%s", te.output())
		}
	})
	t.Run("sparse", func(t *testing.T) {
		te := newTenv(t, nil, 100)
		dir := filepath.Join(te.home, "Images")
		os.MkdirAll(dir, 0o755)
		for _, n := range []string{"a.img", "b.img"} {
			f, err := os.Create(filepath.Join(dir, n))
			if err != nil {
				t.Fatal(err)
			}
			f.Truncate(50_000_000) // all holes: nothing written
			f.Close()
		}
		fi, err := os.Lstat(filepath.Join(dir, "b.img"))
		if err != nil {
			t.Fatal(err)
		}
		if s := fileStat(fi); !s.ok || s.alloc > 1_000_000 {
			t.Skip("this filesystem does not keep sparse files")
		}
		if err := te.dupesIn(Options{DryRun: true}, []string{dir}, []string{"1"}, nil); err != nil {
			t.Fatal(err)
		}
		out := flat(te.output())
		if strings.Contains(out, "about 50 MB will be freed") || !strings.Contains(out, "sparse") {
			t.Errorf("freed space counts the holes of a sparse file:\n%s", te.output())
		}
	})
	t.Run("hard link elsewhere", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("link counts are not read on Windows")
		}
		te, root, paths := dupesTenv(t)
		if err := os.Link(paths[1], filepath.Join(te.home, "elsewhere.jpg")); err != nil {
			t.Skip(err)
		}
		if err := te.dupes(Options{DryRun: true}, root, []string{"1"}, nil); err != nil {
			t.Fatal(err)
		}
		out := flat(te.output())
		if !strings.Contains(out, "hard links") {
			t.Errorf("no word about the other name:\n%s", te.output())
		}
		if strings.Contains(out, "Total: 2 copies, about 7.6 kB will be freed") {
			t.Errorf("counted the hard-linked copy as freed:\n%s", te.output())
		}
	})
}
