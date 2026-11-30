package kube

// An answer the client reads whole keeps the API server's own words: a
// Status's, a Google error's message, a Warning's text. A server, or a proxy
// in front of it, that echoes the request's Authorization header into them
// would hand the bearer back in an error or a warning, so every bearer the
// call carried is withheld from them (transport.go, withheld).

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"cloud.google.com/go/auth"
)

// echoWithheld is the bearer's echo, "Bearer <token>", as the client keeps it.
const echoWithheld = "Bearer " + msgBearerWithheld

// statusEchoing is a Kubernetes Status with every one of its words echoing
// auth.
func statusEchoing(code int, auth string) []byte {
	b, err := json.Marshal(map[string]any{
		"kind": "Status", "apiVersion": "v1", "status": "Failure " + auth,
		"message": "echo " + auth, "reason": "echo " + auth, "code": code,
		"details": map[string]any{
			"name": "echo " + auth, "group": "echo " + auth, "kind": "echo " + auth,
			"causes": []map[string]string{{"reason": "echo " + auth, "message": "echo " + auth, "field": "echo " + auth}},
		},
	})
	if err != nil {
		panic(err)
	}
	return b
}

// jsonEscapedEvery is s as a JSON string's contents with every byte a \u
// escape, which json.Unmarshal decodes back to s.
func jsonEscapedEvery(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		fmt.Fprintf(&b, `\u%04x`, s[i])
	}
	return b.String()
}

// quotedEscapedEvery is s as a quoted-string's contents with every byte
// escaped by a backslash, which parseWarnings decodes back to s.
func quotedEscapedEvery(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		b.WriteByte('\\')
		b.WriteByte(s[i])
	}
	return b.String()
}

// noBearerIn fails t when err's tree, the APIError's whole Status or a
// warning carries one of markers.
func noBearerIn(t *testing.T, name string, c *Client, err error, markers ...string) {
	t.Helper()
	leakFree(t, name, err, markers...)
	var ae *APIError
	if errors.As(err, &ae) {
		b, jerr := json.Marshal(ae.Status)
		if jerr != nil {
			t.Fatal(jerr)
		}
		if m := containsAnyOf(string(b), markers...); m != "" {
			t.Errorf("%s: the APIError's Status carries %q", name, m)
		}
	}
	for _, w := range c.Warnings() {
		if m := containsAnyOf(w, markers...); m != "" {
			t.Errorf("%s: a warning carries %q", name, m)
		}
	}
}

