//go:build !(darwin || linux || freebsd || netbsd || openbsd || dragonfly || windows)

package ui

import "os"

// consoleInfo: on other systems askclean treats output as plain text.
func consoleInfo(*os.File) (tty, vt bool, cols int) { return false, false, 0 }

func inputIsTerminal(*os.File) bool { return false }
