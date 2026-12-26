package door

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sofmon/farcast/concourse/doorrules"
	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/concourse/sitecert/sitecerttest"
)

const (
	site  = "site.example"
	other = "www.site.example"
)

// notes is a log that a test can read while the door writes it.
type notes struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (n *notes) Write(b []byte) (int, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.buf.Write(b)
}

func (n *notes) String() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.buf.String()
}

// house is a door with an application behind it.
type house struct {
	*Door
	at        string // where visitors come in
	log       *notes
	authority *sitecerttest.Authority
	stop      func() error
}

// build makes a door for site and other. app is what answers behind it.
func build(t *testing.T, app http.Handler) *house {
	t.Helper()
	behind := httptest.NewServer(app)
	t.Cleanup(behind.Close)

	h := &house{log: new(notes), authority: sitecerttest.New(t)}
	dir := t.TempDir()
	c := Config{
		Pod: netip.MustParseAddr("192.0.2.1"), ApplicationPort: 8080,
		CertificateDir: filepath.Join(dir, "certificate"), KeyDir: filepath.Join(dir, "door-key"), RulesDir: filepath.Join(dir, "door"),
		Log: slog.New(slog.NewTextHandler(h.log, nil)),
	}
	for _, d := range []string{c.CertificateDir, c.KeyDir, c.RulesDir} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	key, _, err := doorrules.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(c.KeyDir, doorrules.KeyFile), key)
	setRules(t, c.RulesDir, site, other)
	h.authority.Write(t, c.CertificateDir, site)
	h.authority.Write(t, c.CertificateDir, other)

	if h.Door, err = New(c); err != nil {
		t.Fatal(err)
	}
	h.app = newApplication(behind.Listener.Addr().String())
	h.ownPod = func(netip.Addr) bool { return false }
	return h
}

// open lets visitors in.
func (h *house) open(t *testing.T) *house {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	h.at = ln.Addr().String()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.Serve(ctx, ln) }()
	h.stop = sync.OnceValue(func() error { cancel(); return <-done })
	t.Cleanup(func() { _ = h.stop() })
	return h
}

func put(t *testing.T, name string, content []byte) {
	t.Helper()
	if err := os.WriteFile(name, content, 0o600); err != nil {
		t.Fatal(err)
	}
}

func setRules(t *testing.T, dir string, hostnames ...string) {
	t.Helper()
	_, entrance, err := doorrules.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	r := doorrules.Rules{Version: doorrules.Version, EntranceKeys: []string{entrance}}
	for _, h := range hostnames {
		r.Hostnames = append(r.Hostnames, doorrules.Hostname{Hostname: h, Kind: routes.KindPages})
	}
	raw, err := r.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(dir, doorrules.RulesFile), raw)
}

