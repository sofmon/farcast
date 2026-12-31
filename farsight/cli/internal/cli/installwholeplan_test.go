//go:build unix

package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/concourse/routes"
	dsdeploy "github.com/sofmon/farcast/datasphere/deploy"
	"github.com/sofmon/farcast/farsight/cli/internal/buildinfo"
	"github.com/sofmon/farcast/farsight/cli/internal/components"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/image"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/farsight/cli/internal/storage"
	"github.com/sofmon/farcast/planck"
	tcdeploy "github.com/sofmon/farcast/technocore/deploy"
	tkube "github.com/sofmon/farcast/technocore/kube"
)

// The plan of the whole (installwholeplan.go), made by calling it, at every
// state a run can stop at. install --plan is installplan_test.go's.

// wholeState is an instance as a stopped run leaves it (W5b's states S0 to
// S9), or one the plan is blocked for.
type wholeState struct {
	// name is the vector's, after install_whole_ (wholePlanVectorFiles).
	name string
	// up is how far the instance came: how many of wholeProgress' steps are
	// recorded; -1 is a pending install, and -2 one whose hand-off stopped.
	up int
	// edit changes the record after that, and seams the commands and the
	// machine.
	edit  func(m *config.InstanceMetadata)
	seams func(t *testing.T, r *planRig, c *wholeCommands)
	// missing are the parts the plan is of, and identity who it read the
	// cluster as.
	missing  []string
	identity string
	// blocked is the kind of the plan's block, or "".
	blocked string
}

const (
	wholeVecRegistry = "us-central1-docker.pkg.dev/proj-atlas/farcast-atlas"
	wholeVecBucket   = "farcast-atlas-5f3a9c21"
)

// wholeProgress is what a run of the whole records, part by part.
var wholeProgress = []func(m *config.InstanceMetadata){
	func(m *config.InstanceMetadata) { // the cluster and its registry
		m.Status, m.Endpoint = config.InstanceRunning, "gke-1a2b3c.us-central1.gke.goog"
		m.Registry = &config.Registry{Prefix: wholeVecRegistry, Repository: "farcast-atlas", Location: "us-central1"}
	},
	func(m *config.InstanceMetadata) { // FatLine
		fl, sh := wholeVecRegistry+"/system/fatline"+digestOf("1"), wholeVecRegistry+"/system/shrike"+digestOf("2")
		m.FatLineDeployed, m.Registry.FatLineDigest = true, fl
		m.SystemImages = map[string]config.SystemImage{
			"fatline": {Image: fl, Origin: config.OriginEmbedded, Go: "go1.27.4", Farcast: vectorStamp.Version},
			"shrike":  {Image: sh, Origin: config.OriginEmbedded, Go: "go1.27.4", Farcast: vectorStamp.Version}}
	},
	func(m *config.InstanceMetadata) { // its address
		m.Carrier = &config.Carrier{Type: "nlb", Endpoint: "203.0.113.7:443", ServerName: "fatline.atlas.farcast"}
	},
	func(m *config.InstanceMetadata) { // the reader, verified
		m.Reader.GrantedAt, m.Reader.Scope = vectorNow, readerScopeMetered
	},
	func(m *config.InstanceMetadata) { m.Reader.Repository = wholeVecRegistry },
	func(m *config.InstanceMetadata) { // TechnoCore
		m.Kernel = &config.Kernel{Deployed: true, Applied: true, Image: wholeVecRegistry + "/system/technocore" + digestOf("3"), Replicas: 1,
			Namespaces: []string{tcdeploy.DefaultNamespace}, Limit: 100, Currency: "USD", Period: "monthly", RecordedAt: vectorNow}
	},
	func(m *config.InstanceMetadata) { // the bucket, named and made
		m.Storage = &config.Storage{Bucket: wholeVecBucket, Location: "us-central1", Provider: "gcs", RecordedAt: vectorNow, CreatedAt: vectorNow}
	},
	func(m *config.InstanceMetadata) { // the keyholder
		m.Keyholder = &config.Keyholder{Deployed: true, Applied: true, Image: wholeVecRegistry + "/system/datasphered" + digestOf("4"), Replicas: 2, RecordedAt: vectorNow}
	},
	func(m *config.InstanceMetadata) { m.Reader.Bucket = wholeVecBucket },
}

var wholeStates = []wholeState{
	{name: "first", up: -1, missing: wholeParts, identity: "none"},
	{name: "cluster_running", up: -1, missing: wholeParts, identity: "none",
		seams: func(_ *testing.T, r *planRig, _ *wholeCommands) {
			r.fp.finding = planck.ClusterFinding{State: planck.ClusterAdoptable}
		}},
	{name: "handoff_stopped", up: -2, missing: wholeParts, identity: "none"},
	{name: "create_error", up: 0, missing: wholeParts, identity: "none", edit: func(m *config.InstanceMetadata) { m.Status = config.InstanceError }},
	{name: "no_fatline", up: 1, missing: wholeParts[1:], identity: "none"},
	{name: "no_address", up: 2, missing: []string{"carrier", "reader", "technocore", "keyholder"}, identity: "none"},
	{name: "no_reader", up: 3, missing: []string{"reader", "technocore", "keyholder"}, identity: "none"},
	{name: "reader_repository", up: 4, missing: []string{"reader", "technocore", "keyholder"}, identity: "reader"},
	{name: "no_kernel", up: 6, missing: []string{"technocore", "keyholder"}, identity: "reader",
		edit: func(m *config.InstanceMetadata) { m.Kernel.Applied = false }},
	{name: "no_bucket", up: 6, missing: []string{"keyholder"}, identity: "reader",
		edit: func(m *config.InstanceMetadata) {
			m.Storage = &config.Storage{Bucket: wholeVecBucket, RecordedAt: vectorNow}
		}},
	{name: "no_keyholder", up: 8, missing: []string{"reader", "keyholder"}, identity: "reader",
		edit: func(m *config.InstanceMetadata) { m.Keyholder.Applied = false },
		seams: func(_ *testing.T, _ *planRig, c *wholeCommands) {
			c.storage.newPlanReader = vectorKeyholderReader(fixtureAccounts())
		}},
	{name: "reader_bucket", up: 8, missing: []string{"reader"}, identity: "reader"},

	{name: "blocked_routes", up: 1, identity: "none", blocked: kindInstallState,
		edit: noReaderRoute},
	{name: "blocked_no_reader_keys", up: 1, identity: "none", blocked: kindCredentialMissing,
		seams: func(t *testing.T, r *planRig, _ *wholeCommands) { r.noRecordedKeysOf(t, "reader") }},
	{name: "blocked_no_writer_keys", up: 1, identity: "none", blocked: kindCredentialMissing,
		seams: func(t *testing.T, r *planRig, _ *wholeCommands) { r.noRecordedKeysOf(t, "writer") }},
	{name: "blocked_reader_first", up: 6, identity: "none", blocked: kindInstallState,
		edit: func(m *config.InstanceMetadata) {
			m.Reader.GrantedAt, m.Reader.Scope, m.Reader.Repository = time.Time{}, "", ""
		}},
	{name: "blocked_form", up: 8, identity: "reader", blocked: kindVersionSkew,
		edit: func(m *config.InstanceMetadata) { m.Keyholder.Applied = false },
		seams: func(t *testing.T, _ *planRig, c *wholeCommands) {
			c.storage.newPlanReader = func(clusterRef) (keyholderDeployReader, error) {
				return formCluster{vectorCluster{accounts: fixtureAccounts()}, formRecord(t, true)}, nil
			}
		}},
}

// noReaderRoute is a record whose reader is on no route.
func noReaderRoute(m *config.InstanceMetadata) {
	m.Reader, m.Identity.Roles = nil, []config.DeviceRole{m.Identity.Roles[0], {Role: config.RoleReader, Route: config.RouteNone}}
}

