package farcast

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const aiTestLeaf = "farcast://p60/app/mail/triage"

// fakeGateway stands in for AllThing: a TLS listener that, like the real one,
// admits nobody without a leaf from the instance's CA.
type fakeGateway struct {
	srv       *httptest.Server
	ca        *testCA
	cert, key []byte
}

func newFakeGateway(t *testing.T, handler http.HandlerFunc) *fakeGateway {
	t.Helper()
	g := &fakeGateway{ca: newTestCA(t)}
	g.cert, g.key = g.ca.client(t, aiTestLeaf)
	g.srv = httptest.NewUnstartedServer(handler)
	g.srv.TLS = g.tls(t)
	g.srv.StartTLS()
	t.Cleanup(g.srv.Close)
	return g
}

func (g *fakeGateway) tls(t *testing.T) *tls.Config {
	pool := x509.NewCertPool()
	pool.AddCert(g.ca.cert)
	return &tls.Config{
		Certificates: []tls.Certificate{g.ca.server(t, "p60.allthing.farcast")},
		ClientAuth:   tls.RequireAndVerifyClientCert,
		ClientCAs:    pool,
		MinVersion:   tls.VersionTLS13,
	}
}

func (g *fakeGateway) client(t *testing.T) *aiClient {
	t.Helper()
	c, err := newAIClient(g.srv.URL, g.ca.pem, "p60.allthing.farcast", g.cert, g.key)
	if err != nil {
		t.Fatalf("newAIClient: %v", err)
	}
	return c
}

func askCasual(content string) ChatRequest {
	return ChatRequest{Depth: Casual, Messages: []Message{{Role: RoleUser, Content: content}}}
}

const doneEvent = "event: done\ndata: {\"served\":\"private\",\"depth\":\"casual\",\"usage\":{\"input_tokens\":1,\"output_tokens\":2}}\n\n"

func deltaEvent(s string) string {
	b, _ := json.Marshal(aiDeltaBody{Content: s})
	return "event: delta\ndata: " + string(b) + "\n\n"
}

func streamOf(events ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		for _, e := range events {
			_, _ = io.WriteString(w, e)
		}
	}
}

// ---- the shared fixtures ---------------------------------------------------------

const aiFixtures = "../../allthing/docs/wire-fixtures.json"

type aiExchange struct {
	Name string `json:"name"`
	Call struct {
		Op       string          `json:"op"`
		Privacy  string          `json:"privacy"`
		Depth    string          `json:"depth"`
		Task     string          `json:"task"`
		ID       string          `json:"id"`
		Messages []aiMessageBody `json:"messages"`
	} `json:"call"`
	Request struct {
		Method  string            `json:"method"`
		Path    string            `json:"path"`
		Headers map[string]string `json:"headers"`
		Body    any               `json:"body"`
	} `json:"request"`
	Response struct {
		Status  int               `json:"status"`
		Headers map[string]string `json:"headers"`
		Body    json.RawMessage   `json:"body"`
		Stream  string            `json:"stream"`
	} `json:"response"`
	Outcome json.RawMessage `json:"outcome"`
}

// aiSentinelNames is written out rather than taken from aiErrors: the fixtures
// say which error an application must see, and this is what the names mean.
var aiSentinelNames = map[error]string{
	ErrAIStarting: "ErrAIStarting", ErrAIAsleep: "ErrAIAsleep", ErrAIPending: "ErrAIPending",
	ErrAIHeld: "ErrAIHeld", ErrAIRefused: "ErrAIRefused", ErrAIFailed: "ErrAIFailed",
	ErrAIGone: "ErrAIGone", ErrAIBadRequest: "ErrAIBadRequest", ErrAIUnavailable: "ErrAIUnavailable",
	ErrPermission: "ErrPermission", ErrTooLarge: "ErrTooLarge", ErrStorageSealed: "ErrStorageSealed",
	ErrNotImplemented: "ErrNotImplemented",
}

// outcomeOf writes what a call returned in the fixtures' words. Every sentinel
// the error matches is named, so an error that is two things at once shows.
func outcomeOf(v map[string]any, err error) map[string]any {
	if err == nil {
		return v
	}
	var names []string
	for sentinel, name := range aiSentinelNames {
		if errors.Is(err, sentinel) {
			names = append(names, name)
		}
	}
	out := map[string]any{"error": strings.Join(names, "+")}
	if wait, ok := AIRetryAfter(err); ok {
		out["retry_after"] = wait.Seconds()
	}
	return out
}

