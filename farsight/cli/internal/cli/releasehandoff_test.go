package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/planck"
)

// The release of an install that stopped while it handed off to its record. It
// never asked for a cluster, so nothing in the cloud is its own, and what these
// tests hold is that nothing there is asked, and least of all deleted: beside a
// cluster of the instance's name that is another's, by every consent, from
// every place the hand-off can have stopped, and after every failure.

// handOffPlaces are the places, in planRig.stop's words.
var handOffPlaces = []string{"recorded", "moved", "unrecorded"}

// releaseConsents are the three ways a release is agreed to.
var releaseConsents = []string{"--yes", "a retyped name", "--confirm"}

// stoppedHandOff is a machine whose install, on route, stopped at place,
// beside a cluster of its name.
func stoppedHandOff(t *testing.T, route config.Route, place string) *planRig {
	t.Helper()
	r := emptyPlanRig(t)
	r.e = pendingAtVerified(t, r.dir, "atlas", r.prov, route, r.fed)
	if route == config.RouteCertificate {
		r.stop(t, place)
	} else {
		meta, err := handOffMeta(r.e.p, nil, r.e.p.CreatedAt)
		if err != nil {
			stepFailed(t, "handOffMeta", err)
		}
		if err := r.dir.CreateInstance("atlas"); err != nil {
			stepFailed(t, "dir.CreateInstance", err)
		}
		if err := r.dir.SaveInstanceMetadata("atlas", meta); err != nil {
			stepFailed(t, "dir.SaveInstanceMetadata", err)
		}
		entry := filepath.Join(r.dir.PendingDir(), "atlas")
		if place != "recorded" && os.Rename(filepath.Join(entry, "credentials.yaml"), filepath.Join(r.dir.InstancePath("atlas"), "credentials.yaml")) != nil {
			t.Fatal("credentials.yaml could not be moved")
		}
		if place == "unrecorded" && os.Remove(filepath.Join(entry, "pending.yaml")) != nil {
			t.Fatal("pending.yaml could not be removed")
		}
	}
	r.fp.finding = planck.ClusterFinding{State: planck.ClusterAdoptable}
	r.lookAway()
	return r
}

// cloudIdle fails t if anything was asked of the cloud, or opened to ask it.
func (r *planRig) cloudIdle(t *testing.T, what string) {
	t.Helper()
	r.writerIdle(t, what)
	for _, c := range r.log.Calls()[r.before.calls:] {
		if c.Op == "OpenForRead" {
			t.Errorf("%s opened the reader's keys", what)
		}
	}
	if n := len(r.fed.Requests()) - r.before.requests; n != 0 {
		t.Errorf("%s sent %d requests to the token services", what, n)
	}
	if n := len(r.calls()); n != 0 || r.fp.deleteCalls != 0 || len(r.fp.regDeleted) != 0 || r.fp.clusterReads != nil {
		t.Errorf("%s asked the provider %d things, for %d deletes of a cluster and %d of a registry", what, n, r.fp.deleteCalls, len(r.fp.regDeleted))
	}
}

// release is one farcast process, 'farcast release atlas' with flags, agreed
// to by consent. A plan is made first for --confirm, and it changes nothing.
func (r *planRig) release(t *testing.T, consent string, flags ...string) (stdout, stderr string, code int) {
	t.Helper()
	forgetRoleCredentials()
	args := append([]string{"release", "atlas"}, flags...)
	switch consent {
	case "a retyped name":
		setInteractive(t, true)
		defer setInteractive(t, false)
		return routerInstall(t, r.dir, strings.NewReader("atlas\n"), args...)
	case "--confirm":
		_, digest := r.releasePlan(t)
		return routerInstall(t, r.dir, nil, append(args, consent, digest)...)
	}
	return routerInstall(t, r.dir, nil, append(args, consent)...)
}

