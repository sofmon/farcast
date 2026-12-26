package deploy

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/goccy/go-yaml"

	"github.com/sofmon/farcast/concourse/routes"
	fldeploy "github.com/sofmon/farcast/fatline/deploy"
	"github.com/sofmon/farcast/technocore/kernel"
)

const testImage = "us-central1-docker.pkg.dev/p/farcast-i/system/technocore@sha256:" +
	"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func sampleConfig() Config {
	return Config{Image: testImage, Instance: "p41", CostLimit: 50}
}

func docs(t *testing.T, out []byte) []map[string]any {
	t.Helper()
	var res []map[string]any
	for _, d := range strings.Split(string(out), "\n---\n") {
		if strings.TrimSpace(d) == "" {
			continue
		}
		var m map[string]any
		if err := yaml.Unmarshal([]byte(d), &m); err != nil {
			t.Fatalf("rendered document is not valid YAML: %v\n%s", err, d)
		}
		res = append(res, m)
	}
	return res
}

func ofKind(t *testing.T, out []byte, kind string) []map[string]any {
	t.Helper()
	var res []map[string]any
	for _, d := range docs(t, out) {
		if k, _ := d["kind"].(string); k == kind {
			res = append(res, d)
		}
	}
	return res
}

func at(t *testing.T, doc map[string]any, path ...string) any {
	t.Helper()
	var cur any = doc
	for i, k := range path {
		m, ok := cur.(map[string]any)
		if !ok {
			t.Fatalf("%v: level %q is not a map", path[:i], k)
		}
		cur, ok = m[k]
		if !ok {
			t.Fatalf("%v: missing key %q", path[:i], k)
		}
	}
	return cur
}

func TestRenderProducesTheWholeWorkload(t *testing.T) {
	out, err := Render(sampleConfig())
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"Namespace", "ServiceAccount", "ClusterRole", "RoleBinding", "Role", "Deployment"} {
		if len(ofKind(t, out, kind)) == 0 {
			t.Errorf("missing a %s document", kind)
		}
	}
}

