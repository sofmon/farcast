package leasetest

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sofmon/farcast/concourse/lease"
)

var start = time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

// asked is a Pod and TechnoCore's two real clients, made from the files that
// the kernel mounts.
type asked struct {
	*Pod
	keys     Keys
	clock    *Clock
	entrance *lease.EntranceClient
	meter    *lease.MeterClient
}

func ask(t *testing.T) asked {
	t.Helper()
	keys, clock, dir := NewKeys(t), NewClock(start), t.TempDir()
	keys.Write(t, dir)
	read := func(name string) []byte {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	certificate := func(name string) lease.Certificate {
		c, err := lease.ParseCertificate(read(name))
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	own, err := lease.ParseKeyPair(read("tls.crt"), read("tls.key"))
	if err != nil {
		t.Fatal(err)
	}
	a := asked{Pod: Start(t, keys, clock), keys: keys, clock: clock}
	if a.entrance, err = lease.NewEntranceClient(a.Entrance(), own, certificate("entrance.crt")); err != nil {
		t.Fatal(err)
	}
	if a.meter, err = lease.NewMeterClient(a.Meter(), own, certificate("meter.crt")); err != nil {
		t.Fatal(err)
	}
	return a
}

func (a asked) report(t *testing.T) lease.Report {
	t.Helper()
	r, err := a.entrance.Report(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func (a asked) sent(t *testing.T) uint64 {
	t.Helper()
	m, err := a.meter.Meter(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return m.Sent
}

func opening(r lease.Report, allowed, seconds uint64) lease.Grant {
	g := r.NextGrant()
	g.State, g.Allowed, g.ValidForSeconds, g.SpeedMbps = lease.Open, allowed, seconds, 10
	return g
}

func (a asked) mustGrant(t *testing.T, g lease.Grant) lease.Report {
	t.Helper()
	r, err := a.entrance.Grant(t.Context(), g)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestAnHonestPod(t *testing.T) {
	a := ask(t)
	if a.Send(1) || a.Left() != 0 {
		t.Fatal("a byte left before the first grant")
	}
	g := opening(a.report(t), 1040, 300)
	if r := a.mustGrant(t, g); r.Allowed != 1040 || r.GrantNumber != 1 {
		t.Errorf("got %+v", r)
	}
	if !a.Send(500) || a.Send(501) || a.Left() != 520 {
		t.Errorf("%d left, want 520", a.Left())
	}
	if r := a.report(t); r.Taken != 520 || a.sent(t) != 520 {
		t.Errorf("the entrance counts %d and the meter %d, want 520", r.Taken, a.sent(t))
	}

	// The test's clock alone ends a grant, and a repeated one gives no time.
	a.clock.Add(300*time.Second - 1)
	if !a.Send(1) {
		t.Error("refused while the grant still ran")
	}
	a.mustGrant(t, g)
	a.clock.Add(1)
	if a.Send(1) || a.Left() != 0 {
		t.Error("the grant lasted longer than it says")
	}

	a.mustGrant(t, opening(a.report(t), 2080, 300))
	closing := a.report(t).NextGrant()
	closing.State = lease.Closed
	a.mustGrant(t, closing)
	if a.Send(1) || a.Left() != 0 {
		t.Error("a closed site sent something")
	}
	if got := a.Grants(); len(got) != 3 || got[0] != g || got[2] != closing {
		t.Errorf("got %+v", got)
	}
	late := g
	late.ValidForSeconds++
	for _, old := range []lease.Grant{g, late} {
		if _, err := a.entrance.Grant(t.Context(), old); !errors.Is(err, lease.ErrRefused) {
			t.Errorf("an old grant: got %v", err)
		}
	}
	sameNumber := closing
	sameNumber.ValidForSeconds++
	if _, err := a.entrance.Grant(t.Context(), sameNumber); !errors.Is(err, lease.ErrRefused) {
		t.Errorf("another grant with the same number: got %v", err)
	}
}

// The real clock must not end a grant that the test's clock still runs.
func TestAShortGrantLastsAsLongAsTheTestSays(t *testing.T) {
	a := ask(t)
	a.mustGrant(t, opening(a.report(t), 1040, 1))
	time.Sleep(1100 * time.Millisecond)
	if !a.Send(1) {
		t.Error("the machine's clock ended it")
	}
	a.clock.Add(time.Second)
	if a.Send(1) {
		t.Error("the test's clock did not")
	}
}

func TestARestart(t *testing.T) {
	a := ask(t)
	before := a.report(t)
	g := opening(before, 1040, 300)
	a.mustGrant(t, g)
	if !a.Send(500) {
		t.Fatal("refused")
	}
	a.Restart()
	r := a.report(t)
	if r.Boot == before.Boot || r.Taken != 0 || r.Allowed != 0 || r.GrantNumber != 0 {
		t.Errorf("the new start reports %+v", r)
	}
	if a.sent(t) != 520 {
		t.Errorf("the meter counts %d, want the 520 from before", a.sent(t))
	}
	if _, err := a.entrance.Grant(t.Context(), g); !errors.Is(err, lease.ErrRefused) || a.Send(1) {
		t.Errorf("the grant from before the restart: got %v", err)
	}
}

func TestEachFault(t *testing.T) {
	a := ask(t)
	g := opening(a.report(t), 1040, 300)

	a.Set(Faults{GrantLost: true})
	if _, err := a.entrance.Grant(t.Context(), g); !errors.Is(err, lease.ErrNoAnswer) || a.Left() != 0 {
		t.Errorf("a lost grant: got %v", err)
	}
	a.Set(Faults{AnswerLost: true})
	if _, err := a.entrance.Grant(t.Context(), g); !errors.Is(err, lease.ErrNoAnswer) || a.Left() != 1040 {
		t.Errorf("a lost answer: got %v, %d left", err, a.Left())
	}
	a.Set(Faults{EntranceSilent: true})
	if _, err := a.entrance.Report(t.Context()); !errors.Is(err, lease.ErrNoAnswer) {
		t.Errorf("a silent entrance: got %v", err)
	}
	a.sent(t) // the meter still answers
	a.Set(Faults{MeterSilent: true})
	if _, err := a.meter.Meter(t.Context()); !errors.Is(err, lease.ErrNoAnswer) {
		t.Errorf("a silent meter: got %v", err)
	}

	a.Set(Faults{
		Report: func(r *lease.Report) { r.Taken, r.Revision = math.MaxUint64, 7 },
		Meter:  func(m *lease.Meter) { m.Sent = math.MaxUint64 },
	})
	if r := a.report(t); r.Taken != math.MaxUint64 || r.Revision != 7 || r.GrantNumber != 1 {
		t.Errorf("a lie: got %+v", r)
	}
	if a.sent(t) != math.MaxUint64 {
		t.Error("the meter did not lie")
	}

	a.Set(Faults{})
	a.Leak(1 << 30)
	if r := a.report(t); r.Taken != 0 || a.sent(t) != 1<<30 {
		t.Errorf("a leak: the entrance counts %d and the meter %d", r.Taken, a.sent(t))
	}

	a.Stop()
	if _, err := a.entrance.Report(t.Context()); !errors.Is(err, lease.ErrUnreachable) {
		t.Errorf("a Pod that is gone: got %v", err)
	}
	if _, err := a.meter.Meter(t.Context()); !errors.Is(err, lease.ErrUnreachable) {
		t.Errorf("a Pod that is gone: got %v", err)
	}
}

// A kernel test with the wrong files must fail here as it would in a cluster.
func TestThePodAnswersOnlyItsOwnTechnoCore(t *testing.T) {
	a := ask(t)
	other := NewKeys(t)
	own, err := lease.ParseKeyPair(other.TechnoCoreCert, other.TechnoCoreKey)
	if err != nil {
		t.Fatal(err)
	}
	right, err := lease.ParseCertificate(a.keys.EntranceCert)
	if err != nil {
		t.Fatal(err)
	}
	c, err := lease.NewEntranceClient(a.Entrance(), own, right)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Report(t.Context()); !errors.Is(err, lease.ErrOwnCertificate) {
		t.Errorf("got %v", err)
	}
}
