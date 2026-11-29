package scan

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/Z4K10-AI/askclean/internal/core"
)

// byRel indexes items by their path relative to root, with "/".
func byRel(t *testing.T, root string, items []core.Item) map[string]core.Item {
	t.Helper()
	out := map[string]core.Item{}
	for i, r := range relPaths(t, root, items) {
		out[r] = items[i]
	}
	return out
}

// A repository's .git folder must never be split into pieces such as
// .git/objects/pack: deleting one corrupts the repository and loses
// unpushed work. The same holds for a database server's data folder.
func TestUnknownNeverSplitsRepositoriesOrDatabases(t *testing.T) {
	home := t.TempDir()
	setHome(t, home)
	tree(t, home, map[string]int{
		"Projects/game/.git/lfs/objects/ab/cd": 6 * mib,
		"Projects/game/.git/objects/pack/p1":   2*mib + 512*kib,
		"Projects/game/src/main.c":             10 * kib,
		"Code/site/.hg/store/data/a.i":         3 * mib,
		"Code/site/.hg/store/data/b.i":         3 * mib,
		"Repos/big.git/objects/pack/p1":        3 * mib,
		"Repos/big.git/HEAD":                   1 * kib,
		"Clones/dotfiles.git/.git/objects/p":   3 * mib, // cloned into a folder named like a bare one
		"pg/data/PG_VERSION":                   1 * kib,
		"pg/data/base/16384/1":                 3 * mib,
		"pg/data/base/16385/1":                 3 * mib,
	})
	items := unknown(t, nil, nil, 2*mib)
	got := relPaths(t, home, items)
	slices.Sort(got)
	want := []string{"Clones/dotfiles.git", "Code/site", "Projects/game", "Repos/big.git", "pg/data"}
	if !slices.Equal(got, want) {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
	m := byRel(t, home, items)
	if it := m["Projects/game"]; !strings.Contains(it.What, "Git repository") || !strings.Contains(it.Effect, "history") ||
		!strings.Contains(it.Advice, "git gc") || it.Recommend != core.RecReview {
		t.Errorf("Git repository texts: %+v", it)
	}
	if it := m["Code/site"]; !strings.Contains(it.What, "Mercurial repository") {
		t.Errorf("Mercurial repository texts: %+v", it)
	}
	if it := m["Repos/big.git"]; !strings.Contains(it.What, "bare repository") || it.Recommend != core.RecKeep {
		t.Errorf("bare repository texts: %+v", it)
	}
	if it := m["Clones/dotfiles.git"]; strings.Contains(it.What, "bare") || !strings.Contains(it.What, "Git repository") {
		t.Errorf("a working repository in a folder named x.git: %+v", it)
	}
	if it := m["pg/data"]; !strings.Contains(it.What, "PostgreSQL") || it.Recommend != core.RecKeep {
		t.Errorf("database texts: %+v", it)
	}

	// A root that is itself a repository is never offered; its .git folder
	// may be, as one thing that askclean suggests keeping.
	root := filepath.Join(home, "Projects", "game")
	items = unknown(t, []string{root}, nil, 2*mib)
	if got := relPaths(t, root, items); !slices.Equal(got, []string{".git"}) {
		t.Fatalf("repository root: got %q, want [.git]", got)
	}
	if it := items[0]; it.Recommend != core.RecKeep || !strings.Contains(it.What, "version history") {
		t.Errorf(".git texts: %+v", it)
	}
}

// Deleting or moving something inside a synced folder deletes it from the
// cloud and from every device and person it is shared with: askclean does
// not do that itself and explains the "online-only" option instead.
func TestUnknownCloudFolders(t *testing.T) {
	home := t.TempDir()
	setHome(t, home)
	tree(t, home, map[string]int{
		"Dropbox/Team Shared/Project X/a.bin":                               3 * mib,
		"Dropbox/Other/b.bin":                                               3 * mib,
		"Library/CloudStorage/OneDrive-Personal/Pictures/Camera Roll/a.jpg": 3 * mib,
		"Library/CloudStorage/OneDrive-Personal/Documents/b.bin":            200 * kib,
		"OneDrive - Contoso/Shared/c.bin":                                   3 * mib,
		"OneDrive - Contoso/Other/d.bin":                                    3 * mib,
		"Google Drive/holiday.mov":                                          3 * mib,
		"Google Drive/Work/e.bin":                                           3 * mib,
		"Documents/Box/f.bin":                                               3 * mib, // a folder the person named Box
		"Documents/Other/g.bin":                                             3 * mib,
	})
	items := unknown(t, nil, nil, 2*mib)
	m := byRel(t, home, items)
	cloud := map[string]string{
		"Dropbox/Team Shared/Project X":                               "Dropbox",
		"Library/CloudStorage/OneDrive-Personal/Pictures/Camera Roll": "OneDrive",
		"OneDrive - Contoso/Shared":                                   "OneDrive",
		"Google Drive/holiday.mov":                                    "Google Drive",
	}
	for rel, svc := range cloud {
		it, ok := m[rel]
		if !ok {
			t.Errorf("%s: not reported; got %q", rel, relPaths(t, home, items))
			continue
		}
		if !it.AdviceOnly || it.Recommend != core.RecAdvice {
			t.Errorf("%s: AdviceOnly %v, Recommend %s; askclean must not delete or move it itself", rel, it.AdviceOnly, it.Recommend)
		}
		if !strings.HasPrefix(it.Title, svc+": ") {
			t.Errorf("%s: Title %q does not name %s", rel, it.Title, svc)
		}
		if !strings.Contains(it.What, svc) || !strings.Contains(it.Effect, "online") || !strings.Contains(it.Effect, "every other device") ||
			!strings.Contains(it.Reason, "online-only") || !strings.Contains(it.Advice, svc) {
			t.Errorf("%s: texts do not explain the cloud: %+v", rel, it)
		}
	}
	if it := m["Library/CloudStorage/OneDrive-Personal/Pictures/Camera Roll"]; !strings.Contains(it.Advice, "Free up space") {
		t.Errorf("OneDrive advice: %q", it.Advice)
	}
	if it := m["Documents/Box"]; it.AdviceOnly || strings.Contains(it.What, "sync") {
		t.Errorf("an ordinary folder named Box was treated as cloud storage: %+v", it)
	}

	// The synced folder itself holds many unrelated things, like
	// ~/Documents: it is never offered as one item, the big things inside
	// it are.
	tree(t, home, map[string]int{
		"Nextcloud/Photos/a.bin":                          3 * mib,
		"Nextcloud/Work/b.bin":                            3 * mib,
		"Library/CloudStorage/Box-Box/Shared/c.bin":       3 * mib,
		"Library/CloudStorage/Box-Box/Projects/d.bin":     3 * mib,
		"Library/CloudStorage/Box-Box/Projects/sub/e.bin": 3 * mib,
	})
	items = unknown(t, nil, nil, 2*mib)
	m = byRel(t, home, items)
	for _, rel := range []string{"Nextcloud", "Library/CloudStorage/Box-Box"} {
		if _, ok := m[rel]; ok {
			t.Errorf("the synced folder %s was offered as one item", rel)
		}
	}
	for rel, svc := range map[string]string{"Nextcloud/Photos": "Nextcloud", "Nextcloud/Work": "Nextcloud",
		"Library/CloudStorage/Box-Box/Shared": "Box", "Library/CloudStorage/Box-Box/Projects": "Box"} {
		if it, ok := m[rel]; !ok || !it.AdviceOnly || !strings.HasPrefix(it.Title, svc+": ") {
			t.Errorf("%s: %+v (found %v); got %q", rel, it, ok, relPaths(t, home, items))
		}
	}

	// A synced folder outside the home folder, given as a root.
	other := t.TempDir()
	tree(t, other, map[string]int{"Dropbox/Sub/a.bin": 3 * mib, "Dropbox/Sub2/b.bin": 3 * mib})
	items = unknown(t, []string{filepath.Join(other, "Dropbox")}, nil, 2*mib)
	if len(items) != 2 || !items[0].AdviceOnly || !items[1].AdviceOnly {
		t.Errorf("Dropbox root outside home: %+v", items)
	}
}

// A folder inside an app's data is that app's database, history, media or
// program files: askclean says so, suggests keeping it, never suggests
// moving it, and leaves Messages, Mail and Notes to those apps.
func TestUnknownAppData(t *testing.T) {
	home := t.TempDir()
	setHome(t, home)
	tree(t, home, map[string]int{
		"Library/Application Support/1Password/data/a.bin":                                          3 * mib,
		"Library/Group Containers/group.net.whatsapp.shared/Message/Media/123@s.whatsapp.net/a.jpg": 3 * mib,
		"Library/Messages/chat.db":                                                                  3 * mib,
		"Library/Group Containers/group.com.apple.notes/NoteStore.sqlite":                           3 * mib,
		"Library/Application Support/AddressBook/Sources/X/AddressBook-v22.abcddb":                  3 * mib,
		"AppData/Local/Microsoft/Outlook/ana@example.com.ost":                                       3 * mib,
		".local/share/claude/versions/2.1.0":                                                        3 * mib,
		".local/share/claude/versions/2.0.0":                                                        3 * mib,
		".thunderbird/x.default/Mail/Inbox":                                                         3 * mib,
		".ollama/models/blobs/sha256-1":                                                             3 * mib,
		"AppData/Local/Packages/5319275A.WhatsAppDesktop_cv1g1gvanyjgm/LocalState/a.jpg":            3 * mib,
		"Documents/Shoot/a.jpg":                                                                     3 * mib,
	})
	items := unknown(t, nil, nil, 2*mib)
	m := byRel(t, home, items)

	appData := map[string]string{
		"Library/Application Support/1Password/data":                                          `"1Password" in ~/Library/Application Support`,
		"Library/Group Containers/group.net.whatsapp.shared/Message/Media/123@s.whatsapp.net": `"group.net.whatsapp.shared"`,
		".local/share/claude/versions":                                                        `"claude" in ~/.local/share`,
		".ollama/models/blobs":                                                                "hidden folder ~/.ollama",
		"AppData/Local/Packages/5319275A.WhatsAppDesktop_cv1g1gvanyjgm/LocalState":            `"5319275A.WhatsAppDesktop_cv1g1gvanyjgm"`,
	}
	for rel, owner := range appData {
		it, ok := m[rel]
		if !ok {
			t.Errorf("%s: not reported; got %q", rel, relPaths(t, home, items))
			continue
		}
		if it.Recommend != core.RecKeep || it.Category == core.CatMedia {
			t.Errorf("%s: %s / %s; an app's data must not be suggested for moving or treated as personal media", rel, it.Category, it.Recommend)
		}
		if !strings.Contains(it.What, filepath.FromSlash(owner)) {
			t.Errorf("%s: What %q does not name %s", rel, it.What, owner)
		}
		if it.Effect != effectAppData || it.Reason != reasonAppData {
			t.Errorf("%s: texts %+v", rel, it)
		}
	}
	critical := map[string]string{
		"Library/Messages": "conversations",
		"Library/Group Containers/group.com.apple.notes":    "notes",
		"Library/Application Support/AddressBook/Sources/X": "contacts",
		"AppData/Local/Microsoft/Outlook":                   "email",
		".thunderbird/x.default/Mail":                       "email",
	}
	for rel, holds := range critical {
		it, ok := m[rel]
		if !ok {
			t.Errorf("%s: not reported; got %q", rel, relPaths(t, home, items))
			continue
		}
		if !it.AdviceOnly || it.Recommend != core.RecAdvice || !strings.Contains(it.What, holds) || it.Advice == "" {
			t.Errorf("%s: must be left to its app: %+v", rel, it)
		}
	}
	if it := m["Documents/Shoot"]; it.Category != core.CatMedia || it.Recommend != core.RecMove {
		t.Errorf("the person's own photos: %s / %s", it.Category, it.Recommend)
	}
}

// The notes are read by people who are not experts, after
// "Suggestion: review. ": every text is a full sentence, and a single file
// is spoken of in the singular.
func TestUnknownTextsAreFullSentences(t *testing.T) {
	home := t.TempDir()
	setHome(t, home)
	tree(t, home, map[string]int{
		"Movies/Holiday 2024.mov":                   3 * mib,
		"Documents/Shoot/a.jpg":                     3 * mib,
		"Documents/Mixed/a.bin":                     3 * mib,
		"Documents/big.bin":                         3 * mib,
		"Documents/disk.iso":                        3 * mib,
		"Documents/Ubuntu.utm/Data/disk.qcow2":      3 * mib,
		"Applications/Tool.app/Contents/MacOS/tool": 3 * mib,
		"Projects/game/.git/objects/pack/p":         3 * mib,
		"Dropbox/Shared/a.bin":                      3 * mib,
		"Library/Messages/chat.db":                  3 * mib,
		"Library/Application Support/App/a.bin":     3 * mib,
		"Library/Application Support/App/sub/b.bin": 3 * mib,
	})
	items := unknown(t, nil, nil, 2*mib)
	if len(items) < 10 {
		t.Fatalf("got only %q", relPaths(t, home, items))
	}
	for _, it := range items {
		for field, s := range map[string]string{"What": it.What, "Effect": it.Effect, "Reason": it.Reason, "Advice": it.Advice} {
			if s == "" {
				t.Errorf("%s: %s is empty", it.Title, field)
				continue
			}
			first := []rune(s)[0]
			if !unicode.IsUpper(first) && !strings.HasPrefix(s, "askclean ") && first != '`' {
				t.Errorf("%s: %s does not start a sentence: %q", it.Title, field, s)
			}
			if !strings.HasSuffix(s, ".") {
				t.Errorf("%s: %s does not end with a period: %q", it.Title, field, s)
			}
		}
	}
	m := byRel(t, home, items)
	movie := m["Movies/Holiday 2024.mov"]
	if strings.Contains(movie.Reason, "these") || strings.Contains(movie.Reason, "them") || strings.Contains(movie.Effect, "in it") {
		t.Errorf("a single file is spoken of in the plural: %q / %q", movie.Reason, movie.Effect)
	}
	if strings.Contains(strings.ToLower(movie.Reason), "move to another drive") {
		t.Errorf("the reason repeats the suggestion: %q", movie.Reason)
	}
}

func TestPlaceHelpers(t *testing.T) {
	home := filepath.FromSlash("/home/ana")
	j := func(rel string) string { return filepath.Join(home, filepath.FromSlash(rel)) }
	if got := relParts(j("a/b"), home); !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("relParts = %q", got)
	}
	if relParts(home, home) != nil || relParts(filepath.FromSlash("/home/bob/a"), home) != nil || relParts(j("a"), "") != nil {
		t.Error("relParts outside the base")
	}
	for name, want := range map[string]string{
		"Dropbox": "Dropbox", "Dropbox (Contoso)": "Dropbox", "OneDrive - Contoso": "OneDrive", "Google Drive": "Google Drive",
		"iCloudDrive": "iCloud Drive", "Box": "Box", "Nextcloud": "Nextcloud", "Documents": "", "Boxes": "",
	} {
		if got := syncRootName(name); got != want {
			t.Errorf("syncRootName(%q) = %q, want %q", name, got, want)
		}
	}
	for name, want := range map[string]string{
		"OneDrive-Personal": "OneDrive", "GoogleDrive-ana@example.com": "Google Drive", "Dropbox": "Dropbox", "Acme-Cloud": "Acme",
	} {
		if got := cloudStorageName(name); got != want {
			t.Errorf("cloudStorageName(%q) = %q, want %q", name, got, want)
		}
	}
	if sp, ok := syncPlaceOf(j("Library/Mobile Documents/com~apple~CloudDocs/a"), home, home); !ok || sp.service != "iCloud Drive" {
		t.Errorf("iCloud Drive: %+v %v", sp, ok)
	}
	if _, ok := syncPlaceOf(j("Documents/Dropbox/a"), home, home); ok {
		t.Error("a Dropbox folder inside Documents is not the synced folder")
	}
	if ap, ok := appPlaceOf(j("Library/Containers/com.example.App"), home); !ok || !ap.exact || ap.owner != "com.example.App" {
		t.Errorf("app folder itself: %+v %v", ap, ok)
	}
	if ap, ok := appPlaceOf(j("Library/Developer/Foo"), home); !ok || ap.owner != "Developer" || ap.exact {
		t.Errorf("inside ~/Library: %+v %v", ap, ok)
	}
	if _, ok := appPlaceOf(j("Documents/x"), home); ok {
		t.Error("Documents is not app data")
	}
	if _, ok := appPlaceOf(j("Library"), home); ok {
		t.Error("~/Library itself is not one app's data")
	}
}

