package scan

import (
	"archive/zip"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Z4K10-AI/askclean/internal/core"
	"github.com/Z4K10-AI/askclean/internal/fsutil"
)

// personalMinSize is the threshold inside the person's own folders
// (personalFolders) when Unknown is given no minSize: 100 MB, so that what
// fills Downloads or Documents is listed too, not only things over 1 GB.
// Tests lower it.
var personalMinSize int64 = 100_000_000

// staleAfter is how long nothing in an item must have changed before askclean
// suggests reviewing it instead of keeping it.
const staleAfter = 365 * 24 * time.Hour

// now is the current time; tests replace it.
var now = time.Now

// appFolders returns the folders where installed macOS apps live; tests
// replace it.
var appFolders = func(home string) []string {
	return []string{"/Applications", filepath.Join(home, "Applications")}
}

// personalFolders returns the folders that hold the person's own files
// (fsutil.PersonalFolders). Inside them Unknown lists smaller things and
// suggests what to do from what each thing is and when it last changed.
var personalFolders = fsutil.PersonalFolders

// nearPersonal reports whether p is, is inside, or holds one of the personal
// folders: there, smaller things may be listed.
func nearPersonal(p string, personal []string) bool {
	for _, f := range personal {
		if fsutil.IsWithin(p, f) || fsutil.IsWithin(f, p) {
			return true
		}
	}
	return false
}

// personalOf returns the name of the personal folder p is inside (never p
// itself), such as "Downloads".
func personalOf(p string, personal []string) (string, bool) {
	for _, f := range personal {
		if fsutil.IsWithin(p, f) && !fsutil.SamePath(p, f) {
			return filepath.Base(f), true
		}
	}
	return "", false
}

// describePersonal sets the suggestion for an item inside a personal folder.
// askclean suggests deleting only clear leftovers: a .zip whose files are all
// in the folder next to it, and an app in Downloads that is also installed.
// Photos, videos and music keep their "move" suggestion. Anything else is
// "keep" if something in it changed within the last year, and "review" if
// not. Items whose place already decided (a synced folder, app data) and
// things with texts of their own (apps, virtual machines, repositories,
// databases, disk images) are left as they are.
func (d *decider) describePersonal(it *core.Item, n *node) {
	folder, ok := personalOf(n.path, d.personal)
	if !ok || it.AdviceOnly || it.Category == core.CatMedia {
		return
	}
	name := filepath.Base(n.path)
	if ext := strings.ToLower(filepath.Ext(name)); !n.isDir && (ext == ".dmg" || ext == ".pkg") {
		if where, ok := installedApp(installerAppName(name)+".app", d.home); ok {
			it.What = fmt.Sprintf("The installer of %s, which is already installed in %s.", filepath.Base(where), display(filepath.Dir(where), d.home))
			it.Effect = "The installer file is deleted. The installed app is not touched."
			it.Reason = "The app is installed, so its installer is no longer needed; it can be downloaded again if you ever need it."
			it.Advice = adviceFile
			it.Recommend = core.RecDelete
			it.Risk = core.RiskSafe
			it.Regenerates = core.RegenNo
			return
		}
	}
	switch {
	case n.bundle == bundleApp && strings.EqualFold(folder, "Downloads"):
		if where, ok := installedApp(name, d.home); ok {
			it.What = fmt.Sprintf("A copy of the app %s left in your Downloads folder. The same app is installed in %s.", name, display(where, d.home))
			it.Effect = "This copy is deleted. The installed app in " + display(where, d.home) + " is not touched."
			it.Reason = "It is a leftover from installing the app: the installed copy is the one that is used."
			it.Advice = "If you are not sure it is the same version, open the installed app first."
			it.Recommend = core.RecDelete
			it.Risk = core.RiskSafe
			it.Regenerates = core.RegenNo
		}
		return
	case !n.isDir && strings.EqualFold(filepath.Ext(name), ".zip"):
		if dir, ok := unpackedNextTo(n.path); ok {
			it.What = fmt.Sprintf("A .zip archive whose files are all in the folder %s next to it (same names and sizes).", filepath.Base(dir))
			it.Effect = "The archive is deleted. The unpacked folder next to it, with the same files, stays."
			it.Reason = "It has already been unpacked, so the archive only takes space twice."
			it.Advice = "If you changed files in the unpacked folder and want the original versions, keep the archive."
			it.Recommend = core.RecDelete
			it.Risk = core.RiskSafe
			it.Regenerates = core.RegenNo
		}
		return
	case n.bundle != notBundle || n.vcs != "" || n.db != "" || (!n.isDir && isDiskImage(name)):
		return // their own texts already say what deleting them means
	}
	last := time.Unix(0, n.newest)
	when := last.Format("January 2006")
	if n.newest > 0 && now().Sub(last) > staleAfter {
		it.Recommend = core.RecReview
		it.Reason = fmt.Sprintf("Nothing in it has changed since %s, over a year ago. If you no longer need it, delete it; if you might, move it to another drive.", when)
		return
	}
	it.Recommend = core.RecKeep
	it.Reason = fmt.Sprintf("It is in your %s folder and something in it changed in %s, so it is probably something you still use.", folder, when)
}

