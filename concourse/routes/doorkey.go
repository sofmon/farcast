package routes

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
)

// EncodeDoorKey is the spelling of a door's public key in the record: the
// standard base64, with padding and on one line, of its SubjectPublicKeyInfo in
// DER. That is what stands between the lines of a PEM file.
//
// farcast makes the pair at an application's first `publish add`. From then on
// the entrance, and later the hall, accept this exact key and no other
// (ADR 0026 decisions 14 and 15).
func EncodeDoorKey(key *ecdsa.PublicKey) (string, error) {
	if key == nil || key.Curve != elliptic.P256() {
		return "", errors.New("the key of the app's door is not an ECDSA key on the curve P-256")
	}
	der, err := x509.MarshalPKIXPublicKey(key)
	if err != nil {
		return "", fmt.Errorf("the key of the app's door cannot be written: %w", err)
	}
	return base64.StdEncoding.EncodeToString(der), nil
}

// ParseDoorKey reads what [EncodeDoorKey] writes, and nothing else. Base64 and
// DER have more than one spelling of the same key, and two keys are compared by
// their bytes.
func ParseDoorKey(s string) (*ecdsa.PublicKey, error) {
	if s == "" {
		return nil, errors.New("the public key of its door is missing")
	}
	bad := errors.New("the public key of its door is not one that farcast wrote")
	der, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return nil, bad
	}
	parsed, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return nil, bad
	}
	key, ok := parsed.(*ecdsa.PublicKey)
	if !ok || key.Curve != elliptic.P256() {
		return nil, errors.New("the public key of its door is not an ECDSA key on the curve P-256")
	}
	if again, err := EncodeDoorKey(key); err != nil || again != s {
		return nil, bad
	}
	return key, nil
}
