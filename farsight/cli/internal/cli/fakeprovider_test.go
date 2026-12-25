package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/planck"
)

// The planck seams the cli's tests share (ADR 0024 M3b.14, builder A, moved
// here from install_test.go): a programmable provider and its registration,
// install's environment, and service-account key files of Google's shape.

// fakeProvider is a programmable planck.Provider — and planck.RegistryProvider,
// planck.GrantReader and planck.ClusterReader — for exercising
// install/connect/release without a cloud.
type fakeProvider struct {
	validateErr error
	created     *planck.ClusterSpec
	cluster     *planck.Cluster
	createErr   error
	status      planck.ClusterStatus
	statusErr   error
	deleteErr   error
	deleteCalls int

	// createCtx is the context the last CreateCluster was called with, for
	// what a caller did to it: whether it carried a deadline, and what ended
	// it. createWaits makes CreateCluster wait until that context ends, as
	// the GKE adapter does while a cluster is not running, and then return
	// createErr, or with none the context's own error. It is called once,
	// where the wait begins, so a test can end a context there.
	createCtx   context.Context
	createWaits func()
	// createSays is what CreateCluster tells the spec's Progress, before
	// anything else it does.
	createSays []planck.CreateProgress
	// endpoint, when set, is where a cluster made or taken answers
	// (planRig.behind).
	endpoint func() string

	// The cluster read (planck.ClusterReader; the wizard's W4): the finding,
	// absent when it is unset and never a cluster that runs, an error in its
	// place, and every spec it was asked for.
	finding      planck.ClusterFinding
	findingErr   error
	clusterReads []planck.ClusterSpec

	// Instance registry (ADR 0007).
	ensured      []planck.RegistrySpec
	registry     *planck.Registry // overrides the derived default
	ensureErr    error
	regDeleted   []planck.RegistryRef
	regDeleteErr error
	token        planck.RegistryToken
	tokenErr     error

	// The grant reader (design §33, A33-12): the project number (0 is
	// design §33's fixture), each principal's state by member (missing when
	// absent), injectable errors, and every call in order: "ProjectNumber",
	// or "RegistryGrant", whose arguments are in grantReads.
	projectNumber    int64
	projectNumberErr error
	grantStates      map[string]planck.GrantState
	registryGrantErr error
	grantCalls       []string
	grantReads       []grantRead

	// The reader's access (ADR 0024 M3b.11, planck.RegistryReaderAccess),
	// each call also in grantCalls ("GrantRegistryRole", "RegistryReadable"):
	// every grant's arguments, an error refusing each grant, and
	// RegistryReadable's answers, one a call in order, nil once they run
	// out, with every ref it was asked for.
	roleGrants   []roleGrant
	roleGrantErr error
	readable     []error
	readableRefs []planck.RegistryRef
}

// roleGrant is one GrantRegistryRole call's arguments.
type roleGrant struct {
	Ref          planck.RegistryRef
	Role, Member string
}

var _ planck.RegistryReaderAccess = (*fakeProvider)(nil)

func (f *fakeProvider) GrantRegistryRole(_ context.Context, ref planck.RegistryRef, role, member string) (bool, error) {
	f.grantCalls = append(f.grantCalls, "GrantRegistryRole")
	f.roleGrants = append(f.roleGrants, roleGrant{Ref: ref, Role: role, Member: member})
	if f.roleGrantErr != nil {
		return false, f.roleGrantErr
	}
	return true, nil
}

func (f *fakeProvider) RegistryReadable(_ context.Context, ref planck.RegistryRef) error {
	f.grantCalls = append(f.grantCalls, "RegistryReadable")
	f.readableRefs = append(f.readableRefs, ref)
	if len(f.readable) == 0 {
		return nil
	}
	err := f.readable[0]
	f.readable = f.readable[1:]
	return err
}

// grantRead is one RegistryGrant call's arguments.
type grantRead struct {
	Ref                  planck.RegistryRef
	Role, Member, Shared string
}

var _ planck.GrantReader = (*fakeProvider)(nil)

func (f *fakeProvider) ProjectNumber(context.Context) (int64, error) {
	f.grantCalls = append(f.grantCalls, "ProjectNumber")
	if f.projectNumberErr != nil {
		return 0, f.projectNumberErr
	}
	if f.projectNumber == 0 {
		return 123456789012, nil
	}
	return f.projectNumber, nil
}

