package kernel

import (
	"context"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/concourse/lease"
	"github.com/sofmon/farcast/concourse/lease/leasetest"
)

const oldKeys = "still has the keys from before the last `farcast redeploy`"

// place is where the two programs of a Pod answer in these tests. One that is
// away gives no answer.
type place struct {
	entrance, meter         *leasetest.Pod
	entranceAway, meterAway bool
}

// overTheNetwork makes the kernel call real programs, with TLS between them and
// the keys as they lie on a disk.
func (w *world) overTheNetwork(at map[netip.Addr]*place) {
	w.r.Public.dial = func(ip netip.Addr, k leaseKeys) (entranceCaller, meterCaller, error) {
		p := at[ip]
		entrance, meter, err := dialLeaseAt(p.entrance.Entrance(), p.meter.Meter(), k)
		if p.entranceAway {
			entrance = nobody{}
		}
		if p.meterAway {
			meter = nobody{}
		}
		return entrance, meter, err
	}
}

// `redeploy` writes TechnoCore's new keys first and replaces the entrance after
// that. When the command stops in between, the site goes on for as long as this
// entrance lives.
func TestNewKeysCloseNoSite(t *testing.T) {
	w := newWorld(t, 100)
	before, after := leasetest.NewKeys(t), leasetest.NewKeys(t)
	before.Write(t, w.keys)
	first := leasetest.Start(t, before, w.clock)
	a := w.add("a")
	at := map[netip.Addr]*place{a.ip: {entrance: first, meter: first}}
	w.overTheNetwork(at)
	if rep := w.look(0); len(rep.Public.Problems) != 0 {
		t.Fatalf("problems %q", rep.Public.Problems)
	}

	after.Write(t, w.keys)
	// A look without an answer makes nobody a stranger.
	for _, away := range []place{{first, first, true, false}, {first, first, false, true}, {first, first, true, true}} {
		*at[a.ip] = away
		w.look(tick)
		*at[a.ip] = place{entrance: first, meter: first}
		if rep := w.look(tick); rep.Public.Meter != "answers" || rep.Public.Leased != 1 || len(rep.Public.Problems) != 1 || !strings.Contains(rep.Public.Problems[0], oldKeys) {
			t.Fatalf("after a look without an answer: %+v", rep.Public)
		}
	}
	silent := w.look(tick).Public.SilentSeconds
	for i := range 60 { // half an hour
		rep := w.look(tick)
		w.wantState(rep, lease.Open, "")
		if rep.Public.Leased != 1 || rep.Public.Meter != "answers" || rep.Public.SilentSeconds != silent || first.Left() == 0 {
			t.Fatalf("look %d: %+v", i, rep.Public)
		}
		if p := rep.Public.Problems; len(p) != 1 || !strings.Contains(p[0], oldKeys) {
			t.Fatalf("problems %q", p)
		}
	}

	// The command runs again. The new Pod has the new keys, and for a while both
	// serve. The old one ends and gives back what it had, as before.
	second := leasetest.Start(t, after, w.clock)
	b := w.add("b")
	at[b.ip] = &place{entrance: second, meter: second}
	rep := w.look(tick)
	if rep.Public.Leased != 2 || second.Left() == 0 || len(rep.Public.Problems) != 1 {
		t.Fatalf("with both: %+v", rep.Public)
	}
	grants := len(first.Grants())
	w.end(a)
	if rep = w.look(tick); len(rep.Public.Problems) != 0 || len(first.Grants()) != grants+1 || first.Left() >= tenMbps/2 {
		t.Errorf("the ending Pod got %d grants more and has %d bytes left, problems %q", len(first.Grants())-grants, first.Left(), rep.Public.Problems)
	}
	w.remove(a)
	w.look(tick)
	if _, there := w.r.keys.pods["a"]; there || len(w.r.keys.pods) != 1 {
		t.Errorf("the kernel still remembers a Pod that is gone: %v", w.r.keys.pods)
	}
}

