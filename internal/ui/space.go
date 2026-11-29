package ui

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/Z4K10-AI/askclean/internal/fsutil"
	"github.com/Z4K10-AI/askclean/internal/scan"
)

// SpaceArea is a place outside the home folder that `askclean scan`
// measures to show where the disk's used space goes.
type SpaceArea struct {
	Label string
	Path  string
}

// spaceAreas lists, for an operating system, the big places outside the
// home folder that a person can read: installed apps and programs and their
// shared data. getenv reads environment variables (Windows names its
// folders there).
func spaceAreas(goos string, getenv func(string) string) []SpaceArea {
	switch goos {
	case "darwin":
		return []SpaceArea{
			{"Apps", "/Applications"},
			{"Apps' shared data and settings", "/Library"},
			{"System caches, logs and databases", "/private/var"},
			{"Homebrew", "/opt/homebrew"},
			{"Other installed programs", "/usr/local"},
		}
	case "windows":
		return []SpaceArea{
			{"Programs", getenv("ProgramFiles")},
			{"Programs (32-bit)", getenv("ProgramFiles(x86)")},
			{"Programs' shared data", getenv("ProgramData")},
		}
	case "linux":
		return []SpaceArea{
			{"Installed programs", "/usr"},
			{"Extra programs", "/opt"},
			{"System data, logs and caches", "/var"},
		}
	}
	return []SpaceArea{
		{"Installed programs", "/usr/local"},
		{"System data, logs and caches", "/var"},
	}
}

// restLabel names what is left of the used space once the home folder and
// the areas are counted, and what that holds.
func restLabel(goos string) (name, holds string) {
	switch goos {
	case "darwin":
		return "macOS itself and system data", "virtual memory, Time Machine snapshots, other accounts and volumes"
	case "windows":
		return "Windows itself and system files", "page file, hibernation file, restore points, other accounts"
	}
	return "The system and everything else", "swap, other accounts, files only an administrator can read"
}

type spaceResult struct {
	area SpaceArea
	size fsutil.SizeInfo
	err  error
}

// spaceJob measures the areas in the background (read-only).
type spaceJob struct {
	wg      sync.WaitGroup
	cancel  context.CancelFunc
	results []spaceResult
}

// startSpace starts measuring the areas that are folders on the same disk
// as the home folder, neither inside it nor holding it.
func (e *Env) startSpace(ctx context.Context) *spaceJob {
	ctx, cancel := context.WithCancel(ctx)
	j := &spaceJob{cancel: cancel}
	var areas []SpaceArea
	if e.SpaceAreas != nil {
		areas = e.SpaceAreas()
	}
	for _, a := range areas {
		if a.Path == "" || fsutil.IsWithin(a.Path, e.Home) || fsutil.IsWithin(e.Home, a.Path) {
			continue
		}
		if fi, err := os.Lstat(a.Path); err != nil || !fi.IsDir() {
			continue
		}
		if same, err := e.SameVolume(e.Home, a.Path); err != nil || !same {
			continue
		}
		j.results = append(j.results, spaceResult{area: a})
	}
	for i := range j.results {
		j.wg.Add(1)
		go func() {
			defer j.wg.Done()
			r := &j.results[i]
			r.size, r.err = e.Scan.DirSize(ctx, r.area.Path, fsutil.SizeOptions{OneFileSystem: true})
		}()
	}
	return j
}

// showSpace waits for the measuring and prints where the used space goes
// (home is the home folder's size). It returns ctx.Err() if Ctrl+C was
// pressed meanwhile.
func (e *Env) showSpace(ctx context.Context, used int64, home fsutil.SizeInfo, j *spaceJob) error {
	results := j.wait()
	if err := ctx.Err(); err != nil {
		return err
	}
	var parts []fsutil.VolumePart
	if e.VolumeParts != nil {
		parts, _ = e.VolumeParts(ctx, e.Home) // without them the rest is one line
	}
	e.Term.Blank()
	e.printSpace(used, home, results, parts)
	return nil
}

// sumSizes adds up the sizes of entries (a folder's children add up to it).
func sumSizes(ents []scan.Entry) fsutil.SizeInfo {
	var s fsutil.SizeInfo
	for _, en := range ents {
		s.Allocated += en.Size.Allocated
		s.Errors += en.Size.Errors
	}
	return s
}

func (j *spaceJob) wait() []spaceResult {
	j.wg.Wait()
	return j.results
}

