//go:build darwin

package trash

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// finderTrash is the Finder fallback. Tests replace it so they never reach
// the real Finder or the real Trash.
var finderTrash = finderDelete

func available() bool { return homeDir() != "" }

func moveToTrash(t target) (string, error) {
	h := homeDir()
	if h == "" {
		return "", errors.New("cannot find your home folder, so there is no Trash to use")
	}
	return macTrasher{home: h, uid: os.Getuid(), finder: finderTrash}.trash(t)
}

func howToEmpty() string {
	return "in Finder choose Finder > Empty Trash, or right-click the Trash in the Dock and choose Empty Trash"
}

// finderScript asks Finder to move one item to the Trash and prints where it
// went. The path arrives as a command-line argument (argv) and is never
// pasted into the script text, so no file name can change what the script
// does.
//
// The variable must not be a word Finder itself knows: inside the tell
// block "target" (or "item", "file", "name" ...) would mean Finder's own
// property, not the variable, and the script would fail every time.
// TestFinderScriptCompiles checks this with osacompile.
var finderScript = []string{
	`on run argv`,
	`set askcleanItem to (POSIX file (item 1 of argv)) as alias`,
	`tell application "Finder"`,
	`set trashed to delete askcleanItem`,
	`end tell`,
	`try`,
	`return POSIX path of (trashed as alias)`,
	`on error`,
	`return ""`,
	`end try`,
	`end run`,
}

// finderTimeout leaves time for macOS to ask "Terminal wants to control
// Finder" or for a password prompt.
const finderTimeout = 2 * time.Minute

// finderDelete moves path to the Trash through Finder (osascript). It is
// only used when a direct rename into the Trash is not possible.
func finderDelete(path string) (string, error) {
	// Coercing a path to an alias resolves symbolic links, so Finder would
	// trash a link's target. Check again right before handing it over.
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("finder is not used for symbolic links (it would trash the link's target)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), finderTimeout)
	defer cancel()
	args := make([]string, 0, 2*len(finderScript)+1)
	for _, line := range finderScript {
		args = append(args, "-e", line)
	}
	// The path is absolute, so it starts with "/" and can never be taken
	// for an osascript option.
	args = append(args, path)
	cmd := exec.CommandContext(ctx, "/usr/bin/osascript", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if strings.Contains(msg, "-1743") {
			msg += " (allow your terminal to control Finder in System Settings > Privacy & Security > Automation)"
		}
		if msg == "" {
			msg = err.Error()
		}
		if ctx.Err() != nil {
			msg = "Finder did not answer in time"
		}
		return "", fmt.Errorf("finder: %s", msg)
	}
	if _, err := os.Lstat(path); err == nil {
		return "", errors.New("finder reported success but the item is still there")
	}
	return strings.TrimSpace(stdout.String()), nil
}
