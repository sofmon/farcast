package runtime

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/sofmon/farcast/allthing/backend"
	"github.com/sofmon/farcast/allthing/control"
	"github.com/sofmon/farcast/allthing/schedule"
	"github.com/sofmon/farcast/allthing/store"
)

// This file is what the operator can ask, and change.

// Refused is a control call that is not served, with a code of
// ../control and a sentence for the operator.
type Refused struct{ Code, Text string }

func (r *Refused) Error() string { return r.Text }

func refuse(code, format string, a ...any) error {
	return &Refused{Code: code, Text: fmt.Sprintf(format, a...)}
}

// maxAnswers is how many of a task's answers are shown.
const maxAnswers = 10

var label = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)

// holds is every reason that no window may open now.
func (e *Engine) holds(ctx context.Context) []control.Hold {
	m := e.meter(ctx, remembered)
	now := time.Now()
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []control.Hold
	if since, ok := e.c.Holds[holdOperator]; ok {
		out = append(out, control.Hold{Reason: holdOperator, Since: since, Text: "you asked for it; 'farcast ai release " + e.Instance + "' ends it"})
	}
	because := ""
	if e.why != "" {
		because = ": " + e.why
	}
	if since, ok := e.c.Holds[holdRuntime]; ok {
		out = append(out, control.Hold{Reason: holdRuntime, Since: since,
			Text: "two windows in a row failed" + because + ". They stay down until 'farcast ai release " + e.Instance + "'"})
	} else if now.Before(e.rest) {
		out = append(out, control.Hold{Reason: holdRuntime, Since: e.rest.Add(-time.Hour),
			Text: "a window failed" + because + ". The next may open at " + e.rest.UTC().Format("15:04") + " UTC"})
	}
	next := schedule.Window{}
	if ws := e.recently(now); len(ws) > 0 {
		next = ws[0]
	}
	// These two are worked out when somebody asks, so nobody knows since when.
	if missing, why := m.afford(next, now); why != "" {
		out = append(out, control.Hold{Reason: holdCost, Text: why, MissingUSD: missing})
	}
	if word := e.storageWord(); word != control.StorageReady {
		out = append(out, control.Hold{Reason: holdStorage, Text: map[string]string{
			control.StorageSealed:  "storage is sealed",
			control.StorageDamaged: "something AllThing keeps in storage cannot be read",
			control.StorageAway:    "storage does not answer",
		}[word]})
	}
	return out
}

// storageWord is how storage is, as control.State has it. The caller holds mu.
func (e *Engine) storageWord() string {
	switch err := e.ready(); {
	case errors.Is(err, ErrSealed):
		return control.StorageSealed
	case e.damaged:
		return control.StorageDamaged
	case err != nil:
		return control.StorageAway
	}
	return control.StorageReady
}

// State is everything at once.
func (e *Engine) State(ctx context.Context) control.State {
	e.mu.Lock()
	old := e.loaded && time.Since(e.contacted) > remembered
	e.mu.Unlock()
	if old {
		// Not for as long as the caller waits: the kernel is still to be asked,
		// and must not seem silent because storage is.
		probe, cancel := context.WithTimeout(ctx, busy)
		_ = e.note(e.Records.Probe(probe))
		cancel()
	}
	now := time.Now()
	s := control.State{Version: control.Version, At: now.UTC(), Instance: e.Instance, Next: []control.Window{},
		Tasks: e.tasks(now), Holds: e.holds(ctx)}
	if s.Holds == nil {
		s.Holds = []control.Hold{}
	}
	for _, d := range backend.Depths {
		word, _ := e.state(ctx, d)
		m, _ := e.Catalog.For(d)
		s.Depths = append(s.Depths, control.Depth{Depth: d, Model: m.Name, State: word})
	}
	m := e.meter(ctx, remembered)
	s.Money = control.Money{Metered: m.blind == "", Why: m.blind}
	if s.Money.Metered {
		s.Money = control.Money{Metered: true, At: m.At, Level: m.Level, LimitUSD: m.LimitUSD, SpentUSD: m.SpentUSD,
			WindowsUSD: m.WindowsSpentUSD, FreeUSD: m.free(now), PeriodEnd: m.PeriodEnd}
	}
	s.Money.MonthUSD = e.predict(now, nil).MonthUSD

	e.mu.Lock()
	defer e.mu.Unlock()
	s.Loaded, s.Storage = e.loaded, e.storageWord()
	if w := e.window; w != nil {
		shown := show(w.plan)
		shown.Open, shown.Until, shown.Phase = w.opened.UTC(), w.until.UTC(), string(w.phase)
		s.Window = &shown
	}
	for _, w := range e.plan(now) {
		s.Next = append(s.Next, show(w))
	}
	return s
}

