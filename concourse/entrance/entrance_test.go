package entrance

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sofmon/farcast/concourse/internal/memnet"
)

var web = Destination{Namespace: "site", Application: "web", Origin: "o1"}

// scene is an entrance whose clock belongs to the test, with one application
// behind it.
type scene struct {
	t      *testing.T
	server *Server
	tls    *front
	plain  *front
	ended  <-chan error

	mu    sync.Mutex
	doors []*side // connections that the entrance opened
	asked []string
	dial  func(ctx context.Context, to Destination, second bool) error // refuses, or nil

	taken atomic.Int64
	empty atomic.Bool   // the lease
	hold  chan struct{} // keeps whoever wants to send, until it is closed
}

// set runs a test with that clock, and fails when anything still runs at the
// end.
func set(t *testing.T, do func(*scene)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		s := &scene{t: t}
		s.server = New(Options{
			Take: func(n int) bool {
				if s.empty.Load() {
					return false
				}
				s.taken.Add(int64(n))
				if s.hold != nil {
					<-s.hold
				}
				return true
			},
			Cost: func(n uint64) uint64 { return n },
			Dial: s.reach,
		})
		s.server.SetSpeed(1000)
		s.server.SetTable(Table{Revision: 1, Hostnames: map[string]Destination{"site.example": web}})
		s.server.SetSeen("site.example", true)
		s.open()
		defer func() { // also after a failed test, or its goroutines would stay
			s.server.Shut()
			time.Sleep(time.Minute)
			s.mu.Lock()
			defer s.mu.Unlock()
			for _, d := range s.doors {
				_ = d.Close()
			}
		}()
		do(s)
		s.server.Shut()
		if err := <-s.ended; err != nil {
			t.Error(err)
		}
		if n := s.places(); n != 0 {
			t.Errorf("%d places are still taken", n)
		}
		for _, a := range s.server.addresses {
			if a.open != 0 {
				t.Errorf("an address still counts %d connections", a.open)
			}
		}
	})
}

func (s *scene) open() {
	s.tls, s.plain = newFront(), newFront()
	s.ended = s.server.Open(s.tls, s.plain)
}

func (s *scene) reach(ctx context.Context, to Destination, second bool) (net.Conn, error) {
	s.mu.Lock()
	s.asked = append(s.asked, fmt.Sprintf("%s/%s %v", to.Namespace, to.Application, second))
	dial := s.dial
	s.mu.Unlock()
	if dial != nil {
		if err := dial(ctx, to, second); err != nil {
			return nil, err
		}
	}
	ours, theirs := pipe("10.0.0.1:1", "10.0.0.9:10443")
	s.mu.Lock()
	s.doors = append(s.doors, theirs)
	s.mu.Unlock()
	return ours, nil
}

// door is the newest connection at the application's door.
func (s *scene) door() *side {
	s.t.Helper()
	synctest.Wait()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.doors) == 0 {
		s.t.Fatal("nobody came to the door")
	}
	return s.doors[len(s.doors)-1]
}

// came are the connections that have reached a door.
func (s *scene) came() []*side {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.doors)
}

func (s *scene) counts() Counts {
	synctest.Wait()
	c, _ := s.server.Counts()
	return c
}

// places is how many are taken.
func (s *scene) places() int {
	synctest.Wait()
	s.server.mu.Lock()
	defer s.server.mu.Unlock()
	return len(s.server.visitors)
}

// come is a new visitor from an address, who says nothing yet.
func (s *scene) come(from string) *side {
	s.t.Helper()
	ours, theirs := pipe("203.0.113.1:443", from+":5000")
	s.tls.In <- ours
	return theirs
}

// enter is a visitor with an open connection to the door.
func (s *scene) enter(from string) (visitor, door *side) {
	s.t.Helper()
	before := len(s.came())
	visitor = s.come(from)
	visitor.say(s.t, hello("site.example"))
	for range 5000 { // it may have to wait for the speed
		if synctest.Wait(); len(s.came()) > before {
			break
		}
		time.Sleep(time.Millisecond)
	}
	door = s.door()
	door.expect(s.t, hello("site.example"))
	return visitor, door
}

type front = memnet.Front

