package proxy

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sofmon/farcast/fatline/event"
	"github.com/sofmon/farcast/fatline/identity"
	"github.com/sofmon/farcast/fatline/internal/allowlist"
	fcrypto "github.com/sofmon/farcast/fatline/internal/crypto"
	"github.com/sofmon/farcast/manifest/parser"
)

// callWorld is a FatLine with a policy of who may call whom, and applications
// that listen where the policy says.
type callWorld struct {
	t      *testing.T
	ca     *fcrypto.CA
	calls  *Calls
	events *capture
	addr   string // FatLine's

	mu       sync.Mutex
	declared map[[2]App]bool
	listens  map[string]string // the policy's address → the real one
	dialled  []string
}

var (
	shopWeb = App{"shop", "web"}
	shopAPI = App{"shop", "api"}
	blogAPI = App{"blog", "api"}
)

// callTestLimits are generous but for what a test shortens.
var callTestLimits = CallLimits{
	PerCaller: 8, Total: 12, Reach: 5 * time.Second, FirstRecord: 5 * time.Second, Idle: 30 * time.Second,
}

func serviceOf(a App) string { return a.Name + "." + a.Namespace + ".svc.cluster.local.:8080" }

// newCallWorld starts FatLine for shop/web, shop/api and blog/api, of which
// shop/web may call shop/api.
func newCallWorld(t *testing.T, limits CallLimits) *callWorld {
	t.Helper()
	ca, err := fcrypto.NewCA("inst")
	if err != nil {
		t.Fatal(err)
	}
	c := &callWorld{t: t, ca: ca, events: &capture{}, listens: map[string]string{}, declared: map[[2]App]bool{{shopWeb, shopAPI}: true}}
	c.calls = NewCalls(limits, func(caller, callee App) (string, bool, bool) {
		c.mu.Lock()
		defer c.mu.Unlock()
		return serviceOf(callee), callee == shopWeb || callee == shopAPI || callee == blogAPI, c.declared[[2]App{caller, callee}]
	})
	p := New(Options{
		// The name is also declared as an external host. It must not matter.
		Allowlist:  allowlist.New([]parser.External{{Host: "api.shop.app.farcast"}, {Host: "nobody.shop.app.farcast"}, {Host: "app.farcast"}}),
		Events:     c.events,
		EnforceSNI: true,
		Calls:      c.calls,
		Identify: func(credential string) (Caller, bool) {
			namespace, app, ok := strings.Cut(credential, "/")
			return Caller{Tenant: credential, Namespace: namespace, App: app}, ok
		},
		Resolve: func(_ context.Context, name string) ([]netip.Addr, error) {
			t.Errorf("FatLine looked %q up", name)
			return nil, errors.New("no")
		},
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			c.mu.Lock()
			c.dialled = append(c.dialled, addr)
			real, ok := c.listens[addr]
			c.mu.Unlock()
			if !ok {
				return nil, errors.New("nobody there")
			}
			if real == "" { // takes for ever
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return (&net.Dialer{}).DialContext(ctx, network, real)
		},
	})
	srv := httptest.NewServer(p)
	t.Cleanup(srv.Close)
	c.addr = srv.Listener.Addr().String()
	return c
}

func (c *callWorld) declare(caller, callee App, yes bool) {
	c.mu.Lock()
	c.declared[[2]App{caller, callee}] = yes
	c.mu.Unlock()
}

// leaf is an application's one leaf.
func (c *callWorld) leaf(a App) tls.Certificate {
	c.t.Helper()
	l, err := c.ca.IssuePeer(identity.AppURI("inst", a.Namespace, a.Name), identity.AppServerName(a.Namespace, a.Name))
	if err != nil {
		c.t.Fatal(err)
	}
	cert, err := l.TLSCertificate()
	if err != nil {
		c.t.Fatal(err)
	}
	return cert
}

// listen puts something on a's address. Every connection goes to serve.
func (c *callWorld) listen(a App, serve func(net.Conn)) {
	c.t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		c.t.Fatal(err)
	}
	c.t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go serve(conn)
		}
	}()
	c.mu.Lock()
	c.listens[serviceOf(a)] = ln.Addr().String()
	c.mu.Unlock()
}

// serveHTTP puts a TLS server that asks for a caller's leaf on a's address.
func (c *callWorld) serveHTTP(a App, h http.Handler) {
	c.t.Helper()
	srv := httptest.NewUnstartedServer(h)
	srv.EnableHTTP2 = true
	srv.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{c.leaf(a)}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: c.ca.CertPool()}
	srv.StartTLS()
	c.t.Cleanup(srv.Close)
	c.mu.Lock()
	c.listens[serviceOf(a)] = srv.Listener.Addr().String()
	c.mu.Unlock()
}

// client is what an application uses to call: its proxy, its leaf, and the
// instance's CA alone.
func (c *callWorld) client(a App) *http.Client {
	c.t.Helper()
	tr := &http.Transport{
		Proxy:             http.ProxyURL(&url.URL{Scheme: "http", Host: c.addr, User: url.UserPassword(a.Name, a.Namespace+"/"+a.Name)}),
		TLSClientConfig:   &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: c.ca.CertPool(), Certificates: []tls.Certificate{c.leaf(a)}},
		ForceAttemptHTTP2: true,
	}
	c.t.Cleanup(tr.CloseIdleConnections)
	return &http.Client{Transport: tr, Timeout: 20 * time.Second}
}

