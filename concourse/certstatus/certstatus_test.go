package certstatus

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/concourse/dnsrecords"
	"github.com/sofmon/farcast/concourse/internal/strictjson"
)

var noon = time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

const account = "https://dv.acme-v02.api.pki.goog/acct/7"

func good() Hostname {
	return Hostname{
		Hostname: "site.example", State: Good, Namespace: "farcast-shop", Application: "web",
		CAA: dnsrecords.Right, TXT: dnsrecords.Right, Right: At(noon.Add(-time.Hour)),
		Begins: At(noon), Ends: At(noon.AddDate(0, 0, 90)), Renew: At(noon.AddDate(0, 0, 60)), Serial: "0a1b",
		Day: "2026-12-25", Orders: 1, Rekey: 1, ToRevoke: 1,
	}
}

func record() *Document {
	return &Document{
		Version: Version, Looked: At(noon.Add(time.Minute)), Revision: 7, Account: account, Rekey: 2,
		Orders: []Time{At(noon.Add(-time.Minute)), At(noon)},
		Hostnames: []Hostname{
			{
				Hostname: "new.example", State: WaitingToRetry, Namespace: "farcast-shop", Application: "web",
				CAA: dnsrecords.Right, TXT: dnsrecords.Missing,
				Problem: Refused, Next: At(noon.Add(time.Hour)), Failures: 2, Failed: Refused, Pause: At(noon.Add(time.Hour)),
				Day: "2026-12-25", Orders: 2,
				Since: At(noon.Add(-30 * time.Minute)), Turn: At(noon.Add(-10 * time.Minute)), Closes: At(noon.Add(30 * time.Minute)),
			},
			good(),
		},
		Applications: []Application{
			{Namespace: "farcast-shop", Application: "old", Revision: 6, Until: At(noon.AddDate(0, 0, 9)), Closed: []Closed{
				{Hostname: "a.example", ToRevoke: 1, Until: At(noon.AddDate(0, 0, 8))},
				{Hostname: "b.example", ToRevoke: 2, Until: At(noon.AddDate(0, 0, 9))},
			}, StillGood: 4, GoodUntil: At(noon.AddDate(0, 0, 10))},
			{Namespace: "farcast-shop", Application: "web", Revision: 7, Until: At(noon.AddDate(0, 0, 90)), Closed: []Closed{}},
		},
	}
}

const golden = `{
  "version": 1,
  "looked": "2026-12-25T12:01:00Z",
  "revision": 7,
  "account": "https://dv.acme-v02.api.pki.goog/acct/7",
  "rekey": 2,
  "orders": [
    "2026-12-25T11:59:00Z",
    "2026-12-25T12:00:00Z"
  ],
  "hostnames": [
    {
      "hostname": "new.example",
      "state": "waiting_to_retry",
      "namespace": "farcast-shop",
      "application": "web",
      "problem": "refused",
      "next": "2026-12-25T13:00:00Z",
      "caa": "right",
      "txt": "missing",
      "right": "",
      "begins": "",
      "ends": "",
      "renew": "",
      "serial": "",
      "failures": 2,
      "failed": "refused",
      "pause": "2026-12-25T13:00:00Z",
      "day": "2026-12-25",
      "orders": 2,
      "rekey": 0,
      "to_revoke": 0,
      "since": "2026-12-25T11:30:00Z",
      "turn": "2026-12-25T11:50:00Z",
      "closes": "2026-12-25T12:30:00Z"
    },
    {
      "hostname": "site.example",
      "state": "good",
      "namespace": "farcast-shop",
      "application": "web",
      "problem": "",
      "next": "",
      "caa": "right",
      "txt": "right",
      "right": "2026-12-25T11:00:00Z",
      "begins": "2026-12-25T12:00:00Z",
      "ends": "2027-03-25T12:00:00Z",
      "renew": "2027-02-23T12:00:00Z",
      "serial": "0a1b",
      "failures": 0,
      "failed": "",
      "pause": "",
      "day": "2026-12-25",
      "orders": 1,
      "rekey": 1,
      "to_revoke": 1,
      "since": "",
      "turn": "",
      "closes": ""
    }
  ],
  "applications": [
    {
      "namespace": "farcast-shop",
      "application": "old",
      "revision": 6,
      "until": "2027-01-03T12:00:00Z",
      "closed": [
        {
          "hostname": "a.example",
          "to_revoke": 1,
          "until": "2027-01-02T12:00:00Z"
        },
        {
          "hostname": "b.example",
          "to_revoke": 2,
          "until": "2027-01-03T12:00:00Z"
        }
      ],
      "still_good": 4,
      "good_until": "2027-01-04T12:00:00Z"
    },
    {
      "namespace": "farcast-shop",
      "application": "web",
      "revision": 7,
      "until": "2027-03-25T12:00:00Z",
      "closed": [],
      "still_good": 0,
      "good_until": ""
    }
  ]
}
`