func newFront() *front { return memnet.NewFront() }

// side is one end of a connection in memory.
type side struct{ *memnet.Side }

func pipe(near, far string) (ours, theirs *side) {
	a, b := memnet.Pipe(near, far)
	return &side{a}, &side{b}
}

func (c *side) say(t *testing.T, what []byte) {
	t.Helper()
	if _, err := c.Write(what); err != nil {
		t.Errorf("%d bytes cannot be sent: %v", len(what), err)
	}
}

func (c *side) expect(t *testing.T, want []byte) {
	t.Helper()
	got := make([]byte, len(want))
	if _, err := io.ReadFull(c, got); err != nil || !bytes.Equal(got, want) {
		t.Errorf("%.60q arrived, want %.60q: %v", got, want, err)
	}
}

// over fails unless the other side has ended the connection, with these last
// words.
func (c *side) over(t *testing.T, last string) {
	t.Helper()
	synctest.Wait()
	_ = c.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
	got, err := io.ReadAll(c)
	if err != nil || string(got) != last {
		t.Fatalf("it said %.80q and then %v, want %.80q and the end", got, err, last)
	}
}

func (c *side) alive(t *testing.T) {
	t.Helper()
	synctest.Wait()
	_ = c.SetReadDeadline(time.Now().Add(time.Millisecond))
	if n, err := c.Read(make([]byte, 1)); n != 0 || !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("%d bytes, %v; it should be open and silent", n, err)
	}
	_ = c.SetReadDeadline(time.Time{})
}

// hello is the first message of Go's TLS library for a hostname.
var hello = func() func(string) []byte {
	var mu sync.Mutex
	known := map[string][]byte{}
	return func(hostname string) []byte {
		mu.Lock()
		defer mu.Unlock()
		if known[hostname] == nil {
			var said recorder
			_ = tls.Client(&said, &tls.Config{ServerName: hostname, InsecureSkipVerify: true}).Handshake()
			known[hostname] = said.Bytes()
		}
		return known[hostname]
	}
}()

type recorder struct{ bytes.Buffer }

func (*recorder) Read([]byte) (int, error)         { return 0, io.EOF }
func (*recorder) Close() error                     { return nil }
func (*recorder) LocalAddr() net.Addr              { return memnet.Addr("") }
func (*recorder) RemoteAddr() net.Addr             { return memnet.Addr("") }
func (*recorder) SetDeadline(time.Time) error      { return nil }
func (*recorder) SetReadDeadline(time.Time) error  { return nil }
func (*recorder) SetWriteDeadline(time.Time) error { return nil }

func TestBytesGoThroughAsTheyAre(t *testing.T) {
	set(t, func(s *scene) {
		visitor, door := s.enter("198.51.100.1")
		up, down := bytes.Repeat([]byte("to the door "), 9000), bytes.Repeat([]byte("to the visitor "), 9000)
		go visitor.say(t, up)
		door.expect(t, up)
		go door.say(t, down)
		visitor.expect(t, down)
		visitor.alive(t)
		door.alive(t)
		// Every byte was taken from the lease, in both directions, and a packet
		// for each of the pieces, 7 or a few more in each direction.
		bytes := int64(len(up) + len(down) + len(hello("site.example")) + packet + coming)
		if extra := s.taken.Load() - bytes; extra%packet != 0 || extra < 14*packet || extra > 20*packet {
			t.Errorf("%d bytes were taken from the lease beside the %d", extra, bytes)
		}
		if want := []string{"site/web false"}; !slices.Equal(s.asked, want) {
			t.Errorf("it looked for the door at %q", s.asked)
		}
		if c := s.counts(); c != (Counts{Connections: 1}) {
			t.Errorf("%+v", c)
		}
		// Ended with linger 0, or strangers could use up the ports that lead to
		// a door, and the memory that the system has for connections.
		s.mu.Lock()
		defer s.mu.Unlock()
		for v := range s.server.visitors {
			if v.door.(*side).Linger.Load() != 0 || v.conn.(*side).Linger.Load() != 0 {
				t.Error("a side is not ended the hard way")
			}
		}
	})
}

