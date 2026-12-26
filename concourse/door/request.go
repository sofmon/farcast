package door

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/sofmon/farcast/concourse/internal/reserved"
)

// passedOn are the visitor's headers that a public page gets, in the spelling
// of net/http (ADR 0026 decision 5). All others end here: cookies, passwords,
// the browser's name, the page a visitor came from, and every header that
// claims to know who the visitor is.
var passedOn = []string{
	"Accept", "Accept-Encoding",
	"Range", "If-Range",
	"If-None-Match", "If-Modified-Since", "If-Match", "If-Unmodified-Since",
}

// publicHeader tells the application that a request came from outside. The door
// sets it, and never passes on one that a visitor sent.
const publicHeader = "Farcast-Public"

// refusal is an answer that the door gives by itself, or 0 when the request may
// go on. hostname is the one of the greeting, and open whether it is public at
// this moment.
//
// The hostname is asked about at every request and not only at the greeting. A
// connection can stay open for a long time after its hostname was closed.
func refusal(r *http.Request, hostname string, open bool) int {
	switch {
	case !open || !sameHost(r.Host, hostname):
		return http.StatusMisdirectedRequest
	case r.Method != http.MethodGet && r.Method != http.MethodHead:
		return http.StatusMethodNotAllowed
	case hasBody(r), r.Header.Get("Upgrade") != "", r.URL.Path != "" && r.URL.Path[0] != '/', !plain(r.RequestURI):
		return http.StatusBadRequest
	case reserved.Is(r.URL.Path):
		return http.StatusNotFound
	case r.Header.Get("Service-Worker") != "", r.Header.Get("Sec-Fetch-Dest") == "serviceworker":
		// A service worker is a script that a browser keeps and runs between
		// the site and its visitor, also after the site was closed.
		return http.StatusForbidden
	}
	return 0
}

// sameHost reports whether the Host header names the hostname that the
// connection was opened for. Otherwise a visitor could open one site and ask
// for another on the same line.
func sameHost(host, hostname string) bool {
	return hostname != "" && strings.TrimSuffix(strings.ToLower(host), ":443") == hostname
}

// hasBody also says yes to a body whose length is not known.
func hasBody(r *http.Request) bool { return r.ContentLength != 0 }

// plain reports whether an address has only what one is made of. HTTP/2 can
// carry a space in it. In the line that the application gets, "/?x HTTP/1.0"
// would then be an address and a version.
func plain(address string) bool {
	return !strings.ContainsFunc(address, func(c rune) bool { return c <= ' ' || c > '~' || c == '#' })
}

// refuse gives the door's own answer.
func (s *sending) refuse(r *http.Request, status int) error {
	h := s.w.Header()
	if hasBody(r) && r.ProtoMajor == 1 {
		// Go would wait for the rest of the body to use the connection again,
		// and it may never come. Until then the visitor would hold a place that
		// nobody can take back.
		_ = s.line.SetReadDeadline(time.Now())
		h.Set("Connection", "close")
	}
	if status == http.StatusMethodNotAllowed {
		h.Set("Allow", "GET, HEAD")
	}
	page := pageFor(status)
	dress(h)
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Length", strconv.Itoa(len(page)))
	s.w.WriteHeader(status)
	return s.send(page) // for HEAD, Go sends the headers alone
}

// pageFor is what a visitor reads. It says nothing about the reason and nothing
// about the instance, because everybody can read it.
func pageFor(status int) []byte {
	text := "This page is not available."
	if status == http.StatusServiceUnavailable {
		text = "This site is not available right now."
	}
	return []byte("<!doctype html>\n<html lang=\"en\">\n<meta charset=\"utf-8\">\n" +
		"<meta name=\"viewport\" content=\"width=device-width\">\n" +
		"<title>Not available</title>\n<p>" + text + "</p>\n</html>\n")
}
