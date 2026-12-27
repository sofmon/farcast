// Package certstatus is the small record in which the certificate renewer says
// how each published hostname's certificate is doing ([ADR 0026] decision 8).
//
// The renewer alone writes it. `farcast publish check`, `world` and the
// warnings of the other commands read it, as the instance's reader, which may
// not read a Secret. So everything they say about a certificate is in here.
//
// It is also the renewer's own memory: how often it has ordered, how often that
// failed, and when it may try again. Without that, a renewer that is started
// again and again would order until the authority blocks the account.
//
// No text that the authority or a DNS server sent is in it. What went wrong is
// one word of a closed list. Whoever answers the renewer could otherwise write
// into the operator's terminal.
//
// [ADR 0026]: ../../docs/adr/0026-publishing-an-application.md
package certstatus

import (
	"cmp"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/sofmon/farcast/concourse/authority"
	"github.com/sofmon/farcast/concourse/dnsrecords"
	"github.com/sofmon/farcast/concourse/internal/strictjson"
	"github.com/sofmon/farcast/concourse/routes"
)

// The record is in the ConfigMap [routes.CertificatesConfigMap], in the
// namespace [routes.Namespace], under Key.
const (
	Version = 1
	Key     = "certificates.json"

	maxBytes = 384 << 10

	// OrdersADay is the most that the renewer orders for one hostname on one day,
	// in UTC.
	OrdersADay = 6

	// maxOrders is above what the renewer orders in an hour.
	maxOrders = 100

	// MaxHostnames and MaxApplications leave room beside the open ones for as
	// many that were closed.
	MaxHostnames    = 2 * routes.MaxRoutes
	MaxApplications = 2 * routes.MaxRoutes

	// MaxClosed is how many closed hostnames of one application can still have
	// something to revoke.
	MaxClosed = 2 * routes.MaxRoutes
)

var form = strictjson.Form{Name: "the certificate renewer's record", Version: Version, MaxBytes: maxBytes}

// Document is the whole record. Times are in UTC and whole seconds, and "" is
// never.
type Document struct {
	Version int `json:"version"`

	// Looked is when the renewer looked last. A record whose Looked is old was
	// left by a renewer that does not run any more.
	Looked Time `json:"looked"`

	// Revision and Account are the ones of the route record that it worked with.
	Revision int64  `json:"revision"`
	Account  string `json:"account"`

	// Rekey is the number of the last `publish rekey` that it knows. A
	// hostname's own Rekey says whether that one is done.
	Rekey int64 `json:"rekey"`

	// Orders are the orders of the last hour, for all hostnames together.
	Orders []Time `json:"orders"`

	Hostnames    []Hostname    `json:"hostnames"`
	Applications []Application `json:"applications"`
}

// Hostname is one of the open hostnames, or one that was closed today.
type Hostname struct {
	Hostname string `json:"hostname"`
	State    State  `json:"state"`

	// The application that it leads to, or "" when it is closed. Its certificate
	// and its rekey are the ones there.
	Namespace   string `json:"namespace"`
	Application string `json:"application"`

	// Problem is why there is no new certificate now, or "". Next is when the
	// renewer goes on by itself, where it waits for a certain time.
	Problem Problem `json:"problem"`
	Next    Time    `json:"next"`

	// CAA and TXT are what DNS shows, or "" when it gave no answer yet. Right is
	// since when both are right.
	CAA   dnsrecords.State `json:"caa"`
	TXT   dnsrecords.State `json:"txt"`
	Right Time             `json:"right"`

	// The certificate that the app's door has, if there is one. Renew is when
	// the renewer begins to look for the next.
	Begins Time   `json:"begins"`
	Ends   Time   `json:"ends"`
	Renew  Time   `json:"renew"`
	Serial string `json:"serial"` // in hex, for the public certificate logs

	// Failures says how long the pauses are by now. It grows with every order
	// that fails, but not when the next one comes sooner than its pause, and a
	// success sets it to 0. Failed is why the last one failed, and Pause is when
	// the next one is allowed.
	Failures int     `json:"failures"`
	Failed   Problem `json:"failed"`
	Pause    Time    `json:"pause"`

	// Orders is how many orders there were on Day, in UTC, as 2026-12-25.
	Day    string `json:"day"`
	Orders int    `json:"orders"`

	// Rekey is the last `publish rekey` that is done here: no door has a
	// certificate from before it, and those are revoked. ToRevoke is how many
	// are not yet.
	Rekey    int64 `json:"rekey"`
	ToRevoke int   `json:"to_revoke"`

	// While the door still has a certificate from before a rekey: Since is when
	// the renewer saw that first, Turn is when the hostname last only waited for
	// its turn, and Closes is when that certificate is taken away, also if there
	// is no new one.
	Since  Time `json:"since"`
	Turn   Time `json:"turn"`
	Closes Time `json:"closes"`
}

