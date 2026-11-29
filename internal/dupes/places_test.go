package dupes

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	// No test may depend on the real home folder or environment: point the
	// home folder at an empty temporary folder and clear XDG_DATA_HOME,
	// unless a test sets its own.
	dir, err := os.MkdirTemp("", "askclean-dupes-home-")
	if err != nil {
		panic(err)
	}
	homeDir = func() string { return dir }
	getenv = func(string) string { return "" }
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// setHome points homeDir at dir for one test.
func setHome(t *testing.T, dir string) {
	t.Helper()
	old := homeDir
	homeDir = func() string { return dir }
	t.Cleanup(func() { homeDir = old })
}

// setEnv makes getenv return env[name] for one test.
func setEnv(t *testing.T, env map[string]string) {
	t.Helper()
	old := getenv
	getenv = func(k string) string { return env[k] }
	t.Cleanup(func() { getenv = old })
}

// A copy in the Trash is not a live copy. If it were compared, a trashed copy
// with a shorter path could be suggested to keep while the real document is
// deleted, and emptying the Trash later would destroy both.
func TestFindNeverComparesFilesInTheTrash(t *testing.T) {
	home := t.TempDir()
	setHome(t, home)
	setEnv(t, map[string]string{"XDG_DATA_HOME": filepath.Join(home, "data")})
	report := content(20, 200*kib)
	put(t, home, ".local/share/Trash/files/Q3 report.pdf", report)
	put(t, home, "data/Trash/files/Q3 report.pdf", report) // $XDG_DATA_HOME/Trash
	put(t, home, "usb/.Trash-1000/files/Q3 report.pdf", report)
	put(t, home, "usb/.Trash/1000/files/Q3 report.pdf", report)
	put(t, home, "usb/$RECYCLE.BIN/S-1-5-21/$RQ3.pdf", report)
	put(t, home, "Documents/Work/Reports/Quarterly/2025/Q3 report.pdf", report)

	for _, roots := range [][]string{
		{home},
		{filepath.Join(home, ".local", "share")}, // a hidden folder given on purpose
		{filepath.Join(home, ".local", "share"), filepath.Join(home, "Documents")},
		{filepath.Join(home, "data"), filepath.Join(home, "usb"), filepath.Join(home, "Documents")},
	} {
		if g := find(t, roots, 1); len(g) != 0 {
			t.Errorf("roots %q: compared files in a Trash: %q", roots, rel(t, home, g))
		}
	}

	// A Trash given as a root is refused, not compared.
	for _, trashRoot := range []string{
		filepath.Join(home, ".local", "share", "Trash"),
		filepath.Join(home, ".local", "share", "Trash", "files"),
		filepath.Join(home, "data", "Trash", "files", "Q3 report.pdf"),
		filepath.Join(home, "usb", ".Trash-1000"),
		filepath.Join(home, "usb", "$RECYCLE.BIN"),
	} {
		_, err := Find(context.Background(), []string{trashRoot, filepath.Join(home, "Documents")}, Options{MinSize: 1})
		if err == nil || !strings.Contains(err.Error(), "Trash") {
			t.Errorf("%s: got %v, want an error saying it is in the Trash", trashRoot, err)
		}
	}
}

// Deleting one file inside an iPhone backup, a Messages conversation, an
// app's container or an installed package breaks it, whichever copy is
// kept: those folders are not looked into.
func TestFindSkipsAppsOwnData(t *testing.T) {
	home := t.TempDir()
	setHome(t, home)
	data := content(21, 200*kib)
	for _, rel := range []string{
		"Library/Application Support/MobileSync/Backup/00008110-AB/3f/3f1a",
		"Library/Application Support/MobileSync/Backup/00008110-AB-20250101/3f/3f1a",
		"Library/Messages/Attachments/1a/10/AAA/IMG_1234.HEIC",
		"Library/Messages/Attachments/2b/11/BBB/IMG_1234.HEIC",
		"Library/Group Containers/group.net.whatsapp/Media/1.jpg",
		"AppData/Roaming/App/blob.bin",
		"AppData/Local/App/blob.bin",
		"Apple/MobileSync/Backup/X/aa", // iTunes from the Microsoft Store
		"snap/app/common/blob.bin",
		".var/app/org.example.App/data/blob.bin",
		".config/app/blob.bin",
		"Projects/one/node_modules/pkg/blob.bin",
		"Projects/two/node_modules/pkg/blob.bin",
		"Projects/venv/lib/python3.12/site-packages/pkg/blob.bin",
		// someone else's home folder, for example on a backup drive
		"Backup/Users/ana/Library/Mail/V10/blob.bin",
	} {
		put(t, home, rel, data)
	}
	if g := find(t, []string{home}, 1); len(g) != 0 {
		t.Errorf("looked inside apps' own data: %q", rel(t, home, g))
	}

	// A folder called Library that is not ~/Library is the person's own.
	put(t, home, "Documents/Library/book.epub", data)
	put(t, home, "Documents/book.epub", data)
	want := [][]string{{"Documents/book.epub", "Documents/Library/book.epub"}}
	if got := rel(t, home, find(t, []string{home}, 1)); !equalGroups(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}

	// Given on purpose, ~/Library is looked at, but backups inside it still
	// are not.
	put(t, home, "Library/Fonts/a.ttf", data)
	put(t, home, "Library/Fonts/b.ttf", data)
	want = [][]string{{"Library/Fonts/a.ttf", "Library/Fonts/b.ttf"}}
	if got := rel(t, home, find(t, []string{filepath.Join(home, "Library", "Fonts"), filepath.Join(home, "Library", "Application Support")}, 1)); !equalGroups(got, want) {
		t.Errorf("explicit roots: got %q, want %q", got, want)
	}
}

