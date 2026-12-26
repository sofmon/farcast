package door

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// What HTTP/2 looks like on the line (RFC 9113), for a visitor who does what no
// browser does.
const (
	preface = "PRI * HTTP/2.0\r\n\r\nSM\r\n\r\n"

	kindData         = 0
	kindHeaders      = 1
	kindSettings     = 4
	kindGoAway       = 7
	kindWindowUpdate = 8

	settingStreams = 3
	settingWindow  = 4
	settingFrame   = 5
)

func frameOf(kind, flags byte, stream uint32, payload []byte) []byte {
	b := binary.BigEndian.AppendUint32(nil, uint32(len(payload)))[1:]
	b = append(b, kind, flags)
	b = binary.BigEndian.AppendUint32(b, stream)
	return append(b, payload...)
}

// ask is a request for a path of site: the first three are known to every
// HTTP/2 program by number, and the hostname is written out.
func ask(stream uint32, path string) []byte {
	h := []byte{0x82, 0x87, 0x04, byte(len(path))}
	h = append(h, path...)
	h = append(h, 0x01, byte(len(site)))
	h = append(h, site...)
	return frameOf(kindHeaders, 0x5, stream, h) // the whole request
}

// greedy lets the door send as much as it likes.
func greedy() []byte {
	b := []byte(preface)
	setting := binary.BigEndian.AppendUint16(nil, settingWindow)
	b = append(b, frameOf(kindSettings, 0, 0, binary.BigEndian.AppendUint32(setting, 1<<31-1))...)
	return append(b, frameOf(kindWindowUpdate, 0, 0, binary.BigEndian.AppendUint32(nil, 1<<30))...)
}

func readFrame(r io.Reader) (kind byte, payload []byte, err error) {
	head := make([]byte, 9)
	if _, err := io.ReadFull(r, head); err != nil {
		return 0, nil, err
	}
	payload = make([]byte, int(head[0])<<16|int(head[1])<<8|int(head[2]))
	_, err = io.ReadFull(r, payload)
	return head[3], payload, err
}

// TestWhatTheDoorTellsABrowser reads the limits as they go over the line.
func TestWhatTheDoorTellsABrowser(t *testing.T) {
	h := build(t, http.NotFoundHandler()).open(t)
	c := h.line(t, site, "h2")
	_, _ = c.Write(greedy())
	kind, payload, err := readFrame(c)
	if err != nil || kind != kindSettings {
		t.Fatalf("the first frame is of kind %d, %v", kind, err)
	}
	got := map[uint16]uint32{}
	for ; len(payload) >= 6; payload = payload[6:] {
		got[binary.BigEndian.Uint16(payload)] = binary.BigEndian.Uint32(payload[2:])
	}
	for setting, want := range map[uint16]uint32{settingStreams: 8, settingWindow: 64 << 10, settingFrame: 16 << 10} {
		if got[setting] != want {
			t.Errorf("setting %d is %d, want %d", setting, got[setting], want)
		}
	}

	// A frame above the limit is refused when it is announced.
	_, _ = c.Write(frameOf(kindData, 0, 1, make([]byte, 16<<10+1))[:9])
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		kind, _, err := readFrame(c)
		if kind == kindGoAway || err == io.EOF {
			return
		}
		if err != nil {
			t.Fatalf("a frame above the limit: %v", err)
		}
	}
}

// TestPlacesInTheRealServer checks that the server's own reports about a
// connection reach the places.
func TestPlacesInTheRealServer(t *testing.T) {
	finish := make(chan struct{})
	h := build(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			<-finish
		}
		_, _ = io.WriteString(w, "ok")
	}))
	h.places.most, h.places.lots.Stay = 3, 0
	h.open(t)
	are := func(open, quiet int) func() bool {
		return func() bool { o, q := h.places.counts(); return o == open && q == quiet }
	}

	both(t, func(t *testing.T, version int) {
		busy := make(chan string, 1)
		browser := h.visitor(t, version)
		go func() {
			resp, err := browser.Get("https://" + site + "/slow")
			if err != nil {
				busy <- err.Error()
				return
			}
			b, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			busy <- string(b)
		}()
		waitFor(t, "the slow request is under way", are(1, 0))
		// Two that say nothing, and then two more.
		silent := []*tls.Conn{h.line(t, site), h.line(t, site)}
		waitFor(t, "two are waiting", are(3, 2))
		for _, c := range silent {
			_ = h.line(t, site)
			_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
			if _, err := c.Read(make([]byte, 1)); err == nil || strings.Contains(err.Error(), "timeout") {
				t.Errorf("the one that waited longest is still there: %v", err)
			}
		}
		finish <- struct{}{}
		if got := <-busy; got != "ok" {
			t.Errorf("the slow request got %q", got)
		}
		waitFor(t, "all three are without a request", are(3, 3))
		browser.CloseIdleConnections()
		h.places.mu.Lock()
		all := slices.Collect(maps.Keys(h.places.all))
		h.places.mu.Unlock()
		for _, v := range all {
			_ = v.Close()
		}
		waitFor(t, "everybody has left", are(0, 0))
	})
}

