// Package runtime keeps AllThing's work and opens and closes the windows it is
// done in.
//
// One loop decides everything about a GPU: when a model comes up, for whose
// work, and that it goes down again. A request never does. What the loop may
// ask of the cluster is an interface with two verbs, and the only counts it
// can ask for are zero and one.
package runtime

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sofmon/farcast/allthing/backend"
	"github.com/sofmon/farcast/allthing/catalog"
	"github.com/sofmon/farcast/allthing/router"
	"github.com/sofmon/farcast/allthing/schedule"
	"github.com/sofmon/farcast/allthing/store"
	"github.com/sofmon/farcast/technocore/kernel"
)

// Why a request was not served. Each is one code of ../docs/wire.md. None says
// anything about what was asked.
var (
	ErrRefused     = router.ErrRefused
	ErrStarting    = errors.New("runtime: a model is starting")
	ErrAsleep      = errors.New("runtime: no model is up")
	ErrHeld        = errors.New("runtime: the models are held down")
	ErrPending     = errors.New("runtime: not answered yet")
	ErrUndeclared  = errors.New("runtime: no such task is declared")
	ErrFailed      = errors.New("runtime: there will be no answer")
	ErrFull        = errors.New("runtime: as much of this task waits as may")
	ErrGone        = errors.New("runtime: no such work")
	ErrTooLarge    = errors.New("runtime: more than the task may use")
	ErrSealed      = errors.New("runtime: storage is sealed")
	ErrUnavailable = errors.New("runtime: storage did not answer")
)

// Later is a refusal that says when asking again may help. It is an estimate.
type Later struct {
	Err error
	In  time.Duration
}

func (l *Later) Error() string { return l.Err.Error() }
func (l *Later) Unwrap() error { return l.Err }

// Meter reads what the kernel publishes about the instance's money.
type Meter interface {
	Status(ctx context.Context) (kernel.Status, error)
}

// Models is what the loop may ask of the cluster, by a model's name.
type Models interface {
	Observe(ctx context.Context, model string) (Observed, error)
	// Scale asks for one replica of the model, or for none.
	Scale(ctx context.Context, model string, up bool) error
}

// Observed is how a model stands in the cluster.
type Observed struct {
	Up    bool // a replica is asked for
	Ready bool // it answers
	Pods  int  // Pods that are still there, also while they go
	// Why is the scheduler's own word on a Pod that does not start.
	Why string
}

// Config is what an Engine is built from.
type Config struct {
	Instance string
	Catalog  catalog.Catalog
	Measured schedule.Measured
	// Router holds a private backend for each model a depth is mapped to,
	// under the model's name.
	Router  *router.Router
	Records *store.Records
	Meter   Meter
	// Models may be nil while the catalog has none.
	Models Models
	Log    *slog.Logger
}

// Engine is AllThing at work. Run is its loop, and the other methods may be
// called while it runs and before.
type Engine struct {
	Config

	// changing is held while the operator's tasks and holds are changed, so
	// that what was quoted is what is written.
	changing sync.Mutex
	// saving is held while an answer is written, so that the loop and the
	// window do not write the same one at once. The loop never waits for it.
	saving sync.Mutex
	// metering is held while the kernel's status is read.
	metering sync.Mutex
	wake     chan struct{}
	// looked is when the loop last did, in nanoseconds. It is apart from mu,
	// so that the kubelet's question waits for nobody.
	looked atomic.Int64

	mu sync.Mutex
	// Until loaded, c is empty and says nothing.
	loaded    bool
	c         store.Contents
	rhythms   map[store.Ref]schedule.Rhythm
	where     map[address]store.Ref // of applications' work and answers
	used      map[store.Ref]used
	unsaved   map[store.Piece]store.Answer
	storage   error // nil, ErrSealed or ErrUnavailable
	doubt     bool  // a call took longer than its caller would wait
	damaged   bool  // it answers, and what it holds cannot be read
	contacted time.Time

	window *window
	// quiet is since when no model has had a Pod, and zero while one has or
	// nobody knows.
	quiet time.Time
	// rest is when the next window may open after one that failed: its model
	// did not come up or did not last, or the gateway did not live to close
	// it. Such a window's note stays in c.Opened, and why says what it was.
	rest time.Time
	why  string

	money money

	// recent is the last plan that was made, and when. A change to the work
	// or the tasks makes it zero.
	recent   []schedule.Window
	recentAt time.Time

	// predicting is held while a forecast is made. One is much work, and the
	// gateway is small. Under it, forecast is what the tasks cost that there
	// were at the change'th change, in the month it was asked in.
	predicting sync.Mutex
	change     int // under mu
	forecast   struct {
		schedule.Forecast
		change int
		month  time.Month
	}
}

