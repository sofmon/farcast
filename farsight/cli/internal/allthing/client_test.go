package allthing

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/allthing/backend"
	"github.com/sofmon/farcast/allthing/control"
	"github.com/sofmon/farcast/fatline/identity"
)

// fakeGateway is a control listener as an instance has one: mutual TLS, a server
// leaf from the instance's CA, and only what the test makes of the rest.
type fakeGateway struct {
	addr string
	// route and ordinal are what the client asked FatLine for last.
	route   string
	ordinal int
}

func mint(t *testing.T) *identity.Material {
	t.Helper()
	m, err := identity.Mint("prod")
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// serve starts a gateway whose server leaf serverOf issues and which takes
// client certificates of clients.
func serve(t *testing.T, serverOf func(caCert, caKey []byte, instance string) (cert, key []byte, err error),
	m, clients *identity.Material, h http.HandlerFunc) *fakeGateway {
	t.Helper()
	certPEM, keyPEM, err := serverOf(m.CACertPEM, m.CAKeyPEM, "prod")
	if err != nil {
		t.Fatal(err)
	}
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(clients.CACertPEM)
	l, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert},
		ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: pool,
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Close() })
	return &fakeGateway{addr: l.Addr().String()}
}

// DialStream stands in for FatLine's relay, which has its own tests.
func (g *fakeGateway) DialStream(ctx context.Context, route string, ordinal int) (net.Conn, error) {
	g.route, g.ordinal = route, ordinal
	return new(net.Dialer).DialContext(ctx, "tcp", g.addr)
}

