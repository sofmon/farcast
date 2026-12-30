package gcloudtest

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The terminal, as a block names it (setupblock.TerminalOut and TerminalIn,
// which setupblock's tests hold equal to these). Run replaces them in its copy
// of a block only: a question goes to standard error, and its answer is read
// from descriptor 3, the answers Run is given.
const (
	TTYOut = ">/dev/tty"
	TTYIn  = "</dev/tty"
)

// The harness's replacements for the terminal, in its copy. copyRest is
// RunRest's, where the shell reads its commands and the answers from one
// input.
const (
	copyOut  = ">&2"
	copyIn   = "<&3"
	copyRest = "<&0"
)

// runTimeout bounds one run of a block.
const runTimeout = 5 * time.Minute

// Fake is one fake gcloud: a wrapper named gcloud, a sleep that only
// records its argument, a python3 that looks names up in a list (SetNames) and
// drops what was typed ahead (TypeAhead), and a mktemp that makes its file in the run's TMPDIR, in a directory first on the PATH blocks run with; and a state
// file.
type Fake struct {
	t     testing.TB
	dir   string
	bin   string
	state string
	runs  int
	// typed is what TypeAhead gave, before the answer typedAt.
	typedAt int
	typed   string
}

// question is the end of a prompt: a y/N's, or, of a list the block numbered,
// a number's.
var question = regexp.MustCompile(`\[(?:y|1-[0-9]+)/N\] `)

// Result is one run of a block: what it printed, its exit code, how many
// questions it asked, y/N or for a number, and each sleep's argument, in
// order.
type Result struct {
	Stdout, Stderr string
	Code           int
	Prompts        int
	Sleeps         []string
	// Copy is the text the shell ran: the block, its terminal replaced.
	Copy string
}

// New makes a fake gcloud holding st, in a directory of t's. It skips t
// where there is no POSIX sh. The test binary's TestMain must call IfInvoked
// first; New checks that it does, by asking the wrapper for the project's
// number, before it holds st. A project that is not made yet has no answer to
// that, so the check asks about its world as if it were.
func New(t testing.TB, st State) *Fake {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the blocks run under a POSIX sh")
	}
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skipf("no /bin/sh here: %v", err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	f := &Fake{t: t, dir: dir, bin: filepath.Join(dir, "bin"), state: filepath.Join(dir, "state.json")}
	if err := os.Mkdir(f.bin, 0o700); err != nil {
		t.Fatal(err)
	}
	// The wrapper exports GORACE with atexit_sleep_ms=0: a race-enabled
	// binary otherwise sleeps a second at every exit with status 0.
	gcloud := "#!/bin/sh\n" +
		StateEnv + "=" + shellQuote(f.state) + "\nexport " + StateEnv + "\n" +
		"GORACE=\"${GORACE:+$GORACE }atexit_sleep_ms=0\"\nexport GORACE\n" +
		"exec " + shellQuote(exe) + " " + shellQuote(wrapperArgs[0]) + " " + wrapperArgs[1] + " \"$@\"\n"
	sleep := "#!/bin/sh\nprintf '%s\\n' \"$*\" >>" + shellQuote(filepath.Join(dir, "sleeps")) + "\n"
	// mktemp with no argument makes its file in the run's TMPDIR, where Run
	// looks for what a block left: macOS's own makes it in the user's
	// temporary directory whatever TMPDIR says.
	system := ""
	for _, p := range []string{"/usr/bin/mktemp", "/bin/mktemp"} {
		if _, err := os.Stat(p); err == nil {
			system = p
			break
		}
	}
	if system == "" {
		t.Skip("no mktemp here")
	}
	mktemp := "#!/bin/sh\nif [ \"$#\" -eq 0 ]; then\n  exec " + shellQuote(system) + " \"${TMPDIR:?}/tmp.XXXXXXXXXX\"\nfi\nexec " + shellQuote(system) + " \"$@\"\n"
	// python3 runs no program. It answers what the blocks' one program for names
	// would, from the names that SetNames gave; and for the one that drops
	// what was typed, it reads as much of its input as TypeAhead gave, unless
	// that is a paste.
	python := "#!/bin/sh\ncase \"$#$3\" in 3*tcflush*)\n  n=\"$(cat " + shellQuote(filepath.Join(dir, "typed")) + ")\"\n" +
		"  [ \"$n\" -ge 20 ] || dd bs=1 count=\"$n\" of=/dev/null 2>/dev/null\n  exit ;;\nesac\n[ \"$#\" -eq 4 ] && [ \"$1\" = -I ] && [ \"$2\" = -c ] || exit 1\ncase \"$3\" in *socket.getaddrinfo*) ;; *) exit 1 ;; esac\n" +
		"N=\"$4\" awk '$2 == ENVIRON[\"N\"] { if ($1 == \"" + Unseen + "\") bad = 1; else print $1 } END { exit bad ? 3 : 0 }' " + shellQuote(filepath.Join(dir, "names")) + "\n"
	if err := os.WriteFile(filepath.Join(dir, "names"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "typed"), []byte("0"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"gcloud": gcloud, "sleep": sleep, "mktemp": mktemp, "python3": python} {
		if err := os.WriteFile(filepath.Join(f.bin, name), []byte(text), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// The check runs against the world alone, so that it meets none of st's
	// refusals and leaves no mark in its log.
	probe := st.World.Clone()
	probe.Unmade = false
	f.SetState(State{World: probe})
	ctx, cancel := context.WithTimeout(context.Background(), runTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(f.bin, "gcloud"), "projects", "describe", st.World.Project, "--format=value(projectNumber)", "--quiet")
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	out, err := cmd.Output()
	if err != nil || string(out) != st.World.Number+"\n" {
		t.Fatalf("the fake gcloud did not answer (%v); does this test binary's TestMain call gcloudtest.IfInvoked first?", err)
	}
	f.SetState(st)
	return f
}

// Unseen, in the place of an address, is a name that cannot be looked up.
const Unseen = "?"

// SetNames replaces what DNS knows: the addresses of each name.
func (f *Fake) SetNames(names map[string][]string) {
	f.t.Helper()
	var b strings.Builder
	for n, addresses := range names {
		for _, a := range addresses {
			b.WriteString(a + " " + n + "\n")
		}
	}
	if err := os.WriteFile(filepath.Join(f.dir, "names"), []byte(b.String()), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

// TypeAhead has text typed before the block asks anything after its first
// answered questions: the next Run's answers from the one at have it before
// them. It stays for that run alone.
func (f *Fake) TypeAhead(at int, text string) { f.typedAt, f.typed = at, text }

// State is the fake's state now.
func (f *Fake) State() State {
	f.t.Helper()
	st, err := Load(f.state)
	if err != nil {
		f.t.Fatal(err)
	}
	return st
}

// SetState replaces the fake's state.
func (f *Fake) SetState(st State) {
	f.t.Helper()
	if err := st.Save(f.state); err != nil {
		f.t.Fatal(err)
	}
}

// Update changes the fake's state with change.
func (f *Fake) Update(change func(*State)) {
	f.t.Helper()
	st := f.State()
	change(&st)
	f.SetState(st)
}

// Run runs block with /bin/sh as an Owner's paste would, against the fake:
// the shell's PATH has the fake's gcloud and sleep first, then /usr/bin and
// /bin; HOME and TMPDIR are fresh directories of the run's; LC_ALL is C.
// The block's terminal is replaced in the copy the shell runs (TTYOut,
// TTYIn), and its answers are read, a line each, from answers.
//
// It fails the test if the fake met an invocation it does not model (and
// clears the list), if the block printed a line of the fake's own (Marker),
// or if the block left a file in TMPDIR, where the fake's mktemp makes its
// files.
func (f *Fake) Run(block string, answers ...string) Result {
	f.t.Helper()
	return f.run(strings.ReplaceAll(strings.ReplaceAll(block, TTYOut, copyOut), TTYIn, copyIn), false, answers)
}

// RunRest runs block as the shell it is pasted into runs a second paste of
// it, made while the first waits at its question: the first line is gone,
// taken for that question's answer, and the shell reads the rest line by line
// from the terminal, which each question's answer is read from too. The shell
// is bash, as Cloud Shell's is, and it skips the test where there is none. It
// fails the test as Run does.
func (f *Fake) RunRest(block string) Result {
	f.t.Helper()
	_, rest, _ := strings.Cut(block, "\n")
	return f.run(strings.ReplaceAll(strings.ReplaceAll(rest, TTYOut, copyOut), TTYIn, copyRest), true, nil)
}

// run runs text, a copy whose terminal is replaced: a script /bin/sh is
// given, or, with rest, what bash reads as its own input.
func (f *Fake) run(text string, rest bool, answers []string) Result {
	f.t.Helper()
	shell := "/bin/sh"
	if rest {
		shell = "/bin/bash"
		if _, err := os.Stat(shell); err != nil {
			f.t.Skipf("no bash here: %v", err)
		}
	}
	f.runs++
	run := filepath.Join(f.dir, "run-"+strconv.Itoa(f.runs))
	tmp, home := filepath.Join(run, "tmp"), filepath.Join(run, "home")
	for _, d := range []string{run, tmp, home} {
		if err := os.Mkdir(d, 0o700); err != nil {
			f.t.Fatal(err)
		}
	}
	if strings.Contains(text, "/dev/tty") {
		f.t.Fatal("the block names /dev/tty other than as a question's prompt or its answer")
	}
	script, answerFile := filepath.Join(run, "block.sh"), filepath.Join(run, "answers")
	var a string
	for i, ans := range answers {
		if i == f.typedAt {
			a += f.typed
		}
		a += ans + "\n"
	}
	if err := os.WriteFile(filepath.Join(f.dir, "typed"), []byte(strconv.Itoa(len(f.typed))), 0o600); err != nil {
		f.t.Fatal(err)
	}
	f.typedAt, f.typed = 0, ""
	for p, b := range map[string]string{script: text, answerFile: a} {
		if err := os.WriteFile(p, []byte(b), 0o600); err != nil {
			f.t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(f.dir, "sleeps"), nil, 0o600); err != nil {
		f.t.Fatal(err)
	}
	in, err := os.Open(answerFile)
	if err != nil {
		f.t.Fatal(err)
	}
	defer func() { _ = in.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), runTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, shell, script)
	if rest {
		typed, err := os.Open(script)
		if err != nil {
			f.t.Fatal(err)
		}
		defer func() { _ = typed.Close() }()
		cmd = exec.CommandContext(ctx, shell)
		cmd.Stdin = typed
	}
	cmd.Dir = run
	cmd.Env = []string{"PATH=" + f.bin + ":/usr/bin:/bin", "HOME=" + home, "TMPDIR=" + tmp, "LC_ALL=C", "LANG=C"}
	cmd.ExtraFiles = []*os.File{in}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	res := Result{Copy: text}
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) || ctx.Err() != nil {
			f.t.Fatalf("the block did not run to its end: %v\n%s", err, stderr.String())
		}
		res.Code = ee.ExitCode()
	}
	res.Stdout, res.Stderr = stdout.String(), stderr.String()
	res.Prompts = len(question.FindAllStringIndex(res.Stderr, -1))
	if raw, err := os.ReadFile(filepath.Join(f.dir, "sleeps")); err == nil && len(raw) > 0 {
		res.Sleeps = strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	}
	st := f.State()
	if len(st.Unmodelled) > 0 {
		f.t.Errorf("the block called gcloud in a way the fake does not model:\n%s", strings.Join(st.Unmodelled, "\n"))
		st.Unmodelled = nil
		f.SetState(st)
	}
	if strings.Contains(res.Stdout, Marker) || strings.Contains(res.Stderr, Marker) {
		f.t.Errorf("the block printed a line of gcloud's own:\n%s%s", res.Stdout, res.Stderr)
	}
	if left, err := os.ReadDir(tmp); err != nil || len(left) > 0 {
		f.t.Errorf("the block left %d files in its TMPDIR (%v)", len(left), err)
	}
	return res
}