// The suggested copy (Paths[0]) is the one an app or cloud service expects
// in its place, or the organised one, rather than simply the shortest path.
func TestFindSuggestsTheRightCopyToKeep(t *testing.T) {
	tests := []struct {
		name  string
		paths []string // the copy that should be suggested first
	}{
		{"the Music library's copy over Downloads", []string{
			"Music/Music/Media.localized/Music/Artist/Album/01 Song.m4a", "Downloads/01 Song.m4a"}},
		{"the Music library's copy over Documents", []string{
			"Music/iTunes/iTunes Media/Music/Artist/01 Song.m4a", "Documents/01 Song.m4a"}},
		{"the synced copy over an ordinary one", []string{
			"Dropbox/Team Shared/Project X/plan.pdf", "Documents/plan.pdf"}},
		{"an ordinary copy over Downloads and Desktop", []string{
			"Documents/Work/Reports/Quarterly/2025/report.pdf", "Desktop/report.pdf", "Downloads/report.pdf"}},
		{"the original name over a copy's name", []string{
			"Pictures/Trips/2024/Rome/IMG_0001.jpg", "Pictures/IMG_0001 (1).jpg", "Pictures/Copy of IMG_0001.jpg"}},
		{"a year in brackets is not a copy's name", []string{
			"Movies/Holiday (2024).mov", "Downloads/Holiday (2024).mov"}},
		{"shortest first otherwise", []string{"a/x.bin", "bb/x.bin", "a/b/c/x.bin"}},
	}
	for i, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			data := content(byte(30+i), 200*kib)
			for _, p := range tc.paths {
				put(t, root, p, data)
			}
			got := rel(t, root, find(t, []string{root}, 1))
			if len(got) != 1 || got[0][0] != tc.paths[0] {
				t.Errorf("got %q, want %q first", got, tc.paths[0])
			}
		})
	}
}

func TestCaution(t *testing.T) {
	home := t.TempDir()
	setHome(t, home)
	j := func(rel string) string { return filepath.Join(home, filepath.FromSlash(rel)) }
	tests := []struct {
		path string
		want string // part of the sentence, or "" for none
	}{
		{j("Dropbox/Team Shared/plan.pdf"), "deletes it from Dropbox"},
		{j("OneDrive - Contoso/Pictures/a.jpg"), "deletes it from OneDrive"},
		{j("Library/CloudStorage/GoogleDrive-ana@example.com/My Drive/a.pdf"), "Google Drive"},
		{j("Music/Music/Media.localized/Music/a.m4a"), "media library"},
		// Only met when such a folder is given as a root.
		{j("Library/Application Support/App/a.bin"), "inside Library, where an app or tool keeps its own data"},
		{j(".config/app/a.bin"), "inside .config, where an app"},
		{j("Projects/web/node_modules/pkg/a.bin"), "inside node_modules"},
		{j("Pictures/Photos Library.photoslibrary/originals/a.heic"), "inside Photos Library.photoslibrary, which apps treat as one thing"},
		{j("Documents/Library/a.epub"), ""}, // the person's own folder called Library
		{j("Documents/a.pdf"), ""},
		{j("Downloads/a.pdf"), ""},
	}
	for _, tc := range tests {
		got := Caution(tc.path)
		if tc.want == "" && got != "" || !strings.Contains(got, tc.want) {
			t.Errorf("Caution(%s) = %q, want it to mention %q", tc.path, got, tc.want)
		}
		if got != "" && !strings.HasSuffix(got, ".") {
			t.Errorf("Caution(%s) = %q, not a full sentence", tc.path, got)
		}
	}
}

func TestInTrash(t *testing.T) {
	setEnv(t, map[string]string{"XDG_DATA_HOME": filepath.FromSlash("/data/ana")})
	tests := []struct {
		path string
		want bool
	}{
		{"/home/ana/.local/share/Trash", true},
		{"/home/ana/.local/share/Trash/files/a.pdf", true},
		{"/data/ana/Trash/files/a.pdf", runtime.GOOS != "windows"}, // Windows has no XDG_DATA_HOME
		{"/media/usb/.Trash-1000/files/a.pdf", true},
		{"/media/usb/.Trash/1000/files/a.pdf", true},
		{"/Users/ana/.Trash/a.pdf", true},
		{"/Volumes/USB/.Trashes/501/a.pdf", true},
		{`/c/$Recycle.Bin/S-1-5/a.pdf`, true},
		{"/RECYCLER/S-1-5-21/Dc1.pdf", true},
		{"/home/ana/Documents/Trash/a.pdf", false}, // a folder the person named Trash
		{"/home/ana/Documents/Recycled/a.pdf", false},
		{"/home/ana/.Trash-files/a.pdf", false},
		{"/home/ana/Documents/a.pdf", false},
	}
	for _, tc := range tests {
		if got := inTrash(filepath.FromSlash(tc.path)); got != tc.want {
			t.Errorf("inTrash(%s) = %v, want %v", tc.path, got, tc.want)
		}
	}
}
