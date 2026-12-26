// Package door is the app's door: the small program beside a published
// application, in the same Pod ([ADR 0026] decision 5).
//
// It opens the visitor's encrypted connection, asks the application, and passes
// on only what the rules for public pages allow, in both directions. The
// entrance in front of it sees encrypted bytes, and the application behind it
// sees neither a key nor who the visitor is.
//
// # Who can reach it
//
// Every byte it reads was chosen by a stranger, or by an application that may
// have been taken over by one. So everything that can grow has a limit: the
// connections (places.go), the requests at once on each, the memory for each,
// and the time that somebody may be silent.
//
// # What it says
//
// The log has counts and states, and never an address, a hostname, a path or a
// text from outside. What Go itself wants to write is counted and dropped.
//
// [ADR 0026]: ../../docs/adr/0026-publishing-an-application.md
package door

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"sync/atomic"
	"time"
)

const (
	// connections and streams are how many visitors' connections are open at
	// once, and how many requests at once on each. First guesses of the ADR.
	connections = 64
	streams     = 8

	// greetingWithin is how long a visitor may take for the handshake, and with
	// HTTP/1 for the headers of a request too. idleFor is how long a connection
	// may lie there without a request. With HTTP/2 that is also the time for a
	// request's headers, because Go has no other limit there. Such a connection
	// loses its place first.
	greetingWithin = 10 * time.Second
	idleFor        = 60 * time.Second

	// headers is the most that the headers of one request may take.
	headers = 16 << 10

	// window is how much a visitor may send ahead on one connection, which for
	// a public page is nothing worth more. frame is the largest HTTP/2 frame,
	// and the smallest that the standard allows as the largest. Go would take
	// 1 MiB, and takes the memory for it as soon as a frame is announced.
	window = 64 << 10
	frame  = 16 << 10

	// goodbye is how long answers that are under way may take when the Pod
	// ends. Kubernetes gives 45 seconds in all, of which 5 have passed when the
	// door hears of it (planck/translate/door.go).
	goodbye = 35 * time.Second

	rulesEvery        = 5 * time.Second
	certificatesEvery = time.Minute
	countsEvery       = time.Minute
)

// Config is what a door has to be told.
type Config struct {
	// Pod is the Pod's own address. The application is asked there.
	Pod netip.Addr

	// ApplicationPort is where the application listens.
	ApplicationPort int

	// The folders of the mounted certificates, of the door's own key and of its
	// rules.
	CertificateDir, KeyDir, RulesDir string

	Log *slog.Logger
}

// Door is a running door.
type Door struct {
	files  files
	places *places
	app    *application
	pod    netip.Addr
	log    *slog.Logger

	// Both are replaced in tests, where everybody has the same address and
	// nobody waits for ten seconds.
	ownPod   func(netip.Addr) bool
	patience time.Duration

	// How often the files are read and the counts written. Tests make them
	// shorter.
	rulesEvery, certificatesEvery, countsEvery time.Duration

	handshakes, unanswered atomic.Uint64
	faults                 atomic.Uint64
}

// New prepares a door. It opens nothing yet.
func New(c Config) (*Door, error) {
	if !usable(c.Pod) {
		return nil, errNoPod
	}
	if c.ApplicationPort < 1 || c.ApplicationPort > 65535 {
		return nil, errors.New("the application's port is not a number from 1 to 65535")
	}
	d := &Door{
		files:  files{certificates: c.CertificateDir, key: c.KeyDir, rules: c.RulesDir, log: c.Log, read: os.ReadFile},
		places: newPlaces(connections),
		app:    newApplication(netip.AddrPortFrom(c.Pod.Unmap(), uint16(c.ApplicationPort)).String()),
		pod:    c.Pod.Unmap(),
		log:    c.Log,

		patience:   patience,
		rulesEvery: rulesEvery, certificatesEvery: certificatesEvery, countsEvery: countsEvery,
	}
	d.ownPod = func(ip netip.Addr) bool { return ip.IsLoopback() || ip == d.pod }
	return d, nil
}

var errNoPod = errors.New("FARCAST_POD_IP does not hold the address of this Pod")

// usable refuses the machine's own address and the empty one. The application
// may trust whoever comes from its own machine.
func usable(pod netip.Addr) bool {
	return pod.IsValid() && !pod.Unmap().IsLoopback() && !pod.IsUnspecified()
}

// Serve lets visitors in from ln until ctx ends. Then it asks browsers to open
// a new connection elsewhere, finishes the answers that are under way, and
// returns nil.
//
// It serves without a certificate too, and refuses every visitor until there is
// one. The certificate comes after the Pod (ADR 0026 decision 8).
func (d *Door) Serve(ctx context.Context, ln net.Listener) error {
	watching, stop := context.WithCancel(ctx)
	defer stop()
	d.files.look(time.Now(), true)
	go every(watching, d.rulesEvery, func(now time.Time) { d.files.look(now, false) })
	go every(watching, d.certificatesEvery, func(now time.Time) { d.files.look(now, true) })
	go every(watching, d.countsEvery, d.count())

	server := d.server()
	ended := make(chan error, 1)
	go func() {
		ended <- server.ServeTLS(&listener{Listener: ln, places: d.places, own: d.ownPod, patience: d.patience}, "", "")
	}()
	select {
	case err := <-ended:
		return err
	case <-ctx.Done():
	}
	last, cancel := context.WithTimeout(context.WithoutCancel(ctx), goodbye)
	defer cancel()
	if err := server.Shutdown(last); err != nil {
		_ = server.Close()
	}
	return nil
}

