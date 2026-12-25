package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/planck"
)

// install from the paste (ADR 0024 M3b.14, builder C): the shared fixtures
// of install's tests, the tests kept from before M3b.14 moved onto a pending
// install resumed with --coordinates --yes, and T-C12 to T-C16. Failures
// name fields and counts, never a drawn ID, an email or the project's
// number.

// m3b14cProject is the project the install tests' pending installs are in.
const m3b14cProject = "proj-test1"

// m3b14cEntry is a pending install a test made: the entry, and on the
// certificate route the identities Enrol made, the reader's first; and the
// emails of the three accounts it drew.
type m3b14cEntry struct {
	p                                   *config.Pending
	ids                                 []devicekey.Identity
	readerEmail, writerEmail, nodeEmail string
}

// m3b14cPending makes name's pending install in dir, for provider, on route
// at state: its IDs drawn by drawInstall, and its plan key; its number
// testProjectNumber from coordinates_received on. On the certificate route its keys are enrolled in
// its pending store, and, with fed, fed is told what its setup's paste
// would have made: each role's provider, holding the role's anchor, each
// role bound to its own account, and the reader's pool viewer grant; at
// verified both enrolment windows are closed. On fallback 3 at verified a
// key of the drawn writer's (serviceAccountKeyJSON) is staged.
func m3b14cPending(t *testing.T, dir config.Dir, name, provider string, route config.Route, state config.PendingState, fed *kubetest.Federation) m3b14cEntry {
	t.Helper()
	draw, err := drawInstall(rand.Reader, route)
	if err != nil {
		stepFailed(t, "drawInstall", err)
	}
	key, err := config.NewPlanKey(rand.Reader)
	if err != nil {
		stepFailed(t, "config.NewPlanKey", err)
	}
	p := &config.Pending{Kind: config.PendingInstall, Name: name, Provider: provider, Project: m3b14cProject, Region: "us-central1",
		CostLimit: config.CostLimit{Amount: 50, Currency: "USD", Period: "monthly"},
		CreatedAt: time.Now().UTC().Truncate(time.Second), State: state, Draw: draw, Route: route, PlanKey: key}
	if state == config.PendingCoordinatesReceived || state == config.PendingVerified {
		p.ProjectNumber = testProjectNumber
	}
	if err := dir.CreatePending(name, p); err != nil {
		stepFailed(t, "dir.CreatePending", err)
	}
	e := entryOf(t, p)
	switch route {
	case config.RouteCertificate:
		idDir, err := dir.PendingIdentityDir(name)
		if err != nil {
			stepFailed(t, "dir.PendingIdentityDir", err)
		}
		store, ids, err := devicekey.Enrol(rand.Reader, idDir, []devicekey.Role{devicekey.Reader, devicekey.Writer}, time.Now())
		if err != nil {
			stepFailed(t, "devicekey.Enrol", err)
		}
		e.ids = ids
		if fed != nil {
			m3b14cPaste(fed, e)
		}
		if state == config.PendingVerified {
			for _, r := range []devicekey.Role{devicekey.Reader, devicekey.Writer} {
				if err := store.EnrolmentVerified(r); err != nil {
					stepFailed(t, "store.EnrolmentVerified", err)
				}
			}
		}
	case config.RouteGoogleMadeKey:
		if state == config.PendingVerified {
			if err := dir.SavePendingCredentials(name, &config.InstanceCredentials{Provider: provider,
				ServiceAccountKey: string(serviceAccountKeyJSON(t, e.writerEmail))}); err != nil {
				stepFailed(t, "dir.SavePendingCredentials", err)
			}
		}
	}
	return e
}

// entryOf is p as an m3b14cEntry with no identities: p and the emails of
// the three accounts it drew.
func entryOf(t *testing.T, p *config.Pending) m3b14cEntry {
	t.Helper()
	e := m3b14cEntry{p: p}
	for _, a := range []struct {
		id string
		to *string
	}{{p.Draw.ReaderAccount, &e.readerEmail}, {p.Draw.WriterAccount, &e.writerEmail}, {p.Draw.NodeAccount, &e.nodeEmail}} {
		email, err := config.ServiceAccountEmail(a.id, p.Project)
		if err != nil {
			stepFailed(t, "config.ServiceAccountEmail", err)
		}
		*a.to = email
	}
	return e
}

// m3b14cPaste tells fed what a paste of e's setup makes: each role's
// provider in e's pool, holding the role's anchor, each role bound to its
// own account, and the reader's pool viewer grant.
func m3b14cPaste(fed *kubetest.Federation, e m3b14cEntry) {
	fed.AddProvider(testProjectNumber, e.p.Draw.Pool, e.p.Draw.ReaderProvider, e.ids[0].AnchorDER(), e.ids[0].ID().Hex())
	fed.AddProvider(testProjectNumber, e.p.Draw.Pool, e.p.Draw.WriterProvider, e.ids[1].AnchorDER(), e.ids[1].ID().Hex())
	fed.Bind(e.ids[0].ID().Hex(), e.readerEmail)
	fed.Bind(e.ids[1].ID().Hex(), e.writerEmail)
	fed.GrantPoolViewer(e.readerEmail)
}

// pendingAtVerified is name's pending install on route brought to verified
// without gcloudtest (§5): m3b14cPending at verified.
func pendingAtVerified(t *testing.T, dir config.Dir, name, provider string, route config.Route, fed *kubetest.Federation) m3b14cEntry {
	t.Helper()
	return m3b14cPending(t, dir, name, provider, route, config.PendingVerified, fed)
}

// m3b14cValues is every value of e no output but the setup may hold: the
// drawn IDs, the three emails, the role IDs, the project's number, and the
// plan key, which the setup does not hold either.
func m3b14cValues(e m3b14cEntry) []string {
	out := []string{testProjectNumber, e.readerEmail, e.writerEmail, e.nodeEmail}
	for _, v := range []string{string(e.p.PlanKey), e.p.Draw.Pool, e.p.Draw.ReaderProvider, e.p.Draw.WriterProvider, e.p.Draw.ReaderAccount,
		e.p.Draw.WriterAccount, e.p.Draw.NodeAccount, e.p.Draw.ConditionTitle} {
		if v != "" {
			out = append(out, v)
		}
	}
	for _, id := range e.ids {
		out = append(out, id.ID().Hex())
	}
	return out
}

// quotesNoneOf fails t, naming what and the count, when s holds any of
// values; it never quotes one.
func quotesNoneOf(t *testing.T, what, s string, values []string) {
	t.Helper()
	n := 0
	for _, v := range values {
		if v != "" && strings.Contains(s, v) {
			n++
		}
	}
	if n != 0 {
		t.Errorf("%s holds %d of the values it must not name", what, n)
	}
}

