//go:build unix

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/datasphere"
	dsdeploy "github.com/sofmon/farcast/datasphere/deploy"
	"github.com/sofmon/farcast/farsight/cli/internal/cluster"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/keyholder"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	tcdeploy "github.com/sofmon/farcast/technocore/deploy"
	"github.com/sofmon/farcast/technocore/kernel"
	tkube "github.com/sofmon/farcast/technocore/kube"
)

// The second half of a run of the whole (installwholerun.go), from
// TechnoCore's image to the last wait: each way it stops there, what the stop
// says and leaves, and the plan and the run that go on from it. A stop leaves
// one of the stages below, whatever caused it, so a row names its cause and
// its stage.

// lateRig is a run rig that does what a test sets for a point of a run
// (does), once, on the run's own goroutine. A point is a line of --events
// that begins or ends a phase ("push technocore begin"), or a call that has
// just done its work ("applied technocore"). A point met a second time has
// "again" behind it.
type lateRig struct {
	*wholeRig
	// cancel ends the run's context, as ^C does. gone is closed by kill.
	cancel func()
	gone   chan struct{}

	points sync.Mutex
	does   map[string]func() error // what it returns is the call's answer
	met    []string
}

func newLateRig(t *testing.T) *lateRig {
	t.Helper()
	r := &lateRig{wholeRig: newRunRig(t), does: map[string]func() error{}}
	setFor(t, &routerRegistry, func() *Registry {
		reg := r.commands()
		c := reg.byName["install"].(*installCommand).wholeCommands()
		for _, d := range []*fatlineDeployer{&c.connect.fatlineDeployer, &c.kernel.deployer, &c.storage.deployer} {
			d.newCluster = func(ref clusterRef) (clusterApplier, error) {
				cl, err := openWriter(ref)
				if err != nil {
					return nil, err
				}
				return lateCluster{cl, r}, nil
			}
		}
		return reg
	})
	setFor(t, &openBucketGrantsDefault, func(ctx context.Context, env *Env, meta *config.InstanceMetadata, src roleSource) (bucketGrants, error) {
		g, err := openInstanceBucketGrants(ctx, env, meta, src)
		if err != nil {
			return nil, err
		}
		return lateGrants{g, r}, nil
	})
	return r
}

// meet is the run at a point. err is the answer of the call that ends there.
func (r *lateRig) meet(point string, err error) error {
	r.points.Lock()
	if slices.Contains(r.met, point) {
		point += " again"
	}
	r.met = append(r.met, point)
	do := r.does[point]
	delete(r.does, point)
	r.points.Unlock()
	if do == nil || err != nil {
		return err
	}
	return do()
}

// kill ends the run where it stands, as a signal ends a process: nothing of
// it runs after that, what it deferred included.
func (r *lateRig) kill() error {
	close(r.gone)
	select {}
}

// lateCluster is the writer in the cluster, whose applies and whose creates of
// the key pin and of TechnoCore's records are points.
type lateCluster struct {
	*cluster.Client
	r *lateRig
}

func (c lateCluster) Apply(ctx context.Context, stream []byte) error {
	what := "the account"
	for _, of := range []struct{ holds, name string }{
		{"kind: StatefulSet", "datasphered"}, {"name: fatline-egress", "fatline"}, {"name: technocore-ledger", "technocore"},
	} {
		if bytes.Contains(stream, []byte(of.holds)) {
			what = of.name
		}
	}
	return c.r.meet("applied "+what, c.Client.Apply(ctx, stream))
}

func (c lateCluster) CreateConfigMap(ctx context.Context, doc []byte) error {
	return c.r.meet("created the pin", c.Client.CreateConfigMap(ctx, doc))
}

func (c lateCluster) CreateMissingConfigMap(ctx context.Context, doc []byte) (bool, error) {
	var cm tkube.ConfigMap
	if err := json.Unmarshal(doc, &cm); err != nil {
		return false, err
	}
	made, err := c.Client.CreateMissingConfigMap(ctx, doc)
	return made, c.r.meet("created "+cm.Metadata.Name, err)
}

// lateGrants is the bucket's IAM policy, whose writes are points.
type lateGrants struct {
	bucketGrants
	r *lateRig
}

func (g lateGrants) Ensure(ctx context.Context, bucket string, roles []string, member, shared string) (bool, error) {
	changed, err := g.bucketGrants.Ensure(ctx, bucket, roles, member, shared)
	return changed, g.r.meet("granted the keyholder", err)
}

func (g lateGrants) EnsureMember(ctx context.Context, bucket string, roles []string, member string) (bool, error) {
	changed, err := g.bucketGrants.EnsureMember(ctx, bucket, roles, member)
	return changed, g.r.meet("granted the reader", err)
}

// lateLines is a run's stderr under --events, which ends with the run.
type lateLines struct {
	t    *testing.T
	r    *lateRig
	gone chan struct{}

	mu   sync.Mutex
	text strings.Builder
}

func (w *lateLines) Write(line []byte) (int, error) {
	select {
	case <-w.gone:
		return len(line), nil
	default:
	}
	w.mu.Lock()
	w.text.WriteString(string(line))
	w.mu.Unlock()
	for _, l := range eventLines(w.t, string(line)) {
		if l.State == "begin" || l.State == "end" {
			_ = w.r.meet(told([]eventLine{l})[0], nil)
		}
	}
	return len(line), nil
}

func (w *lateLines) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.text.String()
}

// lateRun is what one run said, and how it ended.
type lateRun struct {
	stdout string
	lines  []eventLine
	met    []string // its points
	code   int
	killed bool
}

