package entrance

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// These are moments in which two things happen at once, or shortly after each
// other. A change to the code gets most easily lost here.

// TestLotsAreDrawnWithinAnAddress: who comes from elsewhere at the same moment
// takes nobody's chance.
func TestLotsAreDrawnWithinAnAddress(t *testing.T) {
	set(t, func(s *scene) {
		stayed := 0
		for range 10 {
			var crowd []*side
			for i := range 64 {
				for j := range 5 {
					s.come(fmt.Sprintf("203.0.113.%d", 1+(5*i+j)/16))
				}
				crowd = append(crowd, s.come("198.51.100.1"))
			}
			for _, v := range crowd[48:] {
				_ = v.SetReadDeadline(time.Now().Add(time.Millisecond))
				if _, err := v.Read(make([]byte, 1)); errors.Is(err, os.ErrDeadlineExceeded) {
					stayed++
				}
			}
			time.Sleep(6 * time.Second) // all of them are too slow with their greeting
		}
		if stayed < 20 || stayed > 60 {
			t.Errorf("of the last ones, %d of 160 have a place, want about 40", stayed)
		}
	})
}

// TestWhoIsDoneGoesFirst: a connection that only waits for the visitor's own
// goodbye is worth less than one that says nothing yet.
func TestWhoIsDoneGoesFirst(t *testing.T) {
	set(t, func(s *scene) {
		var silent []*side
		for range 15 {
			silent = append(silent, s.come("198.51.100.1"))
		}
		time.Sleep(time.Second)
		done, door := s.enter("198.51.100.1")
		door.say(t, []byte("the last words"))
		_ = door.Close()
		done.expect(t, []byte("the last words"))
		time.Sleep(400 * time.Millisecond)
		if n := s.places(); n != 16 {
			t.Fatalf("%d places are taken", n)
		}
		s.come("198.51.100.1")
		synctest.Wait()
		if _, err := done.Write([]byte("x")); err == nil {
			t.Error("the one that was done is still there")
		}
		for _, v := range silent {
			v.alive(t)
		}
	})
}

// TestADebtStays: whoever goes and comes back at once has not paid by that.
func TestADebtStays(t *testing.T) {
	set(t, func(s *scene) {
		s.server.SetSpeed(1)
		v, _ := s.enter("198.51.100.1")
		time.Sleep(time.Second)
		v.say(t, make([]byte, most))
		synctest.Wait()
		_ = v.Close()
		synctest.Wait()
		s.server.sweep(time.Now())
		s.server.mu.Lock()
		n := len(s.server.addresses)
		s.server.mu.Unlock()
		if n != 1 {
			t.Error("the debt of an address is forgotten with its last connection")
		}
		time.Sleep(time.Minute)
		s.server.mu.Lock()
		defer s.server.mu.Unlock()
		if len(s.server.addresses) != 0 {
			t.Error("an address that owes nothing is kept")
		}
	})
}

// TestAMoveIsNotPutOff: a second change of the route record gives a connection
// to the old application no more time.
func TestAMoveIsNotPutOff(t *testing.T) {
	set(t, func(s *scene) {
		v, door := s.enter("198.51.100.1")
		used := func(d time.Duration) {
			for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(500 * time.Millisecond) {
				if _, err := v.Write([]byte("x")); err != nil {
					return
				}
				_, _ = door.Read(make([]byte, 1))
			}
		}
		shop := Destination{Namespace: "shop", Application: "web"}
		s.server.SetTable(Table{Revision: 2, Hostnames: map[string]Destination{"site.example": shop}})
		used(40 * time.Second)
		v.alive(t)
		s.server.SetTable(Table{Revision: 3, Hostnames: map[string]Destination{"site.example": shop, "other.example": web}})
		used(21 * time.Second)
		v.over(t, "")
	})
}

// TestAHostnameThatComesBack is not open before DNS was asked again.
func TestAHostnameThatComesBack(t *testing.T) {
	set(t, func(s *scene) {
		s.server.SetTable(Table{Revision: 2, Hostnames: map[string]Destination{}})
		s.server.SetTable(Table{Revision: 3, Hostnames: map[string]Destination{"site.example": web}})
		v := s.come("198.51.100.1")
		v.say(t, hello("site.example"))
		v.over(t, "")
		s.server.SetSeen("site.example", true)
		s.enter("198.51.100.1")
	})
}

// TestOneWhoCameAsThePortsWereShut has no place, and nobody waits for them.
func TestOneWhoCameAsThePortsWereShut(t *testing.T) {
	set(t, func(s *scene) {
		before := s.server.open
		s.server.Shut()
		if err := <-s.ended; err != nil {
			t.Error(err)
		}
		ours, theirs := pipe("203.0.113.1:443", "198.51.100.1:5000")
		if s.server.admit(before, ours) != nil {
			t.Error("the ports are shut, and somebody has a place")
		}
		theirs.over(t, "")
		s.open()
		if s.server.admit(before, ours) != nil {
			t.Error("they came by the port from before, and have a place")
		}
	})
}

// TestTheSpeedOfAnAddressChangesToo, while its connections are open.
func TestTheSpeedOfAnAddressChangesToo(t *testing.T) {
	set(t, func(s *scene) {
		v, door := s.enter("198.51.100.1")
		took := func() time.Duration {
			time.Sleep(time.Second)
			began := time.Now()
			go func() { _, _ = door.Write(make([]byte, 1<<20)) }()
			if _, err := io.ReadFull(v, make([]byte, 1<<20)); err != nil {
				t.Error(err)
			}
			return time.Since(began).Round(100 * time.Millisecond)
		}
		// One address has half of it, and began with a quarter of a second.
		s.server.SetSpeed(8)
		if d := took(); d < 1700*time.Millisecond || d > 2*time.Second {
			t.Errorf("1 MiB at 8 Mbit/s for all took %v", d)
		}
		s.server.SetSpeed(80)
		if d := took(); d > 200*time.Millisecond {
			t.Errorf("1 MiB at 80 Mbit/s for all took %v", d)
		}
	})
}

