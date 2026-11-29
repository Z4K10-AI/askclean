package rules

import (
	"slices"

	"github.com/Z4K10-AI/askclean/internal/core"
)

// allRules builds the whole catalog, every operating system together, in
// the order Detect tries them. Order matters in one way: when two rules
// find the very same path, the first one wins. So specific rules come
// first and the catch-all "every folder in Caches" rules come last.
func allRules() []Rule {
	var rs []Rule
	rs = append(rs, macRules()...)
	rs = append(rs, unixRules()...)
	rs = append(rs, windowsRules()...)
	rs = append(rs, browserRules()...)
	rs = append(rs, devRules()...)
	rs = append(rs, appRules()...)
	rs = append(rs, catchAllRules()...)
	return rs
}

// Operating-system lists used in the catalog. Each rule gets its own copy
// (see onOS) so callers can never change these by accident.
var (
	macOS     = []string{"darwin"}
	winOS     = []string{"windows"}
	linuxOnly = []string{"linux"}
)

func onOS(os []string) []string { return slices.Clone(os) }

// perOS lists where one tool keeps the same kind of data on each system.
type perOS struct {
	mac, unix, win []string
}

// forEachOS makes one rule per system listed in w, with the ID prefixes
// "mac-", "unix-" (Linux and the BSDs) and "win-".
func forEachOS(id string, w perOS, r Rule) []Rule {
	var out []Rule
	add := func(prefix string, os, paths []string) {
		if len(paths) == 0 {
			return
		}
		c := r
		c.ID = prefix + id
		c.OS = onOS(os)
		c.Paths = slices.Clone(paths)
		c.Exclude = slices.Clone(r.Exclude)
		out = append(out, c)
	}
	add("mac-", macOS, w.mac)
	add("unix-", unixOS, w.unix)
	add("win-", winOS, w.win)
	return out
}

// same is a perOS with the same patterns everywhere.
func same(paths ...string) perOS { return perOS{mac: paths, unix: paths, win: paths} }

// under returns base/sub for every sub, for apps that keep several cache
// folders side by side.
func under(bases []string, subs ...string) []string {
	var out []string
	for _, b := range bases {
		for _, s := range subs {
			out = append(out, b+"/"+s)
		}
	}
	return out
}

// Phrases used by many rules.
const (
	reasonCache      = "It is only a cache: the app fills it again by itself when it needs to."
	reasonDownloads  = "It is a download cache. Your projects keep working, and anything needed later is downloaded again."
	effectRedownload = "The tool downloads what it needs again the next time you use it, so that first run needs internet and takes a little longer."
	whatAppCache     = "Temporary files an app keeps to work faster, such as downloaded images, web data or pre-processed files."
	effectAppCache   = "The app rebuilds what it needs. It may be a little slower the first time you open it; your documents and settings are not here."
	whatInstaller    = "An installer or disk image you downloaded. Once the app is installed it is no longer needed."
	effectInstaller  = "Nothing changes for apps you already installed. To install it again you would download it again."
	reasonInstaller  = "Installers are rarely needed after installing and are easy to download again."
	whatVM           = "A whole virtual computer: its own operating system, apps and files, stored as one big folder."
	effectVM         = "The virtual machine and everything saved inside it are gone for good."
	reasonVM         = "Virtual machines are big but may hold work you need. Moving it to an external drive frees the space and keeps it."
	adviceVM         = "Shut the virtual machine down and quit its app first. If you no longer need it, deleting it from inside the app also removes it from the app's list."
)

func quit(app string) string { return "Quit " + app + " first." }

// ideFolder matches the per-version folders of JetBrains IDEs, such as
// "IntelliJIdea2025.2" or "PyCharmCE2024.3".
const ideFolder = "*20[0-9][0-9].[0-9]*"

// Texts of the IDE cache rules (JetBrains, Android Studio).
const (
	effectOldIDE = "That version's indexes, caches and Local History are gone. If you open that version again, it indexes your projects again; the newer version keeps its own folder."
	reasonOldIDE = "A newer version of this IDE has its own folder here, so this one is left over from an upgrade and is pure waste."
)

// newestIDE rates the folder of the newest version of an IDE, the one you
// probably use.
var newestIDE = Variant{
	Risk: core.RiskCaution, Regen: core.RegenPartly, Recommend: core.RecReview,
	Effect: "The IDE indexes your projects again the next time you open them, so the first minutes are slower. Its Local History, the record of your recent edits used to get back lost changes, is gone for good.",
	Reason: "This is the newest version of this IDE here, so it is probably the one you use. Delete it only if you no longer use this IDE, or do not need its Local History.",
}

// browserRules covers the web caches of the common browsers.
func browserRules() []Rule {
	browser := func(id, name string, w perOS) []Rule {
		return forEachOS(id, w, Rule{
			Title:     name + " cache",
			Category:  core.CatCache,
			Risk:      core.RiskSafe,
			Regen:     core.RegenYes,
			Recommend: core.RecDelete,
			What:      name + "'s web cache: copies of pages, images and scripts from sites you visited, kept so they load faster.",
			Effect:    "Sites load a little slower the first time you visit them again. You stay signed in; bookmarks, passwords and history are not touched.",
			Reason:    "It is only a cache, and the browser refills it by itself. It often grows to several GB.",
			Advice:    quit(name),
		})
	}
	chromium := func(base string) []string { return under([]string{base + "/User Data/*"}, "Cache", "Code Cache") }
	var rs []Rule
	rs = append(rs, browser("chrome-cache", "Chrome", perOS{
		mac:  []string{"~/Library/Caches/Google/Chrome"},
		unix: []string{"$XDG_CACHE_HOME/google-chrome"},
		win:  chromium("%LOCALAPPDATA%/Google/Chrome"),
	})...)
	rs = append(rs, browser("chromium-cache", "Chromium", perOS{
		mac:  []string{"~/Library/Caches/Chromium"},
		unix: []string{"$XDG_CACHE_HOME/chromium", "~/snap/chromium/common/.cache/chromium"},
		win:  chromium("%LOCALAPPDATA%/Chromium"),
	})...)
	rs = append(rs, browser("edge-cache", "Microsoft Edge", perOS{
		mac:  []string{"~/Library/Caches/Microsoft Edge"},
		unix: []string{"$XDG_CACHE_HOME/microsoft-edge"},
		win:  chromium("%LOCALAPPDATA%/Microsoft/Edge"),
	})...)
	rs = append(rs, browser("brave-cache", "Brave", perOS{
		mac:  []string{"~/Library/Caches/BraveSoftware/Brave-Browser"},
		unix: []string{"$XDG_CACHE_HOME/BraveSoftware/Brave-Browser"},
		win:  chromium("%LOCALAPPDATA%/BraveSoftware/Brave-Browser"),
	})...)
	rs = append(rs, browser("firefox-cache", "Firefox", perOS{
		mac:  []string{"~/Library/Caches/Firefox"},
		unix: []string{"$XDG_CACHE_HOME/mozilla", "~/snap/firefox/common/.cache/mozilla"},
		win:  []string{"%LOCALAPPDATA%/Mozilla/Firefox/Profiles/*/cache2"},
	})...)
	return rs
}