// address is how an application names its work: it knows no more of it.
type address struct{ owner, id string }

type used struct {
	slot  time.Time
	worth time.Duration // at speed 1
}

const (
	// idle is how often the loop looks when nothing is up, and busy when
	// something is, or should soon be.
	idle = 30 * time.Second
	busy = 5 * time.Second
	// settle is how long no model must have had a Pod before the next may come
	// up. The kernel must see the first gone, or it would count two windows as
	// one that lasts too long. That it did is start's to check, by a clock that
	// may be another machine's.
	settle = time.Minute
	// drain is how long conversations may go on after the last work is done.
	drain = time.Minute
	// patience bounds one call to storage or the cluster.
	patience = time.Minute
	// ahead is how far the plan looks for the operator's tasks.
	ahead = 48 * time.Hour

	maxStarts  = 3    // of one piece of work, without an answer
	maxWaiting = 1000 // pieces of one task
	maxFailed  = 2    // windows in a row
	maxBroken  = 2    // answers in a row
	maxTasks   = 50   // of the operator's: each is planned for months ahead
	maxStale   = 100  // objects deleted in one turn, which must not take long
	// maxInputs is how much of a window's work is read before it opens, and
	// maxAnswer the longest answer that is kept: written down it can be six
	// times as long, and a stored object is at most 17 MiB.
	maxInputs = 32 << 20
	maxAnswer = 2 << 20

	// An answer is deleted an hour after it was first collected, or after a
	// week.
	keepCollected = time.Hour
	keepAnswer    = 7 * 24 * time.Hour
)

// Reasons for a hold, as the wire writes them.
const (
	holdCost     = "cost"
	holdStorage  = "storage"
	holdRuntime  = "runtime"
	holdOperator = "operator"
)

// New refuses a configuration in which a mapped model could not be asked.
func New(cfg Config) (*Engine, error) {
	if err := cfg.Catalog.Validate(); err != nil {
		return nil, err
	}
	if cfg.Instance == "" || cfg.Router == nil || cfg.Records == nil || cfg.Meter == nil || cfg.Log == nil {
		return nil, errors.New("runtime: an instance, a router, storage, a meter and a log are needed")
	}
	if len(cfg.Catalog.Models) > 0 && cfg.Models == nil {
		return nil, errors.New("runtime: there are models and no way to start one")
	}
	for _, name := range cfg.Catalog.Depths {
		if !slices.ContainsFunc(cfg.Router.Private(), func(b backend.Backend) bool {
			return b.Name() == name && b.Depth() == cfg.Catalog.Depth(name)
		}) {
			return nil, fmt.Errorf("runtime: nothing answers for the model %s at its depth", name)
		}
	}
	e := &Engine{
		Config: cfg, wake: make(chan struct{}, 1), storage: ErrUnavailable,
		rhythms: map[store.Ref]schedule.Rhythm{}, where: map[address]store.Ref{}, used: map[store.Ref]used{},
		unsaved: map[store.Piece]store.Answer{},
	}
	e.looked.Store(time.Now().UnixNano())
	return e, nil
}

// Run looks, and acts, until the context ends. Then it closes the window that
// is open, because nothing else would for up to two hours.
func (e *Engine) Run(ctx context.Context) {
	for {
		wait := e.look(ctx)
		e.looked.Store(time.Now().UnixNano())
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			last, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
			e.close(last, ending{why: "the gateway is stopping", now: true})
			return
		case <-timer.C:
		case <-e.wake:
			timer.Stop()
		}
	}
}

// Alive reports whether the loop has looked lately. Every call it makes is
// bounded, so one that has not is stuck.
func (e *Engine) Alive() bool {
	return time.Since(time.Unix(0, e.looked.Load())) < 15*time.Minute
}

// again makes the loop look now.
func (e *Engine) again() {
	select {
	case e.wake <- struct{}{}:
	default:
	}
}

// look is one turn of the loop. It returns how long to wait for the next.
func (e *Engine) look(ctx context.Context) time.Duration {
	e.reach(ctx)
	if e.open() != nil {
		e.supervise(ctx)
		return busy
	}
	if !e.clear(ctx) {
		return busy
	}
	next, ok := e.next()
	if !ok {
		return idle
	}
	if wait := time.Until(next.Open); wait > 0 {
		return min(wait, idle)
	}
	if e.start(ctx, next) {
		return busy
	}
	return idle
}

func (e *Engine) open() *window {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.window
}

