package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/image"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/planck"
	"github.com/sofmon/farcast/technocore/cost"
	tcdeploy "github.com/sofmon/farcast/technocore/deploy"
	"github.com/sofmon/farcast/technocore/kernel"
	tkube "github.com/sofmon/farcast/technocore/kube"
)

// limitRig is a kernel deploy on p41, whose recorded limit is USD 50 a month,
// with no reader's route, a kernel running with that limit, no checkpoint and
// the deploy's flags parsed.
type limitRig struct {
	dir config.Dir
	fc  *fakeCluster
	fb  *fakeBuilder
	cmd *kernelDeployCommand
	// reads is who read the kernel's limit, in order: "reader" or "writer".
	reads []string
}

// limitReads is the cluster as one of the two opens it.
type limitReads struct {
	*fakeCluster
	who string
	rig *limitRig
}

func (l limitReads) ContainerArgs(ctx context.Context, namespace, deployment, container string) ([]string, bool, error) {
	l.rig.reads = append(l.rig.reads, l.who)
	return l.fakeCluster.ContainerArgs(ctx, namespace, deployment, container)
}

func newLimitRig(t *testing.T, flags ...string) *limitRig {
	t.Helper()
	r := &limitRig{dir: config.Dir(t.TempDir()), fc: booksCluster(t, "", ""), fb: &fakeBuilder{resolveFn: notFoundForTags}}
	meta := kernelInstance(t, r.dir, "p41")
	setTestRoutes(t, r.dir, meta, testRoutes{Reader: config.RouteNone})
	if err := r.dir.SaveInstanceMetadata("p41", meta); err != nil {
		t.Fatal(err)
	}
	r.fc.kernelArgs = limitArgs("50")
	r.again(t, flags...)
	return r
}

// limitArgs are the arguments of a kernel that has limit.
func limitArgs(limit string) []string {
	return []string{"serve", "--instance=p41", "--cost-limit=" + limit, "--cost-currency=USD", "--cost-period=monthly"}
}

// again is the next command on the same instance.
func (r *limitRig) again(t *testing.T, flags ...string) {
	t.Helper()
	r.cmd = withFlags(t, testKernelDeploy(r.fc, r.fb), flags...)
	r.cmd.deployer.now = planClock
	r.cmd.newPlanReader = func(clusterRef) (kernelDeployReader, error) { return limitReads{r.fc, "reader", r}, nil }
	r.cmd.deployer.newCluster = func(clusterRef) (clusterApplier, error) { return limitReads{r.fc, "writer", r}, nil }
	r.reads = nil
}

