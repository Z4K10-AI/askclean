package scan

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestFileTypes(t *testing.T) {
	root := t.TempDir()
	tree(t, root, map[string]int{
		"Movies/trip.mp4":                     3 * mib,
		"Pictures/a.jpg":                      1 * mib,
		"Documents/tax.pdf":                   512 * kib,
		"Downloads/setup.zip":                 2 * mib,
		"Applications/Foo.app/Contents/x":     1 * mib,
		"Applications/Foo.app/Contents/y.png": 256 * kib, // inside an app: Apps
		"code/main.go":                        64 * kib,
		"top.mp3":                             128 * kib,
	})
	if err := os.Link(filepath.Join(root, "Movies", "trip.mp4"), filepath.Join(root, "Movies", "same.mp4")); err != nil {
		t.Skipf("hard links not available: %v", err)
	}
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "big.mp4"), 5*mib)
	symlinkOrSkip(t, outside, filepath.Join(root, "link"))

	got, err := FileTypes(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	videoFiles := int64(1)
	if runtime.GOOS == "windows" {
		videoFiles = 2 // Windows gives no file IDs here, so each hard-link name counts
	}
	by := map[string]TypeTotal{}
	for _, tt := range got {
		by[tt.Kind] = tt
	}
	for kind, want := range map[string]struct {
		files int64
		size  int64
	}{
		KindVideos:    {videoFiles, videoFiles * 3 * mib}, // the hard link once, the linked folder never
		KindPhotos:    {1, 1 * mib},
		KindDocuments: {1, 512 * kib},
		KindArchives:  {1, 2 * mib},
		KindApps:      {2, 1*mib + 256*kib},
		KindMusic:     {1, 128 * kib},
	} {
		g := by[kind]
		if g.Files != want.files || !near(g.Size, want.size) {
			t.Errorf("%s: %d files, %d bytes; want %d files, about %d bytes", kind, g.Files, g.Size, want.files, want.size)
		}
	}
	if got[0].Kind != KindVideos {
		t.Errorf("not biggest first: %+v", got)
	}
}
