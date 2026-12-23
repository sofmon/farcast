package runtime

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sofmon/farcast/allthing/backend"
	"github.com/sofmon/farcast/allthing/catalog"
	"github.com/sofmon/farcast/allthing/schedule"
	"github.com/sofmon/farcast/allthing/store"
)

// phase is how far an open window is.
type phase string

const (
	starting phase = "starting"
	serving  phase = "ready"
	closing  phase = "closing"
)

// window is the one that is open. Everything but phase is fixed when it opens.
type window struct {
	plan   schedule.Window
	model  catalog.Model
	opened time.Time
	until  time.Time
	inputs map[store.Piece][]backend.Message

	// ctx ends every call to the model.
	ctx    context.Context
	cancel context.CancelFunc
	// done closes when the waiting work is, or has been given up. It is nil
	// until the model answers.
	done  chan struct{}
	chats sync.WaitGroup
	// joined counts the conversations that ever were in it, and talking those
	// that are, under Engine.mu. They share the model with the work.
	joined, talking int
	// broke counts the answers in a row that broke off. At maxBroken the model
	// is not well, and the rest of the work is not thrown after it. It belongs
	// to work until done is closed.
	broke int
	// fine says that it gave an answer.
	fine bool

	phase phase // under Engine.mu
}

// has reports whether a task's work is in the window. Like end, it may be
// asked of no window.
func (w *window) has(ref store.Ref) bool {
	if w == nil {
		return false
	}
	for _, r := range w.plan.Runs {
		if r.Owner == ref.Owner && r.Task == ref.Task {
			return true
		}
	}
	return false
}

// end is when the next window can open if this one goes as planned.
func (w *window) end(m schedule.Measured) time.Time {
	if w == nil {
		return time.Time{}
	}
	return w.opened.Add(w.plan.Length + m.Pause)
}

// start opens a window, if all four checks pass, and reports whether it did.
// Any that fails starts nothing. The fourth, that nothing else is open, is
// the loop's: it does not get here otherwise.
func (e *Engine) start(ctx context.Context, plan schedule.Window) bool {
	now := time.Now()
	e.mu.Lock()
	_, held := e.c.Holds[holdOperator]
	_, broken := e.c.Holds[holdRuntime]
	resting, quiet := now.Before(e.rest), e.quiet
	e.mu.Unlock()
	if held || broken || resting {
		return false
	}
	m := e.meter(ctx, 0)
	if _, why := m.afford(plan, now); why != "" {
		return false
	}
	if !m.At.After(quiet) {
		return false // the kernel has not looked since the last model went
	}
	inputs, ok := e.inputs(ctx, plan)
	if !ok {
		return false
	}
	// Before, and not after: if the gateway does not live to close it, the
	// next one has to know that it was open.
	opened := store.Opened{Model: plan.Model, At: time.Now()}
	if e.note(e.Records.SaveOpened(ctx, opened)) != nil {
		// It may be there all the same. Left behind, such a note would be read
		// as a window that failed, whenever the gateway next starts.
		e.mu.Lock()
		e.c.Stale = append(e.c.Stale, store.OpenedKey(opened))
		e.mu.Unlock()
		return false
	}

	w := &window{plan: plan, opened: opened.At, inputs: inputs, phase: starting}
	for _, m := range e.Catalog.Models {
		if m.Name == plan.Model {
			w.model = m
		}
	}
	w.until = w.opened.Add(plan.Bound)
	w.ctx, w.cancel = context.WithCancel(context.WithoutCancel(ctx))
	// From here on the window is open, also if the answer to this call is
	// lost: supervise finds out whether the model comes up.
	e.mu.Lock()
	if _, held = e.c.Holds[holdOperator]; held {
		// It came while all this was looked at, and was told that no window
		// opens any more.
		e.mu.Unlock()
		w.cancel()
		_ = e.drop(ctx, store.OpenedKey(opened))
		return false
	}
	e.window, e.quiet = w, time.Time{}
	e.c.Opened = append(e.c.Opened, opened)
	e.mu.Unlock()
	e.Log.Info("a window opens", "model", plan.Model, "until", w.until.UTC(), "usd", plan.USD)
	if err := e.scale(ctx, plan.Model, true); err != nil {
		e.Log.Error("a model could not be brought up", "model", plan.Model, "err", err)
		e.close(ctx, ending{why: "the cluster refused to start the model", failed: true, now: true})
	}
	return true
}

