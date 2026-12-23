package kernel

import (
	"context"
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/sofmon/farcast/technocore/cost"
	"github.com/sofmon/farcast/technocore/kube"
	"github.com/sofmon/farcast/technocore/pricing"
	"github.com/sofmon/farcast/technocore/tier"
)

const (
	gpuDeploy = "allthing-casual"
	system    = "farcast-system"
)

// l4 is what one L4 on its smallest machine costs an hour.
var l4, _ = pricing.AcceleratedPodHourlyUSD(pricing.ClassL4, 1, 3500, 12*1024, false)

// gpuPod is one of AllThing's inference Pods, on a machine unless node is "".
func gpuPod(uid, node string, created time.Time) kube.Pod {
	p := pod(gpuDeploy+"-"+uid, system, gpuDeploy, tier.Elective, kube.PodRunning, "3500m", "12Gi")
	p.Metadata.UID = uid
	p.Metadata.CreationTimestamp = created
	p.Metadata.Labels[kube.AcceleratorLabel] = pricing.ClassL4
	p.Spec.NodeName = node
	p.Spec.NodeSelector = map[string]string{kube.AcceleratorSelector: pricing.ClassL4}
	p.Spec.Containers[0].Resources.Limits.Extended = map[string]string{"nvidia.com/gpu": "1"}
	return p
}

// gpuDeployment is the Deployment that claims it, with a bound unless it is "".
func gpuDeployment(replicas int, bound string) kube.Deployment {
	d := deployment(gpuDeploy, system, gpuDeploy, tier.Elective, replicas)
	if bound != "" {
		d.Metadata.Annotations = map[string]string{LongestWindowAnnotation: bound}
	}
	return d
}

// withGPU is an instance with FatLine, one application, and the GPU Deployment.
func withGPU(d kube.Deployment, pods ...kube.Pod) *fakeCluster {
	return &fakeCluster{
		byNS: map[string][]kube.Pod{
			system: append([]kube.Pod{pod("fatline-1", system, "fatline", tier.System, kube.PodRunning, "100m", "128Mi")}, pods...),
			"apps": {pod("web-1", "apps", "web", tier.App, kube.PodRunning, "4", "16Gi")},
		},
		depsNS: map[string][]kube.Deployment{
			system: {deployment("fatline", system, "fatline", tier.System, 1), d},
			"apps": {deployment("web", "apps", "web", tier.App, 1)},
		},
	}
}