// releasePlan is the release's --plan: its bound and its digest. It fails t
// unless the plan went to stdout alone, wrote no file, asked the cloud nothing
// and named none of the install's values.
func (r *planRig) releasePlan(t *testing.T) (plan.Bound, string) {
	t.Helper()
	before, written := treeOf(t, r.dir.Path()), treeOfNames(t, r.dir)
	stdout, stderr, code := routerInstall(t, r.dir, nil, "-o", "json", "release", "atlas", "--plan")
	if code != 0 || stderr != "" {
		t.Fatalf("release --plan exited %d, %d bytes on stderr:\n%s", code, len(stderr), printable(stdout))
	}
	sameTree(t, "release --plan", before, treeOf(t, r.dir.Path()))
	if !slices.Equal(treeOfNames(t, r.dir), written) {
		t.Error("release --plan wrote to the store")
	}
	quotesNoneOf(t, "the plan", stdout, append(m3b14cValues(r.e), "gserviceaccount", "PROJECT="))
	doc := printedDocument(t, []byte(stdout))
	return decodedBound(t, doc), doc.Digest
}

// released fails t unless stdout is the JSON result of a release that deleted
// nothing in the cloud and says so, with the setup's teardown block, and the
// machine holds nothing of the instance any more.
func (r *planRig) released(t *testing.T, stdout string) {
	t.Helper()
	var got struct {
		Kind       string
		Cluster    string
		NeverAsked bool            `json:"cluster_never_asked"`
		Registry   *string         `json:"registry"`
		Bucket     *string         `json:"bucket"`
		CloudLogs  json.RawMessage `json:"cloud_logs"`
		Teardown   struct{ Block, SHA256 string }
		Status     string
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("no result:\n%s", printable(stdout))
	}
	if got.Kind != releaseResultKind || got.Status != "released" || got.Cluster != "farcast-atlas" || !got.NeverAsked || got.Registry != nil || got.Bucket != nil {
		t.Errorf("the result is a %s, %s, of cluster %s, never asked for: %t; it names a registry: %t, a bucket: %t",
			got.Kind, got.Status, got.Cluster, got.NeverAsked, got.Registry != nil, got.Bucket != nil)
	}
	if string(got.CloudLogs) != `{"workload_logs":false}` {
		t.Errorf("the result says of a cluster that never was: %s", got.CloudLogs)
	}
	if !strings.Contains(got.Teardown.Block, r.e.p.Draw.NodeAccount) || !strings.Contains(got.Teardown.Block, r.e.p.Draw.Pool) {
		t.Error("the result has no block for what the setup made")
	}
	r.handOffGone(t)
}

// handOffGone fails t if this machine still holds anything of atlas.
func (r *planRig) handOffGone(t *testing.T) {
	t.Helper()
	if exists, _ := r.dir.InstanceExists("atlas"); exists {
		t.Error("the instance is still recorded")
	}
	pendingGone(t, r.dir, "atlas")
}

// marks are the record's status and its two marks.
func (r *planRig) marks(t *testing.T) string {
	t.Helper()
	m, err := r.dir.LoadInstanceMetadata("atlas")
	if err != nil {
		stepFailed(t, "dir.LoadInstanceMetadata", err)
	}
	return fmt.Sprintf("%s, cloud deleted %t, never asked %t", m.Status, m.CloudDeleted, m.ClusterNeverAsked)
}

const (
	marksNone      = "provisioning, cloud deleted false, never asked false"
	marksReleasing = "deleting, cloud deleted false, never asked false"
	marksDone      = "deleting, cloud deleted true, never asked true"
)

