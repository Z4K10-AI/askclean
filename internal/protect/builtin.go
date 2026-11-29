package protect

import (
	"io"
	"io/fs"
	"os"
	"path"
	"regexp"
	"runtime"
	"strings"
)

// Builtin is one protection askclean always applies, whatever the person's
// own list says. It cannot be removed.
type Builtin struct {
	// Path is an absolute path, an absolute pattern such as "/Volumes/*",
	// or a bare name pattern such as "*.photoslibrary" that matches a file
	// or folder of that name anywhere (and so blocks any folder holding
	// one).
	Path string
	// Exact means only the folder itself is protected, together with every
	// folder that contains it; what is inside it may still be cleaned (for
	// example ~/Library/Caches). When false, the folder and everything inside
	// it is protected (for example ~/.ssh).
	Exact bool
	// Reason is shown to the person, e.g. "system folder (/usr)".
	Reason string
	// contains is shown for a folder that contains Path ("contains a system
	// folder (/usr)"). When empty, "contains " + Reason is used.
	contains string
}

// Builtins returns the built-in protections for this computer.
func Builtins() []Builtin { return BuiltinsFor(runtime.GOOS, homeDir()) }

// BuiltinsFor returns the built-in protections for the operating system
// goos ("darwin", "linux", "windows", "freebsd" ...) and the home folder home
// (written for that system: "/Users/ana", `C:\Users\ana`). Environment
// variables such as %SystemRoot%, the translated folder names in
// ~/.config/user-dirs.dirs (Linux and BSD) and the Windows known folders
// (Documents moved into OneDrive, for example) are read only when goos is
// the system this program runs on; otherwise the usual defaults are used.
func BuiltinsFor(goos, home string) []Builtin {
	s := noSys()
	if goos == runtime.GOOS {
		s = sysInfo{getenv: os.Getenv, readFile: readSmallFile, known: knownFolders}
	}
	return builtinsFor(goos, home, s)
}

// sysInfo is what the built-ins read from the computer they are for.
type sysInfo struct {
	getenv   func(string) string
	readFile func(string) ([]byte, error)
	// known lists the Windows known folders (Desktop, Documents ...) of the
	// person running askclean, wherever they are.
	known func() []string
}

// noSys reads nothing: only the usual defaults are used.
func noSys() sysInfo {
	return sysInfo{
		getenv:   func(string) string { return "" },
		readFile: func(string) ([]byte, error) { return nil, fs.ErrNotExist },
		known:    func() []string { return nil },
	}
}

// readSmallFile reads a configuration file of at most 64 KiB.
func readSmallFile(name string) ([]byte, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, 64<<10))
}

func builtinsFor(goos, home string, s sysInfo) []Builtin {
	b := &builder{goos: goos, seen: map[string]bool{}, sys: s}
	if isAbsFor(goos, home) {
		b.home = cleanFor(goos, home)
	}
	switch goos {
	case "darwin", "ios":
		b.darwin()
	case "windows":
		b.windows(s.getenv)
	case "freebsd":
		b.freebsd()
		b.xdg(s.getenv)
		b.userDirs()
	default:
		b.linux()
		b.xdg(s.getenv)
		b.userDirs()
	}
	b.demote()
	return b.out
}

// builder collects built-ins for one OS, skipping duplicates. Entries that
// protect a whole subtree are added before exact-only ones, and the first
// entry for a path wins.
type builder struct {
	goos string
	home string // clean and absolute for goos, or "" if unknown
	out  []Builtin
	seen map[string]bool
	sys  sysInfo
}

// cred is a credentials folder inside a home folder.
type cred struct{ what, rel string }