// record changes p41's record.
func (r *limitRig) record(t *testing.T, edit func(*config.InstanceMetadata)) {
	t.Helper()
	if _, err := r.dir.UpdateInstanceMetadata("p41", func(m *config.InstanceMetadata) error {
		edit(m)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// grantReader gives p41 a reader that 'reader grant' has verified.
func (r *limitRig) grantReader(t *testing.T) {
	t.Helper()
	grantedReader(t, r.dir, "p41")
	r.record(t, func(m *config.InstanceMetadata) {
		setTestRoutes(t, r.dir, m, testRoutes{Reader: config.RouteUploadedKey})
	})
}

// counted puts a checkpoint into the cluster.
func (r *limitRig) counted(t *testing.T, ledger cost.Snapshot, edit func(*kernel.Checkpoint)) {
	t.Helper()
	r.fc.configMaps[kernel.DefaultCheckpointName] = map[string]string{kernel.CheckpointKey(): checkpointOf(t, ledger, edit)}
}

// run runs the command, in a terminal that answers answer, or with none for "".
func (r *limitRig) run(t *testing.T, mode output.Mode, answer string) (stdout, stderr string, err error) {
	t.Helper()
	env, out, errb := testEnvBoth(r.dir, mode)
	setInteractive(t, answer != "")
	env.In = iotest.OneByteReader(strings.NewReader(answer))
	err = r.cmd.Run(t.Context(), env, []string{"p41"})
	return out.String(), errb.String(), err
}

func (r *limitRig) recorded(t *testing.T) (instance, kernelLimit float64) {
	t.Helper()
	meta, err := r.dir.LoadInstanceMetadata("p41")
	if err != nil {
		t.Fatal(err)
	}
	return meta.CostLimit.Amount, meta.Kernel.Limit
}

// limitFactOf is the cost_limit fact of the plan the command printed, and nil
// when it has none.
func limitFactOf(t *testing.T, printed string) *plan.CostLimitFact {
	t.Helper()
	for _, f := range decodedBound(t, printedDocument(t, []byte(printed))).Facts {
		if l, ok := f.(plan.CostLimitFact); ok {
			return &l
		}
	}
	return nil
}

// costLimitRefusalNamesThePlan is TestNonInteractiveRefusalsNameThePlan's rows
// for a changed cost limit (ADR 0026 decision 10). --cost-limit with another
// amount than the recorded is refused under --yes, and with no terminal to ask
// at, with nothing opened, read or written. A kernel with another limit than the
// recorded one is found by the first read under --yes, and refused with nothing
// ensured, pushed or applied.
func costLimitRefusalNamesThePlan(t *testing.T) {
	for _, row := range []struct {
		flags []string
		to    string
	}{{[]string{"--cost-limit", "80", "-y"}, "80.00"}, {[]string{"--cost-limit", "80"}, "80.00"}, {[]string{"--cost-limit", "20", "--yes"}, "20.00"}} {
		r := newLimitRig(t, row.flags...)
		r.cmd.deployer.newCluster = func(clusterRef) (clusterApplier, error) {
			t.Errorf("%q opened the writer", row.flags)
			return nil, errors.New("test: opened")
		}
		r.cmd.deployer.openProvider = func(*config.InstanceMetadata, roleSource) (planck.Provider, error) {
			t.Errorf("%q opened the provider", row.flags)
			return nil, errors.New("test: opened")
		}
		want := fmt.Sprintf(msgCostLimitNeverYes, "USD 50.00/monthly", "USD "+row.to+"/monthly")
		if _, _, err := r.run(t, output.ModeHuman, ""); err == nil || err.Error() != want || exitCodeOf(err) != 2 {
			t.Errorf("kernel deploy %q = %v (exit %d); want %q", row.flags, err, exitCodeOf(err), want)
		}
		if limit, _ := r.recorded(t); limit != 50 {
			t.Errorf("kernel deploy %q recorded the limit %v", row.flags, limit)
		}
	}

	notStated := fmt.Sprintf(msgKernelLimitUnknownYes, "its Deployment states no limit in USD/monthly that farcast can read", "USD 50.00/monthly")
	for _, flags := range [][]string{{"-y"}, {"-y", "--cost-limit", "50"}, {"--yes", "--interval", "1m"}} {
		for _, row := range []struct {
			name string
			args []string
			want string
		}{
			{"a lower limit", limitArgs("20"), fmt.Sprintf(msgKernelLimitNeverYes, "USD 20.00/monthly", "USD 50.00/monthly", "to keep the kernel's limit, give --cost-limit 20.00")},
			{"a higher limit", limitArgs("80.5"), fmt.Sprintf(msgKernelLimitNeverYes, "USD 80.50/monthly", "USD 50.00/monthly", "to keep the kernel's limit, give --cost-limit 80.50")},
			{"a part of a cent", limitArgs("49.999"), fmt.Sprintf(msgKernelLimitNeverYes, "USD 49.999/monthly", "USD 50.00/monthly",
				"no --cost-limit keeps the kernel's limit of USD 49.999/monthly: it takes whole cents only, and less than 10000000000000")},
			{"no limit stated", []string{"serve"}, notStated},
		} {
			r := newLimitRig(t, flags...)
			r.fc.kernelArgs = row.args
			_, errb, err := r.run(t, output.ModeHuman, "")
			if err == nil || err.Error() != row.want || exitCodeOf(err) != 2 || errb != "" {
				t.Errorf("%s: kernel deploy %q = %v (exit %d), said %q\nwant %q", row.name, flags, err, exitCodeOf(err), errb, row.want)
			}
			if len(r.fc.applied)+len(r.fb.embedded)+len(r.fb.built) != 0 || !slices.Equal(r.fc.kernelArgs, row.args) || !slices.Equal(r.reads, []string{"writer"}) {
				t.Errorf("%s: kernel deploy %q applied %d streams, pushed %d and built %d images, read as %q", row.name, flags,
					len(r.fc.applied), len(r.fb.embedded), len(r.fb.built), r.reads)
			}
			if limit, held := r.recorded(t); limit != 50 || held != 50 {
				t.Errorf("%s: kernel deploy %q recorded %v and %v", row.name, flags, limit, held)
			}
		}
	}
}

// The amount passes install's checks, and is whole cents, which install does
// not ask.
func TestCostLimitIsCheckedAsInstallChecksIt(t *testing.T) {
	for value, want := range map[string]string{
		"0": msgCostLimitNotPositive, "-5": msgCostLimitNotPositive, "NaN": msgCostLimitNotFinite, "+Inf": msgCostLimitNotFinite,
		"1e13":  fmt.Sprintf(msgCostLimitTooLarge, 1e13),
		"0.001": "--cost-limit must be at least 0.01, got 0.001", "0.009999": "--cost-limit must be at least 0.01, got 0.009999",
		"50.004": "--cost-limit must be a whole number of cents, got 50.004", "49.999": "--cost-limit must be a whole number of cents, got 49.999",
		"0.015": "--cost-limit must be a whole number of cents, got 0.015",
	} {
		for _, mode := range [][]string{{"--plan"}, {"-y"}, nil} {
			r := newLimitRig(t, append([]string{"--cost-limit", value}, mode...)...)
			if _, _, err := r.run(t, output.ModeHuman, "y\ny\n"); err == nil || err.Error() != want || exitCodeOf(err) != 2 || len(r.reads) != 0 {
				t.Errorf("--cost-limit %s %q = %v after %d reads; want %q", value, mode, err, len(r.reads), want)
			}
		}
	}
	for _, value := range []string{"0.01", "49.99", "1.1", "8.87", "1234567.89", "9999999999999.99"} {
		r := newLimitRig(t, "--cost-limit", value)
		if _, _, err := r.run(t, output.ModeHuman, "n\n"); err != nil {
			t.Errorf("--cost-limit %s = %v", value, err)
		}
	}
}

// Where the kernel has the recorded limit, a deploy that sets it says nothing
// about it: no question, no fact and no change of the digest, and what the
// kernel counted is not read. That holds for a limit with a part of a cent too,
// which install accepts, and no text about the limit alone rounds it.
func TestAnUnchangedLimitIsNoNews(t *testing.T) {
	for _, limit := range []float64{50, 50.004, 0.001, 1e6} {
		shown := exactAmount(limit)
		for _, flags := range [][]string{nil, {"--cost-limit", fmt.Sprint(limit)}} {
			rig := func(t *testing.T, extra ...string) *limitRig {
				r := newLimitRig(t, append(slices.Clone(flags), extra...)...)
				r.record(t, func(m *config.InstanceMetadata) { m.CostLimit.Amount, m.Kernel.Limit = limit, limit })
				r.fc.kernelArgs = limitArgs(fmt.Sprint(limit))
				return r
			}
			quiet := func(t *testing.T, how string, r *limitRig, out string, err error) {
				t.Helper()
				// The plan reads the route record, and the look that warns reads it
				// and the checkpoint.
				reads, maps := 1, []string{routes.ConfigMapName, routes.ConfigMapName, kernel.DefaultCheckpointName}
				if how != "--plan" {
					// The writer reads the limit once more before the apply. The
					// checkpoint is read once after the yes, when the deploy has just
					// made the route record, and never for the limit.
					reads, maps = 2, append(maps, kernel.DefaultCheckpointName)
				}
				if err != nil || len(r.reads) != reads || !slices.Equal(r.fc.mapReads, maps) || strings.Contains(out, "previous_") {
					t.Errorf("%v %q, %s: %v, the limit read as %q, the ConfigMaps %q:\n%s", limit, flags, how, err, r.reads, r.fc.mapReads, out)
				}
			}
			r := rig(t, "-y")
			out, _, err := r.run(t, output.ModeJSON, "")
			quiet(t, "--yes", r, out, err)
			if len(r.fc.applied) != 1 || !bytes.Contains(r.fc.applied[0], []byte(fmt.Sprintf("- --cost-limit=%v\n", limit))) {
				t.Errorf("%v %q: --yes applied %d streams, and not that limit", limit, flags, len(r.fc.applied))
			}
			if got, held := r.recorded(t); got != limit || held != limit {
				t.Errorf("%v %q: recorded as %v and %v", limit, flags, got, held)
			}

			// In a terminal, on both its paths, the one question is the cost's.
			for _, reader := range []bool{false, true} {
				r := rig(t)
				if reader {
					r.grantReader(t)
				}
				out, errb, err := r.run(t, output.ModeHuman, "y\n")
				quiet(t, "a terminal", r, out, err)
				if strings.Count(errb, "[y/N]") != 1 || !strings.Contains(errb, "reaches USD "+shown+"/monthly.") || !strings.Contains(out, "  limit      USD "+shown+"/monthly\n") {
					t.Errorf("%v %q, a granted reader %v: asked\n%s\nprinted\n%s", limit, flags, reader, errb, out)
				}
			}

			// The digest is that of an instance with no kernel, which has
			// nothing to compare.
			r = rig(t, "--plan")
			r.grantReader(t)
			with, _, err := r.run(t, output.ModeJSON, "")
			quiet(t, "--plan", r, with, err)
			r.fc.kernelArgs = nil
			without, _, err := r.run(t, output.ModeJSON, "")
			if a, b := printedDocument(t, []byte(with)), printedDocument(t, []byte(without)); err != nil || a.Digest != b.Digest || limitFactOf(t, with) != nil {
				t.Errorf("%v %q: the plan is %s with a kernel that agrees, %s with none, %v", limit, flags, a.Digest, b.Digest, err)
			}
		}
	}
	// The limit in the refusal with no terminal is not rounded either.
	r := newLimitRig(t)
	r.record(t, func(m *config.InstanceMetadata) { m.CostLimit.Amount = 1.004 })
	if _, errb, err := r.run(t, output.ModeHuman, ""); err == nil || !strings.HasPrefix(err.Error(), "the cost limit USD 1.004/monthly is below this instance's floor") ||
		!strings.Contains(errb, "\n  limit          USD 1.004/monthly\n") {
		t.Errorf("a recorded USD 1.004 with no terminal = %v\n%s", err, errb)
	}
}

// A changed limit is a question of its own: the kernel is rendered with it, and
// the record holds it only once the deploy has landed. So on both ways a
// terminal run is made: the summary path, whose writer reads the kernel's limit
// and what it counted after the first yes, and a granted reader's.
func TestCostLimitIsAskedOnItsOwn(t *testing.T) {
	for _, reader := range []bool{false, true} {
		t.Run(fmt.Sprintf("a granted reader is %v", reader), func(t *testing.T) {
			rig := func(t *testing.T) *limitRig {
				r := newLimitRig(t, "--cost-limit", "80")
				if reader {
					r.grantReader(t)
				}
				r.counted(t, november(t, nil), nil) // 100 counted, over the 80
				return r
			}
			question := `Change the cost limit of "p41" from USD 50.00/monthly to USD 80.00/monthly? [y/N]: `
			stops := "  it stops your applications, the most expensive first, and TechnoCore never starts them again\n"
			summary := fmt.Sprintf(msgLimitSummary, "USD 50.00/monthly", "USD 80.00/monthly")

			r := rig(t)
			r.fc.onApply = func() {
				if limit, held := r.recorded(t); limit != 50 || held != 50 {
					t.Errorf("while the deploy is under way the record says %v and %v; want the old limit", limit, held)
				}
			}
			out, errb, err := r.run(t, output.ModeJSON, "y\ny\n")
			if err != nil || len(r.fc.applied) != 1 {
				t.Fatalf("kernel deploy --cost-limit = %v, applying %d streams:\n%s", err, len(r.fc.applied), errb)
			}
			if !strings.Contains(errb, stops+question) || !strings.Contains(errb, "reaches USD 80.00/monthly.") || strings.Contains(errb, summary) == reader {
				t.Errorf("the questions do not say what the new limit is and does:\n%s", errb)
			}
			if !strings.Contains(string(r.fc.applied[0]), "- --cost-limit=80\n") {
				t.Errorf("the kernel is not given the new limit:\n%s", r.fc.applied[0])
			}
			if limit, held := r.recorded(t); limit != 80 || held != 80 {
				t.Errorf("the record says %v and %v after the deploy landed", limit, held)
			}
			// The plan's read, and the writer's once more before the apply.
			if want := map[bool][]string{true: {"reader", "writer"}, false: {"writer", "writer"}}[reader]; !slices.Equal(r.reads, want) {
				t.Errorf("the kernel's limit was read as %q; want %q", r.reads, want)
			}
			var res kernelDeployResult
			if err := json.Unmarshal([]byte(out), &res); err != nil {
				t.Fatal(err)
			}
			fifty := costLimitResult{Amount: 50, Currency: "USD", Period: "monthly"}
			if res.CostLimit.Amount != 80 || res.PreviousLimit == nil || *res.PreviousLimit != fifty || res.PreviousRecorded == nil || *res.PreviousRecorded != fifty || res.PreviousUnknown {
				t.Errorf("the result is %s", out)
			}

			// Every no leaves the limit and the cluster alone.
			for _, answer := range []string{"n\n", "y\nn\n"} {
				r := rig(t)
				_, errb, err := r.run(t, output.ModeHuman, answer)
				if limit, held := r.recorded(t); err != nil || len(r.fc.applied) != 0 || limit != 50 || held != 50 || !strings.Contains(errb, "Aborted.") {
					t.Errorf("answered %q: %v, %d streams, the record at %v and %v:\n%s", answer, err, len(r.fc.applied), limit, held, errb)
				}
			}
		})
	}
}

// Every deploy compares the limit it renders with the kernel's own. The two
// differ after a deploy that failed behind the kernel's Deployment, a record
// that could not be saved, and a deploy from another machine. Each is a fact of
// the plan and a question of its own that names the kernel's limit, with or
// without --cost-limit, whoever reads it. costLimitRefusalNamesThePlan has the
// same deploys under --yes.
func TestALimitTheKernelDoesNotHaveIsAChange(t *testing.T) {
	const record = "  the kernel has USD 20.00/monthly now, and this machine's record says USD 50.00/monthly\n"
	usd := func(v float64) *costLimitResult {
		return &costLimitResult{Amount: v, Currency: "USD", Period: "monthly"}
	}
	for _, row := range []struct {
		name     string
		flags    []string
		args     []string
		kernel   string // the fact's word, and its three amounts
		amounts  [3]string
		lines    string // what stands before the question, up to what it stops
		question string
		result   string // what the result's human text says about the limit
		was      kernelDeployResult
	}{
		{"the record's is put back", nil, limitArgs("20"), "read", [3]string{"20.00", "50.00", "50.00"},
			"cost limit: from USD 20.00/monthly to USD 50.00/monthly\n" + record + "  to keep the kernel's limit, give --cost-limit 20.00\n",
			`Change the cost limit of "p41" from USD 20.00/monthly to USD 50.00/monthly?`,
			"  limit      USD 50.00/monthly, changed from USD 20.00/monthly\n  floor", kernelDeployResult{PreviousLimit: usd(20)}},
		{"the recorded one is given", []string{"--cost-limit", "50"}, limitArgs("20"), "read", [3]string{"20.00", "50.00", "50.00"},
			"cost limit: from USD 20.00/monthly to USD 50.00/monthly\n" + record + "  to keep the kernel's limit, give --cost-limit 20.00\n",
			`Change the cost limit of "p41" from USD 20.00/monthly to USD 50.00/monthly?`,
			"  limit      USD 50.00/monthly, changed from USD 20.00/monthly\n  floor", kernelDeployResult{PreviousLimit: usd(20)}},
		{"both change", []string{"--cost-limit", "80"}, limitArgs("20"), "read", [3]string{"20.00", "80.00", "50.00"},
			"cost limit: from USD 20.00/monthly to USD 80.00/monthly\n" + record,
			`Change the cost limit of "p41" from USD 20.00/monthly to USD 80.00/monthly?`,
			"  limit      USD 80.00/monthly, changed from USD 20.00/monthly\n  record     said USD 50.00/monthly until now\n",
			kernelDeployResult{PreviousLimit: usd(20), PreviousRecorded: usd(50)}},
		{"only the record moves", []string{"--cost-limit", "80"}, limitArgs("80"), "read", [3]string{"80.00", "80.00", "50.00"},
			"cost limit: the kernel has USD 80.00/monthly already, so its limit does not change\n" +
				"  this machine's record says USD 50.00/monthly, and it takes the kernel's limit once the deploy has landed\n",
			`Change the cost limit in this machine's record of "p41" from USD 50.00/monthly to USD 80.00/monthly?`,
			"  limit      USD 80.00/monthly\n  record     said USD 50.00/monthly until now\n", kernelDeployResult{PreviousRecorded: usd(50)}},
		{"no kernel yet", []string{"--cost-limit", "80"}, nil, "none", [3]string{"", "80.00", "50.00"},
			"cost limit: from USD 50.00/monthly to USD 80.00/monthly\n  the instance has no kernel yet, so USD 50.00/monthly is what this machine's record says\n" +
				"  TechnoCore has counted nothing against it in this period yet, so it stops nothing now\n",
			`Change the cost limit of "p41" from USD 50.00/monthly to USD 80.00/monthly?`,
			"  limit      USD 80.00/monthly\n  record     said USD 50.00/monthly until now\n", kernelDeployResult{PreviousRecorded: usd(50)}},
		{"the kernel's is not known", nil, []string{"serve", "--cost-limit=lots"}, "unknown", [3]string{"", "50.00", "50.00"},
			"cost limit: to USD 50.00/monthly; which one the kernel has now is not known\n" +
				"  its Deployment states no limit in USD/monthly that farcast can read; this machine's record says USD 50.00/monthly\n",
			`Which cost limit the kernel has now is not known. Set the cost limit of "p41" to USD 50.00/monthly?`,
			"  limit      USD 50.00/monthly; which one the kernel had before is not known\n  floor", kernelDeployResult{PreviousUnknown: true}},
	} {
		rig := func(t *testing.T, flags ...string) *limitRig {
			r := newLimitRig(t, append(slices.Clone(row.flags), flags...)...)
			r.fc.kernelArgs = row.args
			return r
		}
		for _, reader := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, asked, a granted reader %v", row.name, reader), func(t *testing.T) {
				r := rig(t)
				if reader {
					r.grantReader(t)
				}
				asked := func(errb string) string {
					at := strings.Index(errb, "cost limit: ")
					if at < 0 {
						return errb
					}
					if reader || slices.Contains(row.flags, "80") { // the plan, or the summary's cost, comes first
						at = strings.LastIndex(errb, "\ncost limit: ") + 1
					}
					return errb[at:]
				}
				answers := "y\ny\n"
				if reader {
					answers = "y\nn\n" // the limit yes, the cost no
				}
				_, errb, err := r.run(t, output.ModeHuman, answers)
				if err != nil {
					t.Fatal(err)
				}
				if got := asked(errb); !strings.HasPrefix(got, row.lines) || !strings.Contains(got, "\n"+row.question+" [y/N]: ") {
					t.Errorf("before the question it says\n%s\nwant\n%s…\n%s", got, row.lines, row.question)
				}
				if reader {
					if limit, held := r.recorded(t); limit != 50 || held != 50 || len(r.fc.applied) != 0 {
						t.Errorf("a no to the cost left the record at %v and %v and %d applies", limit, held, len(r.fc.applied))
					}
					return
				}
				want := 50.0
				if slices.Contains(row.flags, "80") {
					want = 80
				}
				if limit, held := r.recorded(t); limit != want || held != want || !bytes.Contains(r.fc.applied[0], []byte(fmt.Sprintf("--cost-limit=%v\n", want))) {
					t.Errorf("after the yes the record says %v and %v; want %v", limit, held, want)
				}
			})
		}
		t.Run(row.name+", planned and confirmed", func(t *testing.T) {
			r := rig(t, "--plan")
			r.grantReader(t)
			out, _, err := r.run(t, output.ModeJSON, "")
			if err != nil {
				t.Fatal(err)
			}
			f := limitFactOf(t, out)
			if f == nil || f.Kernel != row.kernel || [3]string{f.OldAmount, f.NewAmount, f.RecordedAmount} != row.amounts || f.Currency != "USD" || f.Period != "monthly" {
				t.Fatalf("the plan's fact is %+v; want %q and %q", f, row.kernel, row.amounts)
			}
			if !slices.Equal(r.reads, []string{"reader"}) {
				t.Errorf("the plan read the limit as %q", r.reads)
			}
			digest := printedDocument(t, []byte(out)).Digest

			// The plan of a kernel with yet another limit is another plan.
			r.fc.kernelArgs = limitArgs("33")
			r.again(t, append(slices.Clone(row.flags), "--confirm", digest)...)
			if _, _, err := r.run(t, output.ModeHuman, ""); kindOf(classified(err)) != kindPlanChanged || len(r.fc.applied) != 0 {
				t.Errorf("--confirm after the kernel's limit moved = %v, applying %d streams", err, len(r.fc.applied))
			}
			r.fc.kernelArgs = row.args
			r.again(t, append(slices.Clone(row.flags), "--confirm", digest)...)
			out, errb, err := r.run(t, output.ModeHuman, "")
			if err != nil || len(r.fc.applied) != 1 || strings.Contains(errb, "cost limit:") {
				t.Fatalf("--confirm = %v, applying %d streams, saying\n%s", err, len(r.fc.applied), errb)
			}
			if !strings.Contains(out, row.result) {
				t.Errorf("the result says\n%s\nwant\n%s", out, row.result)
			}
			r = rig(t, "--confirm", digest)
			r.grantReader(t)
			out, _, err = r.run(t, output.ModeJSON, "")
			var res kernelDeployResult
			if err != nil || json.Unmarshal([]byte(out), &res) != nil {
				t.Fatalf("--confirm = %v, printing %s", err, out)
			}
			got := []any{res.PreviousLimit, res.PreviousRecorded, res.PreviousUnknown}
			if want := []any{row.was.PreviousLimit, row.was.PreviousRecorded, row.was.PreviousUnknown}; fmt.Sprint(jsonOf(t, got)) != fmt.Sprint(jsonOf(t, want)) {
				t.Errorf("the result's old limits are %s; want %s", jsonOf(t, got), jsonOf(t, want))
			}
		})
	}
	// A read that fails is no kernel with an unknown limit: nothing is asked.
	for _, flags := range [][]string{nil, {"-y"}, {"--plan"}} {
		r := newLimitRig(t, flags...)
		r.fc.kernelErr = tkube.ErrForbidden
		if flags != nil && flags[0] == "--plan" {
			r.grantReader(t)
		}
		_, errb, err := r.run(t, output.ModeHuman, "y\ny\n")
		if !errors.Is(err, tkube.ErrForbidden) || !strings.Contains(err.Error(), "read the kernel's cost limit: ") || len(r.fc.applied) != 0 || strings.Count(errb, "[y/N]") > 1 {
			t.Errorf("%q: a refused read of the kernel's limit = %v, applying %d streams:\n%s", flags, err, len(r.fc.applied), errb)
		}
	}
}

