package scan

import (
	"path/filepath"
	"strings"

	"github.com/Z4K10-AI/askclean/internal/fsutil"
)

// Where a reported path lives changes what deleting or moving it means: a
// folder inside Dropbox is deleted from the cloud too, a folder inside
// ~/Library/Containers is an app's own data, and a folder holding .git is a
// whole project with its history. The helpers here tell these places apart.

// relParts returns the names of the folders from base down to p (p's own
// name last), or nil when p is base itself or not inside it. Names are
// compared the way fsutil does (case-insensitively on Windows and macOS).
func relParts(p, base string) []string {
	if base == "" {
		return nil
	}
	c, b := filepath.Clean(p), filepath.Clean(base)
	if fsutil.SamePath(c, b) || !fsutil.IsWithin(c, b) {
		return nil
	}
	rest := strings.TrimLeft(c[len(b):], string(filepath.Separator))
	if rest == "" {
		return nil
	}
	return strings.Split(rest, string(filepath.Separator))
}

// hasPrefixFold reports whether parts starts with the names in prefix
// (written with "/"), ignoring case.
func hasPrefixFold(parts []string, prefix string) bool {
	want := strings.Split(prefix, "/")
	if len(parts) < len(want) {
		return false
	}
	for i, w := range want {
		if !strings.EqualFold(parts[i], w) {
			return false
		}
	}
	return true
}

// --- cloud sync folders ---

// syncPlace is the synced folder of a cloud service that holds a path.
type syncPlace struct {
	service string // "Dropbox", "OneDrive" ...
	root    string // the synced folder itself
}

// syncRootName returns the cloud service whose synced folder, directly in
// the home folder, is usually called name ("" if none).
func syncRootName(name string) string {
	l := strings.ToLower(name)
	switch {
	case strings.HasPrefix(l, "dropbox"): // also "Dropbox (Company)"
		return "Dropbox"
	case strings.HasPrefix(l, "onedrive"): // also "OneDrive - Company"
		return "OneDrive"
	case l == "google drive":
		return "Google Drive"
	case l == "icloud drive" || l == "iclouddrive":
		return "iCloud Drive"
	case strings.HasPrefix(l, "creative cloud files"):
		return "Adobe Creative Cloud"
	case l == "box" || l == "box sync":
		return "Box"
	case l == "nextcloud":
		return "Nextcloud"
	case l == "owncloud":
		return "ownCloud"
	case l == "mega" || l == "megasync":
		return "MEGA"
	case l == "pcloud drive":
		return "pCloud"
	}
	return ""
}

// cloudStorageName names the service of a folder in ~/Library/CloudStorage,
// where macOS keeps folders such as "OneDrive-Personal" or
// "GoogleDrive-ana@example.com".
func cloudStorageName(name string) string {
	l := strings.ToLower(name)
	switch {
	case strings.HasPrefix(l, "onedrive"):
		return "OneDrive"
	case strings.HasPrefix(l, "dropbox"):
		return "Dropbox"
	case strings.HasPrefix(l, "googledrive"):
		return "Google Drive"
	case strings.HasPrefix(l, "box"):
		return "Box"
	}
	if i := strings.IndexByte(name, '-'); i > 0 {
		return name[:i]
	}
	return name
}

// syncPlaceOf finds the cloud-synced folder that is p or holds p: the usual
// synced folders in the home folder (Dropbox, OneDrive, Google Drive, iCloud
// Drive, the folders in ~/Library/CloudStorage ...), or a scan root outside
// the home folder that has such a name.
func syncPlaceOf(p, home, root string) (syncPlace, bool) {
	if parts := relParts(p, home); parts != nil {
		switch {
		case hasPrefixFold(parts, "Library/CloudStorage") && len(parts) >= 3:
			return syncPlace{cloudStorageName(parts[2]), filepath.Join(home, parts[0], parts[1], parts[2])}, true
		case hasPrefixFold(parts, "Library/Mobile Documents"):
			return syncPlace{"iCloud Drive", filepath.Join(home, parts[0], parts[1])}, true
		}
		if s := syncRootName(parts[0]); s != "" {
			return syncPlace{s, filepath.Join(home, parts[0])}, true
		}
		return syncPlace{}, false
	}
	if root != "" && (home == "" || !fsutil.IsWithin(root, home)) && fsutil.IsWithin(p, root) {
		if s := syncRootName(filepath.Base(root)); s != "" {
			return syncPlace{s, root}, true
		}
	}
	return syncPlace{}, false
}

