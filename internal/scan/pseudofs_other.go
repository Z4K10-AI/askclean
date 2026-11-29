//go:build !(linux || darwin || freebsd)

package scan

// pseudoFS: there is no portable way to tell here, so nothing is left out.
func pseudoFS(string) bool { return false }