// TestAnAnswersOwnWordsNeverHandBackTheBearer: through a real client, against
// a server trusted by the endpoint's CA that echoes the request's own
// Authorization header into the words the client keeps, the bearer is in no
// error of the tree, in no word of the APIError's Status and in no warning,
// while the rest of the server's words are kept. Each echo is checked
// against the header the server saw. Without withheld every row carries the
// bearer.
func TestAnAnswersOwnWordsNeverHandBackTheBearer(t *testing.T) {
	const list = "kube: GET /api/v1/namespaces: "
	for _, row := range []struct {
		name     string
		answer   func(w http.ResponseWriter, auth string)
		want     string   // the whole text; "" is no error
		sentinel []string // the cliSentinels the error is
		status   bool     // the APIError's KubernetesStatus
		warnings []string // the client's warnings after the call
	}{
		{"a Status whose every word echoes it, and a warning", func(w http.ResponseWriter, auth string) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Add("Warning", `299 - "echo `+auth+`"`)
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write(statusEchoing(http.StatusBadRequest, auth))
		}, list + "400 echo " + echoWithheld + ": echo " + echoWithheld, nil, true, []string{"echo " + echoWithheld}},
		{"a Status whose message escapes every byte of it", func(w http.ResponseWriter, auth string) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"NotFound","code":404,"message":"echo `+jsonEscapedEvery(auth)+`"}`)
		}, list + "404 NotFound: echo " + echoWithheld, []string{"tkube.ErrNotFound"}, true, nil},
		{"a Google error whose message echoes it", func(w http.ResponseWriter, auth string) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"error":{"code":403,"message":"echo `+auth+`","status":"PERMISSION_DENIED"}}`)
		}, list + "403 Forbidden: echo " + echoWithheld, []string{"tkube.ErrForbidden"}, false, nil},
		{"a Status and a warning that echo it twice each", func(w http.ResponseWriter, auth string) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Add("Warning", `299 - "echo `+auth+` and again `+auth+`"`)
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = io.WriteString(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Invalid","code":422,"message":"echo `+auth+` and again `+auth+`"}`)
		}, list + "422 Invalid: echo " + echoWithheld + " and again " + echoWithheld, nil, true,
			[]string{"echo " + echoWithheld + " and again " + echoWithheld}},
		{"a 2xx whose warning escapes every byte of it", func(w http.ResponseWriter, auth string) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Add("Warning", `299 - "echo `+quotedEscapedEvery(auth)+`"`)
			_, _ = io.WriteString(w, `{"kind":"NamespaceList","apiVersion":"v1","metadata":{},"items":[]}`)
		}, "", nil, false, []string{"echo " + echoWithheld}},
	} {
		t.Run(row.name, func(t *testing.T) {
			e := newEchoCluster(t, func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				row.answer(w, r.Header.Get("Authorization"))
			})
			_, err := e.c.ListNamespaces(t.Context(), "")
			if got := e.seen(); got != "Bearer "+leakBearer {
				t.Fatalf("the server saw Authorization %q; the echo is not the bearer", got)
			}
			switch {
			case row.want == "" && err != nil:
				t.Errorf("err = %v, want none", err)
			case row.want != "" && (err == nil || err.Error() != row.want):
				t.Errorf("err = %v, want %q", err, row.want)
			}
			if row.want != "" {
				var ae *APIError
				if !errors.As(err, &ae) || ae.KubernetesStatus != row.status {
					t.Errorf("err = %#v, want an APIError with KubernetesStatus %v", err, row.status)
				}
				onlySentinels(t, row.name, err, row.sentinel...)
			}
			if got := e.c.Warnings(); strings.Join(got, "\n") != strings.Join(row.warnings, "\n") {
				t.Errorf("warnings = %q, want %q", got, row.warnings)
			}
			noBearerIn(t, row.name, e.c, err, leakMarkers...)
		})
	}

	// Every word of the Status is the server's, with the echo withheld.
	t.Run("each word of the Status is kept", func(t *testing.T) {
		e := newEchoCluster(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write(statusEchoing(http.StatusConflict, r.Header.Get("Authorization")))
		})
		_, err := e.c.ListNamespaces(t.Context(), "")
		var ae *APIError
		if !errors.As(err, &ae) || ae.Status.Details == nil || len(ae.Status.Details.Causes) != 1 {
			t.Fatalf("err = %#v, want an APIError with one cause", err)
		}
		st, d, c := ae.Status, ae.Status.Details, ae.Status.Details.Causes[0]
		want := "echo " + echoWithheld
		for name, got := range map[string]string{
			"status": st.Status.Status, "message": st.Message, "reason": st.Reason,
			"details.name": d.Name, "details.group": d.Group, "details.kind": d.Kind,
			"cause.reason": c.Type, "cause.message": c.Message, "cause.field": c.Field,
		} {
			w := want
			if name == "status" {
				w = "Failure " + echoWithheld
			}
			if got != w {
				t.Errorf("%s = %q, want %q", name, got, w)
			}
		}
		noBearerIn(t, "each word", e.c, err, leakMarkers...)
	})
}

// mintInTurn is a tokenFunc that mints values one after another, the last
// one from then on.
func mintInTurn(values ...string) tokenFunc {
	var mu sync.Mutex
	n := 0
	return func(context.Context) (*auth.Token, error) {
		mu.Lock()
		defer mu.Unlock()
		v := values[min(n, len(values)-1)]
		n++
		return &auth.Token{Value: v, Type: "Bearer"}, nil
	}
}

