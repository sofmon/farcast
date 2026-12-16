package cli

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
)

// ADR 0024 M3b.11, builder B, test 8 (E5): a plan's Google reads made once
// consent was given before the plan was computed (--yes, and an interactive
// run's summary path after its yes) are the writer's, with the run's
// consent, never the plan's source. No failure message here quotes a path,
// an email, a key or a drawn ID.

// m3b11bWriterOnly fails t unless every provider open and every open of the
// bucket's IAM in calls was the writer's, with consent, and there was at
// least one.
func m3b11bWriterOnly(t *testing.T, what string, calls []m3b9dCall, consent devicekey.ConsentKind) {
	t.Helper()
	n := 0
	for _, c := range calls {
		if c.what != "open" && c.what != "grants" {
			continue
		}
		n++
		if c.source.kind != sourceWriter || c.source.consent != consent {
			t.Errorf("%s: %s was opened as %s; want the writer with consent %d (%v)", what, c.what, c.source, consent, calls)
		}
	}
	if n == 0 {
		t.Errorf("%s opened nothing of Google: %v", what, calls)
	}
}

// Test 8 (E5): under --yes every command that plans Google reads opens the
// provider and the bucket's IAM as the writer, with --yes's consent, for
// its plan's reads as for its writes, never as the plan's source: connect's
// first deploy and resume, redeploy, kernel deploy, storage deploy (a
// recorded bucket and a first deploy), build and run. On the summary path
// (no reader route), answered yes, kernel deploy and storage deploy open
// them as the writer with the terminal's yes. Each on a record that names a
// registry, and one that names none where the command deploys one.
func TestM3b11PlansReadGoogleAsTheWriterAfterConsent(t *testing.T) {
	for _, s := range m3b9dSubjects() {
		for _, registry := range []bool{true, false} {
			type row struct {
				mode        string
				interactive bool
				out         output.Mode
				flags       []string
				consent     devicekey.ConsentKind
			}
			var rows []row
			if !s.noYes {
				rows = append(rows, row{"--yes", false, output.ModeJSON, []string{"--yes"}, devicekey.ConsentYes})
			}
			if s.summary {
				rows = append(rows, row{"answered yes", true, output.ModeHuman, nil, devicekey.ConsentAnswered})
			}
			for _, r := range rows {
				what := fmt.Sprintf("%s, a registry recorded %t, %s", s.name, registry, r.mode)
				t.Run(what, func(t *testing.T) {
					run := s.fixture(t, registry)
					var in func(*m3b9dJournal) io.Reader
					if r.interactive {
						in = m3b9dAnswering("y\ny\ny\ny\n")
					}
					got := run(t, r.interactive, in, r.out, append(slices.Clone(s.flags), r.flags...)...)
					if got.err != nil {
						t.Fatalf("%s = %s\n%s", what, m3b9dSaid(got.err), printable(got.stderr))
					}
					m3b11bWriterOnly(t, what, got.calls, r.consent)
				})
			}
		}
	}

	t.Run("build --yes", func(t *testing.T) {
		dir := config.Dir(t.TempDir())
		meteringInstance(t, dir, "p42")
		grantedReader(t, dir, "p42")
		m3b11bNumbered(t, dir, "p42", strconv.FormatInt(fixtureProjectNumber, 10))
		fj := &fakeJobs{result: succeeded("sha256:" + strings.Repeat("c", 64)), accounts: fixtureAccounts()}
		c := withFlags(t, &buildCommand{}, "--repo", "https://github.com/example/repo.git", "--app", "api", "--builder-image", builderDigest, "--yes")
		c.newCluster = func(clusterRef) (jobWaiter, error) { return fj, nil }
		c.newPlanReader = func(clusterRef) (buildPlanReader, error) {
			return nil, fmt.Errorf("test: build --yes opened the plan's reader")
		}
		c.newBuilder = func(func(string)) imageBuilder { return &fakeBuilder{} }
		log := &m3b9aOpens{}
		c.openProvider = log.wrap(providerOf(&fakeProvider{}))
		env, _, errb := testEnvBoth(dir, output.ModeJSON)
		if err := c.Run(context.Background(), env, []string{"p42"}); err != nil {
			t.Fatalf("build --yes = %s\n%s", m3b9dSaid(err), printable(errb.String()))
		}
		if got, want := log.got(), []m3b9aOpen{{sourceWriter, devicekey.ConsentYes}}; !slices.Equal(got, want) {
			t.Errorf("build --yes opened the provider as %v; want %v", got, want)
		}
	})
	t.Run("run --yes", func(t *testing.T) {
		r := newStageRig(t, metering)
		log := &m3b9aOpens{}
		c := r.cmd("--yes")
		c.openProvider = log.wrap(c.openProvider)
		env, _, errb := testEnvBoth(r.dir, output.ModeHuman)
		if err := c.Run(t.Context(), env, stageArgs); err != nil {
			t.Fatalf("run --yes = %s\n%s", m3b9dSaid(err), printable(errb.String()))
		}
		got := log.got()
		if len(got) == 0 || slices.ContainsFunc(got, func(o m3b9aOpen) bool { return o != m3b9aOpen{sourceWriter, devicekey.ConsentYes} }) {
			t.Errorf("run --yes opened the provider as %v; want the writer with --yes's consent alone", got)
		}
	})
}

