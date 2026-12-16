package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	tkube "github.com/sofmon/farcast/technocore/kube"
)

// The shared fixture of ADR 0024 M3b.8's tests: the terminal a question is
// answered in, the federated writer's label in the cluster fake, the
// identity log's writer calls, and a count of the writer's opens on
// fallback 3.

// fedWriterLabel is the id the cluster fake records the federated writer's
// requests under, in the certificate fixtures (federatedIdentities): not
// "writer", which is the installer's key's (saveWriterKey), so a test tells
// the certificate route's writer from fallback 3's.
const fedWriterLabel = "federated-writer"

// federatedIdentities are the cluster fake's names for f's federated roles:
// the reader as "reader", and, when f enrolled the writer on the
// certificate route, the writer as fedWriterLabel.
func federatedIdentities(f *certificateFixture) []kubetest.Option {
	opts := []kubetest.Option{kubetest.WithFederatedIdentity("reader", f.ReaderEmail)}
	if f.WriterEmail != "" {
		opts = append(opts, kubetest.WithFederatedIdentity(fedWriterLabel, f.WriterEmail))
	}
	return opts
}

// setInteractive makes isInteractive answer interactive for every session
// for the rest of the test, and restores it at cleanup: a command that asks
// in a terminal then reads its answer from env.In, a strings.Reader holding
// "y\n" or "n\n", as a terminal's line. Set it before the command's
// ensureDefaults, which copies isInteractive into a command's own seam. Not
// for a parallel test: isInteractive is a package variable.
func setInteractive(t *testing.T, interactive bool) {
	t.Helper()
	prev := isInteractive
	isInteractive = func(*Env) bool { return interactive }
	t.Cleanup(func() { isInteractive = prev })
}

// writerCalls is every call log saw for the writer: the store opened for
// the writer, for a write, or an OpenForWrite. The writer's state, told
// before a question by a stat (writerReadyHere, ADR 0024 M3b.8, fix round
// 2, Q5: the store's Open and the writer role's RoleState, each for
// purposeState), opens nothing of the writer and is not one.
func writerCalls(log *identityLog) []identityCall {
	var out []identityCall
	for _, c := range log.Calls() {
		if c.Purpose == purposeState && (c.Op == "Open" || c.Op == "RoleState") {
			continue
		}
		if c.Role == kube.Writer || c.Purpose == purposeWrite || c.Op == "OpenForWrite" {
			out = append(out, c)
		}
	}
	return out
}

// noWriterOpened fails t unless log saw nothing of the writer (writerCalls):
// what names the step the test stopped at.
func noWriterOpened(t *testing.T, what string, log *identityLog) {
	t.Helper()
	if got := writerCalls(log); len(got) > 0 {
		t.Errorf("%s: the identity store was opened for the writer: %+v", what, got)
	}
}

// writerOpenedWith fails t unless log saw the writer's keys opened exactly
// once, with a consent of kind k (ADR 0024 M3b.8).
func writerOpenedWith(t *testing.T, what string, log *identityLog, k devicekey.ConsentKind) {
	t.Helper()
	var opens []identityCall
	for _, c := range log.Calls() {
		if c.Op == "OpenForWrite" {
			opens = append(opens, c)
		}
	}
	want := []identityCall{{Op: "OpenForWrite", Role: kube.Writer, Purpose: purposeWrite, Consent: k}}
	if !slices.Equal(opens, want) {
		t.Errorf("%s: the writer's keys were opened %+v; want %+v", what, opens, want)
	}
}

// installerKeyReads counts the writer's opens on fallback 3, each told to
// installerKeyRead before credentials.yaml is read.
type installerKeyReads struct {
	mu sync.Mutex
	n  int
}

// Count is how many opens it saw.
func (c *installerKeyReads) Count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.n
}

// countInstallerKeyReads sets installerKeyRead to count the writer's opens
// on fallback 3 for the rest of the test, and restores it at cleanup. Not
// for a parallel test: installerKeyRead is a package variable.
func countInstallerKeyReads(t *testing.T) *installerKeyReads {
	t.Helper()
	c := &installerKeyReads{}
	prev := installerKeyRead
	installerKeyRead = func(clusterRef) {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.n++
	}
	t.Cleanup(func() { installerKeyRead = prev })
	return c
}

