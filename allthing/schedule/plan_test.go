package schedule

import (
	"fmt"
	"math"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/sofmon/farcast/allthing/backend"
	"github.com/sofmon/farcast/allthing/catalog"
	"github.com/sofmon/farcast/technocore/pricing"
)

// Three made-up models: two on one L4, and one on a GPU that costs about six
// times as much, as ADR 0025's candidates are.
var (
	small  = catalog.Model{Name: "small", Class: pricing.ClassL4, GPUs: 1, GPUMemGiB: 24, CPUMilli: 3500, MemMiB: 12 << 10}
	medium = catalog.Model{Name: "medium", Class: pricing.ClassL4, GPUs: 1, GPUMemGiB: 24, CPUMilli: 3500, MemMiB: 12 << 10}
	large  = catalog.Model{Name: "large", Class: "nobody-priced-this", GPUs: 1, GPUMemGiB: 96, CPUMilli: 3500, MemMiB: 12 << 10}

	three = catalog.Catalog{Models: []catalog.Model{small, medium, large},
		Depths: map[backend.Depth]string{backend.Casual: "small", backend.Focused: "medium", backend.Deep: "large"}}
	two = catalog.Catalog{Models: []catalog.Model{small, medium},
		Depths: map[backend.Depth]string{backend.Casual: "small", backend.Focused: "medium"}}
)

var noon = time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)

// due is work of so many one-minute items at a slot given in minutes from noon.
func due(task string, depth backend.Depth, slot, within, minutes int) Due {
	at := noon.Add(time.Duration(slot) * time.Minute)
	d := Due{Owner: "operator", Task: task, Slot: at, Deadline: at.Add(time.Duration(within) * time.Minute), Depth: depth, Ceiling: 3 * time.Hour}
	for i := range minutes {
		d.Items = append(d.Items, Item{ID: fmt.Sprintf("%s-%d", task, i), Takes: time.Minute})
	}
	return d
}

func opensAt(w Window) int { return int(w.Open.Sub(noon) / time.Minute) }

func names(w Window) []string {
	var out []string
	for _, r := range w.Runs {
		out = append(out, r.Task)
	}
	return out
}

func check(t *testing.T, what string, got Window, open int, model string, late bool, tasks ...string) {
	t.Helper()
	if opensAt(got) != open || got.Model != model || got.Late != late || !slices.Equal(names(got), tasks) {
		t.Errorf("%s: opens at %d with %s for %v (late %v); want %d, %s, %v (%v)",
			what, opensAt(got), got.Model, names(got), got.Late, open, model, tasks, late)
	}
}

// Rules 1 to 3: as late as is safe, everything that has come due, one model.
func TestAWindowWaitsAndGathers(t *testing.T) {
	ws := Plan(noon, []Due{
		due("a", backend.Casual, 0, 180, 5),
		due("b", backend.Casual, 60, 400, 5),
		due("later", backend.Casual, 173, 400, 5), // comes due a minute after the window opens
	}, two, Assumed)
	if len(ws) != 2 {
		t.Fatalf("%d windows, want 2: %+v", len(ws), ws)
	}
	check(t, "first", ws[0], 172, "small", false, "a", "b")
	check(t, "second", ws[1], 573-8, "small", false, "later")

	// Focused work names the model, and the casual rides.
	ws = Plan(noon, []Due{due("c", backend.Casual, 0, 180, 5), due("f", backend.Focused, 60, 400, 5)}, two, Assumed)
	if len(ws) != 1 {
		t.Fatalf("%d windows, want 1", len(ws))
	}
	check(t, "mixed", ws[0], 172, "medium", false, "c", "f")
}

// A window is not opened before its work is due, however little slack there is.
func TestAWindowNeverOpensBeforeTheSlot(t *testing.T) {
	d := due("tight", backend.Casual, 30, 15, 1)
	d.Deadline = d.Slot.Add(5 * time.Minute) // less than a start takes
	ws := Plan(noon, []Due{d}, two, Assumed)
	check(t, "tight", ws[0], 30, "small", true, "tight")
}

