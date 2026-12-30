package cli

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/datasphere"
	dskeyholder "github.com/sofmon/farcast/datasphere/keyholder"
	"github.com/sofmon/farcast/farsight/cli/internal/keyholder"
	fldeploy "github.com/sofmon/farcast/fatline/deploy"
	"github.com/sofmon/farcast/fatline/policy"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/goccy/go-yaml"
	dsdeploy "github.com/sofmon/farcast/datasphere/deploy"
	"github.com/sofmon/farcast/farsight/cli/internal/cluster"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/manifest/parser"
	"github.com/sofmon/farcast/planck"
	pbuild "github.com/sofmon/farcast/planck/build"
	pfetch "github.com/sofmon/farcast/planck/fetch"
	tcdeploy "github.com/sofmon/farcast/technocore/deploy"
	"github.com/sofmon/farcast/technocore/kernel"
	tkube "github.com/sofmon/farcast/technocore/kube"
)

const (
	fetcherDigest = "cgr.dev/chainguard/git@sha256:" +
		"dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"
	testCommit = "4f2a9c1e8b7d6a5f4e3c2b1a0f9e8d7c6b5a4938"
	testBranch = "refs/heads/main"
)

const twoAppManifest = `name: my-platform
apps:
  - name: api
    containerfile: services/api/Containerfile
    context: services/api
    external:
      - host: api.stripe.com
        reason: payment processing
      - host: sentry.io
        reason: error reporting
  - name: web
    containerfile: services/web/Containerfile
`

// fakeRunCluster answers each Job according to what it is: the fetch prints a
// manifest and reports a commit, a build reports a digest.
type fakeRunCluster struct {
	manifest string
	report   string

	applied    []string
	waited     []string
	rollouts   []string
	tails      []int
	jobs       map[string]bool
	configMaps map[string]string

	buildFails bool
	// buildLogs is what a failing build printed. It defaults to something
	// unremarkable so a test that cares about the OUTPUT has to say so.
	buildLogs  string
	fetchFails bool
	applyErr   error
	// applyErrOn fails only an apply whose stream contains this.
	applyErrOn string
	// rolloutErr fails every rollout, and rolloutErrs the one of ns/name.
	rolloutErr  error
	rolloutErrs map[string]error
	// uidReads counts the writer's preflight reads (A20-11), and uidErr
	// answers them.
	uidReads int
	uidErr   error
	// waitErr fails every WaitJob after the Job was applied, as the cluster
	// client does when it cannot read the Job.
	waitErr error

	// cmErrs fails ConfigMapValue for ns/name/key, answering found as
	// given: the cluster client answers a 403 found false, and a ConfigMap
	// without the key found true (A28-4).
	cmErrs map[string]cmFailure
	// namespaces is what Namespaces lists, and nsErr fails it. The target
	// namespace is absent unless listed, so every application is new.
	namespaces []string
	nsErr      error
	// deployments answers DeploymentState by ns/name, and deployErrs fails
	// it; an application in neither is absent, as the cluster client
	// answers a 404 Status.
	deployments map[string]cluster.DeploymentState
	deployErrs  map[string]error
	stateReads  []string
	// onBuild runs as a build's WaitJob is asked, before it answers: the
	// kernel acting while the builds run (A23-2).
	onBuild func(job string)
	// jobUIDs is the uid WaitJob answers for a Job, by name; "" when unset.
	jobUIDs map[string]string
	// rvs is the resourceVersion ConfigMapData answers for ns/name, and
	// dataErrs fails it.
	rvs      map[string]string
	dataErrs map[string]error
	// workloads is what Workloads lists, by namespace.
	workloads map[string][]cluster.Workload
	// uid is farcast-system's uid, as NamespaceUID answers it.
	uid string
	// gone is the Jobs JobState answers absent although they were applied:
	// a fetch Job whose time ran out. jobStateErr fails JobState.
	gone        map[string]bool
	jobStateErr error
	// jobStates counts JobState's reads.
	jobStates int
	// workloadReads is each namespace Workloads listed, and workloadsErr
	// fails it.
	workloadReads []string
	endless       bool // a list of farcast-system had no limit in time
	workloadsErr  error
	// appliedAt is the resourceVersion each ApplyAt was given, in order, a
	// refused one's included; onApplyAt runs as ApplyAt is called, before it
	// answers: another writer acting between run's re-read of the egress
	// policy and its apply.
	appliedAt []string
	onApplyAt func()
	// accounts are the ServiceAccounts its farcast-system holds, by name,
	// at their uids (accountMeta), none when nil; metaReads is each one
	// read, and metaErr, when set, answers every read (design §33, A33-18).
	accounts  map[string]string
	metaReads []string
	metaErr   error
	// createAccount is the uid an applied stream that holds the builder's
	// ServiceAccount creates it at, when farcast-system does not hold it
	// yet, as the API server would; "" creates none.
	createAccount string
}

func (f *fakeRunCluster) GetMeta(_ context.Context, k kube.Kind, namespace, name string) (kube.Object, error) {
	f.metaReads = append(f.metaReads, namespace+"/"+name)
	if f.metaErr != nil {
		return kube.Object{}, f.metaErr
	}
	return accountMeta(f.accounts, k, namespace, name)
}

type cmFailure struct {
	found bool
	err   error
}

func (f *fakeRunCluster) NamespaceUID(context.Context, string) (string, error) {
	f.uidReads++
	return f.uid, f.uidErr
}

// JobState answers a Job that was applied, and not gone, as there, with its
// uid; any other as absent, as the cluster client answers a 404 Status.
func (f *fakeRunCluster) JobState(_ context.Context, _, name string) (cluster.JobResult, bool, error) {
	f.jobStates++
	if f.jobStateErr != nil {
		return cluster.JobResult{}, false, f.jobStateErr
	}
	if !f.jobs[name] || f.gone[name] {
		return cluster.JobResult{}, false, nil
	}
	return cluster.JobResult{Succeeded: true, UID: f.jobUIDs[name]}, true, nil
}

func (f *fakeRunCluster) Apply(_ context.Context, m []byte) error {
	checkApplied(m)
	return f.record(m)
}

// ApplyAt is Apply of one document at a resourceVersion, as the cluster
// client's is (ADR 0023 M2.7, A30-40 as A31-2 amends it). The manifest is
// checked as cluster.ApplyAt splits it, with rv allowed, and then held to
// the API server's answers: a document carrying a resourceVersion other than
// the one ConfigMapData answers for a ConfigMap that is there is refused with
// a 409, tkube.ErrConflict, and is not in applied, since nothing was written;
// for one that is absent it is created, as the server recreates a deleted
// one; and one carrying none is applied with no precondition.
func (f *fakeRunCluster) ApplyAt(ctx context.Context, m []byte, rv string) error {
	f.appliedAt = append(f.appliedAt, rv)
	if f.onApplyAt != nil {
		f.onApplyAt()
	}
	checkApplied(m, kube.AllowResourceVersion(rv))
	var doc struct {
		Metadata struct {
			Name            string `yaml:"name"`
			Namespace       string `yaml:"namespace"`
			ResourceVersion string `yaml:"resourceVersion"`
		} `yaml:"metadata"`
	}
	if err := yaml.Unmarshal(m, &doc); err != nil {
		return err
	}
	md := doc.Metadata
	if _, stored, found, _ := f.ConfigMapData(ctx, md.Namespace, md.Name); md.ResourceVersion != "" && found && md.ResourceVersion != stored {
		return fmt.Errorf("test: the apply of ConfigMap %s/%s answered 409, the object has been modified: %w", md.Namespace, md.Name, tkube.ErrConflict)
	}
	return f.record(m)
}

// record is what Apply and ApplyAt do with a manifest they take: it is
// applied, each Job in it is there, and the answer is applyErr, or
// applyErrOn's refusal.
func (f *fakeRunCluster) record(m []byte) error {
	f.applied = append(f.applied, string(m))
	if f.jobs == nil {
		f.jobs = map[string]bool{}
	}
	for _, d := range strings.Split(string(m), "\n---\n") {
		var doc struct {
			Kind     string `yaml:"kind"`
			Metadata struct {
				Name string `yaml:"name"`
			} `yaml:"metadata"`
		}
		if yaml.Unmarshal([]byte(d), &doc) == nil && doc.Kind == "Job" {
			f.jobs[doc.Metadata.Name] = true
		}
		if doc.Kind == "ServiceAccount" && doc.Metadata.Name == pbuild.ServiceAccount && f.createAccount != "" {
			if f.accounts == nil {
				f.accounts = map[string]string{}
			}
			if _, ok := f.accounts[doc.Metadata.Name]; !ok {
				f.accounts[doc.Metadata.Name] = f.createAccount
			}
		}
	}
	if f.applyErrOn != "" && strings.Contains(string(m), f.applyErrOn) {
		return errors.New("the API server said no")
	}
	return f.applyErr
}

// WaitJob refuses to answer for a Job that was never created.
//
// A fake that answered by name PREFIX would let a caller wait on a Job the
// renderer did not produce — which is exactly the defect this caught: the ref
// is defaulted inside Render before the Job is named, so a caller deriving the
// name from its own config watched something that did not exist. Against a
// real cluster that is a timeout, and a timeout reads like a slow clone.
func (f *fakeRunCluster) WaitJob(_ context.Context, ns, name string, _ time.Duration) (cluster.JobResult, error) {
	f.waited = append(f.waited, name)
	if !f.jobs[name] {
		return cluster.JobResult{}, fmt.Errorf("no Job %q was ever applied; applied: %v", name, f.jobs)
	}
	if f.waitErr != nil {
		return cluster.JobResult{}, f.waitErr
	}
	uid := f.jobUIDs[name]
	if strings.HasPrefix(name, "fetch-") {
		return cluster.JobResult{Succeeded: !f.fetchFails, Message: f.report, UID: uid}, nil
	}
	if f.onBuild != nil {
		f.onBuild(name)
	}
	if f.buildFails {
		return cluster.JobResult{Succeeded: false, Message: "boom", UID: uid}, nil
	}
	return cluster.JobResult{Succeeded: true, Message: "sha256:" + strings.Repeat("c", 64), UID: uid}, nil
}

// JobLogs honours the tail it is asked for, because a fetch's whole output IS
// the manifest: a caller that asks for the last N lines of it gets a document
// that parses and is missing its first applications.
func (f *fakeRunCluster) JobLogs(_ context.Context, _, job string, lines int) (string, error) {
	body := "build output\n"
	if f.buildLogs != "" {
		body = f.buildLogs
	}
	if strings.HasPrefix(job, "fetch-") {
		body = f.manifest
	}
	f.tails = append(f.tails, lines)
	if lines <= 0 {
		return body, nil
	}
	split := strings.SplitAfter(body, "\n")
	if len(split) > lines {
		split = split[len(split)-lines:]
	}
	return strings.Join(split, ""), nil
}

// ConfigMapValue answers the egress-policy read. An empty map is an instance
// that has never deployed an application.
func (f *fakeRunCluster) ConfigMapValue(_ context.Context, ns, name, key string) (string, bool, error) {
	if e, failed := f.cmErrs[ns+"/"+name+"/"+key]; failed {
		return "", e.found, e.err
	}
	v, ok := f.configMaps[ns+"/"+name+"/"+key]
	return v, ok, nil
}

