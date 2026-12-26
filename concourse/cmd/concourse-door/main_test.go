package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	stdlog "log"
	"maps"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/sofmon/farcast/concourse/door"
	"github.com/sofmon/farcast/concourse/doorrules"
	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/concourse/sitecert/sitecerttest"
	"github.com/sofmon/farcast/planck/translate"
)

// notes is a log that a test can read while the door writes it.
type notes struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (n *notes) Write(b []byte) (int, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.buf.Write(b)
}

func (n *notes) String() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.buf.String()
}

// TestThePodThatFarcastWrites reads the arguments out of the Pod that planck
// renders. Its own tests hold it to this file.
func TestThePodThatFarcastWrites(t *testing.T) {
	raw, err := os.ReadFile("../../../planck/translate/testdata/published.yaml")
	if err != nil {
		t.Fatal(err)
	}
	_, text, found := strings.Cut(string(raw), "- name: "+translate.DoorContainer+"\n")
	if !found {
		t.Fatal("the Pod has no door")
	}
	args := regexp.MustCompile(`(?m)^ {12}- (\S+)$`).FindAllStringSubmatch(text[:strings.Index(text, "env:")], -1)
	if len(args) != 6 || args[0][1] != "serve" {
		t.Fatalf("the door is started with %v", args)
	}
	var rest []string
	for _, a := range args[1:] {
		rest = append(rest, a[1])
	}
	got, unknown := parse(rest)
	want := map[string]string{
		"--listen": ":10443", "--application-port": "8080",
		"--certificate": "/var/run/farcast/certificate", "--key": "/var/run/farcast/door-key", "--rules": "/etc/farcast/door",
	}
	if !maps.Equal(got, want) || unknown != nil {
		t.Errorf("the door reads %v, and does not know %v", got, unknown)
	}
	if doorPort != translate.DoorPort || applicationPort != translate.DefaultPort {
		t.Errorf("ready asks at %d and %d, and the Pod has %d and %d", doorPort, applicationPort, translate.DoorPort, translate.DefaultPort)
	}
	if !strings.Contains(text, "- name: "+podIP+"\n") {
		t.Errorf("the Pod does not set %s", podIP)
	}
}

func TestWhatDoesNotStart(t *testing.T) {
	dir := t.TempDir()
	good := []string{"serve", "--listen=127.0.0.1:0", "--application-port=8080", "--certificate=" + dir, "--key=" + dir, "--rules=" + dir}
	without := func(name string) (args []string) {
		for _, a := range good {
			if !strings.HasPrefix(a, name) {
				args = append(args, a)
			}
		}
		return args
	}
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = taken.Close() })

	for what, c := range map[string]struct {
		args []string
		pod  string
		want string
	}{
		"nothing":             {nil, "192.0.2.1", "usage"},
		"another word":        {[]string{"open"}, "192.0.2.1", "usage"},
		"no port":             {without("--listen"), "192.0.2.1", "--listen is missing"},
		"no folder":           {without("--rules"), "192.0.2.1", "--rules is missing"},
		"no address":          {good, "", "FARCAST_POD_IP"},
		"its own machine":     {good, "127.0.0.1", "FARCAST_POD_IP"},
		"a word for a port":   {append(slices.Clone(good), "--application-port=web"), "192.0.2.1", "not a number"},
		"a port of zero":      {append(slices.Clone(good), "--application-port=0"), "192.0.2.1", "1 to 65535"},
		"a port that is used": {append(slices.Clone(good), "--listen="+taken.Addr().String()), "192.0.2.1", "uses it already"},
	} {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		if err := run(ctx, c.args, c.pod, new(notes)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", what, err, c.want)
		}
		cancel()
	}
}

// TestADoorFromBeginningToEnd starts it as Kubernetes does, with the files of
// an application that has no certificate yet, and a flag of a newer farcast.
func TestADoorFromBeginningToEnd(t *testing.T) {
	log := new(notes)
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	dir := t.TempDir()
	go func() {
		done <- run(ctx, []string{
			"serve", "--listen=127.0.0.1:0", "--application-port=8080",
			"--certificate=" + dir, "--key=" + dir, "--rules=" + dir, "--colour=blue",
		}, "192.0.2.1", log)
	}()
	for end := time.Now().Add(5 * time.Second); !strings.Contains(log.String(), "the app's door is open"); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("it does not open: %s", log)
		}
	}
	// What other parts of Go write goes to the standard logger. An application
	// can choose the words.
	stdlog.Print("chosen by a stranger")
	stop()
	if err := <-done; err != nil {
		t.Errorf("it ends with %v", err)
	}
	if s := log.String(); !strings.Contains(s, "unknown=--colour\n") || !strings.Contains(s, "the app's door is closed") || stdlog.Writer() == os.Stderr {
		t.Errorf("the log says\n%s", s)
	}
}

