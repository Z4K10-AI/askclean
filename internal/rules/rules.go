// Package rules is askclean's catalog of known junk (caches, build output,
// installers, logs, emulators, model downloads ...) and the detector that
// finds those things on this computer.
//
// Detecting is read-only: it lists folders and measures them, and never
// changes anything. Every rule explains in plain words what the thing is,
// what happens if it is deleted, whether it comes back, what askclean
// recommends and why. The person always decides.
package rules

import (
	"runtime"
	"slices"
	"time"

	"github.com/Z4K10-AI/askclean/internal/core"
)

// DefaultMinSize is the size below which Detect hides an item when
// Options.MinSize is 0: 50 MB (decimal, like fsutil.Human).
const DefaultMinSize int64 = 50 * 1000 * 1000

// DefaultMaxDepth is how many folder levels below each project root Detect
// looks for project build folders when Options.MaxDepth is 0.
const DefaultMaxDepth = 6

// ProjectGroup is the Group of every item produced by a ProjectRule.
const ProjectGroup = "Project build folders"

// Kind limits what a rule's patterns may match.
type Kind int

const (
	AnyKind  Kind = iota // files and folders
	DirKind              // folders only
	FileKind             // files only
)

// Rule describes one kind of known junk on one or more operating systems.
//
// Path patterns. Each entry of Paths starts with exactly one of:
//
//	~            the home folder (Options.Home)
//	$NAME ${NAME} %NAME%
//	             an environment variable; well-known ones (XDG_CACHE_HOME,
//	             LOCALAPPDATA, APPDATA, CARGO_HOME, GOPATH, HF_HOME ...) fall
//	             back to their usual default under the home folder when unset
//	/            an absolute path (Linux/BSD system folders)
//
// followed by "/" and a relative part written with forward slashes (they
// are converted on Windows). Each segment of the relative part may use glob
// wildcards (* ? [abc]); there are no variables after the first segment.
// Matching is case-insensitive on macOS and Windows. Symbolic links (and
// Windows junctions / cloud placeholders) are never matched or traversed.
//
// A match that holds a place another rule's pattern looks at more closely
// (every folder in ~/Library/Caches includes ~/Library/Caches/Google, where
// the Chrome rule looks at Google/Chrome) is left to that rule and not
// reported, whatever the environment variables point at.
//
// A rule with no Paths is a tip: it is listed in the catalog (so `askclean
// rules` can show it) but Detect never reports it.
type Rule struct {
	// ID is a stable kebab-case name such as "mac-xcode-deriveddata". It is
	// part of core.Item.Key, so it must never change once released.
	ID string
	// Title is the short name of what the rule finds, e.g. "Chrome cache".
	// For Each rules it names the whole set ("Android emulators"); every
	// item then gets its own specific title (see Label).
	Title string
	// Group is set when the rule can produce many items (Each rules), so the
	// checklist can number them #9a, #9b ...
	Group string
	// OS lists the GOOS values the rule applies to.
	OS []string
	// Paths are the patterns to look for (see above).
	Paths []string
	// Exclude lists glob patterns of base names to skip, e.g. the folders
	// inside ~/Library/Caches that a more specific rule explains better.
	Exclude []string
	// Kind limits matches to folders or to files.
	Kind Kind
	// Each: true gives one item per matched path (every emulator, every
	// installer); false gives one item covering every match.
	Each bool
	// Label names the item for one matched path of an Each rule. When nil
	// the path's base name is used.
	Label func(path string) string

	Category  core.Category
	Risk      core.Risk
	Regen     core.Regen
	Recommend core.Recommendation

	What   string // what this is, in plain words
	Effect string // what happens if it is deleted
	Reason string // why askclean recommends what it recommends
	Advice string // extra steps, or the command to run for AdviceOnly rules

	// AdviceOnly: askclean will not delete this itself (it needs admin
	// rights or an app's own command); the person is shown Advice instead.
	AdviceOnly bool
	// MinSize, when above 0, replaces Options.MinSize for this rule.
	MinSize int64

	// Unreadable, when set, is the advice for a folder this rule looks in
	// that exists but cannot be read: on macOS, Mail's folders and the
	// iPhone backups need Full Disk Access. Detect then reports that
	// folder as one advice-only item of unknown size with this advice, so
	// the person learns it is there. Empty: such a folder is left out (or,
	// for an AdviceOnly rule, shown with an unknown size and its Advice).
	Unreadable string
	// MinAge, when above 0, leaves out every match in which something was
	// created or changed less than MinAge ago, because an app may still use
	// it. A folder whose contents cannot all be read is left out too.
	MinAge time.Duration
	// Also, for Each rules, names files that belong to one match and must
	// go with it, such as an Android emulator's .ini file. They become
	// extra paths of the same item. Only existing regular files are used.
	Also func(path string) []string
	// Versions, for Each rules whose matches are one app version each
	// (IntelliJIdea2025.1, IntelliJIdea2025.2 ...), splits a base name into
	// the app and its version numbers (nil when it has none). The newest
	// version of each app found is probably the one in use, so its item,
	// and the item of a name without a version, takes Newest's ratings and
	// texts instead of the rule's own.
	Versions func(name string) (app string, version []int)
	Newest   *Variant
}

