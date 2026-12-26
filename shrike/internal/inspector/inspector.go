// Package inspector is Shrike's correlation engine: it folds FatLine's
// egress-decision events into a live security picture — per-host traffic stats
// and a violation table — and raises severity-ranked, de-duplicated,
// rate-limited alerts on denials.
//
// It is the "policeman" half of FarCast's deny-by-default boundary: it never
// blocks (FatLine enforces inline, fail-closed) and it is fail-open — a crash
// here must never affect egress. Its tables — allowed traffic, violations, the
// calls between applications, and the operator's and keepers' tunnel streams —
// are shared mutable state, so they are mutex-guarded and exercised under -race.
package inspector

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sofmon/farcast/fatline/event"
)

// Severity ranks a violation. info < warning < critical.
type Severity string

const (
	Info     Severity = "info"
	Warning  Severity = "warning"
	Critical Severity = "critical"
)

func (s Severity) rank() int {
	switch s {
	case Critical:
		return 3
	case Warning:
		return 2
	case Info:
		return 1
	default:
		return 0
	}
}

// escalate bumps a severity up one level, capped at critical.
func escalate(s Severity) Severity {
	switch s {
	case Info:
		return Warning
	default:
		return Critical
	}
}

// severityForReason maps a FatLine deny reason to its base severity: an SNI
// mismatch is the signature of an active attack (domain-fronting / MITM), and so
// is an approved name that leads inside the instance (DNS rebinding). A
// cleartext attempt is a policy nudge, and an undeclared host (the default) is a
// warning that escalates on repetition.
func severityForReason(reason string) Severity {
	switch reason {
	case event.ReasonSNIMismatch, event.ReasonInternalAddress:
		return Critical
	case event.ReasonCleartext:
		return Info
	default: // ReasonNotInAllowlist, ReasonCallNotDeclared and any unknown reason
		return Warning
	}
}

// burstThreshold is the per-class attempt count past which a violation's
// effective severity is escalated one level: one stray deny is noise, a burst
// is an incident.
const burstThreshold = 20

// Alert is a raised violation — more than a log line: severity-ranked,
// de-duplicated by class (reason+host), counted, and time-bounded.
type Alert struct {
	Severity Severity `json:"severity"`
	// App and Namespace are which application did this. Empty only
	// when FatLine could not identify the caller at all, which is its
	// own reason (ADR 0013 decision 6).
	App       string `json:"app,omitempty"`
	Namespace string `json:"namespace,omitempty"`
	Host      string `json:"host"`
	Port      string `json:"port,omitempty"`
	Proto     string `json:"proto,omitempty"`
	SNI       string `json:"sni,omitempty"`
	// CalleeApp and CalleeNamespace are set on the alert of a refused call: the
	// application that App called.
	CalleeApp       string `json:"callee_app,omitempty"`
	CalleeNamespace string `json:"callee_namespace,omitempty"`
	// PeerRole is set on a tunnel-stream alert: which class of peer — the
	// operator or a keeper — was refused. Never a token or a device: an alert
	// is logged, and the log is where the provider can read it. For the same
	// reason a tunnel alert's Count is the role's, never one leaf's.
	PeerRole  string    `json:"peer_role,omitempty"`
	Reason    string    `json:"reason"`
	Count     int64     `json:"count"`
	FirstSeen time.Time `json:"first_seen"`
	LastSeen  time.Time `json:"last_seen"`
	Message   string    `json:"message"`
}

// Alerter receives raised alerts. The inspector calls Alert off its lock, but
// still on the event-processing path, so implementations must not block long.
type Alerter interface{ Alert(Alert) }

// SlogAlerter is the default Alerter: it logs alerts via slog, mapping severity
// to level (critical->ERROR, warning->WARN, info->INFO).
type SlogAlerter struct{ Logger *slog.Logger }

