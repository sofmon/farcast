package proxy

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/sofmon/farcast/fatline/event"
	"github.com/sofmon/farcast/fatline/identity"
	"github.com/sofmon/farcast/fatline/internal/netcopy"
)

// A call is one application of the instance reaching another (ADR 0022). It
// arrives on the egress listener as a CONNECT, like a connection to an external
// host, and shares nothing else with one: its name is never resolved and never
// looked up among the external hosts, and the address it is dialled at comes
// from the policy.
//
// The two applications run mutual TLS end to end. FatLine looks at how each
// side begins and copies the rest. docs/call.md is the contract with callers.

// CallLimits bound the calls of one FatLine replica.
type CallLimits struct {
	// PerCaller and Total cap the open calls, of one application and of all.
	PerCaller, Total int
	// Reach bounds connecting to the called application.
	Reach time.Duration
	// FirstRecord bounds the wait for each side's first TLS record.
	FirstRecord time.Duration
	// Idle closes a call on which nothing moved for so long.
	Idle time.Duration
	// BytesPerSecond caps what one application's calls move together, both ways.
	BytesPerSecond int64
}

// App names an application of the instance.
type App struct{ Namespace, Name string }

// CallPolicy answers from the policy in force whether callee exists, whether
// caller may call it, and where it is reached.
type CallPolicy func(caller, callee App) (addr string, exists, allowed bool)

// Calls is the table of a replica's open calls.
type Calls struct {
	limits CallLimits
	policy CallPolicy

	mu      sync.Mutex
	open    map[*call]struct{}
	callers map[App]*callerCalls
}

type callerCalls struct {
	open int
	pace pace
}

type call struct {
	caller, callee App
	addr           string
	pace           *pace
	// ctx is done once the policy stops allowing the call, or the call is over.
	ctx context.Context
	end context.CancelFunc
}

// NewCalls returns an empty table.
func NewCalls(limits CallLimits, policy CallPolicy) *Calls {
	return &Calls{limits: limits, policy: policy, open: map[*call]struct{}{}, callers: map[App]*callerCalls{}}
}

// take decides about a call and, if it may be made, enters it. reason is empty
// then, and otherwise why not.
//
// The policy is asked under the lock that Recheck takes after a new policy is in
// force. So a call is either refused by the new policy or found by Recheck, and
// none slips in between.
func (c *Calls) take(caller, callee App) (k *call, reason string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	addr, exists, allowed := c.policy(caller, callee)
	switch {
	case !exists:
		return nil, event.ReasonUnknownCallee
	case !allowed:
		return nil, event.ReasonCallNotDeclared
	}
	by := c.callers[caller]
	if by == nil {
		by = &callerCalls{pace: pace{rate: c.limits.BytesPerSecond}}
		c.callers[caller] = by
	}
	if by.open >= c.limits.PerCaller || len(c.open) >= c.limits.Total {
		return nil, event.ReasonCapacity
	}
	by.open++
	k = &call{caller: caller, callee: callee, addr: addr, pace: &by.pace}
	k.ctx, k.end = context.WithCancel(context.Background())
	c.open[k] = struct{}{}
	return k, ""
}

// release takes a call that is over off the table. The caller's own record
// stays until the next Recheck, or opening and closing calls would be a way
// around its speed limit.
func (c *Calls) release(k *call) {
	k.end()
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.open[k]; ok {
		delete(c.open, k)
		c.callers[k.caller].open--
	}
}

// Recheck ends every open call that the policy in force does not allow. It goes
// by the names of the two applications and not by a credential, so a new `run`
// of the same applications ends none. Call it after the policy has changed.
func (c *Calls) Recheck() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k := range c.open {
		if _, _, allowed := c.policy(k.caller, k.callee); !allowed {
			k.end()
		}
	}
	for app, by := range c.callers {
		if by.open == 0 {
			delete(c.callers, app)
		}
	}
}

// Open returns how many calls are open.
func (c *Calls) Open() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.open)
}