// TestACrowdThatReadsNothing is the ADR's own test: strangers who read nothing
// cannot push the door past its memory limit. The visitors and the application
// are in this process too, so what is measured is more than the door's part.
//
// The limit of the container is 128 MiB. What the operating system keeps for
// the connections is on top of this (steady.go): with twice what the door asks
// for, 10 MiB for the visitors' and 24 MiB for those to the application.
func TestACrowdThatReadsNothing(t *testing.T) {
	t.Run("and says nothing more", func(t *testing.T) { crowd(t, nil) })
	// Go answers each of these, and keeps the answers that do not get away.
	t.Run("and asks whether the door is there", func(t *testing.T) {
		crowd(t, bytes.Repeat(frameOf(6, 0, 0, make([]byte, 8)), 9800))
	})
}

func crowd(t *testing.T, more []byte) {
	const most = 60 << 20
	h := build(t, http.NotFoundHandler())
	// 512 real connections more would use up what a Mac has for all programs.
	h.app.transport.DialContext = inMemory(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		b := make([]byte, 4<<10)
		for {
			if _, err := w.Write(b); err != nil {
				return
			}
		}
	}))
	h.patience = time.Minute
	h.open(t)
	before := inUse()

	var all sync.WaitGroup
	t.Cleanup(all.Wait)
	var lines []*tls.Conn
	for range connections {
		c := h.line(t, site, "h2")
		lines = append(lines, c)
		all.Go(func() {
			b := greedy()
			for i := range streams {
				b = append(b, ask(uint32(2*i+1), "/")...)
			}
			if more == nil {
				// And the largest frame that is allowed, announced and never sent.
				b = append(b, frameOf(kindData, 0, 1, make([]byte, frame))[:9]...)
			}
			if _, err := c.Write(b); err != nil {
				t.Error(err)
			}
		})
	}
	all.Wait()
	waitFor(t, "every connection is busy", func() bool {
		open, quiet := h.places.counts()
		return open == connections && quiet == 0
	})
	waitFor(t, "every line is full", func() bool {
		h.places.mu.Lock()
		defer h.places.mu.Unlock()
		for v := range h.places.all {
			if v.full.IsZero() || time.Since(v.full) < aMoment {
				return false
			}
		}
		return true
	})
	for _, c := range lines {
		all.Go(func() {
			for rest := more; len(rest) > 0; rest = rest[min(len(rest), 1<<10):] {
				if _, err := c.Write(rest[:min(len(rest), 1<<10)]); err != nil {
					return // the door has ended it
				}
			}
		})
	}
	peak := uint64(0)
	for range 40 {
		time.Sleep(25 * time.Millisecond)
		peak = max(peak, inUse())
	}
	t.Logf("%d connections with %d answers that nobody reads: %.1f MiB more than before", connections, streams, float64(peak-before)/(1<<20))
	if open, _ := h.places.counts(); (open == 0) != (more != nil) {
		t.Errorf("%d connections are still there", open)
	}
	if peak-before > most {
		t.Errorf("it took %d MiB more, and at most %d are planned", (peak-before)>>20, most>>20)
	}
}

