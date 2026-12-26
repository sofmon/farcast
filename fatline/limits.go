package fatline

import (
	"log/slog"
	"net"
	"net/http"
	"time"

	fcrypto "github.com/sofmon/farcast/fatline/internal/crypto"
	"github.com/sofmon/farcast/fatline/internal/proxy"
	"github.com/sofmon/farcast/fatline/internal/router"
)

// tunnelLimits is what the public tunnel listener lets a peer hold.
//
// They are constants of the binary and not configuration: none of them depends
// on the deployment, and a flag could only loosen the boundary. Tests shorten
// them (export_test.go).
type tunnelLimits struct {
	// header bounds the TLS handshake as a whole, and then an HTTP/1 request's
	// headers. net/http takes the handshake's deadline from the server's read
	// and write timeouts, sets it once, and clears it when the handshake ends,
	// so sending a byte now and then does not extend it.
	header time.Duration
	// idle closes an authenticated connection that carries no request. HTTP/2
	// stops this clock while any stream is open, however quiet the stream, so
	// it never cuts a relay. It also bounds a header block an HTTP/2 peer
	// starts and does not finish.
	//
	// It must stay above the clients' own idle timeout (90 s in
	// fatline/tunnel): then the client is the side that lets go, and never
	// opens a stream on a connection the server is closing.
	idle time.Duration
	// waiting caps the connections that have not authenticated (router.Gate).
	waiting int
}

// defaultTunnelLimits are the limits every deployment runs with.
//
// waiting is sized by memory. Measured on Go 1.27.4 (2026-12-23), a stranger's
// connection costs about 11 KiB when silent and about 320 KiB when it sends as
// much of a handshake as crypto/tls will buffer, so 64 of them hold about
// 20 MiB of a container that requests 128 (deploy.RequestMemMiB). The tunnel's
// real peers are one operator and a few keepers.
var defaultTunnelLimits = tunnelLimits{
	header:  10 * time.Second,
	idle:    2 * time.Minute,
	waiting: 64,
}

// egressLimits is what the egress listener lets an application's connection
// hold before the policy has let it through. Constants, for tunnelLimits' reason.
//
// Only Pods inside the instance reach this listener. But it shares its process
// with the tunnel, and the application may be a public website that strangers
// have taken over (ADR 0022 decision 10).
type egressLimits struct {
	// header bounds a request's headers: from the connection's start for the
	// first request on it, from its first bytes for a later one.
	header time.Duration
	// headerBytes bounds their size. A CONNECT carries a host and a credential,
	// well under 1 KiB. Go's default is 1 MiB, which 64 connections could turn
	// into half of the container's memory.
	headerBytes int
	// idle closes a connection that carries no new request. Go closes one after
	// any CONNECT it refuses, so this is for those refused for plain HTTP.
	idle time.Duration
	// waiting caps the connections the policy has not let through.
	waiting int
}

// defaultEgressLimits are the limits every deployment runs with. waiting is a
// first guess, taken from the tunnel.
var defaultEgressLimits = egressLimits{
	header:      10 * time.Second,
	headerBytes: 16 << 10,
	idle:        2 * time.Minute,
	waiting:     64,
}

// defaultCallLimits bound the calls between applications, for each replica (ADR
// 0022 decision 10). They are constants for tunnelLimits' reason, and all first
// guesses; a walk is to measure them.
//
// A call goes through the process that carries the operator's own way in, and
// the application that calls may be a public website that strangers have taken
// over. The tunnel is subject to none of these.
//
// Callers rely on Idle: a client gives a connection up a minute before FatLine
// would (docs/call.md), so that no request goes out on one that is just closed.
var defaultCallLimits = proxy.CallLimits{
	PerCaller:      64,
	Total:          256,
	Reach:          5 * time.Second,
	FirstRecord:    10 * time.Second,
	Idle:           5 * time.Minute,
	BytesPerSecond: 10 << 20,
}

// egressServer is the HTTP server behind the egress listener. It sets no
// ReadTimeout and no WriteTimeout: a connection that is let through leaves the
// server and lasts as long as the application's own.
func (s *Server) egressServer() *http.Server {
	return &http.Server{
		Handler:           s.egress,
		ReadHeaderTimeout: s.egressLimits.header,
		MaxHeaderBytes:    s.egressLimits.headerBytes,
		IdleTimeout:       s.egressLimits.idle,
		ConnContext:       router.ConnContext,
	}
}

// serveEgress is ListenAndServe with every accepted connection counted by gate.
func serveEgress(srv *http.Server, gate *router.Gate, addr string) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	defer func() { _ = ln.Close() }()
	return srv.Serve(gate.Guard(ln))
}

// tunnelServer is the HTTP server behind the public tunnel listener.
//
// It sets no ReadTimeout and no WriteTimeout, and must not: on HTTP/2 both are
// deadlines on a stream's whole life, and a relay (streamHandler) is one stream
// that lasts as long as the session or transfer it carries.
func (s *Server) tunnelServer(gate *router.Gate) *http.Server {
	return &http.Server{
		Handler:           s.admit(s.ingressHandler()),
		TLSConfig:         fcrypto.ServerTLSConfig(s.cfg.ServerCert, s.cfg.ClientCA, s.admits),
		ReadHeaderTimeout: s.limits.header,
		IdleTimeout:       s.limits.idle,
		ConnState: func(c net.Conn, st http.ConnState) {
			s.sessions.ConnState(c, st)
			gate.ConnState(c, st)
		},
	}
}

// serveTunnel is ListenAndServeTLS with every accepted connection counted by
// gate. Certificates live in the server's TLSConfig, so the file arguments are
// empty.
func serveTunnel(srv *http.Server, gate *router.Gate, addr string) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	defer func() { _ = ln.Close() }()
	return srv.ServeTLS(gate.Guard(ln), "", "")
}

// reportCut records that strangers are filling the tunnel. It names no address:
// the one a connection arrives with may be another node's.
func (s *Server) reportCut(cut int64) {
	s.logger().Warn("fatline: too many tunnel connections have not authenticated; cutting the oldest",
		"max", s.limits.waiting, "cut_since_start", cut)
}

// reportEgressCut records that an application is filling the egress listener. It
// cannot say which: a connection has no name before its request is read.
func (s *Server) reportEgressCut(cut int64) {
	s.logger().Warn("fatline: too many egress connections have not been let through; cutting the oldest",
		"max", s.egressLimits.waiting, "cut_since_start", cut)
}

func (s *Server) logger() *slog.Logger {
	if s.cfg.Logger != nil {
		return s.cfg.Logger
	}
	return slog.Default()
}
