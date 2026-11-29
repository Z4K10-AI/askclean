// Package protect decides which paths askclean must never delete or move.
//
// Two sources are combined:
//
//   - Built-in protections for the operating system (see Builtins): system
//     folders, credentials such as ~/.ssh, the home folder itself, standard
//     folders such as ~/Documents or ~/Library themselves, and the top folders
//     of drives.
//   - The person's own protected list, a text file at Path(): one path per
//     line, "#" starts a comment line, blank lines are ignored, "~", $VAR,
//     ${VAR} and %VAR% are expanded ($$ and %% stand for a plain $ and %),
//     and * ? [...] patterns are allowed. A bare name such as "*.psd" (no
//     folder part) matches an item of that name anywhere. The file may be
//     UTF-8 (with or without a byte order mark) or UTF-16.
//
// A candidate path is blocked when it IS a protected entry, is INSIDE one,
// or CONTAINS one (deleting a folder would delete the protected thing in
// it). Exact-only entries, such as ~/Library/Caches, block only the first and
// last relation: the folder itself and anything containing it are blocked,
// while what is inside it may still be cleaned. Whether a folder contains
// something that matches a bare name pattern, or a mounted drive, cannot be
// told from its path, so Check looks inside the folder for that.
package protect

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/Z4K10-AI/askclean/internal/core"
	"github.com/Z4K10-AI/askclean/internal/fsutil"
)

// ErrNotListed is returned (wrapped) by Remove when the path is not on the
// person's protected list.
var ErrNotListed = errors.New("not on your protected list")

// These are variables so tests can use temporary folders. Production code
// never changes them.
var (
	homeDir       = fsutil.Home
	userConfigDir = os.UserConfigDir
)

// List is the set of protections: the built-ins plus the person's list. It
// is safe for concurrent use.
type List struct {
	mu       sync.RWMutex
	file     string   // where the person's list lives ("" = nowhere to save)
	home     string   // home folder, for "~"
	lines    []string // the file's lines as last read or written
	entries  []string // the person's entries, expanded, in file order
	problems []string // lines that could not be used, with the reason
	user     []rule
	builtin  []rule
	names    []rule // the bare name rules among builtin and user (rebuilt, never changed in place)
	// resolve, when set, resolves symbolic links so a path reached through
	// a link is checked at its real location too.
	resolve func(string) (string, error)
	// mount, when set, reports whether a folder is the top of a mounted
	// volume (always protected).
	mount func(string) bool
	// mounts, when set, lists the folders where drives and volumes are
	// mounted, so a folder with one inside it is blocked.
	mounts func() ([]string, error)
	// long, when set, expands Windows short (8.3) names such as DOCUME~1.
	long func(string) string
	// probe lets Check look at the disk: whether the item is a real folder
	// and, when name patterns are in use, the names of everything inside it.
	probe bool
}

// Path is where the person's protected list is kept:
// <UserConfigDir>/askclean/protected.txt. It is "" if the system has no
// config folder.
func Path() string {
	d, err := userConfigDir()
	if err != nil || d == "" {
		return ""
	}
	return filepath.Join(d, "askclean", "protected.txt")
}

// Load reads the person's protected list from Path(). A missing file is not
// an error: the list then holds only the built-in protections.
func Load() (*List, error) { return LoadFrom(Path()) }

// LoadFrom reads a protected list from file. A missing file means only the
// built-in protections apply. If the file exists but cannot be read, it
// returns an error and no list: askclean must not go ahead while ignoring
// protections the person set up.
func LoadFrom(file string) (*List, error) {
	l := newSystemList(file)
	lines, err := readLines(file)
	if err != nil {
		return nil, err
	}
	l.setLines(lines)
	return l, nil
}

// newSystemList makes a list for this computer: built-ins for this OS and
// home folder, symlink resolution and the mount-point check switched on.
func newSystemList(file string) *List {
	home := homeDir()
	l := &List{
		file: file, home: home, resolve: filepath.EvalSymlinks, mount: isMountPoint,
		mounts: mountTable, long: longPathName, probe: true,
	}
	l.setBuiltins(BuiltinsFor(runtime.GOOS, home))
	return l
}

