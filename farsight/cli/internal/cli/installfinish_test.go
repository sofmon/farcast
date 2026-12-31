//go:build unix

package cli

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/planck"
)

// An instance whose create did not finish, gone on with (the install wizard's
// W6, docs/design/install-wizard-design.md §5.11): what makes one, on either
// route, and each way it is finished; that nothing is asked for before the
// consent, nor on a record another farcast moved on; that a "no" writes
// nothing; and that a run whose instance is released meanwhile stops and says
// so. What its plan binds and is blocked for is in installplan_test.go,
// beside the other plans'. Failures name fields and counts, never a drawn
// value, an email or the project's number.

// unfinished leaves r's verified install, on the certificate route, as an
// instance with no entry, recorded at status.
func (r *planRig) unfinished(t *testing.T, status string) {
	t.Helper()
	r.stop(t, "moved")
	if err := r.dir.ResumeAdoption("atlas"); err != nil {
		stepFailed(t, "dir.ResumeAdoption", err)
	}
	r.saveRecord(t, func(m *config.InstanceMetadata) { m.Status = status })
}

// unfinishedKey is unfinished on fallback 3, from an empty rig.
func (r *planRig) unfinishedKey(t *testing.T, status string) {
	t.Helper()
	r.e = pendingAtVerified(t, r.dir, "atlas", r.prov, config.RouteGoogleMadeKey, r.fed)
	meta, err := handOffMeta(r.e.p, nil, r.e.p.CreatedAt)
	if err != nil {
		stepFailed(t, "handOffMeta", err)
	}
	if err := r.dir.AdoptPending("atlas", meta); err != nil {
		stepFailed(t, "dir.AdoptPending", err)
	}
	r.saveRecord(t, func(m *config.InstanceMetadata) { m.Status = status })
}

// noWriterKeys removes the instance's writer keys.
func (r *planRig) noWriterKeys(t *testing.T) {
	t.Helper()
	if err := os.RemoveAll(filepath.Join(r.dir.InstancePath("atlas"), "identity", "writer")); err != nil {
		t.Fatal("the writer's keys could not be removed")
	}
}

// recordBytes is the instance's metadata.yaml.
func (r *planRig) recordBytes(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(r.dir.InstancePath("atlas"), "metadata.yaml"))
	if err != nil {
		t.Fatal("the record could not be read")
	}
	return b
}

// hookedProvider is a fakeProvider that runs what a test sets where a call
// begins, and at its open: where another farcast acts, or this one is killed.
type hookedProvider struct {
	*fakeProvider
	atOpen, atCreate, atEnsure, atStatus, atDelete func()
	// atCreated runs once CreateCluster has its answer.
	atCreated func()
}

func hook(f func()) {
	if f != nil {
		f()
	}
}

func (p *hookedProvider) CreateCluster(ctx context.Context, spec planck.ClusterSpec) (*planck.Cluster, error) {
	hook(p.atCreate)
	c, err := p.answering(p.fakeProvider.CreateCluster(ctx, spec))
	hook(p.atCreated)
	return c, err
}

func (p *hookedProvider) EnsureRegistry(ctx context.Context, spec planck.RegistrySpec) (*planck.Registry, error) {
	hook(p.atEnsure)
	return p.fakeProvider.EnsureRegistry(ctx, spec)
}

func (p *hookedProvider) ClusterStatus(ctx context.Context, ref planck.ClusterRef) (planck.ClusterStatus, error) {
	hook(p.atStatus)
	return p.fakeProvider.ClusterStatus(ctx, ref)
}

func (p *hookedProvider) DeleteCluster(ctx context.Context, ref planck.ClusterRef) error {
	hook(p.atDelete)
	return p.fakeProvider.DeleteCluster(ctx, ref)
}

// hooked is a planRig with no pending install whose provider runs hooks. It
// keeps no list of calls.
func hooked(t *testing.T) (*planRig, *hookedProvider) {
	t.Helper()
	r := emptyPlanRig(t)
	h := &hookedProvider{fakeProvider: r.fp}
	r.prov += "-hooked"
	planck.Register(r.prov, func(planck.Config) (planck.Provider, error) {
		hook(h.atOpen)
		return h, nil
	})
	r.disk(t)
	return r, h
}

// killed runs f, which ends the goroutine it runs in as a kill ends a
// process: with nothing after it.
func killed(t *testing.T, f func()) {
	t.Helper()
	done := make(chan bool)
	go func() {
		ended := false
		defer func() { done <- ended }()
		f()
		ended = true
	}()
	if <-done {
		t.Fatal("the run was not killed: it came to its end")
	}
}

// finishedOnce fails t unless atlas is installed once and for all: its
// cluster asked for under the record's name and node account, its registry
// ensured, its record running with its endpoint and registry, no entry left,
// and nothing said of a cluster farcast knows nothing of.
func (r *planRig) finishedOnce(t *testing.T, stdout, stderr string, code int) {
	t.Helper()
	if code != 0 {
		t.Fatalf("the run exited %d:\n%s", code, printable(stdout+stderr))
	}
	if r.fp.created == nil || r.fp.created.Name != "farcast-atlas" || r.fp.created.NodeServiceAccount != r.e.nodeEmail {
		t.Error("the instance's cluster was not asked for as the instance's own")
	}
	pendingGone(t, r.dir, "atlas")
	meta, err := r.dir.LoadInstanceMetadata("atlas")
	if err != nil {
		stepFailed(t, "dir.LoadInstanceMetadata", err)
	}
	if meta.Status != config.InstanceRunning || meta.Endpoint == "" || meta.Registry == nil {
		t.Error("the record is not a running instance's, with its endpoint and registry")
	}
	if strings.Contains(stderr, "cannot tell what else wrote to it") {
		t.Error("the run warns of its own cluster as of one farcast knows nothing of")
	}
	quotesNoneOf(t, "the run", stdout+stderr, append(m3b14cValues(r.e), "kubetest-"))
}

