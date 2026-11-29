package fsutil

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestParseUserDirs(t *testing.T) {
	home := filepath.FromSlash("/home/anna")
	file := `# This file is written by xdg-user-dirs-update
XDG_DESKTOP_DIR="$HOME/Schreibtisch"
XDG_DOWNLOAD_DIR="$HOME/Downloads"
XDG_TEMPLATES_DIR="$HOME/Vorlagen"
XDG_PUBLICSHARE_DIR="$HOME/Öffentlich"
XDG_DOCUMENTS_DIR="$HOME/Dokumente"
XDG_MUSIC_DIR="$HOME"
XDG_PICTURES_DIR="/data/Bilder"
XDG_VIDEOS_DIR="Videos"
`
	got := parseUserDirs(strings.NewReader(file), home)
	want := []string{
		filepath.Join(home, "Schreibtisch"), filepath.Join(home, "Downloads"), filepath.Join(home, "Dokumente"),
	}
	if filepath.Separator == '/' {
		want = append(want, "/data/Bilder")
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

func TestPersonalFoldersHasTheUsualNames(t *testing.T) {
	home := t.TempDir()
	got := PersonalFolders(home)
	for _, name := range []string{"Documents", "Downloads", "Desktop"} {
		if !slices.Contains(got, filepath.Join(home, name)) {
			t.Errorf("PersonalFolders lacks %s: %q", name, got)
		}
	}
	if PersonalFolders("") != nil {
		t.Error("no home must give no folders")
	}
}
