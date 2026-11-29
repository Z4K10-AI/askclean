//go:build !(darwin || linux || freebsd || netbsd || openbsd || dragonfly || windows)

package ui

import "io/fs"

func statOf(fs.FileInfo) osStat            { return osStat{alloc: -1} }
func driveIDOf(string, fs.FileInfo) string { return "" }
func sysRemoteFS(string) string            { return "" }
