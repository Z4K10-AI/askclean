package scan

import (
	"archive/zip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Z4K10-AI/askclean/internal/core"
)

func setPersonalMin(t *testing.T, n int64) {
	t.Helper()
	old := personalMinSize
	personalMinSize = n
	t.Cleanup(func() { personalMinSize = old })
}

// writeZip writes a .zip at path holding the given entries (name -> size),
// stored uncompressed so the archive is as big as its files.
func writeZip(t *testing.T, path string, entries map[string]int) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, size := range entries {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		for left := size; left > 0; left -= min(left, len(noise)) {
			if _, err := w.Write(noise[:min(left, len(noise))]); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

// age sets the modification time of p and everything inside it.
func age(t *testing.T, p string, when time.Time) {
	t.Helper()
	err := filepath.Walk(p, func(q string, _ os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		return os.Chtimes(q, when, when)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestInstallerAppName(t *testing.T) {
	for in, want := range map[string]string{
		"Notion Calendar-1.139.0-universal.dmg": "Notion Calendar",
		"Claude (1).dmg":                        "Claude",
		"Firefox 120.0.dmg":                     "Firefox",
		"Docker_v4.30.pkg":                      "Docker",
		"Taxes 2024.dmg":                        "Taxes",
		"VSCode-darwin-universal.dmg":           "VSCode-darwin-universal",
		"Zoom.pkg":                              "Zoom",
	} {
		if got := installerAppName(in); got != want {
			t.Errorf("installerAppName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestUnknownPersonalFoldersUseSmallerLimit(t *testing.T) {
	home := t.TempDir()
	setHome(t, home)
	setPersonalMin(t, 2*mib)
	tree(t, home, map[string]int{
		"Downloads/a.bin":      3 * mib,
		"Documents/b/c.bin":    3 * mib,
		"Projects/x/d.bin":     3 * mib, // not a personal folder: still needs 1 GB
		"Downloads/small.bin":  1 * mib,
		"Library/Caches/e.bin": 3 * mib,
	})
	got := relPaths(t, home, unknown(t, nil, nil, 0))
	slices.Sort(got)
	if want := []string{"Documents/b", "Downloads/a.bin"}; !slices.Equal(got, want) {
		t.Errorf("default sizes: got %q, want %q", got, want)
	}
	// A size given explicitly applies everywhere.
	if got := unknown(t, nil, nil, 4*mib); len(got) != 0 {
		t.Errorf("explicit 4 MiB: got %q", relPaths(t, home, got))
	}
}

func TestUnknownPersonalSuggestions(t *testing.T) {
	home := t.TempDir()
	setHome(t, home)
	apps := filepath.Join(t.TempDir(), "Applications")
	old := appFolders
	appFolders = func(string) []string { return []string{apps} }
	t.Cleanup(func() { appFolders = old })

	tree(t, home, map[string]int{
		"Documents/recent/f.bin":         3 * mib,
		"Documents/old/f.bin":            3 * mib,
		"Downloads/pack/data.bin":        3 * mib, // unpacked straight into the folder
		"Downloads/nested/data.bin":      3 * mib, // the archive holds a folder of that name
		"Downloads/changed/data.bin":     1 * mib, // not the same size as in the archive
		"Downloads/Foo.app/Contents/x":   3 * mib,
		"Downloads/Bar.app/Contents/x":   3 * mib,
		"Pictures/holiday/a.jpg":         3 * mib,
		"Projects/z/f.bin":               3 * mib,
		"Documents/Foo-2.1.0-arm64.dmg":  3 * mib, // installer of an installed app
		"Documents/Taxes 2024.dmg":       3 * mib, // a disk image of its own
		"Applications/Foo.app/Contents/": 0,
	})
	if err := os.Rename(filepath.Join(home, "Applications"), apps); err != nil {
		t.Fatal(err)
	}
	writeZip(t, filepath.Join(home, "Downloads", "pack.zip"), map[string]int{"data.bin": 3 * mib, "__MACOSX/._data.bin": 10})
	writeZip(t, filepath.Join(home, "Downloads", "nested.zip"), map[string]int{"nested/data.bin": 3 * mib})
	writeZip(t, filepath.Join(home, "Downloads", "changed.zip"), map[string]int{"data.bin": 3 * mib})
	age(t, filepath.Join(home, "Documents", "old"), time.Now().AddDate(-2, 0, 0))

	got := map[string]core.Item{}
	for _, it := range unknown(t, nil, nil, 2*mib) {
		rel, _ := filepath.Rel(home, it.Paths[0])
		got[filepath.ToSlash(rel)] = it
	}
	for rel, want := range map[string]core.Recommendation{
		"Documents/recent":              core.RecKeep,
		"Documents/old":                 core.RecReview,
		"Downloads/pack.zip":            core.RecDelete,
		"Downloads/nested.zip":          core.RecDelete,
		"Downloads/Foo.app":             core.RecDelete,
		"Documents/Foo-2.1.0-arm64.dmg": core.RecDelete,
		"Pictures/holiday":              core.RecMove,
		"Projects/z":                    core.RecReview, // outside personal folders nothing changes
	} {
		it, ok := got[rel]
		if !ok {
			var listed []string
			for k := range got {
				listed = append(listed, k)
			}
			t.Errorf("%s not listed; got %q", rel, listed)
			continue
		}
		if it.Recommend != want {
			t.Errorf("%s: suggestion %v, want %v (reason %q)", rel, it.Recommend, want, it.Reason)
		}
	}
	for _, rel := range []string{"Downloads/changed.zip", "Downloads/Bar.app", "Documents/Taxes 2024.dmg"} {
		if it, ok := got[rel]; !ok || it.Recommend == core.RecDelete {
			t.Errorf("%s: listed %v, suggestion %v; want listed and not delete", rel, ok, it.Recommend)
		}
	}
	if r := got["Documents/old"].Reason; !strings.Contains(r, "over a year ago") {
		t.Errorf("old folder reason = %q", r)
	}
	if w := got["Downloads/Foo.app"].What; !strings.Contains(w, "is installed in") {
		t.Errorf("installed app text = %q", w)
	}
}

func TestUnknownTranslatedPersonalFolder(t *testing.T) {
	home := t.TempDir()
	setHome(t, home)
	setPersonalMin(t, 2*mib)
	old := personalFolders
	personalFolders = func(h string) []string { return append(old(h), filepath.Join(h, "Dokumente")) }
	t.Cleanup(func() { personalFolders = old })
	tree(t, home, map[string]int{"Dokumente/Steuer/a.bin": 3 * mib})
	got := relPaths(t, home, unknown(t, nil, nil, 0))
	if want := []string{"Dokumente/Steuer"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q: the translated Documents folder is looked into, not offered whole", got, want)
	}
}

func TestUnknownOldProjectSuggestsMove(t *testing.T) {
	home := t.TempDir()
	setHome(t, home)
	tree(t, home, map[string]int{
		"code/old/.git/HEAD": 10,
		"code/old/data.bin":  3 * mib,
		"work/new/.git/HEAD": 10,
		"work/new/data.bin":  3 * mib,
	})
	age(t, filepath.Join(home, "code", "old"), time.Now().AddDate(-2, 0, 0))
	got := map[string]core.Recommendation{}
	for _, it := range unknown(t, nil, nil, 2*mib) {
		got[filepath.Base(it.Paths[0])] = it.Recommend
	}
	if got["old"] != core.RecMove || got["new"] != core.RecReview {
		t.Errorf("suggestions = %v; want old: move, new: review", got)
	}
}