// ------------------------------------------------------------------ the core's own tests

// writerConsent maps a command's answer to the writer's consent, and only
// these: --confirm (called once the plan matched) is ConsentConfirmed, a
// terminal's yes ConsentAnswered, --yes ConsentYes; --plan, and a question
// not yet answered, give none (ADR 0024 M3b.8, Q24).
func TestWriterConsentMapsTheAnswer(t *testing.T) {
	for _, tc := range []struct {
		m        consentMode
		answered bool
		want     devicekey.ConsentKind
	}{
		{consentConfirm, true, devicekey.ConsentConfirmed},
		{consentConfirm, false, devicekey.ConsentConfirmed},
		{consentAsk, true, devicekey.ConsentAnswered},
		{consentAsk, false, 0},
		{consentYes, true, devicekey.ConsentYes},
		{consentYes, false, devicekey.ConsentYes},
		{consentPlan, true, 0},
		{consentPlan, false, 0},
	} {
		c := writerConsent(tc.m, tc.answered)
		if c.Kind() != tc.want || c.Given() != (tc.want != 0) {
			t.Errorf("writerConsent(%d, %v) = kind %d, given %v; want kind %d", tc.m, tc.answered, c.Kind(), c.Given(), tc.want)
		}
	}
	// The zero mode is the question, not --yes: a struct left unset asks.
	var unset consentMode
	if unset != consentAsk || planAnswer(unset) || !planAnswer(consentPlan) || !planAnswer(consentConfirm) || planAnswer(consentYes) {
		t.Error("the modes: the zero mode is not consentAsk, or planAnswer is not --plan and --confirm alone")
	}
}