// noKernelYet is a cluster that TechnoCore was never deployed to.
type noKernelYet struct{ kernelDeployReader }

func (noKernelYet) ContainerArgs(context.Context, string, string, string) ([]string, bool, error) {
	return nil, false, nil
}

// formCluster is a cluster whose route record holds a form, which a later
// farcast opened.
type formCluster struct {
	vectorCluster
	record string
}

func (c formCluster) ConfigMapData(_ context.Context, _, name string) (map[string]string, string, bool, error) {
	if name != routes.ConfigMapName {
		return nil, "", false, nil
	}
	return map[string]string{routes.Key: c.record}, "7", true, nil
}

// noRecordedKeysOf removes role's keys from the instance's directory.
func (r *planRig) noRecordedKeysOf(t *testing.T, role string) {
	t.Helper()
	if err := os.RemoveAll(filepath.Join(r.dir.InstancePath("atlas"), "identity", role)); err != nil {
		t.Fatal("the keys could not be removed")
	}
}

// wholePlanVectorFiles are the vectors of the plan of the whole, under
// testdata/plan: one for each of wholeStates. Those of a pending install and
// of a create that failed are TestInstallPlanVectors' too, which has the
// command print them.
var wholePlanVectorFiles = func() []string {
	var names []string
	for _, s := range wholeStates {
		switch s.name {
		case "first":
			names = append(names, "install")
		case "cluster_running", "handoff_stopped", "create_error":
			names = append(names, "install_"+s.name)
		default:
			names = append(names, "install_whole_"+s.name)
		}
	}
	return names
}()

// wholeAt is a machine whose instance atlas is at s, and the four commands
// over fakes that answer as the plan vectors' do.
func wholeAt(t *testing.T, s wholeState) (*planRig, wholeCommands) {
	t.Helper()
	usePlanVectorStamp(t)
	regions, ok := planck.RegionsOf("gke")
	if !ok {
		t.Fatal("gke has no region catalogue")
	}
	r := barePlanRig(t)
	r.dir = vectorConfigDir(t)
	planck.RegisterRegions(r.prov, regions)
	t.Cleanup(storage.AddProviderForTest(r.prov, "gcs"))
	p := vectorPending(config.PendingVerified)
	p.PlanKey, p.Provider = testPlanKey(t), r.prov
	r.enrolled(t, p, vecCertNumber, time.Now())
	switch {
	case s.up == -2:
		r.stop(t, "unrecorded")
	case s.up >= 0:
		r.unfinished(t, config.InstanceProvisioning)
		r.saveRecord(t, func(m *config.InstanceMetadata) {
			for _, step := range wholeProgress[:s.up] {
				step(m)
			}
			if s.edit != nil {
				s.edit(m)
			}
		})
	}
	if s.up >= 1 {
		if err := r.dir.SaveInstanceMTLS("atlas", config.MTLSMaterial{CACertPEM: []byte(vectorCACert)}); err != nil {
			t.Fatal(err)
		}
	}
	if s.up >= 7 {
		vectorKeyring(t, r.dir)
	}

	c := newWholeCommands()
	vectorWhole(c)
	if s.seams != nil {
		s.seams(t, r, &c)
	}
	return r, c
}

// vectorWhole puts the plan vectors' fakes behind c.
func vectorWhole(c wholeCommands) {
	for _, d := range []*fatlineDeployer{&c.connect.fatlineDeployer, &c.kernel.deployer, &c.storage.deployer} {
		vectorDeployer(d)
	}
	c.kernel.newPlanReader = func(ref clusterRef) (kernelDeployReader, error) {
		cl, err := vectorReader(ref)
		return noKernelYet{cl}, err
	}
	c.storage.newPlanReader = vectorKeyholderReader(nil)
	c.storage.newPinStore, c.storage.openBucketGrants = vectorNoPinWriter, vectorBucketGrants
}

// wholePlan is the plan of the whole of atlas in dir, over c.
func wholePlan(t *testing.T, dir config.Dir, c wholeCommands) (preparedWhole, plan.Bound, error) {
	t.Helper()
	env, out, errb := installEnvAt(dir, output.ModeJSON, nil)
	c.prepare(env)
	st, err := readNameState(dir, "atlas")
	if err != nil {
		stepFailed(t, "readNameState", err)
	}
	w, err := wholeOf(dir, "atlas", st)
	if err != nil {
		return preparedWhole{}, plan.Bound{}, err
	}
	p, b, err := w.whole(t.Context(), env, c)
	if out.Len()+errb.Len() != 0 {
		t.Errorf("the plan printed %d bytes; it has facts to say things with", out.Len()+errb.Len())
	}
	return p, b, err
}

// mustWhole is wholePlan, made twice over a store it may not change.
func mustWhole(t *testing.T, dir config.Dir, c wholeCommands) (preparedWhole, plan.Bound) {
	t.Helper()
	before := treeOf(t, dir.Path())
	p, b, err := wholePlan(t, dir, c)
	if err != nil {
		stepFailed(t, "the plan of the whole", err)
	}
	_, again, err := wholePlan(t, dir, c)
	if err != nil {
		stepFailed(t, "the plan of the whole, made again", err)
	}
	if one, two := digestOfBound(t, b), digestOfBound(t, again); one != two {
		t.Errorf("the same plan has the digests %s and %s", one, two)
	}
	sameTree(t, "the plan of the whole", before, treeOf(t, dir.Path()))

	// The record the run is handed is the one on this machine, or the
	// hand-off's; and nothing else of what was prepared is a record.
	if len(b.Blocked) == 0 {
		var want *config.InstanceMetadata
		if p.work.recorded {
			want, err = loadRecord(dir, "atlas")
		} else {
			want, err = handOffMeta(p.work.st.p, p.work.ends, p.work.st.p.CreatedAt)
		}
		if err != nil {
			t.Fatal("the record could not be made again")
		}
		if !reflect.DeepEqual(p.work.meta, want) {
			t.Error("the plan changed the record it hands to the run")
		}
		if n := recordsIn(reflect.ValueOf(p), map[uintptr]bool{}, p.work.meta, p.work.st.unfinished); n != 0 {
			t.Errorf("what is prepared for the run holds %d other records", n)
		}
	}
	return p, b
}

// recordsIn counts the records that can be reached from v through farcast's
// own types and are none of but. It enters no interface: behind those stand
// the rig's fakes, whose goroutines are still at work.
func recordsIn(v reflect.Value, seen map[uintptr]bool, but ...*config.InstanceMetadata) int {
	n := 0
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() || seen[v.Pointer()] {
			return 0
		}
		seen[v.Pointer()] = true
		if v.Type() == reflect.TypeFor[*config.InstanceMetadata]() {
			if slices.ContainsFunc(but, func(m *config.InstanceMetadata) bool { return reflect.ValueOf(m).Pointer() == v.Pointer() }) {
				return 0
			}
			return 1
		}
		return recordsIn(v.Elem(), seen, but...)
	case reflect.Struct:
		if v.Type() == reflect.TypeFor[config.InstanceMetadata]() {
			return 1
		}
		if !strings.HasPrefix(v.Type().PkgPath(), "github.com/sofmon/farcast/") {
			return 0
		}
		for i := range v.NumField() {
			n += recordsIn(v.Field(i), seen, but...)
		}
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			n += recordsIn(v.Index(i), seen, but...)
		}
	case reflect.Map:
		for it := v.MapRange(); it.Next(); {
			n += recordsIn(it.Value(), seen, but...)
		}
	}
	return n
}

func digestOfBound(t *testing.T, b plan.Bound) string {
	t.Helper()
	doc, err := plan.NewDocument(b, vectorNow)
	if err != nil {
		t.Fatal(err)
	}
	return doc.Digest
}

