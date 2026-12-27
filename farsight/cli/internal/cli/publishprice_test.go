package cli

import (
	"context"
	"errors"
	"maps"
	"math"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/farsight/cli/internal/cluster"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/planck/translate"
	"github.com/sofmon/farcast/technocore/cost"
	"github.com/sofmon/farcast/technocore/kernel"
	tkube "github.com/sofmon/farcast/technocore/kube"
	"github.com/sofmon/farcast/technocore/pricing"
)

// The two prices that ADR 0026 names under Cost.
func TestPublicPartsPrices(t *testing.T) {
	f := publicFloor()
	want := map[string]string{floorEntrance: "2.24", floorRenewer: "1.85"}
	if len(f.Items) != len(want) {
		t.Fatalf("the public side has the lines %+v", f.Items)
	}
	for _, it := range f.Items {
		if got := amount(int64(math.Round(it.MonthlyUSD * 100))); got != want[it.Name] {
			t.Errorf("%s costs %s a month, want %s", it.Name, got, want[it.Name])
		}
	}
}

func TestPublicSum(t *testing.T) {
	sum := func(standing float64, budgetCents int64, limit float64) publicSum {
		return publicSum{standing: instanceFloor{Total: standing}, budgetCents: budgetCents, limit: limit}
	}
	for _, tc := range []struct {
		name string
		s    publicSum
		fits bool
	}{
		{"exactly 90%", sum(80, 1000, 100), true},
		{"a cent more", sum(80, 1001, 100), false},
		{"less than a cent more", sum(80.001, 1000, 100), false},
		{"amounts that have no exact form", sum(77.42375+2.2425+1.8478, 1000, (77.42375+2.2425+1.8478+10)/0.9), true},
		{"the standing cost alone is over", sum(95, 0, 100), false},
	} {
		if got := tc.s.fits(); got != tc.fits {
			t.Errorf("%s: fits = %v, want %v", tc.name, got, tc.fits)
		}
	}

	// What the refusal names is right to the cent, in both directions.
	for _, standing := range []float64{20, 81.51405, 77.42375 + 9.8421, 90.0001, 123.456789} {
		for _, budget := range []int64{1, 999, 1000, 12345} {
			s := sum(standing, budget, 100)
			at, below := s, s
			at.limit = s.smallestLimit()
			below.limit = at.limit - 0.01
			if !at.fits() || below.fits() {
				t.Errorf("standing %v and %d cents: the smallest limit is not %v", standing, budget, at.limit)
			}
			most := s.largestBudget()
			if most == 0 {
				if s.budgetCents = 1; s.fits() {
					t.Errorf("standing %v: a budget fits, and none is named", standing)
				}
				continue
			}
			if s.budgetCents = most; !s.fits() {
				t.Errorf("standing %v: the largest budget %d does not fit", standing, most)
			}
			if s.budgetCents++; s.fits() {
				t.Errorf("standing %v: %d fits too, and %d is named the largest", standing, s.budgetCents, most)
			}
		}
	}

	parts := sum(80, 1000, 100).parts()
	if last := parts.Items[len(parts.Items)-1]; last.Name != floorPublicData || last.MonthlyUSD != 10 || parts.Total != 90 {
		t.Errorf("the parts are %+v", parts)
	}
}

// The share is TechnoCore's: at it, and not below, the kernel closes the site.
func TestPublicShareIsWhereTheKernelClosesTheSite(t *testing.T) {
	const limit = 100.0
	now := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
	level := func(total float64) cost.Level { return cost.Assess(total, limit, 0, now, now.Add(time.Hour)).Level }
	if !level(limit * publicShare).ClosesPublic() {
		t.Errorf("at %v of the limit the kernel does not close the site", publicShare)
	}
	if level(limit*publicShare - 0.01).ClosesPublic() {
		t.Errorf("the kernel closes the site below %v of the limit", publicShare)
	}
}

// listed are the workloads of each namespace; an error stands for one that
// cannot be read. Any other namespace does not exist, and the reader has no right
// there.
type listed map[string]any

func (l listed) Namespaces(context.Context) ([]string, error) {
	return slices.Collect(maps.Keys(l)), nil
}

func (l listed) Workloads(_ context.Context, namespace string) ([]cluster.Workload, error) {
	switch v := l[namespace].(type) {
	case error:
		return nil, v
	case []cluster.Workload:
		return v, nil
	}
	return nil, noRight()
}

// noRight is the API server's no to somebody without the right to list.
func noRight() error {
	return &kube.APIError{Status: kube.Status{Status: tkube.Status{Code: http.StatusForbidden, Message: "deployments.apps is forbidden"}}, KubernetesStatus: true}
}

