package router

import (
	"container/list"
	"context"
	"net"
	"net/http"
	"sync"
	"time"
)

// gateReportEvery is the least time between two reports of cut connections. A
// flood cuts one connection for each it opens, and a line for each of those
// would let a stranger write the log.
const gateReportEvery = time.Minute

// Gate bounds how many of a listener's connections may be waiting at once.
//
// On the tunnel, waiting means not authenticated. The tunnel sits behind a
// public load balancer, and until a peer has proved its client certificate it is
// a stranger holding this process's memory. On the egress listener it means that
// the policy has not let the connection through yet. Only Pods of the instance
// reach that listener, and it shares its process with the tunnel.
//
// At the bound a new connection is let in and the OLDEST waiting one is cut.
// Refusing the new one instead would turn the bound into a lockout: a stranger
// who filled it with silent connections would keep the operator out for as long
// as they were held. A healthy peer authenticates in a few round trips, so it
// is among the newest, and pushing it out takes max further connections within
// those round trips.
//
// There is no bound per source address, because the address is not the
// client's: see the README's "What a stranger may hold".
type Gate struct {
	max    int
	report func(cut int64)
	now    func() time.Time

	mu       sync.Mutex
	waiting  *list.List // of *gatedConn, oldest first
	cut      int64
	reported time.Time
}

// NewGate returns a gate that holds at most max waiting connections.
// report, when not nil, is called with the running total of cut connections, on
// the first cut and then at most once per gateReportEvery.
func NewGate(max int, report func(cut int64)) *Gate {
	return &Gate{max: max, report: report, now: time.Now, waiting: list.New()}
}

// Guard returns ln with every connection it accepts counted against the gate
// until the connection authenticates (ConnState) or closes.
func (g *Gate) Guard(ln net.Listener) net.Listener { return &gatedListener{Listener: ln, gate: g} }

// Waiting returns the number of connections that still count.
func (g *Gate) Waiting() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.waiting.Len()
}

// ConnState is the tunnel's http.Server.ConnState hook. It stops counting a
// connection once it is authenticated.
//
// On a TLS listener net/http reports StateActive only after the handshake has
// returned, and this listener's handshake returns only for a client certificate
// it verified and admitted. HTTP/2 reports it once the client's preface is read
// and HTTP/1 at the first request's first byte; a peer that authenticates and
// then says nothing stays counted until net/http's own deadline for those.
func (g *Gate) ConnState(c net.Conn, st http.ConnState) {
	if st != http.StateActive {
		return
	}
	if gc := gated(c); gc != nil {
		g.release(gc)
	}
}

// gated finds the gate's own connection in c, which TLS may have wrapped.
func gated(c net.Conn) *gatedConn {
	if gc, ok := c.(*gatedConn); ok {
		return gc
	}
	if t, ok := c.(interface{ NetConn() net.Conn }); ok {
		gc, _ := t.NetConn().(*gatedConn)
		return gc
	}
	return nil
}

// placeKey is where ConnContext puts a connection's place in the gate.
type placeKey struct{}

// ConnContext is an http.Server.ConnContext hook. It lets a handler say through
// the request's context that its connection has been let through (LetThrough).
func ConnContext(ctx context.Context, c net.Conn) context.Context {
	if gc := gated(c); gc != nil {
		return context.WithValue(ctx, placeKey{}, gc)
	}
	return ctx
}

// LetThrough stops counting the connection that a request came on. ctx is the
// request's.
func LetThrough(ctx context.Context) {
	if gc, ok := ctx.Value(placeKey{}).(*gatedConn); ok {
		gc.gate.release(gc)
	}
}

// admit counts c, cutting the oldest waiting connection if that is one too many.
func (g *Gate) admit(c net.Conn) net.Conn {
	gc := &gatedConn{Conn: c, gate: g}

	g.mu.Lock()
	gc.place = g.waiting.PushBack(gc)
	var oldest *gatedConn
	var total int64
	if g.waiting.Len() > g.max {
		oldest = g.waiting.Front().Value.(*gatedConn)
		g.forget(oldest)
		g.cut++
		if now := g.now(); g.report != nil && (g.reported.IsZero() || now.Sub(g.reported) >= gateReportEvery) {
			g.reported, total = now, g.cut
		}
	}
	g.mu.Unlock()

	// Outside the lock: Close takes it, and report is the caller's code.
	if oldest != nil {
		_ = oldest.Close()
	}
	if total > 0 {
		g.report(total)
	}
	return gc
}

func (g *Gate) release(gc *gatedConn) {
	g.mu.Lock()
	g.forget(gc)
	g.mu.Unlock()
}

// forget takes gc off the waiting list, if it is still on it. g.mu is held.
func (g *Gate) forget(gc *gatedConn) {
	if gc.place != nil {
		g.waiting.Remove(gc.place)
		gc.place = nil
	}
}

type gatedListener struct {
	net.Listener
	gate *Gate
}

func (l *gatedListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return l.gate.admit(c), nil
}

// gatedConn is an accepted connection and its place among those waiting.
type gatedConn struct {
	net.Conn
	gate  *Gate
	place *list.Element // nil once let through, cut or closed; under gate.mu
}

// NetConn returns the connection as it was accepted.
func (c *gatedConn) NetConn() net.Conn { return c.Conn }

func (c *gatedConn) Close() error {
	c.gate.release(c)
	return c.Conn.Close()
}
