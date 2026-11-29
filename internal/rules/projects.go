package rules

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Z4K10-AI/askclean/internal/core"
)

// projectRules lists the build and dependency folders found inside
// software projects. Order matters when two rules look for the same name
// ("target" for Rust and for Maven): the first whose marker is present
// wins.
func projectRules() []ProjectRule {
	const rebuilt = "Only worth keeping for projects you work on every day; everything comes back with one command."
	return []ProjectRule{
		{
			ID: "project-node-modules", Title: "node_modules",
			Names: []string{"node_modules"}, Markers: []string{"package.json"},
			Category: core.CatBuild, Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
			What:   "Packages installed by npm, Yarn or pnpm for a JavaScript project.",
			Effect: "The project will not run or build until you run `npm install` (or `yarn` / `pnpm install`) in it again.",
			Reason: "Rebuilt from package.json in a minute or two. In projects you are not working on, it is pure waste.",
			Advice: "Close editors and dev servers that use these projects first.",
		},
		{
			ID: "project-next-build", Title: "Next.js build cache (.next)",
			Names: []string{".next"}, Markers: []string{"next.config.*", "package.json"},
			Category: core.CatBuild, Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
			What:   "Build output and cache of a Next.js app.",
			Effect: "Next.js rebuilds it on the next `next dev` or `next build`.",
			Reason: rebuilt,
		},
		{
			ID: "project-nuxt-build", Title: "Nuxt build cache (.nuxt)",
			Names: []string{".nuxt"}, Markers: []string{"nuxt.config.*", "package.json"},
			Category: core.CatBuild, Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
			What:   "Generated files and build cache of a Nuxt app.",
			Effect: "Nuxt recreates it on the next `nuxt dev` or `nuxt build`.",
			Reason: rebuilt,
		},
		{
			ID: "project-svelte-kit", Title: "SvelteKit build cache (.svelte-kit)",
			Names: []string{".svelte-kit"}, Markers: []string{"svelte.config.*", "package.json"},
			Category: core.CatBuild, Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
			What:   "Generated files and build output of a SvelteKit app.",
			Effect: "SvelteKit recreates it on the next `vite dev` or `vite build`.",
			Reason: rebuilt,
		},
		{
			ID: "project-js-tool-caches", Title: "JavaScript build caches (.parcel-cache, .turbo, .angular/cache)",
			Names:    []string{".parcel-cache", ".turbo", ".angular/cache"},
			Markers:  []string{"package.json", "angular.json", "turbo.json"},
			Category: core.CatBuild, Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
			What:   "Caches that Parcel, Turborepo or the Angular CLI keep to make builds faster.",
			Effect: "The next build is slower while the cache is rebuilt.",
			Reason: rebuilt,
		},
		{
			ID: "project-rust-target", Title: "Rust build output (target)",
			Names: []string{"target"}, Markers: []string{"Cargo.toml"},
			Category: core.CatBuild, Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
			What:   "Everything Cargo compiled for a Rust project, often several GB.",
			Effect: "The next `cargo build` compiles everything again, which can take minutes for big projects.",
			Reason: rebuilt,
			Advice: "`cargo clean` in the project does the same thing.",
		},
		{
			ID: "project-maven-target", Title: "Maven build output (target)",
			Names: []string{"target"}, Markers: []string{"pom.xml"},
			Category: core.CatBuild, Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
			What:   "Compiled classes and packaged files Maven built for a Java project.",
			Effect: "The next `mvn package` builds it again.",
			Reason: rebuilt,
			Advice: "`mvn clean` in the project does the same thing.",
		},
		{
			ID: "project-gradle-build", Title: "Gradle build folders (build, .gradle)",
			Names:    []string{"build", ".gradle"},
			Markers:  []string{"build.gradle", "build.gradle.kts", "settings.gradle", "settings.gradle.kts"},
			Category: core.CatBuild, Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
			What:   "Build output and project caches of a Gradle (Java, Kotlin or Android) project.",
			Effect: "The next `./gradlew build` (or build in Android Studio) creates them again and takes longer.",
			Reason: rebuilt,
			Advice: "Stop Gradle first with `./gradlew --stop`, or close the project in your IDE.",
		},
		{
			ID: "project-flutter-build", Title: "Flutter build folders (build, .dart_tool)",
			Names: []string{"build", ".dart_tool"}, Markers: []string{"pubspec.yaml"},
			Category: core.CatBuild, Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
			What:   "Build output and tool caches of a Dart or Flutter project.",
			Effect: "`flutter pub get` and the next build create them again.",
			Reason: rebuilt,
			Advice: "`flutter clean` in the project does the same thing.",
		},
		{
			ID: "project-dotnet-build", Title: ".NET build output (bin, obj)",
			Names: []string{"bin", "obj"}, Markers: []string{"*.csproj", "*.fsproj", "*.vbproj"},
			Category: core.CatBuild, Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
			What:   "Compiled programs and intermediate files of a .NET project.",
			Effect: "The next `dotnet build` (or build in Visual Studio) creates them again.",
			Reason: rebuilt,
			Advice: "If you copied extra files into bin by hand, save them first.",
		},
		{
			ID: "project-pods", Title: "CocoaPods (Pods)",
			Names: []string{"Pods"}, Markers: []string{"Podfile"},
			Category: core.CatBuild, Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
			What:   "Libraries CocoaPods installed for an iOS or Mac project.",
			Effect: "The project will not build until you run `pod install` in it again.",
			Reason: rebuilt,
		},
		{
			ID: "project-swift-build", Title: "Swift package build folders (.build)",
			Names: []string{".build"}, Markers: []string{"Package.swift"},
			Category: core.CatBuild, Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
			What:   "Build output of a Swift package, and the copies of its dependencies that Swift Package Manager downloaded.",
			Effect: "The next `swift build` (or build in Xcode) downloads the dependencies and compiles everything again.",
			Reason: rebuilt,
			Advice: "`swift package clean` removes only the build output; `swift package reset` does the same as deleting it.",
		},
		{
			ID: "project-cmake-build", Title: "CMake build folders (cmake-build-*)",
			Names:    []string{"cmake-build-debug", "cmake-build-release", "cmake-build-relwithdebinfo", "cmake-build-minsizerel"},
			Markers:  []string{"CMakeLists.txt"},
			Category: core.CatBuild, Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
			What:   "Build folders CLion (or another IDE) made for a CMake project, one per build type.",
			Effect: "The IDE runs CMake again and the next build compiles everything again.",
			Reason: rebuilt,
			Advice: "Close the project in your IDE first. If you saved files of your own into a build folder, copy them out first.",
		},
		{
			ID: "project-unreal-cache", Title: "Unreal Engine project caches (Intermediate, DerivedDataCache)",
			Names: []string{"Intermediate", "DerivedDataCache"}, Markers: []string{"*.uproject"},
			Category: core.CatBuild, Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
			What:   "Files Unreal Engine generates for a project: intermediate build files and its local cache of compiled shaders and imported assets. Your content is in other folders.",
			Effect: "Unreal Engine creates them again when you open or build the project; compiling the shaders again can take a long time for big projects.",
			Reason: "Unreal rebuilds them on its own, and they often take tens of GB. In projects you are not working on, they are pure waste.",
			Advice: "Close the project in the Unreal Editor first. The Saved folder (your settings, autosaves and logs) is not included.",
		},
		{
			ID: "project-unity-library", Title: "Unity project cache (Library)",
			Names: []string{"Library"}, Markers: []string{"ProjectSettings/ProjectVersion.txt"},
			Category: core.CatBuild, Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
			What:   "Unity's cache of imported assets for a project. Your scenes and assets are in other folders.",
			Effect: "Unity imports every asset again the next time you open the project, which can take a long time for big projects.",
			Reason: "Unity rebuilds it on its own. In projects you are not working on, it is pure waste.",
			Advice: "Close the project in Unity first.",
		},
		{
			ID: "project-elixir-build", Title: "Elixir build folders (_build, deps)",
			Names: []string{"_build", "deps"}, Markers: []string{"mix.exs"},
			Category: core.CatBuild, Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
			What:   "Compiled code and downloaded dependencies of an Elixir project.",
			Effect: "Run `mix deps.get` and the next `mix compile` to get them back.",
			Reason: rebuilt,
		},
		{
			ID: "project-haskell-build", Title: "Haskell build folders (.stack-work, dist-newstyle)",
			Names: []string{".stack-work", "dist-newstyle"}, Markers: []string{"stack.yaml", "*.cabal", "cabal.project"},
			Category: core.CatBuild, Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
			What:   "Build output of a Haskell project made by Stack or Cabal.",
			Effect: "The next `stack build` or `cabal build` compiles everything again.",
			Reason: rebuilt,
		},
		{
			ID: "project-zig-cache", Title: "Zig build cache",
			Names: []string{".zig-cache", "zig-cache"}, Markers: []string{"build.zig"},
			Category: core.CatBuild, Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
			What:   "Compiler cache of a Zig project.",
			Effect: "The next `zig build` compiles everything again.",
			Reason: rebuilt,
		},
		{
			ID: "project-terraform", Title: "Terraform providers (.terraform)",
			Names: []string{".terraform"}, Markers: []string{"*.tf"},
			Each: true, One: "Terraform providers",
			Category: core.CatBuild, Risk: core.RiskCaution, Regen: core.RegenYes, Recommend: core.RecDelete,
			What:   "Providers and modules Terraform downloaded for a project. Your state files are not in here.",
			Effect: "Run `terraform init` to download them again. If you used Terraform workspaces, the selected workspace resets to 'default', so select yours again before applying.",
			Reason: "A download cache, often hundreds of MB per project.",
		},
		{
			ID: "project-python-venv", Title: "Python virtual environments (.venv, venv)",
			Names: []string{".venv", "venv"}, Inside: []string{"pyvenv.cfg"},
			Each: true, One: "Python virtual environment",
			Category: core.CatBuild, Risk: core.RiskCaution, Regen: core.RegenPartly, Recommend: core.RecReview,
			What:   "A Python virtual environment: a private copy of Python plus the packages installed for one project.",
			Effect: "The project's installed packages are gone. Recreate it with `python -m venv .venv` and reinstall with `pip install -r requirements.txt` (or `uv sync` / `poetry install`).",
			Reason: "Easy to recreate when the project lists its packages (requirements.txt or pyproject.toml); otherwise you may not know exactly what was installed.",
			Advice: "Run `pip freeze > requirements.txt` inside the environment first if the project has no list of its packages.",
		},
		{
			ID: "project-python-tox", Title: "tox environments (.tox)",
			Names: []string{".tox"}, Markers: []string{"tox.ini", "pyproject.toml", "setup.cfg"},
			Category: core.CatBuild, Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
			What:   "Test environments tox created for a Python project.",
			Effect: "tox recreates them the next time you run it, which takes a while.",
			Reason: rebuilt,
		},
		{
			ID: "project-pycache", Title: "__pycache__",
			Names:    []string{"__pycache__"},
			Category: core.CatBuild, Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
			What:   "Compiled Python files (.pyc) Python saves next to your code so it starts faster.",
			Effect: "Python recreates them the next time the code runs.",
			Reason: "Pure cache.",
		},
		{
			ID: "project-python-tool-caches", Title: "Python tool caches (.pytest_cache, .mypy_cache, .ruff_cache)",
			Names:    []string{".pytest_cache", ".mypy_cache", ".ruff_cache"},
			Category: core.CatBuild, Risk: core.RiskSafe, Regen: core.RegenYes, Recommend: core.RecDelete,
			What:   "Caches pytest, mypy and Ruff keep to run faster.",
			Effect: "The next run is slower while the cache is rebuilt. pytest also forgets which tests failed last time.",
			Reason: "Pure cache.",
		},
	}
}