// paceBurst is how much time's worth of bytes may pass at once after a pause.
const paceBurst = 100 * time.Millisecond

// pace holds bytes back so that no more than rate of them pass in a second.
type pace struct {
	rate int64

	mu   sync.Mutex
	paid time.Time // when the bytes let through so far will have been earned
}

// hold says how long to wait before passing n bytes on.
func (p *pace) hold(n int) time.Duration {
	if p.rate <= 0 {
		return 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	if earliest := now.Add(-paceBurst); p.paid.Before(earliest) {
		p.paid = earliest
	}
	p.paid = p.paid.Add(time.Duration(int64(n) * int64(time.Second) / p.rate))
	return p.paid.Sub(now)
}

// What a caller is told. docs/call.md is the contract, and fixtures beside it
// hold these texts.
const (
	callRefused  = "fatline: this application may not call that name"
	callNoAnswer = "fatline: the called application is not there"
	callNoRoom   = "fatline: too many open calls"
)

// handleCall answers an identified caller that asked for name, a name under
// .app.farcast, in lower case and without a final dot.
//
// Every call is one Allow or one Deny. An allowed one ends with exactly one more
// event: Close, Fail, or Deny if the caller did not begin as it must.
func (p *Proxy) handleCall(w http.ResponseWriter, r *http.Request, caller Caller, name, port string) {
	ev := event.Event{
		Kind: event.Allow, Tenant: caller.Namespace, App: caller.App,
		Host: name, Port: event.Cut(port), Proto: event.ProtoCall,
	}
	var k *call
	reason := event.ReasonUnknownCallee
	if namespace, app, ok := identity.AppFromServerName(name); ok {
		callee := App{Namespace: namespace, Name: app}
		k, reason = p.calls.take(App{Namespace: caller.Namespace, Name: caller.App}, callee)
		ev.CalleeTenant, ev.CalleeApp = callee.Namespace, callee.Name
	}
	switch reason {
	case event.ReasonUnknownCallee, event.ReasonCallNotDeclared:
		if reason == event.ReasonUnknownCallee {
			// Nothing in the policy has this name. It is the caller's own text.
			ev.CalleeTenant, ev.CalleeApp, ev.Host = "", "", event.Cut(name)
		}
		ev.Kind, ev.Reason = event.Deny, reason
		p.events.Emit(ev)
		// One answer for both. A caller could otherwise list the applications
		// of another deployment by trying names.
		http.Error(w, callRefused, http.StatusForbidden)
		return
	}
	p.events.Emit(ev)
	if k == nil {
		ev.Kind, ev.Reason = event.Fail, reason
		p.events.Emit(ev)
		http.Error(w, callNoRoom, http.StatusServiceUnavailable)
		return
	}
	defer p.calls.release(k)
	p.letThrough(r.Context()) // the table bounds this connection now
	p.carry(w, r, k, name, &ev)
	if k.ctx.Err() != nil && ev.Kind != event.Deny {
		// Both ends were cut from here, and what that looked like to the copy
		// is not why the call ended.
		ev.Kind, ev.Reason = event.Close, event.ReasonPolicyChanged
	}
	p.events.Emit(ev)
}

// carry connects the two applications of k until the call is over, and writes
// into ev how it ended.
//
// The callee is reached before the caller is answered. On the egress path the
// answer comes first, and a destination that is down looks like a cut line; a
// caller of an application has to tell "you may not" from "it is not there".
func (p *Proxy) carry(w http.ResponseWriter, r *http.Request, k *call, name string, ev *event.Event) {
	limits := p.calls.limits
	started := time.Now()
	callee, err := reach(k.ctx, p.dial, k.addr, limits.Reach)
	ev.DialMillis = millisSince(started)
	if err == nil {
		defer func() { _ = callee.Close() }()
	}
	if k.ctx.Err() != nil {
		http.Error(w, callRefused, http.StatusForbidden)
		return
	}
	if err != nil {
		ev.Kind, ev.Reason = event.Fail, event.ReasonDialFailed
		http.Error(w, callNoAnswer, http.StatusBadGateway)
		return
	}

	ev.Kind, ev.Reason = event.Close, event.ReasonNotBegun // until it is
	client, err := hijack(w, r)
	if err != nil {
		return
	}
	defer func() { _ = client.Close() }()
	stop := context.AfterFunc(k.ctx, func() {
		_ = client.Close()
		_ = callee.Close()
	})
	defer stop()
	opened := time.Now()
	defer func() { ev.DurationMillis = millisSince(opened) }()

	if _, err := client.Write(established); err != nil {
		return
	}
	hello := peekHello(client, limits.FirstRecord)
	switch {
	case hello.unfinished:
		return
	case !hello.isTLS:
		ev.Kind, ev.Reason = event.Deny, event.ReasonCleartext
		return
	case !strings.EqualFold(hello.sni, name):
		ev.Kind, ev.Reason, ev.SNI = event.Deny, event.ReasonSNIMismatch, event.Cut(hello.sni)
		return
	}
	ev.SNI = name

	_ = callee.SetDeadline(time.Now().Add(limits.FirstRecord))
	first, reason := begin(callee, hello.read)
	if reason != "" {
		ev.Kind, ev.Reason = event.Fail, reason
		return
	}
	greeting := int64(len(hello.read))
	hello.read = nil // the call may last for hours
	up, down, idle := netcopy.Bounded(client, netcopy.Prefixed(callee, first), netcopy.Limits{Idle: limits.Idle, Hold: k.pace.hold})
	ev.BytesUp, ev.BytesDown, ev.Reason = greeting+up, down, ""
	if idle {
		ev.Reason = event.ReasonIdle
	}
}

// reach connects to an application at addr, which the policy gave. It knows
// nothing of who asked, so another way into the instance can use it.
func reach(ctx context.Context, dial DialFunc, addr string, limit time.Duration) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	return dial(ctx, "tcp", addr)
}

