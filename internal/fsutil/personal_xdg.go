//go:build !windows && !darwin

package fsutil

import (
	"os"
	"path/filepath"
)

// systemPersonal reads the personal folders from user-dirs.dirs in
// $XDG_CONFIG_HOME (default ~/.config).
func systemPersonal(home string) []string {
	cfg := os.Getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(cfg) {
		cfg = filepath.Join(home, ".config")
	}
	f, err := os.Open(filepath.Join(cfg, "user-dirs.dirs"))
	if err != nil {
		return nil
	}
	defer f.Close()
	return parseUserDirs(f, home)
}
