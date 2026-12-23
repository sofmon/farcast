package cli

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/planck"
)

// ADR 0024 M3b.11, fix round 1 (review round 1's C-1): a plan's Google reads
// are handed a consent only where the writer makes them (planConsent), and
// planGoogleFor refuses any other pairing, so no consent exists before the
// command's own: not before --confirm's comparison, nor before a terminal's
// question. No failure message here quotes a path, an email, a key or a
// drawn ID.

// m3b11fUnreadRows are the six commands whose plans make Google reads
// through planGoogleFor before their consent, each with its plan's shape
// (planCommands).
var m3b11fUnreadRows = []struct{ name, shape string }{
	{"connect", "first deploy"},
	{"redeploy", "the carried images"},
	{"kernel deploy", "the carried image"},
	{"storage deploy", "the recorded bucket"},
	{"ai deploy", "a first deploy"},
	{"build", "a named builder"},
}

// m3b11fUnread makes fx's reader, verified, granted neither the registry
// nor the bucket, so each plan reads nothing of Google (unread), and fails
// t unless the record says the reader may not read the registry, and, where
// it names a bucket, the bucket either (readerMayRead, not planGoogleFor,
// whose decision the test is of).
func m3b11fUnread(t *testing.T, fx m3b8dFixture) {
	t.Helper()
	m3b10cRecordEdit(t, fx.dir, writeName, func(m *config.InstanceMetadata) {
		if m.Reader == nil {
			m.Reader = &config.Reader{}
		}
		m.Reader.Repository, m.Reader.Bucket = "", ""
	})
	meta := m3b8dMeta(t, fx.dir)
	for _, res := range []readerResource{resourceRepository, resourceBucket} {
		if recorded, _, _ := readerTarget(meta, res); recorded == "" && res == resourceBucket {
			continue
		}
		if state, err := readerMayRead(fx.dir, meta, res); err != nil || state == "" {
			t.Fatalf("guard: the reader may read resource %d (%s)", res, m3b8dSaid(fx.dir, err))
		}
	}
}

// m3b11fResolving is cmd with its provider seam and, for storage deploy,
// its bucket IAM seam made to resolve each role source they are handed into
// its credential, as the shipped openers do before anything is sent
// (defaultProviderOpener; storage's open), after the row's fake has counted
// the open: so an open as the writer goes through openRole, which reads the
// installer's key (installerKeyRead) or opens the writer's keys in the
// identity store, or refuses a zero consent.
func m3b11fResolving(t *testing.T, cmd Command) Command {
	t.Helper()
	provider := func(open providerOpener) providerOpener {
		return func(m *config.InstanceMetadata, src roleSource) (planck.Provider, error) {
			p, err := open(m, src)
			if err != nil {
				return nil, err
			}
			if _, err := src.credential(); err != nil {
				return nil, err
			}
			return p, nil
		}
	}
	switch c := cmd.(type) {
	case *connectCommand:
		c.openProvider = provider(c.openProvider)
	case *redeployCommand:
		c.openProvider = provider(c.openProvider)
	case *kernelDeployCommand:
		c.deployer.openProvider = provider(c.deployer.openProvider)
	case *aiDeployCommand:
		c.deployer.openProvider = provider(c.deployer.openProvider)
	case *buildCommand:
		c.openProvider = provider(c.openProvider)
	case *storageDeployCommand:
		c.deployer.openProvider = provider(c.deployer.openProvider)
		open := c.openBucketGrants
		c.openBucketGrants = func(ctx context.Context, env *Env, m *config.InstanceMetadata, src roleSource) (bucketGrants, error) {
			g, err := open(ctx, env, m, src)
			if err != nil {
				return nil, err
			}
			if _, err := src.credential(); err != nil {
				return nil, err
			}
			return g, nil
		}
	default:
		t.Fatalf("%T has no provider seam here", cmd)
	}
	return cmd
}

// m3b11fOpened is what of Google a row's fakes had opened: the provider and
// the bucket's IAM.
type m3b11fOpened struct{ provider, grants int }

// m3b11fOpens is row's fakes' opens now.
func m3b11fOpens(row planCommand) m3b11fOpened {
	grants, _, _ := row.fakes.grants.counts()
	return m3b11fOpened{row.fakes.opened, grants}
}

