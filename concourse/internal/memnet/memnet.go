// Package memnet has connections in memory for tests with a pretended clock. Those
// of the package net have no room for unread bytes and cannot end in one
// direction alone, and a real one lets no pretended time pass.
package memnet

import (
	"errors"
	"io"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// Front is a listener that a test puts connections into.
type Front struct {
	In     chan net.Conn
	Errs   chan error
	closed chan struct{}
	once   sync.Once
}

// NewFront makes one.
func NewFront() *Front {
	return &Front{In: make(chan net.Conn), Errs: make(chan error), closed: make(chan struct{})}
}

func (f *Front) Accept() (net.Conn, error) {
	select {
	case c := <-f.In:
		return c, nil
	case err := <-f.Errs:
		return nil, err
	case <-f.closed:
		return nil, net.ErrClosed
	}
}
func (f *Front) Close() error   { f.once.Do(func() { close(f.closed) }); return nil }
func (f *Front) Addr() net.Addr { return Addr("203.0.113.1:443") }

// Addr is an address.
type Addr string

func (Addr) Network() string  { return "tcp" }
func (a Addr) String() string { return string(a) }

// Side is one end of a connection in memory. Like a real one it can end in one
// direction alone, and has room for what nobody has read yet.
type Side struct {
	in, out *half
	remote  Addr
	gone    atomic.Bool
	Linger  atomic.Int64 // what SetLinger was told, or -1
	Got     atomic.Int64 // bytes that were read here
}

type half struct {
	mu            sync.Mutex
	changed       chan struct{}
	data          []byte
	room          int
	ended, broken bool // by the sender, and by the reader
	readBy, sent  time.Time
}

func newHalf() *half { return &half{changed: make(chan struct{}), room: 64 << 10} }

// Pipe makes a connection. near and far are the addresses of its two ends: ours
// is at near.
func Pipe(near, far string) (ours, theirs *Side) {
	a, b := newHalf(), newHalf()
	ours, theirs = &Side{in: a, out: b, remote: Addr(far)}, &Side{in: b, out: a, remote: Addr(near)}
	ours.Linger.Store(-1)
	theirs.Linger.Store(-1)
	return ours, theirs
}

// change does something to a half and wakes those who wait for it.
func (h *half) change(do func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	do()
	close(h.changed)
	h.changed = make(chan struct{})
}

// until waits for ready, for a change or for the deadline.
func (h *half) until(deadline func() time.Time, ready func() bool) error {
	for {
		h.mu.Lock()
		if ready() {
			return nil // with h.mu held
		}
		changed, end := h.changed, deadline()
		h.mu.Unlock()
		var late <-chan time.Time
		if !end.IsZero() {
			left := time.Until(end)
			if left <= 0 {
				return os.ErrDeadlineExceeded
			}
			late = time.After(left)
		}
		select {
		case <-changed:
		case <-late:
		}
	}
}

func (c *Side) Read(p []byte) (int, error) {
	h := c.in
	if err := h.until(func() time.Time { return h.readBy }, func() bool { return len(h.data) > 0 || h.ended || c.gone.Load() }); err != nil {
		return 0, err
	}
	n := copy(p, h.data)
	h.data = h.data[n:]
	over := n == 0
	h.mu.Unlock()
	switch {
	case c.gone.Load():
		return 0, net.ErrClosed
	case over:
		return 0, io.EOF
	}
	c.Got.Add(int64(n))
	h.change(func() {})
	return n, nil
}

func (c *Side) Write(p []byte) (n int, err error) {
	h := c.out
	for n < len(p) {
		if err := h.until(func() time.Time { return h.sent }, func() bool { return len(h.data) < h.room || h.broken || h.ended }); err != nil {
			return n, err
		}
		if h.broken || h.ended {
			h.mu.Unlock()
			return n, syscall.EPIPE
		}
		k := min(len(p)-n, h.room-len(h.data))
		h.data = append(h.data, p[n:n+k]...)
		h.mu.Unlock()
		h.change(func() {})
		n += k
	}
	return n, nil
}

func (c *Side) Close() error {
	if !c.gone.Swap(true) {
		c.in.change(func() { c.in.broken = true })
		c.out.change(func() {
			c.out.ended = true
			if c.Linger.Load() == 0 {
				c.out.data = nil // the hard end throws away what nobody has taken
			}
		})
	}
	return nil
}
func (c *Side) CloseWrite() error     { c.out.change(func() { c.out.ended = true }); return nil }
func (c *Side) SetLinger(n int) error { c.Linger.Store(int64(n)); return nil }
func (c *Side) LocalAddr() net.Addr   { return Addr("") }
func (c *Side) RemoteAddr() net.Addr  { return c.remote }
func (c *Side) SetDeadline(t time.Time) error {
	return errors.Join(c.SetReadDeadline(t), c.SetWriteDeadline(t))
}
func (c *Side) SetReadDeadline(t time.Time) error {
	c.in.change(func() { c.in.readBy = t })
	return nil
}
func (c *Side) SetWriteDeadline(t time.Time) error {
	c.out.change(func() { c.out.sent = t })
	return nil
}

// StopReading is what a program does that has ended: what comes now is refused.
func (c *Side) StopReading() { c.in.change(func() { c.in.broken = true }) }

// Unread is how many bytes have arrived here that nobody has read.
func (c *Side) Unread() int {
	c.in.mu.Lock()
	defer c.in.mu.Unlock()
	return len(c.in.data)
}

// Leads says whether what is written here arrives at to.
func (c *Side) Leads(to *Side) bool { return c.out == to.in }
