//go:build unix

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/farsight/cli/internal/storage"
	"github.com/sofmon/farcast/planck"
)

// install --plan and --confirm (the install wizard's W4,
// docs/design/install-wizard-design.md §5.6): what the plan binds and what
// blocks it; that it is made as the reader, writes nothing and says nothing
// on stderr; that --confirm compares before it does anything, looks at this
// machine once more, and then does what a terminal's yes does, waiting for
// the cluster no longer than its bound. The abandon's plan is
// installabandonplan_test.go's. Failures name fields and counts, never a
// drawn value, an email or the project's number.

// planRig is a machine with a pending install of atlas and no terminal: fed
// stands for Google's token services, and fp, opened as the provider prov,
// for its cluster API, each of whose calls seen names with the account it
// was made as.
type planRig struct {
	dir  config.Dir
	fed  *kubetest.Federation
	log  *identityLog
	fp   *fakeProvider
	prov string
	e    m3b14cEntry
	mu   *sync.Mutex
	seen *[]string
	// before is how much the writer's opens, the token services' requests
	// and the tokens had come to when a test last looked away (lookAway):
	// writerIdle counts what came after.
	before struct{ calls, requests, tokens int }
	// disk gives the provider prov its buckets (behind).
	disk func(t *testing.T)
}

// newPlanRig is a planRig whose install is verified, on the certificate
// route.
func newPlanRig(t *testing.T) *planRig {
	t.Helper()
	r := emptyPlanRig(t)
	r.e = pendingAtVerified(t, r.dir, "atlas", r.prov, config.RouteCertificate, r.fed)
	return r
}

// emptyPlanRig is a planRig with no pending install. Behind it is what the
// parts of a whole FarCast need.
func emptyPlanRig(t *testing.T) *planRig {
	t.Helper()
	r := barePlanRig(t)
	r.behind(t)
	return r
}

// barePlanRig is an emptyPlanRig with nothing behind it but its provider.
func barePlanRig(t *testing.T) *planRig {
	t.Helper()
	setInteractive(t, false)
	// The router warns on stderr of an entry that has waited a week, under
	// every command, and that is not the plan's to say: on this clock none
	// has.
	saved := routerNow
	routerNow = func() time.Time { return time.Time{} }
	t.Cleanup(func() { routerNow = saved })
	r := &planRig{dir: config.Dir(filepath.Join(t.TempDir(), "cfg")), fed: kubetest.NewFederation(t), fp: &fakeProvider{}, mu: &sync.Mutex{}, seen: &[]string{}}
	r.log = useCertificateSeams(t, r.fed)
	r.prov = fmt.Sprintf("fake-%s-%d", strings.ReplaceAll(t.Name(), "/", "-"), providerSeq.Add(1))
	since := map[string]int{}
	planck.Register(r.prov, func(c planck.Config) (planck.Provider, error) {
		return &mintingProvider{fakeProvider: r.fp, cfg: c, fed: r.fed, mu: r.mu, seen: r.seen, since: &since}, nil
	})
	return r
}

// run is one farcast process, 'farcast install --name atlas' with args, in
// JSON.
func (r *planRig) run(t *testing.T, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	return routerInstall(t, r.dir, nil, append([]string{"-o", "json", "install", "--name", "atlas"}, args...)...)
}

// plan is the install's --plan: its bound and its digest. It fails t unless
// the plan went to stdout alone, wrote no file, not even one again as it was,
// opened nothing of the writer's and named none of the install's values but
// the reader's account, which it grants to.
func (r *planRig) plan(t *testing.T) (plan.Bound, string) {
	t.Helper()
	before, written := treeOf(t, r.dir.Path()), treeOfNames(t, r.dir)
	stdout, stderr, code := r.run(t, "--plan")
	if code != 0 {
		t.Fatalf("--plan exited %d:\n%s", code, printable(stdout+stderr))
	}
	if stderr != "" {
		t.Errorf("--plan wrote %d bytes on stderr", len(stderr))
	}
	sameTree(t, "--plan", before, treeOf(t, r.dir.Path()))
	if !slices.Equal(treeOfNames(t, r.dir), written) {
		t.Error("--plan wrote to the store")
	}
	r.writerIdle(t, "--plan")
	quotesNoneOf(t, "the plan", stdout, unplanned(r.e))
	doc := printedDocument(t, []byte(stdout))
	return decodedBound(t, doc), doc.Digest
}

// calls is what the provider was asked, and as whom.
func (r *planRig) calls() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(*r.seen)
}

// lookAway leaves what was done so far out of writerIdle: a verification
// exchanges the writer's certificate too.
func (r *planRig) lookAway() {
	r.before.calls, r.before.requests, r.before.tokens = len(r.log.Calls()), len(r.fed.Requests()), r.writerTokens()
}

// writerTokens is how many tokens of the writer's account were minted.
func (r *planRig) writerTokens() int {
	n := 0
	for _, sa := range r.fed.ServiceAccountTokens() {
		if sa.Email == r.e.writerEmail {
			n++
		}
	}
	return n
}

// writerIdle fails t if anything of the writer's was used: its keys opened,
// its exchange asked for, a token of its account minted, or a cluster made.
func (r *planRig) writerIdle(t *testing.T, what string) {
	t.Helper()
	for _, c := range r.log.Calls()[r.before.calls:] {
		if c.Op == "OpenForWrite" {
			t.Errorf("%s opened the writer's keys", what)
		}
	}
	for _, q := range r.fed.Requests()[r.before.requests:] {
		if q.Server == "sts" && r.e.p.Draw.WriterProvider != "" && strings.Contains(q.Form.Get("audience"), r.e.p.Draw.WriterProvider) {
			t.Errorf("%s exchanged the writer's certificate", what)
		}
	}
	if r.writerTokens() != r.before.tokens {
		t.Errorf("%s minted a token of the writer's account", what)
	}
	if r.fp.created != nil {
		t.Errorf("%s asked for a cluster", what)
	}
}

// edit saves the entry as edit leaves it.
func (r *planRig) edit(t *testing.T, edit func(p *config.Pending)) {
	t.Helper()
	p, err := r.dir.LoadPending("atlas")
	if err != nil {
		stepFailed(t, "dir.LoadPending", err)
	}
	edit(p)
	if err := r.dir.SavePending("atlas", p); err != nil {
		stepFailed(t, "dir.SavePending", err)
	}
}

// stop leaves the install as a hand-off that stopped with the record written
// leaves it: with its keys still in the entry; once they have moved, in
// "moved"; and once its pending.yaml is gone too, in "unrecorded".
func (r *planRig) stop(t *testing.T, at string) *config.InstanceMetadata {
	t.Helper()
	meta := m3b14cStopHandOff(t, r.dir, r.e)
	entry := filepath.Join(r.dir.PendingDir(), "atlas")
	if at == "moved" || at == "unrecorded" {
		if err := os.Rename(filepath.Join(entry, "identity"), filepath.Join(r.dir.InstancePath("atlas"), "identity")); err != nil {
			t.Fatal("identity/ could not be moved")
		}
	}
	if at == "unrecorded" {
		if err := os.Remove(filepath.Join(entry, "pending.yaml")); err != nil {
			t.Fatal("pending.yaml could not be removed")
		}
	}
	return meta
}

// saveRecord saves the record as edit leaves it.
func (r *planRig) saveRecord(t *testing.T, edit func(m *config.InstanceMetadata)) {
	t.Helper()
	if _, err := r.dir.UpdateInstanceMetadata("atlas", func(m *config.InstanceMetadata) error { edit(m); return nil }); err != nil {
		stepFailed(t, "dir.UpdateInstanceMetadata", err)
	}
}

// envelopeOf is a printed error's kind and message.
func envelopeOf(t *testing.T, stdout string) (kind, message string) {
	t.Helper()
	var envelope struct {
		Error struct{ Kind, Message string }
	}
	if err := json.Unmarshal([]byte(stdout), &envelope); err != nil || envelope.Error.Message == "" {
		t.Fatalf("no error envelope:\n%s", printable(stdout))
	}
	return envelope.Error.Kind, envelope.Error.Message
}

// setupSHA is the digest of the setup's block as --setup-only prints it.
func (r *planRig) setupSHA(t *testing.T) string {
	t.Helper()
	stdout, stderr, code := r.run(t, "--setup-only")
	if code != 0 {
		t.Fatalf("--setup-only exited %d:\n%s", code, printable(stdout+stderr))
	}
	var doc struct{ SHA256 string }
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil || doc.SHA256 == "" {
		t.Fatal("--setup-only printed no digest")
	}
	return doc.SHA256
}

// wantClusterFacts is what the plan says of r's setup and its cluster: a
// test's own list, in the order the design gives.
func (r *planRig) wantClusterFacts(t *testing.T, sha, action string) []plan.Fact {
	t.Helper()
	line := m3b14cLine(t, r.e.p, testProjectNumber)
	mac, err := config.PlanLineHMAC(r.e.p.PlanKey, line)
	if err != nil {
		stepFailed(t, "config.PlanLineHMAC", err)
	}
	return []plan.Fact{
		plan.SetupFact{Type: "setup", SHA256: sha, LineHMAC: mac, ProjectOrigin: "given"},
		plan.CloudFact{Type: "cloud", Service: "container", Action: action, Target: "farcast-atlas"},
		plan.CloudFact{Type: "cloud", Service: "artifactregistry", Action: "create_repository", Target: "us-central1/atlas"},
		plan.CloudFact{Type: "cloud", Service: "artifactregistry", Action: "set_pull_grant", Target: "us-central1/atlas"},
		plan.RegionFact{Type: "region", Region: "us-central1"},
	}
}

