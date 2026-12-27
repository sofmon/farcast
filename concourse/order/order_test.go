package order_test

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sofmon/farcast/concourse/authority"
	"github.com/sofmon/farcast/concourse/certstatus"
	"github.com/sofmon/farcast/concourse/order"
	"github.com/sofmon/farcast/concourse/order/ordertest"
)

const hostname = "site.example"

func newKey(t *testing.T, curve elliptic.Curve) *ecdsa.PrivateKey {
	t.Helper()
	key, err := ecdsa.GenerateKey(curve, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

type world struct {
	*testing.T
	authority *ordertest.Authority
	network   *ordertest.Network
	way       order.Way
	google    authority.Authority
	key       *ecdsa.PrivateKey
	account   string
	client    *order.Client
}

// in runs a test in a bubble, with an account that is open.
func in(t *testing.T, f func(*world)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		google, err := authority.ByName(authority.Google)
		if err != nil {
			t.Fatal(err)
		}
		w := &world{T: t, google: google, authority: ordertest.New(google.Host), key: newKey(t, elliptic.P256())}
		w.way, w.network = w.authority.Serve(t)
		w.account = w.authority.Account(&w.key.PublicKey)
		w.client = order.New(google, w.account, w.key, w.way)
		f(w)
	})
}

// wants checks the problem, and that no error says anything from outside.
func wants(t *testing.T, err error, want certstatus.Problem) {
	t.Helper()
	if err == nil || order.Problem(err) != want {
		t.Errorf("the error is %v, want %s", err, want)
	}
	noWords(t, err)
}

func noWords(t *testing.T, err error) {
	t.Helper()
	for ; err != nil; err = errors.Unwrap(err) {
		for _, bad := range []string{ordertest.Marker, hostname, "pki.goog", "203.0.113", "http"} {
			if strings.Contains(err.Error(), bad) {
				t.Errorf("the error %q says %q", err, bad)
			}
		}
	}
}

// good checks what came for the hostname and the key.
func (w *world) good(chain [][]byte, err error, key *ecdsa.PrivateKey) *x509.Certificate {
	w.Helper()
	if err != nil {
		w.Fatal(err)
	}
	if len(chain) != 2 {
		w.Fatalf("the chain has %d certificates", len(chain))
	}
	leaf, err1 := x509.ParseCertificate(chain[0])
	middle, err2 := x509.ParseCertificate(chain[1])
	if err1 != nil || err2 != nil {
		w.Fatal(err1, err2)
	}
	between := x509.NewCertPool()
	between.AddCert(middle)
	if _, err := leaf.Verify(x509.VerifyOptions{DNSName: hostname, Roots: w.authority.Roots, Intermediates: between}); err != nil {
		w.Error(err)
	}
	if !key.PublicKey.Equal(leaf.PublicKey) {
		w.Error("the certificate is for another key")
	}
	return leaf
}

func TestAnOrder(t *testing.T) {
	for name, change := range map[string]func(*ordertest.Authority){
		"at once":              func(*ordertest.Authority) {},
		"with waiting":         func(a *ordertest.Authority) { a.Steps = 3 },
		"without its address":  func(a *ordertest.Authority) { a.Steps, a.Lost = 3, true },
		"finished, no address": func(a *ordertest.Authority) { a.Lost = true },
		"known already": func(a *ordertest.Authority) {
			a.Known = true
			a.Before = func(_ http.ResponseWriter, r *http.Request) bool {
				if strings.HasPrefix(r.URL.Path, "/chall/") {
					t.Error("it asks to be checked once more")
				}
				return false
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			in(t, func(w *world) {
				change(w.authority)
				key := newKey(t, elliptic.P384())
				chain, err := w.client.Order(w.Context(), hostname, key)
				w.good(chain, err, key)
				if n := w.authority.Orders(); n != 1 {
					t.Errorf("there were %d orders for one certificate", n)
				}
			})
		})
	}
}

// Any one answer can get lost. After the certificate was asked for, it is still
// fetched, because the authority has made and counted it.
func TestALostAnswer(t *testing.T) {
	for _, path := range []string{"/finalize/", "/cert/"} {
		in(t, func(w *world) {
			w.authority.Steps = 2
			w.authority.Before = func(_ http.ResponseWriter, r *http.Request) bool {
				if strings.HasPrefix(r.URL.Path, path) && w.network.Lost() == 0 {
					w.network.Lose(3) // and the two after it
				}
				return false
			}
			key := newKey(w.T, elliptic.P384())
			chain, err := w.client.Order(w.Context(), hostname, key)
			w.good(chain, err, key)
			if n := w.authority.Orders(); n != 1 || w.network.Lost() != 3 {
				t.Errorf("%s: %d orders, %d lost answers", path, n, w.network.Lost())
			}
		})
	}
}