// inputs is the third check: storage is there, and the work can be read. Work
// that cannot has its answer now, and holds up nobody else's: a window opens
// if any is left. It reads up to maxInputs, and not for longer than half its
// patience: the rest is read as the window runs.
func (e *Engine) inputs(ctx context.Context, plan schedule.Window) (map[store.Piece][]backend.Message, bool) {
	ctx, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	begun := time.Now()
	if e.note(e.Records.Probe(ctx)) != nil {
		return nil, false
	}
	out := map[store.Piece][]backend.Message{}
	size := 0
	for _, r := range plan.Runs {
		for _, it := range r.Items {
			if size >= maxInputs || len(out) > 0 && time.Since(begun) >= patience/2 {
				return out, true
			}
			p := store.Piece{Ref: store.Ref{Owner: r.Owner, Task: r.Task}, ID: it.ID}
			messages, err := e.input(ctx, p)
			switch {
			case errors.Is(err, errSkip):
				continue
			case err != nil:
				return nil, false
			}
			out[p] = messages
			for _, m := range messages {
				size += len(m.Content)
			}
		}
	}
	return out, len(out) > 0
}

// errSkip: this piece needs no answer from a model any more.
var errSkip = errors.New("runtime: nothing to ask")

// input is what a piece of work asks.
func (e *Engine) input(ctx context.Context, p store.Piece) ([]backend.Message, error) {
	e.mu.Lock()
	prompt, waits := e.c.Tasks[p.Ref].Prompt, e.waits(p)
	e.mu.Unlock()
	if !waits {
		return nil, errSkip
	}
	if prompt != "" {
		return []backend.Message{{Role: backend.RoleUser, Content: prompt}}, nil
	}
	w, err := e.Records.Work(ctx, p)
	if gone := e.note(err); gone != nil {
		return nil, gone
	}
	switch {
	case errors.Is(err, store.ErrNotFound):
		// Deleted, and not by this gateway.
		e.mu.Lock()
		e.forget(p)
		e.mu.Unlock()
		return nil, errSkip
	case err != nil:
		if err := e.save(ctx, p, store.Answer{AnsweredAt: time.Now(), Failed: failed}); err != nil {
			return nil, err
		}
		return nil, errSkip
	}
	return w.Messages, nil
}

// ending is why a window closes.
type ending struct {
	why string
	// failed says that the model did not come up, or did not last.
	failed bool
	// down says that somebody else put it down. That is a failure too, unless
	// it was the kernel at the cost limit.
	down bool
	// now ends conversations too. Otherwise they have a moment to finish.
	now bool
}

// supervise looks at the open window, and closes it when it is over: when its
// work is done, when its time is, and when it may not or cannot go on.
func (e *Engine) supervise(ctx context.Context) {
	w := e.open()
	now := time.Now()
	e.mu.Lock()
	at, storage := w.phase, e.storage
	e.mu.Unlock()
	if at == closing { // the model could not be put down
		e.close(ctx, ending{why: "it is over", now: true})
		return
	}
	if e.meter(ctx, idle/2).reached() {
		e.close(ctx, ending{why: "the cost limit is reached", now: true})
		return
	}
	if storage != nil {
		e.close(ctx, ending{why: "storage is not there", now: true})
		return
	}
	if !now.Before(w.until) {
		e.close(ctx, ending{why: "its time is over", now: true, failed: at == starting})
		return
	}
	o, err := e.observe(ctx, w.plan.Model)
	switch {
	case err != nil:
		// The bound above ends it if this goes on.
		e.Log.Warn("the cluster did not say how a model stands", "model", w.plan.Model, "err", err)
	case !o.Up:
		// The kernel does this, or the operator. Either had a reason, so it is
		// not brought up again.
		e.close(ctx, ending{why: "something else put the model down", now: true, failed: true, down: true})
	case at == starting && o.Ready:
		e.mu.Lock()
		w.phase, w.done = serving, make(chan struct{})
		e.mu.Unlock()
		e.Log.Info("a model answers", "model", w.plan.Model, "after", now.Sub(w.opened).Round(time.Second).String())
		go e.work(w)
	case at == starting && now.Sub(w.opened) >= e.Measured.StartDeadline:
		why := "the model did not start in time"
		if o.Why != "" {
			why += ": " + o.Why
		}
		e.close(ctx, ending{why: why, now: true, failed: true})
	case at == serving && !o.Ready:
		e.close(ctx, ending{why: "the model stopped answering", now: true, failed: true})
	case at == serving:
		select {
		case <-w.done:
			if w.broke >= maxBroken || w.broke > 0 && !w.fine {
				e.close(ctx, ending{why: "the model broke off again and again", now: true, failed: true})
				return
			}
			e.close(ctx, ending{why: "its work is done"})
		default:
		}
	}
}