// ask sends a CONNECT as a, with more right behind it, and returns the
// connection and the answer.
func (c *callWorld) ask(a App, name string, more []byte) (*net.TCPConn, *http.Response, *bufio.Reader) {
	c.t.Helper()
	conn, err := net.Dial("tcp", c.addr)
	if err != nil {
		c.t.Fatal(err)
	}
	c.t.Cleanup(func() { _ = conn.Close() })
	auth := base64.StdEncoding.EncodeToString([]byte(a.Name + ":" + a.Namespace + "/" + a.Name))
	if _, err := conn.Write(append(fmt.Appendf(nil, "CONNECT %s:443 HTTP/1.1\r\nHost: %s:443\r\nProxy-Authorization: Basic %s\r\n\r\n", name, name, auth), more...)); err != nil {
		c.t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(20 * time.Second))
	br := bufio.NewReader(conn)
	res, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		c.t.Fatalf("CONNECT %s: %v", name, err)
	}
	return conn.(*net.TCPConn), res, br
}

// open is ask for a call that is to be allowed.
func (c *callWorld) open(a App, name string) *net.TCPConn {
	c.t.Helper()
	conn, res, _ := c.ask(a, name, nil)
	if res.StatusCode != http.StatusOK {
		c.t.Fatalf("CONNECT %s = %s, want 200", name, res.Status)
	}
	return conn
}

// wait returns the events once there are n, and fails if there are more.
func (c *callWorld) wait(n int) []event.Event {
	c.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); len(c.events.all()) < n && time.Now().Before(deadline); {
		time.Sleep(2 * time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond) // for one too many
	all := c.events.all()
	if len(all) != n {
		c.t.Fatalf("%d events, want %d: %+v", len(all), n, all)
	}
	return all
}

// ended checks that one call was allowed and ended so, and named both its ends.
func (c *callWorld) ended(kind event.Kind, reason string) event.Event {
	c.t.Helper()
	all := c.wait(2)
	for _, e := range all {
		if e.Tenant != "shop" || e.App != "web" || e.CalleeTenant != "shop" || e.CalleeApp != "api" || e.Host != "api.shop.app.farcast" || e.Port != "443" || e.Proto != event.ProtoCall {
			c.t.Errorf("the event does not say who called whom: %+v", e)
		}
	}
	if all[0].Kind != event.Allow || all[0].Reason != "" || all[1].Kind != kind || all[1].Reason != reason {
		c.t.Errorf("events %s(%s), %s(%s); want allow, %s(%s)", all[0].Kind, all[0].Reason, all[1].Kind, all[1].Reason, kind, reason)
	}
	if got := c.calls.Open(); got != 0 {
		c.t.Errorf("%d calls are still open", got)
	}
	return all[1]
}

// The whole way, with the SDK's own ingredients: a proxy with a credential, one
// leaf on each side, and the instance's CA. The callee learns who calls from
// the leaf, and FatLine dials the address in the policy.
func TestACallReachesTheOtherApplication(t *testing.T) {
	c := newCallWorld(t, callTestLimits)
	c.serveHTTP(shopAPI, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_, _ = fmt.Fprintf(w, "%s sent %d bytes over %s", r.TLS.PeerCertificates[0].URIs[0], len(body), r.Proto)
	}))
	client := c.client(shopWeb)
	for range 3 { // on one connection
		res, err := client.Post("https://api.shop.app.farcast/orders", "text/plain", strings.NewReader(strings.Repeat("x", 100_000)))
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		_ = res.Body.Close()
		if want := "farcast://inst/app/shop/web sent 100000 bytes over HTTP/2.0"; string(body) != want {
			t.Errorf("the callee answered %q, want %q", body, want)
		}
	}
	if got := c.calls.Open(); got != 1 {
		t.Errorf("%d calls open, want the one connection", got)
	}
	client.CloseIdleConnections()
	end := c.ended(event.Close, "")
	if end.BytesUp < 300_000 || end.BytesDown < 100 || end.DialMillis == 0 || end.DurationMillis == 0 || end.SNI != "api.shop.app.farcast" {
		t.Errorf("the end says %+v", end)
	}
	if !slices.Equal(c.dialled, []string{"api.shop.svc.cluster.local.:8080"}) {
		t.Errorf("FatLine dialled %q", c.dialled)
	}
}