// installPlanVectorFiles are the plan vectors of an install that goes on,
// under testdata/plan (TestInstallPlanVectors). As the abandon's, they are
// made from a pending install, so they are not among planVectors.
var installPlanVectorFiles = []string{"install", "install_new_project", "install_handoff_stopped", "install_cluster_running",
	"install_create_provisioning", "install_create_error"}

// The plan of a first install, in a project the operator named and in one
// its setup makes; of a hand-off that stopped; of an install whose
// cluster runs already; and of an instance whose create did not finish, one
// whose cluster is still being made and one with none. Each is of the whole
// FarCast, as --plan prints it for an install of a fake provider with gke's
// regions by the vectors' farcast (vectorWhole), but for what this machine's
// own keys and that provider change: the provider's name, and the digest of
// the setup's block, which is the setup vectors' own (testdata/install).
// None names the project's number, or of the instance's IDs any but the
// reader's account, which it grants to.
func TestInstallPlanVectors(t *testing.T) {
	usePlanVectorStamp(t)
	regions, ok := planck.RegionsOf("gke")
	if !ok {
		t.Fatal("gke has no region catalogue")
	}
	for _, name := range installPlanVectorFiles {
		t.Run(name, func(t *testing.T) {
			r := barePlanRig(t)
			r.dir = vectorConfigDir(t)
			planck.RegisterRegions(r.prov, regions)
			t.Cleanup(storage.AddProviderForTest(r.prov, "gcs"))
			setFor(t, &routerRegistry, func() *Registry {
				reg := defaultRegistry()
				vectorWhole(reg.byName["install"].(*installCommand).wholeCommands())
				return reg
			})
			p := vectorPending(config.PendingVerified)
			p.PlanKey = testPlanKey(t)
			if name == "install_new_project" {
				p.Project, p.ProjectOrigin = vectorNewProject, config.ProjectFromSetup
			}
			setup, err := renderSetup(p, vectorRoles(t))
			if err != nil {
				stepFailed(t, "renderSetup", err)
			}
			p.Provider = r.prov
			r.enrolled(t, p, vecCertNumber, time.Now())
			switch name {
			case "install_handoff_stopped":
				r.stop(t, "unrecorded")
			case "install_cluster_running":
				r.fp.finding = planck.ClusterFinding{State: planck.ClusterAdoptable}
			case "install_create_provisioning":
				r.unfinished(t, config.InstanceProvisioning)
				r.fp.finding = planck.ClusterFinding{State: planck.ClusterStarting}
			case "install_create_error":
				r.unfinished(t, config.InstanceError)
			}
			stdout, stderr, code := r.run(t, "--plan")
			if code != 0 || stderr != "" {
				t.Fatalf("--plan exited %d, %d bytes on stderr:\n%s", code, len(stderr), printable(stdout))
			}
			doc := printedDocument(t, []byte(stdout))
			b := decodedBound(t, doc)
			print := func(b plan.Bound) []byte {
				env, out, _ := installEnvAt(r.dir, output.ModeJSON, nil)
				if err := printWholePlan(env, b, vectorNow); err != nil {
					stepFailed(t, "printWholePlan", err)
				}
				return out.Bytes()
			}
			if printedDocument(t, print(b)).Digest != doc.Digest {
				t.Fatal("the printed plan, decoded and printed again, has another digest")
			}
			b.Target.Provider = "gke"
			for i, f := range b.Facts {
				if f, ok := f.(plan.SetupFact); ok {
					f.SHA256 = setup.SHA256
					b.Facts[i] = f
				}
			}
			got := print(b)
			quotesNoneOf(t, "the plan", string(got), append(unplanned(r.e), vecCertNumber, r.dir.Path(), r.prov))
			checkVector(t, "plan", name, got)
		})
	}
}

// enrolled makes p r's pending install, its keys enrolled at and its setup
// pasted in the project of that number.
func (r *planRig) enrolled(t *testing.T, p *config.Pending, number string, at time.Time) {
	t.Helper()
	if err := r.dir.CreatePending(p.Name, p); err != nil {
		stepFailed(t, "dir.CreatePending", err)
	}
	idDir, err := r.dir.PendingIdentityDir(p.Name)
	if err != nil {
		stepFailed(t, "dir.PendingIdentityDir", err)
	}
	store, ids, err := devicekey.Enrol(vectorDraws(7), idDir, []devicekey.Role{devicekey.Reader, devicekey.Writer}, at)
	if err != nil {
		stepFailed(t, "devicekey.Enrol", err)
	}
	r.e = entryOf(t, p)
	r.e.ids = ids
	m3b14cPasteAt(r.fed, r.e, number)
	if err := closeEnrolment(p.Name, store); err != nil {
		stepFailed(t, "closeEnrolment", err)
	}
}

// The plan of a verified install, printed as the reader and naming no
// endpoint, is what --confirm with its digest does, fact by fact: the cost
// first, then the setup and the cluster; the cluster as the plan's read asked
// for it; each image pushed and no other; each object written, in the plan's
// order and with the plan's bytes, but for what no plan can know; the grants,
// to the one it names and with its roles; and its notices said on stderr. The
// writer's keys open by --confirm's own consent and no other.
func TestInstallPlanIsWhatConfirmDoes(t *testing.T) {
	usePlanVectorStamp(t)
	r := newRunRig(t)
	_, setup := m3b14cWantSetup(t, r.dir, "atlas")
	b, digest := r.plan(t, theRest...)

	frame := b
	frame.Facts = nil
	sameBound(t, frame, plan.Bound{Protocol: plan.Protocol, FarCast: plan.Stamp(vectorStamp), Command: "install", Instance: "atlas",
		Options: []plan.Option{{Flag: "abandon", Value: "false"}}, ClusterIdentity: "none",
		Target: plan.Target{Provider: r.prov, Project: m3b14cProject, Region: "us-central1", Cluster: "farcast-atlas", CreatedAt: plan.Time(r.e.p.CreatedAt)}})
	if want := r.wantClusterFacts(t, setup.SHA256, "create_cluster"); b.Facts[0].FactType() != plan.TypeCost || !reflect.DeepEqual(b.Facts[1:1+len(want)], want) {
		t.Error("the plan does not begin with the cost, the setup and the cluster")
	}

	stdout, stderr, code := r.farcast(t, append(slices.Clone(theRest), "--confirm", digest)...)
	wholeResult(t, stdout, stderr, code)
	wholeFarCast(t, r)
	r.installed(t)
	if reads := r.fp.clusterReads; len(reads) != 2 || !reflect.DeepEqual(reads[1], *r.fp.created) || r.fp.created.NodeServiceAccount != r.e.nodeEmail {
		t.Error("the plan read another cluster than --confirm created")
	}
	h := r.holdings()
	meta, err := r.dir.LoadInstanceMetadata("atlas")
	if err != nil {
		t.Fatal("the record could not be loaded")
	}

	// The images.
	planned := map[string]bool{}
	for _, f := range factsOf[plan.ImageFact](b) {
		ref := strings.Replace(f.Target, "us-central1/atlas", meta.Registry.Prefix, 1)
		if planned[ref] = true; h.images[ref] != ref {
			t.Errorf("the plan pushes %s, which is not in the registry", f.Component)
		}
	}
	for _, pushed := range h.images {
		if !planned[pushed] {
			t.Error("the run pushed an image that the plan does not name")
		}
	}

	// The objects. What two parts apply alike, the namespace and the reader's
	// binding there, the plan states once. Four hold the certificates the run
	// made, or their hash.
	var sent []kubetest.Request
	for _, q := range r.server.Requests() {
		same := func(s kubetest.Request) bool { return s.Path == q.Path && bytes.Equal(s.Body, q.Body) }
		if q.As == fedWriterLabel && q.Method != http.MethodGet && !strings.Contains(q.Path, "/authorization.k8s.io/") && !slices.ContainsFunc(sent, same) {
			sent = append(sent, q)
		}
	}
	writes := factsOf[plan.WriteFact](b)
	if len(sent) != len(writes) {
		t.Fatalf("the plan writes %d objects and the run wrote %d", len(writes), len(sent))
	}
	late := map[string]bool{"Secret fatline-mtls": true, "Deployment fatline": true, "Secret datasphered-mtls": true, "StatefulSet datasphered": true}
	for i, w := range writes {
		path, method := factPath(t, w), http.MethodPatch
		if w.Method == plan.WriteCreate || w.Method == plan.WriteCreateMissing {
			path, method = path[:strings.LastIndex(path, "/")], http.MethodPost
		}
		if sent[i].Path != path || sent[i].Method != method {
			t.Errorf("write %d is %s %s; the plan says %s %s", i, sent[i].Method, sent[i].Path, method, path)
			continue
		}
		if !late[w.Kind+" "+w.Name] {
			sameSHA256(t, w.Kind+" "+w.Name, bytes.ReplaceAll(sent[i].Body, []byte(meta.Registry.Prefix), []byte("us-central1/atlas")), &w)
		}
	}

	// The grants, and everything at Google.
	policy := h.buckets[meta.Storage.Bucket]
	for _, g := range factsOf[plan.ReaderGrantFact](b) {
		held := g.Resource == plan.ReaderGrantRepository && slices.Contains(h.registries[registryRefFor(meta)].readers, g.Member) ||
			g.Resource == plan.ReaderGrantBucket && policyHolds(policy, g.Roles, g.Member)
		if g.Member != readerMember(r.e.readerEmail) || !held {
			t.Errorf("the reader does not hold the plan's grant on the %s", g.Resource)
		}
	}
	grants, mints := factsOf[plan.GrantFact](b), map[string]bool{}
	if len(grants) != 1 || !slices.Equal(grants[0].Roles, bucketRoles) { // whom the policy names is wholeFarCast's to hold
		t.Errorf("the plan's grants are %+v; want the keyholder's of the bucket", grants)
	}
	for role := range policy {
		if !slices.Contains(bucketRoles, role) && !slices.Contains(readerBucketRoles, role) {
			t.Errorf("the bucket's policy has %s, which the plan grants nobody", role)
		}
	}
	for _, m := range factsOf[plan.MintFact](b) {
		mints[m.What] = true
	}
	if len(mints) != 5 || len(h.cas) != 1 || len(h.keys) != 1 {
		t.Errorf("the plan mints %d things; this machine holds %d CAs and %d keys", len(mints), len(h.cas), len(h.keys))
	}

	for _, text := range noticesOf(b) {
		if !strings.Contains(stderr, text+"\n") {
			t.Errorf("--confirm did not say %q on stderr", text)
		}
	}
	if !strings.Contains(stderr, floorWarning) {
		t.Error("--confirm lost the warning of a limit below the floor")
	}
	quotesNoneOf(t, "--confirm", stdout+stderr, m3b14cValues(r.e))
}

