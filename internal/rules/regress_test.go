package rules

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Z4K10-AI/askclean/internal/core"
)

// Regression tests for problems found in review. Each one says what went
// wrong before.

// On Windows %LOCALAPPDATA%\JetBrains also holds installed programs
// (ReSharper in Installations) and settings (Shared). They were offered as
// a safe cache; only the per-version IDE folders may be.
func TestJetBrainsProgramsAreNotACache(t *testing.T) {
	h := fakeEnv(t)
	local := h + "/AppData/Local/JetBrains"
	write(t, local+"/Installations/ReSharperHost/JetBrains.ReSharper.dll", 20_000)
	write(t, local+"/Shared/vAny/GlobalSettingsStorage.DotSettings", 2_000)
	write(t, local+"/Transient/ReSharperPlatformVs17/x", 2_000)
	write(t, local+"/Toolbox/apps/x", 2_000)
	write(t, local+"/Rider2024.1/caches/x", 4_000)
	write(t, local+"/Rider2025.2/caches/x", 4_000)
	items := detectAll(t, Options{Home: h, MaxDepth: -1}, CatalogFor("windows"), nil)
	got := titles(byRule(items)["win-jetbrains-caches"])
	slices.Sort(got)
	if want := []string{"Rider2024.1 caches", "Rider2025.2 caches"}; !slices.Equal(got, want) {
		t.Errorf("JetBrains items = %v, want %v", got, want)
	}
	for _, p := range []string{"Installations", "Shared", "Transient", "Toolbox"} {
		if hasPath(items, filepath.Join(filepath.FromSlash(local), p)) {
			t.Errorf("%s must never be reported", p)
		}
	}
}

// The IDE "system" folder holds Local History, the record people use to get
// back lost edits. It was called a pure cache, safe to delete, even for the
// version in use.
func TestIDEFoldersWarnAboutLocalHistory(t *testing.T) {
	h := fakeEnv(t)
	old := foldCase
	foldCase = true
	defer func() { foldCase = old }()
	jb := h + "/Library/Caches/JetBrains"
	write(t, jb+"/IntelliJIdea2025.2/LocalHistory/changes.storageData", 4_000)
	write(t, jb+"/IntelliJIdea2026.2/LocalHistory/changes.storageData", 4_000)
	write(t, jb+"/PyCharm2024.1/caches/x", 4_000) // the only PyCharm: probably in use
	as := h + "/Library/Caches/Google"
	write(t, as+"/AndroidStudio4.2/x", 4_000)
	write(t, as+"/AndroidStudio2024.1/x", 4_000)
	items := detectAll(t, Options{Home: h, MaxDepth: -1}, CatalogFor("darwin"), nil)

	want := map[string]bool{ // title -> is the newest of its IDE
		"IntelliJIdea2025.2 caches": false, "IntelliJIdea2026.2 caches": true, "PyCharm2024.1 caches": true,
		"AndroidStudio4.2 caches": false, "AndroidStudio2024.1 caches": true,
	}
	seen := 0
	for _, it := range items {
		newest, ok := want[it.Title]
		if !ok {
			continue
		}
		seen++
		if !strings.Contains(it.Effect, "Local History") {
			t.Errorf("%s: Effect does not say Local History is lost: %q", it.Title, it.Effect)
		}
		if newest && (it.Risk != core.RiskCaution || it.Recommend != core.RecReview) {
			t.Errorf("%s is the version in use: got %v / %v, want caution / review", it.Title, it.Risk, it.Recommend)
		}
		if !newest && (it.Risk != core.RiskSafe || it.Recommend != core.RecDelete) {
			t.Errorf("%s is left over from an upgrade: got %v / %v, want safe / delete", it.Title, it.Risk, it.Recommend)
		}
	}
	if seen != len(want) {
		t.Errorf("found %d of %d IDE folders: %v", seen, len(want), titles(items))
	}
}

func TestIDEVersion(t *testing.T) {
	cases := []struct {
		name, app string
		ver       []int
	}{
		{"IntelliJIdea2025.2", "IntelliJIdea", []int{2025, 2}},
		{"PyCharmCE2024.3", "PyCharmCE", []int{2024, 3}},
		{"AndroidStudio4.2", "AndroidStudio", []int{4, 2}},
		{"AndroidStudioPreview2024.2.1", "AndroidStudioPreview", []int{2024, 2, 1}},
		{"AndroidStudio", "AndroidStudio", nil},
		{"Toolbox", "Toolbox", nil},
	}
	for _, c := range cases {
		app, ver := ideVersion(c.name)
		if app != c.app || !slices.Equal(ver, c.ver) {
			t.Errorf("ideVersion(%q) = %q %v, want %q %v", c.name, app, ver, c.app, c.ver)
		}
	}
}

