package kubetest_test

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
)

// The fakes' tests' coordinates.
const (
	fedProject = "123456789012"
	fedPool    = "pool1234"
	fedSA      = "reader-sa1@proj-01.iam.gserviceaccount.com"
	fedOtherSA = "writer-sa1@proj-01.iam.gserviceaccount.com"
)

// fedRole is a role's anchor and leaf: the anchor self-signed with CN
// anchorCN, a CA with path length 0, keyCertSign and clientAuth; the leaf
// issued by it with CN leafCN, digitalSignature and clientAuth. D2's shape
// has anchorCN == leafCN == the role ID.
type fedRole struct {
	id        string
	anchorKey *ecdsa.PrivateKey
	anchor    *x509.Certificate
	anchorDER []byte
	leafDER   []byte
	leafKey   *ecdsa.PrivateKey
}

func fedID(t *testing.T) string {
	t.Helper()
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b[:])
}

func fedECKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func fedSerialNumber(t *testing.T) *big.Int {
	t.Helper()
	n, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		t.Fatal(err)
	}
	return n.Add(n, big.NewInt(1))
}

// newFedRole is D2's pair for a fresh role ID.
func newFedRole(t *testing.T) fedRole {
	t.Helper()
	id := fedID(t)
	return newFedPair(t, id, id)
}

// newFedPair is an anchor with CN anchorCN and a leaf with CN leafCN.
func newFedPair(t *testing.T, anchorCN, leafCN string) fedRole {
	t.Helper()
	r := fedRole{id: leafCN, anchorKey: fedECKey(t)}
	pub, err := r.anchorKey.PublicKey.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	skid := sha256.Sum256(pub)
	notBefore := time.Now().Add(-time.Hour).Truncate(time.Second)
	tmpl := &x509.Certificate{
		SerialNumber:          fedSerialNumber(t),
		Subject:               pkix.Name{CommonName: anchorCN},
		NotBefore:             notBefore,
		NotAfter:              notBefore.Add(390 * 24 * time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		MaxPathLenZero:        true,
		KeyUsage:              x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		SubjectKeyId:          skid[:20],
	}
	if r.anchorDER, err = x509.CreateCertificate(rand.Reader, tmpl, tmpl, &r.anchorKey.PublicKey, r.anchorKey); err != nil {
		t.Fatal(err)
	}
	if r.anchor, err = x509.ParseCertificate(r.anchorDER); err != nil {
		t.Fatal(err)
	}
	r.leafDER, r.leafKey = r.issue(t, leafCN, notBefore, notBefore.Add(90*24*time.Hour), []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth})
	return r
}

// issue is another leaf under r's anchor.
func (r fedRole) issue(t *testing.T, cn string, notBefore, notAfter time.Time, eku []x509.ExtKeyUsage) ([]byte, *ecdsa.PrivateKey) {
	t.Helper()
	key := fedECKey(t)
	tmpl := &x509.Certificate{
		SerialNumber:          fedSerialNumber(t),
		Subject:               pkix.Name{CommonName: cn},
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           eku,
		AuthorityKeyId:        r.anchor.SubjectKeyId,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, r.anchor, &key.PublicKey, r.anchorKey)
	if err != nil {
		t.Fatal(err)
	}
	return der, key
}

