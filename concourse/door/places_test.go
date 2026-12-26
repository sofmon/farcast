package door

import (
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// line is a connection that does nothing, and says when it was closed.
type line struct {
	net.Conn
	closed atomic.Bool
	ending func()
}

func (l *line) Close() error {
	l.closed.Store(true)
	if l.ending != nil {
		l.ending()
	}
	return nil
}
func (l *line) Write(b []byte) (int, error) { return len(b), nil }

// counts says how many places are taken, and how many of those visitors have no
// request under way.
func (p *places) counts() (open, quiet int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for v := range p.all {
		if !v.quiet.IsZero() {
			quiet++
		}
	}
	return len(p.all), quiet
}

// longAgo moves everything the door waits for from v into the past.
func (v *visitor) longAgo(d time.Duration) {
	v.places.mu.Lock()
	defer v.places.mu.Unlock()
	for _, since := range []*time.Time{&v.quiet, &v.stuck, &v.full} {
		if !since.IsZero() {
			*since = since.Add(-d)
		}
	}
}

func TestTheOneWaitedForLongestGoes(t *testing.T) {
	const short = 20 * time.Millisecond // less than aMoment
	asks, rests := (*visitor).begins, (*visitor).ends
	stays := func(d time.Duration, do ...func(*visitor)) func(*visitor) {
		return func(v *visitor) {
			v.since = v.since.Add(-d)
			for _, f := range append(do, func(*visitor) {}) {
				f(v)
			}
		}
	}
	for what, c := range map[string]struct {
		// Three visitors, and what each has done. gone is the one who is ended
		// for the fourth, or 3 when the fourth is refused.
		do   [3]func(*visitor)
		gone int
	}{
		"nobody has said anything": {[3]func(*visitor){
			func(v *visitor) { v.longAgo(3 * time.Second) },
			func(v *visitor) { v.longAgo(5 * time.Second) },
			func(v *visitor) { v.longAgo(4 * time.Second) },
		}, 1},
		"a request spares one": {[3]func(*visitor){
			func(v *visitor) { v.longAgo(time.Minute); asks(v) },
			func(v *visitor) { v.longAgo(time.Second); asks(v); rests(v) },
			func(v *visitor) { v.longAgo(time.Second) },
		}, 2},
		// Somebody who has just come is still shaking hands.
		"the one who has just come stays": {[3]func(*visitor){stays(0), stays(2*aStay, asks), stays(aStay, asks)}, 1},
		// Without a rule for this, a slow page would keep every place for good.
		"all wait for the application": {[3]func(*visitor){asks, stays(time.Minute, asks), stays(time.Second, asks)}, 1},
		"somebody is here for long, and somebody else is waited for": {[3]func(*visitor){
			stays(time.Minute, asks), func(v *visitor) { asks(v); v.offers(); v.longAgo(2 * aMoment) }, asks,
		}, 1},
		"one of two requests is answered": {[3]func(*visitor){
			asks, func(v *visitor) { asks(v); asks(v); rests(v); v.longAgo(time.Minute) }, func(v *visitor) { asks(v); rests(v) },
		}, 2},
		"an answer that is not taken": {[3]func(*visitor){
			func(v *visitor) { v.longAgo(time.Second) },
			func(v *visitor) { asks(v); v.offers(); v.longAgo(2 * time.Second) },
			asks,
		}, 1},
		"an answer that is taken quickly": {[3]func(*visitor){
			stays(time.Minute, asks), func(v *visitor) { asks(v); v.offers(); v.longAgo(short) }, asks,
		}, 0},
		"an answer that was taken": {[3]func(*visitor){
			stays(time.Minute, asks), func(v *visitor) { asks(v); v.offers(); v.longAgo(time.Second); v.offered(true) }, asks,
		}, 0},
		"one of two answers moves": {[3]func(*visitor){
			func(v *visitor) { asks(v); v.offers(); v.longAgo(time.Second) },
			func(v *visitor) {
				asks(v)
				v.offers()
				v.offers()
				v.longAgo(2 * time.Second)
				v.offered(true)
			},
			asks,
		}, 0},
		// Whoever lets two answers lie in turn is not a new visitor each time.
		"one of two answers was given up": {[3]func(*visitor){
			func(v *visitor) { asks(v); v.offers(); v.longAgo(time.Second) },
			func(v *visitor) {
				asks(v)
				v.offers()
				v.offers()
				v.longAgo(2 * time.Second)
				v.offered(false)
			},
			asks,
		}, 1},
		// And whoever keeps the line busy with other messages takes no answer.
		"the line moves, and the answer does not": {[3]func(*visitor){
			asks,
			func(v *visitor) {
				asks(v)
				v.offers()
				v.longAgo(time.Second)
				_, _ = v.Write(nil)
			},
			asks,
		}, 1},
		"the line itself is full": {[3]func(*visitor){
			asks, asks, func(v *visitor) { asks(v); v.writes(time.Now(), 0); v.longAgo(time.Second) },
		}, 2},
	} {
		p := newPlaces(3)
		var lines []*line
		come := func() *visitor {
			lines = append(lines, &line{ending: func() {
				// The place is free before the connection is ended, or for a
				// moment two would have it.
				if open, _ := p.counts(); open != 3 {
					t.Errorf("%s: %d places are taken while one is ended", what, open)
				}
			}})
			return p.admit(lines[len(lines)-1])
		}
		three := [3]*visitor{come(), come(), come()}
		for i, do := range c.do {
			if !strings.Contains(what, "just come") {
				three[i].since = three[i].since.Add(-aStay)
			}
			do(three[i])
		}
		if fourth := come(); (fourth == nil) != (c.gone == 3) {
			t.Errorf("%s: the new one got a place: %v", what, fourth != nil)
		}
		for i, l := range lines[:3] {
			if l.closed.Load() != (i == c.gone) {
				t.Errorf("%s: number %d was ended: %v", what, i, l.closed.Load())
			}
		}
		if open, _ := p.counts(); open != 3 || p.ended.Load()+p.refused.Load() != 1 {
			t.Errorf("%s: %d places taken, %d ended, %d refused", what, open, p.ended.Load(), p.refused.Load())
		}
	}
}

// TestAPlaceIsGivenBackOnce, however often a connection is closed and whatever
// is still worked on for it.
func TestAPlaceIsGivenBackOnce(t *testing.T) {
	p := newPlaces(2)
	first, second := p.admit(&line{}), p.admit(&line{})
	_ = first.Close()
	_ = first.Close()
	first.begins()
	first.ends()
	if open, quiet := p.counts(); open != 1 || quiet != 1 {
		t.Errorf("%d places taken and %d quiet, want 1 and 1", open, quiet)
	}
	if p.admit(&line{}) == nil || p.ended.Load() != 0 || second.Conn.(*line).closed.Load() {
		t.Error("there was a free place, and nobody got it")
	}
}

func TestPlacesUnderACrowd(t *testing.T) {
	const most = 8
	p := newPlaces(most)
	var all sync.WaitGroup
	for range 200 {
		all.Go(func() {
			for range 50 {
				v := p.admit(&line{})
				if v == nil {
					continue
				}
				v.begins()
				v.offers()
				_, _ = v.Write(nil)
				if open, _ := p.counts(); open > most {
					t.Errorf("%d places taken", open)
				}
				v.offered(true)
				v.ends()
				_ = v.Close()
			}
		})
	}
	all.Wait()
	if open, _ := p.counts(); open != 0 {
		t.Errorf("everybody has left, and %d places are taken", open)
	}
}

// accepts is a listener that hands out connections with chosen addresses.
type accepts struct {
	net.Listener
	from []string
	all  []*addressed
}

type addressed struct {
	line
	from string
}

func (a *addressed) RemoteAddr() net.Addr {
	return net.TCPAddrFromAddrPort(netip.MustParseAddrPort(a.from))
}

func (a *accepts) Accept() (net.Conn, error) {
	if len(a.from) == 0 {
		return nil, io.EOF
	}
	c := &addressed{from: a.from[0]}
	a.from = a.from[1:]
	a.all = append(a.all, c)
	return c, nil
}

func TestThePodItselfIsNoVisitor(t *testing.T) {
	ln := &accepts{from: []string{
		"10.1.2.3:4000", "127.0.0.1:4000", "[::1]:4000", "[::ffff:10.1.2.3]:4000", "10.9.9.9:4000",
	}}
	d, err := New(Config{Pod: netip.MustParseAddr("10.1.2.3"), ApplicationPort: 8080})
	if err != nil {
		t.Fatal(err)
	}
	l := &listener{Listener: ln, places: newPlaces(1), own: d.ownPod}
	c, err := l.Accept()
	if err != nil || c.RemoteAddr().String() != "10.9.9.9:4000" {
		t.Fatalf("%v, %v", c, err)
	}
	for _, own := range ln.all[:4] {
		if !own.closed.Load() {
			t.Errorf("a connection from %s is still open", own.from)
		}
	}
	if open, _ := l.places.counts(); open != 1 || l.places.ended.Load() != 0 {
		t.Errorf("%d places taken, %d ended", open, l.places.ended.Load())
	}
	if _, err := l.Accept(); !errors.Is(err, io.EOF) {
		t.Errorf("the listener's own end came out as %v", err)
	}
}

// pair is a connection over loopback with small buffers, so that a write waits
// soon.
func pair(t *testing.T) (ours, theirs *net.TCPConn) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	c, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	s, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	ours, theirs = s.(*net.TCPConn), c.(*net.TCPConn)
	_ = ours.SetWriteBuffer(4 << 10)
	_ = theirs.SetReadBuffer(4 << 10)
	t.Cleanup(func() { _ = ours.Close(); _ = theirs.Close() })
	return ours, theirs
}