// Variant replaces a rule's ratings and two of its texts for some of its
// items (see Rule.Newest).
type Variant struct {
	Risk      core.Risk
	Regen     core.Regen
	Recommend core.Recommendation
	Effect    string
	Reason    string
}

// ProjectRule describes a build or dependency folder inside a software
// project (node_modules, target, .venv ...). Detect looks for these by
// walking the project roots.
type ProjectRule struct {
	// ID is a stable kebab-case name such as "project-node-modules".
	ID string
	// Title is the folder's name as people know it, e.g. "node_modules".
	Title string
	// Names are the folder names to look for. A name may be a short
	// relative path such as ".angular/cache".
	Names []string
	// Markers are glob patterns of file names, at least one of which must
	// exist in the project folder (next to the matched folder) for it to
	// count, e.g. "package.json" for node_modules. A marker containing "/"
	// is a relative path that must exist. Empty: no marker is needed.
	Markers []string
	// Inside are file names, at least one of which must exist inside the
	// matched folder itself (e.g. "pyvenv.cfg" for a Python virtualenv).
	Inside []string
	// Each: one item per matched folder, instead of one item for every
	// match under a project root. Rules whose folders cost more than time
	// to get back (a virtual environment with packages installed by hand)
	// use it, so the person can keep the folder of a project in use and
	// delete the others. Each items are titled "<One> (<folder>) in
	// <project>".
	Each bool
	One  string

	Category  core.Category
	Risk      core.Risk
	Regen     core.Regen
	Recommend core.Recommendation

	What   string
	Effect string
	Reason string
	Advice string
}

// Options tune Detect.
type Options struct {
	// Home is the home folder that "~" in rule patterns stands for. Empty
	// turns off every home-relative rule.
	Home string
	// ProjectRoots are the folders searched for project build folders.
	// Nil means [Home].
	ProjectRoots []string
	// MaxDepth is how many folder levels below each project root are
	// searched; 0 means DefaultMaxDepth and a negative value turns the
	// project search off.
	MaxDepth int
	// MinSize hides items smaller than this many bytes; 0 means
	// DefaultMinSize and a negative value shows everything that is not
	// empty. A rule's own MinSize takes precedence.
	MinSize int64
	// Progress, when set, receives short messages such as "checking Xcode
	// build cache". It is never called from two goroutines at once.
	Progress func(string)
}

// unixOS are the systems that share the freedesktop (XDG) home layout.
var unixOS = []string{"linux", "freebsd", "openbsd", "netbsd", "dragonfly"}

// validOS is every GOOS value a rule may name.
var validOS = append([]string{"darwin", "windows"}, unixOS...)

// CatalogFor returns the rules that apply to goos, in the order Detect
// tries them (specific rules first, catch-all rules last). The slice is a
// fresh copy each call.
func CatalogFor(goos string) []Rule {
	var out []Rule
	for _, r := range allRules() {
		if slices.Contains(r.OS, goos) {
			out = append(out, r)
		}
	}
	return out
}

// Catalog returns the rules for the operating system askclean runs on.
func Catalog() []Rule { return CatalogFor(runtime.GOOS) }

// ProjectRules returns the project build-folder rules (the same on every
// operating system). The slice is a fresh copy each call.
func ProjectRules() []ProjectRule { return projectRules() }
