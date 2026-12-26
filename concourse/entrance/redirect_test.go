package entrance

import (
	"strings"
	"testing"
	"time"
)

// ask sends a text to the port without encryption.
func (s *scene) ask(from, text string) *side {
	s.t.Helper()
	ours, theirs := pipe("203.0.113.1:80", from+":5000")
	s.plain.In <- ours
	theirs.say(s.t, []byte(text))
	return theirs
}

const (
	moved = "HTTP/1.1 301 Moved Permanently\r\nLocation: https://site.example%s\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"
	no    = "HTTP/1.1 404 Not Found\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"
)

func TestThePortWithoutEncryption(t *testing.T) {
	to := func(target string) string { return strings.Replace(moved, "%s", target, 1) }
	set(t, func(s *scene) {
		for _, c := range []struct{ request, want string }{
			{"GET / HTTP/1.1\r\nHost: site.example\r\n\r\n", to("/")},
			{"GET /a%20b?c=d&e HTTP/1.1\r\nAccept: */*\r\nHost: site.example\r\n\r\n", to("/a%20b?c=d&e")},
			{"HEAD / HTTP/1.0\r\nhost:\tSite.Example:80 \r\n\r\n", to("/")},
			{"POST /x HTTP/1.1\r\nHost: site.example\r\nContent-Length: 3\r\n\r\nabc", to("/x")},
			{"GET //evil.example/ HTTP/1.1\r\nHost: site.example\r\n\r\n", to("//evil.example/")},

			{"GET /.well-known/acme-challenge/x HTTP/1.1\r\nHost: site.example\r\n\r\n", no},
			{"GET /.well-known/pki-validation HTTP/1.1\r\nHost: other.example\r\n\r\n", no},
			{"GET /a/../.well-known//%61cme-challenge/x?y HTTP/1.0\r\n\r\n", no},

			{"GET / HTTP/1.1\r\nHost: other.example\r\n\r\n", ""},
			{"GET / HTTP/1.1\r\nHost: site.example.\r\n\r\n", ""},
			{"GET / HTTP/1.1\r\n\r\n", ""},
			{"GET / HTTP/1.1\r\nHost: site.example\r\nHost: site.example\r\n\r\n", ""},
			{"GET /.well-known/acme-challenge/x HTTP/1.1\r\nHost: a\r\nHost: b\r\n\r\n", ""},
			{"GET http://site.example/ HTTP/1.1\r\nHost: site.example\r\n\r\n", ""},
			{"GET /%zz HTTP/1.1\r\nHost: site.example\r\n\r\n", ""},
			{"GET /a#b HTTP/1.1\r\nHost: site.example\r\n\r\n", ""},
			{"GET /a b HTTP/1.1\r\nHost: site.example\r\n\r\n", ""},
			{"GET /a\nX: y HTTP/1.1\r\nHost: site.example\r\n\r\n", ""},
			{"GET /\xc3\xa4 HTTP/1.1\r\nHost: site.example\r\n\r\n", ""},
			{"GET / HTTP/2.0\r\nHost: site.example\r\n\r\n", ""},
			{"get / HTTP/1.1\r\nHost: site.example\r\n\r\n", ""},
			{"GET / HTTP/1.1\r\n Host: site.example\r\n\r\n", ""},
			{"GET / HTTP/1.1\r\nHost : site.example\r\n\r\n", ""},
			{"GET / HTTP/1.1\r\nHost: site.example\r\nX\r\n\r\n", ""},
			{"GET / HTTP/1.1\r\nHost: site.example\r\nX: a\nb\r\n\r\n", ""},
			{"PRI * HTTP/2.0\r\n\r\nSM\r\n\r\n", ""},
			{string(hello("site.example")) + "\r\n\r\n", ""},
			{"GET / HTTP/1.1\r\nHost: site.example\r\nCookie: " + strings.Repeat("a", mostHead) + "\r\n\r\n", ""},
		} {
			before := s.taken.Load()
			v := s.ask("198.51.100.1", c.request)
			v.over(t, c.want)
			_ = v.Close()
			want := int64(0)
			if c.want != "" {
				want = int64(len(c.want)) + packet
			}
			if got := s.taken.Load() - before; got != want {
				t.Errorf("%.40q: %d bytes were taken from the lease, want %d", c.request, got, want)
			}
		}
		if len(s.asked) != 0 {
			t.Errorf("a request without encryption went to a door: %q", s.asked)
		}

		// In pieces, and one that never ends.
		v := s.ask("198.51.100.1", "GET / HTT")
		time.Sleep(time.Second)
		v.say(t, []byte("P/1.1\r\nHost: site.example\r\n\r\n"))
		v.over(t, to("/"))
		_ = v.Close()
		v = s.ask("198.51.100.1", "GET / HTTP/1.1\r\n")
		time.Sleep(4 * time.Second)
		v.alive(t)
		time.Sleep(time.Second)
		v.over(t, "")

		// Somebody who does not end the connection after the answer has a place
		// for a minute, and is the first one to lose it.
		v = s.ask("198.51.100.1", "GET / HTTP/1.1\r\nHost: site.example\r\n\r\n")
		v.over(t, to("/"))
		time.Sleep(59 * time.Second)
		if n := s.places(); n != 1 {
			t.Errorf("%d places are taken after 59 seconds", n)
		}
		time.Sleep(2 * time.Second)
		if n := s.places(); n != 0 {
			t.Errorf("%d places are taken after 61 seconds", n)
		}

		// A hostname that is not seen yet is not open here either.
		s.server.SetSeen("site.example", false)
		s.ask("198.51.100.1", "GET / HTTP/1.1\r\nHost: site.example\r\n\r\n").over(t, "")
	})
}

func FuzzParseHead(f *testing.F) {
	f.Add("GET / HTTP/1.1\r\nHost: site.example")
	f.Add("GET /.well-known/acme-challenge/x HTTP/1.0")
	f.Fuzz(func(t *testing.T, head string) {
		r, ok := parseHead(head)
		if !ok {
			return
		}
		// It goes into a header line of the answer.
		if !strings.HasPrefix(r.target, "/") || strings.ContainsAny(r.target, "\r\n \t#") {
			t.Errorf("%q", r.target)
		}
		if strings.ToLower(r.hostname) != r.hostname || strings.Contains(r.hostname, ":") {
			t.Errorf("%q", r.hostname)
		}
	})
}
