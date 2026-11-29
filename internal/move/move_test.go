package move

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Z4K10-AI/askclean/internal/fsutil"
)

// ---------- helpers ----------

// makeWritable lets t.TempDir's cleanup remove read-only test folders.
func makeWritable(root string) {
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			_ = os.Chmod(p, 0o755)
		}
		return nil
	})
}

// tempDir is t.TempDir that can also be cleaned up when it holds
// read-only folders.
func tempDir(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	t.Cleanup(func() { makeWritable(d) })
	return d
}

func writeFile(t *testing.T, path string, data []byte, perm fs.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, perm); err != nil {
		t.Fatal(err)
	}
}

func symlink(t *testing.T, target, path string) {
	t.Helper()
	if err := os.Symlink(target, path); err != nil {
		t.Skipf("symbolic links not available here: %v", err)
	}
}

var (
	oldTime    = time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC)
	longSeg    = strings.Repeat("x", 120)
	bigContent = func() []byte {
		b := make([]byte, 3<<20+123)
		for i := range b {
			b[i] = byte(i*7 + i>>9)
		}
		return b
	}()
)

// buildTree makes a source folder named "Project" covering every kind of
// entry Copy handles, and returns its path.
func buildTree(t *testing.T) string {
	t.Helper()
	root := filepath.Join(tempDir(t), "Project")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	p := func(rel string) string { return filepath.Join(root, filepath.FromSlash(rel)) }
	files := []struct {
		rel  string
		data []byte
		perm fs.FileMode
	}{
		{"a/b/c.txt", []byte("hello from c"), 0o644},
		{"bin/run.sh", []byte("#!/bin/sh\necho hi\n"), 0o755},
		{"big.bin", bigContent, 0o644},
		{"zero.txt", nil, 0o644},
		{"readonly.txt", []byte("do not change"), 0o444},
		{"naïve 文件.txt", []byte("unicode name"), 0o644},
		{"deep/" + longSeg + "/file.txt", []byte("long path"), 0o600},
		{"locked/inside.txt", []byte("inside a read-only folder"), 0o644},
	}
	for i, f := range files {
		writeFile(t, p(f.rel), f.data, f.perm)
		mt := oldTime.Add(time.Duration(i) * time.Hour)
		if err := os.Chtimes(p(f.rel), mt, mt); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(p("a/empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	symlink(t, "a/b/c.txt", p("link-rel"))
	symlink(t, "a", p("link-dir"))
	symlink(t, "/nonexistent/askclean-test-target", p("dangling"))
	dirs := []string{"a/b", "a/empty", "a", "bin", "deep/" + longSeg, "deep", "locked", "."}
	for i, d := range dirs {
		mt := oldTime.Add(-time.Duration(i+1) * 24 * time.Hour)
		if err := os.Chtimes(p(d), mt, mt); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(p("locked"), 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { makeWritable(root) })
	return root
}

// entry is what a test remembers about one file, folder or link.
type entry struct {
	typ   string
	perm  fs.FileMode
	size  int64
	sum   string
	link  string
	mtime int64
}

func sumBytes(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// snapshot records every entry under root (keys relative to root, "." is
// root itself), without following links.
func snapshot(t *testing.T, root string) map[string]entry {
	t.Helper()
	out := map[string]entry{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		e := entry{}
		m := info.Mode()
		switch {
		case m&fs.ModeSymlink != 0:
			e.typ = "link"
			e.link, err = os.Readlink(p)
			if err != nil {
				return err
			}
		case m.IsDir():
			e.typ, e.perm, e.mtime = "dir", m.Perm(), info.ModTime().Unix()
		case m.IsRegular():
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			e.typ, e.perm, e.size, e.sum, e.mtime = "file", m.Perm(), info.Size(), sumBytes(b), info.ModTime().Unix()
		default:
			e.typ = "special"
		}
		out[rel] = e
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func diffSnap(want, got map[string]entry) []string {
	var d []string
	for k, w := range want {
		g, ok := got[k]
		if !ok {
			d = append(d, "missing "+k)
			continue
		}
		if g != w {
			d = append(d, fmt.Sprintf("%s: want %+v, got %+v", k, w, g))
		}
	}
	for k := range got {
		if _, ok := want[k]; !ok {
			d = append(d, "extra "+k)
		}
	}
	slices.Sort(d)
	return d
}

func filesAndBytes(s map[string]entry) (n, b int64) {
	for _, e := range s {
		if e.typ == "file" {
			n++
			b += e.size
		}
	}
	return
}

func names(t *testing.T, dir string) []string {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range ents {
		out = append(out, e.Name())
	}
	return out
}

func hasMismatch(r Result, want string) bool {
	for _, m := range r.Mismatches {
		if strings.HasPrefix(m, want) {
			return true
		}
	}
	return false
}

func setVar[T any](t *testing.T, v *T, val T) {
	t.Helper()
	old := *v
	*v = val
	t.Cleanup(func() { *v = old })
}

// ---------- plain copy ----------

func TestCopyPlainTree(t *testing.T) {
	src := buildTree(t)
	destDir := tempDir(t)
	before := snapshot(t, src)

	res, err := Copy(context.Background(), src, destDir, Options{})
	if err != nil {
		t.Fatalf("Copy: %v", err)
	}
	if !res.Verified || len(res.Mismatches) != 0 {
		t.Fatalf("not verified: %v", res.Mismatches)
	}
	if res.Dest != filepath.Join(destDir, "Project") || res.Source != src || res.Archive {
		t.Fatalf("unexpected result: %+v", res)
	}
	wantFiles, wantBytes := filesAndBytes(before)
	if res.Files != wantFiles || res.Bytes != wantBytes {
		t.Fatalf("Files/Bytes = %d/%d, want %d/%d", res.Files, res.Bytes, wantFiles, wantBytes)
	}
	if len(res.Skipped) != 0 || len(res.Notes) != 0 {
		t.Fatalf("unexpected skipped/notes: %v %v", res.Skipped, res.Notes)
	}

	// The copy matches the source exactly: content, permissions (including
	// exec bits and read-only folders), mtimes, empty folders and links.
	if d := diffSnap(before, snapshot(t, res.Dest)); len(d) != 0 {
		t.Fatalf("copy differs from source:\n%s", strings.Join(d, "\n"))
	}
	// Links are copied as links; the folder a link points to is not copied
	// through it.
	if fi, err := os.Lstat(filepath.Join(res.Dest, "link-dir")); err != nil || fi.Mode()&fs.ModeSymlink == 0 {
		t.Fatalf("link-dir is not a symlink in the copy: %v %v", fi, err)
	}
	// The source is untouched.
	if d := diffSnap(before, snapshot(t, src)); len(d) != 0 {
		t.Fatalf("source changed:\n%s", strings.Join(d, "\n"))
	}
	// Nothing else was left in the destination folder.
	if got := names(t, destDir); !slices.Equal(got, []string{"Project"}) {
		t.Fatalf("destination folder holds %v", got)
	}
}

func TestCopySingleFileLinkAndEmptyFolder(t *testing.T) {
	base := tempDir(t)
	file := filepath.Join(base, "movie.mp4")
	writeFile(t, file, bigContent, 0o640)
	if err := os.Chtimes(file, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "shortcut")
	symlink(t, "movie.mp4", link)
	empty := filepath.Join(base, "Empty")
	if err := os.Mkdir(empty, 0o750); err != nil {
		t.Fatal(err)
	}

	for _, archive := range []bool{false, true} {
		for _, src := range []string{file, link, empty} {
			t.Run(fmt.Sprintf("%s/archive=%v", filepath.Base(src), archive), func(t *testing.T) {
				destDir := tempDir(t)
				res, err := Copy(context.Background(), src, destDir, Options{Archive: archive})
				if err != nil {
					t.Fatal(err)
				}
				if !res.Verified {
					t.Fatalf("not verified: %v", res.Mismatches)
				}
				want := filepath.Join(destDir, filepath.Base(src))
				if archive {
					want += ".tar"
				}
				if res.Dest != want {
					t.Fatalf("Dest = %q, want %q", res.Dest, want)
				}
				if got := names(t, destDir); len(got) != 1 {
					t.Fatalf("destination folder holds %v", got)
				}
				if archive {
					return
				}
				w, g := snapshot(t, src), snapshot(t, res.Dest)
				if d := diffSnap(w, g); len(d) != 0 {
					t.Fatalf("copy differs: %v", d)
				}
			})
		}
	}
}

func TestCopyHardLinksCopiedTwice(t *testing.T) {
	src := filepath.Join(tempDir(t), "H")
	writeFile(t, filepath.Join(src, "one"), []byte("same inode"), 0o644)
	if err := os.Link(filepath.Join(src, "one"), filepath.Join(src, "two")); err != nil {
		t.Skipf("hard links not available: %v", err)
	}
	res, err := Copy(context.Background(), src, tempDir(t), Options{})
	if err != nil || !res.Verified {
		t.Fatalf("Copy: %v %v", err, res.Mismatches)
	}
	if res.Files != 2 || res.Bytes != 20 {
		t.Fatalf("Files/Bytes = %d/%d", res.Files, res.Bytes)
	}
}

// ---------- refusals ----------

func TestCopyRefusesExistingDest(t *testing.T) {
	src := buildTree(t)
	for _, archive := range []bool{false, true} {
		t.Run(fmt.Sprintf("archive=%v", archive), func(t *testing.T) {
			destDir := tempDir(t)
			name := "Project"
			if archive {
				name += ".tar"
			}
			existing := filepath.Join(destDir, name)
			if archive {
				writeFile(t, existing, []byte("someone's archive"), 0o644)
			} else {
				writeFile(t, filepath.Join(existing, "mine.txt"), []byte("keep me"), 0o644)
			}
			before := snapshot(t, destDir)
			res, err := Copy(context.Background(), src, destDir, Options{Archive: archive})
			if !errors.Is(err, ErrDestExists) {
				t.Fatalf("err = %v, want ErrDestExists", err)
			}
			if res.Dest != "" || res.Verified {
				t.Fatalf("result claims a copy: %+v", res)
			}
			if d := diffSnap(before, snapshot(t, destDir)); len(d) != 0 {
				t.Fatalf("existing destination content changed: %v", d)
			}
		})
	}
}

func TestCopyRefusesOverlap(t *testing.T) {
	src := buildTree(t)
	before := snapshot(t, src)
	linkToInside := filepath.Join(tempDir(t), "via-link")
	symlink(t, filepath.Join(src, "a"), linkToInside)

	cases := []struct {
		name, destDir string
		want          error
	}{
		{"dest inside source", filepath.Join(src, "a", "b"), ErrOverlap},
		{"dest is source", src, ErrOverlap},
		{"dest is source's own folder", filepath.Dir(src), ErrOverlap},
		{"dest inside source through a link", linkToInside, ErrOverlap},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			for _, archive := range []bool{false, true} {
				_, err := Copy(context.Background(), src, c.destDir, Options{Archive: archive})
				if archive && c.name == "dest is source's own folder" {
					// Project.tar next to Project does not overlap; it
					// is allowed. Clean it up for the next case.
					if err != nil {
						t.Fatalf("archive next to source: %v", err)
					}
					_ = os.Remove(filepath.Join(c.destDir, "Project.tar"))
					continue
				}
				if !errors.Is(err, c.want) {
					t.Fatalf("archive=%v: err = %v, want %v", archive, err, c.want)
				}
			}
		})
	}
	if d := diffSnap(before, snapshot(t, src)); len(d) != 0 {
		t.Fatalf("source changed: %v", d)
	}
}

func TestCopyRefusesBadArguments(t *testing.T) {
	src := buildTree(t)
	destDir := tempDir(t)
	file := filepath.Join(destDir, "file")
	writeFile(t, file, []byte("x"), 0o644)
	cases := []struct{ name, src, dest string }{
		{"empty source", "", destDir},
		{"empty destination", src, ""},
		{"missing source", filepath.Join(src, "nope"), destDir},
		{"missing destination", src, filepath.Join(destDir, "nope")},
		{"destination is a file", src, file},
		{"drive root", string(filepath.Separator), destDir},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := Copy(context.Background(), c.src, c.dest, Options{}); err == nil {
				t.Fatal("Copy succeeded")
			}
		})
	}
	if got := names(t, destDir); !slices.Equal(got, []string{"file"}) {
		t.Fatalf("destination folder holds %v", got)
	}
}

func TestCopyRefusesWithoutFreeSpace(t *testing.T) {
	src := buildTree(t)
	destDir := tempDir(t)
	var asked string
	setVar(t, &freeSpace, func(p string) (fsutil.DiskSpace, error) {
		asked = p
		return fsutil.DiskSpace{Total: 1 << 40, Free: 4 << 20}, nil
	})
	for _, archive := range []bool{false, true} {
		_, err := Copy(context.Background(), src, destDir, Options{Archive: archive})
		if !errors.Is(err, ErrNotEnoughSpace) {
			t.Fatalf("err = %v, want ErrNotEnoughSpace", err)
		}
	}
	if asked != destDir {
		t.Fatalf("free space checked on %q, want %q", asked, destDir)
	}
	if got := names(t, destDir); len(got) != 0 {
		t.Fatalf("destination folder holds %v", got)
	}

	// Enough for the content but not the 5% + 10 MB margin.
	_, wantBytes := filesAndBytes(snapshot(t, src))
	setVar(t, &freeSpace, func(string) (fsutil.DiskSpace, error) {
		return fsutil.DiskSpace{Total: 1 << 40, Free: wantBytes + 1<<20}, nil
	})
	if _, err := Copy(context.Background(), src, destDir, Options{}); !errors.Is(err, ErrNotEnoughSpace) {
		t.Fatalf("margin: err = %v, want ErrNotEnoughSpace", err)
	}

	// When free space cannot be measured, the copy goes ahead with a note.
	setVar(t, &freeSpace, func(string) (fsutil.DiskSpace, error) {
		return fsutil.DiskSpace{}, errors.New("statfs unsupported")
	})
	res, err := Copy(context.Background(), src, destDir, Options{})
	if err != nil || !res.Verified {
		t.Fatalf("Copy: %v %v", err, res.Mismatches)
	}
	if len(res.Notes) != 1 || !strings.Contains(res.Notes[0], "free space") {
		t.Fatalf("Notes = %v", res.Notes)
	}
}

// ---------- verification of plain copies ----------

func TestVerifyDetectsTamperedContent(t *testing.T) {
	src := buildTree(t)
	res, err := Copy(context.Background(), src, tempDir(t), Options{})
	if err != nil || !res.Verified {
		t.Fatalf("Copy: %v %v", err, res.Mismatches)
	}

	// Change one byte, keeping the size, in a small and a large file.
	for _, rel := range []string{filepath.Join("a", "b", "c.txt"), "big.bin"} {
		p := filepath.Join(res.Dest, rel)
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		b[len(b)/2] ^= 0xff
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := Verify(context.Background(), &res); err != nil {
		t.Fatal(err)
	}
	if res.Verified {
		t.Fatal("tampered copy verified")
	}
	want := []string{"content differs: " + filepath.Join("a", "b", "c.txt"), "content differs: big.bin"}
	slices.Sort(res.Mismatches)
	if !slices.Equal(res.Mismatches, want) {
		t.Fatalf("Mismatches = %q, want %q", res.Mismatches, want)
	}

	// A source that changed after the copy is caught the same way.
	res2, err := Copy(context.Background(), src, tempDir(t), Options{})
	if err != nil || !res2.Verified {
		t.Fatal(err, res2.Mismatches)
	}
	writeFile(t, filepath.Join(src, "zero.txt"), []byte("now has data"), 0o644)
	if err := Verify(context.Background(), &res2); err != nil || res2.Verified || !hasMismatch(res2, "size differs: zero.txt") {
		t.Fatalf("changed source: %v %v", err, res2.Mismatches)
	}
}

func TestVerifyDetectsMissingExtraAndChanged(t *testing.T) {
	src := buildTree(t)
	res, err := Copy(context.Background(), src, tempDir(t), Options{})
	if err != nil || !res.Verified {
		t.Fatalf("Copy: %v %v", err, res.Mismatches)
	}
	d := func(rel string) string { return filepath.Join(res.Dest, filepath.FromSlash(rel)) }
	sep := string(filepath.Separator)
	steps := []func() error{
		func() error { return os.Remove(d("zero.txt")) },
		func() error { return os.Remove(d("a/empty")) },
		func() error { return os.WriteFile(d("extra.txt"), []byte("x"), 0o644) },
		func() error { return os.MkdirAll(d("extradir/inner"), 0o755) },
		func() error { return os.WriteFile(d(".DS_Store"), []byte("finder"), 0o644) },
		func() error {
			f, err := os.OpenFile(d("naïve 文件.txt"), os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				return err
			}
			_, err = f.WriteString("!")
			f.Close()
			return err
		},
		func() error {
			if err := os.Remove(d("link-rel")); err != nil {
				return err
			}
			return os.Symlink("elsewhere", d("link-rel"))
		},
		func() error {
			if err := os.Remove(d("bin/run.sh")); err != nil {
				return err
			}
			return os.Mkdir(d("bin/run.sh"), 0o755)
		},
	}
	for _, s := range steps {
		if err := s(); err != nil {
			t.Fatal(err)
		}
	}
	if err := Verify(context.Background(), &res); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"missing on destination: zero.txt",
		"missing on destination: " + filepath.Join("a", "empty") + sep,
		"extra on destination: extra.txt",
		"extra on destination: extradir" + sep,
		"size differs: naïve 文件.txt (12 bytes in source, 13 on destination)",
		fmt.Sprintf(`link target differs: link-rel (%q in source, "elsewhere" on destination)`, filepath.FromSlash("a/b/c.txt")),
		"type differs: " + filepath.Join("bin", "run.sh") + " (file in source, folder on destination)",
	}
	got := slices.Clone(res.Mismatches)
	slices.Sort(got)
	slices.Sort(want)
	if res.Verified || !slices.Equal(got, want) {
		t.Fatalf("Mismatches:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestVerifyMissingCopyAndBadArguments(t *testing.T) {
	src := buildTree(t)
	r := Result{Source: src, Dest: filepath.Join(tempDir(t), "Project")}
	if err := Verify(context.Background(), &r); err != nil {
		t.Fatal(err)
	}
	if r.Verified || !slices.Equal(r.Mismatches, []string{"missing on destination: Project"}) {
		t.Fatalf("Mismatches = %v", r.Mismatches)
	}
	r.Archive = true
	r.Dest += ".tar"
	if err := Verify(context.Background(), &r); err != nil || r.Verified || !slices.Equal(r.Mismatches, []string{"missing on destination: Project.tar"}) {
		t.Fatalf("archive: %v %v", err, r.Mismatches)
	}
	if err := Verify(context.Background(), nil); err == nil {
		t.Fatal("nil Result accepted")
	}
	empty := Result{Verified: true}
	if err := Verify(context.Background(), &empty); err == nil || empty.Verified {
		t.Fatal("empty Result accepted")
	}
}

func TestVerifyCapsMismatches(t *testing.T) {
	setVar(t, &maxMismatches, 2)
	src := filepath.Join(tempDir(t), "Many")
	for i := range 5 {
		writeFile(t, filepath.Join(src, fmt.Sprintf("f%d", i)), []byte("x"), 0o644)
	}
	res, err := Copy(context.Background(), src, tempDir(t), Options{})
	if err != nil || !res.Verified {
		t.Fatal(err, res.Mismatches)
	}
	for i := range 5 {
		if err := os.Remove(filepath.Join(res.Dest, fmt.Sprintf("f%d", i))); err != nil {
			t.Fatal(err)
		}
	}
	if err := Verify(context.Background(), &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Mismatches) != 3 || res.Mismatches[2] != "... and 3 more differences" || res.Verified {
		t.Fatalf("Mismatches = %q", res.Mismatches)
	}
}

// ---------- archive mode ----------

// readTar returns every entry of a .tar: name -> entry, plus names in order.
func readTar(t *testing.T, path string) (map[string]entry, []string) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	tr := tar.NewReader(f)
	out := map[string]entry{}
	var order []string
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		e := entry{}
		switch h.Typeflag {
		case tar.TypeDir:
			e.typ, e.perm, e.mtime = "dir", h.FileInfo().Mode().Perm(), h.ModTime.Unix()
		case tar.TypeSymlink:
			e.typ, e.link = "link", h.Linkname
		case tar.TypeReg:
			b, err := io.ReadAll(tr)
			if err != nil {
				t.Fatal(err)
			}
			e.typ, e.perm, e.size, e.sum, e.mtime = "file", h.FileInfo().Mode().Perm(), h.Size, sumBytes(b), h.ModTime.Unix()
		default:
			e.typ = "other"
		}
		if _, dup := out[h.Name]; dup {
			t.Fatalf("duplicate entry %q", h.Name)
		}
		out[h.Name] = e
		order = append(order, h.Name)
	}
	return out, order
}

func TestArchiveRoundTrip(t *testing.T) {
	src := buildTree(t)
	destDir := tempDir(t)
	before := snapshot(t, src)

	res, err := Copy(context.Background(), src, destDir, Options{Archive: true})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Verified || !res.Archive || res.Dest != filepath.Join(destDir, "Project.tar") {
		t.Fatalf("result: %+v", res)
	}
	wantFiles, wantBytes := filesAndBytes(before)
	if res.Files != wantFiles || res.Bytes != wantBytes {
		t.Fatalf("Files/Bytes = %d/%d, want %d/%d", res.Files, res.Bytes, wantFiles, wantBytes)
	}
	if got := names(t, destDir); !slices.Equal(got, []string{"Project.tar"}) {
		t.Fatalf("destination folder holds %v", got)
	}

	got, order := readTar(t, res.Dest)
	if order[0] != "Project/" {
		t.Fatalf("first entry %q, want the top folder", order[0])
	}
	// Translate the source snapshot into expected archive names.
	want := map[string]entry{}
	for rel, e := range before {
		name := "Project"
		if rel != "." {
			name += "/" + filepath.ToSlash(rel)
		}
		if e.typ == "dir" {
			name += "/"
		}
		want[name] = e
	}
	if d := diffSnap(want, got); len(d) != 0 {
		t.Fatalf("archive differs from source:\n%s", strings.Join(d, "\n"))
	}
	if d := diffSnap(before, snapshot(t, src)); len(d) != 0 {
		t.Fatalf("source changed: %v", d)
	}
}

// rewriteTar rebuilds the archive at path, letting edit change, drop (nil)
// or add entries.
func rewriteTar(t *testing.T, path string, edit func(h *tar.Header, data []byte) []tarEntry) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(bytes.NewReader(b))
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range edit(h, data) {
			e.h.Size = int64(len(e.data))
			if err := tw.WriteHeader(e.h); err != nil {
				t.Fatal(err)
			}
			if _, err := tw.Write(e.data); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

type tarEntry struct {
	h    *tar.Header
	data []byte
}

func keep(h *tar.Header, data []byte) []tarEntry { return []tarEntry{{h, data}} }

func TestArchiveVerifyDetectsTampering(t *testing.T) {
	src := buildTree(t)
	res, err := Copy(context.Background(), src, tempDir(t), Options{Archive: true})
	if err != nil || !res.Verified {
		t.Fatalf("Copy: %v %v", err, res.Mismatches)
	}
	pristine, err := os.ReadFile(res.Dest)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		tamper func(t *testing.T, path string)
		want   string
	}{
		{"flipped byte in raw file", func(t *testing.T, path string) {
			b := slices.Clone(pristine)
			i := bytes.Index(b, []byte("hello from c"))
			if i < 0 {
				t.Fatal("content not found in archive")
			}
			b[i] ^= 0x20
			if err := os.WriteFile(path, b, 0o644); err != nil {
				t.Fatal(err)
			}
		}, "content differs: " + filepath.Join("a", "b", "c.txt")},
		{"changed byte via rewrite", func(t *testing.T, path string) {
			rewriteTar(t, path, func(h *tar.Header, data []byte) []tarEntry {
				if h.Name == "Project/big.bin" {
					data = slices.Clone(data)
					data[len(data)-1] ^= 1
				}
				return keep(h, data)
			})
		}, "content differs: big.bin"},
		{"changed permissions", func(t *testing.T, path string) {
			rewriteTar(t, path, func(h *tar.Header, data []byte) []tarEntry {
				if h.Name == "Project/bin/run.sh" {
					h.Mode = 0o644
				}
				return keep(h, data)
			})
		}, fmt.Sprintf("permissions differ: %s (%04o in source, 0644 in archive)", filepath.Join("bin", "run.sh"), runShMode(t, src))},
		{"dropped entry", func(t *testing.T, path string) {
			rewriteTar(t, path, func(h *tar.Header, data []byte) []tarEntry {
				if h.Name == "Project/zero.txt" {
					return nil
				}
				return keep(h, data)
			})
		}, "missing from archive: zero.txt"},
		{"dropped folder", func(t *testing.T, path string) {
			rewriteTar(t, path, func(h *tar.Header, data []byte) []tarEntry {
				if strings.HasPrefix(h.Name, "Project/locked/") {
					return nil
				}
				return keep(h, data)
			})
		}, "missing from archive: locked" + string(filepath.Separator)},
		{"extra entry", func(t *testing.T, path string) {
			rewriteTar(t, path, func(h *tar.Header, data []byte) []tarEntry {
				out := keep(h, data)
				if h.Name == "Project/zero.txt" {
					out = append(out, tarEntry{&tar.Header{Name: "Project/extra.txt", Typeflag: tar.TypeReg, Mode: 0o644}, []byte("x")})
				}
				return out
			})
		}, "extra in archive (not in source): extra.txt"},
		{"duplicate entry", func(t *testing.T, path string) {
			rewriteTar(t, path, func(h *tar.Header, data []byte) []tarEntry {
				if h.Name == "Project/zero.txt" {
					h2 := *h
					return []tarEntry{{h, data}, {&h2, data}}
				}
				return keep(h, data)
			})
		}, "appears more than once in the archive: zero.txt"},
		{"changed link target", func(t *testing.T, path string) {
			rewriteTar(t, path, func(h *tar.Header, data []byte) []tarEntry {
				if h.Name == "Project/link-rel" {
					h.Linkname = "elsewhere"
				}
				return keep(h, data)
			})
		}, "link target differs: link-rel"},
		{"entry outside the top folder", func(t *testing.T, path string) {
			rewriteTar(t, path, func(h *tar.Header, data []byte) []tarEntry {
				out := keep(h, data)
				if h.Name == "Project/zero.txt" {
					out = append(out, tarEntry{&tar.Header{Name: "Project/../escape", Typeflag: tar.TypeReg, Mode: 0o644}, nil})
					out = append(out, tarEntry{&tar.Header{Name: "Other/x", Typeflag: tar.TypeReg, Mode: 0o644}, nil})
				}
				return out
			})
		}, "unexpected entry in archive"},
		{"entry inside a link", func(t *testing.T, path string) {
			rewriteTar(t, path, func(h *tar.Header, data []byte) []tarEntry {
				out := keep(h, data)
				if h.Name == "Project/link-dir" {
					out = append(out, tarEntry{&tar.Header{Name: "Project/link-dir/b/c.txt", Typeflag: tar.TypeReg, Mode: 0o644}, []byte("hello from c")})
				}
				return out
			})
		}, "unexpected entry in archive (its folder is not in the archive before it): " + filepath.Join("link-dir", "b", "c.txt")},
		{"type changed", func(t *testing.T, path string) {
			rewriteTar(t, path, func(h *tar.Header, data []byte) []tarEntry {
				if h.Name == "Project/zero.txt" {
					return []tarEntry{{&tar.Header{Name: "Project/zero.txt/", Typeflag: tar.TypeDir, Mode: 0o755}, nil}}
				}
				return keep(h, data)
			})
		}, "type differs: zero.txt"},
		{"truncated archive", func(t *testing.T, path string) {
			i := bytes.Index(pristine, bigContent[:64])
			if i < 0 {
				t.Fatal("content not found in archive")
			}
			if err := os.WriteFile(path, pristine[:i+1000], 0o644); err != nil {
				t.Fatal(err)
			}
		}, "archive is damaged or incomplete: Project.tar"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := res
			r.Dest = filepath.Join(tempDir(t), "Project.tar")
			if err := os.WriteFile(r.Dest, pristine, 0o644); err != nil {
				t.Fatal(err)
			}
			if err := Verify(context.Background(), &r); err != nil || !r.Verified {
				t.Fatalf("pristine copy: %v %v", err, r.Mismatches)
			}
			c.tamper(t, r.Dest)
			if err := Verify(context.Background(), &r); err != nil {
				t.Fatal(err)
			}
			if r.Verified || !hasMismatch(r, c.want) {
				t.Fatalf("Mismatches = %q, want one starting %q", r.Mismatches, c.want)
			}
		})
	}
}

// ---------- NeedsArchive ----------

func TestNeedsArchive(t *testing.T) {
	plainTree := filepath.Join(tempDir(t), "Docs")
	writeFile(t, filepath.Join(plainTree, "a.txt"), []byte("a"), 0o644)
	writeFile(t, filepath.Join(plainTree, "sub", "b.txt"), []byte("b"), 0o600)
	fullTree := buildTree(t) // 3 links, 1 executable

	t.Run("plain tree needs nothing and writes nothing", func(t *testing.T) {
		destDir := tempDir(t)
		called := false
		setVar(t, &probeFn, func(string, wants) (destCaps, error) {
			called = true
			return destCaps{}, nil
		})
		if ok, why := NeedsArchive(plainTree, destDir); ok || why != "" {
			t.Fatalf("NeedsArchive = %v %q", ok, why)
		}
		if called {
			t.Fatal("probed the destination for a tree without links or executables")
		}
	})

	t.Run("real probe on a normal folder", func(t *testing.T) {
		destDir := tempDir(t)
		ok, why := NeedsArchive(fullTree, destDir)
		if runtime.GOOS != "windows" && (ok || why != "") {
			t.Fatalf("NeedsArchive = %v %q", ok, why)
		}
		if got := names(t, destDir); len(got) != 0 {
			t.Fatalf("probe left %v behind", got)
		}
	})

	cases := []struct {
		name string
		caps destCaps
		want string
	}{
		{"neither", destCaps{}, "the destination drive's format can't store symbolic links (found 3) or file permissions (found 1 executable), so askclean will pack it into one .tar archive that keeps them"},
		{"no links", destCaps{perms: true}, "the destination drive's format can't store symbolic links (found 3), so askclean will pack it into one .tar archive that keeps them"},
		{"no permissions", destCaps{symlinks: true}, "the destination drive's format can't store file permissions (found 1 executable), so askclean will pack it into one .tar archive that keeps them"},
		{"both fine", destCaps{symlinks: true, perms: true}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if runtime.GOOS == "windows" {
				t.Skip("Windows files have no executable bits, so there are no permissions to keep")
			}
			var gotLinks, gotPerms bool
			setVar(t, &probeFn, func(_ string, w wants) (destCaps, error) {
				gotLinks, gotPerms = w.links, w.perms
				return c.caps, nil
			})
			ok, why := NeedsArchive(fullTree, tempDir(t))
			if ok != (c.want != "") || why != c.want {
				t.Fatalf("NeedsArchive = %v %q, want %q", ok, why, c.want)
			}
			if !gotLinks || !gotPerms {
				t.Fatalf("probe asked links=%v perms=%v", gotLinks, gotPerms)
			}
		})
	}

	t.Run("probe failure means no opinion", func(t *testing.T) {
		if ok, why := NeedsArchive(fullTree, filepath.Join(tempDir(t), "missing")); ok || why != "" {
			t.Fatalf("NeedsArchive = %v %q", ok, why)
		}
		if ok, _ := NeedsArchive(filepath.Join(tempDir(t), "nope"), tempDir(t)); ok {
			t.Fatal("missing source needs an archive")
		}
	})

	t.Run("single executable file", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("Windows files have no executable bits")
		}
		exe := filepath.Join(tempDir(t), "tool")
		writeFile(t, exe, []byte("#!/bin/sh\n"), 0o755)
		setVar(t, &probeFn, func(_ string, w wants) (destCaps, error) {
			if w.links || !w.perms {
				t.Fatalf("probe asked %+v", w)
			}
			return destCaps{}, nil // the drive keeps neither
		})
		// Only what the source actually has is mentioned.
		want := "the destination drive's format can't store file permissions (found 1 executable), so askclean will pack it into one .tar archive that keeps them"
		if ok, why := NeedsArchive(exe, tempDir(t)); !ok || why != want {
			t.Fatalf("NeedsArchive = %v %q", ok, why)
		}
	})
}

