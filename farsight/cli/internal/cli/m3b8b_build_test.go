package cli

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
)

// m3b8bOtherUID is a build writer whose farcast-system is another cluster's.
type m3b8bOtherUID struct {
	*fakeJobs
	uid string
}

func (o m3b8bOtherUID) NamespaceUID(context.Context, string) (string, error) { return o.uid, nil }

// m3b8bBuildRig is build against a metered instance whose reader is granted,
// its provider fp, its writer fj and its plan's reader fakes, both seams
// logged.
type m3b8bBuildRig struct {
	dir config.Dir
	fj  *fakeJobs
	fp  *fakeProvider
	log *m3b8bLog
	// writer, when set, is what the writer's seam opens in place of fj.
	writer jobWaiter
}

func newM3b8bBuildRig(t *testing.T, edit func(dir config.Dir)) *m3b8bBuildRig {
	t.Helper()
	dir := config.Dir(t.TempDir())
	meteringInstance(t, dir, "p42")
	grantedReader(t, dir, "p42")
	if edit != nil {
		edit(dir)
	}
	return &m3b8bBuildRig{dir: dir, fj: &fakeJobs{accounts: fixtureAccounts(), result: succeeded("sha256:" + strings.Repeat("c", 64))},
		fp: &fakeProvider{}, log: &m3b8bLog{}}
}

func (r *m3b8bBuildRig) cmd(t *testing.T, flags ...string) *buildCommand {
	t.Helper()
	opened := 0
	c := buildPlanCmd(t, r.fj, &fakeBuilder{}, &opened,
		append([]string{"--repo", "https://github.com/example/repo.git", "--app", "api", "--builder-image", builderDigest}, flags...)...)
	c.openProvider = providerOf(r.fp)
	newCluster, newReader := c.newCluster, c.newPlanReader
	c.newCluster = func(ref clusterRef) (jobWaiter, error) {
		r.log.opened(ref)
		if r.writer != nil {
			return r.writer, nil
		}
		return newCluster(ref)
	}
	c.newPlanReader = func(ref clusterRef) (buildPlanReader, error) {
		r.log.opened(ref)
		return newReader(ref)
	}
	return c
}