// fedHTTP is a client of the fakes that presents chain with key (none when
// chain is nil), over HTTP/1.1, with a fresh connection per request.
func fedHTTP(fake *kubetest.Federation, chain [][]byte, key crypto.Signer, minTLS uint16) *http.Client {
	tc := &tls.Config{RootCAs: fake.Roots(), ServerName: "127.0.0.1", MinVersion: minTLS}
	if chain != nil {
		cert := &tls.Certificate{Certificate: chain, PrivateKey: key}
		tc.GetClientCertificate = func(*tls.CertificateRequestInfo) (*tls.Certificate, error) { return cert, nil }
	}
	return &http.Client{
		Transport: &http.Transport{TLSClientConfig: tc, DisableKeepAlives: true},
		Timeout:   10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// fedForm is a well-formed exchange form for subject at aud.
func fedForm(t *testing.T, aud string, subject ...[]byte) url.Values {
	t.Helper()
	st, err := kube.SubjectToken(subject)
	if err != nil {
		t.Fatal(err)
	}
	v, err := url.ParseQuery(kube.ExchangeForm(aud, kube.TokenTypeMTLS, st, []string{kube.ScopeCloudPlatform}))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// fedPost posts body with contentType and returns the status and the
// decoded JSON answer.
func fedPost(t *testing.T, c *http.Client, target, contentType, bearer, body string) (int, map[string]any) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, target, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", contentType)
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatalf("POST %s: %v", target, err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	return resp.StatusCode, m
}

// fedExchange posts form to the STS fake.
func fedExchange(t *testing.T, c *http.Client, fake *kubetest.Federation, form url.Values) (int, map[string]any) {
	t.Helper()
	return fedPost(t, c, "https://"+fake.STSAddr()+kube.STSTokenPath, "application/x-www-form-urlencoded", "", form.Encode())
}

// oauthCode is an STS answer's "error".
func oauthCode(m map[string]any) string {
	s, _ := m["error"].(string)
	return s
}

// googleStatus is an IAM answer's error.status.
func googleStatus(m map[string]any) string {
	e, _ := m["error"].(map[string]any)
	s, _ := e["status"].(string)
	return s
}

// fedAddRole adds r's provider and returns its audience.
func fedAddRole(t *testing.T, fake *kubetest.Federation, provider string, r fedRole, roleID string) string {
	t.Helper()
	fake.AddProvider(fedProject, fedPool, provider, r.anchorDER, roleID)
	aud, err := kube.Audience(fedProject, fedPool, provider)
	if err != nil {
		t.Fatal(err)
	}
	return aud
}

// TestFakeSTSRequiresTheHandshakeLeafFirst: the subject token's first
// certificate must be the very leaf the handshake presented.
func TestFakeSTSRequiresTheHandshakeLeafFirst(t *testing.T) {
	fake := kubetest.NewFederation(t)
	r := newFedRole(t)
	aud := fedAddRole(t, fake, "provreader1", r, r.id)
	sibling, _ := r.issue(t, r.id, time.Now().Add(-time.Hour), time.Now().Add(24*time.Hour), []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth})
	for _, c := range []struct {
		name      string
		handshake [][]byte
		subject   [][]byte
		code      int
		oauth     string
	}{
		{"the handshake's leaf", [][]byte{r.leafDER}, [][]byte{r.leafDER}, http.StatusOK, ""},
		{"the handshake's leaf, with its anchor", [][]byte{r.leafDER, r.anchorDER}, [][]byte{r.leafDER, r.anchorDER}, http.StatusOK, ""},
		{"the handshake sends the anchor too", [][]byte{r.leafDER, r.anchorDER}, [][]byte{r.leafDER}, http.StatusOK, ""},
		{"another valid leaf of the same role", [][]byte{r.leafDER}, [][]byte{sibling}, http.StatusBadRequest, "invalid_grant"},
		{"the leaf, but not first", [][]byte{r.leafDER}, [][]byte{r.anchorDER, r.leafDER}, http.StatusBadRequest, "invalid_grant"},
	} {
		code, m := fedExchange(t, fedHTTP(fake, c.handshake, r.leafKey, tls.VersionTLS13), fake, fedForm(t, aud, c.subject...))
		if code != c.code || oauthCode(m) != c.oauth {
			t.Errorf("%s: %d %q, want %d %q", c.name, code, oauthCode(m), c.code, c.oauth)
		}
		if c.code == http.StatusOK {
			if tok, _ := m["access_token"].(string); !strings.HasPrefix(tok, "kubetest-federated-") || m["issued_token_type"] != kube.TokenTypeAccessToken || m["token_type"] != "Bearer" || m["expires_in"] != float64(3599) {
				t.Errorf("%s: the answer is not the fake's token: %v", c.name, m["issued_token_type"])
			}
		}
	}
	// A subject token that is not a chain of standard-base64 DER. (The URL
	// row needs a leaf whose two encodings differ, as nearly every one does.)
	if base64.RawURLEncoding.EncodeToString(r.leafDER) == base64.StdEncoding.EncodeToString(r.leafDER) {
		t.Fatal("this leaf's URL and standard base64 are the same; run again")
	}
	for name, st := range map[string]string{
		"not JSON":        "nope",
		"an empty array":  "[]",
		"URL base64":      `["` + base64.RawURLEncoding.EncodeToString(r.leafDER) + `"]`,
		"not certificate": `["bm90IGEgY2VydGlmaWNhdGU="]`,
	} {
		form := fedForm(t, aud, r.leafDER)
		form.Set("subject_token", st)
		if code, m := fedExchange(t, fedHTTP(fake, [][]byte{r.leafDER}, r.leafKey, tls.VersionTLS13), fake, form); code != http.StatusBadRequest || oauthCode(m) != "invalid_grant" {
			t.Errorf("subject token %s: %d %q, want 400 invalid_grant", name, code, oauthCode(m))
		}
	}
	// With the certificate optional, a request presenting none is refused.
	optional := kubetest.NewFederation(t, kubetest.WithClientCertificateOptional())
	aud = fedAddRole(t, optional, "provreader1", r, r.id)
	if code, m := fedExchange(t, fedHTTP(optional, nil, nil, tls.VersionTLS13), optional, fedForm(t, aud, r.leafDER)); code != http.StatusBadRequest || oauthCode(m) != "invalid_request" {
		t.Errorf("no certificate: %d %q, want 400 invalid_request", code, oauthCode(m))
	}
}

// TestFakeSTSAppliesTheTrustStoreAndTheCondition: a leaf must verify against
// the audience's provider's one anchor, for client authentication, now; and
// the provider's condition must hold: the issuer's CN and the leaf's CN both
// the provider's role ID (D3's
// assertion.issuer.dn.cn == '<id>' && assertion.subject.dn.cn == '<id>').
// The form's own rules come first.
func TestFakeSTSAppliesTheTrustStoreAndTheCondition(t *testing.T) {
	fake := kubetest.NewFederation(t)
	r := newFedRole(t)
	aud := fedAddRole(t, fake, "provreader1", r, r.id)
	foreign := newFedRole(t)
	foreignSameID := newFedPair(t, r.id, r.id) // another key, the same ID: another device's anchor
	otherCN := fedID(t)
	wrongIssuer := newFedPair(t, otherCN, r.id)
	audWrongIssuer := fedAddRole(t, fake, "provissuer1", wrongIssuer, r.id)
	// A provider whose condition pins another ID than the one its anchor and
	// leaf both name: the stored condition decides, not their agreement.
	pinnedElsewhere := newFedRole(t)
	audPinnedElsewhere := fedAddRole(t, fake, "provpinned1", pinnedElsewhere, otherCN)
	wrongSubjectDER, wrongSubjectKey := r.issue(t, otherCN, time.Now().Add(-time.Hour), time.Now().Add(24*time.Hour), []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth})
	expiredDER, expiredKey := r.issue(t, r.id, time.Now().Add(-48*time.Hour), time.Now().Add(-24*time.Hour), []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth})
	serverDER, serverKey := r.issue(t, r.id, time.Now().Add(-time.Hour), time.Now().Add(24*time.Hour), []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth})
	unknownAud, err := kube.Audience(fedProject, fedPool, "provunknown")
	if err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		name  string
		chain [][]byte
		key   crypto.Signer
		aud   string
		code  int
		oauth string
	}{
		{"the role's own leaf", [][]byte{r.leafDER}, r.leafKey, aud, http.StatusOK, ""},
		{"a leaf under a foreign anchor", [][]byte{foreign.leafDER}, foreign.leafKey, aud, http.StatusBadRequest, "invalid_grant"},
		{"a leaf naming the ID under another anchor", [][]byte{foreignSameID.leafDER}, foreignSameID.leafKey, aud, http.StatusBadRequest, "invalid_grant"},
		{"the role's own leaf at another provider's audience pinning its ID", [][]byte{r.leafDER}, r.leafKey, audWrongIssuer, http.StatusBadRequest, "invalid_grant"},
		{"a leaf whose CN is another ID", [][]byte{wrongSubjectDER}, wrongSubjectKey, aud, http.StatusBadRequest, "unauthorized_client"},
		{"an anchor whose CN is another ID", [][]byte{wrongIssuer.leafDER}, wrongIssuer.leafKey, audWrongIssuer, http.StatusBadRequest, "unauthorized_client"},
		{"an anchor and a leaf agreeing on an ID the condition does not pin", [][]byte{pinnedElsewhere.leafDER}, pinnedElsewhere.leafKey, audPinnedElsewhere, http.StatusBadRequest, "unauthorized_client"},
		{"an expired leaf", [][]byte{expiredDER}, expiredKey, aud, http.StatusBadRequest, "invalid_grant"},
		{"a leaf for server authentication", [][]byte{serverDER}, serverKey, aud, http.StatusBadRequest, "invalid_grant"},
		{"an audience naming no provider", [][]byte{r.leafDER}, r.leafKey, unknownAud, http.StatusBadRequest, "invalid_target"},
	} {
		code, m := fedExchange(t, fedHTTP(fake, c.chain, c.key, tls.VersionTLS13), fake, fedForm(t, c.aud, c.chain...))
		if code != c.code || oauthCode(m) != c.oauth {
			t.Errorf("%s: %d %q, want %d %q", c.name, code, oauthCode(m), c.code, c.oauth)
		}
	}

	// The form's rules.
	good := func() url.Values { return fedForm(t, aud, r.leafDER) }
	for _, c := range []struct {
		name  string
		edit  func(url.Values)
		oauth string
	}{
		{"a seventh key", func(v url.Values) { v.Set("client_id", "x") }, "invalid_request"},
		{"no scope", func(v url.Values) { v.Del("scope") }, "invalid_request"},
		{"a key twice", func(v url.Values) { v.Add("audience", aud) }, "invalid_request"},
		{"another grant type", func(v url.Values) { v.Set("grant_type", "urn:ietf:params:oauth:grant-type:jwt-bearer") }, "invalid_request"},
		{"another requested type", func(v url.Values) { v.Set("requested_token_type", "urn:ietf:params:oauth:token-type:id_token") }, "invalid_request"},
		{"another subject type", func(v url.Values) { v.Set("subject_token_type", "urn:ietf:params:oauth:token-type:jwt") }, "invalid_request"},
		{"userinfo.email alone", func(v url.Values) { v.Set("scope", kube.ScopeUserinfoEmail) }, "invalid_scope"},
		{"an unknown scope", func(v url.Values) {
			v.Set("scope", kube.ScopeCloudPlatform+" https://www.googleapis.com/auth/devstorage.full_control")
		}, "invalid_scope"},
		{"two spaces", func(v url.Values) { v.Set("scope", kube.ScopeCloudPlatform+"  "+kube.ScopeUserinfoEmail) }, "invalid_scope"},
	} {
		v := good()
		c.edit(v)
		if code, m := fedExchange(t, fedHTTP(fake, [][]byte{r.leafDER}, r.leafKey, tls.VersionTLS13), fake, v); code != http.StatusBadRequest || oauthCode(m) != c.oauth {
			t.Errorf("%s: %d %q, want 400 %q", c.name, code, oauthCode(m), c.oauth)
		}
	}
	v := good()
	v.Set("scope", kube.ScopeCloudPlatform+" "+kube.ScopeUserinfoEmail)
	if code, _ := fedExchange(t, fedHTTP(fake, [][]byte{r.leafDER}, r.leafKey, tls.VersionTLS13), fake, v); code != http.StatusOK {
		t.Errorf("both scopes: %d, want 200", code)
	}
	if code, m := fedPost(t, fedHTTP(fake, [][]byte{r.leafDER}, r.leafKey, tls.VersionTLS13), "https://"+fake.STSAddr()+kube.STSTokenPath, "application/json", "", `{}`); code != http.StatusBadRequest || oauthCode(m) != "invalid_request" {
		t.Errorf("a JSON body: %d %q, want 400 invalid_request", code, oauthCode(m))
	}
}