// installedApp reports where the app called name is installed, if it is.
func installedApp(name, home string) (string, bool) {
	for _, dir := range appFolders(home) {
		p := filepath.Join(dir, name)
		if fi, err := os.Lstat(p); err == nil && fi.IsDir() {
			return p, true
		}
	}
	return "", false
}

// installerAppName guesses the app an installer file installs from its name:
// "Notion Calendar-1.139.0-universal.dmg" and "Claude (1).dmg" give
// "Notion Calendar" and "Claude". The name is cut at " (" and at a "-", "_"
// or space that comes before a version number ("2.1", "v2").
func installerAppName(file string) string {
	base := strings.TrimSuffix(file, filepath.Ext(file))
	if i := strings.Index(base, " ("); i > 0 {
		base = base[:i]
	}
	for i := 1; i+1 < len(base); i++ {
		if !strings.ContainsRune("-_ ", rune(base[i])) {
			continue
		}
		next := base[i+1:]
		if next[0] >= '0' && next[0] <= '9' || len(next) > 1 && (next[0] == 'v' || next[0] == 'V') && next[1] >= '0' && next[1] <= '9' {
			return base[:i]
		}
	}
	return base
}

// unpackedNextTo reports whether every file in the .zip archive at path is
// also in the folder next to it with the archive's name (without .zip), with
// the same size: unpacked straight into that folder, or into a folder of
// that name inside it, as the Finder and Windows Explorer do. macOS's
// __MACOSX entries are left out.
func unpackedNextTo(path string) (string, bool) {
	dir := strings.TrimSuffix(path, filepath.Ext(path))
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
		return "", false
	}
	zr, err := zip.OpenReader(path)
	if err != nil {
		return "", false
	}
	defer zr.Close()
	base := filepath.Base(dir)
	direct, nested := true, true
	files := 0
	for _, f := range zr.File {
		name := f.Name
		if strings.HasSuffix(name, "/") || strings.HasPrefix(name, "__MACOSX/") {
			continue
		}
		rel := filepath.FromSlash(name)
		if !filepath.IsLocal(rel) {
			return "", false
		}
		files++
		direct = direct && sameSizeFile(filepath.Join(dir, rel), f.UncompressedSize64)
		first, rest, cut := strings.Cut(name, "/")
		nested = nested && cut && first == base && sameSizeFile(filepath.Join(dir, filepath.FromSlash(rest)), f.UncompressedSize64)
		if !direct && !nested {
			return "", false
		}
	}
	return dir, files > 0
}

// sameSizeFile reports whether p is a plain file of size bytes.
func sameSizeFile(p string, size uint64) bool {
	fi, err := os.Lstat(p)
	return err == nil && fi.Mode().IsRegular() && uint64(fi.Size()) == size
}
