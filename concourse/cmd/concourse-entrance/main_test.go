package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/goccy/go-yaml"

	"github.com/sofmon/farcast/concourse/dnsrecords"
	"github.com/sofmon/farcast/concourse/entrance"
	"github.com/sofmon/farcast/concourse/lease"
	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/planck/translate"
)

const (
	account = "https://dv.acme-v02.test-api.pki.goog/account/abc"
	another = "https://dv.acme-v02.test-api.pki.goog/account/other"
)

// TestThePodThatFarcastWrites starts both containers as concourse/deploy writes
// them. Its own tests hold it to this file.
func TestThePodThatFarcastWrites(t *testing.T) {
	raw, err := os.ReadFile("../../deploy/testdata/entrance.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var d struct {
		Spec struct {
			Template struct {
				Spec struct {
					Grace      int `yaml:"terminationGracePeriodSeconds"`
					Containers []struct {
						Name           string
						Args           []string
						ReadinessProbe struct{ Exec struct{ Command []string } } `yaml:"readinessProbe"`
						Resources      struct{ Limits struct{ Memory string } }
					}
				}
			}
		}
	}
	if err := yaml.Unmarshal([]byte(strings.Split(string(raw), "\n---\n")[1]), &d); err != nil {
		t.Fatal(err)
	}
	pod := d.Spec.Template.Spec
	if len(pod.Containers) != 2 {
		t.Fatalf("the Pod has %d containers", len(pod.Containers))
	}
	serve, meter := pod.Containers[0], pod.Containers[1]
	if !slices.Equal(serve.ReadinessProbe.Exec.Command, []string{"/concourse-entrance", "ready"}) {
		t.Errorf("the Pod is asked with %v whether it is ready", serve.ReadinessProbe.Exec.Command)
	}

	flags, err := parse(serve.Args[1:], "--listen", "--listen-plain", "--lease", "--routes")
	if err != nil || serve.Args[0] != "serve" {
		t.Fatalf("the entrance is started with %v: %v", serve.Args, err)
	}
	p := fromFlags(slog.New(slog.DiscardHandler), flags, nil)
	if p.encrypted != ":8443" || p.plain != ":8080" || p.lease != ":10446" || standardMeter.address != ":10447" {
		t.Errorf("the entrance listens at %s, %s and %s, and the meter at %s", p.encrypted, p.plain, p.lease, standardMeter.address)
	}
	if _, err := parse(meter.Args[1:], "--lease"); err != nil || meter.Args[0] != "meter" {
		t.Errorf("the meter is started with %v: %v", meter.Args, err)
	}

	// Go begins to save well before the container ends.
	for _, c := range []struct {
		limit string
		want  string
		saves int
	}{{serve.Resources.Limits.Memory, "256Mi", serveMemory}, {meter.Resources.Limits.Memory, "48Mi", meterMemory}} {
		if n, err := strconv.Atoi(strings.TrimSuffix(c.limit, "Mi")); err != nil || c.limit != c.want || c.saves > n<<20*3/4 {
			t.Errorf("a container ends at %s, and Go begins to save at %d MiB", c.limit, c.saves>>20)
		}
	}
	// Kubernetes ends the Pod only after both have ended by themselves.
	if grace := time.Duration(pod.Grace) * time.Second; standard.notice+standard.end >= standardMeter.stays || standardMeter.stays >= grace {
		t.Errorf("the entrance needs %v, the meter %v, and the Pod gets %v", standard.notice+standard.end, standardMeter.stays, grace)
	}
}

// record is a route record with these hostnames, all of the application web.
func record(t *testing.T, revision int64, account string, hostnames ...string) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	spelled, err := routes.EncodeDoorKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	d := &routes.Document{
		Version: routes.Version, Revision: revision, Since: "2026-12-24",
		Budget:    routes.Budget{MonthlyUSDCents: 1000},
		Speed:     routes.Speed{TotalMbps: 10},
		DoorImage: "example.com/door@sha256:" + strings.Repeat("a", 64), ACMEAccount: account,
		Address: "203.0.113.7", AddressName: "farcast-p41-abcd", EntranceKey: spelled,
	}
	origin, err := routes.Origin("instance", "site", "https://example.com/site.git", "farcast")
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range hostnames {
		d.Routes = append(d.Routes, routes.Route{
			Protocol: routes.ProtocolHTTPS, Port: routes.PortHTTPS, Hostname: h, OpenedIn: routes.OpenedInPod,
			Paths: []routes.Path{{Path: "/", Namespace: "site", Application: "web", Origin: origin, DoorKey: spelled, Kind: routes.KindPages}},
		})
	}
	raw, err := d.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// replace writes a file the way Kubernetes changes a mounted one: at once.
func replace(t *testing.T, file string, raw []byte) {
	t.Helper()
	if err := errors.Join(os.WriteFile(file+".new", raw, 0o600), os.Rename(file+".new", file)); err != nil {
		t.Fatal(err)
	}
}

// notes is a log that a test can read while the program writes it.
type notes struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (n *notes) Write(b []byte) (int, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.buf.Write(b)
}

func (n *notes) String() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.buf.String()
}