// installed fails t unless atlas is installed: its cluster created, its
// record running with the setup's number, its entry gone, and the writer's
// keys opened under --confirm's consent and no other.
func (r *planRig) installed(t *testing.T) {
	t.Helper()
	if r.fp.created == nil {
		t.Fatal("no cluster was created")
	}
	pendingGone(t, r.dir, "atlas")
	meta, err := r.dir.LoadInstanceMetadata("atlas")
	if err != nil {
		stepFailed(t, "dir.LoadInstanceMetadata", err)
	}
	if meta.Status != config.InstanceRunning || meta.Identity == nil || meta.Identity.ProjectNumber != testProjectNumber {
		t.Error("the record is not a running instance's with the setup's number")
	}
	for _, c := range r.log.Calls() {
		if c.Op == "OpenForWrite" && c.Consent != devicekey.ConsentConfirmed {
			t.Error("the writer's keys were opened under another consent than --confirm's")
		}
	}
}

// An install that stopped between its "verified" and the closing of its keys'
// enrolment is planned as any other. The plan leaves the enrolment open:
// closing it is --confirm's, before its hand-off.
func TestInstallPlanLeavesTheEnrolmentOpen(t *testing.T) {
	r := emptyPlanRig(t)
	r.e = m3b14cPending(t, r.dir, "atlas", r.prov, config.RouteCertificate, config.PendingCoordinatesReceived, r.fed)
	r.edit(t, func(p *config.Pending) { p.State = config.PendingVerified })
	open := func(entry string) int {
		n := 0
		for _, role := range []string{"reader", "writer"} {
			if _, err := os.Lstat(filepath.Join(entry, "identity", role, "enrolling")); err == nil {
				n++
			}
		}
		return n
	}
	b, digest := r.plan(t)
	if len(b.Blocked) != 0 {
		t.Fatal("the plan is blocked")
	}
	if n := open(filepath.Join(r.dir.PendingDir(), "atlas")); n != 2 {
		t.Errorf("%d of the two roles' enrolments are open after --plan", n)
	}
	if stdout, stderr, code := r.run(t, "--confirm", digest); code != 0 {
		t.Fatalf("--confirm exited %d:\n%s", code, printable(stdout+stderr))
	}
	r.installed(t)
	if n := open(r.dir.InstancePath("atlas")); n != 0 {
		t.Errorf("%d roles' enrolments are open once it is installed", n)
	}
}

// The plan's human words name the time the install began, not one it was
// recorded at, and a dash for the endpoint it has not; its digest is the
// JSON's; and the line it ends with, run as a shell runs it, installs.
func TestInstallPlansOwnLineConfirmsIt(t *testing.T) {
	r := newPlanRig(t)
	_, digest := r.plan(t)
	stdout, stderr, code := routerInstall(t, r.dir, nil, "install", "--name", "atlas", "--plan")
	if code != 0 || stderr != "" {
		t.Fatalf("--plan exited %d:\n%s", code, printable(stderr))
	}
	if digestLine(t, stdout) != digest {
		t.Error("the human plan has another digest than the JSON's")
	}
	if want := "endpoint - (created " + plan.Time(r.e.p.CreatedAt) + ")"; !strings.Contains(stdout, want) {
		t.Errorf("the human plan does not say %q:\n%s", want, printable(stdout))
	}
	quotesNoneOf(t, "the human plan", stdout, unplanned(r.e))
	words := shellWords(t, confirmLineOf(stdout))
	if _, stderr, code := runLine(words); code != 0 {
		t.Fatalf("the plan's line exited %d:\n%s", code, printable(stderr))
	}
	r.installed(t)
}

// What the tests over everyPlanShape hold every other plan to, these are
// held to here, each as --plan prints it: the bound's own bytes and their
// digest, the same twice, in either mode, and at a terminal, where nothing is
// asked; the row's options, and who it read a cluster as; every value it binds
// shown in its rendering, which ends with the line that confirms it; nothing
// on stderr, no file written and nothing opened of the writer's.
func TestClusterlessPlansKeepEveryPlansRules(t *testing.T) {
	for _, p := range clusterlessPlans() {
		t.Run(p.String(), func(t *testing.T) {
			r := p.rig(t)
			before := treeOf(t, r.dir.Path())
			print := func(interactive bool, mode ...string) string {
				t.Helper()
				setInteractive(t, interactive)
				stdout, stderr, code := runLine(commandLine(r.dir, p.writeCommand, append(mode, "--plan")...))
				if code != 0 || stderr != "" {
					t.Fatalf("%s --plan exited %d:\n%s", p, code, printable(stderr))
				}
				return stdout
			}
			first := print(false, "-o", "json")
			doc := printedDocument(t, []byte(first))
			b := decodedBound(t, doc)
			if plan.DigestOf(doc.Bound) != doc.Digest || !strings.Contains(first, `"bound":`+string(doc.Bound)+"}") {
				t.Error("the digest is not of the bound as it is printed")
			}
			for _, again := range []string{print(false, "-o", "json"), print(true, "-o", "json")} {
				if d := printedDocument(t, []byte(again)); !bytes.Equal(d.Bound, doc.Bound) || d.Digest != doc.Digest {
					t.Error("the same install planned again, or at a terminal, is another plan")
				}
			}
			if !slices.Equal(b.Options, p.options) || b.Command != p.name || b.Instance != "atlas" || b.ClusterIdentity != p.reads || len(b.Blocked) != 0 {
				t.Errorf("the plan is of %s on %s with the options %v, cluster identity %s, %d blocks", b.Command, b.Instance, b.Options, b.ClusterIdentity, len(b.Blocked))
			}
			text := print(true)
			if digestLine(t, text) != doc.Digest {
				t.Error("the rendering has another digest")
			}
			if words := shellWords(t, confirmLineOf(text)); len(words) == 0 || words[len(words)-1] != doc.Digest {
				t.Error("the rendering does not end with the line that confirms it")
			}
			for i, f := range b.Facts {
				for _, want := range renderedValues(reflect.ValueOf(shownFact(f)), "") {
					if _, _, ok := placeholderServiceAccount(want); ok {
						want = principalText(want) // an account the run creates, in words
					}
					if !strings.Contains(text, want) {
						t.Errorf("fact %d (%s) binds a value its rendering does not show: %s", i, f.FactType(), printable(want))
					}
				}
			}
			r.writerIdle(t, p.String()+" --plan")
			sameTree(t, p.String()+" --plan", before, treeOf(t, r.dir.Path()))
		})
	}
}

// Every flag that changes what install does is bound in its plan or refused
// beside --plan and --confirm: the name is the plan's instance, --abandon an
// option, and each of the rest is a usage error before anything is read, so
// no plan is made, and none confirmed, of a run with a flag it says nothing
// of. The flags are install's own (behaviourFlags), so one added to it later
// is asked about here.
func TestInstallPlanBindsOrRefusesEveryFlag(t *testing.T) {
	for _, p := range clusterlessPlans() {
		t.Run(p.String(), func(t *testing.T) {
			r := p.rig(t)
			fs := commandFlags(p.cmd())
			refused, asked := 0, len(r.fed.Requests())
			for _, name := range behaviourFlags(p.cmd()) {
				if name == "name" || slices.ContainsFunc(p.options, func(o plan.Option) bool { return o.Flag == name }) {
					continue
				}
				given := "--" + name
				if !isBoolFlag(fs.Lookup(name)) {
					given += "=1"
				}
				for _, answer := range [][]string{{"--plan"}, {"--confirm", sampleDigest}} {
					reads := observeConfigReads(t)
					stdout, _, err := runDirect(t, r.dir, p.writeCommand, append(answer, given)...)
					var ue *usageError
					if !errors.As(err, &ue) || exitCodeOf(err) != 2 || !strings.Contains(err.Error(), "--"+name) {
						t.Errorf("%s %s %s = %v; want a usage error that names it", p, answer[0], given, err)
					}
					if len(stdout) != 0 || len(reads()) != 0 {
						t.Errorf("%s %s %s read or printed something before it was refused", p, answer[0], given)
					}
				}
				refused++
			}
			if refused < 10 {
				t.Errorf("%d flags were refused; install has more that change what it does", refused)
			}
			if n := len(r.fed.Requests()) - asked; n != 0 {
				t.Errorf("%d requests were sent", n)
			}
		})
	}
}

