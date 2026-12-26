package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sofmon/farcast/fatline/event"
	"github.com/sofmon/farcast/fatline/policy"
	"github.com/sofmon/farcast/manifest/parser"
	"github.com/sofmon/farcast/shrike"
)

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// Shrike's reload line is timestamped like FatLine's, which it mirrors: a
// reload is timed by comparing the two.
func TestDeclaredContractReloadIsTimestamped(t *testing.T) {
	path := filepath.Join(t.TempDir(), "policy.json")
	write := func() {
		c, err := policy.NewCredential()
		if err != nil {
			t.Fatal(err)
		}
		d := &policy.Document{Version: policy.Version, Apps: []policy.App{{
			Name: "web", Namespace: "demo", CredentialSHA256: policy.HashCredential(c),
			External: []parser.External{{Host: "api.example.com", Reason: "test"}},
		}}}
		data, err := d.Marshal()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	buf := &lockedBuffer{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		watchPolicy(ctx, path, nil, 2*time.Millisecond, shrike.New(shrike.Config{}), slog.New(slog.NewTextHandler(buf, nil)))
	}()
	defer func() { cancel(); <-done }()

	wait := func(want string, nudge func()) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for i := 0; !strings.Contains(buf.String(), want); i++ {
			if time.Now().After(deadline) {
				t.Fatalf("no %q within 5s:\n%s", want, buf.String())
			}
			// The watcher's first read may land after any one write.
			if nudge != nil && i%10 == 0 {
				nudge()
			}
			time.Sleep(2 * time.Millisecond)
		}
	}
	wait("reloaded", write)
	if !regexp.MustCompile(`(?m)^time=\S+ level=INFO msg="shrike: declared contract reloaded" applications=1 hosts=1 calls=0$`).MatchString(buf.String()) {
		t.Errorf("the reload line is not a timestamped log record:\n%s", buf.String())
	}
	if err := os.WriteFile(path, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	wait("refusing", nil)
	if !regexp.MustCompile(`(?m)^time=\S+ level=WARN msg="shrike: refusing an unreadable egress policy, keeping the previous one" err=`).MatchString(buf.String()) {
		t.Errorf("the refusal line is not a timestamped warning:\n%s", buf.String())
	}
}

// The contract is every application's, with the calls under who makes them. The
// bytes come back too, so the watcher starts from what was read and reports no
// change that was none.
func TestReadContract(t *testing.T) {
	path := filepath.Join(t.TempDir(), "policy.json")
	if c, raw, err := readContract(path); err != nil || raw != nil || c.apps != 0 {
		t.Errorf("no file: %+v, %q, %v; want an empty contract", c, raw, err)
	}
	app := func(name string, calls ...policy.Call) policy.App {
		return policy.App{Name: name, Namespace: "shop", CredentialSHA256: policy.HashCredential(name), Calls: calls, External: []parser.External{{Host: name + ".example"}}}
	}
	api := app("api")
	api.Service = policy.ServiceAddr("shop", "api")
	want, err := (&policy.Document{Version: policy.Version, Apps: []policy.App{api, app("web", policy.Call{Namespace: "shop", App: "api", Reason: "orders"})}}).Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, want, 0o600); err != nil {
		t.Fatal(err)
	}
	c, raw, err := readContract(path)
	if err != nil || string(raw) != string(want) {
		t.Fatalf("the file came back as %q, %v", raw, err)
	}
	if c.apps != 2 || len(c.hosts) != 2 || len(c.calls) != 1 || c.calls[0] != (shrike.Call{Namespace: "shop", App: "web", CalleeNamespace: "shop", CalleeApp: "api"}) {
		t.Errorf("contract %+v", c)
	}
	if err := os.WriteFile(path, []byte(`{"version":1,"apps":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, raw, err := readContract(path); err == nil || raw != nil {
		t.Errorf("a document of another version: %q, %v; want an error and no bytes", raw, err)
	}
}

// Shrike shares its Pod with FatLine. If it ended on a policy it cannot read, the
// Pod would leave the tunnel's Service, and the operator could not come in to
// put the policy right.
func TestABrokenPolicyDoesNotEndTheMonitor(t *testing.T) {
	dir, err := os.MkdirTemp("", "shrike") // a socket's path has to be short
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	path, socket := filepath.Join(dir, "policy.json"), filepath.Join(dir, "s")
	if err := os.WriteFile(path, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() { ended <- run([]string{"--socket", socket, "--policy", path}) }()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		select {
		case err := <-ended:
			t.Fatalf("the monitor ended: %v", err)
		default:
		}
		if c, err := net.Dial("unix", socket); err == nil {
			_ = c.Close()
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the monitor does not listen")
		}
	}
}

// aDeclaredCall writes a policy in which shop/web calls shop/api, and returns the event
// of such a call.
func aDeclaredCall(t *testing.T, path string) event.Event {
	t.Helper()
	api := policy.App{Name: "api", Namespace: "shop", CredentialSHA256: policy.HashCredential("api"), Service: policy.ServiceAddr("shop", "api")}
	web := policy.App{Name: "web", Namespace: "shop", CredentialSHA256: policy.HashCredential("web"), Calls: []policy.Call{{Namespace: "shop", App: "api", Reason: "orders"}}}
	body, err := (&policy.Document{Version: policy.Version, Apps: []policy.App{api, web}}).Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	return event.Event{Kind: event.Allow, Proto: event.ProtoCall, Tenant: "shop", App: "web", CalleeTenant: "shop", CalleeApp: "api"}
}

// The declared graph reaches the monitor when the policy changes.
func TestAReloadBringsTheDeclaredCalls(t *testing.T) {
	path := filepath.Join(t.TempDir(), "policy.json")
	mon := shrike.New(shrike.Config{})
	mon.Emit(aDeclaredCall(t, path))
	go watchPolicy(t.Context(), path, nil, 2*time.Millisecond, mon, slog.New(slog.DiscardHandler))
	for deadline := time.Now().Add(20 * time.Second); !mon.Snapshot().Calls[0].Declared; time.Sleep(2 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the call is not declared, though the policy has it")
		}
	}
}

// And when the monitor starts: its first picture knows the graph.
func TestTheMonitorStartsWithTheDeclaredCalls(t *testing.T) {
	dir, err := os.MkdirTemp("", "shrike") // a socket's path has to be short
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	path, socket := filepath.Join(dir, "policy.json"), filepath.Join(dir, "s")
	call := aDeclaredCall(t, path)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	status := ln.Addr().String()
	_ = ln.Close()
	go func() { _ = run([]string{"--socket", socket, "--policy", path, "--status-listen", status}) }()
	for deadline := time.Now().Add(policyPollInterval / 2); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		sink := shrike.NewDialSink(socket)
		sink.Emit(call)
		_ = sink.Close()
		res, err := http.Get("http://" + status + shrike.StatusPath)
		if err != nil {
			continue
		}
		var snap shrike.Snapshot
		err = json.NewDecoder(res.Body).Decode(&snap)
		_ = res.Body.Close()
		if err != nil || len(snap.Calls) == 0 {
			continue
		}
		if !snap.Calls[0].Declared {
			t.Errorf("the monitor started without the graph: %+v", snap.Calls[0])
		}
		return
	}
	t.Fatal("the monitor showed no call before it would have read the policy again")
}