// TestTheEndOfOneSide: the door's last words reach the visitor, even when the
// visitor is still talking. When the visitor ends, there is nothing to wait for.
func TestTheEndOfOneSide(t *testing.T) {
	set(t, func(s *scene) {
		visitor, door := s.enter("198.51.100.1")
		last := strings.Repeat("the last page ", 20_000)
		go func() { door.say(t, []byte(last)); _ = door.Close() }()
		synctest.Wait() // more is on its way than the visitor has room for
		visitor.say(t, []byte("one more question"))
		synctest.Wait()
		visitor.over(t, last)
		if n := s.places(); n != 1 {
			t.Errorf("%d places are taken while the visitor can still read", n)
		}
		time.Sleep(61 * time.Second)
		if n := s.places(); n != 0 {
			t.Errorf("a visitor who does not end the connection keeps its place")
		}

		visitor, door = s.enter("198.51.100.1")
		_ = visitor.CloseWrite()
		door.over(t, "")
		visitor.over(t, "")

		// Broken off, and not ended.
		visitor, door = s.enter("198.51.100.1")
		_ = visitor.Close()
		door.over(t, "")
	})
}

func TestWhoIsNotLetIn(t *testing.T) {
	set(t, func(s *scene) {
		s.server.SetTable(Table{Revision: 2, Hostnames: map[string]Destination{"site.example": web, "new.example": web}})
		for what, said := range map[string][]byte{
			"rubbish":                     []byte("GET / HTTP/1.1\r\nHost: site.example\r\n\r\n"),
			"no hostname":                 hello(""),
			"a hostname that is not open": hello("other.example"),
			"a hostname below":            hello("www.site.example"),
			// The CAA record of this one was not seen yet.
			"a hostname that is not seen": hello("new.example"),
		} {
			t.Log(what)
			v := s.come("198.51.100.1")
			v.say(t, said)
			v.over(t, "")
		}
		if c := s.counts(); c != (Counts{Connections: 5, Unreadable: 2, Unknown: 3}) || c.Refused() != 5 {
			t.Errorf("%+v", c)
		}
		if len(s.asked) != 0 || s.taken.Load() != 0 {
			t.Errorf("it asked for a door %q and sent %d bytes", s.asked, s.taken.Load())
		}

		// Somebody who says nothing, and somebody who says it slowly.
		silent, slow := s.come("198.51.100.1"), s.come("198.51.100.1")
		for _, b := range hello("site.example")[:4] {
			slow.say(t, []byte{b})
			time.Sleep(time.Second)
		}
		silent.alive(t)
		time.Sleep(time.Second + time.Millisecond)
		silent.over(t, "")
		slow.over(t, "")
		if len(s.asked) != 0 {
			t.Error("it looked for a door")
		}
	})
}

// TestASiteThatIsClosed: when SetTable or SetSeen returns, nothing goes to that
// hostname's visitors any more.
func TestASiteThatIsClosed(t *testing.T) {
	set(t, func(s *scene) {
		two := map[string]Destination{"site.example": web, "www.example": web}
		s.server.SetTable(Table{Revision: 2, Hostnames: two})
		s.server.SetSeen("www.example", true)
		other := s.come("198.51.100.2")
		other.say(t, hello("www.example"))
		time.Sleep(time.Millisecond)

		for what, change := range map[string]func(){
			"the record": func() { s.server.SetTable(Table{Revision: 7, Hostnames: map[string]Destination{"www.example": web}}) },
			"the DNS":    func() { s.server.SetSeen("site.example", false) },
		} {
			s.server.SetTable(Table{Revision: 6, Hostnames: two})
			s.server.SetSeen("site.example", true)
			visitor, door := s.enter("198.51.100.1")
			go func() { // as much as it can take
				for {
					if _, err := door.Write(make([]byte, 100)); err != nil {
						return
					}
				}
			}()
			synctest.Wait()
			change()
			taken := s.taken.Load()
			time.Sleep(time.Second)
			if now := s.taken.Load(); now != taken {
				t.Errorf("%s: %d bytes were sent after it was closed", what, now-taken)
			}
			_, _ = io.ReadAll(visitor)
			late := s.come("198.51.100.1")
			late.say(t, hello("site.example"))
			late.over(t, "")
		}
		other.alive(t)

		// A name that is not in the record cannot be made open.
		s.server.SetSeen("other.example", true)
		if len(s.server.seen) != 1 && len(s.server.seen) != 2 || s.server.seen["other.example"] {
			t.Errorf("%v", s.server.seen)
		}
		// One that comes back has to be seen again.
		s.server.SetTable(Table{Revision: 8, Hostnames: map[string]Destination{"www.example": web}})
		s.server.SetTable(Table{Revision: 9, Hostnames: two})
		if s.server.seen["site.example"] {
			t.Error("a hostname that comes back is open at once")
		}
		if _, revision := s.server.Counts(); revision != 9 {
			t.Errorf("revision %d", revision)
		}
	})
}