// installEnvAt is an environment of dir in mode, stdin in (empty when
// nil), with its own stdout and stderr.
func installEnvAt(dir config.Dir, mode output.Mode, in io.Reader) (*Env, *bytes.Buffer, *bytes.Buffer) {
	if in == nil {
		in = strings.NewReader("")
	}
	var out, errb bytes.Buffer
	return &Env{
		Out: &out, Err: &errb, In: in,
		Printer:   &output.Printer{Mode: mode, Out: &out, Err: &errb},
		Config:    &config.Config{},
		ConfigDir: dir,
	}, &out, &errb
}

// countEnrols makes enrolDevice count its calls for the rest of the test,
// making the keys as devicekey.Enrol does, and returns the count.
func countEnrols(t *testing.T) func() int {
	t.Helper()
	var n atomic.Int64
	prev := enrolDevice
	enrolDevice = func(rnd io.Reader, dir string, roles []devicekey.Role, now time.Time) (*devicekey.Store, []devicekey.Identity, error) {
		n.Add(1)
		return prev(rnd, dir, roles, now)
	}
	t.Cleanup(func() { enrolDevice = prev })
	return func() int { return int(n.Load()) }
}

// errSettleEnded is what endSettle's clock's sleep answers.
var errSettleEnded = errors.New("test: the settle clock ended")

// endSettle makes install's verification end at its first refusal for the
// rest of the test: its clock's sleep fails at once.
func endSettle(t *testing.T) {
	t.Helper()
	prev := installSettleClock
	installSettleClock = func() settleClock {
		return settleClock{now: time.Now, sleep: func(context.Context, time.Duration) error { return errSettleEnded }}
	}
	t.Cleanup(func() { installSettleClock = prev })
}

// releaseFIFO opens path for writing without blocking and closes it, so a
// reader blocked on the FIFO there returns.
func releaseFIFO(path string) {
	if w, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
		_ = w.Close()
	}
}

// certificateResume is a certificate-route install's pending entry of name
// at verified in a fresh config directory, its paste told to a federation
// fake the certificate route's seams exchange through, and fp registered as
// its provider; the identity seam's log; and a run of 'install --name name
// --coordinates <the number> --yes' in mode, edit applied to the command
// first.
type certificateResume struct {
	dir   config.Dir
	fed   *kubetest.Federation
	log   *identityLog
	e     m3b14cEntry
	prov  string
	out   *bytes.Buffer
	errb  *bytes.Buffer
	err   error
	ranAt time.Time
}

func resumeAtVerified(t *testing.T, name string, fp planck.Provider, mode output.Mode, edit func(*installCommand)) certificateResume {
	t.Helper()
	r := certificateResume{dir: config.Dir(filepath.Join(t.TempDir(), "cfg")), fed: kubetest.NewFederation(t)}
	r.log = useCertificateSeams(t, r.fed)
	r.prov = registerProvider(t, fp)
	r.e = pendingAtVerified(t, r.dir, name, r.prov, config.RouteCertificate, r.fed)
	var env *Env
	env, r.out, r.errb = installEnvAt(r.dir, mode, nil)
	cmd := &installCommand{name: name, coordinates: testProjectNumber, assumeYes: true}
	if edit != nil {
		edit(cmd)
	}
	r.ranAt = time.Now().UTC().Truncate(time.Second)
	r.err = cmd.Run(t.Context(), env, nil)
	return r
}

// pendingGone fails t unless name has no pending entry in dir.
func pendingGone(t *testing.T, dir config.Dir, name string) {
	t.Helper()
	if _, err := os.Lstat(filepath.Join(dir.PendingDir(), name)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("pending/%s/ is still there, or could not be told (%t)", name, err != nil)
	}
}

// TestInstallSuccess: a pending install at verified, resumed with
// --coordinates and --yes, creates its cluster farcast-<name> and records
// the instance running with its endpoint and cost limit; the instance's
// directory is 0700 and its record 0600, its identity/ (moved from the
// pending entry) 0700, and it holds no credentials.yaml and no
// kubeconfig.yaml (ADR 0023 M2.7, A30-34); the pending entry is gone; and
// the result names the cluster.
func TestInstallSuccess(t *testing.T) {
	f := &fakeProvider{}
	r := resumeAtVerified(t, "prod", f, output.ModeHuman, nil)
	if r.err != nil {
		t.Fatalf("Run: %s", m3b9dSaid(r.err))
	}
	if f.created == nil || f.created.Name != "farcast-prod" {
		t.Fatalf("create spec = %+v, want cluster farcast-prod", f.created)
	}
	meta, err := r.dir.LoadInstanceMetadata("prod")
	if err != nil {
		stepFailed(t, "LoadInstanceMetadata", err)
	}
	if meta.Status != config.InstanceRunning || meta.Cluster != "farcast-prod" || meta.Endpoint == "" || meta.CostLimit.Amount != 50 {
		t.Errorf("the record: status %q, cluster %q, endpoint %t, cost limit %v; want running, farcast-prod, an endpoint, 50",
			meta.Status, meta.Cluster, meta.Endpoint != "", meta.CostLimit.Amount)
	}
	assertPerm(t, r.dir.InstancePath("prod"), 0o700)
	assertPerm(t, filepath.Join(r.dir.InstancePath("prod"), "metadata.yaml"), 0o600)
	assertPerm(t, filepath.Join(r.dir.InstancePath("prod"), "identity"), 0o700)
	for _, absent := range []string{"credentials.yaml", "kubeconfig.yaml"} {
		if _, err := os.Lstat(filepath.Join(r.dir.InstancePath("prod"), absent)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s after a certificate-route install: want it absent (%t)", absent, err != nil)
		}
	}
	pendingGone(t, r.dir, "prod")
	if !strings.Contains(r.out.String(), "farcast-prod") {
		t.Errorf("result missing cluster name:\n%s", printable(r.out.String()))
	}
}