// A caller is told the same, byte for byte, whether the application is not its
// to call or does not exist. The event tells the operator which it was, and
// keeps no more than a bound of a text the caller chose.
func TestARefusedCall(t *testing.T) {
	long := strings.Repeat("a", 60) + "." + strings.Repeat("b", 60) + ".app.farcast"
	answer := ""
	for _, tc := range []struct {
		what   string
		caller App
		name   string
		reason string
		callee App
		host   string
	}{
		{"no declaration", shopAPI, "web.shop.app.farcast", event.ReasonCallNotDeclared, shopWeb, "web.shop.app.farcast"},
		{"the other way round", shopAPI, "api.shop.app.farcast", event.ReasonCallNotDeclared, shopAPI, "api.shop.app.farcast"},
		{"the same name in another deployment", shopWeb, "api.blog.app.farcast", event.ReasonCallNotDeclared, blogAPI, "api.blog.app.farcast"},
		{"nobody", shopWeb, "nobody.shop.app.farcast", event.ReasonUnknownCallee, App{}, "nobody.shop.app.farcast"},
		{"no namespace", shopWeb, "api.app.farcast", event.ReasonUnknownCallee, App{}, "api.app.farcast"},
		{"one label more", shopWeb, "x.api.shop.app.farcast", event.ReasonUnknownCallee, App{}, "x.api.shop.app.farcast"},
		{"the suffix alone", shopWeb, "app.farcast", event.ReasonUnknownCallee, App{}, "app.farcast"},
		{"a long name", shopWeb, long, event.ReasonUnknownCallee, App{}, long[:64] + "...(cut)"},
	} {
		t.Run(tc.what, func(t *testing.T) {
			c := newCallWorld(t, callTestLimits)
			c.serveHTTP(shopAPI, http.NotFoundHandler())
			_, res, _ := c.ask(tc.caller, tc.name, nil)
			res.Header.Del("Date")
			got, err := httpResponse(res)
			if err != nil {
				t.Fatal(err)
			}
			if answer == "" {
				answer = got
			}
			if got != answer || res.StatusCode != http.StatusForbidden || !strings.Contains(got, callRefused) {
				t.Errorf("answered\n%s\nwant 403, and what the others got\n%s", got, answer)
			}
			e := c.wait(1)[0]
			if e.Kind != event.Deny || e.Reason != tc.reason || (App{e.CalleeTenant, e.CalleeApp}) != tc.callee || e.Host != tc.host || e.Proto != event.ProtoCall || (App{e.Tenant, e.App}) != tc.caller {
				t.Errorf("event %+v; want deny(%s) for %v at %q", e, tc.reason, tc.callee, tc.host)
			}
			if len(c.dialled) != 0 || c.calls.Open() != 0 {
				t.Errorf("dialled %v, %d open", c.dialled, c.calls.Open())
			}
		})
	}
}

func httpResponse(res *http.Response) (string, error) {
	body, err := io.ReadAll(res.Body)
	head := &bytes.Buffer{}
	_ = res.Header.Write(head)
	return res.Status + "\n" + head.String() + "\n" + string(body), err
}

// A name is one name however it is written, and a caller nobody knows is
// refused before its name is looked at.
func TestCallNamesAndStrangers(t *testing.T) {
	c := newCallWorld(t, callTestLimits)
	c.serveHTTP(shopAPI, http.NotFoundHandler())
	_ = c.open(shopWeb, "API.Shop.App.FarCast.").Close()
	c.ended(event.Close, event.ReasonNotBegun)

	c = newCallWorld(t, callTestLimits)
	conn, err := net.Dial("tcp", c.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	_, _ = io.WriteString(conn, "CONNECT api.shop.app.farcast:443 HTTP/1.1\r\nHost: api.shop.app.farcast:443\r\n\r\n")
	res, err := http.ReadResponse(bufio.NewReader(conn), &http.Request{Method: http.MethodConnect})
	if err != nil || res.StatusCode != http.StatusProxyAuthRequired {
		t.Errorf("a caller without a credential: %v, %v; want 407", res, err)
	}
	if e := c.wait(1)[0]; e.Kind != event.Deny || e.Reason != event.ReasonUnknownApp {
		t.Errorf("event %+v", e)
	}
}

// The caller hears that a callee is not there before anything is opened.
func TestACalleeThatIsNotThere(t *testing.T) {
	limits := callTestLimits
	limits.Reach = 100 * time.Millisecond
	for what, listens := range map[string]map[string]string{
		"nobody listens":   {},
		"nobody answers":   {serviceOf(shopAPI): ""},
		"the port is shut": {serviceOf(shopAPI): shutPort(t)},
	} {
		t.Run(what, func(t *testing.T) {
			c := newCallWorld(t, limits)
			c.listens = listens
			_, res, _ := c.ask(shopWeb, "api.shop.app.farcast", nil)
			body, _ := io.ReadAll(res.Body)
			if res.StatusCode != http.StatusBadGateway || string(body) != callNoAnswer+"\n" {
				t.Errorf("answered %s %q, want 502", res.Status, body)
			}
			if end := c.ended(event.Fail, event.ReasonDialFailed); end.DialMillis == 0 {
				t.Error("the event does not say how long it took")
			}
		})
	}
}

func shutPort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().String()
}

// record collects what a callee is sent.
type record struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (r *record) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.b.Write(p)
}

func (r *record) len() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.b.Len()
}

// greeting returns the ClientHello a TLS client sends for name.
func greeting(t testing.TB, name string) []byte {
	t.Helper()
	a, b := net.Pipe()
	defer func() { _ = a.Close() }()
	go func() {
		_ = tls.Client(b, &tls.Config{ServerName: name, InsecureSkipVerify: name == ""}).Handshake()
	}()
	buf := make([]byte, 16<<10)
	n, err := io.ReadAtLeast(a, buf, 100)
	if err != nil {
		t.Fatal(err)
	}
	return buf[:n]
}

