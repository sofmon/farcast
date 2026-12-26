// Package entrance is the part of the visitors' entrance that strangers reach
// ([ADR 0026] decisions 4, 5 and 10).
//
// It reads which hostname a connection is for, finds the application's door,
// and carries the encrypted bytes between the two. It cannot open them: it has
// no key of any site, and this package uses no TLS, HTTP or certificate library,
// not even through another package. The program around it translates the route
// record and the lease into the plain values here.
//
// # What keeps it cheap
//
// Every byte is taken from TechnoCore's lease before it is sent, in both
// directions. Without a lease both ports are shut. All visitors together share
// one speed, and one internet address gets at most half of it.
//
// # What keeps it open for others
//
// There is a limit for all connections together and one for each address. At a
// limit, a new connection takes the place of another one: of one that has not
// said yet where it wants to go, or else of the one that has been idle longest.
// If the new one were refused, strangers would only have to come first and stay.
// When everybody came a moment ago, lots are drawn between them and the new one.
// Otherwise a visitor who has just come and is still saying hello would always
// go first, or always find the door closed.
//
// It writes no address, no hostname and no path anywhere.
//
// [ADR 0026]: ../../docs/adr/0026-publishing-an-application.md
package entrance

import (
	"context"
	"errors"
	"maps"
	"math/rand/v2"
	"net"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/sofmon/farcast/concourse/internal/lots"
)

// Destination is the application that a hostname leads to.
type Destination struct{ Namespace, Application, Origin string }

// Table is what the route record says to the entrance.
type Table struct {
	Revision  uint64
	Hostnames map[string]Destination
}

// Options is what the program gives to the entrance.
type Options struct {
	// Take asks the lease for n bytes before they are sent.
	Take func(n int) bool

	// Cost is what n bytes count for the speed, as they do for the lease.
	Cost func(n uint64) uint64

	// Dial opens a connection to the door of an application, by its own
	// Service, or by the second one, which also lists Pods that are not ready.
	Dial func(ctx context.Context, to Destination, second bool) (net.Conn, error)
}

// limits are first guesses. The walks measure them.
type limits struct {
	all, perAddress int // connections

	stay      time.Duration // nobody loses a place earlier, except by lot
	greeting  time.Duration // to say where it wants to go
	reach     time.Duration // for an application whose Pod is not there yet
	try       time.Duration // one attempt to reach a door
	pause     time.Duration // between two attempts, and twice as long each time
	longPause time.Duration // but never longer than this
	piece     time.Duration // for a piece that somebody does not take
	idle      time.Duration // without a byte in either direction
	quiet     time.Duration // after which a connection that should end does
	move      time.Duration // and the longest it may take when a hostname leads elsewhere
	farewell  time.Duration // for the visitor to take the last of it and to end
	sweep     time.Duration // how often the limits of time are looked at
}

var standard = limits{
	all: 512, perAddress: 16,
	stay:      300 * time.Millisecond,
	greeting:  5 * time.Second,
	reach:     10 * time.Second,
	try:       time.Second,
	pause:     250 * time.Millisecond,
	longPause: 2 * time.Second,
	piece:     16 * time.Second,
	idle:      2 * time.Minute,
	quiet:     time.Second,
	move:      time.Minute,
	farewell:  time.Minute,
	sweep:     500 * time.Millisecond,
}

// Counts are for TechnoCore and for the log. They only go up.
type Counts struct {
	Connections uint64 // that came in
	Displaced   uint64 // that had to make room for another one
	Full        uint64 // that found no place
	Unreadable  uint64 // whose greeting or request was not one
	Unknown     uint64 // for a hostname that is not open
	Unreachable uint64 // whose application had no Pod that answered
	Faults      uint64 // that ended by a fault of this program
}

// Refused is how many were turned away.
func (c Counts) Refused() uint64 {
	return c.Displaced + c.Full + c.Unreadable + c.Unknown + c.Unreachable + c.Faults
}

// Server is the entrance.
type Server struct {
	options Options
	limits  limits
	pace    *pace // of all visitors together

	mu        sync.Mutex
	open      *opened // nil while both ports are shut
	speed     float64 // bytes a second for all, 0 for none
	table     map[string]Destination
	seen      map[string]bool // hostnames whose CAA record was seen
	revision  uint64          // that has taken effect everywhere
	visitors  map[*visitor]struct{}
	addresses map[netip.Addr]*address
	lots      lots.Lots
	counts    Counts
}