func jsonOf(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The kernel's limit is read as the kernel's own flag parser reads it, in the
// record's currency and period alone.
func TestTheKernelsLimitIsReadFromItsArguments(t *testing.T) {
	money := []string{"--cost-currency=USD", "--cost-period=monthly"}
	for _, row := range []struct {
		args []string
		want kernelLimit
	}{
		{append([]string{"serve", "--cost-limit=50"}, money...), kernelLimit{amount: 50, known: true}},
		{append([]string{"serve", "-cost-limit=50.004"}, money...), kernelLimit{amount: 50.004, known: true}},
		{append([]string{"serve", "--cost-limit", "1e+06"}, money...), kernelLimit{amount: 1e6, known: true}},
		{append([]string{"--cost-limit=50", "--cost-limit=60"}, money...), kernelLimit{amount: 60, known: true}},
		{[]string{"--cost-limit=50"}, kernelLimit{amount: 50, known: true}}, // the binary's own defaults
		{money, kernelLimit{}},
		{append([]string{"--cost-limit"}, money...), kernelLimit{}},
		{append([]string{"cost-limit=50"}, money...), kernelLimit{}},
		{append([]string{"--cost-limit-old=50"}, money...), kernelLimit{}},
		{append([]string{"--cost-limit=0"}, money...), kernelLimit{}},
		{append([]string{"--cost-limit=-5"}, money...), kernelLimit{}},
		{append([]string{"--cost-limit=NaN"}, money...), kernelLimit{}},
		{append([]string{"--cost-limit=+Inf"}, money...), kernelLimit{}},
		{append([]string{"--cost-limit=50 USD"}, money...), kernelLimit{}},
		{[]string{"--cost-limit=50", "--cost-currency=EUR"}, kernelLimit{}},
		{[]string{"--cost-limit=50", "--cost-period=daily"}, kernelLimit{}},
		{[]string{}, kernelLimit{}},
	} {
		r := newLimitRig(t)
		r.fc.kernelArgs = row.args
		meta, err := r.dir.LoadInstanceMetadata("p41")
		if err != nil {
			t.Fatal(err)
		}
		row.want.read, row.want.present = true, true
		if got, err := readKernelLimit(t.Context(), r.fc, meta); err != nil || got != row.want {
			t.Errorf("%q = %+v, %v; want %+v", row.args, got, err, row.want)
		}
	}
}

// A plan holds the change, and its digest is the consent to it. A level that
// has moved since is another plan.
func TestCostLimitIsBoundByConfirm(t *testing.T) {
	r := newLimitRig(t, "--cost-limit", "250", "--plan")
	r.grantReader(t)
	r.counted(t, november(t, nil), nil)
	out, _, err := r.run(t, output.ModeJSON, "")
	if err != nil {
		t.Fatal(err)
	}
	doc := printedDocument(t, []byte(out))
	b := decodedBound(t, doc)
	want := plan.CostLimitFact{Type: plan.TypeCostLimit, Currency: "USD", Period: "monthly", Kernel: plan.KernelLimitRead,
		OldAmount: "50.00", NewAmount: "250.00", RecordedAmount: "50.00", Counted: plan.CountedRead, Level: "ok", AppsLevel: "ok"}
	if f, ok := b.Facts[1].(plan.CostLimitFact); !ok || f != want {
		t.Fatalf("the plan's second fact is %+v; want %+v", b.Facts[1], want)
	}
	if f := b.Facts[0].(plan.CostFact); f.LimitCents != 25000 {
		t.Errorf("the plan's cost is held against %d cents", f.LimitCents)
	}

	r.counted(t, november(t, func(l *cost.Ledger) { l.Accrue(day("2026-11-12"), "shop/web", 30, time.Hour) }), nil)
	r.again(t, "--cost-limit", "250", "--confirm", doc.Digest)
	if _, _, err := r.run(t, output.ModeHuman, ""); kindOf(classified(err)) != kindPlanChanged || len(r.fc.applied) != 0 {
		t.Errorf("--confirm after the level moved = %v, applying %d streams", err, len(r.fc.applied))
	}
	r.counted(t, november(t, func(l *cost.Ledger) { l.Accrue(day("2026-11-12"), "shop/web", 3, time.Hour) }), nil)
	r.again(t, "--cost-limit", "250", "--confirm", doc.Digest)
	if _, _, err := r.run(t, output.ModeHuman, ""); err != nil || len(r.fc.applied) != 1 {
		t.Errorf("--confirm at the same level = %v, applying %d streams", err, len(r.fc.applied))
	}
	if limit, held := r.recorded(t); limit != 250 || held != 250 {
		t.Errorf("the record says %v and %v", limit, held)
	}
}

// What the plan says a new limit does, from what the kernel counted: at 90% of
// it the public address closes, and only what counts for the applications stops
// them. Where the kernel has not looked for longer than run and world trust a
// checkpoint, nothing of that is said: the kernel can charge the time since
// (Reconciler.billableInterval).
func TestCostLimitSaysWhatItStops(t *testing.T) {
	open := func(cp *kernel.Checkpoint) { cp.Observed.Public = &kernel.PublicObservation{State: "open"} }
	looked := func(at time.Time) func(*kernel.Checkpoint) {
		return func(cp *kernel.Checkpoint) { cp.Last, cp.Observed.At = at, at; open(cp) }
	}
	flood := november(t, func(l *cost.Ledger) {
		if _, err := l.Confirm(costEntry(entry(5, 6, 60, 50, planNow.Add(-time.Hour)))); err != nil {
			t.Fatal(err)
		}
	})
	october, err := cost.NewLedger(day("2026-10-01"), day("2026-11-01"))
	if err != nil {
		t.Fatal(err)
	}
	full := ptr(november(t, nil))
	read := func(level, apps string) plan.CostLimitFact {
		return plan.CostLimitFact{Counted: plan.CountedRead, Level: level, AppsLevel: apps}
	}
	closed := func(at time.Time) func(*kernel.Checkpoint) {
		return func(cp *kernel.Checkpoint) {
			cp.Last, cp.Observed.At, cp.Observed.Public = at, at, &kernel.PublicObservation{State: "closed"}
		}
	}
	for _, row := range []struct {
		name, limit string
		ledger      *cost.Snapshot
		edit        func(*kernel.Checkpoint)
		want        plan.CostLimitFact // its count, levels and booleans
	}{
		{"another month's, closed", "80", ptr(october.Snapshot()), closed(planNow), plan.CostLimitFact{Counted: plan.CountedNothing, PublicStaysClosed: true}},
		{"looked 16 minutes ago, closed", "110", full, closed(planNow.Add(-16 * time.Minute)), plan.CostLimitFact{Counted: plan.CountedStale, LookedAt: "2026-11-16T09:44:00Z", PublicStaysClosed: true}},
		{"a kernel with no checkpoint", "80", nil, nil, plan.CostLimitFact{Counted: plan.CountedUnread}},
		{"another month's", "80", ptr(october.Snapshot()), nil, plan.CostLimitFact{Counted: plan.CountedNothing}},
		{"one this build cannot read", "80", full, func(cp *kernel.Checkpoint) { cp.Version = 99 }, plan.CostLimitFact{Counted: plan.CountedUnread}},
		{"at 80%", "125", full, open, read("75%", "75%")},
		{"at 90%, nothing published", "110", full, nil, read("90%", "90%")},
		{"at 90%, published", "110", full, open, plan.CostLimitFact{Counted: plan.CountedRead, Level: "90%", AppsLevel: "90%", ClosesPublic: true}},
		{"at 90%, closed already", "110", full, func(cp *kernel.Checkpoint) { cp.Observed.Public = &kernel.PublicObservation{State: "closed"} }, plan.CostLimitFact{Counted: plan.CountedRead, Level: "90%", AppsLevel: "90%", PublicStaysClosed: true}},
		{"raised, closed already", "1000", full, func(cp *kernel.Checkpoint) { cp.Observed.Public = &kernel.PublicObservation{State: "closed"} }, plan.CostLimitFact{Counted: plan.CountedRead, Level: "ok", AppsLevel: "ok", PublicStaysClosed: true}},
		{"at 90%, resting", "110", full, func(cp *kernel.Checkpoint) { cp.Observed.Public = &kernel.PublicObservation{State: "resting"} }, plan.CostLimitFact{Counted: plan.CountedRead, Level: "90%", AppsLevel: "90%", ClosesPublic: true}},
		{"at the limit", "100", full, open, plan.CostLimitFact{Counted: plan.CountedRead, Level: "limit reached", AppsLevel: "limit reached", ClosesPublic: true, StopsApplications: true}},
		{"at the limit by a flood alone", "140", &flood, open, plan.CostLimitFact{Counted: plan.CountedRead, Level: "limit reached", AppsLevel: "50%", ClosesPublic: true}},
		{"looked 15 minutes ago", "110", full, looked(planNow.Add(-15 * time.Minute)), plan.CostLimitFact{Counted: plan.CountedRead, Level: "90%", AppsLevel: "90%", ClosesPublic: true}},
		{"looked 16 minutes ago", "110", full, looked(planNow.Add(-16 * time.Minute)), plan.CostLimitFact{Counted: plan.CountedStale, LookedAt: "2026-11-16T09:44:00Z"}},
		{"looked six days ago", "1000", full, looked(planNow.AddDate(0, 0, -6)), plan.CostLimitFact{Counted: plan.CountedStale, LookedAt: "2026-11-10T10:00:00Z"}},
		{"looked last month", "1000", ptr(october.Snapshot()), looked(planNow.AddDate(0, 0, -20)), plan.CostLimitFact{Counted: plan.CountedStale, LookedAt: "2026-10-27T10:00:00Z"}},
		{"does not say when", "1000", full, looked(time.Time{}), plan.CostLimitFact{Counted: plan.CountedStale}},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newLimitRig(t, "--cost-limit", row.limit)
			if row.ledger != nil {
				r.counted(t, *row.ledger, row.edit)
			}
			meta, err := r.dir.LoadInstanceMetadata("p41")
			if err != nil {
				t.Fatal(err)
			}
			got, err := r.cmd.planLimit(t.Context(), r.fc, meta)
			if err != nil {
				t.Fatal(err)
			}
			row.want.Type, row.want.Currency, row.want.Period, row.want.Kernel = plan.TypeCostLimit, "USD", "monthly", plan.KernelLimitRead
			row.want.OldAmount, row.want.NewAmount, row.want.RecordedAmount = "50.00", row.limit+".00", "50.00"
			if *got.fact != row.want {
				t.Errorf("the fact is %+v\nwant %+v", *got.fact, row.want)
			}
		})
	}
	t.Run("a stale one, asked", func(t *testing.T) {
		r := newLimitRig(t, "--cost-limit", "1000")
		r.counted(t, *full, looked(planNow.AddDate(0, 0, -6)))
		_, errb, err := r.run(t, output.ModeHuman, "y\nn\n")
		want := "cost limit: from USD 50.00/monthly to USD 1000.00/monthly\n" +
			"  TechnoCore last looked at 2026-11-10T10:00:00Z, so what the new limit stops now is not known\n" +
			"  at its next look it can charge the time since its last one, and that can stop applications\n" +
			`Change the cost limit of "p41" from USD 50.00/monthly to USD 1000.00/monthly? [y/N]: `
		if err != nil || !strings.Contains(errb, want) || strings.Contains(errb, "stops no application") || strings.Contains(errb, "stops nothing") {
			t.Errorf("it asks (%v)\n%s\nwant\n%s", err, errb, want)
		}
	})
	r := newLimitRig(t, "--cost-limit", "80")
	r.fc.configMapErrs = map[string]error{kernel.DefaultCheckpointName: tkube.ErrForbidden}
	if _, _, err := r.run(t, output.ModeHuman, "y\ny\n"); !errors.Is(err, tkube.ErrForbidden) || len(r.fc.applied) != 0 {
		t.Errorf("a refused read of the ledger = %v, applying %d streams", err, len(r.fc.applied))
	}
}