// Alert logs the alert.
func (a SlogAlerter) Alert(al Alert) {
	l := a.Logger
	if l == nil {
		l = slog.Default()
	}
	lvl := slog.LevelInfo
	switch al.Severity {
	case Critical:
		lvl = slog.LevelError
	case Warning:
		lvl = slog.LevelWarn
	}
	// By Proto, not by PeerRole: an older FatLine's stream refusal names no
	// peer, and it is still a tunnel stream, not an application's egress.
	msg := "shrike: egress policy violation"
	switch al.Proto {
	case event.ProtoStream:
		msg = "shrike: tunnel stream refused"
	case event.ProtoCall:
		msg = "shrike: call between applications refused"
	}
	attrs := []slog.Attr{
		slog.String("severity", string(al.Severity)),
		// Who, before what. The status JSON has carried these since 4.4 while
		// this line did not, so an operator watching the alert stream saw two
		// applications denied the same host as one indistinguishable problem.
		slog.String("namespace", al.Namespace),
		slog.String("app", al.App),
	}
	// A tunnel peer is named by its role here, never more finely. Shrike's
	// stdout is read on provider-owned nodes; the token that names one leaf
	// stays in the picture served over the operator's route (ADR 0015).
	if al.PeerRole != "" {
		attrs = append(attrs, slog.String("peer_role", al.PeerRole))
	}
	if al.Proto == event.ProtoCall {
		attrs = append(attrs, slog.String("callee_namespace", al.CalleeNamespace), slog.String("callee_app", al.CalleeApp))
	}
	attrs = append(attrs,
		slog.String("host", al.Host),
		slog.String("port", al.Port),
		slog.String("proto", al.Proto),
		slog.String("sni", al.SNI),
		slog.String("reason", al.Reason),
		slog.Int64("count", al.Count),
	)
	l.LogAttrs(context.Background(), lvl, msg, attrs...)
}

var _ Alerter = SlogAlerter{}

// LatencyBounds are the upper edges, in milliseconds, of the bands connection
// times are counted in. There is one more bucket than there are bounds: the
// last holds everything above the last bound.
//
// A ladder rather than a quantile sketch. What an operator asks of a
// connection time is "is this fast, slow, or hanging", and five fixed bands
// answer it in six integers — where a sketch would answer it more precisely in
// a structure nothing here has a reason to carry.
var LatencyBounds = []int64{5, 25, 100, 500, 2000}

// LatencyBands are the human labels for each bucket, including the overflow.
var LatencyBands = []string{"≤5ms", "≤25ms", "≤100ms", "≤500ms", "≤2s", ">2s"}

// Latency is the distribution of upstream connection-establishment times.
//
// Establishment, not request. FatLine tunnels CONNECT opaquely and never
// terminates TLS to the upstream, so what happens inside a connection is
// ciphertext by construction — per-request latency would require breaking the
// one property the boundary exists to keep.
type Latency struct {
	Count       int64   `json:"count"`
	TotalMillis int64   `json:"total_ms"`
	MaxMillis   int64   `json:"max_ms"`
	Buckets     []int64 `json:"buckets,omitempty"`
}

// Observe records one connection time in milliseconds.
func (l *Latency) Observe(ms int64) { l.observe(ms, LatencyBounds) }

func (l *Latency) observe(ms int64, bounds []int64) {
	if ms < 0 {
		ms = 0
	}
	if l.Buckets == nil {
		l.Buckets = make([]int64, len(bounds)+1)
	}
	l.Count++
	l.TotalMillis += ms
	if ms > l.MaxMillis {
		l.MaxMillis = ms
	}
	for i, bound := range bounds {
		if ms <= bound {
			l.Buckets[i]++
			return
		}
	}
	l.Buckets[len(bounds)]++
}

// Add folds another distribution into this one.
func (l *Latency) Add(o Latency) {
	if o.Count == 0 {
		return
	}
	if l.Buckets == nil {
		l.Buckets = make([]int64, len(LatencyBounds)+1)
	}
	l.Count += o.Count
	l.TotalMillis += o.TotalMillis
	if o.MaxMillis > l.MaxMillis {
		l.MaxMillis = o.MaxMillis
	}
	for i := range o.Buckets {
		if i < len(l.Buckets) {
			l.Buckets[i] += o.Buckets[i]
		}
	}
}

// MeanMillis is the arithmetic mean, or zero when nothing was observed.
func (l Latency) MeanMillis() float64 {
	if l.Count == 0 {
		return 0
	}
	return float64(l.TotalMillis) / float64(l.Count)
}

// Band returns the label of the band the q-th connection falls in — the
// bucketed answer to "how slow is the slow end". An empty distribution is "—".
func (l Latency) Band(q float64) string { return l.band(q, LatencyBands) }

