package fatline_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sofmon/farcast/fatline"
	"github.com/sofmon/farcast/fatline/event"
	fcrypto "github.com/sofmon/farcast/fatline/internal/crypto"
	"github.com/sofmon/farcast/fatline/policy"
	"github.com/sofmon/farcast/manifest/parser"
)

// recorded is an event sink a test can read.
type recorded struct {
	mu sync.Mutex
	ev []event.Event
}

func (r *recorded) Emit(e event.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ev = append(r.ev, e)
}

// saw waits until an event of this kind and reason has arrived.
func (r *recorded) saw(t *testing.T, kind event.Kind, reason string) {
	t.Helper()
	deadline := time.Now().Add(patience)
	for time.Now().Before(deadline) {
		r.mu.Lock()
		for _, e := range r.ev {
			if e.Kind == kind && e.Reason == reason {
				r.mu.Unlock()
				return
			}
		}
		r.mu.Unlock()
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("no %s %s event", kind, reason)
}

// boundary is a FatLine with both listeners, one application "web" that may
// reach echo.example, and an echo server standing in for that host.
type boundary struct {
	egress, tunnel string
	ca             *fcrypto.CA
	credential     string
	events         *recorded
	log            *lockedLog
}

type lockedLog struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func startBoundary(t *testing.T, header, idle time.Duration, waiting int, serviceAddr string) *boundary {
	t.Helper()
	ca, err := fcrypto.NewCA("inst")
	if err != nil {
		t.Fatal(err)
	}
	b := &boundary{egress: freeAddr(t), tunnel: freeAddr(t), ca: ca, events: &recorded{}, log: &lockedLog{}}
	if b.credential, err = policy.NewCredential(); err != nil {
		t.Fatal(err)
	}
	echoAddr := startEchoPlain(t)
	srv, err := fatline.New(fatline.Config{
		EgressListen: b.egress,
		TunnelListen: b.tunnel,
		Instance:     "inst",
		ServerCert:   serverCert(t, ca, "127.0.0.1"),
		ClientCA:     ca.CertPool(),
		StreamRoutes: []fatline.StreamRoute{{Name: "echo", Addr: echoAddr}},
		Policy: &policy.Document{Version: policy.Version, Apps: []policy.App{{
			Name: "web", Namespace: "demo", CredentialSHA256: policy.HashCredential(b.credential),
			External: []parser.External{{Host: "echo.example", Reason: "the test's own"}},
		}}},
		Events:      b.events,
		ServiceAddr: serviceAddr,
		Logger:      slog.New(slog.NewTextHandler(b.log, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	fatline.SetEgressLimits(srv, header, idle, waiting)
	fatline.SetEgressWorld(srv,
		func(context.Context, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("93.184.215.14")}, nil
		},
		func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, echoAddr)
		})
	go func() { _ = srv.Serve(t.Context()) }()
	waitDial(t, b.egress)
	waitDial(t, b.tunnel)
	return b
}

// connect asks for a tunnel to host on a new connection and returns the answer.
func (b *boundary) connect(t *testing.T, host string) (net.Conn, *http.Response) {
	t.Helper()
	c := dialRaw(t, b.egress)
	auth := base64.StdEncoding.EncodeToString([]byte("web:" + b.credential))
	if _, err := fmt.Fprintf(c, "CONNECT %s:443 HTTP/1.1\r\nHost: %s:443\r\nProxy-Authorization: Basic %s\r\n\r\n", host, host, auth); err != nil {
		t.Fatal(err)
	}
	_ = c.SetReadDeadline(time.Now().Add(patience))
	res, err := http.ReadResponse(bufio.NewReader(c), &http.Request{Method: http.MethodConnect})
	if err != nil {
		t.Fatalf("CONNECT %s: %v", host, err)
	}
	_ = c.SetReadDeadline(time.Time{})
	return c, res
}

// open asks for a connection the policy allows, and starts it as TLS would.
func (b *boundary) open(t *testing.T) net.Conn {
	t.Helper()
	c, res := b.connect(t, "echo.example")
	if res.StatusCode != http.StatusOK {
		t.Fatalf("CONNECT = %s, want 200", res.Status)
	}
	// FatLine looks at the first record; one that is no TLS passes as it came.
	echo(t, c, "hello, not a TLS record")
	return c
}

// A Pod cannot hold a connection by saying nothing or saying it slowly, nor
// keep one that was refused.
func TestEgressCutsUnfinishedRequestsAndIdleConnections(t *testing.T) {
	const limit = 500 * time.Millisecond
	b := startBoundary(t, limit, limit, 64, "")

	for name, behave := range map[string]func(c net.Conn){
		"a silent client": func(net.Conn) {},
		"half a request":  func(c net.Conn) { _, _ = c.Write([]byte("CONNECT echo.example:443 HTTP/1.1\r\nHost:")) },
		"a request a byte at a time": func(c net.Conn) {
			for _, by := range []byte("CONNECT echo.example:443 HTTP/1.1\r\n" + strings.Repeat("X-Slow: 1\r\n", 20)) {
				if _, err := c.Write([]byte{by}); err != nil {
					return
				}
				time.Sleep(limit / 20)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			start := time.Now()
			c := dialRaw(t, b.egress)
			go behave(c)
			waitCut(t, name, c)
			if held := time.Since(start); held < limit {
				t.Errorf("cut after %s, before the %s limit: something else cut it", held, limit)
			}
		})
	}
	t.Run("a refused client that stays", func(t *testing.T) {
		t.Parallel()
		// Plain HTTP: after a refused CONNECT Go closes the connection itself.
		c := dialRaw(t, b.egress)
		if _, err := c.Write([]byte("GET http://echo.example/ HTTP/1.1\r\nHost: echo.example\r\n\r\n")); err != nil {
			t.Fatal(err)
		}
		r := bufio.NewReader(c)
		res, err := http.ReadResponse(r, nil)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, res.Body)
		if res.StatusCode != http.StatusForbidden || res.Close {
			t.Fatalf("GET = %s, closes = %v; want 403 on a connection that stays", res.Status, res.Close)
		}
		waitCut(t, "a refused client that stays", c)
	})
	t.Run("a connection that is let through stays", func(t *testing.T) {
		t.Parallel()
		c := b.open(t)
		time.Sleep(4 * limit)
		echo(t, c, "still here")
	})
}

// A request's headers are bounded well below Go's own megabyte.
func TestEgressRefusesLargeHeaders(t *testing.T) {
	b := startBoundary(t, never, never, 64, "")
	c := dialRaw(t, b.egress)
	go func() {
		_, _ = c.Write([]byte("CONNECT echo.example:443 HTTP/1.1\r\nHost: echo.example:443\r\nX-Large: " + strings.Repeat("a", 64<<10) + "\r\n\r\n"))
	}()
	_ = c.SetReadDeadline(time.Now().Add(patience))
	res, err := http.ReadResponse(bufio.NewReader(c), nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusRequestHeaderFieldsTooLarge {
		t.Errorf("status = %s, want 431", res.Status)
	}
}

// One application that fills the egress listener takes nothing from anybody
// else: not from a connection that was let through, not from the next request,
// and not from the operator's tunnel, which shares the process.
func TestAFullEgressListenerKeepsNobodyOut(t *testing.T) {
	const places = 4
	b := startBoundary(t, never, never, places, "")
	conn := operatorConn(t, b.ca, b.tunnel)
	stream := dialEcho(t, conn)
	through := b.open(t)

	silent := func(n int) []net.Conn {
		cs := make([]net.Conn, n)
		for i := range cs {
			cs[i] = dialRaw(t, b.egress)
		}
		return cs
	}
	held := silent(places + 6)
	for _, c := range held[:6] {
		waitCut(t, "a silent connection past the cap", c)
	}
	for i, c := range held[6:] {
		if !open(c) {
			t.Fatalf("newest connection %d of %d was cut; the cap holds fewer than %d", i+1, places, places)
		}
	}

	echo(t, through, "a connection let through before the flood")
	next := b.open(t)
	flood := silent(5 * places)
	waitCut(t, "the flood's first connection", flood[0])
	echo(t, through, "after the flood")
	echo(t, next, "after the flood")

	echo(t, stream, "the operator's open stream")
	operatorConn(t, b.ca, b.tunnel) // and one that is opened now

	if got := b.log.String(); !strings.Contains(got, "too many egress connections have not been let through") {
		t.Errorf("the cuts were not reported:\n%s", got)
	}
}

// FatLine compares its list of internal ranges with the cluster it runs in. If
// the cluster's Services lie outside it, no external host is let out, the log
// says why, and the tunnel works.
func TestAClusterTheListDoesNotFit(t *testing.T) {
	for addr, fits := range map[string]bool{
		"":                       true, // not in a cluster
		"34.118.224.1":           true, // Google's range for Services
		"10.96.0.1":              true,
		"fd00::1":                true,
		"34.99.0.1":              false,
		"2600:1900:4000::1":      false,
		"kubernetes.example.com": false,
	} {
		t.Run(addr, func(t *testing.T) {
			b := startBoundary(t, never, never, 64, addr)
			_, res := b.connect(t, "echo.example")
			said := strings.Contains(b.log.String(), "refusing every external host")
			if fits {
				if res.StatusCode != http.StatusOK || said {
					t.Errorf("CONNECT = %s, log said it does not fit: %v", res.Status, said)
				}
				return
			}
			if res.StatusCode != http.StatusForbidden || !said {
				t.Errorf("CONNECT = %s, log said it does not fit: %v; want 403 and the reason", res.Status, said)
			}
			b.events.saw(t, event.Deny, event.ReasonInternalAddress)
			operatorConn(t, b.ca, b.tunnel)
		})
	}
}