// goes confirms theRest with digest, under --events.
func (r *lateRig) goes(t *testing.T, digest string) lateRun {
	t.Helper()
	forgetRoleCredentials()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r.cancel, r.gone, r.met = cancel, make(chan struct{}), nil
	defer ownGoLogger()()
	gone, restore := ownRunLock()
	defer restore()
	var out bytes.Buffer
	stderr, ended := &lateLines{t: t, r: r, gone: r.gone}, make(chan int, 1)
	go func() {
		line := append([]string{"farcast", "--config", string(r.dir), "-o", "json"}, theRest...)
		ended <- run(ctx, append(line, "--confirm", digest, "--events"), strings.NewReader(""), &out, stderr)
	}()
	var did lateRun
	select {
	case did.code = <-ended:
		did.stdout = out.String()
	case <-r.gone:
		gone()
		did.killed = true
	}
	r.points.Lock()
	defer r.points.Unlock()
	did.lines, did.met = eventLines(t, stderr.String()), slices.Clone(r.met)
	return did
}

// open is the phases of a run that began and did not end.
func (l lateRun) open() []string {
	open := []string{}
	for _, said := range told(l.lines) {
		if phase, ok := strings.CutSuffix(said, " begin"); ok {
			open = append(open, phase)
		} else if phase, ok := strings.CutSuffix(said, " end"); ok && len(open) > 0 && open[len(open)-1] == phase {
			open = open[:len(open)-1]
		}
	}
	return open
}

// lateStage is what a stop leaves.
type lateStage struct {
	holds   string   // the record, this machine and the pin (stage)
	missing []string // what 'farcast instances' says is missing
	up      string   // what the stop says is up and bills
	next    string   // what the next plan is of (lateSays)
}

const (
	lateUpReader = "The cluster, the load balancer and FatLine are up and bill"
	lateUpKernel = "The cluster, the load balancer, FatLine and TechnoCore are up and bill"
	lateUpAll    = "The cluster, the load balancer, FatLine, TechnoCore and DataSphere's keyholder are up and bill"
	// What a plan says of DataSphere while nothing of it is there.
	lateNewStorage = "push datasphered, create_bucket, mint keyring, grant the keyholder, create the pin, grant the reader"
)

var (
	lateNoKernel     = lateStage{"", []string{floorTechnoCore, floorKeyholder}, lateUpReader, "push technocore, " + lateNewStorage}
	lateKernelPushed = lateStage{"", []string{floorTechnoCore, floorKeyholder}, lateUpReader, "reuse technocore, " + lateNewStorage}
	lateKernelTried  = lateStage{"kernel tried", []string{floorTechnoCore, floorKeyholder}, lateUpReader, "reuse technocore, " + lateNewStorage}
	lateKernel       = lateStage{"kernel", []string{floorKeyholder}, lateUpKernel, lateNewStorage}
	lateBucketNamed  = lateStage{"kernel, keyring, bucket named", []string{floorKeyholder}, lateUpKernel,
		"push datasphered, create_bucket, grant the keyholder, create the pin, grant the reader"}
	lateBucket = lateStage{"kernel, keyring, bucket", []string{partReader, floorKeyholder}, lateUpKernel,
		"push datasphered, grant the keyholder, create the pin, grant the reader"}
	latePushed = lateStage{"kernel, keyring, bucket", []string{partReader, floorKeyholder}, lateUpKernel,
		"reuse datasphered, grant the keyholder, create the pin, grant the reader"}
	latePinned = lateStage{"kernel, keyring, bucket, pin", []string{partReader, floorKeyholder}, lateUpKernel,
		"reuse datasphered, grant the keyholder, keep the pin, grant the reader"}
	lateHolderTried = lateStage{"kernel, keyring, bucket, pin, keyholder tried", []string{partReader, floorKeyholder}, lateUpKernel,
		"reuse datasphered, restart datasphered, grant the keyholder, keep the pin, grant the reader"}
	lateHolder = lateStage{"kernel, keyring, bucket, pin, keyholder", []string{partReader}, lateUpAll, "grant the reader"}
	lateWhole  = lateStage{"kernel, keyring, bucket, pin, keyholder, read", []string{}, "", ""}
)

// latePinPath is the key pin's path in the cluster, and latePin a pin with
// this value.
var latePinPath = objectPath("ConfigMap", tcdeploy.DefaultNamespace, dsdeploy.PinConfigMapName(""))

func latePin(value string) json.RawMessage {
	return json.RawMessage(fmt.Sprintf(`{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":%q,"namespace":%q,"resourceVersion":"1"},"data":{%q:%q}}`,
		dsdeploy.PinConfigMapName(""), tcdeploy.DefaultNamespace, dsdeploy.PinKey, value))
}

// stage is what the record, this machine and the cluster hold of the parts
// that begin with TechnoCore.
func (r *lateRig) stage(t *testing.T) string {
	t.Helper()
	meta, err := r.dir.LoadInstanceMetadata("atlas")
	if err != nil {
		t.Fatal("the record could not be loaded")
	}
	keyring, err := r.dir.InstanceKeyringExists("atlas")
	if err != nil {
		t.Fatal(err)
	}
	var holds []string
	tried := func(what string, there, done bool, half string) {
		switch {
		case there && done:
			holds = append(holds, what)
		case there:
			holds = append(holds, what+half)
		}
	}
	tried("kernel", meta.Kernel != nil, meta.Kernel != nil && meta.Kernel.Applied, " tried")
	tried("keyring", keyring, true, "")
	tried("bucket", meta.Storage != nil, meta.Storage != nil && !meta.Storage.CreatedAt.IsZero(), " named")
	tried("pin", r.holds(latePinPath), true, "")
	tried("keyholder", meta.Keyholder != nil, meta.Keyholder != nil && meta.Keyholder.Applied, " tried")
	tried("read", meta.Reader.Bucket != "", true, "")
	return strings.Join(holds, ", ")
}