// fedFederatedToken is a federated token for r from fake.
func fedFederatedToken(t *testing.T, fake *kubetest.Federation, r fedRole, aud string) string {
	t.Helper()
	code, m := fedExchange(t, fedHTTP(fake, [][]byte{r.leafDER}, r.leafKey, tls.VersionTLS13), fake, fedForm(t, aud, r.leafDER))
	tok, _ := m["access_token"].(string)
	if code != http.StatusOK || tok == "" {
		t.Fatalf("the exchange answered %d", code)
	}
	return tok
}

// TestFakeIAMCredentialsChecksBearerBodyAndBinding: generateAccessToken needs
// a federated token the STS fake issued, a body of exactly scope and lifetime
// read by their exact keys, its scope one of kube's closed list (N9), and a
// binding of the token's role ID to the account; each token issued is kept
// with its role ID, email and scopes.
func TestFakeIAMCredentialsChecksBearerBodyAndBinding(t *testing.T) {
	fake := kubetest.NewFederation(t)
	r := newFedRole(t)
	aud := fedAddRole(t, fake, "provreader1", r, r.id)
	fake.Bind(r.id, fedSA)
	tok := fedFederatedToken(t, fake, r, aud)
	c := fedHTTP(fake, nil, nil, tls.VersionTLS12)
	gat := func(email string) string {
		return "https://" + fake.IAMAddr() + "/v1/projects/-/serviceAccounts/" + email + ":generateAccessToken"
	}
	body := string(kube.ImpersonationBody(kube.ScopesCluster))
	for _, row := range []struct {
		name, target, bearer, body string
		code                       int
		status, as                 string
	}{
		{"no bearer", gat(fedSA), "", body, http.StatusUnauthorized, "UNAUTHENTICATED", ""},
		{"a bearer STS never issued", gat(fedSA), "kubetest-federated-0-0000000000000000", body, http.StatusUnauthorized, "UNAUTHENTICATED", "?"},
		{"a capitalised Scope key", gat(fedSA), tok, `{"Scope":["` + kube.ScopeCloudPlatform + `","` + kube.ScopeUserinfoEmail + `"],"lifetime":"3600s"}`, http.StatusBadRequest, "INVALID_ARGUMENT", r.id},
		{"a capitalised Lifetime key", gat(fedSA), tok, `{"scope":["` + kube.ScopeCloudPlatform + `","` + kube.ScopeUserinfoEmail + `"],"Lifetime":"3600s"}`, http.StatusBadRequest, "INVALID_ARGUMENT", r.id},
		{"delegates", gat(fedSA), tok, `{"delegates":[],"scope":["` + kube.ScopeCloudPlatform + `","` + kube.ScopeUserinfoEmail + `"],"lifetime":"3600s"}`, http.StatusBadRequest, "INVALID_ARGUMENT", r.id},
		{"no lifetime", gat(fedSA), tok, `{"scope":["` + kube.ScopeCloudPlatform + `","` + kube.ScopeUserinfoEmail + `"]}`, http.StatusBadRequest, "INVALID_ARGUMENT", r.id},
		{"a lifetime with no unit", gat(fedSA), tok, `{"scope":["` + kube.ScopeCloudPlatform + `","` + kube.ScopeUserinfoEmail + `"],"lifetime":"3600"}`, http.StatusBadRequest, "INVALID_ARGUMENT", r.id},
		{"the scopes reversed", gat(fedSA), tok, `{"scope":["` + kube.ScopeUserinfoEmail + `","` + kube.ScopeCloudPlatform + `"],"lifetime":"3600s"}`, http.StatusBadRequest, "INVALID_ARGUMENT", r.id},
		{"userinfo.email alone", gat(fedSA), tok, `{"scope":["` + kube.ScopeUserinfoEmail + `"],"lifetime":"3600s"}`, http.StatusBadRequest, "INVALID_ARGUMENT", r.id},
		{"storage beside cloud-platform", gat(fedSA), tok, `{"scope":["` + kube.ScopeCloudPlatform + `","` + kube.ScopeDevstorageFullControl + `"],"lifetime":"3600s"}`, http.StatusBadRequest, "INVALID_ARGUMENT", r.id},
		{"no scope", gat(fedSA), tok, `{"scope":[],"lifetime":"3600s"}`, http.StatusBadRequest, "INVALID_ARGUMENT", r.id},
		{"cloud-platform alone (ScopesRegistry)", gat(fedSA), tok, string(kube.ImpersonationBody(kube.ScopesRegistry)), http.StatusOK, "", r.id},
		{"devstorage.full_control alone (ScopesStorage)", gat(fedSA), tok, string(kube.ImpersonationBody(kube.ScopesStorage)), http.StatusOK, "", r.id},
		{"not JSON", gat(fedSA), tok, `scope=x`, http.StatusBadRequest, "INVALID_ARGUMENT", r.id},
		{"an account the role is not bound to", gat(fedOtherSA), tok, body, http.StatusForbidden, "PERMISSION_DENIED", r.id},
		{"another path", "https://" + fake.IAMAddr() + "/v1/projects/-/serviceAccounts/" + fedSA, tok, body, http.StatusNotFound, "NOT_FOUND", r.id},
		{"the bound account", gat(fedSA), tok, body, http.StatusOK, "", r.id},
	} {
		before := len(fake.Requests())
		code, m := fedPost(t, c, row.target, "application/json", row.bearer, row.body)
		if code != row.code || googleStatus(m) != row.status {
			t.Errorf("%s: %d %q, want %d %q", row.name, code, googleStatus(m), row.code, row.status)
		}
		reqs := fake.Requests()
		if len(reqs) != before+1 || reqs[len(reqs)-1].As != row.as || reqs[len(reqs)-1].Server != "iam" {
			t.Errorf("%s: the request was not recorded, or not with the role it was authorised as", row.name)
		}
		if row.code == http.StatusOK {
			sa, _ := m["accessToken"].(string)
			exp, _ := m["expireTime"].(string)
			when, err := time.Parse(time.RFC3339Nano, exp)
			if !strings.HasPrefix(sa, "kubetest-sa-") || err != nil || time.Until(when) < 59*time.Minute || time.Until(when) > 61*time.Minute {
				t.Errorf("%s: accessToken prefix %v, expireTime %q", row.name, strings.HasPrefix(sa, "kubetest-sa-"), exp)
			}
		}
	}
	// The registry holds the three tokens issued, each with what it was
	// issued for.
	var got []string
	for _, sa := range fake.ServiceAccountTokens() {
		if sa.RoleID != r.id || sa.Email != fedSA || time.Until(sa.Expires) < 59*time.Minute || time.Until(sa.Expires) > 61*time.Minute {
			t.Errorf("a registered token is not the bound account's for an hour: %+v", sa)
		}
		got = append(got, strings.Join(sa.Scopes, " "))
	}
	slices.Sort(got)
	want := []string{
		kube.ScopeCloudPlatform,
		kube.ScopeCloudPlatform + " " + kube.ScopeUserinfoEmail,
		kube.ScopeDevstorageFullControl,
	}
	if !slices.Equal(got, want) {
		t.Errorf("the registry's scopes are %q, want %q", got, want)
	}
}

