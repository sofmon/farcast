package lease

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func reader(s string) *bufio.Reader { return bufio.NewReader(strings.NewReader(s)) }

// head is an answer that says 200 and then whatever a test wants.
func head(lines string) string { return "HTTP/1.1 200 OK\r\n" + lines + "\r\n" }

func withLength(body string) string {
	return head("Content-Length: "+strconv.Itoa(len(body))+"\r\n") + body
}

// The entrance was taken over. It has the right key, and does what it likes.
func TestAnEntranceThatWasTakenOver(t *testing.T) {
	k := newKeys(t)
	good := reportText
	forever := func(conn net.Conn, piece string, pause time.Duration) {
		for {
			if _, err := conn.Write([]byte(piece)); err != nil {
				return
			}
			time.Sleep(pause)
		}
	}
	say := func(text string) func(net.Conn) {
		return func(conn net.Conn) { _, _ = conn.Write([]byte(text)) }
	}
	for name, c := range map[string]struct {
		answer func(conn net.Conn) // after TechnoCore's question
		want   error
	}{
		"silence":                    {func(conn net.Conn) { _, _ = io.Copy(io.Discard, conn) }, ErrTimeout},
		"the end, without an answer": {func(net.Conn) {}, ErrNoAnswer},
		"half an answer":             {say("HTTP/1.1 200 OK\r\nContent-Le"), ErrAnswer},
		"half a body":                {say(head("Content-Length: 100\r\n") + good[:50]), ErrAnswer},
		"a drip in the first line":   {func(conn net.Conn) { forever(conn, "H", 10*time.Millisecond) }, ErrTimeout},
		"a drip in the headers":      {func(conn net.Conn) { say("HTTP/1.1 200 OK\r\n")(conn); forever(conn, "a: b\r\n", 10*time.Millisecond) }, ErrTimeout},
		"a drip in the body": {func(conn net.Conn) {
			say(head("Content-Length: 4096\r\n"))(conn)
			forever(conn, " ", 10*time.Millisecond)
		}, ErrTimeout},
		"headers without end": {func(conn net.Conn) {
			say("HTTP/1.1 200 OK\r\n")(conn)
			forever(conn, strings.Repeat("a: "+marker+"\r\n", 1000), 0)
		}, ErrAnswer},
		"one line without end":            {func(conn net.Conn) { forever(conn, strings.Repeat("a", 16<<10), 0) }, ErrAnswer},
		"a body without a length":         {func(conn net.Conn) { say(head(""))(conn); forever(conn, strings.Repeat(" ", 16<<10), 0) }, ErrAnswer},
		"a body without a length, short":  {say(head("") + good), ErrAnswer},
		"a length of 8 EiB":               {say(head("Content-Length: 9223372036854775807\r\n") + good), ErrAnswer},
		"a length above 64 bits":          {say(head("Content-Length: 99999999999999999999\r\n") + good), ErrAnswer},
		"a length one too large":          {say(head("Content-Length: 4097\r\n") + good + strings.Repeat(" ", 4097-len(good))), ErrAnswer},
		"two lengths":                     {say(head("Content-Length: 5\r\nContent-Length: 6\r\n") + good), ErrAnswer},
		"a negative length":               {say(head("Content-Length: -1\r\n") + good), ErrAnswer},
		"chunks":                          {say(head("Transfer-Encoding: chunked\r\n") + strconv.FormatInt(int64(len(good)), 16) + "\r\n" + good + "\r\n0\r\n\r\n"), ErrAnswer},
		"chunks with a trailer":           {say(head("Transfer-Encoding: chunked\r\nTrailer: X\r\n") + "0\r\nX: " + marker + "\r\n\r\n"), ErrAnswer},
		"a compressed body":               {say(head("Content-Encoding: gzip\r\nContent-Length: 4\r\n") + "\x1f\x8b\x08\x00"), ErrAnswer},
		"a redirect":                      {say("HTTP/1.1 307 Temporary Redirect\r\nLocation: https://" + marker + ".example/\r\nContent-Length: 0\r\n\r\n"), ErrAnswer},
		"continue":                        {say("HTTP/1.1 100 Continue\r\n\r\n" + withLength(good)), ErrAnswer},
		"an error with its own text":      {say("HTTP/1.1 418 " + marker + "\r\nContent-Length: 10\r\n\r\n" + marker), ErrAnswer},
		"a status that is text":           {say("HTTP/1.1 " + marker + "\r\n\r\n"), ErrAnswer},
		"another protocol":                {say(marker + "\r\n\r\n"), ErrAnswer},
		"HTTP/2":                          {say("\x00\x00\x00\x04\x00\x00\x00\x00\x00" + marker), ErrAnswer},
		"a header that is broken":         {say(head(marker+"\r\n") + good), ErrAnswer},
		"text":                            {say(withLength(marker)), ErrAnswer},
		"nothing in the body":             {say(withLength("")), ErrAnswer},
		"two reports":                     {say(withLength(good + good)), ErrAnswer},
		"a field with text":               {say(withLength(strings.Replace(good, `{`, `{"`+marker+`":"`+marker+`",`, 1))), ErrAnswer},
		"a status that means nothing":     {say("HTTP/1.1 206 OK\r\nContent-Length: " + strconv.Itoa(len(good)) + "\r\n\r\n" + good), ErrAnswer},
		"another version":                 {say(withLength(`{"version":2,"` + marker + `":1}`)), ErrVersion},
		"it does not know the question":   {say("HTTP/1.1 404 Not Found\r\nContent-Length: 0\r\n\r\n"), ErrVersion},
		"it cannot":                       {say("HTTP/1.1 500 " + marker + "\r\nContent-Length: 0\r\n\r\n"), ErrUnable},
		"a hundred headers, and a report": {say(head(strings.Repeat("X-"+marker+": 1\r\n", 100)+"Content-Length: "+strconv.Itoa(len(good))+"\r\n") + good), nil},
		"a report, and then more":         {func(conn net.Conn) { say(withLength(good))(conn); forever(conn, marker, 0) }, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			address := listen(t, func(raw net.Conn) {
				_ = raw.SetDeadline(time.Now().Add(20 * time.Second))
				conn := tls.Server(raw, &tls.Config{Certificates: []tls.Certificate{k.entrance.tls()}, ClientAuth: tls.RequireAnyClientCert})
				question := make([]byte, len(requestBytes(pathReport, nil)))
				if _, err := io.ReadFull(conn, question); err != nil {
					return // on a busy machine a short call may have ended already
				}
				c.answer(conn)
			})
			client := dialEntrance(t, k, address)
			if c.want == ErrTimeout {
				client.timeout = time.Second
			}
			checkCall(t, client, c.want)
		})
	}
}

