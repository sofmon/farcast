//go:build go1.27

package gateway

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sofmon/farcast/allthing/backend"
	"github.com/sofmon/farcast/allthing/catalog"
	"github.com/sofmon/farcast/allthing/control"
	"github.com/sofmon/farcast/allthing/internal/backends/fake"
	"github.com/sofmon/farcast/allthing/internal/memstore"
	"github.com/sofmon/farcast/allthing/policy"
	"github.com/sofmon/farcast/allthing/router"
	"github.com/sofmon/farcast/allthing/runtime"
	"github.com/sofmon/farcast/allthing/schedule"
	"github.com/sofmon/farcast/allthing/store"
	"github.com/sofmon/farcast/fatline/identity"
	"github.com/sofmon/farcast/technocore/kernel"
	"github.com/sofmon/farcast/technocore/pricing"
)

// pipes is a listener with no network, so that a test can own the clock.
type pipes struct {
	conns chan net.Conn
	done  chan struct{}
	once  sync.Once
}

func newPipes() *pipes { return &pipes{conns: make(chan net.Conn), done: make(chan struct{})} }

func (p *pipes) Accept() (net.Conn, error) {
	select {
	case c := <-p.conns:
		return c, nil
	case <-p.done:
		return nil, net.ErrClosed
	}
}
func (p *pipes) Close() error   { p.once.Do(func() { close(p.done) }); return nil }
func (p *pipes) Addr() net.Addr { return &net.TCPAddr{} }

func (p *pipes) dial(context.Context, string, string) (net.Conn, error) {
	here, there := net.Pipe()
	select {
	case p.conns <- there:
		return here, nil
	case <-p.done:
		return nil, net.ErrClosed
	}
}

// gate is a gateway with its two listeners up, and the CA that lets one in.
type gate struct {
	t             *testing.T
	ca            *identity.Material
	data, control *pipes
	log           *lines
	*Server
}

// lines is a log that several goroutines write.
type lines struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lines) Write(p []byte) (int, error) { l.mu.Lock(); defer l.mu.Unlock(); return l.b.Write(p) }
func (l *lines) String() string              { l.mu.Lock(); defer l.mu.Unlock(); return l.b.String() }

func newGate(t *testing.T, e Engine) *gate {
	t.Helper()
	ca, err := identity.Mint("prod")
	if err != nil {
		t.Fatal(err)
	}
	g := &gate{t: t, ca: ca, data: newPipes(), control: newPipes(), log: &lines{}}
	cert, key, err := identity.IssueAllThingServer(ca.CACertPEM, ca.CAKeyPEM, "prod")
	if err != nil {
		t.Fatal(err)
	}
	conf, err := LoadTLS(ca.CACertPEM, cert, key)
	if err != nil {
		t.Fatal(err)
	}
	if g.Server, err = New("prod", e, slog.New(slog.NewJSONHandler(g.log, nil))); err != nil {
		t.Fatal(err)
	}
	for l, srv := range map[*pipes]*http.Server{g.data: g.Data("", conf), g.control: g.Control("", conf)} {
		done := make(chan struct{})
		go func() { defer close(done); _ = srv.ServeTLS(l, "", "") }()
		t.Cleanup(func() { _ = srv.Close(); _ = l.Close(); <-done })
	}
	return g
}