// planGoogleFor's unit (E4, E5): the writer, with the consent handed, when
// the plan's cluster reads are the writer's, whatever the reader's state;
// otherwise the reader where readerMayRead says it may read the resource,
// and unread, with its state, where it may not.
func TestM3b11PlanGoogleFor(t *testing.T) {
	dir, meta := m3b9aRecord(t, config.RouteGoogleMadeKey)
	useCertificateSeams(t, kubetest.NewFederation(t))
	yes := writerConsent(consentYes, true)
	for _, res := range []readerResource{resourceRepository, resourceBucket} {
		g, err := planGoogleFor(dir, meta, kube.Writer, yes, res)
		if err != nil || g.who != googleWriter || g.consent.Kind() != devicekey.ConsentYes {
			t.Errorf("planGoogleFor as the writer = %+v, %s; want the writer with --yes's consent", g, m3b9dSaid(err))
		}
		g, err = planGoogleFor(dir, meta, kube.Reader, roleConsent{}, res)
		if err != nil || g.who != googleReader || g.consent.Given() {
			t.Errorf("planGoogleFor of a granted reader = %+v, %s; want the reader, with no consent", g, m3b9dSaid(err))
		}
	}
	ungranted := *meta
	reader := *meta.Reader
	reader.Repository, reader.Bucket = "", ""
	ungranted.Reader = &reader
	for _, res := range []readerResource{resourceRepository, resourceBucket} {
		g, err := planGoogleFor(dir, &ungranted, kube.Reader, roleConsent{}, res)
		if err != nil || !g.unread() || !strings.HasPrefix(g.state, stateGrantedNotOn) {
			t.Errorf("planGoogleFor of a reader not granted the resource = %+v, %s; want it unread, granted but not on it", g, m3b9dSaid(err))
		}
		g, err = planGoogleFor(dir, &ungranted, kube.Writer, yes, res)
		if err != nil || g.who != googleWriter {
			t.Errorf("planGoogleFor as the writer, the reader not granted = %+v, %s; want the writer", g, m3b9dSaid(err))
		}
	}
	none := *meta
	none.Identity = &config.Identity{Roles: []config.DeviceRole{
		{Role: config.RoleWriter, Route: config.RouteGoogleMadeKey}, {Role: config.RoleReader, Route: config.RouteNone},
	}}
	if g, err := planGoogleFor(dir, &none, kube.Reader, roleConsent{}, resourceRepository); err != nil || !g.unread() || g.state != readerNone {
		t.Errorf("planGoogleFor with no reader route = %+v, %s; want it unread, none", g, m3b9dSaid(err))
	}
	if _, err := (planGoogle{}).source(dir, meta); err == nil || kindOf(classified(err)) != kindInternal {
		t.Errorf("the zero planGoogle's source = %s; want a refusal, internal", m3b9dSaid(err))
	}
	if _, err := (planGoogle{who: googleUnread}).storageSource(dir, meta); err == nil || kindOf(classified(err)) != kindInternal {
		t.Errorf("an unread planGoogle's storage source = %s; want a refusal, internal", m3b9dSaid(err))
	}
}
