package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sofmon/farcast/allthing/runtime"
	"github.com/sofmon/farcast/fatline/identity"
	"github.com/sofmon/farcast/technocore/kernel"
)

type blind struct{}

func (blind) Status(context.Context) (kernel.Status, error) {
	return kernel.Status{}, errors.New("no kernel")
}

func noKernel() (runtime.Meter, error) { return blind{}, nil }

type buffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *buffer) Write(p []byte) (int, error) { b.mu.Lock(); defer b.mu.Unlock(); return b.b.Write(p) }
func (b *buffer) String() string              { b.mu.Lock(); defer b.mu.Unlock(); return b.b.String() }

func material(t *testing.T) (*identity.Material, map[string]string) {
	t.Helper()
	ca, err := identity.Mint("prod")
	if err != nil {
		t.Fatal(err)
	}
	cert, key, err := identity.IssueAllThingServer(ca.CACertPEM, ca.CAKeyPEM, "prod")
	if err != nil {
		t.Fatal(err)
	}
	clientCert, clientKey, err := identity.IssueSystemClient(ca.CACertPEM, ca.CAKeyPEM, "prod", identity.AllThing)
	if err != nil {
		t.Fatal(err)
	}
	return ca, map[string]string{envCA: string(ca.CACertPEM), envCert: string(cert), envKey: string(key),
		envClientCert: string(clientCert), envClientKey: string(clientKey)}
}

// free finds an address on the loopback.
func free(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	return l.Addr().String()
}

// The process as it is deployed: no model, storage that does not answer, no
// word from the kernel. It serves, says why not, and stops when it is told.
func TestItServesWithNothingAroundIt(t *testing.T) {
	ca, env := material(t)
	data, health, control := free(t), free(t), free(t)
	nowhere := free(t)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	out, over := &buffer{}, make(chan error, 1)
	go func() {
		over <- run(ctx, []string{"serve", "--instance=prod", "--listen=" + data, "--health-listen=" + health, "--control-listen=" + control,
			"--storage=https://" + nowhere, "--storage-status=http://" + nowhere}, func(k string) string { return env[k] }, out, noKernel)
	}()
	cert, key, err := identity.IssueAppClient(ca.CACertPEM, ca.CAKeyPEM, "prod", "shop", "web")
	if err != nil {
		t.Fatal(err)
	}
	ask := func(addr string, certPEM, keyPEM []byte, method, path string, headers ...string) (int, string, string) {
		c, scheme := &tls.Config{ServerName: identity.AllThingServerName("prod"), RootCAs: x509.NewCertPool(), MinVersion: tls.VersionTLS13}, "https://"
		c.RootCAs.AppendCertsFromPEM(ca.CACertPEM)
		if certPEM == nil {
			scheme = "http://"
		} else {
			leaf, err := tls.X509KeyPair(certPEM, keyPEM)
			if err != nil {
				t.Fatal(err)
			}
			c.Certificates = []tls.Certificate{leaf}
		}
		client := &http.Client{Transport: &http.Transport{TLSClientConfig: c, DisableKeepAlives: true}, Timeout: 20 * time.Second}
		r, _ := http.NewRequestWithContext(t.Context(), method, scheme+addr+path, strings.NewReader(`{"messages":[{"role":"user","content":"canary"}]}`))
		for i := 0; i < len(headers); i += 2 {
			r.Header.Set(headers[i], headers[i+1])
		}
		resp, err := client.Do(r)
		if err != nil {
			return 0, "", err.Error()
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, resp.Header.Get("X-Farcast-Code"), string(b)
	}
	for start := time.Now(); ; time.Sleep(20 * time.Millisecond) {
		if status, _, _ := ask(health, nil, nil, http.MethodGet, "/readyz"); status == http.StatusOK {
			break
		}
		if time.Since(start) > 10*time.Second {
			t.Fatalf("it does not get ready: %s", out)
		}
	}
	if status, code, body := ask(data, cert, key, http.MethodPost, "/v1/chat", "X-Farcast-Depth", "casual"); status != http.StatusForbidden || code != "refused" {
		t.Errorf("a chat: %d %s %s", status, code, body)
	}
	if status, code, body := ask(data, cert, key, http.MethodPost, "/v1/tasks/triage/work"); status != http.StatusServiceUnavailable || code != "unavailable" {
		t.Errorf("work, with storage away: %d %s %s", status, code, body)
	}
	if status, _, body := ask(data, cert, key, http.MethodGet, "/v1/status"); status != http.StatusOK || strings.Count(body, `"private":"absent"`) != 3 {
		t.Errorf("the status: %d %s", status, body)
	}
	if status, _, body := ask(control, ca.ClientCertPEM, ca.ClientKeyPEM, http.MethodGet, "/v1/state"); status != http.StatusOK || !strings.Contains(body, `"instance":"prod"`) {
		t.Errorf("the state: %d %s", status, body)
	}
	if status, code, _ := ask(control, cert, key, http.MethodGet, "/v1/state"); code != "permission" {
		t.Errorf("an application asks for the state: %d %s", status, code)
	}
	if status, _, _ := ask(health, nil, nil, http.MethodGet, "/livez"); status != http.StatusOK {
		t.Errorf("alive: %d", status)
	}
	stop()
	select {
	case err := <-over:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("it does not stop")
	}
	if s := out.String(); !strings.Contains(s, "allthing stopped") || strings.Contains(s, "canary") || strings.Contains(s, "shop") {
		t.Errorf("the log says %s", s)
	}
}

// A model that is up is put down before the last calls are waited for, and a
// listener that cannot be had ends the process.
func TestTheLoopIsToldFirst(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = taken.Close() }()
	looped := false
	loop := func(ctx context.Context) { <-ctx.Done(); looped = true }
	idle := func(addr string) *http.Server {
		return &http.Server{Addr: addr, Handler: http.NotFoundHandler(), ReadHeaderTimeout: time.Second}
	}
	err = serve(t.Context(), loop, []*http.Server{idle("127.0.0.1:0"), idle(taken.Addr().String()), idle("127.0.0.1:0")}, slog.New(slog.DiscardHandler))
	if err == nil || !looped {
		t.Errorf("it ended with %v, and the loop with %t", err, looped)
	}
}

