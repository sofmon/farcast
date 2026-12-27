package kernel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/concourse/lease"
	"github.com/sofmon/farcast/concourse/lease/leasetest"
	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/planck/translate"
	"github.com/sofmon/farcast/technocore/cost"
	"github.com/sofmon/farcast/technocore/kube"
)

// The public side is for instances that publish. On every other one the kernel
// has to do exactly what it did before: the same reports, the same checkpoint,
// and one more question to the cluster at each look.
func TestAnInstanceThatPublishesNothingIsAsBefore(t *testing.T) {
	type seen struct {
		reports     []string
		checkpoints []string
		calls       int
	}
	run := func(with bool, record *routes.Document) (s seen, reads int) {
		f := mixedInstance()
		f.services = carrierOfType(kube.ServiceTypeLoadBalancer)
		r := reconciler(t, f, "farcast-system", "farcast-apps")
		r.Period = cost.PeriodMonthly
		w := &world{t: t, record: record}
		if with {
			r.Public = &PublicSide{Records: w, Save: func(context.Context) error {
				t.Error("the kernel wrote the checkpoint for a site that is not there")
				return nil
			}}
		}
		for i := range 10 {
			rep, err := r.Reconcile(context.Background(), start.Add(time.Duration(i)*tick))
			if err != nil {
				t.Fatal(err)
			}
			if rep.Public != nil || rep.PublicChanged || r.PublicMustStop(rep) || r.lookEvery() != r.Interval {
				t.Fatalf("look %d has a public side: %+v", i, rep.Public)
			}
			s.reports = append(s.reports, fmt.Sprintf("%+v", rep))
			cms := &fakeConfigMaps{}
			if err := r.Save(context.Background(), NewConfigMapStore(cms)); err != nil {
				t.Fatal(err)
			}
			s.checkpoints = append(s.checkpoints, cms.cm.Data[checkpointKey])
		}
		s.calls = len(f.seen) + len(f.serviceHit) + len(f.metricsHit)
		return s, w.reads
	}
	without, _ := run(false, nil)
	with, _ := run(true, nil)
	for name, record := range map[string]*routes.Document{
		"no record": nil,
		// What `farcast kernel deploy` puts there.
		"the empty record": {Version: routes.Version},
	} {
		with, reads := run(true, record)
		if !slices.Equal(with.reports, without.reports) || !slices.Equal(with.checkpoints, without.checkpoints) {
			t.Errorf("%s: the reports or the checkpoints differ", name)
		}
		if with.calls != without.calls || reads != 10 {
			t.Errorf("%s: %d calls and %d reads of the record; want %d and one at each look", name, with.calls, reads, without.calls)
		}
	}

	// All that is new in the bytes says which rules this kernel knows.
	for _, cp := range with.checkpoints {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal([]byte(cp), &fields); err != nil {
			t.Fatal(err)
		}
		if string(fields["public_version"]) != "1" || string(fields["version"]) != "2" {
			t.Errorf("version %s, public_version %s", fields["version"], fields["public_version"])
		}
		for _, name := range []string{"public", "apps_level", "public_carrier", "confirmations_error"} {
			if strings.Contains(cp, `"`+name+`"`) {
				t.Errorf("the checkpoint holds %q: %s", name, cp)
			}
		}
		delete(fields, "public_version")
		if len(fields) != 4 {
			t.Errorf("the checkpoint holds %d fields, want version, ledger, last_reconcile and observed: %s", len(fields), cp)
		}
	}
}

// A record without a route is what stays behind after the last `publish rm`.
// `publish add` has not been here yet, or everything is taken down: no lease.
func TestARecordWithoutARouteGivesNoLease(t *testing.T) {
	w := newWorld(t, 100)
	e := w.add("a")
	w.look(0)
	if e.left() == 0 {
		t.Fatal("no lease while something is published")
	}
	w.record.Routes, w.record.Revision = nil, 9
	rep := w.look(tick)
	w.wantState(rep, "", "")
	if rep.Public.Revision != 9 {
		t.Errorf("the kernel reports revision %d of the record, which `publish rm` made 9", rep.Public.Revision)
	}
	if e.left() != 0 {
		t.Errorf("%d bytes may still be sent for a site that is not there", e.left())
	}
	// The kernel believes it when the entrance has said so.
	if rep = w.look(tick); rep.Public.Leased != 0 {
		t.Errorf("%d Pods have a lease", rep.Public.Leased)
	}
	if w.r.lookEvery() != tick {
		t.Error("its Pod still runs, so it is still asked")
	}
	w.remove(e)
	w.look(tick)
	w.r.Interval = MaxInterval
	if got := w.r.lookEvery(); got != MaxInterval {
		t.Errorf("a look every %v with nothing public, want the operator's interval", got)
	}

	// An instance that only ever had an empty record has nothing to say.
	other := newWorld(t, 100)
	empty := &routes.Document{Version: routes.Version}
	was := other.record
	other.record = empty
	if rep, err := other.r.Reconcile(context.Background(), noon); err != nil || rep.Public != nil {
		t.Errorf("got %+v, %v", rep.Public, err)
	}

	// The checkpoint was deleted while everything is closed. The record tells the
	// new one what was public, and it remembers that when the record goes too.
	other.record = was
	was.Routes, was.Revision = nil, 5
	if rep = other.look(tick); rep.Public.State != "" || rep.Public.Revision != 5 || len(rep.Public.Problems) != 0 || other.r.public.PublishedSince != was.Since {
		t.Errorf("%+v, since %q", rep.Public, other.r.public.PublishedSince)
	}
	other.record = empty
	other.wantProblem(other.look(tick), "somebody deleted it")
}