// zone is DNS for a test.
type zone struct {
	mu      sync.Mutex
	account string // that every hostname's record names, or "" for no record
	silent  bool
	keep    time.Duration // of an empty answer
	asked   []string
}

func (z *zone) set(change func(*zone)) {
	z.mu.Lock()
	defer z.mu.Unlock()
	change(z)
}

func (z *zone) caa(_ context.Context, hostname string) (dnsrecords.Found, error) {
	z.mu.Lock()
	defer z.mu.Unlock()
	z.asked = append(z.asked, hostname)
	switch {
	case z.silent:
		return dnsrecords.Found{}, dnsrecords.ErrNoAnswer
	case z.account == "":
		return dnsrecords.Found{Keep: z.keep}, nil
	}
	return dnsrecords.Found{At: hostname, Records: []dnsrecords.CAA{
		{Tag: "issue", Value: dnsrecords.Value("pki.goog", z.account) + "; validationmethods=" + dnsrecords.Method},
	}}, nil
}

// site is a program with TechnoCore on one side and an app's door on the other.
type site struct {
	t       *testing.T
	program *program
	zone    *zone
	log     *notes
	file    string
	kernel  *lease.EntranceClient
	stop    context.CancelFunc
	ended   chan error

	mu    sync.Mutex
	ports map[string]string // where each of its names listens
}

func start(t *testing.T, change ...func(*times)) *site {
	t.Helper()
	s := &site{t: t, zone: &zone{account: account}, log: &notes{}, file: filepath.Join(t.TempDir(), routes.Key),
		ended: make(chan error, 1), ports: map[string]string{}}
	pair := func(name string) lease.KeyPair {
		crt, key, err := lease.NewKeyPair(name)
		if err != nil {
			t.Fatal(err)
		}
		own, err := lease.ParseKeyPair(crt, key)
		if err != nil {
			t.Fatal(err)
		}
		return own
	}
	own, technocore := pair("entrance"), pair("technocore")

	p := newProgram(slog.New(slog.NewTextHandler(s.log, nil)), filepath.Dir(s.file), s.zone.caa)
	p.encrypted, p.plain, p.lease, p.ready = "encrypted", "plain", "lease", "ready"
	p.listen = func(ctx context.Context, name string) (net.Listener, error) {
		ln, err := listen(ctx, "127.0.0.1:0")
		if err == nil {
			s.mu.Lock()
			s.ports[name] = ln.Addr().String()
			s.mu.Unlock()
		}
		return ln, err
	}
	const soon = 20 * time.Millisecond
	p.times = times{lease: soon, record: soon, report: soon, right: soon, wrong: soon, silent: soon, first: soon, sure: soon, doubt: soon,
		ready: time.Hour, notice: 5 * soon, end: 10 * soon}
	for _, c := range change {
		c(&p.times)
	}
	door := listenAsDoor(t)
	p.doors.port = door.Port()
	p.doors.lookup = func(context.Context, string) ([]netip.Addr, error) { return []netip.Addr{door.Addr()}, nil }
	s.program = p

	ctx, stop := context.WithCancel(context.Background())
	s.stop = stop
	go func() { s.ended <- p.serve(ctx, own, technocore.Certificate()) }()
	t.Cleanup(func() {
		stop()
		select {
		case err := <-s.ended:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(10 * time.Second):
			t.Error("the program does not end")
		}
		// Nothing of it says who came or for what.
		for _, secret := range []string{"site.example", "www.example", "127.0.0.1", "abc"} {
			if strings.Contains(s.log.String(), secret) {
				t.Errorf("the log has %q in it:\n%s", secret, s.log)
			}
		}
	})
	s.until("the port for TechnoCore opens", func() bool { return s.port("lease") != "" })
	kernel, err := lease.NewEntranceClient(netip.MustParseAddrPort(s.port("lease")), technocore, own.Certificate())
	if err != nil {
		t.Fatal(err)
	}
	s.kernel = kernel
	return s
}

func (s *site) port(name string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ports[name]
}

func (s *site) until(what string, yes func() bool) {
	s.t.Helper()
	for end := time.Now().Add(10 * time.Second); !yes(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			s.t.Fatalf("it never happened that %s. The log:\n%s", what, s.log)
		}
	}
}

// grant is one round of TechnoCore.
func (s *site) grant(state lease.State, more uint64) lease.Report {
	s.t.Helper()
	return s.grantAt(state, more, 1000)
}

func (s *site) grantAt(state lease.State, more, mbps uint64) lease.Report {
	s.t.Helper()
	r, err := s.kernel.Report(s.t.Context())
	if err != nil {
		s.t.Fatal(err)
	}
	g := r.NextGrant()
	g.State, g.Allowed, g.ValidForSeconds, g.SpeedMbps = state, r.Taken+more, 60, mbps
	if state != lease.Open {
		g.Allowed, g.ValidForSeconds, g.SpeedMbps = 0, 0, 0
	}
	if r, err = s.kernel.Grant(s.t.Context(), g); err != nil {
		s.t.Fatal(err)
	}
	return r
}

