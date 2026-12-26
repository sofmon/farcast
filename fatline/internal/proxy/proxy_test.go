package proxy

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sofmon/farcast/fatline/event"
	"github.com/sofmon/farcast/fatline/internal/allowlist"
	fcrypto "github.com/sofmon/farcast/fatline/internal/crypto"
	"github.com/sofmon/farcast/manifest/parser"
)

type capture struct {
	mu sync.Mutex
	ev []event.Event
}

func (c *capture) Emit(e event.Event) {
	c.mu.Lock()
	c.ev = append(c.ev, e)
	c.mu.Unlock()
}

func (c *capture) all() []event.Event {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]event.Event(nil), c.ev...)
}

func (c *capture) kinds(k event.Kind) int {
	n := 0
	for _, e := range c.all() {
		if e.Kind == k {
			n++
		}
	}
	return n
}

// proxyClient wires an http.Client through a freshly served proxy. tlsCfg
// configures the inner (client→upstream) TLS leg.
func proxyClient(t *testing.T, p *Proxy, tlsCfg *tls.Config) *http.Client {
	t.Helper()
	ps := httptest.NewServer(p)
	t.Cleanup(ps.Close)
	pu, err := url.Parse(ps.URL)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(pu), TLSClientConfig: tlsCfg}}
}

// proxyClientWithCredential is proxyClient with the credential in the proxy
// URL's userinfo — which is how an application actually presents it, and the
// reason ADR 0013 decision 2 can claim applications need no change: the
// standard library turns userinfo into Proxy-Authorization on its own.
func proxyClientWithCredential(t *testing.T, p *Proxy, tlsCfg *tls.Config, credential string) *http.Client {
	t.Helper()
	ps := httptest.NewServer(p)
	t.Cleanup(ps.Close)
	pu, err := url.Parse(ps.URL)
	if err != nil {
		t.Fatal(err)
	}
	if credential != "" {
		pu.User = url.UserPassword("app", credential)
	}
	return &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(pu), TLSClientConfig: tlsCfg}}
}

// tlsUpstream starts a TLS server with a cert for host (signed by a fresh CA)
// that replies "ok", and returns its address plus the CA pool to trust it.
func tlsUpstream(t *testing.T, host string) (addr string, caPool *tls.Config) {
	t.Helper()
	ca, err := fcrypto.NewCA("upstream")
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := ca.IssueServer(host)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := leaf.TLSCertificate()
	if err != nil {
		t.Fatal(err)
	}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "ok")
	})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return ln.Addr().String(), &tls.Config{RootCAs: ca.CertPool(), MinVersion: tls.VersionTLS13}
}

// anyCaller identifies every request as one known application on the default
// tenant, which is what these tests were written against — they exercise the
// allowlist and the tunnel, not identity. The tests that exercise identity say
// so in their names.
func anyCaller(credential string) (Caller, bool) {
	return Caller{Tenant: "", Namespace: "ns", App: "app"}, true
}

// onTheInternet answers every lookup with one public address. What a test
// reaches there is its own dialer's to say.
func onTheInternet(context.Context, string) ([]netip.Addr, error) {
	return []netip.Addr{netip.MustParseAddr("93.184.215.14")}, nil
}