// The writer opens only with a consent (ADR 0024 M3b.8, R7): without one,
// openRole refuses it first, kind internal, wrapping devicekey.ErrNoConsent,
// in its own words, with nothing of it opened: on the certificate route no
// identity store, no federation, no cache entry and no request; on
// fallback 3 no credentials.yaml. With one, the certificate route's writer
// is its federated credential, its keys opened once with that consent, its
// leaf exchanged at the writer's audience, impersonating the writer's
// account, and the cluster sees it as the federated writer; fallback 3's is
// the installer's key, read then. The missing consent is refused before the
// record's identity is checked (fix round 2, TS-6): a record that names no
// identity route, asked for its writer without a consent, is refused as the
// missing consent, farcast's bug, not as the record's.
func TestTheWriterOpensOnlyWithConsent(t *testing.T) {
	refused := func(t *testing.T, what string, err error) {
		t.Helper()
		if !errors.Is(err, devicekey.ErrNoConsent) || kindOf(classified(err)) != kindInternal || err.Error() != fmt.Sprintf(msgWriterNoConsent, "atlas") {
			t.Errorf("%s without consent: %q (kind %s); want msgWriterNoConsent, internal, wrapping ErrNoConsent", what, printable(fmt.Sprint(err)), kindOf(classified(err)))
		}
	}

	t.Run("certificate", func(t *testing.T) {
		s, fake, dir, meta, f, log := certificateReaderInstance(t, "atlas", config.RouteCertificate, true, nil)
		keys := countInstallerKeyReads(t)
		reads := observeConfigReads(t)
		forgetRoleCredentials()
		if _, err := openRole(clusterRef{Dir: dir, Meta: meta, Identity: kube.Writer}, purposeWrite); err != nil {
			refused(t, "openRole", err)
		} else {
			t.Error("openRole opened the writer without consent")
		}
		cl, err := openCluster(clusterRef{Dir: dir, Meta: meta, Identity: kube.Writer, Warn: &bytes.Buffer{}, Consent: writerConsent(consentPlan, true)})
		if cl != nil || err == nil {
			t.Error("openCluster opened the writer under --plan")
		} else {
			refused(t, "openCluster", err)
		}
		noWriterOpened(t, "without consent", log)
		if got := log.Calls(); len(got) != 0 || cachedRoles() != 0 || len(fake.Requests()) != 0 || len(fake.Handshakes()) != 0 || len(s.Requests()) != 0 {
			t.Errorf("without consent: the identity store saw %+v, %d credentials cached, %d federation requests, %d cluster requests; want none",
				got, cachedRoles(), len(fake.Requests()), len(s.Requests()))
		}

		cl, err = openCluster(clusterRef{Dir: dir, Meta: meta, Identity: kube.Writer, Warn: &bytes.Buffer{}, Consent: writerConsent(consentConfirm, true)})
		if err != nil {
			t.Fatalf("the writer with --confirm's consent: %s (kind %s)", printable(err.Error()), kindOf(classified(err)))
		}
		if _, err := cl.NamespaceUID(t.Context(), "farcast-system"); err != nil {
			t.Fatalf("the federated writer's read: %s", printable(err.Error()))
		}
		if got, want := log.Calls(), []identityCall{
			{Op: "Open", Role: kube.Writer, Purpose: purposeWrite},
			{Op: "OpenForWrite", Role: kube.Writer, Purpose: purposeWrite, Consent: devicekey.ConsentConfirmed},
		}; !slices.Equal(got, want) {
			t.Errorf("the identity store saw %+v; want %+v", got, want)
		}
		reqs := s.Requests()
		if len(reqs) != 1 || reqs[0].As != fedWriterLabel {
			t.Errorf("the cluster saw %d requests, the first as %q; want one, as the federated writer", len(reqs), func() string {
				if len(reqs) == 0 {
					return ""
				}
				return reqs[0].As
			}())
		}
		var sts, iam int
		for _, r := range fake.Requests() {
			switch r.Server {
			case "sts":
				sts++
				if r.Form.Get("audience") != f.WriterAudience || len(r.PeerCertificates) != 1 || !bytes.Equal(r.PeerCertificates[0], f.Writer.LeafDER()) {
					t.Error("an exchange at STS was not the writer's leaf at the writer's audience")
				}
			case "iam":
				iam++
				path, err := url.PathUnescape(r.Path)
				if err != nil || !strings.Contains(path, "/serviceAccounts/"+f.WriterEmail+":generateAccessToken") || r.As != f.Writer.ID().Hex() {
					t.Error("an impersonation was not of the writer's account with the writer's federated token")
				}
			default:
				t.Errorf("a request reached the federation's %s server", r.Server)
			}
		}
		if sts != 1 || iam != 1 {
			t.Errorf("%d exchanges and %d impersonations; want one of each", sts, iam)
		}
		if n := keys.Count(); n != 0 || slices.ContainsFunc(reads(), func(p string) bool { return strings.HasSuffix(p, "credentials.yaml") }) {
			t.Errorf("the certificate route's writer reached the installer's key (%d opens) or read credentials.yaml", n)
		}

		// The consented writer is cached now; asked for again without a
		// consent, or with --plan's (none), it is still refused first,
		// before that cache, and nothing more is opened, exchanged or sent.
		calls, feds, sent := len(log.Calls()), len(fake.Requests()), len(s.Requests())
		for _, c := range []struct {
			what    string
			consent roleConsent
		}{{"no consent", roleConsent{}}, {"--plan's", writerConsent(consentPlan, true)}} {
			if _, err := openRole(clusterRef{Dir: dir, Meta: meta, Identity: kube.Writer, Consent: c.consent}, purposeWrite); err != nil {
				refused(t, "openRole with "+c.what+", after a consented open", err)
			} else {
				t.Errorf("openRole with %s handed out the cached writer", c.what)
			}
			cl, err := openCluster(clusterRef{Dir: dir, Meta: meta, Identity: kube.Writer, Warn: &bytes.Buffer{}, Consent: c.consent})
			if cl != nil || err == nil {
				t.Errorf("openCluster with %s handed out the cached writer", c.what)
			} else {
				refused(t, "openCluster with "+c.what+", after a consented open", err)
			}
		}
		if len(log.Calls()) != calls || len(fake.Requests()) != feds || len(s.Requests()) != sent || cachedRoles() != 1 {
			t.Errorf("after a consented open, the writer asked for without consent made the identity store see %d more calls, the federation %d more requests and the cluster %d more, the cache holding %d credentials; want none more, and the one",
				len(log.Calls())-calls, len(fake.Requests())-feds, len(s.Requests())-sent, cachedRoles())
		}
	})

	t.Run("fallback 3", func(t *testing.T) {
		s := kubetest.New(t)
		dir, meta := readerInstance(t, s, "atlas", true)
		keys := countInstallerKeyReads(t)
		reads := observeConfigReads(t)
		_, err := openRole(clusterRef{Dir: dir, Meta: meta, Identity: kube.Writer}, purposeWrite)
		refused(t, "openRole", err)
		if n := keys.Count(); n != 0 || slices.ContainsFunc(reads(), func(p string) bool { return strings.HasSuffix(p, "credentials.yaml") }) {
			t.Errorf("without consent the writer reached the installer's key %d times, or read credentials.yaml; want neither", n)
		}
		cl, err := openCluster(clusterRef{Dir: dir, Meta: meta, Identity: kube.Writer, Warn: &bytes.Buffer{}, Consent: writerConsent(consentYes, true)})
		if err != nil {
			t.Fatalf("the writer with --yes's consent: %s", printable(err.Error()))
		}
		if _, err := cl.NamespaceUID(t.Context(), "farcast-system"); err != nil {
			t.Fatalf("the installer's read: %s", printable(err.Error()))
		}
		if n := keys.Count(); n != 1 || !slices.ContainsFunc(reads(), func(p string) bool { return strings.HasSuffix(p, "credentials.yaml") }) {
			t.Errorf("with consent the writer reached the installer's key %d times; want once, reading credentials.yaml", n)
		}
		if reqs := s.Requests(); len(reqs) == 0 || reqs[len(reqs)-1].As != "writer" {
			t.Error("the cluster did not see the installer's key")
		}
	})

	t.Run("a record that names no identity route", func(t *testing.T) {
		meta := &config.InstanceMetadata{Name: "atlas"}
		if checkRecordIdentity("atlas", meta) == nil {
			t.Fatal("guard: the record's identity is not refused")
		}
		keys := countInstallerKeyReads(t)
		reads := observeConfigReads(t)
		_, err := openRole(clusterRef{Dir: config.Dir(t.TempDir()), Meta: meta, Identity: kube.Writer}, purposeWrite)
		refused(t, "openRole on a record that names no identity route", err)
		if keys.Count() != 0 || len(reads()) != 0 {
			t.Errorf("without consent, on a record that names no identity route, the writer reached the installer's key %d times and read %d files; want none",
				keys.Count(), len(reads()))
		}
	})
}

