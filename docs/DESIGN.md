# askclean design

askclean is a free, open-source, single-binary terminal tool (Go, no cgo, one
dependency: `golang.org/x/sys`) that helps a person free disk space on macOS,
Windows and Linux (FreeBSD builds too). It finds what takes space, explains
each thing in plain words, recommends what to do with reasons, and changes
**nothing** unless the person approves it.

Module: `github.com/Z4K10-AI/askclean`. Go toolchain: `$HOME/.local/go/bin/go`.
The code must build with Go 1.24 (`go.mod`: `go 1.24.0`): the Mac programs
are built with Go 1.24.13, the last Go that runs on macOS 11 Big Sur.

## Safety rules (non-negotiable; every package must respect them)

1. **Nothing is deleted, moved or changed without explicit approval.** Scanning
   is read-only. Acting requires: the person marks items one by one, then sees
   the exact list of actions with paths and sizes, then types `yes`. There is
   no `--yes` / `--force` flag that skips this.
2. **Recoverable by default.** Approved deletions go to the Trash / Recycle
   Bin. Permanent deletion happens only with `--permanent` *and* the final
   confirmation saying the word "permanently". If the Trash is unavailable or
   fails for an item, askclean does **not** silently fall back to permanent
   deletion: it reports the failure and asks again, per item.
3. **Protected paths can never be marked.** System locations, every
   account's home folder itself (`/Users/*`, `/home/*`, `/usr/home/*`,
   `C:\Users\*`, whatever HOME says), standard top-level user folders
   themselves (Documents, Desktop, Downloads, Pictures, Library, AppData …;
   also translated XDG folders from `user-dirs.dirs` and Windows known
   folders wherever they are), credentials (~/.ssh, ~/.gnupg, keychains,
   keyrings, Windows Credential Manager), plus everything on the person's
   protected list (`<UserConfigDir>/askclean/protected.txt`). A path is
   blocked if it *is*, is *inside*, or *contains* a protected path. A folder
   is also blocked if anything inside it matches a name pattern (a user
   `*.psd`, the built-in `*.photoslibrary` on macOS; while name patterns are
   in use, a folder askclean cannot fully read is blocked too), or if
   another drive or volume is mounted anywhere inside it. On macOS names
   match whether stored as NFC or NFD; on Windows 8.3 short names are
   checked by their long names.
4. **Never follow symbolic links** when measuring, copying for deletion, or
   deleting. Deleting a symlink removes the link, never its target.
5. **Re-check before acting.** Just before acting on an item, askclean re-checks
   it still exists, is the very same file or folder as when it was marked
   (`os.SameFile`), the folders above it still resolve to the same real
   folder, it is not protected, and it is not a symlink swapped in.
   Otherwise it is skipped with the reason.
6. **Moving = copy, verify, then ask.** Moving to another drive copies, then
   re-reads both sides and compares SHA-256 of every file (and its extended
   attributes); only with zero differences does it offer to delete the
   original (to Trash by default). If the destination filesystem cannot
   keep symlinks, permissions of executables, extended attributes (Finder
   tags, resource forks; alternate data streams on Windows) or names that
   differ only in case (exFAT, FAT32, NTFS on macOS), it asks to pack a
   `.tar` archive instead and verifies the archive's entries against the
   source. Right before deleting the original it checks that neither the
   original nor the copy changed since the copy (names, types,
   permissions, sizes, modification times); otherwise the original is
   kept. A folder with another drive mounted inside it is never moved.
7. **Everything acted on is logged** to `<UserConfigDir>/askclean/history.log`
   (time, action, path, size, where it went).
8. **Tests never touch real user data**, the real Trash, or real config — they
   use `t.TempDir()` and injectable directories.

## User flow (`askclean` with no arguments = `askclean review`)