// Without Full Disk Access macOS lets a terminal see the iPhone backup
// folder but not list it. The backups (often the biggest thing on a Mac)
// then disappeared without a word, and so did Mail's attachment copies.
func TestLockedFoldersAreShownWithAdvice(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs Unix permissions and a non-root user")
	}
	h := fakeEnv(t)
	backup := h + "/Library/Application Support/MobileSync/Backup"
	mail := h + "/Library/Containers/com.apple.mail/Data/Library/Mail Downloads"
	write(t, backup+"/00008030-001A/Manifest.db", 25_000)
	write(t, mail+"/x/report.pdf", 25_000)
	for _, d := range []string{backup, mail} {
		p := filepath.FromSlash(d)
		if err := os.Chmod(p, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(p, 0o755) })
	}
	items := detectAll(t, Options{Home: h, MaxDepth: -1, MinSize: 100_000}, CatalogFor("darwin"), nil)
	for rule, path := range map[string]string{"mac-ios-backups": backup, "mac-mail-downloads": mail} {
		it := one(t, items, rule)
		if !slices.Equal(it.Paths, []string{filepath.FromSlash(path)}) || it.Size != -1 || !it.AdviceOnly || it.Recommend != core.RecAdvice {
			t.Errorf("%s: paths %v size %d advice-only %v: want the locked folder, size unknown, advice only", rule, it.Paths, it.Size, it.AdviceOnly)
		}
		if !strings.Contains(it.Advice, "Full Disk Access") {
			t.Errorf("%s: advice must explain Full Disk Access: %q", rule, it.Advice)
		}
	}
	if it := one(t, items, "mac-ios-backups"); it.Title != "iPhone and iPad backups" {
		t.Errorf("locked backups title = %q", it.Title)
	}
}

// A rule without Unreadable advice still hides a folder it cannot list:
// nobody is asked about something askclean cannot see.
func TestLockedFolderWithoutAdviceStaysHidden(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs Unix permissions and a non-root user")
	}
	h := fakeEnv(t)
	write(t, h+"/locked/inner/x", 10_000)
	p := filepath.Join(h, "locked")
	if err := os.Chmod(p, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(p, 0o755) })
	r := Rule{ID: "each", Title: "each", Group: "each", Each: true, OS: []string{runtime.GOOS}, Paths: []string{"~/locked/*"},
		Category: core.CatCache, What: "w.", Effect: "e.", Reason: "r."}
	if items := detectAll(t, Options{Home: h, MaxDepth: -1}, []Rule{r}, nil); len(items) != 0 {
		t.Errorf("got %v", titles(items))
	}
}

// Every Python virtual environment under the home folder was one item, so
// keeping the one of the project in use meant keeping them all.
func TestVirtualEnvironmentsArePerProject(t *testing.T) {
	h := fakeEnv(t)
	write(t, h+"/code/active/requirements.txt", 10)
	write(t, h+"/code/active/.venv/pyvenv.cfg", 10)
	write(t, h+"/code/active/.venv/lib/x", 20_000)
	write(t, h+"/Documents/thesis/venv/pyvenv.cfg", 10)
	write(t, h+"/Documents/thesis/venv/lib/x", 30_000)
	write(t, h+"/code/a/package.json", 10)
	write(t, h+"/code/a/node_modules/x", 1_000)
	write(t, h+"/code/b/package.json", 10)
	write(t, h+"/code/b/node_modules/x", 1_000)
	items := detectAll(t, Options{Home: h}, nil, ProjectRules())
	venvs := byRule(items)["project-python-venv"]
	sep := string(filepath.Separator)
	got := titles(venvs)
	slices.Sort(got)
	want := []string{
		"Python virtual environment (.venv) in ~" + sep + "code" + sep + "active",
		"Python virtual environment (venv) in ~" + sep + "Documents" + sep + "thesis",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("venv items = %q, want %q", got, want)
	}
	for _, it := range venvs {
		if len(it.Paths) != 1 || it.Group != ProjectGroup || it.Risk != core.RiskCaution {
			t.Errorf("%s: paths %v group %q risk %v", it.Title, it.Paths, it.Group, it.Risk)
		}
	}
	// Folders that only cost time to get back stay one item per root.
	if nm := one(t, items, "project-node-modules"); len(nm.Paths) != 2 {
		t.Errorf("node_modules item has %d paths, want 2", len(nm.Paths))
	}
}