// leaf signs a certificate with the instance's CA.
func (g *gate) leaf(curve elliptic.Curve, uris ...string) *tls.Certificate {
	g.t.Helper()
	ca, err := tls.X509KeyPair(g.ca.CACertPEM, g.ca.CAKeyPEM)
	if err != nil {
		g.t.Fatal(err)
	}
	key, err := ecdsa.GenerateKey(curve, rand.Reader)
	if err != nil {
		g.t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: "test"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(240 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	for _, u := range uris {
		p, err := url.Parse(u)
		if err != nil {
			g.t.Fatal(err)
		}
		tmpl.URIs = append(tmpl.URIs, p)
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca.Leaf, key.Public(), ca.PrivateKey)
	if err != nil {
		g.t.Fatal(err)
	}
	return &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

func (g *gate) tls(cert *tls.Certificate) *tls.Config {
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(g.ca.CACertPEM)
	c := &tls.Config{RootCAs: pool, ServerName: identity.AllThingServerName("prod"), MinVersion: tls.VersionTLS13}
	if cert != nil {
		c.Certificates = []tls.Certificate{*cert}
	}
	return c
}

func (g *gate) client(l *pipes, cert *tls.Certificate) *http.Client {
	tr := &http.Transport{DialContext: l.dial, TLSClientConfig: g.tls(cert), ExpectContinueTimeout: time.Minute}
	g.t.Cleanup(tr.CloseIdleConnections)
	return &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error {
		g.t.Error("a redirect was sent")
		return http.ErrUseLastResponse
	}}
}

const webURI = "farcast://prod/app/shop/web"

func (g *gate) app() *http.Client { return g.client(g.data, g.leaf(elliptic.P256(), webURI)) }

func (g *gate) operator() *http.Client {
	g.t.Helper()
	cert, err := tls.X509KeyPair(g.ca.ClientCertPEM, g.ca.ClientKeyPEM)
	if err != nil {
		g.t.Fatal(err)
	}
	return g.client(g.control, &cert)
}

type reply struct {
	status int
	header http.Header
	body   string
}

func (r reply) code() string { return r.header.Get(HeaderCode) }

func (g *gate) do(c *http.Client, method, path string, headers map[string]string, body string) reply {
	g.t.Helper()
	r, err := http.NewRequestWithContext(g.t.Context(), method, "https://gateway"+path, strings.NewReader(body))
	if err != nil {
		g.t.Fatal(err)
	}
	r.Header = header(headers)
	resp, err := c.Do(r)
	if err != nil {
		g.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		g.t.Fatalf("%s %s: %v", method, path, err)
	}
	return reply{resp.StatusCode, resp.Header, string(b)}
}

// scripted is an engine that says what a test wants. A call it has no word for
// fails the test that makes it.
type scripted struct {
	Engine
	answerable func(owner string, p backend.Privacy, d backend.Depth) error
	chat       func(ctx context.Context, m []backend.Message, emit func(string) error) (router.Served, error)
	condition  map[backend.Depth]runtime.Condition
	submit     func(owner, task string, m []backend.Message) (string, error)
	result     func(owner, id string) (store.Answer, error)
	cancel     func(owner, id string) error
}

func (s *scripted) Answerable(_ context.Context, owner string, p backend.Privacy, d backend.Depth) error {
	return s.answerable(owner, p, d)
}
func (s *scripted) Chat(ctx context.Context, _ string, _ backend.Privacy, _ backend.Depth, m []backend.Message, emit func(string) error) (router.Served, error) {
	return s.chat(ctx, m, emit)
}
func (s *scripted) Condition(context.Context) map[backend.Depth]runtime.Condition { return s.condition }
func (s *scripted) Accepts(string, string) error                                  { return nil }
func (s *scripted) Submit(_ context.Context, owner, task string, m []backend.Message) (string, error) {
	return s.submit(owner, task, m)
}
func (s *scripted) Result(_ context.Context, owner, id string) (store.Answer, error) {
	return s.result(owner, id)
}
func (s *scripted) Cancel(_ context.Context, owner, id string) error { return s.cancel(owner, id) }

type event struct{ name, data string }

func events(t *testing.T, stream string) []event {
	t.Helper()
	var out []event
	for block := range strings.SplitSeq(strings.TrimSuffix(stream, "\n\n"), "\n\n") {
		name, data, ok := strings.Cut(strings.TrimPrefix(block, "event: "), "\ndata: ")
		if !ok {
			t.Fatalf("not an event: %q", block)
		}
		if name != EventState {
			out = append(out, event{name, data})
		}
	}
	return out
}

// Exchanges no gateway of this version can have: from newer ones, and from
// ones that are broken.
var notOurs = []string{"chat-unknown-events", "chat-from-a-newer-gateway", "chat-broken-off", "chat-half-a-done",
	"chat-damaged-piece", "chat-origin-missing", "chat-external-origin-missing", "chat-depth-missing",
	"chat-private-served-outside", "chat-unknown-code", "chat-no-code", "result-origin-missing", "result-depth-missing",
	"result-from-a-newer-gateway", "result-code-beats-status", "cancel-no-code", "status-from-a-newer-gateway", "status-unsupported"}

// The same file every SDK is tested with, played from the other end.
func TestTheGatewayAnswersAsTheFixturesSay(t *testing.T) {
	errorOf := func(code, retry string) error {
		if code == "" {
			return nil
		}
		err := errors.New("eof")
		if code != CodeUpstream {
			i := slices.IndexFunc(said, func(s struct {
				err error
				Refusal
			}) bool {
				return s.Code == code
			})
			if i < 0 {
				t.Fatalf("the gateway has no reason to say %q", code)
			}
			err = said[i].err
		}
		if s, e := strconv.Atoi(retry); e == nil {
			return &runtime.Later{Err: err, In: time.Duration(s)*time.Second - time.Millisecond}
		}
		return err
	}
	e := &scripted{}
	g := newGate(t, e)
	app := g.app()
	played := 0
	for _, x := range fixtures(t) {
		if slices.Contains(notOurs, x.Name) {
			played++
			continue
		}
		t.Run(x.Name, func(t *testing.T) {
			played++
			code := x.Response.Headers[HeaderCode]
			client, asked := app, false
			switch {
			case code == CodePermission:
				client = g.client(g.data, g.leaf(elliptic.P256(), "farcast://prod/keeper/mac"))
			case code == CodeBadRequest:
				e.answerable = func(string, backend.Privacy, backend.Depth) error { return nil }
			case x.Call.Op == "chat":
				early := code != CodeTooLarge
				e.answerable = func(owner string, p backend.Privacy, d backend.Depth) error {
					if owner != "app/shop/web" || string(p) != x.Request.Headers[HeaderPrivacy] || string(d) != x.Request.Headers[HeaderDepth] {
						t.Errorf("asked %s %s %s", owner, p, d)
					}
					if early {
						return errorOf(code, x.Response.Headers[HeaderRetryAfter])
					}
					return nil
				}
				e.chat = func(_ context.Context, m []backend.Message, emit func(string) error) (router.Served, error) {
					asked = true
					same(t, x.Request.Body, MessagesBody{Messages: m})
					if code != "" {
						return router.Served{}, errorOf(code, "")
					}
					for _, ev := range events(t, *x.Response.Stream) {
						switch ev.name {
						case EventDelta:
							if err := emit(says[DeltaData](t, json.RawMessage(ev.data)).Content); err != nil {
								t.Error(err)
							}
						case EventDone:
							s := says[Served](t, json.RawMessage(ev.data))
							return router.Served{Privacy: s.Served, Depth: s.Depth, Usage: backend.Usage(s.Usage)}, nil
						case EventError:
							return router.Served{}, errorOf(says[ErrorBody](t, json.RawMessage(ev.data)).Code, "")
						}
					}
					panic("the fixture has no end")
				}
			case x.Call.Op == "submit":
				e.submit = func(owner, task string, m []backend.Message) (string, error) {
					asked = true
					same(t, x.Request.Body, MessagesBody{Messages: m})
					if owner != "app/shop/web" || x.Request.Path != "/v1/tasks/"+task+"/work" {
						t.Errorf("submitted for %s %s", owner, task)
					}
					if code != "" {
						return "", errorOf(code, "")
					}
					return says[AcceptedBody](t, x.Response.Body).ID, nil
				}
			case x.Call.Op == "result":
				e.result = func(owner, id string) (store.Answer, error) {
					asked = true
					if owner != "app/shop/web" || x.Request.Path != "/v1/work/"+id {
						t.Errorf("asked for %s %s", owner, id)
					}
					if code != "" {
						return store.Answer{}, errorOf(code, x.Response.Headers[HeaderRetryAfter])
					}
					b := says[ResultBody](t, x.Response.Body)
					// Storage keeps the instant with its fraction and its zone.
					at := b.AnsweredAt.Add(400 * time.Millisecond).In(time.FixedZone("", 3600))
					return store.Answer{Content: b.Content, Served: b.Served.Served, Depth: b.Depth,
						InputTokens: b.Usage.InputTokens, OutputTokens: b.Usage.OutputTokens, AnsweredAt: at}, nil
				}
			case x.Call.Op == "cancel":
				e.cancel = func(_, id string) error {
					asked = x.Request.Path == "/v1/work/"+id
					return errorOf(code, "")
				}
			case x.Call.Op == "status":
				asked = true
				e.condition = map[backend.Depth]runtime.Condition{}
				for d, s := range says[StatusBody](t, x.Response.Body).Depths {
					e.condition[d] = runtime.Condition(s)
				}
			}

			got := g.do(client, x.Request.Method, x.Request.Path, x.Request.Headers, string(x.Request.Body))
			if got.status != x.Response.Status {
				t.Errorf("status %d, want %d", got.status, x.Response.Status)
			}
			for _, h := range []string{HeaderCode, HeaderRetryAfter, "Content-Type"} {
				if got.header.Get(h) != x.Response.Headers[h] {
					t.Errorf("%s is %q, want %q", h, got.header.Get(h), x.Response.Headers[h])
				}
			}
			switch {
			case code != "":
				b := says[ErrorBody](t, json.RawMessage(got.body))
				if b.Code != code || b.Message == "" {
					t.Errorf("the body says %+v", b)
				}
				return
			case !asked:
				t.Error("the engine was not asked")
			case x.Response.Stream != nil:
				got, want := events(t, got.body), events(t, *x.Response.Stream)
				if len(got) != len(want) {
					t.Fatalf("got %v, want %v", got, want)
				}
				for i := range want {
					if want[i].name == EventError && got[i].name == EventError {
						if g, w := says[ErrorBody](t, json.RawMessage(got[i].data)), says[ErrorBody](t, json.RawMessage(want[i].data)); g.Code != w.Code {
							t.Errorf("ends with %s, want %s", g.Code, w.Code)
						}
					} else if got[i].name != want[i].name || !alike(t, got[i].data, want[i].data) {
						t.Errorf("event %d is %v, want %v", i, got[i], want[i])
					}
				}
			case len(x.Response.Body) > 0 && !alike(t, got.body, string(x.Response.Body)):
				t.Errorf("got %s\nwant %s", got.body, x.Response.Body)
			}
		})
	}
	if n := len(fixtures(t)); played != n {
		t.Errorf("%d of %d exchanges are played or set aside", played, n)
	}
}

func alike(t *testing.T, a, b string) bool {
	t.Helper()
	var x, y any
	if err := errors.Join(json.Unmarshal([]byte(a), &x), json.Unmarshal([]byte(b), &y)); err != nil {
		t.Errorf("%v in %s", err, a)
	}
	return reflect.DeepEqual(x, y)
}

// Who may ask where, by certificate and nothing else.
func TestOnlyTheRightCallerIsAnswered(t *testing.T) {
	e := &scripted{condition: map[backend.Depth]runtime.Condition{}}
	g := newGate(t, e)
	other, err := identity.Mint("prod") // the same name, and another CA
	if err != nil {
		t.Fatal(err)
	}
	stranger, err := tls.X509KeyPair(other.ClientCertPEM, other.ClientKeyPEM)
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		cert          *tls.Certificate
		data, control bool
		shut          bool // not even the handshake succeeds
	}{
		"an application":           {cert: g.leaf(elliptic.P256(), identity.AppURI("prod", "shop", "web")), data: true},
		"the operator":             {cert: g.leaf(elliptic.P256(), identity.OperatorURI("prod")), control: true},
		"a keeper":                 {cert: g.leaf(elliptic.P256(), "farcast://prod/keeper/mac")},
		"a device":                 {cert: g.leaf(elliptic.P256(), identity.DeviceURI("prod", "ipad"))},
		"AllThing itself":          {cert: g.leaf(elliptic.P256(), identity.SystemURI("prod", identity.AllThing))},
		"another instance's":       {cert: g.leaf(elliptic.P256(), identity.AppURI("prod2", "shop", "web"), identity.OperatorURI("prod2"))},
		"no namespace":             {cert: g.leaf(elliptic.P256(), "farcast://prod/app/web")},
		"more than a name":         {cert: g.leaf(elliptic.P256(), "farcast://prod/app/shop/web/x")},
		"a name that is a path":    {cert: g.leaf(elliptic.P256(), "farcast://prod/app/../web")},
		"a name that is not clean": {cert: g.leaf(elliptic.P256(), "farcast://prod/app/shop/web%2Fx")},
		"nobody":                   {cert: g.leaf(elliptic.P256())},
		"a key of another kind":    {cert: g.leaf(elliptic.P384(), identity.AppURI("prod", "shop", "web")), shut: true},
		"another CA":               {cert: &stranger, shut: true},
		"no certificate":           {shut: true},
	} {
		t.Run(name, func(t *testing.T) {
			for l, may := range map[*pipes]bool{g.data: c.data, g.control: c.control} {
				r, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://gateway/v1/none", nil)
				resp, err := g.client(l, c.cert).Do(r)
				if c.shut {
					if err == nil {
						t.Error("the connection was accepted")
						_ = resp.Body.Close()
					}
					continue
				}
				if err != nil {
					t.Fatal(err)
				}
				_ = resp.Body.Close()
				want := CodePermission
				if may {
					want = CodeUnsupported
				}
				if got := resp.Header.Get(HeaderCode); got != want {
					t.Errorf("answered %q, want %q", got, want)
				}
			}
		})
	}
	// Behind a listener that asks for no certificate, nobody is anybody.
	for _, srv := range []*http.Server{g.Data("", nil), g.Control("", nil)} {
		w := &recorder{h: http.Header{}}
		r, _ := http.NewRequest(http.MethodGet, "/v1/status", nil)
		srv.Handler.ServeHTTP(w, r)
		if w.h.Get(HeaderCode) != CodePermission {
			t.Errorf("without TLS: %v", w.h)
		}
	}
}

type recorder struct {
	h      http.Header
	status int
	bytes.Buffer
}

func (r *recorder) Header() http.Header { return r.h }
func (r *recorder) WriteHeader(s int)   { r.status = s }

// What is not a call is said to be none, and nothing is ever redirected.
func TestACallThatDoesNotExist(t *testing.T) {
	g := newGate(t, &scripted{condition: map[backend.Depth]runtime.Condition{}})
	app := g.app()
	for _, call := range [][2]string{{"GET", "/"}, {"GET", "/v2/status"}, {"POST", "/v1/status"}, {"HEAD", "/v1/status"}, {"OPTIONS", "/v1/chat"},
		{"GET", "/v1/status/"}, {"GET", "//v1/status"}, {"GET", "/v1/x/../status"}, {"GET", "/v1/%2e%2e/status"}, {"GET", "/v1/work/"},
		{"PUT", "/v1/work/w_1"}, {"POST", "/v1/tasks//work"}, {"GET", "/v1/state"}, {"GET", "/v1/hold"}} {
		if got := g.do(app, call[0], call[1], nil, ""); got.status != http.StatusNotFound || got.code() != CodeUnsupported {
			t.Errorf("%s %s: %d %s", call[0], call[1], got.status, got.code())
		}
	}
	// A name that cannot be one never reaches the engine, which has no word
	// for it here.
	for call, want := range map[[2]string]string{
		{"POST", "/v1/tasks/x%2Fy/work"}:                      CodeUndeclared,
		{"POST", "/v1/tasks/Triage/work"}:                     CodeUndeclared,
		{"GET", "/v1/work/a%2Fb"}:                             CodeGone,
		{"GET", "/v1/work/" + strings.Repeat("a", 65)}:        CodeGone,
		{"DELETE", "/v1/work/" + strings.Repeat("%C3%A9", 3)}: "",
	} {
		if got := g.do(app, call[0], call[1], nil, "{}"); got.code() != want {
			t.Errorf("%s %s: %d %s", call[0], call[1], got.status, got.code())
		}
	}
	// A header that belongs to a chat, on a call that is none.
	for _, call := range [][2]string{{"POST", "/v1/tasks/triage/work"}, {"GET", "/v1/work/w_1"}, {"DELETE", "/v1/work/w_1"}, {"GET", "/v1/status"}} {
		if got := g.do(app, call[0], call[1], map[string]string{HeaderPrivacy: "private"}, ""); got.code() != CodeBadRequest {
			t.Errorf("%s %s with a privacy: %d %s", call[0], call[1], got.status, got.code())
		}
	}
}

// What can be refused is refused before a word of it is sent.
func TestARefusedPromptIsNeverSent(t *testing.T) {
	var refusal atomic.Pointer[runtime.Later]
	e := &scripted{answerable: func(string, backend.Privacy, backend.Depth) error {
		if r := refusal.Load(); r != nil {
			return r
		}
		return nil
	}}
	e.chat = func(_ context.Context, m []backend.Message, emit func(string) error) (router.Served, error) {
		return router.Served{Privacy: backend.Private, Depth: backend.Casual}, emit(m[0].Content)
	}
	g := newGate(t, e)
	conn := func(headers string) *bufio.ReadWriter {
		raw, err := g.data.dial(t.Context(), "", "")
		if err != nil {
			t.Fatal(err)
		}
		c := tls.Client(raw, g.tls(g.leaf(elliptic.P256(), webURI)))
		t.Cleanup(func() { _ = raw.Close() })
		if _, err := io.WriteString(c, "POST /v1/chat HTTP/1.1\r\nHost: gateway\r\nExpect: 100-continue\r\nContent-Length: 47\r\n"+headers+"\r\n"); err != nil {
			t.Fatal(err)
		}
		return bufio.NewReadWriter(bufio.NewReader(c), bufio.NewWriter(c))
	}
	first := func(c *bufio.ReadWriter) string {
		line, err := c.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(line)
	}
	if got := first(conn("")); got != "HTTP/1.1 400 Bad Request" {
		t.Errorf("without a depth: %s", got)
	}
	refusal.Store(&runtime.Later{Err: runtime.ErrAsleep, In: time.Minute})
	if got := first(conn("X-Farcast-Depth: casual\r\n")); got != "HTTP/1.1 503 Service Unavailable" {
		t.Errorf("asleep: %s", got)
	}
	refusal.Store(nil)
	c := conn("X-Farcast-Depth: casual\r\n")
	if got := first(c); got != "HTTP/1.1 100 Continue" {
		t.Fatalf("answerable: %s", got)
	}
	_, _ = c.WriteString(`{"messages":[{"role":"user","content":"hello"}]}`[:47])
	_ = c.Flush()
	if first(c); first(c) != "HTTP/1.1 400 Bad Request" { // 47 of its 48 bytes
		t.Error("half a body was understood")
	}
}

const ask1 = `{"messages":[{"role":"user","content":"hello"}]}`

var casual = map[string]string{HeaderDepth: "casual"}

// A stream says something at least every 15 seconds, and a refusal that comes
// before the first word is still a refusal.
func TestAStreamIsNeverSilent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := &scripted{answerable: func(string, backend.Privacy, backend.Depth) error { return nil }}
		g := newGate(t, e)
		app := g.app()
		e.chat = func(_ context.Context, _ []backend.Message, emit func(string) error) (router.Served, error) {
			time.Sleep(50 * time.Second)
			if err := emit("æ" + strings.Repeat("<ø>", 200_000)); err != nil {
				return router.Served{}, err
			}
			time.Sleep(50 * time.Second)
			return router.Served{Privacy: backend.Private, Depth: backend.Focused}, nil
		}
		r, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://gateway/v1/chat", strings.NewReader(ask1))
		r.Header = header(casual)
		begun := time.Now()
		resp, err := app.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		if took := time.Since(begun); took > Heartbeat {
			t.Errorf("the status line took %s", took)
		}
		var text strings.Builder
		in, last := bufio.NewReader(resp.Body), time.Now()
		for {
			name, err := in.ReadString('\n')
			if err != nil {
				break
			}
			data, _ := in.ReadString('\n')
			_, _ = in.ReadString('\n')
			if len(data) > 1<<20 {
				t.Errorf("an event of %d bytes", len(data))
			}
			if quiet := time.Since(last); quiet > Heartbeat {
				t.Errorf("silent for %s", quiet)
			}
			last = time.Now()
			if name == "event: delta\n" {
				text.WriteString(says[DeltaData](t, json.RawMessage(strings.TrimPrefix(data, "data: "))).Content)
			}
		}
		if text.String() != "æ"+strings.Repeat("<ø>", 200_000) {
			t.Errorf("%d bytes arrived, and not the ones that were sent", text.Len())
		}
		if took := time.Since(begun); took != 100*time.Second {
			t.Errorf("it took %s", took)
		}

		e.chat = func(context.Context, []backend.Message, func(string) error) (router.Served, error) {
			return router.Served{}, &runtime.Later{Err: runtime.ErrAsleep, In: 90 * time.Second}
		}
		if got := g.do(app, "POST", "/v1/chat", casual, ask1); got.code() != CodeAsleep || got.header.Get(HeaderRetryAfter) != "90" {
			t.Errorf("a model that went to sleep in between: %+v", got)
		}
		for what, c := range map[string]struct{ says, code string }{
			"bytes that are no text": {"\xff\xfe", CodeUpstream},
			"without end":            {strings.Repeat("x", 1<<20), CodeTooLarge},
		} {
			e.chat = func(_ context.Context, _ []backend.Message, emit func(string) error) (router.Served, error) {
				for {
					if err := emit(c.says); err != nil {
						return router.Served{}, err
					}
				}
			}
			got := g.do(app, "POST", "/v1/chat", casual, ask1)
			code := got.code()
			if code == "" {
				evs := events(t, got.body)
				code = says[ErrorBody](t, json.RawMessage(evs[len(evs)-1].data)).Code
			}
			if code != c.code {
				t.Errorf("%s: %s", what, code)
			}
		}
	})
}

