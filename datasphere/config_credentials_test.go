package datasphere

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// countingTokens is a token source that counts its calls and renders a
// secret if it is ever formatted, so a Config that formats or calls it shows.
type countingTokens struct {
	calls  *atomic.Int32
	secret string
}

func (c countingTokens) Token(context.Context) (string, time.Time, error) {
	c.calls.Add(1)
	return c.secret, time.Now().Add(time.Hour), nil
}

func (c countingTokens) String() string { return "LEAKED-TOKEN-SOURCE:" + c.secret }

// pointerTokens is a token source behind a pointer, for a typed nil.
type pointerTokens struct{}

func (*pointerTokens) Token(context.Context) (string, time.Time, error) {
	return "t", time.Now().Add(time.Hour), nil
}

// funcTokens is a token source that is a function, for a nil function.
type funcTokens func(context.Context) (string, time.Time, error)

func (f funcTokens) Token(ctx context.Context) (string, time.Time, error) { return f(ctx) }

// ADR 0024 M3b.4, as planck.Config: a Config names exactly one credential. A key and a token
// source both are refused, and so is Ambient beside either: the provider
// would have to pick one, and a Config that names two says the caller did not
// know which it was giving.
func TestConfigRefusesBothCredentials(t *testing.T) {
	src := countingTokens{calls: new(atomic.Int32), secret: "tok"}
	for name, cfg := range map[string]Config{
		"a key and a token source":      {Project: "p", Credentials: []byte(`{"type":"service_account"}`), Tokens: src},
		"Ambient beside a key":          {Project: "p", Credentials: []byte(`{"type":"service_account"}`), Ambient: true},
		"Ambient beside a token source": {Project: "p", Tokens: src, Ambient: true},
		"all three":                     {Project: "p", Credentials: []byte(`{"type":"service_account"}`), Tokens: src, Ambient: true},
	} {
		t.Run(name, func(t *testing.T) {
			err := cfg.Check()
			if !errors.Is(err, ErrConfigCredentials) {
				t.Fatalf("Check() = %v, want ErrConfigCredentials", err)
			}
		})
	}
	if n := src.calls.Load(); n != 0 {
		t.Errorf("Check asked the token source %d times, want 0", n)
	}
}

// ADR 0024 M3b.4: a Config that names no credential is refused unless it sets
// Ambient, so a blank installer key fails closed instead of reaching the
// machine's Application Default Credentials. A key, a token source, or
// Ambient alone each pass.
func TestConfigRefusesNeitherWithoutAmbient(t *testing.T) {
	src := countingTokens{calls: new(atomic.Int32), secret: "tok"}
	var nilPointer *pointerTokens
	var nilFunc funcTokens
	for name, row := range map[string]struct {
		cfg  Config
		want bool // accepted
		says string
	}{
		"nothing":                   {cfg: Config{Project: "p"}, says: "none is given"},
		"an empty key":              {cfg: Config{Project: "p", Credentials: []byte{}}, says: "none is given"},
		"a blank key":               {cfg: Config{Project: "p", Credentials: []byte(" \n\t ")}, says: "blank"},
		"a blank key under Ambient": {cfg: Config{Project: "p", Credentials: []byte("\n"), Ambient: true}, says: "blank"},
		"a nil pointer source":      {cfg: Config{Project: "p", Tokens: nilPointer}, says: "token source is nil"},
		"a nil function source":     {cfg: Config{Project: "p", Tokens: nilFunc}, says: "token source is nil"},
		"a key":                     {cfg: Config{Project: "p", Credentials: []byte(`{"type":"service_account"}`)}, want: true},
		"a token source":            {cfg: Config{Project: "p", Tokens: src}, want: true},
		"a pointer source":          {cfg: Config{Project: "p", Tokens: &pointerTokens{}}, want: true},
		"Ambient alone":             {cfg: Config{Project: "p", Ambient: true}, want: true},
	} {
		t.Run(name, func(t *testing.T) {
			err := row.cfg.Check()
			switch {
			case row.want && err != nil:
				t.Fatalf("Check() = %v, want nil", err)
			case !row.want && !errors.Is(err, ErrConfigCredentials):
				t.Fatalf("Check() = %v, want ErrConfigCredentials", err)
			case !row.want && !strings.Contains(err.Error(), row.says):
				t.Fatalf("Check() = %q, want it to say %q", err, row.says)
			}
		})
	}
	if n := src.calls.Load(); n != 0 {
		t.Errorf("Check asked the token source %d times, want 0", n)
	}
}

// ADR 0024 M3b.4: String redacts both credentials. A key is shown by its
// length; a token source by its presence alone, never formatted and never
// asked for a token, since its own String could render anything.
func TestConfigStringRedactsBothCredentials(t *testing.T) {
	src := countingTokens{calls: new(atomic.Int32), secret: "SECRET-ACCESS-TOKEN"}
	cfg := Config{Project: "proj", Location: "europe-west1", Credentials: []byte("SUPER-SECRET-KEY"), Tokens: src}
	for _, verb := range []string{"%v", "%s", "%+v"} {
		for _, rendered := range []string{fmt.Sprintf(verb, cfg), fmt.Sprintf(verb, &cfg)} {
			for _, secret := range []string{"SUPER-SECRET-KEY", "SECRET-ACCESS-TOKEN", "LEAKED-TOKEN-SOURCE"} {
				if strings.Contains(rendered, secret) {
					t.Errorf("Config %s = %q, leaks %q", verb, rendered, secret)
				}
			}
			for _, want := range []string{"proj", "europe-west1", "<redacted 16 bytes>", "Tokens:<token source>", "Ambient:false"} {
				if !strings.Contains(rendered, want) {
					t.Errorf("Config %s = %q, want it to carry %q", verb, rendered, want)
				}
			}
		}
	}
	if got := (Config{Ambient: true}).String(); !strings.Contains(got, "Credentials:<none> Tokens:<none> Ambient:true") {
		t.Errorf("Config{Ambient: true}.String() = %q, want both credentials <none> and Ambient:true", got)
	}
	if n := src.calls.Load(); n != 0 {
		t.Errorf("String asked the token source %d times, want 0", n)
	}
}