// Rule 2 and 4 across GPUs: deep work does not pull casual work's window onto
// its GPU, waits for its own, and takes casual work along only when that is
// cheaper than a window of its own.
func TestABiggerGPUIsNotOpenedForSmallWork(t *testing.T) {
	ws := Plan(noon, []Due{due("c", backend.Casual, 0, 60, 1), due("d", backend.Deep, 0, 300, 5)}, three, Assumed)
	if len(ws) != 2 {
		t.Fatalf("%d windows, want 2", len(ws))
	}
	check(t, "casual", ws[0], 52, "small", false, "c")
	check(t, "deep", ws[1], 292, "large", false, "d")

	// With the deep deadline first, a minute of casual work rides and thirty
	// do not.
	ws = Plan(noon, []Due{due("d", backend.Deep, 0, 60, 5), due("quick", backend.Casual, 0, 300, 1), due("long", backend.Casual, 0, 300, 30)}, three, Assumed)
	if len(ws) != 2 {
		t.Fatalf("%d windows, want 2", len(ws))
	}
	check(t, "deep", ws[0], 52, "large", false, "d", "quick")
	check(t, "long", ws[1], 292, "small", false, "long")

	// Unless waiting for its own would make it late.
	ws = Plan(noon, []Due{due("d", backend.Deep, 0, 60, 5), due("long", backend.Casual, 0, 70, 30)}, three, Assumed)
	if len(ws) != 1 {
		t.Fatalf("%d windows, want 1", len(ws))
	}
	check(t, "deadline", ws[0], 52, "large", false, "d", "long")
}

// Never the reverse, and nothing for a depth without a model.
func TestDeepWorkIsNeverAnsweredByAShallowerModel(t *testing.T) {
	if ws := Plan(noon, []Due{due("d", backend.Deep, 0, 60, 5)}, two, Assumed); len(ws) != 0 {
		t.Errorf("deep work was planned without a deep model: %+v", ws)
	}
	// Work of a depth with no model of its own goes to the next deeper one.
	only := catalog.Catalog{Models: []catalog.Model{medium}, Depths: map[backend.Depth]string{backend.Focused: "medium"}}
	ws := Plan(noon, []Due{due("c", backend.Casual, 0, 60, 5)}, only, Assumed)
	check(t, "casual", ws[0], 52, "medium", false, "c")
}

// Rule 5, with a model that is half as fast on the same GPU: the ceiling is in
// its minutes, so a fast window does no more than a slow one could.
func TestTheCeilingIsCountedAtTheSlowestModel(t *testing.T) {
	m := Assumed
	m.Speed = map[string]float64{"medium": 0.5}
	d := due("c", backend.Casual, 0, 60, 60)
	d.Ceiling = m.Ceiling(two, backend.Casual, 10)
	ws := Plan(noon, []Due{d}, two, m)
	if len(ws) != 1 || len(ws[0].Runs[0].Items) != 5 || ws[0].Runs[0].Items[0].ID != "c-0" {
		t.Fatalf("planned %d items in %d windows, want the 5 oldest in one", len(ws[0].Runs[0].Items), len(ws))
	}
	if ws[0].Work != 5*time.Minute || ws[0].Runs[0].Budget != 5*time.Minute {
		t.Errorf("work %s, budget %s on the fast model", ws[0].Work, ws[0].Runs[0].Budget)
	}
	ws = Plan(noon, []Due{d, due("f", backend.Focused, 0, 60, 1)}, two, m)
	if !ws[0].Runs[0].Last {
		t.Error("a task that used its ceiling has not finished its slot")
	}
	if ws[0].Model != "medium" || ws[0].Runs[0].Budget != 10*time.Minute || ws[0].Work != 12*time.Minute {
		t.Errorf("on the slow model: %s, budget %s, work %s", ws[0].Model, ws[0].Runs[0].Budget, ws[0].Work)
	}
	// Lowered under its oldest item, it still lets the work end.
	d.Ceiling = time.Second
	if ws := Plan(noon, []Due{d}, two, m); len(ws) != 1 || len(ws[0].Runs[0].Items) != 1 {
		t.Error("work over its ceiling waits for ever")
	}
}

// Rule 6: what does not fit the longest window opens the next one.
func TestAWindowIsNeverLongerThanTheLongest(t *testing.T) {
	ws := Plan(noon, []Due{due("big", backend.Casual, 0, 60, 170), due("small", backend.Casual, 0, 300, 10)}, two, Assumed)
	if len(ws) != 2 {
		t.Fatalf("%d windows, want 2", len(ws))
	}
	// 100 minutes fit: two hours, less the twenty a start may take.
	if ws[0].Work != 100*time.Minute || ws[0].Bound != 2*time.Hour || ws[1].Work != 80*time.Minute {
		t.Errorf("work %s and %s, bound %s", ws[0].Work, ws[1].Work, ws[0].Bound)
	}
	if ws[0].Runs[0].Last || !ws[1].Runs[0].Last {
		t.Error("the slot is finished by its second window and not by its first")
	}
	if ws[1].Runs[0].Items[0].ID != "big-100" || !ws[1].Late {
		t.Errorf("the second window starts with %s, late %v", ws[1].Runs[0].Items[0].ID, ws[1].Late)
	}
}

