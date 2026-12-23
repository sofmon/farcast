package runtime

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sofmon/farcast/allthing/backend"
	"github.com/sofmon/farcast/allthing/catalog"
	"github.com/sofmon/farcast/allthing/control"
	"github.com/sofmon/farcast/allthing/internal/backends/fake"
	"github.com/sofmon/farcast/allthing/internal/memstore"
	"github.com/sofmon/farcast/allthing/policy"
	"github.com/sofmon/farcast/allthing/router"
	"github.com/sofmon/farcast/allthing/schedule"
	"github.com/sofmon/farcast/allthing/store"
	"github.com/sofmon/farcast/technocore/cost"
	"github.com/sofmon/farcast/technocore/kernel"
	"github.com/sofmon/farcast/technocore/kube"
	"github.com/sofmon/farcast/technocore/pricing"
)

// Every test here runs in a synctest bubble: a month passes in milliseconds,
// and starts on 2000-01-01 at 00:00 UTC, a Saturday.

const (
	web = "app/shop/web"
	// secret is in every prompt, answer and name of the tests, and never in a
	// log line.
	secret = "canary"
)

// world is an instance around the engine.
type world struct {
	t       *testing.T
	store   *memstore.Store
	cluster *cluster
	kernel  *meter
	small   *fake.Backend
	medium  *fake.Backend
	log     *bytes.Buffer
	catalog catalog.Catalog

	*Engine
	stop func()
}

func newWorld(t *testing.T) *world {
	time.Sleep(time.Minute) // midnight is a slot
	w := &world{t: t, store: &memstore.Store{}, kernel: &meter{limit: 100, rate: 0.03}, log: &bytes.Buffer{},
		small:  &fake.Backend{Model: "small", Where: backend.Private, Deep: backend.Casual, Takes: time.Minute},
		medium: &fake.Backend{Model: "medium", Where: backend.Private, Deep: backend.Focused, Takes: time.Minute},
		catalog: catalog.Catalog{
			Models: []catalog.Model{
				{Name: "small", Class: pricing.ClassL4, GPUs: 1, GPUMemGiB: 24, CPUMilli: 3500, MemMiB: 12 << 10},
				{Name: "medium", Class: pricing.ClassL4, GPUs: 1, GPUMemGiB: 24, CPUMilli: 3500, MemMiB: 12 << 10}},
			Depths: map[backend.Depth]string{backend.Casual: "small", backend.Focused: "medium"}}}
	w.cluster = &cluster{t: t, starts: 7 * time.Minute, models: map[string]*replica{"small": {}, "medium": {}}}
	t.Cleanup(func() {
		if strings.Contains(w.log.String(), secret) || strings.Contains(w.log.String(), "shop") {
			t.Errorf("the log says too much:\n%s", w.log)
		}
	})
	return w
}

// run starts a gateway on what is in storage. It ends when stop is called or
// the test is over.
func (w *world) run() {
	w.t.Helper()
	r, err := router.New(policy.Policy{}, []backend.Backend{w.small, w.medium}, nil)
	if err != nil {
		w.t.Fatal(err)
	}
	w.Engine, err = New(Config{Instance: "prod", Catalog: w.catalog, Measured: schedule.Assumed, Router: r,
		Records: store.NewRecords(w.store), Meter: w.kernel, Models: w.cluster, Log: slog.New(slog.NewJSONHandler(w.log, nil))})
	if err != nil {
		w.t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(w.t.Context())
	done := make(chan struct{})
	e := w.Engine
	go func() { defer close(done); e.Run(ctx) }()
	w.stop = func() { cancel(); <-done }
	synctest.Wait()
}

// crash ends the gateway without a last word to the cluster or to storage.
func (w *world) crash() {
	w.cluster.deaf(true)
	w.store.Fail(memstore.ErrDown)
	w.stop()
	w.cluster.deaf(false)
	w.store.Fail(nil)
}

// declare gives an application a task, as 'farcast run' will from 6.3.
func (w *world) declare(task string, depth backend.Depth, every, at string) {
	w.t.Helper()
	err := store.NewRecords(w.store).SaveTask(w.t.Context(), store.Ref{Owner: web, Task: task},
		store.Task{Depth: depth, Every: every, At: at, Zone: "UTC", CeilingMinutes: 5, Added: time.Now().Add(-time.Hour)})
	if err != nil {
		w.t.Fatal(err)
	}
}

// add accepts a task of the operator's at its quoted price.
func (w *world) add(name string, depth backend.Depth, every, at string) control.Quote {
	w.t.Helper()
	task := control.Task{Name: name, Depth: depth, Every: every, At: at, Zone: "UTC", CeilingMinutes: 5, Prompt: secret + ": what is new?"}
	q, err := w.Quote(w.t.Context(), task)
	if err != nil || q.Refused != "" {
		w.t.Fatalf("quote: %v %s: %s", err, q.Refused, q.Text)
	}
	if q, err = w.AddTask(w.t.Context(), control.AddTask{Task: task, AddsUSD: q.AddsUSD, MonthUSD: q.MonthUSD}); err != nil {
		w.t.Fatal(err)
	}
	return q
}

func (w *world) submit(task string) string {
	w.t.Helper()
	id, err := w.Submit(w.t.Context(), web, task, words())
	if err != nil {
		w.t.Fatal(err)
	}
	return id
}

func words() []backend.Message {
	return []backend.Message{{Role: backend.RoleUser, Content: secret + ": sort this"}}
}

// answers are the operator's, the newest first.
func (w *world) answers(task string) []control.Answer {
	w.t.Helper()
	a, err := w.Answers(w.t.Context(), task)
	if err != nil {
		w.t.Fatal(err)
	}
	return a.Answers
}

func (w *world) reasons() string {
	var out []string
	for _, h := range w.State(w.t.Context()).Holds {
		out = append(out, h.Reason)
	}
	return strings.Join(out, " ")
}

// until sleeps until this hour and minute of the bubble's first days.
func until(day, hour, minute int) {
	time.Sleep(time.Until(time.Date(2000, 1, day, hour, minute, 0, 0, time.UTC)))
	synctest.Wait()
}

// cluster is a fake Kubernetes that knows what a GPU costs: it fails the test
// if two models are ever up, or one for longer than the kernel would let it.
type cluster struct {
	t      *testing.T
	starts time.Duration // until a model answers; 0 is never
	lasts  time.Duration // until it crashes; 0 is never

	mu     sync.Mutex
	off    bool // it answers nothing
	hidden bool // it does what it is told, and shows nothing
	models map[string]*replica
	ups    []time.Time
	spent  time.Duration
}

type replica struct {
	up          bool
	since, gone time.Time
}

func (c *cluster) deaf(off bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.off = off
}

func (c *cluster) Observe(ctx context.Context, model string) (Observed, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return Observed{}, err
	}
	r := c.models[model]
	if c.off || c.hidden {
		return Observed{}, errors.New("no answer")
	}
	now, up := time.Now(), time.Duration(0)
	if r.up {
		up = now.Sub(r.since)
	}
	o := Observed{Up: r.up}
	if r.up || now.Before(r.gone) {
		o.Pods = 1
	}
	o.Ready = r.up && c.starts > 0 && up >= c.starts && (c.lasts == 0 || up < c.starts+c.lasts)
	if r.up && !o.Ready {
		o.Why = "0/3 nodes are available"
	}
	return o, nil
}

