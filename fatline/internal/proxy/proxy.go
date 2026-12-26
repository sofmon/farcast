// Package proxy is FatLine's deny-by-default egress forward proxy: the
// userspace path an in-instance application's outbound traffic takes to reach
// the external hosts its ./farcast manifest declares, and nothing else.
//
// It is an http.Handler so it slots behind an ordinary http.Server (and the
// language-neutral Egress seam in the fatline package), and so a future Rust
// data plane (ADR 0002) can replace it without caller churn. For HTTPS it
// tunnels CONNECT opaquely — it never terminates TLS to the upstream, so the
// cloud and FatLine see ciphertext only. Plain http:// is denied by default
// (confidentiality is part of deny-by-default). On an allowed CONNECT it peeks
// the TLS ClientHello as defense-in-depth, asserting SNI == authority.
//
// The same listener carries the calls between applications (call.go).
package proxy

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/sofmon/farcast/fatline/event"
	"github.com/sofmon/farcast/fatline/identity"
	"github.com/sofmon/farcast/fatline/internal/allowlist"
	"github.com/sofmon/farcast/fatline/internal/netcopy"
)

// DialFunc dials an upstream address. It is injectable for tests.
type DialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

// Caller is the application a request was identified as.
type Caller struct {
	// Tenant is the key its allowlist is held under.
	Tenant string
	// Namespace and App are for attribution: every decision names them, so an
	// alert can say which application attempted what (ADR 0013 decision 7).
	Namespace string
	App       string
}

// IdentifyFunc resolves a presented credential to an application.
//
// A function rather than the policy type, so this package stays free of the
// document format and a test can identify callers without building one.
type IdentifyFunc func(credential string) (Caller, bool)

// Options configures a Proxy.
type Options struct {
	Allowlist   *allowlist.List
	Events      event.Sink
	EnforceSNI  bool
	DialContext DialFunc
	Resolve     ResolveFunc

	// RefuseExternal refuses every external host as internal_address, without
	// looking it up. The server sets it when it has reason to think this
	// package's list of internal ranges does not fit the cluster: a check that
	// may be wrong must not be the one that lets a connection out.
	RefuseExternal bool

	// LetThrough is called with the request's context when the policy allows
	// the request, before the host is looked up. The server stops counting the
	// connection among those that have not been let through. Nil does nothing.
	LetThrough func(context.Context)

	// Identify resolves the caller. A nil Identify denies every request:
	// per-application policy with no way to tell applications apart is not a
	// weaker policy, it is no policy, and failing closed is the only safe
	// reading of a misconfiguration here.
	Identify IdentifyFunc

	// Calls carries the calls between applications. Nil knows no application,
	// so it refuses every call.
	Calls *Calls
}

// Proxy is the egress forward proxy.
type Proxy struct {
	allow      *allowlist.List
	events     event.Sink
	enforceSNI bool
	dial       DialFunc
	resolve    ResolveFunc
	refuseAll  bool
	letThrough func(context.Context)
	identify   IdentifyFunc
	calls      *Calls
}

// New builds a Proxy. A nil Events logs via slog; a nil DialContext uses a
// default net.Dialer, and a nil Resolve the default resolver.
func New(o Options) *Proxy {
	p := &Proxy{
		allow: o.Allowlist, events: o.Events, enforceSNI: o.EnforceSNI,
		dial: o.DialContext, resolve: o.Resolve, refuseAll: o.RefuseExternal,
		letThrough: o.LetThrough, identify: o.Identify, calls: o.Calls,
	}
	if p.calls == nil {
		p.calls = NewCalls(CallLimits{}, func(App, App) (string, bool, bool) { return "", false, false })
	}
	if p.identify == nil {
		p.identify = func(string) (Caller, bool) { return Caller{}, false }
	}
	if p.events == nil {
		p.events = event.SlogSink{}
	}
	if p.dial == nil {
		p.dial = (&net.Dialer{}).DialContext // dialChecked sets the time limit
	}
	if p.resolve == nil {
		p.resolve = func(ctx context.Context, name string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", name)
		}
	}
	if p.letThrough == nil {
		p.letThrough = func(context.Context) {}
	}
	return p
}

// ServeHTTP routes CONNECT (HTTPS tunnel) and absolute-URI (plain HTTP) requests.
func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodConnect {
		p.handleConnect(w, r)
		return
	}
	p.handlePlain(w, r)
}

// handlePlain denies plain http:// egress by default: the manifest declares a
// hostname with no scheme, so FarCast cannot make cleartext confidential, and
// FatLine refuses to proxy traffic it (and the cloud) would see in the clear.
func (p *Proxy) handlePlain(w http.ResponseWriter, r *http.Request) {
	host, port := authority(plainHost(r), "80")
	// Identified anyway, so the refusal names who tried. A denial nobody can
	// attribute is telemetry rather than enforcement.
	caller, _ := p.identify(credentialFrom(r))
	p.events.Emit(event.Event{
		Kind: event.Deny, Tenant: caller.Namespace, App: caller.App,
		Host: host, Port: port, Proto: "http", Reason: event.ReasonCleartext,
	})
	http.Error(w, "fatline: cleartext http egress is denied by default", http.StatusForbidden)
}