// A second run of install finishes what the first left: a create the
// provider refused, one its bound ended, one whose run was killed as it
// waited and once the cluster was there, and a "no"; on either route; with
// --confirm where there is a plan, with --yes and with a terminal's yes;
// whether the cluster has come up since or is made now. A cluster that is
// there is told of in one plain line.
func TestInstallFinishesWhatAnEarlierRunLeft(t *testing.T) {
	line := func(r *planRig) []string {
		return []string{"--coordinates", m3b14cLine(t, r.e.p, testProjectNumber)}
	}
	refused := status.Error(codes.ResourceExhausted, "no quota")
	firsts := []struct {
		name string
		// run is the first run.
		run    func(t *testing.T, r *planRig, h *hookedProvider)
		status string
		// planned is a first run that is a --confirm.
		planned bool
	}{
		{"failed", func(t *testing.T, r *planRig, _ *hookedProvider) {
			r.fp.createErr = refused
			stdout, stderr, code := r.run(t, append(line(r), "--yes")...)
			if kind, message := envelopeOf(t, stdout); code != 1 || !strings.Contains(message, "its cluster may be there all the same, and bill") ||
				!strings.Contains(message, "'farcast install --name atlas") || !strings.Contains(message, "'farcast release atlas'") {
				t.Errorf("a failed create exits %d, %s: %s", code, kind, printable(message))
			}
			quotesNoneOf(t, "a failed create", stdout+stderr, m3b14cValues(r.e))
		}, config.InstanceError, false},
		{"reached its bound", func(t *testing.T, r *planRig, _ *hookedProvider) {
			_, digest := r.plan(t)
			boundCreate(t, 50*time.Millisecond)
			r.fp.createWaits = func() {}
			if stdout, _, code := r.run(t, "--confirm", digest); code != 1 {
				t.Fatalf("--confirm exited %d: %s", code, printable(stdout))
			}
		}, config.InstanceProvisioning, true},
		{"was killed as it waited", func(t *testing.T, r *planRig, h *hookedProvider) {
			h.atCreate = runtime.Goexit
			killed(t, func() { r.run(t, append(line(r), "--yes")...) })
		}, config.InstanceProvisioning, false},
		{"was killed at its registry", func(t *testing.T, r *planRig, h *hookedProvider) {
			h.atEnsure = runtime.Goexit
			killed(t, func() { r.run(t, append(line(r), "--yes")...) })
		}, config.InstanceProvisioning, false},
		{"was killed at its health read", func(t *testing.T, r *planRig, h *hookedProvider) {
			h.atStatus = runtime.Goexit
			killed(t, func() { r.run(t, append(line(r), "--yes")...) })
		}, config.InstanceProvisioning, false},
	}
	for _, first := range firsts {
		for _, route := range []config.Route{config.RouteCertificate, config.RouteGoogleMadeKey} {
			for _, way := range []string{"--confirm", "--yes", "a terminal's yes"} {
				for _, there := range []bool{false, true} {
					if route == config.RouteGoogleMadeKey && (first.planned || way == "--confirm") {
						continue // it has no plan
					}
					t.Run(fmt.Sprintf("%s, %s, %s, there %t", first.name, route, way, there), func(t *testing.T) {
						r, h := hooked(t)
						r.e = pendingAtVerified(t, r.dir, "atlas", r.prov, route, r.fed)
						first.run(t, r, h)
						if got := m3b14fix2Status(t, r.dir); got != first.status {
							t.Fatalf("the first run left the record at %s; want %s", got, first.status)
						}
						pendingGone(t, r.dir, "atlas")
						h.atCreate, h.atEnsure, h.atStatus = nil, nil, nil
						r.fp.createErr, r.fp.createWaits, r.fp.created = nil, nil, nil
						if there {
							r.fp.finding = planck.ClusterFinding{State: planck.ClusterAdoptable}
							r.fp.cluster = &planck.Cluster{Ref: planck.ClusterRef{Name: "farcast-atlas", Location: "us-central1"}, Endpoint: "gke-x.example", SystemLogsOnly: true}
						}
						var atCreate string
						h.atCreate = func() { atCreate = m3b14fix2Status(t, r.dir) }

						var stdout, stderr string
						var code int
						switch way {
						case "--confirm":
							r.lookAway()
							b, digest := r.plan(t)
							if got := slices.Contains(noticesOf(b), fmt.Sprintf(msgPlanAdoptAsked, "farcast-atlas", "us-central1")); got != there {
								t.Errorf("the plan says that the cluster is there, most likely from an earlier run: %t; want %t", got, there)
							}
							stdout, stderr, code = r.run(t, "--confirm", digest)
						case "--yes":
							stdout, stderr, code = r.run(t, append(line(r), "--yes")...)
						default:
							setInteractive(t, true)
							stdout, stderr, code = routerInstall(t, r.dir, strings.NewReader("y\n"),
								append([]string{"install", "--name", "atlas"}, line(r)...)...)
							stdout = strings.ReplaceAll(stdout, r.dir.Path(), "")
						}
						r.finishedOnce(t, stdout, stderr, code)
						if atCreate != config.InstanceProvisioning {
							t.Errorf("the record said %s when the cluster was asked for; want provisioning", atCreate)
						}
						if n := strings.Count(stderr, unfinishedNotice(first.status)+"\n"); n != 1 {
							t.Errorf("the run says %d times that the create did not finish; want once", n)
						}
						if got := strings.Contains(stderr, fmt.Sprintf(msgAskedCluster, "farcast-atlas")); got != there {
							t.Errorf("the run says that the cluster was there already: %t; want %t", got, there)
						}
					})
				}
			}
		}
	}
}

// noRunLock is a system with no lock of a run, for the rest of the test.
func noRunLock(t *testing.T) {
	t.Helper()
	setFor(t, &lockRun, func(config.Dir, string) (func(), error) { return func() {}, nil })
}

// Two runs on one record, on a system with no lock: another farcast still
// waits for the create when a second one takes the instance on. The second
// finishes it, the first comes to its end after, and the record is one running
// instance's; and a first that fails then does not undo it.
func TestInstallFinishesBesideTheRunThatStillWaits(t *testing.T) {
	noRunLock(t)
	for _, fails := range []bool{false, true} {
		t.Run(fmt.Sprintf("the first fails %t", fails), func(t *testing.T) {
			r, h := hooked(t)
			r.e = pendingAtVerified(t, r.dir, "atlas", r.prov, config.RouteCertificate, r.fed)
			line := m3b14cLine(t, r.e.p, testProjectNumber)
			waiting, answer := make(chan bool), make(chan bool)
			h.atCreated = func() {
				h.atCreated = nil
				close(waiting)
				<-answer
			}
			if fails {
				r.fp.createErr = errors.New("refused")
			}
			done := make(chan int, 1)
			go func() {
				_, _, code := r.run(t, "--coordinates", line, "--yes")
				done <- code
			}()
			<-waiting
			r.fp.createErr = nil
			stdout, stderr, code := r.run(t, "--coordinates", line, "--yes")
			r.finishedOnce(t, stdout, stderr, code)
			close(answer)
			if code := <-done; code != map[bool]int{false: 0, true: 1}[fails] {
				t.Errorf("the first run exited %d", code)
			}
			if got := m3b14fix2Status(t, r.dir); got != config.InstanceRunning {
				t.Errorf("the record is at %s; want running", got)
			}
		})
	}
}