// The plan of the whole at each state a run can stop at, and at each that
// blocks it: a vector each, made by calling it. What this machine's own keys
// and the fake provider change is put back, as TestInstallPlanVectors does.
func TestWholePlanVectors(t *testing.T) {
	for i, s := range wholeStates {
		t.Run(s.name, func(t *testing.T) {
			r, c := wholeAt(t, s)
			p, b := mustWhole(t, r.dir, c)
			r.writerIdle(t, "the plan")

			if len(b.Blocked) > 0 != (s.blocked != "") || s.blocked != "" && b.Blocked[0].Kind != s.blocked {
				t.Fatalf("the plan's blocks are %+v; want the kind %q", b.Blocked, s.blocked)
			}
			if b.ClusterIdentity != s.identity || (b.Target.SystemNamespaceUID != "") != (s.identity == "reader") {
				t.Errorf("the cluster was read as %q, farcast-system's uid %q; want %q", b.ClusterIdentity, b.Target.SystemNamespaceUID, s.identity)
			}
			if s.blocked != "" {
				if len(b.Facts) != 0 || !reflect.DeepEqual(p, preparedWhole{}) {
					t.Error("a blocked plan has facts, or prepared something")
				}
			} else {
				if !slices.Equal(p.missing, s.missing) {
					t.Errorf("the plan is of %q; want %q", p.missing, s.missing)
				}
				wholeRules(t, p, b)
			}

			b.Target.Provider = "gke"
			stated := vectorPending(config.PendingVerified)
			setup, err := renderSetup(stated, vectorRoles(t))
			if err != nil {
				stepFailed(t, "renderSetup", err)
			}
			for i, f := range b.Facts {
				if f, ok := f.(plan.SetupFact); ok {
					f.SHA256 = setup.SHA256
					b.Facts[i] = f
				}
			}
			env, out, _ := installEnvAt(r.dir, output.ModeJSON, nil)
			if err := printWholePlan(env, b, vectorNow); err != nil {
				stepFailed(t, "printWholePlan", err)
			}
			quotesNoneOf(t, "the plan", out.String(), append(unplanned(r.e), vecCertNumber, r.dir.Path(), r.prov))
			checkVector(t, "plan", wholePlanVectorFiles[i], out.Bytes())
		})
	}
}

