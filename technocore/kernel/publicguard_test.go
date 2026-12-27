package kernel

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/netip"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sofmon/farcast/concourse/lease"
	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/technocore/cost"
	"github.com/sofmon/farcast/technocore/kube"
	"github.com/sofmon/farcast/technocore/tier"
)

// closeForBudget uses up the month's budget, and brings the cluster to where the
// kernel's stop puts it.
func (w *world) closeForBudget() {
	w.t.Helper()
	w.look(0)
	w.r.public.MonthUSD = w.r.public.BudgetUSD
	w.wantState(w.lookAndStop(tick), lease.Closed, StopReasonPublicBudget)
	w.applyScale()
	if !w.stopped() {
		w.t.Fatal("setup: the entrance was not stopped")
	}
	for _, e := range w.pods {
		w.remove(e)
	}
}

// publishBudget is what the operator's command does: more money, a higher
// number, and then the entrance.
func (w *world) publishBudget() {
	w.record.Budget.MonthlyUSDCents = 1000
	w.record.Budget.Raised++
	w.startEntrance()
}

func (w *world) startEntrance() {
	one := 1
	w.entrance().Spec.Replicas = &one
}

// overhearing tells a test which of the kernel's two reads is done: the list of
// Deployments, or the route record.
type overhearing struct {
	*fakeCluster
	record *world
	done   func(read string)
}

func (o *overhearing) ListDeployments(ctx context.Context, ns, selector string) ([]kube.Deployment, error) {
	list, err := o.fakeCluster.ListDeployments(ctx, ns, selector)
	if ns != DefaultNamespace {
		return list, err
	}
	// What the kernel has read stays as it was read.
	list = slices.Clone(list)
	for i := range list {
		n := *list[i].Spec.Replicas
		list[i].Spec.Replicas = &n
	}
	o.done("workloads")
	return list, err
}

func (o *overhearing) GetConfigMap(ctx context.Context, ns, name string) (*kube.ConfigMap, error) {
	cm, err := o.record.GetConfigMap(ctx, ns, name)
	o.done("record")
	return cm, err
}

// `publish budget` raises the number in the record and then starts the entrance.
// A kernel that read the record first and saw the entrance run after that would
// stop what the operator has just opened.
func TestAFreshlyReopenedEntranceIsNotStopped(t *testing.T) {
	w := newWorld(t, 0.80)
	w.add("a")
	w.closeForBudget()
	// The operator does both between the two reads, whichever comes first.
	var order []string
	o := &overhearing{fakeCluster: w.cluster, record: w, done: func(read string) {
		if order = append(order, read); len(order) == 1 {
			w.publishBudget()
		}
	}}
	w.r.Cluster, w.r.Public.Records = o, o
	rep := w.lookAndStop(tick)
	if !slices.Equal(order, []string{"workloads", "record"}) {
		t.Errorf("read in the order %v", order)
	}
	w.wantState(rep, lease.Open, "")
	if len(w.cluster.scaled) != 0 {
		t.Errorf("stopped what was just opened: %v", w.cluster.scaled)
	}
	w.wantState(w.lookAndStop(tick), lease.Open, "")
	if len(w.cluster.scaled) != 0 {
		t.Errorf("stopped at the look after: %v", w.cluster.scaled)
	}
}

// The entrance was stopped, runs again, and the kernel cannot read whether the
// operator has opened the site. The kernel never starts anything, so stopping it
// now would leave an open site that nobody can reach. It waits.
func TestAnEntranceStartedAgainWaitsForTheRecord(t *testing.T) {
	for name, spoil := range map[string]func(*world){
		"one failed read":         func(w *world) { w.rawErr = errors.New("away") },
		"no right to it":          func(w *world) { w.rawErr = &kube.APIError{Status: kube.Status{Code: 403}} },
		"a record of a newer one": func(w *world) { w.raw = `{"version":2}` },
	} {
		for _, restart := range []bool{false, true} {
			w := newWorld(t, 0.80)
			w.add("a")
			w.closeForBudget()
			w.look(tick)
			if restart { // the kernel remembers it in its checkpoint
				if err := w.save(context.Background()); err != nil {
					t.Fatal(err)
				}
				w.start()
			}
			w.publishBudget()
			b := w.add("b")
			spoil(w)
			for range 3 {
				rep := w.lookAndStop(tick)
				w.wantState(rep, lease.Closed, StopReasonPublicBudget)
				w.wantProblem(rep, "the site is closed and concourse-entrance runs again. TechnoCore cannot read whether you have opened the site")
				if len(w.cluster.scaled) != 0 || b.left() != 0 {
					t.Fatalf("%s: scaled %v, and it may send %d", name, w.cluster.scaled, b.left())
				}
			}
			w.rawErr, w.raw = nil, ""
			rep := w.lookAndStop(tick)
			w.wantState(rep, lease.Open, "")
			if len(w.cluster.scaled) != 0 || b.left() == 0 || len(rep.Public.Problems) != 0 {
				t.Errorf("%s: scaled %v, it may send %d, %q", name, w.cluster.scaled, b.left(), rep.Public.Problems)
			}

			// The next close stops it at once, record or not.
			w.r.public.MonthUSD = 10
			spoil(w)
			w.wantState(w.lookAndStop(tick), lease.Closed, StopReasonPublicBudget)
			if len(w.cluster.scaled) != 1 {
				t.Errorf("%s: scaled %v at the next close", name, w.cluster.scaled)
			}
		}
	}
}

