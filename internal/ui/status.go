package ui

import (
	"fmt"

	"github.com/Z4K10-AI/askclean/internal/fsutil"
)

// Status is `askclean status`: one line about the disk, meant for a
// terminal's startup file. When the disk is nearly full (90% or more, or
// less than 10 GB free) the line says so and suggests running askclean.
func Status(env *Env) error {
	d, err := env.FreeSpace(env.Home)
	if err != nil {
		return fmt.Errorf("cannot read the free space: %w", err)
	}
	pct := 0
	if d.Total > 0 {
		pct = int((d.Used()*100 + d.Total/2) / d.Total)
	}
	t := env.Term
	full := ""
	if last, ok := env.loadSizes(); ok {
		if when, _, ok := env.fullIn(last, d); ok {
			full = " At the current rate it will be full in " + when + "."
		} else if last.Rate > 0 {
			full = " At the current rate it will be full in " + inAbout(float64(d.Free)/last.Rate) + "."
		}
	}
	if pct >= 90 || d.Free < 10_000_000_000 {
		t.Say(t.yellow(fmt.Sprintf("askclean: your disk is %d%% full, only %s free.%s Run askclean to see what you can clean up.", pct, fsutil.Human(d.Free), full)))
		return nil
	}
	t.Say(fmt.Sprintf("askclean: your disk is %d%% full, %s free.%s", pct, fsutil.Human(d.Free), full))
	return nil
}
