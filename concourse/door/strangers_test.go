package door

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// These are the attacks that the reviewers of the design tried, each against
// the running door.

// nothingPlease is how an HTTP/2 visitor says that no answer may send anything.
func nothingPlease() []byte {
	setting := binary.BigEndian.AppendUint16(nil, settingWindow)
	return append([]byte(preface), frameOf(kindSettings, 0, 0, binary.BigEndian.AppendUint32(setting, 0))...)
}

func moreRoom(stream uint32) []byte {
	return frameOf(kindWindowUpdate, 0, stream, binary.BigEndian.AppendUint32(nil, 64<<10))
}

// TestNobodyKeepsEveryPlace has the ways to close a site for almost nothing. In
// each, strangers hold every place and give no reason to end one of them. Who
// is ended is back at once.
func TestNobodyKeepsEveryPlace(t *testing.T) {
	const refused = "/.well-known/acme-challenge" // the door's own answer
	app := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/slow":
			time.Sleep(30 * time.Millisecond)
		case "/events":
			for r.Context().Err() == nil {
				_, _ = io.WriteString(w, "data: x\n\n")
				_ = http.NewResponseController(w).Flush()
				time.Sleep(10 * time.Millisecond)
			}
			return
		}
		_, _ = io.WriteString(w, "a page")
	})
	const back = 20 * time.Millisecond // that a stranger needs to come back
	for what, stranger := range map[string]struct {
		rests    time.Duration // besides
		protocol string
		does     func(ctx context.Context, c io.ReadWriter, patience time.Duration) // until the connection ends
	}{
		"they ask and never take": {0, "h2", func(ctx context.Context, c io.ReadWriter, patience time.Duration) {
			go func() { _, _ = io.Copy(io.Discard, c) }()
			_, err := c.Write(nothingPlease())
			for stream := uint32(1); err == nil && ctx.Err() == nil; stream += 2 {
				// Before the last one is given up, the next is there. And a
				// message that belongs to no answer, so that the line moves.
				path := "/"
				if stream%4 == 1 {
					path = refused
				}
				_, err = c.Write(append(ask(stream, path), frameOf(6, 0, 0, make([]byte, 8))...))
				time.Sleep(patience / 3)
			}
		}},
		"they take each answer a little late": {0, "h2", func(ctx context.Context, c io.ReadWriter, _ time.Duration) {
			go func() { _, _ = io.Copy(io.Discard, c) }()
			_, err := c.Write(append(nothingPlease(), ask(1, refused)...))
			for stream := uint32(3); err == nil && ctx.Err() == nil; stream += 2 {
				time.Sleep(aMoment * 6 / 10)
				_, err = c.Write(slices.Concat(ask(stream, refused), moreRoom(stream-2), moreRoom(0)))
			}
		}},
		"they ask again and again for a slow page": {0, "h2", func(ctx context.Context, c io.ReadWriter, _ time.Duration) {
			go func() { _, _ = io.Copy(io.Discard, c) }()
			_, err := c.Write(greedy())
			for stream := uint32(1); err == nil && ctx.Err() == nil; stream += 2 {
				_, err = c.Write(ask(stream, "/slow"))
				time.Sleep(20 * time.Millisecond)
			}
		}},
		"they read what never ends": {0, "http/1.1", func(_ context.Context, c io.ReadWriter, _ time.Duration) {
			_, _ = io.WriteString(c, "GET /events HTTP/1.1\r\nHost: "+site+"\r\n\r\n")
			_, _ = io.Copy(io.Discard, c)
		}},
		// After its answer to these two, Go waits for half a second.
		"they promise a form": {80 * time.Millisecond, "http/1.1", func(_ context.Context, c io.ReadWriter, _ time.Duration) {
			_, _ = io.WriteString(c, "POST / HTTP/1.1\r\nHost: "+site+"\r\nContent-Length: 5\r\n\r\n")
			_, _ = io.Copy(io.Discard, c)
		}},
		"they send too long headers": {80 * time.Millisecond, "http/1.1", func(_ context.Context, c io.ReadWriter, _ time.Duration) {
			_, _ = io.WriteString(c, "GET / HTTP/1.1\r\nHost: "+site+"\r\nX: "+strings.Repeat("x", 24<<10))
			_, _ = io.Copy(io.Discard, c)
		}},
	} {
		t.Run(what, func(t *testing.T) {
			h := build(t, app)
			h.patience = 600 * time.Millisecond
			// In proportion to the real numbers: until every place in turn was
			// taken away, more time passes than one stay.
			h.places.most, h.places.lots.Stay = 8, 40*time.Millisecond
			h.open(t)
			ctx, stop := context.WithCancel(t.Context())
			var strangers sync.WaitGroup
			t.Cleanup(strangers.Wait)
			t.Cleanup(stop)

			var lost atomic.Uint64
			for range h.places.most {
				strangers.Go(func() {
					for ctx.Err() == nil {
						if c, err := h.dial(site, stranger.protocol); err == nil {
							end := context.AfterFunc(ctx, func() { _ = c.Close() })
							stranger.does(ctx, c, h.patience)
							end()
							_ = c.Close()
							lost.Add(1)
						}
						time.Sleep(back + stranger.rests)
					}
				})
			}
			waitFor(t, "strangers hold every place", func() bool {
				open, _ := h.places.counts()
				return open == h.places.most
			})
			time.Sleep(2 * aMoment)

			// An honest visitor comes, again and again, with both kinds of HTTP.
			came, why := 0, []string(nil)
			for i := range 20 {
				resp, err := h.visitor(t, 1+i%2).Get("https://" + site)
				if err == nil {
					if got, err := io.ReadAll(resp.Body); err == nil && string(got) == "a page" {
						came++
					}
					_ = resp.Body.Close()
				} else {
					why = append(why, err.Error())
				}
				time.Sleep(30 * time.Millisecond)
			}
			// Where lots are drawn, one or two of them have no luck.
			if came < 15 {
				t.Errorf("%d of 20 honest visitors got the page. The others: %q", came, why)
			}
			t.Logf("%d of 20 got the page, %d strangers lost their place, %d were refused", came, lost.Load(), h.places.refused.Load())
		})
	}
}

