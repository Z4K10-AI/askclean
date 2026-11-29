//go:build netbsd || openbsd || dragonfly

package ui

func sysRemoteFS(string) string { return "" }