// A release gives up an install whose hand-off stopped, on this machine alone:
// by each consent, on either route, in every place the hand-off can have
// stopped. Nothing of the cloud is asked and no writer is opened, and the
// result, in both forms, says that no cluster was asked for and none deleted.
func TestReleaseOfAStoppedHandOffDeletesNothingInTheCloud(t *testing.T) {
	for _, route := range []config.Route{config.RouteCertificate, config.RouteGoogleMadeKey} {
		for _, place := range handOffPlaces {
			for _, consent := range releaseConsents {
				t.Run(fmt.Sprintf("%s, %s, %s", route, place, consent), func(t *testing.T) {
					r := stoppedHandOff(t, route, place)
					stdout, stderr, code := r.release(t, consent, "-o", "json")
					if code != 0 {
						t.Fatalf("release exited %d:\n%s", code, printable(stdout+stderr))
					}
					r.cloudIdle(t, "the release")
					r.released(t, stdout)
					says := fmt.Sprintf(msgReleaseHandOffSummary, "atlas", "farcast-atlas", msgReleaseFinishPrints)
					if consent == "a retyped name" && (!strings.Contains(stderr, says) || strings.Contains(stderr, "About to PERMANENTLY destroy")) {
						t.Errorf("the question does not say what is done:\n%s", printable(stderr))
					}
					if strings.Contains(stderr, "cloud resources are deleted") || strings.Contains(stderr, "Destroying") {
						t.Errorf("a cloud part is spoken of:\n%s", printable(stderr))
					}
				})
			}
		}
	}
	t.Run("in words", func(t *testing.T) {
		r := stoppedHandOff(t, config.RouteCertificate, "moved")
		stdout, _, code := r.release(t, "--yes")
		if code != 0 || !strings.Contains(stdout, "  cluster:     none: its install stopped before it asked for one, and nothing was deleted in the cloud\n") ||
			strings.Contains(stdout, "(deleted)") || strings.Contains(stdout, "every Pod's spec") {
			t.Errorf("exit %d:\n%s", code, printable(strings.SplitN(stdout, "sh -s", 2)[0]))
		}
	})
	t.Run("a no", func(t *testing.T) {
		for _, place := range handOffPlaces {
			r := stoppedHandOff(t, config.RouteCertificate, place)
			before := treeOf(t, r.dir.Path())
			setInteractive(t, true)
			if _, stderr, code := routerInstall(t, r.dir, strings.NewReader("no\n"), "release", "atlas"); code != 0 || !strings.Contains(stderr, "Aborted.") {
				t.Errorf("release answered with another name exited %d:\n%s", code, printable(stderr))
			}
			setInteractive(t, false)
			sameTree(t, "a release that was not agreed to", before, treeOf(t, r.dir.Path()))
			r.cloudIdle(t, "a release that was not agreed to")
		}
	})
}

// The plan of such a release names what is erased, the block and what stays,
// and no delete in the cloud. It is one plan wherever the hand-off stopped,
// since nothing in it changes with that, and a writer whose keys are gone
// does not block it, as none is opened.
func TestReleasePlansAStoppedHandOff(t *testing.T) {
	for _, route := range []config.Route{config.RouteCertificate, config.RouteGoogleMadeKey} {
		keys := []string{plan.EraseReaderKeys, plan.EraseWriterKeys}
		if route == config.RouteGoogleMadeKey {
			keys = []string{plan.EraseGoogleMadeKey}
		}
		for _, place := range handOffPlaces {
			t.Run(fmt.Sprintf("%s, %s", route, place), func(t *testing.T) {
				r := stoppedHandOff(t, route, place)
				b, _ := r.releasePlan(t)
				r.cloudIdle(t, "the plan")
				meta, err := r.dir.LoadInstanceMetadata("atlas")
				if err != nil {
					stepFailed(t, "dir.LoadInstanceMetadata", err)
				}
				teardown, err := releaseTeardownOf("atlas", meta)
				if err != nil {
					stepFailed(t, "releaseTeardownOf", err)
				}
				want := []plan.Fact{
					plan.EraseFact{Type: plan.TypeErase, Items: append(slices.Clone(keys), plan.EraseInstanceRecord)},
					plan.TeardownFact{Type: plan.TypeTeardown, SHA256: teardown.SHA256, ProjectOrigin: projectGiven},
					noticeFact(fmt.Sprintf(msgReleasePlanHandOff, "farcast-atlas")),
					noticeFact(teardown.gateLine("atlas", true)),
					noticeFact(msgReleasePlanProjectGiven),
					noticeFact(msgReleasePlanLogsUnknown),
				}
				if got := string(mustJSON(t, b.Facts)); got != string(mustJSON(t, want)) || len(b.Blocked) != 0 {
					t.Errorf("the plan has %d blocks and is\n %s\nwant\n %s", len(b.Blocked), got, mustJSON(t, want))
				}
			})
		}
	}
	t.Run("the writer's keys gone", func(t *testing.T) {
		r := stoppedHandOff(t, config.RouteCertificate, "moved")
		r.noWriterKeys(t)
		b, digest := r.releasePlan(t)
		if len(b.Blocked) != 0 || reflect.DeepEqual(b.Facts[0], plan.Fact(nil)) || strings.Contains(string(mustJSON(t, b.Facts)), plan.EraseWriterKeys) {
			t.Errorf("the plan is blocked, or names keys that are not there: %s", mustJSON(t, b))
		}
		stdout, stderr, code := routerInstall(t, r.dir, nil, "-o", "json", "release", "atlas", "--confirm", digest)
		if code != 0 {
			t.Fatalf("release exited %d:\n%s", code, printable(stdout+stderr))
		}
		r.released(t, stdout)
	})
}

