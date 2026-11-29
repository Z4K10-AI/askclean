package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Z4K10-AI/askclean/internal/core"
	"github.com/Z4K10-AI/askclean/internal/scan"
)

// Items that share a number are placed by their group's total, so the
// table shows the group's name and total above them, and each member's note
// says which group it is part of: otherwise smaller items seem to be listed
// above bigger ones for no reason.
func TestGroupHeadingShowsNameAndTotal(t *testing.T) {
	te := newTenv(t, input("q\n"), 100)
	g := func(it core.Item) core.Item { it.Group = "App updater leftovers"; return it }
	te.known = []core.Item{
		g(item("u1", "com.example.ShipIt", 695e6, te.dir("Library/Caches/com.example.ShipIt"))),
		g(item("u2", "notion.id.ShipIt", 276e6, te.dir("Library/Caches/notion.id.ShipIt"))),
		g(item("u3", "notion-updater", 246e6, te.dir("Library/Application Support/notion-updater"))),
		item("v", "Claude versions", 1.1e9, te.dir(".local/share/claude/versions")),
	}
	if err := te.review(Options{}); err != nil {
		t.Fatal(err)
	}
	out := te.output()
	var heading string
	for _, l := range lines(out) {
		if strings.Contains(l, "App updater leftovers (3 items)") {
			heading = l
			break
		}
	}
	if heading == "" || !strings.Contains(heading, "1.2 GB") {
		t.Fatalf("no group heading with its total:\n%s", out)
	}
	if !strings.Contains(flat(out), "Part of: #1 App updater leftovers: 3 items (#1a to #1c), 1.2 GB in total") {
		t.Errorf("the note does not say which group it is part of:\n%s", out)
	}
	checkWidth(t, out, 100)
	data, err := os.ReadFile(filepath.Join(te.cfg, checklistFile))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "- Part of: #1 App updater leftovers") {
		t.Errorf("checklist lacks the group:\n%s", data)
	}
}

// The opening count of items kept last time matches the rows that show
// "keep (last time)": a protected item shows "protected" instead.
func TestKeptLastTimeCountLeavesOutProtectedItems(t *testing.T) {
	te := newTenv(t, input("k\nk\nno\n"), 100)
	a := te.dir("Library/Caches/A")
	ssh := te.dir(".ssh")
	te.known = []core.Item{item("a", "A cache", 3e9, a), item("s", "SSH keys", 2e9, ssh)}
	te.prot.blocked[ssh] = "credentials"
	if err := te.review(Options{}); err != nil {
		t.Fatal(err)
	}
	te.out.Reset()
	te.env.In = NewInput(input("q\n"))
	if err := te.review(Options{}); err != nil {
		t.Fatal(err)
	}
	out := flat(te.output())
	if !strings.Contains(out, `1 item you kept last time starts as "keep (last time)"`) {
		t.Errorf("count includes the protected item:\n%s", te.output())
	}
}

// `askclean scan` measures the biggest folders while it looks for items,
// so the two walks of the same tree overlap instead of adding up.
func TestScanReportMeasuresBiggestFoldersDuringTheScan(t *testing.T) {
	te := newTenv(t, input(""), 100)
	te.dir("Movies/Clips")
	started := make(chan struct{})
	te.env.Scan.Largest = func(ctx context.Context, root string, limit int) ([]scan.Entry, error) {
		close(started)
		return scan.Largest(ctx, root, limit)
	}
	overlapped := false
	te.env.Scan.Unknown = func(ctx context.Context, roots []string, known []core.Item, minSize int64, progress func(string)) ([]core.Item, error) {
		select {
		case <-started:
			overlapped = true
		case <-time.After(5 * time.Second):
		}
		return nil, nil
	}
	if err := ScanReport(context.Background(), te.env, Options{}, ""); err != nil {
		t.Fatal(err)
	}
	if !overlapped {
		t.Error("the biggest folders were measured only after the scan")
	}
	if !strings.Contains(te.output(), "Biggest folders in") || !strings.Contains(te.output(), "Movies") {
		t.Errorf("no biggest folders:\n%s", te.output())
	}
}