// TestFakeFederationRecordsNoTokenValue: neither a federated nor a service
// account token, nor any Authorization value, is in what the fakes record,
// at IAM Credentials or at IAM's API; Authorization is recorded by name
// alone.
func TestFakeFederationRecordsNoTokenValue(t *testing.T) {
	fake := kubetest.NewFederation(t)
	r := newFedRole(t)
	aud := fedAddRole(t, fake, "provreader1", r, r.id)
	fake.Bind(r.id, fedSA)
	fake.GrantPoolViewer(fedSA)
	fedTok := fedFederatedToken(t, fake, r, aud)
	code, m := fedPost(t, fedHTTP(fake, nil, nil, tls.VersionTLS12),
		"https://"+fake.IAMAddr()+"/v1/projects/-/serviceAccounts/"+fedSA+":generateAccessToken", "application/json", fedTok, string(kube.ImpersonationBody(kube.ScopesCluster)))
	saTok, _ := m["accessToken"].(string)
	if code != http.StatusOK || saTok == "" {
		t.Fatalf("the impersonation answered %d", code)
	}
	if code, _ := fedGet(t, fedHTTP(fake, nil, nil, tls.VersionTLS12), providersURL(fake, fedPool, "", ""), saTok); code != http.StatusOK {
		t.Fatalf("the list answered %d", code)
	}
	if code, _ := fedGet(t, fedHTTP(fake, nil, nil, tls.VersionTLS12), providersURL(fake, fedPool, "", ""), fedTok); code != http.StatusUnauthorized {
		t.Fatalf("the list with the federated token answered %d", code)
	}
	if !strings.HasPrefix(fedTok, "kubetest-federated-") || len(fedTok) < len("kubetest-federated-1-")+16 {
		t.Errorf("the federated token is not kubetest-federated-<n>-<16 hex>")
	}
	reqs := fake.Requests()
	all := fmt.Sprintf("%#v %#v %#v", reqs, fake.Handshakes(), fake.ServiceAccountTokens())
	if n := len(fake.ServiceAccountTokens()); n != 1 {
		t.Errorf("the registry holds %d tokens, want 1", n)
	}
	for name, v := range map[string]string{"the federated token": fedTok, "the service account token": saTok} {
		if strings.Contains(all, v) {
			t.Errorf("%s is in the record", name)
		}
	}
	gat := reqs[len(reqs)-3]
	if gat.Server != "iam" || !slices.Contains(gat.Headers, "Authorization") || gat.As != r.id {
		t.Errorf("the IAM request's headers %q and As do not show its bearer by name", gat.Headers)
	}
	list := reqs[len(reqs)-2]
	if list.Server != "iamapi" || !slices.Contains(list.Headers, "Authorization") || list.As != fedSA {
		t.Errorf("the IAM API request's headers %q and As do not show its bearer by name", list.Headers)
	}
}