// nowhere finds no host, so that no test asks a real resolver.
func nowhere(_ context.Context, name string) ([]netip.Addr, error) {
	return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

func TestConnectDenied(t *testing.T) {
	cp := &capture{}
	p := New(Options{Identify: anyCaller, Allowlist: allowlist.New([]parser.External{{Host: "allowed.test"}}), Events: cp, EnforceSNI: true})
	client := proxyClient(t, p, nil)

	if _, err := client.Get("https://denied.test:443/"); err == nil {
		t.Fatal("expected an error for a CONNECT to a non-allowlisted host")
	}
	ev := cp.all()
	if len(ev) != 1 || ev[0].Kind != event.Deny || ev[0].Reason != event.ReasonNotInAllowlist {
		t.Fatalf("expected exactly one deny(not_in_allowlist) event, got %+v", ev)
	}
}

func TestCleartextDenied(t *testing.T) {
	cp := &capture{}
	// Cleartext is denied even for an allowlisted host: confidentiality is part
	// of deny-by-default.
	p := New(Options{Identify: anyCaller, Allowlist: allowlist.New([]parser.External{{Host: "allowed.test"}}), Events: cp})
	client := proxyClient(t, p, nil)

	resp, err := client.Get("http://allowed.test/")
	if err != nil {
		t.Fatalf("unexpected transport error: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("status=%d, want 403", resp.StatusCode)
	}
	if ev := cp.all(); len(ev) != 1 || ev[0].Reason != event.ReasonCleartext {
		t.Fatalf("expected one deny(cleartext_not_allowed) event, got %+v", ev)
	}
}

func TestConnectAllowedTunnels(t *testing.T) {
	upAddr, clientTLS := tlsUpstream(t, "upstream.test")
	cp := &capture{}
	p := New(Options{
		Identify:   anyCaller,
		Allowlist:  allowlist.New([]parser.External{{Host: "upstream.test"}}),
		Events:     cp,
		EnforceSNI: true,
		Resolve:    onTheInternet,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", upAddr)
		},
	})
	client := proxyClient(t, p, clientTLS)

	resp, err := client.Get("https://upstream.test:443/")
	if err != nil {
		t.Fatalf("get through proxy: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "ok" {
		t.Fatalf("body=%q, want ok", body)
	}
	if cp.kinds(event.Allow) != 1 {
		t.Fatalf("expected one allow event, got %+v", cp.all())
	}
}

// A client may send its first bytes together with the CONNECT, and FatLine then
// has read them before it takes the connection over. They reach the host.
func TestEarlyBytesReachTheHost(t *testing.T) {
	here, there := net.Pipe()
	defer func() { _ = there.Close() }()
	srv := httptest.NewServer(New(Options{
		Identify: anyCaller, Allowlist: allowlist.New([]parser.External{{Host: "upstream.test"}}),
		Events: &capture{}, EnforceSNI: true, Resolve: onTheInternet,
		DialContext: func(context.Context, string, string) (net.Conn, error) { return here, nil },
	}))
	defer srv.Close()
	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	const early = "these bytes came with the request"
	if _, err := io.WriteString(conn, "CONNECT upstream.test:443 HTTP/1.1\r\nHost: upstream.test:443\r\n\r\n"+early); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, len(early))
	_ = there.SetReadDeadline(time.Now().Add(20 * time.Second))
	if _, err := io.ReadFull(there, got); err != nil || string(got) != early {
		t.Errorf("the host got %q, %v; want %q", got, err, early)
	}
}

func TestConnectSNIMismatch(t *testing.T) {
	upAddr, clientTLS := tlsUpstream(t, "upstream.test")
	// Force the inner TLS SNI to a different name than the CONNECT authority.
	clientTLS.ServerName = "evil.test"
	cp := &capture{}
	p := New(Options{
		Identify:   anyCaller,
		Allowlist:  allowlist.New([]parser.External{{Host: "upstream.test"}}),
		Events:     cp,
		EnforceSNI: true,
		Resolve:    onTheInternet,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", upAddr)
		},
	})
	client := proxyClient(t, p, clientTLS)

	if _, err := client.Get("https://upstream.test:443/"); err == nil {
		t.Fatal("expected the connection to be torn down on SNI mismatch")
	}
	mismatch := false
	for _, e := range cp.all() {
		if e.Kind == event.Deny && e.Reason == event.ReasonSNIMismatch {
			mismatch = true
		}
	}
	if !mismatch {
		t.Fatalf("expected a deny(sni_mismatch) event, got %+v", cp.all())
	}
}

// perApp is a two-application policy: each may reach its own host and nothing
// else. Credentials are the map keys.
func perApp() (*allowlist.List, IdentifyFunc) {
	list := allowlist.NewPerApp(map[string][]parser.External{
		"ns/alpha": {{Host: "alpha.test", Reason: "alpha's own"}},
		"ns/beta":  {{Host: "beta.test", Reason: "beta's own"}},
	})
	byCredential := map[string]Caller{
		"alpha-credential": {Tenant: "ns/alpha", Namespace: "ns", App: "alpha"},
		"beta-credential":  {Tenant: "ns/beta", Namespace: "ns", App: "beta"},
	}
	return list, func(c string) (Caller, bool) {
		caller, ok := byCredential[c]
		return caller, ok
	}
}

// The property PLAN 4.4 names: App A cannot use App B's external declarations.
func TestAnApplicationCannotUseAnothersDeclarations(t *testing.T) {
	list, identify := perApp()

	for name, tc := range map[string]struct {
		credential string
		host       string
		wantAllow  bool
	}{
		"alpha reaching its own host": {"alpha-credential", "alpha.test", true},
		"beta reaching its own host":  {"beta-credential", "beta.test", true},
		"alpha reaching beta's host":  {"alpha-credential", "beta.test", false},
		"beta reaching alpha's host":  {"beta-credential", "alpha.test", false},
		"an unknown caller":           {"nobody", "alpha.test", false},
		"no credential at all":        {"", "alpha.test", false},
	} {
		t.Run(name, func(t *testing.T) {
			cp := &capture{}
			p := New(Options{Allowlist: list, Identify: identify, Events: cp, Resolve: nowhere})
			client := proxyClientWithCredential(t, p, nil, tc.credential)

			_, err := client.Get("https://" + tc.host + ":443/")
			// Every case fails to complete — there is no upstream — so the
			// event is what says whether policy allowed it.
			_ = err
			ev := cp.all()
			if len(ev) == 0 {
				t.Fatal("no decision was emitted")
			}
			allowed := ev[0].Kind == event.Allow
			if allowed != tc.wantAllow {
				t.Fatalf("decision = %+v, want allowed=%v", ev[0], tc.wantAllow)
			}
		})
	}
}

