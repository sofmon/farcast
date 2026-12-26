package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/technocore/cost"
	"github.com/sofmon/farcast/technocore/kernel"
	"github.com/sofmon/farcast/technocore/kube"
	"github.com/sofmon/farcast/technocore/tier"
)

// publicCluster is stopCluster's application and a visitors' entrance beside it.
type publicCluster struct{ stopCluster }

func (c *publicCluster) ListPods(ctx context.Context, ns, sel string) ([]kube.Pod, error) {
	if ns != kernel.DefaultNamespace {
		return c.stopCluster.ListPods(ctx, ns, sel)
	}
	if c.entranceStopped() {
		return nil, nil
	}
	return []kube.Pod{{
		Metadata: kube.ObjectMeta{Name: kernel.EntranceName + "-1", Namespace: ns, UID: "a", Labels: map[string]string{
			"app.kubernetes.io/name": kernel.EntranceName, tier.Label: string(tier.Public)}},
		Status: kube.PodStatus{Phase: kube.PodRunning, PodIP: "10.4.0.9"},
	}}, nil
}

func (c *publicCluster) entranceStopped() bool {
	return slices.Contains(c.scaled, "farcast-system/"+kernel.EntranceName+"=0")
}

func (c *publicCluster) ListDeployments(ctx context.Context, ns, sel string) ([]kube.Deployment, error) {
	if ns != kernel.DefaultNamespace {
		return c.stopCluster.ListDeployments(ctx, ns, sel)
	}
	n := 1
	if c.entranceStopped() {
		n = 0
	}
	return []kube.Deployment{{
		Metadata: kube.ObjectMeta{Name: kernel.EntranceName, Namespace: ns, Labels: map[string]string{tier.Label: string(tier.Public)}},
		Spec: kube.DeploymentSpec{Replicas: &n,
			Selector: &kube.LabelSelector{MatchLabels: map[string]string{"app.kubernetes.io/name": kernel.EntranceName}}},
	}}, nil
}

// noRecord is an instance whose route record is not there.
type noRecord struct{}

func (noRecord) GetConfigMap(context.Context, string, string) (*kube.ConfigMap, error) {
	return nil, kube.ErrNotFound
}

type bill []cost.Confirmation

func (b bill) Load(context.Context) ([]cost.Confirmation, error) { return b, nil }

type publicFixture struct {
	*supervisor
	c     *publicCluster
	store *ledgerStore
	log   *bytes.Buffer
	now   time.Time
}

func newPublicFixture(t *testing.T, enforce bool, b ...cost.Confirmation) *publicFixture {
	t.Helper()
	from := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	ledger, err := cost.NewLedger(from, from.AddDate(0, 1, 0))
	if err != nil {
		t.Fatal(err)
	}
	f := &publicFixture{c: &publicCluster{}, store: &ledgerStore{o: &order{}}, log: &bytes.Buffer{}, now: from.AddDate(0, 0, 3)}
	r := &kernel.Reconciler{Cluster: f.c, Namespaces: []string{kernel.DefaultNamespace, "apps"}, Ledger: ledger, Limit: 100,
		Interval: 30 * time.Second, Confirmations: bill(b)}
	f.supervisor = &supervisor{log: slog.New(slog.NewTextHandler(f.log, nil)), reconciler: r, store: f.store,
		profiles: &profileStore{o: f.store.o}, enforce: enforce, checkpointEvery: 24 * time.Hour}
	r.Public = &kernel.PublicSide{Records: noRecord{}, Keys: t.TempDir(), Save: f.saveForPublic}
	return f
}

func (f *publicFixture) look(t *testing.T) kernel.Report {
	t.Helper()
	f.now = f.now.Add(30 * time.Second)
	rep, err := f.reconciler.Reconcile(context.Background(), f.now)
	if err != nil {
		t.Fatal(err)
	}
	f.observe(rep, nil)
	return rep
}

var firstDay = cost.Confirmation{Start: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), End: time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)}

// A bill over the limit because of strangers closes the public side. The
// operator's application goes on running (ADR 0026 decision 10).
func TestAFloodOnTheBillStopsThePublicSideAlone(t *testing.T) {
	b := firstDay
	b.USD, b.PublicUSD = 210, 200
	f := newPublicFixture(t, true, b)
	for range 3 {
		if rep := f.look(t); !rep.Assessment.Level.Acts() || rep.AppsAssessment.Level.Acts() {
			t.Fatalf("setup: %v and %v", rep.Assessment.Level, rep.AppsAssessment.Level)
		}
	}
	if !slices.Equal(f.c.scaled, []string{"farcast-system/" + kernel.EntranceName + "=0"}) {
		t.Errorf("scaled %v", f.c.scaled)
	}
	log := f.log.String()
	if strings.Count(log, "stopped the public side") != 1 || strings.Contains(log, "stopped to contain cost") || strings.Contains(log, "level=ERROR") {
		t.Errorf("the log says:\n%s", log)
	}
	if strings.Count(log, "no application is stopped for that") != 1 || !strings.Contains(log, "take the public load balancer away") {
		t.Errorf("the log does not say once that the total is over and why nothing else stops:\n%s", log)
	}
}

