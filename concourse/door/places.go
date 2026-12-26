package door

import (
	"errors"
	"math/rand/v2"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sofmon/farcast/concourse/internal/lots"
)

const (
	// aMoment is how long a visitor who takes an answer may need for a piece of
	// it before the door counts it as waiting.
	aMoment = 100 * time.Millisecond

	// aStay is how long nobody loses a place while somebody else has had one for
	// longer. It is enough to open the encrypted connection and to get a small
	// page. Without it, strangers who come back at once would push out every
	// visitor who has just come and has not said anything yet.
	aStay = 300 * time.Millisecond

	// mostAhead is how much a visitor may send while the line takes nothing of
	// what the door has for it. Go answers every PING of HTTP/2 and keeps up to
	// 10,000 of those answers for each connection. A browser that only reads a
	// page says far less meanwhile. The exception is one with about 8 KiB of
	// cookies on a slow line, if it does not use the table of headers.
	mostAhead = 32 << 10
)

// places bounds how many connections the door has open at once, so that a crowd
// or a flood cannot push it past its memory limit (ADR 0026 decision 5).
//
// When every place is taken, one that was given longer than aStay ago goes to
// the new visitor: that of the connection whose visitor the door has been
// waiting for longest. The door waits for a visitor who has not finished the
// handshake, who has no request under way, or who does not take the answer.
// When it waits for nobody, the one that has been there longest goes.
//
// When everybody came within aStay, lots are drawn: all who came within that
// time have the same chance of a place, the new one too. If the new one were
// always refused, a stranger could close the site with 64 connections in one
// burst every 300 ms. If it always got in, a faster one could push out every
// visitor before the first page.
//
// Refusing the new one straight away would turn the limit into a lock. A
// stranger with 64 silent connections would keep every visitor out for as long
// as they were held. Whatever else spared a connection for good would be the
// same lock with one step more: ask for a page and never take it, take each
// piece at the last moment, or ask again and again for a slow page. The price is
// that a long download, or an event stream, can be ended while every place is
// taken.
type places struct {
	most int

	mu   sync.Mutex
	all  map[*visitor]struct{}
	lots lots.Lots

	// ended counts the connections that were ended for a new one, and refused
	// the new ones for which there was no place.
	ended, refused atomic.Uint64
}

func newPlaces(most int) *places {
	return &places{most: most, lots: lots.Lots{Stay: aStay}, all: make(map[*visitor]struct{}, most)}
}

// visitor is one accepted connection and its place.
type visitor struct {
	net.Conn
	places *places

	// All under places.mu. Each time says since when, and is zero when it is
	// not so.

	// since: it has its place.
	since time.Time
	// quiet: nothing works on a request of it. asks is how many are worked on.
	quiet time.Time
	asks  int
	// stuck: lying answers wait for the visitor to take the next piece. It
	// begins again whenever one of them moved.
	stuck time.Time
	lying int
	// full: the line itself takes nothing more. This one does not count for
	// stuck, because a visitor can keep the line moving with messages that
	// belong to no answer. ahead is what it has sent in such times.
	full  time.Time
	ahead int
}

// waited is how long the door has been waiting for v. p.mu is held.
func (v *visitor) waited(now time.Time) time.Duration {
	longest := time.Duration(0)
	if !v.quiet.IsZero() {
		longest = max(now.Sub(v.quiet), 1)
	}
	for _, since := range []time.Time{v.stuck, v.full} {
		if d := now.Sub(since); !since.IsZero() && d >= aMoment {
			longest = max(longest, d)
		}
	}
	return longest
}

// admit gives c a place, or returns nil if there is none for it.
func (p *places) admit(c net.Conn) *visitor {
	now := time.Now()
	v := &visitor{Conn: c, places: p, since: now, quiet: now}

	p.mu.Lock()
	p.lots.Came(now)
	var out *visitor
	if len(p.all) >= p.most {
		if out = p.first(now); out == nil {
			p.mu.Unlock()
			p.refused.Add(1)
			return nil
		}
		delete(p.all, out)
		p.ended.Add(1)
	}
	p.all[v] = struct{}{}
	p.mu.Unlock()

	// Outside the lock, because Close takes it.
	if out != nil {
		_ = out.Close()
	}
	return v
}