// visit is a visitor who asks for a hostname and says hello to the door. The
// visitor stays until the end of the test. Go closes a connection that nothing
// uses any more, at a moment of its own, and the program ends with its last
// visitor.
func (s *site) visit(hostname string) (*tls.Conn, error) {
	conn, err := net.DialTimeout("tcp", s.port("encrypted"), time.Second)
	if err != nil {
		return nil, err
	}
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	c := tls.Client(conn, &tls.Config{ServerName: hostname, InsecureSkipVerify: true})
	if err := echo(c); err != nil {
		_ = conn.Close()
		return nil, err
	}
	s.t.Cleanup(func() { _ = conn.Close() })
	return c, nil
}

func echo(c net.Conn) error {
	got := make([]byte, 5)
	if _, err := c.Write([]byte("hello")); err != nil {
		return err
	}
	if _, err := io.ReadFull(c, got); err != nil || string(got) != "hello" {
		return errors.Join(err, errors.New("no echo"))
	}
	return nil
}

func (s *site) opens(hostname string) (c *tls.Conn) {
	s.t.Helper()
	s.until("a visitor gets in", func() (ok bool) {
		var err error
		c, err = s.visit(hostname)
		return err == nil
	})
	return c
}

func (s *site) closes(hostname string) {
	s.t.Helper()
	s.until("a visitor is not let in", func() bool {
		c, err := s.visit(hostname)
		if err == nil {
			_ = c.Close()
		}
		return err != nil
	})
}

// listenAsDoor answers every visitor with what the visitor says, encrypted with
// a key that the entrance never sees.
func listenAsDoor(t *testing.T) netip.AddrPort {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "door"}, NotAfter: time.Now().Add(time.Hour)}
	raw, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = c.Close() }()
				secure := tls.Server(c, &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{raw}, PrivateKey: key}}})
				_, _ = io.Copy(secure, secure)
			}()
		}
	}()
	return ln.Addr().(*net.TCPAddr).AddrPort()
}

// TestOneSite goes through the life of a published site.
func TestOneSite(t *testing.T) {
	s := start(t)
	replace(t, s.file, record(t, 3, account, "site.example", "www.example"))
	s.until("the record is read", func() bool { return s.program.Visits().Revision == 3 })
	if s.port("encrypted") != "" || ready(t.Context(), s.port("ready")) == nil {
		t.Fatal("it is open or ready without a lease")
	}

	s.grant(lease.Open, 10<<20)
	s.until("it is ready", func() bool { return s.port("ready") != "" && ready(t.Context(), s.port("ready")) == nil })
	visitor, other := s.opens("site.example"), s.opens("www.example")
	r := s.grant(lease.Open, 10<<20)
	if r.Revision != 3 || r.Connections < 2 || r.Taken < 1000 {
		t.Errorf("TechnoCore reads %+v", r)
	}

	plain, err := net.Dial("tcp", s.port("plain"))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = plain.Write([]byte("GET /a HTTP/1.1\r\nHost: site.example\r\n\r\n"))
	if got, _ := io.ReadAll(plain); !strings.Contains(string(got), "\r\nLocation: https://site.example/a\r\n") {
		t.Errorf("without encryption: %q", got)
	}

	// One of the two is closed.
	replace(t, s.file, record(t, 4, account, "www.example"))
	s.until("the new record is read", func() bool { return s.program.Visits().Revision == 4 })
	if echo(visitor) == nil {
		t.Error("a hostname was closed, and its visitor is still served")
	}
	if err := echo(other); err != nil {
		t.Errorf("the other hostname's visitor lost the connection: %v", err)
	}
	s.closes("site.example")

	// A damaged record changes nothing.
	replace(t, s.file, []byte("{"))
	s.until("it says so", func() bool { return strings.Contains(s.log.String(), "cannot be read") })
	if err := echo(other); err != nil || s.program.Visits().Revision != 4 {
		t.Errorf("a damaged record: %v, revision %d", err, s.program.Visits().Revision)
	}

	// No answer from DNS changes nothing either, and the wrong one closes.
	s.zone.set(func(z *zone) { z.silent = true })
	time.Sleep(100 * time.Millisecond)
	if err := echo(other); err != nil {
		t.Errorf("DNS was silent: %v", err)
	}
	s.zone.set(func(z *zone) { z.silent, z.account = false, another })
	s.until("the visitor is sent away", func() bool { return echo(other) != nil })
	s.closes("www.example")
	s.zone.set(func(z *zone) { z.account = account })
	visitor = s.opens("www.example")

	// A resting site shuts both ports, and opens them again.
	s.grant(lease.Resting, 0)
	s.until("the ports are shut", func() bool {
		for _, name := range []string{"encrypted", "plain"} {
			if c, err := net.Dial("tcp", s.port(name)); err == nil {
				_ = c.Close()
				return false
			}
		}
		return true
	})
	if echo(visitor) == nil {
		t.Error("a visitor is served while the site rests")
	}
	if ready(t.Context(), s.port("ready")) != nil {
		t.Error("it is not ready any more")
	}
	s.grant(lease.Open, 10<<20)
	visitor = s.opens("www.example")

	// The end: a connection that is used stays for a moment, and TechnoCore can
	// still ask.
	s.stop()
	for began := time.Now(); time.Since(began) < 60*time.Millisecond; time.Sleep(5 * time.Millisecond) {
		if err := echo(visitor); err != nil {
			t.Fatalf("a visitor was cut off at the beginning of the end: %v", err)
		}
	}
	if _, err := s.kernel.Report(t.Context()); err != nil {
		t.Errorf("TechnoCore cannot ask while the program ends: %v", err)
	}
	for _, want := range []string{"The last good one stays", "reason=\"a tenth of the month's budget was used today", "unknown-hostname="} {
		if !strings.Contains(s.log.String(), want) {
			t.Errorf("the log does not say %q:\n%s", want, s.log)
		}
	}
}

