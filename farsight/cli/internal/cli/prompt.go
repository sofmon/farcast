package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// isTerminal reports whether r is an interactive terminal. It uses only the
// standard library (os.ModeCharDevice), keeping the CLI prompt-library-free.
func isTerminal(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

// controllingTerminalDefault opens this process's controlling terminal, for
// a question that must not be read from stdin: secret set's, whose stdin may
// carry the secret's value (ADR 0024 M3b.10, D2). A package seam, so the
// package's tests refuse it (refusingdefaults_test.go) and no test opens
// /dev/tty; a test that answers the question sets a stand-in.
var controllingTerminalDefault = openControllingTerminal

// errNoControllingTerminal is terminalAt's refusal: the path did not open,
// or opened something that is not a terminal. It names no path, and is never
// printed: the command that asked turns it into its own usage refusal, which
// names --yes.
var errNoControllingTerminal = errors.New("cli: this process has no controlling terminal")

// openControllingTerminal is controllingTerminalDefault's default: /dev/tty,
// which opens only in a process that has a controlling terminal. On Windows
// it never opens, so a question asked there always needs --yes.
func openControllingTerminal() (io.ReadWriteCloser, error) { return terminalAt("/dev/tty") }

// terminalAt opens path for reading and writing as a terminal: an open that
// fails, for any reason, and a file that is not a character device
// (isTerminal), which is closed first, are each errNoControllingTerminal,
// wrapping nothing that names the path. It opens with O_NOCTTY, as
// readGitToken does, so a process that leads its own session with no
// controlling terminal never takes the one it opens as its own; Windows
// ignores the flag.
func terminalAt(path string) (io.ReadWriteCloser, error) {
	f, err := os.OpenFile(path, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, errNoControllingTerminal
	}
	if !isTerminal(f) {
		_ = f.Close()
		return nil, errNoControllingTerminal
	}
	return f, nil
}

// prompter reads interactive answers from in and writes prompts to out (which
// is stderr, so stdout carries only command results).
type prompter struct {
	in  io.Reader
	r   *bufio.Reader
	out io.Writer
	// ctx, where it is not nil, ends a prompt that is waiting (until).
	ctx context.Context
}

func newPrompter(in io.Reader, out io.Writer) *prompter {
	return &prompter{in: in, r: bufio.NewReader(in), out: out}
}

// until is p whose prompts end with ctx: an interrupt ends its context and
// not the read of a terminal, which would leave the run waiting for an answer.
func (p *prompter) until(ctx context.Context) *prompter {
	p.ctx = ctx
	return p
}

// line asks for a required value.
func (p *prompter) line(label string) (string, error) {
	fprintf(p.out, "%s: ", label)
	return p.read()
}

// lineDefault asks for a value, returning def when the answer is blank.
func (p *prompter) lineDefault(label, def string) (string, error) {
	if def != "" {
		fprintf(p.out, "%s [%s]: ", label, def)
	} else {
		fprintf(p.out, "%s: ", label)
	}
	s, err := p.read()
	if err != nil {
		return "", err
	}
	if s == "" {
		return def, nil
	}
	return s, nil
}

// consent asks a question that a yes answers, or a name or a number typed to
// confirm a delete. An answer to a question nobody
// has read is none, so what a terminal still holds when the prompt is on the
// screen is dropped: a "y" typed while the run was still working, or the rest
// of a paste. Anything but a terminal has nobody who reads, and is read as it
// comes.
func (p *prompter) consent(label string) (string, error) {
	fprintf(p.out, "%s: ", label)
	if f, ok := p.in.(*os.File); ok && isTerminal(f) {
		dropTyped(f)
		_, _ = p.r.Discard(p.r.Buffered())
	}
	return p.read()
}

// yesNo asks a yes/no question defaulting to no (consent).
func (p *prompter) yesNo(label string) (bool, error) {
	s, err := p.consent(label + " [y/N]")
	if err != nil {
		return false, err
	}
	s = strings.ToLower(strings.TrimSpace(s))
	return s == "y" || s == "yes", nil
}

// positiveFloat asks for a finite number > 0, repeating until one is given
// (the mandatory cost limit has no default and no "unlimited", which "Inf"
// would be).
func (p *prompter) positiveFloat(label string) (float64, error) {
	for {
		fprintf(p.out, "%s: ", label)
		s, err := p.read()
		if err != nil {
			return 0, err
		}
		if v, perr := strconv.ParseFloat(strings.TrimSpace(s), 64); perr == nil && v > 0 && finite(v) {
			return v, nil
		}
		fprintln(p.out, "Please enter a positive number.")
	}
}

// msgStoppedAtPrompt is a prompt that its context ended.
const msgStoppedAtPrompt = "the run was stopped while it waited for an answer: %w"

// read returns the next line (next), or, once p's context is done, that. An
// answer that came with the end of the context is not taken.
func (p *prompter) read() (string, error) {
	if p.ctx == nil {
		return p.next()
	}
	var s string
	err := p.ctx.Err()
	if err == nil {
		s, err = unlessStopped(p.ctx, p.next)
	}
	if p.ctx.Err() != nil {
		fprintln(p.out) // the prompt's own line is still open
		return "", fmt.Errorf(msgStoppedAtPrompt, p.ctx.Err())
	}
	return s, err
}

// next returns the next line with the trailing newline trimmed. A closed input
// with no pending content is an error, so an interactive loop cannot spin.
func (p *prompter) next() (string, error) {
	s, err := p.r.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	s = strings.TrimRight(s, "\r\n")
	if errors.Is(err, io.EOF) && s == "" {
		return "", errors.New("input closed")
	}
	return s, nil
}

// unlessStopped is what read gives, given up when ctx is done, as an
// interrupt makes it: a read of a terminal, or of a pipe whose writer never
// closes it, would otherwise keep the run waiting. The read goes on in its
// goroutine, and its answer is dropped.
func unlessStopped[T any](ctx context.Context, read func() (T, error)) (T, error) {
	type answer struct {
		got T
		err error
	}
	answered := make(chan answer, 1)
	go func() {
		got, err := read()
		answered <- answer{got: got, err: err}
	}()
	select {
	case a := <-answered:
		return a.got, a.err
	case <-ctx.Done():
		var none T
		return none, ctx.Err()
	}
}
