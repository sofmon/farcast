package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	fldeploy "github.com/sofmon/farcast/fatline/deploy"
	"github.com/sofmon/farcast/fatline/identity"
	"github.com/sofmon/farcast/fatline/policy"
	"github.com/sofmon/farcast/fatline/tunnel"
	"github.com/sofmon/farcast/manifest/parser"
	"github.com/sofmon/farcast/shrike"
	tcdeploy "github.com/sofmon/farcast/technocore/deploy"
	"github.com/sofmon/farcast/technocore/kernel"
)

// ADR 0024 M3b.7, R5 on the certificate route, for the read commands: world,
// ps, costs, usage and logs read the cluster as the federated reader, and
// only as it, on a record whose reader and writer are both on the
// certificate route. This machine's identity store holds both roles' keys,
// and the federation fake knows both roles' providers and accounts, so a
// read that opened the writer's keys, or exchanged at the writer's audience,
// would succeed at the fake and show in its log; identity/writer/ is mode
// 000, so a read that touched the writer's keys at all would fail; and the
// installer's credentials.yaml sits beside them, registered with the cluster
// as "writer", so a read that opened it would show in the config package's
// read log, and one that read with it in the cluster's.
//
// No failure message here quotes the reader's or writer's email, a role ID,
// the project number, a path or a body: on this route an API server's
// refusal names the account, so a command's error is shown by its kind, or
// by what it ended with.
//
// The remedies a 403 the reader met names (ADR 0024 M3b.7, S2-2 and Q2)
// are held here too, for ps (readerRefused) and for world's mark on a
// namespace the kernel does not meter (namespaceRefused): each names the
// command that opens the writer as a step to run only where this machine
// opens it, on the Google-made-key route.

// r5Fixture is a certificate-route instance as these tests use it: the
// cluster fake, the federation fake, the config directory, the record as
// loaded, what setTestRoutes enrolled, and the identity seam's log.
type r5Fixture struct {
	s    *kubetest.Server
	fed  *kubetest.Federation
	dir  config.Dir
	meta *config.InstanceMetadata
	cert *certificateFixture
	log  *identityLog
}

// r5CertificateInstance is certificateReaderInstance with both roles on the
// certificate route and the reader granted: the reader's RBAC rendered for
// farcast-system and metered, the cluster fake started with opts.
func r5CertificateInstance(t *testing.T, name string, metered []string, opts ...kubetest.Option) r5Fixture {
	t.Helper()
	fx := r5Instance(t, name, config.RouteCertificate, metered, opts...)
	if fx.cert.Writer.LeafDER() == nil || fx.cert.WriterEmail == "" || fx.cert.WriterAudience == "" {
		t.Fatal("the fixture enrolled no writer on the certificate route")
	}
	return fx
}

// r5Instance is certificateReaderInstance with the reader on the
// certificate route, granted, and the writer on writer's route: the
// reader's RBAC rendered for farcast-system and metered, the cluster fake
// started with opts. Only on the certificate route is a writer enrolled.
func r5Instance(t *testing.T, name string, writer config.Route, metered []string, opts ...kubetest.Option) r5Fixture {
	t.Helper()
	s, fed, dir, meta, cert, log := certificateReaderInstance(t, name, writer, true, metered, opts...)
	return r5Fixture{s: s, fed: fed, dir: dir, meta: meta, cert: cert, log: log}
}

// r5LockWriterKeys makes this machine's identity/writer/ mode 000 for the
// rest of the test, and skips a test run as an account that can still read
// it, which would prove nothing.
func r5LockWriterKeys(t *testing.T, cert *certificateFixture) {
	t.Helper()
	writer := filepath.Join(cert.Dir, "writer")
	if err := os.Chmod(writer, 0o000); err != nil {
		t.Fatal("identity/writer/ could not be made mode 000")
	}
	t.Cleanup(func() { _ = os.Chmod(writer, 0o700) })
	if _, err := os.ReadDir(writer); err == nil {
		t.Skip("running as a user who can read a mode-000 directory; the test would prove nothing")
	}
}

// r5Calls is what the identity seam logs for one open of the reader for
// purpose: the store's open, then the keys' open for a read.
func r5Calls(purpose rolePurpose) []identityCall {
	return []identityCall{{Op: "Open", Role: kube.Reader, Purpose: purpose}, {Op: "OpenForRead", Role: kube.Reader, Purpose: purpose}}
}

