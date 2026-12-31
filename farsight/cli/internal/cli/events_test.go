package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
)

// The wizard's step W5 (docs/design/install-wizard-design.md §5.8): --events
// and the lines a run writes under it.

// eventsVectorFiles are the vectors under testdata/events, one run's stderr
// each, a line for each event or warning (TestEveryVectorFileIsProduced).
var eventsVectorFiles = []string{
	"verify", "not_json", // TestVerifyEventsVectors
	"warnings",                                 // TestWarningEventsVector
	"connect", "reader_grant", "kernel_deploy", // TestCommandEventsVectors
	"install", // TestInstallEventsVector, events_install_test.go
	"release", // TestReleaseEventsVector, events_release_test.go
}

// checkEventsVector holds one run's stderr to its vector.
func checkEventsVector(t *testing.T, name string, got string) {
	t.Helper()
	checkVectorFile(t, "events", name+".txt", []byte(got))
}

// eventsRun is one command line through the router with -o json --events
// before it.
func eventsRun(dir config.Dir, in io.Reader, args ...string) (stdout, stderr string, code int) {
	var out, errb bytes.Buffer
	code = run(context.Background(), append([]string{"farcast", "--config", dir.Path(), "-o", "json", "--events"}, args...), in, &out, &errb)
	return out.String(), errb.String(), code
}

// eventLines is stderr as lines of this schema, and nothing else.
func eventLines(t *testing.T, stderr string) []eventLine {
	t.Helper()
	if stderr == "" {
		return nil
	}
	if !strings.HasSuffix(stderr, "\n") {
		t.Fatalf("stderr does not end its last line: %q", printable(stderr))
	}
	var out []eventLine
	for _, line := range strings.Split(strings.TrimSuffix(stderr, "\n"), "\n") {
		dec := json.NewDecoder(strings.NewReader(line))
		dec.DisallowUnknownFields()
		var l eventLine
		if err := dec.Decode(&l); err != nil || dec.More() || l.Schema != eventsSchema || (l.Kind != "event" && l.Kind != "warning") {
			t.Fatalf("not one line of --events (%v): %q", err, printable(line))
		}
		out = append(out, l)
	}
	return out
}

// eventCodes are the warnings' codes of lines, in their order.
func eventCodes(lines []eventLine) []string {
	var out []string
	for _, l := range lines {
		if l.Kind == "warning" {
			out = append(out, l.Code)
		}
	}
	return out
}

// testEventLog is a log over a buffer, at a fixed time.
func testEventLog() (*eventLog, *bytes.Buffer) {
	var buf bytes.Buffer
	return newEventLog(&buf, "install", vectorClock), &buf
}

// --events goes with -o json and not with -v, on either side of the command:
// a usage error in plain text otherwise, before the config is read.
func TestEventsFlagIsRefused(t *testing.T) {
	dir := vectorConfigDir(t)
	if err := os.WriteFile(filepath.Join(dir.Path(), "config.yaml"), []byte("broken: ["), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		args []string
		want string
	}{
		{[]string{"--events", "version"}, msgEventsNeedJSON},
		{[]string{"version", "--events"}, msgEventsNeedJSON},
		{[]string{"-o", "human", "version", "--events"}, msgEventsNeedJSON},
		{[]string{"--events", "-v", "version"}, msgEventsNeedJSON},
		{[]string{"-o", "json", "--events", "-v", "version"}, msgEventsVerbose},
		{[]string{"-v", "version", "--events", "--output", "json"}, msgEventsVerbose},
	} {
		stdout, stderr, code := routerRun(t, dir, row.args...)
		if code != 2 || stdout != "" || stderr != "farcast: "+row.want+"\n" {
			t.Errorf("%q: exit %d, stdout %q, stderr %q; want exit 2 and %q", row.args, code, printable(stdout), printable(stderr), row.want)
		}
	}
	// And with both as they go, the config is read, and refused in the
	// envelope alone.
	if stdout, stderr, code := eventsRun(dir, noRead{t}, "version"); code != 1 || stderr != "" || !strings.HasPrefix(stdout, `{"error":`) {
		t.Errorf("a config that does not parse: exit %d, stdout %q, stderr %q", code, printable(stdout), printable(stderr))
	}
}

