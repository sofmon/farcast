package main

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/fatline/identity"
	fcrypto "github.com/sofmon/farcast/fatline/internal/crypto"
	"github.com/sofmon/farcast/fatline/tunnel"
)

// FatLine reads which instance it serves from its own server leaf — the name
// every client pins — and refuses to open a tunnel when it cannot.
func TestTunnelInstanceComesFromTheServerLeaf(t *testing.T) {
	m, err := identity.Mint("prod")
	if err != nil {
		t.Fatal(err)
	}
	cert, err := tls.X509KeyPair(m.ServerCertPEM, m.ServerKeyPEM)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := tunnelInstance(cert); err != nil || got != "prod" {
		t.Errorf("tunnelInstance = %q, %v; want prod", got, err)
	}

	ca, err := fcrypto.NewCA("prod")
	if err != nil {
		t.Fatal(err)
	}
	for name, issue := range map[string]func() (fcrypto.Leaf, error){
		"an address-only server leaf": func() (fcrypto.Leaf, error) { return ca.IssueServer("127.0.0.1") },
		"a client leaf":               func() (fcrypto.Leaf, error) { return ca.IssueClient(identity.OperatorURI("prod")) },
	} {
		leaf, err := issue()
		if err != nil {
			t.Fatal(err)
		}
		c, err := leaf.TLSCertificate()
		if err != nil {
			t.Fatal(err)
		}
		if got, err := tunnelInstance(c); err == nil {
			t.Errorf("%s: tunnelInstance = %q; want a refusal", name, got)
		}
	}
	if _, err := tunnelInstance(tls.Certificate{}); err == nil {
		t.Error("an empty certificate was accepted")
	}
}

// A policy FatLine cannot use must not take the operator's way in with it: the
// tunnel is what an instance is repaired through. The program starts, answers
// the tunnel, and lets no application out (ADR 0022 decision 5).
func TestAnUnusablePolicyLeavesTheTunnelUp(t *testing.T) {
	m, err := identity.Mint("prod")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	at := func(name string, data []byte) string {
		p := filepath.Join(dir, name)
		writeFile(t, p, data)
		return p
	}
	cert, key, ca := at("cert", m.ServerCertPEM), at("key", m.ServerKeyPEM), at("ca", m.CACertPEM)
	client, err := tls.X509KeyPair(m.ClientCertPEM, m.ClientKeyPEM)
	if err != nil {
		t.Fatal(err)
	}
	pool, err := fcrypto.PoolFromPEM(m.CACertPEM)
	if err != nil {
		t.Fatal(err)
	}
	id := tunnel.ClientIdentity{Cert: client, CA: pool, ServerName: identity.ServerName("prod")}

	for name, policyPath := range map[string]string{
		"not a document":  at("broken.json", []byte("not json")),
		"a later version": at("later.json", []byte(`{"version": 99, "apps": []}`)),
		"no file at all":  filepath.Join(dir, "absent.json"),
		"not a file":      dir,
	} {
		t.Run(name, func(t *testing.T) {
			tunnelAddr, egressAddr := freeAddr(t), freeAddr(t)
			ctx, cancel := context.WithCancel(t.Context())
			ended := make(chan error, 1)
			go func() {
				ended <- run(ctx, []string{"--tunnel-listen", tunnelAddr, "--egress-listen", egressAddr,
					"--cert", cert, "--key", key, "--ca", ca, "--policy", policyPath})
			}()
			defer func() {
				cancel()
				if err := <-ended; err != nil {
					t.Errorf("run: %v", err)
				}
			}()

			waitUp(t, tunnelAddr, ended)
			waitUp(t, egressAddr, ended)
			conn, err := tunnel.Connect(ctx, "https://"+tunnelAddr, id)
			if err != nil {
				t.Fatalf("the tunnel does not answer: %v", err)
			}
			defer func() { _ = conn.Close() }()

			proxy := &url.URL{Scheme: "http", Host: egressAddr, User: url.UserPassword("web", "anything")}
			client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxy)}}
			res, err := client.Get("https://api.example/")
			if err == nil {
				_, _ = io.Copy(io.Discard, res.Body)
				_ = res.Body.Close()
				t.Fatal("an application was let out with no policy")
			}
			if !strings.Contains(err.Error(), "Proxy Authentication Required") {
				t.Errorf("the refusal is %v, want 407", err)
			}
		})
	}
}

func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	return l.Addr().String()
}

// waitUp waits until addr accepts connections, or fails when run has ended.
func waitUp(t *testing.T, addr string, ended chan error) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-ended:
			ended <- err
			t.Fatalf("FatLine ended: %v", err)
		default:
		}
		if c, err := net.Dial("tcp", addr); err == nil {
			_ = c.Close()
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("%s does not answer", addr)
}