// A bill that this machine has just entered counts from the kernel's next look
// on, and is in no checkpoint until some minutes later. Until then it is counted
// from the record, by the rules of the kernel's own ledger: not before its time,
// and not over a newer one for the same days.
func TestCostLimitCountsABillThatNoCheckpointHolds(t *testing.T) {
	bill := func(usd, public float64, entered time.Time) config.KernelConfirmation {
		return entry(1, 11, usd, public, entered)
	}
	minuteAgo := planNow.Add(-time.Minute)
	taken := november(t, func(l *cost.Ledger) {
		if _, err := l.Confirm(costEntry(bill(130, 0, minuteAgo))); err != nil {
			t.Fatal(err)
		}
	})
	newer := november(t, func(l *cost.Ledger) {
		if _, err := l.Confirm(costEntry(bill(90, 0, minuteAgo))); err != nil {
			t.Fatal(err)
		}
	})
	october := config.KernelConfirmation{Start: day("2026-10-01"), End: day("2026-10-02"), USD: 1000, EnteredAt: minuteAgo}
	for _, row := range []struct {
		name        string
		ledger      cost.Snapshot
		recorded    []config.KernelConfirmation
		level, apps string
		acts        bool
	}{
		{"none", november(t, nil), nil, "75%", "75%", false},
		{"one a minute old", november(t, nil), []config.KernelConfirmation{bill(130, 0, minuteAgo)}, "limit reached", "limit reached", true},
		{"of last month", november(t, nil), []config.KernelConfirmation{october}, "75%", "75%", false},
		{"of last month beside one a minute old", november(t, nil), []config.KernelConfirmation{october, bill(130, 0, minuteAgo)}, "limit reached", "limit reached", true},
		{"a flood's", november(t, nil), []config.KernelConfirmation{bill(200, 90, minuteAgo)}, "limit reached", "90%", false},
		{"one that never reached the instance", november(t, nil), []config.KernelConfirmation{bill(130, 0, planNow.AddDate(0, 0, -5))}, "75%", "75%", false},
		{"one with no time", november(t, nil), []config.KernelConfirmation{bill(130, 0, time.Time{})}, "75%", "75%", false},
		{"one a little older than the look", november(t, nil), []config.KernelConfirmation{bill(130, 0, planNow.Add(-10*time.Minute))}, "limit reached", "limit reached", true},
		{"one dated ahead", november(t, nil), []config.KernelConfirmation{bill(130, 0, planNow.Add(time.Minute))}, "75%", "75%", false},
		{"one that the checkpoint holds too", taken, []config.KernelConfirmation{bill(130, 0, minuteAgo)}, "limit reached", "limit reached", true},
		{"one that the kernel has a newer one for", newer, []config.KernelConfirmation{bill(130, 0, minuteAgo.Add(-time.Hour))}, "75%", "75%", false},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newLimitRig(t, "--cost-limit", "120")
			r.record(t, func(m *config.InstanceMetadata) {
				m.CostLimit.Amount, m.Kernel.Limit, m.Kernel.Confirmations = 200, 200, row.recorded
			})
			r.fc.kernelArgs = limitArgs("200")
			r.counted(t, row.ledger, func(cp *kernel.Checkpoint) {
				cp.Last, cp.Observed.At = planNow.Add(-2*time.Minute), planNow.Add(-2*time.Minute)
			})
			meta, err := r.dir.LoadInstanceMetadata("p41")
			if err != nil {
				t.Fatal(err)
			}
			got, err := r.cmd.planLimit(t.Context(), r.fc, meta)
			if err != nil {
				t.Fatal(err)
			}
			if f := got.fact; f.Counted != plan.CountedRead || f.Level != row.level || f.AppsLevel != row.apps || f.StopsApplications != row.acts {
				t.Errorf("the fact is %+v; want %q and %q, stopping applications %v", *f, row.level, row.apps, row.acts)
			}
		})
	}
}