// TestLotsAreDrawn among those who came together, so that nobody has more of the
// places by being first, last or fast.
func TestLotsAreDrawn(t *testing.T) {
	const most, crowd, rounds = 4, 20, 4000
	var stayed [crowd]int
	for range rounds {
		p := newPlaces(most)
		p.lots.Stay = time.Hour
		var all [crowd]*visitor
		for i := range all {
			all[i] = p.admit(new(line))
		}
		in := 0
		for i, v := range all {
			if _, there := p.all[v]; there {
				stayed[i]++
				in++
			} else if v != nil && !v.Conn.(*line).closed.Load() {
				t.Fatal("somebody has no place, and the line is still open")
			}
		}
		if in != most || p.ended.Load()+p.refused.Load() != crowd-most {
			t.Fatalf("%d have a place, %d were ended and %d refused", in, p.ended.Load(), p.refused.Load())
		}
	}
	for i, n := range stayed {
		if want := rounds * most / crowd; n < want*8/10 || n > want*12/10 {
			t.Errorf("number %d of %d got a place %d times, want about %d", i+1, crowd, n, want)
		}
	}
}

// TestTheLineItself sees that it is full, and how much comes in meanwhile.
func TestTheLineItself(t *testing.T) {
	ours, theirs := pair(t)
	v := newPlaces(1).admit(ours)
	full := func() bool {
		v.places.mu.Lock()
		defer v.places.mu.Unlock()
		return !v.full.IsZero()
	}
	read := func(n int) error {
		if _, err := theirs.Write(make([]byte, n)); err != nil {
			t.Fatal(err)
		}
		_, err := io.ReadFull(v, make([]byte, n))
		return err
	}
	if err := read(2 * mostAhead); err != nil || full() {
		t.Fatalf("while the line takes everything: %v, full %v", err, full())
	}
	wrote := make(chan error, 1)
	const size = 1 << 20
	go func() { _, err := v.Write(make([]byte, size)); wrote <- err }()
	waitFor(t, "the line is full", full)
	if err := read(mostAhead); err != nil {
		t.Errorf("a little while the line is full: %v", err)
	}
	if err := read(1); !errors.Is(err, errTooMuch) {
		t.Errorf("more than that: %v", err)
	}
	// Whoever takes what the door has may send again.
	if _, err := io.ReadFull(theirs, make([]byte, size)); err != nil {
		t.Fatal(err)
	}
	if err := <-wrote; err != nil || full() || v.ahead != 0 {
		t.Errorf("%v, full %v, ahead %d", err, full(), v.ahead)
	}
}

