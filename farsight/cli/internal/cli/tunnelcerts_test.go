package cli

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/fatline/identity"
	"github.com/sofmon/farcast/fatline/tunnel"
)

// Every redeploy makes the tunnel's two certificates new
// (docs/design/instance-certificates-design.md, step 1): what the cluster gets
// is what this machine saves, from the CA that was there, and the CA's own files
// are not touched.
func TestRedeployRenewsTheTunnelsCertificates(t *testing.T) {
	dir := config.Dir(t.TempDir())
	const name = "prod"
	connectedInstance(t, dir, name)
	before, err := dir.LoadInstanceMTLS(name)
	if err != nil {
		t.Fatal(err)
	}
	fc := &fakeCluster{}
	c := testRedeploy(&fakeProvider{}, &fakeBuilder{})
	c.assumeYes = true
	c.newCluster = func(clusterRef) (clusterApplier, error) { return fc, nil }
	env, out := testEnv(dir, output.ModeHuman)
	if err := c.Run(context.Background(), env, []string{name}); err != nil {
		t.Fatal(err)
	}
	after, err := dir.LoadInstanceMTLS(name)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(after.CACertPEM, before.CACertPEM) || !bytes.Equal(after.CAKeyPEM, before.CAKeyPEM) {
		t.Error("a redeploy changed the instance's certificate authority")
	}
	for what, pair := range map[string][2][]byte{
		"FatLine's certificate":  {before.ServerCertPEM, after.ServerCertPEM},
		"FatLine's key":          {before.ServerKeyPEM, after.ServerKeyPEM},
		"the operator's":         {before.ClientCertPEM, after.ClientCertPEM},
		"the operator's own key": {before.ClientKeyPEM, after.ClientKeyPEM},
	} {
		if bytes.Equal(pair[0], pair[1]) {
			t.Errorf("%s is the old one", what)
		}
	}
	if len(fc.applied) != 1 {
		t.Fatalf("applied %d times", len(fc.applied))
	}
	stream := string(fc.applied[0])
	if !strings.Contains(stream, base64.StdEncoding.EncodeToString(after.ServerCertPEM)) || strings.Contains(stream, base64.StdEncoding.EncodeToString(before.ServerCertPEM)) {
		t.Error("the cluster did not get the certificate that this machine saved")
	}
	for what, secret := range map[string][]byte{"the CA's key": after.CAKeyPEM, "the operator's key": after.ClientKeyPEM, "the operator's certificate": after.ClientCertPEM} {
		if strings.Contains(stream, base64.StdEncoding.EncodeToString(secret)) {
			t.Errorf("the cluster got %s", what)
		}
	}
	// Old and new work with each other, so nobody is locked out while it changes.
	handshake(t, name, before, after)
	handshake(t, name, after, before)
	handshake(t, name, after, after)
	if day := time.Now().UTC().AddDate(0, 0, 90).Format(time.DateOnly); !strings.Contains(out.String(), "  tunnel:      both certificates are new, until "+day+"\n") {
		t.Errorf("the result does not say how long the new ones last:\n%s", out)
	}
}

// handshake is a client with one set of files at a server with another.
func handshake(t *testing.T, name string, client, server config.MTLSMaterial) {
	t.Helper()
	id, err := clientIdentity(client, name)
	if err != nil {
		t.Fatal(err)
	}
	pair, err := tls.X509KeyPair(server.ServerCertPEM, server.ServerKeyPEM)
	if err != nil {
		t.Fatal(err)
	}
	near, far := net.Pipe()
	defer func() { _ = near.Close(); _ = far.Close() }()
	done := make(chan error, 1)
	go func() {
		s := tls.Server(far, &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{pair}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: id.CA})
		err := s.Handshake()
		if err == nil {
			_, err = s.Write([]byte("."))
		}
		done <- err
	}()
	c := tls.Client(near, &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{id.Cert}, RootCAs: id.CA, ServerName: id.ServerName})
	_, err = io.ReadFull(c, make([]byte, 1))
	if err = errors.Join(err, <-done); err != nil {
		t.Errorf("the handshake failed: %v", err)
	}
}