// The record of an instance that has published is lost, and `farcast kernel
// deploy` puts the empty one in its place. The kernel takes nothing from that
// one: no budget of $0 and no first revision.
func TestAnEmptyRecordInPlaceOfALostOne(t *testing.T) {
	for name, gone := range map[string]*routes.Document{"no record": nil, "the empty record": {Version: routes.Version}} {
		t.Run(name+", and the site was closed", func(t *testing.T) {
			w := newWorld(t, 100)
			w.look(0)
			w.spend(910) // over 90% of the limit
			w.wantState(w.look(tick), lease.Closed, StopReasonPublicLimit)
			was := w.record
			w.record = gone
			w.look(tick)
			// The operator's record comes back as it was, and opens nothing.
			w.r.Limit, w.record = 5000, was
			w.wantState(w.look(tick), lease.Closed, StopReasonPublicLimit)
		})
		t.Run(name+", and the entrance still sends", func(t *testing.T) {
			w := newWorld(t, 100)
			e := w.add("a")
			w.look(tick)
			w.look(tick)
			e.use(tenMbps / 2)
			w.record = gone
			w.look(tick)
			if a := w.r.Ledger.Accrued(); a.Traffic == 0 || a.TrafficAbove != 0 {
				t.Errorf("traffic %v, and %v of it above the budget; want all of it covered", a.Traffic, a.TrafficAbove)
			}
		})
	}
}

func TestALookIsNeverLaterThan30SecondsWhileSomethingIsPublished(t *testing.T) {
	w := newWorld(t, 100)
	for interval, want := range map[time.Duration]time.Duration{
		0: DefaultInterval, 10 * time.Second: 10 * time.Second, time.Minute: tick, MaxInterval: tick,
	} {
		w.r.Interval = interval
		w.look(tick)
		if got := w.r.lookEvery(); got != want {
			t.Errorf("with an interval of %v the next look comes after %v, want %v", interval, got, want)
		}
	}
	// Also when the record cannot be read: nobody said that the site is gone.
	w.rawErr = errors.New("away")
	w.look(tick)
	if got := w.r.lookEvery(); got > tick {
		t.Errorf("the next look comes after %v", got)
	}
}

// The order that everything else rests on. A kernel that dies after the write
// has allowed less than it wrote down, and never more.
func TestALeaseIsWrittenDownBeforeItIsGiven(t *testing.T) {
	w := newWorld(t, 100)
	e := w.add("a")
	e.onGrant = func(g lease.Grant) {
		cp := w.checkpoint()
		if cp.Public == nil || len(cp.Public.Pods) != 1 {
			t.Fatalf("a grant left the kernel and the checkpoint holds %+v", cp.Public)
		}
		p := cp.Public.Pods[0]
		if p.UID != "a" || p.Boot != g.Boot || p.Number != g.Number || p.High < g.Allowed || p.Until.Before(g.LiveUntil(w.clock.Now())) {
			t.Errorf("the grant %+v is not in the book %+v", g, p)
		}
		if cp.Observed.Public == nil || !cp.Observed.At.Equal(w.clock.Now()) {
			t.Error("the checkpoint is not of this look")
		}
	}
	rep := w.look(0)
	w.wantState(rep, lease.Open, "")
	if len(e.grants) != 1 || e.left() != tenMbps || rep.Public.Leased != 1 || rep.Public.Meter != "answers" {
		t.Fatalf("%d grants, %d bytes left, %+v; want five minutes at the record's speed", len(e.grants), e.left(), rep.Public)
	}
	if g := e.grants[0]; g.State != lease.Open || g.SpeedMbps != 10 || g.ValidForSeconds != 300 || g.Number != 1 {
		t.Errorf("the first grant is %+v", g)
	}

	// Without the write there is no grant, the book is as before, and the next
	// look tries again.
	e.use(tenMbps - 100*mib)
	before := w.book(e)
	w.saveErr = errors.New("the API server is away")
	rep = w.look(tick)
	if len(e.grants) != 1 {
		t.Fatal("a grant left the kernel and nothing was written down")
	}
	w.wantProblem(rep, "could not write its checkpoint")
	if after := w.book(e); after.High != before.High || after.Number != before.Number || !after.Until.Equal(before.Until) {
		t.Errorf("the book says %+v, and no grant was given since %+v", after, before)
	}
	w.saveErr = nil
	if w.look(tick); len(e.grants) != 2 || e.left() != tenMbps {
		t.Errorf("%d grants, %d left", len(e.grants), e.left())
	}

	// A write that took too long: the time that is written down would be over
	// before the grant is.
	e.use(tenMbps - 100*mib)
	w.onSave = func() { w.clock.Add(savingTime + time.Second) }
	rep = w.look(tick)
	if len(e.grants) != 2 {
		t.Error("a grant left the kernel later than its book counts it")
	}
	w.wantProblem(rep, "took so long")
	w.onSave = nil
	if w.look(tick); len(e.grants) != 3 {
		t.Error("the next look did not grant again")
	}
}