// Two deploys on this machine: the other one lands and records its limit while
// this one, which changes none, is at its apply. This one's record cannot be
// saved over the other's. Either can have been the last to reach the kernel, so
// it says which limits the two have now, and nothing when they are the same.
func TestALimitRecordedByAnotherTerminalIsNamed(t *testing.T) {
	for _, row := range []struct {
		name string
		args []string // the kernel's after both
		read error
		want string
	}{
		{"this one is the last", limitArgs("50"), nil, "The kernel's Deployment has the cost limit USD 50.00/monthly now, and this machine's record says USD 80.00/monthly. Run 'farcast kernel deploy' again"},
		{"the other one is the last", limitArgs("80"), nil, ""},
		{"no answer", nil, errors.New("no answer"), fmt.Sprintf(msgLimitUnread, "USD 80.00/monthly")},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newLimitRig(t, "-y")
			r.fc.onApply = func() {
				r.fc.onApply, r.fc.kernelArgs, r.fc.kernelErr = nil, row.args, row.read
				r.record(t, func(m *config.InstanceMetadata) {
					m.CostLimit.Amount, m.Kernel.Limit, m.Kernel.Applied = 80, 80, true
				})
			}
			_, _, err := r.run(t, output.ModeHuman, "")
			if err == nil || !strings.HasSuffix(err.Error(), row.want) || row.want == "" && strings.Contains(err.Error(), "cost limit") {
				t.Errorf("it says %v; want an end of\n%s", err, row.want)
			}
			if limit, held := r.recorded(t); limit != 80 || held != 80 {
				t.Errorf("the record says %v and %v; want the other deploy's", limit, held)
			}
		})
	}
}

