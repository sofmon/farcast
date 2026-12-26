package gke

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/sofmon/farcast/planck"
)

// This file is planck.CertificateAccounts on Google's Public CA: one POST, with
// the same client and credential as the registry's calls. The role that allows
// it is roles/publicca.externalAccountKeyCreator, and nothing farcast calls
// gives that role: a project's Owner does, with a block that farcast prints.
//
// No page of Google's shows a service account that does this. The free test at
// Google has to confirm it (ADR 0026, Phases, P3).

const (
	publicCABase        = "https://publicca.googleapis.com/v1/"
	publicCAStagingBase = "https://preprod-publicca.googleapis.com/v1/"
)

var _ planck.CertificateAccounts = (*provider)(nil)

// NewCertificateAccountSecret asks Google for one (planck.CertificateAccounts).
func (p *provider) NewCertificateAccountSecret(ctx context.Context, staging bool) (planck.CertificateAccountSecret, error) {
	api, err := p.registryClient()
	if err != nil {
		return planck.CertificateAccountSecret{}, err
	}
	s, err := api.certificateAccountSecret(ctx, staging)
	switch {
	case isHTTPStatus(err, http.StatusUnauthorized), isHTTPStatus(err, http.StatusForbidden):
		return planck.CertificateAccountSecret{}, fmt.Errorf("gke: %w: %w", planck.ErrCertificateAccountRefused, err)
	case err != nil:
		return planck.CertificateAccountSecret{}, fmt.Errorf("gke: get a one-time secret for Google's certificate authority: %w", err)
	}
	return s, nil
}

// externalAccountKey is Google's answer.
type externalAccountKey struct {
	KeyID     string `json:"keyId"`
	B64MacKey string `json:"b64MacKey"`
}

// keyIDShape is what may be the secret's name. It goes into a signed request to
// the authority. Google does not say what it looks like [inf].
var keyIDShape = regexp.MustCompile(`^[A-Za-z0-9_-]{1,200}$`)

func (c *gkeRegistryClient) certificateAccountSecret(ctx context.Context, staging bool) (planck.CertificateAccountSecret, error) {
	base := c.caBase
	if staging {
		base = c.caStagingBase
	}
	// "global" is the only place there is.
	target := base + "projects/" + url.PathEscape(c.project) + "/locations/global/externalAccountKeys"
	var got externalAccountKey
	if err := c.do(ctx, http.MethodPost, target, struct{}{}, &got); err != nil {
		return planck.CertificateAccountSecret{}, err
	}
	key, ok := macKey(got.B64MacKey)
	if !ok || !keyIDShape.MatchString(got.KeyID) {
		// The answer is not repeated: a secret is in it.
		return planck.CertificateAccountSecret{}, errors.New("the answer holds no usable secret")
	}
	return planck.NewSecretOf(got.KeyID, key), nil
}

// shortestKey is far below the 32 bytes that such a key has [inf].
const shortestKey = 16

// macKey takes the key out of its one or two wrappings. The field's type is
// "bytes", which JSON carries as base64, and its description says that these
// bytes are base64url text themselves. Google's pages do not say which of the
// two a reader of the JSON meets, and `gcloud` unwraps one for its user. So
// both are taken: a key whose bytes are all letters of base64url does not
// happen by chance.
func macKey(s string) ([]byte, bool) {
	outer, ok := unwrap(s)
	if !ok {
		return nil, false
	}
	if inner, ok := unwrap(string(outer)); ok && len(inner) >= shortestKey {
		return inner, true
	}
	return outer, len(outer) >= shortestKey
}

// unwrap decodes base64 in either alphabet, with its padding or without.
func unwrap(s string) ([]byte, bool) {
	s = strings.NewReplacer("-", "+", "_", "/").Replace(strings.TrimRight(s, "="))
	if s == "" || strings.ContainsAny(s, "\r\n") { // the decoder would skip these
		return nil, false
	}
	b, err := base64.RawStdEncoding.DecodeString(s)
	return b, err == nil
}