// A denial has to say which application was denied, or an alert cannot act on
// it (ADR 0013 decision 7).
func TestEveryDecisionNamesTheApplication(t *testing.T) {
	list, identify := perApp()
	cp := &capture{}
	p := New(Options{Allowlist: list, Identify: identify, Events: cp, Resolve: nowhere})
	client := proxyClientWithCredential(t, p, nil, "alpha-credential")

	_, _ = client.Get("https://beta.test:443/")
	ev := cp.all()
	if len(ev) == 0 {
		t.Fatal("no decision was emitted")
	}
	if ev[0].App != "alpha" || ev[0].Tenant != "ns" {
		t.Errorf("decision = %+v, want it attributed to alpha in ns", ev[0])
	}
	if ev[0].Reason != event.ReasonNotInAllowlist {
		t.Errorf("reason = %q, want %q", ev[0].Reason, event.ReasonNotInAllowlist)
	}
}

// "I do not know who is asking" and "you may not reach that" are different
// problems with different fixes, so they are different reasons.
func TestAnUnidentifiedCallerIsItsOwnReason(t *testing.T) {
	list, identify := perApp()
	cp := &capture{}
	p := New(Options{Allowlist: list, Identify: identify, Events: cp, Resolve: nowhere})
	client := proxyClientWithCredential(t, p, nil, "not-a-credential")

	_, _ = client.Get("https://alpha.test:443/")
	ev := cp.all()
	if len(ev) == 0 || ev[0].Reason != event.ReasonUnknownApp {
		t.Fatalf("events = %+v, want a deny(unknown_app)", ev)
	}
}

// A proxy with no way to identify callers must deny everything rather than
// serve a policy it cannot attribute.
func TestAProxyWithNoIdentityDeniesEverything(t *testing.T) {
	cp := &capture{}
	p := New(Options{
		Allowlist: allowlist.NewPerApp(map[string][]parser.External{"ns/alpha": {{Host: "alpha.test"}}}),
		Events:    cp,
	})
	client := proxyClientWithCredential(t, p, nil, "alpha-credential")

	_, _ = client.Get("https://alpha.test:443/")
	ev := cp.all()
	if len(ev) == 0 || ev[0].Kind != event.Deny {
		t.Fatalf("events = %+v, want a denial", ev)
	}
	// And denied for the RIGHT reason. A proxy that cannot identify anyone is
	// misconfigured, which is a different problem from a host nobody declared
	// — and only one of them is fixed by editing a manifest.
	if ev[0].Reason != event.ReasonUnknownApp {
		t.Errorf("reason = %q, want %q", ev[0].Reason, event.ReasonUnknownApp)
	}
}

// There is no instance-wide allowlist to fall back on, and this is what proves
// it: a caller FatLine identifies but whose tenant it has no policy for must be
// denied rather than quietly checked against somebody else's list.
func TestAnIdentifiedCallerWithNoPolicyIsDenied(t *testing.T) {
	cp := &capture{}
	p := New(Options{
		Allowlist: allowlist.NewPerApp(map[string][]parser.External{
			"ns/alpha": {{Host: "alpha.test", Reason: "alpha's own"}},
		}),
		Identify: func(string) (Caller, bool) {
			return Caller{Tenant: "ns/ghost", Namespace: "ns", App: "ghost"}, true
		},
		Events: cp,
	})
	client := proxyClientWithCredential(t, p, nil, "whatever")

	_, _ = client.Get("https://alpha.test:443/")
	ev := cp.all()
	if len(ev) == 0 {
		t.Fatal("no decision was emitted")
	}
	if ev[0].Kind != event.Deny {
		t.Fatalf("decision = %+v; a tenant with no policy inherited one", ev[0])
	}
	if ev[0].App != "ghost" {
		t.Errorf("the denial does not name the caller: %+v", ev[0])
	}
}

// The credential must not appear anywhere FatLine reports.
func TestTheCredentialNeverReachesAnEvent(t *testing.T) {
	list, identify := perApp()
	cp := &capture{}
	p := New(Options{Allowlist: list, Identify: identify, Events: cp, Resolve: nowhere})
	client := proxyClientWithCredential(t, p, nil, "alpha-credential")

	_, _ = client.Get("https://beta.test:443/")
	for _, ev := range cp.all() {
		if strings.Contains(fmt.Sprintf("%+v", ev), "alpha-credential") {
			t.Fatalf("an event carries the credential: %+v", ev)
		}
	}
}