// recordHeader is the length of a TLS record's header.
const recordHeader = 5

// begin sends the caller's greeting to the callee and returns the header of the
// first record that comes back. An application that answers in cleartext gets
// none of it past here.
func begin(callee io.ReadWriter, hello []byte) (first []byte, reason string) {
	if _, err := callee.Write(hello); err != nil {
		return nil, event.ReasonCalleeSilent
	}
	first = make([]byte, recordHeader)
	n, err := io.ReadFull(callee, first)
	if n > 0 && !beginsTLS(first[:n]) {
		return nil, event.ReasonCalleeNotTLS
	}
	if err != nil {
		return nil, event.ReasonCalleeSilent
	}
	return first, ""
}

// beginsTLS reports whether b, up to a record header long, is how the answer to
// a ClientHello begins: a handshake or an alert record of TLS 1.x.
func beginsTLS(b []byte) bool {
	const alert, handshake = 21, 22
	return (b[0] == alert || b[0] == handshake) && (len(b) < 2 || b[1] == 3)
}

var established = []byte("HTTP/1.1 200 Connection Established\r\n\r\n")

var errNoHijack = errors.New("fatline: connection hijack unsupported")

// hijack takes the connection a CONNECT came on out of the HTTP server's hands,
// with whatever the client sent behind its request and the server already read.
func hijack(w http.ResponseWriter, r *http.Request) (net.Conn, error) {
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, errNoHijack.Error(), http.StatusInternalServerError)
		return nil, errNoHijack
	}
	conn, rw, err := hj.Hijack()
	if err != nil {
		return nil, err
	}
	early := make([]byte, rw.Reader.Buffered())
	_, _ = io.ReadFull(rw.Reader, early)
	// The listener's own wrapper has done its work, and without it a copy can
	// stay in the kernel. TLS is no such wrapper: under it lies the ciphertext.
	if t, ok := conn.(interface{ NetConn() net.Conn }); ok && r.TLS == nil {
		conn = t.NetConn()
	}
	return netcopy.Prefixed(conn, early), nil
}
