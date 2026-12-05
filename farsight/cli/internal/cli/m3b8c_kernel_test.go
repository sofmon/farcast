package cli

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	tcdeploy "github.com/sofmon/farcast/technocore/deploy"
)

// ADR 0024 M3b.8, builder C: kernel meter and kernel confirm, which asked
// nothing, ask before their writer opens (decision 5.2); --yes is their
// consent, and a report, a no-op and an empty window ask nothing.

// m3b8cKernelRow is kernel meter or kernel confirm, on an instance its setup
// records, with the question it asks.
type m3b8cKernelRow struct {
	name     string
	setup    func(t *testing.T, dir config.Dir)
	cmd      func(open func(clusterRef) (clusterApplier, error)) Command
	args     []string
	flags    []string
	question string
}

// m3b8cKernelRows are kernel meter adding a namespace, adding one where
// 'reader grant' recorded the metered scope (so it binds the reader there),
// removing one, adding two of which one is metered already (with and
// without the reader bound), removing two of which one is not metered,
// removing one that is not metered, and kernel confirm pushing a window.
func m3b8cKernelRows() []m3b8cKernelRow {
	meter := func(open func(clusterRef) (clusterApplier, error)) Command {
		c := &kernelMeterCommand{}
		c.deployer.newCluster = open
		return c
	}
	confirm := func(open func(clusterRef) (clusterApplier, error)) Command {
		c := &kernelConfirmCommand{}
		c.deployer.newCluster, c.deployer.now = open, planClock
		return c
	}
	return []m3b8cKernelRow{
		{"kernel meter", func(t *testing.T, dir config.Dir) { meteredInstance(t, dir, "p42", tcdeploy.DefaultNamespace) },
			meter, []string{"p42", "demo", "other"}, nil, `Meter namespace(s) demo, other on instance "p42"? [y/N]: `},
		{"kernel meter, the reader bound", func(t *testing.T, dir config.Dir) {
			meteredInstance(t, dir, "p42", tcdeploy.DefaultNamespace)
			withReader(t, dir, "p42", "metered")
		}, meter, []string{"p42", "demo"}, nil, `Meter namespace(s) demo on instance "p42" and bind its reader there? [y/N]: `},
		{"kernel meter --remove", func(t *testing.T, dir config.Dir) { meteredInstance(t, dir, "p42", tcdeploy.DefaultNamespace, "demo") },
			meter, []string{"p42", "demo"}, []string{"--remove"}, `Stop metering namespace(s) demo on instance "p42"? [y/N]: `},
		// The question names what the plan changes (fix round 1, P8): of
		// the namespaces asked for, only those newly metered, with the
		// reader bound in those alone; with --remove, only those it stops
		// metering, or, when it stops none, that it writes the list again
		// unchanged.
		{"kernel meter, one metered already", func(t *testing.T, dir config.Dir) { meteredInstance(t, dir, "p42", tcdeploy.DefaultNamespace, "demo") },
			meter, []string{"p42", "demo", "other"}, nil, `Meter namespace(s) other on instance "p42"? [y/N]: `},
		{"kernel meter, the reader bound, one metered already", func(t *testing.T, dir config.Dir) {
			meteredInstance(t, dir, "p42", tcdeploy.DefaultNamespace, "demo")
			withReader(t, dir, "p42", "metered")
		}, meter, []string{"p42", "demo", "other"}, nil, `Meter namespace(s) other on instance "p42" and bind its reader there? [y/N]: `},
		{"kernel meter --remove, one not metered", func(t *testing.T, dir config.Dir) { meteredInstance(t, dir, "p42", tcdeploy.DefaultNamespace, "demo") },
			meter, []string{"p42", "other", "demo"}, []string{"--remove"}, `Stop metering namespace(s) demo on instance "p42"? [y/N]: `},
		{"kernel meter --remove, none metered", func(t *testing.T, dir config.Dir) { meteredInstance(t, dir, "p42", tcdeploy.DefaultNamespace, "demo") },
			meter, []string{"p42", "other"}, []string{"--remove"}, `Instance "p42" meters none of other; write its metered list again, unchanged? [y/N]: `},
		{"kernel confirm", func(t *testing.T, dir config.Dir) { kernelInstance(t, dir, "p42") },
			confirm, []string{"p42"}, []string{"--amount", "2.5", "--from", planMonth(1), "--to", planMonth(2)},
			fmt.Sprintf(`Record USD 2.50 as instance "p42"'s confirmed spending for %s..%s? [y/N]: `, planMonth(1), planMonth(2))},
	}
}