// lateSays is what a plan is of, in a few words. The rest of its facts stand
// or fall with these.
func lateSays(b plan.Bound) string {
	const images, bucket, restart, grant, pin, read = 0, 1, 2, 3, 4, 5
	var said [read + 1][]string
	say := func(at int, format string, args ...any) { said[at] = append(said[at], fmt.Sprintf(format, args...)) }
	for _, f := range b.Facts {
		switch f := f.(type) {
		case plan.ImageFact:
			say(images, "%s %s", f.Action, f.Component)
		case plan.CloudFact:
			switch f.Action {
			case plan.CloudCreateBucket:
				say(bucket, "%s", f.Action)
			case plan.CloudSetReaderRepositoryGrant, plan.CloudSetReaderBucketGrant:
				say(read, "grant the reader")
			}
		case plan.MintFact:
			if f.What == plan.MintKeyring {
				say(bucket, "mint keyring")
			}
		case plan.RestartFact:
			say(restart, "restart %s", f.Component)
		case plan.GrantFact:
			if f.Apply {
				say(grant, "grant the keyholder")
			}
		case plan.PinFact:
			method := "keep"
			for _, w := range factsOf[plan.WriteFact](b) {
				if w.Name == dsdeploy.PinConfigMapName("") {
					method = w.Method
				}
			}
			say(pin, "%s the pin", method)
		}
	}
	return strings.Join(slices.Concat(said[:]...), ", ")
}

// ofTheRest checks that b is of what is missing after a stop at stage, and of
// nothing else: its costs, what it writes in the cluster, and what lateSays
// says of it.
func (r *lateRig) ofTheRest(t *testing.T, b plan.Bound, stage lateStage) {
	t.Helper()
	if len(b.Blocked) != 0 {
		t.Fatalf("the next plan is blocked: %s", printable(b.Blocked[0].Message))
	}
	if got := lateSays(b); got != stage.next {
		t.Errorf("the next plan is of %q\nwant %q", got, stage.next)
	}
	meta, err := r.dir.LoadInstanceMetadata("atlas")
	if err != nil {
		t.Fatal("the record could not be loaded")
	}
	var lines []string
	sum := 0.0
	for _, part := range stage.missing {
		if part != partReader { // which bills nothing
			lines, sum = append(lines, part), sum+itemOf(meta, part)
		}
	}
	slices.Sort(lines)
	costs := factsOf[plan.CostFact](b)
	if len(costs) != 1 {
		t.Fatalf("the next plan holds %d cost facts", len(costs))
	}
	var named []string
	for _, l := range costs[0].Standing {
		named = append(named, l.Name)
	}
	slices.Sort(named)
	costAddsUp(t, "the next plan", costs[0])
	if !slices.Equal(named, lines) || costs[0].StandingMonthCents != cents(sum) {
		t.Errorf("the next plan costs %q, %d cents a month; want %q, %d", named, costs[0].StandingMonthCents, lines, cents(sum))
	}
	for _, w := range factsOf[plan.WriteFact](b) {
		if w.Kind == "Namespace" {
			continue
		}
		part := ""
		for _, o := range wholeObjects {
			if o.kind == w.Kind && o.name == w.Name {
				part = o.part
			}
		}
		switch {
		case part == "datasphered":
			part = floorKeyholder
		case w.Kind == "RoleBinding" && w.Name == readerRole:
			part = floorTechnoCore // which binds the reader where it meters
		}
		if part == partReader || !slices.Contains(stage.missing, part) {
			t.Errorf("the next plan writes %s %s, of a part that is there", w.Kind, w.Name)
		}
	}
}

// goesOn checks what a run that ended at stage left, and then that the next
// plan and its confirm make the FarCast whole, with one of everything over
// both runs.
func (r *lateRig) goesOn(t *testing.T, stage lateStage) {
	t.Helper()
	if got := r.stage(t); got != stage.holds {
		t.Errorf("the stop leaves %q\nwant %q", got, stage.holds)
	}
	if got := r.partsMissingNow(t); !slices.Equal(got, stage.missing) {
		t.Errorf("'instances' says %q is missing; want %q", got, stage.missing)
	}
	// The record is never ahead of what is there, nor behind it but for the
	// part that was being made.
	lacks := []string{}
	if stage.next != "" {
		lacks = append(lacks, "bucket read")
	}
	if slices.Contains(stage.missing, floorKeyholder) {
		lacks = append(lacks, "datasphered")
	}
	if strings.Contains(stage.next, plan.CloudCreateBucket) {
		lacks = append(lacks, "storage")
	}
	if slices.Contains(stage.missing, floorTechnoCore) {
		lacks = append(lacks, "technocore")
	}
	if got := parts(r.lacks(t)); !slices.Equal(got, lacks) {
		t.Errorf("the rig lacks %q; want %q", got, lacks)
	}
	if t.Failed() {
		return
	}

	if len(stage.missing) != 0 {
		b, digest := r.plan(t, theRest...)
		r.ofTheRest(t, b, stage)
		second := r.goes(t, digest)
		got := wholeResult(t, second.stdout, "", second.code)
		keyholder := "keyholder sealed"
		if slices.Contains(stage.missing, floorKeyholder) {
			keyholder = "keyholder up"
		}
		if want := []string{"cluster up", "carrier up", "fatline up", "reader up", "technocore up", keyholder}; !slices.Equal(states(got), want) || len(got.Missing) != 0 {
			t.Errorf("the second run's result says %q, missing %q", states(got), got.Missing)
		}
		pins := btoi(strings.Contains(stage.holds, "pin"))
		for _, met := range second.met {
			phase, part, _ := strings.Cut(strings.TrimSuffix(met, " begin"), " ")
			switch {
			case met == "created the pin":
				pins++
			case phase == phaseClusterCreate, part == partFatLine, part == partShrike,
				part == partTechnoCore && !slices.Contains(stage.missing, floorTechnoCore),
				part == partDatasphered && phase != phaseStorageWait && !slices.Contains(stage.missing, floorKeyholder):
				t.Errorf("the second run made again what was there: %s", met)
			}
		}
		if pins != 1 {
			t.Errorf("the pin was created %d times over both runs", pins)
		}
	}
	r.taken(t)
	wholeFarCast(t, r.wholeRig) // which wants one cluster, registry, bucket, CA and keyring over both runs
}

