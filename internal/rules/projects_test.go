package rules

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Z4K10-AI/askclean/internal/core"
)

func TestProjectRules(t *testing.T) {
	h := fakeEnv(t)
	root := filepath.Join(h, "code")
	w := func(p string, size int) string { return write(t, root+"/"+p, size) }

	w("web1/package.json", 10)
	w("web1/node_modules/react/index.js", 20_000)
	w("web2/package.json", 10)
	w("web2/node_modules/x/index.js", 10_000)
	w("web2/.next/cache/x", 5_000)
	w("stray/node_modules/x/index.js", 10_000) // no package.json: not a project
	w("nested/app/package.json", 10)
	w("nested/app/node_modules/pkg/node_modules/deep/x", 3_000) // inside a match: never separate
	w("rust/Cargo.toml", 10)
	w("rust/target/debug/app", 30_000)
	w("java/pom.xml", 10)
	w("java/target/classes/A.class", 4_000)
	w("both/Cargo.toml", 10)
	w("both/pom.xml", 10)
	w("both/target/x", 1_000) // Rust wins: listed first
	w("android/settings.gradle", 10)
	w("android/build/outputs/x", 6_000)
	w("android/.gradle/8.5/x", 2_000)
	w("android/app/build.gradle", 10)
	w("android/app/build/intermediates/x", 7_000)
	w("android/app/src/main/build/x", 500) // not a Gradle project folder
	w("py/.venv/pyvenv.cfg", 10)
	w("py/.venv/lib/python3.12/site-packages/pkg/__pycache__/m.pyc", 8_000)
	w("py/src/__pycache__/m.cpython-312.pyc", 1_000)
	w("py/.pytest_cache/v/x", 100)
	w("py/.mypy_cache/3.12/x", 100)
	w("py/env/pyvenv.cfg", 10) // a virtualenv with another name: never searched
	w("py/env/lib/site-packages/__pycache__/x.pyc", 5_000)
	w("conda/conda-meta/history", 10)
	w("conda/lib/__pycache__/x.pyc", 5_000)
	w("notvenv/.venv/x", 1_000) // no pyvenv.cfg: not a virtualenv
	w(".hidden/proj/package.json", 10)
	w(".hidden/proj/node_modules/x", 9_000)
	w("Some.app/Contents/Resources/app/package.json", 10)
	w("Some.app/Contents/Resources/app/node_modules/x", 9_000)
	w("unity/ProjectSettings/ProjectVersion.txt", 10)
	w("unity/Library/Artifacts/x", 9_000)
	w("unity/Assets/scene.unity", 9_000)
	w("ng/angular.json", 10)
	w("ng/.angular/cache/x", 2_000)
	w("tf/main.tf", 10)
	w("tf/.terraform/providers/x", 3_000)
	w("dotnet/App.csproj", 10)
	w("dotnet/bin/Debug/App.dll", 3_000)
	w("dotnet/obj/x", 1_000)
	w("ios/Podfile", 10)
	w("ios/Pods/Lib/x", 2_000)
	w("d1/d2/d3/d4/proj/package.json", 10)
	w("d1/d2/d3/d4/proj/node_modules/x", 1_000) // deeper than MaxDepth
	symlink(t, filepath.Join(root, "web1"), filepath.Join(root, "link-to-web1"))
	outside := t.TempDir()
	write(t, outside+"/package.json", 10)
	write(t, outside+"/node_modules/x", 50_000)
	symlink(t, outside, filepath.Join(root, "linked-project"))

	items := detectAll(t, Options{Home: h, ProjectRoots: []string{root}, MaxDepth: 4}, nil, ProjectRules())
	p := func(rel ...string) []string {
		var out []string
		for _, r := range rel {
			out = append(out, filepath.Join(root, filepath.FromSlash(r)))
		}
		return out
	}
	tests := []struct {
		rule  string
		title string
		paths []string
	}{
		{"project-node-modules", "node_modules in 3 projects", p("nested/app/node_modules", "web1/node_modules", "web2/node_modules")},
		{"project-next-build", "Next.js build cache (.next) in 1 project", p("web2/.next")},
		{"project-rust-target", "Rust build output (target) in 2 projects", p("both/target", "rust/target")},
		{"project-maven-target", "Maven build output (target) in 1 project", p("java/target")},
		{"project-gradle-build", "Gradle build folders (build, .gradle) in 2 projects", p("android/.gradle", "android/app/build", "android/build")},
		{"project-python-venv", "Python virtual environment (.venv) in ~" + string(filepath.Separator) + filepath.Join("code", "py"), p("py/.venv")},
		{"project-pycache", "__pycache__ in 1 folder", p("py/src/__pycache__")},
		{"project-python-tool-caches", "Python tool caches (.pytest_cache, .mypy_cache, .ruff_cache) in 1 folder", p("py/.mypy_cache", "py/.pytest_cache")},
		{"project-unity-library", "Unity project cache (Library) in 1 project", p("unity/Library")},
		{"project-js-tool-caches", "JavaScript build caches (.parcel-cache, .turbo, .angular/cache) in 1 project", p("ng/.angular/cache")},
		{"project-terraform", "Terraform providers (.terraform) in ~" + string(filepath.Separator) + filepath.Join("code", "tf"), p("tf/.terraform")},
		{"project-dotnet-build", ".NET build output (bin, obj) in 1 project", p("dotnet/bin", "dotnet/obj")},
		{"project-pods", "CocoaPods (Pods) in 1 project", p("ios/Pods")},
	}
	for _, tc := range tests {
		it := one(t, items, tc.rule)
		if it.Title != tc.title || !slices.Equal(it.Paths, tc.paths) {
			t.Errorf("%s:\n got  %q %v\n want %q %v", tc.rule, it.Title, it.Paths, tc.title, tc.paths)
		}
		if it.Group != ProjectGroup || it.Category != core.CatBuild {
			t.Errorf("%s: group %q category %q", tc.rule, it.Group, it.Category)
		}
		var sum int64
		for _, path := range it.Paths {
			sum += allocated(t, path)
		}
		if it.Size != sum {
			t.Errorf("%s: size %d, want the sum %d", tc.rule, it.Size, sum)
		}
	}
	if len(items) != len(tests) {
		t.Errorf("got %d items, want %d: %v", len(items), len(tests), titles(items))
	}
	for _, bad := range []string{"stray", ".hidden", "Some.app", "py/env", "conda", "notvenv", "d1", "linked-project", "link-to-web1", "unity/Assets", "android/app/src"} {
		for _, it := range items {
			for _, path := range it.Paths {
				if strings.HasPrefix(path, filepath.Join(root, filepath.FromSlash(bad))) {
					t.Errorf("%s must not be reported (found %s)", bad, path)
				}
			}
		}
	}
	venv := one(t, items, "project-python-venv")
	if venv.Risk != core.RiskCaution || venv.Regenerates != core.RegenPartly {
		t.Errorf("virtualenvs are caution / partly: %v %v", venv.Risk, venv.Regenerates)
	}
	if nm := one(t, items, "project-node-modules"); !strings.Contains(nm.Effect, "npm install") {
		t.Errorf("node_modules must explain how it comes back: %q", nm.Effect)
	}
}