var (
	darwinCreds = []cred{{"keychains", "Library/Keychains"}, {"SSH keys", ".ssh"}, {"GPG keys", ".gnupg"}}
	unixCreds   = []cred{{"SSH keys", ".ssh"}, {"GPG keys", ".gnupg"}, {"keyrings", ".local/share/keyrings"},
		{"certificates", ".pki"}, {"passwords", ".password-store"}}
	windowsCreds = []cred{{"SSH keys", ".ssh"}, {"GPG keys", ".gnupg"}, {"GPG keys", `AppData\Roaming\gnupg`},
		{"Windows Credential Manager", `AppData\Roaming\Microsoft\Credentials`},
		{"Windows Credential Manager", `AppData\Local\Microsoft\Credentials`},
		{"Windows data protection keys", `AppData\Roaming\Microsoft\Protect`},
		{"Windows Vault", `AppData\Local\Microsoft\Vault`}}

	darwinStandard = []string{"Applications", "Library", "Library/Application Support", "Library/Caches",
		"Library/Containers", "Library/Group Containers", "Library/Preferences",
		"Desktop", "Documents", "Downloads", "Pictures", "Movies", "Music", "Public",
		".config", ".cache", ".local", ".local/share", ".Trash"}
	unixStandardRels = []string{"Desktop", "Documents", "Downloads", "Pictures", "Music", "Videos", "Public", "Templates",
		".config", ".cache", ".local", ".local/share", ".local/share/Trash", ".local/state", "snap"}
	windowsStandard = []string{"AppData", `AppData\Local`, `AppData\LocalLow`, `AppData\Roaming`, `AppData\Local\Temp`,
		"Desktop", "Documents", "Downloads", "Pictures", "Music", "Videos", "OneDrive",
		"Favorites", "Contacts", "Links", "Saved Games", ".config", ".cache", ".local", `.local\share`}
)

// everyHomeCredentials protects the credentials in every home folder that
// matches glob (such as /Users/*), not only in the one HOME names: askclean
// may run under sudo, or with HOME pointing somewhere else.
func (b *builder) everyHomeCredentials(glob string, creds []cred) {
	for _, c := range creds {
		b.credentials(c.what, joinFor(b.goos, glob, c.rel))
	}
}

// everyHome protects every home folder that matches glob, and the standard
// folders in each, themselves.
func (b *builder) everyHome(glob string, rels []string) {
	b.add(glob, true, "a home folder", "contains a home folder")
	for _, rel := range rels {
		shown := strings.ReplaceAll(rel, "/", sepFor(b.goos))
		b.add(joinFor(b.goos, glob, rel), true, "standard folder ("+shown+" in a home folder)",
			"contains a standard folder ("+shown+" in a home folder)")
	}
}

func (b *builder) add(p string, exact bool, reason, contains string) {
	if p == "" {
		return
	}
	key := p
	if caseInsensitiveFor(b.goos) {
		key = strings.ToLower(key)
	}
	if b.seen[key] {
		return
	}
	b.seen[key] = true
	b.out = append(b.out, Builtin{Path: p, Exact: exact, Reason: reason, contains: contains})
}

// system protects whole system folders.
func (b *builder) system(paths ...string) {
	for _, p := range paths {
		b.add(p, false, "system folder ("+p+")", "contains a system folder ("+p+")")
	}
}

// systemExact protects system folders themselves; their contents may be
// cleaned.
func (b *builder) systemExact(paths ...string) {
	for _, p := range paths {
		b.add(p, true, "system folder ("+p+")", "contains a system folder ("+p+")")
	}
}

// credentials protects folders holding keys and passwords.
func (b *builder) credentials(what string, paths ...string) {
	for _, p := range paths {
		b.add(p, false, "credentials ("+what+")", "contains credentials ("+what+")")
	}
}

// homeFolder protects the home folder itself (and so every folder above it).
func (b *builder) homeFolder() {
	b.add(b.home, true, "your home folder", "contains your home folder")
}

// standard protects standard folders inside the home folder (Documents,
// Library ...) themselves; what is inside them may be cleaned.
func (b *builder) standard(rels ...string) {
	for _, rel := range rels {
		p := b.inHome(rel)
		if p == "" {
			continue
		}
		d := b.tilde(p)
		b.add(p, true, "standard folder ("+d+")", "contains a standard folder ("+d+")")
	}
}

// inHome joins rel (written with "/") to the home folder, or returns "" if
// the home folder is unknown.
func (b *builder) inHome(rel string) string {
	if b.home == "" {
		return ""
	}
	return joinFor(b.goos, b.home, rel)
}

// tilde writes p with "~" for the home folder, for messages.
func (b *builder) tilde(p string) string {
	if b.home == "" || !withinFor(b.goos, p, b.home) {
		return p
	}
	return "~" + p[len(b.home):]
}

