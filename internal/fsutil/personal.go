package fsutil

import (
	"bufio"
	"io"
	"path/filepath"
	"strings"
)

// personalNames are the usual names of the folders in the home folder that
// hold the person's own files.
var personalNames = []string{"Desktop", "Documents", "Downloads", "Movies", "Music", "Pictures", "Videos"}

// PersonalFolders returns the folders that hold the person's own files: the
// usual names in home, plus where the system says they are, which can be
// translated ("~/Dokumente", from ~/.config/user-dirs.dirs on Linux and BSD)
// or elsewhere (the Windows known folders, for example in OneDrive). home ""
// gives none.
func PersonalFolders(home string) []string {
	if home == "" {
		return nil
	}
	var out []string
	add := func(p string) {
		for _, q := range out {
			if SamePath(p, q) {
				return
			}
		}
		out = append(out, p)
	}
	for _, name := range personalNames {
		add(filepath.Join(home, name))
	}
	for _, p := range systemPersonal(home) {
		add(p)
	}
	return out
}

// xdgPersonalKeys are the user-dirs.dirs entries for the person's own files
// (not XDG_TEMPLATES_DIR or XDG_PUBLICSHARE_DIR).
var xdgPersonalKeys = []string{"XDG_DESKTOP_DIR", "XDG_DOCUMENTS_DIR", "XDG_DOWNLOAD_DIR", "XDG_MUSIC_DIR", "XDG_PICTURES_DIR", "XDG_VIDEOS_DIR"}

// parseUserDirs reads the personal folders from a user-dirs.dirs file. Only
// "$HOME/..." and absolute values are accepted, as the format allows; a value
// that is the home folder itself is ignored.
func parseUserDirs(r io.Reader, home string) []string {
	var out []string
	sc := bufio.NewScanner(io.LimitReader(r, 64<<10))
	for sc.Scan() {
		key, v, ok := strings.Cut(strings.TrimSpace(sc.Text()), "=")
		if !ok || !containsString(xdgPersonalKeys, key) {
			continue
		}
		v = strings.Trim(strings.TrimSpace(v), `"`)
		switch {
		case v == "$HOME" || v == "$HOME/":
		case strings.HasPrefix(v, "$HOME/"):
			out = append(out, filepath.Join(home, filepath.FromSlash(v[len("$HOME/"):])))
		case strings.HasPrefix(v, "/") && filepath.Clean(v) != filepath.Clean(home):
			out = append(out, filepath.Clean(v))
		}
	}
	return out
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
