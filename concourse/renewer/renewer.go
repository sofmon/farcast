// Package renewer keeps the certificates of the published hostnames good
// ([ADR 0026] decision 8). It is the certificate renewer without its files and
// its connections.
//
// It is made to be stopped at any moment and to be wrong about nothing after
// that. What it must remember is in two places in the cluster:
//
//   - an application's Secret holds the pair, and in the same write who obtained
//     it and which certificates came before. So no certificate is ever forgotten
//     that a rekey has to revoke;
//   - the status record holds how often it has ordered. An order is written
//     there before it is placed. So a renewer that crashes in a circle stops
//     ordering after a few, and does not go on until the authority blocks the
//     account.
//
// It needs three things to order a certificate: a hostname in the route record,
// both standing DNS records right at that moment, and a place to put the
// certificate.
//
// Its log has conditions and counts. No hostname is in it, and nothing that the
// authority, DNS or the cluster's API said.
//
// [ADR 0026]: ../../docs/adr/0026-publishing-an-application.md
package renewer

import (
	"context"
	"crypto/ecdsa"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"log/slog"
	"time"

	"github.com/sofmon/farcast/concourse/authority"
	"github.com/sofmon/farcast/concourse/certstatus"
	"github.com/sofmon/farcast/concourse/dnsrecords"
	"github.com/sofmon/farcast/concourse/order"
	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/technocore/kube"
)

const (
	// SecretPrefix begins the name of the Secret with an application's
	// certificates. planck/translate renders that Secret. It is not imported,
	// because it would bring a YAML parser along. A test compares them.
	SecretPrefix = "farcast-certificate-"

	// Manager is what the cluster records the renewer's writes under.
	Manager = "concourse-renewer"

	// ProxyFile is the file with the address of FatLine and the renewer's own
	// credential for it.
	ProxyFile = "proxy"
)

// The numbers are first guesses, all of them.
const (
	// every is the time between two looks.
	every = time.Minute

	// quiet is how often DNS is asked for a hostname whose certificate is good,
	// and how old the status record may get while nothing changes.
	quiet = 10 * time.Minute

	// fresh is how old an answer from DNS may be when an order is placed.
	fresh = 30 * time.Second

	// settle is what the authority gets to see new records too.
	settle = 5 * time.Minute

	// A hostname gets at most this many orders on one day: the five that the
	// pauses leave room for, and one that comes sooner than its pause. All
	// together get at most this many within an hour. After a rekey every
	// hostname needs one.
	mostADay   = certstatus.OrdersADay
	mostAnHour = routes.MaxRoutes + 16

	// An order may take this long. No order begins when a look is older than
	// this, so what a look does first is never far away.
	orderWithin = 10 * time.Minute
	lookWithin  = 10 * time.Minute

	// askWithin is how long DNS has for one hostname.
	askWithin = 20 * time.Second

	// After a rekey the doors get this long to change to the new certificate,
	// before the old one is revoked. They look every minute, and Kubernetes
	// takes about as long to bring the file.
	changeOver = 10 * time.Minute

	// If there is no new certificate by then, the old one is taken away all the
	// same, and the site closes. A hostname that had to wait until others had
	// their turn gets some time from then on, but only so much in all.
	giveUp    = time.Hour
	afterTurn = 30 * time.Minute
	longQueue = 2 * time.Hour

	// revokeWithin is how long one look goes on with revoking. The orders come
	// after that.
	revokeWithin = 5 * time.Minute

	// revokeAgain is the pause after the authority has refused to revoke. It
	// doubles each time.
	revokeAgain = 10 * time.Minute

	// noWayPause is the longest pause after an order that did not arrive, which
	// does not count for the day. longestAlone is the longest one for all
	// hostnames together, when the authority itself asks for it.
	noWayPause   = time.Hour
	longestAlone = 10 * time.Minute

	// longestWish is the longest pause that the authority can ask for at a
	// hostname that has no certificate now.
	longestWish = 3 * time.Hour

	// longestLife is longer than any certificate of these authorities is good.
	longestLife = 100 * 24 * time.Hour

	// After a stop, what has begun at the authority may go on for lastWords.
	// What came of it has lastWrite more to be written into the cluster. The
	// Pod's grace period is longer than both.
	lastWords = time.Minute
	lastWrite = 20 * time.Second
)

// pauses are what follows each failure in a row. Five orders are spread over
// half a day that way.
var pauses = []time.Duration{10 * time.Minute, time.Hour, 3 * time.Hour, 8 * time.Hour, 24 * time.Hour}

