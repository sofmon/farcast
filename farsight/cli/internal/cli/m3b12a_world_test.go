package cli

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/cluster"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
)

// ADR 0024 M3b.12, S4d and S12 for 'world': the identity section lists the
// instance's pool's providers at IAM's API as the reader, on the
// certificate route alone, counts them, and carries every refusal the other
// sections carry.

// identityInstance is certificateReaderInstance for "atlas" on r's routes,
// the reader always on the certificate route, its federation fake started
// with fedOpts: the reader's RBAC rendered for farcast-system and shop.
func identityInstance(t *testing.T, r testRoutes, fedOpts ...kubetest.FederationOption) r5Fixture {
	t.Helper()
	const name = "atlas"
	dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
	if err := dir.CreateInstance(name); err != nil {
		stepFailed(t, "dir.CreateInstance", err)
	}
	meta := &config.InstanceMetadata{
		Name: name, Provider: "gke", Project: "proj-test1", Region: "us-central1",
		Cluster: "farcast-" + name, Status: config.InstanceRunning,
	}
	fake := kubetest.NewFederation(t, fedOpts...)
	r.Reader, r.Fed = config.RouteCertificate, fake
	f := setTestRoutes(t, dir, meta, r)
	rbac, err := renderReaderRBAC(f.ReaderEmail, []string{"shop"})
	if err != nil {
		stepFailed(t, "renderReaderRBAC", err)
	}
	s := kubetest.New(t, append([]kubetest.Option{kubetest.WithFederation(fake), kubetest.WithRBAC(f.ReaderEmail, rbac)}, federatedIdentities(f)...)...)
	meta.Endpoint = s.Endpoint()
	if err := dir.SaveInstanceMetadata(name, meta); err != nil {
		stepFailed(t, "dir.SaveInstanceMetadata", err)
	}
	if err := os.WriteFile(filepath.Join(dir.InstancePath(name), "cluster-ca.crt"), s.CAPEM(), 0o600); err != nil {
		stepFailed(t, "os.WriteFile", err)
	}
	saveWriterKey(t, dir, name, s)
	return r5Fixture{s: s, fed: fake, dir: dir, meta: meta, cert: f, log: useCertificateSeams(t, fake)}
}

// identityDoc is the part of a world document these tests read.
type identityDoc struct {
	Instance struct {
		Identity *struct {
			Routes    identityRoutes  `json:"routes"`
			Anchor    string          `json:"anchor"`
			Providers json.RawMessage `json:"providers"`
		} `json:"identity"`
	} `json:"instance"`
	Alerts   []worldAlert  `json:"alerts"`
	Sections worldSections `json:"sections"`
}

// runIdentityWorld runs w's world in JSON mode and returns its document.
func runIdentityWorld(t *testing.T, w *worldReaderFixture) identityDoc {
	t.Helper()
	env, out := testEnv(w.dir, output.ModeJSON)
	if err := w.cmd.Run(t.Context(), env, []string{"atlas"}); err != nil {
		t.Fatalf("world refused (kind %s)", kindOf(classified(err)))
	}
	var doc identityDoc
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatal("world printed no document")
	}
	return doc
}

// noIdentityValues fails t if msg carries any of meta's identity values, its
// accounts' emails, or anything shaped like an account or a drawn ID.
func noIdentityValues(t *testing.T, what, msg string, meta *config.InstanceMetadata) {
	t.Helper()
	for _, v := range identitySecrets(meta) {
		if v != "" && strings.Contains(msg, v) {
			t.Errorf("%s carries an identity value: %q", what, printable(msg))
		}
	}
	if emailLike.MatchString(msg) || m3b7LongID.MatchString(msg) {
		t.Errorf("%s carries an account or a drawn ID: %q", what, printable(msg))
	}
}