// The checkpoint is a ConfigMap, and every write of it is a line in the
// provider's audit log. So a lease is renewed when half of it is gone.
func TestALeaseIsRenewedWhenHalfOfItIsGone(t *testing.T) {
	w := newWorld(t, 100)
	e := w.add("a")
	w.look(0)
	for i := 1; i <= 5; i++ { // two and a half minutes, and nobody visits
		w.look(tick)
		if len(e.grants) != 1 {
			t.Fatalf("renewed after %v of 5 minutes", time.Duration(i)*tick)
		}
	}
	if w.look(tick); len(e.grants) != 2 || w.saves != 2 {
		t.Fatalf("%d grants and %d writes after three minutes, want 2 and 2", len(e.grants), w.saves)
	}

	e.use(tenMbps/2 - mib)
	if w.look(tick); len(e.grants) != 2 {
		t.Error("renewed with more than half of the bytes left")
	}
	e.use(2 * mib)
	if w.look(tick); len(e.grants) != 3 || e.left() != tenMbps {
		t.Errorf("%d grants, %d left; want a whole lease again", len(e.grants), e.left())
	}

	// A new speed does not wait for half of the old lease.
	w.record.Speed.TotalMbps = 2
	if w.look(tick); len(e.grants) != 4 || e.grants[3].SpeedMbps != 2 || e.left() != tenMbps/5 {
		t.Errorf("%d grants, %d left; want one at the new speed at once", len(e.grants), e.left())
	}
}

// Every byte is charged once, to the month, to the day and to the instance's
// ledger, at the higher of the two counts.
func TestTheHigherCountIsChargedOnce(t *testing.T) {
	w := newWorld(t, 100)
	e := w.add("a")
	w.look(0)
	want := func(rep Report, bytes uint64) {
		t.Helper()
		if rep.Public.MonthBytes != bytes || !near(rep.Public.MonthUSD, usd(bytes)) || !near(rep.Public.DayUSD, usd(bytes)) {
			t.Errorf("charged %d bytes, $%v in the month and $%v today; want %d and $%v",
				rep.Public.MonthBytes, rep.Public.MonthUSD, rep.Public.DayUSD, bytes, usd(bytes))
		}
		if !near(rep.Accrual.Traffic, usd(bytes)) {
			t.Errorf("the instance's ledger holds $%v of traffic, want $%v", rep.Accrual.Traffic, usd(bytes))
		}
	}
	sent := e.use(20 * mib)
	want(w.look(tick), sent)
	want(w.look(tick), sent)
	e.leak(5 * mib) // the machine's own answers, which only the meter sees
	want(w.look(tick), sent+5*mib)

	// The meter is behind: the entrance's count is the higher one.
	e.lieMeter = func(m *lease.Meter) { m.Sent = sent }
	more := e.use(30 * mib)
	want(w.look(tick), sent+more)
	e.lieMeter = nil
	want(w.look(tick), sent+more+5*mib)

	// A new process begins where the last write was, and charges the rest once.
	e.use(mib)
	w.start()
	want(w.look(tick), sent+more+5*mib+mib-mib%26)
}

