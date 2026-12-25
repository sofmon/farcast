package lease

import (
	"errors"
	"math"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// testClock is a clock a test moves by hand, also the wrong way.
type testClock struct{ now atomic.Int64 }

func (c *testClock) read() time.Duration   { return time.Duration(c.now.Load()) }
func (c *testClock) add(d time.Duration)   { c.now.Add(int64(d)) }
func newTestHolder() (*Holder, *testClock) { c := new(testClock); return newHolder(c.read), c }
func (h *Holder) mustAccept(t *testing.T, g Grant) {
	t.Helper()
	if err := h.Accept(g); err != nil {
		t.Fatalf("the grant was refused: %v", err)
	}
}

// open is the grant that answers the holder's own report.
func open(h *Holder, allowed uint64) Grant {
	g := h.Report(Visits{}).NextGrant()
	g.State, g.Allowed, g.ValidForSeconds, g.SpeedMbps = Open, allowed, 300, 10
	return g
}

func closing(h *Holder, state State) Grant {
	g := h.Report(Visits{}).NextGrant()
	g.State = state
	return g
}

func taken(h *Holder) uint64 { return h.Report(Visits{}).Taken }

func TestWithoutAGrantNothingLeaves(t *testing.T) {
	h, clock := newTestHolder()
	for range 3 {
		for _, n := range []int{0, 1, 1000, math.MaxInt} {
			if h.Take(n) {
				t.Fatalf("Take(%d) said yes with no grant", n)
			}
		}
		clock.add(time.Hour)
	}
	if s := h.Status(); s != (Status{}) {
		t.Errorf("got %+v", s)
	}
	r := h.Report(Visits{})
	if r.Taken != 0 || r.Allowed != 0 || r.GrantNumber != 0 || r.Boot.IsZero() {
		t.Errorf("got %+v", r)
	}
}

func TestTakeCountsTheHeadersAndStopsAtTheAllowance(t *testing.T) {
	h, _ := newTestHolder()
	h.mustAccept(t, open(h, 1040))
	if s := h.Status(); s.Left != 1040 || s.SpeedMbps != 10 || s.State != Open {
		t.Errorf("got %+v", s)
	}
	if h.Take(1001) {
		t.Error("1001 bytes cost 1042 and were let through under 1040")
	}
	if taken(h) != 0 {
		t.Error("a no was counted")
	}
	if !h.Take(500) || taken(h) != 520 {
		t.Errorf("500 bytes counted as %d, want 520", taken(h))
	}
	if !h.Take(500) || taken(h) != 1040 {
		t.Errorf("counted %d, want 1040", taken(h))
	}
	for _, n := range []int{0, 1, -1} {
		if h.Take(n) {
			t.Errorf("Take(%d) said yes with the allowance used up", n)
		}
	}
	if s := h.Status(); s.Left != 0 || s.SpeedMbps != 0 || s.State != Open {
		t.Errorf("got %+v", s)
	}
}

func TestTakeRefusesANumberThatWrapsRound(t *testing.T) {
	h, _ := newTestHolder()
	h.mustAccept(t, open(h, math.MaxUint64)) // the largest allowance there is
	for _, n := range []int{-1, math.MinInt} {
		if h.Take(n) {
			t.Errorf("Take(%d) said yes", n)
		}
	}
	if taken(h) != 0 {
		t.Errorf("%d counted", taken(h))
	}
	if !h.Take(math.MaxInt) || h.Take(math.MaxInt) || taken(h) != Charge(math.MaxInt) {
		t.Errorf("%d counted", taken(h))
	}
}

func TestCharge(t *testing.T) {
	const most = math.MaxUint64
	// The largest number whose charge still fits, by the plain rule.
	const last = most / 26 * 25
	for n, want := range map[uint64]uint64{
		0: 0, 1: 2, 25: 26, 26: 28, 100: 104, 1000: 1040, math.MaxInt64: math.MaxInt64 + math.MaxInt64/25 + 1,
		last: last / 25 * 26, last + 25: most, most / 2 * 2: most, most: most,
	} {
		if got := Charge(n); got != want {
			t.Errorf("Charge(%d) = %d, want %d", n, got, want)
		}
	}
}

func TestAGrantRunsOut(t *testing.T) {
	h, clock := newTestHolder()
	clock.add(time.Hour)
	h.mustAccept(t, open(h, 1000))
	clock.add(300*time.Second - 1)
	if !h.Take(10) {
		t.Fatal("refused while the grant still ran")
	}
	clock.add(1)
	if h.Take(1) || h.Take(0) || h.Status().Left != 0 {
		t.Error("the grant lasted longer than its five minutes")
	}
	// The next one opens it again, with what is left and no more.
	h.mustAccept(t, open(h, 1000))
	if got := h.Status().Left; got != 1000-Charge(10) {
		t.Errorf("%d left", got)
	}
}

// A grant whose time is zero is one that has run out.
func TestAGrantForNoTimeAllowsNothing(t *testing.T) {
	h, _ := newTestHolder()
	g := open(h, 1000)
	g.ValidForSeconds = 0
	h.mustAccept(t, g)
	if h.Take(1) {
		t.Error("said yes")
	}
}

// The second safeguard: a clock that is not monotonic after all, and jumps
// after it was read. A jump back between two readings cannot be seen, which is
// why NewHolder takes no clock.
func TestAClockThatJumpsNeverExtendsTheLease(t *testing.T) {
	for name, jump := range map[string]time.Duration{"back": -4 * time.Minute, "far back": -240 * time.Hour, "forward": 6 * time.Minute} {
		t.Run(name, func(t *testing.T) {
			h, clock := newTestHolder()
			clock.add(time.Hour)
			h.mustAccept(t, open(h, 1000))
			clock.add(4*time.Minute + 59*time.Second)
			if !h.Take(1) {
				t.Fatal("refused while the grant still ran")
			}
			clock.add(jump)
			for range 1000 {
				if h.Take(1) {
					t.Fatal("the lease outlived its five minutes")
				}
				clock.add(time.Second)
			}
			h.mustAccept(t, open(h, 1000))
			if !h.Take(1) {
				t.Error("a new grant did not open it again")
			}
		})
	}
}

func TestMonotonicClock(t *testing.T) {
	clock := monotonicClock()
	last := clock()
	if last < 0 || last > time.Minute {
		t.Fatalf("it begins at %s", last)
	}
	for range 10_000 {
		now := clock()
		if now < last {
			t.Fatalf("it went back from %s to %s", last, now)
		}
		last = now
	}
	h := NewHolder() // no clock to give it: a program could pass a wrong one
	h.mustAccept(t, open(h, 1000))
	if !h.Take(1) {
		t.Error("a holder with the real clock said no")
	}
}

func TestAnOlderGrantChangesNothing(t *testing.T) {
	h, clock := newTestHolder()
	first := open(h, 1000)
	h.mustAccept(t, first)
	second := open(h, 3000)
	h.mustAccept(t, second)
	h.Take(100)
	before, status := h.Report(Visits{}), h.Status()
	clock.add(4 * time.Minute)

	older := first
	higher := first
	higher.Allowed = 1 << 40
	closed := first
	closed.State = Closed
	sameNumber := second
	sameNumber.Allowed++
	sameNumberClosed := second
	sameNumberClosed.State = Closed
	for name, g := range map[string]Grant{
		"older": older, "older and higher": higher, "older and closing": closed,
		"the same number, higher": sameNumber, "the same number, closing": sameNumberClosed,
	} {
		if err := h.Accept(g); !errors.Is(err, ErrOldGrant) {
			t.Errorf("%s: got %v", name, err)
		}
	}
	if after := h.Report(Visits{}); after != before {
		t.Errorf("the report changed\n from %+v\n   to %+v", before, after)
	}
	if after := h.Status(); after != status {
		t.Errorf("the lease changed from %+v to %+v", status, after)
	}
	clock.add(time.Minute)
	if h.Take(1) {
		t.Error("an older grant made the lease last longer")
	}
}

// TechnoCore repeats a grant when it lost the answer.
func TestTheSameGrantTwiceGivesNoByteAndNoTimeTwice(t *testing.T) {
	h, clock := newTestHolder()
	g := open(h, 1040)
	h.mustAccept(t, g)
	if !h.Take(500) {
		t.Fatal("refused")
	}
	clock.add(4 * time.Minute)
	h.mustAccept(t, g)
	if got := h.Status().Left; got != 520 {
		t.Errorf("%d left after the grant was repeated, want 520", got)
	}
	if h.Take(501) {
		t.Error("the repeated grant gave bytes a second time")
	}
	clock.add(time.Minute)
	if h.Take(1) {
		t.Error("the repeated grant gave time a second time")
	}
}

// The newest grant is what TechnoCore decided last. It wins also when it
// allows less, lasts shorter and is slower.
func TestANewerGrantWinsAlsoDownwards(t *testing.T) {
	h, clock := newTestHolder()
	h.mustAccept(t, open(h, 10_000))
	if !h.Take(100) {
		t.Fatal("refused")
	}
	g := open(h, 1040)
	g.ValidForSeconds, g.SpeedMbps = 60, 1
	h.mustAccept(t, g)
	if r := h.Report(Visits{}); r.Allowed != 1040 || r.Taken != 104 || r.GrantNumber != 2 {
		t.Errorf("got %+v", r)
	}
	if s := h.Status(); s != (Status{State: Open, Left: 936, SpeedMbps: 1}) {
		t.Errorf("got %+v", s)
	}
	if h.Take(1000) {
		t.Error("the older and higher total is still in force")
	}
	clock.add(time.Minute)
	if h.Take(1) {
		t.Error("the older and longer time is still in force")
	}
}

// A total below what was taken means "no more". The count does not go back,
// and nothing wraps round.
func TestATotalBelowWhatWasTakenAllowsNothingMore(t *testing.T) {
	h, _ := newTestHolder()
	h.mustAccept(t, open(h, 1000))
	if !h.Take(500) {
		t.Fatal("refused")
	}
	for _, allowed := range []uint64{519, 0} {
		h.mustAccept(t, open(h, allowed))
		if h.Take(0) || h.Take(1) || h.Status().Left != 0 {
			t.Errorf("%d allowed after 520 were taken, and %d are left", allowed, h.Status().Left)
		}
		if r := h.Report(Visits{}); r.Allowed != 520 || r.Taken != 520 {
			t.Errorf("got %+v", r)
		}
	}
	h.mustAccept(t, open(h, 624))
	if !h.Take(100) || h.Take(1) {
		t.Error("the next grant counts from another total")
	}
}

// The operator lowers the speed, and the allowance for five minutes shrinks
// with it. The kernel here keeps its own books and follows the contract's
// rule: what was taken, and enough for five minutes more at the speed of now.
func TestALoweredSpeedKeepsTheSiteOpen(t *testing.T) {
	h, clock := newTestHolder()
	const perLook = 1 << 20
	for look := range 240 { // two hours, a look every 30 seconds
		speed := uint64(100)
		if look >= 20 {
			speed = 1
		}
		g := open(h, taken(h)+speed*1_000_000/8*300)
		g.SpeedMbps = speed
		h.mustAccept(t, g)
		if s := h.Status(); s.SpeedMbps != speed || s.Left != speed*1_000_000/8*300 {
			t.Fatalf("look %d: got %+v at %d Mbps", look, s, speed)
		}
		if !h.Take(perLook) {
			t.Fatalf("look %d: the site is dark", look)
		}
		clock.add(30 * time.Second)
	}
}

func TestAClosingGrantAlwaysCloses(t *testing.T) {
	for _, state := range []State{Resting, Closed} {
		h, _ := newTestHolder()
		opened := open(h, 1000)
		h.mustAccept(t, opened)
		h.Take(100)
		h.mustAccept(t, closing(h, state)) // it says nothing about the total
		if h.Take(1) || h.Take(0) {
			t.Fatalf("%s: said yes", state)
		}
		if s := h.Status(); s != (Status{State: state}) {
			t.Errorf("%s: got %+v", state, s)
		}
		r := h.Report(Visits{})
		if r.Allowed != 1000 || r.Taken != 104 || r.GrantNumber != 2 {
			t.Errorf("%s: the report lost the total: %+v", state, r)
		}
		if err := h.Accept(opened); !errors.Is(err, ErrOldGrant) || h.Take(1) {
			t.Errorf("%s: the grant from before opened it again: %v", state, err)
		}
		h.mustAccept(t, open(h, 1000))
		if got := h.Status().Left; got != 896 {
			t.Errorf("%s: %d left after it opened again, want 896", state, got)
		}
	}
}

// A closing grant may carry a large number by mistake. It allows nothing, also
// later.
func TestAClosingGrantAllowsNothingLater(t *testing.T) {
	h, _ := newTestHolder()
	g := closing(h, Closed)
	g.Allowed, g.ValidForSeconds, g.SpeedMbps = 1<<40, 300, 10
	h.mustAccept(t, g)
	if r := h.Report(Visits{}); r.Allowed != 0 || h.Take(1) {
		t.Errorf("got %+v", r)
	}
}

func TestAGrantForAnotherStartIsRefused(t *testing.T) {
	h, _ := newTestHolder()
	g := open(h, 1000)
	g.Boot[0]++
	if err := h.Accept(g); !errors.Is(err, ErrOtherBoot) || h.Take(1) {
		t.Errorf("got %v", err)
	}
	bad := open(h, 1000)
	bad.ValidForSeconds = 601
	if err := h.Accept(bad); !errors.Is(err, ErrMessage) || h.Take(1) {
		t.Errorf("a grant that was never decoded: got %v", err)
	}
}

// Many visitors at once, one allowance: what is let through and what is
// counted must agree to the byte. Run with -race.
func TestManyGoroutinesShareOneAllowance(t *testing.T) {
	const allowance = 1 << 20
	h, clock := newTestHolder()
	h.mustAccept(t, open(h, allowance/2))
	repeated, last := open(h, allowance/2), open(h, allowance)
	last.Number++

	var through atomic.Uint64
	var all sync.WaitGroup
	for i := range 64 {
		all.Go(func() {
			random := rand.New(rand.NewPCG(1, uint64(i)))
			for no := 0; no < 50; {
				n := random.IntN(1500)
				if h.Take(n) {
					through.Add(Charge(uint64(n)))
				} else {
					no++
				}
				if i%8 == 0 {
					_ = h.Accept(repeated)
					h.Status()
					h.Report(Visits{})
				}
				if i == 1 && no == 10 {
					_ = h.Accept(last)
				}
			}
		})
	}
	all.Wait()
	r := h.Report(Visits{})
	if through.Load() != r.Taken || r.Taken > allowance || r.Allowed != allowance {
		t.Errorf("%d bytes let through, report %+v", through.Load(), r)
	}
	clock.add(5 * time.Minute)
	if h.Take(1) {
		t.Error("open after its time")
	}
}

// A long random life, held against the rule in its simplest words: a byte
// leaves only under the newest accepted grant, while that is open and has not
// run out, and never more in total than it says.
func TestARandomLifeKeepsTheRule(t *testing.T) {
	for seed := range uint64(200) {
		random := rand.New(rand.NewPCG(seed, 2))
		h, clock := newTestHolder()
		var newest Grant // by the rule
		var end time.Duration
		var allowed, sum uint64
		var old []Grant
		for range 500 {
			switch random.IntN(6) {
			case 0: // TechnoCore, with more or with less than before
				g := open(h, sum+uint64(random.IntN(5000)))
				if random.IntN(4) == 0 {
					g.Allowed = uint64(random.IntN(int(sum) + 1))
				}
				g.ValidForSeconds = uint64(random.IntN(600))
				if random.IntN(4) == 0 {
					g.State = []State{Resting, Closed}[random.IntN(2)]
				}
				h.mustAccept(t, g)
				newest, old = g, append(old, g)
				if g.State == Open {
					allowed, end = g.Allowed, clock.read()+g.validFor()
				}
			case 1: // something late, or for another start
				if len(old) > 0 {
					g := old[random.IntN(len(old))]
					if random.IntN(2) == 0 {
						g.Allowed += 1 << 30
					}
					_ = h.Accept(g)
				}
				g := open(h, 1<<40)
				g.Boot[3]++
				_ = h.Accept(g)
			case 2:
				clock.add(time.Duration(random.IntN(200)) * time.Second)
			default:
				n := random.IntN(2000)
				want := newest.State == Open && clock.read() < end && sum < allowed && sum+Charge(uint64(n)) <= allowed
				if got := h.Take(n); got != want {
					t.Fatalf("seed %d: Take(%d) = %v, want %v", seed, n, got, want)
				}
				if want {
					sum += Charge(uint64(n))
				}
			}
			if taken(h) != sum {
				t.Fatalf("seed %d: %d counted, want %d", seed, taken(h), sum)
			}
		}
	}
}