// TestWorldIdentitySection is T8: over kubetest's federation, the identity
// section reads the pool's providers and counts them, a deleted one left
// out and a disabled one counted; and each failure is its kind, carried or
// its own, naming no pool, provider, account or number.
func TestWorldIdentitySection(t *testing.T) {
	t.Run("read and counted", func(t *testing.T) {
		fx := identityInstance(t, testRoutes{Writer: config.RouteCertificate, Granted: true, PoolViewer: true})
		draw := func() string {
			id, err := devicekey.NewObjectID(devicekey.ProviderID, rand.Reader)
			if err != nil {
				stepFailed(t, "devicekey.NewObjectID", err)
			}
			return id
		}
		known, unknown, deleted, disabled := draw(), draw(), draw(), draw()
		id := fx.meta.Identity
		id.Known = []config.KnownProvider{{Provider: known, Role: config.RoleReader}}
		const roleID = "0123456789abcdef0123456789abcdef"
		for _, p := range []string{known, unknown, deleted, disabled} {
			fx.fed.AddProvider(id.ProjectNumber, id.Pool, p, fx.cert.Reader.AnchorDER(), roleID)
		}
		fx.fed.RemoveProvider(id.ProjectNumber, id.Pool, deleted)
		fx.fed.DisableProvider(id.ProjectNumber, id.Pool, disabled)
		w, fx := r5WorldFixtureOn(t, fx)

		doc := runIdentityWorld(t, w)
		wantSections(t, doc.Sections, map[string]string{"spend": "read", "apps": "read", "policy": "read", "identity": "read"})
		if doc.Instance.Identity == nil || string(doc.Instance.Identity.Providers) != `{"read":true,"known":3,"unknown":2}` ||
			doc.Instance.Identity.Anchor != anchorOK || doc.Instance.Identity.Routes != (identityRoutes{Reader: "certificate", Writer: "certificate"}) {
			t.Errorf("instance.identity = %+v; want both roles certificate, anchor ok, 3 known and 2 unknown", doc.Instance.Identity)
		}
		var alerted bool
		for _, a := range doc.Alerts {
			if a.Kind == "unknown_provider" {
				alerted = a.ID == "unknown_provider:instance" && a.Severity == severityCritical && a.Subject == (alertSubject{Instance: true}) &&
					a.Title == "The instance's pool trusts 2 providers this machine does not know"
			}
		}
		if !alerted {
			t.Errorf("alerts %+v; want unknown_provider, critical, on the instance", doc.Alerts)
		}
		// One exchange, the cluster's impersonation and the IAM reader's own,
		// and one list at IAM's API with the reader's token alone.
		r5FederatedReaderOnly(t, "world", fx.fed, fx.cert, fx.fed.Requests(), fx.fed.ServiceAccountTokens(), 1, 2)
		var lists int
		for _, r := range fx.fed.Requests() {
			if r.Server == "iamapi" {
				lists++
			}
		}
		if lists != 1 {
			t.Errorf("IAM's API saw %d requests; want one list", lists)
		}
		r5StoreSaw(t, "world", fx.log.Calls(), r5Calls(purposeRead))
	})

	t.Run("skipped on every other reader route", func(t *testing.T) {
		for _, route := range []config.Route{config.RouteUploadedKey, config.RouteGoogleMadeKey, config.RouteNone} {
			t.Run(string(route), func(t *testing.T) {
				f := newWorldFixture(t)
				meta, err := f.dir.LoadInstanceMetadata("atlas")
				if err != nil {
					t.Fatal(err)
				}
				meta.Identity.SetRoute(config.RoleReader, route)
				if err := f.dir.SaveInstanceMetadata("atlas", meta); err != nil {
					t.Fatal(err)
				}
				var opened, federations int
				prevOpener, prevFed := identityOpener, newFederation
				identityOpener = func(string, kube.Identity, rolePurpose) (identityStore, error) {
					opened++
					return nil, errRefusingDefault
				}
				newFederation = func() (*kube.Federation, error) { federations++; return nil, errRefusingDefault }
				t.Cleanup(func() { identityOpener, newFederation = prevOpener, prevFed })

				doc, raw := f.run(t)
				if got := doc.Sections.Identity; got.Skipped != stateNotFederated || got.Read || got.Error != nil {
					t.Errorf("the identity section = %+v; want skipped not_federated", got)
				}
				inst, _ := raw["instance"].(map[string]any)
				id, _ := inst["identity"].(map[string]any)
				if p, _ := id["providers"].(map[string]any); p == nil || p["read"] != false || len(p) != 1 {
					t.Errorf("instance.identity.providers = %v; want {read: false}", id["providers"])
				}
				if opened+federations != 0 {
					t.Errorf("opened %d stores and %d federations", opened, federations)
				}
			})
		}
	})

	t.Run("an unverified reader carries the cluster open's refusal", func(t *testing.T) {
		fx := identityInstance(t, testRoutes{Writer: config.RouteCertificate, PoolViewer: true})
		w, fx := r5WorldFixtureOn(t, fx)
		doc := runIdentityWorld(t, w)
		apps, id := doc.Sections.Apps.Error, doc.Sections.Identity.Error
		if apps == nil || id == nil || id.Kind != kindCredentialMissing || *id != *apps {
			t.Errorf("identity %+v, apps %+v; want the cluster open's credential_missing, carried", id, apps)
		}
		if calls := fx.log.Calls(); len(calls) != 0 {
			t.Errorf("the identity store saw %+v; the reader not verified opens nothing", calls)
		}
		if n := len(fx.fed.Requests()); n != 0 {
			t.Errorf("the federation saw %d requests", n)
		}
		noIdentityValues(t, "the identity section", id.Message, fx.meta)
	})

	type answerRow struct {
		name    string
		viewer  bool
		opts    []kubetest.FederationOption
		kind    string
		message string // "" checks the kind alone
	}
	for _, row := range []answerRow{
		{"403 forbidden", false, nil, kindForbidden, ""},
		{"401 unauthorized", true, []kubetest.FederationOption{kubetest.WithIAMAPIAnswer(401, `{"error":{"code":401,"status":"UNAUTHENTICATED"}}`)}, kindUnauthorized, ""},
		{"another status rejected", true, []kubetest.FederationOption{kubetest.WithIAMAPIAnswer(400, `{"error":{"code":400,"status":"INVALID_ARGUMENT"}}`)}, kindClusterRejected, ""},
		{"a page that does not parse", true, []kubetest.FederationOption{kubetest.WithIAMAPIAnswer(200,
			`{"workloadIdentityPoolProviders":[{"name":"projects/1/locations/global/workloadIdentityPools/other/providers/x"}]}`)},
			kindDocumentUnreadable, `instance "atlas"'s pool's providers could not be read`},
	} {
		t.Run(row.name, func(t *testing.T) {
			fx := identityInstance(t, testRoutes{Writer: config.RouteCertificate, Granted: true, PoolViewer: row.viewer}, row.opts...)
			w, fx := r5WorldFixtureOn(t, fx)
			doc := runIdentityWorld(t, w)
			wantSections(t, doc.Sections, map[string]string{"spend": "read", "apps": "read", "policy": "read", "identity": row.kind})
			p := doc.Sections.Identity.Error
			if p != nil {
				if row.message != "" && p.Message != row.message {
					t.Errorf("the identity section says %q; want %q", printable(p.Message), row.message)
				}
				noIdentityValues(t, "the identity section", p.Message, fx.meta)
			}
			if doc.Instance.Identity == nil || string(doc.Instance.Identity.Providers) != `{"read":false}` {
				t.Errorf("instance.identity = %+v; want its providers not read", doc.Instance.Identity)
			}
		})
	}

	t.Run("no answer", func(t *testing.T) {
		fx := identityInstance(t, testRoutes{Writer: config.RouteCertificate, Granted: true, PoolViewer: true})
		closed, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := closed.Addr().String()
		_ = closed.Close()
		newFederation = func() (*kube.Federation, error) {
			return kube.NewLoopbackFederation(fx.fed.STSAddr(), fx.fed.IAMAddr(), addr, fx.fed.Roots())
		}
		w, fx := r5WorldFixtureOn(t, fx)
		doc := runIdentityWorld(t, w)
		wantSections(t, doc.Sections, map[string]string{"apps": "read", "identity": kindClusterUnreachable})
		if p := doc.Sections.Identity.Error; p != nil {
			noIdentityValues(t, "the identity section", p.Message, fx.meta)
		}
	})

	for _, row := range []struct {
		name     string
		timeouts worldTimeouts
	}{
		{"its own deadline", worldTimeouts{ceiling: 30 * time.Second, cluster: 20 * time.Second, connect: 5 * time.Second, seal: 5 * time.Second, identity: 300 * time.Millisecond}},
		{"the ceiling", worldTimeouts{ceiling: 3 * time.Second, cluster: 20 * time.Second, connect: 5 * time.Second, seal: 5 * time.Second, identity: time.Hour}},
	} {
		t.Run(row.name, func(t *testing.T) {
			fx := identityInstance(t, testRoutes{Writer: config.RouteCertificate, Granted: true, PoolViewer: true})
			addr := silentListener(t)
			newFederation = func() (*kube.Federation, error) {
				return kube.NewLoopbackFederation(fx.fed.STSAddr(), fx.fed.IAMAddr(), addr, fx.fed.Roots())
			}
			w, fx := r5WorldFixtureOn(t, fx)
			w.cmd.timeouts = row.timeouts
			start := time.Now()
			doc := runIdentityWorld(t, w)
			if elapsed := time.Since(start); elapsed > 20*time.Second {
				t.Errorf("world took %s", elapsed)
			}
			wantSections(t, doc.Sections, map[string]string{"apps": "read", "identity": kindTimeout})
			if p := doc.Sections.Identity.Error; p != nil {
				noIdentityValues(t, "the identity section", p.Message, fx.meta)
			}
		})
	}

	t.Run("a test's timeouts with no identity deadline take its default", func(t *testing.T) {
		fx := identityInstance(t, testRoutes{Writer: config.RouteCertificate, Granted: true, PoolViewer: true})
		w, _ := r5WorldFixtureOn(t, fx)
		w.cmd.timeouts = worldTimeouts{ceiling: 30 * time.Second, cluster: 20 * time.Second, connect: 5 * time.Second, seal: 5 * time.Second}
		doc := runIdentityWorld(t, w)
		wantSections(t, doc.Sections, map[string]string{"apps": "read", "identity": "read"})
	})

	t.Run("a record whose identity is refused", func(t *testing.T) {
		f := newWorldFixture(t)
		meta, err := f.dir.LoadInstanceMetadata("atlas")
		if err != nil {
			t.Fatal(err)
		}
		meta.Identity = nil
		if err := f.dir.SaveInstanceMetadata("atlas", meta); err != nil {
			t.Fatal(err)
		}
		doc, raw := f.run(t)
		want := `instance "atlas"'s record names no identity route; a farcast before M3b.7 wrote it, and that is not supported`
		for name, st := range map[string]sectionStatus{"spend": doc.Sections.Spend, "apps": doc.Sections.Apps, "policy": doc.Sections.Policy,
			"network": doc.Sections.Network, "seal": doc.Sections.Seal, "identity": doc.Sections.Identity} {
			if st.Error == nil || st.Error.Kind != kindCredentialMissing || st.Error.Message != want {
				t.Errorf("the %s section = %+v; want the record's refusal", name, st.Error)
			}
		}
		inst, _ := raw["instance"].(map[string]any)
		if v, ok := inst["identity"]; !ok || v != nil {
			t.Errorf("instance.identity = %v; want null", v)
		}
	})
}