// TestTheRevisionComesLast: publish rm waits for it, and takes the door away
// after that.
func TestTheRevisionComesLast(t *testing.T) {
	set(t, func(s *scene) {
		s.enter("198.51.100.1")
		door := s.door()
		s.hold = make(chan struct{})
		door.say(t, []byte("a page")) // it is held on its way
		time.Sleep(time.Millisecond)

		done := make(chan struct{})
		go func() { s.server.SetTable(Table{Revision: 2}); close(done) }()
		synctest.Wait()
		if _, revision := s.server.Counts(); revision != 1 {
			t.Errorf("revision %d while a connection has not ended", revision)
		}
		close(s.hold)
		<-done
		if _, revision := s.server.Counts(); revision != 2 {
			t.Errorf("revision %d", revision)
		}
	})
}

func TestAHostnameThatLeadsElsewhere(t *testing.T) {
	shop := Destination{Namespace: "shop", Application: "web", Origin: "o2"}
	set(t, func(s *scene) {
		quiet, _ := s.enter("198.51.100.1")
		busy, door := s.enter("198.51.100.1")
		var wrote atomic.Int64
		go func() {
			for {
				if _, err := door.Write([]byte("x")); err != nil {
					return
				}
				wrote.Add(1)
				time.Sleep(500 * time.Millisecond)
			}
		}()
		s.server.SetTable(Table{Revision: 2, Hostnames: map[string]Destination{"site.example": shop}})
		if _, revision := s.server.Counts(); revision != 2 {
			t.Errorf("revision %d", revision)
		}
		go func() { _, _ = io.Copy(io.Discard, busy) }()
		time.Sleep(2 * time.Second)
		quiet.over(t, "")
		_ = quiet.Close()
		time.Sleep(57 * time.Second)
		if n := s.places(); n != 1 {
			t.Errorf("%d connections are open after a minute less a second", n)
		}
		time.Sleep(2 * time.Second)
		if n := s.places(); n != 0 || busy.Got.Load() < wrote.Load()-1 {
			t.Errorf("%d connections are open after a minute, and %d of %d bytes arrived", n, busy.Got.Load(), wrote.Load())
		}

		s.enter("198.51.100.1")
		if s.asked[len(s.asked)-1] != "shop/web false" {
			t.Errorf("%q", s.asked)
		}
	})
}