func (d *Door) server() *http.Server {
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	protocols.SetHTTP2(true)
	s := &http.Server{
		Handler:                      d,
		Protocols:                    protocols,
		DisableGeneralOptionsHandler: true,
		ReadHeaderTimeout:            greetingWithin,
		IdleTimeout:                  idleFor,
		// No WriteTimeout: it would cut every long download. What takes its
		// place is in steady.go and answer.go.
		MaxHeaderBytes: headers,
		HTTP2: &http.HTTP2Config{
			MaxConcurrentStreams:          streams,
			MaxReceiveBufferPerConnection: window,
			MaxReceiveBufferPerStream:     window,
			MaxReadFrameSize:              frame,
			// Large cookies fit into the table, so a browser that knows them
			// there says them once and not with every request (mostAhead).
			MaxDecoderHeaderTableSize: headers,
		},
		ConnContext: func(ctx context.Context, c net.Conn) context.Context {
			return context.WithValue(ctx, visitorKey{}, visitorOf(c))
		},
		ErrorLog: log.New(d.Faults(), "", 0),
		TLSConfig: &tls.Config{
			MinVersion:     tls.VersionTLS13,
			GetCertificate: d.certificate,
			// With a ticket a browser comes back without being shown a
			// certificate, also for a hostname that was closed meanwhile.
			SessionTicketsDisabled: true,
		},
	}

	inTurn(s)
	return s
}

// certificate is the one to show for a greeting. With none the handshake ends.
func (d *Door) certificate(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	return d.files.certificate(hello.ServerName, time.Now()), nil
}

// ServeHTTP answers one request.
func (d *Door) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s := &sending{
		w: w, line: http.NewResponseController(w), visitor: r.Context().Value(visitorKey{}).(*visitor),
		patience: d.patience, alone: r.ProtoMajor < 2,
	}
	s.visitor.begins()
	defer s.visitor.ends()
	if err := d.answer(s, r); err != nil {
		// Go then breaks the answer off and writes nothing about it.
		panic(http.ErrAbortHandler)
	}
}

func (d *Door) answer(s *sending, r *http.Request) error {
	hostname := r.TLS.ServerName
	if status := refusal(r, hostname, d.files.open(hostname)); status != 0 {
		return s.refuse(r, status)
	}
	resp, err := d.app.ask(r, hostname)
	if err != nil {
		if r.Context().Err() == nil {
			d.unanswered.Add(1)
		}
		return s.refuse(r, http.StatusServiceUnavailable)
	}
	defer func() { _ = resp.Body.Close() }()
	dressAnswer(s.w.Header(), r, resp, d.files.open, time.Now())
	resp.Header = nil // what does not pass is not kept as long as the answer lasts
	return s.pass(r, resp)
}

// visitorKey is where a request's context has its *visitor.
type visitorKey struct{}

// count returns what writes the numbers down, once a minute and only if one
// has changed. A stranger can make each of them grow, and none makes a line of
// its own.
func (d *Door) count() func(time.Time) {
	var before [5]uint64
	return func(time.Time) {
		now := [5]uint64{
			d.handshakes.Load(), d.places.ended.Load(), d.places.refused.Load(), d.unanswered.Load(), d.faults.Load(),
		}
		if now == before {
			return
		}
		d.log.Info("in the last minute",
			"failed_handshakes", now[0]-before[0],
			"ended_for_a_new_visitor", now[1]-before[1],
			"refused_because_full", now[2]-before[2],
			"without_an_answer_from_the_application", now[3]-before[3],
			"faults", now[4]-before[4])
		before = now
	}
}

// Faults counts the messages that are written to it, and drops their text. Go's
// server puts the caller's address into them, and other parts of Go, which
// write to the standard logger, what an application has said. So the program
// sends that logger here too.
func (d *Door) Faults() io.Writer { return counting{d} }

type counting struct{ d *Door }

func (c counting) Write(line []byte) (int, error) {
	if bytes.HasPrefix(line, []byte("http: TLS handshake error")) {
		c.d.handshakes.Add(1)
	} else {
		c.d.faults.Add(1)
	}
	return len(line), nil
}

func every(ctx context.Context, d time.Duration, do func(time.Time)) {
	t := time.NewTicker(d)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			do(now)
		}
	}
}

// Ready reports whether the door and the application both let somebody in. It
// asks at the Pod's own address, and says nothing but yes or no: Google keeps
// the text of a failed check for 30 days (ADR 0026 decision 11).
//
// A door without a certificate is ready. Otherwise a new application's Pod
// would never be, and an update would wait for ever.
func Ready(ctx context.Context, pod netip.Addr, doorPort, applicationPort int) bool {
	return ownAddress(pod) && accept(ctx, pod, doorPort, applicationPort)
}

// ownAddress is usable, but for a test, which has no Pod.
var ownAddress = usable

// accept reports whether every one of the ports takes a connection.
func accept(ctx context.Context, at netip.Addr, ports ...int) bool {
	answers := make(chan bool, len(ports))
	for _, port := range ports {
		go func() {
			c, err := new(net.Dialer).DialContext(ctx, "tcp", net.JoinHostPort(at.String(), strconv.Itoa(port)))
			if err == nil {
				_ = c.Close()
			}
			answers <- err == nil
		}()
	}
	for range ports {
		if !<-answers {
			return false
		}
	}
	return true
}