// Fix round 1, C-1: connect's first deploy, redeploy, kernel deploy, storage
// deploy over a recorded bucket, ai deploy and build, each in a terminal answered no,
// on fallback 3 and on the certificate route, with the instance's reader
// verified and granted neither the registry nor the bucket, so every plan
// read of Google is unread, each provider and bucket IAM open resolving its
// role source as the shipped openers do (m3b11fResolving): when the answer
// is read, and when the command has returned, no provider and no bucket IAM
// was opened, the installer's key was never reached as the writer
// (installerKeyRead), and the identity store saw no call for the writer,
// nor the federation a request of it. And each one's --confirm of a stale
// digest is refused plan_changed having opened none of them either: no
// consent stood for --confirm's before its comparison.
func TestM3b11UnreadPlansOpenNothingOfTheWriterBeforeConsent(t *testing.T) {
	fakeDeployDefaults(t)
	for _, tc := range m3b11fUnreadRows {
		for _, route := range []m3b8dRoute{m3b8dFallback, m3b8dCertificate} {
			t.Run(fmt.Sprintf("%s, %s, answered no", tc.name, route), func(t *testing.T) {
				row := planCommandNamed(t, tc.name, tc.shape)
				fx := m3b8dInstance(t, row, route)
				m3b11fUnread(t, fx)
				keys := m3b8dCountKeys(t)
				var atAnswer m3b11fOpened
				run := m3b8dAsk(t, fx, keys, m3b11fResolving(t, m3b8dCommand(t, row)), row.args, "n\n", func() { atAnswer = m3b11fOpens(row) })
				if !run.read || !run.atAnswer.asked {
					t.Fatalf("%s was never asked (its stdin read %t); it returned %s", tc.name, run.read, m3b8dSaid(fx.dir, run.err))
				}
				if atAnswer != (m3b11fOpened{}) || !run.atAnswer.none() {
					t.Errorf("%s, when its answer was read, had opened the provider %d times and the bucket's IAM %d times, and reached its writer %+v; want none",
						tc.name, atAnswer.provider, atAnswer.grants, run.atAnswer)
				}
				if end := m3b11fOpens(row); end != (m3b11fOpened{}) || !run.end.none() {
					t.Errorf("%s, answered no, opened the provider %d times and the bucket's IAM %d times, and reached its writer %+v; want none",
						tc.name, end.provider, end.grants, run.end)
				}
			})
		}
		t.Run(tc.name+", --confirm of a stale digest", func(t *testing.T) {
			row := planCommandNamed(t, tc.name, tc.shape)
			fx := m3b8dInstance(t, row, m3b8dFallback)
			m3b11fUnread(t, fx)
			keys := m3b8dCountKeys(t)
			run := m3b8dScript(t, fx, keys, m3b11fResolving(t, m3b8dCommand(t, row, "--confirm", zeroDigest)), row.args)
			if run.err == nil || kindOf(classified(run.err)) != kindPlanChanged {
				t.Errorf("%s --confirm of a stale digest = %s; want plan_changed", tc.name, m3b8dSaid(fx.dir, run.err))
			}
			if got := m3b11fOpens(row); got != (m3b11fOpened{}) || !run.end.none() {
				t.Errorf("%s --confirm of a stale digest opened the provider %d times and the bucket's IAM %d times, and reached its writer %+v; want none",
					tc.name, got.provider, got.grants, run.end)
			}
		})
	}
}

// Fix round 1, C-1: planGoogleFor's contract. The writer handed no consent,
// and the reader handed any, are refused, internal, each in its own words;
// the reader's decision and an unread one carry no consent; and planConsent
// gives the writer's consent where the writer reads, under --yes and on the
// summary path after its yes, and none for the reader in any mode, nor for
// the writer under --plan or --confirm, before whose comparison no consent
// may exist.
func TestM3b11PlanGoogleForChecksItsConsent(t *testing.T) {
	dir, meta := m3b9aRecord(t, config.RouteGoogleMadeKey)
	useCertificateSeams(t, kubetest.NewFederation(t))
	ungranted := *meta
	reader := *meta.Reader
	reader.Repository, reader.Bucket = "", ""
	ungranted.Reader = &reader
	given := []devicekey.ConsentKind{devicekey.ConsentConfirmed, devicekey.ConsentAnswered, devicekey.ConsentYes}
	for _, res := range []readerResource{resourceRepository, resourceBucket} {
		if g, err := planGoogleFor(dir, meta, kube.Writer, roleConsent{}, res); !errors.Is(err, errPlanGoogleNoConsent) || kindOf(classified(err)) != kindInternal || g.who != 0 {
			t.Errorf("planGoogleFor as the writer with no consent = %+v, %s; want refused, internal", g, m3b9dSaid(err))
		}
		for _, k := range given {
			c := devicekey.GiveConsent(k)
			for _, m := range []*config.InstanceMetadata{meta, &ungranted} {
				if g, err := planGoogleFor(dir, m, kube.Reader, c, res); !errors.Is(err, errPlanGoogleReaderConsent) || kindOf(classified(err)) != kindInternal || g.who != 0 {
					t.Errorf("planGoogleFor as the reader with consent %d = %+v, %s; want refused, internal", k, g, m3b9dSaid(err))
				}
			}
			if g, err := planGoogleFor(dir, meta, kube.Writer, c, res); err != nil || g.who != googleWriter || g.consent.Kind() != k {
				t.Errorf("planGoogleFor as the writer with consent %d = %+v, %s; want the writer, with it", k, g, m3b9dSaid(err))
			}
		}
		if g, err := planGoogleFor(dir, meta, kube.Reader, roleConsent{}, res); err != nil || g.who != googleReader || g.consent.Given() {
			t.Errorf("planGoogleFor of a granted reader = %+v, %s; want the reader, with no consent", g, m3b9dSaid(err))
		}
		if g, err := planGoogleFor(dir, &ungranted, kube.Reader, roleConsent{}, res); err != nil || !g.unread() || g.consent.Given() {
			t.Errorf("planGoogleFor of a reader not granted the resource = %+v, %s; want it unread, with no consent", g, m3b9dSaid(err))
		}
	}

	for _, tc := range []struct {
		m    consentMode
		as   kube.Identity
		want devicekey.ConsentKind
	}{
		{consentYes, kube.Writer, devicekey.ConsentYes},
		{consentAsk, kube.Writer, devicekey.ConsentAnswered},
		{consentConfirm, kube.Writer, 0},
		{consentPlan, kube.Writer, 0},
		{consentYes, kube.Reader, 0},
		{consentAsk, kube.Reader, 0},
		{consentConfirm, kube.Reader, 0},
		{consentPlan, kube.Reader, 0},
	} {
		if got := planConsent(tc.m, tc.as); got.Kind() != tc.want || got.Given() != (tc.want != 0) {
			t.Errorf("planConsent(mode %d, %s) = consent %d; want %d", tc.m, tc.as, got.Kind(), tc.want)
		}
	}
}