// A kernel that crashes right after a look must come back knowing why the
// entrance is stopped, and that the site is closed. So both are written in the
// look that made them, and not on the schedule. The first look here writes that
// one.
func TestAStopOfThePublicSideIsWrittenInItsOwnLook(t *testing.T) {
	b := firstDay
	b.USD, b.PublicUSD = 210, 200
	for _, enforce := range []bool{true, false} {
		f := newPublicFixture(t, enforce)
		f.reconciler.Public.Records = aRoute(t)
		f.look(t)
		if last := f.newest(t); len(last.Stops) != 0 || last.Public.Reason != "" {
			t.Fatalf("setup: %+v and %+v", last.Stops, last.Public)
		}
		n := len(f.store.cps)
		f.reconciler.Confirmations = bill{b}
		f.look(t)
		last := f.newest(t)
		if len(f.store.cps) == n || last.Public.Reason != kernel.StopReasonPublicLimit {
			t.Errorf("enforce %v: the state of the site is not in the checkpoint: %+v", enforce, last.Public)
		}
		if enforce && (len(last.Stops) != 1 || last.Stops[0].Reason != kernel.StopReasonPublicLimit) {
			t.Errorf("the stop is not in the checkpoint: %+v", last.Stops)
		}
		n = len(f.store.cps)
		if f.look(t); len(f.store.cps) != n {
			t.Errorf("enforce %v: a look at which nothing changed wrote a checkpoint", enforce)
		}
	}

	// Without a route nothing about the site changes, and the stop alone has to be
	// enough.
	f := newPublicFixture(t, true)
	f.look(t)
	f.reconciler.Confirmations = bill{b}
	f.look(t)
	if last := f.newest(t); len(last.Stops) != 1 {
		t.Errorf("without a route the stop is not in the checkpoint: %+v", last.Stops)
	}
}

func (f *publicFixture) newest(t *testing.T) kernel.Checkpoint {
	t.Helper()
	if len(f.store.cps) == 0 {
		t.Fatal("no checkpoint was written")
	}
	return f.store.cps[len(f.store.cps)-1]
}

// oneRoute is the route record of an instance that publishes one application.
type oneRoute struct {
	raw   string
	reads int
}

func aRoute(t *testing.T) *oneRoute {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	door, err := routes.EncodeDoorKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	origin, err := routes.Origin("p41", "site", "https://example.org/a/site", "")
	if err != nil {
		t.Fatal(err)
	}
	d := &routes.Document{
		Version: routes.Version, Revision: 1, Since: "2026-11-01",
		Budget:      routes.Budget{MonthlyUSDCents: 1000, Raised: 1},
		Speed:       routes.Speed{TotalMbps: 10},
		DoorImage:   "example.org/door@sha256:" + strings.Repeat("a", 64),
		ACMEAccount: "https://dv.acme-v02.test-api.pki.goog/account/1",
		Address:     "203.0.113.7", AddressName: "farcast-p41-abcd", EntranceKey: door,
		Routes: []routes.Route{{Hostname: "www.site.example", Protocol: routes.ProtocolHTTPS, Port: routes.PortHTTPS,
			OpenedIn: routes.OpenedInPod,
			Paths:    []routes.Path{{Path: "/", Namespace: "site", Application: "web", Origin: origin, DoorKey: door, Kind: routes.KindPages}}}},
	}
	raw, err := d.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	return &oneRoute{raw: string(raw)}
}

func (o *oneRoute) GetConfigMap(_ context.Context, ns, name string) (*kube.ConfigMap, error) {
	if ns != routes.Namespace || name != routes.ConfigMapName {
		return nil, kube.ErrNotFound
	}
	o.reads++
	return &kube.ConfigMap{Data: map[string]string{routes.Key: o.raw}}, nil
}