// TestInstallRequiresCostLimit: a fresh install with no cost limit and no
// terminal is a usage error, and no key is made (R19). A resume, which
// keeps its pending install's cost limit, refuses --cost-limit instead
// (TestInstallFlagRules).
// The wizard's W4: a fresh install draws its entry's plan key with its IDs,
// on both of install's routes, another for each install, and prints it
// nowhere; the setup shown again keeps the one it has.
func TestAFreshInstallDrawsAPlanKey(t *testing.T) {
	for _, route := range []struct {
		name string
		cmd  installCommand
		// ends is a run that ends at the line's prompt, its setup shown.
		ends bool
	}{
		{"the certificate route", installCommand{setupOnly: true}, false},
		{"fallback 3", installCommand{googleMadeKey: filepath.Join(t.TempDir(), "never-read.json")}, true},
	} {
		t.Run(route.name, func(t *testing.T) {
			setInteractive(t, route.ends)
			dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
			prov := registerFake(t, &fakeProvider{})
			drawn := map[string]bool{}
			for _, name := range []string{"atlas", "vesna"} {
				cmd := route.cmd
				cmd.name, cmd.provider, cmd.project, cmd.region, cmd.costLimit = name, prov, m3b14cProject, "us-central1", 50
				env, out, errb := installEnvAt(dir, output.ModeHuman, nil)
				if err := cmd.Run(t.Context(), env, nil); (err != nil) != route.ends {
					t.Fatalf("install: %s", m3b9dSaid(err))
				}
				p, err := dir.LoadPending(name)
				if err != nil || p.State != config.PendingSetupShown {
					t.Fatalf("the pending install is not at setup_shown: %s", m3b9dSaid(err))
				}
				if _, err := config.PlanLineHMAC(p.PlanKey, "a line"); err != nil {
					t.Fatalf("the entry's plan key: %v", err)
				}
				drawn[string(p.PlanKey)] = true
				quotesNoneOf(t, "stdout", out.String(), []string{string(p.PlanKey)})
				quotesNoneOf(t, "stderr", errb.String(), []string{string(p.PlanKey)})

				env, _, _ = installEnvAt(dir, output.ModeHuman, nil)
				if err := (&installCommand{name: name, setupOnly: true}).Run(t.Context(), env, nil); err != nil {
					t.Fatalf("the show again: %s", m3b9dSaid(err))
				}
				if again, err := dir.LoadPending(name); err != nil || again.PlanKey != p.PlanKey {
					t.Error("the show again did not keep the plan key")
				}
			}
			if len(drawn) != 2 {
				t.Errorf("two installs drew %d plan keys; want two", len(drawn))
			}
		})
	}
}

func TestInstallRequiresCostLimit(t *testing.T) {
	made := countEnrols(t)
	f := &fakeProvider{}
	prov := registerFake(t, f)
	env, _, _, dir := newInstallEnv(t, output.ModeHuman)
	cmd := &installCommand{setupOnly: true, name: "x", provider: prov, project: m3b14cProject, costLimit: 0}

	err := cmd.Run(context.Background(), env, nil)
	if _, ok := errors.AsType[*usageError](err); !ok {
		t.Fatalf("err = %s, want usageError for missing cost limit", m3b9dSaid(err))
	}
	if made() != 0 {
		t.Errorf("%d keys made for an install refused its cost limit", made())
	}
	if exists, _ := dir.PendingExists("x"); exists {
		t.Error("a pending install was begun")
	}
}

// TestInstallRequiresName: a resume with no --name and no terminal is a
// usage error.
func TestInstallRequiresName(t *testing.T) {
	env, _, _, _ := newInstallEnv(t, output.ModeHuman)
	cmd := &installCommand{coordinates: testProjectNumber, assumeYes: true}

	err := cmd.Run(context.Background(), env, nil)
	if _, ok := errors.AsType[*usageError](err); !ok || err.Error() != "--name is required" {
		t.Fatalf("err = %s, want usageError for missing name", m3b9dSaid(err))
	}
}

// TestInstallNonInteractiveRequiresYes: a resume with neither a terminal
// nor --yes is refused (R2) before anything beyond pending.yaml is read or
// sent, before its verification: no exchange, no record, and the entry at
// setup_shown as it was.
func TestInstallNonInteractiveRequiresYes(t *testing.T) {
	setInteractive(t, false)
	dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
	fed := kubetest.NewFederation(t)
	useCertificateSeams(t, fed)
	f := &fakeProvider{}
	prov := registerProvider(t, f)
	m3b14cPending(t, dir, "x", prov, config.RouteCertificate, config.PendingSetupShown, fed)
	before := treeOf(t, dir.Path())
	env, _, _ := installEnvAt(dir, output.ModeHuman, nil)
	err := (&installCommand{name: "x", coordinates: testProjectNumber}).Run(t.Context(), env, nil)
	if _, ok := errors.AsType[*usageError](err); !ok || err.Error() != msgProvisionNeedsYes {
		t.Fatalf("err = %s, want usageError (needs --yes)", m3b9dSaid(err))
	}
	if exists, _ := dir.InstanceExists("x"); exists {
		t.Error("no instance should be recorded when confirmation is refused")
	}
	if n := len(fed.Requests()); n != 0 || f.created != nil {
		t.Errorf("%d federation requests and a create %t; want nothing sent", n, f.created != nil)
	}
	sameTree(t, "a resume refused its consent", before, treeOf(t, dir.Path()))
}

// TestInstallValidateFailureRecordsNothing: the reader's read of the
// project's clusters (Validate) refused is msgReaderNotValidated, naming the
// resume, before the cost question: no cluster, no record, and the entry
// stays at verified.
func TestInstallValidateFailureRecordsNothing(t *testing.T) {
	f := &fakeProvider{validateErr: errors.New("bad creds")}
	r := resumeAtVerified(t, "x", f, output.ModeHuman, nil)
	want := fmt.Errorf(msgReaderNotValidated, "x", errors.New("bad creds"), "x", "x").Error()
	if r.err == nil || r.err.Error() != want {
		t.Fatalf("err = %s, want %q", m3b9dSaid(r.err), want)
	}
	if f.created != nil {
		t.Error("CreateCluster must not run when validation fails")
	}
	if exists, _ := r.dir.InstanceExists("x"); exists {
		t.Error("no instance dir should be created when validation fails")
	}
	if p, err := r.dir.LoadPending("x"); err != nil || p.State != config.PendingVerified {
		t.Error("the pending install did not stay at verified")
	}
}

func TestInstallCreateClusterFailureRecordsError(t *testing.T) {
	f := &fakeProvider{createErr: errors.New("quota exceeded")}
	r := resumeAtVerified(t, "boom", f, output.ModeHuman, nil)
	want := fmt.Errorf(msgProvisioningFailed, errors.New("quota exceeded"), "boom").Error()
	if r.err == nil || r.err.Error() != want || !strings.Contains(r.err.Error(), "'farcast release boom'") {
		t.Fatalf("err = %s, want provisioning failure with release's hint", m3b9dSaid(r.err))
	}
	// The failed create is recorded: the metadata exists and is marked error.
	// That install saved it before the create is TestInstallRecordsBeforeItCreates'.
	meta, lerr := r.dir.LoadInstanceMetadata("boom")
	if lerr != nil {
		t.Fatalf("metadata should still exist after a failed create: %s", m3b9dSaid(lerr))
	}
	if meta.Status != config.InstanceError {
		t.Errorf("status = %q, want error", meta.Status)
	}
	// A cluster that never passed the provider's read-back is never recorded
	// as keeping its logs from the provider (ADR 0019).
	if meta.CloudLogging != "" {
		t.Errorf("cloud_logging = %q after a failed create, want empty", meta.CloudLogging)
	}
}

