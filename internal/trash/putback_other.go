//go:build darwin || (!unix && !windows)

package trash

// putBackRecord: the macOS Trash keeps no record askclean wrote.
func putBackRecord(string) {}