// TestALeaseThatIsUsedUp shuts the ports, and does not let visitors in who then
// get nothing.
func TestALeaseThatIsUsedUp(t *testing.T) {
	s := start(t)
	replace(t, s.file, record(t, 1, account, "site.example"))
	s.grant(lease.Open, 200<<10)
	s.opens("site.example")
	s.grant(lease.Open, enough-1)
	s.until("the port is shut", func() bool {
		c, err := net.Dial("tcp", s.port("encrypted"))
		if err == nil {
			_ = c.Close()
		}
		return err != nil
	})
	// The port shuts first, and then the log says why.
	s.until("the log says why", func() bool { return strings.Contains(s.log.String(), "allows nothing more") })
}

// TestTheSpeedIsTheLeases, and not a number of the entrance's own.
func TestTheSpeedIsTheLeases(t *testing.T) {
	s := start(t)
	replace(t, s.file, record(t, 1, account, "site.example"))
	s.grant(lease.Open, 10<<20)
	visitor := s.opens("site.example")
	took := func() time.Duration {
		time.Sleep(5 * s.program.times.lease)
		began := time.Now()
		page := make([]byte, 128<<10)
		go func() { _, _ = visitor.Write(page) }()
		if _, err := io.ReadFull(visitor, page); err != nil {
			t.Fatal(err)
		}
		return time.Since(began)
	}
	if d := took(); d > 300*time.Millisecond {
		t.Errorf("256 KiB took %v at 1000 Mbit/s", d)
	}
	// 4 for all are 2 for one address, or 250 KB a second. A quarter of a second
	// was saved up.
	s.grantAt(lease.Open, 10<<20, 4)
	if d := took(); d < 600*time.Millisecond || d > 3*time.Second {
		t.Errorf("256 KiB took %v at 4 Mbit/s", d)
	}
}

// TestTheEndOfTheProgram: the balancer sends visitors here for a while after
// Kubernetes has said stop.
func TestTheEndOfTheProgram(t *testing.T) {
	s := start(t, func(p *times) { p.notice, p.end = 400*time.Millisecond, time.Minute })
	replace(t, s.file, record(t, 1, account, "site.example"))
	s.grant(lease.Open, 10<<20)
	visitor := s.opens("site.example")
	s.stop()
	time.Sleep(100 * time.Millisecond)
	if _, err := s.visit("site.example"); err != nil {
		t.Errorf("a visitor came while the balancer did not know it yet: %v", err)
	}
	s.until("nobody new gets in", func() bool {
		c, err := net.Dial("tcp", s.port("encrypted"))
		if err == nil {
			_ = c.Close()
		}
		return err != nil
	})
	if err := echo(visitor); err != nil {
		t.Errorf("an answer that is under way: %v", err)
	}
	// Now the money ends too. Nobody can be served any more, so nothing keeps
	// the program for the rest of the minute.
	s.grant(lease.Closed, 0)
	select {
	case err := <-s.ended:
		s.ended <- err
		if err != nil {
			t.Error(err)
		}
	case <-time.After(5 * time.Second):
		t.Error("it does not end")
		s.program.server.Shut()
	}
}

// TestAnotherAccount: the visitors of a site whose DNS names the account from
// before are not let in, although nobody touched DNS.
func TestAnotherAccount(t *testing.T) {
	s := start(t)
	replace(t, s.file, record(t, 1, account, "site.example"))
	s.grant(lease.Open, 10<<20)
	visitor := s.opens("site.example")
	replace(t, s.file, record(t, 2, another, "site.example"))
	s.until("the new record is read", func() bool { return s.program.Visits().Revision == 2 })
	if echo(visitor) == nil {
		t.Error("the visitor is still served")
	}
	time.Sleep(5 * s.program.times.first)
	if _, err := s.visit("site.example"); err == nil {
		t.Error("a new visitor gets in")
	}
	s.zone.set(func(z *zone) { z.account = another })
	s.opens("site.example")
	if n := strings.Count(s.log.String(), "works with a new route record"); n != 2 {
		t.Errorf("two records were read, and the log says so %d times", n)
	}
	s.program.doors.mu.Lock()
	n := len(s.program.doors.services)
	s.program.doors.mu.Unlock()
	replace(t, s.file, record(t, 3, another))
	s.until("no hostname is open", func() bool { return s.program.Visits().Revision == 3 })
	s.program.doors.mu.Lock()
	defer s.program.doors.mu.Unlock()
	if n == 0 || len(s.program.doors.services) != 0 {
		t.Errorf("%d ways to doors were known, and %d still are", n, len(s.program.doors.services))
	}
}