// Rule 7: two windows that would overlap. The first opens earlier, but not
// before its own work is due, and what is left makes the second late.
func TestOverlappingWindowsMoveApart(t *testing.T) {
	deep, casual := due("d", backend.Deep, 0, 60, 30), due("c", backend.Casual, 53, 40, 30)
	ws := Plan(noon, []Due{deep, casual}, three, Assumed)
	if len(ws) != 2 {
		t.Fatalf("%d windows, want 2", len(ws))
	}
	// The casual one wants 85. The deep one would run 52..90 and a pause.
	check(t, "first", ws[0], 45, "large", false, "d")
	check(t, "second", ws[1], 85, "small", false, "c")

	deep.Slot = noon.Add(50 * time.Minute)
	ws = Plan(noon, []Due{deep, casual}, three, Assumed)
	check(t, "first, held by its slot", ws[0], 50, "large", false, "d")
	check(t, "second", ws[1], 90, "small", true, "c")
}

// The prices of ADR 0025's table, which counts eight minutes for a start and
// five of work.
func TestTheADRsPrices(t *testing.T) {
	m := Assumed
	m.Loading = 0
	for every, want := range map[string]float64{"1h": 128, "6h": 21, "12h": 11, "day": 5} {
		f := Predict(noon, []Task{{Owner: "operator", Task: "t", Depth: backend.Casual, Rhythm: rhythm(t, every, "", "", "UTC"), CeilingMinutes: 5}}, two, m)
		if math.Abs(f.MonthUSD-want) > want*0.03+0.3 {
			t.Errorf("every %s: $%.2f a month; the ADR says $%.0f", every, f.MonthUSD, want)
		}
		if every == "day" && math.Abs(f.DayUSD*30.4-f.MonthUSD) > 0.3 {
			t.Errorf("a day costs $%.3f and a month $%.2f", f.DayUSD, f.MonthUSD)
		}
	}
	// A task that shares a window adds its minutes and no start.
	day := func(name string) Task {
		return Task{Owner: "operator", Task: name, Depth: backend.Casual, Rhythm: rhythm(t, "day", "", "", "UTC"), CeilingMinutes: 5}
	}
	one, both := Predict(noon, []Task{day("a")}, two, Assumed), Predict(noon, []Task{day("a"), day("b")}, two, Assumed)
	minutes := small.HourlyUSD() * 5 / 60 * 30.4
	if adds := both.MonthUSD - one.MonthUSD; math.Abs(adds-minutes) > 0.1 || both.Windows != one.Windows {
		t.Errorf("sharing adds $%.2f and %.1f windows; want $%.2f and none", adds, both.Windows-one.Windows, minutes)
	}
}

func modelNamed(c catalog.Catalog, name string) catalog.Model {
	return c.Models[slices.IndexFunc(c.Models, func(m catalog.Model) bool { return m.Name == name })]
}

