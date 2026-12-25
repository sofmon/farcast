// Package leasetest is an entrance's Pod for the tests of other packages: a
// visitors' entrance and a separate meter that answer TechnoCore's real
// clients over TLS on 127.0.0.1, with a clock that the test moves
// (ADR 0026 decision 10).
//
// The lease itself is kept by the real lease.Holder. Only the clock and the
// faults are ours. A program cannot use this package by mistake: a Pod and its
// keys need a testing.TB, and lease.NewHolder knows no other clock than the
// machine's.
//
//	clock := leasetest.NewClock(start)
//	keys := leasetest.NewKeys(t)
//	keys.Write(t, dir) // the files TechnoCore mounts
//	pod := leasetest.Start(t, keys, clock)
//	... the kernel calls pod.Entrance() and pod.Meter() ...
//	pod.Send(1000)
//	clock.Add(30 * time.Second)
package leasetest

import (
	"bytes"
	"crypto/tls"
	"encoding/pem"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/sofmon/farcast/concourse/lease"
)

// Clock is the time for a test and all its Pods. It may be read and moved from
// many goroutines.
type Clock struct {
	mu  sync.Mutex
	now time.Time
}

// NewClock begins at now and stands still.
func NewClock(now time.Time) *Clock { return &Clock{now: now} }

// Now is the time the test has reached.
func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// Add moves the clock forward by d.
func (c *Clock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// Keys is one instance's set, in PEM: a certificate and a key for each of the
// three sides.
type Keys struct {
	TechnoCoreCert, TechnoCoreKey []byte
	EntranceCert, EntranceKey     []byte
	MeterCert, MeterKey           []byte
}

// NewKeys makes a new set.
func NewKeys(t testing.TB) Keys {
	t.Helper()
	pair := func(name string) (certPEM, keyPEM []byte) {
		certPEM, keyPEM, err := lease.NewKeyPair(name)
		if err != nil {
			t.Fatal(err)
		}
		return certPEM, keyPEM
	}
	var k Keys
	k.TechnoCoreCert, k.TechnoCoreKey = pair("technocore")
	k.EntranceCert, k.EntranceKey = pair("concourse-entrance")
	k.MeterCert, k.MeterKey = pair("concourse-meter")
	return k
}

// Write puts the four files that TechnoCore mounts into dir: tls.crt and
// tls.key, which are its own, entrance.crt and meter.crt.
func (k Keys) Write(t testing.TB, dir string) {
	t.Helper()
	for name, content := range map[string][]byte{
		"tls.crt": k.TechnoCoreCert, "tls.key": k.TechnoCoreKey, "entrance.crt": k.EntranceCert, "meter.crt": k.MeterCert,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// Faults is what is wrong with a Pod. The zero value is an honest and healthy
// one.
type Faults struct {
	// EntranceSilent and MeterSilent give no answer at all: the connection is
	// closed at once, so a test need not wait lease.Timeout for it.
	EntranceSilent, MeterSilent bool
	// GrantLost loses a grant on its way to the entrance, which never sees it.
	GrantLost bool
	// AnswerLost loses the answer to a grant that the entrance has accepted.
	AnswerLost bool
	// Report and Meter change an answer before it is sent, for a lie or for
	// the numbers the Pod does not keep: Connections, Refused and Revision.
	Report func(*lease.Report)
	Meter  func(*lease.Meter)
}

// Pod is one Pod of the visitors' entrance. All its methods may be called
// while the kernel asks it.
type Pod struct {
	clock           *Clock
	entrance, meter netip.AddrPort
	stop            func()

	mu     sync.Mutex
	holder *lease.Holder
	last   lease.Grant // the last grant accepted since the entrance started
	until  time.Time   // on clock: when that grant runs out
	sent   uint64
	grants []lease.Grant
	faults Faults
}

// Start runs a Pod until the test ends.
func Start(t testing.TB, k Keys, c *Clock) *Pod {
	t.Helper()
	p := &Pod{clock: c, holder: lease.NewHolder()}
	var stopEntrance, stopMeter func()
	p.entrance, stopEntrance = serve(t, k.EntranceCert, k.EntranceKey, k.TechnoCoreCert, map[string]http.HandlerFunc{
		"POST /v1/report": func(w http.ResponseWriter, _ *http.Request) { p.answerReport(w) },
		"POST /v1/grant":  p.answerGrant,
	})
	p.meter, stopMeter = serve(t, k.MeterCert, k.MeterKey, k.TechnoCoreCert, map[string]http.HandlerFunc{
		"POST /v1/meter": func(w http.ResponseWriter, _ *http.Request) { p.answerMeter(w) },
	})
	p.stop = func() { stopEntrance(); stopMeter() }
	t.Cleanup(p.stop)
	return p
}

// Entrance is where the Pod's entrance answers. The port is a free one and not
// lease.LeasePort.
func (p *Pod) Entrance() netip.AddrPort { return p.entrance }

// Meter is where the Pod's separate meter answers.
func (p *Pod) Meter() netip.AddrPort { return p.meter }

// Send does what an honest entrance does with n bytes for a visitor: it asks
// the lease, and sends them only after a yes. The meter then sees them too,
// with the same 4% for headers.
func (p *Pod) Send(n int) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.clock.Now().Before(p.until) || !p.holder.Take(n) {
		return false
	}
	p.sent += lease.Charge(uint64(n))
	return true
}

// Leak sends n bytes without asking the lease, as an entrance does that was
// taken over. Only the meter sees them.
func (p *Pod) Leak(n uint64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sent += n
}

// Left is how much Send may still send now, the 4% included.
func (p *Pod) Left() uint64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.clock.Now().Before(p.until) {
		return 0
	}
	return p.holder.Status().Left
}

// Restart ends the entrance's program and starts it again: another Boot,
// nothing counted and nothing allowed. The Pod stays, and so does the meter's
// count.
func (p *Pod) Restart() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.holder, p.last, p.until = lease.NewHolder(), lease.Grant{}, time.Time{}
}

