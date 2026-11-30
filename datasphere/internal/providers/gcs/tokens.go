package gcs

import (
	"context"
	"errors"
	"fmt"

	"cloud.google.com/go/auth"

	"github.com/sofmon/farcast/datasphere"
)

// tokenProvider adapts a neutral datasphere.TokenSource to the vendored
// auth.TokenProvider, which the storage client's HTTP transport calls (ADR
// 0024, D6's wiring); planck's gke adapter has its twin.
//
// It refuses what the source should never return. The transport caches the
// token in place (httptransport wraps the provider in auth's cache), and that
// cache holds a token with a zero expiry as fresh for ever and asks again for
// one with an empty value on every request. So a zero expiry or an empty value
// is an error here, and nothing is sent with it.
type tokenProvider struct{ src datasphere.TokenSource }

var _ auth.TokenProvider = tokenProvider{}

// errTokenSource is a token the source returned that cannot be used.
var errTokenSource = errors.New("gcs: the token source")

func (t tokenProvider) Token(ctx context.Context) (*auth.Token, error) {
	value, expiry, err := t.src.Token(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errTokenSource, err)
	}
	if value == "" {
		return nil, fmt.Errorf("%w returned an empty token", errTokenSource)
	}
	if expiry.IsZero() {
		return nil, fmt.Errorf("%w returned a token with no expiry", errTokenSource)
	}
	// Round(0) drops a monotonic reading, so the cache compares wall clocks.
	return &auth.Token{Value: value, Type: "Bearer", Expiry: expiry.Round(0)}, nil
}

// tokenCredentials wraps src as the vendored Credentials. It sets no project,
// quota project or universe domain, so the universe is Google's default. The
// library still takes a quota project from GOOGLE_CLOUD_QUOTA_PROJECT, which
// an empty provider cannot override, and the cluster client's gRPC path sends
// it as an x-goog-user-project header; farcast's hardenEnvironment unsets it.
// It sends nothing until a client asks for a token.
func tokenCredentials(src datasphere.TokenSource) *auth.Credentials {
	return auth.NewCredentials(&auth.CredentialsOptions{TokenProvider: tokenProvider{src: src}})
}
