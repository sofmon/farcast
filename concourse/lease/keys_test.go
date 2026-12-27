package lease

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"math/big"
	"strings"
	"testing"
	"time"
)

func pemPair(t testing.TB, name string) (certPEM, keyPEM []byte) {
	t.Helper()
	certPEM, keyPEM, err := NewKeyPair(name)
	if err != nil {
		t.Fatal(err)
	}
	return certPEM, keyPEM
}

func newPair(t testing.TB, name string) KeyPair {
	t.Helper()
	pair, err := ParseKeyPair(pemPair(t, name))
	if err != nil {
		t.Fatal(err)
	}
	return pair
}

func TestNewKeyPair(t *testing.T) {
	certPEM, keyPEM := pemPair(t, "technocore")
	block, _ := pem.Decode(certPEM)
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if key, ok := cert.PublicKey.(*ecdsa.PublicKey); !ok || key.Curve != elliptic.P256() {
		t.Errorf("the key is a %T", cert.PublicKey)
	}
	if cert.Subject.String() != "CN=technocore" || cert.IsCA || cert.KeyUsage != x509.KeyUsageDigitalSignature {
		t.Errorf("subject %s, authority %v, usage %v", cert.Subject, cert.IsCA, cert.KeyUsage)
	}
	if len(cert.DNSNames)+len(cert.IPAddresses)+len(cert.URIs)+len(cert.EmailAddresses) != 0 {
		t.Error("the certificate names an address")
	}
	if cert.NotAfter.Year() != 9999 || !cert.NotBefore.Equal(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("valid from %s to %s", cert.NotBefore, cert.NotAfter)
	}
	again, _ := pemPair(t, "technocore")
	if bytes.Equal(again, certPEM) {
		t.Error("two pairs with one name are the same")
	}
	if _, _, err := NewKeyPair(""); err == nil {
		t.Error("a pair without a name")
	}
	pair, err := ParseKeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := pair.private.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"%v", "%+v", "%#v", "%s", "%x", "%d"} {
		out := fmt.Sprintf(format, pair)
		if strings.Contains(out, fmt.Sprintf("%x", secret)) || strings.Contains(out, new(big.Int).SetBytes(secret).String()) {
			t.Errorf("%s prints the private key", format)
		}
	}
}

func TestParseRefusesWhatFarCastDoesNotWrite(t *testing.T) {
	certPEM, keyPEM := pemPair(t, "technocore")
	otherCert, otherKey := pemPair(t, "technocore")
	join := func(parts ...[]byte) []byte { return bytes.Join(parts, nil) }

	for name, c := range map[string]struct{ cert, key []byte }{
		"nothing":                 {nil, nil},
		"no key":                  {certPEM, nil},
		"another pair's key":      {certPEM, otherKey},
		"two certificates":        {join(certPEM, otherCert), keyPEM},
		"text after it":           {join(certPEM, []byte("x")), keyPEM},
		"text before it":          {join([]byte("x\n"), certPEM), keyPEM},
		"a damaged one before it": {join(certPEM[:len(certPEM)/2], []byte("\n"), certPEM), keyPEM},
		"other line ends":         {bytes.ReplaceAll(certPEM, []byte("\n"), []byte("\r\n")), keyPEM},
		"text before the key":     {certPEM, join([]byte("x\n"), keyPEM)},
		"the key in the first":    {join(certPEM, keyPEM), keyPEM},
		"changed places":          {keyPEM, certPEM},
		"two keys":                {certPEM, join(keyPEM, otherKey)},
		"a certificate cut short": {certPEM[:len(certPEM)/2], keyPEM},
		"a broken certificate":    {pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: []byte("x")}), keyPEM},
		"a broken key":            {certPEM, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte("x")})},
		"another curve":           otherAlgorithm(t, mustP384(t)),
		"another kind of key":     otherAlgorithm(t, mustEd25519(t)),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseKeyPair(c.cert, c.key); err == nil {
				t.Error("accepted")
			}
		})
	}
	// TechnoCore reads the other sides' certificates alone, without a key.
	if _, err := ParseCertificate(certPEM); err != nil {
		t.Error(err)
	}
	for _, key := range []any{mustP384(t), mustEd25519(t)} {
		if _, err := ParseCertificate(otherAlgorithm(t, key).cert); err == nil {
			t.Errorf("a certificate for a %T was accepted", key)
		}
	}
}

func TestBothSidesMustDiffer(t *testing.T) {
	technocore, entrance := newPair(t, "technocore"), newPair(t, "concourse-entrance")
	if _, err := tlsConfig(technocore, entrance.Certificate()); err != nil {
		t.Error(err)
	}
	if _, err := tlsConfig(technocore, technocore.Certificate()); err == nil {
		t.Error("one pair for both sides was accepted")
	}
	if _, err := tlsConfig(KeyPair{}, entrance.Certificate()); err == nil {
		t.Error("no key was accepted")
	}
	if _, err := tlsConfig(technocore, Certificate{}); err == nil {
		t.Error("no certificate for the other side was accepted")
	}
}

func mustP384(t *testing.T) any {
	key, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func mustEd25519(t *testing.T) any {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func otherAlgorithm(t *testing.T, key any) struct{ cert, key []byte } {
	t.Helper()
	var public any
	switch k := key.(type) {
	case *ecdsa.PrivateKey:
		public = k.Public()
	case ed25519.PrivateKey:
		public = k.Public()
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, template, template, public, key)
	if err != nil {
		t.Fatal(err)
	}
	private, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return struct{ cert, key []byte }{
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private}),
	}
}

// Both sides of `farcast redeploy` work the fingerprint out for themselves, so
// it may never change for a set of keys.
func TestTheFingerprintOfASet(t *testing.T) {
	a, b, c := Certificate{der: []byte("ab")}, Certificate{der: []byte("c")}, Certificate{der: []byte("d")}
	const want = "febb2fc5e2b7f08feafc5d7b28689b27b3e76f20bc5503e74190d0964365d93d"
	if got := Fingerprint(a, b, c); got != want {
		t.Errorf("%s", got)
	}
	all := map[string]string{}
	for name, set := range map[string][3]Certificate{
		"as it is": {a, b, c}, "two changed places": {a, c, b}, "another beginning": {b, a, c},
		"cut elsewhere": {{der: []byte("a")}, {der: []byte("bc")}, c},
	} {
		sum := Fingerprint(set[0], set[1], set[2])
		if other, there := all[sum]; there {
			t.Errorf("%q and %q have one fingerprint", name, other)
		}
		all[sum] = name
	}
}