func answerOf(r ChatResponse) map[string]any {
	return map[string]any{
		"content": r.Content, "served": string(r.Served), "depth": string(r.Depth),
		"usage": map[string]any{"input_tokens": float64(r.Usage.InputTokens), "output_tokens": float64(r.Usage.OutputTokens)},
	}
}

// Every exchange in allthing/docs/wire-fixtures.json, played against this SDK:
// the request must be the one written there, and the application must see the
// outcome written there. The gateway is tested against the same file.
func TestAIFixtures(t *testing.T) {
	raw, err := os.ReadFile(aiFixtures)
	if err != nil {
		if _, serr := os.Stat("../../allthing"); os.IsNotExist(serr) {
			t.Skip("the SDK was fetched on its own; the fixtures are in the FarCast repository")
		}
		t.Fatal(err)
	}
	var doc struct {
		Exchanges []aiExchange `json:"exchanges"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Exchanges) == 0 {
		t.Fatal("no exchanges")
	}

	for _, x := range doc.Exchanges {
		t.Run(x.Name, func(t *testing.T) {
			asked := 0
			g := newFakeGateway(t, func(w http.ResponseWriter, r *http.Request) {
				asked++
				if r.Method != x.Request.Method || r.URL.Path != x.Request.Path {
					t.Errorf("asked %s %s, want %s %s", r.Method, r.URL.Path, x.Request.Method, x.Request.Path)
				}
				for k, want := range x.Request.Headers {
					if got := r.Header.Values(k); len(got) != 1 || got[0] != want {
						t.Errorf("header %s = %q, want %q once", k, got, want)
					}
				}
				sent, _ := io.ReadAll(r.Body)
				if x.Request.Body == nil {
					if len(sent) != 0 {
						t.Errorf("a body was sent where none belongs: %s", sent)
					}
				} else {
					var got any
					if err := json.Unmarshal(sent, &got); err != nil || !reflect.DeepEqual(got, x.Request.Body) {
						t.Errorf("sent %s, want %v", sent, x.Request.Body)
					}
				}
				for k, v := range x.Response.Headers {
					w.Header().Set(k, v)
				}
				w.WriteHeader(x.Response.Status)
				if x.Response.Body != nil {
					_, _ = w.Write(x.Response.Body)
				}
				_, _ = io.WriteString(w, x.Response.Stream)
			})
			c := g.client(t)
			ctx := t.Context()

			messages := make([]Message, len(x.Call.Messages))
			for i, m := range x.Call.Messages {
				messages[i] = Message{Role: Role(m.Role), Content: m.Content}
			}
			var got map[string]any
			switch x.Call.Op {
			case "chat":
				r, err := c.Chat(ctx, ChatRequest{Privacy: Privacy(x.Call.Privacy), Depth: Depth(x.Call.Depth), Messages: messages})
				if err != nil && r != (ChatResponse{}) {
					t.Errorf("an error came with an answer: %+v", r)
				}
				got = outcomeOf(map[string]any{"answer": answerOf(r)}, err)
			case "submit":
				id, err := c.Submit(ctx, WorkRequest{Task: x.Call.Task, Messages: messages})
				got = outcomeOf(map[string]any{"id": string(id)}, err)
			case "result":
				r, err := c.Result(ctx, WorkID(x.Call.ID))
				a := answerOf(r.ChatResponse)
				a["answered_at"] = r.AnsweredAt.Format(time.RFC3339)
				got = outcomeOf(map[string]any{"answer": a}, err)
			case "cancel":
				got = outcomeOf(map[string]any{}, c.Cancel(ctx, WorkID(x.Call.ID)))
			case "status":
				st, err := c.Status(ctx)
				depths := map[string]any{}
				for d, s := range st.Depths {
					m := map[string]any{"private": string(s.Private), "external": s.External}
					if s.Hold != HoldNone {
						m["hold"] = string(s.Hold)
					}
					depths[string(d)] = m
				}
				got = outcomeOf(map[string]any{"status": depths}, err)
			default:
				t.Fatalf("unknown operation %q", x.Call.Op)
			}

			var want map[string]any
			if err := json.Unmarshal(x.Outcome, &want); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("the application saw %v\nwant %v", got, want)
			}
			if asked != 1 {
				t.Errorf("the gateway was asked %d times; an answer is never retried", asked)
			}
		})
	}
}

// ---- classification --------------------------------------------------------------

func TestAIErrorMappingIsTotal(t *testing.T) {
	for _, code := range []string{"", "upstream", "Starting", "not-implemented", "sealed "} {
		if err := aiSentinel(code); err != ErrAIUnavailable {
			t.Errorf("aiSentinel(%q) = %v, want ErrAIUnavailable", code, err)
		}
	}
	// "Stop waiting" and "ask again" must stay apart: see ErrAIFailed.
	if errors.Is(aiSentinel(AICodeFailed), ErrAIUnavailable) || errors.Is(aiSentinel(AICodeGone), ErrAIUnavailable) {
		t.Error("a final answer reads as an outage")
	}
}

func TestAIRetryAfter(t *testing.T) {
	for v, want := range map[string]time.Duration{"0": 0, "90": 90 * time.Second, " 7 ": 7 * time.Second} {
		if got, ok := parseRetryAfter(v); !ok || got != want {
			t.Errorf("parseRetryAfter(%q) = %v, %v", v, got, ok)
		}
	}
	for _, v := range []string{"", "-1", "1.5", "soon", "Tue, 22 Dec 2026 07:00:00 GMT", "99999999999999999999"} {
		if got, ok := parseRetryAfter(v); ok {
			t.Errorf("parseRetryAfter(%q) = %v; want unknown", v, got)
		}
	}
	if _, ok := AIRetryAfter(ErrAIAsleep); ok {
		t.Error("a bare sentinel knows no time")
	}
	wrapped := fmt.Errorf("triage: %w", &aiFailure{sentinel: ErrAIAsleep, retryAfter: time.Hour, retryKnown: true})
	if got, ok := AIRetryAfter(wrapped); !ok || got != time.Hour {
		t.Errorf("AIRetryAfter through a wrap = %v, %v", got, ok)
	}
}

// The gateway's words end up in an application's log, so they are kept to one
// short printable line whatever arrives.
func TestAIDetailIsOneShortLine(t *testing.T) {
	got := aiDetail("two\nlines\x1b[31m and\x00 more " + strings.Repeat("é", 500))
	if strings.ContainsAny(got, "\n\x1b\x00") {
		t.Errorf("control characters survived: %q", got)
	}
	if n := len([]rune(got)); n > 201 {
		t.Errorf("%d characters", n)
	}
}

// The same where the words arrive: in a refusal, and in the middle of a stream.
func TestTheGatewaysWordsAreOneShortLine(t *testing.T) {
	body, _ := json.Marshal(aiErrorBody{Code: AICodeHeld, Message: "two\nlines\x1b[31m " + strings.Repeat("x", 500)})
	for name, handler := range map[string]http.HandlerFunc{
		"a refusal": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set(headerCode, AICodeHeld)
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write(body)
		},
		"an error event": streamOf("event: error\ndata: " + string(body) + "\n\n"),
	} {
		_, err := newFakeGateway(t, handler).client(t).Chat(t.Context(), askCasual("?"))
		if !errors.Is(err, ErrAIHeld) {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if msg := err.Error(); !strings.Contains(msg, "two") || strings.ContainsAny(msg, "\n\x1b") || len(msg) > 300 {
			t.Errorf("%s reads %q", name, msg)
		}
	}
}

// ---- streaming -------------------------------------------------------------------

func TestChatStreamYieldsPiecesThenItsSummary(t *testing.T) {
	g := newFakeGateway(t, streamOf(deltaEvent("one "), deltaEvent(""), deltaEvent("two\n"), doneEvent))
	s, err := g.client(t).ChatStream(t.Context(), askCasual("count"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := StreamSummaryOf(s); err == nil {
		t.Error("the summary was given before the answer was complete")
	}
	var pieces []string
	for {
		p, err := s.Recv()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		pieces = append(pieces, p)
	}
	if !reflect.DeepEqual(pieces, []string{"one ", "two\n"}) {
		t.Errorf("pieces = %q", pieces)
	}
	sum, err := StreamSummaryOf(s)
	if want := (StreamSummary{Served: Private, Depth: Casual, Usage: Usage{1, 2}}); err != nil || sum != want {
		t.Errorf("summary = %+v, %v", sum, err)
	}
	if err := s.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
	if _, err := s.Recv(); err != io.EOF {
		t.Errorf("Recv after the end = %v, want io.EOF again", err)
	}
}

// A stream that fails keeps failing, in the same words, and never turns into a
// complete one.
func TestABrokenStreamStaysBroken(t *testing.T) {
	g := newFakeGateway(t, streamOf(deltaEvent("half an ans")))
	s, err := g.client(t).ChatStream(t.Context(), askCasual("?"))
	if err != nil {
		t.Fatal(err)
	}
	if p, err := s.Recv(); p != "half an ans" || err != nil {
		t.Fatalf("Recv = %q, %v", p, err)
	}
	for range 3 {
		if p, err := s.Recv(); p != "" || !errors.Is(err, ErrAIUnavailable) || errors.Is(err, io.EOF) {
			t.Fatalf("Recv = %q, %v; want ErrAIUnavailable", p, err)
		}
	}
	if _, err := StreamSummaryOf(s); !errors.Is(err, ErrAIUnavailable) {
		t.Errorf("summary of a broken stream: %v", err)
	}
}

// Events of any size up to the limit arrive whole; above it the stream ends
// instead of growing.
func TestEventSizeIsBounded(t *testing.T) {
	big := strings.Repeat("x", 300<<10)
	g := newFakeGateway(t, streamOf(deltaEvent(big), doneEvent))
	r, err := g.client(t).Chat(t.Context(), askCasual("?"))
	if err != nil || r.Content != big {
		t.Errorf("a large event: %d bytes, %v", len(r.Content), err)
	}

	for name, flood := range map[string]string{
		"one endless line":  "data: " + strings.Repeat("x", maxAIEvent),
		"many short lines":  strings.Repeat("data: x\n", maxAIEvent/8+1),
		"only comments":     strings.Repeat(": x\n", maxAIEvent/4+1),
		"only empty values": strings.Repeat("data\n", maxAIEvent/5+1),
	} {
		g := newFakeGateway(t, streamOf(flood, doneEvent))
		if _, err := g.client(t).Chat(t.Context(), askCasual("?")); !errors.Is(err, ErrAIUnavailable) {
			t.Errorf("%s: %v, want ErrAIUnavailable", name, err)
		}
	}
}

func TestChatRefusesToHoldAnEndlessAnswer(t *testing.T) {
	piece := deltaEvent(strings.Repeat("x", 512<<10))
	g := newFakeGateway(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		for {
			if _, err := io.WriteString(w, piece); err != nil {
				return
			}
		}
	})
	if r, err := g.client(t).Chat(t.Context(), askCasual("?")); !errors.Is(err, ErrAIUnavailable) || r.Content != "" {
		t.Errorf("%d bytes, %v", len(r.Content), err)
	}
}

// Silence ends a stream. A slow application does not: the clock runs only
// while Recv waits.
func TestASilentStreamIsGivenUp(t *testing.T) {
	more, release := make(chan struct{}), make(chan struct{})
	g := newFakeGateway(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.(http.Flusher).Flush()
		// Each piece is written only when the application asks for it. One
		// that had already arrived would hide a clock that ran too long.
		for _, piece := range []string{"a", "b"} {
			<-more
			_, _ = io.WriteString(w, deltaEvent(piece))
			w.(http.Flusher).Flush()
		}
		<-release
	})
	defer close(release)
	c := g.client(t)
	c.silence = 500 * time.Millisecond
	s, err := c.ChatStream(t.Context(), askCasual("?"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	for _, want := range []string{"a", "b"} {
		time.Sleep(2 * c.silence) // the application is busy with something else
		more <- struct{}{}
		if p, err := s.Recv(); p != want || err != nil {
			t.Fatalf("a slow application lost the stream: %q, %v", p, err)
		}
	}
	_, err = s.Recv()
	if !errors.Is(err, ErrAIUnavailable) || errors.Is(err, context.Canceled) {
		t.Errorf("silence gave %v; want ErrAIUnavailable, and no context error the application did not cause", err)
	}
}

// A gateway that stalls before the stream exists does not hold the application
// either, whose context may have no end.
func TestAStallBeforeTheStreamIsGivenUp(t *testing.T) {
	for name, tc := range map[string]struct {
		prompt string
		stall  func(w http.ResponseWriter, r *http.Request)
		want   error
	}{
		"in the middle of a refusal": {"?", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set(headerCode, AICodeAsleep)
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, `{"code":`)
			w.(http.Flusher).Flush()
		}, ErrAIAsleep},
		"while the prompt is sent": {strings.Repeat("x", 32<<20), func(_ http.ResponseWriter, r *http.Request) {
			_, _ = r.Body.Read(make([]byte, 1))
		}, ErrAIUnavailable},
	} {
		release := make(chan struct{})
		g := newFakeGateway(t, func(w http.ResponseWriter, r *http.Request) {
			tc.stall(w, r)
			<-release
		})
		c := g.client(t)
		c.silence = 300 * time.Millisecond
		got := make(chan error, 1)
		go func() {
			_, err := c.Chat(context.Background(), askCasual(tc.prompt))
			got <- err
		}()
		select {
		case err := <-got:
			if !errors.Is(err, tc.want) || errors.Is(err, context.Canceled) {
				t.Errorf("%s: %v, want %v", name, err, tc.want)
			}
		case <-time.After(20 * time.Second):
			t.Errorf("%s: Chat still waits", name)
		}
		close(release)
	}
}

func TestHeartbeatsKeepAStreamAlive(t *testing.T) {
	g := newFakeGateway(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		for range 8 {
			_, _ = io.WriteString(w, "event: state\ndata: {}\n\n")
			w.(http.Flusher).Flush()
			time.Sleep(300 * time.Millisecond)
		}
		_, _ = io.WriteString(w, deltaEvent("late")+doneEvent)
	})
	c := g.client(t)
	c.silence = 2 * time.Second // less than the whole answer takes
	if r, err := c.Chat(t.Context(), askCasual("?")); err != nil || r.Content != "late" {
		t.Errorf("Chat = %q, %v", r.Content, err)
	}
}

func TestTheCallersContextEndsAStream(t *testing.T) {
	g := newFakeGateway(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		_, _ = io.WriteString(w, deltaEvent("a"))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	ctx, cancel := context.WithCancel(t.Context())
	s, err := g.client(t).ChatStream(ctx, askCasual("?"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Recv(); err != nil {
		t.Fatal(err)
	}
	cancel()
	if _, err := s.Recv(); !errors.Is(err, ErrAIUnavailable) || !errors.Is(err, context.Canceled) {
		t.Errorf("Recv = %v; want both ErrAIUnavailable and context.Canceled", err)
	}
	if _, err := g.client(t).Chat(ctx, askCasual("?")); !errors.Is(err, ErrAIUnavailable) || !errors.Is(err, context.Canceled) {
		t.Errorf("Chat on an ended context = %v", err)
	}
}

// Close from another goroutine ends a Recv that is waiting, and tells the
// gateway.
func TestCloseEndsAWaitingRecv(t *testing.T) {
	left := make(chan struct{})
	g := newFakeGateway(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		close(left)
	})
	s, err := g.client(t).ChatStream(t.Context(), askCasual("?"))
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan error, 1)
	go func() {
		_, err := s.Recv()
		got <- err
	}()
	time.Sleep(20 * time.Millisecond)
	_ = s.Close()
	_ = s.Close()
	select {
	case err := <-got:
		if !errors.Is(err, ErrAIUnavailable) || errors.Is(err, context.Canceled) {
			t.Errorf("Recv = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not end Recv")
	}
	select {
	case <-left:
	case <-time.After(5 * time.Second):
		t.Fatal("the gateway never learned that the application left")
	}
}

// ---- what leaves the application -------------------------------------------------

// A prompt that is refused for its headers is not sent. The gateway here reads
// the headers and refuses, and then looks whether anything else arrives.
func TestAPromptRefusedForItsHeadersIsNotSent(t *testing.T) {
	g := newFakeGateway(t, func(http.ResponseWriter, *http.Request) {})
	ln, err := tls.Listen("tcp", "127.0.0.1:0", g.tls(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()

	after := make(chan []byte, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			after <- nil
			return
		}
		defer func() { _ = conn.Close() }()
		r := bufio.NewReader(conn)
		for {
			line, err := r.ReadString('\n')
			if err != nil || line == "\r\n" {
				break
			}
		}
		_, _ = io.WriteString(conn, "HTTP/1.1 503 Service Unavailable\r\nX-Farcast-Code: asleep\r\nContent-Length: 0\r\n\r\n")
		_ = conn.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
		rest, _ := io.ReadAll(r)
		after <- rest
	}()

	c, err := newAIClient("https://"+ln.Addr().String(), g.ca.pem, "p60.allthing.farcast", g.cert, g.key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Chat(t.Context(), askCasual("the secret plan")); !errors.Is(err, ErrAIAsleep) {
		t.Errorf("Chat = %v, want ErrAIAsleep", err)
	}
	if rest := <-after; len(rest) != 0 {
		t.Errorf("after the refusal the application still sent %q", rest)
	}
}

// The prompt goes to the gateway and to nobody else: not through a proxy the
// environment names, and not where a redirect points.
func TestAPromptGoesNowhereElse(t *testing.T) {
	var elsewhere atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { elsewhere.Add(1) }))
	defer other.Close()
	t.Setenv("HTTPS_PROXY", other.URL)
	t.Setenv("https_proxy", other.URL)

	g := newFakeGateway(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	})
	c := g.client(t)
	if c.http.Transport.(*http.Transport).Proxy != nil {
		t.Error("the client would use a proxy")
	}
	if _, err := c.Chat(t.Context(), askCasual("the secret plan")); !errors.Is(err, ErrAIUnavailable) {
		t.Errorf("Chat = %v, want ErrAIUnavailable", err)
	}
	if n := elsewhere.Load(); n != 0 {
		t.Errorf("%d requests went elsewhere", n)
	}
}

// Names that could change the path, or a header, never leave.
func TestMalformedNamesAreNotSent(t *testing.T) {
	var asked atomic.Int32
	g := newFakeGateway(t, func(http.ResponseWriter, *http.Request) { asked.Add(1) })
	c := g.client(t)
	ctx := t.Context()
	hello := []Message{{Role: RoleUser, Content: "hi"}}

	for _, task := range []string{"", ".", "..", "a/b", "../work", "Triage", "a b", "-a", "a-", "é", "a?b", "a%2fb", strings.Repeat("a", 64)} {
		if _, err := c.Submit(ctx, WorkRequest{Task: task, Messages: hello}); !errors.Is(err, ErrPermission) {
			t.Errorf("Submit to %q = %v, want ErrPermission", task, err)
		}
	}
	for _, id := range []WorkID{"", ".", "..", "a/b", "a?b", "é", WorkID(strings.Repeat("a", 65))} {
		if _, err := c.Result(ctx, id); !errors.Is(err, ErrAIGone) {
			t.Errorf("Result of %q = %v, want ErrAIGone", id, err)
		}
		if err := c.Cancel(ctx, id); err != nil {
			t.Errorf("Cancel of %q = %v, want nothing left to cancel", id, err)
		}
	}
	for _, req := range []ChatRequest{
		{Depth: "casual\r\nX-Farcast-Privacy: external", Messages: hello},
		{Depth: Casual, Privacy: "private\r\n", Messages: hello},
		{Depth: "casual ", Messages: hello},
	} {
		if _, err := c.Chat(ctx, req); !errors.Is(err, ErrAIBadRequest) {
			t.Errorf("Chat with depth %q and privacy %q = %v, want ErrAIBadRequest", req.Depth, req.Privacy, err)
		}
	}
	if n := asked.Load(); n != 0 {
		t.Errorf("the gateway was asked %d times", n)
	}
}

// An accepted submission whose name cannot be used is not a success: the
// application would store it and never find its answer.
func TestSubmitNeedsAUsableName(t *testing.T) {
	for _, body := range []string{`{}`, `{"id":""}`, `{"id":"a/b"}`, `[]`, ``} {
		g := newFakeGateway(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, body)
		})
		id, err := g.client(t).Submit(t.Context(), WorkRequest{Task: "triage", Messages: []Message{{Role: RoleUser, Content: "hi"}}})
		if id != "" || !errors.Is(err, ErrAIUnavailable) {
			t.Errorf("%s: %q, %v", body, id, err)
		}
	}
}

func TestStatusNeverGuessesReady(t *testing.T) {
	g := newFakeGateway(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"depths":{"casual":{"private":"warming"},"focused":{}},"added":"later"}`)
	})
	st, err := g.client(t).Status(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []Depth{Casual, Focused, Deep} {
		if got := st.At(d); got != (DepthStatus{Private: AIUnknown}) {
			t.Errorf("At(%s) = %+v, want unknown", d, got)
		}
	}
	if got := (AIStatus{}).At(Casual); got.Private != AIUnknown {
		t.Errorf("the zero status says %q", got.Private)
	}
}

