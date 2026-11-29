//go:build !windows

package protect

// knownFolders is only used on Windows.
func knownFolders() []string { return nil }