// One federated credential for the writer per process (design D5.1, ADR
// 0024 M3b.8 decision 3), as for the reader: two consumers of the
// certificate route's writer, each opening it with the command's consent,
// each its own cluster client and each reading, open its keys once, with
// that consent, and exchange its leaf once at the writer's audience; each
// client's impersonation is of the writer's account, and the cluster sees
// the federated writer alone. Callers at once, after the cache is emptied,
// open its keys once more, not once each. The installer's key is never
// reached.
func TestOpenRoleOpensTheWriterOncePerProcess(t *testing.T) {
	s, fake, dir, meta, f, log := certificateReaderInstance(t, "atlas", config.RouteCertificate, true, nil)
	keys := countInstallerKeyReads(t)
	forgetRoleCredentials()
	ref := clusterRef{Dir: dir, Meta: meta, Identity: kube.Writer, Warn: &bytes.Buffer{}, Consent: writerConsent(consentAsk, true)}

	for i := range 2 {
		cl, err := openCluster(ref)
		if err != nil {
			t.Fatalf("consumer %d refused (kind %s)", i, kindOf(classified(err)))
		}
		if _, err := cl.NamespaceUID(t.Context(), "farcast-system"); err != nil {
			t.Fatalf("consumer %d's read failed (kind %s): %s", i, kindOf(classified(err)), printable(err.Error()))
		}
	}
	once := []identityCall{
		{Op: "Open", Role: kube.Writer, Purpose: purposeWrite},
		{Op: "OpenForWrite", Role: kube.Writer, Purpose: purposeWrite, Consent: devicekey.ConsentAnswered},
	}
	if calls := log.Calls(); !slices.Equal(calls, once) {
		t.Errorf("two consumers made the identity store see %+v; want the writer's keys opened once", calls)
	}
	var sts, iam int
	for _, r := range fake.Requests() {
		switch r.Server {
		case "sts":
			sts++
			if r.Form.Get("audience") != f.WriterAudience {
				t.Error("an exchange was not at the writer's audience")
			}
		case "iam":
			iam++
			if path, err := url.PathUnescape(r.Path); err != nil || !strings.Contains(path, "/serviceAccounts/"+f.WriterEmail+":generateAccessToken") {
				t.Error("an impersonation named an account other than the writer's")
			}
		}
	}
	if sts != 1 || iam < 1 {
		t.Errorf("two consumers made %d exchanges and %d impersonations; want one exchange", sts, iam)
	}
	for _, r := range s.Requests() {
		if r.As != fedWriterLabel {
			t.Errorf("the cluster saw %s %s as someone other than the federated writer", r.Method, r.Path)
		}
	}

	forgetRoleCredentials()
	var wg sync.WaitGroup
	emails := make([]string, 8)
	for i := range emails {
		wg.Go(func() {
			cred, err := openRole(ref, purposeWrite)
			if err != nil {
				t.Errorf("caller %d refused (kind %s)", i, kindOf(classified(err)))
				return
			}
			emails[i] = cred.Email
		})
	}
	wg.Wait()
	if calls := log.Calls(); len(calls) != 2*len(once) {
		t.Errorf("eight callers at once made the store see %d calls in all; want one more open of the writer's keys", len(calls))
	}
	for i, e := range emails {
		if e != f.WriterEmail {
			t.Errorf("caller %d was handed another account's credential", i)
		}
	}
	if n := cachedRoles(); n != 1 {
		t.Errorf("the cache holds %d credentials; want the writer's one", n)
	}
	if n := keys.Count(); n != 0 {
		t.Errorf("the certificate route's writer reached the installer's key %d times", n)
	}
}