// locks makes every write of the record fail from here on, until the
// test opens the instance's directory again.
func (r *lateRig) locks() error { return os.Chmod(r.dir.InstancePath("atlas"), 0o500) }

var lateCommands = regexp.MustCompile(`'farcast [^']*'`)

// Wherever a run stops from TechnoCore's image on, it says in one envelope
// which part stopped and why, what is up and bills, and one way on; its last
// event is the begin of the phase that failed; the record names what was
// begun; and the next plan is of the rest, which makes the FarCast whole. A
// bucket that was not made is a row of TestInstallGoesOnAfterAStop.
func TestLateStopsGoOn(t *testing.T) {
	m3b13bNotRoot(t)
	path := func(kind, name string) string { return objectPath(kind, tcdeploy.DefaultNamespace, name) }
	forbidden := func(method, path string) func(*lateRig) {
		return func(r *lateRig) { r.server.Fail(method, path, 403, kube.Status{}) }
	}
	refused := func(call string, err error) func(*lateRig) {
		return func(r *lateRig) { r.refuse[call] = err }
	}
	at := func(point string, do func(*lateRig) error) func(*lateRig) {
		return func(r *lateRig) { r.does[point] = func() error { return do(r) } }
	}
	locks := func(point string) func(*lateRig) { return at(point, (*lateRig).locks) }
	put := func(obj json.RawMessage) func(*lateRig) error {
		return func(r *lateRig) error { r.server.Put(obj); return nil }
	}
	const writers, owners = "writer service account", "'farcast storage deploy atlas --plan'"
	pins := strings.TrimSuffix(path("ConfigMap", ""), "/")
	forbidsPOST := func(r *lateRig) error { r.server.Fail("POST", pins, 403, kube.Status{}); return nil }
	other := latePin(`{"version":1,"require":[],"retired":["0123456789abcdef"]}`)

	for _, row := range []struct {
		name  string
		stop  func(*lateRig)
		where string
		kind  string
		open  string // the phase that failed, "" for a stop between two
		left  lateStage
		says  string                     // the cause's own words
		first string                     // a command named before the way on
		then  func(*testing.T, *lateRig) // between the stop and the next plan
	}{
		{name: "TechnoCore's image", stop: refused("push technocore", errEventCause),
			where: atTechnoCore, kind: kindInternal, open: "push technocore", left: lateNoKernel, says: errEventCause.Error()},
		{name: "the record, before TechnoCore's apply", stop: locks("push technocore end"),
			where: atTechnoCore, kind: kindInternal, left: lateKernelPushed, says: "record the kernel before deploying it"},
		{name: "TechnoCore's empty records", stop: forbidden("POST", pins),
			where: atTechnoCore, kind: kindForbidden, open: "deploy technocore", left: lateKernelTried, says: writers},
		{name: "one of the two records", stop: at("created farcast-routes", forbidsPOST),
			where: atTechnoCore, kind: kindForbidden, open: "deploy technocore", left: lateKernelTried, says: "create the empty record farcast-system/technocore-confirmed"},
		{name: "TechnoCore's apply", stop: forbidden("PATCH", path("Deployment", "technocore")),
			where: atTechnoCore, kind: kindForbidden, open: "deploy technocore", left: lateKernelTried, says: writers},
		{name: "the record, after TechnoCore's apply", stop: locks("applied technocore"),
			where: atTechnoCore, kind: kindInternal, open: "deploy technocore", left: lateKernelTried, says: "the kernel was applied but recording it failed"},
		{name: "farcast-system, made again", stop: at("rollout.wait technocore end", put(anotherNamespace)),
			where: atDataSphere, kind: kindPlanChanged, left: lateKernel, says: "is not the one this run began in"},
		{name: "^C between TechnoCore and DataSphere", stop: at("rollout.wait technocore end", func(r *lateRig) error { r.cancel(); return nil }),
			where: atDataSphere, kind: kindInternal, left: lateKernel, says: context.Canceled.Error()},
		{name: "another pin, before the bucket", stop: at("rollout.wait technocore end", put(other)),
			where: atDataSphere, kind: kindPlanChanged, open: "mint datasphered", says: "the instance's key pin changed since the plan was made",
			left: lateStage{"kernel, pin", []string{floorKeyholder}, lateUpKernel, strings.Replace(lateNewStorage, "create the pin", "keep the pin", 1)}},
		{name: "the keyring's write", stop: locks("mint datasphered begin"),
			where: atDataSphere, kind: kindInternal, open: "mint datasphered", left: lateKernel, says: "create the storage keyring"},
		{name: "the bucket's create, which made it all the same", stop: refused("EnsureBucket", errEventCause),
			where: atDataSphere, kind: kindInternal, open: "mint datasphered", left: lateBucketNamed, says: errEventCause.Error(),
			then: func(t *testing.T, r *lateRig) {
				meta, err := r.dir.LoadInstanceMetadata("atlas")
				if err != nil {
					t.Fatal("the record could not be loaded")
				}
				r.lock.Lock()
				defer r.lock.Unlock()
				r.buckets[meta.Storage.Bucket] = map[string][]string{}
			}},
		{name: "the keyholder's account", stop: forbidden("PATCH", path("ServiceAccount", "datasphered")),
			where: atDataSphere, kind: kindForbidden, open: "grant datasphered", left: lateBucket, says: writers},
		{name: "the bucket's policy, forbidden", stop: refused("EnsureGrant", fmt.Errorf("test: %w", datasphere.ErrPermissionDenied)),
			where: atDataSphere, kind: kindForbidden, open: "grant datasphered", left: lateBucket, says: "may not change gs://", first: owners, then: ownerGrants},
		{name: "the bucket's policy, whose answer was lost", stop: at("granted the keyholder", func(*lateRig) error { return fmt.Errorf("test: %w", datasphere.ErrPolicyUnconfirmed) }),
			where: atDataSphere, kind: kindInternal, open: "grant datasphered", left: lateBucket, says: "took effect is not known", first: owners},
		{name: "the bucket's policy, changed meanwhile", stop: refused("EnsureGrant", fmt.Errorf("test: %w", datasphere.ErrPolicyChanged)),
			where: atDataSphere, kind: kindPlanChanged, open: "grant datasphered", left: lateBucket, says: "changed while the grant was written"},
		{name: "DataSphere's image", stop: refused("push datasphered", errEventCause),
			where: atDataSphere, kind: kindInternal, open: "push datasphered", left: lateBucket, says: errEventCause.Error()},
		{name: "the pin", stop: at("push datasphered end", forbidsPOST),
			where: atDataSphere, kind: kindForbidden, open: "deploy datasphered", left: latePushed, says: "the key pin could not be written"},
		{name: "another pin, before this one", stop: at("push datasphered end", put(other)),
			where: atDataSphere, kind: kindPlanChanged, open: "deploy datasphered", left: latePinned, says: "the instance's key pin changed since the plan was made"},
		{name: "the record, before the keyholder's apply", stop: locks("created the pin"),
			where: atDataSphere, kind: kindInternal, open: "deploy datasphered", left: latePinned, says: "record the keyholder before deploying it"},
		{name: "the keyholder's apply", stop: forbidden("PATCH", path("StatefulSet", "datasphered")),
			where: atDataSphere, kind: kindForbidden, open: "deploy datasphered", left: lateHolderTried, says: writers},
		{name: "the record, after the keyholder's apply", stop: locks("applied datasphered"),
			where: atDataSphere, kind: kindInternal, open: "deploy datasphered", left: lateHolderTried, says: "the keyholder was applied but recording it failed"},
		{name: "the reader's grant on the bucket", stop: refused("EnsureMemberGrant", errEventCause),
			where: atReadersRead, kind: kindInternal, open: "grant reader", left: lateHolder, says: errEventCause.Error()},
		{name: "the reader's grant, which never spreads", stop: at("granted the reader", (*lateRig).ungrant),
			where: atReadersRead, kind: kindInternal, open: "probe.wait reader", left: lateHolder, says: "still cannot read it after " + readerPropagation.String()},
		{name: "the record of the reader's grant", stop: locks("granted the reader"),
			where: atReadersRead, kind: kindInternal, left: lateHolder, says: "record what instance \"atlas\"'s reader reads at Google"},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newLateRig(t)
			_, digest := r.plan(t, theRest...)
			row.stop(r)
			first := r.goes(t, digest)
			clear(r.refuse)
			if err := os.Chmod(r.dir.InstancePath("atlas"), 0o700); err != nil {
				t.Fatal(err)
			}
			if len(r.does) != 0 {
				t.Fatalf("the run never met %q", slices.Collect(maps.Keys(r.does)))
			}

			kind, message := envelopeOf(t, first.stdout)
			if first.code != 1 || kind != row.kind {
				t.Errorf("exited %d with %s; want 1 with %s", first.code, kind, row.kind)
			}
			head, wayOn, split := strings.Cut(message, ". "+row.left.up+". ")
			cause, begins := strings.CutPrefix(head, `instance "atlas"'s install stopped at `+row.where+": ")
			if !split || !begins || !strings.Contains(cause, row.says) {
				t.Errorf("the stop does not say that %q stopped, for %q, and that %q:\n%s", row.where, row.says, row.left.up, message)
			}
			if strings.Contains(cause, "'farcast ") || strings.Contains(cause, "--plan") {
				t.Errorf("the cause names a way on of its own: %s", cause)
			}
			commands := []string{"'farcast install --name atlas'", "'farcast release atlas'"}
			if row.first != "" {
				commands = slices.Insert(commands, 0, row.first)
			}
			if got := lateCommands.FindAllString(wayOn, -1); !slices.Equal(got, commands) {
				t.Errorf("the stop names %q; want %q", got, commands)
			}
			quotesNoneOf(t, "the stop", message, m3b14cValues(r.e))
			open := []string{}
			if row.open != "" {
				open = append(open, row.open)
			}
			if got := first.open(); !slices.Equal(got, open) {
				t.Errorf("the phases with no end are %q; want %q", got, open)
			}

			if row.then != nil {
				row.then(t, r)
			}
			r.goesOn(t, row.left)
		})
	}
}

