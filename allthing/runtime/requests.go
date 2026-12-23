package runtime

import (
	"context"
	"errors"
	"time"

	"github.com/sofmon/farcast/allthing/backend"
	"github.com/sofmon/farcast/allthing/router"
	"github.com/sofmon/farcast/allthing/store"
)

// This file is what applications can ask. None of it starts a model.

// Answerable says why a chat with these terms would not be answered now, or
// nil if it would. It is asked before a word of the chat is read.
func (e *Engine) Answerable(ctx context.Context, owner string, privacy backend.Privacy, depth backend.Depth) error {
	reason := error(nil)
	up := e.up(ctx, owner, depth)
	for _, b := range e.Router.Candidates(privacy, depth, owner) {
		err := up(b)
		if err == nil {
			return nil
		}
		if reason == nil {
			reason = err
		}
	}
	if reason == nil {
		return ErrRefused
	}
	return reason
}

// Chat answers now, or says why not. emit is given each piece, and its error
// ends the answer.
func (e *Engine) Chat(ctx context.Context, owner string, privacy backend.Privacy, depth backend.Depth,
	messages []backend.Message, emit func(string) error) (router.Served, error) {
	// It joins the window, so that a model is not put down in the middle of a
	// sentence, and ends with it, so that a sentence does not keep it up.
	asked := ctx
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	e.mu.Lock()
	if w := e.window; w != nil && w.phase == serving {
		w.chats.Add(1)
		w.joined++
		w.talking++
		defer func() {
			e.mu.Lock()
			w.talking--
			e.mu.Unlock()
			w.chats.Done()
		}()
		defer context.AfterFunc(w.ctx, cancel)()
	}
	e.mu.Unlock()
	s, err := e.Router.Answer(ctx, privacy, depth, backend.Request{Owner: owner, Messages: messages}, e.up(ctx, owner, depth), emit)
	if err != nil && ctx.Err() != nil && asked.Err() == nil {
		// The window closed on it. What keeps the models down now is why.
		if why := e.Answerable(asked, owner, privacy, depth); why != nil {
			return s, why
		}
	}
	return s, err
}

// up says why a backend cannot be asked now.
func (e *Engine) up(ctx context.Context, owner string, depth backend.Depth) func(backend.Backend) error {
	return func(b backend.Backend) error {
		word, _ := e.state(ctx, b.Depth())
		e.mu.Lock()
		defer e.mu.Unlock()
		// It may have closed since. And a deeper model that is up does not make
		// this one answer: it is a candidate of its own.
		if word != stateHeld && (e.window == nil || word == stateReady && e.window.plan.Model != b.Name()) {
			word = stateAsleep
		}
		switch word {
		case stateReady:
			return nil
		case stateStarting:
			return &Later{ErrStarting, max(time.Until(e.window.opened.Add(e.Measured.StartUp)), busy)}
		case stateHeld:
			return ErrHeld
		}
		// The time until this owner's own next window, if it has one.
		now := time.Now()
		for _, w := range e.recently(now) {
			for _, r := range w.Runs {
				if r.Owner == owner && e.Catalog.Depth(w.Model).Serves(depth) {
					return &Later{ErrAsleep, w.Open.Add(e.Measured.StartUp).Sub(now)}
				}
			}
		}
		return ErrAsleep
	}
}

// The words for a depth's condition, as ../docs/wire.md writes them.
const (
	stateReady    = "ready"
	stateStarting = "starting"
	stateAsleep   = "asleep"
	stateHeld     = "held"
	stateAbsent   = "absent"
)

// state is what a private chat of this depth would get now, and why if that is
// "held".
func (e *Engine) state(ctx context.Context, depth backend.Depth) (word, hold string) {
	if _, ok := e.Catalog.For(depth); !ok {
		return stateAbsent, ""
	}
	e.mu.Lock()
	if w := e.window; w != nil && e.Catalog.Depth(w.plan.Model).Serves(depth) {
		switch w.phase {
		case starting:
			word = stateStarting
		case serving:
			word = stateReady
		}
	}
	e.mu.Unlock()
	if word != "" {
		return word, ""
	}
	if holds := e.holds(ctx); len(holds) > 0 {
		return stateHeld, holds[0].Reason
	}
	return stateAsleep, ""
}

// Condition is one depth, as an application may know it.
type Condition struct {
	Private string
	Hold    string
	// External is whether a public model would answer now. In this version
	// there is none.
	External bool
}

// Condition says how things are for each depth.
func (e *Engine) Condition(ctx context.Context) map[backend.Depth]Condition {
	out := map[backend.Depth]Condition{}
	for _, d := range backend.Depths {
		word, hold := e.state(ctx, d)
		out[d] = Condition{Private: word, Hold: hold}
	}
	return out
}

// Accepts says why work for a task would not be taken, whatever it is, or nil.
// It is asked before a word of the work is read.
func (e *Engine) Accepts(owner, task string) error {
	_, err := e.declared(store.Ref{Owner: owner, Task: task})
	return err
}

func (e *Engine) declared(ref store.Ref) (store.Task, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.ready(); err != nil {
		return store.Task{}, err
	}
	t, ok := e.c.Tasks[ref]
	if !ok || t.Prompt != "" {
		return store.Task{}, ErrUndeclared
	}
	if _, ok := e.Catalog.For(t.Depth); !ok {
		return store.Task{}, ErrRefused
	}
	return t, nil
}