// checkCall asks once and holds the call to its promises: the right error, in
// time, with no text from the other side.
func checkCall(t *testing.T, client *EntranceClient, want error) {
	t.Helper()
	start := time.Now()
	r, err := client.Report(t.Context())
	if took := time.Since(start); took > client.timeout+8*time.Second {
		t.Errorf("it took %s", took)
	}
	if want == nil {
		if err != nil || r != testReport {
			t.Errorf("got %+v, %v", r, err)
		}
		return
	}
	if !errors.Is(err, want) || r != (Report{}) {
		t.Fatalf("got %+v, %v\nwant %v", r, err, want)
	}
	var call *CallError
	if !errors.As(err, &call) || err.Error() != "the visitors' entrance "+want.Error() {
		t.Errorf("the error is not one of the fixed ones: %v", err)
	}
	if strings.Contains(err.Error(), marker) {
		t.Errorf("the error repeats the answer: %v", err)
	}
}

// What comes before any answer: no TLS, a handshake that never ends, too much
// of it.
func TestSomethingThatIsNoEntrance(t *testing.T) {
	k := newKeys(t)
	long := k.entrance.tls()
	for len(long.Certificate) < 200 { // about 70 KiB
		long.Certificate = append(long.Certificate, long.Certificate[0])
	}
	for name, c := range map[string]struct {
		serve func(net.Conn)
		want  error
	}{
		"it takes the connection and is silent": {func(conn net.Conn) { _, _ = io.Copy(io.Discard, conn) }, ErrTimeout},
		"it reads nothing":                      {func(net.Conn) { time.Sleep(2 * time.Second) }, ErrTimeout},
		"it closes at once":                     {func(net.Conn) {}, ErrNoAnswer},
		"it speaks plain HTTP":                  {func(conn net.Conn) { _, _ = conn.Write([]byte(withLength(marker))); _, _ = io.Copy(io.Discard, conn) }, ErrAnswer},
		"it speaks only TLS 1.2": {func(conn net.Conn) {
			_ = tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{k.entrance.tls()}, MaxVersion: tls.VersionTLS12}).Handshake()
			_, _ = io.Copy(io.Discard, conn)
		}, ErrAnswer},
		"its certificates have no end": {func(conn net.Conn) {
			_ = tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{long}, ClientAuth: tls.RequireAnyClientCert}).Handshake()
			_, _ = io.Copy(io.Discard, conn)
		}, ErrAnswer},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			client := dialEntrance(t, k, listen(t, c.serve))
			if c.want == ErrTimeout {
				client.timeout = time.Second
			}
			checkCall(t, client, c.want)
		})
	}
}