// Under --events such a release says that it finishes the hand-off, and then
// what it erases, and speaks of no delete in the cloud.
func TestReleaseEventsOfAStoppedHandOff(t *testing.T) {
	r := stoppedHandOff(t, config.RouteCertificate, "recorded")
	_, digest := r.releasePlan(t)
	stdout, stderr, code := routerInstall(t, r.dir, nil, "-o", "json", "--events", "release", "atlas", "--confirm", digest)
	if code != 0 {
		t.Fatalf("release exited %d:\n%s", code, printable(stdout+stderr))
	}
	want := []string{"plan.check begin", "plan.check end", "hand_off begin", "hand_off end", "local.erase begin", "local.erase end"}
	if got := told(onlyEventWords(t, "release", stderr)); !slices.Equal(got, want) {
		t.Errorf("said\n%q\nwant\n%q", got, want)
	}
	r.released(t, stdout)
}

// handOffFailure is a failure of this machine in the middle of such a release.
type handOffFailure struct {
	name, place string
	// breaks makes the release fail, from the start or at a moment of it.
	breaks func(t *testing.T, r *planRig)
	// marks is the record's after it, and pending is whether the entry is
	// still there.
	marks   string
	pending bool
	// says is a part of what the release says.
	says string
}

func handOffFailures() []handOffFailure {
	locked := func(path func(r *planRig) string) func(t *testing.T, r *planRig) {
		return func(t *testing.T, r *planRig) {
			t.Helper()
			m3b13bChmod(t, path(r), 0o500)
		}
	}
	instance := func(r *planRig) string { return r.dir.InstancePath("atlas") }
	entry := func(r *planRig) string { return filepath.Join(r.dir.PendingDir(), "atlas") }
	// marked runs f once the record says deleting.
	marked := func(f func(t *testing.T, r *planRig)) func(t *testing.T, r *planRig) {
		return func(t *testing.T, r *planRig) {
			t.Helper()
			setFor(t, &handOffMarked, func() { f(t, r) })
		}
	}
	return []handOffFailure{
		{"the record cannot be marked", "recorded", locked(instance), marksNone, true, "Its install never asked for a cluster, and nothing was deleted in the cloud"},
		{"the record cannot be marked twice", "recorded", marked(locked(instance)), marksReleasing, true, "Its install never asked for a cluster, and nothing was deleted in the cloud"},
		{"the keys cannot be moved", "recorded", marked(locked(entry)), marksDone, true, "Its install never asked for a cluster, and nothing was deleted in the cloud"},
		{"the entry cannot be removed", "moved", marked(locked(func(r *planRig) string { return r.dir.PendingDir() })), marksDone, true,
			"Its install never asked for a cluster, and nothing was deleted in the cloud"},
		{"the keys cannot be erased", "recorded", func(t *testing.T, _ *planRig) {
			t.Helper()
			open := identityOpener
			setFor(t, &identityOpener, func(dir string, role kube.Identity, purpose rolePurpose) (identityStore, error) {
				if purpose == purposeErase {
					return nil, errors.New("test: refused")
				}
				return open(dir, role, purpose)
			})
		}, marksDone, false, `release of "atlas" had nothing to delete in the cloud, and this machine's keys for it were not erased`},
	}
}

