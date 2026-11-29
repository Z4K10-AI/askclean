package ui

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ellipsis marks text that was shortened to fit the terminal.
const ellipsis = "…"

// isHiddenFormat reports whether r is an invisible formatting character
// that could make a name look like something else on screen: characters
// that change the direction text is drawn in (such as U+202E), zero-width
// spaces and marks, the byte order mark, and the line and paragraph
// separators. The zero-width joiner (U+200D) is left alone: emoji such as
// family or flag pictures are built with it.
func isHiddenFormat(r rune) bool {
	switch {
	case r < 0x80:
		return false
	case r == 0x200D:
		return false
	case r == 0x2028, r == 0x2029:
		return true
	}
	return unicode.Is(unicode.Cf, r)
}

// isControl reports whether r is a control character: C0, DEL or C1.
func isControl(r rune) bool { return r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) }

// escapeRune writes r as visible text, for example \r, \x1b or \u202e.
func escapeRune(b *strings.Builder, r rune) {
	switch r {
	case '\t':
		b.WriteString(`\t`)
	case '\n':
		b.WriteString(`\n`)
	case '\r':
		b.WriteString(`\r`)
	default:
		if r < 0x80 {
			fmt.Fprintf(b, `\x%02x`, r)
		} else {
			fmt.Fprintf(b, `\u%04x`, r)
		}
	}
}

// safeText makes text that comes from the disk (a file or folder name, a
// path, an error message) safe to print: control characters (such as a
// carriage return or the escape character that starts a terminal command),
// invisible formatting characters (such as one that changes the text
// direction, see isHiddenFormat), and bytes that are not valid UTF-8 are
// shown as visible escapes (\r, \x1b, \u202e, \xff). Without this,
// a name could move the cursor or rewrite what is on the screen, and the
// person could approve something other than what they saw. It is only for
// display; the real path is never changed.
func safeText(s string) string {
	clean := true
	for i, r := range s {
		if isControl(r) || isHiddenFormat(r) || (r == utf8.RuneError && !strings.HasPrefix(s[i:], "�")) {
			clean = false
			break
		}
	}
	if clean {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			fmt.Fprintf(&b, `\x%02x`, s[i])
		case isControl(r) || isHiddenFormat(r):
			escapeRune(&b, r)
		default:
			b.WriteString(s[i : i+size])
		}
		i += size
	}
	return b.String()
}

// scrubLine is the last guard before a line reaches the terminal: it keeps
// askclean's own colour codes (ESC [ … m) and shows every other control
// character, including any other escape sequence, as visible text.
func scrubLine(s string) string {
	clean := true
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c == 0x7f || c >= 0x80 {
			clean = false
			break
		}
	}
	if clean {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] == 0x1b {
			if n := sgrLen(s[i:]); n > 0 {
				b.WriteString(s[i : i+n])
				i += n
				continue
			}
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			fmt.Fprintf(&b, `\x%02x`, s[i])
		case isControl(r) || isHiddenFormat(r):
			escapeRune(&b, r)
		default:
			b.WriteString(s[i : i+size])
		}
		i += size
	}
	return b.String()
}

// sgrLen returns the length of the colour sequence (ESC [ digits/semicolons
// m) at the start of s, or 0 if s does not start with one.
func sgrLen(s string) int {
	if len(s) < 3 || s[0] != 0x1b || s[1] != '[' {
		return 0
	}
	for j := 2; j < len(s); j++ {
		c := s[j]
		switch {
		case c == 'm':
			return j + 1
		case c == ';' || (c >= '0' && c <= '9'):
		default:
			return 0
		}
	}
	return 0
}

// runeWidth is how many terminal columns r takes: 0 for combining marks and
// invisible format characters, 2 for East Asian wide characters and most
// emoji, 1 otherwise.
func runeWidth(r rune) int {
	switch {
	case r == 0:
		return 0
	case r < 0x20 || (r >= 0x7f && r < 0xa0):
		return 0
	case r < 0x300:
		return 1
	case unicode.Is(unicode.Mn, r), unicode.Is(unicode.Me, r), unicode.Is(unicode.Cf, r):
		return 0
	case r >= 0xFE00 && r <= 0xFE0F: // variation selectors
		return 0
	}
	if isWide(r) {
		return 2
	}
	return 1
}

