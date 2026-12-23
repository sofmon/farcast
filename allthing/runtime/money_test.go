package runtime

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/sofmon/farcast/allthing/schedule"
	"github.com/sofmon/farcast/technocore/cost"
	"github.com/sofmon/farcast/technocore/kernel"
	"github.com/sofmon/farcast/technocore/pricing"
)

// The promise to the applications, held by the kernel's own ledger and its own
// status over a whole month: however many windows are asked for, the limit is
// never reached because of them. The bills are dearer than the model, by the
// cluster's fee and by whatever else, and the kernel corrects itself by them.
// What was spent before the first bill came stays spent: there has to be room
// for the difference, as there is here.
func TestWindowsNeverSpendTheApplicationsMoney(t *testing.T) {
	const window = 1.50
	for name, c := range map[string]struct {
		limit, apps float64 // dollars, and dollars an hour
		billed      float64 // the bill as a multiple of the model, beside the fee
		later       float64 // what more runs from the tenth day on
	}{
		"as modelled":             {150, 0.05, 1, 0},
		"prices 15 % too low":     {200, 0.15, 1.15, 0},
		"prices 30 % too low":     {200, 0.08, 1.3, 0},
		"prices 20 % too low":     {330, 0.25, 1.2, 0},
		"an application is added": {200, 0.05, 1, 0.09},
	} {
		for _, every := range []int{6, 24} {
			l, err := cost.NewLedger(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC))
			if err != nil {
				t.Fatal(err)
			}
			r := &kernel.Reconciler{Ledger: l, Limit: c.limit}
			from, end := l.Period()
			opened, before := 0, 0 // in all, and in the days the bill is for
			for now := from.Add(time.Hour); !now.After(end); now = now.Add(time.Hour) {
				hours := int(now.Sub(from).Hours())
				rate := c.apps
				if hours > 240 {
					rate += c.later
				}
				l.Accrue(now, "apps", rate, time.Hour)
				if hours == 240 { // the bill for the first nine days
					usd := (c.apps*216+float64(before)*window)*c.billed + pricing.ClusterHourlyUSD*216
					if d, err := l.Confirm(cost.Confirmation{Start: from, End: from.AddDate(0, 0, 9), USD: usd}); err != nil || d != nil {
						t.Fatalf("%s: the kernel does not take the bill: %v, %v", name, d, err)
					}
				}
				spent := l.Accrued().Total
				if spent >= c.limit {
					t.Errorf("%s, every %d h: the limit is reached at %s, after %d windows", name, every, now, opened)
					break
				}
				s := r.Status(kernel.Report{At: now, RateHourlyUSD: rate, Assessment: cost.Assessment{Total: spent, Level: cost.LevelOK}}, true)
				if hours%every != 0 {
					continue
				}
				if _, why := judge(s, nil, now).afford(schedule.Window{USD: window}, now); why == "" {
					l.Charge(now, "allthing", window)
					l.NoteWindow(window)
					opened++
					if hours <= 216 {
						before++
					}
				}
			}
			t.Logf("%s, every %d h: %d windows, and $%.2f of $%.0f spent", name, every, opened, l.Accrued().Total, c.limit)
			if opened == 0 {
				t.Errorf("%s, every %d h: no window opened, so this shows nothing", name, every)
			}
		}
	}
}

// What a month leaves is the same in February, and a daily limit is a month of
// days.
func TestWhatAMonthLeaves(t *testing.T) {
	in := func(year int, month time.Month, days int, limit float64) money {
		from := time.Date(year, month, 1, 0, 0, 0, 0, time.UTC)
		s := kernel.Status{Version: kernel.StatusVersion, At: from, IntervalSeconds: 30, Level: "ok", Enforcing: true,
			PeriodStart: from, PeriodEnd: from.AddDate(0, 0, days), LimitUSD: limit, StandingUSD: 0.1}
		return judge(s, nil, from)
	}
	january, february := in(2027, 1, 31, 100), in(2027, 2, 28, 100)
	if january.freeMonth() != february.freeMonth() || january.freeMonth() < 20 || january.freeMonth() > 21 { // 95 - 744 × 0.1
		t.Errorf("January leaves %.2f, February %.2f", january.freeMonth(), february.freeMonth())
	}
	if m := in(2027, 2, 1, 4); !m.daily() || m.freeDay() < 1.39 || m.freeDay() > 1.41 || m.freeMonth() < 42 || m.freeMonth() > 43 {
		t.Errorf("a day leaves %.2f, and a month of them %.2f", m.freeDay(), m.freeMonth())
	}
}

// The word that the limit is reached is enough to close a window, whatever the
// kernel cannot see or may not stop: it is then the only one who can.
func TestTheLimitClosesAWindowAlsoWhenTheKernelCannot(t *testing.T) {
	for name, bend := range map[string]func(*kernel.Status){
		"it does not see everything": func(s *kernel.Status) { s.Incomplete = true },
		"it may stop nothing":        func(s *kernel.Status) { s.Enforcing = false },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.small.Takes = 4 * time.Minute
				w.run()
				defer func() { w.stop() }()
				w.add("canary-brief", "casual", "day", "07:00")
				until(1, 8, 0)
				w.kernel.set(func(m *meter) { m.bend = bend })
				time.Sleep(time.Minute)
				if !w.cluster.anyUp() {
					t.Fatal("blindness alone ends a window")
				}
				w.kernel.set(func(m *meter) {
					m.bend = func(s *kernel.Status) { bend(s); s.Level = cost.LevelReached.String() }
				})
				time.Sleep(idle)
				if w.cluster.anyUp() {
					t.Error("the model is still up")
				}
			})
		})
	}
}
