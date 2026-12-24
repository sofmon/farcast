package fatline_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"os"
	"testing"
	"time"

	"github.com/sofmon/farcast/fatline"
	"github.com/sofmon/farcast/fatline/identity"
	fcrypto "github.com/sofmon/farcast/fatline/internal/crypto"
	"github.com/sofmon/farcast/fatline/tunnel"
)

// patience is how long a test waits for something that should happen well
// before it. never is a limit no test reaches, so what a test sees cut was cut
// by the limit it is about.
const (
	patience = 10 * time.Second
	never    = time.Hour
)

// limitedTunnel starts a tunnel with the given limits and one echoing stream
// route, "echo", and returns its address and CA.
func limitedTunnel(t *testing.T, header, idle time.Duration, waiting int) (addr string, ca *fcrypto.CA) {
	t.Helper()
	ca, err := fcrypto.NewCA("inst")
	if err != nil {
		t.Fatal(err)
	}
	addr = freeAddr(t)
	srv, err := fatline.New(fatline.Config{
		TunnelListen: addr,
		Instance:     "inst",
		ServerCert:   serverCert(t, ca, "127.0.0.1"),
		ClientCA:     ca.CertPool(),
		StreamRoutes: []fatline.StreamRoute{{Name: "echo", Addr: startEchoPlain(t)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	fatline.SetTunnelLimits(srv, header, idle, waiting)
	go func() { _ = srv.Serve(t.Context()) }()
	waitDial(t, addr)
	return addr, ca
}

func dialRaw(t *testing.T, addr string) net.Conn {
	t.Helper()
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// waitCut reads c until the server ends it, and fails if it does not.
func waitCut(t *testing.T, what string, c net.Conn) {
	t.Helper()
	_ = c.SetReadDeadline(time.Now().Add(patience))
	if _, err := io.Copy(io.Discard, c); errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("%s: the server still held the connection after %s", what, patience)
	}
}

// open reports whether the server still holds c: a read that ends only at its
// own deadline.
func open(c net.Conn) bool {
	_ = c.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
	_, err := c.Read(make([]byte, 1))
	return errors.Is(err, os.ErrDeadlineExceeded)
}

// clientHello is the first flight a TLS client writes.
func clientHello(t *testing.T) []byte {
	t.Helper()
	near, far := net.Pipe()
	defer func() { _ = far.Close() }()
	go func() { _ = tls.Client(near, &tls.Config{ServerName: "x", MinVersion: tls.VersionTLS13}).Handshake() }()
	buf := make([]byte, 16<<10)
	n, err := far.Read(buf)
	if err != nil {
		t.Fatal(err)
	}
	return buf[:n]
}

// A stranger with no certificate cannot hold a connection past the header
// limit: not by saying nothing, not by saying it slowly, and not by starting a
// handshake it cannot finish.
func TestTunnelCutsAnUnfinishedHandshake(t *testing.T) {
	const limit = 500 * time.Millisecond
	addr, _ := limitedTunnel(t, limit, never, 64)
	hello := clientHello(t)

	for name, behave := range map[string]func(c net.Conn){
		"a silent client": func(net.Conn) {},
		"a hello a byte at a time": func(c net.Conn) {
			// Every byte is well inside the limit; the whole is far past it.
			for i := range hello {
				if _, err := c.Write(hello[i : i+1]); err != nil {
					return
				}
				time.Sleep(limit / 20)
			}
		},
		"no answer to the certificate request": func(c net.Conn) { _, _ = c.Write(hello) },
	} {
		t.Run(name, func(t *testing.T) {
			start := time.Now()
			c := dialRaw(t, addr)
			go behave(c)
			waitCut(t, name, c)
			if held := time.Since(start); held < limit {
				t.Errorf("cut after %s, before the %s limit: something else cut it", held, limit)
			}
		})
	}
}

// operatorTLS is an operator's authenticated connection, with nothing sent on
// it yet.
func operatorTLS(t *testing.T, ca *fcrypto.CA, addr, proto string) *tls.Conn {
	t.Helper()
	cfg := fcrypto.ClientTLSConfig(clientCert(t, ca, identity.OperatorURI("inst")), ca.CertPool(), "127.0.0.1")
	cfg.NextProtos = []string{proto}
	c := tls.Client(dialRaw(t, addr), cfg)
	if err := c.HandshakeContext(t.Context()); err != nil {
		t.Fatalf("handshake: %v", err)
	}
	return c
}

// The request limits hold after authentication too, over both protocols.
func TestTunnelCutsUnfinishedHeadersAndIdleConnections(t *testing.T) {
	const limit = 500 * time.Millisecond

	t.Run("HTTP/1 headers that never end", func(t *testing.T) {
		addr, ca := limitedTunnel(t, limit, never, 64)
		c := operatorTLS(t, ca, addr, "http/1.1")
		_, _ = io.WriteString(c, "GET "+fatline.StatusPath+" HTTP/1.1\r\nHost: x\r\n")
		waitCut(t, "unfinished HTTP/1 headers", c)
	})
	t.Run("HTTP/2 headers that never end", func(t *testing.T) {
		addr, ca := limitedTunnel(t, never, limit, 64)
		c := operatorTLS(t, ca, addr, "h2")
		_, _ = io.WriteString(c, "PRI * HTTP/2.0\r\n\r\nSM\r\n\r\n")
		_, _ = c.Write([]byte{0, 0, 0, 4, 0, 0, 0, 0, 0})       // SETTINGS, empty
		_, _ = c.Write([]byte{0, 0, 1, 1, 0, 0, 0, 0, 1, 0x82}) // HEADERS on stream 1, no END_HEADERS
		waitCut(t, "unfinished HTTP/2 headers", c)
	})
	t.Run("an idle HTTP/1 connection", func(t *testing.T) {
		addr, ca := limitedTunnel(t, never, limit, 64)
		c := operatorTLS(t, ca, addr, "http/1.1")
		_, _ = io.WriteString(c, "GET "+fatline.StatusPath+" HTTP/1.1\r\nHost: x\r\n\r\n")
		resp, err := http.ReadResponse(bufio.NewReader(c), nil)
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("status: %v %v", resp, err)
		}
		waitCut(t, "an idle HTTP/1 connection", c)
	})
	t.Run("an idle tunnel, which its client reopens", func(t *testing.T) {
		addr, ca := limitedTunnel(t, never, limit, 64)
		conn := operatorConn(t, ca, addr)
		if !reused(t, conn) {
			t.Fatal("a second request did not reuse the tunnel; this test would prove nothing")
		}
		time.Sleep(3 * limit)
		if reused(t, conn) {
			t.Errorf("the tunnel was still open %s after its last request, with an idle limit of %s", 3*limit, limit)
		}
	})
}

// reused asks conn for its status and reports whether the request went over a
// connection that was already open.
func reused(t *testing.T, conn *tunnel.Conn) (was bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), patience)
	defer cancel()
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(i httptrace.GotConnInfo) { was = i.Reused }})
	if _, err := conn.Status(ctx); err != nil {
		t.Fatalf("status: %v", err)
	}
	return was
}

