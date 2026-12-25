package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/technocore/cost"
	"github.com/sofmon/farcast/technocore/kernel"
	tkube "github.com/sofmon/farcast/technocore/kube"
)

// figuresCluster is a booksCluster whose document of confirmed figures is
// written as the API server writes it: an apply at another version than the
// stored one is a 409 and writes nothing, and any other replaces the document.
type figuresCluster struct {
	*fakeCluster
	version int
	// between runs after the command read and before its apply arrives, and lost
	// is an apply that lands and whose answer does not come.
	between func()
	lost    error
}

func (f *figuresCluster) ConfigMapData(ctx context.Context, namespace, name string) (map[string]string, string, bool, error) {
	data, _, found, err := f.fakeCluster.ConfigMapData(ctx, namespace, name)
	return data, strconv.Itoa(f.version), found, err
}

func (f *figuresCluster) ApplyAt(ctx context.Context, m []byte, rv string) error {
	if f.between != nil {
		f.between()
	}
	if rv != "" && rv != strconv.Itoa(f.version) {
		return conflict()
	}
	if err := f.fakeCluster.ApplyAt(ctx, m, rv); err != nil {
		return err
	}
	f.hold(toCostConfirmations(nil), m)
	return f.lost
}

// hold is the API server storing stream, or ks when there is none.
func (f *figuresCluster) hold(ks []cost.Confirmation, stream []byte) {
	raw, _ := kernel.Marshal(ks)
	for _, line := range strings.Split(string(stream), "\n") {
		if i := strings.Index(line, `{"version"`); i >= 0 {
			raw = []byte(line[i:])
		}
	}
	f.version++
	f.configMaps[kernel.DefaultConfirmationsName] = map[string]string{kernel.ConfirmationsKey(): string(raw)}
}

func conflict() error {
	answer := &kube.APIError{Method: "PATCH", Path: "/api/v1/namespaces/farcast-system/configmaps/technocore-confirmed"}
	answer.Status.Code, answer.Status.Reason = http.StatusConflict, "Conflict"
	return answer
}

// confirmOn is one run of kernel confirm on cl, with "" for no terminal.
func confirmOn(t *testing.T, dir config.Dir, cl clusterApplier, now time.Time, answer string, flags ...string) (stdout, stderr string, err error) {
	t.Helper()
	c := confirmAt(t, nil, now, flags...)
	c.deployer.newCluster = func(clusterRef) (clusterApplier, error) { return cl, nil }
	env, out, errb := testEnvBoth(dir, output.ModeHuman)
	setInteractive(t, answer != "")
	if answer != "" {
		env.In = iotest.OneByteReader(strings.NewReader(answer))
	}
	err = c.Run(t.Context(), env, []string{"p41"})
	return out.String(), errb.String(), err
}

// figuresIn is what the kernel's own code reads from an applied stream.
func figuresIn(t *testing.T, stream []byte) []cost.Confirmation {
	t.Helper()
	f := &figuresCluster{fakeCluster: &fakeCluster{configMaps: map[string]map[string]string{}}}
	f.hold(nil, stream)
	return f.figures(t)
}

// figures is what the kernel's own code reads from the document that is there.
func (f *figuresCluster) figures(t *testing.T) []cost.Confirmation {
	t.Helper()
	ks, err := (&kernel.ConfigMapConfirmations{Client: readConfigMap(f.configMaps[kernel.DefaultConfirmationsName])}).Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return ks
}

// taken is the ledger after the kernel has looked at each document in turn.
func taken(t *testing.T, s cost.Snapshot, documents ...[]cost.Confirmation) *cost.Ledger {
	t.Helper()
	l, err := cost.Restore(s)
	if err != nil {
		t.Fatal(err)
	}
	for _, ks := range documents {
		for _, k := range ks {
			_, _ = l.Confirm(k)
		}
	}
	return l
}

func appsMoney(l *cost.Ledger) string { return money("USD", cents(l.Accrued().TotalForApps)) }

// ADR 0026 decision 10. An entry counts from the kernel's next look at the
// document, and the checkpoint shows it minutes later, or never while the kernel
// is away. So what the document holds is in force: --yes does not lower it, a
// terminal is asked with the figures it makes, and days that overlap it are
// refused.
func TestConfirmSeesAFigureThatNoCheckpointHolds(t *testing.T) {
	theirs := entry(5, 6, 60, 0, planNow.Add(-20*time.Second))
	for _, since := range []string{"", "2026-11-02"} {
		books := func() *fakeCluster {
			fc := booksCluster(t, checkpointOf(t, november(t, nil), nil), since)
			fc.configMaps[kernel.DefaultConfirmationsName] = confirmedDocument(t, theirs)
			return fc
		}
		run := func(answer string, flags ...string) confirmRun {
			if since != "" {
				flags = append(flags, "--public-cost", "0")
			}
			return confirmBooks(t, books(), nil, output.ModeHuman, answer, flags...)
		}
		// What the kernel itself makes of the two documents, one after the other.
		mine := entry(5, 6, 10, 0, planNow)
		ledger := november(t, nil)
		lowers := fmt.Sprintf(textLowersNow, appsMoney(taken(t, ledger, []cost.Confirmation{costEntry(theirs)})),
			appsMoney(taken(t, ledger, []cost.Confirmation{costEntry(theirs)}, []cost.Confirmation{costEntry(mine)})))

		lower := append([]string{"--amount", "10"}, novemberDays(5, 6)...)
		run("", append([]string{"-y"}, lower...)...).refused(t, fmt.Sprintf(msgLoweringYesUnnamed, fmt.Sprintf(textLowers, lowers)), 2)

		r := run("y\ny\n", lower...)
		r.pushed(t)
		if said := "This replaces the USD 60.00 recorded for 2026-11-05..2026-11-06, entered at 2026-11-16T09:59:40Z.\n" +
			"This correction lowers " + lowers + ". Record it? [y/N]: "; !strings.HasSuffix(r.errb, said) {
			t.Errorf("since %q: a terminal is not asked %q:\n%s", since, said, r.errb)
		}
		if r = run("y\nn\n", lower...); r.err != nil || len(r.fc.applied) != 0 {
			t.Errorf("since %q: a declined correction = %v, applying %d streams", since, r.err, len(r.fc.applied))
		}

		// Where this record holds an older figure for the days, the one that is
		// replaced is still the newest there is.
		known := append(slices.Clone(lower), "--public-cost", "0")
		if since == "" {
			known = lower
		}
		r = confirmBooks(t, books(), []config.KernelConfirmation{entry(5, 6, 20, 0, planNow.Add(-time.Hour))}, output.ModeHuman, "y\ny\n", known...)
		r.pushed(t)
		if said := "This replaces the USD 60.00 recorded for 2026-11-05..2026-11-06"; !strings.Contains(r.out, said) || !strings.Contains(r.errb, said) ||
			!strings.Contains(r.errb, "This replaces the USD 20.00 that this machine's record holds for 2026-11-05..2026-11-06, entered at 2026-11-16T09:00:00Z.\n") {
			t.Errorf("since %q: the newest figure is not the one that is named:\n%s\n%s", since, r.errb, r.out)
		}

		// The figure itself may be raised by --yes, and the result names it.
		r = run("", append([]string{"-y", "--amount", "61"}, novemberDays(5, 6)...)...)
		if since != "" {
			r = run("y\n", append([]string{"--amount", "61"}, novemberDays(5, 6)...)...) // over twice the count
		}
		r.pushed(t)
		if !strings.Contains(r.out, "This replaces the USD 60.00 recorded for 2026-11-05..2026-11-06") {
			t.Errorf("since %q: the result does not name what it replaced:\n%s", since, r.out)
		}

		run("y\n", append([]string{"--amount", "20"}, novemberDays(4, 6)...)...).
			refused(t, fmt.Sprintf(msgConfirmOverlaps, "p41", "USD 60.00", "2026-11-05..2026-11-06", "2026-11-04..2026-11-06"), 1)
	}
}

