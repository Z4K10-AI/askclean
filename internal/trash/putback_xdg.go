//go:build unix && !darwin

package trash

import (
	"os"
	"path/filepath"
)

// putBackRecord removes the .trashinfo record of an item that was at where
// (<trash>/files/<name>).
func putBackRecord(where string) {
	files := filepath.Dir(where)
	if filepath.Base(files) == "files" {
		os.Remove(filepath.Join(filepath.Dir(files), "info", filepath.Base(where)+".trashinfo"))
	}
}