// Every command takes the flag, and one with nothing to say says nothing.
func TestEventsGoesWithEveryCommand(t *testing.T) {
	dir := vectorConfigDir(t)
	for _, c := range defaultRegistry().Commands() {
		// The operand, --no-such-flag, ends each before it does anything.
		_, stderr, code := eventsRun(dir, noRead{t}, c.Name(), "--no-such-flag")
		if code != 2 || !strings.Contains(stderr, "no-such-flag") {
			t.Errorf("%s: exit %d, stderr %q; want its unknown flag refused, and --events taken", c.Name(), code, printable(stderr))
		}
	}
	for _, args := range [][]string{{"version"}, {"instances"}, {"world", "nowhere"}, {"install", "--check"}} {
		plain, plainErr, plainCode := routerRun(t, dir, append([]string{"-o", "json"}, args...)...)
		stdout, stderr, code := eventsRun(dir, noRead{t}, args...)
		if code != plainCode || stderr != "" || plainErr != "" {
			t.Errorf("%q: exit %d, stderr %q; without --events %d, %q", args, code, printable(stderr), plainCode, printable(plainErr))
		}
		if args[0] != "instances" && args[0] != "install" && stdout != plain {
			t.Errorf("%q: stdout moved with --events:\n%s\n%s", args, printable(plain), printable(stdout))
		}
	}
}

// A line names the command in the plan's words, and never a word that is
// not a command's.
func TestEventCommand(t *testing.T) {
	reg := defaultRegistry()
	for _, row := range []struct {
		name string
		args []string
		want string
	}{
		{"install", []string{"proj-atlas"}, "install"},
		{"reader", []string{"grant", "atlas"}, "reader grant"},
		{"kernel", []string{"deploy"}, "kernel deploy"},
		{"storage", []string{"key", "pin", "atlas"}, "storage key pin"},
		{"storage", []string{"key", "proj-atlas"}, "storage key"},
		{"reader", []string{"proj-atlas"}, "reader"},
		{"reader", nil, "reader"},
	} {
		cmd, ok := reg.Lookup(row.name)
		if !ok {
			t.Fatalf("no command %s", row.name)
		}
		if got := eventCommand(row.name, cmd, row.args); got != row.want {
			t.Errorf("%s %q is %q, want %q", row.name, row.args, got, row.want)
		}
	}
}

// oneWrite records each Write apart.
type oneWrite struct{ writes []string }

func (w *oneWrite) Write(p []byte) (int, error) {
	w.writes = append(w.writes, string(p))
	return len(p), nil
}

// Each line is one Write of one whole line, whatever it says, in the order
// said.
func TestEventsAreOneWriteALine(t *testing.T) {
	var w oneWrite
	l := newEventLog(&w, "connect", vectorClock)
	l.begin(phasePush, partFatLine)
	l.wait(phasePush, partFatLine, eventWaited{})
	l.wait(phasePush, "", eventWaited{attempt: 2, retryIn: 1500 * time.Millisecond, until: vectorNow.Add(time.Minute)})
	l.end(phasePush, partFatLine)
	l.warn(warnAnchorExpiring, warningOf{instance: "a\nb", role: "reader"})
	l.warn(warnFilesLeft, warningOf{left: "entry"})
	at := `"at":"2026-11-12T10:00:00Z"`
	event := `{"schema":1,"kind":"event","command":"connect","phase":"push","state":`
	warning := `{"schema":1,"kind":"warning","command":"connect","code":`
	want := []string{
		event + `"begin",` + at + `,"part":"fatline"}` + "\n",
		event + `"wait",` + at + `,"part":"fatline"}` + "\n",
		event + `"wait",` + at + `,"attempt":2,"retry_in_s":2,"until":"2026-11-12T10:01:00Z"}` + "\n",
		event + `"end",` + at + `,"part":"fatline"}` + "\n",
		warning + `"anchor_expiring",` + at + `,"instance":"a\nb","role":"reader"}` + "\n",
		warning + `"files_left",` + at + `,"left":"entry"}` + "\n",
	}
	if !slices.Equal(w.writes, want) {
		t.Errorf("wrote\n%q\nwant\n%q", w.writes, want)
	}
}

