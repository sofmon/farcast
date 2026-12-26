// Command concourse-renewer is the certificate renewer: it gets the
// certificates of the published hostnames and renews them ([ADR 0026] decision
// 8).
//
//	concourse-renewer serve --routes=<folder> --account=<folder> --proxy=<folder>
//
// All three are mounted by Kubernetes and read again at every look, once a
// minute. So a new route, a new account and a new credential for FatLine
// restart nothing. What it decides is in the package concourse/renewer.
//
// It listens nowhere, and it holds no credential of the cloud provider.
//
// [ADR 0026]: ../../../docs/adr/0026-publishing-an-application.md
package main

import (
	"context"
	"crypto/ecdsa"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strings"
	"syscall"

	"github.com/sofmon/farcast/concourse/authority"
	"github.com/sofmon/farcast/concourse/certstatus"
	"github.com/sofmon/farcast/concourse/dnsrecords"
	"github.com/sofmon/farcast/concourse/internal/quiet"
	"github.com/sofmon/farcast/concourse/order"
	"github.com/sofmon/farcast/concourse/renewer"
	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/technocore/kube"
)

const (
	// memory is where Go begins to save. The container ends at 64 MiB.
	memory = 44 << 20
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout, inCluster); err != nil {
		fmt.Fprintf(os.Stderr, "concourse-renewer: %v\n", err)
		stop()
		os.Exit(1)
	}
}

func inCluster() (renewer.Cluster, error) {
	c, err := kube.InCluster()
	if err != nil {
		return nil, err
	}
	return c.As(renewer.Manager), nil
}

var errUsage = errors.New("usage: concourse-renewer serve --routes=<folder> --account=<folder> --proxy=<folder>")

func run(ctx context.Context, args []string, out io.Writer, cluster func() (renewer.Cluster, error)) error {
	if len(args) == 0 || args[0] != "serve" {
		return errUsage
	}
	f, err := parse(args[1:])
	if err != nil {
		return err
	}
	c, err := cluster()
	if err != nil {
		return err
	}
	dns, err := dnsrecords.System()
	if err != nil {
		return err
	}
	debug.SetMemoryLimit(memory)
	log := slog.New(slog.NewTextHandler(out, nil))
	quiet.Libraries(log)
	r := &renewer.Renewer{
		Record: f.record, Account: f.account, DNS: dns, Cluster: c, Connect: f.connect, Log: log,
	}
	r.Log.Info("the certificate renewer has started")
	r.Run(ctx)
	r.Log.Info("the certificate renewer has ended")
	return nil
}

// folders are what Kubernetes mounts.
type folders struct{ routes, own, proxy string }

// parse reads --name=value and nothing else. Every name must be there once.
func parse(args []string) (*folders, error) {
	f := &folders{}
	names := map[string]*string{"--routes": &f.routes, "--account": &f.own, "--proxy": &f.proxy}
	for _, a := range args {
		name, value, _ := strings.Cut(a, "=")
		if to := names[name]; to == nil || *to != "" || value == "" {
			return nil, errUsage
		} else {
			*to = value
		}
	}
	if f.routes == "" || f.own == "" || f.proxy == "" {
		return nil, errUsage
	}
	return f, nil
}

func (f *folders) record() (*routes.Document, error) {
	raw, err := os.ReadFile(filepath.Join(f.routes, routes.Key))
	if err != nil {
		return nil, err
	}
	return routes.Parse(raw)
}

func (f *folders) account() (order.Account, error) {
	address, err1 := os.ReadFile(filepath.Join(f.own, order.AddressFile))
	key, err2 := os.ReadFile(filepath.Join(f.own, order.KeyFile))
	if err := errors.Join(err1, err2); err != nil {
		return order.Account{}, err
	}
	return order.ParseAccount(address, key)
}

// connect makes a client that reaches the authority through FatLine and in no
// other way.
func (f *folders) connect(a authority.Authority, account order.Account) renewer.Authority {
	raw, err := os.ReadFile(filepath.Join(f.proxy, renewer.ProxyFile))
	if err != nil {
		return noWay{}
	}
	proxy, err := url.Parse(strings.TrimSpace(string(raw)))
	if err != nil || proxy.Scheme != "http" || proxy.Host == "" || proxy.User == nil {
		return noWay{}
	}
	return order.New(a, account.Address, account.Key, order.Way{Proxy: proxy})
}

// noWay stands for the authority while there is no credential for FatLine.
// Without a proxy the client would go out directly, and the cluster would let
// nothing through.
type noWay struct{}

var errNoWay = &order.Error{Problem: certstatus.NoWay}

func (noWay) Reach(context.Context) error { return errNoWay }

func (noWay) Order(context.Context, string, *ecdsa.PrivateKey) ([][]byte, error) {
	return nil, errNoWay
}

func (noWay) Revoke(context.Context, []byte) error { return errNoWay }