// A caller has to begin TLS for the name it asked for. If it does not, nothing
// it sent reaches the callee. What is an attack is a refusal and what is a
// client that went away is not.
func TestACallerThatDoesNotBeginAsItMust(t *testing.T) {
	limits := callTestLimits
	limits.FirstRecord = 300 * time.Millisecond
	hello := greeting(t, "api.shop.app.farcast")
	for _, tc := range []struct {
		what   string
		send   []byte
		hangUp bool
		kind   event.Kind
		reason string
		sni    string
	}{
		{"silence", nil, false, event.Close, event.ReasonNotBegun, ""},
		{"nothing, and gone", nil, true, event.Close, event.ReasonNotBegun, ""},
		{"half a greeting", hello[:len(hello)/2], false, event.Close, event.ReasonNotBegun, ""},
		{"half a greeting, and gone", hello[:len(hello)/2], true, event.Close, event.ReasonNotBegun, ""},
		{"plain HTTP", []byte("GET / HTTP/1.1\r\nHost: api\r\n\r\n"), false, event.Deny, event.ReasonCleartext, ""},
		{"a TLS record that is no greeting", []byte("\x16\x03\x01\x00\x05hello"), false, event.Deny, event.ReasonCleartext, ""},
		{"a greeting without end", bytes.Repeat([]byte("\x16\x03\x01\x00\x01\x01"), 4000), false, event.Deny, event.ReasonCleartext, ""},
		{"the wrong name", greeting(t, "web.shop.app.farcast"), false, event.Deny, event.ReasonSNIMismatch, "web.shop.app.farcast"},
		{"an external name", greeting(t, "api.stripe.com"), false, event.Deny, event.ReasonSNIMismatch, "api.stripe.com"},
		{"a very long name", greeting(t, strings.Repeat("a", 63)+".example"), false, event.Deny, event.ReasonSNIMismatch, strings.Repeat("a", 63) + "....(cut)"},
		{"no name", greeting(t, ""), false, event.Deny, event.ReasonSNIMismatch, ""},
	} {
		t.Run(tc.what, func(t *testing.T) {
			t.Parallel()
			c := newCallWorld(t, limits)
			got := &record{}
			c.listen(shopAPI, func(conn net.Conn) { _, _ = io.Copy(got, conn); _ = conn.Close() })
			conn := c.open(shopWeb, "api.shop.app.farcast")
			if _, err := conn.Write(tc.send); err != nil {
				t.Fatal(err)
			}
			if tc.hangUp {
				_ = conn.CloseWrite()
			}
			if rest, err := io.ReadAll(conn); len(rest) != 0 || errors.Is(err, os.ErrDeadlineExceeded) {
				t.Errorf("the caller was sent %q, %v; want nothing, and an end soon", rest, err)
			}
			if end := c.ended(tc.kind, tc.reason); end.SNI != tc.sni || end.DurationMillis == 0 {
				t.Errorf("the end says %+v, want the name %q", end, tc.sni)
			}
			if got.len() != 0 {
				t.Errorf("the callee was sent %d bytes", got.len())
			}
		})
	}
}

// A greeting may say that it is long and then come in crumbs, each in a TLS
// record of its own. FatLine reads one record's worth of it and stops.
func TestAGreetingIsReadUpToABound(t *testing.T) {
	crumb := func(b byte) []byte { return []byte{22, 3, 1, 0, 1, b} }
	var sent []byte
	for _, b := range []byte{1, 0, 0xf0, 0} { // a ClientHello of 61440 bytes
		sent = append(sent, crumb(b)...)
	}
	for range 60_000 {
		sent = append(sent, crumb(0)...)
	}
	a, b := net.Pipe()
	defer func() { _ = b.Close() }()
	go func() { _, _ = a.Write(sent); _ = a.Close() }()
	got := peekHello(b, 20*time.Second)
	if len(got.read) != maxHello || got.isTLS || got.unfinished || !bytes.HasPrefix(sent, got.read) {
		t.Errorf("read %d bytes, isTLS %t, unfinished %t; want %d bytes and neither", len(got.read), got.isTLS, got.unfinished, maxHello)
	}
}

// A proxy that was given no table of calls carries none.
func TestAProxyThatKnowsNoCallsRefusesThem(t *testing.T) {
	events := &capture{}
	srv := httptest.NewServer(New(Options{Identify: anyCaller, Allowlist: allowlist.New(nil), Events: events}))
	defer srv.Close()
	c := &callWorld{t: t, addr: srv.Listener.Addr().String(), events: events}
	if _, res, _ := c.ask(shopWeb, "api.shop.app.farcast", nil); res.StatusCode != http.StatusForbidden {
		t.Errorf("answered %s, want 403", res.Status)
	}
	if e := c.wait(1)[0]; e.Kind != event.Deny || e.Reason != event.ReasonUnknownCallee {
		t.Errorf("event %+v", e)
	}
}