// Who neither reads nor sends does not hold others up, and who leaves is not
// answered further.
func TestACallerThatIsNotThere(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ended := make(chan error, 1)
		e := &scripted{answerable: func(string, backend.Privacy, backend.Depth) error { return nil }}
		g := newGate(t, e)
		app := g.app()
		ask := func(ctx context.Context) (*http.Response, error) {
			r, _ := http.NewRequestWithContext(ctx, http.MethodPost, "https://gateway/v1/chat", strings.NewReader(ask1))
			r.Header = header(casual)
			return app.Do(r)
		}

		e.chat = func(ctx context.Context, _ []backend.Message, emit func(string) error) (router.Served, error) {
			var err error
			for err == nil {
				err = emit(strings.Repeat("x", 64<<10))
			}
			ended <- err
			return router.Served{}, err
		}
		begun := time.Now()
		resp, err := ask(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if err := <-ended; !errors.Is(err, errCaller) || time.Since(begun) > sendWithin+5*time.Second { // TLS takes five to say goodbye
			t.Errorf("a caller that does not read: %v after %s", err, time.Since(begun))
		}
		_ = resp.Body.Close()

		e.chat = func(ctx context.Context, _ []backend.Message, emit func(string) error) (router.Served, error) {
			_ = emit("x")
			<-ctx.Done()
			ended <- ctx.Err()
			return router.Served{}, ctx.Err()
		}
		ctx, leave := context.WithCancel(t.Context())
		if resp, err = ask(ctx); err != nil {
			t.Fatal(err)
		}
		go func() { _, _ = io.Copy(io.Discard, resp.Body) }()
		time.Sleep(3 * time.Minute) // longer than any deadline there is
		begun = time.Now()
		leave()
		if err := <-ended; !errors.Is(err, context.Canceled) {
			t.Errorf("it ended with %v", err)
		}
		if since := time.Since(begun); since > 0 {
			t.Errorf("the answer went on for %s", since)
		}

		// Half a body, to a call that reads it and to ones that refuse without.
		// To the first it may be a line that is slow, which is not a mistake.
		for start, want := range map[string]string{
			"/v1/chat HTTP/1.1\r\nX-Farcast-Depth: casual": CodeUnavailable,
			"/v1/chat HTTP/1.1":                            CodeBadRequest,
			"/v1/none HTTP/1.1":                            CodeUnsupported,
		} {
			raw, err := g.data.dial(t.Context(), "", "")
			if err != nil {
				t.Fatal(err)
			}
			c := tls.Client(raw, g.tls(g.leaf(elliptic.P256(), webURI)))
			begun = time.Now()
			if _, err := io.WriteString(c, "POST "+start+"\r\nHost: gateway\r\nContent-Length: 48\r\n\r\n"+ask1[:10]); err != nil {
				t.Fatal(err)
			}
			resp, err := http.ReadResponse(bufio.NewReader(c), nil)
			if took := time.Since(begun); err != nil || resp.Header.Get(HeaderCode) != want || took > sendWithin {
				t.Errorf("%s: %v, %v after %s", start, resp, err, took)
			}
			_ = raw.Close()
		}
		time.Sleep(time.Minute) // net/http lingers a moment on each
	})
}