func (c *cluster) Scale(ctx context.Context, model string, up bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.off {
		return errors.New("no answer")
	}
	c.set(model, up)
	return nil
}

func (c *cluster) set(model string, up bool) {
	r, now := c.models[model], time.Now()
	if up == r.up {
		return
	}
	if up {
		for name, other := range c.models {
			if other.up || now.Before(other.gone.Add(settle)) {
				c.t.Errorf("%s comes up at %s, and %s was up until %s", model, now, name, other.gone)
			}
		}
		c.ups = append(c.ups, now)
		r.up, r.since = true, now
		return
	}
	if lasted := now.Sub(r.since); lasted > 2*time.Hour+busy {
		c.t.Errorf("%s was up for %s", model, lasted)
	}
	c.spent += now.Sub(r.since)
	r.up, r.gone = false, now.Add(30*time.Second)
}

// put is somebody else scaling: the kernel, or a person.
func (c *cluster) put(model string, up bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.set(model, up)
}

func (c *cluster) windows() []time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.ups)
}

func (c *cluster) anyUp() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, r := range c.models {
		if r.up {
			return true
		}
	}
	return false
}

// meter is a kernel with a monthly limit.
type meter struct {
	mu                 sync.Mutex
	limit, spent, rate float64
	bend               func(*kernel.Status)
	err                error
}

func (m *meter) set(f func(*meter)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f(m)
}

func (m *meter) Status(ctx context.Context) (kernel.Status, error) {
	if err := ctx.Err(); err != nil {
		return kernel.Status{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	start := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	s := kernel.Status{Version: kernel.StatusVersion, At: now, IntervalSeconds: 30, Level: "ok", Enforcing: true,
		PeriodStart: start, PeriodEnd: start.AddDate(0, 1, 0), LimitUSD: m.limit, SpentUSD: m.spent, StandingUSD: m.rate}
	if m.bend != nil {
		m.bend(&s)
	}
	return s, m.err
}

// The whole of it: a task a day, for a week.
func TestATaskADay(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.run()
		defer func() { w.stop() }()
		w.add("canary-brief", backend.Casual, "day", "07:00")
		until(8, 0, 0)

		ups := w.cluster.windows()
		if len(ups) != 7 {
			t.Fatalf("%d windows in a week: %v", len(ups), ups)
		}
		for i, up := range ups {
			// It may start until 08:00, and takes 8 minutes to.
			if want := time.Date(2000, 1, i+1, 7, 52, 0, 0, time.UTC); up.Before(want) || up.After(want.Add(idle)) {
				t.Errorf("window %d opens at %s", i, up)
			}
		}
		if perDay := w.cluster.spent / 7; perDay > 9*time.Minute {
			t.Errorf("the GPU was asked for %s a day, for one minute of work", perDay)
		}
		got := w.answers("canary-brief")
		if len(got) != 7 || got[0].Content != "ok" || got[0].Depth != backend.Casual || got[0].Failed != "" ||
			!got[0].Slot.Equal(time.Date(2000, 1, 7, 7, 0, 0, 0, time.UTC)) || got[0].AnsweredAt.Hour() != 8 {
			t.Errorf("got %d answers, the newest %+v", len(got), got[0])
		}
		if keys := w.store.Keys(); len(keys) != 9 { // 7 answers, the task, one slot
			t.Errorf("storage holds %q", keys)
		}
		if asked := w.small.Asked(); asked[0].Owner != store.Operator || !strings.Contains(asked[0].Messages[0].Content, secret) {
			t.Errorf("the model was asked %+v", asked[0])
		}
	})
}