// TestTheCountsInTheLog: one line for what was new in that time, and none
// without news.
func TestTheCountsInTheLog(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		log := &notes{}
		p := newProgram(slog.New(slog.NewTextHandler(log, nil)), t.TempDir(), nil)
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		go p.countAloud(ctx)
		port := make(chan net.Conn)
		ended := p.server.Open(gate{port, ctx.Done()}, gate{nil, ctx.Done()})
		defer func() {
			stop()
			if err := <-ended; err == nil {
				t.Error("a port that closes by itself is no error")
			}
		}()
		come := func() {
			ours, theirs := net.Pipe()
			port <- ours
			_, _ = theirs.Write([]byte("GET / HTTP/1.1\r\n\r\n"))
			_ = theirs.Close()
		}
		come()
		come()
		time.Sleep(10*time.Minute + time.Second)
		come()
		time.Sleep(time.Minute)
		synctest.Wait()
		var lines []string
		for line := range strings.Lines(log.String()) {
			_, line, _ = strings.Cut(strings.TrimSpace(line), "msg=")
			lines = append(lines, line)
		}
		const rest = " unknown-hostname=0 application-not-reached=0 faults=0"
		want := []string{
			`"visitors since the last line" connections=2 displaced=0 no-place=0 unreadable=2` + rest,
			`"visitors since the last line" connections=1 displaced=0 no-place=0 unreadable=1` + rest,
		}
		if !slices.Equal(lines, want) {
			t.Errorf("the log says\n%s", strings.Join(lines, "\n"))
		}
	})
}

// gate is a listener for connections in memory.
type gate struct {
	in     chan net.Conn
	closed <-chan struct{}
}

func (g gate) Accept() (net.Conn, error) {
	select {
	case c := <-g.in:
		return c, nil
	case <-g.closed:
		return nil, net.ErrClosed
	}
}
func (g gate) Close() error   { return nil }
func (g gate) Addr() net.Addr { return &net.TCPAddr{} }

// TestALateAnswerFromDNS belongs to a question about the account from before.
func TestALateAnswerFromDNS(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		z := &zone{account: account}
		first := make(chan struct{})
		var asked atomic.Int64
		folder := t.TempDir()
		p := newProgram(slog.New(slog.DiscardHandler), folder, func(ctx context.Context, hostname string) (dnsrecords.Found, error) {
			if asked.Add(1) == 1 {
				defer func() { <-first }()
			}
			return z.caa(ctx, hostname)
		})
		replace(t, p.record, record(t, 1, account, "site.example"))
		p.readRecord()
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		go p.watchNames(ctx)
		time.Sleep(10 * time.Second)
		if n := asked.Load(); n != 1 {
			t.Errorf("%d questions at once about one hostname", n)
		}
		replace(t, p.record, record(t, 2, another, "site.example"))
		p.readRecord()
		time.Sleep(time.Second) // DNS says now that this one is not allowed
		close(first)
		synctest.Wait()
		p.mu.Lock()
		defer p.mu.Unlock()
		if n := p.hostnames["site.example"]; n.open || !n.answered {
			t.Errorf("open %v, answered %v", n.open, n.answered)
		}
	})
}

