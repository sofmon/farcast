package kernel

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/concourse/lease"
	"github.com/sofmon/farcast/technocore/cost"
	"github.com/sofmon/farcast/technocore/kube"
	"github.com/sofmon/farcast/technocore/pricing"
	"github.com/sofmon/farcast/technocore/tier"
)

// flood sends all that the leases allow until the site is not open any more, and
// returns the last look.
func (w *world) flood(e *fakeEntrance) Report {
	w.t.Helper()
	for range 2000 {
		rep := w.lookAndStop(tick)
		if rep.Public.State != string(lease.Open) {
			return rep
		}
		if e.use(tenMbps) == 0 && w.stopped() {
			w.t.Fatal("the site is open and serves nothing")
		}
	}
	w.t.Fatal("the site never closed")
	return Report{}
}

func (w *world) entrance() *kube.Deployment { return &w.cluster.depsNS["farcast-system"][0] }
func (w *world) stopped() bool              { return *w.entrance().Spec.Replicas == 0 }

// applyScale brings the fake cluster to where the kernel's stops put it.
func (w *world) applyScale() {
	if slices.Contains(w.cluster.scaled, "farcast-system/"+EntranceName+"=0") {
		zero := 0
		w.entrance().Spec.Replicas = &zero
	}
	w.cluster.scaled = nil
}

// The life of a budget over days and months: a tenth of it a day, all of it in a
// month, and then closed until the operator raises it.
func TestTheLifeOfABudget(t *testing.T) {
	const budget = 0.80
	w := newWorld(t, budget)
	w.clock.Add(time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC).Sub(noon))
	e := w.add("a")

	// Ten days of a flood. Each ends when a tenth is used, and the entrance goes
	// on running.
	for day := 20; day < 30; day++ {
		rep := w.flood(e)
		if day == 29 {
			w.wantState(rep, lease.Closed, StopReasonPublicBudget)
			break
		}
		w.wantState(rep, lease.Resting, "")
		if rep.Public.DayUSD > budget/10 || rep.Public.DayUSD < budget/10*0.99 {
			t.Fatalf("on day %d $%v were used, want a tenth of $%v", day, rep.Public.DayUSD, budget)
		}
		if len(w.cluster.scaled) != 0 {
			t.Fatalf("a site that rests was scaled: %v", w.cluster.scaled)
		}
		w.look(tick)
		if e.left() != 0 {
			t.Fatalf("a resting site may send %d bytes", e.left())
		}
		// One second before midnight it still rests, and at midnight it opens.
		midnight := time.Date(2026, 12, day+1, 0, 0, 0, 0, time.UTC)
		w.wantState(w.look(midnight.Sub(w.clock.Now())-time.Second), lease.Resting, "")
		rep = w.look(time.Second)
		w.wantState(rep, lease.Open, "")
		if rep.Public.DayUSD != 0 || e.left() == 0 {
			t.Fatalf("the new day has $%v spent and %d bytes to send", rep.Public.DayUSD, e.left())
		}
	}
	if got := w.r.public.MonthUSD; got > budget || got < budget*0.99 {
		t.Errorf("$%v of $%v were spent", got, budget)
	}
	if !slices.Contains(w.cluster.scaled, "farcast-system/"+EntranceName+"=0") {
		t.Errorf("the entrance was not stopped: %v", w.cluster.scaled)
	}
	if s := w.r.Stops; len(s) != 1 || s[0].Reason != StopReasonPublicBudget || s[0].Deployment != EntranceName {
		t.Errorf("recorded %+v", s)
	}
	w.applyScale()
	w.remove(e)

	// The month turns. The counters begin again, and the site stays closed.
	since := w.r.public.Since
	rep := w.lookAndStop(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC).Sub(w.clock.Now()))
	w.wantState(rep, lease.Closed, StopReasonPublicBudget)
	if rep.Public.Month != "2027-01" || rep.Public.MonthUSD != 0 || rep.Public.MonthBytes != 0 || !rep.Public.Since.Equal(since) {
		t.Errorf("after the turn of the month: %+v", rep.Public)
	}

	// Only a higher number opens it, whatever else changes in the record.
	w.record.Budget.MonthlyUSDCents *= 10
	w.record.Revision++
	w.wantState(w.lookAndStop(tick), lease.Closed, StopReasonPublicBudget)
	w.record.Budget.Raised++
	w.wantState(w.lookAndStop(tick), lease.Open, "")
	if len(w.cluster.scaled) != 0 {
		t.Errorf("the kernel scaled %v; it never starts anything", w.cluster.scaled)
	}
}

// Which raise opens a closed site.
func TestOnlyARaiseReopens(t *testing.T) {
	for name, tc := range map[string]struct {
		raised int64
		cents  int64 // 0: as it was
		other  float64
		opens  bool
	}{
		"nothing":                     {raised: 5},
		"a lower number":              {raised: 4, cents: 1000},
		"a higher amount alone":       {raised: 5, cents: 1000},
		"a higher number and amount":  {raised: 6, cents: 1000, opens: true},
		"an amount that is all spent": {raised: 6, cents: 40},
		"an instance at 90%":          {raised: 6, cents: 1000, other: 901},
	} {
		w := newWorld(t, 0.80)
		w.record.Budget.Raised = 5
		e := w.add("a")
		w.look(0)
		w.r.public.MonthUSD = 0.80
		w.wantState(w.look(tick), lease.Closed, StopReasonPublicBudget)

		if tc.other > 0 {
			w.spend(tc.other)
		}
		w.record.Budget.Raised = tc.raised
		if tc.cents > 0 {
			w.record.Budget.MonthlyUSDCents = tc.cents
		}
		want, reason := lease.Closed, StopReasonPublicBudget
		if tc.opens {
			want, reason = lease.Open, ""
		}
		w.wantState(w.look(tick), want, reason)
		if t.Failed() {
			t.Fatalf("in the case of %s", name)
		}
		if got := e.left() > 0; got != tc.opens {
			t.Errorf("%s: a lease was given: %v", name, got)
		}
		if tc.opens || tc.raised <= 5 {
			continue
		}
		// It is used up. The site must not open by itself when the obstacle is
		// gone, long after the operator asked.
		w.record.Budget.MonthlyUSDCents = 100_000
		w.r.Limit = 100_000
		w.wantState(w.look(tick), lease.Closed, StopReasonPublicBudget)
		w.record.Budget.Raised++
		w.wantState(w.look(tick), lease.Open, "")
	}
}

