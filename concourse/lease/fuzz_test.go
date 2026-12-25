package lease

import (
	"bytes"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

// fuzzDecode holds a decoder to its promise: what it accepts has one form and
// stays inside the limits, and what it refuses is refused in our own words.
func fuzzDecode[M message](f *testing.F, seeds ...string) {
	for _, seed := range append(seeds, "", "null", "{}", `{"version":2}`, `{"version":1}`, "[[[[") {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		m, err := decode[M](raw)
		if err != nil {
			var none M
			if m != none {
				t.Errorf("an error, and a message all the same: %+v", m)
			}
			if !errors.Is(err, ErrMessage) && !errors.Is(err, errOtherVersion) {
				t.Errorf("an error that is not ours: %v", err)
			}
			if !fixedText(err.Error()) {
				t.Errorf("not a fixed text: %q", err)
			}
			return
		}
		if len(raw) > MaxMessage || m.check() != "" {
			t.Errorf("accepted %+v: %s", m, m.check())
		}
		if again, err := encode(m); err != nil || !bytes.Equal(again, raw) {
			t.Errorf("a second form was accepted: %q", raw)
		}
	})
}

// fixedTexts is every text a decoder may answer with.
var fixedTexts = []string{
	ErrMessage.Error(), errOtherVersion.Error(),
	"it is longer than 4 KiB", "it is not written the way FarCast writes it",
	"it has another version", "it names no start of the entrance", "it has no number", "it lasts longer than ten minutes",
	"its speed is out of range", "it opens the site with no speed limit", "its state is none of open, resting and closed",
}

func fixedText(s string) bool {
	for _, text := range fixedTexts {
		if s == text || s == ErrMessage.Error()+": "+text {
			return true
		}
	}
	return false
}

func FuzzDecodeReport(f *testing.F) { fuzzDecode[Report](f, reportText) }
func FuzzDecodeGrant(f *testing.F)  { fuzzDecode[Grant](f, grantText) }
func FuzzDecodeMeter(f *testing.F)  { fuzzDecode[Meter](f, meterText) }

// FuzzReadAnswer is TechnoCore's side after the handshake: whatever comes, the
// result is a body within the limit or one of the fixed errors.
func FuzzReadAnswer(f *testing.F) {
	for _, seed := range []string{
		"", withLength(reportText), withLength(""), head("Transfer-Encoding: chunked\r\n") + "0\r\n\r\n",
		"HTTP/1.1 307 x\r\nLocation: /\r\n\r\n", "HTTP/1.1 404 x\r\n\r\n", "HTTP/1.1 409 x\r\n\r\n", "HTTP/1.1 500 x\r\n\r\n",
		"HTTP/1.1 204 x\r\nContent-Length: 5\r\n\r\n12345", head("Content-Length: 5, 5\r\n") + "12345",
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		body, err := readAnswer(reader(string(raw)))
		switch err {
		case nil:
			if len(body) > MaxMessage {
				t.Errorf("a body of %d bytes", len(body))
			}
		case ErrNoAnswer, ErrAnswer, ErrVersion, ErrRefused, ErrUnable:
			if body != nil {
				t.Error("an error, and a body all the same")
			}
		default:
			t.Errorf("an error that is not ours: %v", err)
		}
	})
}

// FuzzReply is the entrance's side after the handshake. No request may move
// the lease but a whole and valid grant.
func FuzzReply(f *testing.F) {
	k := newKeys(f)
	grant := strings.Replace(grantText, bootText, testBoot.String(), 1)
	for _, seed := range []string{
		"", string(requestBytes(pathReport, nil)), string(requestBytes(pathMeter, nil)), string(requestBytes(pathGrant, []byte(grant))),
		"POST /v1/grant HTTP/1.1\r\nTransfer-Encoding: chunked\r\n\r\n0\r\n\r\n", "PRI * HTTP/2.0\r\n\r\nSM\r\n\r\n",
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		s := new(side)
		s.holder, s.clock = newTestHolder()
		s.holder.boot = testBoot // so that a grant can fit
		srv, err := NewEntranceServer(k.entrance, k.technocore.Certificate(), s.holder, s)
		if err != nil {
			t.Fatal(err)
		}
		out := srv.reply(reader(string(raw)), time.Now())
		status := 0
		if out != nil {
			answer, err := http.ReadResponse(reader(string(out)), nil)
			if err != nil {
				t.Fatalf("the answer is no answer: %q", out)
			}
			status = answer.StatusCode
		}
		if moved := s.holder.last != (Grant{}); moved && status != http.StatusOK {
			t.Errorf("status %d, and the lease moved to %+v", status, s.holder.last)
		}
	})
}
