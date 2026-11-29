//go:build unix

package move

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

func TestCopySkipsNamedPipes(t *testing.T) {
	src := filepath.Join(tempDir(t), "Run")
	writeFile(t, filepath.Join(src, "data.txt"), []byte("data"), 0o644)
	pipe := filepath.Join(src, "pipe")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	for _, archive := range []bool{false, true} {
		destDir := tempDir(t)
		res, err := Copy(context.Background(), src, destDir, Options{Archive: archive})
		if err != nil {
			t.Fatal(err)
		}
		if !res.Verified {
			t.Fatalf("archive=%v: not verified: %v", archive, res.Mismatches)
		}
		if !slices.Equal(res.Skipped, []string{"pipe (named pipe)"}) {
			t.Fatalf("archive=%v: Skipped = %v", archive, res.Skipped)
		}
		if !archive {
			if _, err := os.Lstat(filepath.Join(res.Dest, "pipe")); !os.IsNotExist(err) {
				t.Fatalf("named pipe was copied: %v", err)
			}
		} else {
			got, _ := readTar(t, res.Dest)
			if _, ok := got["Run/pipe"]; ok {
				t.Fatal("named pipe was archived")
			}
		}
	}

	// A named pipe itself cannot be moved.
	if _, err := Copy(context.Background(), pipe, tempDir(t), Options{}); err == nil || !strings.Contains(err.Error(), "named pipe") {
		t.Fatalf("err = %v", err)
	}
}

func TestCopyRefusesUnreadableSource(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read everything")
	}
	src := filepath.Join(tempDir(t), "Secret")
	writeFile(t, filepath.Join(src, "ok.txt"), []byte("ok"), 0o644)
	writeFile(t, filepath.Join(src, "locked.txt"), []byte("no"), 0o000)
	sub := filepath.Join(src, "closed")
	writeFile(t, filepath.Join(sub, "x"), []byte("x"), 0o644)

	destDir := tempDir(t)
	// An unreadable file is found only when copying starts; the partial copy
	// is removed.
	for _, archive := range []bool{false, true} {
		_, err := Copy(context.Background(), src, destDir, Options{Archive: archive})
		if err == nil || !strings.Contains(err.Error(), "locked.txt") {
			t.Fatalf("archive=%v: err = %v", archive, err)
		}
		if got := names(t, destDir); len(got) != 0 {
			t.Fatalf("destination folder holds %v", got)
		}
	}

	// An unlistable folder is refused before anything is written.
	if err := os.Chmod(filepath.Join(src, "locked.txt"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(sub, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(sub, 0o755) })
	_, err := Copy(context.Background(), src, destDir, Options{})
	if err == nil || !strings.Contains(err.Error(), "closed") {
		t.Fatalf("err = %v", err)
	}
	if got := names(t, destDir); len(got) != 0 {
		t.Fatalf("destination folder holds %v", got)
	}
}

// TestArchiveExtractsWithSystemTar checks the archive is readable by the
// tar program people actually use (bsdtar on macOS, GNU tar on Linux).
func TestArchiveExtractsWithSystemTar(t *testing.T) {
	tarBin, err := exec.LookPath("tar")
	if err != nil {
		t.Skip("no tar program installed")
	}
	src := buildTree(t)
	res, err := Copy(context.Background(), src, tempDir(t), Options{Archive: true})
	if err != nil || !res.Verified {
		t.Fatalf("Copy: %v %v", err, res.Mismatches)
	}
	out := tempDir(t)
	if b, err := exec.Command(tarBin, "-xpf", res.Dest, "-C", out).CombinedOutput(); err != nil {
		t.Fatalf("tar -x: %v\n%s", err, b)
	}
	want := snapshot(t, src)
	got := sameNames(t, src, want, snapshot(t, filepath.Join(out, "Project")))
	if d := diffSnap(want, got); len(d) != 0 {
		t.Fatalf("extracted archive differs from source:\n%s", strings.Join(d, "\n"))
	}
}

// sameNames maps names in got that are spelled differently but name the
// same source entry back to the source's spelling. macOS's tar writes
// accented names decomposed ("i" + combining mark) while the archive holds
// them exactly as in the source; APFS treats both as one name.
func sameNames(t *testing.T, srcRoot string, want, got map[string]entry) map[string]entry {
	t.Helper()
	out := map[string]entry{}
	for k, e := range got {
		if _, ok := want[k]; !ok {
			if fi, err := os.Lstat(filepath.Join(srcRoot, k)); err == nil {
				for wk := range want {
					if wi, err := os.Lstat(filepath.Join(srcRoot, wk)); err == nil && os.SameFile(fi, wi) {
						k = wk
						break
					}
				}
			}
		}
		out[k] = e
	}
	return out
}

// A FAT32 drive refusing a file over 4 GB while an archive is written means
// the archive grew too big; the message must not blame the entry being
// packed at that moment.
func TestArchiveTooBigNamesTheArchive(t *testing.T) {
	efbig := &os.PathError{Op: "write", Path: "Clips.tar.x.askclean-partial", Err: syscall.EFBIG}
	msg := entryWriteErr("Clips.tar", filepath.Join("Clips", "a.mov"), efbig).Error()
	if !strings.Contains(msg, "copying Clips.tar:") || strings.Contains(msg, "a.mov") || !strings.Contains(msg, "FAT32") {
		t.Fatalf("message = %q", msg)
	}
	other := &os.PathError{Op: "write", Path: "x", Err: syscall.EIO}
	if msg := entryWriteErr("Clips.tar", filepath.Join("Clips", "a.mov"), other).Error(); !strings.Contains(msg, "a.mov") {
		t.Fatalf("other errors must still name the entry: %q", msg)
	}
}