// ConfigMapData answers from configMaps too: a ConfigMap is there when one
// of its keys is, and its data is every key under ns/name. Its
// resourceVersion is rvs[ns/name].
func (f *fakeRunCluster) ConfigMapData(_ context.Context, ns, name string) (map[string]string, string, bool, error) {
	if err := f.dataErrs[ns+"/"+name]; err != nil {
		return nil, "", false, err
	}
	var data map[string]string
	for k, v := range f.configMaps {
		if key, ok := strings.CutPrefix(k, ns+"/"+name+"/"); ok {
			if data == nil {
				data = map[string]string{}
			}
			data[key] = v
		}
	}
	if data == nil {
		return nil, "", false, nil
	}
	return data, f.rvs[ns+"/"+name], true, nil
}

func (f *fakeRunCluster) Namespaces(context.Context) ([]string, error) {
	return f.namespaces, f.nsErr
}

func (f *fakeRunCluster) Workloads(ctx context.Context, ns string) ([]cluster.Workload, error) {
	if _, limited := ctx.Deadline(); ns == routes.Namespace && !limited {
		f.endless = true
	}
	f.workloadReads = append(f.workloadReads, ns)
	return f.workloads[ns], f.workloadsErr
}

func (f *fakeRunCluster) NewestPod(context.Context, string, string) (time.Time, bool, error) {
	return time.Time{}, false, nil
}

func (f *fakeRunCluster) DeploymentState(_ context.Context, ns, name string) (cluster.DeploymentState, error) {
	f.stateReads = append(f.stateReads, ns+"/"+name)
	if err := f.deployErrs[ns+"/"+name]; err != nil {
		return cluster.DeploymentState{}, err
	}
	return f.deployments[ns+"/"+name], nil
}

func (f *fakeRunCluster) RolloutStatus(_ context.Context, ns, name string, _ time.Duration) error {
	f.rollouts = append(f.rollouts, ns+"/"+name)
	if err := f.rolloutErrs[ns+"/"+name]; err != nil {
		return err
	}
	return f.rolloutErr
}

func reportFor(manifest string) string {
	sum := sha256.Sum256([]byte(manifest))
	return "commit=" + testCommit + " manifest=sha256:" + hex.EncodeToString(sum[:])
}

func newFakeRun(manifest string) *fakeRunCluster {
	return &fakeRunCluster{manifest: manifest, report: reportFor(manifest)}
}

func runnableInstance(t *testing.T, dir config.Dir, name string) *config.InstanceMetadata {
	t.Helper()
	meta := buildableInstance(t, dir, name)
	meta.Kernel = &config.Kernel{Deployed: true, Applied: true, Namespaces: []string{"farcast-system"}}
	meta.CostLimit = config.CostLimit{Amount: 500, Currency: "USD", Period: "monthly"}
	if err := dir.SaveInstanceMetadata(name, meta); err != nil {
		t.Fatal(err)
	}
	return meta
}

func runCmd(f *fakeRunCluster) *runCommand {
	c := &runCommand{assumeYes: true}
	c.newCluster = func(clusterRef) (runCluster, error) { return f, nil }
	c.newBuilder = func(func(string)) imageBuilder { return &fakeBuilder{} }
	// The deploy plan's push grant reads the provider (A33-22): the fixture
	// number, and every grant missing.
	c.openProvider = providerOf(&fakeProvider{})
	c.fetcherImage, c.builderImage = fetcherDigest, builderDigest
	// No test dials a real tunnel. Without this the default seam reaches for
	// the network and waits out a connect timeout — which is slow, is flaky
	// when something IS listening, and makes a unit suite depend on the
	// machine it runs on. A test that wants a keyholder injects one.
	c.newKeyholder = func(context.Context, *Env, string) (sealStateClient, func(), error) {
		return nil, nil, errors.New("no tunnel in this test")
	}
	return c
}

// applied returns the one applied stream containing the marker, and fails if
// there is not exactly one. Grepping the whole transcript is how the 4.2 walk
// produced three false passes.
func appliedWith(t *testing.T, f *fakeRunCluster, marker string) string {
	t.Helper()
	var hits []string
	for _, s := range f.applied {
		if strings.Contains(s, marker) {
			hits = append(hits, s)
		}
	}
	if len(hits) != 1 {
		t.Fatalf("%d applied streams contain %q, want 1", len(hits), marker)
	}
	return hits[0]
}

// docsIn parses an applied stream into (kind, name) pairs.
//
// Parsed, not grepped. The fetch's own NetworkPolicy carries a comment naming
// "farcast-builder" to explain why it is NOT that account, and a test that
// searched the text for it would report a build that never happened — which is
// the false pass the 4.2 walk produced three times.
func docsIn(t *testing.T, stream string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, d := range strings.Split(stream, "\n---\n") {
		if strings.TrimSpace(d) == "" {
			continue
		}
		var m struct {
			Kind     string `yaml:"kind"`
			Metadata struct {
				Name      string `yaml:"name"`
				Namespace string `yaml:"namespace"`
			} `yaml:"metadata"`
		}
		if err := yaml.Unmarshal([]byte(d), &m); err != nil {
			t.Fatalf("an applied document is not valid YAML: %v\n%s", err, d)
		}
		out[m.Kind+"/"+m.Metadata.Name] = m.Metadata.Namespace
	}
	return out
}

// applyedKinds is every (kind, name) the run applied, across all streams.
func appliedKinds(t *testing.T, f *fakeRunCluster) map[string]string {
	t.Helper()
	all := map[string]string{}
	for _, s := range f.applied {
		for k, v := range docsIn(t, s) {
			all[k] = v
		}
	}
	return all
}

func builtAnything(t *testing.T, f *fakeRunCluster) bool {
	t.Helper()
	for name := range appliedKinds(t, f) {
		if strings.HasPrefix(name, "Job/build-") || strings.HasPrefix(name, "Deployment/") {
			return true
		}
	}
	return false
}

// The property the whole design turns on: the operator approves what the
// instance READ, and what gets built is that same commit — never the branch,
// which may have moved between the two clones (ADR 0010 decision 11).
func TestRunBuildsTheCommitItRead(t *testing.T) {
	dir := config.Dir(t.TempDir())
	runnableInstance(t, dir, "p43")
	env, _ := testEnv(dir, output.ModeHuman)

	f := newFakeRun(twoAppManifest)
	c := runCmd(f)
	if err := c.Run(context.Background(), env, []string{"p43", "github.com/example/my-platform"}); err != nil {
		t.Fatal(err)
	}

	for _, app := range []string{"api", "web"} {
		job := pbuild.JobName("my-platform", app)
		stream := appliedWith(t, f, "name: "+job+"\n")
		if !strings.Contains(stream, "--context=git://github.com/example/my-platform#"+testCommit) {
			t.Errorf("the build of %s is not pinned to the commit that was read:\n%s", app, stream)
		}
		if strings.Contains(stream, "#"+testBranch) || strings.Contains(stream, "#refs/heads/") {
			t.Errorf("the build of %s clones a branch, so a push between the read and the build changes what runs", app)
		}
	}
}

// A read whose bytes do not match the digest the instance computed is not a
// read. Nothing may be built from it, because the operator would be approving
// one thing and deploying another.
func TestRunRefusesAManifestThatDidNotArriveWhole(t *testing.T) {
	dir := config.Dir(t.TempDir())
	runnableInstance(t, dir, "p43")
	env, _ := testEnv(dir, output.ModeHuman)

	f := newFakeRun(twoAppManifest)
	f.manifest = twoAppManifest + "  - name: smuggled\n    containerfile: x/Containerfile\n"

	c := runCmd(f)
	err := c.Run(context.Background(), env, []string{"p43", "github.com/example/my-platform"})
	if err == nil {
		t.Fatal("run accepted a manifest that does not match the digest the instance reported")
	}
	if !strings.Contains(err.Error(), "hashes to") {
		t.Errorf("unhelpful error: %v", err)
	}
	if builtAnything(t, f) {
		t.Errorf("something was built or deployed despite the manifest failing verification: %v", appliedKinds(t, f))
	}
}

// The gate is the declarations. Every host and every reason has to be in front
// of the operator, because FatLine will allow exactly these and nothing else.
func TestTheGateShowsEveryDeclarationAndWhatItIsFor(t *testing.T) {
	dir := config.Dir(t.TempDir())
	meta := runnableInstance(t, dir, "p43")

	m, err := parseTestManifest(twoAppManifest)
	if err != nil {
		t.Fatal(err)
	}
	rev := review{
		Instance: "p43", Repo: "https://github.com/example/my-platform", Namespace: "my-platform",
		Manifest:        *m,
		Report:          pfetch.Report{Commit: testCommit, ManifestDigest: "sha256:" + strings.Repeat("e", 64)},
		FatLineDeployed: true, Limit: meta.CostLimit, Floor: floorNow(meta),
	}
	var b strings.Builder
	rev.print(&b)
	shown := b.String()

	for _, want := range []string{
		testCommit,
		"sha256:" + strings.Repeat("e", 64),
		"api.stripe.com", "payment processing",
		"sentry.io", "error reporting",
		"api", "web",
		"services/api/Containerfile",
	} {
		if !strings.Contains(shown, want) {
			t.Errorf("the review never shows %q:\n%s", want, shown)
		}
	}
	if !strings.Contains(shown, "reaches nothing outside the instance") {
		t.Errorf("an app with no declarations is not shown as reaching nothing:\n%s", shown)
	}
}

// FatLine is the only way out. Declaring hosts on an instance that has no
// tunnel is a deployment that will not work, and saying so before the build
// costs money is the point of a gate.
func TestTheGateWarnsWhenThereIsNoWayOut(t *testing.T) {
	m, err := parseTestManifest(twoAppManifest)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	review{Instance: "p43", Manifest: *m, FatLineDeployed: false,
		Limit: config.CostLimit{Amount: 500, Currency: "USD", Period: "monthly"}}.print(&b)
	if !strings.Contains(b.String(), "FatLine is not deployed") {
		t.Errorf("no warning that the declared hosts are unreachable:\n%s", b.String())
	}
}

// A build asks for a whole vCPU and 2 GiB, and Autopilot bills the request. Ten
// applications built in parallel is ten times the burn for the length of the
// slowest, which is a hole in the cost limit rather than a speed-up.
func TestBuildsRunOneAtATime(t *testing.T) {
	dir := config.Dir(t.TempDir())
	runnableInstance(t, dir, "p43")
	env, _ := testEnv(dir, output.ModeHuman)

	f := newFakeRun(twoAppManifest)
	if err := runCmd(f).Run(context.Background(), env, []string{"p43", "github.com/example/my-platform"}); err != nil {
		t.Fatal(err)
	}
	// fetch, api, web — each waited on before the next is applied.
	want := []string{
		pfetch.Config{Repo: "https://github.com/example/my-platform"}.Job(),
		pbuild.JobName("my-platform", "api"),
		pbuild.JobName("my-platform", "web"),
	}
	if len(f.waited) != len(want) {
		t.Fatalf("waited on %v, want %v", f.waited, want)
	}
	for i := range want {
		if f.waited[i] != want[i] {
			t.Errorf("waited on %q at position %d, want %q", f.waited[i], i, want[i])
		}
	}
}

