package cli

import (
	"bufio"
	"errors"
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
	r   *bufio.Reader
	out io.Writer
}

func newPrompter(in io.Reader, out io.Writer) *prompter {
	return &prompter{r: bufio.NewReader(in), out: out}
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

// yesNo asks a yes/no question defaulting to no.
func (p *prompter) yesNo(label string) (bool, error) {
	fprintf(p.out, "%s [y/N]: ", label)
	s, err := p.read()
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

// read returns the next line with the trailing newline trimmed. A closed input
// with no pending content is an error, so an interactive loop cannot spin.
func (p *prompter) read() (string, error) {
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
