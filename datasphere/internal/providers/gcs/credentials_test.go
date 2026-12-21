package gcs

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/sofmon/farcast/datasphere"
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
		"project_id":     testProject,
		"private_key_id": "test-key",
		"private_key":    string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
		"client_email":   "installer@" + testProject + ".iam.gserviceaccount.com",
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
// than one, before anything is read or sent; it accepts Ambient alone, which
// the in-cluster datasphered sets.
func TestNewRefusesAConfigThatDoesNotNameOneCredential(t *testing.T) {
	for name, cfg := range map[string]datasphere.Config{
		"none":                  {Project: testProject},
		"a blank key":           {Project: testProject, Credentials: []byte("\t")},
		"a key and tokens":      {Project: testProject, Credentials: []byte(`{}`), Tokens: unusedTokens{}},
		"Ambient beside a key":  {Project: testProject, Credentials: []byte(`{}`), Ambient: true},
		"Ambient beside tokens": {Project: testProject, Tokens: unusedTokens{}, Ambient: true},
	} {
		if _, err := New(cfg); !errors.Is(err, datasphere.ErrConfigCredentials) {
			t.Errorf("New with %s = %v, want datasphere.ErrConfigCredentials", name, err)
		}
	}
	if _, err := New(datasphere.Config{Project: testProject, Ambient: true}); err != nil {
		t.Errorf("New with Ambient alone: %v", err)
	}
}

// ADR 0024 M3b.4, §7's ADC bullet (S11): the storage client resolves exactly
// the credential the config names. A config that names none is refused
// before the library is asked for Application Default Credentials; a token
// source is wrapped and carries no key; a key loads as itself; only Ambient
// reaches the default credentials.
func TestStorageCredentialsResolveTheCredentialTheConfigNames(t *testing.T) {
	quietGoogleEnvironment(t)
	key := serviceAccountKeyJSON(t)
	adc := filepath.Join(t.TempDir(), "adc.json")
	adcKey := serviceAccountKeyJSON(t)
	if err := os.WriteFile(adc, adcKey, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", adc)

	for name, cfg := range map[string]datasphere.Config{
		"none":        {Project: testProject},
		"a blank key": {Project: testProject, Credentials: []byte(" ")},
		"both":        {Project: testProject, Credentials: key, Tokens: unusedTokens{}},
	} {
		if _, err := storageCredentials(cfg); !errors.Is(err, datasphere.ErrConfigCredentials) {
			t.Errorf("storageCredentials with %s = %v, want datasphere.ErrConfigCredentials", name, err)
		}
	}

	creds, err := storageCredentials(datasphere.Config{Project: testProject, Tokens: returnTokens{value: "ya29.src", expiry: time.Now().Add(time.Hour)}})
	if err != nil {
		t.Fatal(err)
	}
	if creds.JSON() != nil {
		t.Error("the token source's credentials carry a key file")
	}
	if tok, err := creds.Token(context.Background()); err != nil || tok.Value != "ya29.src" || tok.Type != "Bearer" {
		t.Errorf("the token source's credentials gave %+v, %v; want its token as a bearer", tok, err)
	}
	if ud, err := creds.UniverseDomain(context.Background()); err != nil || ud != "googleapis.com" {
		t.Errorf("universe domain = %q, %v; want Google's default", ud, err)
	}
	if creds, err = storageCredentials(datasphere.Config{Project: testProject, Credentials: key}); err != nil {
		t.Fatal(err)
	} else if string(creds.JSON()) != string(key) {
		t.Error("a configured key did not load as itself")
	}
	if creds, err = storageCredentials(datasphere.Config{Project: testProject, Ambient: true}); err != nil {
		t.Fatal(err)
	} else if string(creds.JSON()) != string(adcKey) {
		t.Error("Ambient did not load the default credentials")
	}
}

// ADR 0024 M3b.4: the adapter from the neutral token source refuses an empty
// token or a zero expiry, keeps a source's error in the chain, and gives a
// good token as a bearer with no monotonic reading.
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
	if tok.Value != "ya29.ok" || tok.Type != "Bearer" || tok.Expiry != expiry.Round(0) {
		t.Errorf("Token() = %+v, want the source's value as a bearer, with its expiry and no monotonic reading", tok)
	}
}

