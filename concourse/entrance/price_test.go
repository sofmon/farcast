package entrance

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"testing"
	"testing/synctest"
	"time"
)

// These are the ways in which a stranger can make the entrance send more than it
// counts, wait for longer than others, or keep something for nothing.

// TestSmallPieces: each is a packet of its own, however small it is.
func TestSmallPieces(t *testing.T) {
	set(t, func(s *scene) {
		visitor, door := s.enter("198.51.100.1")
		before := s.taken.Load()
		for range 1000 {
			visitor.say(t, []byte("x"))
			time.Sleep(time.Millisecond)
		}
		door.expect(t, bytes.Repeat([]byte("x"), 1000))
		if got := s.taken.Load() - before; got != 1000*(1+packet) {
			t.Errorf("a thousand pieces of one byte cost %d", got)
		}
	})
	// And they are held back like any others.
	set(t, func(s *scene) {
		s.server.SetSpeed(1)
		visitor, door := s.enter("198.51.100.1")
		go func() {
			for {
				if _, err := visitor.Write([]byte("x")); err != nil {
					return
				}
				time.Sleep(100 * time.Microsecond)
			}
		}()
		go func() { _, _ = io.Copy(io.Discard, door) }()
		before := s.taken.Load()
		time.Sleep(10 * time.Second)
		if got := s.taken.Load() - before; got > 650_000 {
			t.Errorf("one address cost %d bytes in 10 seconds, want 625,000", got)
		}
	})
}

// TestSmallPackets: a visitor who lets little into each packet pays for the
// headers.
func TestSmallPackets(t *testing.T) {
	for _, c := range []struct{ segment, want int }{
		{0, 0}, {65000, 0}, {1400, 0}, {1200, 0}, {536, 30 * header}, {36, 455 * header},
	} {
		v := &visitor{conn: &side{}, segment: c.segment}
		if got := v.size(v.conn, most) - most - packet; got != c.want {
			t.Errorf("with %d bytes in a packet, 16 KiB cost %d more, want %d", c.segment, got, c.want)
		}
		if got := v.size(&side{}, most) - most - packet; got != 0 {
			t.Errorf("the packets to the door are not the visitor's choice: %d", got)
		}
	}

	// The operating system says how much it is.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	out, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = out.Close() }()
	in, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = in.Close() }()
	if n := segment(in); n < 500 || n > 65535 {
		t.Errorf("a connection within this machine lets %d bytes into a packet", n)
	}
	if n := segment(&side{}); n != 0 {
		t.Errorf("a connection that nobody knows: %d", n)
	}
}

// TestTheGreetingWaitsBeforeTheDoor: the door has few places, and nobody may
// lose one there because our own line is long.
func TestTheGreetingWaitsBeforeTheDoor(t *testing.T) {
	set(t, func(s *scene) {
		s.server.pace.turn <- struct{}{} // somebody else is being served
		v := s.come("198.51.100.1")
		v.say(t, hello("site.example"))
		time.Sleep(time.Minute)
		if n := len(s.came()); n != 0 {
			t.Fatalf("%d connections wait at the door", n)
		}
		v.alive(t)
		<-s.server.pace.turn
		time.Sleep(10 * time.Millisecond)
		s.door().expect(t, hello("site.example"))
		if n := s.server.pace.turn; len(n) != 0 {
			t.Error("the turn was not given back")
		}
	})
}

// TestLargeOnesDoNotHoldUpSmallOnes: thirty strangers keep a large piece in the
// line all the time. Somebody with a small one waits for one slice of each.
func TestLargeOnesDoNotHoldUpSmallOnes(t *testing.T) {
	set(t, func(s *scene) {
		honest, door := s.enter("198.51.100.1")
		for i := range 30 {
			v, _ := s.enter(fmt.Sprintf("203.0.113.%d", i+1))
			go func() {
				for {
					if _, err := v.Write(make([]byte, 64<<10)); err != nil {
						return
					}
				}
			}()
		}
		s.mu.Lock()
		for _, d := range s.doors {
			if d != door {
				go func() { _, _ = io.Copy(io.Discard, d) }()
			}
		}
		s.mu.Unlock()
		s.server.SetSpeed(10)
		time.Sleep(10 * time.Second)
		began := time.Now()
		for range 10 {
			honest.say(t, []byte("a question"))
			door.expect(t, []byte("a question"))
		}
		// 30 slices of 2 KiB take 49 ms, and 30 whole pieces would take 393.
		if each := time.Since(began) / 10; each > 60*time.Millisecond {
			t.Errorf("a small piece waited %v", each)
		}
	})
}

// TestAttemptsCost: whoever waits for an application that is not there causes
// packets too.
func TestAttemptsCost(t *testing.T) {
	set(t, func(s *scene) {
		s.dial = func(context.Context, Destination, bool) error { return errors.New("no") }
		v := s.come("198.51.100.1")
		v.say(t, hello("site.example"))
		time.Sleep(11 * time.Second)
		v.over(t, "")
		if n := len(s.asked); n != 16 { // both ways at 0, 0.25, 0.75, 1.75, 3.75, 5.75, 7.75 and 9.75 seconds
			t.Errorf("it tried %d times", n)
		}
		if got := s.taken.Load(); got != int64(len(s.asked)*coming) {
			t.Errorf("%d attempts cost %d bytes", len(s.asked), got)
		}

		// Without a lease there is no attempt.
		s.empty.Store(true)
		before := len(s.asked)
		v = s.come("198.51.100.1")
		v.say(t, hello("site.example"))
		v.over(t, "")
		if len(s.asked) != before {
			t.Error("it looked for the door without a lease")
		}
	})
}