// Whatever stops a redeploy before FatLine runs with its new certificate, this
// machine keeps the files it had, and they still work.
func TestAStoppedRedeployKeepsTheOldCertificates(t *testing.T) {
	for name, change := range map[string]func(*fakeCluster){
		"the apply fails":   func(fc *fakeCluster) { fc.applyErr = errors.New("no") },
		"the rollout fails": func(fc *fakeCluster) { fc.rolloutErr = errors.New("timed out") },
	} {
		t.Run(name, func(t *testing.T) {
			dir := config.Dir(t.TempDir())
			connectedInstance(t, dir, "prod")
			before, err := dir.LoadInstanceMTLS("prod")
			if err != nil {
				t.Fatal(err)
			}
			fc := &fakeCluster{}
			change(fc)
			c := testRedeploy(&fakeProvider{}, &fakeBuilder{})
			c.assumeYes = true
			c.newCluster = func(clusterRef) (clusterApplier, error) { return fc, nil }
			env, _ := testEnv(dir, output.ModeHuman)
			if err := c.Run(context.Background(), env, []string{"prod"}); err == nil {
				t.Fatal("it says that it worked")
			}
			after, err := dir.LoadInstanceMTLS("prod")
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(after.ClientCertPEM, before.ClientCertPEM) || !bytes.Equal(after.ClientKeyPEM, before.ClientKeyPEM) || !bytes.Equal(after.ServerCertPEM, before.ServerCertPEM) {
				t.Error("the files on this machine changed")
			}
		})
	}
}

// A redeploy that is done in the cluster and cannot save its certificates is an
// error, and says what still works. The record names the image that runs.
func TestARedeployThatCannotSaveSaysSo(t *testing.T) {
	dir := config.Dir(t.TempDir())
	connectedInstance(t, dir, "prod")
	files := filepath.Join(string(dir), "instances", "prod", "fatline")
	fc := &fakeCluster{}
	c := testRedeploy(&fakeProvider{}, &fakeBuilder{})
	c.assumeYes = true
	c.newCluster = func(clusterRef) (clusterApplier, error) {
		if err := os.Chmod(files, 0o500); err != nil {
			t.Fatal(err)
		}
		return fc, nil
	}
	t.Cleanup(func() { _ = os.Chmod(files, 0o700) })
	env, out := testEnv(dir, output.ModeHuman)
	err := c.Run(context.Background(), env, []string{"prod"})
	if err == nil {
		t.Skip("this user may write into a folder without the right to it")
	}
	if want := `FatLine runs on "prod" with its new certificate, but the new ones could not be saved on this machine`; !strings.Contains(err.Error(), want) ||
		!strings.Contains(err.Error(), "run 'farcast redeploy prod' again") {
		t.Errorf("err = %v", err)
	}
	if strings.Contains(err.Error(), string(dir)) || strings.Contains(out.String(), "✓") {
		t.Errorf("it names a folder of this machine, or says that it worked: %v\n%s", err, out)
	}
	meta, err := dir.LoadInstanceMetadata("prod")
	if err != nil || deployedImage(meta) == "" || !strings.Contains(string(fc.applied[0]), deployedImage(meta)) {
		t.Errorf("the record does not name the image that runs: %v", err)
	}
}

// endingAuthority is a CA of an instance that ends at that moment.
func endingAuthority(t *testing.T, end time.Time) (certPEM, keyPEM []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: end.AddDate(-2, 0, 0), NotAfter: end, IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw})
}

// Without the CA's key, or with one that is damaged, nothing is made, and
// nothing leaves this machine. An empty file is how farcast stores a machine
// that has no such key, so that is known before anything is opened.
func TestRedeployWithoutTheAuthoritysKey(t *testing.T) {
	for _, c := range []struct {
		flag, key, says string
		opened          int
	}{
		{"--plan", "", `this machine holds no CA key for "prod"`, 0},
		{"--yes", "", `this machine holds no CA key for "prod"`, 0},
		{"--yes", "damaged", `renew the tunnel's certificates of "prod"`, 1},
	} {
		dir := config.Dir(t.TempDir())
		meta := connectedInstance(t, dir, "prod")
		recordRegistry(meta, derivedRegistry(registrySpec(meta)))
		if err := dir.SaveInstanceMetadata("prod", meta); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(string(dir), "instances", "prod", "fatline", "ca.key"), []byte(c.key), 0o600); err != nil {
			t.Fatal(err)
		}
		fc, fp, fb, opened := &fakeCluster{}, &fakeProvider{}, &fakeBuilder{}, 0
		cmd := withFlags(t, testRedeploy(fp, fb), c.flag)
		cmd.newCluster = func(clusterRef) (clusterApplier, error) { opened++; return fc, nil }
		env, _ := testEnv(dir, output.ModeHuman)
		if err := cmd.Run(context.Background(), env, []string{"prod"}); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s with the key %q: err = %v", c.flag, c.key, err)
		}
		if n := len(fp.ensured) + len(fb.embedded) + len(fb.built) + len(fc.applied); n != 0 || opened != c.opened {
			t.Errorf("%s with the key %q: %d things were made, and the writer was opened %d times", c.flag, c.key, n, opened)
		}
	}
}