// One application cannot take every place.
func TestThereIsRoomForOthers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := &scripted{answerable: func(string, backend.Privacy, backend.Depth) error { return nil }}
		g := newGate(t, e)
		release := make(chan struct{})
		var at atomic.Int32
		e.chat = func(context.Context, []backend.Message, func(string) error) (router.Served, error) {
			at.Add(1)
			<-release
			return router.Served{Privacy: backend.Private, Depth: backend.Casual}, nil
		}
		greedy, other := g.app(), g.client(g.data, g.leaf(elliptic.P256(), "farcast://prod/app/mail/web"))
		var wg sync.WaitGroup
		var refused, answered atomic.Int32
		for range 12 {
			wg.Go(func() {
				switch got := g.do(greedy, "POST", "/v1/chat", casual, ask1); got.code() {
				case "":
					answered.Add(1)
				case CodeUnavailable:
					refused.Add(1)
				}
			})
		}
		time.Sleep(2 * time.Second)
		if at.Load() != 8 || refused.Load() != 4 {
			t.Errorf("%d are answered and %d refused", at.Load(), refused.Load())
		}
		wg.Go(func() {
			if got := g.do(other, "POST", "/v1/chat", casual, ask1); got.code() != "" {
				t.Errorf("another application: %s", got.code())
			}
		})
		time.Sleep(2 * time.Second)
		close(release)
		wg.Wait()
		if answered.Load() != 8 || len(g.talking.all) != 0 || len(g.reading.all) != 0 {
			t.Errorf("%d answered, %d places not given back", answered.Load(), len(g.talking.all)+len(g.reading.all))
		}
	})
}

