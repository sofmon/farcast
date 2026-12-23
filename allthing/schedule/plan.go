package schedule

import (
	"cmp"
	"math"
	"slices"
	"time"

	"github.com/sofmon/farcast/allthing/backend"
	"github.com/sofmon/farcast/allthing/catalog"
	"github.com/sofmon/farcast/technocore/pricing"
)

// Measured is what is known about how long things take.
type Measured struct {
	// StartUp is from asking for the model until it can answer. Loading is the
	// part of it that the Pod spends on a machine, which is billed.
	StartUp time.Duration
	Loading time.Duration
	// StartDeadline is when a start is given up.
	StartDeadline time.Duration
	// StartCharge is what the kernel adds for each start, for the time it
	// cannot see (pricing.StartCharge).
	StartCharge time.Duration
	// Longest is the longest window the operator accepted. The kernel stops
	// one that outlives it.
	Longest time.Duration
	// Pause is kept between two windows. The kernel looks every half minute,
	// and must see the first one gone, or it would count the two as one.
	Pause time.Duration

	// Speed is how fast each model is, as a factor of the figures below. A
	// model that is not here has 1.
	Speed map[string]float64
	// What a model of speed 1 reads and writes in a second, and how long an
	// answer is taken to be.
	InputTokens  float64
	OutputTokens float64
	AnswerTokens int
}

// Assumed stands until phase 6.2 has measured five starts and two models. None
// of these figures is a measurement. Where one is wrong it should make a
// window look longer and dearer than it is.
var Assumed = Measured{
	StartUp:       8 * time.Minute,
	Loading:       6 * time.Minute,
	StartDeadline: 20 * time.Minute,
	StartCharge:   pricing.StartCharge,
	Longest:       2 * time.Hour,
	Pause:         2 * time.Minute,
	InputTokens:   1000,
	OutputTokens:  25,
	AnswerTokens:  1000,
}

// Takes estimates how long a model of speed 1 needs for a request of so many
// bytes. Three bytes to a token is more tokens than most text has.
func (m Measured) Takes(bytes int) time.Duration {
	seconds := float64(bytes)/3/m.InputTokens + float64(m.AnswerTokens)/m.OutputTokens
	return time.Duration(seconds * float64(time.Second)).Round(time.Second)
}

// Room is how much model time fits into the longest window. A start may take
// until its deadline, and the bound counts from the moment it was asked for.
func (m Measured) Room() time.Duration { return m.Longest - m.StartDeadline }

func (m Measured) speed(model string) float64 {
	if s := m.Speed[model]; s > 0 {
		return s
	}
	return 1
}

// On is how long this model needs for what takes a model of speed 1 so long.
func (m Measured) On(model string, takes time.Duration) time.Duration {
	return time.Duration(float64(takes) / m.speed(model))
}

// Worth is On the other way round: how long a model of speed 1 would have
// needed for what took this one so long.
func (m Measured) Worth(model string, took time.Duration) time.Duration {
	return time.Duration(float64(took) * m.speed(model))
}

// Ceiling is the model time a task may use in one slot, at speed 1, when the
// operator gave it so many minutes. They are minutes of the slowest model that
// may answer it on its GPU, so that what was promised to cost no more does
// not, whichever of them answers. It is zero for a depth no model serves.
func (m Measured) Ceiling(c catalog.Catalog, depth backend.Depth, minutes int) time.Duration {
	own, ok := c.For(depth)
	if !ok {
		return 0
	}
	slowest := m.speed(own.Name)
	for _, other := range c.Models {
		if other.Class == own.Class && other.GPUs == own.GPUs && c.Depth(other.Name).Serves(depth) {
			slowest = min(slowest, m.speed(other.Name))
		}
	}
	return time.Duration(float64(minutes) * float64(time.Minute) * slowest)
}

// Item is one piece of waiting work.
type Item struct {
	ID string
	// Takes is how long a model of speed 1 is estimated to need.
	Takes time.Duration
}

// Due is a task's waiting work at one slot.
type Due struct {
	Owner, Task string
	Slot        time.Time
	Deadline    time.Time // Slot and the task's slack: the latest start
	Depth       backend.Depth
	Items       []Item // the oldest first
	// Ceiling is the most model time the task may still use in this slot, at
	// speed 1 (Measured.Ceiling).
	Ceiling time.Duration
	// Newest says that only the task's newest slot is worth doing: one that is
	// still waiting when the next comes is dropped. A prompt that repeats is
	// like that, and what applications submit is not.
	Newest bool
}

