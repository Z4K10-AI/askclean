package scan

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Z4K10-AI/askclean/internal/core"
	"github.com/Z4K10-AI/askclean/internal/fsutil"
)

// DefaultUnknownMinSize is the threshold Unknown uses when it is given
// minSize <= 0: 1 GB, the same as askclean's --min-size default for unknown
// items.
const DefaultUnknownMinSize int64 = 1_000_000_000

const (
	// maxDrillDepth: Unknown never reports anything more than this many
	// levels below a root.
	maxDrillDepth = 6
	// dominantPercent: a sub-folder holding at least this share of its
	// parent's unexplained size is looked into instead of reporting the
	// parent.
	dominantPercent = 70
	// mediaPercent: a folder whose bytes are at least this share photos,
	// videos or music is treated as the person's own media.
	mediaPercent = 60
	// unknownWorkers bounds how many folders Unknown reads at once.
	unknownWorkers = 8
	// maxTitle is the longest Item.Title Unknown makes before shortening.
	maxTitle = 48
)

// Texts shown to the person. They are full sentences, like the rules' texts,
// because they are shown after "Suggestion: review." and in checklist.md.
const (
	reasonUnknown     = "askclean does not know what this is, so look inside it before you decide."
	reasonUnknownFile = "askclean does not know what this file is, so check what it is before you decide."
	reasonMedia       = "If these are your own photos, videos or music, they cannot be downloaded again. Moving them keeps them and still frees the space."
	reasonMediaFile   = "If it is your own %s, it cannot be downloaded again. Moving it keeps it and still frees the space."
	reasonDiskImage   = "Disk images are often virtual machine disks or installers. Keep it if you still use it; delete it if you do not."
	reasonVM          = "A virtual machine can hold work you cannot get back. Delete it only if you no longer need it, or move it to another drive."
	reasonApp         = "askclean has no rule for this app. If you no longer use it, remove it; you can install it again later."
	reasonAppData     = "Apps keep their own data here, so deleting or moving it directly can lose things you cannot get back or break the app. To free space, remove things from inside the app, or uninstall the app if you no longer use it."
	reasonRepo        = "Delete it only if the project is also stored somewhere else (for example pushed to a server) or you no longer need it."
	reasonVCSData     = "Deleting a repository's history is almost never the right way to free space. Keep it, and make it smaller with the version-control tool instead."
	reasonDatabase    = "Remove databases you no longer need with the database's own tools rather than by deleting its files."
	adviceFolder      = "Look at what is inside before you decide. In the review, [l] lists the biggest things in it and [o] opens it in your file manager."
	adviceFile        = "Check what the file is before you decide. In the review, [o] shows it in your file manager."
	adviceAppData     = "If you already uninstalled the app this belongs to, its leftover data can usually be deleted. In the review, [l] lists the biggest things in it and [o] opens it in your file manager."
	adviceAppDataFile = "If you already uninstalled the app this belongs to, it can usually be deleted. In the review, [o] shows it in your file manager."
	adviceGitRepo     = "`git status` and `git log --branches --not --remotes` show work that exists only here. If the history is what makes it big, `git gc` and `git lfs prune` free space without deleting the project."
	adviceGitData     = "In the project folder, `git gc` packs the history more tightly and `git lfs prune` removes old Git LFS files that are no longer needed; both keep everything you still use."
	adviceDatabase    = "Use the database's own tools to delete databases you no longer need (for example DROP DATABASE), or uninstall the database server if you no longer use it."
	effectFolder      = "Everything inside it is deleted. askclean cannot tell whether you or an app still need it."
	effectFile        = "The file is deleted. askclean cannot tell whether you or an app still need it."
	effectMedia       = "The photos, videos or music in it are gone unless you have another copy."
	effectMediaFile   = "It is gone unless you have another copy."
	effectDiskImage   = "The disk image is deleted. A virtual machine that uses it stops working; an installer can usually be downloaded again."
	effectVM          = "The virtual machine and everything saved inside it are deleted."
	effectApp         = "The app is removed. Its settings and data may be stored elsewhere and stay behind."
	effectAppData     = "The app loses what it kept here, which can include your own messages, notes, passwords or settings, and it may stop working properly."
	effectRepo        = "The project's files and its whole history are deleted. Changes that were never copied to a server (commits, branches, stashes) are lost for good."
	effectVCSData     = "The project's whole history is lost, including every change, branch and stash that was never copied to a server."
	effectDatabase    = "Every database stored in it is deleted, and the database server stops working."
	knownInsideNote   = " Some things inside it are listed separately by askclean and are not counted in this size."
)

