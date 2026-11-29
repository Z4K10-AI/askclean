package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Z4K10-AI/askclean/internal/core"
	"github.com/Z4K10-AI/askclean/internal/fsutil"
)

// Files askclean keeps in its settings folder.
const (
	historyFile   = "history.log"
	checklistFile = "checklist.md"
	stateFile     = "state.json"
)

// ensureConfigDir creates the settings folder (0700) if needed.
func (e *Env) ensureConfigDir() error {
	if e.ConfigDir == "" {
		return errors.New("this system has no settings folder for askclean")
	}
	if err := os.MkdirAll(e.ConfigDir, 0o700); err != nil {
		return err
	}
	return nil
}

// histRec is one line of history.log.
type histRec struct {
	action string // "trash", "delete-permanently", "copy", ...
	path   string
	size   int64  // -1 = not known
	result string // where it went, or the error
}

// appendHistory adds records to <ConfigDir>/history.log, one tab-separated
// line each: time (RFC 3339), action, path, size in bytes, and where it went
// or what went wrong. The file is created with permissions 0600.
func (e *Env) appendHistory(recs ...histRec) error {
	if len(recs) == 0 {
		return nil
	}
	if err := e.ensureConfigDir(); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(e.ConfigDir, historyFile), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	var b strings.Builder
	now := e.Now().Format(time.RFC3339)
	// A name can hold any character: tabs and line breaks would break the
	// one-line-per-action format, and control characters would act on the
	// terminal of whoever reads the log, so they are written as escapes.
	clean := safeText
	for _, r := range recs {
		size := "-"
		if r.size >= 0 {
			size = fmt.Sprintf("%d", r.size)
		}
		fmt.Fprintf(&b, "%s\t%s\t%s\t%s\t%s\n", now, r.action, clean(r.path), size, clean(r.result))
	}
	_, werr := f.WriteString(b.String())
	cerr := f.Close()
	return errors.Join(werr, cerr)
}

// writeFileAtomic saves data through a temporary file and a rename, with
// permissions 0600.
func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Chmod(name, 0o600); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		os.Remove(name)
		return err
	}
	return nil
}

// keepState is what askclean remembers between runs: only the items the
// person chose to keep. Marks for deleting or moving are never remembered.
type keepState struct {
	Version int                  `json:"version"`
	Keep    map[string]time.Time `json:"keep"` // Item.Key -> when it was kept
}

func (e *Env) statePath() string {
	if e.ConfigDir == "" {
		return ""
	}
	return filepath.Join(e.ConfigDir, stateFile)
}

// loadKeeps reads the remembered Keep decisions. A missing or damaged file
// gives an empty state (damage is reported in err).
func (e *Env) loadKeeps() (keepState, error) {
	st := keepState{Version: 1, Keep: map[string]time.Time{}}
	p := e.statePath()
	if p == "" {
		return st, nil
	}
	data, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	var read keepState
	if err := json.Unmarshal(data, &read); err != nil {
		return st, fmt.Errorf("%s is damaged, so earlier Keep choices are not used: %w", p, err)
	}
	for k, v := range read.Keep {
		st.Keep[k] = v
	}
	return st, nil
}

