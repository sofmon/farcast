package lease

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"log"
	"math"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// Everything here runs over real TLS on 127.0.0.1.

// side is the entrance's half of a test: a server with its holder.
type side struct {
	holder  *Holder
	clock   *testClock
	visits  atomic.Uint64 // how often the server asked for them
	server  *Server
	address netip.AddrPort
	stop    func() // ends the server and waits for it
}

func (s *side) Visits() Visits {
	s.visits.Add(1)
	return Visits{Connections: 5, Refused: 2, Revision: 7}
}

// keys is one instance's set.
type keys struct{ technocore, entrance, meter KeyPair }

func newKeys(t testing.TB) keys {
	return keys{newPair(t, "technocore"), newPair(t, "concourse-entrance"), newPair(t, "concourse-meter")}
}

// serve starts srv on a free port of 127.0.0.1.
func serve(t testing.TB, srv *Server, wrap func(net.Listener) net.Listener) (netip.AddrPort, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := ln.Addr().(*net.TCPAddr).AddrPort()
	if wrap != nil {
		ln = wrap(ln)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()
	stop := sync.OnceFunc(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Serve returned %v", err)
			}
		case <-time.After(20 * time.Second):
			t.Error("Serve did not end")
		}
	})
	t.Cleanup(stop)
	return address, stop
}

func startEntrance(t testing.TB, k keys) *side { return startChanged(t, k, func(*Server) {}) }

// startChanged lets a test change the server before it serves.
func startChanged(t testing.TB, k keys, change func(*Server)) *side {
	t.Helper()
	s := new(side)
	s.holder, s.clock = newTestHolder()
	var err error
	if s.server, err = NewEntranceServer(k.entrance, k.technocore.Certificate(), s.holder, s); err != nil {
		t.Fatal(err)
	}
	change(s.server)
	s.address, s.stop = serve(t, s.server, nil)
	return s
}

