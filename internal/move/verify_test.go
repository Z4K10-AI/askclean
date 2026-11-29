package move

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unsafe"
)

// failingReader returns some data, then err.
type failingReader struct {
	left int
	err  error
}

func (r *failingReader) Read(p []byte) (int, error) {
	if r.left <= 0 {
		return 0, r.err
	}
	n := min(len(p), r.left)
	clear(p[:n])
	r.left -= n
	return n, nil
}

// TestDestReadErrorNotBlamedOnSource is the regression test for a read
// error on the copy being reported as "can't read source ... (context
// canceled)": the person must be told the copy (the drive) is the problem,
// not their original.
func TestDestReadErrorNotBlamedOnSource(t *testing.T) {
	src := filepath.Join(tempDir(t), "big.bin")
	writeFile(t, src, bytes.Repeat(bigContent, 12), 0o644) // ~38 MB: still being hashed when the copy fails
	si, err := os.Stat(src)
	if err != nil {
		t.Fatal(err)
	}
	eio := &os.PathError{Op: "read", Path: "copy", Err: errors.New("input/output error")}
	for _, withProgress := range []bool{false, true} {
		for range 3 {
			v := &verifier{ctx: context.Background(), base: "photos", prog: newProgress(nil, 0)}
			if withProgress {
				v.prog = newProgress(func(int64, int64) {}, si.Size())
			}
			c, err := v.compareContent(src, si, &failingReader{left: 1 << 20, err: eio})
			if err != nil {
				t.Fatal(err)
			}
			v.reportContent(filepath.Join("photos", "big.bin"), c, "destination")
			got := v.d.result()
			want := "can't read destination: " + filepath.Join("photos", "big.bin") + " (" + eio.Error() + ")"
			if !slices.Equal(got, []string{want}) {
				t.Fatalf("progress=%v: mismatches = %q, want %q", withProgress, got, want)
			}
		}
	}

	// Both sides failing for real reports both.
	v := &verifier{ctx: context.Background(), base: "x", prog: newProgress(nil, 0)}
	v.reportContent("f", contentResult{srcErr: errors.New("bad source"), dstErr: errors.New("bad copy")}, "archive")
	if got := v.d.result(); !slices.Equal(got, []string{"can't read archive: f (bad copy)", "can't read source: f (bad source)"}) {
		t.Fatalf("mismatches = %q", got)
	}
}

// TestVerifyNotesCachedReads is the regression test for verification
// silently re-reading the copy from memory: when the system cannot read
// the copy straight from the drive, the result says so.
func TestVerifyNotesCachedReads(t *testing.T) {
	src := buildTree(t)
	for _, archive := range []bool{false, true} {
		setVar(t, &openUncachedFn, func(p string) (*os.File, bool, error) {
			f, err := openNoFollow(p)
			return f, false, err
		})
		res, err := Copy(context.Background(), src, tempDir(t), Options{Archive: archive})
		if err != nil || !res.Verified {
			t.Fatalf("archive=%v: Copy: %v %v", archive, err, res.Mismatches)
		}
		hasNote := func() bool {
			return slices.ContainsFunc(res.Notes, func(n string) bool {
				return strings.Contains(n, "could only be read back through the computer's memory")
			})
		}
		if !hasNote() {
			t.Fatalf("archive=%v: Notes = %q", archive, res.Notes)
		}
		// Verifying again does not repeat the note.
		n := len(res.Notes)
		if err := Verify(context.Background(), &res); err != nil || len(res.Notes) != n {
			t.Fatalf("archive=%v: Verify: %v, Notes = %q", archive, err, res.Notes)
		}

		// Reads straight from the drive need no note.
		setVar(t, &openUncachedFn, func(p string) (*os.File, bool, error) {
			f, err := openNoFollow(p)
			return f, true, err
		})
		res.Notes = nil
		if err := Verify(context.Background(), &res); err != nil || !res.Verified || hasNote() {
			t.Fatalf("archive=%v: Verify: %v %v, Notes = %q", archive, err, res.Mismatches, res.Notes)
		}
	}
}

