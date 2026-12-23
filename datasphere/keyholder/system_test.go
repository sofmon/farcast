package keyholder

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/sofmon/farcast/datasphere"
	"github.com/sofmon/farcast/fatline/identity"
)

var (
	allThingScope  = datasphere.SystemScopeName(datasphere.AllThing)
	allThingPrefix = datasphere.SystemScopePrefix(datasphere.AllThing)
)

// unsealWithAllThing serves the two applications' scopes and AllThing's.
func (h *harness) unsealWithAllThing(t *testing.T) {
	t.Helper()
	s, err := datasphere.NewSystemScope(datasphere.AllThing)
	if err != nil {
		t.Fatal(err)
	}
	k, err := appKeyring(t, "apps", "web", "api").AddScope(s)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.vault.Unseal(bundleOf(t, 1, k), IntentOperator); err != nil {
		t.Fatal(err)
	}
}

// dataPath is the data listener as datasphered wires it, over real mutual TLS,
// with every leaf from the package that issues them on the operator's machine.
type dataPath struct {
	t   *testing.T
	m   *identity.Material
	url string
}

func serveDataPath(t *testing.T, h *harness) *dataPath {
	t.Helper()
	m, err := identity.Mint("prod")
	if err != nil {
		t.Fatal(err)
	}
	certPEM, keyPEM, err := identity.IssueKeyholderServer(m.CACertPEM, m.CAKeyPEM, "prod")
	if err != nil {
		t.Fatal(err)
	}
	cert, err := LoadTLS(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	pool, err := LoadCAPool(m.CACertPEM)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(h.data)
	srv.TLS = DataTLS(cert, pool, AllowData("prod"))
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return &dataPath{t: t, m: m, url: srv.URL}
}

// as returns a client holding the leaf an issuer made.
func (p *dataPath) as(certPEM, keyPEM []byte, err error) *http.Client {
	p.t.Helper()
	if err != nil {
		p.t.Fatal(err)
	}
	leaf, err := LoadTLS(certPEM, keyPEM)
	if err != nil {
		p.t.Fatal(err)
	}
	return p.with(leaf)
}

// asDevice is a device's client. Nothing issues such a leaf yet (ADR 0018), so
// the instance's CA signs one here.
func (p *dataPath) asDevice() *http.Client {
	p.t.Helper()
	pair, err := tls.X509KeyPair(p.m.CACertPEM, p.m.CAKeyPEM)
	if err != nil {
		p.t.Fatal(err)
	}
	ca := &handshakeCA{cert: pair.Leaf, key: pair.PrivateKey.(*ecdsa.PrivateKey)}
	return p.with(ca.issue(p.t, clientTemplate(identity.DeviceURI("prod", "tablet"))))
}

func (p *dataPath) with(leaf tls.Certificate) *http.Client {
	p.t.Helper()
	pool, err := LoadCAPool(p.m.CACertPEM)
	if err != nil {
		p.t.Fatal(err)
	}
	tr := &http.Transport{TLSClientConfig: &tls.Config{
		RootCAs: pool, MinVersion: tls.VersionTLS13,
		ServerName: identity.KeyholderServerName("prod"), Certificates: []tls.Certificate{leaf},
	}}
	p.t.Cleanup(tr.CloseIdleConnections)
	return &http.Client{Transport: tr}
}

func (p *dataPath) send(c *http.Client, method, path, header, value, scope string, body []byte) (*http.Response, []byte, error) {
	p.t.Helper()
	req, err := http.NewRequestWithContext(p.t.Context(), method, p.url+path, bytes.NewReader(body))
	if err != nil {
		p.t.Fatal(err)
	}
	req.Header.Set(header, base64.StdEncoding.EncodeToString([]byte(value)))
	req.Header.Set(HeaderScope, scope)
	resp, err := c.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	got, err := io.ReadAll(resp.Body)
	if err != nil {
		p.t.Fatal(err)
	}
	return resp, got, nil
}

// ADR 0025 decision 10, end to end: the leaf `farcast ai deploy` issues does
// everything in AllThing's scope and nothing outside it, and of everybody else
// only the operator gets in.
func TestAllThingsScopeOverRealTLS(t *testing.T) {
	h := newHarness(t)
	h.unsealWithAllThing(t)
	p := serveDataPath(t, h)
	ca, caKey := p.m.CACertPEM, p.m.CAKeyPEM

	allThing := p.as(identity.IssueSystemClient(ca, caKey, "prod", identity.AllThing))
	app := p.as(identity.IssueAppClient(ca, caKey, "prod", "apps", "web"))
	operator := p.as(p.m.ClientCertPEM, p.m.ClientKeyPEM, nil)
	device := p.asDevice()

	const key = "system/allthing/work/shop/api/brief/0001"
	secret := []byte("summarise the board minutes")

	if resp, body, err := p.send(allThing, "PUT", "/v1/object", HeaderKey, key, allThingScope, secret); err != nil || resp.StatusCode != http.StatusNoContent {
		t.Fatalf("AllThing writing its own work: %v %v %s", resp, err, body)
	}
	if resp, body, err := p.send(allThing, "GET", "/v1/object", HeaderKey, key, allThingScope, nil); err != nil || resp.StatusCode != http.StatusOK || !bytes.Equal(body, secret) {
		t.Fatalf("AllThing reading it back: %v %v %s", resp, err, body)
	}
	list := func(c *http.Client) []string {
		t.Helper()
		resp, body, err := p.send(c, "GET", "/v1/list", HeaderPrefix, allThingPrefix, allThingScope, nil)
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("listing the scope: %v %v %s", resp, err, body)
		}
		var out struct {
			Keys []string `json:"keys"`
		}
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatal(err)
		}
		return out.Keys
	}
	if got := list(allThing); !slices.Equal(got, []string{key}) {
		t.Errorf("AllThing lists %q", got)
	}
	if got := list(operator); !slices.Equal(got, []string{key}) {
		t.Errorf("the operator lists %q", got)
	}

	// An object of a neighbour's, so that a refusal below is not merely an
	// absence.
	if resp, _, err := p.send(app, "PUT", "/v1/object", HeaderKey, "app/apps/web/doc", appScopeName, secret); err != nil || resp.StatusCode != http.StatusNoContent {
		t.Fatalf("setup: %v %v", resp, err)
	}

	h.provider.reset()
	for _, tc := range []struct {
		name       string
		who        *http.Client
		key, scope string
	}{
		{"AllThing in the master key space", allThing, "operator/notes", allThingScope},
		{"AllThing beside its own scope", allThing, "system/note", allThingScope},
		{"AllThing in an application's scope", allThing, "app/apps/web/doc", appScopeName},
		{"AllThing there under its own scope's name", allThing, "app/apps/web/doc", allThingScope},
		{"a device in AllThing's scope", device, key, allThingScope},
		{"an application in AllThing's scope", app, key, allThingScope},
		{"an application there under its own scope's name", app, key, appScopeName},
	} {
		for _, call := range []struct{ method, path, header, value string }{
			{"GET", "/v1/object", HeaderKey, tc.key},
			{"PUT", "/v1/object", HeaderKey, tc.key},
			{"DELETE", "/v1/object", HeaderKey, tc.key},
			{"GET", "/v1/list", HeaderPrefix, tc.key[:strings.LastIndex(tc.key, "/")+1]},
		} {
			resp, body, err := p.send(tc.who, call.method, call.path, call.header, call.value, tc.scope, []byte("x"))
			if err != nil {
				t.Fatalf("%s, %s %s: %v; the listener admits this leaf and the handler refuses it", tc.name, call.method, call.path, err)
			}
			if resp.StatusCode != http.StatusForbidden || resp.Header.Get(HeaderCode) != CodePermission {
				t.Errorf("%s, %s %s = %d %q, want 403 %s", tc.name, call.method, call.path, resp.StatusCode, resp.Header.Get(HeaderCode), CodePermission)
			}
			if bytes.Contains(body, secret) || strings.Contains(string(body), "brief") {
				t.Errorf("%s, %s %s: the refusal says too much: %s", tc.name, call.method, call.path, body)
			}
		}
	}
	if h.provider.wasTouched() {
		t.Error("a refused call reached the cloud")
	}
	// A device is refused there and nowhere else.
	if resp, _, err := p.send(device, "GET", "/v1/object", HeaderKey, "app/apps/web/doc", appScopeName, nil); err != nil || resp.StatusCode != http.StatusOK {
		t.Errorf("a device reading an application's object: %v %v", resp, err)
	}

	// The issuer signs any component's name; the listener takes one.
	other := p.as(identity.IssueSystemClient(ca, caKey, "prod", "shrike"))
	if resp, _, err := p.send(other, "GET", "/v1/object", HeaderKey, key, allThingScope, nil); err == nil {
		t.Errorf("a component nobody declared reached the handler: %d", resp.StatusCode)
	}

	if resp, _, err := p.send(allThing, "DELETE", "/v1/object", HeaderKey, key, allThingScope, nil); err != nil || resp.StatusCode != http.StatusNoContent {
		t.Fatalf("AllThing deleting its work: %v %v", resp, err)
	}
	if got := list(allThing); len(got) != 0 {
		t.Errorf("after the delete AllThing lists %q", got)
	}
}