// A raise with nothing left to spend does not touch the reason: the operator still
// has to hear that the entrance may have been taken over.
func TestARaiseWithNothingLeftKeepsTheReason(t *testing.T) {
	w := newWorld(t, 100)
	e := w.add("a")
	w.look(0)
	e.leak(3 * gib)
	w.wantState(w.look(tick), lease.Closed, StopReasonPublicMeter)
	before := w.look(tick).Public
	w.r.public.MonthUSD = 100
	w.record.Budget.Raised++
	rep := w.look(tick)
	w.wantState(rep, lease.Closed, StopReasonPublicMeter)
	if rep.Public.StopSentBytes != before.StopSentBytes || !rep.Public.Since.Equal(before.Since) || w.book(e).Forgiven {
		t.Errorf("before %+v, after %+v", before, rep.Public)
	}
}

// At 90% of the whole bill the public side stops, and nothing else does. At 100%
// the applications follow, most expensive first, and the public side is not
// stopped a second time for another reason.
func TestThePublicSideStopsAt90PercentAndAlone(t *testing.T) {
	w := newWorld(t, 100)
	w.add("a")
	w.cluster.depsNS["farcast-apps"] = []kube.Deployment{deployment("web", "farcast-apps", "web", tier.App, 1)}
	w.cluster.byNS["farcast-apps"] = []kube.Pod{pod("web-1", "farcast-apps", "web", tier.App, kube.PodRunning, "1", "4Gi")}
	w.wantState(w.lookAndStop(0), lease.Open, "")

	w.spend(899)
	w.wantState(w.lookAndStop(tick), lease.Open, "")
	if len(w.cluster.scaled) != 0 {
		t.Fatalf("scaled %v below 90%%", w.cluster.scaled)
	}
	w.spend(1.5)
	rep := w.lookAndStop(tick)
	w.wantState(rep, lease.Closed, StopReasonPublicLimit)
	if !slices.Equal(w.cluster.scaled, []string{"farcast-system/" + EntranceName + "=0"}) {
		t.Fatalf("at 90%%: scaled %v", w.cluster.scaled)
	}
	if s := w.r.Stops; len(s) != 1 || s[0].Reason != StopReasonPublicLimit {
		t.Errorf("recorded %+v", s)
	}

	// An entrance started by hand is stopped again, and at 100% it is first.
	w.cluster.scaled = nil
	w.spend(100)
	rep = w.lookAndStop(tick)
	if !rep.AppsAssessment.Level.Acts() {
		t.Fatal("setup: not at the limit")
	}
	if !slices.Equal(w.cluster.scaled, []string{"farcast-system/" + EntranceName + "=0", "farcast-apps/web=0"}) {
		t.Errorf("at 100%%: scaled %v", w.cluster.scaled)
	}
	reasons := map[string]string{}
	for _, s := range w.r.Stops {
		reasons[s.Deployment] = s.Reason
	}
	if reasons[EntranceName] != StopReasonPublicLimit || reasons["web"] != StopReasonCostGuard {
		t.Errorf("recorded %v", reasons)
	}
}

// Shutdown alone keeps the same order and gives the public side its own reason.
func TestShutdownTakesThePublicSideFirst(t *testing.T) {
	w := newWorld(t, 100)
	w.add("a")
	w.cluster.depsNS["farcast-apps"] = []kube.Deployment{
		deployment("cheap", "farcast-apps", "cheap", tier.App, 1), deployment("dear", "farcast-apps", "dear", tier.App, 1)}
	w.cluster.byNS["farcast-apps"] = []kube.Pod{
		pod("cheap-1", "farcast-apps", "cheap", tier.App, kube.PodRunning, "500m", "1Gi"),
		pod("dear-1", "farcast-apps", "dear", tier.App, kube.PodRunning, "4", "16Gi")}
	w.look(0)
	w.spend(1001)
	rep := w.look(tick)
	res, err := w.r.Shutdown(context.Background(), rep, rep.At)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"farcast-system/" + EntranceName + "=0", "farcast-apps/dear=0", "farcast-apps/cheap=0"}; !slices.Equal(w.cluster.scaled, want) {
		t.Errorf("stopped %v, want %v", w.cluster.scaled, want)
	}
	if !res.Recorded || len(res.Stopped) != 3 {
		t.Errorf("%+v", res)
	}
	for _, s := range w.r.Stops {
		want := StopReasonCostGuard
		if s.Deployment == EntranceName {
			want = StopReasonPublicLimit
		}
		if s.Reason != want {
			t.Errorf("%s stopped because %q, want %q", s.Deployment, s.Reason, want)
		}
	}
}