// Each of the checks, and that the newest slot runs once when it passes again.
func TestNothingOpensThatMayNot(t *testing.T) {
	for name, c := range map[string]struct {
		break_, mend func(*world)
		reason       string
	}{
		"the limit is reached": {func(w *world) {
			w.kernel.set(func(m *meter) { m.bend = func(s *kernel.Status) { s.Level = cost.LevelReached.String() } })
		}, nil, "cost"},
		"the kernel is silent": {func(w *world) {
			w.kernel.set(func(m *meter) { m.bend = func(s *kernel.Status) { s.At = s.At.Add(-3 * time.Minute) } })
		}, nil, "cost"},
		"a clock is ahead": {func(w *world) {
			w.kernel.set(func(m *meter) { m.bend = func(s *kernel.Status) { s.At = s.At.Add(time.Hour) } })
		}, nil, "cost"},
		"there is no status": {func(w *world) { w.kernel.set(func(m *meter) { m.err = kube.ErrNotFound }) }, nil, "cost"},
		"it cannot be read":  {func(w *world) { w.kernel.set(func(m *meter) { m.err = errUnreadable }) }, nil, "cost"},
		"it is incomplete": {func(w *world) {
			w.kernel.set(func(m *meter) { m.bend = func(s *kernel.Status) { s.Incomplete = true } })
		}, nil, "cost"},
		"it enforces nothing": {func(w *world) {
			w.kernel.set(func(m *meter) { m.bend = func(s *kernel.Status) { s.Enforcing = false } })
		}, nil, "cost"},
		"a level nobody knows":   {func(w *world) { w.kernel.set(func(m *meter) { m.bend = func(s *kernel.Status) { s.Level = "fine" } }) }, nil, "cost"},
		"a later version":        {func(w *world) { w.kernel.set(func(m *meter) { m.bend = func(s *kernel.Status) { s.Version = 2 } }) }, nil, "cost"},
		"no limit":               {func(w *world) { w.kernel.set(func(m *meter) { m.limit = 0 }) }, nil, "cost"},
		"the money is not there": {func(w *world) { w.kernel.set(func(m *meter) { m.spent = 80 }) }, nil, "cost"},
		"the cluster will need it": {func(w *world) {
			w.kernel.set(func(m *meter) { m.bend = func(s *kernel.Status) { s.UncountedUSD = 80 } })
		}, nil, "cost"},
		"the rest will need it": {func(w *world) { w.kernel.set(func(m *meter) { m.rate = 0.2 }) }, nil, "cost"},
		"storage is sealed":     {func(w *world) { w.store.Fail(store.ErrSealed) }, func(w *world) { w.store.Fail(nil) }, "storage"},
		"storage is down":       {func(w *world) { w.store.Fail(memstore.ErrDown) }, func(w *world) { w.store.Fail(nil) }, "storage"},
		"the operator says so": {func(w *world) {
			if err := w.Hold(w.t.Context()); err != nil {
				w.t.Fatal(err)
			}
		}, func(w *world) {
			if err := w.Release(w.t.Context()); err != nil {
				w.t.Fatal(err)
			}
		}, "operator"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.run()
				defer func() { w.stop() }()
				w.add("canary-brief", backend.Casual, "day", "07:00")
				c.break_(w)
				until(4, 12, 0)
				if ups := w.cluster.windows(); len(ups) != 0 {
					t.Fatalf("a window opened at %s", ups[0])
				}
				if got := w.reasons(); got != c.reason {
					t.Errorf("held for %q, want %q", got, c.reason)
				}
				for _, d := range w.State(t.Context()).Depths[:2] {
					if d.State != "held" {
						t.Errorf("%s is %s", d.Depth, d.State)
					}
				}
				if c.mend != nil {
					c.mend(w)
				} else {
					w.kernel.set(func(m *meter) { m.limit, m.spent, m.rate, m.bend, m.err = 100, 0, 0.03, nil, nil })
				}
				until(4, 13, 0)
				if ups := w.cluster.windows(); len(ups) != 1 {
					t.Errorf("%d windows after it cleared; the newest slot runs once", len(ups))
				}
				if got := w.answers("canary-brief"); len(got) != 1 || got[0].Slot.Day() != 4 {
					t.Errorf("got %+v", got)
				}
				if got := w.reasons(); got != "" {
					t.Errorf("still held for %q", got)
				}
			})
		})
	}
}

// A model that does not come up, or does not last, is put down, tried again an
// hour later, and then left alone until the operator says otherwise. Also
// across a restart.
func TestAModelThatFailsIsNotTriedForEver(t *testing.T) {
	for name, c := range map[string]struct {
		break_ func(*world)
		up     time.Duration // at most, for each try
	}{
		"it never answers": {func(w *world) { w.cluster.starts = 0 }, schedule.Assumed.StartDeadline + busy},
		"it crashes":       {func(w *world) { w.cluster.lasts = 10 * time.Second }, 8 * time.Minute},
		"it answers with junk": {func(w *world) {
			w.small.Reply = func(backend.Request) ([]string, error) { return nil, errors.New("eof") }
		}, 12 * time.Minute},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				c.break_(w)
				w.run()
				defer func() { w.stop() }()
				w.add("canary-brief", backend.Casual, "day", "07:00")
				until(1, 8, 30)
				if got := w.reasons(); got != "runtime" {
					t.Errorf("after one failure: held for %q", got)
				}
				until(3, 12, 0)
				ups := w.cluster.windows()
				if len(ups) != 2 || ups[1].Sub(ups[0]) < time.Hour {
					t.Fatalf("tried at %v", ups)
				}
				if w.cluster.spent > 2*c.up {
					t.Errorf("up for %s", w.cluster.spent)
				}
				w.stop()
				w.run()
				until(4, 12, 0)
				if n := len(w.cluster.windows()); n != 2 || w.reasons() != "runtime" {
					t.Errorf("%d tries, held for %q, after a restart", n, w.reasons())
				}
				w.cluster.starts, w.cluster.lasts, w.small.Reply = time.Minute, 0, nil
				if err := w.Release(t.Context()); err != nil {
					t.Fatal(err)
				}
				until(4, 12, 30)
				if got := w.answers("canary-brief"); len(got) == 0 || got[0].Failed != "" || got[0].Slot.Day() != 4 {
					t.Errorf("after the release: %+v", got)
				}
			})
		})
	}
}

