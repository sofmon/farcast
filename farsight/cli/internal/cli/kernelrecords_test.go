package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/technocore/kernel"
	tkube "github.com/sofmon/farcast/technocore/kube"
)

// emptyRecords is farcast-system as kernel deploy leaves it on an instance
// whose operator has published and confirmed nothing.
func emptyRecords(t *testing.T) map[string]map[string]string {
	t.Helper()
	fc := &fakeCluster{}
	if made, err := createKernelRecords(t.Context(), fc); err != nil || !made {
		t.Fatal(made, err)
	}
	if got := slices.Sorted(maps.Keys(fc.configMaps)); !slices.Equal(got, []string{"farcast-routes", "technocore-confirmed"}) {
		t.Fatalf("kernel deploy's records are %q", got)
	}
	return fc.configMaps
}

// The two records are there before the kernel gets its rights, which let it
// make a ConfigMap of any name that is free. One that is there stays as it is:
// applied, an empty one would close every site and forget every bill.
func TestKernelDeployCreatesItsRecordsFirst(t *testing.T) {
	inUse := map[string]map[string]string{
		routes.ConfigMapName:            {routes.Key: recordOf(t)},
		kernel.DefaultConfirmationsName: confirmedDocument(t, entry(1, 2, 5, 0, planNow)),
	}
	for _, row := range []struct {
		name string
		has  map[string]map[string]string
		want map[string]map[string]string
	}{
		{"a new instance", nil, emptyRecords(t)},
		{"both in use", inUse, inUse},
		{"one of them in use", map[string]map[string]string{routes.ConfigMapName: inUse[routes.ConfigMapName]}, map[string]map[string]string{
			routes.ConfigMapName:            inUse[routes.ConfigMapName],
			kernel.DefaultConfirmationsName: emptyRecords(t)[kernel.DefaultConfirmationsName],
		}},
	} {
		t.Run(row.name, func(t *testing.T) {
			dir := config.Dir(t.TempDir())
			connectedInstance(t, dir, "p41")
			var calls []string
			fc := &fakeCluster{log: &calls, configMaps: maps.Clone(row.has)}
			env, _ := testEnv(dir, output.ModeHuman)
			if err := testKernelDeploy(fc, &fakeBuilder{}).Run(t.Context(), env, []string{"p41"}); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(fc.configMaps, row.want) {
				t.Errorf("the instance's records are %v, want %v", fc.configMaps, row.want)
			}
			if len(calls) != 3 || calls[0] != "create ConfigMap/farcast-routes" || calls[1] != "create ConfigMap/technocore-confirmed" ||
				!strings.HasPrefix(calls[2], "apply Namespace/farcast-system ") || !strings.Contains(calls[2], " Role/technocore-ledger ") {
				t.Errorf("kernel deploy wrote %q; want both records, then the stream that holds the kernel's rights", calls)
			}
			for _, name := range []string{routes.ConfigMapName, kernel.DefaultConfirmationsName} {
				if strings.Contains(calls[2], "ConfigMap/"+name) {
					t.Errorf("kernel deploy applies %s too, which would empty it: %q", name, calls[2])
				}
			}
		})
	}
}

// A record that cannot be made stops the deploy before the kernel gets its
// rights, and is a failed deploy like any other.
func TestARecordThatCannotBeCreatedStopsTheDeploy(t *testing.T) {
	refusal := &kube.APIError{Method: "POST", Path: "/api/v1/namespaces/farcast-system/configmaps", KubernetesStatus: true}
	refusal.Status.Code, refusal.Status.Reason = http.StatusForbidden, "Forbidden"
	for _, row := range []struct {
		name string
		err  error
		kind string
	}{
		{"refused", refusal, kindForbidden},
		{"another 409", conflict(), kindClusterRejected},
		{"no answer", errors.New("the connection was lost"), kindInternal},
	} {
		t.Run(row.name, func(t *testing.T) {
			dir := config.Dir(t.TempDir())
			connectedInstance(t, dir, "p41")
			fc := &fakeCluster{createErr: row.err}
			env, _ := testEnv(dir, output.ModeHuman)
			err := testKernelDeploy(fc, &fakeBuilder{}).Run(t.Context(), env, []string{"p41"})
			if err == nil || !strings.Contains(err.Error(), "deploy the kernel: create the empty record farcast-system/farcast-routes: ") ||
				kindOf(classified(err)) != row.kind {
				t.Fatalf("kernel deploy = %v (%s)", err, kindOf(classified(err)))
			}
			if len(fc.applied) != 0 {
				t.Errorf("it applied %d streams after that", len(fc.applied))
			}
			meta, err := dir.LoadInstanceMetadata("p41")
			if err != nil {
				t.Fatal(err)
			}
			if meta.Kernel == nil || requireKernel("p41", meta, "this") == nil {
				t.Errorf("the record says %+v; want a kernel that was not applied", meta.Kernel)
			}
		})
	}
}

