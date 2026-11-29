package ui

import (
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"
)

// DefaultWidth is the line width used when the output is not a terminal or
// the terminal's width cannot be read.
const DefaultWidth = 100

// minWidth: below this askclean cannot lay out anything useful, so it
// pretends the terminal is this wide.
const minWidth = 30

const (
	ansiReset  = "\x1b[0m"
	ansiBold   = "\x1b[1m"
	ansiDim    = "\x1b[2m"
	ansiRed    = "\x1b[31m"
	ansiGreen  = "\x1b[32m"
	ansiYellow = "\x1b[33m"
	ansiBlue   = "\x1b[34m"
	ansiCyan   = "\x1b[36m"
	clearLine  = "\r\x1b[K"
)

// Term writes to the person's terminal (or to a file or pipe). It knows the
// line width, whether colours may be used, and whether a progress line can
// overwrite itself.
type Term struct {
	w       io.Writer
	color   bool
	tty     bool       // an interactive terminal: progress lines overwrite themselves
	vt      bool       // the terminal understands ANSI escapes (needed to clear a line)
	widthFn func() int // current width in columns; 0 = unknown

	mu        sync.Mutex
	progLen   int // columns of the progress line now on screen (0 = none)
	progLast  time.Time
	promptCol int // columns of the open question line (after Prompt)
}

// NewTerm sets up output to w. Colour is used only when w is a terminal,
// noColor is false, NO_COLOR is not set and TERM is not "dumb". On Windows
// this switches on the console's ANSI support, and falls back to no colour
// when that is not possible.
func NewTerm(w io.Writer, noColor bool) *Term {
	t := &Term{w: w}
	f, ok := w.(*os.File)
	if !ok {
		return t
	}
	tty, vt, _ := consoleInfo(f)
	if !tty {
		return t
	}
	t.tty = true
	t.vt = vt && os.Getenv("TERM") != "dumb"
	t.color = t.vt && !noColor && os.Getenv("NO_COLOR") == ""
	t.widthFn = func() int {
		_, _, w := consoleInfo(f)
		return w
	}
	return t
}

// NewPlainTerm is output without colour or terminal tricks, at a fixed
// width (DefaultWidth when w <= 0). Tests use it.
func NewPlainTerm(out io.Writer, w int) *Term {
	if w <= 0 {
		w = DefaultWidth
	}
	return &Term{w: out, widthFn: func() int { return w }}
}

// Width is the number of columns a printed line may use.
func (t *Term) Width() int {
	w := 0
	if t.widthFn != nil {
		w = t.widthFn()
	}
	if w <= 0 {
		w = DefaultWidth
	}
	// Windows consoles wrap as soon as the last column is written, which
	// would add blank lines; stay one column short there.
	if t.tty && runtime.GOOS == "windows" {
		w--
	}
	if w < minWidth {
		w = minWidth
	}
	return w
}

// IsTerminal reports whether output goes to an interactive terminal.
func (t *Term) IsTerminal() bool { return t.tty }

// paint wraps s in an ANSI colour when colour is on.
func (t *Term) paint(code, s string) string {
	if !t.color || s == "" {
		return s
	}
	return code + s + ansiReset
}

func (t *Term) bold(s string) string   { return t.paint(ansiBold, s) }
func (t *Term) dim(s string) string    { return t.paint(ansiDim, s) }
func (t *Term) red(s string) string    { return t.paint(ansiRed, s) }
func (t *Term) green(s string) string  { return t.paint(ansiGreen, s) }
func (t *Term) yellow(s string) string { return t.paint(ansiYellow, s) }
func (t *Term) cyan(s string) string   { return t.paint(ansiCyan, s) }
func (t *Term) blue(s string) string   { return t.paint(ansiBlue, s) }

// clearProgressLocked removes a progress line from the screen. t.mu is held.
func (t *Term) clearProgressLocked() {
	if t.progLen == 0 {
		return
	}
	if t.vt {
		io.WriteString(t.w, clearLine)
	} else {
		io.WriteString(t.w, "\r"+strings.Repeat(" ", t.progLen)+"\r")
	}
	t.progLen = 0
}

// Line prints one line, shortened if it would not fit the terminal.
func (t *Term) Line(s string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.clearProgressLocked()
	io.WriteString(t.w, fit(scrubLine(s), t.Width())+"\n")
}

// Linef is Line with formatting.
func (t *Term) Linef(format string, args ...any) { t.Line(fmt.Sprintf(format, args...)) }

// Blank prints an empty line.
func (t *Term) Blank() { t.Line("") }

// Prompt prints a question without a newline, for the person to answer
// after it. A question too long for one line is word-wrapped; its last line
// stays open for the answer.
func (t *Term) Prompt(s string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.clearProgressLocked()
	s = scrubLine(s)
	w := t.Width()
	if width(s) > w {
		body := strings.TrimLeft(s, " ")
		indent := s[:len(s)-len(body)]
		parts := wrap(strings.TrimRight(body, " "), w-1-width(indent))
		for _, l := range parts[:len(parts)-1] {
			io.WriteString(t.w, fit(indent+l, w)+"\n")
		}
		s = indent + parts[len(parts)-1] + " "
	}
	s = fit(s, w)
	io.WriteString(t.w, s)
	t.promptCol = width(s)
}