// TechnoCore's two records are made before its part is applied and recorded. A
// run that stops in between leaves them, and what somebody writes into them
// before the next run is there after it.
func TestAStoppedInstallKeepsItsRecords(t *testing.T) {
	inUse := map[string]map[string]string{
		routes.ConfigMapName:            {routes.Key: recordOf(t)},
		kernel.DefaultConfirmationsName: confirmedDocument(t, entry(1, 2, 5, 0, planNow)),
	}
	empty := emptyRecords(t)
	for point, written := range map[string][]string{
		"created " + routes.ConfigMapName:            {routes.ConfigMapName},
		"created " + kernel.DefaultConfirmationsName: {routes.ConfigMapName, kernel.DefaultConfirmationsName},
	} {
		t.Run(point, func(t *testing.T) {
			r := newLateRig(t)
			_, digest := r.plan(t, theRest...)
			r.does[point] = func() error { return errEventCause }
			first := r.goes(t, digest)
			if kind, message := envelopeOf(t, first.stdout); first.code != 1 || kind != kindInternal || !strings.Contains(message, errEventCause.Error()) {
				t.Fatalf("the run exited %d with %s: %s", first.code, kind, message)
			}
			for _, name := range written {
				r.server.Put(map[string]any{"apiVersion": "v1", "kind": "ConfigMap",
					"metadata": map[string]any{"name": name, "namespace": tcdeploy.DefaultNamespace}, "data": inUse[name]})
			}
			r.goesOn(t, lateKernelTried)
			for name := range inUse {
				want := empty[name]
				if slices.Contains(written, name) {
					want = inUse[name]
				}
				if cm, err := r.peek.GetConfigMap(t.Context(), tcdeploy.DefaultNamespace, name); err != nil || !maps.Equal(cm.Data, want) {
					t.Errorf("after the second run %s holds %v, %v; want %v", name, cm, err, want)
				}
			}
		})
	}
}