// ADR 0024 M3b.8, decision 5: build's plan, then its question, then the
// writer: refused with no terminal before anything is opened; in a terminal
// read as the granted reader, asked, and the writer opened only after the
// yes, its farcast-system compared with the plan's; with no reader route
// asked from a summary of the record, before the provider is opened, and
// read as the writer after the yes; and under --yes refused before the
// writer opens where the record's writer may not make the plan's Google
// calls.
func TestM3b8bBuildAsksBeforeTheWriter(t *testing.T) {
	t.Run("no terminal", func(t *testing.T) {
		r := newM3b8bBuildRig(t, nil)
		env, _, _ := testEnvBoth(r.dir, output.ModeJSON)
		err := r.cmd(t).Run(t.Context(), env, []string{"p42"})
		job := buildCost(&config.InstanceMetadata{}).OneOff[0]
		if want := fmt.Sprintf(msgBuildCostYes, job.CPUMilli/1000, job.MemMiB); err == nil || err.Error() != want || exitCodeOf(err) != 2 {
			t.Fatalf("build with no terminal = %v; want %q", err, want)
		}
		if got := r.log.Events(); len(got) != 0 || len(r.fp.grantCalls) != 0 {
			t.Errorf("before refusing it reached %q and asked the provider %q", got, r.fp.grantCalls)
		}
	})
	for _, answer := range []string{"n", "y"} {
		t.Run("granted, answered "+answer, func(t *testing.T) {
			r := newM3b8bBuildRig(t, nil)
			env, _, errb := m3b8bAsk(t, r.dir, r.log, answer)
			if err := r.cmd(t).Run(t.Context(), env, []string{"p42"}); err != nil {
				t.Fatalf("build answered %s: %v\n%s", answer, err, errb)
			}
			want := []string{"reader", "asked"}
			if answer == "y" {
				want = append(want, m3b8bWriter)
			}
			if got := r.log.Events(); !slices.Equal(got, want) {
				t.Errorf("build answered %s reached %q; want %q", answer, got, want)
			}
			if applied := len(r.fj.applied) > 0; applied != (answer == "y") {
				t.Errorf("build answered %s applied %d streams", answer, len(r.fj.applied))
			}
		})
	}
	t.Run("another cluster after the yes", func(t *testing.T) {
		r := newM3b8bBuildRig(t, nil)
		r.writer = m3b8bOtherUID{r.fj, "u2"}
		env, _, _ := m3b8bAsk(t, r.dir, r.log, "y")
		err := r.cmd(t).Run(t.Context(), env, []string{"p42"})
		want := fmt.Sprintf(msgOtherClusterHead, "p42", "u2", "absent") + "; " + msgAskAgain
		if err == nil || err.Error() != want || kindOf(classified(err)) != kindPlanChanged {
			t.Fatalf("build whose writer reads another cluster = %v (kind %s); want %q", err, kindOf(classified(err)), want)
		}
		if len(r.fj.applied) != 0 {
			t.Errorf("it applied %d streams", len(r.fj.applied))
		}
	})
	t.Run("a reader not verified", func(t *testing.T) {
		r := newM3b8bBuildRig(t, func(dir config.Dir) {
			if _, err := dir.UpdateInstanceMetadata("p42", func(m *config.InstanceMetadata) error {
				m.Reader.GrantedAt = time.Time{}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
		env, _, _ := m3b8bAsk(t, r.dir, r.log, "y")
		err := r.cmd(t).Run(t.Context(), env, []string{"p42"})
		want := fmt.Sprintf(msgAskNeedsReader, "build", "p42", "not granted", "run 'farcast reader grant p42'", ", or run it with --yes")
		if err == nil || err.Error() != want {
			t.Fatalf("build with a reader not verified = %v; want %q", err, want)
		}
		if got := r.log.Events(); len(got) != 0 {
			t.Errorf("before refusing it reached %q", got)
		}
	})
	for _, answer := range []string{"n", "y"} {
		t.Run("no reader route, answered "+answer, func(t *testing.T) {
			r := newM3b8bBuildRig(t, func(dir config.Dir) { m3b8bNoReaderRoute(t, dir, "p42") })
			env, _, errb := m3b8bAsk(t, r.dir, r.log, answer)
			var askedAtTheQuestion []string
			env.In.(*m3b8bAnswers).onAnswer = func(int) { askedAtTheQuestion = slices.Clone(r.fp.grantCalls) }
			if err := r.cmd(t).Run(t.Context(), env, []string{"p42"}); err != nil {
				t.Fatalf("build answered %s: %v\n%s", answer, err, errb)
			}
			want := []string{"asked"}
			if answer == "y" {
				want = append(want, m3b8bWriter)
			}
			if got := r.log.Events(); !slices.Equal(got, want) {
				t.Errorf("build answered %s reached %q; want %q", answer, got, want)
			}
			if len(askedAtTheQuestion) != 0 {
				t.Errorf("the provider was asked %q before the question", askedAtTheQuestion)
			}
			if s := errb.String(); !strings.Contains(s, fmt.Sprintf(msgNoReaderRoute, "p42")) || !strings.Contains(s, "build: api from") {
				t.Errorf("the summary was not said before the question:\n%s", s)
			}
			// Fix round 1 (P9): before its question the summary says that
			// the push grant is read after the yes, and that a grant found
			// missing then does not stop the build.
			if s, i := errb.String(), strings.Index(errb.String(), msgPushGrantAfterYes); i < 0 || i > strings.Index(s, "Build it? [y/N]") {
				t.Errorf("the summary does not say before the question that the push grant is read after the yes:\n%s", s)
			}
			// Fix round 2 (Q8): in build's words alone; run's line, which
			// defers the notice to a later question, is not build's.
			if strings.Contains(errb.String(), msgRunPushGrantAfterFetch) {
				t.Errorf("build's summary says run's line of the push grant:\n%s", printable(errb.String()))
			}
			if applied := len(r.fj.applied) > 0; applied != (answer == "y") {
				t.Errorf("build answered %s applied %d streams", answer, len(r.fj.applied))
			}
		})
	}
	t.Run("--yes, a writer that may not call Google", func(t *testing.T) {
		r := newM3b8bBuildRig(t, func(dir config.Dir) { m3b8bWriterOn(t, dir, "p42", config.RouteUploadedKey) })
		env, _, _ := testEnvBoth(r.dir, output.ModeJSON)
		err := r.cmd(t, "--yes").Run(t.Context(), env, []string{"p42"})
		if err == nil || err.Error() != fmt.Sprintf(msgGoogleUploadedKey, "p42") {
			t.Fatalf("build --yes on the uploaded-key writer route = %v; want googleAPIRefused's words", err)
		}
		if got := r.log.Events(); len(got) != 0 || len(r.fp.grantCalls) != 0 {
			t.Errorf("before refusing it reached %q and asked the provider %q", got, r.fp.grantCalls)
		}
	})
	// Fix round 2 (Q5): with no reader route a writer whose key this
	// machine does not hold is refused before the summary and the question,
	// by a stat of credentials.yaml (writerReadyHere), in the writer's own
	// missing-file words, without "; nothing was sent": nothing is said,
	// asked, read or opened, the provider included.
	t.Run("no reader route, no installer key here", func(t *testing.T) {
		r := newM3b8bBuildRig(t, func(dir config.Dir) {
			m3b8bNoReaderRoute(t, dir, "p42")
			m3b8t1gNoInstallerKey(t, dir, "p42")
		})
		reads := observeConfigReads(t)
		env, _, errb := m3b8bAsk(t, r.dir, r.log, "y")
		err := r.cmd(t).Run(t.Context(), env, []string{"p42"})
		if why := m3b8t1gKeyMissing(err, "p42"); why != "" {
			t.Errorf("build with no installer key here = %s", why)
		}
		m3b8t1gRefusedFirst(t, "build", r.dir, "p42", r.log, errb.String(), reads())
		if len(r.fp.grantCalls)+len(r.fj.applied) != 0 {
			t.Errorf("before refusing it asked the provider %q and applied %d streams", r.fp.grantCalls, len(r.fj.applied))
		}
	})
}