// A deploy that failed at its apply leaves the old limit in the record and says
// which one the kernel has, from its Deployment read after the failure: whatever
// an older checkpoint says, and whether or not this apply was the one that
// changed it.
func TestCostLimitAfterAFailedDeploySaysWhichOneTheKernelHas(t *testing.T) {
	const fifty, eighty = "USD 50.00/monthly", "USD 80.00/monthly"
	landed := fmt.Sprintf(msgLimitLanded, eighty, fifty, " with --cost-limit 80.00")
	for _, row := range []struct {
		name  string
		flags []string
		set   func(*limitRig)
		then  func(*limitRig) // while the apply fails
		want  string
	}{
		{"stopped before the kernel", []string{"--cost-limit", "80"}, nil, nil, fmt.Sprintf(msgLimitOther, fifty, eighty, fifty)},
		{"stopped after the kernel", []string{"--cost-limit", "80"}, func(r *limitRig) { r.fc.stopsAt = "ConfigMap/technocore-namespaces" }, nil, landed},
		{"stopped before a kernel that had it", []string{"--cost-limit", "80"}, func(r *limitRig) { r.fc.kernelArgs = limitArgs("80") }, nil, landed},
		{"the put back landed", nil, func(r *limitRig) {
			r.fc.kernelArgs, r.fc.stopsAt = limitArgs("20"), "ConfigMap/technocore-namespaces"
		}, nil, fmt.Sprintf(msgLimitLanded, fifty, fifty, "")},
		{"the put back did not land", nil, func(r *limitRig) { r.fc.kernelArgs = limitArgs("20") }, nil, fmt.Sprintf(msgLimitOther, "USD 20.00/monthly", fifty, fifty)},
		{"another machine changed it", []string{"--cost-limit", "80"}, nil, func(r *limitRig) { r.fc.kernelArgs = limitArgs("70") }, fmt.Sprintf(msgLimitOther, "USD 70.00/monthly", eighty, fifty)},
		{"no kernel ran", []string{"--cost-limit", "80"}, func(r *limitRig) { r.fc.kernelArgs = nil }, nil, fmt.Sprintf(msgLimitNone, fifty)},
		{"it cannot be read after", []string{"--cost-limit", "80"}, nil, func(r *limitRig) { r.fc.kernelErr = tkube.ErrForbidden }, fmt.Sprintf(msgLimitUnread, fifty)},
		{"it states none after", []string{"--cost-limit", "80"}, nil, func(r *limitRig) { r.fc.kernelArgs = []string{"serve"} },
			fmt.Sprintf(msgLimitUnreadable, "its Deployment states no limit in USD/monthly that farcast can read", fifty)},
		{"no limit was to change", nil, nil, nil, ""},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newLimitRig(t, row.flags...)
			r.counted(t, november(t, nil), func(cp *kernel.Checkpoint) { cp.Observed.Limit = 50 }) // the old kernel's last look
			r.fc.applyErr = errors.New("the server said no")
			if row.set != nil {
				row.set(r)
			}
			if row.then != nil {
				r.fc.onApply = func() { row.then(r) }
			}
			_, _, err := r.run(t, output.ModeHuman, "y\ny\n")
			if row.want != "" {
				row.want = ". " + row.want
			}
			if err == nil || !errors.Is(err, r.fc.applyErr) || !strings.HasSuffix(err.Error(), "stay refused until a kernel deploy applies"+row.want) {
				t.Errorf("a failed deploy = %v\nwant it to end %q", err, row.want)
			}
			if limit, held := r.recorded(t); limit != 50 || held != 50 {
				t.Errorf("the record says %v and %v after a failed deploy; want the old limit", limit, held)
			}
		})
	}

	t.Run("a retry that fails again", func(t *testing.T) {
		r := newLimitRig(t, "--cost-limit", "80")
		r.counted(t, november(t, nil), nil)
		r.fc.applyErr, r.fc.stopsAt = errors.New("the server said no"), "ConfigMap/technocore-namespaces"
		for i, stopsAt := range []string{"ConfigMap/technocore-namespaces", "", "ConfigMap/technocore-namespaces"} {
			r.fc.stopsAt = stopsAt
			r.again(t, "--cost-limit", "80")
			_, errb, err := r.run(t, output.ModeHuman, "y\ny\n")
			if err == nil || !strings.HasSuffix(err.Error(), landed) {
				t.Errorf("try %d = %v\nwant it to end %q", i+1, err, landed)
			}
			if already := strings.Contains(errb, "the kernel has "+eighty+" already"); already != (i > 0) {
				t.Errorf("try %d asks\n%s", i+1, errb)
			}
		}
		// And then it lands.
		r.fc.applyErr = nil
		r.again(t, "--cost-limit", "80")
		if _, _, err := r.run(t, output.ModeHuman, "y\ny\n"); err != nil {
			t.Fatal(err)
		}
		if limit, held := r.recorded(t); limit != 80 || held != 80 {
			t.Errorf("the record says %v and %v", limit, held)
		}
	})

	t.Run("the record cannot be saved", func(t *testing.T) {
		r := newLimitRig(t, "--cost-limit", "80")
		inst := r.dir.InstancePath("p41")
		r.fc.onApply = func() {
			if err := os.Chmod(inst, 0o500); err != nil {
				t.Fatal(err)
			}
		}
		t.Cleanup(func() { _ = os.Chmod(inst, 0o700) })
		_, _, err := r.run(t, output.ModeHuman, "y\ny\n")
		if err == nil || !strings.Contains(err.Error(), "the kernel was applied but recording it failed: ") || !strings.HasSuffix(err.Error(), ". "+landed) {
			t.Errorf("a record that cannot be saved = %v", err)
		}
		if _, err := os.Stat(filepath.Join(inst, "metadata.yaml")); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(inst, 0o700); err != nil {
			t.Fatal(err)
		}
		// The next plain deploy does not put the old limit back without a word.
		r.fc.onApply = nil
		r.again(t, "-y")
		if _, _, err := r.run(t, output.ModeHuman, ""); err == nil || !strings.HasPrefix(err.Error(), "the kernel has the cost limit "+eighty+", and this deploy would set "+fifty) || len(r.fc.applied) != 1 {
			t.Errorf("the next deploy under --yes = %v, after %d applies", err, len(r.fc.applied))
		}
	})
}

// afterPush is a builder that calls then once an image is pushed.
type afterPush struct {
	*fakeBuilder
	then func()
}

func (a afterPush) PushEmbedded(ctx context.Context, opts image.EmbeddedOptions, user, pass string) (image.Pushed, error) {
	p, err := a.fakeBuilder.PushEmbedded(ctx, opts, user, pass)
	a.then()
	return p, err
}

// Between the yes and the apply, a failure says too that the limit did not
// change and which one the kernel has: a registry that cannot be ensured, an
// image that cannot be pushed or built, a writer that cannot be opened or that
// reaches another cluster, a record that cannot be saved.
func TestAFailureBeforeTheApplySaysThatTheLimitDidNotChange(t *testing.T) {
	const fifty = "USD 50.00/monthly"
	broken := errors.New("test: it broke")
	kept := fmt.Sprintf(msgLimitUnsent, fifty, fifty)
	unknown := fmt.Sprintf(msgLimitUnsentUnknown, fifty)
	provider := func(p *fakeProvider) func(*limitRig) {
		return func(r *limitRig) {
			r.cmd.deployer.openProvider = func(*config.InstanceMetadata, roleSource) (planck.Provider, error) { return p, nil }
		}
	}
	for _, row := range []struct {
		name   string
		flags  []string
		reader bool
		args   []string
		set    func(*limitRig)
		answer string
		want   string
	}{
		{"the push", nil, false, limitArgs("50"), func(r *limitRig) { r.fb.pushErr = broken }, "y\ny\n", kept},
		{"the push, a granted reader", nil, true, limitArgs("50"), func(r *limitRig) { r.fb.pushErr = broken }, "y\ny\n", kept},
		{"the push, the kernel at another", nil, false, limitArgs("20"), func(r *limitRig) { r.fb.pushErr = broken }, "y\ny\n", fmt.Sprintf(msgLimitUnsent, "USD 20.00/monthly", fifty)},
		{"the push, no kernel", nil, false, nil, func(r *limitRig) { r.fb.pushErr = broken }, "y\ny\n", fmt.Sprintf(msgLimitUnsentNone, fifty)},
		{"the push, the kernel's not known", nil, false, []string{"serve"}, func(r *limitRig) { r.fb.pushErr = broken }, "y\ny\n", unknown},
		{"the registry", nil, false, limitArgs("50"), provider(&fakeProvider{ensureErr: broken}), "y\ny\n", kept},
		{"the build", []string{"--source", "/checkouts/farcast"}, false, limitArgs("50"), func(r *limitRig) { r.fb.buildErr = broken }, "y\ny\ny\n", kept},
		{"the build declined", []string{"--source", "/checkouts/farcast"}, false, limitArgs("50"), nil, "y\ny\nn\n", kept},
		{"the writer, after the first yes", nil, false, limitArgs("50"), func(r *limitRig) {
			r.cmd.deployer.newCluster = func(clusterRef) (clusterApplier, error) { return nil, broken }
		}, "y\n", unknown},
		{"the plan's first read, after the first yes", nil, false, limitArgs("50"), func(r *limitRig) { r.fc.namespacesErr = broken }, "y\n", unknown},
		{"the writer, after a reader's plan", nil, true, limitArgs("50"), func(r *limitRig) {
			r.cmd.deployer.newCluster = func(clusterRef) (clusterApplier, error) { return nil, broken }
		}, "y\ny\n", kept},
		{"another cluster", nil, true, limitArgs("50"), func(r *limitRig) {
			other := *r.fc
			other.uid = "another"
			r.cmd.deployer.newCluster = func(clusterRef) (clusterApplier, error) { return &other, nil }
		}, "y\ny\n", kept},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newLimitRig(t, append([]string{"--cost-limit", "80"}, row.flags...)...)
			r.fc.kernelArgs = row.args
			if row.reader {
				r.grantReader(t)
			}
			if row.set != nil {
				row.set(r)
			}
			_, errb, err := r.run(t, output.ModeHuman, row.answer)
			if err == nil || !strings.HasSuffix(err.Error(), ". "+row.want) || len(r.fc.applied) != 0 {
				t.Errorf("it failed with %v\nwant it to end %q, after\n%s", err, row.want, errb)
			}
			if row.name == "another cluster" && kindOf(classified(err)) != kindPlanChanged {
				t.Errorf("the failure's kind is %q", kindOf(classified(err)))
			}
			if limit, held := r.recorded(t); limit != 50 || held != 50 {
				t.Errorf("the record says %v and %v", limit, held)
			}
		})
	}
	t.Run("the record", func(t *testing.T) {
		r := newLimitRig(t, "--cost-limit", "80")
		inst := r.dir.InstancePath("p41")
		t.Cleanup(func() { _ = os.Chmod(inst, 0o700) })
		r.cmd.deployer.newBuilder = func(func(string)) imageBuilder {
			return afterPush{r.fb, func() { // the last call before the save
				if err := os.Chmod(inst, 0o500); err != nil {
					t.Fatal(err)
				}
			}}
		}
		if _, _, err := r.run(t, output.ModeHuman, "y\ny\n"); err == nil || !strings.HasPrefix(err.Error(), "record the kernel before deploying it: ") ||
			!strings.HasSuffix(err.Error(), ". "+kept) || len(r.fc.applied) != 0 {
			t.Errorf("a record that cannot be saved = %v, after %d applies", err, len(r.fc.applied))
		}
	})
	t.Run("--confirm", func(t *testing.T) {
		r := newLimitRig(t, "--cost-limit", "80", "--plan")
		r.grantReader(t)
		out, _, err := r.run(t, output.ModeJSON, "")
		if err != nil {
			t.Fatal(err)
		}
		r.fb.pushErr = broken
		r.again(t, "--cost-limit", "80", "--confirm", printedDocument(t, []byte(out)).Digest)
		if _, _, err := r.run(t, output.ModeJSON, ""); !errors.Is(err, broken) || !strings.HasSuffix(err.Error(), ". "+kept) {
			t.Errorf("--confirm with a failed push = %v", err)
		}
	})
	t.Run("no limit was to change", func(t *testing.T) {
		r := newLimitRig(t, "-y")
		r.fb.pushErr = broken
		if _, _, err := r.run(t, output.ModeHuman, ""); !errors.Is(err, broken) || strings.Contains(err.Error(), "limit") {
			t.Errorf("a failed push of a plain deploy = %v", err)
		}
	})
}