// newList makes a list with the given built-ins and no filesystem probing
// (no symlink resolution, no mount-point check): checks are purely by path.
func newList(file, home string, builtins []Builtin) *List {
	l := &List{file: file, home: home}
	l.setBuiltins(builtins)
	return l
}

var (
	defaultOnce sync.Once
	defaultList *List
)

// orDefault lets a nil *List behave as a list with only the built-ins.
func (l *List) orDefault() *List {
	if l != nil {
		return l
	}
	defaultOnce.Do(func() { defaultList = newSystemList("") })
	return defaultList
}

func (l *List) setBuiltins(bs []Builtin) {
	var out []rule
	for _, b := range bs {
		p := b.Path
		if filepath.IsAbs(p) {
			p = filepath.Clean(p)
		}
		r := newRule(p, b.Exact, b.Reason, b.contains)
		out = append(out, r)
		if v, ok := l.resolvedVariant(r); ok {
			out = append(out, v)
		}
	}
	l.builtin = out
	l.collectNames()
}

// collectNames gathers the bare name rules, which Check also looks for
// inside folders.
func (l *List) collectNames() {
	var names []rule
	for _, rs := range [][]rule{l.builtin, l.user} {
		for _, r := range rs {
			if r.kind == kindName {
				names = append(names, r)
			}
		}
	}
	l.names = names
}

// resolvedVariant returns a copy of a path or pattern rule at its
// symlink-resolved location, when that differs (for example /tmp ->
// /private/tmp on macOS, or ~/Dropbox/* when ~/Dropbox is a link). The
// longest leading part that exists is resolved (for a pattern, the part
// before the first element with pattern characters), so an entry whose last
// folders do not exist yet is covered too.
func (l *List) resolvedVariant(r rule) (rule, bool) {
	if l.resolve == nil || r.kind == kindName || !filepath.IsAbs(r.path) {
		return rule{}, false
	}
	vol, parts := splitPath(r.path)
	n := len(parts)
	if r.kind == kindGlob {
		for i, part := range parts {
			if hasMeta(part) {
				n = i
				break
			}
		}
	}
	root := vol + string(filepath.Separator)
	for k := n; k > 0; k-- {
		prefix := filepath.Join(root, filepath.Join(parts[:k]...))
		rp, err := l.resolve(prefix)
		if err != nil {
			continue
		}
		if !filepath.IsAbs(rp) || samePath(rp, prefix) {
			return rule{}, false
		}
		v := newRule(filepath.Join(append([]string{rp}, parts[k:]...)...), r.exact, r.reason, r.contains)
		return v, true
	}
	return rule{}, false
}

// setLines replaces the person's entries with those in lines. The caller
// holds l.mu (or l is not shared yet).
func (l *List) setLines(lines []string) {
	l.lines = lines
	l.entries, l.problems, l.user = nil, nil, nil
	for _, raw := range lines {
		e, problem := l.expandLine(raw)
		if problem != "" {
			l.problems = append(l.problems, fmt.Sprintf("%q: %s", strings.TrimSpace(raw), problem))
			continue
		}
		if e == "" || l.hasEntry(e) {
			continue
		}
		l.entries = append(l.entries, e)
		d := l.tilde(e)
		r := newRule(e, false, "on your protected list ("+d+")", "contains something on your protected list ("+d+")")
		l.user = append(l.user, r)
		if v, ok := l.resolvedVariant(r); ok {
			l.user = append(l.user, v)
		}
	}
	l.collectNames()
}

func (l *List) hasEntry(e string) bool {
	for _, x := range l.entries {
		if samePath(x, e) {
			return true
		}
	}
	return false
}

// homeForTilde is the folder "~" stands for, or "" if it is unknown.
func (l *List) homeForTilde() string {
	if l.home != "" {
		return l.home
	}
	return homeDir()
}

