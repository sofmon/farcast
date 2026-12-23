package cli

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/allthing/control"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/fatline"
	"github.com/sofmon/farcast/fatline/identity"
)

// The commands through a real FatLine and to a real TLS listener with the leaf
// 'ai deploy' issues, and what the operator reads when FatLine is too old for
// the route or nothing listens behind it.
func TestAIReachesTheGatewayThroughFatLine(t *testing.T) {
	dir, meta := aiInstance(t)
	mtls, err := dir.LoadInstanceMTLS("prod")
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(mtls.CACertPEM)
	leaf := func(certPEM, keyPEM []byte, err error) tls.Certificate {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		cert, err := tls.X509KeyPair(certPEM, keyPEM)
		if err != nil {
			t.Fatal(err)
		}
		return cert
	}

	gateway, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		MinVersion: tls.VersionTLS13, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: pool,
		Certificates: []tls.Certificate{leaf(identity.IssueAllThingServer(mtls.CACertPEM, mtls.CAKeyPEM, "prod"))},
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(fullState())
	})}
	go func() { _ = srv.Serve(gateway) }()
	t.Cleanup(func() { _ = srv.Close() })

	unused := func() string {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = l.Close() }()
		return l.Addr().String()
	}
	saved := openAllThingDefault
	openAllThingDefault = openAllThing
	defer func() { openAllThingDefault = saved }()

	for _, row := range []struct {
		name   string
		routes []fatline.StreamRoute
		want   string // in the refusal; "" is the state
		kind   string
	}{
		{"served", []fatline.StreamRoute{{Name: control.StreamRoute, Addr: gateway.Addr().String()}}, "", ""},
		{"an older FatLine", nil, "run 'farcast redeploy prod'", kindVersionSkew},
		{"no gateway", []fatline.StreamRoute{{Name: control.StreamRoute, Addr: unused()}}, "'farcast ai deploy prod' deploys it again", kindTunnelUnreachable},
	} {
		addr := unused()
		boundary, err := fatline.New(fatline.Config{
			TunnelListen: addr, Endpoint: addr, Instance: "prod", ClientCA: pool,
			ServerCert: leaf(mtls.ServerCertPEM, mtls.ServerKeyPEM, nil), StreamRoutes: row.routes,
		})
		if err != nil {
			t.Fatal(err)
		}
		ctx, stop := context.WithCancel(t.Context())
		go func() { _ = boundary.Serve(ctx) }()
		listening(t, addr)
		meta.Carrier = &config.Carrier{Type: "nlb", Endpoint: addr, ServerName: identity.ServerName("prod")}
		saveMeta(t, dir, meta)

		out, errOut, code := farcastIn(t, dir, "-o", "json", "ai", "status", "prod")
		stop()
		if row.want == "" {
			var doc aiStatusResult
			if err := json.Unmarshal([]byte(out), &doc); err != nil || code != 0 || !reflect.DeepEqual(doc.State, fullState()) {
				t.Errorf("%s: exit %d, %v, %s%s", row.name, code, err, out, errOut)
			}
			continue
		}
		if msg, kind := aiEnvelope(t, out); code != 1 || !strings.Contains(msg, row.want) || kind != row.kind {
			t.Errorf("%s: exit %d, %q (%s), want %q (%s)", row.name, code, msg, kind, row.want, row.kind)
		}
	}
}

// listening waits for a server started a moment ago.
func listening(t *testing.T, addr string) {
	t.Helper()
	for range 500 {
		if c, err := net.Dial("tcp", addr); err == nil {
			_ = c.Close()
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the server does not listen")
}