// However this machine fails such a release, by whichever consent, the record
// is never left as one whose release would delete a cluster by its name: it
// still has its entry beside it, or it says that nothing is left to delete.
// The run after it asks the cloud nothing either, by whichever consent, and
// ends the release.
func TestReleaseOfAStoppedHandOffGoesOnAfterAFailure(t *testing.T) {
	m3b13bNotRoot(t)
	for _, f := range handOffFailures() {
		for i, again := range releaseConsents {
			first := releaseConsents[(i+1)%len(releaseConsents)]
			t.Run(fmt.Sprintf("%s, %s, then %s", f.name, first, again), func(t *testing.T) {
				r := stoppedHandOff(t, config.RouteCertificate, f.place)
				t.Run("fails", func(t *testing.T) {
					f.breaks(t, r)
					stdout, stderr, code := r.release(t, first, "-o", "json")
					if code != 1 {
						t.Fatalf("release exited %d:\n%s", code, printable(stdout+stderr))
					}
					if _, message := envelopeOf(t, stdout); !strings.Contains(message, f.says) || strings.Contains(message, "deleted its cloud resources") ||
						strings.Contains(message, r.dir.Path()) {
						t.Errorf("it says %s\nwant %q", printable(message), f.says)
					}
				})
				if here, _ := r.dir.PendingExists("atlas"); r.marks(t) != f.marks || here != f.pending {
					t.Fatalf("the record says %s, its entry is there: %t; want %s, %t", r.marks(t), here, f.marks, f.pending)
				}
				r.cloudIdle(t, "the release that failed")

				stdout, stderr, code := r.release(t, again, "-o", "json")
				if code != 0 {
					t.Fatalf("the release after it exited %d:\n%s", code, printable(stdout+stderr))
				}
				r.cloudIdle(t, "the release after it")
				r.released(t, stdout)
				if strings.Contains(stderr, "deleted its cloud resources") {
					t.Errorf("it says that the cloud's were deleted:\n%s", printable(stderr))
				}
				finish := fmt.Sprintf(msgReleaseNeverAskedSummary, "atlas", msgReleaseFinishPrints)
				if again == "a retyped name" && strings.Contains(stderr, finish) != !f.pending {
					t.Errorf("the question is not of what is left:\n%s", printable(stderr))
				}
			})
		}
	}
	t.Run("the result cannot be written", func(t *testing.T) {
		r := stoppedHandOff(t, config.RouteCertificate, "recorded")
		var errb bytes.Buffer
		if code := run(t.Context(), []string{"farcast", "--config", r.dir.Path(), "release", "atlas", "--yes"}, noRead{t}, &m3b13bOut{err: errors.New("test: gone")}, &errb); code != 1 ||
			!strings.Contains(errb.String(), `release of "atlas" had nothing to delete in the cloud and could not write its result`) {
			t.Fatalf("exit %d: %s", code, printable(errb.String()))
		}
		b, _ := r.releasePlan(t)
		if got := b.Facts[len(b.Facts)-1]; got != noticeFact(msgReleasePlanNeverAsked) || r.marks(t) != marksDone {
			t.Errorf("the record says %s, and the plan ends with %+v", r.marks(t), got)
		}
		stdout, stderr, code := r.release(t, "--confirm", "-o", "json")
		if code != 0 {
			t.Fatalf("the release after it exited %d:\n%s", code, printable(stdout+stderr))
		}
		r.cloudIdle(t, "the release after it")
		r.released(t, stdout)
	})
}