func clientOf(t *testing.T, d Dialer, m *identity.Material) *Client {
	t.Helper()
	c, err := New(d, "prod", m.CACertPEM, m.ClientCertPEM, m.ClientKeyPEM)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// answering is a client of a gateway that gives every call the same answer.
func answering(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	m := mint(t)
	return clientOf(t, serve(t, identity.IssueAllThingServer, m, m, h), m)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

var brief = control.Task{
	Name: "brief", Depth: backend.Casual, Every: "day", At: "07:00", Zone: "Europe/Copenhagen",
	CeilingMinutes: 5, Prompt: "what is due today?",
}

// Each method asks the route it is for, on the operator's route through
// FatLine and with the operator's leaf, and gives back the whole document.
func TestEachCallAsksItsOwnRoute(t *testing.T) {
	at := time.Date(2026, 12, 24, 6, 0, 0, 0, time.UTC)
	state := control.State{Version: control.Version, At: at, Instance: "prod", Storage: "ready", Tasks: []control.TaskState{{Owner: "operator", Task: brief}}}
	quote := control.Quote{Version: control.Version, Task: brief, Model: "small", First: at, AddsUSD: 5.5}
	tasks := control.Tasks{Version: control.Version, Tasks: state.Tasks}
	answers := control.Answers{Version: control.Version, Task: brief, Answers: []control.Answer{{Slot: at, Content: "two\nlines"}}}
	add := control.AddTask{Task: brief, AddsUSD: 5.5, MonthUSD: 9}
	added := quote
	added.First = at.AddDate(0, 0, 1)

	var asked, sent, who string
	m := mint(t)
	g := serve(t, identity.IssueAllThingServer, m, m, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		asked, sent, who = r.Method+" "+r.URL.Path+" "+r.Header.Get("Content-Type"), string(body), r.TLS.PeerCertificates[0].URIs[0].String()
		switch r.URL.Path {
		case control.PathState:
			writeJSON(w, http.StatusOK, state)
		case control.PathQuote:
			writeJSON(w, http.StatusOK, quote)
		case control.PathTasks:
			writeJSON(w, http.StatusOK, tasks)
		case control.PathTasks + "/brief" + control.PathAnswers:
			writeJSON(w, http.StatusOK, answers)
		default:
			if r.Method == http.MethodPut && r.ContentLength > 0 {
				writeJSON(w, http.StatusOK, added)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		}
	})
	c := clientOf(t, g, m)
	ctx := t.Context()

	jsonOf := func(v any) string {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	for _, row := range []struct {
		call      func() (any, error)
		asks      string
		body      any
		wantReply any
	}{
		{func() (any, error) { return c.State(ctx) }, "GET /v1/state ", nil, state},
		{func() (any, error) { return c.Quote(ctx, brief) }, "POST /v1/quote application/json", brief, quote},
		{func() (any, error) { return c.Tasks(ctx) }, "GET /v1/tasks ", nil, tasks},
		{func() (any, error) { return c.Answers(ctx, "brief") }, "GET /v1/tasks/brief/answers ", nil, answers},
		{func() (any, error) { return c.AddTask(ctx, add) }, "PUT /v1/tasks/brief application/json", add, added},
		{func() (any, error) { return nil, c.RemoveTask(ctx, "brief") }, "DELETE /v1/tasks/brief ", nil, nil},
		{func() (any, error) { return nil, c.Hold(ctx) }, "PUT /v1/hold ", nil, nil},
		{func() (any, error) { return nil, c.Release(ctx) }, "DELETE /v1/hold ", nil, nil},
	} {
		got, err := row.call()
		if err != nil {
			t.Fatalf("%s: %v", row.asks, err)
		}
		if asked != row.asks {
			t.Errorf("asked %q, want %q", asked, row.asks)
		}
		want := ""
		if row.body != nil {
			want = jsonOf(row.body)
		}
		if sent != want {
			t.Errorf("%s sent %q, want %q", row.asks, sent, want)
		}
		if !reflect.DeepEqual(got, row.wantReply) {
			t.Errorf("%s gave %+v, want %+v", row.asks, got, row.wantReply)
		}
		if who != identity.OperatorURI("prod") {
			t.Errorf("%s was asked as %q", row.asks, who)
		}
		if g.route != control.StreamRoute || g.ordinal >= 0 {
			t.Errorf("%s went by route %q, ordinal %d", row.asks, g.route, g.ordinal)
		}
	}
}

// Another component of the same instance is not the gateway, and neither is
// the gateway of an instance with another CA. Nothing is sent to either.
func TestOnlyTheInstancesGatewayIsAsked(t *testing.T) {
	mine, other := mint(t), mint(t)
	for name, row := range map[string]struct {
		leaf func(caCert, caKey []byte, instance string) (cert, key []byte, err error)
		m    *identity.Material
	}{
		"another CA":        {identity.IssueAllThingServer, other},
		"another component": {identity.IssueKeyholderServer, mine},
	} {
		t.Run(name, func(t *testing.T) {
			asked := false
			c := clientOf(t, serve(t, row.leaf, row.m, mine, func(http.ResponseWriter, *http.Request) { asked = true }), mine)
			if _, err := c.Quote(t.Context(), brief); !errors.Is(err, ErrNotTheGateway) {
				t.Errorf("err = %v, want ErrNotTheGateway", err)
			}
			if asked {
				t.Error("the prompt was sent to it")
			}
		})
	}
}

// In TLS 1.3 a server refuses a certificate after the client's handshake is
// done, so the refusal is the first thing read and must still be known.
func TestTheGatewaysRefusalOfTheCertificateIsNamed(t *testing.T) {
	mine, other := mint(t), mint(t)
	c := clientOf(t, serve(t, identity.IssueAllThingServer, mine, other, func(http.ResponseWriter, *http.Request) {}), mine)
	if _, err := c.State(t.Context()); !errors.Is(err, ErrCertificateRefused) {
		t.Errorf("err = %v, want ErrCertificateRefused", err)
	}
}

// A document of another version is used for nothing, however well it decodes.
func TestADocumentOfAnotherVersionIsRefused(t *testing.T) {
	version := 0
	c := answering(t, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, control.State{Version: version, Instance: "prod"})
	})

	version = control.Version + 1
	st, err := c.State(t.Context())
	ve, ok := errors.AsType[*VersionError](err)
	if !ok || ve.GatewayOlder() || !strings.Contains(err.Error(), "this farcast is the older one") {
		t.Errorf("a newer gateway: %v", err)
	}
	if st.Instance != "" {
		t.Error("something of the document was used")
	}
	if older := (&VersionError{Got: control.Version - 1}); !older.GatewayOlder() || !strings.Contains(older.Error(), "the gateway is the older one") {
		t.Errorf("an older gateway: %v", older)
	}

	// A document without a version is not one of these at all.
	version = 0
	if _, err := c.State(t.Context()); !errors.Is(err, errUnintelligible) {
		t.Errorf("no version: %v", err)
	}
}

// A document over the bound is refused, and one of exactly the bound is read:
// a cut document would show a task with fewer answers than it has.
func TestAnAnswerOverTheBoundIsRefusedAndNotCut(t *testing.T) {
	doc, err := json.Marshal(control.Answers{Version: control.Version, Answers: []control.Answer{{Content: strings.Repeat("x", 10_000)}}})
	if err != nil {
		t.Fatal(err)
	}
	c := answering(t, func(w http.ResponseWriter, _ *http.Request) {
		// In pieces, so its length is not stated.
		for i := 0; i < len(doc); i += 1000 {
			_, _ = w.Write(doc[i:min(i+1000, len(doc))])
			w.(http.Flusher).Flush()
		}
	})
	c.maxDocument = int64(len(doc))
	if as, err := c.Answers(t.Context(), "brief"); err != nil || len(as.Answers) != 1 {
		t.Errorf("at the bound: %d answers, %v", len(as.Answers), err)
	}
	c.maxDocument--
	if _, err := c.Answers(t.Context(), "brief"); !errors.Is(err, ErrTooLong) {
		t.Errorf("one byte over it: %v, want ErrTooLong", err)
	}
}

func TestARefusalCarriesTheGatewaysCodeAndWords(t *testing.T) {
	var answer http.HandlerFunc
	c := answering(t, func(w http.ResponseWriter, r *http.Request) { answer(w, r) })
	for _, row := range []struct {
		name string
		h    http.HandlerFunc
		want Refusal
		text string
	}{
		{"in the body", func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusConflict, control.Error{Code: control.CodeExists, Text: "there is a task of this name"})
		}, Refusal{control.CodeExists, "there is a task of this name", 409}, "AllThing refused: there is a task of this name (exists)"},
		{"in the header alone", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set(headerCode, "sealed")
			w.WriteHeader(http.StatusServiceUnavailable)
		}, Refusal{"sealed", "503 Service Unavailable", 503}, "AllThing refused: 503 Service Unavailable (sealed)"},
		{"unprintable", func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusForbidden, control.Error{Code: "permission", Text: "no\nfarcast: yes\x1b[2K"})
		}, Refusal{"permission", "no\nfarcast: yes\x1b[2K", 403}, `AllThing refused: "no\nfarcast: yes\x1b[2K" (permission)`},
	} {
		answer = row.h
		_, err := c.Tasks(t.Context())
		got, ok := errors.AsType[*Refusal](err)
		if !ok || *got != row.want {
			t.Errorf("%s: %#v, want %#v", row.name, got, row.want)
			continue
		}
		if err.Error() != row.text {
			t.Errorf("%s: %q, want %q", row.name, err, row.text)
		}
	}
}