// TestAnApplicationThatIsBeingReplaced has no Pod for some seconds.
func TestAnApplicationThatIsBeingReplaced(t *testing.T) {
	shop := Destination{Namespace: "shop", Application: "web", Origin: "o2"}
	set(t, func(s *scene) {
		s.dial = func(_ context.Context, _ Destination, second bool) error {
			if !second {
				return errors.New("no")
			}
			return nil
		}
		s.enter("198.51.100.1")
		if want := []string{"site/web false", "site/web true"}; !slices.Equal(s.asked, want) {
			t.Errorf("%q", s.asked)
		}

		// One that does not answer at all is given a second.
		s.asked = nil
		back := time.Now().Add(8 * time.Second)
		s.dial = func(ctx context.Context, to Destination, _ bool) error {
			if time.Now().After(back) && to == shop {
				return nil
			}
			<-ctx.Done()
			return ctx.Err()
		}
		waiting := s.come("198.51.100.1")
		waiting.say(t, hello("site.example"))
		time.Sleep(3 * time.Second)
		// The hostname leads elsewhere while it waits. It goes where the record
		// says now.
		s.server.SetTable(Table{Revision: 2, Hostnames: map[string]Destination{"site.example": shop}})
		time.Sleep(6500 * time.Millisecond)
		s.door().expect(t, hello("site.example"))
		waiting.alive(t)
		if n := len(s.asked); n != 8 {
			t.Errorf("it asked %d times: %q", n, s.asked)
		}

		s.dial = func(context.Context, Destination, bool) error { return errors.New("no") }
		lost := s.come("198.51.100.1")
		lost.say(t, hello("site.example"))
		time.Sleep(9 * time.Second)
		lost.alive(t)
		time.Sleep(time.Second)
		lost.over(t, "")
		if c := s.counts(); c.Unreachable != 1 {
			t.Errorf("%+v", c)
		}

		// Whoever leaves while waiting does not keep the place.
		lost = s.come("198.51.100.1")
		lost.say(t, hello("site.example"))
		time.Sleep(time.Second)
		n := s.places()
		_ = lost.Close()
		synctest.Wait()
		if now := s.places(); now != n-1 {
			t.Errorf("%d places of %d after one left", now, n)
		}
		if c := s.counts(); c.Unreachable != 1 {
			t.Errorf("one who left counts as one who found no door: %+v", c)
		}
	})
}

// TestWithoutALease nothing is sent, and no visitor is told why.
func TestWithoutALease(t *testing.T) {
	set(t, func(s *scene) {
		visitor, door := s.enter("198.51.100.1")
		before := s.taken.Load()
		s.empty.Store(true)
		door.say(t, []byte("a page"))
		visitor.over(t, "")
		door.over(t, "")
		late := s.come("198.51.100.1")
		late.say(t, hello("site.example"))
		late.over(t, "")
		if len(s.came()) != 1 || s.taken.Load() != before {
			t.Error("something was sent without a lease")
		}
		request := s.ask("198.51.100.1", "GET / HTTP/1.1\r\nHost: site.example\r\n\r\n")
		request.over(t, "")
	})
}

// TestOneAddress has room for 16, and the 17th takes the place of the one of
// the same address that has been idle longest.
func TestOneAddress(t *testing.T) {
	set(t, func(s *scene) {
		neighbour, _ := s.enter("198.51.100.99")
		time.Sleep(time.Second)
		var all []*side
		var doors []*side
		for range 16 {
			v, d := s.enter("198.51.100.1")
			all, doors = append(all, v), append(doors, d)
			time.Sleep(time.Second)
		}
		// The first one is busy again, so the second has been idle longest.
		doors[0].say(t, []byte("x"))
		all[0].expect(t, []byte("x"))
		s.enter("198.51.100.1")
		all[1].over(t, "")
		doors[1].over(t, "")
		for i, v := range all {
			if i != 1 {
				v.alive(t)
			}
		}
		neighbour.alive(t)
		if c := s.counts(); c.Displaced != 1 || c.Connections != 18 {
			t.Errorf("%+v", c)
		}
		// One that has not said anything goes first, but not at once.
		silent := s.come("198.51.100.1")
		all[2].over(t, "")
		s.enter("198.51.100.1")
		all[3].over(t, "")
		silent.alive(t)
		time.Sleep(300 * time.Millisecond)
		s.enter("198.51.100.1")
		silent.over(t, "")
		all[4].alive(t)

		// When more than sixteen come within that moment, lots are drawn. The
		// others keep out of it.
		other, _ := s.enter("198.51.100.2")
		time.Sleep(time.Second)
		before, stayed, others := s.counts(), 0, s.places()-16
		for range 10 {
			var crowd []*side
			for range 64 {
				crowd = append(crowd, s.come("198.51.100.1"))
			}
			if open := s.places(); open != 16+others {
				t.Errorf("%d are open, want %d", open, 16+others)
			}
			for _, v := range crowd[48:] {
				_ = v.SetReadDeadline(time.Now().Add(time.Millisecond))
				if _, err := v.Read(make([]byte, 1)); errors.Is(err, os.ErrDeadlineExceeded) {
					stayed++
				}
			}
			time.Sleep(time.Second)
		}
		c := s.counts()
		if n := c.Displaced + c.Full - before.Displaced - before.Full; n != 640 || c.Full == before.Full || c.Refused()-before.Refused() < n {
			t.Errorf("%+v after %+v", c, before)
		}
		// Of the last sixteen of 64, four should have a place. With no lots it
		// would be none of them, or all.
		if stayed < 20 || stayed > 60 {
			t.Errorf("of the last ones, %d of 160 have a place, want about 40", stayed)
		}
		other.alive(t)
	})
}