// Run is the part of a Due that one window does.
type Run struct {
	Owner, Task string
	Slot        time.Time
	Deadline    time.Time
	Items       []Item
	// Budget is how long this window's model may work on them, however long
	// they were estimated to take.
	Budget time.Duration
	// Last says that nothing of the task's is left for this slot. What it has
	// beyond its ceiling waits for the next one. Without it the window had no
	// room for the rest, which keeps its deadline.
	Last bool
}

// Window is one model, up once, for the work of one or more tasks.
type Window struct {
	Open  time.Time
	Model string
	Runs  []Run // in the order they are done
	// Work is the model time it plans, and Length the time from Open until
	// that is done if the start takes as long as was measured.
	Work   time.Duration
	Length time.Duration
	// Bound is when it must close at the latest, counted from Open: a start may
	// take until its deadline, and after that each task has its budget. It is
	// never more than the longest window.
	Bound time.Duration
	// USD is what the kernel will count for it if the work takes as long as
	// was estimated, and MostUSD if every task uses its budget.
	USD, MostUSD float64
	// Late says that some of its work starts after its deadline.
	Late bool
}

// Plan groups waiting work into windows. The same input gives the same
// windows, in the order they open, and no two overlap. Work never lands in a
// window shallower than it asked for. Work whose depth no model serves is left
// out: there is nothing to plan for it.
//
// The rules are in ../README.md, "The planner", by number.
func Plan(now time.Time, due []Due, c catalog.Catalog, m Measured) []Window {
	p := planner{c: c, m: m, now: now}
	for _, d := range due {
		if w, ok := p.prepare(d); ok {
			p.waiting = append(p.waiting, w)
		}
	}
	slices.SortStableFunc(p.waiting, bySlot)
	for p.step() {
	}
	return p.windows
}

type planner struct {
	c   catalog.Catalog
	m   Measured
	now time.Time

	// waiting is what no slot has been reached for, by slot, and ready what
	// can join a window now. Work moves from one to the other once.
	waiting []*waiting
	ready   []*waiting

	windows []Window
	// free is when the GPU is free after the last window, and before when it
	// was free before that one.
	free, before time.Time
}

// waiting is a Due on its way into a window.
type waiting struct {
	Due
	own   catalog.Model // the model it would be answered by on its own
	depth backend.Depth // that model's
	takes time.Duration // of all its items, at speed 1
}

func bySlot(a, b *waiting) int { return cmp.Or(a.Slot.Compare(b.Slot), byDeadline(a, b)) }

func byDeadline(a, b *waiting) int {
	return cmp.Or(a.Deadline.Compare(b.Deadline), a.Slot.Compare(b.Slot),
		cmp.Compare(a.Owner, b.Owner), cmp.Compare(a.Task, b.Task))
}

// prepare holds a Due to its ceiling (rule 5).
func (p *planner) prepare(d Due) (*waiting, bool) {
	own, ok := p.c.For(d.Depth)
	if !ok || len(d.Items) == 0 {
		return nil, false
	}
	w := &waiting{Due: d, own: own, depth: p.c.Depth(own.Name)}
	n := 0
	for _, it := range d.Items {
		// The first is always taken. Submit refuses one that is over the
		// ceiling by itself, and if the ceiling was lowered since, the work
		// must still end, and not wait at the head of the queue for ever.
		if n > 0 && w.takes+it.Takes > d.Ceiling {
			break
		}
		w.takes += it.Takes
		n++
	}
	w.Items = slices.Clone(d.Items[:n])
	return w, true
}

// step plans one window and reports whether there was one to plan.
func (p *planner) step() bool {
	first := p.first()
	if first == nil {
		return false
	}
	open := p.opens(first)
	for len(p.waiting) > 0 && !p.waiting[0].Slot.After(open) {
		w := p.waiting[0]
		p.waiting = p.waiting[1:]
		if w.Newest {
			p.ready = slices.DeleteFunc(p.ready, func(old *waiting) bool {
				return old.Newest && old.Task == w.Task && old.Owner == w.Owner
			})
		}
		p.ready = append(p.ready, w)
	}
	if !slices.Contains(p.ready, first) {
		return true // its next slot came before a window could open
	}
	model, aboard := p.choose(first, open)
	p.window(open, model, aboard)
	return true
}