1. Show disk space of the home folder's volume: total, used, free, % full.
2. Scan (with a progress line that overwrites itself on a terminal, and
   one plain "Scanning …" line otherwise): known-junk rules for this OS and
   project build folders (`rules.Detect`), apps not opened for over six
   months (`scan.UnusedApps`, macOS), then large unknown folders/files
   (`scan.Unknown`, given the detected items as `known`; 1 GB, or 100 MB at,
   inside or above the personal folders, `fsutil.PersonalFolders`: Desktop,
   Documents, Downloads, Movies, Music, Pictures and Videos, plus the
   translated ones in user-dirs.dirs and the Windows known folders; those
   are never offered whole). An item in one app's data folder is titled
   after the app (`appLabel`: "WhatsApp: Message/Media"). After the scan,
   the same "Where the N used on this disk goes" part as `askclean scan`
   (measured during the scan). Inside those personal folders the suggestion is `delete`
   only for clear leftovers (the `.dmg`/`.pkg` installer of an installed
   app, a `.zip` whose files are all in the folder next to it with the same
   sizes, an app in Downloads that is also installed), `move` for media,
   `keep` when something in it changed within a year, `review` otherwise. The protected list
   is applied to every item; unusable lines of it are reported. Unknown
   items inside a cloud-synced folder (titled `<Service>: …`) or the data
   of Messages, Mail, Notes, Contacts, Outlook, Thunderbird or Evolution
   are advice-only; inside other app data they are suggested `keep`, never
   `move`; a repository or database folder is one item, never split. Ctrl+C
   during the scan stops with exit code 130 and changes nothing.
3. Show the checklist table: `# | Item | Size | Regenerates | Risk |
   Suggestion | Status`. Numbered by size, biggest first; items sharing a
   Group get one number with letters (`#4a #4b …`, by size inside the
   group; the group's place is decided by its total). A lettered group has
   a heading row (number, `<Group name> (N items)`, group total) with its
   members indented under it, and each member's note has a `Part of:`
   line. Items whose size is
   unknown (`Size == -1`) go last and show "unknown". Protected items show a
   🔒 and the status `protected`; advice-only items show the suggestion
   `see advice`. Footer: `Marked: N items, X will be freed`. On narrow
   terminals the Regenerates, Risk and Suggestion columns are dropped (in
   that order) and long titles lose their middle (`…`); no line is ever
   wider than the terminal.
4. Review **one item at a time**, biggest first, skipping items already
   decided. For each: print the updated table, then the note (title, up to
   5 paths then "…and N more", size, what it is, if you delete it, comes back
   by itself, risk, suggestion with reasoning, advice), then the prompt:
   `[d] delete  [k] keep  [m] move to another drive  [l] list contents
   [o] open in file manager  [s] skip  [b] back  [j] jump to an item
   [t] show table  [q] finish reviewing  [?] help`. Answers are read line
   by line, trimmed, case-insensitive; the end of the input (EOF) stops the
   review and nothing is acted on. Typing just an item's number (`4`, `#4`,
   `3a`) goes to that item. `[s]` on an item marked to delete or move takes
   the mark off (a Keep stays). When every item is decided, or after coming
   back from the summary, each change is followed by `Change another item?
   [j] jump to an item to change it, [t] table, [q] or Enter to finish`.
   - `[d]`/`[m]` are refused for protected items (with the reason) and for
     advice-only items (the advice is shown instead).
   - `[k]` or `[m]` on an item inside one marked to delete explains and asks
     `Take the delete mark off #N and keep/move #M? [y/n]`. `[d]` on an item
     that holds kept, moved or advice-only items lists them and asks `Mark
     #N to be deleted anyway, with everything inside it? [y/n]`. `[m]` on an
     item inside one marked to move is refused. An unmarked item inside a
     marked one shows the status `with #N` and a `Goes with:` line.
   - `[m]` asks for a destination folder (Enter = the last one used; the
     prompt shows an example such as `/Volumes/MyDrive`, `E:\Backup`,
     `/media/you/MyDrive`; a path dragged into the terminal, quoted or with
     backslash-escaped spaces, works). It must exist, be a folder, not
     overlap the item, not be inside another checklist item, be on a
     different volume (`fsutil.SameVolume`; the same volume is refused
     because moving there frees nothing) and have room for the copy (see
     Sizes). An item with several paths cannot be moved as one.
   - `[l]` lists the 15 biggest entries inside (`scan.Largest`) or, for an
     item with several paths, every path.
