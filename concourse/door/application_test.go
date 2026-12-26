package door

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// speaks is an application that writes its answers itself, and says how the
// first line of each request was written.
func speaks(t *testing.T, answer func(c net.Conn, line string)) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = c.Close() }()
				in := bufio.NewReader(c)
				line, err := in.ReadString('\n')
				for l := line; err == nil && l != "\r\n"; {
					l, err = in.ReadString('\n')
				}
				if err == nil {
					answer(c, strings.TrimSpace(line))
				}
			}()
		}
	}()
	return ln.Addr().String()
}

// TestAPathArrivesAsItWasWritten, also one with a letter that a browser leaves
// as it is although it should not. Go would write such a path anew, and an
// application would look for another page.
func TestAPathArrivesAsItWasWritten(t *testing.T) {
	got := make(chan string, 1)
	h := build(t, http.NotFoundHandler())
	h.app = newApplication(speaks(t, func(c net.Conn, line string) {
		got <- line
		_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nok")
	}))
	h.open(t)
	for sent, want := range map[string]string{
		"/wiki/AC%2FDC|live":                  "/wiki/AC%2FDC|live",
		"/%2e%2e/x|":                          "/%2e%2e/x|",
		"/a%3Bb|?q=|&r=%7C":                   "/a%3Bb|?q=|&r=%7C",
		"/a%2Fb":                              "/a%2Fb",
		"/a^`{}\"<>\\b":                       "/a^`{}\"<>\\b",
		"/?":                                  "/?",
		"https://site.example/a%2Fb|c?x":      "/a%2Fb|c?x",
		"https://site.example":                "/",
		"//elsewhere.example/x":               "//elsewhere.example/x",
		"/https://elsewhere.example:80/a%2Fb": "/https://elsewhere.example:80/a%2Fb",
	} {
		c := h.line(t, site)
		_, _ = io.WriteString(c, "GET "+sent+" HTTP/1.1\r\nHost: "+site+"\r\n\r\n")
		resp, err := http.ReadResponse(bufio.NewReader(c), nil)
		if err != nil {
			t.Fatalf("%s: %v", sent, err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Errorf("%s: %d", sent, resp.StatusCode)
			continue
		}
		if line := <-got; line != "GET "+want+" HTTP/1.1" {
			t.Errorf("%s arrives as %q", sent, line)
		}
	}
	// Whatever a path begins with, it cannot make another line of it.
	c := h.line(t, site)
	_, _ = io.WriteString(c, "GET //elsewhere.example/a%2Fb| HTTP/1.1\r\nHost: "+site+"\r\n\r\n")
	if _, err := http.ReadResponse(bufio.NewReader(c), nil); err != nil {
		t.Fatal(err)
	}
	if line := <-got; !strings.HasPrefix(line, "GET //elsewhere.example/a") || strings.Count(line, " ") != 2 {
		t.Errorf("it arrives as %q", line)
	}
}

// TestTheApplicationsHeadersHaveALimit, in their size and in their number,
// before the last one has come. Go needs some hundred bytes for each line.
func TestTheApplicationsHeadersHaveALimit(t *testing.T) {
	const ok, end = "HTTP/1.1 200 OK\r\n", "Content-Length: 2\r\n\r\nok"
	lines := func(n int) string { return strings.Repeat("a:\r\n", n) }
	for what, c := range map[string]struct {
		says  string
		stays bool // with the line open, and says nothing more
		want  int
	}{
		"as many as may be":           {ok + lines(mostLines-3) + end, false, 200},
		"one more":                    {ok + lines(mostLines-2) + end, false, 503},
		"too many, and no end":        {ok + lines(mostLines), true, 503},
		"too long, and no end":        {ok + "a: " + strings.Repeat("x", mostHeaders), true, 503},
		"many announcements":          {strings.Repeat("HTTP/1.1 103 Early Hints\r\na: b\r\n\r\n", 40) + ok + end, true, 503},
		"many spaces, and many lines": {"HTTP/1.1  103 Early Hints\r\n\r\n" + ok + lines(mostLines), true, 503},
		"two spaces":                  {"HTTP/1.1  200 OK\r\n" + end, false, 200},
		"one announcement":            {"HTTP/1.1 103 Early Hints\r\nLink: </x>\r\n\r\n" + ok + end, false, 200},
		"an announcement, and a page with many lines": {"HTTP/1.1 103 Early Hints\r\nLink: </x>\r\n\r\n" + ok + "\r\n" + strings.Repeat("\r\n", 5*mostLines), false, 200},
		"a page with many lines":                      {ok + "\r\n" + strings.Repeat("\r\n", 5*mostLines), false, 200},
		"a page that looks like it":                   {ok + "Content-Length: 400\r\n\r\n" + strings.Repeat("a:\n\n", 100), false, 200},
	} {
		h := build(t, http.NotFoundHandler())
		over := make(chan struct{})
		h.app = newApplication(speaks(t, func(line net.Conn, _ string) {
			_, _ = io.WriteString(line, c.says)
			if c.stays {
				<-over
			}
		}))
		h.app.within = 3 * time.Second
		h.open(t)
		began := time.Now()
		resp, err := h.visitor(t, 1).Get("https://" + site)
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if _ = body(t, resp); resp.StatusCode != c.want {
			t.Errorf("%s: %d, want %d", what, resp.StatusCode, c.want)
		}
		if time.Since(began) > 2*time.Second {
			t.Errorf("%s: only the time ended it", what)
		}
		close(over)
	}
}

// TestWhereTheApplicationIs: at the Pod's own address, whatever anybody asks
// for (ADR 0026 decision 5).
func TestWhereTheApplicationIs(t *testing.T) {
	d, err := New(Config{Pod: netip.MustParseAddr("::ffff:10.1.2.3"), ApplicationPort: 8080})
	if err != nil {
		t.Fatal(err)
	}
	if d.app.at != "10.1.2.3:8080" {
		t.Errorf("the application is asked at %s", d.app.at)
	}

	here := speaks(t, func(c net.Conn, _ string) {})
	elsewhere, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = elsewhere.Close() }()
	c, err := newApplication(here).transport.DialContext(t.Context(), "tcp", elsewhere.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if got := c.RemoteAddr().String(); got != here {
		t.Errorf("it went to %s, want %s", got, here)
	}
}

// TestAnAnswerForHead is about an application that knows HEAD and answers it as
// it should.
func TestAnAnswerForHead(t *testing.T) {
	h := build(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-Match") != `"1"` || r.Header.Get("If-Unmodified-Since") == "" {
			w.WriteHeader(http.StatusPreconditionRequired)
			return
		}
		w.Header().Set("Content-Length", "5")
		w.Header().Set("X-Was", r.Method)
		w.Header().Set("Etag", r.Method)
		_, _ = io.WriteString(w, "a pag")
	})).open(t)
	both(t, func(t *testing.T, version int) {
		req, err := http.NewRequest(http.MethodHead, "https://"+site, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("If-Match", `"1"`)
		req.Header.Set("If-Unmodified-Since", "Thu, 24 Dec 2026 10:00:00 GMT")
		resp, err := h.visitor(t, version).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if got := body(t, resp); got != "" || resp.StatusCode != http.StatusOK || resp.ContentLength != 5 || resp.Header.Get("Etag") != http.MethodHead {
			t.Errorf("%d, a body %q, a length of %d and %v", resp.StatusCode, got, resp.ContentLength, resp.Header)
		}
	})
}

