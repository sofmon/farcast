package planck

import (
	"context"
	"errors"
	"fmt"
)

// ErrCertificateAccountRefused reports that the cloud refused this credential a
// one-time secret, with a 401 or a 403: the role is missing or not in effect
// yet, or the service is not turned on in the project. A role that was given a
// moment ago needs some minutes, so a caller may ask again.
var ErrCertificateAccountRefused = errors.New("planck: the cloud refused this credential a one-time secret for its certificate authority")

// CertificateAccountSecret is what a cloud's own public certificate authority
// wants to see when an account is opened there (RFC 8555, section 7.3.4,
// "external account binding"). It opens one account and is worth nothing after
// that. Until then whoever holds it can open an account in the operator's name.
//
// It is used in the next call, and never stored or printed ([ADR 0026]
// decision 8).
//
// [ADR 0026]: ../docs/adr/0026-publishing-an-application.md
type CertificateAccountSecret struct {
	// Name is the secret's own name at the authority. It is not secret.
	Name string

	// key gives the secret. It is a function because fmt never calls the methods
	// below for a value in an unexported field of somebody else's struct. It
	// prints what the value holds then, and nothing can look into a function.
	key func() []byte
}

// NewSecretOf is that secret with its key, as bytes and not in any encoding.
func NewSecretOf(name string, key []byte) CertificateAccountSecret {
	return CertificateAccountSecret{Name: name, key: func() []byte { return key }}
}

// Key is the secret itself, or nil where there is none.
func (s CertificateAccountSecret) Key() []byte {
	if s.key == nil {
		return nil
	}
	return s.key()
}

// String hides the key, so that no log and no error can carry it.
func (s CertificateAccountSecret) String() string {
	return fmt.Sprintf("CertificateAccountSecret{Name:%s Key:<redacted %d bytes>}", s.Name, len(s.Key()))
}

// GoString hides it from %#v too.
func (s CertificateAccountSecret) GoString() string { return s.String() }

// Format hides it from every other verb: %x would print the bytes.
func (s CertificateAccountSecret) Format(f fmt.State, _ rune) { _, _ = f.Write([]byte(s.String())) }

// MarshalJSON refuses: nothing may write this value anywhere.
func (s CertificateAccountSecret) MarshalJSON() ([]byte, error) {
	return nil, errors.New("planck: a one-time secret is never written")
}

// CertificateAccounts is an optional capability: the cloud has a public
// certificate authority of its own, and gives the one-time secret for an
// account there. Callers type-assert it on a Provider, as they assert
// RegistryProvider. On a provider without it, an instance needs an authority
// that asks for no such secret.
type CertificateAccounts interface {
	// NewCertificateAccountSecret makes one. Every call makes another, so a
	// caller whose answer was lost asks again and wastes the first. staging is
	// the authority's test side, whose secrets do not work on the real one.
	//
	// It writes to the operator's project, so it runs as the instance's writer
	// and after the operator's consent. A 401 or a 403 wraps
	// ErrCertificateAccountRefused.
	NewCertificateAccountSecret(ctx context.Context, staging bool) (CertificateAccountSecret, error)
}