// The kernel stops a model, and whoever does it, it is not brought up again
// at once.
func TestTheKernelIsNeverFought(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.kernel.limit = 1000
		w.run()
		defer func() { w.stop() }()
		w.add("canary-brief", backend.Casual, "1h", "")
		for range 48 * 120 { // a kernel that stops it on every tick
			time.Sleep(30 * time.Second)
			w.cluster.put("small", false)
		}
		if n := len(w.cluster.windows()); n != 2 {
			t.Errorf("brought up %d times", n)
		}
	})
}

// Nor while it starts, and nobody is told that it is starting still.
func TestAModelPutDownWhileItStarts(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.run()
		defer func() { w.stop() }()
		w.add("canary-brief", backend.Casual, "day", "07:00")
		until(1, 7, 55)
		if s := w.State(t.Context()).Depths[0].State; s != "starting" {
			t.Fatalf("it is %s", s)
		}
		w.cluster.put("small", false)
		time.Sleep(3 * busy)
		if s := w.State(t.Context()); s.Window != nil || s.Depths[0].State == "starting" {
			t.Errorf("it is still %s", s.Depths[0].State)
		}
		until(1, 8, 50)
		if n := len(w.cluster.windows()); n != 1 {
			t.Errorf("brought up %d times within the hour", n)
		}
	})
}

// A cluster that does not say how the model stands. Nothing is seen to end,
// and the window ends all the same, when its time does.
func TestAWindowEndsUnseen(t *testing.T) {
	for _, at := range []int{53, 0} { // while it starts, and while it works
		t.Run(fmt.Sprint(at), func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.small.Takes = 4 * time.Minute
				w.run()
				defer func() { w.stop() }()
				w.add("canary-brief", backend.Casual, "day", "07:00")
				until(1, 7+(60-at)/60, at)
				if !w.cluster.anyUp() {
					t.Fatal("no window is open")
				}
				w.cluster.mu.Lock()
				w.cluster.hidden = true
				w.cluster.mu.Unlock()
				until(1, 9, 0)
				if w.cluster.anyUp() {
					t.Error("the model was left up")
				}
				until(2, 12, 0)
				if n := len(w.cluster.windows()); n != 1 {
					t.Errorf("%d windows in a cluster that shows nothing", n)
				}
			})
		})
	}
}

// A gateway that dies with a window open. The next one puts the model down
// first, and the work is done once, by the window after.
func TestARestartPutsTheModelDown(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.small.Takes = 4 * time.Minute
		w.declare("canary-triage", backend.Casual, "day", "07:00")
		w.run()
		defer func() { w.stop() }()
		id := w.submit("canary-triage")
		until(1, 8, 2) // the model answers since 07:59, and is at work
		if !w.cluster.anyUp() {
			t.Fatal("no window is open")
		}
		w.crash()
		time.Sleep(time.Minute)
		if !w.cluster.anyUp() {
			t.Fatal("the crash was not one")
		}
		w.run()
		if w.cluster.anyUp() {
			t.Error("the new gateway left the model up")
		}
		until(1, 10, 0)
		if a, err := w.Result(t.Context(), web, id); err != nil || a.Content != "ok" {
			t.Errorf("got %+v, %v", a, err)
		}
		if n, ups := len(w.small.Asked()), w.cluster.windows(); n != 2 || len(ups) != 2 {
			t.Errorf("asked %d times in %d windows", n, len(ups))
		}
		// And one that is told to stop puts it down itself.
		w.submit("canary-triage")
		until(2, 8, 2)
		w.stop()
		if w.cluster.anyUp() {
			t.Error("a gateway that was stopped left the model up")
		}
		w.run()
	})
}

// What ends the gateway each time is not tried for ever: not by one window
// after another, and not with the same work.
func TestWorkThatKillsTheGatewayFails(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.small.Takes = 4 * time.Minute
		w.declare("canary-triage", backend.Casual, "1h", "")
		w.run()
		defer func() { w.stop() }()
		id := w.submit("canary-triage")
		for i := range 3 {
			for range 48 * 60 {
				if w.cluster.anyUp() && len(w.small.Asked()) == i+1 {
					break
				}
				time.Sleep(time.Minute)
			}
			w.crash()
			w.run()
			time.Sleep(time.Minute)
			// One lost machine is ordinary, and the next window waits an hour.
			// After the second the operator is asked.
			ups := w.cluster.windows()
			if len(ups) != i+1 || i == 1 && ups[1].Sub(ups[0]) < time.Hour || w.reasons() != "runtime" {
				t.Fatalf("windows at %v, held for %q", ups, w.reasons())
			}
			if i == 0 {
				continue
			}
			time.Sleep(6 * time.Hour)
			if n := len(w.cluster.windows()); n != i+1 {
				t.Fatalf("%d windows without a release", n)
			}
			if err := w.Release(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
		time.Sleep(3 * time.Hour)
		if _, err := w.Result(t.Context(), web, id); !errors.Is(err, ErrFailed) {
			t.Errorf("got %v", err)
		}
		if n := len(w.small.Asked()); n != 3 {
			t.Errorf("asked %d times", n)
		}
	})
}