// A Pod that is not there any more cannot be asked. It may have sent all it was
// allowed. When it was only thought to be gone, nothing is charged again.
func TestAPodThatIsGoneIsChargedWhatItWasStillAllowed(t *testing.T) {
	w := newWorld(t, 100)
	e := w.add("a")
	w.look(0)
	sent := e.use(20 * mib)
	w.look(tick)
	was := w.remove(e)
	unseen := e.use(50 * mib) // it still runs somewhere, under its lease

	rep := w.look(tick)
	if rep.Public.MonthBytes != tenMbps || rep.Public.Pods != 0 {
		t.Errorf("charged %d bytes of a lease of %d", rep.Public.MonthBytes, tenMbps)
	}
	if rep = w.look(tick); rep.Public.MonthBytes != tenMbps {
		t.Errorf("charged again: %d", rep.Public.MonthBytes)
	}

	w.cluster.byNS["farcast-system"] = append(w.cluster.byNS["farcast-system"], was)
	rep = w.look(tick)
	if rep.Public.MonthBytes != tenMbps || w.book(e).Taken != sent+unseen {
		t.Errorf("it came back and is charged %d for %d, want the %d from before", rep.Public.MonthBytes, w.book(e).Taken, tenMbps)
	}
	w.wantState(rep, lease.Open, "")
	// What it sends on top of that is charged.
	for range 3 {
		e.use(tenMbps)
		w.look(tick)
	}
	if got := w.look(tick); got.Public.MonthBytes != e.really {
		t.Errorf("charged %d, and it sent %d", got.Public.MonthBytes, e.really)
	}

	// A list that failed says nothing about anyone.
	w.cluster.nsErr = map[string]error{"farcast-system": errors.New("forbidden")}
	before := w.book(e)
	rep = w.look(tick)
	w.wantProblem(rep, "could not list the Pods")
	if after := w.book(e); !after.Gone.IsZero() || after.Charged != before.Charged {
		t.Error("a Pod was counted as gone because the cluster did not answer")
	}
	w.cluster.nsErr = nil

	// A Pod that ended is listed and gone all the same.
	w.change(e, func(p *kube.Pod) { p.Status.Phase = kube.PodFailed })
	w.look(tick)
	if b := w.book(e); b.Gone.IsZero() || b.Charged != b.possible() {
		t.Errorf("a Pod that failed: %+v", b)
	}
	// Its book is not kept for ever.
	for range 2*60 + 1 {
		w.look(tick)
	}
	if w.r.public.pod("a") != nil {
		t.Error("the book of a Pod that is long gone is still in the checkpoint")
	}
}

func TestOnlySoManyBooksOfGonePodsAreKept(t *testing.T) {
	w := newWorld(t, 100)
	for i := range maxGoneKept + 10 {
		e := w.add(fmt.Sprintf("p%02d", i))
		w.look(time.Second)
		w.remove(e)
	}
	w.look(time.Second)
	if n := len(w.r.public.Pods); n != maxGoneKept {
		t.Errorf("%d books, want %d", n, maxGoneKept)
	}
	if w.r.public.pod("p00") != nil || w.r.public.pod(fmt.Sprintf("p%02d", maxGoneKept+9)) == nil {
		t.Error("the oldest have to go first")
	}
}

// A restart of the entrance refills nothing and hides nothing.
func TestARestartOfTheEntrance(t *testing.T) {
	w := newWorld(t, 100)
	e := w.add("a")
	w.look(0)
	first := e.use(100 * mib)
	w.look(tick)
	between := e.use(40 * mib) // after the last look, and then the program ends
	e.restart()
	if e.left() != 0 {
		t.Fatal("setup: the lease outlived the program")
	}
	rep := w.look(tick)
	if rep.Public.MonthBytes != first+between {
		t.Errorf("charged %d, want the %d the meter counted", rep.Public.MonthBytes, first+between)
	}
	w.wantState(rep, lease.Open, "")
	if e.left() != tenMbps {
		t.Errorf("the new start has %d", e.left())
	}
	b := w.book(e)
	if b.Before != first || b.Base != 0 || b.Taken != 0 {
		t.Errorf("the book of the new start is %+v", b)
	}
	second := e.use(30 * mib)
	if rep = w.look(tick); rep.Public.MonthBytes != first+between+second {
		t.Errorf("charged %d, want %d", rep.Public.MonthBytes, first+between+second)
	}

	// The meter is silent while the entrance restarts, and then the Pod is
	// gone. Nobody knows what the earlier start did with the rest of its lease.
	e.meterSilent = true
	e.restart()
	w.look(tick)
	w.remove(e)
	rep = w.look(tick)
	if want := first + between + tenMbps; rep.Public.MonthBytes != want {
		t.Errorf("charged %d, want all that was allowed, %d", rep.Public.MonthBytes, want)
	}
}

// Kubernetes may rebuild a Pod's network, and then the meter begins at zero. With
// a new start of the entrance that is a new count. Without one it is no answer.
func TestAMeterThatBeginsAgain(t *testing.T) {
	w := newWorld(t, 100)
	e := w.add("a")
	w.look(0)
	first := e.use(100 * mib)
	w.look(tick)
	e.use(50 * mib)
	e.rebuild()
	e.leak(3 * mib) // the machine's own answers, in the new count alone
	rep := w.look(tick)
	// The meter cannot say any more what the rest of that lease was used for.
	if want := uint64(tenMbps + 3*mib); rep.Public.MonthBytes != want {
		t.Errorf("charged %d, want %d: %d and the rest of the lease", rep.Public.MonthBytes, want, first)
	}
	w.wantState(rep, lease.Open, "")
	more := e.use(100 * mib)
	if rep = w.look(tick); rep.Public.MonthBytes != tenMbps+3*mib+more {
		t.Errorf("charged %d, want %d", rep.Public.MonthBytes, tenMbps+3*mib+more)
	}

	// The network was rebuilt while the meter was silent, and only the look
	// after sees it. The entrance was seen to restart in between.
	e.meterSilent = true
	e.rebuild()
	w.look(tick)
	e.meterSilent = false
	if rep = w.look(tick); rep.Public.Meter != "answers" || e.left() == 0 {
		t.Errorf("the meter's new count is never accepted: %+v", rep.Public)
	}

	// The same start of the entrance and a lower count: this is no answer.
	e.use(300 * mib)
	w.look(tick)
	e.use(300 * mib)
	e.lieMeter = func(m *lease.Meter) { m.Sent = 5 }
	n := len(e.grants)
	rep = w.look(tick)
	w.wantProblem(rep, "the separate meter reported less than before")
	if len(e.grants) != n {
		t.Error("a new lease with a meter that counts backwards")
	}
	if rep.Public.Meter != "silent" || rep.Public.SilentSeconds != 60 {
		t.Errorf("the meter is %q for %v seconds; want the look with no answer and this one", rep.Public.Meter, rep.Public.SilentSeconds)
	}
	e.lieMeter = nil
	if w.look(tick); len(e.grants) != n+1 {
		t.Error("no new lease although the meter counts on")
	}
}