// TestStrangersWhoHoldEveryPlace: whatever they do with their connections,
// everybody else gets in.
func TestStrangersWhoHoldEveryPlace(t *testing.T) {
	for what, hold := range map[string]func(t *testing.T, v, d *side){
		"silent": func(*testing.T, *side, *side) {},
		"asking all the time": func(t *testing.T, v, d *side) {
			go func() {
				for {
					if _, err := v.Write([]byte("x")); err != nil {
						return
					}
					_, _ = d.Read(make([]byte, 100))
					time.Sleep(time.Millisecond)
				}
			}()
		},
	} {
		t.Run(what, func(t *testing.T) {
			set(t, func(s *scene) {
				for i := range 512 {
					v, d := s.enter(fmt.Sprintf("198.51.100.%d", 100+i/16))
					hold(t, v, d)
				}
				time.Sleep(time.Second)
				if n := s.places(); n != 512 {
					t.Fatalf("%d places are taken", n)
				}
				for range 20 {
					v, d := s.enter("203.0.113.50")
					go d.say(t, []byte("the page"))
					v.expect(t, []byte("the page"))
					_ = v.Close()
					synctest.Wait()
				}
			})
		})
	}
	// Whoever is ended comes back at once, and pushes out the next one. Somebody
	// who has just come and needs a while to say hello must live through that.
	set(t, func(s *scene) {
		var over atomic.Bool
		defer over.Store(true)
		for i := range 520 {
			from := fmt.Sprintf("198.51.100.%d", 100+i/16)
			go func() {
				for !over.Load() {
					v := s.come(from)
					_, _ = v.Write(hello("site.example"))
					_, _ = v.Read(make([]byte, 1))
					time.Sleep(10*time.Millisecond + time.Duration(i)*7*time.Microsecond)
				}
			}()
		}
		time.Sleep(5 * time.Second)
		in := 0
		for range 20 {
			v := s.come("203.0.113.50")
			time.Sleep(100 * time.Millisecond)
			if _, err := v.Write(hello("site.example")); err == nil {
				time.Sleep(100 * time.Millisecond)
				_ = v.SetReadDeadline(time.Now().Add(time.Millisecond))
				if _, err := v.Read(make([]byte, 1)); errors.Is(err, os.ErrDeadlineExceeded) {
					in++
				}
			}
			_ = v.Close()
		}
		if in < 18 {
			t.Errorf("%d of 20 got in", in)
		}
	})
	// All of them at once, again and again, and then nothing for a moment.
	set(t, func(s *scene) {
		var over atomic.Bool
		defer over.Store(true)
		for i := range 512 {
			from := fmt.Sprintf("198.51.100.%d", 100+i/16)
			go func() {
				for !over.Load() {
					v := s.come(from)
					_, _ = v.Write(hello("site.example"))
					time.Sleep(305 * time.Millisecond)
					_ = v.Close()
				}
			}()
		}
		time.Sleep(time.Second)
		in := 0
		for i := range 30 {
			v := s.come(fmt.Sprintf("203.0.113.%d", i))
			time.Sleep(50 * time.Millisecond)
			if _, err := v.Write(hello("site.example")); err == nil {
				_ = v.SetReadDeadline(time.Now().Add(time.Millisecond))
				if _, err := v.Read(make([]byte, 1)); errors.Is(err, os.ErrDeadlineExceeded) {
					in++
				}
			}
			_ = v.Close()
			time.Sleep(37 * time.Millisecond)
		}
		if in < 26 {
			t.Errorf("between the crowds, %d of 30 got in", in)
		}
	})
	// Those who never say where they want to go make room before anybody else.
	set(t, func(s *scene) {
		honest, _ := s.enter("203.0.113.50")
		var strangers []*side
		for i := range 600 {
			strangers = append(strangers, s.come(fmt.Sprintf("198.51.100.%d", 1+i/16)))
			time.Sleep(time.Millisecond)
		}
		honest.alive(t)
		strangers[0].over(t, "")
		strangers[599].alive(t)
	})
}