// When it does not wait.
func TestAnEntranceStartedByHandIsStoppedAgain(t *testing.T) {
	for name, tc := range map[string]struct {
		prepare func(*world)
		waits   bool
	}{
		"the record cannot be read":     {func(w *world) { w.rawErr = errors.New("away") }, true},
		"the record says nothing new":   {func(*world) {}, false},
		"the instance is at 90%":        {func(w *world) { w.rawErr = errors.New("away"); w.spend(901) }, false},
		"it had sent without a lease":   {func(w *world) { w.rawErr = errors.New("away"); w.r.public.Reason = StopReasonPublicMeter }, false},
		"this kernel never stopped it":  {func(w *world) { w.rawErr = errors.New("away"); w.r.public.Stopped = nil }, false},
		"it stopped another of the two": {func(w *world) { w.rawErr = errors.New("away"); w.r.public.Stopped = []string{"farcast-system/other"} }, false},
	} {
		w := newWorld(t, 0.80)
		w.add("a")
		w.closeForBudget()
		w.startEntrance()
		tc.prepare(w)
		w.lookAndStop(tick)
		if waits := len(w.cluster.scaled) == 0; waits != tc.waits {
			t.Errorf("%s: scaled %v", name, w.cluster.scaled)
		}
	}
}

// The operator opens the site while the look that closes it is still under way.
// The kernel cannot undo its stop. It says what happened, instead of "open" and
// nothing more.
func TestAnOpenSiteWithoutItsEntranceIsReported(t *testing.T) {
	const text = "but its entrance is stopped, so nobody can reach it. `farcast publish budget` starts it"
	w := newWorld(t, 0.80)
	w.add("a")
	w.look(0)
	w.r.public.MonthUSD = 0.80
	rep := w.look(tick) // decides to close
	w.publishBudget()
	if _, err := w.r.StopPublic(context.Background(), rep, rep.At); err != nil {
		t.Fatal(err)
	}
	w.applyScale()
	w.remove(w.pods[netip.MustParseAddr("10.4.0.1")])
	for range 3 {
		rep = w.lookAndStop(tick)
		w.wantState(rep, lease.Open, "")
		w.wantProblem(rep, "the site is open, "+text)
	}
	w.r.public.DayUSD = 1 // the day's tenth
	rep = w.look(tick)
	w.wantState(rep, lease.Resting, "")
	w.wantProblem(rep, "the site is resting, "+text)

	quiet := func(when string, rep Report) {
		t.Helper()
		if slices.ContainsFunc(rep.Public.Problems, func(p string) bool { return strings.Contains(p, "entrance is stopped") }) {
			t.Errorf("%s: %q", when, rep.Public.Problems)
		}
	}
	w.startEntrance()
	quiet("it runs again", w.look(tick))
	zero := 0
	w.entrance().Spec.Replicas = &zero
	w.r.public.MonthUSD = 10
	quiet("the site is closed", w.look(tick))
	w.record.Routes = nil
	w.r.public.State = ""
	quiet("nothing is published", w.look(tick))
}

