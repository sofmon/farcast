package event

import (
	"bytes"
	"context"
	"log"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

type capture struct {
	mu sync.Mutex
	ev []Event
}

func (c *capture) Emit(e Event) {
	c.mu.Lock()
	c.ev = append(c.ev, e)
	c.mu.Unlock()
}

func (c *capture) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.ev)
}

func TestSlogSinkEmitDoesNotPanic(t *testing.T) {
	SlogSink{}.Emit(Event{Kind: Deny, Host: "x", Reason: ReasonNotInAllowlist})
	SlogSink{}.Emit(Event{Kind: Allow, Host: "y"})
}

// A call's line names both applications, and no other line has room for a
// second one.
func TestSlogSinkNamesBothEndsOfACall(t *testing.T) {
	line := func(e Event) string {
		var buf bytes.Buffer
		SlogSink{Logger: slog.New(slog.NewTextHandler(&buf, nil))}.Emit(e)
		return buf.String()
	}
	call := line(Event{Kind: Deny, Tenant: "shop", App: "web", CalleeTenant: "blog", CalleeApp: "api", Proto: ProtoCall, Reason: ReasonCallNotDeclared})
	for _, want := range []string{"tenant=shop", "app=web", "callee_tenant=blog", "callee_app=api", "proto=call", "reason=call_not_declared"} {
		if !strings.Contains(call, want) {
			t.Errorf("%q is not in %s", want, call)
		}
	}
	if other := line(Event{Kind: Allow, Tenant: "shop", App: "web", Proto: "connect"}); strings.Contains(other, "callee") {
		t.Errorf("a connection to an external host speaks of a callee: %s", other)
	}
}

// TestSlogSinkNamesTheApplication asserts on the RENDERED line rather than on
// the Event, which is the layer where attribution was being lost: the proxy
// filled Tenant and App correctly and this sink dropped them, so every denial
// in a live instance read as anonymous. A test that inspects the Event cannot
// see that; only the bytes an operator reads can.
func TestSlogSinkNamesTheApplication(t *testing.T) {
	for _, k := range []Kind{Deny, Allow, Close} {
		var buf bytes.Buffer
		s := SlogSink{Logger: slog.New(slog.NewTextHandler(&buf, nil))}
		s.Emit(Event{
			Kind: k, Tenant: "egress-demo", App: "reacher",
			Host: "example.com", Port: "443", Proto: "connect",
			Reason: ReasonNotInAllowlist,
		})
		line := buf.String()
		for _, want := range []string{"tenant=egress-demo", "app=reacher"} {
			if !strings.Contains(line, want) {
				t.Errorf("%s event: log line lacks %q\n  got: %s", k, want, line)
			}
		}
	}
}

func TestBufferedSinkDropsAndCounts(t *testing.T) {
	cp := &capture{}
	b := NewBufferedSink(cp, 1) // no drainer yet

	b.Emit(Event{Host: "a"}) // enqueued (buffer has room)
	b.Emit(Event{Host: "b"}) // dropped (full)
	b.Emit(Event{Host: "c"}) // dropped (full)

	if got := b.Dropped(); got != 2 {
		t.Fatalf("Dropped()=%d, want 2", got)
	}

	go b.Run(t.Context())

	deadline := time.Now().Add(2 * time.Second)
	for cp.len() < 1 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if cp.len() < 1 {
		t.Fatal("buffered event was not drained to the wrapped sink")
	}
}