// The writer's environment is checked before any of its keys is opened
// (ADR 0024 M3b.8, decision 3's order): given the command's consent, a
// federation kube refuses (as NewFederation refuses http2debug) refuses
// the writer in kube's own words and kind before the identity store is
// opened, so a writer leaf due for renewal is not renewed for a federation
// that would refuse it. The store is byte for byte as it was, and nothing
// is cached or sent.
func TestTheWritersFederationIsCheckedBeforeItsKeys(t *testing.T) {
	enrolled := time.Now().Add(-60 * 24 * time.Hour)
	s, fake, dir, meta, f, log := certInstanceAt(t, "atlas", testRoutes{Writer: config.RouteCertificate, Now: enrolled, Granted: true}, nil)
	errUnsafeHere := fmt.Errorf("kube: GODEBUG asks for HTTP/2 frame logging: %w", kube.ErrUnsafeEnvironment)
	prev := newFederation
	newFederation = func() (*kube.Federation, error) { return nil, errUnsafeHere }
	t.Cleanup(func() { newFederation = prev })
	forgetRoleCredentials()
	before := treeOf(t, f.Dir)

	_, err := openRole(clusterRef{Dir: dir, Meta: meta, Identity: kube.Writer, Consent: writerConsent(consentConfirm, true)}, purposeWrite)
	if err == nil || !errors.Is(err, kube.ErrUnsafeEnvironment) || err.Error() != errUnsafeHere.Error() || kindOf(classified(err)) != kindUnsafeEnvironment {
		t.Errorf("the writer under a federation kube refuses = %q (kind %s); want kube's refusal as it made it, unsafe_environment",
			printable(fmt.Sprint(err)), kindOf(classified(err)))
	}
	if calls := log.Calls(); len(calls) != 0 {
		t.Errorf("the identity store saw %+v before the federation was checked; want nothing", calls)
	}
	if after := treeOf(t, f.Dir); !maps.Equal(before, after) {
		var changed []string
		for p, b := range before {
			if after[p] != b {
				changed = append(changed, p)
			}
		}
		t.Errorf("the identity store changed (%v) under a federation kube refuses; want it as it was", slices.Sorted(slices.Values(changed)))
	}
	if n := cachedRoles(); n != 0 || len(fake.Requests())+len(s.Requests()) != 0 {
		t.Errorf("the refusal left %d credentials cached, and sent %d requests; want none", n, len(fake.Requests())+len(s.Requests()))
	}
}