// kernel meter's and kernel confirm's synopsis lines list -y, their
// consent since ADR 0024 M3b.8, before --plan and --confirm, as storage key
// pin's does (fix round 1, P4): a scheduled run written from the synopsis
// passes it, and without it a change with no terminal is refused.
func TestM3b8cKernelSynopsesListYes(t *testing.T) {
	for _, c := range []struct {
		name string
		cmd  Command
	}{{"kernel meter", &kernelMeterCommand{}}, {"kernel confirm", &kernelConfirmCommand{}}} {
		synopsis, _, _ := strings.Cut(c.cmd.Usage(), "\n")
		if !strings.HasPrefix(synopsis, "Usage: farcast "+c.name+" <instance> ") || !strings.HasSuffix(synopsis, " [-y] [--plan | --confirm <digest>]") {
			t.Errorf("%s's synopsis is %q; want it to list [-y] before [--plan | --confirm <digest>]", c.name, synopsis)
		}
	}
}

// m3b8cKernelRowNamed is the row of m3b8cKernelRows named name.
func m3b8cKernelRowNamed(t *testing.T, name string) m3b8cKernelRow {
	t.Helper()
	for _, row := range m3b8cKernelRows() {
		if row.name == name {
			return row
		}
	}
	t.Fatalf("no row %q", name)
	return m3b8cKernelRow{}
}

// m3b8cKernelRun is one run of row against dir, with flags after the row's,
// in mode, its stdin what in gives for it (no terminal for a nil in): the
// kinds of consent its writer was asked for, the streams it applied, what it
// printed on stderr, and its error.
type m3b8cKernelRun struct {
	kinds   []devicekey.ConsentKind
	applied int
	errb    string
	err     error
}

func (row m3b8cKernelRow) run(t *testing.T, dir config.Dir, mode output.Mode, in func(got *m3b8cKernelRun) io.Reader, flags ...string) *m3b8cKernelRun {
	t.Helper()
	got := &m3b8cKernelRun{}
	fc := &fakeCluster{}
	c := withFlags(t, row.cmd(func(r clusterRef) (clusterApplier, error) {
		got.kinds = append(got.kinds, r.Consent.Kind())
		return fc, nil
	}), append(slices.Clone(row.flags), flags...)...)
	env, _, errb := testEnvBoth(dir, mode)
	if in != nil {
		env.In = in(got)
	}
	got.err = c.Run(t.Context(), env, row.args)
	got.applied, got.errb = len(fc.applied), errb.String()
	return got
}

// ADR 0024 M3b.8 (decision 5.2, departure 1): in a terminal, kernel meter and
// kernel confirm print their plan's lines and ask, phrased from the plan,
// and their writer opens only after the yes, with a terminal's consent: when
// the answer is read, no writer has been asked for. A "no" opens no writer,
// changes no record and applies nothing; a yes opens it once, ConsentAnswered,
// and applies the plan's stream.
func TestM3b8cKernelMeterAndConfirmAskBeforeTheWriter(t *testing.T) {
	setInteractive(t, true)
	for _, row := range m3b8cKernelRows() {
		for _, answer := range []string{"n", "y"} {
			t.Run(row.name+", "+answer, func(t *testing.T) {
				dir := config.Dir(t.TempDir())
				row.setup(t, dir)
				before := treeFiles(t, string(dir))
				atAnswer := -1
				got := row.run(t, dir, output.ModeHuman, func(got *m3b8cKernelRun) io.Reader {
					return m3b8cAnswering(answer+"\n", func() { atAnswer = len(got.kinds) })
				})
				if !strings.Contains(got.errb, row.question) {
					t.Errorf("%s did not ask %q:\n%s", row.name, row.question, got.errb)
				}
				if atAnswer != 0 {
					t.Errorf("%s asked for its writer %d times before its question was answered; want none", row.name, atAnswer)
				}
				if answer == "n" {
					if got.err != nil || len(got.kinds) != 0 || got.applied != 0 || !strings.Contains(got.errb, "Aborted.") {
						t.Errorf("%s answered no = %v, the writer asked for %d times, %d applies; want Aborted, nothing opened or applied",
							row.name, got.err, len(got.kinds), got.applied)
					}
					sameFiles(t, row.name+" answered no", before, treeFiles(t, string(dir)))
					return
				}
				if got.err != nil {
					t.Fatalf("%s answered yes: %v\n%s", row.name, got.err, got.errb)
				}
				if !slices.Equal(got.kinds, []devicekey.ConsentKind{devicekey.ConsentAnswered}) || got.applied != 1 {
					t.Errorf("%s answered yes: the writer was asked for with %v, %d applies; want once, ConsentAnswered, one apply", row.name, got.kinds, got.applied)
				}
			})
		}
	}
}

