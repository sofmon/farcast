package proxy

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sofmon/farcast/fatline/event"
	"github.com/sofmon/farcast/fatline/internal/allowlist"
	"github.com/sofmon/farcast/manifest/parser"
)

func TestInternalAddresses(t *testing.T) {
	inside := []string{
		"0.0.0.0", "10.0.0.1", "10.255.255.255", "100.64.0.1", "100.127.255.255", "127.0.0.1",
		"169.254.169.254", "172.16.0.1", "172.31.255.255", "192.0.0.8", "192.0.2.1", "192.88.99.1",
		"192.168.1.1", "198.18.0.1", "198.19.255.255", "198.51.100.7", "203.0.113.7",
		"224.0.0.1", "240.0.0.1", "255.255.255.255",
		// Google's range for Services, both ends.
		"34.118.224.0", "34.118.224.1", "34.118.239.255",
		"::", "::1", "fe80::1", "fe80::1%eth0", "fc00::1", "fd00::1", "ff02::1", "100::1", "5f00::1",
		"2001::1", "2001:db8::1", "2002:0a00:0001::1", "3fff::1",
		// An IPv4 address in IPv6 clothes is judged as what it is.
		"::ffff:10.0.0.1", "::ffff:169.254.169.254", "::ffff:34.118.224.1",
		"64:ff9b::a00:1", "64:ff9b::a9fe:a9fe", "64:ff9b:1::1",
		"::10.0.0.1",
		// A zone names an interface of this machine, whatever the address.
		"2606:4700::1111%eth0",
	}
	for _, s := range inside {
		if !internal(netip.MustParseAddr(s)) {
			t.Errorf("%s passes for an address on the internet", s)
		}
		if !Internal(s) {
			t.Errorf("Internal(%q) = false", s)
		}
	}
	outside := []string{
		"8.8.8.8", "93.184.215.14", "9.255.255.255", "11.0.0.0", "100.63.255.255", "100.128.0.0",
		"172.15.255.255", "172.32.0.0", "192.167.255.255", "192.169.0.0", "198.17.255.255", "198.20.0.0",
		"223.255.255.255",
		"34.118.223.255", "34.118.240.0",
		"2606:4700::1111", "2001:4860:4860::8888", "2a00:1450:4001:80b::200e",
		"::ffff:8.8.8.8", "64:ff9b::808:808",
	}
	for _, s := range outside {
		if internal(netip.MustParseAddr(s)) {
			t.Errorf("%s is refused, and it is on the internet", s)
		}
	}
	if !internal(netip.Addr{}) {
		t.Error("no address at all passes for one on the internet")
	}
	for _, s := range []string{"", "kubernetes.default.svc", "10.0.0", "10.0.0.1:443"} {
		if Internal(s) {
			t.Errorf("Internal(%q) = true, and it is no address", s)
		}
	}
}

// world is a resolver and a dialer that write down what they are asked.
type world struct {
	mu      sync.Mutex
	answers [][]netip.Addr // one for each lookup; the last one stays
	refuse  map[string]bool
	looked  []string
	dialed  []string
	left    []time.Duration // the time each dial was given
}

func addrs(all ...string) []netip.Addr {
	out := make([]netip.Addr, len(all))
	for i, a := range all {
		out[i] = netip.MustParseAddr(a)
	}
	return out
}

func (w *world) resolve(_ context.Context, name string) ([]netip.Addr, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.looked = append(w.looked, name)
	if len(w.answers) == 0 {
		return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
	}
	a := w.answers[0]
	if len(w.answers) > 1 {
		w.answers = w.answers[1:]
	}
	return slices.Clone(a), nil
}

func (w *world) dial(ctx context.Context, _, addr string) (net.Conn, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.dialed = append(w.dialed, addr)
	if d, ok := ctx.Deadline(); ok {
		w.left = append(w.left, time.Until(d))
	}
	if w.refuse[addr] {
		return nil, errors.New("connection refused")
	}
	near, far := net.Pipe()
	_ = far.Close()
	return near, nil
}

// connect sends one CONNECT for host and returns the status the proxy answered,
// after the proxy is done with the connection.
func (w *world) connect(t *testing.T, host string, change func(*Options)) (status int, closes bool, events []event.Event) {
	t.Helper()
	cp := &capture{}
	o := Options{
		Identify:  anyCaller,
		Allowlist: allowlist.New([]parser.External{{Host: "upstream.test"}}),
		Events:    cp, EnforceSNI: true, Resolve: w.resolve, DialContext: w.dial,
	}
	if change != nil {
		change(&o)
	}
	done := make(chan struct{})
	p := New(o)
	ps := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		defer close(done)
		p.ServeHTTP(rw, r)
	}))
	defer ps.Close()
	c, err := net.Dial("tcp", ps.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Write([]byte("CONNECT " + host + ":443 HTTP/1.1\r\nHost: " + host + ":443\r\n\r\n")); err != nil {
		t.Fatal(err)
	}
	res, err := http.ReadResponse(bufio.NewReader(c), &http.Request{Method: http.MethodConnect})
	if err != nil {
		t.Fatal(err)
	}
	_ = c.Close()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the proxy still held the request")
	}
	return res.StatusCode, res.Close, cp.all()
}