// A part of the provider's bill is for data that strangers sent. It brings the
// whole total over the limit, closes the site, and stops no application. Nothing
// a stranger does may stop the operator's private applications.
func TestABillForStrangersTrafficStopsNoApplication(t *testing.T) {
	w := newWorld(t, 100)
	w.add("a")
	w.cluster.depsNS["farcast-apps"] = []kube.Deployment{deployment("web", "farcast-apps", "web", tier.App, 1)}
	w.cluster.byNS["farcast-apps"] = []kube.Pod{pod("web-1", "farcast-apps", "web", tier.App, kube.PodRunning, "1", "4Gi")}
	w.look(0)
	from, _ := w.r.Ledger.Period()
	w.r.Confirmations = &ConfigMapConfirmations{Client: confirmationsCM(t,
		cost.Confirmation{Start: from, End: from.AddDate(0, 0, 1), USD: 1510, PublicUSD: 1500})}
	rep := w.lookAndStop(tick)
	if !rep.Assessment.Level.Acts() || rep.AppsAssessment.Level.Acts() {
		t.Fatalf("the whole total is %v, and for the applications %v", rep.Assessment, rep.AppsAssessment)
	}
	w.wantState(rep, lease.Closed, StopReasonPublicLimit)
	if !slices.Equal(w.cluster.scaled, []string{"farcast-system/" + EntranceName + "=0"}) {
		t.Errorf("scaled %v, want the public side alone", w.cluster.scaled)
	}
	if _, err := w.r.Shutdown(context.Background(), rep, rep.At); !errors.Is(err, ErrNotAuthorised) {
		t.Errorf("a shutdown of the applications: %v", err)
	}
	if o := w.r.Observed; o.Level != cost.LevelReached.String() || o.AppsLevel != cost.LevelOK.String() || o.LevelForApps() != o.AppsLevel {
		t.Errorf("published level %q, apps_level %q", o.Level, o.AppsLevel)
	}

	// With no application running there is nothing left to stop. That is not the
	// floor: what the instance itself costs is far below the limit.
	zero := 0
	w.cluster.depsNS["farcast-apps"][0].Spec.Replicas = &zero
	w.applyScale()
	if rep = w.look(tick); len(rep.Stoppable()) != 0 {
		t.Fatal("setup: something still runs")
	}
	if rep.AtFloor() || w.r.Floor != nil {
		t.Error("the kernel reports the floor for a bill that stops no application")
	}
}

// One absurd number, from the entrance or from the meter, closes the site. It
// must not reach the figure that stops private applications: on an instance at
// 3% of its limit it would otherwise stop all of them until the month ends.
func TestAnAbsurdNumberClosesTheSiteAndStopsNoApplication(t *testing.T) {
	const most = math.MaxUint64
	for name, lie := range map[string]func(*fakeEntrance){
		"the entrance took 2^64-1": func(e *fakeEntrance) { e.lie = func(r *lease.Report) { r.Taken = most } },
		"the meter counts 2^64-1":  func(e *fakeEntrance) { e.lieMeter = func(m *lease.Meter) { m.Sent = most } },
		"both": func(e *fakeEntrance) {
			e.lie = func(r *lease.Report) { r.Taken = most }
			e.lieMeter = func(m *lease.Meter) { m.Sent = most }
		},
		"the entrance knows the highest grant": func(e *fakeEntrance) { e.lie = func(r *lease.Report) { r.GrantNumber = most } },
	} {
		for _, when := range []string{"at the first look", "later", "after a restart", "from two Pods"} {
			w := newWorld(t, 100)
			w.r.Limit = 1000
			w.spend(30)
			e := w.add("a")
			var other *fakeEntrance
			switch when {
			case "at the first look":
				lie(e)
				w.lookAndStop(tick)
			case "later":
				w.look(tick)
				lie(e)
			case "after a restart":
				w.look(tick)
				e.restart()
				lie(e)
			case "from two Pods":
				other = w.add("b")
				w.look(tick)
				lie(e)
				lie(other)
			}
			rep := w.lookAndStop(tick)
			for range 20 {
				rep = w.lookAndStop(tick)
			}
			w.wantState(rep, lease.Closed, StopReasonPublicMeter)
			if rep.AppsAssessment.Fraction > 0.2 {
				t.Errorf("%s %s: the applications' total is at %.0f%% of the limit", name, when, rep.AppsAssessment.Fraction*100)
			}
			if rep.AppsAssessment.Level.Acts() || slices.ContainsFunc(w.r.Stops, func(s Stop) bool { return s.Reason != StopReasonPublicMeter }) {
				t.Errorf("%s %s: stopped %+v", name, when, w.r.Stops)
			}
			if rep.Public.StopSentBytes == 0 && name != "the entrance knows the highest grant" {
				t.Errorf("%s %s: the report does not say how much was sent: %+v", name, when, rep.Public)
			}
			w.checkpoint() // it can be written and read
		}
	}
}