// ADR 0024 M3b.8 (decision 5): with no terminal and no answer, kernel meter
// and kernel confirm are refused in their new words, usage errors, exit 2,
// ending with the plan's route, before their writer is asked for and before
// the record changes; with --yes, a script's or a scheduled run's consent,
// they ask nothing and open the writer once, ConsentYes. A report, a no-op
// and an empty window still answer with no terminal and no --yes, in either
// mode, asking for no writer.
func TestM3b8cKernelMeterAndConfirmRefuseWithNoTerminal(t *testing.T) {
	for _, row := range m3b8cKernelRows() {
		want := msgKernelMeterYes
		if row.name == "kernel confirm" {
			want = msgKernelConfirmYes
		}
		for _, mode := range []output.Mode{output.ModeHuman, output.ModeJSON} {
			t.Run(row.name+", "+m3b8cModeName(mode), func(t *testing.T) {
				dir := config.Dir(t.TempDir())
				row.setup(t, dir)
				before := treeFiles(t, string(dir))
				got := row.run(t, dir, mode, nil)
				var ue *usageError
				if !errors.As(got.err, &ue) || got.err.Error() != want || exitCodeOf(got.err) != 2 || !strings.HasSuffix(want, consentSuffix) {
					t.Errorf("%s with no terminal = %v (exit %d); want the usage error %q", row.name, got.err, exitCodeOf(got.err), want)
				}
				if len(got.kinds) != 0 || got.applied != 0 || strings.Contains(got.errb, "[y/N]") {
					t.Errorf("%s with no terminal asked for its writer %d times, applied %d and asked: %q", row.name, len(got.kinds), got.applied, got.errb)
				}
				sameFiles(t, row.name+" with no terminal", before, treeFiles(t, string(dir)))

				yes := row.run(t, dir, mode, nil, "--yes")
				if yes.err != nil || !slices.Equal(yes.kinds, []devicekey.ConsentKind{devicekey.ConsentYes}) || yes.applied != 1 || strings.Contains(yes.errb, "[y/N]") {
					t.Errorf("%s --yes = %v, the writer asked for with %v, %d applies, stderr %q; want it done, unasked, ConsentYes",
						row.name, yes.err, yes.kinds, yes.applied, yes.errb)
				}
			})
		}
	}

	for _, row := range []struct {
		name  string
		setup func(t *testing.T, dir config.Dir)
		run   func(t *testing.T, dir config.Dir, mode output.Mode) *m3b8cKernelRun
	}{
		{"kernel meter's report", func(t *testing.T, dir config.Dir) { meteredInstance(t, dir, "p42", tcdeploy.DefaultNamespace) },
			func(t *testing.T, dir config.Dir, mode output.Mode) *m3b8cKernelRun {
				r := m3b8cKernelRowNamed(t, "kernel meter")
				r.args = []string{"p42"}
				return r.run(t, dir, mode, nil)
			}},
		{"kernel meter's no-op", func(t *testing.T, dir config.Dir) { meteredInstance(t, dir, "p42", tcdeploy.DefaultNamespace, "demo") },
			func(t *testing.T, dir config.Dir, mode output.Mode) *m3b8cKernelRun {
				r := m3b8cKernelRowNamed(t, "kernel meter")
				r.args = []string{"p42", "demo"}
				return r.run(t, dir, mode, nil)
			}},
		{"kernel confirm's empty window", func(t *testing.T, dir config.Dir) { kernelInstance(t, dir, "p42") },
			func(t *testing.T, dir config.Dir, mode output.Mode) *m3b8cKernelRun {
				r := m3b8cKernelRowNamed(t, "kernel confirm")
				r.flags = []string{"--amount", "0", "--from", planMonth(2), "--to", planMonth(2)}
				return r.run(t, dir, mode, nil)
			}},
	} {
		for _, mode := range []output.Mode{output.ModeHuman, output.ModeJSON} {
			t.Run(row.name+", "+m3b8cModeName(mode), func(t *testing.T) {
				dir := config.Dir(t.TempDir())
				row.setup(t, dir)
				got := row.run(t, dir, mode)
				if got.err != nil || len(got.kinds) != 0 || got.applied != 0 || strings.Contains(got.errb, "[y/N]") {
					t.Errorf("%s with no terminal = %v, the writer asked for %d times, %d applies, stderr %q; want it answered, unasked, opening nothing",
						row.name, got.err, len(got.kinds), got.applied, got.errb)
				}
			})
		}
	}
}