func TestWhatGoesWrong(t *testing.T) {
	says := func(path string, status int, kind string, header ...string) func(*world) {
		return func(w *world) {
			w.authority.Before = func(rw http.ResponseWriter, r *http.Request) bool {
				if !strings.HasPrefix(r.URL.Path, path) {
					return false
				}
				for i := 0; i < len(header); i += 2 {
					rw.Header().Set(header[i], header[i+1])
				}
				rw.WriteHeader(status)
				_ = json.NewEncoder(rw).Encode(map[string]any{"type": "urn:ietf:params:acme:error:" + kind, "detail": ordertest.Marker, "status": status})
				return true
			}
		}
	}
	tests := []struct {
		name   string
		change func(*world)
		want   certstatus.Problem
		after  time.Duration
	}{
		{"no way", func(w *world) { w.network.Down.Store(true) }, certstatus.NoWay, 0},
		{"another account in the records", func(w *world) { w.authority.Allows = func(string, string) bool { return false } }, certstatus.Refused, 0},
		{"another way of checking", func(w *world) { w.authority.Methods = []string{"http-01", "dns-01"} }, certstatus.NoMethod, 0},
		{"no way of checking", func(w *world) { w.authority.Methods = nil }, certstatus.NoMethod, 0},
		{"an unknown account", func(w *world) {
			w.client = order.New(w.google, "https://"+w.google.Host+"/acct/7", w.key, w.way)
		}, certstatus.Account, 0},
		{"a closed account", func(w *world) {
			if err := w.client.Close(w.Context()); err != nil {
				w.Fatal(err)
			}
		}, certstatus.Account, 0},
		{"the name is refused", says("/new-order", 400, "rejectedIdentifier"), certstatus.Refused, 0},
		{"the CAA record", says("/finalize/", 403, "caa"), certstatus.Refused, 0},
		{"too many", says("/new-order", 429, "rateLimited", "Retry-After", "7200"), certstatus.TooMany, 2 * time.Hour},
		{"too many, without a time", says("/new-order", 429, "rateLimited"), certstatus.TooMany, 0},
		{"too many, for longer than anybody lives", says("/new-order", 429, "rateLimited", "Retry-After", "99999999999"), certstatus.TooMany, 365 * 24 * time.Hour},
		{"it is down", says("/", 503, "serverInternal"), certstatus.NoWay, 0},
		{"something unheard of", says("/new-order", 418, "teapot"), certstatus.Other, 0},
		{"no JSON", func(w *world) {
			w.authority.Before = func(rw http.ResponseWriter, r *http.Request) bool {
				_, _ = fmt.Fprint(rw, "<html>"+ordertest.Marker)
				return true
			}
		}, certstatus.Other, 0},
		{"an answer without an end", func(w *world) {
			w.authority.Before = func(rw http.ResponseWriter, r *http.Request) bool {
				if r.URL.Path != "/directory" {
					return false
				}
				_, _ = fmt.Fprint(rw, `{"newOrder":"`)
				for {
					if _, err := rw.Write([]byte(strings.Repeat("a", 32<<10))); err != nil {
						return true
					}
				}
			}
		}, certstatus.Other, 0},
		{"somewhere else", func(w *world) {
			w.authority.Before = func(rw http.ResponseWriter, r *http.Request) bool {
				if r.URL.Path != "/directory" {
					return false
				}
				_, _ = fmt.Fprintf(rw, `{"newNonce":"https://%s/nonce","newOrder":"https://%s.evil.example/new-order"}`, w.google.Host, w.google.Host)
				return true
			}
		}, certstatus.Other, 0},
		{"without encryption", func(w *world) {
			w.authority.Before = func(rw http.ResponseWriter, r *http.Request) bool {
				if r.URL.Path != "/directory" {
					return false
				}
				_, _ = fmt.Fprintf(rw, `{"newNonce":"https://%s/nonce","newOrder":"http://%s/new-order"}`, w.google.Host, w.google.Host)
				return true
			}
		}, certstatus.Other, 0},
		{"a redirect", func(w *world) {
			w.authority.Before = func(rw http.ResponseWriter, r *http.Request) bool {
				http.Redirect(rw, r, "https://evil.example/", http.StatusFound)
				return true
			}
		}, certstatus.Other, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in(t, func(w *world) {
				tt.change(w)
				began := time.Now()
				_, err := w.client.Order(w.Context(), hostname, newKey(t, elliptic.P384()))
				wants(t, err, tt.want)
				var e *order.Error
				if errors.As(err, &e) && e.After.Round(time.Second) != tt.after {
					t.Errorf("it asks us to wait %v, want %v", e.After, tt.after)
				}
				// Whatever it is, another hostname's turn comes soon.
				if took := time.Since(began); took > time.Minute {
					t.Errorf("that took %v", took)
				}
				// And nothing went anywhere else, or could be read on the way.
				for _, to := range w.network.Dialed() {
					if to != w.google.Host+":443" {
						t.Errorf("it called %s", to)
					}
				}
			})
		})
	}
}

