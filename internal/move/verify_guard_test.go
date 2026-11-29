package move

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// These tests each guard one check in verify: without it, a copy that is
// not complete would be reported as verified, and askclean would then offer
// to delete the original.

func mustVerify(t *testing.T, res *Result) {
	t.Helper()
	if err := verify(context.Background(), res, nil, 0); err != nil {
		t.Fatal(err)
	}
}

func wantMismatch(t *testing.T, res *Result, part string) {
	t.Helper()
	if res.Verified {
		t.Fatalf("reported verified; want a mismatch containing %q", part)
	}
	for _, m := range res.Mismatches {
		if strings.Contains(m, part) {
			return
		}
	}
	t.Fatalf("mismatches = %q, want one containing %q", res.Mismatches, part)
}

// A header the archive reader rejects, placed after every real entry, must
// fail verification even though every source entry was already seen.
func TestDamagedArchiveIsNotVerified(t *testing.T) {
	src := filepath.Join(tempDir(t), "Docs")
	writeFile(t, filepath.Join(src, "a", "one.txt"), []byte("first file"), 0o644)
	writeFile(t, filepath.Join(src, "two.txt"), []byte("second file"), 0o644)
	res, err := Copy(context.Background(), src, tempDir(t), Options{Archive: true})
	if err != nil || !res.Verified {
		t.Fatalf("Copy: %v %q", err, res.Mismatches)
	}

	data, err := os.ReadFile(res.Dest)
	if err != nil {
		t.Fatal(err)
	}
	last := -1 // the last 512-byte block holding anything but zeros
	for i := 0; i+512 <= len(data); i += 512 {
		if !bytes.Equal(data[i:i+512], make([]byte, 512)) {
			last = i
		}
	}
	if last < 0 || last+1024 > len(data) {
		t.Fatalf("unexpected archive layout (%d bytes, last data block at %d)", len(data), last)
	}
	copy(data[last+512:], bytes.Repeat([]byte{0xff}, 512)) // the end-of-archive marker becomes garbage
	if err := os.Chmod(res.Dest, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(res.Dest, data, 0o644); err != nil {
		t.Fatal(err)
	}
	mustVerify(t, &res)
	wantMismatch(t, &res, "archive is damaged or incomplete")
}

// An archive of a single file that does not hold that file must fail.
func TestArchiveWithoutTheFileIsNotVerified(t *testing.T) {
	src := filepath.Join(tempDir(t), "note.txt")
	writeFile(t, src, []byte("a single file"), 0o644)
	res, err := Copy(context.Background(), src, tempDir(t), Options{Archive: true})
	if err != nil || !res.Verified {
		t.Fatalf("Copy: %v %q", err, res.Mismatches)
	}
	if err := os.Chmod(res.Dest, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(res.Dest, make([]byte, 1024), 0o644); err != nil { // an empty archive
		t.Fatal(err)
	}
	mustVerify(t, &res)
	wantMismatch(t, &res, "missing from archive: note.txt")
}

// A source folder that can no longer be read when the copy is checked must
// fail verification: what is inside it was not compared.
func TestSourceUnreadableAtVerifyIsNotVerified(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("folder permissions work differently on Windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root can read any folder")
	}
	for _, archive := range []bool{false, true} {
		src := filepath.Join(tempDir(t), "Docs")
		writeFile(t, filepath.Join(src, "sub", "f.txt"), []byte("inside"), 0o644)
		res, err := Copy(context.Background(), src, tempDir(t), Options{Archive: archive})
		if err != nil || !res.Verified {
			t.Fatalf("archive=%v: Copy: %v %q", archive, err, res.Mismatches)
		}
		sub := filepath.Join(src, "sub")
		if err := os.Chmod(sub, 0); err != nil {
			t.Fatal(err)
		}
		mustVerify(t, &res)
		if err := os.Chmod(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		wantMismatch(t, &res, "can't read source: sub (open ") // the folder's listing, not only its attributes
	}
}

type irregularInfo struct{ fs.FileInfo }

func (irregularInfo) Mode() fs.FileMode { return fs.ModeIrregular }

// An entry of an unusual type (a Windows junction, a cloud placeholder) is
// never copied, so it must make verification fail.
func TestIrregularEntryIsAMismatch(t *testing.T) {
	p := filepath.Join(tempDir(t), "odd")
	writeFile(t, p, []byte("x"), 0o644)
	fi, err := os.Lstat(p)
	if err != nil {
		t.Fatal(err)
	}
	v := &verifier{ctx: context.Background(), base: "Docs", prog: newProgress(nil, 0)}
	skip, err := v.compareEntry("odd", p, irregularInfo{fi}, p)
	if err != nil || !skip {
		t.Fatalf("compareEntry = %v, %v; want skip", skip, err)
	}
	if got := v.d.result(); len(got) != 1 || !strings.Contains(got[0], "unusual file type") {
		t.Fatalf("mismatches = %q", got)
	}
}
