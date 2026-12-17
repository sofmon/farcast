package oci

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// m3b12dCaller is the caller as a registry might name it, in mixed case.
const m3b12dCaller = "Farcast-Writer-0a1b2c3d@Proj-01.IAM.GServiceAccount.com"

// noAccount fails t when s holds an @ or the caller in any case.
func noAccount(t *testing.T, what, s string) {
	t.Helper()
	if strings.Contains(strings.ToLower(s), strings.ToLower(m3b12dCaller)) || strings.Contains(s, "@") {
		t.Errorf("%s carries an account: %q", what, s)
	}
}

// TestARegistrysWordsKeepNoAccount (ADR 0024 M3b.12, F8): a registry's
// refusal, whose body names the caller, and a token endpoint's answer that is
// not JSON and names it, keep their other words, with every account
// withheld, in any case; a 404 is still ErrNotFound. The excerpt withholds
// before it cuts, so a cut never leaves part of an account.
func TestARegistrysWordsKeepNoAccount(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(r.URL.Path, "/manifests/missing"):
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"errors":[{"code":"MANIFEST_UNKNOWN","message":"not found for `+m3b12dCaller+`"}]}`)
		default:
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"errors":[{"code":"DENIED","message":"Permission \"artifactregistry.repositories.downloadArtifacts\" denied for `+
				strings.ToUpper(m3b12dCaller)+`"}]}`)
		}
	}))
	t.Cleanup(srv.Close)
	host := strings.TrimPrefix(srv.URL, "http://")
	c := &Client{}

	ref, err := ParseReference(host + "/proj/repo/app:v1")
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Pull(t.Context(), ref, linuxAMD64)
	var oe *Error
	if !errors.As(err, &oe) || oe.Status != http.StatusForbidden {
		t.Fatalf("pull = %v, want the registry's 403", err)
	}
	noAccount(t, "the 403", err.Error())
	if want := `Permission \"artifactregistry.repositories.downloadArtifacts\" denied for ` + msgAccountWithheld; !strings.Contains(oe.Body, want) {
		t.Errorf("the 403's body = %q, want the permission kept and the caller withheld", oe.Body)
	}

	missing, err := ParseReference(host + "/proj/repo/app:missing")
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Pull(t.Context(), missing, linuxAMD64)
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("pull of a missing tag = %v, want ErrNotFound", err)
	}
	noAccount(t, "the 404", err.Error())

	// The token endpoint's answer that is not JSON, through the client.
	reg := newFakeRegistry(t)
	reg.mode = authBearer
	reg.tokenContentType = "text/html"
	reg.tokenBody = "<html>" + strings.Repeat("x", 90) + " denied for " + m3b12dCaller + "</html>"
	seedIndexedImage(t, reg, "chainguard/git", "latest-dev")
	gitRef, err := ParseReference(reg.host() + "/chainguard/git:latest-dev")
	if err != nil {
		t.Fatal(err)
	}
	_, err = clientFor(reg, "", "").Pull(t.Context(), gitRef, linuxAMD64)
	if err == nil || !strings.Contains(err.Error(), "denied for (account") {
		t.Fatalf("a token answer that is not JSON = %v, want its excerpt, the caller withheld", err)
	}
	noAccount(t, "the token answer's excerpt", err.Error())

	// The excerpt, like every quoted body, loses the run of an account's
	// characters it ends in (review round 3, G-1): here the word "not".
	if got := excerpt([]byte("a@b is kept, " + m3b12dCaller + " is not")); got != "body: a@b is kept, "+msgAccountWithheld+" is" {
		t.Errorf("excerpt = %q", got)
	}
	if msgAccountWithheld != "(account withheld)" {
		t.Errorf("msgAccountWithheld = %q", msgAccountWithheld)
	}
}

