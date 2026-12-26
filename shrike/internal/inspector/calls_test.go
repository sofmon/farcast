package inspector

import (
	"bytes"
	"fmt"
	"log/slog"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/fatline/event"
)

// aCall is an event of shop/web calling shop/api.
func aCall(kind event.Kind, reason string) event.Event {
	return event.Event{
		Kind: kind, Reason: reason, Proto: event.ProtoCall, Host: "api.shop.app.farcast", Port: "443",
		Tenant: "shop", App: "web", CalleeTenant: "shop", CalleeApp: "api",
	}
}

// One row holds everything about one caller and one callee, and what happens to
// it is counted where it belongs.
func TestACallHasARowOfItsOwn(t *testing.T) {
	al := &capAlerter{}
	i := New(al, time.Hour)
	i.Record(aCall(event.Allow, ""))
	end := aCall(event.Close, "")
	end.BytesUp, end.BytesDown, end.DialMillis, end.DurationMillis = 100, 2000, 3, 45_000
	i.Record(end)
	for _, reason := range []string{event.ReasonDialFailed, event.ReasonCalleeSilent, event.ReasonCalleeNotTLS, event.ReasonCapacity, event.ReasonCapacity} {
		i.Record(aCall(event.Allow, ""))
		i.Record(aCall(event.Fail, reason))
	}
	if al.count() != 0 {
		t.Errorf("%d alerts for calls that were allowed; the last: %+v", al.count(), al.last())
	}
	i.Record(aCall(event.Deny, event.ReasonCallNotDeclared))

	rows := i.Calls()
	if len(rows) != 1 {
		t.Fatalf("%d rows, want 1: %+v", len(rows), rows)
	}
	c := rows[0]
	if c.Namespace != "shop" || c.App != "web" || c.CalleeNamespace != "shop" || c.CalleeApp != "api" {
		t.Errorf("the row is of %+v", c)
	}
	if c.Allows != 6 || c.Closes != 1 || c.BytesUp != 100 || c.BytesDown != 2000 || c.FirstSeen.IsZero() || c.LastSeen.Before(c.FirstSeen) {
		t.Errorf("the row says %+v", c)
	}
	if want := (map[string]int64{"dial_failed": 1, "callee_silent": 1, "callee_not_tls": 1, "capacity": 2}); !maps.Equal(c.Failed, want) {
		t.Errorf("failed %v, want %v", c.Failed, want)
	}
	if want := (map[string]int64{"call_not_declared": 1}); !maps.Equal(c.Refused, want) {
		t.Errorf("refused %v, want %v", c.Refused, want)
	}
	if c.Latency.Band(0.9) != "≤5ms" || c.Open.Band(0.9) != "≤1m" || c.Open.MaxMillis != 45_000 {
		t.Errorf("reached in %s, open %s of %d", c.Latency.Band(0.9), c.Open.Band(0.9), c.Open.MaxMillis)
	}

	// What was handed out is a copy.
	c.Failed["capacity"], c.Refused["x"], c.Open.Buckets[0], c.Latency.Buckets[0] = 99, 1, 99, 99
	if again := i.Calls()[0]; again.Failed["capacity"] != 2 || len(again.Refused) != 1 || again.Open.Buckets[0] != 0 || again.Latency.Buckets[0] != 1 {
		t.Errorf("a reader can write to the table: %+v", again)
	}
}

// A call is no egress. In the other tables it would look like a host nobody
// declared, or like traffic to the internet.
func TestACallIsInNoOtherTable(t *testing.T) {
	i := New(&capAlerter{}, time.Hour)
	for _, e := range []event.Event{
		aCall(event.Allow, ""), aCall(event.Close, ""), aCall(event.Fail, event.ReasonCapacity),
		aCall(event.Deny, event.ReasonCallNotDeclared), aCall(event.Deny, event.ReasonUnknownCallee),
		aCall(event.Deny, event.ReasonSNIMismatch), aCall(event.Deny, event.ReasonCleartext),
	} {
		i.Record(e)
	}
	if a, v, p, s := i.Allowed(), i.Violations(), i.Apps(), i.Tunnel(); len(a)+len(v)+len(p)+len(s) != 0 {
		t.Errorf("calls are in other tables: hosts %+v, violations %+v, applications %+v, tunnel %+v", a, v, p, s)
	}
	if i.Events() != 7 {
		t.Errorf("%d events counted, want 7", i.Events())
	}
}

// Who called whom are four words, and each keeps its row apart.
func TestEveryPairOfApplicationsIsARow(t *testing.T) {
	i := New(&capAlerter{}, time.Hour)
	for _, w := range [][4]string{
		{"shop", "web", "shop", "api"}, {"shop", "api", "shop", "web"}, {"shop", "web", "shop", "mail"},
		{"blog", "web", "blog", "api"}, {"blog", "web", "shop", "api"}, {"shop", "cron", "shop", "api"},
	} {
		e := aCall(event.Allow, "")
		e.Tenant, e.App, e.CalleeTenant, e.CalleeApp = w[0], w[1], w[2], w[3]
		i.Record(e)
		i.Record(e)
	}
	var got []string
	for _, c := range i.Calls() {
		got = append(got, fmt.Sprintf("%s/%s>%s/%s=%d", c.Namespace, c.App, c.CalleeNamespace, c.CalleeApp, c.Allows))
	}
	if want := "blog/web>blog/api=2 blog/web>shop/api=2 shop/api>shop/web=2 shop/cron>shop/api=2 shop/web>shop/api=2 shop/web>shop/mail=2"; strings.Join(got, " ") != want {
		t.Errorf("rows\n%s\nwant\n%s", strings.Join(got, " "), want)
	}
}