// The setup a plan binds is the one --setup-only showed, whatever has become
// of its entry since: verified, and with the hand-off stopped at each of its
// steps. The line's HMAC is there while the entry holds the key it is made
// with, and "" once pending.yaml is gone. --confirm then finishes the
// install, and the plan of a stopped hand-off is of its record. A setup that
// makes its project has another block, which the record tells too.
func TestInstallPlanBindsTheSetupShown(t *testing.T) {
	for _, row := range []struct {
		at     string
		origin config.ProjectOrigin
	}{{"", ""}, {"kept", ""}, {"moved", ""}, {"unrecorded", ""}, {"", config.ProjectFromSetup}, {"moved", config.ProjectFromSetup}, {"unrecorded", config.ProjectFromSetup}} {
		at, given := row.at, "given"
		if row.origin != "" {
			given = "setup"
		}
		t.Run("hand-off "+at+", project "+given, func(t *testing.T) {
			endSettle(t)
			r := emptyPlanRig(t)
			r.e = m3b14cPending(t, r.dir, "atlas", r.prov, config.RouteCertificate, config.PendingSetupShown, r.fed)
			r.edit(t, func(p *config.Pending) { p.ProjectOrigin = row.origin })
			shown := r.setupSHA(t)
			line := m3b14cLine(t, r.e.p, testProjectNumber)
			if stdout, stderr, code := r.run(t, "--verify-only", "--coordinates", line); code != 0 {
				t.Fatalf("--verify-only exited %d:\n%s", code, printable(stdout+stderr))
			}
			p, err := r.dir.LoadPending("atlas")
			if err != nil || p.State != config.PendingVerified || p.PlanKey != r.e.p.PlanKey {
				t.Fatal("the entry is not verified, or lost its plan key")
			}
			r.e.p = p
			r.lookAway()
			if at != "" {
				r.stop(t, at)
			}
			mac, err := config.PlanLineHMAC(p.PlanKey, line)
			if err != nil {
				stepFailed(t, "config.PlanLineHMAC", err)
			}
			if at == "unrecorded" {
				mac = ""
			}
			b, digest := r.plan(t)
			if got, ok := b.Facts[1].(plan.SetupFact); !ok || got != (plan.SetupFact{Type: "setup", SHA256: shown, LineHMAC: mac, ProjectOrigin: given}) {
				t.Error("the plan's setup is not the one --setup-only showed, or its line's HMAC is not the entry's")
			}
			if b.Target.CreatedAt != plan.Time(p.CreatedAt) || b.Target.Cluster != "farcast-atlas" {
				t.Error("the plan's target is not the install's")
			}
			if stdout, stderr, code := r.run(t, "--confirm", digest); code != 0 {
				t.Fatalf("--confirm exited %d:\n%s", code, printable(stdout+stderr))
			}
			r.installed(t)
		})
	}
}

// A plan writes the reader's renewed leaf and nothing else, as every plan on
// the certificate route may.
func TestInstallPlanRenewsTheReadersLeafAlone(t *testing.T) {
	r := emptyPlanRig(t)
	p := vectorPending(config.PendingVerified)
	p.Provider, p.PlanKey = r.prov, testPlanKey(t)
	r.enrolled(t, p, vecCertNumber, time.Now().Add(-80*24*time.Hour))
	before := treeOf(t, r.dir.Path())
	stdout, stderr, code := r.run(t, "--plan")
	if code != 0 || stderr != "" || len(decodedBound(t, printedDocument(t, []byte(stdout))).Blocked) != 0 {
		t.Fatalf("--plan exited %d:\n%s", code, printable(stdout+stderr))
	}
	after := treeOf(t, r.dir.Path())
	var changed []string
	for p, was := range before {
		if after[p] != was {
			changed = append(changed, filepath.Base(p))
		}
	}
	slices.Sort(changed)
	if len(after) != len(before) || !slices.Equal(changed, []string{"leaf.crt", "leaf.key"}) || after["pending/atlas/identity/reader/leaf.crt"] == before["pending/atlas/identity/reader/leaf.crt"] {
		t.Errorf("--plan changed %q; want the reader's leaf and its key", changed)
	}
}

// --confirm compares before it does anything else: an install whose region,
// limit, number, plan key or state was edited since its plan, or whose
// cluster has appeared, is another plan, plan_changed even where the new one
// is blocked. The writer is untouched, no file is written, and neither the
// old value nor the new is named where it is secret.
func TestInstallConfirmComparesFirst(t *testing.T) {
	const otherNumber = "111111111111"
	for _, row := range []struct {
		name string
		stop string // a stopped hand-off's step, "" for a pending install
		edit func(t *testing.T, r *planRig)
	}{
		{"the region", "", func(t *testing.T, r *planRig) { r.edit(t, func(p *config.Pending) { p.Region = "europe-west4" }) }},
		{"the limit", "", func(t *testing.T, r *planRig) { r.edit(t, func(p *config.Pending) { p.CostLimit.Amount = 60 }) }},
		{"the number", "", func(t *testing.T, r *planRig) {
			m3b14cPasteAt(r.fed, r.e, otherNumber)
			r.edit(t, func(p *config.Pending) { p.ProjectNumber = otherNumber })
		}},
		{"the plan key", "", func(t *testing.T, r *planRig) { r.edit(t, func(p *config.Pending) { p.PlanKey = testPlanKey(t) }) }},
		{"the state", "", func(t *testing.T, r *planRig) {
			r.edit(t, func(p *config.Pending) { p.State = config.PendingCoordinatesReceived })
		}},
		{"a cluster running", "", func(t *testing.T, r *planRig) { r.fp.finding = planck.ClusterFinding{State: planck.ClusterAdoptable} }},
		{"a cluster in the way", "", func(t *testing.T, r *planRig) {
			r.fp.finding = planck.ClusterFinding{State: planck.ClusterFailed, Why: "it is in an error state"}
		}},
		{"a record's limit", "moved", func(t *testing.T, r *planRig) {
			r.saveRecord(t, func(m *config.InstanceMetadata) { m.CostLimit.Amount = 60 })
		}},
		{"a record being released", "moved", func(t *testing.T, r *planRig) {
			r.saveRecord(t, func(m *config.InstanceMetadata) { m.Status = config.InstanceDeleting })
		}},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newPlanRig(t)
			if row.stop != "" {
				r.stop(t, row.stop)
			}
			_, digest := r.plan(t)
			row.edit(t, r)
			before := treeOf(t, r.dir.Path())
			stdout, stderr, code := r.run(t, "--confirm", digest)
			kind, message := envelopeOf(t, stdout)
			if code != 1 || kind != kindPlanChanged || !strings.Contains(message, "the plan for this command is now") {
				t.Errorf("--confirm exited %d, %s: %s; want plan_changed", code, kind, printable(message))
			}
			r.writerIdle(t, "--confirm of another plan")
			sameTree(t, "--confirm of another plan", before, treeOf(t, r.dir.Path()))
			quotesNoneOf(t, "--confirm of another plan", stdout+stderr, append(m3b14cValues(r.e), otherNumber, string(testPlanKey(t))))
		})
	}
}

// installBlock is an install a plan is blocked for: the kind, what its words
// say, and whether Google was asked anything first.
type installBlock struct {
	name  string
	make  func(t *testing.T) *planRig
	kind  string
	says  []string
	asked bool
}

