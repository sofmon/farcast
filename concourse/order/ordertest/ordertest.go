// Package ordertest is a certificate authority for tests. It speaks the real
// protocol (RFC 8555) with the way of checking that FarCast uses, a standing
// DNS record, and it looks at every signature, address and number that the
// protocol asks for. Its certificates are accepted by nobody else.
//
// Its fields make it behave as badly as a real one can.
package ordertest

import (
	"cmp"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Authority is one. Its zero value does not work: see [New].
type Authority struct {
	// Roots is what a visitor's browser has to trust.
	Roots *x509.CertPool

	// Allows says whether the standing record of a hostname names an account.
	// It is asked once for each order, and nil allows everything.
	Allows func(hostname, account string) bool

	// Secrets are the one-time secrets by name. An account is only opened with
	// one, and each works once.
	Secrets map[string][]byte

	// Agreement is the address of the agreement that a new account accepts, ""
	// for /terms on the authority's own host.
	Agreement string

	// Change may alter a certificate before it is signed.
	Change func(*x509.Certificate)

	// Tail is put behind every chain, in PEM.
	Tail []byte

	// Before sees every request first, and answers it itself when it returns
	// true.
	Before func(w http.ResponseWriter, r *http.Request) bool

	// Lasts is how long a certificate is good.
	Lasts time.Duration

	// Steps is how often the client has to ask before something is finished.
	Steps int

	// Lost leaves the order's address out of every answer but the first one, as
	// some authorities do.
	Lost bool

	// Known makes an order ready at once, because the account has shown not long
	// ago that the hostname is its own.
	Known bool

	// Methods are the ways of checking that it offers.
	Methods []string

	// State is the state of an authorization in place of "valid", if it is set.
	// Why is the reason that goes with a refusal, in place of "unauthorized".
	State, Why string

	// Reasons are the reasons for a revocation that it refuses.
	Reasons []int

	// Shared is held while a request is answered, if it is set. So a test may
	// change the other fields while it holds it.
	Shared sync.Locker

	host             string
	root, middle     *x509.Certificate
	rootKey, signing *ecdsa.PrivateKey

	mu       sync.Mutex
	next     int64
	nonces   map[string]bool
	accounts map[string]*account
	orders   map[string]*placed
	issued   []Issued
}

type account struct {
	key    *ecdsa.PublicKey
	closed bool
}

type placed struct {
	hostname, account string
	asked, wanted     bool // the challenge was accepted, the certificate was asked for
	refused           bool
	steps             int
	chain             []byte
}

// Issued is a certificate that was made.
type Issued struct {
	Hostname, Account string
	Serial            *big.Int
	Revoked           bool
	Reason            int // for the revocation
}

// New makes an authority that answers for a host.
func New(host string) *Authority {
	a := &Authority{
		Roots: x509.NewCertPool(), Secrets: map[string][]byte{}, Lasts: 90 * 24 * time.Hour, Methods: []string{"dns-01", "dns-persist-01"},
		host: host, next: 100, nonces: map[string]bool{}, accounts: map[string]*account{}, orders: map[string]*placed{},
	}
	a.rootKey, a.signing = newKey(), newKey()
	ca := func(name string, serial int64) *x509.Certificate {
		return &x509.Certificate{
			SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: name},
			NotBefore: time.Now().Add(-10 * 365 * 24 * time.Hour), NotAfter: time.Now().Add(10 * 365 * 24 * time.Hour),
			IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
		}
	}
	root := ca("a test root", 1)
	a.root = a.sign(root, root, &a.rootKey.PublicKey, a.rootKey)
	a.middle = a.sign(ca("a test authority", 2), a.root, &a.signing.PublicKey, a.rootKey)
	a.Roots.AddCert(a.root)
	return a
}

func newKey() *ecdsa.PrivateKey {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		panic(err)
	}
	return key
}

func (a *Authority) sign(template, parent *x509.Certificate, public any, by *ecdsa.PrivateKey) *x509.Certificate {
	der, err := x509.CreateCertificate(rand.Reader, template, parent, public, by)
	if err != nil {
		panic(err)
	}
	c, err := x509.ParseCertificate(der)
	if err != nil {
		panic(err)
	}
	return c
}

// TLS is the setting of a server that answers under the authority's host.
func (a *Authority) TLS() *tls.Config {
	key := newKey()
	c := a.sign(&x509.Certificate{
		SerialNumber: big.NewInt(3), DNSNames: []string{a.host},
		NotBefore: time.Now().Add(-24 * time.Hour), NotAfter: time.Now().Add(365 * 24 * time.Hour),
	}, a.middle, &key.PublicKey, a.signing)
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{c.Raw, a.middle.Raw}, PrivateKey: key}}}
}

// Issued are the certificates that were made, in order.
func (a *Authority) Issued() []Issued {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.issued)
}