// A figure in the document that this machine's record lacks and no checkpoint
// holds is written again beside the new one, recorded, and named. Without that
// the kernel would never see it, and nobody would hear of it.
func TestConfirmKeepsAnotherMachinesFigure(t *testing.T) {
	theirs := entry(5, 6, 60, 12.5, planNow.Add(-20*time.Second))
	books := func(edit func(l *cost.Ledger)) *fakeCluster {
		fc := booksCluster(t, checkpointOf(t, november(t, edit), nil), "2026-11-02")
		fc.configMaps[kernel.DefaultConfirmationsName] = confirmedDocument(t, theirs)
		return fc
	}
	flags := append([]string{"--amount", "10", "--public-cost", "0"}, novemberDays(7, 8)...)
	mine := entry(7, 8, 10, 0, planNow)
	mine.AsOf = day("2026-11-16")
	both := []config.KernelConfirmation{theirs, mine}

	r := confirmBooks(t, books(nil), nil, output.ModeHuman, "", append([]string{"-y"}, flags...)...)
	r.pushed(t)
	if got := figuresIn(t, r.fc.applied[0]); !slices.Equal(got, toCostConfirmations(both)) {
		t.Errorf("the document holds %+v; want both figures", got)
	}
	if !slices.Equal(r.kept, both) {
		t.Errorf("the record holds %+v; want both figures", r.kept)
	}
	named := "USD 60.00 (USD 12.50 of it for data that strangers sent to the public address) for 2026-11-05..2026-11-06, entered at 2026-11-16T09:59:40Z"
	said := "  " + named + ", is kept. " +
		"This machine's record did not hold it: another machine entered it, or a run here that ended with an error.\n"
	if !strings.Contains(r.out, said) || !strings.Contains(r.out, "(2 window(s) pushed)") {
		t.Errorf("the result does not say %q:\n%s", said, r.out)
	}
	r = confirmBooks(t, books(nil), nil, output.ModeJSON, "", append([]string{"-y"}, flags...)...)
	var res confirmResult
	if err := json.Unmarshal([]byte(r.out), &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Kept) != 1 || res.Kept[0] != (keptFigure{recordedFigure: recordedFigureOf(costEntry(theirs))}) || res.Windows != 2 ||
		!strings.Contains(r.out, `"kept":[{"from":"2026-11-05T00:00:00Z","to":"2026-11-06T00:00:00Z","amount":60,"public_cost":12.5,"entered_at":"2026-11-16T09:59:40Z"}]`) {
		t.Errorf("the result is %s", r.out)
	}

	// Under --confirm what is written is what the plan bound, so it is refused.
	r = confirmBooks(t, books(nil), nil, output.ModeHuman, "", append(slices.Clone(flags), "--confirm")...)
	r.refused(t, fmt.Sprintf(msgKeptUnplanned, "p41", named), 1)
	if kindOf(r.err) != kindPlanChanged {
		t.Errorf("it is refused as %s", kindOf(r.err))
	}
	// Once the kernel has taken it, nothing is lost with it, and the plan holds.
	r = confirmBooks(t, books(func(l *cost.Ledger) {
		if _, err := l.Confirm(costEntry(theirs)); err != nil {
			t.Fatal(err)
		}
	}), nil, output.ModeHuman, "", append(slices.Clone(flags), "--confirm")...)
	r.pushed(t)
	written := strings.Replace(string(withoutTheEntryTime(t, r.fc.applied[0])), "  resourceVersion: \"7\"\n", "", 1)
	if sum := sha256.Sum256([]byte(written)); hex.EncodeToString(sum[:]) != applyWrites(planBooks(t, nil, flags...))[0].SHA256 || strings.Contains(r.out, "is kept") {
		t.Errorf("--confirm wrote another document than the plan's:\n%s\n%s", r.fc.applied[0], r.out)
	}

	// A newer figure for days that this record holds an older one for stays too.
	older := entry(5, 6, 20, 0, planNow.Add(-time.Hour))
	r = confirmBooks(t, books(nil), []config.KernelConfirmation{older}, output.ModeHuman, "", append([]string{"-y"}, flags...)...)
	r.pushed(t)
	over := "  " + named + ", is kept, and not the USD 20.00, entered at 2026-11-16T09:00:00Z, that this machine's record held for those days: the instance's figure is the one that stays.\n"
	if !slices.Equal(r.kept, both) || !strings.Contains(r.out, over) {
		t.Errorf("the record holds %+v; want the newer figure of the two\n%s", r.kept, r.out)
	}

	// The same figure entered on both machines is one figure, whichever is newer,
	// and the instance's time stays: this record's can be from a clock that was
	// ahead, and the kernel would wait for it.
	for _, at := range []time.Duration{-time.Hour, 0, 2 * time.Hour} {
		again := theirs
		again.EnteredAt = planNow.Add(at)
		r = confirmBooks(t, books(nil), []config.KernelConfirmation{again}, output.ModeHuman, "", append(slices.Clone(flags), "--confirm")...)
		r.pushed(t)
		if got := figuresIn(t, r.fc.applied[0]); !slices.Equal(got, toCostConfirmations(both)) || !slices.Equal(r.kept, both) {
			t.Errorf("the document holds %+v, and the record %+v; want the instance's time", got, r.kept)
		}
		if strings.Contains(r.out, "is kept") {
			t.Errorf("a figure that the record holds is said to be missing there:\n%s", r.out)
		}
	}

	// One dated ahead by a wrong clock is kept as well, and does not count yet.
	theirs.EnteredAt = planNow.Add(time.Hour)
	if r = confirmBooks(t, books(nil), nil, output.ModeHuman, "", append([]string{"-y"}, flags...)...); !strings.Contains(r.out, "is kept.") || !strings.Contains(r.out, textKeptAhead) {
		t.Errorf("a figure dated ahead = %v\n%s", r.err, r.out)
	}
}

// Two machines at once: the document is written at the version it was read at,
// so the second one's figure is refused and not written over the first one's,
// and its record is as it was. The same command again keeps both.
func TestConfirmWritesOverTheVersionItRead(t *testing.T) {
	dir := config.Dir(t.TempDir())
	kernelInstance(t, dir, "p41")
	cl := &figuresCluster{fakeCluster: booksCluster(t, checkpointOf(t, november(t, nil), nil), ""), version: 41}
	first, theirs := entry(3, 4, 9, 0, planNow.Add(-time.Hour)), entry(5, 6, 60, 0, planNow)
	cl.configMaps[kernel.DefaultConfirmationsName] = confirmedDocument(t, first)
	cl.between = func() { cl.hold(toCostConfirmations([]config.KernelConfirmation{first, theirs}), nil) }
	record := filepath.Join(dir.InstancePath("p41"), "metadata.yaml")
	before, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}

	flags := append([]string{"-y", "--amount", "10"}, novemberDays(7, 8)...)
	out, _, err := confirmOn(t, dir, cl, planNow, "", flags...)
	if want := fmt.Sprintf(strings.Replace(msgPushConflict, "%w", "%v", 1), conflict(), textRecordAsBefore); err == nil || err.Error() != want || out != "" {
		t.Errorf("a document written in between = %v, printing %q\nwant %s", err, out, want)
	}
	if kindOf(classified(err)) != kindClusterRejected {
		t.Errorf("it is refused as %s", kindOf(classified(err)))
	}
	if after, err := os.ReadFile(record); err != nil || string(after) != string(before) {
		t.Errorf("the refused push changed the record (%v):\n%s", err, after)
	}
	if got := cl.figures(t); len(got) != 2 || got[1].USD != 60 {
		t.Fatalf("the document holds %+v; want the other machine's", got)
	}

	cl.between = nil
	if _, _, err := confirmOn(t, dir, cl, planNow, "", flags...); err != nil {
		t.Fatal(err)
	}
	if got := cl.figures(t); len(got) != 3 || got[1].USD != 60 || got[2].USD != 10 {
		t.Errorf("the document holds %+v; want all three figures", got)
	}
	if !strings.Contains(string(cl.applied[0]), "\n  resourceVersion: \"42\"\n") {
		t.Errorf("the document does not carry the version it was read at:\n%s", cl.applied[0])
	}

	// One that is not there has no version, and is written as the plan has it.
	cl = &figuresCluster{fakeCluster: booksCluster(t, "", "")}
	dir = config.Dir(t.TempDir())
	kernelInstance(t, dir, "p41")
	if _, _, err := confirmOn(t, dir, cl, planNow, "", flags...); err != nil || strings.Contains(string(cl.applied[0]), "resourceVersion") {
		t.Errorf("a first document = %v:\n%s", err, cl.applied[0])
	}
	// A version that cannot stand in the document is refused, not left out.
	for _, version := range []string{"a\"b", `a\b`, "a\nb"} {
		if _, err := confirmationsManifestAt("p41", nil, version); err == nil {
			t.Errorf("a document at the version %q is rendered", version)
		}
	}
}

// What a push that failed leaves is said: whether the kernel can have the figure
// all the same, and what to do. The record is as it was, to the byte.
func TestConfirmSaysWhatAFailedPushLeaves(t *testing.T) {
	refused := func(code int) error {
		answer := &kube.APIError{Method: "PATCH", Path: "/x"}
		answer.Status.Code = code
		return answer
	}
	days := novemberDays(5, 6)
	for _, row := range []struct {
		name  string
		err   error
		known bool
	}{
		{"no answer", context.DeadlineExceeded, false},
		{"not reached", kube.ErrUnreachable, false},
		{"the server failed", refused(http.StatusInternalServerError), false},
		{"unavailable", refused(http.StatusServiceUnavailable), false},
		{"forbidden", refused(http.StatusForbidden), true},
		{"invalid", refused(http.StatusUnprocessableEntity), true},
		{"farcast's own check", kube.ErrRefusedDocument, true},
	} {
		t.Run(row.name, func(t *testing.T) {
			fc := booksCluster(t, checkpointOf(t, november(t, nil), nil), "")
			fc.applyErr = row.err
			held := []config.KernelConfirmation{entry(3, 4, 9, 0, planNow.Add(-time.Hour))}
			r := confirmBooks(t, fc, held, output.ModeHuman, "", append([]string{"-y", "--amount", "10"}, days...)...)
			want := fmt.Sprintf("push the confirmation: %v. The kernel may have this figure all the same. This machine's record is as it was before. "+
				"Run the same command again, with --from 2026-11-05 and --to 2026-11-06: it reads first what the instance holds, and the same figure entered twice counts once", row.err)
			if row.known {
				want = fmt.Sprintf("push the confirmation: %v. This figure was refused. This machine's record is as it was before", row.err)
			}
			if r.err == nil || !strings.HasPrefix(r.err.Error(), want) || !errors.Is(r.err, row.err) || r.out != "" {
				t.Errorf("a failed push = %v, printing %q\nwant %s", r.err, r.out, want)
			}
			if !slices.Equal(r.kept, held) {
				t.Errorf("the record holds %+v", r.kept)
			}
		})
	}
	err := notPushed(context.DeadlineExceeded, preparedKernelConfirm{from: day("2026-11-05"), to: day("2026-11-06")}, errors.New("the disk is full"))
	if !strings.Contains(err.Error(), "This machine's record holds the figure, because it could not be put back (the disk is full).") {
		t.Errorf("a record that could not be put back = %v", err)
	}
}

// The first run landed and its answer was lost. The same figure again goes
// through under --yes, on an old kernel and with no checkpoint too, since it
// corrects nothing. A lower one does not: the first is in force.
func TestConfirmAfterAnAnswerThatWasLost(t *testing.T) {
	for _, row := range []struct{ name, checkpoint string }{
		{"a kernel that has not looked since", checkpointOf(t, november(t, nil), nil)},
		{"an old kernel", checkpointOf(t, november(t, nil), oldKernel)},
		{"a kernel that has written no checkpoint", ""},
	} {
		t.Run(row.name, func(t *testing.T) {
			dir := config.Dir(t.TempDir())
			kernelInstance(t, dir, "p41")
			cl := &figuresCluster{fakeCluster: booksCluster(t, row.checkpoint, ""), lost: context.DeadlineExceeded}
			push := func(amount string, now time.Time) error {
				_, _, err := confirmOn(t, dir, cl, now, "", append([]string{"-y", "--amount", amount}, novemberDays(5, 6)...)...)
				return err
			}
			if err := push("60", planNow); err == nil || !strings.Contains(err.Error(), "The kernel may have this figure all the same.") {
				t.Fatalf("the first push = %v", err)
			}
			cl.lost = nil
			if err := push("10", planNow.Add(time.Minute)); err == nil || len(cl.applied) != 1 {
				t.Errorf("a lower figure under --yes = %v, applying %d streams", err, len(cl.applied)-1)
			}
			if err := push("60", planNow.Add(2*time.Minute)); err != nil {
				t.Errorf("the same figure again = %v", err)
			}
			if got := cl.figures(t); len(got) != 1 || got[0].USD != 60 || !got[0].EnteredAt.Equal(planNow) {
				t.Errorf("the document holds %+v", got)
			}
		})
	}
}

