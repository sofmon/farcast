package ordertest

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/sofmon/farcast/concourse/order"
)

// Network leads to one authority, in memory. So a test can run in a bubble of
// testing/synctest, where waiting takes no time.
type Network struct {
	// Down makes every new connection fail.
	Down atomic.Bool

	lose, lost atomic.Int64

	mu     sync.Mutex
	dialed []string

	conns chan net.Conn
	done  chan struct{}
}

// Serve starts the authority and returns the way to it.
func (a *Authority) Serve(t testing.TB) (order.Way, *Network) {
	n := &Network{conns: make(chan net.Conn), done: make(chan struct{})}
	server := &http.Server{
		TLSConfig: a.TLS(), ErrorLog: log.New(io.Discard, "", 0),
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			a.ServeHTTP(w, r)
			if n.lose.Load() > 0 {
				n.lose.Add(-1)
				n.lost.Add(1)
				panic(http.ErrAbortHandler) // before anything has left
			}
		}),
	}
	go func() { _ = server.ServeTLS(listener{n}, "", "") }()
	var transports []*http.Transport
	t.Cleanup(func() {
		for _, each := range transports {
			each.CloseIdleConnections()
		}
		_ = server.Close()
	})
	return order.Way{Roots: a.Roots, Transport: func(each *http.Transport) {
		each.DialContext = n.dial
		transports = append(transports, each)
	}}, n
}

// Lose breaks the connection instead of the next n answers, after the authority
// has done what it was asked. The answer that is being given counts.
func (n *Network) Lose(answers int64) { n.lose.Store(answers) }

// Lost is how many answers were lost so far.
func (n *Network) Lost() int64 { return n.lost.Load() }

var errDown = errors.New("connect: there is no way to 203.0.113.9")

// Dialed are the addresses that somebody wanted to reach.
func (n *Network) Dialed() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Clone(n.dialed)
}

func (n *Network) dial(ctx context.Context, _, address string) (net.Conn, error) {
	n.mu.Lock()
	n.dialed = append(n.dialed, address)
	n.mu.Unlock()
	if n.Down.Load() {
		return nil, errDown
	}
	ours, theirs := net.Pipe()
	select {
	case n.conns <- theirs:
		return ours, nil
	case <-n.done:
	case <-ctx.Done():
	}
	return nil, errDown
}

type listener struct{ *Network }

func (l listener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l listener) Close() error   { close(l.done); return nil }
func (l listener) Addr() net.Addr { return &net.TCPAddr{} }

// Proxy is a way through a proxy that answers as f does.
func Proxy(t testing.TB, f http.HandlerFunc) order.Way {
	n := &Network{conns: make(chan net.Conn), done: make(chan struct{})}
	server := &http.Server{Handler: f, ErrorLog: log.New(io.Discard, "", 0)}
	go func() { _ = server.Serve(listener{n}) }()
	t.Cleanup(func() { _ = server.Close() })
	at := &url.URL{Scheme: "http", Host: "proxy.example:3128", User: url.UserPassword("concourse-renewer", "a credential")}
	return order.Way{Proxy: at, Transport: func(each *http.Transport) { each.DialContext = n.dial }}
}