// What a callee answers in cleartext gets no further than FatLine.
func TestACalleeThatDoesNotSpeakTLS(t *testing.T) {
	limits := callTestLimits
	limits.FirstRecord = 300 * time.Millisecond
	reply := func(b string, hold bool) func(net.Conn) {
		return func(conn net.Conn) {
			_, _ = conn.Read(make([]byte, 16<<10))
			_, _ = io.WriteString(conn, b)
			if hold { // until FatLine has had enough
				_, _ = io.Copy(io.Discard, conn)
			}
			_ = conn.(*net.TCPConn).CloseWrite()
		}
	}
	const alert = "\x15\x03\x03\x00\x02\x02\x28"
	for _, tc := range []struct {
		what   string
		serve  func(net.Conn)
		kind   event.Kind
		reason string
		sees   string
	}{
		{"plain HTTP", reply("HTTP/1.1 400 Bad Request\r\n\r\nsecret", false), event.Fail, event.ReasonCalleeNotTLS, ""},
		{"three letters", reply("hey", true), event.Fail, event.ReasonCalleeNotTLS, ""},
		{"an old TLS record", reply("\x16\x02\x00\x00\x02hi", false), event.Fail, event.ReasonCalleeNotTLS, ""},
		{"application data", reply("\x17\x03\x03\x00\x02hi", false), event.Fail, event.ReasonCalleeNotTLS, ""},
		{"silence", reply("", true), event.Fail, event.ReasonCalleeSilent, ""},
		{"an end at once", reply("", false), event.Fail, event.ReasonCalleeSilent, ""},
		{"half a record's head", reply("\x16\x03", false), event.Fail, event.ReasonCalleeSilent, ""},
		{"a TLS alert", reply(alert, false), event.Close, "", alert},
	} {
		t.Run(tc.what, func(t *testing.T) {
			t.Parallel()
			c := newCallWorld(t, limits)
			c.listen(shopAPI, tc.serve)
			conn := c.open(shopWeb, "api.shop.app.farcast")
			if _, err := conn.Write(greeting(t, "api.shop.app.farcast")); err != nil {
				t.Fatal(err)
			}
			got, err := io.ReadAll(conn)
			_ = conn.Close()
			if string(got) != tc.sees || errors.Is(err, os.ErrDeadlineExceeded) {
				t.Errorf("the caller was sent %q, %v; want %q, and an end soon", got, err, tc.sees)
			}
			if end := c.ended(tc.kind, tc.reason); end.BytesDown != int64(len(tc.sees)) {
				t.Errorf("the end counts %d bytes down", end.BytesDown)
			}
		})
	}
}

// echoCallee answers a greeting with a record's head, and then whatever comes.
func echoCallee(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	if _, err := conn.Read(make([]byte, 16<<10)); err != nil {
		return
	}
	_, _ = io.WriteString(conn, answerHead)
	_, _ = io.Copy(conn, conn)
}

const answerHead = "\x16\x03\x03\x00\x00"

// begun opens a call to an echoCallee and takes it past the greetings.
func (c *callWorld) begun(a App, name string) *net.TCPConn {
	c.t.Helper()
	conn := c.open(a, name)
	if _, err := conn.Write(greeting(c.t, name)); err != nil {
		c.t.Fatal(err)
	}
	head := make([]byte, len(answerHead))
	if _, err := io.ReadFull(conn, head); err != nil || string(head) != answerHead {
		c.t.Fatalf("the callee's first bytes: %q, %v", head, err)
	}
	return conn
}

func echoes(t *testing.T, conn net.Conn, text string) {
	t.Helper()
	if _, err := io.WriteString(conn, text); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, len(text))
	if _, err := io.ReadFull(conn, got); err != nil || string(got) != text {
		t.Fatalf("got %q back, %v; want %q", got, err, text)
	}
}

// A client may send its greeting together with the CONNECT. The server has read
// it already when the connection is taken over, and it is not lost.
func TestBytesSentTooEarlyAreNotLost(t *testing.T) {
	c := newCallWorld(t, callTestLimits)
	c.listen(shopAPI, echoCallee)
	conn, res, br := c.ask(shopWeb, "api.shop.app.farcast", greeting(t, "api.shop.app.farcast"))
	if res.StatusCode != http.StatusOK {
		t.Fatal(res.Status)
	}
	head := make([]byte, len(answerHead))
	if _, err := io.ReadFull(br, head); err != nil || string(head) != answerHead {
		t.Fatalf("the callee's first bytes: %q, %v", head, err)
	}
	_ = conn.CloseWrite()
	_, _ = io.Copy(io.Discard, br)
	c.ended(event.Close, "")
}

// Each side can end its half and still hear the other out.
func TestACallEndsOneHalfAtATime(t *testing.T) {
	c := newCallWorld(t, callTestLimits)
	c.listen(shopAPI, func(conn net.Conn) {
		defer func() { _ = conn.Close() }()
		_, _ = conn.Read(make([]byte, 16<<10))
		_, _ = io.WriteString(conn, answerHead)
		n, _ := io.Copy(io.Discard, conn) // to the caller's end
		_, _ = fmt.Fprintf(conn, "%d", n)
	})
	hello := greeting(t, "api.shop.app.farcast")
	conn := c.open(shopWeb, "api.shop.app.farcast")
	_, _ = conn.Write(hello)
	if _, err := io.ReadFull(conn, make([]byte, len(answerHead))); err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(conn, strings.Repeat("x", 50_000))
	_ = conn.CloseWrite()
	if got, err := io.ReadAll(conn); string(got) != "50000" || err != nil {
		t.Errorf("the callee's last word is %q, %v", got, err)
	}
	// Every byte counts, the greetings too.
	if end := c.ended(event.Close, ""); end.BytesUp != int64(len(hello)+50_000) || end.BytesDown != int64(len(answerHead)+5) {
		t.Errorf("the end counts %d up and %d down; want %d and %d", end.BytesUp, end.BytesDown, len(hello)+50_000, len(answerHead)+5)
	}
}

