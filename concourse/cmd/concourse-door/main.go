// Command concourse-door is the app's door: it stands beside a published
// application, in the same Pod, and opens the visitors' encrypted connections.
//
//	concourse-door serve --listen=:10443 --application-port=8080 \
//	    --certificate=<folder> --key=<folder> --rules=<folder>
//	concourse-door ready
//
// Both need the Pod's own address in FARCAST_POD_IP. farcast writes the Pod
// (planck/translate/door.go), and nobody starts the door by hand. What it does
// is in the package concourse/door.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	stdlog "log"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/sofmon/farcast/concourse/door"
)

const (
	podIP = "FARCAST_POD_IP"

	// The two ports for ready, which is given no flags. planck/translate has
	// them too. It is not imported, because it would bring a YAML parser into a
	// program that strangers reach. A test compares the numbers.
	doorPort        = 10443
	applicationPort = 8080

	// memory is where Go begins to save. The container ends at 128 MiB, and
	// what the operating system keeps for the connections counts there too.
	memory = 96 << 20

	// readyWithin is less than the 3 seconds after which Kubernetes counts the
	// check as failed.
	readyWithin = 2 * time.Second
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Getenv(podIP), os.Stdout); err != nil {
		if !errors.Is(err, errNotReady) {
			fmt.Fprintf(os.Stderr, "concourse-door: %v\n", err)
		}
		stop()
		os.Exit(1)
	}
}

// errNotReady is never printed: Google keeps the text of a failed check for 30
// days.
var errNotReady = errors.New("not ready")

var errUsage = errors.New("usage: concourse-door serve --listen=:<port> --application-port=<port> " +
	"--certificate=<folder> --key=<folder> --rules=<folder>, or concourse-door ready")

// isReady is door.Ready, but for a test.
var isReady = door.Ready

func run(ctx context.Context, args []string, pod string, out io.Writer) error {
	if len(args) == 0 {
		return errUsage
	}
	address, _ := netip.ParseAddr(pod) // the zero address is refused below

	switch args[0] {
	case "ready":
		ctx, cancel := context.WithTimeout(ctx, readyWithin)
		defer cancel()
		if !isReady(ctx, address, doorPort, applicationPort) {
			return errNotReady
		}
		return nil
	case "serve":
	default:
		return errUsage
	}

	flags, unknown := parse(args[1:])
	for name, value := range flags {
		if value == "" {
			return fmt.Errorf("%s is missing. %w", name, errUsage)
		}
	}
	log := slog.New(slog.NewTextHandler(out, nil))
	if len(unknown) > 0 {
		log.Info("a newer farcast has written this Pod. What this door does not know is left out", "unknown", strings.Join(unknown, " "))
	}
	port, err := strconv.Atoi(flags["--application-port"])
	if err != nil {
		return errors.New("--application-port is not a number")
	}
	d, err := door.New(door.Config{
		Pod: address, ApplicationPort: port,
		CertificateDir: flags["--certificate"], KeyDir: flags["--key"], RulesDir: flags["--rules"],
		Log: log,
	})
	if err != nil {
		return err
	}
	stdlog.SetOutput(d.Faults())
	debug.SetMemoryLimit(memory)
	ln, err := net.Listen("tcp", flags["--listen"])
	if err != nil {
		return fmt.Errorf("the door's port cannot be opened. Perhaps the application uses it already: %w", err)
	}
	log.Info("the app's door is open")
	defer log.Info("the app's door is closed")
	return d.Serve(ctx, ln)
}

// parse reads --name=value and nothing else. It returns every flag that a door
// needs, with "" for one that is not there, and the names of those it does not
// know.
//
// Those are not an error. `farcast run` renders the Pod with its own flags and
// with the image of the door that the instance has, which may be older. A door
// that ended over a new flag would close the site.
func parse(args []string) (flags map[string]string, unknown []string) {
	flags = map[string]string{"--listen": "", "--application-port": "", "--certificate": "", "--key": "", "--rules": ""}
	for _, a := range args {
		name, value, _ := strings.Cut(a, "=")
		if _, ok := flags[name]; ok {
			flags[name] = value
		} else {
			unknown = append(unknown, name)
		}
	}
	return flags, unknown
}