// close puts the model down. Work that has no answer goes back to the plan. If
// the cluster refuses, the window stays in its last phase and the next turn
// tries again: a model nobody uses must not stay up because of one lost call.
func (e *Engine) close(ctx context.Context, end ending) {
	w := e.open()
	if w == nil {
		return
	}
	e.mu.Lock()
	first := w.phase != closing
	w.phase = closing // no conversation joins from here on
	done := w.done
	e.mu.Unlock()
	if !end.now {
		drained := make(chan struct{})
		go func() { w.chats.Wait(); close(drained) }()
		select {
		case <-drained:
		case <-ctx.Done():
		case <-time.After(drain):
		}
	}
	w.cancel()
	// At once. An answer may still be on its way to a storage that is slow,
	// and needs no model for that.
	err := e.scale(ctx, w.plan.Model, false)
	if err != nil {
		e.Log.Error("a model could not be put down", "model", w.plan.Model, "err", err)
	}
	if done != nil {
		<-done
	}
	if first {
		if end.down && e.limited(ctx) {
			end.why, end.failed = "the cost limit is reached", false
		}
		e.Log.Info("a window closes", "model", w.plan.Model, "why", end.why, "after", time.Since(w.opened).Round(time.Second).String())
		e.count(ctx, w, end)
	}
	if err != nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.window = nil
}

// limited reports whether the kernel says that the limit is reached. At the
// limit it stops everything first and says so after, so it is asked twice.
func (e *Engine) limited(ctx context.Context) bool {
	if e.meter(ctx, 0).reached() {
		return true
	}
	select {
	case <-ctx.Done():
	case <-time.After(busy):
	}
	return e.meter(ctx, 0).reached()
}

// count remembers how windows end. After one that failed the models rest for
// an hour: what ails them is seldom gone in a minute, and each try costs a
// start. After two in a row they stay down until the operator releases them.
//
// The notes of the windows are the memory of it, so that it outlives the
// gateway: the note of one that failed stays, one that gave an answer clears
// them all, and any other takes its own away.
func (e *Engine) count(ctx context.Context, w *window, end ending) {
	now := time.Now()
	e.mu.Lock()
	var over []store.Opened
	switch {
	case end.failed:
		e.why, e.rest = end.why, now.Add(time.Hour)
		if len(e.c.Opened) >= maxFailed {
			e.c.Holds[holdRuntime] = now
			e.Log.Warn("the models are held down until the operator releases them", "why", end.why)
		}
	case w.fine:
		over, e.c.Opened = e.c.Opened, nil
	default:
		own := func(o store.Opened) bool { return o.At.Equal(w.opened) }
		for _, o := range e.c.Opened {
			if own(o) {
				over = append(over, o)
			}
		}
		e.c.Opened = slices.DeleteFunc(slices.Clone(e.c.Opened), own)
	}
	e.mu.Unlock()
	keys := make([]string, 0, len(over))
	for _, o := range over {
		keys = append(keys, store.OpenedKey(o))
	}
	_ = e.drop(ctx, keys...)
}

// work does what the window is for, one piece after another, and writes each
// answer as it comes.
func (e *Engine) work(w *window) {
	defer close(w.done)
	for _, run := range w.plan.Runs {
		ref := store.Ref{Owner: run.Owner, Task: run.Task}
		left := run.Budget
		e.mu.Lock()
		t := e.c.Tasks[ref]
		e.mu.Unlock()
		all := min(e.Measured.On(w.plan.Model, e.Measured.Ceiling(e.Catalog, t.Depth, t.CeilingMinutes)), e.Measured.Room())
		for _, it := range run.Items {
			begun := time.Now()
			ok := e.answer(w, store.Piece{Ref: ref, ID: it.ID}, left, left >= all)
			took := time.Since(begun)
			left -= took
			e.mu.Lock()
			u := e.used[ref]
			if !u.slot.Equal(run.Slot) {
				u = used{slot: run.Slot}
			}
			u.worth += e.Measured.Worth(w.plan.Model, took)
			e.used[ref] = u
			e.mu.Unlock()
			if !ok {
				return
			}
			if left <= 0 {
				break
			}
		}
		if left <= 0 && t.Prompt != "" {
			// A prompt has no other slot. If it was not answered in this one it
			// never will be, and the operator paid for the try.
			p := store.Piece{Ref: ref, ID: store.SlotID(run.Slot)}
			if e.save(context.WithoutCancel(w.ctx), p, store.Answer{AnsweredAt: time.Now(), Failed: failed}) != nil {
				return
			}
		}
		// What is left of its work waits for its next slot. If this is not
		// written the slot comes again, with nothing or with that.
		if (run.Last || left <= 0) && e.finish(w.ctx, ref, run.Slot) != nil {
			return
		}
	}
}

