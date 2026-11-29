package trash

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestPutBack(t *testing.T) {
	tmp := t.TempDir()
	bin := filepath.Join(tmp, "Trash", "files")
	home := filepath.Join(tmp, "home")
	for _, d := range []string{bin, filepath.Join(tmp, "Trash", "info"), filepath.Join(home, "Caches")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	where := filepath.Join(bin, "Chrome")
	writeFile(t, filepath.Join(where, "data"), "cache")
	info := filepath.Join(tmp, "Trash", "info", "Chrome.trashinfo")
	writeFile(t, info, "[Trash Info]")
	original := filepath.Join(home, "Caches", "Chrome")

	// Never replaces what is there now.
	writeFile(t, original, "new")
	if err := PutBack(where, original); err == nil || !strings.Contains(err.Error(), "never replaces") {
		t.Fatalf("PutBack over an existing item = %v", err)
	}
	if !exists(where) {
		t.Fatal("the item left the Trash although it could not be put back")
	}
	os.Remove(original)

	// Refuses when the folder it was in is gone.
	if err := PutBack(where, filepath.Join(home, "Gone", "Chrome")); err == nil {
		t.Fatal("PutBack into a missing folder worked")
	}

	if err := PutBack(where, original); err != nil {
		t.Fatal(err)
	}
	if exists(where) || !exists(filepath.Join(original, "data")) {
		t.Fatal("the item was not put back")
	}
	if runtime.GOOS != "darwin" && runtime.GOOS != "windows" && exists(info) {
		t.Error("the .trashinfo record was left behind")
	}
	if err := PutBack(where, original); err == nil {
		t.Error("putting back twice worked")
	}
}