// ---- who is spoken to ------------------------------------------------------------

func TestTheAIClientProvesWhoItIs(t *testing.T) {
	saw := make(chan string, 1)
	g := newFakeGateway(t, func(w http.ResponseWriter, r *http.Request) {
		saw <- r.TLS.PeerCertificates[0].URIs[0].String()
		streamOf(doneEvent)(w, r)
	})
	if _, err := g.client(t).Chat(t.Context(), askCasual("?")); err != nil {
		t.Fatal(err)
	}
	if got := <-saw; got != aiTestLeaf {
		t.Errorf("the gateway saw %q", got)
	}
}

func TestTheAIClientSpeaksOnlyToThisInstancesGateway(t *testing.T) {
	var asked atomic.Int32
	g := newFakeGateway(t, func(http.ResponseWriter, *http.Request) { asked.Add(1) })
	stranger := newTestCA(t)

	for name, build := range map[string]func() (*aiClient, error){
		"another CA": func() (*aiClient, error) {
			return newAIClient(g.srv.URL, stranger.pem, "p60.allthing.farcast", g.cert, g.key)
		},
		"another instance's name": func() (*aiClient, error) {
			return newAIClient(g.srv.URL, g.ca.pem, "p61.allthing.farcast", g.cert, g.key)
		},
	} {
		c, err := build()
		if err != nil {
			t.Fatal(err)
		}
		_, err = c.Chat(t.Context(), askCasual("the secret plan"))
		if !errors.Is(err, ErrAIUnavailable) {
			t.Errorf("%s: %v", name, err)
		}
		if strings.Contains(fmt.Sprint(err), "127.0.0.1") {
			t.Errorf("%s: the error names the address: %v", name, err)
		}
	}
	if n := asked.Load(); n != 0 {
		t.Errorf("%d requests were read by a gateway the client does not trust", n)
	}
}

