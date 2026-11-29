package rules

import (
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Z4K10-AI/askclean/internal/core"
)

var kebab = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

var validCategories = []core.Category{
	core.CatCache, core.CatBuild, core.CatInstaller, core.CatLogs, core.CatTrash,
	core.CatVM, core.CatApp, core.CatMedia, core.CatDuplicate, core.CatLarge,
}

// sentence reports whether s reads as finished text. (It may start in
// lower case: many sentences start with a tool's name, like "npm".)
func sentence(s string) bool {
	return s != "" && strings.TrimSpace(s) == s && strings.HasSuffix(s, ".") && !strings.Contains(s, "  ")
}

func TestCatalogRulesAreComplete(t *testing.T) {
	ids := map[string]bool{}
	for _, r := range allRules() {
		name := r.ID
		if name == "" {
			t.Errorf("rule %q has no ID", r.Title)
			continue
		}
		if !kebab.MatchString(r.ID) {
			t.Errorf("%s: ID is not kebab-case", name)
		}
		if ids[r.ID] {
			t.Errorf("%s: duplicate ID", name)
		}
		ids[r.ID] = true
		for field, v := range map[string]string{"Title": r.Title, "What": r.What, "Effect": r.Effect, "Reason": r.Reason} {
			if strings.TrimSpace(v) == "" {
				t.Errorf("%s: empty %s", name, field)
			}
		}
		for field, v := range map[string]string{"What": r.What, "Effect": r.Effect, "Reason": r.Reason} {
			if !sentence(v) {
				t.Errorf("%s: %s is not a full sentence: %q", name, field, v)
			}
		}
		if r.Advice != "" && !sentence(r.Advice) {
			t.Errorf("%s: Advice is not a full sentence: %q", name, r.Advice)
		}

		if len(r.OS) == 0 {
			t.Errorf("%s: no OS", name)
		}
		for _, os := range r.OS {
			if !slices.Contains(validOS, os) {
				t.Errorf("%s: unknown OS %q", name, os)
			}
		}
		want := map[string][]string{
			"mac-": {"darwin"}, "win-": {"windows"}, "linux-": {"linux"},
			"unix-": unixOS, "bsd-": {"freebsd", "dragonfly"},
		}
		matched := false
		for prefix, oses := range want {
			if strings.HasPrefix(r.ID, prefix) {
				matched = true
				if !slices.Equal(r.OS, oses) {
					t.Errorf("%s: OS = %v, want %v for prefix %q", name, r.OS, oses, prefix)
				}
			}
		}
		if !matched {
			t.Errorf("%s: ID must start with mac-, win-, linux-, unix- or bsd-", name)
		}

		if !slices.Contains(validCategories, r.Category) {
			t.Errorf("%s: unknown category %q", name, r.Category)
		}
		if r.Risk < core.RiskSafe || r.Risk > core.RiskCareful {
			t.Errorf("%s: bad risk %d", name, r.Risk)
		}
		if r.Regen == core.RegenUnknown || r.Regen > core.RegenNo {
			t.Errorf("%s: regen must be yes, partly or no", name)
		}
		if r.Recommend < core.RecReview || r.Recommend > core.RecAdvice {
			t.Errorf("%s: bad recommendation %d", name, r.Recommend)
		}
		if r.AdviceOnly != (r.Recommend == core.RecAdvice) {
			t.Errorf("%s: AdviceOnly and Recommend 'see advice' must go together", name)
		}
		if r.AdviceOnly && r.Advice == "" {
			t.Errorf("%s: advice-only rule without Advice", name)
		}
		if r.Risk == core.RiskCareful && r.Recommend == core.RecDelete {
			t.Errorf("%s: never recommend deleting something careful", name)
		}
		if r.Regen == core.RegenNo && r.Risk == core.RiskSafe && r.Category != core.CatLogs {
			t.Errorf("%s: something that never comes back is not 'safe' unless it is a log", name)
		}
		if r.Each && r.Group == "" {
			t.Errorf("%s: Each rule needs a Group", name)
		}
		if !r.Each && (r.Group != "" || r.Label != nil) {
			t.Errorf("%s: Group and Label are only for Each rules", name)
		}
		if len(r.Paths) == 0 && !r.AdviceOnly {
			t.Errorf("%s: a tip (no paths) must be advice-only", name)
		}
		if r.MinSize < 0 {
			t.Errorf("%s: negative MinSize", name)
		}
		if r.MinAge < 0 {
			t.Errorf("%s: negative MinAge", name)
		}
		if r.Unreadable != "" && !sentence(r.Unreadable) {
			t.Errorf("%s: Unreadable is not a full sentence: %q", name, r.Unreadable)
		}
		if r.Also != nil && !r.Each {
			t.Errorf("%s: Also is only for Each rules", name)
		}
		if (r.Versions == nil) != (r.Newest == nil) || r.Versions != nil && !r.Each {
			t.Errorf("%s: Versions and Newest go together, on Each rules", name)
		}
		if v := r.Newest; v != nil {
			if !sentence(v.Effect) || !sentence(v.Reason) {
				t.Errorf("%s: Newest texts must be full sentences", name)
			}
			if v.Recommend == core.RecAdvice || r.AdviceOnly {
				t.Errorf("%s: Newest cannot change whether askclean acts itself", name)
			}
			if v.Risk == core.RiskCareful && v.Recommend == core.RecDelete || v.Regen == core.RegenNo && v.Risk == core.RiskSafe {
				t.Errorf("%s: Newest breaks the rating rules", name)
			}
			if v.Risk < r.Risk {
				t.Errorf("%s: the version in use cannot be safer than an old one", name)
			}
		}
		// Advice must never send people to a button that erases data as a
		// way to free space without saying so.
		for _, button := range []string{"Purge data", "Reset to factory defaults"} {
			if strings.Contains(r.Advice, button) && !strings.Contains(r.Advice, "erase") {
				t.Errorf("%s: Advice mentions %q without warning that it erases data", name, button)
			}
		}
		// askclean asks what to do when a file is in use; it never skips one
		// on its own, so no text may promise that.
		for _, text := range []string{r.What, r.Effect, r.Reason, r.Advice} {
			if strings.Contains(text, "are skipped") {
				t.Errorf("%s: promises that files in use are skipped: %q", name, text)
			}
		}
		for _, p := range r.Paths {
			checkPattern(t, name, p)
		}
		for _, e := range r.Exclude {
			if _, err := filepath.Match(e, ""); err != nil || strings.Contains(e, "/") {
				t.Errorf("%s: bad Exclude %q", name, e)
			}
		}
	}
}