// Text written to stderr's place is never passed on: the first of a run is
// told of by one line, and blank text by none.
func TestEventsTellOfForeignTextOnce(t *testing.T) {
	l, buf := testEventLog()
	for _, s := range []string{"", "\n", " \t\n"} {
		if n, err := io.WriteString(l, s); n != len(s) || err != nil {
			t.Errorf("a write of %q: %d, %v", s, n, err)
		}
	}
	if buf.Len() != 0 {
		t.Errorf("blank text was told of: %q", buf.String())
	}
	const secret = "Warning (cluster): europe-west4-docker.pkg.dev/proj-atlas/farcast\nand more"
	for range 3 {
		if n, err := fmt.Fprintln(l, secret); n != len(secret)+1 || err != nil {
			t.Errorf("a write of text: %d, %v", n, err)
		}
	}
	if got := eventCodes(eventLines(t, buf.String())); !slices.Equal(got, []string{warnOther}) {
		t.Errorf("said %q, want one %s", got, warnOther)
	}
	quotesNoneOf(t, "the line", buf.String(), []string{"proj-atlas", "Warning", "more"})
}

// Through the router: what a command writes on stderr of its own becomes the
// one line, and stdout is what it is without the flag. A usage error the
// command itself finds stays plain text, after the lines.
func TestEventsTakeStderrsPlace(t *testing.T) {
	setRouterNow(t, vectorNow)
	dir := vectorConfigDir(t)
	lab := vectorMeta()
	lab.Name, lab.Reader = "lab", nil
	writeRecord(t, dir, lab)
	if _, stderr, code := routerRun(t, dir, "reader", "init", "lab"); code != 0 {
		t.Fatalf("reader init: exit %d:\n%s", code, printable(stderr))
	}
	args := []string{"reader", "init", "lab", "--days", "30"}
	plain, note, _ := routerRun(t, dir, append([]string{"-o", "json"}, args...)...)
	if !strings.HasPrefix(note, "Note: instances/lab/reader.key exists") {
		t.Fatalf("reader init said %q; the test shows nothing", printable(note))
	}
	stdout, stderr, code := eventsRun(dir, noRead{t}, args...)
	lines := eventLines(t, stderr)
	if code != 0 || stdout != plain || len(lines) != 1 || lines[0].Code != warnOther || lines[0].Command != "reader init" {
		t.Errorf("exit %d, said %+v, stdout\n%s\nwant\n%s", code, lines, printable(stdout), printable(plain))
	}

	_, stderr, code = eventsRun(dir, noRead{t}, "kernel", "deploy", "lab")
	line, usage, _ := strings.Cut(stderr, "\n")
	if code != 2 || !strings.HasPrefix(usage, "farcast kernel: ") || !slices.Equal(eventCodes(eventLines(t, line+"\n")), []string{warnBelowFloor}) {
		t.Errorf("a usage error: exit %d, stderr\n%s", code, printable(stderr))
	}
}

// Go's own logger, which net/http writes to, says its text by the one line
// too while a run goes on, and is what it was after it.
func TestEventsTakeGosLoggersPlace(t *testing.T) {
	if goLogger != log.Default() {
		t.Fatal("a run under --events points another logger at its lines than Go's own")
	}
	setRouterNow(t, vectorNow)
	var own bytes.Buffer
	logger, environment := goLogger, unsafeEnvironment
	t.Cleanup(func() { goLogger, unsafeEnvironment = logger, environment })
	goLogger = log.New(&own, "", 0)
	unsafeEnvironment = func() error {
		goLogger.Print("stray bytes of a server")
		return environment()
	}
	stdout, stderr, code := eventsRun(vectorConfigDir(t), noRead{t}, "instances")
	if code != 0 || stdout == "" || !slices.Contains(eventCodes(eventLines(t, stderr)), warnOther) || strings.Contains(stderr, "stray") {
		t.Errorf("exit %d, stderr\n%s", code, printable(stderr))
	}
	goLogger.Print("after the run")
	if own.String() != "after the run\n" {
		t.Errorf("Go's logger wrote %q of its own; want what came after the run alone", own.String())
	}
}

// lockedLines is a writer two goroutines may share, which holds each Write.
type lockedLines struct {
	mu sync.Mutex
	n  int
	bytes.Buffer
}

func (w *lockedLines) Write(p []byte) (int, error) {
	// The log's own lock is what is tested, so a torn line would show: a
	// Write in two halves, with the lock let go between them.
	w.mu.Lock()
	w.n++
	_, _ = w.Buffer.Write(p[:len(p)/2])
	w.mu.Unlock()
	time.Sleep(time.Microsecond)
	w.mu.Lock()
	_, _ = w.Buffer.Write(p[len(p)/2:])
	w.mu.Unlock()
	return len(p), nil
}