func (b *builder) darwin() {
	b.system("/System", "/usr", "/bin", "/sbin", "/private/etc", "/etc", "/private/var/db", "/private/var/vm", "/dev")
	b.credentials("keychains", "/Library/Keychains", b.inHome("Library/Keychains"))
	b.credentials("SSH keys", b.inHome(".ssh"))
	b.credentials("GPG keys", b.inHome(".gnupg"))
	b.everyHomeCredentials("/Users/*", darwinCreds)
	icloud := "iCloud Drive (deleting here deletes it from iCloud on all your devices)"
	b.add(b.inHome("Library/Mobile Documents"), false, icloud, "contains "+icloud)
	b.add("/Users/*/Library/Mobile Documents", false, icloud, "contains "+icloud)
	b.add(b.inHome("Pictures/Photos Library.photoslibrary"), false, "a Photos library", "contains a Photos library")
	b.add("*.photoslibrary", false, "a Photos library", "contains a Photos library")

	b.add("/", true, "the top folder of the disk", "")
	b.homeFolder()
	b.systemExact("/Users", "/Users/Shared", "/Applications", "/Library", "/Library/Application Support",
		"/Library/Caches", "/private", "/private/var", "/private/tmp", "/var", "/tmp", "/opt", "/opt/homebrew", "/Volumes")
	b.add("/Volumes/*", true, "the top folder of a drive", "contains a drive")
	b.standard(darwinStandard...)
	cloudName := "a cloud storage folder (Dropbox, OneDrive, Google Drive ...)"
	if cloud := b.inHome("Library/CloudStorage"); cloud != "" {
		b.standard("Library/CloudStorage")
		b.add(cloud+"/*", true, cloudName, "contains a cloud storage folder")
	}
	b.everyHome("/Users/*", append(darwinStandard, "Library/CloudStorage"))
	b.add("/Users/*/Library/CloudStorage/*", true, cloudName, "contains a cloud storage folder")
}

// linux also serves the other Unix systems without their own list.
func (b *builder) linux() {
	b.system("/bin", "/sbin", "/usr", "/etc", "/boot", "/lib", "/lib32", "/lib64", "/libx32",
		"/proc", "/sys", "/dev", "/var/lib", "/snap")
	b.unixCredentials()
	b.everyHomeCredentials("/home/*", unixCreds)
	b.add("/", true, "the top folder of the disk", "")
	b.homeFolder()
	b.systemExact("/home", "/root", "/var", "/var/tmp", "/var/cache", "/var/log", "/opt", "/srv", "/tmp",
		"/run", "/run/media", "/mnt", "/media")
	b.volumeGlobs("/mnt/*", "/media/*", "/media/*/*", "/run/media/*", "/run/media/*/*")
	b.unixStandard()
	b.everyHome("/home/*", unixStandardRels)
}

func (b *builder) freebsd() {
	b.system("/bin", "/sbin", "/boot", "/etc", "/lib", "/libexec", "/rescue", "/dev", "/proc",
		"/usr/bin", "/usr/sbin", "/usr/lib", "/usr/lib32", "/usr/libexec", "/usr/libdata",
		"/usr/include", "/usr/share", "/usr/local/etc", "/var/db")
	b.unixCredentials()
	b.everyHomeCredentials("/home/*", unixCreds)
	b.everyHomeCredentials("/usr/home/*", unixCreds)
	b.add("/", true, "the top folder of the disk", "")
	b.homeFolder()
	b.systemExact("/usr", "/usr/local", "/usr/home", "/home", "/root", "/var", "/var/tmp", "/var/cache",
		"/var/log", "/tmp", "/opt", "/compat", "/mnt", "/media")
	b.volumeGlobs("/mnt/*", "/media/*")
	b.unixStandard()
	b.everyHome("/home/*", unixStandardRels)
	b.everyHome("/usr/home/*", unixStandardRels)
}

func (b *builder) unixCredentials() {
	for _, c := range unixCreds {
		b.credentials(c.what, b.inHome(c.rel))
	}
}

func (b *builder) unixStandard() {
	b.standard(unixStandardRels...)
}

