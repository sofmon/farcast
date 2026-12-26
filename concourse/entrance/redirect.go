package entrance

import (
	"bytes"
	"io"
	"net/url"
	"strings"
	"time"

	"github.com/sofmon/farcast/concourse/internal/reserved"
)

// mostHead is the longest request that is read on the port without encryption.
const mostHead = 8 << 10

const notFound = "HTTP/1.1 404 Not Found\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"

// redirect is one connection to the port without encryption. It gives two
// answers and no other: the way to the encrypted one for a hostname that is
// open, and "not found" on the paths where a certificate authority looks.
// Everybody else is told nothing.
func (s *Server) redirect(v *visitor) {
	_ = v.conn.SetReadDeadline(time.Now().Add(s.limits.greeting))
	r, ok := readRequest(v.conn)
	if !ok {
		if v.context.Err() == nil {
			s.count(func(c *Counts) { c.Unreadable++ })
		}
		return
	}
	var answer string
	switch hostname := r.hostname; {
	case r.reserved:
		answer = notFound
	case s.lead(v, hostname):
		answer = "HTTP/1.1 301 Moved Permanently\r\nLocation: https://" + hostname + r.target +
			"\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"
	default:
		s.count(func(c *Counts) { c.Unknown++ })
		return
	}
	if s.send(v, v.conn, []byte(answer)) != nil {
		return
	}
	s.sayGoodbye(v)
	_, _ = io.Copy(io.Discard, v.conn)
}

// request is what the answer depends on.
type request struct {
	target   string // the address behind the hostname, as it came
	hostname string // in lower case and without a port, or ""
	reserved bool
}

// readRequest reads the head of one HTTP request. It is written by hand and
// refuses more than a web server would. ok is false for anything that a browser
// does not send.
func readRequest(r io.Reader) (out request, ok bool) {
	buf := make([]byte, 0, mostHead)
	for {
		n, err := r.Read(buf[len(buf):cap(buf)])
		buf = buf[:len(buf)+n]
		if end := bytes.Index(buf, []byte("\r\n\r\n")); end >= 0 {
			return parseHead(string(buf[:end]))
		}
		if err != nil || len(buf) == cap(buf) {
			return request{}, false
		}
	}
}

func parseHead(head string) (out request, ok bool) {
	lines := strings.Split(head, "\r\n")
	method, rest, _ := strings.Cut(lines[0], " ")
	target, version, _ := strings.Cut(rest, " ")
	if method == "" || strings.Trim(method, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") != "" ||
		version != "HTTP/1.1" && version != "HTTP/1.0" ||
		// A whole address in the first line names a hostname of its own, and a
		// # never belongs there. Nothing here can break out of a header line.
		!strings.HasPrefix(target, "/") || strings.ContainsFunc(target, func(c rune) bool { return c <= ' ' || c > '~' || c == '#' }) {
		return request{}, false
	}
	hosts := 0
	for _, line := range lines[1:] {
		name, value, found := strings.Cut(line, ":")
		if !found || name == "" || strings.ContainsFunc(name, func(c rune) bool { return c <= ' ' || c > '~' }) ||
			strings.ContainsFunc(value, func(c rune) bool { return c < ' ' && c != '\t' || c == 0x7f }) {
			return request{}, false
		}
		if strings.EqualFold(name, "Host") {
			hosts++
			out.hostname, _, _ = strings.Cut(strings.ToLower(strings.Trim(value, " \t")), ":")
		}
	}
	if hosts > 1 {
		return request{}, false
	}
	path, _, _ := strings.Cut(target, "?")
	path, err := url.PathUnescape(path)
	if err != nil {
		return request{}, false
	}
	out.target, out.reserved = target, reserved.Is(path)
	return out, true
}