// projUnit is how a project item counts its matches: "projects" when a
// marker proves each match belongs to a project, else "folders".
func projUnit(r *ProjectRule, n int) string {
	unit := "folder"
	if len(r.Markers) > 0 || len(r.Inside) > 0 {
		unit = "project"
	}
	if n != 1 {
		unit += "s"
	}
	return unit
}

// bundleSuffixes are folder name endings of macOS packages and app data
// that look like folders but are documents or apps. Apps (Electron apps in
// particular) contain node_modules folders that must never be touched.
var bundleSuffixes = []string{
	".app", ".bundle", ".framework", ".plugin", ".kext", ".appex", ".xpc",
	".photoslibrary", ".musiclibrary", ".tvlibrary", ".imovielibrary", ".fcpbundle",
	".logicx", ".band", ".xcarchive", ".pvm", ".vmwarevm", ".utm", ".sparsebundle",
}

// projectWalker searches project roots for ProjectRule matches.
type projectWalker struct {
	ctx      context.Context
	rules    []ProjectRule
	maxDepth int
	skip     map[string]bool // normKey of folders never entered
	progress func(string)
	home     string
	found    []cand
}

// findProjects walks each root (up to maxDepth levels below it) and
// returns one candidate per matched folder. It never follows symbolic
// links, never enters a matched folder, hidden folders, app bundles,
// ~/Library, AppData, or folders on another volume.
func findProjects(ctx context.Context, roots []string, home string, maxDepth int, rules []ProjectRule, progress func(string)) ([]cand, error) {
	w := &projectWalker{ctx: ctx, rules: rules, maxDepth: maxDepth, progress: progress, home: home, skip: map[string]bool{}}
	if home != "" {
		for _, s := range []string{"Library", "AppData", "Applications", "snap", "scoop", "go/pkg/mod"} {
			w.skip[normKey(filepath.Join(home, filepath.FromSlash(s)))] = true
		}
	}
	for _, root := range roots {
		fi, err := os.Stat(root)
		if err != nil || !fi.IsDir() {
			continue
		}
		dev, _ := deviceID(fi)
		if err := w.visit(root, root, 0, dev); err != nil {
			return nil, err
		}
	}
	return w.found, nil
}