// Unknown finds big folders and files under roots that none of the known
// items explain, so the person can look at them. roots defaults to the home
// folder; minSize <= 0 means DefaultUnknownMinSize. progress, if not nil,
// receives short messages such as "measuring ~/Library" (never from two
// goroutines at once).
//
// How it decides what to report, for each root:
//
//  1. Every folder is measured with the paths of the known items left out.
//     This is the same as subtracting the known items' sizes, but exact even
//     for items with several paths, and it skips walking them.
//  2. A child whose remaining ("unexplained") size is at least minSize is
//     drilled into: if one sub-folder holds at least 70% of the unexplained
//     size, Unknown looks inside that sub-folder instead (at most 6 levels
//     below the root), together with any other child that is itself at
//     least minSize. Otherwise the folder is reported as one item.
//  3. A file of at least minSize met on the way is reported on its own.
//
// It never reports a path that is, is inside, or holds only known items, so
// nothing is counted twice. A reported folder may still contain known items;
// its Size then covers only the rest, and its What says so. It never reports
// a root, the home folder, a volume root, a standard folder such as
// ~/Documents or ~/Library, or a cloud service's synced folder itself such
// as ~/Dropbox (it reports the big things inside them instead),
// and it treats app bundles and libraries (.app, .photoslibrary, VM bundles
// and so on) as single things, never splitting them.
//
// It also never splits a version-control repository (a folder holding .git,
// .hg, .svn or .bzr) or a database server's data folder: such a folder is
// reported as one item, with texts that say what deleting it loses.
//
// Folders that are mostly photos, videos or music become CatMedia items with
// RecMove; disk image files (.dmg, .iso, .vmdk ...) become CatVM items.
// Everything else is CatLarge with RecReview. Where the item lives can
// change that:
//
//   - Inside a cloud-synced folder (Dropbox, OneDrive, Google Drive, iCloud
//     Drive, ~/Library/CloudStorage ...): deleting or moving it also removes
//     it from the cloud and every linked device, so the item is AdviceOnly
//     and its advice explains the service's "online-only" option. Its Title
//     starts with the service's name.
//   - Inside the data folder of Messages, Mail, Notes, Contacts, Outlook,
//     Thunderbird or Evolution: AdviceOnly, with advice on cleaning up
//     inside the app.
//   - Inside an app's own data folder (~/Library/..., AppData\..., ~/.local/
//     share/..., ~/.config/..., ~/.var/app/..., ~/snap/..., or any hidden
//     folder in the home folder): RecKeep, never RecMove, with texts that say
//     it is that app's data.
//
// Item.Size is the unexplained allocated size. Results are sorted biggest
// first.
//
// A root that cannot be read, is not a folder, or is a symbolic link is
// skipped with a progress message; Unknown returns an error only if no root
// could be scanned, or ctx.Err() if it was cancelled.
func Unknown(ctx context.Context, roots []string, known []core.Item, minSize int64, progress func(string)) ([]core.Item, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	personalMin := minSize // a size given explicitly applies everywhere
	if minSize <= 0 {
		minSize = DefaultUnknownMinSize
		personalMin = min(personalMinSize, minSize)
	}
	say := syncProgress(progress)
	home := homeDir()
	if len(roots) == 0 {
		if home == "" {
			return nil, errors.New("scan: cannot find the home folder to look in")
		}
		roots = []string{home}
	}
	kn := newKnownSet(known)
	all := absRoots(roots)
	if len(all) == 0 {
		return nil, errors.New("scan: no folders to look in")
	}
	g := newGuard(all, home) // every root given is never offered, even one folded into another
	roots = dedupeRoots(all)
	personal := personalFolders(home)
	sh := &shared{
		ctx:         ctx,
		minSize:     minSize,
		personalMin: personalMin,
		personal:    personal,
		known:       kn,
		home:        home,
		say:         say,
		sem:         make(chan struct{}, unknownWorkers-1),
		seen:        map[fileKey]struct{}{},
	}

	var items []core.Item
	var firstErr error
	scanned := 0
	for _, root := range roots {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if kn.covers(root) {
			scanned++ // all of it is already explained
			continue
		}
		info, err := os.Lstat(root)
		switch {
		case err != nil:
		case info.Mode()&fs.ModeSymlink != 0:
			err = errSymlinkRoot(root)
		case !info.IsDir():
			err = fmt.Errorf("%s is not a folder", root)
		}
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			reason := err
			var pe *fs.PathError
			if errors.As(err, &pe) {
				reason = pe.Err // the path is already in the message
			}
			say("skipping " + display(root, home) + ": " + reason.Error())
			continue
		}
		scanned++
		say("looking for large things askclean has no rule for in " + display(root, home))
		w := &walk{shared: sh}
		w.rootDev, w.haveDev = deviceOf(info)
		tree := w.dir(root, info, 0, kn.mayContain(root))
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		d := &decider{root: root, home: home, minSize: minSize, personalMin: personalMin, personal: personal, guard: g, known: kn}
		d.consider(tree, 0)
		items = append(items, d.items...)
	}
	if scanned == 0 && firstErr != nil {
		return nil, firstErr
	}
	return finishItems(items), nil
}