func TestRenderValidation(t *testing.T) {
	cases := map[string]Config{
		"missing image":     {Instance: "p41", CostLimit: 50},
		"floating tag":      {Image: "repo/technocore:latest", Instance: "p41", CostLimit: 50},
		"short digest":      {Image: "repo/technocore@sha256:abc", Instance: "p41", CostLimit: 50},
		"non-hex digest":    {Image: "repo/technocore@sha256:" + strings.Repeat("z", 64), Instance: "p41", CostLimit: 50},
		"missing instance":  {Image: testImage, CostLimit: 50},
		"zero cost limit":   {Image: testImage, Instance: "p41"},
		"negative limit":    {Image: testImage, Instance: "p41", CostLimit: -1},
		"managed namespace": {Image: testImage, Instance: "p41", CostLimit: 50, Meter: []string{"farcast-system", "kube-system"}},
		"empty namespace":   {Image: testImage, Instance: "p41", CostLimit: 50, Meter: []string{""}},
	}
	for name, c := range cases {
		if _, err := Render(c); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

// A kernel deployed with no limit would meter an instance and never act,
// which is the one configuration that looks like cost control and is not.
func TestAKernelWithoutALimitIsRefusedAtRenderTime(t *testing.T) {
	c := sampleConfig()
	c.CostLimit = 0
	_, err := Render(c)
	if err == nil || !strings.Contains(err.Error(), "enforces nothing") {
		t.Fatalf("err = %v, want a refusal naming what a zero limit means", err)
	}
}

// The rule set is a ClusterRole so it can be written once, but binding it
// cluster-wide would hand the kernel every pod in the cluster — including the
// managed namespaces ADR 0003 puts out of bounds. RoleBindings grant it in
// named namespaces only.
func TestPermissionsAreNeverGrantedClusterWide(t *testing.T) {
	out, err := Render(sampleConfig())
	if err != nil {
		t.Fatal(err)
	}
	if n := len(ofKind(t, out, "ClusterRoleBinding")); n != 0 {
		t.Fatalf("rendered %d ClusterRoleBindings; the kernel must never hold cluster-wide grants", n)
	}
	if !strings.Contains(string(out), "kind: ClusterRole\n") {
		t.Error("expected a ClusterRole carrying the rules")
	}
}

// The verbs are exactly what technocore/kube calls. Anything beyond that is
// permission the kernel was never designed to need.
func TestTheClusterRoleGrantsOnlyWhatTheClientCalls(t *testing.T) {
	out, err := Render(sampleConfig())
	if err != nil {
		t.Fatal(err)
	}
	cr := ofKind(t, out, "ClusterRole")[0]
	rules, ok := cr["rules"].([]any)
	if !ok {
		t.Fatal("ClusterRole has no rules")
	}

	// Keyed by API GROUP and resource, not resource alone: "pods" in the core
	// group is what Autopilot bills, and "pods" in metrics.k8s.io is what one
	// is using. Collapsing them would let a grant on either look like a grant
	// on the other.
	got := map[string][]string{}
	for _, r := range rules {
		m := r.(map[string]any)
		for _, g := range m["apiGroups"].([]any) {
			group := g.(string)
			if group == "" {
				group = "core"
			}
			for _, res := range m["resources"].([]any) {
				for _, v := range m["verbs"].([]any) {
					key := group + "/" + res.(string)
					got[key] = append(got[key], v.(string))
				}
			}
		}
	}
	want := map[string][]string{
		"core/pods": {"list"},
		// patch on deployments is the resize (ADR 0016) and it is the widest
		// grant the kernel holds: Kubernetes cannot restrict a patch to
		// particular FIELDS, so a grant that lets the kernel change a
		// container's requests also lets it change that container's image.
		// The narrowing that is available is applied elsewhere — the binding
		// is namespaced, and the kernel refuses anything that is not
		// application-tier — and this test exists so the grant cannot widen
		// further without somebody deciding to.
		"apps/deployments":       {"list", "patch"},
		"apps/deployments/scale": {"patch"},
		"metrics.k8s.io/pods":    {"list"},
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("cluster rules = %v, want exactly %v", got, want)
	}

	// The loop polls, so it never needs watch; the shutdown scales, so it
	// never needs delete. Both would be permission granted for a design the
	// kernel does not have.
	for _, forbidden := range []string{"watch", "delete", "deletecollection", "escalate", "bind", "impersonate"} {
		if strings.Contains(string(out), `"`+forbidden+`"`) {
			t.Errorf("the kernel must not be granted %q", forbidden)
		}
	}
}

// Kubernetes cannot restrict create by resourceName, so create is namespace
// scoped and everything afterwards is pinned to the one object. Without the
// pin the kernel could read and rewrite any ConfigMap in the namespace it
// shares with FatLine and datasphered.
func TestTheLedgerRoleIsPinnedToItsOwnConfigMap(t *testing.T) {
	out, err := Render(sampleConfig())
	if err != nil {
		t.Fatal(err)
	}
	role := ofKind(t, out, "Role")[0]
	rules := at(t, role, "rules").([]any)

	// The property, not a count: exactly one rule may be unnamed, it may
	// grant only create, and every other rule must be pinned to a specific
	// object. Asserting a rule count instead would have to be edited every
	// time a ConfigMap is added, and an assertion that gets edited to pass is
	// not an assertion.
	var named, unnamed map[string]any
	unnamedCount := 0
	for _, r := range rules {
		m := r.(map[string]any)
		if _, ok := m["resourceNames"]; !ok {
			unnamed = m
			unnamedCount++
			continue
		}
		if fmt.Sprint(m["resourceNames"]) == "[technocore-ledger]" {
			named = m
		}
		// No pinned rule may grant list: listing defeats the pin by
		// returning every ConfigMap in the namespace.
		for _, v := range m["verbs"].([]any) {
			if v == "list" || v == "watch" {
				t.Errorf("rule %v grants %v, which defeats the resourceName pin", m["resourceNames"], v)
			}
		}
	}
	if unnamedCount != 1 {
		t.Fatalf("ledger Role has %d unnamed rules, want exactly 1 (create, which cannot be name-restricted)", unnamedCount)
	}

	// The kernel may write its OWN state and nothing else. The confirmations
	// and the metered-namespace list are the OPERATOR's inputs: a kernel that
	// could edit either could correct its own estimate or narrow its own
	// scope, and a narrowed scope looks identical to an instance that is not
	// spending anything.
	writable := map[string]bool{}
	for _, r := range rules {
		m := r.(map[string]any)
		names, ok := m["resourceNames"]
		if !ok {
			continue
		}
		for _, v := range m["verbs"].([]any) {
			switch v {
			case "update", "patch", "create", "delete", "deletecollection":
				writable[fmt.Sprint(names)] = true
			}
		}
	}
	own := map[string]bool{"[technocore-ledger]": true, "[technocore-profiles]": true}
	for name := range writable {
		if !own[name] {
			t.Errorf("the kernel may write %v, which is not its own state", name)
		}
	}
	for name := range own {
		if !writable[name] {
			t.Errorf("the kernel cannot write %v, which is its own state", name)
		}
	}
	// Named for what they are, so this test fails if an operator input ever
	// becomes writable rather than quietly widening with the set above.
	for _, operatorInput := range []string{"[technocore-confirmed]", "[technocore-namespaces]"} {
		if writable[operatorInput] {
			t.Errorf("%s is an operator input and must be read-only to the kernel", operatorInput)
		}
	}
	if named == nil || unnamed == nil {
		t.Fatal("expected one named and one unnamed configmap rule")
	}
	if fmt.Sprint(unnamed["verbs"]) != "[create]" {
		t.Errorf("the unnamed rule grants %v; only create cannot be name-restricted", unnamed["verbs"])
	}
	if fmt.Sprint(named["resourceNames"]) != "[technocore-ledger]" {
		t.Errorf("named rule covers %v, want just the ledger", named["resourceNames"])
	}
	for _, v := range named["verbs"].([]any) {
		if v == "list" {
			t.Error("list on configmaps would defeat the resourceName pin")
		}
	}
}

// The one rule that names the operator's confirmations lets the kernel read
// them and nothing else: a kernel that could change them could fabricate the one
// input that corrects its own estimate. Before the operator has pushed the
// first, the unnamed create still lets the kernel make the object; the cli's
// TestTheKernelCanMakeTheRouteRecordOnlyBeforeTheOperator shows both.
func TestTheKernelCanReadConfirmationsButNeverWriteThem(t *testing.T) {
	out, err := Render(sampleConfig())
	if err != nil {
		t.Fatal(err)
	}
	var rule map[string]any
	for _, r := range at(t, ofKind(t, out, "Role")[0], "rules").([]any) {
		m := r.(map[string]any)
		if fmt.Sprint(m["resourceNames"]) == "[technocore-confirmed]" {
			rule = m
		}
	}
	if rule == nil {
		t.Fatal("no rule grants the kernel access to the confirmations it is supposed to read")
	}
	if fmt.Sprint(rule["verbs"]) != "[get]" {
		t.Errorf("confirmations verbs = %v, want exactly [get]", rule["verbs"])
	}
}

// A rolling update runs two kernels at once; both would meter into their own
// ledgers and race to write the same checkpoint, and the period's spending
// would become whichever wrote last.
func TestTheKernelIsASingleReplicaReplacedNotOverlapped(t *testing.T) {
	out, err := Render(sampleConfig())
	if err != nil {
		t.Fatal(err)
	}
	dep := ofKind(t, out, "Deployment")[0]
	if got := at(t, dep, "spec", "replicas"); got != uint64(1) && got != 1 {
		t.Errorf("replicas = %v, want 1 — the ledger has one writer", got)
	}
	if got := at(t, dep, "spec", "strategy", "type"); got != "Recreate" {
		t.Errorf("strategy = %v, want Recreate — a rolling update would run two meters at once", got)
	}
	// A PDB on a single replica only delays every drain, by up to an hour.
	if len(ofKind(t, out, "PodDisruptionBudget")) != 0 {
		t.Error("a single-replica workload must not carry a PDB: it would only delay a drain")
	}
}

// The kernel's whole job is talking to the API server, so unlike datasphered
// it does need its projected token.
func TestTheKernelGetsItsServiceAccountToken(t *testing.T) {
	out, err := Render(sampleConfig())
	if err != nil {
		t.Fatal(err)
	}
	dep := ofKind(t, out, "Deployment")[0]
	if got := at(t, dep, "spec", "template", "spec", "automountServiceAccountToken"); got != true {
		t.Errorf("automountServiceAccountToken = %v, want true", got)
	}
	if got := at(t, dep, "spec", "template", "spec", "serviceAccountName"); got != DefaultName {
		t.Errorf("serviceAccountName = %v, want %q", got, DefaultName)
	}
}

func TestRenderIsAutopilotCompliant(t *testing.T) {
	out, err := Render(sampleConfig())
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	for _, want := range []string{
		"runAsNonRoot: true", "allowPrivilegeEscalation: false", "readOnlyRootFilesystem: true",
		fmt.Sprintf("cpu: %dm", RequestCPUMilli), fmt.Sprintf("memory: %dMi", RequestMemMiB), "- ALL",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("rendered workload missing %q", want)
		}
	}
	for _, forbidden := range []string{"privileged: true", "hostNetwork", "hostPath", "emptyDir"} {
		if strings.Contains(s, forbidden) {
			t.Errorf("workload must not use %q", forbidden)
		}
	}
}

// The kernel is the one workload that never stops itself.
func TestTheKernelIsClassifiedAsKernel(t *testing.T) {
	out, err := Render(sampleConfig())
	if err != nil {
		t.Fatal(err)
	}
	dep := ofKind(t, out, "Deployment")[0]
	for _, path := range [][]string{
		{"metadata", "labels"},
		{"spec", "template", "metadata", "labels"},
	} {
		labels := at(t, dep, path...).(map[string]any)
		if labels["farcast.sofmon.com/tier"] != "kernel" {
			t.Errorf("%v tier = %v, want kernel", path, labels["farcast.sofmon.com/tier"])
		}
	}
}

// One RoleBinding per metered namespace: the kernel reads pods where FarCast
// owns the namespace and nowhere else.
func TestOneRoleBindingPerMeteredNamespace(t *testing.T) {
	c := sampleConfig()
	c.Meter = []string{"farcast-system", "farcast-apps"}
	out, err := Render(c)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, rb := range ofKind(t, out, "RoleBinding") {
		if at(t, rb, "roleRef", "kind") != "ClusterRole" {
			continue
		}
		seen[at(t, rb, "metadata", "namespace").(string)] = true
	}
	for _, ns := range c.Meter {
		if !seen[ns] {
			t.Errorf("no RoleBinding in %q; the kernel cannot read pods there", ns)
		}
	}
	if len(seen) != 2 {
		t.Errorf("bound in %d namespaces, want exactly the 2 metered ones", len(seen))
	}
	// The arguments must agree with the grants, or the kernel asks for
	// namespaces it cannot read and reports a permissions error as a cost.
	if !strings.Contains(string(out), "--namespaces=farcast-system,farcast-apps") {
		t.Error("the metered namespaces argument does not match the RoleBindings")
	}
}

func TestTheCostLimitReachesTheContainer(t *testing.T) {
	c := sampleConfig()
	c.CostLimit = 73.5
	c.CostCurrency = "EUR"
	c.CostPeriod = "monthly"
	out, err := Render(c)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"--cost-limit=73.5", "--cost-currency=EUR", "--cost-period=monthly", "--instance=p41"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("missing argument %q", want)
		}
	}
}