func TestAppLabel(t *testing.T) {
	for in, want := range map[string]string{
		"group.net.whatsapp.WhatsApp.shared": "WhatsApp",
		"group.com.apple.notes":              "Notes",
		"com.google.Chrome":                  "Chrome",
		"UBF8T346G9.Office":                  "Office",
		"Notion":                             "Notion",
		"Google":                             "Google",
		"Code - Insiders":                    "Code - Insiders",
		"net.whatsapp.WhatsApp":              "WhatsApp",
	} {
		if got := appLabel(in); got != want {
			t.Errorf("appLabel(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestUnknownAppDataTitlesNameTheApp(t *testing.T) {
	home := t.TempDir()
	setHome(t, home)
	tree(t, home, map[string]int{
		"Library/Group Containers/group.net.whatsapp.WhatsApp.shared/Message/Media/a.bin": 3 * mib,
		"Library/Application Support/Notion/b.bin":                                        3 * mib,
		"Library/Daemon Containers/X/c.bin":                                               3 * mib,
	})
	titles := map[string]string{}
	for _, it := range unknown(t, nil, nil, 2*mib) {
		rel, _ := filepath.Rel(home, it.Paths[0])
		titles[filepath.ToSlash(rel)] = it.Title
	}
	for rel, want := range map[string]string{
		"Library/Group Containers/group.net.whatsapp.WhatsApp.shared/Message/Media": filepath.FromSlash("WhatsApp: Message/Media"),
		"Library/Application Support/Notion":                                        "Notion (app data)",
		"Library/Daemon Containers/X":                                               filepath.FromSlash("Library/Daemon Containers/X"), // not one app's folder
	} {
		if got, ok := titles[rel]; !ok || got != want {
			t.Errorf("%s: title %q (listed %v), want %q; all: %q", rel, got, ok, want, titles)
		}
	}
}