// OrdersFor is how many orders there were for one hostname.
func (a *Authority) OrdersFor(hostname string) (n int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, o := range a.orders {
		if o.hostname == hostname {
			n++
		}
	}
	return n
}

// Orders is how many orders were placed.
func (a *Authority) Orders() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.orders)
}

// Account opens an account without a one-time secret and returns its address.
func (a *Authority) Account(key *ecdsa.PublicKey) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.open(key)
}

// Closed reports whether the account at address was closed.
func (a *Authority) Closed(address string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	of := a.accounts[address]
	return of != nil && of.closed
}

// StillOpen are the addresses of the accounts that nobody has closed.
func (a *Authority) StillOpen() (out []string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for at, of := range a.accounts {
		if !of.closed {
			out = append(out, at)
		}
	}
	slices.Sort(out)
	return out
}

// OpenFor opens an account for key at once, as another client would have it.
func (a *Authority) OpenFor(key *ecdsa.PrivateKey) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.open(&key.PublicKey)
}

func (a *Authority) open(key *ecdsa.PublicKey) string {
	at := a.at("/acct/%d", a.number())
	a.accounts[at] = &account{key: key}
	return at
}

func (a *Authority) number() int64 { a.next++; return a.next }

func (a *Authority) at(path string, args ...any) string {
	return "https://" + a.host + fmt.Sprintf(path, args...)
}

// refusal is an error of the protocol.
type refusal struct {
	status int
	kind   string
}

// Marker is in every text of the authority's errors. No program of FarCast may
// ever show it.
const Marker = "TEXT-FROM-THE-AUTHORITY"

// ServeHTTP answers.
func (a *Authority) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if a.Shared != nil {
		a.Shared.Lock()
		defer a.Shared.Unlock()
	}
	if a.Before != nil && a.Before(w, r) {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	nonce := strconv.FormatInt(a.number(), 36)
	a.nonces[nonce] = true
	w.Header().Set("Replay-Nonce", nonce)

	switch r.URL.Path {
	case "/directory":
		answer(w, http.StatusOK, map[string]any{
			"newNonce": a.at("/nonce"), "newAccount": a.at("/new-acct"), "newOrder": a.at("/new-order"), "revokeCert": a.at("/revoke"),
			"meta": map[string]any{"termsOfService": cmp.Or(a.Agreement, "https://"+a.host+"/terms"), "externalAccountRequired": true},
		})
		return
	case "/nonce":
		w.WriteHeader(http.StatusOK)
		return
	}
	if err := a.signed(w, r); err != nil {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(err.status)
		_ = json.NewEncoder(w).Encode(map[string]any{"type": "urn:ietf:params:acme:error:" + err.kind, "detail": Marker, "status": err.status})
	}
}

func answer(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

type jws struct{ Protected, Payload, Signature string }

type jwk struct{ Crv, Kty, X, Y string }

func (k jwk) public() (*ecdsa.PublicKey, bool) {
	x, err1 := base64.RawURLEncoding.DecodeString(k.X)
	y, err2 := base64.RawURLEncoding.DecodeString(k.Y)
	if err1 != nil || err2 != nil || k.Kty != "EC" || k.Crv != "P-256" {
		return nil, false
	}
	key, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), slices.Concat([]byte{4}, x, y))
	return key, err == nil
}

