package store

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sofmon/farcast/datasphere"
	"github.com/sofmon/farcast/datasphere/keyholder"
	"github.com/sofmon/farcast/fatline/identity"
)

// What no error may repeat: the names in a key and the content under it.
const (
	canaryKey     = Prefix + "work/canaryowner/canarytask/0001"
	canaryContent = "canarycontent: summarise the board minutes"
)

// cloud is an object store in memory. The keyholder in these tests is the real
// one, so what the client meets is its real encryption and its real answers.
type cloud struct {
	datasphere.Provider

	mu      sync.Mutex
	objects map[string]datasphere.Object
	down    error
}

func (c *cloud) Put(_ context.Context, _ string, o datasphere.Object) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.down != nil {
		return c.down
	}
	c.objects[o.Name] = o
	return nil
}

func (c *cloud) Get(_ context.Context, _, name string) (*datasphere.Object, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.down != nil {
		return nil, c.down
	}
	o, ok := c.objects[name]
	if !ok {
		return nil, datasphere.ErrObjectNotFound
	}
	return &o, nil
}

func (c *cloud) GetStream(ctx context.Context, bucket, name string, offset, length int64) (io.ReadCloser, error) {
	o, err := c.Get(ctx, bucket, name)
	if err != nil {
		return nil, err
	}
	data := o.Data[min(offset, int64(len(o.Data))):]
	if length >= 0 {
		data = data[:min(length, int64(len(data)))]
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func (c *cloud) List(_ context.Context, _, prefix string) ([]datasphere.ObjectInfo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.down != nil {
		return nil, c.down
	}
	var out []datasphere.ObjectInfo
	for name, o := range c.objects {
		if strings.HasPrefix(name, prefix) {
			out = append(out, datasphere.ObjectInfo{Name: name, Size: int64(len(o.Data)), Meta: o.Meta})
		}
	}
	return out, nil
}

func (c *cloud) Delete(_ context.Context, _, name string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.down != nil {
		return c.down
	}
	delete(c.objects, name)
	return nil
}

// change replaces the one stored object.
func (c *cloud) change(t *testing.T, f func(datasphere.Object) datasphere.Object) {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.objects) != 1 {
		t.Fatalf("the cloud holds %d objects; this wants one", len(c.objects))
	}
	for name, o := range c.objects {
		delete(c.objects, name)
		o = f(o)
		c.objects[o.Name] = o
	}
}

// instance is one with a keyholder: its CA, and the data and status ports as
// datasphered serves them.
type instance struct {
	m      *identity.Material
	vault  *keyholder.Vault
	keys   datasphere.Keyring
	cloud  *cloud
	data   *httptest.Server
	status *httptest.Server
	// conns counts the connections the data port was given.
	conns atomic.Int32
}

func newInstance(t *testing.T) *instance {
	t.Helper()
	m, err := identity.Mint("prod")
	if err != nil {
		t.Fatal(err)
	}
	in := &instance{m: m, vault: keyholder.New("prod"), cloud: &cloud{objects: map[string]datasphere.Object{}}}

	own, err := datasphere.NewSystemScope(datasphere.AllThing)
	if err != nil {
		t.Fatal(err)
	}
	if in.keys, err = datasphere.NewKeyring(); err != nil {
		t.Fatal(err)
	}
	if in.keys, err = in.keys.AddScope(own); err != nil {
		t.Fatal(err)
	}
	in.unseal(t, 1)

	srv, err := keyholder.NewServer(keyholder.Config{
		Instance: "prod", Vault: in.vault, Log: slog.New(slog.DiscardHandler),
		Stores: func(s datasphere.Scope) (*datasphere.Store, error) {
			return datasphere.NewStore(in.cloud, "farcast-test-bucket", s.Keyring())
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	in.data = httptest.NewUnstartedServer(srv.DataHandler())
	in.data.TLS = keyholder.DataTLS(in.serverLeaf(t), in.pool(t), keyholder.AllowData("prod"))
	in.data.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			in.conns.Add(1)
		}
	}
	in.data.Config.ErrorLog = slog.NewLogLogger(slog.DiscardHandler, slog.LevelError)
	in.data.StartTLS()
	t.Cleanup(in.data.Close)
	in.status = httptest.NewServer(srv.StatusHandler())
	t.Cleanup(in.status.Close)
	return in
}

func (in *instance) unseal(t *testing.T, generation uint64) {
	t.Helper()
	b, err := datasphere.NewBundle("prod", generation, in.keys.Scopes())
	if err != nil {
		t.Fatal(err)
	}
	if err := in.vault.Unseal(b, keyholder.IntentOperator); err != nil {
		t.Fatal(err)
	}
}

func (in *instance) pool(t *testing.T) *x509.CertPool {
	t.Helper()
	pool, err := keyholder.LoadCAPool(in.m.CACertPEM)
	if err != nil {
		t.Fatal(err)
	}
	return pool
}

func (in *instance) serverLeaf(t *testing.T) tls.Certificate {
	t.Helper()
	return pair(t)(identity.IssueKeyholderServer(in.m.CACertPEM, in.m.CAKeyPEM, "prod"))
}

func pair(t *testing.T) func(certPEM, keyPEM []byte, err error) tls.Certificate {
	return func(certPEM, keyPEM []byte, err error) tls.Certificate {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		cert, err := keyholder.LoadTLS(certPEM, keyPEM)
		if err != nil {
			t.Fatal(err)
		}
		return cert
	}
}

// config is AllThing's, pointed at this instance.
func (in *instance) config(t *testing.T) KeyholderConfig {
	t.Helper()
	certPEM, keyPEM, err := identity.IssueSystemClient(in.m.CACertPEM, in.m.CAKeyPEM, "prod", identity.AllThing)
	if err != nil {
		t.Fatal(err)
	}
	return KeyholderConfig{
		DataURL: in.data.URL, StatusURL: in.status.URL, Instance: "prod",
		CACertPEM: in.m.CACertPEM, ClientCertPEM: certPEM, ClientKeyPEM: keyPEM,
	}
}

func newClient(t *testing.T, cfg KeyholderConfig) *Keyholder {
	t.Helper()
	k, err := NewKeyholder(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(k.http.CloseIdleConnections)
	return k
}

func (in *instance) client(t *testing.T) *Keyholder {
	t.Helper()
	return newClient(t, in.config(t))
}

// fails holds one error to what every caller relies on: which of the three it
// is, or that it is none of them (want nil), and that it repeats nothing.
func fails(t *testing.T, what string, err, want error) {
	t.Helper()
	if err == nil {
		t.Errorf("%s succeeded", what)
		return
	}
	for _, kind := range []error{ErrSealed, ErrNotFound, ErrDamaged} {
		if errors.Is(err, kind) != (kind == want) {
			t.Errorf("%s: %q; want %v", what, err, want)
		}
	}
	if strings.Contains(err.Error(), "canary") || strings.Contains(err.Error(), "Y2FuYXJ5") {
		t.Errorf("%s: the error repeats a key or its content: %q", what, err)
	}
	if want == nil && !strings.HasPrefix(err.Error(), "store: ") {
		t.Errorf("%s: %q does not name the operation", what, err)
	}
}

// everyCall runs the four operations with the canary in each, and holds each to
// the same failure.
func everyCall(t *testing.T, k *Keyholder, want error) {
	t.Helper()
	for op, err := range callAll(t.Context(), k) {
		fails(t, op, err, want)
		if want == nil && err != nil && !strings.HasPrefix(err.Error(), "store: "+op+": ") {
			t.Errorf("%s: %q does not name the operation", op, err)
		}
	}
}

func callAll(ctx context.Context, k *Keyholder) map[string]error {
	_, get := k.Get(ctx, canaryKey)
	_, list := k.List(ctx, canaryKey)
	return map[string]error{
		"get": get, "put": k.Put(ctx, canaryKey, []byte(canaryContent)),
		"delete": k.Delete(ctx, canaryKey), "list": list,
	}
}

func TestKeyholderMirrorsDataSphere(t *testing.T) {
	for _, c := range []struct{ what, ours, theirs string }{
		{"the prefix", Prefix, datasphere.SystemScopePrefix(datasphere.AllThing)},
		{"the scope", Scope, datasphere.SystemScopeName(datasphere.AllThing)},
		{"the key header", headerKey, keyholder.HeaderKey},
		{"the prefix header", headerPrefix, keyholder.HeaderPrefix},
		{"the scope header", headerScope, keyholder.HeaderScope},
		{"the code header", headerCode, keyholder.HeaderCode},
		{"sealed", codeSealed, keyholder.CodeSealed},
		{"not-found", codeNotFound, keyholder.CodeNotFound},
		{"integrity", codeIntegrity, keyholder.CodeIntegrity},
		{"the serving phase", phaseUnsealed, string(keyholder.PhaseUnsealed)},
	} {
		if c.ours != c.theirs {
			t.Errorf("%s is %q here and %q in DataSphere", c.what, c.ours, c.theirs)
		}
	}
	if MaxObjectBytes > keyholder.DefaultMaxObjectBytes {
		t.Errorf("this client writes %d bytes and the keyholder takes %d", MaxObjectBytes, keyholder.DefaultMaxObjectBytes)
	}

	// The rules for a key, at each edge. DataSphere's answer is the right one.
	fill := func(n int) string { return Prefix + strings.Repeat("k", n-len(Prefix)) }
	deep := func(segments int) string { return Prefix + strings.TrimSuffix(strings.Repeat("s/", segments-2), "/") }
	for _, key := range []string{
		canaryKey, fill(1024), fill(1025), deep(30), deep(31), Prefix, Prefix + "a/", Prefix + "a//b", Prefix + "/a",
		Prefix + "a\xff", Prefix + "a\nb", Prefix + "../x", Prefix + "e\u0301/\u00e9", Prefix + " ",
	} {
		ours, theirs := checkKey("get", key, key), datasphere.ValidateKey(key)
		if (ours == nil) != (theirs == nil) {
			t.Errorf("a key of %d bytes %.40q: here %v, in DataSphere %v", len(key), key, ours, theirs)
		}
	}
}

func TestKeyholderRoundTrip(t *testing.T) {
	in := newInstance(t)
	k := in.client(t)
	ctx := t.Context()

	// Keys are bytes: nothing on the way may fold, clean or escape one.
	want := map[string][]byte{
		canaryKey: []byte(canaryContent),
		Prefix + "work/shop/a\nb/<&>\u2028\"%2F../é/e\u0301": {0, 1, 2, 0xff},
		Prefix + "answers/empty":                             {},
		// The longest there is, both ways.
		Prefix + "answers/long": bytes.Repeat([]byte("0123456789abcdef"), MaxObjectBytes/16),
	}
	var keys []string
	for key, data := range want {
		if err := k.Put(ctx, key, []byte("an earlier version")); err != nil {
			t.Fatalf("Put(%q): %v", key, err)
		}
		if err := k.Put(ctx, key, data); err != nil {
			t.Fatalf("Put(%q) again: %v", key, err)
		}
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for key, data := range want {
		if got, err := k.Get(ctx, key); err != nil || got == nil || !bytes.Equal(got, data) {
			t.Errorf("Get(%q) = %d bytes, %v; want the %d written", key, len(got), err, len(data))
		}
	}
	for prefix, want := range map[string][]string{
		Prefix:               keys,
		Prefix + "answers/":  {Prefix + "answers/empty", Prefix + "answers/long"},
		Prefix + "answers/e": {Prefix + "answers/empty"},
		Prefix + "tasks/":    {},
	} {
		got, err := k.List(ctx, prefix)
		if err != nil || got == nil || !slices.Equal(got, want) {
			t.Errorf("List(%q) = %q, %v; want %q", prefix, got, err, want)
		}
	}
	for range 2 { // The second finds nothing to delete, which is success.
		if err := k.Delete(ctx, canaryKey); err != nil {
			t.Fatalf("Delete: %v", err)
		}
	}
	_, err := k.Get(ctx, canaryKey)
	fails(t, "Get after Delete", err, ErrNotFound)

	// All of it over one connection, which a refusal does not end.
	if err := k.Put(ctx, canaryKey, nil); err != nil {
		t.Fatal(err)
	}
	if n := in.conns.Load(); n != 1 {
		t.Errorf("the calls opened %d connections, want one kept", n)
	}
}

func TestSealedStorageIsErrSealed(t *testing.T) {
	in := newInstance(t)
	k := in.client(t)
	if err := k.Put(t.Context(), canaryKey, []byte(canaryContent)); err != nil {
		t.Fatal(err)
	}

	// One replica that answers and is sealed.
	in.vault.Seal(false, "")
	everyCall(t, k, ErrSealed)
	in.vault.Seal(true, "maintenance")
	everyCall(t, k, ErrSealed)

	// Each of those answers gave its connection up, because the other replica
	// may be serving and a kept one never leads there.
	before := in.conns.Load()
	in.unseal(t, 2)
	if got, err := k.Get(t.Context(), canaryKey); err != nil || string(got) != canaryContent {
		t.Fatalf("after the unseal: %q, %v", got, err)
	}
	if in.conns.Load() != before+1 {
		t.Error("the call after a sealed answer went to the same replica")
	}

	// All of them sealed: the Service has nobody behind it, and only the
	// status port can say why.
	in.data.Close()
	in.vault.Seal(false, "")
	everyCall(t, k, ErrSealed)

	// It says "unsealed", or it says nothing: then nobody knows.
	in.unseal(t, 3)
	everyCall(t, k, nil)
	in.status.Close()
	everyCall(t, k, nil)
}

func TestDamagedObjects(t *testing.T) {
	foreign, err := datasphere.NewKeyring()
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		damage func(t *testing.T, o datasphere.Object) datasphere.Object
		// What each call says. A damaged body is met only by whoever reads it.
		get, list error
	}{
		"a changed byte": {func(_ *testing.T, o datasphere.Object) datasphere.Object {
			o.Data = bytes.Clone(o.Data)
			o.Data[len(o.Data)-1] ^= 1
			return o
		}, ErrDamaged, nil},
		"cut short, without its name": {func(_ *testing.T, o datasphere.Object) datasphere.Object {
			o.Data, o.Meta = o.Data[:10], nil
			return o
		}, ErrDamaged, ErrDamaged},
		// No key of the scope opens this one: another keyring wrote it.
		"another keyring's object": {func(t *testing.T, o datasphere.Object) datasphere.Object {
			other := &cloud{objects: map[string]datasphere.Object{}}
			s, err := datasphere.NewStore(other, "farcast-test-bucket", foreign)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.Write(t.Context(), canaryKey, []byte(canaryContent)); err != nil {
				t.Fatal(err)
			}
			for _, theirs := range other.objects {
				theirs.Name = o.Name
				return theirs
			}
			return o
		}, ErrDamaged, ErrDamaged},
		"moved to another name": {func(_ *testing.T, o datasphere.Object) datasphere.Object {
			o.Name += "x"
			return o
		}, ErrNotFound, ErrDamaged},
	} {
		t.Run(name, func(t *testing.T) {
			in := newInstance(t)
			k := in.client(t)
			if err := k.Put(t.Context(), canaryKey, []byte(canaryContent)); err != nil {
				t.Fatal(err)
			}
			in.cloud.change(t, func(o datasphere.Object) datasphere.Object { return tc.damage(t, o) })

			_, err := k.Get(t.Context(), canaryKey)
			fails(t, "Get", err, tc.get)
			keys, err := k.List(t.Context(), Prefix)
			if tc.list != nil {
				fails(t, "List", err, tc.list)
			} else if err != nil || !slices.Equal(keys, []string{canaryKey}) {
				t.Errorf("List = %q, %v; the name is intact", keys, err)
			}
		})
	}
}

// The operator can put anything under system/allthing/ from their own machine.
// One object too long for the gateway's memory is a damaged object, and not a
// reason to try again.
func TestAnObjectTooLongIsNeitherReadNorWritten(t *testing.T) {
	in := newInstance(t)
	long := make([]byte, MaxObjectBytes+1)

	own, _ := in.keys.ScopeNamed(Scope)
	s, err := datasphere.NewStore(in.cloud, "farcast-test-bucket", own.Keyring())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Write(t.Context(), canaryKey, long); err != nil {
		t.Fatal(err)
	}
	data, err := in.client(t).Get(t.Context(), canaryKey)
	fails(t, "Get", err, ErrDamaged)
	if data != nil {
		t.Error("Get returned part of it")
	}

	// A client with no connection yet, so that sending would open one.
	k, before := in.client(t), in.conns.Load()
	fails(t, "Put", k.Put(t.Context(), canaryKey, long), nil)
	if in.conns.Load() != before {
		t.Error("an object no Get would read was sent")
	}
}

// Everything that is not one of the three. Each has a cause worth telling the
// operator, and none may be taken for an absence.
func TestOtherFailuresAreNoneOfTheThree(t *testing.T) {
	t.Run("the cloud is down", func(t *testing.T) {
		in := newInstance(t)
		in.cloud.down = errors.New("cloud: 503")
		everyCall(t, in.client(t), nil)
	})

	t.Run("a leaf that may not reach the scope", func(t *testing.T) {
		in := newInstance(t)
		cfg := in.config(t)
		var err error
		if cfg.ClientCertPEM, cfg.ClientKeyPEM, err = identity.IssueAppClient(in.m.CACertPEM, in.m.CAKeyPEM, "prod", "shop", "api"); err != nil {
			t.Fatal(err)
		}
		k := newClient(t, cfg)
		everyCall(t, k, nil)
		if _, err := k.Get(t.Context(), canaryKey); err == nil || !strings.Contains(err.Error(), keyholder.CodePermission) {
			t.Errorf("%q does not name the keyholder's code", err)
		}
	})

	t.Run("a leaf from another instance", func(t *testing.T) {
		in, other := newInstance(t), newInstance(t)
		cfg := other.config(t)
		cfg.DataURL, cfg.StatusURL, cfg.CACertPEM = in.data.URL, in.status.URL, in.m.CACertPEM
		everyCall(t, newClient(t, cfg), nil)
	})

	// The client's half: it accepts this instance's keyholder, at any address,
	// and nobody else.
	for name, leaf := range map[string]func(in *instance) tls.Certificate{
		"a keyholder of another CA": func(*instance) tls.Certificate { return newInstance(t).serverLeaf(t) },
		"FatLine at its address": func(in *instance) tls.Certificate {
			return pair(t)(in.m.ServerCertPEM, in.m.ServerKeyPEM, nil)
		},
		"AllThing at its address": func(in *instance) tls.Certificate {
			return pair(t)(identity.IssueAllThingServer(in.m.CACertPEM, in.m.CAKeyPEM, "prod"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			in := newInstance(t)
			reached := in.impostor(t, func(cfg *tls.Config) { cfg.Certificates = []tls.Certificate{leaf(in)} },
				func(http.ResponseWriter, *http.Request) {})
			k := in.client(t)
			everyCall(t, k, nil)
			if n := reached.Load(); n != 0 {
				t.Errorf("%d requests were sent to it", n)
			}
			if _, err := k.Get(t.Context(), canaryKey); err == nil || !strings.Contains(err.Error(), "certificate") {
				t.Errorf("%q does not say that the certificate is wrong", err)
			}
		})
	}
	t.Run("the keyholder over TLS 1.2", func(t *testing.T) {
		in := newInstance(t)
		reached := in.impostor(t, func(cfg *tls.Config) { cfg.MinVersion, cfg.MaxVersion = 0, tls.VersionTLS12 },
			func(http.ResponseWriter, *http.Request) {})
		everyCall(t, in.client(t), nil)
		if n := reached.Load(); n != 0 {
			t.Errorf("%d requests were sent over it", n)
		}
	})
}

// impostor puts another server in the data port's place. It holds the
// keyholder's own leaf unless configure takes it away, and counts the requests
// that reach it.
func (in *instance) impostor(t *testing.T, configure func(*tls.Config), h http.HandlerFunc) *atomic.Int32 {
	t.Helper()
	in.data.Close()
	var reached atomic.Int32
	in.data = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached.Add(1)
		h(w, r)
	}))
	in.data.TLS = &tls.Config{Certificates: []tls.Certificate{in.serverLeaf(t)}}
	if configure != nil {
		configure(in.data.TLS)
	}
	in.data.Config.ErrorLog = slog.NewLogLogger(slog.DiscardHandler, slog.LevelError)
	in.data.StartTLS()
	t.Cleanup(in.data.Close)
	return &reached
}

// Answers no keyholder gives. The client says that it cannot use them, and
// repeats nothing of what they say.
func TestStrangeAnswers(t *testing.T) {
	elsewhere := atomic.Int32{}
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { elsewhere.Add(1) }))
	t.Cleanup(target.Close)
	raw := func(answer string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			conn, _, err := http.NewResponseController(w).Hijack()
			if err != nil {
				panic(err)
			}
			_, _ = io.WriteString(conn, answer)
			_ = conn.Close()
		}
	}
	for name, h := range map[string]http.HandlerFunc{
		"a code that is a key": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set(headerCode, canaryKey)
			http.Error(w, canaryContent, http.StatusForbidden)
		},
		"a code nobody knows": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set(headerCode, "on-holiday")
			http.Error(w, canaryContent, http.StatusNotFound)
		},
		"404 and no code": func(w http.ResponseWriter, _ *http.Request) { http.Error(w, canaryContent, http.StatusNotFound) },
		"503 and no code": func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, canaryContent, http.StatusServiceUnavailable)
		},
		"a redirect": func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
		},
		"no HTTP at all":         raw(canaryContent + "\r\n\r\n"),
		"a header that is none":  raw("HTTP/1.1 200 OK\r\ncanary, and no colon\r\n\r\n"),
		"an answer that is cut":  raw("HTTP/1.1 200 OK\r\nContent-Length: 400\r\n\r\n" + canaryContent),
		"nothing, and a hang-up": raw(""),
	} {
		t.Run(name, func(t *testing.T) {
			in := newInstance(t)
			in.impostor(t, nil, h)
			everyCall(t, in.client(t), nil)
		})
	}
	if n := elsewhere.Load(); n != 0 {
		t.Errorf("a redirect was followed %d times", n)
	}

	// A listing that is not one must never read as "there is nothing".
	for _, body := range []string{``, `{}`, `null`, `{"keys":null}`, `{"keys":["` + canaryKey + `"`, `{"keys":[1]}`, `{"keys":[]} canary`} {
		t.Run("the listing "+body, func(t *testing.T) {
			in := newInstance(t)
			in.impostor(t, nil, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, body) })
			keys, err := in.client(t).List(t.Context(), Prefix)
			fails(t, "List", err, nil)
			if keys != nil {
				t.Errorf("List returned %q beside its error", keys)
			}
		})
	}
}