// The writer's refusals of a machine that holds no writer name 'device add'
// (the plan's §11 gap 13), from M3b.16, and say nothing of what was sent: a
// record that names no writer, wherever it is told (openRole, a Google call,
// a reader remedy's clause), and a certificate-route record on a machine
// whose store holds no writer keys, which the record alone cannot tell
// (writerOpensHere reads the record only). The reader's texts keep their
// tail.
func TestTheWritersRefusalsNameDeviceAdd(t *testing.T) {
	const remedy = "'farcast device add atlas --role writer' adds it, from M3b.16"
	s := kubetest.New(t)
	dir, meta := readerInstance(t, s, "atlas", true)
	none := *meta
	none.Identity = &config.Identity{Roles: []config.DeviceRole{
		{Role: config.RoleWriter, Route: config.RouteNone}, {Role: config.RoleReader, Route: config.RouteUploadedKey},
	}}
	_, err := openRole(clusterRef{Dir: dir, Meta: &none, Identity: kube.Writer, Consent: writerConsent(consentYes, true)}, purposeWrite)
	if want := `instance "atlas"'s record names no writer on this machine; ` + remedy; err == nil || err.Error() != want || kindOf(classified(err)) != kindCredentialMissing {
		t.Errorf("no writer recorded: %q; want %q, credential_missing", printable(fmt.Sprint(err)), want)
	}
	if err := googleWriterRefused("atlas", &none); err == nil || !strings.Contains(err.Error(), "names no writer on this machine ("+remedy+"), so") {
		t.Errorf("a Google call with no writer recorded: %q; want the device add remedy", printable(fmt.Sprint(err)))
	}
	if got := writerStep(&none); !strings.HasSuffix(got, "; "+remedy) || writerOpensHere(&none) {
		t.Errorf("writerStep with no writer = %q; want it to end with the remedy", got)
	}

	_, _, cdir, cmeta, f, log := certificateReaderInstance(t, "atlas", config.RouteCertificate, true, nil)
	if !writerOpensHere(cmeta) || writerStep(cmeta) != "" {
		t.Error("the certificate route's writer is not one this machine opens")
	}
	if err := f.Store.RemoveRole(devicekey.Writer); err != nil {
		stepFailed(t, "RemoveRole", err)
	}
	forgetRoleCredentials()
	_, err = openRole(clusterRef{Dir: cdir, Meta: cmeta, Identity: kube.Writer, Consent: writerConsent(consentAsk, true)}, purposeWrite)
	want := `instance "atlas"'s writer on the certificate route was not opened at the role's keys: this machine holds no keys for the role; ` + remedy
	if err == nil || err.Error() != want || kindOf(classified(err)) != kindCredentialMissing {
		t.Errorf("no writer keys: %q; want %q, credential_missing", printable(fmt.Sprint(err)), want)
	}
	writerOpenedWith(t, "a machine with no writer keys", log, devicekey.ConsentAnswered)
	for _, role := range []string{config.RoleReader, config.RoleWriter} {
		err := identityStoreRefused("atlas", role, stepStoreOpen, devicekey.ErrUnsafeMode)
		if tail := strings.HasSuffix(err.Error(), "; nothing was sent"); tail != (role == config.RoleReader) {
			t.Errorf("the %s's refusal ends with nothing was sent: %v; want it for the reader alone", role, tail)
		}
	}
}

// withIdentityRoute binds the writer's route as the record names it, after
// the command's own facts and before the notices that end them, into an
// unblocked plan only, without touching the plan it was given; a record
// edited to another route changes the digest (ADR 0024 M3b.8, S10d).
func TestWithIdentityRouteBindsTheWritersRoute(t *testing.T) {
	route := func(r config.Route) *config.InstanceMetadata {
		return &config.InstanceMetadata{Name: "atlas", Identity: &config.Identity{Roles: []config.DeviceRole{{Role: config.RoleWriter, Route: r}}}}
	}
	write := plan.WriteFact{Type: plan.TypeWrite, Kind: "ConfigMap"}
	notice := noticeFact("n")
	facts := make([]plan.Fact, 0, 8)
	facts = append(facts, write, notice, write, notice, notice)
	b := withIdentityRoute(plan.Bound{Protocol: plan.Protocol, Facts: facts}, route(config.RouteGoogleMadeKey))
	want := []plan.Fact{write, notice, write, plan.IdentityRouteFact{Type: plan.TypeIdentityRoute, Writer: "google_made_key"}, notice, notice}
	if !slices.Equal(b.Facts, want) {
		t.Errorf("the facts are %+v; want %+v", b.Facts, want)
	}
	if facts[3] != plan.Fact(notice) {
		t.Error("withIdentityRoute wrote into the plan it was given")
	}
	if got := withIdentityRoute(plan.Bound{}, &config.InstanceMetadata{Name: "atlas"}).Facts; !slices.Equal(got, []plan.Fact{plan.IdentityRouteFact{Type: plan.TypeIdentityRoute, Writer: "none"}}) {
		t.Errorf("a plan with no facts, a record with no identity: %+v; want the route none alone", got)
	}
	blocked := plan.Bound{Blocked: []plan.Block{{Kind: "k", Message: "m"}}}
	if got := withIdentityRoute(blocked, route(config.RouteCertificate)); got.Facts != nil {
		t.Errorf("a blocked plan gained facts: %+v", got.Facts)
	}
	a, err := boundDigest(withIdentityRoute(plan.Bound{Protocol: plan.Protocol}, route(config.RouteGoogleMadeKey)))
	if err != nil {
		t.Fatal(err)
	}
	c, err := boundDigest(withIdentityRoute(plan.Bound{Protocol: plan.Protocol}, route(config.RouteCertificate)))
	if err != nil || a == c {
		t.Errorf("the writer's route does not change the digest (%v)", err)
	}
}

