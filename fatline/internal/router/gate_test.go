package router

import (
	"crypto/tls"
	"net"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"
)

// closeConn records whether it was closed.
type closeConn struct {
	net.Conn
	mu     sync.Mutex
	closed bool
}

func (c *closeConn) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	return nil
}

func (c *closeConn) isClosed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}

func TestGateCutsTheOldestAtItsBound(t *testing.T) {
	g := NewGate(2, nil)
	raw := []*closeConn{{}, {}, {}, {}}
	got := make([]net.Conn, len(raw))
	for i, c := range raw {
		got[i] = g.admit(c)
		if w := g.Waiting(); w > 2 {
			t.Fatalf("%d waiting after connection %d; the bound is 2", w, i)
		}
	}
	for i, want := range []bool{true, true, false, false} {
		if raw[i].isClosed() != want {
			t.Errorf("connection %d closed = %v, want %v", i, raw[i].isClosed(), want)
		}
	}
	// Closing one makes room, once however often it is closed.
	_ = got[2].Close()
	_ = got[2].Close()
	if g.Waiting() != 1 {
		t.Fatalf("%d waiting after a close, want 1", g.Waiting())
	}
	g.admit(&closeConn{})
	if raw[3].isClosed() {
		t.Error("a connection was cut with a place free")
	}
}

// The hook is handed the TLS connection, not the one the gate counted, and only
// StateActive says the handshake is over.
func TestGateForgetsAnAuthenticatedConnection(t *testing.T) {
	g := NewGate(1, nil)
	raw := &closeConn{}
	c := tls.Server(g.admit(raw), &tls.Config{})
	for _, st := range []http.ConnState{http.StateNew, http.StateIdle} {
		g.ConnState(c, st)
		if g.Waiting() != 1 {
			t.Fatalf("%v freed the place of a connection that has not authenticated", st)
		}
	}
	g.ConnState(c, http.StateActive)
	g.ConnState(c, http.StateActive)
	if g.Waiting() != 0 {
		t.Fatalf("%d waiting after authentication, want 0", g.Waiting())
	}
	for range 3 {
		g.admit(&closeConn{})
	}
	if raw.isClosed() {
		t.Error("an authenticated connection was cut")
	}
}

// A flood is reported, but not once per connection.
func TestGateReportsCutsSparingly(t *testing.T) {
	var got []int64
	g := NewGate(1, func(cut int64) { got = append(got, cut) })
	now := time.Unix(1_800_000_000, 0)
	g.now = func() time.Time { return now }

	for range 5 { // four cuts
		g.admit(&closeConn{})
	}
	now = now.Add(gateReportEvery)
	for range 3 {
		g.admit(&closeConn{})
	}
	if want := []int64{1, 5}; !slices.Equal(got, want) {
		t.Errorf("reported %v, want %v", got, want)
	}
}

func TestGateConcurrent(t *testing.T) {
	const bound = 8
	g := NewGate(bound, func(int64) {})
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			for range 500 {
				c := g.admit(&closeConn{})
				if w := g.Waiting(); w > bound {
					t.Errorf("%d waiting; the bound is %d", w, bound)
				}
				if i%2 == 0 {
					g.ConnState(c, http.StateActive)
				}
				_ = c.Close()
			}
		})
	}
	wg.Wait()
	if g.Waiting() != 0 {
		t.Errorf("%d waiting after every connection closed", g.Waiting())
	}
}