func (j *spaceJob) stop() {
	j.cancel()
	j.wg.Wait()
}

// volumeLabel names an APFS volume that shares the disk with the home folder.
func volumeLabel(p fsutil.VolumePart) string {
	switch p.Role {
	case "System":
		return "macOS itself (its sealed system volume)"
	case "Preboot":
		return "macOS startup files and staged updates (Preboot)"
	case "Recovery":
		return "macOS Recovery"
	case "VM":
		return "Virtual memory and the sleep image (VM)"
	case "Update":
		return "macOS update data (Update)"
	case "":
		return `The volume "` + p.Name + `"`
	}
	return p.Name + " (" + p.Role + " volume)"
}

// printSpace shows where the used space of the disk goes: the home folder
// (measured as home), each measured area, the other volumes sharing the
// disk (parts, on macOS), and the rest.
func (e *Env) printSpace(used int64, home fsutil.SizeInfo, results []spaceResult, parts []fsutil.VolumePart) {
	t := e.Term
	t.Line(t.bold("Where the " + fsutil.Human(used) + " used on this disk goes:"))
	partial := false
	row := func(size fsutil.SizeInfo, label string) {
		s := fsutil.Human(size.Allocated)
		if size.Errors > 0 {
			s += "+"
			partial = true
		}
		t.Line("  " + padLeft(s, 9) + "  " + truncMiddle(label, t.Width()-13))
	}
	rest := used
	row(home, "Your home folder ("+e.tilde(e.Home)+")")
	rest -= home.Allocated
	for _, r := range results {
		if r.err != nil || r.size.Allocated == 0 && r.size.Errors == 0 {
			continue
		}
		row(r.size, r.area.Label+" ("+r.area.Path+")")
		rest -= r.size.Allocated
	}
	for _, p := range parts {
		if p.Holds || p.Used < 50_000_000 {
			continue // the home folder's own volume is what the rows above split up
		}
		row(fsutil.SizeInfo{Allocated: p.Used}, volumeLabel(p))
		rest -= p.Used
	}
	name, holds := restLabel(e.GOOS)
	if len(parts) > 0 {
		name = "Other data that askclean could not read"
		holds = "system files only an administrator can read, other accounts"
		if home.Errors > 0 {
			holds = "folders macOS keeps private unless your terminal has Full Disk Access, " + holds
		}
	}
	row(fsutil.SizeInfo{Allocated: max(rest, 0)}, name)
	t.Para(strings.Repeat(" ", 13), "("+holds+")")
	if partial {
		t.Para("", "+ askclean could not read some parts of these, so they are at least this big.")
	}
}

// typesJob adds up a folder's files by kind in the background (read-only).
type typesJob struct {
	wg     sync.WaitGroup
	cancel context.CancelFunc
	totals []scan.TypeTotal
	err    error
}

func (e *Env) startTypes(ctx context.Context, root string) *typesJob {
	ctx, cancel := context.WithCancel(ctx)
	j := &typesJob{cancel: cancel}
	if e.Scan.Types == nil {
		return j
	}
	j.wg.Add(1)
	go func() {
		defer j.wg.Done()
		j.totals, j.err = e.Scan.Types(ctx, root)
	}()
	return j
}

func (j *typesJob) stop() {
	j.cancel()
	j.wg.Wait()
}

// showTypes waits for the job and prints what kinds of files fill root. It
// returns ctx.Err() if Ctrl+C was pressed meanwhile.
func (e *Env) showTypes(ctx context.Context, root string, j *typesJob) error {
	j.wg.Wait()
	if err := ctx.Err(); err != nil {
		return err
	}
	if j.err != nil || len(j.totals) == 0 {
		return nil
	}
	t := e.Term
	t.Blank()
	t.Line(t.bold("What kind of files fill " + truncMiddle(e.tilde(root), t.Width()-30) + ":"))
	for _, tt := range j.totals {
		if tt.Size <= 0 {
			continue
		}
		label := tt.Kind
		if tt.Kind == scan.KindOther {
			label += " (app data, caches, code and other files)"
		}
		files := fmt.Sprintf("  (%d %s)", tt.Files, plural(int(tt.Files), "file", "files"))
		t.Line("  " + padLeft(fsutil.Human(tt.Size), 9) + "  " + truncMiddle(label, t.Width()-30) + t.dim(files))
	}
	return nil
}