// The other order: the first run dies with the create refused, and says so in
// the record, while the second waits; the second's running stands.
func TestInstallFinishStandsOverAnEarlierRunsFailure(t *testing.T) {
	r, h := hooked(t)
	r.e = pendingAtVerified(t, r.dir, "atlas", r.prov, config.RouteCertificate, r.fed)
	r.unfinished(t, config.InstanceProvisioning)
	h.atCreate = func() { r.saveRecord(t, func(m *config.InstanceMetadata) { m.Status = config.InstanceError }) }
	stdout, stderr, code := r.run(t, "--coordinates", testProjectNumber, "--yes")
	r.finishedOnce(t, stdout, stderr, code)
}

// A "no" at the question leaves the record byte for byte as it was, at either
// status and on either route, with nothing of the writer opened and nothing
// made, and says that the cluster may be there, how to go on and how to
// release. The question comes after the notice. On fallback 3, whose question
// is of the cluster alone, nothing is sent before it.
func TestInstallFinishAnsweredNo(t *testing.T) {
	for _, status := range []string{config.InstanceProvisioning, config.InstanceError} {
		for _, route := range []config.Route{config.RouteCertificate, config.RouteGoogleMadeKey} {
			t.Run(status+" "+string(route), func(t *testing.T) {
				r := emptyPlanRig(t)
				declined := "Aborted.\n" + fmt.Sprintf(msgFinishDeclined, "atlas", fmt.Sprintf(createWayOnLine, "atlas"), "atlas") + "\n"
				asks := "Proceed with installation?"
				if route == config.RouteCertificate {
					r.e = pendingAtVerified(t, r.dir, "atlas", r.prov, route, r.fed)
					r.unfinished(t, status)
					asks = msgAskPrompt
					declined = fmt.Sprintf(strings.Join([]string{msgAskNoCreate, msgAskAgainLine, msgAskAloneLine, msgAskReleaseAll}, "\n"), "atlas", "atlas", "atlas", "atlas") + "\n"
				} else {
					r.unfinishedKey(t, status)
				}
				before, written := treeOf(t, r.dir.Path()), treeOfNames(t, r.dir)
				setInteractive(t, true)
				stdout, stderr, code := routerInstall(t, r.dir, strings.NewReader("n\n"), "install", "--name", "atlas", "--coordinates", testProjectNumber)
				if code != 0 || stdout != "" {
					t.Fatalf("a no exited %d with %d bytes on stdout: %s", code, len(stdout), printable(stderr))
				}
				if !strings.HasSuffix(stderr, declined) {
					t.Errorf("stderr does not end with the way on and release:\n%s", printable(stderr))
				}
				notice, question := strings.Index(stderr, unfinishedNotice(status)), strings.Index(stderr, asks)
				if notice < 0 || question < notice {
					t.Error("the question came before what is to be known of the instance")
				}
				sameTree(t, "a no", before, treeOf(t, r.dir.Path()))
				if !slices.Equal(treeOfNames(t, r.dir), written) {
					t.Error("a no wrote a file again")
				}
				r.writerIdle(t, "a no")
				if n := len(r.fed.Requests()); route == config.RouteGoogleMadeKey && (n != 0 || len(r.calls()) != 0) {
					t.Errorf("a no sent %d requests and asked the provider %d things", n, len(r.calls()))
				}
				if r.fp.created != nil || len(r.fp.ensured) != 0 {
					t.Error("a no made something")
				}
				quotesNoneOf(t, "a no", stderr, m3b14cValues(r.e))
			})
		}
	}
}

// What is wrong on this machine, or with the line, is told before the
// question: the line of another project, no answer to be had, a writer whose
// keys or key file are gone or whose anchor has ended, a record no cluster
// can be asked for from (one on fallback 3 with its route alone), and a flag
// the record has settled. Nothing is opened, sent or written.
func TestInstallFinishRefusesBeforeItAsks(t *testing.T) {
	cert := func(then func(t *testing.T, r *planRig)) func(t *testing.T, r *planRig) {
		return func(t *testing.T, r *planRig) {
			r.e = pendingAtVerified(t, r.dir, "atlas", r.prov, config.RouteCertificate, r.fed)
			r.unfinished(t, config.InstanceError)
			if then != nil {
				then(t, r)
			}
		}
	}
	line := []string{"--coordinates", testProjectNumber}
	for _, row := range []struct {
		name string
		make func(t *testing.T, r *planRig)
		args []string
		tty  bool
		code int
		kind string // "" for a usage error
		says string
	}{
		{"another project's number", cert(nil), []string{"--coordinates", "111111111111"}, true, 1, kindLineRefused, "atlas"},
		{"another project's number under --yes", cert(nil), []string{"--coordinates", "111111111111", "--yes"}, false, 1, kindLineRefused, "atlas"},
		{"no answer to be had", cert(nil), line, false, 2, "", msgProvisionNeedsYes},
		{"the writer's keys gone", cert(func(t *testing.T, r *planRig) { r.noWriterKeys(t) }), line, true, 1, kindCredentialMissing, "writer"},
		{"the writer's keys gone under --yes", cert(func(t *testing.T, r *planRig) { r.noWriterKeys(t) }), append(slices.Clone(line), "--yes"), false, 1, kindCredentialMissing, "writer"},
		{"an anchor that ended", func(t *testing.T, r *planRig) {
			p := vectorPending(config.PendingVerified)
			p.Provider, p.PlanKey = r.prov, testPlanKey(t)
			r.enrolled(t, p, testProjectNumber, time.Now().Add(-400*24*time.Hour))
			r.edit(t, func(p *config.Pending) { p.ProjectNumber = testProjectNumber })
			r.e.p.ProjectNumber = testProjectNumber
			r.unfinished(t, config.InstanceError)
		}, line, true, 1, kindCredentialExpired, "atlas"},
		{"the writer's key file gone", func(t *testing.T, r *planRig) {
			r.unfinishedKey(t, config.InstanceProvisioning)
			if err := os.Remove(filepath.Join(r.dir.InstancePath("atlas"), "credentials.yaml")); err != nil {
				t.Fatal("the key file could not be removed")
			}
		}, line, true, 1, kindCredentialMissing, "atlas"},
		{"a record that names no node account", func(t *testing.T, r *planRig) {
			r.unfinishedKey(t, config.InstanceError)
			r.saveRecord(t, func(m *config.InstanceMetadata) {
				m.Identity.ReaderAccount, m.Identity.WriterAccount, m.Identity.NodeAccount, m.Identity.ConditionTitle = "", "", "", ""
			})
		}, line, true, 1, kindCredentialMissing, "this run asked for no cluster: 'farcast release atlas' releases the instance"},
		{"a key for the certificate route", cert(nil), append(slices.Clone(line), "--google-made-key", "k.json"), true, 2, "",
			fmt.Sprintf(msgGoogleMadeKeyRecordRoute, "atlas")},
		{"a key it holds already", func(t *testing.T, r *planRig) { r.unfinishedKey(t, config.InstanceError) },
			append(slices.Clone(line), "--google-made-key", "k.json"), true, 2, "", fmt.Sprintf(msgGoogleMadeKeyHeldRecord, "atlas")},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := emptyPlanRig(t)
			row.make(t, r)
			setInteractive(t, row.tty)
			before := treeOf(t, r.dir.Path())
			env, out, errb := installEnvAt(r.dir, output.ModeHuman, readsNothing{t})
			cmd := withFlags(t, &installCommand{}, append([]string{"--name", "atlas"}, row.args...)...)
			err := cmd.Run(t.Context(), env, nil)
			if err == nil || exitCodeOf(err) != row.code || !strings.Contains(err.Error(), row.says) {
				t.Fatalf("install = %s, exit %d; want %d saying %q", m3b9dSaid(err), exitCodeOf(err), row.code, row.says)
			}
			if row.kind != "" && kindOf(classified(err)) != row.kind {
				t.Errorf("it is kind %s; want %s", kindOf(classified(err)), row.kind)
			}
			// The keys are looked at as the plan is made.
			if said := strings.TrimPrefix(errb.String(), msgAskPlanning+"\n"); out.Len()+len(said) != 0 {
				t.Errorf("it said %d bytes before it was refused:\n%s", out.Len()+len(said), printable(said))
			}
			r.writerIdle(t, "a refused run")
			if n := len(r.fed.Requests()); n != 0 {
				t.Errorf("%d requests were sent", n)
			}
			sameTree(t, "a refused run", before, treeOf(t, r.dir.Path()))
			quotesNoneOf(t, "a refused run", err.Error(), append(m3b14cValues(r.e), "111111111111"))
		})
	}
}