// clear puts down every model that no window accounts for, whoever brought it
// up, and reports whether all of them have been gone for long enough. On the
// first turn that is what a gateway that stopped halfway left behind.
func (e *Engine) clear(ctx context.Context) bool {
	gone := true
	for _, m := range e.Catalog.Models {
		o, err := e.observe(ctx, m.Name)
		if err != nil {
			e.Log.Warn("the cluster did not say how a model stands", "model", m.Name, "err", err)
			gone = false
			continue
		}
		if o.Up {
			e.Log.Warn("a model is up without a window; it is put down", "model", m.Name)
			if err := e.scale(ctx, m.Name, false); err != nil {
				e.Log.Error("a model could not be put down", "model", m.Name, "err", err)
			}
		}
		gone = gone && !o.Up && o.Pods == 0
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	switch {
	case !gone:
		e.quiet = time.Time{}
	case e.quiet.IsZero():
		e.quiet = time.Now()
	}
	return gone && time.Since(e.quiet) >= settle
}

func (e *Engine) observe(ctx context.Context, model string) (Observed, error) {
	ctx, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	return e.Models.Observe(ctx, model)
}

func (e *Engine) scale(ctx context.Context, model string, up bool) error {
	ctx, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	return e.Models.Scale(ctx, model, up)
}

// dues is the work that waits, each task's at its slot. The caller holds mu.
//
// A slot nobody could serve is not made up for: the newest one that has come
// runs once, with all that waited for it.
func (e *Engine) dues(now time.Time) []schedule.Due {
	var out []schedule.Due
	for ref, t := range e.c.Tasks {
		r := e.rhythms[ref]
		if r.Always() || e.window.has(ref) {
			continue
		}
		ceiling := e.Measured.Ceiling(e.Catalog, t.Depth, t.CeilingMinutes)
		newest := false
		add := func(slot time.Time, ceiling time.Duration, items []schedule.Item) {
			if len(items) > 0 {
				out = append(out, schedule.Due{Owner: ref.Owner, Task: ref.Task, Slot: slot, Deadline: slot.Add(r.Within()),
					Depth: t.Depth, Items: items, Ceiling: ceiling, Newest: newest})
			}
		}
		last := r.Last(now)
		left := ceiling
		if u := e.used[ref]; u.slot.Equal(last) {
			left -= u.worth
		}
		come := last.After(e.c.Finished[ref]) && last.After(t.Added) && left > 0

		if t.Prompt != "" {
			takes := e.Measured.Takes(len(t.Prompt))
			newest = true
			if come {
				add(last, left, e.items(ref, []string{store.SlotID(last)}, takes))
			}
			for slot := r.Next(now); ; slot = r.Next(slot) {
				add(slot, ceiling, e.items(ref, []string{store.SlotID(slot)}, takes))
				if !slot.Before(now.Add(ahead)) {
					break
				}
			}
			continue
		}
		waiting := e.c.Work[ref]
		n := 0
		for ; come && n < len(waiting); n++ {
			if at, _, _ := store.ParseID(waiting[n]); at.After(last) {
				break
			}
		}
		add(last, left, e.items(ref, waiting[:n], 0))
		add(r.Next(now), ceiling, e.items(ref, waiting[n:], 0))
	}
	return out
}

// items is the work with these IDs, without what has its answer already, also
// where that is only in memory, or where the note is missing that its slot is
// finished. takes is for work whose ID does not say. The caller holds mu.
func (e *Engine) items(ref store.Ref, ids []string, takes time.Duration) []schedule.Item {
	var out []schedule.Item
	for _, id := range ids {
		p := store.Piece{Ref: ref, ID: id}
		if _, ok := e.unsaved[p]; ok {
			continue
		}
		if _, ok := e.c.Answers[p]; ok {
			continue
		}
		it := schedule.Item{ID: id, Takes: takes}
		if _, t, ok := store.ParseID(id); ok {
			it.Takes = t
		}
		out = append(out, it)
	}
	return out
}

// plan is the windows for all that waits. The caller holds mu.
func (e *Engine) plan(now time.Time) []schedule.Window {
	from := now
	for _, t := range []time.Time{e.rest, e.quiet.Add(settle), e.window.end(e.Measured)} {
		if t.After(from) {
			from = t
		}
	}
	e.recent, e.recentAt = schedule.Plan(from, e.dues(now), e.Catalog, e.Measured), now
	return e.recent
}

// recently is the plan as it was a moment ago, for an answer that may be a
// little old. Applications can ask for those as often as they like, and must
// not keep the loop from its work. The caller holds mu.
func (e *Engine) recently(now time.Time) []schedule.Window {
	if e.recentAt.IsZero() || now.Sub(e.recentAt) >= busy {
		return e.plan(now)
	}
	return e.recent
}

func (e *Engine) next() (schedule.Window, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if ws := e.plan(time.Now()); len(ws) > 0 {
		return ws[0], true
	}
	return schedule.Window{}, false
}