// A grant that got lost is sent again at once, with a new number, and allows
// nothing twice.
func TestALostGrant(t *testing.T) {
	w := newWorld(t, 100)
	e := w.add("a")
	e.grantLost = true
	rep := w.look(0)
	w.wantProblem(rep, "TechnoCore counts the lease it had just sent as given")
	if b := w.book(e); b.High != tenMbps || b.Number != 1 {
		t.Errorf("the book forgot a grant that may have arrived: %+v", b)
	}
	e.grantLost = false
	w.look(tick)
	if len(e.grants) != 1 || e.grants[0].Number != 2 || e.left() != tenMbps {
		t.Errorf("grants %+v; want the second one, at the next look", e.grants)
	}
	if w.look(tick); len(e.grants) != 1 {
		t.Error("granted again although the last one arrived")
	}

	// Only the answer is lost: the entrance has the lease and uses it.
	e.use(tenMbps - mib)
	e.answerLost = true
	w.look(tick)
	if len(e.grants) != 2 {
		t.Fatal("setup: no new lease")
	}
	used := e.use(100 * mib)
	e.answerLost = false
	rep = w.look(tick)
	w.wantState(rep, lease.Open, "")
	if got := w.book(e).Taken; got < used {
		t.Errorf("believed %d", got)
	}

	// It vanishes with a grant whose answer was lost: that is charged too.
	e.use(tenMbps)
	e.answerLost = true
	w.look(tick)
	high := w.book(e).High
	w.remove(e)
	if rep = w.look(tick); rep.Public.MonthBytes != high {
		t.Errorf("charged %d of the %d it was allowed", rep.Public.MonthBytes, high)
	}
}

// A lower lease can get lost like any other. Until a report shows that it has
// arrived, the entrance may use the higher one before it, and is not stopped for
// that.
func TestALowerLeaseThatGotLost(t *testing.T) {
	w := newWorld(t, 100)
	e := w.add("a")
	w.look(0)
	w.record.Speed.TotalMbps = 1
	e.grantLost = true
	w.look(tick)
	if b := w.book(e); b.Total != tenMbps/10 || b.High != tenMbps {
		t.Fatalf("the book says %+v; want the lower lease, and the higher one still possible", b)
	}
	e.use(tenMbps)
	w.wantState(w.look(tick), lease.Open, "")
	if e.really < tenMbps-26 {
		t.Fatal("setup: it did not use the first lease")
	}

	// Once the lower one has arrived, the higher one is over.
	e.grantLost = false
	w.look(tick)
	w.look(tick)
	if b := w.book(e); b.High != b.Total || b.High-b.Taken != tenMbps/10 {
		t.Errorf("the book says %+v", b)
	}
}

// What a kernel that lost its checkpoint finds is not a reason to stop: the Pod
// had its leases from the kernel before.
func TestAKernelWithoutItsCheckpoint(t *testing.T) {
	w := newWorld(t, 100)
	e := w.add("a")
	w.look(0)
	for range 12 {
		e.use(tenMbps)
		w.look(tick)
	}
	e.use(tenMbps / 2)
	sent := e.really
	if sent < 3*gib {
		t.Fatalf("setup: only %d sent", sent)
	}
	w.stored = &fakeConfigMaps{}
	w.start()
	e.use(100 * mib) // the old lease still runs
	rep := w.look(tick)
	w.wantState(rep, lease.Open, "")
	if rep.Public.MonthBytes != e.really {
		t.Errorf("charged %d, want the meter's whole count, %d", rep.Public.MonthBytes, e.really)
	}
	if e.left() != tenMbps {
		t.Errorf("it has %d left, want a new lease on top of what it took", e.left())
	}
	e.use(tenMbps)
	rep = w.look(tick)
	w.wantState(rep, lease.Open, "")
	if rep.Public.MonthBytes != e.really {
		t.Errorf("charged %d of %d", rep.Public.MonthBytes, e.really)
	}
}