// The plan binds both, before the documents it applies, and says that one that
// is there stays.
func TestTheKernelPlanBindsItsRecords(t *testing.T) {
	row := planCommandNamed(t, "kernel deploy", "the carried image")
	_, dir := planFixture(t, row)
	doc, _ := runPlan(t, dir, row, output.ModeJSON)
	var writes []plan.WriteFact
	for _, f := range decodedBound(t, doc).Facts {
		if w, ok := f.(plan.WriteFact); ok {
			writes = append(writes, w)
		}
	}
	records, err := kernelRecords()
	if err != nil {
		t.Fatal(err)
	}
	if len(writes) < 3 || writes[2].Method != plan.WriteApply {
		t.Fatalf("the plan writes %+v", writes)
	}
	for i, r := range records {
		sum := sha256.Sum256(r.doc)
		want := plan.WriteFact{Type: plan.TypeWrite, API: "v1", Kind: "ConfigMap", Namespace: "farcast-system", Name: r.name,
			Method: plan.WriteCreateMissing, SHA256: hex.EncodeToString(sum[:])}
		if writes[i] != want {
			t.Errorf("the plan's write %d is %+v, want %+v", i, writes[i], want)
		}
		if line := writeLine(writes[i]); line != "write: create_if_missing ConfigMap farcast-system/"+r.name+
			" (v1), empty; one that is there stays as it is, force: no, sha256 "+want.SHA256 {
			t.Errorf("it is shown as %q", line)
		}
	}
}

// An empty record is no published site and no confirmed bill. Every command
// that reads one does what it does on an instance that has none.
func TestTheEmptyRecordsSayNothing(t *testing.T) {
	t.Run("kernel confirm needs no second amount", func(t *testing.T) {
		fc := booksCluster(t, checkpointOf(t, november(t, nil), nil), "")
		maps.Copy(fc.configMaps, emptyRecords(t))
		confirmBooks(t, fc, nil, output.ModeHuman, "", append([]string{"-y", "--amount", "10"}, novemberDays(4, 6)...)...).pushed(t)
	})
	t.Run("and refuses one", func(t *testing.T) {
		args := append([]string{"--amount", "10", "--public-cost", "4"}, novemberDays(4, 6)...)
		for name, records := range map[string]map[string]map[string]string{"empty": emptyRecords(t), "none": nil} {
			fc := booksCluster(t, checkpointOf(t, november(t, nil), nil), "")
			maps.Copy(fc.configMaps, records)
			// A terminal's yes: --yes refuses a second amount before it reads any
			// record.
			r := confirmBooks(t, fc, nil, output.ModeHuman, "y", args...)
			if r.err == nil || !strings.Contains(r.err.Error(), fmt.Sprintf(msgPublicCostNoAddress, "p41")) {
				t.Errorf("records %s: %v", name, r.err)
			}
		}
	})
	t.Run("run and storage deploy", func(t *testing.T) {
		fc := &fakeCluster{configMaps: emptyRecords(t)}
		doc, _, err := readRoutes(t.Context(), fc)
		if err != nil || doc.EverPublished() || len(doc.Routes) != 0 {
			t.Errorf("run reads %+v, %v", doc, err)
		}
		if _, refused, err := refuseForForm(t.Context(), fc, "p41"); refused != nil || err != nil {
			t.Errorf("storage deploy is refused: %v, %v", refused, err)
		}
	})
}

