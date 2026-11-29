//go:build windows

package trash

import (
	"os"
	"path/filepath"
	"strings"
)

// putBackRecord removes the $I file the Recycle Bin keeps next to the item
// that was at where ($R...).
func putBackRecord(where string) {
	if name := filepath.Base(where); strings.HasPrefix(strings.ToUpper(name), "$R") {
		os.Remove(filepath.Join(filepath.Dir(where), "$I"+name[2:]))
	}
}