// verifyAtCreate is a fakeProvider that reads the instance's directory as it
// stands when CreateCluster is called: what install saved before it asked
// for a cluster, and whether its keys, and its pending entry, were there.
type verifyAtCreate struct {
	*fakeProvider
	dir          config.Dir
	name         string
	atCreate     *config.InstanceMetadata
	err          error
	credErr      error
	identityHere bool
	pendingHere  bool
}

func (p *verifyAtCreate) CreateCluster(ctx context.Context, spec planck.ClusterSpec) (*planck.Cluster, error) {
	p.atCreate, p.err = p.dir.LoadInstanceMetadata(p.name)
	_, p.credErr = p.dir.LoadInstanceCredentials(p.name)
	_, err := os.Lstat(filepath.Join(p.dir.InstancePath(p.name), "identity"))
	p.identityHere = err == nil
	_, err = os.Lstat(filepath.Join(p.dir.PendingDir(), p.name))
	p.pendingHere = !errors.Is(err, fs.ErrNotExist)
	return p.fakeProvider.CreateCluster(ctx, spec)
}

// TestInstallRecordsSystemOnlyLogging: the instance records, and the operator
// is told, that applications' output stays on the cluster — on the
// provider's word, and only then (ADR 0019).
func TestInstallRecordsSystemOnlyLogging(t *testing.T) {
	r := resumeAtVerified(t, "prod", &fakeProvider{}, output.ModeHuman, nil)
	if r.err != nil {
		t.Fatalf("Run: %s", m3b9dSaid(r.err))
	}
	meta, err := r.dir.LoadInstanceMetadata("prod")
	if err != nil {
		stepFailed(t, "LoadInstanceMetadata", err)
	}
	if meta.CloudLogging != config.CloudLoggingSystem {
		t.Errorf("cloud_logging = %q, want %q", meta.CloudLogging, config.CloudLoggingSystem)
	}
	out := r.out.String()
	if !strings.Contains(out, "configured not to be sent to the provider's logging") {
		t.Errorf("result does not say where application logs go:\n%s", printable(out))
	}
	// The read-back is the provider's word about its configuration; the
	// result names it so and must not present it as observed (review finding R-3).
	if strings.Contains(out, "kept on the cluster's nodes, not sent") || !strings.Contains(out, "the provider's read-back; a walk on 2026-11-24 found it honoured") || strings.Contains(out, "unwalked") {
		t.Errorf("result presents the provider's read-back as observed:\n%s", printable(out))
	}
}

// TestInstallDoesNotClaimUnverifiedLogging: a provider that returns a cluster
// without having verified its logging gets no "system" record and no claim.
func TestInstallDoesNotClaimUnverifiedLogging(t *testing.T) {
	f := &fakeProvider{cluster: &planck.Cluster{
		Ref:      planck.ClusterRef{Name: "farcast-prod", Location: "us-central1"},
		Status:   planck.StatusRunning,
		Endpoint: "uid.us-central1.gke.goog",
	}}
	r := resumeAtVerified(t, "prod", f, output.ModeJSON, nil)
	if r.err != nil {
		t.Fatalf("Run: %s", m3b9dSaid(r.err))
	}
	meta, err := r.dir.LoadInstanceMetadata("prod")
	if err != nil {
		stepFailed(t, "LoadInstanceMetadata", err)
	}
	if meta.CloudLogging != "" {
		t.Errorf("cloud_logging = %q for an unverified cluster, want empty", meta.CloudLogging)
	}
	var m map[string]any
	if err := json.Unmarshal(r.out.Bytes(), &m); err != nil {
		t.Fatalf("output is not JSON: %v", err)
	}
	if m["cloud_logging"] != "unverified" {
		t.Errorf("cloud_logging = %v, want unverified", m["cloud_logging"])
	}

	var b bytes.Buffer
	if err := (installResult{Name: "prod", CloudLogging: cloudLoggingResult(meta.CloudLogging)}).Human(&b); err != nil {
		t.Fatalf("Human: %v", err)
	}
	if strings.Contains(b.String(), "not to be sent to the provider's logging") || !strings.Contains(b.String(), "NOT verified") {
		t.Errorf("an unverified cluster must be said to be unverified, never kept from the provider:\n%s", b.String())
	}
}

// ADR 0023 M2.7, reworded at M2.9a (design A37-4), mutation 97b: install
// warns of a cluster the provider found under the instance's name (Created
// false), a leftover or another machine's install of the same name, once, on
// stderr only, with the cluster's name, and still succeeds. A cluster the
// call created (Created true) is never warned of. Install records nothing
// about either, so the record of an adopted cluster is the record of a
// created one.
func TestInstallWarnsOnlyOfAnAdoptedCluster(t *testing.T) {
	const warning = `Warning: cluster "farcast-prod" already existed under this instance's name, ` +
		"so this farcast did not create it and cannot tell what else wrote to it.\n"
	for _, created := range []bool{true, false} {
		for name, mode := range map[string]output.Mode{"human": output.ModeHuman, "json": output.ModeJSON} {
			t.Run(fmt.Sprintf("created=%t/%s", created, name), func(t *testing.T) {
				f := &fakeProvider{cluster: &planck.Cluster{
					Ref:            planck.ClusterRef{Name: "farcast-prod", Location: "us-central1"},
					Status:         planck.StatusRunning,
					Endpoint:       "uid.us-central1.gke.goog",
					SystemLogsOnly: true,
					Created:        created,
				}}
				r := resumeAtVerified(t, "prod", f, mode, nil)
				if r.err != nil || exitCodeOf(r.err) != 0 {
					t.Fatalf("Run = %s (exit %d); want success", m3b9dSaid(r.err), exitCodeOf(r.err))
				}
				meta, lerr := r.dir.LoadInstanceMetadata("prod")
				if lerr != nil {
					stepFailed(t, "LoadInstanceMetadata", lerr)
				}
				if meta.Status != config.InstanceRunning {
					t.Errorf("status = %q, want running", meta.Status)
				}
				want := 0
				if !created {
					want = 1
				}
				if got := strings.Count(r.errb.String(), warning); got != want {
					t.Errorf("stderr holds the adopted-cluster warning %d times; want %d:\n%s", got, want, printable(r.errb.String()))
				}
				if strings.Contains(r.out.String(), "already existed") {
					t.Errorf("the warning reached stdout:\n%s", printable(r.out.String()))
				}
				if strings.Contains(r.errb.String(), "migrate") {
					t.Errorf("install's stderr names migrate, which ADR 0023 M2.9a removed:\n%s", printable(r.errb.String()))
				}
			})
		}
	}
}