func (l Latency) band(q float64, bands []string) string {
	if l.Count == 0 {
		return "—"
	}
	rank := int64(float64(l.Count)*q + 0.5)
	if rank < 1 {
		rank = 1
	}
	var seen int64
	for i, n := range l.Buckets {
		seen += n
		if seen >= rank && i < len(bands) {
			return bands[i]
		}
	}
	return bands[len(bands)-1]
}

// HostStat is the accumulated traffic to one host FatLine allowed. Declared is
// filled in by the Monitor from the policy (the engine leaves it false): a
// reached host that is not declared is a policy-drift red flag.
type HostStat struct {
	// App and Namespace are which application reached it. Rows are keyed by
	// them as well as by host, because two applications talking to the same
	// host are two facts: merging them reports bytes nobody can attribute,
	// which is the gap ADR 0013 decision 7 closed for denials and left open
	// here.
	//
	// Declared stays trustworthy under that split: a row exists only because
	// FatLine allowed the connection, and FatLine allows against the calling
	// application's own declarations. A false here therefore means Shrike's
	// copy of the policy has drifted from FatLine's, which is what the flag is
	// for.
	App       string `json:"app,omitempty"`
	Namespace string `json:"namespace,omitempty"`
	Host      string `json:"host"`
	Port      string `json:"port,omitempty"`
	Declared  bool   `json:"declared"`
	Allows    int64  `json:"allows"`
	// Fails counts allowed connections that could not be established. It is
	// not a violation and never alerts: the policy was satisfied and the
	// network was not.
	Fails     int64     `json:"fails,omitempty"`
	BytesUp   int64     `json:"bytes_up"`
	BytesDown int64     `json:"bytes_down"`
	Latency   Latency   `json:"latency,omitzero"`
	LastSeen  time.Time `json:"last_seen,omitzero"`
}

// AppStat is one application's whole network picture, rolled up across every
// host it reached. It is what a resource report reads: an operator asking
// "what is this application doing on the network" wants one row per
// application, not one per destination.
type AppStat struct {
	App       string    `json:"app,omitempty"`
	Namespace string    `json:"namespace,omitempty"`
	Hosts     int       `json:"hosts"`
	Allows    int64     `json:"allows"`
	Denies    int64     `json:"denies"`
	Fails     int64     `json:"fails"`
	BytesUp   int64     `json:"bytes_up"`
	BytesDown int64     `json:"bytes_down"`
	Latency   Latency   `json:"latency,omitzero"`
	LastSeen  time.Time `json:"last_seen,omitzero"`
}

// TunnelStat is one tunnel peer's use of one stream route: the operator or a
// keeper reaching an in-instance service through the public tunnel.
//
// It is kept apart from the application tables on purpose. A tunnel stream is
// not egress and it has no application; folded into them it became the
// "(unidentified)" row, which is where walk finding 1 lost which device a
// refusal was about.
//
// Peer is the opaque leaf token FatLine computed from the verified leaf. Only
// the operator's machine can map it to a device. It lives in this in-memory
// picture, served on loopback and reached over the operator's route alone, and
// is never logged. Empty Role and Peer are a FatLine older than attribution.
type TunnelStat struct {
	Role string `json:"role,omitempty"`
	Peer string `json:"peer,omitempty"`
	// Route is the configured route the stream named, or UnknownRoute for
	// every name that is not one: those are folded into one row per peer.
	Route string `json:"route"`
	// Relayed counts streams opened and copied to their end.
	Relayed int64 `json:"relayed"`
	// Refused counts streams FatLine would not open, by reason in Reasons.
	Refused int64            `json:"refused"`
	Reasons map[string]int64 `json:"reasons,omitempty"`
	// Failed counts permitted streams whose service did not answer. Not a
	// refusal, and never an alert.
	Failed    int64     `json:"failed"`
	BytesUp   int64     `json:"bytes_up"`
	BytesDown int64     `json:"bytes_down"`
	LastSeen  time.Time `json:"last_seen,omitzero"`
}