5. Summary: every marked item in table order with its full paths (never
   shortened), size and action: "Move to the Trash", "Delete PERMANENTLY"
   (with `--permanent`) or "Move to another drive" plus the destination and
   "askclean will check the drive and may pack it into one .tar archive"
   (`move.NeedsArchive` is **not** called before the confirmation: it
   writes a probe folder). An item whose paths are all inside another marked
   item is shown as "already included in #N" and not acted on twice; an
   unmarked item inside a marked one is listed as going along with it. A
   delete step that would also delete an item the person chose to keep or
   move is shown as `NOT done: …` and skipped. Then `Type yes to go ahead,
   or b to go back and change something (anything else cancels): `. With
   `--permanent`: `Type permanently to delete these for good, or b to go
   back and change something (anything else cancels): `. `b` returns to the
   review with every mark kept; only the exact word (any case, spaces
   trimmed) goes ahead. With `--dry-run` the summary is labelled DRY RUN
   and nothing is done: no Trash, no copy, no probe, no history entry, no
   change to `state.json` (the checklist is still saved).
6. Act, item by item in table order, with a line per action and result.
   Right before each path: `os.Lstat` again (still there, still the same
   file and type as when it was marked, under the same real folder; a
   folder that became a link is skipped), protect `Check` again, and refuse
   the home folder, anything containing it, and a drive's top folder.
   - Delete: `trash.MoveToTrash` per path (or `trash.Remove` with
     `--permanent`). If the Trash fails: show the error and ask for this
     item `[r] try again  [p] delete it permanently instead  [s] skip`; `[p]`
     also needs the word `permanently` typed for that item. Never an
     automatic fallback. Paths the trash package refuses (`RefusedError`)
     are never offered for permanent deletion. On Windows an item that
     cannot go to the Recycle Bin (too big for it, or the Recycle Bin is
     off for that drive) is not handed to Windows, which would delete it
     for good; it fails with the reason and gets the same three choices.
   - Move: `move.NeedsArchive`; if true, explain and ask `Pack it into one
     .tar archive? [y/n]` (n = skip). `move.Copy` with a progress bar, then
     files/bytes, skipped entries and notes. If `Verified`: `Copied and
     verified (N files, X). Delete the original now? It goes to the Trash.
     [y/n]` (with `--permanent` the person must type `permanently`). Right
     before deleting, the original and the copy are checked again (rule 6);
     a delete that fails part-way is reported as `original PARTLY deleted`.
     If not verified: show the differences, keep the original and the copy.
   - Ctrl+C: the current file operation finishes or is aborted safely
     (`move.Copy` removes its partial copy), the remaining items are
     skipped, and the report says what was and was not done (exit 130). A
     second Ctrl+C ends askclean at once.
7. End: free space before and after; for the Trash, "The space is freed
   when you empty the Trash: " + `trash.HowToEmpty()`. Every action (and
   every skip or failure) is appended to `history.log` as one tab-separated
   line: RFC 3339 time, action, path, size in bytes, where it went or the
   error (folder 0700, file 0600). Control characters, invisible
   formatting characters and invalid UTF-8 in names are shown as visible
   escapes (`\t`, `\x1b`, `‮`, `\xff`) on screen, in checklist.md and
   in history.log.
