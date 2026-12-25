package cli

import (
	"context"
	"strconv"
	"time"
)

// The settle rule (ADR 0024, design §6; M3b.6). An IAM change, such as a
// provider created, a binding added or a grant made, takes time to apply,
// so a step that depends on one is retried with backoff until it is
// accepted or a bound has passed since the change, and an early refusal is
// not read as a failure. This is M3a's rule as its probe walked it on
// 2026-11-23 (walkm3ablocks_test.go: m3aSettleBound, m3aSettleWaits,
// m3aClock, m3aWait, m3aNextTry and m3aPositive), under names of its own:
// the probe's copies stay as they were walked.
//
// M3b.6 built it for enrolment verification, which install calls since ADR
// 0024 M3b.14.

// settleBound is how long after its mark a step is still retried. Every
// settle time M3a's walk measured is inside it (design §6, the walk's note).
const settleBound = 10 * time.Minute

// settleWaits are the waits between tries: 5, 10, 20, 40 and 60 seconds,
// then 60 seconds each.
var settleWaits = []time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second, 40 * time.Second, 60 * time.Second}

// settleClock is the settle rule's clock, faked in tests: now reads it, and
// sleep waits d or returns an error when it cannot (its context ended).
//
// waiting, when it is set, is told of each sleep before it begins: the try
// that did not pass, from 1, the wait, and when the bound ends. It decides
// nothing.
type settleClock struct {
	now     func() time.Time
	sleep   func(ctx context.Context, d time.Duration) error
	waiting func(try int, wait time.Duration, end time.Time)
}

// wallSettleClock is the wall clock: time.Now, with its monotonic reading,
// since every mark the rule measures from is this process's own; and a timer
// that ends early, with the context's error, when the context ends.
func wallSettleClock() settleClock {
	return settleClock{now: time.Now, sleep: sleepContext}
}

// settleWait is the wait after the i-th try, from 0.
func settleWait(i int) time.Duration {
	return settleWaits[min(i, len(settleWaits)-1)]
}

// settleNextTry sleeps the wait after the i-th try when the next try still
// falls inside the bound from since, and reports whether there is a next
// try. It is m3aNextTry, with the reason there is none: err is the
// context's error when the context has ended (read first, before the bound
// and the sleep, since a faked sleep may not look at it), or the sleep's own
// error; with no error, false is the bound.
func settleNextTry(ctx context.Context, c settleClock, since time.Time, i int) (next bool, err error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	d := settleWait(i)
	if c.now().Add(d).Sub(since) >= settleBound {
		return false, nil
	}
	if c.waiting != nil {
		c.waiting(i+1, d, since.Add(settleBound))
	}
	if err := c.sleep(ctx, d); err != nil {
		return false, err
	}
	return c.now().Sub(since) < settleBound, nil
}

// settle runs try under the settle rule, from since, the mark of the change
// it waits for: at once, then after each wait (5, 10, 20, 40, 60, 60, …
// seconds) while the next try falls inside settleBound from since, and at
// least once, so a since long past gives one try. It returns how many tries
// it made, and:
//   - nil, at the first try that returns nil;
//   - the try's own error, as it is, at the first whose error again
//     reports false: a refusal no IAM change will turn;
//   - a *settleStopped when the context ends, even once the bound has
//     passed (the context is read first), or the clock's sleep fails: it
//     matches the context's error (or the sleep's) and the last try's error
//     with errors.Is, so a deadline is a timeout wherever clusterKind reads
//     it;
//   - a *settleExpired at the bound, which unwraps to the last try's error.
func settle(ctx context.Context, c settleClock, since time.Time, try func() error, again func(error) bool) (tries int, err error) {
	for i := 0; ; i++ {
		tries++
		last := try()
		switch {
		case last == nil:
			return tries, nil
		case !again(last):
			return tries, last
		}
		next, stop := settleNextTry(ctx, c, since, i)
		switch {
		case stop != nil:
			return tries, &settleStopped{cause: stop, last: last}
		case !next:
			return tries, &settleExpired{last: last}
		}
	}
}

// settleExpired is a step still refused at the settle bound. Its text says
// so before the last try's, and it unwraps to that error, so the step's
// sentinel, and the kind it maps to, are the last refusal's.
type settleExpired struct{ last error }

func (e *settleExpired) Error() string {
	return "still refused at the settle bound of " + strconv.Itoa(int(settleBound/time.Minute)) + " minutes: " + e.last.Error()
}

func (e *settleExpired) Unwrap() error { return e.last }

// settleStopped is a step whose settle ended because its context ended or
// its clock's sleep failed (cause), with its last try's error (last). The
// context is read before the bound, so a context that ended in a try that
// ran past the bound, or in the one try of a step whose since was already
// past it, stops the step here too: its text says what stopped it, never
// that the bound had not passed. It unwraps to both errors, so errors.Is
// finds the context's error and the step's sentinel alike.
type settleStopped struct{ cause, last error }

func (e *settleStopped) Error() string {
	return "stopped by its context or its clock's sleep (" + e.cause.Error() + "): " + e.last.Error()
}

func (e *settleStopped) Unwrap() []error { return []error{e.cause, e.last} }