// No line is torn or lost between goroutines: a ticker's, the command's, and
// the cluster client's warnings.
func TestEventsAreWholeBetweenGoroutines(t *testing.T) {
	var w lockedLines
	l := newEventLog(&w, "connect", vectorClock)
	stop := l.beat(phaseRolloutWait, "", 50*time.Microsecond, vectorNow.Add(3*time.Minute))
	const each = 50
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for i := range each {
				l.wait(phaseLBWait, "", eventWaited{attempt: i + 1})
				fprintln(l, "a server's words")
			}
		})
	}
	wg.Wait()
	stop()
	stop() // again is no error
	said := w.String()
	lines := eventLines(t, said)
	counts := map[string]int{}
	for _, l := range lines {
		counts[l.Phase+l.Code]++
	}
	if counts[phaseLBWait] != 4*each || counts[warnOther] != 1 || len(lines) != w.n {
		t.Errorf("%v in %d writes; want %d waits and one %s", counts, w.n, 4*each, warnOther)
	}
	time.Sleep(time.Millisecond)
	if w.String() != said {
		t.Error("the sign of life went on after it was stopped")
	}
}

// A sign of life is a wait of its phase, with its bound where it has one.
func TestEventsBeat(t *testing.T) {
	var w lockedLines
	l := newEventLog(&w, "connect", vectorClock)
	stop := l.beat(phaseRolloutWait, partFatLine, time.Millisecond, vectorNow.Add(3*time.Minute))
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		w.mu.Lock()
		n := w.n
		w.mu.Unlock()
		if n > 0 || time.Now().After(deadline) {
			break
		}
	}
	stop()
	lines := eventLines(t, w.String())
	if len(lines) == 0 {
		t.Fatal("no sign of life in 10 seconds")
	}
	for _, l := range lines {
		if l.Phase != phaseRolloutWait || l.State != eventWait || l.Part != partFatLine || l.Until == nil || l.Attempt != 0 {
			t.Errorf("a sign of life is %+v", l)
		}
	}
}

// A nil log, which is every run without --events, says nothing and asks for
// nothing.
func TestNoEventLogSaysNothing(t *testing.T) {
	var l *eventLog
	l.begin(phasePush, "")
	l.wait(phasePush, "", eventWaited{attempt: 1})
	l.end(phasePush, "")
	l.warn(warnOther, warningOf{})
	l.beat(phasePush, "", time.Nanosecond, time.Time{})()
	if l.settling(phaseVerifyTokens) != nil {
		t.Error("a nil log gives the settle rule a hook")
	}
	if eventsOf(io.Discard) != nil || eventsOf(nil) != nil {
		t.Error("a writer that is no log is taken for one")
	}
}

// A log that was told the part its run is at gives it to each line that names
// none, a beat's and a warning's too, until it is told another.
func TestEventsNameThePartARunIsAt(t *testing.T) {
	l, buf := testEventLog()
	beats, ticked := make(chan time.Time), eventTicks
	eventTicks = func(time.Duration) (<-chan time.Time, func()) { return beats, func() {} }
	t.Cleanup(func() { eventTicks = ticked })
	say := func() {
		_ = l.step(phaseRegistry, "")(nil)
		pushed := l.beating(phasePush, partShrike, 0)
		beats <- time.Time{}
		_ = pushed(nil)
		addressed := l.beating(phaseLBWait, "", time.Minute)
		beats <- time.Time{}
		_ = addressed(nil)
		l.warn(warnRolloutUnfinished, warningOf{})
	}
	for _, part := range []string{"", partFatLine, partReader, ""} {
		if part != "" || buf.Len() > 0 { // a log that was told nothing is at none
			l.atPart(part)
		}
		buf.Reset()
		say()
		var got []string
		for _, line := range eventLines(t, buf.String()) {
			got = append(got, line.Phase+line.Code+" "+line.State+" "+line.Part)
		}
		want := []string{
			"registry begin " + part, "registry end " + part, "push begin shrike", "push wait shrike", "push end shrike",
			"lb.wait begin " + part, "lb.wait wait " + part, "lb.wait end " + part, "rollout_unfinished  " + part,
		}
		if !slices.Equal(got, want) {
			t.Errorf("at the part %q it said\n%q\nwant\n%q", part, got, want)
		}
	}
	(*eventLog)(nil).atPart(partReader) // a run without --events
}

