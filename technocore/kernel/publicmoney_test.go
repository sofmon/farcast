package kernel

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/concourse/lease"
	"github.com/sofmon/farcast/technocore/kube"
	"github.com/sofmon/farcast/technocore/tier"
)

// between lets a test act while a look is under way: the Pod's meter answers
// first or its entrance does, and visitors go on in the time between.
type between struct {
	*fakeEntrance
	meterFirst  bool
	firstDone   chan struct{}
	answers     func() // after the first answer and before the second
	beforeGrant func()
}

func (b *between) Report(ctx context.Context) (lease.Report, error) {
	if !b.meterFirst {
		defer close(b.firstDone)
		return b.fakeEntrance.Report(ctx)
	}
	<-b.firstDone
	b.answers()
	return b.fakeEntrance.Report(ctx)
}

func (b *between) Meter(ctx context.Context) (lease.Meter, error) {
	if b.meterFirst {
		defer close(b.firstDone)
		return b.fakeEntrance.Meter(ctx)
	}
	<-b.firstDone
	b.answers()
	return b.fakeEntrance.Meter(ctx)
}

func (b *between) Grant(ctx context.Context, g lease.Grant) (lease.Report, error) {
	b.beforeGrant()
	return b.fakeEntrance.Grant(ctx, g)
}

// during makes f decide, for every Pod at every look, what happens in it.
func (w *world) during(f func(*fakeEntrance) between) {
	w.r.Public.dial = func(ip netip.Addr, _ leaseKeys) (entranceCaller, meterCaller, error) {
		e := w.pods[ip]
		if e == nil {
			return nobody{}, nobody{}, nil
		}
		b := f(e)
		b.fakeEntrance, b.firstDone = e, make(chan struct{})
		for _, act := range []*func(){&b.answers, &b.beforeGrant} {
			if *act == nil {
				*act = func() {}
			}
		}
		return &b, &b, nil
	}
}

func (w *world) to(at time.Time) { w.clock.Add(at.Sub(w.clock.Now())) }