// r5StateCalls is what the identity seam logs for the reader's state, told
// by a stat: the store's open, then the reader role's state.
func r5StateCalls() []identityCall {
	return []identityCall{{Op: "Open", Role: kube.Reader, Purpose: purposeState}, {Op: "RoleState", Role: kube.Reader, Purpose: purposeState}}
}

// r5InstancesStoreSaw fails t unless got is exactly what 'instances' asks
// the identity seam of one record with both roles on the certificate route
// (ADR 0024 M3b.12): the store's open and each role's RoleState, for a
// state. The writer's RoleState, a stat, is the one call of the writer's
// any read command makes, and only here.
func r5InstancesStoreSaw(t *testing.T, got []identityCall) {
	t.Helper()
	if want := certificateStateCalls(true); !slices.Equal(got, want) {
		t.Errorf("instances: the identity store saw %+v; want %+v", got, want)
	}
	for _, c := range got {
		if c.Role != kube.Reader && (c.Op != "RoleState" || c.Purpose != purposeState) {
			t.Errorf("instances: the identity store was asked %s for the %s", c.Op, c.Role)
		}
	}
}

// r5StoreSaw fails t unless got is exactly want: what the identity seam saw,
// each call's operation, role and purpose, none of which is secret.
func r5StoreSaw(t *testing.T, what string, got, want []identityCall) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s: the identity store saw %+v; want %+v", what, got, want)
	}
	for _, c := range got {
		if c.Role != kube.Reader {
			t.Errorf("%s: the identity store was opened for the %s", what, c.Role)
		}
	}
}

// r5OnlyTheReader fails t unless reqs, what the cluster saw, are at least
// one request and every one of them the reader's. Who else sent one is named
// by kind, never by the account a token named: on this route that is an
// email.
func r5OnlyTheReader(t *testing.T, what string, reqs []kubetest.Request) {
	t.Helper()
	if len(reqs) == 0 {
		t.Errorf("%s sent nothing to the cluster", what)
	}
	for _, r := range reqs {
		if r.As == "reader" {
			continue
		}
		who := "an account other than the reader's"
		switch r.As {
		case "writer":
			who = "the installer's key"
		case "":
			who = "no token"
		}
		t.Errorf("%s: %s %s as %s; want only the reader", what, r.Method, r.Path, who)
	}
}

// r5NeverRead fails t if the config package read the instance's
// credentials.yaml or reader.key, neither of which a certificate-route
// reader opens.
func r5NeverRead(t *testing.T, what string, reads []string, dir config.Dir, name string) {
	t.Helper()
	for _, file := range []string{"credentials.yaml", "reader.key"} {
		if slices.Contains(reads, filepath.Join(dir.InstancePath(name), file)) {
			t.Errorf("%s read %s, which a reader on the certificate route never opens", what, file)
		}
	}
}