// The CA's key is read after the answer yes, and not before it.
func TestRedeployReadsTheAuthoritysKeyAfterTheAnswer(t *testing.T) {
	setInteractive(t, true)
	dir := config.Dir(t.TempDir())
	connectedInstance(t, dir, "prod")
	for _, answer := range []string{"n\n", "y\n"} {
		var read []string
		stop := config.ObserveReads(func(p string) { read = append(read, filepath.Base(p)) })
		c := testRedeploy(&fakeProvider{}, &fakeBuilder{})
		c.newCluster = func(clusterRef) (clusterApplier, error) { return &fakeCluster{}, nil }
		env, _ := testEnv(dir, output.ModeHuman)
		env.In = strings.NewReader(strings.Repeat(answer, 4))
		err := c.Run(context.Background(), env, []string{"prod"})
		stop()
		if yes := answer == "y\n"; slices.Contains(read, "ca.key") != yes || yes != (err == nil) {
			t.Errorf("after %q: err = %v, and it read %v", answer, err, read)
		}
	}
}

// A certificate beside another one's key: the machine stopped while it saved. A
// redeploy repairs it, so whoever needs the tunnel says that.
func TestACertificateBesideAnotherOnesKey(t *testing.T) {
	dir := config.Dir(t.TempDir())
	connectedInstance(t, dir, "prod")
	m, err := dir.LoadInstanceMTLS("prod")
	if err != nil {
		t.Fatal(err)
	}
	other, err := identity.Renew(m.CACertPEM, m.CAKeyPEM, "prod")
	if err != nil {
		t.Fatal(err)
	}
	m.ClientCertPEM = other.ClientCertPEM
	if err := dir.SaveInstanceMTLS("prod", m); err != nil {
		t.Fatal(err)
	}
	if err := storageIdentity(dir, "prod"); err == nil || !strings.Contains(err.Error(), "do not belong together") || !strings.Contains(err.Error(), "run 'farcast redeploy prod'") {
		t.Errorf("err = %v", err)
	}
	c := testRedeploy(&fakeProvider{}, &fakeBuilder{})
	c.assumeYes = true
	c.newCluster = func(clusterRef) (clusterApplier, error) { return &fakeCluster{}, nil }
	env, _ := testEnv(dir, output.ModeHuman)
	if err := c.Run(context.Background(), env, []string{"prod"}); err != nil {
		t.Fatal(err)
	}
	if err := storageIdentity(dir, "prod"); err != nil {
		t.Errorf("after the redeploy: %v", err)
	}
}

// In the last 90 days of the instance's own authority a redeploy refuses. So
// nothing advises one: the warning and the refused dial name the only cure.
func TestTheTunnelsEndUnderAnAuthorityThatEnds(t *testing.T) {
	dir := config.Dir(t.TempDir())
	connectedInstance(t, dir, "prod")
	m, err := dir.LoadInstanceMTLS("prod")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	authority, leaf := now.AddDate(0, 0, 12), now.AddDate(0, 0, 10)
	m.CACertPEM, m.CAKeyPEM = endingAuthority(t, authority)
	m.ClientCertPEM, m.ClientKeyPEM = leafUntil(t, m.CACertPEM, m.CAKeyPEM, leaf)
	m.ServerCertPEM, m.ServerKeyPEM = leafUntil(t, m.CACertPEM, m.CAKeyPEM, leaf)
	if err := dir.SaveInstanceMTLS("prod", m); err != nil {
		t.Fatal(err)
	}
	cure := "no new ones can be made, because the instance's own certificate authority ends on " + authority.UTC().Format(time.DateOnly) + ": 'farcast release prod', then 'farcast install'"
	day := leaf.UTC().Format(time.DateOnly)
	for _, c := range []struct {
		at   time.Time
		want string
	}{
		{now, "the certificates of \"prod\"'s private tunnel end in 10 days (" + day + "); " + cure},
		{now.AddDate(0, 0, 11), "the certificates of \"prod\"'s private tunnel ended on " + day + ", and nothing goes through it any more; " + cure},
	} {
		if w := routerWarnings(dir, c.at); len(w) != 1 || w[0].text() != c.want {
			t.Errorf("it warns %+v, not %q", w, c.want)
		}
	}
	prev := tunnelNow
	t.Cleanup(func() { tunnelNow = prev })
	tunnelNow = func() time.Time { return now.AddDate(0, 0, 11) }
	expired := &tls.CertificateVerificationError{Err: x509.CertificateInvalidError{Reason: x509.Expired}}
	for what, err := range map[string]error{"a dial": storageIdentity(dir, "prod"), "a dial that FatLine's end stops": tunnelRefusal(m.CACertPEM, "prod", expired)} {
		if err == nil || !strings.HasSuffix(err.Error(), "; "+cure) || strings.Contains(err.Error(), "redeploy") {
			t.Errorf("%s: %v", what, err)
		}
	}
}