// Two machines that enter a first figure at the same moment. Each
// read the document before the other wrote. The empty one has a version, so
// the second write is refused, and the first figure is not lost.
func TestTwoFirstFiguresAtOnce(t *testing.T) {
	books := booksCluster(t, checkpointOf(t, november(t, nil), nil), "")
	maps.Copy(books.configMaps, emptyRecords(t))
	fc := &figuresCluster{fakeCluster: books, version: 1}
	other := entry(1, 2, 5, 0, planNow)
	fc.between = func() { fc.hold(toCostConfirmations([]config.KernelConfirmation{other}), nil) }

	dir := config.Dir(t.TempDir())
	kernelInstance(t, dir, "p41")
	_, _, err := confirmOn(t, dir, fc, planNow, "", append([]string{"-y", "--amount", "10"}, novemberDays(4, 6)...)...)
	if !errors.Is(err, tkube.ErrConflict) {
		t.Fatalf("the second machine's first figure = %v; want it refused at the version it read", err)
	}
	if got := fc.configMaps[kernel.DefaultConfirmationsName]; !reflect.DeepEqual(got, confirmedDocument(t, other)) {
		t.Errorf("the instance holds %v; want the first machine's figure", got)
	}
}

// The empty record that kernel deploy makes is the same for an instance that
// never published and for one whose record somebody deleted. TechnoCore knows
// better, and the operator hears of it.
func TestKernelDeploySaysThatTheRouteRecordWasLost(t *testing.T) {
	published := func(cp *kernel.Checkpoint) { cp.Public = &kernel.PublicLedger{Revision: 4} }
	lost := fmt.Sprintf(msgRoutesRemade, "p41", "p41")
	for _, row := range []struct {
		name       string
		checkpoint string
		record     string
		readErr    error
		noKernel   bool
		want       string
	}{
		{name: "a new instance", noKernel: true},
		{name: "a new instance that does not answer once", noKernel: true, readErr: errors.New("connection reset by peer")},
		{name: "TechnoCore was there, and its checkpoint cannot be read", readErr: errors.New("connection reset by peer"), want: "(read TechnoCore's checkpoint: connection reset by peer), so nobody can say whether something was public before"},
		{name: "an entrance runs, and TechnoCore never saw a record", want: lost,
			checkpoint: checkpointOf(t, november(t, nil), func(cp *kernel.Checkpoint) { cp.Public = &kernel.PublicLedger{} })},
		{name: "nothing was ever public", checkpoint: checkpointOf(t, november(t, nil), nil)},
		{name: "the record is there", checkpoint: checkpointOf(t, november(t, nil), published), record: recordOf(t)},
		{name: "it is gone", checkpoint: checkpointOf(t, november(t, nil), published), want: lost},
		{name: "a checkpoint that cannot be used", checkpoint: "{", want: "nobody can say whether something was public before. 'farcast publish check p41' looks again"},
	} {
		t.Run(row.name, func(t *testing.T) {
			dir := config.Dir(t.TempDir())
			connectedInstance(t, dir, "p41")
			fc := booksCluster(t, row.checkpoint, "")
			if row.record != "" {
				fc.configMaps[routes.ConfigMapName] = map[string]string{routes.Key: row.record}
			}
			if row.readErr != nil {
				fc.configMapErrs = map[string]error{kernel.DefaultCheckpointName: row.readErr}
			}
			if !row.noKernel {
				fc.kernelArgs = kernelArguments("50")
			}
			env, _, stderr := testEnvBoth(dir, output.ModeHuman)
			if err := testKernelDeploy(fc, &fakeBuilder{}).Run(t.Context(), env, []string{"p41"}); err != nil {
				t.Fatal(err)
			}
			if got := stderr.String(); row.want == "" && strings.Contains(got, "just made an empty one") || !strings.Contains(got, row.want) {
				t.Errorf("it says %q, want %q", got, row.want)
			}
		})
	}
}

