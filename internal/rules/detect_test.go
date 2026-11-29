package rules

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Z4K10-AI/askclean/internal/core"
)

const plist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Build Version</key>
	<string>21E236</string>
	<key>Device Name</key>
	<string>Sam's iPhone</string>
	<key>Last Backup Date</key>
	<date>2024-03-02T10:11:12Z</date>
</dict>
</plist>
`

func TestDetectMacOS(t *testing.T) {
	h := fakeEnv(t)
	old := foldCase
	foldCase = true
	defer func() { foldCase = old }()

	write(t, h+"/Library/Developer/Xcode/DerivedData/App-abc/Build/x.o", 100_000)
	write(t, h+"/Library/Developer/Xcode/iOS DeviceSupport/17.1 (21B80)/Symbols/a", 50_000)
	write(t, h+"/Library/Caches/Google/Chrome/Default/Cache/data", 60_000)
	write(t, h+"/Library/Caches/Google/Earth/data", 10_000) // under an excluded folder: not reported
	write(t, h+"/Library/Caches/com.example.app/data", 70_000)
	write(t, h+"/Library/Caches/com.apple.Safari/data", 20_000)
	write(t, h+"/Library/Caches/com.github.Electron.ShipIt/update.zip", 30_000)
	write(t, h+"/Library/Caches/Homebrew/downloads/x.tar.gz", 40_000)
	write(t, h+"/Library/Caches/JetBrains/IntelliJIdea2024.1/caches/x", 45_000)
	write(t, h+"/Library/Caches/pypoetry/virtualenvs/proj/x", 15_000)
	write(t, h+"/Downloads/Tool.DMG", 80_000)
	write(t, h+"/Downloads/Setup.pkg", 5_000)
	write(t, h+"/Downloads/notes.txt", 90_000)
	write(t, h+"/Downloads/photos.zip", 90_000)
	write(t, h+"/.android/avd/Pixel_7.avd/userdata.img", 120_000)
	write(t, h+"/.android/avd/Pixel_7.ini", 100)
	write(t, h+"/Library/Logs/AppLogs/log.txt", 8_000)
	write(t, h+"/Library/Logs/other.log", 8_000)
	write(t, h+"/.Trash/old.mov", 9_000)
	backup := h + "/Library/Application Support/MobileSync/Backup/00008030-001A"
	write(t, backup+"/Manifest.db", 25_000)
	if err := os.WriteFile(filepath.FromSlash(backup+"/Info.plist"), []byte(plist), 0o644); err != nil {
		t.Fatal(err)
	}
	write(t, h+"/.cache/huggingface/hub/models--org--model/blobs/x", 35_000)
	write(t, h+"/.cache/huggingface/token", 10)
	write(t, h+"/.cache/uv/wheels/x", 12_000)
	write(t, h+"/.cache/pre-commit/repo/x", 11_000)
	write(t, h+"/go/pkg/mod/github.com/x/y.go", 13_000)
	write(t, h+"/Library/Application Support/Claude/vm_bundles/vm.img", 14_000)

	items := detectAll(t, Options{Home: h, MaxDepth: -1}, CatalogFor("darwin"), nil)

	tests := []struct {
		rule, title, group string
		paths              []string
	}{
		{"mac-xcode-deriveddata", "Xcode build cache (DerivedData)", "", []string{"/Library/Developer/Xcode/DerivedData"}},
		{"mac-xcode-device-support", "iOS 17.1 (21B80)", "Xcode device support", []string{"/Library/Developer/Xcode/iOS DeviceSupport/17.1 (21B80)"}},
		{"mac-chrome-cache", "Chrome cache", "", []string{"/Library/Caches/Google/Chrome"}},
		{"mac-apple-caches", "com.apple.Safari cache", "macOS caches", []string{"/Library/Caches/com.apple.Safari"}},
		{"mac-updater-leftovers", "com.github.Electron.ShipIt", "App updater leftovers", []string{"/Library/Caches/com.github.Electron.ShipIt"}},
		{"mac-homebrew-cache", "Homebrew downloads", "", []string{"/Library/Caches/Homebrew"}},
		{"mac-jetbrains-caches", "IntelliJIdea2024.1 caches", "JetBrains IDE caches", []string{"/Library/Caches/JetBrains/IntelliJIdea2024.1"}},
		{"mac-poetry-cache", "Poetry cache and virtual environments", "", []string{"/Library/Caches/pypoetry"}},
		{"mac-android-emulators", "Pixel_7.avd", "Android emulators", []string{"/.android/avd/Pixel_7.avd"}},
		{"mac-user-logs", "App logs", "", []string{"/Library/Logs/AppLogs", "/Library/Logs/other.log"}},
		{"mac-trash", "Trash", "", []string{"/.Trash"}},
		{"mac-ios-backups", "Sam's iPhone (backup from 2024-03-02)", "iPhone and iPad backups", []string{"/Library/Application Support/MobileSync/Backup/00008030-001A"}},
		{"mac-huggingface-hub", "org/model (model)", "Hugging Face downloads", []string{"/.cache/huggingface/hub/models--org--model"}},
		{"mac-uv-cache", "uv package cache", "", []string{"/.cache/uv"}},
		{"mac-tool-caches", "pre-commit cache", "Tool caches", []string{"/.cache/pre-commit"}},
		{"mac-go-modcache", "Go module cache", "", []string{"/go/pkg/mod"}},
		{"mac-claude-vm", "Claude desktop app sandbox VM", "", []string{"/Library/Application Support/Claude/vm_bundles"}},
	}
	for _, tc := range tests {
		it := one(t, items, tc.rule)
		var want []string
		for _, p := range tc.paths {
			want = append(want, filepath.FromSlash(h+p))
		}
		if it.Title != tc.title || it.Group != tc.group || !slices.Equal(it.Paths, want) {
			t.Errorf("%s: got title %q group %q paths %v; want %q %q %v", tc.rule, it.Title, it.Group, it.Paths, tc.title, tc.group, want)
		}
		if it.Size <= 0 || it.Files <= 0 {
			t.Errorf("%s: size %d files %d", tc.rule, it.Size, it.Files)
		}
	}

	inst := byRule(items)["mac-installers-downloads"]
	if got := titles(inst); !slices.Equal(got, []string{"Tool.DMG", "Setup.pkg"}) {
		t.Errorf("installers = %v, want [Tool.DMG Setup.pkg] (biggest first)", got)
	}
	for _, it := range inst {
		if it.Group != "Installers in Downloads" || it.Category != core.CatInstaller || it.Recommend != core.RecDelete {
			t.Errorf("installer item %q has wrong fields: %+v", it.Title, it)
		}
	}
	for _, p := range []string{"/Downloads/notes.txt", "/Downloads/photos.zip", "/.cache/huggingface/token", "/.cache/huggingface",
		"/Library/Caches/Google", "/Library/Caches/Google/Earth", "/.android/avd/Pixel_7.ini"} {
		if hasPath(items, filepath.FromSlash(h+p)) {
			t.Errorf("%s must not be reported", p)
		}
	}
	app := byRule(items)["mac-app-caches"]
	if got := titles(app); !slices.Equal(got, []string{"com.example.app cache"}) {
		t.Errorf("generic app caches = %v, want only com.example.app (specific rules explain the rest)", got)
	}
	mod := one(t, items, "mac-go-modcache")
	if !mod.AdviceOnly || mod.Recommend != core.RecAdvice || !strings.Contains(mod.Advice, "go clean -modcache") {
		t.Errorf("Go module cache must be advice-only with the go command: %+v", mod)
	}
	if one(t, items, "mac-xcode-deriveddata").Key != "mac-xcode-deriveddata|"+filepath.FromSlash(h+"/Library/Developer/Xcode/DerivedData") {
		t.Error("Key must be RuleID|first path")
	}
}

func TestDetectLinux(t *testing.T) {
	h := fakeEnv(t)
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)

	write(t, cache+"/pip/http/x", 20_000)
	write(t, cache+"/someapp/x", 30_000)
	write(t, cache+"/JetBrains/PyCharm2024.2/x", 25_000)
	write(t, cache+"/thumbnails/large/a.png", 5_000)
	write(t, cache+"/google-chrome/Default/Cache/x", 40_000)
	write(t, h+"/.cache/pip/x", 50_000) // ignored: XDG_CACHE_HOME points elsewhere
	write(t, h+"/.local/share/Trash/files/old.iso", 7_000)
	write(t, h+"/.var/app/org.gimp.GIMP/cache/x", 9_000)
	write(t, h+"/.npm/_cacache/content-v2/x", 11_000)
	write(t, h+"/.gradle/caches/modules-2/x", 12_000)
	write(t, h+"/.m2/repository/org/x.jar", 13_000)
	write(t, h+"/.cargo/registry/cache/x.crate", 14_000)
	write(t, h+"/.cargo/git/checkouts/x", 1_000)
	write(t, h+"/.cargo/bin/rg", 15_000) // installed tool: never reported
	write(t, h+"/Android/Sdk/system-images/android-34/google_apis/x", 16_000)
	write(t, h+"/.ollama/models/blobs/x", 17_000)
	write(t, h+"/.config/user-dirs.dirs", 0)
	if err := os.WriteFile(filepath.Join(h, ".config", "user-dirs.dirs"), []byte("XDG_DOWNLOAD_DIR=\"$HOME/Telechargements\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	write(t, h+"/Telechargements/app.deb", 6_000)
	write(t, h+"/Telechargements/tool.AppImage", 8_000)
	write(t, h+"/Telechargements/backup.tar.gz", 9_000)
	write(t, h+"/Downloads/other.deb", 9_000) // not the configured Downloads folder
	write(t, sysRoot+"/var/cache/apt/archives/x.deb", 18_000)
	write(t, sysRoot+"/var/log/journal/abc/system.journal", 19_000)

	items := detectAll(t, Options{Home: h, MaxDepth: -1}, CatalogFor("linux"), nil)

	want := map[string]string{
		"unix-pip-cache":             filepath.Join(cache, "pip"),
		"unix-app-caches":            filepath.Join(cache, "someapp"),
		"unix-jetbrains-caches":      filepath.Join(cache, "JetBrains", "PyCharm2024.2"),
		"unix-thumbnails":            filepath.Join(cache, "thumbnails"),
		"unix-chrome-cache":          filepath.Join(cache, "google-chrome"),
		"unix-trash":                 filepath.Join(h, ".local", "share", "Trash"),
		"unix-flatpak-app-caches":    filepath.Join(h, ".var", "app", "org.gimp.GIMP", "cache"),
		"unix-npm-cache":             filepath.Join(h, ".npm", "_cacache"),
		"unix-gradle-caches":         filepath.Join(h, ".gradle", "caches"),
		"unix-maven-repository":      filepath.Join(h, ".m2", "repository"),
		"unix-cargo-downloads":       filepath.Join(h, ".cargo", "git"),
		"unix-android-system-images": filepath.Join(h, "Android", "Sdk", "system-images", "android-34"),
		"unix-ollama-models":         filepath.Join(h, ".ollama", "models"),
		"unix-installers-downloads":  filepath.Join(h, "Telechargements", "app.deb"),
		"unix-appimages-downloads":   filepath.Join(h, "Telechargements", "tool.AppImage"),
		"linux-apt-cache":            filepath.Join(sysRoot, "var", "cache", "apt", "archives"),
		"linux-journal":              filepath.Join(sysRoot, "var", "log", "journal"),
	}
	for rule, first := range want {
		it := one(t, items, rule)
		if it.Paths[0] != first {
			t.Errorf("%s: first path %q, want %q", rule, it.Paths[0], first)
		}
	}
	if got := one(t, items, "unix-flatpak-app-caches").Title; got != "org.gimp.GIMP cache" {
		t.Errorf("flatpak title = %q", got)
	}
	if got := one(t, items, "unix-android-system-images").Title; got != "android-34 system images" {
		t.Errorf("system image title = %q", got)
	}
	if got := len(one(t, items, "unix-cargo-downloads").Paths); got != 2 {
		t.Errorf("cargo item has %d paths, want registry and git", got)
	}
	for _, p := range []string{h + "/.cache/pip", h + "/.cargo/bin", h + "/Telechargements/backup.tar.gz", h + "/Downloads/other.deb", cache + "/JetBrains"} {
		if hasPath(items, filepath.FromSlash(p)) {
			t.Errorf("%s must not be reported", p)
		}
	}
	if it := one(t, items, "linux-apt-cache"); !it.AdviceOnly || !strings.Contains(it.Advice, "sudo apt clean") {
		t.Errorf("apt cache must be advice-only: %+v", it)
	}
}

func TestDetectWindows(t *testing.T) {
	for _, setLocal := range []bool{false, true} {
		name := "LOCALAPPDATA unset"
		if setLocal {
			name = "LOCALAPPDATA set"
		}
		t.Run(name, func(t *testing.T) {
			h := fakeEnv(t)
			modTimesOnly(t)
			local := filepath.Join(h, "AppData", "Local")
			if setLocal {
				local = filepath.Join(t.TempDir(), "Local")
				t.Setenv("LOCALAPPDATA", local)
			}
			drive := t.TempDir()
			t.Setenv("SystemDrive", drive)
			steam := t.TempDir()
			t.Setenv("ProgramFiles(x86)", steam)

			write(t, local+"/Temp/a.tmp", 10_000)
			write(t, local+"/Temp/sub/b.tmp", 10_000)
			write(t, local+"/Temp/Temp1_report.zip/report.docx", 10_000) // opened from a zip today
			write(t, local+"/Temp/olddir/deep/edited.tmp", 10_000)
			oldTimes(t, local+"/Temp/a.tmp", local+"/Temp/sub", local+"/Temp/olddir")
			// Edited in place today, deep inside: no folder's time changes.
			write(t, local+"/Temp/olddir/deep/edited.tmp", 10_000)
			write(t, local+"/Google/Chrome/User Data/Default/Cache/Cache_Data/x", 20_000)
			write(t, local+"/Google/Chrome/User Data/Default/Code Cache/js/x", 5_000)
			write(t, local+"/Google/Chrome/User Data/Profile 1/Cache/Cache_Data/x", 20_000)
			write(t, local+"/Google/Chrome/User Data/Default/History", 30_000) // not a cache
			write(t, local+"/npm-cache/_cacache/x", 9_000)
			write(t, local+"/CrashDumps/app.exe.123.dmp", 7_000)
			write(t, local+"/Microsoft/Windows/Explorer/thumbcache_256.db", 6_000)
			write(t, local+"/Packages/CanonicalGroupLimited.Ubuntu_79rhkp1fndgsc/LocalState/ext4.vhdx", 40_000)
			write(t, local+"/JetBrains/Rider2024.1/caches/x", 4_000)
			write(t, local+"/JetBrains/Toolbox/apps/x", 50_000) // installed IDEs: never reported
			write(t, h+"/AppData/Roaming/Code/CachedData/x", 3_000)
			write(t, h+"/.nuget/packages/newtonsoft.json/x", 8_000)
			write(t, h+"/Downloads/setup.exe", 11_000)
			write(t, h+"/Downloads/report.docx", 11_000)
			write(t, drive+"/$Recycle.Bin/S-1-5-21/$R123.txt", 2_000)
			write(t, steam+"/Steam/steamapps/common/Game/game.exe", 60_000)

			items := detectAll(t, Options{Home: h, MaxDepth: -1}, CatalogFor("windows"), nil)

			temp := one(t, items, "win-temp")
			if !slices.Equal(temp.Paths, []string{filepath.Join(local, "Temp", "a.tmp"), filepath.Join(local, "Temp", "sub")}) {
				t.Errorf("temp paths = %v: must be the old contents only, never the Temp folder itself", temp.Paths)
			}
			chrome := one(t, items, "win-chrome-cache")
			if len(chrome.Paths) != 3 || chrome.Title != "Chrome cache" {
				t.Errorf("chrome item = %q %v, want 3 cache folders in one item", chrome.Title, chrome.Paths)
			}
			wsl := one(t, items, "win-wsl-disks")
			if wsl.Title != "CanonicalGroupLimited.Ubuntu (WSL disk)" || !wsl.AdviceOnly {
				t.Errorf("wsl item = %+v", wsl)
			}
			for _, rule := range []string{"win-npm-cache", "win-crash-dumps", "win-thumbnail-cache", "win-jetbrains-caches",
				"win-vscode-caches", "win-nuget-packages", "win-installers-downloads", "win-recycle-bin", "win-steam-games"} {
				one(t, items, rule)
			}
			for _, p := range []string{local + "/Temp", local + "/Google/Chrome/User Data/Default/History", local + "/JetBrains/Toolbox", h + "/Downloads/report.docx"} {
				if hasPath(items, filepath.FromSlash(p)) {
					t.Errorf("%s must not be reported", p)
				}
			}
		})
	}
}

func TestDuplicatesAndNesting(t *testing.T) {
	h := fakeEnv(t)
	write(t, h+"/a/b/c/x", 10_000)
	write(t, h+"/a/y", 10_000)
	write(t, h+"/c/d/e/x", 10_000)
	write(t, h+"/c/f/x", 10_000)
	write(t, h+"/g/h/x", 10_000)
	write(t, h+"/g/z", 10_000)
	write(t, h+"/k/x", 10_000)
	rule := func(id string, each bool, paths ...string) Rule {
		r := Rule{ID: id, Title: id, OS: []string{runtime.GOOS}, Paths: paths, Each: each,
			Category: core.CatCache, What: "w.", Effect: "e.", Reason: "r."}
		if each {
			r.Group = id
		}
		return r
	}
	cat := []Rule{
		rule("first", false, "~/a"),
		rule("same-path", false, "~/a"),
		rule("inside", false, "~/a/b/c"),
		rule("each", true, "~/c/*"),
		rule("deeper", false, "~/c/d/e"),
		rule("pattern-twice", false, "~/c/f", "~/c/f"),
		rule("own-nesting", false, "~/g", "~/g/h"),
		rule("dup1", false, "~/k"),
		rule("dup2", false, "~/k"),
	}
	items := detectAll(t, Options{Home: h, MaxDepth: -1}, cat, nil)
	got := byRule(items)
	// A match that holds a place another rule looks at more closely is
	// left to that rule: its own explanation must not be covered up.
	if len(got["first"]) != 0 || len(got["same-path"]) != 0 || len(got["inside"]) != 1 {
		t.Errorf("~/a holds the place of rule inside, so only inside may report: %v", titles(items))
	}
	if ts := titles(got["each"]); !slices.Equal(ts, []string{"f"}) || len(got["deeper"]) != 1 {
		t.Errorf("each = %v, deeper = %v: ~/c/d holds deeper's place, so want each [f] and deeper", ts, titles(got["deeper"]))
	}
	if len(got["pattern-twice"]) != 0 {
		t.Errorf("a path already reported by an earlier rule must not come back: %v", titles(items))
	}
	// The same path twice: the first rule wins. Nesting inside one rule:
	// the outer path covers the inner one.
	if len(got["dup1"]) != 1 || len(got["dup2"]) != 0 {
		t.Errorf("the first rule must win a path found twice: %v", titles(items))
	}
	own := one(t, items, "own-nesting")
	if !slices.Equal(own.Paths, []string{filepath.Join(h, "g")}) || own.Size < 20_000 {
		t.Errorf("own-nesting = %v (%d bytes), want ~/g only, including ~/g/h", own.Paths, own.Size)
	}
}

func TestMinSize(t *testing.T) {
	h := fakeEnv(t)
	write(t, h+"/big/x", 300_000)
	write(t, h+"/small/x", 10_000)
	mkdir(t, h+"/empty")
	r := func(id, path string, min int64) Rule {
		return Rule{ID: id, Title: id, OS: []string{runtime.GOOS}, Paths: []string{path}, MinSize: min,
			Category: core.CatCache, What: "w.", Effect: "e.", Reason: "r."}
	}
	ids := func(items []core.Item) []string {
		var out []string
		for _, it := range items {
			out = append(out, it.RuleID)
		}
		return out
	}
	cat := []Rule{r("big", "~/big", 0), r("small", "~/small", 0), r("empty", "~/empty", 0)}
	run := func(min int64, cat []Rule) []string {
		items, err := detectWith(context.Background(), Options{Home: h, MaxDepth: -1, MinSize: min}, cat, nil)
		if err != nil {
			t.Fatal(err)
		}
		return ids(items)
	}
	if got := run(100_000, cat); !slices.Equal(got, []string{"big"}) {
		t.Errorf("MinSize 100 kB: %v", got)
	}
	if got := run(0, cat); len(got) != 0 {
		t.Errorf("default MinSize 50 MB must hide tiny items: %v", got)
	}
	if got := run(-1, cat); !slices.Equal(got, []string{"big", "small"}) {
		t.Errorf("negative MinSize shows everything not empty: %v", got)
	}
	override := []Rule{r("big", "~/big", 0), r("small", "~/small", 1)}
	if got := run(100_000, override); !slices.Equal(got, []string{"big", "small"}) {
		t.Errorf("a rule's own MinSize must win: %v", got)
	}
}

func TestSymlinksAreNeverReported(t *testing.T) {
	h := fakeEnv(t)
	outside := t.TempDir()
	write(t, outside+"/huge/x", 500_000)
	write(t, outside+"/Xcode/DerivedData/App/x", 500_000)
	write(t, outside+"/real.dmg", 500_000)
	symlink(t, filepath.Join(outside, "huge"), filepath.Join(h, "Library", "Caches", "linked"))
	symlink(t, outside, filepath.Join(h, "Library", "Developer"))
	symlink(t, filepath.Join(outside, "real.dmg"), filepath.Join(h, "Downloads", "link.dmg"))
	write(t, h+"/Library/Caches/real/x", 10_000)
	symlink(t, filepath.Join(outside, "huge"), filepath.Join(h, "Library", "Caches", "real", "inner-link"))

	items := detectAll(t, Options{Home: h, MaxDepth: -1}, CatalogFor("darwin"), nil)
	for _, it := range items {
		for _, p := range it.Paths {
			if strings.HasPrefix(p, outside) || strings.Contains(p, "linked") || strings.Contains(p, "Developer") || strings.HasSuffix(p, "link.dmg") {
				t.Errorf("reported a symlink or its target: %s", p)
			}
		}
	}
	real := one(t, items, "mac-app-caches")
	if real.Size >= 500_000 {
		t.Errorf("measured through a symlink: size %d", real.Size)
	}
}

func TestUnreadableFolders(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs Unix permissions and a non-root user")
	}
	h := fakeEnv(t)
	write(t, h+"/locked-advice/x", 10_000)
	write(t, h+"/locked-plain/x", 10_000)
	write(t, h+"/partial/ok", 200_000)
	write(t, h+"/partial/locked/x", 10_000)
	for _, d := range []string{"locked-advice", "locked-plain", "partial/locked"} {
		p := filepath.Join(h, filepath.FromSlash(d))
		if err := os.Chmod(p, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(p, 0o755) })
	}
	r := func(id, path string, adviceOnly bool) Rule {
		rule := Rule{ID: id, Title: id, OS: []string{runtime.GOOS}, Paths: []string{path},
			Category: core.CatCache, What: "w.", Effect: "e.", Reason: "r.", Advice: "Do the thing.", AdviceOnly: adviceOnly}
		if adviceOnly {
			rule.Recommend = core.RecAdvice
		}
		return rule
	}
	cat := []Rule{r("advice", "~/locked-advice", true), r("plain", "~/locked-plain", false), r("partial", "~/partial", false)}
	items, err := detectWith(context.Background(), Options{Home: h, MaxDepth: -1, MinSize: 100_000}, cat, nil)
	if err != nil {
		t.Fatal(err)
	}
	checkItems(t, items)
	got := byRule(items)
	if len(got["plain"]) != 0 {
		t.Error("an unreadable folder that askclean would delete itself must not be offered")
	}
	adv := one(t, items, "advice")
	if adv.Size != -1 || !strings.HasPrefix(adv.Advice, "Do the thing. ") || !strings.Contains(adv.Advice, "size is unknown") {
		t.Errorf("unreadable advice-only item: size %d advice %q", adv.Size, adv.Advice)
	}
	part := one(t, items, "partial")
	if !strings.Contains(part.Advice, "could not be read") {
		t.Errorf("partly readable item must say so: %q", part.Advice)
	}
	if items[len(items)-1].RuleID != "advice" {
		t.Error("unknown sizes sort last")
	}
}

func TestCancellation(t *testing.T) {
	h := fakeEnv(t)
	for i := range 30 {
		write(t, filepath.Join(h, "Library", "Caches", "app"+string(rune('a'+i%26))+string(rune('a'+i/26)), "x"), 1_000)
	}
	write(t, h+"/code/web/package.json", 10)
	write(t, h+"/code/web/node_modules/x", 1_000)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := detectWith(ctx, Options{Home: h, MinSize: -1}, CatalogFor("darwin"), ProjectRules()); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled before start: err = %v", err)
	}

	for _, during := range []string{"checking", "looking for project folders"} {
		ctx, cancel := context.WithCancel(context.Background())
		opt := Options{Home: h, MinSize: -1, Progress: func(s string) {
			if strings.HasPrefix(s, during) {
				cancel()
			}
		}}
		items, err := detectWith(ctx, opt, CatalogFor("darwin"), ProjectRules())
		if !errors.Is(err, context.Canceled) || items != nil {
			t.Errorf("cancelled while %q: items %d, err = %v", during, len(items), err)
		}
		cancel()
	}

	ctx, cancel = context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel()
	time.Sleep(time.Millisecond)
	if _, err := Detect(ctx, Options{Home: h}); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Detect after deadline: err = %v", err)
	}
}

func TestProgressIsSerialAndInformative(t *testing.T) {
	h := fakeEnv(t)
	for i := range 40 {
		write(t, filepath.Join(h, "Library", "Caches", "app"+string(rune('a'+i%26))+string(rune('a'+i/26)), "x"), 1_000)
	}
	write(t, h+"/Library/Developer/Xcode/DerivedData/x", 1_000)
	var inFlight, maxInFlight atomic.Int32
	var msgs []string
	opt := Options{Home: h, MinSize: -1, MaxDepth: -1, Progress: func(s string) {
		n := inFlight.Add(1)
		if n > maxInFlight.Load() {
			maxInFlight.Store(n)
		}
		msgs = append(msgs, s)
		time.Sleep(50 * time.Microsecond)
		inFlight.Add(-1)
	}}
	if _, err := detectWith(context.Background(), opt, CatalogFor("darwin"), nil); err != nil {
		t.Fatal(err)
	}
	if maxInFlight.Load() > 1 {
		t.Error("Progress was called concurrently")
	}
	if !slices.Contains(msgs, "checking Xcode build cache (DerivedData)") {
		t.Errorf("progress messages = %v", msgs)
	}
}

func TestDetectUsesRunningOS(t *testing.T) {
	h := fakeEnv(t)
	write(t, h+"/.npm/_cacache/x", 1_000)
	items, err := Detect(context.Background(), Options{Home: h, MinSize: -1, MaxDepth: -1})
	if err != nil {
		t.Fatal(err)
	}
	checkItems(t, items)
	prefix := map[string]string{"darwin": "mac-", "windows": "win-"}[runtime.GOOS]
	if prefix == "" {
		prefix = "unix-"
	}
	if runtime.GOOS != "windows" {
		one(t, items, prefix+"npm-cache")
	}
}

func TestNoHome(t *testing.T) {
	fakeEnv(t)
	items, err := detectWith(context.Background(), Options{MinSize: -1}, CatalogFor("darwin"), ProjectRules())
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 0 {
		t.Errorf("without a home folder nothing home-relative can match: %v", titles(items))
	}
}

func TestBroadVariableIsIgnored(t *testing.T) {
	h := fakeEnv(t)
	write(t, h+"/Documents/thesis.pdf", 10_000)
	write(t, h+"/.cache/tool/x", 10_000)
	t.Setenv("XDG_CACHE_HOME", h)
	items := detectAll(t, Options{Home: h, MaxDepth: -1}, CatalogFor("linux"), nil)
	if hasPath(items, filepath.Join(h, "Documents")) {
		t.Fatal("XDG_CACHE_HOME=$HOME made Documents look like a cache")
	}
	one(t, items, "unix-app-caches")
}