func TestTime(t *testing.T) {
	set(t, func(s *scene) {
		idle, _ := s.enter("198.51.100.1")
		used, door := s.enter("198.51.100.1")
		time.Sleep(90 * time.Second)
		door.say(t, []byte("x"))
		used.expect(t, []byte("x"))
		idle.alive(t)
		time.Sleep(31 * time.Second)
		idle.over(t, "")
		used.alive(t)

		// Who takes nothing has 16 seconds for a piece, and who takes a little
		// all the time has them for each piece.
		stuck, door := s.enter("198.51.100.1")
		go func() { _, _ = door.Write(make([]byte, 1<<20)) }()
		time.Sleep(15 * time.Second)
		if n := s.places(); n != 2 {
			t.Errorf("%d connections after 15 seconds", n)
		}
		time.Sleep(2 * time.Second)
		if n := s.places(); n != 1 {
			t.Errorf("%d connections after 17 seconds", n)
		}
		_ = stuck

		slow, door := s.enter("198.51.100.1")
		go func() { _, _ = door.Write(make([]byte, 256<<10)); _ = door.Close() }()
		got := 0
		for {
			n, err := slow.Read(make([]byte, 2<<10))
			got += n
			if err != nil {
				break
			}
			time.Sleep(time.Second)
		}
		if got != 256<<10 {
			t.Errorf("somebody who reads slowly got %d bytes", got)
		}
	})
}

// TestSpeed: all visitors together stay below the speed, one address below half
// of it, and those who wait get their share address by address.
func TestSpeed(t *testing.T) {
	set(t, func(s *scene) {
		s.server.SetSpeed(8) // a megabyte a second
		pull := func(from string) (visitor *side) {
			v, d := s.enter(from)
			go func() {
				for {
					if _, err := d.Write(make([]byte, 64<<10)); err != nil {
						return
					}
				}
			}()
			go func() { _, _ = io.Copy(io.Discard, v) }()
			return v
		}
		one := pull("198.51.100.1")
		time.Sleep(10 * time.Second)
		if got := one.Got.Load(); got < 4_900_000 || got > 5_100_000+16<<10 {
			t.Errorf("one address got %d bytes in 10 seconds, want 5 million", got)
		}
		// 15 more from the same address, and one from each of four others.
		for range 15 {
			pull("198.51.100.1")
		}
		var others []*side
		for i := range 4 {
			others = append(others, pull(fmt.Sprintf("198.51.100.%d", 2+i)))
		}
		before := s.taken.Load()
		start := []int64{}
		for _, v := range others {
			start = append(start, v.Got.Load())
		}
		time.Sleep(20 * time.Second)
		if got := s.taken.Load() - before; got < 19_500_000 || got > 20_300_000 {
			t.Errorf("all together got %d bytes in 20 seconds, want 20 million", got)
		}
		for i, v := range others {
			if got := v.Got.Load() - start[i]; got < 3_800_000 {
				t.Errorf("an address with one connection got %d bytes beside one with 16, want about 4 million", got)
			}
		}

		// A lower speed counts at once, for those who wait already too.
		s.server.SetSpeed(1)
		time.Sleep(time.Second)
		before = s.taken.Load()
		time.Sleep(10 * time.Second)
		if got := s.taken.Load() - before; got > 1_300_000 {
			t.Errorf("%d bytes in 10 seconds after the speed was lowered, want 1.25 million", got)
		}
		s.server.SetSpeed(0)
		time.Sleep(time.Second)
		before = s.taken.Load()
		time.Sleep(10 * time.Second)
		if got := s.taken.Load() - before; got != 0 {
			t.Errorf("%d bytes without a speed", got)
		}
	})
}