func installBlocks() []installBlock {
	at := func(route config.Route, state config.PendingState) func(t *testing.T) *planRig {
		return func(t *testing.T) *planRig {
			r := emptyPlanRig(t)
			r.e = m3b14cPending(t, r.dir, "atlas", r.prov, route, state, r.fed)
			return r
		}
	}
	verified := func(then func(t *testing.T, r *planRig)) func(t *testing.T) *planRig {
		return func(t *testing.T) *planRig {
			r := newPlanRig(t)
			then(t, r)
			return r
		}
	}
	found := func(state planck.ClusterState, why string) func(t *testing.T) *planRig {
		return verified(func(_ *testing.T, r *planRig) { r.fp.finding = planck.ClusterFinding{State: state, Why: why} })
	}
	readFails := func(err error) func(t *testing.T) *planRig {
		return verified(func(_ *testing.T, r *planRig) { r.fp.findingErr = err })
	}
	noKey := func(p *config.Pending) { p.PlanKey = "" }
	verify := "'farcast install --name atlas --verify-only --coordinates <line>' verifies its setup"
	unfinished := func(finding planck.ClusterFinding, err error) func(t *testing.T) *planRig {
		return verified(func(t *testing.T, r *planRig) {
			r.unfinished(t, config.InstanceError)
			r.fp.finding, r.fp.findingErr = finding, err
		})
	}
	itsOwn := []string{`a cluster named "farcast-atlas" is in region us-central1 and cannot be used: it is in an error state.`,
		"An earlier run of this install most likely made it, but farcast cannot tell", "'farcast release atlas' deletes it", "a new install can then begin"}
	unusable := []string{`a cluster named "farcast-atlas"`, "in region us-central1 already and cannot be used: it is in an error state.",
		"This install did not make it and will not touch it. Look at it in the provider's console", "delete it there and try this install again"}
	kept := append(slices.Clone(unusable), "otherwise leave this install as it is, since releasing it would delete that cluster, and begin another, under another name")
	askedHandOff := func(state planck.ClusterState) func(t *testing.T) *planRig {
		return verified(func(t *testing.T, r *planRig) {
			r.stop(t, "moved")
			r.saveRecord(t, func(m *config.InstanceMetadata) { m.ClusterAsked = true })
			r.fp.finding = planck.ClusterFinding{State: state, Why: "it is in an error state"}
		})
	}
	return []installBlock{
		{"keys_made", at(config.RouteCertificate, config.PendingKeysMade), kindInstallState, []string{verify}, false},
		{"setup_shown", at(config.RouteCertificate, config.PendingSetupShown), kindInstallState, []string{verify}, false},
		{"coordinates_received", at(config.RouteCertificate, config.PendingCoordinatesReceived), kindInstallState, []string{verify}, false},
		{"fallback 3", at(config.RouteGoogleMadeKey, config.PendingVerified), kindInstallState, []string{"a Google-made key", "--coordinates <line>'"}, false},
		{"no plan key", verified(func(t *testing.T, r *planRig) { r.edit(t, noKey) }), kindInstallState, []string{"'farcast install --name atlas --abandon'"}, false},
		{"a stopped hand-off with no plan key", verified(func(t *testing.T, r *planRig) { r.edit(t, noKey); r.e.p.PlanKey = ""; r.stop(t, "kept") }),
			kindInstallState, []string{"'farcast install --name atlas --coordinates <line> --yes' makes its cluster and image registry alone"}, false},
		{"a record being released", verified(func(t *testing.T, r *planRig) {
			r.stop(t, "moved")
			r.saveRecord(t, func(m *config.InstanceMetadata) { m.Status = config.InstanceDeleting })
		}), kindInstallState, []string{"farcast release atlas"}, false},
		{"the reader's keys gone", verified(func(t *testing.T, r *planRig) { r.noKeysOf(t, "reader") }), kindCredentialMissing, []string{"holds no reader keys"}, false},
		{"the writer's keys gone", verified(func(t *testing.T, r *planRig) { r.noKeysOf(t, "writer") }), kindCredentialMissing, []string{"holds no writer keys"}, false},
		{"both keys gone", verified(func(t *testing.T, r *planRig) { r.noKeysOf(t, "") }), kindCredentialMissing, []string{"holds no reader keys"}, false},
		{"a stopped hand-off's writer keys gone", verified(func(t *testing.T, r *planRig) {
			r.stop(t, "moved")
			if err := os.RemoveAll(filepath.Join(r.dir.InstancePath("atlas"), "identity", "writer")); err != nil {
				t.Fatal("the writer's keys could not be removed")
			}
		}), kindCredentialMissing, []string{"writer"}, false},
		{"anchors that ended", func(t *testing.T) *planRig {
			r := emptyPlanRig(t)
			p := vectorPending(config.PendingVerified)
			p.Provider, p.PlanKey = r.prov, testPlanKey(t)
			r.enrolled(t, p, vecCertNumber, time.Now().Add(-400*24*time.Hour))
			return r
		}, kindCredentialExpired, []string{"atlas"}, false},
		{"the reader's exchange refused", verified(func(_ *testing.T, r *planRig) {
			r.fed.RemoveProvider(testProjectNumber, r.e.p.Draw.Pool, r.e.p.Draw.ReaderProvider)
		}), kindCredentialRefused, []string{"reader was refused before it could look for its cluster"}, true},
		{"the reader's account refused", verified(func(_ *testing.T, r *planRig) { r.fed.Unbind(r.e.ids[0].ID().Hex(), r.e.readerEmail) }),
			kindCredentialRefused, []string{"reader was refused before it could look for its cluster"}, true},
		{"the read forbidden", readFails(leaky(planck.ErrReadForbidden)), kindForbidden, []string{"did not let instance \"atlas\"'s reader look for its cluster"}, true},
		{"the read not accepted", readFails(leaky(planck.ErrReadUnauthorized)), kindUnauthorized, []string{"did not accept it"}, true},
		{"a region refused", readFails(leaky(status.Error(codes.InvalidArgument, "location is not valid"))), kindClusterRejected,
			[]string{"region us-central1 (InvalidArgument)", "'farcast install --name atlas --abandon'"}, true},
		{"a region not found", readFails(leaky(status.Error(codes.NotFound, "no location"))), kindClusterRejected, []string{"region us-central1 (NotFound)"}, true},
		{"a cluster that failed", found(planck.ClusterFailed, "it is in an error state"), kindClusterForeign, append(slices.Clone(unusable), "'farcast install --name atlas --abandon'"), true},
		{"a cluster not as asked", found(planck.ClusterOther, "it is in an error state"), kindClusterForeign, append(slices.Clone(unusable), "'farcast install --name atlas --abandon'"), true},
		{"another install's cluster", found(planck.ClusterForeign, "it is in an error state"), kindClusterForeign, append(slices.Clone(unusable), "'farcast install --name atlas --abandon'"), true},
		{"another install's cluster, beside an instance whose own create did not finish", unfinished(planck.ClusterFinding{State: planck.ClusterForeign, Why: "it is in an error state"}, nil),
			kindClusterForeign, kept, true},
		{"another install's cluster, a hand-off stopped", verified(func(t *testing.T, r *planRig) {
			r.stop(t, "moved")
			r.fp.finding = planck.ClusterFinding{State: planck.ClusterForeign, Why: "it is in an error state"}
		}), kindClusterForeign, append(slices.Clone(unusable), "otherwise 'farcast release atlas' releases this install and deletes nothing in the cloud"), true},
		// An entry that came back after it was removed: release takes the
		// instance for any other, and deletes the cluster of its name.
		{"another install's cluster, beside a hand-off whose record asked for one", askedHandOff(planck.ClusterForeign), kindClusterForeign, kept, true},
		{"a cluster that failed, a create unfinished whose entry came back", askedHandOff(planck.ClusterFailed), kindClusterFailed, itsOwn, true},
		{"a cluster that failed, a hand-off stopped", verified(func(t *testing.T, r *planRig) {
			r.stop(t, "moved")
			r.fp.finding = planck.ClusterFinding{State: planck.ClusterFailed, Why: "it is in an error state"}
		}), kindClusterForeign, append(slices.Clone(unusable), "otherwise 'farcast release atlas' releases this install and deletes nothing in the cloud, and another can begin, under another name"), true},
		{"a region refused, a hand-off stopped", verified(func(t *testing.T, r *planRig) {
			r.stop(t, "moved")
			r.fp.findingErr = leaky(status.Error(codes.InvalidArgument, "location is not valid"))
		}), kindClusterRejected, []string{"region us-central1 (InvalidArgument)", "'farcast release atlas' releases this install and deletes nothing in the cloud"}, true},
		{"a cluster that failed, a create unfinished", unfinished(planck.ClusterFinding{State: planck.ClusterFailed, Why: "it is in an error state"}, nil),
			kindClusterFailed, itsOwn, true},
		{"a cluster not as asked, a create unfinished", unfinished(planck.ClusterFinding{State: planck.ClusterOther, Why: "it is in an error state"}, nil),
			kindClusterFailed, itsOwn, true},
		{"a cluster being deleted, a create unfinished", unfinished(planck.ClusterFinding{State: planck.ClusterStopping, Why: "it is being deleted"}, nil),
			kindClusterRejected, []string{"and it is being deleted: try this install again later"}, true},
		{"a region refused, a create unfinished", unfinished(planck.ClusterFinding{}, leaky(status.Error(codes.InvalidArgument, "location is not valid"))),
			kindClusterRejected, []string{"region us-central1 (InvalidArgument)", "'farcast release atlas' releases this instance, and another can begin"}, true},
		{"the read forbidden, a create unfinished", unfinished(planck.ClusterFinding{}, leaky(planck.ErrReadForbidden)), kindForbidden,
			[]string{"did not let instance \"atlas\"'s reader look for its cluster"}, true},
		{"the writer's keys gone, a create unfinished", verified(func(t *testing.T, r *planRig) {
			r.unfinished(t, config.InstanceProvisioning)
			r.noWriterKeys(t)
		}), kindCredentialMissing, []string{"writer"}, false},
		{"anchors that ended, a create unfinished", func(t *testing.T) *planRig {
			r := emptyPlanRig(t)
			p := vectorPending(config.PendingVerified)
			p.Provider, p.PlanKey = r.prov, testPlanKey(t)
			r.enrolled(t, p, vecCertNumber, time.Now().Add(-400*24*time.Hour))
			r.unfinished(t, config.InstanceProvisioning)
			return r
		}, kindCredentialExpired, []string{"atlas"}, false},
		{"fallback 3, a create unfinished", func(t *testing.T) *planRig {
			r := emptyPlanRig(t)
			r.unfinishedKey(t, config.InstanceError)
			return r
		}, kindInstallState, []string{"a Google-made key", "'farcast install --name atlas --coordinates <line>'"}, false},
		{"a cluster being deleted", found(planck.ClusterStopping, "it is being deleted"), kindClusterRejected, []string{"and it is being deleted: try this install again later"}, true},
		{"a cluster in a state not known", found(planck.ClusterUnknown, "it is in a state FarCast does not know"), kindClusterRejected, []string{"try this install again later"}, true},
		{"a finding of a later planck", found("upgrading", ""), kindClusterRejected, []string{"and it is in a state this farcast does not know: try this install again later"}, true},
		{"a finding of no known state", found("mended", ""), kindClusterRejected, []string{"it is in a state this farcast does not know"}, true},
	}
}

// leaky is err as Google's client returns it, naming what no output may: the
// project's number.
func leaky(err error) error {
	return fmt.Errorf("gke: read projects/%s/locations/us-central1/clusters/farcast-atlas: %w", testProjectNumber, err)
}

// noKeysOf removes role's keys, or with "" both, from the entry.
func (r *planRig) noKeysOf(t *testing.T, role string) {
	t.Helper()
	if err := os.RemoveAll(filepath.Join(r.dir.PendingDir(), "atlas", "identity", role)); err != nil {
		t.Fatal("the keys could not be removed")
	}
}