// slowAnswer runs then while a question waits for its answer.
type slowAnswer struct {
	then func()
	r    io.Reader
}

func (s *slowAnswer) Read(p []byte) (int, error) {
	if s.then != nil {
		then := s.then
		s.then = nil
		then()
	}
	return s.r.Read(p[:1])
}

// A limit that another deploy moves after the plan has read it, while a
// question waits or an image is pushed, is not overwritten: the yes named
// another one, or none. Nothing is written, the record least of all.
func TestALimitThatMovesBeforeTheApplyIsRefused(t *testing.T) {
	const fifty, eighty = "USD 50.00/monthly", "USD 80.00/monthly"
	moved := fmt.Sprintf(msgLimitMoved, fifty, eighty)
	for _, change := range [][]string{nil, {"--cost-limit", "70"}} {
		for _, row := range []struct {
			name, answer string
			flags        []string
			reader       bool
			kind         string
			ends         string
		}{
			{"--yes", "", []string{"-y"}, false, kindInternal, ""},
			{"a terminal", "y\ny\n", nil, false, kindInternal, ""},
			{"a terminal, a granted reader", "y\ny\n", nil, true, kindPlanChanged, "; " + msgAskAgain},
			{"--confirm", "", nil, true, kindPlanChanged, "; " + msgPlanAgain},
		} {
			if change != nil && row.name == "--yes" {
				continue // refused before anything is read
			}
			t.Run(fmt.Sprintf("%s %q", row.name, change), func(t *testing.T) {
				r := newLimitRig(t)
				r.record(t, func(m *config.InstanceMetadata) { m.Kernel.Applied = true })
				if row.reader {
					r.grantReader(t)
				}
				flags := append(slices.Clone(change), row.flags...)
				if row.name == "--confirm" {
					r.again(t, append(slices.Clone(change), "--plan")...)
					out, _, err := r.run(t, output.ModeJSON, "")
					if err != nil {
						t.Fatal(err)
					}
					flags = append(flags, "--confirm", printedDocument(t, []byte(out)).Digest)
				}
				r.again(t, flags...)
				r.cmd.deployer.newBuilder = func(func(string)) imageBuilder {
					return afterPush{r.fb, func() { r.fc.kernelArgs = limitArgs("80") }}
				}
				_, _, err := r.run(t, output.ModeHuman, row.answer)
				if err == nil || err.Error() != moved+row.ends || kindOf(classified(err)) != row.kind || len(r.fc.applied) != 0 {
					t.Errorf("it answered %v (%s), applying %d streams; want %q", err, kindOf(classified(err)), len(r.fc.applied), moved+row.ends)
				}
				if meta, err := r.dir.LoadInstanceMetadata("p41"); err != nil || meta.CostLimit.Amount != 50 || meta.Kernel.Limit != 50 || !meta.Kernel.Applied {
					t.Errorf("the record says %+v and %+v (%v): run and build would be refused", meta.CostLimit, meta.Kernel, err)
				}
			})
		}
	}

	// Two terminals on one machine: the other one lands while this one asks.
	for _, row := range []struct {
		name  string
		had   []string // the kernel's before both
		flags []string // this terminal's
		want  string
	}{
		{"the kernel and the record move", limitArgs("50"), nil, fmt.Sprintf(msgLimitMoved, fifty, eighty)},
		{"over a change of its own", limitArgs("50"), []string{"--cost-limit", "70"}, fmt.Sprintf(msgLimitMoved, fifty, eighty)},
		{"the first kernel", nil, nil, fmt.Sprintf(msgLimitMoved, "none, with no kernel there,", eighty)},
		{"one that cannot be read", []string{"serve"}, nil, fmt.Sprintf(msgLimitMoved, "one that farcast cannot read", eighty)},
		{"the record alone", limitArgs("80"), nil, fmt.Sprintf(msgLimitRecordMoved, fifty, eighty)},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newLimitRig(t, row.flags...)
			r.grantReader(t)
			r.fc.kernelArgs = row.had
			first := r.cmd
			env, _, errb := testEnvBoth(r.dir, output.ModeHuman)
			setInteractive(t, true)
			env.In = &slowAnswer{r: strings.NewReader("y\ny\n"), then: func() {
				r.again(t, "--cost-limit", "80")
				if _, said, err := r.run(t, output.ModeHuman, "y\ny\n"); err != nil {
					t.Fatalf("the other terminal: %v\n%s", err, said)
				}
			}}
			err := first.Run(t.Context(), env, []string{"p41"})
			if err == nil || err.Error() != row.want+"; "+msgAskAgain || kindOf(err) != kindPlanChanged || len(r.fc.applied) != 1 {
				t.Errorf("it answered %v, after %d applies; want %q\n%s", err, len(r.fc.applied), row.want, errb)
			}
			if limit, held := r.recorded(t); limit != 80 || held != 80 {
				t.Errorf("the record says %v and %v; want the other terminal's", limit, held)
			}
		})
	}
	t.Run("the second read fails", func(t *testing.T) {
		r := newLimitRig(t, "--cost-limit", "80")
		r.cmd.deployer.newBuilder = func(func(string)) imageBuilder {
			return afterPush{r.fb, func() { r.fc.kernelErr = tkube.ErrForbidden }}
		}
		if _, _, err := r.run(t, output.ModeHuman, "y\ny\n"); !errors.Is(err, tkube.ErrForbidden) || !strings.HasPrefix(err.Error(), "read the kernel's cost limit once more before the deploy: ") ||
			!strings.Contains(err.Error(), ". "+fmt.Sprintf(msgLimitUnsent, fifty, fifty)) || len(r.fc.applied) != 0 {
			t.Errorf("a refused second read = %v, applying %d streams", err, len(r.fc.applied))
		}
	})
}

// interruptedApply lands the whole stream, and then the operator's Ctrl-C ends
// the command's context.
type interruptedApply struct {
	clusterApplier
	cancel context.CancelFunc
}

func (i interruptedApply) Apply(ctx context.Context, m []byte) error {
	if err := i.clusterApplier.Apply(ctx, m); err != nil {
		return err
	}
	i.cancel()
	return ctx.Err()
}

// After a Ctrl-C during the apply the message still says which limit the kernel
// has, read by the real writer from an API server, and not that it could not be
// read.
func TestAnInterruptedDeploySaysWhichLimitTheKernelHas(t *testing.T) {
	row := planCommandNamed(t, "kernel deploy", "the carried image")
	_, dir := planFixture(t, row)
	meta, err := dir.LoadInstanceMetadata(writeName)
	if err != nil {
		t.Fatal(err)
	}
	row.fakes.provider.registry = &planck.Registry{Ref: registryRefFor(meta), Prefix: meta.Registry.Prefix}
	run := func(interrupt bool, flags ...string) (string, error) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		c := withFlags(t, row.cmd(), append(slices.Clone(row.flags), flags...)...)
		c.(*kernelDeployCommand).deployer.newCluster = func(r clusterRef) (clusterApplier, error) {
			w, err := openWriter(r)
			if err != nil || !interrupt {
				return w, err
			}
			return interruptedApply{w, cancel}, nil
		}
		env, out, _ := testEnvBoth(dir, output.ModeJSON)
		err := c.Run(ctx, env, row.args)
		return out.String(), err
	}
	if _, err := run(false, "--yes"); err != nil {
		t.Fatal(err)
	}
	out, err := run(false, "--cost-limit", "250", "--plan")
	if err != nil {
		t.Fatal(err)
	}
	had := limitText(meta.CostLimit, meta.CostLimit.Amount)
	want := ". " + fmt.Sprintf(msgLimitLanded, limitText(meta.CostLimit, 250), had, " with --cost-limit 250.00")
	if _, err = run(true, "--cost-limit", "250", "--confirm", printedDocument(t, []byte(out)).Digest); !errors.Is(err, context.Canceled) || !strings.HasSuffix(err.Error(), want) {
		t.Errorf("an interrupted deploy = %v\nwant it to end %q", err, want)
	}
}

// kernel deploy applies the kernel's rights before its Deployment, in the whole
// stream it sends (ADR 0026 P2): a kernel that may not read the entrance's
// Service counts a second load balancer as there.
func TestKernelDeployAppliesTheRightsBeforeTheKernel(t *testing.T) {
	r := newLimitRig(t, "-y")
	var log []string
	r.fc.log = &log
	if _, _, err := r.run(t, output.ModeHuman, ""); err != nil {
		t.Fatal(err)
	}
	docs := strings.Fields(log[len(log)-1])
	kernelAt := slices.Index(docs, "Deployment/technocore")
	ledger, binding := slices.Index(docs, "Role/technocore-ledger"), slices.Index(docs, "RoleBinding/technocore-ledger")
	if ledger < 0 || binding < 0 || kernelAt < ledger || kernelAt < binding {
		t.Errorf("the stream's order is %q; want the kernel's rights before it", docs)
	}
	if slices.ContainsFunc(docs[kernelAt+1:], func(d string) bool { return strings.Contains(d, "technocore") && strings.HasPrefix(d, "Role") }) {
		t.Errorf("a right of the kernel's follows it: %q", docs)
	}
}