// The client lets an idle connection go before the server does, so a request
// is never started on a connection the server is closing.
func TestTunnelIdleLimitOutlastsTheClients(t *testing.T) {
	_, idle, _ := fatline.DefaultTunnelLimits()
	addr, ca := limitedTunnel(t, never, never, 64)
	client := operatorConn(t, ca, addr).HTTPClient().Transport.(*http.Transport).IdleConnTimeout
	if client <= 0 || idle < client+10*time.Second {
		t.Errorf("the server drops an idle tunnel after %s and its client after %s; the server must be the later by a margin", idle, client)
	}
}

// Connections that have not authenticated are capped, and at the cap the
// oldest makes way: strangers holding every place do not keep the operator out,
// and nothing they do touches a connection that has authenticated.
func TestTunnelCapsUnauthenticatedConnections(t *testing.T) {
	const places = 4
	addr, ca := limitedTunnel(t, never, never, places)

	strangers := func(n int) []net.Conn {
		cs := make([]net.Conn, n)
		for i := range cs {
			cs[i] = dialRaw(t, addr)
		}
		return cs
	}
	held := strangers(places + 6)
	for _, c := range held[:6] {
		waitCut(t, "a stranger past the cap", c)
	}
	for i, c := range held[6:] {
		if !open(c) {
			t.Fatalf("newest stranger %d of %d was cut; the cap holds fewer than %d", i+1, places, places)
		}
	}

	// Every place is a stranger's, and the operator still gets in.
	conn := operatorConn(t, ca, addr)
	stream := dialEcho(t, conn)
	echo(t, stream, "before the flood")
	waitCut(t, "the stranger that made way for the operator", held[6])

	flood := strangers(5 * places)
	waitCut(t, "the flood's first stranger", flood[0])
	echo(t, stream, "after the flood")
	if !reused(t, conn) {
		t.Error("the operator's connection was cut by strangers connecting")
	}
}

func dialEcho(t *testing.T, conn *tunnel.Conn) net.Conn {
	t.Helper()
	c, err := conn.DialStream(t.Context(), "echo", -1)
	if err != nil {
		t.Fatalf("open the stream: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func echo(t *testing.T, c net.Conn, msg string) {
	t.Helper()
	got := make([]byte, len(msg))
	done := make(chan error, 1)
	go func() {
		if _, err := io.WriteString(c, msg); err != nil {
			done <- err
			return
		}
		_, err := io.ReadFull(c, got)
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil || !bytes.Equal(got, []byte(msg)) {
			t.Fatalf("the stream echoed %q, %v; want %q", got, err, msg)
		}
	case <-time.After(patience):
		t.Fatalf("the stream did not echo %q within %s", msg, patience)
	}
}

// A relay is one stream that lives as long as what it carries, so no limit may
// reach it: neither a transfer that runs past every one of them, nor a session
// that stays quiet past every one of them.
func TestAnOpenStreamOutlivesEveryTunnelLimit(t *testing.T) {
	const limit = 500 * time.Millisecond
	addr, ca := limitedTunnel(t, limit, limit, 2)
	conn := operatorConn(t, ca, addr)
	stream := dialEcho(t, conn)

	// A long transfer: bytes all the way across five limits.
	chunk := string(bytes.Repeat([]byte("x"), 32<<10))
	for start := time.Now(); time.Since(start) < 5*limit; time.Sleep(limit / 20) {
		echo(t, stream, chunk)
	}
	// A quiet session: nothing at all across five limits, while strangers
	// fill the cap several times over.
	for range 5 {
		dialRaw(t, addr)
		time.Sleep(limit)
	}
	echo(t, stream, "still here")
	if !reused(t, conn) {
		t.Error("the connection under the stream was replaced")
	}
}