// Submit takes work for a task of the owner's, and returns its name.
func (e *Engine) Submit(ctx context.Context, owner, task string, messages []backend.Message) (string, error) {
	ref := store.Ref{Owner: owner, Task: task}
	size := 0
	for _, m := range messages {
		size += len(m.Content)
	}
	takes := e.Measured.Takes(size)
	t, err := e.declared(ref)
	if err != nil {
		return "", err
	}
	e.mu.Lock()
	waiting := len(e.c.Work[ref])
	e.mu.Unlock()
	if takes > e.Measured.Ceiling(e.Catalog, t.Depth, t.CeilingMinutes) {
		return "", ErrTooLarge
	}
	if waiting >= maxWaiting {
		return "", ErrFull
	}
	p := store.Piece{Ref: ref, ID: store.NewID(time.Now(), takes)}
	if e.note(e.Records.SaveWork(ctx, p, store.Work{Messages: messages})) != nil {
		// It may be written all the same, and nobody would ever ask for it. It
		// is not "sealed" either, which promises that nothing was accepted.
		e.mu.Lock()
		e.c.Stale = append(e.c.Stale, store.WorkKeys(p, 0)...)
		e.mu.Unlock()
		return "", ErrUnavailable
	}
	e.mu.Lock()
	_, declared := e.c.Tasks[ref]
	if declared {
		// Two that arrive together may be written in the other order.
		ids := append(without(e.c.Work[ref], p.ID), p.ID)
		for i := len(ids) - 1; i > 0 && ids[i] < ids[i-1]; i-- {
			ids[i], ids[i-1] = ids[i-1], ids[i]
		}
		e.c.Work[ref] = ids
		e.where[address{owner, p.ID}] = ref
		e.recentAt = time.Time{}
	}
	e.mu.Unlock()
	if !declared {
		_ = e.drop(ctx, store.WorkKeys(p, 0)...)
		return "", ErrUndeclared
	}
	e.again()
	return p.ID, nil
}

// Result is the answer to work of the owner's.
func (e *Engine) Result(ctx context.Context, owner, id string) (store.Answer, error) {
	e.mu.Lock()
	err := e.ready()
	ref, known := e.where[address{owner, id}]
	p := store.Piece{Ref: ref, ID: id}
	k, answered := e.c.Answers[p]
	e.mu.Unlock()
	switch {
	case err != nil:
		return store.Answer{}, err
	case !known:
		return store.Answer{}, ErrGone
	case !answered:
		return store.Answer{}, e.pending(p)
	}
	a, err := e.Records.Answer(ctx, p, k)
	if gone := e.note(err); gone != nil {
		return store.Answer{}, gone
	}
	switch {
	case errors.Is(err, store.ErrNotFound):
		return store.Answer{}, ErrGone
	case err != nil:
		return store.Answer{}, ErrFailed
	}
	if k.Collected.IsZero() {
		now := time.Now()
		// If it is not written, the answer is only kept for longer.
		if e.note(e.Records.SaveCollected(ctx, p, now)) == nil {
			e.mu.Lock()
			if k, ok := e.c.Answers[p]; ok {
				k.Collected = now
				e.c.Answers[p] = k
			}
			e.mu.Unlock()
		}
	}
	switch a.Failed {
	case "":
		return a, nil
	case tooLarge:
		return store.Answer{}, ErrTooLarge
	}
	return store.Answer{}, ErrFailed
}

// pending says when the window opens that this work is planned for.
func (e *Engine) pending(p store.Piece) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.window.has(p.Ref) {
		return &Later{ErrPending, busy}
	}
	now := time.Now()
	for _, w := range e.recently(now) {
		for _, r := range w.Runs {
			for _, it := range r.Items {
				if it.ID == p.ID && r.Owner == p.Owner {
					return &Later{ErrPending, w.Open.Add(e.Measured.StartUp).Sub(now)}
				}
			}
		}
	}
	return ErrPending
}

// Cancel deletes work and its answer. What is not there is cancelled already.
func (e *Engine) Cancel(ctx context.Context, owner, id string) error {
	e.mu.Lock()
	err := e.ready()
	ref, known := e.where[address{owner, id}]
	p := store.Piece{Ref: ref, ID: id}
	_, answered := e.c.Answers[p]
	starts := e.c.Starts[p]
	e.mu.Unlock()
	if err != nil || !known {
		return err
	}
	// A failure from here on is never "sealed", which promises that nothing was
	// cancelled. And nothing is forgotten before it is deleted, so that asking
	// again finishes it.
	if !answered && e.note(e.Records.DeleteWork(ctx, p, starts)) != nil {
		return ErrUnavailable
	}
	for deleted := (time.Time{}); ; {
		e.mu.Lock()
		k, answered := e.c.Answers[p] // perhaps in the meantime
		if !answered || k.At.Equal(deleted) {
			e.forget(p)
			e.mu.Unlock()
			return nil
		}
		e.mu.Unlock()
		if e.note(e.Records.DeleteAnswer(ctx, p, k)) != nil {
			return ErrUnavailable
		}
		deleted = k.At
	}
}