func (f *fakeProvider) RegistryGrant(_ context.Context, ref planck.RegistryRef, role, member, shared string) (planck.GrantState, planck.GrantState, error) {
	f.grantCalls = append(f.grantCalls, "RegistryGrant")
	f.grantReads = append(f.grantReads, grantRead{Ref: ref, Role: role, Member: member, Shared: shared})
	if f.registryGrantErr != nil {
		return "", "", f.registryGrantErr
	}
	state := func(m string) planck.GrantState {
		if s, ok := f.grantStates[m]; ok {
			return s
		}
		return planck.GrantMissing
	}
	return state(member), state(shared), nil
}

func (*fakeProvider) Name() string                     { return "fake" }
func (f *fakeProvider) Validate(context.Context) error { return f.validateErr }

func (f *fakeProvider) DeleteCluster(context.Context, planck.ClusterRef) error {
	f.deleteCalls++
	return f.deleteErr
}

func (f *fakeProvider) CreateCluster(ctx context.Context, spec planck.ClusterSpec) (*planck.Cluster, error) {
	f.created, f.createCtx = &spec, ctx
	for _, p := range f.createSays {
		if spec.Progress != nil {
			spec.Progress(p)
		}
	}
	if f.createWaits != nil {
		f.createWaits()
		select {
		case <-ctx.Done():
		case <-time.After(fakeCreateLimit):
			return nil, errFakeCreateUnbounded
		}
		if f.createErr == nil {
			return nil, ctx.Err()
		}
	}
	if f.createErr != nil {
		return nil, f.createErr
	}
	if f.cluster != nil {
		return f.cluster, nil
	}
	// Mirrors the GKE adapter, which returns a cluster only once it has read
	// it back as system-only logging (ADR 0019), and, having found none under
	// the name, says it created it (ADR 0023 M2.7).
	return &planck.Cluster{
		Ref:            planck.ClusterRef{Name: spec.Name, Location: spec.Location},
		Status:         planck.StatusRunning,
		Endpoint:       "uid.us-central1.gke.goog",
		SystemLogsOnly: true,
		Created:        true,
	}, nil
}

// answering is what CreateCluster returned, with the endpoint.
func (f *fakeProvider) answering(made *planck.Cluster, err error) (*planck.Cluster, error) {
	if err != nil || f.endpoint == nil {
		return made, err
	}
	there := *made
	there.Endpoint = f.endpoint()
	return &there, nil
}

// errFakeCreateUnbounded is a create that waited fakeCreateLimit for its
// context to end: the code under test left it with no end, and the test
// fails on this instead of hanging.
var errFakeCreateUnbounded = errors.New("fake: the create's context did not end")

const fakeCreateLimit = 30 * time.Second

var _ planck.ClusterReader = (*fakeProvider)(nil)

func (f *fakeProvider) ReadCluster(_ context.Context, spec planck.ClusterSpec) (planck.ClusterFinding, error) {
	f.clusterReads = append(f.clusterReads, spec)
	if f.findingErr != nil {
		return planck.ClusterFinding{}, f.findingErr
	}
	if f.finding.State == "" {
		return planck.ClusterFinding{State: planck.ClusterAbsent}, nil
	}
	return f.finding, nil
}

func (f *fakeProvider) ClusterStatus(context.Context, planck.ClusterRef) (planck.ClusterStatus, error) {
	if f.statusErr != nil {
		return planck.StatusUnknown, f.statusErr
	}
	if f.status == "" {
		return planck.StatusRunning, nil
	}
	return f.status, nil
}

func (f *fakeProvider) EnsureRegistry(_ context.Context, spec planck.RegistrySpec) (*planck.Registry, error) {
	f.ensured = append(f.ensured, spec)
	if f.ensureErr != nil {
		return nil, f.ensureErr
	}
	if f.registry != nil {
		return f.registry, nil
	}
	return derivedRegistry(spec), nil
}

func (f *fakeProvider) DeleteRegistry(_ context.Context, ref planck.RegistryRef) error {
	f.regDeleted = append(f.regDeleted, ref)
	return f.regDeleteErr
}

