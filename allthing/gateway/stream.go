//go:build go1.27

package gateway

import (
	"context"
	jsonv2 "encoding/json/v2"
	"errors"
	"net/http"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/sofmon/farcast/allthing/router"
)

const (
	// maxPiece is how much of an answer one event holds. A character can take
	// six times its size in JSON, and no event may be larger than 1 MiB.
	maxPiece = 128 << 10
	// maxStreamed is the longest answer, as the contract has it.
	maxStreamed = 16 << 20
	// beat is less than Heartbeat, which is a promise.
	beat = Heartbeat * 2 / 3
)

var (
	upstream  = &Refusal{CodeUpstream, "the model stopped answering"}
	overlong  = &Refusal{CodeTooLarge, "the answer is longer than the model can give"}
	errCaller = errors.New("gateway: the caller does not take the answer")
)

// chat answers now or says why not, for applications and for the operator.
// What it can refuse, it refuses before it reads a word.
func (s *Server) chat(w http.ResponseWriter, r *http.Request) {
	owner := s.caller(r)
	terms, err := ReadTerms(r.Header)
	if err != nil {
		fail(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), answerWithin)
	err = s.Engine.Answerable(ctx, owner, terms.Privacy, terms.Depth)
	cancel()
	if err != nil {
		fail(w, err)
		return
	}
	stop, err := s.talking.enter(r.Context(), owner)
	if err != nil {
		fail(w, err)
		return
	}
	defer stop()
	leave, err := s.reading.enter(r.Context(), owner)
	if err != nil {
		fail(w, err)
		return
	}
	messages, err := ReadMessages(w, r)
	leave()
	if err != nil {
		fail(w, err)
		return
	}

	out := &stream{w: w, conn: http.NewResponseController(w), writing: make(chan struct{}, 1)}
	served, err := func() (router.Served, error) {
		// However this ends, the beat ends with it: one that wrote to a call
		// that is over would end the process.
		defer out.beat()()
		return s.Engine.Chat(r.Context(), owner, terms.Privacy, terms.Depth, messages, out.piece)
	}()
	if err != nil {
		if !out.begun {
			// Nothing was sent, so the whole answer can still be a refusal.
			if r := words(err, upstream); r == upstream {
				refuse(w, r)
			} else {
				fail(w, err)
			}
			return
		}
		refusal := words(err, upstream)
		_ = out.event(EventError, ErrorBody{Code: refusal.Code, Message: refusal.Message})
		return
	}
	_ = out.event(EventDone, Served{Served: served.Privacy, Depth: served.Depth, Usage: Usage(served.Usage)})
}

// stream is an answer on its way. The status line goes out with the first
// event, so that what fails before one is a refusal like any other.
type stream struct {
	w    http.ResponseWriter
	conn *http.ResponseController

	// writing holds one token while an event is written. It is not a Mutex,
	// so that a test can own the clock while something waits for it.
	writing chan struct{}
	begun   bool
	sent    int
}

// beat sends an event every so often until the returned function is called,
// which waits for the last one.
func (s *stream) beat() (stop func()) {
	quit, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		t := time.NewTicker(beat)
		defer t.Stop()
		for {
			select {
			case <-quit:
				return
			case <-t.C:
				_ = s.event(EventState, StateData{})
			}
		}
	}()
	return func() { close(quit); <-done }
}

// piece passes on a piece of the answer, in more than one event if it is long.
func (s *stream) piece(content string) error {
	if !utf8.ValidString(content) {
		return upstream
	}
	if s.sent += len(content); s.sent > maxStreamed {
		return overlong
	}
	for len(content) > 0 {
		n := min(len(content), maxPiece)
		for n < len(content) && !utf8.RuneStart(content[n]) {
			n--
		}
		if err := s.event(EventDelta, DeltaData{Content: content[:n]}); err != nil {
			return err
		}
		content = content[n:]
	}
	return nil
}

// event writes one, and does not wait long for a caller that does not read:
// others wait for the same model.
func (s *stream) event(name string, data any) error {
	body, err := jsonv2.Marshal(data)
	if err != nil {
		return upstream
	}
	s.writing <- struct{}{}
	defer func() { <-s.writing }()
	_ = s.conn.SetWriteDeadline(time.Now().Add(sendWithin))
	if !s.begun {
		s.begun = true
		s.w.Header().Set("Content-Type", "text/event-stream")
		s.w.WriteHeader(http.StatusOK)
	}
	if _, err := s.w.Write([]byte("event: " + name + "\ndata: " + string(body) + "\n\n")); err != nil {
		return errCaller
	}
	if s.conn.Flush() != nil {
		return errCaller
	}
	return nil
}

// write answers with a document.
func write(w http.ResponseWriter, status int, body any) {
	b, err := jsonv2.Marshal(body)
	if err != nil {
		// Only text that is not text can do this, and storage gives none.
		w.Header().Set(HeaderCode, broken.Code)
		w.WriteHeader(HTTPStatus(broken.Code))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	// Twice, because a refusal may first have to wait for the body it refuses.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(2 * sendWithin))
	w.WriteHeader(status)
	_, _ = w.Write(b)
}

// places bounds how many calls are at one thing at once, all together and for
// each owner, so that one application cannot take every place.
type places struct {
	all  chan struct{}
	each int

	mu   *sync.Mutex
	mine map[string]chan struct{}
}

func newPlaces(all, each int) places {
	return places{all: make(chan struct{}, all), each: each, mu: &sync.Mutex{}, mine: map[string]chan struct{}{}}
}

var busy = &Refusal{CodeUnavailable, "too much is being asked at once"}

// enter waits a moment for a place, and returns what gives it back.
func (p places) enter(ctx context.Context, owner string) (leave func(), err error) {
	p.mu.Lock()
	mine, ok := p.mine[owner]
	if !ok {
		mine = make(chan struct{}, p.each)
		p.mine[owner] = mine
	}
	p.mu.Unlock()
	late := time.NewTimer(time.Second)
	defer late.Stop()
	for _, c := range []chan struct{}{mine, p.all} {
		select {
		case c <- struct{}{}:
			continue
		case <-late.C:
		case <-ctx.Done():
		}
		if c == p.all {
			<-mine
		}
		return nil, busy
	}
	return func() { <-p.all; <-mine }, nil
}
