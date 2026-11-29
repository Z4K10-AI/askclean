package scan

import (
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Z4K10-AI/askclean/internal/fsutil"
)

const (
	kib = 1 << 10
	mib = 1 << 20
)

// noise is incompressible data, so file sizes on disk match their length
// even on filesystems that compress.
var noise = func() []byte {
	r := rand.New(rand.NewChaCha8([32]byte{1, 2, 3}))
	b := make([]byte, 8*mib)
	for i := range b {
		b[i] = byte(r.Uint32())
	}
	return b
}()

func TestMain(m *testing.M) {
	// No test may look at the real home folder: point it at an empty
	// temporary folder unless a test sets its own.
	dir, err := os.MkdirTemp("", "askclean-scan-home-")
	if err != nil {
		panic(err)
	}
	homeDir = func() string { return dir }
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// setHome points homeDir at dir for one test.
func setHome(t *testing.T, dir string) {
	t.Helper()
	old := homeDir
	homeDir = func() string { return dir }
	t.Cleanup(func() { homeDir = old })
}

// writeFile creates path (and its parents) holding size bytes.
func writeFile(t *testing.T, path string, size int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for size > 0 {
		n := min(size, len(noise))
		if _, err := f.Write(noise[:n]); err != nil {
			t.Fatal(err)
		}
		size -= n
	}
}

// tree builds files under root: keys are slash-separated relative paths,
// values are sizes. A key ending in "/" makes an empty folder.
func tree(t *testing.T, root string, files map[string]int) {
	t.Helper()
	for rel, size := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if strings.HasSuffix(rel, "/") {
			if err := os.MkdirAll(p, 0o755); err != nil {
				t.Fatal(err)
			}
			continue
		}
		writeFile(t, p, size)
	}
}

// near reports whether got is within 128 KiB of want (folders and block
// rounding add a little on some filesystems).
func near(got, want int64) bool {
	d := got - want
	if d < 0 {
		d = -d
	}
	return d <= 128*kib
}

func sizeOf(n int64) fsutil.SizeInfo { return fsutil.SizeInfo{Allocated: n, Apparent: n} }

func symlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}
}