// kindsOf is the events as "kind reason", in order.
func kindsOf(events []event.Event) string {
	var out []string
	for _, e := range events {
		out = append(out, strings.TrimSpace(string(e.Kind)+" "+e.Reason))
	}
	return strings.Join(out, ", ")
}

// A declared name that leads inside the instance is refused before anything is
// dialed, and it is one decision: never an Allow that is taken back.
func TestAHostThatLeadsInsideIsRefused(t *testing.T) {
	for name, answer := range map[string][]netip.Addr{
		"a Service of the instance":   addrs("34.118.224.17"),
		"the metadata server":         addrs("169.254.169.254"),
		"a private address":           addrs("10.8.0.4"),
		"public first, private last":  addrs("93.184.215.14", "10.8.0.4"),
		"private first, public last":  addrs("10.8.0.4", "93.184.215.14"),
		"private, written as IPv6":    addrs("::ffff:10.8.0.4"),
		"private, through NAT64":      addrs("64:ff9b::a08:4"),
		"public IPv4 and local IPv6":  addrs("93.184.215.14", "fd00::4"),
		"loopback, by the hosts file": addrs("127.0.0.1"),
	} {
		t.Run(name, func(t *testing.T) {
			w := &world{answers: [][]netip.Addr{answer}}
			status, _, ev := w.connect(t, "upstream.test", nil)
			if status != http.StatusForbidden {
				t.Errorf("status = %d, want 403", status)
			}
			if got := kindsOf(ev); got != "deny internal_address" {
				t.Errorf("events = %q, want one deny internal_address", got)
			}
			if len(ev) == 1 && (ev[0].App != "app" || ev[0].Host != "upstream.test") {
				t.Errorf("the denial does not name the application and the host: %+v", ev[0])
			}
			if len(w.dialed) != 0 {
				t.Errorf("dialed %v", w.dialed)
			}
		})
	}
}

// The name is looked up once, as an absolute name, and the address that was
// checked is the one that is dialed. A resolver that changes its answer a
// moment later changes nothing.
func TestTheCheckedAddressIsTheOneDialed(t *testing.T) {
	for _, host := range []string{"upstream.test", "UPSTREAM.test", "upstream.test."} {
		t.Run(host, func(t *testing.T) {
			w := &world{answers: [][]netip.Addr{addrs("93.184.215.14"), addrs("10.8.0.4")}}
			status, _, ev := w.connect(t, host, nil)
			if status != http.StatusOK {
				t.Fatalf("status = %d, want 200 (%s)", status, kindsOf(ev))
			}
			if want := []string{"upstream.test."}; !slices.Equal(w.looked, want) {
				t.Errorf("looked up %q, want %q", w.looked, want)
			}
			if want := []string{"93.184.215.14:443"}; !slices.Equal(w.dialed, want) {
				t.Errorf("dialed %q, want %q", w.dialed, want)
			}
		})
	}
}

// One address that does not answer does not lose a host that has another, and
// it does not use up the other's time either.
func TestEveryAddressGetsATry(t *testing.T) {
	w := &world{
		answers: [][]netip.Addr{addrs("93.184.215.14", "2606:4700::1111", "::ffff:93.184.215.15")},
		refuse:  map[string]bool{"93.184.215.14:443": true, "[2606:4700::1111]:443": true},
	}
	_, _, ev := w.connect(t, "upstream.test", nil)
	if want := []string{"93.184.215.14:443", "[2606:4700::1111]:443", "93.184.215.15:443"}; !slices.Equal(w.dialed, want) {
		t.Errorf("dialed %q, want %q", w.dialed, want)
	}
	if got := kindsOf(ev); strings.Contains(got, "fail") {
		t.Errorf("events = %q: the host was reached at its third address", got)
	}
	if len(w.left) != 3 || w.left[0] > dialTimeout/3 || w.left[2] <= dialTimeout/3 {
		t.Errorf("the three tries were given %v of %v", w.left, dialTimeout)
	}
}

