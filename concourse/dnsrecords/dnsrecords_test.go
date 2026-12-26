package dnsrecords

import (
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	issuer  = "pki.goog"
	account = "https://dv.acme-v02.api.pki.goog/account/AbC-1"
	ours    = issuer + "; accounturi=" + account
)

func TestWhatPublishPrintsIsRight(t *testing.T) {
	if Value(issuer, account) != ours || TXTName("site.example") != "_validation-persist.site.example" {
		t.Errorf("%q at %q", Value(issuer, account), TXTName("site.example"))
	}
	if s := CheckCAA([]CAA{{Tag: "issue", Value: Value(issuer, account)}}, issuer, account); s != Right {
		t.Errorf("the CAA record that is printed is %s", s)
	}
	if s, more := CheckTXT([]string{Value(issuer, account)}, issuer, account, time.Now()); s != Right || more {
		t.Errorf("the TXT record that is printed is %s, %v", s, more)
	}
}

func TestCheckCAA(t *testing.T) {
	issue := func(values ...string) (out []CAA) {
		for _, v := range values {
			out = append(out, CAA{Tag: "issue", Value: v})
		}
		return out
	}
	for what, c := range map[string]struct {
		records []CAA
		want    State
	}{
		"none":              {nil, Missing},
		"ours":              {issue(ours), Right},
		"ours twice":        {issue(ours, ours), Right},
		"capital letters":   {[]CAA{{Tag: "ISSUE", Value: "PKI.goog; AccountURI=" + account}}, Right},
		"no spaces":         {issue("pki.goog;accounturi=" + account), Right},
		"many spaces":       {issue(" pki.goog \t; accounturi =\t" + account + " "), Right},
		"a semicolon after": {issue(ours + ";"), Right},
		"with the method":   {issue(ours + "; validationmethods=dns-persist-01"), Right},
		"with two methods":  {issue(ours + "; validationmethods=http-01,dns-persist-01"), Right},
		"with more":         {issue(ours + "; cansignhttpexchanges=yes"), Right},
		"nobody, and ours":  {issue(";", ours), Right},
		"a place to report": {append(issue(ours), CAA{Tag: "iodef", Value: "mailto:me@site.example"}), Right},
		"an unknown one":    {append(issue(ours), CAA{Tag: "issuemail", Value: "other.example"}), Right},
		"wild, nobody":      {append(issue(ours), CAA{Tag: "issuewild", Value: ";"}), Right},
		"wild, ours":        {append(issue(ours), CAA{Tag: "issuewild", Value: ours}), Right},

		"nobody":                    {issue(";"), Missing},
		"nothing at all":            {issue(""), Missing},
		"only a place to report":    {[]CAA{{Tag: "iodef", Value: "mailto:me@site.example"}}, Missing},
		"only wild":                 {[]CAA{{Tag: "issuewild", Value: ours}}, Missing},
		"another authority":         {issue("ca.example"), OtherAuthority},
		"another one beside":        {issue(ours, "ca.example"), OtherAuthority},
		"another one with our name": {issue(ours, "ca.example; accounturi="+account), OtherAuthority},
		"a name that begins alike":  {issue("pki.goog.example; accounturi=" + account), OtherAuthority},
		"wild, another authority":   {append(issue(ours), CAA{Tag: "issuewild", Value: "ca.example"}), OtherAuthority},
		"every account":             {issue(issuer), OtherAccount},
		"every account beside":      {issue(ours, issuer), OtherAccount},
		"another account":           {issue(ours + "2"), OtherAccount},
		"the account in capitals":   {issue("pki.goog; accounturi=" + strings.ToUpper(account)), OtherAccount},
		"another method":            {issue(ours + "; validationmethods=http-01"), Unreadable},
		"a method that ends alike":  {issue(ours + "; validationmethods=x-dns-persist-01"), Unreadable},
		"two accounts":              {issue(ours + "; accounturi=https://other.example/1"), Unreadable},
		"a word without a value":    {issue("pki.goog; accounturi"), Unreadable},
		"text behind the name":      {issue("pki.goog accounturi=" + account), Unreadable},
		"a space in the value":      {issue(ours + " x"), Unreadable},
		"damaged, beside ours":      {issue(ours, "a b"), Unreadable},
		"unknown and critical":      {append(issue(ours), CAA{Critical: true, Tag: "new", Value: "x"}), Unreadable},
		"a damaged record":          {append(issue(ours), readCAA([]byte{0})), Unreadable},
	} {
		if got := CheckCAA(c.records, issuer, account); got != c.want {
			t.Errorf("%s: %s, want %s", what, got, c.want)
		}
	}
}

func TestCheckTXT(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	for what, c := range map[string]struct {
		texts    []string
		want     State
		wildcard bool
	}{
		"none":                        {nil, Missing, false},
		"ours":                        {[]string{ours}, Right, false},
		"beside others":               {[]string{"v=spf1 -all", "ca.example; accounturi=x; policy=wildcard", ours}, Right, false},
		"capital letters":             {[]string{"PKI.GOOG; AccountUri=" + account}, Right, false},
		"until later":                 {[]string{ours + "; persistUntil=1800000001"}, Right, false},
		"another policy":              {[]string{ours + "; policy=other"}, Right, false},
		"and one for all names below": {[]string{ours + "; policy=wildcard", ours}, Right, true},

		"other people's":              {[]string{"v=spf1 -all", "ca.example; accounturi=" + account, "a b"}, Missing, false},
		"for all names below":         {[]string{ours + "; policy=WildCard"}, Wildcard, false},
		"until now":                   {[]string{ours + "; persistUntil=1800000000"}, Expired, false},
		"until some day":              {[]string{ours + "; persistuntil=tomorrow"}, Unreadable, false},
		"another account":             {[]string{ours + "2"}, OtherAccount, false},
		"no account":                  {[]string{issuer}, OtherAccount, false},
		"damaged":                     {[]string{"pki.goog; accounturi"}, Unreadable, false},
		"two accounts":                {[]string{ours + "; accounturi=" + account}, Unreadable, false},
		"another account's, for more": {[]string{ours + "2; policy=wildcard"}, OtherAccount, false},
	} {
		if got, wildcard := CheckTXT(c.texts, issuer, account, now); got != c.want || wildcard != c.wildcard {
			t.Errorf("%s: %s, %v, want %s, %v", what, got, wildcard, c.want, c.wildcard)
		}
	}
}

func TestStates(t *testing.T) {
	if all := States(); len(all) != 7 || !slices.Contains(all, Wildcard) {
		t.Errorf("%v", all)
	}
}

// TestWhatItIsMadeOf: the entrance uses this package, and must not have the
// means to open a visitor's connection (ADR 0026, Verification).
func TestWhatItIsMadeOf(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range strings.Fields(string(out)) {
		switch path {
		case "crypto/tls", "crypto/x509", "net/http":
			t.Errorf("the package brings %s with it", path)
		}
	}
}