func TestNothingAtTheAddress(t *testing.T) {
	k := newKeys(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := ln.Addr().(*net.TCPAddr).AddrPort()
	_ = ln.Close()
	checkCall(t, dialEntrance(t, k, address), ErrUnreachable)

	if err := connecting(&net.OpError{Op: "dial", Err: os.ErrDeadlineExceeded}, ErrTimeout); err != ErrTimeout {
		t.Errorf("no answer to a new connection: got %v", err)
	}
	if err := connecting(&net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}, ErrTimeout); err != ErrUnreachable {
		t.Errorf("a refused connection: got %v", err)
	}

	if _, err := NewEntranceClient(netip.AddrPort{}, k.technocore, k.entrance.Certificate()); err == nil {
		t.Error("a client without an address")
	}
	if _, err := NewMeterClient(netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), 0), k.technocore, k.meter.Certificate()); err == nil {
		t.Error("a client without a port")
	}
}

// A kernel that shuts down does not wait for the entrance, and one that has
// less time than a call may take does not say that it waited 5 seconds.
func TestTheCallerCanGiveUp(t *testing.T) {
	k := newKeys(t)
	client := dialEntrance(t, k, listen(t, func(conn net.Conn) { _, _ = io.Copy(io.Discard, conn) }))
	client.timeout = time.Minute
	stopped, cancel := context.WithCancel(t.Context())
	time.AfterFunc(100*time.Millisecond, cancel)
	short, cancelShort := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancelShort()
	for name, ctx := range map[string]context.Context{"it stops": stopped, "its own time is over": short} {
		_, err := client.Report(ctx)
		if !errors.Is(err, ErrGaveUp) || !errors.Is(err, context.Canceled) || errors.Is(err, ErrTimeout) {
			t.Errorf("%s: got %v", name, err)
		}
	}

	// The dialer's own timer may ring before the context says that it is over.
	for name, c := range map[string]struct {
		callers time.Duration // 0: none
		want    error
	}{"no time of its own": {0, ErrTimeout}, "more time": {time.Hour, ErrTimeout}, "less time": {time.Second, ErrGaveUp}} {
		ctx := t.Context()
		if c.callers > 0 {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, c.callers)
			defer cancel()
		}
		limited, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		if got := tooLate(ctx, limited); got != c.want {
			t.Errorf("%s: got %v, want %v", name, got, c.want)
		}
	}
}

// The one test with the real five seconds: the constructors set them, and a
// drip on a real connection does not extend them. The entrance's half too.
func TestTheRealDeadline(t *testing.T) {
	t.Parallel()
	k := newKeys(t)
	client := dialEntrance(t, k, listen(t, func(conn net.Conn) { _, _ = io.Copy(io.Discard, conn) }))
	srv, err := NewMeterServer(k.meter, k.technocore.Certificate(), fixedMeter{})
	if err != nil {
		t.Fatal(err)
	}
	if client.timeout != Timeout || srv.timeout != Timeout || Timeout != 5*time.Second {
		t.Fatalf("client %s, server %s", client.timeout, srv.timeout)
	}
	start := time.Now()
	checkCall(t, client, ErrTimeout)
	if took := time.Since(start); took < Timeout-time.Second {
		t.Errorf("it gave up after %s", took)
	}
}

