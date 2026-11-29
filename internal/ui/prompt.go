package ui

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"strings"
)

// Input reads the person's answers one line at a time. Lines are trimmed of
// spaces (and the "\r" of Windows line endings). At the end of the input
// (EOF, or Ctrl+D / Ctrl+Z) every read returns io.EOF, and askclean treats
// that as "stop without changing anything".
//
// Reading happens on a helper goroutine so that Ctrl+C (a cancelled
// context) interrupts a question that is waiting for an answer. A line is
// read only when askclean asks for one, never ahead.
type Input struct {
	r       *bufio.Reader
	req     chan struct{}
	res     chan lineResult
	started bool
	pending bool // a read was requested and its answer has not been taken yet
	eof     bool
	// echo: the input is not a terminal (answers are piped in), so askclean
	// prints each answer after its question to keep the output readable.
	echo bool
}

type lineResult struct {
	line string
	err  error
}

// NewInput reads answers from r.
func NewInput(r io.Reader) *Input {
	in := &Input{r: bufio.NewReader(r), req: make(chan struct{}), res: make(chan lineResult, 1), echo: true}
	if f, ok := r.(*os.File); ok && inputIsTerminal(f) {
		in.echo = false
	}
	return in
}

func (in *Input) loop() {
	for range in.req {
		s, err := in.r.ReadString('\n')
		if err != nil && s != "" {
			// A last line without a newline still counts as an answer; the
			// next read reports the end of the input.
			err = nil
		}
		in.res <- lineResult{line: s, err: err}
		if err != nil {
			return
		}
	}
}

// ReadLine waits for the next line. It returns io.EOF at the end of the
// input, and ctx.Err() if ctx is cancelled while waiting.
func (in *Input) ReadLine(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if in.eof {
		return "", io.EOF
	}
	if !in.started {
		in.started = true
		go in.loop()
	}
	if !in.pending {
		in.req <- struct{}{}
		in.pending = true
	}
	select {
	case r := <-in.res:
		in.pending = false
		if r.err != nil {
			in.eof = true
			if !errors.Is(r.err, io.EOF) {
				return "", io.EOF
			}
			return "", r.err
		}
		// A byte order mark (Windows PowerShell and Notepad may start piped
		// text with one) is not part of the answer.
		return strings.TrimSpace(strings.TrimPrefix(r.line, "\ufeff")), nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}
