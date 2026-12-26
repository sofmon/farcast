package fatline_test

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sofmon/farcast/fatline"
	"github.com/sofmon/farcast/fatline/event"
	"github.com/sofmon/farcast/fatline/identity"
	fcrypto "github.com/sofmon/farcast/fatline/internal/crypto"
	"github.com/sofmon/farcast/fatline/policy"
)

// deployment is a FatLine with both listeners and one deployment, "shop", of
// which web declares that it calls api. api echoes over TLS.
type deployment struct {
	srv         *fatline.Server
	ca          *fcrypto.CA
	egress      string
	tunnel      string
	credentials map[string]string
	events      *recorded
}

func appCert(t *testing.T, ca *fcrypto.CA, name string) tls.Certificate {
	t.Helper()
	leaf, err := ca.IssuePeer(identity.AppURI("inst", "shop", name), identity.AppServerName("shop", name))
	if err != nil {
		t.Fatal(err)
	}
	cert, err := leaf.TLSCertificate()
	if err != nil {
		t.Fatal(err)
	}
	return cert
}

func startDeployment(t *testing.T) *deployment {
	t.Helper()
	ca, err := fcrypto.NewCA("inst")
	if err != nil {
		t.Fatal(err)
	}
	d := &deployment{ca: ca, egress: freeAddr(t), tunnel: freeAddr(t), events: &recorded{}, credentials: map[string]string{}}
	d.srv, err = fatline.New(fatline.Config{
		EgressListen: d.egress, TunnelListen: d.tunnel, Instance: "inst",
		ServerCert: serverCert(t, ca, "127.0.0.1"), ClientCA: ca.CertPool(),
		Policy: d.policy(t, true), Events: d.events,
	})
	if err != nil {
		t.Fatal(err)
	}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{appCert(t, ca, "api")},
		ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: ca.CertPool(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { _, _ = io.Copy(c, c); _ = c.Close() }()
		}
	}()
	fatline.SetEgressWorld(d.srv, nil, func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr != policy.ServiceAddr("shop", "api") {
			return nil, errors.New("nobody there")
		}
		return (&net.Dialer{}).DialContext(ctx, network, ln.Addr().String())
	})
	go func() { _ = d.srv.Serve(t.Context()) }()
	waitDial(t, d.egress)
	waitDial(t, d.tunnel)
	return d
}

// policy is the deployment's, with new credentials as every `farcast run` mints
// them.
func (d *deployment) policy(t *testing.T, calls bool) *policy.Document {
	t.Helper()
	doc := &policy.Document{Version: policy.Version}
	for _, name := range []string{"api", "web"} {
		credential, err := policy.NewCredential()
		if err != nil {
			t.Fatal(err)
		}
		d.credentials[name] = credential
		app := policy.App{Name: name, Namespace: "shop", CredentialSHA256: policy.HashCredential(credential)}
		if calls && name == "api" {
			app.Service = policy.ServiceAddr("shop", "api")
		}
		if calls && name == "web" {
			app.Calls = []policy.Call{{Namespace: "shop", App: "api", Reason: "orders"}}
		}
		doc.Apps = append(doc.Apps, app)
	}
	body, err := doc.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if doc, err = policy.Parse(body); err != nil {
		t.Fatal(err)
	}
	return doc
}

// call opens web's call to api, with TLS inside.
func (d *deployment) call(t *testing.T) (*tls.Conn, error) {
	t.Helper()
	conn := dialRaw(t, d.egress)
	req := &http.Request{Method: http.MethodConnect, URL: &url.URL{Opaque: "api.shop.app.farcast:443"}, Host: "api.shop.app.farcast:443", Header: http.Header{}}
	req.SetBasicAuth("web", d.credentials["web"])
	req.Header["Proxy-Authorization"] = req.Header["Authorization"]
	if err := req.Write(conn); err != nil {
		t.Fatal(err)
	}
	// Nothing follows the answer until this side greets, so reading it byte by
	// byte is only a way not to buffer.
	head := ""
	_ = conn.SetReadDeadline(time.Now().Add(patience))
	for b := make([]byte, 1); !strings.HasSuffix(head, "\r\n\r\n"); head += string(b) {
		if _, err := io.ReadFull(conn, b); err != nil {
			t.Fatalf("CONNECT: %v after %q", err, head)
		}
	}
	_ = conn.SetReadDeadline(time.Time{})
	if status, _, _ := strings.Cut(head, "\r\n"); !strings.HasPrefix(status, "HTTP/1.1 200 ") {
		return nil, errors.New(status)
	}
	c := tls.Client(conn, &tls.Config{MinVersion: tls.VersionTLS13, ServerName: "api.shop.app.farcast", RootCAs: d.ca.CertPool(), Certificates: []tls.Certificate{appCert(t, d.ca, "web")}})
	return c, c.Handshake()
}