// Each thing that keeps an install from going on is its plan's one block,
// with its kind and what to do, and no fact; what this machine knows is told
// before Google is asked anything; and --confirm of that plan refuses in the
// block's words, the writer untouched and nothing written.
func TestInstallPlanBlocks(t *testing.T) {
	for _, row := range installBlocks() {
		t.Run(row.name, func(t *testing.T) {
			r := row.make(t)
			b, digest := r.plan(t)
			if len(b.Blocked) != 1 || len(b.Facts) != 0 {
				t.Fatalf("the plan has %d blocks and %d facts; want one block alone", len(b.Blocked), len(b.Facts))
			}
			if b.Blocked[0].Kind != row.kind {
				t.Errorf("blocked %s; want %s: %s", b.Blocked[0].Kind, row.kind, printable(b.Blocked[0].Message))
			}
			for _, words := range row.says {
				if !strings.Contains(b.Blocked[0].Message, words) {
					t.Errorf("the block does not say %q: %s", words, printable(b.Blocked[0].Message))
				}
			}
			releasable := strings.Contains(row.name, "a create unfinished") || strings.Contains(row.name, "a hand-off stopped")
			if (row.kind == kindClusterFailed || row.kind == kindClusterForeign) && !releasable && strings.Contains(b.Blocked[0].Message, "farcast release") {
				t.Error("the block sends its reader to release, which deletes a cluster that is not known to be the install's")
			}
			if b.Target.Cluster != "farcast-atlas" || b.Target.Region != "us-central1" || b.Target.CreatedAt != plan.Time(r.e.p.CreatedAt) {
				t.Error("a blocked plan's target is not the install's")
			}
			if asked := len(r.fed.Requests()) != 0; asked != row.asked {
				t.Errorf("Google was asked: %t; want %t", asked, row.asked)
			}
			before := treeOf(t, r.dir.Path())
			stdout, stderr, code := r.run(t, "--confirm", digest)
			kind, message := envelopeOf(t, stdout)
			if code != 1 || kind != row.kind || !strings.Contains(message, b.Blocked[0].Message) {
				t.Errorf("--confirm exited %d, %s: %s; want the block's refusal", code, kind, printable(message))
			}
			r.writerIdle(t, "--confirm of a blocked plan")
			sameTree(t, "--confirm of a blocked plan", before, treeOf(t, r.dir.Path()))
			quotesNoneOf(t, "--confirm of a blocked plan", stdout+stderr, m3b14cValues(r.e))
		})
	}
}

// No answer is no plan: a read that did not answer, or answered what says
// nothing of the reader or of the cluster, fails --plan with its kind, in
// words that name no number, and prints no digest; and so does a provider
// that cannot be asked, whose create nobody may guess at.
func TestInstallPlanUnread(t *testing.T) {
	for _, row := range []struct {
		name string
		edit func(t *testing.T, r *planRig)
		kind string
		says string
	}{
		{"a deadline", func(_ *testing.T, r *planRig) { r.fp.findingErr = leaky(status.Error(codes.DeadlineExceeded, "x")) }, kindTimeout, "Google did not answer in time"},
		{"a deadline of the context's", func(_ *testing.T, r *planRig) { r.fp.findingErr = leaky(context.DeadlineExceeded) }, kindTimeout, "Google did not answer in time"},
		{"no route to Google", func(_ *testing.T, r *planRig) { r.fp.findingErr = leaky(status.Error(codes.Unavailable, "x")) }, kindClusterUnreachable, "Google could not be reached"},
		{"a call ended", func(_ *testing.T, r *planRig) { r.fp.findingErr = leaky(status.Error(codes.Canceled, "x")) }, kindClusterUnreachable, "the run was stopped"},
		{"an answer of nothing known", func(_ *testing.T, r *planRig) { r.fp.findingErr = leaky(status.Error(codes.Internal, "x")) }, kindInternal, "(Internal)"},
		{"an error with no code", func(_ *testing.T, r *planRig) { r.fp.findingErr = leaky(errors.New("x")) }, kindInternal, "(Unknown)"},
		{"no token service", func(_ *testing.T, r *planRig) { r.fed.Close() }, kindClusterUnreachable, "could not be looked for as its reader"},
		{"a provider that cannot be asked", func(t *testing.T, r *planRig) {
			prov := registerProvider(t, clusterOnlyProvider{r.fp})
			r.edit(t, func(p *config.Pending) { p.Provider = prov })
		}, kindInternal, "cannot say what a create of instance \"atlas\"'s cluster would meet"},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newPlanRig(t)
			row.edit(t, r)
			before := treeOf(t, r.dir.Path())
			for _, args := range [][]string{{"--plan"}, {"--confirm", sampleDigest}} {
				stdout, stderr, code := r.run(t, args...)
				kind, message := envelopeOf(t, stdout)
				if code != 1 || kind != row.kind || !strings.Contains(message, row.says) || !strings.Contains(message, "this run created nothing") {
					t.Errorf("%s exited %d, %s: %s; want %s saying %q", args[0], code, kind, printable(message), row.kind, row.says)
				}
				quotesNoneOf(t, args[0], stdout+stderr, m3b14cValues(r.e))
			}
			r.writerIdle(t, "a plan that could not be made")
			sameTree(t, "a plan that could not be made", before, treeOf(t, r.dir.Path()))
		})
	}
}

// The names a plan is refused for are the ones every run of install that
// goes on with one refuses, in their words and before anything is sent. An
// instance that lacks a part is TestInstallOnEveryRecord's: a plan takes it.
func TestInstallPlanRefusesTheNamesAResumeRefuses(t *testing.T) {
	for _, row := range []struct {
		name string
		make func(t *testing.T, r *planRig)
	}{
		{"a free name", func(*testing.T, *planRig) {}},
		{"an instance", func(t *testing.T, r *planRig) {
			meta := vectorMeta()
			meta.Name = "atlas"
			writeRecord(t, r.dir, meta)
		}},
		{"a whole instance that does not answer", func(t *testing.T, r *planRig) {
			r.e = pendingAtVerified(t, r.dir, "atlas", r.prov, config.RouteCertificate, r.fed)
			r.unfinished(t, config.InstanceProvisioning)
			r.saveRecord(t, func(m *config.InstanceMetadata) {
				for _, step := range wholeProgress {
					step(m)
				}
				m.Status = config.InstanceUnreachable
			})
		}},
		{"an instance being released", func(t *testing.T, r *planRig) {
			r.e = pendingAtVerified(t, r.dir, "atlas", r.prov, config.RouteCertificate, r.fed)
			r.unfinished(t, config.InstanceDeleting)
		}},
		{"a device add", func(t *testing.T, r *planRig) {
			p := vectorPending(config.PendingSetupShown)
			p.Kind = config.PendingDeviceAdd
			if err := r.dir.CreatePending("atlas", p); err != nil {
				stepFailed(t, "dir.CreatePending", err)
			}
		}},
		{"an entry with no pending.yaml", func(t *testing.T, r *planRig) { emptyPendingEntry(t, r.dir, "atlas") }},
		{"an entry that does not parse", func(t *testing.T, r *planRig) {
			pendingAtVerified(t, r.dir, "atlas", r.prov, config.RouteCertificate, nil)
			if err := os.WriteFile(filepath.Join(r.dir.PendingDir(), "atlas", "pending.yaml"), []byte("name: [\n"), 0o600); err != nil {
				t.Fatal("pending.yaml could not be written")
			}
		}},
		{"a record beside its entry, running", func(t *testing.T, r *planRig) {
			r.e = pendingAtVerified(t, r.dir, "atlas", r.prov, config.RouteCertificate, r.fed)
			r.stop(t, "kept")
			r.saveRecord(t, func(m *config.InstanceMetadata) { m.Status = config.InstanceRunning })
		}},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := emptyPlanRig(t)
			r.e = m3b14cEntry{p: &config.Pending{}}
			if err := r.dir.Ensure(); err != nil {
				stepFailed(t, "dir.Ensure", err)
			}
			row.make(t, r)
			before := treeOf(t, r.dir.Path())
			want, _, wantCode := r.run(t, "--coordinates", testProjectNumber, "--yes")
			for _, args := range [][]string{{"--plan"}, {"--confirm", sampleDigest}} {
				stdout, stderr, code := r.run(t, args...)
				if stdout != want || code != wantCode || code != 1 {
					t.Errorf("%s exited %d with another refusal than --coordinates':\n%s", args[0], code, printable(stdout+stderr))
				}
			}
			if n := len(r.fed.Requests()); n != 0 {
				t.Errorf("%d requests were sent; want none", n)
			}
			sameTree(t, "a refused plan", before, treeOf(t, r.dir.Path()))
		})
	}
}