// Any numbers at all, from both counters and in any order. They never cost more
// than a machine can send in the time and the leases allowed, and what the kernel
// makes of them can be written down and read again.
func TestNoNumberCostsMoreThanAMachineCanSend(t *testing.T) {
	for seed := range uint64(100) {
		number := func(rng *rand.Rand, real uint64) uint64 {
			switch rng.IntN(8) {
			case 0:
				return 0
			case 1:
				return math.MaxUint64
			case 2:
				return math.MaxUint64 - rng.Uint64N(1<<40)
			case 3:
				return rng.Uint64()
			case 4:
				return rng.Uint64N(1 << 34)
			case 5:
				return real - min(real, rng.Uint64N(1000))
			}
			return real
		}
		w := newWorld(t, 100)
		for i, uid := range []string{"a", "b"} {
			// One for each caller: they run at the same time.
			ofEntrance, ofMeter := rand.New(rand.NewPCG(seed, uint64(i))), rand.New(rand.NewPCG(seed, uint64(i+2)))
			e := w.add(uid)
			e.lie = func(r *lease.Report) {
				r.Taken, r.GrantNumber = number(ofEntrance, r.Taken), number(ofEntrance, r.GrantNumber)
				if ofEntrance.IntN(6) == 0 {
					r.Boot[0]++
				}
			}
			e.lieMeter = func(m *lease.Meter) { m.Sent = number(ofMeter, m.Sent) }
		}
		w.look(0)
		spent := w.r.Ledger.Accrued().Traffic
		for i := range 40 {
			w.record.Budget.Raised++ // it is opened again and again
			rep := w.look(tick)
			now := w.r.Ledger.Accrued().Traffic
			// Two Pods, a minute for each look, and the leases of a day.
			if most := float64(i+2)*usd(2*60*maxSendBytesPerSecond) + 10; now > most || now < spent {
				t.Fatalf("seed %d, look %d: $%v after $%v, and at most $%v is possible", seed, i, now, spent, most)
			}
			spent = now
			if !slices.Contains([]string{"open", "resting", "closed"}, rep.Public.State) || math.IsNaN(rep.Public.MonthUSD) {
				t.Fatalf("seed %d, look %d: %+v", seed, i, rep.Public)
			}
			if err := w.save(context.Background()); err != nil {
				t.Fatal(err)
			}
			if i%10 == 9 {
				w.start()
			}
		}
	}
}

// An entrance somebody has taken over sends without asking. The separate meter
// sees it, and 1 GiB and a tenth over what was allowed is enough. Not one byte
// less is: the rest is what an honest machine answers by itself.
func TestAPodThatSendsMoreThanItsLeases(t *testing.T) {
	w := newWorld(t, 1000)
	e := w.add("a")
	w.look(0)
	e.use(tenMbps)
	e.leak(gib)
	rep := w.lookAndStop(tick)
	w.wantState(rep, lease.Open, "")
	allowed := w.r.public.pod("a").allowed()
	e.leak(allowed + allowed/10 + gib - e.really)
	w.wantState(w.lookAndStop(tick), lease.Open, "")
	if now := w.r.public.pod("a").allowed(); now != allowed || len(w.cluster.scaled) != 0 {
		t.Fatalf("setup: %d allowed after %d, scaled %v", now, allowed, w.cluster.scaled)
	}
	e.leak(1)
	rep = w.lookAndStop(tick)
	w.wantState(rep, lease.Closed, StopReasonPublicMeter)
	if rep.Public.StopSentBytes != e.really || rep.Public.StopAllowedBytes != allowed {
		t.Errorf("says %d sent and %d allowed, want %d and %d", rep.Public.StopSentBytes, rep.Public.StopAllowedBytes, e.really, allowed)
	}
	if len(w.cluster.scaled) != 1 || rep.Public.MonthBytes != e.really {
		t.Errorf("scaled %v, charged %d of %d", w.cluster.scaled, rep.Public.MonthBytes, e.really)
	}

	// The operator opens it again. What is past is no reason any more, and what
	// comes on top is.
	w.record.Budget.Raised++
	w.wantState(w.lookAndStop(tick), lease.Open, "")
	w.wantState(w.lookAndStop(tick), lease.Open, "")
	e.leak(2*gib + tenMbps)
	w.wantState(w.lookAndStop(tick), lease.Closed, StopReasonPublicMeter)
}

// What a hostile entrance says of itself: too little, too much, less than
// before, and nothing.
func TestAnEntranceThatLies(t *testing.T) {
	t.Run("too little", func(t *testing.T) {
		w := newWorld(t, 100)
		e := w.add("a")
		w.look(0)
		e.lie = func(r *lease.Report) { r.Taken = 0 }
		for range 30 {
			e.use(tenMbps / 4)
			w.look(tick)
		}
		if w.r.public.MonthBytes != e.really {
			t.Errorf("charged %d, and the meter counted %d", w.r.public.MonthBytes, e.really)
		}
		if e.really > tenMbps+gib {
			t.Errorf("a program that reports nothing used got %d bytes", e.really)
		}
	})
	t.Run("too much", func(t *testing.T) {
		w := newWorld(t, 100)
		e := w.add("a")
		w.look(0)
		e.lie = func(r *lease.Report) { r.Taken = tenMbps + 1 }
		rep := w.look(tick)
		w.wantState(rep, lease.Closed, StopReasonPublicMeter)
		if rep.Public.MonthBytes != tenMbps || rep.Public.StopSentBytes != tenMbps+1 || rep.Public.StopAllowedBytes != tenMbps {
			t.Errorf("%+v", rep.Public)
		}
	})
	t.Run("less than before", func(t *testing.T) {
		w := newWorld(t, 100)
		e := w.add("a")
		w.look(0)
		e.use(tenMbps)
		w.look(tick)
		n, charged := len(e.grants), w.r.public.MonthBytes
		e.lie = func(r *lease.Report) { r.Taken = 7 }
		rep := w.look(tick)
		w.wantProblem(rep, "reported less than before")
		if len(e.grants) != n || rep.Public.MonthBytes != charged {
			t.Errorf("%d new grants, charged %d after %d", len(e.grants)-n, rep.Public.MonthBytes, charged)
		}
	})
	t.Run("nothing", func(t *testing.T) {
		w := newWorld(t, 100)
		e := w.add("a")
		w.look(0)
		e.silent = true
		for range 20 {
			rep := w.look(tick)
			w.wantState(rep, lease.Open, "")
			w.wantProblem(rep, "the visitors' entrance did not answer")
		}
		if len(e.grants) != 1 || e.left() != 0 {
			t.Errorf("%d grants, %d left", len(e.grants), e.left())
		}
	})
}