// opened is one time that the ports are open.
type opened struct {
	listeners []net.Listener
	over      chan struct{} // closed when nobody comes in any more
	visits    sync.WaitGroup
}

// address is one internet address with at least one connection, or with a debt.
type address struct {
	pace *pace
	open int
	lots lots.Lots
}

// visitor is one connection from outside.
type visitor struct {
	conn    net.Conn
	from    *address
	began   time.Time
	segment int          // how much the visitor lets into one packet
	last    atomic.Int64 // when the last byte went through, in Unix nanoseconds
	waits   atomic.Int32 // pieces that wait for our own speed
	writes  atomic.Int32 // pieces that are being written
	asked   atomic.Bool  // to end: its door is closed, and what it said last goes out
	done    atomic.Bool  // only waits for the visitor to end
	context context.Context
	cancel  context.CancelFunc
	gone    chan struct{} // closed when nothing of it runs any more

	// These belong to Server.mu.
	hostname string // "" until it has said where it wants to go
	to       Destination
	door     net.Conn
	until    time.Time // it ends when it is quiet, or at this time
}

// New makes an entrance that is shut and knows no hostname.
func New(o Options) *Server {
	return &Server{
		options: o, limits: standard, pace: newPace(),
		table: map[string]Destination{}, seen: map[string]bool{},
		visitors: map[*visitor]struct{}{}, addresses: map[netip.Addr]*address{},
		lots: lots.Lots{Stay: standard.stay},
	}
}

// Open lets visitors in: on encrypted those that a hostname's application
// answers, and on plain those that are sent there. It closes both listeners
// again. The entrance must be shut, and the last channel that Open returned must
// have given its value.
//
// The channel gives one value when the last connection has ended: nil after
// Shut or End, or an error when a listener broke. The program should end then.
func (s *Server) Open(encrypted, plain net.Listener) <-chan error {
	o := &opened{listeners: []net.Listener{encrypted, plain}, over: make(chan struct{})}
	s.mu.Lock()
	s.open = o
	s.mu.Unlock()

	result := make(chan error, 1)
	var doors sync.WaitGroup
	broken := make(chan struct{}, 2)
	for ln, welcome := range map[net.Listener]func(*visitor){encrypted: s.visit, plain: s.redirect} {
		doors.Go(func() {
			if !s.accept(o, ln, welcome) {
				broken <- struct{}{}
				s.Shut()
			}
		})
	}
	go func() {
		ticks := time.NewTicker(s.limits.sweep)
		defer ticks.Stop()
		all := make(chan struct{})
		go func() {
			doors.Wait()
			o.visits.Wait()
			close(all)
		}()
		for {
			select {
			case now := <-ticks.C:
				s.sweep(now)
			case <-all:
				if len(broken) > 0 {
					result <- errors.New("a port for visitors stopped accepting connections")
				}
				close(result)
				return
			}
		}
	}()
	return result
}

// Shut shuts both ports and ends every connection now. Without an open entrance
// it does nothing.
func (s *Server) Shut() {
	s.mu.Lock()
	o := s.open
	s.open = nil
	all := slices.Collect(maps.Keys(s.visitors))
	for _, v := range all {
		s.forget(v)
	}
	s.mu.Unlock()
	if o != nil {
		o.shut()
	}
	for _, v := range all {
		v.end()
	}
}

// End shuts both ports, and ends each connection when it is quiet, or after
// this time.
func (s *Server) End(after time.Duration) {
	s.mu.Lock()
	o := s.open
	s.open = nil
	for v := range s.visitors {
		v.until = time.Now().Add(after)
	}
	s.mu.Unlock()
	if o != nil {
		o.shut()
	}
}

func (o *opened) shut() {
	close(o.over)
	for _, ln := range o.listeners {
		_ = ln.Close()
	}
}

// SetSpeed is how fast all visitors together may be served, in megabits a
// second.
func (s *Server) SetSpeed(mbps uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.speed = float64(mbps) * 1e6 / 8
	s.pace.set(s.speed)
	for _, a := range s.addresses {
		a.pace.set(s.speed / 2)
	}
}