// An authority that never finishes is left at the caller's deadline, and it is
// not asked all the time until then.
func TestItNeverFinishes(t *testing.T) {
	for name, header := range map[string]string{
		"says nothing": "", "says to come back in a year": "31536000", "says at once": "0", "says yesterday": "Tue, 24 Dec 1996 10:00:00 GMT", "nonsense": "soon",
	} {
		t.Run(name, func(t *testing.T) {
			in(t, func(w *world) {
				w.authority.Steps = 1 << 30
				var asked atomic.Int64
				w.authority.Before = func(rw http.ResponseWriter, _ *http.Request) bool {
					asked.Add(1)
					if header != "" {
						rw.Header().Set("Retry-After", header)
					}
					return false
				}
				ctx, cancel := context.WithTimeout(w.Context(), 10*time.Minute)
				defer cancel()
				_, err := w.client.Order(ctx, hostname, newKey(t, elliptic.P384()))
				wants(t, err, certstatus.TooSlow)
				if n := asked.Load(); n > 700 || n < 40 {
					t.Errorf("it was asked %d times in ten minutes", n)
				}
			})
		})
	}
}

// The number that a request has to carry can be refused once in a while.
func TestAnUsedNumber(t *testing.T) {
	in(t, func(w *world) {
		n := 0
		w.authority.Before = func(rw http.ResponseWriter, r *http.Request) bool {
			if r.Method != http.MethodPost {
				return false
			}
			if n++; n%3 != 1 {
				return false
			}
			rw.WriteHeader(http.StatusBadRequest)
			_, _ = fmt.Fprint(rw, `{"type":"urn:ietf:params:acme:error:badNonce"}`)
			return true
		}
		key := newKey(t, elliptic.P384())
		chain, err := w.client.Order(w.Context(), hostname, key)
		w.good(chain, err, key)
	})
}

func TestReach(t *testing.T) {
	in(t, func(w *world) {
		w.network.Down.Store(true)
		wants(t, w.client.Reach(w.Context()), certstatus.NoWay)
		w.network.Down.Store(false)
		// The same client, a minute later.
		if err := w.client.Reach(w.Context()); err != nil {
			t.Error(err)
		}
		if w.authority.Orders() != 0 {
			t.Error("asking for the way was an order")
		}
	})
}

// A program that has no way out gets a word from the proxy, and no word of it
// goes further.
func TestTheProxyRefuses(t *testing.T) {
	for _, status := range []int{403, 407, 502} {
		in(t, func(w *world) {
			var asked *http.Request
			proxy := ordertest.Proxy(w.T, func(rw http.ResponseWriter, r *http.Request) {
				asked = r
				rw.Header().Set("X", ordertest.Marker)
				http.Error(rw, ordertest.Marker, status)
			})
			c := order.New(w.google, "", w.key, proxy)
			wants(t, c.Reach(w.Context()), certstatus.NoWay)
			if asked == nil || asked.Method != http.MethodConnect || asked.Host != w.google.Host+":443" {
				t.Fatalf("the proxy was asked %+v", asked)
			}
			if name, secret, ok := parseProxyAuth(asked); !ok || name != "concourse-renewer" || secret != "a credential" {
				t.Errorf("it showed %q %q", name, secret)
			}
		})
	}
}

func parseProxyAuth(r *http.Request) (name, secret string, ok bool) {
	copied := &http.Request{Header: http.Header{"Authorization": r.Header["Proxy-Authorization"]}}
	return copied.BasicAuth()
}