// node is a measured file or folder. Sizes leave out known items.
type node struct {
	path     string
	isDir    bool
	bundle   bundleKind
	size     fsutil.SizeInfo
	media    int64  // allocated bytes of photo, video and music files
	known    int    // known item paths found inside (not counted in size)
	vcs      string // version-control tool whose data is directly inside ("Git"), or ""
	db       string // database server whose data folder this is ("PostgreSQL"), or ""
	newest   int64  // newest modification time (Unix nanoseconds) of it or anything inside
	children []*node
}

// shared is the state every walk of one Unknown call uses.
type shared struct {
	ctx         context.Context
	minSize     int64
	personalMin int64    // minSize at, inside or above a personal folder
	personal    []string // the personal folders (see personalFolders)
	known       *knownSet
	home        string
	say         func(string)
	sem         chan struct{} // free slots for extra goroutines

	mu   sync.Mutex
	seen map[fileKey]struct{} // hard-linked files already counted
}

// firstLink reports whether this is the first time the hard-linked file k
// is met, and remembers it.
func (s *shared) firstLink(k fileKey) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.seen[k]; ok {
		return false
	}
	s.seen[k] = struct{}{}
	return true
}

// walk measures one root.
type walk struct {
	*shared
	rootDev uint64
	haveDev bool
}

