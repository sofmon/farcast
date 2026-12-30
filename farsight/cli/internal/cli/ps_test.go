package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/cluster"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/planck/translate"
	tcdeploy "github.com/sofmon/farcast/technocore/deploy"
	"github.com/sofmon/farcast/technocore/pricing"
)

type fakeReader struct {
	deployments map[string][]cluster.Workload
	errs        map[string]error

	configMaps map[string]string
	cmMissing  bool

	logged   string
	logArgs  []any
	logsBody string
}

func (f *fakeReader) Workloads(_ context.Context, ns string) ([]cluster.Workload, error) {
	if err := f.errs[ns]; err != nil {
		return nil, err
	}
	return f.deployments[ns], nil
}

func (f *fakeReader) ConfigMapValue(_ context.Context, ns, name, key string) (string, bool, error) {
	if f.cmMissing {
		return "", false, nil
	}
	data, _, found, _ := f.ConfigMapData(context.Background(), ns, name)
	if v, ok := data[key]; ok || !found {
		return v, found, nil
	}
	return "", true, errors.New("no such key")
}

func (f *fakeReader) ConfigMapData(_ context.Context, ns, name string) (map[string]string, string, bool, error) {
	data := map[string]string{}
	for at, v := range f.configMaps {
		if key, ok := strings.CutPrefix(at, ns+"/"+name+"/"); ok {
			data[key] = v
		}
	}
	return data, "1", len(data) > 0, nil
}

func (f *fakeReader) NewestPod(context.Context, string, string) (time.Time, bool, error) {
	return time.Time{}, false, nil
}

func (f *fakeReader) Logs(_ context.Context, out io.Writer, ns, target string, lines int, follow, previous, door bool) error {
	f.logged = ns + " " + target
	f.logArgs = []any{lines, follow, previous, door}
	_, err := io.WriteString(out, f.logsBody)
	return err
}

func appDeployment(ns, name string, desired, ready int, tier string) cluster.Workload {
	return workloadOf("Deployment", ns, name, desired, ready, tier)
}

func workloadOf(kind, ns, name string, desired, ready int, tier string) cluster.Workload {
	w := cluster.Workload{
		Kind: kind, Namespace: ns, Name: name, Desired: desired, Ready: ready,
		Labels:    map[string]string{"farcast.sofmon.com/tier": tier},
		CreatedAt: time.Now().Add(-3 * time.Hour),
	}
	return withContainers(w, requesting(name, translate.RequestCPUMilli, translate.RequestMemMiB))
}

// requesting is a container of a listed workload, with what it requests.
func requesting(name string, cpuMilli, memMiB int64) cluster.WorkloadContainer {
	return cluster.WorkloadContainer{
		Name: name, Image: "reg.example/app/" + name + "@sha256:" + strings.Repeat("a", 64),
		Requests: cluster.Requests{CPUMilli: cpuMilli, MemMiB: memMiB},
	}
}

// withContainers is w running these containers and no others.
func withContainers(w cluster.Workload, containers ...cluster.WorkloadContainer) cluster.Workload {
	w.Containers, w.Images = containers, nil
	for _, ct := range containers {
		w.Images = append(w.Images, ct.Image)
	}
	return w
}

func meteringInstance(t *testing.T, dir config.Dir, name string, namespaces ...string) *config.InstanceMetadata {
	t.Helper()
	meta := buildableInstance(t, dir, name)
	meta.Kernel = &config.Kernel{Deployed: true, Applied: true, Namespaces: append([]string{tcdeploy.DefaultNamespace}, namespaces...)}
	meta.CostLimit = config.CostLimit{Amount: 100, Currency: "USD", Period: "monthly"}
	if err := dir.SaveInstanceMetadata(name, meta); err != nil {
		t.Fatal(err)
	}
	return meta
}

