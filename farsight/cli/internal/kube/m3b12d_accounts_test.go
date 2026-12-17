package kube

// ADR 0024 M3b.12, F8: an answer's own words keep no account. The API
// server's Status names the user a call ran as (on GKE the reader's or the
// writer's service account email), and a Warning may name one too; every
// account is withheld from them, beside the bearers, on every route.

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

// MsgAccountWithheld is msgAccountWithheld, for package kube_test.
const MsgAccountWithheld = msgAccountWithheld

// m3b12dAccounts are the accounts the answers below name, in mixed case:
// a service account's, a person's and a test cluster's.
var m3b12dAccounts = []string{
	"Farcast-Reader-0a1b2c3d@Proj-01.IAM.GServiceAccount.com",
	"someone.Else+tag@Example.ORG",
	"writer@kubetest.invalid",
}

// noAccountIn fails t when s holds one of m3b12dAccounts, in any case, or
// any @ at all.
func noAccountIn(t *testing.T, what, s string) {
	t.Helper()
	low := strings.ToLower(s)
	for _, a := range m3b12dAccounts {
		if strings.Contains(low, strings.ToLower(a)) {
			t.Errorf("%s carries the account %q: %q", what, a, s)
		}
	}
	if strings.Contains(s, "@") {
		t.Errorf("%s carries an @: %q", what, s)
	}
}