// ownerGrants is a project Owner who does what the stop says: runs the
// command it names, and makes the grant that this prints.
func ownerGrants(t *testing.T, r *lateRig) {
	t.Helper()
	stdout, stderr, code := routerInstall(t, r.dir, nil, "storage", "deploy", "atlas", "--plan")
	if code != 0 || strings.Count(stdout, "gcloud storage buckets add-iam-policy-binding") != len(bucketRoles) {
		t.Fatalf("it exited %d and prints no grant:\n%s", code, printable(stdout+stderr))
	}
	meta, err := r.dir.LoadInstanceMetadata("atlas")
	if err != nil {
		t.Fatal("the record could not be loaded")
	}
	account, err := r.peek.GetObject(t.Context(), kindNamed("ServiceAccount"), tcdeploy.DefaultNamespace, dsdeploy.DefaultName)
	if err != nil {
		t.Fatal(err)
	}
	number, err := strconv.ParseInt(meta.Identity.ProjectNumber, 10, 64)
	if err != nil {
		t.Fatal("the record holds no project number")
	}
	r.lock.Lock()
	defer r.lock.Unlock()
	for _, role := range bucketRoles {
		r.buckets[meta.Storage.Bucket][role] = []string{uidMember(number, meta.Project, account.Metadata.UID)}
	}
}

// ungrant takes the reader's roles off the bucket again: a grant that Google
// took, and that never comes to hold.
func (r *lateRig) ungrant() error {
	r.lock.Lock()
	defer r.lock.Unlock()
	for _, policy := range r.buckets {
		for role, members := range policy {
			policy[role] = slices.DeleteFunc(slices.Clone(members), func(m string) bool { return m == r.readerIs() })
		}
	}
	return nil
}

// A run may be killed anywhere from TechnoCore's part on, between two parts
// or between a call and what it saves of it: the next plan is of the rest,
// and makes the FarCast whole. Every point such a run meets has its row.
func TestLateKillsGoOn(t *testing.T) {
	rows := []struct {
		point string
		left  lateStage
	}{
		{"registry technocore begin", lateNoKernel},
		{"registry technocore end", lateNoKernel},
		{"push technocore begin", lateNoKernel},
		{"push technocore end", lateKernelPushed},
		{"deploy technocore begin", lateKernelTried},
		{"created farcast-routes", lateKernelTried},
		{"created technocore-confirmed", lateKernelTried},
		{"applied technocore", lateKernelTried},
		{"deploy technocore end", lateKernel},
		{"rollout.wait technocore begin", lateKernel},
		{"rollout.wait technocore end", lateKernel},
		{"mint datasphered begin", lateKernel},
		{"mint datasphered end", lateBucket},
		{"grant datasphered begin", lateBucket},
		{"applied the account", lateBucket},
		{"granted the keyholder", lateBucket},
		{"grant datasphered end", lateBucket},
		{"registry datasphered begin", lateBucket},
		{"registry datasphered end", lateBucket},
		{"push datasphered begin", lateBucket},
		{"push datasphered end", latePushed},
		{"deploy datasphered begin", latePushed},
		{"created the pin", latePinned},
		{"applied datasphered", lateHolderTried},
		{"deploy datasphered end", lateHolder},
		{"grant reader begin again", lateHolder},
		{"granted the reader", lateHolder},
		{"grant reader end again", lateHolder},
		{"probe.wait reader begin again", lateHolder},
		{"probe.wait reader end again", lateHolder},
		{"storage.wait datasphered begin", lateWhole},
		{"storage.wait datasphered end", lateWhole},
		{"storage.unseal datasphered begin", lateWhole},
		{"storage.unseal datasphered end", lateWhole},
	}
	for i, row := range rows {
		t.Run(row.point, func(t *testing.T) {
			r := newLateRig(t)
			_, digest := r.plan(t, theRest...)
			r.does[row.point] = r.kill
			first := r.goes(t, digest)
			if !first.killed {
				t.Fatalf("the run never met it: %q", first.met)
			}
			var want []string
			for _, met := range rows[:i+1] {
				want = append(want, met.point)
			}
			if from := slices.Index(first.met, rows[0].point); from < 0 || !slices.Equal(first.met[from:], want) {
				t.Errorf("the run met %q", first.met)
			}
			r.goesOn(t, row.left)
		})
	}
}