// r5FederatedReaderOnly fails t unless the federation fake's requests reqs
// and the tokens it issued, tokens, are the reader's exchanges and
// impersonations alone, exchanges and impersonations of each: every
// exchange presented the reader's leaf at the reader's audience, never the
// writer's leaf or audience; every impersonation named the reader's
// account, carried the reader's federated token, and named the writer's
// account nowhere; every request that reached the IAM API (world's identity
// section, ADR 0024 M3b.12, which impersonates the reader once more for its
// own token) carried the reader's service-account token alone; every
// service-account token issued was the reader's, minted from the reader's
// role, one per impersonation; and no handshake the fake saw presented the
// writer's leaf.
func r5FederatedReaderOnly(t *testing.T, what string, fed *kubetest.Federation, cert *certificateFixture, reqs []kubetest.FederationRequest,
	tokens []kubetest.ServiceAccountToken, exchanges, impersonations int) {
	t.Helper()
	readerLeaf, writerLeaf := cert.Reader.LeafDER(), cert.Writer.LeafDER()
	readerRole, writerRole := cert.Reader.ID().Hex(), cert.Writer.ID().Hex()
	var exchanged, impersonated int
	for _, r := range reqs {
		switch r.Server {
		case "sts":
			exchanged++
			for _, c := range r.PeerCertificates {
				if bytes.Equal(c, writerLeaf) {
					t.Errorf("%s: an exchange at STS presented the writer's leaf", what)
				}
			}
			if len(r.PeerCertificates) != 1 || !bytes.Equal(r.PeerCertificates[0], readerLeaf) {
				t.Errorf("%s: an exchange at STS presented %d certificates, not the reader's leaf alone", what, len(r.PeerCertificates))
			}
			switch aud := r.Form.Get("audience"); aud {
			case cert.WriterAudience:
				t.Errorf("%s: an exchange at STS asked for the writer's audience", what)
			case cert.ReaderAudience:
			default:
				t.Errorf("%s: an exchange at STS asked for an audience that is not the reader's", what)
			}
		case "iam":
			impersonated++
			path, err := url.PathUnescape(r.Path)
			if err != nil {
				t.Errorf("%s: an impersonation's path does not unescape", what)
			}
			if strings.Contains(path, cert.WriterEmail) || bytes.Contains(r.Body, []byte(cert.WriterEmail)) {
				t.Errorf("%s: an impersonation at IAM Credentials named the writer's account", what)
			}
			if !strings.Contains(path, "/serviceAccounts/"+cert.ReaderEmail+":generateAccessToken") {
				t.Errorf("%s: an impersonation at IAM Credentials named an account other than the reader's", what)
			}
			switch r.As {
			case writerRole:
				t.Errorf("%s: an impersonation carried the writer's federated token", what)
			case readerRole:
			default:
				t.Errorf("%s: an impersonation carried no live federated token of the reader's", what)
			}
		case "iamapi":
			if r.As != cert.ReaderEmail {
				t.Errorf("%s: a request reached IAM's API without the reader's service-account token", what)
			}
		default:
			t.Errorf("%s: a request reached the federation's %s server", what, r.Server)
		}
	}
	if exchanged != exchanges || impersonated != impersonations {
		t.Errorf("%s: %d exchanges and %d impersonations; want %d and %d", what, exchanged, impersonated, exchanges, impersonations)
	}
	if len(tokens) != impersonations {
		t.Errorf("%s: %d service-account tokens issued; want %d", what, len(tokens), impersonations)
	}
	for _, tok := range tokens {
		if tok.Email == cert.WriterEmail || tok.RoleID == writerRole {
			t.Errorf("%s: a service-account token was issued for the writer", what)
		}
		if tok.Email != cert.ReaderEmail || tok.RoleID != readerRole {
			t.Errorf("%s: a service-account token was issued for an account or role other than the reader's", what)
		}
	}
	for _, h := range fed.Handshakes() {
		for _, c := range h.PeerCertificates {
			if bytes.Equal(c, writerLeaf) {
				t.Errorf("%s: a handshake at the federation's %s server presented the writer's leaf", what, h.Server)
			}
		}
	}
}

// r5PlantShellCredentials plants, for the rest of the test, every credential
// the shell around farcast could hold, as TestWorldPresentsOnlyTheReaderToken
// does: a gcloud access token in the environment, Application Default
// Credentials naming the installer's key (s's "writer"), a proxy, and the
// GKE auth plugin's token cache under a new home and under the instance's
// directory. It returns the planted token.
func r5PlantShellCredentials(t *testing.T, s *kubetest.Server, instanceDir string) string {
	t.Helper()
	const planted = "ya29.planted-token-from-the-shell"
	t.Setenv("CLOUDSDK_AUTH_ACCESS_TOKEN", planted)
	writer := s.Credential("writer")
	key, err := json.Marshal(map[string]string{
		"type": "service_account", "client_email": writer.Email,
		"private_key_id": writer.PrivateKeyID, "private_key": string(writer.PrivateKeyPEM),
	})
	if err != nil {
		t.Fatal("the installer's key did not encode")
	}
	adc := filepath.Join(t.TempDir(), "application_default_credentials.json")
	if err := os.WriteFile(adc, key, 0o600); err != nil {
		t.Fatal("the planted Application Default Credentials could not be written")
	}
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", adc)
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:9")
	home := t.TempDir()
	t.Setenv("HOME", home)
	cache := `{"current_context":"atlas","access_token":"` + planted + `","token_expiry":"2099-01-01T00:00:00Z"}`
	if err := os.MkdirAll(filepath.Join(home, ".kube"), 0o700); err != nil {
		t.Fatal("the planted home could not be made")
	}
	for _, p := range []string{filepath.Join(home, ".kube", "gke_gcloud_auth_plugin_cache"), filepath.Join(instanceDir, "gke_gcloud_auth_plugin_cache")} {
		if err := os.WriteFile(p, []byte(cache), 0o600); err != nil {
			t.Fatal("a planted token cache could not be written")
		}
	}
	return planted
}

