package cli

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/kube"
)

// settleT0 is the settle tests' fixed start.
var settleT0 = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

// fakeSettleClock is a clock that moves only when the code sleeps, by the
// wait asked plus over, and never sleeps. fail, when set, is the error the
// n-th sleep (from 1) returns, before it moves the clock.
type fakeSettleClock struct {
	t      time.Time
	over   time.Duration
	sleeps []time.Duration
	fail   func(n int) error
}

func (f *fakeSettleClock) clock() settleClock {
	return settleClock{
		now: func() time.Time { return f.t },
		sleep: func(_ context.Context, d time.Duration) error {
			f.sleeps = append(f.sleeps, d)
			if f.fail != nil {
				if err := f.fail(len(f.sleeps)); err != nil {
					return err
				}
			}
			f.t = f.t.Add(d + f.over)
			return nil
		},
	}
}

// settleSeconds is each of s as a duration in seconds.
func settleSeconds(s ...int) []time.Duration {
	out := make([]time.Duration, len(s))
	for i, n := range s {
		out[i] = time.Duration(n) * time.Second
	}
	return out
}

// settleAlways retries every error.
func settleAlways(error) bool { return true }

// settleRefusing is a try that is refused every time, with an error of its own
// each time, and records when each try came, from settleT0.
type settleRefusing struct {
	fc   *fakeSettleClock
	at   []time.Duration
	errs []error
}

func (r *settleRefusing) try() error {
	r.at = append(r.at, r.fc.t.Sub(settleT0))
	err := fmt.Errorf("refusal %d: %w", len(r.errs)+1, kube.ErrTokenRefused)
	r.errs = append(r.errs, err)
	return err
}

// TestSettleSchedule: settle tries at 0, 5, 15, 35, 75, 135, 195, … 555 s
// from since, 13 tries, as TestWalkM3aSettleSchedule pins M3a's rule; at the
// bound its error says so and unwraps to the last try's error alone; a since
// long past gives exactly one try; and a next try that would fall at the
// bound, or one after a sleep that ends at the bound or past it, is not made.
func TestSettleSchedule(t *testing.T) {
	fc := &fakeSettleClock{t: settleT0}
	r := &settleRefusing{fc: fc}
	tries, err := settle(context.Background(), fc.clock(), settleT0, r.try, settleAlways)
	want := settleSeconds(0, 5, 15, 35, 75, 135, 195, 255, 315, 375, 435, 495, 555)
	if tries != 13 || !slices.Equal(r.at, want) {
		t.Errorf("%d tries at %v, want 13 at %v", tries, r.at, want)
	}
	if w := settleSeconds(5, 10, 20, 40, 60, 60, 60, 60, 60, 60, 60, 60); !slices.Equal(fc.sleeps, w) {
		t.Errorf("slept %v, want %v", fc.sleeps, w)
	}
	var expired *settleExpired
	if !errors.As(err, &expired) {
		t.Fatalf("at the bound: %v (%T), want a *settleExpired", err, err)
	}
	last := r.errs[len(r.errs)-1]
	if !errors.Is(err, last) || errors.Is(err, r.errs[len(r.errs)-2]) || errors.Unwrap(err) != last {
		t.Error("the bound's error does not unwrap to the last try's error alone")
	}
	if got, w := err.Error(), "still refused at the settle bound of 10 minutes: "+last.Error(); got != w {
		t.Errorf("the bound's text is %q, want %q", got, w)
	}
	if kind := clusterKind(err); kind != kindCredentialRefused {
		t.Errorf("the bound's kind is %q, want the last refusal's, %q", kind, kindCredentialRefused)
	}

	for _, c := range []struct {
		name          string
		since         time.Time
		over          time.Duration
		tries, sleeps int
	}{
		{"a since long past", settleT0.Add(-time.Hour), 0, 1, 0},
		{"a since exactly the bound past", settleT0.Add(-settleBound), 0, 1, 0},
		{"a next try that would fall at the bound, not slept for", settleT0.Add(-settleBound + 5*time.Second), 0, 1, 0},
		{"a next try that falls a second before it", settleT0.Add(-settleBound + 6*time.Second), 0, 2, 1},
		{"a sleep that ends past the bound", settleT0, settleBound, 1, 1},
		// The first sleep, of 5 s, ends exactly at since+settleBound: a try
		// there would fall at the bound, so none is made (mutant T04, the
		// check after the sleep made <=, tried again there).
		{"a sleep that ends exactly at the bound", settleT0, settleBound - 5*time.Second, 1, 1},
	} {
		fc := &fakeSettleClock{t: settleT0, over: c.over}
		r := &settleRefusing{fc: fc}
		tries, err := settle(context.Background(), fc.clock(), c.since, r.try, settleAlways)
		var expired *settleExpired
		if tries != c.tries || len(r.at) != c.tries || len(fc.sleeps) != c.sleeps || !errors.As(err, &expired) || !errors.Is(err, r.errs[len(r.errs)-1]) {
			t.Errorf("%s: %d tries, %d sleeps, %v; want %d, %d and the bound's error", c.name, tries, len(fc.sleeps), err, c.tries, c.sleeps)
		}
	}

	for i, w := range settleSeconds(5, 10, 20, 40, 60, 60, 60) {
		if got := settleWait(i); got != w {
			t.Errorf("settleWait(%d) = %v, want %v", i, got, w)
		}
	}
}