// What is made and is late stops nothing: a warning for each part that is
// late, a result that says it is starting, and nothing left to plan.
func TestLatePodsStopNothing(t *testing.T) {
	kernel := objectPath("Deployment", tcdeploy.DefaultNamespace, tcdeploy.DefaultName)
	for _, row := range []struct {
		name     string
		replicas bool // DataSphere's are late too
		states   []string
		warns    []string
	}{
		{"TechnoCore's Pod", false, []string{"technocore starting", "keyholder up"}, []string{partTechnoCore}},
		{"TechnoCore's Pod and DataSphere's replicas", true, []string{"technocore starting", "keyholder starting"}, []string{partTechnoCore, partDatasphered}},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newLateRig(t)
			setFor(t, &fatlineRolloutTimeout, 5*time.Millisecond)
			if row.replicas {
				r.answers(t, "").state = func(context.Context, int, int) (keyholder.State, error) { return keyholder.State{}, errNoReplica }
			}
			_, digest := r.plan(t, theRest...)
			r.does["applied technocore"] = func() error {
				r.server.Script(kernel, json.RawMessage(`{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"technocore","namespace":"farcast-system","generation":1},"spec":{"replicas":1},"status":{"observedGeneration":1}}`))
				return nil
			}
			did := r.goes(t, digest)
			r.server.Script(kernel)
			got := wholeResult(t, did.stdout, "", did.code)
			if !slices.Equal(states(got)[4:], row.states) || len(got.Missing) != 0 {
				t.Errorf("the result says %q, missing %q", states(got), got.Missing)
			}
			var warns []string
			for _, l := range did.lines {
				if l.Kind == "warning" && l.Code == warnRolloutUnfinished {
					warns = append(warns, l.Part)
				}
			}
			if !slices.Equal(warns, row.warns) {
				t.Errorf("the run warns of %q; want %q", warns, row.warns)
			}
			r.goesOn(t, lateWhole)
		})
	}
}

// ^C while the replicas are waited for or opened stops a run that has nothing
// left to make, and so does a certificate that a replica refuses: it says so,
// names what opens the storage first, and no plan, which would be refused.
func TestLateWaitCutShort(t *testing.T) {
	refused := &net.OpError{Op: "remote error", Err: errors.New("tls: unknown certificate authority")}
	for _, row := range []struct {
		name, at, phase string
		answers         string // the replicas' phase, "" for a wait that is cut
		cut             func(r *lateRig) error
	}{
		{"^C in the wait", atStorageWait, "storage.wait datasphered", "", func(r *lateRig) error { r.cancel(); return errNoReplica }},
		{"^C in the opening", atStorageOpen, "storage.unseal datasphered", "restart-sealed", func(r *lateRig) error { r.cancel(); return context.Canceled }},
		{"a refused certificate in the opening", atStorageOpen, "storage.unseal datasphered", "restart-sealed", func(*lateRig) error { return refused }},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newLateRig(t)
			f := r.answers(t, row.answers)
			if row.answers == "" {
				f.state = func(context.Context, int, int) (keyholder.State, error) { return keyholder.State{}, row.cut(r) }
			} else {
				f.vaults.asked = func(_ context.Context, n, _ int) error {
					if n == 1 {
						return nil // the wait
					}
					return row.cut(r)
				}
			}
			_, digest := r.plan(t, theRest...)
			did := r.goes(t, digest)
			_, message := envelopeOf(t, did.stdout)
			if did.code != 1 || !strings.Contains(message, " stopped at "+row.at+": ") || !strings.Contains(message, "Every part is made and recorded, and bills") {
				t.Errorf("exited %d: %s", did.code, message)
			}
			if got := lateCommands.FindAllString(message, -1); !slices.Equal(got, []string{"'farcast storage unseal atlas'", "'farcast release atlas'"}) {
				t.Errorf("the stop names %q", got)
			}
			if got := did.open(); !slices.Equal(got, []string{row.phase}) {
				t.Errorf("the phases with no end are %q", got)
			}
			r.goesOn(t, lateWhole)
		})
	}
}

// A pin of keys this machine has not is no stop that a run can go on from:
// the next plan is blocked, and says how to bring the keys here.
func TestLatePinOfOtherKeys(t *testing.T) {
	r := newLateRig(t)
	_, digest := r.plan(t, theRest...)
	r.does["push datasphered end"] = func() error {
		r.server.Put(latePin(`{"version":1,"require":["0123456789abcdef"],"retired":[]}`))
		return nil
	}
	did := r.goes(t, digest)
	if kind, message := envelopeOf(t, did.stdout); did.code != 1 || kind != kindPlanChanged || !strings.Contains(message, "nothing was written over it") {
		t.Errorf("exited %d, %s: %s", did.code, kind, message)
	}
	if got := r.stage(t); got != latePinned.holds {
		t.Errorf("the stop leaves %q", got)
	}
	b, _ := r.plan(t, theRest...)
	if len(b.Blocked) != 1 || !strings.Contains(b.Blocked[0].Message, "it lacks 1 key the instance's key pin requires") || !strings.Contains(b.Blocked[0].Message, "'farcast storage key import'") {
		t.Errorf("the next plan is blocked by %+v", b.Blocked)
	}
}