// Violation is a denied egress class (reason+host) with its running count,
// effective severity, and timing.
type Violation struct {
	Severity Severity `json:"severity"`
	// App and Namespace are which application did this. Empty only
	// when FatLine could not identify the caller at all, which is its
	// own reason (ADR 0013 decision 6).
	App       string    `json:"app,omitempty"`
	Namespace string    `json:"namespace,omitempty"`
	Host      string    `json:"host"`
	Port      string    `json:"port,omitempty"`
	Proto     string    `json:"proto,omitempty"`
	SNI       string    `json:"sni,omitempty"`
	Reason    string    `json:"reason"`
	Count     int64     `json:"count"`
	FirstSeen time.Time `json:"first_seen"`
	LastSeen  time.Time `json:"last_seen"`
}

// Inspector accumulates egress statistics and a violation table from the event
// stream, raising alerts on denials. Safe for concurrent Record.
type Inspector struct {
	alerter Alerter
	window  time.Duration

	mu         sync.Mutex
	events     int64
	allowed    map[string]*HostStat
	violations map[string]*vrec

	// tunnel is the per-peer, per-route stream table, and tunnelAlerts the
	// dedupe state for its refusals, per role, reason and route and never per
	// peer. Neither is ever read into the application tables above. Both are
	// bounded: peers are the leaves this instance admits, routes the closed
	// list plus UnknownRoute, and reasons FatLine's fixed set.
	tunnel       map[string]*TunnelStat
	tunnelAlerts map[string]*vrec

	// calls is the table of calls between applications, and callAlerts the
	// dedupe state for the refused ones. Both are bounded too: caller and callee
	// are applications of the policy, or the callee is UnknownApp.
	calls      map[string]*CallStat
	callAlerts map[string]*vrec
}

// vrec is the internal violation record: the public Violation plus the last
// time an alert was raised for it (for rate-limiting).
type vrec struct {
	Violation
	lastAlertAt time.Time
}

// raises counts one more refusal into v, whose reason has the severity base, and
// reports whether it is to be raised: on first sighting, on any severity
// increase (e.g. a burst crossing the threshold mid-window), or once per window
// for an ongoing class. Caller holds the lock.
func (i *Inspector) raises(v *vrec, base Severity, now time.Time) bool {
	v.Count++
	v.LastSeen = now
	prev := v.Severity
	v.Severity = base
	if v.Count >= burstThreshold {
		v.Severity = escalate(base)
	}
	if v.Count != 1 && v.Severity.rank() <= prev.rank() && now.Sub(v.lastAlertAt) < i.window {
		return false
	}
	v.lastAlertAt = now
	return true
}

// alert is v as it is raised, with the text for the operator.
func (v *vrec) alert(message string) Alert {
	return Alert{
		Severity:  v.Severity,
		App:       v.App,
		Namespace: v.Namespace,
		Host:      v.Host,
		Port:      v.Port,
		Proto:     v.Proto,
		SNI:       v.SNI,
		Reason:    v.Reason,
		Count:     v.Count,
		FirstSeen: v.FirstSeen,
		LastSeen:  v.LastSeen,
		Message:   message,
	}
}

// New builds an Inspector. A nil alerter logs via slog; a window <= 0 uses 1m.
func New(alerter Alerter, window time.Duration) *Inspector {
	if alerter == nil {
		alerter = SlogAlerter{}
	}
	if window <= 0 {
		window = time.Minute
	}
	return &Inspector{
		alerter:      alerter,
		window:       window,
		allowed:      make(map[string]*HostStat),
		violations:   make(map[string]*vrec),
		tunnel:       make(map[string]*TunnelStat),
		tunnelAlerts: make(map[string]*vrec),
		calls:        make(map[string]*CallStat),
		callAlerts:   make(map[string]*vrec),
	}
}

// Record folds one event into the running picture and raises an alert if it is
// a denial that warrants one. It is the event.Sink hot-path body.
func (i *Inspector) Record(e event.Event) {
	now := time.Now()
	i.mu.Lock()
	i.events++
	var alert *Alert
	// What is not egress first. A tunnel stream by Proto rather than by
	// PeerRole: an older FatLine sends stream events with no peer, and they
	// still belong here and not in an application's row.
	switch {
	case e.Proto == event.ProtoStream:
		alert = i.recordTunnel(e, now)
	case e.Proto == event.ProtoCall:
		alert = i.recordCall(e, now)
	case e.Kind == event.Allow:
		i.recordAllow(e, now)
	case e.Kind == event.Close:
		i.recordClose(e, now)
	case e.Kind == event.Fail:
		i.recordFail(e, now)
	case e.Kind == event.Deny:
		alert = i.recordDeny(e, now)
	}
	i.mu.Unlock()
	// Raise outside the lock so a slow Alerter cannot stall event processing or
	// deadlock against a Snapshot read.
	if alert != nil {
		i.alerter.Alert(*alert)
	}
}

