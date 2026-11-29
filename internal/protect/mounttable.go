package protect

import (
	"bytes"
	"strings"
)

// parseMountInfo returns the mount points listed in Linux's
// /proc/self/mountinfo (the fifth field of each line).
func parseMountInfo(data []byte) []string {
	var out []string
	for _, line := range bytes.Split(data, []byte("\n")) {
		f := strings.Fields(string(line))
		if len(f) < 5 || !strings.HasPrefix(f[4], "/") {
			continue
		}
		out = append(out, unescapeMount(f[4]))
	}
	return out
}

// parseProcMounts returns the mount points listed in /proc/mounts (the
// second field of each line).
func parseProcMounts(data []byte) []string {
	var out []string
	for _, line := range bytes.Split(data, []byte("\n")) {
		f := strings.Fields(string(line))
		if len(f) < 2 || !strings.HasPrefix(f[1], "/") {
			continue
		}
		out = append(out, unescapeMount(f[1]))
	}
	return out
}

// unescapeMount undoes the octal escapes (\040 for a space, \011, \012,
// \134) Linux uses in mount tables.
func unescapeMount(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) && isOctal(s[i+1]) && isOctal(s[i+2]) && isOctal(s[i+3]) {
			b.WriteByte((s[i+1]-'0')<<6 | (s[i+2]-'0')<<3 | (s[i+3] - '0'))
			i += 3
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func isOctal(c byte) bool { return '0' <= c && c <= '7' }