// syncAdvice tells how to free the space a synced folder takes on this
// computer while keeping it in the cloud.
func syncAdvice(service string) string {
	var how string
	switch service {
	case "Dropbox":
		how = "In Finder or File Explorer, right-click it and choose Make online-only."
	case "OneDrive":
		how = "In Finder or File Explorer, right-click it and choose Free up space."
	case "iCloud Drive":
		how = "In Finder, right-click it and choose Remove Download."
	case "Google Drive":
		how = "In Google Drive's settings, choose Stream files instead of Mirror files, or right-click it and turn off offline access."
	default:
		how = "Use " + service + "'s own option to keep it online only (often called online-only, Free up space or Remove download)."
	}
	return how + " It stays in " + service + " and is downloaded again when you open it. To remove it from " +
		service + " for good, delete it on purpose in " + service + " itself or on its website."
}

// --- apps' own data ---

// appPlace is an app's own data folder that holds a path.
type appPlace struct {
	owner  string // the app's folder name: "1Password", "group.com.apple.notes", ".thunderbird"
	area   string // where apps keep such folders, for messages: "~/Library/Application Support"
	exact  bool   // the path is the app's folder itself, not something inside it
	hidden bool   // a hidden folder directly in the home folder
	dir    string // the app's folder
	named  bool   // owner names an app (not so for the folders directly in ~/Library)
}

// appDataAreas are the folders, relative to the home folder, in which each
// sub-folder belongs to one app. More specific areas come first.
var appDataAreas = []string{
	"Library/Application Support", "Library/Containers", "Library/Group Containers", "Library",
	"AppData/Local/Packages", "AppData/Local/Programs",
	"AppData/Local", "AppData/Roaming", "AppData/LocalLow",
	".local/share", ".local/state", ".config", ".var/app", "snap",
}

// appPlaceOf finds the app data folder that is p or holds p, if any. Hidden
// folders directly in the home folder (~/.thunderbird, ~/.ollama ...) count
// as app data too.
func appPlaceOf(p, home string) (appPlace, bool) {
	parts := relParts(p, home)
	if parts == nil {
		return appPlace{}, false
	}
	for _, area := range appDataAreas {
		n := strings.Count(area, "/") + 1
		if len(parts) > n && hasPrefixFold(parts, area) {
			return appPlace{
				owner: parts[n],
				area:  display(filepath.Join(home, filepath.Join(parts[:n]...)), home),
				exact: len(parts) == n+1,
				dir:   filepath.Join(home, filepath.Join(parts[:n+1]...)),
				named: area != "Library",
			}, true
		}
	}
	if strings.HasPrefix(parts[0], ".") && len(parts[0]) > 1 {
		return appPlace{owner: parts[0], area: "~", exact: len(parts) == 1, hidden: true}, true
	}
	return appPlace{}, false
}

// appLabel turns an app's data folder name into the app's name:
// "group.net.whatsapp.WhatsApp.shared" gives "WhatsApp", "com.apple.notes"
// "Notes", "UBF8T346G9.Office" "Office"; a plain name ("Notion") stays.
func appLabel(owner string) string {
	parts := strings.Split(owner, ".")
	if len(parts) < 2 || strings.ContainsRune(owner, ' ') {
		return owner
	}
	if strings.EqualFold(parts[0], "group") {
		parts = parts[1:]
	}
	if len(parts) > 1 && isTeamID(parts[0]) {
		parts = parts[1:]
	}
	if len(parts) > 1 {
		parts = parts[1:] // the reverse domain's top level: com, net, org ...
	}
	name := parts[len(parts)-1]
	for i := len(parts) - 1; i >= 0; i-- {
		switch strings.ToLower(parts[i]) {
		case "shared", "private", "family", "helper", "app", "mac", "macos", "desktop", "client":
			continue
		}
		name = parts[i]
		break
	}
	if name == "" {
		return owner
	}
	return strings.ToUpper(name[:1]) + name[1:]
}