// statFor returns the stat record for one application's traffic to one host,
// creating it on first sight. Caller holds the lock.
//
// Keyed by application as well as host, for the reason the violation table is:
// two applications reaching the same host are two facts, and a single merged
// row reports bytes nobody can attribute to anyone.
func (i *Inspector) statFor(e event.Event, now time.Time) *HostStat {
	key := e.Tenant + "\x00" + e.App + "\x00" + e.Host + "\x00" + e.Port
	s := i.allowed[key]
	if s == nil {
		s = &HostStat{App: e.App, Namespace: e.Tenant, Host: e.Host}
		i.allowed[key] = s
	}
	if e.Port != "" {
		s.Port = e.Port
	}
	s.LastSeen = now
	return s
}

func (i *Inspector) recordAllow(e event.Event, now time.Time) {
	i.statFor(e, now).Allows++
}

func (i *Inspector) recordClose(e event.Event, now time.Time) {
	s := i.statFor(e, now)
	s.BytesUp += e.BytesUp
	s.BytesDown += e.BytesDown
	if e.DialMillis > 0 {
		s.Latency.Observe(e.DialMillis)
	}
}

// recordFail folds an allowed connection that could not be established.
//
// It raises no alert, deliberately. An unreachable host is not a policy
// violation, and routing it through the violation table would put a network
// outage in front of an operator as something to fix in a manifest.
func (i *Inspector) recordFail(e event.Event, now time.Time) {
	s := i.statFor(e, now)
	s.Fails++
	if e.DialMillis > 0 {
		s.Latency.Observe(e.DialMillis)
	}
}

func (i *Inspector) recordDeny(e event.Event, now time.Time) *Alert {
	// Keyed by application as well as by reason and host. Two applications
	// denied the same host are two different violations with two different
	// remedies — one is reaching somewhere it never declared, the other may
	// simply need the host adding to its manifest — and merging them would
	// report a count nobody can act on (ADR 0013 decision 7).
	key := e.Tenant + "\x00" + e.App + "\x00" + e.Reason + "\x00" + e.Host
	v := i.violations[key]
	if v == nil {
		v = &vrec{Violation: Violation{
			App:       e.App,
			Namespace: e.Tenant,
			Host:      e.Host,
			Port:      e.Port,
			Proto:     e.Proto,
			SNI:       e.SNI,
			Reason:    e.Reason,
			FirstSeen: now,
		}}
		i.violations[key] = v
	}
	if e.SNI != "" {
		v.SNI = e.SNI
	}
	if e.Port != "" {
		v.Port = e.Port
	}

	if !i.raises(v, severityForReason(e.Reason), now) {
		return nil
	}
	a := v.alert(message(v.Reason, v.Host, v.App, v.Count))
	return &a
}

// severityForTunnel maps a tunnel-stream refusal to its base severity. A
// keeper asking for the operator's route, or anyone naming a route that does
// not exist, is a credential being used for something it was not issued for;
// an ordinal out of range is a client out of step with the instance.
func severityForTunnel(reason string) Severity {
	if reason == event.ReasonBadOrdinal {
		return Info
	}
	return Warning
}

// UnknownRoute is the one route every unknown_route refusal is recorded under,
// in the tunnel table and in its alerts.
//
// The name a peer asks for is the peer's own text. Kept per name, every new
// one became a new row and a new alert key that nothing evicts, so a single
// admitted leaf could grow this picture without bound by naming routes. That
// a route did not exist is the finding; which text was tried is in FatLine's
// own log line, cut to a bound there.
const UnknownRoute = "(unknown route)"

