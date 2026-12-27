package lease

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"math/big"
	"time"
)

// Certificate is one certificate that a side of the lease shows, and the only
// one that the other side accepts from it.
type Certificate struct {
	der []byte
	key *ecdsa.PublicKey
}

// KeyPair is a side's own certificate with its private key.
type KeyPair struct {
	certificate Certificate
	private     *ecdsa.PrivateKey
}

// String keeps the key out of a line that prints a KeyPair.
func (KeyPair) String() string { return "a lease key" }

// GoString does the same for %#v.
func (KeyPair) GoString() string { return "a lease key" }

// Certificate is the public half, for the other side.
func (k KeyPair) Certificate() Certificate { return k.certificate }

// tls is the pair as crypto/tls takes it.
func (k KeyPair) tls() tls.Certificate {
	return tls.Certificate{Certificate: [][]byte{k.certificate.der}, PrivateKey: k.private}
}

// NewKeyPair makes a self-signed ECDSA P-256 pair, in PEM, for one side of the
// lease. The key is made on the machine that calls it, and only the side it is
// for may ever get it.
//
// name is for a person who looks at the certificate. Nothing compares it, and
// neither do the dates, so they are the same in every certificate: a real one
// would only tell when the site was first published. It names no host, so
// nothing that checks names or authorities can accept it by accident.
func NewKeyPair(name string) (certPEM, keyPEM []byte, err error) {
	if name == "" {
		return nil, nil, errors.New("lease: a key pair needs a name, such as technocore")
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, errors.New("lease: this machine could not make a key")
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return nil, nil, errors.New("lease: this machine could not make a serial number")
	}
	template := &x509.Certificate{
		SerialNumber:          serial.Add(serial, big.NewInt(1)), // zero is not allowed
		Subject:               pkix.Name{CommonName: name},
		NotBefore:             time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		NotAfter:              time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC), // RFC 5280's "no end date"
		KeyUsage:              x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		return nil, nil, errors.New("lease: this machine could not make a certificate")
	}
	private, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, nil, errors.New("lease: this machine could not write the key")
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private}), nil
}

var (
	errBadCertificate = errors.New("lease: the certificate is not one FarCast made for the lease. `farcast redeploy` makes new ones for all parts")
	errBadKey         = errors.New("lease: the private key is not one FarCast made for the lease. `farcast redeploy` makes new ones for all parts")
	errKeyMismatch    = errors.New("lease: the private key and the certificate do not belong together. `farcast redeploy` makes new ones for all parts")
	errSameKey        = errors.New("lease: this side's key and the other side's certificate are the same pair, so neither could tell the other from itself. `farcast redeploy` makes new ones for all parts")
)

// ParseCertificate reads a certificate that NewKeyPair wrote. The file must
// hold that one certificate and nothing else: with two in it, a reader would
// have to guess which one counts.
func ParseCertificate(certPEM []byte) (Certificate, error) {
	der, ok := onlyBlock(certPEM, "CERTIFICATE")
	if !ok {
		return Certificate{}, errBadCertificate
	}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		return Certificate{}, errBadCertificate
	}
	key, ok := parsed.PublicKey.(*ecdsa.PublicKey)
	if !ok || key.Curve != elliptic.P256() {
		return Certificate{}, errBadCertificate
	}
	return Certificate{der: der, key: key}, nil
}

// ParseKeyPair reads the pair that NewKeyPair wrote. Its errors say nothing
// about the key.
func ParseKeyPair(certPEM, keyPEM []byte) (KeyPair, error) {
	certificate, err := ParseCertificate(certPEM)
	if err != nil {
		return KeyPair{}, err
	}
	der, ok := onlyBlock(keyPEM, "PRIVATE KEY")
	if !ok {
		return KeyPair{}, errBadKey
	}
	parsed, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		return KeyPair{}, errBadKey
	}
	private, ok := parsed.(*ecdsa.PrivateKey)
	if !ok || private.Curve != elliptic.P256() {
		return KeyPair{}, errBadKey
	}
	if !private.PublicKey.Equal(certificate.key) {
		return KeyPair{}, errKeyMismatch
	}
	return KeyPair{certificate: certificate, private: private}, nil
}

// Fingerprint names a set of the lease's three certificates, so that `farcast
// redeploy` can see that TechnoCore works with the set that it wrote. No private
// key is in it, so it may be shown.
func Fingerprint(technocore, entrance, meter Certificate) string {
	h := sha256.New()
	for _, c := range []Certificate{technocore, entrance, meter} {
		// With the length before each, no two sets are the same bytes.
		h.Write(binary.BigEndian.AppendUint32(nil, uint32(len(c.der))))
		h.Write(c.der)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// onlyBlock returns the one PEM block of that type in text, and false when
// there is anything beside it.
//
// pem.Decode skips whatever stands before the block and says nothing about it,
// a damaged certificate too. So the block is written again and compared, as
// decode does with a message. That leaves one form, the one NewKeyPair writes.
func onlyBlock(text []byte, kind string) ([]byte, bool) {
	block, _ := pem.Decode(text)
	if block == nil || block.Type != kind || len(block.Headers) != 0 || !bytes.Equal(pem.EncodeToMemory(block), text) {
		return nil, false
	}
	return block.Bytes, true
}
