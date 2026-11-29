package move

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// testAttrName is an attribute name a test may set on this system.
func testAttrName(suffix string) string {
	switch runtime.GOOS {
	case "linux", "freebsd":
		return "user.askclean.test" + suffix
	case "windows":
		return "askclean.test" + suffix
	}
	return "org.askclean.test" + suffix
}

// markerAttrName is this system's "downloaded from" attribute (attrMarker).
func markerAttrName() string {
	switch runtime.GOOS {
	case "linux", "freebsd":
		return "user.xdg.origin.url"
	case "windows":
		return "Zone.Identifier"
	}
	return "com.apple.quarantine"
}

// putAttr sets an attribute, or skips the test when the drive holding the
// test folders stores none.
func putAttr(t *testing.T, path, name string, value []byte) {
	t.Helper()
	if err := setAttr(path, name, value); err != nil {
		t.Skipf("extended attributes not available here: %v", err)
	}
}

// attrsOf reads every attribute askclean copies from path.
func attrsOf(t *testing.T, path string, k kind) map[string][]byte {
	t.Helper()
	list, err := readAttrs(path, k)
	if err != nil {
		t.Fatal(err)
	}
	return attrMap(list)
}

// attrTree builds "Tagged" with data attributes on the top folder, a
// subfolder, a file with content and an empty file whose only data lives
// in an attribute (like a resource-fork-only file on macOS).
func attrTree(t *testing.T) (root string, want map[string]map[string][]byte) {
	t.Helper()
	root = filepath.Join(tempDir(t), "Tagged")
	writeFile(t, filepath.Join(root, "photo.txt"), []byte("hello"), 0o644)
	writeFile(t, filepath.Join(root, "forkonly"), nil, 0o644)
	if err := os.Mkdir(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	binary := []byte{0, 1, 2, 0, 0xff, '=', '\n'}
	big := bytes.Repeat([]byte("resource fork "), 100) // small enough for ext4's one block per file
	want = map[string]map[string][]byte{
		".":         {testAttrName(".top"): []byte("top folder")},
		"sub":       {testAttrName(".dir"): []byte("a folder tag")},
		"photo.txt": {testAttrName(".tags"): []byte("Red\n6"), testAttrName(".bin"): binary},
		"forkonly":  {testAttrName(".fork"): big},
	}
	for rel, attrs := range want {
		for n, v := range attrs {
			putAttr(t, filepath.Join(root, rel), n, v)
		}
	}
	return root, want
}

// checkAttrs fails unless every attribute in want is at the copy under dest.
func checkAttrs(t *testing.T, dest string, want map[string]map[string][]byte) {
	t.Helper()
	for rel, attrs := range want {
		p := filepath.Join(dest, rel)
		fi, err := os.Lstat(p)
		if err != nil {
			t.Fatal(err)
		}
		got := attrsOf(t, p, classify(fi.Mode()))
		for n, v := range attrs {
			if !bytes.Equal(got[n], v) {
				t.Errorf("%s: attribute %s = %q, want %q", rel, n, got[n], v)
			}
		}
	}
}

// TestCopyKeepsAttributes is the regression test for attributes (Finder
// tags, resource forks, Windows data streams) being dropped while the copy
// was reported as verified.
func TestCopyKeepsAttributes(t *testing.T) {
	src, want := attrTree(t)

	res, err := Copy(context.Background(), src, tempDir(t), Options{})
	if err != nil || !res.Verified {
		t.Fatalf("Copy: %v %v", err, res.Mismatches)
	}
	checkAttrs(t, res.Dest, want)

	// A single file keeps its attributes too.
	res, err = Copy(context.Background(), filepath.Join(src, "forkonly"), tempDir(t), Options{})
	if err != nil || !res.Verified {
		t.Fatalf("Copy of one file: %v %v", err, res.Mismatches)
	}
	checkAttrs(t, res.Dest, map[string]map[string][]byte{".": want["forkonly"]})

	// The archive stores them as SCHILY.xattr PAX records.
	res, err = Copy(context.Background(), src, tempDir(t), Options{Archive: true})
	if err != nil || !res.Verified {
		t.Fatalf("archive Copy: %v %v", err, res.Mismatches)
	}
	recs := tarPAX(t, res.Dest)
	for rel, attrs := range want {
		name := "Tagged"
		if rel != "." {
			name += "/" + rel
		}
		if rel == "." || rel == "sub" {
			name += "/"
		}
		for n, v := range attrs {
			if got, ok := recs[name][paxAttrPrefix+n]; !ok || got != string(v) {
				t.Errorf("archive entry %s: record for %s = %q (present %v), want %q", name, n, got, ok, v)
			}
		}
	}
}

// tarPAX returns every entry's PAX records.
func tarPAX(t *testing.T, path string) map[string]map[string]string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(bytes.NewReader(b))
	out := map[string]map[string]string{}
	for {
		h, err := tr.Next()
		if err != nil {
			break
		}
		out[h.Name] = h.PAXRecords
	}
	return out
}