func show(w schedule.Window) control.Window {
	out := control.Window{Open: w.Open.UTC(), Model: w.Model, Phase: "planned", Until: w.Open.Add(w.Bound).UTC(), USD: w.USD, Late: w.Late}
	for _, r := range w.Runs {
		if name := r.Owner + "/" + r.Task; !slices.Contains(out.Tasks, name) {
			out.Tasks = append(out.Tasks, name)
		}
	}
	return out
}

// Tasks is every task as it stands.
func (e *Engine) Tasks(context.Context) (control.Tasks, error) {
	e.mu.Lock()
	err := e.ready()
	e.mu.Unlock()
	return control.Tasks{Version: control.Version, Tasks: e.tasks(time.Now())}, err
}

func (e *Engine) tasks(now time.Time) []control.TaskState {
	e.mu.Lock()
	defer e.mu.Unlock()
	last := map[store.Ref]store.Kept{}
	for p, k := range e.c.Answers {
		if k.At.After(last[p.Ref].At) {
			last[p.Ref] = k
		}
	}
	// What waits, and when, is what the planner is told. A slot of the
	// operator's own that has come and was not answered is work that waits,
	// though no object says so.
	next, overdue := map[store.Ref]time.Time{}, map[store.Ref]int{}
	for _, d := range e.dues(now) {
		ref := store.Ref{Owner: d.Owner, Task: d.Task}
		if at, ok := next[ref]; !ok || d.Slot.Before(at) {
			next[ref] = d.Slot
		}
		if e.c.Tasks[ref].Prompt != "" && !d.Slot.After(now) {
			overdue[ref] = 1
		}
	}
	out := []control.TaskState{}
	for ref, t := range e.c.Tasks {
		s := control.TaskState{Owner: ref.Owner, Task: shown(ref, t), Added: t.Added.UTC(), Next: next[ref],
			Last: last[ref].At.UTC(), LastFailed: last[ref].Failed}
		s.Task.Prompt = ""
		if s.Next.IsZero() {
			s.Next = e.rhythms[ref].Next(now)
		}
		s.Next = s.Next.UTC()
		s.Waiting = len(e.c.Work[ref]) + overdue[ref]
		ceiling := e.Measured.Ceiling(e.Catalog, t.Depth, t.CeilingMinutes)
		slots, used := 0, ceiling
		for _, id := range e.c.Work[ref] {
			_, takes, _ := store.ParseID(id)
			if used += takes; slots == 0 || used > ceiling {
				slots, used = slots+1, takes
			}
		}
		s.Behind = max(slots-1, 0)
		out = append(out, s)
	}
	slices.SortFunc(out, func(a, b control.TaskState) int {
		return strings.Compare(a.Owner+"/"+a.Task.Name, b.Owner+"/"+b.Task.Name)
	})
	return out
}

func shown(ref store.Ref, t store.Task) control.Task {
	return control.Task{Name: ref.Task, Depth: t.Depth, Every: t.Every, At: t.At, Within: t.Within, Zone: t.Zone,
		CeilingMinutes: t.CeilingMinutes, Prompt: t.Prompt}
}