// visitor is a browser that speaks one version of HTTP.
func (h *house) visitor(t *testing.T, version int) *http.Client {
	t.Helper()
	p := new(http.Protocols)
	p.SetHTTP1(version == 1)
	p.SetHTTP2(version == 2)
	tr := &http.Transport{
		Protocols:          p,
		TLSClientConfig:    &tls.Config{RootCAs: h.authority.Roots},
		DisableCompression: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, "tcp", h.at)
		},
	}
	t.Cleanup(tr.CloseIdleConnections)
	return &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func (h *house) line(t *testing.T, hostname string, protocols ...string) *tls.Conn {
	t.Helper()
	c, err := h.dial(hostname, protocols...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func (h *house) dial(hostname string, protocols ...string) (*tls.Conn, error) {
	raw, err := net.Dial("tcp", h.at)
	if err != nil {
		return nil, err
	}
	small(raw, saidAhead, toldAhead)
	c := tls.Client(raw, &tls.Config{RootCAs: h.authority.Roots, ServerName: hostname, NextProtos: protocols})
	if err := c.Handshake(); err != nil {
		_ = raw.Close()
		return nil, err
	}
	return c, nil
}

func both(t *testing.T, test func(t *testing.T, version int)) {
	for _, v := range []int{1, 2} {
		t.Run(fmt.Sprintf("HTTP %d", v), func(t *testing.T) { test(t, v) })
	}
}

func body(t *testing.T, resp *http.Response) string {
	t.Helper()
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestWhatTheApplicationSees compares the whole request, byte for byte, with
// what may arrive.
func TestWhatTheApplicationSees(t *testing.T) {
	arrived := make(chan string, 1)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = c.Close() }()
				var lines []string
				for r := bufio.NewReader(c); ; {
					l, err := r.ReadString('\n')
					if err != nil {
						return
					}
					if l == "\r\n" {
						break
					}
					lines = append(lines, strings.TrimSuffix(l, "\r\n"))
				}
				slices.Sort(lines[1:])
				arrived <- strings.Join(lines, "\n")
				_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\nok")
			}()
		}
	}()
	h := build(t, http.NotFoundHandler())
	h.app = newApplication(ln.Addr().String())
	h.open(t)

	both(t, func(t *testing.T, version int) {
		browser := h.visitor(t, version)
		for path, want := range map[string]string{
			"/":                    "/",
			"/a%2Fb/%2e%2e/c?":     "/a%2Fb/%2e%2e/c?",
			"//x//y/../z?a=1&a=%z": "//x//y/../z?a=1&a=%z",
		} {
			req, err := http.NewRequest(http.MethodGet, "https://"+site+path, nil)
			if err != nil {
				t.Fatal(err)
			}
			for name, value := range map[string]string{
				"Accept": "text/html", "Accept-Encoding": "br", "Range": "bytes=0-1", "If-Range": `"x"`,
				"If-None-Match": `"y"`, "If-Modified-Since": "Thu, 24 Dec 2026 10:00:00 GMT",
				// None of these may arrive.
				"Cookie": "a=b", "Authorization": "Basic eDp5", "User-Agent": "a browser", "Referer": "https://elsewhere.example/",
				"Accept-Language": "en", "Farcast-Public": "0", "Farcast-Too-Many": "limit", "X-Forwarded-For": "192.0.2.9",
				"Forwarded": "for=192.0.2.9", "Origin": "https://elsewhere.example", "Sec-Ch-Ua": "x", "Trailer": "x",
			} {
				req.Header.Set(name, value)
			}
			resp, err := browser.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			if got := body(t, resp); got != "ok" {
				t.Errorf("%s: the visitor got %q", path, got)
			}
			whole := strings.Join([]string{
				"GET " + want + " HTTP/1.1",
				"Accept-Encoding: br", "Accept: text/html", "Connection: close", "Farcast-Public: 1", "Host: " + site,
				"If-Modified-Since: Thu, 24 Dec 2026 10:00:00 GMT", `If-None-Match: "y"`, `If-Range: "x"`, "Range: bytes=0-1",
			}, "\n")
			if got := <-arrived; got != whole {
				t.Errorf("the application got\n%s\n\nwant\n%s", got, whole)
			}
		}
	})
}

