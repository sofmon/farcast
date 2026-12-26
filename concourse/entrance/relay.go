package entrance

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"syscall"
	"time"

	"github.com/sofmon/farcast/concourse/greeting"
)

const (
	// most is the largest piece that is read and sent at once.
	most = 16 << 10

	// How much the operating system may hold for one connection. Linux takes
	// twice that, and counts it as memory of the container. A visitor on a far
	// continent gets about half a megabyte a second on one connection this way.
	visitorSends = 8 << 10
	visitorTakes = 64 << 10
	doorTakes    = 8 << 10
	doorSends    = 16 << 10

	// packet is what a piece costs beside its bytes, however small it is: the
	// headers of its packet, and the other side's answer to it. The 4% that the
	// lease adds stand for these only in large pieces.
	packet = 100

	// coming is what the packets of a new connection cost, on both sides and to
	// its end. An attempt to reach a door that does not answer costs no more.
	coming = 500

	// A visitor chooses how large the packets to him are. Below usual, each
	// one's header is counted by itself.
	usual  = 1200
	header = 66
)

// bounded sets how much the operating system reads ahead from the other side
// and how much it holds back for it.
func bounded(conn net.Conn, theySend, theyTake int) {
	if c, ok := conn.(interface {
		SetReadBuffer(int) error
		SetWriteBuffer(int) error
	}); ok {
		_ = c.SetReadBuffer(theySend)
		_ = c.SetWriteBuffer(theyTake)
	}
}

// segment is how much of a piece the other side lets into one packet, or 0 when
// nobody knows.
func segment(conn net.Conn) (n int) {
	c, ok := conn.(syscall.Conn)
	if !ok {
		return 0
	}
	raw, err := c.SyscallConn()
	if err != nil {
		return 0
	}
	_ = raw.Control(func(file uintptr) {
		n, _ = syscall.GetsockoptInt(int(file), syscall.IPPROTO_TCP, syscall.TCP_MAXSEG)
	})
	return max(n, 0)
}

// size is what a piece for one of the two sides counts, before the 4%.
func (v *visitor) size(to net.Conn, n int) int {
	size := n + packet
	if to == v.conn && v.segment > 0 && v.segment < usual {
		size += n / v.segment * header
	}
	return size
}

// visit is one encrypted connection from its greeting to its end.
func (s *Server) visit(v *visitor) {
	_ = v.conn.SetReadDeadline(time.Now().Add(s.limits.greeting))
	g, err := greeting.Read(v.conn)
	if err != nil {
		if v.context.Err() == nil {
			s.count(func(c *Counts) { c.Unreadable++ })
		}
		return
	}
	v.moved()
	_ = v.conn.SetReadDeadline(time.Time{})
	if !s.lead(v, g.Hostname) {
		s.count(func(c *Counts) { c.Unknown++ })
		return
	}

	// The visitor is read from now on, although there is nothing to read until
	// the door has answered: it is how one who leaves is noticed.
	joined := make(chan net.Conn, 1)
	up := make(chan struct{})
	go func() {
		defer close(up)
		defer v.end()
		defer s.catch(v)
		s.up(v, joined)
	}()
	defer func() {
		v.end()
		<-up
	}()

	// The greeting has its turn before the door is asked. The door has few
	// places, and one that waits there for our own speed would lose it.
	size := v.size(nil, len(g.Raw))
	if !s.wait(v, size+coming) {
		return
	}
	door := s.reach(v)
	if door == nil {
		if v.context.Err() == nil {
			s.count(func(c *Counts) { c.Unreachable++ })
		}
		return
	}
	if s.give(v, door, g.Raw, size) != nil {
		return
	}
	joined <- door
	if !s.down(v, door) {
		return
	}
	// The door is done. What it said last may still be on its way.
	_ = door.Close()
	s.sayGoodbye(v)
	<-up
}