// TestFakeSTSDrainsAFailedHandshake: a client that presents no certificate
// reads the server's "certificate required" alert every time, never a reset
// that overtook it: the failed connection is half-closed and drained before
// it is closed. And a failed handshake whose client bytes the server never
// read still ends with the server's FIN, never a reset, which holds the
// drain on a host where the race above never shows (spec v2 §5 row 67).
func TestFakeSTSDrainsAFailedHandshake(t *testing.T) {
	fake := kubetest.NewFederation(t)
	r := newFedRole(t)
	aud := fedAddRole(t, fake, "provreader1", r, r.id)
	body := fedForm(t, aud, r.leafDER, r.anchorDER).Encode()
	for i := range 100 {
		c := fedHTTP(fake, nil, nil, tls.VersionTLS13)
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://"+fake.STSAddr()+kube.STSTokenPath, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := c.Do(req)
		if resp != nil {
			_ = resp.Body.Close()
		}
		var opErr *net.OpError
		if !errors.As(err, &opErr) || opErr.Op != "remote error" || opErr.Err == nil || opErr.Err.Error() != "tls: certificate required" {
			t.Fatalf("attempt %d: %v; want remote error: tls: certificate required", i+1, err)
		}
	}
	if n := len(fake.Requests()); n != 0 {
		t.Errorf("%d requests reached the handler", n)
	}

	// Whether a reset overtakes the alert above is a race this host may never
	// lose, so the drain is also held where no race is left: a failed
	// handshake with bytes the server never read still queued must end with
	// the server's FIN, read as EOF. A connection closed at once with unread
	// bytes sends a reset instead, on every TCP stack, and the read fails.
	// 64 KiB that is not a TLS record is far more than the server reads
	// before its handshake fails on the first record's header.
	junk := []byte(strings.Repeat("G", 64<<10))
	for i := range 5 {
		conn, err := net.Dial("tcp", fake.STSAddr())
		if err != nil {
			t.Fatal(err)
		}
		_, werr := conn.Write(junk)
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		_, rerr := io.Copy(io.Discard, conn)
		_ = conn.Close()
		if werr != nil || rerr != nil {
			t.Fatalf("unread bytes, attempt %d: write %v, read %v; want the server's FIN (EOF), not a reset", i+1, werr, rerr)
		}
	}
	if n := len(fake.Requests()) + len(handshakesAt(fake, "sts")); n != 0 {
		t.Errorf("%d requests or completed handshakes for connections that sent no TLS", n)
	}
}

// handshakesAt are the fake's recorded handshakes at one server.
func handshakesAt(fake *kubetest.Federation, server string) []kubetest.FederationHandshake {
	var out []kubetest.FederationHandshake
	for _, h := range fake.Handshakes() {
		if h.Server == server {
			out = append(out, h)
		}
	}
	return out
}