// storage.wait never tells of a next try that would come after its end, as
// the line itself says both times. The other waits say what they were given.
func TestStorageWaitTellsOfNoTryPastItsEnd(t *testing.T) {
	const s, ms = time.Second, time.Millisecond
	var buf bytes.Buffer
	now := vectorNow.Add(900 * ms)
	l := newEventLog(&buf, "install", func() time.Time { return now })
	for _, row := range []struct {
		phase         string
		retryIn, left time.Duration
		want          int
	}{
		{phaseStorageWait, 10 * s, time.Minute, 10},
		{phaseStorageWait, 9500 * ms, time.Minute, 10},
		{phaseStorageWait, 10 * s, 10 * s, 10},
		{phaseStorageWait, 10 * s, 3300 * ms, 3},
		{phaseStorageWait, 3300 * ms, 3300 * ms, 3},
		{phaseStorageWait, 400 * ms, 400 * ms, 0},
		{phaseStorageWait, 10 * s, -time.Minute, 0},
		{phaseWarmUp, 10 * s, 3300 * ms, 10},
	} {
		buf.Reset()
		l.wait(row.phase, partDatasphered, eventWaited{attempt: 2, retryIn: row.retryIn, until: now.Add(row.left)})
		got := eventLines(t, buf.String())[0]
		next, until := time.Time(got.At).Add(time.Duration(got.RetryInS)*s), time.Time(*got.Until)
		if got.RetryInS != row.want || got.Attempt != 2 || (row.want > 0 && row.phase == phaseStorageWait && next.After(until)) {
			t.Errorf("%s with %s left and a try in %s says %s", row.phase, row.left, row.retryIn, buf.String())
		}
	}
	buf.Reset()
	l.wait(phaseStorageWait, partDatasphered, eventWaited{attempt: 1, retryIn: 10 * s})
	if got := eventLines(t, buf.String())[0]; got.RetryInS != 10 || got.Until != nil {
		t.Errorf("with no end it says %s", buf.String())
	}
}

// brokenPipe is a stderr whose reader has gone.
type brokenPipe struct{ tried int }

func (w *brokenPipe) Write([]byte) (int, error) {
	w.tried++
	return 0, errors.New("test: nobody reads stderr")
}

// verifyWaits runs --verify-only of the vectors' pending install, with the
// flags given before it, against a Google that takes the providers and the
// bindings 15 seconds in and the reader's grant on the pool 15 after that.
// The router's clock is the settle rule's, so each line's time is its own.
func verifyWaits(t *testing.T, stderr io.Writer, flags ...string) (stdout string, code int) {
	t.Helper()
	useVectorInstallStamp(t)
	dir := vectorConfigDir(t)
	p := vectorPending(config.PendingCoordinatesReceived)
	p.CreatedAt = settleT0
	ids := makeVectorPending(t, dir, p, true)
	fed := kubetest.NewFederation(t)
	useCertificateSeams(t, fed)
	e := entryOf(t, p)
	clock := &fakeSettleClock{t: settleT0, fail: func(n int) error {
		switch n {
		case 2:
			fed.AddProvider(vecCertNumber, p.Draw.Pool, p.Draw.ReaderProvider, ids[0].AnchorDER(), ids[0].ID().Hex())
			fed.AddProvider(vecCertNumber, p.Draw.Pool, p.Draw.WriterProvider, ids[1].AnchorDER(), ids[1].ID().Hex())
			fed.Bind(ids[0].ID().Hex(), e.readerEmail)
			fed.Bind(ids[1].ID().Hex(), e.writerEmail)
		case 4:
			fed.GrantPoolViewer(e.readerEmail)
		}
		return nil
	}}
	prevSettle, prevRouter := installSettleClock, routerNow
	installSettleClock, routerNow = clock.clock, func() time.Time { return clock.t }
	t.Cleanup(func() { installSettleClock, routerNow = prevSettle, prevRouter })
	var out bytes.Buffer
	args := append(append([]string{"farcast", "--config", dir.Path()}, flags...), "install", "--name", "atlas", "--verify-only")
	code = run(context.Background(), args, noRead{t}, &out, stderr)
	return out.String(), code
}