// SetTable changes which hostnames are open. It returns when the connections
// for those that are not open any more have ended, and only then the entrance
// says that it works with this revision. The connections for a hostname that
// leads to another application now end when they are quiet, within a minute.
//
// A hostname that is new here is not open before SetSeen.
func (s *Server) SetTable(t Table) {
	s.mu.Lock()
	var closed []*visitor
	for v := range s.visitors {
		if v.hostname == "" {
			continue
		}
		switch to, ok := t.Hostnames[v.hostname]; {
		case !ok:
			closed = append(closed, v)
			s.forget(v)
		case to == v.to:
		case v.door == nil:
			v.to = to
		case v.until.IsZero():
			v.until = time.Now().Add(s.limits.move)
		}
	}
	s.table = maps.Clone(t.Hostnames)
	maps.DeleteFunc(s.seen, func(hostname string, _ bool) bool { _, ok := t.Hostnames[hostname]; return !ok })
	s.mu.Unlock()

	s.endAll(closed)
	s.mu.Lock()
	s.revision = t.Revision
	s.mu.Unlock()
}

// SetSeen says whether the CAA record of a hostname was seen and is right. If
// not, its connections have ended when this returns.
func (s *Server) SetSeen(hostname string, seen bool) {
	s.mu.Lock()
	var closed []*visitor
	if _, ok := s.table[hostname]; ok {
		s.seen[hostname] = seen
	}
	if !seen {
		for v := range s.visitors {
			if v.hostname == hostname {
				closed = append(closed, v)
				s.forget(v)
			}
		}
	}
	s.mu.Unlock()
	s.endAll(closed)
}

func (s *Server) endAll(vs []*visitor) {
	for _, v := range vs {
		v.end()
	}
	for _, v := range vs {
		<-v.gone
	}
}

// Counts are the counts so far, and the revision that has taken effect.
func (s *Server) Counts() (c Counts, revision uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.counts, s.revision
}

func (s *Server) count(add func(*Counts)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	add(&s.counts)
}

// accept lets connections in until the ports are shut. It returns false when the
// listener broke.
func (s *Server) accept(o *opened, ln net.Listener, welcome func(*visitor)) bool {
	for {
		conn, err := ln.Accept()
		switch {
		case err == nil:
		case o.isOver():
			return true
		case outOfFiles(err):
			// Visitors can use up the files of this process. That passes.
			select {
			case <-time.After(100 * time.Millisecond):
			case <-o.over:
			}
			continue
		default:
			return false
		}
		if v := s.admit(o, conn); v != nil {
			go func() {
				defer o.visits.Done()
				defer s.leave(v)
				defer s.catch(v)
				welcome(v)
			}()
		}
	}
}

func (o *opened) isOver() bool {
	select {
	case <-o.over:
		return true
	default:
		return false
	}
}

func outOfFiles(err error) bool {
	return slices.ContainsFunc([]error{syscall.EMFILE, syscall.ENFILE, syscall.ENOBUFS, syscall.ENOMEM, syscall.ECONNABORTED},
		func(full error) bool { return errors.Is(err, full) })
}

// admit gives a connection a place, or closes it and returns nil.
func (s *Server) admit(o *opened, conn net.Conn) *visitor {
	now := time.Now()
	s.mu.Lock()
	if s.open != o {
		s.mu.Unlock()
		_ = conn.Close()
		return nil
	}
	s.counts.Connections++
	key := addressOf(conn)
	from := s.addresses[key]
	if from == nil {
		from = &address{pace: newPace(), lots: lots.Lots{Stay: s.limits.stay}}
		from.pace.set(s.speed / 2)
		s.addresses[key] = from
	}
	s.lots.Came(now)
	from.lots.Came(now)
	var out *visitor
	among, places := (*address)(nil), 0
	switch {
	case from.open >= s.limits.perAddress:
		among, places = from, s.limits.perAddress
	case len(s.visitors) >= s.limits.all:
		places = s.limits.all
	}
	if places > 0 {
		out = s.first(among, now)
		if out == nil {
			out = s.drawn(among, places)
		}
		if out == nil {
			s.counts.Full++
			s.mu.Unlock()
			_ = conn.Close()
			return nil
		}
		s.forget(out)
		s.counts.Displaced++
	}
	bounded(conn, visitorSends, visitorTakes)
	hard(conn)
	v := &visitor{conn: conn, from: from, began: now, segment: segment(conn), gone: make(chan struct{})}
	v.context, v.cancel = context.WithCancel(context.Background())
	v.last.Store(now.UnixNano())
	s.visitors[v] = struct{}{}
	from.open++
	o.visits.Add(1)
	s.mu.Unlock()

	if out != nil {
		out.end()
	}
	return v
}

