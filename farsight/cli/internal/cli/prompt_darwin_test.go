package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
)

// controllingTerminalChild marks the child run of
// TestOpenControllingTerminalNeverOpensStdin.
const controllingTerminalChild = "FARCAST_TEST_CONTROLLING_TERMINAL_CHILD"

// TestOpenControllingTerminalNeverOpensStdin (ADR 0024 M3b.10, D2; fix
// round 1, P-3): openControllingTerminal never opens its stdin: in a process
// with no controlling terminal whose stdin is a character device, it opens
// nothing and returns errNoControllingTerminal.
// The test runs itself again as a child that leads a session of its own,
// so it has no controlling terminal, with its stdin the other end of a
// pseudo-terminal opened O_NOCTTY, which the child checks is a character
// device, as isTerminal takes a terminal to be. In the child
// openControllingTerminal opens nothing and returns
// errNoControllingTerminal. macOS only, for its pseudo-terminal's naming.
func TestOpenControllingTerminalNeverOpensStdin(t *testing.T) {
	if os.Getenv(controllingTerminalChild) == "1" {
		openControllingTerminalChild(t)
		return
	}
	_, terminal := openPseudoTerminal(t)
	stdin, err := os.OpenFile(terminal, os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatalf("open the pseudo-terminal's other end: %s", printable(err.Error()))
	}
	defer func() { _ = stdin.Close() }()
	env := slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, controllingTerminalChild+"=") })
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestOpenControllingTerminalNeverOpensStdin$", "-test.count=1", "-test.v", "-test.timeout=2m")
	cmd.Env = append(env, controllingTerminalChild+"=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Stdin = stdin
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil || !strings.Contains(out.String(), "--- PASS: TestOpenControllingTerminalNeverOpensStdin") {
		t.Fatalf("the child, in a session of its own, did not pass: %v\n%s", err, printable(out.String()))
	}
}

// openControllingTerminalChild is the child's half. It leads a session of
// its own with no controlling terminal and a character device on stdin;
// openControllingTerminal must open nothing and say there is no
// controlling terminal, and the child must still have none afterwards. Its
// own open of /dev/tty first fails with ENXIO.
func openControllingTerminalChild(t *testing.T) {
	// Were a terminal to become the child's, its hangup would end the child
	// before it reports.
	signal.Ignore(syscall.SIGHUP)
	if sid, err := unix.Getsid(0); err != nil || sid != os.Getpid() {
		t.Fatalf("the child leads no session of its own: its session is %d (%v), its pid %d", sid, err, os.Getpid())
	}
	// /dev/tty names a process's controlling terminal, and in a process
	// with none its open fails with ENXIO, so this opens nothing.
	if f, err := os.OpenFile("/dev/tty", os.O_RDONLY|unix.O_NOCTTY, 0); err == nil {
		_ = f.Close()
		t.Fatal("the child, in a new session, already has a controlling terminal")
	} else if !errors.Is(err, unix.ENXIO) {
		t.Fatalf("the child's open of its controlling terminal failed otherwise: %s", printable(err.Error()))
	}
	if !isTerminal(os.Stdin) {
		t.Fatal("the child's stdin is not a character device, so an open of it would be refused anyway")
	}
	tty, err := openControllingTerminal()
	if tty != nil {
		_ = tty.Close()
		t.Fatal("openControllingTerminal opened a terminal in a process that has no controlling terminal")
	}
	if !errors.Is(err, errNoControllingTerminal) {
		t.Fatalf("openControllingTerminal refused otherwise: %v", err)
	}
	if hasControllingTerminal() {
		t.Fatal("openControllingTerminal gave the child a controlling terminal")
	}
}

// typedAhead is the end of a pseudo-terminal that a run reads, at which typed
// was typed before the run reads anything, and what types there.
func typedAhead(t *testing.T, typed string) (in *os.File, typeIn func(string)) {
	t.Helper()
	keys, terminal := openPseudoTerminal(t)
	in, err := os.OpenFile(terminal, os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatalf("open the pseudo-terminal's other end: %s", printable(err.Error()))
	}
	t.Cleanup(func() { _ = in.Close() })
	typeIn = func(s string) {
		if _, err := keys.WriteString(s); err != nil {
			t.Errorf("type at the pseudo-terminal: %s", printable(err.Error()))
		}
	}
	typeIn(typed)
	waitTyped(t, in, len(typed))
	return in, typeIn
}

// waitTyped waits until the terminal in holds n bytes that nobody has read.
func waitTyped(t *testing.T, in *os.File, n int) {
	t.Helper()
	const fionread = 0x4004667f // <sys/filio.h>: _IOR('f', 127, int)
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(time.Millisecond) {
		held := -1
		ptyControl(t, in, "count what is typed", func(fd int) (err error) {
			held, err = unix.IoctlGetInt(fd, fionread)
			return err
		})
		if held == n {
			return
		}
		if time.Now().After(end) {
			t.Fatalf("the terminal holds %d bytes; want %d", held, n)
		}
	}
}

// A yes that was typed before its question is on the screen answers nothing:
// a yes-or-no question waits for the next line, and so does the question of
// the whole FarCast. The setup's line, which a paste can bring in pieces, is
// read on.
func TestConsentDropsWhatWasTypedBefore(t *testing.T) {
	t.Run("yes or no", func(t *testing.T) {
		in, typeIn := typedAhead(t, "y\n")
		answered := make(chan bool, 1)
		go func() {
			yes, err := newPrompter(in, &bytes.Buffer{}).yesNo("Go on?")
			answered <- yes || err != nil
		}()
		waitTyped(t, in, 0)
		typeIn("n\n")
		if <-answered {
			t.Error("a yes from before the question was taken")
		}
	})
	t.Run("the whole", func(t *testing.T) {
		r := terminalRig(t, nil)
		r.e = pendingAtVerified(t, r.dir, "atlas", r.prov, config.RouteCertificate, r.fed)
		in, typeIn := typedAhead(t, "y\n")
		env, _, errb := installEnvAt(r.dir, output.ModeHuman, in)
		done := make(chan error, 1)
		go func() { done <- withParts(t, &installCommand{name: "atlas"}).Run(t.Context(), env, nil) }()
		waitTyped(t, in, 0)
		typeIn("n\n")
		if err := <-done; err != nil || !strings.Contains(errb.String(), "Nothing was made. ") || r.fp.created != nil {
			t.Errorf("a yes from before the question was taken: %s\n%s", m3b9dSaid(err), printable(errb.String()))
		}
		r.writerIdle(t, "a yes from before the question")
	})
	t.Run("a line", func(t *testing.T) {
		in, _ := typedAhead(t, "first\nsecond\n")
		ctx, stop := context.WithTimeout(t.Context(), 20*time.Second)
		defer stop()
		p := newPrompter(in, &bytes.Buffer{}).until(ctx)
		for _, want := range []string{"first", "second"} {
			if got, err := p.line("Line"); err != nil || got != want {
				t.Fatalf("line = %q, %v; want %q", got, err, want)
			}
		}
	})
}