8. The checklist is saved as Markdown to
   `<UserConfigDir>/askclean/checklist.md` (table with numbers, sizes,
   decisions and results, then every item's note) and its path is printed.
   Keep decisions are remembered in `state.json` next to it, keyed by
   `Item.Key`: next time those items start as "keep (last time)" and are
   skipped (they can be changed with `[j]`). They are also saved when the
   review is stopped with Ctrl+C. Delete and move marks are never
   remembered.

## Other commands

- `askclean scan [path]` — read-only report, never prompts: disk space,
  the checklist table (no Status column), then "Biggest folders in <root>"
  (`scan.Largest`, top 15, measured while the items are being looked for)
  and how many entries could not be read (with the Full Disk Access hint
  on macOS), then "Where the N used on this disk goes" (no path given): the
  home folder (the sum of its children), the readable places outside it
  (`Env.SpaceAreas`: apps, programs and their shared data, `/private/var`
  on macOS; only those on the same disk), on macOS the other APFS volumes
  of the container (`fsutil.VolumeParts`: System, Preboot, Recovery, VM,
  Update), and the rest, named for what it can hold ("could not read" with
  the Full Disk Access hint when the volumes are known). Sizes with
  unreadable parts get a `+`. A child that is another mounted filesystem (USB disk, network
  share, FUSE/rclone mount, disk image) is not listed, except when the
  scanned folder is the top of a disk. With a path: rules still use the
  home folder, but project search, unknown items and the biggest folders
  use the path, and only items inside it are listed.
- `askclean dupes <folder>...` — `dupes.Find` with a progress line; groups
  listed biggest waste first. Unless given as a folder to look in, it does
  not look into bundles, hidden folders (`.git`, `.cache`, `.config`,
  `.local/share` …), `~/Library` and `/Library`, AppData, `~/snap`, iPhone
  and iPad backups, `node_modules`, `bower_components` or `site-packages`;
  it never looks into a Trash or Recycle Bin, and a folder in one given as
  a root is an error. Before each group it prints the list of groups with
  the choice made so far (around the current group when there are more
  than 20) and the running total. Each group shows every copy with size,
  modification time and its full path, a caution next to a copy in a
  cloud-synced folder, a media library, app data or a bundle
  (`dupes.Caution`), suggests keeping `Paths[0]`, and asks `[1-n] keep
  that copy and delete the others  [a] keep all  [s] skip  [b] back  [j]
  jump to a group  [t] show the list  [q] finish  [?] help`. Before the
  groups it lists whole folders that are copies of each other (every file
  of at least the compared size directly in one has its only other copy in
  the other, and the other way round); in a group of such a pair, `[f N]`
  marks every group whose two copies are in those folders to keep the copy
  in N's folder (groups with a third copy are left alone). Protected
  copies are never marked, nor is a copy that might be the kept copy seen
  a second time (for example through a network or FUSE drive). Then the
  same summary → `yes` (or `permanently`, both with `b` to go back) →
  Trash flow; right before every attempt to delete (including `[r]` and
  `[p]` after a Trash failure) both files are hashed again and the extra
  copy is deleted only if the kept copy still exists and both are still
  byte-identical. The kept copy is never deleted. Free space before and
  after is measured on the drive of the first folder given.
- `askclean move <path> <destination-folder>` — reports unusable lines of
  the protected list, refuses links and protected paths, checks the
  destination as `[m]` does, shows sizes, asks for `yes`, then the same
  NeedsArchive → Copy → verify → ask-before-deleting flow. Supports
  `--dry-run` and `--permanent`.
- `askclean protect list|add <path>|remove <path>` — list shows how many
  built-in places are protected, the person's own entries and the file's
  location.
- `askclean rules` — the catalog for this OS by category, then the project
  rules, each with path patterns, risk, regenerates and suggestion.
- `askclean undo` — reads history.log and lists, newest first, what askclean
  moved to the Trash that can be put back: still at the recorded place in
  the Trash, about as big as then (within 10% or 10 MB, so an item that
  later got the same name in the Trash is not offered), and nothing at its
  old path. The person types numbers or `all`, sees the list, types `yes`;
  `trash.PutBack` moves each back without replacing anything (the folder it
  was in must still exist) and removes the Trash's own record (.trashinfo,
  $I file). Each result goes to history.log (`put-back`,
  `put-back-failed`). Supports `--dry-run`.
- `askclean status` — one line about the home folder's disk, for a shell
  startup file; at 90% full or under 10 GB free it suggests running
  askclean. Never writes anything.
- What grew: the review saves every item's size in `sizes.json` (next to
  state.json, also in a dry run) and, from the second review on, shows the
  items that grew by 100 MB or more since then (up to 5, biggest growth
  first). `askclean scan` shows it too but never writes the file.
  sizes.json also keeps how full the disk was at the end of the review
  (updated after acting) and the fill rate: the next review, `scan` and
  `status` say "full in about N" when the disk filled up by at least 1 GB
  over at least a day. From history.log the review and `scan` list items
  askclean deleted before that are 100 MB or bigger again ("Came back",
  not if put back since), and after acting the review sums up everything
  askclean deleted, less what was put back.
- `askclean version` — one line: `askclean <version> (<commit>, <date>)`,
  just `askclean dev` for a local build.
- `askclean help`, `-h`, `--help` — usage; its first line is the promise.