// An entrance that says yes and reports something else.
func TestAGrantThatTheAnswerContradicts(t *testing.T) {
	k := newKeys(t)
	g := testGrant // number 8, 200 bytes
	for name, c := range map[string]struct {
		change func(*Report)
		grant  func(*Grant)
		ok     bool
	}{
		"as asked":                            {func(*Report) {}, func(*Grant) {}, true},
		"a newer one already":                 {func(r *Report) { r.GrantNumber, r.Allowed = 9, 300 }, func(*Grant) {}, true},
		"a newer one that allows less":        {func(r *Report) { r.GrantNumber, r.Allowed = 9, 100 }, func(*Grant) {}, true},
		"more was taken before it came":       {func(r *Report) { r.Taken, r.Allowed = 300, 300 }, func(*Grant) {}, true},
		"another start":                       {func(r *Report) { r.Boot[0]++ }, func(*Grant) {}, false},
		"an older number":                     {func(r *Report) { r.GrantNumber = 7 }, func(*Grant) {}, false},
		"less than was allowed":               {func(r *Report) { r.Allowed = 199 }, func(*Grant) {}, false},
		"closed, and the allowance on record": {func(r *Report) { r.Allowed = 199 }, func(g *Grant) { g.State = Closed }, true},
	} {
		t.Run(name, func(t *testing.T) {
			r, sent := testReport, g
			r.GrantNumber, r.Allowed = g.Number, g.Allowed
			c.change(&r)
			c.grant(&sent)
			raw, err := EncodeReport(r)
			if err != nil {
				t.Fatal(err)
			}
			address := listen(t, func(conn net.Conn) {
				secure := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{k.entrance.tls()}, ClientAuth: tls.RequireAnyClientCert})
				body, _ := EncodeGrant(sent)
				_, _ = io.ReadFull(secure, make([]byte, len(requestBytes(pathGrant, body))))
				_, _ = secure.Write(answerBytes(200, raw))
			})
			got, err := dialEntrance(t, k, address).Grant(t.Context(), sent)
			switch {
			case c.ok && (err != nil || got != r):
				t.Errorf("got %+v, %v", got, err)
			case !c.ok && !errors.Is(err, ErrAnswer):
				t.Errorf("got %v", err)
			}
		})
	}
}

// The length is judged before memory is taken for it.
func TestReadBody(t *testing.T) {
	for length, ok := range map[int64]bool{0: true, 3: true, 4: false, -1: false, MaxMessage + 1: false, 1 << 40: false} {
		raw, err := readBody(strings.NewReader("abc"), length)
		if ok != (err == nil) || int64(len(raw)) > max(length, 0) {
			t.Errorf("length %d: got %q, %v", length, raw, err)
		}
		if length > MaxMessage && !errors.Is(err, errBody) {
			t.Errorf("length %d was tried: %v", length, err)
		}
	}
}

// The bound that holds before the other side has proved anything.
func TestCapped(t *testing.T) {
	left, right := net.Pipe()
	defer func() { _ = left.Close(); _ = right.Close() }()
	go func() {
		for {
			if _, err := right.Write(make([]byte, 1000)); err != nil {
				return
			}
		}
	}()
	c := &capped{Conn: left, left: maxWire}
	n, err := io.Copy(io.Discard, c)
	if n != maxWire || !errors.Is(err, errTooMuch) {
		t.Errorf("read %d bytes, %v", n, err)
	}
}

// Calls that ended badly must leave nothing running in the kernel, which makes
// thousands of them a day.
func TestNoCallLeavesAGoroutineBehind(t *testing.T) {
	k := newKeys(t)
	client := dialEntrance(t, k, listen(t, func(conn net.Conn) {
		_, _ = io.Copy(io.Discard, conn)
	}))
	client.timeout = 20 * time.Millisecond
	before := runtime.NumGoroutine()
	for range 50 {
		if _, err := client.Report(t.Context()); !errors.Is(err, ErrTimeout) {
			t.Fatal(err)
		}
	}
	for range 100 {
		if runtime.NumGoroutine() <= before+3 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Errorf("%d goroutines before, %d after", before, runtime.NumGoroutine())
}
