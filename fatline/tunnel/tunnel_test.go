package tunnel_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/sofmon/farcast/fatline"
	"github.com/sofmon/farcast/fatline/identity"
	"github.com/sofmon/farcast/fatline/tunnel"
)

// A caller has to tell a FatLine that is too old for a route from a service
// that is not running, because one needs a redeploy and the other does not.
// The refusals come from a real FatLine, so a change of its answers shows
// here, and their text is the one callers have always read.
func TestARefusedStreamSaysWhichRefusalItIs(t *testing.T) {
	m, err := identity.Mint("inst")
	if err != nil {
		t.Fatal(err)
	}
	server, err := tls.X509KeyPair(m.ServerCertPEM, m.ServerKeyPEM)
	if err != nil {
		t.Fatal(err)
	}
	operator, err := tls.X509KeyPair(m.ClientCertPEM, m.ClientKeyPEM)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(m.CACertPEM)

	addr, nobody := unusedAddr(t), unusedAddr(t)
	srv, err := fatline.New(fatline.Config{
		TunnelListen: addr, Endpoint: addr, Instance: "inst",
		ServerCert: server, ClientCA: pool,
		StreamRoutes: []fatline.StreamRoute{{Name: "absent", Addr: nobody}},
	})
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(t.Context()) }()

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	conn := connect(ctx, t, addr, tunnel.ClientIdentity{Cert: operator, CA: pool, ServerName: identity.ServerName("inst")})

	for _, row := range []struct {
		route    string
		is, isnt error
		text     string
	}{
		{"unheard-of", tunnel.ErrUnknownRoute, tunnel.ErrServiceUnreachable, `fatline: dial stream "unheard-of": 404 Not Found`},
		{"absent", tunnel.ErrServiceUnreachable, tunnel.ErrUnknownRoute, `fatline: dial stream "absent": 502 Bad Gateway`},
	} {
		c, err := conn.DialStream(ctx, row.route, -1)
		if err == nil {
			_ = c.Close()
			t.Fatalf("%s: the stream opened", row.route)
		}
		if !errors.Is(err, row.is) || errors.Is(err, row.isnt) {
			t.Errorf("%s: %v is not told apart as %v", row.route, err, row.is)
		}
		if err.Error() != row.text {
			t.Errorf("%s: the text is %q, want %q", row.route, err, row.text)
		}
	}
}

// connect dials until the server listens, which it does a moment after Serve
// is called.
func connect(ctx context.Context, t *testing.T, addr string, id tunnel.ClientIdentity) *tunnel.Conn {
	t.Helper()
	for {
		conn, err := tunnel.Connect(ctx, "https://"+addr, id)
		if err == nil {
			t.Cleanup(func() { _ = conn.Close() })
			return conn
		}
		select {
		case <-ctx.Done():
			t.Fatalf("connect: %v", err)
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// unusedAddr is a loopback address nothing listens on.
func unusedAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	return l.Addr().String()
}