// wideRanges are the East Asian Wide / Fullwidth blocks and the emoji blocks
// terminals draw two columns wide.
var wideRanges = [][2]rune{
	{0x1100, 0x115F}, {0x231A, 0x231B}, {0x2329, 0x232A}, {0x23E9, 0x23EC},
	{0x23F0, 0x23F0}, {0x23F3, 0x23F3}, {0x25FD, 0x25FE}, {0x2614, 0x2615},
	{0x2648, 0x2653}, {0x267F, 0x267F}, {0x2693, 0x2693}, {0x26A1, 0x26A1},
	{0x26AA, 0x26AB}, {0x26BD, 0x26BE}, {0x26C4, 0x26C5}, {0x26CE, 0x26CE},
	{0x26D4, 0x26D4}, {0x26EA, 0x26EA}, {0x26F2, 0x26F3}, {0x26F5, 0x26F5},
	{0x26FA, 0x26FA}, {0x26FD, 0x26FD}, {0x2705, 0x2705}, {0x270A, 0x270B},
	{0x2728, 0x2728}, {0x274C, 0x274C}, {0x274E, 0x274E}, {0x2753, 0x2755},
	{0x2757, 0x2757}, {0x2795, 0x2797}, {0x27B0, 0x27B0}, {0x27BF, 0x27BF},
	{0x2B1B, 0x2B1C}, {0x2B50, 0x2B50}, {0x2B55, 0x2B55}, {0x2E80, 0x303E},
	{0x3041, 0x33FF}, {0x3400, 0x4DBF}, {0x4E00, 0x9FFF}, {0xA000, 0xA4CF},
	{0xA960, 0xA97F}, {0xAC00, 0xD7A3}, {0xF900, 0xFAFF}, {0xFE10, 0xFE19},
	{0xFE30, 0xFE6F}, {0xFF00, 0xFF60}, {0xFFE0, 0xFFE6}, {0x16FE0, 0x18AFF},
	{0x1B000, 0x1B2FF}, {0x1F004, 0x1F004}, {0x1F0CF, 0x1F0CF}, {0x1F18E, 0x1F18E},
	{0x1F191, 0x1F19A}, {0x1F200, 0x1F251}, {0x1F300, 0x1F64F}, {0x1F680, 0x1F6FF},
	{0x1F7E0, 0x1F7EB}, {0x1F90C, 0x1F9FF}, {0x1FA70, 0x1FAFF}, {0x20000, 0x3FFFD},
}

func isWide(r rune) bool {
	lo, hi := 0, len(wideRanges)
	for lo < hi {
		m := (lo + hi) / 2
		switch {
		case r < wideRanges[m][0]:
			hi = m
		case r > wideRanges[m][1]:
			lo = m + 1
		default:
			return true
		}
	}
	return false
}