// What the writer finds changed after a plan says so by who answered it
// (ADR 0024 M3b.8): --confirm's ends with msgPlanAgain, a terminal's with
// msgAskAgain, both plan_changed; --yes's, whose plan the writer made, is
// internal, in its own words alone. The cluster check is plan_changed in
// either answer's words, and internal, its head alone, for --yes. A
// terminal's run whose plan the writer made after its yes, on the summary
// path, showed no plan to review again, and is said as --yes's is
// (answeredIn; fix round 1, P11); a terminal's run whose plan the reader
// made keeps its own words, and so do --confirm and --plan.
func TestWhatChangedAfterThePlanSaysWhoAnswered(t *testing.T) {
	for _, tc := range []struct {
		m    consentMode
		kind string
		text string
	}{
		{consentConfirm, kindPlanChanged, "m; " + msgPlanAgain},
		{consentAsk, kindPlanChanged, "m; " + msgAskAgain},
		{consentYes, kindInternal, "m"},
	} {
		if err := changedAfterPlan(tc.m, "m"); err.Error() != tc.text || kindOf(classified(err)) != tc.kind {
			t.Errorf("changedAfterPlan(%d) = %q, %s; want %q, %s", tc.m, err, kindOf(classified(err)), tc.text, tc.kind)
		}
	}
	meta := &config.InstanceMetadata{Name: "atlas"}
	b := plan.Bound{ClusterIdentity: "reader", Target: plan.Target{SystemNamespaceUID: "u1"}}
	head := fmt.Sprintf(msgOtherClusterHead, "atlas", "u2", "u1")
	for m, tail := range map[consentMode]string{consentConfirm: msgPlanAgain, consentAsk: msgAskAgain} {
		err := confirmedCluster(m, meta, b, "u2")
		if err == nil || err.Error() != head+"; "+tail || kindOf(classified(err)) != kindPlanChanged {
			t.Errorf("confirmedCluster(%d) = %v; want %q, plan_changed", m, err, head+"; "+tail)
		}
		if err := confirmedCluster(m, meta, b, "u1"); err != nil {
			t.Errorf("confirmedCluster(%d) refused the plan's own cluster: %v", m, err)
		}
	}
	if fmt.Sprintf(msgOtherCluster, "atlas", "u2", "u1") != head+"; "+msgPlanAgain {
		t.Error("msgOtherCluster is not --confirm's head and tail")
	}
	if err := confirmedCluster(consentAsk, meta, plan.Bound{ClusterIdentity: "none"}, "u2"); err != nil {
		t.Errorf("a plan that read no cluster was compared: %v", err)
	}
	if err := confirmedCluster(consentYes, meta, b, "u2"); err == nil || err.Error() != head || kindOf(classified(err)) != kindInternal {
		t.Errorf("confirmedCluster(--yes) = %v; want %q alone, internal", err, head)
	}

	for _, tc := range []struct {
		m        consentMode
		byReader bool
		want     consentMode
	}{
		{consentAsk, true, consentAsk},
		{consentAsk, false, consentYes},
		{consentConfirm, true, consentConfirm},
		{consentConfirm, false, consentConfirm},
		{consentYes, false, consentYes},
		{consentPlan, false, consentPlan},
	} {
		if got := answeredIn(tc.m, tc.byReader); got != tc.want {
			t.Errorf("answeredIn(%d, %v) = %d; want %d", tc.m, tc.byReader, got, tc.want)
		}
	}
	if err := changedAfterPlan(answeredIn(consentAsk, false), "m"); err.Error() != "m" || kindOf(classified(err)) != kindInternal {
		t.Errorf("on the summary path, changedAfterPlan = %q, %s; want %q alone, internal", err, kindOf(classified(err)), "m")
	}
	if err := confirmedCluster(answeredIn(consentAsk, false), meta, b, "u2"); err == nil || err.Error() != head || kindOf(classified(err)) != kindInternal {
		t.Errorf("on the summary path, confirmedCluster = %v; want %q alone, internal", err, head)
	}
}