func (f *fakeProvider) RegistryToken(context.Context) (planck.RegistryToken, error) {
	if f.tokenErr != nil {
		return planck.RegistryToken{}, f.tokenErr
	}
	if f.token.Username != "" {
		return f.token, nil
	}
	return planck.RegistryToken{Username: "oauth2accesstoken", Password: "tok", Expiry: time.Unix(1, 0).UTC()}, nil
}

// derivedRegistry mirrors what the GKE adapter returns: the repository named
// after the instance, in the instance's region, with a repo-scoped puller,
// the node account spec names, as the adapter grants it (ADR 0024 M3b.14),
// so an ensure's answer passes answeredAsAsked; a spec that names none,
// which the adapter refuses, gets a fixed principal of no account a record
// names.
func derivedRegistry(spec planck.RegistrySpec) *planck.Registry {
	repo := "farcast-" + spec.Name
	puller := "serviceAccount:1234-compute@developer.gserviceaccount.com"
	if spec.NodeServiceAccount != "" {
		puller = "serviceAccount:" + spec.NodeServiceAccount
	}
	return &planck.Registry{
		Ref:    planck.RegistryRef{Name: repo, Location: spec.Location},
		Prefix: spec.Location + "-docker.pkg.dev/proj-1/" + repo,
		Puller: puller,
	}
}

// answersPullFor makes fp's fixed ensure answer, when it has one, grant the
// pull to the node account meta names, as planck's Google adapter grants it
// (ADR 0024 M3b.14), so an answer that is otherwise the registry asked for
// passes answeredAsAsked; on a record that names none the answer keeps
// derivedRegistry's fixed principal, which nothing holds to an account. The
// answer is copied first, since a fixture may share it.
func answersPullFor(fp *fakeProvider, meta *config.InstanceMetadata) {
	if fp.registry == nil {
		return
	}
	reg := *fp.registry
	reg.Puller = derivedRegistry(registrySpec(meta)).Puller
	fp.registry = &reg
}

// grantsPullOf is answersPullFor for name's record in dir, as it is on disk.
func grantsPullOf(t *testing.T, fp *fakeProvider, dir config.Dir, name string) {
	t.Helper()
	meta, err := dir.LoadInstanceMetadata(name)
	if err != nil {
		t.Fatal("the record could not be loaded")
	}
	answersPullFor(fp, meta)
}

// clusterOnlyProvider hides the registry capability: embedding the interface
// promotes only planck.Provider's methods, so the RegistryProvider type
// assertion fails — a cloud that can run a cluster but not host images.
type clusterOnlyProvider struct{ planck.Provider }

// The fake's cluster read and waiting create, on which the tests of an
// install's plan and of its create's bound rest: with nothing scripted no
// cluster is there, since a default that ran would put one under every first
// install; a finding or an error is returned as scripted; a waiting create
// ends with its context alone, and shows which one ended it.
func TestFakeProviderReadsAndWaitsAsScripted(t *testing.T) {
	spec := planck.ClusterSpec{Name: "demo", Location: "europe-west4", NodeServiceAccount: "node-account@proj-1.iam.gserviceaccount.com"}
	other := planck.ClusterFinding{State: planck.ClusterOther, Why: "it is not as asked"}
	errRead := fmt.Errorf("scripted: %w", planck.ErrReadForbidden)
	for name, row := range map[string]struct {
		fp   *fakeProvider
		want planck.ClusterFinding
		err  error
	}{
		"nothing scripted": {&fakeProvider{}, planck.ClusterFinding{State: planck.ClusterAbsent}, nil},
		"a finding":        {&fakeProvider{finding: other}, other, nil},
		"an error":         {&fakeProvider{finding: other, findingErr: errRead}, planck.ClusterFinding{}, errRead},
	} {
		got, err := row.fp.ReadCluster(t.Context(), spec)
		if got != row.want || !errors.Is(err, row.err) {
			t.Errorf("%s: ReadCluster = %+v, %v; want %+v, %v", name, got, err, row.want, row.err)
		}
		if len(row.fp.clusterReads) != 1 || row.fp.clusterReads[0].Name != spec.Name || row.fp.clusterReads[0].Location != spec.Location ||
			row.fp.clusterReads[0].NodeServiceAccount != spec.NodeServiceAccount {
			t.Errorf("%s: the read recorded %+v; want the spec it was given", name, row.fp.clusterReads)
		}
		if row.fp.created != nil {
			t.Errorf("%s: the read made a cluster", name)
		}
	}
	if _, ok := planck.Provider(clusterOnlyProvider{&fakeProvider{}}).(planck.ClusterReader); ok {
		t.Error("clusterOnlyProvider shows the fake's cluster read")
	}

	errStopped, errCloud := errors.New("the caller stopped waiting"), errors.New("the cloud said something else")
	for name, row := range map[string]struct{ createErr, want error }{
		"the context's own error": {nil, context.Canceled},
		"a scripted error":        {errCloud, errCloud},
	} {
		ctx, cancel := context.WithCancelCause(t.Context())
		waits := 0
		fp := &fakeProvider{createErr: row.createErr, createWaits: func() { waits++; cancel(errStopped) }}
		c, err := fp.CreateCluster(ctx, spec)
		if c != nil || !errors.Is(err, row.want) || waits != 1 || fp.created == nil {
			t.Errorf("%s: a waiting create = %v, %v after %d waits; want %v", name, c, err, waits, row.want)
		}
		if _, bounded := fp.createCtx.Deadline(); bounded || !errors.Is(context.Cause(fp.createCtx), errStopped) {
			t.Errorf("%s: the create's context has a deadline %t, and ended by %v", name, bounded, context.Cause(fp.createCtx))
		}
	}
}