// signed answers a request that carries a signature, which is every other one.
func (a *Authority) signed(w http.ResponseWriter, r *http.Request) *refusal {
	raw, _ := io.ReadAll(r.Body)
	var body jws
	var head struct {
		Alg, Nonce, URL, KID string
		JWK                  *jwk
	}
	protected, payload := []byte(nil), []byte(nil)
	if json.Unmarshal(raw, &body) != nil || r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/jose+json" ||
		!decode(body.Protected, &protected) || !decode(body.Payload, &payload) || json.Unmarshal(protected, &head) != nil {
		return &refusal{http.StatusBadRequest, "malformed"}
	}
	if !a.nonces[head.Nonce] {
		return &refusal{http.StatusBadRequest, "badNonce"}
	}
	delete(a.nonces, head.Nonce)
	if head.URL != a.at("%s", r.URL.Path) || (head.JWK == nil) == (head.KID == "") {
		return &refusal{http.StatusUnauthorized, "unauthorized"}
	}

	// Only a new account, and a revocation with the certificate's own key, are
	// signed with a key that comes along.
	var key *ecdsa.PublicKey
	if head.JWK != nil {
		k, ok := head.JWK.public()
		if !ok || r.URL.Path != "/new-acct" {
			return &refusal{http.StatusBadRequest, "badPublicKey"}
		}
		key = k
	} else {
		who := a.accounts[head.KID]
		if who == nil {
			return &refusal{http.StatusBadRequest, "accountDoesNotExist"}
		}
		if who.closed {
			return &refusal{http.StatusUnauthorized, "unauthorized"}
		}
		key = who.key
	}
	sum := sha256.Sum256([]byte(body.Protected + "." + body.Payload))
	var sig []byte
	if head.Alg != "ES256" || !decode(body.Signature, &sig) || len(sig) != 64 ||
		!ecdsa.Verify(key, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		return &refusal{http.StatusBadRequest, "malformed"}
	}

	if head.JWK != nil {
		return a.newAccount(w, key, *head.JWK, payload)
	}
	kind, id, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	switch kind {
	case "acct":
		if a.at("%s", r.URL.Path) != head.KID {
			return &refusal{http.StatusUnauthorized, "unauthorized"}
		}
		if strings.Contains(string(payload), `"deactivated"`) {
			a.accounts[head.KID].closed = true
		}
		answer(w, http.StatusOK, map[string]any{"status": "valid"})
		return nil
	case "new-order":
		return a.newOrder(w, head.KID, payload)
	case "revoke":
		return a.revoke(head.KID, payload)
	}
	o := a.orders[id]
	if o == nil || o.account != head.KID {
		return &refusal{http.StatusNotFound, "malformed"}
	}
	// To read something is to send nothing (RFC 8555, section 6.3). An empty
	// group would ask for a change.
	if want := map[string]string{"chall": "{}"}[kind]; kind != "finalize" && string(payload) != want {
		return &refusal{http.StatusBadRequest, "malformed"}
	}
	switch kind {
	case "authz":
		a.authorization(w, id, o)
	case "chall":
		o.asked, o.steps = true, a.Steps
		o.refused = a.Allows != nil && !a.Allows(o.hostname, o.account)
		answer(w, http.StatusOK, a.challenge(id, "dns-persist-01", "processing"))
	case "order":
		if o.steps > 0 {
			o.steps--
		}
		a.show(w, http.StatusOK, id, o, !a.Lost)
	case "finalize":
		return a.finalize(w, id, o, payload)
	case "cert":
		w.Header().Set("Content-Type", "application/pem-certificate-chain")
		_, _ = w.Write(o.chain)
	default:
		return &refusal{http.StatusNotFound, "malformed"}
	}
	return nil
}

func decode(s string, to *[]byte) bool {
	b, err := base64.RawURLEncoding.DecodeString(s)
	*to = b
	return err == nil
}

func (a *Authority) newAccount(w http.ResponseWriter, key *ecdsa.PublicKey, own jwk, payload []byte) *refusal {
	for at, who := range a.accounts {
		if who.key.Equal(key) {
			w.Header().Set("Location", at)
			answer(w, http.StatusOK, map[string]any{"status": "valid"})
			return nil
		}
	}
	var v struct {
		TermsOfServiceAgreed   bool
		Contact                []string
		ExternalAccountBinding *jws
	}
	if json.Unmarshal(payload, &v) != nil || !v.TermsOfServiceAgreed {
		return &refusal{http.StatusForbidden, "userActionRequired"}
	}
	if len(v.Contact) > 0 || v.ExternalAccountBinding == nil {
		return &refusal{http.StatusForbidden, "externalAccountRequired"}
	}
	var protected, inner, mac []byte
	var head struct{ Alg, URL, KID string }
	var theirs jwk
	b := v.ExternalAccountBinding
	if !decode(b.Protected, &protected) || !decode(b.Payload, &inner) || !decode(b.Signature, &mac) ||
		json.Unmarshal(protected, &head) != nil || json.Unmarshal(inner, &theirs) != nil {
		return &refusal{http.StatusBadRequest, "malformed"}
	}
	secret, ok := a.Secrets[head.KID]
	want := hmac.New(sha256.New, secret)
	want.Write([]byte(b.Protected + "." + b.Payload))
	if !ok || head.Alg != "HS256" || head.URL != a.at("/new-acct") || theirs != own || !hmac.Equal(want.Sum(nil), mac) {
		return &refusal{http.StatusForbidden, "externalAccountRequired"}
	}
	delete(a.Secrets, head.KID)
	w.Header().Set("Location", a.open(key))
	answer(w, http.StatusCreated, map[string]any{"status": "valid"})
	return nil
}

func (a *Authority) newOrder(w http.ResponseWriter, by string, payload []byte) *refusal {
	var v struct {
		Identifiers []struct{ Type, Value string }
	}
	if json.Unmarshal(payload, &v) != nil || len(v.Identifiers) != 1 || v.Identifiers[0].Type != "dns" {
		return &refusal{http.StatusBadRequest, "malformed"}
	}
	id := strconv.FormatInt(a.number(), 10)
	a.orders[id] = &placed{hostname: v.Identifiers[0].Value, account: by, asked: a.Known}
	a.show(w, http.StatusCreated, id, a.orders[id], true)
	return nil
}