func TestPsListsApplicationsAndHidesTheInstanceMachinery(t *testing.T) {
	dir := config.Dir(t.TempDir())
	meteringInstance(t, dir, "p43", "my-platform")
	env, out := testEnv(dir, output.ModeHuman)

	f := &fakeReader{deployments: map[string][]cluster.Workload{
		"my-platform":             {appDeployment("my-platform", "api", 1, 1, "app"), appDeployment("my-platform", "web", 2, 2, "app")},
		tcdeploy.DefaultNamespace: {appDeployment(tcdeploy.DefaultNamespace, "fatline", 2, 2, "system")},
	}}
	c := &psCommand{}
	c.newCluster = func(clusterRef) (publicLooker, error) { return f, nil }
	if err := c.Run(context.Background(), env, []string{"p43"}); err != nil {
		t.Fatal(err)
	}
	shown := out.String()
	for _, want := range []string{"api", "web", "1/1", "2/2"} {
		if !strings.Contains(shown, want) {
			t.Errorf("ps does not show %q:\n%s", want, shown)
		}
	}
	if strings.Contains(shown, "fatline") {
		t.Errorf("ps shows instance machinery without --all:\n%s", shown)
	}

	// --all includes it.
	env2, out2 := testEnv(dir, output.ModeHuman)
	c2 := &psCommand{all: true}
	c2.newCluster = func(clusterRef) (publicLooker, error) { return f, nil }
	if err := c2.Run(context.Background(), env2, []string{"p43"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out2.String(), "fatline") {
		t.Errorf("--all does not show instance machinery:\n%s", out2.String())
	}
}

// A stopped application is what a protective shutdown leaves behind, and it
// looks exactly like a broken one unless the listing says which it is.
func TestPsExplainsZeroReplicas(t *testing.T) {
	dir := config.Dir(t.TempDir())
	meteringInstance(t, dir, "p43", "my-platform")
	env, out := testEnv(dir, output.ModeHuman)

	f := &fakeReader{deployments: map[string][]cluster.Workload{
		"my-platform": {appDeployment("my-platform", "api", 0, 0, "app")},
	}}
	c := &psCommand{}
	c.newCluster = func(clusterRef) (publicLooker, error) { return f, nil }
	if err := c.Run(context.Background(), env, []string{"p43"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "0/0") {
		t.Errorf("a stopped application is not shown as stopped:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "protective shutdown") {
		t.Errorf("nothing explains why an application is at zero:\n%s", out.String())
	}
}

// One namespace refusing must not hide the rest — and the listing must say it
// is partial, because the namespace it could not read may hold the answer.
func TestPsSaysWhenItCouldNotSeeEverything(t *testing.T) {
	dir := config.Dir(t.TempDir())
	meteringInstance(t, dir, "p43", "my-platform", "other")
	env, out := testEnv(dir, output.ModeHuman)

	f := &fakeReader{
		deployments: map[string][]cluster.Workload{"my-platform": {appDeployment("my-platform", "api", 1, 1, "app")}},
		errs:        map[string]error{"other": errors.New("forbidden")},
	}
	c := &psCommand{}
	c.newCluster = func(clusterRef) (publicLooker, error) { return f, nil }
	if err := c.Run(context.Background(), env, []string{"p43"}); err != nil {
		t.Fatal(err)
	}
	shown := out.String()
	if !strings.Contains(shown, "api") {
		t.Errorf("one unreadable namespace hid the readable ones:\n%s", shown)
	}
	if !strings.Contains(shown, "partial") {
		t.Errorf("a partial listing does not say so:\n%s", shown)
	}
	// And names which namespace, with the cluster's own reason — "partial"
	// alone tells the operator nothing they can act on.
	for _, want := range []string{"other", "forbidden"} {
		if !strings.Contains(shown, want) {
			t.Errorf("the listing does not say %q could not be read:\n%s", want, shown)
		}
	}
}

// ADR 0023 M2.4, A18-11: a listing in which no namespace could be read is a
// failure, not an empty listing. ps returns the first namespace's error,
// named, so the envelope carries its kind, and prints nothing.
func TestPsFailsWhenNoNamespaceCouldBeRead(t *testing.T) {
	dir := config.Dir(t.TempDir())
	meteringInstance(t, dir, "p43", "my-platform")
	env, out := testEnv(dir, output.ModeJSON)

	first := fmt.Errorf("list farcast-system: %w", kube.ErrUnreachable)
	f := &fakeReader{errs: map[string]error{
		tcdeploy.DefaultNamespace: first,
		"my-platform":             errors.New("list my-platform: refused"),
	}}
	c := &psCommand{}
	c.newCluster = func(clusterRef) (publicLooker, error) { return f, nil }
	err := c.Run(context.Background(), env, []string{"p43"})
	if want := tcdeploy.DefaultNamespace + ": " + first.Error(); err == nil || err.Error() != want {
		t.Fatalf("ps = %v; want %q", err, want)
	}
	if !errors.Is(err, kube.ErrUnreachable) {
		t.Errorf("%v does not carry the first namespace's error", err)
	}
	if out.Len() != 0 {
		t.Errorf("ps printed a listing as well:\n%s", out.String())
	}
}

// FarCast runs both kinds, and the key holder is a StatefulSet. A listing that
// asked only for Deployments showed an instance with no storage in it at all.
//
// Found on the Phase 4.3 walk: `farcast ps --all` said it shows FarCast's own
// components and silently omitted one of them.
func TestPsShowsStatefulSetsAsWellAsDeployments(t *testing.T) {
	dir := config.Dir(t.TempDir())
	meteringInstance(t, dir, "p43")
	env, out := testEnv(dir, output.ModeHuman)

	f := &fakeReader{deployments: map[string][]cluster.Workload{
		tcdeploy.DefaultNamespace: {
			workloadOf("Deployment", tcdeploy.DefaultNamespace, "fatline", 2, 2, "system"),
			workloadOf("StatefulSet", tcdeploy.DefaultNamespace, "datasphered", 2, 2, "system"),
		},
	}}
	c := &psCommand{all: true}
	c.newCluster = func(clusterRef) (publicLooker, error) { return f, nil }
	if err := c.Run(context.Background(), env, []string{"p43"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "datasphered") {
		t.Errorf("the key holder is a StatefulSet and does not appear:\n%s", out.String())
	}
}

// S-SEC-1: every column of ps's human listing the cluster named — a
// workload's namespace and name — and every row it could not read goes
// through terminalText: what would act on the terminal is printed as its Go
// escape, and the rest of the line is unchanged.
func TestPsHumanQuotesTheClustersText(t *testing.T) {
	r := psResult{
		Instance: "p43",
		Apps:     []psApp{{Namespace: "shop\x1b[2J", Name: "api\u202eipa", Ready: 1, Desired: 1, Tier: "app", Age: "3h"}},
		Unreadable: []string{
			"other: kube: GET /apis/apps/v1/namespaces/other/deployments: 403 Forbidden: \x1b]52;c;cGF5bG9hZA==\x07\rnothing to see",
		},
	}
	var b strings.Builder
	if err := r.Human(&b); err != nil {
		t.Fatal(err)
	}
	shown := b.String()
	if !output.Printable(strings.ReplaceAll(shown, "\n", "")) {
		t.Errorf("the listing carries a character that acts on the terminal: %q", shown)
	}
	for _, want := range []string{`"shop\x1b[2J"`, `"api\u202eipa"`, `\x1b]52;c;cGF5bG9hZA==\a\rnothing to see`, "1/1", "app", "3h"} {
		if !strings.Contains(shown, want) {
			t.Errorf("the listing lacks %q:\n%s", want, shown)
		}
	}
	// Text that prints is printed as it is.
	b.Reset()
	r = psResult{Instance: "p43", Apps: []psApp{{Namespace: "shop", Name: "api", Ready: 1, Desired: 1, Tier: "app"}},
		Unreadable: []string{"other: forbidden"}}
	if err := r.Human(&b); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "Could not read other: forbidden\n") || strings.Contains(b.String(), `"`) {
		t.Errorf("printable text was quoted:\n%s", b.String())
	}
}

// psOf runs ps over the workloads of "my-platform" and of farcast-system, and
// returns the JSON result it printed, the same raw, and its human listing.
func psOf(t *testing.T, all bool, apps, system []cluster.Workload) (psResult, string, string) {
	t.Helper()
	dir := config.Dir(t.TempDir())
	meteringInstance(t, dir, "p43", "my-platform")
	f := &fakeReader{deployments: map[string][]cluster.Workload{"my-platform": apps, tcdeploy.DefaultNamespace: system}}
	shown := map[output.Mode]string{}
	for _, mode := range []output.Mode{output.ModeJSON, output.ModeHuman} {
		env, out := testEnv(dir, mode)
		c := &psCommand{all: all}
		c.newCluster = func(clusterRef) (publicLooker, error) { return f, nil }
		if err := c.Run(context.Background(), env, []string{"p43"}); err != nil {
			t.Fatal(err)
		}
		shown[mode] = out.String()
	}
	var res psResult
	if err := json.Unmarshal([]byte(shown[output.ModeJSON]), &res); err != nil {
		t.Fatalf("%v:\n%s", err, shown[output.ModeJSON])
	}
	return res, shown[output.ModeJSON], shown[output.ModeHuman]
}

// sameUSD compares two amounts that were added up in different orders.
func sameUSD(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

// ADR 0026's cost table: a published application costs what its two
// containers request together, so its door adds $1.04 a month and not the
// $3.70 of one more application, nor the price of a Pod of its own.
func TestPsPricesAPodAsTheSumOfItsContainers(t *testing.T) {
	plain := appDeployment("my-platform", "blog", 1, 1, "app")
	published := withContainers(appDeployment("my-platform", "site", 2, 2, "app"),
		requesting("site", 100, 128), requesting(translate.DoorContainer, translate.DoorRequestCPUMilli, translate.DoorRequestMemMiB))

	alone, _, _ := psOf(t, false, []cluster.Workload{plain}, nil)
	if want := pricing.WorkloadMonthlyUSD(1, 100, 128); !sameUSD(alone.MonthlyUSD, want) {
		t.Errorf("one application = $%.4f a month, want $%.4f", alone.MonthlyUSD, want)
	}
	both, raw, human := psOf(t, false, []cluster.Workload{plain, published}, nil)
	if want := pricing.WorkloadMonthlyUSD(1, 100, 128) + pricing.WorkloadMonthlyUSD(2, 125, 192); !sameUSD(both.MonthlyUSD, want) {
		t.Errorf("with a published one of two copies = $%.4f a month, want $%.4f", both.MonthlyUSD, want)
	}
	door := (both.MonthlyUSD-alone.MonthlyUSD)/2 - alone.MonthlyUSD
	if math.Abs(door-1.04) > 0.005 {
		t.Errorf("the app's door adds $%.4f a month to a copy, want ADR 0026's $1.04", door)
	}
	// A whole figure says nothing of being partial.
	if strings.Contains(raw, "partial") || strings.Contains(raw, "unreadable") || strings.Contains(human, "partial") {
		t.Errorf("a whole figure is called partial:\n%s\n%s", raw, human)
	}
}

// Under --all FarCast's own workloads are priced at what each of them
// requests. Until ADR 0026 every one was priced as a standard application.
// Without --all neither their rows nor their cost are there.
func TestPsPricesTheInstanceMachineryAtItsOwnRequests(t *testing.T) {
	apps := []cluster.Workload{appDeployment("my-platform", "api", 1, 1, "app")}
	system := []cluster.Workload{
		withContainers(appDeployment(tcdeploy.DefaultNamespace, "fatline", 2, 2, "system"), requesting("fatline", 250, 256)),
		withContainers(workloadOf("StatefulSet", tcdeploy.DefaultNamespace, "datasphered", 2, 2, "system"), requesting("datasphered", 50, 64)),
	}
	app := pricing.WorkloadMonthlyUSD(1, translate.RequestCPUMilli, translate.RequestMemMiB)
	all, _, _ := psOf(t, true, apps, system)
	if want := app + pricing.WorkloadMonthlyUSD(2, 250, 256) + pricing.WorkloadMonthlyUSD(2, 50, 64); !sameUSD(all.MonthlyUSD, want) {
		t.Errorf("--all = $%.4f a month, want $%.4f", all.MonthlyUSD, want)
	}
	if some, _, _ := psOf(t, false, apps, system); !sameUSD(some.MonthlyUSD, app) {
		t.Errorf("without --all = $%.4f a month, want the application's $%.4f alone", some.MonthlyUSD, app)
	}
}

// A stopped application costs nothing, so a request of it that cannot be read
// makes nothing partial.
func TestPsPricesAStoppedApplicationAtNothing(t *testing.T) {
	bad := requesting("api", 0, 128)
	bad.Unreadable = true
	res, _, human := psOf(t, false, []cluster.Workload{
		appDeployment("my-platform", "web", 0, 0, "app"),
		withContainers(appDeployment("my-platform", "api", 0, 0, "app"), bad),
	}, nil)
	if res.MonthlyUSD != 0 || res.MonthlyPartial || len(res.UnreadableRequests) != 0 {
		t.Errorf("two stopped applications = $%.4f a month, partial %v, unreadable requests %q; want nothing, and whole",
			res.MonthlyUSD, res.MonthlyPartial, res.UnreadableRequests)
	}
	if strings.Contains(human, "partial") {
		t.Errorf("the listing of stopped applications calls its figure partial:\n%s", human)
	}
}

// ADR 0026's P1: a figure that leaves something out says so, in JSON and to a
// person, and names the workload. A request that is not there at all is as
// unknown as one that does not parse: every workload FarCast writes carries
// both, so a 0 is never a container that costs nothing. What could be read is
// counted all the same.
func TestPsSaysWhenItsMonthlyFigureIsPartial(t *testing.T) {
	garbled := requesting(translate.DoorContainer, 0, 64)
	garbled.Unreadable = true
	for _, row := range []struct {
		name       string
		containers []cluster.WorkloadContainer
		read       [2]int // what could be read, in all
	}{
		{"a request that does not parse", []cluster.WorkloadContainer{requesting("site", 400, 512), garbled}, [2]int{400, 576}},
		{"no cpu request", []cluster.WorkloadContainer{requesting("site", 0, 512)}, [2]int{0, 512}},
		{"no memory request", []cluster.WorkloadContainer{requesting("site", 400, 0)}, [2]int{400, 0}},
		{"no containers in the answer", nil, [2]int{0, 0}},
	} {
		t.Run(row.name, func(t *testing.T) {
			res, _, human := psOf(t, false, []cluster.Workload{
				appDeployment("my-platform", "api", 1, 1, "app"),
				withContainers(appDeployment("my-platform", "site", 1, 1, "app"), row.containers...),
			}, nil)
			if !res.MonthlyPartial || !slices.Equal(res.UnreadableRequests, []string{"my-platform/site"}) {
				t.Errorf("partial %v, unreadable requests %q; want it partial for my-platform/site alone", res.MonthlyPartial, res.UnreadableRequests)
			}
			if want := pricing.WorkloadMonthlyUSD(1, 100, 128) + pricing.WorkloadMonthlyUSD(1, row.read[0], row.read[1]); !sameUSD(res.MonthlyUSD, want) {
				t.Errorf("= $%.4f a month, want what could be read, $%.4f", res.MonthlyUSD, want)
			}
			for _, want := range []string{"Could not read all CPU and memory requests of my-platform/site.", "is partial: the real cost may be higher"} {
				if !strings.Contains(human, want) {
					t.Errorf("the listing lacks %q:\n%s", want, human)
				}
			}
		})
	}

	// The name is the cluster's word, so a terminal gets it quoted.
	var b strings.Builder
	if err := (psResult{Instance: "p43", UnreadableRequests: []string{"shop/\x1b[2Japi"}}).Human(&b); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), "\x1b") || !strings.Contains(b.String(), `\x1b[2Japi`) {
		t.Errorf("a workload's name reached the terminal raw: %q", b.String())
	}
}

// A namespace that could not be read is missing from the figure too, so the
// figure is marked partial with the listing.
func TestPsMarksTheFigureWhenANamespaceIsMissing(t *testing.T) {
	dir := config.Dir(t.TempDir())
	meteringInstance(t, dir, "p43", "my-platform", "other")
	env, out := testEnv(dir, output.ModeJSON)
	f := &fakeReader{
		deployments: map[string][]cluster.Workload{"my-platform": {appDeployment("my-platform", "api", 1, 1, "app")}},
		errs:        map[string]error{"other": errors.New("forbidden")},
	}
	c := &psCommand{}
	c.newCluster = func(clusterRef) (publicLooker, error) { return f, nil }
	if err := c.Run(context.Background(), env, []string{"p43"}); err != nil {
		t.Fatal(err)
	}
	var res psResult
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if !res.MonthlyPartial || len(res.UnreadableRequests) != 0 || len(res.Unreadable) != 1 {
		t.Errorf("= %+v; want the figure partial for the namespace that was not read", res)
	}
}