// TestSettleEndsEarly: the first try that is accepted ends settle with nil;
// a try whose error again reports false ends it at once with that very
// error; and every try runs, at least once, whatever the error.
func TestSettleEndsEarly(t *testing.T) {
	fc := &fakeSettleClock{t: settleT0}
	n := 0
	tries, err := settle(context.Background(), fc.clock(), settleT0, func() error {
		n++
		if n == 3 {
			return nil
		}
		return kube.ErrTokenRefused
	}, settleAlways)
	if err != nil || tries != 3 || n != 3 || fc.t.Sub(settleT0) != 15*time.Second {
		t.Errorf("accepted at the third try: %d tries (%d run), %v, at %v; want 3, nil, at 15 s", tries, n, err, fc.t.Sub(settleT0))
	}

	final := fmt.Errorf("refused for good: %w", kube.ErrCredentialInvalid)
	for _, at := range []int{1, 3} {
		fc := &fakeSettleClock{t: settleT0}
		n := 0
		var asked []error
		tries, err := settle(context.Background(), fc.clock(), settleT0, func() error {
			n++
			if n == at {
				return final
			}
			return kube.ErrTokenRefused
		}, func(err error) bool {
			asked = append(asked, err)
			return !errors.Is(err, kube.ErrCredentialInvalid)
		})
		if tries != at || n != at || err != final || len(asked) != at || len(fc.sleeps) != at-1 {
			t.Errorf("not again at try %d: %d tries (%d run, %d asked, %d sleeps), %v; want %d, the error itself, no sleep after it",
				at, tries, n, len(asked), len(fc.sleeps), err, at)
		}
	}
}