// first is the work with the earliest deadline (rule 1).
func (p *planner) first() *waiting {
	var first *waiting
	for _, w := range p.ready {
		if first == nil || byDeadline(w, first) < 0 {
			first = w
		}
	}
	for _, w := range p.waiting {
		// Sorted by slot, and a deadline is never before its slot.
		if first != nil && w.Slot.After(first.Deadline) {
			break
		}
		if first == nil || byDeadline(w, first) < 0 {
			first = w
		}
	}
	return first
}

// opens is when the window for this work opens: as late as is safe, but never
// before its slot (rule 1). If the window before it would still be open, that
// one opens earlier by the overlap, though not before the slot of any of its
// own work, and if that is not enough this one starts late (rule 7).
func (p *planner) opens(first *waiting) time.Time {
	want := latest(first.Deadline.Add(-p.m.StartUp), first.Slot, p.now)
	if overlap := p.free.Sub(want); len(p.windows) > 0 && overlap > 0 {
		last := &p.windows[len(p.windows)-1]
		earliest := latest(p.now, p.before)
		for _, r := range last.Runs {
			earliest = latest(earliest, r.Slot)
		}
		if shift := min(overlap, last.Open.Sub(earliest)); shift > 0 {
			last.Open = last.Open.Add(-shift)
			last.Late = p.late(*last)
			p.free = p.free.Add(-shift)
		}
	}
	return latest(want, p.free)
}

// choose picks the model and who comes along (rules 2 to 4).
//
// The deepest work that has come due names the model, unless answering the
// first work with it would cost more than a window of its own, or would leave
// no room for the deeper work. Then the deeper work waits for its own.
//
// They come back in the order they are let aboard: the first, then the work
// the model is up for, then what rides. So a window always does some of the
// work that pays for its start.
func (p *planner) choose(first *waiting, open time.Time) (catalog.Model, []*waiting) {
	model, depth := first.own, first.depth
	for _, w := range p.ready {
		if w.own.GPUMemGiB <= first.own.GPUMemGiB && w.depth.Rank() > depth.Rank() && p.cheaper(first, w.own) &&
			p.m.On(w.own.Name, first.takes+w.Items[0].Takes) <= p.m.Room() {
			model, depth = w.own, w.depth
		}
	}
	aboard := []*waiting{first}
	var shallower []*waiting
	slices.SortFunc(p.ready, byDeadline)
	for _, w := range p.ready {
		switch {
		case w == first:
		case w.own.Name == model.Name:
			aboard = append(aboard, w)
		case depth.Serves(w.Depth) && w.own.GPUMemGiB <= model.GPUMemGiB:
			shallower = append(shallower, w)
		}
	}
	work := time.Duration(0)
	for _, w := range aboard {
		work += p.m.On(model.Name, w.takes)
	}
	for _, w := range shallower {
		// The soonest it could be answered in a window of its own.
		alone := open.Add(p.m.StartUp + work + p.m.Pause + p.m.StartUp)
		if p.cheaper(w, model) || alone.After(w.Deadline) {
			aboard = append(aboard, w)
			work += p.m.On(model.Name, w.takes)
		}
	}
	return model, aboard
}

// cheaper reports whether riding with this model costs less than a window of
// the work's own.
func (p *planner) cheaper(w *waiting, model catalog.Model) bool {
	ride := model.HourlyUSD() * p.m.On(model.Name, w.takes).Hours()
	alone := w.own.HourlyUSD() * (p.m.StartCharge + p.m.Loading + p.m.On(w.own.Name, w.takes)).Hours()
	return ride < alone
}