// silentListener is a loopback listener that accepts and never answers:
// a TLS handshake against it waits until its caller gives up. It is closed
// when the test ends.
func silentListener(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var conns []net.Conn
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, c)
			mu.Unlock()
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, c := range conns {
			_ = c.Close()
		}
	})
	return ln.Addr().String()
}

// TestIdentityReadProblem: a failure clusterKind does not know is internal,
// never an empty kind; a deadline or the ceiling reached is timeout,
// whatever the error says; and this machine's paths are replaced.
func TestIdentityReadProblem(t *testing.T) {
	paths := localPaths(config.Dir("/Users/someone/.config/farcast"), []string{"HOME=/Users/someone"})
	p := identityReadProblem(context.Background(), errors.New("kube: something new at /Users/someone/.config/farcast/x"), paths)
	if p.Kind != kindInternal || p.Message != "kube: something new at <config>/x" {
		t.Errorf("an unknown failure = %+v; want internal, its path replaced", p)
	}
	done, cancel := context.WithCancel(context.Background())
	cancel()
	if p := identityReadProblem(done, kube.ErrUnreachable, nil); p.Kind != kindTimeout {
		t.Errorf("a failure past the deadline = %+v; want timeout", p)
	}
	if p := identityReadProblem(context.Background(), kube.ErrUnreachable, nil); p.Kind != kindClusterUnreachable {
		t.Errorf("an unreachable IAM = %+v; want cluster_unreachable", p)
	}
}