// Applying this binding is what makes an application visible to the cost
// meter at all. It lives in TechnoCore's package rather than the translator
// that creates application namespaces: a translator writing its own version
// would be a second copy of the kernel's permission model, free to drift from
// the ClusterRole it references.
func TestRenderNamespaceBindingGrantsTheKernelInOneNamespace(t *testing.T) {
	out, err := RenderNamespaceBinding("demo", "", "")
	if err != nil {
		t.Fatal(err)
	}
	docs := docs(t, out)
	if len(docs) != 1 {
		t.Fatalf("rendered %d documents, want exactly one RoleBinding", len(docs))
	}
	rb := docs[0]
	if k, _ := rb["kind"].(string); k != "RoleBinding" {
		t.Fatalf("kind = %v, want RoleBinding — a ClusterRoleBinding would grant the whole cluster", k)
	}
	if got := at(t, rb, "metadata", "namespace"); got != "demo" {
		t.Errorf("bound in %v, want demo", got)
	}
	if got := at(t, rb, "roleRef", "kind"); got != "ClusterRole" {
		t.Errorf("roleRef kind = %v, want ClusterRole (the rule set)", got)
	}
	if got := at(t, rb, "roleRef", "name"); got != DefaultName {
		t.Errorf("roleRef name = %v, want %q", got, DefaultName)
	}
	subjects := at(t, rb, "subjects").([]any)
	s0 := subjects[0].(map[string]any)
	if s0["name"] != DefaultName || s0["namespace"] != DefaultNamespace {
		t.Errorf("subject = %v, want the kernel's ServiceAccount in %q", s0, DefaultNamespace)
	}
}