func TestVerifyDetectsAttributeChanges(t *testing.T) {
	src, _ := attrTree(t)
	tags, bin, fork := testAttrName(".tags"), testAttrName(".bin"), testAttrName(".fork")

	t.Run("plain", func(t *testing.T) {
		res, err := Copy(context.Background(), src, tempDir(t), Options{})
		if err != nil || !res.Verified {
			t.Fatalf("Copy: %v %v", err, res.Mismatches)
		}
		// The same content without its attributes, and a changed one.
		photo := filepath.Join(res.Dest, "photo.txt")
		if err := os.Remove(photo); err != nil {
			t.Fatal(err)
		}
		writeFile(t, photo, []byte("hello"), 0o644)
		putAttr(t, filepath.Join(res.Dest, "forkonly"), fork, []byte("changed"))
		if err := Verify(context.Background(), &res); err != nil {
			t.Fatal(err)
		}
		if res.Verified ||
			!hasMismatch(res, attrWord+" missing on destination: photo.txt ("+bin+")") ||
			!hasMismatch(res, attrWord+" missing on destination: photo.txt ("+tags+")") ||
			!hasMismatch(res, attrWord+" differs: forkonly ("+fork+")") ||
			len(res.Mismatches) != 3 {
			t.Fatalf("Verified=%v Mismatches=%q", res.Verified, res.Mismatches)
		}
	})

	t.Run("archive", func(t *testing.T) {
		res, err := Copy(context.Background(), src, tempDir(t), Options{Archive: true})
		if err != nil || !res.Verified {
			t.Fatalf("Copy: %v %v", err, res.Mismatches)
		}
		rewriteTar(t, res.Dest, func(h *tar.Header, data []byte) []tarEntry {
			if h.Name == "Tagged/sub/" {
				delete(h.PAXRecords, paxAttrPrefix+testAttrName(".dir"))
				delete(h.Xattrs, testAttrName(".dir")) // the reader fills both
			}
			return keep(h, data)
		})
		if err := Verify(context.Background(), &res); err != nil {
			t.Fatal(err)
		}
		if res.Verified || !hasMismatch(res, attrWord+" missing in archive: sub ("+testAttrName(".dir")+")") {
			t.Fatalf("Verified=%v Mismatches=%q", res.Verified, res.Mismatches)
		}
	})
}

// TestCopyFailsWhenDriveRefusesAttributes: an attribute that holds data and
// does not stick at the destination stops the copy (nothing is left
// behind); a "downloaded from" marker that does not stick only gives a note.
func TestCopyFailsWhenDriveRefusesAttributes(t *testing.T) {
	src, _ := attrTree(t)
	refuse := errors.New("operation not supported")
	setVar(t, &setAttrFn, func(string, string, []byte) error { return refuse })
	for _, one := range []bool{false, true} {
		destDir := tempDir(t)
		from := src
		if one {
			from = filepath.Join(src, "photo.txt")
		}
		res, err := Copy(context.Background(), from, destDir, Options{})
		if err == nil || !strings.Contains(err.Error(), "can't keep the "+attrsWord) || !errors.Is(err, refuse) {
			t.Fatalf("one=%v: err = %v", one, err)
		}
		if res.Verified || res.Dest != "" {
			t.Fatalf("one=%v: result %+v", one, res)
		}
		if got := names(t, destDir); len(got) != 0 {
			t.Fatalf("one=%v: destination folder holds %v", one, got)
		}
	}
}