// devRules covers developer tools: package caches, SDKs, emulators and
// local AI models.
func devRules() []Rule {
	var rs []Rule
	add := func(r []Rule) { rs = append(rs, r...) }

	add(forEachOS("npm-cache", perOS{
		mac:  []string{"~/.npm/_cacache"},
		unix: []string{"~/.npm/_cacache"},
		win:  []string{"%LOCALAPPDATA%/npm-cache"},
	}, Rule{
		Title: "npm download cache", Category: core.CatCache,
		Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
		What:   "Copies of every JavaScript package npm has downloaded, kept so installs are faster.",
		Effect: "npm downloads packages again the next time a project needs them, so that install needs internet and takes longer.",
		Reason: reasonDownloads,
		Advice: "`npm cache clean --force` does the same thing.",
	}))
	add(forEachOS("yarn-cache", perOS{
		mac:  []string{"~/Library/Caches/Yarn"},
		unix: []string{"$XDG_CACHE_HOME/yarn"},
		win:  []string{"%LOCALAPPDATA%/Yarn/Cache"},
	}, Rule{
		Title: "Yarn download cache", Category: core.CatCache,
		Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
		What:   "Copies of JavaScript packages Yarn 1 has downloaded, kept so installs are faster.",
		Effect: "Yarn downloads packages again the next time a project needs them.",
		Reason: reasonDownloads,
		Advice: "`yarn cache clean` does the same thing.",
	}))
	// Yarn 2 and later keep one global cache and, with Plug'n'Play (the
	// default), run projects straight from the archives in it.
	add(forEachOS("yarn-berry-cache", perOS{
		mac:  []string{"~/.yarn/berry/cache"},
		unix: []string{"~/.yarn/berry/cache"},
		win:  []string{"%LOCALAPPDATA%/Yarn/Berry/cache"},
	}, Rule{
		Title: "Yarn package cache (Yarn 2 and later)", Category: core.CatCache,
		Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecReview,
		What:   "The packages of every project that uses Yarn 2 or later, kept as zip archives shared by all of them.",
		Effect: "Yarn projects that use Plug'n'Play (the default) load their packages straight from this folder, so each of them stops running or building until you run `yarn install` in it again, which downloads the packages again.",
		Reason: "Nothing is lost for good, but every Yarn project you work on needs `yarn install` again.",
		Advice: "`yarn cache clean --all` in a project does the same thing. Projects with their own cache inside the project folder are not affected.",
	}))
	add(forEachOS("pnpm-store", perOS{
		mac:  []string{"~/Library/pnpm/store"},
		unix: []string{"$XDG_DATA_HOME/pnpm/store"},
		win:  []string{"%LOCALAPPDATA%/pnpm/store"},
	}, Rule{
		Title: "pnpm package store", Category: core.CatCache,
		Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecAdvice, AdviceOnly: true,
		What:   "The one shared copy of every JavaScript package pnpm has installed. Your projects' node_modules folders link to the files in it.",
		Effect: "Projects keep working, but files shared with their node_modules folders do not free any space, and pnpm has to download everything again.",
		Reason: "pnpm's own clean-up removes only the packages no project uses any more, which frees the real waste safely.",
		Advice: "Run `pnpm store prune`.",
	}))
	add(forEachOS("bun-cache", same("~/.bun/install/cache"), Rule{
		Title: "Bun download cache", Category: core.CatCache,
		Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
		What:   "Copies of JavaScript packages Bun has downloaded, kept so installs are faster.",
		Effect: "Bun downloads packages again the next time a project needs them.",
		Reason: reasonDownloads,
		Advice: "`bun pm cache rm` does the same thing.",
	}))
	add(forEachOS("pip-cache", perOS{
		mac:  []string{"~/Library/Caches/pip"},
		unix: []string{"$XDG_CACHE_HOME/pip"},
		win:  []string{"%LOCALAPPDATA%/pip/Cache"},
	}, Rule{
		Title: "pip download cache", Category: core.CatCache,
		Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
		What:   "Python packages pip downloaded or built, kept so later installs are faster.",
		Effect: "pip downloads (or builds) packages again the next time you install them. Packages already installed keep working.",
		Reason: reasonDownloads,
		Advice: "`pip cache purge` does the same thing.",
	}))
	add(forEachOS("uv-cache", perOS{
		mac:  []string{"$UV_CACHE_DIR", "$XDG_CACHE_HOME/uv"},
		unix: []string{"$UV_CACHE_DIR", "$XDG_CACHE_HOME/uv"},
		win:  []string{"$UV_CACHE_DIR", "%LOCALAPPDATA%/uv/cache"},
	}, Rule{
		Title: "uv package cache", Category: core.CatCache,
		Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
		What:   "Python packages the uv tool downloaded and unpacked, shared by all your projects.",
		Effect: "uv downloads packages again the next time a project needs them. Existing virtual environments keep working.",
		Reason: reasonDownloads,
		Advice: "`uv cache clean` does the same thing, and `uv cache prune` removes only unused entries. uv links files into your virtual environments, so less space may be freed than shown.",
	}))
	add(forEachOS("poetry-cache", perOS{
		mac:  []string{"~/Library/Caches/pypoetry"},
		unix: []string{"$XDG_CACHE_HOME/pypoetry"},
		win:  []string{"%LOCALAPPDATA%/pypoetry/Cache"},
	}, Rule{
		Title: "Poetry cache and virtual environments", Category: core.CatCache,
		Risk: core.RiskCaution, Regen: core.RegenYes, Recommend: core.RecReview,
		What:   "Packages Poetry downloaded, and (unless you changed the setting) the virtual environments of your Poetry projects.",
		Effect: "Poetry projects lose their virtual environments; run `poetry install` in each project to recreate them.",
		Reason: "Everything comes back with `poetry install`, but that takes time for each project.",
		Advice: "To clear only the download cache, run `poetry cache clear --all pypi` (`poetry cache list` shows the cache names).",
	}))
	add(forEachOS("conda-pkgs", perOS{
		mac: []string{"~/miniconda3/pkgs", "~/anaconda3/pkgs", "~/miniforge3/pkgs", "~/mambaforge/pkgs",
			"~/opt/miniconda3/pkgs", "~/opt/anaconda3/pkgs"},
		unix: []string{"~/miniconda3/pkgs", "~/anaconda3/pkgs", "~/miniforge3/pkgs", "~/mambaforge/pkgs"},
		win:  []string{"~/miniconda3/pkgs", "~/anaconda3/pkgs", "~/miniforge3/pkgs", "~/mambaforge/pkgs"},
	}, Rule{
		Title: "Conda package cache", Category: core.CatCache,
		Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecAdvice, AdviceOnly: true,
		What:   "Packages conda downloaded and keeps after installing them into your environments.",
		Effect: "Environments keep working; conda downloads packages again if a new environment needs them.",
		Reason: "Environments link to these files, so deleting the folder by hand can break them or free less than shown. Conda's own clean-up is safe.",
		Advice: "Run `conda clean --all` (or `mamba clean --all`).",
	}))
	add(forEachOS("gradle-caches", same("$GRADLE_USER_HOME/caches"), Rule{
		Title: "Gradle caches", Category: core.CatCache,
		Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
		What:   "Libraries and build caches shared by all your Gradle and Android projects.",
		Effect: "Gradle downloads and rebuilds what it needs on the next build, so that build needs internet and is slower.",
		Reason: "It is a cache, and old library versions pile up over the years.",
		Advice: "Stop Gradle first with `./gradlew --stop`, or quit Android Studio / IntelliJ.",
	}))
	add(forEachOS("gradle-wrapper", same("$GRADLE_USER_HOME/wrapper/dists"), Rule{
		Title: "Gradle wrapper downloads", Category: core.CatCache,
		Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
		What:   "Full copies of Gradle itself, one per version, downloaded by the gradlew script of projects you built.",
		Effect: "A project downloads its Gradle version again (100-200 MB) the next time you build it.",
		Reason: "Every Gradle upgrade leaves the old version behind.",
		Advice: "Stop Gradle first with `./gradlew --stop`, or quit Android Studio / IntelliJ.",
	}))
	add(forEachOS("maven-repository", same("~/.m2/repository"), Rule{
		Title: "Maven local repository", Category: core.CatCache,
		Risk: core.RiskCaution, Regen: core.RegenPartly, Recommend: core.RecReview,
		What:   "Java libraries that Maven (and some IDEs) downloaded for your projects, plus anything you installed with `mvn install` or `mvn install:install-file`.",
		Effect: "Libraries are downloaded again on the next build, and your own artifacts installed with `mvn install` must be built again. Jars you added by hand with `mvn install:install-file` (vendor SDKs, drivers) and libraries from private repositories you can no longer reach cannot be downloaded again, and builds that need them fail.",
		Reason: "Mostly a download cache where old library versions pile up, but it can also hold jars that exist nowhere else.",
		Advice: "To remove only what one project uses, run `mvn dependency:purge-local-repository` in it. Your Maven settings in ~/.m2/settings.xml are not touched.",
	}))
	add(forEachOS("cargo-downloads", same("$CARGO_HOME/registry", "$CARGO_HOME/git"), Rule{
		Title: "Rust Cargo downloads", Category: core.CatCache,
		Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
		What:   "Source code of the Rust crates and git dependencies Cargo downloaded for your projects.",
		Effect: "Cargo downloads crates again the next time you build a project, so that build needs internet and takes longer.",
		Reason: reasonDownloads + " Tools you installed in ~/.cargo/bin are not touched.",
		Advice: "Close editors running rust-analyzer first.",
	}))
	add(forEachOS("rustup-toolchains", same("$RUSTUP_HOME/toolchains/*"), Rule{
		Title: "Rust toolchains", Group: "Rust toolchains", Each: true, Kind: DirKind,
		Category: core.CatApp, Risk: core.RiskCaution, Regen: core.RegenYes, Recommend: core.RecAdvice, AdviceOnly: true,
		What:   "A complete Rust compiler and standard library installed by rustup.",
		Effect: "Projects that need this toolchain cannot build until rustup installs it again.",
		Reason: "Old nightly or pinned toolchains pile up, and rustup knows which one is your default.",
		Advice: "List them with `rustup toolchain list` and remove unused ones with `rustup toolchain uninstall <name>`.",
	}))
	add(forEachOS("go-modcache", same("$GOMODCACHE", "$GOPATH/pkg/mod"), Rule{
		Title: "Go module cache", Category: core.CatCache,
		Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecAdvice, AdviceOnly: true,
		What:   "Source code of the Go modules downloaded for your projects.",
		Effect: "Go downloads modules again the next time you build a project.",
		Reason: "Go stores these files read-only, so deleting them by hand fails part way. Go's own command does it properly.",
		Advice: "Run `go clean -modcache`.",
	}))
	add(forEachOS("go-build-cache", perOS{
		mac:  []string{"$GOCACHE", "~/Library/Caches/go-build"},
		unix: []string{"$GOCACHE", "$XDG_CACHE_HOME/go-build"},
		win:  []string{"$GOCACHE", "%LOCALAPPDATA%/go-build"},
	}, Rule{
		Title: "Go build cache", Category: core.CatCache,
		Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
		What:   "Compiled packages and test results Go keeps so builds are faster.",
		Effect: "The next build of each project compiles everything again and is slower.",
		Reason: "Pure cache, and it is never trimmed while you keep building.",
		Advice: "`go clean -cache` does the same thing.",
	}))
	add(forEachOS("nuget-packages", same("$NUGET_PACKAGES"), Rule{
		Title: "NuGet packages (.NET)", Category: core.CatCache,
		Risk: core.RiskCaution, Regen: core.RegenYes, Recommend: core.RecReview,
		What:   "Every .NET library (NuGet package) your projects have restored.",
		Effect: "Projects restore their packages again on the next build. That needs internet and can take a while, and offline builds fail until then.",
		Reason: "A cache, but a large re-download. Worth clearing if you have many old projects.",
		Advice: "`dotnet nuget locals all --clear` does the same and also clears NuGet's other caches.",
	}))
	add(forEachOS("nuget-http-cache", perOS{
		mac:  []string{"~/.local/share/NuGet/v3-cache", "~/.local/share/NuGet/http-cache"},
		unix: []string{"$XDG_DATA_HOME/NuGet/v3-cache", "$XDG_DATA_HOME/NuGet/http-cache"},
		win:  []string{"%LOCALAPPDATA%/NuGet/v3-cache", "%LOCALAPPDATA%/NuGet/http-cache"},
	}, Rule{
		Title: "NuGet download cache", Category: core.CatCache,
		Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
		What:   "Package files NuGet downloaded before unpacking them.",
		Effect: effectRedownload,
		Reason: reasonDownloads,
		Advice: "`dotnet nuget locals http-cache --clear` does the same thing.",
	}))
	add(forEachOS("pub-cache", perOS{
		mac:  []string{"$PUB_CACHE/hosted", "$PUB_CACHE/git"},
		unix: []string{"$PUB_CACHE/hosted", "$PUB_CACHE/git"},
		win:  []string{"%LOCALAPPDATA%/Pub/Cache/hosted", "%LOCALAPPDATA%/Pub/Cache/git"},
	}, Rule{
		Title: "Dart and Flutter packages", Category: core.CatCache,
		Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
		What:   "Dart and Flutter packages downloaded for your projects.",
		Effect: "`flutter pub get` (which Flutter runs by itself on the next build) downloads them again. Tools you installed with `dart pub global activate` are not touched.",
		Reason: reasonDownloads,
		Advice: "`dart pub cache clean` also clears it, but that removes globally activated tools too.",
	}))
	add(forEachOS("composer-cache", perOS{
		mac:  []string{"~/Library/Caches/composer", "~/.composer/cache"},
		unix: []string{"$XDG_CACHE_HOME/composer", "~/.composer/cache"},
		win:  []string{"%LOCALAPPDATA%/Composer"},
	}, Rule{
		Title: "Composer cache (PHP)", Category: core.CatCache,
		Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
		What:   "PHP packages Composer downloaded, kept so installs are faster.",
		Effect: effectRedownload,
		Reason: reasonDownloads,
		Advice: "`composer clear-cache` does the same thing.",
	}))
	add(forEachOS("homebrew-cache", perOS{
		mac:  []string{"~/Library/Caches/Homebrew"},
		unix: []string{"$XDG_CACHE_HOME/Homebrew"},
	}, Rule{
		Title: "Homebrew downloads", Category: core.CatCache,
		Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
		What:   "Package files Homebrew downloaded to install or upgrade software.",
		Effect: "Nothing you installed changes. Homebrew downloads a package again only if it needs to reinstall it.",
		Reason: reasonDownloads,
		Advice: "Better: run `brew cleanup --prune=all`. It clears this cache and also removes old versions of installed packages, which are not in this folder.",
	}))
	add(forEachOS("cocoapods-cache", perOS{mac: []string{"~/Library/Caches/CocoaPods"}}, Rule{
		Title: "CocoaPods cache", Category: core.CatCache,
		Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
		What:   "Copies of iOS and Mac libraries (pods) CocoaPods downloaded.",
		Effect: "`pod install` downloads them again when a project needs them.",
		Reason: reasonDownloads,
		Advice: "`pod cache clean --all` does the same thing.",
	}))
	add(forEachOS("playwright-browsers", perOS{
		mac:  []string{"~/Library/Caches/ms-playwright"},
		unix: []string{"$XDG_CACHE_HOME/ms-playwright"},
		win:  []string{"%LOCALAPPDATA%/ms-playwright"},
	}, Rule{
		Title: "Playwright test browsers", Category: core.CatCache,
		Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
		What:   "Copies of Chromium, Firefox and WebKit that Playwright downloaded to run browser tests.",
		Effect: "Browser tests stop with a clear message until you run `npx playwright install` again.",
		Reason: "Every Playwright update downloads new browsers and leaves the old ones behind.",
	}))
	add(forEachOS("cypress-cache", perOS{
		mac:  []string{"~/Library/Caches/Cypress"},
		unix: []string{"$XDG_CACHE_HOME/Cypress"},
		win:  []string{"%LOCALAPPDATA%/Cypress/Cache"},
	}, Rule{
		Title: "Cypress test runner", Category: core.CatCache,
		Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
		What:   "The Cypress app that runs your browser tests, one copy per version.",
		Effect: "Cypress is downloaded again on the next `npm install`, or with `npx cypress install`.",
		Reason: "Every Cypress update leaves the old version behind.",
		Advice: "`npx cypress cache prune` removes only the old versions.",
	}))
	add(forEachOS("puppeteer-browsers", same("~/.cache/puppeteer"), Rule{
		Title: "Puppeteer browsers", Category: core.CatCache,
		Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
		What:   "Copies of Chrome that Puppeteer downloaded to automate a browser.",
		Effect: "Puppeteer downloads Chrome again on the next `npm install` (or `npx puppeteer browsers install chrome`).",
		Reason: "Every Puppeteer update downloads a new browser and leaves the old one behind.",
	}))
	add(forEachOS("android-emulators", same("$ANDROID_AVD_HOME/*.avd"), Rule{
		Title: "Android emulators", Group: "Android emulators", Each: true, Kind: DirKind,
		Also:     avdIni,
		Category: core.CatVM, Risk: core.RiskCaution, Regen: core.RegenPartly, Recommend: core.RecReview,
		What:   "An Android emulator (virtual phone) created in Android Studio, with the apps and data saved inside it.",
		Effect: "This emulator and everything saved inside it are gone. You can create a new one in Android Studio > Device Manager.",
		Reason: "Emulators often take 5-10 GB each. Delete the ones you no longer test on.",
		Advice: "Android Studio > Device Manager can delete it too. Its .ini file next to it (for Pixel_7.avd that is Pixel_7.ini) is listed with it and goes with it, so Android Studio does not show a broken device. If no .ini file is listed, delete the matching one by hand afterwards.",
	}))
	add(forEachOS("android-system-images", perOS{
		mac:  []string{"~/Library/Android/sdk/system-images/*", "$ANDROID_HOME/system-images/*", "$ANDROID_SDK_ROOT/system-images/*"},
		unix: []string{"~/Android/Sdk/system-images/*", "$ANDROID_HOME/system-images/*", "$ANDROID_SDK_ROOT/system-images/*"},
		win:  []string{"%LOCALAPPDATA%/Android/Sdk/system-images/*", "$ANDROID_HOME/system-images/*", "$ANDROID_SDK_ROOT/system-images/*"},
	}, Rule{
		Title: "Android system images", Group: "Android system images", Each: true, Kind: DirKind,
		Label:    suffixLabel("system images"),
		Category: core.CatVM, Risk: core.RiskCaution, Regen: core.RegenYes, Recommend: core.RecReview,
		What:   "The Android versions that emulators start from, downloaded by Android Studio's SDK Manager (one folder per Android version).",
		Effect: "Emulators that use this Android version stop working until you download it again in the SDK Manager.",
		Reason: "Worth deleting the versions none of your emulators use.",
		Advice: "Prefer Android Studio > Settings > Languages & Frameworks > Android SDK (tick 'Show Package Details') so the SDK Manager knows it is gone.",
	}))
	// The IDEs keep caches, indexes and Local History (their own record of
	// your edits, used to get back lost changes) in one "system" folder per
	// version. Old versions' folders are left behind after upgrades; the
	// newest one of each IDE is probably in use.
	add(forEachOS("android-studio-caches", perOS{
		mac:  []string{"~/Library/Caches/Google/AndroidStudio*"},
		unix: []string{"$XDG_CACHE_HOME/Google/AndroidStudio*"},
		win:  []string{"%LOCALAPPDATA%/Google/AndroidStudio*"},
	}, Rule{
		Title: "Android Studio caches", Group: "Android Studio caches", Each: true, Kind: DirKind,
		Label:    suffixLabel("caches"),
		Versions: ideVersion,
		Category: core.CatCache, Risk: core.RiskSafe, Regen: core.RegenPartly, Recommend: core.RecDelete,
		What:   "Indexes, caches and Local History of one version of Android Studio. Local History is the IDE's own record of your recent edits.",
		Effect: effectOldIDE,
		Reason: reasonOldIDE,
		Advice: quit("Android Studio"),
		Newest: &newestIDE,
	}))
	add(forEachOS("jetbrains-caches", perOS{
		// Only folders named like an IDE version (IntelliJIdea2025.2). Other
		// folders there hold programs and settings, such as ReSharper in
		// Installations and Shared on Windows.
		mac:  []string{"~/Library/Caches/JetBrains/" + ideFolder},
		unix: []string{"$XDG_CACHE_HOME/JetBrains/" + ideFolder},
		win:  []string{"%LOCALAPPDATA%/JetBrains/" + ideFolder},
	}, Rule{
		Title: "JetBrains IDE caches", Group: "JetBrains IDE caches", Each: true, Kind: DirKind,
		Label:    suffixLabel("caches"),
		Versions: ideVersion,
		Category: core.CatCache, Risk: core.RiskSafe, Regen: core.RegenPartly, Recommend: core.RecDelete,
		What:   "Indexes, caches and Local History of one JetBrains IDE version (IntelliJ IDEA, PyCharm, WebStorm, Rider ...). Local History is the IDE's own record of your recent edits.",
		Effect: effectOldIDE,
		Reason: reasonOldIDE,
		Advice: "Quit the IDE first.",
		Newest: &newestIDE,
	}))
	add(forEachOS("ollama-models", same("$OLLAMA_MODELS"), Rule{
		Title: "Ollama AI models", Category: core.CatVM,
		Risk: core.RiskCaution, Regen: core.RegenYes, Recommend: core.RecReview,
		What:   "Local AI models (LLMs) downloaded with Ollama.",
		Effect: "Every model is gone. `ollama pull <model>` downloads one again, often several GB each.",
		Reason: "Large, but a long download to get back. Usually better to remove only the models you no longer use.",
		Advice: "List models with `ollama list` and remove unused ones with `ollama rm <model>`, keeping the rest. If you delete the whole folder, quit Ollama first.",
	}))
	add(forEachOS("lmstudio-models", same("~/.lmstudio/models/*/*", "~/.cache/lm-studio/models/*/*"), Rule{
		Title: "LM Studio models", Group: "LM Studio models", Each: true, Kind: DirKind,
		Label:    publisherModelLabel,
		Category: core.CatVM, Risk: core.RiskCaution, Regen: core.RegenYes, Recommend: core.RecReview,
		What:   "A local AI model downloaded in LM Studio.",
		Effect: "LM Studio has to download the model again before you can use it (often several GB).",
		Reason: "Models you tried once and no longer use are big and easy to forget.",
		Advice: "You can also delete models in LM Studio's My Models tab. Quit LM Studio first.",
	}))
	add(forEachOS("huggingface-hub", same("$HF_HUB_CACHE/*--*", "$HF_HOME/hub/*--*"), Rule{
		Title: "Hugging Face models", Group: "Hugging Face downloads", Each: true, Kind: DirKind,
		Label:    hfLabel,
		Category: core.CatVM, Risk: core.RiskCaution, Regen: core.RegenYes, Recommend: core.RecReview,
		What:   "An AI model or dataset downloaded from Hugging Face by Python libraries such as transformers or diffusers.",
		Effect: "It is downloaded again the next time your code uses it, which can take long for big models.",
		Reason: "Models you experimented with once often take many GB.",
		Advice: "Hugging Face's own command-line tool can also list and delete cached models (see `hf cache --help`, or `huggingface-cli delete-cache` in older versions). Your Hugging Face login is not affected.",
	}))
	add(forEachOS("huggingface-datasets", same("$HF_DATASETS_CACHE", "$HF_HOME/datasets"), Rule{
		Title: "Hugging Face datasets cache", Category: core.CatCache,
		Risk: core.RiskCaution, Regen: core.RegenYes, Recommend: core.RecReview,
		What:   "Datasets downloaded and prepared by the Hugging Face datasets library.",
		Effect: "Datasets are downloaded and prepared again the next time your code loads them, which can take long.",
		Reason: "A cache, but rebuilding big datasets is slow.",
	}))
	add(forEachOS("virtual-machines", perOS{
		mac: []string{"~/VirtualBox VMs/*", "~/Parallels/*.pvm", "~/Virtual Machines.localized/*.vmwarevm",
			"~/Documents/Virtual Machines.localized/*.vmwarevm", "~/Library/Containers/com.utmapp.UTM/Data/Documents/*.utm"},
		unix: []string{"~/VirtualBox VMs/*"},
		win:  []string{"~/VirtualBox VMs/*", "~/Documents/Virtual Machines/*"},
	}, Rule{
		Title: "Virtual machines", Group: "Virtual machines", Each: true, Kind: DirKind,
		Category: core.CatVM, Risk: core.RiskCareful, Regen: core.RegenNo, Recommend: core.RecMove,
		What:   whatVM,
		Effect: effectVM,
		Reason: reasonVM,
		Advice: adviceVM,
	}))
	add(forEachOS("lima-vms", perOS{
		mac:  []string{"~/.lima", "~/.colima"},
		unix: []string{"~/.lima", "~/.colima"},
	}, Rule{
		Title: "Lima / Colima virtual machines", Category: core.CatVM,
		Risk: core.RiskCaution, Regen: core.RegenPartly, Recommend: core.RecAdvice, AdviceOnly: true,
		What:   "Linux virtual machines run by Lima or Colima, often used to run Docker containers.",
		Effect: "A deleted machine loses everything inside it, including Docker images and containers it held.",
		Reason: "The tools keep track of their machines, so they should remove them themselves.",
		Advice: "List them with `limactl list` (or `colima list`) and delete unused ones with `limactl delete <name>` (or `colima delete`). For Docker data only, `docker system prune` frees space inside the machine.",
	}))
	// rclone keeps files written to a mount here until they are uploaded:
	// the only copy of them, so never a plain cache.
	add(forEachOS("rclone-cache", perOS{
		mac:  []string{"$RCLONE_CACHE_DIR", "~/Library/Caches/rclone", "$XDG_CACHE_HOME/rclone"},
		unix: []string{"$RCLONE_CACHE_DIR", "$XDG_CACHE_HOME/rclone"},
		win:  []string{"$RCLONE_CACHE_DIR", "%LOCALAPPDATA%/rclone"},
	}, Rule{
		Title: "rclone cache", Category: core.CatCache,
		Risk: core.RiskCareful, Regen: core.RegenPartly, Recommend: core.RecReview,
		What:   "Files rclone keeps for cloud drives you mount with `rclone mount`, including files you saved to a mount that are not uploaded yet.",
		Effect: "Files that were waiting to be uploaded are lost for good. Everything else is downloaded again from the cloud when you open it.",
		Reason: "With `--vfs-cache-mode writes` or `full`, files saved while offline or while rclone was stopped exist only here until rclone uploads them.",
		Advice: "Start the mount again with the same settings and wait until the log says the uploads are done, then stop it before deleting this. rclone trims this cache itself with `--vfs-cache-max-size` and `--vfs-cache-max-age`.",
	}))
	// renv (R) installs packages into one global cache and links every
	// project's library to it.
	add(forEachOS("renv-cache", perOS{
		mac: []string{"~/Library/Caches/org.R-project.R/R/renv", "$XDG_CACHE_HOME/R/renv",
			"~/Library/Application Support/renv", "$RENV_PATHS_CACHE"},
		unix: []string{"$XDG_CACHE_HOME/R/renv", "$XDG_DATA_HOME/renv", "$RENV_PATHS_CACHE"},
		win:  []string{"%LOCALAPPDATA%/R/cache/R/renv", "%LOCALAPPDATA%/renv", "$RENV_PATHS_CACHE"},
	}, Rule{
		Title: "renv package cache (R)", Category: core.CatCache,
		Risk: core.RiskCaution, Regen: core.RegenPartly, Recommend: core.RecAdvice, AdviceOnly: true,
		What:   "The R packages renv installed, shared by all your renv projects. Each project's library only links to the packages here.",
		Effect: "Every renv project stops finding its packages until you run `renv::restore()` in it, which downloads and often compiles them again. Packages installed from GitHub or from a local file may not install again.",
		Reason: "Deleting the folder breaks every renv project at once. renv's own clean-up removes only what no project uses.",
		Advice: "In R, run `renv::clean()` inside a project to remove packages it no longer uses, or `renv::purge(\"<package>\")` to remove one package from the cache.",
	}))
	add(forEachOS("r-caches", perOS{
		mac:  []string{"~/Library/Caches/org.R-project.R/R/*", "$XDG_CACHE_HOME/R/*"},
		unix: []string{"$XDG_CACHE_HOME/R/*"},
	}, Rule{
		Title: "R package caches", Group: "R package caches", Each: true, Kind: DirKind,
		Exclude:  []string{"renv"},
		Label:    suffixLabel("cache (R)"),
		Category: core.CatCache, Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
		What:   "Files an R package keeps to work faster, such as downloads (pak, BiocFileCache) or saved results.",
		Effect: "The package downloads or computes what it needs again the next time you use it.",
		Reason: reasonCache,
		Advice: "Quit R and RStudio first.",
	}))
	return rs
}