// r5NothingPlanted fails t if any request the cluster or the federation saw
// carried the planted token.
func r5NothingPlanted(t *testing.T, what string, s *kubetest.Server, fed *kubetest.Federation, planted string) {
	t.Helper()
	for _, r := range s.Requests() {
		if strings.Contains(string(r.Body), planted) || strings.Contains(r.RawQuery, planted) {
			t.Errorf("%s: %s %s carried the planted token", what, r.Method, r.Path)
		}
	}
	for _, r := range fed.Requests() {
		if bytes.Contains(r.Body, []byte(planted)) || strings.Contains(r.Form.Encode(), url.QueryEscape(planted)) || strings.Contains(r.RawQuery, planted) {
			t.Errorf("%s: a request to the federation's %s server carried the planted token", what, r.Server)
		}
	}
}

// r5WorldFixture is newWorldReaderFixture on the certificate route: the
// same connected instance, kernel, keyholder, deployment, cluster contents
// and tunnel, its reader and writer on the certificate route
// (r5CertificateInstance), the reader's RBAC rendered for farcast-system and
// shop, which the kernel meters.
func r5WorldFixture(t *testing.T) (*worldReaderFixture, r5Fixture) {
	t.Helper()
	return r5WorldFixtureOn(t, r5CertificateInstance(t, "atlas", []string{"shop"}))
}