// userDirs protects the standard folders named in user-dirs.dirs
// themselves. On a German desktop, for example, Pictures is ~/Bilder and
// Documents is ~/Dokumente.
func (b *builder) userDirs() {
	if b.home == "" {
		return
	}
	cfg := b.sys.getenv("XDG_CONFIG_HOME")
	if !isAbsFor(b.goos, cfg) {
		cfg = b.inHome(".config")
	}
	data, err := b.sys.readFile(joinFor(b.goos, cleanFor(b.goos, cfg), "user-dirs.dirs"))
	if err != nil {
		return
	}
	for _, p := range parseUserDirs(string(data), b.home) {
		d := b.tilde(p)
		b.add(p, true, "standard folder ("+d+")", "contains a standard folder ("+d+")")
	}
}

// parseUserDirs reads every XDG_..._DIR line of a user-dirs.dirs file. Only
// "$HOME/..." and absolute values are used, as the format allows; the home
// folder itself is skipped (it is protected anyway).
func parseUserDirs(text, home string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		name, v, ok := strings.Cut(line, "=")
		if !ok || !strings.HasPrefix(name, "XDG_") || !strings.HasSuffix(name, "_DIR") {
			continue
		}
		v = strings.TrimSpace(v)
		if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
			v = v[1 : len(v)-1]
		}
		v = strings.ReplaceAll(v, `\"`, `"`)
		var p string
		switch {
		case v == "$HOME" || v == "$HOME/":
			continue
		case strings.HasPrefix(v, "$HOME/"):
			p = path.Join(home, v[len("$HOME/"):])
		case strings.HasPrefix(v, "/"):
			p = path.Clean(v)
		default:
			continue
		}
		if p != path.Clean(home) && p != "/" {
			out = append(out, p)
		}
	}
	return out
}

func (b *builder) volumeGlobs(patterns ...string) {
	for _, p := range patterns {
		b.add(p, true, "the top folder of a drive", "contains a drive")
	}
}

// xdg protects the folders named by the XDG base-directory variables
// themselves, when they are set.
func (b *builder) xdg(getenv func(string) string) {
	for _, v := range []string{"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME"} {
		p := getenv(v)
		if !isAbsFor(b.goos, p) {
			continue
		}
		p = cleanFor(b.goos, p)
		d := b.tilde(p)
		b.add(p, true, "standard folder ("+d+")", "contains a standard folder ("+d+")")
	}
}

var winDriveRe = regexp.MustCompile(`^[A-Za-z]:$`)