// The catch-all cache rules called rclone's upload queue and renv's linked
// package store safe to delete.
func TestCachesThatAreNotPlainCaches(t *testing.T) {
	t.Run("linux", func(t *testing.T) {
		h := fakeEnv(t)
		c := h + "/.cache"
		write(t, c+"/rclone/vfs/gdrive/Documents/thesis-final.docx", 20_000)
		write(t, c+"/R/renv/cache/v5/R-4.4/x86_64-pc-linux-gnu/dplyr/1.1.4/hash/dplyr/DESCRIPTION", 20_000)
		write(t, c+"/R/pak/x", 20_000)
		items := detectAll(t, Options{Home: h, MaxDepth: -1}, CatalogFor("linux"), nil)
		if it := one(t, items, "unix-rclone-cache"); it.Risk != core.RiskCareful || it.Recommend == core.RecDelete {
			t.Errorf("rclone cache: %v / %v", it.Risk, it.Recommend)
		}
		if it := one(t, items, "unix-renv-cache"); !it.AdviceOnly || !strings.Contains(it.Advice, "renv::clean()") {
			t.Errorf("renv cache must be advice-only: %+v", it)
		}
		if it := one(t, items, "unix-r-caches"); it.Title != "pak cache (R)" {
			t.Errorf("R cache title = %q", it.Title)
		}
		if got := byRule(items)["unix-app-caches"]; len(got) != 0 {
			t.Errorf("the catch-all still claims %v", titles(got))
		}
	})
	t.Run("mac", func(t *testing.T) {
		h := fakeEnv(t)
		old := foldCase
		foldCase = true
		defer func() { foldCase = old }()
		c := h + "/Library/Caches"
		write(t, c+"/rclone/vfs/gdrive/x.docx", 20_000)
		write(t, c+"/org.R-project.R/R/renv/cache/x", 20_000)
		write(t, c+"/org.R-project.R/R/BiocFileCache/x", 20_000)
		items := detectAll(t, Options{Home: h, MaxDepth: -1}, CatalogFor("darwin"), nil)
		one(t, items, "mac-rclone-cache")
		one(t, items, "mac-renv-cache")
		one(t, items, "mac-r-caches")
		if got := byRule(items)["mac-app-caches"]; len(got) != 0 {
			t.Errorf("the catch-all still claims %v", titles(got))
		}
	})
}

