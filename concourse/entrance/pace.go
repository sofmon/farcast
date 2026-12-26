package entrance

import (
	"context"
	"sync"
	"time"
)

// ahead is how much a measure can save up while nobody uses it, as a time at its
// speed.
const ahead = 0.25 // seconds

// slice is how much one turn is worth. A large piece needs several turns, so it
// does not hold up others for longer than a small one does.
const slice = 2 << 10

// pace is a measure of speed. Whoever wants to send waits for its turn, and
// then until everything that was sent before is paid for.
type pace struct {
	turn chan struct{} // those who wait get it in the order they came

	mu    sync.Mutex
	speed float64 // bytes a second. With 0 nobody gets through
	owed  float64 // bytes. Below 0 it is what was saved up
	at    time.Time
}

func newPace() *pace { return &pace{turn: make(chan struct{}, 1), at: time.Now()} }

// set changes the speed.
func (p *pace) set(speed float64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pay(time.Now())
	p.speed = speed
}

// pay lets time pass. p.mu is held.
func (p *pace) pay(now time.Time) {
	if passed := now.Sub(p.at).Seconds(); passed > 0 {
		p.owed = max(p.owed-passed*p.speed, -ahead*p.speed)
		p.at = now
	}
}

func (p *pace) inDebt(now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pay(now)
	return p.owed > 0
}

// enter waits for the turn and for the debt. After a yes the caller has the
// turn until it calls leave.
func (p *pace) enter(ctx context.Context) bool {
	select {
	case p.turn <- struct{}{}:
	case <-ctx.Done():
		return false
	}
	for {
		wait := p.debt()
		if wait == 0 {
			return true
		}
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			<-p.turn
			return false
		}
	}
}

// debt is how long to wait before looking again, or 0. It is never long: a debt
// is at most one slice.
func (p *pace) debt() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pay(time.Now())
	switch {
	case p.speed <= 0:
		return 250 * time.Millisecond // TechnoCore may allow something soon
	case p.owed <= 0:
		return 0
	}
	return time.Duration(p.owed/p.speed*float64(time.Second)) + time.Microsecond
}

// leave books what is sent now, and lets the next one have its turn.
func (p *pace) leave(cost uint64) {
	p.mu.Lock()
	p.owed += float64(cost)
	p.mu.Unlock()
	<-p.turn
}

// back takes back what was booked for something that is not sent after all.
func (p *pace) back(cost uint64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.owed -= float64(cost)
}

// wait keeps to the speed of a visitor's address and to that of all visitors.
// It returns true when n bytes may be sent.
func (s *Server) wait(v *visitor, n int) bool {
	v.waits.Add(1)
	defer v.waits.Add(-1)
	booked := uint64(0)
	for cost := s.options.Cost(uint64(n)); booked < cost; {
		part := min(cost-booked, slice)
		if !s.turn(v, part) {
			v.from.pace.back(booked)
			s.pace.back(booked)
			return false
		}
		booked += part
	}
	return true
}

// turn waits for one turn. While it waits at the measure for all, it keeps its
// turn at its own address. So one address has one slice at a time in the line
// for all, however many connections it has, and those who wait there are served
// address by address.
func (s *Server) turn(v *visitor, cost uint64) bool {
	if !v.from.pace.enter(v.context) {
		return false
	}
	if !s.pace.enter(v.context) {
		v.from.pace.leave(0)
		return false
	}
	s.pace.leave(cost)
	v.from.pace.leave(cost)
	return true
}