// handleConnect allowlists the CONNECT authority, checks where its name leads,
// then tunnels opaquely.
func (p *Proxy) handleConnect(w http.ResponseWriter, r *http.Request) {
	host, port := authority(r.Host, "443")

	// Who is asking, before what they asked for. With per-application policy
	// there is no instance-wide allowlist to check against, so a caller FatLine
	// cannot identify has nothing to be checked against and is refused
	// (ADR 0013 decision 6).
	caller, known := p.identify(credentialFrom(r))
	if !known {
		p.events.Emit(event.Event{Kind: event.Deny, Host: host, Port: port, Proto: "connect", Reason: event.ReasonUnknownApp})
		w.Header().Set("Proxy-Authenticate", `Basic realm="farcast"`)
		http.Error(w, "fatline: unidentified application", http.StatusProxyAuthRequired)
		return
	}

	// Another application, and not an external host. Everything under that
	// suffix goes this way, what names no application too, so no resolver is
	// ever asked for such a name.
	if name := strings.ToLower(strings.TrimSuffix(host, ".")); identity.IsAppName(name) {
		p.handleCall(w, r, caller, name, port)
		return
	}

	d := p.allow.Allow(caller.Tenant, host)
	if !d.Allowed {
		p.events.Emit(event.Event{
			Kind: event.Deny, Tenant: caller.Namespace, App: caller.App,
			Host: host, Port: port, Proto: "connect", Reason: d.Reason,
		})
		http.Error(w, "fatline: host not in allowlist", http.StatusForbidden)
		return
	}
	p.letThrough(r.Context())

	// The policy allows a NAME. Where the name leads is looked up and checked
	// before the decision is reported, so a name that points inside the
	// instance is one denial and never an Allow that is taken back
	// (ADR 0022 decision 6).
	lookupStart := time.Now()
	var addrs []netip.Addr
	inside, lookupErr := p.refuseAll, error(nil)
	if !inside {
		addrs, inside, lookupErr = p.lookup(r.Context(), d.Host)
	}
	if inside {
		p.events.Emit(event.Event{
			Kind: event.Deny, Tenant: caller.Namespace, App: caller.App,
			Host: host, Port: port, Proto: "connect", Reason: event.ReasonInternalAddress,
		})
		http.Error(w, "fatline: this host does not lead to the internet", http.StatusForbidden)
		return
	}
	p.events.Emit(event.Event{
		Kind: event.Allow, Tenant: caller.Namespace, App: caller.App,
		Host: host, Port: port, Proto: "connect", Reason: d.Reason,
	})
	if lookupErr != nil {
		// Allowed and not reached, as a failed dial below is.
		p.events.Emit(event.Event{
			Kind: event.Fail, Tenant: caller.Namespace, App: caller.App,
			Host: host, Port: port, Proto: "connect",
			Reason: event.ReasonDialFailed, DialMillis: millisSince(lookupStart),
		})
		http.Error(w, "fatline: this host cannot be found", http.StatusBadGateway)
		return
	}

	clientConn, err := hijack(w, r)
	if err != nil {
		return
	}
	defer func() { _ = clientConn.Close() }()
	if _, err := clientConn.Write(established); err != nil {
		return
	}

	// SNI defense-in-depth: peek the ClientHello without terminating, buffer the
	// consumed bytes so they can be replayed unchanged into the upstream copy.
	hello := peekHello(clientConn, helloTimeout)
	sni := hello.sni
	if p.enforceSNI && sni != "" && !strings.EqualFold(sni, host) {
		p.events.Emit(event.Event{
			Kind: event.Deny, Tenant: caller.Namespace, App: caller.App,
			Host: host, Port: port, Proto: "connect", SNI: sni, Reason: event.ReasonSNIMismatch,
		})
		return
	}

	// Timed, because this is the only latency the boundary can honestly
	// report: everything after the dial is ciphertext FatLine never opens.
	dialStart := time.Now()
	upstream, err := p.dialChecked(context.Background(), addrs, port)
	dialMillis := millisSince(dialStart)
	if err != nil {
		// Previously a bare return, and the silence was the problem: FatLine
		// had said yes and then produced nothing, so "reached its host" and
		// "never got there" looked identical in the log and in the monitor.
		// It is a Fail rather than a Deny — the policy was satisfied and the
		// network was not, and reporting it as a violation would send an
		// operator to edit a manifest that is already correct.
		p.events.Emit(event.Event{
			Kind: event.Fail, Tenant: caller.Namespace, App: caller.App,
			Host: host, Port: port, Proto: "connect", SNI: sni,
			Reason: event.ReasonDialFailed, DialMillis: dialMillis,
		})
		return
	}
	defer func() { _ = upstream.Close() }()

	openedAt := time.Now()
	clientSrc := io.MultiReader(bytes.NewReader(hello.read), clientConn)
	up, down := netcopy.Duplex(upstream, clientConn, clientSrc)
	p.events.Emit(event.Event{
		Kind: event.Close, Tenant: caller.Namespace, App: caller.App,
		Host: host, Port: port, Proto: "connect", SNI: sni, BytesUp: up, BytesDown: down,
		DialMillis: dialMillis, DurationMillis: millisSince(openedAt),
	})
}