// r5WorldFixtureOn is r5WorldFixture on fx, an instance "atlas" whose
// reader's RBAC is rendered for farcast-system and shop.
func r5WorldFixtureOn(t *testing.T, fx r5Fixture) (*worldReaderFixture, r5Fixture) {
	t.Helper()
	s, dir, meta := fx.s, fx.dir, fx.meta
	mat, err := identity.Mint("atlas")
	if err != nil {
		t.Fatal("the instance's mTLS material could not be minted")
	}
	if err := dir.SaveInstanceMTLS("atlas", toConfigMTLS(mat)); err != nil {
		t.Fatal("the instance's mTLS material could not be saved")
	}
	meta.FatLineDeployed = true
	meta.Carrier = &config.Carrier{Type: "nlb", Endpoint: "192.0.2.10:8443", ServerName: identity.ServerName("atlas")}
	meta.Kernel = &config.Kernel{Deployed: true, Applied: true, Namespaces: []string{tcdeploy.DefaultNamespace, "shop"}}
	meta.Keyholder = &config.Keyholder{Deployed: true, Replicas: 2}
	meta.Deployments = map[string]config.Deployment{"shop": {Repository: "https://github.com/example/shop", StorageWired: true}}
	if err := dir.SaveInstanceMetadata("atlas", meta); err != nil {
		t.Fatal("the record could not be saved")
	}

	managed := map[string]any{"app.kubernetes.io/managed-by": "farcast"}
	for _, ns := range []string{tcdeploy.DefaultNamespace, "shop"} {
		s.Put(map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": ns, "labels": managed}})
	}
	workload := func(kind, ns, name string, replicas int, images ...string) map[string]any {
		var containers []any
		for i, image := range images {
			containers = append(containers, map[string]any{"name": name + string(rune('a'+i)), "image": image})
		}
		return map[string]any{
			"apiVersion": "apps/v1", "kind": kind,
			"metadata": map[string]any{"name": name, "namespace": ns},
			"spec": map[string]any{
				"replicas": replicas,
				"selector": map[string]any{"matchLabels": map[string]any{"app": name}},
				"template": map[string]any{"spec": map[string]any{"containers": containers}},
			},
			"status": map[string]any{"readyReplicas": replicas},
		}
	}
	s.Put(workload("Deployment", tcdeploy.DefaultNamespace, "fatline", 2, vecFatLineImage, vecShrikeImage))
	s.Put(workload("Deployment", tcdeploy.DefaultNamespace, "technocore", 1, vecKernelImage))
	s.Put(workload("StatefulSet", tcdeploy.DefaultNamespace, "datasphered", 2, vecKeyholderImage))
	s.Put(workload("Deployment", "shop", "api", 1, vecRegistry+"/app/shop/api"+digestOf("6")))

	doc := policy.Document{Version: policy.Version, Apps: []policy.App{{Name: "api", Namespace: "shop",
		CredentialSHA256: credentialOf("a"), External: []parser.External{{Host: "api.example", Reason: "the api"}}}}}
	policyJSON, err := doc.Marshal()
	if err != nil {
		t.Fatal("the egress policy did not encode")
	}
	meterJSON, err := kernel.MarshalNamespaces([]string{tcdeploy.DefaultNamespace, "shop"})
	if err != nil {
		t.Fatal("the metered namespaces did not encode")
	}
	configMap := func(name, key, value string) map[string]any {
		return map[string]any{
			"apiVersion": "v1", "kind": "ConfigMap",
			"metadata": map[string]any{"name": name, "namespace": tcdeploy.DefaultNamespace},
			"data":     map[string]any{key: value},
		}
	}
	s.Put(configMap(kernel.DefaultCheckpointName, kernel.CheckpointKey(), vectorCheckpoint(t, nil)))
	s.Put(configMap(kernel.DefaultNamespacesName, kernel.NamespacesKey(), string(meterJSON)))
	s.Put(configMap(fldeploy.PolicyConfigMap, fldeploy.PolicyKey, string(policyJSON)))

	loaded, err := dir.LoadInstanceMetadata("atlas")
	if err != nil {
		t.Fatal("the record could not be loaded")
	}
	fx.meta = loaded

	monitor := shrikeServing(t, func(*shrike.Monitor) {})
	return &worldReaderFixture{s: s, dir: dir, cmd: &worldCommand{
		now:   func() time.Time { return vectorNow },
		stamp: func() buildStamp { return vectorStamp },
		connect: func(_ context.Context, _ string, id tunnel.ClientIdentity) (worldTunnel, error) {
			if len(id.Cert.Certificate) == 0 || id.CA == nil {
				return nil, errors.New("the dial was handed no identity")
			}
			return routedTunnel{monitor: monitor}, nil
		},
	}}, fx
}

// r5RunWorld runs w's world in JSON mode and returns its sections. A
// refusal is shown by its kind alone, and the document is not printed.
func r5RunWorld(t *testing.T, w *worldReaderFixture) worldSections {
	t.Helper()
	sections, _ := r5RunWorldGroups(t, w)
	return sections
}

// r5RunWorldGroups is r5RunWorld with the document's groups as well.
func r5RunWorldGroups(t *testing.T, w *worldReaderFixture) (worldSections, []worldGroup) {
	t.Helper()
	env, out, _ := testEnvBoth(w.dir, output.ModeJSON)
	if err := w.cmd.Run(t.Context(), env, []string{"atlas"}); err != nil {
		t.Fatalf("world refused (kind %s)", kindOf(classified(err)))
	}
	var doc struct {
		Sections worldSections `json:"sections"`
		Groups   []worldGroup  `json:"groups"`
	}
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatal("world printed no document")
	}
	return doc.Sections, doc.Groups
}

