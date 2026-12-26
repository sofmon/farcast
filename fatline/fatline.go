// Package fatline is the FarCast data plane: the sole networking layer of an
// instance. It runs two planes as an ordinary userspace Pod (ADR 0003):
//
//   - the ingress mTLS tunnel — the operator (and later the FarSight GUI) dials
//     into the instance over one mutually-authenticated, multiplexed session;
//   - the egress proxy — an in-instance application reaches only the external
//     hosts its ./farcast manifest declares, deny-by-default, and calls only the
//     other applications it declares (ADR 0022).
//
// This is the Phase 2.1 artifact. The external point of presence (the carrier
// that makes the tunnel reachable across the internet) and the `farcast
// connect` command are bound in 2.3 (ADR 0005); Shrike is 2.2; the NetworkPolicy
// and sidecar that make FatLine unbypassable are Planck 4.2. FatLine
// authenticates the data plane with FarCast's own per-instance CA — never
// Google IAM — keeping the sovereign path free of any central dependency.
package fatline

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sofmon/farcast/fatline/event"
	"github.com/sofmon/farcast/fatline/internal/allowlist"
	"github.com/sofmon/farcast/fatline/internal/proxy"
	"github.com/sofmon/farcast/fatline/internal/router"
	"github.com/sofmon/farcast/fatline/policy"
	"github.com/sofmon/farcast/manifest/parser"
)

// Config configures a FatLine Server. mTLS material is minted by the crypto
// package; the allowlist is built from parsed manifest `external` declarations.
type Config struct {
	// TunnelListen is the ingress mTLS tunnel listen address (ClusterIP in 2.1).
	// Empty disables the tunnel.
	TunnelListen string
	// EgressListen is the forward-proxy listen address that the SDK's HTTPClient
	// points at (FARCAST_FATLINE_PROXY, injected by Planck 4.2). Empty disables
	// the egress proxy.
	EgressListen string

	// ServerCert is this listener's server leaf + key (server leg of the mTLS).
	ServerCert tls.Certificate
	// ClientCA verifies client leaves (no system-root fallback).
	ClientCA *x509.CertPool
	// Instance names the instance whose leaves the tunnel admits. Required
	// with TunnelListen. The rule is fixed: this instance's operator and its
	// named keeper devices, and nothing else its CA issues.
	Instance string
	// KeeperRoutes are the stream routes a keeper device may open. Every
	// other route is the operator's alone. Each must name a configured route.
	KeeperRoutes []string

	// Allowlist is the egress policy for an instance with no per-application
	// policy: declared external hosts, deny-by-default, one shared list.
	//
	// Policy supersedes it. When Policy is set every application is enforced
	// under its own declarations and there is no shared list at all — see
	// ADR 0013. This field survives for the tunnel-only and test paths that
	// have no applications to separate.
	Allowlist []parser.External

	// Policy is the per-application egress policy: who exists, what each may
	// reach, and the credential that identifies each one.
	//
	// Nil means no application can be identified, and therefore none may reach
	// anything — which is the correct reading of "policy was not delivered",
	// and is what a FatLine deployed before its first `farcast run` enforces.
	Policy *policy.Document
	// StreamRoutes are the in-instance services the operator may reach
	// through the tunnel, as a closed list fixed at deploy time. Empty means
	// the relay refuses everything, which is the correct default: an
	// instance with nothing to reach inward exposes no inward path.
	StreamRoutes []StreamRoute
	// Events receives egress decisions; Shrike (2.2) implements this. Nil logs
	// via slog.
	Events event.Sink

	// Endpoint is the externally advertised endpoint, reported in status.
	Endpoint string
	// Node is the node this replica runs on (EnvNode), reported in status.
	// Empty means unknown.
	Node string
	// ServiceAddr is the address of a Service in this cluster, as Kubernetes
	// tells every Pod for its own API (EnvServiceAddr). It checks FatLine's
	// list of internal ranges against the cluster it runs in: if the list does
	// not hold this address, it does not fit, and every external host is
	// refused (ADR 0022 decision 6). Empty means not in a cluster, and no
	// check.
	ServiceAddr string
	// Logger for diagnostics. Nil uses slog.Default().
	Logger *slog.Logger
}