// recordingReader checks every read alignedReader makes.
type recordingReader struct {
	t    *testing.T
	r    io.Reader
	full bool // a short read happened: only EOF may follow
}

func (r *recordingReader) Read(p []byte) (int, error) {
	if len(p) != bufSize || uintptr(unsafe.Pointer(&p[0]))%readAlign != 0 {
		r.t.Errorf("read of %d bytes at %#x, want %d bytes aligned to %d", len(p), uintptr(unsafe.Pointer(&p[0])), bufSize, readAlign)
	}
	if r.full {
		r.t.Error("read after a short read: the file position is no longer aligned")
	}
	n, err := io.ReadFull(r.r, p)
	if errors.Is(err, io.ErrUnexpectedEOF) {
		err = nil
	}
	if n < len(p) {
		r.full = true
	}
	return n, err
}

// TestAlignedReader: reads that bypass the Windows cache must use whole,
// aligned blocks whatever the caller asks for, and hand back the exact
// content.
func TestAlignedReader(t *testing.T) {
	data := bigContent // 3 MB + 123 bytes: not a whole number of blocks
	for _, size := range []int{1, 7, 4096, bufSize, bufSize + 5} {
		rr := &recordingReader{t: t, r: bytes.NewReader(data)}
		a := newAlignedReader(rr)
		var got []byte
		buf := make([]byte, size)
		for {
			n, err := a.Read(buf)
			got = append(got, buf[:n]...)
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		if !bytes.Equal(got, data) {
			t.Fatalf("size %d: read %d bytes, want the %d-byte content", size, len(got), len(data))
		}
	}

	// A short read ends the file: reading on from an unaligned position is
	// never tried. An error after data comes after that data.
	calls := 0
	a := newAlignedReader(readerFunc(func(p []byte) (int, error) {
		calls++
		return copy(p, "short"), nil
	}))
	if b, err := io.ReadAll(a); string(b) != "short" || err != nil || calls != 1 {
		t.Fatalf("ReadAll = %q, %v after %d reads", b, err, calls)
	}
	bad := errors.New("device error")
	a = newAlignedReader(readerFunc(func(p []byte) (int, error) { return copy(p, "data"), bad }))
	if b, err := io.ReadAll(a); string(b) != "data" || !errors.Is(err, bad) {
		t.Fatalf("ReadAll = %q, %v", b, err)
	}
	if n, err := a.Read(nil); n != 0 || err != nil {
		t.Fatalf("empty read = %d, %v", n, err)
	}
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

// TestValidArchiveRel is the regression test for archives of files whose
// names are not valid UTF-8 (allowed on Linux) never verifying.
func TestValidArchiveRel(t *testing.T) {
	good := []string{"a", "a/b", "caf\xe9.txt", "old/\x82\xa0\x82\xa2.doc", "naïve 文件.txt", "..a", "a..", ".hidden"}
	bad := []string{"", "/a", "a/", "a//b", ".", "..", "../a", "a/../b", "a/./b", "./a", "a\x00b"}
	for _, r := range good {
		if !validArchiveRel(r) {
			t.Errorf("validArchiveRel(%q) = false", r)
		}
	}
	for _, r := range bad {
		if validArchiveRel(r) {
			t.Errorf("validArchiveRel(%q) = true", r)
		}
	}
}

func TestArchiveNonUTF8Names(t *testing.T) {
	src := filepath.Join(tempDir(t), "old-docs")
	if err := os.Mkdir(src, 0o755); err != nil {
		t.Fatal(err)
	}
	name := "caf\xe9.txt"
	if err := os.WriteFile(filepath.Join(src, name), []byte("Latin-1 name"), 0o644); err != nil {
		t.Skipf("this drive does not allow names that are not UTF-8: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(src, "\x82\xa0", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, archive := range []bool{false, true} {
		res, err := Copy(context.Background(), src, tempDir(t), Options{Archive: archive})
		if err != nil || !res.Verified {
			t.Fatalf("archive=%v: Copy: %v %q", archive, err, res.Mismatches)
		}
	}
}