// Two Pods run for a moment during an update. Each has a book of its own, and
// together they are allowed no more than is left.
func TestTwoPodsDuringAnUpdate(t *testing.T) {
	w := newWorld(t, 10*usd(tenMbps*26/10)) // a day is good for 2.6 leases
	old := w.add("a")
	w.look(0)
	old.use(tenMbps)
	w.look(tick)
	old.use(tenMbps / 2)
	next := w.add("b")
	w.look(tick)
	day := bytesFor(w.r.public.BudgetUSD / 10)
	if sum := old.really + old.left() + next.left(); sum > day || next.left() == 0 {
		t.Errorf("%d may be sent today, and %d are allowed; the new Pod has %d", day, sum, next.left())
	}
	w.end(old)
	n := len(old.grants)
	old.use(tenMbps)
	for range 3 {
		next.use(30 * mib)
		w.look(tick)
	}
	if len(old.grants) != n {
		t.Error("a Pod on its way out got a new lease")
	}
	w.remove(old)
	rep := w.look(tick)
	if rep.Public.Pods != 1 || rep.Public.MonthBytes < old.really+next.really {
		t.Errorf("%d Pods, charged %d of %d", rep.Public.Pods, rep.Public.MonthBytes, old.really+next.really)
	}
	if got, want := w.book(next).Charged, next.really; got != want {
		t.Errorf("the new Pod is charged %d, want its own %d", got, want)
	}
	w.wantState(rep, lease.Open, "")
}

// A Pod on its way out is asked until it is gone, and gets nothing new.
func TestAnEndingPodIsAskedAndGetsNoLease(t *testing.T) {
	w := newWorld(t, 100)
	e := w.add("a")
	w.look(0)
	w.end(e)
	sent := e.use(tenMbps)
	rep := w.look(tick)
	if len(e.grants) != 1 || rep.Public.MonthBytes != sent {
		t.Errorf("%d grants, charged %d of %d", len(e.grants), rep.Public.MonthBytes, sent)
	}
	// Its programs stop one after the other. That is no problem to report.
	e.silent, e.meterSilent = true, true
	if rep = w.look(tick); len(rep.Public.Problems) != 0 {
		t.Errorf("problems %q", rep.Public.Problems)
	}
}

func TestOnlyFourPodsAreAsked(t *testing.T) {
	w := newWorld(t, 100)
	var pods []*fakeEntrance
	for _, uid := range []string{"e", "d", "c", "b", "a"} {
		pods = append(pods, w.add(uid))
	}
	rep := w.look(0)
	for _, e := range pods {
		if got := e.left() > 0; got != (e.uid != "e") {
			t.Errorf("Pod %s has a lease: %v", e.uid, got)
		}
	}
	w.wantProblem(rep, "concourse-entrance-e is one more than the 4 Pods")
	if rep = w.look(tick); rep.Public.SilentSeconds != 30 {
		t.Errorf("a Pod nobody asks counts %v silent seconds, want 30", rep.Public.SilentSeconds)
	}
}

func TestAPodWithoutAPlainAddress(t *testing.T) {
	for address, good := range map[string]bool{
		"10.4.0.9": true, "fd00::9": true, "::ffff:10.4.0.9": true,
		"": false, "pod.site.example": false, "10.4.0.9:80": false, "fe80::1%eth0": false, "127.0.0.1": false,
		"0.0.0.0": false, "169.254.169.254": false, "224.0.0.1": false, "::1": false, "[fd00::9]": false,
	} {
		if _, ok := podAddress(address); ok != good {
			t.Errorf("%q: accepted %v", address, ok)
		}
	}
	w := newWorld(t, 100)
	e := w.add("a")
	w.change(e, func(p *kube.Pod) { p.Status.PodIP = "www.site.example" })
	rep := w.look(0)
	w.wantProblem(rep, "has no address that TechnoCore can call")
	if len(e.grants) != 0 || strings.Contains(strings.Join(rep.Public.Problems, " "), "site.example") {
		t.Errorf("%d grants, %q", len(e.grants), rep.Public.Problems)
	}
}

// Without its keys the kernel cannot ask anyone. It gives no lease, says so, and
// meters the instance as always. That is not the meter's silence.
func TestWithoutUsableKeysThereIsNoLease(t *testing.T) {
	read := func(name string) []byte {
		k := oneSetOfKeys()
		return map[string][]byte{"entrance.crt": k.EntranceCert, "meter.crt": k.MeterCert, "tls.crt": k.TechnoCoreCert, "tls.key": k.TechnoCoreKey}[name]
	}
	for name, change := range map[string]func(dir string) error{
		"none at all":        func(dir string) error { return os.RemoveAll(dir) },
		"no key":             func(dir string) error { return os.Remove(filepath.Join(dir, "tls.key")) },
		"half of a new pair": func(dir string) error { return os.WriteFile(filepath.Join(dir, "tls.crt"), read("meter.crt"), 0o600) },
		"half of a file": func(dir string) error {
			return os.WriteFile(filepath.Join(dir, "meter.crt"), read("meter.crt")[:200], 0o600)
		},
		"the entrance is its meter": func(dir string) error {
			return os.WriteFile(filepath.Join(dir, "meter.crt"), read("entrance.crt"), 0o600)
		},
	} {
		w := newWorld(t, 100)
		e := w.add("a")
		if err := change(w.keys); err != nil {
			t.Fatal(err)
		}
		w.look(0)
		rep := w.look(tick)
		w.wantProblem(rep, "no usable set of keys")
		if len(e.grants) != 0 || rep.Public.Meter != "" || rep.Public.SilentSeconds != 0 {
			t.Errorf("%s: %d grants, meter %q, %v silent seconds", name, len(e.grants), rep.Public.Meter, rep.Public.SilentSeconds)
		}
		if rep.Billed != tick || len(rep.Workloads) != 1 {
			t.Errorf("%s: the instance was not metered", name)
		}
		// They are read again at every look.
		if name != "none at all" {
			oneSetOfKeys().Write(t, w.keys)
			if w.look(tick); len(e.grants) != 1 {
				t.Errorf("%s: the new keys are not used", name)
			}
		}
	}
}