// Months of random schedules on random catalogs. What must hold whatever the
// tasks are.
func TestAnyMonthOfAnySchedules(t *testing.T) {
	rnd := rand.New(rand.NewPCG(6, 1))
	rhythms := [][3]string{{"1h", "", ""}, {"2h", "", "20m"}, {"6h", "", ""}, {"12h", "", "3h"}, {"day", "07:00", ""},
		{"day", "", ""}, {"day", "07:20", "15m"}, {"week", "09:00", "3h"}, {"month", "", ""}}
	catalogs := []catalog.Catalog{two, three,
		{Models: []catalog.Model{medium}, Depths: map[backend.Depth]string{backend.Focused: "medium"}},
		{Models: []catalog.Model{large}, Depths: map[backend.Depth]string{backend.Casual: "large", backend.Deep: "large"}}}
	from := time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC) // the clocks change on the 28th
	runs, late, saved := 0, 0, 0.0
	for round := range 150 {
		c := catalogs[rnd.IntN(len(catalogs))]
		m := Assumed
		m.Speed = map[string]float64{"medium": 0.4 + rnd.Float64(), "large": 0.5 + 2*rnd.Float64()}
		var dues []Due
		for i := range 1 + rnd.IntN(10) {
			spec := rhythms[rnd.IntN(len(rhythms))]
			r := rhythm(t, spec[0], spec[1], spec[2], []string{"UTC", "Europe/Copenhagen", "America/New_York"}[rnd.IntN(3)])
			depth, ceiling := backend.Depths[rnd.IntN(3)], 1+rnd.IntN(12)
			for slot := r.Next(from); slot.Before(from.AddDate(0, 1, 0)); slot = r.Next(slot) {
				d := Due{Owner: "app/shop/web", Task: fmt.Sprintf("t%d", i), Slot: slot, Deadline: slot.Add(r.Within()), Depth: depth, Ceiling: m.Ceiling(c, depth, ceiling)}
				for n := range rnd.IntN(4) {
					d.Items = append(d.Items, Item{ID: fmt.Sprintf("%d-%s-%d", i, slot.Format(time.RFC3339), n), Takes: time.Duration(10+rnd.IntN(300)) * time.Second})
				}
				dues = append(dues, d)
			}
		}
		ws := Plan(from, dues, c, m)
		shuffled := slices.Clone(dues)
		rnd.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
		if again := Plan(from, shuffled, c, m); !reflect.DeepEqual(ws, again) {
			t.Fatalf("round %d: the plan depends on the order it was given its work in", round)
		}

		byID := map[string]Due{}
		for _, d := range dues {
			for _, it := range d.Items {
				byID[it.ID] = d
			}
		}
		done, finished := map[string]bool{}, map[string]bool{}
		free := time.Time{}
		for _, w := range ws {
			up := modelNamed(c, w.Model)
			alone, native := 0.0, false
			if w.Open.Before(free) {
				t.Fatalf("round %d: a window opens at %s, and the one before is up until %s", round, w.Open, free)
			}
			free = w.Open.Add(w.Length + m.Pause)
			if w.Bound > m.Longest || w.Length > w.Bound || len(w.Runs) == 0 {
				t.Fatalf("round %d: length %s, bound %s, %d runs", round, w.Length, w.Bound, len(w.Runs))
			}
			for _, r := range w.Runs {
				runs++
				if w.Late {
					late++
				}
				if w.Open.Before(r.Slot) {
					t.Fatalf("round %d: %s opens before its slot %s", round, w.Open, r.Slot)
				}
				if finished[r.Task+r.Slot.String()] {
					t.Fatalf("round %d: %s has work at a slot that was finished", round, r.Task)
				}
				finished[r.Task+r.Slot.String()] = r.Last
				own, _ := c.For(byID[r.Items[0].ID].Depth)
				takes := time.Duration(0)
				for _, it := range r.Items {
					takes += it.Takes
					d := byID[it.ID]
					if done[it.ID] {
						t.Fatalf("round %d: %s is done twice", round, it.ID)
					}
					done[it.ID] = true
					if d.Task != r.Task || !d.Slot.Equal(r.Slot) || !c.Depth(w.Model).Serves(d.Depth) {
						t.Fatalf("round %d: %s work of %s landed in a %s window as %s", round, d.Depth, d.Task, c.Depth(w.Model), r.Task)
					}
				}
				// Riding is cheaper than its own window, or its own would have
				// been late. The window's work, its start and a pause come first.
				native = native || own.Name == w.Model
				ride, single := up.HourlyUSD()*m.On(w.Model, takes).Hours(), m.Cost(own, m.On(own.Name, takes))
				if own.Name != w.Model && ride > single {
					if !w.Open.Add(w.Length + m.Pause + m.StartUp).After(r.Deadline) {
						t.Fatalf("round %d: %s rides for $%.2f, alone $%.2f, with time to spare", round, r.Task, ride, single)
					}
					single = ride
				}
				alone += single
			}
			if !native {
				t.Fatalf("round %d: a %s window does no work of its own", round, w.Model)
			}
			if w.USD > alone+1e-6 {
				t.Fatalf("round %d: a window costs $%.3f, and its work alone $%.3f", round, w.USD, alone)
			}
			saved += alone - w.USD
		}
		for _, d := range dues {
			if _, ok := c.For(d.Depth); !ok || len(d.Items) == 0 {
				continue
			}
			// The oldest is always done, and never more than the ceiling, at
			// the slowest model on the task's own GPU.
			if !done[d.Items[0].ID] || !finished[d.Task+d.Slot.String()] {
				t.Fatalf("round %d: %s at %s was never done", round, d.Task, d.Slot)
			}
			n, worth := 0, time.Duration(0)
			for _, it := range d.Items {
				if done[it.ID] {
					n++
					worth += it.Takes
				}
			}
			if n > 1 && worth > d.Ceiling {
				t.Fatalf("round %d: %s used %s of a ceiling of %s", round, d.Task, worth, d.Ceiling)
			}
		}
	}
	if runs < 10000 || saved <= 0 {
		t.Fatalf("%d runs, $%.0f saved: the test tested nothing", runs, saved)
	}
	t.Logf("%d runs, %d of them in windows with something late, $%.0f saved", runs, late, saved)
}