// answer does one piece of work within a budget, and reports whether the
// window goes on. whole says that the budget is all the task may use in a
// slot, so that what does not fit now, with the model to itself, never will.
func (e *Engine) answer(w *window, p store.Piece, budget time.Duration, whole bool) bool {
	messages, ok := w.inputs[p]
	if ok {
		delete(w.inputs, p)
	} else {
		var err error
		if messages, err = e.input(w.ctx, p); err != nil {
			return errors.Is(err, errSkip)
		}
	}
	end := time.Now().Add(budget)
	for {
		e.mu.Lock()
		waits := e.waits(p)
		n := e.c.Starts[p] + 1
		depth := e.c.Tasks[p.Ref].Depth
		joined, alone := w.joined, w.talking == 0
		e.mu.Unlock()
		if !waits {
			return true
		}
		if n > maxStarts {
			return e.save(w.ctx, p, store.Answer{AnsweredAt: time.Now(), Failed: failed}) == nil
		}
		// Before, and not after: if it is this work that brings the gateway or
		// the model down, somebody has to remember.
		if e.note(e.Records.SaveStart(w.ctx, p, n)) != nil {
			return false
		}
		e.mu.Lock()
		if e.waits(p) {
			e.c.Starts[p] = n
		}
		e.mu.Unlock()

		a, err := e.ask(w, p.Owner, depth, messages, time.Until(end))
		switch {
		case err == nil:
		case w.ctx.Err() != nil:
			return false
		case errors.Is(err, backend.ErrTooLarge):
			a = store.Answer{Failed: tooLarge}
		case errors.Is(err, backend.ErrUnfinished):
			a = store.Answer{Failed: failed}
		case errors.Is(err, context.DeadlineExceeded):
			e.mu.Lock()
			alone = alone && w.joined == joined
			e.mu.Unlock()
			if !whole || n > 1 || !alone {
				return true // it waits for a slot it has to itself
			}
			a = store.Answer{Failed: tooLarge}
		default:
			// It broke off, and the same may work now.
			if w.broke++; w.broke >= maxBroken {
				return false
			}
			select {
			case <-w.ctx.Done():
				return false
			case <-time.After(busy):
			}
			if !time.Now().Before(end) {
				return true
			}
			continue
		}
		w.broke, w.fine = 0, w.fine || a.Failed == ""
		a.AnsweredAt = time.Now()
		return e.save(context.WithoutCancel(w.ctx), p, a) == nil
	}
}

// Codes an answer can have failed with, as ../docs/wire.md writes them.
const (
	failed   = "failed"
	tooLarge = "too-large"
)

// ask puts one piece of work to the window's model, and to nothing else.
func (e *Engine) ask(w *window, owner string, depth backend.Depth, messages []backend.Message, budget time.Duration) (store.Answer, error) {
	ctx, cancel := context.WithTimeout(w.ctx, budget)
	defer cancel()
	var said strings.Builder
	served, err := e.Router.Answer(ctx, backend.Private, depth, backend.Request{Owner: owner, Messages: messages},
		func(b backend.Backend) error {
			if b.Name() != w.plan.Model {
				return ErrAsleep
			}
			return nil
		},
		func(piece string) error {
			if said.Len()+len(piece) > maxAnswer {
				return backend.ErrTooLarge
			}
			said.WriteString(piece)
			return nil
		})
	if err != nil {
		if ctx.Err() != nil {
			return store.Answer{}, ctx.Err()
		}
		return store.Answer{}, err
	}
	return store.Answer{Content: said.String(), Served: served.Privacy, Depth: served.Depth,
		InputTokens: served.Usage.InputTokens, OutputTokens: served.Usage.OutputTokens}, nil
}