// readsNothing is a stdin that must not be read.
type readsNothing struct{ t *testing.T }

func (r readsNothing) Read([]byte) (int, error) {
	r.t.Error("the question was asked")
	return 0, io.EOF
}

// What another farcast does while the question waits is seen before the
// writer opens, and refused: as a plan that changed where install can still go
// on, and where it cannot in the words of what is there. The run has asked for
// nothing, and leaves what it found.
func TestInstallFinishLooksAgainAfterTheAnswer(t *testing.T) {
	at := func(status string) func(t *testing.T, r *planRig) {
		return func(t *testing.T, r *planRig) {
			r.saveRecord(t, func(m *config.InstanceMetadata) {
				m.Status = status
				if status == config.InstanceRunning || status == config.InstanceUnreachable {
					wholeProgress[0](m)
					m.Status = status
				}
			})
		}
	}
	for _, row := range []struct {
		name, status string
		then         func(t *testing.T, r *planRig)
		// kind and says are the refusal, "" for the plan's that changed.
		kind, says string
	}{
		{"being released", config.InstanceError, at(config.InstanceDeleting), kindNameTaken, fmt.Sprintf(msgInstallRecorded, "atlas", "atlas")},
		{"released", config.InstanceProvisioning, func(t *testing.T, r *planRig) { m3b14fix2Gone(t, r.dir) }, kindNotFound, fmt.Sprintf(msgNoPendingInstall, "atlas", "atlas")},
		{"finished", config.InstanceProvisioning, at(config.InstanceRunning), "", ""},
		{"not answering", config.InstanceProvisioning, at(config.InstanceUnreachable), "", ""},
		{"gone on with", config.InstanceError, at(config.InstanceProvisioning), "", ""},
		{"failed since", config.InstanceProvisioning, at(config.InstanceError), "", ""},
		{"edited", config.InstanceProvisioning, func(t *testing.T, r *planRig) {
			r.saveRecord(t, func(m *config.InstanceMetadata) { m.CostLimit.Amount = 60 })
		}, "", ""},
		{"unreadable", config.InstanceProvisioning, func(t *testing.T, r *planRig) {
			if err := os.WriteFile(filepath.Join(r.dir.InstancePath("atlas"), "metadata.yaml"), []byte("name: [\n"), 0o600); err != nil {
				t.Fatal("the record could not be written")
			}
		}, kindNameTaken, fmt.Sprintf(msgInstallRecorded, "atlas", "atlas")},
		{"an entry beside it", config.InstanceProvisioning, func(t *testing.T, r *planRig) { emptyPendingEntry(t, r.dir, "atlas") }, "", ""},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := newPlanRig(t)
			r.unfinished(t, row.status)
			setInteractive(t, true)
			answers := newM3b10cAnswers("y\n")
			var left map[string]string
			answers.at = func() {
				row.then(t, r)
				left = treeOf(t, r.dir.Path())
			}
			env, _, errb := installEnvAt(r.dir, output.ModeHuman, answers)
			err := withParts(t, &installCommand{name: "atlas", coordinates: testProjectNumber}).Run(t.Context(), env, nil)
			if left == nil {
				t.Fatal("the question was not asked")
			}
			kind, says := row.kind, row.says
			if kind == "" {
				kind, says = kindPlanChanged, fmt.Sprintf(msgAskChanged, "atlas", "atlas")
			}
			if asked := strings.Count(errb.String(), msgAskPrompt); err == nil || err.Error() != says || kindOf(classified(err)) != kind || asked != 1 {
				t.Errorf("install = %s, %s, after %d questions; want %s: %s", m3b9dSaid(err), kindOf(classified(err)), asked, kind, says)
			}
			r.writerIdle(t, "a run whose record moved")
			sameTree(t, "a run whose record moved", left, treeOf(t, r.dir.Path()))
		})
	}
}