// TestWhoLeavesTheLineGivesTheTurnBack: a connection that ends while it waits
// must not keep all others of its address waiting for good.
func TestWhoLeavesTheLineGivesTheTurnBack(t *testing.T) {
	set(t, func(s *scene) {
		_, firstDoor := s.enter("198.51.100.1")
		second, door := s.enter("198.51.100.1")
		s.server.pace.turn <- struct{}{} // somebody else is being served
		firstDoor.say(t, []byte("x"))
		time.Sleep(time.Millisecond) // the debt of its address is paid
		// It has its address's turn, and waits for the other. Now it ends.
		s.server.mu.Lock()
		for v := range s.server.visitors {
			if v.door.(*side).Leads(firstDoor.Side) {
				defer v.end()
				v.cancel()
			}
		}
		s.server.mu.Unlock()
		synctest.Wait()
		<-s.server.pace.turn
		second.say(t, []byte("still here"))
		_ = door.SetReadDeadline(time.Now().Add(time.Second))
		door.expect(t, []byte("still here"))
	})
}

// TestTheLeaseIsAskedLast, after the wait for the speed: one that ended
// meanwhile allows nothing.
func TestTheLeaseIsAskedLast(t *testing.T) {
	set(t, func(s *scene) {
		_, door := s.enter("198.51.100.1")
		before := s.taken.Load()
		s.server.SetSpeed(1)
		s.server.pace.turn <- struct{}{}
		door.say(t, []byte("x"))
		time.Sleep(time.Second)
		if s.taken.Load() != before {
			t.Error("the lease was asked for a piece that still waits")
		}
		s.empty.Store(true)
		<-s.server.pace.turn
		time.Sleep(time.Second)
		if s.taken.Load() != before {
			t.Error("a piece was sent after the lease had ended")
		}
	})
}

// TestAHostnameMovesWhileTheDoorIsSought: the visitor gets the new application,
// and the connection to the old one is not used.
func TestAHostnameMovesWhileTheDoorIsSought(t *testing.T) {
	set(t, func(s *scene) {
		shop := Destination{Namespace: "shop", Application: "web"}
		var first atomic.Bool
		s.mu.Lock()
		s.dial = func(_ context.Context, to Destination, _ bool) error {
			if !first.Swap(true) {
				s.server.SetTable(Table{Revision: 2, Hostnames: map[string]Destination{"site.example": shop}})
			}
			return nil
		}
		s.mu.Unlock()
		v := s.come("198.51.100.1")
		v.say(t, hello("site.example"))
		time.Sleep(time.Millisecond)
		door := s.door()
		door.expect(t, hello("site.example"))
		s.mu.Lock()
		defer s.mu.Unlock()
		if len(s.doors) != 2 || !strings.HasPrefix(s.asked[len(s.asked)-1], "shop/web ") {
			t.Fatalf("the visitor went to %q", s.asked)
		}
		s.doors[0].over(t, "")
	})
}

// TestTheLastWordsArrive although the visitor still talks to a door that does
// not listen any more. A browser does that when it sends more than the door
// wants to read.
func TestTheLastWordsArrive(t *testing.T) {
	set(t, func(s *scene) {
		v, door := s.enter("198.51.100.1")
		big := make([]byte, 200<<10) // more than all sides hold
		door.StopReading()
		wrote := make(chan struct{})
		go func() {
			defer close(wrote)
			for i := 0; i < len(big); i += 16 << 10 {
				_, _ = door.Write(big[i:min(i+16<<10, len(big))])
				time.Sleep(50 * time.Millisecond)
			}
			_ = door.CloseWrite()
		}()
		for range 5 {
			v.say(t, []byte("more"))
			time.Sleep(10 * time.Millisecond)
		}
		if got, err := io.ReadAll(v); err != nil || len(got) != len(big) {
			t.Errorf("%d of %d bytes arrived, and then %v", len(got), len(big), err)
		}
		<-wrote
	})
}

// TestGoodbye: the door's side is over at once, and the visitor has a minute to
// take the last of it and to end the other one. Ended at once, what is on its
// way would be lost.
func TestGoodbye(t *testing.T) {
	set(t, func(s *scene) {
		v, door := s.enter("198.51.100.1")
		door.say(t, []byte("the last words"))
		_ = door.CloseWrite()
		v.expect(t, []byte("the last words"))
		door.over(t, "")
		stays := func(what string, v *side) {
			t.Helper()
			time.Sleep(59 * time.Second)
			if _, err := v.Write([]byte("x")); err != nil {
				t.Errorf("%s: the connection was cut off: %v", what, err)
			}
			time.Sleep(2 * time.Second)
			if _, err := v.Write([]byte("x")); err == nil {
				t.Errorf("%s: the connection is still there", what)
			}
		}
		stays("encrypted", v)

		ours, theirs := pipe("203.0.113.1:80", "198.51.100.1:5000")
		s.plain.In <- ours
		theirs.say(t, []byte("GET / HTTP/1.1\r\nHost: site.example\r\n\r\n"))
		synctest.Wait()
		stays("without encryption", theirs)
	})
}