// TestTheRealProgram is started and ended as Kubernetes does it, with three
// folders that each hold what belongs there.
func TestTheRealProgram(t *testing.T) {
	const site = "site.example"
	dir := t.TempDir()
	folder := func(name string) string {
		d := filepath.Join(dir, name)
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
		return d
	}
	certificates, keys, rules := folder("certificate"), folder("door-key"), folder("door")
	authority := sitecerttest.New(t)
	authority.Write(t, certificates, site)
	key, _, err := doorrules.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	_, entrance, err := doorrules.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	text, err := (&doorrules.Rules{
		Version: doorrules.Version, EntranceKeys: []string{entrance},
		Hostnames: []doorrules.Hostname{{Hostname: site, Kind: routes.KindPages}},
	}).Marshal()
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string][]byte{
		filepath.Join(keys, doorrules.KeyFile): key, filepath.Join(rules, doorrules.RulesFile): text,
	} {
		if err := os.WriteFile(name, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// A port that is free now. Nobody else in this test takes one.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	at := ln.Addr().String()
	_ = ln.Close()

	log := new(notes)
	c := exec.Command(built(t), "serve", "--listen="+at, "--application-port=8080",
		"--certificate="+certificates, "--key="+keys, "--rules="+rules)
	c.Env = []string{podIP + "=192.0.2.1"}
	c.Stdout, c.Stderr = log, log
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() { ended <- c.Wait() }()
	defer func() { _ = c.Process.Kill() }()
	for end := time.Now().Add(5 * time.Second); !strings.Contains(log.String(), "every hostname has its certificate"); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("it does not open: %s", log)
		}
	}
	if s := log.String(); !strings.Contains(s, "the rules were read") || !strings.Contains(s, "the door's own key was read") {
		t.Errorf("the log says\n%s", s)
	}
	// This test comes from the door's own machine, as the readiness check does,
	// and no visitor ever does.
	if _, err := tls.Dial("tcp", at, &tls.Config{RootCAs: authority.Roots, ServerName: site}); !errors.Is(err, io.EOF) {
		t.Errorf("from the door's own machine: %v", err)
	}

	if err := c.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-ended:
		if err != nil || !strings.HasSuffix(log.String(), "msg=\"the app's door is closed\"\n") {
			t.Errorf("it ends with %v, and the log says\n%s", err, log)
		}
	case <-time.After(10 * time.Second):
		t.Error("it does not end")
	}
	if strings.Contains(log.String(), site) {
		t.Errorf("a hostname is in the log\n%s", log)
	}
}

func built(t *testing.T) string {
	t.Helper()
	program := filepath.Join(t.TempDir(), "concourse-door")
	if out, err := exec.Command("go", "build", "-o", program, ".").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return program
}

// TestTheMemoryLimit is set for the whole process.
func TestTheMemoryLimit(t *testing.T) {
	before := debug.SetMemoryLimit(-1)
	defer debug.SetMemoryLimit(before)
	ctx, stop := context.WithCancel(t.Context())
	stop()
	dir := t.TempDir()
	if err := run(ctx, []string{
		"serve", "--listen=127.0.0.1:0", "--application-port=8080", "--certificate=" + dir, "--key=" + dir, "--rules=" + dir,
	}, "192.0.2.1", new(notes)); err != nil {
		t.Fatal(err)
	}
	if got := debug.SetMemoryLimit(-1); got != 96<<20 {
		t.Errorf("Go saves from %d MiB, want 96", got>>20)
	}
}

// TestReadySaysNothing starts the real program: what a failed check prints is
// kept by the provider.
func TestReadySaysNothing(t *testing.T) {
	program := built(t)
	for _, pod := range []string{"", "127.0.0.1", "rubbish"} {
		c := exec.Command(program, "ready")
		c.Env = []string{podIP + "=" + pod}
		out, err := c.CombinedOutput()
		var ended *exec.ExitError
		if !errors.As(err, &ended) || ended.ExitCode() != 1 || len(out) != 0 {
			t.Errorf("with the address %q: %v, and it prints %q", pod, err, out)
		}
	}
}

// TestWhatReadyAsks: both ports, at the Pod's own address, and not for longer
// than Kubernetes waits.
func TestWhatReadyAsks(t *testing.T) {
	defer func() { isReady = door.Ready }()
	for _, answer := range []bool{true, false} {
		isReady = func(ctx context.Context, pod netip.Addr, doorPort, applicationPort int) bool {
			until, ok := ctx.Deadline()
			if left := time.Until(until); !ok || left < time.Second || left > 2*time.Second {
				t.Errorf("it gives up after %v", left)
			}
			if pod.String() != "10.1.2.3" || doorPort != translate.DoorPort || applicationPort != translate.DefaultPort {
				t.Errorf("it asks at %v, ports %d and %d", pod, doorPort, applicationPort)
			}
			return answer
		}
		if err := run(t.Context(), []string{"ready"}, "10.1.2.3", io.Discard); (err == nil) != answer {
			t.Errorf("answered %v: %v", answer, err)
		}
	}
}

// TestWhatTheDoorIsMadeOf keeps out what a program that strangers reach has no
// use for. Its HTTP/2 is the one of Go itself (ADR 0026 decision 5).
func TestWhatTheDoorIsMadeOf(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "-f", "{{if not .Standard}}{{.ImportPath}}{{end}}", ".").Output()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"github.com/sofmon/farcast/concourse/authority",
		"github.com/sofmon/farcast/concourse/cmd/concourse-door",
		"github.com/sofmon/farcast/concourse/door",
		"github.com/sofmon/farcast/concourse/doorrules",
		"github.com/sofmon/farcast/concourse/internal/lots",
		"github.com/sofmon/farcast/concourse/internal/reserved",
		"github.com/sofmon/farcast/concourse/internal/strictjson",
		"github.com/sofmon/farcast/concourse/routes",
		"github.com/sofmon/farcast/concourse/sitecert",
	}
	got := strings.Fields(string(out))
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("beside Go itself, the door is made of\n%s", strings.Join(got, "\n"))
	}
}
