package keyholder

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/sofmon/farcast/datasphere"
)

type harness struct {
	srv      *Server
	vault    *Vault
	provider *memProvider
	status   http.Handler
	control  http.Handler
	data     http.Handler
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	v := New("prod")
	p := newMemProvider()
	srv, err := NewServer(Config{
		Instance: "prod",
		Vault:    v,
		Stores: func(s datasphere.Scope) (*datasphere.Store, error) {
			return datasphere.NewStore(p, "farcast-test-bucket", s.Keyring())
		},
		Log: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	return &harness{srv: srv, vault: v, provider: p,
		status: srv.StatusHandler(), control: srv.ControlHandler(), data: srv.DataHandler()}
}

func (h *harness) unseal(t *testing.T, generation uint64) {
	t.Helper()
	b := mustBundle(t, "prod", generation)
	if err := h.vault.Unseal(b, IntentOperator); err != nil {
		t.Fatalf("unseal: %v", err)
	}
}

func do(h http.Handler, method, target string, headers map[string]string, body []byte) *httptest.ResponseRecorder {
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}
	req := httptest.NewRequest(method, target, r)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func objHeaders(key, scope string) map[string]string {
	return map[string]string{
		HeaderKey:   base64.StdEncoding.EncodeToString([]byte(key)),
		HeaderScope: scope,
	}
}

// Liveness must never fail because the keyholder is sealed.
//
// Do not "fix" this test by making it accept a 503. A sealed keyholder is
// healthy and waiting for a human; failing liveness restarts it, and every
// restart is another seal — a crash loop that no unseal can ever win.
func TestLivenessNeverFailsWhileSealed(t *testing.T) {
	h := newHarness(t)
	for _, phase := range []string{"fresh", "after hold", "after seal"} {
		if got := do(h.status, "GET", "/livez", nil, nil).Code; got != http.StatusOK {
			t.Fatalf("%s: /livez = %d, want 200", phase, got)
		}
		h.vault.Seal(phase == "after hold", "test")
	}
}

func TestReadinessTracksTheSeal(t *testing.T) {
	h := newHarness(t)
	if got := do(h.status, "GET", "/readyz", nil, nil).Code; got != http.StatusServiceUnavailable {
		t.Errorf("sealed /readyz = %d, want 503", got)
	}
	h.unseal(t, 1)
	if got := do(h.status, "GET", "/readyz", nil, nil).Code; got != http.StatusOK {
		t.Errorf("unsealed /readyz = %d, want 200", got)
	}
	h.vault.Seal(false, "")
	if got := do(h.status, "GET", "/readyz", nil, nil).Code; got != http.StatusServiceUnavailable {
		t.Errorf("resealed /readyz = %d, want 503", got)
	}
}

// The status endpoint answers while sealed and carries no material. It is what
// makes ErrStorageSealed reachable when the data Service has no endpoints.
func TestStateAnswersWhileSealedWithoutMaterial(t *testing.T) {
	h := newHarness(t)
	w := do(h.status, "GET", "/v1/state", nil, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("/v1/state while sealed = %d, want 200", w.Code)
	}
	var st stateResponse
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if st.Phase != string(PhaseRestartSealed) || st.Instance != "prod" {
		t.Errorf("state = %+v", st)
	}
	if len(st.Scopes) != 0 {
		t.Errorf("a sealed keyholder reported scopes: %v", st.Scopes)
	}
}

func TestControlUnsealAndRefusals(t *testing.T) {
	t.Run("happy path", func(t *testing.T) {
		h := newHarness(t)
		w := h.push(t, "prod", 5, IntentOperator)
		if w.Code != http.StatusOK {
			t.Fatalf("unseal = %d: %s", w.Code, w.Body)
		}
		if !h.vault.Ready() {
			t.Error("vault not ready after a successful unseal")
		}
	})

	// The envelope is the only way in: a bare bundle over the same
	// authenticated session must be refused, or every protection the
	// envelope carries becomes optional in practice.
	t.Run("a bare bundle is refused", func(t *testing.T) {
		h := newHarness(t)
		w := doAs(h.control, asOperator, "POST", "/v1/unseal?intent=operator-unseal", nil, marshalBundle(t, "prod", 1))
		if w.Code == http.StatusOK {
			t.Fatal("an unsealed bundle was accepted")
		}
		if h.vault.Ready() {
			t.Fatal("a bare bundle loaded key material")
		}
	})

	// A challenge is single-use, so a captured push cannot be replayed.
	t.Run("a replayed envelope is refused", func(t *testing.T) {
		h := newHarness(t)
		cw := doAs(h.control, asOperator, "GET", SealChallengePath, nil, nil)
		var ch Challenge
		if err := json.Unmarshal(cw.Body.Bytes(), &ch); err != nil {
			t.Fatalf("decode challenge: %v", err)
		}
		sealed, err := SealBundle(marshalBundle(t, "prod", 4), "prod", ch)
		if err != nil {
			t.Fatalf("SealBundle: %v", err)
		}
		hdr := map[string]string{"Content-Type": ContentTypeSealed}
		if w := doAs(h.control, asOperator, "POST", "/v1/unseal?intent=operator-unseal", hdr, sealed); w.Code != http.StatusOK {
			t.Fatalf("first push = %d: %s", w.Code, w.Body)
		}
		h.vault.Seal(false, "")
		if w := doAs(h.control, asOperator, "POST", "/v1/unseal?intent=operator-unseal", hdr, sealed); w.Code == http.StatusOK {
			t.Fatal("a replayed envelope was accepted")
		}
		if h.vault.Ready() {
			t.Fatal("a replay loaded key material")
		}
	})

	t.Run("foreign instance", func(t *testing.T) {
		h := newHarness(t)
		w := h.push(t, "staging", 1, IntentOperator)
		if w.Code != http.StatusConflict || w.Header().Get(HeaderCode) != CodeInstanceMismatch {
			t.Fatalf("= %d/%q, want 409/%s", w.Code, w.Header().Get(HeaderCode), CodeInstanceMismatch)
		}
	})

	t.Run("keeper cannot clear an operator hold", func(t *testing.T) {
		h := newHarness(t)
		h.unseal(t, 1)
		h.vault.Seal(true, "maintenance")
		w := h.pushAs(t, asKeeper, "prod", 2, IntentReseed)
		if w.Code != http.StatusConflict || w.Header().Get(HeaderCode) != CodeOperatorHold {
			t.Fatalf("= %d/%q, want 409/%s", w.Code, w.Header().Get(HeaderCode), CodeOperatorHold)
		}
	})

	// An unseal that does not claim to be a person is not treated as one.
	t.Run("absent intent is the conservative one", func(t *testing.T) {
		h := newHarness(t)
		h.unseal(t, 1)
		h.vault.Seal(true, "maintenance")
		w := h.push(t, "prod", 2, "")
		if w.Header().Get(HeaderCode) != CodeOperatorHold {
			t.Fatalf("an unseal with no stated intent cleared a hold: %d/%q", w.Code, w.Header().Get(HeaderCode))
		}
	})

	t.Run("old generation", func(t *testing.T) {
		h := newHarness(t)
		h.unseal(t, 9)
		w := h.push(t, "prod", 8, IntentOperator)
		if w.Code != http.StatusConflict || w.Header().Get(HeaderCode) != CodeGenerationOld {
			t.Fatalf("= %d/%q, want 409/%s", w.Code, w.Header().Get(HeaderCode), CodeGenerationOld)
		}
	})
}

// The whole data path, through a real Store: real envelope encryption, real
// tokenized names, real provider round trip.
func TestDataRoundTrip(t *testing.T) {
	h := newHarness(t)
	h.unseal(t, 1)
	payload := []byte("application data")

	if w := doAs(h.data, asWeb, "PUT", "/v1/object", objHeaders("app/apps/web/doc", appScopeName), payload); w.Code != http.StatusNoContent {
		t.Fatalf("PUT = %d: %s", w.Code, w.Body)
	}
	w := doAs(h.data, asWeb, "GET", "/v1/object", objHeaders("app/apps/web/doc", appScopeName), nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET = %d: %s", w.Code, w.Body)
	}
	if !bytes.Equal(w.Body.Bytes(), payload) {
		t.Errorf("round trip = %q, want %q", w.Body.Bytes(), payload)
	}

	lw := doAs(h.data, asWeb, "GET", "/v1/list", map[string]string{
		HeaderPrefix: base64.StdEncoding.EncodeToString([]byte("app/apps/web/")),
		HeaderScope:  appScopeName,
	}, nil)
	if lw.Code != http.StatusOK {
		t.Fatalf("LIST = %d: %s", lw.Code, lw.Body)
	}
	var listed struct {
		Keys []string `json:"keys"`
	}
	if err := json.Unmarshal(lw.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(listed.Keys) != 1 || listed.Keys[0] != "app/apps/web/doc" {
		t.Errorf("list = %v, want [app/doc]", listed.Keys)
	}

	if w := doAs(h.data, asWeb, "DELETE", "/v1/object", objHeaders("app/apps/web/doc", appScopeName), nil); w.Code != http.StatusNoContent {
		t.Fatalf("DELETE = %d", w.Code)
	}
	if w := doAs(h.data, asWeb, "GET", "/v1/object", objHeaders("app/apps/web/doc", appScopeName), nil); w.Code != http.StatusNotFound {
		t.Errorf("GET after delete = %d, want 404", w.Code)
	}

	// The cloud saw only tokenized names.
	for name := range h.provider.objects {
		if strings.Contains(name, "app/apps/web/doc") || strings.Contains(name, "doc") {
			t.Errorf("the provider holds a recognizable logical name: %q", name)
		}
	}
}

// Every verb must report a seal as a seal — never as absence, never as a bare
// transport failure.
func TestSealedDataPathReportsSealed(t *testing.T) {
	h := newHarness(t)
	h.unseal(t, 1)
	if w := doAs(h.data, asWeb, "PUT", "/v1/object", objHeaders("app/apps/web/doc", appScopeName), []byte("x")); w.Code != http.StatusNoContent {
		t.Fatalf("setup PUT = %d", w.Code)
	}
	h.vault.Seal(false, "")

	cases := []struct {
		method, target string
		headers        map[string]string
		body           []byte
	}{
		{"GET", "/v1/object", objHeaders("app/apps/web/doc", appScopeName), nil},
		{"PUT", "/v1/object", objHeaders("app/apps/web/doc", appScopeName), []byte("x")},
		{"DELETE", "/v1/object", objHeaders("app/apps/web/doc", appScopeName), nil},
		{"GET", "/v1/list", map[string]string{
			HeaderPrefix: base64.StdEncoding.EncodeToString([]byte("app/apps/web/")), HeaderScope: appScopeName}, nil},
	}
	for _, tc := range cases {
		w := doAs(h.data, asWeb, tc.method, tc.target, tc.headers, tc.body)
		if w.Code != http.StatusServiceUnavailable || w.Header().Get(HeaderCode) != CodeSealed {
			t.Errorf("%s %s = %d/%q, want 503/%s", tc.method, tc.target, w.Code, w.Header().Get(HeaderCode), CodeSealed)
		}
		if w.Header().Get(HeaderCode) == CodeNotFound {
			t.Errorf("%s %s reported a seal as absence — silent data loss by a second route", tc.method, tc.target)
		}
	}
}

// A sealed List must not answer with an empty set and success: an application
// that read "no objects" from a seal could conclude its data is gone.
func TestSealedListIsNotAnEmptySuccess(t *testing.T) {
	h := newHarness(t)
	w := doAs(h.data, asWeb, "GET", "/v1/list", map[string]string{
		HeaderPrefix: base64.StdEncoding.EncodeToString([]byte("app/apps/web/")), HeaderScope: appScopeName}, nil)
	if w.Code == http.StatusOK {
		t.Fatalf("sealed LIST returned 200: %s", w.Body)
	}
	var listed struct {
		Keys []string `json:"keys"`
	}
	if json.Unmarshal(w.Body.Bytes(), &listed) == nil && listed.Keys != nil {
		t.Error("sealed LIST returned a keys array")
	}
}

// A key outside every held scope is refused BEFORE the cloud is reached: the
// keyholder must not turn an out-of-scope request into a billable call, and a
// refusal that touched the provider would leak the attempt to the cloud.
func TestOutOfScopeRefusedBeforeTouchingTheCloud(t *testing.T) {
	h := newHarness(t)
	h.unseal(t, 1)
	h.provider.reset()

	w := doAs(h.data, asWeb, "GET", "/v1/object", objHeaders("system/secret", appScopeName), nil)
	if w.Code != http.StatusForbidden || w.Header().Get(HeaderCode) != CodePermission {
		t.Fatalf("= %d/%q, want 403/%s", w.Code, w.Header().Get(HeaderCode), CodePermission)
	}
	if h.provider.wasTouched() {
		t.Error("an out-of-scope request reached the cloud")
	}
}

// The scope header is required rather than inferred, so that 4.x deriving it
// from the caller's certificate is not a fail-open change.
func TestMissingScopeHeaderIsRefused(t *testing.T) {
	h := newHarness(t)
	h.unseal(t, 1)
	w := doAs(h.data, asWeb, "GET", "/v1/object", map[string]string{
		HeaderKey: base64.StdEncoding.EncodeToString([]byte("app/apps/web/doc"))}, nil)
	if w.Code != http.StatusForbidden {
		t.Fatalf("= %d, want 403 when the scope is not declared", w.Code)
	}
}

func TestDeclaredScopeMustMatchTheKey(t *testing.T) {
	h := newHarness(t)
	h.unseal(t, 1)
	w := doAs(h.data, asWeb, "GET", "/v1/object", objHeaders("app/doc", "not-the-scope"), nil)
	if w.Code != http.StatusForbidden {
		t.Fatalf("= %d, want 403 when the declared scope does not own the key", w.Code)
	}
}

// Logical keys are raw bytes that participate in authentication, so they must
// survive the wire byte-exactly — no Unicode normalization, no path cleaning.
// This is why they ride a base64 header rather than a URL.
func TestExoticKeysRoundTripByteExactly(t *testing.T) {
	h := newHarness(t)
	h.unseal(t, 1)

	keys := []string{
		// NFC and NFD of the same word, written as escapes: literal bytes
		// can be normalized by an editor or a tool, which would collapse
		// them into one key and make this test prove nothing.
		"app/apps/web/caf\u00e9",
		"app/apps/web/cafe\u0301",
		"app/apps/web/a b/c+d&e=f?g#h",   // characters a URL would mangle
		"app/apps/web/../literal",        // ".." is a literal segment here, not traversal
		"app/apps/web/tab\tand\nnewline", // bytes a header could not carry unencoded
		"app/apps/web/\U0001F511",        // outside the BMP
	}
	if keys[0] == keys[1] {
		t.Fatal("guard: the NFC and NFD forms collapsed; this test would prove nothing")
	}
	for _, k := range keys {
		body := []byte("value for " + k)
		if w := doAs(h.data, asWeb, "PUT", "/v1/object", objHeaders(k, appScopeName), body); w.Code != http.StatusNoContent {
			t.Fatalf("PUT %q = %d: %s", k, w.Code, w.Body)
		}
	}
	for _, k := range keys {
		w := doAs(h.data, asWeb, "GET", "/v1/object", objHeaders(k, appScopeName), nil)
		if w.Code != http.StatusOK {
			t.Fatalf("GET %q = %d: %s", k, w.Code, w.Body)
		}
		if got, want := w.Body.String(), "value for "+k; got != want {
			t.Errorf("GET %q = %q, want %q", k, got, want)
		}
	}
	// NFC and NFD must be distinct objects, not one overwriting the other.
	if len(h.provider.objects) != len(keys) {
		t.Errorf("stored %d objects for %d distinct keys — a key was normalized", len(h.provider.objects), len(keys))
	}
}

// An error body is the easiest place for a logical name to escape into a log.
func TestErrorsNeverQuoteTheLogicalKey(t *testing.T) {
	h := newHarness(t)
	h.unseal(t, 1)
	secret := "app/apps/web/very-distinctive-object-name"

	w := doAs(h.data, asWeb, "GET", "/v1/object", objHeaders(secret, appScopeName), nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("= %d, want 404", w.Code)
	}
	if strings.Contains(w.Body.String(), "very-distinctive") {
		t.Errorf("the error body quoted the logical key: %s", w.Body)
	}

	sealedResp := doAs(h.data, asWeb, "GET", "/v1/object", objHeaders("system/"+secret, appScopeName), nil)
	if strings.Contains(sealedResp.Body.String(), "very-distinctive") {
		t.Errorf("the refusal quoted the logical key: %s", sealedResp.Body)
	}
}

func TestOversizeObjectIsRefused(t *testing.T) {
	h := newHarness(t)
	h.srv.max = 32
	h.unseal(t, 1)
	w := doAs(h.data, asWeb, "PUT", "/v1/object", objHeaders("app/apps/web/big", appScopeName), bytes.Repeat([]byte("x"), 64))
	if w.Code != http.StatusRequestEntityTooLarge || w.Header().Get(HeaderCode) != CodeTooLarge {
		t.Fatalf("= %d/%q, want 413/%s", w.Code, w.Header().Get(HeaderCode), CodeTooLarge)
	}
}

func marshalBundle(t *testing.T, instance string, generation uint64) []byte {
	t.Helper()
	out, err := mustBundle(t, instance, generation).Marshal()
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	return out
}

// push performs a real unseal: fetch the single-use challenge, seal the bundle
// to this process, and post it. Tests go through the same path an operator
// does, so nothing is proved against a shortcut that production cannot take.
func (h *harness) push(t *testing.T, instance string, generation uint64, intent Intent) *httptest.ResponseRecorder {
	t.Helper()
	return h.pushAs(t, asOperator, instance, generation, intent)
}

// pushAs is push made by a named caller. The control surface decides what a
// caller may claim from the leaf it presents, so who pushes is part of the
// test, not a detail of it.
func (h *harness) pushAs(t *testing.T, uri, instance string, generation uint64, intent Intent) *httptest.ResponseRecorder {
	t.Helper()
	return h.pushRawAs(t, uri, marshalBundle(t, instance, generation), intent)
}

// pushBundleAs pushes a given bundle, so a test can push the same keys twice,
// or a keyring that has moved on.
func (h *harness) pushBundleAs(t *testing.T, uri string, b *datasphere.Bundle, intent Intent) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := b.Marshal()
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	return h.pushRawAs(t, uri, raw, intent)
}

func (h *harness) pushRawAs(t *testing.T, uri string, raw []byte, intent Intent) *httptest.ResponseRecorder {
	t.Helper()
	cw := doAs(h.control, uri, "GET", SealChallengePath, nil, nil)
	if cw.Code != http.StatusOK {
		t.Fatalf("challenge = %d: %s", cw.Code, cw.Body)
	}
	var ch Challenge
	if err := json.Unmarshal(cw.Body.Bytes(), &ch); err != nil {
		t.Fatalf("decode challenge: %v", err)
	}
	sealed, err := SealBundle(raw, h.srv.cfg.Instance, ch)
	if err != nil {
		t.Fatalf("SealBundle: %v", err)
	}
	// A keeper's leaf binds the bundle it was enrolled with; this one was
	// enrolled with the bundle it pushes. Tests of the binding itself use
	// pushWithLeaf.
	leaf := []string{uri}
	if strings.Contains(uri, "/keeper/") {
		leaf = append(leaf, KeeperBundleURIPrefix+KeeperBundleDigest(raw))
	}
	return h.pushWithLeaf(t, leaf, sealed, "/v1/unseal?intent="+string(intent))
}

// pushWithLeaf posts a sealed bundle as a caller whose leaf carries exactly
// these URIs.
func (h *harness) pushWithLeaf(t *testing.T, uris []string, sealed []byte, target string) *httptest.ResponseRecorder {
	t.Helper()
	return doAsLeaf(h.control, uris, "POST", target, map[string]string{"Content-Type": ContentTypeSealed}, sealed)
}

// sealFor answers a fresh challenge with a payload, as uri.
func (h *harness) sealFor(t *testing.T, uri string, raw []byte) []byte {
	t.Helper()
	cw := doAs(h.control, uri, "GET", SealChallengePath, nil, nil)
	if cw.Code != http.StatusOK {
		t.Fatalf("challenge = %d: %s", cw.Code, cw.Body)
	}
	var ch Challenge
	if err := json.Unmarshal(cw.Body.Bytes(), &ch); err != nil {
		t.Fatalf("decode challenge: %v", err)
	}
	sealed, err := SealBundle(raw, h.srv.cfg.Instance, ch)
	if err != nil {
		t.Fatalf("SealBundle: %v", err)
	}
	return sealed
}

// safeMessage is the guard that stops a logical name escaping in an error
// body. No error in the code today embeds a key, so this pins the guard
// directly — otherwise the protection is unfalsifiable and the first error
// that does embed one would leak it silently.
func TestSafeMessageReducesToTheSentinel(t *testing.T) {
	name := "app/very-distinctive-object-name"
	cases := []error{
		fmt.Errorf("reading %q: %w", name, datasphere.ErrObjectNotFound),
		fmt.Errorf("%w: while resolving %s", ErrOutOfScope, name),
		fmt.Errorf("%w: object %s", datasphere.ErrIntegrity, name),
		fmt.Errorf("%w: key %s", datasphere.ErrInvalidKey, name),
	}
	for _, err := range cases {
		got := safeMessage(err)
		if strings.Contains(got, "very-distinctive") {
			t.Errorf("safeMessage(%v) leaked the logical key: %q", err, got)
		}
		if got == "" {
			t.Errorf("safeMessage(%v) said nothing; a caller still needs the classification", err)
		}
	}
	// An error matching no sentinel must not be echoed either.
	if got := safeMessage(errors.New("unexpected: " + name)); strings.Contains(got, "very-distinctive") {
		t.Errorf("safeMessage leaked an unclassified error: %q", got)
	}
}

// The application data path may read a secret and may not create or destroy
// one.
//
// This is not isolation and must not be read as isolation: the path
// authenticates the server only, and every application in the instance
// declares the same scope, so the keyholder cannot tell whose secret this is.
// What it can enforce is that no application plants a credential for a
// neighbour to pick up, or deletes one to force a fallback.
func TestSecretsAreReadOnlyOnTheDataPath(t *testing.T) {
	h := newHarness(t)
	h.unseal(t, 1)

	// The application's OWN secret, so the refusal below is the read-only
	// rule and not the ownership rule that resolve applies first.
	const key = "app/secrets/web/DB_PASSWORD"

	for _, tc := range []struct {
		method string
		body   []byte
	}{
		{"PUT", []byte("planted")},
		{"DELETE", nil},
	} {
		w := doAs(h.data, asWeb, tc.method, "/v1/object", objHeaders(key, appScopeName), tc.body)
		if w.Code != http.StatusForbidden {
			t.Errorf("%s = %d, want 403", tc.method, w.Code)
		}
		if got := w.Header().Get(HeaderCode); got != CodePermission {
			t.Errorf("%s code = %q, want %q", tc.method, got, CodePermission)
		}
	}

	// Ordinary application storage is untouched by the rule.
	if w := doAs(h.data, asWeb, "PUT", "/v1/object", objHeaders("app/apps/web/reports/q3.csv", appScopeName), []byte("data")); w.Code != http.StatusNoContent {
		t.Errorf("writing ordinary storage = %d, want 204", w.Code)
	}
	if w := doAs(h.data, asWeb, "DELETE", "/v1/object", objHeaders("app/apps/web/reports/q3.csv", appScopeName), nil); w.Code != http.StatusNoContent {
		t.Errorf("deleting ordinary storage = %d, want 204", w.Code)
	}
}

// Listing is deliberately not refused: the parent prefix is listable, so a
// refusal would prevent nothing and would imply an enumeration boundary that
// does not exist. Asserted so that "hardening" it later is a deliberate act
// with ADR 0017 reopened, not a quiet one.
func TestSecretListingIsNotRefused(t *testing.T) {
	h := newHarness(t)
	h.unseal(t, 1)

	headers := map[string]string{
		HeaderPrefix: base64.StdEncoding.EncodeToString([]byte("app/apps/web/secrets/")),
		HeaderScope:  appScopeName,
	}
	if w := doAs(h.data, asWeb, "GET", "/v1/list", headers, nil); w.Code != http.StatusOK {
		t.Errorf("listing its own secrets subtree = %d, want 200", w.Code)
	}
}

// The boot label is the keeper fleet's reconciliation primitive, and it is
// disclosed only where the peer is authenticated.
//
// The status endpoint has to answer while sealed and is reachable by whatever
// can route to the port — the kubelet probes it — so how many times this
// instance has restarted does not belong there.
func TestBootLabelIsControlSurfaceOnly(t *testing.T) {
	h := newHarness(t)

	var public struct {
		Boot string `json:"boot"`
	}
	mustJSON(t, do(h.status, "GET", "/v1/state", nil, nil), &public)
	if public.Boot != "" {
		t.Errorf("the unauthenticated status endpoint disclosed a boot label: %q", public.Boot)
	}

	var control struct {
		Boot string `json:"boot"`
	}
	mustJSON(t, doAs(h.control, asOperator, "GET", "/v1/state", nil, nil), &control)
	if control.Boot == "" {
		t.Fatal("the control surface reported no boot label; a keeper cannot record which process it seeded")
	}
	if len(control.Boot) != bootIDLen*2 {
		t.Errorf("boot = %q, want %d hex characters", control.Boot, bootIDLen*2)
	}

	// It rides every control response, because the push response is what a
	// keeper has in hand when it writes its ledger entry.
	h.unseal(t, 1)
	var afterUnseal struct {
		Boot string `json:"boot"`
	}
	mustJSON(t, doAs(h.control, asOperator, "GET", "/v1/state", nil, nil), &afterUnseal)
	if afterUnseal.Boot != control.Boot {
		t.Errorf("the boot label changed within one process: %q then %q", control.Boot, afterUnseal.Boot)
	}
}

// The node a replica runs on is topology, and it is disclosed only where the
// peer is authenticated, for the same reason the boot label is.
func TestNodeIsControlSurfaceOnly(t *testing.T) {
	h := newHarness(t)
	h.srv.cfg.Node = "n-test"
	h.status, h.control = h.srv.StatusHandler(), h.srv.ControlHandler()

	var public map[string]any
	mustJSON(t, do(h.status, "GET", "/v1/state", nil, nil), &public)
	if v, present := public["node"]; present {
		t.Errorf("the unauthenticated status endpoint disclosed the node: %v", v)
	}

	var control struct {
		Node string `json:"node"`
	}
	mustJSON(t, doAs(h.control, asOperator, "GET", "/v1/state", nil, nil), &control)
	if control.Node != "n-test" {
		t.Errorf("control node = %q, want n-test", control.Node)
	}
}

// The node rides every control response, not only GET /v1/state: a caller of
// unseal or seal has that body in hand and nothing else.
func TestNodeRidesEveryControlResponse(t *testing.T) {
	h := newHarness(t)
	h.srv.cfg.Node = "n-test"
	h.control = h.srv.ControlHandler()

	type body struct {
		Node string `json:"node"`
	}
	check := func(what string, w *httptest.ResponseRecorder) {
		t.Helper()
		if w.Code != http.StatusOK {
			t.Fatalf("%s = %d: %s", what, w.Code, w.Body.String())
		}
		var b body
		mustJSON(t, w, &b)
		if b.Node != "n-test" {
			t.Errorf("%s answered node %q, want n-test", what, b.Node)
		}
	}
	check("unseal", h.push(t, "prod", 1, IntentOperator))
	check("pin", doAs(h.control, asOperator, "POST", PinPath, map[string]string{"Content-Type": ContentTypePin},
		[]byte(`{"version":1,"require":["00000000000000aa"],"retired":[]}`)))
	check("seal", doAs(h.control, asOperator, "POST", "/v1/seal", nil, nil))
	check("release-hold", doAs(h.control, asOperator, "POST", "/v1/release-hold", nil, nil))

	// An absent node is omitted, not sent as "".
	h.srv.cfg.Node = ""
	var raw map[string]any
	mustJSON(t, doAs(h.control, asOperator, "GET", "/v1/state", nil, nil), &raw)
	if _, present := raw["node"]; present {
		t.Errorf("an empty node was sent: %v", raw["node"])
	}
}

// Two processes are two labels. Without that, "reseeded twice" and "restarted
// twice" are indistinguishable in a ledger, and the audit ADR 0008 relies on
// cannot be performed.
func TestEachProcessGetsItsOwnBootLabel(t *testing.T) {
	seen := map[string]bool{}
	for range 8 {
		b := New("prod").State().Boot
		if b == "" {
			t.Fatal("a vault minted an empty boot label")
		}
		if seen[b] {
			t.Fatalf("two vaults share the boot label %q", b)
		}
		seen[b] = true
	}
}

// mustJSON decodes a recorded response body or fails the test.
func mustJSON(t *testing.T, w *httptest.ResponseRecorder, out any) {
	t.Helper()
	if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
		t.Fatalf("decode %q: %v", w.Body.String(), err)
	}
}

// Identities the data-path tests act as. Every leaf has already been verified
// by the listener by the time a handler runs, so a test supplies only what the
// handler reads: the URI on the peer certificate.
// The two applications the fixture bundle carries, and what their keys and
// scope names look like.
const (
	appScopeName = "app-apps-web"
	apiScopeName = "app-apps-api"
	webSecret    = "app/apps/web/secrets/DB"
	apiSecret    = "app/apps/api/secrets/DB"
)

// scopeOf names the scope a fixture key belongs to.
func scopeOf(key string) string {
	if strings.HasPrefix(key, "app/apps/api/") {
		return apiScopeName
	}
	return appScopeName
}

const (
	asWeb      = "farcast://prod/app/apps/web"
	asAPI      = "farcast://prod/app/apps/api"
	asOperator = "farcast://prod/operator"
	asDevice   = "farcast://prod/device/tablet"
	asKeeper   = "farcast://prod/keeper/laptop"
	asAllThing = "farcast://prod/system/allthing"
)

// doAs is do with a client identity on the connection. An empty uri is a
// request that arrived with no peer certificate at all.
func doAs(h http.Handler, uri, method, target string, headers map[string]string, body []byte) *httptest.ResponseRecorder {
	var uris []string
	if uri != "" {
		uris = []string{uri}
	}
	return doAsLeaf(h, uris, method, target, headers, body)
}

// doAsLeaf is doAs with a leaf carrying every URI given, in order.
func doAsLeaf(h http.Handler, uris []string, method, target string, headers map[string]string, body []byte) *httptest.ResponseRecorder {
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}
	req := httptest.NewRequest(method, target, r)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if len(uris) > 0 {
		cert := &x509.Certificate{}
		for _, uri := range uris {
			u, err := url.Parse(uri)
			if err != nil {
				panic(err)
			}
			cert.URIs = append(cert.URIs, u)
		}
		req.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{cert}}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

// The shapes the keyholder parses are fatline/identity's; the modules mirror
// and do not import, so the same vectors live in both test files.
func TestParseIdentityMirrorsFatline(t *testing.T) {
	for uri, want := range map[string]Identity{
		"farcast://prod/operator":      {Role: RoleOperator, Instance: "prod"},
		"farcast://prod/keeper/laptop": {Role: RoleKeeper, Instance: "prod", Name: "laptop"},
		"farcast://prod/device/tablet": {Role: RoleDevice, Instance: "prod", Name: "tablet"},
		"farcast://prod/app/shop/api":  {Role: RoleApp, Instance: "prod", Namespace: "shop", Name: "api"},
		// The one component. The set is closed: see the refusals below.
		"farcast://prod/system/allthing": {Role: RoleSystem, Instance: "prod", Name: "allthing"},
	} {
		got, err := ParseIdentity(uri, "prod")
		if err != nil {
			t.Errorf("ParseIdentity(%q): %v", uri, err)
			continue
		}
		if got != want {
			t.Errorf("ParseIdentity(%q) = %+v, want %+v", uri, got, want)
		}
	}
	for _, bad := range []string{
		"", "farcast://staging/operator", "farcast://prod/keeper/", "farcast://prod/device",
		"farcast://prod/app/api", "farcast://prod/app//api", "farcast://prod/admin",
		"https://prod/operator", "farcast://prodx/operator", "farcast://prod/OPERATOR",
		// A component nobody declared is no identity at all, however plausible
		// its name.
		"farcast://prod/system", "farcast://prod/system/", "farcast://prod/system/shrike",
		"farcast://prod/system/allthing/", "farcast://prod/system/allthing/x",
		"farcast://prod/system/AllThing", "farcast://staging/system/allthing",
	} {
		if _, err := ParseIdentity(bad, "prod"); err == nil {
			t.Errorf("ParseIdentity(%q) accepted", bad)
		}
	}
}

// A data leaf never pushes; a keeper leaf never reads (ADR 0018 decision 2).
func TestAllowDataAdmitsEveryoneButKeepers(t *testing.T) {
	allow := AllowData("prod")
	for _, uri := range []string{asOperator, asDevice, asWeb, asAllThing} {
		if !allow(uri) {
			t.Errorf("AllowData refused %q", uri)
		}
	}
	for _, uri := range []string{asKeeper, "", "farcast://staging/operator", "farcast://prod/app/web", "farcast://prod/system/shrike"} {
		if allow(uri) {
			t.Errorf("AllowData admitted %q", uri)
		}
	}
	// And the control surface is the mirror image: a data leaf never pushes.
	for _, uri := range []string{asDevice, asWeb, asAllThing} {
		if AllowPusher("prod")(uri) {
			t.Errorf("AllowPusher admitted the data leaf %q to the control surface", uri)
		}
	}
}

// An application reaches its OWN scope. This is where the separation stops
// being a rule the keyholder enforces and starts being the keys themselves
// (ADR 0018 decision 5).
func TestMayReach(t *testing.T) {
	web, _ := ParseIdentity(asWeb, "prod")
	api, _ := ParseIdentity(asAPI, "prod")
	op, _ := ParseIdentity(asOperator, "prod")
	dev, _ := ParseIdentity(asDevice, "prod")
	keeper, _ := ParseIdentity(asKeeper, "prod")

	if !web.MayReach(appScopeName) {
		t.Errorf("web cannot reach its own scope %q", appScopeName)
	}
	for _, other := range []string{"app-apps-api", "app-other-web", "ops", "app"} {
		if web.MayReach(other) {
			t.Errorf("web reached %q, which is not its own", other)
		}
	}
	if api.MayReach(appScopeName) {
		t.Error("api reached web's scope")
	}
	all, _ := ParseIdentity(asAllThing, "prod")
	allScope := datasphere.SystemScopeName(datasphere.AllThing)
	for _, scope := range []string{"ops", "systems", appScopeName, apiScopeName} {
		if !op.MayReach(scope) || !dev.MayReach(scope) {
			t.Errorf("the operator and a device both reach %q", scope)
		}
		if all.MayReach(scope) {
			t.Errorf("AllThing reached %q, which is not its own", scope)
		}
	}
	if !all.MayReach(allScope) {
		t.Errorf("AllThing cannot reach its own scope %q", allScope)
	}
	// A component's scope is its own and the operator's. The second name is one
	// nobody has minted yet: it is refused to a device all the same, so adding
	// a component does not depend on somebody remembering this rule.
	for _, scope := range []string{allScope, datasphere.SystemScopeName("later")} {
		if !op.MayReach(scope) {
			t.Errorf("the operator cannot reach %q", scope)
		}
		for name, id := range map[string]Identity{"a device": dev, "an application": web, "a keeper": keeper} {
			if id.MayReach(scope) {
				t.Errorf("%s reached %q, a component's own", name, scope)
			}
		}
	}
	if all.MayReach(datasphere.SystemScopeName("later")) {
		t.Error("AllThing reached another component's scope")
	}
	if keeper.MayReach(appScopeName) {
		t.Error("a keeper reaches storage")
	}
	// A namespace and name too long to compose a scope name reach nothing —
	// the mint would have failed too, so there is nothing there to reach.
	long, _ := ParseIdentity("farcast://prod/app/"+strings.Repeat("n", 40)+"/"+strings.Repeat("a", 40), "prod")
	if long.MayReach("anything") {
		t.Error("an uncomposable identity reached a scope")
	}
}

// The boundary ADR 0017 said the path could not hold, held — and now it is the
// keys rather than a rule: web's scope is not api's, so nothing web presents
// reaches anything of api's, secret or not.
func TestAnApplicationReachesItsOwnScopeAndNobodyElses(t *testing.T) {
	h := newHarness(t)
	h.unseal(t, 1)

	// The operator provisions both, through the data path, which it may do
	// because the path can tell it is the operator.
	for _, k := range []string{webSecret, apiSecret} {
		scope := scopeOf(k)
		if w := doAs(h.data, asOperator, "PUT", "/v1/object", objHeaders(k, scope), []byte("s3cret")); w.Code != http.StatusNoContent {
			t.Fatalf("operator PUT %s = %d, want 204", k, w.Code)
		}
	}

	if w := doAs(h.data, asWeb, "GET", "/v1/object", objHeaders(webSecret, appScopeName), nil); w.Code != http.StatusOK {
		t.Errorf("web reading its own secret = %d, want 200", w.Code)
	}
	w := doAs(h.data, asWeb, "GET", "/v1/object", objHeaders(apiSecret, apiScopeName), nil)
	if w.Code != http.StatusForbidden || w.Header().Get(HeaderCode) != CodePermission {
		t.Errorf("web reading api's secret = %d %q, want 403 permission", w.Code, w.Header().Get(HeaderCode))
	}
	if strings.Contains(w.Body.String(), "s3cret") {
		t.Error("a refused read carried the value")
	}
	// Ordinary objects too, which is what decision 5 adds over decision 1:
	// the neighbour boundary is no longer only about secrets.
	if w := doAs(h.data, asOperator, "PUT", "/v1/object", objHeaders("app/apps/api/report", apiScopeName), []byte("data")); w.Code != http.StatusNoContent {
		t.Fatalf("operator PUT api's object = %d", w.Code)
	}
	if w := doAs(h.data, asWeb, "GET", "/v1/object", objHeaders("app/apps/api/report", apiScopeName), nil); w.Code != http.StatusForbidden {
		t.Errorf("web reading api's ordinary object = %d, want 403", w.Code)
	}
	// Its own secrets subtree lists; a neighbour's scope does not.
	own := map[string]string{HeaderPrefix: base64.StdEncoding.EncodeToString([]byte("app/apps/web/secrets/")), HeaderScope: appScopeName}
	if w := doAs(h.data, asWeb, "GET", "/v1/list", own, nil); w.Code != http.StatusOK {
		t.Errorf("web listing its own secrets = %d, want 200", w.Code)
	}
	theirs := map[string]string{HeaderPrefix: base64.StdEncoding.EncodeToString([]byte("app/apps/api/secrets/")), HeaderScope: apiScopeName}
	if w := doAs(h.data, asWeb, "GET", "/v1/list", theirs, nil); w.Code != http.StatusForbidden {
		t.Errorf("web listing api's secrets = %d, want 403", w.Code)
	}
	// A device is the operator's hand and reaches all of them.
	if w := doAs(h.data, asDevice, "GET", "/v1/object", objHeaders(apiSecret, apiScopeName), nil); w.Code != http.StatusOK {
		t.Errorf("a device reading api's secret = %d, want 200", w.Code)
	}
}

// What runs in the instance never creates or destroys a secret; the operator
// and a device can, through the same path. AllThing's own is
// TestAllThingReadsItsSecretsAndNeverWritesOne.
func TestOnlyTheOperatorAndADeviceProvisionSecrets(t *testing.T) {
	h := newHarness(t)
	h.unseal(t, 1)
	const key = "app/apps/web/secrets/TOKEN"
	if w := doAs(h.data, asWeb, "PUT", "/v1/object", objHeaders(key, appScopeName), []byte("x")); w.Code != http.StatusForbidden {
		t.Errorf("app PUT its own secret = %d, want 403", w.Code)
	}
	if w := doAs(h.data, asDevice, "PUT", "/v1/object", objHeaders(key, appScopeName), []byte("x")); w.Code != http.StatusNoContent {
		t.Errorf("device PUT = %d, want 204", w.Code)
	}
	if w := doAs(h.data, asWeb, "DELETE", "/v1/object", objHeaders(key, appScopeName), nil); w.Code != http.StatusForbidden {
		t.Errorf("app DELETE its own secret = %d, want 403", w.Code)
	}
	if w := doAs(h.data, asOperator, "DELETE", "/v1/object", objHeaders(key, appScopeName), nil); w.Code != http.StatusNoContent {
		t.Errorf("operator DELETE = %d, want 204", w.Code)
	}
}

// The handler refuses what the listener would already have refused, so a
// composition root that wired it behind the wrong listener fails closed.
func TestDataPathRefusesKeepersAndTheUnidentified(t *testing.T) {
	h := newHarness(t)
	h.unseal(t, 1)
	for name, uri := range map[string]string{"a keeper": asKeeper, "no identity": ""} {
		w := doAs(h.data, uri, "GET", "/v1/object", objHeaders("app/apps/web/doc", appScopeName), nil)
		if w.Code != http.StatusForbidden || w.Header().Get(HeaderCode) != CodePermission {
			t.Errorf("%s = %d %q, want 403 permission", name, w.Code, w.Header().Get(HeaderCode))
		}
	}
	// Identity is checked before anything else: an unidentified caller does
	// not learn that the keyholder is sealed.
	sealed := newHarness(t)
	if w := doAs(sealed.data, "", "GET", "/v1/object", objHeaders("app/apps/web/doc", appScopeName), nil); w.Header().Get(HeaderCode) == CodeSealed {
		t.Error("an unidentified caller was told the keyholder is sealed")
	}
}

// The scope header stays as a cross-check and is no longer what authorizes.
func TestScopeHeaderIsACrossCheckNotAnAuthorization(t *testing.T) {
	h := newHarness(t)
	h.unseal(t, 1)
	// Right identity, wrong declared scope: refused, as before.
	if w := doAs(h.data, asWeb, "GET", "/v1/object", objHeaders("app/apps/web/doc", "ops"), nil); w.Code != http.StatusForbidden {
		t.Errorf("mismatched scope header = %d, want 403", w.Code)
	}
	// The declared scope cannot widen what the identity may reach: a keeper
	// naming the right scope is still a keeper.
	if w := doAs(h.data, asKeeper, "GET", "/v1/object", objHeaders("app/apps/web/doc", appScopeName), nil); w.Code != http.StatusForbidden {
		t.Errorf("a keeper declaring the scope = %d, want 403", w.Code)
	}
}

// F8, found 2026-10-06. Every control route used to take its authority from
// the request — the intent from the query string, and nothing at all for seal
// and release — so any keeper the listener admitted had the operator's power
// over seal state. These pin that it no longer does.
func TestAKeeperCannotChangeTheSealState(t *testing.T) {
	for _, path := range []string{
		"/v1/seal",
		"/v1/seal?hold=true&reason=keeper-says-so",
		"/v1/release-hold",
	} {
		t.Run(path, func(t *testing.T) {
			h := newHarness(t)
			h.unseal(t, 1)
			h.vault.Seal(true, "operator decision")
			before := h.vault.State()

			w := doAs(h.control, asKeeper, "POST", path, nil, nil)
			if w.Code != http.StatusForbidden || w.Header().Get(HeaderCode) != CodePermission {
				t.Fatalf("a keeper's %s = %d/%q, want 403/%s", path, w.Code, w.Header().Get(HeaderCode), CodePermission)
			}
			after := h.vault.State()
			if after.Phase != before.Phase || after.HoldReason != before.HoldReason {
				t.Errorf("a refused keeper still changed the seal state: %s %q -> %s %q",
					before.Phase, before.HoldReason, after.Phase, after.HoldReason)
			}
		})
	}
	// And the operator still can — a refusal that also stopped the operator
	// would pass the test above for the wrong reason.
	h := newHarness(t)
	h.unseal(t, 1)
	if w := doAs(h.control, asOperator, "POST", "/v1/seal?hold=true&reason=maintenance", nil, nil); w.Code != http.StatusOK {
		t.Fatalf("the operator's hold = %d", w.Code)
	}
	if w := doAs(h.control, asOperator, "POST", "/v1/release-hold", nil, nil); w.Code != http.StatusOK {
		t.Fatalf("the operator's release = %d", w.Code)
	}
	if h.vault.State().Phase == PhaseOperatorHold {
		t.Error("the operator's release did not release the hold")
	}
}

func TestAKeeperCannotClaimToBeAPerson(t *testing.T) {
	for _, intent := range []Intent{IntentOperator, IntentHandOver} {
		t.Run(string(intent), func(t *testing.T) {
			h := newHarness(t)
			h.unseal(t, 1)
			h.vault.Seal(true, "operator decision")

			w := h.pushAs(t, asKeeper, "prod", 2, intent)
			if w.Code != http.StatusForbidden || w.Header().Get(HeaderCode) != CodePermission {
				t.Fatalf("a keeper claiming %q = %d/%q, want 403/%s", intent, w.Code, w.Header().Get(HeaderCode), CodePermission)
			}
			if st := h.vault.State(); st.Phase != PhaseOperatorHold || st.Generation != 1 {
				t.Errorf("a keeper's claim moved the vault: phase %s, generation %d", st.Phase, st.Generation)
			}
		})
	}
}

// A hand-over adds keys to a serving replica and never unseals a sealed one.
// The CLI used to promise that with a state read followed by an
// operator-unseal push; the keyholder now refuses it itself.
func TestAHandOverNeverUnsealsASealedReplica(t *testing.T) {
	t.Run("restart-sealed", func(t *testing.T) {
		h := newHarness(t) // a fresh process is restart-sealed
		w := h.push(t, "prod", 1, IntentHandOver)
		if w.Code != http.StatusConflict || w.Header().Get(HeaderCode) != CodeNotServing {
			t.Fatalf("= %d/%q, want 409/%s", w.Code, w.Header().Get(HeaderCode), CodeNotServing)
		}
		if h.vault.Ready() {
			t.Fatal("a hand-over unsealed a restart-sealed replica")
		}
	})
	t.Run("operator hold", func(t *testing.T) {
		h := newHarness(t)
		h.unseal(t, 1)
		h.vault.Seal(true, "operator decision")
		w := h.push(t, "prod", 2, IntentHandOver)
		if w.Code != http.StatusConflict || w.Header().Get(HeaderCode) != CodeNotServing {
			t.Fatalf("= %d/%q, want 409/%s", w.Code, w.Header().Get(HeaderCode), CodeNotServing)
		}
		if st := h.vault.State(); st.Phase != PhaseOperatorHold || st.HoldReason != "operator decision" {
			t.Fatalf("a hand-over disturbed an operator hold: %s %q", st.Phase, st.HoldReason)
		}
	})
	t.Run("serving", func(t *testing.T) {
		h := newHarness(t)
		k := appKeyring(t, "apps", "web", "api")
		if err := h.vault.Unseal(bundleOf(t, 1, k), IntentOperator); err != nil {
			t.Fatal(err)
		}
		w := h.pushBundleAs(t, asOperator, bundleOf(t, 2, k), IntentHandOver)
		if w.Code != http.StatusOK {
			t.Fatalf("a hand-over to a serving replica = %d: %s", w.Code, w.Body)
		}
		if st := h.vault.State(); st.Phase != PhaseUnsealed || st.Generation != 2 {
			t.Fatalf("after a hand-over: phase %s, generation %d; want unsealed at 2", st.Phase, st.Generation)
		}
	})
}

// Defence in depth: ControlTLS skips its URI check when it is given no allow
// function, so the handler refuses every role but the two it serves.
func TestTheControlSurfaceRefusesEveryOtherCaller(t *testing.T) {
	for _, who := range []string{"", asWeb, asDevice, asAllThing} {
		h := newHarness(t)
		for _, req := range []struct{ method, path string }{
			{"GET", "/v1/state"},
			{"GET", SealChallengePath},
			{"POST", "/v1/unseal?intent=operator-unseal"},
			{"POST", "/v1/seal?hold=true"},
			{"POST", "/v1/release-hold"},
		} {
			w := doAs(h.control, who, req.method, req.path, nil, nil)
			if w.Code != http.StatusForbidden || w.Header().Get(HeaderCode) != CodePermission {
				t.Errorf("caller %q %s %s = %d/%q, want 403/%s", who, req.method, req.path, w.Code, w.Header().Get(HeaderCode), CodePermission)
			}
		}
	}
}

// The rekey gate, a rotation's hand-over and a keeper's staleness check all
// ask "which keys does this replica hold". The generation cannot answer it,
// because every operator unseal advances it whether or not a key changed. The
// KEK IDs per scope, active first, answer it exactly — every one of them, since
// a rotation's first step adds a key without making it active.
func TestHeldKeysAreReportedOnTheControlSurfaceOnly(t *testing.T) {
	h := newHarness(t)
	k := appKeyring(t, "apps", "web", "api")
	if err := h.vault.Unseal(bundleOf(t, 1, k), IntentOperator); err != nil {
		t.Fatalf("unseal: %v", err)
	}

	var public struct {
		Keys map[string][]string `json:"keys"`
	}
	mustJSON(t, do(h.status, "GET", "/v1/state", nil, nil), &public)
	if len(public.Keys) != 0 {
		t.Errorf("the unauthenticated status endpoint disclosed key IDs: %v", public.Keys)
	}

	read := func() map[string][]string {
		t.Helper()
		var control struct {
			Keys map[string][]string `json:"keys"`
		}
		mustJSON(t, doAs(h.control, asKeeper, "GET", "/v1/state", nil, nil), &control)
		return control.Keys
	}
	ids := func(k datasphere.Keyring, scope string) []string {
		for _, sc := range k.Scopes() {
			if sc.Name == scope {
				var out []string
				for _, e := range sc.Keyring().KEKs() {
					out = append(out, e.ID.String())
				}
				return out
			}
		}
		return nil
	}
	got := read()
	for _, sc := range k.Scopes() {
		if !slices.Equal(got[sc.Name], ids(k, sc.Name)) {
			t.Errorf("scope %q reported %v, want %v", sc.Name, got[sc.Name], ids(k, sc.Name))
		}
	}

	// A staged rotation adds a key without activating it: the active ID does
	// not move, and only the full list shows the replica holds the new key.
	rotated, rotations, err := k.RotateScopeKEKs()
	if err != nil {
		t.Fatalf("RotateScopeKEKs: %v", err)
	}
	previous := map[string]datasphere.KeyID{}
	for _, r := range rotations {
		previous[r.Scope] = r.Previous
	}
	staged, err := rotated.WithScopeActive(previous)
	if err != nil {
		t.Fatalf("WithScopeActive: %v", err)
	}
	if err := h.vault.Unseal(bundleOf(t, 2, staged), IntentHandOver); err != nil {
		t.Fatalf("hand-over of the staged keyring: %v", err)
	}
	got = read()
	for _, r := range rotations {
		list := got[r.Scope]
		if len(list) < 2 || list[0] != r.Previous.String() || !slices.Contains(list, r.Active.String()) {
			t.Errorf("staged scope %q reported %v; want the previous key active and the new one held", r.Scope, list)
		}
	}

	// Activation moves the new key to the front.
	if err := h.vault.Unseal(bundleOf(t, 3, rotated), IntentHandOver); err != nil {
		t.Fatalf("hand-over of the rotated keyring: %v", err)
	}
	got = read()
	for _, r := range rotations {
		if list := got[r.Scope]; len(list) == 0 || list[0] != r.Active.String() {
			t.Errorf("after activation scope %q reported %v; want %s active", r.Scope, list, r.Active)
		}
	}

	// A sealed replica holds nothing, so it reports nothing.
	h.vault.Seal(false, "")
	if got := read(); len(got) != 0 {
		t.Errorf("a sealed replica reported key IDs: %v", got)
	}
}

// A keeper re-seeds a replica that restarted. Aimed at one that is serving, a
// re-seed would replace every key it serves with whatever the keeper holds —
// for a lost keeper, the bundle from before every rotation since.
func TestAReseedNeverReplacesAServingReplicasKeys(t *testing.T) {
	h := newHarness(t)
	h.unseal(t, 1)
	before := h.vault.State()

	w := h.pushAs(t, asKeeper, "prod", 9, IntentReseed)
	if w.Code != http.StatusConflict || w.Header().Get(HeaderCode) != CodeAlreadyServing {
		t.Fatalf("a re-seed into a serving replica = %d/%q, want 409/%s", w.Code, w.Header().Get(HeaderCode), CodeAlreadyServing)
	}
	after := h.vault.State()
	if after.Generation != before.Generation || !maps.EqualFunc(after.Keys, before.Keys, slices.Equal) {
		t.Errorf("a refused re-seed still replaced the keys: generation %d -> %d", before.Generation, after.Generation)
	}

	// And the one it is for still works: a replica that restarted.
	h.vault.Seal(false, "")
	if w := h.pushAs(t, asKeeper, "prod", 9, IntentReseed); w.Code != http.StatusOK {
		t.Fatalf("a re-seed into a restart-sealed replica = %d: %s", w.Code, w.Body)
	}
}

// Each request gets its own copy of its scope's keys (see Vault.Scope), and
// wipes it when it ends. The Stores hook is handed that copy — its key slices
// share their backing arrays with the request's — so capturing it there shows
// whether the handler wiped what it held.
func TestEveryDataRouteWipesItsCopyOfTheKeys(t *testing.T) {
	v := New("prod")
	p := newMemProvider()
	var captured []datasphere.Scope
	srv, err := NewServer(Config{
		Instance: "prod",
		Vault:    v,
		Stores: func(s datasphere.Scope) (*datasphere.Store, error) {
			captured = append(captured, s)
			return datasphere.NewStore(p, "farcast-test-bucket", s.Keyring())
		},
		Log: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := v.Unseal(mustBundle(t, "prod", 1), IntentOperator); err != nil {
		t.Fatal(err)
	}
	data := srv.DataHandler()
	const key = "app/apps/web/doc"
	for _, req := range []struct {
		method, path string
		headers      map[string]string
		body         []byte
	}{
		{"PUT", "/v1/object", objHeaders(key, appScopeName), []byte("x")},
		{"GET", "/v1/object", objHeaders(key, appScopeName), nil},
		{"GET", "/v1/list", map[string]string{HeaderPrefix: base64.StdEncoding.EncodeToString([]byte("app/apps/web/")), HeaderScope: appScopeName}, nil},
		{"DELETE", "/v1/object", objHeaders(key, appScopeName), nil},
	} {
		captured = nil
		w := doAs(data, asWeb, req.method, req.path, req.headers, req.body)
		if w.Code/100 != 2 {
			t.Fatalf("%s %s = %d: %s", req.method, req.path, w.Code, w.Body)
		}
		if len(captured) != 1 {
			t.Fatalf("%s %s built %d stores, want 1", req.method, req.path, len(captured))
		}
		if !captured[0].Zeroed() {
			t.Errorf("%s %s returned holding its copy of the keys unwiped", req.method, req.path)
		}
	}
	// And the vault's own keys are untouched by any of it.
	if st := v.State(); st.Phase != PhaseUnsealed || len(st.Keys) == 0 {
		t.Fatalf("the vault after four requests: %s, %d scopes' keys", st.Phase, len(st.Keys))
	}
	again, err := v.Scope(key)
	if err != nil || again.Zeroed() {
		t.Fatalf("the vault's keys were wiped along with a request's: %v", err)
	}
	again.Zero()
}

// Over the real control surface: a push that would take a served key away is
// refused with its own code, changes nothing, and is accepted once the replica
// is sealed deliberately.
func TestAPushThatWouldDropServedKeysIsRefused(t *testing.T) {
	for _, intent := range []Intent{IntentOperator, IntentHandOver} {
		h := newHarness(t)
		k := appKeyring(t, "apps", "web", "api")
		if err := h.vault.Unseal(bundleOf(t, 1, k), IntentOperator); err != nil {
			t.Fatal(err)
		}
		before := maps.Clone(h.vault.State().Keys)
		fewer, err := datasphere.NewBundle("prod", 2, k.Scopes()[:1])
		if err != nil {
			t.Fatal(err)
		}
		w := h.pushBundleAs(t, asOperator, fewer, intent)
		if w.Code != http.StatusConflict || w.Header().Get(HeaderCode) != CodeWouldDrop || !strings.Contains(w.Body.String(), ErrWouldDrop.Error()) {
			t.Fatalf("%s dropping a scope = %d/%q: %s", intent, w.Code, w.Header().Get(HeaderCode), w.Body)
		}
		if st := h.vault.State(); st.Generation != 1 || !maps.EqualFunc(st.Keys, before, slices.Equal) {
			t.Errorf("%s: a refused push changed the replica: generation %d, keys %v", intent, st.Generation, st.Keys)
		}
		if sw := doAs(h.control, asOperator, "POST", "/v1/seal", nil, nil); sw.Code != http.StatusOK {
			t.Fatalf("seal = %d: %s", sw.Code, sw.Body)
		}
		again, _ := datasphere.NewBundle("prod", 3, k.Scopes()[:1])
		if w := h.pushBundleAs(t, asOperator, again, IntentOperator); w.Code != http.StatusOK {
			t.Errorf("after a deliberate seal the push was still refused: %d %s", w.Code, w.Body)
		}
	}
}

// newHarnessWith is newHarness over a given vault, so a test can start a
// replica with a pin as the environment would give it.
func newHarnessWith(t *testing.T, v *Vault) *harness {
	t.Helper()
	h := newHarness(t)
	h.vault = v
	h.srv.cfg.Vault = v
	h.status, h.control, h.data = h.srv.StatusHandler(), h.srv.ControlHandler(), h.srv.DataHandler()
	return h
}

func codeOf(w *httptest.ResponseRecorder) string { return w.Header().Get(HeaderCode) }

// The same vector lives in fatline/identity's tests: the CA there issues the
// digest this package checks, and the modules mirror rather than import.
func TestKeeperBundleDigestMirrorsFatline(t *testing.T) {
	const want = "66f2f344be17652ffb333e89fa3e3306f7efc493f5d77c7d1a663f63c20137d2"
	if got := KeeperBundleDigest([]byte("version: 1\n")); got != want {
		t.Errorf("KeeperBundleDigest = %s, want %s", got, want)
	}
	if KeeperBundleURIPrefix != "urn:farcast:keeper-bundle:sha256:" {
		t.Errorf("prefix = %q", KeeperBundleURIPrefix)
	}
}

// A keeper's leaf names one bundle; the keyholder takes that bundle from it,
// byte for byte, and nothing else. A key ID is a label, so the key pin alone
// would admit keys of a thief's making under the labels it pins.
func TestAKeeperPushesOnlyTheBundleItsLeafBinds(t *testing.T) {
	raw := marshalBundle(t, "prod", 1)
	other := marshalBundle(t, "prod", 1)
	bind := func(b []byte) string { return KeeperBundleURIPrefix + KeeperBundleDigest(b) }
	target := "/v1/unseal?intent=" + string(IntentReseed)

	for name, tc := range map[string]struct {
		leaf []string
		code string
	}{
		"no binding":       {[]string{asKeeper}, CodeKeeperBundle},
		"another bundle":   {[]string{asKeeper, bind(other)}, CodeKeeperBundle},
		"two bindings":     {[]string{asKeeper, bind(raw), bind(other)}, CodePermission},
		"malformed":        {[]string{asKeeper, KeeperBundleURIPrefix + "zz"}, CodePermission},
		"upper-case hex":   {[]string{asKeeper, KeeperBundleURIPrefix + strings.ToUpper(KeeperBundleDigest(raw))}, CodePermission},
		"binding first":    {[]string{bind(raw), asKeeper}, ""},
		"its own bundle":   {[]string{asKeeper, bind(raw)}, ""},
		"operator unbound": {[]string{asOperator}, ""},
	} {
		h := newHarness(t)
		w := h.pushWithLeaf(t, tc.leaf, h.sealFor(t, asKeeper, raw), target)
		if tc.code == "" {
			if w.Code != http.StatusOK {
				t.Errorf("%s: = %d/%q, want 200: %s", name, w.Code, codeOf(w), w.Body)
			}
			continue
		}
		if codeOf(w) != tc.code {
			t.Errorf("%s: = %d/%q, want %q", name, w.Code, codeOf(w), tc.code)
		}
		if !h.vault.State().Sealed() {
			t.Errorf("%s: a refused push unsealed the replica", name)
		}
	}
}

func TestUnsealBelowThePinIsTheOperatorsAlone(t *testing.T) {
	old := appKeyring(t, "apps", "web")
	rotated, _, err := old.RotateScopeKEKs()
	if err != nil {
		t.Fatal(err)
	}
	staleRaw, err := bundleOf(t, 1, old).Marshal()
	if err != nil {
		t.Fatal(err)
	}

	// Refused before the body is read, for everyone who may not make the
	// claim: no body is sent, so a refusal that read one would say bad-request.
	for name, tc := range map[string]struct{ uri, intent string }{
		"keeper":             {asKeeper, string(IntentReseed)},
		"operator reseed":    {asOperator, string(IntentReseed)},
		"operator hand-over": {asOperator, string(IntentHandOver)},
	} {
		h := newHarnessWith(t, NewWithPin("prod", pinOf(t, rotated, true)))
		w := doAs(h.control, tc.uri, "POST", "/v1/unseal?intent="+tc.intent+"&pin="+PinOverride, nil, nil)
		if w.Code != http.StatusForbidden || codeOf(w) != CodePermission {
			t.Errorf("%s below the pin = %d/%q; want 403 permission", name, w.Code, codeOf(w))
		}
	}

	h := newHarnessWith(t, NewWithPin("prod", pinOf(t, rotated, true)))
	if w := doAs(h.control, asOperator, "POST", "/v1/unseal?intent=operator-unseal&pin=please", nil, nil); codeOf(w) != CodeBadRequest {
		t.Errorf("an unknown pin parameter = %d/%q; want bad-request", w.Code, codeOf(w))
	}
	w := h.pushRawAs(t, asOperator, staleRaw, IntentOperator)
	if w.Code != http.StatusConflict || codeOf(w) != CodeBelowPin {
		t.Fatalf("a stale operator unseal = %d/%q; want 409 below-pin", w.Code, codeOf(w))
	}
	w = h.pushWithLeaf(t, []string{asOperator}, h.sealFor(t, asOperator, staleRaw),
		"/v1/unseal?intent=operator-unseal&pin="+PinOverride)
	if w.Code != http.StatusOK {
		t.Fatalf("the operator below the pin = %d/%q: %s", w.Code, codeOf(w), w.Body)
	}
	var st stateResponse
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.Pin == nil || !st.Pin.ServingBelow {
		t.Errorf("the answer does not report serving below the pin: %+v", st.Pin)
	}
}

func TestAnUnreadablePinRefusesAKeeperOnTheWire(t *testing.T) {
	h := newHarnessWith(t, NewWithPin("prod", "{"))
	w := h.pushAs(t, asKeeper, "prod", 1, IntentReseed)
	if w.Code != http.StatusConflict || codeOf(w) != CodePinUnreadable {
		t.Errorf("a re-seed under an unreadable pin = %d/%q; want 409 pin-unreadable", w.Code, codeOf(w))
	}
	if w := h.push(t, "prod", 1, IntentOperator); w.Code != http.StatusOK {
		t.Errorf("the operator under an unreadable pin = %d/%q", w.Code, codeOf(w))
	}
}

func TestThePinRouteIsTheOperatorsAndRaisesLive(t *testing.T) {
	a, b := "00000000000000aa", "00000000000000bb"
	body := []byte(`{"version":1,"require":["` + a + `"],"retired":[]}`)
	asJSON := map[string]string{"Content-Type": ContentTypePin}

	h := newHarness(t)
	for _, uri := range []string{asKeeper, asDevice, ""} {
		if w := doAs(h.control, uri, "POST", PinPath, asJSON, body); w.Code != http.StatusForbidden {
			t.Errorf("%q raising the pin = %d, want 403", uri, w.Code)
		}
	}
	if h.vault.State().Pin.Status != PinAbsent {
		t.Fatal("a refused raise changed the pin")
	}
	for name, tc := range map[string]struct {
		headers map[string]string
		body    []byte
	}{
		"wrong type": {map[string]string{"Content-Type": "text/plain"}, body},
		"empty":      {asJSON, []byte("  ")},
		"invalid":    {asJSON, []byte(`{"version":9}`)},
		"oversize":   {asJSON, bytes.Repeat([]byte(" "), MaxPinBytes+1)},
	} {
		if w := doAs(h.control, asOperator, "POST", PinPath, tc.headers, tc.body); w.Code != http.StatusBadRequest {
			t.Errorf("%s = %d/%q, want 400", name, w.Code, codeOf(w))
		}
	}

	w := doAs(h.control, asOperator, "POST", PinPath, asJSON, body)
	if w.Code != http.StatusOK {
		t.Fatalf("raise = %d: %s", w.Code, w.Body)
	}
	w = doAs(h.control, asOperator, "POST", PinPath, asJSON, []byte(`{"version":1,"require":["`+b+`"],"retired":[]}`))
	var st stateResponse
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.Pin == nil || st.Pin.Status != PinValid || !slices.Equal(st.Pin.Require, []string{a, b}) {
		t.Errorf("a second raise did not union: %+v", st.Pin)
	}
	w = doAs(h.control, asOperator, "POST", PinPath+"?replace=true", asJSON, []byte(`{"version":1,"require":["`+b+`"],"retired":[]}`))
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.Pin == nil || !slices.Equal(st.Pin.Require, []string{b}) {
		t.Errorf("replace did not replace: %+v", st.Pin)
	}
}

// The pin is on the authenticated surface only, beside the keys it names.
func TestThePinIsReportedOnTheControlSurfaceOnly(t *testing.T) {
	h := newHarnessWith(t, NewWithPin("prod", `{"version":1,"require":["00000000000000aa"],"retired":[]}`))
	var ctl, pub map[string]any
	if err := json.Unmarshal(doAs(h.control, asOperator, "GET", "/v1/state", nil, nil).Body.Bytes(), &ctl); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(do(h.status, "GET", "/v1/state", nil, nil).Body.Bytes(), &pub); err != nil {
		t.Fatal(err)
	}
	if _, ok := ctl["pin"]; !ok {
		t.Errorf("the control state carries no pin: %v", ctl)
	}
	if _, ok := pub["pin"]; ok {
		t.Errorf("the unauthenticated state carries the pin: %v", pub)
	}
	// Sealing answers with the pin too, so a caller never reads a seal's
	// answer as "this image has no pin".
	var sealed stateResponse
	if err := json.Unmarshal(doAs(h.control, asOperator, "POST", "/v1/seal", nil, nil).Body.Bytes(), &sealed); err != nil {
		t.Fatal(err)
	}
	if sealed.Pin == nil || sealed.Pin.Status != PinValid {
		t.Errorf("seal answered without the pin: %+v", sealed.Pin)
	}
}

// A refused keeper push is logged by role, never by device name. datasphered's
// log is read on the provider's side, and which devices keep an instance is
// the operator's fact to hold (walk finding 1).
func TestAKeeperBundleRefusalLogsNoDeviceName(t *testing.T) {
	const device = "distinctive-device-name"
	var logs bytes.Buffer
	h := newHarness(t)
	h.srv.log = slog.New(slog.NewTextHandler(&logs, nil))
	keeperURI := "farcast://prod/keeper/" + device
	raw := marshalBundle(t, "prod", 1)
	other := marshalBundle(t, "prod", 1)
	w := h.pushWithLeaf(t, []string{keeperURI, KeeperBundleURIPrefix + KeeperBundleDigest(other)},
		h.sealFor(t, keeperURI, raw), "/v1/unseal?intent="+string(IntentReseed))
	if codeOf(w) != CodeKeeperBundle {
		t.Fatalf("push = %d/%q, want the keeper-bundle refusal", w.Code, codeOf(w))
	}
	out := logs.String()
	if !strings.Contains(out, "keeper bundle refused") || !strings.Contains(out, "role=keeper") {
		t.Errorf("the refusal was not logged by role:\n%s", out)
	}
	if strings.Contains(out, device) {
		t.Errorf("a keeper's device name reached datasphered's log:\n%s", out)
	}
}