// TestCountProviders: known by this record's roles' providers and by
// 'device known', unknown otherwise, a disabled one counted and a deleted
// one not.
func TestCountProviders(t *testing.T) {
	id := vectorCertIdentity(config.RouteCertificate, vecAnchorOK, vecAnchorOK)
	listed := []devicekey.ListedProvider{
		{ID: vecCertReaderPrv, State: devicekey.ProviderActive},
		{ID: vecCertWriterPrv, State: devicekey.ProviderActive},
		{ID: vecCertKnownPrv, State: devicekey.ProviderActive, Disabled: true},
		{ID: "x" + strings.Repeat("1", 31), State: devicekey.ProviderActive},
		{ID: "y" + strings.Repeat("1", 31), State: devicekey.ProviderDeleted},
		{ID: "z" + strings.Repeat("1", 31), State: devicekey.ProviderStateUnspecified, Disabled: true},
		{ID: vecCertReaderPrv + "", State: devicekey.ProviderDeleted},
	}
	if got := countProviders(id, listed); got != (identityInput{Read: true, Known: 3, Unknown: 2}) {
		t.Errorf("countProviders = %+v; want 3 known and 2 unknown", got)
	}
	if got := countProviders(id, nil); got != (identityInput{Read: true}) {
		t.Errorf("countProviders of none = %+v; want read, none counted", got)
	}
}