// The verification's events, and the same run's with a panic's text in the
// middle, which a reader shows and does not decode. Neither names an ID, and
// stdout is the document's own vector.
func TestVerifyEventsVectors(t *testing.T) {
	var errb bytes.Buffer
	stdout, code := verifyWaits(t, &errb, "-o", "json", "--events")
	if code != 0 {
		t.Fatalf("install --verify-only: exit %d:\n%s", code, printable(stdout))
	}
	checkVector(t, "install", "verified", []byte(stdout))
	said := errb.String()
	quotesNoneOf(t, "stderr", said, append(vecCertSecrets(t), "proj-atlas", "atlas"))
	var got []string
	for _, l := range eventLines(t, said) {
		if l.Command != "install" || l.Kind != "event" {
			t.Errorf("a line of the verification is %+v", l)
		}
		got = append(got, fmt.Sprintf("%s %s %d %d", l.Phase, l.State, l.Attempt, l.RetryInS))
	}
	want := []string{"verify.tokens begin 0 0", "verify.tokens wait 1 5", "verify.tokens wait 2 10", "verify.tokens end 0 0",
		"verify.read_back begin 0 0", "verify.read_back wait 1 5", "verify.read_back wait 2 10", "verify.read_back end 0 0"}
	if !slices.Equal(got, want) {
		t.Errorf("said\n%q\nwant\n%q", got, want)
	}
	checkEventsVector(t, "verify", said)

	lines := strings.SplitAfter(said, "\n")
	const panicked = "panic: runtime error: invalid memory address or nil pointer dereference\n\ngoroutine 1 [running]:\nmain.main()\n"
	checkEventsVector(t, "not_json", strings.Join(lines[:3], "")+panicked+strings.Join(lines[3:], ""))
}

// The run ends as it does without --events when nobody reads its events, and
// the verification's text and its document are what they were without it.
func TestEventsNeverEndARun(t *testing.T) {
	want, err := os.ReadFile(filepath.Join("testdata", "install", "verified.json"))
	if err != nil {
		t.Fatal(err)
	}
	var gone brokenPipe
	stdout, code := verifyWaits(t, &gone, "-o", "json", "--events")
	if code != 0 || stdout != string(want) || gone.tried == 0 {
		t.Errorf("exit %d after %d lines nobody read, stdout\n%s", code, gone.tried, printable(stdout))
	}
	var plain, human bytes.Buffer
	if stdout, code := verifyWaits(t, &plain, "-o", "json"); code != 0 || stdout != string(want) || plain.Len() != 0 {
		t.Errorf("without --events: exit %d, stderr %q, stdout\n%s", code, printable(plain.String()), printable(stdout))
	}
	if _, code := verifyWaits(t, &human); code != 0 || human.String() != msgVerifying+"\n" {
		t.Errorf("in words: exit %d, stderr %q; want %q alone", code, printable(human.String()), msgVerifying)
	}
}

// A verification that fails ends no phase: stdout's envelope says why. An
// entry verified before has no phase.
func TestVerifyEventsWithoutAnEnd(t *testing.T) {
	r := newVerifyRig(t)
	m3b14cPending(t, r.dir, "atlas", r.prov, config.RouteCertificate, config.PendingCoordinatesReceived, nil)
	stdout, stderr, code := eventsRun(r.dir, noRead{t}, "install", "--name", "atlas", "--verify-only")
	lines := eventLines(t, stderr)
	if code != 1 || !strings.HasPrefix(stdout, `{"error":`) || len(lines) != 2 ||
		lines[0].Phase != phaseVerifyTokens || lines[0].State != eventBegin || lines[1].State != eventWait {
		t.Errorf("a setup nobody made: exit %d, said %+v", code, lines)
	}
	r = newVerifyRig(t)
	e := pendingAtVerified(t, r.dir, "atlas", r.prov, config.RouteCertificate, r.fed)
	if _, stderr, code := eventsRun(r.dir, noRead{t}, "install", "--name", "atlas", "--verify-only"); code != 0 || stderr != "" {
		t.Errorf("a setup verified before: exit %d, stderr %q; want nothing said", code, printable(stderr))
	}
	quotesNoneOf(t, "stderr", stderr, m3b14cValues(e))
}