func (b *builder) windows(getenv func(string) string) {
	drive := strings.TrimSpace(getenv("SystemDrive"))
	if !winDriveRe.MatchString(drive) {
		drive = "C:"
	}
	env := func(name, def string) string {
		v := strings.TrimSpace(getenv(name))
		if isAbsFor("windows", v) {
			return cleanFor("windows", v)
		}
		return def
	}
	home := func(rel string) string { return b.inHome(rel) }
	sysRoot := env("SystemRoot", drive+`\Windows`)
	programs := []string{
		env("ProgramFiles", drive+`\Program Files`),
		env("ProgramFiles(x86)", drive+`\Program Files (x86)`),
		env("ProgramW6432", ""),
	}
	appData := env("APPDATA", home(`AppData\Roaming`))
	localAppData := env("LOCALAPPDATA", home(`AppData\Local`))
	join := func(base, rel string) string {
		if base == "" {
			return ""
		}
		return joinFor("windows", base, rel)
	}

	b.system(sysRoot, drive+`\System Volume Information`, drive+`\Recovery`)
	for _, f := range []string{"pagefile.sys", "hiberfil.sys", "swapfile.sys"} {
		p := drive + `\` + f
		b.add(p, false, "system file ("+p+", managed by Windows)", "")
	}
	for _, p := range programs {
		if p != "" {
			b.add(p, false, "installed programs ("+p+")", "contains installed programs ("+p+")")
		}
	}
	b.credentials("SSH keys", home(".ssh"))
	b.credentials("GPG keys", home(".gnupg"), join(appData, "gnupg"))
	b.credentials("Windows Credential Manager", join(appData, `Microsoft\Credentials`), join(localAppData, `Microsoft\Credentials`))
	b.credentials("Windows data protection keys", join(appData, `Microsoft\Protect`))
	b.credentials("Windows Vault", join(localAppData, `Microsoft\Vault`))
	users := drive + `\Users\*`
	b.everyHomeCredentials(users, windowsCreds)

	b.add(drive+`\`, true, "the top folder of drive "+drive, "")
	b.homeFolder()
	b.systemExact(drive+`\Users`, drive+`\Users\Public`, env("ProgramData", drive+`\ProgramData`))
	b.standard(windowsStandard...)
	for _, p := range []string{appData, localAppData} {
		if p != "" {
			d := b.tilde(p)
			b.add(p, true, "standard folder ("+d+")", "contains a standard folder ("+d+")")
		}
	}
	// Known folders wherever they are: OneDrive's "Known Folder Move" puts
	// Desktop, Documents and Pictures in ~\OneDrive\..., and people move
	// them to other drives.
	for _, p := range b.sys.known() {
		if isAbsFor("windows", p) {
			p = cleanFor("windows", p)
			d := b.tilde(p)
			b.add(p, true, "standard folder ("+d+")", "contains a standard folder ("+d+")")
		}
	}
	oneDrive := "a OneDrive folder (deleting here deletes it from OneDrive on all your devices)"
	for _, v := range []string{"OneDrive", "OneDriveConsumer", "OneDriveCommercial"} {
		if p := env(v, ""); p != "" {
			b.add(p, true, oneDrive, "contains a OneDrive folder")
		}
	}
	for _, base := range []string{b.inHome(""), drive + `\Users\*`} {
		if base == "" {
			continue
		}
		od := joinFor("windows", base, "OneDrive*") // "OneDrive - Company" too
		b.add(od, true, oneDrive, "contains a OneDrive folder")
		for _, rel := range []string{"Desktop", "Documents", "Pictures"} {
			b.add(joinFor("windows", od, rel), true, "standard folder (OneDrive "+rel+")", "contains a standard folder (OneDrive "+rel+")")
		}
	}
	b.everyHome(users, windowsStandard)
}

// demote turns a whole-subtree protection into an exact-only one when the
// home folder lies inside it (for example a home folder under /usr/home or
// /var/lib), so the person's own files are not all blocked.
func (b *builder) demote() {
	if b.home == "" {
		return
	}
	for i := range b.out {
		e := &b.out[i]
		if e.Exact || hasMeta(e.Path) || !isAbsFor(b.goos, e.Path) {
			continue
		}
		if withinFor(b.goos, b.home, e.Path) && !withinFor(b.goos, e.Path, b.home) {
			e.Exact = true
		}
	}
}

// --- path helpers for a given OS (not necessarily the one running) ---

func caseInsensitiveFor(goos string) bool {
	return goos == "darwin" || goos == "ios" || goos == "windows"
}

func sepFor(goos string) string {
	if goos == "windows" {
		return `\`
	}
	return "/"
}

var winAbsRe = regexp.MustCompile(`^([A-Za-z]:[\\/]|\\\\[^\\/]+[\\/][^\\/]+)`)

// isAbsFor reports whether p is an absolute path on goos.
func isAbsFor(goos, p string) bool {
	if goos == "windows" {
		return winAbsRe.MatchString(p)
	}
	return strings.HasPrefix(p, "/")
}

// cleanFor cleans an absolute path for goos.
func cleanFor(goos, p string) string {
	if goos != "windows" {
		return path.Clean(p)
	}
	p = strings.ReplaceAll(p, "/", `\`)
	prefix := ""
	if strings.HasPrefix(p, `\\`) {
		prefix, p = `\\`, p[2:]
	}
	var parts []string
	for _, s := range strings.Split(p, `\`) {
		switch s {
		case "", ".":
		case "..":
			if len(parts) > 1 {
				parts = parts[:len(parts)-1]
			}
		default:
			parts = append(parts, s)
		}
	}
	out := prefix + strings.Join(parts, `\`)
	if len(parts) == 1 && strings.HasSuffix(parts[0], ":") {
		out += `\` // a drive root keeps its backslash
	}
	return out
}

// joinFor joins rel (written with "/" or "\") onto base for goos.
func joinFor(goos, base, rel string) string {
	if goos == "windows" {
		return cleanFor(goos, base+`\`+rel)
	}
	return path.Join(base, rel)
}

// withinFor reports whether child is parent or inside it, on goos.
func withinFor(goos, child, parent string) bool {
	if caseInsensitiveFor(goos) {
		child, parent = strings.ToLower(child), strings.ToLower(parent)
	}
	if child == parent {
		return true
	}
	sep := sepFor(goos)
	if !strings.HasSuffix(parent, sep) {
		parent += sep
	}
	return strings.HasPrefix(child, parent)
}