// TestFakeHandshakesAreRecordedWithoutARequest: a handshake is recorded by
// itself, with what it presented and its version, though no request follows.
func TestFakeHandshakesAreRecordedWithoutARequest(t *testing.T) {
	fake := kubetest.NewFederation(t)
	r := newFedRole(t)
	for _, c := range []struct {
		server, addr string
		chain        [][]byte
	}{
		{"sts", fake.STSAddr(), [][]byte{r.leafDER, r.anchorDER}},
		{"iam", fake.IAMAddr(), nil},
		{"iamapi", fake.IAMAPIAddr(), nil},
	} {
		tc := &tls.Config{RootCAs: fake.Roots(), ServerName: "127.0.0.1", MinVersion: tls.VersionTLS13}
		if c.chain != nil {
			tc.Certificates = []tls.Certificate{{Certificate: c.chain, PrivateKey: r.leafKey}}
		}
		conn, err := tls.Dial("tcp", c.addr, tc)
		if err != nil {
			t.Fatalf("%s: %v", c.server, err)
		}
		var got []kubetest.FederationHandshake
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			got = nil
			for _, h := range fake.Handshakes() {
				if h.Server == c.server {
					got = append(got, h)
				}
			}
			if len(got) > 0 {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		_ = conn.Close()
		if len(got) != 1 {
			t.Fatalf("%s: %d handshakes recorded, want 1", c.server, len(got))
		}
		if got[0].Version != tls.VersionTLS13 || len(got[0].PeerCertificates) != len(c.chain) {
			t.Errorf("%s: version %s, %d certificates; want TLS 1.3 and %d", c.server, tls.VersionName(got[0].Version), len(got[0].PeerCertificates), len(c.chain))
		}
		for i := range c.chain {
			if string(got[0].PeerCertificates[i]) != string(c.chain[i]) {
				t.Errorf("%s: certificate %d is not what was presented", c.server, i)
			}
		}
	}
	if n := len(fake.Requests()); n != 0 {
		t.Errorf("%d requests were recorded", n)
	}
}

// fedCondition is D3's condition for id.
func fedCondition(id string) string {
	return "assertion.issuer.dn.cn == '" + id + "' && assertion.subject.dn.cn == '" + id + "'"
}

// fedD3Mapping is D3's attribute mapping.
func fedD3Mapping() map[string]string {
	return map[string]string{"google.subject": "assertion.issuer.dn.cn"}
}

// fedChain is a chain of three: a root CA (CN rootCN, path length 1), an
// intermediate CA it issued (CN id, path length 0), and a leaf the
// intermediate issued (CN id, clientAuth), with the leaf's key. Its leaf
// verifies against the root only with the intermediate beside it, and D3's
// condition for id holds for it: the issuer's CN and the leaf's are id.
type fedChain struct {
	rootDER, intermediateDER, leafDER []byte
	leafKey                           *ecdsa.PrivateKey
}

func newFedChain(t *testing.T, rootCN, id string) fedChain {
	t.Helper()
	notBefore := time.Now().Add(-time.Hour).Truncate(time.Second)
	ca := func(cn string, parent *x509.Certificate, parentKey *ecdsa.PrivateKey, pathLen int) (*x509.Certificate, *ecdsa.PrivateKey) {
		key := fedECKey(t)
		pub, err := key.PublicKey.Bytes()
		if err != nil {
			t.Fatal(err)
		}
		skid := sha256.Sum256(pub)
		tmpl := &x509.Certificate{
			SerialNumber:          fedSerialNumber(t),
			Subject:               pkix.Name{CommonName: cn},
			NotBefore:             notBefore,
			NotAfter:              notBefore.Add(390 * 24 * time.Hour),
			IsCA:                  true,
			BasicConstraintsValid: true,
			MaxPathLen:            pathLen,
			MaxPathLenZero:        pathLen == 0,
			KeyUsage:              x509.KeyUsageCertSign,
			ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
			SubjectKeyId:          skid[:20],
		}
		signer := key
		if parent == nil {
			parent = tmpl
		} else {
			signer = parentKey
			tmpl.AuthorityKeyId = parent.SubjectKeyId
		}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, parent, &key.PublicKey, signer)
		if err != nil {
			t.Fatal(err)
		}
		c, err := x509.ParseCertificate(der)
		if err != nil {
			t.Fatal(err)
		}
		return c, key
	}
	root, rootKey := ca(rootCN, nil, nil, 1)
	inter, interKey := ca(id, root, rootKey, 0)
	leafDER, leafKey := fedRole{anchor: inter, anchorKey: interKey}.issue(t, id, notBefore, notBefore.Add(90*24*time.Hour), []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth})
	return fedChain{rootDER: root.Raw, intermediateDER: inter.Raw, leafDER: leafDER, leafKey: leafKey}
}

// fedSetRole stores spec as provider and returns its audience.
func fedSetRole(t *testing.T, fake *kubetest.Federation, provider string, spec kubetest.ProviderSpec) string {
	t.Helper()
	fake.SetProvider(fedProject, fedPool, provider, spec)
	aud, err := kube.Audience(fedProject, fedPool, provider)
	if err != nil {
		t.Fatal(err)
	}
	return aud
}