func TestWhatIsNotAllThingsIsNeverSent(t *testing.T) {
	in := newInstance(t)
	k := in.client(t)
	for _, key := range []string{
		"", "canary", "/" + canaryKey, "app/shop/api/canary", "system/canary", "system/allthing", "system/allthings/canary",
		strings.ToUpper(Prefix) + "canary", Prefix, canaryKey + "/", Prefix + "/canary", Prefix + "canary//x",
		canaryKey + "\xff", canaryKey + strings.Repeat("x", 1024), Prefix + strings.Repeat("s/", 30) + "canary",
	} {
		_, get := k.Get(t.Context(), key)
		fails(t, fmt.Sprintf("Get(%.40q)", key), get, nil)
		fails(t, fmt.Sprintf("Put(%.40q)", key), k.Put(t.Context(), key, nil), nil)
		fails(t, fmt.Sprintf("Delete(%.40q)", key), k.Delete(t.Context(), key), nil)
		if key == Prefix || key == canaryKey+"/" {
			continue // Good prefixes, and no keys.
		}
		_, list := k.List(t.Context(), key)
		fails(t, fmt.Sprintf("List(%.40q)", key), list, nil)
	}
	_, err := k.List(t.Context(), Prefix+"/")
	fails(t, "List with two slashes", err, nil)
	if n := in.conns.Load(); n != 0 {
		t.Errorf("the refusals opened %d connections", n)
	}
}

