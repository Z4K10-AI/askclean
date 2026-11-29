package main

import (
	"runtime"
	"strings"
)

// helpText is what `askclean help` prints. Its first line is the promise.
// Every line fits an 80-column terminal.
func helpText() string {
	trash := "the Trash"
	if runtime.GOOS == "windows" {
		trash = "the Recycle Bin"
	}
	return strings.ReplaceAll(`askclean never deletes anything without asking you first.

askclean helps you free disk space. It finds what takes space, explains each
thing in plain words (what it is, what happens if you delete it, whether it
comes back by itself) and suggests what to do. You decide, one item at a time.
Then it shows the exact list of actions and changes nothing until you type yes.
Deleted things go to TRASH, so you can change your mind.

Usage:
  askclean                       the guided clean-up (same as: askclean review)
  askclean scan [folder]         a read-only report of what takes space
  askclean dupes <folder>...     find identical files, delete extra copies
  askclean move <path> <folder>  copy to another drive, check every file,
                                 then offer to delete the original
  askclean protect list          show what askclean will never touch
  askclean protect add <path>    never touch this file or folder
  askclean protect remove <path> take it off your protected list
  askclean rules                 everything askclean knows on this system
  askclean status                one line: how full your disk is (for your
                                 terminal's startup file)
  askclean undo                  put back what askclean moved to TRASH
  askclean version               show the version
  askclean help                  show this help

Options (they can go before or after the command):
  --dry-run        show what would happen; never change anything
  --permanent      delete for good instead of using TRASH
                   (you confirm by typing "permanently")
  --min-size SIZE  hide things smaller than SIZE, e.g. 500MB, 1GB or 2.5G
                   (default: 50 MB for known items, 1 GB for big folders
                   askclean has no rule for, 1 MB for dupes)
  --path FOLDER    also look in FOLDER for project build folders and big
                   folders (for example a second drive); can be repeated
  --depth N        how many folder levels deep to look for project build
                   folders (default 6; 0 turns this off)
  --no-color       plain text without colours (NO_COLOR=1 does the same)
  -h, --help       show this help

While reviewing, for each item:
  [d] delete   [k] keep   [m] move to another drive   [l] list contents
  [o] open in file manager   [s] skip   [b] back   [j] jump to an item (j 4b)
  [t] show table   [q] finish reviewing   [?] help

Nothing changes while you review. At the end you see every action with its
path and size, and askclean acts only after you type yes (or "permanently"
with --permanent). Before each action it checks the item again. Your Keep
choices are remembered for next time; marks to delete or move never are.

Files, in the "askclean" folder inside your settings folder
(~/Library/Application Support on macOS, ~/.config on Linux and FreeBSD,
%APPDATA% on Windows):
  protected.txt   your protected list
  history.log     everything askclean did: time, action, path, size, result
  checklist.md    your last checklist, with notes for every item
  state.json      the items you chose to keep

Exit codes: 0 done, 1 error, 2 wrong command or option, 130 stopped (Ctrl+C).
`, "TRASH", trash)
}
