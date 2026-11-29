package rules

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Z4K10-AI/askclean/internal/fsutil"
)

// sysRoot, when set (by tests), is put in front of absolute patterns such
// as "/var/cache/apt/archives" so tests never look at the real system.
var sysRoot = ""

// getenv reads environment variables; tests override them with t.Setenv.
var getenv = os.Getenv

// envFallbacks are the defaults used when a well-known variable is unset
// (or not an absolute path). They may refer to other variables.
var envFallbacks = map[string]string{
	"XDG_CACHE_HOME":   "~/.cache",
	"XDG_DATA_HOME":    "~/.local/share",
	"XDG_CONFIG_HOME":  "~/.config",
	"LOCALAPPDATA":     "~/AppData/Local",
	"APPDATA":          "~/AppData/Roaming",
	"USERPROFILE":      "~",
	"HF_HOME":          "$XDG_CACHE_HOME/huggingface",
	"CARGO_HOME":       "~/.cargo",
	"RUSTUP_HOME":      "~/.rustup",
	"GRADLE_USER_HOME": "~/.gradle",
	"GOPATH":           "~/go",
	"OLLAMA_MODELS":    "~/.ollama/models",
	"ANDROID_AVD_HOME": "~/.android/avd",
	"NUGET_PACKAGES":   "~/.nuget/packages",
	"PUB_CACHE":        "~/.pub-cache",
}

// expander turns rule patterns into a literal base folder plus a relative
// glob, using Home in place of the real home folder.
type expander struct {
	home string
}

// split resolves the first segment of pattern (the "~", variable or "/"
// prefix) and returns it as an absolute base folder together with the
// rest of the pattern (still with forward slashes). ok is false when the
// prefix cannot be resolved to an absolute path on this computer.
func (x expander) split(pattern string) (base, rel string, ok bool) {
	head, rest := pattern, ""
	if i := strings.IndexByte(pattern, '/'); i >= 0 {
		head, rest = pattern[:i], pattern[i+1:]
	}
	switch {
	case head == "":
		// An absolute Unix path such as /var/cache/apt.
		base = "/"
		if sysRoot != "" {
			base = sysRoot
		}
	case head == "~":
		base = x.home
	default:
		name, isVar := varName(head)
		if !isVar {
			return "", "", false
		}
		base = x.resolve(name, 0)
	}
	if base == "" || !filepath.IsAbs(base) {
		return "", "", false
	}
	return filepath.Clean(base), strings.Trim(rest, "/"), true
}

// varName recognises "$NAME", "${NAME}" and "%NAME%".
func varName(s string) (string, bool) {
	var name string
	switch {
	case strings.HasPrefix(s, "${") && strings.HasSuffix(s, "}"):
		name = s[2 : len(s)-1]
	case strings.HasPrefix(s, "$"):
		name = s[1:]
	case len(s) > 2 && strings.HasPrefix(s, "%") && strings.HasSuffix(s, "%"):
		name = s[1 : len(s)-1]
	default:
		return "", false
	}
	if name == "" {
		return "", false
	}
	for i, c := range name {
		ok := c == '_' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' ||
			i > 0 && (c >= '0' && c <= '9' || c == '(' || c == ')')
		if !ok {
			return "", false
		}
	}
	return name, true
}

// resolve returns the absolute folder a variable stands for, or "".
func (x expander) resolve(name string, depth int) string {
	if depth > 4 {
		return ""
	}
	fb, hasDefault := envFallbacks[strings.ToUpper(name)]
	if v := getenv(name); v != "" {
		if name == "GOPATH" {
			// GOPATH may be a list; Go keeps its module cache in the first entry.
			v = filepath.SplitList(v)[0]
		}
		if len(v) == 2 && v[1] == ':' {
			v += `\` // "C:" (as in %SystemDrive%) means the root of drive C
		}
		if filepath.IsAbs(v) && !(hasDefault && x.tooBroad(v)) {
			return filepath.Clean(v)
		}
	}
	if name == "XDG_DOWNLOAD_DIR" {
		return x.downloadDir()
	}
	if !hasDefault {
		return ""
	}
	head, rest := fb, ""
	if i := strings.IndexByte(fb, '/'); i >= 0 {
		head, rest = fb[:i], fb[i+1:]
	}
	var base string
	if head == "~" {
		base = x.home
	} else if n, isVar := varName(head); isVar {
		base = x.resolve(n, depth+1)
	}
	if base == "" {
		return ""
	}
	return filepath.Join(base, filepath.FromSlash(rest))
}

// tooBroad reports whether a folder is a drive root, the home folder or
// one of its parents. A cache variable set to such a place (for example
// XDG_CACHE_HOME=$HOME) would make "every folder in the cache" mean every
// folder in the home, so such values are ignored in favour of the default.
func (x expander) tooBroad(dir string) bool {
	dir = filepath.Clean(dir)
	if isRoot(dir) {
		return true
	}
	return x.home != "" && fsutil.IsWithin(x.home, dir)
}

// isRoot reports whether p is a file-system or drive root.
func isRoot(p string) bool {
	p = filepath.Clean(p)
	return filepath.Dir(p) == p
}

// downloadDir finds the Downloads folder on a freedesktop system: the one
// named in ~/.config/user-dirs.dirs (it is translated on many systems, e.g.
// "Téléchargements"), else ~/Downloads.
func (x expander) downloadDir() string {
	if x.home == "" {
		return ""
	}
	def := filepath.Join(x.home, "Downloads")
	cfg := x.resolve("XDG_CONFIG_HOME", 1)
	if cfg == "" {
		return def
	}
	f, err := os.Open(filepath.Join(cfg, "user-dirs.dirs"))
	if err != nil {
		return def
	}
	defer f.Close()
	if d := parseUserDirs(f, x.home); d != "" {
		return d
	}
	return def
}

// parseUserDirs reads XDG_DOWNLOAD_DIR from a user-dirs.dirs file. Only
// "$HOME/..." and absolute values are accepted, as the format allows.
func parseUserDirs(r io.Reader, home string) string {
	sc := bufio.NewScanner(io.LimitReader(r, 64<<10))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		v, found := strings.CutPrefix(line, "XDG_DOWNLOAD_DIR=")
		if !found {
			continue
		}
		v = strings.Trim(strings.TrimSpace(v), `"`)
		switch {
		case v == "$HOME" || v == "$HOME/":
			return "" // pointing Downloads at the home folder itself: ignore
		case strings.HasPrefix(v, "$HOME/"):
			return filepath.Join(home, filepath.FromSlash(v[len("$HOME/"):]))
		case strings.HasPrefix(v, "/"):
			return filepath.Clean(v)
		}
		return ""
	}
	return ""
}