func TestBufferedSinkDrainsOnCancel(t *testing.T) {
	cp := &capture{}
	b := NewBufferedSink(cp, 8)
	for range 4 {
		b.Emit(Event{Host: "h"})
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { b.Run(ctx); close(done) }()
	cancel()
	<-done
	if cp.len() != 4 {
		t.Fatalf("after drain on cancel: got %d events, want 4", cp.len())
	}
}

// A monitor must never become the only witness.
//
// Wiring a Shrike sidecar used to REPLACE the slog sink, so enabling it would
// have removed FatLine's own log of every decision — and Shrike's wire is
// fail-open and drops events when the sidecar is unreachable, so a monitor
// being down would have erased the boundary's record rather than just its
// alerting.
func TestTeeReachesEverySink(t *testing.T) {
	var a, b []Event
	tee := Tee{
		sinkFunc(func(e Event) { a = append(a, e) }),
		nil, // a nil member must be skipped, not panic
		sinkFunc(func(e Event) { b = append(b, e) }),
	}
	tee.Emit(Event{Kind: Deny, Tenant: "ns", App: "web", Host: "evil.example.com"})

	if len(a) != 1 || len(b) != 1 {
		t.Fatalf("sinks received %d and %d events, want 1 each", len(a), len(b))
	}
	if a[0].App != "web" || b[0].App != "web" {
		t.Errorf("attribution did not reach both sinks: %+v / %+v", a[0], b[0])
	}
}

type sinkFunc func(Event)

func (f sinkFunc) Emit(e Event) { f(e) }

// A tunnel stream's log line names the peer's role and never its token. The
// line lands where the provider reads it, and a token is a stable name for one
// leaf; the role names a class. Asserted on the rendered bytes, for the reason
// the test above is.
func TestSlogSinkLogsTheRoleNeverTheToken(t *testing.T) {
	const sentinel = "d1e2v3i4c5e6t7o8"
	var buf bytes.Buffer
	s := SlogSink{Logger: slog.New(slog.NewTextHandler(&buf, nil))}
	s.Emit(Event{Kind: Deny, Proto: ProtoStream, Host: "shrike", Reason: ReasonRoleRefused,
		PeerRole: PeerKeeper, PeerToken: sentinel})
	line := buf.String()
	if !strings.Contains(line, "peer_role=keeper") {
		t.Errorf("a tunnel stream's line does not name the peer's role:\n  %s", line)
	}
	if strings.Contains(line, sentinel) {
		t.Errorf("the peer token reached the log:\n  %s", line)
	}

	// Application egress has no peer, and its line gains no empty attribute.
	buf.Reset()
	s.Emit(Event{Kind: Allow, Tenant: "apps", App: "api", Host: "api.example", Proto: "connect"})
	if strings.Contains(buf.String(), "peer_role") {
		t.Errorf("an egress line carries a peer role:\n  %s", buf.String())
	}
}

// FatLine's binary logs through slog's default handler: SlogSink with no
// Logger. A tunnel route name is a peer's own text, so that handler has to
// quote control and format characters, never write them to the log as sent.
// Asserted on the production path, with the default logger's output captured.
func TestSlogSinkQuotesControlBytesOnTheDefaultLogger(t *testing.T) {
	var buf bytes.Buffer
	out := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(out) })

	const hostile = "\x1b[8m\r\u009b2J\u202e\x9b"
	SlogSink{}.Emit(Event{Kind: Deny, Proto: ProtoStream, Host: hostile, Reason: ReasonUnknownRoute, PeerRole: PeerKeeper})
	line := strings.TrimSuffix(buf.String(), "\n")
	if !strings.Contains(line, "reason="+ReasonUnknownRoute) {
		t.Fatalf("the default logger did not receive the line: %q", buf.String())
	}
	for _, raw := range []string{"\x1b", "\r", "\n", "\u009b", "\u202e", "\x9b"} {
		if strings.Contains(line, raw) {
			t.Errorf("%q reached the log unquoted: %q", raw, line)
		}
	}
	if !strings.Contains(line, `host="\x1b[8m\r`) {
		t.Errorf("the host is not quoted: %q", line)
	}
}

// A name that belongs to nothing is a peer's own text, and the record of it is
// bounded: cut to maxRecorded bytes, never inside a character, and
// marked so a reader knows it was cut.
func TestCutBoundsAPeersText(t *testing.T) {
	for _, name := range []string{"", "keyholder", "\x1b[8m", strings.Repeat("a", maxRecorded)} {
		if got := Cut(name); got != name {
			t.Errorf("Cut(%q) = %q; a name within the bound is recorded as sent", name, got)
		}
	}

	for _, tc := range []struct {
		what, name string
		keep       int // bytes of the name kept
	}{
		{"one byte over", strings.Repeat("a", maxRecorded+1), maxRecorded},
		{"a megabyte of control text", strings.Repeat("\x1b[2J", 1<<18), maxRecorded},
		// 3-byte characters: the bound falls inside the 22nd, which is dropped.
		{"multibyte", strings.Repeat("€", 30), 63},
		// 2-byte characters ending exactly on the bound.
		{"on the bound", strings.Repeat("é", 40), maxRecorded},
		// Invalid bytes are each their own rune; cutting between them is fine.
		{"invalid UTF-8", strings.Repeat("\xff", 100), maxRecorded},
	} {
		got := Cut(tc.name)
		kept, marked := strings.CutSuffix(got, cutMarker)
		if !marked {
			t.Errorf("%s: %q is not marked as cut", tc.what, got)
			continue
		}
		if len(kept) != tc.keep || !strings.HasPrefix(tc.name, kept) {
			t.Errorf("%s: kept %d bytes %q, want the first %d", tc.what, len(kept), kept, tc.keep)
		}
		if utf8.ValidString(tc.name) && !utf8.ValidString(kept) {
			t.Errorf("%s: the cut split a character: %q", tc.what, kept)
		}
	}
}