// An authority that ends before a new certificate would is refused before
// anything is read, asked or opened, under --plan too.
func TestRedeployRefusesAnAuthorityThatEndsTooSoon(t *testing.T) {
	for _, flag := range []string{"--yes", "--plan"} {
		dir := config.Dir(t.TempDir())
		connectedInstance(t, dir, "prod")
		held, err := dir.LoadInstanceMTLS("prod")
		if err != nil {
			t.Fatal(err)
		}
		end := time.Now().AddDate(0, 0, 60)
		held.CACertPEM, held.CAKeyPEM = endingAuthority(t, end)
		if err := dir.SaveInstanceMTLS("prod", held); err != nil {
			t.Fatal(err)
		}
		fc, fp := &fakeCluster{}, &fakeProvider{}
		c := withFlags(t, testRedeploy(fp, &fakeBuilder{}), flag)
		c.now = time.Now // the rig's clock stands still, on an earlier day
		c.newCluster = func(clusterRef) (clusterApplier, error) {
			t.Errorf("%s: it opened the cluster", flag)
			return fc, nil
		}
		env, out := testEnv(dir, output.ModeHuman)
		err = c.Run(context.Background(), env, []string{"prod"})
		if err == nil || !strings.Contains(err.Error(), "ends on "+end.UTC().Format(time.DateOnly)) || !strings.Contains(err.Error(), "farcast release prod") {
			t.Errorf("%s: err = %v", flag, err)
		}
		if len(fc.applied)+len(fp.ensured) != 0 || out.Len() != 0 {
			t.Errorf("%s: applied %d, ensured %d, said %q", flag, len(fc.applied), len(fp.ensured), out)
		}
	}
}

// Three weeks before the first of the two ends, every command says so, and names
// the command that helps. It goes by whichever certificate ends first.
func TestTheWarningAboutTheTunnel(t *testing.T) {
	dir := config.Dir(t.TempDir())
	meta := connectedInstance(t, dir, "prod")
	mtls, err := dir.LoadInstanceMTLS("prod")
	if err != nil {
		t.Fatal(err)
	}
	end, err := identity.EndOf(mtls.ClientCertPEM)
	if err != nil {
		t.Fatal(err)
	}
	day := end.UTC().Format(time.DateOnly)
	said := func(now time.Time) (lines []string) {
		for _, w := range routerWarnings(dir, now) {
			if w.code == warnTunnelExpired || w.code == warnTunnelExpiring {
				lines = append(lines, w.code+": "+w.text())
			}
		}
		return lines
	}
	expect := func(when string, now time.Time, want string) {
		t.Helper()
		if got := strings.Join(said(now), "\n"); got != want {
			t.Errorf("%s: it says %q, not %q", when, got, want)
		}
	}
	expect("22 days before", end.Add(-22*24*time.Hour), "")
	expect("20 and a half days before", end.Add(-20*24*time.Hour-12*time.Hour),
		fmt.Sprintf("tunnel_expiring: the certificates of \"prod\"'s private tunnel end in 21 days (%s); 'farcast redeploy prod' makes them new", day))
	expect("the day after", end.Add(24*time.Hour),
		fmt.Sprintf("tunnel_expired: the certificates of \"prod\"'s private tunnel ended on %s, and nothing goes through it any more; 'farcast redeploy prod' makes them new", day))

	// FatLine's own ends first.
	early := end.AddDate(0, 0, -30)
	caCert, caKey := endingAuthority(t, end.AddDate(1, 0, 0))
	old := mtls
	old.CACertPEM, old.CAKeyPEM = caCert, caKey
	old.ServerCertPEM, _ = leafUntil(t, caCert, caKey, early)
	if err := dir.SaveInstanceMTLS("prod", old); err != nil {
		t.Fatal(err)
	}
	expect("the server's ends first", early.Add(time.Hour),
		fmt.Sprintf("tunnel_expired: the certificates of \"prod\"'s private tunnel ended on %s, and nothing goes through it any more; 'farcast redeploy prod' makes them new", early.UTC().Format(time.DateOnly)))

	// Nothing to renew, or nothing to read: the command that needs it speaks.
	late := end.AddDate(1, 0, 0)
	meta.Status = config.InstanceDeleting
	if err := dir.SaveInstanceMetadata("prod", meta); err != nil {
		t.Fatal(err)
	}
	expect("an instance that is being released", late, "")
	meta.Status, meta.FatLineDeployed = config.InstanceRunning, false
	if err := dir.SaveInstanceMetadata("prod", meta); err != nil {
		t.Fatal(err)
	}
	expect("no FatLine", late, "")
	meta.FatLineDeployed = true
	if err := dir.SaveInstanceMetadata("prod", meta); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(string(dir), "instances", "prod", "fatline", "server.crt")); err != nil {
		t.Fatal(err)
	}
	expect("a file is missing", late, "")
}