// TestAnAnswersOwnWordsNeverNameAnAccount: through a real client with a
// key's credential, against a server trusted by the endpoint's CA, an RBAC
// 403 whose Status names accounts in mixed case in every word, a Google
// error's message, and Warnings naming them, each beside the request's own
// bearer: the error, the APIError's Status and the warnings hold no account
// and no bearer, and keep the verb, the resource and the group. Without the
// account withholding every row carries the accounts.
func TestAnAnswersOwnWordsNeverNameAnAccount(t *testing.T) {
	const list = "kube: GET /api/v1/namespaces: "
	acct := m3b12dAccounts[0]
	other := m3b12dAccounts[1]
	w := msgAccountWithheld
	for _, row := range []struct {
		name     string
		answer   func(w http.ResponseWriter, auth string)
		want     string
		warnings []string
	}{
		{"an RBAC 403 naming the caller and a warning naming two", func(rw http.ResponseWriter, auth string) {
			rw.Header().Set("Content-Type", "application/json")
			rw.Header().Add("Warning", `299 - "`+other+` and `+acct+` saw `+auth+`"`)
			rw.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(rw, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Forbidden","code":403,`+
				`"message":"namespaces is forbidden: User \"`+acct+`\" cannot list resource \"namespaces\" in API group \"\" at the cluster scope; `+auth+`",`+
				`"details":{"kind":"namespaces"}}`)
		}, list + `403 Forbidden: namespaces is forbidden: User "` + w + `" cannot list resource "namespaces" in API group "" at the cluster scope; ` + echoWithheld,
			[]string{w + " and " + w + " saw " + echoWithheld}},
		{"a Google error naming the caller", func(rw http.ResponseWriter, auth string) {
			rw.Header().Set("Content-Type", "application/json")
			rw.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(rw, `{"error":{"code":403,"message":"Permission 'container.clusters.connect' denied for `+strings.ToUpper(acct)+` on `+auth+`","status":"PERMISSION_DENIED"}}`)
		}, list + "403 Forbidden: Permission 'container.clusters.connect' denied for " + w + " on " + echoWithheld, nil},
		{"a 2xx whose warning names an account escaped byte by byte", func(rw http.ResponseWriter, auth string) {
			rw.Header().Set("Content-Type", "application/json")
			rw.Header().Add("Warning", `299 - "`+quotedEscapedEvery(m3b12dAccounts[2])+` may not `+auth+`"`)
			_, _ = io.WriteString(rw, `{"kind":"NamespaceList","apiVersion":"v1","metadata":{},"items":[]}`)
		}, "", []string{w + " may not " + echoWithheld}},
	} {
		t.Run(row.name, func(t *testing.T) {
			e := newEchoCluster(t, func(rw http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				row.answer(rw, r.Header.Get("Authorization"))
			})
			_, err := e.c.ListNamespaces(t.Context(), "")
			if got := e.seen(); got != "Bearer "+leakBearer {
				t.Fatalf("the server saw Authorization %q; the echo is not the bearer", got)
			}
			switch {
			case row.want == "" && err != nil:
				t.Errorf("err = %v, want none", err)
			case row.want != "" && (err == nil || err.Error() != row.want):
				t.Errorf("err = %v\nwant %q", err, row.want)
			}
			if err != nil {
				noAccountIn(t, "the error", err.Error())
				var ae *APIError
				if !errors.As(err, &ae) {
					t.Fatalf("err = %#v, want an APIError", err)
				}
				for name, s := range map[string]string{"message": ae.Status.Message, "reason": ae.Status.Reason, "status": ae.Status.Status.Status} {
					noAccountIn(t, "the Status's "+name, s)
				}
			}
			got := e.c.Warnings()
			if strings.Join(got, "\n") != strings.Join(row.warnings, "\n") {
				t.Errorf("warnings = %q\nwant %q", got, row.warnings)
			}
			for _, s := range got {
				noAccountIn(t, "a warning", s)
			}
			noBearerIn(t, row.name, e.c, err, leakMarkers...)
		})
	}

	// Every word of the Status: each names an account, and each keeps the
	// rest of its words.
	t.Run("each word of the Status", func(t *testing.T) {
		e := newEchoCluster(t, func(rw http.ResponseWriter, r *http.Request) {
			rw.Header().Set("Content-Type", "application/json")
			rw.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(rw, `{"kind":"Status","apiVersion":"v1","status":"Failure `+acct+`","message":"m `+acct+`","reason":"r `+acct+`","code":409,`+
				`"details":{"name":"n `+acct+`","group":"g `+acct+`","kind":"k `+acct+`",`+
				`"causes":[{"reason":"c `+acct+`","message":"cm `+acct+`","field":"f `+acct+`"}]}}`)
		})
		_, err := e.c.ListNamespaces(t.Context(), "")
		var ae *APIError
		if !errors.As(err, &ae) || ae.Status.Details == nil || len(ae.Status.Details.Causes) != 1 {
			t.Fatalf("err = %#v, want an APIError with one cause", err)
		}
		st, d, c := ae.Status, ae.Status.Details, ae.Status.Details.Causes[0]
		for name, pair := range map[string][2]string{
			"status": {st.Status.Status, "Failure"}, "message": {st.Message, "m"}, "reason": {st.Reason, "r"},
			"details.name": {d.Name, "n"}, "details.group": {d.Group, "g"}, "details.kind": {d.Kind, "k"},
			"cause.reason": {c.Type, "c"}, "cause.message": {c.Message, "cm"}, "cause.field": {c.Field, "f"},
		} {
			if want := pair[1] + " " + w; pair[0] != want {
				t.Errorf("%s = %q, want %q", name, pair[0], want)
			}
		}
	})
}

// TestWithheldKeepsWhatIsNoAccount: the accounts' shape alone is withheld.
// Words with an @ that are no account (no dot after it, no letters after
// the last dot) and the bearer's own replacement are kept; the bearers go
// first, so an account inside a bearer never splits it.
func TestWithheldKeepsWhatIsNoAccount(t *testing.T) {
	for _, row := range []struct{ in, want string }{
		{"user@localhost cannot", "user@localhost cannot"},
		{"a@b.1 and x@y", "a@b.1 and x@y"},
		{"sha256@digest", "sha256@digest"},
		{"A@B.CO, b@c.io.", w2("%s, %s.")},
		{"tok-a@b.cc-tail here", msgBearerWithheld + " here"},
	} {
		if got := withheld(row.in, []string{"tok-a@b.cc-tail"}); got != row.want {
			t.Errorf("withheld(%q) = %q, want %q", row.in, got, row.want)
		}
	}
	if msgAccountWithheld != "(account withheld)" {
		t.Errorf("msgAccountWithheld = %q", msgAccountWithheld)
	}
}

// w2 is format with msgAccountWithheld for each of its two %s.
func w2(format string) string {
	return strings.Replace(strings.Replace(format, "%s", msgAccountWithheld, 1), "%s", msgAccountWithheld, 1)
}
