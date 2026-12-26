package door

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestHowLongABrowserKeepsAPage(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	at := func(d time.Duration) []string { return []string{now.Add(d).Format(http.TimeFormat)} }
	for _, c := range []struct {
		control []string
		expires []string
		want    string
	}{
		{nil, nil, "no-cache"},
		{[]string{""}, nil, "no-cache"},
		{[]string{"max-age=60"}, nil, "max-age=60"},
		{[]string{"max-age=0"}, nil, "max-age=0"},
		{[]string{"Max-Age=31536000, IMMUTABLE"}, nil, "max-age=3600"},
		{[]string{"max-age=99999999999999999999"}, nil, "max-age=3600"},
		{[]string{`max-age="120"`}, nil, "max-age=120"},
		{[]string{"max-age=soon"}, nil, "max-age=0"},
		{[]string{"max-age=-1"}, nil, "max-age=0"},
		{[]string{"max-age=300, max-age=60"}, nil, "max-age=60"},
		{[]string{"public", "max-age = 60"}, nil, "public, max-age=60"},
		{[]string{"no-store"}, nil, "no-store"},
		{[]string{"no-store, max-age=60"}, nil, "no-store, max-age=60"},
		{[]string{`private="a, b", no-cache="set-cookie"`}, nil, "private, no-cache"},
		{[]string{"stale-while-revalidate=99, stale-if-error=99, s-maxage=9"}, nil, "no-cache"},
		{[]string{"must-revalidate"}, nil, "must-revalidate, no-cache"},
		{nil, at(time.Minute), "max-age=60"},
		{nil, at(24 * 365 * time.Hour), "max-age=3600"},
		{nil, at(-time.Minute), "max-age=0"},
		{nil, []string{"0"}, "max-age=0"},
		{[]string{"max-age=60"}, at(30 * time.Minute), "max-age=60"},
		{[]string{"no-store"}, at(30 * time.Minute), "no-store"},
	} {
		if got := keep(http.Header{"Cache-Control": c.control, "Expires": c.expires}, now); got != c.want {
			t.Errorf("%q and %q become %q, want %q", c.control, c.expires, got, c.want)
		}
	}
}

func TestTheApplicationsOwnPolicy(t *testing.T) {
	for _, c := range []struct{ from, want []string }{
		{nil, nil},
		{[]string{"default-src 'none'"}, []string{"default-src 'none'"}},
		{[]string{"default-src 'none'; report-uri https://a.example/r; img-src 'self'"}, []string{"default-src 'none'; img-src 'self'"}},
		{[]string{"REPORT-URI\thttps://a.example/r"}, nil},
		{[]string{"script-src 'self', report-to x", "img-src 'none';;"}, []string{"script-src 'self'", "img-src 'none'"}},
		{[]string{"default-src 'self';report-to\tx;report-uri /r"}, []string{"default-src 'self'"}},
	} {
		if got := withoutReports(c.from); !slices.Equal(got, c.want) {
			t.Errorf("%q becomes %q, want %q", c.from, got, c.want)
		}
	}
}

// TestTheTwoLists are what the design says. A name that is lost there breaks a
// site, and one too many lets something through.
func TestTheTwoLists(t *testing.T) {
	for what, c := range map[string]struct {
		have []string
		want string
	}{
		"to the application": {passedOn, "Accept Accept-Encoding If-Match If-Modified-Since If-None-Match If-Range If-Unmodified-Since Range"},
		"to the visitor": {passedBack, "Accept-Ranges Content-Disposition Content-Encoding Content-Language Content-Range Content-Type " +
			"Cross-Origin-Embedder-Policy Cross-Origin-Opener-Policy Cross-Origin-Resource-Policy Etag Last-Modified " +
			"Permissions-Policy Referrer-Policy Retry-After Vary X-Content-Type-Options X-Frame-Options X-Robots-Tag"},
	} {
		have := slices.Clone(c.have)
		slices.Sort(have)
		if got := strings.Join(have, " "); got != c.want {
			t.Errorf("%s:\n%s\nwant\n%s", what, got, c.want)
		}
		for _, name := range have {
			if http.CanonicalHeaderKey(name) != name {
				t.Errorf("%s: %q is never found under this spelling", what, name)
			}
		}
	}
}

func TestTheHostOfARequest(t *testing.T) {
	for host, want := range map[string]bool{
		site: true, "Site.Example": true, site + ":443": true, "SITE.example:443": true,
		"": false, site + ":8443": false, site + ".": false, other: false, "x." + site: false,
	} {
		if sameHost(host, site) != want {
			t.Errorf("%q is the site's own name: %v", host, !want)
		}
	}
	if sameHost("", "") {
		t.Error("a request without a name is for a connection without one")
	}
}

func TestWhereARedirectLeads(t *testing.T) {
	own := func(h string) bool { return h == site || h == other }
	same := "\x00" // the address passes as it is
	for from, want := range map[string]string{
		"":                             "",
		"   ":                          "",
		"/x":                           same,
		"x?y":                          same,
		"#top":                         same,
		"/x?back=http://site.example/": same,
		"https://elsewhere.example/x":  same,
		"http://elsewhere.example:81/": same,
		"mailto:me@site.example":       same,

		"http://site.example":                     "https://site.example/",
		"http://site.example:8080/a%2Fb?c#d":      "https://site.example/a%2Fb?c#d",
		"https://site.example:8080/x":             "https://site.example/x",
		"HTTP://Site.Example./x":                  "https://site.example/x",
		"http://site.example?x":                   "https://site.example/?x",
		"//site.example:8080/x":                   "https://site.example/x",
		"http://me:secret@site.example/x":         "https://site.example/x",
		"http://www.site.example/x":               "https://www.site.example/x",
		" http://site.example/x":                  "https://site.example/x",
		"ht\ttp://site.example/x":                 "https://site.example/x",
		`http:\\site.example\x?a\b`:               `https://site.example/x?a\b`,
		`\\site.example/x`:                        "https://site.example/x",
		"http:site.example/x":                     "https://site.example/x",
		"http:///site.example/x":                  "https://site.example/x",
		"http:":                                   "",
		"http://":                                 "",
		"http://:8080/x":                          "",
		"https:x":                                 same,
		"http://site.example.elsewhere.example/x": same,
		"http://under_score.elsewhere.example/x":  same,
		"http:site%2Eexample/x":                   "",
		"//\uff53ite.example:80/x":                "",
		"http://si\u00adte.example/x":             "",
		"http://xn--mnchen-3ya.example/x":         same,
		"http://elsewhere.example/site.example":   same,
		"http://elsewhere.example?@site.example":  same,
		"http://site.example@elsewhere.example/":  same,
	} {
		wanted, sent := want, want != ""
		if want == same {
			wanted = from
		}
		if got, ok := redirect(from, own); got != wanted || ok != sent {
			t.Errorf("%q leads to %q, %v, want %q", from, got, ok, wanted)
		}
	}
}
