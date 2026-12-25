package cli

import (
	"encoding/json"
	"io"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Progress events (the wizard's W5, docs/design/install-wizard-design.md
// §5.8): under --events, which goes only with -o json, stderr holds nothing
// but lines of JSON, one event or warning each, and stdout keeps its one
// document. A line names what farcast is doing, never what it does it to: no
// project, account, number, ID, path, address or error's text.

// eventsSchema is the version of a line, on its own count.
const eventsSchema = 1

// eventLog writes a run's lines. A nil one, which is every run without
// --events, says nothing, so a command calls it without asking.
type eventLog struct {
	mu      sync.Mutex
	w       io.Writer
	command string
	now     func() time.Time
	// foreign says a text that was not a line of this log's reached stderr's
	// place, and was told of once (Write).
	foreign bool
	// confirming says the run does the plan --confirm names, whose notices
	// the caller has read (planNotice).
	confirming bool
}

// newEventLog is a log on w for command, in the plan's words ("install",
// "reader grant").
func newEventLog(w io.Writer, command string, now func() time.Time) *eventLog {
	return &eventLog{w: w, command: command, now: now}
}

// eventLine is one line. Kind is "event", with a phase and a state, or
// "warning", with a code.
type eventLine struct {
	Schema   int       `json:"schema"`
	Kind     string    `json:"kind"`
	Command  string    `json:"command"`
	Phase    string    `json:"phase,omitempty"`
	State    string    `json:"state,omitempty"`
	Code     string    `json:"code,omitempty"`
	At       wireTime  `json:"at"`
	Part     string    `json:"part,omitempty"`
	Attempt  int       `json:"attempt,omitempty"`
	RetryInS int       `json:"retry_in_s,omitempty"`
	Until    *wireTime `json:"until,omitempty"`
	Instance string    `json:"instance,omitempty"`
	Role     string    `json:"role,omitempty"`
	Entry    string    `json:"entry,omitempty"`
	Left     string    `json:"left,omitempty"`
}

// The states of a phase. A phase that failed has no end: stdout's envelope
// says why.
const (
	eventBegin = "begin"
	eventWait  = "wait"
	eventEnd   = "end"
)

// The parts a phase can be about, where the phase alone does not say.
const (
	partFatLine    = "fatline"
	partShrike     = "shrike"
	partTechnoCore = "technocore"
)

// eventWaited is what is known of a wait: the try that did not pass, from 1,
// how long until the next, and when farcast gives up. Each may be its zero.
type eventWaited struct {
	attempt int
	retryIn time.Duration
	until   time.Time
}

// warningOf is what a warning's code is about, where the code alone does not
// say: the router's, which can speak of another instance than the run's, and
// the abandon's.
type warningOf struct {
	instance, role, entry, left string
}

func (l *eventLog) begin(phase, part string) {
	l.phase(eventLine{Phase: phase, State: eventBegin, Part: part})
}
func (l *eventLog) end(phase, part string) {
	l.phase(eventLine{Phase: phase, State: eventEnd, Part: part})
}

// wait says that phase is still under way.
func (l *eventLog) wait(phase, part string, w eventWaited) {
	line := eventLine{Phase: phase, State: eventWait, Part: part, Attempt: w.attempt, Until: optTime(w.until)}
	if w.retryIn > 0 {
		line.RetryInS = int((w.retryIn + time.Second - 1) / time.Second)
	}
	l.phase(line)
}

func (l *eventLog) phase(line eventLine) {
	if l == nil {
		return
	}
	line.Kind = "event"
	l.say(line)
}

// warn says a warning by its code.
func (l *eventLog) warn(code string, of warningOf) {
	if l == nil {
		return
	}
	l.say(eventLine{Kind: "warning", Code: code, Instance: of.instance, Role: of.role, Entry: of.entry, Left: of.left})
}

// say writes one line whole, in one Write. A write that fails is dropped, so
// a reader that has gone does not end the run (outliveReader). One that
// stays and does not read holds the run here once the pipe is full, whatever
// bound its work has.
func (l *eventLog) say(line eventLine) {
	l.mu.Lock()
	defer l.mu.Unlock()
	line.Schema, line.Command, line.At = eventsSchema, l.command, wireTime(l.now())
	b, err := json.Marshal(line)
	if err != nil {
		return
	}
	_, _ = l.w.Write(append(b, '\n'))
}

// beat says a wait of phase every so often until the returned function is
// called, which returns once no more will be said: a sign of life where the
// work itself tells nothing. until may be the zero time.
func (l *eventLog) beat(phase, part string, every time.Duration, until time.Time) (stop func()) {
	if l == nil {
		return func() {}
	}
	quit, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		ticks, end := eventTicks(every)
		defer end()
		for {
			select {
			case <-quit:
				return
			case <-ticks:
				l.wait(phase, part, eventWaited{until: until})
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() { close(quit) })
		<-done
	}
}

// Write is stderr's place for every other writer of the run (Env.Err): a
// text can name a registry's path or an account, so it is never passed on.
// The first one of a run is told of by one warning, "other".
func (l *eventLog) Write(p []byte) (int, error) {
	if len(strings.TrimSpace(string(p))) == 0 {
		return len(p), nil
	}
	l.mu.Lock()
	told := l.foreign
	l.foreign = true
	l.mu.Unlock()
	if !told {
		l.warn(warnOther, warningOf{})
	}
	return len(p), nil
}

// eventCommand is the command a run's lines name: its name and, for a
// group, its subcommand's, and that one's own where it is a group too. A word
// that names none is left out, since it can be anything that was typed.
func eventCommand(name string, cmd Command, args []string) string {
	g, ok := cmd.(*group)
	if !ok || len(args) == 0 {
		return name
	}
	sub, ok := g.subs.Lookup(args[0])
	if !ok {
		return name
	}
	return eventCommand(name+" "+sub.Name(), sub, args[1:])
}

// eventsOf is the log w is, or nil: Env.Err is one under --events. What a
// shared printer of text says by a code, it asks its writer for.
func eventsOf(w io.Writer) *eventLog {
	l, _ := w.(*eventLog)
	return l
}

// planNotice prints line, which a plan holds as a notice, outside --plan.
// Under --events with --confirm it is dropped, and not told of as a foreign
// text: the plan the run was confirmed from held it.
func planNotice(w io.Writer, line string) {
	if l := eventsOf(w); l == nil || !l.confirming {
		fprintln(w, line)
	}
}

// outliveReader keeps a run under --events going when the program that reads
// its lines goes away. Go ends a process that writes to a closed stderr by
// SIGPIPE, unless somebody asked for that signal, and a run can be making
// what bills just then, a cluster or a load balancer, which it must record.
// With the signal asked for, the write fails and is dropped.
func outliveReader() (stop func()) {
	gone := make(chan os.Signal, 1)
	signal.Notify(gone, syscall.SIGPIPE)
	return func() { signal.Stop(gone) }
}

// settling is the settle rule's hook (settleClock.waiting) that says a wait
// of phase for each try that did not pass; nil for a nil log, which is the
// rule without a hook.
func (l *eventLog) settling(phase string) func(try int, wait time.Duration, end time.Time) {
	if l == nil {
		return nil
	}
	return func(try int, wait time.Duration, end time.Time) {
		l.wait(phase, "", eventWaited{attempt: try, retryIn: wait, until: end})
	}
}

// The phases, by command (§5.8).
const (
	phasePlanCheck      = "plan.check"        // --confirm: the plan made again
	phaseVerifyTokens   = "verify.tokens"     // install: each role's exchange
	phaseVerifyReadBack = "verify.read_back"  // install: each provider read back
	phaseHandOff        = "hand_off"          // install: the record, its keys moved in
	phaseWriterOpen     = "writer.open"       // install: the writer's keys; its first token is the create's
	phaseClusterCreate  = "cluster.create"    // install: the create asked for
	phaseClusterWait    = "cluster.wait"      // install: Google makes the cluster
	phaseRegistry       = "registry"          // the registry and its pull grant
	phaseHealth         = "health"            // install: the cluster answers
	phaseMint           = "mint"              // connect: the tunnel's identity
	phasePush           = "push"              // images to the registry
	phaseDeploy         = "deploy"            // objects applied to the cluster
	phaseRolloutWait    = "rollout.wait"      // the Pods come up
	phaseLBWait         = "lb.wait"           // connect: the address
	phaseWarmUp         = "warm_up"           // connect: the tunnel answers
	phaseClusterRead    = "cluster_read.wait" // reader grant: the reader may read
	phaseReadOnly       = "read_only.check"   // reader grant: and nothing more
	phaseGrant          = "grant"             // reader grant: registry and bucket
	phaseProbe          = "probe.wait"        // reader grant: those reads answer
	phaseClusterDelete  = "cluster.delete"    // release: until the cloud has deleted it
	phaseRegistryDelete = "registry.delete"   // release: the images
	phaseBucketDelete   = "bucket.delete"     // release: looked at once more, then deleted
	phaseLocalErase     = "local.erase"       // release: this machine's keys, state and record
)

// The warnings' codes (§5.8). A new one is a contract change: the app's
// decoder takes one it does not know as a warning farcast gave.
const (
	warnBelowFloor        = "below_floor"
	warnNotInCatalogue    = regionNotInCatalogue
	warnRestricted        = regionRestricted
	warnNotRegionShaped   = regionNotShaped
	warnRegistryNot       = "registry_not_created"
	warnClusterAdopted    = "cluster_adopted"
	warnRolloutUnfinished = "rollout_unfinished"
	warnNotRecorded       = "not_recorded"
	warnFilesLeft         = "files_left"
	warnAnchorExpired     = "anchor_expired"
	warnAnchorExpiring    = "anchor_expiring"
	warnPendingStale      = "pending_stale"
	warnOther             = "other"
)
