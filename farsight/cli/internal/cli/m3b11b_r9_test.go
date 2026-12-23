package cli

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/planck"
)

// ADR 0024 M3b.11, builder B, test 1's plan subtests (R9, 1 to 8): every
// Google read a plan makes before consent presents the reader, never the
// installer's key. TestInstallerMintedReadsPresentTheReader runs them
// (m3b11R9Plans). No failure message here quotes a path, an email, a key or
// a drawn ID.

// m3b11bOpen is one open a plan made of the provider or of the bucket's
// IAM: which, and the role source's kind, identity and consent.
type m3b11bOpen struct {
	what    string
	kind    roleSourceKind
	id      kube.Identity
	consent devicekey.ConsentKind
}

func (o m3b11bOpen) String() string {
	return fmt.Sprintf("%s(%s/%s/%d)", o.what, o.kind, o.id, o.consent)
}

// m3b11bOpener records every open of a command's provider seam and of its
// bucket IAM seam (m3b11Opener of the spec).
type m3b11bOpener struct {
	mu   sync.Mutex
	seen []m3b11bOpen
}

func (o *m3b11bOpener) add(what string, src roleSource) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.seen = append(o.seen, m3b11bOpen{what, src.Kind(), src.Identity(), src.Consent().Kind()})
}

func (o *m3b11bOpener) got() []m3b11bOpen {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.seen)
}

// provider wraps a provider seam.
func (o *m3b11bOpener) provider(open providerOpener) providerOpener {
	return func(meta *config.InstanceMetadata, src roleSource) (planck.Provider, error) {
		o.add("provider", src)
		return open(meta, src)
	}
}

// wire wraps cmd's provider seam, and storage deploy's bucket IAM seam.
func (o *m3b11bOpener) wire(t *testing.T, cmd Command) {
	t.Helper()
	switch c := cmd.(type) {
	case *connectCommand:
		c.openProvider = o.provider(c.openProvider)
	case *redeployCommand:
		c.openProvider = o.provider(c.openProvider)
	case *kernelDeployCommand:
		c.deployer.openProvider = o.provider(c.deployer.openProvider)
	case *storageDeployCommand:
		c.deployer.openProvider = o.provider(c.deployer.openProvider)
		grants := c.openBucketGrants
		c.openBucketGrants = func(ctx context.Context, env *Env, meta *config.InstanceMetadata, src roleSource) (bucketGrants, error) {
			o.add("grants", src)
			return grants(ctx, env, meta, src)
		}
	case *aiDeployCommand:
		c.deployer.openProvider = o.provider(c.deployer.openProvider)
	case *buildCommand:
		c.openProvider = o.provider(c.openProvider)
	case *runCommand:
		c.openProvider = o.provider(c.openProvider)
	default:
		t.Fatalf("test: %T has no provider seam", cmd)
	}
}

// m3b11bPlanRun is one plan run of test 1: its error, what it printed, the
// opens, the row's fakes, how many times the installer's key was read, and
// whether credentials.yaml was.
type m3b11bPlanRun struct {
	err         error
	out         []byte
	opens       []m3b11bOpen
	fakes       *planFakes
	keyReads    int64
	credentials bool
	number      int64
}

// m3b11bRunPlan runs row's command with extra on rec's record: on the
// Google-made-key route writeInstance's (planFixture), its uploaded-key
// reader granted the registry and the bucket; on the certificate route
// r5PlanFixture's, its reader granted them (recordGrantedResources).
func m3b11bRunPlan(t *testing.T, rec m3b11R9Record, row planCommand, extra ...string) m3b11bPlanRun {
	t.Helper()
	var dir config.Dir
	if rec == m3b11R9GoogleMadeKey {
		_, dir = planFixture(t, row)
	} else {
		fx := r5PlanFixture(t, row)
		m3b10cRecordEdit(t, fx.dir, writeName, recordGrantedResources)
		dir = fx.dir
		forgetRoleCredentials()
	}
	meta, err := dir.LoadInstanceMetadata(writeName)
	if err != nil {
		stepFailed(t, "dir.LoadInstanceMetadata", err)
	}
	number, err := recordedProjectNumber(meta)
	if err != nil || number == 0 {
		t.Fatalf("guard: the record holds no project number (%v)", err)
	}
	var keyReads atomic.Int64
	prev := installerKeyRead
	installerKeyRead = func(clusterRef) { keyReads.Add(1) }
	t.Cleanup(func() { installerKeyRead = prev })
	cmd := withFlags(t, row.cmd(), append(slices.Clone(row.flags), extra...)...)
	opener := &m3b11bOpener{}
	opener.wire(t, cmd)
	reads := observeConfigReads(t)
	env, out, _ := testEnvBoth(dir, output.ModeJSON)
	err = cmd.Run(t.Context(), env, row.args)
	return m3b11bPlanRun{err: err, out: out.Bytes(), opens: opener.got(), fakes: row.fakes, keyReads: keyReads.Load(),
		credentials: slices.Contains(reads(), installerKeyPath(dir, writeName)), number: number}
}