// The same over an API server that refuses one write after the other, the
// create of a record and then every document of the stream: the message says
// what the server holds. From the first deploy, which
// makes the kernel, to a --confirm of another limit that fails behind it.
func TestCostLimitAfterEachDocumentThatFails(t *testing.T) {
	const deployment = "/deployments/technocore"
	var paths []string
	for i := 0; i == 0 || i < len(paths); i++ {
		row := planCommandNamed(t, "kernel deploy", "the carried image")
		s, dir := planFixture(t, row)
		meta, err := dir.LoadInstanceMetadata(writeName)
		if err != nil {
			t.Fatal(err)
		}
		row.fakes.provider.registry = &planck.Registry{Ref: registryRefFor(meta), Prefix: meta.Registry.Prefix}
		run := func(flags ...string) (string, error) {
			c := withFlags(t, row.cmd(), append(slices.Clone(row.flags), flags...)...)
			c.(*kernelDeployCommand).deployer.newCluster = func(r clusterRef) (clusterApplier, error) { return openWriter(r) }
			env, out, errb := testEnvBoth(dir, output.ModeJSON)
			err := c.Run(t.Context(), env, row.args)
			if err == nil && errb.String() != "" {
				t.Errorf("kernel deploy %q said %q", flags, errb.String())
			}
			return out.String(), err
		}
		if _, err := run("--yes"); err != nil {
			t.Fatalf("the first deploy: %v", err)
		}
		method := http.MethodPatch
		if i == 0 {
			method, paths = http.MethodPost, []string{"/api/v1/namespaces/farcast-system/configmaps"}
			for _, r := range appliedRequests(s) {
				paths = append(paths, r.Path)
			}
		}
		out, err := run("--cost-limit", "250", "--plan")
		if err != nil {
			t.Fatal(err)
		}
		if f := limitFactOf(t, out); f == nil || f.OldAmount != "100.00" || f.NewAmount != "250.00" || f.Counted != plan.CountedUnread {
			t.Fatalf("the plan's cost limit is %+v", f)
		}
		s.Fail(method, paths[i], http.StatusForbidden, kube.Status{})
		_, err = run("--cost-limit", "250", "--confirm", printedDocument(t, []byte(out)).Digest)
		at := slices.IndexFunc(paths, func(p string) bool { return strings.HasSuffix(p, deployment) })
		want := fmt.Sprintf(msgLimitOther, "USD 100.00/monthly", "USD 250.00/monthly", "USD 100.00/monthly")
		if at < 0 || i > at {
			want = fmt.Sprintf(msgLimitLanded, "USD 250.00/monthly", "USD 100.00/monthly", " with --cost-limit 250.00")
		}
		if !errors.Is(err, tkube.ErrForbidden) || !strings.Contains(err.Error(), ". "+want) {
			t.Errorf("%s refused: %v\nwant it to say %q", paths[i], err, want)
		}
		if i == 0 && err != nil && !strings.Contains(err.Error(), "stay refused until a kernel deploy applies") {
			t.Errorf("the create refused: %v\nwant it to say what stays refused", err)
		}
		if meta, err = dir.LoadInstanceMetadata(writeName); err != nil || meta.CostLimit.Amount != 100 {
			t.Errorf("%s refused: the record says %v, %v", paths[i], meta.CostLimit.Amount, err)
		}
	}
	if len(paths) < 9 {
		t.Errorf("a kernel deploy writes %d documents: %q", len(paths), paths)
	}
}

// Every setting that the plan's own words can show rounded, or not at all,
// moves the sha256 of a document it applies, so a --confirm covers it.
func TestEveryKernelSettingMovesTheDigest(t *testing.T) {
	facts := func(edit func(*tcdeploy.Config)) []plan.Fact {
		c := tcdeploy.Config{Image: namedKernelImage, Instance: "atlas", Meter: []string{"farcast-system", "shop"},
			CostLimit: 50, CostCurrency: "USD", CostPeriod: "monthly", Adapt: true, AdaptCooldown: time.Hour, Interval: time.Minute}
		edit(&c)
		m, err := kernelManifests(c, "farcast-reader-7c826025@proj-atlas.iam.gserviceaccount.com")
		if err != nil {
			t.Fatal(err)
		}
		f, err := applyFacts(m)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	was := facts(func(*tcdeploy.Config) {})
	for name, edit := range map[string]func(*tcdeploy.Config){
		"instance": func(c *tcdeploy.Config) { c.Instance = "b" },
		"meter":    func(c *tcdeploy.Config) { c.Meter = append(c.Meter, "x") },
		"limit":    func(c *tcdeploy.Config) { c.CostLimit = 50.0000001 },
		"currency": func(c *tcdeploy.Config) { c.CostCurrency = "EUR" },
		"period":   func(c *tcdeploy.Config) { c.CostPeriod = "daily" },
		"adapt":    func(c *tcdeploy.Config) { c.Adapt = false },
		"cooldown": func(c *tcdeploy.Config) { c.AdaptCooldown++ },
		"interval": func(c *tcdeploy.Config) { c.Interval++ },
	} {
		if slices.Equal(was, facts(edit)) {
			t.Errorf("%s moves no document's digest", name)
		}
	}
}

// What the rendered Role lets the kernel do with the operator's two records, at
// an API server that asks it (ADR 0026 decision 4). Kubernetes cannot pin a
// create to a name, so while a record does not exist nothing stops the kernel
// from making an object of that name; once it exists the kernel can only read
// it. technocore/deploy's comment and test say so in words.
func TestTheKernelCanMakeTheRouteRecordOnlyBeforeTheOperator(t *testing.T) {
	const email, account = "kernel@kubetest.invalid", "  - kind: ServiceAccount\n    name: technocore\n    namespace: farcast-system\n"
	stream, err := tcdeploy.Render(tcdeploy.Config{Image: namedKernelImage, Instance: "atlas", CostLimit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(stream, []byte(account)) {
		t.Fatalf("the stream binds no ServiceAccount written as %q", account)
	}
	s := kubetest.New(t, kubetest.WithRBAC(email, bytes.ReplaceAll(stream, []byte(account),
		[]byte("  - kind: User\n    apiGroup: rbac.authorization.k8s.io\n    name: "+email+"\n"))))
	ep, err := kube.ParseEndpoint(s.Endpoint(), "", s.CAPEM())
	if err != nil {
		t.Fatal(err)
	}
	c, err := kube.New(kube.Config{Endpoint: ep, Credential: s.Credential("kernel"), Identity: kube.Writer})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{routes.ConfigMapName, kernel.DefaultConfirmationsName} {
		body := []byte(`{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"` + name + `","namespace":"farcast-system"},"data":{"a":"kernel's"}}`)
		if err := c.CreateConfigMap(t.Context(), body); err != nil {
			t.Errorf("create %s while it does not exist: %v; the Role's comment says that nothing stops it", name, err)
		}
		s.Put(map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": name, "namespace": "farcast-system"},
			"data": map[string]any{"a": "the operator's"}})
		if err := c.CreateConfigMap(t.Context(), body); !errors.Is(err, tkube.ErrConflict) {
			t.Errorf("create %s once the operator has written it = %v; want a conflict", name, err)
		}
		cm, err := c.GetConfigMap(t.Context(), "farcast-system", name)
		if err != nil || cm.Data["a"] != "the operator's" {
			t.Errorf("read %s = %+v, %v", name, cm, err)
		}
		body = bytes.Replace(body, []byte(`"name":`), []byte(`"resourceVersion":"`+cm.Metadata.ResourceVersion+`","name":`), 1)
		if err := c.ReplaceConfigMap(t.Context(), body); !errors.Is(err, tkube.ErrForbidden) {
			t.Errorf("replace %s = %v; want it refused", name, err)
		}
	}
}

// The questions and the refusal of a changed limit keep the lines the app reads
// (events.go): a --confirm of one says its steps and no warning, the refusal
// under --yes says no step, and neither says an amount on them.
func TestAChangedLimitKeepsTheEventsLines(t *testing.T) {
	limit := func(args string) eventsRig {
		return kernelEvents(t, func() {}, func(r *kernelRig, _ *kernelDeployCommand) { r.fc.kernelArgs = limitArgs(args) })
	}
	r := limit("20") // the record says 100
	digest := r.plan(t)
	stdout, stderr, code := eventsRun(r.dir, noRead{t}, append(slices.Clone(r.line), "--confirm", digest)...)
	if lines := told(onlyEventWords(t, "kernel deploy", stderr)); code != 0 || len(lines) == 0 || slices.ContainsFunc(lines, func(l string) bool { return strings.HasPrefix(l, "!") }) {
		t.Errorf("--confirm: exit %d, said %q", code, lines)
	}
	var res kernelDeployResult
	if err := json.Unmarshal([]byte(stdout), &res); err != nil || res.PreviousLimit == nil || res.PreviousLimit.Amount != 20 {
		t.Errorf("--confirm printed %s, %v", stdout, err)
	}

	r = limit("20")
	stdout, stderr, code = eventsRun(r.dir, noRead{t}, append(slices.Clone(r.line), "--yes")...)
	lines, usage, found := strings.Cut(stderr, "farcast kernel: ")
	if code != 2 || !found || stdout != "" || !strings.HasPrefix(usage, "the kernel has the cost limit USD 20.00/monthly, and this deploy would set USD 100.00/monthly, ") {
		t.Errorf("--yes: exit %d, printed %q, said %s", code, stdout, printable(stderr))
	}
	for _, l := range told(onlyEventWords(t, "kernel deploy", lines)) {
		if !strings.HasPrefix(l, phasePlanCheck) {
			t.Errorf("--yes, refused at the limit, said %q", l)
		}
	}
}