// TestABearerA401DroppedIsWithheldToo: a 401 drops the call's token and the
// call is sent once more with a new one. A server that echoes both, the
// dropped one in the first answer's warning and both in the second answer's
// Status, hands back neither.
func TestABearerA401DroppedIsWithheldToo(t *testing.T) {
	first, second := "LEAK-BEARER-first-"+fedHexID, "LEAK-BEARER-second-"+fedHexID
	var mu sync.Mutex
	var seen []string
	srv := quietTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Header.Get("Authorization"))
		all := strings.Join(seen, " and ")
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.Header().Add("Warning", `299 - "echo `+all+`"`)
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Unauthorized","code":401,"message":"echo `+all+`"}`)
	}))
	ep, err := ParseEndpoint(srv.Listener.Addr().String(), "", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}))
	if err != nil {
		t.Fatal(err)
	}
	c, err := newClient(Config{Endpoint: ep, Credential: Credential{Email: loopbackEmail}, Identity: Writer}, mintInTurn(first, second))
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.ListNamespaces(t.Context(), "")
	mu.Lock()
	got := strings.Join(seen, ", ")
	mu.Unlock()
	if want := "Bearer " + first + ", Bearer " + second; got != want {
		t.Fatalf("the server saw %q, want %q", got, want)
	}
	both := "echo " + echoWithheld + " and " + echoWithheld
	if want := "kube: GET /api/v1/namespaces: 401 Unauthorized: " + both; err == nil || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}
	onlySentinels(t, "a second 401", err, "tkube.ErrUnauthorized")
	if w := c.Warnings(); strings.Join(w, "\n") != "echo "+echoWithheld+"\n"+both {
		t.Errorf("warnings = %q", w)
	}
	noBearerIn(t, "a second 401", c, err, append([]string{first, second}, leakMarkers...)...)
}

// TestWarningsThatDifferOnlyInTheBearerAreOne: the client keeps each distinct
// warning text once, as it reads with the bearer withheld, so a server that
// repeats one warning echoing whichever bearer the request carried, before
// and after a 401's re-mint, leaves one warning, not one per bearer.
func TestWarningsThatDifferOnlyInTheBearerAreOne(t *testing.T) {
	first, second := "LEAK-BEARER-first-"+fedHexID, "LEAK-BEARER-second-"+fedHexID
	var mu sync.Mutex
	var seen []string
	srv := quietTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Header.Get("Authorization"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.Header().Add("Warning", `299 - "echo `+r.Header.Get("Authorization")+`"`)
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Unauthorized","code":401,"message":"no"}`)
	}))
	ep, err := ParseEndpoint(srv.Listener.Addr().String(), "", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}))
	if err != nil {
		t.Fatal(err)
	}
	c, err := newClient(Config{Endpoint: ep, Credential: Credential{Email: loopbackEmail}, Identity: Writer}, mintInTurn(first, second))
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.ListNamespaces(t.Context(), "")
	mu.Lock()
	got := strings.Join(seen, ", ")
	mu.Unlock()
	if want := "Bearer " + first + ", Bearer " + second; got != want {
		t.Fatalf("the server saw %q, want %q", got, want)
	}
	if want := "kube: GET /api/v1/namespaces: 401 Unauthorized: no"; err == nil || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}
	onlySentinels(t, "a second 401", err, "tkube.ErrUnauthorized")
	if w := c.Warnings(); strings.Join(w, "\n") != "echo "+echoWithheld {
		t.Errorf("warnings = %q, want the one %q", w, "echo "+echoWithheld)
	}
	noBearerIn(t, "a second 401", c, err, append([]string{first, second}, leakMarkers...)...)
}

// TestWithheldReplacesEveryEchoOfEveryBearer pins withheld's contract: every
// occurrence of every non-empty bearer in sent is replaced, and an empty one,
// which the client never sends (tokenCache.token refuses an empty token),
// leaves the words as they are rather than putting msgBearerWithheld between
// every byte of them.
func TestWithheldReplacesEveryEchoOfEveryBearer(t *testing.T) {
	const w = msgBearerWithheld
	for _, c := range []struct {
		s    string
		sent []string
		want string
	}{
		{"no echo", []string{"tok-a"}, "no echo"},
		{"no bearer sent", nil, "no bearer sent"},
		{"tok-a, then tok-a", []string{"tok-a"}, w + ", then " + w},
		{"tok-a and tok-b and tok-a", []string{"tok-a", "tok-b"}, w + " and " + w + " and " + w},
		{"an empty one", []string{""}, "an empty one"},
		{"an empty one, then tok-a", []string{"", "tok-a"}, "an empty one, then " + w},
	} {
		if got := withheld(c.s, c.sent); got != c.want {
			t.Errorf("withheld(%q, %q) = %q, want %q", c.s, c.sent, got, c.want)
		}
	}
}
