package scan

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Z4K10-AI/askclean/internal/core"
)

func TestUnusedApps(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, map[string]int{
		"Old.app/Contents/MacOS/old":     3 * mib,
		"Recent.app/Contents/MacOS/new":  3 * mib,
		"Never.app/Contents/MacOS/never": 3 * mib,
		"Unknown.app/Contents/MacOS/x":   3 * mib,
		"Tiny.app/Contents/MacOS/tiny":   100 * kib,
		"Locked.app/Contents/MacOS/sys":  3 * mib,
		"Folder/Contents/f":              3 * mib,
	})
	symlinkOrSkip(t, filepath.Join(dir, "Old.app"), filepath.Join(dir, "Link.app"))
	ago := func(days int) time.Time { return time.Now().AddDate(0, 0, -days) }
	dates := func(_ context.Context, app string) (used, added time.Time) {
		switch filepath.Base(app) {
		case "Old.app", "Tiny.app", "Locked.app", "Link.app":
			return ago(400), ago(900)
		case "Recent.app":
			return ago(7), ago(900)
		case "Never.app":
			return time.Time{}, ago(300)
		}
		return time.Time{}, time.Time{} // Spotlight knows nothing
	}
	system := func(app string) bool { return filepath.Base(app) == "Locked.app" }
	items, err := unusedApps(context.Background(), []string{dir, filepath.Join(dir, "missing")}, 2*mib, dates, system)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, it := range items {
		got = append(got, filepath.Base(it.Paths[0]))
		if it.Recommend != core.RecReview || it.Category != core.CatApp {
			t.Errorf("%s: suggestion %v, category %v", it.Title, it.Recommend, it.Category)
		}
	}
	slices.Sort(got)
	if want := []string{"Never.app", "Old.app"}; !slices.Equal(got, want) {
		t.Fatalf("listed %q, want %q", got, want)
	}
	for _, it := range items {
		if filepath.Base(it.Paths[0]) == "Never.app" && !strings.Contains(it.What, "no record of it being opened") {
			t.Errorf("Never.app text = %q", it.What)
		}
	}
}