// Application is one whose certificates the renewer looks after. One that is
// not published any more stays here until its Secret is gone, or until nothing in
// it has to be revoked and every certificate in it has ended.
type Application struct {
	Namespace   string `json:"namespace"`
	Application string `json:"application"`

	// Revision is the last one of the route record with which its Secret was read
	// and put in order. When it is behind the one of the whole record, nobody
	// knows yet what is left to do there.
	Revision int64 `json:"revision"`

	// Until is the end of the last certificate that was made for it, or "" when
	// there is none. When nobody knows what there is, a closed one has the latest
	// end that is possible.
	Until Time `json:"until"`

	// Closed is what still has to be revoked for hostnames that are closed here.
	Closed []Closed `json:"closed"`

	// StillGood is how many certificates of such hostnames have not ended, also
	// those that no rekey has to revoke and those that nobody can revoke any
	// more. GoodUntil is when the last of them ends.
	StillGood int  `json:"still_good"`
	GoodUntil Time `json:"good_until"`
}

// Closed is a hostname that led to an application and does not any more, while
// certificates from before a rekey still have to be revoked. They are good
// until then, for whoever has the key.
type Closed struct {
	Hostname string `json:"hostname"`
	ToRevoke int    `json:"to_revoke"`
	Until    Time   `json:"until"`
}

// State is what the renewer is doing about a hostname.
type State string

// The states.
const (
	// Good: there is a certificate, and nothing to do.
	Good State = "good"

	// WaitingForDNS: one of the two standing records is missing or wrong, or
	// DNS does not answer.
	WaitingForDNS State = "waiting_for_dns"

	// Settling: both records are right, and the renewer gives the authority time
	// to see them too.
	Settling State = "settling"

	// WaitingForTurn: nothing is wrong. The orders of other hostnames come
	// first, or there were enough for this hour.
	WaitingForTurn State = "waiting_for_turn"

	// Ordering: an order is under way.
	Ordering State = "ordering"

	// WaitingToRetry: Problem says what does not work.
	WaitingToRetry State = "waiting_to_retry"

	// WasClosed: the hostname is not open any more. How often it was ordered
	// today is remembered, because it can be opened again.
	WasClosed State = "closed"
)

// Problem is what went wrong.
type Problem string

// The problems.
const (
	// NoWay: the authority cannot be reached. FatLine does not let the renewer
	// through yet, or the authority is down.
	NoWay Problem = "authority_unreachable"

	// NoMethod: the authority does not offer the standing record as a way to
	// check this hostname.
	NoMethod Problem = "method_not_offered"

	// Refused: the authority looked, and found that this account may not have a
	// certificate for the hostname.
	Refused Problem = "refused"

	// TheirDNS: the authority got no answer from DNS when it looked. The records
	// may be right.
	TheirDNS Problem = "authority_dns_failed"

	// Account: the authority does not accept the account or its key.
	Account Problem = "account_refused"

	// Agreement: the authority has a new agreement, and a human has to accept
	// it.
	Agreement Problem = "agreement_not_accepted"

	// NoKey: the renewer does not have the key of the account that the route
	// record names, or not yet. Kubernetes brings it a minute after farcast has
	// written it.
	NoKey Problem = "account_key_missing"

	// TooMany: the authority says that there were too many orders.
	TooMany Problem = "authority_limit"

	// OwnLimit: this renewer's own number of orders is used up.
	OwnLimit Problem = "own_limit"

	// TooSlow: the authority did not finish in time.
	TooSlow Problem = "not_finished"

	// BadCertificate: what came back is not a certificate for this hostname and
	// this key, or browsers would not accept it.
	BadCertificate Problem = "certificate_unusable"

	// NoWrite: the certificate could not be written into the cluster, or the
	// place for it cannot be read. Nothing is ordered then.
	NoWrite Problem = "not_written"

	// Other is everything else.
	Other Problem = "other"
)

