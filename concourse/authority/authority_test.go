package authority

import (
	"net/url"
	"strings"
	"testing"
)

func TestEveryAuthorityIsFoundBothWays(t *testing.T) {
	for _, name := range Names() {
		a, err := ByName(name)
		if err != nil || a.Name != name {
			t.Fatalf("ByName(%q) = %+v, %v", name, a, err)
		}
		if u, err := url.Parse(a.Directory); err != nil || u.Scheme != "https" || u.Host != a.Host {
			t.Errorf("%s: the directory %s is not on its host %s", name, a.Directory, a.Host)
		}
		if a.Issuer == "" {
			t.Errorf("%s has no name for DNS", name)
		}
		if found, err := ByAccount("https://" + a.Host + "/account/12345678"); err != nil || found != a {
			t.Errorf("an account at %s leads to %+v, %v", a.Host, found, err)
		}
	}
	if first := Names()[0]; first != Google {
		t.Errorf("the usual authority is %s", first)
	}
}

// Only one of them is for a site that people visit.
func TestOnlyOneIsForBrowsers(t *testing.T) {
	for _, a := range all {
		if a.Browsers != (a.Name == Google) {
			t.Errorf("%s: Browsers is %v", a.Name, a.Browsers)
		}
	}
}

// The address is copied into two DNS records and shown to people.
func TestAnAccountWithOtherCharactersIsRefused(t *testing.T) {
	start := "https://dv.acme-v02.api.pki.goog/account/"
	if _, err := ByAccount(start + strings.Repeat("a", 200-len(start))); err != nil {
		t.Errorf("one of 200 characters is refused: %v", err)
	}
	for _, end := range []string{
		"1; policy=wildcard", "1;", "1 ", "\u009b2J", "\x1b[2J", `"`, "`", "'", "1#x", "1,2", `\1`, "1?x=1", "1\n", "\x7f", "é",
		strings.Repeat("a", 201-len(start)), strings.Repeat("a", 100000),
	} {
		if a, err := ByAccount(start + end); err == nil {
			t.Errorf("%.40q leads to %s", end, a.Name)
		} else if strings.Contains(err.Error(), end) && end != "`" && end != "'" && end != `"` {
			t.Errorf("%.40q: the message repeats it: %v", end, err)
		}
	}
}

func TestAnAccountElsewhereIsRefused(t *testing.T) {
	for _, account := range []string{
		"", "account", "https://", "https://dv.acme-v02.api.pki.goog", "https://dv.acme-v02.api.pki.goog/",
		"http://dv.acme-v02.api.pki.goog/account/1",
		"https://dv.acme-v02.api.pki.goog:8443/account/1",
		"https://me@dv.acme-v02.api.pki.goog/account/1",
		"https://DV.acme-v02.api.pki.goog/account/1",
		"https://dv.acme-v02.api.pki.goog.evil.example/account/1",
		"https://evil.example/dv.acme-v02.api.pki.goog/account/1",
		"https://acme.authority.example/acct/1", "https://%zz/account/1",
	} {
		a, err := ByAccount(account)
		if err == nil {
			t.Errorf("%q leads to %s", account, a.Name)
			continue
		}
		if strings.Contains(err.Error(), "example") || strings.Contains(err.Error(), "%zz") {
			t.Errorf("%q: the message repeats it: %v", account, err)
		}
	}
	for _, name := range []string{"", "Google", "letsencrypt"} {
		if _, err := ByName(name); err == nil || !strings.Contains(err.Error(), "google and google-staging") {
			t.Errorf("ByName(%q): %v", name, err)
		}
	}
}