func (a *Authority) show(w http.ResponseWriter, status int, id string, o *placed, address bool) {
	if address {
		w.Header().Set("Location", a.at("/order/%s", id))
	}
	v := map[string]any{
		"status": "pending", "identifiers": []map[string]string{{"type": "dns", "value": o.hostname}},
		"authorizations": []string{a.at("/authz/%s", id)}, "finalize": a.at("/finalize/%s", id),
	}
	switch {
	case o.refused:
		v["status"] = "invalid"
		v["error"] = map[string]any{"type": "urn:ietf:params:acme:error:unauthorized", "detail": Marker, "status": 403}
	case o.wanted && o.steps == 0:
		v["status"], v["certificate"] = "valid", a.at("/cert/%s", id)
	case o.wanted:
		v["status"] = "processing"
	case o.asked && o.steps == 0:
		v["status"] = "ready"
	}
	answer(w, status, v)
}

func (a *Authority) challenge(id, method, status string) map[string]any {
	return map[string]any{
		"type": method, "url": a.at("/chall/%s", id), "status": status, "token": "unused",
		"accounturi": a.orders[id].account, "issuer-domain-names": []string{"pki.goog"},
	}
}

func (a *Authority) authorization(w http.ResponseWriter, id string, o *placed) {
	status := "pending"
	switch {
	case o.refused:
		status = "invalid"
	case o.asked && o.steps == 0:
		status = cmp.Or(a.State, "valid")
	case o.asked:
		o.steps--
	}
	var ways []map[string]any
	for _, m := range a.Methods {
		way := a.challenge(id, m, status)
		if o.refused {
			way["error"] = map[string]any{"type": "urn:ietf:params:acme:error:" + cmp.Or(a.Why, "unauthorized"), "detail": Marker, "status": 403}
		}
		ways = append(ways, way)
	}
	answer(w, http.StatusOK, map[string]any{
		"identifier": map[string]string{"type": "dns", "value": o.hostname}, "status": status, "challenges": ways,
	})
}

func (a *Authority) finalize(w http.ResponseWriter, id string, o *placed, payload []byte) *refusal {
	var v struct{ CSR string }
	var der []byte
	if !o.asked || o.steps > 0 || o.refused || o.wanted {
		return &refusal{http.StatusForbidden, "orderNotReady"}
	}
	if json.Unmarshal(payload, &v) != nil || !decode(v.CSR, &der) {
		return &refusal{http.StatusBadRequest, "badCSR"}
	}
	r, err := x509.ParseCertificateRequest(der)
	if err != nil || r.CheckSignature() != nil || !slices.Equal(r.DNSNames, []string{o.hostname}) || r.Subject.CommonName != "" {
		return &refusal{http.StatusBadRequest, "badCSR"}
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(a.number()), DNSNames: r.DNSNames,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(a.Lasts - time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	if a.Change != nil {
		a.Change(template)
	}
	leaf := a.sign(template, a.middle, r.PublicKey, a.signing)
	for _, c := range []*x509.Certificate{leaf, a.middle} {
		o.chain = append(o.chain, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Raw})...)
	}
	o.chain = append(o.chain, a.Tail...)
	a.issued = append(a.issued, Issued{Hostname: o.hostname, Account: o.account, Serial: leaf.SerialNumber})
	o.wanted, o.steps = true, a.Steps
	a.show(w, http.StatusOK, id, o, !a.Lost)
	return nil
}

func (a *Authority) revoke(by string, payload []byte) *refusal {
	var v struct {
		Certificate string
		Reason      int
	}
	var der []byte
	if json.Unmarshal(payload, &v) != nil || !decode(v.Certificate, &der) {
		return &refusal{http.StatusBadRequest, "malformed"}
	}
	c, err := x509.ParseCertificate(der)
	if err != nil {
		return &refusal{http.StatusBadRequest, "malformed"}
	}
	for i := range a.issued {
		is := &a.issued[i]
		if is.Serial.Cmp(c.SerialNumber) != 0 {
			continue
		}
		switch {
		case slices.Contains(a.Reasons, v.Reason):
			return &refusal{http.StatusBadRequest, "badRevocationReason"}
		// The account that got it, or one that has shown since then that it may
		// have certificates for the hostname (RFC 8555, section 7.6).
		case is.Account != by && !a.proved(is.Hostname, by):
			return &refusal{http.StatusForbidden, "unauthorized"}
		case is.Revoked:
			return &refusal{http.StatusBadRequest, "alreadyRevoked"}
		}
		is.Revoked, is.Reason = true, v.Reason
		return nil
	}
	return &refusal{http.StatusNotFound, "malformed"}
}

func (a *Authority) proved(hostname, by string) bool {
	for _, o := range a.orders {
		if o.hostname == hostname && o.account == by && o.asked && !o.refused {
			return true
		}
	}
	return false
}