// appRules covers caches and data of common desktop apps.
func appRules() []Rule {
	var rs []Rule
	add := func(r []Rule) { rs = append(rs, r...) }

	electron := func(id, name string, w perOS, extra ...string) []Rule {
		subs := append([]string{"Cache", "Code Cache", "GPUCache", "Service Worker/CacheStorage"}, extra...)
		w.mac, w.unix, w.win = under(w.mac, subs...), under(w.unix, subs...), under(w.win, subs...)
		return forEachOS(id, w, Rule{
			Title: name + " caches", Category: core.CatCache,
			Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
			What:   name + "'s caches: downloaded images and files, web data and compiled code it keeps to start faster.",
			Effect: name + " downloads or rebuilds what it needs, so it may be a little slower at first. You stay signed in; settings and messages are not touched.",
			Reason: reasonCache,
			Advice: quit(name),
		})
	}
	add(electron("vscode-caches", "VS Code", perOS{
		mac:  []string{"~/Library/Application Support/Code"},
		unix: []string{"$XDG_CONFIG_HOME/Code"},
		win:  []string{"%APPDATA%/Code"},
	}, "CachedData", "CachedExtensionVSIXs"))
	add(electron("cursor-caches", "Cursor", perOS{
		mac:  []string{"~/Library/Application Support/Cursor"},
		unix: []string{"$XDG_CONFIG_HOME/Cursor"},
		win:  []string{"%APPDATA%/Cursor"},
	}, "CachedData", "CachedExtensionVSIXs"))
	add(electron("slack-caches", "Slack", perOS{
		mac: []string{"~/Library/Application Support/Slack",
			"~/Library/Containers/com.tinyspeck.slackmacgap/Data/Library/Application Support/Slack"},
		unix: []string{"$XDG_CONFIG_HOME/Slack"},
		win:  []string{"%APPDATA%/Slack"},
	}))
	add(electron("discord-caches", "Discord", perOS{
		mac:  []string{"~/Library/Application Support/discord"},
		unix: []string{"$XDG_CONFIG_HOME/discord"},
		win:  []string{"%APPDATA%/discord"},
	}))
	add(electron("teams-classic-caches", "Microsoft Teams (classic)", perOS{
		mac: []string{"~/Library/Application Support/Microsoft/Teams"},
		win: []string{"%APPDATA%/Microsoft/Teams"},
	}))
	// The new Teams app keeps its web caches in WebView2 profiles on
	// Windows and in its app container on macOS.
	add(forEachOS("teams-caches", perOS{
		mac: []string{"~/Library/Containers/com.microsoft.teams2/Data/Library/Caches"},
		win: under([]string{"%LOCALAPPDATA%/Packages/MSTeams_8wekyb3d8bbwe/LocalCache/Microsoft/MSTeams/EBWebView/*"},
			"Cache", "Code Cache", "GPUCache", "Service Worker/CacheStorage"),
	}, Rule{
		Title: "Microsoft Teams caches", Category: core.CatCache,
		Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
		What:   "Microsoft Teams' caches: downloaded images and files, web data and compiled code it keeps to start faster.",
		Effect: "Teams downloads or rebuilds what it needs, so it may be a little slower at first. You stay signed in; chats, files and settings are not touched.",
		Reason: reasonCache,
		Advice: quit("Microsoft Teams"),
	}))
	add(forEachOS("spotify-cache", perOS{
		mac:  []string{"~/Library/Caches/com.spotify.client", "~/Library/Application Support/Spotify/PersistentCache"},
		unix: []string{"$XDG_CACHE_HOME/spotify", "~/snap/spotify/common/.cache/spotify"},
		win: []string{"%LOCALAPPDATA%/Spotify/Storage", "%LOCALAPPDATA%/Spotify/Data",
			"%LOCALAPPDATA%/Packages/SpotifyAB.SpotifyMusic_*/LocalCache/Spotify/Data"},
	}, Rule{
		Title: "Spotify cache", Category: core.CatCache,
		Risk: core.RiskCaution, Regen: core.RegenYes, Recommend: core.RecDelete,
		What:   "Music Spotify saved while you listened, and songs downloaded for offline listening.",
		Effect: "Songs stream again when you play them. Playlists you downloaded for offline listening need downloading again.",
		Reason: "Spotify can let this grow to many GB. Your playlists and library are stored online and are not touched.",
		Advice: "Quit Spotify first. In Spotify, Settings > Storage can clear the cache and shows what it uses.",
	}))
	add(forEachOS("adobe-media-cache", perOS{
		mac: []string{"~/Library/Application Support/Adobe/Common/Media Cache Files",
			"~/Library/Application Support/Adobe/Common/Media Cache"},
		win: []string{"%APPDATA%/Adobe/Common/Media Cache Files", "%APPDATA%/Adobe/Common/Media Cache"},
	}, Rule{
		Title: "Adobe media cache", Category: core.CatCache,
		Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
		What:   "Audio and video preview files that Premiere Pro, After Effects and Media Encoder create for footage you imported.",
		Effect: "Adobe apps rebuild them when you open a project again, which can take a while for big projects. Your projects and footage are not touched.",
		Reason: "It is a cache, and it keeps files for projects you finished long ago.",
		Advice: "Quit Adobe apps first, or use Premiere Pro > Settings > Media Cache > Delete.",
	}))
	add(forEachOS("steam-games", perOS{
		mac: []string{"~/Library/Application Support/Steam/steamapps"},
		unix: []string{"$XDG_DATA_HOME/Steam/steamapps", "~/.steam/debian-installation/steamapps", "~/.steam/steam/steamapps",
			"~/.var/app/com.valvesoftware.Steam/.local/share/Steam/steamapps", "~/snap/steam/common/.local/share/Steam/steamapps"},
		win: []string{"%ProgramFiles(x86)%/Steam/steamapps"},
	}, Rule{
		Title: "Steam games", Category: core.CatApp,
		Risk: core.RiskCaution, Regen: core.RegenYes, Recommend: core.RecAdvice, AdviceOnly: true,
		What:   "Games installed with Steam, with their downloads and shader caches.",
		Effect: "An uninstalled game must be downloaded again to play. Steam Cloud saves come back; saves that are only on this computer may not.",
		Reason: "Steam keeps track of its games, and deleting files here makes it think they are broken.",
		Advice: "In Steam open Library, right-click a game you no longer play > Manage > Uninstall. Steam > Settings > Storage shows which games take the most space.",
	}))
	add(forEachOS("steam-web-cache", perOS{
		mac: []string{"~/Library/Application Support/Steam/config/htmlcache"},
		unix: []string{"$XDG_DATA_HOME/Steam/config/htmlcache", "~/.steam/debian-installation/config/htmlcache",
			"~/.steam/steam/config/htmlcache", "~/.var/app/com.valvesoftware.Steam/.local/share/Steam/config/htmlcache"},
		win: []string{"%LOCALAPPDATA%/Steam/htmlcache"},
	}, Rule{
		Title: "Steam web cache", Category: core.CatCache,
		Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
		What:   "The cache of the web pages Steam shows inside the app, such as the Store and the Community pages.",
		Effect: "Store pages load a little slower the first time. Your games, saves and Steam login are not touched.",
		Reason: reasonCache,
		Advice: quit("Steam"),
	}))
	return rs
}