// readerOnly fails t unless run opened something, every open the reader's
// plan read with no consent, read the installer's key nowhere and never
// read credentials.yaml.
func (run m3b11bPlanRun) readerOnly(t *testing.T, what string) {
	t.Helper()
	if len(run.opens) == 0 {
		t.Errorf("%s opened nothing of Google", what)
	}
	for _, o := range run.opens {
		if o.kind != sourcePlan || o.id != kube.Reader || o.consent != 0 {
			t.Errorf("%s opened %v; want the reader's plan reads alone", what, run.opens)
			break
		}
	}
	if run.keyReads != 0 || run.credentials {
		t.Errorf("%s read the installer's key %d times, credentials.yaml %t", what, run.keyReads, run.credentials)
	}
	if f := run.fakes; f != nil && (f.writers != 0 || slices.Contains(f.provider.grantCalls, "ProjectNumber")) {
		t.Errorf("%s asked for the writer %d times, or the provider for the project's number (%v)", what, f.writers, f.provider.grantCalls)
	}
}

// m3b11bPlanCase is one of test 1's plan subtests: its number and name,
// the plan row, the answer it runs with, and what it checks beyond
// readerOnly.
type m3b11bPlanCase struct {
	name   string
	row    func(t *testing.T) planCommand
	extra  []string
	checks func(t *testing.T, what string, run m3b11bPlanRun)
}

// m3b11bLookedUp fails t unless the plan looked the registry up.
func m3b11bLookedUp(t *testing.T, what string, run m3b11bPlanRun) {
	t.Helper()
	if run.err != nil {
		t.Fatalf("%s = %s", what, m3b9dSaid(run.err))
	}
	if len(run.fakes.builder.resolved) == 0 {
		t.Errorf("%s looked nothing up in the registry", what)
	}
}

// m3b11bReadThePolicy fails t unless the plan read the repository's IAM
// policy, and nothing else of the provider.
func m3b11bReadThePolicy(t *testing.T, what string, run m3b11bPlanRun) {
	t.Helper()
	if !slices.Equal(run.fakes.provider.grantCalls, []string{"RegistryGrant"}) {
		t.Errorf("%s asked the provider %v; want the repository's policy alone", what, run.fakes.provider.grantCalls)
	}
}

// m3b11bNumbered fails t unless grant names both principals by number.
func m3b11bNumberedGrant(t *testing.T, what string, g plan.GrantFact, number int64) {
	t.Helper()
	seg := "principal://iam.googleapis.com/projects/" + strconv.FormatInt(number, 10) + "/"
	if !strings.HasPrefix(g.Principal, seg) || !strings.HasPrefix(g.SharedPrincipal, seg) {
		t.Errorf("%s's %s grant does not name its principals by the recorded number", what, g.Name)
	}
}