// A replica that restarts leaves a connection behind that looks usable. Whoever
// writes next must not be the one to find out.
func TestACallThatMeetsADeadConnectionIsMadeAgain(t *testing.T) {
	in := newInstance(t)
	var bodies []string
	var idempotency []string
	n := 0
	in.impostor(t, nil, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if v, ok := r.Header["Idempotency-Key"]; ok {
			idempotency = append(idempotency, v...)
		}
		n++
		if n%2 == 0 {
			conn, _, _ := http.NewResponseController(w).Hijack()
			_ = conn.Close()
			return
		}
		bodies = append(bodies, r.Method+" "+string(body))
		w.WriteHeader(http.StatusNoContent)
	})
	k := in.client(t)
	if err := k.Put(t.Context(), canaryKey, []byte("first")); err != nil {
		t.Fatal(err)
	}
	if err := k.Put(t.Context(), canaryKey, []byte("second")); err != nil {
		t.Errorf("the write that met the dead connection: %v", err)
	}
	if err := k.Delete(t.Context(), canaryKey); err != nil {
		t.Errorf("the delete that met one: %v", err)
	}
	if want := []string{"PUT first", "PUT second", "DELETE "}; !slices.Equal(bodies, want) {
		t.Errorf("the keyholder did %q, want %q", bodies, want)
	}
	if len(idempotency) != 0 {
		t.Errorf("a header nobody asked for was sent: %q", idempotency)
	}
}

