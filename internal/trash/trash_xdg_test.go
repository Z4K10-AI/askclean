//go:build unix && !darwin

package trash

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMoveToTrashXDG(t *testing.T) {
	tmp := resolved(t, t.TempDir())
	home := filepath.Join(tmp, "home")
	if err := os.Mkdir(home, 0o755); err != nil {
		t.Fatal(err)
	}
	setHome(t, home)
	data := filepath.Join(tmp, "data")
	t.Setenv("XDG_DATA_HOME", data)

	p := filepath.Join(tmp, "work", "big.iso")
	writeFile(t, p, "iso")
	where, err := MoveToTrash(p)
	if err != nil {
		t.Fatal(err)
	}
	if where != filepath.Join(data, "Trash", "files", "big.iso") {
		t.Fatalf("where = %s", where)
	}
	info := readFile(t, filepath.Join(data, "Trash", "info", "big.iso.trashinfo"))
	if !strings.HasPrefix(info, "[Trash Info]\nPath="+p+"\nDeletionDate=") {
		t.Fatalf("trashinfo = %q", info)
	}
	if !Available() || !strings.Contains(HowToEmpty(), "gio trash --empty") {
		t.Fatal("Available/HowToEmpty")
	}
}