// The clock was a month ahead for one look. The book goes on with today, keeps
// what was spent, and says so once. Without that it would stand still until the
// wrong day has come, and nobody would be served for a month.
func TestAClockThatWasAhead(t *testing.T) {
	const text = "was on a day that has not come yet"
	w := newWorld(t, 100)
	e := w.add("a")
	w.look(0)
	w.look(31 * 24 * time.Hour)
	if w.r.public.Month != "2027-01" {
		t.Fatalf("setup: the month is %s", w.r.public.Month)
	}
	e.use(tenMbps)
	w.look(tick)
	bytes, month, day := w.r.public.MonthBytes, w.r.public.MonthUSD, w.r.public.DayUSD
	if bytes != e.really || day == 0 {
		t.Fatal("setup: nothing was charged")
	}
	w.to(noon.Add(time.Hour))
	e.silent = true // no grant, so nothing else writes the checkpoint
	rep := w.look(0)
	e.silent = false
	w.wantProblem(rep, text)
	if !rep.PublicChanged {
		t.Error("the checkpoint is not told")
	}
	if g := w.r.public; g.Month != "2026-12" || g.Day != "2026-12-05" || g.MonthBytes != bytes || g.MonthUSD != month || g.DayUSD != day {
		t.Errorf("after the clock was right again: %+v", *g)
	}
	if rep = w.look(tick); len(rep.Public.Problems) != 0 {
		t.Errorf("said twice: %q", rep.Public.Problems)
	}
	// Midnight turns the day as always, and the first of the month the month.
	w.to(time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC))
	if w.look(0); w.r.public.DayUSD != 0 || w.r.public.Day != "2026-12-06" || w.r.public.MonthUSD != month {
		t.Errorf("at midnight: %+v", *w.r.public)
	}
	w.to(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC))
	if w.look(0); w.r.public.MonthUSD != 0 || w.r.public.Month != "2027-01" {
		t.Errorf("in January: %+v", *w.r.public)
	}

	// A day ahead is within what two machines may differ by at midnight.
	for _, tc := range []struct {
		month, day string
		ahead      bool
	}{{"2026-12", "2026-12-05", false}, {"2026-12", "2026-12-06", false}, {"2026-12", "2026-12-07", true}, {"2027-01", "2026-12-05", true}} {
		g := PublicLedger{Month: tc.month, Day: tc.day, MonthUSD: 3, DayUSD: 2}
		if ahead := g.roll(noon); ahead != tc.ahead || g.MonthUSD != 3 || g.DayUSD != 2 {
			t.Errorf("%s: ahead %v, %+v", tc.day, ahead, g)
		}
	}
	g := PublicLedger{Month: "2027-01", Day: "2027-01-01", MonthUSD: 3}
	if g.roll(time.Date(2026, 12, 31, 23, 59, 0, 0, time.UTC)) || g.Month != "2027-01" {
		t.Errorf("a minute before the new year: %+v", g)
	}
}

// The kernel moves to a machine whose clock is an hour behind the last one's.
// Its last grant then seems to be of the future, and nobody knows when that was.
func TestAGrantFromTheFutureIsDue(t *testing.T) {
	w := newWorld(t, 100)
	e := w.add("a")
	w.look(0)
	w.clock.Add(-time.Hour)
	w.start()
	w.look(tick)
	if len(e.grants) != 2 {
		t.Errorf("%d grants, want a new one at the first look", len(e.grants))
	}
}

// A checkpoint with a book that belongs to no Pod was not written by a kernel. It
// must end with a text and not with a crash.
func TestACheckpointWithABookOfNobodyIsRefused(t *testing.T) {
	w := newWorld(t, 100)
	w.add("a")
	w.look(0)
	for name, spoil := range map[string]func(*PublicLedger){
		"null":     func(g *PublicLedger) { g.Pods = append(g.Pods, nil) },
		"nameless": func(g *PublicLedger) { g.Pods[0].UID = "" },
	} {
		cp := w.checkpoint()
		spoil(cp.Public)
		r := &Reconciler{Cluster: w.cluster, Ledger: w.r.Ledger}
		if _, err := r.Restore(context.Background(), storeOf(cp)); !errors.Is(err, errPublicBooks) {
			t.Errorf("a %s book was restored: %v", name, err)
		}
	}
	cp := w.checkpoint()
	cp.Public.MonthOver = -1
	if _, err := w.r.Restore(context.Background(), storeOf(cp)); !errors.Is(err, errPublicLedger) {
		t.Errorf("a negative amount above the budget was restored: %v", err)
	}
}