// expandHome replaces a leading "~" (alone, or followed by a separator)
// with home.
func expandHome(s, home string) string {
	if home == "" {
		return s
	}
	if s == "~" {
		return home
	}
	if strings.HasPrefix(s, "~/") || strings.HasPrefix(s, `~\`) {
		return home + s[1:]
	}
	return s
}

func startsTilde(s string) bool {
	return s == "~" || strings.HasPrefix(s, "~/") || strings.HasPrefix(s, `~\`)
}

func isVarStart(c byte) bool {
	return c == '_' || 'A' <= c && c <= 'Z' || 'a' <= c && c <= 'z'
}

func isVarChar(c byte) bool { return isVarStart(c) || '0' <= c && c <= '9' }

// expandVars expands environment variables in a line of the list file:
// $NAME, ${NAME} and %NAME% (NAME made of letters, digits and _, plus ( )
// in %NAME% for names such as ProgramFiles(x86)). $$ and %% stand for a
// plain $ and %. Any other $ or % is kept as it is, so "Price$5" or "100%"
// mean themselves. A variable that is not set, or "${" without "}", is a
// problem: the line is then not used, and the problem is shown.
func expandVars(s string) (string, string) {
	if !strings.ContainsAny(s, "$%") {
		return s, ""
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case (c == '$' || c == '%') && i+1 < len(s) && s[i+1] == c:
			b.WriteByte(c)
			i += 2
		case c == '$' && i+1 < len(s) && s[i+1] == '{':
			end := strings.IndexByte(s[i+2:], '}')
			if end < 0 {
				return "", `"${" without a closing "}" (write $$ for a plain $)`
			}
			name := s[i+2 : i+2+end]
			v := os.Getenv(name)
			if v == "" {
				return "", "the environment variable " + name + " is not set"
			}
			b.WriteString(v)
			i += 2 + end + 1
		case c == '$' && i+1 < len(s) && isVarStart(s[i+1]):
			j := i + 1
			for j < len(s) && isVarChar(s[j]) {
				j++
			}
			name := s[i+1 : j]
			v := os.Getenv(name)
			if v == "" {
				return "", "the environment variable " + name + " is not set"
			}
			b.WriteString(v)
			i = j
		case c == '%' && i+1 < len(s) && isVarStart(s[i+1]):
			j := i + 1
			for j < len(s) && (isVarChar(s[j]) || s[j] == '(' || s[j] == ')') {
				j++
			}
			if j >= len(s) || s[j] != '%' {
				b.WriteByte(c) // a plain %, as in "50% off"
				i++
				continue
			}
			name := s[i+1 : j]
			v := os.Getenv(name)
			if v == "" {
				return "", "the environment variable " + name + " is not set"
			}
			b.WriteString(v)
			i = j + 1
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String(), ""
}

// encodeEntry writes an entry as a line of the list file: as it is when it
// reads back the same, otherwise with every $ and % doubled.
func encodeEntry(e string) string {
	if v, problem := expandVars(e); problem == "" && v == e {
		return e
	}
	return strings.NewReplacer("$", "$$", "%", "%%").Replace(e)
}

// textProblem describes why a line cannot be a path on this system, or "".
func textProblem(s string) string {
	if strings.ContainsRune(s, 0) {
		return "it contains a NUL character, which no path can have (save the file as plain text, UTF-8)"
	}
	if runtime.GOOS == "windows" || pathsNormalize {
		// File names on these systems are always valid Unicode, so the
		// file was saved in another encoding and would protect nothing.
		if !utf8.ValidString(s) {
			return "it is not valid UTF-8 text (save the file as UTF-8)"
		}
	}
	if runtime.GOOS == "windows" {
		for _, r := range s {
			if r < 0x20 && r != '\t' {
				return "it contains a control character, which no Windows path can have"
			}
		}
	}
	return ""
}

// expandLine turns one line of the file into an entry: an absolute clean
// path or pattern, or a bare name pattern. Comments and blank lines give
// ("", ""); unusable lines give a problem description.
func (l *List) expandLine(raw string) (entry, problem string) {
	s := strings.TrimSpace(raw)
	if s == "" || strings.HasPrefix(s, "#") {
		return "", ""
	}
	if p := textProblem(s); p != "" {
		return "", p
	}
	home := l.homeForTilde()
	tilde := startsTilde(s)
	if tilde && home == "" {
		return "", "the home folder is unknown, so ~ cannot be expanded"
	}
	if tilde {
		s = s[1:] // the home folder's own name may hold $ or %: expand only the rest
	}
	s, problem = expandVars(s)
	if problem != "" {
		return "", problem
	}
	if tilde {
		s = home + s
	}
	if s != "" {
		s = filepath.Clean(s)
	}
	switch {
	case s == "" || s == ".":
		return "", "not a usable path"
	case filepath.IsAbs(s):
		return s, ""
	case !hasSep(s):
		return s, "" // a bare name or name pattern, matched anywhere
	case l.home != "":
		// A relative path with folders in it is taken as relative to the
		// home folder ("projects/app" means ~/projects/app).
		return filepath.Join(l.home, s), ""
	}
	return "", "a relative path, and the home folder is unknown"
}

// normalizeArg turns a path given to Add or Remove into an entry. The shell
// has already expanded variables, so the path is taken as it is: only a
// leading "~" is expanded, and the result is made absolute (relative to the
// current folder). A bare pattern with no folder part, such as "*.psd",
// stays a name pattern, unless something of exactly that name is in the
// current folder (real names have brackets too: "Wedding [2019]").
func (l *List) normalizeArg(p string) (string, error) {
	s := strings.TrimSpace(p)
	if s == "" {
		return "", errors.New("the path is empty")
	}
	if strings.ContainsAny(s, "\r\n\x00") {
		return "", errors.New("the path contains a line break or NUL character")
	}
	if s != p {
		// The list file ignores spaces around a line, so a real name that
		// starts or ends with a space cannot be kept: refuse rather than
		// protect a different path.
		raw := p
		if startsTilde(raw) {
			raw = expandHome(raw, l.homeForTilde())
		}
		if _, err := os.Lstat(raw); err == nil {
			return "", fmt.Errorf("%q starts or ends with a space, and the protected list cannot keep such a name exactly; protect the folder it is in instead", p)
		}
	}
	if startsTilde(s) {
		home := l.homeForTilde()
		if home == "" {
			return "", errors.New("the home folder is unknown, so ~ cannot be expanded")
		}
		s = expandHome(s, home)
	}
	if !filepath.IsAbs(s) {
		if hasMeta(s) && !hasSep(s) {
			if _, err := os.Lstat(s); err != nil {
				return s, nil
			}
		}
		abs, err := filepath.Abs(s)
		if err != nil {
			return "", err
		}
		s = abs
	}
	return filepath.Clean(s), nil
}

// Check reports whether path must not be deleted or moved, and why. path
// should be absolute (a relative path is taken relative to the current
// folder). The check is mostly by path; in addition a path reached through
// a symbolic link is also checked at its real location, a Windows short
// name (DOCUME~1) is checked by its long name, the top folder of a mounted
// volume is always blocked, and so is a folder with a drive mounted
// somewhere inside it. When the protections include bare name patterns
// (such as "*.psd", or the built-in Photos library one on macOS), a folder
// is also looked through, without following links, and blocked when
// something inside it matches, or when part of it cannot be read.
//
// The reason may name things found on the disk; control characters in it
// are shown as visible escapes (\x1b, \n ...), so it is safe to print.
func (l *List) Check(path string) (blocked bool, reason string) {
	blocked, reason = l.orDefault().checkPath(path)
	return blocked, printable(reason)
}

// checkPath is Check without making the reason safe to print.
func (l *List) checkPath(path string) (blocked bool, reason string) {
	if path == "" || strings.ContainsRune(path, 0) {
		return true, "not a usable path"
	}
	c := path
	if !filepath.IsAbs(c) {
		abs, err := filepath.Abs(c)
		if err != nil {
			return true, "not a usable path"
		}
		c = abs
	}
	c = filepath.Clean(c)

	l.mu.RLock()
	defer l.mu.RUnlock()
	spellings := []string{c}
	if l.long != nil {
		if lc := l.long(c); lc != "" && filepath.IsAbs(lc) && !samePath(lc, c) {
			spellings = append(spellings, filepath.Clean(lc))
		}
	}
	if l.resolve != nil {
		// Resolve the folders above the item, not the item itself: deleting
		// a link deletes only the link.
		for _, s := range spellings {
			if dir, err := l.resolve(filepath.Dir(s)); err == nil {
				rc := filepath.Join(dir, filepath.Base(s))
				if rc != s {
					spellings = append(spellings, rc)
				}
			}
		}
	}
	for _, s := range spellings {
		if b, r := l.check(s); b {
			return b, r
		}
	}
	last := spellings[len(spellings)-1]
	if l.mount != nil && l.mount(last) {
		return true, "the top folder of a drive or volume"
	}
	return l.checkOnDisk(c, spellings)
}

// checkOnDisk is the part of Check that cannot be told from the path: what
// is mounted inside the folder c, and what it holds. spellings are the
// other ways of writing c (resolved links, long names).
func (l *List) checkOnDisk(c string, spellings []string) (bool, string) {
	if l.probe {
		fi, err := os.Lstat(c)
		if err != nil || !fi.IsDir() {
			return false, "" // missing, a file, or a link: nothing inside
		}
	}
	var tableErr error
	if l.mounts != nil {
		var ms []string
		ms, tableErr = l.mounts()
		if b, r := l.containsMount(ms, spellings); b {
			return b, r
		}
	}
	if !l.probe {
		return false, ""
	}
	// Without the system's mount table, notice drives while looking inside.
	checkDev := l.mounts == nil || tableErr != nil
	if len(l.names) == 0 && !checkDev {
		return false, ""
	}
	return l.lookInside(c, checkDev)
}

// containsMount reports whether one of the mount points ms is c itself or
// inside it.
func (l *List) containsMount(ms, spellings []string) (bool, string) {
	folded := make([]string, len(spellings))
	for i, s := range spellings {
		folded[i] = fold(s)
	}
	for _, m := range ms {
		if !filepath.IsAbs(m) {
			continue
		}
		fm := fold(filepath.Clean(m))
		for _, s := range folded {
			switch {
			case fm == s:
				return true, "the top folder of a drive or volume"
			case foldedWithin(fm, s):
				return true, "contains another drive or volume (mounted at " + l.tilde(filepath.Clean(m)) + ")"
			}
		}
	}
	return false, ""
}

// errFound stops the walk in lookInside.
var errFound = errors.New("found")

// lookInside walks the folder c without following links and reports
// whether something inside matches a bare name rule, whether a folder in it
// cannot be read (it might hold something protected), and, with checkDev,
// whether another drive is mounted inside it.
func (l *List) lookInside(c string, checkDev bool) (bool, string) {
	root, err := os.Lstat(c)
	if err != nil || !root.IsDir() {
		return false, ""
	}
	rootDev, haveDev := deviceOf(root)
	// Where device numbers are unknown (Windows), a folder where a volume is
	// mounted is a reparse point, which Go reports as irregular: ask the
	// system about each of those instead.
	probeMounts := checkDev && !haveDev && l.mount != nil
	checkDev = checkDev && haveDev
	var reason string
	err = filepath.WalkDir(c, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p != c && errors.Is(err, fs.ErrNotExist) {
				return nil // removed meanwhile
			}
			reason = "askclean cannot look inside " + l.tilde(p) + " to make sure nothing protected is in it"
			return errFound
		}
		if p == c {
			return nil
		}
		name := fold(d.Name())
		for i := range l.names {
			if r := &l.names[i]; r.matchName(name) {
				reason = r.contains + ": " + l.tilde(p)
				return errFound
			}
		}
		if checkDev && d.IsDir() {
			fi, err := d.Info()
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					return fs.SkipDir
				}
				reason = "askclean cannot look inside " + l.tilde(p) + " to make sure nothing protected is in it"
				return errFound
			}
			if dev, ok := deviceOf(fi); ok && dev != rootDev {
				reason = "contains another drive or volume (mounted at " + l.tilde(p) + ")"
				return errFound
			}
		}
		if probeMounts && d.Type()&fs.ModeIrregular != 0 && l.mount(p) {
			reason = "contains another drive or volume (mounted at " + l.tilde(p) + ")"
			return errFound
		}
		return nil
	})
	if reason != "" {
		return true, reason
	}
	if err != nil {
		return true, "askclean cannot look inside it to make sure nothing protected is in it (" + err.Error() + ")"
	}
	return false, ""
}

// check is the path-only part of Check. c is clean and absolute.
func (l *List) check(c string) (bool, string) {
	if filepath.Dir(c) == c {
		if v := filepath.VolumeName(c); v != "" {
			return true, "the top folder of drive " + v
		}
		return true, "the top folder of the disk"
	}
	cand := newCandidate(c)
	var containsReason string
	// The item is a built-in protection, or inside one.
	for i := range l.builtin {
		r := &l.builtin[i]
		rel := r.relate(cand)
		if rel == relContains {
			if containsReason == "" {
				containsReason = r.contains
			}
			continue
		}
		if r.blocks(rel) {
			return true, r.reason
		}
	}
	// The item is on the person's list, or inside something on it.
	var userContains string
	for i := range l.user {
		r := &l.user[i]
		rel := r.relate(cand)
		if rel == relContains {
			if userContains == "" {
				userContains = r.contains
			}
			continue
		}
		if r.blocks(rel) {
			return true, r.reason
		}
	}
	// The item contains something protected.
	if userContains != "" {
		return true, userContains
	}
	if containsReason != "" {
		return true, containsReason
	}
	return false, ""
}

// Add puts path on the person's protected list and saves the list. "~" and
// environment variables are expanded and the path made absolute; a bare
// pattern such as "*.psd" is kept as a name pattern. Adding something
// already on the list does nothing. The file is re-read first (so edits made
// meanwhile are kept) and written atomically.
func (l *List) Add(path string) error {
	if l == nil {
		return errors.New("no protected list loaded")
	}
	entry, err := l.normalizeArg(path)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file == "" {
		return errors.New("there is no config folder to keep the protected list in")
	}
	lines, err := readLines(l.file)
	if err != nil {
		return err
	}
	for _, raw := range lines {
		if e, _ := l.expandLine(raw); e != "" && samePath(e, entry) {
			l.setLines(lines)
			return nil
		}
	}
	// The line must read back as exactly this entry, or the person would be
	// told something is protected while something else is.
	line := encodeEntry(entry)
	if back, problem := l.expandLine(line); back != entry {
		why := problem
		switch {
		case why != "":
		case back == "":
			why = "in that file a line starting with # is a comment"
		default:
			why = fmt.Sprintf("it would be read back as %q", back)
		}
		return fmt.Errorf("%s cannot be kept on the protected list exactly as it is: %s", path, why)
	}
	if len(lines) == 0 {
		lines = append(lines, fileHeader...)
	}
	lines = append(lines, line)
	if err := writeAtomic(l.file, lines); err != nil {
		return err
	}
	l.setLines(lines)
	return nil
}

// Remove takes path off the person's protected list and saves the list.
// Lines that name the same path (after expansion), or that are written
// exactly the same way, are removed; comments stay. If nothing matches it
// returns an error wrapping ErrNotListed. Built-in protections cannot be
// removed.
func (l *List) Remove(path string) error {
	if l == nil {
		return errors.New("no protected list loaded")
	}
	entry, err := l.normalizeArg(path)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file == "" {
		return fmt.Errorf("%w: %s", ErrNotListed, path)
	}
	lines, err := readLines(l.file)
	if err != nil {
		return err
	}
	raw := strings.TrimSpace(path)
	kept := make([]string, 0, len(lines))
	removed := 0
	for _, line := range lines {
		e, _ := l.expandLine(line)
		if (e != "" && samePath(e, entry)) || (raw != "" && strings.TrimSpace(line) == raw) {
			removed++
			continue
		}
		kept = append(kept, line)
	}
	if removed == 0 {
		l.setLines(lines)
		if blocked, why := l.checkBuiltin(entry); blocked {
			return fmt.Errorf("%s is not on your protected list; it is protected by askclean itself (%s), and that cannot be turned off", path, why)
		}
		return fmt.Errorf("%w: %s", ErrNotListed, path)
	}
	if err := writeAtomic(l.file, kept); err != nil {
		return err
	}
	l.setLines(kept)
	return nil
}

// checkBuiltin reports whether a built-in protection covers p itself.
func (l *List) checkBuiltin(p string) (bool, string) {
	if !filepath.IsAbs(p) {
		return false, ""
	}
	cand := newCandidate(p)
	for i := range l.builtin {
		r := &l.builtin[i]
		if rel := r.relate(cand); rel == relSame || (rel == relInside && !r.exact) {
			return true, r.reason
		}
	}
	return false, ""
}

// Entries returns the person's own entries (not the built-ins), expanded,
// in file order and without duplicates.
func (l *List) Entries() []string {
	l = l.orDefault()
	l.mu.RLock()
	defer l.mu.RUnlock()
	return append([]string(nil), l.entries...)
}

// Problems describes lines of the person's list that could not be used (for
// example an environment variable that is not set), so they can be shown.
func (l *List) Problems() []string {
	l = l.orDefault()
	l.mu.RLock()
	defer l.mu.RUnlock()
	return append([]string(nil), l.problems...)
}

// Apply returns a copy of items with Protected and ProtectedBy set on every
// item that has at least one protected path. Items that are not blocked are
// returned unchanged (an item already marked protected stays protected).
func (l *List) Apply(items []core.Item) []core.Item {
	l = l.orDefault()
	out := make([]core.Item, len(items))
	copy(out, items)
	for i := range out {
		for _, p := range out[i].Paths {
			blocked, reason := l.Check(p)
			if !blocked {
				continue
			}
			if len(out[i].Paths) > 1 {
				reason = printable(l.tilde(filepath.Clean(p))) + ": " + reason
			}
			out[i].Protected = true
			out[i].ProtectedBy = reason
			break
		}
	}
	return out
}

// tilde writes p with "~" for the home folder, for messages.
func (l *List) tilde(p string) string {
	h := l.home
	if h == "" || !filepath.IsAbs(p) || !filepath.IsAbs(h) {
		return p
	}
	p, h = filepath.Clean(p), filepath.Clean(h)
	if samePath(p, h) {
		return "~"
	}
	if !within(p, h) {
		return p
	}
	_, hp := splitPath(h)
	_, pp := splitPath(p)
	if len(pp) <= len(hp) {
		return p
	}
	return "~" + string(filepath.Separator) + strings.Join(pp[len(hp):], string(filepath.Separator))
}

// printable makes a message safe to show on a terminal: a name found on the
// disk may hold control characters (such as the escape character that
// starts a terminal command, or a line break), characters that change the
// direction text is drawn in, or bytes that are not UTF-8. Those are written
// as visible escapes (\x1b, \n, \u202e, \xff) so the message cannot rewrite
// what is on the screen.
func printable(s string) string {
	clean := true
	for i, r := range s {
		if unsafeRune(r) || (r == utf8.RuneError && !strings.HasPrefix(s[i:], "\uFFFD")) {
			clean = false
			break
		}
	}
	if clean {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size <= 1:
			fmt.Fprintf(&b, `\x%02x`, s[i])
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case unsafeRune(r) && r < 0x80:
			fmt.Fprintf(&b, `\x%02x`, r)
		case unsafeRune(r):
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			b.WriteString(s[i : i+size])
		}
		i += size
	}
	return b.String()
}

// unsafeRune reports whether r is a control character (C0, DEL, C1) or
// changes the direction text is drawn in.
func unsafeRune(r rune) bool {
	switch {
	case r < 0x20, r == 0x7f, r >= 0x80 && r < 0xa0:
		return true
	case r == 0x061C, r == 0x200E, r == 0x200F:
		return true
	case r >= 0x202A && r <= 0x202E, r >= 0x2066 && r <= 0x2069:
		return true
	}
	return false
}

// fileHeader starts a new protected list file.
var fileHeader = []string{
	"# askclean protected list.",
	"# askclean never deletes or moves anything listed here, anything inside it,",
	"# or any folder that contains it. One path per line; lines starting with #",
	"# are comments. ~, $VAR, ${VAR} and %VAR% are expanded ($$ and %% stand for",
	"# a plain $ and %), and * ? [...] patterns work (a bare name such as *.psd",
	"# matches that name anywhere).",
}

// readLines reads file as lines. A missing file (or no file name) gives no
// lines and no error. UTF-8 (with or without a byte order mark) and UTF-16
// are understood, and CR LF, LF and CR all end a line.
func readLines(file string) ([]string, error) {
	if file == "" {
		return nil, nil
	}
	data, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("could not read your protected list %s: %w", file, err)
	}
	text, err := decodeText(data)
	if err != nil {
		return nil, fmt.Errorf("could not read your protected list %s: %w", file, err)
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	text = strings.TrimSuffix(text, "\n")
	if text == "" {
		return nil, nil
	}
	return strings.Split(text, "\n"), nil
}

// decodeText turns the bytes of the list file into text. Windows tools
// often save text as UTF-16 (PowerShell 5.1's ">" and Out-File) or put a
// byte order mark before UTF-8 (Notepad's "UTF-8 with BOM").
func decodeText(data []byte) (string, error) {
	switch {
	case bytes.HasPrefix(data, []byte{0xEF, 0xBB, 0xBF}):
		return string(data[3:]), nil
	case bytes.HasPrefix(data, []byte{0xFF, 0xFE}):
		return decodeUTF16(data[2:], binary.LittleEndian)
	case bytes.HasPrefix(data, []byte{0xFE, 0xFF}):
		return decodeUTF16(data[2:], binary.BigEndian)
	case bytes.IndexByte(data, 0) >= 0 && len(data)%2 == 0:
		// No byte order mark but NUL bytes: most likely UTF-16 (a path
		// never holds NUL). Tell the byte order by where the NULs are.
		even, odd := 0, 0
		for i, c := range data {
			if c == 0 {
				if i%2 == 0 {
					even++
				} else {
					odd++
				}
			}
		}
		if 4*(even+odd) >= len(data) { // ASCII-heavy UTF-16 is half NULs
			if odd > 4*even {
				return decodeUTF16(data, binary.LittleEndian)
			}
			if even > 4*odd {
				return decodeUTF16(data, binary.BigEndian)
			}
		}
	}
	return string(data), nil // lines with NUL bytes are reported as problems
}

func decodeUTF16(data []byte, order binary.ByteOrder) (string, error) {
	if len(data)%2 != 0 {
		return "", errors.New("it looks like UTF-16 text but is cut short; save it again as UTF-8")
	}
	u := make([]uint16, len(data)/2)
	for i := range u {
		u[i] = order.Uint16(data[2*i:])
	}
	return string(utf16.Decode(u)), nil
}

// writeAtomic saves lines to file through a temporary file in the same
// folder and a rename, so the list is never left half-written. The folder
// is created (0700) if needed. If file is a symbolic link, the file it
// points to is replaced and the link is kept.
func writeAtomic(file string, lines []string) error {
	target := file
	if r, err := filepath.EvalSymlinks(file); err == nil {
		target = r
	}
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("could not create %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".protected-*.tmp")
	if err != nil {
		return fmt.Errorf("could not save your protected list: %w", err)
	}
	name := tmp.Name()
	_, werr := tmp.WriteString(strings.Join(lines, "\n") + "\n")
	serr := tmp.Sync()
	cerr := tmp.Close()
	if err := errors.Join(werr, serr, cerr); err != nil {
		os.Remove(name)
		return fmt.Errorf("could not save your protected list: %w", err)
	}
	if err := os.Chmod(name, 0o600); err != nil && runtime.GOOS != "windows" {
		os.Remove(name)
		return fmt.Errorf("could not save your protected list: %w", err)
	}
	if err := os.Rename(name, target); err != nil {
		os.Remove(name)
		return fmt.Errorf("could not save your protected list: %w", err)
	}
	return nil
}