// catchAllRules report every remaining folder in the standard cache
// locations. They come last so the specific rules above explain the
// folders they know better; folders that hold something a specific rule
// covers deeper inside are excluded here.
func catchAllRules() []Rule {
	appCaches := Rule{
		Title: "App caches", Group: "App caches", Each: true,
		Label:    suffixLabel("cache"),
		Category: core.CatCache, Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
		What:   whatAppCache,
		Effect: effectAppCache,
		Reason: reasonCache,
		Advice: "Quit the app it belongs to first.",
	}
	apple := appCaches
	apple.ID, apple.OS, apple.Paths = "mac-apple-caches", onOS(macOS), []string{"~/Library/Caches/com.apple.*"}
	apple.Title, apple.Group = "macOS caches", "macOS caches"
	apple.Recommend = core.RecReview
	apple.What = "Temporary files kept by macOS or one of Apple's apps."
	apple.Effect = "macOS rebuilds what it needs. Some may be in use right now, so they come back quickly."
	apple.Reason = "Safe, but macOS often refills these soon, so clearing them rarely frees space for long."
	apple.Advice = "Quit the Apple app it belongs to first; restarting the Mac afterwards is a good idea."

	// Folders a specific rule looks into more closely. Detect leaves them
	// to that rule anyway (see Rule); naming them keeps the catalog clear.
	// The same list serves every catch-all, because a variable such as
	// XDG_CACHE_HOME may point one at the other's folder.
	shared := []string{"Google", "BraveSoftware", "JetBrains", "huggingface", "lm-studio", "R", "org.R-project.R"}

	mac := appCaches
	mac.ID, mac.OS, mac.Paths = "mac-app-caches", onOS(macOS), []string{"~/Library/Caches/*"}
	mac.Exclude = append(slices.Clone(shared), "com.apple.*")

	macDot := appCaches
	macDot.ID, macDot.OS, macDot.Paths = "mac-tool-caches", onOS(macOS), []string{"$XDG_CACHE_HOME/*"}
	macDot.Title, macDot.Group = "Tool caches (~/.cache)", "Tool caches"
	macDot.What = "Temporary files a command-line tool keeps in ~/.cache to work faster."
	macDot.Effect = "The tool rebuilds or downloads what it needs the next time you use it."
	macDot.Advice = ""
	macDot.Exclude = append(slices.Clone(shared), "com.apple.*")

	unix := appCaches
	unix.ID, unix.OS, unix.Paths = "unix-app-caches", onOS(unixOS), []string{"$XDG_CACHE_HOME/*"}
	unix.Exclude = slices.Clone(shared)

	flatpak := appCaches
	flatpak.ID, flatpak.OS, flatpak.Paths = "unix-flatpak-app-caches", onOS(unixOS), []string{"~/.var/app/*/cache"}
	flatpak.Title, flatpak.Group = "Flatpak app caches", "App caches"
	flatpak.Kind = DirKind
	flatpak.Label = parentLabel("cache")

	return []Rule{apple, mac, macDot, flatpak, unix}
}
