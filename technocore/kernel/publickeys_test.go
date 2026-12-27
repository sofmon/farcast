package kernel

import (
	"context"
	"encoding/json"
	"errors"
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
			since := w.look(tick).At
			if which == "entrance" {
				at[a.ip] = &place{entrance: second, meter: first}
			} else {
				at[a.ip] = &place{entrance: first, meter: second}
			}
			for i := range 30 {
				rep := w.look(tick)
				w.wantState(rep, lease.Open, "")
				if !rep.Public.OldKeysSince.Equal(since) || rep.Public.Leased != 1 || rep.Public.Meter != "answers" || len(rep.Public.Problems) != 1 || !strings.Contains(rep.Public.Problems[0], oldKeys) {
					t.Fatalf("look %d: %+v", i, rep.Public)
				}
			}
			if at[a.ip].entrance.Left() == 0 {
				t.Error("the entrance has no lease")
			}
			// The one with the old keys gives no answer for a while.
			at[a.ip].entranceAway, at[a.ip].meterAway = which == "meter", which == "entrance"
			if rep := w.look(tick); !rep.Public.OldKeysSince.Equal(since) {
				t.Errorf("without an answer: old keys since %v, want %v", rep.Public.OldKeysSince, since)
			}
			at[a.ip].entranceAway, at[a.ip].meterAway = false, false
			if rep := w.look(tick); rep.Public.Leased != 1 || rep.Public.Meter != "answers" || len(rep.Public.Problems) != 1 || !strings.Contains(rep.Public.Problems[0], oldKeys) {
				t.Errorf("after a look without an answer: %+v", rep.Public)
			}
			// Both have the new ones at last.
			half := *at[a.ip]
			at[a.ip] = &place{entrance: second, meter: second}
			if rep := w.look(tick); len(rep.Public.Problems) != 0 || !rep.Public.OldKeysSince.IsZero() {
				t.Errorf("problems %q, old keys since %v", rep.Public.Problems, rep.Public.OldKeysSince)
			}

			// To a kernel that starts now, the half with the old keys is a stranger.
			if err := w.save(context.Background()); err != nil {
				t.Fatal(err)
			}
			at[a.ip] = &half
			w.start()
			w.overTheNetwork(at)
			if rep := w.look(tick); !rep.Public.OldKeysSince.Equal(rep.At) {
				t.Errorf("after a restart: old keys since %v, want %v", rep.Public.OldKeysSince, rep.At)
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

// fingerprintOf is what farcast works out from the keys that it wrote.
func fingerprintOf(t testing.TB, k leasetest.Keys) string {
	t.Helper()
	var all []lease.Certificate
	for _, raw := range [][]byte{k.TechnoCoreCert, k.EntranceCert, k.MeterCert} {
		c, err := lease.ParseCertificate(raw)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, c)
	}
	return lease.Fingerprint(all[0], all[1], all[2])
}

// `farcast redeploy` replaces the entrance only once the kernel says that it
// works with the new keys. A kernel without usable ones says that too: a missing
// field alone means that the kernel is older than the field.
func TestTheKernelSaysWhichKeysItWorksWith(t *testing.T) {
	w := newWorld(t, 100) // without a Pod, because a new lease writes the checkpoint too
	want := func(when, keys string, atOnce bool) Report {
		t.Helper()
		rep := w.look(tick)
		if rep.Public.LeaseKeys != keys || rep.PublicChanged != atOnce {
			t.Errorf("%s: %q, to write %v; want %q, %v", when, rep.Public.LeaseKeys, rep.PublicChanged, keys, atOnce)
		}
		return rep
	}
	w.look(0)
	first := fingerprintOf(t, oneSetOfKeys())
	want("the first set", first, false)

	after := leasetest.NewKeys(t)
	after.Write(t, w.keys)
	want("a new set", fingerprintOf(t, after), true)
	want("the same one", fingerprintOf(t, after), false)

	// Files that cannot be used change nothing, so the kernel still says what it
	// works with.
	if err := os.WriteFile(filepath.Join(w.keys, "meter.crt"), []byte("no"), 0o600); err != nil {
		t.Fatal(err)
	}
	w.wantProblem(want("unusable files", fingerprintOf(t, after), false), "goes on with the last ones")

	// One that starts again has nothing, and says so at once.
	if err := w.save(context.Background()); err != nil {
		t.Fatal(err)
	}
	w.start()
	w.wantProblem(want("after a restart", NoLeaseKeys, true), "has no usable set of keys")
	// A field that is missing would send the operator to `farcast kernel deploy`,
	// which cannot help. So its name and this word stay as they are.
	if err := w.save(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := storedPublic(t, w)["lease_keys"]; got != "none" {
		t.Errorf("without keys the checkpoint says %v", got)
	}
	want("still none", NoLeaseKeys, false)
	after.Write(t, w.keys)
	want("the set is whole again", fingerprintOf(t, after), true)
	if err := w.save(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := storedPublic(t, w)["lease_keys"]; got != fingerprintOf(t, after) {
		t.Errorf("with keys the checkpoint says %v", got)
	}
}

// storedPublic is what the checkpoint says about the public side, by the names
// that `farcast` reads.
func storedPublic(t *testing.T, w *world) map[string]any {
	t.Helper()
	var cp struct {
		Observed struct {
			Public map[string]any `json:"public"`
		} `json:"observed"`
	}
	if err := json.Unmarshal([]byte(w.stored.cm.Data[CheckpointKey()]), &cp); err != nil || cp.Observed.Public == nil {
		t.Fatalf("%v: %s", err, w.storedText())
	}
	return cp.Observed.Public
}

// An instance on which nothing is public gets no field: `redeploy` waits for
// nothing there.
func TestNoKeysAreNamedWhileNothingIsPublic(t *testing.T) {
	w := newWorld(t, 100)
	w.look(0)
	w.record.Routes = nil
	w.record.Revision++
	if rep := w.look(tick); rep.Public.LeaseKeys != "" || len(rep.Public.Problems) != 0 {
		t.Errorf("%+v", rep.Public)
	}
	if err := w.save(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got, there := storedPublic(t, w)["lease_keys"]; there {
		t.Errorf("the checkpoint says %v", got)
	}
}

// A `redeploy` that ends half way leaves an entrance that only the running
// kernel can still reach. Nothing else about the site looks wrong.
func TestSinceWhenAnEntranceHasOldKeys(t *testing.T) {
	w := newWorld(t, 100)
	before, after := leasetest.NewKeys(t), leasetest.NewKeys(t)
	before.Write(t, w.keys)
	first, second := leasetest.Start(t, before, w.clock), leasetest.Start(t, after, w.clock)
	a := w.add("a")
	at := map[netip.Addr]*place{a.ip: {entrance: first, meter: first}}
	w.overTheNetwork(at)
	want := func(when string, rep Report, since time.Time) {
		t.Helper()
		if !rep.Public.OldKeysSince.Equal(since) {
			t.Errorf("%s: %v, want %v", when, rep.Public.OldKeysSince, since)
		}
	}
	want("at first", w.look(0), time.Time{})
	want("a minute later", w.look(tick), time.Time{})

	after.Write(t, w.keys)
	rep := w.look(tick)
	since := rep.At
	want("new keys", rep, since)
	want("later", w.look(tick), since)
	*at[a.ip] = place{first, first, true, true}
	want("it does not answer", w.look(tick), since)
	w.cluster.nsErr = map[string]error{"farcast-system": errors.New("forbidden")}
	want("nobody could list the Pods", w.look(tick), since)
	w.cluster.nsErr = nil

	// The kernel starts again, in the next month. The Pod does not answer at
	// first, and is a stranger then. All that is since the same moment.
	if err := w.save(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got, _ := storedPublic(t, w)["old_keys_since"].(string); got != since.Format(time.RFC3339Nano) {
		t.Errorf("the checkpoint says %q, want %v", got, since)
	}
	w.start()
	w.overTheNetwork(at)
	want("after a restart, without an answer", w.look(time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC).Sub(w.clock.Now())), since)
	*at[a.ip] = place{entrance: first, meter: first}
	rep = w.look(tick)
	want("after a restart", rep, since)
	if rep.Public.Meter != "silent" {
		t.Errorf("guard: the meter %s", rep.Public.Meter)
	}

	// The command runs again. Until the old Pod is on its way out, its keys count.
	b := w.add("b")
	at[b.ip] = &place{entrance: second, meter: second}
	want("both run", w.look(tick), since)
	w.end(a)
	want("the old one is ending", w.look(tick), time.Time{})
	w.remove(a)
	want("it is gone", w.look(tick), time.Time{})

	// The next one never says anything. What the one before had is not its fault.
	leasetest.NewKeys(t).Write(t, w.keys)
	rep = w.look(tick)
	want("new keys again", rep, rep.At)
	c := w.add("c")
	at[c.ip] = &place{second, second, true, true}
	w.remove(b)
	want("only one without an answer is left", w.look(tick), time.Time{})
}

// One that has never answered says nothing about its keys. A kernel without any
// cannot say anything about them either.
func TestAnEntranceThatDoesNotAnswerHasNoOldKeys(t *testing.T) {
	w := newWorld(t, 100)
	w.add("a").silent = true
	w.look(0)
	if rep := w.look(tick); !rep.Public.OldKeysSince.IsZero() {
		t.Errorf("it does not answer: %v", rep.Public.OldKeysSince)
	}
	if err := os.Remove(filepath.Join(w.keys, "tls.key")); err != nil {
		t.Fatal(err)
	}
	w.start()
	if rep := w.look(tick); !rep.Public.OldKeysSince.IsZero() || rep.Public.LeaseKeys != NoLeaseKeys {
		t.Errorf("no keys: %+v", rep.Public)
	}
}
