package cli

import (
	"time"

	"github.com/sofmon/farcast/planck"
)

// The steps of a command's work as its log tells them (events.go): a phase
// that begins, waits and ends, so the command holds one line for each. Every
// one is safe on a nil log, and leaves the work's error as it is.

// eventBeatEvery is how often a beat says a phase is still under way: well
// inside the two minutes after which the app says it has heard nothing.
const eventBeatEvery = 15 * time.Second

// eventTicks makes a beat's ticks, and what ends them: a seam for the tests,
// which tick by hand.
var eventTicks = func(every time.Duration) (ticks <-chan time.Time, stop func()) {
	t := time.NewTicker(every)
	return t.C, t.Stop
}

// step says phase begins. What it returns takes the work's error, and says
// the phase ended where there is none.
func (l *eventLog) step(phase, part string) (done func(error) error) {
	l.begin(phase, part)
	return func(err error) error {
		if err == nil {
			l.end(phase, part)
		}
		return err
	}
}

// beating is step for work that can take minutes and tells nothing of
// itself: it beats until the work is done. bound is how long farcast gives
// the work, 0 where it sets none.
func (l *eventLog) beating(phase, part string, bound time.Duration) (done func(error) error) {
	ended := l.step(phase, part)
	var until time.Time
	if bound > 0 {
		until = l.in(bound)
	}
	stop := l.beat(phase, part, eventBeatEvery, until)
	return func(err error) error {
		stop()
		return ended(err)
	}
}

// checking is the step in which --confirm makes its plan again; every other
// mode says nothing of its plan.
func (l *eventLog) checking(m consentMode) (done func(error) error) {
	if m != consentConfirm {
		l = nil
	}
	return l.step(phasePlanCheck, "")
}

// creating says the two phases of a cluster's create: cluster.create until
// the cloud has taken it, or has the cluster already, and cluster.wait while
// it makes it, with a wait for each read that finds the cluster not ready
// yet. It listens through spec's Progress. bound is how long farcast waits,
// 0 where it sets none. What it returns takes the create's error once it is
// over.
func (l *eventLog) creating(spec *planck.ClusterSpec, bound time.Duration) (done func(error)) {
	if l == nil {
		return func(error) {}
	}
	var until time.Time
	if bound > 0 {
		until = l.in(bound)
	}
	taken, waiting := false, false
	take := func() {
		if !taken {
			taken = true
			l.end(phaseClusterCreate, "")
		}
	}
	wait := func() {
		take()
		if !waiting {
			waiting = true
			l.begin(phaseClusterWait, "")
		}
	}
	l.begin(phaseClusterCreate, "")
	spec.Progress = func(p planck.CreateProgress) {
		wait()
		if p.Step == planck.CreateWaiting {
			l.wait(phaseClusterWait, "", eventWaited{attempt: p.Polls, retryIn: p.RetryIn, until: until})
		}
	}
	return func(err error) {
		if err != nil {
			return
		}
		take()
		if waiting {
			l.end(phaseClusterWait, "")
		}
	}
}

// in is d from now by the log's clock, for a wait's until.
func (l *eventLog) in(d time.Duration) time.Time {
	if l == nil {
		return time.Time{}
	}
	return l.now().Add(d)
}