// inMemory serves app on lines that exist only inside this process.
func inMemory(t *testing.T, app http.Handler) func(context.Context, string, string) (net.Conn, error) {
	t.Helper()
	ln := &pipes{calls: make(chan net.Conn), closed: make(chan struct{})}
	server := &http.Server{Handler: app}
	t.Cleanup(func() { _ = server.Close() })
	go func() { _ = server.Serve(ln) }()
	return func(ctx context.Context, _, _ string) (net.Conn, error) {
		ours, theirs := net.Pipe()
		select {
		case ln.calls <- theirs:
			return ours, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// pipes is the listener for them.
type pipes struct {
	calls  chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func (p *pipes) Accept() (net.Conn, error) {
	select {
	case c := <-p.calls:
		return c, nil
	case <-p.closed:
		return nil, net.ErrClosed
	}
}

func (p *pipes) Close() error {
	p.once.Do(func() { close(p.closed) })
	return nil
}

func (p *pipes) Addr() net.Addr { return &net.TCPAddr{} }

func inUse() uint64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapInuse + m.StackInuse
}

// TestSmallThingsOfAnAnswer checks what Go would otherwise add or leave out.
func TestSmallThingsOfAnAnswer(t *testing.T) {
	sent := make(chan http.Header, 1)
	h := build(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent <- r.Header
		w.Header()["Content-Type"] = nil
		w.Header()["Date"] = nil
		w.Header().Set("Content-Length", "15")
		_, _ = io.WriteString(w, "<html>no type\r\n"[:15])
	})).open(t)
	both(t, func(t *testing.T, version int) {
		for _, c := range [][2]string{{http.MethodGet}, {http.MethodHead}, {http.MethodGet, "script"}, {http.MethodGet, "style"}} {
			method, use := c[0], c[1]
			req, err := http.NewRequest(method, "https://"+site, nil)
			if err != nil {
				t.Fatal(err)
			}
			if use != "" {
				req.Header.Set("Sec-Fetch-Dest", use)
			}
			resp, err := h.visitor(t, version).Do(req)
			if err != nil {
				t.Fatal(err)
			}
			got := body(t, resp)
			if method == http.MethodGet && len(got) != 15 || method == http.MethodHead && got != "" {
				t.Errorf("%s: the body is %q", method, got)
			}
			if _, guessed := resp.Header["Content-Type"]; guessed || resp.ContentLength != 15 {
				t.Errorf("%s: a type %q, a length of %d", method, resp.Header["Content-Type"], resp.ContentLength)
			}
			// Nor may the browser guess, except where it needs to.
			if got := resp.Header.Get("X-Content-Type-Options"); (got == "nosniff") != (use == "") {
				t.Errorf("%s for %q: the browser may guess: %q", method, use, got)
			}
			// A visitor who names no compression gets none, and the application
			// is not asked for any.
			if in := <-sent; in.Get("Accept-Encoding") != "" || in.Get("User-Agent") != "" {
				t.Errorf("%s: the application was sent %v", method, in)
			}
		}
	})

	// What a browser does not take for a type is as good as none. It would
	// guess, and could run a script in a stranger's text.
	for given, passes := range map[string]bool{
		"": false, "x": false, "*/*": false, "Unknown/Unknown ; a=b": false, "application/unknown": false, "/html": false, "text/": false, "; charset=utf-8": false,
		"text/html": true, "text/html;;": true, " text/html; charset": true, "TEXT/HTML": true, "image/svg+xml": true,
	} {
		for _, use := range []string{"", "script"} {
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			r.Header.Set("Sec-Fetch-Dest", use)
			out := http.Header{}
			dressAnswer(out, r, &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {given}}}, func(string) bool { return true }, time.Now())
			if got := out.Get("Content-Type"); passes && got != given || !passes && out["Content-Type"] != nil {
				t.Errorf("the type %q becomes %q", given, got)
			}
			if got := out.Get("X-Content-Type-Options"); (got == "nosniff") != (!passes && use == "") {
				t.Errorf("the type %q for %q: the browser may guess: %q", given, use, got)
			}
		}
	}

	// 304 has no body, and must not name the length of one.
	h = build(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotModified) })).open(t)
	c := h.line(t, site)
	_, _ = io.WriteString(c, "GET / HTTP/1.1\r\nHost: "+site+"\r\n\r\n")
	resp, err := http.ReadResponse(bufio.NewReader(c), nil)
	if err != nil || resp.StatusCode != http.StatusNotModified || resp.Header.Get("Content-Length") != "" {
		t.Errorf("%v, %v", resp, err)
	}
}
