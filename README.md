# askclean

[![CI](https://github.com/Z4K10-AI/askclean/actions/workflows/ci.yml/badge.svg)](https://github.com/Z4K10-AI/askclean/actions/workflows/ci.yml)

askclean is a free, open-source program you run in your terminal to clean
up your disk on macOS, Windows and Linux (FreeBSD too). It finds what
is taking up space, such as caches, old installers, build folders, emulators
and forgotten downloads. It explains each one in plain words: what it is,
what happens if you delete it, and whether it comes back by itself. Then it
gives you a recommendation and the reason for it. You go through the list
one item at a time and decide. It is a single small program with no
accounts, no ads and no data collection.

> **askclean never deletes anything without asking you first.**
> It shows you the exact list of what will happen, and nothing changes until
> you type `yes`. Deleted items go to the Trash / Recycle Bin, so you can
> change your mind.

## Contents

- [What it looks like](#what-it-looks-like)
- [Install](#install)
  - [If typing `askclean` says "command not found"](#if-typing-askclean-says-command-not-found)
- [Usage](#usage)
- [How it keeps you safe](#how-it-keeps-you-safe)
- [What it looks for](#what-it-looks-for)
- [FAQ](#faq)
- [Contributing](#contributing)
- [License](#license)

## What it looks like

*This is an illustrative example, trimmed. Your items, sizes and wording
will be different.*

```text
$ askclean
askclean never deletes anything without asking you first.
Your disk: 500 GB total, 467 GB used, 33 GB free (93% full)

Scanned in 9.3s: 5 known items and 1 big folder or file askclean has no rule for.

Here is what askclean found, biggest first. Nothing has been changed.

  #   Item                        Size  Regenerates  Risk     Suggestion  Status
────────────────────────────────────────────────────────────────────────────────
> 1   Xcode build cache          18 GB  yes          safe     delete      -
  2   Docker Desk…p disk image   14 GB  partly       caution  see advice  -
  3a  Pixel_7_API_34.avd        6.1 GB  partly       caution  delete      -
  3b  Pixel_4_API_30.avd        3.2 GB  partly       caution  delete      -
  4   Movies/Holiday 2024       7.8 GB  no           careful  move        -
  5   Chrome cache              1.9 GB  yes          safe     delete      -
Marked: 0 items, 0 B will be freed

#1  Xcode build cache  18 GB
  Path:                 ~/Library/Developer/Xcode/DerivedData
  Size:                 18 GB in 412873 files
  What it is:           Temporary files Xcode makes while it builds your apps.
  If you delete it:     Xcode rebuilds them the next time you build. That first
                        build is slower.
  Comes back by itself: yes
  Risk:                 safe (nothing you need is lost; at most it costs some
                        time to rebuild or download things again)
  Suggestion:           delete. It is only a cache, and it often grows to tens
                        of GB.
  Advice:               Quit Xcode first.

[d] delete  [k] keep  [m] move to another drive  [l] list contents
[o] open in file manager  [s] skip  [b] back  [j] jump to an item
[t] show table  [q] finish reviewing  [?] help
Your choice for #1: d
Marked #1 to be deleted (it goes to the Trash after you confirm at the end).

... (the table is shown again, then the next item, and so on) ...

Here is exactly what askclean will do:

  1     Move to the Trash · Xcode build cache  18 GB
        ~/Library/Developer/Xcode/DerivedData
  3a    Move to the Trash · Pixel_7_API_34.avd  6.1 GB
        ~/.android/avd/Pixel_7_API_34.avd
  5     Move to the Trash · Chrome cache  1.9 GB
        ~/Library/Caches/Google/Chrome

Total: 3 items, about 26 GB will be freed.
Items moved to the Trash keep using space until you empty it.

Type yes to go ahead, or b to go back and change something (anything else cancels): yes

#1 Xcode build cache
  moved to the Trash ~/Library/Developer/Xcode/DerivedData
#3a Pixel_7_API_34.avd
  moved to the Trash ~/.android/avd/Pixel_7_API_34.avd
#5 Chrome cache
  moved to the Trash ~/Library/Caches/Google/Chrome

Done: 3 items.
Free space: 33 GB before, 33 GB now (0 B freed).
The space is freed when you empty the Trash: in Finder choose Finder > Empty
Trash, or right-click the Trash in the Dock and choose Empty Trash
Everything askclean did is logged in
  /Users/you/Library/Application Support/askclean/history.log
Checklist saved to
  /Users/you/Library/Application Support/askclean/checklist.md
```

## Install

askclean is one program file. The installers below download it from this
project's [GitHub Releases](https://github.com/Z4K10-AI/askclean/releases),
check its SHA-256 checksum, and copy it into a folder in your home
directory. They never need administrator rights.

**What you need:** a 64-bit computer (Intel/AMD or ARM) with one of these:

| System | Oldest version that works |
| --- | --- |
| macOS | macOS 11 Big Sur (Apple silicon or Intel) |
| Windows | Windows 10 and 11; Windows 7, 8 and 8.1 with the separate `windows-legacy` download (64-bit Intel/AMD) |
| Linux | kernel 3.2: Ubuntu 12.04 and every later Ubuntu, and every current distribution (on Windows' WSL, use WSL 2) |
| FreeBSD | FreeBSD 13 |

These are the systems that the Go versions askclean is built with support:
Go 1.24 for the Mac programs (the last Go that runs on macOS 11) and Go 1.26
for the others. Official Go no longer supports Windows 7, 8 and 8.1, so their
download (`askclean_<version>_windows-legacy_amd64.zip`) is built with
[go-legacy-win7](https://github.com/thongtech/go-legacy-win7), the same Go
version patched to run there; the Windows installer picks it by itself. On
Windows 7, install [Windows Management Framework 5.1](https://www.microsoft.com/download/details.aspx?id=54616)
first to get PowerShell 5.1, or download the zip by hand (see below).
Tests run on Windows 10 and 11, Ubuntu 14.04 to the newest release, Debian,
Fedora, Alpine, Arch and macOS; GitHub has no Windows 7 or 8 test machines.
askclean cannot start on anything older, so on an older macOS, Windows or
Linux the installers stop before downloading anything and say why.

### macOS, Linux and FreeBSD

Open a terminal and paste:

```sh
curl -fsSL https://raw.githubusercontent.com/Z4K10-AI/askclean/main/install.sh | sh
```

No `curl`? Use `wget`:

```sh
wget -qO- https://raw.githubusercontent.com/Z4K10-AI/askclean/main/install.sh | sh
```

On FreeBSD, which has neither out of the box, use its built-in `fetch`:

```sh
fetch -q -o - https://raw.githubusercontent.com/Z4K10-AI/askclean/main/install.sh | sh
```

What the script does:

1. Works out your system (macOS, Linux or FreeBSD; Intel/AMD or ARM), and
   stops if it is older than the versions above.
2. Downloads the matching release and its `checksums.txt` with `curl`, `wget`
   or, on FreeBSD, `fetch`, over HTTPS only.
3. Checks the SHA-256 checksum. If it does not match, it stops and installs nothing.
4. Copies `askclean` into `~/.local/bin`. It never uses `sudo` and never edits
   your shell settings. If that folder is not on your `PATH`, it prints the
   exact line to add for your shell (zsh, bash, fish, csh/tcsh or sh); see
   [If typing `askclean` says "command not found"](#if-typing-askclean-says-command-not-found).

Options go after the `|`, right before `sh`:

```sh
# A specific version
curl -fsSL https://raw.githubusercontent.com/Z4K10-AI/askclean/main/install.sh | ASKCLEAN_VERSION=v1.2.3 sh

# A different folder, e.g. one that is already on your PATH
curl -fsSL https://raw.githubusercontent.com/Z4K10-AI/askclean/main/install.sh | ASKCLEAN_INSTALL_DIR="$HOME/bin" sh
```

It's a good habit to read a script before you run it:

```sh
curl -fsSL https://raw.githubusercontent.com/Z4K10-AI/askclean/main/install.sh -o askclean-install.sh
less askclean-install.sh
sh askclean-install.sh
```

### Windows

Open **PowerShell** (the normal one; you don't need "Run as administrator")
and paste:

```powershell
irm https://raw.githubusercontent.com/Z4K10-AI/askclean/main/install.ps1 | iex
```

In **Command Prompt** (`cmd.exe`), where `irm` does not exist, paste this
instead:

```bat
powershell -NoProfile -Command "irm https://raw.githubusercontent.com/Z4K10-AI/askclean/main/install.ps1 | iex"
```

It works with Windows PowerShell 5.1 (built into Windows 10 and 11) and
PowerShell 7. It checks the download's SHA-256 checksum the same way, puts
`askclean.exe` in `%LOCALAPPDATA%\Programs\askclean`, and adds that folder to
your own PATH (not the whole computer's). **Open a new terminal window**
afterwards, then type `askclean`.

Options are set in the same line, before the command. They stay set until
you close that PowerShell window.

```powershell
# A specific version
$env:ASKCLEAN_VERSION = 'v1.2.3'; irm https://raw.githubusercontent.com/Z4K10-AI/askclean/main/install.ps1 | iex

# A different folder. If it holds other programs too, uninstalling askclean
# later means deleting only askclean.exe from it.
$env:ASKCLEAN_INSTALL_DIR = 'C:\Tools'; irm https://raw.githubusercontent.com/Z4K10-AI/askclean/main/install.ps1 | iex

# Leave your PATH alone
$env:ASKCLEAN_NO_MODIFY_PATH = '1'; irm https://raw.githubusercontent.com/Z4K10-AI/askclean/main/install.ps1 | iex
```

In Command Prompt, set them with `set` first, for example
`set ASKCLEAN_INSTALL_DIR=C:\Tools`, then run the `powershell` line above.

To read the script before you run it:

```powershell
irm https://raw.githubusercontent.com/Z4K10-AI/askclean/main/install.ps1 -OutFile askclean-install.ps1
notepad askclean-install.ps1
powershell -NoProfile -ExecutionPolicy Bypass -File .\askclean-install.ps1
```

(`-ExecutionPolicy Bypass` lets this one script run in this one window;
Windows does not run downloaded scripts otherwise.)

### With Homebrew (macOS and Linux) or Scoop (Windows)

If you already use [Homebrew](https://brew.sh):

```sh
brew install Z4K10-AI/tap/askclean
```

If you already use [Scoop](https://scoop.sh) on Windows 10 or 11:

```powershell
scoop bucket add askclean https://github.com/Z4K10-AI/scoop-bucket
scoop install askclean
```

Both update with `brew upgrade` / `scoop update askclean`; a new askclean
release reaches them within a few hours.

### With Go

If you have [Go](https://go.dev/dl/) 1.24 or newer (preferably the newest
release, which has the latest security fixes):

```sh
go install github.com/Z4K10-AI/askclean/cmd/askclean@latest
```

This puts `askclean` in `$(go env GOPATH)/bin`.

### Download by hand

On the [Releases](https://github.com/Z4K10-AI/askclean/releases) page, download
`checksums.txt` and the file for your computer (your web browser puts them in
your Downloads folder):

| Computer | File |
| --- | --- |
| Mac with Apple silicon (M1 or newer) | `askclean_<version>_darwin_arm64.tar.gz` |
| Mac with Intel processor | `askclean_<version>_darwin_amd64.tar.gz` |
| Linux, 64-bit Intel/AMD | `askclean_<version>_linux_amd64.tar.gz` |
| Linux, 64-bit ARM (e.g. Raspberry Pi with a 64-bit system) | `askclean_<version>_linux_arm64.tar.gz` |
| Windows, Intel/AMD | `askclean_<version>_windows_amd64.zip` |
| Windows on ARM | `askclean_<version>_windows_arm64.zip` |
| Windows 7, 8 and 8.1 (64-bit) | `askclean_<version>_windows-legacy_amd64.zip` |
| FreeBSD | `askclean_<version>_freebsd_amd64.tar.gz` or `_freebsd_arm64.tar.gz` |

In a terminal, first go to the folder the files are in. Replace `1.2.3` and
`darwin_arm64` below with the version and computer in your file's name.

```sh
cd ~/Downloads
```

Check the file before you open it. The command should print `OK`:

```sh
# macOS
grep -F askclean_1.2.3_darwin_arm64.tar.gz checksums.txt | shasum -a 256 -c

# Linux
grep -F askclean_1.2.3_linux_amd64.tar.gz checksums.txt | sha256sum -c

# FreeBSD: the two values must be identical
sha256 -q askclean_1.2.3_freebsd_amd64.tar.gz; grep -F askclean_1.2.3_freebsd_amd64.tar.gz checksums.txt
```

Then unpack it into a new folder of its own (the archive also holds a
`README.md` and a `LICENSE`, which would replace files with those names in
your Downloads folder), and move the program into `~/.local/bin`:

```sh
mkdir -p askclean-download
tar -xzf askclean_1.2.3_darwin_arm64.tar.gz -C askclean-download
mkdir -p ~/.local/bin
mv askclean-download/askclean ~/.local/bin/
```

Now type `askclean version`. If it says "command not found", follow
[the steps below](#if-typing-askclean-says-command-not-found) once.

On Windows, open PowerShell in your Downloads folder (`cd ~\Downloads`) and
compare the two values by eye. They must be identical:

```powershell
(Get-FileHash .\askclean_1.2.3_windows_amd64.zip -Algorithm SHA256).Hash.ToLower()
Select-String askclean_1.2.3_windows_amd64.zip .\checksums.txt
```

Then right-click the zip file and choose **Extract All...**, and move
`askclean.exe` into a folder of its own, such as
`%LOCALAPPDATA%\Programs\askclean`. Add that folder to your PATH as
described [below](#if-typing-askclean-says-command-not-found).

If you downloaded with a web browser on macOS and the Mac says it "cannot
verify the developer", clear the download flag once:
`xattr -d com.apple.quarantine ~/.local/bin/askclean`. The installer script
doesn't need this.

Every release file also comes with a signed record from GitHub of how it
was built: from which commit of this repository, by which workflow. With the
[GitHub CLI](https://cli.github.com) you can check that a file you
downloaded is one of them:

```sh
gh attestation verify askclean_1.2.3_darwin_arm64.tar.gz --repo Z4K10-AI/askclean
```

The builds are also reproducible: anyone can rebuild a release from its tag
and get files with exactly the checksums in its `checksums.txt` (see
[CONTRIBUTING.md](CONTRIBUTING.md#checking-a-release-by-rebuilding-it)).

### If typing `askclean` says "command not found"

That means the folder askclean is in is not on your `PATH` yet: the list of
folders your terminal looks in for programs. The installer prints the line to
fix it for your shell. Here they are again for the usual folder,
`~/.local/bin`. Run the one for your shell once, then **open a new terminal
window**. (Not sure which shell you have? `echo $SHELL` shows it.)

| Shell | Run this once |
| --- | --- |
| zsh (the standard on macOS) | `echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.zshrc` |
| bash on Linux | `echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.bashrc` |
| bash on macOS | `echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.bash_profile`, but if you have no `~/.bash_profile` and do have a `~/.bash_login` or `~/.profile`, put it into that file instead (bash on macOS reads only one of them) |
| fish | `fish_add_path ~/.local/bin` |
| csh or tcsh (FreeBSD) | `echo 'set path = ("$HOME/.local/bin" $path)' >> ~/.cshrc` |
| sh, dash or ksh | `echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.profile` |

Until then, you can always start it with its full path: `~/.local/bin/askclean`.
On many Linux systems, logging out and back in also puts `~/.local/bin` on
your PATH by itself, once the folder exists.

On Windows the message is "'askclean' is not recognized as the name of a
cmdlet" (PowerShell) or "... is not recognized as an internal or external
command" (Command Prompt). First open a new terminal window: PATH changes
only reach windows opened afterwards. If it still happens, add the folder by
hand:

1. Open the Start menu, search for **Edit environment variables for your
   account**, and open it.
2. Select `Path` in the upper list and click **Edit...**.
3. Click **New**, type the folder askclean.exe is in (for example
   `%LOCALAPPDATA%\Programs\askclean`), and click **OK** twice.
4. Open a new terminal window.

Running the installer again also adds its folder to your PATH.

### Uninstall

If you installed it with Homebrew or Scoop, run `brew uninstall askclean`
or `scoop uninstall askclean`. Otherwise delete the program file:

```sh
rm ~/.local/bin/askclean          # or wherever `command -v askclean` points
```

If you added a PATH line for it to `~/.zshrc`, `~/.bashrc` or another
settings file, you can delete that line too, unless other programs in that
folder need it.

On Windows, with the standard folder, delete the whole folder. In
PowerShell:

```powershell
Remove-Item -Recurse "$env:LOCALAPPDATA\Programs\askclean"
```

or in Command Prompt:

```bat
rmdir /s "%LOCALAPPDATA%\Programs\askclean"
```

Then remove that folder from your PATH: open the Start menu, search for
**Edit environment variables for your account**, select `Path`, click
**Edit...**, and delete the `...\Programs\askclean` line. If you installed
into a folder of your own with `ASKCLEAN_INSTALL_DIR`, delete only
`askclean.exe` from it, and keep the folder and its PATH line: they may
belong to your other programs.

askclean also keeps a small settings folder. It holds your protected list
(`protected.txt`), the log of everything it did (`history.log`), your last
checklist (`checklist.md`) and the items you chose to keep (`state.json`).
Delete it too if you want everything gone:

| System | Settings folder |
| --- | --- |
| macOS | `~/Library/Application Support/askclean` |
| Linux, FreeBSD | `~/.config/askclean` (or `$XDG_CONFIG_HOME/askclean`) |
| Windows | `%APPDATA%\askclean` |

## Usage

Just run:

```sh
askclean
```

That is the guided clean-up (the same as `askclean review`):

1. It shows your disk: total, used, free, and how full it is.
2. It scans known places for this system, the build folders in your
   projects, and then big folders it has no rule for. Scanning only
   reads; it changes nothing. Ctrl+C stops it at once. Then it shows where
   all the used space on the disk goes (your home folder, apps, the system
   itself, and what it could not read), and what grew the most since your
   last review, such as "+3.2 GB Chrome cache", so you see what keeps
   filling your disk. It also tells you how fast the disk filled up since
   your last review and when it will be full at that rate, and which
   things it deleted before have come back (they refill by themselves, so
   deleting them again helps only for a while). After a clean-up it says
   how much it has cleaned up in all your runs together.
3. It shows the checklist, biggest first: `# | Item | Size | Regenerates |
   Risk | Suggestion | Status`. Related items share a number with letters
   (`#3a`, `#3b`), such as every Android emulator. Protected items show a
   🔒 and the status `protected`. Items askclean will not delete itself say
   `see advice`.
4. It goes through the items **one at a time**, biggest first. For each one
   it shows the updated table, then what the item is, what happens if it is
   deleted, whether it comes back, the risk, what askclean suggests and why,
   and any advice. Then you choose:

   | Key | Does |
   | --- | --- |
   | `d` | mark it to be deleted (to the Trash, after you confirm at the end) |
   | `k` | keep it; askclean remembers this next time |
   | `m` | mark it to be moved to a folder on another drive |
   | `l` | list the 15 biggest things inside it (or all of its paths) |
   | `o` | show it in Finder / Explorer / your file manager |
   | `s` | skip it for now (on a marked item: take the mark off) |
   | `b` | go back to the previous item |
   | `j` | jump to an item by its number, for example `j 3b` (or just type `3b`) |
   | `t` | show the whole table again |
   | `q` | finish reviewing and see the summary |
   | `?` | help |

   Protected items and items that need an app's own command or
   administrator rights can't be marked with `d` or `m`; askclean says why
   and shows the advice instead. For `m` you type a destination folder (or
   drag it into the terminal). It must exist, be on a different drive
   (moving within the same drive frees nothing) and have room for the copy;
   askclean offers the last folder you used again. If an item is inside
   another marked item, or holds items you chose to keep or move, askclean
   explains and asks before changing either.
5. It shows the exact list of actions, with every path and size, and how
   much space they free. Type `yes` to go ahead, or `b` to go back and
   change something; anything else (including `y`) cancels and nothing
   changes. With `--permanent` the word is `permanently`.
6. It does each action in table order and reports the result. Right before
   each one it checks the path again: it must still be there, still be the
   very same file or folder in the same place (a folder that became a link
   is skipped), and not be protected. If the Trash fails for an item,
   askclean shows the error and asks: `[r]` try again, `[p]` delete
   permanently instead (you then type `permanently`), or `[s]` skip. A move
   copies, verifies every file, and only then asks whether to delete the
   original; right before deleting it, askclean checks that neither the
   original nor the copy changed since. At the end you see your free space
   before and after, and how to empty the Trash.

The checklist is saved as `checklist.md` in the settings folder, so you can
read it later. Items you chose to keep start as "keep (last time)" on the
next run and are skipped (use `j` to change one). Marks to delete or move
are never remembered.

### Commands

| Command | What it does |
| --- | --- |
| `askclean` | The guided clean-up described above (same as `askclean review`). |
| `askclean scan [folder]` | A read-only report: your disk, the checklist table, the 15 biggest things in your home folder (or in `folder`), what kind of files fill it (videos, photos, music, documents, archives and installers, apps, everything else), and where all the used space on the disk goes: your home folder, apps, programs, the system itself and what askclean could not read. Never asks anything, never changes anything. |
| `askclean dupes <folder>...` | Finds files that are exact copies of each other. For each group you pick the copy to keep; after you type `yes`, the other copies go to the Trash. Right before deleting, both files are read again to make sure they are still identical. It does not look inside apps' own data, hidden folders, app bundles or the Trash unless you name such a folder, and it warns about copies in cloud-synced folders (deleting there also deletes online). It also finds whole folders that are copies of each other (such as "Holiday" and "Holiday copy"): one answer, `f 1`, keeps one folder's files and marks all their copies in the other. |
| `askclean move <path> <destination-folder>` | Copies something to another drive, checks every file, then asks before deleting the original. |
| `askclean protect list` | Shows your own protected list, how many places are always protected, and where the list is kept. |
| `askclean protect add <path>` | Adds a file or folder to your protected list. |
| `askclean protect remove <path>` | Takes it off the list again. |
| `askclean rules` | Prints everything askclean knows about on this system, by category, with risk, whether it comes back, and the suggestion. |
| `askclean undo` | Puts back what askclean moved to the Trash, exactly where it was. You choose which ones and type `yes`. It never replaces anything, and it only offers things that are still in the Trash and as big as when askclean moved them. |
| `askclean status` | One line: how full your disk is. Put it in your terminal's startup file (for example `~/.zshrc`) and it warns you when the disk is almost full (90% or less than 10 GB free). After two reviews it also says when the disk will be full at the current rate. |
| `askclean version` | Shows the version. |
| `askclean help` | Shows help for every command and option. |

### Options

Options can go before or after the command (`askclean --dry-run` and
`askclean review --dry-run` are the same).

| Option | What it does |
| --- | --- |
| `--dry-run` | Shows exactly what would happen, and never changes anything (no Trash, no copying, nothing in `history.log`). The checklist is still saved. A safe way to try askclean. |
| `--permanent` | Deletes permanently instead of using the Trash. You confirm by typing `permanently`. |
| `--min-size SIZE` | Hides things smaller than `SIZE`, such as `500MB`, `1GB`, `2.5G` or a number of bytes. Defaults: 50 MB for known items, 1 GB for big folders askclean has no rule for (100 MB inside Desktop, Documents, Downloads, Movies, Music, Pictures and Videos), 100 MB for apps you have not opened for a long time, 1 MB for `dupes`. A size you give applies to all of them. |
| `--path FOLDER` | Also looks in `FOLDER` (for example a second drive) for project build folders and big folders. Can be given more than once. |
| `--depth N` | How many folder levels deep to look for project build folders (default 6; `0` turns the project search off). |
| `--no-color` | Plain text without colours. Setting `NO_COLOR` does the same. |

Exit codes: `0` done, `1` error, `2` wrong command or option, `130` stopped
with Ctrl+C.

### Examples

```sh
askclean                                   # guided clean-up
askclean --dry-run                         # try it out; nothing will change
askclean scan                              # just look
askclean scan ~/Downloads                  # look at one folder
askclean --min-size 500MB                  # one size limit for everything
askclean --path /Volumes/Work              # also look on a second drive
askclean dupes ~/Pictures                  # find duplicate photos
askclean move ~/Videos /Volumes/MyDrive    # macOS: move videos to an external drive
askclean move ~/Videos /media/$USER/MyDrive   # Linux
askclean protect add ~/important           # never touch this folder
askclean rules                             # what does askclean know about?
askclean --permanent                       # skip the Trash (asks you to type "permanently")
```

On Windows the paths look like this:

```powershell
askclean scan $HOME\Downloads
askclean move $HOME\Videos E:\
askclean protect add C:\Projects\important
```

## How it keeps you safe

These rules apply to every part of askclean. The full version is in
[docs/DESIGN.md](docs/DESIGN.md).

1. **Nothing changes without your OK.** Scanning only reads. To act, you
   mark items one by one, see the exact list of actions with paths and
   sizes, and type `yes`. No `--yes` or `--force` option can skip this.
2. **The Trash by default.** Deleted items go to the Trash / Recycle Bin.
   Permanent deletion needs `--permanent` and a final confirmation that
   says "permanently". If the Trash fails for an item, askclean tells you
   and asks again. It never quietly deletes it for good instead. On
   Windows, an item too big for the Recycle Bin (or on a drive where the
   Recycle Bin is switched off) is never handed to Windows, which would
   delete it for good; askclean asks you instead.
3. **Protected places can't be marked.** System folders, every account's
   home folder itself, the standard folders themselves (Documents, Desktop,
   Downloads, Pictures, Library, AppData ..., also under translated names),
   and your keys and passwords (`~/.ssh`, `~/.gnupg`, keychains) can never
   be marked. Neither can anything you add with `askclean protect add`. A
   path is blocked if it is, is inside, or contains a protected place. A
   folder is also blocked if another drive is mounted inside it, or if it
   holds something matching a protected name pattern (on macOS, any Photos
   library).
4. **It never follows shortcuts.** Symbolic links are never followed when
   measuring, moving or deleting. Deleting a link removes only the link,
   never what it points to.
5. **It checks again just before acting.** Right before each action,
   askclean makes sure the item still exists, is the very same file or
   folder you marked, is not protected, and has not been swapped for a link.
6. **Moving means copy, verify, then ask.** When moving to another drive, it
   copies everything, then reads both copies back and compares the SHA-256
   checksum of every file. Only if every file matches does it offer to
   delete the original, and that goes to the Trash too. Right before
   deleting it, askclean checks that neither the original nor the copy
   changed since. On drives that can't keep links, permissions, extended
   attributes such as Finder tags, or names that differ only in upper and
   lower case (exFAT, FAT32, NTFS on a Mac), it asks whether to pack
   everything into one `.tar` archive instead, and checks that. If anything
   doesn't match, the original and the copy are both kept.
7. **Everything is written down.** Every action is logged in `history.log`
   in the settings folder: the time, what was done, the path, the size and
   where it went.
8. **Its tests never touch real files.** askclean's automated tests only
   use throw-away temporary folders, never your files, your Trash or your
   settings.

Some things need administrator rights or an app's own clean-up command,
such as Docker images, Windows Update files or Linux package caches.
askclean won't delete those itself. It tells you the exact command or
setting to use instead.

## What it looks for

`askclean rules` prints the exact list for your computer, with an
explanation of each item. Here is an overview.

**On every system**

- Browser caches: Chrome, Chromium, Edge, Brave, Firefox.
- Download caches of developer tools: npm, Yarn, pnpm, Bun, pip, uv, Poetry,
  Conda, Gradle, Maven, Cargo, Go, NuGet, Dart/Flutter, Composer, Homebrew,
  CocoaPods.
- Build folders inside your projects, such as `node_modules`, but only
  where the project files show they can be rebuilt.
- More project build folders: SwiftPM `.build`, CMake `cmake-build-*`,
  Unreal `Intermediate` and `DerivedDataCache`.
- Android emulators and system images; Android Studio and JetBrains IDE
  caches (the newest version of each IDE is `caution`, older ones `safe`).
- Test browsers (Playwright, Cypress, Puppeteer), AI model downloads
  (Ollama, LM Studio, Hugging Face), virtual machines.
- App caches such as Spotify and Adobe's media cache; Steam games and
  Steam's web cache; the rclone cache (careful); the Yarn 2+ package cache;
  R package caches (renv as advice only).

**macOS**

- Xcode build cache (DerivedData), archives and device support files; iOS
  Simulator devices, caches and runtimes.
- Installers (`.dmg`, `.pkg`) in Downloads, each with the month you downloaded it and whether its app is installed (installed: delete; not installed yet: keep; not installed and over a year old: review), app updater leftovers, app logs.
- iPhone and iPad backups and software updates; Mail and Messages
  attachment copies.
- Docker Desktop's disk image, Podman machines (advice), Time Machine local
  snapshots, the Trash, the new Microsoft Teams caches.

**Windows**

- Temporary files older than a week, crash dumps, error reports, thumbnail
  and graphics shader caches (including NVIDIA's and AMD's), the new
  Microsoft Teams caches.
- Installers in Downloads, NVIDIA driver installers, iPhone and iPad backups,
  the Recycle Bin.
- Advice for the big system items: the previous Windows installation
  (`Windows.old`), Windows Update and Delivery Optimization files, the
  hibernation file, Windows' own Temp folder, the Internet Explorer/Office
  web cache, the Visual Studio installer cache, and Docker Desktop and WSL
  disks.

**Linux and FreeBSD**

- Thumbnail cache, the Trash, installers and AppImages in Downloads.
- Package caches (APT, DNF/YUM, pacman, zypper, pkg), old Snap revisions,
  unused Flatpak runtimes, packages nothing needs any more.
- The system journal (logs), crash dumps and `/var/crash` reports, Docker
  (also Docker Desktop's disk, rootless and snap Docker) and Podman, Bazel
  caches, the dnf5 cache, virt-manager and GNOME Boxes VM disks, the KDE
  Baloo search index, Steam from the Debian/Ubuntu package or snap.

**Anything else that is big.** Large folders and files that no rule knows
about are listed as `large`: 1 GB or more, and in your own folders
(Desktop, Documents, Downloads, Movies, Music, Pictures, Videos, also under
their translated names on Linux and wherever Windows keeps them) 100 MB or
more. Things inside an app's own data folder are named after the app, such
as "WhatsApp: Message/Media". askclean doesn't guess what they are, but in your own folders it
suggests what to do:

- **delete** only clear leftovers: the installer (`.dmg`, `.pkg`) of an app
  that is already installed, a `.zip` whose files are all in the folder
  next to it, and an app left in Downloads that is also installed;
- **move** photos, videos and music to another drive rather than delete them;
- **keep** anything in which something changed in the last year;
- **review** anything in which nothing changed for over a year.

A project (a Git or other repository) in which nothing changed for over a
year gets the suggestion **move**: moving it to another drive keeps it and
frees the space.

**Apps you don't use.** On macOS, apps in `/Applications` of 100 MB or more
that you haven't opened for over six months are listed to review (Windows
and Linux don't record when a program was last used). Apps macOS itself
protects, such as Safari, are never listed. Big things inside a
cloud-synced folder (Dropbox, OneDrive, Google Drive, iCloud Drive ...) or
inside an app's own data (Messages, Mail, Notes ...) are shown as advice
only: deleting them there also deletes them online, or breaks the app.

## FAQ

**I deleted things, but my free space barely went up. Why?**
Deleted items go to the Trash / Recycle Bin, and the space only comes back
once you empty it: Finder > Empty Trash on macOS, right-click the Recycle
Bin > Empty Recycle Bin on Windows, or your file manager's Trash on Linux.
On macOS, Time Machine may also hold on to deleted files in local
snapshots for a while. On Linux, a program that still has a deleted file
open keeps its space until you close the program.

**Why do askclean and my computer show different sizes?**
Two units are both called "gigabyte". askclean, like macOS Finder and drive
makers, uses 1 GB = 1,000,000,000 bytes. Windows Explorer and tools like
`df -h` use 1 GiB = 1,073,741,824 bytes (1024 × 1024 × 1024), but often still
write "GB". So a "500 GB" drive shows as about 465 "GB" in Windows. Nothing
is missing; it is the same amount counted differently.

**On my Mac, askclean says it skipped some folders.**
macOS protects some folders, such as `~/.Trash`, Mail, Messages and Safari,
from being read by programs in the Terminal unless you allow it. askclean
skips those and tells you so. To include them, open System Settings >
Privacy & Security > Full Disk Access and turn it on for your terminal app
(Terminal, iTerm, ...). You don't have to; everything else works without it.
iPhone and iPad backups and Mail attachment copies that macOS hides then
show up as an item of unknown size that explains these steps and Finder >
Manage Backups.

**Does askclean connect to the internet or collect data?**
No. askclean has no network access at all: no telemetry, no update checks,
no accounts. Only the installer scripts go online, to download askclean from
GitHub.

**I installed it, but typing `askclean` says "command not found".**
The folder it is in is not on your PATH yet. See
[If typing `askclean` says "command not found"](#if-typing-askclean-says-command-not-found).

**Do I need administrator rights (sudo)?**
No. askclean works with your own files. Things that need administrator
rights are shown as advice, with the command or setting to use yourself.

**What do "risk" and "regenerates" mean?**
`safe` means nothing you need is lost; at most it costs some time to
rebuild or download things again (caches, build output). `caution` means
you may lose something, such as logins, settings, offline data or a long
download. `careful` means it is personal or can't be recreated, so only
delete it if you are sure; moving it to another drive is often better.
`regenerates` (the "Comes back by itself" line) says whether it comes back:
`yes`, `partly` or `no`.

**Can I undo?**
Items deleted the normal way are in the Trash / Recycle Bin until you empty
it, so you can put them back from there. `history.log` in the settings
folder lists everything askclean did and where it went. Only `--permanent`
deletes for good, and it asks you to confirm "permanently" first.

## Contributing

Bug reports, ideas and pull requests are welcome. See
[CONTRIBUTING.md](CONTRIBUTING.md) for how to build and test, and how to add
a rule. Please report security problems privately, as described in
[SECURITY.md](SECURITY.md).

## License

askclean is free software under the [MIT License](LICENSE).