// provisioning is saved before the cluster is asked for, and where it cannot
// be, nothing is: a directory that takes no write, a record another farcast
// moved on after the last look, and one that is gone, under --confirm and
// under --yes. So it is where the disk does not take the record's name, and
// where the record is one that another farcast released or moved on, which a
// save at the same status is merged onto.
func TestInstallFinishRecordsItsCreateFirst(t *testing.T) {
	m3b13bNotRoot(t)
	moved := func(yes bool) (string, string) {
		if yes {
			return kindInstallState, fmt.Sprintf(msgCreateMoved, "atlas")
		}
		return kindPlanChanged, fmt.Sprintf(msgPlanInstallChanged, "atlas")
	}
	readOnly := func(t *testing.T, r *planRig) {
		t.Helper()
		path := r.dir.InstancePath("atlas")
		if err := os.Chmod(path, 0o500); err != nil {
			t.Fatal("the directory could not be made read-only")
		}
		t.Cleanup(func() { _ = os.Chmod(path, 0o700) })
	}
	unsaid := func(why string) func(bool) (string, string) {
		return func(bool) (string, string) {
			return kindInternal, fmt.Sprintf(msgNotAsked, "atlas", why, fmt.Sprintf(createWayOnPlan, "atlas"), "atlas")
		}
	}
	released := func(bool) (string, string) { return kindInternal, fmt.Sprintf(msgReleaseUnfinished, "atlas", "atlas") }
	for _, row := range []struct {
		name string
		// then acts as the provider is opened, after the last look.
		then   func(t *testing.T, r *planRig)
		want   func(yes bool) (kind, message string)
		status string
		// from is the record's status before the run, "" for error.
		from string
	}{
		{"no write", readOnly, unsaid("permission denied"), config.InstanceError, ""},
		{"moved on", func(t *testing.T, r *planRig) {
			r.saveRecord(t, func(m *config.InstanceMetadata) { m.Status = config.InstanceRunning })
		}, moved, config.InstanceRunning, ""},
		{"being released", func(t *testing.T, r *planRig) {
			r.saveRecord(t, func(m *config.InstanceMetadata) { m.Status = config.InstanceDeleting })
		}, moved, config.InstanceDeleting, ""},
		{"gone", func(t *testing.T, r *planRig) { m3b14fix2Gone(t, r.dir) }, moved, "gone", ""},
		{"no write, at provisioning", readOnly, unsaid("permission denied"), config.InstanceProvisioning, config.InstanceProvisioning},
		{"no sync, at provisioning", func(t *testing.T, r *planRig) {
			t.Cleanup(config.ObserveSyncs(func(string) error { return syscall.EIO }))
		}, unsaid("the file system refused it"), config.InstanceProvisioning, config.InstanceProvisioning},
		// Such a save is merged onto the other's, so what it left is looked at.
		{"moved on, at provisioning", func(t *testing.T, r *planRig) {
			r.saveRecord(t, func(m *config.InstanceMetadata) { m.Status = config.InstanceRunning })
		}, moved, config.InstanceRunning, config.InstanceProvisioning},
		{"being released, at provisioning", func(t *testing.T, r *planRig) {
			r.saveRecord(t, func(m *config.InstanceMetadata) { m.Status = config.InstanceDeleting })
		}, released, config.InstanceDeleting, config.InstanceProvisioning},
	} {
		for _, yes := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, --yes %t", row.name, yes), func(t *testing.T) {
				r, h := hooked(t)
				r.e = pendingAtVerified(t, r.dir, "atlas", r.prov, config.RouteCertificate, r.fed)
				r.unfinished(t, cmp.Or(row.from, config.InstanceError))
				args := []string{"--coordinates", testProjectNumber, "--yes"}
				if !yes {
					_, digest := r.plan(t)
					args = []string{"--confirm", digest}
				}
				opens := 0
				h.atOpen = func() {
					// Under --confirm the plan opens it first, as the reader.
					if opens++; yes || opens == 2 {
						row.then(t, r)
					}
				}
				stdout, stderr, code := r.run(t, args...)
				kind, message := envelopeOf(t, stdout)
				if wantKind, want := row.want(yes); code != 1 || kind != wantKind || !strings.Contains(message, want) {
					t.Errorf("exit %d, %s: %s; want %s", code, kind, printable(message), wantKind)
				}
				if r.fp.created != nil || len(r.fp.ensured) != 0 || r.writerTokens() != 0 {
					t.Error("something was asked for as the writer")
				}
				if got := m3b14fix2Status(t, r.dir); got != row.status {
					t.Errorf("the record is at %s; want %s", got, row.status)
				}
				quotesNoneOf(t, "the refusal", stdout+stderr, append(m3b14cValues(r.e), r.dir.Path()))
			})
		}
	}
}

// An instance that is released while its cluster is made is not said to
// be usable and is not saved again, on a first install and on a create gone
// on with, whenever the release comes: as the cluster is made, as the
// registry is ensured, as the cluster is asked how it is; marked, or done and
// gone. The run ends in the release's refusal, with what may be left at
// Google. Any other refusal of the registry stays a warning.
func TestInstallStopsForARelease(t *testing.T) {
	marked := func(t *testing.T, r *planRig) { m3b14fix2Mark(t, r.dir, config.InstanceDeleting) }
	gone := func(t *testing.T, r *planRig) { m3b14fix2Gone(t, r.dir) }
	for _, resumed := range []bool{false, true} {
		for _, row := range []struct {
			name string
			when func(h *hookedProvider, f func())
			then func(t *testing.T, r *planRig)
			// ensured is how often the registry was ensured.
			ensured int
			kind    string
			says    string
			status  string
		}{
			{"marked as the cluster is made", func(h *hookedProvider, f func()) { h.atCreate = f }, marked, 0, kindInternal,
				fmt.Sprintf(msgReleaseUnfinished, "atlas", "atlas"), config.InstanceDeleting},
			{"gone as the cluster is made", func(h *hookedProvider, f func()) { h.atCreate = f }, gone, 0, kindNotFound,
				`no instance named "atlas" on this machine`, "gone"},
			{"marked as the registry is ensured", func(h *hookedProvider, f func()) { h.atEnsure = f }, marked, 1, kindInternal,
				fmt.Sprintf(msgReleaseUnfinished, "atlas", "atlas"), config.InstanceDeleting},
			{"gone as the registry is ensured", func(h *hookedProvider, f func()) { h.atEnsure = f }, gone, 1, kindNotFound,
				`no instance named "atlas" on this machine`, "gone"},
			{"marked as the cluster is asked how it is", func(h *hookedProvider, f func()) { h.atStatus = f }, marked, 1, kindInternal,
				fmt.Sprintf(msgReleaseUnfinished, "atlas", "atlas"), config.InstanceDeleting},
			{"gone as the cluster is asked how it is", func(h *hookedProvider, f func()) { h.atStatus = f }, gone, 1, kindNotFound,
				`no instance named "atlas" on this machine`, "gone"},
		} {
			t.Run(fmt.Sprintf("%s, resumed %t", row.name, resumed), func(t *testing.T) {
				r, h := hooked(t)
				r.e = pendingAtVerified(t, r.dir, "atlas", r.prov, config.RouteCertificate, r.fed)
				if resumed {
					r.unfinished(t, config.InstanceError)
				}
				var left []byte
				row.when(h, func() {
					row.then(t, r)
					if row.status != "gone" {
						left = r.recordBytes(t)
					}
				})
				stdout, stderr, code := r.run(t, "--coordinates", testProjectNumber, "--yes")
				kind, message := envelopeOf(t, stdout)
				if code != 1 || kind != row.kind || !strings.Contains(message, row.says) ||
					!strings.Contains(message, `cluster "farcast-atlas" came up while its instance was being released`) ||
					!strings.Contains(message, "look for the cluster in the provider's console") {
					t.Errorf("exit %d, %s: %s; want %s and the release's refusal", code, kind, printable(message), row.kind)
				}
				if strings.Contains(stderr, "usable") || strings.Contains(stderr, "image registry could not be created") {
					t.Errorf("the run calls the instance usable:\n%s", printable(stderr))
				}
				if len(r.fp.ensured) != row.ensured {
					t.Errorf("the registry was ensured %d times; want %d", len(r.fp.ensured), row.ensured)
				}
				if got := m3b14fix2Status(t, r.dir); got != row.status {
					t.Fatalf("the record is at %s; want %s", got, row.status)
				}
				// The ensure's own save records the registry it was given,
				// beside the release's mark; nothing else is written.
				if left != nil && row.name != "marked as the registry is ensured" && !bytes.Equal(left, r.recordBytes(t)) {
					t.Error("the record was saved after the release marked it")
				}
				quotesNoneOf(t, "the refusal", stdout+stderr, m3b14cValues(r.e))
			})
		}
		t.Run(fmt.Sprintf("a registry refused, resumed %t", resumed), func(t *testing.T) {
			r := newPlanRig(t)
			if resumed {
				r.unfinished(t, config.InstanceProvisioning)
			}
			r.fp.ensureErr = errors.New("no such API")
			stdout, stderr, code := r.run(t, "--coordinates", testProjectNumber, "--yes")
			if code != 0 || !strings.Contains(stderr, "Warning: the instance's image registry could not be created: ") {
				t.Errorf("exit %d without the warning: %s", code, printable(stdout+stderr))
			}
			if got := m3b14fix2Status(t, r.dir); got != config.InstanceRunning {
				t.Errorf("the record is at %s; want running", got)
			}
		})
	}
}