// Nothing in either direction for the limit closes a call. A byte in one
// direction keeps both, for far longer than the limit.
func TestASilentCallIsClosed(t *testing.T) {
	limits := callTestLimits
	limits.Idle = 250 * time.Millisecond
	c := newCallWorld(t, limits)
	c.listen(shopAPI, func(conn net.Conn) { // talks, and never listens
		defer func() { _ = conn.Close() }()
		_, _ = conn.Read(make([]byte, 16<<10))
		_, _ = io.WriteString(conn, answerHead)
		for range 20 {
			time.Sleep(limits.Idle / 5)
			_, _ = io.WriteString(conn, "x")
		}
		time.Sleep(10 * time.Second)
	})
	conn := c.begun(shopWeb, "api.shop.app.farcast")
	start := time.Now()
	got, _ := io.ReadAll(conn)
	if len(got) != 20 || time.Since(start) < 4*limits.Idle {
		t.Errorf("the call gave %d bytes in %v; want 20, in at least %v", len(got), time.Since(start), 4*limits.Idle)
	}
	c.ended(event.Close, event.ReasonIdle)
}

// The caps: one caller's, and everybody's. A call that ends makes room.
func TestCallCaps(t *testing.T) {
	limits := callTestLimits
	limits.PerCaller, limits.Total = 2, 3
	c := newCallWorld(t, limits)
	c.declare(shopAPI, shopWeb, true)
	c.listen(shopAPI, echoCallee)
	c.listen(shopWeb, echoCallee)
	full := func(a App, name string) {
		t.Helper()
		before := len(c.events.all())
		_, res, _ := c.ask(a, name, nil)
		body, _ := io.ReadAll(res.Body)
		if res.StatusCode != http.StatusServiceUnavailable || string(body) != callNoRoom+"\n" {
			t.Errorf("%v: %s %q, want 503", a, res.Status, body)
		}
		all := c.wait(before + 2)[before:]
		if all[0].Kind != event.Allow || all[1].Kind != event.Fail || all[1].Reason != event.ReasonCapacity {
			t.Errorf("events %+v; want allow and fail(capacity)", all)
		}
	}
	first := c.begun(shopWeb, "api.shop.app.farcast")
	second := c.begun(shopWeb, "api.shop.app.farcast")
	full(shopWeb, "api.shop.app.farcast")
	third := c.begun(shopAPI, "web.shop.app.farcast") // the other caller has its own
	full(shopAPI, "web.shop.app.farcast")             // and one is all there is left
	echoes(t, first, "still here")
	echoes(t, third, "still here")
	_ = second.Close()
	for deadline := time.Now().Add(10 * time.Second); c.calls.Open() != 2 && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
	}
	fourth := c.begun(shopAPI, "web.shop.app.farcast")
	echoes(t, fourth, "room again")
}

// A new policy closes the calls it does not allow and leaves the others.
func TestAPolicyEndsTheCallsItDoesNotAllow(t *testing.T) {
	c := newCallWorld(t, callTestLimits)
	c.declare(shopAPI, shopWeb, true)
	c.listen(shopAPI, echoCallee)
	c.listen(shopWeb, echoCallee)
	gone := c.begun(shopWeb, "api.shop.app.farcast")
	stays := c.begun(shopAPI, "web.shop.app.farcast")
	c.calls.Recheck()
	echoes(t, gone, "a new policy that says the same ends nothing")
	c.declare(shopWeb, shopAPI, false)
	echoes(t, gone, "nothing happens before the check")
	c.calls.Recheck()
	if rest, err := io.ReadAll(gone); len(rest) != 0 || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("the closed call gave %q, %v; want an end", rest, err)
	}
	echoes(t, stays, "still here")
	all := c.wait(3)
	if e := all[2]; e.Kind != event.Close || e.Reason != event.ReasonPolicyChanged || e.CalleeApp != "api" || e.BytesUp == 0 {
		t.Errorf("the end says %+v; want close(policy_changed) with its bytes", e)
	}
	if _, res, _ := c.ask(shopWeb, "api.shop.app.farcast", nil); res.StatusCode != http.StatusForbidden {
		t.Errorf("the next call: %s, want 403", res.Status)
	}
}

// The policy may change while FatLine is still reaching the callee.
func TestAPolicyChangeWhileTheCalleeIsReached(t *testing.T) {
	limits := callTestLimits
	limits.Reach = time.Hour // so it is the policy that ends the wait
	c := newCallWorld(t, limits)
	c.listens[serviceOf(shopAPI)] = "" // never answers
	go func() {
		for c.calls.Open() == 0 {
			time.Sleep(time.Millisecond)
		}
		c.declare(shopWeb, shopAPI, false)
		c.calls.Recheck()
	}()
	if _, res, _ := c.ask(shopWeb, "api.shop.app.farcast", nil); res.StatusCode != http.StatusForbidden {
		t.Errorf("answered %s, want 403", res.Status)
	}
	c.ended(event.Close, event.ReasonPolicyChanged)
}