// A window does some of the work its model is up for, however much rides.
func TestRidersNeverFillADeeperWindow(t *testing.T) {
	ws := Plan(noon, []Due{due("rides", backend.Casual, 0, 60, 100), due("f", backend.Focused, 0, 300, 5)}, two, Assumed)
	if len(ws) != 2 || ws[0].Model != "small" || ws[1].Model != "medium" {
		t.Fatalf("got %+v", ws)
	}
	// Here casual work opens it and focused work names the model. What rides
	// is due before the focused work, and would fill the window.
	ws = Plan(noon, []Due{due("first", backend.Casual, 0, 60, 5), due("rides", backend.Casual, 0, 61, 95), due("f", backend.Focused, 0, 65, 5)}, two, Assumed)
	if ws[0].Model != "medium" || !slices.Contains(names(ws[0]), "f") {
		t.Fatalf("got %+v", ws)
	}
}

// One task alone is never late, whatever its rhythm.
func TestATaskAloneIsNeverLate(t *testing.T) {
	for _, spec := range [][3]string{{"1h", "", ""}, {"1h", "", "15m"}, {"day", "07:00", ""}, {"week", "", ""}} {
		r := rhythm(t, spec[0], spec[1], spec[2], "Europe/Copenhagen")
		var dues []Due
		for slot := r.Next(noon); slot.Before(noon.AddDate(1, 0, 0)); slot = r.Next(slot) {
			dues = append(dues, Due{Task: "t", Slot: slot, Deadline: slot.Add(r.Within()), Depth: backend.Casual,
				Items: []Item{{Takes: 5 * time.Minute}}, Ceiling: 5 * time.Minute})
		}
		ws := Plan(noon, dues, two, Assumed)
		if len(ws) != len(dues) {
			t.Errorf("every %s: %d windows for %d slots", spec[0], len(ws), len(dues))
		}
		for _, w := range ws {
			if w.Late {
				t.Fatalf("every %s within %q: late at %s", spec[0], spec[2], w.Open)
			}
		}
	}
}

// A prompt that repeats is asked once when a window could open again, and not
// once for every slot that went by.
func TestOnlyTheNewestSlotOfAPrompt(t *testing.T) {
	slots := func(newest bool) (out []Due) {
		for i := range 6 {
			d := due("brief", backend.Casual, 10*i, 0, 5)
			d.Newest = newest
			out = append(out, d)
		}
		return append(out, due("work", backend.Casual, 0, 0, 5))
	}
	runs := func(ws []Window) (n int) {
		for _, w := range ws {
			n += len(w.Runs)
		}
		return n
	}
	at := noon.Add(25 * time.Minute)
	ws := Plan(at, slots(true), two, Assumed)
	if got := runs(ws); got != 4 || !ws[0].Runs[1].Slot.Equal(noon.Add(20*time.Minute)) {
		t.Errorf("%d runs: %+v", got, ws)
	}
	if got := runs(Plan(at, slots(false), two, Assumed)); got != 7 {
		t.Errorf("%d runs of work, which is never dropped", got)
	}
}

// Tasks that ask for more than there is cost a GPU that is always up, and the
// forecast does not take longer and longer.
func TestMoreThanOneGPUCanDo(t *testing.T) {
	var tasks []Task
	for i := range 40 {
		tasks = append(tasks, Task{Owner: "operator", Task: fmt.Sprint(i), Depth: backend.Depths[i%2], CeilingMinutes: 10,
			Rhythm: rhythm(t, "1h", "", "", "UTC")})
	}
	begun := time.Now()
	f := Predict(noon, tasks, two, Assumed)
	always := small.HourlyUSD() * pricing.HoursPerMonth
	if f.MonthUSD < 0.8*always || f.MonthUSD > 1.2*always {
		t.Errorf("$%.0f a month, and a GPU that never stops is $%.0f", f.MonthUSD, always)
	}
	if took := time.Since(begun); took > 10*time.Second {
		t.Errorf("it took %s", took)
	}
}