// A stored figure of the provider that the ledger refuses is left out, and the
// total falls. The operator hears that, until a document has come that the
// kernel can use.
func TestALeftOutFigureIsReported(t *testing.T) {
	first := reconciler(t, runningApp(), "farcast-apps")
	for _, h := range []int{0, 5} {
		if _, err := first.Reconcile(context.Background(), start.Add(time.Duration(h)*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	good := cost.Confirmation{Start: start, End: start.Add(time.Hour), USD: 7}
	bad := cost.Confirmation{Start: start, End: start.Add(time.Hour), USD: 500, PublicUSD: 600}
	cp := Checkpoint{Version: CheckpointVersion, Ledger: first.Ledger.Snapshot(), Last: first.Last}
	begin := func(stored ...cost.Confirmation) (*Reconciler, func() string) {
		cp.Ledger.Confirmations = stored
		r := reconciler(t, runningApp(), "farcast-apps")
		if restored, err := r.Restore(context.Background(), storeOf(cp)); err != nil || !restored {
			t.Fatalf("restored %v, %v", restored, err)
		}
		at := start.Add(5 * time.Hour)
		return r, func() string {
			at = at.Add(time.Minute)
			rep, err := r.Reconcile(context.Background(), at)
			if err != nil {
				t.Fatal(err)
			}
			return rep.ConfirmationsErr
		}
	}

	r, look := begin(bad)
	for _, source := range []ConfirmationSource{
		nil,
		&ConfigMapConfirmations{Client: &fakeConfigMaps{}},             // no document
		&ConfigMapConfirmations{Client: confirmationsCM(t)},            // an empty one
		&ConfigMapConfirmations{Client: confirmationsCM(t, bad)},       // the same figure again
		&ConfigMapConfirmations{Client: confirmationsCM(t, good, bad)}, // one of two
	} {
		r.Confirmations = source
		if got := look(); got == "" {
			t.Errorf("with %+v nothing is said", source)
		}
	}
	// The document is there all the time in a real instance, and usually it is
	// good. So the look that reads it still says it, once.
	r.Confirmations = &ConfigMapConfirmations{Client: confirmationsCM(t, good)}
	if got := look(); got != confirmationsLeftOut {
		t.Errorf("at the look that reads a good document: %q", got)
	}
	if got := look(); got != "" {
		t.Errorf("after a good document: %q", got)
	}
	r.Confirmations = nil
	if got := look(); got != "" {
		t.Errorf("and later: %q", got)
	}

	if _, look = begin(good); look() != "" {
		t.Error("a checkpoint with usable figures is reported")
	}
}

// Every Pod is asked at the same time, and so is every grant sent: with four Pods
// that do not answer a look would otherwise take 40 seconds. Here each call
// waits for all the others.
func TestTheCallsOfALookRunSideBySide(t *testing.T) {
	w := newWorld(t, 100)
	pods := []*fakeEntrance{w.add("a"), w.add("b"), w.add("c")}
	synctest.Test(t, func(t *testing.T) {
		questions, grants := meet(t, 2*len(pods)), meet(t, len(pods))
		w.r.Public.dial = func(ip netip.Addr, _ leaseKeys) (entranceCaller, meterCaller, error) {
			c := &meeting{w.pods[ip], questions, grants}
			return c, c, nil
		}
		w.look(0)
	})
	for _, e := range pods {
		if len(e.grants) != 1 {
			t.Errorf("Pod %s got %d grants", e.uid, len(e.grants))
		}
	}
}

// meet returns a call that comes back when n of them are under way.
func meet(t *testing.T, n int) func() {
	var under atomic.Int32
	all := make(chan struct{})
	return func() {
		if int(under.Add(1)) == n {
			close(all)
		}
		select {
		case <-all:
		case <-time.After(5 * time.Second):
			t.Errorf("only %d of %d calls were under way at once", under.Load(), n)
		}
	}
}

type meeting struct {
	*fakeEntrance
	question, grant func()
}

func (m *meeting) Report(ctx context.Context) (lease.Report, error) {
	m.question()
	return m.fakeEntrance.Report(ctx)
}
func (m *meeting) Meter(ctx context.Context) (lease.Meter, error) {
	m.question()
	return m.fakeEntrance.Meter(ctx)
}
func (m *meeting) Grant(ctx context.Context, g lease.Grant) (lease.Report, error) {
	m.grant()
	return m.fakeEntrance.Grant(ctx, g)
}

// An application of the operator that is called like the entrance is not one.
func TestAnApplicationCalledLikeTheEntrance(t *testing.T) {
	w := newWorld(t, 100)
	w.add("a")
	p := pod("x-1", "farcast-apps", EntranceName, tier.App, kube.PodRunning, "100m", "128Mi")
	p.Metadata.UID, p.Status.PodIP = "x", "10.4.0.77"
	w.cluster.byNS["farcast-apps"] = []kube.Pod{p}
	for range 3 {
		if rep := w.look(tick); rep.Public.Pods != 1 || rep.Public.SilentSeconds != 0 {
			t.Fatalf("%d Pods, %v silent seconds", rep.Public.Pods, rep.Public.SilentSeconds)
		}
	}
}

// After more than two intervals without a look it was the kernel that was away.
func TestTheKernelsOwnAbsenceIsNotSilence(t *testing.T) {
	for gap, want := range map[time.Duration]float64{60 * time.Second: 60, 61 * time.Second: 0} {
		w := newWorld(t, 100)
		e := w.add("a")
		w.look(0)
		e.meterSilent = true
		if rep := w.look(gap); rep.Public.SilentSeconds != want {
			t.Errorf("after %v without a look: %v silent seconds, want %v", gap, rep.Public.SilentSeconds, want)
		}
	}
}

// A kernel that is told to stop ends its own calls. That is not the meter's
// silence.
func TestACallTheKernelGaveUpIsNotSilence(t *testing.T) {
	w := newWorld(t, 100)
	e := w.add("a")
	w.look(0)
	w.r.Public.dial = func(netip.Addr, leaseKeys) (entranceCaller, meterCaller, error) { return e, givenUp{}, nil }
	if rep := w.look(tick); rep.Public.SilentSeconds != 0 || rep.Public.Meter == "silent" {
		t.Errorf("%v silent seconds, the meter is %q", rep.Public.SilentSeconds, rep.Public.Meter)
	}
}

type givenUp struct{}

func (givenUp) Meter(context.Context) (lease.Meter, error) {
	return lease.Meter{}, &lease.CallError{Part: "the separate meter", Err: lease.ErrGaveUp}
}

// The entrance holds a lease from the moment it gets it, and the book from the
// moment before the checkpoint was written. The book must not end first.
func TestTheBookOutlivesTheLease(t *testing.T) {
	w := newWorld(t, 100)
	e := w.add("a")
	w.onSave = func() { w.clock.Add(savingTime) }
	var live time.Time
	e.onGrant = func(g lease.Grant) { live = g.LiveUntil(w.clock.Now()) }
	w.look(0)
	if b := w.book(e); live.IsZero() || b.Until.Before(live) {
		t.Errorf("the book ends at %v and the lease at %v", b.Until, live)
	}
}

// Closed for the budget, and then the entrance lies. The operator has to hear
// the second.
func TestTheMetersReasonReplacesAnother(t *testing.T) {
	w := newWorld(t, 100)
	e := w.add("a")
	w.look(0)
	w.r.public.MonthUSD = 100
	w.wantState(w.look(tick), lease.Closed, StopReasonPublicBudget)
	e.lie = func(r *lease.Report) { r.Taken = 1 << 60 }
	rep := w.look(tick)
	w.wantState(rep, lease.Closed, StopReasonPublicMeter)
	if rep.Public.StopSentBytes != 1<<60 {
		t.Errorf("%d bytes are named", rep.Public.StopSentBytes)
	}
}

// The operator has dealt with a Pod that lied, and it is on its way out. It may
// go on lying. A Pod that stays may not.
func TestAForgivenPodOnItsWayOut(t *testing.T) {
	for _, ends := range []bool{true, false} {
		w := newWorld(t, 100)
		e := w.add("a")
		w.look(0)
		e.lie = func(r *lease.Report) { r.Taken = 1 << 60 }
		w.wantState(w.look(tick), lease.Closed, StopReasonPublicMeter)
		want, reason := lease.Closed, StopReasonPublicMeter
		if ends {
			w.end(e)
			want, reason = lease.Open, ""
		}
		w.record.Budget.Raised++
		w.wantState(w.look(tick), want, reason)
	}
}

// The number went down in the record, which only an operator with an older record
// does, and up again. Up is up.
func TestANumberThatWentDownAndUpOpens(t *testing.T) {
	w := newWorld(t, 0.80)
	w.record.Budget.Raised = 5
	w.add("a")
	w.look(0)
	w.r.public.MonthUSD = 0.80
	w.look(tick)
	w.record.Budget.MonthlyUSDCents = 1000
	w.record.Budget.Raised = 4
	w.wantState(w.look(tick), lease.Closed, StopReasonPublicBudget)
	w.record.Budget.Raised = 5
	w.wantState(w.look(tick), lease.Open, "")
}

// The month and the day turn at midnight UTC and at no other time.
func TestTheMonthTurnsAtMidnightUTC(t *testing.T) {
	w := newWorld(t, 100)
	w.add("a")
	w.look(0)
	w.r.public.MonthUSD, w.r.public.DayUSD = 3, 2
	w.to(time.Date(2026, 12, 5, 23, 59, 59, 0, time.UTC))
	if w.look(0); w.r.public.DayUSD != 2 {
		t.Error("the day turned a second early")
	}
	w.to(time.Date(2026, 12, 31, 23, 59, 59, 0, time.UTC))
	if w.look(0); w.r.public.MonthUSD != 3 || w.r.public.Month != "2026-12" {
		t.Errorf("a second before the new year: %s, $%v", w.r.public.Month, w.r.public.MonthUSD)
	}
	if w.look(time.Second); w.r.public.MonthUSD != 0 || w.r.public.Month != "2027-01" {
		t.Errorf("at midnight: %s, $%v", w.r.public.Month, w.r.public.MonthUSD)
	}
}

// The floor is where nothing more can be stopped for the applications' own
// spending. When a bill shows that strangers caused it, the kernel is not there
// any more, although the whole total still is over the limit.
func TestTheFloorFollowsTheApplicationsTotal(t *testing.T) {
	w := newWorld(t, 100)
	w.add("a")
	w.look(0)
	w.r.Floor = &Floor{}
	zero := 0
	w.entrance().Spec.Replicas = &zero // nothing is left to stop
	from, _ := w.r.Ledger.Period()
	w.r.Confirmations = &ConfigMapConfirmations{Client: confirmationsCM(t,
		cost.Confirmation{Start: from, End: from.AddDate(0, 0, 1), USD: 1510, PublicUSD: 1500})}
	rep := w.look(tick)
	if !rep.Assessment.Level.Acts() || rep.AppsAssessment.Level.Acts() || len(rep.Stoppable()) != 0 {
		t.Fatalf("setup: %v, %v, %v", rep.Assessment.Level, rep.AppsAssessment.Level, rep.Stoppable())
	}
	if w.r.Floor != nil {
		t.Error("the floor stays on record")
	}
}

// One absurd count is believed up to what one machine can send in a minute, 7
// Gbps for 60 seconds. This number is what keeps a taken-over meter from using up
// a budget at once, so it stands here as a number.
func TestOneAbsurdCountIsAMinuteAt7Gbps(t *testing.T) {
	w := newWorld(t, 100_000)
	e := w.add("a")
	w.look(0)
	e.lieMeter = func(m *lease.Meter) { m.Sent = 1 << 63 }
	if rep := w.look(tick); rep.Public.MonthBytes > 52_500_000_000 {
		t.Errorf("%d bytes are believed, and 7 Gbps are 52500000000 in a minute", rep.Public.MonthBytes)
	}
}

// A lease is never above what is left of the month, also when a day's tenth is
// more than that.
func TestALeaseStaysWithinTheMonth(t *testing.T) {
	w := newWorld(t, 10)
	e := w.add("a")
	w.look(0)
	w.r.public.MonthUSD = 9.99
	w.record.Speed.TotalMbps = 9 // so that a new one is due
	left := w.r.public.monthLeft()
	if w.look(tick); e.left() > left || e.left() == 0 || len(e.grants) != 2 {
		t.Errorf("%d are left of the month, and the Pod may send %d after %d grants", left, e.left(), len(e.grants))
	}
}

// Where a real kernel finds the two programs of a Pod, and its own keys. The
// Deployments and the network rules name the same.
func TestWhereARealKernelAsks(t *testing.T) {
	entrance, meter := leaseAddresses(netip.MustParseAddr("10.4.0.9"))
	if entrance.String() != "10.4.0.9:10446" || meter.String() != "10.4.0.9:10447" {
		t.Errorf("the entrance at %v and the meter at %v", entrance, meter)
	}
	if LeaseKeysDir != "/var/run/farcast/concourse" {
		t.Errorf("the keys are read from %s", LeaseKeysDir)
	}
}

// With the clock a real kernel uses: a checkpoint that took 31 seconds to write
// is followed by no grant, because the book no longer covers its time.
func TestASlowWriteByTheRealClock(t *testing.T) {
	w := newWorld(t, 100)
	e := w.add("a")
	synctest.Test(t, func(t *testing.T) {
		w.r.Public.clock = nil
		for _, tc := range []struct {
			takes  time.Duration
			grants int
		}{{savingTime + time.Second, 0}, {savingTime, 1}} {
			w.onSave = func() { time.Sleep(tc.takes) }
			if _, err := w.r.Reconcile(context.Background(), time.Now().UTC()); err != nil {
				t.Fatal(err)
			}
			if len(e.grants) != tc.grants {
				t.Errorf("%d grants after a write of %v, want %d", len(e.grants), tc.takes, tc.grants)
			}
			time.Sleep(tick)
		}
	})
}

// The loop itself. The operator chose five minutes between two looks, and an
// instance that publishes something is looked at every 30 seconds.
func TestTheLoopLooksEvery30SecondsWhileSomethingIsPublished(t *testing.T) {
	for published, want := range map[bool]int{true: 20, false: 2} {
		w := newWorld(t, 100)
		if published {
			w.add("a")
		} else {
			w.record = nil
		}
		w.r.Interval = MaxInterval
		synctest.Test(t, func(t *testing.T) {
			w.r.Public.clock = nil
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Minute-time.Second)
			defer cancel()
			looks := 0
			err := w.r.Run(ctx, func(_ Report, err error) {
				if looks++; err != nil {
					t.Error(err)
				}
			})
			if !errors.Is(err, context.DeadlineExceeded) || looks != want {
				t.Errorf("published %v: %d looks in ten minutes, want %d; %v", published, looks, want, err)
			}
		})
	}
}

// The error of a damaged record can name a hostname. A checkpoint and a log are
// kept by the provider, so the kernel says it in its own words.
func TestADamagedRecordNamesNoHostname(t *testing.T) {
	w := newWorld(t, 100)
	raw, err := w.record.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	w.raw = strings.Replace(string(raw), `"www.site.example"`, `"www.Site.example"`, 1)
	if _, err := routes.Parse([]byte(w.raw)); err == nil || !strings.Contains(err.Error(), "www.Site.example") {
		t.Fatalf("setup: the error names no hostname: %v", err)
	}
	w.add("a")
	rep := w.look(0)
	w.wantProblem(rep, "is damaged")
	if err := w.save(context.Background()); err != nil {
		t.Fatal(err)
	}
	for where, text := range map[string]string{"report": strings.Join(rep.Public.Problems, " "), "checkpoint": w.storedText()} {
		if strings.Contains(strings.ToLower(text), "site.example") {
			t.Errorf("the %s names a hostname: %s", where, text)
		}
	}
}

// `farcast ps` alone leaves out what is in farcast-system.
func TestTheHintListsTheEntrancesPods(t *testing.T) {
	w := newWorld(t, 100)
	for _, uid := range []string{"a", "b", "c", "d", "e"} {
		w.add(uid)
	}
	w.wantProblem(w.look(0), "`farcast ps <instance> --all` lists them")
}

// Every look finds another start of the entrance, which says that it knows a
// grant, and 45 GiB that no lease explains. One unknown lease is excused for a
// Pod whose book was lost, and never one for each start.
func TestOneUnknownLeaseIsExcusedAndNoMore(t *testing.T) {
	w := newWorld(t, 10_000)
	w.r.Limit = 1e6
	w.record.Speed.TotalMbps = 1000
	e := w.add("a")
	w.look(0)
	start := byte(0)
	e.grantLost = true
	e.lie = func(r *lease.Report) { r.Boot = lease.Boot{start, 7}; r.GrantNumber, r.Taken = 5, 0 }
	for range 3 {
		start++
		e.leak(45 << 30)
		if rep := w.look(tick); rep.Public.State == string(lease.Closed) {
			w.wantState(rep, lease.Closed, StopReasonPublicMeter)
			return
		}
	}
	t.Errorf("%d GiB were sent without a lease, and the site is open; the book excused %d GiB", e.really>>30, w.book(e).Excused>>30)
}

// The entrance was stopped at 90% after the last address was closed, so the site
// was not "closed" then. That stop is no reason to leave it alone at a later
// close: nobody has started it again since.
func TestAnOldStopDoesNotKeepAnEntranceRunning(t *testing.T) {
	w := newWorld(t, 100)
	e := w.add("a")
	w.look(0)
	published := w.record.Routes
	w.record.Routes = nil // the last `publish rm`
	w.look(tick)
	w.spend(910)
	w.lookAndStop(tick)
	w.applyScale()
	if !w.stopped() {
		t.Fatal("setup: the entrance was not stopped at 90%")
	}
	w.remove(e)

	w.to(time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)) // the ledger starts again
	w.look(0)
	w.record.Routes = published
	w.record.Budget.Raised++
	w.startEntrance()
	w.add("b")
	w.look(tick)
	w.wantState(w.look(tick), lease.Open, "")

	w.r.public.MonthUSD = 100 // the budget is used
	w.rawErr = errors.New("away")
	w.wantState(w.lookAndStop(tick), lease.Closed, StopReasonPublicBudget)
	if w.applyScale(); !w.stopped() {
		t.Error("the entrance runs on because of a stop from before the site was opened")
	}
}

// A grant that said "resting" was lost, so the lease before it still runs. Then
// the day turns, the Pod is being replaced, and the route record cannot be read.
// There is no speed for a lower grant then, and nobody did anything wrong.
func TestALowerGrantNeedsASpeed(t *testing.T) {
	w := newWorld(t, 100)
	w.to(time.Date(2026, 12, 5, 23, 59, 0, 0, time.UTC))
	e := w.add("a")
	w.look(0)
	w.r.public.DayUSD = 10
	e.grantLost = true
	w.wantState(w.look(tick), lease.Resting, "")
	if b := w.book(e); b.Speed != 0 || !b.live(w.clock.Now()) {
		t.Fatalf("setup: speed %d, live %v", b.Speed, b.live(w.clock.Now()))
	}
	w.end(e)
	w.rawErr = errors.New("away")
	e.grantLost = false
	rep := w.lookAndStop(tick)
	w.wantState(rep, lease.Open, "")
	if slices.ContainsFunc(rep.Public.Problems, func(p string) bool { return strings.Contains(p, "made a lease that it may not send") }) {
		t.Errorf("it made a lease with no speed: %q", rep.Public.Problems)
	}
	if w.rawErr = nil; len(w.cluster.scaled) != 0 {
		t.Errorf("stopped %v", w.cluster.scaled)
	}
	w.wantState(w.look(tick), lease.Open, "")
}

// A lease the kernel itself may not send is its own mistake. It is said, and it
// closes nothing.
func TestALeaseThatMayNotBeSentClosesNothing(t *testing.T) {
	w := newWorld(t, 100)
	e := w.add("a")
	w.look(0)
	w.r.Public.dial = func(netip.Addr, leaseKeys) (entranceCaller, meterCaller, error) {
		return refusesToSend{e}, e, nil
	}
	e.use(300 * mib)
	rep := w.look(tick)
	w.wantState(rep, lease.Open, "")
	w.wantProblem(rep, "TechnoCore made a lease that it may not send")
}

type refusesToSend struct{ *fakeEntrance }

func (refusesToSend) Grant(context.Context, lease.Grant) (lease.Report, error) {
	return lease.Report{}, errors.New("not a grant")
}

// What a grant returns is used only when it answers this grant. An answer from
// another start, or one that names an older grant, changes nothing in the book.
func TestAnAnswerToAnotherGrantIsNotUsed(t *testing.T) {
	for name, lie := range map[string]func(*lease.Report){
		"another start":  func(r *lease.Report) { r.Boot[0]++ },
		"an older grant": func(r *lease.Report) { r.GrantNumber--; r.Taken += mib },
		"fewer bytes":    func(r *lease.Report) { r.Taken-- },
	} {
		w := newWorld(t, 100)
		e := w.add("a")
		w.look(0)
		e.use(200 * mib)
		w.r.Public.dial = func(netip.Addr, leaseKeys) (entranceCaller, meterCaller, error) {
			return answersWrongly{e, lie}, e, nil
		}
		w.look(tick)
		right := e.last
		b, before := w.book(e), right.Number-1
		if b.Said.Number != before || b.Said.Taken != e.really {
			t.Errorf("%s: the book took it for the answer to grant %d: %+v", name, right.Number, b.Said)
		}
		if b.High < right.Allowed {
			t.Errorf("%s: the book says %d are allowed, and the grant says %d", name, b.High, right.Allowed)
		}
	}
}

// The operator has opened the site again while an old Pod still runs, and that Pod
// claims a grant number after which there is none. No lease can be given to it,
// and the claim is a new reason to close.
func TestAForgivenPodWithTheLastNumber(t *testing.T) {
	w := newWorld(t, 100)
	e := w.add("a")
	w.look(0)
	w.r.public.MonthUSD = 100
	w.wantState(w.look(tick), lease.Closed, StopReasonPublicBudget)
	w.r.public.MonthUSD = 1
	w.record.Budget.Raised++
	e.lie = func(r *lease.Report) { r.GrantNumber = math.MaxUint64 }
	w.wantState(w.look(tick), lease.Closed, StopReasonPublicMeter)
}

// A look that gives a lease writes the checkpoint before it sends it. When
// nothing changes after that, there is nothing left to write.
func TestALookWithALeaseLeavesNothingToWrite(t *testing.T) {
	w := newWorld(t, 100)
	w.add("a")
	if rep := w.look(0); w.saves != 1 || rep.PublicChanged || rep.Public.Leased != 1 {
		t.Errorf("%d writes, still to write %v, %d leases", w.saves, rep.PublicChanged, rep.Public.Leased)
	}
}

type answersWrongly struct {
	*fakeEntrance
	lie func(*lease.Report)
}

func (a answersWrongly) Grant(ctx context.Context, g lease.Grant) (lease.Report, error) {
	r, err := a.fakeEntrance.Grant(ctx, g)
	a.lie(&r)
	return r, err
}

// Somebody deletes the route record. `farcast kernel deploy` may have made it
// again, empty. Both look like an instance that never published, and the kernel
// alone knows better.
func TestALostRouteRecord(t *testing.T) {
	empty, err := (&routes.Document{Version: routes.Version}).Marshal()
	if err != nil {
		t.Fatal(err)
	}
	for name, lose := range map[string]func(*world){
		"it is gone":              func(w *world) { w.record = nil },
		"an empty one is there":   func(w *world) { w.raw = string(empty) },
		"the kernel starts again": func(w *world) { w.record = nil; w.start() },
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, 100)
			e := w.add("a")
			w.look(0)
			if err := w.save(context.Background()); err != nil {
				t.Fatal(err)
			}
			record := w.record
			lose(w)
			rep := w.look(tick)
			w.wantProblem(rep, "is empty or gone, and yet something was public on this instance")
			if last := e.grants[len(e.grants)-1]; last.State != lease.Closed || rep.Public.Revision != 1 {
				t.Errorf("the entrance was last told %+v, revision %d", last, rep.Public.Revision)
			}
			// The new record that `publish rm --everything` writes has no route, and
			// a number above the last one.
			w.raw, w.record = "", record
			w.record.Routes, w.record.Revision, w.record.Since = nil, 2, "2026-12-05"
			if rep = w.look(tick); len(rep.Public.Problems) != 0 {
				t.Errorf("problems %q", rep.Public.Problems)
			}
			published := func() string {
				t.Helper()
				if err := w.save(context.Background()); err != nil {
					t.Fatal(err)
				}
				var cp struct {
					Public struct {
						Since string `json:"published_since"`
					} `json:"public_ledger"`
				}
				if err := json.Unmarshal([]byte(w.stored.cm.Data[CheckpointKey()]), &cp); err != nil {
					t.Fatal(err)
				}
				return cp.Public.Since
			}
			if since := published(); since != "2026-12-01" {
				t.Errorf("published since %q", since)
			}
			w.record.Revision, w.record.Since = 3, "2026-11-30"
			w.look(tick)
			if since := published(); since != "2026-11-30" {
				t.Errorf("with a record that says an earlier day: %q", since)
			}
		})
	}
	w := newWorld(t, 100)
	w.record = nil
	if rep, err := w.r.Reconcile(context.Background(), noon); err != nil || rep.Public != nil {
		t.Errorf("an instance that never published: %+v, %v", rep.Public, err)
	}

	// The checkpoint is gone as well, and an entrance runs. That is enough, also
	// for later, when it runs no more.
	w = newWorld(t, 100)
	w.record = nil
	e := w.add("a")
	w.wantProblem(w.look(0), "somebody deleted it")
	w.remove(e)
	w.wantProblem(w.look(tick), "somebody deleted it")
	if err := w.save(context.Background()); err != nil {
		t.Fatal(err)
	}
	if w.checkpoint().Public == nil {
		t.Error("the checkpoint does not show that something was public")
	}
}