// Cluster is the part of the cluster's API that the renewer has a right to.
// [kube.Client] is one.
type Cluster interface {
	GetSecret(ctx context.Context, namespace, name string) (*kube.Secret, error)
	PatchSecret(ctx context.Context, namespace, name, version string, change map[string][]byte) (string, error)
	GetConfigMap(ctx context.Context, namespace, name string) (*kube.ConfigMap, error)
	PatchConfigMap(ctx context.Context, namespace, name, version string, change map[string]string) (string, error)
}

// DNS answers for the two standing records. [dnsrecords.Resolver] is one.
type DNS interface {
	CAA(ctx context.Context, hostname string) (dnsrecords.Found, error)
	TXT(ctx context.Context, name string) ([]string, error)
}

// Authority is what the renewer asks of the certificate authority.
// [order.Client] is one.
type Authority interface {
	Reach(ctx context.Context) error
	Order(ctx context.Context, hostname string, key *ecdsa.PrivateKey) ([][]byte, error)
	Revoke(ctx context.Context, certificate []byte) error
}

// Renewer is one. All fields but Roots must be set.
type Renewer struct {
	// Record reads the route record, and Account the account's files, as they
	// are at this moment.
	Record  func() (*routes.Document, error)
	Account func() (order.Account, error)

	DNS     DNS
	Cluster Cluster

	// Connect makes a client for an account at an authority.
	Connect func(authority.Authority, order.Account) Authority

	// Roots are the ones that browsers know, or nil for the system's.
	Roots *x509.CertPool

	Log *slog.Logger

	// waiting are certificates that could not be written yet, by hostname. They
	// are lost when the program ends. Nothing else that is only in here
	// matters.
	waiting map[string]*obtained

	// heard is when DNS last answered for a hostname, and refused what the
	// authority said when it was asked to revoke a certificate, by serial number.
	heard   map[string]time.Time
	refused map[string]refusal

	// old is the same as in the status record, for when that cannot be read or
	// written.
	old map[string]old

	// known is the same as the applications in the status record, for when that
	// is lost, and marked is how orders have ended, until that is written down.
	known  []certstatus.Application
	marked map[string]mark

	// seen is the route record that the last look worked with.
	seen edition

	// alone is until when the authority wants to be left alone, and why.
	// unwilling is until when it is not asked to revoke anything.
	alone, unwilling time.Time
	why              error

	// told is what the log said last about each thing that can go wrong.
	told map[string]string
}

// old is a pair from before a rekey that is still in use: since when the renewer
// knows of it, and when its hostname last only waited for its turn.
type old struct{ since, turn time.Time }

// mark is how the order ended whose mark in the status record has this day and
// this number. Any other mark is somebody else's.
type mark struct {
	day    string
	orders int
	now    certstatus.Hostname
}

// edition is what a change of can be a reason to try again.
type edition struct {
	revision, rekey int64
	account         string
}

// goes is when it is taken away, if there is no new one by then.
func (o old) goes() time.Time {
	return later(o.since.Add(giveUp), sooner(o.turn.Add(afterTurn), o.since.Add(giveUp+longQueue)))
}

type refusal struct {
	times int
	until time.Time
	done  bool // it said yes, and only the Secret does not know yet
}

// Two topics of the log have a name behind them.
const (
	ordering = "order "
	revoking = "revoke "
)

// obtained is a pair on its way into the cluster.
type obtained struct {
	namespace, application string

	account string
	rekey   int64

	certificate, key []byte
	pair             *tls.Certificate
}

// Run looks every minute until ctx is done. An order that has begun gets a
// minute more, because its certificate would be lost and would still count.
func (r *Renewer) Run(ctx context.Context) {
	for {
		r.Look(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

// errInside is an error with nothing to add.
var errInside = errors.New("")

// tell writes into the log that something does not work, and later that this is
// over. It says each only once, however often the renewer looks. topic is for
// this map alone.
func (r *Renewer) tell(topic, condition string, err error) {
	if err == nil {
		if r.told[topic] != "" {
			r.Log.Info("this is over: " + r.told[topic])
			delete(r.told, topic)
		}
		return
	}
	if r.told == nil {
		r.told = map[string]string{}
	}
	if condition == r.told[topic] {
		return
	}
	r.told[topic] = condition
	if errors.Is(err, errInside) { // the condition says it all
		r.Log.Warn(condition)
		return
	}
	r.Log.Warn(condition, "reason", what(err))
}

// what turns an error of the cluster's API into words of our own. The API's own
// message can name anything.
func what(err error) string {
	switch {
	case errors.Is(err, kube.ErrNotFound):
		return "it is not there"
	case errors.Is(err, kube.ErrForbidden), errors.Is(err, kube.ErrUnauthorized):
		return "the renewer has no right to it"
	case errors.Is(err, kube.ErrConflict):
		return "somebody else has written it in the meantime"
	}
	var e *order.Error
	if errors.As(err, &e) {
		return string(e.Problem)
	}
	return "no answer, or not a usable one"
}