// The warnings a fresh install can give and the router's five, by code, in
// one run; and the same run without --events says them in words.
func TestWarningEventsVector(t *testing.T) {
	setRouterNow(t, vectorNow)
	day := 24 * time.Hour
	make := func(t *testing.T) config.Dir {
		dir := vectorConfigDir(t)
		anchorRecord(t, dir, "beacon", vectorCertIdentity(config.RouteCertificate, vectorNow.Add(-day), vectorNow.Add(30*day)))
		tunnelRecord(t, dir, "ember", vectorNow.Add(-day))
		tunnelRecord(t, dir, "fjord", vectorNow.Add(20*day))
		for _, e := range []pendingVectorEntry{
			{"comet", config.PendingInstall, config.PendingSetupShown, vectorNow.Add(-8 * day)},
			{"delta", config.PendingDeviceAdd, config.PendingSetupShown, vectorNow.Add(-9 * day)},
		} {
			writePendingVector(t, dir, e)
		}
		return dir
	}
	args := []string{"install", "--name", "atlas", "--project", "proj-atlas", "--region", "us-central1-a", "--cost-limit", "30", "--setup-only"}
	_, said, code := eventsRun(make(t), noRead{t}, args...)
	if code != 0 {
		t.Fatalf("exit %d:\n%s", code, printable(said))
	}
	var got []string
	for _, l := range eventLines(t, said) {
		got = append(got, strings.TrimRight(strings.Join([]string{l.Code, l.Instance, l.Role + l.Entry}, " "), " "))
	}
	want := []string{"anchor_expired beacon reader", "anchor_expiring beacon writer", "tunnel_expired ember", "tunnel_expiring fjord",
		"pending_stale comet install", "pending_stale delta device",
		"below_floor", "not_in_catalogue", "not_region_shaped"}
	if !slices.Equal(got, want) {
		t.Errorf("said\n%q\nwant\n%q", got, want)
	}
	quotesNoneOf(t, "stderr", said, append(vecCertSecrets(t), "proj-atlas", "us-central1"))
	checkEventsVector(t, "warnings", said)

	_, words, code := routerRun(t, make(t), append([]string{"-o", "json"}, args...)...)
	if n := len(warningLines(words)); code != 0 || n != 6 || !strings.Contains(words, floorWarning) || strings.Count(words, "Warning: region ") != 2 {
		t.Errorf("without --events: exit %d, %d of the router's warnings:\n%s", code, n, printable(words))
	}
}

// tunnelRecord writes an instance whose anchors are far from their end, and
// whose private tunnel's two certificates end at end.
func tunnelRecord(t *testing.T, dir config.Dir, name string, end time.Time) {
	t.Helper()
	far := vectorNow.AddDate(1, 0, 0)
	anchorRecord(t, dir, name, vectorCertIdentity(config.RouteCertificate, far, far))
	cert, key := endingAuthority(t, end)
	if err := dir.SaveInstanceMTLS(name, config.MTLSMaterial{
		CACertPEM: cert, CAKeyPEM: key, ClientCertPEM: cert, ClientKeyPEM: key, ServerCertPEM: cert, ServerKeyPEM: key,
	}); err != nil {
		t.Fatal(err)
	}
}

// Every code of the region's, and the floor's, stands in the text's place on
// a log, and the text stays on any other writer.
func TestWarningsByCode(t *testing.T) {
	prov := providerWithRegions(t, &fakeProvider{})
	for _, row := range []struct {
		name string
		say  func(w io.Writer)
		want []string
	}{
		{"open", func(w io.Writer) { warnRegion(w, "atlas", prov, "europe-west4") }, nil},
		{"restricted", func(w io.Writer) { warnRegion(w, "atlas", prov, "me-central2") }, []string{"restricted"}},
		{"unknown", func(w io.Writer) { warnRegion(w, "atlas", prov, "europe-west99") }, []string{"not_in_catalogue"}},
		{"misshapen", func(w io.Writer) { warnRegion(w, "atlas", prov, "us-central1-a") }, []string{"not_in_catalogue", "not_region_shaped"}},
		{"floor", func(w io.Writer) { warnFloor(w, 1) }, []string{"below_floor"}},
		{"above the floor", func(w io.Writer) { warnFloor(w, 1000) }, nil},
	} {
		l, buf := testEventLog()
		row.say(l)
		if got := eventCodes(eventLines(t, buf.String())); !slices.Equal(got, row.want) {
			t.Errorf("%s: said %q, want %q", row.name, got, row.want)
		}
		var words bytes.Buffer
		row.say(&words)
		if (words.Len() != 0) != (len(row.want) != 0) || strings.Contains(words.String(), `"schema"`) {
			t.Errorf("%s: in words %q", row.name, printable(words.String()))
		}
	}
	l, _ := testEventLog()
	if !warnIfBelowFloor(l, config.CostLimit{Amount: 1}, floorFull(&config.InstanceMetadata{}), "x") {
		t.Error("a limit below the floor is not reported to the caller under --events")
	}
}