// instanceKernel is TechnoCore over the document that is there.
func instanceKernel(t *testing.T, cl *figuresCluster) *kernel.Reconciler {
	t.Helper()
	return &kernel.Reconciler{
		Cluster: noWorkloads{}, Namespaces: []string{kernel.DefaultNamespace}, Limit: 500, Selector: kernel.ManagedBy,
		Ledger:        taken(t, november(t, nil)),
		Confirmations: kernel.NewConfigMapConfirmations(documentThere{cl}),
	}
}

// kernelLooks is one look of k's, and the figures it holds after it.
func kernelLooks(t *testing.T, k *kernel.Reconciler, at time.Time) []cost.Confirmation {
	t.Helper()
	if _, err := k.Reconcile(t.Context(), at); err != nil {
		t.Fatal(err)
	}
	return k.Ledger.Snapshot().Confirmations
}

type documentThere struct{ cl *figuresCluster }

func (d documentThere) GetConfigMap(context.Context, string, string) (*tkube.ConfigMap, error) {
	return &tkube.ConfigMap{Data: d.cl.configMaps[kernel.DefaultConfirmationsName]}, nil
}

func (documentThere) SaveConfigMap(context.Context, string, tkube.ConfigMap) error {
	return errors.New("test: the kernel wrote the confirmed figures")
}

// noWorkloads is a cluster that runs nothing. Any call that is not a list or a
// look at the carrier would panic.
type noWorkloads struct{ kernel.Cluster }

func (noWorkloads) ListPods(context.Context, string, string) ([]tkube.Pod, error) { return nil, nil }
func (noWorkloads) ListDeployments(context.Context, string, string) ([]tkube.Deployment, error) {
	return nil, nil
}

func (noWorkloads) ListPodMetrics(context.Context, string, string) ([]tkube.PodMetrics, error) {
	return nil, nil
}

func (noWorkloads) GetService(context.Context, string, string) (*tkube.Service, error) {
	return nil, tkube.ErrNotFound
}

