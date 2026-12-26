package lease

import (
	"crypto/rand"
	"errors"
	"math"
	"sync"
	"time"
)

// Why a Holder did not accept a grant. The program that serves the lease port
// answers all of them the same way; they are apart for tests and for reading.
var (
	ErrOtherBoot = errors.New("lease: the grant is for another start of the visitors' entrance")
	ErrOldGrant  = errors.New("lease: a newer grant was accepted already")
)

// Holder keeps the entrance's lease. It is what stands between a byte and the
// network: the entrance asks Take before it sends, and sends only after a yes.
//
// A Holder lives as long as the process. It cannot be saved or filled from a
// file, because that would let a restart refill the allowance. All its methods
// may be called at the same time from many goroutines.
type Holder struct {
	boot  Boot
	clock func() time.Duration

	mu      sync.Mutex
	last    Grant         // the last grant accepted
	allowed uint64        // the total since boot, by the last grant that opened the site
	taken   uint64        // never above allowed
	until   time.Duration // on clock: from here on nothing may be sent
	seen    time.Duration // the latest time read from clock
}

// NewHolder begins with a new Boot, nothing taken and nothing allowed. Its
// clock is the machine's monotonic one, and no program can give it another: a
// clock that can be set would let a lease outlive its time. The tests of other
// packages use package leasetest.
func NewHolder() *Holder { return newHolder(monotonicClock()) }

func newHolder(clock func() time.Duration) *Holder {
	h := &Holder{clock: clock}
	for h.boot.IsZero() { // zero means "no start"
		_, _ = rand.Read(h.boot[:]) // never returns an error; without randomness the program ends
	}
	return h
}

// monotonicClock returns a clock that begins at zero now. It does not follow
// the machine's time of day, so setting that changes no lease.
func monotonicClock() func() time.Duration {
	start := time.Now()
	return func() time.Duration { return time.Since(start) }
}

// Boot is this start's name.
func (h *Holder) Boot() Boot { return h.boot }

// Charge is what sending n bytes costs the lease: the bytes and 4% more,
// rounded up, for the packet headers and resends that the entrance cannot see
// (decision 10). It is right for packets of the usual size. The entrance adds
// what smaller ones cost (see package entrance), because the separate meter may
// not see them (see package meter).
//
// It never wraps round: what costs more than a uint64 holds costs the highest
// one. A number that came from the other side may be that large.
func Charge(n uint64) uint64 {
	const perHeader = 25 // one byte in 25 is 4%
	extra := n / perHeader
	if n%perHeader != 0 {
		extra++
	}
	if n > math.MaxUint64-extra {
		return math.MaxUint64
	}
	return n + extra
}

// Take asks for permission to send n bytes, and counts them when the answer is
// yes. Ask before sending, for bytes to visitors and to the doors alike.
//
// It is all or nothing: with too little left for n it says no and counts
// nothing. The answer is no without a grant, after the grant has run out, when
// the allowance is used up, and while the site is resting or closed. Take(0)
// asks whether anything may be sent at all.
//
// There is no way to give bytes back. A write that failed may have sent some
// of them, and traffic is counted high on purpose.
func (h *Holder) Take(n int) bool {
	if n < 0 {
		return false
	}
	charge := Charge(uint64(n))
	h.mu.Lock()
	defer h.mu.Unlock()
	left := h.left()
	if left == 0 || charge > left {
		return false
	}
	h.taken += charge
	return true
}

// left is how much may still be taken now. h.mu is held.
func (h *Holder) left() uint64 {
	if now := h.now(); h.last.State != Open || now >= h.until {
		return 0
	}
	return h.allowed - h.taken
}

// now reads the clock. h.mu is held, so no two readings change places.
//
// The machine's monotonic clock never goes back. If one ever did, time read
// from it could make a lease last for ever, so the lease ends there and the
// next grant begins a new one. This is a second safeguard and no more: a step
// back is seen only against the last reading, and one between two readings
// passes unseen.
func (h *Holder) now() time.Duration {
	now := h.clock()
	if now < h.seen {
		h.until = now
	}
	h.seen = now
	return now
}

// Accept takes a grant from TechnoCore, or changes nothing.
//
// The same grant twice is not an error and changes nothing the second time,
// not even how long the lease lasts: TechnoCore may repeat one whose answer it
// lost. A grant with a lower number, or with the same number and other
// contents, is late or comes from a second kernel, and is refused.
//
// A newer grant always wins, also when it allows less, lasts shorter or is
// slower than the one before: it is what TechnoCore decided last, after the
// operator lowered the speed for example, or with little left of the day.
// Refusing it would leave the older and higher one in force. What was taken
// already stays taken, so a total below that means "no more", and not that the
// count goes back.
//
// A grant that closes the site always closes it, whatever else it says. It
// says nothing about the total, so the report keeps the one before, but none
// of it can be taken until a newer grant opens the site again.
func (h *Holder) Accept(g Grant) error {
	if wrong := g.check(); wrong != "" {
		return ErrMessage
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	switch {
	case g.Boot != h.boot:
		return ErrOtherBoot
	case g == h.last:
		return nil
	case g.Number <= h.last.Number:
		return ErrOldGrant
	}
	if g.State == Open {
		h.allowed = max(h.taken, g.Allowed) // left subtracts one from the other
		h.until = h.now() + g.validFor()
	}
	h.last = g
	return nil
}

// Status is what the entrance needs to know about its lease between two
// takes.
type Status struct {
	// State is what TechnoCore decided last, empty before the first grant.
	State State
	// Left is what may still be taken now, 0 when nothing may. With 0 the
	// entrance accepts no visitor.
	Left uint64
	// SpeedMbps is the speed for all visitors together, 0 while Left is 0.
	SpeedMbps uint64
}

// Status reads the lease without taking anything. It is a hint: only Take
// decides.
func (h *Holder) Status() Status {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := Status{State: h.last.State, Left: h.left()}
	if s.Left > 0 {
		s.SpeedMbps = h.last.SpeedMbps
	}
	return s
}

// Visits is what the entrance's program counts itself.
type Visits struct {
	Connections uint64 // visitors' connections accepted since the program started
	Refused     uint64 // and those turned away
	Revision    uint64 // the revision of the route record it works with, 0 before the first
}

// Report is the entrance's answer to TechnoCore.
func (h *Holder) Report(v Visits) Report {
	h.mu.Lock()
	defer h.mu.Unlock()
	return Report{
		Version:     Version,
		Boot:        h.boot,
		GrantNumber: h.last.Number,
		Taken:       h.taken,
		Allowed:     h.allowed,
		Connections: v.Connections,
		Refused:     v.Refused,
		Revision:    v.Revision,
	}
}