// Design §7.3 and A18-15 on the certificate route (ADR 0024 M3b.7, R5): the
// certificate-route case of TestWorldNeverOpensAWriterCredential. instances
// tells the reader's state and the roles held by stats alone (the store's
// open and each role's RoleState, for the state, ADR 0024 M3b.12), and
// world opens the reader's keys alone, once (the store's open and
// OpenForRead, for a read): the identity seam sees no writer but the
// writer's RoleState in instances, and never OpenForRead for instances. The federation fake, which would answer
// the writer's leaf at the writer's audience and bind the writer's account,
// saw the reader's exchange and impersonation alone, and issued no token for
// the writer; the cluster saw only the reader; identity/writer/ is mode 000
// throughout; and credentials.yaml, which would mint the installer's token,
// and reader.key, which this route has none of, were never read, while
// world's own tunnel material and the record were. world reads every
// section a reader reads, the identity section among them, which lists the
// pool's providers at IAM's API with the reader's token alone (ADR 0024
// M3b.12): one exchange, two impersonations.
func TestWorldNeverOpensAWriterCredentialOnTheCertificateRoute(t *testing.T) {
	w, fx := r5WorldFixture(t)
	fx.fed.GrantPoolViewer(fx.cert.ReaderEmail)
	r5LockWriterKeys(t, fx.cert)
	reads := observeConfigReads(t)

	out, code := runRouter(t, "--config", fx.dir.Path(), "-o", "json", "instances")
	if code != 0 {
		t.Fatalf("instances: exit %d", code)
	}
	var doc struct {
		Instances []struct {
			Name   string          `json:"name"`
			Reader string          `json:"reader"`
			Error  *sectionProblem `json:"error"`
		} `json:"instances"`
	}
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatal("instances printed no document")
	}
	if len(doc.Instances) != 1 || doc.Instances[0].Name != "atlas" || doc.Instances[0].Reader != readerGranted || doc.Instances[0].Error != nil {
		t.Errorf("instances listed %d instances; want atlas alone, its reader granted and no error", len(doc.Instances))
	}
	stated := fx.log.Calls()
	r5InstancesStoreSaw(t, stated)
	if len(fx.s.Requests())+len(fx.fed.Requests()) != 0 {
		t.Errorf("instances sent %d requests to the cluster and %d to the federation", len(fx.s.Requests()), len(fx.fed.Requests()))
	}

	sections := r5RunWorld(t, w)
	wantSections(t, sections, map[string]string{"network": "read", "seal": kindTunnelUnreachable, "apps": "read", "spend": "read", "policy": "read", "identity": "read"})
	r5OnlyTheReader(t, "world", fx.s.Requests())
	r5StoreSaw(t, "world", fx.log.Calls()[len(stated):], r5Calls(purposeRead))
	r5FederatedReaderOnly(t, "world", fx.fed, fx.cert, fx.fed.Requests(), fx.fed.ServiceAccountTokens(), 1, 2)

	got := reads()
	r5NeverRead(t, "instances or world", got, fx.dir, "atlas")
	for _, want := range []string{"ca.crt", "client.crt", "client.key", "metadata.yaml"} {
		if !slices.ContainsFunc(got, func(p string) bool { return filepath.Base(p) == want }) {
			t.Errorf("%s was never read, so world did not read as it must", want)
		}
	}
}

// Design §7.3, §10.2 and A18-15 on the certificate route (ADR 0024 M3b.7,
// R5): the certificate-route case of TestReadCommandsPresentOnlyTheReaderToken
// and of TestWorldPresentsOnlyTheReaderToken. Each of ps, costs, usage, logs
// and world, its seams left nil, reads the cluster as the federated reader:
// with every credential the shell could hold planted, and identity/writer/
// mode 000, it returns what was seeded; the identity seam saw the reader's
// open and OpenForRead, for a read, once; the federation saw one exchange of
// the reader's leaf at the reader's audience and one impersonation of the
// reader's account, and issued only the reader's token; every request the
// cluster saw was the reader's; nothing carried the planted token; and
// neither credentials.yaml nor reader.key was read.
func TestReadCommandsPresentOnlyTheReaderTokenOnTheCertificateRoute(t *testing.T) {
	for _, rc := range readCommands() {
		t.Run(rc.name, func(t *testing.T) {
			fx := r5CertificateInstance(t, readName, []string{readNamespace})
			seedReadCommands(t, fx.s, fx.dir, fx.meta)
			planted := r5PlantShellCredentials(t, fx.s, fx.dir.InstancePath(readName))
			r5LockWriterKeys(t, fx.cert)
			reads := observeConfigReads(t)

			out, _, err := runRead(t, fx.dir, rc)
			if err != nil {
				t.Fatalf("%s refused (kind %s)", rc.name, kindOf(classified(err)))
			}
			rc.seeded(t, out)
			r5NeverRead(t, rc.name, reads(), fx.dir, readName)
			r5StoreSaw(t, rc.name, fx.log.Calls(), r5Calls(purposeRead))
			r5OnlyTheReader(t, rc.name, fx.s.Requests())
			r5FederatedReaderOnly(t, rc.name, fx.fed, fx.cert, fx.fed.Requests(), fx.fed.ServiceAccountTokens(), 1, 1)
			r5NothingPlanted(t, rc.name, fx.s, fx.fed, planted)
		})
	}
	t.Run("world", func(t *testing.T) {
		w, fx := r5WorldFixture(t)
		fx.fed.GrantPoolViewer(fx.cert.ReaderEmail)
		planted := r5PlantShellCredentials(t, fx.s, fx.dir.InstancePath("atlas"))
		r5LockWriterKeys(t, fx.cert)
		reads := observeConfigReads(t)

		sections := r5RunWorld(t, w)
		wantSections(t, sections, map[string]string{"spend": "read", "apps": "read", "policy": "read", "network": "read", "identity": "read"})
		r5NeverRead(t, "world", reads(), fx.dir, "atlas")
		r5StoreSaw(t, "world", fx.log.Calls(), r5Calls(purposeRead))
		r5OnlyTheReader(t, "world", fx.s.Requests())
		r5FederatedReaderOnly(t, "world", fx.fed, fx.cert, fx.fed.Requests(), fx.fed.ServiceAccountTokens(), 1, 2)
		r5NothingPlanted(t, "world", fx.s, fx.fed, planted)
	})
}