// The policy changes at the worst moment: a call has been found allowed, and is
// not in the table yet. The check that follows the change must not miss it.
func TestNoCallSlipsPastAPolicyChange(t *testing.T) {
	var c *Calls
	var changed bool
	checked := make(chan struct{})
	c = NewCalls(CallLimits{PerCaller: 2, Total: 2}, func(App, App) (string, bool, bool) {
		if changed {
			return "", true, false
		}
		changed = true
		go func() { c.Recheck(); close(checked) }()
		select {
		case <-checked: // it ran right through the decision
		case <-time.After(100 * time.Millisecond):
		}
		return "", true, true
	})
	k, reason := c.take(shopWeb, shopAPI)
	if k == nil {
		t.Fatal(reason)
	}
	<-checked
	if k.ctx.Err() == nil {
		t.Error("a call that the new policy does not allow stays open")
	}
	c.release(k)
	c.release(k) // counts once
	if got := c.callers[shopWeb].open; c.Open() != 0 || got != 0 {
		t.Errorf("%d calls open, %d of them the caller's; want none", c.Open(), got)
	}
	c.Recheck()
	if len(c.callers) != 0 {
		t.Errorf("a caller without calls is still remembered after a check: %v", c.callers)
	}
}

// The same with many calls at once, for the race detector: whatever the order,
// none is left open that the last policy does not allow.
func TestCallsAndPolicyChangesAtOnce(t *testing.T) {
	var allowed atomic.Bool
	c := NewCalls(CallLimits{PerCaller: 1 << 20, Total: 1 << 20}, func(App, App) (string, bool, bool) { return "", true, allowed.Load() })
	for range 200 {
		allowed.Store(true)
		var wg sync.WaitGroup
		held, some := make(chan *call, 64), make(chan struct{}, 64)
		wg.Go(func() { <-some; allowed.Store(false); c.Recheck() })
		for range 8 {
			wg.Go(func() {
				for range 8 {
					if k, _ := c.take(shopWeb, shopAPI); k != nil {
						held <- k
						some <- struct{}{}
					}
				}
			})
		}
		wg.Wait()
		close(held)
		for k := range held {
			if k.ctx.Err() == nil {
				t.Fatal("a call the policy does not allow is still open")
			}
			c.release(k)
		}
	}
	if c.Open() != 0 {
		t.Errorf("%d calls open at the end", c.Open())
	}
}

// All of one caller's calls share its speed, in both directions, and another
// caller's do not count against it.
func TestTheSpeedOfOneCaller(t *testing.T) {
	const rate = 2 << 20
	limits := callTestLimits
	limits.BytesPerSecond = rate
	c := newCallWorld(t, limits)
	c.declare(shopAPI, shopWeb, true)
	c.listen(shopAPI, echoCallee)
	c.listen(shopWeb, echoCallee)

	const calls, each = 4, 256 << 10 // echoed: 2 MiB in all, one second's worth
	move := func(a App, name string, calls int) time.Duration {
		conns := make([]net.Conn, calls)
		for i := range conns {
			conns[i] = c.begun(a, name)
		}
		start := time.Now()
		var wg sync.WaitGroup
		for _, conn := range conns {
			wg.Go(func() { _, _ = conn.Write(make([]byte, each)) })
			wg.Go(func() {
				if n, err := io.CopyN(io.Discard, conn, each); err != nil {
					t.Errorf("%d bytes back, %v", n, err)
				}
			})
		}
		wg.Wait()
		return time.Since(start)
	}
	var busy, other time.Duration
	var wg sync.WaitGroup
	wg.Go(func() { busy = move(shopWeb, "api.shop.app.farcast", calls) })
	wg.Go(func() { other = move(shopAPI, "web.shop.app.farcast", 1) })
	wg.Wait()
	if want := time.Second - 2*paceBurst; busy < want {
		t.Errorf("%d calls moved %d bytes in %v, faster than %d a second", calls, 2*calls*each, busy, rate)
	}
	if other > busy {
		t.Errorf("the other caller's quarter took %v, longer than the busy one's %v", other, busy)
	}
}

func TestPace(t *testing.T) {
	p := &pace{rate: 1000}
	if d := p.hold(100); d > 0 {
		t.Errorf("a tenth of a second's worth after a pause is held for %v", d)
	}
	if d := p.hold(500); d < 400*time.Millisecond || d > 500*time.Millisecond {
		t.Errorf("half a second's worth more is held for %v", d)
	}
	if d := p.hold(500); d < 900*time.Millisecond || d > time.Second {
		t.Errorf("and half a second's worth more for %v", d)
	}
	if d := (&pace{}).hold(1 << 30); d != 0 {
		t.Errorf("without a rate, %v", d)
	}
}