// isTeamID reports an Apple developer team ID such as "UBF8T346G9".
func isTeamID(s string) bool {
	if len(s) != 10 {
		return false
	}
	for _, r := range s {
		if !(r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
			return false
		}
	}
	return true
}

// criticalStore is an app's data folder that holds the person's own messages,
// mail or notes. askclean never deletes these itself: the app has to.
type criticalStore struct {
	rel    string // relative to the home folder, with "/"
	app    string
	holds  string // "your conversations and their attachments"
	advice string
}

var criticalStores = []criticalStore{
	{"Library/Messages", "Messages", "your conversations and their attachments",
		"In Messages, delete conversations or attachments you no longer need. Apple menu > System Settings > General > Storage > Messages lists the biggest ones, and Messages > Settings > General > Keep messages can remove old ones automatically."},
	{"Library/Mail", "Mail", "your email and its attachments",
		"In Mail, delete emails with large attachments you no longer need and then empty Mail's Trash, or remove accounts you no longer use in Mail > Settings > Accounts."},
	{"Library/Group Containers/group.com.apple.notes", "Notes", "your notes and their attachments", notesAdvice},
	{"Library/Containers/com.apple.Notes", "Notes", "your notes and their attachments", notesAdvice},
	{"Library/Application Support/AddressBook", "Contacts", "your contacts",
		"Use the Contacts app to delete contacts you no longer need. If you use iCloud for contacts, they are kept in iCloud too."},
	{".thunderbird", "Thunderbird", "your email", thunderbirdAdvice},
	{"Library/Thunderbird", "Thunderbird", "your email", thunderbirdAdvice},
	{"AppData/Roaming/Thunderbird", "Thunderbird", "your email", thunderbirdAdvice},
	{"snap/thunderbird", "Thunderbird", "your email", thunderbirdAdvice},
	{".var/app/org.mozilla.Thunderbird", "Thunderbird", "your email", thunderbirdAdvice},
	{"Library/Group Containers/UBF8T346G9.Office/Outlook", "Outlook", "your email", outlookAdvice},
	{"AppData/Local/Microsoft/Outlook", "Outlook", "your email", outlookAdvice},
	{".local/share/evolution", "Evolution", "your email, contacts and calendars",
		"In Evolution, delete emails with large attachments you no longer need and empty its Trash, or remove accounts you no longer use."},
}

const (
	notesAdvice       = "In Notes, delete notes or attachments you no longer need (View > Show Attachments Browser lists them), then empty the Recently Deleted folder."
	outlookAdvice     = "In Outlook, delete emails with large attachments you no longer need and empty Deleted Items, or remove accounts you no longer use."
	thunderbirdAdvice = "In Thunderbird, delete emails with large attachments you no longer need, empty its Trash and use File > Compact Folders, or remove accounts you no longer use."
)

// criticalStoreOf finds the critical store that is p or holds p.
func criticalStoreOf(p, home string) (criticalStore, bool, bool) {
	parts := relParts(p, home)
	if parts == nil {
		return criticalStore{}, false, false
	}
	for _, s := range criticalStores {
		if hasPrefixFold(parts, s.rel) {
			return s, len(parts) == strings.Count(s.rel, "/")+1, true
		}
	}
	return criticalStore{}, false, false
}

// --- repositories and databases ---

// vcsMarkers are the entries that make a folder a version-control
// repository, with the tool's name.
var vcsMarkers = map[string]string{".git": "Git", ".hg": "Mercurial", ".svn": "Subversion", ".bzr": "Bazaar"}

// dbMarkers are files found at the top of a database server's data folder.
var dbMarkers = map[string]string{"PG_VERSION": "PostgreSQL", "ibdata1": "MySQL or MariaDB", "WiredTiger": "MongoDB"}

// vcsOf returns the version-control tool an entry named name belongs to
// (".git" -> "Git"), or "". It is called for every entry walked, so it
// returns early for names that cannot match.
func vcsOf(name string) string {
	if len(name) < 3 || len(name) > 4 || name[0] != '.' {
		return ""
	}
	return vcsMarkers[strings.ToLower(name)]
}
