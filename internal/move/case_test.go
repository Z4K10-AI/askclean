package move

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFoldCase(t *testing.T) {
	same := [][2]string{
		{"Makefile", "makefile"},
		{"IMG_001.JPG", "img_001.jpg"},
		{"ÉTÉ.txt", "été.txt"},
		{"ΣΊΣΥΦΟΣ", "σίσυφος"},
		{"Kelvin", "Kelvin"}, // KELVIN SIGN folds to k
	}
	for _, p := range same {
		if foldCase(p[0]) != foldCase(p[1]) {
			t.Errorf("foldCase(%q) != foldCase(%q)", p[0], p[1])
		}
	}
	different := [][2]string{{"a.txt", "b.txt"}, {"a.txt", "a.txt "}, {"file1", "file2"}}
	for _, p := range different {
		if foldCase(p[0]) == foldCase(p[1]) {
			t.Errorf("foldCase(%q) == foldCase(%q)", p[0], p[1])
		}
	}
}

// caseSensitiveDir returns a test folder whose drive keeps "a" and "A"
// apart, or skips the test.
func caseSensitiveDir(t *testing.T) string {
	t.Helper()
	d := tempDir(t)
	writeFile(t, filepath.Join(d, "probe"), nil, 0o644)
	if _, err := os.Lstat(filepath.Join(d, "PROBE")); err == nil {
		t.Skip("the test folders' drive ignores upper and lower case")
	}
	return d
}

// TestNeedsArchiveCaseClash is the regression test for names that differ
// only in case (from Linux or case-sensitive APFS) making a move to a
// drive that ignores case fail, with advice to use an archive mode nobody
// could choose: NeedsArchive now asks for the archive itself.
func TestNeedsArchiveCaseClash(t *testing.T) {
	src := filepath.Join(caseSensitiveDir(t), "Photos")
	writeFile(t, filepath.Join(src, "2020", "IMG_001.JPG"), []byte("one"), 0o644)
	writeFile(t, filepath.Join(src, "2020", "img_001.jpg"), []byte("two"), 0o644)
	writeFile(t, filepath.Join(src, "other.txt"), []byte("three"), 0o644)

	var asked wants
	setVar(t, &probeFn, func(_ string, w wants) (destCaps, error) {
		asked = w
		return destCaps{caseSensitive: false}, nil
	})
	ok, why := NeedsArchive(src, tempDir(t))
	if !asked.cases || asked.links || asked.perms || asked.attrs {
		t.Fatalf("probe asked %+v", asked)
	}
	if !ok || !strings.Contains(why, "differ only in upper and lower case (found 1 pair") ||
		!strings.Contains(why, `"IMG_001.JPG" and "img_001.jpg"`) {
		t.Fatalf("NeedsArchive = %v, %q", ok, why)
	}

	// The archive keeps both, and verifies.
	res, err := Copy(context.Background(), src, tempDir(t), Options{Archive: true})
	if err != nil || !res.Verified || res.Files != 3 {
		t.Fatalf("Copy: %v %+v", err, res)
	}

	setVar(t, &probeFn, func(string, wants) (destCaps, error) { return destCaps{caseSensitive: true}, nil })
	if ok, why := NeedsArchive(src, tempDir(t)); ok {
		t.Fatalf("case-sensitive drive: %v %q", ok, why)
	}
}

func TestProbeCaseSensitivity(t *testing.T) {
	destDir := tempDir(t)
	writeFile(t, filepath.Join(destDir, "check"), nil, 0o644)
	_, err := os.Lstat(filepath.Join(destDir, "CHECK"))
	want := errors.Is(err, fs.ErrNotExist)
	if err := os.Remove(filepath.Join(destDir, "check")); err != nil {
		t.Fatal(err)
	}
	caps, err := probe(destDir, wants{cases: true})
	if err != nil || caps.caseSensitive != want {
		t.Fatalf("probe = %+v, %v; want caseSensitive %v", caps, err, want)
	}
	if got := names(t, destDir); len(got) != 0 {
		t.Fatalf("probe left %v", got)
	}
}

func TestCreateErrGivesAdviceThatWorks(t *testing.T) {
	err := createErr("a.txt", &fs.PathError{Op: "open", Path: "/x/a.txt", Err: fs.ErrExist})
	msg := err.Error()
	if strings.Contains(msg, "archive mode") || !strings.Contains(msg, "rename one of the two") || !errors.Is(err, fs.ErrExist) {
		t.Fatalf("createErr = %q", msg)
	}
}
