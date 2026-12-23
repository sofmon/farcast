//go:build go1.27

package gateway

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"regexp"
	"strings"

	"github.com/sofmon/farcast/allthing/store"
)

// Who asks is decided by the certificate alone. The two forms below mirror
// fatline/identity, which issues them; a test asserts that they agree.

// operatorURI names the operator's own machine.
func operatorURI(instance string) string { return "farcast://" + instance + "/operator" }

var appPath = regexp.MustCompile(`^app/([a-z0-9][-a-z0-9]{0,62})/([a-z0-9][-a-z0-9]{0,62})$`)

// ownerOf reads whose a leaf is: an application's owner name, or the
// operator's, or nothing. A keeper's, a device's and AllThing's own leaf are
// nobody here.
func ownerOf(leaf *x509.Certificate, instance string) string {
	for _, u := range leaf.URIs {
		s := u.String()
		if s == operatorURI(instance) {
			return store.Operator
		}
		if rest, ok := strings.CutPrefix(s, "farcast://"+instance+"/"); ok {
			if m := appPath.FindStringSubmatch(rest); m != nil {
				return store.AppOwner(m[1], m[2])
			}
		}
	}
	return ""
}

// caller is who sent a request. A request with no verified certificate is
// nobody's: it can only mean that the handler stands behind a listener that
// did not ask for one.
func (s *Server) caller(r *http.Request) string {
	if r.TLS == nil {
		return ""
	}
	return s.owner(*r.TLS)
}

// owner is who has a connection.
func (s *Server) owner(c tls.ConnectionState) string {
	if len(c.VerifiedChains) == 0 || len(c.PeerCertificates) == 0 {
		return ""
	}
	return ownerOf(c.PeerCertificates[0], s.Instance)
}

// LoadTLS makes the configuration of both listeners from what the gateway is
// given. It never says what is wrong with a key, because that can quote it.
func LoadTLS(caPEM, certPEM, keyPEM []byte) (*tls.Config, error) {
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, errors.New("gateway: the server certificate and key are not a valid pair")
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		return nil, errors.New("gateway: the instance CA holds no certificate")
	}
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		MaxVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{cert},
		ClientAuth:   tls.RequireAndVerifyClientCert,
		ClientCAs:    pool,
		NextProtos:   []string{"http/1.1"},
		// The instance's CA issues nothing but ECDSA P-256 (ADR 0020), so any
		// other leaf is not its doing. Who may ask what is decided per
		// request, so that a caller who may not is told so.
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) > 0 {
				if k, ok := cs.PeerCertificates[0].PublicKey.(*ecdsa.PublicKey); ok && k.Curve == elliptic.P256() {
					return nil
				}
			}
			return errors.New("gateway: the client certificate's key is not ECDSA P-256 (ADR 0020)")
		},
	}, nil
}
