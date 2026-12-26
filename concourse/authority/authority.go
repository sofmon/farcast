// Package authority is the closed list of certificate authorities that a
// FarCast instance may get a published site's certificate from ([ADR 0026]
// decision 7).
//
// Version 1 has Google's public authority alone, and its test side, whose
// certificates no browser accepts. Another authority is a new line here, after
// it was tried, and never a value that somebody types.
//
// Which one an instance uses is not written down anywhere on its own. The
// account that the instance has there says it, because an account's address
// names the host it lives on. So the two cannot disagree.
//
// [ADR 0026]: ../../docs/adr/0026-publishing-an-application.md
package authority

import (
	"fmt"
	"net/url"
	"strings"
)

// Authority is one of them.
type Authority struct {
	// Name is how farcast's commands call it.
	Name string

	// Directory is where the ACME protocol (RFC 8555) begins.
	Directory string

	// Host is the one host that the certificate renewer talks to, and the one
	// that FatLine lets it reach.
	Host string

	// Issuer is the authority's name in the two DNS records, `CAA` and the
	// standing `TXT` record.
	Issuer string

	// Browsers says whether browsers accept its certificates.
	Browsers bool
}

// Names of the authorities.
const (
	Google        = "google"
	GoogleStaging = "google-staging"
)

// all is read from Google's documentation of its public authority. That the
// test side uses the same Issuer is not written there. The free test at Google
// has to confirm it (ADR 0026, Phases, P3).
var all = []Authority{
	{
		Name:      Google,
		Directory: "https://dv.acme-v02.api.pki.goog/directory",
		Host:      "dv.acme-v02.api.pki.goog",
		Issuer:    "pki.goog",
		Browsers:  true,
	},
	{
		Name:      GoogleStaging,
		Directory: "https://dv.acme-v02.test-api.pki.goog/directory",
		Host:      "dv.acme-v02.test-api.pki.goog",
		Issuer:    "pki.goog",
	},
}

// Names are the values that ByName takes, the usual one first.
func Names() []string {
	out := make([]string, len(all))
	for i, a := range all {
		out[i] = a.Name
	}
	return out
}

// ByName is the authority with that name.
func ByName(name string) (Authority, error) {
	for _, a := range all {
		if a.Name == name {
			return a, nil
		}
	}
	return Authority{}, fmt.Errorf("%q is not a certificate authority that this farcast knows. It knows %s",
		name, strings.Join(Names(), " and "))
}

// longest is far above what the address of an account has.
const longest = 200

// ByAccount is the authority where an account lives. account is the address the
// authority gave it, and the error does not repeat it.
//
// The address goes into the DNS records that a human copies. So nothing may be
// in it that means something there, or in a terminal.
func ByAccount(account string) (Authority, error) {
	u, err := url.Parse(account)
	plain := len(account) <= longest && !strings.ContainsFunc(account, func(r rune) bool {
		return r <= ' ' || r > '~' || strings.ContainsRune("\"'`;,\\#?", r)
	})
	if err == nil && plain && u.Scheme == "https" && u.User == nil && strings.Trim(u.Path, "/") != "" {
		for _, a := range all {
			// Host and not Hostname: with a port it is another address, and
			// FatLine lets nobody reach it.
			if u.Host == a.Host {
				return a, nil
			}
		}
	}
	return Authority{}, fmt.Errorf("the account is not at a certificate authority that this version knows. It knows %s",
		strings.Join(Names(), " and "))
}