// The policy document decides. A new one that only brings new credentials, as
// every run does, leaves an open call alone; one that no longer has the call
// closes it, and refuses the next.
func TestThePolicyDocumentDecidesAboutCalls(t *testing.T) {
	d := startDeployment(t)
	c, err := d.call(t)
	if err != nil {
		t.Fatal(err)
	}
	echo(t, c, "an order")
	d.srv.ReloadPolicy(d.policy(t, true))
	echo(t, c, "an order after a new run")

	d.srv.ReloadPolicy(d.policy(t, false))
	_ = c.SetReadDeadline(time.Now().Add(patience))
	if n, err := c.Read(make([]byte, 1)); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("the call outlived its declaration: %d, %v", n, err)
	}
	d.events.saw(t, event.Close, event.ReasonPolicyChanged)
	if _, err := d.call(t); err == nil || !strings.Contains(err.Error(), "403") {
		t.Errorf("the next call: %v, want 403", err)
	}
	d.events.saw(t, event.Deny, event.ReasonCallNotDeclared)

	d.srv.ReloadPolicy(nil)
	if _, err := d.call(t); err == nil || !strings.Contains(err.Error(), "407") {
		t.Errorf("with no policy at all: %v, want 407", err)
	}
}

// An application that sends as much as it can on as many calls as it can does
// not keep the operator out. The tunnel answers through the same process.
func TestTheTunnelAnswersUnderBusyCalls(t *testing.T) {
	d := startDeployment(t)
	var wg sync.WaitGroup
	defer wg.Wait()
	calls := make([]*tls.Conn, fatline.CallLimits().PerCaller)
	for i := range calls {
		c, err := d.call(t)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = c.NetConn().Close() }()
		calls[i] = c
	}
	if _, err := d.call(t); err == nil || !strings.Contains(err.Error(), "503") {
		t.Errorf("one call more than its share: %v, want 503", err)
	}
	for _, c := range calls {
		wg.Go(func() {
			for junk := make([]byte, 64<<10); ; {
				if _, err := c.Write(junk); err != nil {
					return
				}
			}
		})
		wg.Go(func() { _, _ = io.Copy(io.Discard, c) })
	}

	op := operatorConn(t, d.ca, d.tunnel)
	var took []time.Duration
	for range 50 {
		time.Sleep(10 * time.Millisecond)
		start := time.Now()
		if _, err := op.Status(t.Context()); err != nil {
			t.Fatal(err)
		}
		took = append(took, time.Since(start))
	}
	slices.Sort(took)
	t.Logf("the tunnel's status under %d busy calls: median %v, longest %v", len(calls), took[25], took[49])
	if took[25] > time.Second {
		t.Errorf("half of the operator's requests took longer than %v", took[25])
	}
}

// docs/call.md promises callers these numbers.
func TestTheCallLimitsAreTheContracts(t *testing.T) {
	raw, err := os.ReadFile("docs/call-fixtures.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct{ Limits map[string]int64 }
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	l := fatline.CallLimits()
	want := map[string]int64{
		"open_calls_per_caller":       int64(l.PerCaller),
		"open_calls":                  int64(l.Total),
		"reach_seconds":               int64(l.Reach / time.Second),
		"first_record_seconds":        int64(l.FirstRecord / time.Second),
		"idle_seconds":                int64(l.Idle / time.Second),
		"bytes_per_second_per_caller": l.BytesPerSecond,
	}
	for name, v := range want {
		if got, ok := doc.Limits[name]; !ok || got != v {
			t.Errorf("%s is %d in the contract, and FatLine runs with %d", name, got, v)
		}
	}
	if len(doc.Limits) != len(want) {
		t.Errorf("the contract names %d limits, FatLine has %d", len(doc.Limits), len(want))
	}
}