// The renewer writes it, and farcast from another release may read it.
func TestTheRecordAsVersionOneSpellsIt(t *testing.T) {
	d := record()
	slices.Reverse(d.Hostnames)
	slices.Reverse(d.Orders)
	slices.Reverse(d.Applications)
	slices.Reverse(d.Applications[1].Closed)
	d.Applications[0].Closed = nil
	raw, err := d.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != golden {
		t.Errorf("it is written as\n%s", raw)
	}
	if d.Hostnames[0].Hostname != "site.example" || d.Applications[0].Application != "web" || d.Applications[0].Closed != nil ||
		d.Applications[1].Closed[0].Hostname != "b.example" {
		t.Error("Marshal changed the order in the caller's own record")
	}
	back, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back, record()) {
		t.Errorf("it reads back as %+v", back)
	}
	if h, ok := back.Of("site.example"); !ok || h.Serial != "0a1b" {
		t.Errorf("%+v, %v", h, ok)
	}
	if _, ok := back.Of("other.example"); ok {
		t.Error("it knows a hostname that is not there")
	}
}

func TestAt(t *testing.T) {
	east := time.FixedZone("", 3600)
	if got := At(time.Date(2026, 12, 25, 13, 0, 0, 999, east)); !got.Equal(noon) || got.Location() != time.UTC {
		t.Errorf("%v", got)
	}
	if !At(time.Time{}).IsZero() {
		t.Error("never became a moment")
	}
	if raw, err := json.Marshal(Time{time.Date(2026, 12, 25, 13, 0, 0, 0, east)}); err != nil || string(raw) != `"2026-12-25T12:00:00Z"` {
		t.Errorf("%s, %v", raw, err)
	}
}

func TestTheEmptyRecord(t *testing.T) {
	raw, err := EmptyConfigMap()
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Kind     string
		Metadata struct{ Name, Namespace, ResourceVersion string }
		Data     map[string]string
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if m.Kind != "ConfigMap" || m.Metadata.Name != "farcast-certificates" || m.Metadata.Namespace != "farcast-system" ||
		m.Metadata.ResourceVersion != "" || len(m.Data) != 1 {
		t.Errorf("%+v", m)
	}
	d, err := Parse([]byte(m.Data["certificates.json"]))
	if err != nil || !d.Looked.IsZero() || len(d.Hostnames) != 0 {
		t.Errorf("%+v, %v", d, err)
	}
}

