//go:build darwin || linux || freebsd || netbsd || openbsd || dragonfly

package ui

import (
	"os"

	"golang.org/x/sys/unix"
)

// consoleInfo reports whether f is a terminal, whether it understands ANSI
// escapes (every Unix terminal does), and its width in columns (0 when
// unknown).
func consoleInfo(f *os.File) (tty, vt bool, cols int) {
	ws, err := unix.IoctlGetWinsize(int(f.Fd()), unix.TIOCGWINSZ)
	if err != nil {
		return false, false, 0
	}
	return true, true, int(ws.Col)
}

// inputIsTerminal reports whether f is a terminal the person types into.
func inputIsTerminal(f *os.File) bool {
	_, err := unix.IoctlGetWinsize(int(f.Fd()), unix.TIOCGWINSZ)
	return err == nil
}