// atRead is a terminal whose person answers with the name, once at has run.
func atRead(at func()) io.Reader {
	name := strings.NewReader("atlas\n")
	return readFunc(func(p []byte) (int, error) {
		if at != nil {
			at()
			at = nil
		}
		return name.Read(p)
	})
}

// Where another farcast goes on with the install meanwhile, its cluster may
// have been asked for, and the release stops: before its plan is compared,
// after it, while its question waits, and once its record says deleting. It
// deletes nothing and never says that no cluster was asked for, so the next
// release deletes the cluster, as of any instance that has one.
func TestReleaseStopsWhereAnInstallWentOn(t *testing.T) {
	goesOn := func(t *testing.T, r *planRig) func() {
		return func() {
			if err := r.dir.ResumeAdoption("atlas"); err != nil {
				stepFailed(t, "dir.ResumeAdoption", err)
			}
		}
	}
	for _, row := range []struct {
		name, consent string
		// when has the other farcast go on, and gives the release's stdin and
		// stderr.
		when  func(t *testing.T, r *planRig) (io.Reader, io.Writer)
		kind  string
		marks string
	}{
		{"before the comparison", "--confirm", func(t *testing.T, r *planRig) (io.Reader, io.Writer) {
			goesOn(t, r)()
			return noRead{t}, &bytes.Buffer{}
		}, kindPlanChanged, marksNone},
		{"after the comparison", "--confirm", func(t *testing.T, r *planRig) (io.Reader, io.Writer) {
			return noRead{t}, &m3b13bOut{at: goesOn(t, r)}
		}, kindPlanChanged, marksNone},
		{"while the question waits", "", func(t *testing.T, r *planRig) (io.Reader, io.Writer) {
			setInteractive(t, true)
			return atRead(goesOn(t, r)), &bytes.Buffer{}
		}, kindInstallState, marksNone},
		{"once marked, --confirm", "--confirm", func(t *testing.T, r *planRig) (io.Reader, io.Writer) {
			setFor(t, &handOffMarked, goesOn(t, r))
			return noRead{t}, &bytes.Buffer{}
		}, kindPlanChanged, marksReleasing},
		{"once marked, --yes", "--yes", func(t *testing.T, r *planRig) (io.Reader, io.Writer) {
			setFor(t, &handOffMarked, goesOn(t, r))
			return noRead{t}, &bytes.Buffer{}
		}, kindInstallState, marksReleasing},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := stoppedHandOff(t, config.RouteCertificate, "recorded")
			args := []string{"farcast", "--config", r.dir.Path(), "-o", "json", "release", "atlas"}
			t.Run("stops", func(t *testing.T) {
				_, digest := r.releasePlan(t)
				if row.consent != "" {
					args = append(args, row.consent)
				}
				if row.consent == "--confirm" {
					args = append(args, digest)
				}
				in, errw := row.when(t, r)
				var out bytes.Buffer
				code := run(t.Context(), args, in, &out, errw)
				kind, message := envelopeOf(t, out.String())
				if code != 1 || kind != row.kind || strings.Contains(message, "never asked") {
					t.Errorf("exit %d, %s: %s; want %s", code, kind, printable(message), row.kind)
				}
				if got := r.marks(t); got != row.marks {
					t.Errorf("the record says %s; want %s", got, row.marks)
				}
				r.cloudIdle(t, "the release that stopped")
			})
			setInteractive(t, false)
			if stdout, stderr, code := r.release(t, "--yes", "-o", "json"); code != 0 || r.fp.deleteCalls != 1 || strings.Contains(stdout, "never_asked") {
				t.Errorf("the release after it exited %d and deleted %d clusters:\n%s", code, r.fp.deleteCalls, printable(stderr))
			}
		})
	}
}