// m3b8cCertificateKernel is "atlas" recorded on the certificate route for
// both roles, its reader granted, its kernel deployed and metering
// farcast-system, against a cluster fake and a federation (the seams set):
// the cluster fake, the federation, the config directory, the fixture and
// the identity log.
func m3b8cCertificateKernel(t *testing.T) (*kubetest.Server, *kubetest.Federation, config.Dir, *certificateFixture, *identityLog) {
	t.Helper()
	s, fake, dir, _, f, log := certificateReaderInstance(t, "atlas", config.RouteCertificate, true, nil)
	if _, err := dir.UpdateInstanceMetadata("atlas", func(m *config.InstanceMetadata) error {
		m.Kernel = &config.Kernel{Deployed: true, Image: "img@sha256:x", Replicas: 1, Limit: 50, Namespaces: []string{tcdeploy.DefaultNamespace}}
		m.CostLimit = config.CostLimit{Amount: 50, Currency: "USD", Period: "monthly"}
		return nil
	}); err != nil {
		stepFailed(t, "dir.UpdateInstanceMetadata", err)
	}
	return s, fake, dir, f, log
}

// ADR 0024 M3b.8 (decision 11's certificate writer, for these two): on the
// certificate route, kernel meter and kernel confirm run in a terminal
// against the fakes. When the answer is read, nothing of the writer has
// been opened, exchanged or impersonated; a "no" leaves it so, and sends
// nothing to the cluster; a yes opens the writer's keys once, with a
// terminal's consent, exchanges the writer's leaf once at its audience, and
// applies as the federated writer, never reaching the installer's key.
func TestM3b8cKernelMeterAndConfirmOnTheCertificateRoute(t *testing.T) {
	for _, row := range []struct {
		name string
		cmd  func(t *testing.T) Command
		args []string
	}{
		{"kernel meter", func(*testing.T) Command { return &kernelMeterCommand{} }, []string{"atlas", "demo"}},
		{"kernel confirm", func(t *testing.T) Command {
			c := withFlags(t, &kernelConfirmCommand{}, "--amount", "2.5", "--from", planMonth(1), "--to", planMonth(2))
			c.deployer.now = planClock
			return c
		}, []string{"atlas"}},
	} {
		for _, answer := range []string{"n", "y"} {
			t.Run(row.name+", "+answer, func(t *testing.T) {
				setInteractive(t, true)
				s, fake, dir, f, log := m3b8cCertificateKernel(t)
				keys := countInstallerKeyReads(t)
				var writersAtAnswer, exchangesAtAnswer int
				env, _, errb := testEnvBoth(dir, output.ModeHuman)
				env.In = m3b8cAnswering(answer+"\n", func() {
					writersAtAnswer, exchangesAtAnswer = len(writerCalls(log)), len(fake.Requests())
				})
				err := row.cmd(t).Run(t.Context(), env, row.args)
				if err != nil {
					t.Fatalf("%s answered %s: %s", row.name, answer, printable(err.Error()))
				}
				if writersAtAnswer != 0 || exchangesAtAnswer != 0 {
					t.Errorf("%s: when the answer was read, the writer was opened %d times and the federation asked %d times; want neither",
						row.name, writersAtAnswer, exchangesAtAnswer)
				}
				if n := keys.Count(); n != 0 {
					t.Errorf("%s reached the installer's key %d times on the certificate route", row.name, n)
				}
				if answer == "n" {
					noWriterOpened(t, row.name+" answered no", log)
					if n := len(s.Requests()) + len(fake.Requests()); n != 0 || !strings.Contains(errb.String(), "Aborted.") {
						t.Errorf("%s answered no sent %d requests; want none, and Aborted", row.name, n)
					}
					return
				}
				writerOpenedWith(t, row.name+" answered yes", log, devicekey.ConsentAnswered)
				applies := 0
				for _, r := range s.Requests() {
					if r.As != fedWriterLabel {
						t.Errorf("%s: the cluster saw a request as %q; want the federated writer's alone", row.name, r.As)
					}
					if r.Method == http.MethodPatch {
						applies++
					}
				}
				exchanges := 0
				for _, r := range fake.Requests() {
					if r.Server == "sts" && r.Form.Get("audience") == f.WriterAudience {
						exchanges++
					}
				}
				if applies == 0 || exchanges != 1 {
					t.Errorf("%s answered yes: %d applies as the federated writer, %d exchanges of its leaf; want applies, and one exchange", row.name, applies, exchanges)
				}
			})
		}
	}
}

