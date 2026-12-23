package farcast

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
)

// instanceTLS is how this SDK speaks to a FarCast module inside the instance.
// Every capability that does so goes through here, so there is one place that
// decides whom an application trusts and how it proves who it is.
type instanceTLS struct {
	// unavailable is the capability's own catch-all sentinel. Material that
	// cannot be used is reported as that, never as "not implemented" and
	// never as a state somebody could wait out.
	unavailable error
	// peer names the other side in a message ("the keyholder").
	peer string
	// The environment variables the material came from. A message names the
	// variable, never its content.
	envCA, envCert, envKey string

	caPEM, certPEM, keyPEM []byte
	// serverName is the identity the peer must present. Empty means the
	// endpoint's own host, which is right when the two coincide and wrong the
	// moment they do not.
	serverName string
}

// config builds the client's TLS configuration: TLS 1.3, the instance CA and
// nothing else, and this application's own leaf.
func (t instanceTLS) config() (*tls.Config, error) {
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(t.caPEM) {
		// Without the instance CA there is no way to tell the module from
		// anything else that answers on that address, and falling back to the
		// system roots would accept exactly that. Refuse instead.
		return nil, fmt.Errorf("%w: %s holds no certificate, so %s cannot be verified", t.unavailable, t.envCA, t.peer)
	}
	// The modules admit only callers they can identify. Without a leaf this
	// client would fail the handshake and report a transport error that looks
	// like an outage; naming the missing variable here sends an operator to
	// the workload rather than to the network.
	if len(t.certPEM) == 0 || len(t.keyPEM) == 0 {
		return nil, fmt.Errorf("%w: %s and %s are required; %s admits only callers it can identify",
			t.unavailable, t.envCert, t.envKey, t.peer)
	}
	leaf, err := tls.X509KeyPair(t.certPEM, t.keyPEM)
	if err != nil {
		// The message never includes the material: this function is handed a
		// private key, and a malformed one must not reach a log.
		return nil, fmt.Errorf("%w: %s and %s do not form a valid certificate and key",
			t.unavailable, t.envCert, t.envKey)
	}
	return &tls.Config{
		RootCAs:      pool,
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{leaf},
		ServerName:   t.serverName,
	}, nil
}