// read checks a task the operator wrote, and fills in what it left out.
func read(t control.Task) (control.Task, schedule.Rhythm, error) {
	bad := func(format string, a ...any) (control.Task, schedule.Rhythm, error) {
		return control.Task{}, schedule.Rhythm{}, refuse(codeBadRequest, format, a...)
	}
	if !label.MatchString(t.Name) {
		return bad("a task's name must be lower-case letters, digits and dashes, at most 63")
	}
	if t.Depth.Rank() == 0 {
		return bad("the depth must be casual, focused or deep")
	}
	if strings.TrimSpace(t.Prompt) == "" || !utf8.ValidString(t.Prompt) {
		return bad("the task has no prompt, or one that is not text")
	}
	if t.CeilingMinutes < 1 {
		return bad("the ceiling must be at least a minute")
	}
	r, err := schedule.Parse(t.Every, t.At, t.Within, t.Zone)
	if err != nil {
		return bad("%v", err)
	}
	if r.Always() {
		return control.Task{}, schedule.Rhythm{}, refuse(codeUnsupported, "this version cannot keep a model up all the time")
	}
	t.Within = r.Within().String()
	return t, r, nil
}

// Codes of ../docs/wire.md that a control call can be refused with too.
const (
	codeBadRequest  = "bad-request"
	codeUnsupported = "unsupported"
	codeUnavailable = "unavailable"
)

// predict is what the tasks cost in a month, with one more if it is given.
func (e *Engine) predict(now time.Time, more *schedule.Task) schedule.Forecast {
	e.predicting.Lock()
	defer e.predicting.Unlock()
	month := now.UTC().Month()
	e.mu.Lock()
	change := e.change
	if f := e.forecast; more == nil && f.change == change && f.month == month {
		e.mu.Unlock()
		return f.Forecast
	}
	var all []schedule.Task
	for ref, t := range e.c.Tasks {
		all = append(all, schedule.Task{Owner: ref.Owner, Task: ref.Task, Depth: t.Depth, Rhythm: e.rhythms[ref], CeilingMinutes: t.CeilingMinutes})
	}
	e.mu.Unlock()
	if more != nil {
		return schedule.Predict(now, append(all, *more), e.Catalog, e.Measured)
	}
	e.forecast.Forecast, e.forecast.change, e.forecast.month = schedule.Predict(now, all, e.Catalog, e.Measured), change, month
	return e.forecast.Forecast
}

// Quote says what a task would cost, and whether it would be taken. It changes
// nothing.
func (e *Engine) Quote(ctx context.Context, t control.Task) (control.Quote, error) {
	t, r, err := read(t)
	if err != nil {
		return control.Quote{}, err
	}
	ref := store.Ref{Owner: store.Operator, Task: t.Name}
	e.mu.Lock()
	err = e.ready()
	_, exists := e.c.Tasks[ref]
	mine := 0
	for other := range e.c.Tasks {
		if other.Owner == ref.Owner {
			mine++
		}
	}
	e.mu.Unlock()
	if err != nil {
		return control.Quote{}, err
	}
	now := time.Now()
	q := control.Quote{Version: control.Version, Task: t, First: r.Next(now).UTC()}
	not := func(code, format string, a ...any) (control.Quote, error) {
		q.Refused, q.Text = code, fmt.Sprintf(format, a...)
		return q, nil
	}
	if exists {
		return not(control.CodeExists, "there is a task of this name already; remove it first, or choose another name")
	}
	if mine >= maxTasks {
		return not(codeTooLarge, "there are %d tasks already, and AllThing keeps no more; remove one first", mine)
	}
	model, ok := e.Catalog.For(t.Depth)
	if !ok {
		return not(control.CodeNoModel, "no model serves %s work on this instance", t.Depth)
	}
	q.Model = model.Name
	if room := e.Measured.Room(); time.Duration(t.CeilingMinutes)*time.Minute > room {
		return not(codeTooLarge, "the ceiling must be at most %d minutes, which is what fits into one window", int(room.Minutes()))
	}
	if takes := e.Measured.Takes(len(t.Prompt)); takes > e.Measured.Ceiling(e.Catalog, t.Depth, t.CeilingMinutes) {
		return not(codeTooLarge, "a prompt of this length needs more than the ceiling of %d minutes", t.CeilingMinutes)
	}
	before := e.predict(now, nil)
	after := e.predict(now, &schedule.Task{Owner: ref.Owner, Task: ref.Task, Depth: t.Depth, Rhythm: r, CeilingMinutes: t.CeilingMinutes})
	q.AddsUSD, q.MonthUSD = max(after.MonthUSD-before.MonthUSD, 0), after.MonthUSD
	m := e.meter(ctx, remembered)
	if m.blind != "" {
		return not(control.CodeUnmetered, "%s, so nothing can be said to fit", m.blind)
	}
	q.FreeUSD = m.freeMonth()
	const fits = "Less often, more slack so that it shares a window, a lower ceiling, or a higher limit would help"
	switch {
	case q.MonthUSD > q.FreeUSD:
		return not(control.CodeOverLimit, "the tasks would cost $%.2f a month, and the limit leaves $%.2f for models. %s", q.MonthUSD, max(q.FreeUSD, 0), fits)
	case m.daily() && after.DayUSD > m.freeDay():
		return not(control.CodeOverLimit, "the dearest day would cost $%.2f, and the limit leaves $%.2f a day for models. %s", after.DayUSD, max(m.freeDay(), 0), fits)
	}
	return q, nil
}

