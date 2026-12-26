package inspector

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/sofmon/farcast/fatline/event"
)

// CallStat is one application's calls to another (ADR 0022 decision 8).
//
// Calls are kept apart from the other tables, as tunnel streams are: a call is
// not egress, and in HostStat it would look like a host that nobody declared.
type CallStat struct {
	// App and Namespace are the caller.
	App       string `json:"app,omitempty"`
	Namespace string `json:"namespace,omitempty"`
	// CalleeApp and CalleeNamespace are the application it called. CalleeApp is
	// UnknownApp, and CalleeNamespace empty, for every name that belongs to
	// none: those are folded into one row per caller.
	CalleeApp       string `json:"callee_app"`
	CalleeNamespace string `json:"callee_namespace,omitempty"`
	// Declared is filled in by the Monitor from the policy it has now.
	Declared bool `json:"declared"`

	Allows int64 `json:"allows"`
	Closes int64 `json:"closes"`
	// Refused counts the calls FatLine did not carry, by reason. Some of them
	// are among Allows too: whether a caller begins TLS for the right name shows
	// only once its call is open.
	Refused map[string]int64 `json:"refused,omitempty"`
	// Failed counts allowed calls that did not come about, by reason. Never an
	// alert: the policy was satisfied, and the called application or its room
	// was not there.
	Failed    map[string]int64 `json:"failed,omitempty"`
	BytesUp   int64            `json:"bytes_up"`
	BytesDown int64            `json:"bytes_down"`
	// Latency is how long reaching the called application took, and Open how
	// long calls stayed open. A caller sends many requests over one call, so
	// neither is the time of a request.
	Latency   Latency   `json:"latency,omitzero"`
	Open      Duration  `json:"open,omitzero"`
	FirstSeen time.Time `json:"first_seen,omitzero"`
	LastSeen  time.Time `json:"last_seen,omitzero"`
}

// UnknownApp is the callee that every unknown_callee refusal is recorded under.
// The name asked for is the caller's own text, and kept per name it would let
// one application grow this picture without bound, as UnknownRoute says.
const UnknownApp = "(unknown app)"

// recordCall folds one event of a call into the call table, and returns an alert
// for a refusal that warrants one. Caller holds the lock.
func (i *Inspector) recordCall(e event.Event, now time.Time) *Alert {
	if e.CalleeApp == "" {
		e.CalleeTenant, e.CalleeApp, e.Host = "", UnknownApp, UnknownApp
	}
	key := strings.Join([]string{e.Tenant, e.App, e.CalleeTenant, e.CalleeApp}, "\x00")
	c := i.calls[key]
	if c == nil {
		c = &CallStat{
			App: e.App, Namespace: e.Tenant, CalleeApp: e.CalleeApp, CalleeNamespace: e.CalleeTenant,
			FirstSeen: now, Refused: map[string]int64{}, Failed: map[string]int64{},
		}
		i.calls[key] = c
	}
	c.LastSeen = now
	c.BytesUp += e.BytesUp
	c.BytesDown += e.BytesDown
	if e.DialMillis > 0 {
		c.Latency.Observe(e.DialMillis)
	}
	if e.DurationMillis > 0 {
		c.Open.Observe(e.DurationMillis)
	}
	switch e.Kind {
	case event.Allow:
		c.Allows++
	case event.Close:
		c.Closes++
	case event.Fail:
		c.Failed[e.Reason]++
	case event.Deny:
		c.Refused[e.Reason]++
		return i.callRefused(e, key, now)
	}
	return nil
}

// callRefused counts a refusal per caller, reason and callee.
func (i *Inspector) callRefused(e event.Event, key string, now time.Time) *Alert {
	key += "\x00" + e.Reason
	v := i.callAlerts[key]
	if v == nil {
		v = &vrec{Violation: Violation{
			App: e.App, Namespace: e.Tenant, Host: e.Host, Port: e.Port, Proto: e.Proto,
			Reason: e.Reason, FirstSeen: now,
		}}
		i.callAlerts[key] = v
	}
	if e.SNI != "" {
		v.SNI = e.SNI
	}
	if !i.raises(v, severityForReason(e.Reason), now) {
		return nil
	}
	a := v.alert(callMessage(e, v.Count))
	a.CalleeApp, a.CalleeNamespace = e.CalleeApp, e.CalleeTenant
	return &a
}

// callMessage renders a refused call. The name of an unknown callee is the
// caller's text, so it is not repeated.
func callMessage(e event.Event, count int64) string {
	from := fmt.Sprintf("application %q of %q", e.App, e.Tenant)
	to := fmt.Sprintf("application %q of %q", e.CalleeApp, e.CalleeTenant)
	switch e.Reason {
	case event.ReasonUnknownCallee:
		return fmt.Sprintf("%s called a name that belongs to no application; %d attempt(s)", from, count)
	case event.ReasonCallNotDeclared:
		return fmt.Sprintf("%s called %s, which its manifest does not declare; %d attempt(s)", from, to, count)
	case event.ReasonSNIMismatch:
		return fmt.Sprintf("%s opened a call to %s and then began TLS for another name; %d attempt(s)", from, to, count)
	case event.ReasonCleartext:
		return fmt.Sprintf("%s called %s without TLS; %d attempt(s)", from, to, count)
	default:
		return fmt.Sprintf("%s was refused a call to %s (%s); %d attempt(s)", from, to, e.Reason, count)
	}
}

// Calls returns the call table, one row per caller and callee, sorted by them.
// The returned slice is a copy, and so is all it holds.
func (i *Inspector) Calls() []CallStat {
	i.mu.Lock()
	defer i.mu.Unlock()
	out := make([]CallStat, 0, len(i.calls))
	for _, c := range i.calls {
		row := *c
		row.Refused, row.Failed = maps.Clone(c.Refused), maps.Clone(c.Failed)
		row.Latency.Buckets = slices.Clone(c.Latency.Buckets)
		row.Open.Buckets = slices.Clone(c.Open.Buckets)
		out = append(out, row)
	}
	slices.SortFunc(out, func(a, b CallStat) int {
		return slices.Compare(
			[]string{a.Namespace, a.App, a.CalleeNamespace, a.CalleeApp},
			[]string{b.Namespace, b.App, b.CalleeNamespace, b.CalleeApp})
	})
	return out
}

// DurationBounds and DurationBands are LatencyBounds and LatencyBands for how
// long something stayed open: seconds to an hour, in milliseconds.
var (
	DurationBounds = []int64{1_000, 10_000, 60_000, 600_000, 3_600_000}
	DurationBands  = []string{"≤1s", "≤10s", "≤1m", "≤10m", "≤1h", ">1h"}
)

// Duration is a Latency counted in DurationBounds.
type Duration Latency

// Observe records one duration in milliseconds.
func (d *Duration) Observe(ms int64) { (*Latency)(d).observe(ms, DurationBounds) }

// Band returns the label of the band the q-th duration falls in.
func (d Duration) Band(q float64) string { return Latency(d).band(q, DurationBands) }