// What ends a window before its work is done, and that none of it is lost or
// done twice.
func TestAWindowIsCutShort(t *testing.T) {
	for name, c := range map[string]struct {
		cut, mend func(*world)
		windows   int
	}{
		"the limit is reached": {func(w *world) {
			w.kernel.set(func(m *meter) { m.bend = func(s *kernel.Status) { s.Level = cost.LevelReached.String() } })
		},
			func(w *world) { w.kernel.set(func(m *meter) { m.bend = nil }) }, 2},
		// The answer that was being written then waits in memory.
		"storage seals": {func(w *world) { w.store.Fail(store.ErrSealed) }, func(w *world) { w.store.Fail(nil) }, 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.declare("canary-triage", backend.Casual, "day", "07:00")
				w.run()
				defer func() { w.stop() }()
				ids := []string{w.submit("canary-triage"), w.submit("canary-triage"), w.submit("canary-triage")}
				until(1, 8, 1) // at 07:59 the first is asked, and answered at 08:00
				c.cut(w)
				until(1, 8, 3)
				if w.cluster.anyUp() {
					t.Error("the model is still up")
				}
				until(1, 9, 0)
				c.mend(w)
				until(1, 10, 0)
				for i, id := range ids {
					if a, err := w.Result(t.Context(), web, id); err != nil || a.Content != "ok" {
						t.Errorf("%d: %+v, %v", i, a, err)
					}
				}
				// The one that was cut off is asked again, and no other.
				if n := len(w.small.Asked()); n > 4 {
					t.Errorf("asked %d times for three pieces of work", n)
				}
				if n := len(w.cluster.windows()); n != c.windows {
					t.Errorf("%d windows\n%s", n, w.log)
				}
			})
		})
	}
}

// What an application sees of its own work, and of others'.
func TestWorkOfAnApplication(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		w := newWorld(t)
		w.declare("canary-triage", backend.Casual, "6h", "")
		w.declare("canary-deep", backend.Deep, "6h", "")
		w.run()
		defer func() { w.stop() }()
		time.Sleep(time.Minute)

		if _, err := w.Submit(ctx, web, "canary-nothing", words()); !errors.Is(err, ErrUndeclared) {
			t.Errorf("a task nobody declared: %v", err)
		}
		if _, err := w.Submit(ctx, "app/shop/other", "canary-triage", words()); !errors.Is(err, ErrUndeclared) {
			t.Errorf("another's task: %v", err)
		}
		if _, err := w.Submit(ctx, web, "canary-deep", words()); !errors.Is(err, ErrRefused) {
			t.Errorf("a depth without a model: %v", err)
		}
		if _, err := w.Submit(ctx, web, "canary-triage", []backend.Message{{Role: backend.RoleUser, Content: strings.Repeat("canary ", 1<<17)}}); !errors.Is(err, ErrTooLarge) {
			t.Errorf("more than the ceiling: %v", err)
		}
		id := w.submit("canary-triage")
		gone := w.submit("canary-triage")
		for _, other := range []string{"app/shop/other", store.Operator} {
			if _, err := w.Result(ctx, other, id); !errors.Is(err, ErrGone) {
				t.Errorf("%s asks for another's work: %v", other, err)
			}
			if err := w.Cancel(ctx, other, id); err != nil {
				t.Error(err)
			}
		}
		// Its slot is at 06:00, and may wait until 09:00.
		var later *Later
		if _, err := w.Result(ctx, web, id); !errors.Is(err, ErrPending) || !errors.As(err, &later) || later.In.Round(time.Minute) != 9*time.Hour-2*time.Minute {
			t.Errorf("before its slot: %v, %+v", err, later)
		}
		if err := w.Cancel(ctx, web, gone); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Result(ctx, web, gone); !errors.Is(err, ErrGone) {
			t.Errorf("cancelled: %v", err)
		}
		until(1, 9, 5)
		a, err := w.Result(ctx, web, id)
		if err != nil || a.Content != "ok" || a.Served != backend.Private || a.Depth != backend.Casual || a.OutputTokens != 1 {
			t.Fatalf("got %+v, %v", a, err)
		}
		if n := len(w.small.Asked()); n != 1 {
			t.Errorf("asked %d times", n)
		}
		time.Sleep(50 * time.Minute)
		if _, err := w.Result(ctx, web, id); err != nil {
			t.Errorf("a second time, within the hour: %v", err)
		}
		time.Sleep(15 * time.Minute)
		if _, err := w.Result(ctx, web, id); !errors.Is(err, ErrGone) {
			t.Errorf("after the hour: %v", err)
		}
		if keys := w.store.Keys(); len(keys) != 3 { // two tasks and a slot
			t.Errorf("storage holds %q", keys)
		}
		// One nobody collects is there for a week.
		id = w.submit("canary-triage")
		until(8, 0, 0)
		if _, err := w.Result(ctx, web, id); err != nil {
			t.Errorf("after six days: %v", err)
		}
	})
}

// Work cancelled while the model is on it leaves no answer behind.
func TestCancellingWhatIsBeingAnswered(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.declare("canary-triage", backend.Casual, "day", "07:00")
		w.run()
		defer func() { w.stop() }()
		id := w.submit("canary-triage")
		until(1, 7, 59)
		time.Sleep(30 * time.Second)
		if len(w.small.Asked()) != 1 {
			t.Fatal("it is not being answered")
		}
		if err := w.Cancel(t.Context(), web, id); err != nil {
			t.Fatal(err)
		}
		until(1, 9, 0)
		if _, err := w.Result(t.Context(), web, id); !errors.Is(err, ErrGone) {
			t.Errorf("got %v", err)
		}
		if keys := w.store.Keys(); len(keys) != 2 || strings.Contains(strings.Join(keys, " "), "answers") {
			t.Errorf("storage holds %q", keys)
		}
	})
}