// TestInstallUnreachableRecordsStatus: a cluster the health check finds not
// running is recorded unreachable, and the error names the instance's
// directory relative to the config directory (C22), never an absolute path.
func TestInstallUnreachableRecordsStatus(t *testing.T) {
	f := &fakeProvider{status: planck.StatusError} // health check sees non-running
	r := resumeAtVerified(t, "sick", f, output.ModeHuman, nil)
	want := fmt.Sprintf(msgInstallUnreachable, "sick", "sick")
	if r.err == nil || r.err.Error() != want || strings.Contains(r.err.Error(), r.dir.Path()) {
		t.Fatalf("err = %s, want %q", m3b9dSaid(r.err), want)
	}
	if k := kindOf(classified(r.err)); k != kindClusterUnreachable {
		t.Errorf("its kind is %s; want %s", k, kindClusterUnreachable)
	}
	meta, _ := r.dir.LoadInstanceMetadata("sick")
	if meta == nil || meta.Status != config.InstanceUnreachable {
		t.Errorf("status = %v, want unreachable", meta)
	}
}

func TestInstallRejectsBadName(t *testing.T) {
	env, _, _, _ := newInstallEnv(t, output.ModeHuman)
	cmd := &installCommand{name: "Bad_Name", coordinates: testProjectNumber, assumeYes: true}

	err := cmd.Run(context.Background(), env, nil)
	if _, ok := errors.AsType[*usageError](err); !ok {
		t.Fatalf("err = %s, want usageError for a bad name", m3b9dSaid(err))
	}
}

// TestInstallEnsuresTheInstanceRegistry: install ensures the instance's
// registry once, through ensureRegistryAs (C14), named for the instance in
// its region, with its cluster and labels and the instance's node account
// (C15), and records the registry with that account as its puller.
func TestInstallEnsuresTheInstanceRegistry(t *testing.T) {
	f := &fakeProvider{}
	r := resumeAtVerified(t, "prod", f, output.ModeHuman, nil)
	if r.err != nil {
		t.Fatalf("Run: %s", m3b9dSaid(r.err))
	}
	if len(f.ensured) != 1 {
		t.Fatalf("EnsureRegistry called %d times, want 1", len(f.ensured))
	}
	spec := f.ensured[0]
	if spec.Name != "prod" || spec.Location != "us-central1" || spec.Cluster.Name != "farcast-prod" {
		t.Errorf("registry spec names %q in %q for %q, want the instance name, region and cluster", spec.Name, spec.Location, spec.Cluster.Name)
	}
	if spec.Labels["farcast-instance"] != "prod" {
		t.Errorf("registry labels = %v, want the instance labels", spec.Labels)
	}
	if spec.NodeServiceAccount != r.e.nodeEmail {
		t.Error("the ensure does not name the instance's node account")
	}
	meta, err := r.dir.LoadInstanceMetadata("prod")
	if err != nil {
		stepFailed(t, "LoadInstanceMetadata", err)
	}
	if meta.Registry == nil {
		t.Fatal("the registry was not recorded in metadata")
	}
	if meta.Registry.Prefix != "us-central1-docker.pkg.dev/proj-1/farcast-prod" ||
		meta.Registry.Repository != "farcast-prod" ||
		meta.Registry.Location != "us-central1" ||
		meta.Registry.Puller != "serviceAccount:"+r.e.nodeEmail {
		t.Error("the recorded registry is not the one ensured, its pull granted to the node account")
	}
	// Free, so it is stated plainly rather than gated.
	if !strings.Contains(r.out.String(), "registry:") || !strings.Contains(r.out.String(), "farcast-prod") {
		t.Errorf("result missing the registry line:\n%s", printable(r.out.String()))
	}
}

func TestInstallRegistryFailureLeavesTheInstanceUsable(t *testing.T) {
	f := &fakeProvider{ensureErr: errors.New("permission denied on artifactregistry.repositories.create")}
	// The cluster is already created and billable, so a registry failure must
	// not abort the install.
	r := resumeAtVerified(t, "prod", f, output.ModeHuman, nil)
	if r.err != nil {
		t.Fatalf("Run: %s, want the install to succeed without a registry", m3b9dSaid(r.err))
	}
	meta, err := r.dir.LoadInstanceMetadata("prod")
	if err != nil {
		stepFailed(t, "LoadInstanceMetadata", err)
	}
	if meta.Status != config.InstanceRunning {
		t.Errorf("status = %q, want running", meta.Status)
	}
	if meta.Registry != nil {
		t.Errorf("no registry should be recorded when the ensure failed: %+v", meta.Registry)
	}
	if !strings.Contains(r.errb.String(), "Warning") || !strings.Contains(r.errb.String(), "'farcast connect prod' will try again") {
		t.Errorf("expected a warning naming the connect retry:\n%s", printable(r.errb.String()))
	}
}

func TestInstallWithoutRegistryCapabilitySkipsSilently(t *testing.T) {
	f := &fakeProvider{}
	r := resumeAtVerified(t, "prod", clusterOnlyProvider{f}, output.ModeHuman, nil)
	if r.err != nil {
		t.Fatalf("Run: %s", m3b9dSaid(r.err))
	}
	if len(f.ensured) != 0 {
		t.Error("a provider without the capability must not be asked for a registry")
	}
	if strings.Contains(r.errb.String(), "Warning") {
		t.Errorf("an unsupported registry must be skipped in silence:\n%s", printable(r.errb.String()))
	}
	if strings.Contains(r.out.String(), "registry:") {
		t.Errorf("no registry line without a registry:\n%s", printable(r.out.String()))
	}
	meta, _ := r.dir.LoadInstanceMetadata("prod")
	if meta.Registry != nil {
		t.Errorf("registry recorded for a provider that has none: %+v", meta.Registry)
	}
}

// installedJSON is install's JSON result.
type installedJSON struct {
	Name          string            `json:"name"`
	Cluster       string            `json:"cluster"`
	Status        string            `json:"status"`
	CloudLogging  string            `json:"cloud_logging"`
	IdentityRoute string            `json:"identity_route"`
	Roles         map[string]string `json:"roles"`
	ConfigPath    string            `json:"config_path"`
}