// What the plan named is what goes: where this machine's keys changed between
// the comparison and the first save, though the hand-off is as it was, the
// confirm stops, plan_changed, with nothing changed by it.
func TestReleaseConfirmsAHandOffsPlanAsItWas(t *testing.T) {
	r := stoppedHandOff(t, config.RouteCertificate, "recorded")
	_, digest := r.releasePlan(t)
	var before map[string]string
	errw := &m3b13bOut{at: func() {
		if err := os.RemoveAll(filepath.Join(r.dir.PendingDir(), "atlas", "identity", "writer")); err != nil {
			t.Fatal("the writer's keys could not be removed")
		}
		before = treeOf(t, r.dir.Path())
	}}
	var out bytes.Buffer
	code := run(t.Context(), []string{"farcast", "--config", r.dir.Path(), "-o", "json", "release", "atlas", "--confirm", digest}, noRead{t}, &out, errw)
	if kind, message := envelopeOf(t, out.String()); code != 1 || kind != kindPlanChanged {
		t.Errorf("exit %d, %s: %s", code, kind, printable(message))
	}
	if before == nil {
		t.Fatal("nothing changed after the comparison")
	}
	sameTree(t, "a confirm of another plan", before, treeOf(t, r.dir.Path()))
	r.cloudIdle(t, "a confirm of another plan")
}

// An install that comes to such a record once the release has marked it asks
// for no cluster, which is what lets the release say that there is none.
func TestInstallAsksForNothingOfAHandOffBeingReleased(t *testing.T) {
	r := stoppedHandOff(t, config.RouteCertificate, "recorded")
	setFor(t, &handOffMarked, func() {
		stdout, stderr, code := routerInstall(t, r.dir, nil, "install", "--name", "atlas", "--coordinates", testProjectNumber, "--yes")
		if code == 0 {
			t.Errorf("the install went on:\n%s", printable(stdout+stderr))
		}
		// The same install, that had read the record before it was marked.
		meta, err := loadRecord(r.dir, "atlas")
		if err != nil {
			stepFailed(t, "loadRecord", err)
		}
		meta.Status = config.InstanceProvisioning
		env, _ := testEnv(r.dir, output.ModeHuman)
		if err := provision(context.Background(), env, false, meta, writerConsent(consentYes, true), printInstalled(env)); !errors.Is(err, errReleasing) {
			t.Errorf("provision = %v; want the release's refusal", err)
		}
	})
	stdout, stderr, code := r.release(t, "--yes", "-o", "json")
	if code != 0 {
		t.Fatalf("release exited %d:\n%s", code, printable(stdout+stderr))
	}
	r.cloudIdle(t, "the release, or the install beside it")
	r.released(t, stdout)
}

