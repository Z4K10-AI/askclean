package scan

import (
	"cmp"
	"context"
	"os"
	"path/filepath"
	"slices"
	"sync"
)

// TypeTotal is how much space one kind of file takes.
type TypeTotal struct {
	Kind  string // "Videos", "Photos and images" ...
	Size  int64  // allocated bytes
	Files int64
}

// Kinds FileTypes sorts files into.
const (
	KindVideos    = "Videos"
	KindPhotos    = "Photos and images"
	KindMusic     = "Music and audio"
	KindDocuments = "Documents"
	KindArchives  = "Archives, disk images and installers"
	KindApps      = "Apps"
	KindOther     = "Everything else"
)

// documentExt are the documents people make and read. Plain text, Markdown
// and CSV files are left out: most of them come with code and packages.
var documentExt = map[string]bool{
	".pdf": true, ".doc": true, ".docx": true, ".xls": true, ".xlsx": true, ".ppt": true, ".pptx": true,
	".key": true, ".pages": true, ".numbers": true, ".rtf": true, ".odt": true,
	".ods": true, ".odp": true, ".epub": true,
}

var archiveExt = map[string]bool{
	".zip": true, ".rar": true, ".7z": true, ".tar": true, ".gz": true, ".tgz": true, ".bz2": true,
	".xz": true, ".zst": true, ".dmg": true, ".pkg": true, ".iso": true, ".exe": true, ".msi": true,
	".deb": true, ".rpm": true, ".appimage": true,
}

// kindOf sorts a file by its name; inApp says it is inside an app bundle.
func kindOf(name string, inApp bool) string {
	if inApp {
		return KindApps
	}
	switch mediaKindOf(name) {
	case mediaVideo:
		return KindVideos
	case mediaPhoto:
		return KindPhotos
	case mediaAudio:
		return KindMusic
	}
	ext := extOf(name)
	switch {
	case documentExt[ext]:
		return KindDocuments
	case archiveExt[ext]:
		return KindArchives
	}
	return KindOther
}

// FileTypes adds up the files under root by kind, biggest first. Like the
// rest of the scan it only reads, never follows symbolic links, stays on
// root's drive and counts a hard-linked file once. Unreadable folders are
// skipped.
func FileTypes(ctx context.Context, root string) ([]TypeTotal, error) {
	info, err := os.Lstat(root)
	if err != nil {
		return nil, err
	}
	tw := &typeWalk{ctx: ctx, totals: map[string]*TypeTotal{}, seen: map[fileKey]bool{}}
	tw.dev, tw.haveDev = deviceOf(info)
	ents, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var wg sync.WaitGroup
	sem := make(chan struct{}, unknownWorkers)
	for _, e := range ents {
		p := filepath.Join(root, e.Name())
		if !e.IsDir() {
			tw.file(p, e.Name(), false)
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			tw.dir(p, bundleKindOf(e.Name()) == bundleApp)
		}()
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := make([]TypeTotal, 0, len(tw.totals))
	for _, t := range tw.totals {
		out = append(out, *t)
	}
	slices.SortFunc(out, func(a, b TypeTotal) int { return cmp.Compare(b.Size, a.Size) })
	return out, nil
}

type typeWalk struct {
	ctx     context.Context
	dev     uint64
	haveDev bool

	mu     sync.Mutex
	totals map[string]*TypeTotal
	seen   map[fileKey]bool
}

func (tw *typeWalk) dir(path string, inApp bool) {
	if tw.ctx.Err() != nil {
		return
	}
	ents, err := os.ReadDir(path)
	if err != nil {
		return
	}
	for _, e := range ents {
		p := filepath.Join(path, e.Name())
		if e.IsDir() {
			if fi, err := e.Info(); err == nil && tw.haveDev {
				if d, ok := deviceOf(fi); ok && d != tw.dev {
					continue // another drive mounted here
				}
			}
			tw.dir(p, inApp || bundleKindOf(e.Name()) == bundleApp)
			continue
		}
		tw.file(p, e.Name(), inApp)
	}
}

func (tw *typeWalk) file(p, name string, inApp bool) {
	fi, err := os.Lstat(p)
	if err != nil || !fi.Mode().IsRegular() {
		return
	}
	tw.mu.Lock()
	defer tw.mu.Unlock()
	if k, ok := linkKey(fi); ok {
		if tw.seen[k] {
			return
		}
		tw.seen[k] = true
	}
	kind := kindOf(name, inApp)
	t := tw.totals[kind]
	if t == nil {
		t = &TypeTotal{Kind: kind}
		tw.totals[kind] = t
	}
	t.Size += allocatedOf(fi)
	t.Files++
}