// T-C14: the result of a resume. In JSON, on the certificate route and on
// fallback 3, it names the writer's route (identity_route), each role's
// (roles), and config_path, the instance's directory (C22), and no ID, email
// or number; in human form it says the identity's routes and, on the
// certificate route, that the reader is recorded and not granted, naming
// reader grant after connect, and on fallback 3 that the downloaded key
// file is to be deleted. The registry is ensured through ensureRegistryAs:
// a record a release marked deleting on disk while the cluster was made
// refuses the ensure, a warning, and nothing is recorded of a registry.
func TestInstallResult(t *testing.T) {
	for _, route := range []config.Route{config.RouteCertificate, config.RouteGoogleMadeKey} {
		for _, mode := range []output.Mode{output.ModeJSON, output.ModeHuman} {
			t.Run(fmt.Sprintf("%s %v", route, mode), func(t *testing.T) {
				f := &fakeProvider{}
				dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
				fed := kubetest.NewFederation(t)
				useCertificateSeams(t, fed)
				prov := registerProvider(t, f)
				e := pendingAtVerified(t, dir, "atlas", prov, route, fed)
				env, out, errb := installEnvAt(dir, mode, nil)
				cmd := &installCommand{name: "atlas", coordinates: testProjectNumber, assumeYes: true}
				if err := cmd.Run(t.Context(), env, nil); err != nil {
					t.Fatalf("Run: %s", m3b9dSaid(err))
				}
				quotesNoneOf(t, "the result", out.String()+errb.String(), m3b14cValues(e))
				wantReader := "certificate"
				if route == config.RouteGoogleMadeKey {
					wantReader = "none"
				}
				if mode == output.ModeJSON {
					var got installedJSON
					if err := json.Unmarshal(out.Bytes(), &got); err != nil {
						t.Fatalf("the result is not JSON: %v", err)
					}
					if got.IdentityRoute != string(route) || got.Roles["writer"] != string(route) || got.Roles["reader"] != wantReader || len(got.Roles) != 2 {
						t.Errorf("identity_route %q and roles %v; want %s, and the writer on it and the reader on %s", got.IdentityRoute, got.Roles, route, wantReader)
					}
					if got.ConfigPath != dir.InstancePath("atlas") || got.Status != config.InstanceRunning {
						t.Errorf("config_path is not the instance's directory, or the status %q is not running", got.Status)
					}
					return
				}
				h := out.String()
				if !strings.Contains(h, fmt.Sprintf("  identity:    writer %s, reader %s\n", route, wantReader)) {
					t.Errorf("the human result does not name the routes:\n%s", printable(h))
				}
				reader := strings.Contains(h, fmt.Sprintf(msgResultReader+"\n", "atlas", "atlas"))
				keyFile := strings.Contains(h, msgResultKeyFile+"\n")
				if reader != (route == config.RouteCertificate) || keyFile != (route == config.RouteGoogleMadeKey) {
					t.Errorf("the reader's line %t and the key file's %t on the %s route", reader, keyFile, route)
				}
			})
		}
	}
	t.Run("a record at deleting refuses the ensure", func(t *testing.T) {
		dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
		fed := kubetest.NewFederation(t)
		useCertificateSeams(t, fed)
		mark := &markAtCreate{fakeProvider: &fakeProvider{}, dir: dir, name: "atlas"}
		prov := registerProvider(t, mark)
		pendingAtVerified(t, dir, "atlas", prov, config.RouteCertificate, fed)
		env, _, errb := installEnvAt(dir, output.ModeJSON, nil)
		cmd := &installCommand{name: "atlas", coordinates: testProjectNumber, assumeYes: true}
		_ = cmd.Run(t.Context(), env, nil)
		if len(mark.ensured) != 0 {
			t.Errorf("the registry was ensured %d times on a record at deleting; want none", len(mark.ensured))
		}
		if !strings.Contains(errb.String(), "Warning: the instance's image registry could not be created: ") {
			t.Errorf("no warning of the refused ensure:\n%s", printable(errb.String()))
		}
	})
}

// markAtCreate is a fakeProvider whose CreateCluster first marks the
// instance's record on disk deleting, as a release would.
type markAtCreate struct {
	*fakeProvider
	dir  config.Dir
	name string
}

func (p *markAtCreate) CreateCluster(ctx context.Context, spec planck.ClusterSpec) (*planck.Cluster, error) {
	if meta, err := p.dir.LoadInstanceMetadata(p.name); err == nil {
		meta.Status = config.InstanceDeleting
		_ = p.dir.SaveInstanceMetadata(p.name, meta)
	}
	return p.fakeProvider.CreateCluster(ctx, spec)
}

