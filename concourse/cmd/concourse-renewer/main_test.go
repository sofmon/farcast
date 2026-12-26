package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"errors"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/concourse/authority"
	"github.com/sofmon/farcast/concourse/certstatus"
	"github.com/sofmon/farcast/concourse/order"
	"github.com/sofmon/farcast/concourse/renewer"
	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/technocore/kube"
)

const address = "https://dv.acme-v02.api.pki.goog/acct/1"

func write(t *testing.T, dir, name string, content []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), content, 0o600); err != nil {
		t.Fatal(err)
	}
}

func newAccount(t *testing.T) order.Account {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return order.Account{Address: address, Key: key}
}

func TestArguments(t *testing.T) {
	never := func() (renewer.Cluster, error) {
		t.Error("it went on")
		return nil, errors.New("no")
	}
	for _, args := range [][]string{
		nil,
		{"serve"},
		{"ready"},
		{"serve", "--routes=a", "--account=b"},
		{"serve", "--routes=a", "--account=b", "--proxy="},
		{"serve", "--routes=a", "--account=b", "--proxy"},
		{"serve", "--routes=a", "--account=b", "--proxy=c", "--routes=d"},
		{"serve", "--routes=a", "--account=b", "--proxy=c", "--more=d"},
		{"serve", "--routes=a", "--account=b", "--proxy=c", "d"},
	} {
		if err := run(t.Context(), args, &bytes.Buffer{}, never); !errors.Is(err, errUsage) {
			t.Errorf("%q: %v", args, err)
		}
	}
}

// TestThePodThatFarcastWrites starts the renewer as concourse/deploy writes it.
// Its own tests hold it to this file.
func TestThePodThatFarcastWrites(t *testing.T) {
	raw, err := os.ReadFile("../../deploy/testdata/renewer.yaml")
	if err != nil {
		t.Fatal(err)
	}
	_, pod, _ := strings.Cut(string(raw), "\nkind: Deployment\n")
	args := regexp.MustCompile(`(?m)^ {12}- (serve|--\S+)$`).FindAllStringSubmatch(pod, -1)
	if len(args) != 4 || args[0][1] != "serve" {
		t.Fatalf("the renewer is started with %v", args)
	}
	f, err := parse([]string{args[1][1], args[2][1], args[3][1]})
	if err != nil || *f != (folders{routes: "/etc/farcast/routes", own: "/var/run/farcast/account", proxy: "/var/run/farcast/egress"}) {
		t.Errorf("the renewer reads %+v: %v", f, err)
	}
	for _, folder := range []string{f.routes, f.own, f.proxy} {
		if !strings.Contains(pod, "mountPath: "+folder+"\n") {
			t.Errorf("nothing is mounted at %s", folder)
		}
	}
	if !strings.Contains(pod, "limits:\n              memory: 64Mi\n") || memory > 64<<20*3/4 {
		t.Errorf("Go begins to save at %d MiB, and the container does not end at 64", memory>>20)
	}
}

func TestWhatIsMounted(t *testing.T) {
	f := &folders{routes: t.TempDir(), own: t.TempDir(), proxy: t.TempDir()}
	if _, err := f.record(); err == nil {
		t.Error("there is a record in an empty folder")
	}
	if _, err := f.account(); err == nil {
		t.Error("there is an account in an empty folder")
	}
	want := &routes.Document{Version: routes.Version, Revision: 7, Since: "2026-12-24"}
	raw, err := want.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	write(t, f.routes, routes.Key, raw)
	if d, err := f.record(); err != nil || d.Revision != 7 {
		t.Errorf("the record is %+v, %v", d, err)
	}

	account := newAccount(t)
	files, err := account.Files()
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		write(t, f.own, name, content)
	}
	if a, err := f.account(); err != nil || a.Address != address || !a.Key.Equal(account.Key) {
		t.Errorf("the account is %q, %v", a.Address, err)
	}
	if err := os.Remove(filepath.Join(f.own, order.AddressFile)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.account(); err == nil {
		t.Error("half an account is an account")
	}
}