// Nor every connection: one that is open costs memory, and nothing says that
// anything is ever asked over it.
func TestConnectionsAreCounted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := newGate(t, &scripted{condition: map[backend.Depth]runtime.Condition{}})
		greedy, other := g.leaf(elliptic.P256(), webURI), g.leaf(elliptic.P256(), "farcast://prod/app/mail/web")
		// open asks once over a new connection, and keeps it.
		open := func(cert *tls.Certificate) (net.Conn, bool) {
			raw, err := g.data.dial(t.Context(), "", "")
			if err != nil {
				t.Fatal(err)
			}
			c := tls.Client(raw, g.tls(cert))
			_, _ = io.WriteString(c, "GET /v1/status HTTP/1.1\r\nHost: gateway\r\n\r\n")
			resp, err := http.ReadResponse(bufio.NewReader(c), nil)
			return raw, err == nil && resp.StatusCode == http.StatusOK
		}
		var mine []net.Conn
		for i := range connections {
			c, ok := open(greedy)
			if !ok {
				t.Fatalf("connection %d is refused", i+1)
			}
			mine = append(mine, c)
		}
		if _, ok := open(greedy); ok {
			t.Error("one more is accepted")
		}
		c, ok := open(other)
		if !ok {
			t.Error("another application is refused")
		}
		_ = c.Close()
		_ = mine[0].Close()
		time.Sleep(time.Second)
		if c, ok := open(greedy); !ok {
			t.Error("a place that was given back is refused")
		} else {
			mine[0] = c
		}
		if c, ok := open(greedy); ok {
			t.Error("a place was given back twice")
			_ = c.Close()
		}
		time.Sleep(3 * time.Minute) // longer than an idle one may stay
		for range connections {
			c, ok := open(greedy)
			if !ok {
				t.Fatal("the places of idle connections are not given back")
			}
			defer func() { _ = c.Close() }()
		}
		for _, c := range mine {
			_ = c.Close()
		}
	})
}