// width is the number of terminal columns s takes. ANSI colour sequences
// count as zero.
func width(s string) int {
	n := 0
	for i := 0; i < len(s); {
		if s[i] == 0x1b {
			i += escLen(s[i:])
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		n += runeWidth(r)
		i += size
	}
	return n
}

// escLen returns the length of the ANSI escape sequence at the start of s.
func escLen(s string) int {
	if len(s) < 2 || s[1] != '[' {
		return 1
	}
	for j := 2; j < len(s); j++ {
		if c := s[j]; c >= 0x40 && c <= 0x7e {
			return j + 1
		}
	}
	return len(s)
}

// truncEnd shortens s (plain text) to at most w columns, ending with "…".
func truncEnd(s string, w int) string {
	if width(s) <= w {
		return s
	}
	if w <= 0 {
		return ""
	}
	var b strings.Builder
	n := 0
	for _, r := range s {
		rw := runeWidth(r)
		if n+rw > w-1 {
			break
		}
		b.WriteRune(r)
		n += rw
	}
	return b.String() + ellipsis
}

// truncMiddle shortens s (plain text) to at most w columns by replacing its
// middle with "…", which keeps both the start and the end of a path.
func truncMiddle(s string, w int) string {
	if width(s) <= w {
		return s
	}
	if w < 5 {
		return truncEnd(s, w)
	}
	runes := []rune(s)
	keep := w - 1
	left := keep / 2
	right := keep - left
	var head strings.Builder
	n := 0
	i := 0
	for ; i < len(runes); i++ {
		rw := runeWidth(runes[i])
		if n+rw > left {
			break
		}
		head.WriteRune(runes[i])
		n += rw
	}
	j := len(runes)
	m := 0
	for j > i {
		rw := runeWidth(runes[j-1])
		if m+rw > right {
			break
		}
		m += rw
		j--
	}
	return head.String() + ellipsis + string(runes[j:])
}

// fit shortens a line that may contain ANSI colour codes to at most w
// columns. It is the last guard that keeps every printed line inside the
// terminal.
func fit(s string, w int) string {
	if width(s) <= w {
		return s
	}
	if w <= 0 {
		return ""
	}
	var b strings.Builder
	n := 0
	colored := false
	for i := 0; i < len(s); {
		if s[i] == 0x1b {
			l := escLen(s[i:])
			b.WriteString(s[i : i+l])
			colored = true
			i += l
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		rw := runeWidth(r)
		if n+rw > w-1 {
			break
		}
		b.WriteRune(r)
		n += rw
		i += size
	}
	b.WriteString(ellipsis)
	if colored {
		b.WriteString(ansiReset)
	}
	return b.String()
}

// pad adds spaces after s so it takes w columns.
func pad(s string, w int) string {
	if d := w - width(s); d > 0 {
		return s + strings.Repeat(" ", d)
	}
	return s
}

// padLeft adds spaces before s so it takes w columns.
func padLeft(s string, w int) string {
	if d := w - width(s); d > 0 {
		return strings.Repeat(" ", d) + s
	}
	return s
}

// wrap breaks text into lines of at most w columns, at spaces where
// possible. Words longer than a line are cut.
func wrap(text string, w int) []string {
	if w < 1 {
		w = 1
	}
	var out []string
	for _, para := range strings.Split(text, "\n") {
		words := strings.Fields(para)
		if len(words) == 0 {
			out = append(out, "")
			continue
		}
		line := ""
		for _, word := range words {
			for width(word) > w {
				if line != "" {
					out = append(out, line)
					line = ""
				}
				head, rest := cutCols(word, w)
				out = append(out, head)
				word = rest
			}
			switch {
			case line == "":
				line = word
			case width(line)+1+width(word) <= w:
				line += " " + word
			default:
				out = append(out, line)
				line = word
			}
		}
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}

// cutCols splits s after at most w columns (at least one rune).
func cutCols(s string, w int) (string, string) {
	n := 0
	for i, r := range s {
		rw := runeWidth(r)
		if n+rw > w && i > 0 {
			return s[:i], s[i:]
		}
		n += rw
	}
	return s, ""
}

// fullPath prints a path in full (never shortened), breaking it over
// several lines if it does not fit. The first line starts with indent and
// prefix; continuation lines line up under the start of the path (or less,
// so at least 20 columns stay free). On a terminal too narrow for the
// prefix, the prefix gets a line of its own. The final summary uses it: the
// person must see exactly what will be acted on.
func (t *Term) fullPath(indent, prefix, p string) {
	const room = 20
	total := t.Width()
	first := indent + prefix
	if prefix != "" && total-width(first) < room {
		t.Line(strings.TrimRight(first, " "))
		first = indent + "  "
	}
	head, rest := cutCols(p, max(1, total-width(first)))
	t.Line(first + head)
	if rest == "" {
		return
	}
	cont := strings.Repeat(" ", min(width(first), max(0, total-room)))
	for _, piece := range hardWrap(rest, total-width(cont)) {
		t.Line(cont + piece)
	}
}

// labelPath prints "label path" on one line when it fits; otherwise the
// label, then the whole path on the next line(s). The path is never
// shortened, so it can be copied.
func (t *Term) labelPath(label, p string) {
	if width(label)+1+width(p) <= t.Width() {
		t.Line(label + " " + p)
		return
	}
	t.Say(label)
	t.fullPath("  ", "", p)
}

// hardWrap breaks s into pieces of at most w columns without looking for
// spaces (used for long paths, which must be shown in full).
func hardWrap(s string, w int) []string {
	if w < 1 {
		w = 1
	}
	var out []string
	for width(s) > w {
		head, rest := cutCols(s, w)
		out = append(out, head)
		s = rest
	}
	return append(out, s)
}