// What main starts looks at the public side, and can write a checkpoint before
// it gives a lease. Without this nothing published is ever served or stopped.
func TestTheKernelIsStartedWithThePublicSide(t *testing.T) {
	f := newPublicFixture(t, true)
	f.reconciler.Public = nil
	record := aRoute(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // one look, and then the end
	if err := f.run(ctx, record); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if record.reads != 1 || f.reconciler.Observed.Public == nil || f.reconciler.Observed.Public.State != "open" {
		t.Errorf("the record was read %d times, and the kernel publishes %+v", record.reads, f.reconciler.Observed.Public)
	}
	n := len(f.store.cps)
	if err := f.reconciler.Public.Save(context.Background()); err != nil || len(f.store.cps) != n+1 {
		t.Errorf("the write before a grant: %v, %d checkpoints after %d", err, len(f.store.cps), n)
	}
}

// The log has the numbers behind a stop, and why a Service could not be read.
func TestTheLogSaysWhy(t *testing.T) {
	f := newPublicFixture(t, true)
	f.observePublic(context.Background(), kernel.Report{
		Public:        &kernel.PublicObservation{State: "closed", Reason: kernel.StopReasonPublicMeter, StopSentBytes: 7654321, StopAllowedBytes: 1234567},
		PublicCarrier: kernel.CarrierUnobserved, PublicCarrierErr: "no right to read it",
	})
	for _, want := range []string{"sent_bytes=7654321", "allowed_bytes=1234567", "sent more than TechnoCore allowed", "no right to read it"} {
		if !strings.Contains(f.log.String(), want) {
			t.Errorf("the log does not say %q:\n%s", want, f.log)
		}
	}
}

// Over the limit for real: the public side first, then the application, and each
// for its own reason.
func TestThePublicSideStopsBeforeTheApplications(t *testing.T) {
	b := firstDay
	b.USD = 210
	f := newPublicFixture(t, true, b)
	f.look(t)
	if !slices.Equal(f.c.scaled, []string{"farcast-system/" + kernel.EntranceName + "=0", "apps/web=0"}) {
		t.Errorf("scaled %v", f.c.scaled)
	}
	for _, s := range f.reconciler.Stops {
		want := kernel.StopReasonCostGuard
		if s.Deployment == kernel.EntranceName {
			want = kernel.StopReasonPublicLimit
		}
		if s.Reason != want {
			t.Errorf("%s stopped because %q", s.Deployment, s.Reason)
		}
	}
}

func TestWithoutEnforcementThePublicSideIsOnlyReported(t *testing.T) {
	b := firstDay
	b.USD, b.PublicUSD = 210, 200
	f := newPublicFixture(t, false, b)
	for range 5 {
		f.look(t)
	}
	const line = "the public side must stop but enforcement is off"
	if len(f.c.scaled) != 0 || strings.Count(f.log.String(), line) != 1 {
		t.Errorf("scaled %v, and the log says:\n%s", f.c.scaled, f.log)
	}
	// It is said again when it begins again.
	f.reconciler.Confirmations, f.reconciler.Limit = nil, 10_000
	f.look(t)
	f.reconciler.Limit = 100
	if f.look(t); strings.Count(f.log.String(), line) != 2 {
		t.Errorf("the second time:\n%s", f.log)
	}
}

// A state that stays is one line in the log, and not one at every look.
func TestThePublicSideIsLoggedWhenItChanges(t *testing.T) {
	f := newPublicFixture(t, true)
	for range 5 {
		f.look(t)
	}
	if n := strings.Count(f.log.String(), "no usable set of keys"); n != 1 {
		t.Errorf("the missing keys are logged %d times:\n%s", n, f.log)
	}

	f = newPublicFixture(t, true)
	f.reconciler.Confirmations = brokenBill{}
	for range 5 {
		f.look(t)
	}
	if n := strings.Count(f.log.String(), "the provider's figures are not all in use"); n != 1 {
		t.Errorf("the unusable figures are logged %d times:\n%s", n, f.log)
	}
}

type brokenBill struct{}

func (brokenBill) Load(context.Context) ([]cost.Confirmation, error) { return nil, errors.New("away") }

// A grant follows this write, and only when it succeeded.
func TestTheWriteBeforeAGrantReportsItsFailure(t *testing.T) {
	f := newPublicFixture(t, true)
	f.store.fail = 1
	f.unsaved = true
	if err := f.saveForPublic(context.Background()); err == nil || !f.unsaved {
		t.Error("a write that failed was reported as done")
	}
	if err := f.saveForPublic(context.Background()); err != nil || f.unsaved || len(f.store.cps) != 1 {
		t.Errorf("%v, unsaved %v, %d checkpoints", err, f.unsaved, len(f.store.cps))
	}
}