func TestCredentialFrom(t *testing.T) {
	basic := func(user, pass string) string {
		return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+pass))
	}
	for name, tc := range map[string]struct {
		header string
		want   string
	}{
		"a normal credential":     {basic("api", "secret"), "secret"},
		"an empty username":       {basic("", "secret"), "secret"},
		"a colon in the password": {basic("api", "a:b"), "a:b"},
		"no header":               {"", ""},
		"a scheme we do not do":   {"Bearer secret", ""},
		"not base64":              {"Basic !!!!", ""},
		"no colon inside":         {"Basic " + base64.StdEncoding.EncodeToString([]byte("nocolon")), ""},
	} {
		t.Run(name, func(t *testing.T) {
			r, _ := http.NewRequest(http.MethodConnect, "https://x.test:443", nil)
			if tc.header != "" {
				r.Header.Set("Proxy-Authorization", tc.header)
			}
			if got := credentialFrom(r); got != tc.want {
				t.Errorf("credentialFrom = %q, want %q", got, tc.want)
			}
		})
	}

	// Lower-case scheme names are legal on the wire.
	r, _ := http.NewRequest(http.MethodConnect, "https://x.test:443", nil)
	r.Header.Set("Proxy-Authorization", "basic "+base64.StdEncoding.EncodeToString([]byte("u:p")))
	if got := credentialFrom(r); got != "p" {
		t.Errorf("a lower-case scheme was rejected: %q", got)
	}
}

// FatLine said yes and the upstream did not answer. Before this event the
// dial failure was a bare return: an Allow with nothing after it, so
// "reached its declared host" and "never got there" were indistinguishable
// in the log and in the monitor.
func TestAnAllowedConnectionThatCannotBeReachedIsReported(t *testing.T) {
	cp := &capture{}
	p := New(Options{
		Identify:   anyCaller,
		Allowlist:  allowlist.New([]parser.External{{Host: "upstream.test"}}),
		Events:     cp,
		EnforceSNI: false,
		Resolve:    onTheInternet,
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			return nil, fmt.Errorf("connection refused")
		},
	})
	client := proxyClient(t, p, &tls.Config{InsecureSkipVerify: true}) //nolint:gosec // the upstream is never reached
	_, _ = client.Get("https://upstream.test:443/")

	if cp.kinds(event.Fail) != 1 {
		t.Fatalf("expected one fail event, got %+v", cp.all())
	}
	// Never a denial. The policy was satisfied; the network was not, and
	// reporting it as a violation would send an operator to edit a manifest
	// that is already correct.
	if n := cp.kinds(event.Deny); n != 0 {
		t.Errorf("an unreachable host produced %d deny events", n)
	}
	var fail event.Event
	for _, e := range cp.all() {
		if e.Kind == event.Fail {
			fail = e
		}
	}
	if fail.Reason != event.ReasonDialFailed {
		t.Errorf("reason is %q, want %q", fail.Reason, event.ReasonDialFailed)
	}
	if fail.Host != "upstream.test" || fail.App == "" {
		t.Errorf("the failure names host %q and app %q; both are how an operator finds it", fail.Host, fail.App)
	}
}

// The only latency the boundary can honestly report: how long it took to
// establish the connection, and how long it stayed open. Everything inside is
// ciphertext FatLine never opens.
func TestACloseCarriesTheConnectionTimings(t *testing.T) {
	upAddr, clientTLS := tlsUpstream(t, "upstream.test")
	cp := &capture{}
	p := New(Options{
		Identify:   anyCaller,
		Allowlist:  allowlist.New([]parser.External{{Host: "upstream.test"}}),
		Events:     cp,
		EnforceSNI: true,
		Resolve:    onTheInternet,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			time.Sleep(2 * time.Millisecond)
			return (&net.Dialer{}).DialContext(ctx, "tcp", upAddr)
		},
	})
	client := proxyClient(t, p, clientTLS)
	resp, err := client.Get("https://upstream.test:443/")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	client.CloseIdleConnections()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && cp.kinds(event.Close) == 0 {
		time.Sleep(5 * time.Millisecond)
	}
	var closed event.Event
	for _, e := range cp.all() {
		if e.Kind == event.Close {
			closed = e
		}
	}
	if closed.Kind != event.Close {
		t.Fatalf("no close event: %+v", cp.all())
	}
	if closed.DialMillis < 2 {
		t.Errorf("dial took %dms, want at least the 2ms the dialer slept", closed.DialMillis)
	}
	if closed.DurationMillis < 0 {
		t.Errorf("duration is %dms", closed.DurationMillis)
	}
	if closed.BytesUp == 0 || closed.BytesDown == 0 {
		t.Errorf("byte counts are %d up / %d down", closed.BytesUp, closed.BytesDown)
	}
}