Global flags may come before or after the command: `--dry-run`,
`--permanent`, `--no-color` (also `NO_COLOR`; colour is only used on a
terminal; Windows consoles get virtual-terminal processing switched on or
no colour), `--min-size SIZE` (`500MB`, `1GB`, `2.5G`, `1GiB` or bytes;
default 50 MB for rules, 1 GB for unknown items (100 MB in the personal
folders), 100 MB for unused apps, 1 MB for dupes; one value given applies
to all), `--path FOLDER` (repeatable: extra roots for the
project search and unknown items, next to the home folder), `--depth N`
(project search depth, default 6, `0` = off). Exit codes: 0 ok, 1 error,
2 usage error, 130 interrupted.

## Packages and their exported API

- `internal/core` — shared types: `Item`, `Entry`, `Risk`, `Regen`,
  `Category`, `Recommendation`, `Decision` (see core.go). **Do not change
  existing fields**; adding is allowed only by the integration step.
- `internal/fsutil` — `DirSize`, `FreeSpace`, `Human`, `Expand`, `SamePath`,
  `IsWithin`, `Exists`, `Home`, `OpenInFileManager`, `Allocated(info)` (the
  space a file takes on disk; 0 for online-only cloud files on Windows;
  see fsutil.go), and `SameVolume(a, b string) (bool, error)` (volume.go;
  device numbers on Unix, volume mount points on Windows, plus "same total
  and free space" for APFS volumes sharing a container). `SizeInfo.Files`
  counts a hard-linked file once. `VolumeParts(ctx, path)` lists the APFS
  volumes sharing path's container with their space in use (macOS, from
  `/usr/sbin/diskutil apfs list -plist`; nil elsewhere).