// wholeRules is what holds of every plan b of the whole that is not
// blocked, and of the decisions p prepared beside it.
func wholeRules(t *testing.T, p preparedWhole, b plan.Bound) {
	t.Helper()
	meta := p.work.meta
	if !reflect.DeepEqual(b.Options, []plan.Option{{Flag: "abandon", Value: "false"}}) || b.Command != "install" {
		t.Errorf("the plan is %q with %v", b.Command, b.Options)
	}

	// No fact twice, no object written twice, no image decided twice.
	objects := map[string]int{}
	for i, f := range b.Facts {
		for _, g := range b.Facts[:i] {
			if reflect.DeepEqual(f, g) {
				t.Errorf("a fact is stated twice: %+v", f)
			}
		}
		switch f := f.(type) {
		case plan.WriteFact:
			objects[f.API+" "+f.Kind+" "+f.Namespace+"/"+f.Name]++
		case plan.ImageFact:
			objects["image "+f.Component]++
		}
	}
	for o, n := range objects {
		if n != 1 {
			t.Errorf("%s is stated %d times", o, n)
		}
	}

	// One cost fact, the first: a line for each missing part that bills, in
	// the floor's order and at its price, and their sum.
	costs := factsOf[plan.CostFact](b)
	if _, first := b.Facts[0].(plan.CostFact); len(costs) != 1 || !first {
		t.Fatalf("the plan has %d cost facts, the first fact one of them: %t", len(costs), first)
	}
	var names []string
	sum := 0.0
	for _, it := range floorFull(meta).Items {
		if slices.Contains(p.missing, it.Name) {
			names = append(names, it.Name)
			sum += it.MonthlyUSD
		}
	}
	var lines []string
	for _, line := range costs[0].Standing {
		lines = append(lines, line.Name)
		if line.What == "" || line.Replicas == 0 {
			t.Errorf("the cost line %+v is not the floor's", line)
		}
	}
	costAddsUp(t, "the plan of the whole", costs[0])
	if !slices.Equal(lines, names) || costs[0].StandingMonthCents != cents(sum) {
		t.Errorf("the cost lines are %q, %d cents together; want %q, %d", lines, costs[0].StandingMonthCents, names, cents(sum))
	}
	if costs[0].FloorMonthCents != cents(floorFull(meta).Total) || costs[0].LimitCents != cents(meta.CostLimit.Amount) {
		t.Errorf("the whole is %d cents and the limit %d", costs[0].FloorMonthCents, costs[0].LimitCents)
	}

	// The parts prepared are the parts missing, and each is in the facts.
	has := func(part string) bool { return slices.Contains(p.missing, part) }
	images := map[string]bool{}
	for _, f := range factsOf[plan.ImageFact](b) {
		images[f.Component] = true
	}
	fatline, kernel, keyholder := has(floorCluster) || has(floorCarrier) || has(floorFatLine), has(floorTechnoCore), has(floorKeyholder)
	for what, ok := range map[string]bool{
		"the cluster":     len(factsOf[plan.SetupFact](b)) == btoi(has(floorCluster)) && len(factsOf[plan.RegionFact](b)) == btoi(has(floorCluster)),
		"FatLine":         (p.connect != nil) == fatline && images["fatline"] == fatline && images["shrike"] == fatline,
		"TechnoCore":      (p.kernel != nil) == kernel && images["technocore"] == kernel && len(factsOf[plan.KernelSettingsFact](b)) == btoi(kernel),
		"DataSphere":      (p.storage != nil) == keyholder && images["datasphered"] == keyholder && len(factsOf[plan.PinFact](b)) == btoi(keyholder),
		"the reader":      (p.reader != nil) == (len(factsOf[plan.ReaderFact](b)) == 1) && (p.reader != nil) == !p.clusterRead,
		"the reader's":    (p.reader != nil || p.readRepository || p.readBucket) == (p.readerEmail != ""),
		"the route":       len(factsOf[plan.IdentityRouteFact](b)) == 1,
		"the opening":     p.opens == (len(factsOf[plan.UnsealFact](b)) == 1) && (keyholder || !p.opens),
		"the bucket's":    p.readBucket == (keyholder && meta.Reader.Bucket == "" || has(partReader) && meta.Storage != nil),
		"the clusterRead": p.clusterRead == (b.ClusterIdentity == "reader") && p.systemUID == b.Target.SystemNamespaceUID,
	} {
		if !ok {
			t.Errorf("%s: the facts and the decisions prepared differ, or are not the missing parts'", what)
		}
	}
	for _, g := range factsOf[plan.GrantFact](b) {
		if !g.Apply || g.Name != plan.GrantBucket {
			t.Errorf("the grant %+v is not the bucket's, applied", g)
		}
	}
	if n := len(factsOf[plan.GrantFact](b)); n != btoi(keyholder) {
		t.Errorf("the keyholder's grant is stated %d times", n)
	}

	// What the kernel binds beside itself is the reader of this plan or of
	// the record.
	for _, k := range factsOf[plan.KernelSettingsFact](b) {
		if k.Reader != meta.Reader.Email || !slices.Equal(k.ReaderBindingsCreated, k.Namespaces) {
			t.Errorf("the kernel binds the reader in %q of %q", k.ReaderBindingsCreated, k.Namespaces)
		}
	}

	// The bill's notice last, and none that sends anybody to another command
	// but release, and what opens the storage where this run does not.
	last, ok := b.Facts[len(b.Facts)-1].(plan.NoticeFact)
	bill := fmt.Sprintf(msgWholeBills, "atlas")
	if has(floorCluster) {
		bill = fmt.Sprintf(msgPlanBilling, "atlas")
		if slices.ContainsFunc(factsOf[plan.CloudFact](b), func(c plan.CloudFact) bool { return c.Action == plan.CloudAdoptCluster }) {
			bill = fmt.Sprintf(msgWholeAdopted, "atlas")
		}
	}
	if !ok || last.Text != bill {
		t.Errorf("the last fact is %+v; want the bill's notice", b.Facts[len(b.Facts)-1])
	}
	opens := []string{fmt.Sprintf(msgWholeRelock, "atlas"), fmt.Sprintf(msgWholeKeysElsewhere, "atlas", "atlas")}
	for _, n := range factsOf[plan.NoticeFact](b) {
		if slices.Contains(opens, n.Text) {
			continue
		}
		for _, cmd := range []string{"farcast reader", "farcast connect", "farcast kernel", "farcast storage"} {
			if strings.Contains(n.Text, cmd) {
				t.Errorf("a notice names %q: %s", cmd, n.Text)
			}
		}
	}
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// itemOf is the floor's figure for name.
func itemOf(meta *config.InstanceMetadata, name string) float64 {
	for _, it := range floorFull(meta).Items {
		if it.Name == name {
			return it.MonthlyUSD
		}
	}
	return 0
}

// whole is the four commands as the rig's router runs them.
func (r *wholeRig) whole() wholeCommands {
	forgetRoleCredentials()
	reg := r.commands()
	sub := func(of, name string) Command { return reg.byName[of].(*group).subs.byName[name] }
	return wholeCommands{connect: reg.byName["connect"].(*connectCommand), reader: sub("reader", "grant").(*readerGrantCommand),
		kernel: sub("kernel", "deploy").(*kernelDeployCommand), storage: sub("storage", "deploy").(*storageDeployCommand)}
}

// wholePlan is the plan of the whole on the rig, which changes nothing there
// and never uses the writer.
func (r *wholeRig) wholePlan(t *testing.T) (preparedWhole, plan.Bound) {
	t.Helper()
	before, writer := r.made(), r.writerUses()
	p, b := mustWhole(t, r.dir, r.whole())
	if after := r.made(); after != before {
		t.Errorf("the plan of the whole changed what Google and the cluster hold:\n%s\nwas\n%s", after, before)
	}
	if r.writerUses() != writer {
		t.Error("the plan of the whole used the writer")
	}
	if len(b.Blocked) != 0 {
		t.Fatalf("the plan of the whole is blocked: %s", printable(b.Blocked[0].Message))
	}
	wholeRules(t, p, b)
	return p, b
}

// The plan of the whole on an instance with its cluster alone says what the
// four commands' own plans say, each made when its turn comes, in that order
// and each thing once: but for the bucket's name, the project's number, and
// the two documents that hold the certificates, none of which is known, or
// shown, before.
func TestWholePlanIsTheCommandsPlans(t *testing.T) {
	r := newWholeRig(t)
	r.planAndConfirm(t, wholeSteps[0].line...)
	_, whole := r.wholePlan(t)

	unknown := func(f plan.Fact) plan.Fact {
		if w, ok := f.(plan.WriteFact); ok && (w.Name == "datasphered-mtls" || w.Kind == "StatefulSet") {
			w.SHA256 = ""
			return w
		}
		return f
	}
	done := func(f plan.Fact) bool {
		switch f.(type) {
		case plan.CostFact, plan.NoticeFact, plan.IdentityRouteFact, plan.UnsealFact: // the opening is no command's of the four
			return true
		}
		return false
	}
	var got, want []string
	say := func(to *[]string, f plan.Fact) {
		if done(f) {
			return
		}
		line, err := json.Marshal(unknown(f))
		if err != nil {
			t.Fatal(err)
		}
		*to = noted(*to, string(line))
	}
	for _, f := range whole.Facts {
		say(&got, f)
	}
	for _, step := range wholeSteps[1:] {
		b, _ := r.plan(t, step.line...)
		for _, f := range b.Facts {
			say(&want, f)
		}
		r.planAndConfirm(t, step.line...)
	}
	meta, err := r.dir.LoadInstanceMetadata("atlas")
	if err != nil {
		t.Fatal("the record could not be loaded")
	}
	for i := range want {
		want[i] = strings.ReplaceAll(want[i], meta.Storage.Bucket, placeholderBucket("atlas"))
		want[i] = strings.ReplaceAll(want[i], "/projects/"+testProjectNumber+"/", "/projects/"+numberPlaceholder+"/")
	}
	if !slices.Equal(got, want) {
		t.Errorf("the whole says\n%s\nand the commands say\n%s", printable(strings.Join(got, "\n")), printable(strings.Join(want, "\n")))
	}
}

// Along the way to a whole FarCast each plan is of what is left, and a whole
// one is refused as any instance's name is.
func TestWholePlanIsOfWhatIsLeft(t *testing.T) {
	r := newWholeRig(t)
	left := [][]string{wholeParts, wholeParts[1:], {"reader", "technocore", "keyholder"}, {"technocore", "keyholder"}, {"keyholder"}, {"reader"}}
	for i, step := range wholeSteps {
		p, b := r.wholePlan(t)
		if !slices.Equal(p.missing, left[i]) {
			t.Errorf("before %v the plan is of %q; want %q", step.line, p.missing, left[i])
		}
		if want := map[bool]string{false: "none", true: "reader"}[i > 2]; b.ClusterIdentity != want {
			t.Errorf("before %v the plan read the cluster as %q; want %q", step.line, b.ClusterIdentity, want)
		}
		r.planAndConfirm(t, step.line...)
	}
	wholeFarCast(t, r)
	if _, _, err := wholePlan(t, r.dir, r.whole()); kindOf(err) != kindNameTaken {
		t.Errorf("a plan of a whole FarCast: %v; want it refused %s", err, kindNameTaken)
	}
}

// What stands for the cluster while no reader may look says what the reader
// then reads: the plan made with it, and the one of the same instance with
// its reader granted, differ in the reader's own part, in who reads the
// registry, and in nothing else.
func TestWholePlanStandInIsTrue(t *testing.T) {
	r := newWholeRig(t)
	r.planAndConfirm(t, wholeSteps[0].line...)
	r.planAndConfirm(t, wholeSteps[1].line...)
	_, before := r.wholePlan(t)
	r.planAndConfirm(t, wholeSteps[2].line...)
	_, after := r.wholePlan(t)

	in := func(b plan.Bound, f plan.Fact) bool {
		return slices.ContainsFunc(b.Facts, func(g plan.Fact) bool { return reflect.DeepEqual(f, g) })
	}
	var readers []string
	for _, f := range before.Facts {
		if in(after, f) {
			continue
		}
		switch f := f.(type) {
		case plan.ReaderFact:
			readers = append(readers, "reader")
		case plan.WriteFact:
			if !strings.HasPrefix(f.Name, readerRole) {
				t.Errorf("only the stand-in's plan writes %s %s", f.Kind, f.Name)
			}
		case plan.ReaderGrantFact:
			readers = append(readers, f.Resource)
		case plan.CloudFact:
			readers = append(readers, f.Action)
		case plan.NoticeFact:
			if !strings.Contains(f.Text, "may not read its image registry") {
				t.Errorf("only the stand-in's plan says: %s", f.Text)
			}
		default:
			t.Errorf("only the stand-in's plan states %+v", f)
		}
	}
	if want := []string{"reader", plan.ReaderGrantRepository, plan.CloudSetReaderRepositoryGrant}; !slices.Equal(readers, want) {
		t.Errorf("the reader's part is %q; want %q", readers, want)
	}
	for _, f := range after.Facts {
		if !in(before, f) {
			t.Errorf("only the granted reader's plan states %+v", f)
		}
	}
	if before.ClusterIdentity != "none" || after.ClusterIdentity != "reader" || after.Target.SystemNamespaceUID == "" {
		t.Errorf("the cluster was read as %q and then as %q", before.ClusterIdentity, after.ClusterIdentity)
	}
}

// The stand-in answers what a first deploy's plans ask, and fails a read it
// knows nothing of rather than call what it asks for absent.
func TestFirstDeploysAnswersNoMore(t *testing.T) {
	ctx, d := t.Context(), firstDeploys{}
	account := kindNamed("ServiceAccount")
	if names, err := d.Namespaces(ctx); err != nil || !slices.Equal(names, []string{"farcast-system"}) {
		t.Errorf("the namespaces are %q, %v", names, err)
	}
	if uid, err := d.NamespaceUID(ctx, "farcast-system"); err != nil || uid != "" {
		t.Errorf("farcast-system's uid is %q, %v", uid, err)
	}
	for _, name := range []string{dsdeploy.PinConfigMapName(""), "farcast-routes"} {
		if data, rv, found, err := d.ConfigMapData(ctx, "farcast-system", name); err != nil || found || rv != "" || data != nil {
			t.Errorf("%s: %t, %v; want it absent", name, found, err)
		}
	}
	if _, err := d.GetMeta(ctx, account, "farcast-system", "datasphered"); !errors.Is(err, tkube.ErrNotFound) {
		t.Errorf("the keyholder's account: %v; want it absent", err)
	}
	uid := func() error { _, err := d.NamespaceUID(ctx, "shop"); return err }
	data := func(ns, name string) error { _, _, _, err := d.ConfigMapData(ctx, ns, name); return err }
	meta := func(k kube.Kind, name string) error { _, err := d.GetMeta(ctx, k, "farcast-system", name); return err }
	for i, err := range []error{uid(), data("farcast-system", "technocore-ledger"), data("shop", "farcast-routes"),
		meta(account, "farcast-builder"), meta(kindNamed("Secret"), "datasphered")} {
		if !errors.Is(err, errFirstDeploysRead) {
			t.Errorf("read %d: %v; want it failed", i, err)
		}
	}
}

// uidCluster is vectorCluster whose farcast-system answers uids in turn, the
// last one from then on, or fails.
type uidCluster struct {
	vectorCluster
	uids *[]string
	err  error
}

func (c uidCluster) NamespaceUID(context.Context, string) (string, error) {
	if len(*c.uids) > 1 {
		*c.uids = (*c.uids)[1:]
	}
	return (*c.uids)[0], c.err
}

// What is no plan: a name that is taken, whatever is missing or wrong beside
// it; a cluster that does not answer, or whose namespace is replaced under
// the plan; and a farcast that must not push what it carries, which is
// refused before anything is asked.
func TestWholePlanRefusals(t *testing.T) {
	state := func(name string) wholeState {
		return wholeStates[slices.IndexFunc(wholeStates, func(s wholeState) bool { return s.name == name })]
	}
	all := state("reader_bucket")
	all.up = len(wholeProgress)
	reads := func(err error, uids ...string) func(*testing.T, *planRig, *wholeCommands) {
		return func(_ *testing.T, _ *planRig, c *wholeCommands) {
			seen := append([]string{""}, uids...)
			c.kernel.newPlanReader = func(clusterRef) (kernelDeployReader, error) {
				return noKernelYet{uidCluster{uids: &seen, err: err}}, nil
			}
		}
	}
	for _, row := range []struct {
		name  string
		state wholeState
		edit  func(m *config.InstanceMetadata)
		seams func(*testing.T, *planRig, *wholeCommands)
		// kind is the refusal's, or block the plan's block's.
		kind, block string
	}{
		{"a whole FarCast", all, nil, nil, kindNameTaken, ""},
		{"a whole FarCast on another route", all, func(m *config.InstanceMetadata) {
			m.Identity.Roles = []config.DeviceRole{{Role: config.RoleWriter, Route: config.RouteGoogleMadeKey}, m.Identity.Roles[1]}
		}, nil, kindNameTaken, ""},
		{"a record that names no identity", all, func(m *config.InstanceMetadata) { m.Identity = nil }, nil, kindNameTaken, ""},
		{"a record of another instance", state("no_kernel"), func(m *config.InstanceMetadata) { m.Name = "other" }, nil, kindNameTaken, ""},
		{"an instance being released", state("no_kernel"), func(m *config.InstanceMetadata) { m.Status = config.InstanceDeleting }, nil, kindNameTaken, ""},
		{"an instance that did not answer", state("no_kernel"), func(m *config.InstanceMetadata) { m.Kernel, m.Status = nil, config.InstanceUnreachable }, nil, "", ""},
		{"a part missing on another route", state("no_kernel"), noReaderRoute, nil, "", kindInstallState},
		{"no endpoint", state("no_kernel"), func(m *config.InstanceMetadata) { m.Endpoint = "" }, nil, kindEndpointRefused, ""},
		{"no cost limit", state("no_kernel"), func(m *config.InstanceMetadata) { m.Kernel, m.CostLimit.Amount = nil, 0 }, nil, kindInternal, ""},
		{"a cluster that does not answer", state("no_kernel"), nil, reads(errors.New("connection refused"), ""), kindInternal, ""},
		{"a reader the cluster refuses", state("no_kernel"), nil, reads(tkube.ErrForbidden, ""), "", kindForbidden},
		{"a namespace replaced meanwhile", state("no_kernel"), nil, reads(nil, "one", "two"), kindInternal, ""},
		{"a farcast that must not push", state("first"), nil, func(_ *testing.T, _ *planRig, c *wholeCommands) {
			c.storage.deployer.build = func() buildinfo.Info { return buildinfo.Info{Version: vectorStamp.Version, Commit: vectorStamp.Commit} }
		}, "not a release", ""},
	} {
		t.Run(row.name, func(t *testing.T) {
			s := row.state
			if edit := s.edit; row.edit != nil {
				s.edit = func(m *config.InstanceMetadata) {
					if edit != nil {
						edit(m)
					}
					row.edit(m)
				}
			}
			if row.seams != nil {
				s.seams = row.seams
			}
			r, c := wholeAt(t, s)
			before := treeOf(t, r.dir.Path())
			_, b, err := wholePlan(t, r.dir, c)
			kind, block := "", ""
			if err != nil {
				kind = kindOf(classified(err))
				var nr *notReleaseError
				if errors.As(err, &nr) {
					kind = "not a release"
				}
				if !reflect.DeepEqual(b, plan.Bound{}) {
					t.Error("a refusal came with a plan")
				}
			}
			if len(b.Blocked) > 0 {
				block = b.Blocked[0].Kind
			}
			if kind != row.kind || block != row.block {
				t.Errorf("refused %q, blocked %q (%v %v); want %q, %q", kind, block, err, b.Blocked, row.kind, row.block)
			}
			if kind == kindNameTaken {
				want := fmt.Sprintf(msgInstallRecorded, "atlas", "atlas")
				if row.name == "a whole FarCast" || row.name == "a whole FarCast on another route" {
					want = fmt.Sprintf(msgInstallWhole, "atlas", "atlas", "atlas")
				}
				if err.Error() != want {
					t.Errorf("the refusal reads %q; want %q", err, want)
				}
			}
			if kind == "not a release" && (strings.Contains(err.Error(), "--source") || !strings.HasSuffix(err.Error(), "; this run made nothing")) {
				t.Errorf("the refusal names a flag that install does not take, or does not say that nothing was made: %v", err)
			}
			if row.name == "no cost limit" && err.Error() != fmt.Sprintf(msgKernelNoLimit, "atlas") {
				t.Errorf("the refusal reads %q; want the kernel's", err)
			}
			if row.kind == "not a release" && len(r.fed.Requests())+len(r.calls()) != 0 {
				t.Error("something was asked before the refusal")
			}
			sameTree(t, "the refused plan", before, treeOf(t, r.dir.Path()))
			r.writerIdle(t, "the refused plan")
		})
	}
}

// A block that carries the provider's words carries no project number.
func TestWholePlanBlockNamesNoNumber(t *testing.T) {
	s := wholeStates[slices.IndexFunc(wholeStates, func(s wholeState) bool { return s.name == "no_kernel" })]
	r, c := wholeAt(t, s)
	c.kernel.newPlanReader = func(clusterRef) (kernelDeployReader, error) {
		return uidCluster{uids: &[]string{""}, err: fmt.Errorf("the API is off in project %s: %w", vecCertNumber, tkube.ErrForbidden)}, nil
	}
	_, b, err := wholePlan(t, r.dir, c)
	if err != nil || len(b.Blocked) != 1 {
		t.Fatalf("%d blocks and %t; want one block", len(b.Blocked), err != nil)
	}
	if m := b.Blocked[0].Message; strings.Contains(m, vecCertNumber) || !strings.Contains(m, "project "+numberPlaceholder) {
		t.Errorf("the block shows the number, or not its placeholder: %t", strings.Contains(m, vecCertNumber))
	}
}

// A record that names a kernel, a keyholder or a bucket of its own, each
// alone, with no reader that may look at them now, blocks the plan: also one
// whose reader was granted on the scope of an older farcast.
func TestWholePlanReaderFirst(t *testing.T) {
	granted := func(m *config.InstanceMetadata) { m.Reader.GrantedAt, m.Reader.Scope = vectorNow, "metadata" }
	for name, edit := range map[string]func(m *config.InstanceMetadata){
		"kernel":    func(m *config.InstanceMetadata) { m.Kernel = &config.Kernel{Replicas: 1} },
		"keyholder": func(m *config.InstanceMetadata) { m.Keyholder = &config.Keyholder{Replicas: 2} },
		"bucket":    func(m *config.InstanceMetadata) { m.Storage = &config.Storage{Bucket: wholeVecBucket} },
		"scope": func(m *config.InstanceMetadata) {
			granted(m)
			m.Kernel = &config.Kernel{Replicas: 1}
		},
	} {
		t.Run(name, func(t *testing.T) {
			r, c := wholeAt(t, wholeState{up: 3, edit: edit})
			if _, b := mustWhole(t, r.dir, c); len(b.Blocked) != 1 || b.Blocked[0].Message != fmt.Sprintf(msgWholeReaderFirst, "atlas", "atlas", "atlas") {
				t.Errorf("the plan's blocks are %+v; want the reader first", b.Blocked)
			}
		})
	}

	// With none of the three, an older scope is a reader to grant again.
	r, c := wholeAt(t, wholeState{up: 3, edit: granted})
	if p, b := mustWhole(t, r.dir, c); p.reader == nil || p.clusterRead || b.ClusterIdentity != "none" {
		t.Error("a reader of an older scope read the cluster, or is not granted again")
	}
}

// A load balancer recorded with no address is one that is missing: its plan
// is the one of a record that names none.
func TestWholePlanOfNoAddress(t *testing.T) {
	r, c := wholeAt(t, wholeState{up: 2})
	_, none := mustWhole(t, r.dir, c)
	r.saveRecord(t, func(m *config.InstanceMetadata) { m.Carrier = &config.Carrier{Type: "nlb"} })
	p, bare := mustWhole(t, r.dir, c)
	if p.connect == nil || p.connect.state != connectResume || digestOfBound(t, none) != digestOfBound(t, bare) {
		t.Errorf("a load balancer with no address is planned as another one: %+v", bare.Facts)
	}
}

// One part gone from a whole FarCast is planned alone, and what the reader
// was granted is not granted again.
func TestWholePlanOfOnePart(t *testing.T) {
	for part, edit := range map[string]func(m *config.InstanceMetadata){
		floorCarrier:    func(m *config.InstanceMetadata) { m.Carrier = nil },
		floorTechnoCore: func(m *config.InstanceMetadata) { m.Kernel.Applied = false },
		floorKeyholder:  func(m *config.InstanceMetadata) { m.Keyholder.Applied = false },
	} {
		t.Run(part, func(t *testing.T) {
			r, c := wholeAt(t, wholeState{up: len(wholeProgress), edit: edit})
			c.storage.newPlanReader = vectorKeyholderReader(fixtureAccounts())
			p, b := mustWhole(t, r.dir, c)
			if !slices.Equal(p.missing, []string{part}) || len(b.Blocked) != 0 {
				t.Fatalf("the plan is of %q, with the blocks %+v; want %s", p.missing, b.Blocked, part)
			}
			wholeRules(t, p, b)
			if p.readRepository || p.readBucket || len(factsOf[plan.ReaderGrantFact](b)) != 0 {
				t.Error("the reader is granted again what the record shows it granted")
			}
		})
	}
}

// The plan opens the storage where it deploys the keyholder, with the keys
// on this machine, and says whose; where they are on another machine it
// says that instead, and where the keyholder is up already nothing.
func TestWholePlanOpensTheStorage(t *testing.T) {
	unseal := func(apps ...string) []plan.UnsealFact {
		return []plan.UnsealFact{{Type: "unseal", Component: "datasphered", Replicas: 2, Applications: apps}}
	}
	relock := fmt.Sprintf(msgWholeRelock, "atlas")
	for _, row := range []struct {
		name, state string
		edit        func(t *testing.T, dir config.Dir)
		want        []plan.UnsealFact
		notices     []string
	}{
		{"no keyring yet", "first", nil, unseal(), []string{msgWholeUnseal, msgWholeUnsealNone, relock}},
		{"no keyring yet, and a cluster", "no_fatline", nil, unseal(), []string{msgWholeUnseal, msgWholeUnsealLate, relock}},
		{"an application's keys", "no_keyholder", nil, unseal("shop/web"), []string{msgWholeUnseal, relock}},
		{"two applications' keys", "no_keyholder", func(t *testing.T, dir config.Dir) {
			scopedKeyring(t, dir, "atlas", "shop", "web", "api")
		}, unseal("shop/api", "shop/web"), []string{msgWholeUnseal, relock}},
		{"the keys on another machine", "no_keyholder", func(t *testing.T, dir config.Dir) {
			if err := os.Remove(dir.InstanceKeyringPath("atlas")); err != nil {
				t.Fatal("the keyring could not be removed")
			}
		}, nil, []string{fmt.Sprintf(msgWholeKeysElsewhere, "atlas", "atlas")}},
		{"the keyholder up already", "reader_bucket", nil, nil, nil},
	} {
		t.Run(row.name, func(t *testing.T) {
			r, c := wholeAt(t, wholeStates[slices.IndexFunc(wholeStates, func(s wholeState) bool { return s.name == row.state })])
			if row.edit != nil {
				row.edit(t, r.dir)
			}
			p, b := mustWhole(t, r.dir, c)
			wholeRules(t, p, b)
			if got := factsOf[plan.UnsealFact](b); !reflect.DeepEqual(got, row.want) || p.opens != (row.want != nil) {
				t.Errorf("the plan's openings are %+v (%t); want %+v", got, p.opens, row.want)
			}
			var said []string
			for _, n := range factsOf[plan.NoticeFact](b) {
				if strings.Contains(n.Text, "unseal") || slices.Contains([]string{msgWholeUnseal, msgWholeUnsealNone, msgWholeUnsealLate}, n.Text) {
					said = append(said, n.Text)
				}
			}
			if !slices.Equal(said, row.notices) {
				t.Errorf("of the opening the plan says %q; want %q", said, row.notices)
			}
		})
	}
}

// The four commands are prepared as each one's own run prepares it: every
// image under its own component, and the keyholder's grant to be made.
func TestWholeCommandsPrepared(t *testing.T) {
	env, _, _ := installEnvAt(config.Dir(t.TempDir()), output.ModeJSON, nil)
	c := newWholeCommands()
	c.prepare(env)
	for want, got := range map[string]components.Component{"fatline": c.connect.component, "technocore": c.kernel.deployer.component, "datasphered": c.storage.deployer.component} {
		if got.Name != want {
			t.Errorf("the command that deploys %s has the component %q", want, got.Name)
		}
	}
	if !c.storage.grantBucket || c.connect.assumeYes || c.kernel.deployer.assumeYes || c.storage.deployer.assumeYes {
		t.Error("the commands are not prepared for the whole")
	}
}

// wholeHeads are the heads of the printed plans of some states: what a
// person reads first.
var wholeHeads = map[string]string{
	"first": `The cluster, which everything else runs on: USD 37.00 a month
The load balancer, the public address the instance is reached at: USD 18.25 a month
FatLine, the private door at that address, which opens only to this instance's certificates, and its monitor Shrike: USD 11.09 a month, at most USD 19.82 a month
The reader, an identity that looks and changes nothing: costs nothing
TechnoCore, which watches the spending: USD 3.69 a month, at most USD 9.91 a month
DataSphere's keyholder, which the storage is opened with: USD 7.39 a month, at most USD 19.82 a month
Opening the storage, with keys from this machine: costs nothing
The whole FarCast, with no application on it: USD 77.42 a month, at most USD 104.80 a month
These are estimates from published prices, not a bill. If this billing account also runs another cluster, Google adds its fee, about USD 73 a month.
Your cost limit: USD 100.00/monthly
`,
	"reader_repository": `The reader's reads of the image registry and of the bucket: costs nothing
TechnoCore, which watches the spending: USD 3.70 a month, at most USD 9.91 a month
DataSphere's keyholder, which the storage is opened with: USD 7.39 a month, at most USD 19.82 a month
Opening the storage, with keys from this machine: costs nothing
These parts together: USD 11.09 a month, at most USD 29.73 a month
The whole FarCast, with no application on it: USD 77.42 a month, at most USD 104.80 a month
These are estimates from published prices, not a bill. If this billing account also runs another cluster, Google adds its fee, about USD 73 a month.
Your cost limit: USD 100.00/monthly
`,
	"no_keyholder": `The reader's read of the bucket: costs nothing
DataSphere's keyholder, which the storage is opened with: USD 7.39 a month, at most USD 19.82 a month
Opening the storage, with keys from this machine: costs nothing
These parts together: USD 7.39 a month, at most USD 19.82 a month
The whole FarCast, with no application on it: USD 77.42 a month, at most USD 104.80 a month
These are estimates from published prices, not a bill. If this billing account also runs another cluster, Google adds its fee, about USD 73 a month.
Your cost limit: USD 100.00/monthly
`,
	"reader_bucket": `The reader's read of the bucket: costs nothing
These parts together: USD 0.00 a month
The whole FarCast, with no application on it: USD 77.42 a month, at most USD 104.80 a month
These are estimates from published prices, not a bill. If this billing account also runs another cluster, Google adds its fee, about USD 73 a month.
Your cost limit: USD 100.00/monthly
`,
}

// wholeHeadings are the headings of the printed plans, in order.
var wholeHeadings = map[string][]string{
	"first":             {"The cluster:", "FatLine and its load balancer:", "The reader:", "TechnoCore:", "DataSphere:", "The reader's read of the bucket:", "Opening the storage:", "The whole run:"},
	"no_address":        {"FatLine and its load balancer:", "The reader:", "TechnoCore:", "DataSphere:", "The reader's read of the bucket:", "Opening the storage:", "The whole run:"},
	"reader_repository": {"The reader:", "TechnoCore:", "DataSphere:", "The reader's read of the bucket:", "Opening the storage:", "The whole run:"},
	"no_keyholder":      {"DataSphere:", "The reader's read of the bucket:", "Opening the storage:", "The whole run:"},
	"reader_bucket":     {"The reader's read of the bucket:", "The whole run:"},
}

// A limit below what the whole costs is said in the head beside the limit.
func TestWholePlanHeadSaysLowLimit(t *testing.T) {
	r, c := wholeAt(t, wholeState{up: 1, edit: func(m *config.InstanceMetadata) { m.CostLimit.Amount = 50 }})
	_, b := mustWhole(t, r.dir, c)
	head := wholeHead(b)
	if got, want := head[len(head)-1], "Your cost limit: USD 50.00/monthly, which is less than the whole costs"; got != want {
		t.Errorf("the head ends in %q; want %q", got, want)
	}
}

// An instance in a region that farcast has no prices for is told in the head
// whose prices the amounts are, before an install and after its cluster.
func TestWholePlanHeadSaysOtherPrices(t *testing.T) {
	for _, state := range []wholeState{
		{up: -1},
		{up: 1, edit: func(m *config.InstanceMetadata) {
			m.Region, m.Endpoint = "europe-west1", strings.Replace(m.Endpoint, m.Region, "europe-west1", 1)
		}},
	} {
		r, c := wholeAt(t, state)
		if state.up < 0 {
			p, err := r.dir.LoadPending("atlas")
			if err != nil {
				t.Fatal(err)
			}
			p.Region = "europe-west1"
			if err := r.dir.SavePending("atlas", p); err != nil {
				t.Fatal(err)
			}
		}
		_, b := mustWhole(t, r.dir, c)
		head := wholeHead(b)
		if got, want := head[len(head)-3], "These amounts are "+regionCaveat("europe-west1"); got != want {
			t.Errorf("at %d the head says %q under the sums; want %q", state.up, got, want)
		}
	}
}

// A kernel that has another limit than the record's stands under TechnoCore's
// heading, before its image.
func TestWholePlanPrintsAnotherLimit(t *testing.T) {
	r, c := wholeAt(t, wholeStates[slices.IndexFunc(wholeStates, func(s wholeState) bool { return s.name == "no_kernel" })])
	c.kernel.newPlanReader = func(clusterRef) (kernelDeployReader, error) { return vectorKernel{limit: "60"}, nil }
	_, b := mustWhole(t, r.dir, c)
	env, out, _ := installEnvAt(r.dir, output.ModeHuman, nil)
	if err := printWholePlan(env, b, vectorNow); err != nil {
		stepFailed(t, "the print", err)
	}
	if got := out.String(); strings.Count(got, "\nTechnoCore:\n") != 1 || !strings.Contains(got, "\nTechnoCore:\ncost limit: from ") {
		t.Errorf("the limit does not stand first under TechnoCore's one heading:\n%s", printable(got))
	}
}

// The printed plan of the whole has a head, "Every detail:", and then every
// line that any other plan prints, under headings. Its JSON is any other
// plan's, and a blocked one is printed as any other.
func TestWholePlanPrinted(t *testing.T) {
	for _, s := range wholeStates {
		t.Run(s.name, func(t *testing.T) {
			r, c := wholeAt(t, s)
			_, b, err := wholePlan(t, r.dir, c)
			if err != nil {
				stepFailed(t, "the plan of the whole", err)
			}
			print := func(mode output.Mode, print func(*Env, plan.Bound, time.Time) error) string {
				env, out, _ := installEnvAt(r.dir, mode, nil)
				if err := print(env, b, vectorNow); err != nil {
					stepFailed(t, "the print", err)
				}
				return out.String()
			}
			if print(output.ModeJSON, printWholePlan) != print(output.ModeJSON, printPlan) {
				t.Error("the plan's JSON is not as any other plan's")
			}
			whole, plain := print(output.ModeHuman, printWholePlan), print(output.ModeHuman, printPlan)
			if s.blocked != "" {
				if whole != plain {
					t.Errorf("a blocked plan is printed as\n%s", printable(whole))
				}
				return
			}
			head, detail, ok := strings.Cut(whole, "\nEvery detail:\n")
			if !ok || s.up < 0 && strings.Count(head, "\n") > 10 {
				t.Fatalf("the plan is printed with no short head:\n%s", printable(whole))
			}
			if want, ok := wholeHeads[s.name]; ok && head != want {
				t.Errorf("the head is\n%s\nwant\n%s", printable(head), want)
			}
			if adopts := strings.Contains(head, "one that is there already"); adopts != (s.name == "cluster_running") {
				t.Errorf("the head says that the cluster is there: %t", adopts)
			}

			// Without the headings and the blank lines, the detail is the
			// plain plan.
			var headings, rest []string
			for line := range strings.Lines(detail) {
				line = strings.TrimSuffix(line, "\n")
				if slices.Contains(wholeHeadings["first"], line) {
					headings = append(headings, line)
				} else if line != "" {
					rest = append(rest, line)
				}
			}
			if want := slices.DeleteFunc(strings.Split(plain, "\n"), func(l string) bool { return l == "" }); !slices.Equal(rest, want) {
				t.Errorf("under the headings stands\n%s\nwant\n%s", printable(strings.Join(rest, "\n")), printable(strings.Join(want, "\n")))
			}
			if want, ok := wholeHeadings[s.name]; ok && !slices.Equal(headings, want) {
				t.Errorf("the headings are %q; want %q", headings, want)
			}
		})
	}
}

// install --check says whether this farcast can make FarCast's parts by the
// rule that a new install (canMake) and every plan refuse by: the check and
// the plan of one farcast never differ. The check alone does not look for a
// Go, which it would have to run.
func TestInstallCheckSaysWhatThePlanWouldOfThisFarcast(t *testing.T) {
	none := func(d *fatlineDeployer) {
		d.carried = &fakeCarried{none: true}
		d.findSource = func(string) (string, error) { return "", os.ErrNotExist }
	}
	checkout := func(d *fatlineDeployer) {
		none(d)
		d.findSource = func(string) (string, error) { return routerCheckout, nil }
	}
	without := func(missing ...components.Component) func(d *fatlineDeployer) {
		return func(d *fatlineDeployer) {
			for _, c := range missing {
				delete(d.carried.(*fakeCarried).arts, c.Name)
			}
		}
	}
	verdicts := map[string]bool{}
	for _, row := range []struct {
		name    string
		edit    func(d *fatlineDeployer)
		goes    bool // there is a Go
		verdict string
		said    string // how the human form begins; "" where it says nothing of it
		refusal string // how the refusals begin; "" for none
	}{
		{"a release", func(*fatlineDeployer) {}, false, partsCarried, "", ""},
		{"an unclean commit", func(d *fatlineDeployer) {
			d.build = func() buildinfo.Info { return buildinfo.Info{Version: "v1.2.3+dirty", Commit: "none", Date: "unknown"} }
		}, true, partsNotRelease, "This farcast cannot make a whole FarCast: this farcast is version v1.2.3+dirty, which is not a release (", "this farcast is version v1.2.3+dirty"},
		{"components of another revision", func(d *fatlineDeployer) { d.carried.(*fakeCarried).revision = strings.Repeat("9", 40) },
			true, partsNotRelease, "This farcast cannot make a whole FarCast: this farcast was built at ", "this farcast was built at "},
		{"components on another base", func(d *fatlineDeployer) { d.carried.(*fakeCarried).base = "elsewhere" },
			true, partsNotRelease, "This farcast cannot make a whole FarCast: this farcast's components were assembled against ", "this farcast's components were assembled against "},
		{"no fatline", without(components.FatLine), true, partsNotRelease, "This farcast cannot make a whole FarCast: this farcast carries FarCast's components without its fatline", fmt.Sprintf(msgNotAllCarried, "fatline")},
		{"no shrike", without(components.Shrike), true, partsNotRelease, "This farcast cannot make a whole FarCast: this farcast carries FarCast's components without its shrike", fmt.Sprintf(msgNotAllCarried, "shrike")},
		{"no technocore", without(components.TechnoCore), true, partsNotRelease, "This farcast cannot make a whole FarCast: this farcast carries FarCast's components without its technocore", fmt.Sprintf(msgNotAllCarried, "technocore")},
		{"no datasphered", without(components.Datasphered), true, partsNotRelease, "This farcast cannot make a whole FarCast: this farcast carries FarCast's components without its datasphered", fmt.Sprintf(msgNotAllCarried, "datasphered")},
		// None of Concourse's three is deployed by an install.
		{"none of the public side's", without(components.ConcourseDoor, components.ConcourseEntrance, components.ConcourseRenewer), false, partsCarried, "", ""},
		{"no checkout", none, true, partsNoSource, "This farcast cannot make a whole FarCast: this farcast was built from source and carries no images", msgInstallNoSource},
		{"a checkout and a Go", checkout, true, partsFromCheckout, "This farcast was built from source: an install compiles FarCast's parts from " + routerCheckout + ", and needs Go for that.", ""},
		{"a checkout and no Go", checkout, false, partsFromCheckout, "This farcast was built from source: an install compiles FarCast's parts from " + routerCheckout + ", and needs Go for that.",
			msgInstallNoGo[:strings.Index(msgInstallNoGo, "%s")]},
	} {
		t.Run(row.name, func(t *testing.T) {
			verdicts[row.verdict] = true
			r, c := wholeAt(t, wholeState{name: "pending", up: -1})
			for _, d := range c.deployers() {
				row.edit(d)
				d.findToolchain = func(context.Context, []string, string) (image.Toolchain, error) {
					t.Error("the check looked for a Go")
					return image.Toolchain{}, image.ErrNoGo
				}
			}
			check := func(mode output.Mode) string {
				env, out, errb := installEnvAt(r.dir, mode, nil)
				cmd := installCommand{check: true, provider: "gke", connect: c.connect, readerGrant: c.reader, kernel: c.kernel, storage: c.storage}
				if err := cmd.Run(t.Context(), env, nil); err != nil || errb.Len() != 0 {
					t.Fatalf("install --check: %s, %d bytes on stderr", m3b9dSaid(err), errb.Len())
				}
				return out.String()
			}
			var doc struct {
				OwnParts map[string]string `json:"own_parts"`
			}
			if err := json.Unmarshal([]byte(check(output.ModeJSON)), &doc); err != nil {
				stepFailed(t, "json.Unmarshal", err)
			}
			if want := map[string]string{"verdict": row.verdict}; !reflect.DeepEqual(doc.OwnParts, want) {
				t.Errorf("own_parts = %v; want %v", doc.OwnParts, want)
			}
			first, _, _ := strings.Cut(check(output.ModeHuman), "\n")
			if row.said == "" && !strings.HasPrefix(first, "Regions of provider gke") || !strings.HasPrefix(first, row.said) || strings.Contains(first, msgMadeNothing) {
				t.Errorf("the check begins %q; want %q", first, row.said)
			}

			for _, d := range c.deployers() {
				d.findToolchain = noToolchain
				if row.goes {
					d.findToolchain = fakeToolchain
				}
			}
			_, b, planErr := wholePlan(t, r.dir, c)
			for what, err := range map[string]error{"a new install": c.canMake(t.Context()), "the plan": planErr} {
				if row.refusal == "" {
					if err != nil {
						t.Errorf("%s = %s; want no refusal", what, m3b9dSaid(err))
					}
				} else if err == nil || !strings.HasPrefix(err.Error(), row.refusal) || !strings.Contains(err.Error(), msgMadeNothing) {
					t.Errorf("%s = %s; want %q", what, m3b9dSaid(err), row.refusal)
				}
			}
			if made := len(b.Facts) > 0; made != (row.refusal == "") || len(b.Blocked) != 0 {
				t.Errorf("the plan has %d facts and %d blocks", len(b.Facts), len(b.Blocked))
			}
		})
	}
	for _, verdict := range []string{partsCarried, partsNotRelease, partsFromCheckout, partsNoSource} {
		if !verdicts[verdict] {
			t.Errorf("no farcast here is %s", verdict)
		}
	}
}
