package scan

import (
	"bytes"
	"context"
	"os/exec"
	"time"

	"golang.org/x/sys/unix"
)

func appDirs() []string { return []string{"/Applications"} }

// appDates asks Spotlight when the app was last opened and when it was
// added (zero when Spotlight does not know).
func appDates(ctx context.Context, app string) (used, added time.Time) {
	out, err := exec.CommandContext(ctx, "/usr/bin/mdls", "-raw", "-name", "kMDItemLastUsedDate", "-name", "kMDItemDateAdded", app).Output()
	if err != nil {
		return
	}
	vals := bytes.Split(out, []byte{0})
	parse := func(i int) time.Time {
		if i >= len(vals) {
			return time.Time{}
		}
		t, err := time.Parse("2006-01-02 15:04:05 -0700", string(bytes.TrimSpace(vals[i])))
		if err != nil {
			return time.Time{} // "(null)"
		}
		return t
	}
	return parse(0), parse(1)
}

// systemApp reports apps that macOS protects (System Integrity Protection),
// such as Safari: they cannot be removed.
func systemApp(app string) bool {
	var st unix.Stat_t
	return unix.Lstat(app, &st) == nil && st.Flags&unix.SF_RESTRICTED != 0
}