// The old keys are for a Pod that has answered with them, and for nobody else.
// A key that leaked opens nothing on a new Pod.
func TestOldKeysOpenNoNewPod(t *testing.T) {
	w := newWorld(t, 100)
	before := leasetest.NewKeys(t)
	before.Write(t, w.keys)
	first, stranger := leasetest.Start(t, before, w.clock), leasetest.Start(t, before, w.clock)
	a, b := w.add("a"), w.add("b")
	// The second one is there before the new keys are, and has not answered yet.
	at := map[netip.Addr]*place{a.ip: {entrance: first, meter: first}, b.ip: {stranger, stranger, true, true}}
	w.overTheNetwork(at)
	w.look(0)
	leasetest.NewKeys(t).Write(t, w.keys)
	at[b.ip] = &place{entrance: stranger, meter: stranger}
	rep := w.look(tick)
	w.wantProblem(rep, "another certificate")
	if rep.Public.Leased != 1 || len(stranger.Grants()) != 0 || rep.Public.Meter != "silent" {
		t.Errorf("a new Pod with old keys: %d grants, %+v", len(stranger.Grants()), rep.Public)
	}

	// A kernel that starts again knows only what lies there.
	w.remove(b)
	w.start()
	w.overTheNetwork(at)
	grants := len(first.Grants())
	w.look(tick)
	if rep = w.look(tick); len(first.Grants()) != grants || rep.Public.Meter != "silent" {
		t.Errorf("after a restart: %d grants more, %+v", len(first.Grants())-grants, rep.Public)
	}
}

// The entrance starts again inside its Pod and reads the new keys. The meter
// beside it did not, and still has the old ones.
func TestOneProgramOfAPodHasNewKeys(t *testing.T) {
	for _, which := range []string{"entrance", "meter"} {
		t.Run(which, func(t *testing.T) {
			w := newWorld(t, 100)
			before, after := leasetest.NewKeys(t), leasetest.NewKeys(t)
			before.Write(t, w.keys)
			first, second := leasetest.Start(t, before, w.clock), leasetest.Start(t, after, w.clock)
			a := w.add("a")
			at := map[netip.Addr]*place{a.ip: {entrance: first, meter: first}}
			w.overTheNetwork(at)
			w.look(0)
			after.Write(t, w.keys)
			w.look(tick)
			if which == "entrance" {
				at[a.ip] = &place{entrance: second, meter: first}
			} else {
				at[a.ip] = &place{entrance: first, meter: second}
			}
			for i := range 30 {
				rep := w.look(tick)
				w.wantState(rep, lease.Open, "")
				if rep.Public.Leased != 1 || rep.Public.Meter != "answers" || len(rep.Public.Problems) != 1 || !strings.Contains(rep.Public.Problems[0], oldKeys) {
					t.Fatalf("look %d: %+v", i, rep.Public)
				}
			}
			if at[a.ip].entrance.Left() == 0 {
				t.Error("the entrance has no lease")
			}
			// The one with the old keys gives no answer for a while.
			at[a.ip].entranceAway, at[a.ip].meterAway = which == "meter", which == "entrance"
			w.look(tick)
			at[a.ip].entranceAway, at[a.ip].meterAway = false, false
			if rep := w.look(tick); rep.Public.Leased != 1 || rep.Public.Meter != "answers" || len(rep.Public.Problems) != 1 || !strings.Contains(rep.Public.Problems[0], oldKeys) {
				t.Errorf("after a look without an answer: %+v", rep.Public)
			}
			// Both have the new ones at last.
			at[a.ip] = &place{entrance: second, meter: second}
			if rep := w.look(tick); len(rep.Public.Problems) != 0 {
				t.Errorf("problems %q", rep.Public.Problems)
			}
		})
	}
}

// Only TechnoCore's own pair is new. The entrance shows the certificate that is
// expected and refuses TechnoCore's, so the refusal comes from the other side.
func TestANewPairOfTechnoCoreAlone(t *testing.T) {
	w := newWorld(t, 100)
	before, after := leasetest.NewKeys(t), leasetest.NewKeys(t)
	before.Write(t, w.keys)
	mixed := before
	mixed.TechnoCoreCert, mixed.TechnoCoreKey = after.TechnoCoreCert, after.TechnoCoreKey
	first, second := leasetest.Start(t, before, w.clock), leasetest.Start(t, mixed, w.clock)
	a := w.add("a")
	at := map[netip.Addr]*place{a.ip: {entrance: first, meter: first}}
	w.overTheNetwork(at)
	w.look(0)
	mixed.Write(t, w.keys)
	rep := w.look(tick)
	if rep.Public.Meter != "answers" || rep.Public.Leased != 1 {
		t.Errorf("%+v", rep.Public)
	}

	// Its programs start again and know that new pair and no other.
	at[a.ip] = &place{entrance: second, meter: second}
	if rep = w.look(tick); rep.Public.Meter != "answers" || rep.Public.Leased != 1 || len(rep.Public.Problems) != 0 {
		t.Errorf("%+v", rep.Public)
	}
}