func TestAPortThatIsTaken(t *testing.T) {
	for _, name := range []string{"encrypted", "plain", "lease", "ready"} {
		crt, key, err := lease.NewKeyPair("x")
		if err != nil {
			t.Fatal(err)
		}
		own, err := lease.ParseKeyPair(crt, key)
		if err != nil {
			t.Fatal(err)
		}
		p := newProgram(slog.New(slog.DiscardHandler), t.TempDir(), (&zone{}).caa)
		p.encrypted, p.plain, p.lease, p.ready = "encrypted", "plain", "lease", "ready"
		p.times.lease, p.times.ready = time.Millisecond, time.Millisecond
		p.listen = func(ctx context.Context, address string) (net.Listener, error) {
			if address == name {
				return nil, errors.New("127.0.0.1 is taken")
			}
			return listen(ctx, "127.0.0.1:0")
		}
		g := p.holder.Report(lease.Visits{}).NextGrant()
		g.State, g.Allowed, g.ValidForSeconds, g.SpeedMbps = lease.Open, 1<<20, 60, 10
		if err := p.holder.Accept(g); err != nil {
			t.Fatal(err)
		}
		if err := p.serve(t.Context(), own, own.Certificate()); err == nil || strings.Contains(err.Error(), "127") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// TestWhatDNSSays: when a hostname opens and closes, with the real times.
func TestWhatDNSSays(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		z := &zone{account: account, silent: true}
		folder := t.TempDir()
		p := newProgram(slog.New(slog.DiscardHandler), folder, z.caa)
		replace(t, filepath.Join(folder, routes.Key), record(t, 1, account, "site.example"))
		p.readRecord()
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		go p.watchNames(ctx)
		state := func(after time.Duration, answered, open bool) {
			t.Helper()
			time.Sleep(after)
			synctest.Wait()
			p.mu.Lock()
			defer p.mu.Unlock()
			if n := p.hostnames["site.example"]; n.answered != answered || n.open != open {
				t.Errorf("answered %v, open %v; want %v and %v", n.answered, n.open, answered, open)
			}
		}
		asked := func() (n int) {
			z.set(func(z *zone) { n = len(z.asked) })
			return n
		}
		state(10*time.Second, false, false)
		if n := asked(); n < 3 || n > 5 {
			t.Errorf("DNS was asked %d times in 10 seconds without an answer", n)
		}
		z.set(func(z *zone) { z.silent = false })
		state(4*time.Second, true, true)

		next := func() {
			t.Helper()
			for before, began := asked(), time.Now(); asked() == before; time.Sleep(100 * time.Millisecond) {
				if time.Since(began) > 4*time.Minute {
					t.Fatal("DNS is not asked again")
				}
			}
		}
		// A wrong answer closes nothing for a minute.
		z.set(func(z *zone) { z.account = "" })
		next()
		state(55*time.Second, true, true)
		z.set(func(z *zone) { z.account = account })
		state(time.Minute, true, true)
		// The next wrong one is the first again. Silence is no answer.
		z.set(func(z *zone) { z.account = "" })
		next()
		state(20*time.Second, true, true)
		z.set(func(z *zone) { z.silent = true })
		state(10*time.Minute, true, true)
		z.set(func(z *zone) { z.silent = false })
		state(31*time.Second, true, false)
		z.set(func(z *zone) { z.account = account })
		state(31*time.Second, true, true)

		// A server on the way may repeat the wrong one for longer than that.
		z.set(func(z *zone) { z.account, z.keep = "", 30*time.Minute })
		next()
		state(29*time.Minute, true, true)
		state(2*time.Minute, true, false)
		z.set(func(z *zone) { z.account = account })
		state(31*time.Second, true, true)
		z.set(func(z *zone) { z.account, z.keep = "", 24*time.Hour })
		next()
		state(59*time.Minute, true, true)
		state(2*time.Minute, true, false)
		z.set(func(z *zone) { z.account, z.keep = account, 0 })
		state(31*time.Second, true, true)

		// Another account of the instance: closed at once, until DNS names it.
		replace(t, p.record, record(t, 2, another, "site.example"))
		p.readRecord()
		state(0, false, false)
		state(time.Second, true, false)
		z.set(func(z *zone) { z.account = another })
		state(31*time.Second, true, true)
	})
}

// TestReady: without the right answer from DNS a new Pod is ready after three
// minutes, so that a redeploy ends.
func TestReady(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		folder := t.TempDir()
		p := newProgram(slog.New(slog.DiscardHandler), folder, nil)
		opened := make(chan struct{})
		p.listen = func(ctx context.Context, _ string) (net.Listener, error) {
			close(opened)
			return nil, errors.New("no")
		}
		replace(t, p.record, record(t, 1, account, "site.example"))
		p.readRecord()
		p.hostnames["site.example"].open = true
		if p.isReady() {
			t.Error("ready without a lease")
		}
		// An answer that is wrong: the Pod before may know better.
		p.hostnames["site.example"].answered, p.hostnames["site.example"].open = true, false
		g := p.holder.Report(lease.Visits{}).NextGrant()
		g.State = lease.Resting
		if err := p.holder.Accept(g); err != nil {
			t.Fatal(err)
		}
		if p.isReady() {
			t.Error("ready with a hostname that is not open")
		}
		began := time.Now()
		go func() { _ = p.becomeReady(t.Context()) }()
		<-opened
		if took := time.Since(began); took < 3*time.Minute || took > 3*time.Minute+time.Second {
			t.Errorf("ready after %v", took)
		}
		p.hostnames["site.example"].open = true
		if !p.isReady() {
			t.Error("a site that rests is not ready")
		}
		p.good = false
		if p.isReady() {
			t.Error("ready without a route record")
		}
	})
}