// TestTheEndCutsNobodyOff who still receives something, by their own slow line
// or because of our own speed.
func TestTheEndCutsNobodyOff(t *testing.T) {
	t.Run("a slow line", func(t *testing.T) {
		set(t, func(s *scene) {
			visitor, door := s.enter("198.51.100.1")
			go func() {
				_, _ = door.Write(make([]byte, 200<<10))
				_, _ = io.Copy(io.Discard, door)
			}()
			s.server.End(35 * time.Second)
			got := 0
			for {
				n, err := visitor.Read(make([]byte, 1200)) // 12 KB a second
				if got += n; err != nil {
					break
				}
				time.Sleep(100 * time.Millisecond)
			}
			if got != 200<<10 {
				t.Errorf("%d bytes of %d arrived", got, 200<<10)
			}
			_ = visitor.Close()
			if err := <-s.ended; err != nil {
				t.Error(err)
			}
			s.open()
		})
	})
	t.Run("our own speed", func(t *testing.T) {
		set(t, func(s *scene) {
			for i := range 90 {
				v, d := s.enter(fmt.Sprintf("203.0.113.%d", i+1))
				go func() { _, _ = io.Copy(io.Discard, v) }()
				go func() { _, _ = d.Write(make([]byte, 1<<20)) }()
			}
			s.server.SetSpeed(10)
			time.Sleep(3 * time.Second)
			s.server.End(35 * time.Second)
			time.Sleep(34 * time.Second)
			if n := s.places(); n != 90 {
				t.Errorf("%d of 90 downloads go on", n)
			}
			time.Sleep(2 * time.Second)
			if err := <-s.ended; err != nil {
				t.Error(err)
			}
			s.open()
		})
	})
}

// TestWaitingForUsIsNotIdle: when somebody has to give up a place, it is not one
// who only waits for our own speed, while others do nothing.
func TestWaitingForUsIsNotIdle(t *testing.T) {
	set(t, func(s *scene) {
		_, door := s.enter("198.51.100.1")
		waits := s.server.pace
		waits.turn <- struct{}{}
		door.say(t, []byte("a page"))
		time.Sleep(time.Second)
		var idle []*side
		<-waits.turn
		time.Sleep(time.Second)
		for range 15 {
			v, _ := s.enter("198.51.100.1")
			idle = append(idle, v)
		}
		waits.turn <- struct{}{}
		door.say(t, []byte("another page"))
		time.Sleep(3 * time.Minute) // longer than a quiet connection may stay
		if n := s.places(); n != 1 {
			t.Errorf("%d places are taken, want the one that waits for us", n)
		}
		<-waits.turn
		for _, v := range idle {
			v.over(t, "")
		}
	})
}

// TestWaitingForUsKeepsNoPlace: strangers could wait there for as long as they
// like.
func TestWaitingForUsKeepsNoPlace(t *testing.T) {
	set(t, func(s *scene) {
		first, door := s.enter("198.51.100.1")
		var others []*side
		for range 15 {
			v, _ := s.enter("198.51.100.1")
			others = append(others, v)
		}
		s.server.pace.turn <- struct{}{}
		door.say(t, []byte("a page"))
		time.Sleep(time.Second)
		for _, v := range others {
			v.say(t, []byte("a question"))
		}
		time.Sleep(time.Second)
		s.come("198.51.100.1")
		synctest.Wait()
		<-s.server.pace.turn
		first.over(t, "")
	})
}

// TestNothingStaysBehind of a connection that has lost its place.
func TestNothingStaysBehind(t *testing.T) {
	set(t, func(s *scene) {
		var all []*side
		for range 17 {
			v, d := s.enter("198.51.100.1")
			go func() { _, _ = d.Write(make([]byte, 1<<20)) }()
			time.Sleep(400 * time.Millisecond)
			all = append(all, v)
		}
		if n := s.places(); n != 16 {
			t.Errorf("%d places", n)
		}
		if n := all[0].Unread(); n != 0 {
			t.Errorf("the system still holds %d bytes for a connection without a place", n)
		}
	})
}

// Who is ended while it waits for its turn has sent nothing, so it takes no
// speed from the others either.
func TestWhatIsNotSentIsNotPaid(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New(Options{Cost: func(n uint64) uint64 { return n }})
		s.pace.set(1000)
		at := &address{pace: newPace()}
		at.pace.set(1000)
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		if s.wait(&visitor{from: at, context: ctx}, 100*slice) {
			t.Fatal("that took no time")
		}
		for _, p := range []*pace{s.pace, at.pace} {
			p.mu.Lock()
			if p.pay(time.Now()); p.owed > 0 {
				t.Errorf("%v bytes are owed for nothing", p.owed)
			}
			p.mu.Unlock()
		}
		if !s.wait(&visitor{from: at, context: t.Context()}, 100) {
			t.Error("the next one has to wait")
		}
	})
}