func TestRevoke(t *testing.T) {
	in(t, func(w *world) {
		key := newKey(t, elliptic.P384())
		chain, err := w.client.Order(w.Context(), hostname, key)
		w.good(chain, err, key)

		// Another account may not, until it has shown that the hostname is its own.
		second := newKey(t, elliptic.P256())
		other := order.New(w.google, w.authority.Account(&second.PublicKey), second, w.way)
		wants(t, other.Revoke(w.Context(), chain[0]), certstatus.Refused)
		if w.authority.Issued()[0].Revoked {
			t.Fatal("a stranger's account revoked it")
		}
		if _, err := other.Order(w.Context(), hostname, newKey(t, elliptic.P384())); err != nil {
			t.Fatal(err)
		}
		w.authority.Reasons = []int{1} // "the key is known to others"
		if err := other.Revoke(w.Context(), chain[0]); err != nil {
			t.Error(err)
		}
		if i := w.authority.Issued(); !i[0].Revoked || i[0].Reason != 0 || i[1].Revoked {
			t.Errorf("%+v", i)
		}
		// Twice is not an error, and a new program may ask too.
		again := order.New(w.google, w.account, w.key, w.way)
		if err := again.Revoke(w.Context(), chain[0]); err != nil {
			t.Error(err)
		}
		got := w.authority.Issued()
		if !got[0].Revoked || got[1].Revoked {
			t.Errorf("revoked are %v", got)
		}
		wants(t, w.client.Revoke(w.Context(), []byte("no certificate")), certstatus.Other)
	})
}

// It says that the key is known to others, where the authority takes that.
func TestTheReasonForARevocation(t *testing.T) {
	in(t, func(w *world) {
		key := newKey(t, elliptic.P384())
		chain, err := w.client.Order(w.Context(), hostname, key)
		w.good(chain, err, key)
		if err := w.client.Revoke(w.Context(), chain[0]); err != nil {
			t.Error(err)
		}
		if i := w.authority.Issued()[0]; !i.Revoked || i.Reason != 1 {
			t.Errorf("%+v", i)
		}
	})
}

func TestTheAccount(t *testing.T) {
	in(t, func(w *world) {
		w.authority.Secrets["the name"] = []byte("the secret")
		key := newKey(t, elliptic.P256())
		c := order.New(w.google, "", key, w.way)
		terms, err := c.Terms(w.Context())
		if err != nil || terms != "https://"+w.google.Host+"/terms" {
			t.Errorf("the agreement is at %q, %v", terms, err)
		}
		_, err = c.Open(w.Context(), terms, "the name", []byte("not the secret"))
		wants(t, err, certstatus.Account)
		// Nobody accepts an agreement that no human saw.
		_, err = c.Open(w.Context(), terms+"/older", "the name", []byte("the secret"))
		wants(t, err, certstatus.Agreement)
		account, err := c.Open(w.Context(), terms, "the name", []byte("the secret"))
		if err != nil {
			t.Fatal(err)
		}
		if a, err := authority.ByAccount(account); err != nil || a.Name != authority.Google {
			t.Errorf("the account is %q", account)
		}
		// The secret works once. The same key finds its account again.
		repeated, err := order.New(w.google, "", key, w.way).Open(w.Context(), terms, "the name", []byte("the secret"))
		if err != nil || repeated != account {
			t.Errorf("the second time it is %q, %v, and it was %q", repeated, err, account)
		}
		_, err = order.New(w.google, "", newKey(t, elliptic.P256()), w.way).Open(w.Context(), terms, "the name", []byte("the secret"))
		wants(t, err, certstatus.Account)

		site := newKey(t, elliptic.P384())
		chain, err := c.Order(w.Context(), hostname, site)
		w.good(chain, err, site)

		if err := c.Close(w.Context()); err != nil {
			t.Error(err)
		}
		_, err = c.Order(w.Context(), hostname, site)
		wants(t, err, certstatus.Account)
	})
}

// The address of the account goes into the operator's DNS records and into the
// route record. So it is only taken from the authority's own host.
func TestAnAccountSomewhereElse(t *testing.T) {
	for _, at := range []string{"https://evil.example/acct/1", "", "https://dv.acme-v02.test-api.pki.goog/acct/1", "/acct/1"} {
		in(t, func(w *world) {
			w.authority.Before = func(rw http.ResponseWriter, r *http.Request) bool {
				if r.URL.Path != "/new-acct" {
					return false
				}
				rw.Header().Set("Location", at)
				rw.WriteHeader(http.StatusCreated)
				_, _ = fmt.Fprint(rw, `{"status":"valid"}`)
				return true
			}
			got, err := order.New(w.google, "", newKey(t, elliptic.P256()), w.way).Open(w.Context(), "https://"+w.google.Host+"/terms", "n", []byte("s"))
			if err == nil {
				t.Errorf("%q was taken as %q", at, got)
			}
			noWords(t, err)
		})
	}
}

