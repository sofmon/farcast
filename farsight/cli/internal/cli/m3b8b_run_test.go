package cli

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	pbuild "github.com/sofmon/farcast/planck/build"
	tcdeploy "github.com/sofmon/farcast/technocore/deploy"
)

// m3b8bRunUID is a run reader whose farcast-system is another cluster's.
type m3b8bRunUID struct {
	*fakeRunCluster
	uid string
}

func (o m3b8bRunUID) NamespaceUID(context.Context, string) (string, error) { return o.uid, nil }

// m3b8bRunRig is run against run's fixture with its reader granted, its
// writer and its plan's reader the fake f, both seams logged.
type m3b8bRunRig struct {
	dir config.Dir
	f   *fakeRunCluster
	log *m3b8bLog
	// reader, when set, is what the plan's reader seam opens in place of f.
	reader runPlanReader
}

func newM3b8bRunRig(t *testing.T, edit func(dir config.Dir)) *m3b8bRunRig {
	t.Helper()
	dir := config.Dir(t.TempDir())
	runnableInstance(t, dir, "p43")
	grantedReader(t, dir, "p43")
	if edit != nil {
		edit(dir)
	}
	return &m3b8bRunRig{dir: dir, f: newFakeRun(twoAppManifest), log: &m3b8bLog{}}
}

func (r *m3b8bRunRig) cmd(flags ...string) *runCommand {
	c := p1Cmd(r.f)
	c.assumeYes = slices.Contains(flags, "--yes")
	newCluster := c.newCluster
	c.newCluster = func(ref clusterRef) (runCluster, error) {
		r.log.opened(ref)
		return newCluster(ref)
	}
	c.newPlanReader = func(ref clusterRef) (runPlanReader, error) {
		r.log.opened(ref)
		if r.reader != nil {
			return r.reader, nil
		}
		return r.f, nil
	}
	return c
}

// fetched reports whether the run applied its fetch Job.
func (r *m3b8bRunRig) fetched(t *testing.T) bool {
	t.Helper()
	return len(r.f.applied) > 0
}