// saveKeeps remembers the Keep decisions of this run. Keys of items not
// seen this time are kept as they were; items seen this time are kept only
// if the person (still) chose Keep.
func (e *Env) saveKeeps(prev keepState, es []*entry) error {
	if e.ConfigDir == "" {
		return nil
	}
	st := keepState{Version: 1, Keep: map[string]time.Time{}}
	seen := map[string]bool{}
	for _, en := range es {
		seen[en.Item.Key] = true
	}
	for k, v := range prev.Keep {
		if !seen[k] {
			st.Keep[k] = v
		}
	}
	now := e.Now()
	for _, en := range es {
		if en.Decision != core.Keep || en.Item.Key == "" {
			continue
		}
		if t, ok := prev.Keep[en.Item.Key]; ok && en.keptBefore {
			st.Keep[en.Item.Key] = t
		} else {
			st.Keep[en.Item.Key] = now
		}
	}
	if len(st.Keep) == 0 && len(prev.Keep) == 0 {
		if _, err := os.Stat(e.statePath()); errors.Is(err, fs.ErrNotExist) {
			return nil // nothing to remember, and nothing remembered before
		}
	}
	if err := e.ensureConfigDir(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(e.statePath(), append(data, '\n'))
}

// applyKeeps starts remembered items as "keep (last time)" and returns how
// many show that status. A protected item kept last time is not reviewed
// again either, but the table shows it as "protected", so it is not counted.
func applyKeeps(st keepState, es []*entry) int {
	n := 0
	for _, e := range es {
		if _, ok := st.Keep[e.Item.Key]; ok && e.Item.Key != "" {
			e.Decision = core.Keep
			e.keptBefore = true
			if statusText(e, false) == "keep (last time)" {
				n++
			}
		}
	}
	return n
}

// mdCell escapes text for a Markdown table cell.
func mdCell(s string) string {
	s = strings.ReplaceAll(s, "\\", "\\\\")
	s = strings.ReplaceAll(s, "|", "\\|")
	return strings.ReplaceAll(s, "\n", " ")
}

// mdCode writes s as inline code, choosing a fence the text does not use.
func mdCode(s string) string {
	fence := "`"
	for strings.Contains(s, fence) {
		fence += "`"
	}
	if strings.HasPrefix(s, "`") || strings.HasSuffix(s, "`") {
		return fence + " " + s + " " + fence
	}
	return fence + s + fence
}

// decisionText describes an entry's decision for the saved checklist.
func decisionText(e *entry, permanent bool) string {
	switch {
	case e.Item.Protected:
		return "protected"
	case e.Decision == core.MarkDelete && permanent:
		return "delete permanently"
	case e.Decision == core.MarkDelete:
		return "delete (to the Trash)"
	case e.Decision == core.MarkMove:
		return "move to " + safeText(e.MoveTo)
	}
	return statusText(e, permanent)
}

// checklistMarkdown renders the checklist: a table with numbers, sizes and
// decisions, then the full note of every item.
func (e *Env) checklistMarkdown(es []*entry, opt Options, header string) string {
	var b strings.Builder
	b.WriteString("# askclean checklist\n\n")
	when := e.Now().Format("2006-01-02 15:04")
	fmt.Fprintf(&b, "Saved %s", when)
	if opt.DryRun {
		b.WriteString(" (dry run: nothing was changed)")
	}
	b.WriteString(".")
	if header != "" {
		b.WriteString(" " + header)
	}
	b.WriteString("\n\n")
	b.WriteString("askclean never deletes anything without asking you first. This file is only a record.\n\n")
	b.WriteString("| # | Item | Size | Regenerates | Risk | Suggestion | Decision | Result |\n")
	b.WriteString("|---|------|-----:|-------------|------|------------|----------|--------|\n")
	for _, en := range es {
		title := en.Item.Title
		if en.Item.Protected {
			title = lockMark + " " + title
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s | %s | %s |\n",
			mdCell(en.Num), mdCell(title), humanSize(en.size()), en.Item.Regenerates, en.Item.Risk,
			mdCell(suggestionShort(en.Item)), mdCell(decisionText(en, opt.Permanent)), mdCell(safeText(en.result)))
	}
	b.WriteString("\n## Notes\n")
	for _, en := range es {
		it := en.Item
		fmt.Fprintf(&b, "\n### %s %s (%s)\n\n", en.num(), it.Title, humanSize(en.size()))
		if len(it.Paths) == 1 {
			fmt.Fprintf(&b, "- Path: %s\n", mdCode(safeText(it.Paths[0])))
		} else {
			fmt.Fprintf(&b, "- Paths (%d):\n", len(it.Paths))
			for _, p := range it.Paths {
				fmt.Fprintf(&b, "  - %s\n", mdCode(safeText(p)))
			}
		}
		line := func(label, v string) {
			if v != "" {
				fmt.Fprintf(&b, "- %s: %s\n", label, safeText(strings.ReplaceAll(v, "\n", " ")))
			}
		}
		line("Part of", groupText(es, en))
		line("What it is", it.What)
		line("If you delete it", it.Effect)
		line("Comes back by itself", it.Regenerates.String())
		line("Risk", it.Risk.String())
		line("Suggestion", suggestionLine(it))
		line("Advice", it.Advice)
		if it.Protected {
			line("Protected", it.ProtectedBy)
		}
		for _, in := range en.inside {
			line("Inside it", fmt.Sprintf("%s %s (%s), listed separately", in.num(), in.Item.Title, humanSize(in.size())))
		}
		line("Decision", decisionText(en, opt.Permanent))
		line("Result", en.result)
	}
	return b.String()
}

// saveChecklist writes checklist.md and returns its path.
func (e *Env) saveChecklist(es []*entry, opt Options, header string) (string, error) {
	if err := e.ensureConfigDir(); err != nil {
		return "", err
	}
	p := filepath.Join(e.ConfigDir, checklistFile)
	if err := writeFileAtomic(p, []byte(e.checklistMarkdown(es, opt, header))); err != nil {
		return "", err
	}
	return p, nil
}

// diskLine describes a volume: "494 GB total, 461 GB used, 33 GB free (93% full)".
func diskLine(d fsutil.DiskSpace) string {
	pct := 0
	if d.Total > 0 {
		pct = int((d.Used()*100 + d.Total/2) / d.Total)
	}
	return fmt.Sprintf("%s total, %s used, %s free (%d%% full)", fsutil.Human(d.Total), fsutil.Human(d.Used()), fsutil.Human(d.Free), pct)
}
