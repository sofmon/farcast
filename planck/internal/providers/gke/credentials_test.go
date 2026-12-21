package gke

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"cloud.google.com/go/container/apiv1/containerpb"
	"google.golang.org/api/option"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"

	"github.com/sofmon/farcast/planck"
)

// tokenStep is one token a sequenceTokens returns: its value and how long
// it lives from the moment it is returned.
type tokenStep struct {
	value string
	ttl   time.Duration
}

// sequenceTokens is a token source that returns its steps in order (the last
// repeats) and records, for each call, whether its context carried a
// deadline, and whether any call began while another was still running.
// After each call it sends the call's number on called, if set; its second
// call then waits for gate to close, if set, so a test decides when a
// background refresh may finish. Unlike farcast's RoleTokens it keeps no
// token, so it counts every call the library's cache makes.
type sequenceTokens struct {
	mu         sync.Mutex
	steps      []tokenStep
	calls      int
	running    int
	overlapped bool
	deadlines  []bool
	called     chan int
	gate       chan struct{}
}

func (s *sequenceTokens) Token(ctx context.Context) (string, time.Time, error) {
	s.mu.Lock()
	i := s.calls
	s.calls++
	if s.running > 0 {
		s.overlapped = true
	}
	s.running++
	_, has := ctx.Deadline()
	s.deadlines = append(s.deadlines, has)
	step := s.steps[min(i, len(s.steps)-1)]
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.running--
		s.mu.Unlock()
	}()
	if s.called != nil {
		s.called <- i + 1
	}
	if i == 1 && s.gate != nil {
		<-s.gate
	}
	return step.value, time.Now().Add(step.ttl), nil
}

// record is the number of calls so far, whether each one's context carried
// a deadline, and whether any call began while another was running.
func (s *sequenceTokens) record() (int, []bool, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls, append([]bool(nil), s.deadlines...), s.overlapped
}

// returnTokens is a token source that returns one fixed answer.
type returnTokens struct {
	value  string
	expiry time.Time
	err    error
}

func (r returnTokens) Token(context.Context) (string, time.Time, error) {
	return r.value, r.expiry, r.err
}