// T-C12: every flag rule of §3.1's steps 0a to 0e, and the resume's and
// fallback 3's, is a usage error, exit 2, in its words, with nothing drawn,
// written or sent: a positional argument; the mode flags that do not go
// together; --google-made-key under --yes, with --output json and with no
// terminal; a run with no mode flag and no terminal (C2); the values a
// pending install keeps, with --coordinates and --abandon (C5), and with a
// re-show; an unknown provider and a project out of shape; and, on a
// pending install, --google-made-key on the certificate route, a fallback-3
// resume before verified without it, and one at verified with it. Through
// the router, --credentials is an unknown flag.
func TestInstallFlagRules(t *testing.T) {
	type row struct {
		name        string
		cmd         installCommand
		args        []string
		mode        output.Mode
		interactive bool
		pending     config.Route // a pending install of x on this route, "" for none
		state       config.PendingState
		want        string
	}
	conflict := func(a, b string) string { return fmt.Sprintf(msgFlagsConflict, a, b) }
	keeps := func(f, mode string) string { return fmt.Sprintf(msgResumeKeepsValues, f, mode) }
	rows := []row{
		{name: "a positional argument", cmd: installCommand{name: "x", coordinates: "1", assumeYes: true}, args: []string{"x"},
			want: `install takes no positional arguments; got "x"`},
		{name: "abandon and setup-only", cmd: installCommand{name: "x", abandon: true, setupOnly: true}, want: conflict("abandon", "setup-only")},
		{name: "abandon and coordinates", cmd: installCommand{name: "x", abandon: true, coordinates: "1"}, want: conflict("coordinates", "abandon")},
		{name: "abandon and google-made-key", cmd: installCommand{name: "x", abandon: true, googleMadeKey: "k"}, want: conflict("abandon", "google-made-key")},
		{name: "coordinates and setup-only", cmd: installCommand{name: "x", coordinates: "1", setupOnly: true}, want: conflict("coordinates", "setup-only")},
		{name: "an empty coordinates and setup-only", cmd: installCommand{name: "x", coordinatesGiven: true, setupOnly: true}, want: conflict("coordinates", "setup-only")},
		{name: "setup-only and yes", cmd: installCommand{name: "x", setupOnly: true, assumeYes: true}, want: conflict("setup-only", "yes")},
		{name: "setup-only and google-made-key", cmd: installCommand{name: "x", setupOnly: true, googleMadeKey: "k"}, interactive: true,
			want: conflict("setup-only", "google-made-key")},
		{name: "google-made-key under yes", cmd: installCommand{name: "x", googleMadeKey: "k", assumeYes: true}, interactive: true, want: msgGoogleMadeKeyNeverYes},
		{name: "google-made-key in json", cmd: installCommand{name: "x", googleMadeKey: "k"}, mode: output.ModeJSON, want: msgGoogleMadeKeyNeedsTerminal},
		{name: "google-made-key with no terminal", cmd: installCommand{name: "x", googleMadeKey: "k"}, want: msgGoogleMadeKeyNeedsTerminal},
		{name: "no mode and no terminal", cmd: installCommand{name: "x", project: m3b14cProject, costLimit: 10}, want: msgInstallNeedsTerminal},
		{name: "no mode in json", cmd: installCommand{name: "x", assumeYes: true}, mode: output.ModeJSON, want: msgInstallNeedsTerminal},
		{name: "coordinates and project", cmd: installCommand{name: "x", coordinates: "1", project: m3b14cProject}, want: keeps("project", "coordinates")},
		{name: "coordinates and region", cmd: installCommand{name: "x", coordinates: "1", region: "us-east1"}, want: keeps("region", "coordinates")},
		{name: "coordinates and provider", cmd: installCommand{name: "x", coordinates: "1", provider: "gke"}, want: keeps("provider", "coordinates")},
		{name: "coordinates and cost-limit", cmd: installCommand{name: "x", coordinates: "1", costLimit: 10}, want: keeps("cost-limit", "coordinates")},
		{name: "abandon and cost-limit", cmd: installCommand{name: "x", abandon: true, assumeYes: true, costLimit: 10}, want: keeps("cost-limit", "abandon")},
		{name: "coordinates and an empty project", cmd: installCommand{name: "x", coordinates: "1", given: installGiven{project: true}},
			want: keeps("project", "coordinates")},
		{name: "check and setup-only", cmd: installCommand{name: "x", check: true, setupOnly: true}, want: conflict("check", "setup-only")},
		{name: "check and coordinates", cmd: installCommand{name: "x", check: true, coordinates: "1"}, want: conflict("check", "coordinates")},
		{name: "check and an empty coordinates", cmd: installCommand{name: "x", check: true, coordinatesGiven: true}, want: conflict("check", "coordinates")},
		{name: "check and abandon", cmd: installCommand{name: "x", check: true, abandon: true}, want: conflict("check", "abandon")},
		{name: "check and google-made-key", cmd: installCommand{name: "x", check: true, googleMadeKey: "k"}, interactive: true, want: conflict("check", "google-made-key")},
		{name: "check and yes", cmd: installCommand{name: "x", check: true, assumeYes: true}, want: conflict("check", "yes")},
		{name: "new-project and project", cmd: installCommand{name: "x", setupOnly: true, newProject: true, project: m3b14cProject, costLimit: 10},
			want: conflict("new-project", "project")},
		{name: "new-project and an empty project", cmd: installCommand{name: "x", setupOnly: true, newProject: true, given: installGiven{project: true}},
			want: conflict("new-project", "project")},
		{name: "check with new-project and project", cmd: installCommand{check: true, newProject: true, project: m3b14cProject}, want: conflict("new-project", "project")},
		{name: "new-project and google-made-key", cmd: installCommand{name: "x", newProject: true, googleMadeKey: "k"}, interactive: true,
			want: conflict("new-project", "google-made-key")},
		{name: "new-project and coordinates", cmd: installCommand{name: "x", newProject: true, coordinates: "1", assumeYes: true},
			pending: config.RouteCertificate, state: config.PendingSetupShown, want: conflict("new-project", "coordinates")},
		{name: "new-project and an empty coordinates", cmd: installCommand{name: "x", newProject: true, coordinatesGiven: true}, want: conflict("new-project", "coordinates")},
		{name: "new-project and abandon", cmd: installCommand{name: "x", newProject: true, abandon: true, assumeYes: true},
			pending: config.RouteCertificate, state: config.PendingSetupShown, want: conflict("new-project", "abandon")},
		{name: "check of an unknown provider", cmd: installCommand{check: true, provider: "nowhere"}, want: fmt.Sprintf(msgUnknownProvider, "nowhere")},
		{name: "a re-show and project", cmd: installCommand{name: "x", setupOnly: true, project: m3b14cProject},
			pending: config.RouteCertificate, state: config.PendingSetupShown, want: keeps("project", "setup-only")},
		{name: "a re-show and new-project", cmd: installCommand{name: "x", setupOnly: true, newProject: true},
			pending: config.RouteCertificate, state: config.PendingSetupShown, want: keeps("new-project", "setup-only")},
		{name: "an unknown provider", cmd: installCommand{name: "x", setupOnly: true, provider: "nowhere", project: m3b14cProject, costLimit: 10},
			want: fmt.Sprintf(msgUnknownProvider, "nowhere")},
		{name: "a project out of shape", cmd: installCommand{name: "x", setupOnly: true, project: "Proj_1", costLimit: 10},
			want: "--project " + config.CheckProjectID("Proj_1").Error()},
		{name: "google-made-key on the certificate route", cmd: installCommand{name: "x", coordinates: "1", googleMadeKey: "k"}, interactive: true,
			pending: config.RouteCertificate, state: config.PendingSetupShown, want: fmt.Sprintf(msgGoogleMadeKeyWrongRoute, "x", "x")},
		{name: "a fallback-3 resume without its key", cmd: installCommand{name: "x", coordinates: "1", assumeYes: true},
			pending: config.RouteGoogleMadeKey, state: config.PendingSetupShown, want: fmt.Sprintf(msgGoogleMadeKeyFlagNeeded, "x")},
		{name: "a fallback-3 resume at verified with a key", cmd: installCommand{name: "x", coordinates: testProjectNumber, googleMadeKey: "k"}, interactive: true,
			pending: config.RouteGoogleMadeKey, state: config.PendingVerified, want: fmt.Sprintf(msgGoogleMadeKeyHeld, "x")},
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			made := countEnrols(t)
			setInteractive(t, r.interactive)
			f := &fakeProvider{}
			prov := registerFake(t, f)
			dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
			if err := dir.Ensure(); err != nil {
				stepFailed(t, "dir.Ensure", err)
			}
			if r.pending != "" {
				m3b14cPending(t, dir, "x", prov, r.pending, r.state, nil)
			}
			before := treeOf(t, dir.Path())
			env, out, errb := installEnvAt(dir, r.mode, nil)
			cmd := r.cmd
			if cmd.provider == "" && r.pending == "" && cmd.setupOnly {
				cmd.provider = prov
			}
			err := cmd.Run(t.Context(), env, r.args)
			if _, ok := errors.AsType[*usageError](err); !ok || err.Error() != r.want || exitCodeOf(err) != 2 {
				t.Errorf("%s (exit %d); want the usage error %q", m3b9dSaid(err), exitCodeOf(err), printable(r.want))
			}
			if out.Len() != 0 || made() != 0 || f.created != nil {
				t.Errorf("printed %d bytes, made %d keys, created %t; want nothing", out.Len(), made(), f.created != nil)
			}
			if strings.Contains(errb.String(), "Paste") {
				t.Errorf("asked for the line:\n%s", printable(errb.String()))
			}
			sameTree(t, "a refused install", before, treeOf(t, dir.Path()))
		})
	}
	// A value given is refused whatever it is, the one a flag not given would
	// leave included, before the entry is read.
	for _, mode := range []string{"--coordinates=1", "--abandon", "--setup-only"} {
		for _, given := range [][]string{{"--cost-limit", "0"}, {"--project", ""}, {"--region", ""}, {"--provider", ""}} {
			t.Run(strings.TrimSpace(mode+" "+strings.Join(given, " ")), func(t *testing.T) {
				made := countEnrols(t)
				dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
				if err := dir.Ensure(); err != nil {
					stepFailed(t, "dir.Ensure", err)
				}
				m3b14cPending(t, dir, "x", "gke", config.RouteCertificate, config.PendingSetupShown, nil)
				before := treeOf(t, dir.Path())
				out, errOut, code := farcastIn(t, dir, append([]string{"install", "--name", "x", mode}, given...)...)
				flag, _, _ := strings.Cut(strings.TrimPrefix(mode, "--"), "=")
				want := "farcast install: " + keeps(strings.TrimPrefix(given[0], "--"), flag)
				if code != 2 || !strings.Contains(errOut, want) || out != "" || made() != 0 {
					t.Errorf("exit %d, stderr %q; want %q, exit 2, and nothing made", code, printable(errOut), want)
				}
				sameTree(t, "a refused install", before, treeOf(t, dir.Path()))
			})
		}
	}
	t.Run("credentials is an unknown flag", func(t *testing.T) {
		dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
		_, errOut, code := farcastIn(t, dir, "install", "--name", "x", "--credentials", "key.json", "--yes")
		if code != 2 || !strings.Contains(errOut, "flag provided but not defined: -credentials") {
			t.Errorf("--credentials: exit %d, stderr %q; want the flag package's unknown flag, exit 2", code, printable(errOut))
		}
	})
}