// A task may use its ceiling in a slot and no more. What is left waits for the
// next one, and one piece that takes longer than all of it has no answer.
func TestTheCeilingHolds(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.declare("canary-triage", backend.Casual, "6h", "")
		w.run()
		defer func() { w.stop() }()
		var ids []string
		for range 12 { // each is estimated at 40 seconds, and takes 90
			ids = append(ids, w.submit("canary-triage"))
		}
		w.small.Set(90*time.Second, nil)
		until(1, 5, 0)
		if s := w.tasks(time.Now())[0]; s.Waiting != 12 || s.Behind != 1 {
			t.Errorf("waiting %d, behind %d", s.Waiting, s.Behind)
		}
		answered := map[string]bool{} // a collected one is gone an hour later
		done := func() int {
			for _, id := range ids {
				if _, err := w.Result(t.Context(), web, id); err == nil {
					answered[id] = true
				}
			}
			return len(answered)
		}
		for slot, want := range []int{3, 6, 9, 12} {
			until(1+(6*slot+9)/24, (6*slot+9)%24, 30)
			if got := done(); got != want {
				t.Fatalf("after slot %d: %d are answered, want %d", slot, got, want)
			}
		}
		if n := len(w.cluster.windows()); n != 4 {
			t.Errorf("%d windows for 4 slots", n)
		}
		w.small.Set(time.Hour, nil)
		id := w.submit("canary-triage")
		time.Sleep(12 * time.Hour)
		if _, err := w.Result(t.Context(), web, id); !errors.Is(err, ErrTooLarge) {
			t.Errorf("an hour of work under a ceiling of 5 minutes: %v", err)
		}
	})
}

// A question never starts a model, and is answered while one is up.
func TestAChatNeverStartsAModel(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		w := newWorld(t)
		w.small.Takes, w.medium.Takes = 2*time.Minute, 2*time.Minute
		w.declare("canary-weekly", backend.Focused, "day", "07:00")
		w.run()
		defer func() { w.stop() }()
		chat := func(owner string, depth backend.Depth) (router.Served, error) {
			before := w.Answerable(ctx, owner, backend.Private, depth)
			s, err := w.Chat(ctx, owner, backend.Private, depth, words(), func(string) error { return nil })
			if err != nil && before != nil && before.Error() != err.Error() {
				t.Errorf("asked before: %v; and then: %v", before, err)
			}
			return s, err
		}
		time.Sleep(3 * time.Hour)
		if _, err := chat(web, backend.Casual); !errors.Is(err, ErrAsleep) {
			t.Errorf("asleep: %v", err)
		}
		if _, err := chat(web, backend.Deep); !errors.Is(err, ErrRefused) {
			t.Errorf("deep: %v", err)
		}
		if n := len(w.cluster.windows()); n != 0 {
			t.Fatal("a question started a model")
		}
		w.submit("canary-weekly")
		var later *Later
		if _, err := chat(web, backend.Casual); !errors.As(err, &later) || later.In != 5*time.Hour-time.Minute {
			t.Errorf("with a window ahead: %v, %+v", err, later)
		}
		later = nil
		if _, err := chat("app/shop/other", backend.Casual); !errors.Is(err, ErrAsleep) || errors.As(err, &later) {
			t.Errorf("another learns of the window: %+v", later)
		}
		until(1, 7, 55)
		if _, err := chat(web, backend.Casual); !errors.Is(err, ErrStarting) {
			t.Errorf("while it starts: %v", err)
		}
		until(1, 8, 0)
		// Casual work is answered by the deeper model that is up.
		s, err := chat("app/shop/other", backend.Casual)
		if err != nil || s.Depth != backend.Focused || s.Privacy != backend.Private {
			t.Errorf("while it is up: %+v, %v", s, err)
		}
		if len(w.small.Asked()) != 0 {
			t.Error("the smaller model was asked, and is not up")
		}
		until(1, 9, 0)
		if w.cluster.anyUp() {
			t.Error("a conversation kept the model up")
		}
	})
}

// A conversation in the window's last moment has a minute, and no more.
func TestAChatDoesNotKeepAWindowOpen(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.declare("canary-triage", backend.Casual, "day", "07:00")
		w.run()
		defer func() { w.stop() }()
		w.submit("canary-triage")
		until(1, 7, 59)
		time.Sleep(40 * time.Second) // the work has 20 seconds left
		w.small.Set(time.Hour, nil)
		begun := time.Now()
		_, err := w.Chat(t.Context(), web, backend.Private, backend.Casual, words(), func(string) error { return nil })
		if took := time.Since(begun); err == nil || took > 2*time.Minute {
			t.Errorf("it ended after %s with %v", took, err)
		}
		time.Sleep(busy)
		if w.cluster.anyUp() {
			t.Error("the model is still up")
		}
	})
}

// Every task is planned for months ahead, so there is an end to them.
func TestTooManyTasks(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.kernel.limit = 10000
		w.run()
		defer func() { w.stop() }()
		for i := range maxTasks {
			w.add(fmt.Sprintf("canary-%d", i), backend.Casual, "month", "")
		}
		q, err := w.Quote(t.Context(), control.Task{Name: "canary-more", Depth: backend.Casual, Every: "month", Zone: "UTC", CeilingMinutes: 5, Prompt: secret})
		if err != nil || q.Refused != codeTooLarge {
			t.Errorf("one more: %+v, %v", q, err)
		}
	})
}