// TestALateAnswer: behind an answer that has no body, a browser takes what comes
// next for the next answer. With 205 an application could write a whole one
// there, with headers of its own choice.
func TestALateAnswer(t *testing.T) {
	for _, status := range []int{http.StatusNoContent, http.StatusResetContent, http.StatusNotModified} {
		h := build(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			c, _, err := http.NewResponseController(w).Hijack()
			if err != nil {
				return
			}
			defer func() { _ = c.Close() }()
			_, _ = fmt.Fprintf(c, "HTTP/1.1 %d x\r\nTransfer-Encoding: chunked\r\n\r\n", status)
			time.Sleep(50 * time.Millisecond)
			_, _ = io.WriteString(c, "2f\r\nHTTP/1.1 200 OK\r\nSet-Cookie: a=b\r\n\r\nforeign\r\n0\r\n\r\n")
		})).open(t)
		c := h.line(t, site)
		_, _ = io.WriteString(c, "GET / HTTP/1.1\r\nHost: "+site+"\r\n\r\n")
		_ = c.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
		if got, _ := io.ReadAll(c); !bytes.HasPrefix(got, []byte(fmt.Sprintf("HTTP/1.1 %d ", status))) || !bytes.HasSuffix(got, []byte("\r\n\r\n")) ||
			bytes.Count(got, []byte("\r\n\r\n")) != 1 {
			t.Errorf("%d: the visitor gets %q", status, got)
		}
	}
}

// TestAnAnswerDoesNotReachTheNextVisitor has an application with a common
// mistake: it sends a body for HEAD. What it sends contains the visitor's own
// words, and they are a whole answer.
func TestAnAnswerDoesNotReachTheNextVisitor(t *testing.T) {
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
				for {
					r, err := http.ReadRequest(in)
					if err != nil {
						return
					}
					text := "home"
					if q := r.URL.Query().Get("t"); q != "" {
						text = q
					}
					_, _ = fmt.Fprintf(c, "HTTP/1.1 200 OK\r\nContent-Type: text/plain\r\nContent-Length: %d\r\n\r\n%s", len(text), text)
				}
			}()
		}
	}()
	h := build(t, http.NotFoundHandler())
	h.app = newApplication(ln.Addr().String())
	var said bytes.Buffer // only written by the logger, which has a lock
	log.SetOutput(&said)
	t.Cleanup(func() { log.SetOutput(io.Discard) })
	h.open(t)

	const foreign = "HTTP%2F1.1%20200%20OK%0D%0AContent-Type:%20text%2Fhtml%0D%0AContent-Length:%203%0D%0A%0D%0Abad"
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	stranger, honest := h.visitor(t, 2), h.visitor(t, 2)
	for range 4 {
		go func() {
			for ctx.Err() == nil {
				if resp, err := stranger.Head("https://" + site + "/?t=" + foreign); err == nil {
					_ = resp.Body.Close()
				}
			}
		}()
	}
	for range 400 {
		resp, err := honest.Get("https://" + site + "/home")
		if err != nil {
			t.Fatal(err)
		}
		if got := body(t, resp); got != "home" || resp.Header.Get("Content-Type") != "text/plain" {
			t.Fatalf("somebody who asked for the home page got %q as %s", got, resp.Header.Get("Content-Type"))
		}
	}
	stop()
	_ = h.stop()
	if said.Len() > 0 {
		t.Errorf("Go wrote what the application said into the log:\n%.300s", said.String())
	}
}