// No lease without the separate meter, and after ten minutes of silence in one
// day the site is closed. Time in which the kernel itself was away is not
// silence.
func TestASilentMeter(t *testing.T) {
	w := newWorld(t, 100)
	e := w.add("a")
	w.look(0)
	e.meterSilent = true
	for i := 1; i <= 19; i++ {
		rep := w.look(tick)
		w.wantProblem(rep, "the separate meter did not answer")
		w.wantState(rep, lease.Open, "")
		if rep.Public.Meter != "silent" || rep.Public.SilentSeconds != float64(i*30) {
			t.Fatalf("after %d looks the meter is %q for %v seconds", i, rep.Public.Meter, rep.Public.SilentSeconds)
		}
	}
	if len(e.grants) != 1 {
		t.Error("a new lease without the meter")
	}
	// The kernel comes back after an hour, and after a day it never saw.
	w.start()
	if rep := w.look(time.Hour); rep.Public.SilentSeconds > 9.5*60 {
		t.Errorf("the kernel was away for an hour, and %v silent seconds were counted", rep.Public.SilentSeconds)
	}
	silent := w.r.public.SilentSeconds
	if silent == 0 {
		// The last write was that of the first lease.
		w.r.public.SilentSeconds = 19 * 30
	}
	rep := w.lookAndStop(tick)
	w.wantState(rep, lease.Closed, StopReasonPublicMeterSilent)
	if len(w.cluster.scaled) != 1 || rep.Public.StopSentBytes != 0 {
		t.Errorf("scaled %v, %+v", w.cluster.scaled, rep.Public)
	}

	// Raising the budget opens it, and the time counts from zero.
	w.record.Budget.Raised++
	e.meterSilent = false
	rep = w.look(tick)
	w.wantState(rep, lease.Open, "")
	if rep.Public.SilentSeconds != 0 || rep.Public.Meter != "answers" {
		t.Errorf("%+v", rep.Public)
	}

	// Two silent Pods add up.
	other := w.add("b")
	w.look(tick)
	e.meterSilent, other.meterSilent = true, true
	for i := 1; i <= 10; i++ {
		rep = w.look(tick)
	}
	w.wantState(rep, lease.Closed, StopReasonPublicMeterSilent)

	// A new day counts from zero too, and a closed site stays closed.
	w.wantState(w.look(12*time.Hour), lease.Closed, StopReasonPublicMeterSilent)
	if w.r.public.SilentSeconds != 0 {
		t.Errorf("%v silent seconds on a new day", w.r.public.SilentSeconds)
	}
}

// A Pod that started a second ago was not silent for the 30 before.
func TestSilenceCountsFromThePodsStart(t *testing.T) {
	w := newWorld(t, 100)
	w.add("a")
	w.look(0)
	w.clock.Add(25 * time.Second)
	b := w.add("b")
	b.meterSilent = true
	if rep := w.look(5 * time.Second); rep.Public.SilentSeconds != 5 {
		t.Errorf("%v silent seconds, want 5", rep.Public.SilentSeconds)
	}
}

// A clock that goes back refills neither the day nor the month, however far it
// goes.
func TestAClockThatGoesBack(t *testing.T) {
	for _, back := range []time.Duration{time.Hour, 13 * time.Hour, 48 * time.Hour, 31 * 24 * time.Hour} {
		w := newWorld(t, 0.80)
		e := w.add("a")
		w.flood(e)
		month, day := w.r.public.MonthUSD, w.r.public.DayUSD
		if month == 0 || day == 0 {
			t.Fatal("setup: nothing was spent")
		}
		w.wantState(w.look(-back), lease.Resting, "")
		if w.r.public.MonthUSD != month || w.r.public.DayUSD != day {
			t.Errorf("%v back: $%v of the month and $%v of the day after $%v and $%v", back, w.r.public.MonthUSD, w.r.public.DayUSD, month, day)
		}
	}
}

// While a site may still cost money this month, nothing else is enlarged on it.
func TestTheUnspentPublicBudgetIsHeldBack(t *testing.T) {
	now := start.Add(time.Hour)
	f := &fakeCluster{
		byNS:   map[string][]kube.Pod{"farcast-apps": {podFor("web-1", "farcast-apps", "web", tier.App, "100m", "128Mi")}},
		depsNS: map[string][]kube.Deployment{"farcast-apps": {deployment("web", "farcast-apps", "web", tier.App, 1)}},
	}
	for _, tc := range []struct {
		g    *PublicLedger
		hold bool
	}{
		{nil, false},
		{&PublicLedger{Published: true, BudgetUSD: 1000, MonthUSD: 1}, true},
		{&PublicLedger{Published: true, BudgetUSD: 1000, MonthUSD: 999}, false},
		{&PublicLedger{Published: true, BudgetUSD: 1000, MonthUSD: 1001}, false},
		{&PublicLedger{BudgetUSD: 1000}, false}, // nothing is published any more
	} {
		_, advice := adviseOnce(t, f, now, func(r *Reconciler) {
			r.Limit, r.public = 1000, tc.g
			profiled(t, r, now, "web", 5000, 6000, 100, 128)
		})
		if advice[0].Act == tc.hold {
			t.Errorf("with %+v: %+v", tc.g, advice[0])
		}
		if tc.hold && !strings.Contains(advice[0].Hold, "USD 999.00 that is left of this month's budget for public traffic") {
			t.Errorf("hold is %q", advice[0].Hold)
		}
	}
}