// TestComingBackDoesNotPay: an address that ends its connections and comes back
// finds the debt that it left.
func TestComingBackDoesNotPay(t *testing.T) {
	set(t, func(s *scene) {
		s.server.SetSpeed(1)
		began := time.Now()
		var got int64
		for time.Since(began) < 10*time.Second {
			v, d := s.enter("198.51.100.1")
			go func() { _, _ = d.Write(make([]byte, 16<<10)) }()
			n, _ := io.ReadFull(v, make([]byte, 16<<10))
			got += int64(n)
			_ = v.Close()
		}
		if got > 700_000 {
			t.Errorf("%d bytes in 10 seconds, want 625,000", got)
		}
		time.Sleep(5 * time.Second)
		s.server.mu.Lock()
		defer s.server.mu.Unlock()
		if n := len(s.server.addresses); n != 0 {
			t.Errorf("%d addresses are remembered", n)
		}
	})
}

func TestShutAndEnd(t *testing.T) {
	set(t, func(s *scene) {
		visitor, _ := s.enter("198.51.100.1")
		silent := s.come("198.51.100.1")
		synctest.Wait()
		s.server.Shut()
		if err := <-s.ended; err != nil {
			t.Error(err)
		}
		visitor.over(t, "")
		silent.over(t, "")
		s.server.Shut() // once more is nothing

		s.open()
		quiet, _ := s.enter("198.51.100.1")
		busy, door := s.enter("198.51.100.1")
		go func() {
			for {
				if _, err := door.Write([]byte("x")); err != nil {
					return
				}
				time.Sleep(500 * time.Millisecond)
			}
		}()
		s.server.End(45 * time.Second)
		time.Sleep(2 * time.Second)
		quiet.over(t, "")
		select {
		case s.tls.In <- busy:
			t.Error("it still lets visitors in")
		case <-time.After(time.Second):
		}
		time.Sleep(41 * time.Second)
		select {
		case err := <-s.ended:
			t.Errorf("it ended a connection that was used, before the time: %v", err)
		default:
		}
		time.Sleep(2 * time.Second)
		if err := <-s.ended; err != nil {
			t.Error(err)
		}
		s.open()
	})
}

func TestAPortThatBreaks(t *testing.T) {
	set(t, func(s *scene) {
		visitor, _ := s.enter("198.51.100.1")
		for _, full := range []error{syscall.EMFILE, syscall.ENFILE, syscall.ECONNABORTED} {
			s.tls.Errs <- full
		}
		s.enter("198.51.100.1")
		s.plain.Errs <- errors.New("broken")
		if err := <-s.ended; err == nil || strings.Contains(err.Error(), "broken") {
			t.Errorf("%v", err)
		}
		visitor.over(t, "")
		s.open()
	})
}

// TestAFault in the work for one visitor ends that connection and no other.
func TestAFault(t *testing.T) {
	set(t, func(s *scene) {
		visitor, _ := s.enter("198.51.100.1")
		s.dial = func(context.Context, Destination, bool) error { panic("a fault") }
		hit := s.come("198.51.100.1")
		hit.say(t, hello("site.example"))
		hit.over(t, "")
		visitor.alive(t)
		if c := s.counts(); c.Faults != 1 {
			t.Errorf("%+v", c)
		}
	})
}

func TestAddressOf(t *testing.T) {
	for from, want := range map[string]string{
		"198.51.100.1:5000": "198.51.100.1", "[::ffff:198.51.100.1]:5000": "198.51.100.1", "[fe80::1%eth0]:1": "fe80::1",
	} {
		ours, _ := pipe("", from)
		if got := addressOf(ours); got != netip.MustParseAddr(want) {
			t.Errorf("%s: %s", from, got)
		}
	}
	ours, _ := pipe("", "x")
	if got := addressOf(ours); got.IsValid() {
		t.Errorf("%s", got)
	}
}

// TestWhatItIsMadeOf: whoever finds a fault in here must not find the means to
// open a visitor's connection, or the lease (ADR 0026, Verification).
func TestWhatItIsMadeOf(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range strings.Fields(string(out)) {
		switch {
		case strings.HasPrefix(path, "crypto/") && path != "crypto/internal/constanttime",
			path == "net/http", strings.HasPrefix(path, "log"), strings.HasPrefix(path, "golang.org/"),
			strings.HasSuffix(path, "concourse/lease"), strings.HasSuffix(path, "concourse/routes"):
			t.Errorf("the package brings %s with it", path)
		}
	}
}