// A name that is not found is allowed and not reached, like a host that is
// down. The caller is told before it hears a yes.
func TestAHostThatIsNotFound(t *testing.T) {
	for name, w := range map[string]*world{
		"an error":     {},
		"no addresses": {answers: [][]netip.Addr{{}}},
	} {
		t.Run(name, func(t *testing.T) {
			status, closes, ev := w.connect(t, "upstream.test", nil)
			if status != http.StatusBadGateway || !closes {
				t.Errorf("status = %d, closes = %v; want 502 and the connection closed", status, closes)
			}
			if got := kindsOf(ev); got != "allow, fail dial_failed" {
				t.Errorf("events = %q, want an allow and a fail", got)
			}
			if len(w.dialed) != 0 {
				t.Errorf("dialed %v", w.dialed)
			}
		})
	}
}

// When the list of internal ranges does not fit the cluster, no host is looked
// up and none is let out.
func TestRefuseExternalRefusesEveryHost(t *testing.T) {
	w := &world{answers: [][]netip.Addr{addrs("93.184.215.14")}}
	status, _, ev := w.connect(t, "upstream.test", func(o *Options) { o.RefuseExternal = true })
	if status != http.StatusForbidden || kindsOf(ev) != "deny internal_address" {
		t.Errorf("status = %d, events = %q; want 403 and one deny internal_address", status, kindsOf(ev))
	}
	if len(w.looked)+len(w.dialed) != 0 {
		t.Errorf("looked up %v, dialed %v", w.looked, w.dialed)
	}
}

// The policy's yes is what ends the waiting, and only it.
func TestLetThroughIsCalledForAnAllowedHostAlone(t *testing.T) {
	for host, want := range map[string]int{"upstream.test": 1, "other.test": 0} {
		w := &world{answers: [][]netip.Addr{addrs("93.184.215.14")}}
		calls := 0
		w.connect(t, host, func(o *Options) { o.LetThrough = func(context.Context) { calls++ } })
		if calls != want {
			t.Errorf("%s: LetThrough was called %d times, want %d", host, calls, want)
		}
	}
}

// wrapped is a listener's own connection around the accepted one.
type wrapped struct {
	net.Conn
	writes *atomic.Int64
}

func (c wrapped) NetConn() net.Conn { return c.Conn }

func (c wrapped) Write(b []byte) (int, error) {
	c.writes.Add(1)
	return c.Conn.Write(b)
}

type wrapping struct {
	net.Listener
	writes *atomic.Int64
}

func (l wrapping) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	return wrapped{Conn: c, writes: l.writes}, err
}

// What is copied for the life of a connection goes to the accepted connection
// itself. Through the listener's wrapper the kernel could not carry it, and
// every byte would pass through this process.
func TestTheCopyBypassesTheListenersWrapper(t *testing.T) {
	upAddr, clientTLS := tlsUpstream(t, "upstream.test")
	p := New(Options{
		Identify: anyCaller, Allowlist: allowlist.New([]parser.External{{Host: "upstream.test"}}),
		Events: &capture{}, EnforceSNI: true, Resolve: onTheInternet,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", upAddr)
		},
	})
	var writes atomic.Int64
	ps := httptest.NewUnstartedServer(p)
	ps.Listener = wrapping{Listener: ps.Listener, writes: &writes}
	ps.Start()
	defer ps.Close()
	pu, err := url.Parse(ps.URL)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(pu), TLSClientConfig: clientTLS, DisableKeepAlives: true}}
	res, err := client.Get("https://upstream.test/")
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if n := writes.Load(); n != 0 {
		t.Errorf("%d writes went through the wrapper", n)
	}
}

// TLS on the listener is not a wrapper to take off: what lies under it is the
// ciphertext, and the proxy's answer would go out in the clear.
func TestTLSOnTheListenerStaysOn(t *testing.T) {
	w := &world{answers: [][]netip.Addr{addrs("93.184.215.14")}}
	ps := httptest.NewTLSServer(New(Options{
		Identify: anyCaller, Allowlist: allowlist.New([]parser.External{{Host: "upstream.test"}}),
		Events: &capture{}, EnforceSNI: true, Resolve: w.resolve, DialContext: w.dial,
	}))
	defer ps.Close()
	c, err := tls.Dial("tcp", ps.Listener.Addr().String(), ps.Client().Transport.(*http.Transport).TLSClientConfig)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := c.Write([]byte("CONNECT upstream.test:443 HTTP/1.1\r\nHost: upstream.test:443\r\n\r\n")); err != nil {
		t.Fatal(err)
	}
	res, err := http.ReadResponse(bufio.NewReader(c), &http.Request{Method: http.MethodConnect})
	if err != nil {
		t.Fatalf("the answer did not come through TLS: %v", err)
	}
	if res.StatusCode != http.StatusOK {
		t.Errorf("status = %s, want 200", res.Status)
	}
}
