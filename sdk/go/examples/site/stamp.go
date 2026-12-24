package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"io"
	"sync"
	"time"
)

// A stamp is the number the program puts into a form when it writes the
// page. It does three small things, none of which stops somebody who means
// this board (the design's section 4):
//
//   - it tells when the page was made, so a form that comes back within a few
//     seconds is refused: a person reads and types for longer than that;
//   - it tells a form that this program made from one that anything else did;
//   - it lets the program know a form of somebody new when it comes a second
//     time. A browser sends a form again by itself when the connection ends
//     before the answer (ADR 0026, decision 15), and somebody new has no mark
//     yet by which their post would be found.
//
// The key is drawn when the program starts and is kept nowhere. So a form
// that was open while the program was started again is not known any more:
// it comes back to its writer, with their text in it, to be sent once more.
type stamps struct {
	key    []byte
	random io.Reader

	mu   sync.Mutex
	used map[stampID]time.Time // forms of new people that were taken, until they are too old to come again
}

type stampID [16]byte

const (
	// tooFast is how soon after the page was made a form is not believed to
	// be a person's.
	tooFast = 3 * time.Second
	// tooOld is how long a page's form stays good.
	tooOld = 24 * time.Hour
)

// What a stamp says when it comes back.
type stampState int

const (
	stampFine stampState = iota
	stampFast            // sent sooner after the page was made than a person does
	stampOld             // too old, or not one this program made
)

func newStamps(random io.Reader) (*stamps, error) {
	key := make([]byte, 32)
	if _, err := io.ReadFull(random, key); err != nil {
		return nil, err
	}
	return &stamps{key: key, random: random, used: map[stampID]time.Time{}}, nil
}

// A stamp is one byte that says whether the form came back to its writer
// once already, the second it was made in, 16 random bytes that are its
// number, and 16 bytes that only this program can have written.
const stampSize = 1 + 8 + 16 + 16

// make writes a stamp for a page made now. again marks the form that comes
// back to a writer with their text in it: they have read it already, so the
// few seconds are not asked of them twice.
func (s *stamps) make(now time.Time, again bool) string {
	raw := make([]byte, stampSize)
	if again {
		raw[0] = 1
	}
	binary.BigEndian.PutUint64(raw[1:9], uint64(now.Unix()))
	if _, err := io.ReadFull(s.random, raw[9:25]); err != nil {
		// Without a number the form cannot be told from another. An empty
		// stamp is refused when it comes back, which is the honest answer.
		return ""
	}
	copy(raw[25:], s.sign(raw[:25]))
	return base64.RawURLEncoding.EncodeToString(raw)
}

func (s *stamps) sign(body []byte) []byte {
	mac := hmac.New(sha256.New, s.key)
	mac.Write(body)
	return mac.Sum(nil)[:16]
}

// read says how a stamp that came back stands, and gives its number.
func (s *stamps) read(stamp string, now time.Time) (stampID, stampState) {
	var id stampID
	raw, err := base64.RawURLEncoding.DecodeString(stamp)
	if err != nil || len(raw) != stampSize || !hmac.Equal(raw[25:], s.sign(raw[:25])) {
		return id, stampOld
	}
	copy(id[:], raw[9:25])
	age := now.Sub(time.Unix(int64(binary.BigEndian.Uint64(raw[1:9])), 0))
	switch {
	case age > tooOld || age < -time.Minute:
		return id, stampOld
	case raw[0] == 0 && age < tooFast:
		return id, stampFast
	}
	return id, stampFine
}

// wasUsed reports whether the form with this number was taken before.
func (s *stamps) wasUsed(id stampID) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.used[id]
	return ok
}

// use remembers that the form with this number was taken, for as long as
// its stamp stays good.
func (s *stamps) use(id stampID, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for old, at := range s.used {
		if now.Sub(at) > tooOld+time.Hour {
			delete(s.used, old)
		}
	}
	s.used[id] = now
}