func TestWhatIsRefused(t *testing.T) {
	first := func(change func(*Hostname)) func(*Document) {
		return func(d *Document) { change(&d.Hostnames[1]) }
	}
	closed := func(change func(*Closed)) func(*Document) {
		return func(d *Document) { change(&d.Applications[0].Closed[0]) }
	}
	for what, c := range map[string]struct {
		change func(*Document)
		want   string
	}{
		"a revision below zero": {func(d *Document) { d.Revision = -1 }, "below zero"},
		"a rekey below zero":    {func(d *Document) { d.Rekey = -1 }, "below zero"},
		"too many orders":       {func(d *Document) { d.Orders = make([]Time, 101) }, "101 orders"},
		"too many hostnames": {func(d *Document) {
			for i := range 127 {
				h := good()
				h.Hostname = fmt.Sprintf("n%d.example", i)
				d.Hostnames = append(d.Hostnames, h)
			}
		}, "129 hostnames"},
		"no hostname":                          {first(func(h *Hostname) { h.Hostname = "" }), "hostname is missing"},
		"a hostname twice":                     {first(func(h *Hostname) { h.Hostname = "new.example" }), "twice"},
		"no state":                             {first(func(h *Hostname) { h.State = "" }), "its state"},
		"an unknown state":                     {first(func(h *Hostname) { h.State = "fine\x1b[2J" }), `"fine\x1b[2J"`},
		"an open one that leads nowhere":       {first(func(h *Hostname) { h.Application = "" }), "which application"},
		"an application that is none":          {first(func(h *Hostname) { h.Namespace = "a/b" }), "which application"},
		"a closed one that leads somewhere":    {func(d *Document) { d.Hostnames[0].State = WasClosed }, "which application"},
		"an application's revision below zero": {func(d *Document) { d.Applications[0].Revision = -1 }, "below zero"},
		"an unknown DNS state":                 {first(func(h *Hostname) { h.CAA = "x" }), "about DNS"},
		"another unknown DNS state":            {first(func(h *Hostname) { h.TXT = "x" }), "about DNS"},
		"an unknown problem":                   {first(func(h *Hostname) { h.Problem = "the server said no" }), "it has a problem"},
		"an unknown problem before":            {first(func(h *Hostname) { h.Failed = "the server said no" }), "it has a problem"},
		"a hostname's rekey below zero":        {first(func(h *Hostname) { h.Rekey = -1 }), "below zero"},
		"an account elsewhere":                 {func(d *Document) { d.Account = "https://evil.example/acct/1" }, "not at a certificate authority"},
		"failures below zero":                  {first(func(h *Hostname) { h.Failures = -1 }), "below zero"},
		"orders below zero":                    {first(func(h *Hostname) { h.Orders = -1 }), "below zero"},
		"revocations below zero":               {first(func(h *Hostname) { h.ToRevoke = -1 }), "below zero"},
		"good without a certificate":           {func(d *Document) { d.Hostnames[0].State = Good }, "has no certificate"},
		"a certificate without a beginning":    {first(func(h *Hostname) { h.Begins = Time{} }), "only a part"},
		"a certificate without a renewal":      {first(func(h *Hostname) { h.Renew = Time{} }), "only a part"},
		"a certificate without a number":       {first(func(h *Hostname) { h.Serial = "" }), "only a part"},
		"a number without a certificate":       {func(d *Document) { d.Hostnames[0].Serial = "0a" }, "only a part"},
		"a number that is none":                {first(func(h *Hostname) { h.Serial = "0A" }), "serial number"},
		"a very long number":                   {first(func(h *Hostname) { h.Serial = strings.Repeat("0", 65) }), "serial number"},
		"too many applications": {func(d *Document) {
			for i := range 127 {
				d.Applications = append(d.Applications, Application{Namespace: "farcast-shop", Application: fmt.Sprintf("a%d", i), Closed: []Closed{}})
			}
		}, "129 applications"},
		"too many closed ones": {func(d *Document) {
			d.Applications[0].Closed = nil
			for i := range MaxClosed + 1 {
				d.Applications[0].Closed = append(d.Applications[0].Closed, Closed{Hostname: fmt.Sprintf("n%d.example", i), ToRevoke: 1, Until: At(noon)})
			}
		}, "closed hostnames"},
		"an application twice":             {func(d *Document) { d.Applications[0].Application = "web" }, "the application \"web\" is there twice"},
		"an application without a name":    {func(d *Document) { d.Applications[0].Application = "" }, "Kubernetes would refuse"},
		"a namespace that is none":         {func(d *Document) { d.Applications[0].Namespace = "a/b" }, "Kubernetes would refuse"},
		"a closed one that is no hostname": {closed(func(c *Closed) { c.Hostname = "" }), "hostname is missing"},
		"a closed one twice":               {closed(func(c *Closed) { c.Hostname = "b.example" }), "cannot be true"},
		"a closed one with nothing to do":  {closed(func(c *Closed) { c.ToRevoke = 0 }), "cannot be true"},
		"a closed one without an end":      {closed(func(c *Closed) { c.Until = Time{} }), "cannot be true"},
		"fewer than none still good":       {func(d *Document) { d.Applications[1].StillGood = -1 }, "cannot be true"},
		"still good without an end":        {func(d *Document) { d.Applications[0].GoodUntil = Time{} }, "cannot be true"},
		"an end of nothing":                {func(d *Document) { d.Applications[1].GoodUntil = At(noon) }, "cannot be true"},
		"a day that is none":               {first(func(h *Hostname) { h.Day = "2026-02-30" }), "not a day"},
	} {
		d := record()
		c.change(d)
		if raw, err := d.Marshal(); err == nil || !strings.Contains(err.Error(), c.want) || raw != nil {
			t.Errorf("%s: Marshal says %v, want %q", what, err, c.want)
		}
		raw, err := strictjson.Encode(d, form)
		if err != nil {
			t.Fatal(err)
		}
		if back, err := Parse(raw); err == nil || !strings.Contains(err.Error(), c.want) || back != nil {
			t.Errorf("%s: Parse says %v, want %q", what, err, c.want)
		}
	}

	for what, c := range map[string]struct{ from, to, want string }{
		"another version":         {`"version": 1`, `"version": 2`, "version 2"},
		"a time with a part":      {`T12:01:00Z`, `T12:01:00.5Z`, "a time in it"},
		"a time in another zone":  {`T12:01:00Z`, `T12:01:00+01:00`, "a time in it"},
		"a time that is a number": {`"2026-12-25T12:01:00Z"`, `12`, "a time in it"},
		"a time that is a group":  {`"2026-12-25T12:01:00Z"`, `{}`, "looked"},
		"no time":                 {`"2026-12-25T12:01:00Z"`, `null`, "null"},
		"a time that no day has":  {`T12:01:00Z`, `T24:01:00Z`, "a time in it"},
		"a field too many":        {`"revision"`, `"text": "x", "revision"`, `"text"`},
		"no JSON":                 {"{", "", "not"},
	} {
		if d, err := Parse([]byte(strings.Replace(golden, c.from, c.to, 1))); err == nil || !strings.Contains(err.Error(), c.want) || d != nil {
			t.Errorf("%s: %v, want %q", what, err, c.want)
		}
	}
	var other *strictjson.VersionError
	if _, err := Parse([]byte(`{"version": 2, "new": {}}`)); !errors.As(err, &other) || other.Found != 2 {
		t.Errorf("%v", err)
	}
	if err := (&Document{}).Validate(); !errors.As(err, &other) {
		t.Errorf("%v", err)
	}
}