// dir measures the folder at path (depth levels below the root). check says
// whether known paths may lie below it. The returned node keeps only the
// children that could be reported (at least minSize, not too deep).
func (w *walk) dir(path string, info fs.FileInfo, depth int, check bool) *node {
	n := &node{path: path, isDir: true, bundle: bundleKindOf(filepath.Base(path))}
	n.size.Dirs = 1
	n.size.Allocated = allocatedOf(info)
	n.newest = info.ModTime().UnixNano()
	if w.ctx.Err() != nil {
		return n
	}
	if depth == 1 {
		w.say("measuring " + display(path, w.home))
	}
	keepChildren := depth+1 <= maxDrillDepth
	childMin := w.minSize
	if nearPersonal(path, w.personal) {
		childMin = w.personalMin
	}

	ents, err := os.ReadDir(path)
	if err != nil {
		n.size.Errors++ // keep whatever was read before the error
	}
	type sub struct {
		path  string
		info  fs.FileInfo
		check bool
	}
	var subs []sub
	for i, e := range ents {
		if i%ctxCheckEvery == 0 && w.ctx.Err() != nil {
			return n
		}
		if tool := vcsOf(e.Name()); tool != "" && n.vcs == "" {
			n.vcs = tool
		}
		if db, ok := dbMarkers[e.Name()]; ok && n.db == "" {
			n.db = db
		}
		p := filepath.Join(path, e.Name())
		childCheck := false
		if check {
			if w.known.isKnown(p) {
				n.known++
				continue
			}
			childCheck = w.known.mayContain(p)
		}
		t := e.Type()
		if !e.IsDir() && !t.IsRegular() && t&fs.ModeSymlink == 0 {
			continue // devices, sockets, pipes, cloud placeholders: no disk use to count
		}
		fi, err := e.Info()
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				n.size.Errors++
			}
			continue
		}
		m := fi.Mode()
		switch {
		case m.IsDir():
			if w.haveDev {
				if dev, ok := deviceOf(fi); ok && dev != w.rootDev {
					continue // another filesystem mounted here
				}
			}
			subs = append(subs, sub{p, fi, childCheck})
		case m&fs.ModeSymlink != 0:
			n.size.Allocated += allocatedOf(fi) // the link itself, never its target
		case m.IsRegular():
			if k, ok := linkKey(fi); ok && !w.firstLink(k) {
				continue
			}
			alloc := allocatedOf(fi)
			mod := fi.ModTime().UnixNano()
			n.newest = max(n.newest, mod)
			n.size.Files++
			n.size.Apparent += fi.Size()
			n.size.Allocated += alloc
			var media int64
			if mediaKindOf(e.Name()) != notMedia {
				media = alloc
				n.media += alloc
			}
			if keepChildren && alloc >= childMin {
				n.children = append(n.children, &node{
					path:   p,
					size:   fsutil.SizeInfo{Allocated: alloc, Apparent: fi.Size(), Files: 1},
					media:  media,
					newest: mod,
				})
			}
		}
	}

	results := make([]*node, len(subs))
	var wg sync.WaitGroup
	for i, s := range subs {
		select {
		case w.sem <- struct{}{}:
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer func() { <-w.sem }()
				results[i] = w.dir(s.path, s.info, depth+1, s.check)
			}()
		default:
			results[i] = w.dir(s.path, s.info, depth+1, s.check)
		}
	}
	wg.Wait()

	for _, c := range results {
		n.size.Allocated += c.size.Allocated
		n.size.Apparent += c.size.Apparent
		n.size.Files += c.size.Files
		n.size.Dirs += c.size.Dirs
		n.size.Errors += c.size.Errors
		n.media += c.media
		n.known += c.known
		n.newest = max(n.newest, c.newest)
		if keepChildren && c.size.Allocated >= childMin {
			n.children = append(n.children, c)
		}
	}
	slices.SortFunc(n.children, func(a, b *node) int {
		if c := cmp.Compare(b.size.Allocated, a.size.Allocated); c != 0 {
			return c
		}
		return strings.Compare(a.path, b.path)
	})
	return n
}

// decider turns a measured tree into items.
type decider struct {
	root        string
	home        string
	minSize     int64
	personalMin int64
	personal    []string
	guard       *guard
	known       *knownSet
	items       []core.Item
}