// There is one way out, and it is the proxy in the file. Without a good one
// nothing is sent at all.
func TestTheWayOut(t *testing.T) {
	google, err := authority.ByName(authority.Google)
	if err != nil {
		t.Fatal(err)
	}
	f := &folders{proxy: t.TempDir()}
	for _, content := range []string{
		"", "x", "http://", "http://proxy.example:1", "https://a:b@proxy.example:1", "http://a:b@", "::",
	} {
		write(t, f.proxy, renewer.ProxyFile, []byte(content))
		way := f.connect(google, newAccount(t))
		if _, ok := way.(noWay); !ok {
			t.Errorf("%q is a way out", content)
		}
	}
	if err := os.Remove(filepath.Join(f.proxy, renewer.ProxyFile)); err != nil {
		t.Fatal(err)
	}
	way := f.connect(google, newAccount(t))
	_, err1 := way.Order(t.Context(), "site.example", nil)
	for _, err := range []error{way.Reach(t.Context()), err1, way.Revoke(t.Context(), nil)} {
		if order.Problem(err) != certstatus.NoWay {
			t.Errorf("without a file: %v", err)
		}
	}

	// The one in the file is asked, with its credential.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	asked := make(chan string, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer func() { _ = c.Close() }()
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		b := make([]byte, 4096)
		n, _ := c.Read(b)
		asked <- string(b[:n])
		_, _ = c.Write([]byte("HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"))
	}()
	write(t, f.proxy, renewer.ProxyFile, []byte("http://renewer:secret@"+l.Addr().String()+"\n"))
	if err := f.connect(google, newAccount(t)).Reach(t.Context()); order.Problem(err) != certstatus.NoWay {
		t.Errorf("a refusal of the proxy is %v", err)
	}
	select {
	case got := <-asked:
		if !strings.HasPrefix(got, "CONNECT "+google.Host+":443 ") || !strings.Contains(got, "Proxy-Authorization: Basic ") {
			t.Errorf("the proxy was asked:\n%s", got)
		}
	case <-time.After(5 * time.Second):
		t.Error("the proxy was not asked")
	}
}

// empty is a cluster in which nothing has been published yet.
type empty struct{}

func (empty) GetSecret(context.Context, string, string) (*kube.Secret, error) {
	return nil, errors.New("no")
}

func (empty) PatchSecret(context.Context, string, string, string, map[string][]byte) (string, error) {
	return "", errors.New("no")
}

func (empty) GetConfigMap(context.Context, string, string) (*kube.ConfigMap, error) {
	return nil, errors.New("no")
}

func (empty) PatchConfigMap(context.Context, string, string, string, map[string]string) (string, error) {
	return "", errors.New("no")
}

func TestItRunsAndEnds(t *testing.T) {
	before, limit := log.Writer(), debug.SetMemoryLimit(-1)
	t.Cleanup(func() { log.SetOutput(before); debug.SetMemoryLimit(limit) })
	args := []string{"serve", "--routes=" + t.TempDir(), "--account=" + t.TempDir(), "--proxy=" + t.TempDir()}
	if err := run(t.Context(), args, &bytes.Buffer{}, func() (renewer.Cluster, error) { return nil, errors.New("no cluster") }); err == nil {
		t.Error("it runs outside a cluster")
	}
	ctx, stop := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer stop()
	var out bytes.Buffer
	if err := run(ctx, args, &out, func() (renewer.Cluster, error) { return empty{}, nil }); err != nil {
		t.Fatal(err)
	}
	if got := debug.SetMemoryLimit(-1); got != 44<<20 {
		t.Errorf("Go saves memory from %d bytes on", got)
	}
	if !strings.Contains(out.String(), "has started") || !strings.Contains(out.String(), "has ended") {
		t.Errorf("the log is:\n%s", out.String())
	}
	// From here on, what Go's libraries say is counted and not shown.
	log.Print("TEXT-FROM-OUTSIDE")
	if !strings.Contains(out.String(), "times=1") || strings.Contains(out.String(), "OUTSIDE") {
		t.Errorf("the log is:\n%s", out.String())
	}
}

// The renewer has no way to make Google's own calls, and it links no library
// for them.
func TestWhatItLinks(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Fatal(err)
	}
	allowed := map[string]bool{
		"golang.org/x/crypto/acme":        true,
		"golang.org/x/net/dns/dnsmessage": true,
	}
	for _, p := range strings.Fields(string(out)) {
		first, _, _ := strings.Cut(p, "/")
		if !strings.Contains(first, ".") || strings.HasPrefix(p, "github.com/sofmon/farcast/concourse/") ||
			p == "github.com/sofmon/farcast/technocore/kube" || allowed[p] {
			continue
		}
		t.Errorf("it links %s", p)
	}
}