// TestAVisitorWhoAsksAndCancels leaves nothing behind when the application takes
// nobody in. Go by itself would go on calling it for five seconds each time.
func TestAVisitorWhoAsksAndCancels(t *testing.T) {
	h := build(t, http.NotFoundHandler())
	var calling, called atomic.Int64
	h.app.call = func(ctx context.Context, _, _ string) (net.Conn, error) {
		called.Add(1)
		calling.Add(1)
		defer calling.Add(-1)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	h.open(t)
	browser := h.visitor(t, 2)
	for range 50 {
		ctx, cancel := context.WithCancel(t.Context())
		before := called.Load()
		var all sync.WaitGroup
		for range streams {
			all.Go(func() {
				req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+site, nil)
				if err != nil {
					t.Error(err)
					return
				}
				if resp, err := browser.Do(req); err == nil {
					_ = resp.Body.Close()
				}
			})
		}
		waitFor(t, "the application is called", func() bool { return called.Load() > before })
		cancel()
		all.Wait()
	}
	waitFor(t, "no call is left", func() bool { return calling.Load() == 0 })
	if h.app.within != answerWithin {
		t.Error("the time was up before the visitor was gone")
	}
}

// noted notes what the door asks the operating system for.
type noted struct {
	net.Conn
	read, write, linger int
}

func (n *noted) SetReadBuffer(b int) error  { n.read = b; return nil }
func (n *noted) SetWriteBuffer(b int) error { n.write = b; return nil }
func (n *noted) SetLinger(s int) error      { n.linger = s; return nil }

type one struct{ net.Conn }

func (o one) Accept() (net.Conn, error) { return o.Conn, nil }
func (o one) Addr() net.Addr            { return o.LocalAddr() }

// TestWhatTheSystemKeeps for one connection is bounded on both sides of the
// door.
func TestWhatTheSystemKeeps(t *testing.T) {
	ours, theirs := net.Pipe()
	defer func() { _ = errors.Join(ours.Close(), theirs.Close()) }()
	line := &noted{Conn: ours, linger: -1}
	a := newApplication("192.0.2.1:8080")
	a.call = func(context.Context, string, string) (net.Conn, error) { return line, nil }
	if _, err := a.transport.DialContext(t.Context(), "tcp", ""); err != nil {
		t.Fatal(err)
	}
	if line.read != 16<<10 || line.write != 8<<10 || line.linger != 0 {
		t.Errorf("to the application: %d and %d bytes, linger %d", line.read, line.write, line.linger)
	}
	line = &noted{Conn: ours, linger: -1}
	l := &listener{Listener: one{line}, places: newPlaces(1), own: func(netip.Addr) bool { return false }}
	if _, err := l.Accept(); err != nil {
		t.Fatal(err)
	}
	if line.read != 16<<10 || line.write != 64<<10 || line.linger != -1 {
		t.Errorf("to a visitor: %d and %d bytes, linger %d", line.read, line.write, line.linger)
	}
}