// ---- wiring ----------------------------------------------------------------------

func TestAIFromEnvHasThreeDistinctOutcomes(t *testing.T) {
	ca := newTestCA(t)
	cert, key := ca.client(t, aiTestLeaf)
	_, otherKey := ca.client(t, aiTestLeaf)
	full := map[string]string{
		envAIEndpoint: "https://allthing.farcast-system.svc.cluster.local:8443", envAICA: string(ca.pem),
		envAIServerName: "p60.allthing.farcast", envAIClientCert: string(cert), envAIClientKey: string(key),
	}
	with := func(changes map[string]string) AIAPI {
		for k, v := range full {
			t.Setenv(k, v)
		}
		for k, v := range changes {
			t.Setenv(k, v)
		}
		return newAIFromEnv()
	}

	if _, ok := with(nil).(*aiClient); !ok {
		t.Error("a full configuration gave no client")
	}

	everyCall := func(a AIAPI) map[string]error {
		out := map[string]error{}
		_, out["Chat"] = a.Chat(t.Context(), askCasual("?"))
		_, out["ChatStream"] = a.ChatStream(t.Context(), askCasual("?"))
		_, out["Submit"] = AITasksOf(a).Submit(t.Context(), WorkRequest{Task: "triage"})
		_, out["Result"] = AITasksOf(a).Result(t.Context(), "w1")
		out["Cancel"] = AITasksOf(a).Cancel(t.Context(), "w1")
		_, out["Status"] = AIStatusOf(t.Context(), a)
		return out
	}
	for call, err := range everyCall(with(map[string]string{envAIEndpoint: " "})) {
		if !errors.Is(err, ErrNotImplemented) || errors.Is(err, ErrAIUnavailable) {
			t.Errorf("nothing configured: %s = %v, want ErrNotImplemented", call, err)
		}
	}
	for name, tc := range map[string]struct {
		change map[string]string
		names  string
	}{
		"plain http":      {map[string]string{envAIEndpoint: "http://allthing:8443"}, envAIEndpoint},
		"no host":         {map[string]string{envAIEndpoint: "https://"}, envAIEndpoint},
		"no CA":           {map[string]string{envAICA: ""}, envAICA},
		"no server name":  {map[string]string{envAIServerName: " "}, envAIServerName},
		"garbage CA":      {map[string]string{envAICA: "not a certificate"}, envAICA},
		"no leaf":         {map[string]string{envAIClientCert: ""}, envAIClientCert},
		"no key":          {map[string]string{envAIClientKey: ""}, envAIClientKey},
		"another's key":   {map[string]string{envAIClientKey: string(otherKey)}, envAIClientKey},
		"garbage for key": {map[string]string{envAIClientKey: "hunter2"}, envAIClientKey},
	} {
		for call, err := range everyCall(with(tc.change)) {
			if !errors.Is(err, ErrAIUnavailable) || errors.Is(err, ErrNotImplemented) {
				t.Errorf("%s: %s = %v, want ErrAIUnavailable", name, call, err)
				continue
			}
			if !strings.Contains(err.Error(), tc.names) {
				t.Errorf("%s: %v does not name %s", name, err, tc.names)
			}
			if strings.Contains(err.Error(), "hunter2") || strings.Contains(err.Error(), "PRIVATE KEY") {
				t.Errorf("%s: the message holds key material", name)
			}
		}
	}
}