// TestWhatTheVisitorSees compares all headers of the answer with those that may
// leave.
func TestWhatTheVisitorSees(t *testing.T) {
	h := build(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		for name, value := range map[string]string{
			"Content-Type": "text/html", "Etag": `"1"`, "Vary": "Accept-Encoding", "Cache-Control": "public, max-age=99999999, immutable",
			"Content-Security-Policy": "script-src 'none'; report-uri https://elsewhere.example/r", "X-Frame-Options": "DENY",
			"Location": "http://site.example:8080/there",
			// None of these may leave.
			"Set-Cookie": "a=b", "Clear-Site-Data": `"*"`, "Alt-Svc": `h3=":443"`, "Strict-Transport-Security": "max-age=9; preload",
			"Nel": "{}", "Report-To": "{}", "Reporting-Endpoints": `x="https://elsewhere.example"`, "Server": "an application 1.0",
			"Content-Security-Policy-Report-Only": "default-src 'self'; report-uri /r", "X-Powered-By": "a language", "Age": "7",
			"Link": "<https://elsewhere.example>; rel=preconnect", "Refresh": "0; url=http://elsewhere.example", "Pragma": "x",
			"Www-Authenticate": "Basic", "Service-Worker-Allowed": "/", "Access-Control-Allow-Origin": "*", "Date": "Thu, 01 Jan 1970 00:00:00 GMT",
			"Trailer": "X-Later",
		} {
			w.Header().Set(name, value)
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, "no such page")
		w.Header().Set("X-Later", "a trailer")
	})).open(t)

	both(t, func(t *testing.T, version int) {
		resp, err := h.visitor(t, version).Get("https://" + site + "/x")
		if err != nil {
			t.Fatal(err)
		}
		if got := body(t, resp); resp.StatusCode != http.StatusNotFound || got != "no such page" {
			t.Errorf("the visitor got %d and %q", resp.StatusCode, got)
		}
		if at, err := http.ParseTime(resp.Header.Get("Date")); err != nil || time.Since(at).Abs() > time.Minute {
			t.Errorf("the date is %q", resp.Header.Get("Date"))
		}
		resp.Header.Del("Date")
		want := http.Header{
			"Content-Type": {"text/html"}, "Etag": {`"1"`}, "Vary": {"Accept-Encoding"}, "Cache-Control": {"public, max-age=3600"},
			"Content-Security-Policy": {policy, "script-src 'none'"}, "X-Frame-Options": {"DENY"},
			"Strict-Transport-Security": {"max-age=86400"}, "Location": {"https://site.example/there"},
		}
		if !reflect.DeepEqual(resp.Header, want) {
			t.Errorf("the visitor got\n%v\nwant\n%v", resp.Header, want)
		}
		if len(resp.Trailer) != 0 {
			t.Errorf("a trailer came through: %v", resp.Trailer)
		}
	})
}

func TestWhatTheDoorRefuses(t *testing.T) {
	asked := make(chan string, 100)
	h := build(t, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { asked <- r.URL.Path })).open(t)
	both(t, func(t *testing.T, version int) {
		browser := h.visitor(t, version)
		for name, c := range map[string]struct {
			method, path, host string
			header             [2]string
			body               io.Reader
			want               int
		}{
			"another host":           {host: other, want: 421},
			"another port":           {host: site + ":8443", want: 421},
			"no host at all":         {host: "x", want: 421},
			"a form":                 {method: "POST", body: strings.NewReader("a=b"), want: 405},
			"a deletion":             {method: "DELETE", want: 405},
			"options":                {method: "OPTIONS", want: 405},
			"a file to keep":         {method: "PUT", want: 405},
			"a word nobody knows":    {method: "BREW", want: 405},
			"the proof's own place":  {path: "/.well-known/acme-challenge", want: 404},
			"a full stop at the end": {host: site + ".", want: 421},
			"a body where none is":   {body: strings.NewReader("x"), want: 400},
			"a body of unknown size": {body: io.MultiReader(strings.NewReader("x")), want: 400},
			"a certificate's proof":  {path: "/.well-known/acme-challenge/token", want: 404},
			"the same, decoded":      {path: "/%2Ewell-known/acme%2Dchallenge/token", want: 404},
			"the same, untidy":       {path: "/x/..//.well-known/./acme-challenge/token", want: 404},
			"the older proof":        {path: "/.well-known/pki-validation/file.txt", want: 404},
			"a service worker":       {header: [2]string{"Service-Worker", "script"}, want: 403},
			"a service worker, new":  {header: [2]string{"Sec-Fetch-Dest", "serviceworker"}, want: 403},
		} {
			if c.method == "" {
				c.method = http.MethodGet
			}
			if c.path == "" {
				c.path = "/"
			}
			req, err := http.NewRequest(c.method, "https://"+site+c.path, c.body)
			if err != nil {
				t.Fatal(err)
			}
			if c.host != "" {
				req.Host = c.host
			}
			if c.header[0] != "" {
				req.Header.Set(c.header[0], c.header[1])
			}
			resp, err := browser.Do(req)
			if err != nil {
				t.Errorf("%s: %v", name, err)
				continue
			}
			got := body(t, resp)
			if resp.StatusCode != c.want {
				t.Errorf("%s: %d, want %d", name, resp.StatusCode, c.want)
			}
			if !strings.Contains(got, "This page is not available.") || resp.Header.Get("Cache-Control") != "no-store" ||
				resp.Header.Get("Content-Security-Policy") != policy || resp.Header.Get("Strict-Transport-Security") == "" {
				t.Errorf("%s: the page is %q with %v", name, got, resp.Header)
			}
		}
	})
	// What Go's client would not send.
	for name, request := range map[string]string{
		"an upgrade":  "GET / HTTP/1.1\r\nHost: site.example\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n",
		"a star":      "GET * HTTP/1.1\r\nHost: site.example\r\n\r\n",
		"all options": "OPTIONS * HTTP/1.1\r\nHost: site.example\r\n\r\n",
		"no host":     "GET / HTTP/1.0\r\n\r\n",
		"an address":  "GET https://elsewhere.example/ HTTP/1.1\r\nHost: site.example\r\n\r\n",
	} {
		c := h.line(t, site)
		_, _ = io.WriteString(c, request)
		resp, err := http.ReadResponse(bufio.NewReader(c), nil)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if s := resp.StatusCode; s != 400 && s != 405 && s != 421 {
			t.Errorf("%s: %d", name, s)
		}
	}
	select {
	case p := <-asked:
		t.Errorf("the application was asked for %q", p)
	default:
	}
}