func TestRenderNamespaceBindingNeedsANamespace(t *testing.T) {
	if _, err := RenderNamespaceBinding("", "", ""); err == nil {
		t.Fatal("expected an error without a namespace")
	}
}

// The binding names the ClusterRole the workload renders. If the two spellings
// ever diverge the binding references a role that does not exist, and the
// kernel is refused in every application namespace.
func TestTheBindingReferencesTheClusterRoleTheWorkloadRenders(t *testing.T) {
	workload, err := Render(sampleConfig())
	if err != nil {
		t.Fatal(err)
	}
	cr := ofKind(t, workload, "ClusterRole")[0]
	roleName := at(t, cr, "metadata", "name")

	out, err := RenderNamespaceBinding("demo", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if got := at(t, docs(t, out)[0], "roleRef", "name"); got != roleName {
		t.Errorf("the binding references ClusterRole %v; the workload renders %v", got, roleName)
	}
}

// The kernel reads two Services to see whether the instance pays for a load
// balancer: FatLine's tunnel and the visitors' entrance (ADR 0026 decision
// 10). GET only, pinned by name, in its own namespace's Role. Nothing else in
// the stream may name Services: list would show every Service there, and the
// ClusterRole reaches every application's namespace.
func TestTheKernelMayGetTheTwoCarriersAndNothingElseAboutServices(t *testing.T) {
	out, err := Render(sampleConfig())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, kind := range []string{"Role", "ClusterRole"} {
		for _, doc := range ofKind(t, out, kind) {
			for _, r := range at(t, doc, "rules").([]any) {
				rule := r.(map[string]any)
				resources := fmt.Sprint(rule["resources"])
				if !strings.Contains(resources, "services") {
					continue
				}
				got = append(got, fmt.Sprintf("%s %v %v", kind, rule["verbs"], rule["resourceNames"]))
			}
		}
	}
	want := []string{"Role [get] [" + kernel.CarrierService + "]", "Role [get] [" + kernel.EntranceName + "]"}
	if !slices.Equal(got, want) {
		t.Errorf("the rules about Services are %q; want exactly %q", got, want)
	}
	if carrierService != kernel.CarrierService || kernel.CarrierService != fldeploy.DefaultName || kernel.CarrierNamespace != fldeploy.DefaultNamespace {
		t.Errorf("the carrier's name is not the one FatLine deploys: %q, %q, %q/%q", carrierService, kernel.CarrierService, fldeploy.DefaultNamespace, fldeploy.DefaultName)
	}
}

// The route record says what is open to the internet, and the month's budget
// (ADR 0026 decision 10). The kernel obeys it, so the one rule that names it
// lets it read it, and neither change nor list it: a kernel that could change
// it could raise its own budget. That holds once the operator has written the
// record. Before, the unnamed create (TestTheLedgerRoleIsPinnedToItsOwnConfigMap)
// lets the kernel make an object of that name, as Kubernetes pins no create to a
// name; the cli's TestTheKernelCanMakeTheRouteRecordOnlyBeforeTheOperator shows
// it.
func TestTheKernelReadsTheRouteRecordAndNeverWritesIt(t *testing.T) {
	out, err := Render(sampleConfig())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, kind := range []string{"Role", "ClusterRole"} {
		for _, doc := range ofKind(t, out, kind) {
			for _, r := range at(t, doc, "rules").([]any) {
				rule := r.(map[string]any)
				if strings.Contains(fmt.Sprint(rule["resourceNames"]), "farcast-routes") {
					got = append(got, fmt.Sprintf("%s %v %v %v", kind, at(t, doc, "metadata", "namespace"), rule["resources"], rule["verbs"]))
				}
			}
		}
	}
	if want := []string{"Role " + routes.Namespace + " [configmaps] [get]"}; !slices.Equal(got, want) {
		t.Errorf("the rules about the route record are %q; want exactly %q", got, want)
	}
	if routes.ConfigMapName != "farcast-routes" || routes.Namespace != DefaultNamespace {
		t.Errorf("the route record is %s/%s; the kernel is granted farcast-routes in %s", routes.Namespace, routes.ConfigMapName, DefaultNamespace)
	}
}

// The kernel's account may read no Secret, in any namespace. The keys that are in
// the cluster are in Secrets, its own one too: that one is mounted into its Pod,
// and a mount is no right of its account (ADR 0026 decision 10). A rule that
// names "*" would grant them as well.
func TestNoRuleOfTheKernelsGrantsASecret(t *testing.T) {
	c := sampleConfig()
	c.Meter, c.Adapt = []string{"farcast-system", "farcast-apps"}, true
	workload, err := Render(c)
	if err != nil {
		t.Fatal(err)
	}
	binding, err := RenderNamespaceBinding("farcast-apps", "", "")
	if err != nil {
		t.Fatal(err)
	}
	walked := map[string]int{}
	for _, out := range [][]byte{workload, binding} {
		for _, kind := range []string{"Role", "ClusterRole"} {
			for _, doc := range ofKind(t, out, kind) {
				for _, r := range at(t, doc, "rules").([]any) {
					walked[kind]++
					rule := r.(map[string]any)
					resources, ok := rule["resources"].([]any)
					if !ok || len(resources) == 0 {
						t.Errorf("%s %v has a rule with no resources: %v", kind, at(t, doc, "metadata", "name"), rule)
					}
					for _, res := range resources {
						if name, _, _ := strings.Cut(fmt.Sprint(res), "/"); name == "secrets" || name == "*" {
							t.Errorf("%s %v grants %v on %v", kind, at(t, doc, "metadata", "name"), rule["verbs"], res)
						}
					}
				}
			}
		}
	}
	if walked["Role"] == 0 || walked["ClusterRole"] == 0 {
		t.Errorf("walked %v rules; want some of each kind", walked)
	}
}

// Every right is applied before the kernel that needs it (ADR 0026 decision
// 10). An apply sends the documents in order and stops at the first failure,
// and a kernel that may not read the entrance's Service counts a second load
// balancer as there, about $18 a month, on an instance that publishes nothing.
func TestTheRightsAreAppliedBeforeTheKernel(t *testing.T) {
	c := sampleConfig()
	c.Meter = []string{"farcast-system", "farcast-apps"}
	out, err := Render(c)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	deployment := -1
	for i, d := range docs(t, out) {
		kind := at(t, d, "kind").(string)
		kinds = append(kinds, kind)
		if kind == "Deployment" {
			deployment = i
		}
	}
	if deployment != len(kinds)-1 {
		t.Errorf("the stream is %q; want the Deployment last, after every right it needs", kinds)
	}
	for _, kind := range []string{"ServiceAccount", "ClusterRole", "RoleBinding", "Role"} {
		if !slices.Contains(kinds, kind) {
			t.Errorf("the stream is %q, without a %s", kinds, kind)
		}
	}
}

// The kernel holds one key, for its talk with the visitors' entrance (ADR 0026
// decision 10), as an optional Secret volume: an instance that never published
// has no such Secret and its kernel must start, and one that publishes later
// gets it with no new kernel deploy. The whole directory is mounted, never a
// subPath, or keys that change never arrive. It is the one volume.
func TestTheKernelMountsItsOneKeyFromAnOptionalSecret(t *testing.T) {
	out, err := Render(sampleConfig())
	if err != nil {
		t.Fatal(err)
	}
	if n := len(ofKind(t, out, "Secret")); n != 0 {
		t.Errorf("the stream holds %d Secrets; the key is 'publish add''s to make", n)
	}
	spec := at(t, ofKind(t, out, "Deployment")[0], "spec", "template", "spec").(map[string]any)
	volumes := spec["volumes"].([]any)
	if len(volumes) != 1 {
		t.Fatalf("the kernel has %d volumes, want its key's alone: %v", len(volumes), volumes)
	}
	volume := volumes[0].(map[string]any)
	secret := at(t, volume, "secret").(map[string]any)
	if secret["secretName"] != "technocore-concourse" || ConcourseSecretName != "technocore-concourse" || secret["optional"] != true {
		t.Errorf("the volume is %v; want the Secret technocore-concourse, optional", volume)
	}
	// 0440 and the kernel's own group: root's alone could not be read, and
	// nobody else has to read a key.
	if got := fmt.Sprint(secret["defaultMode"], " ", at(t, spec, "securityContext", "fsGroup")); got != "288 65532" {
		t.Errorf("defaultMode and fsGroup are %s; want 288 (0440) and 65532", got)
	}
	container := spec["containers"].([]any)[0].(map[string]any)
	mounts := container["volumeMounts"].([]any)
	if len(mounts) != 1 {
		t.Fatalf("the kernel has %d mounts, want one: %v", len(mounts), mounts)
	}
	mount := mounts[0].(map[string]any)
	if mount["name"] != volume["name"] || mount["mountPath"] != kernel.LeaseKeysDir || mount["readOnly"] != true {
		t.Errorf("the mount is %v; want the key's volume, read-only, at %s", mount, kernel.LeaseKeysDir)
	}
	if _, ok := mount["subPath"]; ok {
		t.Error("the key is mounted with a subPath, which never sees a changed Secret")
	}
}

// containerArgs is the kernel container's argument list, as rendered.
func containerArgs(t *testing.T, c Config) []string {
	t.Helper()
	out, err := Render(c)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	var args []string
	in := false
	for _, line := range strings.Split(string(out), "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed == "args:":
			in = true
		case in && strings.HasPrefix(trimmed, "- "):
			args = append(args, strings.TrimPrefix(trimmed, "- "))
		case in && strings.HasPrefix(trimmed, "#"):
		case in:
			in = false
		}
	}
	return args
}

