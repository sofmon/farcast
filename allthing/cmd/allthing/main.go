// Command allthing is AllThing's gateway: where an instance's applications and
// its operator ask, and where windows of model time are planned, opened and
// closed.
//
// It runs in the cluster as a single replica, and keeps nothing on a disk: what
// must outlast it is in the instance's encrypted storage. It is not a tool for
// the operator, who has 'farcast ai'.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // tasks have time zones, and the image has no files

	"github.com/sofmon/farcast/allthing/catalog"
	"github.com/sofmon/farcast/allthing/gateway"
	"github.com/sofmon/farcast/allthing/policy"
	"github.com/sofmon/farcast/allthing/router"
	"github.com/sofmon/farcast/allthing/runtime"
	"github.com/sofmon/farcast/allthing/schedule"
	"github.com/sofmon/farcast/allthing/store"
	"github.com/sofmon/farcast/technocore/kube"
)

// What the gateway proves itself with. It arrives in the environment and not
// in a file, because a mounted Secret is a volume, and this process is
// specified to have none.
const (
	envCA         = "ALLTHING_TLS_CA"
	envCert       = "ALLTHING_TLS_CERT"
	envKey        = "ALLTHING_TLS_KEY"
	envClientCert = "ALLTHING_CLIENT_CERT"
	envClientKey  = "ALLTHING_CLIENT_KEY"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Getenv, os.Stdout, kernelStatus)
	stop()
	if err != nil {
		fmt.Fprintf(os.Stderr, "allthing: %v\n", err)
		os.Exit(1)
	}
}

// kernelStatus reads what the kernel says about money, as the Pod's own
// ServiceAccount.
func kernelStatus() (runtime.Meter, error) {
	c, err := kube.InCluster()
	if err != nil {
		return nil, err
	}
	return runtime.KernelStatus{Client: c}, nil
}

type options struct {
	instance, listen, health, control, storage, storageStatus string
}

func parse(args []string) (options, error) {
	var o options
	if len(args) == 0 || args[0] != "serve" {
		return o, errors.New("usage: allthing serve --instance=<name> --storage=<url> --storage-status=<url>")
	}
	fs := flag.NewFlagSet("allthing serve", flag.ContinueOnError)
	fs.SetOutput(io.Discard) // the error says it, and usage is not for a Pod's log
	fs.StringVar(&o.instance, "instance", "", "the instance this gateway belongs to")
	fs.StringVar(&o.listen, "listen", ":8443", "where applications ask")
	fs.StringVar(&o.health, "health-listen", ":8444", "where the kubelet asks")
	fs.StringVar(&o.control, "control-listen", ":9443", "where the operator asks")
	fs.StringVar(&o.storage, "storage", "", "the keyholder's data path, https://host:port")
	fs.StringVar(&o.storageStatus, "storage-status", "", "the keyholder's status port, http://host:port")
	if err := fs.Parse(args[1:]); err != nil {
		return o, err
	}
	switch {
	case fs.NArg() > 0:
		return o, errors.New("serve takes flags only")
	case o.instance == "" || o.storage == "" || o.storageStatus == "":
		return o, errors.New("serve needs --instance, --storage and --storage-status")
	case o.listen == "" || o.health == "" || o.control == "":
		return o, errors.New("serve needs an address for each of its three listeners")
	}
	return o, nil
}

// run is the process. It returns when ctx ends and everything is put down, or
// when a listener fails.
func run(ctx context.Context, args []string, env func(string) string, out io.Writer, status func() (runtime.Meter, error)) error {
	o, err := parse(args)
	if err != nil {
		return err
	}
	// A core or a full traceback is a copy of what applications asked, on a
	// node's disk or in the provider's log.
	if tb := strings.ToLower(env("GOTRACEBACK")); slices.Contains([]string{"all", "system", "crash", "wer", "1", "2"}, tb) {
		return fmt.Errorf("refusing to serve with GOTRACEBACK=%s: a failure would write this process's stacks to the log", tb)
	}
	if err := disableCoreDumps(); err != nil {
		return fmt.Errorf("core dumps cannot be turned off: %w", err)
	}
	material := map[string][]byte{}
	for _, name := range []string{envCA, envCert, envKey, envClientCert, envClientKey} {
		v := env(name)
		if v == "" {
			return fmt.Errorf("%s is not in the environment", name)
		}
		material[name] = []byte(v)
	}
	serverTLS, err := gateway.LoadTLS(material[envCA], material[envCert], material[envKey])
	if err != nil {
		return err
	}
	storage, err := store.NewKeyholder(store.KeyholderConfig{DataURL: o.storage, StatusURL: o.storageStatus, Instance: o.instance,
		CACertPEM: material[envCA], ClientCertPEM: material[envClientCert], ClientKeyPEM: material[envClientKey]})
	if err != nil {
		return err
	}
	meter, err := status()
	if err != nil {
		return err
	}

	// In this version no model is in the catalog and no public one is built
	// in, so there is no private half, no public one, and nothing to scale.
	r, err := router.New(policy.Policy{}, nil, nil)
	if err != nil {
		return err
	}
	log := slog.New(slog.NewJSONHandler(out, nil))
	engine, err := runtime.New(runtime.Config{Instance: o.instance, Catalog: catalog.Catalog{}, Measured: schedule.Assumed,
		Router: r, Records: store.NewRecords(storage), Meter: meter, Log: log})
	if err != nil {
		return err
	}
	server, err := gateway.New(o.instance, engine, log)
	if err != nil {
		return err
	}
	listeners := []*http.Server{server.Data(o.listen, serverTLS), server.Control(o.control, serverTLS), server.Health(o.health)}
	return serve(ctx, engine.Run, listeners, log)
}

// grace is how long calls may take to finish once the process must stop. The
// Pod is given thirty seconds for it all.
const grace = 10 * time.Second

func serve(ctx context.Context, loop func(context.Context), listeners []*http.Server, log *slog.Logger) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	failed := make(chan error, len(listeners))
	for _, l := range listeners {
		go func() {
			var err error
			if l.TLSConfig != nil {
				err = l.ListenAndServeTLS("", "")
			} else {
				err = l.ListenAndServe()
			}
			if !errors.Is(err, http.ErrServerClosed) {
				failed <- fmt.Errorf("the listener on %s: %w", l.Addr, err)
			}
		}()
	}
	looped := make(chan struct{})
	go func() { defer close(looped); loop(ctx) }()
	log.Info("allthing serves", "data", listeners[0].Addr, "control", listeners[1].Addr, "health", listeners[2].Addr)

	var err error
	select {
	case <-ctx.Done():
	case err = <-failed:
	}
	// The loop is told first: if a model is up, it costs money, and it is put
	// down whether or not the calls below end in time.
	stop()
	drain, cancel := context.WithTimeout(context.Background(), grace)
	defer cancel()
	closed := make(chan struct{})
	for _, l := range listeners {
		go func() {
			if l.Shutdown(drain) != nil {
				_ = l.Close()
			}
			closed <- struct{}{}
		}()
	}
	for range listeners {
		<-closed
	}
	<-looped
	log.Info("allthing stopped")
	return err
}
