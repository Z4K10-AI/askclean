package trash

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestWindowsNameProblem(t *testing.T) {
	ok := []string{
		`C:\Users\me\Downloads\file.zip`,
		`C:\Users\me\.cache`,
		`C:\Users\me\..hidden`,
		`C:\Users\me\a.b.c`,
		`\\server\share\folder\x.txt`,
		`C:\Users\me\backup~1`, // left to the short-name check
	}
	for _, p := range ok {
		if why := windowsNameProblem(p, volOf(p)); why != "" {
			t.Errorf("%s refused: %s", p, why)
		}
	}
	bad := []string{
		`C:\Users\me\notes.`,
		`C:\Users\me\notes `,
		`C:\Users\me\dir.\file.txt`,
		`C:\Users\me\dir \file.txt`,
		`C:\Users\me\...`,
		`C:\Users\me\file.txt:stream`,
		`C:\Users\me\a*b`,
		`C:\Users\me\a?b`,
		`C:\Users\me\a"b`,
		`C:\Users\me\a<b`,
		`C:\Users\me\a|b`,
		"C:\\Users\\me\\a\x01b",
		`\\?\C:\Users\me\x`,
		`\\.\C:\Users\me\x`,
	}
	for _, p := range bad {
		if why := windowsNameProblem(p, volOf(p)); why == "" {
			t.Errorf("%s was not refused", p)
		}
	}
}