// A record that cannot be read gives no new lease and takes none back: nobody
// said that the site is gone. Its own error could name a hostname, so what is
// said is ours.
func TestARecordThatCannotBeRead(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		raw  string
		want string
	}{
		"no right to it":  {err: &kube.APIError{Status: kube.Status{Code: 403, Message: "www.site.example"}}, want: "no right to read"},
		"away":            {err: errors.New("www.site.example"), want: "could not read the route record"},
		"damaged":         {raw: `{"version":1,"revision":1,"routes":[{"hostname":"www.site.example"`, want: "is damaged"},
		"another version": {raw: `{"version":2}`, want: "newer farcast"},
	} {
		w := newWorld(t, 100)
		e := w.add("a")
		w.look(0)
		w.rawErr, w.raw = tc.err, tc.raw
		e.use(tenMbps * 3 / 4)
		rep := w.look(tick)
		w.wantProblem(rep, tc.want)
		w.wantState(rep, lease.Open, "")
		if len(e.grants) != 1 || e.left() == 0 {
			t.Errorf("%s: %d grants, %d left; want the lease it had and no new one", name, len(e.grants), e.left())
		}
		if rep.Public.MonthBytes != e.really {
			t.Errorf("%s: what was sent is not charged", name)
		}
		if got := fmt.Sprintf("%+v", *rep.Public); strings.Contains(got, "site.example") {
			t.Errorf("%s: a hostname is published: %s", name, got)
		}

		// A kernel that never read it says that it cannot, and nothing else.
		fresh := newWorld(t, 100)
		fresh.rawErr, fresh.raw = tc.err, tc.raw
		if rep := fresh.look(0); rep.Public.State != "" || len(rep.Public.Problems) != 1 {
			t.Errorf("%s: a new kernel publishes %+v", name, rep.Public)
		}
	}
}

// Hostnames are in the record, and must never be in a checkpoint, a label or an
// event. The provider keeps those.
func TestNoHostnameLeavesTheRecord(t *testing.T) {
	w := newWorld(t, 0.80)
	e := w.add("a")
	for range 8 {
		w.lookAndStop(tick)
		e.use(tenMbps)
	}
	if err := w.save(context.Background()); err != nil {
		t.Fatal(err)
	}
	text := w.storedText()
	for _, word := range []string{"site.example", "acme.example.org", "door_key"} {
		if strings.Contains(text, word) {
			t.Errorf("the checkpoint holds %q: %s", word, text)
		}
	}
	if !strings.Contains(text, "revision") {
		t.Error("guard: the public side is not in the checkpoint")
	}
}

// What `costs` and `world` read.
func TestThePublishedPublicSide(t *testing.T) {
	w := newWorld(t, 100)
	e := w.add("a")
	e.seen = 1
	w.record.Revision = 7
	w.record.Budget.Raised = 3
	w.look(0)
	sent := e.use(26 * mib)
	w.look(tick)
	if err := w.save(context.Background()); err != nil {
		t.Fatal(err)
	}
	cp := w.checkpoint()
	if cp.PublicVersion != PublicVersion {
		t.Errorf("public_version %d", cp.PublicVersion)
	}
	got := cp.Observed.Public
	want := PublicObservation{State: "open", Since: noon, Revision: 7, Raised: 3, EntranceRevision: 1,
		BudgetUSD: 100, Month: "2026-12", MonthUSD: got.MonthUSD, MonthBytes: sent, Day: "2026-12-05", DayUSD: got.MonthUSD,
		Pods: 1, Leased: 1, Meter: "answers", LeaseKeys: fingerprintOf(t, oneSetOfKeys())}
	if g, x := fmt.Sprintf("%+v", *got), fmt.Sprintf("%+v", want); g != x || !near(got.MonthUSD, usd(sent)) {
		t.Errorf("published %s\nwant      %s", g, x)
	}
}