// The rule for secrets holds for AllThing too, in its own scope: it reads one
// the operator put there, and cannot plant or destroy one.
func TestAllThingReadsItsSecretsAndNeverWritesOne(t *testing.T) {
	h := newHarness(t)
	h.unsealWithAllThing(t)
	key := objHeaders(allThingPrefix+datasphere.SecretsSegment+"/PROVIDER_KEY", allThingScope)

	if w := doAs(h.data, asOperator, "PUT", "/v1/object", key, []byte("v")); w.Code != http.StatusNoContent {
		t.Fatalf("the operator's PUT = %d", w.Code)
	}
	for _, method := range []string{"PUT", "DELETE"} {
		w := doAs(h.data, asAllThing, method, "/v1/object", key, []byte("planted"))
		if w.Code != http.StatusForbidden || w.Header().Get(HeaderCode) != CodePermission {
			t.Errorf("AllThing's %s = %d %q, want 403 %s", method, w.Code, w.Header().Get(HeaderCode), CodePermission)
		}
	}
	if w := doAs(h.data, asAllThing, "GET", "/v1/object", key, nil); w.Code != http.StatusOK || w.Body.String() != "v" {
		t.Errorf("AllThing's GET = %d %q; want the operator's value, untouched", w.Code, w.Body)
	}
}

