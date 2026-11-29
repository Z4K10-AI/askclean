package scan

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Z4K10-AI/askclean/internal/core"
)

func TestDescribeInstallers(t *testing.T) {
	home := t.TempDir()
	apps := filepath.Join(t.TempDir(), "Applications")
	if err := os.MkdirAll(filepath.Join(apps, "Notion Calendar.app"), 0o755); err != nil {
		t.Fatal(err)
	}
	oldApps, oldNow, oldCheck := appFolders, now, checkInstalledApps
	appFolders = func(string) []string { return []string{apps} }
	today := time.Date(2026, 11, 30, 12, 0, 0, 0, time.Local)
	now = func() time.Time { return today }
	checkInstalledApps = true
	t.Cleanup(func() { appFolders, now, checkInstalledApps = oldApps, oldNow, oldCheck })

	file := func(name string, age time.Duration) string {
		p := filepath.Join(home, "Downloads", name)
		writeFile(t, p, 1000)
		when := today.Add(-age)
		if err := os.Chtimes(p, when, when); err != nil {
			t.Fatal(err)
		}
		return p
	}
	item := func(rule, p string) core.Item {
		return core.Item{RuleID: rule, Title: filepath.Base(p), Paths: []string{p}, Category: core.CatInstaller,
			Recommend: core.RecDelete, What: "An installer or disk image you downloaded.", Reason: "rule reason"}
	}
	installed := file("Notion Calendar-1.139.0-universal.dmg", 400*24*time.Hour)
	recent := file("Figma-124.5.dmg", 30*24*time.Hour)
	stale := file("Zoom (1).pkg", 500*24*time.Hour)
	iso := file("ubuntu.iso", 10*24*time.Hour)
	winExe := file("setup.exe", 10*24*time.Hour)
	items := []core.Item{
		item("mac-installers-downloads", installed),
		item("mac-installers-downloads", recent),
		item("mac-installers-downloads", stale),
		item("mac-installers-downloads", iso),
		item("win-installers-downloads", winExe),
		{RuleID: "mac-user-logs", Paths: []string{installed}, What: "logs", Recommend: core.RecDelete}, // not an installer rule
	}
	DescribeInstallers(items, home)

	check := func(i int, rec core.Recommendation, inWhat, inReason string) {
		t.Helper()
		it := items[i]
		if it.Recommend != rec || !strings.Contains(it.What, inWhat) || !strings.Contains(it.Reason, inReason) {
			t.Errorf("%s: %v\n what:   %s\n reason: %s\nwant %v, what with %q, reason with %q", it.Title, it.Recommend, it.What, it.Reason, rec, inWhat, inReason)
		}
	}
	check(0, core.RecDelete, "Downloaded in October 2025", "Notion Calendar is installed")
	check(0, core.RecDelete, "already installed in", "no longer needed")
	check(1, core.RecKeep, "Downloaded in October 2026", "you may still want to install it")
	check(2, core.RecReview, "Downloaded in July 2025", "over a year ago")
	check(3, core.RecDelete, "Downloaded in November 2026", "rule reason") // .iso: no app to look for
	check(4, core.RecDelete, "Downloaded in November 2026", "rule reason") // Windows: date only
	if items[5].What != "logs" {
		t.Errorf("a non-installer item was changed: %q", items[5].What)
	}

	// Elsewhere than macOS only the date is added.
	checkInstalledApps = false
	other := []core.Item{item("mac-installers-downloads", recent)}
	DescribeInstallers(other, home)
	if other[0].Recommend != core.RecDelete || other[0].Reason != "rule reason" || !strings.Contains(other[0].What, "Downloaded in October 2026") {
		t.Errorf("without the app check: %v %q %q", other[0].Recommend, other[0].What, other[0].Reason)
	}
}