// first is the one that goes when a place is needed, or nil. p.mu is held.
func (p *places) first(now time.Time) *visitor {
	var out *visitor
	longest := time.Duration(0)
	for v := range p.all {
		if now.Sub(v.since) < p.lots.Stay {
			continue
		}
		d := v.waited(now)
		if out == nil || d > longest || d == longest && v.since.Before(out.since) {
			out, longest = v, d
		}
	}
	if out == nil {
		return p.drawn()
	}
	return out
}

// drawn is the one whose place the new one gets by lot, or nil. p.mu is held.
func (p *places) drawn() *visitor {
	if !p.lots.Wins(p.most) {
		return nil
	}
	n := rand.IntN(len(p.all))
	for v := range p.all {
		if n--; n < 0 {
			return v
		}
	}
	return nil
}

// begins says that the door works on a request of v, and ends that it does not
// any more.
//
// Go's own report (http.Server.ConnState) would not do. It calls a connection
// active for half a second after a request that it refused, although nothing
// more comes.
func (v *visitor) begins() {
	v.places.mu.Lock()
	defer v.places.mu.Unlock()
	v.asks++
	v.quiet = time.Time{}
}

func (v *visitor) ends() {
	v.places.mu.Lock()
	defer v.places.mu.Unlock()
	if v.asks--; v.asks == 0 {
		v.quiet = time.Now()
	}
}

// visitorOf finds ours inside the server's connection, or returns nil.
func visitorOf(c net.Conn) *visitor {
	if t, ok := c.(interface{ NetConn() net.Conn }); ok {
		c = t.NetConn() // the encrypted connection around ours
	}
	v, _ := c.(*visitor)
	return v
}

// offers says that a piece of an answer now waits for v to take it.
func (v *visitor) offers() {
	v.places.mu.Lock()
	defer v.places.mu.Unlock()
	if v.lying++; v.lying == 1 {
		v.stuck = time.Now()
	}
}

// offered says how that ended. If the piece was not taken, the time that v lets
// other answers wait goes on.
func (v *visitor) offered(taken bool) {
	v.places.mu.Lock()
	defer v.places.mu.Unlock()
	switch v.lying--; {
	case v.lying == 0:
		v.stuck = time.Time{}
	case taken:
		v.stuck = time.Now()
	}
}

func (v *visitor) Write(b []byte) (int, error) {
	v.writes(time.Now(), 0)
	n, err := v.Conn.Write(b)
	v.writes(time.Time{}, n)
	return n, err
}

func (v *visitor) writes(since time.Time, taken int) {
	v.places.mu.Lock()
	defer v.places.mu.Unlock()
	v.full = since
	v.ahead = max(0, v.ahead-taken)
}

func (v *visitor) Read(b []byte) (int, error) {
	n, err := v.Conn.Read(b)
	v.places.mu.Lock()
	defer v.places.mu.Unlock()
	if !v.full.IsZero() {
		if v.ahead += n; v.ahead > mostAhead {
			return 0, errTooMuch
		}
	}
	return n, err
}

var errTooMuch = errors.New("the visitor sends and does not read")

func (v *visitor) Close() error {
	v.places.mu.Lock()
	delete(v.places.all, v)
	v.places.mu.Unlock()
	return v.Conn.Close()
}

// listener accepts visitors only.
//
// The readiness check connects every five seconds, from inside this Pod.
// Counted, it would take a place, push out a visitor who is waiting, and look
// like a failed handshake. So a connection from the Pod's own address is closed
// at once. A visitor always comes from the entrance, in another Pod.
type listener struct {
	net.Listener
	places *places
	own    func(netip.Addr) bool

	patience time.Duration
}

func (l *listener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if t, ok := c.RemoteAddr().(*net.TCPAddr); ok && l.own(t.AddrPort().Addr().Unmap()) {
			_ = c.Close()
			continue
		}
		small(c, askedAhead, answeredAhead)
		v := l.places.admit(&steady{Conn: c, patience: l.patience})
		if v == nil {
			_ = c.Close()
			continue
		}
		return v, nil
	}
}