// reach finds a door that answers. An application that is being replaced, or
// that starts again, has none for a moment, and the visitor waits for it. Each
// attempt is counted. The caller has waited for the first one's turn.
func (s *Server) reach(v *visitor) net.Conn {
	limit := time.Now().Add(s.limits.reach)
	for pause := s.limits.pause; ; pause = min(2*pause, s.limits.longPause) {
		for _, second := range []bool{false, true} {
			if (second || pause > s.limits.pause) && !s.wait(v, coming) || !s.options.Take(coming) {
				return nil
			}
			s.mu.Lock()
			to := v.to
			s.mu.Unlock()
			ctx, cancel := context.WithTimeout(v.context, s.limits.try)
			door, err := s.options.Dial(ctx, to, second)
			cancel()
			if err != nil {
				continue
			}
			if s.join(v, to, door) {
				return door
			}
			_ = door.Close()
			if v.context.Err() != nil {
				return nil
			}
		}
		if !time.Now().Add(pause).Before(limit) {
			return nil
		}
		select {
		case <-time.After(pause):
		case <-v.context.Done():
			return nil
		}
	}
}

// join gives a connection its door, unless it has ended or the hostname leads
// elsewhere by now.
func (s *Server) join(v *visitor, to Destination, door net.Conn) bool {
	bounded(door, doorSends, doorTakes)
	// Linux keeps the port of a connection that this side ended for a minute. A
	// stranger who only comes and goes could use up all ports that lead to one
	// door. Ended this way, none is kept.
	hard(door)
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, stays := s.visitors[v]; !stays || v.to != to {
		return false
	}
	v.door = door
	context.AfterFunc(v.context, func() { _ = door.Close() })
	return true
}

var (
	errOver = errors.New("the connection is over")
	errAway = errors.New("the other side is not there any more")
)

// hard makes the end of a connection throw away what the other side has not
// taken, and leave nothing behind in the operating system.
func hard(conn net.Conn) {
	if c, ok := conn.(interface{ SetLinger(int) error }); ok {
		_ = c.SetLinger(0)
	}
}

// send sends a piece to one of the two sides, when the lease and the speed allow
// it. errAway means that this side has ended the connection by itself.
func (s *Server) send(v *visitor, to net.Conn, piece []byte) error {
	size := v.size(to, len(piece))
	if !s.wait(v, size) {
		return errOver
	}
	return s.give(v, to, piece, size)
}

// give is send for a piece that has had its turn.
func (s *Server) give(v *visitor, to net.Conn, piece []byte, size int) error {
	if !s.options.Take(size) {
		return errOver
	}
	v.writes.Add(1)
	defer v.writes.Add(-1)
	_ = to.SetWriteDeadline(time.Now().Add(s.limits.piece))
	_, err := to.Write(piece)
	switch {
	case err == nil:
		v.moved()
		return nil
	case v.context.Err() != nil, errors.Is(err, os.ErrDeadlineExceeded):
		return errOver
	}
	return errAway
}

// down carries what the door says to the visitor. It returns true when the door
// has said everything, or when the connection was asked to end and is quiet.
func (s *Server) down(v *visitor, door net.Conn) bool {
	buf := make([]byte, most)
	for {
		n, err := door.Read(buf)
		if n > 0 {
			v.moved()
			if s.send(v, v.conn, buf[:n]) != nil {
				return false
			}
		}
		if err != nil {
			return errors.Is(err, io.EOF) || v.asked.Load()
		}
	}
}

// up carries what the visitor says to the door. It returns when the visitor's
// side has ended, and then the whole connection ends: an entrance that let one
// side go on alone would keep a place for somebody who is gone.
func (s *Server) up(v *visitor, joined <-chan net.Conn) {
	buf := make([]byte, most)
	var door net.Conn
	away := false
	for {
		n, err := v.conn.Read(buf)
		if n > 0 && !away {
			v.moved()
			if door == nil {
				select {
				case door = <-joined:
				case <-v.context.Done():
					return
				}
			}
			switch s.send(v, door, buf[:n]) {
			case errOver:
				return
			case errAway:
				// The door has ended. Its last words may still be on their way
				// to the visitor, and down finds the end by itself.
				away = true
			}
		}
		if err != nil {
			return
		}
	}
}

// sayGoodbye ends a connection in the way that loses nothing: it says that
// nothing more comes, and waits for the visitor to take what is on its way and
// to end it too. Until then the connection has its place, and it is the first
// one to lose it.
func (s *Server) sayGoodbye(v *visitor) {
	v.done.Store(true)
	if c, ok := v.conn.(interface{ CloseWrite() error }); ok {
		_ = c.CloseWrite()
	}
	_ = v.conn.SetReadDeadline(time.Now().Add(s.limits.farewell))
}