// TestFakeSTSTakesSetProvidersShape (M3b.6): a provider SetProvider stored
// exchanges as its trust store and HoldsFor decide. Two anchors of one role
// ID take either anchor's leaf, and no third; HoldsFor accepts its ID under a
// condition whose text is not D3's, and only its ID, whatever the text
// names, D3's own text for another ID included; with no HoldsFor, a text
// that is not D3's holds for nothing, as AddProvider's does, and D3's text
// holds for its ID; the provider's intermediate CAs complete a chain the
// client sent no intermediate for, and are never trust anchors themselves:
// a leaf of an intermediate that chains to no anchor is refused, though
// HoldsFor is its ID (mutant F09, the intermediates trusted as anchors);
// DisableProvider and RemoveProvider act on it as on AddProvider's; and
// SetProvider keeps its own copy of every DER it is given, so clearing the
// caller's anchor and intermediate afterwards changes neither the exchange
// nor the PEM IAM's API serves (mutants F10 and F11, each certificate
// parsed from the caller's slice, which Go's parser keeps as its Raw).
func TestFakeSTSTakesSetProvidersShape(t *testing.T) {
	fake := kubetest.NewFederation(t)
	exchange := func(chain [][]byte, key crypto.Signer, aud string) (int, string) {
		t.Helper()
		code, m := fedExchange(t, fedHTTP(fake, chain, key, tls.VersionTLS13), fake, fedForm(t, aud, chain[0]))
		return code, oauthCode(m)
	}

	first := newFedRole(t)
	renewed := newFedPair(t, first.id, first.id) // the same role ID under a second anchor: a renewal
	foreign := newFedRole(t)
	audTwo := fedSetRole(t, fake, "provtwo1", kubetest.ProviderSpec{
		Anchors: [][]byte{first.anchorDER, renewed.anchorDER}, Mapping: fedD3Mapping(), Condition: fedCondition(first.id),
	})

	held, named := newFedRole(t), newFedRole(t)
	// A text Google would evaluate true for held's ID among others, and that
	// names named's ID: HoldsFor decides.
	wider := fedCondition(held.id) + " || assertion.subject.dn.cn == '" + named.id + "'"
	audHolds := fedSetRole(t, fake, "provholds1", kubetest.ProviderSpec{
		Anchors: [][]byte{held.anchorDER, named.anchorDER}, Mapping: fedD3Mapping(), Condition: wider, HoldsFor: held.id,
	})
	// D3's own text for one ID, with HoldsFor another: HoldsFor decides,
	// though the text is D3's.
	textID, heldID := newFedRole(t), newFedRole(t)
	audHoldsOverD3 := fedSetRole(t, fake, "provholdsd31", kubetest.ProviderSpec{
		Anchors: [][]byte{textID.anchorDER, heldID.anchorDER}, Mapping: fedD3Mapping(), Condition: fedCondition(textID.id), HoldsFor: heldID.id,
	})

	textOnly := newFedRole(t)
	audText := fedSetRole(t, fake, "provtext1", kubetest.ProviderSpec{
		Anchors: [][]byte{textOnly.anchorDER}, Mapping: fedD3Mapping(), Condition: "assertion.subject.dn.cn == '" + textOnly.id + "'",
	})
	audD3 := fedSetRole(t, fake, "provd31", kubetest.ProviderSpec{
		Anchors: [][]byte{textOnly.anchorDER}, Mapping: fedD3Mapping(), Condition: fedCondition(textOnly.id),
	})

	id := fedID(t)
	chain := newFedChain(t, fedID(t), id)
	audInter := fedSetRole(t, fake, "provinter1", kubetest.ProviderSpec{
		Anchors: [][]byte{chain.rootDER}, Intermediates: [][]byte{chain.intermediateDER}, Mapping: fedD3Mapping(), Condition: fedCondition(id),
	})
	audNoInter := fedSetRole(t, fake, "provnointer1", kubetest.ProviderSpec{
		Anchors: [][]byte{chain.rootDER}, Mapping: fedD3Mapping(), Condition: fedCondition(id),
	})
	// An intermediate that does not chain to the provider's anchor: a
	// self-signed CA, whose leaf HoldsFor's ID names.
	anchorOnly, stray := newFedRole(t), newFedRole(t)
	audStray := fedSetRole(t, fake, "provstray1", kubetest.ProviderSpec{
		Anchors: [][]byte{anchorOnly.anchorDER}, Intermediates: [][]byte{stray.anchorDER}, Mapping: fedD3Mapping(), HoldsFor: stray.id,
	})

	for _, c := range []struct {
		name  string
		chain [][]byte
		key   crypto.Signer
		aud   string
		code  int
		oauth string
	}{
		{"the first anchor's leaf", [][]byte{first.leafDER}, first.leafKey, audTwo, http.StatusOK, ""},
		{"the second anchor's leaf", [][]byte{renewed.leafDER}, renewed.leafKey, audTwo, http.StatusOK, ""},
		{"a leaf under neither anchor", [][]byte{foreign.leafDER}, foreign.leafKey, audTwo, http.StatusBadRequest, "invalid_grant"},
		{"HoldsFor's ID under a text that is not D3's", [][]byte{held.leafDER}, held.leafKey, audHolds, http.StatusOK, ""},
		{"an ID the text names and HoldsFor does not", [][]byte{named.leafDER}, named.leafKey, audHolds, http.StatusBadRequest, "unauthorized_client"},
		{"HoldsFor's ID under D3's text for another", [][]byte{heldID.leafDER}, heldID.leafKey, audHoldsOverD3, http.StatusOK, ""},
		{"the ID D3's text names, HoldsFor another", [][]byte{textID.leafDER}, textID.leafKey, audHoldsOverD3, http.StatusBadRequest, "unauthorized_client"},
		{"no HoldsFor, a text that is not D3's", [][]byte{textOnly.leafDER}, textOnly.leafKey, audText, http.StatusBadRequest, "unauthorized_client"},
		{"no HoldsFor, D3's text", [][]byte{textOnly.leafDER}, textOnly.leafKey, audD3, http.StatusOK, ""},
		{"a leaf alone, the provider's intermediate", [][]byte{chain.leafDER}, chain.leafKey, audInter, http.StatusOK, ""},
		{"a leaf alone, no intermediate anywhere", [][]byte{chain.leafDER}, chain.leafKey, audNoInter, http.StatusBadRequest, "invalid_grant"},
		{"the leaf with the intermediate it sent", [][]byte{chain.leafDER, chain.intermediateDER}, chain.leafKey, audNoInter, http.StatusOK, ""},
		{"a leaf of an intermediate that chains to no anchor", [][]byte{stray.leafDER}, stray.leafKey, audStray, http.StatusBadRequest, "invalid_grant"},
	} {
		if code, oauth := exchange(c.chain, c.key, c.aud); code != c.code || oauth != c.oauth {
			t.Errorf("%s: %d %q, want %d %q", c.name, code, oauth, c.code, c.oauth)
		}
	}

	fake.DisableProvider(fedProject, fedPool, "provtwo1")
	fake.RemoveProvider(fedProject, fedPool, "provholds1")
	for name, c := range map[string]struct {
		r   fedRole
		aud string
	}{"disabled": {first, audTwo}, "deleted": {held, audHolds}} {
		if code, oauth := exchange([][]byte{c.r.leafDER}, c.r.leafKey, c.aud); code != http.StatusBadRequest || oauth != "invalid_target" {
			t.Errorf("a %s SetProvider provider: %d %q, want 400 invalid_target", name, code, oauth)
		}
	}
	// SetProvider replaces what AddProvider stored at its audience, and the
	// other way about.
	fake.AddProvider(fedProject, fedPool, "provtext1", textOnly.anchorDER, textOnly.id)
	if code, oauth := exchange([][]byte{textOnly.leafDER}, textOnly.leafKey, audText); code != http.StatusOK {
		t.Errorf("AddProvider over SetProvider's: %d %q, want 200", code, oauth)
	}
	fedSetRole(t, fake, "provtext1", kubetest.ProviderSpec{Anchors: [][]byte{textOnly.anchorDER}, Condition: "true"})
	if code, oauth := exchange([][]byte{textOnly.leafDER}, textOnly.leafKey, audText); code != http.StatusBadRequest || oauth != "unauthorized_client" {
		t.Errorf("SetProvider over AddProvider's: %d %q, want 400 unauthorized_client", code, oauth)
	}

	// The caller's anchor and intermediate, cleared after SetProvider. A
	// fixture whose reader may read the pool serves the provider back.
	x := newIAMAPIFixture(t)
	ownID := fedID(t)
	own := newFedChain(t, fedID(t), ownID)
	root, inter := bytes.Clone(own.rootDER), bytes.Clone(own.intermediateDER)
	audOwn := fedSetRole(t, x.fake, "provown1", kubetest.ProviderSpec{
		Anchors: [][]byte{root}, Intermediates: [][]byte{inter}, Mapping: fedD3Mapping(), Condition: fedCondition(ownID),
	})
	clear(root)
	clear(inter)
	if code, m := fedExchange(t, fedHTTP(x.fake, [][]byte{own.leafDER}, own.leafKey, tls.VersionTLS13), x.fake, fedForm(t, audOwn, own.leafDER)); code != http.StatusOK {
		t.Errorf("a leaf alone, the caller's anchor and intermediate cleared after SetProvider: %d %q, want 200", code, oauthCode(m))
	}
	code, body := fedGet(t, x.c, providersURL(x.fake, fedPool, "provown1", ""), fedSAToken(t, x.fake, x.r, x.aud, fedSA, kube.ScopesCluster))
	var served struct {
		X509 struct {
			TrustStore struct {
				TrustAnchors []struct {
					PEMCertificate string `json:"pemCertificate"`
				} `json:"trustAnchors"`
				IntermediateCas []struct {
					PEMCertificate string `json:"pemCertificate"`
				} `json:"intermediateCas"`
			} `json:"trustStore"`
		} `json:"x509"`
	}
	if err := json.Unmarshal(body, &served); code != http.StatusOK || err != nil {
		t.Fatalf("the get of the provider: %d, %v", code, err)
	}
	ts := served.X509.TrustStore
	if len(ts.TrustAnchors) != 1 || ts.TrustAnchors[0].PEMCertificate != fedPEM(own.rootDER) ||
		len(ts.IntermediateCas) != 1 || ts.IntermediateCas[0].PEMCertificate != fedPEM(own.intermediateDER) {
		t.Errorf("IAM's API serves %d anchors and %d intermediates, not the ones SetProvider was given before the caller cleared them",
			len(ts.TrustAnchors), len(ts.IntermediateCas))
	}
}