// The contract with callers, from the file a client's tests read too.
func TestCallFixtures(t *testing.T) {
	raw, err := os.ReadFile("../../docs/call-fixtures.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Names []struct {
			Name, Namespace, App string
			None                 bool
		}
		Answers []struct {
			When, Body string
			Status     int
		}
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	for _, n := range doc.Names {
		namespace, app, ok := identity.AppFromServerName(n.Name)
		if ok == n.None || namespace != n.Namespace || app != n.App || !identity.IsAppName(n.Name) {
			t.Errorf("%s: %q, %q, %t; want %+v", n.Name, namespace, app, ok, n)
		}
	}
	for _, a := range doc.Answers {
		c := newCallWorld(t, callTestLimits)
		c.listen(shopAPI, echoCallee)
		caller, name := shopWeb, "api.shop.app.farcast"
		switch a.When {
		case "the call is open":
		case "the caller does not declare the call":
			caller = shopAPI
		case "no application has the name":
			name = "nobody.shop.app.farcast"
		case "the caller presents no credential that FatLine knows":
			res := strangerAsks(t, c.addr, name)
			body, _ := io.ReadAll(res.Body)
			if res.StatusCode != a.Status || string(body) != a.Body {
				t.Errorf("%s: %d %q", a.When, res.StatusCode, body)
			}
			continue
		case "the called application cannot be reached":
			c.mu.Lock()
			c.listens = nil
			c.mu.Unlock()
		case "too many calls are open":
			c.calls.limits.PerCaller = 0
		default:
			t.Errorf("no test for %q", a.When)
			continue
		}
		conn, res, _ := c.ask(caller, name, nil)
		var body []byte
		if res.StatusCode != http.StatusOK {
			body, _ = io.ReadAll(res.Body)
		}
		if res.StatusCode != a.Status || string(body) != a.Body {
			t.Errorf("%s: %d %q; want %d %q", a.When, res.StatusCode, body, a.Status, a.Body)
		}
		_ = conn.Close()
	}
}

func strangerAsks(t *testing.T, addr, name string) *http.Response {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	_, _ = fmt.Fprintf(conn, "CONNECT %s:443 HTTP/1.1\r\nHost: %s:443\r\n\r\n", name, name)
	res, err := http.ReadResponse(bufio.NewReader(conn), &http.Request{Method: http.MethodConnect})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// As many calls as a replica carries, all open and quiet, fit well inside the
// container's 128 MiB. The two ends live in this process too, as bare sockets.
func TestTheMemoryOfOpenCalls(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector's own memory would be measured")
	}
	const calls, atMost = 256, 20 << 20
	limits := callTestLimits
	limits.PerCaller, limits.Total = calls, calls
	c := newCallWorld(t, limits)
	var ends []net.Conn
	var mu sync.Mutex
	c.listen(shopAPI, func(conn net.Conn) {
		buf := make([]byte, 4<<10)
		_, _ = conn.Read(buf)
		_, _ = io.WriteString(conn, answerHead)
		mu.Lock()
		ends = append(ends, conn)
		mu.Unlock()
	})
	hello := greeting(t, "api.shop.app.farcast")
	held := func() int64 {
		runtime.GC()
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return int64(m.HeapInuse + m.StackInuse)
	}
	before := held()
	for range calls {
		conn := c.open(shopWeb, "api.shop.app.farcast")
		_, _ = conn.Write(hello)
		if _, err := io.ReadFull(conn, make([]byte, len(answerHead))); err != nil {
			t.Fatal(err)
		}
	}
	got := held() - before
	t.Logf("%d open calls hold %d KiB, %d KiB each", calls, got>>10, got>>10/calls)
	if c.calls.Open() != calls || got > atMost {
		t.Errorf("%d calls open, holding %d bytes; want %d in at most %d", c.calls.Open(), got, calls, atMost)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, conn := range ends {
		_ = conn.Close()
	}
}

// FuzzFirstRecords gives FatLine arbitrary first bytes from both sides. It must
// not fail, and it must pass on what a callee said only if that begins as TLS,
// and what a caller said only unchanged.
func FuzzFirstRecords(f *testing.F) {
	hello := greeting(f, "api.shop.app.farcast")
	f.Add(hello, []byte(answerHead))
	f.Add([]byte("GET / HTTP/1.1\r\n\r\n"), []byte("HTTP/1.1 200 OK\r\n\r\n"))
	f.Add(hello[:7], []byte{0x15})
	f.Add([]byte{}, []byte{})
	f.Add([]byte("\x16\x03\x01\x40\x00\x01"), []byte("\x16\x02\x00\x00\x00"))
	f.Fuzz(func(t *testing.T, fromCaller, fromCallee []byte) {
		a, b := net.Pipe()
		go func() { _, _ = a.Write(fromCaller); _ = a.Close() }()
		got := peekHello(b, time.Second)
		_ = b.Close()
		if !bytes.HasPrefix(fromCaller, got.read) || len(got.read) > maxHello {
			t.Fatalf("%d bytes were read, and they are not how %d bytes begin", len(got.read), len(fromCaller))
		}
		if got.isTLS && (got.unfinished || fromCaller[0] != 22) || !got.isTLS && got.sni != "" {
			t.Fatalf("%+v", got)
		}
		callee := &canned{Reader: bytes.NewReader(fromCallee)}
		first, reason := begin(callee, fromCaller)
		if !bytes.Equal(callee.got, fromCaller) {
			t.Fatal("the callee did not get the greeting as it was")
		}
		if (first == nil) == (reason == "") || first != nil && (!bytes.HasPrefix(fromCallee, first) || !beginsTLS(first)) {
			t.Fatalf("first %x, reason %q", first, reason)
		}
	})
}

type canned struct {
	io.Reader
	got []byte
}

func (c *canned) Write(p []byte) (int, error) {
	c.got = append(c.got, p...)
	return len(p), nil
}