// window fills one window, item by item, and leaves what does not fit for the
// next (rule 6).
func (p *planner) window(open time.Time, model catalog.Model, aboard []*waiting) {
	w := Window{Open: open, Model: model.Name}
	room := p.m.Room()
	for _, d := range aboard {
		n, work := 0, time.Duration(0)
		for _, it := range d.Items {
			t := p.m.On(model.Name, it.Takes)
			// As in prepare: a window that took nothing would be planned
			// again and again.
			if w.Work+work+t > room && len(w.Runs)+n > 0 {
				break
			}
			work += t
			d.takes -= it.Takes
			n++
		}
		if n == 0 {
			continue
		}
		run := Run{Owner: d.Owner, Task: d.Task, Slot: d.Slot, Deadline: d.Deadline, Items: d.Items[:n:n],
			Budget: min(p.m.On(model.Name, d.Ceiling), room), Last: n == len(d.Items)}
		d.Items = d.Items[n:]
		d.Ceiling -= p.m.Worth(model.Name, work)
		w.Runs = append(w.Runs, run)
		w.Work += work
	}
	slices.SortStableFunc(w.Runs, func(a, b Run) int {
		return cmp.Or(a.Deadline.Compare(b.Deadline), a.Slot.Compare(b.Slot), cmp.Compare(a.Owner, b.Owner), cmp.Compare(a.Task, b.Task))
	})
	p.ready = slices.DeleteFunc(p.ready, func(d *waiting) bool { return len(d.Items) == 0 })
	most := time.Duration(0)
	for _, r := range w.Runs {
		most += max(r.Budget, 0)
	}
	most = max(min(most, room), w.Work)
	w.Length = p.m.StartUp + w.Work
	w.Bound = min(p.m.StartDeadline+most, p.m.Longest)
	w.USD, w.MostUSD = p.m.Cost(model, w.Work), p.m.Cost(model, most)
	w.Late = p.late(w)
	p.windows = append(p.windows, w)
	p.before, p.free = p.free, open.Add(w.Length+p.m.Pause)
}

func (p *planner) late(w Window) bool {
	for _, r := range w.Runs {
		if w.Open.Add(p.m.StartUp).After(r.Deadline) {
			return true
		}
	}
	return false
}

// Cost is what the kernel counts for a window with so much work: the charge
// for its start, the loading, and the work, each at the whole machine's rate.
func (m Measured) Cost(model catalog.Model, work time.Duration) float64 {
	return model.HourlyUSD() * (m.StartCharge + m.Loading + work).Hours()
}

func latest(times ...time.Time) time.Time {
	var out time.Time
	for _, t := range times {
		if t.After(out) {
			out = t
		}
	}
	return out
}

// Task is a task as the month's figure needs it: when it runs and the most it
// may use.
type Task struct {
	Owner, Task string
	Depth       backend.Depth
	Rhythm      Rhythm
	// CeilingMinutes is as the operator gave it.
	CeilingMinutes int
}

// Forecast is what a set of tasks costs if each uses all it may in every slot.
type Forecast struct {
	// MonthUSD is an average month, and DayUSD the dearest single day (UTC).
	MonthUSD float64
	DayUSD   float64
	// Windows is how many open in an average month.
	Windows float64
}

// forecastMonths is how many whole months a forecast plans, so that a week and
// a month both come out at their true weight.
const forecastMonths = 3

// Predict plans the three whole months after now, with every task at its
// ceiling, and averages them. An always-on task is not planned here: it has no
// slots. If the tasks ask for more than one GPU can do, slots are dropped, and
// the figure is that of a GPU that is always up.
func Predict(now time.Time, tasks []Task, c catalog.Catalog, m Measured) Forecast {
	y, month, _ := now.UTC().Date()
	from := time.Date(y, month+1, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(y, month+1+forecastMonths, 1, 0, 0, 0, 0, time.UTC)
	var due []Due
	for _, t := range tasks {
		ceiling := m.Ceiling(c, t.Depth, t.CeilingMinutes)
		full := []Item{{Takes: ceiling}}
		for slot := t.Rhythm.Next(from.Add(-time.Second)); !slot.IsZero() && slot.Before(to); slot = t.Rhythm.Next(slot) {
			due = append(due, Due{Owner: t.Owner, Task: t.Task, Slot: slot, Deadline: slot.Add(t.Rhythm.Within()),
				Depth: t.Depth, Items: full, Ceiling: ceiling, Newest: true})
		}
	}
	var f Forecast
	var day time.Time
	var today float64
	for _, w := range Plan(from, due, c, m) {
		if d := w.Open.UTC().Truncate(24 * time.Hour); !d.Equal(day) {
			day, today = d, 0
		}
		today += w.USD
		f.DayUSD = math.Max(f.DayUSD, today)
		f.MonthUSD += w.USD / forecastMonths
		f.Windows += 1.0 / forecastMonths
	}
	return f
}