// An honest machine sends more than its entrance counts: it acknowledges what
// the doors send, answers small packets and health checks. That is 2 or 3% of
// the traffic, all month. It must never look like an entrance that was taken
// over. The month's budget is what ends it.
func TestAnHonestSiteWithOverheadClosesForItsBudget(t *testing.T) {
	const speed = 100
	for _, percent := range []uint64{2, 3} {
		w := newWorld(t, 120)
		w.record.Speed.TotalMbps = speed
		w.to(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
		e := w.add("a")
		var rep Report
		for day := 1; day <= 30 && rep.Public == nil || day <= 30 && rep.Public.State != string(lease.Closed); day++ {
			w.to(time.Date(2026, 12, day, 12, 0, 0, 0, time.UTC))
			for range 120 { // an hour at full speed
				if rep = w.look(tick); rep.Public.State != string(lease.Open) {
					break
				}
				e.leak(e.use(atSpeed(speed, tick)) * percent / 100)
			}
		}
		rep = w.look(tick)
		w.wantState(rep, lease.Closed, StopReasonPublicBudget)
		if rep.Public.MonthBytes != e.really || rep.Public.Day < "2026-12-25" {
			t.Errorf("%d%%: on %s charged %d of %d", percent, rep.Public.Day, rep.Public.MonthBytes, e.really)
		}
	}
}

// 1 GiB and a tenth of what the leases explain is for one Pod and one UTC day.
// What came before is excused when the day turns, and charged all the same.
func TestTheMetersToleranceIsOfOneDay(t *testing.T) {
	w := newWorld(t, 1000)
	e := w.add("a")
	w.look(0)
	for day := range 20 {
		e.leak(gib - 1)
		w.wantState(w.look(tick), lease.Open, "")
		rep := w.look(24 * time.Hour) // a new day, and nothing in it yet
		w.wantState(rep, lease.Open, "")
		if want := uint64(day+1) * (gib - 1); w.r.public.MonthBytes != want {
			t.Fatalf("day %d: charged %d, want %d", day, w.r.public.MonthBytes, want)
		}
	}
	// The same twice in one day is too much.
	e.leak(gib - 1)
	w.wantState(w.look(tick), lease.Open, "")
	e.leak(gib - 1)
	w.wantState(w.look(tick), lease.Closed, StopReasonPublicMeter)

	// Yesterday's traffic does not stretch today's tolerance.
	w = newWorld(t, 1000)
	w.record.Speed.TotalMbps = 1000
	e = w.add("a")
	w.look(0)
	day := e.use(30 * gib)
	w.look(tick)
	if day < 30*gib-26 {
		t.Fatalf("setup: only %d sent", day)
	}
	e.leak(3 * gib) // a tenth of 30 GiB
	w.wantState(w.look(tick), lease.Open, "")
	w.look(24 * time.Hour)
	b := w.r.public.pod("a")
	leases := b.leased() - b.DayStart // the one it has just got
	e.leak(leases + leases/10 + gib)
	w.wantState(w.look(tick), lease.Open, "")
	e.leak(1)
	w.wantState(w.look(tick), lease.Closed, StopReasonPublicMeter)
}

// A lease that is not used up must not hide at the turn of the day what its Pod
// sent without one. When that lease is over, the new day would pay for it.
func TestALeaseHidesNothingWhenTheDayTurns(t *testing.T) {
	w := newWorld(t, 1000)
	w.record.Speed.TotalMbps = 100
	w.to(time.Date(2026, 12, 5, 23, 59, 0, 0, time.UTC))
	e := w.add("a")
	w.look(0)
	e.leak(gib)
	w.look(tick)
	w.look(tick) // midnight
	if b := w.book(e); b.Excused != gib || w.r.public.Day != "2026-12-06" {
		t.Fatalf("on %s %d bytes are excused, want the %d of yesterday", w.r.public.Day, b.Excused, gib)
	}
	e.leak(gib)
	w.record = nil // no lease from here on
	for range 12 {
		w.look(tick)
	}
	if c := w.r.public.pod("a").overspent(); c != nil {
		t.Errorf("1 GiB today and 1 GiB yesterday are too much: %+v", *c)
	}
}

// Whatever a taken-over meter says, and however long nobody could ask it, no
// application of the operator stops. The budget and what the instance spends
// besides are together below the limit, as `publish` demands.
func TestAHostileMeterStopsNoApplication(t *testing.T) {
	for _, mode := range []string{"at once", "after nine silent minutes", "after six hours without keys", "after a day without keys", "opened again and again"} {
		for _, says := range []uint64{math.MaxUint64, 1 << 63, 400 << 40} {
			w := newWorld(t, 40)
			w.r.Limit = 100
			w.cluster.depsNS["farcast-apps"] = []kube.Deployment{deployment("web", "farcast-apps", "web", tier.App, 1)}
			w.cluster.byNS["farcast-apps"] = []kube.Pod{pod("web-1", "farcast-apps", "web", tier.App, kube.PodRunning, "1", "4Gi")}
			w.spend(45)
			e := w.add("a")
			w.lookAndStop(tick)
			switch keys := w.r.Public.Keys; mode {
			case "after nine silent minutes":
				e.meterSilent = true
				for range 18 {
					w.lookAndStop(tick)
				}
				e.meterSilent = false
			case "after six hours without keys", "after a day without keys":
				looks := 6 * 120
				if mode == "after a day without keys" {
					looks = 24 * 120
				}
				w.r.Public.Keys = t.TempDir()
				for range looks {
					w.lookAndStop(tick)
				}
				w.r.Public.Keys = keys
			}
			// Every look has a start of its own and a count a little lower, so that
			// each looks like a network that began again.
			n, boot := says, byte(0)
			e.lie = func(r *lease.Report) { boot++; r.Boot[0] = boot }
			e.lieMeter = func(m *lease.Meter) { n--; m.Sent = n }
			var rep Report
			for range 30 {
				if mode == "opened again and again" {
					w.record.Budget.Raised++
				}
				rep = w.lookAndStop(tick)
			}
			if rep.AppsAssessment.Level.Acts() || slices.ContainsFunc(w.r.Stops, func(s Stop) bool { return s.Deployment == "web" }) {
				t.Fatalf("%s, %d: an application was stopped, at $%.2f of $100", mode, says, rep.AppsAssessment.Total)
			}
			if got := rep.AppsAssessment.Total - rep.RateHourlyUSD*rep.At.Sub(noon).Hours() - 45; got > 40.01 {
				t.Errorf("%s, %d: $%.2f of public traffic count for the applications, and the budget is $40", mode, says, got)
			}
			if rep.Public.State != string(lease.Closed) {
				t.Errorf("%s, %d: the site is %q", mode, says, rep.Public.State)
			}
		}
	}
}

// Traffic counts for the applications as far as the budget of its moment covers
// it. A budget that is changed later moves nothing that was charged before.
func TestWhatIsAboveTheBudgetIsKeptApart(t *testing.T) {
	g := &PublicLedger{BudgetUSD: 10, Month: "2026-12", Day: "2026-12-05"}
	p := &PublicPod{UID: "a"}
	of := func(dollars float64) uint64 { return uint64(dollars * gib / usd(gib)) }
	for i, step := range []struct{ budget, total, covered, above, over float64 }{
		{10, 6, 6, 0, 0},    // all of it is covered
		{10, 15, 4, 5, 5},   // $9 more, and $4 were left
		{10, 17, 0, 2, 7},   // nothing is left
		{20, 19, 2, 0, 7},   // raised: $3 are free again, and the $7 stay where they are
		{20, 22, 1, 2, 9},   // $17 to $19 were spent, so $1 was left
		{5, 23, 0, 1, 10},   // lowered below what is spent
		{40, 41, 17, 1, 11}, // and raised
	} {
		g.BudgetUSD = step.budget
		got := g.charge(p, of(step.total))
		if math.Abs(got.covered-step.covered) > 1e-6 || math.Abs(got.above-step.above) > 1e-6 || math.Abs(g.MonthOver-step.over) > 1e-6 || math.Abs(g.MonthUSD-step.total) > 1e-6 {
			t.Errorf("step %d: covered $%.4f and above $%.4f, together $%.4f above of $%.4f; want %+v", i, got.covered, got.above, g.MonthOver, g.MonthUSD, step)
		}
	}

	// Any amounts and any budgets: what counts for the applications never goes
	// above the highest budget there was, and nothing is lost.
	for seed := range uint64(200) {
		rng := rand.New(rand.NewPCG(seed, 2))
		g, p := &PublicLedger{}, &PublicPod{UID: "a"}
		var highest, covered, above float64
		var total uint64
		for range 50 {
			if rng.IntN(5) == 0 {
				g.BudgetUSD = rng.Float64() * 100
			}
			highest = max(highest, g.BudgetUSD)
			total += rng.Uint64N(of(8))
			s := g.charge(p, total)
			if s.covered < 0 || s.above < 0 {
				t.Fatalf("seed %d: a negative part %+v", seed, s)
			}
			covered, above = covered+s.covered, above+s.above
		}
		if covered > highest+1e-9 || math.Abs(covered+above-usd(total)) > 1e-6 || math.Abs(g.MonthOver-above) > 1e-9 {
			t.Errorf("seed %d: $%v covered with a budget of at most $%v, $%v above, $%v sent", seed, covered, highest, above, usd(total))
		}
	}
}

// What was charged above the budget is in the report, in the checkpoint and in
// the whole total, and not in the total that stops applications.
func TestTheReportSaysWhatWasAboveTheBudget(t *testing.T) {
	w := newWorld(t, 0.05)
	e := w.add("a")
	w.look(0)
	e.leak(gib)
	rep := w.look(tick)
	above := usd(gib) - 0.05
	if !near(rep.Public.MonthOver, above) || !near(rep.Accrual.TrafficAbove, above) || !near(rep.Accrual.Traffic, 0.05) {
		t.Errorf("above the budget: published $%v, on the ledger $%v beside $%v; want $%v", rep.Public.MonthOver, rep.Accrual.TrafficAbove, rep.Accrual.Traffic, above)
	}
	if got := rep.Accrual.Total - rep.Accrual.TotalForApps; !near(got, above) {
		t.Errorf("the two totals differ by $%v, want $%v", got, above)
	}
	if err := w.save(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(w.storedText(), `month_over`) || !near(w.checkpoint().Public.MonthOver, above) {
		t.Errorf("the checkpoint does not say it: %+v", w.checkpoint().Public)
	}
	w.start()
	if rep = w.look(tick); !near(rep.Public.MonthOver, above) || !near(rep.Accrual.Total-rep.Accrual.TotalForApps, above) {
		t.Errorf("after a restart: $%v, totals $%v and $%v", rep.Public.MonthOver, rep.Accrual.Total, rep.Accrual.TotalForApps)
	}
	w.to(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC))
	if rep = w.look(0); rep.Public.MonthOver != 0 {
		t.Errorf("the new month begins with $%v above its budget", rep.Public.MonthOver)
	}

	// Nothing above the budget is nothing said.
	w = newWorld(t, 100)
	e = w.add("a")
	w.look(0)
	e.use(tenMbps)
	w.look(tick)
	if err := w.save(context.Background()); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(w.storedText(), "month_over") || strings.Contains(w.storedText(), "traffic_above") {
		t.Errorf("the checkpoint speaks of traffic above the budget: %s", w.storedText())
	}
}

// A machine dies. Its Pod stays in the list and never answers, Kubernetes tells
// it to stop after five minutes, and a new one runs elsewhere. The old one's
// silence is no news once it should be gone, so the site stays open, also after
// it was opened again.
func TestAPodOnADeadMachineDoesNotCloseTheSite(t *testing.T) {
	w := newWorld(t, 10)
	a := w.add("a")
	w.look(0)
	a.use(tenMbps / 2)
	w.look(tick)
	a.silent, a.meterSilent = true, true
	for range 11 {
		w.wantState(w.look(tick), lease.Open, "")
	}
	b := w.add("b")
	w.end(a)
	var rep Report
	for range 120 {
		rep = w.lookAndStop(tick)
		w.wantState(rep, lease.Open, "")
		if b.left() == 0 {
			t.Fatal("the new Pod has no lease")
		}
	}
	// Eleven looks before it was told to stop, and one until it had to be gone.
	if want := 12 * 30.0; rep.Public.SilentSeconds != want || rep.Public.Meter != "answers" {
		t.Errorf("%v silent seconds, want %v, and the meter %q", rep.Public.SilentSeconds, want, rep.Public.Meter)
	}
	if len(a.grants) != 1 || w.r.public.MonthBytes != a.really {
		t.Errorf("the dead Pod has %d grants, charged %d of %d", len(a.grants), w.r.public.MonthBytes, a.really)
	}
	// It is charged in full when it goes: nobody can say what it sent.
	charged := w.r.public.MonthBytes
	w.remove(a)
	if w.look(tick); w.r.public.MonthBytes-charged != tenMbps-a.really {
		t.Errorf("charged %d when it went, want the %d that were left of its lease", w.r.public.MonthBytes-charged, tenMbps-a.really)
	}
}

// Every update replaces a Pod that nobody visited. What the old one was still
// allowed is charged when it goes, so it is first told to do with less.
func TestReplacingAnIdlePodCostsAMinute(t *testing.T) {
	const updates = 25
	w := newWorld(t, 10)
	w.record.Speed.TotalMbps = 100
	old := w.add("p0")
	w.look(0)
	var rep Report
	for n := 1; n <= updates; n++ {
		next := w.add(fmt.Sprint("p", n))
		w.look(tick)
		w.end(old)
		w.look(tick)
		w.remove(old)
		old = next
		rep = w.look(tick)
		if day := n / 5; n%5 == 0 { // five updates a day
			w.to(noon.AddDate(0, 0, day))
			w.look(0)
		}
	}
	w.wantState(rep, lease.Open, "")
	if most := updates * atSpeed(100, lastFor); rep.Public.MonthBytes > most || rep.Public.MonthBytes == 0 {
		t.Errorf("%d bytes are charged for %d updates without a visitor, want at most a minute each, %d", rep.Public.MonthBytes, updates, most)
	}
}

// The lower grant of a Pod that ends: a minute at the site's speed, no longer
// than the lease it replaces, once, and again only if it did not arrive.
func TestAnEndingPodGetsALowerGrant(t *testing.T) {
	const minute = tenMbps / 5
	w := newWorld(t, 100)
	e := w.add("a")
	w.look(0)
	was := e.until
	e.onGrant = func(g lease.Grant) {
		if g.State != lease.Open || time.Duration(g.ValidForSeconds)*time.Second > was.Sub(w.clock.Now()) {
			t.Errorf("%+v is sent %v before the old lease ends", g, was.Sub(w.clock.Now()))
		}
	}
	w.end(e)
	e.grantLost = true
	w.look(tick)
	if e.left() != tenMbps || w.book(e).High != tenMbps {
		t.Fatalf("setup: it may send %d, and the book says %+v", e.left(), w.book(e))
	}
	e.grantLost = false
	rep := w.look(10 * time.Second)
	if len(e.grants) != 2 || e.left() != minute || rep.Public.Leased != 1 {
		t.Fatalf("%d grants, %d left, want %d", len(e.grants), e.left(), minute)
	}
	// The entrance has said that it works with it, so what it had before is over.
	if b := w.book(e); b.High != minute {
		t.Errorf("the book still allows %d", b.High)
	}
	sent := e.use(minute / 2)
	if w.look(tick / 10); len(e.grants) != 2 {
		t.Errorf("%d grants, want none on top", len(e.grants))
	}
	w.remove(e)
	if rep = w.look(tick); rep.Public.MonthBytes != minute || sent == 0 {
		t.Errorf("charged %d, want the minute, %d", rep.Public.MonthBytes, minute)
	}

	// It needs neither the record nor the meter, because it only takes away.
	w = newWorld(t, 100)
	e = w.add("a")
	w.look(0)
	w.end(e)
	w.rawErr, e.meterSilent = errors.New("away"), true
	if w.look(tick); e.left() != minute {
		t.Errorf("without the record and the meter it may send %d, want %d", e.left(), minute)
	}

	// Not to one that has less, or whose time has passed, or whose lease is over.
	for name, prepare := range map[string]func(*world, *fakeEntrance){
		"has less": func(w *world, e *fakeEntrance) { e.use(tenMbps - minute + 26); w.end(e) },
		"overdue":  func(w *world, e *fakeEntrance) { w.end(e); w.clock.Add(timeToStop) },
		"is over":  func(w *world, e *fakeEntrance) { w.clock.Add(6 * time.Minute); w.end(e) },
	} {
		w = newWorld(t, 100)
		e = w.add("a")
		w.look(0)
		prepare(w, e)
		if w.look(tick); len(e.grants) != 1 {
			t.Errorf("a Pod that %s got %+v", name, e.grants[1:])
		}
	}
}

// The site closes, the entrance says in its answer that it has stopped, and its
// Pod is gone at the next look. Then nobody has to pay for what it was allowed.
func TestAPodThatAcceptedTheCloseCostsNothingMore(t *testing.T) {
	for name, lost := range map[string]bool{"it said so": false, "its answer was lost": true} {
		w := newWorld(t, 100)
		e := w.add("a")
		w.look(0)
		sent := e.use(tenMbps / 4)
		w.look(tick)
		e.answerLost = lost
		w.spend(950)
		w.wantState(w.look(tick), lease.Closed, StopReasonPublicLimit)
		w.remove(e)
		w.look(tick)
		want := sent
		if lost {
			want = tenMbps // nobody knows
		}
		if w.r.public.MonthBytes != want {
			t.Errorf("%s: charged %d, want %d", name, w.r.public.MonthBytes, want)
		}
	}
	// The answer is checked like any other: a false one is a reason to stop.
	w := newWorld(t, 100)
	e := w.add("a")
	e.onGrant = func(lease.Grant) {
		e.lie = func(r *lease.Report) { r.Taken = tenMbps + 1 }
	}
	w.wantState(w.look(0), lease.Closed, StopReasonPublicMeter)
}

// One Pod holds what is left of the day and does not answer. The other gets
// nothing, and the operator hears why.
func TestTheReportSaysWhoHoldsTheBudget(t *testing.T) {
	w := newWorld(t, 10)
	w.record.Speed.TotalMbps = 300 // a lease is more than a day's tenth
	a := w.add("a")
	w.look(0)
	a.silent, a.meterSilent = true, true
	b := w.add("b")
	rep := w.look(tick)
	if b.left() != 0 || a.left() == 0 {
		t.Fatalf("setup: a may send %d and b %d", a.left(), b.left())
	}
	w.wantState(rep, lease.Open, "")
	w.wantProblem(rep, "Pod concourse-entrance-b gets no new lease yet: what is left of the budget for today or for this month is held for another Pod")
	w.remove(a)
	if rep = w.look(tick); slices.ContainsFunc(rep.Public.Problems, func(p string) bool { return strings.Contains(p, "is held for") }) {
		t.Errorf("nobody holds anything any more: %q", rep.Public.Problems)
	}
}

// The checkpoint is lost a moment after the month turned. The Pod is a month
// old, has sent far more than fits into this one, and had a lease that still
// runs. All of that is honest.
func TestALostCheckpointAtTheTurnOfTheMonth(t *testing.T) {
	const speed = 100
	w := newWorld(t, 1000)
	w.record.Speed.TotalMbps = speed
	e := w.add("a")
	w.look(0)
	for range 300 {
		e.use(atSpeed(speed, tick))
		w.look(tick)
	}
	before := e.really
	w.to(time.Date(2026, 12, 31, 23, 59, 50, 0, time.UTC))
	w.look(0)
	w.to(time.Date(2027, 1, 1, 0, 0, 40, 0, time.UTC))
	w.stored = &fakeConfigMaps{}
	w.start()
	e.grantLost = true // so that the old lease goes on
	rep := w.look(0)
	w.wantState(rep, lease.Open, "")
	// Forty seconds, for which a minute is believed.
	if rep.Public.MonthBytes > 52_500_000_000 || rep.Public.MonthBytes == 0 || before < 100*gib {
		t.Errorf("charged %d of the %d sent in December to January", rep.Public.MonthBytes, before)
	}

	// The visitors use up the old lease, which this kernel does not know.
	charged := rep.Public.MonthBytes
	sent := e.use(mostPerLease)
	if sent < 3*gib {
		t.Fatalf("setup: only %d of the old lease were left", sent)
	}
	rep = w.look(tick)
	w.wantState(rep, lease.Open, "")
	if rep.Public.MonthBytes-charged != sent {
		t.Errorf("charged %d of %d", rep.Public.MonthBytes-charged, sent)
	}

	// Once is enough: what comes on top of one lease is too much.
	e.leak(2*gib + 2*atSpeed(speed, leaseFor))
	w.wantState(w.look(tick), lease.Closed, StopReasonPublicMeter)
}

// A first count that the Pod's whole life cannot explain is false, however old
// the Pod is.
func TestAFirstCountIsMeasuredByThePodsLife(t *testing.T) {
	for _, over := range []bool{false, true} {
		w := newWorld(t, 1000)
		w.to(time.Date(2026, 12, 31, 23, 0, 0, 0, time.UTC))
		e := w.add("a")
		w.to(time.Date(2027, 1, 1, 0, 0, 30, 0, time.UTC))
		most := uint64(3630 * maxSendBytesPerSecond)
		e.leak(most)
		want, reason := lease.Open, ""
		if over {
			e.leak(1)
			want, reason = lease.Closed, StopReasonPublicMeter
		}
		// A minute's worth of it is charged to January, which is half a minute old,
		// and rests the site.
		if want == lease.Open {
			w.record.Budget.MonthlyUSDCents = 1_000_000
		}
		rep := w.look(0)
		w.wantState(rep, want, reason)
		if rep.Public.MonthBytes != 52_500_000_000 {
			t.Errorf("charged %d, want a minute at 7 Gbps", rep.Public.MonthBytes)
		}
	}
}

// The entrance restarts under full load, and its meter answers a moment before it
// does. What it took in that moment hides as much of what the start before it had
// sent, and it must not come out later as bytes that nothing explains.
func TestBytesBetweenTheTwoAnswersAfterARestart(t *testing.T) {
	const speed = 7000
	w := newWorld(t, 100_000)
	w.r.Limit = 1e6
	w.record.Speed.TotalMbps = speed
	e := w.add("a")
	moment := false
	w.during(func(e *fakeEntrance) between {
		return between{meterFirst: true, answers: func() {
			if moment {
				e.use(atSpeed(speed, time.Second)) // the most it takes in a moment
			}
		}}
	})
	w.look(0)
	e.use(atSpeed(speed, 30*time.Second))
	w.look(tick)
	e.use(atSpeed(speed, 15*time.Second))
	e.restart()
	w.look(tick) // sees the new start
	e.use(atSpeed(speed, 28*time.Second))
	moment = true
	w.look(tick)
	moment = false
	// While the new start has a lease, that hides it. So nothing is sent until
	// the lease has ended.
	w.record = nil
	for range 12 {
		w.look(tick)
	}
	if b := w.book(e); b.Sent > b.allowed() || b.Charged != e.really {
		t.Errorf("sent %d, charged %d, explained %d", e.really, b.Charged, b.allowed())
	}
}

// An entrance that was taken over begins again at every second look, and at the
// look between says that it used its whole lease. Its meter counts nothing. What
// it says was used is no permission for later: when it does send, without a
// lease, it is stopped about as soon as one that never played this trick.
func TestNothingIsSavedUpBySayingItWasUsed(t *testing.T) {
	gib := func(b uint64) float64 { return float64(b) / (1 << 30) }
	sends := func(trick bool) (excused, sent uint64) {
		w := newWorld(t, 100)
		w.record.Speed.TotalMbps = 100
		w.to(time.Date(2026, 12, 5, 0, 0, 10, 0, time.UTC))
		e := w.add("a")
		claims := uint64(0)
		e.lie = func(r *lease.Report) { r.Taken = claims }
		w.look(0)
		for look := range 200 {
			if trick && look%2 == 0 {
				e.restart()
				claims = 0
			} else {
				claims = e.last.Allowed
			}
			w.look(tick)
		}
		excused = w.book(e).Excused
		for {
			e.leak(512 * mib)
			sent += 512 * mib
			if rep := w.look(tick); rep.Public.Reason == StopReasonPublicMeter {
				return excused, sent
			}
			if sent > 1<<40 {
				t.Fatalf("trick %v: it sent %.0f GiB without a lease and is not stopped", trick, gib(sent))
			}
		}
	}
	_, plain := sends(false)
	excused, tricked := sends(true)
	// 100 restarts, each worth a second at 100 Mbps.
	if most := 100 * atSpeed(100, time.Second); excused > most || tricked > plain+most {
		t.Errorf("%.2f GiB were excused, and it sent %.2f GiB without a lease; one without the trick %.2f", gib(excused), gib(tricked), gib(plain))
	}
}

// The meter answers, the entrance takes some more and then reports, and at the
// next look the Pod is gone. The meter's count is higher than the entrance's
// anyway, so nothing shows that some bytes are missing from it. They are charged.
func TestBytesBetweenTheLastTwoAnswers(t *testing.T) {
	w := newWorld(t, 100)
	e := w.add("a")
	w.look(0)
	e.use(50 * mib)
	e.leak(100 * mib) // what the machine sent by itself
	w.look(tick)
	w.during(func(e *fakeEntrance) between {
		return between{meterFirst: true, answers: func() { e.use(30 * mib) }}
	})
	w.look(tick)
	left := e.left()
	w.remove(e)
	if w.look(tick); w.r.public.MonthBytes != e.really+left || left == 0 {
		t.Errorf("charged %d, want the %d that were sent and the %d that may have been", w.r.public.MonthBytes, e.really, left)
	}
}

// The meter was silent while the entrance used up its lease, and then the Pod got
// a new network with counters at zero. What the entrance reported in between is
// in neither count of the meter.
func TestBytesBeforeANewNetwork(t *testing.T) {
	w := newWorld(t, 100)
	e := w.add("a")
	w.look(0)
	e.use(50 * mib)
	e.leak(100 * mib)
	w.look(tick)
	e.meterSilent = true
	e.use(tenMbps)
	w.look(tick)
	e.meterSilent = false
	e.rebuild()
	w.wantState(w.look(tick), lease.Open, "")
	// The last few bytes of the lease, too few for an answer, count as used.
	if got := w.r.public.MonthBytes; got < e.really || got > e.really+26 {
		t.Errorf("charged %d of %d", got, e.really)
	}
}

// TestABusySoak is the soak with visitors in every gap: between the two answers
// of a look, while the checkpoint is written, and before a grant arrives. The
// entrance is honest and restarts in those gaps too. Its book must explain every
// byte, and every byte is charged.
func TestABusySoak(t *testing.T) {
	runs := uint64(30)
	if testing.Short() {
		runs = 10
	}
	for seed := range runs {
		if err := busySoak(t, seed); err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
	}
}

func busySoak(t *testing.T, seed uint64) error {
	rng := rand.New(rand.NewPCG(seed, 77))
	chance := func(perMille int) bool { return rng.IntN(1000) < perMille }
	w := newWorld(t, []float64{5, 100}[seed%2]) // one that rests early, and one that does not
	var all, alive []*fakeEntrance
	begin := func() {
		e := w.add(fmt.Sprint("p", len(all)))
		all, alive = append(all, e), append(alive, e)
	}
	visit := func(part int) {
		for _, e := range alive {
			for range rng.IntN(3) {
				e.use(uint64(rng.IntN(tenMbps/part + 1)))
			}
		}
	}
	// Everything random is drawn here, before the calls run side by side. Between
	// the two answers an entrance takes no more than its speed allows in a second,
	// and the slowest one here has 1 Mbps.
	during := func(e *fakeEntrance) between {
		n, m := uint64(rng.IntN(int(atSpeed(1, time.Second))+1)), uint64(rng.IntN(tenMbps/4+1))
		first, second := chance(15), chance(10)
		return between{meterFirst: chance(500),
			answers: func() {
				if e.use(n); first {
					e.restart()
				}
			},
			beforeGrant: func() {
				if e.use(m); second {
					e.restart()
				}
			}}
	}
	w.during(during)
	w.onSave = func() {
		visit(6)
		if chance(100) {
			w.clock.Add(time.Duration(rng.IntN(40)) * time.Second)
			visit(6)
		}
	}
	begin()
	for step := range 300 {
		visit(3)
		for _, e := range alive {
			e.silent, e.meterSilent, e.grantLost, e.answerLost = chance(50), chance(30), chance(60), chance(60)
		}
		w.saveErr = nil
		if chance(60) {
			w.saveErr = errors.New("away")
		}
		e := alive[rng.IntN(len(alive))]
		switch {
		case chance(50):
			e.restart()
		case chance(20) && w.meterStored(e):
			e.rebuild()
		case chance(40) && len(alive) < 3:
			begin()
		case chance(30) && len(alive) > 1:
			w.end(e)
		case chance(60) && len(alive) > 1:
			w.remove(e)
			w.pods[e.ip] = nil
			alive = slices.DeleteFunc(alive, func(o *fakeEntrance) bool { return o == e })
		}
		if chance(40) {
			w.start()
			w.during(during)
		}
		if chance(20) {
			w.record.Speed.TotalMbps = 1 + rng.IntN(10)
		}
		rep := w.look(time.Duration(rng.IntN(40)+1) * time.Second)
		for _, b := range w.r.public.Pods {
			if b.Sent > b.allowed() {
				return fmt.Errorf("step %d: %s sent %d and the book explains %d: %+v", step, b.UID, b.Sent, b.allowed(), *b)
			}
		}
		if rep.Public.Reason == StopReasonPublicMeter {
			return fmt.Errorf("step %d: an honest entrance was stopped: %+v", step, *rep.Public)
		}
		if w.r.public.closed() {
			w.record.Budget.Raised++
			w.record.Budget.MonthlyUSDCents *= 2
		}
		if chance(200) {
			w.saveErr = nil
			if err := w.save(context.Background()); err != nil {
				return err
			}
		}
	}
	w.saveErr, w.onSave = nil, nil
	w.during(func(*fakeEntrance) between { return between{} })
	for _, e := range alive {
		e.silent, e.meterSilent, e.grantLost, e.answerLost = false, false, false, false
	}
	w.look(tick)
	w.look(tick)
	var really uint64
	for _, e := range all {
		really += e.really
	}
	if a := w.r.Ledger.Accrued(); really == 0 || w.r.public.MonthBytes < really || a.Traffic+a.TrafficAbove < usd(really)*0.999999 {
		return fmt.Errorf("%d bytes were sent, the budget knows of %d, and $%v of $%v are on the ledger",
			really, w.r.public.MonthBytes, a.Traffic+a.TrafficAbove, usd(really))
	}
	return nil
}