// With XDG_CACHE_HOME pointing at ~/Library/Caches, the catch-all rules
// swallowed the Hugging Face models (and login token) and Chrome's cache
// as one "safe" item each. A variable pointing a broad rule at a folder
// that holds specific things must never cover them up.
func TestBroadRulesYieldWhereverVariablesPoint(t *testing.T) {
	t.Run("mac XDG_CACHE_HOME in Library/Caches", func(t *testing.T) {
		h := fakeEnv(t)
		old := foldCase
		foldCase = true
		defer func() { foldCase = old }()
		c := h + "/Library/Caches"
		t.Setenv("XDG_CACHE_HOME", filepath.FromSlash(c))
		write(t, c+"/huggingface/hub/models--org--model/blobs/x", 60_000)
		write(t, c+"/huggingface/token", 10)
		write(t, c+"/Google/Chrome/Default/Cache/x", 20_000)
		write(t, c+"/Google/AndroidStudio2024.1/x", 20_000)
		write(t, c+"/someapp/x", 20_000)
		items := detectAll(t, Options{Home: h, MaxDepth: -1}, CatalogFor("darwin"), nil)
		for _, p := range []string{"/huggingface", "/huggingface/token", "/Google"} {
			if hasPath(items, filepath.FromSlash(c+p)) {
				t.Errorf("%s must not be reported as one item", p)
			}
		}
		one(t, items, "mac-huggingface-hub")
		one(t, items, "mac-chrome-cache")
		one(t, items, "mac-android-studio-caches")
		one(t, items, "mac-app-caches")
	})
	t.Run("linux OLLAMA_MODELS inside the cache folder", func(t *testing.T) {
		h := fakeEnv(t)
		models := h + "/.cache/ollama/models"
		t.Setenv("OLLAMA_MODELS", filepath.FromSlash(models))
		write(t, models+"/blobs/x", 60_000)
		write(t, h+"/.cache/ollama/history", 10)
		items := detectAll(t, Options{Home: h, MaxDepth: -1}, CatalogFor("linux"), nil)
		if it := one(t, items, "unix-ollama-models"); it.Recommend == core.RecDelete {
			t.Errorf("models: %v", it.Recommend)
		}
		if hasPath(items, filepath.Join(h, ".cache", "ollama")) {
			t.Error("~/.cache/ollama was reported as a safe app cache around the models")
		}
	})
	t.Run("a cache variable set to a whole cache folder", func(t *testing.T) {
		h := fakeEnv(t)
		t.Setenv("UV_CACHE_DIR", filepath.Join(h, ".cache"))
		write(t, h+"/.cache/huggingface/hub/models--org--model/blobs/x", 60_000)
		write(t, h+"/.cache/huggingface/token", 10)
		items := detectAll(t, Options{Home: h, MaxDepth: -1}, CatalogFor("linux"), nil)
		if hasPath(items, filepath.Join(h, ".cache")) {
			t.Error("UV_CACHE_DIR=~/.cache made the whole cache folder one 'uv package cache' item")
		}
		one(t, items, "unix-huggingface-hub")
	})
}

