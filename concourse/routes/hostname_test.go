package routes

import (
	"errors"
	"net/url"
	"strings"
	"testing"
)

func TestHostnames(t *testing.T) {
	label63 := strings.Repeat("a", 63)
	long253 := strings.Join([]string{label63, label63, label63, strings.Repeat("a", 61)}, ".")
	for _, h := range []string{
		"site.example", "www.site.example", "a.b", "1.example", "x-1.example.org", "a--b.example",
		"xn--bcher-kva.example", "site.xn--p1ai", label63 + ".example", long253, "0x7f.example", "127.0.0.1.example",
	} {
		if err := CheckHostname(h); err != nil {
			t.Errorf("%s: %v", h, err)
		}
	}
	for _, c := range []struct{ host, want string }{
		{"", "missing"},
		{"site", "one word"},
		{"localhost", "one word"},
		{"Site.example", "lower case"},
		{"site.EXAMPLE", "lower case"},
		{"XN--bcher-kva.example", "lower case"},
		{"site.example.", "ends in a dot"},
		{".site.example", "not a hostname"},
		{"site..example", "not a hostname"},
		{".", "ends in a dot"},
		{"-site.example", "not a hostname"},
		{"site-.example", "not a hostname"},
		{"si te.example", "not a hostname"},
		{"site.example/", "not a hostname"},
		{"site.exam\nple", "not a hostname"},
		{strings.Repeat("a", 64) + ".example", "not a hostname"},
		{long253 + "a", "254 characters"},
		{"*.site.example", "many names"},
		{"_acme.site.example", "underscore"},
		{"127.0.0.1", "IP address"},
		{"10.1", "IP address"},
		{"1", "IP address"},
		{"site.1", "IP address"},
		{"0x7f.0x1", "IP address"},
		{"site.0x", "IP address"},
		{"::1", "IP address"},
		{"[::1]", "IP address"},
		{"site.example:443", "IP address or holds a character"},
		{"bücher.example", `"xn--" spelling`},
		{"site.рф", `"xn--" spelling`},
		// An ideographic full stop, which browsers turn into a dot.
		{"site。example", `"xn--" spelling`},
	} {
		err := CheckHostname(c.host)
		if err == nil {
			t.Errorf("%q is accepted", c.host)
		} else if !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q: the message is %q, and does not say %q", c.host, err, c.want)
		}
	}
}