// There can be two load balancers, and one charge covers both. The one in front
// of the visitors' entrance is a lever of its own.
func TestTwoLoadBalancersAreChargedOnce(t *testing.T) {
	lb, internal := &kube.Service{}, &kube.Service{}
	lb.Spec.Type, internal.Spec.Type = kube.ServiceTypeLoadBalancer, "ClusterIP"
	broken := &kube.APIError{Status: kube.Status{Code: 403, Message: "forbidden"}}
	for name, tc := range map[string]struct {
		tunnel, public   any
		charged, assumed bool
		levers           []string
	}{
		"both":            {lb, lb, true, false, []string{LeverCarrier, LeverPublicCarrier, LeverRelease}},
		"the public one":  {internal, lb, true, false, []string{LeverPublicCarrier, LeverRelease}},
		"the tunnel's":    {lb, nil, true, false, []string{LeverCarrier, LeverRelease}},
		"none":            {internal, nil, false, false, []string{LeverRelease}},
		"public unread":   {nil, broken, true, true, []string{LeverPublicCarrier, LeverRelease}},
		"one unread, one": {broken, lb, true, false, []string{LeverCarrier, LeverPublicCarrier, LeverRelease}},
	} {
		r := reconciler(t, runningApp(), "farcast-apps")
		r.Cluster = &twoServices{Cluster: r.Cluster, answers: map[string]any{CarrierService: tc.tunnel, EntranceName: tc.public}}
		rep, err := r.Reconcile(context.Background(), start)
		if err != nil {
			t.Fatal(err)
		}
		want := 0.0
		if tc.charged {
			want = pricing.CarrierHourlyUSD
		}
		if !near(rep.RateOverheadUSD, want) || len(rep.Overhead) > 1 || (tc.charged && rep.Overhead[0].Assumed != tc.assumed) {
			t.Errorf("%s: $%v an hour, %+v", name, rep.RateOverheadUSD, rep.Overhead)
		}
		if got := floorLevers(rep); !slices.Equal(got, tc.levers) {
			t.Errorf("%s: levers %v, want %v", name, got, tc.levers)
		}
		state := string(rep.PublicCarrier)
		if rep.PublicCarrier == CarrierAbsent {
			state = ""
		}
		if r.Observed.PublicCarrier != state {
			t.Errorf("%s: published %q for %q", name, r.Observed.PublicCarrier, rep.PublicCarrier)
		}
	}
	if LeverText(LeverPublicCarrier) != "take the public load balancer away" {
		t.Errorf("the lever reads %q", LeverText(LeverPublicCarrier))
	}
}

// twoServices answers GetService by name.
type twoServices struct {
	Cluster
	answers map[string]any
}

func (c *twoServices) GetService(_ context.Context, _, name string) (*kube.Service, error) {
	switch a := c.answers[name].(type) {
	case *kube.Service:
		return a, nil
	case error:
		return nil, a
	}
	return nil, kube.ErrNotFound
}

func TestStopPublicNeedsAReasonAndTouchesNothingElse(t *testing.T) {
	w := newWorld(t, 100)
	w.add("a")
	w.cluster.depsNS["farcast-apps"] = []kube.Deployment{deployment("web", "farcast-apps", "web", tier.App, 1)}
	w.cluster.depsNS["farcast-system"] = append(w.cluster.depsNS["farcast-system"], deployment("fatline", "farcast-system", "fatline", tier.System, 2))
	rep := w.look(0)
	if _, err := w.r.StopPublic(context.Background(), rep, rep.At); !errors.Is(err, ErrNotAuthorised) || len(w.cluster.scaled) != 0 {
		t.Errorf("an open site: %v, %v", err, w.cluster.scaled)
	}
	w.r.public.MonthUSD = 100
	rep = w.look(tick)
	w.cluster.scaleAt = map[string]error{"farcast-system/" + EntranceName: errors.New("away")}
	res, err := w.r.StopPublic(context.Background(), rep, rep.At)
	if err != nil || len(res.Failed) != 1 || res.Recorded || len(w.r.Stops) != 0 {
		t.Errorf("a stop that failed: %+v, %v, %+v", res, err, w.r.Stops)
	}
	w.cluster.scaleAt, w.cluster.scaled = nil, nil
	if res, err = w.r.StopPublic(context.Background(), rep, rep.At); err != nil || !res.Recorded {
		t.Errorf("%+v, %v", res, err)
	}
	if !slices.Equal(w.cluster.scaled, []string{"farcast-system/" + EntranceName + "=0"}) {
		t.Errorf("scaled %v", w.cluster.scaled)
	}
}

// The last line before a workload is scaled to zero looks at its tier once more,
// whatever a caller hands it.
func TestNothingButThePublicSideAndApplicationsIsEverStopped(t *testing.T) {
	w := newWorld(t, 100)
	var out ShutdownResult
	for _, tr := range []tier.Tier{tier.System, tier.Kernel, tier.Unknown, "later"} {
		if w.r.stop(context.Background(), Target{Namespace: "farcast-system", Name: "fatline", Tier: tr, Replicas: 1}, StopReasonPublicLimit, noon, &out) {
			t.Errorf("a workload of the tier %q was stopped", tr)
		}
	}
	if len(w.cluster.scaled) != 0 || out.Recorded || len(w.r.Stops) != 0 {
		t.Errorf("scaled %v, recorded %+v", w.cluster.scaled, w.r.Stops)
	}
}

func TestEveryReasonHasWords(t *testing.T) {
	for _, reason := range []string{StopReasonCostGuard, StopReasonPublicLimit, StopReasonPublicBudget, StopReasonPublicMeter, StopReasonPublicMeterSilent} {
		if text := StopReasonText(reason); text == reason || !strings.Contains(text, " ") {
			t.Errorf("%s reads %q", reason, text)
		}
	}
	if StopReasonText("later") != "later" {
		t.Error("a reason of a later version is lost")
	}
}