// TestTheIdentitySectionPairsItsFederation is T10: a certificate-route
// record whose endpoint is Google's, read with a loopback federation, is
// endpoint_refused in the identity section, and IAM's API sees nothing.
// The other direction, Google's federation against a loopback endpoint, is
// not run: a regression would reach Google from a run outside the guard.
// kube's tests hold FederationMode for both constructors.
func TestTheIdentitySectionPairsItsFederation(t *testing.T) {
	fx := identityInstance(t, testRoutes{Writer: config.RouteCertificate, Granted: true, PoolViewer: true})
	w, fx := r5WorldFixtureOn(t, fx)
	meta, err := fx.dir.LoadInstanceMetadata("atlas")
	if err != nil {
		t.Fatal(err)
	}
	meta.Endpoint = "gke-1a2b3c.us-central1.gke.goog"
	if err := fx.dir.SaveInstanceMetadata("atlas", meta); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(fx.dir.InstancePath("atlas"), "cluster-ca.crt")); err != nil {
		t.Fatal(err)
	}
	if mode := recordedMode(fx.dir, meta); mode != kube.ModeGoogle {
		t.Fatalf("the record's endpoint is mode %v; the row tests nothing", mode)
	}
	cl := &fakeWorldCluster{workloads: map[string][]cluster.Workload{}, configMaps: map[string]string{}}
	w.cmd.newCluster = func(clusterRef) (worldCluster, error) { return cl, nil }

	doc := runIdentityWorld(t, w)
	p := doc.Sections.Identity.Error
	if p == nil || p.Kind != kindEndpointRefused || p.Message != `instance "atlas"'s reader federation does not match its cluster endpoint; nothing was sent` {
		t.Errorf("the identity section = %+v; want endpoint_refused", p)
	}
	if n := len(fx.fed.Requests()); n != 0 {
		t.Errorf("the federation saw %d requests", n)
	}
	if n := len(fx.s.Requests()); n != 0 {
		t.Errorf("the cluster saw %d requests", n)
	}
}

// TestFederationModeOfACredential: a key has none; a federated credential
// has its federation's.
func TestFederationModeOfACredential(t *testing.T) {
	if _, ok := (kube.Credential{Email: "x@y.iam.gserviceaccount.com"}).FederationMode(); ok {
		t.Error("a service-account key names a federation mode")
	}
	fx := identityInstance(t, testRoutes{Writer: config.RouteCertificate, Granted: true})
	cred, err := openRole(clusterRef{Dir: fx.dir, Meta: fx.meta, Identity: kube.Reader}, purposeRead)
	if err != nil {
		t.Fatalf("the reader did not open (kind %s)", kindOf(classified(err)))
	}
	if mode, ok := cred.FederationMode(); !ok || mode != kube.ModeLoopback {
		t.Errorf("the fixture's reader names mode %v, %v; want loopback", mode, ok)
	}
}