func TestParseURL(t *testing.T) {
	want := Target{Protocol: "https", Port: 443, Hostname: "site.example", Path: "/"}
	for _, s := range []string{
		"https://site.example", "https://site.example/", "https://site.example:443", "https://site.example:443/",
		"https://Site.EXAMPLE", "HTTPS://site.example",
	} {
		got, err := ParseURL(s)
		if err != nil || got != want {
			t.Errorf("ParseURL(%q) = %+v, %v; want %+v", s, got, err, want)
		}
		if got.URL() != "https://site.example" {
			t.Errorf("the address of %q is shown as %q", s, got.URL())
		}
	}

	for _, c := range []struct{ url, what string }{
		{"http://site.example", `the protocol "http"`},
		{"HTTP://site.example", `the protocol "http"`},
		{"http://site.example/docs", `the protocol "http"`},
		{"tcp://:5432", `the protocol "tcp"`},
		{"udp://:51820", `the protocol "udp"`},
		{"https://site.example:8443", "the port 8443"},
		{"https://site.example:80/docs", "the port 80"},
		{"https://site.example/docs", `the path "/docs"`},
		{"https://site.example/docs/", `the path "/docs/"`},
		{"https://site.example/@team", `the path "/@team"`},
	} {
		got, err := ParseURL(c.url)
		var later *LaterError
		if !errors.As(err, &later) {
			t.Errorf("%s: %+v, %v; want a LaterError", c.url, got, err)
			continue
		}
		if later.What != c.what || !strings.Contains(err.Error(), "is for a later version") {
			t.Errorf("%s: What is %q in %q, want %q", c.url, later.What, err, c.what)
		}
	}

	for _, c := range []struct{ url, want string }{
		{"", "full one"},
		{"site.example", "Write it like https://site.example"},
		{"https:site.example", "full one"},
		{"//site.example", "full one"},
		{"ftp://site.example", "does not begin with https://"},
		{" https://site.example", "does not begin with https://"},
		{"https://", "hostname is missing"},
		{"https:///docs", "hostname is missing"},
		{"https://site.example ", "not a hostname"},
		{"https://user@site.example", "user name"},
		{"https://user:secret@site.example", "user name"},
		{"https://site.example?x=1", "question mark"},
		{"https://site.example/?", "question mark"},
		{"https://site.example#top", "a # in it"},
		{"https://site.example/#", "a # in it"},
		{`https://site.example\docs`, `a \ in it`},
		{`https://other.example\@site.example`, `a \ in it`},
		{"https://site.example:", "a port that is not"},
		{"https://site.example:0", "a port that is not"},
		{"https://site.example:0443", "a port that is not"},
		{"https://site.example:+443", "a port that is not"},
		{"https://site.example:65536", "a port that is not"},
		{"https://site.example:https", "a port that is not"},
		{"https://127.0.0.1", "IP address"},
		{"https://127.0.0.1:8443", "IP address"},
		{"https://[::1]", "IP address"},
		{"https://[::1]:443", "IP address"},
		{"https://*.site.example", "many names"},
		{"https://site.example.", "ends in a dot"},
		{"https://bücher.example", `"xn--" spelling`},
		// U+212A, whose lower case is a plain k.
		{"https://\u212Aiosk.example", `"xn--" spelling`},
		{"https://site%2eexample", "not a hostname"},
		{"https://site.example/%64ocs", "a % in its path"},
		{"https://site.example/a%2Fb", "a % in its path"},
		{"https://site.example//", "two slashes"},
		{"https://site.example//docs", "two slashes"},
		{"https://site.example/./", `"." or ".."`},
		{"https://site.example/docs/..", `"." or ".."`},
		{"https://site.example/docs;x", "a character in its path"},
		{"https://site.example/do cs", "a character in its path"},
		{"https://site.example/döcs", "a character in its path"},
		{"https://site.example/.well-known", "/.well-known"},
		{"https://site.example/.well-known/acme-challenge", "/.well-known"},
	} {
		got, err := ParseURL(c.url)
		var later *LaterError
		switch {
		case err == nil:
			t.Errorf("%q is read as %+v", c.url, got)
		case errors.As(err, &later):
			t.Errorf("%q is called one for later: %v", c.url, err)
		case !strings.Contains(err.Error(), c.want):
			t.Errorf("%q: the message is %q, and does not say %q", c.url, err, c.want)
		case got != Target{}:
			t.Errorf("%q: %+v beside an error", c.url, got)
		}
	}
}

func TestParseURLKeepsAPasswordOutOfItsMessages(t *testing.T) {
	for _, s := range []string{
		"https://secret/x@site.example",
		"https://user:secret@site.example", "http://user:secret@site.example", "https://user:secret@site.example/?x",
		"user:secret@site.example", `https://user:secret@site.example\`, "ftp://user:secret@site.example",
	} {
		if _, err := ParseURL(s); err == nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: the message is %v", s, err)
		}
	}
}

func FuzzParseURL(f *testing.F) {
	for _, s := range []string{
		"https://site.example", "https://Site.example:443/", "https://site.example/docs", "http://site.example",
		"https://u:p@site.example", "https://127.0.0.1", "https://site.example:8443", "https://\u212Aiosk.example",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		got, err := ParseURL(s)
		if err != nil {
			if got != (Target{}) {
				t.Fatalf("%q: %+v beside an error", s, got)
			}
			return
		}
		if again, err := ParseURL(got.URL()); err != nil || again != got {
			t.Fatalf("%q gives %+v, and its address gives %+v, %v", s, got, again, err)
		}
		if err := CheckHostname(got.Hostname); err != nil {
			t.Fatalf("%q gives a hostname that the record refuses: %v", s, err)
		}
		// What is opened is what another program would go to.
		u, err := url.Parse(s)
		if err != nil || !strings.EqualFold(u.Hostname(), got.Hostname) || u.User != nil || strings.Trim(u.Path, "/") != "" {
			t.Fatalf("%q gives %+v, and net/url reads %+v, %v", s, got, u, err)
		}
	})
}