// millisSince rounds a duration up to whole milliseconds, so a connection that
// took some measurable time never reports as having taken none.
func millisSince(start time.Time) int64 {
	d := time.Since(start)
	if d <= 0 {
		return 0
	}
	return int64((d + time.Millisecond - 1) / time.Millisecond)
}

const (
	// helloTimeout bounds the wait for a client's first record on the way out.
	helloTimeout = 10 * time.Second
	// maxHello is how much of a client's first bytes FatLine reads to find its
	// ClientHello: one TLS record, which holds the largest any client sends in
	// one piece. crypto/tls alone would collect some hundred KiB of one sent in
	// crumbs.
	maxHello = recordHeader + 1<<14
)

// clientHello is what a client's first bytes said, and the bytes.
type clientHello struct {
	sni string
	// isTLS is that they were a ClientHello.
	isTLS bool
	// unfinished is that the client went away or said no more before it was
	// clear what they are.
	unfinished bool
	// read is what was taken off the connection, to be passed on unchanged.
	read []byte
}

// peekHello reads the TLS ClientHello off conn, within limit. It never
// terminates the handshake: it stops once the ServerName is parsed.
func peekHello(conn net.Conn, limit time.Duration) (hello clientHello) {
	_ = conn.SetReadDeadline(time.Now().Add(limit))
	defer func() { _ = conn.SetReadDeadline(time.Time{}) }()

	src := &watchedReader{r: conn}
	var buf bytes.Buffer
	_ = tls.Server(readOnlyConn{r: io.TeeReader(io.LimitReader(src, maxHello), &buf)}, &tls.Config{
		GetConfigForClient: func(hi *tls.ClientHelloInfo) (*tls.Config, error) {
			hello.sni, hello.isTLS = hi.ServerName, true
			return nil, errStopHandshake
		},
	}).Handshake()
	hello.unfinished = !hello.isTLS && src.failed
	hello.read = buf.Bytes()
	return hello
}

// watchedReader remembers whether reading from r failed, an end included.
type watchedReader struct {
	r      io.Reader
	failed bool
}

func (w *watchedReader) Read(p []byte) (int, error) {
	n, err := w.r.Read(p)
	w.failed = w.failed || err != nil
	return n, err
}

var errStopHandshake = errors.New("fatline: stop after ClientHello")

// readOnlyConn adapts an io.Reader to net.Conn for the SNI peek: reads come from
// the tee'd ClientHello bytes; writes are refused (the handshake is aborted
// before any ServerHello). Deadlines are managed on the real conn by the caller.
type readOnlyConn struct{ r io.Reader }

func (c readOnlyConn) Read(p []byte) (int, error)     { return c.r.Read(p) }
func (readOnlyConn) Write([]byte) (int, error)        { return 0, io.ErrClosedPipe }
func (readOnlyConn) Close() error                     { return nil }
func (readOnlyConn) LocalAddr() net.Addr              { return nil }
func (readOnlyConn) RemoteAddr() net.Addr             { return nil }
func (readOnlyConn) SetDeadline(time.Time) error      { return nil }
func (readOnlyConn) SetReadDeadline(time.Time) error  { return nil }
func (readOnlyConn) SetWriteDeadline(time.Time) error { return nil }

// authority splits an "host:port" or bare-host authority, defaulting the port.
func authority(s, defPort string) (host, port string) {
	if s == "" {
		return "", defPort
	}
	if h, p, err := net.SplitHostPort(s); err == nil {
		return h, p
	}
	return strings.TrimSpace(s), defPort
}

// plainHost extracts the target host:port from a forward-proxy plain-HTTP
// request (absolute-URI form, falling back to the Host header).
func plainHost(r *http.Request) string {
	if r.URL != nil && r.URL.Host != "" {
		return r.URL.Host
	}
	return r.Host
}

// credentialFrom lifts an application's egress credential out of a request.
//
// It reads Proxy-Authorization, which is where every standard HTTP client puts
// the userinfo from a proxy URL — that is what lets ADR 0013 decision 2 claim
// an application needs no change. Only the password is returned: the username
// is the caller's own claim about who they are, and trusting it would make the
// credential decorative.
//
// The credential is never logged, never emitted on an event, and never reaches
// the upstream — a CONNECT is hijacked rather than forwarded, so the header
// dies with the request that carried it.
func credentialFrom(r *http.Request) string {
	header := r.Header.Get("Proxy-Authorization")
	scheme, encoded, ok := strings.Cut(header, " ")
	if !ok || !strings.EqualFold(scheme, "basic") {
		return ""
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil {
		return ""
	}
	_, credential, ok := strings.Cut(string(raw), ":")
	if !ok {
		return ""
	}
	return credential
}
