//go:build unix && !darwin

package trash

import (
	"os"
	"time"
)

func available() bool { return homeDir() != "" || os.Getenv("XDG_DATA_HOME") != "" }

func moveToTrash(t target) (string, error) {
	f := fdTrash{
		home:     homeDir(),
		dataHome: os.Getenv("XDG_DATA_HOME"),
		uid:      os.Getuid(),
		now:      time.Now,
	}
	return f.trash(t)
}

func howToEmpty() string {
	return "use Empty Trash in your file manager, or run: gio trash --empty"
}