func TestCopyMarkerAttributeOnlyNoted(t *testing.T) {
	src := filepath.Join(tempDir(t), "Downloads-old")
	f := filepath.Join(src, "setup.zip")
	writeFile(t, f, []byte("zip"), 0o644)
	putAttr(t, f, markerAttrName(), []byte("0083;00000000;askclean-test;"))
	marker := markerAttrName()
	setVar(t, &setAttrFn, func(p, n string, v []byte) error {
		if n == marker {
			return errors.New("operation not supported")
		}
		return setAttr(p, n, v)
	})
	res, err := Copy(context.Background(), src, tempDir(t), Options{})
	if err != nil || !res.Verified {
		t.Fatalf("Copy: %v %v", err, res.Mismatches)
	}
	if !slices.ContainsFunc(res.Notes, func(n string) bool { return strings.Contains(n, "where 1 item was downloaded from") }) {
		t.Fatalf("Notes = %q", res.Notes)
	}
}

func TestNeedsArchiveForAttributes(t *testing.T) {
	src, _ := attrTree(t)
	var asked wants
	setVar(t, &probeFn, func(_ string, w wants) (destCaps, error) {
		asked = w
		return destCaps{attrs: false}, nil
	})
	ok, why := NeedsArchive(src, tempDir(t))
	if !asked.attrs || asked.links || asked.perms || asked.cases {
		t.Fatalf("probe asked %+v", asked)
	}
	if !ok || !strings.Contains(why, attrsNeedWord) || !strings.Contains(why, "found on 4 items") {
		t.Fatalf("NeedsArchive = %v, %q", ok, why)
	}

	setVar(t, &probeFn, func(string, wants) (destCaps, error) { return destCaps{attrs: true}, nil })
	if ok, why := NeedsArchive(src, tempDir(t)); ok {
		t.Fatalf("drive that keeps attributes: %v %q", ok, why)
	}

	// A marker alone never asks for an archive.
	plain := filepath.Join(tempDir(t), "dl")
	writeFile(t, filepath.Join(plain, "a.zip"), []byte("zip"), 0o644)
	putAttr(t, filepath.Join(plain, "a.zip"), markerAttrName(), []byte("0083;00000000;askclean-test;"))
	called := false
	setVar(t, &probeFn, func(string, wants) (destCaps, error) { called = true; return destCaps{}, nil })
	if ok, _ := NeedsArchive(plain, tempDir(t)); ok || called {
		t.Fatalf("marker only: NeedsArchive = %v, probe called %v", ok, called)
	}
}

func TestProbeTestsAttributes(t *testing.T) {
	// The test folders' drive keeps attributes (putAttr skips otherwise).
	p := filepath.Join(tempDir(t), "f")
	writeFile(t, p, nil, 0o644)
	putAttr(t, p, testAttrName(""), []byte("x"))

	destDir := tempDir(t)
	caps, err := probe(destDir, wants{attrs: true})
	if err != nil || !caps.attrs {
		t.Fatalf("probe = %+v, %v", caps, err)
	}
	if got := names(t, destDir); len(got) != 0 {
		t.Fatalf("probe left %v", got)
	}
}

func TestPaxAttrsLimits(t *testing.T) {
	if _, err := paxAttrs([]attr{{"bad=name", nil}}); err == nil {
		t.Fatal("name with = accepted")
	}
	if _, err := paxAttrs([]attr{{"a", make([]byte, maxArchiveAttrs)}}); !errors.Is(err, errArchiveAttrsTooBig) {
		t.Fatalf("err = %v", err)
	}
	recs, err := paxAttrs([]attr{{"a", []byte{0, 1}}})
	if err != nil || recs[paxAttrPrefix+"a"] != "\x00\x01" {
		t.Fatalf("recs = %q, %v", recs, err)
	}
}

// TestArchiveRefusesHugeAttributes: an item whose attributes do not fit in
// an archive entry is refused before anything is written.
func TestArchiveRefusesHugeAttributes(t *testing.T) {
	src := filepath.Join(tempDir(t), "Huge")
	writeFile(t, filepath.Join(src, "f"), []byte("x"), 0o644)
	putAttr(t, filepath.Join(src, "f"), testAttrName(".big"), bytes.Repeat([]byte{'x'}, maxArchiveAttrs+1))
	destDir := tempDir(t)
	if _, err := Copy(context.Background(), src, destDir, Options{Archive: true}); !errors.Is(err, errArchiveAttrsTooBig) {
		t.Fatalf("err = %v", err)
	}
	if got := names(t, destDir); len(got) != 0 {
		t.Fatalf("destination folder holds %v", got)
	}
}