// consider decides about n, which sits depth levels below the root.
func (d *decider) consider(n *node, depth int) {
	limit := d.minSize
	if nearPersonal(n.path, d.personal) {
		limit = d.personalMin
	}
	if n.size.Allocated < limit {
		return
	}
	if !n.isDir {
		d.emit(n)
		return
	}
	if d.guard.protects(n.path) {
		// Never offered as a whole: look at what is inside instead.
		for _, c := range n.children {
			d.consider(c, depth+1)
		}
		return
	}
	// Bundles, repositories and database folders are one thing each: never
	// split them, or a piece of their insides would be offered on its own.
	if n.bundle == notBundle && n.vcs == "" && n.db == "" && depth < maxDrillDepth && len(n.children) > 0 {
		dom := n.children[0] // children are sorted biggest first
		if dom.isDir && dom.size.Allocated*100 >= n.size.Allocated*dominantPercent {
			for _, c := range n.children {
				d.consider(c, depth+1)
			}
			return
		}
	}
	d.emit(n)
}

func (d *decider) emit(n *node) {
	// Both checks are guaranteed by how the tree is built; they are repeated
	// here so a future change cannot make Unknown offer a protected folder or
	// count a known item twice.
	if d.guard.protects(n.path) || d.known.covers(n.path) {
		return
	}
	d.items = append(d.items, d.item(n))
}

// item builds the checklist row for n. What n is (a bundle, a repository,
// media ...) sets the texts first; where it lives (a cloud-synced folder, an
// app's data) can then override them, because that changes what deleting or
// moving it means.
func (d *decider) item(n *node) core.Item {
	it := core.Item{
		Key:         "large|" + n.path,
		Title:       titleFor(n.path, d.root),
		Paths:       []string{n.path},
		Size:        n.size.Allocated,
		Files:       n.size.Files,
		Category:    core.CatLarge,
		Risk:        core.RiskCareful,
		Regenerates: core.RegenUnknown,
		Recommend:   core.RecReview,
	}
	name := filepath.Base(n.path)
	media := n.size.Allocated > 0 && n.media*100 >= n.size.Allocated*mediaPercent
	if n.isDir {
		describeFolder(&it, n, name, media)
	} else {
		describeFile(&it, name, media)
	}
	d.describePlace(&it, n, media)
	d.describePersonal(&it, n)
	if n.isDir && n.known > 0 {
		it.What += knownInsideNote
	}
	return it
}

// describeFolder sets the texts for a folder from what it is.
func describeFolder(it *core.Item, n *node, name string, media bool) {
	it.Advice = adviceFolder
	switch {
	case n.bundle == bundleVM:
		it.Category = core.CatVM
		it.What = fmt.Sprintf("A virtual machine or disk image (%s): a whole computer's disk kept as one package.", extOf(name))
		it.Effect = effectVM
		it.Reason = reasonVM
	case n.bundle == bundleApp:
		it.Category = core.CatApp
		it.What = fmt.Sprintf("An application (%s) that askclean has no rule for.", name)
		it.Effect = effectApp
		it.Reason = reasonApp
	case n.bundle == bundleVCS && n.vcs == "": // a folder "x.git" holding .git is a working repository
		tool := vcsOf(extOf(name))
		if vcsOf(name) != "" {
			it.What = fmt.Sprintf("The version history of a %s repository (its %s folder).", tool, name)
		} else {
			it.What = fmt.Sprintf("A %s repository without a working folder (a bare repository): only its version history.", tool)
		}
		it.Effect = effectVCSData
		it.Reason = reasonVCSData
		it.Recommend = core.RecKeep
		it.Advice = vcsAdvice(tool, adviceGitData)
	case n.vcs != "":
		it.What = fmt.Sprintf("A %s repository: a project folder together with its whole version history.", n.vcs)
		it.Effect = effectRepo
		it.Reason = reasonRepo
		it.Advice = vcsAdvice(n.vcs, adviceGitRepo)
		if last := time.Unix(0, n.newest); n.newest > 0 && now().Sub(last) > staleAfter {
			it.Recommend = core.RecMove
			it.Reason = fmt.Sprintf("Nothing in this project has changed since %s. If you are done with it, move it to another drive: that keeps it and frees the space. Delete it only if it is also stored somewhere else.", last.Format("January 2006"))
		}
	case n.db != "":
		it.What = fmt.Sprintf("The data folder of a %s database server.", n.db)
		it.Effect = effectDatabase
		it.Reason = reasonDatabase
		it.Recommend = core.RecKeep
		it.Advice = adviceDatabase
	case media:
		it.Category = core.CatMedia
		it.Recommend = core.RecMove
		it.What = fmt.Sprintf("A large folder that is mostly photos, videos or music (%d%% of its size).", percent(n.media, n.size.Allocated))
		it.Effect = effectMedia
		it.Reason = reasonMedia
	default:
		it.What = "A large folder that askclean has no rule for."
		it.Effect = effectFolder
		it.Reason = reasonUnknown
	}
}