// TestSettleStopsWithItsContextOrSleep: a context that ends, and a sleep
// that fails, each stop settle with an error that matches the context's (or
// the sleep's) error and still the last try's, and whose text says what
// stopped it; a deadline is a timeout wherever clusterKind reads it, though
// the last try was a refusal. The context is read before the bound: a
// context that ends in the 13th try, which runs past the bound, and one that
// ends in the one try of a step whose since is already past the bound, each
// stop it as stopped by its context, not at the bound (mutant T14, the
// context read after the bound). The wall clock's sleep returns at once,
// with the context's error, when the context has ended; waits the time asked,
// by the monotonic clock, and returns nil when it has not (mutant T12, a
// sleep that never waits); and ends early, with context.Canceled, when the
// context is cancelled while it waits.
func TestSettleStopsWithItsContextOrSleep(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fc := &fakeSettleClock{t: settleT0}
	r := &settleRefusing{fc: fc}
	tries, err := settle(ctx, fc.clock(), settleT0, func() error {
		e := r.try()
		if len(r.errs) == 2 {
			cancel()
		}
		return e
	}, settleAlways)
	var stopped *settleStopped
	if tries != 2 || len(fc.sleeps) != 1 || !errors.As(err, &stopped) || !errors.Is(err, context.Canceled) || !errors.Is(err, r.errs[1]) {
		t.Errorf("a context cancelled in the second try: %d tries, %d sleeps, %v; want 2, 1, cancelled with the last error", tries, len(fc.sleeps), err)
	}
	if w := "stopped by its context or its clock's sleep (context canceled): " + r.errs[1].Error(); err == nil || err.Error() != w {
		t.Errorf("the text is %v, want %q", err, w)
	}

	// A try whose context is cancelled while it runs, past the bound: the
	// 13th, which starts at 555 s and runs to 11 minutes after since; and the
	// one try of a step whose since is 12 minutes before the clock, as a
	// later step of verifyEnrolment's can be, every step sharing one since.
	for _, c := range []struct {
		name  string
		since time.Time
		at    int // the try that cancels, from 1
		tries int
	}{
		{"a context cancelled in the 13th try, which runs past the bound", settleT0, 13, 13},
		{"a context cancelled in the one try of a step whose since is past the bound", settleT0.Add(-12 * time.Minute), 1, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			fc := &fakeSettleClock{t: settleT0}
			r := &settleRefusing{fc: fc}
			tries, err := settle(ctx, fc.clock(), c.since, func() error {
				e := r.try()
				if len(r.errs) == c.at {
					if end := c.since.Add(11 * time.Minute); end.After(fc.t) {
						fc.t = end // the try runs past the bound
					}
					cancel()
				}
				return e
			}, settleAlways)
			if tries != c.tries || len(fc.sleeps) != c.tries-1 || !errors.As(err, new(*settleStopped)) || errors.As(err, new(*settleExpired)) ||
				!errors.Is(err, context.Canceled) || !errors.Is(err, r.errs[len(r.errs)-1]) {
				t.Fatalf("%d tries, %d sleeps, %v (%T); want %d, %d, stopped by its context with the last error, not the bound's",
					tries, len(fc.sleeps), err, err, c.tries, c.tries-1)
			}
			if w := "stopped by its context or its clock's sleep (context canceled): " + r.errs[len(r.errs)-1].Error(); err.Error() != w {
				t.Errorf("the text is %q, want %q", err, w)
			}
		})
	}

	sleepFailed := errors.New("the clock could not sleep")
	fc = &fakeSettleClock{t: settleT0, fail: func(n int) error {
		if n == 2 {
			return sleepFailed
		}
		return nil
	}}
	r = &settleRefusing{fc: fc}
	tries, err = settle(context.Background(), fc.clock(), settleT0, r.try, settleAlways)
	var expired *settleExpired
	if tries != 2 || !errors.As(err, &stopped) || errors.As(err, &expired) || !errors.Is(err, sleepFailed) || !errors.Is(err, r.errs[1]) {
		t.Errorf("a sleep that failed after the second try: %d tries, %v; want 2, stopped with the sleep's and the last error", tries, err)
	}

	past, cancelPast := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelPast()
	fc = &fakeSettleClock{t: settleT0}
	r = &settleRefusing{fc: fc}
	tries, err = settle(past, fc.clock(), settleT0, r.try, settleAlways)
	if tries != 1 || len(fc.sleeps) != 0 || !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, kube.ErrTokenRefused) {
		t.Errorf("a context past its deadline: %d tries, %d sleeps, %v; want 1, none, the deadline with the refusal", tries, len(fc.sleeps), err)
	}
	if kind := clusterKind(err); kind != kindTimeout {
		t.Errorf("a deadline's kind is %q, want %q", kind, kindTimeout)
	}

	wall := wallSettleClock()
	done, stop := context.WithCancel(context.Background())
	stop()
	start := time.Now()
	if err := wall.sleep(done, time.Hour); !errors.Is(err, context.Canceled) || time.Since(start) > 10*time.Second {
		t.Errorf("the wall clock's sleep under an ended context: %v after %v; want context.Canceled at once", err, time.Since(start))
	}
	if now := wall.now(); !strings.Contains(now.String(), " m=") {
		t.Errorf("the wall clock's time %v carries no monotonic reading", now)
	}
	start = time.Now()
	if err := wall.sleep(context.Background(), 30*time.Millisecond); err != nil || time.Since(start) < 30*time.Millisecond {
		t.Errorf("the wall clock's sleep of 30 ms: %v after %v; want nil after at least 30 ms", err, time.Since(start))
	}
	mid, cancelMid := context.WithCancel(context.Background())
	defer cancelMid()
	start = time.Now()
	timer := time.AfterFunc(20*time.Millisecond, cancelMid)
	defer timer.Stop()
	err = wall.sleep(mid, time.Hour)
	if elapsed := time.Since(start); !errors.Is(err, context.Canceled) || elapsed < 20*time.Millisecond || elapsed > 10*time.Second {
		t.Errorf("the wall clock's sleep of an hour, its context cancelled after 20 ms: %v after %v; want context.Canceled, early", err, elapsed)
	}
}