// A body that is promised and never sent must not keep a place.
func TestAPromisedBodyGivesItsPlaceBack(t *testing.T) {
	h := build(t, http.NotFoundHandler()).open(t)
	for _, request := range []string{
		"GET / HTTP/1.1\r\nHost: site.example\r\nContent-Length: 100\r\n\r\n",
		"POST / HTTP/1.1\r\nHost: site.example\r\nTransfer-Encoding: chunked\r\n\r\n",
		"GET / HTTP/1.1\r\nHost: other.example\r\nContent-Length: 100\r\n\r\n",
	} {
		c := h.line(t, site)
		_, _ = io.WriteString(c, request)
		_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
		answer, err := io.ReadAll(c)
		if err != nil || !bytes.Contains(answer, []byte("Connection: close")) {
			t.Errorf("%q: the connection stays open (%v) after %.60q", request, err, answer)
		}
	}
	waitFor(t, "every place is free again", func() bool {
		open, _ := h.places.counts()
		return open == 0
	})
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Errorf("not within 5 seconds: %s", what)
}

func TestWhenTheApplicationDoesNotAnswer(t *testing.T) {
	raw := func(answer string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			c, _, err := http.NewResponseController(w).Hijack()
			if err == nil {
				_, _ = io.WriteString(c, answer)
				_ = c.Close()
			}
		}
	}
	for name, c := range map[string]struct {
		app  http.Handler
		want string
	}{
		"its own trouble": {http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, "we are cleaning up")
		}), "we are cleaning up"},
		"too slow": {http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
			}
		}), ""},
		"nothing":             {raw(""), ""},
		"not HTTP":            {raw("hello\r\n\r\n"), ""},
		"another protocol":    {raw("HTTP/1.1 101 Switching Protocols\r\nUpgrade: x\r\nConnection: Upgrade\r\n\r\n"), ""},
		"a status that isn't": {raw("HTTP/1.1 099 What\r\n\r\n"), ""},
		"endless headers":     {raw("HTTP/1.1 200 OK\r\nX: " + strings.Repeat("x", 128<<10) + "\r\n\r\n"), ""},
	} {
		t.Run(name, func(t *testing.T) {
			h := build(t, c.app)
			h.app.within = 300 * time.Millisecond
			h.open(t)
			resp, err := h.visitor(t, 2).Get("https://" + site)
			if err != nil {
				t.Fatal(err)
			}
			got := body(t, resp)
			if resp.StatusCode != http.StatusServiceUnavailable {
				t.Errorf("the visitor got %d", resp.StatusCode)
			}
			if c.want == "" {
				c.want = "<!doctype html>\n<html lang=\"en\">\n<meta charset=\"utf-8\">\n" +
					"<meta name=\"viewport\" content=\"width=device-width\">\n<title>Not available</title>\n" +
					"<p>This site is not available right now.</p>\n</html>\n"
				if n := h.unanswered.Load(); n != 1 {
					t.Errorf("%d requests were counted as without an answer", n)
				}
			}
			if got != c.want {
				t.Errorf("the visitor reads %q, want %q", got, c.want)
			}
		})
	}
}