// TestNewErrorWithholdsBeforeItCuts (ADR 0024 M3b.12, F8; review round 1,
// P-2): a registry's error body is withheld before it is cut to
// errorBodyLimit, so no part of an account survives the cut. An account
// that crosses errorBodyLimit, its ID alone, its ID and @, or its ID and its
// project's start before the cut, is read whole and withheld; one whose @
// is JSON-escaped (\u0040) is withheld as one, the longest too, 259
// bytes escaped; one the read window itself stops inside, brought inside
// the cut by the accounts withheld before it, is dropped, its @ as it is or
// escaped; a window that is one run of an account's characters is dropped
// whole, leaving an empty body (review round 2, F-1: the drop has no floor);
// and a body that ends inside the window, in an account, loses it with the
// run it ends in, as every body does (review round 3, G-1).
func TestNewErrorWithholdsBeforeItCuts(t *testing.T) {
	const (
		id      = "farcast-writer-0a1b2c3d"
		acct    = id + "@proj-01.iam.gserviceaccount.com"
		head    = `{"errors":[{"code":"DENIED","message":"`
		tail    = ` lacks permission"}]}`
		otherID = "farcast-reader-9f8e7d6c"
		other   = otherID + "@proj-02.iam.gserviceaccount.com"
		others  = 40
	)
	escaped := id + `\u0040` + "proj-01.iam.gserviceaccount.com"
	// withheldOthers is what others accounts other, each and a space, are
	// withheld to; the raw ones are longer, so withholding them shortens the
	// body by others*(len(other)-len(msgAccountWithheld)) bytes.
	rawOthers := strings.Repeat(other+" ", others)
	withheldOthers := strings.Repeat(msgAccountWithheld+" ", others)
	if shrink := len(rawOthers) - len(withheldOthers); shrink <= errorBodySlack {
		t.Fatalf("the accounts withheld shorten the body by %d bytes, not more than the slack; the rows test nothing", shrink)
	}
	newErr := func(body string) *Error {
		return newError("GET manifest", "r", &http.Response{StatusCode: http.StatusForbidden, Body: io.NopCloser(strings.NewReader(body))})
	}
	// pad is lead and x up to at, then a space: whatever follows starts at
	// byte at of the body.
	pad := func(lead string, at int) string {
		return lead + strings.Repeat("x", at-len(lead)-1) + " "
	}
	cut := func(s string) string {
		if len(s) > errorBodyLimit {
			s = s[:errorBodyLimit]
		}
		return strings.TrimSpace(s)
	}
	type row struct {
		name, body, want string
		gone             []string // what must not be in Error()
	}
	var rows []row
	// Crossing errorBodyLimit: the account is read whole, withheld, then cut.
	for _, keep := range []struct {
		what string
		n    int
	}{
		{"its ID's start", 5},
		{"its ID alone", len(id)},
		{"its ID and @", len(id) + 1},
		{"its ID and its project's start", len(id) + len("@proj-0")},
		{"all but its last byte", len(acct) - 1},
	} {
		lead := pad(head, errorBodyLimit-keep.n)
		rows = append(rows, row{
			name: "an account crossing errorBodyLimit with " + keep.what + " before it",
			body: lead + acct + tail,
			want: cut(lead + msgAccountWithheld + tail),
			gone: []string{acct[:keep.n], id[:min(keep.n, len(id))]},
		})
	}
	escapedLead := pad(head, errorBodyLimit-len(id)-len(`\u00`))
	rows = append(rows,
		row{
			name: "an account whose @ is JSON-escaped",
			body: head + "denied for " + escaped + tail,
			want: head + "denied for " + msgAccountWithheld + tail,
			gone: []string{id, "proj-01"},
		},
		row{
			name: "an account whose @ is JSON-escaped crossing errorBodyLimit",
			body: escapedLead + escaped + tail,
			want: cut(escapedLead + msgAccountWithheld + tail),
			gone: []string{id},
		},
	)
	// The longest account, an email of 254 bytes, its @ JSON-escaped (259
	// bytes), crossing errorBodyLimit with 2 bytes before it, is read whole
	// too: the slack is longer than it.
	local := id + "-" + strings.Repeat("l", 64-len(id)-1)
	domain := "proj-01." + strings.Repeat("d", 254-len(local)-1-len("proj-01.")-len(".com")) + ".com"
	longest := local + `\u0040` + domain
	if len(local)+1+len(domain) != 254 || len(longest) != 259 {
		t.Fatalf("the longest account is %d bytes, %d escaped; the row tests nothing", len(local)+1+len(domain), len(longest))
	}
	longestLead := pad(head, errorBodyLimit-2)
	rows = append(rows, row{
		name: "the longest account, its @ JSON-escaped, crossing errorBodyLimit",
		body: longestLead + longest + tail,
		want: cut(longestLead + msgAccountWithheld + tail),
		gone: []string{id},
	})
	// The read window, errorBodyLimit+errorBodySlack bytes, stops inside an
	// account; the accounts withheld before it bring its start inside the
	// cut, so it is dropped.
	window := errorBodyLimit + errorBodySlack
	for _, keep := range []struct {
		what, account string
		n             int
	}{
		{"its ID alone", acct, len(id)},
		{"its ID and @", acct, len(id) + 1},
		{"its ID and its project's start", acct, len(id) + len("@proj-0")},
		{`its ID and its escaped @'s \u00`, escaped, len(id) + len(`\u00`)},
	} {
		lead := pad(rawOthers, window-keep.n)
		rows = append(rows, row{
			name: "the read window stopping in an account with " + keep.what + " before its end",
			body: lead + keep.account + tail,
			want: cut(withheldOthers + lead[len(rawOthers):]),
			gone: []string{keep.account[:keep.n], id},
		})
	}
	// A window that is one run of an account's characters is dropped whole:
	// the drop has no floor, so the body is empty.
	rows = append(rows, row{
		name: "a window of one run",
		body: strings.Repeat("x", window+100),
		want: "",
	})
	// A body that ends inside the window, in an account, loses that account
	// with the run it ends in, as every body does (review round 3, G-1); the
	// accounts withheld before it bring the words before it inside the cut.
	short := pad(rawOthers, window-len(acct)-10)
	rows = append(rows, row{
		name: "a body ending inside the window in an account",
		body: short + acct,
		want: cut(withheldOthers + short[len(rawOthers):]),
		gone: []string{id},
	})
	for _, r := range rows {
		e := newErr(r.body)
		if e.Body != r.want {
			t.Errorf("%s: Body =\n%q\nwant\n%q", r.name, e.Body, r.want)
		}
		if len(e.Body) > errorBodyLimit {
			t.Errorf("%s: Body is %d bytes, more than errorBodyLimit", r.name, len(e.Body))
		}
		msg := e.Error()
		for _, g := range r.gone {
			if strings.Contains(msg, g) {
				t.Errorf("%s: Error() keeps %q of the account", r.name, g)
			}
		}
		if strings.Contains(msg, id) || strings.Contains(msg, otherID) {
			t.Errorf("%s: Error() keeps an account's ID", r.name)
		}
	}
}