// The one digest binds every part: whichever part's facts moved between the
// plan and its confirm, the confirm is refused with nothing written and the
// writer's keys closed. What moved is then put back, and the plan is the
// first one again.
func TestLateDigestBindsEveryPart(t *testing.T) {
	r := newLateRig(t)
	for _, step := range wholeSteps[:3] { // the reader reads the cluster, so the plan binds what is there
		r.planAndConfirm(t, step.line...)
	}
	_, digest := r.plan(t, theRest...)
	record := func(edit func(m *config.InstanceMetadata)) func() { return func() { r.saveRecord(t, edit) } }
	carries := func(component, manifest string) func() {
		return func() {
			art := r.carried.arts[component]
			art.Manifest = manifest
			r.carried.arts[component] = art
		}
	}
	uid, err := r.peek.NamespaceUID(t.Context(), tcdeploy.DefaultNamespace)
	if err != nil || uid == "" {
		t.Fatal("farcast-system has no uid", err)
	}
	carried := func(component string) string { return r.carried.arts[component].Manifest }
	for _, row := range []struct {
		name        string
		moves, back func()
	}{
		{"the cost limit", record(func(m *config.InstanceMetadata) { m.CostLimit.Amount++ }), record(func(m *config.InstanceMetadata) { m.CostLimit.Amount-- })},
		{"TechnoCore's image", carries("technocore", sha("9")), carries("technocore", carried("technocore"))},
		{"DataSphere's image", carries("datasphered", sha("9")), carries("datasphered", carried("datasphered"))},
		{"farcast-system's uid", func() { r.server.Put(anotherNamespace) }, func() {
			r.server.Put(json.RawMessage(fmt.Sprintf(`{"apiVersion":"v1","kind":"Namespace","metadata":{"name":%q,"uid":%q}}`, tcdeploy.DefaultNamespace, uid)))
		}},
		{"the key pin", func() { r.server.Script(latePinPath, latePin(`{"version":1,"require":[],"retired":[]}`)) }, func() { r.server.Script(latePinPath) }},
		{"the record's identity", record(func(m *config.InstanceMetadata) { m.Identity.ProjectNumber = "111111111111" }),
			record(func(m *config.InstanceMetadata) { m.Identity.ProjectNumber = testProjectNumber })},
		{"a part another farcast made", record(func(m *config.InstanceMetadata) { m.Kernel = &config.Kernel{Deployed: true, Applied: true} }),
			record(func(m *config.InstanceMetadata) { m.Kernel = nil })},
	} {
		t.Run(row.name, func(t *testing.T) {
			row.moves()
			files, made, writer := treeOf(t, r.dir.Path()), r.made(), r.writerUses()
			did := r.goes(t, digest)
			kind, message := envelopeOf(t, did.stdout)
			if did.code != 1 || kind != kindPlanChanged || !strings.Contains(message, "Nothing was written") {
				t.Errorf("exited %d, %s: %s", did.code, kind, message)
			}
			if got := did.open(); !slices.Equal(got, []string{phasePlanCheck}) {
				t.Errorf("the phases with no end are %q", got)
			}
			sameTree(t, "the refused confirm", files, treeOf(t, r.dir.Path()))
			if r.made() != made || r.writerUses() != writer {
				t.Error("the refused confirm wrote something, or opened the writer")
			}
			row.back()
			if _, again := r.plan(t, theRest...); again != digest {
				t.Error("the plan is another once everything is as it was")
			}
		})
	}
}

// --yes, in a script and at a terminal, makes no more than the cluster and its
// registry, on an instance whose create failed as on a new one, and on one
// whose cluster is up it makes nothing. The cluster's API hears of neither.
func TestLateYesCoversNoMore(t *testing.T) {
	// yes is install with --yes, in one way: what it printed, and its exit.
	yes := func(t *testing.T, r *lateRig, kind string) (string, int) {
		line := m3b14cLine(t, r.e.p, testProjectNumber)
		switch kind {
		case "--yes":
			stdout, stderr, code := r.farcast(t, "install", "--name", "atlas", "--yes")
			return stdout + stderr, code
		case "--coordinates --yes":
			stdout, stderr, code := r.farcast(t, "install", "--name", "atlas", "--coordinates", line, "--yes")
			return stdout + stderr, code
		}
		setInteractive(t, true)
		stdout, stderr, code := routerInstall(t, r.dir, nil, "install", "--name", "atlas", "--coordinates", line, "--yes")
		return stdout + stderr, code
	}
	for _, kind := range []string{"--coordinates --yes", "at a terminal, --coordinates --yes"} {
		t.Run("a create that failed, "+kind, func(t *testing.T) {
			r := newLateRig(t)
			_, digest := r.plan(t, theRest...)
			r.fp.createErr = errEventCause
			if did := r.goes(t, digest); did.code != 1 {
				t.Fatalf("exited %d with no cluster", did.code)
			}
			r.fp.createErr = nil
			said, code := yes(t, r, kind)
			if code != 0 || !strings.Contains(said, "reader") {
				t.Fatalf("exited %d:\n%s", code, printable(said))
			}
			h := r.holdings()
			if n := len(r.server.Requests()); n != 0 || len(h.clusters) != 1 || len(h.registries) != 1 ||
				h.readable(r.readerIs())+len(h.images)+len(h.buckets)+len(h.written) != 0 {
				t.Errorf("it sent the cluster's API %d requests, and left more than a cluster and its registry:\n%s", n, r.made())
			}
			if got := r.partsMissingNow(t); !slices.Equal(got, wholeParts[1:]) {
				t.Errorf("'instances' says %q is missing", got)
			}
		})
	}

	r := newLateRig(t)
	refuses := func(t *testing.T, kind string, code int, says string) {
		t.Helper()
		files, made, writer, sent := treeOf(t, r.dir.Path()), r.made(), r.writerUses(), len(r.server.Requests())
		said, got := yes(t, r, kind)
		if got != code || !strings.Contains(said, says) {
			t.Errorf("exited %d; want %d with %q:\n%s", got, code, says, printable(said))
		}
		sameTree(t, "the refused yes", files, treeOf(t, r.dir.Path()))
		if r.made() != made || r.writerUses() != writer || len(r.server.Requests()) != sent {
			t.Error("the refused yes made something, opened the writer, or asked the cluster")
		}
	}
	t.Run("a verified setup, --yes", func(t *testing.T) { refuses(t, "--yes", 2, "--coordinates") })
	_, digest := r.plan(t, theRest...)
	r.server.Fail("PATCH", objectPath("StatefulSet", tcdeploy.DefaultNamespace, "datasphered"), 403, kube.Status{})
	if did := r.goes(t, digest); did.code != 1 || r.stage(t) != lateHolderTried.holds {
		t.Fatalf("exited %d with %s", did.code, r.stage(t))
	}
	t.Run("half made, --yes", func(t *testing.T) { refuses(t, "--yes", 2, "--coordinates") })
	for _, kind := range []string{"--coordinates --yes", "at a terminal, --coordinates --yes"} {
		t.Run("half made, "+kind, func(t *testing.T) {
			refuses(t, kind, 1, "is not finished: "+fmt.Sprintf(createWayOnPlan, "atlas"))
		})
	}
}