// Half a page must not look like a whole one.
func TestWhenTheApplicationBreaksOff(t *testing.T) {
	for name, app := range map[string]http.HandlerFunc{
		"it breaks off": func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, "half a pa")
			_ = http.NewResponseController(w).Flush()
			panic(http.ErrAbortHandler)
		},
		"it says less than it promised": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "100")
			_, _ = io.WriteString(w, "half a pa")
			_ = http.NewResponseController(w).Flush()
			panic(http.ErrAbortHandler)
		},
		"it falls silent": func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, "half a pa")
			_ = http.NewResponseController(w).Flush()
			<-r.Context().Done()
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := build(t, app)
			h.app.silent = 200 * time.Millisecond
			h.open(t)
			both(t, func(t *testing.T, version int) {
				resp, err := h.visitor(t, version).Get("https://" + site)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = resp.Body.Close() }()
				if got, err := io.ReadAll(resp.Body); err == nil || string(got) != "half a pa" {
					t.Errorf("the visitor got %q and %v", got, err)
				}
			})
		})
	}
}

// What the application has said reaches the visitor while it thinks about the
// rest, and thinking does not end the answer.
func TestAnAnswerInPieces(t *testing.T) {
	next := make(chan string)
	h := build(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = http.NewResponseController(w).Flush()
		for s := range next {
			_, _ = io.WriteString(w, s)
			_ = http.NewResponseController(w).Flush()
			if s == "end" {
				return
			}
		}
	}))
	h.patience = 50 * time.Millisecond
	h.open(t)
	both(t, func(t *testing.T, version int) {
		resp, err := h.visitor(t, version).Get("https://" + site)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		// One piece of exactly the door's own size, which must not be kept back.
		for _, s := range []string{"first", strings.Repeat("x", piece), "end"} {
			next <- s
			got := make([]byte, len(s))
			if _, err := io.ReadFull(resp.Body, got); err != nil || string(got) != s {
				t.Fatalf("got %.20q, %v", got, err)
			}
			time.Sleep(3 * h.patience)
		}
		if rest, err := io.ReadAll(resp.Body); err != nil || len(rest) != 0 {
			t.Errorf("then came %q, %v", rest, err)
		}
	})
}

// TestAVisitorWhoLeavesOneAnswerLying takes one answer and not the other, on
// one HTTP/2 connection. Only the second ends.
func TestAVisitorWhoLeavesOneAnswerLying(t *testing.T) {
	gone := make(chan struct{})
	h := build(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/large" {
			defer close(gone)
			for {
				if _, err := w.Write(make([]byte, 64<<10)); err != nil {
					return
				}
			}
		}
		_, _ = io.WriteString(w, "ok")
	}))
	h.patience = 200 * time.Millisecond
	h.open(t)
	browser := h.visitor(t, 2)
	lying, err := browser.Get("https://" + site + "/large")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lying.Body.Close() }()
	select {
	case <-gone:
	case <-time.After(10 * time.Second):
		t.Fatal("the application is still writing for a visitor who takes nothing")
	}
	resp, err := browser.Get("https://" + site + "/small")
	if err != nil {
		t.Fatal(err)
	}
	if got := body(t, resp); got != "ok" || h.places.ended.Load() != 0 {
		t.Errorf("the next page on the same connection is %q", got)
	}
}