// writerRemedyRow is a writer's route a record whose reader is on the
// certificate route can name, with what a remedy that opens the writer says
// for "atlas" in place of naming the command to run: the command itself
// where this machine opens the writer (the Google-made-key route, and from
// ADR 0024 M3b.8 the certificate route), and otherwise when the writer
// opens, or that this machine's record names none and 'device add' adds it
// (ADR 0024 M3b.7, Q2: writerStep).
type writerRemedyRow struct {
	writer config.Route
	// step is writerStep's clause for the route, "" where the writer opens
	// here.
	step string
}

// opens reports whether this machine opens the row's writer
// (writerOpensHere): where its step is "".
func (r writerRemedyRow) opens() bool { return r.step == "" }

// readerRemedyRows are every writer's route as writerRemedyRow has it.
var readerRemedyRows = []writerRemedyRow{
	{config.RouteGoogleMadeKey, ""},
	{config.RouteCertificate, ""},
	{config.RouteUploadedKey, " from M3b.17, when the writer on the uploaded-key route opens"},
	{config.RoutePublicKey, " from M3b.18, when the writer on the public-key route opens"},
	{config.RouteNone, "; it opens the instance's writer, and this machine's record names none; 'farcast device add atlas --role writer' adds it, from M3b.16"},
}

// remedyRowsOn is readerRemedyRows for routes alone, in readerRemedyRows'
// order.
func remedyRowsOn(routes ...config.Route) []writerRemedyRow {
	var rows []writerRemedyRow
	for _, row := range readerRemedyRows {
		if slices.Contains(routes, row.writer) {
			rows = append(rows, row)
		}
	}
	return rows
}

// ADR 0024 M3b.7, S2-2 and Q2 (readerRefused): an RBAC 403 the reader met
// names 'reader grant' as a step to run only where this machine opens the
// writer, which reader grant opens first. ps --namespace web, on a record
// whose reader is on the certificate route, granted, and bound in
// farcast-system alone, fails with the cluster's 403, kind forbidden, and
// the error ends, once, with what reader grant does for it: on the
// Google-made-key route "run 'farcast reader grant atlas'", as before M3b.7;
// on every other writer route that 'farcast reader grant atlas' binds the
// reader again (it was verified already), and when (round 3's RC-3), never
// "run 'farcast reader grant". The cluster saw the reader alone. A 403's
// own text names the reader's account, so a failure here says what the
// error ended with, never the error.
func TestTheReadersRBACRefusalNamesTheGrantByTheWritersRoute(t *testing.T) {
	for _, row := range readerRemedyRows {
		t.Run("the writer on "+string(row.writer), func(t *testing.T) {
			fx := r5Instance(t, "atlas", row.writer, nil)
			remedy := "run 'farcast reader grant atlas'"
			if !row.opens() {
				remedy = "'farcast reader grant atlas' binds the reader again" + row.step
			}

			out, errOut, code := farcastIn(t, fx.dir, "-o", "json", "ps", "atlas", "--namespace", "web")
			var doc struct {
				Error *struct {
					Message string `json:"message"`
					Kind    string `json:"kind"`
				} `json:"error"`
			}
			if err := json.Unmarshal([]byte(out), &doc); err != nil || doc.Error == nil {
				t.Fatalf("ps (exit %d) printed no error envelope", code)
			}
			msg := doc.Error.Message
			switch {
			case code != 1 || doc.Error.Kind != kindForbidden:
				t.Errorf("ps exited %d with kind %s; want 1 and %s", code, doc.Error.Kind, kindForbidden)
			case !strings.HasSuffix(msg, "; "+remedy):
				t.Errorf("ps's 403 does not end with the remedy for the writer on %s, %q (it says 'run' %t, and when the writer opens %t)",
					row.writer, remedy, strings.Contains(msg, "run 'farcast reader grant"), row.step != "" && strings.Contains(msg, row.step))
			case strings.Count(msg, "reader grant") != 1:
				t.Errorf("ps's 403 names reader grant %d times; want once", strings.Count(msg, "reader grant"))
			}
			if !row.opens() && strings.Contains(msg, "run 'farcast reader grant") {
				t.Errorf("ps's 403 says to run 'farcast reader grant', which opens the writer on %s", row.writer)
			}
			if errOut != "" {
				t.Errorf("ps printed %d bytes on stderr in JSON mode", len(errOut))
			}
			r5OnlyTheReader(t, "ps", fx.s.Requests())
		})
	}
}