// ADR 0026 decision 10. An entry that a clock ahead dated later than now does
// not count: the kernel skips it until its time, by its own code here. So it is
// corrected now, and the kernel takes the correction, which is dated earlier.
// Waiting for its time instead would let the wrong figure count first.
func TestConfirmCorrectsAFigureDatedAhead(t *testing.T) {
	wrong := entry(5, 6, 500, 0, planNow.Add(2*time.Hour)) // 500 for 50, on a clock two hours ahead
	look := func(k *kernel.Reconciler, at time.Time) (int, []cost.Confirmation) {
		t.Helper()
		rep, err := k.Reconcile(t.Context(), at)
		if err != nil {
			t.Fatal(err)
		}
		return rep.ConfirmationsApplied, k.Ledger.Snapshot().Confirmations
	}
	for _, mine := range []bool{true, false} { // whose record holds the wrong one
		dir := config.Dir(t.TempDir())
		kernelInstance(t, dir, "p41")
		if _, err := dir.UpdateInstanceMetadata("p41", func(m *config.InstanceMetadata) error {
			if mine {
				m.Kernel.Confirmations = []config.KernelConfirmation{wrong}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		cl := &figuresCluster{fakeCluster: booksCluster(t, checkpointOf(t, november(t, nil), nil), "")}
		cl.configMaps[kernel.DefaultConfirmationsName] = confirmedDocument(t, wrong)
		k := instanceKernel(t, cl)
		if n, held := look(k, planNow); n != 0 || len(held) != 0 {
			t.Fatalf("the kernel took a figure before its time: %+v", held)
		}

		// What it lowers is what would count once its time has come.
		days := novemberDays(5, 6)
		ledger := november(t, nil)
		with := taken(t, ledger, []cost.Confirmation{costEntry(wrong)})
		lowers := fmt.Sprintf(textLowersLater, "2026-11-16T12:00:00Z", appsMoney(with), appsMoney(taken(t, ledger, []cost.Confirmation{costEntry(entry(5, 6, 50, 0, planNow))})))
		_, _, err := confirmOn(t, dir, cl, planNow, "", append([]string{"-y", "--amount", "50"}, days...)...)
		text := map[bool]string{true: msgLoweringYes, false: msgLoweringYesUnnamed}[mine] // no plan of a record that lacks it can name it
		if want := fmt.Sprintf(text, fmt.Sprintf(textLowers, lowers)); err == nil || err.Error() != want {
			t.Errorf("--yes = %v\nwant %s", err, want)
		}
		out, errb, err := confirmOn(t, dir, cl, planNow, "y\ny\n", append([]string{"--amount", "50"}, days...)...)
		if err != nil {
			t.Fatal(err)
		}
		if said := textDatedAhead + "\nThis correction lowers " + lowers + ". Record it? [y/N]: "; !strings.HasSuffix(errb, said) {
			t.Errorf("the question is not %q:\n%s", said, errb)
		}
		if said := "This replaces the USD 500.00 recorded for 2026-11-05..2026-11-06, entered at 2026-11-16T12:00:00Z. " + textDatedAhead; !strings.Contains(out, said) {
			t.Errorf("the result does not say %q:\n%s", said, out)
		}
		for _, at := range []time.Time{planNow.Add(time.Minute), wrong.EnteredAt.Add(time.Hour)} {
			if _, held := look(k, at); len(held) != 1 || held[0].USD != 50 || !held[0].EnteredAt.Equal(planNow) {
				t.Errorf("at %s the kernel holds %+v; want the correction", at, held)
			}
		}
	}

	// The same figure entered now counts now, and not from that time on.
	sooner := booksCluster(t, checkpointOf(t, november(t, nil), nil), "")
	sooner.configMaps[kernel.DefaultConfirmationsName] = confirmedDocument(t, wrong)
	same := confirmBooks(t, sooner, nil, output.ModeHuman, "", append([]string{"-y", "--amount", "500"}, novemberDays(5, 6)...)...)
	same.pushed(t)
	if len(same.kept) != 1 || !same.kept[0].EnteredAt.Equal(planNow) || strings.Contains(same.out, "Its time stays") {
		t.Errorf("the same figure waits for the other clock's time: %+v\n%s", same.kept, same.out)
	}

	// A correction that raises it lowers nothing, now or later, and nor does one
	// of an entry that never reached the instance.
	higher := append([]string{"-y", "--amount", "501"}, novemberDays(5, 6)...)
	confirmBooks(t, booksCluster(t, checkpointOf(t, november(t, nil), nil), ""), []config.KernelConfirmation{wrong}, output.ModeHuman, "", higher...).pushed(t)
	gone := booksCluster(t, checkpointOf(t, november(t, nil), nil), "")
	gone.configMaps[kernel.DefaultConfirmationsName] = confirmedDocument(t)
	confirmBooks(t, gone, []config.KernelConfirmation{wrong}, output.ModeHuman, "", append([]string{"-y", "--amount", "50"}, novemberDays(5, 6)...)...).pushed(t)

	// The same figure entered now can also lower what counts now: an older and
	// higher one for the same days counts until the other one's time comes.
	older := november(t, func(l *cost.Ledger) {
		if _, err := l.Confirm(costEntry(entry(5, 6, 19, 0, planNow.Add(-time.Hour)))); err != nil {
			t.Fatal(err)
		}
	})
	low := entry(5, 6, 10, 0, planNow.Add(2*time.Hour))
	sooner = booksCluster(t, checkpointOf(t, older, nil), "")
	sooner.configMaps[kernel.DefaultConfirmationsName] = confirmedDocument(t, low)
	lowers := fmt.Sprintf(textLowers, fmt.Sprintf(textLowersNow, appsMoney(taken(t, older)), appsMoney(taken(t, older, []cost.Confirmation{costEntry(entry(5, 6, 10, 0, planNow))}))))
	confirmBooks(t, sooner, []config.KernelConfirmation{low}, output.ModeHuman, "", append([]string{"-y", "--amount", "10"}, novemberDays(5, 6)...)...).
		refused(t, fmt.Sprintf(msgLoweringYes, lowers), 2)

	// Under --confirm the plan has to have named it.
	flags := append(append([]string{"--amount", "50"}, novemberDays(5, 6)...), "--confirm")
	books := func() *fakeCluster {
		fc := booksCluster(t, checkpointOf(t, november(t, nil), nil), "")
		fc.configMaps[kernel.DefaultConfirmationsName] = confirmedDocument(t, wrong)
		return fc
	}
	confirmBooks(t, books(), []config.KernelConfirmation{wrong}, output.ModeHuman, "", flags...).pushed(t)
	if r := confirmBooks(t, books(), nil, output.ModeHuman, "", flags...); r.err == nil || !strings.Contains(r.err.Error(), "and the plan, which reads this machine's record alone, could not say") {
		t.Errorf("--confirm over a figure dated ahead that no plan named = %v", r.err)
	}
}

// A figure of the instance's for other days that is dated ahead, and that this
// machine enters anew, is in no count of now. The question names what the
// correction does once its time has come.
func TestConfirmCountsAnotherDaysFigureThatIsDatedAhead(t *testing.T) {
	theirs, mine := entry(7, 8, 500, 0, planNow.Add(2*time.Hour)), entry(5, 6, 60, 0, planNow.Add(-time.Hour))
	ledger := november(t, func(l *cost.Ledger) {
		if _, err := l.Confirm(costEntry(mine)); err != nil {
			t.Fatal(err)
		}
	})
	fc := booksCluster(t, checkpointOf(t, ledger, nil), "")
	fc.configMaps[kernel.DefaultConfirmationsName] = confirmedDocument(t, mine, theirs)
	counts := func(ks ...config.KernelConfirmation) string {
		return appsMoney(taken(t, ledger, toCostConfirmations(ks)))
	}
	lower := entry(5, 6, 10, 0, planNow)
	want := fmt.Sprintf(textLowers, fmt.Sprintf(textLowersNow, counts(), counts(lower))+", and "+
		fmt.Sprintf(textLowersLater, "2026-11-16T12:00:00Z", counts(theirs), counts(theirs, lower)))
	r := confirmBooks(t, fc, []config.KernelConfirmation{mine}, output.ModeHuman, "y\ny\n", append([]string{"--amount", "10"}, novemberDays(5, 6)...)...)
	r.pushed(t)
	if !strings.Contains(r.errb, want+" Record it?") {
		t.Errorf("the question does not say %q:\n%s", want, r.errb)
	}
}

// A figure for other days that another machine's clock dated two minutes ahead
// does not count yet. It says nothing of what a correction lowers now.
func TestConfirmCountsNoFigureBeforeItsTime(t *testing.T) {
	theirs, mine := entry(5, 6, 10, 0, planNow.Add(2*time.Minute)), entry(7, 8, 19, 0, planNow.Add(-time.Hour))
	ledger := november(t, func(l *cost.Ledger) {
		if _, err := l.Confirm(costEntry(mine)); err != nil {
			t.Fatal(err)
		}
	})
	counts := func(ks ...config.KernelConfirmation) float64 {
		return taken(t, ledger, toCostConfirmations(ks)).Accrued().TotalForApps
	}
	next := entry(7, 8, 60, 0, planNow)
	if before, after := counts(), counts(next); after >= before || counts(theirs) >= counts(theirs, next) {
		t.Fatalf("this test wants a figure that lowers now and raises later: %v to %v, then %v to %v", before, after, counts(theirs), counts(theirs, next))
	}
	fc := booksCluster(t, checkpointOf(t, ledger, nil), "")
	fc.configMaps[kernel.DefaultConfirmationsName] = confirmedDocument(t, mine, theirs)
	lowers := fmt.Sprintf(textLowersNow, money("USD", cents(counts())), money("USD", cents(counts(next))))
	confirmBooks(t, fc, []config.KernelConfirmation{mine}, output.ModeHuman, "", append([]string{"-y", "--amount", "60"}, novemberDays(7, 8)...)...).
		refused(t, fmt.Sprintf(msgLoweringYes, fmt.Sprintf(textLowers, lowers)), 2)
}

// A figure that another machine's clock dated a minute ahead can have been taken
// since the kernel's last checkpoint, while one that is dated two hours ahead
// has not. What a correction of the first lowers then is compared too, so --yes
// does not cover it, and the result names that pair beside the other.
func TestConfirmComparesWhatTheKernelMayHaveTaken(t *testing.T) {
	near, far := entry(6, 7, 19, 0, planNow.Add(time.Minute)), entry(7, 8, 19, 0, planNow.Add(2*time.Hour))
	ledger := november(t, nil)
	from := appsMoney(taken(t, ledger, []cost.Confirmation{costEntry(near)}))
	to := appsMoney(taken(t, ledger, []cost.Confirmation{costEntry(entry(6, 7, 21, 0, planNow))}))
	books := func(theirs ...config.KernelConfirmation) *fakeCluster {
		fc := booksCluster(t, checkpointOf(t, ledger, nil), "")
		fc.configMaps[kernel.DefaultConfirmationsName] = confirmedDocument(t, theirs...)
		return fc
	}
	flags := append([]string{"--amount", "21"}, novemberDays(6, 7)...)
	lowers := fmt.Sprintf(textLowers, fmt.Sprintf(textLowersTaken, from, to))
	confirmBooks(t, books(near, far), []config.KernelConfirmation{near}, output.ModeHuman, "", append([]string{"-y"}, flags...)...).
		refused(t, fmt.Sprintf(msgLoweringYes, lowers), 2)
	r := confirmBooks(t, books(near), []config.KernelConfirmation{near}, output.ModeHuman, "y\ny\n", flags...)
	r.pushed(t)
	if said := "If it has taken since that look what is dated a little ahead, that goes from " + from + " to " + to + "."; !strings.Contains(r.out, said) {
		t.Errorf("the result does not say %q:\n%s", said, r.out)
	}
	r = confirmBooks(t, books(near), []config.KernelConfirmation{near}, output.ModeJSON, "", append([]string{"-y", "--amount", "101"}, novemberDays(6, 7)...)...)
	r.pushed(t)
	if !strings.Contains(r.out, `"applications_if_taken"`) {
		t.Errorf("the JSON does not name that pair:\n%s", r.out)
	}
}

// A daily run gives no days. Where another machine entered a bill for exactly
// the days since this machine's last one, the run's bill, which can be for one
// of them, does not replace it.
func TestConfirmWithNoFromCorrectsNoOtherMachinesFigure(t *testing.T) {
	first, theirs := entry(1, 8, 70, 0, planNow.Add(-48*time.Hour)), entry(8, 10, 19.8, 0, planNow.Add(-time.Hour))
	ledger := november(t, func(l *cost.Ledger) {
		for _, k := range []config.KernelConfirmation{first, theirs} {
			if _, err := l.Confirm(costEntry(k)); err != nil {
				t.Fatal(err)
			}
		}
	})
	run := func(answer string, flags ...string) confirmRun {
		fc := booksCluster(t, checkpointOf(t, ledger, nil), "")
		fc.configMaps[kernel.DefaultConfirmationsName] = confirmedDocument(t, first, theirs)
		return confirmBooks(t, fc, []config.KernelConfirmation{first}, output.ModeHuman, answer, append(flags, "--to", "2026-11-10")...)
	}
	want := fmt.Sprintf(msgDefaultCorrects, "2026-11-08", "p41", "USD 19.80", "2026-11-08..2026-11-10")
	run("", "-y", "--amount", "9.5").refused(t, want, 2)
	run("y\ny\n", "--amount", "9.5").refused(t, want, 2)
	run("", "-y", "--amount", "19.8").pushed(t) // the same bill, entered on both
	run("y\ny\n", "--amount", "9.5", "--from", "2026-11-08").pushed(t)
}

// The second question can stay open until the time of the figure that is
// replaced has come. The kernel has taken that one then, and would skip this
// one, which has the older time. So the yes is refused and nothing is written.
func TestConfirmDoesNotWriteAfterASlowAnswer(t *testing.T) {
	wrong := entry(5, 6, 500, 0, planNow.Add(20*time.Minute))
	for _, row := range []struct {
		waits        time.Duration
		mine, theirs []config.KernelConfirmation
		refused      bool
	}{
		{4 * time.Minute, nil, []config.KernelConfirmation{wrong}, false},
		{5 * time.Minute, nil, []config.KernelConfirmation{wrong}, true},
		{25 * time.Minute, nil, []config.KernelConfirmation{wrong}, true},
		// One that never reached the instance is not in the kernel's way.
		{25 * time.Minute, []config.KernelConfirmation{wrong}, []config.KernelConfirmation{entry(7, 8, 10, 0, planNow.Add(-time.Hour))}, false},
	} {
		dir := config.Dir(t.TempDir())
		kernelInstance(t, dir, "p41")
		if _, err := dir.UpdateInstanceMetadata("p41", func(m *config.InstanceMetadata) error {
			m.Kernel.Confirmations = row.mine
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		cl := &figuresCluster{fakeCluster: booksCluster(t, checkpointOf(t, november(t, nil), nil), "")}
		cl.configMaps[kernel.DefaultConfirmationsName] = confirmedDocument(t, row.theirs...)
		at := planNow
		c := confirmAt(t, nil, at, append([]string{"--amount", "5"}, novemberDays(5, 6)...)...)
		c.deployer.newCluster = func(clusterRef) (clusterApplier, error) { return cl, nil }
		c.deployer.now = func() time.Time { return at }
		env, _, _ := testEnvBoth(dir, output.ModeHuman)
		setInteractive(t, true)
		env.In = iotest.OneByteReader(io.MultiReader(strings.NewReader("y\n"), readFunc(func([]byte) (int, error) {
			at = planNow.Add(row.waits)
			return 0, io.EOF
		}), strings.NewReader("y\n")))
		err := c.Run(t.Context(), env, []string{"p41"})
		if at.Equal(planNow) {
			t.Fatalf("a wait of %s: the second question was not asked", row.waits)
		}
		want := fmt.Sprintf(msgAheadPassed, "2026-11-05..2026-11-06", "2026-11-16T10:20:00Z")
		if row.refused && (err == nil || err.Error() != want || len(cl.applied) != 0) || !row.refused && (err != nil || len(cl.applied) != 1) {
			t.Errorf("a yes after %s = %v, applying %d streams; refused should be %v", row.waits, err, len(cl.applied), row.refused)
		}
	}
}

// readFunc is a reader that is one function.
type readFunc func([]byte) (int, error)

func (f readFunc) Read(p []byte) (int, error) { return f(p) }

// A clock that is a little behind the kernel's is not refused, and does not
// tell which entries the kernel can have taken since its last checkpoint: the
// kernel's own last look does. A correction of one of them is dated after it,
// or the kernel would skip the correction for ever.
func TestConfirmByAClockThatIsALittleBehind(t *testing.T) {
	theirs := entry(5, 6, 55, 0, planNow.Add(2*time.Minute))
	cl := &figuresCluster{fakeCluster: booksCluster(t, checkpointOf(t, november(t, nil), nil), "")} // looked at planNow
	cl.configMaps[kernel.DefaultConfirmationsName] = confirmedDocument(t, theirs)
	k := instanceKernel(t, cl)
	kernelLooks(t, k, planNow.Add(3*time.Minute))
	dir := config.Dir(t.TempDir())
	kernelInstance(t, dir, "p41")
	out, _, err := confirmOn(t, dir, cl, planNow.Add(-14*time.Minute), "", append([]string{"-y", "--amount", "60"}, novemberDays(5, 6)...)...)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "never counted") {
		t.Errorf("the result says that a figure the kernel has taken never counted:\n%s", out)
	}
	if held := kernelLooks(t, k, planNow.Add(4*time.Minute)); len(held) != 1 || held[0].USD != 60 {
		t.Errorf("the kernel holds %+v; want the correction", held)
	}
}

// A run that ended between the record and the push leaves an entry that never
// reached the instance. Once the kernel has taken another machine's figure for
// days that overlap it, it can never count. It goes from the record with the
// next push for any days, or with the refusal of its own days, and the
// instance's figure can be corrected here then.
func TestConfirmTakesAnEntryThatCanNeverCountOutOfTheRecord(t *testing.T) {
	never, theirs := entry(4, 6, 20, 0, planNow.Add(-2*time.Hour)), entry(5, 6, 11, 0, planNow.Add(-time.Hour))
	taken := november(t, func(l *cost.Ledger) {
		if _, err := l.Confirm(costEntry(theirs)); err != nil {
			t.Fatal(err)
		}
	})
	rig := func(s cost.Snapshot, document ...config.KernelConfirmation) (config.Dir, *figuresCluster) {
		dir := config.Dir(t.TempDir())
		kernelInstance(t, dir, "p41")
		if _, err := dir.UpdateInstanceMetadata("p41", func(m *config.InstanceMetadata) error {
			m.Kernel.Confirmations = []config.KernelConfirmation{never}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		cl := &figuresCluster{fakeCluster: booksCluster(t, checkpointOf(t, s, nil), "")}
		cl.configMaps[kernel.DefaultConfirmationsName] = confirmedDocument(t, document...)
		return dir, cl
	}
	recorded := func(dir config.Dir) (days []string) {
		meta, err := dir.LoadInstanceMetadata("p41")
		if err != nil {
			t.Fatal(err)
		}
		for _, k := range meta.Kernel.Confirmations {
			days = append(days, daysText(toCostConfirmation(k)))
		}
		return days
	}
	days := func(amount string, from, to int) []string {
		return append([]string{"--amount", amount}, novemberDays(from, to)...)
	}
	named := "  USD 20.00 for 2026-11-04..2026-11-06 was in this machine's record and is taken out of it: " + reasonOverlapped + ".\n"

	// The instance's days are refused by the record, before anything is read, and
	// the record's by the instance: that refusal ends the circle.
	for _, mode := range []string{"-y", "--confirm", ""} {
		dir, cl := rig(taken, theirs)
		flags, answer := days("20", 4, 6), "y\n"
		if mode != "" {
			flags, answer = append(flags, mode), ""
		}
		if mode == "--confirm" {
			env, out := testEnv(dir, output.ModeJSON)
			if err := confirmAt(t, &fakeCluster{}, planNow, append(days("20", 4, 6), "--plan")...).Run(t.Context(), env, []string{"p41"}); err != nil {
				t.Fatal(err)
			}
			flags = append(flags, printedDocument(t, out.Bytes()).Digest)
		}
		if _, _, err := confirmOn(t, dir, cl, planNow, "", append(days("12", 5, 6), "-y")...); err == nil || !strings.Contains(err.Error(), "overlaps one already confirmed (2026-11-04..2026-11-06, 20.00)") {
			t.Errorf("%q: the days of the instance's figure, against the record's = %v", mode, err)
		}
		want := fmt.Sprintf(msgRecordNeverCounts, "p41", "USD 11.00", "2026-11-05..2026-11-06", "2026-11-04..2026-11-06", "USD 20.00", "2026-11-04..2026-11-06")
		if _, _, err := confirmOn(t, dir, cl, planNow, answer, flags...); err == nil || err.Error() != want || len(cl.applied) != 0 || len(recorded(dir)) != 0 {
			t.Errorf("%q: the record's own days = %v, applying %d streams, the record at %q", mode, err, len(cl.applied), recorded(dir))
		}
		if _, _, err := confirmOn(t, dir, cl, planNow, "", append(days("12", 5, 6), "-y")...); err != nil {
			t.Errorf("%q: the instance's figure cannot be corrected after it: %v", mode, err)
		}
	}

	// A push for other days takes it out too, and names it once, also when an
	// earlier push had sent it.
	for _, document := range [][]config.KernelConfirmation{{theirs}, {theirs, never}} {
		dir, cl := rig(taken, document...)
		out, _, err := confirmOn(t, dir, cl, planNow, "", append(days("10", 7, 8), "-y")...)
		if err != nil || strings.Count(out, "2026-11-04..2026-11-06") != 1 || !strings.Contains(out, named) || !slices.Equal(recorded(dir), []string{"2026-11-07..2026-11-08"}) {
			t.Errorf("a push for other days = %v, the record at %q:\n%s", err, recorded(dir), out)
		}
		if sent := cl.figures(t); len(sent) != 1 || sent[0].USD != 10 {
			t.Errorf("it sent %+v", sent)
		}
	}

	// A digest's run writes what its plan bound, so it says of nothing that it is
	// left out. The kernel skips the entry.
	bound, sent := rig(taken, theirs, never)
	env, out := testEnv(bound, output.ModeJSON)
	if err := confirmAt(t, &fakeCluster{}, planNow, append(days("10", 7, 8), "--plan")...).Run(t.Context(), env, []string{"p41"}); err != nil {
		t.Fatal(err)
	}
	said, _, err := confirmOn(t, bound, sent, planNow, "", append(days("10", 7, 8), "--confirm", printedDocument(t, out.Bytes()).Digest)...)
	if err != nil || len(sent.figures(t)) != 2 || len(recorded(bound)) != 2 || strings.Contains(said, "2026-11-04..2026-11-06") {
		t.Errorf("under --confirm = %v, sending %+v, the record at %q:\n%s", err, sent.figures(t), recorded(bound), said)
	}

	// Until a checkpoint says that the kernel has taken the other one, farcast
	// cannot tell which of the two counts, and changes neither.
	dir, cl := rig(november(t, nil), theirs)
	for _, flags := range [][]string{days("20", 4, 6), days("10", 7, 8)} {
		want := fmt.Sprintf(msgRecordOverlaps, "p41", "USD 11.00", "2026-11-05..2026-11-06", "USD 20.00", "2026-11-04..2026-11-06")
		if _, _, err := confirmOn(t, dir, cl, planNow, "", append(flags, "-y")...); err == nil || err.Error() != want || len(cl.applied) != 0 || len(recorded(dir)) != 1 {
			t.Errorf("%q before a checkpoint = %v, applying %d streams, the record at %q", flags, err, len(cl.applied), recorded(dir))
		}
	}
}

// The time of an entry says which of two is the newer, so a machine whose clock
// is behind the kernel's last look by more than two clocks differ enters
// nothing: its entry could be skipped, and another machine's would look as if it
// were dated ahead. That holds in the days after a month's end too.
func TestConfirmRefusesAClockThatIsBehind(t *testing.T) {
	books := func(at time.Time, edit func(l *cost.Ledger)) *fakeCluster {
		return booksCluster(t, checkpointOf(t, november(t, edit), func(cp *kernel.Checkpoint) { cp.Observed.At, cp.Last = at, at }), "")
	}
	behind := func(at string) string { return fmt.Sprintf(msgConfirmClockBehind, "p41", at, "2026-11-16T10:00:00Z") }
	for _, recorded := range [][]config.KernelConfirmation{nil, {entry(5, 6, 20, 0, planNow.Add(2*time.Hour))}, {entry(3, 4, 20, 0, planNow.Add(-time.Hour))}} {
		for _, mode := range []string{"-y", "--confirm", ""} {
			flags, answer := append([]string{"--amount", "20"}, novemberDays(5, 6)...), "y\ny\n"
			if mode != "" {
				flags, answer = append(flags, mode), ""
			}
			confirmBooks(t, books(planNow.Add(2*time.Hour), nil), recorded, output.ModeHuman, answer, flags...).refused(t, behind("2026-11-16T12:00:00Z"), 1)
			confirmBooks(t, books(planNow.Add(confirmClockSlack), nil), recorded, output.ModeHuman, answer, flags...).pushed(t)
		}
	}
	// So does an entry that the kernel holds: it takes none before its time.
	held := books(planNow, func(l *cost.Ledger) {
		if _, err := l.Confirm(costEntry(entry(3, 4, 20, 0, planNow.Add(time.Hour)))); err != nil {
			t.Fatal(err)
		}
	})
	confirmBooks(t, held, nil, output.ModeHuman, "", append([]string{"-y", "--amount", "20"}, novemberDays(5, 6)...)...).refused(t, behind("2026-11-16T11:00:00Z"), 1)

	december, err := cost.NewLedger(day("2026-12-01"), day("2027-01-01"))
	if err != nil {
		t.Fatal(err)
	}
	next := booksCluster(t, checkpointOf(t, december.Snapshot(), func(cp *kernel.Checkpoint) {
		cp.Observed.At, cp.Last = day("2026-12-02"), day("2026-12-02")
	}), "")
	confirmBooks(t, next, nil, output.ModeHuman, "", append([]string{"-y", "--amount", "20"}, novemberDays(5, 6)...)...).refused(t, behind("2026-12-02T00:00:00Z"), 1)
}

// A checkpoint that is no longer fresh cannot say what a correction does now:
// the kernel is away, or this machine's clock is ahead. So --yes corrects
// nothing by it, up or down, and a terminal is asked and told when the kernel
// last looked. A first entry, and the same figure again, are taken as ever.
func TestConfirmDoesNotCorrectByAnOldLook(t *testing.T) {
	theirs := entry(5, 6, 60, 0, planNow.Add(-time.Hour))
	books := func(at time.Time) *fakeCluster {
		fc := booksCluster(t, checkpointOf(t, november(t, nil), func(cp *kernel.Checkpoint) { cp.Observed.At, cp.Last = at, at }), "")
		fc.configMaps[kernel.DefaultConfirmationsName] = confirmedDocument(t, theirs)
		return fc
	}
	old, fresh := planNow.Add(-confirmClockSlack-time.Second), planNow.Add(-confirmClockSlack)
	ledger := november(t, nil)
	counts := func(ks ...config.KernelConfirmation) string {
		return appsMoney(taken(t, ledger, toCostConfirmations(ks)))
	}
	for _, row := range []struct {
		amount string
		looked time.Time
		look   string
	}{
		{"61", old, fmt.Sprintf(textStaleLook, "2026-11-16T09:44:59Z", 15)},
		{"10", old, fmt.Sprintf(textStaleLook, "2026-11-16T09:44:59Z", 15)},
		{"61", time.Time{}, textNoLook},
	} {
		usd, _ := strconv.ParseFloat(row.amount, 64)
		does := row.look + " " + fmt.Sprintf(textStaleTakes, counts(theirs), counts(entry(5, 6, usd, 0, planNow)))
		if usd < 60 {
			does = row.look + " " + fmt.Sprintf(textLowers, fmt.Sprintf(textLowersNow, counts(theirs), counts(entry(5, 6, usd, 0, planNow))))
		}
		flags := append([]string{"--amount", row.amount}, novemberDays(5, 6)...)
		confirmBooks(t, books(row.looked), nil, output.ModeHuman, "", append(slices.Clone(flags), "-y")...).
			refused(t, fmt.Sprintf(msgLoweringYesUnnamed, does), 2)
		confirmBooks(t, books(row.looked), []config.KernelConfirmation{theirs}, output.ModeHuman, "", append(slices.Clone(flags), "-y")...).
			refused(t, fmt.Sprintf(msgLoweringYes, does), 2)
		confirmBooks(t, books(row.looked), nil, output.ModeHuman, "", append(slices.Clone(flags), "--confirm")...).
			refused(t, fmt.Sprintf(msgLoweringUnplanned, "p41", "USD 60.00", "2026-11-05..2026-11-06", does), 1)
		// The plan that names what is replaced is an answer to it.
		confirmBooks(t, books(row.looked), []config.KernelConfirmation{theirs}, output.ModeHuman, "", append(slices.Clone(flags), "--confirm")...).pushed(t)
		r := confirmBooks(t, books(row.looked), nil, output.ModeHuman, "y\ny\n", flags...)
		r.pushed(t)
		if !strings.HasSuffix(r.errb, "\n"+does+" Record it? [y/N]: ") || !strings.Contains(r.out, "\n  "+row.look+"\n") {
			t.Errorf("a terminal is not told %q:\n%s\n%s", does, r.errb, r.out)
		}
		if r := confirmBooks(t, books(row.looked), nil, output.ModeHuman, "y\nn\n", flags...); r.err != nil || len(r.fc.applied) != 0 {
			t.Errorf("a no = %v, applying %d streams", r.err, len(r.fc.applied))
		}
		for _, first := range [][]string{append([]string{"-y", "--amount", "60"}, novemberDays(5, 6)...), append([]string{"-y", "--amount", "10"}, novemberDays(7, 8)...)} {
			r := confirmBooks(t, books(row.looked), nil, output.ModeHuman, "", first...)
			r.pushed(t)
			if !strings.Contains(r.out, "\n  "+row.look+"\n") {
				t.Errorf("%q does not say when TechnoCore last looked:\n%s", first, r.out)
			}
		}
	}
	r := confirmBooks(t, books(fresh), nil, output.ModeHuman, "", append([]string{"-y", "--amount", "61"}, novemberDays(5, 6)...)...)
	r.pushed(t)
	if strings.Contains(r.out, "last looked at") {
		t.Errorf("a fresh look is called old:\n%s", r.out)
	}
}

// Two machines' clocks differ a little, and the kernel may have taken an entry
// since its last checkpoint. One dated a few minutes ahead is therefore replaced
// by one dated a second after it, which the kernel takes whether it had the old
// one or not. An entry dated now would be skipped by a kernel that has it.
func TestConfirmIsNewerThanAFigureDatedALittleAhead(t *testing.T) {
	for _, ahead := range []time.Duration{0, 5 * time.Second, 500 * time.Millisecond, confirmClockSlack} {
		theirs := entry(5, 6, 11, 0, planNow.Add(ahead))
		dir := config.Dir(t.TempDir())
		kernelInstance(t, dir, "p41")
		cl := &figuresCluster{fakeCluster: booksCluster(t, checkpointOf(t, november(t, nil), nil), "")}
		cl.configMaps[kernel.DefaultConfirmationsName] = confirmedDocument(t, theirs)
		out, _, err := confirmOn(t, dir, cl, planNow, "", append([]string{"-y", "--amount", "12"}, novemberDays(5, 6)...)...)
		if err != nil {
			t.Fatal(err)
		}
		got := cl.figures(t)
		for _, looks := range [][][]cost.Confirmation{{got}, {{costEntry(theirs)}, got}} {
			held := taken(t, november(t, nil), looks...).Snapshot().Confirmations
			if len(held) != 1 || held[0].USD != 12 {
				t.Errorf("%s ahead: after %d looks the kernel holds %+v", ahead, len(looks), held)
			}
		}
		at := got[0].EnteredAt
		if d := at.Sub(theirs.EnteredAt); d <= 0 || d > time.Second {
			t.Errorf("%s ahead: the correction is dated %s after what it replaces", ahead, d)
		}
		if said := fmt.Sprintf(textCountsFrom, plan.Time(at)); !strings.Contains(out, said) || strings.Contains(out, textDatedAhead) {
			t.Errorf("%s ahead: the result does not say %q, or says that the old one never counted:\n%s", ahead, said, out)
		}
	}
}

// The document is read by the kernel's own code. One that no kernel can read is
// written anew, and the result says so. One of a later version, or with a figure
// that farcast cannot state, is refused: writing over it would lose something.
func TestConfirmReadsTheDocumentAsTheKernelDoes(t *testing.T) {
	flags := append([]string{"-y", "--amount", "10"}, novemberDays(7, 8)...)
	run := func(raw string) confirmRun {
		fc := booksCluster(t, checkpointOf(t, november(t, nil), nil), "")
		fc.configMaps[kernel.DefaultConfirmationsName] = map[string]string{kernel.ConfirmationsKey(): raw}
		return confirmBooks(t, fc, nil, output.ModeHuman, "", flags...)
	}
	for _, raw := range []string{"{", `{"version":0,"confirmations":[]}`, `{"confirmations":[]}`, `[]`, `{"version":1,"confirmations":[{"USD":"60"}]}`} {
		r := run(raw)
		r.pushed(t)
		if !strings.Contains(r.out, textRenewed) {
			t.Errorf("%s is written over without a word:\n%s", raw, r.out)
		}
	}
	for _, raw := range []string{"", `{"version":1,"confirmations":[]}`, `{"version":1}`} {
		if r := run(raw); r.err != nil || strings.Contains(r.out, "document of confirmed figures") {
			t.Errorf("an empty document %q = %v:\n%s", raw, r.err, r.out)
		}
	}
	for _, raw := range []string{`{"version":2,"confirmations":[]}`, `{"version":2,"confirmations":{"a":1}}`} {
		r := run(raw)
		r.refused(t, fmt.Sprintf(msgConfirmDocumentVersion, "p41", 2, 1), 1)
		if kindOf(r.err) != kindVersionSkew {
			t.Errorf("a document of a later version is refused as %s", kindOf(r.err))
		}
	}
	for _, row := range []struct{ figure, names string }{
		{`{"Start":"2026-11-05T00:00:00Z","End":"2026-11-06T00:00:00Z","USD":20000000000000}`, "USD 20000000000000 for 2026-11-05..2026-11-06"},
		{`{"Start":"2026-11-05T12:00:00Z","End":"2026-11-06T00:00:00Z","USD":2.125}`, "USD 2.125 for 2026-11-05T12:00:00Z..2026-11-06T00:00:00Z"},
	} {
		r := run(`{"version":1,"confirmations":[` + row.figure + `]}`)
		if r.err == nil || !strings.Contains(r.err.Error(), row.names) || kindOf(r.err) != kindDocumentUnreadable || len(r.fc.applied) != 0 {
			t.Errorf("a figure that farcast does not write = %v; want it named as %s", r.err, row.names)
		}
	}

	// A figure that the kernel never takes is left out, by name.
	held := entry(1, 3, 15, 0, planNow.Add(-time.Hour))
	fc := booksCluster(t, checkpointOf(t, november(t, func(l *cost.Ledger) {
		if _, err := l.Confirm(costEntry(held)); err != nil {
			t.Fatal(err)
		}
	}), nil), "")
	over, more, straddles := entry(2, 4, 8, 0, planNow.Add(-time.Minute)), entry(5, 6, 8, 9, planNow.Add(-time.Minute)), entry(0, 1, 8, 0, planNow.Add(-time.Minute))
	straddles.End = day("2026-12-02")
	past := entry(-3, 1, 30, 0, planNow.Add(-time.Minute)) // October's: that period is over
	fc.configMaps[kernel.DefaultConfirmationsName] = confirmedDocument(t, past, over, more, straddles)
	r := confirmBooks(t, fc, nil, output.ModeHuman, "", flags...)
	r.pushed(t)
	for _, said := range []string{
		"USD 8.00 for 2026-11-02..2026-11-04 was in the document of confirmed figures and is left out: TechnoCore has a figure for days that overlap these, and uses one figure for a day.",
		"USD 8.00 (USD 9.00 of it for data that strangers sent to the public address) for 2026-11-05..2026-11-06 was in the document of confirmed figures and is left out: TechnoCore cannot use it (",
		"USD 8.00 for 2026-10-31..2026-12-02 was in the document of confirmed figures and is left out: its days are not all in the current period.",
	} {
		if !strings.Contains(r.out, said) {
			t.Errorf("the result does not say %q:\n%s", said, r.out)
		}
	}
	if len(r.kept) != 1 || strings.Contains(r.out, "is kept") || strings.Contains(r.out, "30.00") {
		t.Errorf("recorded %+v\n%s", r.kept, r.out)
	}
}

// This machine's record can hold a figure that the instance does not: a run was
// cut off after it was saved, or this machine's clock was ahead and another
// machine corrected the figure since. Sending it along would correct the
// instance's without anybody having said so. The instance's figure stays, is
// recorded here, and both are named. It is never a dead end, for two such days
// and for the days themselves.
func TestConfirmTheInstancesFigureStaysOverTheRecords(t *testing.T) {
	theirs := []config.KernelConfirmation{entry(5, 6, 60, 0, planNow.Add(-2*time.Hour)), entry(6, 7, 12, 0, planNow.Add(-2*time.Hour))}
	for _, at := range []time.Time{planNow.Add(-time.Hour), planNow.Add(time.Minute), planNow.Add(2 * time.Hour)} {
		mine := []config.KernelConfirmation{entry(5, 6, 20, 0, at), entry(6, 7, 14, 3, at)}
		for _, inTheKernel := range []bool{true, false} {
			books := func() *fakeCluster {
				fc := booksCluster(t, checkpointOf(t, november(t, func(l *cost.Ledger) {
					for _, k := range theirs {
						if _, err := l.Confirm(costEntry(k)); inTheKernel && err != nil {
							t.Fatal(err)
						}
					}
				}), nil), "")
				if !inTheKernel {
					fc.configMaps[kernel.DefaultCheckpointName] = map[string]string{kernel.CheckpointKey(): checkpointOf(t, november(t, nil), nil)}
				}
				fc.configMaps[kernel.DefaultConfirmationsName] = confirmedDocument(t, theirs...)
				return fc
			}
			// Other days: both stay as the instance has them.
			flags := append([]string{"--amount", "10"}, novemberDays(7, 8)...)
			r := confirmBooks(t, books(), mine, output.ModeHuman, "", append(slices.Clone(flags), "-y")...)
			r.pushed(t)
			if len(r.kept) != 3 || r.kept[0] != theirs[0] || r.kept[1] != theirs[1] {
				t.Errorf("the record holds %+v; want the instance's two figures and the new one", r.kept)
			}
			if got := figuresIn(t, r.fc.applied[0]); !slices.Equal(got[:2], toCostConfirmations(theirs)) {
				t.Errorf("the document holds %+v; want the instance's two figures", got)
			}
			for _, said := range []string{"USD 60.00 for 2026-11-05..2026-11-06, entered at 2026-11-16T08:00:00Z, is kept, and not the USD 20.00, entered at " + plan.Time(at) + ", that",
				"USD 12.00 for 2026-11-06..2026-11-07, entered at 2026-11-16T08:00:00Z, is kept, and not the USD 14.00 (USD 3.00 of it for data that strangers sent to the public address), entered at"} {
				if !strings.Contains(r.out, said) {
					t.Errorf("the result does not say %q:\n%s", said, r.out)
				}
			}
			// What is written has to be what was planned.
			r = confirmBooks(t, books(), mine, output.ModeHuman, "", append(slices.Clone(flags), "--confirm")...)
			if r.err == nil || kindOf(r.err) != kindPlanChanged || !strings.Contains(r.err.Error(), "USD 60.00 for 2026-11-05..2026-11-06") || len(r.fc.applied) != 0 {
				t.Errorf("--confirm = %v, applying %d streams", r.err, len(r.fc.applied))
			}
			// The days themselves: the instance's figure is the one that is
			// corrected, and entering it again changes nothing.
			again := append([]string{"-y", "--amount", "60"}, novemberDays(5, 6)...)
			r = confirmBooks(t, books(), mine, output.ModeHuman, "", again...)
			r.pushed(t)
			if got := figuresIn(t, r.fc.applied[0]); len(got) != 2 || !got[0].EnteredAt.Equal(theirs[0].EnteredAt) || got[0].USD != 60 || got[1].USD != 12 ||
				!strings.Contains(r.out, "The instance held this figure for these days already, entered at 2026-11-16T08:00:00Z. Its time stays.") || strings.Contains(r.out, "This replaces") {
				t.Errorf("the same figure again writes %+v:\n%s", got, r.out)
			}
			r = confirmBooks(t, books(), mine, output.ModeHuman, "y\ny\n", append([]string{"--amount", "20"}, novemberDays(5, 6)...)...)
			r.pushed(t)
			if !strings.Contains(r.errb, "This replaces the USD 60.00 recorded for 2026-11-05..2026-11-06, entered at 2026-11-16T08:00:00Z.\nThis correction lowers") {
				t.Errorf("the question does not name the instance's figure:\n%s", r.errb)
			}
		}
	}

	// Days that overlap: which of the two is right is not farcast's to say.
	fc := booksCluster(t, checkpointOf(t, november(t, nil), nil), "")
	fc.configMaps[kernel.DefaultConfirmationsName] = confirmedDocument(t, theirs[0])
	confirmBooks(t, fc, []config.KernelConfirmation{entry(4, 6, 20, 0, planNow.Add(-time.Hour))}, output.ModeHuman, "", append([]string{"-y", "--amount", "10"}, novemberDays(7, 8)...)...).
		refused(t, fmt.Sprintf(msgRecordOverlaps, "p41", "USD 60.00", "2026-11-05..2026-11-06", "USD 20.00", "2026-11-04..2026-11-06"), 1)
}

// A run that was cut off between the record and the push leaves a figure in the
// record that the instance never had. A plan names that one as the figure it
// replaces, so its digest is no answer to lowering the instance's.
func TestConfirmAPlanFromARecordThatNeverArrived(t *testing.T) {
	theirs, mine := entry(5, 6, 60, 0, planNow.Add(-2*time.Hour)), entry(5, 6, 9, 0, planNow.Add(-time.Hour))
	books := func() *fakeCluster {
		fc := booksCluster(t, checkpointOf(t, november(t, nil), nil), "")
		fc.configMaps[kernel.DefaultConfirmationsName] = confirmedDocument(t, theirs)
		return fc
	}
	flags := func(amount string) []string {
		return append([]string{"--amount", amount}, append(novemberDays(5, 6), "--confirm")...)
	}
	r := confirmBooks(t, books(), []config.KernelConfirmation{mine}, output.ModeHuman, "", flags("10")...)
	if r.err == nil || !strings.HasPrefix(r.err.Error(), `instance "p41" holds USD 60.00 for 2026-11-05..2026-11-06, and the plan,`) || len(r.fc.applied) != 0 {
		t.Errorf("--confirm = %v, applying %d streams", r.err, len(r.fc.applied))
	}
	confirmBooks(t, books(), []config.KernelConfirmation{mine}, output.ModeHuman, "", flags("61")...).pushed(t)

	// The same bill entered on both machines is one the plan can name, whichever
	// of the two was entered first.
	for _, at := range []time.Duration{-3 * time.Hour, -time.Minute} {
		mine = theirs
		mine.EnteredAt = planNow.Add(at)
		confirmBooks(t, books(), []config.KernelConfirmation{mine}, output.ModeHuman, "", flags("10")...).pushed(t)
	}
}

// A figure that was corrected by mistake is entered again. The checkpoint, or
// another machine's record, holds an older entry with the same amount. The
// kernel goes by the time and not by the amount, so the newest entry stays when
// that other machine enters other days.
func TestConfirmKeepsAFigureThatWasEnteredAgain(t *testing.T) {
	first, wrong, again := entry(5, 6, 60, 0, planNow.Add(-3*time.Hour)), entry(5, 6, 10, 0, planNow.Add(-2*time.Hour)), entry(5, 6, 60, 0, planNow.Add(-time.Hour))
	for _, row := range []struct {
		name             string
		looked, recorded config.KernelConfirmation
	}{
		{"the kernel holds the wrong one", wrong, first},
		{"the kernel is away and holds the first", first, wrong},
		{"the kernel holds the first, and so does the record", first, first},
	} {
		t.Run(row.name, func(t *testing.T) {
			for _, mode := range []string{"-y", "--confirm", ""} {
				before := november(t, func(l *cost.Ledger) {
					if _, err := l.Confirm(costEntry(row.looked)); err != nil {
						t.Fatal(err)
					}
				})
				fc := booksCluster(t, checkpointOf(t, before, nil), "")
				fc.configMaps[kernel.DefaultConfirmationsName] = confirmedDocument(t, again)
				flags, answer := append([]string{"--amount", "10"}, novemberDays(7, 8)...), "y\n"
				if mode != "" {
					flags, answer = append(flags, mode), ""
				}
				r := confirmBooks(t, fc, []config.KernelConfirmation{row.recorded}, output.ModeHuman, answer, flags...)
				if mode == "--confirm" && row.recorded == wrong {
					if r.err == nil || kindOf(r.err) != kindPlanChanged || len(fc.applied) != 0 {
						t.Errorf("--confirm = %v, applying %d streams", r.err, len(fc.applied))
					}
					continue
				}
				r.pushed(t)
				held := taken(t, before, figuresIn(t, fc.applied[0])).Snapshot().Confirmations
				if len(held) != 2 || held[0] != costEntry(again) {
					t.Errorf("%s: the kernel holds %+v; want the figure that was entered last", mode, held)
				}
				if len(r.kept) != 2 || r.kept[0].USD != 60 || !r.kept[0].EnteredAt.Equal(again.EnteredAt) {
					t.Errorf("%s: the record holds %+v", mode, r.kept)
				}
			}
		})
	}
}

// The end of the result says what holds of every confirmed figure. This one
// takes the applications over the limit, and the kernel stops them for it.
func TestConfirmTheResultSaysWhatTheFigureCanDo(t *testing.T) {
	ends := fmt.Sprintf(textConfirmedCounts, "2026-11-16T10:00:00Z")
	run := func(amount, public string) confirmRun {
		r := confirmBooks(t, booksCluster(t, checkpointOf(t, november(t, nil), nil), "2026-11-02"), nil, output.ModeHuman, "y\n",
			append([]string{"--amount", amount, "--public-cost", public}, novemberDays(5, 6)...)...)
		r.pushed(t)
		return r
	}
	high := run("80", "0")
	apps := taken(t, november(t, nil), figuresIn(t, high.fc.applied[0])).Accrued()
	if !cost.Assess(apps.TotalForApps, 150, 0, planNow, day("2026-12-01")).Level.Acts() {
		t.Fatal("this test wants a bill that stops the applications")
	}
	if !strings.HasSuffix(high.out, "\n"+ends+"\n") {
		t.Errorf("the result does not end with what the figure does:\n%s", high.out)
	}
	if public := run("80", "5"); !strings.Contains(public.out, "\n  "+publicCostText("USD", plan.PublicCostFact{PublicCents: 500, RestCents: 7500})+"\n") {
		t.Errorf("the result does not name the bill's two parts:\n%s", public.out)
	} else if !strings.HasSuffix(public.out, "\n"+ends+"\n"+textConfirmedPublic+"\n") {
		t.Errorf("the result does not say what the public part does:\n%s", public.out)
	}
	// Where nothing was compared before the push, the end says what happens
	// beyond the clamp, and the ledger does that in both directions.
	for amount, counts := range map[string]float64{"80": 90 + 80, "4": 90 + 10} {
		r := confirmBooks(t, booksCluster(t, checkpointOf(t, november(t, nil), nil), ""), nil, output.ModeHuman, "", append([]string{"-y", "--amount", amount}, novemberDays(5, 6)...)...)
		r.pushed(t)
		if a := taken(t, november(t, nil), figuresIn(t, r.fc.applied[0])).Accrued(); cents(a.TotalForApps) != cents(counts) {
			t.Errorf("a first bill of %s counts %v; want %v", amount, a.TotalForApps, counts)
		}
		if !strings.HasSuffix(r.out, "\n"+ends+"\n"+textConfirmedLarger+"\n") {
			t.Errorf("a first bill of %s does not say that the larger of the two counts:\n%s", amount, r.out)
		}
	}
	// Beyond the clamp in both directions the larger of the two counts, and the
	// other days are estimated as they were.
	for _, row := range []struct {
		amount, public string
		counts         float64
		said           string
	}{
		{"80", "0", 90 + 80, textDiscrepancy},
		{"4", "0", 90 + 10, textDiscrepancy},
		{"80", "79", 90 + 10, textDiscrepancyPublic},
		{"80", "5", 90 + 75, textDiscrepancyPublic},
	} {
		r := run(row.amount, row.public)
		a := taken(t, november(t, nil), figuresIn(t, r.fc.applied[0])).Accrued()
		if cents(a.TotalForApps) != cents(row.counts) || a.Calibration != 1 || len(a.Discrepancies) != 1 {
			t.Errorf("a bill of %s, %s of it public, counts %v, calibrated by %v", row.amount, row.public, a.TotalForApps, a.Calibration)
		}
		if said := fmt.Sprintf(row.said, a.Discrepancies[0]); !strings.Contains(r.out, said) {
			t.Errorf("a bill of %s, %s of it public, does not say %q:\n%s", row.amount, row.public, said, r.out)
		}
	}
	if r := run("11", "0"); strings.Contains(r.out, "factor of two") {
		t.Errorf("a bill within the clamp is said to disagree:\n%s", r.out)
	}
}

// A question names two decimals, so an amount that has more is refused before
// it: the public part always, and --amount in a terminal. --yes and a plan take
// --amount as it is, as before.
func TestConfirmAsksInWholeCents(t *testing.T) {
	books := func() *fakeCluster {
		return booksCluster(t, checkpointOf(t, november(t, nil), nil), "2026-11-02")
	}
	days := novemberDays(5, 6)
	for _, public := range []string{"0.004", "2.715", "1e-9"} {
		for _, mode := range [][]string{{"-y"}, {"--plan"}, nil} {
			v, _ := strconv.ParseFloat(public, 64)
			r := confirmBooks(t, books(), nil, output.ModeHuman, "y\n", slices.Concat(days, []string{"--amount", "30", "--public-cost", public}, mode)...)
			r.refused(t, fmt.Sprintf(msgPublicCostNotCents, v), 2)
		}
	}
	confirmBooks(t, books(), nil, output.ModeHuman, "y\n", append([]string{"--amount", "10", "--public-cost", "10.004"}, days...)...).
		refused(t, fmt.Sprintf(msgPublicCostNotCents, 10.004), 2)
	r := confirmBooks(t, books(), nil, output.ModeHuman, "y\n", append([]string{"--amount", "2.715", "--public-cost", "0"}, days...)...)
	r.refused(t, fmt.Sprintf(msgAmountNotCents, "2.715"), 2)
	if r.errb != "" {
		t.Errorf("it asked before it refused:\n%s", r.errb)
	}
	r = confirmBooks(t, books(), nil, output.ModeHuman, "", append([]string{"-y", "--amount", "12.715", "--public-cost", "0"}, days...)...)
	r.pushed(t)
	if r.kept[0].USD != 12.715 {
		t.Errorf("--yes recorded %v", r.kept[0].USD)
	}
	for _, v := range []float64{0, 0.01, 0.07, 0.29, 1.1, 2.3, 1234567.89, maxAmount - 0.01, 19.99} {
		if !wholeCents(v) {
			t.Errorf("%v is a whole number of cents", v)
		}
	}
}

// Two machines with clocks that differ, a kernel that looks and stores its
// checkpoint when it likes, random days, amounts and consents, answers that are
// lost. Whatever a run says it did is what the kernel's own
// ledger makes of the documents: a figure it accepted is held, no figure that
// was accepted is lost, --yes lowers nothing that was in force, and a terminal is
// asked with the ledger's two figures. A refused run leaves its record alone.
func TestConfirmTwoMachinesAgainstTheKernelsLedger(t *testing.T) {
	counts := map[string]int{}
	for seed := range uint64(60) {
		rng := rand.New(rand.NewPCG(seed, 7))
		// In half of the runs one of five amounts, so that the same one comes
		// again for the same days.
		amount := func(rng *rand.Rand) float64 { return float64(rng.IntN(4000)) / 100 }
		if seed%2 == 0 {
			amount = func(rng *rand.Rand) float64 { return []float64{4, 9.5, 21, 28, 39.99}[rng.IntN(5)] }
		}
		since := ""
		if seed%3 != 0 {
			since = "2026-11-02"
		}
		live := taken(t, november(t, func(l *cost.Ledger) {
			if since != "" && seed%2 == 0 {
				for d := range 10 {
					l.AccrueTraffic(day("2026-11-01").AddDate(0, 0, d).Add(time.Hour), rng.Float64()*4, rng.Float64()*3)
				}
			}
		}))
		cl := &figuresCluster{fakeCluster: booksCluster(t, checkpointOf(t, live.Snapshot(), nil), since)}
		machines := []config.Dir{config.Dir(t.TempDir()), config.Dir(t.TempDir())}
		for _, dir := range machines {
			kernelInstance(t, dir, "p41")
		}
		skew := []time.Duration{0, time.Duration(rng.IntN(240)-120) * time.Second}
		accepted := map[[2]time.Time]cost.Confirmation{}
		for step := range 25 {
			now := planNow.Add(time.Duration(step) * time.Minute)
			look := func() {
				if len(cl.configMaps[kernel.DefaultConfirmationsName]) == 0 {
					return
				}
				for _, k := range cl.figures(t) {
					if !k.EnteredAt.After(now) {
						_, _ = live.Confirm(k)
					}
				}
			}
			if rng.IntN(2) == 0 {
				look()
			}
			if rng.IntN(3) == 0 {
				cl.configMaps[kernel.DefaultCheckpointName] = map[string]string{kernel.CheckpointKey(): checkpointOf(t, live.Snapshot(), func(cp *kernel.Checkpoint) {
					cp.Observed.At, cp.Last = now, now
				})}
			}
			from := 1 + rng.IntN(9)
			next := entry(from, from+1+rng.IntN(2), amount(rng), 0, time.Time{})
			machine, ask := rng.IntN(2), rng.IntN(2) == 0
			if ask && since != "" && rng.IntN(2) == 0 {
				next.PublicUSD = float64(int(next.USD*rng.Float64()*100)) / 100
			}
			flags := []string{"--amount", fmt.Sprint(next.USD), "--from", next.Start.Format(time.DateOnly), "--to", next.End.Format(time.DateOnly)}
			if since != "" {
				flags = append(flags, "--public-cost", fmt.Sprint(next.PublicUSD))
			}
			answer := "y\ny\n"
			if !ask {
				answer, flags = "", append(flags, "-y")
			}
			var document []cost.Confirmation
			if len(cl.configMaps[kernel.DefaultConfirmationsName]) > 0 {
				document = cl.figures(t)
			}
			cl.lost, cl.applied = nil, nil
			if rng.IntN(8) == 0 {
				cl.lost = context.DeadlineExceeded
			}
			record := filepath.Join(machines[machine].InstancePath("p41"), "metadata.yaml")
			was, err := os.ReadFile(record)
			if err != nil {
				t.Fatal(err)
			}
			clock := now.Add(skew[machine]).Truncate(time.Second)
			out, errb, err := confirmOn(t, machines[machine], cl, clock, answer, flags...)
			at := fmt.Sprintf("seed %d step %d, %q: ", seed, step, flags)
			counts["runs"]++
			if err != nil {
				counts["refused"]++
				if is, _ := os.ReadFile(record); string(is) != string(was) {
					t.Errorf("%sa run that failed (%v) changed the record", at, err)
				}
			}
			if len(cl.applied) == 0 {
				if err == nil {
					t.Errorf("%sno error, and nothing applied:\n%s", at, out)
				}
				continue
			}
			counts["applied"]++
			before := taken(t, live.Snapshot(), document)
			after := taken(t, before.Snapshot(), cl.figures(t))
			held := after.Snapshot().Confirmations
			days := sameDaysAs(costEntry(next))
			i := slices.IndexFunc(held, days)
			if i < 0 || held[i].USD != next.USD || held[i].PublicUSD != next.PublicUSD {
				t.Errorf("%saccepted, and the kernel skips it: %+v\n%s", at, held, out)
				continue
			}
			accepted[[2]time.Time{next.Start, next.End}] = held[i]
			for _, k := range accepted {
				if !slices.ContainsFunc(held, func(o cost.Confirmation) bool { return sameDaysAs(k)(o) && sameFigure(k, o) }) {
					t.Errorf("%slost %s for %s", at, figureText("USD", k), daysText(k))
				}
			}
			corrects := slices.ContainsFunc(before.Snapshot().Confirmations, days)
			if lowered := cents(after.Accrued().TotalForApps) < cents(before.Accrued().TotalForApps); corrects && lowered {
				counts["lowered"]++
				// Every figure is taken here, whatever its time. Where one is dated a
				// little ahead, that pair is the last of the two that are named.
				said := fmt.Sprintf("from %s to %s. Record it?", appsMoney(before), appsMoney(after))
				if !ask {
					t.Errorf("%s--yes lowered %s to %s", at, appsMoney(before), appsMoney(after))
				} else if !strings.Contains(errb, said) {
					t.Errorf("%sthe question is not %q:\n%s", at, said, errb)
				}
			}
			if strings.Contains(out, "is kept") {
				counts["kept another's"]++
			}
		}
	}
	for _, happened := range []string{"refused", "applied", "lowered", "kept another's"} {
		if counts[happened] < 20 {
			t.Errorf("the runs tried too little: %v", counts)
		}
	}
	t.Logf("%v", counts)
}
