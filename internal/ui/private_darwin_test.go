//go:build darwin

package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// A real APFS clone (as Finder's Duplicate command makes) frees almost
// nothing when deleted, and an ordinary copy frees its full size.
func TestFreedByKnowsAPFSClones(t *testing.T) {
	dir := t.TempDir()
	orig := filepath.Join(dir, "orig.bin")
	data := []byte(strings.Repeat("0123456789abcdef", 1<<16)) // 1 MiB
	if err := os.WriteFile(orig, data, 0o644); err != nil {
		t.Fatal(err)
	}
	clone := filepath.Join(dir, "clone.bin")
	if err := unix.Clonefile(orig, clone, 0); err != nil {
		t.Skipf("no clones on this filesystem: %v", err)
	}
	copied := filepath.Join(dir, "copy.bin")
	if err := os.WriteFile(copied, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if n, why := freedBy(clone, int64(len(data))); n > int64(len(data))/10 || !strings.Contains(why, "clone") {
		t.Errorf("clone: freed %d (%q), want almost nothing", n, why)
	}
	if n, why := freedBy(copied, int64(len(data))); n < int64(len(data)) || why != "" {
		t.Errorf("copy: freed %d (%q), want its full size", n, why)
	}
}