// serviceAccountKeyJSON is a service-account key a test makes: a fresh RSA
// key in Google's key-file shape. Loading it sends nothing.
func serviceAccountKeyJSON(t *testing.T) []byte {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	out, err := json.Marshal(map[string]string{
		"type":           "service_account",
		"project_id":     "proj",
		"private_key_id": "test-key",
		"private_key":    string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
		"client_email":   "installer@proj.iam.gserviceaccount.com",
		"client_id":      "1",
		"token_uri":      "https://oauth2.googleapis.com/token",
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// quietGoogleEnvironment keeps the Google libraries off everything but the
// test's loopback server, as farcast's hardenEnvironment does and further: no
// client certificate (whose default provider reads a configuration file and
// can run a program), no S2A, the newer auth path on, no quota project, no
// universe override and no Application Default Credentials file.
func quietGoogleEnvironment(t *testing.T) {
	t.Helper()
	t.Setenv("GOOGLE_API_USE_CLIENT_CERTIFICATE", "false")
	t.Setenv("EXPERIMENTAL_GOOGLE_API_USE_S2A", "false")
	for _, k := range []string{"GOOGLE_API_CERTIFICATE_CONFIG", "GOOGLE_CLOUD_UNIVERSE_DOMAIN", "GOOGLE_APPLICATION_CREDENTIALS",
		"GOOGLE_API_GO_EXPERIMENTAL_DISABLE_NEW_AUTH_LIB", "GOOGLE_CLOUD_QUOTA_PROJECT"} {
		t.Setenv(k, "")
		if err := os.Unsetenv(k); err != nil {
			t.Fatal(err)
		}
	}
}

// ADR 0024 M3b.4: New refuses a config that names no credential, or more
// than one, before anything is read or sent; it accepts Ambient alone.
func TestNewRefusesAConfigThatDoesNotNameOneCredential(t *testing.T) {
	for name, cfg := range map[string]planck.Config{
		"none":                  {Project: "p"},
		"a blank key":           {Project: "p", Credentials: []byte("  ")},
		"a key and tokens":      {Project: "p", Credentials: []byte(`{}`), Tokens: unusedTokens{}},
		"Ambient beside tokens": {Project: "p", Tokens: unusedTokens{}, Ambient: true},
	} {
		if _, err := New(cfg); !errors.Is(err, planck.ErrConfigCredentials) {
			t.Errorf("New with %s = %v, want planck.ErrConfigCredentials", name, err)
		}
	}
	if _, err := New(planck.Config{Project: "p", Ambient: true}); err != nil {
		t.Errorf("New with Ambient alone: %v", err)
	}
}

// ADR 0024 M3b.4, §7's ADC bullet (S11): the cluster and registry clients
// resolve exactly the credential the config names. A config that names none
// is refused before the library is asked for Application Default
// Credentials; a token source is wrapped and carries no key; a key loads as
// itself; only Ambient reaches the default credentials.
func TestTheClientsResolveTheCredentialTheConfigNames(t *testing.T) {
	quietGoogleEnvironment(t)
	key := serviceAccountKeyJSON(t)

	// A default-credentials file the library would find if it looked: the
	// refusals below must not reach it, and Ambient must.
	adc := filepath.Join(t.TempDir(), "adc.json")
	adcKey := serviceAccountKeyJSON(t)
	if err := os.WriteFile(adc, adcKey, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", adc)

	for name, cfg := range map[string]planck.Config{
		"none":        {Project: "proj"},
		"a blank key": {Project: "proj", Credentials: []byte("\n")},
		"both":        {Project: "proj", Credentials: key, Tokens: unusedTokens{}},
	} {
		if _, err := registryCredentials(cfg); !errors.Is(err, planck.ErrConfigCredentials) {
			t.Errorf("registryCredentials with %s = %v, want planck.ErrConfigCredentials", name, err)
		}
		if _, err := clusterCredentials(cfg); !errors.Is(err, planck.ErrConfigCredentials) {
			t.Errorf("clusterCredentials with %s = %v, want planck.ErrConfigCredentials", name, err)
		}
	}

	src := returnTokens{value: "ya29.from-the-source", expiry: time.Now().Add(time.Hour)}
	creds, err := registryCredentials(planck.Config{Project: "proj", Tokens: src})
	if err != nil {
		t.Fatal(err)
	}
	if creds.JSON() != nil {
		t.Error("the token source's credentials carry a key file")
	}
	tok, err := creds.Token(context.Background())
	if err != nil || tok.Value != "ya29.from-the-source" || tok.Type != "Bearer" {
		t.Errorf("the token source's credentials gave %+v, %v; want its token as a bearer", tok, err)
	}
	if ud, err := creds.UniverseDomain(context.Background()); err != nil || ud != "googleapis.com" {
		t.Errorf("universe domain = %q, %v; want Google's default", ud, err)
	}

	if creds, err = registryCredentials(planck.Config{Project: "proj", Credentials: key}); err != nil {
		t.Fatal(err)
	} else if string(creds.JSON()) != string(key) {
		t.Error("a configured key did not load as itself")
	}

	if creds, err = registryCredentials(planck.Config{Project: "proj", Ambient: true}); err != nil {
		t.Fatal(err)
	} else if string(creds.JSON()) != string(adcKey) {
		t.Error("Ambient did not load the default credentials")
	}

	for name, row := range map[string]struct {
		cfg  planck.Config
		opts int
	}{
		"tokens":  {cfg: planck.Config{Project: "proj", Tokens: src}, opts: 1},
		"a key":   {cfg: planck.Config{Project: "proj", Credentials: key}, opts: 1},
		"Ambient": {cfg: planck.Config{Project: "proj", Ambient: true}, opts: 0},
	} {
		opts, err := clusterCredentials(row.cfg)
		if err != nil || len(opts) != row.opts {
			t.Errorf("clusterCredentials with %s = %d options, %v; want %d", name, len(opts), err, row.opts)
		}
	}
}

// ADR 0024 M3b.4: the adapter from the neutral token source refuses what the
// vendored cache would mishandle. A zero expiry would be held as fresh for
// ever and an empty value asked for again on every request, so both are
// errors; a source's error is kept in the chain; a good token is a bearer
// with no monotonic reading.
func TestTheTokenAdapterRefusesAnEmptyTokenOrNoExpiry(t *testing.T) {
	cause := errors.New("the source's own refusal")
	for name, src := range map[string]returnTokens{
		"an empty token": {value: "", expiry: time.Now().Add(time.Hour)},
		"no expiry":      {value: "ya29.x"},
		"an error":       {err: cause},
	} {
		tok, err := tokenProvider{src: src}.Token(context.Background())
		if tok != nil || !errors.Is(err, errTokenSource) {
			t.Errorf("%s: Token() = %+v, %v; want nothing and errTokenSource", name, tok, err)
		}
	}
	if _, err := (tokenProvider{src: returnTokens{err: cause}}).Token(context.Background()); !errors.Is(err, cause) {
		t.Errorf("the source's error is not in the chain: %v", err)
	}
	expiry := time.Now().Add(time.Hour)
	tok, err := tokenProvider{src: returnTokens{value: "ya29.ok", expiry: expiry}}.Token(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if tok.Value != "ya29.ok" || tok.Type != "Bearer" || !tok.Expiry.Equal(expiry) || tok.Expiry != expiry.Round(0) {
		t.Errorf("Token() = %+v, want the source's value as a bearer, with its expiry and no monotonic reading", tok)
	}
}

// ADR 0024 M3b.4: a token source drives the registry client's admin calls
// and its registry tokens, through the library's own transport. That
// transport caches the token in place and, once it is within 225 s of
// expiring, refreshes it in the background with a context that carries no
// deadline: the source is asked again off the request's path, and the next
// requests carry the new token.
//
// The library may ask once more. A request that reads the token as stale
// just as the refresh stores its successor finds no refresh running and
// starts another, because tokenNonBlocking reads the state and starts the
// refresh under two separate locks (vendor/cloud.google.com/go/auth/auth.go).
// That refresh carries no deadline either and never overlaps the first, and
// it may still be on its way when the test counts. There is never a fourth:
// the request that starts it already carries the new token, so it ends the
// loop. farcast's RoleTokens answers that refresh from the token it keeps,
// so nothing more is sent (TestRoleTokensConcurrentRefresh); this source
// keeps none. That one refresh runs at a time is shown while the first is
// held at the gate: a request made then starts no other.
func TestATokenSourceDrivesTheRegistryClient(t *testing.T) {
	quietGoogleEnvironment(t)
	var mu sync.Mutex
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Header.Get("Authorization"))
		mu.Unlock()
		if r.URL.Path != "/crm/projects/proj" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"projectNumber":"123456789012"}`))
	}))
	t.Cleanup(srv.Close)

	// The first token is stale from the start, inside the 225 s window.
	src := &sequenceTokens{
		steps:  []tokenStep{{value: "ya29.first", ttl: 200 * time.Second}, {value: "ya29.second", ttl: time.Hour}},
		called: make(chan int, 8),
		gate:   make(chan struct{}),
	}
	release := sync.OnceFunc(func() { close(src.gate) })
	t.Cleanup(release)
	api, err := newRegistryClient(planck.Config{Project: "proj", Tokens: src})
	if err != nil {
		t.Fatal(err)
	}
	c := api.(*gkeRegistryClient)
	c.crmBase = srv.URL + "/crm/"
	c.arBase = srv.URL + "/ar/"

	call := func() {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if num, err := c.projectNumber(ctx); err != nil || num != 123456789012 {
			t.Fatalf("projectNumber = %d, %v", num, err)
		}
	}
	call() // blocking: the cache is empty
	<-src.called
	call() // the stale token is sent, and a refresh starts in the background
	select {
	case <-src.called:
	case <-time.After(10 * time.Second):
		t.Fatal("the stale token started no background refresh")
	}
	// The second request has returned with the stale token while the refresh
	// waits at the gate. A third carries it too and starts no other refresh.
	call()
	select {
	case n := <-src.called:
		t.Fatalf("a request made while the refresh waited asked the source again (call %d), want one refresh at a time", n)
	case <-time.After(50 * time.Millisecond):
	}
	// Now let the refresh finish.
	release()
	// The refresh stores its token once the source returns; wait for a request
	// to carry it.
	deadline := time.Now().Add(10 * time.Second)
	for {
		call()
		mu.Lock()
		last := seen[len(seen)-1]
		mu.Unlock()
		if last == "Bearer ya29.second" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no request carried the refreshed token; saw %q", seen)
		}
		time.Sleep(5 * time.Millisecond)
	}

	mu.Lock()
	got := append([]string(nil), seen...)
	mu.Unlock()
	if got[0] != "Bearer ya29.first" || got[1] != "Bearer ya29.first" || got[2] != "Bearer ya29.first" {
		t.Errorf("the first three requests carried %q, want the first token three times", got[:3])
	}
	for _, h := range got {
		if h != "Bearer ya29.first" && h != "Bearer ya29.second" {
			t.Errorf("a request carried %q, not one of the source's tokens", h)
		}
	}
	calls, deadlines, overlapped := src.record()
	if calls != 2 && calls != 3 {
		t.Errorf("the source was asked %d times, want 2 (the first request, then the background refresh), or 3 where a request read the stale token as the refresh stored its successor", calls)
	}
	if len(deadlines) >= 2 && (!deadlines[0] || slices.Contains(deadlines[1:], true)) {
		t.Errorf("deadlines of the source's calls = %v, want the request's first and none for the background refreshes", deadlines)
	}
	if overlapped {
		t.Error("the source was asked while one of its calls was running, want one refresh at a time")
	}

	tok, err := c.token(context.Background())
	if err != nil || tok.Password != "ya29.second" || tok.Username != tokenUsername {
		t.Errorf("token() = %v, %v; want the source's current token", tok, err)
	}
}

// ADR 0024 M3b.4: an empty token or a zero expiry from the source fails the
// request before it is sent: the cache would otherwise hold the token with
// no expiry for ever.
func TestTheRegistryClientSendsNothingWithAnUnusableToken(t *testing.T) {
	quietGoogleEnvironment(t)
	for name, src := range map[string]returnTokens{
		"an empty token": {value: "", expiry: time.Now().Add(time.Hour)},
		"no expiry":      {value: "ya29.forever"},
	} {
		t.Run(name, func(t *testing.T) {
			var hits int
			var mu sync.Mutex
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				hits++
				mu.Unlock()
				_, _ = w.Write([]byte(`{"projectNumber":"1"}`))
			}))
			defer srv.Close()
			api, err := newRegistryClient(planck.Config{Project: "proj", Tokens: src})
			if err != nil {
				t.Fatal(err)
			}
			c := api.(*gkeRegistryClient)
			c.crmBase = srv.URL + "/crm/"
			for range 2 {
				if _, err := c.projectNumber(context.Background()); !errors.Is(err, errTokenSource) {
					t.Errorf("projectNumber = %v, want errTokenSource", err)
				}
			}
			mu.Lock()
			defer mu.Unlock()
			if hits != 0 {
				t.Errorf("the server got %d requests, want 0", hits)
			}
		})
	}
}

// fakeClusterManager is a loopback ClusterManager that records each call's
// authorization metadata and answers GetCluster with its cluster.
type fakeClusterManager struct {
	containerpb.UnimplementedClusterManagerServer
	mu      sync.Mutex
	auth    []string
	cluster *containerpb.Cluster
}

func (f *fakeClusterManager) GetCluster(ctx context.Context, _ *containerpb.GetClusterRequest) (*containerpb.Cluster, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.auth = append(f.auth, strings.Join(md.Get("authorization"), ","))
	return f.cluster, nil
}

// loopbackTLS is a self-signed certificate for 127.0.0.1 and a pool that
// trusts it.
func loopbackTLS(t *testing.T) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "loopback"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(leaf)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}, pool
}

// ADR 0024 M3b.4 (D6's wiring, S8b): a token source drives the cluster
// client's gRPC calls. Each call carries the source's current token as a
// bearer, over TLS, and the read-back carries the nodes' account from the
// cluster's autoprovisioning defaults.
func TestATokenSourceDrivesTheClusterClient(t *testing.T) {
	quietGoogleEnvironment(t)
	cert, pool := loopbackTLS(t)
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeClusterManager{cluster: &containerpb.Cluster{
		Status: containerpb.Cluster_RUNNING,
		Autoscaling: &containerpb.ClusterAutoscaling{
			AutoprovisioningNodePoolDefaults: &containerpb.AutoprovisioningNodePoolDefaults{ServiceAccount: "node-account@proj.iam.gserviceaccount.com"},
		},
	}}
	srv := grpc.NewServer(grpc.Creds(credentials.NewTLS(&tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})))
	containerpb.RegisterClusterManagerServer(srv, fake)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	src := &sequenceTokens{steps: []tokenStep{{value: "ya29.one", ttl: time.Hour}, {value: "ya29.two", ttl: time.Hour}}}
	c, err := dialCluster(planck.Config{Project: "proj", Tokens: src},
		option.WithEndpoint(lis.Addr().String()),
		option.WithGRPCDialOption(grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}))),
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.svc.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ref := planck.ClusterRef{Name: "demo", Location: "us-central1"}
	for range 2 {
		st, exists, err := c.get(ctx, ref)
		if err != nil || !exists {
			t.Fatalf("get = %v, %v", exists, err)
		}
		if st.NodeServiceAccount != "node-account@proj.iam.gserviceaccount.com" {
			t.Errorf("NodeServiceAccount = %q, want the autoprovisioning default's account", st.NodeServiceAccount)
		}
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.auth) != 2 || fake.auth[0] != "Bearer ya29.one" || fake.auth[1] != "Bearer ya29.two" {
		t.Errorf("the server saw %q, want each call's token from the source as a bearer", fake.auth)
	}
}