func TestAHostnameThatIsClosed(t *testing.T) {
	h := build(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") }))
	h.rulesEvery, h.countsEvery = 20*time.Millisecond, 30*time.Millisecond
	h.open(t)
	browser := h.visitor(t, 2)
	get := func() int {
		resp, err := browser.Get("https://" + other)
		if err != nil {
			t.Fatal(err)
		}
		_ = body(t, resp)
		return resp.StatusCode
	}
	if got := get(); got != http.StatusOK {
		t.Fatalf("before: %d", got)
	}
	setRules(t, h.files.rules, site)
	waitFor(t, "nobody told the door, and it saw it", func() bool { return !h.files.open(other) })
	if got := get(); got != http.StatusMisdirectedRequest {
		t.Errorf("on the open connection, after it was closed: %d", got)
	}
	browser.CloseIdleConnections()
	if resp, err := browser.Get("https://" + other); err == nil {
		t.Errorf("a new connection gets %d", resp.StatusCode)
	}
	waitFor(t, "that one is counted, and written down", func() bool { return strings.Contains(h.log.String(), "failed_handshakes=1") })
	// And back, with a hostname that is new.
	h.authority.Write(t, h.files.certificates, "new.example")
	setRules(t, h.files.rules, site, other, "new.example")
	waitFor(t, "it is open", func() bool { return h.files.certificate("new.example", time.Now()) != nil })
	resp, err := browser.Get("https://new.example")
	if err != nil {
		t.Fatal(err)
	}
	if got := body(t, resp); got != "ok" {
		t.Errorf("a hostname that was just opened gives %q", got)
	}
}

func TestACertificateIsRenewed(t *testing.T) {
	h := build(t, http.NotFoundHandler())
	h.certificatesEvery = 20 * time.Millisecond
	h.open(t)
	serial := func() string { return h.line(t, site).ConnectionState().PeerCertificates[0].SerialNumber.String() }
	before := serial()
	h.authority.Write(t, h.files.certificates, site)
	waitFor(t, "a new visitor is shown the new one", func() bool { return serial() != before })
}

func TestWhoDoesNotGetThrough(t *testing.T) {
	h := build(t, http.NotFoundHandler()).open(t)
	for name, c := range map[string]*tls.Config{
		"an unknown hostname":   {ServerName: "unknown.example"},
		"no hostname":           {InsecureSkipVerify: true},
		"an older version":      {ServerName: site, MaxVersion: tls.VersionTLS12},
		"a certificate's proof": {ServerName: site, NextProtos: []string{"acme-tls/1"}},
	} {
		c.RootCAs = h.authority.Roots
		if conn, err := tls.Dial("tcp", h.at, c); err == nil {
			t.Errorf("%s got through", name)
			_ = conn.Close()
		}
	}
	waitFor(t, "all four are counted", func() bool { return h.handshakes.Load() == 4 })
	count := h.count()
	count(time.Now())
	count(time.Now())
	if s := h.log.String(); strings.Count(s, "failed_handshakes=4") != 1 || strings.Contains(s, "127.0.0.1") || strings.Contains(s, "example") {
		t.Errorf("the log says\n%s", s)
	}
}

// With a ticket a browser would come back without a new look at the hostname.
func TestNobodyComesBackOnATicket(t *testing.T) {
	h := build(t, http.NotFoundHandler()).open(t)
	c := &tls.Config{RootCAs: h.authority.Roots, ServerName: site, ClientSessionCache: tls.NewLRUClientSessionCache(4)}
	for range 2 {
		conn, err := tls.Dial("tcp", h.at, c)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(conn, "GET / HTTP/1.1\r\nHost: site.example\r\nConnection: close\r\n\r\n")
		_, _ = io.ReadAll(conn)
		if conn.ConnectionState().DidResume {
			t.Error("a visitor came back on a ticket")
		}
		_ = conn.Close()
	}
}

func TestTheEnd(t *testing.T) {
	begun, finish := make(chan struct{}), make(chan struct{})
	h := build(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "the first half")
		_ = http.NewResponseController(w).Flush()
		close(begun)
		<-finish
		_, _ = io.WriteString(w, " and the second")
	})).open(t)
	browser := h.visitor(t, 2)
	resp, err := browser.Get("https://" + site)
	if err != nil {
		t.Fatal(err)
	}
	<-begun
	ended := make(chan error, 1)
	go func() { ended <- h.stop() }()
	waitFor(t, "no new visitor gets in", func() bool {
		c, err := net.Dial("tcp", h.at)
		if err == nil {
			_ = c.Close()
		}
		return err != nil
	})
	close(finish)
	if got := body(t, resp); got != "the first half and the second" {
		t.Errorf("the answer that was under way: %q", got)
	}
	select {
	case err := <-ended:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(10 * time.Second):
		t.Error("the door does not end")
	}
}