// m3b8cKernelMeterRefusalNamesThePlan is TestNonInteractiveRefusalsNameThePlan's
// row for kernel meter (ADR 0024 M3b.8): with no terminal and no answer it
// is refused through the router, exit 2, naming --yes and the plan's route,
// having asked for no writer and written nothing.
func m3b8cKernelMeterRefusalNamesThePlan(t *testing.T) {
	dir := config.Dir(t.TempDir())
	meteredInstance(t, dir, "p42", tcdeploy.DefaultNamespace)
	before := treeFiles(t, string(dir))
	if stdout, stderr, code := farcastIn(t, dir, "kernel", "meter", "p42", "demo"); code != 2 || stdout != "" ||
		!strings.Contains(stderr, "farcast kernel: "+msgKernelMeterYes+"\n") {
		t.Errorf("kernel meter without a terminal: exit %d, %q %q", code, stdout, stderr)
	}
	sameFiles(t, "kernel meter without a terminal", before, treeFiles(t, string(dir)))
}

// m3b8cKernelConfirmRefusalNamesThePlan is TestNonInteractiveRefusalsNameThePlan's
// row for kernel confirm (ADR 0024 M3b.8): with no terminal and no answer
// it is refused through the router, exit 2, naming --yes, which a scheduled
// push passes, and the plan's route, having written nothing.
func m3b8cKernelConfirmRefusalNamesThePlan(t *testing.T) {
	dir := config.Dir(t.TempDir())
	kernelInstance(t, dir, "p42")
	before := treeFiles(t, string(dir))
	if stdout, stderr, code := farcastIn(t, dir, "kernel", "confirm", "p42", "--amount", "1", "--from", thisMonth(1), "--to", thisMonth(2)); code != 2 ||
		stdout != "" || !strings.Contains(stderr, "farcast kernel: "+msgKernelConfirmYes+"\n") {
		t.Errorf("kernel confirm without a terminal: exit %d, %q %q", code, stdout, stderr)
	}
	sameFiles(t, "kernel confirm without a terminal", before, treeFiles(t, string(dir)))
}

// The two rows above, through the router, for TestNonInteractiveRefusalsNameThePlan
// to take up (ADR 0024 M3b.8).
func TestM3b8cKernelRefusalsThroughTheRouter(t *testing.T) {
	t.Run("kernel meter", m3b8cKernelMeterRefusalNamesThePlan)
	t.Run("kernel confirm", m3b8cKernelConfirmRefusalNamesThePlan)
}
