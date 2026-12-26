package main

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sofmon/farcast/fatline/policy"
)

// lockedBuffer is a log destination the watcher goroutine and the test both
// touch.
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

// waitFor polls buf for want, calling nudge (when set) every 20ms meanwhile.
func waitFor(t *testing.T, buf *lockedBuffer, want string, nudge func()) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for i := 0; !strings.Contains(buf.String(), want); i++ {
		if time.Now().After(deadline) {
			t.Fatalf("no %q within 5s:\n%s", want, buf.String())
		}
		if nudge != nil && i%10 == 0 {
			nudge()
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// The reload line carries a timestamp, like the decision lines beside it on the
// same stream: the 2026-11-10 walk could not time a reload's propagation
// across replicas from an untimestamped Fprintf.
func TestPolicyReloadIsTimestamped(t *testing.T) {
	path := filepath.Join(t.TempDir(), "policy.json")
	// A fresh one-application document each call: the watcher's first read
	// may land after any one write, so the test writes until it sees a reload.
	write := func() {
		c, err := policy.NewCredential()
		if err != nil {
			t.Fatal(err)
		}
		d := &policy.Document{Version: policy.Version, Apps: []policy.App{{Name: "web", Namespace: "demo", CredentialSHA256: policy.HashCredential(c)}}}
		data, err := d.Marshal()
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, path, data)
	}

	buf := &lockedBuffer{}
	var mu sync.Mutex
	var got *policy.Document
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		watchPolicy(ctx, path, nil, 2*time.Millisecond, func(doc *policy.Document) {
			mu.Lock()
			got = doc
			mu.Unlock()
		}, slog.New(slog.NewTextHandler(buf, nil)))
	}()
	defer func() { cancel(); <-done }()

	waitFor(t, buf, "reloaded", write)
	if !regexp.MustCompile(`(?m)^time=\S+ level=INFO msg="fatline: egress policy reloaded" applications=1$`).MatchString(buf.String()) {
		t.Errorf("the reload line is not a timestamped log record:\n%s", buf.String())
	}
	mu.Lock()
	if got == nil || len(got.Apps) != 1 {
		t.Errorf("the reloaded policy was not handed over: %+v", got)
	}
	mu.Unlock()

	writeFile(t, path, []byte("not json"))
	waitFor(t, buf, "refusing", nil)
	if !regexp.MustCompile(`(?m)^time=\S+ level=WARN msg="fatline: refusing an unreadable egress policy, keeping the previous one" err=`).MatchString(buf.String()) {
		t.Errorf("the refusal line is not a timestamped warning:\n%s", buf.String())
	}
}

// watch runs watchPolicy over path until the test ends, and returns its log and
// a channel of the documents it hands over.
func watch(t *testing.T, path string, inForce []byte) (*lockedBuffer, <-chan *policy.Document) {
	t.Helper()
	buf := &lockedBuffer{}
	got := make(chan *policy.Document, 16)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		watchPolicy(ctx, path, inForce, 2*time.Millisecond, func(d *policy.Document) { got <- d }, slog.New(slog.NewTextHandler(buf, nil)))
	}()
	t.Cleanup(func() { cancel(); <-done })
	return buf, got
}

// onePolicy is a valid document with one application of this name.
func onePolicy(t *testing.T, app string) []byte {
	t.Helper()
	c, err := policy.NewCredential()
	if err != nil {
		t.Fatal(err)
	}
	d := &policy.Document{Version: policy.Version, Apps: []policy.App{{Name: app, Namespace: "demo", CredentialSHA256: policy.HashCredential(c)}}}
	data, err := d.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// writeFile puts data at path in one piece, as Kubernetes changes a mounted
// file. Written in place, the file is empty for a moment, and a watcher that
// looks just then refuses a policy that no test wrote.
func writeFile(t *testing.T, path string, data []byte) {
	t.Helper()
	next := path + ".next"
	if err := os.WriteFile(next, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(next, path); err != nil {
		t.Fatal(err)
	}
}

// A file that was refused at start has not been loaded. The watcher says so
// again and again, says that nothing is allowed meanwhile, and takes the file
// once it can be read.
func TestAPolicyRefusedAtStartIsTriedAgain(t *testing.T) {
	path := filepath.Join(t.TempDir(), "policy.json")
	writeFile(t, path, []byte(`{"version": 99}`))
	buf, got := watch(t, path, nil)

	deadline := time.Now().Add(5 * time.Second)
	for strings.Count(buf.String(), "refusing an unreadable egress policy") < 3 {
		if time.Now().After(deadline) {
			t.Fatalf("a policy that is still broken is not complained about again:\n%s", buf.String())
		}
		time.Sleep(2 * time.Millisecond)
	}
	if s := buf.String(); strings.Contains(s, "keeping the previous one") || !strings.Contains(s, "no application may reach anything until it can be read") {
		t.Errorf("there is no previous policy to keep:\n%s", s)
	}

	writeFile(t, path, onePolicy(t, "web"))
	select {
	case d := <-got:
		if len(d.Apps) != 1 || d.Apps[0].Name != "web" {
			t.Errorf("handed over %+v", d)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("the repaired policy was not taken:\n%s", buf.String())
	}
}

// The policy in force is not loaded twice, and one that arrived between the
// first read and the watcher's start is not missed.
func TestTheWatcherStartsFromThePolicyInForce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "policy.json")
	first := onePolicy(t, "first")
	writeFile(t, path, first)
	_, same := watch(t, path, first)
	select {
	case <-same:
		t.Error("an unchanged policy was loaded again")
	case <-time.After(50 * time.Millisecond):
	}

	writeFile(t, path, onePolicy(t, "second"))
	_, changed := watch(t, path, first)
	select {
	case d := <-changed:
		if d.Apps[0].Name != "second" {
			t.Errorf("handed over %+v", d)
		}
	case <-time.After(5 * time.Second):
		t.Error("a policy that changed before the watcher started was missed")
	}
}