// leafUntil is a certificate from that authority that ends at that moment.
func leafUntil(t *testing.T, caCertPEM, caKeyPEM []byte, end time.Time) (certPEM, keyPEM []byte) {
	t.Helper()
	ca, err := tls.X509KeyPair(caCertPEM, caKeyPEM)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.CreateCertificate(rand.Reader, &x509.Certificate{SerialNumber: big.NewInt(2), NotBefore: end.AddDate(0, 0, -90), NotAfter: end, DNSNames: []string{"prod.fatline.farcast"}}, ca.Leaf, &key.PublicKey, ca.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw})
}

// endedFatLine is the address of a server with a certificate of that authority's
// that ended an hour ago.
func endedFatLine(t *testing.T, m config.MTLSMaterial) string {
	t.Helper()
	pair, err := tls.X509KeyPair(leafUntil(t, m.CACertPEM, m.CAKeyPEM, time.Now().Add(-time.Hour)))
	if err != nil {
		t.Fatal(err)
	}
	l, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{pair}, NextProtos: []string{"h2"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() { _ = c.(*tls.Conn).Handshake(); _ = c.Close() }()
		}
	}()
	return l.Addr().String()
}

// A keeper device has no command that repairs it: its message names the
// operator's machine, and a person must act.
func TestAKeeperAtAFatLineWhoseCertificateHasEnded(t *testing.T) {
	env, dir, store, cfg := installedKeeper(t)
	mtls, err := dir.LoadInstanceMTLS("prod")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Carrier = endedFatLine(t, mtls)
	_, err = keeperCheck(context.Background(), env, store, cfg)
	if exitCodeOf(err) != exitCannotKeep || !strings.Contains(fmt.Sprint(err), "FatLine's certificate on \"prod\" has ended") ||
		!strings.Contains(err.Error(), "on the operator's machine, 'farcast redeploy prod' makes a new one") {
		t.Errorf("exit %d: %v", exitCodeOf(err), err)
	}
}