func TestAVisitorWhoTakesNothing(t *testing.T) {
	ours, _ := pair(t)
	c := &steady{Conn: ours, patience: 100 * time.Millisecond}
	begin := time.Now()
	n, err := c.Write(make([]byte, 8<<20))
	if !errors.Is(err, os.ErrDeadlineExceeded) || n == 8<<20 {
		t.Errorf("wrote %d bytes to somebody who reads nothing, %v", n, err)
	}
	if took := time.Since(begin); took > 5*time.Second {
		t.Errorf("gave up after %s", took)
	}
}

// Slow is not the same as nothing. The whole takes many times the patience.
func TestAVisitorWhoIsSlow(t *testing.T) {
	ours, theirs := pair(t)
	c := &steady{Conn: ours, patience: 200 * time.Millisecond}
	const size = 384 << 10
	got := make(chan int, 1)
	go func() {
		total, piece := 0, make([]byte, 16<<10)
		for total < size {
			time.Sleep(40 * time.Millisecond)
			n, err := theirs.Read(piece)
			total += n
			if err != nil {
				break
			}
		}
		got <- total
	}()
	begin := time.Now()
	n, err := c.Write(make([]byte, size))
	if err != nil || n != size {
		t.Fatalf("wrote %d bytes after %s, %v", n, time.Since(begin), err)
	}
	if total := <-got; total != size {
		t.Errorf("%d bytes arrived", total)
	}
	if took := time.Since(begin); took < 2*c.patience {
		t.Skipf("the visitor was too fast to prove anything: %s", took)
	}
}

func TestTheServersOwnLimitCountsToo(t *testing.T) {
	ours, _ := pair(t)
	c := &steady{Conn: ours, patience: time.Minute}
	if err := c.SetWriteDeadline(time.Now().Add(50 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Write(make([]byte, 8<<20)); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("a limit set before the write: %v", err)
	}

	// The server ends a connection by a limit that has already passed, while
	// somebody is writing.
	if err := c.SetWriteDeadline(time.Time{}); err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(50*time.Millisecond, func() { _ = c.SetDeadline(time.Now()) })
	begin := time.Now()
	if _, err := c.Write(make([]byte, 8<<20)); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("a limit set during the write: %v", err)
	}
	if took := time.Since(begin); took > 10*time.Second {
		t.Errorf("the write ended after %s", took)
	}
}