func TestTheAgreementsAddress(t *testing.T) {
	for terms, want := range map[string]bool{
		"": true, "https://pki.goog/terms.pdf": true,
		"http://pki.goog/": false, "https://pki.goog/\x1b[2J": false, "https://a b/": false, "javascript:alert(1)": false, "https://me@pki.goog/": false, "https://pki.goog/ü": false,
	} {
		in(t, func(w *world) {
			w.authority.Before = func(rw http.ResponseWriter, _ *http.Request) bool {
				_ = json.NewEncoder(rw).Encode(map[string]any{"newOrder": "https://x/", "meta": map[string]string{"termsOfService": terms}})
				return true
			}
			got, err := w.client.Terms(w.Context())
			if (err == nil) != want || want && got != terms {
				t.Errorf("%q: %q, %v", terms, got, err)
			}
		})
	}
}

func TestWait(t *testing.T) {
	for _, tt := range []struct{ asked, own, want time.Duration }{
		{0, time.Hour, time.Hour}, {2 * time.Hour, time.Hour, 2 * time.Hour}, {time.Minute, time.Hour, time.Hour}, {9000 * time.Hour, time.Hour, 24 * time.Hour},
	} {
		if got := order.Wait(&order.Error{After: tt.asked}, tt.own); got != tt.want {
			t.Errorf("asked for %v, own %v: %v", tt.asked, tt.own, got)
		}
	}
	if order.Wait(errors.New("x"), time.Second) != time.Second || order.Problem(errors.New("x")) != certstatus.Other {
		t.Error("an error of somebody else has no wish and no problem of ours")
	}
	if !slices.Contains([]certstatus.Problem{certstatus.Other}, order.Problem(&order.Error{})) {
		t.Error("an empty problem would not be written into the status")
	}
}

// The key is saved before there is an account, so it has a file of its own.
func TestTheAccountKeyAlone(t *testing.T) {
	key, err := order.NewAccountKey()
	if err != nil {
		t.Fatal(err)
	}
	file, err := order.EncodeAccountKey(key)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := order.ParseAccountKey(file); err != nil || !got.Equal(key) {
		t.Errorf("the key did not come back: %v", err)
	}
	files, err := order.Account{Address: "https://dv.acme-v02.api.pki.goog/acct/1", Key: key}.Files()
	if err != nil || !bytes.Equal(files[order.KeyFile], file) {
		t.Errorf("the account has another file for the same key: %v", err)
	}
	if other, err := order.NewAccountKey(); err != nil || other.Equal(key) {
		t.Errorf("two new keys are the same: %v", err)
	}
	for name, bad := range map[string][]byte{"nothing": nil, "text": []byte("x"), "text behind it": append(bytes.Clone(file), 'x')} {
		if got, err := order.ParseAccountKey(bad); err == nil || got != nil {
			t.Errorf("%s was read as a key", name)
		}
	}
	if file, err := order.EncodeAccountKey(nil); err == nil || file != nil {
		t.Error("no key was written")
	}
}

func TestAccountFiles(t *testing.T) {
	const at = "https://dv.acme-v02.api.pki.goog/acct/1"
	account := order.Account{Address: at, Key: newKey(t, elliptic.P256())}
	files, err := account.Files()
	if err != nil {
		t.Fatal(err)
	}
	key := files[order.KeyFile]
	got, err := order.ParseAccount(files[order.AddressFile], key)
	if err != nil || got.Address != at || !got.Key.Equal(account.Key) || len(files) != 2 {
		t.Errorf("the account came back as %+v, %v", got.Address, err)
	}

	der, err := x509.MarshalPKCS8PrivateKey(newKey(t, elliptic.P384()))
	if err != nil {
		t.Fatal(err)
	}
	for name, bad := range map[string]struct{ address, key []byte }{
		"another curve":     {[]byte(at), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})},
		"text behind it":    {[]byte(at), append(bytes.Clone(key), 'x')},
		"text before it":    {[]byte(at), append([]byte("x\n"), key...)},
		"no key":            {[]byte(at), nil},
		"a certificate":     {[]byte(at), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})},
		"damaged":           {[]byte(at), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der[:40]})},
		"another authority": {[]byte("https://acme.evil.example/acct/1"), key},
		"a line at the end": {[]byte(at + "\n"), key},
		"no address":        {nil, key},
	} {
		if _, err := order.ParseAccount(bad.address, bad.key); err == nil || strings.Contains(err.Error(), "evil") {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, bad := range map[string]order.Account{
		"another curve": {Address: at, Key: newKey(t, elliptic.P384())}, "no key": {Address: at}, "no address": {Key: account.Key},
	} {
		if _, err := bad.Files(); err == nil {
			t.Errorf("%s was written", name)
		}
	}
}
