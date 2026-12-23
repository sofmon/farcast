package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/technocore/cost"
	"github.com/sofmon/farcast/technocore/kernel"
	"github.com/sofmon/farcast/technocore/kube"
	"github.com/sofmon/farcast/technocore/tier"
	"github.com/sofmon/farcast/technocore/usage"
)

// A value outside the bounds is refused before the kernel reaches for the
// cluster: these run outside one, so getting as far as the in-cluster client
// would fail with something else entirely.
func TestServeRefusesAnIntervalOrCooldownOutsideTheBounds(t *testing.T) {
	base := []string{"serve", "--instance=x", "--cost-limit=1"}
	for flag, value := range map[string]string{
		"--interval":       "1s",
		"--adapt-cooldown": "10s",
	} {
		err := run(append(base, flag+"="+value))
		if err == nil || !strings.Contains(err.Error(), flag) {
			t.Errorf("%s=%s = %v; want a refusal naming the flag", flag, value, err)
		}
	}
	if err := run(append(base, "--interval=-1s")); err == nil || !strings.Contains(err.Error(), "negative") {
		t.Errorf("a negative interval = %v; want it refused", err)
	}
}

// A tick where every reading was one the metrics server had not refreshed is
// the dedupe working, and it has to reach the log for anyone to see it.
func TestATickOfUnrefreshedReadingsIsLogged(t *testing.T) {
	var buf bytes.Buffer
	s := &supervisor{
		log:             slog.New(slog.NewTextHandler(&buf, nil)),
		reconciler:      &kernel.Reconciler{},
		checkpointEvery: time.Hour,
		lastCheckpoint:  time.Now(),
	}
	s.observe(kernel.Report{UsageRepeated: 3}, nil)
	if !strings.Contains(buf.String(), "observed usage") || !strings.Contains(buf.String(), "unrefreshed=3") {
		t.Errorf("a tick of unrefreshed readings was not logged:\n%s", buf.String())
	}
}

// stopCluster is one application over its limit: the slice of a cluster a
// supervisor test needs, and nothing else. Once scaled to zero it lists the
// Deployment at zero and its Pod gone, as a cluster would.
type stopCluster struct{ scaled []string }

func (c *stopCluster) stopped() bool { return slices.Contains(c.scaled, "apps/web=0") }

func (c *stopCluster) ListPods(_ context.Context, ns, _ string) ([]kube.Pod, error) {
	if ns != "apps" || c.stopped() {
		return nil, nil
	}
	return []kube.Pod{{
		Metadata: kube.ObjectMeta{Name: "web-1", Namespace: "apps", Labels: map[string]string{
			"app.kubernetes.io/name": "web", tier.Label: string(tier.App)}},
		Spec: kube.PodSpec{Containers: []kube.Container{{Name: "web",
			Resources: kube.ResourceRequirements{Requests: kube.ResourceList{CPU: "1", Memory: "1Gi"}}}}},
		Status: kube.PodStatus{Phase: kube.PodRunning},
	}}, nil
}

func (c *stopCluster) ListDeployments(_ context.Context, ns, _ string) ([]kube.Deployment, error) {
	if ns != "apps" {
		return nil, nil
	}
	one := 1
	if c.stopped() {
		one = 0
	}
	return []kube.Deployment{{
		Metadata: kube.ObjectMeta{Name: "web", Namespace: "apps", Labels: map[string]string{tier.Label: string(tier.App)}},
		Spec: kube.DeploymentSpec{Replicas: &one,
			Selector: &kube.LabelSelector{MatchLabels: map[string]string{"app.kubernetes.io/name": "web"}}},
	}}, nil
}

func (c *stopCluster) ListPodMetrics(context.Context, string, string) ([]kube.PodMetrics, error) {
	return nil, kube.ErrNotFound
}

func (c *stopCluster) Scale(_ context.Context, ns, name string, replicas int) error {
	c.scaled = append(c.scaled, fmt.Sprintf("%s/%s=%d", ns, name, replicas))
	return nil
}

func (c *stopCluster) SetRequests(context.Context, string, string, string, int, int, map[string]string) (int, int, error) {
	return 0, 0, errors.New("not in this test")
}

func (c *stopCluster) GetService(context.Context, string, string) (*kube.Service, error) {
	return nil, kube.ErrNotFound
}

// order records which store was written, in sequence.
type order struct{ writes []string }

type ledgerStore struct {
	o   *order
	cps []kernel.Checkpoint
	// fail is how many of the next writes are refused.
	fail int
}

func (s *ledgerStore) Load(context.Context) (kernel.Checkpoint, bool, error) {
	return kernel.Checkpoint{}, false, nil
}