// The same hostname can be closed at two applications.
func TestAHostnameThatIsClosedTwice(t *testing.T) {
	d := record()
	d.Applications[1].Closed = slices.Clone(d.Applications[0].Closed)
	if _, err := d.Marshal(); err != nil {
		t.Error(err)
	}
}

// TestTheLargestRecordFits: every number at its limit, and every hostname as
// long as one can be. There are 64 open ones and as many that were closed
// today, and what a rekey has left to revoke.
func TestTheLargestRecordFits(t *testing.T) {
	d := record()
	d.Hostnames, d.Applications = nil, nil
	d.Account += strings.Repeat("7", 200-len(d.Account))
	longest := func(i int) string {
		label := strings.Repeat("a", 63)
		return fmt.Sprintf("n%03d.%s.%s.%s.%s", i, label, label, label, strings.Repeat("b", 56))[:253-len("_validation-persist.")]
	}
	for i := range MaxHostnames {
		h := good()
		h.Hostname = longest(i)
		h.State, h.Problem, h.Failed = WaitingToRetry, BadCertificate, BadCertificate
		h.Serial = strings.Repeat("0", 64)
		h.Namespace, h.Application = "farcast-"+strings.Repeat("n", 55), strings.Repeat("a", 63)
		h.Next, h.Pause, h.Since, h.Turn, h.Closes = At(noon), At(noon), At(noon), At(noon), At(noon)
		d.Hostnames = append(d.Hostnames, h)
	}
	for i := range MaxApplications {
		a := Application{Namespace: "farcast-" + strings.Repeat("n", 55), Application: fmt.Sprintf("%03d%s", i, strings.Repeat("a", 60)), Until: At(noon), StillGood: 2560, GoodUntil: At(noon)}
		a.Closed = []Closed{{Hostname: longest(i), ToRevoke: 20, Until: At(noon)}}
		d.Applications = append(d.Applications, a)
	}
	d.Orders = make([]Time, maxOrders)
	for i := range d.Orders {
		d.Orders[i] = At(noon)
	}
	raw, err := d.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) > maxBytes*3/4 {
		t.Errorf("%d bytes of %d", len(raw), maxBytes)
	}
}

func FuzzParse(f *testing.F) {
	f.Add([]byte(golden))
	f.Fuzz(func(t *testing.T, raw []byte) {
		d, err := Parse(raw)
		if err != nil {
			return
		}
		out, err := d.Marshal()
		if err != nil {
			t.Fatalf("read and cannot be written: %v", err)
		}
		if _, err := Parse(out); err != nil {
			t.Fatalf("written and cannot be read: %v\n%s", err, out)
		}
	})
}