func TestTheWayToADoor(t *testing.T) {
	if doorPort != translate.DoorPort || doorPrefix != translate.DoorPrefix {
		t.Errorf("the door is at %d and %q, and farcast makes %d and %q", doorPort, doorPrefix, translate.DoorPort, translate.DoorPrefix)
	}
	to := entrance.Destination{Namespace: "site", Application: "web"}
	names, err := translate.NamesOfPublished(to.Application)
	if err != nil || names.DoorService != doorPrefix+to.Application {
		t.Errorf("%q, %v", names.DoorService, err)
	}
	real := listenAsDoor(t)
	d := newDoors()
	d.port = real.Port()
	var mu sync.Mutex
	var asked []string
	answer, failed := []netip.Addr{netip.MustParseAddr("127.0.0.1")}, error(nil)
	d.lookup = func(_ context.Context, name string) ([]netip.Addr, error) {
		mu.Lock()
		defer mu.Unlock()
		asked = append(asked, name)
		return answer, failed
	}
	says := func(addresses []netip.Addr, err error) {
		mu.Lock()
		defer mu.Unlock()
		answer, failed = addresses, err
	}
	questions := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(asked)
	}
	dial := func(second bool) error {
		c, err := d.dial(t.Context(), to, second)
		if err == nil {
			_ = c.Close()
		}
		return err
	}
	first := func() *service { return d.services["web.site"] }
	// later makes what is known old, and waits until DNS was asked again.
	later := func(s *service) {
		t.Helper()
		s.mu.Lock()
		s.until = time.Time{}
		s.mu.Unlock()
		before := len(questions())
		_ = dial(s != first())
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
			s.mu.Lock()
			done := s.asking == nil
			s.mu.Unlock()
			if done && len(questions()) == before+1 {
				return
			}
		}
		t.Errorf("DNS was not asked once more: %q", questions())
	}
	left := func(s *service) time.Duration {
		s.mu.Lock()
		defer s.mu.Unlock()
		return time.Until(s.until)
	}
	for range 3 {
		if err := errors.Join(dial(false), dial(true)); err != nil {
			t.Fatal(err)
		}
	}
	if got, want := questions(), []string{"web.site", "farcast-door-web.site"}; !slices.Equal(got, want) {
		t.Errorf("DNS was asked for %q", got)
	}
	pods := d.services["farcast-door-web.site"]
	if a, b := left(first()), left(pods); a < 50*time.Second || a > known || b < time.Second || b > knownPods {
		t.Errorf("DNS is asked again after %v and %v", a, b)
	}

	// Nobody answers there any more: it is asked again, but not at once.
	good := d.port
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	d.port = uint16(ln.Addr().(*net.TCPAddr).Port)
	_ = ln.Close()
	for range 3 {
		if err := dial(false); err == nil || err.Error() != errNoDoor.Error() {
			t.Errorf("%v", err)
		}
	}
	if got := questions(); len(got) != 2 {
		t.Errorf("DNS was asked again at once: %q", got)
	}
	// "Not at once" is a second, however many come meanwhile.
	if left := left(first()); left <= 0 || left > unknown {
		t.Errorf("DNS is asked again in %v", left)
	}
	soon := first().until
	time.Sleep(10 * time.Millisecond)
	first().forget(answer[0])
	if got := first().until; got != soon {
		t.Error("each visitor who finds nobody puts the next question off")
	}
	d.port = good

	// A visitor who leaves says nothing about the door.
	later(first())
	gone, leave := context.WithCancel(t.Context())
	leave()
	if _, err := d.dial(gone, to, false); err == nil {
		t.Error("somebody who has left got a connection")
	}
	if left := left(first()); left < 50*time.Second {
		t.Errorf("one visitor has left, and DNS is asked again in %v", left)
	}

	// DNS is silent. The door is still where it was.
	says(nil, errors.New("web.site: no answer from 127.0.0.1"))
	later(first())
	if err := dial(false); err != nil {
		t.Errorf("DNS is silent, and the door is lost: %v", err)
	}
	if left := left(first()); left <= 0 || left > unknown {
		t.Errorf("after no answer, DNS is asked again in %v", left)
	}

	// There is no such Service any more.
	says(nil, nil)
	later(first())
	if err := dial(false); err == nil || strings.Contains(err.Error(), "127") {
		t.Errorf("%v", err)
	}

	// Of several Pods, one is gone. The next attempt goes to the next one.
	says([]netip.Addr{netip.MustParseAddr("127.0.0.77"), netip.MustParseAddr("127.0.0.1")}, nil)
	later(pods)
	reached := 0
	for range 2 {
		c, err := d.dial(brief(t), to, true)
		if err == nil {
			reached++
			_ = c.Close()
		}
	}
	if reached == 0 {
		t.Error("only the first Pod is ever tried")
	}

	d.keep(map[string]entrance.Destination{"other.example": {Namespace: "shop", Application: "web"}})
	if len(d.services) != 0 {
		t.Errorf("%v", d.services)
	}
}

func brief(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	t.Cleanup(cancel)
	return ctx
}

// TestTheClustersDNS: "no such name" and "no answer" are different things.
func TestTheClustersDNS(t *testing.T) {
	before := net.DefaultResolver
	defer func() { net.DefaultResolver = before }()
	for what, c := range map[string]struct {
		fails error
		want  bool
	}{
		"no answer": {errors.New("no way"), true},
	} {
		net.DefaultResolver = &net.Resolver{PreferGo: true, Dial: func(context.Context, string, string) (net.Conn, error) { return nil, c.fails }}
		if _, err := inCluster(t.Context(), "web.site"); (err != nil) != c.want {
			t.Errorf("%s: %v", what, err)
		}
	}
}