func (w *projectWalker) visit(root, dir string, depth int, rootDev uint64) error {
	if err := w.ctx.Err(); err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil // unreadable: skip quietly
	}
	if depth <= 1 && w.progress != nil {
		w.progress("looking for project folders in " + tildify(dir, w.home))
	}
	// A Python virtualenv or conda environment that no rule matched by name
	// (e.g. "env"): its site-packages are full of __pycache__ and other
	// look-alikes that belong to installed packages. Never look inside.
	for _, e := range entries {
		if (e.Name() == "pyvenv.cfg" && !e.IsDir()) || (e.Name() == "conda-meta" && e.IsDir()) {
			return nil
		}
	}

	taken := map[string]bool{} // child names that were matched: never entered
	for ri := range w.rules {
		r := &w.rules[ri]
		if !markersPresent(dir, entries, r.Markers) {
			continue
		}
		for _, name := range r.Names {
			first, _, _ := strings.Cut(name, "/")
			e := findEntry(entries, first)
			if e == nil || !e.IsDir() || isLink(e.Type()) {
				continue
			}
			p := filepath.Join(dir, filepath.FromSlash(name))
			if taken[normKey(p)] {
				continue // an earlier rule already claimed it
			}
			if strings.Contains(name, "/") && !plainDir(p) {
				continue
			}
			if len(r.Inside) > 0 && !insidePresent(p, r.Inside) {
				continue
			}
			taken[normKey(p)] = true
			taken[normKey(filepath.Join(dir, first))] = true
			w.found = append(w.found, cand{rule: -1, proj: ri, root: root, project: dir, path: p})
		}
	}

	if depth >= w.maxDepth {
		return nil
	}
	for _, e := range entries {
		if !e.IsDir() || isLink(e.Type()) {
			continue
		}
		name := e.Name()
		child := filepath.Join(dir, name)
		if taken[normKey(child)] || skipName(name) || w.skip[normKey(child)] {
			continue
		}
		if info, err := e.Info(); err != nil || isLink(info.Mode()) {
			continue
		} else if dev, ok := deviceID(info); ok && dev != rootDev {
			continue // another volume (network share, external drive) mounted here
		}
		if err := w.visit(root, child, depth+1, rootDev); err != nil {
			return err
		}
	}
	return nil
}