// An application that tries one name after another gets one row and one line of
// alerts, and none of the names is kept.
func TestUnknownCalleesFoldIntoOneRow(t *testing.T) {
	al := &capAlerter{}
	i := New(al, time.Hour)
	for n := range 5000 {
		e := aCall(event.Deny, event.ReasonUnknownCallee)
		e.CalleeTenant, e.CalleeApp, e.Host = "", "", fmt.Sprintf("guess-%d.shop.app.farcast", n)
		i.Record(e)
	}
	other := aCall(event.Deny, event.ReasonUnknownCallee)
	other.App, other.CalleeTenant, other.CalleeApp, other.Host = "cron", "", "", "guess.shop.app.farcast"
	i.Record(other)
	rows := i.Calls()
	if len(rows) != 2 || rows[1].App != "web" || rows[1].CalleeApp != UnknownApp || rows[1].CalleeNamespace != "" || rows[1].Refused[event.ReasonUnknownCallee] != 5000 {
		t.Fatalf("rows %+v; want one for each caller, of %s", rows, UnknownApp)
	}
	// The first, the burst, and the other caller's first.
	if al.count() != 3 {
		t.Errorf("%d alerts, want 3", al.count())
	}
	for _, a := range al.alerts {
		if strings.Contains(fmt.Sprintf("%+v", a), "guess") {
			t.Errorf("an alert repeats what the caller asked for: %+v", a)
		}
	}
}

// Refusals are raised for each caller, reason and callee, by the rules every
// violation has.
func TestARefusedCallIsRaised(t *testing.T) {
	for _, tc := range []struct {
		reason   string
		severity Severity
		says     string
	}{
		{event.ReasonCallNotDeclared, Warning, `application "web" of "shop" called application "api" of "shop", which its manifest does not declare; 1 attempt(s)`},
		{event.ReasonSNIMismatch, Critical, `began TLS for another name`},
		{event.ReasonCleartext, Info, `without TLS`},
		{"something_new", Warning, `something_new`},
	} {
		al := &capAlerter{}
		i := New(al, time.Hour)
		for range 3 {
			i.Record(aCall(event.Deny, tc.reason))
		}
		if al.count() != 1 {
			t.Fatalf("%s: %d alerts for three in a row, want 1", tc.reason, al.count())
		}
		a := al.last()
		if a.Severity != tc.severity || !strings.Contains(a.Message, tc.says) || a.App != "web" || a.Namespace != "shop" || a.CalleeApp != "api" || a.CalleeNamespace != "shop" || a.Proto != event.ProtoCall {
			t.Errorf("%s: %+v; want %s, saying %q", tc.reason, a, tc.severity, tc.says)
		}
		otherCallee, otherCaller := aCall(event.Deny, tc.reason), aCall(event.Deny, tc.reason)
		otherCallee.CalleeApp, otherCaller.App = "mail", "cron"
		i.Record(otherCallee)
		i.Record(otherCaller)
		if al.count() != 3 {
			t.Errorf("%s: %d alerts; another callee and another caller each want their own", tc.reason, al.count())
		}
		for range burstThreshold {
			i.Record(aCall(event.Deny, tc.reason))
		}
		if a := al.last(); a.Severity != escalate(tc.severity) && tc.severity != Critical {
			t.Errorf("%s: a burst is %s, want %s", tc.reason, a.Severity, escalate(tc.severity))
		}
	}
}

func TestTheAlertLineNamesBothApplications(t *testing.T) {
	var buf bytes.Buffer
	i := New(SlogAlerter{Logger: slog.New(slog.NewTextHandler(&buf, nil))}, time.Hour)
	i.Record(aCall(event.Deny, event.ReasonCallNotDeclared))
	for _, want := range []string{"call between applications refused", "namespace=shop", "app=web", "callee_namespace=shop", "callee_app=api", "reason=call_not_declared", "level=WARN"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("%q is not in %s", want, buf.String())
		}
	}
}

func TestDurationLadder(t *testing.T) {
	var d Duration
	if d.Band(0.9) != "—" {
		t.Errorf("nothing observed is %q", d.Band(0.9))
	}
	for _, ms := range []int64{1, 1000, 1001, 10_000, 60_000, 600_000, 3_600_000, 3_600_001} {
		d.Observe(ms)
	}
	if want := []int64{2, 2, 1, 1, 1, 1}; fmt.Sprint(d.Buckets) != fmt.Sprint(want) {
		t.Errorf("buckets %v, want %v", d.Buckets, want)
	}
	if d.Band(0.25) != "≤1s" || d.Band(1) != ">1h" {
		t.Errorf("bands %s, %s", d.Band(0.25), d.Band(1))
	}
}
