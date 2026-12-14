package cli

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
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