// identityInputs is the healthy vector on the certificate route, with in
// as its identity input.
func identityInputs(t *testing.T, readerEnd, writerEnd time.Time, in identityInput) worldInputs {
	t.Helper()
	w := healthyInputs(t)
	w.Meta = vectorCertMeta(t, vectorCertIdentity(config.RouteCertificate, readerEnd, writerEnd))
	w.Identity = in
	return w
}

// identityAlertsOf is doc's alerts of the identity.
func identityAlertsOf(doc worldDoc) []worldAlert {
	var out []worldAlert
	for _, a := range doc.Alerts {
		if strings.HasPrefix(a.Kind, "anchor_") || a.Kind == "unknown_provider" || a.Kind == "fallback_route" {
			out = append(out, a)
		}
	}
	return out
}

// TestIdentityAlerts is T12: anchor_expiring, a warning, and anchor_expired,
// critical, per role, the instance their subject and the role their id's
// discriminator; unknown_provider, critical, only where the section read
// one; none on a record whose identity is refused or that names another
// instance; and no fallback_route, since none of these records has a writer
// on google_made_key that names the drawn writer account, which is where
// world raises it since ADR 0024 M3b.14 (TestFallbackRouteAlert).
func TestIdentityAlerts(t *testing.T) {
	day := 24 * time.Hour
	instance := alertSubject{Instance: true}
	for _, row := range []struct {
		name                 string
		readerEnd, writerEnd time.Time
		in                   identityInput
		want                 []worldAlert
	}{
		{"both ending", vectorNow.Add(day), vectorNow.Add(45 * day), identityInput{Read: true, Known: 2}, []worldAlert{
			{ID: "anchor_expiring:instance:reader", Kind: "anchor_expiring", Severity: severityWarning, Subject: instance, Title: "This machine's reader anchor ends in 1 day"},
			{ID: "anchor_expiring:instance:writer", Kind: "anchor_expiring", Severity: severityWarning, Subject: instance, Title: "This machine's writer anchor ends in 45 days"},
		}},
		{"both ended", vectorNow.Add(-time.Second), vectorNow.Add(-day), identityInput{Read: true, Known: 2}, []worldAlert{
			{ID: "anchor_expired:instance:reader", Kind: "anchor_expired", Severity: severityCritical, Subject: instance, Title: "This machine's reader anchor has ended"},
			{ID: "anchor_expired:instance:writer", Kind: "anchor_expired", Severity: severityCritical, Subject: instance, Title: "This machine's writer anchor has ended"},
		}},
		{"one unknown", vecAnchorOK, vecAnchorOK, identityInput{Read: true, Known: 2, Unknown: 1}, []worldAlert{
			{ID: "unknown_provider:instance", Kind: "unknown_provider", Severity: severityCritical, Subject: instance, Title: "The instance's pool trusts 1 provider this machine does not know"},
		}},
		{"none unknown", vecAnchorOK, vecAnchorOK, identityInput{Read: true, Known: 2}, nil},
		{"unknown but not read", vecAnchorOK, vecAnchorOK, identityInput{Unknown: 3}, nil},
		{"unknown beside a problem", vecAnchorOK, vecAnchorOK, identityInput{Read: true, Unknown: 3, Problem: &sectionProblem{Kind: kindForbidden, Message: "x"}}, nil},
	} {
		t.Run(row.name, func(t *testing.T) {
			doc := buildWorld(identityInputs(t, row.readerEnd, row.writerEnd, row.in))
			if got := identityAlertsOf(doc); !slices.Equal(got, row.want) {
				t.Errorf("alerts %+v; want %+v", got, row.want)
			}
		})
	}
	t.Run("none on a refused record", func(t *testing.T) {
		in := identityInputs(t, vectorNow.Add(day), vectorNow.Add(-day), identityInput{Read: true, Unknown: 2})
		in.Name = "other"
		doc := buildWorld(in)
		if got := identityAlertsOf(doc); len(got) != 0 {
			t.Errorf("a record that names another instance raised %+v", got)
		}
		if doc.Instance.Identity != nil {
			t.Errorf("instance.identity = %+v; want null", doc.Instance.Identity)
		}
	})
	t.Run("none on the fallback routes", func(t *testing.T) {
		in := healthyInputs(t)
		in.Identity = identityInput{Read: true, Unknown: 2}
		doc := buildWorld(in)
		if got := identityAlertsOf(doc); len(got) != 0 {
			t.Errorf("the fallback routes raised %+v", got)
		}
		if doc.Sections.Identity.Skipped != stateNotFederated {
			t.Errorf("the identity section = %+v; want skipped", doc.Sections.Identity)
		}
	})
}

