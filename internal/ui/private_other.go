//go:build !darwin

package ui

// privateSizeOf: only macOS (APFS) says how much of a file is shared with
// clones of it.
func privateSizeOf(string) (int64, bool) { return 0, false }