// volOf is filepath.VolumeName for the Windows paths above, on every OS.
func volOf(p string) string {
	if strings.HasPrefix(p, `\\`) {
		parts := strings.SplitN(p[2:], `\`, 3)
		if len(parts) >= 2 {
			return `\\` + parts[0] + `\` + parts[1]
		}
		return p
	}
	if len(p) >= 2 && p[1] == ':' {
		return p[:2]
	}
	return ""
}

// recordV2 builds a Windows 10 Recycle Bin record for orig.
func recordV2(orig string) []byte {
	u := append(utf16.Encode([]rune(orig)), 0)
	b := make([]byte, 28+2*len(u))
	binary.LittleEndian.PutUint64(b[0:], 2)
	binary.LittleEndian.PutUint64(b[8:], 12345)
	binary.LittleEndian.PutUint64(b[16:], 0x01D9000000000000)
	binary.LittleEndian.PutUint32(b[24:], uint32(len(u)))
	for i, c := range u {
		binary.LittleEndian.PutUint16(b[28+2*i:], c)
	}
	return b
}

// recordV1 builds a Windows Vista-8.1 record for orig.
func recordV1(orig string) []byte {
	b := make([]byte, 24+520)
	binary.LittleEndian.PutUint64(b[0:], 1)
	for i, c := range utf16.Encode([]rune(orig)) {
		binary.LittleEndian.PutUint16(b[24+2*i:], c)
	}
	return b
}

func TestParseRecycleRecord(t *testing.T) {
	orig := `C:\Users\me\Downloads\Résumé (old).pdf`
	for name, b := range map[string][]byte{"v1": recordV1(orig), "v2": recordV2(orig)} {
		got, ok := parseRecycleRecord(b)
		if !ok || got != orig {
			t.Errorf("%s: %q %v", name, got, ok)
		}
	}
	bad := [][]byte{
		nil,
		make([]byte, 23),
		recordV2(orig)[:30],                    // cut short
		append([]byte{3}, make([]byte, 40)...), // unknown version
		recordV1(""),                           // empty path
	}
	for i, b := range bad {
		if got, ok := parseRecycleRecord(b); ok {
			t.Errorf("bad record %d accepted: %q", i, got)
		}
	}
	if !isRecycleRecord("$IAB12CD.zip") || !isRecycleRecord("$iab12cd") || isRecycleRecord("$RAB12CD.zip") || isRecycleRecord("$I") || isRecycleRecord("desktop.ini") {
		t.Fatal("isRecycleRecord")
	}
	if recycledItemName("$IAB12CD.zip") != "$RAB12CD.zip" {
		t.Fatal("recycledItemName")
	}
}

// askclean reports an item as moved to the Recycle Bin only when a new
// record for exactly that item appeared; an old record for the same path, or
// a new record for another path, does not count.
func TestFindRecycled(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "$Recycle.Bin", "S-1-5-21-1")
	item := filepath.Join(t.TempDir(), "Report.html")

	// No folder yet (nothing was ever recycled on this drive).
	before, err := recycleRecords(bin)
	if err != nil || len(before) != 0 {
		t.Fatalf("missing folder: %v %v", before, err)
	}
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(name string, b []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(bin, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("$IOLD001.html", recordV2(item)) // recycled earlier, same path
	write("desktop.ini", []byte("x"))
	before, err = recycleRecords(bin)
	if err != nil || len(before) != 1 {
		t.Fatalf("before = %v, %v", before, err)
	}
	// Windows deleted the item permanently: no new record.
	if where, ok := findRecycled(bin, before, item); ok {
		t.Fatalf("an old record was taken as proof: %s", where)
	}
	write("$IOTHER1.txt", recordV2(filepath.Join(filepath.Dir(item), "other.txt")))
	if _, ok := findRecycled(bin, before, item); ok {
		t.Fatal("a record for another item was taken as proof")
	}
	write("$INEW002.html", recordV2(item))
	where, ok := findRecycled(bin, before, item)
	if !ok || where != filepath.Join(bin, "$RNEW002.html") {
		t.Fatalf("new record not found: %q %v", where, ok)
	}
}

// fileInfo returns the Lstat of p.
func fileInfo(t *testing.T, p string) os.FileInfo {
	t.Helper()
	fi, err := os.Lstat(p)
	if err != nil {
		t.Fatal(err)
	}
	return fi
}

// An item Windows could not recycle is reported before Windows is asked
// (Windows would otherwise offer, in its own window, to delete it for good):
// the Recycle Bin is switched off for the drive, or the item is bigger than
// the Recycle Bin. When nothing is known, nothing is refused.
func TestRecycleProblem(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "cache")
	writeFile(t, filepath.Join(dir, "a.bin"), strings.Repeat("a", 600))
	writeFile(t, filepath.Join(dir, "sub", "b.bin"), strings.Repeat("b", 600))
	small := filepath.Join(t.TempDir(), "small.txt")
	writeFile(t, small, "tiny")
	di, si := fileInfo(t, dir), fileInfo(t, small)

	if why := recycleProblem(dir, di, binSettings{drive: `C:\`}); why != "" {
		t.Fatalf("unknown settings refused: %s", why)
	}
	if why := recycleProblem(dir, di, binSettings{drive: `C:\`, maxBytes: 5000}); why != "" {
		t.Fatalf("an item that fits was refused: %s", why)
	}
	why := recycleProblem(dir, di, binSettings{drive: `C:\`, maxBytes: 1000})
	if !strings.Contains(why, "too big") || !strings.Contains(why, dir) || !strings.Contains(why, "Nothing was changed") {
		t.Fatalf("too big: %q", why)
	}
	if why := recycleProblem(small, si, binSettings{drive: `C:\`, maxBytes: 3}); !strings.Contains(why, "too big") {
		t.Fatalf("a file bigger than the Recycle Bin: %q", why)
	}
	why = recycleProblem(small, si, binSettings{drive: `D:\`, off: true})
	if !strings.Contains(why, "switched off") || !strings.Contains(why, `D:\`) || !strings.Contains(why, "permanently") {
		t.Fatalf("switched off: %q", why)
	}
}

func TestSizeOver(t *testing.T) {
	tmp := t.TempDir()
	dir := filepath.Join(tmp, "d")
	for i := 0; i < 10; i++ {
		writeFile(t, filepath.Join(dir, "sub", strconv.Itoa(i)), strings.Repeat("x", 100))
	}
	di := fileInfo(t, dir)
	if n, over := sizeOver(dir, di, 1000); over || n != 1000 {
		t.Fatalf("exactly at the limit: %d %v", n, over)
	}
	// Counting stops as soon as the limit is passed.
	if n, over := sizeOver(dir, di, 250); !over || n != 300 {
		t.Fatalf("over the limit: %d %v", n, over)
	}
	// Links are not followed or counted.
	if runtime.GOOS != "windows" {
		big := filepath.Join(tmp, "big")
		writeFile(t, big, strings.Repeat("y", 5000))
		if err := os.Symlink(big, filepath.Join(dir, "link")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(tmp, filepath.Join(dir, "dirlink")); err != nil {
			t.Fatal(err)
		}
		if n, over := sizeOver(dir, fileInfo(t, dir), 1000); over || n != 1000 {
			t.Fatalf("a link was followed: %d %v", n, over)
		}
		if _, over := sizeOver(filepath.Join(dir, "link"), fileInfo(t, filepath.Join(dir, "link")), 10); over {
			t.Fatal("a link itself was counted as its target")
		}
	}
}

func TestVolumeGUIDName(t *testing.T) {
	const g = "{26a21bda-a627-11d7-9931-806e6f6e6963}"
	for in, ok := range map[string]bool{
		`\\?\Volume` + g + `\`: true,
		`\\?\Volume` + g:       true,
		`\\?\volume` + g + `\`: true,
		`\\?\Volume{short}\`:   false,
		`C:\`:                  false,
		``:                     false,
		`\\?\Volume{26a21bda-a627-11d7-9931-806e6f6e696\}\`: false,
	} {
		got, gotOK := volumeGUIDName(in)
		if gotOK != ok || (ok && got != g) {
			t.Errorf("volumeGUIDName(%q) = %q, %v", in, got, gotOK)
		}
	}
}

func TestSplitMultiSZ(t *testing.T) {
	enc := func(s string) []uint16 { return utf16.Encode([]rune(s)) }
	var b []uint16
	b = append(b, enc(`C:\`)...)
	b = append(b, 0)
	b = append(b, enc(`C:\mnt\Données`)...)
	b = append(b, 0, 0, 'x', 0) // the list ends at the empty string
	got := splitMultiSZ(b)
	if strings.Join(got, "|") != `C:\|C:\mnt\Données` {
		t.Fatalf("got %q", got)
	}
	if got := splitMultiSZ([]uint16{0, 0}); len(got) != 0 {
		t.Fatalf("empty list: %q", got)
	}
	if got := splitMultiSZ(nil); len(got) != 0 {
		t.Fatalf("nil: %q", got)
	}
}