// The router smoke (§5.2): 'install --name x --abandon --yes' through the
// router reaches runAbandon, which says there is no pending install, exit
// 1, and nothing is made.
func TestInstallAbandonThroughTheRouter(t *testing.T) {
	dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
	_, errOut, code := farcastIn(t, dir, "install", "--name", "x", "--abandon", "--yes")
	if code != 1 || !strings.Contains(errOut, fmt.Sprintf(msgAbandonNoPending, "x")) {
		t.Errorf("exit %d, stderr %q; want runAbandon's refusal of no pending install, exit 1", code, printable(errOut))
	}
}

// T-C16: a verification that fails, the writer's provider not added at
// Google (its exchange refused) and the settle clock ending at once, is
// msgNotVerified with its kind, kube's through the wrap, naming the resume;
// nothing is created and the entry stays at coordinates_received. Once the
// provider is added, the same resume finishes.
func TestInstallVerificationFailureKeepsThePending(t *testing.T) {
	endSettle(t)
	dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
	fed := kubetest.NewFederation(t)
	useCertificateSeams(t, fed)
	f := &fakeProvider{}
	prov := registerProvider(t, f)
	e := m3b14cPending(t, dir, "atlas", prov, config.RouteCertificate, config.PendingSetupShown, nil)
	fed.AddProvider(testProjectNumber, e.p.Draw.Pool, e.p.Draw.ReaderProvider, e.ids[0].AnchorDER(), e.ids[0].ID().Hex())
	fed.Bind(e.ids[0].ID().Hex(), e.readerEmail)
	fed.Bind(e.ids[1].ID().Hex(), e.writerEmail)
	fed.GrantPoolViewer(e.readerEmail)

	env, _, errb := installEnvAt(dir, output.ModeHuman, nil)
	cmd := &installCommand{name: "atlas", coordinates: testProjectNumber, assumeYes: true}
	err := cmd.Run(t.Context(), env, nil)
	if err == nil || !strings.HasPrefix(err.Error(), `instance "atlas"'s setup did not verify: enrolment verification: the writer's exchange failed: `) ||
		!strings.HasSuffix(err.Error(), "; nothing was created: correct the setup (paste the block again, or finish the console steps), then "+
			fmt.Sprintf(installResumes, "atlas", "atlas")) {
		t.Fatalf("err = %s; want msgNotVerified for the writer's exchange", m3b9dSaid(err))
	}
	if !errors.Is(err, kube.ErrTokenRefused) || kindOf(classified(err)) == output.KindInternal {
		t.Errorf("the refusal's kind is %s; want kube's through the wrap", kindOf(classified(err)))
	}
	quotesNoneOf(t, "the refusal", err.Error()+errb.String(), m3b14cValues(e))
	if f.created != nil {
		t.Error("a cluster was created")
	}
	if exists, _ := dir.InstanceExists("atlas"); exists {
		t.Error("an instance was recorded")
	}
	p, lerr := dir.LoadPending("atlas")
	if lerr != nil || p.State != config.PendingCoordinatesReceived {
		t.Fatal("the pending install is not at coordinates_received")
	}

	fed.AddProvider(testProjectNumber, e.p.Draw.Pool, e.p.Draw.WriterProvider, e.ids[1].AnchorDER(), e.ids[1].ID().Hex())
	env, _, _ = installEnvAt(dir, output.ModeHuman, nil)
	cmd = &installCommand{name: "atlas", coordinates: testProjectNumber, assumeYes: true}
	if err := cmd.Run(t.Context(), env, nil); err != nil {
		t.Fatalf("the resume once the provider is added: %s", m3b9dSaid(err))
	}
	if f.created == nil {
		t.Error("no cluster once the resume finished")
	}
	pendingGone(t, dir, "atlas")
}