// TestTheNumbersOfTheDesign (docs/design/concourse-p3-design.md, "The app's
// door"). Whoever changes one of them changes it there too.
func TestTheNumbersOfTheDesign(t *testing.T) {
	d, err := New(Config{Pod: netip.MustParseAddr("10.1.2.3"), ApplicationPort: 8080})
	if err != nil {
		t.Fatal(err)
	}
	s := d.server()
	for what, c := range map[string]struct{ have, want any }{
		"connections":                       {d.places.most, 64},
		"waiting begins after":              {aMoment, 100 * time.Millisecond},
		"sent while the line is full":       {mostAhead, 32 << 10},
		"nobody loses a place before":       {d.places.lots.Stay, 300 * time.Millisecond},
		"requests at once":                  {s.HTTP2.MaxConcurrentStreams, 8},
		"ahead on a connection":             {s.HTTP2.MaxReceiveBufferPerConnection, 64 << 10},
		"ahead for a request":               {s.HTTP2.MaxReceiveBufferPerStream, 64 << 10},
		"the largest frame":                 {s.HTTP2.MaxReadFrameSize, 16 << 10},
		"headers of a request":              {s.MaxHeaderBytes, 16 << 10},
		"handshake and headers within":      {s.ReadHeaderTimeout, 10 * time.Second},
		"idle for":                          {s.IdleTimeout, time.Minute},
		"no limit for a long download":      {s.WriteTimeout, time.Duration(0)},
		"an answer that is not taken":       {d.patience, 10 * time.Second},
		"the application begins within":     {d.app.within, 5 * time.Second},
		"it may be silent for":              {d.app.silent, time.Minute},
		"headers of an answer":              {d.app.transport.MaxResponseHeaderBytes, int64(16 << 10)},
		"lines of them":                     {mostLines, 100},
		"one connection for each request":   {d.app.transport.DisableKeepAlives, true},
		"nothing unpacked for a visitor":    {d.app.transport.DisableCompression, true},
		"no proxy":                          {d.app.transport.Proxy == nil, true},
		"rules every":                       {d.rulesEvery, 5 * time.Second},
		"certificates every":                {d.certificatesEvery, time.Minute},
		"counts every":                      {d.countsEvery, time.Minute},
		"answers under way at the end have": {goodbye, 35 * time.Second},
		"the oldest version":                {s.TLSConfig.MinVersion, uint16(tls.VersionTLS13)},
		"no tickets":                        {s.TLSConfig.SessionTicketsDisabled, true},
		"protocols":                         {s.Protocols.String(), "{HTTP1,HTTP2}"},
	} {
		if c.have != c.want {
			t.Errorf("%s: %v, want %v", what, c.have, c.want)
		}
	}
}