func checkPattern(t *testing.T, name, p string) {
	t.Helper()
	if strings.Contains(p, `\`) || strings.Contains(p, "//") || strings.HasSuffix(p, "/") {
		t.Errorf("%s: pattern %q must use single forward slashes and no trailing slash", name, p)
	}
	head, rest, _ := strings.Cut(p, "/")
	if _, isVar := varName(head); head != "" && head != "~" && !isVar {
		t.Errorf("%s: pattern %q must start with ~, a variable or /", name, p)
	}
	if head == "" && rest == "" {
		t.Errorf("%s: pattern %q is the root", name, p)
	}
	for _, seg := range strings.Split(rest, "/") {
		if seg == "" && rest != "" {
			t.Errorf("%s: pattern %q has an empty segment", name, p)
		}
		if _, isVar := varName(seg); isVar || seg == "~" || seg == "." || seg == ".." {
			t.Errorf("%s: pattern %q: segment %q must be literal", name, p, seg)
		}
		if _, err := filepath.Match(seg, ""); err != nil {
			t.Errorf("%s: pattern %q: bad glob %q", name, p, seg)
		}
	}
}

func TestProjectRulesAreComplete(t *testing.T) {
	ids := map[string]bool{}
	for _, r := range allRules() {
		ids[r.ID] = true
	}
	for _, r := range ProjectRules() {
		name := r.ID
		if !kebab.MatchString(r.ID) || !strings.HasPrefix(r.ID, "project-") {
			t.Errorf("%s: ID must be kebab-case starting with project-", name)
		}
		if ids[r.ID] {
			t.Errorf("%s: duplicate ID", name)
		}
		ids[r.ID] = true
		for field, v := range map[string]string{"What": r.What, "Effect": r.Effect, "Reason": r.Reason} {
			if !sentence(v) {
				t.Errorf("%s: %s is not a full sentence: %q", name, field, v)
			}
		}
		if r.Advice != "" && !sentence(r.Advice) {
			t.Errorf("%s: Advice is not a full sentence: %q", name, r.Advice)
		}
		if r.Title == "" || len(r.Names) == 0 {
			t.Errorf("%s: needs a Title and Names", name)
		}
		if r.Category != core.CatBuild {
			t.Errorf("%s: project folders are build output", name)
		}
		if r.Risk == core.RiskCareful || r.Regen == core.RegenNo || r.Regen == core.RegenUnknown || r.Recommend == core.RecAdvice {
			t.Errorf("%s: project folders must be rebuildable and deletable", name)
		}
		// Folders that cost more than time to get back are offered one by
		// one, so the folder of a project in use can be kept.
		if (r.Risk != core.RiskSafe || r.Regen != core.RegenYes) && !r.Each {
			t.Errorf("%s: a folder that is not plainly safe needs one item per folder (Each)", name)
		}
		if r.Each && r.One == "" {
			t.Errorf("%s: an Each project rule needs One", name)
		}
		for _, n := range append(append([]string{}, r.Names...), r.Inside...) {
			if strings.ContainsAny(n, `*?[\`) || strings.HasPrefix(n, "/") || n == "" {
				t.Errorf("%s: name %q must be a plain relative name", name, n)
			}
		}
		for _, m := range r.Markers {
			if _, err := filepath.Match(m, ""); err != nil || strings.Contains(m, `\`) {
				t.Errorf("%s: bad marker %q", name, m)
			}
		}
	}
}

func TestCatalogForEachOS(t *testing.T) {
	for _, goos := range validOS {
		rs := CatalogFor(goos)
		if len(rs) < 15 {
			t.Errorf("%s: only %d rules", goos, len(rs))
		}
		for _, r := range rs {
			if !slices.Contains(r.OS, goos) {
				t.Errorf("%s: got rule %s for %v", goos, r.ID, r.OS)
			}
		}
	}
	if n := len(CatalogFor("plan9")); n != 0 {
		t.Errorf("plan9: got %d rules, want none", n)
	}
	ids := func(rs []Rule) []string {
		var out []string
		for _, r := range rs {
			out = append(out, r.ID)
		}
		return out
	}
	if !slices.Equal(ids(Catalog()), ids(CatalogFor(runtime.GOOS))) {
		t.Error("Catalog() differs from CatalogFor(runtime.GOOS)")
	}
	bsd := ids(CatalogFor("freebsd"))
	if !slices.Contains(bsd, "bsd-pkg-cache") || !slices.Contains(bsd, "unix-npm-cache") || slices.Contains(bsd, "linux-apt-cache") {
		t.Errorf("freebsd catalog is wrong: %v", bsd)
	}
	for _, want := range []string{"mac-xcode-deriveddata", "mac-trash", "mac-installers-downloads", "mac-app-caches"} {
		if !slices.Contains(ids(CatalogFor("darwin")), want) {
			t.Errorf("darwin catalog lacks %s", want)
		}
	}
	for _, want := range []string{"win-temp", "win-recycle-bin", "win-chrome-cache", "win-wsl-disks"} {
		if !slices.Contains(ids(CatalogFor("windows")), want) {
			t.Errorf("windows catalog lacks %s", want)
		}
	}
}

func TestCatalogReturnsFreshCopies(t *testing.T) {
	a := CatalogFor("darwin")
	a[0].Paths[0] = "changed"
	a[0].OS[0] = "changed"
	b := CatalogFor("darwin")
	if b[0].Paths[0] == "changed" || b[0].OS[0] == "changed" {
		t.Error("CatalogFor shares slices between calls")
	}
	for _, r := range CatalogFor("linux") {
		if r.OS[0] == "changed" {
			t.Errorf("%s: OS list shared", r.ID)
		}
	}
	p := ProjectRules()
	p[0].Names[0] = "changed"
	if ProjectRules()[0].Names[0] == "changed" {
		t.Error("ProjectRules shares slices between calls")
	}
}

// TestCatchAllRulesYieldToSpecificOnes checks the catalog's ordering
// contract: when a wildcard rule (such as "every folder in ~/Library/Caches")
// would match a folder that a more specific rule explains, the specific
// rule must come first (same folder) or the wildcard rule must exclude the
// folder (the specific rule looks deeper inside it). Otherwise the
// specific explanation would be lost.
func TestCatchAllRulesYieldToSpecificOnes(t *testing.T) {
	for _, name := range catalogVars() {
		t.Setenv(name, "")
	}
	old := sysRoot
	sysRoot = t.TempDir()
	defer func() { sysRoot = old }()
	home := filepath.Join(t.TempDir(), "someone") // never created: nothing is read
	t.Setenv("XDG_DOWNLOAD_DIR", filepath.Join(home, "Downloads"))
	x := expander{home: home}

	type pat struct {
		rule int
		raw  string
		full string // expanded, forward slashes, lower case
	}
	for _, goos := range validOS {
		rs := CatalogFor(goos)
		var pats []pat
		for i, r := range rs {
			for _, p := range r.Paths {
				if base, rel, ok := x.split(p); ok {
					full := filepath.ToSlash(filepath.Join(base, filepath.FromSlash(rel)))
					pats = append(pats, pat{i, p, strings.ToLower(full)})
				}
			}
		}
		for _, g := range pats {
			cut := strings.LastIndex(g.full, "/")
			dir, last := g.full[:cut], g.full[cut+1:]
			if !hasMeta(last) {
				continue
			}
			gr := rs[g.rule]
			for _, s := range pats {
				if s.rule == g.rule || !strings.HasPrefix(s.full, dir+"/") {
					continue
				}
				rest := s.full[len(dir)+1:]
				first, _, isDeeper := strings.Cut(rest, "/")
				switch {
				case isDeeper && !hasMeta(first) && matchFold(last, first):
					if !excludedFold(first, gr.Exclude) {
						t.Errorf("%s: %s (%s) must exclude %q because %s (%s) looks inside it",
							goos, gr.ID, g.raw, first, rs[s.rule].ID, s.raw)
					}
				case !isDeeper && matchFold(last, rest) && s.rule > g.rule && !excludedFold(rest, gr.Exclude):
					t.Errorf("%s: %s (%s) must come after %s (%s), or exclude it", goos, gr.ID, g.raw, rs[s.rule].ID, s.raw)
				}
			}
		}
	}
}

func matchFold(pattern, name string) bool {
	ok, err := filepath.Match(strings.ToLower(pattern), strings.ToLower(name))
	return err == nil && ok
}

func excludedFold(name string, patterns []string) bool {
	for _, p := range patterns {
		if matchFold(p, name) {
			return true
		}
	}
	return false
}