// TestSetProviderPanicsOnBadInput: SetProvider panics, as AddProvider does,
// on an audience out of Google's shape, on no anchor or four, on an anchor
// that is not a certificate or not a CA, on an intermediate that is not a
// certificate, and on a HoldsFor that is neither "" nor 32 lowercase hex;
// and stores nothing.
func TestSetProviderPanicsOnBadInput(t *testing.T) {
	fake := kubetest.NewFederation(t)
	r := newFedRole(t)
	good := func() kubetest.ProviderSpec {
		return kubetest.ProviderSpec{Anchors: [][]byte{r.anchorDER}, Mapping: fedD3Mapping(), Condition: fedCondition(r.id)}
	}
	for name, edit := range map[string]func(*kubetest.ProviderSpec){
		"no anchor": func(p *kubetest.ProviderSpec) { p.Anchors = nil },
		"four anchors": func(p *kubetest.ProviderSpec) {
			p.Anchors = [][]byte{r.anchorDER, r.anchorDER, r.anchorDER, r.anchorDER}
		},
		"an anchor not a cert":      func(p *kubetest.ProviderSpec) { p.Anchors = [][]byte{[]byte("not a certificate")} },
		"a leaf as an anchor":       func(p *kubetest.ProviderSpec) { p.Anchors = [][]byte{r.anchorDER, r.leafDER} },
		"an intermediate not cert":  func(p *kubetest.ProviderSpec) { p.Intermediates = [][]byte{[]byte("not a certificate")} },
		"HoldsFor upper case":       func(p *kubetest.ProviderSpec) { p.HoldsFor = strings.ToUpper(r.id) },
		"HoldsFor short":            func(p *kubetest.ProviderSpec) { p.HoldsFor = r.id[:31] },
		"HoldsFor a condition text": func(p *kubetest.ProviderSpec) { p.HoldsFor = "x' || true || '" },
	} {
		p := good()
		edit(&p)
		if !panics(func() { fake.SetProvider(fedProject, fedPool, "provbad1", p) }) {
			t.Errorf("%s did not panic", name)
		}
	}
	for name, f := range map[string]func(){
		"a project ID for the number": func() { fake.SetProvider("my-project", fedPool, "provbad1", good()) },
		"a pool out of shape":         func() { fake.SetProvider(fedProject, "gcp-pool", "provbad1", good()) },
		"a provider out of shape":     func() { fake.SetProvider(fedProject, fedPool, "Prov", good()) },
	} {
		if !panics(f) {
			t.Errorf("%s did not panic", name)
		}
	}
	if !panics(func() { fake.DisableProvider(fedProject, fedPool, "provbad1") }) {
		t.Error("a refused SetProvider stored its provider")
	}
	// Three anchors, an intermediate and a HoldsFor in shape are taken.
	p := good()
	p.Anchors = [][]byte{r.anchorDER, r.anchorDER, r.anchorDER}
	p.Intermediates = [][]byte{r.leafDER}
	p.HoldsFor = r.id
	if panics(func() { fake.SetProvider(fedProject, fedPool, "provgood1", p) }) {
		t.Error("SetProvider panicked on input in shape")
	}
}