// What another farcast changes after the comparison is seen before anything
// is done: --confirm refuses it as a changed plan, in words that say it
// recorded and created nothing, and leaves what it found. The lock of a run
// keeps the abandons away, so this is a system that has none.
func TestInstallConfirmLooksAgainAfterTheComparison(t *testing.T) {
	noRunLock(t)
	for _, row := range []struct {
		name string
		stop string
		then func(t *testing.T, r *planRig)
	}{
		{"the limit edited", "", func(t *testing.T, r *planRig) { r.edit(t, func(p *config.Pending) { p.CostLimit.Amount = 60 }) }},
		{"the entry abandoned", "", func(t *testing.T, r *planRig) {
			if _, _, code := r.run(t, "--abandon", "--yes"); code != 0 {
				t.Error("the abandon failed")
			}
		}},
		{"another install of the name", "", func(t *testing.T, r *planRig) {
			if _, _, code := r.run(t, "--abandon", "--yes"); code != 0 {
				t.Error("the abandon failed")
			}
			pendingAtVerified(t, r.dir, "atlas", r.prov, config.RouteCertificate, r.fed)
		}},
		{"handed off by another", "", func(t *testing.T, r *planRig) { r.stop(t, "kept") }},
		{"a record being released", "moved", func(t *testing.T, r *planRig) {
			r.saveRecord(t, func(m *config.InstanceMetadata) { m.Status = config.InstanceDeleting })
		}},
		{"a record's limit edited", "unrecorded", func(t *testing.T, r *planRig) {
			r.saveRecord(t, func(m *config.InstanceMetadata) { m.CostLimit.Amount = 60 })
		}},
		{"a hand-off finished by another", "moved", func(t *testing.T, r *planRig) {
			if err := r.dir.ResumeAdoption("atlas"); err != nil {
				stepFailed(t, "dir.ResumeAdoption", err)
			}
		}},
		{"an unfinished create, being released", config.InstanceError, func(t *testing.T, r *planRig) {
			r.saveRecord(t, func(m *config.InstanceMetadata) { m.Status = config.InstanceDeleting })
		}},
		{"an unfinished create, released", config.InstanceProvisioning, func(t *testing.T, r *planRig) { m3b14fix2Gone(t, r.dir) }},
		{"an unfinished create, finished by another", config.InstanceProvisioning, func(t *testing.T, r *planRig) {
			r.saveRecord(t, func(m *config.InstanceMetadata) { m.Status = config.InstanceRunning })
		}},
		{"an unfinished create, gone on with by another", config.InstanceError, func(t *testing.T, r *planRig) {
			r.saveRecord(t, func(m *config.InstanceMetadata) { m.Status = config.InstanceProvisioning })
		}},
		{"an unfinished create, its limit edited", config.InstanceProvisioning, func(t *testing.T, r *planRig) {
			r.saveRecord(t, func(m *config.InstanceMetadata) { m.CostLimit.Amount = 60 })
		}},
		{"an unfinished create, an entry beside it", config.InstanceProvisioning, func(t *testing.T, r *planRig) { emptyPendingEntry(t, r.dir, "atlas") }},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newPlanRig(t)
			switch row.stop {
			case "":
			case config.InstanceProvisioning, config.InstanceError:
				r.unfinished(t, row.stop)
			default:
				r.stop(t, row.stop)
			}
			_, digest := r.plan(t)
			var left map[string]string
			installAfterCompare = func() {
				installAfterCompare = nil
				row.then(t, r)
				left = treeOf(t, r.dir.Path())
			}
			t.Cleanup(func() { installAfterCompare = nil })
			stdout, stderr, code := r.run(t, "--confirm", digest)
			kind, message := envelopeOf(t, stdout)
			if code != 1 || kind != kindPlanChanged || !strings.Contains(message, "changed on this machine after its plan was compared, so this run recorded and created nothing") {
				t.Errorf("--confirm exited %d, %s: %s; want plan_changed", code, kind, printable(message))
			}
			if left == nil {
				t.Fatal("--confirm refused before the comparison")
			}
			r.writerIdle(t, "--confirm of an install that moved")
			sameTree(t, "--confirm of an install that moved", left, treeOf(t, r.dir.Path()))
			quotesNoneOf(t, "--confirm of an install that moved", stdout+stderr, m3b14cValues(r.e))
		})
	}
}

// A run stopped between its comparison and the hand-off goes no further:
// nothing is recorded, moved or asked for, and the same digest is confirmed
// again.
func TestInstallConfirmStoppedHandsNothingOff(t *testing.T) {
	for _, stop := range []string{"", "moved"} {
		r := newPlanRig(t)
		if stop != "" {
			r.stop(t, stop)
		}
		_, digest := r.plan(t)
		ctx, cancel := context.WithCancel(context.Background())
		var left map[string]string
		installAfterCompare = func() { installAfterCompare = nil; left = treeOf(t, r.dir.Path()); cancel() }
		t.Cleanup(func() { installAfterCompare = nil })
		var out, errb bytes.Buffer
		code := run(ctx, []string{"farcast", "--config", r.dir.Path(), "-o", "json", "install", "--name", "atlas", "--confirm", digest}, strings.NewReader(""), &out, &errb)
		if _, message := envelopeOf(t, out.String()); code != 1 || !strings.Contains(message, "was stopped before it went on (context canceled): this run created nothing") {
			t.Errorf("%q: exit %d: %s", stop, code, printable(message))
		}
		r.writerIdle(t, "a stopped --confirm")
		sameTree(t, "a stopped --confirm", left, treeOf(t, r.dir.Path()))
		if _, _, code := r.run(t, "--confirm", digest); code != 0 {
			t.Errorf("%q: the same digest, confirmed again, exited %d", stop, code)
		}
	}
}

// --confirm waits for the cluster no longer than its bound. What ends the
// wait is a timer's cancel with a cause, and never a deadline the client
// would read as its calls'; the record is left at provisioning, byte for
// byte as it was when the create was asked for, since the create may still
// finish; and the refusal, create_unfinished, says so whatever words the
// client gave, and names the way on and release.
func TestInstallConfirmStopsWaitingForTheCluster(t *testing.T) {
	for _, row := range []struct {
		name string
		stop string
		err  error
	}{
		{"a first install", "", nil},
		{"a hand-off stopped", "moved", nil},
		{"a create that failed before", config.InstanceError, nil},
		{"a create that did not end before", config.InstanceProvisioning, nil},
		{"the client's own words for a cancelled call", "", leaky(status.Error(codes.Canceled, "context canceled"))},
		{"a client that calls it a deadline", "", leaky(status.Error(codes.DeadlineExceeded, "x"))},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newPlanRig(t)
			switch row.stop {
			case "":
			case config.InstanceProvisioning, config.InstanceError:
				r.unfinished(t, row.stop)
			default:
				r.stop(t, row.stop)
			}
			_, digest := r.plan(t)
			boundCreate(t, 50*time.Millisecond)
			var atCreate map[string]string
			r.fp.createErr = row.err
			r.fp.createWaits = func() { atCreate = treeOf(t, r.dir.Path()) }
			stdout, stderr, code := r.run(t, "--confirm", digest)
			kind, message := envelopeOf(t, stdout)
			if code != 1 || kind != kindCreateUnfinished {
				t.Fatalf("--confirm exited %d, %s: %s; want create_unfinished", code, kind, printable(message))
			}
			for _, words := range []string{"was not ready 50ms after", "Google may still finish the cluster, which bills once it runs", "recorded as provisioning", "'farcast install --name atlas'", "'farcast release atlas'"} {
				if !strings.Contains(message, words) {
					t.Errorf("the refusal does not say %q: %s", words, printable(message))
				}
			}
			if _, has := r.fp.createCtx.Deadline(); has {
				t.Error("the create's context carries a deadline")
			}
			if !errors.Is(context.Cause(r.fp.createCtx), errCreateWait) {
				t.Error("the create's context did not end with the bound's cause")
			}
			sameTree(t, "the wait's end", atCreate, treeOf(t, r.dir.Path()))
			meta, err := r.dir.LoadInstanceMetadata("atlas")
			if err != nil || meta.Status != config.InstanceProvisioning {
				t.Error("the record is not at provisioning")
			}
			pendingGone(t, r.dir, "atlas")
			quotesNoneOf(t, "the refusal", stdout+stderr, m3b14cValues(r.e))
		})
	}
	if confirmCreateWait != 30*time.Minute || waitWords(confirmCreateWait) != "30 minutes" {
		t.Error("--confirm's bound is not 30 minutes")
	}
}

// boundCreate makes --confirm's bound d for the rest of the test.
func boundCreate(t *testing.T, d time.Duration) {
	t.Helper()
	prev := confirmCreateWait
	confirmCreateWait = d
	t.Cleanup(func() { confirmCreateWait = prev })
}

// Every other end of a create is the same under --confirm as under --yes: a
// create the provider refused, and a run its caller stopped, whose end is
// not the bound's. And --yes itself waits as long as it takes.
func TestInstallConfirmLeavesACreatesOtherEnds(t *testing.T) {
	type end struct {
		err    string
		kind   string
		status string
	}
	ended := func(t *testing.T, confirm bool, set func(r *planRig, stop context.CancelFunc)) (end, *planRig) {
		t.Helper()
		r := newPlanRig(t)
		cmd := &installCommand{name: "atlas", coordinates: testProjectNumber, assumeYes: true}
		if confirm {
			_, digest := r.plan(t)
			cmd = withFlags(t, installOf(t), "--name", "atlas", "--confirm", digest)
		}
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		set(r, stop)
		env, _, _ := installEnvAt(r.dir, output.ModeJSON, nil)
		err := cmd.Run(ctx, env, nil)
		if err == nil {
			t.Fatal("the create did not fail")
		}
		meta, loadErr := r.dir.LoadInstanceMetadata("atlas")
		if loadErr != nil {
			stepFailed(t, "dir.LoadInstanceMetadata", loadErr)
		}
		return end{err.Error(), kindOf(classified(err)), meta.Status}, r
	}
	for name, set := range map[string]func(r *planRig, stop context.CancelFunc){
		"a refused create": func(r *planRig, _ context.CancelFunc) {
			r.fp.createErr = status.Error(codes.ResourceExhausted, "no quota")
		},
		"a run its caller stopped": func(r *planRig, stop context.CancelFunc) {
			r.fp.createWaits = func() { stop() }
		},
	} {
		t.Run(name, func(t *testing.T) {
			yes, _ := ended(t, false, set)
			confirm, _ := ended(t, true, set)
			if confirm != yes || yes.kind == kindCreateUnfinished {
				t.Errorf("--confirm ended %s, the record %s; --yes %s, the record %s", confirm.kind, confirm.status, yes.kind, yes.status)
			}
		})
	}
	t.Run("yes waits", func(t *testing.T) {
		boundCreate(t, time.Millisecond)
		got, r := ended(t, false, func(r *planRig, stop context.CancelFunc) {
			r.fp.createWaits = func() { time.AfterFunc(100*time.Millisecond, stop) }
		})
		if got.kind == kindCreateUnfinished || errors.Is(context.Cause(r.fp.createCtx), errCreateWait) {
			t.Error("--yes was bounded")
		}
	})
}

