package fatline

import (
	"log/slog"
	"net"
	"net/http"
	"time"

	fcrypto "github.com/sofmon/farcast/fatline/internal/crypto"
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
	log := s.cfg.Logger
	if log == nil {
		log = slog.Default()
	}
	log.Warn("fatline: too many tunnel connections have not authenticated; cutting the oldest",
		"max", s.limits.waiting, "cut_since_start", cut)
}