// ADR 0016 decision 3: adapting is off unless asked, and visible as an
// argument when it is on. The cooldown means something only with it, and the
// interval only when it is not the default.
func TestRenderAdaptCooldownAndIntervalArguments(t *testing.T) {
	has := func(args []string, prefix string) bool {
		for _, a := range args {
			if strings.HasPrefix(a, prefix) {
				return true
			}
		}
		return false
	}
	off := containerArgs(t, sampleConfig())
	if has(off, "--adapt") || has(off, "--interval") {
		t.Errorf("defaults rendered %v; want neither --adapt nor --interval", off)
	}

	c := sampleConfig()
	c.Adapt, c.AdaptCooldown, c.Interval = true, 2*time.Minute, 10*time.Second
	on := containerArgs(t, c)
	for _, want := range []string{"--adapt", "--adapt-cooldown=2m0s", "--interval=10s"} {
		if !slices.Contains(on, want) {
			t.Errorf("args %v lack %s", on, want)
		}
	}

	c.Adapt = false
	if args := containerArgs(t, c); has(args, "--adapt") || !slices.Contains(args, "--interval=10s") {
		t.Errorf("adapt off rendered %v; want the interval and no adapt argument at all", args)
	}

	for _, bad := range []Config{
		func() Config { c := sampleConfig(); c.Interval = 4 * time.Second; return c }(),
		func() Config { c := sampleConfig(); c.Interval = 6 * time.Minute; return c }(),
		func() Config { c := sampleConfig(); c.Adapt, c.AdaptCooldown = true, 30*time.Second; return c }(),
		func() Config { c := sampleConfig(); c.Interval = -time.Second; return c }(),
	} {
		if _, err := Render(bad); err == nil {
			t.Errorf("rendered interval %s, cooldown %s; want it refused", bad.Interval, bad.AdaptCooldown)
		}
	}
}