// The status port is plain and unauthenticated. It is asked one question, and
// only when the data port gave no answer and somebody still waits for one.
func TestTheStatusPortLearnsNothing(t *testing.T) {
	in := newInstance(t)
	in.data.Close()
	in.status.Close()
	var asked []*http.Request
	in.status = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r)
		_, _ = io.WriteString(w, `{"phase":"a phase from the future"}`)
	}))
	t.Cleanup(in.status.Close)
	k := in.client(t)

	fails(t, "Put", k.Put(t.Context(), canaryKey, []byte(canaryContent)), ErrSealed)
	if len(asked) != 1 {
		t.Fatalf("the status port was asked %d times", len(asked))
	}
	r := asked[0]
	if r.Method != http.MethodGet || r.RequestURI != "/v1/state" || r.ContentLength != 0 {
		t.Errorf("it was sent %s %s with %d bytes", r.Method, r.RequestURI, r.ContentLength)
	}
	for name := range r.Header {
		if strings.HasPrefix(name, "X-Farcast") {
			t.Errorf("it was sent %s", name)
		}
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for op, err := range callAll(ctx, k) {
		fails(t, op, err, nil)
		if !errors.Is(err, context.Canceled) {
			t.Errorf("%s, given up by its caller: %v", op, err)
		}
	}
	if len(asked) != 1 {
		t.Error("the status port was asked on behalf of nobody")
	}
}