- `internal/trash`
  - `func Available() bool`; `var ErrUnavailable`
  - `func MoveToTrash(path string) (where string, err error)` — on Windows
    `where` is the item's path inside the Recycle Bin folder (what
    history.log records); a saved web page and its `_files` folder are
    never taken along with each other.
  - `func Remove(path string) error` — permanent; never goes into another
    filesystem (a mount that shows up after the check is left untouched
    and the error says so).
  - Both refuse, with a `*RefusedError` (never offered for permanent
    deletion): "", relative paths, a drive's top folder, the top of a
    mounted filesystem or a folder with another drive, disk image, network
    share, bind mount or Windows volume mounted inside it, `/System/Volumes/Data`,
    and the home folder and the folders above it, also when reached under
    another name (a macOS `/System/Volumes/Data` path, a Linux bind mount, a
    Windows 8.3 short name). On Windows also names Windows would read as a
    different item: ending in `.` or space, a `:` stream name, characters
    Windows does not allow, `\\?\` or `\\.\` paths, a final 8.3 short name.
  - `func HowToEmpty() string`
- `internal/protect`
  - `type List struct{...}`; `func Load() (*List, error)`; `func LoadFrom(file string) (*List, error)`; `func Path() string`
  - `func (l *List) Check(path string) (blocked bool, reason string)` — also
    looks at the disk: it reads the mount table and, when name patterns
    exist, walks folders (about one extra read-only walk of each folder
    item at Apply time and again at the re-check before acting).
  - `func (l *List) Add(path string) error`; `func (l *List) Remove(path string) error`; `func (l *List) Entries() []string`; `func (l *List) Problems() []string` (unusable lines); `var ErrNotListed`
  - `func (l *List) Apply(items []core.Item) []core.Item` — sets `Protected`/`ProtectedBy`.
  - `type Builtin`; `func Builtins() []Builtin`; `func BuiltinsFor(goos, home string) []Builtin`
- `internal/rules`
  - `type Rule struct{...}` (also `Unreadable`, `MinAge`, `Also`,
    `Versions`, `Newest *Variant`); `type ProjectRule struct{...}` (also
    `Each`, `One`); `type Variant`; `type Kind`
  - `func CatalogFor(goos string) []Rule`; `func Catalog() []Rule`; `func ProjectRules() []ProjectRule`
  - `type Options struct{ Home string; ProjectRoots []string; MaxDepth int; MinSize int64; Progress func(string) }`
  - `func Detect(ctx context.Context, opt Options) ([]core.Item, error)` —
    an outer match covers what is inside it only within one rule (and for
    project folders inside catalog items); a place another rule looks at
    more closely is left to that rule, wherever environment variables
    point.
- `internal/scan`
  - `type Entry struct{ Path string; IsDir bool; Size fsutil.SizeInfo }`
  - `func Largest(ctx context.Context, root string, limit int) ([]Entry, error)`
  - `func Unknown(ctx context.Context, roots []string, known []core.Item, minSize int64, progress func(string)) ([]core.Item, error)`
  - `func LargeFiles(ctx context.Context, root string, minSize int64, limit int) ([]Entry, error)`
  - `func UnusedApps(ctx context.Context, minSize int64) ([]core.Item, error)` —
    macOS: `.app` folders in `/Applications` of at least minSize (default
    100 MB) last opened (Spotlight's `kMDItemLastUsedDate`, else
    `kMDItemDateAdded`) over six months ago, as `RecReview` items; apps
    protected by System Integrity Protection are left out. Elsewhere none.
- `internal/move`
  - `type Options struct{ Archive bool; Progress func(done, total int64); OnPhase func(Phase) }`; `type Phase` (`PhaseCopy`, `PhaseVerify`)
  - `type Result struct{ Source, Dest string; Archive bool; Files, Bytes int64; Verified bool; Mismatches, Skipped, Notes []string }` —
    `Notes` are non-fatal: permissions, times or "downloaded from" marks
    the drive did not keep, unfinished copies (`*.askclean-partial`) or
    probe folders an interrupted run left there (listed, never removed),
    and a copy that could only be read back through memory.
  - `func NeedsArchive(src, destDir string) (bool, string)` — tries links,
    permissions, extended attributes and case in a `.askclean-probe-*`
    folder it removes again.
  - `func Copy(ctx context.Context, src, destDir string, opt Options) (Result, error)` — copies then verifies; never deletes the source.
  - `func Verify(ctx context.Context, r *Result) error`; `func VerifyProgress(ctx, r, progress) error`; `func Leftovers(destDir string) ([]string, error)`
  - Errors: `ErrDestExists`, `ErrNotEnoughSpace`, `ErrOverlap`,
    `ErrMountInside` (a folder with another drive mounted inside it; on
    Linux bind mounts count too).
- `internal/dupes`
  - `type Group struct{ Size int64; Hash string; Paths []string }`; `func (g Group) Wasted() int64` —
    `Paths` is ordered best-to-keep first: copies in a cloud-synced folder
    or an app's media library, then ordinary copies, then copies in
    Downloads/Desktop or named like a copy; then shortest, then
    alphabetical.
  - `type Options struct{ MinSize int64; Progress func(string) }`; `const DefaultMinSize`
  - `func Find(ctx context.Context, roots []string, opt Options) ([]Group, error)`
  - `func Caution(path string) string` — the sentence to show next to a
    copy in a cloud-synced folder, a media library, app data or a bundle,
    or "".
  - `func ToItems(groups []Group) []core.Item`
- `internal/ui` — the commands (`Review`, `ScanReport`, `Dupes`, `Move`,
  `ProtectList`, `ProtectAdd`, `ProtectRemove`, `Rules`), tables, colour,
  prompts. Everything comes in through `Env`: `Term` (output, width,
  colour, progress), `Input` (answers from an `io.Reader`), `Home`,
  `ConfigDir`, `LoadProtect`, `Scan Scanners` (Detect, Unknown, Largest,
  Dupes, DirSize, Apps: read-only), `Actions` (the only operations that
  change files: `Trash`, `Remove`, `NeedsArchive`, `Copy`), `FreeSpace`,
  `SameVolume`, `Open`, `HowToEmpty`, `Now`, `SpaceAreas`, `VolumeParts`. `NewSystemEnv` wires the real
  ones; tests build an `Env` on a fake home in `t.TempDir()` with fake
  actions and scripted answers. `ErrInterrupted` means Ctrl+C;
  `UsageError` means exit code 2.
- `cmd/askclean` — argument parsing (standard `flag` package, flags before
  or after the command), signal handling (`signal.NotifyContext`) and exit
  codes; `main` only calls `run`.

## Sizes

Shown with decimal units like macOS Finder (`fsutil.Human`: 1 GB = 10^9 bytes).
"Space freed" uses allocated size (`SizeInfo.Allocated`); for a duplicate
it is the space only that copy takes (on APFS clone-aware, so a clone frees
little). "Space needed to copy" counts the length of every file, each
hard-link name counted, rounded up to the destination's allocation unit
(at least 4 KiB, e.g. 128 KiB on many exFAT drives), plus 5% and 10 MB; an
archive also needs its tar headers and attribute records.
