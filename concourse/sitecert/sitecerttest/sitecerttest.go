// Package sitecerttest makes certificates like a public authority's, for tests.
package sitecerttest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sofmon/farcast/concourse/sitecert"
)

// Authority issues certificates that only this test accepts.
type Authority struct {
	// Roots is what a visitor has to trust.
	Roots *x509.CertPool

	root *x509.Certificate
	key  *ecdsa.PrivateKey
	next int64
}

// New makes an authority.
func New(t testing.TB) *Authority {
	t.Helper()
	key := newKey(t, elliptic.P256())
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "a test authority"},
		NotBefore: now.Add(-24 * 365 * time.Hour), NotAfter: now.Add(24 * 365 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	root, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	a := &Authority{Roots: x509.NewCertPool(), root: root, key: key, next: 2}
	a.Roots.AddCert(root)
	return a
}

// Issue makes the two files for one hostname, good from and until the given
// times. change may alter the certificate before it is signed.
func (a *Authority) Issue(t testing.TB, hostname string, from, until time.Time, change ...func(*x509.Certificate)) (certificate, key []byte) {
	t.Helper()
	private := newKey(t, elliptic.P384())
	template := &x509.Certificate{
		SerialNumber: big.NewInt(a.next), DNSNames: []string{hostname}, NotBefore: from, NotAfter: until,
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	a.next++
	for _, c := range change {
		c(template)
	}
	der, err := x509.CreateCertificate(rand.Reader, template, a.root, private.Public(), a.key)
	if err != nil {
		t.Fatal(err)
	}
	certificate, key, err = sitecert.Encode([][]byte{der, a.root.Raw}, private)
	if err != nil {
		t.Fatal(err)
	}
	return certificate, key
}

// Write puts a certificate that is good today into the folder of a door.
func (a *Authority) Write(t testing.TB, dir, hostname string) {
	t.Helper()
	now := time.Now()
	certificate, key := a.Issue(t, hostname, now.Add(-time.Hour), now.Add(time.Hour))
	Put(t, dir, hostname, certificate, key)
}

// Put writes the two files of a hostname.
func Put(t testing.TB, dir, hostname string, certificate, key []byte) {
	t.Helper()
	names := sitecert.FilesOf(hostname)
	for name, content := range map[string][]byte{names.Certificate: certificate, names.Key: key} {
		if err := os.WriteFile(filepath.Join(dir, name), content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func newKey(t testing.TB, curve elliptic.Curve) *ecdsa.PrivateKey {
	t.Helper()
	key, err := ecdsa.GenerateKey(curve, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return key
}