// Server is the FatLine data plane: the ingress tunnel and the egress proxy.
type Server struct {
	cfg      Config
	admits   func(uri string) bool
	allow    *allowlist.List
	egress   Egress
	sessions *router.Table
	events   *event.BufferedSink
	policy   atomic.Pointer[policy.Document]
	calls    *proxy.Calls
	limits   tunnelLimits

	egressLimits egressLimits

	mu    sync.Mutex
	since time.Time
}

// New constructs a Server. At least one of TunnelListen / EgressListen must be set.
func New(cfg Config) (*Server, error) {
	if cfg.TunnelListen == "" && cfg.EgressListen == "" {
		return nil, errors.New("fatline: no listen address configured (set TunnelListen and/or EgressListen)")
	}
	// A malformed route table is refused here rather than on the first
	// relay: the operator finds out at deploy time, not during a recovery.
	if err := validateStreamRoutes(cfg.StreamRoutes); err != nil {
		return nil, err
	}
	if cfg.TunnelListen != "" && cfg.Instance == "" {
		return nil, errors.New("fatline: the tunnel needs the instance it serves (Config.Instance); it admits that instance's operator and keeper leaves and nothing else")
	}
	for _, name := range cfg.KeeperRoutes {
		if !slices.ContainsFunc(cfg.StreamRoutes, func(r StreamRoute) bool { return r.Name == name }) {
			return nil, fmt.Errorf("fatline: keeper route %q names no configured stream route", name)
		}
	}
	al := allowlist.New(cfg.Allowlist)
	if cfg.Policy != nil {
		al = allowlist.NewPerApp(cfg.Policy.ByTenant())
	}

	sink := cfg.Events
	if sink == nil {
		sink = event.SlogSink{Logger: cfg.Logger}
	}
	buffered := event.NewBufferedSink(sink, 0)

	s := &Server{
		cfg:      cfg,
		admits:   tunnelAdmits(cfg.Instance),
		allow:    al,
		sessions: router.NewTable(),
		events:   buffered,
		limits:   defaultTunnelLimits,

		egressLimits: defaultEgressLimits,
	}
	s.policy.Store(cfg.Policy)
	s.calls = proxy.NewCalls(defaultCallLimits, s.mayCall)
	s.egress = s.newEgress(nil, nil)
	return s, nil
}

// newEgress builds the egress proxy. Tests give it a resolver and a dialer; nil
// means the real ones.
func (s *Server) newEgress(resolve proxy.ResolveFunc, dial proxy.DialFunc) Egress {
	addr := s.cfg.ServiceAddr
	misfit := addr != "" && !proxy.Internal(addr)
	if misfit {
		s.logger().Error("fatline: this cluster's Services lie outside the address ranges FatLine knows as internal, so it cannot tell an external host from one of them; refusing every external host",
			"service_address", addr)
	}
	return proxy.New(proxy.Options{
		Allowlist:      s.allow,
		Events:         s.events,
		EnforceSNI:     true, // default-on; degrades only to authority-only, never off
		Identify:       s.identify,
		RefuseExternal: misfit,
		LetThrough:     router.LetThrough,
		Resolve:        resolve,
		DialContext:    dial,
		Calls:          s.calls,
	})
}

// Serve runs both planes until ctx is cancelled, then drains gracefully. It
// returns the first fatal listener error, or nil on a clean shutdown.
func (s *Server) Serve(ctx context.Context) error {
	s.mu.Lock()
	s.since = time.Now()
	s.mu.Unlock()

	go s.events.Run(ctx)

	var wg sync.WaitGroup
	errc := make(chan error, 2)

	var egressSrv *http.Server
	if s.cfg.EgressListen != "" {
		gate := router.NewGate(s.egressLimits.waiting, s.reportEgressCut)
		egressSrv = s.egressServer()
		wg.Go(func() {
			if err := serveEgress(egressSrv, gate, s.cfg.EgressListen); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errc <- fmt.Errorf("fatline: egress listener: %w", err)
			}
		})
	}

	var tunnelSrv *http.Server
	if s.cfg.TunnelListen != "" {
		gate := router.NewGate(s.limits.waiting, s.reportCut)
		tunnelSrv = s.tunnelServer(gate)
		wg.Go(func() {
			if err := serveTunnel(tunnelSrv, gate, s.cfg.TunnelListen); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errc <- fmt.Errorf("fatline: tunnel listener: %w", err)
			}
		})
	}

	var retErr error
	select {
	case <-ctx.Done():
	case retErr = <-errc:
	}
	shutdown(egressSrv)
	shutdown(tunnelSrv)
	wg.Wait()
	return retErr
}