func TestItRefusesToStartWrong(t *testing.T) {
	_, env := material(t)
	good := []string{"serve", "--instance=prod", "--storage=https://a:1", "--storage-status=http://a:2"}
	without := func(k, v string) map[string]string { m := maps.Clone(env); m[k] = v; return m }
	for name, c := range map[string]struct {
		args []string
		env  map[string]string
		say  string
	}{
		"nothing":            {nil, env, "usage"},
		"another word":       {[]string{"deploy"}, env, "usage"},
		"no instance":        {[]string{"serve", good[2], good[3]}, env, "--instance"},
		"no storage":         {good[:2], env, "--storage"},
		"no listener":        {append(slices.Clone(good), "--listen="), env, "listeners"},
		"a word too many":    {append(slices.Clone(good), "x"), env, "flags only"},
		"an unknown flag":    {append(slices.Clone(good), "--open"), env, "open"},
		"storage in clear":   {[]string{good[0], good[1], "--storage=http://a:1", good[3]}, env, "https"},
		"a crash that dumps": {good, without("GOTRACEBACK", "crash"), "GOTRACEBACK"},
		"all stacks":         {good, without("GOTRACEBACK", "ALL"), "GOTRACEBACK"},
		"no CA":              {good, without(envCA, ""), envCA},
		"no client key":      {good, without(envClientKey, ""), envClientKey},
		"a key that is none": {good, without(envKey, "canary"), "valid pair"},
		"another key":        {good, without(envClientKey, env[envKey]), "valid pair"},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			err := run(ctx, c.args, func(k string) string { return c.env[k] }, io.Discard, noKernel)
			if err == nil || !strings.Contains(err.Error(), c.say) || strings.Contains(err.Error(), "canary") || strings.Contains(err.Error(), "PRIVATE") {
				t.Errorf("got %v, want something about %s", err, c.say)
			}
		})
	}
	err := run(t.Context(), good, func(k string) string { return env[k] }, io.Discard, func() (runtime.Meter, error) { return nil, errors.New("no cluster") })
	if err == nil || !strings.Contains(err.Error(), "no cluster") {
		t.Errorf("without a cluster: %v", err)
	}
}

// What would show the inside of a process that holds everybody's questions is
// not in it. Importing net/http/pprof is enough to serve it, so the whole
// graph is looked at.
func TestNothingInItShowsItsMemory(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Skipf("go list: %v", err)
	}
	deps := strings.Fields(string(out))
	if !slices.Contains(deps, "github.com/sofmon/farcast/allthing/gateway") {
		t.Fatal("the graph is not this program's")
	}
	for _, bad := range []string{"net/http/pprof", "runtime/pprof", "expvar", "net/http/httptest", "golang.org/x/net/trace", "testing",
		"github.com/sofmon/farcast/allthing/internal/memstore", "github.com/sofmon/farcast/allthing/internal/backends/fake"} {
		if slices.Contains(deps, bad) {
			t.Errorf("%s is in the gateway", bad)
		}
	}
}