func TestTheCommandLine(t *testing.T) {
	good := []string{"--listen=:1", "--lease=/a"}
	if got, err := parse(good, "--listen", "--lease"); err != nil || got["--listen"] != ":1" || got["--lease"] != "/a" {
		t.Errorf("%v, %v", got, err)
	}
	for _, args := range [][]string{nil, good[:1], append(good, "--listen=:2"), append(good, "--more=1"), {"--listen=:1", "--lease"}, {"--listen=:1", "--lease="}, {"serve"}} {
		if _, err := parse(args, "--listen", "--lease"); err == nil {
			t.Errorf("%q was accepted", args)
		}
	}

	folder := t.TempDir()
	write := func(name string, raw []byte) {
		if err := os.WriteFile(filepath.Join(folder, name), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{
		nil, {"open"}, {"serve"}, {"meter"},
		{"serve", "--listen=:0", "--listen-plain=:0", "--lease=" + folder, "--routes=" + folder},
		{"meter", "--lease=" + folder},
	} {
		if err := run(t.Context(), args, io.Discard); err == nil || strings.Contains(err.Error(), folder) {
			t.Errorf("%q: %v", args, err)
		}
	}
	crt, key, err := lease.NewKeyPair("x")
	if err != nil {
		t.Fatal(err)
	}
	write("tls.crt", crt)
	write("tls.key", key)
	write("technocore.crt", key)
	if _, _, err := keys(folder); err == nil || !strings.Contains(err.Error(), "damaged") {
		t.Errorf("%v", err)
	}
	write("technocore.crt", crt)
	if _, _, err := keys(folder); err != nil {
		t.Error(err)
	}
	if err := run(t.Context(), []string{"ready"}, io.Discard); !errors.Is(err, errNotReady) {
		t.Errorf("ready: %v", err)
	}
}

// TestTheNumbersOfTheDesign are in docs/design/concourse-p3-design.md, "The
// visitors' entrance".
func TestTheNumbersOfTheDesign(t *testing.T) {
	flags := map[string]string{"--listen": ":1", "--listen-plain": ":2", "--routes": "/routes"}
	p := fromFlags(slog.New(slog.DiscardHandler), flags, nil)
	if p.encrypted != ":1" || p.plain != ":2" || p.record != "/routes/"+routes.Key || p.lease != ":10446" || p.ready != "127.0.0.1:10448" {
		t.Errorf("it listens on %q, %q, %q and %q, and reads %s", p.encrypted, p.plain, p.lease, p.ready, p.record)
	}
	if enough != 32768 || p.times.notice != 10*time.Second || p.times.end != 35*time.Second || p.times.ready != 3*time.Minute ||
		p.times.sure != time.Minute || p.times.doubt != time.Hour || p.times.right != 3*time.Minute {
		t.Errorf("%d bytes, %+v", enough, p.times)
	}
	if m := standardMeter; m.address != ":10447" || m.file != "/proc/net/dev" || m.stays != 50*time.Second {
		t.Errorf("the meter is %+v", m)
	}
}

// TestTheSeparateMeter answers TechnoCore for as long as the entrance beside it
// may still send. Without a count it says so and does not end.
func TestTheSeparateMeter(t *testing.T) {
	pair := func(name string) (crt, key []byte, own lease.KeyPair) {
		crt, key, err := lease.NewKeyPair(name)
		if err != nil {
			t.Fatal(err)
		}
		if own, err = lease.ParseKeyPair(crt, key); err != nil {
			t.Fatal(err)
		}
		return crt, key, own
	}
	crt, key, own := pair("meter")
	theirs, _, technocore := pair("technocore")
	folder := t.TempDir()
	for name, raw := range map[string][]byte{"tls.crt": crt, "tls.key": key, "technocore.crt": theirs} {
		if err := os.WriteFile(filepath.Join(folder, name), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const table = "Inter-|   Receive  |  Transmit\n face |bytes packets errs drop fifo frame compressed multicast|bytes packets errs drop fifo colls carrier compressed\n" +
		"  lo: 5 1 0 0 0 0 0 0 5 1 0 0 0 0 0 0\n  eth0: 7 1 0 0 0 0 0 0 1234 1 0 0 0 0 0 0\n"
	file := filepath.Join(folder, "dev")
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := ln.Addr().String()
	_ = ln.Close()

	log := &notes{}
	m := separate{folder: folder, address: address, file: file, stays: 300 * time.Millisecond}
	ctx, stop := context.WithCancel(t.Context())
	ended := make(chan error, 1)
	go func() { ended <- m.count(ctx, slog.New(slog.NewTextHandler(log, nil))) }()
	for end := time.Now().Add(5 * time.Second); !strings.Contains(log.String(), "the meter is ready") && time.Now().Before(end); {
		time.Sleep(time.Millisecond)
	}
	client, err := lease.NewMeterClient(netip.MustParseAddrPort(address), technocore, own.Certificate())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Meter(t.Context()); err == nil || !strings.Contains(log.String(), "cannot be read") {
		t.Errorf("there is no count: %v, %s", err, log)
	}
	if err := os.WriteFile(file, []byte(table), 0o600); err != nil {
		t.Fatal(err)
	}
	if n, err := client.Meter(t.Context()); err != nil || n.Sent != 1234 {
		t.Errorf("the count is %+v, %v", n, err)
	}

	stop()
	time.Sleep(100 * time.Millisecond)
	if n, err := client.Meter(t.Context()); err != nil || n.Sent != 1234 {
		t.Errorf("while the entrance may still send, the meter says %+v, %v", n, err)
	}
	select {
	case err := <-ended:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(5 * time.Second):
		t.Error("it does not end")
	}
}