// The kernel restarts, the entrance restarts, a write fails and a grant is lost,
// one after the other in every order, with visitors all the time. Whatever the
// order, all that was sent is charged, nobody honest is stopped, and the site
// serves again.
func TestFourMishapsInEveryOrder(t *testing.T) {
	var orders func(done, left []int)
	run := func(order []int) {
		w := newWorld(t, 100)
		e := w.add("a")
		e.onGrant = func(g lease.Grant) {
			if b := w.checkpoint().Public.pod("a"); b == nil || b.Number != g.Number || b.High < g.Allowed {
				t.Errorf("order %v: a grant is not in the checkpoint", order)
			}
		}
		w.look(0)
		for _, mishap := range order {
			e.use(tenMbps * 2 / 3)
			switch mishap {
			case 0:
				w.start()
			case 1:
				e.restart()
			case 2:
				w.saveErr = errors.New("away")
			case 3:
				e.grantLost = true
			}
			w.look(tick)
			e.use(tenMbps * 2 / 3)
			w.saveErr, e.grantLost = nil, false
			w.wantState(w.look(tick), lease.Open, "")
		}
		rep := w.look(tick)
		if rep.Public.MonthBytes < e.really || w.r.Ledger.Accrued().Traffic < usd(e.really)*0.999999 {
			t.Errorf("order %v: %d were sent and %d charged", order, e.really, rep.Public.MonthBytes)
		}
		if e.left() < tenMbps/2 {
			t.Errorf("order %v: %d bytes are left of a lease of %d", order, e.left(), tenMbps)
		}
	}
	orders = func(done, left []int) {
		if len(left) == 0 {
			run(done)
		}
		for i, next := range left {
			orders(append(slices.Clone(done), next), slices.Delete(slices.Clone(left), i, i+1))
		}
	}
	orders(nil, []int{0, 1, 2, 3})
}

// TestASoakOfThePublicSide lets everything go wrong in every order: the kernel
// dies before and after it writes, the entrance restarts, Pods vanish and are
// only thought to be gone, answers, grants and writes get lost, a day ends.
//
// Whatever happens, two things hold. No Pod is ever allowed a byte that was not
// in the checkpoint first. And no byte that honest entrances sent is missing
// from the bill.
func TestASoakOfThePublicSide(t *testing.T) {
	runs := 40
	if testing.Short() {
		runs = 10
	}
	for i := range runs {
		seed := uint64(i)
		if err := soak(t, seed); err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
	}
}

// meterStored reports that the checkpoint has a count of the Pod's meter. Only
// then can a kernel see that a new network began to count at zero. Without one
// it misses what was sent since its last look, one lease at the most.
func (w *world) meterStored(e *fakeEntrance) bool {
	if w.stored.cm == nil {
		return false
	}
	cp := w.checkpoint()
	if cp.Public == nil {
		return false
	}
	b := cp.Public.pod(e.uid)
	return b != nil && b.Meter > 0
}