func (s *ledgerStore) Save(_ context.Context, cp kernel.Checkpoint) error {
	if s.fail > 0 {
		s.fail--
		s.o.writes = append(s.o.writes, "ledger refused")
		return errors.New("the API server is unavailable")
	}
	s.o.writes = append(s.o.writes, "ledger")
	s.cps = append(s.cps, cp)
	return nil
}

type profileStore struct{ o *order }

func (s *profileStore) Load(context.Context) (kernel.Profiles, bool, error) {
	return kernel.Profiles{}, false, nil
}

func (s *profileStore) Save(context.Context, kernel.Profiles) error {
	s.o.writes = append(s.o.writes, "profiles")
	return nil
}

func (s *profileStore) Budget() int { return usage.DefaultBudget }

// A stop is written to the checkpoint on the tick that made it, not on the
// five-minute schedule: a kernel that crashed in between would come back with
// no record of why the application is stopped. The off-schedule write is the
// ledger alone — the profiles hold no record of a stop, and wait for the
// schedule rather than add a second write the provider's audit log dates.
func TestAStopIsCheckpointedAtOnceLedgerFirst(t *testing.T) {
	start := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	ledger, err := cost.NewLedger(start, start.AddDate(0, 1, 0))
	if err != nil {
		t.Fatal(err)
	}
	c := &stopCluster{}
	r := &kernel.Reconciler{Cluster: c, Namespaces: []string{"apps"}, Ledger: ledger, Limit: 0.0001,
		Interval: 30 * time.Second, Usage: usage.New(24)}
	o := &order{}
	store := &ledgerStore{o: o}
	var buf bytes.Buffer
	s := &supervisor{
		log: slog.New(slog.NewTextHandler(&buf, nil)), reconciler: r, store: store, profiles: &profileStore{o: o},
		enforce: true, checkpointEvery: 24 * time.Hour,
	}

	// The first tick bills nothing and takes the scheduled checkpoint.
	rep, err := r.Reconcile(context.Background(), start)
	if err != nil {
		t.Fatal(err)
	}
	s.observe(rep, nil)
	if len(store.cps) != 1 {
		t.Fatalf("the first tick wrote %d checkpoints, want the scheduled one", len(store.cps))
	}

	// An hour later the limit is passed. The schedule says not yet; the stop
	// says now.
	rep, err = r.Reconcile(context.Background(), start.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Assessment.Level.Acts() {
		t.Fatalf("guard: level %v does not act", rep.Assessment.Level)
	}
	s.observe(rep, nil)
	if len(c.scaled) != 1 || c.scaled[0] != "apps/web=0" {
		t.Fatalf("scaled %v", c.scaled)
	}
	if len(store.cps) != 2 {
		t.Fatalf("after the stop, %d checkpoints were written; want the stop saved at once", len(store.cps))
	}
	stops := store.cps[1].Stops
	if len(stops) != 1 || stops[0].Namespace != "apps" || stops[0].Deployment != "web" ||
		stops[0].Reason != kernel.StopReasonCostGuard || !stops[0].At.Equal(start.Add(time.Hour)) {
		t.Errorf("the saved checkpoint holds %+v", stops)
	}
	if !slices.Equal(o.writes, []string{"ledger", "profiles", "ledger"}) {
		t.Errorf("writes went %v; want the scheduled pair, then the ledger alone for the stop", o.writes)
	}
}

// At the floor the log names the levers the kernel records, and the floor
// newly reached is saved at once too.
func TestTheFloorIsLoggedWithItsLeversAndSavedAtOnce(t *testing.T) {
	start := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	ledger, err := cost.NewLedger(start, start.AddDate(0, 1, 0))
	if err != nil {
		t.Fatal(err)
	}
	c := &stopCluster{}
	r := &kernel.Reconciler{Cluster: c, Namespaces: []string{"apps"}, Ledger: ledger, Limit: 0.0001, Interval: 30 * time.Second}
	o := &order{}
	store := &ledgerStore{o: o}
	var buf bytes.Buffer
	s := &supervisor{log: slog.New(slog.NewTextHandler(&buf, nil)), reconciler: r, store: store, enforce: true, checkpointEvery: 24 * time.Hour}
	for i, at := range []time.Duration{0, time.Hour} {
		rep, err := r.Reconcile(context.Background(), start.Add(at))
		if err != nil {
			t.Fatal(err)
		}
		s.observe(rep, nil)
		if i == 1 && len(store.cps) != 2 {
			t.Fatalf("the stop was not saved at once: %d checkpoints", len(store.cps))
		}
	}
	// The next tick finds web at zero and nothing else to stop: the floor.
	rep, err := r.Reconcile(context.Background(), start.Add(2*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	s.observe(rep, nil)
	if len(store.cps) != 3 || store.cps[2].Floor == nil || len(store.cps[2].Stops) != 1 {
		t.Fatalf("the floor was not saved at once: %d checkpoints, last %+v", len(store.cps), store.cps[len(store.cps)-1])
	}
	if !strings.Contains(buf.String(), "at the instance floor") || !strings.Contains(buf.String(), "release the instance") {
		t.Errorf("the floor was not logged with its levers:\n%s", buf.String())
	}
}

// A write of the stop that fails is tried again on the next tick, not left
// for the schedule: the record is what a crash in between would lose. The
// schedule itself is not moved, and the ledger is still written before the
// profiles whenever both are.
func TestARefusedWriteOfAStopIsTriedAgainOnTheNextTick(t *testing.T) {
	start := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	ledger, err := cost.NewLedger(start, start.AddDate(0, 1, 0))
	if err != nil {
		t.Fatal(err)
	}
	c := &stopCluster{}
	r := &kernel.Reconciler{Cluster: c, Namespaces: []string{"apps"}, Ledger: ledger, Limit: 0.0001,
		Interval: 30 * time.Second, Usage: usage.New(24)}
	o := &order{}
	store := &ledgerStore{o: o}
	var buf bytes.Buffer
	s := &supervisor{
		log: slog.New(slog.NewTextHandler(&buf, nil)), reconciler: r, store: store, profiles: &profileStore{o: o},
		enforce: true, checkpointEvery: 24 * time.Hour,
	}
	tick := func(at time.Duration) {
		t.Helper()
		rep, err := r.Reconcile(context.Background(), start.Add(at))
		if err != nil {
			t.Fatal(err)
		}
		s.observe(rep, nil)
	}

	tick(0)
	store.fail = 1
	tick(time.Hour)
	if len(c.scaled) != 1 || len(store.cps) != 1 || !s.unsaved {
		t.Fatalf("scaled %v, %d written, unsaved %v; want the stop made and its write refused", c.scaled, len(store.cps), s.unsaved)
	}

	// Spending is no longer over — a confirmation, a larger limit — so
	// there is no shutdown on this tick and nothing new to record. The
	// refused write is made all the same.
	r.Limit = 1e9
	tick(time.Hour + time.Minute)
	if len(store.cps) != 2 || s.unsaved {
		t.Fatalf("%d written, unsaved %v; want the refused write made on the next tick", len(store.cps), s.unsaved)
	}
	stops := store.cps[1].Stops
	if len(stops) != 1 || stops[0].Deployment != "web" || !stops[0].At.Equal(start.Add(time.Hour)) {
		t.Errorf("the retried checkpoint holds %+v", stops)
	}
	if !slices.Equal(o.writes, []string{"ledger", "profiles", "ledger refused", "ledger"}) {
		t.Errorf("writes went %v", o.writes)
	}

	// Written, it is not written again off the schedule.
	tick(time.Hour + 2*time.Minute)
	if len(o.writes) != 4 {
		t.Errorf("a tick with nothing new wrote again: %v", o.writes)
	}
	if !s.lastCheckpoint.Equal(start) {
		t.Errorf("the schedule moved to %v; a stop's write adds one and moves none", s.lastCheckpoint)
	}
}

// gpuCluster is one AllThing model on a GPU, up since start, in an instance
// far under its limit.
type gpuCluster struct {
	stopCluster
	up time.Time
}

func (c *gpuCluster) running() bool {
	return !slices.Contains(c.scaled, "farcast-system/allthing-casual=0")
}

func (c *gpuCluster) ListPods(_ context.Context, ns, _ string) ([]kube.Pod, error) {
	if ns != "farcast-system" || !c.running() {
		return nil, nil
	}
	return []kube.Pod{{
		Metadata: kube.ObjectMeta{Name: "casual-1", Namespace: ns, UID: "a", CreationTimestamp: c.up, Labels: map[string]string{
			"app.kubernetes.io/name": "allthing-casual", tier.Label: string(tier.Elective), kube.AcceleratorLabel: "nvidia-l4"}},
		Spec: kube.PodSpec{NodeName: "n", NodeSelector: map[string]string{kube.AcceleratorSelector: "nvidia-l4"},
			Containers: []kube.Container{{Name: "vllm", Resources: kube.ResourceRequirements{
				Requests: kube.ResourceList{CPU: "3500m", Memory: "12Gi"},
				Limits:   kube.ResourceList{Extended: map[string]string{"nvidia.com/gpu": "1"}}}}}},
		Status: kube.PodStatus{Phase: kube.PodRunning},
	}}, nil
}

func (c *gpuCluster) ListDeployments(_ context.Context, ns, _ string) ([]kube.Deployment, error) {
	if ns != "farcast-system" {
		return nil, nil
	}
	n := 0
	if c.running() {
		n = 1
	}
	return []kube.Deployment{{
		Metadata: kube.ObjectMeta{Name: "allthing-casual", Namespace: ns, Labels: map[string]string{tier.Label: string(tier.Elective)},
			Annotations: map[string]string{kernel.LongestWindowAnnotation: "1h"}},
		Spec: kube.DeploymentSpec{Replicas: &n,
			Selector: &kube.LabelSelector{MatchLabels: map[string]string{"app.kubernetes.io/name": "allthing-casual"}}},
	}}, nil
}

// statusStore keeps every status written, and refuses them all while fail is
// set.
type statusStore struct {
	o    *order
	all  []kernel.Status
	fail bool
}

func (s *statusStore) SaveStatus(_ context.Context, st kernel.Status) error {
	if s.fail {
		return errors.New("the API server is unavailable")
	}
	s.o.writes = append(s.o.writes, "status")
	s.all = append(s.all, st)
	return nil
}

func gpuSupervisor(t *testing.T, enforce bool) (*supervisor, *gpuCluster, *statusStore, *ledgerStore, *bytes.Buffer) {
	t.Helper()
	ledger, err := cost.NewLedger(gpuStart, gpuStart.AddDate(0, 1, 0))
	if err != nil {
		t.Fatal(err)
	}
	c := &gpuCluster{up: gpuStart}
	o := &order{}
	st, ls, buf := &statusStore{o: o}, &ledgerStore{o: o}, &bytes.Buffer{}
	return &supervisor{
		log: slog.New(slog.NewTextHandler(buf, nil)), store: ls, status: st, enforce: enforce, checkpointEvery: 24 * time.Hour,
		reconciler: &kernel.Reconciler{Cluster: c, Namespaces: []string{"farcast-system"}, Ledger: ledger, Limit: 1000, Interval: 30 * time.Second},
	}, c, st, ls, buf
}

var gpuStart = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

func (s *supervisor) tickAt(t *testing.T, at time.Duration) {
	t.Helper()
	rep, err := s.reconciler.Reconcile(context.Background(), gpuStart.Add(at))
	if err != nil {
		t.Fatal(err)
	}
	s.observe(rep, nil)
}

// The bound holds with the limit nowhere near, the stop is saved at once, and
// the status written on that tick already says it.
func TestAWindowPastItsBoundIsStoppedSavedAndPublished(t *testing.T) {
	s, c, st, ls, buf := gpuSupervisor(t, true)
	s.tickAt(t, 0)
	s.tickAt(t, 30*time.Minute)
	if len(c.scaled) != 0 || len(st.all) != 2 {
		t.Fatalf("half way: scaled %v, %d statuses; want nothing stopped and one status a tick", c.scaled, len(st.all))
	}
	if st.all[1].WindowsUSD <= 0 || st.all[1].Level != "ok" {
		t.Errorf("status = %+v", st.all[1])
	}
	s.tickAt(t, time.Hour)
	if !slices.Equal(c.scaled, []string{"farcast-system/allthing-casual=0"}) {
		t.Fatalf("scaled %v", c.scaled)
	}
	if n := len(ls.cps); n != 2 || len(ls.cps[1].Stops) != 1 || ls.cps[1].Stops[0].Reason != kernel.StopReasonLongestWindow {
		t.Fatalf("the stop was not saved at once: %d checkpoints", n)
	}
	if last := st.all[len(st.all)-1]; len(last.Stopped) != 1 {
		t.Errorf("the status of that tick does not name the stop: %+v", last)
	}
	if got := s.reconciler.Ledger.Windows(); got <= 0 {
		t.Error("the window was never charged")
	}
	if !strings.Contains(buf.String(), "outlived its bound") || !strings.Contains(buf.String(), "starting a GPU machine") {
		t.Errorf("the log says neither the start's charge nor the stop:\n%s", buf.String())
	}
}

func TestAKernelToldToStopNothingLeavesAWindowUp(t *testing.T) {
	s, c, st, _, buf := gpuSupervisor(t, false)
	s.tickAt(t, 0)
	s.tickAt(t, 3*time.Hour)
	if len(c.scaled) != 0 || st.all[1].Enforcing || !strings.Contains(buf.String(), "enforcement is off") {
		t.Errorf("scaled %v, enforcing %v\n%s", c.scaled, st.all[1].Enforcing, buf.String())
	}
}

// Metering does not depend on the status: a refused write is loud, and the
// ledger is written all the same.
func TestAStatusThatCannotBeWrittenStopsNothingElse(t *testing.T) {
	s, _, st, ls, buf := gpuSupervisor(t, true)
	st.fail = true
	s.tickAt(t, 0)
	s.tickAt(t, time.Hour)
	if len(ls.cps) != 2 || len(ls.cps[1].Stops) != 1 {
		t.Errorf("%d checkpoints; want the scheduled one and the stop's", len(ls.cps))
	}
	if !strings.Contains(buf.String(), "status could not be written") {
		t.Errorf("the refusal was not logged:\n%s", buf.String())
	}
}