func TestProbeCleansUp(t *testing.T) {
	destDir := tempDir(t)
	writeFile(t, filepath.Join(destDir, "theirs.txt"), []byte("untouched"), 0o644)
	caps, err := probe(destDir, wants{links: true, perms: true, attrs: true, cases: true})
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && (!caps.symlinks || !caps.perms) {
		t.Fatalf("a normal temp folder should keep links and permissions: %+v", caps)
	}
	if got := names(t, destDir); !slices.Equal(got, []string{"theirs.txt"}) {
		t.Fatalf("destination folder holds %v", got)
	}
	if _, err := probe(filepath.Join(destDir, "missing"), wants{links: true}); err == nil {
		t.Fatal("probe of a missing folder succeeded")
	}
}

// ---------- cancellation and failures clean up ----------

func TestCopyCancelRemovesPartial(t *testing.T) {
	setVar(t, &progressEvery, 0)
	src := filepath.Join(tempDir(t), "Videos")
	for i := range 4 {
		writeFile(t, filepath.Join(src, fmt.Sprintf("v%d.bin", i)), bigContent, 0o644)
	}
	single := filepath.Join(src, "v0.bin")

	for _, tc := range []struct {
		name    string
		src     string
		archive bool
	}{
		{"plain folder", src, false},
		{"archive", src, true},
		{"single file", single, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			destDir := tempDir(t)
			writeFile(t, filepath.Join(destDir, "theirs.txt"), []byte("untouched"), 0o644)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			res, err := Copy(ctx, tc.src, destDir, Options{
				Archive: tc.archive,
				Progress: func(done, total int64) {
					if done > 2<<20 {
						cancel()
					}
				},
			})
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("err = %v, want context.Canceled", err)
			}
			if res.Dest != "" || res.Verified {
				t.Fatalf("result claims a copy: %+v", res)
			}
			if got := names(t, destDir); !slices.Equal(got, []string{"theirs.txt"}) {
				t.Fatalf("destination folder holds %v", got)
			}
			if b, _ := os.ReadFile(filepath.Join(destDir, "theirs.txt")); string(b) != "untouched" {
				t.Fatal("pre-existing file changed")
			}
		})
	}

	t.Run("already cancelled", func(t *testing.T) {
		destDir := tempDir(t)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := Copy(ctx, src, destDir, Options{}); !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v", err)
		}
		if got := names(t, destDir); len(got) != 0 {
			t.Fatalf("destination folder holds %v", got)
		}
	})

	t.Run("cancelled while verifying keeps the finished copy", func(t *testing.T) {
		for _, archive := range []bool{false, true} {
			destDir := tempDir(t)
			ctx, cancel := context.WithCancel(context.Background())
			res, err := Copy(ctx, src, destDir, Options{
				Archive: archive,
				OnPhase: func(p Phase) {
					if p == PhaseVerify {
						cancel()
					}
				},
			})
			cancel()
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("err = %v", err)
			}
			if res.Dest == "" || res.Verified || !fsutil.Exists(res.Dest) {
				t.Fatalf("result: %+v", res)
			}
			if err := Verify(context.Background(), &res); err != nil || !res.Verified {
				t.Fatalf("Verify afterwards: %v %v", err, res.Mismatches)
			}
		}
	})
}

