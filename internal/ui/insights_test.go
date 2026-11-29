package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Z4K10-AI/askclean/internal/core"
)

func TestInAbout(t *testing.T) {
	for days, want := range map[float64]string{0.5: "less than a day", 5: "about 5 days", 21: "about 3 weeks", 90: "about 3 months", 1000: "more than 2 years"} {
		if got := inAbout(days); got != want {
			t.Errorf("inAbout(%v) = %q, want %q", days, got, want)
		}
	}
}

func TestForecast(t *testing.T) {
	te := newTenv(t, nil, 100)
	review := func() string {
		te.out.Reset()
		te.env.In = NewInput(strings.NewReader("q\n"))
		if err := te.review(Options{}); err != nil {
			t.Fatal(err)
		}
		return flat(te.output())
	}
	if out := review(); strings.Contains(out, "will be full") {
		t.Errorf("first review cannot forecast:\n%s", out)
	}
	now := te.env.Now()
	te.env.Now = func() time.Time { return now.Add(10 * 24 * time.Hour) }
	te.free = 20e9 // 10 GB more used in 10 days, 20 GB left
	want := "Since your last review 10 days ago, your disk filled up by 10 GB. At that rate it will be full in about 3 weeks."
	if out := review(); !strings.Contains(out, want) {
		t.Errorf("review lacks %q:\n%s", want, out)
	}
	te.out.Reset()
	if err := Status(te.env); err != nil {
		t.Fatal(err)
	}
	if out := te.output(); !strings.Contains(out, "At the current rate it will be full in about") {
		t.Errorf("status lacks the forecast: %q", out)
	}
}

func TestCameBackAndCleanedTotal(t *testing.T) {
	te := newTenv(t, nil, 100)
	cache := te.dir("Library/Caches/Big")
	other := te.dir("Library/Caches/Other")
	if err := os.MkdirAll(te.cfg, 0o700); err != nil {
		t.Fatal(err)
	}
	when := te.env.Now().Add(-72 * time.Hour).UTC().Format(time.RFC3339)
	log := fmt.Sprintf("%s\ttrash\t%s\t2000000000\t/fake/Trash/Big\n%s\ttrash\t%s\t1000000000\t/fake/Trash/Other\n%s\tput-back\t%s\t1000000000\tfrom /fake/Trash/Other\n",
		when, cache, when, other, when, other)
	if err := os.WriteFile(filepath.Join(te.cfg, historyFile), []byte(log), 0o600); err != nil {
		t.Fatal(err)
	}
	te.known = []core.Item{item("big", "Big cache", 4e9, cache), item("other", "Other cache", 3e9, other)}
	te.env.In = NewInput(noInput{t})
	if err := ScanReport(context.Background(), te.env, Options{}, ""); err != nil {
		t.Fatal(err)
	}
	out := flat(te.output())
	if !strings.Contains(out, "Came back after askclean deleted them:") || !strings.Contains(out, "Big cache (deleted 3 days ago)") {
		t.Errorf("came back not shown:\n%s", out)
	}
	if strings.Contains(out, "Other cache (deleted") {
		t.Errorf("an item that was put back is shown as come back:\n%s", out)
	}
	checkWidth(t, te.output(), 100)

	// After a clean-up, the review sums up everything askclean deleted.
	te.out.Reset()
	te.env.In = NewInput(strings.NewReader("d\nyes\n"))
	te.known = []core.Item{item("big", "Big cache", 4e9, cache)}
	if err := te.review(Options{}); err != nil {
		t.Fatal(err)
	}
	if out := flat(te.output()); !strings.Contains(out, "In total askclean has cleaned up 6.0 GB (2 things) since") {
		t.Errorf("total not shown:\n%s", out)
	}
}