func registerFake(t *testing.T, f *fakeProvider) string {
	t.Helper()
	return registerProvider(t, f)
}

// providerSeq keeps every provider registerProvider registers unique:
// planck.Register panics on a name it already holds, and a test run again in
// one process (-count) registers again.
var providerSeq atomic.Int64

func registerProvider(t *testing.T, p planck.Provider) string {
	t.Helper()
	name := fmt.Sprintf("fake-%s-%d", strings.ReplaceAll(t.Name(), "/", "-"), providerSeq.Add(1))
	planck.Register(name, func(planck.Config) (planck.Provider, error) { return p, nil })
	return name
}

func newInstallEnv(t *testing.T, mode output.Mode) (*Env, *bytes.Buffer, *bytes.Buffer, config.Dir) {
	t.Helper()
	// A fresh subdir (not the 0755 temp dir itself) so Ensure creates it 0700.
	dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
	var out, errb bytes.Buffer
	env := &Env{
		Out: &out, Err: &errb, In: strings.NewReader(""),
		Printer:   &output.Printer{Mode: mode, Out: &out, Err: &errb},
		Config:    &config.Config{},
		ConfigDir: dir,
	}
	return env, &out, &errb, dir
}

// installKeyJSON is a service-account key file's JSON, made once per test
// binary: a Google key's shape with an RSA key in PKCS#8 PEM, as
// credentials.yaml holds a Google-made key, its email a fixed installer's.
var installKeyJSON = sync.OnceValues(func() ([]byte, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]string{
		"type": "service_account", "client_email": "installer@proj-1.iam.gserviceaccount.com",
		"private_key_id": "install-test", "private_key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
	})
})

func assertPerm(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Errorf("%s perm = %#o, want %#o", path, got, want)
	}
}

// serviceAccountKeyPEM is one RSA key in PKCS#8 PEM, made once per test
// binary, that every serviceAccountKeyJSON key carries.
var serviceAccountKeyPEM = sync.OnceValues(func() (string, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return "", err
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return "", err
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})), nil
})

// serviceAccountKeyJSON is a service-account key file's JSON of
// installKeyJSON's shape whose client_email is email: a Google key's
// fields, with an RSA key in PKCS#8 PEM, Google's token endpoint and
// universe by default. It serves keys of other accounts, and of an
// install's drawn writer, for fallback 3's Google-made key.
func serviceAccountKeyJSON(t *testing.T, email string) []byte {
	t.Helper()
	key, err := serviceAccountKeyPEM()
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(map[string]string{
		"type": "service_account", "client_email": email,
		"private_key_id": "install-test", "private_key": key,
	})
	if err != nil {
		t.Fatal(err)
	}
	return b
}
