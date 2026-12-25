package routes

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"strings"
	"testing"
)

func TestADoorKeyHasOneSpelling(t *testing.T) {
	pair, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s, err := EncodeDoorKey(&pair.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	back, err := ParseDoorKey(s)
	if err != nil || !back.Equal(&pair.PublicKey) {
		t.Fatalf("%s reads back as %v, %v", s, back, err)
	}

	// The keys of the tests come from OpenSSL, so its spelling is the same one.
	for _, s := range []string{keyWeb, keyDocs} {
		key, err := ParseDoorKey(s)
		if err != nil {
			t.Fatal(err)
		}
		if again, err := EncodeDoorKey(key); err != nil || again != s {
			t.Errorf("%s is written again as %s, %v", s, again, err)
		}
	}

	der, err := base64.StdEncoding.DecodeString(keyWeb)
	if err != nil {
		t.Fatal(err)
	}
	off := append([]byte(nil), der...)
	off[len(off)-1] ^= 1
	for name, s := range map[string]string{
		"nothing":                   "",
		"no base64":                 "a key",
		"a line break inside":       keyWeb[:64] + "\n" + keyWeb[64:],
		"a line break at the end":   keyWeb + "\n",
		"no padding":                strings.TrimRight(keyWeb, "="),
		"other last bits":           strings.TrimSuffix(keyWeb, "g==") + "h==",
		"the alphabet of addresses": strings.NewReplacer("+", "-", "/", "_").Replace(keyWeb),
		"PEM":                       "-----BEGIN PUBLIC KEY-----\n" + keyWeb + "\n-----END PUBLIC KEY-----\n",
		"a byte too many":           base64.StdEncoding.EncodeToString(append(append([]byte(nil), der...), 0)),
		"a byte too few":            base64.StdEncoding.EncodeToString(der[:len(der)-1]),
		"a point off the curve":     base64.StdEncoding.EncodeToString(off),
		"the point alone":           base64.StdEncoding.EncodeToString(der[len(der)-65:]),
		"P-384":                     key384,
	} {
		if key, err := ParseDoorKey(s); err == nil || key != nil {
			t.Errorf("%s: read as %v, %v", name, key, err)
		}
	}
}

func TestEncodeDoorKeyRefusesAnotherCurve(t *testing.T) {
	pair, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []*ecdsa.PublicKey{nil, {}, &pair.PublicKey} {
		if s, err := EncodeDoorKey(key); err == nil || s != "" {
			t.Errorf("written as %q, %v", s, err)
		}
	}
}