// first is the connection that loses its place, among those of one address or,
// with nil, among all. s.mu is held.
func (s *Server) first(from *address, now time.Time) *visitor {
	var out *visitor
	for v := range s.visitors {
		if (from == nil || v.from == from) && now.Sub(v.began) >= s.limits.stay && (out == nil || v.before(out)) {
			out = v
		}
	}
	return out
}

// drawn is the one whose place the new one gets by lot, or nil. s.mu is held.
func (s *Server) drawn(from *address, places int) *visitor {
	came := &s.lots
	if from != nil {
		came = &from.lots
	}
	if !came.Wins(places) {
		return nil
	}
	n := rand.IntN(places)
	for v := range s.visitors {
		if from == nil || v.from == from {
			if n--; n < 0 {
				return v
			}
		}
	}
	return nil
}

// before reports whether v loses its place before w: first those that are done,
// then those that have not said where they want to go, by their age, and then
// the others, by how long they have been idle. Waiting for our own speed counts
// as idle here: strangers can wait there for as long as they like, and an honest
// visitor is idle during each trip across the network.
func (v *visitor) before(w *visitor) bool {
	if a, b := v.rank(), w.rank(); a != b {
		return a < b
	}
	if v.rank() == 1 {
		return v.began.Before(w.began)
	}
	return v.last.Load() < w.last.Load()
}

func (v *visitor) rank() int {
	switch {
	case v.done.Load():
		return 0
	case v.hostname == "":
		return 1
	}
	return 2
}

// forget takes away a connection's place. s.mu is held.
func (s *Server) forget(v *visitor) {
	if _, ok := s.visitors[v]; ok {
		delete(s.visitors, v)
		v.from.open--
	}
}

// leave is the end of a connection. Nothing of it runs after this.
func (s *Server) leave(v *visitor) {
	v.end()
	s.mu.Lock()
	s.forget(v)
	door := v.door
	s.mu.Unlock()
	if door != nil {
		_ = door.Close()
	}
	close(v.gone)
}

// catch keeps a fault in the work for one connection from ending all others.
func (s *Server) catch(*visitor) {
	if recover() != nil {
		s.count(func(c *Counts) { c.Faults++ })
	}
}

// end makes everything that waits for this connection stop. What the visitor has
// not taken yet is thrown away: the system would hold it for minutes, for as
// many connections as come and go, and no limit here would count it.
func (v *visitor) end() {
	v.cancel()
	_ = v.conn.Close()
}

func (v *visitor) moved() { v.last.Store(time.Now().UnixNano()) }

// sweep ends the connections whose time is over.
func (s *Server) sweep(now time.Time) {
	s.mu.Lock()
	var over []*visitor
	for v := range s.visitors {
		still := now.Sub(time.Unix(0, v.last.Load()))
		busy := v.waits.Load() > 0 || v.writes.Load() > 0 || v.done.Load()
		switch {
		case still > s.limits.idle && !busy, !v.until.IsZero() && !now.Before(v.until):
			over = append(over, v)
			s.forget(v)
		case !v.until.IsZero() && still > s.limits.quiet && !busy && !v.asked.Swap(true):
			// The system may still hold something that a slow line has not
			// carried yet. So the visitor is only told that nothing comes.
			if v.door == nil {
				over = append(over, v)
				s.forget(v)
			} else {
				_ = v.door.Close()
			}
		}
	}
	// Whoever comes back at once finds the debt from before.
	maps.DeleteFunc(s.addresses, func(_ netip.Addr, a *address) bool { return a.open == 0 && !a.pace.inDebt(now) })
	s.mu.Unlock()
	for _, v := range over {
		v.end()
	}
}

// lead writes down where a connection wants to go, and says whether that is
// open.
func (s *Server) lead(v *visitor, hostname string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	to, ok := s.table[hostname]
	if _, stays := s.visitors[v]; !stays || !ok || !s.seen[hostname] {
		return false
	}
	v.hostname, v.to = hostname, to
	return true
}

func addressOf(conn net.Conn) netip.Addr {
	at, err := netip.ParseAddrPort(conn.RemoteAddr().String())
	if err != nil {
		return netip.Addr{}
	}
	return at.Addr().Unmap().WithZone("")
}
