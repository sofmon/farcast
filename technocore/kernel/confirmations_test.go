package kernel

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/goccy/go-yaml"

	"github.com/sofmon/farcast/technocore/cost"
	"github.com/sofmon/farcast/technocore/kube"
)

func confirmationsCM(t *testing.T, cs ...cost.Confirmation) *fakeConfigMaps {
	t.Helper()
	blob, err := Marshal(cs)
	if err != nil {
		t.Fatal(err)
	}
	return &fakeConfigMaps{cm: &kube.ConfigMap{
		Metadata: kube.ObjectMeta{Name: DefaultConfirmationsName},
		Data:     map[string]string{ConfirmationsKey(): string(blob)},
	}}
}

// The path the operator's machine writes and the kernel reads. It is the whole
// point of the two-signal model: expected enforces, confirmed corrects.
func TestAPushedConfirmationCorrectsTheEstimate(t *testing.T) {
	f := runningApp()
	r := reconciler(t, f, "farcast-apps")
	if _, err := r.Reconcile(context.Background(), start); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Reconcile(context.Background(), start.Add(10*time.Hour)); err != nil {
		t.Fatal(err)
	}
	before := r.Ledger.Accrued()
	if before.HasConfirmation {
		t.Fatal("test setup: nothing should be confirmed yet")
	}

	// The provider says the first five hours cost 20% more than modelled.
	window := r.Ledger.Accrued().Total / 2
	r.Confirmations = &ConfigMapConfirmations{Client: confirmationsCM(t, cost.Confirmation{
		Start: start, End: start.Add(5 * time.Hour), USD: window * 1.2,
	})}

	rep, err := r.Reconcile(context.Background(), start.Add(11*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if rep.ConfirmationsApplied != 1 {
		t.Fatalf("applied %d confirmations, want 1", rep.ConfirmationsApplied)
	}
	if !rep.Accrual.HasConfirmation {
		t.Error("the report does not know it has been confirmed")
	}
	if rep.Accrual.Calibration <= 1 {
		t.Errorf("calibration = %.3f, want the model raised toward the provider's figure", rep.Accrual.Calibration)
	}
	if rep.ConfirmationsRefused != 0 {
		t.Errorf("an in-clamp confirmation was refused")
	}
}

// The same document is read every tick, so re-applying must be a no-op rather
// than an error or a double count.
func TestConfirmationsAreIdempotentAcrossTicks(t *testing.T) {
	f := runningApp()
	r := reconciler(t, f, "farcast-apps")
	r.Confirmations = &ConfigMapConfirmations{Client: confirmationsCM(t, cost.Confirmation{
		Start: start, End: start.Add(2 * time.Hour), USD: 1,
	})}

	for i := range 4 {
		rep, err := r.Reconcile(context.Background(), start.Add(time.Duration(i+1)*time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 && rep.ConfirmationsApplied != 1 {
			t.Fatalf("first tick applied %d, want 1", rep.ConfirmationsApplied)
		}
		if i > 0 && rep.ConfirmationsApplied != 0 {
			t.Fatalf("tick %d re-applied a confirmation it already had", i)
		}
	}
	a := r.Ledger.Accrued()
	if a.Confirmed != 1 {
		t.Errorf("confirmed = %.4f, want 1 — the same window was counted more than once", a.Confirmed)
	}
}

// A confirmation for a period that has rolled away is expected, not a fault:
// the operator's document keeps last month's figures and the kernel is
// accounting for this month.
func TestConfirmationsForAnotherPeriodAreSkippedQuietly(t *testing.T) {
	f := runningApp()
	r := reconciler(t, f, "farcast-apps")
	r.Confirmations = &ConfigMapConfirmations{Client: confirmationsCM(t, cost.Confirmation{
		Start: start.AddDate(0, -1, 0), End: start.AddDate(0, -1, 0).Add(time.Hour), USD: 5,
	})}
	rep, err := r.Reconcile(context.Background(), start)
	if err != nil {
		t.Fatalf("a stale confirmation must not fail the tick: %v", err)
	}
	if rep.ConfirmationsApplied != 0 {
		t.Error("a confirmation outside the period was applied")
	}
	if rep.Accrual.HasConfirmation {
		t.Error("a skipped confirmation must not count as one")
	}
}

// The security property, end to end through the push path: a confirmation the
// operator's machine did not write correctly — or that someone edited in the
// cluster — cannot switch the guard off.
func TestASpoofedConfirmationCannotLoosenTheGuard(t *testing.T) {
	f := runningApp()
	r := reconciler(t, f, "farcast-apps")
	if _, err := r.Reconcile(context.Background(), start); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Reconcile(context.Background(), start.Add(10*time.Hour)); err != nil {
		t.Fatal(err)
	}
	honest := r.Ledger.Accrued().Total

	r.Confirmations = &ConfigMapConfirmations{Client: confirmationsCM(t, cost.Confirmation{
		Start: start, End: start.Add(10 * time.Hour), USD: 0,
	})}
	rep, err := r.Reconcile(context.Background(), start.Add(11*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if rep.ConfirmationsRefused != 1 {
		t.Fatalf("refused %d confirmations, want 1", rep.ConfirmationsRefused)
	}
	if rep.Accrual.Total < honest {
		t.Errorf("total fell from %.4f to %.4f on a zero confirmation", honest, rep.Accrual.Total)
	}
	if len(rep.Accrual.Discrepancies) != 1 {
		t.Error("the refusal was not surfaced as a discrepancy")
	}
}

// An instance whose operator has confirmed nothing runs on expected alone —
// correctly, and visibly.
func TestAnAbsentConfirmationsDocumentIsNotAFailure(t *testing.T) {
	r := reconciler(t, runningApp(), "farcast-apps")
	r.Confirmations = &ConfigMapConfirmations{Client: &fakeConfigMaps{}}
	rep, err := r.Reconcile(context.Background(), start)
	if err != nil {
		t.Fatalf("a missing confirmations document must not fail the tick: %v", err)
	}
	if rep.Accrual.HasConfirmation {
		t.Error("nothing was confirmed")
	}
}

// Figures the kernel cannot use are the operator's to correct, so the report
// says so. They must not stop the metering: until ADR 0026 decision 10 each of
// these failed the tick, and with it every threshold and every stop, for as long
// as the document stayed as it was.
//
// What is published is a fixed text. The document comes from outside.
func TestUnusableConfirmationsNeverStopTheMeter(t *testing.T) {
	good := cost.Confirmation{Start: start, End: start.Add(time.Hour), USD: 0.01}
	negative := cost.Confirmation{Start: start.Add(2 * time.Hour), End: start.Add(3 * time.Hour), USD: -5}
	early := cost.Confirmation{Start: start.Add(4 * time.Hour), End: start.Add(5 * time.Hour), USD: 0.01, EnteredAt: start.Add(48 * time.Hour)}
	tooMuch := cost.Confirmation{Start: start.Add(6 * time.Hour), End: start.Add(7 * time.Hour), USD: 1, PublicUSD: 2}
	body := func(s string) *fakeConfigMaps {
		return &fakeConfigMaps{cm: &kube.ConfigMap{Data: map[string]string{ConfirmationsKey(): s}}}
	}
	for name, tc := range map[string]struct {
		client  *fakeConfigMaps
		applied int
		want    string
	}{
		"not json":                      {body("{{{site.example"), 0, confirmationsDamaged},
		"another version":               {body(`{"version":99,"confirmations":[]}`), 0, confirmationsVersion},
		"the API server is away":        {&fakeConfigMaps{getErr: errors.New("unreachable")}, 0, confirmationsUnread},
		"a negative amount":             {confirmationsCM(t, good, negative), 1, confirmationsUnusable},
		"entered later than now":        {confirmationsCM(t, early, good), 1, confirmationsUnusable},
		"a part larger than the bill":   {confirmationsCM(t, tooMuch, good), 1, confirmationsUnusable},
		"nothing is wrong with it":      {confirmationsCM(t, good), 1, ""},
		"a bill of another time":        {confirmationsCM(t, cost.Confirmation{Start: start.AddDate(0, -1, 0), End: start.AddDate(0, -1, 1), USD: 1}), 0, ""},
		"the same figure entered twice": {confirmationsCM(t, good, good), 1, ""},
	} {
		r := reconciler(t, runningApp(), "farcast-apps")
		r.Confirmations = &ConfigMapConfirmations{Client: tc.client}
		r.Limit = 0.0001
		rep, err := r.Reconcile(context.Background(), start.Add(8*time.Hour))
		if err != nil {
			t.Errorf("%s: the tick failed: %v", name, err)
			continue
		}
		if rep.ConfirmationsApplied != tc.applied || rep.ConfirmationsErr != tc.want || r.Observed.ConfirmationsErr != tc.want {
			t.Errorf("%s: applied %d and said %q, published %q; want %d and %q", name,
				rep.ConfirmationsApplied, rep.ConfirmationsErr, r.Observed.ConfirmationsErr, tc.applied, tc.want)
		}
		rep, err = r.Reconcile(context.Background(), start.Add(9*time.Hour))
		if err != nil || rep.Billed != time.Hour || rep.Accrual.Total <= 0 {
			t.Errorf("%s: the next tick billed %v, total %v, %v", name, rep.Billed, rep.Accrual.Total, err)
		}
		if !rep.AppsAssessment.Level.Acts() {
			t.Errorf("%s: spending is far over the limit and nothing would be stopped", name)
		}
	}
}

// An entry is dated by the clock of the machine it was entered on. One that is a
// little ahead is used once its time has come, and until then it cannot win
// against a correction.
func TestAnEntryFromTheFutureIsUsedWhenItsTimeHasCome(t *testing.T) {
	r := reconciler(t, runningApp(), "farcast-apps")
	r.Confirmations = &ConfigMapConfirmations{Client: confirmationsCM(t,
		cost.Confirmation{Start: start, End: start.Add(time.Hour), USD: 3, EnteredAt: start.Add(2 * time.Hour)})}
	rep, err := r.Reconcile(context.Background(), start.Add(2*time.Hour-time.Second))
	if err != nil || rep.ConfirmationsApplied != 0 || rep.ConfirmationsErr == "" {
		t.Errorf("before its time: applied %d, %q, %v", rep.ConfirmationsApplied, rep.ConfirmationsErr, err)
	}
	rep, err = r.Reconcile(context.Background(), start.Add(2*time.Hour))
	if err != nil || rep.ConfirmationsApplied != 1 || rep.ConfirmationsErr != "" {
		t.Errorf("at its time: applied %d, %q, %v", rep.ConfirmationsApplied, rep.ConfirmationsErr, err)
	}
}

// A kernel that will not start is an instance on which nothing is ever stopped.
// So a stored figure the ledger refuses is left out. It must not get in either:
// the replay through the ledger's own rules is what keeps a tampered checkpoint
// from correcting the model.
func TestARefusedConfirmationInACheckpointIsLeftOut(t *testing.T) {
	first := reconciler(t, runningApp(), "farcast-apps")
	for _, h := range []int{0, 5} {
		if _, err := first.Reconcile(context.Background(), start.Add(time.Duration(h)*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	own := first.Ledger.Accrued().Total
	cp := Checkpoint{Version: CheckpointVersion, Ledger: first.Ledger.Snapshot(), Last: first.Last}
	cp.Ledger.Confirmations = []cost.Confirmation{
		{Start: start, End: start.Add(time.Hour), USD: -100},
		{Start: start.Add(time.Hour), End: start.Add(2 * time.Hour), USD: 7},
		{Start: start.Add(time.Hour), End: start.Add(3 * time.Hour), USD: 0},
	}
	r := reconciler(t, runningApp(), "farcast-apps")
	restored, err := r.Restore(context.Background(), storeOf(cp))
	if err != nil || !restored {
		t.Fatalf("restored %v, %v", restored, err)
	}
	got := r.Ledger.Accrued()
	if kept := r.Ledger.Snapshot().Confirmations; len(kept) != 1 || kept[0].USD != 7 {
		t.Errorf("kept %+v, want the one usable figure", kept)
	}
	if want := 7 + own*4/5; !near(got.Total, want) {
		t.Errorf("the total is %v, want the bill for its hour and the kernel's own figure for the other four, %v", got.Total, want)
	}

	// Anything else that is wrong with the ledger still stops the kernel.
	cp.Ledger.Hourly["1"] = -1
	if _, err := reconciler(t, runningApp(), "farcast-apps").Restore(context.Background(), storeOf(cp)); err == nil {
		t.Error("a ledger with negative spending was restored")
	}
}

// storeOf is a store that holds cp.
func storeOf(cp Checkpoint) CheckpointStore { return fixedStore{cp} }

type fixedStore struct{ cp Checkpoint }

func (s fixedStore) Load(context.Context) (Checkpoint, bool, error) { return s.cp, true, nil }
func (s fixedStore) Save(context.Context, Checkpoint) error         { return errors.New("read only") }

// The operator side writes the document the kernel reads. Two spellings of one
// key is a bug that only shows up in production.
func TestTheDocumentRoundTrips(t *testing.T) {
	cs := []cost.Confirmation{
		{Start: start, End: start.Add(time.Hour), USD: 1.25, AsOf: start.Add(48 * time.Hour)},
		{Start: start.Add(time.Hour), End: start.Add(2 * time.Hour), USD: 2.5},
	}
	blob, err := Marshal(cs)
	if err != nil {
		t.Fatal(err)
	}
	var doc Confirmations
	if err := json.Unmarshal(blob, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Version != ConfirmationsVersion {
		t.Errorf("version = %d, want %d", doc.Version, ConfirmationsVersion)
	}
	if len(doc.Confirmations) != 2 || doc.Confirmations[0].USD != 1.25 {
		t.Fatalf("round trip lost data: %+v", doc.Confirmations)
	}
	if !doc.Confirmations[0].AsOf.Equal(cs[0].AsOf) {
		t.Error("the provider's own as-of timestamp did not survive")
	}
}

// The writer and the reader must agree exactly. This is the one failure mode
// that survives every unit test on either side: the CLI writes a document the
// kernel silently cannot see, and the instance runs on `expected` alone while
// the operator believes it is calibrated.
func TestWhatTheOperatorWritesIsWhatTheKernelReads(t *testing.T) {
	want := []cost.Confirmation{
		{Start: start, End: start.Add(24 * time.Hour), USD: 12.34, AsOf: start.Add(48 * time.Hour)},
		{Start: start.Add(24 * time.Hour), End: start.Add(48 * time.Hour), USD: 11.5},
	}
	manifest, err := RenderConfigMap("farcast-system", DefaultConfirmationsName, want)
	if err != nil {
		t.Fatal(err)
	}

	// Parse the rendered YAML the way the API server would, then feed the
	// resulting object to the reader.
	var cm struct {
		Metadata struct {
			Name, Namespace string
		}
		Data map[string]string
	}
	if err := yaml.Unmarshal(manifest, &cm); err != nil {
		t.Fatalf("the rendered ConfigMap is not valid YAML: %v\n%s", err, manifest)
	}
	if cm.Metadata.Name != DefaultConfirmationsName || cm.Metadata.Namespace != "farcast-system" {
		t.Fatalf("rendered %s/%s", cm.Metadata.Namespace, cm.Metadata.Name)
	}

	src := &ConfigMapConfirmations{Client: &fakeConfigMaps{cm: &kube.ConfigMap{Data: cm.Data}}}
	got, err := src.Load(context.Background())
	if err != nil {
		t.Fatalf("the kernel cannot read what the operator wrote: %v", err)
	}
	if len(got) != len(want) {
		t.Fatalf("read %d confirmations, wrote %d", len(got), len(want))
	}
	for i := range want {
		if !got[i].Start.Equal(want[i].Start) || !got[i].End.Equal(want[i].End) || got[i].USD != want[i].USD {
			t.Errorf("confirmation %d round-tripped as %+v, wrote %+v", i, got[i], want[i])
		}
	}
}

// The empty document that `farcast kernel deploy` creates is the object that the
// operator's figures are written over later, and holds none.
func TestTheEmptyDocumentHoldsNoFigure(t *testing.T) {
	raw, err := EmptyConfigMap()
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := RenderConfigMap("", "", []cost.Confirmation{})
	if err != nil {
		t.Fatal(err)
	}
	var made, later map[string]any
	if err := json.Unmarshal(raw, &made); err != nil {
		t.Fatalf("%v in\n%s", err, raw)
	}
	if err := yaml.Unmarshal(manifest, &later); err != nil {
		t.Fatal(err)
	}
	data := later["data"].(map[string]any)
	data[confirmationsKey] = strings.TrimSuffix(data[confirmationsKey].(string), "\n")
	if !reflect.DeepEqual(made, later) {
		t.Errorf("it is\n%v\nand farcast writes\n%v", made, later)
	}

	var cm kube.ConfigMap
	if err := json.Unmarshal(raw, &cm); err != nil {
		t.Fatal(err)
	}
	got, err := (&ConfigMapConfirmations{Client: &fakeConfigMaps{cm: &cm}}).Load(t.Context())
	if err != nil || len(got) != 0 {
		t.Errorf("the kernel reads %v from it, %v", got, err)
	}
}

func TestRenderedConfirmationsUseTheDefaultLocation(t *testing.T) {
	manifest, err := RenderConfigMap("", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	s := string(manifest)
	if !strings.Contains(s, "name: "+DefaultConfirmationsName) ||
		!strings.Contains(s, "namespace: "+DefaultCheckpointNamespace) {
		t.Errorf("blank names did not default:\n%s", s)
	}
}