// The listener and the handler both keep AllThing's leaf off the control
// surface. These are the answers the handler decides from.
func TestAllThingHoldsNoPowerOverTheSeal(t *testing.T) {
	id, err := ParseIdentity(asAllThing, "prod")
	if err != nil {
		t.Fatal(err)
	}
	for _, intent := range []Intent{IntentOperator, IntentHandOver, IntentReseed, ""} {
		if id.MayPush(intent) {
			t.Errorf("AllThing may push with intent %q", intent)
		}
	}
	if id.MaySeal() {
		t.Error("AllThing may seal")
	}
}

// One object no key of the scope can name fails the listing, and says so as
// damage. It used to be a 500 with no code, which is what an outage looks like:
// a caller would have waited for something that never comes right.
func TestAListingWithAForeignObjectIsDamageNotAnOutage(t *testing.T) {
	h := newHarness(t)
	h.unsealWithAllThing(t)
	const key = "system/allthing/work/a"
	if w := doAs(h.data, asAllThing, "PUT", "/v1/object", objHeaders(key, allThingScope), []byte("x")); w.Code != http.StatusNoContent {
		t.Fatalf("setup PUT = %d", w.Code)
	}
	// Whole and well formed, under a name it was not sealed for: what the cloud
	// can make of an object it holds.
	for name, obj := range h.provider.objects {
		moved := name[:strings.LastIndex(name, "/")+1] + "moved"
		h.provider.objects[moved] = datasphere.Object{Name: moved, Data: obj.Data, Meta: obj.Meta}
		break
	}
	w := doAs(h.data, asAllThing, "GET", "/v1/list", map[string]string{
		HeaderPrefix: base64.StdEncoding.EncodeToString([]byte(allThingPrefix)), HeaderScope: allThingScope,
	}, nil)
	if w.Code != http.StatusBadGateway || w.Header().Get(HeaderCode) != CodeIntegrity {
		t.Errorf("= %d %q, want 502 %s", w.Code, w.Header().Get(HeaderCode), CodeIntegrity)
	}
}