func TestARequestWithLongHeaders(t *testing.T) {
	asked := make(chan string, 1)
	h := build(t, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { asked <- r.URL.Path })).open(t)
	both(t, func(t *testing.T, version int) {
		req, err := http.NewRequest(http.MethodGet, "https://"+site, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X", strings.Repeat("x", 40<<10))
		if resp, err := h.visitor(t, version).Do(req); err == nil {
			if _ = body(t, resp); resp.StatusCode != http.StatusRequestHeaderFieldsTooLarge {
				t.Errorf("40 KiB of headers get %d", resp.StatusCode)
			}
		}
	})
	select {
	case p := <-asked:
		t.Errorf("the application was asked for %q", p)
	default:
	}
}

// TestTheCountsInTheLog: each number is that of the last minute, and under its
// own name.
func TestTheCountsInTheLog(t *testing.T) {
	h := build(t, http.NotFoundHandler())
	count := h.count()
	add := func(n uint64) {
		h.handshakes.Add(n)
		h.places.ended.Add(2 * n)
		h.places.refused.Add(3 * n)
		h.unanswered.Add(4 * n)
		h.faults.Add(5 * n)
	}
	add(1)
	count(time.Now())
	count(time.Now())
	add(10)
	count(time.Now())
	var lines []string
	for line := range strings.Lines(h.log.String()) {
		_, line, _ = strings.Cut(strings.TrimSpace(line), "msg=")
		lines = append(lines, line)
	}
	want := []string{
		`"in the last minute" failed_handshakes=1 ended_for_a_new_visitor=2 refused_because_full=3 without_an_answer_from_the_application=4 faults=5`,
		`"in the last minute" failed_handshakes=10 ended_for_a_new_visitor=20 refused_because_full=30 without_an_answer_from_the_application=40 faults=50`,
	}
	if !slices.Equal(lines, want) {
		t.Errorf("the log says\n%s", strings.Join(lines, "\n"))
	}
}

func TestReady(t *testing.T) {
	if Ready(t.Context(), netip.MustParseAddr("127.0.0.1"), 1, 2) {
		t.Error("ready at the machine's own address")
	}
	var ports []int
	for range 2 {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ln.Close() })
		ports = append(ports, ln.Addr().(*net.TCPAddr).Port)
	}
	here := netip.MustParseAddr("127.0.0.1")
	// A door without a certificate is ready, or an update would wait for ever.
	h := build(t, http.NotFoundHandler())
	h.files.certificates = t.TempDir()
	h.open(t)
	if door := netip.MustParseAddrPort(h.at); !accept(t.Context(), here, int(door.Port()), ports[0]) {
		t.Error("a door without a certificate is not ready")
	}
	if !accept(t.Context(), here, ports...) {
		t.Error("two open ports are not ready")
	}
	if accept(t.Context(), here, ports[0], 1) || accept(t.Context(), here, 1, ports[1]) {
		t.Error("ready with a closed port")
	}
	// And the whole question, as if this machine's own address were a Pod's.
	defer func() { ownAddress = usable }()
	ownAddress = func(netip.Addr) bool { return true }
	if !Ready(t.Context(), here, ports[0], ports[1]) {
		t.Error("the door and the application answer, and it is not ready")
	}
	if Ready(t.Context(), here, ports[0], 1) || Ready(t.Context(), here, 1, ports[1]) {
		t.Error("ready although the door or the application does not answer")
	}
	for _, c := range []Config{
		{ApplicationPort: 8080},
		{Pod: netip.MustParseAddr("127.0.0.1"), ApplicationPort: 8080},
		{Pod: netip.MustParseAddr("::ffff:127.0.0.1"), ApplicationPort: 8080},
		{Pod: netip.MustParseAddr("0.0.0.0"), ApplicationPort: 8080},
		{Pod: netip.MustParseAddr("10.0.0.1")},
	} {
		if _, err := New(c); err == nil {
			t.Errorf("a door with %v and port %d", c.Pod, c.ApplicationPort)
		}
	}
}