func TestStandingWithPublic(t *testing.T) {
	workload := func(kind, name string, copies int, sizes ...cluster.Requests) cluster.Workload {
		w := cluster.Workload{Kind: kind, Namespace: "web", Name: name, Desired: copies}
		for _, s := range sizes {
			w.Containers = append(w.Containers, cluster.WorkloadContainer{Name: name, Requests: s})
		}
		return w
	}
	small, big := cluster.Requests{CPUMilli: 50, MemMiB: 64}, cluster.Requests{CPUMilli: 1000, MemMiB: 2048}
	meta := &config.InstanceMetadata{Name: "atlas"}
	base := floorFull(meta).Total + publicFloor().Total
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }
	ctx := context.Background()

	web := listed{"web": []cluster.Workload{
		workload("Deployment", "site", 3, big),      // the one that is deployed anew
		workload("Deployment", "api", 2, small),     // runs
		workload("Deployment", "nightly", 0, small), // stopped
		workload("StatefulSet", "site", 1, small),   // of the same name, and another kind
	}}
	f, err := standingWithPublic(ctx, web, meta, []string{"web"}, "web/site", kube.Reader)
	if err != nil {
		t.Fatal(err)
	}
	one := pricing.PodMonthlyUSD(50, 64)
	if want := base + appMonthlyUSD(true) + 2*one + one + one; !near(f.Total, want) {
		t.Errorf("standing %v, want %v, of %+v", f.Total, want, f.Items)
	}
	var stopped bool
	for _, it := range f.Items {
		stopped = stopped || it.Name == "web/nightly" && strings.Contains(it.Why, "stopped")
	}
	if !stopped {
		t.Errorf("no line says that a stopped application is counted: %+v", f.Items)
	}

	// A command that deploys nothing counts every application as it runs. A
	// namespace that was deleted since has none.
	f, err = standingWithPublic(ctx, web, meta, []string{"gone", "web"}, "", kube.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if want := base + 3*pricing.PodMonthlyUSD(1000, 2048) + 4*one; !near(f.Total, want) {
		t.Errorf("standing %v, want %v", f.Total, want)
	}

	for name, l := range map[string]listed{
		"a namespace that cannot be read":         {"web": errors.New("refused")},
		"an application that asks for no memory":  {"web": []cluster.Workload{workload("Deployment", "api", 1, cluster.Requests{CPUMilli: 50})}},
		"a stopped one that asks for nothing":     {"web": []cluster.Workload{workload("Deployment", "api", 0, cluster.Requests{})}},
		"one whose containers cannot be read out": {"web": []cluster.Workload{workload("Deployment", "api", 1)}},
	} {
		if f, err := standingWithPublic(ctx, l, meta, []string{"web"}, "", kube.Reader); err == nil || f.Total != 0 || !strings.Contains(err.Error(), "web") {
			t.Errorf("%s: %v, %v", name, f.Total, err)
		}
	}
}

// A namespace that this machine does not record as metered: 'reader grant'
// would bind nothing there, so the refusal names what does.
func TestStandingNamesWhatGivesTheRight(t *testing.T) {
	meta := &config.InstanceMetadata{Name: "atlas"}
	l := listed{"web": noRight()}
	_, err := standingWithPublic(context.Background(), l, meta, []string{"web"}, "", kube.Reader)
	if err == nil || !strings.Contains(err.Error(), "farcast kernel meter atlas web") {
		t.Errorf("in a namespace that is not metered: %v", err)
	}
	meta.Kernel = &config.Kernel{Namespaces: []string{"web"}}
	_, err = standingWithPublic(context.Background(), l, meta, []string{"web"}, "", kube.Reader)
	if err == nil || !strings.Contains(err.Error(), "farcast reader grant atlas") {
		t.Errorf("in one that is metered: %v", err)
	}
	if _, err := standingWithPublic(context.Background(), l, meta, []string{"web"}, "", kube.Writer); err == nil || strings.Contains(err.Error(), "grant") {
		t.Errorf("as the writer: %v", err)
	}
}

func TestMeteredNamespacesOfTheSum(t *testing.T) {
	meta := &config.InstanceMetadata{
		Kernel:      &config.Kernel{Namespaces: []string{"farcast-system", "apps", "web"}},
		Deployments: map[string]config.Deployment{"board": {}},
	}
	got := meteredWith(meta, []string{"serve", "--namespaces=farcast-system, old"}, []string{"web", "calls"})
	if want := []string{"apps", "board", "calls", "old", "web"}; !slices.Equal(got, want) {
		t.Errorf("counted are %v, want %v", got, want)
	}
	if got := meteredWith(&config.InstanceMetadata{}, nil, nil); len(got) != 0 {
		t.Errorf("an instance with no application counts %v", got)
	}
}