// TestInstallAskedForAClusterOfAReleasedInstance: where the create fails, is
// refused or reaches --confirm's bound while the instance is released, the
// run ends with the release's refusal and says to look for the cluster. It
// names no command that knows the instance no more, and saves nothing.
func TestInstallAskedForAClusterOfAReleasedInstance(t *testing.T) {
	const foreignThere = "another install's cluster is there"
	marked := func(t *testing.T, r *planRig) { m3b14fix2Mark(t, r.dir, config.InstanceDeleting) }
	gone := func(t *testing.T, r *planRig) { m3b14fix2Gone(t, r.dir) }
	for _, end := range []struct {
		name string
		run  func(t *testing.T, r *planRig) (stdout, stderr string, code int)
	}{
		{"the create fails", func(t *testing.T, r *planRig) (string, string, int) {
			r.fp.createErr = errors.New("quota exceeded")
			return r.run(t, "--coordinates", testProjectNumber, "--yes")
		}},
		{foreignThere, func(t *testing.T, r *planRig) (string, string, int) {
			r.fp.createErr = fmt.Errorf("its nodes run as another account: %w", planck.ErrClusterForeign)
			return r.run(t, "--coordinates", testProjectNumber, "--yes")
		}},
		{"the bound is reached", func(t *testing.T, r *planRig) (string, string, int) {
			_, digest := r.plan(t)
			boundCreate(t, time.Millisecond)
			r.fp.createWaits = func() {}
			return r.run(t, "--confirm", digest)
		}},
	} {
		for _, row := range []struct {
			name, kind, status string
			then               func(t *testing.T, r *planRig)
		}{
			{"marked", kindInternal, config.InstanceDeleting, marked},
			{"gone", kindNotFound, "gone", gone},
		} {
			t.Run(end.name+", "+row.name, func(t *testing.T) {
				r, h := hooked(t)
				r.e = pendingAtVerified(t, r.dir, "atlas", r.prov, config.RouteCertificate, r.fed)
				r.unfinished(t, config.InstanceProvisioning)
				var left []byte
				h.atCreate = func() {
					row.then(t, r)
					if row.status != "gone" {
						left = r.recordBytes(t)
					}
				}
				stdout, stderr, code := end.run(t, r)
				kind, message := envelopeOf(t, stdout)
				says := []string{`cluster "farcast-atlas" was asked for and had not come up when its instance was released`,
					"look for the cluster in the provider's console: one that is there bills until it is deleted"}
				if end.name == foreignThere { // none was asked for
					says = []string{`a cluster named "farcast-atlas", which this install did not make, was in the way, and its instance was released meanwhile`}
					if strings.Contains(message, "asked for") || strings.Contains(message, "bills") {
						t.Errorf("it speaks of the cluster as its own: %s", printable(message))
					}
				}
				if code != 1 || kind != row.kind || slices.ContainsFunc(says, func(s string) bool { return !strings.Contains(message, s) }) {
					t.Errorf("exit %d, %s: %s; want %s and the release's refusal", code, kind, printable(message), row.kind)
				}
				if strings.Contains(message, "--plan") || strings.Contains(message, "--coordinates") {
					t.Errorf("it names a way on that is gone: %s", printable(message))
				}
				if got := m3b14fix2Status(t, r.dir); got != row.status || left != nil && !bytes.Equal(left, r.recordBytes(t)) {
					t.Errorf("the record is at %s, or was saved after the release; want %s as the release left it", got, row.status)
				}
				quotesNoneOf(t, "the refusal", stdout+stderr, m3b14cValues(r.e))
			})
		}
	}
}