func TestCopyFailedRenameRemovesPartial(t *testing.T) {
	src := buildTree(t) // includes a read-only folder, which cleanup must handle
	setVar(t, &renameFn, func(from, to string) error {
		if !strings.HasSuffix(from, partialSuffix) {
			t.Errorf("renaming %q, which is not a partial copy", from)
		}
		return errors.New("simulated rename failure")
	})
	for _, tc := range []struct {
		name    string
		src     string
		archive bool
	}{
		{"folder", src, false},
		{"archive", src, true},
		{"file", filepath.Join(src, "big.bin"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			destDir := tempDir(t)
			_, err := Copy(context.Background(), tc.src, destDir, Options{Archive: tc.archive})
			if err == nil || !strings.Contains(err.Error(), "simulated rename failure") {
				t.Fatalf("err = %v", err)
			}
			if got := names(t, destDir); len(got) != 0 {
				t.Fatalf("destination folder holds %v", got)
			}
		})
	}
}

func TestRenameNoReplace(t *testing.T) {
	dir := tempDir(t)
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	writeFile(t, a, []byte("A"), 0o644)
	writeFile(t, b, []byte("B"), 0o644)
	emptyDir := filepath.Join(dir, "empty")
	if err := os.Mkdir(emptyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	srcDir := filepath.Join(dir, "srcdir")
	writeFile(t, filepath.Join(srcDir, "x"), []byte("x"), 0o644)

	for name, fn := range map[string]func(string, string) error{"native": renameNoReplace, "fallback": renameCheck} {
		t.Run(name, func(t *testing.T) {
			if err := fn(a, b); !errors.Is(err, fs.ErrExist) {
				t.Fatalf("file onto file: err = %v", err)
			}
			if err := fn(srcDir, emptyDir); !errors.Is(err, fs.ErrExist) {
				t.Fatalf("folder onto empty folder: err = %v", err)
			}
			if got, _ := os.ReadFile(b); string(got) != "B" {
				t.Fatal("target was replaced")
			}
			if !fsutil.Exists(a) || !fsutil.Exists(filepath.Join(srcDir, "x")) || !fsutil.Exists(emptyDir) {
				t.Fatal("something vanished")
			}
			c := filepath.Join(dir, "c-"+name)
			if err := fn(a, c); err != nil {
				t.Fatal(err)
			}
			if err := fn(c, a); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// ---------- progress, helpers ----------

func TestProgressBothPasses(t *testing.T) {
	setVar(t, &progressEvery, 0)
	src := buildTree(t)
	type call struct {
		phase       Phase
		done, total int64
	}
	var calls []call
	var phase Phase
	res, err := Copy(context.Background(), src, tempDir(t), Options{
		OnPhase:  func(p Phase) { phase = p },
		Progress: func(done, total int64) { calls = append(calls, call{phase, done, total}) },
	})
	if err != nil || !res.Verified {
		t.Fatal(err, res.Mismatches)
	}
	for _, p := range []Phase{PhaseCopy, PhaseVerify} {
		var got []call
		for _, c := range calls {
			if c.phase == p {
				got = append(got, c)
			}
		}
		if len(got) < 3 {
			t.Fatalf("%s: only %d progress calls", p, len(got))
		}
		if got[0].done != 0 || got[len(got)-1].done != res.Bytes || got[len(got)-1].total != res.Bytes {
			t.Fatalf("%s: first %+v last %+v, want 0 .. %d", p, got[0], got[len(got)-1], res.Bytes)
		}
		for i := 1; i < len(got); i++ {
			if got[i].done < got[i-1].done || got[i].total != res.Bytes {
				t.Fatalf("%s: progress went from %+v to %+v", p, got[i-1], got[i])
			}
		}
	}

	// VerifyProgress measures the total itself.
	var last [2]int64
	if err := VerifyProgress(context.Background(), &res, func(d, tot int64) { last = [2]int64{d, tot} }); err != nil || !res.Verified {
		t.Fatal(err, res.Mismatches)
	}
	if last != [2]int64{res.Bytes, res.Bytes} {
		t.Fatalf("last VerifyProgress call %v, want %d", last, res.Bytes)
	}
}

func TestLeftovers(t *testing.T) {
	dir := tempDir(t)
	for _, n := range []string{"Photos.123.askclean-partial", ".askclean-probe-42", "Photos", "notes.txt"} {
		writeFile(t, filepath.Join(dir, n), nil, 0o644)
	}
	got, err := Leftovers(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(dir, ".askclean-probe-42"), filepath.Join(dir, "Photos.123.askclean-partial")}
	if !slices.Equal(got, want) {
		t.Fatalf("Leftovers = %v, want %v", got, want)
	}
	if _, err := Leftovers(filepath.Join(dir, "missing")); err == nil {
		t.Fatal("missing folder accepted")
	}
}

func TestStagingPattern(t *testing.T) {
	cases := []struct{ name, want string }{
		{"Photos", "Photos.*.askclean-partial"},
		{"a*b.tar", "a*b.tar.*.askclean-partial"},
	}
	for _, c := range cases {
		if got := stagingPattern(c.name); got != c.want {
			t.Errorf("stagingPattern(%q) = %q, want %q", c.name, got, c.want)
		}
	}
	long := strings.Repeat("é", 125) // 250 bytes
	p := stagingPattern(long)
	prefix := strings.TrimSuffix(p, ".*"+partialSuffix)
	if len(prefix) > 200 || !utf8.ValidString(prefix) || !strings.HasPrefix(long, prefix) {
		t.Fatalf("bad prefix %q (%d bytes)", prefix, len(prefix))
	}
	if len(p) > 255 {
		t.Fatalf("pattern too long: %d", len(p))
	}
}

func TestClassify(t *testing.T) {
	cases := []struct {
		mode fs.FileMode
		want kind
	}{
		{0o644, kindFile},
		{fs.ModeDir | 0o755, kindDir},
		{fs.ModeSymlink | 0o777, kindSymlink},
		{fs.ModeDir | fs.ModeIrregular, kindIrregular}, // e.g. a Windows junction
		{fs.ModeIrregular, kindIrregular},
		{fs.ModeNamedPipe, kindSpecial},
		{fs.ModeSocket, kindSpecial},
		{fs.ModeDevice | fs.ModeCharDevice, kindSpecial},
	}
	for _, c := range cases {
		if got := classify(c.mode); got != c.want {
			t.Errorf("classify(%v) = %v, want %v", c.mode, got, c.want)
		}
	}
}

func TestOpenFreshReadsContent(t *testing.T) {
	p := filepath.Join(tempDir(t), "f")
	writeFile(t, p, bigContent, 0o644)
	info, err := os.Lstat(p)
	if err != nil {
		t.Fatal(err)
	}
	f, err := openFresh(p, info)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	if err != nil || !bytes.Equal(b, bigContent) {
		t.Fatalf("read %d bytes, err %v", len(b), err)
	}

	// A different file under the same name (swapped after listing) is refused.
	other := filepath.Join(filepath.Dir(p), "other")
	writeFile(t, other, []byte("other"), 0o644)
	oi, _ := os.Lstat(other)
	if _, err := openSource(p, oi); err == nil {
		t.Fatal("opened a file that is not the one listed")
	}
	// A link is never followed.
	l := filepath.Join(filepath.Dir(p), "link")
	symlink(t, p, l)
	if f, err := openSource(l, nil); err == nil {
		f.Close()
		t.Fatal("opened through a symbolic link")
	}
}

func TestErrorHelpers(t *testing.T) {
	pe := func(err error) error { return &fs.PathError{Op: "open", Path: "/x", Err: err} }
	cases := []struct {
		name    string
		err     error
		is      error
		contain string
	}{
		{"cancel passes through", writeErr("a", context.Canceled), context.Canceled, "context canceled"},
		{"deadline passes through", createErr("a", context.DeadlineExceeded), context.DeadlineExceeded, "deadline"},
		{"exists means a name clash", createErr("A.txt", pe(fs.ErrExist)), fs.ErrExist, "same name as another item"},
		{"other create error", createErr("a.txt", pe(fs.ErrPermission)), fs.ErrPermission, "copying a.txt"},
		{"link error hints at archive mode", linkErr("l", pe(fs.ErrPermission)), fs.ErrPermission, "archive mode keeps them"},
		{"link cancel passes through", linkErr("l", context.Canceled), context.Canceled, "canceled"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if !errors.Is(c.err, c.is) || !strings.Contains(c.err.Error(), c.contain) {
				t.Fatalf("got %v", c.err)
			}
		})
	}
}

func TestMetaNotes(t *testing.T) {
	var m metaResult
	if n := m.notes(); len(n) != 0 {
		t.Fatalf("notes = %v", n)
	}
	info, err := os.Lstat(tempDir(t))
	if err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(tempDir(t), "gone")
	m.setMeta(missing, info)
	m.setMeta(missing, info)
	want := []string{
		"could not keep the permissions of 2 items (the destination drive may not store them)",
		"could not keep the modification time of 2 items",
	}
	if got := m.notes(); !slices.Equal(got, want) {
		t.Fatalf("notes = %q", got)
	}
}

func TestDescribeAndSkipNote(t *testing.T) {
	cases := []struct {
		mode       fs.FileMode
		describe   string
		skipSuffix string
	}{
		{fs.ModeSocket, "socket", " (socket)"},
		{fs.ModeNamedPipe, "named pipe", " (named pipe)"},
		{fs.ModeDevice, "device file", " (device file)"},
		{fs.ModeIrregular, "unusual file type", " (unusual file type; not copied)"},
		{fs.ModeSymlink, "symbolic link", " (symbolic link)"},
		{fs.ModeDir, "folder", " (folder)"},
		{0, "file", " (file)"},
	}
	for _, c := range cases {
		if got := describeMode(c.mode); got != c.describe {
			t.Errorf("describeMode(%v) = %q", c.mode, got)
		}
		if got := skipNote("x", c.mode); got != "x"+c.skipSuffix {
			t.Errorf("skipNote(%v) = %q", c.mode, got)
		}
	}
}

// runShMode is the permission bits of bin/run.sh in a tree from buildTree:
// 0755 on Unix, 0666 on Windows, which has no executable bits.
func runShMode(t *testing.T, src string) fs.FileMode {
	t.Helper()
	fi, err := os.Lstat(filepath.Join(src, "bin", "run.sh"))
	if err != nil {
		t.Fatal(err)
	}
	return fi.Mode().Perm()
}