// A mistake in here ends one call, and what it was about stays out of the log.
func TestAPanicSaysNothing(t *testing.T) { synctest.Test(t, aPanicSaysNothing) }

func aPanicSaysNothing(t *testing.T) {
	e := &scripted{answerable: func(string, backend.Privacy, backend.Depth) error { return nil }}
	g := newGate(t, e)
	app := g.app()
	for _, v := range []any{"canary", errors.New("canary")} {
		e.chat = func(_ context.Context, m []backend.Message, emit func(string) error) (router.Served, error) {
			_ = emit("half of ")
			panic(v)
		}
		r, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://gateway/v1/chat", strings.NewReader(ask1))
		r.Header = header(casual)
		resp, err := app.Do(r)
		if err == nil {
			_, err = io.ReadAll(resp.Body)
			_ = resp.Body.Close()
		}
		if err == nil {
			t.Error("half an answer looks whole")
		}
		time.Sleep(time.Minute) // nothing goes on for the call that is over
	}
	if s := g.log.String(); !strings.Contains(s, "a call ended in a mistake") || strings.Contains(s, "canary") {
		t.Errorf("the log says %s", s)
	}
}

func TestTheKubeletIsToldTwoThings(t *testing.T) {
	e := &alive{}
	s, err := New("prod", e, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	ask := func(path string) int {
		w := &recorder{h: http.Header{}, status: http.StatusOK}
		r, _ := http.NewRequest(http.MethodGet, path, nil)
		s.Health("").Handler.ServeHTTP(w, r)
		return w.status
	}
	if ask("/readyz") != 200 || ask("/livez") != 503 || ask("/v1/status") != 404 || ask("/v1/state") != 404 {
		t.Error("a loop that stands still is alive, or more is said than asked")
	}
	e.yes = true
	if ask("/livez") != 200 {
		t.Error("a loop that runs is dead")
	}
	if _, err := New("", e, nil); err == nil {
		t.Error("a gateway of no instance was made")
	}
}

type alive struct {
	Engine
	yes bool
}

func (a *alive) Alive() bool { return a.yes }

func TestWhatIsWrongWithAKeyIsNotSaid(t *testing.T) {
	ca, err := identity.Mint("prod")
	if err != nil {
		t.Fatal(err)
	}
	cert, key, err := identity.IssueAllThingServer(ca.CACertPEM, ca.CAKeyPEM, "prod")
	if err != nil {
		t.Fatal(err)
	}
	canary := pem.EncodeToMemory(&pem.Block{Type: "CANARY PRIVATE KEY", Bytes: []byte("canary")})
	for name, m := range map[string][3][]byte{"no CA": {canary, cert, key}, "no key": {ca.CACertPEM, cert, canary}, "no certificate": {ca.CACertPEM, canary, key}} {
		if _, err := LoadTLS(m[0], m[1], m[2]); err == nil || strings.Contains(strings.ToLower(err.Error()), "canary") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// ---- the whole of it: a real engine behind the real listeners ----

type steady struct {
	mu sync.Mutex
	up map[string]bool
}

func (s *steady) Observe(_ context.Context, m string) (runtime.Observed, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return runtime.Observed{Up: s.up[m], Ready: s.up[m]}, nil
}
func (s *steady) Scale(_ context.Context, m string, up bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.up[m] = up
	return nil
}

type rich struct{}

func (rich) Status(context.Context) (kernel.Status, error) {
	now := time.Now().UTC()
	return kernel.Status{Version: kernel.StatusVersion, At: now, IntervalSeconds: 30, Level: "ok", Enforcing: true, LimitUSD: 1000,
		PeriodStart: now.AddDate(0, 0, -1), PeriodEnd: now.AddDate(0, 0, 29)}, nil
}

// A day on an instance, seen by an application and the operator. The canary is
// in everything they write and in the names they chose, and never in the log.
func TestADayFromOutside(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const canary = "canary"
		m := &memstore.Store{}
		records := store.NewRecords(m)
		if err := records.SaveTask(t.Context(), store.Ref{Owner: "app/canary-ns/web", Task: "canary-triage"},
			store.Task{Depth: backend.Casual, Every: "1h", Zone: "UTC", CeilingMinutes: 5}); err != nil {
			t.Fatal(err)
		}
		model := &fake.Backend{Model: "small", Where: backend.Private, Deep: backend.Casual, Takes: time.Minute,
			Reply: func(backend.Request) ([]string, error) { return []string{"the ", canary}, nil }}
		r, err := router.New(policy.Policy{}, []backend.Backend{model}, nil)
		if err != nil {
			t.Fatal(err)
		}
		logs := &lines{}
		e, err := runtime.New(runtime.Config{Instance: "prod", Measured: schedule.Assumed, Router: r, Records: records, Meter: rich{},
			Models: &steady{up: map[string]bool{}}, Log: slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
			Catalog: catalog.Catalog{Models: []catalog.Model{{Name: "small", Class: pricing.ClassL4, GPUs: 1, GPUMemGiB: 24, CPUMilli: 3500, MemMiB: 12 << 10}},
				Depths: map[backend.Depth]string{backend.Casual: "small"}}})
		if err != nil {
			t.Fatal(err)
		}
		ctx, stop := context.WithCancel(t.Context())
		over := make(chan struct{})
		go func() { defer close(over); e.Run(ctx) }()
		defer func() { stop(); <-over }()
		g := newGate(t, e)
		app, operator := g.client(g.data, g.leaf(elliptic.P256(), "farcast://prod/app/canary-ns/web")), g.operator()
		time.Sleep(time.Minute)

		say := `{"messages":[{"role":"user","content":"canary"}]}`
		if got := g.do(app, "POST", "/v1/chat", casual, say); got.code() != CodeAsleep || got.header.Get(HeaderRetryAfter) != "" {
			t.Errorf("a chat with nothing planned: %+v", got)
		}
		if got := g.do(app, "POST", "/v1/chat", map[string]string{HeaderDepth: "deep", HeaderPrivacy: "external"}, say); got.code() != CodeRefused {
			t.Errorf("a chat nothing serves: %+v", got)
		}
		if got := g.do(app, "POST", "/v1/tasks/canary-other/work", nil, say); got.code() != CodeUndeclared {
			t.Errorf("a task nobody declared: %+v", got)
		}
		got := g.do(app, "POST", "/v1/tasks/canary-triage/work", nil, say)
		id := says[AcceptedBody](t, json.RawMessage(got.body)).ID
		if got.status != http.StatusCreated || !workID.MatchString(id) {
			t.Fatalf("%+v", got)
		}
		if got := g.do(app, "GET", "/v1/work/"+id, nil, ""); got.code() != CodePending || got.header.Get(HeaderRetryAfter) == "" {
			t.Errorf("before its slot: %+v", got)
		}

		// The operator asks for a price, takes it, and sees it all.
		task := control.Task{Name: "canary-brief", Depth: backend.Casual, Every: "day", At: "07:00", Zone: "UTC", CeilingMinutes: 5, Prompt: canary}
		body, _ := json.Marshal(task)
		q := says[control.Quote](t, json.RawMessage(g.do(operator, "POST", control.PathQuote, nil, string(body)).body))
		if q.Refused != "" || q.AddsUSD <= 0 {
			t.Fatalf("the quote is %+v", q)
		}
		cheap, _ := json.Marshal(control.AddTask{Task: task, AddsUSD: q.AddsUSD / 2, MonthUSD: q.MonthUSD})
		if got := g.do(operator, "PUT", control.PathTasks+"/canary-brief", nil, string(cheap)); got.code() != control.CodeDearer || got.status != http.StatusConflict {
			t.Errorf("at half the price: %+v", got)
		}
		add, _ := json.Marshal(control.AddTask{Task: task, AddsUSD: q.AddsUSD, MonthUSD: q.MonthUSD})
		if got := g.do(operator, "PUT", control.PathTasks+"/canary-else", nil, string(add)); got.code() != CodeBadRequest {
			t.Errorf("under another name: %+v", got)
		}
		if got := g.do(operator, "PUT", control.PathTasks+"/canary-brief", nil, strings.Replace(string(add), `"zone"`, `"zona"`, 1)); got.code() != CodeBadRequest {
			t.Errorf("with a field nobody knows: %+v", got)
		}
		if got := g.do(operator, "PUT", control.PathTasks+"/canary-brief", nil, string(add)); got.status/100 != 2 {
			t.Errorf("at the price: %+v", got)
		}
		for path, holds := range map[string]string{control.PathState: "canary-triage", control.PathTasks: "canary-brief"} {
			if got := g.do(operator, "GET", path, nil, ""); got.status != 200 || !strings.Contains(got.body, holds) || strings.Contains(got.body, `"prompt":"canary"`) {
				t.Errorf("%s: %+v", path, got)
			}
		}
		if got := g.do(operator, "PUT", control.PathHold, nil, ""); got.status != http.StatusNoContent {
			t.Errorf("hold: %+v", got)
		}
		if got := g.do(app, "GET", "/v1/status", nil, ""); !strings.Contains(got.body, `"hold":"operator"`) {
			t.Errorf("the status of a held instance is %s", got.body)
		}
		if got := g.do(operator, "DELETE", control.PathHold, nil, ""); got.status != http.StatusNoContent {
			t.Errorf("release: %+v", got)
		}

		// The first window, and a chat in it.
		for !strings.Contains(g.do(app, "GET", "/v1/status", nil, "").body, StateReady) {
			time.Sleep(time.Second)
			if time.Now().Hour() > 3 {
				t.Fatal("no window opened")
			}
		}
		if got := g.do(app, "POST", "/v1/chat", casual, say); got.status != 200 || !strings.HasSuffix(got.body, "event: done\ndata: {\"served\":\"private\",\"depth\":\"casual\",\"usage\":{\"input_tokens\":7,\"output_tokens\":2}}\n\n") {
			t.Errorf("a chat while it is up: %+v", got)
		}
		m.Fail(store.ErrSealed)
		time.Sleep(time.Minute)
		if got := g.do(app, "GET", "/v1/work/"+id, nil, ""); got.code() != CodeSealed {
			t.Errorf("sealed: %+v", got)
		}
		m.Fail(nil)
		time.Sleep(2 * time.Hour)
		if got := g.do(app, "GET", "/v1/work/"+id, nil, ""); got.status != 200 || says[ResultBody](t, json.RawMessage(got.body)).Content != "the canary" {
			t.Errorf("the answer: %+v", got)
		}
		time.Sleep(time.Until(time.Date(2000, 1, 1, 9, 0, 0, 0, time.UTC)))
		as := says[control.Answers](t, json.RawMessage(g.do(operator, "GET", control.PathTasks+"/canary-brief"+control.PathAnswers, nil, "").body))
		if len(as.Answers) != 1 || as.Answers[0].Content != "the canary" || as.Task.Prompt != canary {
			t.Errorf("the operator's answers: %+v", as)
		}
		if got := g.do(operator, "DELETE", control.PathTasks+"/canary-brief", nil, ""); got.status != http.StatusNoContent {
			t.Errorf("remove: %+v", got)
		}
		if got := g.do(operator, "DELETE", control.PathTasks+"/canary-brief", nil, ""); got.status != http.StatusNotFound || got.code() != control.CodeNotFound {
			t.Errorf("remove again: %+v", got)
		}
		if got := g.do(app, "DELETE", "/v1/work/"+id, nil, ""); got.status != http.StatusNoContent {
			t.Errorf("cancel: %+v", got)
		}
		if s := logs.String() + g.log.String(); s == "" || strings.Contains(s, canary) {
			t.Errorf("the log says %s", s)
		}
	})
}