// The state is restored also when the ledger is not: a budget month is not the
// ledger's period, and a new period must not refill the budget or open the site.
func TestThePublicSideOutlivesTheLedgersPeriod(t *testing.T) {
	w := newWorld(t, 100)
	e := w.add("a")
	w.r.Period = cost.PeriodDaily
	w.look(0)
	sent := e.use(100 * mib)
	w.look(tick)
	if err := w.save(context.Background()); err != nil {
		t.Fatal(err)
	}

	w.clock.Add(24 * time.Hour)
	from, to, err := cost.PeriodFor(w.clock.Now(), cost.PeriodDaily)
	if err != nil {
		t.Fatal(err)
	}
	ledger, err := cost.NewLedger(from, to)
	if err != nil {
		t.Fatal(err)
	}
	r := &Reconciler{Cluster: w.cluster, Ledger: ledger}
	if restored, err := r.Restore(context.Background(), NewConfigMapStore(w.stored)); err != nil || restored {
		t.Fatalf("setup: restored %v, %v", restored, err)
	}
	if r.public == nil || r.public.MonthBytes != sent || len(r.public.Pods) != 1 {
		t.Errorf("restored %+v", r.public)
	}

	for name, spoil := range map[string]func(*PublicLedger){
		"month":  func(g *PublicLedger) { g.MonthUSD = -1 },
		"day":    func(g *PublicLedger) { g.DayUSD = -1 },
		"silent": func(g *PublicLedger) { g.SilentSeconds = -1 },
	} {
		cp := w.checkpoint()
		spoil(cp.Public)
		if _, err := r.Restore(context.Background(), storeOf(cp)); !errors.Is(err, errPublicLedger) {
			t.Errorf("%s: a negative amount was restored: %v", name, err)
		}
	}
}

func TestTheEntranceIsNamedAsPlanckNamesIt(t *testing.T) {
	if EntranceName != translate.EntranceWorkload {
		t.Errorf("the kernel looks for %q, and the policies admit %q", EntranceName, translate.EntranceWorkload)
	}
}

func TestSumsStopAtTheEnd(t *testing.T) {
	const most = math.MaxUint64
	for _, tc := range [][3]uint64{{1, 2, 3}, {most, 1, most}, {1, most, most}, {most, most, most}, {most - 1, 1, most}, {0, 0, 0}} {
		if got := plus(tc[0], tc[1]); got != tc[2] {
			t.Errorf("%d + %d = %d", tc[0], tc[1], got)
		}
	}
	if less(1, 2) != 0 || less(5, 2) != 3 || less(most, 0) != most {
		t.Error("less")
	}
	if bytesFor(-1) != 0 || bytesFor(0) != 0 || bytesFor(usd(gib)) < gib-1 || bytesFor(usd(gib)) > gib {
		t.Errorf("bytesFor: %d", bytesFor(usd(gib)))
	}
}

// With the real clients, the keys as they lie on a disk, and TLS between the two.
func TestALeaseOverTheNetwork(t *testing.T) {
	w := newWorld(t, 100)
	keys := leasetest.NewKeys(t)
	keys.Write(t, w.keys)
	w.add("a")
	real := leasetest.Start(t, keys, w.clock)
	w.r.Public.dial = func(_ netip.Addr, k leaseKeys) (entranceCaller, meterCaller, error) {
		return dialLeaseAt(real.Entrance(), real.Meter(), k)
	}
	rep := w.look(0)
	w.wantState(rep, lease.Open, "")
	if real.Left() != tenMbps || len(rep.Public.Problems) != 0 {
		t.Fatalf("%d bytes left, %q", real.Left(), rep.Public.Problems)
	}
	if !real.Send(100 * mib) {
		t.Fatal("setup: nothing was sent")
	}
	real.Leak(mib)
	rep = w.look(tick)
	if want := lease.Charge(100*mib) + mib; rep.Public.MonthBytes != want || !near(rep.Accrual.Traffic, usd(want)) {
		t.Errorf("charged %d bytes and $%v, want %d", rep.Public.MonthBytes, rep.Accrual.Traffic, want)
	}

	// Another program at the Pod's address, with a certificate of its own.
	other := leasetest.Start(t, leasetest.NewKeys(t), w.clock)
	w.r.Public.dial = func(_ netip.Addr, k leaseKeys) (entranceCaller, meterCaller, error) {
		return dialLeaseAt(other.Entrance(), other.Meter(), k)
	}
	rep = w.look(tick)
	w.wantProblem(rep, "another certificate")
	if rep.Public.Meter != "silent" || len(other.Grants()) != 0 {
		t.Errorf("the meter %q, %d grants", rep.Public.Meter, len(other.Grants()))
	}

	other.Stop()
	rep = w.look(tick)
	w.wantProblem(rep, "cannot be reached")
	w.wantState(rep, lease.Open, "")

	// Without keys nobody is called.
	if _, _, err := dialLease(netip.MustParseAddr("10.4.0.9"), leaseKeys{}); !errors.Is(err, errNoLeaseKeys) {
		t.Errorf("a client without keys: %v", err)
	}
}