// The next run finds the empty record and has nothing to say, so this one says it
// also when it fails right after.
func TestKernelDeployThatFailsSaysThatTheRouteRecordWasLost(t *testing.T) {
	dir := config.Dir(t.TempDir())
	connectedInstance(t, dir, "p41")
	fc := booksCluster(t, checkpointOf(t, november(t, nil), func(cp *kernel.Checkpoint) { cp.Public = &kernel.PublicLedger{Revision: 4} }), "")
	fc.createErr, fc.createErrFor = errors.New("the connection was lost"), kernel.DefaultConfirmationsName
	env, _, stderr := testEnvBoth(dir, output.ModeHuman)
	err := testKernelDeploy(fc, &fakeBuilder{}).Run(t.Context(), env, []string{"p41"})
	if err == nil || len(fc.applied) != 0 || !strings.Contains(stderr.String(), fmt.Sprintf(msgRoutesRemade, "p41", "p41")) {
		t.Errorf("it ended with %v after %d applies and said %q", err, len(fc.applied), stderr)
	}
}

// kernel confirm does not take that empty record for the truth either. It would
// count a stranger's flood toward stopping the applications.
func TestConfirmRefusesALostRouteRecord(t *testing.T) {
	saw := func(g kernel.PublicLedger, edit ...func(*kernel.Checkpoint)) string {
		return checkpointOf(t, november(t, nil), func(cp *kernel.Checkpoint) {
			cp.Public = &g
			for _, f := range edit {
				f(cp)
			}
		})
	}
	lost := fmt.Sprintf(msgConfirmRecordLost, "p41", "p41")
	for name, row := range map[string]struct{ checkpoint, says string }{
		"TechnoCore saw a record":     {saw(kernel.PublicLedger{Revision: 4}), lost},
		"TechnoCore saw an entrance":  {saw(kernel.PublicLedger{}), lost},
		"a newer checkpoint saw one":  {saw(kernel.PublicLedger{Revision: 4}, func(cp *kernel.Checkpoint) { cp.Version = 99 }), lost},
		"a checkpoint that is broken": {"{", "decide whether this one can be used"},
	} {
		for has, records := range map[string]map[string]map[string]string{"empty": emptyRecords(t), "none": nil} {
			for _, flags := range [][]string{{"-y"}, {"-y", "--public-cost", "0"}, {"--public-cost", "4"}} {
				fc := booksCluster(t, row.checkpoint, "")
				maps.Copy(fc.configMaps, records)
				r := confirmBooks(t, fc, nil, output.ModeHuman, "y\n", append(append([]string{"--amount", "10"}, flags...), novemberDays(4, 6)...)...)
				if r.err == nil || !strings.Contains(r.err.Error(), row.says) || kindOf(classified(r.err)) != kindDocumentUnreadable || len(r.fc.applied) != 0 {
					t.Errorf("%s, %s record, %v: %v (%s), after %d applies", name, has, flags, r.err, kindOf(classified(r.err)), len(r.fc.applied))
				}
			}
		}
	}
}

// A record that was written anew begins on the day it was written when nobody
// could ask TechnoCore. TechnoCore still knows the first day.
func TestConfirmTakesTheFirstDayFromTechnoCore(t *testing.T) {
	for since, needs := range map[string]bool{"2026-11-02": true, "2026-11-20": false, "": false, "1 November": false} {
		fc := booksCluster(t, checkpointOf(t, november(t, nil), func(cp *kernel.Checkpoint) {
			cp.Public = &kernel.PublicLedger{Revision: 4, PublishedSince: since}
		}), "2026-11-10")
		r := confirmBooks(t, fc, nil, output.ModeHuman, "", append([]string{"-y", "--amount", "10"}, novemberDays(5, 6)...)...)
		if needs {
			r.refused(t, fmt.Sprintf(msgPublicCostMissing, "p41", since, "USD 10.00"), 2)
		} else {
			r.pushed(t)
		}
	}
}