// shutdown gracefully drains a server with a bounded timeout.
func shutdown(srv *http.Server) {
	if srv == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
}

// ingressHandler serves the tunnel. In 2.1 it answers the status probe; routing
// to in-instance services (the FarSight server) attaches here in later phases.
func (s *Server) ingressHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc(StatusPath, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(s.Status())
	})
	mux.HandleFunc("POST "+StreamPathPrefix+"{route}", s.streamHandler)
	return mux
}

// Status reports the boundary's current health.
func (s *Server) Status() ConnStatus {
	s.mu.Lock()
	since := s.since
	s.mu.Unlock()
	return ConnStatus{
		Connected: true,
		Endpoint:  s.cfg.Endpoint,
		Since:     since,
		Active:    s.sessions.Active(),
		Allowlist: s.allow.Hosts(),
		Node:      s.cfg.Node,
	}
}

// ReloadAllowlist atomically replaces the egress allowlist. Concurrent egress
// checks see either the old or the new list, never a mix.
func (s *Server) ReloadAllowlist(decls []parser.External) {
	s.allow.Reload(decls)
}

// ReloadPolicy atomically replaces the per-application egress policy.
//
// Both halves swap together — the credentials that identify applications and
// the declarations enforced for them. Swapping them separately would leave a
// window in which an application is identified and its policy is not yet
// there, and the honest behaviour in that window is a denial the operator
// never asked for.
//
// Open calls that the new policy does not allow are closed. Applications keep a
// connection and use it for many requests, so an old one could otherwise
// outlive the declaration it was opened under. Connections to external hosts
// are left to end by themselves.
func (s *Server) ReloadPolicy(doc *policy.Document) {
	defer s.calls.Recheck()
	s.policy.Store(doc)
	if doc == nil {
		s.allow.ReloadPerApp(nil)
		return
	}
	s.allow.ReloadPerApp(doc.ByTenant())
}

// identify resolves a presented credential to the application it belongs to.
//
// A nil policy identifies nobody, so every request is denied. That is the state
// of a FatLine deployed before its first `farcast run`, and denying is the only
// safe reading of it: an instance whose policy has not arrived cannot know what
// anyone is allowed to do.
func (s *Server) identify(credential string) (proxy.Caller, bool) {
	doc := s.policy.Load()
	if doc == nil {
		return proxy.Caller{}, false
	}
	app, ok := doc.Identify(credential)
	if !ok {
		return proxy.Caller{}, false
	}
	return proxy.Caller{Tenant: app.Tenant(), Namespace: app.Namespace, App: app.Name}, true
}

// mayCall is the policy in force as proxy.CallPolicy asks it.
func (s *Server) mayCall(caller, callee proxy.App) (addr string, exists, allowed bool) {
	doc := s.policy.Load()
	if doc == nil {
		return "", false, false
	}
	to, exists := doc.Find(callee.Namespace, callee.Name)
	from, _ := doc.Find(caller.Namespace, caller.Name)
	return to.Service, exists, exists && from.MayCall(callee.Namespace, callee.Name)
}

// Applications lists the tenants this FatLine holds policy for, for status.
func (s *Server) Applications() []string { return s.allow.Tenants() }

// DroppedEvents reports how many egress events were dropped because the event
// sink could not keep up (the block/allow decision always happened regardless).
func (s *Server) DroppedEvents() int64 { return s.events.Dropped() }

// String is redacted so a logged Config/Server can never leak key material.
func (s *Server) String() string {
	return fmt.Sprintf("fatline.Server{endpoint:%q active:%d}", s.cfg.Endpoint, s.sessions.Active())
}

// String is redacted: Config carries the server private key (in ServerCert), so
// it must never render in full.
func (c Config) String() string {
	return fmt.Sprintf("fatline.Config{tunnel:%q egress:%q hosts:%d …redacted…}",
		c.TunnelListen, c.EgressListen, len(c.Allowlist))
}