// What a plan holds as its notices, and a run says again in words, is
// dropped under --events, and is not told of as a text farcast did not
// expect; a version skew is still refused.
func TestEventsDropAPlansNotices(t *testing.T) {
	dec := imageDecision{notices: []string{"a notice"}, replacing: "a replacement"}
	images := workloadImages{fatline: dec, shrike: dec, notice: "a registry"}
	for _, row := range []struct {
		name string
		say  func(env *Env) error
		n    int
	}{
		{"the plan's", func(env *Env) error {
			printNotices(env.Err, plan.Bound{Facts: []plan.Fact{noticeFact("one"), noticeFact("two")}})
			return nil
		}, 2},
		{"connect's", func(env *Env) error { return images.say(env, true) }, 5},
		{"kernel deploy's", func(env *Env) error {
			return preparedKernelDeploy{notices: []string{"one"}, image: dec, readerWarning: "two"}.say(env, true)
		}, 3},
		{"storage deploy's", func(env *Env) error { return preparedStorageDeploy{image: dec, registryNotice: "one"}.say(env, true) }, 2},
	} {
		l, buf := testEventLog()
		l.confirming = true
		if err := row.say(&Env{Err: l, Events: l}); err != nil || buf.Len() != 0 {
			t.Errorf("%s under --confirm: %v, said %q; want nothing", row.name, err, buf.String())
		}
		// No plan held them for a --yes run, or one that asks nothing.
		l, buf = testEventLog()
		if err := row.say(&Env{Err: l, Events: l}); err != nil || !slices.Equal(eventCodes(eventLines(t, buf.String())), []string{warnOther}) {
			t.Errorf("%s with no plan: %v, said %q; want one %s", row.name, err, buf.String(), warnOther)
		}
		var words bytes.Buffer
		if err := row.say(&Env{Err: &words}); err != nil || strings.Count(words.String(), "\n") != row.n {
			t.Errorf("%s: %v, in words %q; want %d lines", row.name, err, words.String(), row.n)
		}
	}
	l, buf := testEventLog()
	skewed := imageDecision{notices: []string{"a notice"}, replacesOther: true, skew: errors.New("a skew")}
	if err := (workloadImages{fatline: skewed}).say(&Env{Err: l, Events: l}, false); err == nil || buf.Len() != 0 {
		t.Errorf("a version skew under --events: %v, said %q", err, buf.String())
	}
}

// The settle rule tells its hook of each sleep before it, and of none after
// the last try; the same rule with no hook tries and ends the same.
func TestSettleTellsOfItsWaits(t *testing.T) {
	type told struct {
		try       int
		wait, end time.Duration
	}
	for _, row := range []struct {
		name  string
		since time.Time
		pass  int // the try that passes, from 1; 0 for none
		want  []told
	}{
		{"passes at once", settleT0, 1, nil},
		{"passes at the third", settleT0, 3, []told{{1, 5 * time.Second, settleBound}, {2, 10 * time.Second, settleBound}}},
		{"its bound past", settleT0.Add(-settleBound), 0, nil},
	} {
		t.Run(row.name, func(t *testing.T) {
			try := func(c settleClock) (int, error) {
				n := 0
				return settle(t.Context(), c, row.since, func() error {
					if n++; n == row.pass {
						return nil
					}
					return errors.New("not yet")
				}, settleAlways)
			}
			fc := &fakeSettleClock{t: settleT0}
			c := fc.clock()
			var got []told
			c.waiting = func(try int, wait time.Duration, end time.Time) {
				if len(got) != len(fc.sleeps) {
					t.Error("told after the sleep")
				}
				got = append(got, told{try, wait, end.Sub(row.since)})
			}
			tries, err := try(c)
			if !slices.Equal(got, row.want) {
				t.Errorf("told %v, want %v", got, row.want)
			}
			plain := &fakeSettleClock{t: settleT0}
			plainTries, plainErr := try(plain.clock())
			if tries != plainTries || fmt.Sprint(err) != fmt.Sprint(plainErr) || !slices.Equal(fc.sleeps, plain.sleeps) {
				t.Errorf("with the hook %d tries, %v; without it %d, %v", tries, err, plainTries, plainErr)
			}
		})
	}
	// A context that has ended, or no more time, sleeps no more and tells
	// of nothing.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	c := (&fakeSettleClock{t: settleT0}).clock()
	c.waiting = func(int, time.Duration, time.Time) { t.Error("told of a wait that is not made") }
	if _, err := settle(ctx, c, settleT0, func() error { return errors.New("not yet") }, settleAlways); err == nil {
		t.Error("a stopped settle passed")
	}
}