const codeTooLarge = tooLarge

// AddTask takes a task, at the price the operator agreed to or a lower one.
func (e *Engine) AddTask(ctx context.Context, add control.AddTask) (control.Quote, error) {
	e.changing.Lock()
	defer e.changing.Unlock()
	q, err := e.Quote(ctx, add.Task)
	if err != nil {
		return control.Quote{}, err
	}
	if q.Refused != "" {
		return control.Quote{}, &Refused{q.Refused, q.Text}
	}
	const cent = 0.01
	if q.AddsUSD > add.AddsUSD+cent || q.MonthUSD > add.MonthUSD+cent {
		return control.Quote{}, refuse(control.CodeDearer,
			"it adds $%.2f to the month now, and the tasks then cost $%.2f together, which is more than you agreed to", q.AddsUSD, q.MonthUSD)
	}
	ref := store.Ref{Owner: store.Operator, Task: q.Task.Name}
	t := store.Task{Depth: q.Task.Depth, Every: q.Task.Every, At: q.Task.At, Within: q.Task.Within, Zone: q.Task.Zone,
		CeilingMinutes: q.Task.CeilingMinutes, Prompt: q.Task.Prompt, Added: time.Now().UTC()}
	r, err := schedule.Parse(t.Every, t.At, t.Within, t.Zone)
	if err != nil {
		return control.Quote{}, refuse(codeBadRequest, "%v", err)
	}
	if err := e.note(e.Records.SaveTask(ctx, ref, t)); err != nil {
		// It may be written all the same, and would then be there, and cost,
		// after the next restart.
		undo, cancel := context.WithTimeout(context.WithoutCancel(ctx), busy)
		defer cancel()
		if e.Records.DeleteTask(undo, ref) != nil {
			return control.Quote{}, refuse(codeUnavailable, "storage broke off while the task was being written, so it may turn up later. "+
				"When storage is back, add it again, or remove it, and that is settled")
		}
		return control.Quote{}, err
	}
	e.mu.Lock()
	e.c.Tasks[ref], e.rhythms[ref] = t, r
	e.change++
	e.recentAt = time.Time{}
	e.mu.Unlock()
	e.again()
	return q, nil
}

// RemoveTask removes one of the operator's tasks. Its answers are gone with it
// for whoever asks, and tidy deletes them: there may be hundreds. One that is
// being written now deletes itself.
func (e *Engine) RemoveTask(ctx context.Context, name string) error {
	e.changing.Lock()
	defer e.changing.Unlock()
	none := refuse(control.CodeNotFound, "there is no task of this name")
	if !label.MatchString(name) {
		return none
	}
	ref := store.Ref{Owner: store.Operator, Task: name}
	e.mu.Lock()
	err := e.ready()
	e.mu.Unlock()
	if err != nil {
		return err
	}
	// Also if nobody here knows it: adding it may have failed halfway.
	if err := e.note(e.Records.DeleteTask(ctx, ref)); err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, ok := e.c.Tasks[ref]; !ok {
		return none
	}
	e.change++
	for p, k := range e.c.Answers {
		if p.Ref == ref {
			e.c.Stale = append(e.c.Stale, store.AnswerKeys(p, k)...)
			e.forget(p)
		}
	}
	for p, n := range e.c.Starts {
		if p.Ref == ref {
			e.c.Stale = append(e.c.Stale, store.WorkKeys(p, n)...)
			e.forget(p)
		}
	}
	for p := range e.unsaved {
		if p.Ref == ref {
			e.forget(p)
		}
	}
	if slot, ok := e.c.Finished[ref]; ok {
		e.c.Stale = append(e.c.Stale, store.SlotKey(ref, slot))
	}
	e.recentAt = time.Time{}
	delete(e.c.Tasks, ref)
	delete(e.rhythms, ref)
	delete(e.c.Work, ref)
	delete(e.c.Finished, ref)
	delete(e.used, ref)
	e.again()
	return nil
}