// A FatLine that is really there and whose certificate has ended: each command
// that opens the tunnel names the cure, and a command that reads the whole
// instance says it in the parts that come through the tunnel.
func TestAFatLineWhoseCertificateHasEnded(t *testing.T) {
	dir := config.Dir(t.TempDir())
	meta := connectedInstance(t, dir, "prod")
	mtls, err := dir.LoadInstanceMTLS("prod")
	if err != nil {
		t.Fatal(err)
	}
	meta.Carrier.Endpoint = endedFatLine(t, mtls)
	if err := dir.SaveInstanceMetadata("prod", meta); err != nil {
		t.Fatal(err)
	}
	env, _ := testEnv(dir, output.ModeHuman)
	named := func(what, kind, message string) {
		t.Helper()
		if kind != kindCredentialExpired || !strings.Contains(message, "a certificate of the private tunnel of \"prod\" has ended, or one of the two clocks is wrong") ||
			!strings.Contains(message, "run 'farcast redeploy prod'") {
			t.Errorf("%s: %s: %s", what, kind, message)
		}
	}

	c := testConnect(&fakeProvider{}, &fakeBuilder{})
	c.dial = func(ctx context.Context, endpoint string, id tunnel.ClientIdentity) (tunnelConn, error) {
		return tunnel.Connect(ctx, endpoint, id)
	}
	err = c.Run(context.Background(), env, []string{"prod"})
	named("connect", tunnelKind(err), fmt.Sprint(err))

	_, _, err = instanceTunnel(context.Background(), env, "prod")
	named("usage and storage", tunnelKind(err), fmt.Sprint(err))

	w := newWorldCommand()
	w.timeouts.connect = 10 * time.Second
	w.connect = func(ctx context.Context, endpoint string, id tunnel.ClientIdentity) (worldTunnel, error) {
		return tunnel.Connect(ctx, endpoint, id)
	}
	network, _ := w.throughTunnel(context.Background(), env, "prod", meta)
	if network.Problem == nil {
		t.Fatal("world read something through that tunnel")
	}
	named("world", network.Problem.Kind, network.Problem.Message)

	// And its own certificate, after that has ended.
	prev := tunnelNow
	t.Cleanup(func() { tunnelNow = prev })
	tunnelNow = func() time.Time { return time.Now().AddDate(0, 0, 91) }
	network, _ = w.throughTunnel(context.Background(), env, "prod", meta)
	if p := network.Problem; p == nil || p.Kind != kindCredentialExpired || !strings.HasPrefix(p.Message, "this machine's certificate for the private tunnel of \"prod\" ended on ") {
		t.Errorf("world says %+v", p)
	}
}

// After the end, a command that needs the tunnel says what is wrong and names
// the cure, and does not dial.
func TestATunnelAfterItsEnd(t *testing.T) {
	dir := config.Dir(t.TempDir())
	connectedInstance(t, dir, "prod")
	prev := tunnelNow
	t.Cleanup(func() { tunnelNow = prev })
	tunnelNow = func() time.Time { return time.Now().AddDate(0, 0, 91) }

	c := testConnect(&fakeProvider{}, &fakeBuilder{})
	c.dial = func(context.Context, string, tunnel.ClientIdentity) (tunnelConn, error) {
		t.Error("connect dialled with a certificate that has ended")
		return nil, errors.New("test")
	}
	env, _ := testEnv(dir, output.ModeHuman)
	err := c.Run(context.Background(), env, []string{"prod"})
	for what, err := range map[string]error{"connect": err, "usage and storage": func() error { _, _, err := instanceTunnel(context.Background(), env, "prod"); return err }()} {
		if err == nil || !strings.Contains(err.Error(), "run 'farcast redeploy prod', which does not use the tunnel") || tunnelKind(err) != kindCredentialExpired {
			t.Errorf("%s: err = %v, of the kind %s", what, err, tunnelKind(err))
		}
	}
}

// The other side's end reads the same: FatLine's certificate, which this machine
// refuses, and this machine's, which FatLine refuses.
func TestATunnelThatRefusesForAnEnd(t *testing.T) {
	expired := &tls.CertificateVerificationError{Err: x509.CertificateInvalidError{Reason: x509.Expired}}
	refused := &net.OpError{Op: "remote error", Err: errors.New("tls: expired certificate")}
	for _, err := range []error{expired, refused, &url.Error{Op: "Get", URL: "https://192.0.2.10", Err: expired}} {
		got := tunnelRefusal(nil, "prod", err)
		if !strings.Contains(got.Error(), "run 'farcast redeploy prod'") || tunnelKind(got) != kindCredentialExpired || !errors.Is(got, err) {
			t.Errorf("%v reads %v", err, got)
		}
	}
	for _, err := range []error{
		errors.New("expired"), // the word alone says nothing about a certificate
		&tls.CertificateVerificationError{Err: x509.CertificateInvalidError{Reason: x509.NameMismatch}},
		&net.OpError{Op: "remote error", Err: errors.New("tls: bad certificate")},
		context.DeadlineExceeded,
	} {
		if got := tunnelRefusal(nil, "prod", err); !errors.Is(err, got) {
			t.Errorf("%v became %v", err, got)
		}
	}
}
