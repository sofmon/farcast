package netcopy

import (
	"errors"
	"io"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

// boundedBuffer is what each direction of a bounded relay copies through. A TLS
// record holds 16 KiB of an application's bytes, so a larger one would mostly
// wait for more. It is held for as long as the relay lasts.
const boundedBuffer = 16 << 10

// Limits bound a relay between two connections.
type Limits struct {
	// Idle ends the relay once no byte has moved in either direction for so
	// long. A direction that moves keeps the other one open.
	Idle time.Duration
	// Hold, when not nil, is told how many bytes were read and says how long to
	// hold them back before they are passed on. A sender that is held back
	// stops being read, and TCP slows it down.
	Hold func(n int) time.Duration
}

// Bounded is Duplex between two connections and within limits. It takes the
// deadlines of both for itself.
//
// An end of either side is passed on to the other as an end of what is written
// to it, so each can still finish its answer. Anything but a clean end closes
// both. idle reports that the relay ended because it was silent.
func Bounded(client, upstream net.Conn, lim Limits) (up, down int64, idle bool) {
	r := &bounded{lim: lim, start: time.Now(), abort: func() {
		_ = client.Close()
		_ = upstream.Close()
	}}
	var other sync.WaitGroup
	other.Go(func() { up = r.oneWay(upstream, client) })
	down = r.oneWay(client, upstream)
	other.Wait()
	return up, down, r.idle.Load()
}

type bounded struct {
	lim   Limits
	start time.Time
	abort func()
	last  atomic.Int64 // when a byte last moved, as time since start
	idle  atomic.Bool
}

func (r *bounded) moved() { r.last.Store(int64(time.Since(r.start))) }

// deadline is when the relay will have been silent for too long, if nothing
// moves until then.
func (r *bounded) deadline() time.Time {
	return r.start.Add(time.Duration(r.last.Load()) + r.lim.Idle)
}

// again reports whether an operation that ended with err is to be tried once
// more: its deadline passed, and meanwhile the other direction moved. If
// nothing moved, the relay is over for being silent.
func (r *bounded) again(err error) bool {
	if !errors.Is(err, os.ErrDeadlineExceeded) {
		return false
	}
	if time.Now().Before(r.deadline()) {
		return true
	}
	r.idle.Store(true)
	return false
}

// oneWay copies src to dst until src ends, and returns how much arrived.
func (r *bounded) oneWay(dst, src net.Conn) (n int64) {
	buf := make([]byte, boundedBuffer)
	for {
		_ = src.SetReadDeadline(r.deadline())
		got, err := src.Read(buf)
		if got > 0 {
			r.moved()
			if r.lim.Hold != nil {
				time.Sleep(r.lim.Hold(got))
			}
			wrote, ok := r.write(dst, buf[:got])
			n += wrote
			if !ok {
				r.abort()
				return n
			}
		}
		switch {
		case err == nil || r.again(err):
		case errors.Is(err, io.EOF):
			if cw, ok := dst.(interface{ CloseWrite() error }); ok {
				_ = cw.CloseWrite()
			}
			return n
		default:
			r.abort()
			return n
		}
	}
}

func (r *bounded) write(dst net.Conn, b []byte) (n int64, ok bool) {
	for len(b) > 0 {
		_ = dst.SetWriteDeadline(r.deadline())
		wrote, err := dst.Write(b)
		if wrote > 0 {
			r.moved()
			n += int64(wrote)
			b = b[wrote:]
		}
		if err != nil && !r.again(err) {
			return n, false
		}
	}
	return n, true
}

// Prefixed is c with b to be read before what c itself delivers: bytes that
// somebody already took off c to look at them.
func Prefixed(c net.Conn, b []byte) net.Conn {
	if len(b) == 0 {
		return c
	}
	return &prefixed{Conn: c, b: b}
}

type prefixed struct {
	net.Conn
	b []byte
}

func (p *prefixed) Read(out []byte) (int, error) {
	if len(p.b) == 0 {
		return p.Conn.Read(out)
	}
	n := copy(out, p.b)
	if p.b = p.b[n:]; len(p.b) == 0 {
		p.b = nil
	}
	return n, nil
}

// CloseWrite ends what is written to the connection, if it can.
func (p *prefixed) CloseWrite() error {
	if cw, ok := p.Conn.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return nil
}