func m3b11bPlanCases() []m3b11bPlanCase {
	named := func(name, shape string) func(t *testing.T) planCommand {
		return func(t *testing.T) planCommand { return planCommandNamed(t, name, shape) }
	}
	plan := func(t *testing.T, what string, run m3b11bPlanRun) plan.Bound {
		t.Helper()
		if run.err != nil {
			t.Fatalf("%s = %s", what, m3b9dSaid(run.err))
		}
		return decodedBound(t, printedDocument(t, run.out))
	}
	return []m3b11bPlanCase{
		{"1 connect resume's registry lookups", named("connect", "resume"), []string{"--plan"}, m3b11bLookedUp},
		{"2 redeploy's registry lookups", named("redeploy", "the carried images"), []string{"--plan"}, m3b11bLookedUp},
		{"3 kernel deploy's registry lookups", named("kernel deploy", "the carried image"), []string{"--plan"}, m3b11bLookedUp},
		{"4 storage deploy's registry lookups", named("storage deploy", "the recorded bucket"), []string{"--plan"}, m3b11bLookedUp},
		{"4 ai deploy's registry lookups", named("ai deploy", "a first deploy"), []string{"--plan"}, m3b11bLookedUp},
		{"5 build's push-grant policy", named("build", "a named builder"), []string{"--plan"}, func(t *testing.T, what string, run m3b11bPlanRun) {
			plan(t, what, run)
			m3b11bReadThePolicy(t, what, run)
		}},
		{"6 run's deploy plan's push-grant policy", func(t *testing.T) planCommand { return runDeployRowNamed(t, "deploy into a metered namespace") },
			[]string{"--confirm", zeroDigest}, func(t *testing.T, what string, run m3b11bPlanRun) {
				if kindOf(classified(run.err)) != kindPlanChanged {
					t.Fatalf("%s = %s; want plan_changed, the deploy plan computed", what, m3b9dSaid(run.err))
				}
				m3b11bReadThePolicy(t, what, run)
			}},
		{"7 the project number", named("build", "a named builder"), []string{"--plan"}, func(t *testing.T, what string, run m3b11bPlanRun) {
			m3b11bNumberedGrant(t, what, grantAfterImage(t, plan(t, what, run)), run.number)
		}},
		{"7 the project number of storage deploy", named("storage deploy", "the recorded bucket"), []string{"--plan"}, func(t *testing.T, what string, run m3b11bPlanRun) {
			g, _ := bucketGrantOf(plan(t, what, run))
			m3b11bNumberedGrant(t, what, g, run.number)
		}},
		{"8 storage deploy's bucket labels and policy", named("storage deploy", "the recorded bucket"), []string{"--plan"}, func(t *testing.T, what string, run m3b11bPlanRun) {
			plan(t, what, run)
			if !slices.ContainsFunc(run.opens, func(o m3b11bOpen) bool { return o.what == "grants" }) || run.fakes.grants == nil || run.fakes.grants.reads == 0 {
				t.Errorf("%s read nothing of the bucket's policy: %v", what, run.opens)
			}
		}},
	}
}

// m3b11R9Plans is test 1's plan subtests (R9, 1 to 8), each on the two
// records, under --plan (run's deploy plan under --confirm of another
// digest, which computes it before the comparison); and, on the certificate
// route, the plan's role source resolved, for real, against a loopback
// federation: the token it mints impersonates the reader's account alone,
// for Artifact Registry's scopes.
func m3b11R9Plans(t *testing.T) {
	for _, c := range m3b11bPlanCases() {
		for _, rec := range []m3b11R9Record{m3b11R9GoogleMadeKey, m3b11R9Certificate} {
			t.Run(c.name+"; "+string(rec), func(t *testing.T) {
				row := c.row(t)
				run := m3b11bRunPlan(t, rec, row, c.extra...)
				what := c.name + " on " + string(rec)
				c.checks(t, what, run)
				run.readerOnly(t, what)
			})
		}
	}

	t.Run("the plan's source resolved on the certificate route", func(t *testing.T) {
		fake := kubetest.NewFederation(t)
		dir := config.Dir(t.TempDir())
		registeredInstance(t, dir, prodName)
		var f *certificateFixture
		m3b10cRecordEdit(t, dir, prodName, func(m *config.InstanceMetadata) {
			m.Project = "proj-test1"
			f = setTestRoutes(t, dir, m, testRoutes{Writer: config.RouteCertificate, Reader: config.RouteCertificate, Granted: true, Fed: fake})
		})
		useCertificateSeams(t, fake)
		meta, err := dir.LoadInstanceMetadata(prodName)
		if err != nil {
			stepFailed(t, "dir.LoadInstanceMetadata", err)
		}
		src, err := planSource(dir, meta)
		if err != nil {
			t.Fatalf("planSource: %s", m3b9dSaid(err))
		}
		if src.Identity() != kube.Reader || src.Kind() != sourcePlan {
			t.Errorf("the plan's source presents %q as %s; want the reader", src.Identity(), src.Kind())
		}
		rt, err := src.tokens()
		if err != nil {
			t.Fatalf("the plan's source did not resolve: %s", m3b9dSaid(err))
		}
		if _, _, err := rt.Token(t.Context()); err != nil {
			t.Fatalf("the reader's token was not minted: %s", m3b9dSaid(err))
		}
		minted := fake.ServiceAccountTokens()
		if len(minted) == 0 {
			t.Fatal("no service-account token was minted")
		}
		for _, sa := range minted {
			if sa.Email != f.ReaderEmail || !slices.Equal(sa.Scopes, kube.ScopesRegistry.List()) {
				t.Errorf("a token impersonated another account than the reader's, or for other scopes than Artifact Registry's (%d scopes)", len(sa.Scopes))
			}
		}
	})
}