func TestApplicationsAreDeployedByDigestNotByTag(t *testing.T) {
	dir := config.Dir(t.TempDir())
	runnableInstance(t, dir, "p43")
	env, _ := testEnv(dir, output.ModeHuman)

	f := newFakeRun(twoAppManifest)
	if err := runCmd(f).Run(context.Background(), env, []string{"p43", "github.com/example/my-platform"}); err != nil {
		t.Fatal(err)
	}
	workloads := appliedWith(t, f, "kind: Deployment")
	for _, line := range strings.Split(workloads, "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "image:") {
			continue
		}
		if !strings.Contains(trimmed, "@sha256:") {
			t.Errorf("deployed by tag, not digest: %s", trimmed)
		}
		if strings.Contains(trimmed, ":"+shortCommit(testCommit)+"@") {
			t.Errorf("the reference keeps both a tag and a digest: %s", trimmed)
		}
	}
}

func TestRunMetersWhatItDeployed(t *testing.T) {
	dir := config.Dir(t.TempDir())
	runnableInstance(t, dir, "p43")
	env, _ := testEnv(dir, output.ModeHuman)

	f := newFakeRun(twoAppManifest)
	if err := runCmd(f).Run(context.Background(), env, []string{"p43", "github.com/example/my-platform"}); err != nil {
		t.Fatal(err)
	}
	// The kernel's own list, not one of the per-app ConfigMaps the translator
	// also emits.
	list := "ConfigMap/" + kernel.DefaultNamespacesName
	if ns, ok := appliedKinds(t, f)[list]; !ok {
		t.Fatalf("the kernel's namespace list was never applied: %v", appliedKinds(t, f))
	} else if ns != tcdeploy.DefaultNamespace {
		t.Errorf("the kernel's namespace list went to %q, want %q", ns, tcdeploy.DefaultNamespace)
	}
	if !strings.Contains(appliedWith(t, f, "ConfigMap\nmetadata:\n  name: "+kernel.DefaultNamespacesName), "my-platform") {
		t.Error("the kernel's namespace list does not mention the new namespace")
	}
	meta, err := dir.LoadInstanceMetadata("p43")
	if err != nil {
		t.Fatal(err)
	}
	if !contains(meta.Kernel.Namespaces, "my-platform") {
		t.Errorf("local state does not record %q as metered: %v", "my-platform", meta.Kernel.Namespaces)
	}
}

// An instance with no kernel is refused before anything is read. The read,
// every build and the workloads all bill, and a namespace the kernel does not
// meter is neither counted against the limit nor stoppable by it. It used to
// deploy and print NOT METERED — after the money was already being spent.
func TestRunWithoutAKernelRefusesBeforeAnythingIsSpent(t *testing.T) {
	for name, kernel := range map[string]*config.Kernel{
		"no kernel recorded":     nil,
		"recorded, not deployed": {},
		// Recorded before the apply, and the apply failed.
		"recorded, never applied": {Deployed: true},
	} {
		t.Run(name, func(t *testing.T) {
			dir := config.Dir(t.TempDir())
			meta := buildableInstance(t, dir, "p43")
			meta.CostLimit = config.CostLimit{Amount: 500, Currency: "USD", Period: "monthly"}
			meta.Kernel = kernel
			if err := dir.SaveInstanceMetadata("p43", meta); err != nil {
				t.Fatal(err)
			}
			env, out := testEnv(dir, output.ModeHuman)
			f := newFakeRun(twoAppManifest)
			c := runCmd(f)
			fb := &fakeBuilder{}
			c.newBuilder = func(func(string)) imageBuilder { return fb }
			c.fetcherImage = "cgr.dev/chainguard/git:latest-dev" // a tag: resolving it would be the first thing spent

			err := c.Run(context.Background(), env, []string{"p43", "github.com/example/my-platform"})
			if err == nil || !strings.Contains(err.Error(), "farcast kernel deploy p43") {
				t.Fatalf("run = %v; want a refusal naming 'farcast kernel deploy p43'", err)
			}
			if len(f.applied) != 0 || len(f.waited) != 0 || len(fb.resolved) != 0 {
				t.Errorf("run spent before refusing: %d applied, %d waited, %d resolved", len(f.applied), len(f.waited), len(fb.resolved))
			}
			if got, err := dir.LoadInstanceMetadata("p43"); err != nil || got.Toolchain != nil {
				t.Errorf("run recorded a toolchain before refusing: %+v, %v", got.Toolchain, err)
			}
			if out.Len() != 0 {
				t.Errorf("run printed a result for a deploy it refused:\n%s", out.String())
			}
		})
	}
}

