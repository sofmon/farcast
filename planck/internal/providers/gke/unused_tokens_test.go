package gke

import (
	"context"
	"errors"
	"time"
)

// unusedTokens is the credential of a provider whose client a test replaces
// with a fake: the config must name one (Config.Check), and the fake never
// asks it for a token. If it is asked, the test sees an error.
type unusedTokens struct{}

func (unusedTokens) Token(context.Context) (string, time.Time, error) {
	return "", time.Time{}, errors.New("unusedTokens was asked for a token")
}