func soak(t *testing.T, seed uint64) (err error) {
	t.Helper()
	rng := rand.New(rand.NewPCG(seed, 26))
	chance := func(percent int) bool { return rng.IntN(100) < percent }
	w := newWorld(t, 5)
	names := 0
	var all, alive []*fakeEntrance
	var log []string
	fail := func(format string, args ...any) {
		if err == nil {
			err = fmt.Errorf(format+"\n%s", append(args, strings.Join(log, "\n"))...)
		}
	}
	begin := func() {
		names++
		e := w.add(fmt.Sprintf("p%d", names))
		// Before a grant can be used, a kernel that reads the checkpoint knows it.
		e.onGrant = func(g lease.Grant) {
			cp := w.checkpoint()
			b := cp.Public.pod(e.uid)
			if b == nil || b.Boot != g.Boot || b.High < g.Allowed || b.Number != g.Number {
				fail("a grant of %d (number %d) to %s is not in the checkpoint: %+v", g.Allowed, g.Number, e.uid, b)
			}
		}
		all, alive = append(all, e), append(alive, e)
	}
	begin()
	listed := map[string]kube.Pod{} // Pods the cluster lost sight of
	forgotten := map[string]uint64{}

	for step := range 150 {
		for _, e := range alive {
			for range rng.IntN(4) {
				e.use(uint64(rng.IntN(tenMbps / 2)))
			}
		}
		e := alive[rng.IntN(len(alive))]
		e.silent, e.meterSilent, e.grantLost, e.answerLost = chance(8), chance(4), chance(8), chance(8)
		w.saveErr = nil
		if chance(10) {
			w.saveErr = errors.New("away")
		}
		event := ""
		switch {
		case chance(8):
			event = "restart of " + e.uid
			e.restart()
		case chance(5) && w.meterStored(e):
			event = "a new network for " + e.uid
			e.rebuild()
		case chance(5) && len(alive) < 3:
			begin()
			event = "a new Pod"
		case chance(4) && len(alive) > 1:
			event = "end of " + e.uid
			delete(listed, e.uid)
			w.remove(e)
			w.pods[e.ip] = nil
			alive = slices.DeleteFunc(alive, func(o *fakeEntrance) bool { return o == e })
		case chance(4) && len(listed) == 0:
			event = "lost sight of " + e.uid
			listed[e.uid] = w.remove(e)
		case len(listed) > 0 && chance(50):
			for uid, p := range listed {
				event = "found " + uid
				w.cluster.byNS["farcast-system"] = append(w.cluster.byNS["farcast-system"], p)
				delete(listed, uid)
			}
		}
		switch {
		case chance(5):
			event += ", the kernel died after a look and before any other write"
			w.start()
		case chance(3):
			event += ", the kernel died while it was writing"
			w.saveErr = errors.New("died")
			w.look(time.Second)
			w.start()
		}
		gap := time.Duration(rng.IntN(45)+1) * time.Second
		if chance(2) {
			gap = 12 * time.Hour
		}
		rep := w.look(gap)
		log = append(log, fmt.Sprintf("%3d %s %-14s %s $%.4f %v", step, rep.At.Format(time.DateTime), event, rep.Public.State, rep.Public.MonthUSD, rep.Public.Problems))
		// After a look at which a Pod answered, all that it sent is charged.
		for _, e := range alive {
			if w.r.public.pod(e.uid) == nil {
				forgotten[e.uid] = e.really // gone for more than an hour, and settled
			}
			if _, lost := listed[e.uid]; lost || e.silent || e.meterSilent {
				continue
			}
			if b := w.book(e); b.Charged+forgotten[e.uid] < e.really {
				fail("%s sent %d and is charged %d: %+v", e.uid, e.really, b.Charged, b)
			}
		}
		// An honest entrance is explained to the last byte. What is missing here
		// adds up, and stops it one day for what it was allowed.
		for _, b := range w.r.public.Pods {
			if b.Sent > b.allowed() {
				fail("%s sent %d and the book explains %d: %+v", b.UID, b.Sent, b.allowed(), *b)
			}
		}
		if w.r.public.closed() {
			if w.r.public.Reason == StopReasonPublicMeter {
				fail("an honest entrance was stopped: %d sent, %d allowed", rep.Public.StopSentBytes, rep.Public.StopAllowedBytes)
			}
			w.record.Budget.Raised++
			w.record.Budget.MonthlyUSDCents += 500
		}
		if chance(30) {
			w.saveErr = nil
			if err := w.save(context.Background()); err != nil {
				return err
			}
		}
		if err != nil {
			return err
		}
	}

	// Everything ends well, so that the last word of every Pod is heard.
	w.saveErr = nil
	for _, p := range listed {
		w.cluster.byNS["farcast-system"] = append(w.cluster.byNS["farcast-system"], p)
	}
	for _, e := range alive {
		e.silent, e.meterSilent, e.grantLost, e.answerLost = false, false, false, false
	}
	w.look(tick)
	w.look(tick)
	var really uint64
	for _, e := range all {
		really += e.really
	}
	if really == 0 {
		fail("nothing was sent at all")
	}
	a := w.r.Ledger.Accrued()
	if billed := a.Traffic + a.TrafficAbove; billed < usd(really)*0.999999 {
		fail("%d bytes were sent for $%v, and $%v are on the bill", really, usd(really), billed)
	}
	if w.r.public.MonthBytes < really {
		fail("%d bytes were sent, and the budget knows of %d", really, w.r.public.MonthBytes)
	}
	return err
}

// UsedUSD is what a budget has to be above. 'farcast publish' refuses one that
// is not, so the two sides have to agree on where a site opens: one cent above
// it there is a lease to give, and at it there is none.
func TestUsedUSDIsWhereABudgetBeginsToOpenASite(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	owing := &PublicPod{UID: "a", Base: 0, Taken: 3 << 30}
	if owing.owed() == 0 {
		t.Fatal("the test's Pod owes nothing")
	}
	for _, c := range []struct {
		name string
		g    *PublicLedger
		// month and day are what was charged and still counts.
		month, day float64
	}{
		{"nothing was ever published", nil, 0, 0},
		{"this month and today", &PublicLedger{Month: "2026-12", Day: "2026-12-26", MonthUSD: 7.5, DayUSD: 0.8}, 7.5, 0.8},
		{"this month, and nothing today", &PublicLedger{Month: "2026-12", Day: "2026-12-25", MonthUSD: 7.5, DayUSD: 0.8}, 7.5, 0},
		{"last month", &PublicLedger{Month: "2026-11", Day: "2026-11-30", MonthUSD: 7.5, DayUSD: 0.8}, 0, 0},
		{"a clock that was ahead", &PublicLedger{Month: "2027-01", Day: "2027-01-01", MonthUSD: 7.5, DayUSD: 0.8}, 7.5, 0.8},
		{"what a Pod may have sent", &PublicLedger{Month: "2026-12", Day: "2026-12-26", MonthUSD: 7.5, Pods: []*PublicPod{owing}}, 7.5, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			var owed uint64
			if c.g != nil {
				for _, p := range c.g.Pods {
					owed += p.owed()
				}
			}
			month, day := c.g.UsedUSD(now)
			extra := pricing.TrafficUSD(owed + leastAllowance)
			if math.Abs(month-c.month-extra) > 1e-9 || math.Abs(day-c.day-extra) > 1e-9 {
				t.Errorf("used %v and %v; want %v and %v", month, day, c.month+extra, c.day+extra)
			}
			// What TechnoCore does with such a budget, after it charged what is owed.
			g := &PublicLedger{MonthUSD: c.month + pricing.TrafficUSD(owed), DayUSD: c.day + pricing.TrafficUSD(owed)}
			if g.BudgetUSD = month + 0.01; g.monthLeft() < leastAllowance {
				t.Error("a cent above it opens nothing")
			}
			if g.BudgetUSD = month - 0.0001; g.monthLeft() >= leastAllowance {
				t.Error("less than it opens the site")
			}
			if g.BudgetUSD = 10 * (day + 0.01); g.dayLeft() < leastAllowance {
				t.Error("a budget whose tenth is a cent above the day rests")
			}
		})
	}
}
