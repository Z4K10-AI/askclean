package ui

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Z4K10-AI/askclean/internal/core"
	"github.com/Z4K10-AI/askclean/internal/fsutil"
)

// histEntry is one line of history.log, read back.
type histEntry struct {
	when   time.Time
	action string
	path   string
	size   int64 // -1 = not known
	result string
}

// readHistory reads history.log, oldest first. Lines it cannot read are
// left out; a missing file gives nothing.
func (e *Env) readHistory() ([]histEntry, error) {
	if e.ConfigDir == "" {
		return nil, nil
	}
	data, err := os.ReadFile(filepath.Join(e.ConfigDir, historyFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []histEntry
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Split(line, "\t")
		if len(f) != 5 {
			continue
		}
		when, err := time.Parse(time.RFC3339, f[0])
		if err != nil {
			continue
		}
		size, err := strconv.ParseInt(f[3], 10, 64)
		if err != nil {
			size = -1
		}
		out = append(out, histEntry{when: when, action: f[1], path: f[2], size: size, result: f[4]})
	}
	return out, nil
}

// deleted reports whether a history action removed something from where it
// was (to the Trash or for good).
func deleted(action string) bool { return action == "trash" || action == "delete-permanently" }

// forecastText says how fast the disk filled up since the last review and
// when it will be full at that rate, or "" when there is nothing useful to
// say (no earlier review, less than a day ago, or it did not fill up by at
// least 1 GB).
func (e *Env) forecastText(prev sizeState, now fsutil.DiskSpace) string {
	when, _, ok := e.fullIn(prev, now)
	if !ok {
		return ""
	}
	return fmt.Sprintf("Since your last review %s, your disk filled up by %s. At that rate it will be full in %s.",
		ago(e.Now().Sub(prev.Disk.Time)), fsutil.Human(now.Used()-prev.Disk.Used), when)
}

// fullIn says when the disk will be full at the rate it filled up since the
// last review ("about 2 months"), and that rate in bytes a day; ok is false
// if that cannot be told.
func (e *Env) fullIn(prev sizeState, now fsutil.DiskSpace) (string, float64, bool) {
	if prev.Disk == nil {
		return "", 0, false
	}
	d := e.Now().Sub(prev.Disk.Time)
	grew := now.Used() - prev.Disk.Used
	if d < 24*time.Hour || grew < 1_000_000_000 {
		return "", 0, false
	}
	perDay := float64(grew) / (d.Hours() / 24)
	return inAbout(float64(now.Free) / perDay), perDay, true
}

// inAbout says "about 3 weeks" for a number of days.
func inAbout(days float64) string {
	switch {
	case days < 1:
		return "less than a day"
	case days < 14:
		n := int(days + 0.5)
		return fmt.Sprintf("about %d %s", n, plural(n, "day", "days"))
	case days < 60:
		n := int(days/7 + 0.5)
		return fmt.Sprintf("about %d weeks", n)
	case days < 730:
		n := int(days/30 + 0.5)
		return fmt.Sprintf("about %d months", n)
	}
	return "more than 2 years"
}

// showCameBack lists items that askclean deleted before and that are big
// again: they refill by themselves, so deleting them helps only for a while.
func (e *Env) showCameBack(hist []histEntry, items []core.Item) {
	// latest returns the newest deletion or put-back record about p.
	latest := func(p string) (histEntry, bool) {
		for i := len(hist) - 1; i >= 0; i-- {
			if h := hist[i]; (deleted(h.action) || h.action == "put-back") && fsutil.SamePath(h.path, p) {
				return h, true
			}
		}
		return histEntry{}, false
	}
	type back struct {
		it core.Item
		h  histEntry
	}
	var bs []back
	for _, it := range items {
		if it.Size < growthMin {
			continue
		}
		for _, p := range it.Paths {
			if h, ok := latest(p); ok && deleted(h.action) {
				bs = append(bs, back{it, h})
				break
			}
		}
	}
	if len(bs) == 0 {
		return
	}
	t := e.Term
	t.Blank()
	t.Line(t.bold("Came back after askclean deleted them:"))
	for _, b := range bs[:min(len(bs), growthShown)] {
		t.Line("  " + padLeft(fsutil.Human(b.it.Size), 9) + "  " + truncMiddle(b.it.Title, t.Width()-40) + t.dim("  (deleted "+ago(e.Now().Sub(b.h.when))+")"))
	}
	t.Para("  ", "These refill by themselves, so deleting them again frees the space only for a while.")
}

// cleanedText sums up what askclean has deleted in all its runs (to the
// Trash or for good), less what was put back, or "" if nothing.
func cleanedText(hist []histEntry) string {
	var total int64
	var since time.Time
	n := 0
	for _, h := range hist {
		switch {
		case deleted(h.action) && h.size > 0:
			total += h.size
			n++
			if since.IsZero() {
				since = h.when
			}
		case h.action == "put-back" && h.size > 0:
			total -= h.size
			n--
		}
	}
	if total <= 0 || n <= 0 {
		return ""
	}
	return fmt.Sprintf("In total askclean has cleaned up %s (%d %s) since %s.", fsutil.Human(total), n, plural(n, "thing", "things"), since.Local().Format("2 January 2006"))
}
