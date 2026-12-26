package door

import (
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// passedBack are the application's headers that a visitor gets. Every other one
// ends here (ADR 0026 decision 5).
//
// It is a list of what passes and not of what is taken away, so that a header
// that browsers learn next year does not pass before somebody has looked at it.
// These have a rule of their own in dressAnswer: Content-Length, Cache-Control,
// Expires, Location and Content-Security-Policy.
//
// What stays out, and why: Set-Cookie and Clear-Site-Data, because a public page
// keeps nothing about a visitor. Strict-Transport-Security and Alt-Svc, because
// they tell browsers how to reach the site for a long time. NEL, Report-To and
// Reporting-Endpoints, because they send reports about visitors elsewhere. Link
// and Refresh, because they make a browser open other addresses.
// WWW-Authenticate, because it asks for a password that would never arrive.
// Date, because the door's clock counts and not the application's.
var passedBack = []string{
	"Content-Type", "Content-Encoding", "Content-Language", "Content-Range", "Content-Disposition",
	"Accept-Ranges", "Etag", "Last-Modified", "Vary", "Retry-After",
	"X-Content-Type-Options", "X-Frame-Options", "X-Robots-Tag",
	"Referrer-Policy", "Permissions-Policy",
	"Cross-Origin-Opener-Policy", "Cross-Origin-Embedder-Policy", "Cross-Origin-Resource-Policy",
}

const (
	// policy is the content policy of every public page. It lets a page load
	// what comes from its own hostname and nothing else. It does not keep a page
	// from making the browser contact another host: preconnect and speculation
	// rules are outside of it, and a script can send the visitor anywhere. The
	// application may add a stricter one of its own. A browser then keeps both.
	policy = "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; " +
		"img-src 'self' data:; font-src 'self' data:; object-src 'none'; base-uri 'self'; " +
		"form-action 'self'; frame-ancestors 'self'; webrtc 'block'"

	// onlyEncrypted makes a browser come back encrypted for a day. A longer time
	// would outlive a site that was closed, and other names below the hostname
	// are not the door's to decide.
	onlyEncrypted = "max-age=86400"

	// keepFor is the longest that a browser may show a page without asking
	// again, in seconds. After a site was closed or corrected, nobody sees the
	// old page for longer.
	keepFor = 3600
)

// dress puts on every answer what does not depend on the application.
func dress(h http.Header) {
	h.Set("Content-Security-Policy", policy)
	h.Set("Strict-Transport-Security", onlyEncrypted)
}

// dressAnswer sets the headers of an answer that the application gave to r. own
// reports whether a hostname is one of this door's.
func dressAnswer(h http.Header, r *http.Request, resp *http.Response, own func(string) bool, now time.Time) {
	dress(h)
	for _, name := range passedBack {
		if values := resp.Header[name]; len(values) > 0 {
			h[name] = values
		}
	}
	if !slices.ContainsFunc(h["Content-Type"], isType) {
		h["Content-Type"] = nil // or Go would guess one
		switch r.Header.Get("Sec-Fetch-Dest") {
		case "script", "style", "worker", "sharedworker":
			// Told not to guess, a browser uses none of these without a type.
		default:
			// Browsers guess too, and a text that a stranger wrote could become
			// a page with a script in it.
			h.Set("X-Content-Type-Options", "nosniff")
		}
	}
	if resp.ContentLength >= 0 && bodyAllowed(resp.StatusCode) {
		h.Set("Content-Length", strconv.FormatInt(resp.ContentLength, 10))
	}
	h.Set("Cache-Control", keep(resp.Header, now))
	for _, own := range withoutReports(resp.Header["Content-Security-Policy"]) {
		h.Add("Content-Security-Policy", own)
	}
	if to, ok := redirect(resp.Header.Get("Location"), own); ok {
		h.Set("Location", to)
	}
}

// isType reports whether a browser takes the value for a type. When it does not,
// it guesses, as if there were none. A program that asks for the type of an
// ending it does not know, and sends what it gets, sends an empty one.
func isType(value string) bool {
	value, _, _ = strings.Cut(value, ";")
	value = strings.ToLower(strings.TrimSpace(value))
	kind, rest, _ := strings.Cut(value, "/")
	switch value {
	case "*/*", "unknown/unknown", "application/unknown":
		return false
	}
	return kind != "" && rest != ""
}

// bodyAllowed is false for the answers behind which a browser expects the next
// one straight away. What an application sent there would be an answer of its
// own making, with headers that the door has not seen.
func bodyAllowed(status int) bool {
	return status != http.StatusNoContent && status != http.StatusResetContent && status != http.StatusNotModified
}

// keep is how long a browser may keep the answer: never longer than the
// application says, and never longer than keepFor. An application that says
// nothing gets "ask every time".
//
// What it does not know is left out. That includes `immutable` and the two
// `stale-` instructions, which let a browser show an old page without asking,
// and `s-maxage`, which speaks to a store between the site and its visitors.
// There is none, because the connection is encrypted all the way.
func keep(from http.Header, now time.Time) string {
	var out []string
	forbids, age := false, -1
	shorter := func(seconds int) {
		if age < 0 || seconds < age {
			age = seconds
		}
	}
	for part := range strings.SplitSeq(strings.Join(from["Cache-Control"], ","), ",") {
		name, value, _ := strings.Cut(strings.TrimSpace(part), "=")
		switch name = strings.ToLower(strings.TrimSpace(name)); name {
		case "no-store", "no-cache":
			forbids = true
			out = append(out, name)
		case "private", "public", "must-revalidate", "no-transform":
			out = append(out, name)
		case "max-age":
			shorter(seconds(strings.Trim(strings.TrimSpace(value), `"`)))
		}
	}
	if expires := from.Get("Expires"); expires != "" && age < 0 && !forbids {
		at, err := http.ParseTime(expires)
		if err != nil {
			at = now // "0" and the like mean: already over
		}
		shorter(int(max(0, min(at.Sub(now), keepFor*time.Second)) / time.Second))
	}
	switch {
	case age >= 0:
		out = append(out, "max-age="+strconv.Itoa(min(age, keepFor)))
	case !forbids:
		out = append(out, "no-cache")
	}
	return strings.Join(out, ", ")
}

// seconds reads a number of seconds. One that is too large for a number is a
// very long time, and anything else is none.
func seconds(s string) int {
	n, err := strconv.ParseUint(s, 10, 31)
	switch {
	case errors.Is(err, strconv.ErrRange):
		return keepFor
	case err != nil:
		return 0
	}
	return int(n)
}

// withoutReports is the application's own content policy without the addresses
// that browsers would send reports about visitors to.
func withoutReports(policies []string) []string {
	var out []string
	for one := range strings.SplitSeq(strings.Join(policies, ","), ",") {
		var kept []string
		for rule := range strings.SplitSeq(one, ";") {
			rule = strings.TrimSpace(rule)
			name, _, _ := strings.Cut(strings.ReplaceAll(rule, "\t", " "), " ")
			switch strings.ToLower(name) {
			case "", "report-uri", "report-to":
			default:
				kept = append(kept, rule)
			}
		}
		if len(kept) > 0 {
			out = append(out, strings.Join(kept, "; "))
		}
	}
	return out
}

// redirect is where the application sends the visitor.
//
// The application sees plain HTTP on port 8080, so it may name its own site
// that way. Visitors would leave the encrypted site or find nothing. So an
// address on one of this door's own hostnames becomes the https one, whatever
// protocol and port it named. Any other address passes as it is.
//
// ok is false when there is nothing to send, or when nobody can say for sure
// which host it means. Browsers turn a percent sign and letters beyond ASCII in
// a host into other letters, and the result can be this site.
func redirect(location string, own func(string) bool) (to string, ok bool) {
	// Browsers read an address more kindly than the standard does: they leave
	// out tabs and the spaces around it, and take \ for /. It is read here as
	// they read it.
	s := strings.Trim(strings.ReplaceAll(location, "\t", ""), " ")
	if s == "" {
		return "", false
	}
	end := strings.IndexAny(s, "?#")
	if end < 0 {
		end = len(s)
	}
	s = strings.ReplaceAll(s[:end], `\`, "/") + s[end:]

	rest, web := s, false
	for _, scheme := range []string{"http:", "https:"} {
		if len(s) >= len(scheme) && strings.EqualFold(s[:len(scheme)], scheme) {
			rest, web = s[len(scheme):], true
			if scheme == "https:" && !strings.HasPrefix(rest, "/") {
				return location, true // a path of this site, written oddly
			}
		}
	}
	if !web && !strings.HasPrefix(s, "//") {
		return location, true // a path of this site, or something that is not the web
	}
	rest = strings.TrimLeft(rest, "/")
	end = strings.IndexAny(rest, "/?#")
	if end < 0 {
		end = len(rest)
	}
	host := hostOf(rest[:end])
	switch {
	case host == "", strings.ContainsFunc(host, func(c rune) bool { return c == '%' || c > '~' }):
		return "", false
	case own(host):
		if rest = rest[end:]; !strings.HasPrefix(rest, "/") {
			rest = "/" + rest
		}
		return "https://" + host + rest, true
	}
	return location, true
}

// hostOf is the hostname in `user:password@Host.:port`, in the one spelling
// that a published hostname has.
func hostOf(authority string) string {
	if i := strings.LastIndexByte(authority, '@'); i >= 0 {
		authority = authority[i+1:]
	}
	host, _, _ := strings.Cut(authority, ":")
	return strings.TrimSuffix(strings.ToLower(host), ".")
}

// piece is how much of an answer goes out at once. A visitor who cannot take
// one piece within patience is not waited for.
const piece = 4 << 10

// sending is one answer on its way to a visitor, who may not take it.
type sending struct {
	w       http.ResponseWriter
	line    *http.ResponseController
	visitor *visitor

	patience time.Duration
	// alone is false with HTTP/2, where a visitor may take one answer and leave
	// another lying on the same connection. Then each needs a limit of its own.
	// With HTTP/1 the connection itself sees when nothing is taken (steady.go).
	alone bool
}

// send waits until the visitor has taken b. The door knows only this way that
// it is waiting for the visitor, and not for the application (places.go).
func (s *sending) send(b []byte) error {
	if err := s.limit(time.Now().Add(s.patience)); err != nil {
		return err
	}
	s.visitor.offers()
	_, err := s.w.Write(b)
	if err == nil {
		// At once, because the application may take its time with the next
		// piece. Without it, the last one would wait inside Go's server, where
		// nobody counts the time.
		err = s.line.Flush()
	}
	s.visitor.offered(err == nil)
	if err != nil {
		return err
	}
	return s.limit(time.Time{})
}

func (s *sending) limit(t time.Time) error {
	if s.alone {
		return nil
	}
	return s.line.SetWriteDeadline(t)
}

// pass sends the application's answer to the visitor bit by bit. When it cannot
// send all of it, the visitor must see that: the error makes the connection or
// the HTTP/2 stream break off, so that half a page never looks like a whole
// one.
func (s *sending) pass(r *http.Request, resp *http.Response) error {
	s.w.WriteHeader(resp.StatusCode)
	if r.Method == http.MethodHead || !bodyAllowed(resp.StatusCode) {
		return nil
	}
	left := resp.ContentLength // -1 when it is not known
	if left < 0 {
		if err := s.line.Flush(); err != nil {
			return err
		}
	}
	buf := make([]byte, piece)
	for left != 0 {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			left -= int64(n)
			if err := s.send(buf[:n]); err != nil {
				return err
			}
		}
		switch {
		case errors.Is(err, io.EOF) && left < 0:
			return nil
		case err != nil && left != 0:
			return err
		}
	}
	return nil
}