// Keys that are unusable now take nothing from an entrance that works with the
// last ones, and the operator hears of it.
func TestUnusableKeysAfterGoodOnes(t *testing.T) {
	w := newWorld(t, 100)
	e := w.add("a")
	w.look(0)
	if err := os.WriteFile(filepath.Join(w.keys, "tls.crt"), []byte("no"), 0o600); err != nil {
		t.Fatal(err)
	}
	for range 30 {
		rep := w.look(tick)
		w.wantState(rep, lease.Open, "")
		w.wantProblem(rep, "goes on with the last ones")
		if len(rep.Public.Problems) != 1 || rep.Public.Leased != 1 {
			t.Fatalf("%+v", rep.Public)
		}
	}
	if e.left() == 0 {
		t.Error("the entrance has no lease")
	}
	w.start()
	w.wantProblem(w.look(tick), "no usable set of keys")
}

// `farcast publish` waits until the kernel has read its record, and until every
// entrance works with it. So the checkpoint says both at once.
func TestARevisionIsWrittenAtOnce(t *testing.T) {
	w := newWorld(t, 100)
	e := w.add("a")
	w.look(0)
	quiet := func(when string) {
		t.Helper()
		if rep := w.look(tick); rep.PublicChanged {
			t.Errorf("%s: something is still to be written", when)
		}
	}
	quiet("nothing happened")
	w.record.Revision++
	if rep := w.look(tick); !rep.PublicChanged || rep.Public.Revision != w.record.Revision {
		t.Errorf("a new record: to write %v, revision %d", rep.PublicChanged, rep.Public.Revision)
	}
	quiet("the record is known")
	e.seen = uint64(w.record.Revision)
	if rep := w.look(tick); !rep.PublicChanged || rep.Public.EntranceRevision != e.seen {
		t.Errorf("the entrance has read it: to write %v, revision %d", rep.PublicChanged, rep.Public.EntranceRevision)
	}
	quiet("the entrance is known")
}

// An entrance that is ending still has visitors, so its revision counts until
// its time is over. One that does not answer has read nothing, as far as anybody
// knows.
func TestTheRevisionOfAnEndingEntrance(t *testing.T) {
	w := newWorld(t, 100)
	a, b := w.add("a"), w.add("b")
	a.seen, b.seen = 1, 1
	w.record.Revision = 2
	w.look(0)
	b.seen = 2
	w.end(a)
	want := func(when string, d time.Duration, revision uint64) {
		t.Helper()
		if rep := w.look(d); rep.Public.EntranceRevision != revision {
			t.Errorf("%s: %d, want %d", when, rep.Public.EntranceRevision, revision)
		}
	}
	want("it is ending", 10*time.Second, 1)
	a.silent = true
	want("it does not answer", 10*time.Second, 0)
	want("its time is over, and it is still listed", timeToStop, 2)
	w.remove(a)
	want("it is gone", tick, 2)
}

// Somebody puts the earlier Secret back, while the Pod has had its keys all the
// time. Then nothing is old, and the kernel must not send the operator to run a
// command again.
func TestAnEarlierSetComesBack(t *testing.T) {
	w := newWorld(t, 100)
	before := leasetest.NewKeys(t)
	before.Write(t, w.keys)
	first := leasetest.Start(t, before, w.clock)
	a := w.add("a")
	w.overTheNetwork(map[netip.Addr]*place{a.ip: {entrance: first, meter: first}})
	w.look(0)
	leasetest.NewKeys(t).Write(t, w.keys)
	w.wantProblem(w.look(tick), oldKeys)
	before.Write(t, w.keys)
	for range 3 {
		if rep := w.look(tick); len(rep.Public.Problems) != 0 || rep.Public.Leased != 1 {
			t.Fatalf("after the earlier set came back: %+v", rep.Public)
		}
	}
}

// How many visitors came is shown, and how high the numbers are decides nothing.
func TestTheCountsOfVisitors(t *testing.T) {
	w := newWorld(t, 100)
	a, b := w.add("a"), w.add("b")
	said := func(e *fakeEntrance, connections, refused uint64) {
		e.lie = func(r *lease.Report) { r.Connections, r.Refused = connections, refused }
	}
	said(a, 7, 2)
	said(b, 30, 0)
	if rep := w.look(0); rep.Public.Connections != 37 || rep.Public.Refused != 2 {
		t.Errorf("%d and %d", rep.Public.Connections, rep.Public.Refused)
	}
	said(a, 1<<64-1, 1<<64-1)
	said(b, 30, 1)
	rep := w.look(tick)
	w.wantState(rep, lease.Open, "")
	if rep.Public.Connections != 1<<64-1 || rep.Public.Refused != 1<<64-1 {
		t.Errorf("a sum went around: %d and %d", rep.Public.Connections, rep.Public.Refused)
	}
	if err := w.save(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(w.checkpoint().Observed.Public.Connections); got != "18446744073709551615" {
		t.Errorf("the checkpoint says %s", got)
	}
}
