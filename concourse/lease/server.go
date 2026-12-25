package lease

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"slices"
	"sync"
	"syscall"
	"time"
)

const (
	// maxWaiting is how many connections may be open that have not shown
	// TechnoCore's certificate. TechnoCore needs one.
	maxWaiting = 64
	// maxOpen is how many may be open in all: those waiting, TechnoCore's own,
	// and those just cut whose goroutine has not ended yet. It bounds the
	// memory of the port at about maxOpen times maxWire.
	maxOpen = maxWaiting + 16
	// retryAccept is the pause after the machine had no file for a new
	// connection.
	retryAccept = 100 * time.Millisecond
)

// Entrance is what the visitors' entrance implements to answer TechnoCore.
type Entrance interface {
	// Visits is asked at every report and must not wait for anything.
	Visits() Visits
}

// PodMeter is what the separate meter implements.
type PodMeter interface {
	// Sent is every byte the Pod has sent since it started. With an error
	// TechnoCore gets no number, and counts the meter as silent.
	Sent() (uint64, error)
}

// Server answers TechnoCore, and nobody else, on one port. It serves either
// the entrance or the meter, never both: they have different keys.
type Server struct {
	config  *tls.Config
	answer  func(path string, body []byte) (int, []byte)
	timeout time.Duration // Timeout; tests shorten it

	mu      sync.Mutex
	waiting []net.Conn // not authenticated yet, oldest first
}

// NewEntranceServer answers for the visitors' entrance on LeasePort. own is
// the entrance's pair, and technocore the one certificate it accepts.
func NewEntranceServer(own KeyPair, technocore Certificate, holder *Holder, entrance Entrance) (*Server, error) {
	report := func() (int, []byte) { return encoded(encode(holder.Report(entrance.Visits()))) }
	return newServer(own, technocore, func(path string, body []byte) (int, []byte) {
		switch path {
		case pathReport:
			if len(body) != 0 {
				return http.StatusBadRequest, nil
			}
			return report()
		case pathGrant:
			g, err := DecodeGrant(body)
			if err != nil {
				return http.StatusBadRequest, nil
			}
			if holder.Accept(g) != nil {
				return http.StatusConflict, nil
			}
			return report()
		}
		return http.StatusNotFound, nil
	})
}

// NewMeterServer answers for the separate meter on MeterPort. own is the
// meter's pair, and technocore the one certificate it accepts.
func NewMeterServer(own KeyPair, technocore Certificate, meter PodMeter) (*Server, error) {
	return newServer(own, technocore, func(path string, body []byte) (int, []byte) {
		if path != pathMeter {
			return http.StatusNotFound, nil
		}
		if len(body) != 0 {
			return http.StatusBadRequest, nil
		}
		sent, err := meter.Sent()
		if err != nil {
			return http.StatusInternalServerError, nil
		}
		return encoded(encode(Meter{Version: Version, Sent: sent}))
	})
}

func encoded(body []byte, err error) (int, []byte) {
	if err != nil {
		return http.StatusInternalServerError, nil
	}
	return http.StatusOK, body
}

func newServer(own KeyPair, technocore Certificate, answer func(string, []byte) (int, []byte)) (*Server, error) {
	config, err := tlsConfig(own, technocore)
	if err != nil {
		return nil, err
	}
	return &Server{config: config, answer: answer, timeout: Timeout}, nil
}

// Serve answers on ln until ctx ends, and then returns nil. It closes ln, and
// returns after the last connection has ended.
//
// Any other return is an error of ln itself. The caller should end the program
// then: an entrance that TechnoCore cannot reach only waits for its lease to
// run out.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	var open sync.WaitGroup
	defer open.Wait()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer func() { _ = ln.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = ln.Close() })
	defer stop()

	places := make(chan struct{}, maxOpen)
	for {
		select {
		case places <- struct{}{}:
		case <-ctx.Done():
			return nil
		}
		conn, err := ln.Accept()
		if err != nil {
			<-places
			switch {
			case ctx.Err() != nil:
				return nil
			case outOfFiles(err):
				// Visitors can use up the files of this process. That must not
				// end the port that TechnoCore needs to close the site.
				select {
				case <-time.After(retryAccept):
				case <-ctx.Done():
				}
				continue
			}
			return errors.New("lease: the port for TechnoCore stopped accepting connections")
		}
		s.arrive(conn)
		open.Go(func() {
			defer func() { <-places }()
			s.serve(ctx, conn)
		})
	}
}

func outOfFiles(err error) bool {
	return slices.ContainsFunc([]error{syscall.EMFILE, syscall.ENFILE, syscall.ENOBUFS, syscall.ENOMEM},
		func(full error) bool { return errors.Is(err, full) })
}

// serve answers one question and closes the connection.
func (s *Server) serve(ctx context.Context, conn net.Conn) {
	defer func() { _ = conn.Close() }()
	defer s.leave(conn)
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	arrived := time.Now()
	if conn.SetDeadline(arrived.Add(s.timeout)) != nil {
		return
	}

	secure := tls.Server(&capped{Conn: conn, left: maxWire}, s.config)
	if secure.HandshakeContext(ctx) != nil {
		return // a stranger. There is nothing to say, and nobody to say it to
	}
	s.leave(conn)

	if answer := s.reply(bufio.NewReader(secure), arrived); answer != nil {
		_, _ = secure.Write(answer)
	}
}

// reply reads one question and returns the answer to it. It returns nothing
// when what came was not a question at all, or when it was read too late.
//
// arrived is when the connection came. The deadline on it is not enough by
// itself: it is a timer, and when this process or its machine stood still, a
// grant that was waiting may be read before the timer rings. TechnoCore gave
// up on that grant long ago, and may have given its bytes to something else.
// time.Since counts on the monotonic clock, so the time of day moves nothing.
func (s *Server) reply(r *bufio.Reader, arrived time.Time) []byte {
	request, err := http.ReadRequest(r)
	if err != nil {
		return nil
	}
	// Read to its end before any answer: closing a connection with unread
	// bytes throws away the answer that is still on its way.
	body, err := readBody(request.Body, request.ContentLength)
	if err != nil || request.Method != http.MethodPost {
		return answerBytes(http.StatusBadRequest, nil)
	}
	if time.Since(arrived) > s.timeout {
		return nil // TechnoCore began to wait before arrived, so nobody listens
	}
	return answerBytes(s.answer(request.RequestURI, body))
}

// arrive counts a connection that has not shown its certificate yet. When
// there are too many, the OLDEST is cut and not the new one.
//
// Otherwise a few silent connections would keep TechnoCore out, no lease could
// be renewed, and the site would close. TechnoCore proves itself within
// milliseconds, so it is among the newest. This holds against silent and slow
// strangers. Against a real flood the port's NetworkPolicy is the wall.
func (s *Server) arrive(conn net.Conn) {
	s.mu.Lock()
	s.waiting = append(s.waiting, conn)
	var oldest net.Conn
	if len(s.waiting) > maxWaiting {
		oldest = s.waiting[0]
		s.waiting = slices.Delete(s.waiting, 0, 1)
	}
	s.mu.Unlock()
	if oldest != nil {
		_ = oldest.Close()
	}
}

// leave stops counting conn, if it is still counted.
func (s *Server) leave(conn net.Conn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := slices.Index(s.waiting, conn); i >= 0 {
		s.waiting = slices.Delete(s.waiting, i, i+1)
	}
}