// ADR 0024 M3b.7, S2-2 and Q2 (namespaceRefused): world, on a record whose
// reader is on the certificate route, granted and bound in farcast-system
// and shop, reads a namespace farcast labelled that the kernel does not
// meter, lab, and marks its group forbidden with the remedy that binds the
// reader there, 'kernel meter', which opens the writer: on the
// Google-made-key route the mark ends, once, with "run 'farcast kernel meter
// atlas lab', which meters lab and binds the reader there", as before M3b.7;
// on the certificate route and on none it says what 'farcast kernel meter
// atlas lab' does and when the writer opens (writerStep), never "run
// 'farcast kernel meter", and never 'reader grant'. The rest of the
// document is read.
func TestWorldsUnmeteredNamespaceNamesKernelMeterByTheWritersRoute(t *testing.T) {
	const lead = "; the reader may read only farcast-system and the namespaces this machine records as metered: "
	for _, row := range remedyRowsOn(config.RouteGoogleMadeKey, config.RouteCertificate, config.RouteNone) {
		t.Run("the writer on "+string(row.writer), func(t *testing.T) {
			w, fx := r5WorldFixtureOn(t, r5Instance(t, "atlas", row.writer, []string{"shop"}))
			fx.s.Put(map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{
				"name": "lab", "labels": map[string]any{"app.kubernetes.io/managed-by": "farcast"}}})
			remedy := "run 'farcast kernel meter atlas lab', which meters lab and binds the reader there"
			if !row.opens() {
				remedy = "'farcast kernel meter atlas lab' meters lab and binds the reader there" + row.step
			}

			sections, groups := r5RunWorldGroups(t, w)
			wantSections(t, sections, map[string]string{"spend": "read", "apps": "read", "policy": "read", "network": "read"})
			i := slices.IndexFunc(groups, func(g worldGroup) bool { return g.Namespace == "lab" })
			if i < 0 || groups[i].AppsError == nil || groups[i].AppsError.Kind != kindForbidden {
				t.Fatal("world did not mark lab's workloads forbidden")
			}
			msg := groups[i].AppsError.Message
			switch {
			case !strings.HasPrefix(msg, "the workloads in lab: "):
				t.Error("lab's mark does not begin with its workloads")
			case !strings.HasSuffix(msg, lead+remedy):
				t.Errorf("lab's mark does not end with the remedy for the writer on %s, %q (it says 'run' %t, and when the writer opens %t)",
					row.writer, lead+remedy, strings.Contains(msg, "run 'farcast kernel meter"), row.step != "" && strings.Contains(msg, row.step))
			case strings.Count(msg, "kernel meter") != 1 || strings.Contains(msg, "reader grant"):
				t.Errorf("lab's mark names kernel meter %d times and reader grant %t; want kernel meter once and no reader grant",
					strings.Count(msg, "kernel meter"), strings.Contains(msg, "reader grant"))
			}
			if !row.opens() && strings.Contains(msg, "run 'farcast kernel meter") {
				t.Errorf("lab's mark says to run 'farcast kernel meter', which opens the writer on %s", row.writer)
			}
			if j := slices.IndexFunc(groups, func(g worldGroup) bool { return g.Namespace == "shop" }); j < 0 || groups[j].AppsError != nil || len(groups[j].Apps) != 1 {
				t.Error("world did not read shop's workloads beside lab's mark")
			}
			r5OnlyTheReader(t, "world", fx.s.Requests())
		})
	}
}