func tick(t *testing.T, r *Reconciler, at time.Time) Report {
	t.Helper()
	rep, err := r.Reconcile(context.Background(), at)
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func nearly(t *testing.T, got, want float64, what string) {
	t.Helper()
	if math.Abs(got-want) > 1e-6 {
		t.Errorf("%s = %.6f, want %.6f", what, got, want)
	}
}

// A GPU Pod costs its whole machine once it is on one, and nothing while it
// waits: there is no machine to bill.
func TestAGPUPodCostsItsMachineAndNothingWhileItWaits(t *testing.T) {
	f := withGPU(gpuDeployment(1, "2h"), gpuPod("a", "", start))
	r := reconciler(t, f, system, "apps")
	rep := tick(t, r, start)
	if rep.RateWindowsUSD != 0 || rep.Starts != 0 {
		t.Errorf("a Pod with no machine burns %.4f and was charged %d starts", rep.RateWindowsUSD, rep.Starts)
	}
	f.byNS[system][1] = gpuPod("a", "node-1", start)
	rep = tick(t, r, start.Add(30*time.Second))
	nearly(t, rep.RateWindowsUSD, l4, "the window's rate")
	if rep.UnknownGPUs != 0 {
		t.Errorf("UnknownGPUs = %d for an L4", rep.UnknownGPUs)
	}
}

// Whatever a Pod says about its GPU that this kernel cannot price costs the
// dearest machine it knows, and is counted.
func TestAGPUThisKernelCannotPriceIsBilledAsTheDearestAndCounted(t *testing.T) {
	dearest, known := pricing.AcceleratedPodHourlyUSD("something-else", 1, 100, 128, false)
	if known {
		t.Fatal("test setup")
	}
	for name, change := range map[string]func(*kube.Pod){
		"an unknown class": func(p *kube.Pod) {
			p.Spec.NodeSelector[kube.AcceleratorSelector] = "nvidia-h200"
			p.Metadata.Labels[kube.AcceleratorLabel] = "nvidia-h200"
		},
		"a label that disagrees": func(p *kube.Pod) { p.Metadata.Labels[kube.AcceleratorLabel] = "nvidia-h200" },
		"no label":               func(p *kube.Pod) { delete(p.Metadata.Labels, kube.AcceleratorLabel) },
		"no node selector":       func(p *kube.Pod) { p.Spec.NodeSelector = nil },
		"a GPU and nothing else": func(p *kube.Pod) {
			p.Spec.NodeSelector = nil
			delete(p.Metadata.Labels, kube.AcceleratorLabel)
		},
	} {
		p := gpuPod("a", "node-1", start)
		change(&p)
		rep := tick(t, reconciler(t, withGPU(gpuDeployment(1, ""), p), system, "apps"), start)
		if rep.UnknownGPUs != 1 {
			t.Errorf("%s: UnknownGPUs = %d, want 1", name, rep.UnknownGPUs)
		}
		nearly(t, rep.RateWindowsUSD, dearest, name)
	}
}

func TestASpotGPUIsBilledAtTheSpotPrice(t *testing.T) {
	p := gpuPod("a", "node-1", start)
	p.Spec.NodeSelector[kube.SpotSelector] = "true"
	want, _ := pricing.AcceleratedPodHourlyUSD(pricing.ClassL4, 1, 3500, 12*1024, true)
	rep := tick(t, reconciler(t, withGPU(gpuDeployment(1, ""), p), system, "apps"), start)
	nearly(t, rep.RateWindowsUSD, want, "Spot")
	if want >= l4 {
		t.Fatal("test setup: Spot is not cheaper")
	}
}

// Each GPU Pod is charged once for its machine's boot and removal, however
// often it is seen, across a restart, and across the end of the month.
func TestAStartIsChargedOncePerPod(t *testing.T) {
	charge := l4 * pricing.StartCharge.Hours()
	f := withGPU(gpuDeployment(1, "2h"), gpuPod("a", "node-1", start))
	r := reconciler(t, f, system, "apps")
	at := stop.Add(-time.Hour)
	r.Period = cost.PeriodMonthly
	rep := tick(t, r, at)
	if rep.Starts != 1 {
		t.Fatalf("Starts = %d on the first sight of a machine", rep.Starts)
	}
	nearly(t, rep.StartsUSD, charge, "one start")
	nearly(t, r.Ledger.Windows(), charge, "what the window cost, before any time was billed")
	nearly(t, r.Ledger.ByApp()[AppKey(system, gpuDeploy)], charge, "the application's share")

	rep = tick(t, r, at.Add(30*time.Second))
	if rep.Starts != 0 {
		t.Error("the same Pod was charged twice")
	}
	nearly(t, r.Ledger.Windows(), charge+l4*30/3600, "the start and thirty seconds")

	// A restart remembers both the charge and the Pod.
	store := &fakeConfigMaps{}
	if err := r.Save(context.Background(), &ConfigMapStore{Client: store}); err != nil {
		t.Fatal(err)
	}
	r2 := reconciler(t, f, system, "apps")
	r2.Period = cost.PeriodMonthly
	if ok, err := r2.Restore(context.Background(), &ConfigMapStore{Client: store}); err != nil || !ok {
		t.Fatalf("restore: %v %v", ok, err)
	}
	nearly(t, r2.Ledger.Windows(), r.Ledger.Windows(), "the windows' figure after a restart")
	if rep := tick(t, r2, at.Add(time.Minute)); rep.Starts != 0 {
		t.Error("a restarted kernel charged the same Pod again")
	}
	// The month turns while the window is up.
	if rep := tick(t, r2, stop.Add(time.Minute)); !rep.Rolled || rep.Starts != 0 {
		t.Errorf("rolled %v, starts %d; the new month charged a start that was paid", rep.Rolled, rep.Starts)
	}
	// Another Pod is another machine.
	f.byNS[system][1] = gpuPod("b", "node-2", stop)
	if rep := tick(t, r2, stop.Add(2*time.Minute)); rep.Starts != 1 {
		t.Errorf("Starts = %d for a second Pod, want 1", rep.Starts)
	}
	if len(r2.Started) != 1 {
		t.Errorf("Started = %v; the Pod that has gone should be forgotten", r2.Started)
	}
}

// An ordinary Pod has no start charge: Autopilot bills it by its requests from
// the moment it is admitted, and no machine is started for it alone.
func TestOnlyAGPUPodIsChargedForAStart(t *testing.T) {
	rep := tick(t, reconciler(t, mixedInstance(), "farcast-system", "farcast-apps"), start)
	if rep.Starts != 0 || rep.StartsUSD != 0 {
		t.Errorf("charged %d starts, %.4f", rep.Starts, rep.StartsUSD)
	}
}

// A window's rate is not a month's. The projection leaves it out; an always-on
// model is what the instance burns, and stays in.
func TestAWindowIsOutsideTheProjectionAndAnAlwaysOnModelInsideIt(t *testing.T) {
	project := func(bound string) (Report, *Reconciler) {
		r := reconciler(t, withGPU(gpuDeployment(1, bound), gpuPod("a", "node-1", start)), system, "apps")
		r.Limit = 400
		tick(t, r, start)
		return tick(t, r, start.Add(time.Hour)), r
	}
	hours := stop.Sub(start.Add(time.Hour)).Hours()

	rep, r := project("2h")
	rest := rep.RateHourlyUSD - l4
	nearly(t, rep.RateWindowsUSD, l4, "the window's rate")
	nearly(t, rep.RateStandingUSD, rest, "the rest")
	nearly(t, rep.Assessment.Projected, rep.Assessment.Total+rest*hours, "the projection")
	if rep.Assessment.ProjectedOver {
		t.Error("a window that will close was projected over the month")
	}
	if r.Observed.RateHourlyUSD != rep.RateHourlyUSD || r.Observed.Windows != rep.RateWindowsUSD {
		t.Errorf("published %v and %v per hour; want the whole rate and the window's part", r.Observed.RateHourlyUSD, r.Observed.Windows)
	}
	nearly(t, r.Ledger.Windows(), l4*(1+pricing.StartCharge.Hours()), "window spending")
	if rep.Assessment.Total < r.Ledger.Windows() {
		t.Error("window spending is not in the total the limit is held to")
	}

	rep, r = project(AlwaysOn)
	if rep.RateWindowsUSD != 0 || r.Ledger.Windows() != 0 {
		t.Errorf("an always-on model counted as a window: %.4f/h, %.4f spent", rep.RateWindowsUSD, r.Ledger.Windows())
	}
	nearly(t, rep.Assessment.Projected, rep.Assessment.Total+rep.RateHourlyUSD*hours, "the projection with an always-on model")
	if !rep.Assessment.ProjectedOver {
		t.Error("an always-on L4 costs $589 a month and was not projected over a $400 limit")
	}
}

// At the limit the GPU goes first, though the application costs less.
func TestAShutdownStopsElectiveWorkBeforeAnyApplication(t *testing.T) {
	for _, bound := range []string{"2h", AlwaysOn} {
		f := withGPU(gpuDeployment(1, bound), gpuPod("a", "node-1", start))
		// An application that costs more than the GPU, which would otherwise be first.
		f.byNS["apps"][0] = pod("web-1", "apps", "web", tier.App, kube.PodRunning, "40", "64Gi")
		r, rep := overLimit(t, f, system, "apps")
		if _, err := r.Shutdown(context.Background(), rep, start.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		if len(f.scaled) != 2 || f.scaled[0] != system+"/"+gpuDeploy+"=0" || f.scaled[1] != "apps/web=0" {
			t.Errorf("bound %s: scaled %v; want the GPU and then the application", bound, f.scaled)
		}
		if r.Stops[len(r.Stops)-1].Reason != StopReasonCostGuard {
			t.Errorf("reason = %q", r.Stops[len(r.Stops)-1].Reason)
		}
	}
}

func TestTheLongestWindowAnnotationFailsToTwoHours(t *testing.T) {
	for v, want := range map[string]time.Duration{
		"": 2 * time.Hour, "45m": 45 * time.Minute, "3h": 3 * time.Hour,
		"forever": 2 * time.Hour, "-1h": 2 * time.Hour, "0": 2 * time.Hour, "None": 2 * time.Hour, "2": 2 * time.Hour,
	} {
		if got, always := longestWindow(map[string]string{LongestWindowAnnotation: v}); always || got != want {
			t.Errorf("%q = %s (always %v), want %s", v, got, always, want)
		}
	}
	if _, always := longestWindow(map[string]string{LongestWindowAnnotation: AlwaysOn}); !always {
		t.Error("none is not read as always on")
	}
}

// The bound that holds when the gateway does not. It needs no limit reached,
// it writes one zero, and it is recorded for what it is.
func TestAWindowThatOutlivesItsBoundIsStopped(t *testing.T) {
	f := withGPU(gpuDeployment(1, "1h"), gpuPod("a", "node-1", start))
	r := reconciler(t, f, system, "apps")
	r.Limit = 1e6
	tick(t, r, start)
	if rep := tick(t, r, start.Add(59*time.Minute)); len(rep.Overdue) != 0 {
		t.Fatalf("overdue after 59 minutes of an hour: %+v", rep.Overdue)
	}
	rep := tick(t, r, start.Add(time.Hour))
	if len(rep.Overdue) != 1 {
		t.Fatalf("Overdue = %+v after an hour", rep.Overdue)
	}
	res := r.StopOverdue(context.Background(), rep, rep.At)
	if len(f.scaled) != 1 || f.scaled[0] != system+"/"+gpuDeploy+"=0" || !res.Recorded {
		t.Fatalf("scaled %v, recorded %v; want the GPU alone, at zero", f.scaled, res.Recorded)
	}
	if len(r.Stops) != 1 || r.Stops[0].Reason != StopReasonLongestWindow {
		t.Errorf("Stops = %+v", r.Stops)
	}
	// The next window is a new one, and the record blocks nothing.
	f.depsNS[system][1] = gpuDeployment(0, "1h")
	f.byNS[system] = f.byNS[system][:1]
	tick(t, r, start.Add(61*time.Minute))
	if len(r.Up) != 0 {
		t.Errorf("Up = %+v at zero replicas", r.Up)
	}
	f.depsNS[system][1] = gpuDeployment(1, "1h")
	rep = tick(t, r, start.Add(90*time.Minute))
	if len(rep.Overdue) != 0 || len(r.Stops) != 0 {
		t.Errorf("a new window: overdue %+v, stops %+v", rep.Overdue, r.Stops)
	}
}

// An always-on model has no bound but the limit, and an application none at
// all, whatever its annotations say.
func TestOnlyABoundedElectiveDeploymentIsEverOverdue(t *testing.T) {
	f := withGPU(gpuDeployment(1, AlwaysOn), gpuPod("a", "node-1", start))
	f.depsNS["apps"][0].Metadata.Annotations = map[string]string{LongestWindowAnnotation: "1m"}
	r := reconciler(t, f, system, "apps")
	r.Limit = 1e6
	tick(t, r, start)
	if rep := tick(t, r, start.Add(200*time.Hour)); len(rep.Overdue) != 0 {
		t.Errorf("Overdue = %+v", rep.Overdue)
	}
}

// Neither a restart nor a kernel that was down when the window opened starts
// the count again.
func TestTheBoundIsCountedAcrossARestart(t *testing.T) {
	f := withGPU(gpuDeployment(1, "2h"), gpuPod("a", "node-1", start))
	r := reconciler(t, f, system, "apps")
	tick(t, r, start)
	store := &fakeConfigMaps{}
	if err := r.Save(context.Background(), &ConfigMapStore{Client: store}); err != nil {
		t.Fatal(err)
	}
	r2 := reconciler(t, f, system, "apps")
	if _, err := r2.Restore(context.Background(), &ConfigMapStore{Client: store}); err != nil {
		t.Fatal(err)
	}
	if rep := tick(t, r2, start.Add(2*time.Hour)); len(rep.Overdue) != 1 {
		t.Error("a restarted kernel forgot how long the window had been up")
	}
	// No checkpoint at all: the Pod's age says it.
	if rep := tick(t, reconciler(t, f, system, "apps"), start.Add(2*time.Hour)); len(rep.Overdue) != 1 {
		t.Error("a kernel with no checkpoint gave a two-hour-old window two hours more")
	}
}

// A namespace that cannot be read says nothing about what is in it, so its
// records are kept, and the window is overdue when it is seen again.
func TestAnUnreadableNamespaceKeepsTheWindowsRecords(t *testing.T) {
	f := withGPU(gpuDeployment(1, "2h"), gpuPod("a", "node-1", start))
	r := reconciler(t, f, system, "apps")
	tick(t, r, start)
	f.nsErr = map[string]error{system: kube.ErrForbidden}
	tick(t, r, start.Add(time.Hour))
	if len(r.Up) != 1 || len(r.Started) != 1 {
		t.Fatalf("Up %v, Started %v after an unreadable tick", r.Up, r.Started)
	}
	f.nsErr = nil
	rep := tick(t, r, start.Add(2*time.Hour))
	if len(rep.Overdue) != 1 || rep.Starts != 0 {
		t.Errorf("Overdue %+v, Starts %d", rep.Overdue, rep.Starts)
	}
	f.nsErr = map[string]error{system: kube.ErrForbidden}
	r.Namespaces = []string{"apps"}
	tick(t, r, start.Add(3*time.Hour))
	if r.Up != nil || r.Started != nil {
		t.Errorf("Up %v, Started %v for a namespace no longer metered", r.Up, r.Started)
	}
}

// What the kernel publishes on every tick, in the words and names AllThing
// reads. A change here is a change to a document another binary parses.
func TestTheStatusSaysWhatAWindowNeedsToKnow(t *testing.T) {
	f := withGPU(gpuDeployment(1, "1h"), gpuPod("a", "node-1", start))
	r := reconciler(t, f, system, "apps")
	r.Limit = 100
	tick(t, r, start)
	at := start.Add(time.Hour)
	rep := tick(t, r, at)
	r.StopOverdue(context.Background(), rep, at)
	st := r.Status(rep, true)

	if st.Version != 1 || !st.At.Equal(at) || st.IntervalSeconds != 30 || st.Level != "ok" || !st.Enforcing || st.Incomplete {
		t.Errorf("status = %+v", st)
	}
	nearly(t, st.SpentUSD, rep.Assessment.Total, "spent")
	nearly(t, st.RateUSD-st.WindowsUSD, rep.RateStandingUSD, "everything else's rate")
	nearly(t, st.WindowsSpentUSD, r.Ledger.Windows(), "window spending")
	nearly(t, st.StandingUSD, rep.RateStandingUSD+pricing.ClusterHourlyUSD, "an hour to come")
	nearly(t, st.UncountedUSD, pricing.ClusterHourlyUSD*at.Sub(start).Hours(), "the cluster fee, none of it billed yet")
	if len(st.Stopped) != 1 || st.Stopped[0].Reason != StopReasonLongestWindow {
		t.Errorf("Stopped = %+v; want what this tick stopped", st.Stopped)
	}

	store := &fakeConfigMaps{}
	if err := (ConfigMapStatus{Client: store}).SaveStatus(context.Background(), st); err != nil {
		t.Fatal(err)
	}
	if len(store.saves) != 1 || store.saves[0].Metadata.Name != "technocore-status" || store.saves[0].Metadata.ResourceVersion != "" {
		t.Fatalf("saved %+v", store.saves)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(store.saves[0].Data[StatusKey()]), &doc); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"version", "at", "interval_seconds", "level", "enforcing", "incomplete", "period_start", "period_end",
		"limit_usd", "spent_usd", "rate_usd_per_hour", "windows_usd_per_hour", "windows_spent_usd", "uncounted_usd", "standing_usd_per_hour",
		"projected_over", "at_floor", "stopped"} {
		if _, ok := doc[k]; !ok {
			t.Errorf("the document has no %q", k)
		}
		delete(doc, k)
	}
	if len(doc) != 0 {
		t.Errorf("the document also holds %v; name it here, and decide what its reader does with it", doc)
	}
}

// A tick that could not see everything says so: what it published is too low.
func TestAnIncompleteTickSaysSoInTheStatus(t *testing.T) {
	f := withGPU(gpuDeployment(0, "2h"))
	f.nsErr = map[string]error{"apps": kube.ErrForbidden}
	r := reconciler(t, f, system, "apps")
	if st := r.Status(tick(t, r, start), false); !st.Incomplete || st.Enforcing || st.Stopped == nil {
		t.Errorf("status = %+v", st)
	}
}
