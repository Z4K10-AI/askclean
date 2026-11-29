package ui

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

func TestWidth(t *testing.T) {
	cases := map[string]int{
		"":                        0,
		"abc":                     3,
		"日本":                      4,
		lockMark:                  2,
		"é":                      1, // e + combining accent
		"\x1b[31mred\x1b[0m":      3,
		"…":                       1,
		"\x1b[1m\x1b[31mx\x1b[0m": 1,
	}
	for s, want := range cases {
		if got := width(s); got != want {
			t.Errorf("width(%q) = %d, want %d", s, got, want)
		}
	}
}

func TestTruncMiddleKeepsBothEnds(t *testing.T) {
	p := "/Users/someone/Library/Application Support/Some App/Cache/Data"
	for w := 1; w <= len(p)+2; w++ {
		got := truncMiddle(p, w)
		if width(got) > w {
			t.Fatalf("truncMiddle(%d) = %q is %d wide", w, got, width(got))
		}
		if w >= len(p) {
			if got != p {
				t.Fatalf("truncMiddle(%d) changed a path that fits: %q", w, got)
			}
			continue
		}
		if w >= 5 {
			if !strings.Contains(got, ellipsis) || !strings.HasPrefix(got, "/U") || !strings.HasSuffix(got, "a") {
				t.Fatalf("truncMiddle(%d) = %q, want start…end", w, got)
			}
		}
	}
	if got := truncMiddle("日本語のフォルダ名", 7); width(got) > 7 || !strings.Contains(got, ellipsis) {
		t.Errorf("wide runes: %q", got)
	}
}

func TestFitKeepsColourCodesBalanced(t *testing.T) {
	s := "\x1b[31m" + strings.Repeat("x", 50) + "\x1b[0m"
	got := fit(s, 10)
	if width(got) > 10 || !strings.HasSuffix(got, ansiReset) {
		t.Errorf("fit = %q (width %d)", got, width(got))
	}
	if fit("short", 10) != "short" {
		t.Error("fit changed a line that fits")
	}
}

func TestWrap(t *testing.T) {
	text := "askclean never deletes anything without asking you first. " + strings.Repeat("x", 30)
	for w := 1; w < 80; w++ {
		for _, l := range wrap(text, w) {
			if width(l) > w {
				t.Fatalf("wrap(%d) gave %q", w, l)
			}
		}
	}
	if got := wrap("a\n\nb", 10); strings.Join(got, "|") != "a||b" {
		t.Errorf("paragraphs: %q", got)
	}
}

func TestFullPathNeverShortens(t *testing.T) {
	p := "/Volumes/Backup Drive/" + strings.Repeat("deep/", 30) + "end.mov"
	for _, w := range []int{30, 45, 80, 300} {
		var b strings.Builder
		tm := NewPlainTerm(&b, w)
		tm.fullPath("        ", "to ", p)
		out := b.String()
		checkWidth(t, out, w)
		joined := strings.ReplaceAll(strings.ReplaceAll(out, "\n", ""), " ", "")
		want := strings.ReplaceAll("to"+p, " ", "")
		if joined != want || strings.Contains(out, ellipsis) {
			t.Errorf("width %d: path not shown in full:\n%s", w, out)
		}
	}
}

func TestTermLinePromptAndProgress(t *testing.T) {
	var b strings.Builder
	tm := NewPlainTerm(&b, 40)
	tm.Line(strings.Repeat("y", 100))
	tm.Progress("not a terminal: shows nothing")
	tm.ProgressDone()
	tm.Prompt(strings.Repeat("question ", 10))
	tm.Echo("my answer")
	checkWidth(t, b.String(), 40)
	if strings.Contains(b.String(), "not a terminal") {
		t.Error("progress printed off a terminal")
	}

	// On a terminal, the progress line replaces itself and is cleared
	// before the next ordinary line.
	b.Reset()
	tm = NewPlainTerm(&b, 40)
	tm.tty, tm.vt = true, true
	tm.ProgressNow("scanning ~/Library")
	tm.ProgressNow("scanning ~/code")
	tm.Line("done")
	out := b.String()
	if !strings.Contains(out, clearLine+"scanning ~/code") || !strings.HasSuffix(out, clearLine+"done\n") {
		t.Errorf("progress output = %q", out)
	}
}

func TestSpinnerStops(t *testing.T) {
	var b strings.Builder
	tm := NewPlainTerm(&b, 60)
	sp := tm.startSpinner("Scanning")
	sp.Update("x")
	if d := sp.Stop(); d < 0 {
		t.Fatal("negative duration")
	}
	if b.Len() != 0 {
		t.Errorf("spinner printed off a terminal: %q", b.String())
	}
}

func TestInputTrimsAndEnds(t *testing.T) {
	in := NewInput(strings.NewReader("  d  \r\nYES\r\n\nlast line without newline"))
	ctx := context.Background()
	for _, want := range []string{"d", "YES", "", "last line without newline"} {
		got, err := in.ReadLine(ctx)
		if err != nil || got != want {
			t.Fatalf("ReadLine = %q, %v; want %q", got, err, want)
		}
	}
	for i := 0; i < 3; i++ {
		if _, err := in.ReadLine(ctx); !errors.Is(err, io.EOF) {
			t.Fatalf("after the end: err = %v, want io.EOF", err)
		}
	}
}

// Windows PowerShell and Notepad can start piped text with a byte order
// mark; it must not spoil the first answer.
func TestInputIgnoresByteOrderMark(t *testing.T) {
	in := NewInput(strings.NewReader("\ufeffj 3\r\nyes\r\n"))
	for _, want := range []string{"j 3", "yes"} {
		if got, err := in.ReadLine(context.Background()); err != nil || got != want {
			t.Fatalf("ReadLine = %q, %v; want %q", got, err, want)
		}
	}
}

func TestInputCancelledWhileWaiting(t *testing.T) {
	pr, pw := io.Pipe()
	defer pw.Close()
	in := NewInput(pr)
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(20 * time.Millisecond); cancel() }()
	if _, err := in.ReadLine(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	// The answer typed later is not lost: the next question gets it.
	go pw.Write([]byte("k\n"))
	got, err := in.ReadLine(context.Background())
	if err != nil || got != "k" {
		t.Fatalf("ReadLine = %q, %v", got, err)
	}
}

func TestDiskLine(t *testing.T) {
	got := diskLine(diskSpace(500e9, 33e9))
	if got != "500 GB total, 467 GB used, 33 GB free (93% full)" {
		t.Errorf("diskLine = %q", got)
	}
}