var (
	states   = []State{Good, WaitingForDNS, Settling, WaitingForTurn, Ordering, WaitingToRetry, WasClosed}
	problems = []Problem{"", NoWay, NoMethod, Refused, TheirDNS, Account, Agreement, NoKey, TooMany, OwnLimit, TooSlow, BadCertificate, NoWrite, Other}
)

// Problems are all of them but "", for a program that has words for each.
func Problems() []Problem { return slices.Clone(problems[1:]) }

// Time is a moment as the record writes it: 2026-12-25T10:00:00Z. The zero time
// is written "".
type Time struct{ time.Time }

// At is t in the record's spelling. A part of a second is cut off.
func At(t time.Time) Time {
	if t.IsZero() {
		return Time{}
	}
	return Time{t.UTC().Truncate(time.Second)}
}

const layout = "2006-01-02T15:04:05Z"

// MarshalText writes it.
func (t Time) MarshalText() ([]byte, error) {
	if t.IsZero() {
		return []byte{}, nil
	}
	return []byte(t.UTC().Format(layout)), nil
}

// MarshalJSON is here because the one of time.Time would be used otherwise.
func (t Time) MarshalJSON() ([]byte, error) {
	text, err := t.MarshalText()
	if err != nil {
		return nil, err
	}
	return json.Marshal(string(text))
}

// UnmarshalJSON reads that one spelling and no other.
func (t *Time) UnmarshalJSON(raw []byte) error {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return errTime
	}
	if s == "" {
		*t = Time{}
		return nil
	}
	at, err := time.Parse(layout, s)
	if err != nil || at.Format(layout) != s {
		return errTime
	}
	*t = Time{at}
	return nil
}

var errTime = errors.New("a time in it is not written like 2026-12-25T10:00:00Z")

// Parse reads the record. It refuses one that the renewer cannot have written.
func Parse(raw []byte) (*Document, error) {
	d, err := strictjson.Decode[Document](raw, form)
	if errors.Is(err, errTime) {
		return nil, form.Invalid("%w", errTime)
	}
	if err != nil {
		return nil, err
	}
	if err := d.Validate(); err != nil {
		return nil, err
	}
	return d, nil
}

// Validate says whether the record can be true.
func (d *Document) Validate() error {
	if d.Version != Version {
		return &strictjson.VersionError{Found: d.Version}
	}
	switch {
	case d.Revision < 0 || d.Rekey < 0:
		return form.Invalid("a number that only goes up is below zero")
	case len(d.Orders) > maxOrders:
		return form.Invalid("it has %d orders in one hour, and at most %d are allowed", len(d.Orders), maxOrders)
	case len(d.Hostnames) > MaxHostnames:
		return form.Invalid("it has %d hostnames, and at most %d are allowed", len(d.Hostnames), MaxHostnames)
	case len(d.Applications) > MaxApplications:
		return form.Invalid("it has %d applications, and at most %d are allowed", len(d.Applications), MaxApplications)
	}
	if d.Account != "" {
		if _, err := authority.ByAccount(d.Account); err != nil {
			return form.Invalid("%w", err)
		}
	}
	seen := map[string]bool{}
	for _, h := range d.Hostnames {
		if err := routes.CheckHostname(h.Hostname); err != nil {
			return form.Invalid("%w", err)
		}
		if seen[h.Hostname] {
			return form.Invalid("the hostname %s is there twice", strictjson.Show(h.Hostname))
		}
		seen[h.Hostname] = true
		if what := h.wrong(); what != "" {
			return form.Invalid("the hostname %s: %s", strictjson.Show(h.Hostname), what)
		}
	}
	for i, a := range d.Applications {
		same := func(b Application) bool { return b.Namespace == a.Namespace && b.Application == a.Application }
		switch {
		case !label.MatchString(a.Namespace) || !label.MatchString(a.Application):
			return form.Invalid("an application in it has a name that Kubernetes would refuse")
		case slices.ContainsFunc(d.Applications[:i], same):
			return form.Invalid("the application %s is there twice", strictjson.Show(a.Application))
		case a.Revision < 0:
			return form.Invalid("a number that only goes up is below zero")
		case len(a.Closed) > MaxClosed:
			return form.Invalid("an application in it has %d closed hostnames, and at most %d are allowed", len(a.Closed), MaxClosed)
		case a.StillGood < 0 || (a.StillGood > 0) == a.GoodUntil.IsZero():
			return form.Invalid("what it says about the closed hostnames of the application %s cannot be true", strictjson.Show(a.Application))
		}
		seen := map[string]bool{}
		for _, c := range a.Closed {
			if err := routes.CheckHostname(c.Hostname); err != nil {
				return form.Invalid("%w", err)
			}
			if seen[c.Hostname] || c.ToRevoke < 1 || c.Until.IsZero() {
				return form.Invalid("what it says about the closed hostname %s cannot be true", strictjson.Show(c.Hostname))
			}
			seen[c.Hostname] = true
		}
	}
	return nil
}