// askclean deleted an Android emulator but left its .ini behind, so
// Android Studio showed a broken device.
func TestAndroidEmulatorTakesItsIniAlong(t *testing.T) {
	h := fakeEnv(t)
	avd := h + "/.android/avd"
	write(t, avd+"/Pixel_7.avd/userdata.img", 120_000)
	ini := filepath.FromSlash(avd + "/Pixel_7.ini")
	if err := os.WriteFile(ini, []byte("avd.ini.encoding=UTF-8\npath="+filepath.FromSlash(avd+"/Pixel_7.avd")+"\npath.rel=avd/Pixel_7.avd\ntarget=android-34\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	write(t, avd+"/Moved.avd/userdata.img", 100_000)
	if err := os.WriteFile(filepath.FromSlash(avd+"/Moved.ini"), []byte("path=/Volumes/External/avd/Moved.avd\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	write(t, avd+"/Rel.avd/userdata.img", 90_000)
	if err := os.WriteFile(filepath.FromSlash(avd+"/Rel.ini"), []byte("path.rel=avd/Rel.avd\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	write(t, avd+"/NoIni.avd/userdata.img", 80_000)
	items := detectAll(t, Options{Home: h, MaxDepth: -1}, CatalogFor("linux"), nil)
	want := map[string][]string{
		"Pixel_7.avd": {filepath.FromSlash(avd + "/Pixel_7.avd"), ini},
		"Moved.avd":   {filepath.FromSlash(avd + "/Moved.avd")}, // its .ini points somewhere else
		"Rel.avd":     {filepath.FromSlash(avd + "/Rel.avd"), filepath.FromSlash(avd + "/Rel.ini")},
		"NoIni.avd":   {filepath.FromSlash(avd + "/NoIni.avd")},
	}
	emus := byRule(items)["unix-android-emulators"]
	if len(emus) != len(want) {
		t.Fatalf("emulators = %v", titles(emus))
	}
	for _, it := range emus {
		if !slices.Equal(it.Paths, want[it.Title]) {
			t.Errorf("%s: paths %v, want %v", it.Title, it.Paths, want[it.Title])
		}
		if it.Key != "unix-android-emulators|"+want[it.Title][0] {
			t.Errorf("%s: key %q", it.Title, it.Key)
		}
	}
}

// An .ini file whose emulator is not reported (here: it is a link) is
// never reported on its own.
func TestIniWithoutItsEmulatorIsNotReported(t *testing.T) {
	h := fakeEnv(t)
	outside := t.TempDir()
	write(t, outside+"/Pixel_7.avd/userdata.img", 120_000)
	symlink(t, filepath.Join(outside, "Pixel_7.avd"), filepath.Join(h, ".android", "avd", "Pixel_7.avd"))
	write(t, h+"/.android/avd/Pixel_7.ini", 100)
	if items := detectAll(t, Options{Home: h, MaxDepth: -1}, CatalogFor("linux"), nil); len(items) != 0 {
		t.Errorf("got %v", titles(items))
	}
}

// New places of known space hogs that were missing or wrongly explained.
func TestMoreKnownPlaces(t *testing.T) {
	t.Run("linux", func(t *testing.T) {
		h := fakeEnv(t)
		write(t, h+"/.steam/debian-installation/steamapps/common/BigGame/x", 20_000)
		write(t, h+"/.steam/debian-installation/config/htmlcache/Cache/x", 20_000)
		write(t, h+"/.docker/desktop/vms/0/data/Docker.raw", 20_000)
		write(t, h+"/.local/share/docker/overlay2/x", 20_000)
		write(t, h+"/.local/share/gnome-boxes/images/fedora", 20_000)
		write(t, h+"/.local/share/baloo/index", 20_000)
		write(t, h+"/.yarn/berry/cache/react-npm-18.2.0-abc.zip", 20_000)
		write(t, h+"/.m2/repository/com/vendor/sdk/3.1/sdk-3.1.jar", 20_000)
		write(t, sysRoot+"/var/cache/libdnf5/fedora-abc/repodata/x", 20_000)
		write(t, sysRoot+"/var/crash/_usr_bin_app.1000.crash", 20_000)
		items := detectAll(t, Options{Home: h, MaxDepth: -1}, CatalogFor("linux"), nil)
		for rule, path := range map[string]string{
			"unix-steam-games":      h + "/.steam/debian-installation/steamapps",
			"unix-steam-web-cache":  h + "/.steam/debian-installation/config/htmlcache",
			"linux-docker-desktop":  h + "/.docker/desktop/vms",
			"linux-docker":          h + "/.local/share/docker",
			"linux-vm-disks":        h + "/.local/share/gnome-boxes/images",
			"unix-baloo-index":      h + "/.local/share/baloo",
			"unix-yarn-berry-cache": h + "/.yarn/berry/cache",
			"unix-maven-repository": h + "/.m2/repository",
			"linux-dnf-cache":       sysRoot + "/var/cache/libdnf5",
			"linux-crash-reports":   sysRoot + "/var/crash",
		} {
			if it := one(t, items, rule); it.Paths[0] != filepath.FromSlash(path) {
				t.Errorf("%s: %v, want %s", rule, it.Paths, path)
			}
		}
		if it := one(t, items, "unix-yarn-berry-cache"); it.Recommend == core.RecDelete || !strings.Contains(it.Effect, "yarn install") {
			t.Errorf("Yarn 2+ cache: projects run from it, so they need `yarn install` again: %v %q", it.Recommend, it.Effect)
		}
		if it := one(t, items, "unix-maven-repository"); it.Risk == core.RiskSafe || it.Recommend == core.RecDelete || !strings.Contains(it.Effect, "install:install-file") {
			t.Errorf("Maven repository may hold jars that exist nowhere else: %v %v %q", it.Risk, it.Recommend, it.Effect)
		}
		if it := one(t, items, "linux-dnf-cache"); !strings.Contains(it.Advice, "/var/cache/dnf") {
			t.Errorf("DNF advice must explain the folder left over from the older DNF: %q", it.Advice)
		}
	})
	t.Run("windows", func(t *testing.T) {
		h := fakeEnv(t)
		local := h + "/AppData/Local"
		sys := t.TempDir()
		t.Setenv("SystemRoot", sys)
		data := t.TempDir()
		t.Setenv("ProgramData", data)
		write(t, h+"/AppData/LocalLow/NVIDIA/PerDriverVersion/DXCache/x", 20_000)
		write(t, local+"/Packages/MSTeams_8wekyb3d8bbwe/LocalCache/Microsoft/MSTeams/EBWebView/WV2Profile_tfw/Cache/Cache_Data/x", 20_000)
		write(t, local+"/Packages/MSTeams_8wekyb3d8bbwe/LocalCache/Microsoft/MSTeams/EBWebView/WV2Profile_tfw/Cookies", 20_000)
		write(t, local+"/Microsoft/Windows/INetCache/IE/x", 20_000)
		write(t, local+"/Steam/htmlcache/x", 20_000)
		write(t, sys+"/Temp/x", 20_000)
		write(t, data+"/Microsoft/VisualStudio/Packages/x", 20_000)
		items := detectAll(t, Options{Home: h, MaxDepth: -1}, CatalogFor("windows"), nil)
		if it := one(t, items, "win-shader-caches"); !slices.Contains(it.Paths, filepath.FromSlash(h+"/AppData/LocalLow/NVIDIA/PerDriverVersion/DXCache")) {
			t.Errorf("shader caches: %v", it.Paths)
		}
		teams := one(t, items, "win-teams-caches")
		if len(teams.Paths) != 1 || !strings.HasSuffix(teams.Paths[0], "Cache") {
			t.Errorf("Teams: %v (cookies must stay)", teams.Paths)
		}
		for _, rule := range []string{"win-inet-cache", "win-system-temp", "win-visual-studio-packages"} {
			if it := one(t, items, rule); !it.AdviceOnly {
				t.Errorf("%s must be advice-only", rule)
			}
		}
		one(t, items, "win-steam-web-cache")
	})
	t.Run("mac", func(t *testing.T) {
		h := fakeEnv(t)
		write(t, h+"/.local/share/containers/podman/machine/applehv/podman-machine-default-arm64.raw", 20_000)
		write(t, h+"/Library/Containers/com.microsoft.teams2/Data/Library/Caches/x", 20_000)
		items := detectAll(t, Options{Home: h, MaxDepth: -1}, CatalogFor("darwin"), nil)
		if it := one(t, items, "mac-podman-machine"); !it.AdviceOnly {
			t.Error("podman machines must be advice-only")
		}
		one(t, items, "mac-teams-caches")
	})
}

func TestMoreProjectFolders(t *testing.T) {
	h := fakeEnv(t)
	root := h + "/code"
	write(t, root+"/swiftpkg/Package.swift", 10)
	write(t, root+"/swiftpkg/.build/debug/x", 20_000)
	write(t, root+"/cpp/CMakeLists.txt", 10)
	write(t, root+"/cpp/cmake-build-debug/x", 20_000)
	write(t, root+"/cpp/cmake-build-release/x", 20_000)
	write(t, root+"/game/Game.uproject", 10)
	write(t, root+"/game/Intermediate/x", 20_000)
	write(t, root+"/game/DerivedDataCache/x", 20_000)
	write(t, root+"/game/Saved/Autosaves/x", 20_000) // settings and autosaves: never
	write(t, root+"/notswift/.build/x", 20_000)      // no Package.swift
	items := detectAll(t, Options{Home: h}, nil, ProjectRules())
	for rule, n := range map[string]int{"project-swift-build": 1, "project-cmake-build": 2, "project-unreal-cache": 2} {
		if it := one(t, items, rule); len(it.Paths) != n {
			t.Errorf("%s: %v", rule, it.Paths)
		}
	}
	for _, bad := range []string{"/game/Saved", "/notswift/.build"} {
		if hasPath(items, filepath.FromSlash(root+bad)) {
			t.Errorf("%s must not be reported", bad)
		}
	}
}

// Nesting is recognised under absolute patterns too (a root path once
// split into an extra empty name, so /var/lib/docker never matched).
func TestHoldsDeeperUnderTheRoot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("absolute Unix patterns")
	}
	fakeEnv(t)
	old := sysRoot
	sysRoot = "" // only patterns are split here; nothing is read
	defer func() { sysRoot = old }()
	mk := func(id string, paths ...string) Rule { return Rule{ID: id, Paths: paths} }
	cat := []Rule{mk("outer", "/var/lib/docker"), mk("inner", "/var/lib/docker/volumes/*"), mk("other", "/var/cache/apt")}
	places := expander{}.places(cat)
	if !holdsDeeper("/var/lib/docker", 0, places) {
		t.Error("/var/lib/docker holds the place of rule inner")
	}
	if holdsDeeper("/var/lib/docker/volumes/x", 1, places) || holdsDeeper("/var/cache/apt", 2, places) {
		t.Error("no other rule looks inside these")
	}
	if got := splitSegs("/"); !slices.Equal(got, []string{""}) {
		t.Errorf("splitSegs(/) = %q", got)
	}
	if got := splitSegs("/var/lib"); !slices.Equal(got, []string{"", "var", "lib"}) {
		t.Errorf("splitSegs(/var/lib) = %q", got)
	}
}
