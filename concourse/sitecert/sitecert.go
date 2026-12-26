// Package sitecert is the content of the Secret that holds a published
// application's certificates. The certificate renewer writes it and the app's
// door reads it, and nothing else does ([ADR 0026] decision 8).
//
// An application has one Secret. It can have several hostnames, and each of
// them has a certificate of its own, with a key of its own. So each hostname
// has its own files, and the names of the files begin with a digest of it:
//
//	<stem>.crt   the certificate, and the ones that lead to the authority's root
//	<stem>.key   its key
//	<stem>.json  the renewer's own note, which the door does not read
//
// The digest is not a secret. It is there because the cloud provider may keep
// the names of these files in its log, and a hostname would then stand in one
// more place that nobody thinks of.
//
// [ADR 0026]: ../../docs/adr/0026-publishing-an-application.md
package sitecert

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"time"
)

// Files are the names of one hostname's files.
type Files struct{ Certificate, Key, Note string }

// FilesOf returns the names for a hostname.
func FilesOf(hostname string) Files {
	sum := sha256.Sum256([]byte(hostname))
	stem := hex.EncodeToString(sum[:16])
	return Files{Certificate: stem + ".crt", Key: stem + ".key", Note: stem + ".json"}
}

const (
	certificateBlock = "CERTIFICATE"
	keyBlock         = "PRIVATE KEY"

	// mostInChain is more than any public authority sends.
	mostInChain = 8
)

// Why a pair is not used. None of them says anything about the key or the
// hostname.
var (
	ErrCertificate = errors.New("the certificate cannot be read")
	ErrHostname    = errors.New("the certificate is not for this hostname alone")
	ErrKey         = errors.New("the key cannot be read, or is not on the curve P-384")
	ErrMismatch    = errors.New("the certificate and the key do not belong together")
)

// Parse reads one hostname's pair. It checks everything but the dates, which
// change while the pair lies there: see [Good].
//
// A certificate for a second hostname is refused. The door would show it to a
// visitor of the first one, and with it a name that has nothing to do with the
// site.
func Parse(hostname string, certificate, key []byte) (*tls.Certificate, error) {
	var chain [][]byte
	for rest := certificate; len(rest) > 0; {
		var block *pem.Block
		before := rest
		block, rest = pem.Decode(rest)
		// pem.Decode skips what it cannot read, a damaged certificate too. So
		// each one is written again and compared.
		if block == nil || block.Type != certificateBlock || len(chain) == mostInChain ||
			!bytes.Equal(pem.EncodeToMemory(block), before[:len(before)-len(rest)]) {
			return nil, ErrCertificate
		}
		chain = append(chain, block.Bytes)
	}
	// Browsers know the authority's root and not what stands between it and the
	// site's certificate. So one alone is a chain that was cut off.
	if len(chain) < 2 {
		return nil, ErrCertificate
	}
	leaf, err := x509.ParseCertificate(chain[0])
	if err != nil {
		return nil, ErrCertificate
	}
	for i, der := range chain[1:] {
		// Whether the later ones stand in the right order is not looked at.
		// Browsers find their way through them.
		next, err := x509.ParseCertificate(der)
		if err != nil || i == 0 && leaf.CheckSignatureFrom(next) != nil {
			return nil, ErrCertificate
		}
	}
	if len(leaf.DNSNames) != 1 || leaf.DNSNames[0] != hostname ||
		len(leaf.IPAddresses)+len(leaf.EmailAddresses)+len(leaf.URIs) != 0 {
		return nil, ErrHostname
	}

	block, _ := pem.Decode(key)
	if block == nil || block.Type != keyBlock || !bytes.Equal(pem.EncodeToMemory(block), key) {
		return nil, ErrKey
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, ErrKey
	}
	private, ok := parsed.(*ecdsa.PrivateKey)
	if !ok || private.Curve != elliptic.P384() {
		return nil, ErrKey
	}
	if !private.PublicKey.Equal(leaf.PublicKey) {
		return nil, ErrMismatch
	}
	return &tls.Certificate{Certificate: chain, PrivateKey: private, Leaf: leaf}, nil
}

// Good reports whether the dates of a pair allow its use at this moment.
func Good(pair *tls.Certificate, now time.Time) bool {
	return pair != nil && !now.Before(pair.Leaf.NotBefore) && now.Before(pair.Leaf.NotAfter)
}

// Encode writes a pair the way Parse reads it. chain is in DER, the site's own
// certificate first, as the authority sends it.
func Encode(chain [][]byte, key *ecdsa.PrivateKey) (certificate, private []byte, err error) {
	for _, der := range chain {
		certificate = append(certificate, pem.EncodeToMemory(&pem.Block{Type: certificateBlock, Bytes: der})...)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, nil, ErrKey
	}
	return certificate, pem.EncodeToMemory(&pem.Block{Type: keyBlock, Bytes: der}), nil
}