// Answers is one of the operator's tasks with its newest answers.
func (e *Engine) Answers(ctx context.Context, name string) (control.Answers, error) {
	ref := store.Ref{Owner: store.Operator, Task: name}
	e.mu.Lock()
	err := e.ready()
	t, ok := e.c.Tasks[ref]
	kept := map[string]store.Kept{}
	var ids []string
	for p, k := range e.c.Answers {
		if p.Ref == ref {
			ids, kept[p.ID] = append(ids, p.ID), k
		}
	}
	e.mu.Unlock()
	switch {
	case err != nil:
		return control.Answers{}, err
	case !ok:
		return control.Answers{}, refuse(control.CodeNotFound, "there is no task of this name")
	}
	out := control.Answers{Version: control.Version, Task: shown(ref, t), Answers: []control.Answer{}}
	slices.Sort(ids)
	slices.Reverse(ids)
	size := 0
	for i, id := range ids {
		if len(out.Answers) == maxAnswers || size > maxAnswer {
			out.Older = len(ids) - i
			break
		}
		a, err := e.Records.Answer(ctx, store.Piece{Ref: ref, ID: id}, kept[id])
		if gone := e.note(err); gone != nil {
			return control.Answers{}, gone
		}
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		slot, _ := store.SlotOf(id)
		answer := control.Answer{Slot: slot, AnsweredAt: kept[id].At.UTC(), Depth: a.Depth, Failed: a.Failed, Content: a.Content}
		if err != nil {
			answer.Failed = failed
		}
		size += len(a.Content)
		out.Answers = append(out.Answers, answer)
	}
	return out, nil
}

// Hold keeps windows from opening until Release. One that is open goes on.
func (e *Engine) Hold(ctx context.Context) error {
	e.changing.Lock()
	defer e.changing.Unlock()
	e.mu.Lock()
	err := e.ready()
	_, held := e.c.Holds[holdOperator]
	e.mu.Unlock()
	if err != nil || held {
		return err
	}
	now := time.Now().UTC()
	if err := e.note(e.Records.SaveHold(ctx, holdOperator, now)); err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.c.Holds[holdOperator] = now
	return nil
}

// Release ends the operator's hold, and the rest and the hold after failed
// windows. The others are not the operator's to end: money and storage.
func (e *Engine) Release(ctx context.Context) error {
	e.changing.Lock()
	defer e.changing.Unlock()
	e.mu.Lock()
	err := e.ready()
	e.mu.Unlock()
	if err != nil {
		return err
	}
	keys, err := e.Records.Held(ctx)
	if err := e.note(err); err != nil {
		return err
	}
	e.mu.Lock()
	if w := e.window; w != nil {
		// The note of a window that is open now is not of one that failed.
		own := store.OpenedKey(store.Opened{Model: w.plan.Model, At: w.opened})
		keys = slices.DeleteFunc(keys, func(key string) bool { return key == own })
	}
	e.mu.Unlock()
	_, err = e.Records.Delete(ctx, keys...)
	if err := e.note(err); err != nil {
		return err
	}
	e.mu.Lock()
	clear(e.c.Holds)
	// Exactly those: meanwhile a window may have opened, or ended well.
	e.c.Opened = slices.DeleteFunc(slices.Clone(e.c.Opened), func(o store.Opened) bool {
		return slices.Contains(keys, store.OpenedKey(o))
	})
	e.rest, e.why, e.recentAt = time.Time{}, "", time.Time{}
	e.mu.Unlock()
	e.again()
	return nil
}