// A conversation that is cut off is told why: the limit, or that the window is
// over. Not that the model broke, which is what the connection looks like.
func TestAChatIsToldWhyItEnded(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.declare("canary-triage", backend.Casual, "6h", "")
		w.run()
		defer func() { w.stop() }()
		chat := func(day, hour int) error {
			w.submit("canary-triage")
			w.small.Set(time.Minute, nil)
			until(day, hour-1, 59)
			time.Sleep(30 * time.Second) // the work has 30 seconds left
			w.small.Set(time.Hour, nil)
			_, err := w.Chat(t.Context(), web, backend.Private, backend.Casual, words(), func(string) error { return nil })
			return err
		}
		if err := chat(1, 9); !errors.Is(err, ErrAsleep) {
			t.Errorf("the window is over: %v", err)
		}
		time.Sleep(time.Hour)
		go func() {
			time.Sleep(time.Until(time.Date(2000, 1, 1, 14, 59, 40, 0, time.UTC)))
			w.kernel.set(func(m *meter) { m.bend = func(s *kernel.Status) { s.Level = cost.LevelReached.String() } })
		}()
		if err := chat(1, 15); !errors.Is(err, ErrHeld) {
			t.Errorf("the limit is reached: %v", err)
		}
		if err := w.Accepts(web, "canary-triage"); err != nil {
			t.Errorf("work is not accepted while models are held: %v", err)
		}
		if err := w.Accepts(web, "canary-other"); !errors.Is(err, ErrUndeclared) {
			t.Errorf("an undeclared task: %v", err)
		}
	})
}

func TestTheOperatorsTasks(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		w := newWorld(t)
		w.run()
		defer func() { w.stop() }()
		base := control.Task{Name: "canary-brief", Depth: backend.Casual, Every: "day", At: "07:00", Zone: "Europe/Copenhagen", CeilingMinutes: 5, Prompt: secret}
		change := func(f func(*control.Task)) control.Task { t := base; f(&t); return t }

		for name, bad := range map[string]control.Task{
			"a name":  change(func(t *control.Task) { t.Name = "../canary" }),
			"depth":   change(func(t *control.Task) { t.Depth = "Casual" }),
			"prompt":  change(func(t *control.Task) { t.Prompt = " \n" }),
			"ceiling": change(func(t *control.Task) { t.CeilingMinutes = 0 }),
			"zone":    change(func(t *control.Task) { t.Zone = "" }),
			"always":  change(func(t *control.Task) { t.Every, t.At = "always", "" }),
		} {
			var r *Refused
			if _, err := w.Quote(ctx, bad); !errors.As(err, &r) || strings.Contains(r.Text, secret) {
				t.Errorf("%s: %v", name, err)
			}
		}
		for code, c := range map[string]control.Task{
			control.CodeNoModel:   change(func(t *control.Task) { t.Depth = backend.Deep }),
			control.CodeOverLimit: change(func(t *control.Task) { t.Every, t.At = "1h", "" }),
			codeTooLarge:          change(func(t *control.Task) { t.CeilingMinutes = 101 }),
		} {
			if q, err := w.Quote(ctx, c); err != nil || q.Refused != code || q.Text == "" {
				t.Errorf("%s: %+v, %v", code, q, err)
			}
			if _, err := w.AddTask(ctx, control.AddTask{Task: c, AddsUSD: 1e6, MonthUSD: 1e6}); err == nil {
				t.Errorf("%s: it was added", code)
			}
		}
		q := w.add(base.Name, base.Depth, base.Every, base.At)
		if q.Model != "small" || q.AddsUSD < 7 || q.AddsUSD > 9 || q.Task.Within != "1h0m0s" || !q.First.Equal(time.Date(2000, 1, 1, 7, 0, 0, 0, time.UTC)) {
			t.Errorf("the quote is %+v", q)
		}
		if q, _ := w.Quote(ctx, base); q.Refused != control.CodeExists {
			t.Errorf("a second of the name: %+v", q)
		}
		// One that shares the window adds its minutes alone, and one that was
		// agreed to at a lower price is not taken.
		second := change(func(t *control.Task) { t.Name, t.Zone = "canary-second", "UTC" })
		q2, err := w.Quote(ctx, second)
		if err != nil || q2.AddsUSD > 2.5 || q2.MonthUSD < q.MonthUSD {
			t.Errorf("sharing: %+v, %v", q2, err)
		}
		var r *Refused
		if _, err := w.AddTask(ctx, control.AddTask{Task: second, AddsUSD: q2.AddsUSD - 0.02, MonthUSD: q2.MonthUSD}); !errors.As(err, &r) || r.Code != control.CodeDearer {
			t.Errorf("at yesterday's price: %v", err)
		}
		w.kernel.set(func(m *meter) { m.err = errors.New("no answer") })
		time.Sleep(remembered)
		if q, _ := w.Quote(ctx, second); q.Refused != control.CodeUnmetered {
			t.Errorf("without a meter: %+v", q)
		}
		w.kernel.set(func(m *meter) { m.err = nil })
		until(2, 0, 0)

		s := w.State(ctx)
		if len(s.Tasks) != 1 || s.Tasks[0].Task.Prompt != "" || s.Tasks[0].Last.IsZero() || !s.Tasks[0].Next.Equal(time.Date(2000, 1, 2, 7, 0, 0, 0, time.UTC)) {
			t.Errorf("the state says %+v", s.Tasks)
		}
		if len(s.Next) == 0 || s.Next[0].USD <= 0 || !slices.Equal(s.Next[0].Tasks, []string{"operator/canary-brief"}) || s.Money.FreeUSD <= 0 || s.Money.MonthUSD != q.MonthUSD {
			t.Errorf("the state says %+v and %+v", s.Next, s.Money)
		}
		if a, err := w.Answers(ctx, base.Name); err != nil || a.Task.Prompt == "" || len(a.Answers) != 1 {
			t.Errorf("%+v, %v", a, err)
		}
		if err := w.RemoveTask(ctx, base.Name); err != nil {
			t.Fatal(err)
		}
		if err := w.RemoveTask(ctx, base.Name); !errors.As(err, &r) || r.Code != control.CodeNotFound {
			t.Errorf("removed twice: %v", err)
		}
		time.Sleep(time.Second) // the loop deletes the rest
		if keys := w.store.Keys(); len(keys) != 0 {
			t.Errorf("storage holds %q", keys)
		}
		until(3, 0, 0)
		if n := len(w.cluster.windows()); n != 1 {
			t.Errorf("%d windows; the task is gone", n)
		}
	})
}