// Stop ends the Pod. Nothing answers at its addresses any more.
func (p *Pod) Stop() { p.stop() }

// Set replaces what is wrong with the Pod.
func (p *Pod) Set(f Faults) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.faults = f
}

// Grants is every grant the entrance has accepted, oldest first, those before
// a Restart too. A repeated grant is in it once.
func (p *Pod) Grants() []lease.Grant {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.grants)
}

func (p *Pod) wrong() Faults {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.faults
}

func (p *Pod) answerReport(w http.ResponseWriter) {
	f := p.wrong()
	if f.EntranceSilent {
		panic(http.ErrAbortHandler) // closes the connection and says nothing
	}
	p.mu.Lock()
	r := p.holder.Report(lease.Visits{})
	p.mu.Unlock()
	if f.Report != nil {
		f.Report(&r)
	}
	write(w)(lease.EncodeReport(r))
}

func (p *Pod) answerGrant(w http.ResponseWriter, request *http.Request) {
	f := p.wrong()
	if f.EntranceSilent || f.GrantLost {
		panic(http.ErrAbortHandler)
	}
	raw, err := io.ReadAll(request.Body)
	if err != nil {
		panic(http.ErrAbortHandler)
	}
	g, err := lease.DecodeGrant(raw)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	accepted := p.accept(g)
	if f.AnswerLost {
		panic(http.ErrAbortHandler)
	}
	if !accepted {
		w.WriteHeader(http.StatusConflict)
		return
	}
	p.answerReport(w)
}

// accept hands g to the real Holder, and keeps its end on the test's clock.
//
// The Holder counts on the machine's own clock, which nothing here can move.
// So it gets the longest time there is, and the test's clock alone decides
// when the grant has run out. The rest of the grant it judges itself.
func (p *Pod) accept(g lease.Grant) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if g == p.last {
		return true
	}
	if g.Number == p.last.Number {
		return false // the Holder could not see that only the time differs
	}
	long := g
	long.ValidForSeconds = uint64(lease.MaxValidFor / time.Second)
	if p.holder.Accept(long) != nil {
		return false
	}
	p.last, p.grants = g, append(p.grants, g)
	p.until = p.clock.Now().Add(time.Duration(g.ValidForSeconds) * time.Second)
	return true
}

func (p *Pod) answerMeter(w http.ResponseWriter) {
	f := p.wrong()
	if f.MeterSilent {
		panic(http.ErrAbortHandler)
	}
	p.mu.Lock()
	m := lease.Meter{Version: lease.Version, Sent: p.sent}
	p.mu.Unlock()
	if f.Meter != nil {
		f.Meter(&m)
	}
	write(w)(lease.EncodeMeter(m))
}

func write(w http.ResponseWriter) func([]byte, error) {
	return func(body []byte, err error) {
		if err != nil { // a lie that no message can hold, such as no Boot
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = w.Write(body)
	}
}

// serve answers on a free port of 127.0.0.1 with own, and only to whoever
// shows technocore's certificate.
func serve(t testing.TB, ownCert, ownKey, technocore []byte, answers map[string]http.HandlerFunc) (netip.AddrPort, func()) {
	t.Helper()
	own, err := tls.X509KeyPair(ownCert, ownKey)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := pem.Decode(technocore)
	if want == nil {
		t.Fatal("leasetest: Keys has no certificate for TechnoCore. NewKeys makes a whole set")
	}
	mux := http.NewServeMux()
	for question, answer := range answers {
		mux.HandleFunc(question, answer)
	}
	server := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: lease.Timeout,
		ErrorLog:          log.New(io.Discard, "", 0),
		TLSConfig: &tls.Config{
			MinVersion:   tls.VersionTLS13,
			Certificates: []tls.Certificate{own},
			ClientAuth:   tls.RequireAnyClientCert,
			VerifyConnection: func(s tls.ConnectionState) error {
				if len(s.PeerCertificates) != 1 || !bytes.Equal(s.PeerCertificates[0].Raw, want.Bytes) {
					return errors.New("leasetest: this is not TechnoCore")
				}
				return nil
			},
			SessionTicketsDisabled: true,
		},
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = server.ServeTLS(ln, "", "") // ends when stop closes it
	}()
	return ln.Addr().(*net.TCPAddr).AddrPort(), sync.OnceFunc(func() { _ = server.Close(); <-done })
}
