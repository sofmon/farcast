// Package dnsrecords looks for the two standing DNS records that a published
// hostname needs, and says whether they are right ([ADR 0026] decision 8):
//
//   - `CAA`, which allows one certificate authority alone, and one account
//     there alone, to make certificates for the name;
//   - `TXT` at _validation-persist, with which the authority knows that the
//     holder of that account may have one.
//
// The visitors' entrance, the certificate renewer and farcast all use this
// package, so no two of them can judge one record differently. The entrance
// opens a hostname only while `CAA` is right, because that record is what stops
// a program that receives the site's traffic from getting a certificate of its
// own.
//
// # What it cannot tell
//
// The answers are not signed. Whoever controls the DNS server that is asked
// controls what is seen here. The authority looks for itself, and that is what
// counts in the end.
//
// It imports neither TLS nor HTTP nor certificates, because the entrance must
// not have them.
//
// [ADR 0026]: ../../docs/adr/0026-publishing-an-application.md
package dnsrecords

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Method is how the authority checks the `TXT` record.
const Method = "dns-persist-01"

// State is what a look at the records of one kind says.
type State string

// The states. Only Right lets anything happen.
const (
	Right State = "right"

	// Missing: there is no such record, and DNS said so.
	Missing State = "missing"

	// OtherAuthority: another authority may make certificates too.
	OtherAuthority State = "other_authority"

	// OtherAccount: the record names another account at our authority, or none,
	// and then every account is allowed.
	OtherAccount State = "other_account"

	// Wildcard: the record covers all names below this one. Whoever steals the
	// account's key could use it for each of them.
	Wildcard State = "wildcard"

	// Expired: the record has an end, and it has passed.
	Expired State = "expired"

	// Unreadable: the record is damaged, or has a condition that this version
	// does not know.
	Unreadable State = "unreadable"
)

// CAA is one `CAA` record (RFC 8659).
type CAA struct {
	Critical bool
	Tag      string
	Value    string
}

// TXTName is where the standing record of a hostname is.
func TXTName(hostname string) string { return "_validation-persist." + hostname }

// Value is the text of the standing `TXT` record, and of the `issue` property
// of the `CAA` record.
func Value(issuer, account string) string { return issuer + "; accounturi=" + account }

// CheckCAA judges the `CAA` records that count for a hostname, as
// [Resolver.CAA] found them. All of them together must allow this account at
// this authority and nobody else.
func CheckCAA(records []CAA, issuer, account string) State {
	found := map[State]bool{}
	for _, r := range records {
		switch tag := strings.ToLower(r.Tag); tag {
		case "issue", "issuewild":
			v, ok := parse(r.Value)
			switch {
			case !ok:
				found[Unreadable] = true
			case v.issuer == "":
				// "Nobody": it allows nothing.
			case !strings.EqualFold(v.issuer, issuer):
				found[OtherAuthority] = true
			case v.parameters["accounturi"] != account:
				found[OtherAccount] = true
			case !v.allows(Method):
				found[Unreadable] = true
			default:
				// A record for names below this one alone does not allow a
				// certificate for this one.
				found[Right] = found[Right] || tag == "issue"
			}
		default:
			// An authority that meets a critical property it does not know
			// makes no certificate.
			if r.Critical && tag != "iodef" {
				found[Unreadable] = true
			}
		}
	}
	return first(found, Unreadable, OtherAuthority, OtherAccount, Right)
}

// CheckTXT judges the texts at [TXTName]. One right record is enough: other
// authorities can have theirs beside it.
//
// alsoWildcard says that our account has a second one that covers all names
// below. Nothing needs it, and the operator should take it away.
func CheckTXT(texts []string, issuer, account string, now time.Time) (state State, alsoWildcard bool) {
	found := map[State]bool{}
	for _, text := range texts {
		v, ok := parse(text)
		if !strings.EqualFold(v.issuer, issuer) {
			continue
		}
		until, limited := v.parameters["persistuntil"]
		end, err := strconv.ParseInt(until, 10, 64)
		switch {
		case !ok || limited && err != nil:
			found[Unreadable] = true
		case v.parameters["accounturi"] != account:
			found[OtherAccount] = true
		case strings.EqualFold(v.parameters["policy"], "wildcard"):
			found[Wildcard] = true
		case limited && end <= now.Unix():
			found[Expired] = true
		default:
			found[Right] = true
		}
	}
	return first(found, Right, Wildcard, Expired, OtherAccount, Unreadable), found[Right] && found[Wildcard]
}

// first is the first of the states that was found, or Missing.
func first(found map[State]bool, order ...State) State {
	for _, s := range order {
		if found[s] {
			return s
		}
	}
	return Missing
}

// value is an authority's name and the parameters behind it, in the form that
// both records share: name; tag=value; tag=value (RFC 8659, section 4.2). The
// tags are in lower case, and the values as they are written.
type value struct {
	issuer     string
	parameters map[string]string
}

// parse returns ok false for a text that is not of that form. The name is there
// even then, if there is one, so that a damaged record of our own authority can
// be told from a foreign one.
func parse(s string) (v value, ok bool) {
	parts := strings.Split(s, ";")
	v = value{issuer: trim(parts[0]), parameters: map[string]string{}}
	if strings.ContainsAny(v.issuer, " \t=") {
		return value{}, false
	}
	for i, p := range parts[1:] {
		if trim(p) == "" && i == len(parts)-2 {
			break // a semicolon at the end
		}
		tag, text, found := strings.Cut(p, "=")
		tag, text = strings.ToLower(trim(tag)), trim(text)
		// Twice is not clear, and two readers can choose differently.
		if _, twice := v.parameters[tag]; !found || tag == "" || twice || strings.ContainsFunc(text, notVisible) {
			return v, false
		}
		v.parameters[tag] = text
	}
	return v, true
}

func trim(s string) string { return strings.Trim(s, " \t") }

func notVisible(r rune) bool { return r <= ' ' || r > '~' }

// allows reports whether the record lets the authority use this method. Without
// a list it may use every one (RFC 8657).
func (v value) allows(method string) bool {
	list, limited := v.parameters["validationmethods"]
	return !limited || slices.Contains(strings.Split(list, ","), method)
}

// States are all states, for a program that writes one down and reads it back.
func States() []State {
	return slices.Sorted(maps.Keys(map[State]bool{
		Right: true, Missing: true, OtherAuthority: true, OtherAccount: true, Wildcard: true, Expired: true, Unreadable: true,
	}))
}
