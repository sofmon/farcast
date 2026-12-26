package sitecert_test

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net"
	"net/url"
	"testing"
	"time"

	"github.com/sofmon/farcast/concourse/sitecert"
	"github.com/sofmon/farcast/concourse/sitecert/sitecerttest"
)

const site = "site.example"

// The names are in the clusters of running instances, and the door and the
// renewer must find the same ones.
func TestTheNamesOfTheFiles(t *testing.T) {
	// printf site.example | shasum -a 256, the first half
	const stem = "3927b6c32d968528930549bba04db07c"
	want := sitecert.Files{Certificate: stem + ".crt", Key: stem + ".key", Note: stem + ".json"}
	if got := sitecert.FilesOf(site); got != want {
		t.Errorf("%+v, want %+v", got, want)
	}
	if sitecert.FilesOf("www."+site) == want {
		t.Error("two hostnames share their files")
	}
}

func TestAPair(t *testing.T) {
	a := sitecerttest.New(t)
	from := time.Now().Truncate(time.Second)
	until := from.Add(time.Hour)
	certificate, key := a.Issue(t, site, from, until)
	pair, err := sitecert.Parse(site, certificate, key)
	if err != nil {
		t.Fatal(err)
	}
	if len(pair.Certificate) != 2 || pair.Leaf.DNSNames[0] != site {
		t.Errorf("%d certificates for %v", len(pair.Certificate), pair.Leaf.DNSNames)
	}
	again, againKey, err := sitecert.Encode(pair.Certificate, pair.PrivateKey.(*ecdsa.PrivateKey))
	if err != nil || !bytes.Equal(again, certificate) || !bytes.Equal(againKey, key) {
		t.Errorf("written again it is something else: %v", err)
	}
	for at, want := range map[time.Time]bool{
		from.Add(-time.Second): false, from: true, until.Add(-time.Second): true, until: false,
	} {
		if sitecert.Good(pair, at) != want {
			t.Errorf("%s from its beginning it is good: %v", at.Sub(from), !want)
		}
	}
	if sitecert.Good(nil, from) {
		t.Error("no certificate is good")
	}
}

func TestAPairThatIsRefused(t *testing.T) {
	a := sitecerttest.New(t)
	from, until := time.Now(), time.Now().Add(time.Hour)
	issue := func(change ...func(*x509.Certificate)) (certificate, key []byte) {
		return a.Issue(t, site, from, until, change...)
	}
	good, goodKey := issue()
	_, otherKey := issue()
	first, _ := pem.Decode(good)
	leaf := pem.EncodeToMemory(first)
	p256, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	small, err := x509.MarshalPKCS8PrivateKey(p256)
	if err != nil {
		t.Fatal(err)
	}
	firstDER, rest := pem.Decode(good)
	second, _ := pem.Decode(rest)
	turned := func(b *pem.Block) []byte { // with one bit of its signature turned
		der := bytes.Clone(b.Bytes)
		der[len(der)-1] ^= 1
		return pem.EncodeToMemory(&pem.Block{Type: b.Type, Bytes: der})
	}
	stranger := sitecerttest.New(t)
	foreign, _ := stranger.Issue(t, site, from, until)
	_, foreignRoot := pem.Decode(foreign)
	named := func(change func(*x509.Certificate)) []byte { c, _ := issue(change); return c }

	for what, c := range map[string]struct {
		certificate, key []byte
		want             error
	}{
		"nothing":               {nil, nil, sitecert.ErrCertificate},
		"no key":                {good, nil, sitecert.ErrKey},
		"text":                  {[]byte("a certificate"), goodKey, sitecert.ErrCertificate},
		"cut off":               {good[:len(good)-9], goodKey, sitecert.ErrCertificate},
		"text in front":         {append([]byte("# mine\n"), good...), goodKey, sitecert.ErrCertificate},
		"the key first":         {append(bytes.Clone(goodKey), good...), goodKey, sitecert.ErrCertificate},
		"rubbish in a frame":    {pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: []byte("x")}), goodKey, sitecert.ErrCertificate},
		"a chain without end":   {bytes.Repeat(leaf, 9), goodKey, sitecert.ErrCertificate},
		"a chain of one":        {leaf, goodKey, sitecert.ErrCertificate},
		"a damaged signature":   {append(turned(firstDER), rest...), goodKey, sitecert.ErrCertificate},
		"a damaged second":      {append(bytes.Clone(leaf), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: second.Bytes[:len(second.Bytes)-1]})...), goodKey, sitecert.ErrCertificate},
		"another's second":      {append(bytes.Clone(leaf), foreignRoot...), goodKey, sitecert.ErrCertificate},
		"another key":           {good, otherKey, sitecert.ErrMismatch},
		"a small key":           {good, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: small}), sitecert.ErrKey},
		"a key and more":        {good, append(bytes.Clone(goodKey), goodKey...), sitecert.ErrKey},
		"text before the key":   {good, append([]byte("# key\n"), goodKey...), sitecert.ErrKey},
		"another hostname":      {named(func(c *x509.Certificate) { c.DNSNames = []string{"other.example"} }), goodKey, sitecert.ErrHostname},
		"a second hostname":     {named(func(c *x509.Certificate) { c.DNSNames = append(c.DNSNames, "other.example") }), goodKey, sitecert.ErrHostname},
		"every name below":      {named(func(c *x509.Certificate) { c.DNSNames = []string{"*.example"} }), goodKey, sitecert.ErrHostname},
		"no hostname":           {named(func(c *x509.Certificate) { c.DNSNames = nil; c.Subject.CommonName = site }), goodKey, sitecert.ErrHostname},
		"an address besides":    {named(func(c *x509.Certificate) { c.IPAddresses = []net.IP{net.IPv4(192, 0, 2, 1)} }), goodKey, sitecert.ErrHostname},
		"an email besides":      {named(func(c *x509.Certificate) { c.EmailAddresses = []string{"me@site.example"} }), goodKey, sitecert.ErrHostname},
		"a web address besides": {named(func(c *x509.Certificate) { c.URIs = []*url.URL{{Scheme: "https", Host: site}} }), goodKey, sitecert.ErrHostname},
	} {
		if pair, err := sitecert.Parse(site, c.certificate, c.key); !errors.Is(err, c.want) || pair != nil {
			t.Errorf("%s: %v, want %v", what, err, c.want)
		}
	}
}