// What a release does not take for a hand-off that stopped is refused by every
// consent, before a question and by --plan too, with nothing changed: keys in
// both places, which neither is moved over; and a pending install that did
// not hand off to the record beside it, told by its IDs, by the project, or by
// a record that names what only a create makes. Of these, no text says that no
// cluster was asked for.
func TestReleaseRefusesWhatIsNoHandOffItCanFinish(t *testing.T) {
	record := func(edit func(m *config.InstanceMetadata)) func(t *testing.T, r *planRig) {
		return func(t *testing.T, r *planRig) { r.saveRecord(t, edit) }
	}
	other := fmt.Sprintf(msgHandOffInstall, "atlas", "farcast-atlas", "atlas")
	for _, row := range []struct {
		name string
		set  func(t *testing.T, r *planRig)
		says string
	}{
		{"keys in both places", func(t *testing.T, r *planRig) {
			if os.Mkdir(filepath.Join(r.dir.InstancePath("atlas"), "identity"), 0o700) != nil {
				t.Fatal("the instance's identity/ could not be made")
			}
		}, "instances/atlas/identity is there already, and the entry's keys are not moved over it"},
		{"another install's IDs", record(func(m *config.InstanceMetadata) {
			m.Identity.NodeAccount = vecCertNodeAcc
		}), other},
		{"another project", record(func(m *config.InstanceMetadata) { m.Project = "proj-another" }), other},
		{"an endpoint", record(func(m *config.InstanceMetadata) { m.Endpoint = "uid.us-central1.gke.goog" }), other},
		{"a registry", record(func(m *config.InstanceMetadata) {
			m.Registry = &config.Registry{Prefix: "p", Repository: "farcast-atlas"}
		}), other},
		{"a bucket", record(func(m *config.InstanceMetadata) { m.Storage = &config.Storage{Bucket: "farcast-atlas-0badc0de"} }), other},
		{"a setup that was not verified", func(t *testing.T, r *planRig) {
			r.edit(t, func(p *config.Pending) { p.State = config.PendingCoordinatesReceived })
		}, other},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := stoppedHandOff(t, config.RouteCertificate, "recorded")
			row.set(t, r)
			before := treeOf(t, r.dir.Path())
			for _, flags := range [][]string{{"--yes"}, {"--plan"}, {"--confirm", sampleDigest}, nil} {
				setInteractive(t, flags == nil)
				stdout, stderr, code := routerInstall(t, r.dir, nil, append([]string{"-o", "json", "release", "atlas"}, flags...)...)
				kind, message := envelopeOf(t, stdout)
				if code != 1 || stderr != "" || kind != kindInstallState || !strings.Contains(message, row.says) || strings.Contains(message, "never asked") {
					t.Errorf("release %q exited %d, %s: %s\nwant %q", flags, code, kind, printable(message), row.says)
				}
			}
			sameTree(t, "a refused release", before, treeOf(t, r.dir.Path()))
			r.cloudIdle(t, "a refused release")
		})
	}
}

// The mark that no cluster was asked for is a release's own, made with the
// other: a release that is about to delete takes it off again, and until then
// it changes no text.
func TestReleaseTakesOffAMarkThatIsNotTrue(t *testing.T) {
	setInteractive(t, true)
	r := newReleaseRig(t)
	r.edit(func(m *config.InstanceMetadata) { m.ClusterNeverAsked = true })
	r.fp.deleteErr = errors.New("test: refused")
	if _, err := r.do(output.ModeHuman, "--yes"); err == nil {
		t.Fatal("the release went through")
	}
	if m := r.record(); m.Status != config.InstanceDeleting || m.CloudDeleted || m.ClusterNeverAsked {
		t.Errorf("the record says %s, cloud deleted %t, never asked %t", m.Status, m.CloudDeleted, m.ClusterNeverAsked)
	}
}

// None of the texts of a release whose cloud part is done says, of an
// instance whose cluster was never asked for, that anything was deleted there.
func TestNoTextSaysThatWhatNeverWasIsDeleted(t *testing.T) {
	never := &config.InstanceMetadata{ClusterNeverAsked: true}
	for _, text := range []string{msgReleaseNotRecorded, msgReleaseNotRecordedNoBlock, msgReleaseKeysNotErased, msgReleaseStateNotRemoved,
		msgReleaseStateNotRemovedNoBlock, msgReleaseNotPrinted, msgReleaseNotPrintedNoBlock, msgReleaseRecordLeft, msgReleaseRecordLeftNoBlock,
		msgTeardownRefusedFinishing} {
		if got := cloudWords(text, never); strings.Contains(got, "cloud resources") {
			t.Errorf("it is said that %s", got)
		}
		if got := cloudWords(text, &config.InstanceMetadata{}); got != text {
			t.Errorf("of another instance it is said that %s", got)
		}
	}
	for _, pool := range []bool{false, true} {
		teardown := &releaseTeardown{pool: pool}
		if got := teardown.gateLine("atlas", true); strings.Contains(got, "cloud resources") || !strings.Contains(got, "the teardown block release prints ends") {
			t.Errorf("the line of the block is %q", got)
		}
	}
}