// TestInstallNamesNoReleaseBesideAnotherInstallsCluster: a create refused by a
// cluster whose nodes run as another account, or stopped while it waited for
// one, does not send its reader to release, which would delete it: on a first
// install, and on one gone on with on either route. So does a create refused by
// any cluster that was there before it, of an install that never asked for one.
func TestInstallNamesNoReleaseBesideAnotherInstallsCluster(t *testing.T) {
	keeps := func(t *testing.T, r *planRig, code int, stdout, stderr, status string) {
		t.Helper()
		kind, message := envelopeOf(t, stdout)
		if code != 1 || kind != kindClusterForeign || !strings.Contains(message, "This install did not make that cluster and has not touched it") ||
			!strings.Contains(message, "releasing it would delete that cluster") || strings.Contains(message, "'farcast release") {
			t.Errorf("exit %d, %s: %s; want cluster_foreign, and no way to release", code, kind, printable(message))
		}
		if got := m3b14fix2Status(t, r.dir); got != status {
			t.Errorf("the record is at %s; want %s", got, status)
		}
		quotesNoneOf(t, "the refusal", stdout+stderr, m3b14cValues(r.e))
	}
	t.Run("the bound of --confirm", func(t *testing.T) {
		r := newPlanRig(t)
		_, digest := r.plan(t)
		boundCreate(t, time.Millisecond)
		r.fp.createWaits, r.fp.createErr = func() {}, fmt.Errorf("its nodes run as another account: %w", planck.ErrClusterForeign)
		stdout, stderr, code := r.run(t, "--confirm", digest)
		keeps(t, r, code, stdout, stderr, config.InstanceProvisioning)
	})
	for name, setUp := range map[string]func(t *testing.T, r *planRig){
		"a first install": func(t *testing.T, r *planRig) {
			r.e = pendingAtVerified(t, r.dir, "atlas", r.prov, config.RouteCertificate, r.fed)
		},
		"gone on with": func(t *testing.T, r *planRig) {
			r.e = pendingAtVerified(t, r.dir, "atlas", r.prov, config.RouteCertificate, r.fed)
			r.unfinished(t, config.InstanceError)
		},
		"gone on with, a Google-made key": func(t *testing.T, r *planRig) { r.unfinishedKey(t, config.InstanceError) },
	} {
		t.Run(name, func(t *testing.T) {
			r := emptyPlanRig(t)
			setUp(t, r)
			r.fp.createErr = fmt.Errorf("its nodes run as another account: %w: %w", context.Canceled, planck.ErrClusterForeign)
			stdout, stderr, code := r.run(t, "--coordinates", testProjectNumber, "--yes")
			keeps(t, r, code, stdout, stderr, config.InstanceError)
		})
		t.Run(name+", beside one that names no account", func(t *testing.T) {
			r := emptyPlanRig(t)
			setUp(t, r)
			r.fp.createErr = fmt.Errorf("its nodes name no account: %w", planck.ErrClusterFound)
			stdout, stderr, code := r.run(t, "--coordinates", testProjectNumber, "--yes")
			if name == "a first install" {
				keeps(t, r, code, stdout, stderr, config.InstanceError)
				return
			}
			// An earlier run asked for one, and this may be it: it may bill, and
			// release is the way to end that.
			if kind, message := envelopeOf(t, stdout); code != 1 || kind != kindInternal || strings.Contains(message, "did not make") ||
				!strings.Contains(message, "its cluster may be there all the same, and bill") || !strings.Contains(message, "'farcast release atlas'") {
				t.Errorf("exit %d, %s: %s; want its cluster, that may bill, and release", code, kind, printable(message))
			}
		})
	}
}

// The digest of the plan of an install that stopped in its hand-off never
// confirms the plan of the same record once its entry is gone, whatever of
// the entry was left; nor does the plan of a create that is under way
// confirm that of one that failed, nor the other way round.
func TestInstallFinishTakesNoOtherPlansDigest(t *testing.T) {
	refused := func(t *testing.T, r *planRig, digest string) {
		t.Helper()
		before := treeOf(t, r.dir.Path())
		stdout, _, code := r.run(t, "--confirm", digest)
		if kind, message := envelopeOf(t, stdout); code != 1 || kind != kindPlanChanged {
			t.Errorf("exit %d, %s: %s; want plan_changed", code, kind, printable(message))
		}
		r.writerIdle(t, "--confirm of another plan")
		sameTree(t, "--confirm of another plan", before, treeOf(t, r.dir.Path()))
	}
	for _, at := range []string{"moved", "unrecorded"} {
		t.Run("a hand-off's, "+at, func(t *testing.T) {
			r := newPlanRig(t)
			r.stop(t, at)
			_, digest := r.plan(t)
			if err := r.dir.ResumeAdoption("atlas"); err != nil {
				stepFailed(t, "dir.ResumeAdoption", err)
			}
			refused(t, r, digest)
		})
	}
	for _, row := range [][2]string{{config.InstanceProvisioning, config.InstanceError}, {config.InstanceError, config.InstanceProvisioning}} {
		t.Run(row[0]+" to "+row[1], func(t *testing.T) {
			r := newPlanRig(t)
			r.unfinished(t, row[0])
			_, digest := r.plan(t)
			r.saveRecord(t, func(m *config.InstanceMetadata) { m.Status = row[1] })
			refused(t, r, digest)
		})
	}
}