// The NOT METERED report stays for the one way it can still happen: the
// workloads applied and the metering of their namespace then failed. It must
// say how to fix it.
func TestRunThatCannotMeterSaysSoLoudly(t *testing.T) {
	dir := config.Dir(t.TempDir())
	runnableInstance(t, dir, "p43")
	env, out := testEnv(dir, output.ModeHuman)
	f := newFakeRun(twoAppManifest)
	f.applyErrOn = "ConfigMap\nmetadata:\n  name: " + kernel.DefaultNamespacesName
	if err := runCmd(f).Run(context.Background(), env, []string{"p43", "github.com/example/my-platform"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "NOT METERED") || !strings.Contains(out.String(), "farcast kernel meter p43 my-platform") {
		t.Errorf("a deployment nothing is counting did not say so, or how to fix it:\n%s", out.String())
	}
	if _, ok := appliedKinds(t, f)["Deployment/api"]; !ok {
		t.Errorf("the workloads were not applied: %v", appliedKinds(t, f))
	}
	meta, err := dir.LoadInstanceMetadata("p43")
	if err != nil {
		t.Fatal(err)
	}
	if contains(meta.Kernel.Namespaces, "my-platform") {
		t.Errorf("a namespace whose metering failed is recorded as metered: %v", meta.Kernel.Namespaces)
	}
}

func TestRunRecordsTheReviewedImagesSoTheNextRunNeedNotBeTold(t *testing.T) {
	dir := config.Dir(t.TempDir())
	runnableInstance(t, dir, "p43")
	env, _ := testEnv(dir, output.ModeHuman)

	f := newFakeRun(twoAppManifest)
	if err := runCmd(f).Run(context.Background(), env, []string{"p43", "github.com/example/my-platform"}); err != nil {
		t.Fatal(err)
	}
	meta, err := dir.LoadInstanceMetadata("p43")
	if err != nil {
		t.Fatal(err)
	}
	if meta.Toolchain == nil || meta.Toolchain.Fetcher != fetcherDigest || meta.Toolchain.Builder != builderDigest {
		t.Fatalf("the reviewed images were not recorded: %+v", meta.Toolchain)
	}

	// And a second run, told nothing, uses them.
	f2 := newFakeRun(twoAppManifest)
	c2 := &runCommand{assumeYes: true}
	c2.newCluster = func(clusterRef) (runCluster, error) { return f2, nil }
	c2.newBuilder = func(func(string)) imageBuilder { return &fakeBuilder{} }
	c2.openProvider = providerOf(&fakeProvider{})
	if err := c2.Run(context.Background(), env, []string{"p43", "github.com/example/my-platform"}); err != nil {
		t.Fatalf("a second run had to be told the images again: %v", err)
	}
	if !strings.Contains(appliedWith(t, f2, "farcast-fetcher\n"), fetcherDigest) {
		t.Error("the recorded fetcher image was not used")
	}
}

func TestRunRefusesAnUnpinnedImage(t *testing.T) {
	for name, mutate := range map[string]func(*runCommand){
		"an unpinned fetcher": func(c *runCommand) { c.fetcherImage = "cgr.dev/chainguard/git:latest-dev" },
		"an unpinned builder": func(c *runCommand) { c.builderImage = "cgr.dev/chainguard/kaniko:latest" },
		"no fetcher at all":   func(c *runCommand) { c.fetcherImage = "" },
		"no builder at all":   func(c *runCommand) { c.builderImage = "" },
	} {
		t.Run(name, func(t *testing.T) {
			dir := config.Dir(t.TempDir())
			runnableInstance(t, dir, "p43")
			env, _ := testEnv(dir, output.ModeHuman)
			f := newFakeRun(twoAppManifest)
			c := runCmd(f)
			mutate(c)
			if err := c.Run(context.Background(), env, []string{"p43", "github.com/example/my-platform"}); err == nil {
				t.Fatalf("run accepted %s", name)
			}
			if len(f.applied) != 0 {
				t.Errorf("%s still reached the cluster", name)
			}
		})
	}
}

func TestRepoURL(t *testing.T) {
	for in, want := range map[string]string{
		"github.com/user/repo":          "https://github.com/user/repo",
		"https://github.com/user/repo":  "https://github.com/user/repo",
		"github.com/user/repo/":         "https://github.com/user/repo",
		"  github.com/user/repo  ":      "https://github.com/user/repo",
		"gitlab.example.test/a/b/c":     "https://gitlab.example.test/a/b/c",
		"https://github.com/user/repo/": "https://github.com/user/repo",
	} {
		got, err := repoURL(in)
		if err != nil {
			t.Errorf("repoURL(%q): %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("repoURL(%q) = %q, want %q", in, got, want)
		}
	}
	for _, in := range []string{
		"", "  ",
		"http://github.com/user/repo",
		"git://github.com/user/repo",
		"ssh://git@github.com/user/repo",
		"git@github.com:user/repo.git",
		"/home/me/repo",
		"./repo",
		"justaword",
		"nodots/path",
	} {
		if got, err := repoURL(in); err == nil {
			t.Errorf("repoURL(%q) = %q, want an error", in, got)
		}
	}
}

func TestAbortingBuildsNothing(t *testing.T) {
	dir := config.Dir(t.TempDir())
	runnableInstance(t, dir, "p43")
	env, _ := testEnv(dir, output.ModeHuman)

	f := newFakeRun(twoAppManifest)
	c := runCmd(f)
	c.assumeYes = false // stdin is not a terminal, so it cannot be approved

	if err := c.Run(context.Background(), env, []string{"p43", "github.com/example/my-platform"}); err == nil {
		t.Fatal("a non-interactive run without --yes deployed without approval")
	}
	if builtAnything(t, f) {
		t.Errorf("something was built or deployed without approval: %v", appliedKinds(t, f))
	}
}

// A failed build stops everything. Deploying the applications that did build
// would leave half a manifest running, which is neither the old deployment nor
// the new one.
func TestAFailedBuildDeploysNothing(t *testing.T) {
	dir := config.Dir(t.TempDir())
	runnableInstance(t, dir, "p43")
	env, _ := testEnv(dir, output.ModeHuman)

	f := newFakeRun(twoAppManifest)
	f.buildFails = true
	err := runCmd(f).Run(context.Background(), env, []string{"p43", "github.com/example/my-platform"})
	if err == nil {
		t.Fatal("a failed build was not reported")
	}
	for name := range appliedKinds(t, f) {
		if strings.HasPrefix(name, "Deployment/") {
			t.Errorf("%s was deployed after a build failed", name)
		}
	}
	if len(f.rollouts) != 0 {
		t.Errorf("waited for rollouts after a build failed: %v", f.rollouts)
	}
}

func TestStorageIsWiredWhenTheInstanceHasAKeyholder(t *testing.T) {
	dir := config.Dir(t.TempDir())
	meta := runnableInstance(t, dir, "p43")
	meta.Keyholder = &config.Keyholder{Deployed: true}
	if err := dir.SaveInstanceMetadata("p43", meta); err != nil {
		t.Fatal(err)
	}
	mintKeyring(t, dir, "p43")
	env, _ := testEnv(dir, output.ModeHuman)

	f := newFakeRun(twoAppManifest)
	if err := runCmd(f).Run(context.Background(), env, []string{"p43", "github.com/example/my-platform"}); err != nil {
		t.Fatal(err)
	}
	workloads := appliedWith(t, f, "kind: Deployment")
	for _, want := range []string{"FARCAST_STORAGE_SCOPE", "BEGIN CERTIFICATE"} {
		if !strings.Contains(workloads, want) {
			t.Errorf("storage is not wired into the translated workloads: no %s", want)
		}
	}
	// Each application is also given its identity on the data path, minted
	// from this machine's CA key (ADR 0018 decision 1), in its own Secret.
	for _, app := range []string{"api", "web"} {
		data := egressSecretData(t, f, app)
		for key, want := range map[string]string{
			"FARCAST_STORAGE_CLIENT_CERT": "-----BEGIN CERTIFICATE-----",
			"FARCAST_STORAGE_CLIENT_KEY":  "-----BEGIN PRIVATE KEY-----",
		} {
			if !strings.HasPrefix(data[key], want) {
				t.Errorf("no storage identity reached %s: %s does not start with %s", app, key, want)
			}
		}
	}
}

// A machine without the CA key cannot mint an application's storage identity,
// and must say so rather than deploy an application that reaches nothing.
// It says so before anything is built (ADR 0023 M2.6d, A23-51 item 5,
// A28-9): only the manifest read was applied, no scope was minted into the
// keyring, and nothing was deployed. An empty ca.key, which SaveInstanceMTLS
// writes for material with no CA key, is no key, as a missing one is not.
func TestRunRefusesStorageWithoutTheCAKey(t *testing.T) {
	for _, row := range []struct {
		name   string
		remove func(t *testing.T, dir config.Dir, mtls config.MTLSMaterial)
	}{
		{"an empty ca.key", func(t *testing.T, dir config.Dir, mtls config.MTLSMaterial) {
			mtls.CAKeyPEM = nil
			if err := dir.SaveInstanceMTLS("p43", mtls); err != nil {
				t.Fatal(err)
			}
		}},
		{"no ca.key", func(t *testing.T, dir config.Dir, _ config.MTLSMaterial) {
			if err := os.Remove(filepath.Join(dir.InstancePath("p43"), "fatline", "ca.key")); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(row.name, func(t *testing.T) {
			dir := config.Dir(t.TempDir())
			meta := runnableInstance(t, dir, "p43")
			meta.Keyholder = &config.Keyholder{Deployed: true}
			if err := dir.SaveInstanceMetadata("p43", meta); err != nil {
				t.Fatal(err)
			}
			mintKeyring(t, dir, "p43")
			mtls, err := dir.LoadInstanceMTLS("p43")
			if err != nil {
				t.Fatal(err)
			}
			row.remove(t, dir, mtls)
			keysBefore, err := dir.LoadInstanceKeyring("p43")
			if err != nil {
				t.Fatal(err)
			}
			env, _ := testEnv(dir, output.ModeHuman)
			f := newFakeRun(twoAppManifest)
			err = runCmd(f).Run(context.Background(), env, []string{"p43", "github.com/example/my-platform"})
			want := `this machine holds no CA key for "p43", so it cannot give applications a storage identity; ` +
				"deploy from the machine that installed the instance"
			if err == nil || err.Error() != want {
				t.Fatalf("err = %v;\nwant %q", err, want)
			}
			// The manifest read, and nothing after it: no build Job, no
			// egress policy, no workload.
			if len(f.applied) != 1 || len(docsIn(t, f.applied[0])) != 3 || !strings.Contains(f.applied[0], "name: fetch-") {
				t.Errorf("applied %d streams, want only the manifest read's:\n%s", len(f.applied), strings.Join(f.applied, "\n=====\n"))
			}
			if builtAnything(t, f) {
				t.Error("a build Job or a Deployment was applied before the refusal")
			}
			keysAfter, err := dir.LoadInstanceKeyring("p43")
			if err != nil {
				t.Fatal(err)
			}
			if string(keysAfter) != string(keysBefore) {
				t.Error("a storage scope was minted into keys.yaml before the refusal")
			}
		})
	}

	// The control: the refusal is about storage. With no keyholder
	// deployed, a machine without the CA key wires no storage and deploys.
	t.Run("no keyholder", func(t *testing.T) {
		dir := config.Dir(t.TempDir())
		runnableInstance(t, dir, "p43")
		if err := os.Remove(filepath.Join(dir.InstancePath("p43"), "fatline", "ca.key")); err != nil {
			t.Fatal(err)
		}
		env, _ := testEnv(dir, output.ModeHuman)
		f := newFakeRun(twoAppManifest)
		if err := runCmd(f).Run(context.Background(), env, []string{"p43", "github.com/example/my-platform"}); err != nil {
			t.Fatalf("a run that wires no storage, without the CA key = %v; want it deployed", err)
		}
		if !builtAnything(t, f) {
			t.Error("nothing was built or deployed")
		}
	})
}

// ADR 0023 M2.6d (A28-9): issueAppLeaves, which issues the real leaves after
// the builds, refuses a CA key emptied since refuseNoCAKey passed in
// refuseNoCAKey's words. Another mTLS file that is missing still fails
// there, after the builds: the residual A28-9 records, whose words are the
// load's.
func TestIssueAppLeavesRefusesAKeyGoneSinceTheCheck(t *testing.T) {
	dir := config.Dir(t.TempDir())
	meta := runnableInstance(t, dir, "p43")
	meta.Keyholder = &config.Keyholder{Deployed: true}
	mtls, err := dir.LoadInstanceMTLS("p43")
	if err != nil {
		t.Fatal(err)
	}
	if noKey, err := refuseNoCAKey(dir, meta); noKey != nil || err != nil {
		t.Fatalf("refuseNoCAKey with the key = %v, %v", noKey, err)
	}
	if ca, issue, err := issueAppLeaves(dir, meta); err != nil || string(ca) != string(mtls.CACertPEM) || issue == nil {
		t.Fatalf("issueAppLeaves with the key = %d bytes of CA, %t, %v; want the CA certificate and an issuer", len(ca), issue != nil, err)
	}

	emptied := mtls
	emptied.CAKeyPEM = nil
	if err := dir.SaveInstanceMTLS("p43", emptied); err != nil {
		t.Fatal(err)
	}
	_, issue, err := issueAppLeaves(dir, meta)
	if err == nil || issue != nil || err.Error() != noCAKey("p43").Error() {
		t.Errorf("issueAppLeaves with an empty ca.key = %t, %v; want %q", issue != nil, err, noCAKey("p43"))
	}

	if err := dir.SaveInstanceMTLS("p43", mtls); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir.InstancePath("p43"), "fatline", "server.key")); err != nil {
		t.Fatal(err)
	}
	if noKey, err := refuseNoCAKey(dir, meta); noKey != nil || err != nil {
		t.Errorf("refuseNoCAKey without server.key = %v, %v; it checks the CA key alone", noKey, err)
	}
	_, issue, err = issueAppLeaves(dir, meta)
	if want := "read the instance CA so applications can verify the key holder: read instances/p43/fatline/server.key: "; err == nil || issue != nil || !strings.HasPrefix(err.Error(), want) {
		t.Errorf("issueAppLeaves without server.key = %t, %v; want %q…", issue != nil, err, want)
	}
}

// ADR 0023 M2.6d (A23-30, A23-47): translate wires each application with the
// CA certificate and the leaf it is given, so a plan can render with
// placeholders and open no key: the leaf issue gives namespace/app reaches
// that application's Secret, and the CA certificate its ConfigMap. With no
// keyholder deployed it asks the issuer for nothing.
func TestTranslateWiresTheLeavesItIsGiven(t *testing.T) {
	m, err := parseTestManifest(twoAppManifest)
	if err != nil {
		t.Fatal(err)
	}
	meta := &config.InstanceMetadata{Name: "p43", Keyholder: &config.Keyholder{Deployed: true}}
	images := map[string]string{"api": "registry.example/app/my-platform/api@" + sha("e"), "web": "registry.example/app/my-platform/web@" + sha("f")}
	credentials := map[string]string{"api": "credential-api", "web": "credential-web"}
	scopes := map[string]datasphere.Scope{"api": {Name: "app-my-platform-api"}, "web": {Name: "app-my-platform-web"}}
	var asked []string
	issue := func(namespace, app string) ([]byte, []byte, error) {
		asked = append(asked, namespace+"/"+app)
		return []byte("leaf-cert-of-" + namespace + "/" + app), []byte("leaf-key-of-" + namespace + "/" + app), nil
	}
	b, err := runCmd(newFakeRun(twoAppManifest)).translate(meta, "my-platform", *m, images, credentials, scopes, []byte("ca-cert-given"), issue, notPublic(t, "p43", "my-platform"))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(asked, []string{"my-platform/api", "my-platform/web"}) {
		t.Errorf("the issuer was asked for %q; want each application once, in manifest order", asked)
	}
	rendered := &fakeRunCluster{applied: []string{string(b)}}
	for _, app := range []string{"api", "web"} {
		data := egressSecretData(t, rendered, app)
		if got, want := data["FARCAST_STORAGE_CLIENT_CERT"], "leaf-cert-of-my-platform/"+app+"\n"; got != want {
			t.Errorf("%s's leaf is %q, not the issuer's %q", app, got, want)
		}
		if got, want := data["FARCAST_STORAGE_CLIENT_KEY"], "leaf-key-of-my-platform/"+app+"\n"; got != want {
			t.Errorf("%s's leaf key is %q, not the issuer's %q", app, got, want)
		}
	}
	if !strings.Contains(string(b), "FARCAST_STORAGE_CA: |\n    ca-cert-given\n") {
		t.Errorf("the CA certificate given is not the one wired:\n%s", b)
	}

	asked = nil
	if _, err := runCmd(newFakeRun(twoAppManifest)).translate(&config.InstanceMetadata{Name: "p43"}, "my-platform", *m, images, credentials, nil, nil, issue, notPublic(t, "p43", "my-platform")); err != nil || len(asked) != 0 {
		t.Errorf("translate with no keyholder = %v, asking the issuer for %q; want nothing asked", err, asked)
	}
	// Wiring storage with no issuer is a bug in the caller, said as one.
	if _, err := runCmd(newFakeRun(twoAppManifest)).translate(meta, "my-platform", *m, images, credentials, scopes, []byte("ca-cert-given"), nil, notPublic(t, "p43", "my-platform")); err == nil ||
		!strings.Contains(err.Error(), "this is a bug in the deploy order") {
		t.Errorf("translate wiring storage with no issuer = %v; want the deploy-order bug", err)
	}
}

// ADR 0023 M2.6d (A23-32, A28-10): ensureAppScopes returns, for each scope it
// mints, its key-encryption key's real id and the placeholder a plan lists
// it as, the scope's first (placeholderKeyID). Mapped back over them, the
// pin of the keyring it saved requires the placeholder and no new key's real
// id. A scope that was there already maps nothing, and a run that mints
// nothing returns no ids.
func TestEnsureAppScopesMapsEachNewKeyToItsPlaceholder(t *testing.T) {
	dir := config.Dir(t.TempDir())
	runnableInstance(t, dir, "p43")
	mintKeyring(t, dir, "p43")
	env, _ := testEnv(dir, output.ModeHuman)
	m, err := parseTestManifest(twoAppManifest)
	if err != nil {
		t.Fatal(err)
	}
	api, err := datasphere.NewAppScope("my-platform", "api")
	if err != nil {
		t.Fatal(err)
	}
	k, err := liveKeyring(t, dir, "p43").AddScope(api)
	if err != nil {
		t.Fatal(err)
	}
	saveKeyring(t, dir, "p43", k)

	c := runCmd(newFakeRun(twoAppManifest))
	scopes, minted, ids, err := c.ensureAppScopes(env, "p43", "my-platform", *m, consentAsk, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(minted, []string{"web"}) {
		t.Fatalf("minted %q; want web alone", minted)
	}
	webName, err := datasphere.AppScopeName("my-platform", "web")
	if err != nil {
		t.Fatal(err)
	}
	webKEK := scopes["web"].Keyring().KEKs()[0].ID
	if want := map[datasphere.KeyID]datasphere.KeyID{webKEK: placeholderKeyID(webName, 1)}; !reflect.DeepEqual(ids, want) {
		t.Fatalf("ids = %v; want web's key mapped to %s", ids, placeholderKeyID(webName, 1))
	}
	pin := mappedBack(pinFor(liveKeyring(t, dir, "p43")), ids)
	if !slices.Contains(pin.Require, placeholderKeyID(webName, 1)) || slices.Contains(pin.Require, webKEK) ||
		!slices.Contains(pin.Require, api.Keyring().KEKs()[0].ID) {
		t.Errorf("the saved keyring's pin, mapped back, requires %v; want web's placeholder, not its real id, beside api's key", pin.Require)
	}

	_, minted, ids, err = c.ensureAppScopes(env, "p43", "my-platform", *m, consentAsk, nil)
	if err != nil || len(minted) != 0 || len(ids) != 0 {
		t.Errorf("a second run minted %q with ids %v (%v); want nothing", minted, ids, err)
	}
}

func TestWithoutAKeyholderNoStorageIsWired(t *testing.T) {
	dir := config.Dir(t.TempDir())
	runnableInstance(t, dir, "p43")
	env, _ := testEnv(dir, output.ModeHuman)

	f := newFakeRun(twoAppManifest)
	if err := runCmd(f).Run(context.Background(), env, []string{"p43", "github.com/example/my-platform"}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(appliedWith(t, f, "kind: Deployment"), "BEGIN CERTIFICATE") {
		t.Error("an instance with no key holder still got a CA wired into its applications")
	}
	for _, app := range []string{"api", "web"} {
		for key := range egressSecretData(t, f, app) {
			if strings.HasPrefix(key, "FARCAST_STORAGE_") {
				t.Errorf("an instance with no key holder still gave %s a storage identity: %s", app, key)
			}
		}
	}
}

func parseTestManifest(s string) (*parser.Manifest, error) { return parser.Parse([]byte(s)) }

// A manifest longer than any sensible tail. The read must return all of it:
// the log IS the document, and a truncated one parses perfectly with its first
// applications simply absent.
func TestALongManifestIsReadWhole(t *testing.T) {
	var b strings.Builder
	b.WriteString("name: big\napps:\n")
	const apps = 20
	for i := range apps {
		fprintf(&b, "  - name: app-%02d\n    containerfile: svc/%02d/Containerfile\n    context: svc/%02d\n", i, i, i)
	}
	manifest := b.String()
	if n := strings.Count(manifest, "\n"); n <= 40 {
		t.Fatalf("the fixture is only %d lines; it must exceed the tail a failure would use", n)
	}

	dir := config.Dir(t.TempDir())
	runnableInstance(t, dir, "p43")
	env, _ := testEnv(dir, output.ModeHuman)

	f := newFakeRun(manifest)
	if err := runCmd(f).Run(context.Background(), env, []string{"p43", "github.com/example/big"}); err != nil {
		t.Fatal(err)
	}
	kinds := appliedKinds(t, f)
	for i := range apps {
		want := fmt.Sprintf("Deployment/app-%02d", i)
		if _, ok := kinds[want]; !ok {
			t.Errorf("%s was never deployed; the manifest was read short", want)
		}
	}
}

// A read that failed says why in its termination message — "no farcast at
// <commit> in <repo>" is the operator's answer, and restating it as "the read
// failed" would throw away the only useful part.
func TestAFailedReadReportsWhatTheInstanceSaid(t *testing.T) {
	dir := config.Dir(t.TempDir())
	runnableInstance(t, dir, "p43")
	env, _ := testEnv(dir, output.ModeHuman)

	f := newFakeRun(twoAppManifest)
	f.fetchFails = true
	f.report = "no farcast at " + testCommit + " in https://github.com/example/my-platform"

	err := runCmd(f).Run(context.Background(), env, []string{"p43", "github.com/example/my-platform"})
	if err == nil {
		t.Fatal("a failed read was reported as success")
	}
	if !strings.Contains(err.Error(), "no farcast at "+testCommit) {
		t.Errorf("the instance's own diagnosis was lost: %v", err)
	}
	if builtAnything(t, f) {
		t.Errorf("something was built after the read failed: %v", appliedKinds(t, f))
	}
}

// Deploying a manifest under a name it does not declare is how one deployment
// lands on top of another, so the gate says it rather than showing the target
// namespace as if the manifest had asked for it.
func TestTheGateSaysWhenTheNamespaceIsNotTheManifestsOwn(t *testing.T) {
	m, err := parseTestManifest(twoAppManifest)
	if err != nil {
		t.Fatal(err)
	}
	limit := config.CostLimit{Amount: 500, Currency: "USD", Period: "monthly"}

	var same, other strings.Builder
	review{Instance: "p43", Manifest: *m, Namespace: m.Name, Limit: limit, FatLineDeployed: true}.print(&same)
	review{Instance: "p43", Manifest: *m, Namespace: "staging", Limit: limit, FatLineDeployed: true}.print(&other)

	if strings.Contains(same.String(), "instead") {
		t.Errorf("deploying under the manifest's own name is reported as an override:\n%s", same.String())
	}
	if !strings.Contains(other.String(), `"staging"`) || !strings.Contains(other.String(), "instead") {
		t.Errorf("an overridden namespace is not called out:\n%s", other.String())
	}
}

// Checked before the fetch, because an unusable namespace discovered after a
// read and a build would have cost money to find out.
func TestAnUnusableNamespaceIsRefusedBeforeAnythingIsSpent(t *testing.T) {
	for name, ns := range map[string]string{
		"the system namespace": tcdeploy.DefaultNamespace,
		"not a DNS label":      "Not_A_Label",
		"leading hyphen":       "-nope",
		"a truth value":        "on",
		"nothing":              "null",
		"a number":             "123",
	} {
		t.Run(name, func(t *testing.T) {
			dir := config.Dir(t.TempDir())
			runnableInstance(t, dir, "p43")
			env, _ := testEnv(dir, output.ModeHuman)

			f := newFakeRun(twoAppManifest)
			c := runCmd(f)
			c.namespace = ns
			err := c.Run(context.Background(), env, []string{"p43", "github.com/example/my-platform"})
			if exitCodeOf(err) != 2 {
				t.Fatalf("run --namespace %q = %v; want a usage error", ns, err)
			}
			if len(f.applied) != 0 {
				t.Errorf("%q reached the cluster before being refused", ns)
			}
		})
	}
}

// policyIn returns the egress policy a run applied.
func policyIn(t *testing.T, f *fakeRunCluster) *policy.Document {
	t.Helper()
	stream := appliedWith(t, f, "ConfigMap\nmetadata:\n  name: "+fldeploy.PolicyConfigMap)
	var doc struct {
		Data map[string]string `yaml:"data"`
	}
	if err := yaml.Unmarshal([]byte(stream), &doc); err != nil {
		t.Fatalf("the applied policy is not valid YAML: %v", err)
	}
	parsed, err := policy.Parse([]byte(doc.Data[fldeploy.PolicyKey]))
	if err != nil {
		t.Fatalf("the applied policy does not parse: %v", err)
	}
	return parsed
}

// One FatLine serves every application on an instance, so a run that wrote only
// its own deployment would silently revoke every other one's egress. The same
// shape as the metering a redeploy erased on the 4.2 walk, reached from a
// different direction.
func TestRunKeepsOtherDeploymentsEgressPolicy(t *testing.T) {
	dir := config.Dir(t.TempDir())
	runnableInstance(t, dir, "p44")
	env, _ := testEnv(dir, output.ModeHuman)

	// An instance that already runs somebody else's deployment.
	existing := &policy.Document{Version: policy.Version, Apps: []policy.App{{
		Name: "worker", Namespace: "other-deployment",
		CredentialSHA256: policy.HashCredential("their-credential"),
		External:         []parser.External{{Host: "queue.example", Reason: "jobs"}},
	}}}
	body, err := existing.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	f := newFakeRun(twoAppManifest)
	f.configMaps = map[string]string{
		fldeploy.DefaultNamespace + "/" + fldeploy.PolicyConfigMap + "/" + fldeploy.PolicyKey: string(body),
	}

	if err := runCmd(f).Run(context.Background(), env, []string{"p44", "github.com/example/my-platform"}); err != nil {
		t.Fatal(err)
	}

	doc := policyIn(t, f)
	if _, ok := doc.Identify("their-credential"); !ok {
		t.Fatal("the other deployment's application lost its egress policy")
	}
	var mine int
	for _, app := range doc.Apps {
		if app.Namespace == "manifest-elsewhere" || app.Namespace == "my-platform" {
			mine++
		}
	}
	if mine != 2 {
		t.Errorf("this deployment contributed %d applications, want 2: %+v", mine, doc.Apps)
	}
}

// Each application gets its own credential and its own declarations, and the
// document carries neither in a form that reveals a credential.
func TestRunWritesAPerApplicationPolicy(t *testing.T) {
	dir := config.Dir(t.TempDir())
	runnableInstance(t, dir, "p44")
	env, _ := testEnv(dir, output.ModeHuman)

	f := newFakeRun(twoAppManifest)
	if err := runCmd(f).Run(context.Background(), env, []string{"p44", "github.com/example/my-platform"}); err != nil {
		t.Fatal(err)
	}
	doc := policyIn(t, f)

	byName := map[string]policy.App{}
	for _, app := range doc.Apps {
		byName[app.Name] = app
	}
	if len(byName["api"].External) != 2 {
		t.Errorf("api declared %v, want its two hosts", byName["api"].External)
	}
	if len(byName["web"].External) != 0 {
		t.Errorf("web inherited %v; it declares nothing", byName["web"].External)
	}
	if byName["api"].CredentialSHA256 == byName["web"].CredentialSHA256 {
		t.Fatal("both applications share a credential; they would be indistinguishable")
	}

	// The credential each app actually received must be the one the policy
	// recognises — the join between the Secret and the document.
	workloads := appliedWith(t, f, "kind: Deployment")
	for _, app := range []string{"api", "web"} {
		credential := credentialFromSecret(t, f, app)
		got, ok := doc.Identify(credential)
		if !ok {
			t.Fatalf("%s's credential is not in the policy FatLine will enforce", app)
		}
		if got.Name != app {
			t.Errorf("%s's credential identifies %q", app, got.Name)
		}
	}
	_ = workloads
}

// credentialFromSecret lifts an app's egress credential out of the Secret the
// translator rendered, the way the container will receive it.
func credentialFromSecret(t *testing.T, f *fakeRunCluster, app string) string {
	t.Helper()
	raw, ok := egressSecretData(t, f, app)["FARCAST_FATLINE_PROXY"]
	if !ok {
		t.Fatalf("%s's egress Secret has no proxy address", app)
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("%s's proxy address does not parse: %q", app, raw)
	}
	credential, _ := u.User.Password()
	if credential == "" {
		t.Fatalf("%s's proxy address carries no credential: %q", app, raw)
	}
	return credential
}

// egressSecretData decodes the data of the egress Secret the translator
// rendered for app: the bytes each value carries, which is what the container
// reads.
func egressSecretData(t *testing.T, f *fakeRunCluster, app string) map[string]string {
	t.Helper()
	stream := appliedWith(t, f, "kind: Secret\nmetadata:\n  name: "+app+"-egress")
	for _, d := range strings.Split(stream, "\n---\n") {
		var m struct {
			Metadata struct {
				Name string `yaml:"name"`
			} `yaml:"metadata"`
			Data map[string]string `yaml:"data"`
		}
		if yaml.Unmarshal([]byte(d), &m) != nil || m.Metadata.Name != app+"-egress" {
			continue
		}
		out := make(map[string]string, len(m.Data))
		for k, v := range m.Data {
			b, err := base64.StdEncoding.Strict().DecodeString(v)
			if err != nil {
				t.Fatalf("%s-egress: data.%s is not standard base64: %v", app, k, err)
			}
			out[k] = string(b)
		}
		return out
	}
	t.Fatalf("no egress Secret for %s", app)
	return nil
}

// An unreadable existing policy must stop the deploy, not be replaced: writing
// a fresh document would revoke every application already running.
func TestRunRefusesToReplaceAnUnreadablePolicy(t *testing.T) {
	dir := config.Dir(t.TempDir())
	runnableInstance(t, dir, "p44")
	env, _ := testEnv(dir, output.ModeHuman)

	f := newFakeRun(twoAppManifest)
	f.configMaps = map[string]string{
		fldeploy.DefaultNamespace + "/" + fldeploy.PolicyConfigMap + "/" + fldeploy.PolicyKey: "{ not json",
	}
	err := runCmd(f).Run(context.Background(), env, []string{"p44", "github.com/example/my-platform"})
	if err == nil {
		t.Fatal("run replaced a policy it could not read")
	}
	if !strings.Contains(err.Error(), "revoke every application") {
		t.Errorf("the refusal does not say what was at stake: %v", err)
	}
}

// An application removed from a manifest must stop being allowed anything.
// Merging naively would leave its old entry in force forever — an application
// nobody deploys any more, still permitted its old hosts, and still identified
// by a credential nothing rotates.
func TestRedeployingWithoutAnAppRevokesIt(t *testing.T) {
	dir := config.Dir(t.TempDir())
	runnableInstance(t, dir, "p44")
	env, _ := testEnv(dir, output.ModeHuman)

	// The instance already runs THIS deployment with a third app.
	existing := &policy.Document{Version: policy.Version, Apps: []policy.App{{
		Name: "retired", Namespace: "my-platform",
		CredentialSHA256: policy.HashCredential("retired-credential"),
		External:         []parser.External{{Host: "old.example", Reason: "gone"}},
	}}}
	body, err := existing.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	f := newFakeRun(twoAppManifest) // declares api and web, not retired
	f.configMaps = map[string]string{
		fldeploy.DefaultNamespace + "/" + fldeploy.PolicyConfigMap + "/" + fldeploy.PolicyKey: string(body),
	}

	if err := runCmd(f).Run(context.Background(), env, []string{"p44", "github.com/example/my-platform"}); err != nil {
		t.Fatal(err)
	}

	doc := policyIn(t, f)
	if _, ok := doc.Identify("retired-credential"); ok {
		t.Fatal("an application dropped from the manifest kept its egress credential")
	}
	for _, app := range doc.Apps {
		if app.Name == "retired" {
			t.Fatalf("the retired application is still in the policy: %+v", app)
		}
	}
}

// `run` printed the grant nowhere at all, though the 4.3 runbook recorded that
// it "prints it, like build does". Both halves of that sentence were wrong.
func TestRunNamesTheGrantWhenAPushIsRefused(t *testing.T) {
	dir := config.Dir(t.TempDir())
	runnableInstance(t, dir, "p42")
	env, _ := testEnv(dir, output.ModeHuman)

	f := newFakeRun(twoAppManifest)
	f.buildFails = true
	f.buildLogs = arDenial
	f.accounts = fixtureAccounts()

	if err := runCmd(f).Run(context.Background(), env, []string{"p42", "github.com/example/my-platform"}); err == nil {
		t.Fatal("a failed build reported success")
	}
	errOut := env.Err.(interface{ String() string }).String()
	for _, want := range []string{"not a problem with the Containerfile", "add-iam-policy-binding 'farcast-p42' --project 'proj-1' --location 'us-central1'"} {
		if !strings.Contains(errOut, want) {
			t.Errorf("run does not name the grant (%q missing):\n%s", want, errOut)
		}
	}

	// A grant the plan read present, the push refused all the same: the
	// explanation says what the plan read, and still prints the add (design
	// §33, A33-22).
	t.Run("a grant the plan read present", func(t *testing.T) {
		member := uidMember(fixtureProjectNumber, "proj-1", fixtureBuilderUID)
		env, _ := testEnv(dir, output.ModeHuman)
		f := newFakeRun(twoAppManifest)
		f.buildFails, f.buildLogs, f.accounts = true, arDenial, fixtureAccounts()
		c := runCmd(f)
		c.openProvider = providerOf(&fakeProvider{grantStates: map[string]planck.GrantState{member: planck.GrantPresent}})
		if err := c.Run(context.Background(), env, []string{"p42", "github.com/example/my-platform"}); err == nil {
			t.Fatal("a failed build reported success")
		}
		errOut := env.Err.(interface{ String() string }).String()
		for _, want := range []string{"the repository's own policy granted it write access",
			"add-iam-policy-binding 'farcast-p42' --project 'proj-1' --location 'us-central1' --member '" + member + "'"} {
			if !strings.Contains(errOut, want) {
				t.Errorf("run's explanation is missing %q:\n%s", want, errOut)
			}
		}
	})
}

// Every application gets its own scope, minted when it is deployed and
// recorded before anything is (ADR 0018 decision 5).
func TestRunMintsAScopePerApplication(t *testing.T) {
	dir := config.Dir(t.TempDir())
	meta := runnableInstance(t, dir, "p43")
	meta.Keyholder = &config.Keyholder{Deployed: true}
	if err := dir.SaveInstanceMetadata("p43", meta); err != nil {
		t.Fatal(err)
	}
	mintKeyring(t, dir, "p43")
	env, _ := testEnv(dir, output.ModeHuman)

	f := newFakeRun(twoAppManifest)
	if err := runCmd(f).Run(context.Background(), env, []string{"p43", "github.com/example/my-platform"}); err != nil {
		t.Fatal(err)
	}

	raw, err := dir.LoadInstanceKeyring("p43")
	if err != nil {
		t.Fatal(err)
	}
	keys, err := datasphere.ParseKeyring(raw)
	if err != nil {
		t.Fatal(err)
	}
	scopes := keys.Scopes()
	if len(scopes) != 2 {
		t.Fatalf("keyring holds %d scope(s), want one per application", len(scopes))
	}
	// Each owns its own subtree, and no two overlap — which is what makes the
	// separation cryptographic rather than a rule somebody enforces.
	seen := map[string]bool{}
	for _, s := range scopes {
		ns, app, ok := datasphere.ParseAppScopePrefix(s.Prefix)
		if !ok {
			t.Errorf("scope %q owns %q, which is not an application subtree", s.Name, s.Prefix)
			continue
		}
		seen[ns+"/"+app] = true
	}
	if !seen["my-platform/api"] || !seen["my-platform/web"] {
		t.Errorf("scopes = %v, want one for each application in the manifest", seen)
	}

	// The workloads carry each application's own scope and secrets subtree.
	workloads := appliedWith(t, f, "kind: Deployment")
	for _, want := range []string{"app-my-platform-api", "app/my-platform/api/secrets/", "app-my-platform-web"} {
		if !strings.Contains(workloads, want) {
			t.Errorf("the workloads do not carry %q", want)
		}
	}
}

// Redeploying reuses the scope already minted. A second scope for the same
// application would be a second key space, and the data written under the
// first would become unreachable by name.
func TestRunReusesAnApplicationsExistingScope(t *testing.T) {
	dir := config.Dir(t.TempDir())
	meta := runnableInstance(t, dir, "p43")
	meta.Keyholder = &config.Keyholder{Deployed: true}
	if err := dir.SaveInstanceMetadata("p43", meta); err != nil {
		t.Fatal(err)
	}
	mintKeyring(t, dir, "p43")
	env, _ := testEnv(dir, output.ModeHuman)

	first := func() []datasphere.Scope {
		f := newFakeRun(twoAppManifest)
		if err := runCmd(f).Run(context.Background(), env, []string{"p43", "github.com/example/my-platform"}); err != nil {
			t.Fatal(err)
		}
		raw, err := dir.LoadInstanceKeyring("p43")
		if err != nil {
			t.Fatal(err)
		}
		keys, err := datasphere.ParseKeyring(raw)
		if err != nil {
			t.Fatal(err)
		}
		return keys.Scopes()
	}
	before := first()
	after := first()
	if len(after) != len(before) {
		t.Fatalf("a redeploy minted more scopes: %d then %d", len(before), len(after))
	}
	for i := range before {
		if before[i].Name != after[i].Name || before[i].Prefix != after[i].Prefix {
			t.Errorf("scope %d changed across a redeploy: %+v then %+v", i, before[i], after[i])
		}
	}
}

// Minting key material is the moment an operator will act on the warning, so
// it is carried there — and the operator is told the keyholder does not have
// the new scope until it is unsealed.
func TestRunSaysWhatMintingAScopeMeans(t *testing.T) {
	dir := config.Dir(t.TempDir())
	meta := runnableInstance(t, dir, "p43")
	meta.Keyholder = &config.Keyholder{Deployed: true}
	if err := dir.SaveInstanceMetadata("p43", meta); err != nil {
		t.Fatal(err)
	}
	mintKeyring(t, dir, "p43")
	env, _, errBuf := testEnvBoth(dir, output.ModeHuman)

	f := newFakeRun(twoAppManifest)
	if err := runCmd(f).Run(context.Background(), env, []string{"p43", "github.com/example/my-platform"}); err != nil {
		t.Fatal(err)
	}
	out := errBuf.String()
	if !keyLossLine.MatchString(out) {
		t.Errorf("minting a scope did not carry the mandated key-loss warning on a line of its own:\n%s", out)
	}
	if !strings.Contains(out, "A backup of keys.yaml made before now does not hold these keys") {
		t.Errorf("minting a scope did not say an earlier backup lacks its keys:\n%s", out)
	}
	if !strings.Contains(out, "storage unseal") {
		t.Errorf("nothing said the keyholder must be unsealed to receive the new scopes:\n%s", out)
	}
}

// fakeStateKeyholder answers State and records what was pushed, so a test can
// tell "handed the scopes over" from "left it alone".
// fakeStateKeyholder behaves like a keyholder fleet, replica by replica: it
// parses what it is pushed, refuses a hand-over to a sealed replica, treats an
// equal generation on a serving replica as a retry that installs nothing, and
// reports the keys it holds. The fake it replaces ignored the payload and the
// intent and answered success to anything — which is why no test could see a
// hand-over that installed nothing, or one that unsealed a sealed replica.
type fakeStateKeyholder struct {
	phase   string // the phase every replica starts in
	pushes  int
	boots   []string
	intents []string
	sent    []uint64 // the generation of every bundle pushed
	reps    map[int]*fakeReplica
}

type fakeReplica struct {
	phase      string
	generation uint64
	keys       map[string][]string
	// pin is the key pin this replica enforces, as the vault does; nil is
	// none. It is loaded when the replica starts and raised live.
	pin *dskeyholder.Pin
	// node is where the replica runs; empty is an image that does not say.
	node string
}

// pinReport is what a replica says of its pin.
func (r *fakeReplica) pinReport() *dskeyholder.PinReport {
	if r.pin == nil {
		return &dskeyholder.PinReport{Status: dskeyholder.PinAbsent}
	}
	rep := &dskeyholder.PinReport{Status: dskeyholder.PinValid}
	for _, id := range r.pin.Require {
		rep.Require = append(rep.Require, id.String())
	}
	for _, id := range r.pin.Retired {
		rep.Retired = append(rep.Retired, id.String())
	}
	rep.ServingBelow = r.phase == "unsealed" && r.pin.Admits(r.keys) != nil
	return rep
}

// RaisePin is the vault's: union, or replace.
func (f *fakeStateKeyholder) RaisePin(_ context.Context, i int, raw string, replace bool) (keyholder.State, error) {
	p, present, err := dskeyholder.ParsePin(raw)
	if err != nil || !present {
		return keyholder.State{}, &keyholder.Refusal{Ordinal: i, Code: "bad-request", Reason: "invalid pin (bad-request)", Status: 400}
	}
	r := f.replica(i)
	if r.pin != nil && !replace {
		p = r.pin.Union(p)
	}
	r.pin = &p
	return f.State(context.Background(), i)
}

func (f *fakeStateKeyholder) replica(i int) *fakeReplica {
	if f.reps == nil {
		f.reps = map[int]*fakeReplica{}
	}
	r, ok := f.reps[i]
	if !ok {
		r = &fakeReplica{phase: f.phase}
		f.reps[i] = r
	}
	return r
}

func (f *fakeStateKeyholder) State(_ context.Context, i int) (keyholder.State, error) {
	r := f.replica(i)
	return keyholder.State{Phase: r.phase, Generation: r.generation, Keys: copyKeys(r.keys), Boot: "b0", Pin: r.pinReport(), Node: r.node}, nil
}

func (f *fakeStateKeyholder) Unseal(_ context.Context, i int, payload []byte, intent string) (keyholder.State, error) {
	f.pushes++
	f.boots = append(f.boots, "b0")
	f.intents = append(f.intents, intent)
	r := f.replica(i)
	if intent == keyholder.IntentHandOver && r.phase != "unsealed" {
		return keyholder.State{}, &keyholder.Refusal{Ordinal: i, Code: "not-serving", Reason: "sealed (not-serving)"}
	}
	if intent == "restart-reseed" && r.phase == "unsealed" {
		return keyholder.State{}, &keyholder.Refusal{Ordinal: i, Code: "already-serving", Reason: "serving (already-serving)"}
	}
	b, err := datasphere.ParseBundle(payload)
	if err != nil {
		return keyholder.State{}, err
	}
	defer b.Zero()
	for _, sc := range b.Scopes() {
		// A real keyholder would install these and serve every application
		// from bytes of zeroes — self-consistent from inside, readable by
		// anyone from outside — so a bundle carrying wiped material is a
		// failure no test may wave through.
		if sc.Zeroed() {
			return keyholder.State{}, fmt.Errorf("replica %d was pushed wiped key material for %s", i, sc.Name)
		}
	}
	f.sent = append(f.sent, b.Generation())
	// The vault checks the pin after the hold and before the generation, on
	// every push but the operator's deliberate one past it.
	if r.pin != nil && intent != keyholder.IntentOperatorBelowPin {
		if err := r.pin.Admits(dskeyholder.KeysOf(b)); err != nil {
			return keyholder.State{}, &keyholder.Refusal{Ordinal: i, Code: dskeyholder.CodeBelowPin, Reason: err.Error() + " (below-pin)", Status: 409}
		}
	}
	if b.Generation() < r.generation {
		return keyholder.State{}, &keyholder.Refusal{Ordinal: i, Code: "generation-too-old", Reason: "older (generation-too-old)"}
	}
	// A serving keyholder never takes a key or scope away (the vault's
	// ErrWouldDrop): a push lacking one it holds is refused.
	if r.phase == "unsealed" {
		carried := map[string]map[string]bool{}
		for _, sc := range b.Scopes() {
			carried[sc.Name] = map[string]bool{}
			for _, e := range sc.Keyring().KEKs() {
				carried[sc.Name][e.ID.String()] = true
			}
		}
		for name, ids := range r.keys {
			if carried[name] == nil {
				return keyholder.State{}, &keyholder.Refusal{Ordinal: i, Code: "would-drop", Reason: "drops a served scope (would-drop)"}
			}
			for _, id := range ids {
				if !carried[name][id] {
					return keyholder.State{}, &keyholder.Refusal{Ordinal: i, Code: "would-drop", Reason: "drops a served key (would-drop)"}
				}
			}
		}
	}
	if r.phase == "unsealed" && b.Generation() == r.generation {
		// A retry: the real vault installs nothing and answers success.
		return keyholder.State{Phase: r.phase, Generation: r.generation, Keys: copyKeys(r.keys), Boot: "b0"}, nil
	}
	r.phase, r.generation, r.keys = "unsealed", b.Generation(), map[string][]string{}
	for _, sc := range b.Scopes() {
		for _, e := range sc.Keyring().KEKs() {
			r.keys[sc.Name] = append(r.keys[sc.Name], e.ID.String())
		}
	}
	return keyholder.State{Phase: r.phase, Generation: r.generation, Keys: copyKeys(r.keys), Boot: "b0"}, nil
}

func copyKeys(m map[string][]string) map[string][]string {
	if m == nil {
		return nil
	}
	out := make(map[string][]string, len(m))
	for k, v := range m {
		out[k] = append([]string(nil), v...)
	}
	return out
}

// Pushing a bundle to a SEALED keyholder is an unseal: the same call, the same
// material. A deploy must not perform one as a side effect — it would hide a
// seal the operator has not seen, and clear an operator hold with a command
// whose subject is an application.
func TestRunNeverUnsealsASealedKeyholder(t *testing.T) {
	for _, phase := range []string{"restart-sealed", "operator-hold"} {
		t.Run(phase, func(t *testing.T) {
			dir := config.Dir(t.TempDir())
			meta := runnableInstance(t, dir, "p43")
			meta.Keyholder = &config.Keyholder{Deployed: true, Replicas: 2}
			if err := dir.SaveInstanceMetadata("p43", meta); err != nil {
				t.Fatal(err)
			}
			mintKeyring(t, dir, "p43")
			env, _, errBuf := testEnvBoth(dir, output.ModeHuman)

			kh := &fakeStateKeyholder{phase: phase}
			c := runCmd(newFakeRun(twoAppManifest))
			c.newKeyholder = func(context.Context, *Env, string) (sealStateClient, func(), error) {
				return kh, func() {}, nil
			}
			if err := c.Run(context.Background(), env, []string{"p43", "github.com/example/my-platform"}); err != nil {
				t.Fatal(err)
			}

			if kh.pushes != 0 {
				t.Errorf("a %s keyholder was pushed to %d time(s); a deploy unsealed it", phase, kh.pushes)
			}
			out := errBuf.String()
			if !strings.Contains(out, "sealed") || !strings.Contains(out, "farcast storage unseal p43") {
				t.Errorf("the deploy did not say the scopes are waiting on an unseal:\n%s", out)
			}
			// And the ledger records no handover, because none happened.
			entries, err := keyholder.ReadLedger(dir.InstanceUnsealLedgerPath("p43"))
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 0 {
				t.Errorf("the ledger recorded %d push(es) that never happened", len(entries))
			}
		})
	}
}

// The other half: a keyholder already serving takes them, and the handover is
// written to the ledger like every other movement of key material.
func TestRunPushesToAServingKeyholderAndRecordsIt(t *testing.T) {
	dir := config.Dir(t.TempDir())
	meta := runnableInstance(t, dir, "p43")
	meta.Keyholder = &config.Keyholder{Deployed: true, Replicas: 2}
	if err := dir.SaveInstanceMetadata("p43", meta); err != nil {
		t.Fatal(err)
	}
	mintKeyring(t, dir, "p43")
	env, _, errBuf := testEnvBoth(dir, output.ModeHuman)

	kh := &fakeStateKeyholder{phase: "unsealed"}
	c := runCmd(newFakeRun(twoAppManifest))
	c.newKeyholder = func(context.Context, *Env, string) (sealStateClient, func(), error) {
		return kh, func() {}, nil
	}
	if err := c.Run(context.Background(), env, []string{"p43", "github.com/example/my-platform"}); err != nil {
		t.Fatal(err)
	}

	if kh.pushes != 2 {
		t.Errorf("pushes = %d, want one per replica", kh.pushes)
	}
	if out := errBuf.String(); !strings.Contains(out, "keyholder now holds") {
		t.Errorf("the handover was not reported:\n%s", out)
	}
	entries, err := keyholder.ReadLedger(dir.InstanceUnsealLedgerPath("p43"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("the ledger recorded %d handover(s), want 2", len(entries))
	}
	for _, e := range entries {
		if e.Result != "ok" || e.Boot == "" {
			t.Errorf("ledger entry is not a usable record: %+v", e)
		}
	}
	// The generation the keyholder took is recorded, so the next unseal does
	// not replay an older one.
	after, err := dir.LoadInstanceMetadata("p43")
	if err != nil {
		t.Fatal(err)
	}
	if after.Keyholder.Generation != 1 {
		t.Errorf("recorded generation = %d, want 1", after.Keyholder.Generation)
	}
}

// The ordinary path: a new application's scope reaches a serving keyholder
// before the workloads exist, so the application does not start into a
// keyholder that has never heard of it.
func TestRunHandsNewScopesToAServingKeyholder(t *testing.T) {
	dir := config.Dir(t.TempDir())
	meta := runnableInstance(t, dir, "p43")
	meta.Keyholder = &config.Keyholder{Deployed: true, Replicas: 1}
	if err := dir.SaveInstanceMetadata("p43", meta); err != nil {
		t.Fatal(err)
	}
	mintKeyring(t, dir, "p43")
	env, _, errBuf := testEnvBoth(dir, output.ModeHuman)

	// The keyholder cannot be reached — the case that must not fail the
	// deploy, and must say what to do instead.
	f := newFakeRun(twoAppManifest)
	if err := runCmd(f).Run(context.Background(), env, []string{"p43", "github.com/example/my-platform"}); err != nil {
		t.Fatal(err)
	}

	out := errBuf.String()
	if !strings.Contains(out, "ErrStorageSealed") || !strings.Contains(out, "farcast storage unseal p43") {
		t.Errorf("a keyholder that could not be reached was not reported actionably:\n%s", out)
	}
	// The deploy still happened: the workloads are what the operator asked
	// for, and an application in ErrStorageSealed is recoverable by one
	// command where an abandoned deploy is not.
	deployed := false
	for name := range appliedKinds(t, f) {
		if strings.HasPrefix(name, "Deployment/") {
			deployed = true
		}
	}
	if !deployed {
		t.Error("a keyholder that could not be reached aborted the deploy")
	}
}

// runWriterWithPin is run's writer that also holds a pin: the cluster's
// reads and applies are the run fake's, farcast-system's uid among them,
// and the pin the pin fake's (a pinStore reaches NamespaceUID too, since
// ADR 0023 M2.6c). Both read ConfigMaps whole (ADR 0023 M2.6d, A28-11):
// the pin's is the pin fake's, and every other the run fake's.
type runWriterWithPin struct {
	*fakeRunCluster
	*fakePinStore
}

func (w runWriterWithPin) NamespaceUID(ctx context.Context, name string) (string, error) {
	return w.fakeRunCluster.NamespaceUID(ctx, name)
}

func (w runWriterWithPin) GetMeta(ctx context.Context, k kube.Kind, namespace, name string) (kube.Object, error) {
	return w.fakeRunCluster.GetMeta(ctx, k, namespace, name)
}

func (w runWriterWithPin) ConfigMapData(ctx context.Context, namespace, name string) (map[string]string, string, bool, error) {
	if namespace == dsdeploy.DefaultNamespace && name == dsdeploy.PinConfigMapName("") {
		return w.fakePinStore.ConfigMapData(ctx, namespace, name)
	}
	return w.fakeRunCluster.ConfigMapData(ctx, namespace, name)
}

// ADR 0023 M2.5 (C-F1): a run that mints a scope and hands it to a serving
// keyholder raises the key pin through the writer it opened for the whole
// run, never through a second opener, so the installer's token is minted
// once per run. The writer here is a fake that also holds a pin; the
// default opener's pin must stay untouched.
func TestRunRaisesThePinThroughTheWriterItOpened(t *testing.T) {
	dir := config.Dir(t.TempDir())
	meta := runnableInstance(t, dir, "p43")
	meta.Keyholder = &config.Keyholder{Deployed: true, Replicas: 1}
	if err := dir.SaveInstanceMetadata("p43", meta); err != nil {
		t.Fatal(err)
	}
	mintKeyring(t, dir, "p43")
	env, _, errBuf := testEnvBoth(dir, output.ModeHuman)

	f := newFakeRun(twoAppManifest)
	writer := &fakePinStore{}
	c := runCmd(f)
	c.newCluster = func(clusterRef) (runCluster, error) {
		return runWriterWithPin{f, writer}, nil
	}
	c.newKeyholder = openerFor(&fakeStateKeyholder{phase: "unsealed"})
	if err := c.Run(context.Background(), env, []string{"p43", "github.com/example/my-platform"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(errBuf.String(), "Minted a storage scope") {
		t.Fatalf("guard: the run minted nothing, so it raised no pin:\n%s", errBuf)
	}
	if !writer.exists {
		t.Errorf("the pin was not raised through the writer run opened:\n%s", errBuf)
	}
	if pinStoreOf(dir, "p43").exists {
		t.Error("run raised the pin through a second opener")
	}
}

// A redeploy mints nothing, so it has no reason to touch the keyholder at all.
func TestRunLeavesTheKeyholderAloneWhenNothingIsMinted(t *testing.T) {
	dir := config.Dir(t.TempDir())
	meta := runnableInstance(t, dir, "p43")
	meta.Keyholder = &config.Keyholder{Deployed: true, Replicas: 1}
	if err := dir.SaveInstanceMetadata("p43", meta); err != nil {
		t.Fatal(err)
	}
	mintKeyring(t, dir, "p43")

	env, _, errBuf := testEnvBoth(dir, output.ModeHuman)
	if err := runCmd(newFakeRun(twoAppManifest)).Run(context.Background(), env, []string{"p43", "github.com/example/my-platform"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(errBuf.String(), "Minted a storage scope") {
		t.Fatal("guard: the first deploy minted nothing")
	}

	env2, _, errBuf2 := testEnvBoth(dir, output.ModeHuman)
	if err := runCmd(newFakeRun(twoAppManifest)).Run(context.Background(), env2, []string{"p43", "github.com/example/my-platform"}); err != nil {
		t.Fatal(err)
	}
	second := errBuf2.String()
	if strings.Contains(second, "Minted a storage scope") {
		t.Errorf("a redeploy minted a second scope:\n%s", second)
	}
	if strings.Contains(second, "farcast storage unseal") {
		t.Errorf("a redeploy that minted nothing still went to the keyholder:\n%s", second)
	}
}

// An instance from before per-application scopes holds one scope owning all of
// app/. No application's scope can be minted beside it, and there is no
// migration — so run says that, and deploys nothing, rather than failing on an
// overlap the operator cannot act on.
func TestRunRefusesAKeyringWithTheSharedAppScope(t *testing.T) {
	dir := config.Dir(t.TempDir())
	meta := runnableInstance(t, dir, "p44")
	meta.Keyholder = &config.Keyholder{Deployed: true, Replicas: 2}
	if err := dir.SaveInstanceMetadata("p44", meta); err != nil {
		t.Fatal(err)
	}
	saveSharedScopeKeyring(t, dir, "p44")

	env, _ := testEnv(dir, output.ModeHuman)
	f := newFakeRun(twoAppManifest)
	c := runCmd(f)
	c.newKeyholder = openerFor(&fakeStateKeyholder{phase: "unsealed"})
	err := c.Run(context.Background(), env, []string{"p44", "github.com/example/my-platform"})
	if err == nil || !strings.Contains(err.Error(), "shared before per-application scopes") || !strings.Contains(err.Error(), "install a new one") {
		t.Fatalf("run on a legacy keyring = %v; want it refused, naming the way out", err)
	}
	if len(f.applied) != 0 {
		t.Errorf("run applied %d manifests on a keyring it refused", len(f.applied))
	}
	if after := liveKeyring(t, dir, "p44"); len(after.Scopes()) != 1 {
		t.Errorf("the refused run changed the keyring: %d scopes", len(after.Scopes()))
	}
}

// saveSharedScopeKeyring saves, as instance's keyring on this machine, one
// holding only the scope every application shared before per-application
// scopes (ADR 0018 decision 5), owning all of app/: no application's own
// scope can be minted beside it.
func saveSharedScopeKeyring(t *testing.T, dir config.Dir, instance string) {
	t.Helper()
	k, err := datasphere.NewKeyring()
	if err != nil {
		t.Fatal(err)
	}
	shared, err := datasphere.NewScope("app", "app/")
	if err != nil {
		t.Fatal(err)
	}
	if k, err = k.AddScope(shared); err != nil {
		t.Fatal(err)
	}
	saveKeyring(t, dir, instance, k)
}

// runRefusalNamesThePlan is TestNonInteractiveRefusalsNameThePlan's row for
// run (ADR 0023 M2.6d): with no terminal and no --yes it prints the review
// and refuses, a usage error naming --yes and the plan's route, having read
// the manifest and built nothing.
func runRefusalNamesThePlan(t *testing.T) {
	dir := config.Dir(t.TempDir())
	runnableInstance(t, dir, "p43")
	env, _ := testEnv(dir, output.ModeHuman) // stdin is no terminal
	f := newFakeRun(twoAppManifest)
	c := runCmd(f)
	c.assumeYes = false
	err := c.Run(context.Background(), env, []string{"p43", "github.com/example/my-platform"})
	want := "running a repository builds and deploys code this machine has not read; pass --yes to confirm" + consentSuffix
	if err == nil || err.Error() != want || exitCodeOf(err) != 2 {
		t.Errorf("run with no terminal = %v (exit %d); want %q", err, exitCodeOf(err), want)
	}
	if got := builds(t, f); len(got) != 0 {
		t.Errorf("a refused run built %q", got)
	}
}

// TestRunConfirmFetchChecksTheBuilderReadFirst (design §33, A33-22, OQ-C,
// mutation 140): run --confirm with the fetch plan's digest reads the
// builder's ServiceAccount as the reader before the writer opens and the
// fetch Job bills. A reader granted before ADR 0023 M2.8, which may not, is
// refused there, in A33-17's words and that nothing was written: the fetch
// Job is never applied and the writer never opened. An account that does
// not exist yet goes on: the deploy plan binds its placeholder.
func TestRunConfirmFetchChecksTheBuilderReadFirst(t *testing.T) {
	t.Run("a reader granted before M2.8", func(t *testing.T) {
		row := runDeployRowNamed(t, "deploy into a metered namespace")
		email, stream := preM28ReaderRBAC(t, row)
		s, dir := planFixtureWith(t, row, true, kubetest.WithRBAC(email, stream))
		fetch, _ := runPlan(t, dir, row, output.ModeJSON)
		cmd := withFlags(t, row.cmd(), append(slices.Clone(row.flags), "--confirm", fetch.Digest)...)
		env, out, _ := testEnvBoth(dir, output.ModeJSON)
		err := cmd.Run(t.Context(), env, row.args)
		want := fmt.Sprintf(msgReaderLacksServiceAccounts, tcdeploy.DefaultNamespace, pbuild.ServiceAccount, plan.GrantPush, writeName) +
			" (kube: forbidden) Nothing was written."
		if err == nil || err.Error() != want || kindOf(classified(err)) != kindForbidden {
			t.Fatalf("run --confirm <F> = %v (kind %s);\nwant %q, forbidden", err, kindOf(classified(err)), want)
		}
		if row.fakes.writers != 0 || len(appliedRequests(s)) != 0 || out.Len() != 0 {
			t.Errorf("opened the writer %d times, applied %d documents and printed %q", row.fakes.writers, len(appliedRequests(s)), out)
		}
		onlyThePlansReads(t, row, s, consentConfirm)
	})
	t.Run("an account that does not exist yet", func(t *testing.T) {
		row := runDeployRowNamed(t, "deploy into a metered namespace")
		row.seed = runSeedOf(t, true, false)
		_, dir := planFixture(t, row)
		doc, _ := runDeployPlan(t, dir, row, output.ModeJSON)
		if g := grantAfterImage(t, decodedBound(t, doc)); !strings.HasSuffix(g.Principal, "/farcast-placeholder:sa-uid:farcast-system/farcast-builder") {
			t.Errorf("the deploy plan names %s; want the uid placeholder of the account it creates", g.Principal)
		}
	})
}

// TestRunConfirmFetchGoogleFailurePrintsNoDeployPlan (design §33, A33-22,
// MS-7): under --confirm with the fetch plan's digest, the deploy plan's
// Google reads come after the manifest read, which has billed. A read of
// the repository's policy that fails there (since ADR 0024 M3b.11 the
// project's number is the record's, and no projects.get is made) refuses
// with its error, prints no deploy plan, and writes nothing after the
// read's own documents.
func TestRunConfirmFetchGoogleFailurePrintsNoDeployPlan(t *testing.T) {
	row, s, dir := runFixture(t)
	fetch, _ := runPlan(t, dir, row, output.ModeJSON)
	refused := errors.New("googleapi: Error 503: backend unavailable")
	row.fakes.provider.registryGrantErr = refused
	cmd := withFlags(t, row.cmd(), append(slices.Clone(row.flags), "--confirm", fetch.Digest)...)
	env, out, _ := testEnvBoth(dir, output.ModeJSON)
	err := cmd.Run(t.Context(), env, row.args)
	if !errors.Is(err, refused) || !strings.Contains(err.Error(), msgNothingDeployed) {
		t.Fatalf("run --confirm <F> = %v; want the policy read's failure, with nothing deployed", err)
	}
	if out.Len() != 0 {
		t.Errorf("printed a deploy plan:\n%s", out)
	}
	if applied, writes := appliedRequests(s), applyWrites(decodedBound(t, fetch)); len(applied) != len(writes) {
		t.Errorf("applied %d documents; want the read's %d alone", len(applied), len(writes))
	}
}