// ---- an application's own fakes --------------------------------------------------

// plainAI is what applications write in their own tests. It must go on
// compiling, and the optional parts must answer for it.
type plainAI struct{}

func (plainAI) Chat(context.Context, ChatRequest) (ChatResponse, error) {
	return ChatResponse{Content: "fake"}, nil
}

func (plainAI) ChatStream(context.Context, ChatRequest) (Stream, error) { return plainStream{}, nil }

type plainStream struct{}

func (plainStream) Recv() (string, error) { return "", io.EOF }
func (plainStream) Close() error          { return nil }

func TestATwoMethodFakeIsEnough(t *testing.T) {
	var a AIAPI = plainAI{}
	ctx := t.Context()
	tasks := AITasksOf(a)
	if r, err := tasks.Chat(ctx, ChatRequest{}); err != nil || r.Content != "fake" {
		t.Errorf("Chat through AITasksOf = %+v, %v", r, err)
	}
	_, submit := tasks.Submit(ctx, WorkRequest{})
	_, result := tasks.Result(ctx, "w1")
	_, status := AIStatusOf(ctx, a)
	s, _ := a.ChatStream(ctx, ChatRequest{})
	_, summary := StreamSummaryOf(s)
	for name, err := range map[string]error{
		"Submit": submit, "Result": result, "Cancel": tasks.Cancel(ctx, "w1"), "Status": status, "Summary": summary,
	} {
		if !errors.Is(err, ErrNotImplemented) {
			t.Errorf("%s = %v, want ErrNotImplemented", name, err)
		}
	}
}