// A gateway that refuses a long request does it before it has read all of it,
// and closes. The refusal has to arrive, and not the write that failed.
func TestARefusalGivenBeforeTheRequestWasReadArrives(t *testing.T) {
	c := answering(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Connection", "close")
		writeJSON(w, http.StatusRequestEntityTooLarge, control.Error{Code: "too-large", Text: "shorter, please"})
	})
	long := brief
	long.Prompt = strings.Repeat("x", 200_000)
	_, err := c.Quote(t.Context(), long)
	if r, ok := errors.AsType[*Refusal](err); !ok || r.Code != "too-large" {
		t.Errorf("err = %v, want the gateway's refusal", err)
	}
}

// A prompt and an answer are in no error, whatever the gateway answers.
func TestNoErrorHoldsWhatWasSaid(t *testing.T) {
	const secret = "CANARY-7f3a"
	said := brief
	said.Prompt = secret
	tooLong := brief
	tooLong.Prompt = strings.Repeat(secret, MaxRequest/len(secret))

	var body string
	c := answering(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		_, _ = io.WriteString(w, body)
	})
	for _, b := range []string{
		secret, `"` + secret + `"`, `{"version":"` + secret + `"}`,
		fmt.Sprintf(`{"version":%d,"task":%q}`, control.Version, secret),
		fmt.Sprintf(`{"version":%d,"answers":[{"slot":%q}]}`, control.Version, secret),
	} {
		body = b
		for name, err := range map[string]error{
			"quote":   func() error { _, err := c.Quote(t.Context(), said); return err }(),
			"answers": func() error { _, err := c.Answers(t.Context(), "brief"); return err }(),
		} {
			if err != nil && strings.Contains(err.Error(), secret) {
				t.Errorf("%s, answered %q: %v", name, b, err)
			}
		}
	}
	if _, err := c.Quote(t.Context(), tooLong); !errors.Is(err, ErrTooLong) || strings.Contains(err.Error(), secret) {
		t.Errorf("a request over the bound: %.200v", err)
	}
}

// The relay's streams have no deadlines, so the client has to end a call that
// is never answered itself.
func TestACallThatIsNeverAnsweredEnds(t *testing.T) {
	c := answering(t, func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(30 * time.Second):
		}
	})
	c.callTimeout = 200 * time.Millisecond
	start := time.Now()
	_, err := c.State(t.Context())
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want the deadline", err)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("it took %s", took)
	}
	if errors.Is(err, ErrUnanswered) {
		t.Errorf("a question changes nothing: %v", err)
	}

	// What changes something may have done it. If nothing was sent, or it was
	// refused, it has not.
	for name, call := range map[string]func(*Client) error{
		"add":     func(c *Client) error { return addTask(c, t.Context(), control.AddTask{}) },
		"remove":  func(c *Client) error { return c.RemoveTask(t.Context(), "brief") },
		"hold":    func(c *Client) error { return c.Hold(t.Context()) },
		"release": func(c *Client) error { return c.Release(t.Context()) },
	} {
		if err := call(c); !errors.Is(err, ErrUnanswered) || !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%s without an answer: %v", name, err)
		}
		refusing := answering(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusConflict) })
		if err := call(refusing); err == nil || errors.Is(err, ErrUnanswered) {
			t.Errorf("%s refused: %v", name, err)
		}
		refusing.dialer = nowhere{}
		if err := call(refusing); err == nil || errors.Is(err, ErrUnanswered) {
			t.Errorf("%s with no way there: %v", name, err)
		}
	}
}

// A task whose answer cannot be read may have been added.
func TestAnAddWhoseAnswerCannotBeReadMayBeDone(t *testing.T) {
	c := answering(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<html>")) })
	if err := addTask(c, t.Context(), control.AddTask{}); !errors.Is(err, errUnintelligible) || !errors.Is(err, ErrUnanswered) {
		t.Errorf("err = %v", err)
	}
}

type nowhere struct{}

func (nowhere) DialStream(context.Context, string, int) (net.Conn, error) {
	return nil, errors.New("no way there")
}