// vcsAdvice is gitAdvice for Git, and a general hint for the other tools.
func vcsAdvice(tool, gitAdvice string) string {
	if tool == "Git" {
		return gitAdvice
	}
	return "Use " + tool + "'s own commands to check that nothing exists only here, and to clean it up."
}

// describeFile sets the texts for a single file from what it is.
func describeFile(it *core.Item, name string, media bool) {
	it.Advice = adviceFile
	switch {
	case isDiskImage(name):
		it.Category = core.CatVM
		it.What = fmt.Sprintf("A disk image (%s file): a whole disk packed into one file, used by virtual machines and installers.", extOf(name))
		it.Effect = effectDiskImage
		it.Reason = reasonDiskImage
	case media:
		it.Category = core.CatMedia
		it.Recommend = core.RecMove
		what, word := mediaFileText(name)
		it.What = what
		it.Effect = effectMediaFile
		it.Reason = fmt.Sprintf(reasonMediaFile, word)
	default:
		it.What = "A large file that askclean has no rule for."
		it.Effect = effectFile
		it.Reason = reasonUnknownFile
	}
}

// mediaFileText returns the What text for a media file and the word for what
// it holds ("video").
func mediaFileText(name string) (what, word string) {
	switch mediaKindOf(name) {
	case mediaVideo:
		return "A large video file.", "video"
	case mediaAudio:
		return "A large audio file.", "music or recording"
	}
	return "A large photo or image file.", "photo or image"
}