// ---- guards ----------------------------------------------------------------------

// A bounded call gives up by its own clock without blaming the application's.
func TestAGatewayThatNeverAnswersIsUnavailable(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close() // nobody listens there now
	ca := newTestCA(t)
	cert, key := ca.client(t, aiTestLeaf)
	c, err := newAIClient("https://"+addr, ca.pem, "p60.allthing.farcast", cert, key)
	if err != nil {
		t.Fatal(err)
	}
	for name, call := range map[string]func() error{
		"Chat":   func() error { _, err := c.Chat(t.Context(), askCasual("?")); return err },
		"Result": func() error { _, err := c.Result(t.Context(), "w1"); return err },
		"Cancel": func() error { return c.Cancel(t.Context(), "w1") },
		"Status": func() error { _, err := c.Status(t.Context()); return err },
	} {
		if err := call(); !errors.Is(err, ErrAIUnavailable) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			t.Errorf("%s = %v", name, err)
		}
	}
}

// The same for a gateway that takes the request and then says nothing. The
// application's context has no end, so only the client's clocks can end this,
// and what they say must not read as the application's own deadline.
func TestAGatewayThatSaysNothingIsGivenUp(t *testing.T) {
	release := make(chan struct{})
	g := newFakeGateway(t, func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		<-release
	})
	defer close(release)
	c := g.client(t)
	transport := c.http.Transport.(*http.Transport)
	if c.bound != aiCallTimeout || c.silence != aiSilenceTimeout || transport.ResponseHeaderTimeout != aiHeaderTimeout {
		t.Errorf("the clocks are %v, %v and %v", c.bound, c.silence, transport.ResponseHeaderTimeout)
	}
	// One clock at a time, the other two far away.
	for name, tc := range map[string]struct {
		bound, header time.Duration
		call          func(context.Context) error
	}{
		"Chat":   {time.Hour, 300 * time.Millisecond, func(ctx context.Context) error { _, err := c.Chat(ctx, askCasual("?")); return err }},
		"Result": {300 * time.Millisecond, time.Hour, func(ctx context.Context) error { _, err := c.Result(ctx, "w1"); return err }},
	} {
		c.bound, transport.ResponseHeaderTimeout = tc.bound, tc.header
		got := make(chan error, 1)
		go func() { got <- tc.call(context.Background()) }()
		select {
		case err := <-got:
			if !errors.Is(err, ErrAIUnavailable) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
				t.Errorf("%s = %v", name, err)
			}
		case <-time.After(20 * time.Second):
			t.Fatalf("%s still waits", name)
		}
	}
}