// storageServer is a loopback JSON API that records each request's
// Authorization header and answers a bucket read.
func storageServer(t *testing.T) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Header.Get("Authorization"))
		mu.Unlock()
		_, _ = w.Write([]byte(`{"name":"bucket"}`))
	}))
	t.Cleanup(srv.Close)
	return srv, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), seen...)
	}
}

// providerAt is a provider built by New from cfg, its JSON API at srv.
func providerAt(t *testing.T, cfg datasphere.Config, srv *httptest.Server) *provider {
	t.Helper()
	p, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	gp := p.(*provider)
	gp.base = srv.URL + "/storage/v1/"
	gp.upload = srv.URL + "/upload/storage/v1/"
	return gp
}

// ADR 0024 M3b.4: a token source drives the storage client through the
// library's own transport, which caches the token in place and, within
// 225 s of its expiry, refreshes it in the background with a context that
// carries no deadline. The next requests carry the new token.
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
func TestATokenSourceDrivesTheStorageClient(t *testing.T) {
	quietGoogleEnvironment(t)
	srv, seen := storageServer(t)
	src := &sequenceTokens{
		steps:  []tokenStep{{value: "ya29.first", ttl: 200 * time.Second}, {value: "ya29.second", ttl: time.Hour}},
		called: make(chan int, 8),
		gate:   make(chan struct{}),
	}
	release := sync.OnceFunc(func() { close(src.gate) })
	t.Cleanup(release)
	p := providerAt(t, datasphere.Config{Project: testProject, Location: testLocation, Tokens: src}, srv)

	call := func() {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		var out bucketResource
		if err := p.doJSON(ctx, http.MethodGet, p.base+"b/bucket", nil, &out); err != nil || out.Name != "bucket" {
			t.Fatalf("read the bucket: %+v, %v", out, err)
		}
	}
	call()
	<-src.called
	call()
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
	deadline := time.Now().Add(10 * time.Second)
	for {
		call()
		got := seen()
		if got[len(got)-1] == "Bearer ya29.second" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no request carried the refreshed token; saw %q", got)
		}
		time.Sleep(5 * time.Millisecond)
	}

	got := seen()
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
}

// ADR 0024 M3b.4: an empty token or a zero expiry from the source fails the
// request before it is sent.
func TestTheStorageClientSendsNothingWithAnUnusableToken(t *testing.T) {
	quietGoogleEnvironment(t)
	for name, src := range map[string]returnTokens{
		"an empty token": {value: "", expiry: time.Now().Add(time.Hour)},
		"no expiry":      {value: "ya29.forever"},
	} {
		t.Run(name, func(t *testing.T) {
			srv, seen := storageServer(t)
			p := providerAt(t, datasphere.Config{Project: testProject, Location: testLocation, Tokens: src}, srv)
			for range 2 {
				var out bucketResource
				if err := p.doJSON(context.Background(), http.MethodGet, p.base+"b/bucket", nil, &out); !errors.Is(err, errTokenSource) {
					t.Errorf("read the bucket = %v, want errTokenSource", err)
				}
			}
			if n := len(seen()); n != 0 {
				t.Errorf("the server got %d requests, want 0", n)
			}
		})
	}
}

// ADR 0024 M3b.4 (review): the storage client loads a key as a service
// account and nothing else, so a file of another type, such as an external
// account whose token URL its author chose, is refused.
func TestStorageCredentialsTakeOnlyAServiceAccountKey(t *testing.T) {
	quietGoogleEnvironment(t)
	for name, key := range map[string]string{
		"an authorized user":  `{"type":"authorized_user","client_id":"x","client_secret":"y","refresh_token":"z"}`,
		"an external account": `{"type":"external_account","audience":"a","subject_token_type":"t","token_url":"https://127.0.0.1:1/token","credential_source":{"file":"/dev/null"}}`,
	} {
		if _, err := storageCredentials(datasphere.Config{Project: testProject, Credentials: []byte(key)}); err == nil {
			t.Errorf("storageCredentials took %s", name)
		}
	}
}