// TestTheIdentitySectionsRules: a certificate-route record whose identity
// input is zero is not read, with no error and no skip, and its providers
// not read; never read as read with no providers.
func TestTheIdentitySectionsRules(t *testing.T) {
	doc := buildWorld(identityInputs(t, vecAnchorOK, vecAnchorOK, identityInput{}))
	if s := doc.Sections.Identity; s.Read || s.Skipped != "" || s.Error != nil {
		t.Errorf("a zero input's section = %+v; want not read", s)
	}
	if doc.Instance.Identity == nil || doc.Instance.Identity.Providers != (notRead{}) {
		t.Errorf("a zero input's providers = %+v; want not read", doc.Instance.Identity)
	}
	doc = buildWorld(identityInputs(t, vecAnchorOK, vecAnchorOK, identityInput{Read: true}))
	if s := doc.Sections.Identity; !s.Read || s.Error != nil {
		t.Errorf("a read with no providers = %+v; want read", s)
	}
	if doc.Instance.Identity == nil || doc.Instance.Identity.Providers != (providerCounts{Read: true}) {
		t.Errorf("a read with no providers = %+v; want read, none counted", doc.Instance.Identity)
	}
	var b strings.Builder
	if err := doc.Human(&b); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "  identity   reader certificate · writer certificate · anchor ok · 0 known providers, 0 unknown\n") {
		t.Errorf("the human reading:\n%s", b.String())
	}
}

// TestWorldHumanSaysTheIdentity: the human reading's identity line says
// each role's route, the anchor's grade and the providers as the section
// left them, skipped on a fallback route; a section that failed is listed
// among what was not read; and a record whose identity is refused says it
// was not read.
func TestWorldHumanSaysTheIdentity(t *testing.T) {
	human := func(t *testing.T, in worldInputs) string {
		t.Helper()
		var b strings.Builder
		if err := buildWorld(in).Human(&b); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	if got := human(t, healthyInputs(t)); !strings.Contains(got,
		"  identity   reader uploaded key · writer google made key · anchor none · providers skipped (not federated)\n") {
		t.Errorf("the fallback routes' reading:\n%s", got)
	}
	unread := identityInputs(t, vecAnchorOK, vecAnchorOK, identityInput{Problem: &sectionProblem{Kind: kindForbidden,
		Message: "kube: IAM refused the provider read (403 Forbidden, status PERMISSION_DENIED)"}})
	got := human(t, unread)
	for _, want := range []string{
		"  identity   reader certificate · writer certificate · anchor ok · providers not read\n",
		"  identity forbidden — kube: IAM refused the provider read (403 Forbidden, status PERMISSION_DENIED)\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the reading lacks %q:\n%s", want, got)
		}
	}
	read := identityInputs(t, vecAnchorOK, vectorNow.Add(10*24*time.Hour), identityInput{Read: true, Known: 1, Unknown: 2})
	if got := human(t, read); !strings.Contains(got, "  identity   reader certificate · writer certificate · anchor expiring · 1 known provider, 2 unknown\n") {
		t.Errorf("a read section's reading:\n%s", got)
	}
	refused := healthyInputs(t)
	refused.Name = "other"
	if got := human(t, refused); !strings.Contains(got, "  identity   not read\n") {
		t.Errorf("a refused record's reading:\n%s", got)
	}
}