// ADR 0024 M3b.8, decision 5.3: run asks before its fetch bills, and opens
// the writer only after that yes. With no terminal it is refused before
// anything is opened. In a terminal with a granted reader the reader reads
// the builder's ServiceAccount, the fetch plan is shown and asked, and a no
// opens no writer and fetches nothing; after a yes the writer applies the
// fetch, the reader makes the deploy plan, the review asks again, and a
// farcast-system the writer read other than the plan's is refused
// plan_changed in an interactive run's words. A reader not verified is
// refused before anything is opened; with no reader route the writer reads
// both after the first yes. Wherever the record's writer may not make the
// deploy plan's Google calls it is refused before anything is opened, in a
// terminal, under --yes and under --confirm of either plan's digest.
func TestM3b8bRunAsksBeforeTheFetch(t *testing.T) {
	t.Run("no terminal", func(t *testing.T) {
		r := newM3b8bRunRig(t, nil)
		env, _, _ := testEnvBoth(r.dir, output.ModeJSON)
		err := r.cmd().Run(t.Context(), env, runArgs)
		if err == nil || err.Error() != msgRunYes || exitCodeOf(err) != 2 {
			t.Fatalf("run with no terminal = %v; want %q", err, msgRunYes)
		}
		if got := r.log.Events(); len(got) != 0 || r.fetched(t) {
			t.Errorf("before refusing it reached %q, and fetched %v", got, r.fetched(t))
		}
	})
	t.Run("granted, the fetch declined", func(t *testing.T) {
		r := newM3b8bRunRig(t, nil)
		env, _, errb := m3b8bAsk(t, r.dir, r.log, "n")
		if err := r.cmd().Run(t.Context(), env, runArgs); err != nil {
			t.Fatalf("run, its fetch declined: %v\n%s", err, errb)
		}
		if got := r.log.Events(); !slices.Equal(got, []string{"reader", "asked"}) || r.fetched(t) {
			t.Errorf("a declined fetch reached %q, and fetched %v", got, r.fetched(t))
		}
		said := errb.String()
		if q := fmt.Sprintf(msgRunFetchQuestion, "https://github.com/example/my-platform"); !strings.Contains(said, q) ||
			strings.Index(said, "fetch: the manifest") > strings.Index(said, q) || !strings.Contains(said, "the writer: google_made_key") {
			t.Errorf("the fetch plan was not shown, then asked:\n%s", said)
		}
	})
	for _, answer := range []string{"n", "y"} {
		t.Run("granted, the deploy answered "+answer, func(t *testing.T) {
			r := newM3b8bRunRig(t, nil)
			// Fix round 2 (TS-5): the fetch Job's result is the reader's
			// read, as --confirm's is (decision 6): waited on and read
			// through the plan's reader, never through the writer that
			// applied it.
			waits, logs := 0, 0
			r.reader = m3b8t1gRunReader{fakeRunCluster: r.f, fetchWaits: &waits, fetchLogs: &logs}
			env, _, errb := m3b8bAsk(t, r.dir, r.log, "y", answer)
			if err := r.cmd().Run(t.Context(), env, runArgs); err != nil {
				t.Fatalf("run, its deploy answered %s: %v\n%s", answer, err, errb)
			}
			if got, want := r.log.Events(), []string{"reader", "asked", m3b8bWriter, "asked"}; !slices.Equal(got, want) {
				t.Errorf("run reached %q; want %q", got, want)
			}
			if !r.fetched(t) {
				t.Error("the fetch was not applied after its yes")
			}
			if waits != 1 || logs == 0 || m3b8t1gFetchWaits(r.f) != waits {
				t.Errorf("the reader waited on the fetch Job %d times and read its logs %d times, of %d waits on it in all; want the one wait, and its logs, the reader's",
					waits, logs, m3b8t1gFetchWaits(r.f))
			}
			if deployed := len(appliedAfterTheBuilds(t, r.f)) > 0; deployed != (answer == "y") {
				t.Errorf("run whose deploy was answered %s deployed %v", answer, deployed)
			}
		})
	}
	// Fix round 2 (TS-2): a reader granted before ADR 0023 M2.8, which the
	// cluster's RBAC refuses the builder's ServiceAccount, is refused before
	// the fetch question, as --confirm's is
	// (TestRunConfirmFetchChecksTheBuilderReadFirst): in A33-17's words and
	// that nothing was written, kind forbidden, with nothing asked, no writer
	// opened and no fetch Job applied.
	t.Run("granted, a reader granted before M2.8", func(t *testing.T) {
		r := newM3b8bRunRig(t, nil)
		r.reader = m3b8t1gRunReader{fakeRunCluster: r.f, refuseBuilder: true}
		env, _, errb := m3b8bAsk(t, r.dir, r.log, "y", "y")
		err := r.cmd().Run(t.Context(), env, runArgs)
		want := fmt.Sprintf(msgReaderLacksServiceAccounts, tcdeploy.DefaultNamespace, pbuild.ServiceAccount, plan.GrantPush, "p43") +
			" (kube: forbidden) Nothing was written."
		if err == nil || err.Error() != want || kindOf(classified(err)) != kindForbidden {
			t.Fatalf("run whose reader may not read the builder's ServiceAccount = %s;\nwant %q, forbidden", m3b8t1gSaid(err), want)
		}
		if got := r.log.Events(); !slices.Equal(got, []string{"reader"}) || r.fetched(t) {
			t.Errorf("it reached %q and fetched %v; want the reader alone, and no fetch", got, r.fetched(t))
		}
		if strings.Contains(errb.String(), "[y/N]") {
			t.Errorf("it asked before refusing:\n%s", printable(errb.String()))
		}
	})
	t.Run("another cluster after the first yes", func(t *testing.T) {
		r := newM3b8bRunRig(t, nil)
		r.reader = m3b8bRunUID{r.f, "u2"}
		env, _, _ := m3b8bAsk(t, r.dir, r.log, "y", "y")
		err := r.cmd().Run(t.Context(), env, runArgs)
		want := fmt.Sprintf(msgOtherClusterHead, "p43", "absent", "u2") + "; " + msgAskAgain
		if err == nil || err.Error() != want || kindOf(classified(err)) != kindPlanChanged {
			t.Fatalf("run whose writer read another cluster = %v (kind %s); want %q", err, kindOf(classified(err)), want)
		}
		if builtAnything(t, r.f) {
			t.Errorf("it built or deployed: %v", appliedKinds(t, r.f))
		}
	})
	t.Run("a reader not verified", func(t *testing.T) {
		r := newM3b8bRunRig(t, func(dir config.Dir) {
			if _, err := dir.UpdateInstanceMetadata("p43", func(m *config.InstanceMetadata) error {
				m.Reader.KeyID = ""
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
		env, _, _ := m3b8bAsk(t, r.dir, r.log, "y", "y")
		err := r.cmd().Run(t.Context(), env, runArgs)
		want := fmt.Sprintf(msgRunNeedsReaderAsk, "p43", "not uploaded",
			"run the printed Cloud Shell script, then 'farcast reader record p43 --key-id <id>' and 'farcast reader grant p43'", ", or run it with --yes")
		if err == nil || err.Error() != want {
			t.Fatalf("run with a reader not uploaded = %v; want %q", err, want)
		}
		if got := r.log.Events(); len(got) != 0 || r.fetched(t) {
			t.Errorf("before refusing it reached %q, and fetched %v", got, r.fetched(t))
		}
	})
	t.Run("no reader route", func(t *testing.T) {
		r := newM3b8bRunRig(t, func(dir config.Dir) { m3b8bNoReaderRoute(t, dir, "p43") })
		env, _, errb := m3b8bAsk(t, r.dir, r.log, "y", "y")
		if err := r.cmd().Run(t.Context(), env, runArgs); err != nil {
			t.Fatalf("run with no reader route: %v\n%s", err, errb)
		}
		if got, want := r.log.Events(), []string{"asked", m3b8bWriter, "asked"}; !slices.Equal(got, want) {
			t.Errorf("run with no reader route reached %q; want %q", got, want)
		}
		if !strings.Contains(errb.String(), fmt.Sprintf(msgNoReaderRoute, "p43")) || len(appliedAfterTheBuilds(t, r.f)) == 0 {
			t.Errorf("it did not say the cluster was not read, or did not deploy:\n%s", errb)
		}
		// Fix round 1 (P3, P9): the summary names the writer once, and says,
		// before the fetch question, when the push grant is read; since fix
		// round 2 (Q8) in run's own words: after the fetch, its notice shown
		// with the deploy review, before 'Deploy?'.
		said := errb.String()
		q := strings.Index(said, fmt.Sprintf(msgRunFetchQuestion, "https://github.com/example/my-platform"))
		if q < 0 {
			t.Fatalf("the fetch question was not asked:\n%s", said)
		}
		if n := strings.Count(said[:q], "the writer: "); n != 1 {
			t.Errorf("the summary names the writer %d times before the fetch question; want once:\n%s", n, said)
		}
		if i := strings.Index(said, msgRunPushGrantAfterFetch); i < 0 || i > q {
			t.Errorf("the summary does not say before the fetch question when the push grant is read:\n%s", said)
		}
		// Fix round 2 (Q8): build's line, whose notice follows its one
		// question, is not run's.
		if strings.Contains(said, msgPushGrantAfterYes) {
			t.Errorf("run's summary says build's line of the push grant:\n%s", printable(said))
		}
	})
	// Fix round 2 (Q5): with no reader route a writer whose key this
	// machine does not hold is refused before the summary and the fetch
	// question, by a stat of credentials.yaml (writerReadyHere), in the
	// writer's own missing-file words, without "; nothing was sent":
	// nothing is said, asked, read, opened or fetched.
	t.Run("no reader route, no installer key here", func(t *testing.T) {
		r := newM3b8bRunRig(t, func(dir config.Dir) {
			m3b8bNoReaderRoute(t, dir, "p43")
			m3b8t1gNoInstallerKey(t, dir, "p43")
		})
		reads := observeConfigReads(t)
		env, _, errb := m3b8bAsk(t, r.dir, r.log, "y", "y")
		err := r.cmd().Run(t.Context(), env, runArgs)
		if why := m3b8t1gKeyMissing(err, "p43"); why != "" {
			t.Errorf("run with no installer key here = %s", why)
		}
		m3b8t1gRefusedFirst(t, "run", r.dir, "p43", r.log, errb.String(), reads())
		if r.fetched(t) {
			t.Error("it applied the fetch Job before refusing")
		}
	})
	t.Run("a granted reader blocks an unmetered namespace", func(t *testing.T) {
		r := newM3b8bRunRig(t, nil)
		r.f.namespaces = []string{"farcast-system", "my-platform"}
		env, _, _ := m3b8bAsk(t, r.dir, r.log, "y", "y")
		err := r.cmd().Run(t.Context(), env, runArgs)
		if want := fmt.Sprintf(msgUnmeteredNamespace, "my-platform", "p43", "my-platform"); err == nil || err.Error() != want {
			t.Fatalf("an interactive run into an unmetered namespace = %v; want %q", err, want)
		}
		if builtAnything(t, r.f) {
			t.Errorf("it built or deployed: %v", appliedKinds(t, r.f))
		}
	})
	for _, mode := range []string{"in a terminal", "--yes", "--confirm of the fetch plan", "--confirm of a deploy plan"} {
		t.Run(mode+", a writer that may not call Google", func(t *testing.T) {
			r := newM3b8bRunRig(t, func(dir config.Dir) { m3b8bWriterOn(t, dir, "p43", config.RouteUploadedKey) })
			env, out, errb := testEnvBoth(r.dir, output.ModeJSON)
			c := r.cmd()
			switch mode {
			case "in a terminal":
				env, _, _ = m3b8bAsk(t, r.dir, r.log, "y", "y")
			case "--yes":
				c.assumeYes = true
			case "--confirm of a deploy plan":
				// Fix round 1 (P2): any digest but the fetch plan's is a
				// deploy plan's, whose reader would read the fetch Job; it
				// is refused before that reader is opened.
				c.consent.confirm, c.consent.confirmGiven = "sha256:"+strings.Repeat("0", 64), true
			default:
				// --plan reads no cluster and no Google: it prints the
				// fetch plan, whose digest binds the writer's route.
				c.consent.plan = true
				if err := c.Run(t.Context(), env, runArgs); err != nil {
					t.Fatalf("run --plan: %v\n%s", err, errb)
				}
				c = r.cmd()
				c.consent.confirm, c.consent.confirmGiven = printedDocument(t, out.Bytes()).Digest, true
			}
			err := c.Run(t.Context(), env, runArgs)
			if err == nil || err.Error() != fmt.Sprintf(msgGoogleUploadedKey, "p43") {
				t.Fatalf("run %s on the uploaded-key writer route = %v; want googleAPIRefused's words", mode, err)
			}
			if got := r.log.Events(); len(got) != 0 || r.fetched(t) {
				t.Errorf("before refusing it reached %q, and fetched %v", got, r.fetched(t))
			}
		})
	}
}