// recordTunnel folds one tunnel-stream event into the tunnel table, and
// returns an alert for a refusal that warrants one. Caller holds the lock.
func (i *Inspector) recordTunnel(e event.Event, now time.Time) *Alert {
	// A FatLine older than attribution emitted a stream dial failure as a
	// Deny. The route was permitted and the service did not answer, which is
	// what Fail means (event.ReasonDialFailed rides Fail, never Deny), so it
	// is read as one here: counted, and never raised as a refusal.
	if e.Kind == event.Deny && e.Reason == event.ReasonDialFailed {
		e.Kind = event.Fail
	}
	route := e.Host
	if e.Reason == event.ReasonUnknownRoute {
		route = UnknownRoute
	}

	key := e.PeerRole + "\x00" + e.PeerToken + "\x00" + route
	t := i.tunnel[key]
	if t == nil {
		t = &TunnelStat{Role: e.PeerRole, Peer: e.PeerToken, Route: route}
		i.tunnel[key] = t
	}
	t.LastSeen = now
	switch e.Kind {
	case event.Allow:
		// The bytes ride the Allow: a stream has no Close of its own.
		t.Relayed++
		t.BytesUp += e.BytesUp
		t.BytesDown += e.BytesDown
		return nil
	case event.Fail:
		t.Failed++
		return nil
	case event.Deny:
	default:
		return nil
	}
	t.Refused++
	if t.Reasons == nil {
		t.Reasons = map[string]int64{}
	}
	t.Reasons[e.Reason]++

	// Deduplicated by role, reason and route, with the window and burst rules
	// application violations use: one stray refusal is raised, a repeat is
	// coalesced into the count, and a burst escalates.
	//
	// Never by peer. The alert is logged where the provider reads it, and
	// keyed per leaf token it would say how many distinct leaves were refused
	// (each one's first refusal is a new count=1 line) and link later lines to
	// the same leaf by its running count: a weaker form of the token the line
	// leaves out (ADR 0015 decision 7). The per-leaf counts stay in the
	// tunnel table above, read over the operator's route alone.
	akey := e.PeerRole + "\x00" + e.Reason + "\x00" + route
	v := i.tunnelAlerts[akey]
	if v == nil {
		v = &vrec{Violation: Violation{Host: route, Proto: e.Proto, Reason: e.Reason, FirstSeen: now}}
		i.tunnelAlerts[akey] = v
	}
	if !i.raises(v, severityForTunnel(e.Reason), now) {
		return nil
	}
	a := v.alert(tunnelMessage(e.PeerRole, v.Reason, v.Host, v.Count))
	a.PeerRole = e.PeerRole
	return &a
}

// tunnelMessage renders a tunnel refusal. It names the role and the route and
// nothing that identifies a device: the token stays in the picture, and the
// count is the role's.
func tunnelMessage(role, reason, route string, count int64) string {
	who := "a tunnel peer"
	switch role {
	case event.PeerKeeper:
		who = "a keeper leaf"
	case event.PeerOperator:
		who = "the operator's leaf"
	}
	switch reason {
	case event.ReasonRoleRefused:
		return fmt.Sprintf("%s asked for route %q, which is the operator's alone; %d attempt(s)", who, route, count)
	case event.ReasonUnknownRoute:
		// No name: every unknown route is UnknownRoute here, and the name the
		// peer chose is its own text.
		return fmt.Sprintf("%s asked for a route that does not exist; %d attempt(s)", who, count)
	case event.ReasonBadOrdinal:
		return fmt.Sprintf("%s named a replica of %q outside its range; %d attempt(s)", who, route, count)
	default:
		return fmt.Sprintf("%s was refused route %q (%s); %d attempt(s)", who, route, reason, count)
	}
}

// message renders the operator-facing alert text for a violation class.
func message(reason, host, app string, count int64) string {
	// Named where it is known. An alert that says "application" when it could
	// say which one leaves an operator to guess, and with per-application
	// policy the guess is the whole question.
	who := "application"
	if app != "" {
		who = fmt.Sprintf("application %q", app)
	}
	switch reason {
	case event.ReasonSNIMismatch:
		return fmt.Sprintf("%s: TLS server_name did not match the allowed CONNECT authority %q (possible domain-fronting or MITM); %d attempt(s)", who, host, count)
	case event.ReasonInternalAddress:
		return fmt.Sprintf("%s: the approved host %q leads to an address inside the instance or a private network, not to the internet (possible DNS rebinding); %d attempt(s)", who, host, count)
	case event.ReasonCleartext:
		return fmt.Sprintf("%s attempted cleartext http:// to %q, denied by default; %d attempt(s)", who, host, count)
	case event.ReasonUnknownApp:
		return fmt.Sprintf("an unidentified caller attempted %q; it presented no credential FatLine recognises, so no declarations could be enforced for it; %d attempt(s)", host, count)
	default:
		return fmt.Sprintf("%s reached undeclared host %q, denied by default; %d attempt(s)", who, host, count)
	}
}

