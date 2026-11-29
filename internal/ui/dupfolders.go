package ui

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/Z4K10-AI/askclean/internal/fsutil"
)

// folderPair is two folders that are copies of each other: every file of
// at least the compared size in one has an identical copy in the other, and
// the other way round.
type folderPair struct {
	a, b  string
	files int
	bytes int64
}

func (p *folderPair) has(dir string) bool {
	return fsutil.SamePath(dir, p.a) || fsutil.SamePath(dir, p.b)
}

// folderCopies finds the folder pairs among the duplicate groups. Only files
// directly in a folder count, and only those of at least minSize (smaller
// ones were not compared).
func folderCopies(dgs []*dupGroup, minSize int64) []*folderPair {
	type key struct{ a, b string }
	matched := map[key]*folderPair{}
	var order []key
	for _, d := range dgs {
		if len(d.g.Paths) != 2 {
			continue // a third copy elsewhere: not a plain pair of folders
		}
		a, b := filepath.Dir(d.g.Paths[0]), filepath.Dir(d.g.Paths[1])
		if fsutil.SamePath(a, b) {
			continue
		}
		if a > b {
			a, b = b, a
		}
		k := key{a, b}
		p := matched[k]
		if p == nil {
			p = &folderPair{a: a, b: b}
			matched[k] = p
			order = append(order, k)
		}
		p.files++
		p.bytes += d.g.Size
	}
	var out []*folderPair
	for _, k := range order {
		p := matched[k]
		if p.files >= 2 && bigFiles(p.a, minSize) == p.files && bigFiles(p.b, minSize) == p.files {
			out = append(out, p)
		}
	}
	slices.SortFunc(out, func(x, y *folderPair) int { return cmp.Compare(y.bytes, x.bytes) })
	return out
}

// bigFiles counts the plain files of at least minSize directly in dir.
func bigFiles(dir string, minSize int64) int {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return -1
	}
	n := 0
	for _, e := range ents {
		if !e.Type().IsRegular() {
			continue
		}
		if fi, err := e.Info(); err == nil && fi.Size() >= minSize {
			n++
		}
	}
	return n
}

// pairOf returns the folder pair all of d's copies are in, if any.
func pairOf(d *dupGroup, pairs []*folderPair) *folderPair {
	if len(d.g.Paths) != 2 {
		return nil
	}
	for _, p := range pairs {
		a, b := filepath.Dir(d.g.Paths[0]), filepath.Dir(d.g.Paths[1])
		if p.has(a) && p.has(b) {
			return p
		}
	}
	return nil
}

// showFolderCopies lists the folder pairs before the groups.
func (e *Env) showFolderCopies(pairs []*folderPair, minSize int64) {
	if len(pairs) == 0 {
		return
	}
	t := e.Term
	t.Blank()
	t.Line(t.bold("Whole folders that are copies of each other:"))
	for _, p := range pairs {
		t.fullPath("  ", "", e.tilde(p.a))
		t.fullPath("  ", "and ", e.tilde(p.b))
		t.Line(t.dim(fmt.Sprintf("    the same %d files, %s", p.files, fsutil.Human(p.bytes))))
	}
	t.Para("", fmt.Sprintf("In a group from such a folder, [f] and a copy's number (for example f 1) keeps every file in that copy's folder and marks all their copies in the other folder to be deleted, in one step. Only files of %s or more were compared, so the folders themselves stay.", fsutil.Human(minSize)))
}

// keepFolder marks, for every group whose two copies are in p's folders,
// the copy in keepDir to be kept and the other to be deleted. It returns
// how many groups it marked.
func (e *Env) keepFolder(dgs []*dupGroup, p *folderPair, keepDir string, prot Protector) int {
	n := 0
	for _, d := range dgs {
		if pairOf(d, []*folderPair{p}) == nil {
			continue
		}
		for i, path := range d.g.Paths {
			if fsutil.SamePath(filepath.Dir(path), keepDir) {
				if e.markKeepCopy(d, i, prot) {
					n++
				}
				break
			}
		}
	}
	return n
}
