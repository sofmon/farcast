package cli

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
)

// m3b8bKernel is kernel deploy on the kernel rig with its two seams logged
// on log: the plan's reader and the writer, each with the consent it was
// opened with.
func m3b8bKernel(t *testing.T, r *kernelRig, log *m3b8bLog, flags ...string) *kernelDeployCommand {
	t.Helper()
	c := r.cmd(t, flags...)
	newCluster, newReader := c.deployer.newCluster, c.newPlanReader
	c.deployer.newCluster = func(ref clusterRef) (clusterApplier, error) {
		log.opened(ref)
		return newCluster(ref)
	}
	c.newPlanReader = func(ref clusterRef) (kernelDeployReader, error) {
		log.opened(ref)
		return newReader(ref)
	}
	return c
}

// ADR 0024 M3b.8, decision 5: kernel deploy's plan, then its question, then
// the writer, in every mode.
//
//   - With no terminal and no --yes it is refused, in its cost gate's words,
//     before anything is opened: no reader, no writer, no provider.
//   - In a terminal with a granted reader (N1) the plan is read as the
//     reader, then the cost is asked; a no opens no writer and writes
//     nothing, and a yes opens the writer with the terminal's answer
//     (ConsentAnswered) and deploys.
//   - A farcast-system the writer reads other than the one the plan read is
//     refused plan_changed, in an interactive run's words, with nothing
//     written.
//   - A reader present and not verified is refused before anything is
//     opened, in an interactive run's words, naming --yes where it works.
//   - With no reader route the run prints a summary from the record, says
//     the cluster was not read, and asks before anything is opened, the
//     provider included; after a yes the writer reads the plan and deploys.
//   - --yes on a record whose writer may not make the plan's Google calls is
//     refused in googleAPIRefused's words before the writer opens.
func TestM3b8bKernelDeployAsksBeforeTheWriter(t *testing.T) {
	t.Run("no terminal", func(t *testing.T) {
		r := newKernelRig(t, nil)
		log := &m3b8bLog{}
		env, _, _ := testEnvBoth(r.dir, output.ModeJSON)
		err := m3b8bKernel(t, r, log).Run(t.Context(), env, []string{writeName})
		if want := fmt.Sprintf(msgKernelCostYes, amount(cents(kernelMonthlyUSD))); err == nil || err.Error() != want || exitCodeOf(err) != 2 {
			t.Fatalf("kernel deploy with no terminal = %v; want %q", err, want)
		}
		if got := log.Events(); len(got) != 0 || r.opened != 0 || len(r.fc.applied) != 0 {
			t.Errorf("before refusing it opened %q and the provider %d times, and applied %d streams", got, r.opened, len(r.fc.applied))
		}
	})
	for _, answer := range []string{"n", "y"} {
		t.Run("granted, answered "+answer, func(t *testing.T) {
			r := newKernelRig(t, nil)
			log := &m3b8bLog{}
			env, _, errb := m3b8bAsk(t, r.dir, log, answer)
			if err := m3b8bKernel(t, r, log).Run(t.Context(), env, []string{writeName}); err != nil {
				t.Fatalf("kernel deploy, answered %s: %v\n%s", answer, err, errb)
			}
			want := []string{"reader", "asked"}
			if answer == "y" {
				want = append(want, m3b8bWriter)
			}
			if got := log.Events(); !slices.Equal(got, want) {
				t.Errorf("kernel deploy answered %s reached %q; want %q", answer, got, want)
			}
			if applied := len(r.fc.applied) > 0; applied != (answer == "y") {
				t.Errorf("kernel deploy answered %s applied %d streams", answer, len(r.fc.applied))
			}
		})
	}
	t.Run("another cluster after the yes", func(t *testing.T) {
		r := newKernelRig(t, nil)
		log := &m3b8bLog{}
		env, _, _ := m3b8bAsk(t, r.dir, log, "y")
		env.In.(*m3b8bAnswers).onAnswer = func(int) { r.fc.uid = "u2" }
		err := m3b8bKernel(t, r, log).Run(t.Context(), env, []string{writeName})
		want := fmt.Sprintf(msgOtherClusterHead, writeName, "u2", "u1") + "; " + msgAskAgain
		if err == nil || err.Error() != want || kindOf(classified(err)) != kindPlanChanged {
			t.Fatalf("kernel deploy whose writer reads another cluster = %v (kind %s); want %q", err, kindOf(classified(err)), want)
		}
		if len(r.fc.applied) != 0 || len(r.fp.ensured) != 0 {
			t.Errorf("it applied %d streams and ensured %d registries", len(r.fc.applied), len(r.fp.ensured))
		}
	})
	t.Run("a reader not verified", func(t *testing.T) {
		r := newKernelRig(t, func(m *config.InstanceMetadata) { m.Reader.GrantedAt = time.Time{} })
		log := &m3b8bLog{}
		env, _, _ := m3b8bAsk(t, r.dir, log, "y")
		err := m3b8bKernel(t, r, log).Run(t.Context(), env, []string{writeName})
		want := fmt.Sprintf(msgAskNeedsReader, "kernel deploy", writeName, "not granted", "run 'farcast reader grant atlas'", ", or run it with --yes")
		if err == nil || err.Error() != want || kindOf(classified(err)) != kindCredentialMissing {
			t.Fatalf("kernel deploy with a reader not verified = %v; want %q", err, want)
		}
		if got := log.Events(); len(got) != 0 || r.opened != 0 {
			t.Errorf("before refusing it reached %q and opened the provider %d times", got, r.opened)
		}
	})
	for _, answer := range []string{"n", "y"} {
		t.Run("no reader route, answered "+answer, func(t *testing.T) {
			r := newKernelRig(t, nil)
			m3b8bNoReaderRoute(t, r.dir, writeName)
			log := &m3b8bLog{}
			env, _, errb := m3b8bAsk(t, r.dir, log, answer)
			openedAtTheQuestion := -1
			env.In.(*m3b8bAnswers).onAnswer = func(int) { openedAtTheQuestion = r.opened }
			if err := m3b8bKernel(t, r, log).Run(t.Context(), env, []string{writeName}); err != nil {
				t.Fatalf("kernel deploy, answered %s: %v\n%s", answer, err, errb)
			}
			want := []string{"asked"}
			if answer == "y" {
				want = append(want, m3b8bWriter)
			}
			if got := log.Events(); !slices.Equal(got, want) {
				t.Errorf("kernel deploy answered %s reached %q; want %q", answer, got, want)
			}
			if openedAtTheQuestion != 0 {
				t.Errorf("the provider was opened %d times before the question", openedAtTheQuestion)
			}
			summary := fmt.Sprintf(msgNoReaderRoute, writeName)
			if s := errb.String(); !strings.Contains(s, summary) || strings.Index(s, summary) > strings.Index(s, "Deploy it? [y/N]") ||
				!strings.Contains(s, "kernel settings: ") || !strings.Contains(s, "the writer: google_made_key") {
				t.Errorf("the summary was not said before the question:\n%s", s)
			}
			if applied := len(r.fc.applied) > 0; applied != (answer == "y") {
				t.Errorf("kernel deploy answered %s applied %d streams", answer, len(r.fc.applied))
			}
		})
	}
	t.Run("no reader route, a block found after the yes", func(t *testing.T) {
		r := newKernelRig(t, nil)
		m3b8bNoReaderRoute(t, r.dir, writeName)
		log := &m3b8bLog{}
		env, _, _ := m3b8bAsk(t, r.dir, log, "y")
		err := m3b8bKernel(t, r, log, "--namespaces", "web").Run(t.Context(), env, []string{writeName})
		if err == nil || !strings.Contains(err.Error(), "cannot meter web: no such namespace") {
			t.Fatalf("kernel deploy into a namespace the writer did not find = %v; want its block", err)
		}
		if got := log.Events(); !slices.Equal(got, []string{"asked", m3b8bWriter}) || len(r.fc.applied) != 0 || len(r.fp.ensured) != 0 {
			t.Errorf("it reached %q, applied %d streams and ensured %d registries; want the writer's reads alone", got, len(r.fc.applied), len(r.fp.ensured))
		}
	})
	t.Run("--yes, a writer that may not call Google", func(t *testing.T) {
		r := newKernelRig(t, nil)
		m3b8bWriterOn(t, r.dir, writeName, config.RouteUploadedKey)
		log := &m3b8bLog{}
		env, _, _ := testEnvBoth(r.dir, output.ModeJSON)
		err := m3b8bKernel(t, r, log, "--yes").Run(t.Context(), env, []string{writeName})
		var want *refusal
		if err == nil || !errors.As(err, &want) || err.Error() != fmt.Sprintf(msgGoogleUploadedKey, writeName) {
			t.Fatalf("kernel deploy --yes on the uploaded-key writer route = %v; want googleAPIRefused's words", err)
		}
		if got := log.Events(); len(got) != 0 || r.opened != 0 {
			t.Errorf("before refusing it reached %q and opened the provider %d times", got, r.opened)
		}
	})
	// Fix round 1 (review C1): on the summary path the yes to the cost is no
	// consent to replacing another farcast version's image. The writer's
	// plan refuses it, version_skew, with nothing pushed, built or applied;
	// --embedded replaces it.
	for _, embedded := range []bool{false, true} {
		t.Run(fmt.Sprintf("no reader route, another version's image, --embedded=%v", embedded), func(t *testing.T) {
			r := newKernelRig(t, m3b8t1fOtherVersion("technocore"))
			m3b8bNoReaderRoute(t, r.dir, writeName)
			log := &m3b8bLog{}
			env, _, errb := m3b8bAsk(t, r.dir, log, "y")
			c := m3b8bKernel(t, r, log)
			c.deployer.embedded = embedded
			err := c.Run(t.Context(), env, []string{writeName})
			if got := log.Events(); !slices.Equal(got, []string{"asked", m3b8bWriter}) {
				t.Errorf("kernel deploy reached %q; want the cost asked, then the writer", got)
			}
			if !embedded {
				if kindOf(err) != kindVersionSkew || !strings.Contains(err.Error(), "Pass --embedded to replace it.") {
					t.Fatalf("kernel deploy on the summary path over another version's image = %v (kind %s); want version_skew\n%s", err, kindOf(err), errb)
				}
				if len(r.fc.applied)+len(r.fb.embedded)+len(r.fb.built) != 0 {
					t.Errorf("before refusing it applied %d streams, pushed %d and built %d", len(r.fc.applied), len(r.fb.embedded), len(r.fb.built))
				}
				return
			}
			if err != nil {
				t.Fatalf("kernel deploy --embedded on the summary path: %v\n%s", err, errb)
			}
			after, err := r.dir.LoadInstanceMetadata(writeName)
			if err != nil {
				t.Fatal(err)
			}
			if img := after.SystemImages["technocore"]; len(r.fb.embedded) != 1 || img.Origin != config.OriginEmbedded || img.Farcast != testVersion || len(r.fc.applied) == 0 {
				t.Errorf("--embedded pushed %d, applied %d and recorded %+v; want the carried image deployed", len(r.fb.embedded), len(r.fc.applied), img)
			}
		})
	}
	// Fix round 1 (review F1, T-2): a source build's own question follows the
	// cost's on both paths, asked from the plan: on the summary path after
	// the writer opened and read it, and with a granted reader from the
	// reader's plan, before the writer. A no to it is refused, with nothing
	// built, pushed or applied. ADR 0024 M3b.9 fix round 3 (R3I-1): and with
	// no registry ensured, none when the cost's answer was read, none when
	// the build's was, and none after; on a record that names a registry and
	// on one that names none, whose reloaded record still names none. Fix
	// round 5 (W5-2): the reloaded record's kernel is as it was before the
	// run: recorded or not, and its image, deployed and applied.
	for _, summary := range []bool{true, false} {
		for _, registry := range []bool{true, false} {
			name := m3b8t1fPaths(summary) + ", a source build declined"
			if !registry {
				name += ", no registry recorded"
			}
			t.Run(name, func(t *testing.T) {
				r := newKernelRig(t, nil)
				if !registry {
					m3b8t1gNoRegistry(t, r.dir, writeName)
				}
				want := []string{"reader", "asked", "asked"}
				if summary {
					m3b8bNoReaderRoute(t, r.dir, writeName)
					want = []string{"asked", m3b8bWriter, "asked"}
				}
				before, lerr := r.dir.LoadInstanceMetadata(writeName)
				if lerr != nil {
					t.Fatal("the record did not load")
				}
				log := &m3b8bLog{}
				env, _, errb := m3b8bAsk(t, r.dir, log, "y", "n")
				// ensuredAt[n] is how many registries had been ensured when
				// the n-th answer was read: 1 the cost's, 2 the build's.
				ensuredAt := map[int]int{}
				env.In.(*m3b8bAnswers).onAnswer = func(n int) { ensuredAt[n] = len(r.fp.ensured) }
				c := m3b8bKernel(t, r, log)
				m3b8t1fFromSource(&c.deployer)
				err := c.Run(t.Context(), env, []string{writeName})
				if err == nil || err.Error() != m3b8t1fSourceDeclined("technocore") {
					t.Fatalf("kernel deploy whose build was declined = %q; want %q\n%s",
						m3b9dSaid(err), printable(m3b8t1fSourceDeclined("technocore")), printable(errb.String()))
				}
				if got := log.Events(); !slices.Equal(got, want) {
					t.Errorf("kernel deploy reached %q; want %q", got, want)
				}
				said := errb.String()
				if cost, build := strings.Index(said, "Deploy it? [y/N]"), strings.Index(said, "Build and push it now? [y/N]"); cost < 0 || build < cost {
					t.Errorf("the cost and then the build were not asked:\n%s", printable(said))
				}
				if ensuredAt[1] != 0 || ensuredAt[2] != 0 || len(r.fp.ensured) != 0 {
					t.Errorf("it had ensured %d registries when the cost question's answer was read, %d when the build question's was, and %d in all; want none",
						ensuredAt[1], ensuredAt[2], len(r.fp.ensured))
				}
				if len(r.fb.built)+len(r.fb.embedded)+len(r.fc.applied) != 0 {
					t.Errorf("it built %d, pushed %d and applied %d streams", len(r.fb.built), len(r.fb.embedded), len(r.fc.applied))
				}
				after, lerr := r.dir.LoadInstanceMetadata(writeName)
				if lerr != nil {
					t.Fatal("the record did not load")
				}
				if !registry && registryPrefix(after) != "" {
					t.Error("the record that named no registry names one after the declined build; want none still")
				}
				if was, is := before.Kernel, after.Kernel; (was == nil) != (is == nil) ||
					(is != nil && (is.Image != was.Image || is.Deployed != was.Deployed || is.Applied != was.Applied)) {
					t.Errorf("the record's kernel changed with the build declined (recorded, deployed, applied: %t %t %t before, %t %t %t after; its image changed: %t); want it as it was",
						was != nil, was != nil && was.Deployed, was != nil && was.Applied,
						is != nil, is != nil && is.Deployed, is != nil && is.Applied, (was == nil) != (is == nil) || (is != nil && is.Image != was.Image))
				}
			})
		}
	}
	// Fix round 1 (P11): a registry the ensure answers other than the plan's
	// is refused before anything is pushed, in the words of who was shown the
	// plan: plan_changed, to review it again, where the reader's plan was
	// shown; internal, the message alone, on the summary path, whose plan the
	// writer made after the yes and showed no one.
	for _, summary := range []bool{false, true} {
		t.Run(m3b8t1fPaths(summary)+", the registry moved", func(t *testing.T) {
			r := newKernelRig(t, nil)
			if summary {
				m3b8bNoReaderRoute(t, r.dir, writeName)
			}
			meta, err := r.dir.LoadInstanceMetadata(writeName)
			if err != nil {
				t.Fatal(err)
			}
			planned := registryPrefix(meta)
			r.fp.registry = m3b8t1fMoved
			log := &m3b8bLog{}
			env, _, errb := m3b8bAsk(t, r.dir, log, "y")
			err = m3b8bKernel(t, r, log).Run(t.Context(), env, []string{writeName})
			want, kind := fmt.Sprintf(msgRegistryMoved, writeName, m3b8t1fMoved.Prefix, planned), kindInternal
			if !summary {
				want, kind = want+"; "+msgAskAgain, kindPlanChanged
			}
			if err == nil || err.Error() != want || kindOf(classified(err)) != kind {
				t.Fatalf("kernel deploy over a moved registry = %v (kind %s);\nwant %q, %s\n%s", err, kindOf(classified(err)), want, kind, errb)
			}
			if len(r.fb.built)+len(r.fb.embedded)+len(r.fc.applied) != 0 {
				t.Errorf("it built %d, pushed %d and applied %d streams", len(r.fb.built), len(r.fb.embedded), len(r.fc.applied))
			}
		})
	}
	// Fix round 2 (TS-1), inverted by ADR 0024 M3b.9 (decision 4, ending
	// departure 7): on a record that names no registry an interactive run
	// ensures nothing before the question, on the granted path and the
	// summary path alike: its plan creates the registry after the yes, so
	// it ensures it once in all, the realize step's, and deploys.
	for _, summary := range []bool{false, true} {
		t.Run(m3b8t1fPaths(summary)+", no registry recorded", func(t *testing.T) {
			r := newKernelRig(t, nil)
			m3b8t1gNoRegistry(t, r.dir, writeName)
			want := []string{"reader", "asked", m3b8bWriter}
			if summary {
				m3b8bNoReaderRoute(t, r.dir, writeName)
				want = []string{"asked", m3b8bWriter}
			}
			log := &m3b8bLog{}
			env, _, errb := m3b8bAsk(t, r.dir, log, "y")
			ensured := -1
			env.In.(*m3b8bAnswers).onAnswer = func(int) { ensured = len(r.fp.ensured) }
			if err := m3b8bKernel(t, r, log).Run(t.Context(), env, []string{writeName}); err != nil {
				t.Fatalf("kernel deploy on a record with no registry: %s\n%s", printable(err.Error()), printable(errb.String()))
			}
			if got := log.Events(); !slices.Equal(got, want) {
				t.Errorf("kernel deploy on a record with no registry reached %q; want %q", got, want)
			}
			if ensured != 0 || len(r.fp.ensured) != 1 || len(r.fc.applied) == 0 {
				t.Errorf("it ensured %d registries at the question and %d in all, and applied %d streams; want none, 1 (the realize step's), and a deploy",
					ensured, len(r.fp.ensured), len(r.fc.applied))
			}
		})
	}
	// Fix round 2 (Q5): with no reader route a writer whose key this
	// machine does not hold is refused before the summary and the question,
	// by a stat of credentials.yaml (writerReadyHere), in the writer's own
	// missing-file words, without "; nothing was sent": nothing is said,
	// asked, read or opened, the provider included.
	t.Run("no reader route, no installer key here", func(t *testing.T) {
		r := newKernelRig(t, nil)
		m3b8bNoReaderRoute(t, r.dir, writeName)
		m3b8t1gNoInstallerKey(t, r.dir, writeName)
		reads := observeConfigReads(t)
		log := &m3b8bLog{}
		env, _, errb := m3b8bAsk(t, r.dir, log, "y")
		err := m3b8bKernel(t, r, log).Run(t.Context(), env, []string{writeName})
		if why := m3b8t1gKeyMissing(err, writeName); why != "" {
			t.Errorf("kernel deploy with no installer key here = %s", why)
		}
		m3b8t1gRefusedFirst(t, "kernel deploy", r.dir, writeName, log, errb.String(), reads())
		if r.opened+len(r.fp.ensured)+len(r.fc.applied) != 0 {
			t.Errorf("before refusing it opened the provider %d times, ensured %d registries and applied %d streams", r.opened, len(r.fp.ensured), len(r.fc.applied))
		}
	})
}