// describePlace overrides the texts when where n lives matters more than
// what it is.
func (d *decider) describePlace(it *core.Item, n *node, media bool) {
	if sp, ok := syncPlaceOf(n.path, d.home, d.root); ok {
		// Deleting or moving anything here deletes it from the cloud and
		// from every device (and every person) it is synced with.
		svc := sp.service
		it.Title = svc + ": " + titleFor(n.path, sp.root)
		if len(it.Title) > maxTitle {
			it.Title = svc + ": " + filepath.Base(n.path)
		}
		it.What += fmt.Sprintf(" It is inside your %s folder, so %s keeps it in sync with the copy online.", svc, svc)
		it.Effect = svc + " also deletes it online and on every other device linked to your account, and for everyone you share it with. Moving it to another drive does the same."
		it.Reason = fmt.Sprintf("It is synced with %s. To free space on this computer and keep it, make it online-only instead of deleting or moving it.", svc)
		it.Advice = syncAdvice(svc)
		it.Recommend = core.RecAdvice
		it.AdviceOnly = true
		return
	}
	if cs, exact, ok := criticalStoreOf(n.path, d.home); ok {
		if exact {
			it.What = fmt.Sprintf("%s keeps %s here.", cs.app, cs.holds)
		} else {
			it.What = fmt.Sprintf("Part of the folder where %s keeps %s.", cs.app, cs.holds)
		}
		it.Category = core.CatLarge
		it.Effect = fmt.Sprintf("%s loses %s on this computer, and it may stop working properly.", cs.app, cs.holds)
		it.Reason = fmt.Sprintf("Deleting these files directly can lose %s, so askclean leaves this to %s.", cs.holds, cs.app)
		it.Advice = cs.advice
		it.Regenerates = core.RegenNo
		it.Recommend = core.RecAdvice
		it.AdviceOnly = true
		return
	}
	if n.bundle == bundleVM || n.bundle == bundleApp || n.bundle == bundleVCS || n.db != "" ||
		(!n.isDir && isDiskImage(filepath.Base(n.path))) {
		return // their own texts already say what deleting them means
	}
	ap, ok := appPlaceOf(n.path, d.home)
	if !ok {
		return
	}
	loc := fmt.Sprintf(`the folder "%s" in %s, where apps keep their own data`, ap.owner, ap.area)
	if ap.hidden {
		loc = fmt.Sprintf("the hidden folder %s, where an app or tool keeps its own data", display(filepath.Join(d.home, ap.owner), d.home))
	}
	switch {
	case ap.exact && n.isDir:
		it.What = "This is " + loc + "."
	case ap.exact && ap.hidden:
		it.What = "A hidden file in your home folder, which an app or tool uses for its own data."
	case ap.exact:
		it.What = fmt.Sprintf("A file in %s, where apps keep their own data.", ap.area)
	case n.isDir:
		it.What = "Part of " + loc + "."
	default:
		it.What = "A file in " + loc + "."
	}
	if media && n.isDir {
		it.What += fmt.Sprintf(" Most of it (%d%%) is photos, videos or music that the app keeps for itself.", percent(n.media, n.size.Allocated))
	}
	if ap.named {
		label := appLabel(ap.owner)
		if ap.exact {
			it.Title = label + " (app data)"
		} else if it.Title = label + ": " + titleFor(n.path, ap.dir); len(it.Title) > maxTitle {
			it.Title = label + ": " + filepath.Base(n.path)
		}
	}
	it.Category = core.CatLarge
	it.Effect = effectAppData
	it.Reason = reasonAppData
	it.Recommend = core.RecKeep
	it.Advice = adviceAppData
	if !n.isDir {
		it.Advice = adviceAppDataFile
	}
}

func percent(part, whole int64) int {
	if whole <= 0 {
		return 0
	}
	return int(part * 100 / whole)
}

// titleFor makes a short label: the path relative to the root, or
// ".../parent/name" when that is too long.
func titleFor(path, root string) string {
	base := filepath.Base(path)
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		rel = base
	}
	if len(rel) <= maxTitle {
		return rel
	}
	short := filepath.Join(filepath.Base(filepath.Dir(path)), base)
	if len(short)+4 > maxTitle {
		return base
	}
	return "..." + string(filepath.Separator) + short
}

// finishItems drops repeated items and sorts biggest first.
func finishItems(items []core.Item) []core.Item {
	seen := map[string]struct{}{}
	out := make([]core.Item, 0, len(items))
	for _, it := range items {
		k := pathKey(it.Paths[0])
		if _, dup := seen[k]; dup {
			continue
		}
		seen[k] = struct{}{}
		out = append(out, it)
	}
	slices.SortStableFunc(out, func(a, b core.Item) int {
		if c := cmp.Compare(b.Size, a.Size); c != 0 {
			return c
		}
		return strings.Compare(a.Paths[0], b.Paths[0])
	})
	return out
}

// knownSet answers "is this path a known item?" quickly during a walk.
type knownSet struct {
	paths     []string            // cleaned absolute paths
	exact     map[string]struct{} // pathKey of each path
	ancestors map[string]struct{} // pathKey of every folder holding a known path
}