// A gateway that offers less than TLS 1.3 is not spoken to.
func TestAnOlderTLSIsRefused(t *testing.T) {
	for version, want := range map[uint16]error{tls.VersionTLS12: ErrAIUnavailable, tls.VersionTLS13: nil} {
		g := &fakeGateway{ca: newTestCA(t)}
		g.cert, g.key = g.ca.client(t, aiTestLeaf)
		g.srv = httptest.NewUnstartedServer(streamOf(doneEvent))
		g.srv.TLS = g.tls(t)
		g.srv.TLS.MinVersion, g.srv.TLS.MaxVersion = version, version
		g.srv.StartTLS()
		if _, err := g.client(t).Chat(t.Context(), askCasual("?")); !errors.Is(err, want) {
			t.Errorf("Chat over %s = %v, want %v", tls.VersionName(version), err, want)
		}
		g.srv.Close()
	}
}

// Every module the SDK speaks to is spoken to the same way, so no file but
// instancetls.go may decide whom to trust.
func TestOnlyOneFileDecidesWhomToTrust(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if f == "instancetls.go" || strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, word := range []string{"tls.Config{", "InsecureSkipVerify", "x509."} {
			if bytes.Contains(src, []byte(word)) {
				t.Errorf("%s uses %s", f, word)
			}
		}
	}
}
