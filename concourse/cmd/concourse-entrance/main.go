// Command concourse-entrance is the visitors' entrance: the one part of an
// instance that the internet reaches ([ADR 0026] decision 4).
//
//	concourse-entrance serve --listen=:8443 --listen-plain=:8080 \
//	    --lease=<folder> --routes=<folder>
//	concourse-entrance meter --lease=<folder>
//	concourse-entrance ready
//
// serve lets visitors in. meter is the separate meter: the same image in a
// second container of the same Pod, with a key of its own. ready says whether
// the Pod may get visitors.
//
// This program knows the lease, the route record and DNS. The code that reads
// what strangers send is in the package concourse/entrance, which knows none of
// them.
//
// [ADR 0026]: ../../../docs/adr/0026-publishing-an-application.md
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/sofmon/farcast/concourse/dnsrecords"
	"github.com/sofmon/farcast/concourse/internal/quiet"
	"github.com/sofmon/farcast/concourse/lease"
	"github.com/sofmon/farcast/concourse/meter"
)

const (
	// readyAddress answers when the Pod may get visitors. Nobody outside the
	// Pod can reach it.
	readyAddress = "127.0.0.1:10448"

	// readyWithin is less than the 3 seconds after which Kubernetes counts the
	// check as failed.
	readyWithin = 2 * time.Second

	// serveMemory is where Go begins to save. The container ends at 256 MiB,
	// and about 100 MiB of that can be what the operating system keeps for 512
	// connections.
	serveMemory = 112 << 20
	meterMemory = 24 << 20 // of 48 MiB
)

// separate is the separate meter.
type separate struct {
	folder  string // with its keys
	address string
	file    string        // where the operating system counts
	stays   time.Duration // after it was told to stop
}

// standardMeter outlives the entrance beside it. Kubernetes tells both to stop
// at the same moment, and the entrance goes on sending for a while.
var standardMeter = separate{
	address: port(lease.MeterPort), file: meter.Path,
	stays: standard.notice + standard.end + 5*time.Second,
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout); err != nil {
		if !errors.Is(err, errNotReady) {
			fmt.Fprintf(os.Stderr, "concourse-entrance: %v\n", err)
		}
		stop()
		os.Exit(1)
	}
}

// errNotReady is never printed: Google keeps the text of a failed check for 30
// days.
var errNotReady = errors.New("not ready")

var errUsage = errors.New("usage: concourse-entrance serve --listen=:<port> --listen-plain=:<port> --lease=<folder> --routes=<folder>, " +
	"or concourse-entrance meter --lease=<folder>, or concourse-entrance ready")

func run(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 0 {
		return errUsage
	}
	log := slog.New(slog.NewTextHandler(out, nil))
	quiet.Libraries(log)
	switch args[0] {
	case "ready":
		return ready(ctx, readyAddress)

	case "meter":
		flags, err := parse(args[1:], "--lease")
		if err != nil {
			return err
		}
		debug.SetMemoryLimit(meterMemory)
		m := standardMeter
		m.folder = flags["--lease"]
		return m.count(ctx, log)

	case "serve":
		flags, err := parse(args[1:], "--listen", "--listen-plain", "--lease", "--routes")
		if err != nil {
			return err
		}
		own, technocore, err := keys(flags["--lease"])
		if err != nil {
			return err
		}
		dns, err := dnsrecords.System()
		if err != nil {
			return err
		}
		debug.SetMemoryLimit(serveMemory)
		return fromFlags(log, flags, dns.CAA).serve(ctx, own, technocore)
	}
	return errUsage
}

func fromFlags(log *slog.Logger, flags map[string]string, caa func(context.Context, string) (dnsrecords.Found, error)) *program {
	p := newProgram(log, flags["--routes"], caa)
	p.encrypted, p.plain = flags["--listen"], flags["--listen-plain"]
	p.lease, p.ready = port(lease.LeasePort), readyAddress
	return p
}

func port(n int) string { return ":" + strconv.Itoa(n) }

// parse reads --name=value and nothing else. Every name must be there once.
//
// farcast always writes the Deployment together with the image that belongs to
// it. So a flag that this program does not know is a mistake, unlike for an
// app's door.
func parse(args []string, names ...string) (map[string]string, error) {
	flags := map[string]string{}
	for _, name := range names {
		flags[name] = ""
	}
	for _, a := range args {
		name, value, _ := strings.Cut(a, "=")
		if before, ok := flags[name]; !ok || before != "" || value == "" {
			return nil, errUsage
		}
		flags[name] = value
	}
	for _, value := range flags {
		if value == "" {
			return nil, errUsage
		}
	}
	return flags, nil
}

// keys reads a part's own lease key, and the one certificate that it answers.
func keys(folder string) (own lease.KeyPair, technocore lease.Certificate, err error) {
	files := map[string][]byte{"tls.crt": nil, "tls.key": nil, "technocore.crt": nil}
	for name := range files {
		if files[name], err = os.ReadFile(filepath.Join(folder, name)); err != nil {
			return own, technocore, fmt.Errorf("the file %s with the keys for TechnoCore cannot be read. `farcast redeploy` makes new ones for all parts", name)
		}
	}
	own, err = lease.ParseKeyPair(files["tls.crt"], files["tls.key"])
	if err == nil {
		technocore, err = lease.ParseCertificate(files["technocore.crt"])
	}
	if err != nil {
		return own, technocore, errors.New("the keys for TechnoCore are damaged. `farcast redeploy` makes new ones for all parts")
	}
	return own, technocore, nil
}

// count answers TechnoCore until the entrance beside it must have ended.
func (m separate) count(ctx context.Context, log *slog.Logger) error {
	own, technocore, err := keys(m.folder)
	if err != nil {
		return err
	}
	counter := meter.Counter{Path: m.file}
	server, err := lease.NewMeterServer(own, technocore, counter)
	if err != nil {
		return err
	}
	ln, err := listen(ctx, m.address)
	if err != nil {
		return errors.New("the meter's port cannot be opened")
	}
	if _, err := counter.Sent(); err != nil {
		// It still answers, and TechnoCore names the reason to the operator.
		log.Error("the operating system's count of what this Pod has sent cannot be read. Without it the site stays closed")
	}
	log.Info("the meter is ready")

	all, end := context.WithCancel(context.WithoutCancel(ctx))
	defer end()
	defer context.AfterFunc(ctx, func() { time.AfterFunc(m.stays, end) })()
	return server.Serve(all, ln)
}

// ready asks the running program.
func ready(ctx context.Context, address string) error {
	ctx, cancel := context.WithTimeout(ctx, readyWithin)
	defer cancel()
	conn, err := new(net.Dialer).DialContext(ctx, "tcp", address)
	if err != nil {
		return errNotReady
	}
	_ = conn.Close()
	return nil
}

// listen opens a port. It uses one way to the visitor for each connection, and
// sends nothing on a connection that is quiet: the entrance has its own limits.
func listen(ctx context.Context, address string) (net.Listener, error) {
	c := net.ListenConfig{KeepAlive: -1}
	c.SetMultipathTCP(false)
	return c.Listen(ctx, "tcp4", address)
}