func TestProjectSearchSkipsSystemFoldersInHome(t *testing.T) {
	h := fakeEnv(t)
	for _, dir := range []string{"Library/proj", "AppData/proj", "go/pkg/mod/proj", "code/proj"} {
		write(t, h+"/"+dir+"/package.json", 10)
		write(t, h+"/"+dir+"/node_modules/x", 1_000)
	}
	items := detectAll(t, Options{Home: h}, nil, ProjectRules())
	nm := one(t, items, "project-node-modules")
	if want := []string{filepath.Join(h, "code", "proj", "node_modules")}; !slices.Equal(nm.Paths, want) {
		t.Errorf("paths = %v, want %v", nm.Paths, want)
	}
}

func TestProjectItemsPerRoot(t *testing.T) {
	h := fakeEnv(t)
	for _, dir := range []string{"work/a", "work/b", "play/c"} {
		write(t, h+"/"+dir+"/package.json", 10)
		write(t, h+"/"+dir+"/node_modules/x", 1_000)
	}
	roots := []string{filepath.Join(h, "work"), filepath.Join(h, "play"), filepath.Join(h, "work")}
	items := detectAll(t, Options{Home: h, ProjectRoots: roots}, nil, ProjectRules())
	got := titles(byRule(items)["project-node-modules"])
	slices.Sort(got)
	sep := string(filepath.Separator)
	want := []string{"node_modules in 1 project under ~" + sep + "play", "node_modules in 2 projects under ~" + sep + "work"}
	if !slices.Equal(got, want) {
		t.Errorf("titles = %q, want %q", got, want)
	}
}

func TestProjectsMeetCatalog(t *testing.T) {
	h := fakeEnv(t)
	// A project kept inside a folder a catalog rule reports as a whole:
	// the outer catalog item covers it, so it is not listed twice.
	dd := h + "/Library/Developer/Xcode/DerivedData"
	write(t, dd+"/SourcePackages/checkouts/lib/package.json", 10)
	write(t, dd+"/SourcePackages/checkouts/lib/node_modules/x", 1_000)
	write(t, h+"/code/web/package.json", 10)
	write(t, h+"/code/web/node_modules/x", 1_000)
	roots := []string{filepath.Join(h, "Library", "Developer"), filepath.Join(h, "code")}
	items := detectAll(t, Options{Home: h, ProjectRoots: roots}, CatalogFor("darwin"), ProjectRules())
	if got := one(t, items, "mac-xcode-deriveddata").Paths; !slices.Equal(got, []string{filepath.FromSlash(dd)}) {
		t.Errorf("DerivedData paths = %v", got)
	}
	if got := one(t, items, "project-node-modules").Paths; !slices.Equal(got, []string{filepath.Join(h, "code", "web", "node_modules")}) {
		t.Errorf("node_modules paths = %v: the one inside DerivedData is covered by the outer item", got)
	}
}

func TestProjectSearchOff(t *testing.T) {
	h := fakeEnv(t)
	write(t, h+"/code/web/package.json", 10)
	write(t, h+"/code/web/node_modules/x", 1_000)
	items := detectAll(t, Options{Home: h, MaxDepth: -1}, nil, ProjectRules())
	if len(items) != 0 {
		t.Errorf("MaxDepth < 0 must turn the project search off: %v", titles(items))
	}
}