// Every status and shape a record can have, at a terminal, under every flag
// that takes a name. One whose create did not finish goes on with
// --coordinates, --plan and --confirm, and is refused in words that name the
// way on and release under every other flag: name_taken for a run that would
// begin an install, and install_state for a step the instance is past. One
// whose cluster is up and that lacks another part goes on with --plan and
// --confirm, and is refused name_taken elsewhere, in words that name the way
// on where install can finish it. Either is asked about with no flag at all
// (installask_test.go) on the certificate route, and with a value it keeps is
// told so. Every other is refused name_taken as an instance, one beside a
// device add too. Nothing is sent or written, and --check calls each
// recorded.
func TestInstallOnEveryRecord(t *testing.T) {
	unfinishedAt := func(status string) func(t *testing.T, r *planRig) {
		return func(t *testing.T, r *planRig) {
			r.e = pendingAtVerified(t, r.dir, "atlas", r.prov, config.RouteCertificate, r.fed)
			r.unfinished(t, status)
		}
	}
	// upTo is an instance at status with n of wholeProgress' steps recorded.
	upTo := func(status string, n int) func(t *testing.T, r *planRig) {
		return func(t *testing.T, r *planRig) {
			unfinishedAt(config.InstanceProvisioning)(t, r)
			r.saveRecord(t, func(m *config.InstanceMetadata) {
				for _, step := range wholeProgress[:n] {
					step(m)
				}
				m.Status = status
			})
		}
	}
	spoil := func(content string) func(t *testing.T, r *planRig) {
		return func(t *testing.T, r *planRig) {
			unfinishedAt(config.InstanceProvisioning)(t, r)
			if err := os.WriteFile(filepath.Join(r.dir.InstancePath("atlas"), "metadata.yaml"), []byte(content), 0o600); err != nil {
				t.Fatal("the record could not be written")
			}
		}
	}
	withAdd := func(t *testing.T, r *planRig) {
		unfinishedAt(config.InstanceProvisioning)(t, r)
		p := vectorPending(config.PendingSetupShown)
		p.Kind = config.PendingDeviceAdd
		saved, aside := r.dir.InstancePath("atlas"), filepath.Join(t.TempDir(), "atlas")
		for _, move := range []func() error{
			func() error { return os.Rename(saved, aside) },
			func() error { return r.dir.CreatePending("atlas", p) },
			func() error { return os.Rename(aside, saved) },
		} {
			if err := move(); err != nil {
				t.Fatal("a device add could not be put beside the record")
			}
		}
	}
	type refusal struct {
		name string
		args []string
		// goesOn is a run an unfinished create goes on with.
		goesOn bool
		// past is a step such an instance is past.
		past bool
		// kept is the value flag that an instance install asks about refuses.
		kept string
	}
	runs := []refusal{
		{"no flag", nil, false, false, ""},
		{"--yes", []string{"--yes"}, false, false, ""},
		{"values", []string{"--project", m3b14cProject, "--cost-limit", "50"}, false, false, "project"},
		{"--new-project", []string{"--new-project", "--cost-limit", "50"}, false, true, "new-project"},
		{"--setup-only", []string{"--setup-only"}, false, true, ""},
		{"--google-made-key", []string{"--google-made-key", "k.json"}, false, true, ""},
		{"--verify-only", []string{"--verify-only"}, false, true, ""},
		{"--verify-only with the line", []string{"--verify-only", "--coordinates", testProjectNumber}, false, true, ""},
		{"--coordinates", []string{"--coordinates", testProjectNumber, "--yes"}, true, false, ""},
		{"--plan", []string{"--plan"}, true, false, ""},
		{"--confirm", []string{"--confirm", sampleDigest}, true, false, ""},
	}
	for _, row := range []struct {
		name string
		make func(t *testing.T, r *planRig)
		// unfinished is a create that --coordinates, --plan and --confirm go
		// on with, which other tests hold.
		unfinished bool
		// rest is an instance that --plan and --confirm finish, and planned is
		// what --plan then prints: a plan, or one blocked with that kind.
		rest    bool
		planned string
	}{
		{"provisioning", unfinishedAt(config.InstanceProvisioning), true, false, ""},
		{"error", unfinishedAt(config.InstanceError), true, false, ""},
		{"error on fallback 3", func(t *testing.T, r *planRig) { r.unfinishedKey(t, config.InstanceError) }, true, false, ""},
		{"running", upTo(config.InstanceRunning, 1), false, true, ""},
		{"unreachable", upTo(config.InstanceUnreachable, 1), false, true, ""},
		{"running on fallback 3", func(t *testing.T, r *planRig) { r.unfinishedKey(t, config.InstanceRunning) }, false, true, kindInstallState},
		{"running and whole", upTo(config.InstanceRunning, len(wholeProgress)), false, false, ""},
		{"unreachable and whole", upTo(config.InstanceUnreachable, len(wholeProgress)), false, false, ""},
		{"deleting", upTo(config.InstanceDeleting, 1), false, false, ""},
		{"no status", unfinishedAt(""), false, false, ""},
		{"a bare directory", func(t *testing.T, r *planRig) {
			r.e = m3b14cEntry{p: &config.Pending{}}
			if err := r.dir.CreateInstance("atlas"); err != nil {
				stepFailed(t, "dir.CreateInstance", err)
			}
		}, false, false, ""},
		{"a record that does not parse", spoil("name: [\n"), false, false, ""},
		{"a record with no identity", spoil("name: atlas\nstatus: provisioning\n"), false, false, ""},
		{"a device add beside it", withAdd, false, false, ""},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := emptyPlanRig(t)
			row.make(t, r)
			setInteractive(t, true)
			before := treeOf(t, r.dir.Path())
			for _, run := range runs {
				if row.unfinished && run.goesOn {
					continue
				}
				// install asks about it, and planned "" says that it can.
				asks := (row.unfinished || row.rest && row.planned == "") && r.e.p.Route == config.RouteCertificate
				if asks && run.name == "no flag" {
					continue
				}
				env, out, _ := installEnvAt(r.dir, output.ModeHuman, readsNothing{t})
				err := withFlags(t, installOf(t), append([]string{"--name", "atlas"}, run.args...)...).Run(t.Context(), env, nil)
				if row.rest && run.name == "--plan" {
					if err != nil || strings.HasPrefix(out.String(), "blocked ("+row.planned+")") != (row.planned != "") {
						t.Errorf("--plan: %s\n%s", m3b9dSaid(err), printable(out.String()))
					}
					continue
				}
				if row.rest && run.name == "--confirm" {
					if err == nil || kindOf(classified(err)) != kindPlanChanged || out.Len() != 0 {
						t.Errorf("--confirm of another plan: %s (%s)", m3b9dSaid(err), kindOf(classified(err)))
					}
					continue
				}
				want, kind := fmt.Sprintf(msgInstallRecorded, "atlas", "atlas"), kindNameTaken
				if strings.HasSuffix(row.name, "and whole") {
					want = fmt.Sprintf(msgInstallWhole, "atlas", "atlas", "atlas")
				}
				if row.rest && row.planned == "" {
					want = fmt.Sprintf(msgInstallPartsMissing, "atlas", fmt.Sprintf(createWayOnPlan, "atlas"), "atlas")
				}
				if row.unfinished {
					wayOn := fmt.Sprintf(createWayOnPlan, "atlas")
					if r.e.p.Route == config.RouteGoogleMadeKey {
						wayOn = fmt.Sprintf(createWayOnLine, "atlas")
					}
					want = fmt.Sprintf(msgInstallUnfinished, "atlas", wayOn, "atlas")
					if run.past {
						kind = kindInstallState
					}
				}
				code := 1
				if asks && run.kept != "" {
					want, kind, code = fmt.Sprintf(msgInstallKeepsValues, run.kept, "atlas", "atlas"), kindOf(classified(usagef("x"))), 2
				}
				if err == nil || err.Error() != want || kindOf(classified(err)) != kind || exitCodeOf(err) != code {
					t.Errorf("%s: install = %s (%s); want %s: %s", run.name, m3b9dSaid(err), kindOf(classified(err)), kind, want)
				}
				if out.Len() != 0 || len(r.fed.Requests()) != 0 || r.fp.created != nil {
					t.Errorf("%s: a refused run printed, sent or made something", run.name)
				}
			}
			v := checkOf(t, r.dir, installCommand{name: "atlas"}).Check.Name
			if v == nil || v.Verdict != verdictOK || v.State != stateRecorded || v.Pending != nil {
				t.Errorf("the check says %+v; want ok, recorded", v)
			}
			stdout, _, code := routerInstall(t, r.dir, nil, "install", "--check", "--name", "atlas")
			if said := strings.Contains(stdout, "whose create did not finish"); code != 0 || said != row.unfinished {
				t.Errorf("--check exited %d and says that the create did not finish: %t", code, said)
			}
			sameTree(t, "the refused runs and the checks", before, treeOf(t, r.dir.Path()))
		})
	}
}