// label is how Kubernetes lets a namespace and a Deployment be named.
var label = regexp.MustCompile(`^[a-z0-9]([-a-z0-9.]{0,251}[a-z0-9])?$`)

func (h Hostname) wrong() string {
	dns := func(s dnsrecords.State) bool { return s == "" || slices.Contains(dnsrecords.States(), s) }
	some := !h.Ends.IsZero()
	switch {
	case !slices.Contains(states, h.State):
		return "its state " + strictjson.Show(string(h.State)) + " is not one that this version knows"
	case h.State == WasClosed && h.Namespace+h.Application != "",
		h.State != WasClosed && (!label.MatchString(h.Namespace) || !label.MatchString(h.Application)):
		return "it does not say which application it leads to"
	case !dns(h.CAA) || !dns(h.TXT):
		return "what it says about DNS is not something that this version knows"
	case !slices.Contains(problems, h.Problem) || !slices.Contains(problems, h.Failed):
		return "it has a problem that this version does not know"
	case h.Failures < 0 || h.Orders < 0 || h.ToRevoke < 0 || h.Rekey < 0:
		return "a number in it is below zero"
	case h.State == Good && !some:
		return "it is good and has no certificate"
	case some == h.Begins.IsZero(), some == h.Renew.IsZero(), some == (h.Serial == ""):
		return "only a part of what belongs to a certificate is there"
	case strings.Trim(h.Serial, "0123456789abcdef") != "" || len(h.Serial) > 64:
		return "the serial number of its certificate is not one"
	}
	if day, err := time.Parse(time.DateOnly, h.Day); h.Day != "" && (err != nil || day.Format(time.DateOnly) != h.Day) {
		return "the day of its orders is not a day"
	}
	return ""
}

// Marshal writes the record, everything in order. It refuses one that Parse
// would refuse.
func (d *Document) Marshal() ([]byte, error) {
	if err := d.Validate(); err != nil {
		return nil, err
	}
	out := *d
	// Never null, which Parse refuses.
	out.Orders = append([]Time{}, d.Orders...)
	out.Hostnames = append([]Hostname{}, d.Hostnames...)
	slices.SortFunc(out.Orders, func(a, b Time) int { return a.Compare(b.Time) })
	slices.SortFunc(out.Hostnames, func(a, b Hostname) int { return strings.Compare(a.Hostname, b.Hostname) })
	out.Applications = append([]Application{}, d.Applications...)
	for i, a := range out.Applications {
		out.Applications[i].Closed = append([]Closed{}, a.Closed...)
		slices.SortFunc(out.Applications[i].Closed, func(a, b Closed) int { return strings.Compare(a.Hostname, b.Hostname) })
	}
	slices.SortFunc(out.Applications, func(a, b Application) int {
		return cmp.Or(strings.Compare(a.Namespace, b.Namespace), strings.Compare(a.Application, b.Application))
	})
	return strictjson.Encode(out, form)
}

// Of is what the record says about a hostname.
func (d *Document) Of(hostname string) (Hostname, bool) {
	for _, h := range d.Hostnames {
		if h.Hostname == hostname {
			return h, true
		}
	}
	return Hostname{}, false
}

// EmptyConfigMap is the ConfigMap with the empty record, as JSON. It is created
// and never applied, so it cannot replace one that the renewer has written to.
// The renewer itself may only change it.
func EmptyConfigMap() ([]byte, error) {
	raw, err := (&Document{Version: Version}).Marshal()
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{
		"apiVersion": "v1", "kind": "ConfigMap",
		"metadata": map[string]any{
			"name": routes.CertificatesConfigMap, "namespace": routes.Namespace,
			"labels": map[string]string{"app.kubernetes.io/name": "concourse", "app.kubernetes.io/managed-by": "farcast"},
		},
		"data": map[string]string{Key: string(raw)},
	})
}