// Echo prints an answer that was piped in (so the terminal did not show it)
// after its question, on the next line if it would not fit.
func (t *Term) Echo(answer string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	answer = scrubLine(answer)
	w := t.Width()
	if t.promptCol+width(answer) > w {
		io.WriteString(t.w, "\n")
		t.promptCol = 0
	}
	io.WriteString(t.w, fit(answer, w-t.promptCol)+"\n")
	t.promptCol = 0
}

// Para prints text word-wrapped to the terminal, every line starting with
// indent.
func (t *Term) Para(indent, text string) {
	w := t.Width() - width(indent)
	for _, l := range wrap(text, w) {
		t.Line(indent + l)
	}
}

// Say prints a sentence or two, word-wrapped to the terminal (never cut
// off). Leading spaces become the indent of every line.
func (t *Term) Say(s string) {
	body := strings.TrimLeft(s, " ")
	t.Para(s[:len(s)-len(body)], body)
}

// Sayf is Say with formatting.
func (t *Term) Sayf(format string, args ...any) { t.Say(fmt.Sprintf(format, args...)) }

// Field prints "label value" with value word-wrapped and aligned after a
// label column of labelWidth columns. On narrow terminals the value goes on
// the next line instead.
func (t *Term) Field(indent, label string, labelWidth int, value string, paint func(string) string) {
	if value == "" {
		return
	}
	if paint == nil {
		paint = func(s string) string { return s }
	}
	avail := t.Width() - width(indent) - labelWidth - 1
	if avail < 24 {
		t.Line(indent + t.bold(label))
		t.Para(indent+"  ", value)
		return
	}
	lines := wrap(value, avail)
	for i, l := range lines {
		head := strings.Repeat(" ", labelWidth)
		if i == 0 {
			head = t.bold(pad(label, labelWidth))
		}
		t.Line(indent + head + " " + paint(l))
	}
}

// Progress shows msg on a line that replaces itself, on a terminal only.
// Updates are limited to about ten a second. Off a terminal it prints
// nothing.
func (t *Term) Progress(msg string) {
	if !t.tty {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	if t.progLen > 0 && now.Sub(t.progLast) < 100*time.Millisecond {
		return
	}
	t.progLast = now
	t.showProgressLocked(msg)
}

// ProgressNow is Progress without the rate limit.
func (t *Term) ProgressNow(msg string) {
	if !t.tty {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.progLast = time.Now()
	t.showProgressLocked(msg)
}

func (t *Term) showProgressLocked(msg string) {
	// One column short so the cursor never wraps to the next line.
	line := fit(scrubLine(msg), t.Width()-1)
	if t.vt {
		io.WriteString(t.w, clearLine+line)
	} else {
		w := width(line)
		extra := ""
		if t.progLen > w {
			extra = strings.Repeat(" ", t.progLen-w)
		}
		io.WriteString(t.w, "\r"+line+extra)
	}
	t.progLen = width(line)
	if t.progLen == 0 {
		t.progLen = 1
	}
}

// ProgressDone removes the progress line.
func (t *Term) ProgressDone() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.clearProgressLocked()
}

// spinner runs a progress line that also shows the elapsed time, updating
// itself twice a second even when no new message arrives.
type spinner struct {
	t     *Term
	label string
	start time.Time
	mu    sync.Mutex
	msg   string
	stop  chan struct{}
	done  chan struct{}
}

func (t *Term) startSpinner(label string) *spinner {
	s := &spinner{t: t, label: label, start: time.Now(), stop: make(chan struct{}), done: make(chan struct{})}
	if !t.tty {
		close(s.done)
		return s
	}
	go func() {
		defer close(s.done)
		tick := time.NewTicker(500 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-s.stop:
				return
			case <-tick.C:
				s.draw(true)
			}
		}
	}()
	s.draw(true)
	return s
}

func (s *spinner) text() string {
	s.mu.Lock()
	msg := s.msg
	s.mu.Unlock()
	secs := int(time.Since(s.start).Seconds())
	line := fmt.Sprintf("%s (%ds)", s.label, secs)
	if msg != "" {
		line += ": " + msg
	}
	return line
}

func (s *spinner) draw(force bool) {
	if force {
		s.t.ProgressNow(s.text())
	} else {
		s.t.Progress(s.text())
	}
}

// Update sets the message shown after the label.
func (s *spinner) Update(msg string) {
	s.mu.Lock()
	s.msg = msg
	s.mu.Unlock()
	if s.t.tty {
		s.draw(false)
	}
}

// Stop removes the progress line and returns the elapsed time.
func (s *spinner) Stop() time.Duration {
	select {
	case <-s.stop:
	default:
		close(s.stop)
	}
	<-s.done
	s.t.ProgressDone()
	return time.Since(s.start)
}
