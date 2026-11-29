//go:build !windows

package protect

// longPathName is only needed on Windows (short 8.3 names).
var longPathName func(string) string