// valueOf answers one ConfigMap read.
type valueOf struct {
	raw   string
	found bool
	err   error
}

func (v valueOf) ConfigMapValue(_ context.Context, namespace, name, key string) (string, bool, error) {
	if namespace != "farcast-system" || name != kernel.DefaultNamespacesName || key != kernel.NamespacesKey() {
		return "", false, errors.New("another object was asked for: " + name)
	}
	return v.raw, v.found, v.err
}

func TestKernelNamespaces(t *testing.T) {
	doc, err := kernel.MarshalNamespaces([]string{"web", "board"})
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		in   valueOf
		want []string
		bad  bool
	}{
		"the list":                 {in: valueOf{raw: string(doc), found: true}, want: []string{"web", "board"}},
		"no object":                {in: valueOf{}},
		"an object without a list": {in: valueOf{found: true, err: errors.New("no such key")}},
		"refused":                  {in: valueOf{err: errors.New("refused")}, bad: true},
		"damaged":                  {in: valueOf{raw: "{", found: true}, bad: true},
		"of a later version":       {in: valueOf{raw: `{"version":99,"meter":["web"]}`, found: true}, bad: true},
	} {
		got, err := kernelNamespaces(context.Background(), tc.in)
		if !slices.Equal(got, tc.want) || (err != nil) != tc.bad {
			t.Errorf("%s: %v, %v", name, got, err)
		}
	}
}

func TestLiveWorkload(t *testing.T) {
	origin, err := routes.Origin("atlas", "web", "https://git.example/site.git", "farcast")
	if err != nil {
		t.Fatal(err)
	}
	good := func() cluster.DeploymentState {
		return cluster.DeploymentState{Present: true, PartOf: "farcast-one", Origin: origin,
			Images:   map[string]string{"site": "registry.example/site@sha256:" + strings.Repeat("a", 64)},
			Requests: map[string]cluster.Requests{"site": {CPUMilli: 120, MemMiB: 200}}}
	}
	w, err := liveWorkload("web", "site", good())
	if err != nil {
		t.Fatal(err)
	}
	if w.Namespace != "web" || w.App != "site" || w.Deployment != "farcast-one" || w.Origin != origin || w.CPUMilli != 120 || w.MemMiB != 200 ||
		w.Image != good().Images["site"] || w.Door != nil || w.Replicas != nil {
		t.Errorf("the workload is %+v", w)
	}
	if _, err := translate.RenderWorkload(w); err != nil {
		t.Errorf("it cannot be rendered: %v", err)
	}
	withDoor := good()
	withDoor.Images[translate.DoorContainer] = "registry.example/door@sha256:" + strings.Repeat("b", 64)
	if again, err := liveWorkload("web", "site", withDoor); err != nil || again.Image != w.Image || again.CPUMilli != 120 || again.Door != nil {
		t.Errorf("with a door it is %+v, %v", again, err)
	}

	for name, spoil := range map[string]func(*cluster.DeploymentState){
		"absent":                  func(s *cluster.DeploymentState) { *s = cluster.DeploymentState{} },
		"no container of its own": func(s *cluster.DeploymentState) { s.Images = map[string]string{"other": "x"} },
		"no origin":               func(s *cluster.DeploymentState) { s.Origin = "" },
		"a damaged origin":        func(s *cluster.DeploymentState) { s.Origin = "x" },
		"no deployment":           func(s *cluster.DeploymentState) { s.PartOf = "" },
		"a container beside it":   func(s *cluster.DeploymentState) { s.Images["sidecar"] = "x" },
		"a container before it":   func(s *cluster.DeploymentState) { s.InitContainers = []string{"setup"} },
		"no processor asked for":  func(s *cluster.DeploymentState) { s.Requests["site"] = cluster.Requests{MemMiB: 200} },
		"no memory asked for":     func(s *cluster.DeploymentState) { s.Requests["site"] = cluster.Requests{CPUMilli: 120} },
	} {
		s := good()
		spoil(&s)
		if w, err := liveWorkload("web", "site", s); err == nil || w.App != "" || !strings.Contains(err.Error(), "web/site") || !strings.Contains(err.Error(), "farcast run") {
			t.Errorf("%s: %+v, %v", name, w, err)
		}
	}

	for name, tc := range map[string]struct {
		copies *int32
		want   bool
	}{"no number": {nil, false}, "none": {new(int32), true}} {
		s := good()
		s.Replicas = tc.copies
		if got := stoppedApplication(s); got != tc.want {
			t.Errorf("%s: stopped = %v", name, got)
		}
	}
}
