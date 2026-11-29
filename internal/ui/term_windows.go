//go:build windows

package ui

import (
	"os"

	"golang.org/x/sys/windows"
)

// consoleInfo reports whether f is a Windows console, whether ANSI escapes
// work in it (askclean switches on virtual terminal processing; older
// consoles refuse, and then no colour is used), and its width in columns
// (0 when unknown).
func consoleInfo(f *os.File) (tty, vt bool, cols int) {
	h := windows.Handle(f.Fd())
	var mode uint32
	if err := windows.GetConsoleMode(h, &mode); err != nil {
		return false, false, 0
	}
	vt = mode&windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING != 0
	if !vt {
		if err := windows.SetConsoleMode(h, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING); err == nil {
			vt = true
		}
	}
	var info windows.ConsoleScreenBufferInfo
	if err := windows.GetConsoleScreenBufferInfo(h, &info); err == nil {
		cols = int(info.Window.Right-info.Window.Left) + 1
	}
	return true, vt, cols
}

// inputIsTerminal reports whether f is a console the person types into.
func inputIsTerminal(f *os.File) bool {
	var mode uint32
	return windows.GetConsoleMode(windows.Handle(f.Fd()), &mode) == nil
}