// A hand-off that stops because the record no longer parses says so in
// farcast's words: the library's quote the lines around the fault, which
// hold the project's number and the accounts.
func TestHandOffStoppedQuotesNoRecord(t *testing.T) {
	r := newPlanRig(t)
	r.stop(t, "moved")
	record := filepath.Join(r.dir.InstancePath("atlas"), "metadata.yaml")
	raw, err := os.ReadFile(record)
	if err != nil {
		t.Fatal("the record could not be read")
	}
	// The number's own line, broken: the library quotes it.
	broken := bytes.Replace(raw, []byte("project_number: "), []byte("project_number: ["), 1)
	if bytes.Equal(raw, broken) {
		t.Fatal("the record names no project number")
	}
	breaks := func() {
		if err := os.WriteFile(record, broken, 0o600); err != nil {
			t.Error("the record could not be broken")
		}
	}
	breaks()
	if _, err := r.dir.LoadInstanceMetadata("atlas"); err == nil || !strings.Contains(err.Error(), testProjectNumber) {
		t.Fatal("the library's error does not quote the number: this test shows nothing")
	}
	if err := os.WriteFile(record, raw, 0o600); err != nil {
		t.Fatal("the record could not be mended")
	}
	var out, errb bytes.Buffer
	in := &onRead{r: strings.NewReader(m3b14cLine(t, r.e.p, testProjectNumber) + "\n"), then: breaks}
	code := run(t.Context(), []string{"farcast", "--config", string(r.dir), "-o", "json", "install", "--name", "atlas", "--coordinates", "-", "--yes"}, in, &out, &errb)
	_, message := envelopeOf(t, out.String())
	if code != 1 || !strings.Contains(message, "hand-off to its record stopped") {
		t.Fatalf("the resume exited %d: %s", code, printable(message))
	}
	quotesNoneOf(t, "a hand-off that stopped", out.String()+errb.String(), m3b14cValues(r.e))
	r.writerIdle(t, "a hand-off that stopped")
}

// onRead is stdin that runs then before its first byte is read.
type onRead struct {
	r    io.Reader
	then func()
}

func (o *onRead) Read(b []byte) (int, error) {
	if o.then != nil {
		then := o.then
		o.then = nil
		then()
	}
	return o.r.Read(b)
}

// The region's warnings are the plan's notices, in the words a fresh install
// says them in, and the plan names a region its catalogue does not hold; a
// cluster found under the name is told of with what --confirm does with it.
// Nothing is said on stderr but by --confirm.
func TestInstallPlanTellsOfTheRegionAndTheCluster(t *testing.T) {
	regions, ok := planck.RegionsOf("gke")
	if !ok {
		t.Fatal("gke has no region catalogue")
	}
	for _, row := range []struct {
		name, region string
		finding      planck.ClusterState
		stop         string
		listed       bool
		action       string
		says         []string
	}{
		{"a region open to all", "europe-west4", planck.ClusterAbsent, "", true, "create_cluster", nil},
		{"a restricted region", "me-central2", planck.ClusterAbsent, "", true, "create_cluster", []string{"me-central2", "'farcast install --name atlas --abandon'"}},
		{"a region not in the catalogue", "europe-west99", planck.ClusterAbsent, "", false, "create_cluster", []string{"europe-west99", "'farcast install --name atlas --abandon'"}},
		{"a region not in the catalogue, a hand-off stopped", "europe-west99", planck.ClusterAbsent, "moved", false, "create_cluster", []string{"europe-west99"}},
		{"a cluster that runs", "europe-west4", planck.ClusterAdoptable, "", true, "adopt_cluster",
			[]string{`A cluster named "farcast-atlas" already runs in region europe-west4 as this install asks for one: this install takes it and makes none.`}},
		{"a cluster being made", "europe-west4", planck.ClusterStarting, "", true, "adopt_cluster", []string{"is still being created or changed: this install waits for it"}},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newPlanRig(t)
			planck.RegisterRegions(r.prov, regions)
			r.fp.finding = planck.ClusterFinding{State: row.finding}
			r.edit(t, func(p *config.Pending) { p.Region, p.CostLimit.Amount = row.region, 500; r.e.p = p })
			if row.stop != "" {
				r.stop(t, row.stop)
			}
			b, digest := r.plan(t)
			if got := b.Facts[2].(plan.CloudFact); got.Action != row.action {
				t.Errorf("the plan's cloud action is %s; want %s", got.Action, row.action)
			}
			if got := b.Facts[5].(plan.RegionFact); got != (plan.RegionFact{Type: "region", Region: row.region, InCatalogue: row.listed}) {
				t.Errorf("the plan's region is %+v", got)
			}
			notices := noticesOf(b)
			whole := slices.IndexFunc(notices, func(n string) bool { return strings.HasPrefix(n, `Instance "atlas"'s record names no image registry`) })
			if whole < 1 {
				t.Fatal("the plan has no notice of the registry after its first")
			}
			between := notices[1:whole]
			for _, words := range row.says {
				if !strings.Contains(strings.Join(between, "\n"), words) {
					t.Errorf("no notice says %q", words)
				}
			}
			var warned bytes.Buffer
			warnRegion(&warned, "atlas", r.prov, row.region)
			want := strings.Split(strings.Trim(warned.String(), "\n"), "\n")
			if warned.Len() == 0 {
				want = nil
			}
			if row.stop != "" && len(want) > 0 {
				want = want[:len(want)-1] // --abandon takes no stopped hand-off
			}
			if row.finding != planck.ClusterAbsent {
				between = between[1:]
			}
			if !slices.Equal(between, want) {
				t.Errorf("the plan has %d notices of the region; a fresh install says %d lines", len(between), len(want))
			}
			_, stderr, code := r.run(t, "--confirm", digest)
			if code != 0 {
				t.Fatalf("--confirm exited %d:\n%s", code, printable(stderr))
			}
			for _, text := range notices {
				want := 1
				if text == msgWholeKeyLoss {
					want = 2 // where the keyring is made, too
				}
				if strings.Count(stderr, text) != want {
					t.Errorf("--confirm did not say a notice %d times: %s", want, printable(text))
				}
			}
		})
	}
}

// A plan is made and confirmed with --name and no other way: with none, or
// with an empty one, it is a usage error that names the flag, at a terminal
// too, where nothing asks for it, and before anything is read.
func TestInstallPlanNeedsItsName(t *testing.T) {
	r := newPlanRig(t)
	for _, interactive := range []bool{false, true} {
		setInteractive(t, interactive)
		for _, name := range [][]string{nil, {"--name", ""}} {
			for _, abandon := range [][]string{nil, {"--abandon"}} {
				for answer, digest := range map[string][]string{"--plan": nil, "--confirm": {sampleDigest}} {
					args := slices.Concat(name, abandon, []string{answer}, digest)
					reads := observeConfigReads(t)
					env, out, errb := installEnvAt(r.dir, output.ModeHuman, strings.NewReader("atlas\n"))
					err := withFlags(t, &installCommand{}, args...).Run(t.Context(), env, nil)
					var ue *usageError
					if !errors.As(err, &ue) || err.Error() != fmt.Sprintf(msgPlanNeedsName, answer[2:]) {
						t.Errorf("install %q = %s; want a usage error for want of --name", args, printable(errString(err)))
					}
					if out.Len() != 0 || errb.Len() != 0 || len(reads()) != 0 {
						t.Errorf("install %q asked, printed or read something before it was refused", args)
					}
				}
			}
		}
	}
	if n := len(r.fed.Requests()); n != 0 {
		t.Errorf("%d requests were sent", n)
	}
}

// An entry that names no account for the reader, which farcast never writes,
// is refused as the resume refuses it, and planned as nothing.
func TestInstallPlanOfAnEntryWithNoReaderAccount(t *testing.T) {
	r := newPlanRig(t)
	r.edit(t, func(p *config.Pending) { p.Draw.ReaderAccount = "" })
	for _, args := range [][]string{{"--plan"}, {"--confirm", sampleDigest}} {
		stdout, stderr, code := r.run(t, args...)
		if _, message := envelopeOf(t, stdout); code != 1 || message != fmt.Sprintf(errPendingDraw, "atlas", "atlas") {
			t.Errorf("%s exited %d: %s; want errPendingDraw", args[0], code, printable(message))
		}
		quotesNoneOf(t, args[0], stdout+stderr, m3b14cValues(r.e))
	}
	if n := len(r.fed.Requests()); n != 0 {
		t.Errorf("%d requests were sent", n)
	}
	r.writerIdle(t, "a plan of refused IDs")
}

// An entry whose created_at is no time loads with a zero one: its plan binds
// none, never the year 1, and goes on. So does its abandon's.
func TestInstallPlanOfAnEntryWithNoTime(t *testing.T) {
	r := newPlanRig(t)
	path := filepath.Join(r.dir.PendingDir(), "atlas", "pending.yaml")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal("pending.yaml could not be read")
	}
	var kept []string
	for line := range strings.Lines(string(raw)) {
		if strings.HasPrefix(line, "created_at:") {
			line = "created_at: \"\"\n"
		}
		kept = append(kept, line)
	}
	if err := os.WriteFile(path, []byte(strings.Join(kept, "")), 0o600); err != nil {
		t.Fatal("pending.yaml could not be written")
	}
	if b, _ := plannedAbandon(t, r.dir); b.Target.CreatedAt != "" || b.Target.Region != r.e.p.Region {
		t.Errorf("the abandon's plan binds the time %q", b.Target.CreatedAt)
	}
	b, digest := r.plan(t)
	if b.Target.CreatedAt != "" || len(b.Blocked) != 0 {
		t.Errorf("the plan binds the time %q, with %d blocks; want none", b.Target.CreatedAt, len(b.Blocked))
	}
	if stdout, stderr, code := r.run(t, "--confirm", digest); code != 0 {
		t.Fatalf("--confirm exited %d:\n%s", code, printable(stdout+stderr))
	}
	r.installed(t)
}