// Events returns the number of events processed.
func (i *Inspector) Events() int64 {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.events
}

// Allowed returns the traffic stats for what FatLine allowed, one row per
// application and host, sorted by application then host. The returned slice is
// a copy, and so is each row's latency buckets — a caller must not be handed a
// slice the engine keeps writing to.
func (i *Inspector) Allowed() []HostStat {
	i.mu.Lock()
	defer i.mu.Unlock()
	out := make([]HostStat, 0, len(i.allowed))
	for _, s := range i.allowed {
		row := *s
		row.Latency.Buckets = append([]int64(nil), s.Latency.Buckets...)
		out = append(out, row)
	}
	slices.SortFunc(out, func(a, b HostStat) int {
		if c := strings.Compare(a.App, b.App); c != 0 {
			return c
		}
		if c := strings.Compare(a.Host, b.Host); c != 0 {
			return c
		}
		return strings.Compare(a.Port, b.Port)
	})
	return out
}

// Apps rolls the picture up to one row per application: what it reached, how
// much it moved, how often it could not get there, and how long connecting
// took. Denials are counted here too, from the violation table, so an
// application's network row is complete without a reader joining two tables.
func (i *Inspector) Apps() []AppStat {
	i.mu.Lock()
	defer i.mu.Unlock()

	byApp := map[string]*AppStat{}
	get := func(namespace, app string, now time.Time) *AppStat {
		key := namespace + "\x00" + app
		a := byApp[key]
		if a == nil {
			a = &AppStat{App: app, Namespace: namespace}
			byApp[key] = a
		}
		if now.After(a.LastSeen) {
			a.LastSeen = now
		}
		return a
	}
	for _, s := range i.allowed {
		a := get(s.Namespace, s.App, s.LastSeen)
		a.Hosts++
		a.Allows += s.Allows
		a.Fails += s.Fails
		a.BytesUp += s.BytesUp
		a.BytesDown += s.BytesDown
		a.Latency.Add(s.Latency)
	}
	for _, v := range i.violations {
		get(v.Namespace, v.App, v.LastSeen).Denies += v.Count
	}

	out := make([]AppStat, 0, len(byApp))
	for _, a := range byApp {
		out = append(out, *a)
	}
	slices.SortFunc(out, func(a, b AppStat) int {
		if c := strings.Compare(a.App, b.App); c != 0 {
			return c
		}
		return strings.Compare(a.Namespace, b.Namespace)
	})
	return out
}

// Tunnel returns the tunnel-stream table, one row per peer and route (every
// unknown route one UnknownRoute row), sorted by role, then peer, then route.
// The returned slice is a copy, and so is each row's reasons map.
func (i *Inspector) Tunnel() []TunnelStat {
	i.mu.Lock()
	defer i.mu.Unlock()
	out := make([]TunnelStat, 0, len(i.tunnel))
	for _, t := range i.tunnel {
		row := *t
		row.Reasons = maps.Clone(t.Reasons)
		out = append(out, row)
	}
	slices.SortFunc(out, func(a, b TunnelStat) int {
		if c := strings.Compare(a.Role, b.Role); c != 0 {
			return c
		}
		if c := strings.Compare(a.Peer, b.Peer); c != 0 {
			return c
		}
		return strings.Compare(a.Route, b.Route)
	})
	return out
}

// Violations returns the violation table, most severe first (then by host and
// reason). The returned slice is a copy.
func (i *Inspector) Violations() []Violation {
	i.mu.Lock()
	defer i.mu.Unlock()
	out := make([]Violation, 0, len(i.violations))
	for _, v := range i.violations {
		out = append(out, v.Violation)
	}
	slices.SortFunc(out, func(a, b Violation) int {
		if r := b.Severity.rank() - a.Severity.rank(); r != 0 {
			return r
		}
		if c := strings.Compare(a.Host, b.Host); c != 0 {
			return c
		}
		return strings.Compare(a.Reason, b.Reason)
	})
	return out
}