// TestACancelledRequestLeavesNoPort looks at it from the application's side. An
// ordinary end keeps the port on the door's side for a minute, a hard one does
// not.
func TestACancelledRequestLeavesNoPort(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	came, ended := make(chan struct{}), make(chan error, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			ended <- err
			return
		}
		defer func() { _ = c.Close() }()
		if _, err := http.ReadRequest(bufio.NewReader(c)); err != nil {
			ended <- err
			return
		}
		close(came)
		_, err = c.Read(make([]byte, 1))
		ended <- err
	}()
	h := build(t, http.NotFoundHandler())
	h.app = newApplication(ln.Addr().String())
	h.open(t)
	ctx, cancel := context.WithCancel(t.Context())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+site, nil)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		if resp, err := h.visitor(t, 2).Do(req); err == nil {
			_ = resp.Body.Close()
		}
	}()
	select {
	case <-came:
	case <-time.After(5 * time.Second):
		t.Fatal("the request did not reach the application")
	}
	cancel()
	select {
	case err := <-ended:
		if !errors.Is(err, syscall.ECONNRESET) {
			t.Errorf("the application sees %v, want a hard end", err)
		}
	case <-time.After(5 * time.Second):
		t.Error("the application still waits for a visitor who has gone")
	}
	_ = h.stop()
	if n := h.unanswered.Load(); n != 0 {
		t.Errorf("%d requests count as not answered, and it was the visitor who left", n)
	}
}

// TestWhatNoBrowserSends are addresses that HTTP/2 can carry and an HTTP/1
// application would read as something else.
func TestWhatNoBrowserSends(t *testing.T) {
	asked := make(chan string, 1)
	h := build(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked <- r.RequestURI
		_, _ = io.WriteString(w, "a page")
	})).open(t)
	for _, path := range []string{"/?x HTTP/1.0", "/a b", "/?x#y", "/#y", "/?\x7f", "/\xc3\xa9", "/?\xc3\xa9", "/?a\tb", "/?a\r\nX-B: c"} {
		c := h.line(t, site, "h2")
		_, _ = c.Write(append(greedy(), ask(1, path)...))
		_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
		for {
			kind, payload, err := readFrame(c)
			if err != nil {
				t.Fatalf("%q: %v", path, err)
			}
			// 0x8c is ":status 400" in the table of HTTP/2. A broken-off answer
			// is right too: Go refuses some of these before the door does.
			if kind == kindHeaders && payload[0] != 0x8c {
				t.Errorf("%q: the answer begins with %#x", path, payload[0])
			}
			if kind == kindHeaders || kind == 3 || kind == kindGoAway {
				break
			}
		}
	}
	select {
	case got := <-asked:
		t.Errorf("the application was asked for %q", got)
	default:
	}

	// What browsers do send arrives byte for byte.
	const odd = `/a%20b/%2F/c;d?x={y|z}^&%zz='"<>` + "`" + `\&a=b+c`
	c := h.line(t, site, "h2")
	_, _ = c.Write(append(greedy(), ask(1, odd)...))
	select {
	case got := <-asked:
		if got != odd {
			t.Errorf("the application was asked for %q, want %q", got, odd)
		}
	case <-time.After(5 * time.Second):
		t.Error("an address that is allowed did not arrive")
	}
}

// TestAnswersMoveTogether needs Go to send all answers in turn: the
// urgent ones would otherwise hold back the other until it is given up.
func TestAnswersMoveTogether(t *testing.T) {
	h := build(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		size := 1 << 20
		if strings.HasPrefix(r.URL.Path, "/small") {
			size = 40 << 10
		}
		_, _ = w.Write(make([]byte, size))
	})).open(t)
	c := h.line(t, site, "h2")
	b := greedy()
	urgent := func(stream uint32, path, priority string) []byte {
		block := []byte{0x82, 0x87, 0x04, byte(len(path))}
		block = append(append(block, path...), 0x01, byte(len(site)))
		block = append(append(block, site...), 0x00, byte(len("priority")))
		block = append(append(block, "priority"...), byte(len(priority)))
		return frameOf(kindHeaders, 0x5, stream, append(block, priority...))
	}
	for i := range uint32(4) {
		b = append(b, urgent(2*i+1, "/large", "u=0")...)
	}
	b = append(b, urgent(9, "/small", "u=7")...)
	if _, err := c.Write(b); err != nil {
		t.Fatal(err)
	}
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	large, small := 0, 0
	head := make([]byte, 9)
	for small < 40<<10 {
		if _, err := io.ReadFull(c, head); err != nil {
			t.Fatalf("after %d KiB of the small one and %d KiB of the others: %v", small>>10, large>>10, err)
		}
		n := int(head[0])<<16 | int(head[1])<<8 | int(head[2])
		if _, err := io.CopyN(io.Discard, c, int64(n)); err != nil {
			t.Fatal(err)
		}
		if head[3] == kindData {
			if binary.BigEndian.Uint32(head[5:]) == 9 {
				small += n
			} else {
				large += n
			}
		}
	}
	if large > 2<<20 {
		t.Errorf("the small one was complete after %d KiB of the urgent ones", large>>10)
	}
}
