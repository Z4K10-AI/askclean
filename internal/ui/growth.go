package ui

import (
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/Z4K10-AI/askclean/internal/core"
	"github.com/Z4K10-AI/askclean/internal/fsutil"
)

// sizesFile remembers each item's size from the last review, so the next
// scan can show what grew.
const sizesFile = "sizes.json"

// growthMin is the least growth worth showing, and growthShown how many
// items are shown at most.
const (
	growthMin   = 100_000_000
	growthShown = 5
)

type sizeState struct {
	Version int              `json:"version"`
	Time    time.Time        `json:"time"`
	Sizes   map[string]int64 `json:"sizes"`          // Item.Key -> size in bytes
	Disk    *diskPoint       `json:"disk,omitempty"` // the disk at the end of that review
	Rate    float64          `json:"rate,omitempty"` // bytes per day the disk filled up before that review
}

// diskPoint is how full the disk was at a moment.
type diskPoint struct {
	Time time.Time `json:"time"`
	Used int64     `json:"used"`
}

// loadSizes reads the sizes the last review saved (ok false if there are
// none or the file is damaged: then there is just nothing to compare with).
func (e *Env) loadSizes() (sizeState, bool) {
	var st sizeState
	if e.ConfigDir == "" {
		return st, false
	}
	data, err := os.ReadFile(filepath.Join(e.ConfigDir, sizesFile))
	if err != nil || json.Unmarshal(data, &st) != nil || st.Time.IsZero() {
		return sizeState{}, false
	}
	return st, true
}

// saveSizes remembers the size of every item of known size, and how full
// the disk is (disk nil: not known).
func (e *Env) saveSizes(items []core.Item, disk *diskPoint, rate float64) error {
	st := sizeState{Version: 1, Time: e.Now(), Sizes: map[string]int64{}, Disk: disk, Rate: rate}
	for _, it := range items {
		if it.Key != "" && it.Size >= 0 {
			st.Sizes[it.Key] = it.Size
		}
	}
	return e.writeSizes(st)
}

// saveDiskAfter records how full the disk is after the review acted.
func (e *Env) saveDiskAfter() {
	st, ok := e.loadSizes()
	if !ok {
		return
	}
	if d, err := e.FreeSpace(e.Home); err == nil {
		st.Disk = &diskPoint{Time: e.Now(), Used: d.Used()}
		_ = e.writeSizes(st)
	}
}

func (e *Env) writeSizes(st sizeState) error {
	if e.ConfigDir == "" {
		return nil
	}
	if err := e.ensureConfigDir(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(e.ConfigDir, sizesFile), append(data, '\n'))
}

// showGrowth prints the items that grew the most since prev was saved.
func (e *Env) showGrowth(prev sizeState, items []core.Item) {
	type grown struct {
		it  core.Item
		by  int64
		was int64
	}
	var gs []grown
	for _, it := range items {
		was, ok := prev.Sizes[it.Key]
		if ok && it.Size >= 0 && it.Size-was >= growthMin {
			gs = append(gs, grown{it, it.Size - was, was})
		}
	}
	if len(gs) == 0 {
		return
	}
	slices.SortFunc(gs, func(a, b grown) int { return cmp.Compare(b.by, a.by) })
	t := e.Term
	t.Blank()
	t.Line(t.bold("Grew the most since your last review (" + ago(e.Now().Sub(prev.Time)) + "):"))
	for _, g := range gs[:min(len(gs), growthShown)] {
		size := padLeft("+"+fsutil.Human(g.by), 10)
		t.Line("  " + size + "  " + truncMiddle(g.it.Title, t.Width()-34) + t.dim(fmt.Sprintf("  (%s → %s)", fsutil.Human(g.was), fsutil.Human(g.it.Size))))
	}
}

// ago says how long ago d was, in plain words.
func ago(d time.Duration) string {
	switch {
	case d < time.Hour:
		return "less than an hour ago"
	case d < 24*time.Hour:
		h := int(d.Hours())
		return fmt.Sprintf("%d %s ago", h, plural(h, "hour", "hours"))
	}
	days := int(d.Hours() / 24)
	return fmt.Sprintf("%d %s ago", days, plural(days, "day", "days"))
}
