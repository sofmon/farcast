package door

import (
	"errors"
	"net"
	"os"
	"sync"
	"time"
)

// patience is how long a visitor may take nothing of an answer before it ends
// (ADR 0026 decision 5).
const patience = 10 * time.Second

// steady is a connection that gives up writing when the other side has taken
// nothing for a while.
//
// A limit on the whole answer would not do: a visitor with a slow line who
// takes a large file bit by bit is fine, however long it takes. So the time
// begins again with every piece that got away.
//
// It sees a connection as a whole. With HTTP/2 a visitor can go on taking one
// answer and leave another one lying, and only the server's own limit for each
// answer sees that (answer.go).
type steady struct {
	net.Conn
	patience time.Duration

	mu sync.Mutex
	// until is the limit that somebody above has set, the server for example
	// when it ends a connection. The earlier of the two counts.
	until time.Time
}

func (c *steady) SetDeadline(t time.Time) error {
	return errors.Join(c.SetReadDeadline(t), c.SetWriteDeadline(t))
}

// SetWriteDeadline also ends a Write that is waiting, if t has passed.
func (c *steady) SetWriteDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.until = t
	return c.Conn.SetWriteDeadline(t)
}

// begin sets the limit for one piece, and says whether it is ours and not the
// one from above.
func (c *steady) begin() (ours bool, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	limit := time.Now().Add(c.patience)
	if !c.until.IsZero() && c.until.Before(limit) {
		return false, c.Conn.SetWriteDeadline(c.until)
	}
	return true, c.Conn.SetWriteDeadline(limit)
}

func (c *steady) Write(b []byte) (int, error) {
	written := 0
	for {
		ours, err := c.begin()
		if err != nil {
			return written, err
		}
		n, err := c.Conn.Write(b[written:])
		written += n
		// Time was up, but something was taken in it: go on. A limit from above
		// that was set in the meantime ends the next round.
		if n > 0 && ours && errors.Is(err, os.ErrDeadlineExceeded) {
			continue
		}
		return written, err
	}
}

// What the operating system keeps of one connection counts against the
// container's memory limit, beside the door's own memory. Left alone, it grows
// to several megabytes for each connection that somebody reads slowly. There
// can be 64 connections of visitors, and 512 to the application.
const (
	askedAhead    = 16 << 10 // what a visitor sends before the door reads it
	answeredAhead = 64 << 10 // what the door sends before the visitor takes it
	saidAhead     = 16 << 10 // what the application says before the door reads it
	toldAhead     = 8 << 10  // requests on their way to the application
)

// small sets how much the operating system keeps for c in each direction. It
// may keep up to twice as much. A connection that takes no such limit works
// without it.
func small(c net.Conn, read, write int) {
	if t, ok := c.(interface {
		SetReadBuffer(int) error
		SetWriteBuffer(int) error
	}); ok {
		_ = t.SetReadBuffer(read)
		_ = t.SetWriteBuffer(write)
	}
}