// A keyholder that takes a request and says nothing holds its caller no longer
// than the caller wants to wait.
func TestACallEndsWithItsCaller(t *testing.T) {
	in := newInstance(t)
	release := make(chan struct{})
	in.impostor(t, nil, func(http.ResponseWriter, *http.Request) { <-release })
	defer close(release)
	k := in.client(t)
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	_, err := k.Get(ctx, canaryKey)
	fails(t, "Get", err, nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("= %v, want the caller's own deadline", err)
	}
}

func TestNewKeyholderRefusesWhatItCannotUse(t *testing.T) {
	in := newInstance(t)
	good := in.config(t)
	otherCert, _, err := identity.IssueSystemClient(in.m.CACertPEM, in.m.CAKeyPEM, "prod", identity.AllThing)
	if err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*KeyholderConfig){
		"no data URL":             func(c *KeyholderConfig) { c.DataURL = "" },
		"a data URL without TLS":  func(c *KeyholderConfig) { c.DataURL = "http://keyholder:8443" },
		"a data URL with a path":  func(c *KeyholderConfig) { c.DataURL += "/v1" },
		"a data URL with a query": func(c *KeyholderConfig) { c.DataURL += "?x=1" },
		"a data URL with a user":  func(c *KeyholderConfig) { c.DataURL = "https://canary@keyholder:8443" },
		"a data URL with no host": func(c *KeyholderConfig) { c.DataURL = "https://:8443" },
		"no status URL":           func(c *KeyholderConfig) { c.StatusURL = "" },
		"a status URL over TLS":   func(c *KeyholderConfig) { c.StatusURL = "https://status:8444" },
		"no instance":             func(c *KeyholderConfig) { c.Instance = "" },
		"no CA":                   func(c *KeyholderConfig) { c.CACertPEM = nil },
		"a CA that is none":       func(c *KeyholderConfig) { c.CACertPEM = []byte("canary") },
		"no client leaf":          func(c *KeyholderConfig) { c.ClientCertPEM, c.ClientKeyPEM = nil, nil },
		"another leaf's key":      func(c *KeyholderConfig) { c.ClientCertPEM = otherCert },
		"a key that is none": func(c *KeyholderConfig) {
			c.ClientKeyPEM = []byte("-----BEGIN PRIVATE KEY-----\ncanary\n-----END PRIVATE KEY-----")
		},
	} {
		cfg := good
		change(&cfg)
		_, err := NewKeyholder(cfg)
		fails(t, name, err, nil)
	}
	// A slash at the end is the same place.
	good.DataURL += "/"
	k := newClient(t, good)
	if err := k.Put(t.Context(), canaryKey, nil); err != nil {
		t.Errorf("a data URL that ends in a slash: %v", err)
	}
	// Set in the environment, a proxy would be a third party on this path. The
	// environment is read once in a process, so what is checked is that nothing
	// here reads it.
	if k.http.Transport.(*http.Transport).Proxy != nil {
		t.Error("the client takes a proxy")
	}
}