// A plan's read error is the reader's (readerPhase) or the writer's by who
// made the read, never by the mode (ADR 0024 M3b.8): a 403 the writer met
// is returned as it is, for writerRefused, which names the writer's service
// account; one the reader met names 'reader grant', and writerRefused
// leaves it.
func TestAPlansReadErrorIsWhoeverReadIt(t *testing.T) {
	meta := withFallbackRoutes(&config.InstanceMetadata{Name: "atlas", Project: "proj-test1"})
	forbidden := &kube.APIError{Method: "GET", Path: "/api/v1/namespaces", Status: kube.Status{Status: tkube.Status{Code: 403}}, KubernetesStatus: true}
	asWriter := planRead(kube.Writer, forbidden, meta)
	var phase *readerPhaseError
	if errors.As(asWriter, &phase) || !strings.HasSuffix(writerRefused(asWriter, meta).Error(),
		`; the cluster refused instance "atlas"'s writer service account (RBAC); check that it still holds roles/container.admin in project "proj-test1"`) {
		t.Errorf("the writer's 403 = %v; want it as it is, the writer's service account named", writerRefused(asWriter, meta))
	}
	asReader := planRead(kube.Reader, forbidden, meta)
	if !errors.As(asReader, &phase) || !strings.Contains(asReader.Error(), "reader grant") || writerRefused(asReader, meta).Error() != asReader.Error() {
		t.Errorf("the reader's 403 = %v; want the reader's, naming reader grant", asReader)
	}
	if _, err := preflightUID(t.Context(), failingPreflight{}); err == nil || !strings.HasPrefix(err.Error(), "before changing anything, read the instance's cluster as its writer: ") {
		t.Errorf("preflightUID = %v; want it to name the writer", err)
	}
}

// failingPreflight is a writer whose one read fails.
type failingPreflight struct{}

func (failingPreflight) NamespaceUID(context.Context, string) (string, error) {
	return "", errors.New("refused")
}

// isInteractive is the one seam a question's terminal check goes through
// (ADR 0024 M3b.8): the package's tests answer a question by setting it
// (setInteractive), here storage key pin's lowering, whose check read the
// terminal itself until M3b.8; since then every caller of confirmLower runs
// under --yes or in a terminal, and it checks none. A "no" from the seam's
// terminal declines, and is no usage error.
func TestAQuestionIsAskedThroughTheSeam(t *testing.T) {
	env, _, errb := testEnvBoth(config.Dir(t.TempDir()), output.ModeHuman)
	env.In = strings.NewReader("n\n")
	c := &keyPinCommand{}
	setInteractive(t, true)
	if ok, err := c.confirmLower(env); ok || err != nil || !strings.Contains(errb.String(), "Lower the key pin") {
		t.Errorf("in the seam's terminal, a no: %v, %v; want a decline, the question asked", ok, err)
	}
}

// deviceAddWriterAt is deviceAddWriter's remedy with the instance's name a
// %s, for a test's table of several instances.
const deviceAddWriterAt = "'farcast device add %s --role writer' adds it, from M3b.16"

// fallbackRouteFact is the identity_route fact every plan binds on the
// fallback routes (ADR 0024 M3b.8): the writer on fallback 3.
var fallbackRouteFact plan.Fact = plan.IdentityRouteFact{Type: plan.TypeIdentityRoute, Writer: string(config.RouteGoogleMadeKey)}