func dialEntrance(t testing.TB, k keys, address netip.AddrPort) *EntranceClient {
	t.Helper()
	c, err := NewEntranceClient(address, k.technocore, k.entrance.Certificate())
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// opening is the grant TechnoCore would send for that report.
func opening(r Report, allowed uint64) Grant {
	g := r.NextGrant()
	g.State, g.Allowed, g.ValidForSeconds, g.SpeedMbps = Open, allowed, 300, 10
	return g
}

func TestOneRound(t *testing.T) {
	k := newKeys(t)
	s := startEntrance(t, k)
	c := dialEntrance(t, k, s.address)
	ctx := t.Context()

	r, err := c.Report(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := Report{Version: 1, Boot: s.holder.Boot(), Connections: 5, Refused: 2, Revision: 7}
	if r != want {
		t.Errorf("got %+v, want %+v", r, want)
	}
	if s.holder.Take(1) {
		t.Fatal("a byte left before the first grant")
	}
	if r, err = c.Grant(ctx, opening(r, 1040)); err != nil {
		t.Fatal(err)
	}
	if r.Allowed != 1040 || r.GrantNumber != 1 || r.Taken != 0 {
		t.Errorf("got %+v", r)
	}
	if !s.holder.Take(1000) || s.holder.Take(1) {
		t.Error("the allowance is not what the grant said")
	}
	if r, err = c.Report(ctx); err != nil || r.Taken != 1040 {
		t.Errorf("got %+v, %v", r, err)
	}
	g := r.NextGrant()
	g.State = Resting
	if r, err = c.Grant(ctx, g); err != nil || r.GrantNumber != 2 || r.Allowed != 1040 {
		t.Errorf("got %+v, %v", r, err)
	}
	if s.holder.Status().State != Resting {
		t.Error("the site is not resting")
	}
}

// fixedMeter is a PodMeter that says one thing.
type fixedMeter struct {
	sent uint64
	err  error
}

func (m fixedMeter) Sent() (uint64, error) { return m.sent, m.err }

func TestTheMeter(t *testing.T) {
	k := newKeys(t)
	ask := func(m PodMeter) (Meter, error) {
		srv, err := NewMeterServer(k.meter, k.technocore.Certificate(), m)
		if err != nil {
			t.Fatal(err)
		}
		address, _ := serve(t, srv, nil)
		c, err := NewMeterClient(address, k.technocore, k.meter.Certificate())
		if err != nil {
			t.Fatal(err)
		}
		return c.Meter(t.Context())
	}
	if m, err := ask(fixedMeter{sent: 12345}); err != nil || m.Sent != 12345 {
		t.Errorf("got %+v, %v", m, err)
	}
	_, err := ask(fixedMeter{err: errors.New(marker)})
	if !errors.Is(err, ErrUnable) || strings.Contains(err.Error(), marker) || !strings.HasPrefix(err.Error(), "the separate meter ") {
		t.Errorf("got %v", err)
	}
	// An absurd number arrives as it is: TechnoCore must see it to stop the
	// entrance.
	if m, err := ask(fixedMeter{sent: math.MaxUint64}); err != nil || m.Sent != math.MaxUint64 {
		t.Errorf("got %+v, %v", m, err)
	}
}

// The entrance's program restarts: a new Boot, nothing counted, nothing
// allowed, and the grant from before is refused.
func TestARestartOfTheEntranceRefillsNothing(t *testing.T) {
	k := newKeys(t)
	before := startEntrance(t, k)
	c := dialEntrance(t, k, before.address)
	r, err := c.Report(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	g := opening(r, 1<<20)
	if _, err := c.Grant(t.Context(), g); err != nil {
		t.Fatal(err)
	}
	if !before.holder.Take(1000) {
		t.Fatal("refused")
	}
	before.stop()

	after := startEntrance(t, k)
	c = dialEntrance(t, k, after.address)
	again, err := c.Report(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if again.Boot == r.Boot || again.Taken != 0 || again.Allowed != 0 || again.GrantNumber != 0 {
		t.Errorf("the new start reports %+v", again)
	}
	if _, err := c.Grant(t.Context(), g); !errors.Is(err, ErrRefused) {
		t.Errorf("the grant from before the restart: got %v", err)
	}
	if after.holder.Take(1) || after.holder.Status().Left != 0 {
		t.Fatal("a byte left after the restart without a new grant")
	}
	if _, err := c.Grant(t.Context(), opening(again, 1040)); err != nil {
		t.Fatal(err)
	}
	if !after.holder.Take(1000) || after.holder.Take(1) {
		t.Error("the new allowance is not what the new grant said")
	}
}

// TechnoCore restarts without its checkpoint. Of the report it uses the number
// and the count, and never Allowed: its new total is what was taken and a new
// allowance of its own, which is less here than what the entrance still held.
// It can renew and it can close, and nothing is given a second time.
func TestARestartOfTechnoCoreRefillsNothing(t *testing.T) {
	k := newKeys(t)
	s := startEntrance(t, k)
	r, err := dialEntrance(t, k, s.address).Report(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dialEntrance(t, k, s.address).Grant(t.Context(), opening(r, 1040)); err != nil {
		t.Fatal(err)
	}
	if !s.holder.Take(500) {
		t.Fatal("refused")
	}

	c := dialEntrance(t, k, s.address) // the new kernel
	if r, err = c.Report(t.Context()); err != nil || r.Allowed != 1040 || r.Taken != 520 {
		t.Fatalf("got %+v, %v", r, err)
	}
	if r, err = c.Grant(t.Context(), opening(r, r.Taken+260)); err != nil {
		t.Fatal(err)
	}
	if got := s.holder.Status().Left; got != 260 || r.Allowed != 780 {
		t.Errorf("%d left of %d, want the new kernel's 260 of 780", got, r.Allowed)
	}
	g := r.NextGrant()
	g.State = Closed
	if _, err := c.Grant(t.Context(), g); err != nil || s.holder.Take(1) {
		t.Errorf("a new kernel cannot close the site: %v", err)
	}
}

// The entrance takes the grant and the answer is lost. TechnoCore sends the
// same grant again.
func TestALostAnswerGivesNoByteTwice(t *testing.T) {
	k := newKeys(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	gone := make(chan struct{})
	var lost atomic.Bool
	s := startChanged(t, k, func(srv *Server) {
		answer := srv.answer
		srv.answer = func(path string, body []byte) (int, []byte) {
			status, out := answer(path, body)
			if path == pathGrant && !lost.Swap(true) {
				cancel() // the answer is ready, and TechnoCore is gone
				<-gone
			}
			return status, out
		}
	})
	c := dialEntrance(t, k, s.address)
	r, err := c.Report(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	g := opening(r, 1040)
	_, err = c.Grant(ctx, g)
	close(gone)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("the answer was not lost: %v", err)
	}
	if !s.holder.Take(500) {
		t.Fatal("the entrance did not take the grant")
	}

	r, err = c.Grant(t.Context(), g)
	if err != nil || r.Taken != 520 || r.Allowed != 1040 || r.GrantNumber != 1 {
		t.Errorf("got %+v, %v", r, err)
	}
	if got := s.holder.Status().Left; got != 520 {
		t.Errorf("%d left, want 520", got)
	}
}

func TestALateGrantIsRefused(t *testing.T) {
	k := newKeys(t)
	s := startEntrance(t, k)
	c := dialEntrance(t, k, s.address)
	r, err := c.Report(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	late := opening(r, 1<<30)
	if _, err := c.Grant(t.Context(), opening(r, 1040)); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Grant(t.Context(), late); !errors.Is(err, ErrRefused) {
		t.Errorf("got %v", err)
	}
	if _, err := c.Grant(t.Context(), Grant{}); !errors.Is(err, ErrMessage) {
		t.Errorf("no grant at all: got %v", err)
	}
	if got := s.holder.Status().Left; got != 1040 {
		t.Errorf("%d left, want 1040", got)
	}
}

// A newer grant that allows less, and one that allows less than was taken: the
// entrance takes both, and TechnoCore takes its answers for the yes they are.
func TestANewerGrantMayAllowLess(t *testing.T) {
	k := newKeys(t)
	s := startEntrance(t, k)
	c := dialEntrance(t, k, s.address)
	r, err := c.Report(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if r, err = c.Grant(t.Context(), opening(r, 10_000)); err != nil {
		t.Fatal(err)
	}
	if !s.holder.Take(500) {
		t.Fatal("refused")
	}
	if r, err = c.Grant(t.Context(), opening(r, 1040)); err != nil || r.Allowed != 1040 || r.Taken != 520 {
		t.Fatalf("less than before: got %+v, %v", r, err)
	}
	if r, err = c.Grant(t.Context(), opening(r, 100)); err != nil || r.Allowed != 520 || r.Taken != 520 {
		t.Fatalf("less than was taken: got %+v, %v", r, err)
	}
	if s.holder.Take(1) {
		t.Error("a byte left beyond the newest total")
	}
}

// stubborn is a listener whose connections have no timer: what a deadline is
// worth when the process stood still while it should have rung.
type stubborn struct{ net.Listener }

func (l stubborn) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	return noTimer{conn}, err
}

type noTimer struct{ net.Conn }

func (noTimer) SetDeadline(time.Time) error { return nil }

// A grant that the entrance reads after TechnoCore gave up on it must not
// count, or it would last beyond Grant.LiveUntil.
func TestAGrantThatIsReadTooLateIsNotAccepted(t *testing.T) {
	k := newKeys(t)
	for name, c := range map[string]struct {
		timeout       time.Duration
		before, after time.Duration // how long nothing happens before and after the handshake
		accepted      uint64
	}{
		"in time":             {time.Minute, 0, 0, 1},
		"after the handshake": {100 * time.Millisecond, 0, 300 * time.Millisecond, 0},
		// The time runs from when the connection came, as TechnoCore's does.
		"before the handshake": {time.Second, 1100 * time.Millisecond, 0, 0},
	} {
		t.Run(name, func(t *testing.T) {
			s := new(side)
			s.holder, s.clock = newTestHolder()
			srv, err := NewEntranceServer(k.entrance, k.technocore.Certificate(), s.holder, s)
			if err != nil {
				t.Fatal(err)
			}
			srv.timeout = c.timeout
			address, _ := serve(t, srv, func(ln net.Listener) net.Listener { return stubborn{ln} })
			body, err := EncodeGrant(opening(s.holder.Report(Visits{}), 1040))
			if err != nil {
				t.Fatal(err)
			}
			raw, err := net.Dial("tcp", address.String())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = raw.Close() }()
			time.Sleep(c.before)
			conn := tls.Client(raw, &tls.Config{InsecureSkipVerify: true, Certificates: []tls.Certificate{k.technocore.tls()}})
			if err := conn.Handshake(); err != nil {
				t.Fatal(err)
			}
			time.Sleep(c.after)
			if _, err := conn.Write(requestBytes(pathGrant, body)); err != nil {
				t.Fatal(err)
			}
			answer, _ := io.ReadAll(conn)
			if got := s.holder.Report(Visits{}).GrantNumber; got != c.accepted {
				t.Errorf("the entrance is at grant %d, want %d", got, c.accepted)
			}
			if (len(answer) > 0) != (c.accepted == 1) {
				t.Errorf("answered %q", answer)
			}
		})
	}
}

// strangerTo says how a connection of a stranger to address ends. A TLS 1.3
// client finishes its handshake before the server has judged its certificate,
// so the test must read.
func strangerTo(t *testing.T, address netip.AddrPort, config *tls.Config) error {
	t.Helper()
	raw, err := net.DialTimeout("tcp", address.String(), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = raw.Close() }()
	_ = raw.SetDeadline(time.Now().Add(30 * time.Second))
	conn := tls.Client(raw, config)
	if err := conn.Handshake(); err != nil {
		return err
	}
	if _, err := conn.Write(requestBytes(pathReport, nil)); err != nil {
		return err
	}
	n, err := io.ReadFull(conn, make([]byte, 1))
	if n > 0 {
		return nil
	}
	return err
}

func TestTheEntranceAnswersNobodyElse(t *testing.T) {
	k := newKeys(t)
	s := startEntrance(t, k)
	right := k.technocore.tls()
	base := func(certs ...tls.Certificate) *tls.Config {
		return &tls.Config{InsecureSkipVerify: true, Certificates: certs}
	}
	// The test's own way in works, or the refusals below would mean nothing.
	if err := strangerTo(t, s.address, base(right)); err != nil {
		t.Fatalf("TechnoCore itself was refused: %v", err)
	}
	asked := s.visits.Load()
	if asked != 1 {
		t.Fatalf("asked %d times", asked)
	}

	sameName := newPair(t, "technocore").tls()
	wrongKey := tls.Certificate{Certificate: right.Certificate, PrivateKey: sameName.PrivateKey}
	behindIt := tls.Certificate{Certificate: append(sameName.Certificate[:1:1], right.Certificate...), PrivateKey: sameName.PrivateKey}
	twice := tls.Certificate{Certificate: append(right.Certificate[:1:1], sameName.Certificate...), PrivateKey: right.PrivateKey}
	signedAgain := signAgain(t, k.technocore)
	old := base(right)
	old.MinVersion, old.MaxVersion = tls.VersionTLS12, tls.VersionTLS12
	for name, config := range map[string]*tls.Config{
		"no certificate":                     base(),
		"another certificate, same name":     base(sameName),
		"the right certificate, another key": base(wrongKey),
		"the right certificate as second":    base(behindIt),
		"the right certificate and one more": base(twice),
		"a new certificate for the same key": base(signedAgain),
		"the entrance's own certificate":     base(k.entrance.tls()),
		"the meter's certificate":            base(k.meter.tls()),
		"the right certificate over TLS 1.2": old,
	} {
		t.Run(name, func(t *testing.T) {
			if err := strangerTo(t, s.address, config); err == nil {
				t.Error("the entrance answered")
			}
		})
	}
	if s.visits.Load() != asked {
		t.Error("a stranger's question reached the entrance's program")
	}
	if s.holder.Report(Visits{}).GrantNumber != 0 {
		t.Error("a stranger's grant was accepted")
	}
}

// signAgain is a second certificate for the same key. Whoever shows it holds
// the key, and it is still not the one certificate the other side knows.
func signAgain(t *testing.T, pair KeyPair) tls.Certificate {
	t.Helper()
	template := &x509.Certificate{SerialNumber: big.NewInt(2), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, template, template, pair.private.Public(), pair.private)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: pair.private}
}

// The entrance has a certificate of TechnoCore's from before a redeploy. Only
// then do new keys help, and only then does the error say so.
func TestAnEntranceThatExpectsAnotherTechnoCore(t *testing.T) {
	k := newKeys(t)
	s := startEntrance(t, k)
	c, err := NewEntranceClient(s.address, newPair(t, "technocore"), k.entrance.Certificate())
	if err != nil {
		t.Fatal(err)
	}
	for range 20 { // the refusal must never be lost on the way
		checkCall(t, c, ErrOwnCertificate)
	}
	if s.visits.Load() != 0 {
		t.Error("the question reached the entrance's program")
	}
	for err, redeploy := range map[error]bool{ErrOwnCertificate: true, ErrCertificate: true, ErrNoAnswer: false, ErrTimeout: false, ErrGaveUp: false} {
		if strings.Contains(err.Error(), "farcast redeploy") != redeploy {
			t.Errorf("the advice is wrong: %v", err)
		}
	}
}

// counted is a listener that counts what is read from its connections.
type counted struct {
	net.Listener
	read *atomic.Int64
}

func (l counted) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	return countedConn{conn, l.read}, err
}

type countedConn struct {
	net.Conn
	read *atomic.Int64
}

func (c countedConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.read.Add(int64(n))
	return n, err
}

// The bound on memory for a stranger that has proved nothing.
func TestAStrangersCertificatesHaveAnEnd(t *testing.T) {
	k := newKeys(t)
	s := new(side)
	s.holder, s.clock = newTestHolder()
	srv, err := NewEntranceServer(k.entrance, k.technocore.Certificate(), s.holder, s)
	if err != nil {
		t.Fatal(err)
	}
	var read atomic.Int64
	address, stop := serve(t, srv, func(ln net.Listener) net.Listener { return counted{ln, &read} })
	long := newPair(t, "technocore").tls()
	for len(long.Certificate) < 200 { // about 70 KiB
		long.Certificate = append(long.Certificate, long.Certificate[0])
	}
	if err := strangerTo(t, address, &tls.Config{InsecureSkipVerify: true, Certificates: []tls.Certificate{long}}); err == nil {
		t.Error("the entrance answered")
	}
	stop()
	if n := read.Load(); n > maxWire || n < maxWire/2 {
		t.Errorf("the entrance read %d bytes, and at most %d may be", n, maxWire)
	}
}

// A session that is resumed shows no certificate. So there is none to resume.
func TestNoSessionIsResumed(t *testing.T) {
	k := newKeys(t)
	s := startEntrance(t, k)
	config := &tls.Config{
		InsecureSkipVerify: true, Certificates: []tls.Certificate{k.technocore.tls()},
		ClientSessionCache: tls.NewLRUClientSessionCache(8), ServerName: "farcast",
	}
	for range 3 {
		conn, err := tls.Dial("tcp", s.address.String(), config)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Write(requestBytes(pathReport, nil)); err != nil {
			t.Fatal(err)
		}
		if _, err := io.ReadAll(conn); err != nil {
			t.Fatal(err)
		}
		if conn.ConnectionState().DidResume {
			t.Error("a session was resumed")
		}
		_ = conn.Close()
	}
}

// Something else answers at the entrance's address: another Pod that got its
// address, or a stranger that knows the name. TechnoCore must tell it nothing.
func TestTechnoCoreTalksToNobodyElse(t *testing.T) {
	k := newKeys(t)
	right := k.entrance.tls()
	sameName := newPair(t, "concourse-entrance").tls()
	for name, c := range map[string]struct {
		cert tls.Certificate
		want error
	}{
		"another certificate, same name":     {sameName, ErrCertificate},
		"the meter's certificate":            {k.meter.tls(), ErrCertificate},
		"TechnoCore's own certificate":       {k.technocore.tls(), ErrCertificate},
		"the right certificate as second":    {tls.Certificate{Certificate: append(sameName.Certificate[:1:1], right.Certificate...), PrivateKey: sameName.PrivateKey}, ErrCertificate},
		"the right certificate and one more": {tls.Certificate{Certificate: append(right.Certificate[:1:1], sameName.Certificate...), PrivateKey: right.PrivateKey}, ErrCertificate},
		"the right certificate, another key": {tls.Certificate{Certificate: right.Certificate, PrivateKey: sameName.PrivateKey}, ErrAnswer},
		"a new certificate for the same key": {signAgain(t, k.entrance), ErrCertificate},
	} {
		t.Run(name, func(t *testing.T) {
			heard := make(chan int, 1)
			address := listen(t, func(raw net.Conn) {
				conn := tls.Server(raw, &tls.Config{Certificates: []tls.Certificate{c.cert}, ClientAuth: tls.RequireAnyClientCert})
				n, _ := io.ReadFull(conn, make([]byte, 1))
				heard <- n
			})
			_, err := dialEntrance(t, k, address).Report(t.Context())
			if !errors.Is(err, c.want) {
				t.Errorf("got %v, want %v", err, c.want)
			}
			if n := <-heard; n != 0 {
				t.Error("TechnoCore spoke to it")
			}
		})
	}
}

// listen hands every connection on a free port of 127.0.0.1 to f and closes it
// afterwards.
func listen(t testing.TB, f func(net.Conn)) netip.AddrPort {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var all sync.WaitGroup
	all.Go(func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			all.Go(func() {
				defer func() { _ = conn.Close() }()
				f(conn)
			})
		}
	})
	t.Cleanup(func() { _ = ln.Close(); all.Wait() })
	return ln.Addr().(*net.TCPAddr).AddrPort()
}

// More silent connections than the port holds must not keep TechnoCore out.
func TestSilentStrangersDoNotKeepTechnoCoreOut(t *testing.T) {
	k := newKeys(t)
	s := startEntrance(t, k)
	var silent []net.Conn
	defer func() {
		for _, conn := range silent {
			_ = conn.Close()
		}
	}()
	for range 3 * maxOpen {
		conn, err := net.Dial("tcp", s.address.String())
		if err != nil {
			t.Fatal(err)
		}
		silent = append(silent, conn)
	}
	s.letIn(t, silent[len(silent)-1]) // so the port is as full as it gets
	for range 3 {
		if _, err := dialEntrance(t, k, s.address).Report(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
}

// letIn waits until conn is among those that the server waits for.
func (s *side) letIn(t *testing.T, conn net.Conn) {
	t.Helper()
	address := conn.LocalAddr().String()
	waiting := func() (n int, in bool) {
		s.server.mu.Lock()
		defer s.server.mu.Unlock()
		return len(s.server.waiting), slices.ContainsFunc(s.server.waiting, func(c net.Conn) bool { return c.RemoteAddr().String() == address })
	}
	for start := time.Now(); ; time.Sleep(time.Millisecond) {
		n, in := waiting()
		if n > maxWaiting {
			t.Fatalf("%d connections wait, and at most %d may", n, maxWaiting)
		}
		if in {
			return
		}
		if time.Since(start) > 4*Timeout {
			t.Fatal("the newest connection was never let in")
		}
	}
}

// TechnoCore has proved itself and waits for its answer. It is the oldest
// connection now, and must not be cut for that.
func TestStrangersDoNotCutACallThatIsUnderWay(t *testing.T) {
	k := newKeys(t)
	asked, answer := make(chan struct{}), make(chan struct{})
	s := startChanged(t, k, func(srv *Server) {
		srv.timeout = time.Minute
		inner := srv.answer
		srv.answer = func(path string, body []byte) (int, []byte) {
			close(asked)
			<-answer
			return inner(path, body)
		}
	})
	c := dialEntrance(t, k, s.address)
	c.timeout = time.Minute
	done := make(chan error, 1)
	go func() { _, err := c.Report(t.Context()); done <- err }()
	select {
	case <-asked:
	case err := <-done:
		t.Fatal(err)
	}
	for range maxWaiting + 1 {
		conn, err := net.Dial("tcp", s.address.String())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close() }()
		s.letIn(t, conn)
	}
	close(answer)
	if err := <-done; err != nil {
		t.Errorf("the call was cut: %v", err)
	}
}

// A Pod that ends does not wait for a caller that says nothing.
func TestServeEndsWithACallThatIsUnderWay(t *testing.T) {
	k := newKeys(t)
	s := startChanged(t, k, func(srv *Server) { srv.timeout = time.Hour })
	conn, err := tls.Dial("tcp", s.address.String(), &tls.Config{InsecureSkipVerify: true, Certificates: []tls.Certificate{k.technocore.tls()}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	for start := time.Now(); ; time.Sleep(time.Millisecond) { // until the handshake is over there too
		s.server.mu.Lock()
		waiting := len(s.server.waiting)
		s.server.mu.Unlock()
		if waiting == 0 {
			break
		}
		if time.Since(start) > 4*Timeout {
			t.Fatal("the handshake did not end")
		}
	}
	s.stop() // fails the test if Serve does not return
}

// Strangers that say nothing, or say it slowly, are cut at the deadline.
func TestASlowStrangerIsCut(t *testing.T) {
	k := newKeys(t)
	s := new(side)
	s.holder, s.clock = newTestHolder()
	srv, err := NewEntranceServer(k.entrance, k.technocore.Certificate(), s.holder, s)
	if err != nil {
		t.Fatal(err)
	}
	srv.timeout = 300 * time.Millisecond
	address, _ := serve(t, srv, nil)
	for name, drip := range map[string]bool{"silent": false, "slow": true} {
		t.Run(name, func(t *testing.T) {
			conn, err := net.Dial("tcp", address.String())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = conn.Close() }()
			if drip {
				go func() {
					// The head of a handshake record, and then one byte at a time.
					_, _ = conn.Write([]byte{22, 3, 1, 2, 0, 1, 0, 1, 252})
					for {
						if _, err := conn.Write([]byte{3}); err != nil {
							return
						}
						time.Sleep(20 * time.Millisecond)
					}
				}()
			}
			start := time.Now()
			_ = conn.SetReadDeadline(start.Add(40 * time.Second))
			_, _ = io.ReadAll(conn) // ends when the entrance cuts the connection
			if took := time.Since(start); took > 20*time.Second {
				t.Errorf("cut after %s", took)
			}
		})
	}
}

// A visitor's flood uses up the files of the process. The port must be there
// again when it is over.
func TestThePortSurvivesAFloodOfFiles(t *testing.T) {
	k := newKeys(t)
	s := new(side)
	s.holder, s.clock = newTestHolder()
	srv, err := NewEntranceServer(k.entrance, k.technocore.Certificate(), s.holder, s)
	if err != nil {
		t.Fatal(err)
	}
	address, _ := serve(t, srv, func(ln net.Listener) net.Listener { return &noFiles{Listener: ln, left: 3} })
	if _, err := dialEntrance(t, k, address).Report(t.Context()); err != nil {
		t.Error(err)
	}
}

type noFiles struct {
	net.Listener
	left int // used by Serve's loop alone
}

func (l *noFiles) Accept() (net.Conn, error) {
	if l.left > 0 {
		l.left--
		return nil, &net.OpError{Op: "accept", Net: "tcp", Err: syscall.EMFILE}
	}
	return l.Listener.Accept()
}

func TestServeSaysWhenItsPortIsGone(t *testing.T) {
	k := newKeys(t)
	s := new(side)
	s.holder, s.clock = newTestHolder()
	srv, err := NewEntranceServer(k.entrance, k.technocore.Certificate(), s.holder, s)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_ = ln.Close()
	if err := srv.Serve(t.Context(), ln); err == nil {
		t.Error("a closed port is not an error")
	}
}

// What an authenticated caller may ask, and nothing beside it.
func TestTheServersReply(t *testing.T) {
	k := newKeys(t)
	s := startEntrance(t, k)
	meter, err := NewMeterServer(k.meter, k.technocore.Certificate(), fixedMeter{sent: 1})
	if err != nil {
		t.Fatal(err)
	}
	grant, err := EncodeGrant(opening(s.holder.Report(Visits{}), 100))
	if err != nil {
		t.Fatal(err)
	}
	post := func(path string, body []byte) string { return string(requestBytes(path, body)) }
	for name, c := range map[string]struct {
		srv     *Server
		request string
		want    int // 0: no answer at all
	}{
		"a report":                {s.server, post(pathReport, nil), http.StatusOK},
		"a report with a body":    {s.server, post(pathReport, grant), http.StatusBadRequest},
		"another method":          {s.server, "GET /v1/report HTTP/1.1\r\nHost: x\r\n\r\n", http.StatusBadRequest},
		"a later version":         {s.server, post("/v2/report", nil), http.StatusNotFound},
		"the meter's question":    {s.server, post(pathMeter, nil), http.StatusNotFound},
		"an address with a query": {s.server, post(pathReport+"?x=1", nil), http.StatusNotFound},
		"an empty grant":          {s.server, post(pathGrant, nil), http.StatusBadRequest},
		"a grant with a newline":  {s.server, post(pathGrant, append(bytes.Clone(grant), '\n')), http.StatusBadRequest},
		"a grant too long":        {s.server, post(pathGrant, bytes.Repeat([]byte(" "), MaxMessage+1)), http.StatusBadRequest},
		"a grant in chunks":       {s.server, "POST /v1/grant HTTP/1.1\r\nHost: x\r\nTransfer-Encoding: chunked\r\n\r\n0\r\n\r\n", http.StatusBadRequest},
		"a body that is short":    {s.server, "POST /v1/grant HTTP/1.1\r\nHost: x\r\nContent-Length: 9\r\n\r\n{", http.StatusBadRequest},
		"HTTP/2":                  {s.server, "PRI * HTTP/2.0\r\n\r\nSM\r\n\r\n", http.StatusBadRequest},
		"no HTTP":                 {s.server, "hello\r\n\r\n", 0},
		"nothing":                 {s.server, "", 0},
		"the meter":               {meter, post(pathMeter, nil), http.StatusOK},
		"the meter with a body":   {meter, post(pathMeter, []byte("x")), http.StatusBadRequest},
		"a grant to the meter":    {meter, post(pathGrant, grant), http.StatusNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			got := 0
			if out := c.srv.reply(reader(c.request), time.Now()); out != nil {
				answer, err := http.ReadResponse(reader(string(out)), nil)
				if err != nil {
					t.Fatal(err)
				}
				got = answer.StatusCode
			}
			if got != c.want {
				t.Errorf("got %d, want %d", got, c.want)
			}
		})
	}
	if s.holder.Report(Visits{}).GrantNumber != 0 {
		t.Error("one of them left a grant behind")
	}
	if c, err := NewMeterClient(s.address, k.technocore, k.entrance.Certificate()); err != nil {
		t.Fatal(err)
	} else if _, err := c.Meter(t.Context()); !errors.Is(err, ErrVersion) {
		t.Errorf("a question the other side does not know: got %v", err)
	}
}

// Strangers knock, and TechnoCore is answered. Neither leaves a line.
func TestNothingIsLogged(t *testing.T) {
	var written lockedBuffer
	defer log.SetOutput(log.Writer())
	log.SetOutput(&written)
	k := newKeys(t)
	s := startEntrance(t, k)
	_ = strangerTo(t, s.address, &tls.Config{InsecureSkipVerify: true})
	conn, err := net.Dial("tcp", s.address.String())
	if err != nil {
		t.Fatal(err)
	}
	_, _ = conn.Write([]byte("GET / HTTP/1.1\r\n\r\n"))
	_, _ = io.ReadAll(conn)
	_ = conn.Close()
	if _, err := dialEntrance(t, k, s.address).Report(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.stop()
	if got := written.String(); got != "" {
		t.Errorf("logged: %s", got)
	}
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