func newKnownSet(items []core.Item) *knownSet {
	k := &knownSet{exact: map[string]struct{}{}, ancestors: map[string]struct{}{}}
	for _, it := range items {
		for _, p := range it.Paths {
			if p == "" {
				continue
			}
			p = filepath.Clean(p)
			if !filepath.IsAbs(p) {
				continue
			}
			key := pathKey(p)
			if _, dup := k.exact[key]; dup {
				continue
			}
			k.exact[key] = struct{}{}
			k.paths = append(k.paths, p)
			for a := filepath.Dir(p); ; a = filepath.Dir(a) {
				ak := pathKey(a)
				if _, ok := k.ancestors[ak]; ok {
					break // its parents are already recorded
				}
				k.ancestors[ak] = struct{}{}
				if filepath.Dir(a) == a {
					break
				}
			}
		}
	}
	return k
}

func (k *knownSet) isKnown(p string) bool {
	_, ok := k.exact[pathKey(p)]
	return ok
}

// mayContain reports whether some known path lies strictly inside dir.
func (k *knownSet) mayContain(dir string) bool {
	_, ok := k.ancestors[pathKey(dir)]
	return ok
}

// covers reports whether p is a known path or inside one.
func (k *knownSet) covers(p string) bool {
	for _, kp := range k.paths {
		if fsutil.IsWithin(p, kp) {
			return true
		}
	}
	return false
}

// guard knows the folders Unknown must never offer as a whole.
type guard struct {
	home string
	keys map[string]struct{}
}

func newGuard(roots []string, home string) *guard {
	g := &guard{home: home, keys: map[string]struct{}{}}
	add := func(p string) { g.keys[pathKey(p)] = struct{}{} }
	for _, r := range roots {
		add(r)
	}
	if home != "" {
		add(home)
		for a := filepath.Dir(home); ; a = filepath.Dir(a) {
			add(a) // e.g. /Users and / : they hold other people's folders too
			if filepath.Dir(a) == a {
				break
			}
		}
		for _, s := range standardFolders {
			add(filepath.Join(home, filepath.FromSlash(s)))
		}
		for _, p := range personalFolders(home) {
			add(p) // also where the system says they are, such as a translated ~/Dokumente
		}
	}
	return g
}

func (g *guard) protects(p string) bool {
	if isVolumeRoot(p) {
		return true
	}
	if _, ok := g.keys[pathKey(p)]; ok {
		return true
	}
	if g.home == "" {
		return false
	}
	if isOneDriveName(filepath.Base(p)) && fsutil.SamePath(filepath.Dir(p), g.home) {
		return true
	}
	// A cloud service's synced folder itself (~/Nextcloud,
	// ~/Library/CloudStorage/OneDrive-Personal ...) holds many unrelated
	// things, like ~/Documents: the big things inside it are offered instead.
	sp, ok := syncPlaceOf(p, g.home, "")
	return ok && fsutil.SamePath(sp.root, p)
}

// absRoots makes roots absolute and clean, dropping empty ones.
func absRoots(roots []string) []string {
	var all []string
	for _, r := range roots {
		if r == "" {
			continue
		}
		if abs, err := filepath.Abs(r); err == nil {
			r = abs
		}
		all = append(all, filepath.Clean(r))
	}
	return all
}

// dedupeRoots drops repeated roots and roots that another root already
// covers (unless they are on a different filesystem, which the outer walk
// would not enter).
func dedupeRoots(all []string) []string {
	var out []string
	for i, r := range all {
		drop := false
		for j, o := range all {
			if i == j {
				continue
			}
			if fsutil.SamePath(r, o) {
				if j < i {
					drop = true
					break
				}
				continue
			}
			if fsutil.IsWithin(r, o) && sameDevice(r, o) {
				drop = true
				break
			}
		}
		if !drop {
			out = append(out, r)
		}
	}
	return out
}

// sameDevice reports whether a and b are on the same filesystem. When that
// cannot be told, it says yes.
func sameDevice(a, b string) bool {
	ia, err1 := os.Lstat(a)
	ib, err2 := os.Lstat(b)
	if err1 != nil || err2 != nil {
		return true
	}
	da, ok1 := deviceOf(ia)
	db, ok2 := deviceOf(ib)
	if !ok1 || !ok2 {
		return true
	}
	return da == db
}