// skipName reports folders that are never searched for projects.
func skipName(name string) bool {
	if strings.HasPrefix(name, ".") || name == "node_modules" || name == "$RECYCLE.BIN" {
		return true
	}
	lower := strings.ToLower(name)
	for _, s := range bundleSuffixes {
		if strings.HasSuffix(lower, s) {
			return true
		}
	}
	return false
}

func findEntry(entries []fs.DirEntry, name string) fs.DirEntry {
	for _, e := range entries {
		if sameName(e.Name(), name) {
			return e
		}
	}
	return nil
}

// markersPresent reports whether at least one marker exists in dir (true
// when there are no markers).
func markersPresent(dir string, entries []fs.DirEntry, markers []string) bool {
	if len(markers) == 0 {
		return true
	}
	for _, m := range markers {
		if strings.Contains(m, "/") {
			if li, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(m))); err == nil && !isLink(li.Mode()) {
				return true
			}
			continue
		}
		for _, e := range entries {
			if !e.IsDir() && !isLink(e.Type()) && matchName(m, e.Name()) {
				return true
			}
		}
	}
	return false
}

// insidePresent reports whether one of the named regular files exists
// inside dir.
func insidePresent(dir string, names []string) bool {
	for _, n := range names {
		if li, err := os.Lstat(filepath.Join(dir, n)); err == nil && li.Mode().IsRegular() {
			return true
		}
	}
	return false
}

// plainDir reports whether p is a real folder, not a link to one. It is
// used for the last part of nested names such as ".angular/cache" (the
// first part is checked from the folder listing).
func plainDir(p string) bool {
	li, err := os.Lstat(p)
	return err == nil && li.IsDir() && !isLink(li.Mode())
}

// tildify shortens paths inside home to "~/..." for progress messages.
func tildify(p, home string) string {
	if home == "" {
		return p
	}
	if rel, err := filepath.Rel(home, p); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		if rel == "." {
			return "~"
		}
		return "~" + string(filepath.Separator) + rel
	}
	return p
}