// Phase 6.1 as it is deployed: no model at all.
func TestAnInstanceWithoutAModel(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		m := &memstore.Store{}
		r, _ := router.New(policy.Policy{}, nil, nil)
		e, err := New(Config{Instance: "prod", Measured: schedule.Assumed, Router: r, Records: store.NewRecords(m),
			Meter: &meter{limit: 100}, Log: slog.New(slog.DiscardHandler)})
		if err != nil {
			t.Fatal(err)
		}
		ctx2, cancel := context.WithCancel(ctx)
		go e.Run(ctx2)
		time.Sleep(time.Hour)
		if err := e.Answerable(ctx, web, backend.Private, backend.Casual); !errors.Is(err, ErrRefused) {
			t.Errorf("a chat: %v", err)
		}
		if _, err := e.Submit(ctx, web, "triage", words()); !errors.Is(err, ErrUndeclared) {
			t.Errorf("work: %v", err)
		}
		s := e.State(ctx)
		for _, d := range s.Depths {
			if d.State != "absent" || d.Model != "" {
				t.Errorf("%+v", d)
			}
		}
		if len(s.Depths) != 3 || len(s.Holds) != 0 || s.Window != nil || !s.Money.Metered || s.Storage != "ready" {
			t.Errorf("%+v", s)
		}
		if m.Writes() != 0 {
			t.Error("it wrote something")
		}
		if !e.Alive() {
			t.Error("it is not alive")
		}
		cancel()
		time.Sleep(16 * time.Minute)
		if e.Alive() {
			t.Error("a loop that has stopped is alive")
		}
	})
	if _, err := New(Config{}); err == nil {
		t.Error("an empty configuration was taken")
	}
}

// A month in which everything goes wrong at random. Whatever happens, every
// piece of work gets one answer, one model is up at a time (the cluster
// checks), and none is left up.
func TestAMonthOfTrouble(t *testing.T) {
	t.Parallel()
	for seed := range uint64(4) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				rnd := rand.New(rand.NewPCG(seed, 61))
				w := newWorld(t)
				w.kernel.limit = 1000
				w.small.Takes, w.medium.Takes = 20*time.Second, 40*time.Second
				w.declare("canary-hours", backend.Casual, "6h", "")
				w.declare("canary-days", backend.Focused, "day", "07:00")
				w.run()
				defer func() { w.stop() }()
				time.Sleep(time.Minute)
				w.add("canary-brief", backend.Casual, "12h", "")
				var ids []string
				trouble := func() {
					switch rnd.IntN(6) {
					case 0:
						w.crash()
						time.Sleep(time.Duration(rnd.IntN(600)) * time.Second)
						w.run()
					case 1:
						w.stop()
						w.run()
					case 2:
						w.store.Fail(store.ErrSealed)
						time.Sleep(time.Duration(rnd.IntN(6*3600)) * time.Second)
						w.store.Fail(nil)
					case 3:
						w.kernel.set(func(m *meter) { m.bend = func(s *kernel.Status) { s.Level = cost.LevelReached.String() } })
						time.Sleep(time.Duration(rnd.IntN(6*3600)) * time.Second)
						w.kernel.set(func(m *meter) { m.bend = nil })
					case 4:
						w.cluster.put("small", false)
						w.cluster.put("medium", false)
					case 5:
						w.cluster.deaf(true)
						time.Sleep(time.Duration(rnd.IntN(1200)) * time.Second)
						w.cluster.deaf(false)
					}
				}
				for time.Now().Day() < 28 {
					time.Sleep(time.Duration(rnd.IntN(3*3600)) * time.Second)
					if id, err := w.Submit(t.Context(), web, []string{"canary-hours", "canary-days"}[rnd.IntN(2)], words()); err == nil {
						ids = append(ids, id)
					}
					if rnd.IntN(3) == 0 {
						// In a window, if there is one soon.
						if ws := w.State(t.Context()).Next; len(ws) > 0 {
							time.Sleep(max(time.Until(ws[0].Open.Add(time.Duration(rnd.IntN(700))*time.Second)), 0))
						}
						trouble()
						time.Sleep(time.Minute)
						_ = w.Release(t.Context())
					}
				}
				time.Sleep(60 * time.Hour)
				synctest.Wait()
				failed := 0
				for i, id := range ids {
					switch _, err := w.Result(t.Context(), web, id); {
					case errors.Is(err, ErrFailed):
						failed++
					case errors.Is(err, ErrGone): // older than a week
					case err != nil:
						t.Errorf("%d of %d: %v", i, len(ids), err)
					}
				}
				if w.cluster.anyUp() {
					t.Error("a model was left up")
				}
				for _, k := range w.store.Keys() {
					if strings.HasPrefix(k, "work/") || strings.HasPrefix(k, "starts/") {
						t.Errorf("left behind: %s", k)
					}
				}
				if len(ids) < 100 || failed > len(ids)/10 {
					t.Errorf("%d pieces of work, %d failed", len(ids), failed)
				}
				t.Logf("%d pieces of work, %d failed, %d windows, %s of GPU", len(ids), failed, len(w.cluster.windows()), w.cluster.spent)
			})
		})
	}
}
