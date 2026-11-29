package protect

import (
	"sort"
	"strings"
	"sync"
	"unicode/utf8"
)

// cccRange gives the canonical combining class of the code points lo..hi.
type cccRange struct {
	lo, hi rune
	class  uint8
}

// nfdData builds the tables once, the first time a name with a non-ASCII
// letter is compared. The tables (nfd_table.go) were generated from the
// Unicode 13.0 character data with Perl's Unicode::Normalize (NFD and
// getCombinClass for every code point); TestNFDTable checks that they are
// complete in themselves.
var nfdData = sync.OnceValues(nfdTables)

func combiningClass(ccc []cccRange, r rune) uint8 {
	i := sort.Search(len(ccc), func(i int) bool { return ccc[i].hi >= r })
	if i < len(ccc) && ccc[i].lo <= r {
		return ccc[i].class
	}
	return 0
}

// Hangul syllables decompose by formula (Unicode chapter 3.12).
const (
	hangulBase  = 0xAC00
	hangulCount = 11172
	jamoL       = 0x1100
	jamoV       = 0x1161
	jamoT       = 0x11A7
	jamoVCount  = 21
	jamoTCount  = 28
)

// nfd returns s in Unicode canonical decomposed form (NFD), so that two
// spellings of the same name compare equal. Bytes that are not valid UTF-8
// are kept as they are.
func nfd(s string) string {
	i := 0
	for i < len(s) && s[i] < utf8.RuneSelf {
		i++
	}
	if i == len(s) {
		return s // plain ASCII: nothing to do
	}
	decomp, ccc := nfdData()
	var b strings.Builder
	b.Grow(len(s) + 8)
	b.WriteString(s[:i])

	// Combining marks after a starter are collected and written in
	// canonical order (by combining class, keeping the order of equal
	// classes).
	type mark struct {
		r     rune
		class uint8
	}
	var marks []mark
	flush := func() {
		for j := 1; j < len(marks); j++ {
			for k := j; k > 0 && marks[k-1].class > marks[k].class; k-- {
				marks[k-1], marks[k] = marks[k], marks[k-1]
			}
		}
		for _, m := range marks {
			b.WriteRune(m.r)
		}
		marks = marks[:0]
	}
	emit := func(r rune) {
		if c := combiningClass(ccc, r); c != 0 {
			marks = append(marks, mark{r, c})
			return
		}
		flush()
		b.WriteRune(r)
	}
	for i < len(s) {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size <= 1 {
			flush()
			b.WriteByte(s[i])
			i++
			continue
		}
		i += size
		switch {
		case r >= hangulBase && r < hangulBase+hangulCount:
			k := r - hangulBase
			emit(jamoL + k/(jamoVCount*jamoTCount))
			emit(jamoV + k%(jamoVCount*jamoTCount)/jamoTCount)
			if t := k % jamoTCount; t != 0 {
				emit(jamoT + t)
			}
		default:
			if d, ok := decomp[r]; ok {
				for _, x := range d {
					emit(x)
				}
			} else {
				emit(r)
			}
		}
	}
	flush()
	return b.String()
}
