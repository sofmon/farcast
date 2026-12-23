package runtime

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/sofmon/farcast/allthing/schedule"
	"github.com/sofmon/farcast/allthing/store"
)

// note remembers how storage answered, and says it in this package's words.
func (e *Engine) note(err error) error {
	if errors.Is(err, context.Canceled) {
		return ErrUnavailable // whoever asked has left; it says nothing of storage
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if errors.Is(err, context.DeadlineExceeded) {
		// Whoever asked would wait no longer. One slow call must not have
		// everybody refused, so the loop finds out how storage is.
		e.doubt = true
		e.again()
		return ErrUnavailable
	}
	before := e.storage
	switch {
	case err == nil, errors.Is(err, store.ErrNotFound), errors.Is(err, store.ErrDamaged):
		e.storage = nil
	case errors.Is(err, store.ErrSealed):
		e.storage = ErrSealed
	default:
		e.storage = ErrUnavailable
	}
	e.contacted = time.Now()
	if !errors.Is(before, e.storage) {
		if e.storage == nil {
			e.Log.Info("storage answers")
		} else {
			e.Log.Warn("storage is not there", "err", err)
		}
	}
	return e.storage
}

// ready says why nothing can be said about work and tasks now, or nil. The
// caller holds mu.
func (e *Engine) ready() error {
	if e.storage != nil {
		return e.storage
	}
	if !e.loaded {
		return ErrUnavailable
	}
	return nil
}

// reach loads what storage holds, once, and after that brings storage up to
// date with what happened while it was away.
func (e *Engine) reach(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	e.mu.Lock()
	loaded, away := e.loaded, e.storage != nil || e.doubt
	e.doubt = false
	e.mu.Unlock()
	if !loaded {
		if !e.load(ctx) {
			return
		}
	} else if away {
		err := e.Records.Probe(ctx)
		if errors.Is(err, context.DeadlineExceeded) {
			err = errSlow // the loop waits as long as anybody does
		}
		if e.note(err) != nil {
			return
		}
	}
	// If an answer is being written, all of this can wait for the next turn. A
	// window that has to close cannot.
	if !e.saving.TryLock() {
		return
	}
	defer e.saving.Unlock()
	if e.flush(ctx) {
		e.tidy(ctx)
	}
}

var errSlow = errors.New("runtime: it took too long")

func (e *Engine) load(ctx context.Context) bool {
	c, err := e.Records.Load(ctx)
	rhythms := map[store.Ref]schedule.Rhythm{}
	for ref, t := range c.Tasks {
		r, bad := schedule.Parse(t.Every, t.At, t.Within, t.Zone)
		if bad != nil {
			err = store.ErrDamaged
			break
		}
		rhythms[ref] = r
	}
	_ = e.note(err)
	e.mu.Lock()
	defer e.mu.Unlock()
	e.damaged = errors.Is(err, store.ErrDamaged)
	if err != nil {
		// Also if a task was there in the listing and is not now. It may have
		// been removed in that moment, and the next turn lists it no more.
		return false
	}
	e.loaded, e.c, e.rhythms = true, c, rhythms
	if n := len(c.Opened); n > 0 {
		// These failed, or the gateway did not live to close them.
		last := c.Opened[n-1].At
		e.rest = last.Add(time.Hour)
		if n >= maxFailed {
			e.c.Holds[holdRuntime] = last
		}
	}
	e.change++
	e.recentAt = time.Time{}
	for ref, ids := range c.Work {
		for _, id := range ids {
			e.where[address{ref.Owner, id}] = ref
		}
	}
	for p := range c.Answers {
		e.where[address{p.Owner, p.ID}] = p.Ref
	}
	return true
}

// flush writes the answers that were finished while storage was away, and
// reports whether it could. The caller holds saving.
func (e *Engine) flush(ctx context.Context) bool {
	e.mu.Lock()
	waiting := make(map[store.Piece]store.Answer, len(e.unsaved))
	for p, a := range e.unsaved {
		waiting[p] = a
	}
	e.mu.Unlock()
	for p, a := range waiting {
		if e.keep(ctx, p, a) != nil {
			return false
		}
	}
	return true
}

// tidy deletes what has outlived its use, and gives work that can never be
// answered its answer. The caller holds saving, and has written what waited to
// be: such work would look as if it had no answer.
func (e *Engine) tidy(ctx context.Context) {
	now := time.Now()
	type answer struct {
		p store.Piece
		k store.Kept
	}
	var expired []answer
	var hopeless []store.Piece
	e.mu.Lock()
	stale := e.c.Stale[:min(len(e.c.Stale), maxStale)]
	for p, k := range e.c.Answers {
		old := now.Sub(k.At) >= keepAnswer || !k.Collected.IsZero() && now.Sub(k.Collected) >= keepCollected
		// The operator's newest stays until the next: a monthly review is not
		// gone after a week.
		if old && (p.Owner != store.Operator || p.ID < e.newest(p.Ref)) {
			expired = append(expired, answer{p, k})
		}
	}
	for ref, ids := range e.c.Work {
		_, declared := e.c.Tasks[ref]
		for _, id := range ids {
			if p := (store.Piece{Ref: ref, ID: id}); !declared || e.c.Starts[p] >= maxStarts && !e.window.has(ref) {
				hopeless = append(hopeless, p)
			}
		}
	}
	for p, n := range e.c.Starts {
		t := e.c.Tasks[p.Ref]
		if t.Prompt == "" || e.window.has(p.Ref) {
			continue
		}
		// Its window was cut short, and used up what it had for its only slot.
		slot, _ := store.SlotOf(p.ID)
		u := e.used[p.Ref]
		spent := u.slot.Equal(slot) && u.worth >= e.Measured.Ceiling(e.Catalog, t.Depth, t.CeilingMinutes)
		if n >= maxStarts || spent {
			hopeless = append(hopeless, p)
		}
	}
	e.mu.Unlock()

	if len(stale) > 0 {
		left, err := e.Records.Delete(ctx, stale...)
		e.mu.Lock()
		e.c.Stale = slices.Concat(left, e.c.Stale[len(stale):])
		more := len(e.c.Stale) > 0
		e.mu.Unlock()
		if e.note(err) != nil {
			return
		}
		if more {
			e.again()
		}
	}
	for _, a := range expired {
		if e.note(e.Records.DeleteAnswer(ctx, a.p, a.k)) != nil {
			return
		}
		e.mu.Lock()
		e.forget(a.p)
		e.mu.Unlock()
	}
	for _, p := range hopeless {
		if e.keep(ctx, p, store.Answer{AnsweredAt: now, Failed: failed}) != nil {
			return
		}
	}
}

// drop deletes objects that nothing in memory speaks of any more. What it
// cannot delete now, tidy does.
func (e *Engine) drop(ctx context.Context, keys ...string) error {
	if len(keys) == 0 {
		return nil
	}
	left, err := e.Records.Delete(ctx, keys...)
	e.mu.Lock()
	e.c.Stale = append(e.c.Stale, left...)
	e.mu.Unlock()
	return e.note(err)
}

// newest is the ID of the newest answer of an operator's task. The caller
// holds mu.
func (e *Engine) newest(ref store.Ref) string {
	id := ""
	for p := range e.c.Answers {
		if p.Ref == ref && p.ID > id {
			id = p.ID
		}
	}
	return id
}

// forget drops a piece of work and its answer from memory. The caller holds
// mu.
func (e *Engine) forget(p store.Piece) {
	e.recentAt = time.Time{}
	delete(e.c.Answers, p)
	delete(e.c.Starts, p)
	delete(e.unsaved, p)
	delete(e.where, address{p.Owner, p.ID})
	e.c.Work[p.Ref] = without(e.c.Work[p.Ref], p.ID)
}

// without is a copy: a plan may still be reading the slice.
func without(ids []string, id string) []string {
	return slices.DeleteFunc(slices.Clone(ids), func(s string) bool { return s == id })
}

// waits reports whether this piece still wants an answer: it was not
// cancelled, and its task was not removed. The caller holds mu.
func (e *Engine) waits(p store.Piece) bool {
	if _, answered := e.c.Answers[p]; answered {
		return false
	}
	if t := e.c.Tasks[p.Ref]; t.Prompt != "" {
		slot, ok := store.SlotOf(p.ID)
		return ok && slot.After(e.c.Finished[p.Ref]) && slot.After(t.Added)
	}
	return slices.Contains(e.c.Work[p.Ref], p.ID)
}

// save writes an answer. If storage is away it is kept in memory until it is
// back, and the error says so.
func (e *Engine) save(ctx context.Context, p store.Piece, a store.Answer) error {
	e.saving.Lock()
	defer e.saving.Unlock()
	return e.keep(ctx, p, a)
}

// keep is save, for a caller that holds saving.
func (e *Engine) keep(ctx context.Context, p store.Piece, a store.Answer) error {
	ctx, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	e.mu.Lock()
	if !e.waits(p) {
		delete(e.unsaved, p)
		e.mu.Unlock()
		return nil
	}
	starts, own := e.c.Starts[p], e.c.Tasks[p.Ref].Prompt != ""
	e.unsaved[p] = a
	e.mu.Unlock()

	if err := e.note(e.Records.SaveAnswer(ctx, p, starts, a)); err != nil {
		return err
	}
	e.mu.Lock()
	still := e.waits(p)
	if still {
		e.c.Work[p.Ref] = without(e.c.Work[p.Ref], p.ID)
		e.c.Answers[p] = a.Keeps()
		delete(e.c.Starts, p)
	}
	delete(e.unsaved, p)
	e.mu.Unlock()
	if !still { // cancelled while it was being written
		return e.drop(ctx, store.AnswerKeys(p, a.Keeps())...)
	}
	if slot, ok := store.SlotOf(p.ID); own && ok {
		return e.finish(ctx, p.Ref, slot) // its prompt is all the work there is
	}
	return nil
}

// finish notes that a task is done with a slot.
func (e *Engine) finish(ctx context.Context, ref store.Ref, slot time.Time) error {
	e.mu.Lock()
	before := e.c.Finished[ref]
	_, declared := e.c.Tasks[ref]
	e.mu.Unlock()
	if !declared || !slot.After(before) {
		return nil
	}
	if err := e.note(e.Records.SaveFinished(ctx, ref, slot, before)); err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.c.Finished[ref] = slot
	return nil
}
