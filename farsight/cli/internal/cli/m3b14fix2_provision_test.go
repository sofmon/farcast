//go:build unix

package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/planck"
)

// ADR 0024 M3b.14, fix round 2 (K-2): install creates no cluster for an
// instance being released. A release can mark the record deleting, or finish
// and remove it, while a question waits; after the yes the record
// reloaded is refused, deleting in msgReleaseUnfinished's words (kind
// internal), gone as loadRecord refuses it (not_found), and in any other
// status but provisioning as H1 refuses it, each with the writer never
// opened, no provider opened and no cluster or registry created. provision
// holds every caller to the record on disk the same way before the writer
// opens, on both routes: the record handed at deleting, the record on disk
// at deleting, gone or unreadable. Failures name what was opened and
// created, never a key or a drawn ID.

// m3b14fix2Provider registers p under a name of the test's, counting each
// open: provision's opener opens it only once the writer's token source is
// resolved, which opens the writer.
func m3b14fix2Provider(t *testing.T, p planck.Provider, opens *atomic.Int64) string {
	t.Helper()
	name := fmt.Sprintf("fake-%s-%d", strings.ReplaceAll(t.Name(), "/", "-"), providerSeq.Add(1))
	planck.Register(name, func(planck.Config) (planck.Provider, error) {
		opens.Add(1)
		return p, nil
	})
	return name
}

// m3b14fix2NothingMade fails t when anything of the writer, the provider or
// the cloud was opened or made.
func m3b14fix2NothingMade(t *testing.T, log *identityLog, opens *atomic.Int64, fp *fakeProvider) {
	t.Helper()
	noWriterOpened(t, "a refused provision", log)
	if n := opens.Load(); n != 0 {
		t.Errorf("the provider was opened %d times", n)
	}
	if fp.created != nil || len(fp.ensured) != 0 {
		t.Errorf("a cluster was created %t, and %d registries ensured", fp.created != nil, len(fp.ensured))
	}
}

// m3b14fix2Status is atlas's record's status on disk: "gone" with no
// instance directory, "unreadable" for a record that does not load.
func m3b14fix2Status(t *testing.T, dir config.Dir) string {
	t.Helper()
	if _, err := os.Lstat(dir.InstancePath("atlas")); err != nil {
		return "gone"
	}
	meta, err := dir.LoadInstanceMetadata("atlas")
	if err != nil {
		return "unreadable"
	}
	return meta.Status
}

// m3b14fix2Mark saves atlas's record on disk at status s, as release's
// mark (deleting) or another farcast's provision (running) saves it.
func m3b14fix2Mark(t *testing.T, dir config.Dir, s string) {
	t.Helper()
	meta, err := dir.LoadInstanceMetadata("atlas")
	if err != nil {
		t.Fatal("the record could not be loaded")
	}
	meta.Status = s
	if s == config.InstanceDeleting {
		meta.CloudDeleted = true
	}
	if err := dir.SaveInstanceMetadata("atlas", meta); err != nil {
		t.Fatal("the record could not be saved")
	}
}

// m3b14fix2Gone removes atlas's instance directory, as a release that
// finished removes it.
func m3b14fix2Gone(t *testing.T, dir config.Dir) {
	t.Helper()
	if err := os.RemoveAll(dir.InstancePath("atlas")); err != nil {
		t.Fatal("the instance directory could not be removed")
	}
}

// A stopped hand-off resumed at a terminal (§3.4): while its question waits,
// a release marks the record deleting, cloud_deleted too; a release finishes
// and removes it; another farcast's provision saves it running. After the
// yes: msgReleaseUnfinished, the record left at deleting; that nothing by the
// name is pending; H1's msgInstallRecorded, the record left running, or, for
// one whose create failed there, that the plan changed (msgAskChanged); each
// with nothing opened for the writer and nothing made. Untouched, the resume
// opens the writer and creates the cluster.
func TestInstallHandOffResumeCreatesNothingForARecordBeingReleased(t *testing.T) {
	for _, row := range []struct {
		name   string
		act    func(t *testing.T, dir config.Dir)
		want   string // the error's text; "" for none
		kind   string
		status string
	}{
		{"marked deleting", func(t *testing.T, dir config.Dir) { m3b14fix2Mark(t, dir, config.InstanceDeleting) },
			fmt.Sprintf(msgReleaseUnfinished, "atlas", "atlas"), kindInstallState, config.InstanceDeleting},
		{"removed", func(t *testing.T, dir config.Dir) {
			resumeAdoption(t, dir)
			m3b14fix2Gone(t, dir)
		}, `instance "atlas" has no pending install on this machine; 'farcast install --name atlas' begins one`, kindNotFound, "gone"},
		{"provisioned by another farcast", func(t *testing.T, dir config.Dir) { m3b14fix2Mark(t, dir, config.InstanceRunning) },
			fmt.Sprintf(msgInstallRecorded, "atlas", "atlas"), kindNameTaken, config.InstanceRunning},
		{"failed in another farcast", func(t *testing.T, dir config.Dir) {
			resumeAdoption(t, dir)
			m3b14fix2Mark(t, dir, config.InstanceError)
		}, fmt.Sprintf(msgAskChanged, "atlas", "atlas"), kindPlanChanged, config.InstanceError},
		{"untouched", func(*testing.T, config.Dir) {}, "", "", config.InstanceRunning},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := terminalRig(t, nil)
			dir, log, fp := r.dir, r.log, r.fp
			r.e, _ = m3b14cStoppedHandOff(t, dir, r.prov, r.fed)
			asked := false
			answers := newM3b10cAnswers("y\n")
			answers.at = func() {
				asked = true
				row.act(t, dir)
			}
			env, _, _ := installEnvAt(dir, output.ModeHuman, answers)
			err := withParts(t, &installCommand{name: "atlas", coordinates: testProjectNumber}).Run(t.Context(), env, nil)
			if !asked {
				t.Fatal("the question was not asked")
			}
			if row.want == "" {
				if err != nil {
					t.Fatalf("install: %s", m3b9dSaid(err))
				}
				if fp.created == nil || len(m3b13bLogOps(log, "OpenForWrite")) != 1 {
					t.Errorf("the resume created %t, and opened the writer %d times; want one each",
						fp.created != nil, len(m3b13bLogOps(log, "OpenForWrite")))
				}
			} else {
				if err == nil || err.Error() != row.want {
					t.Fatalf("install after the record changed at its question = %s; want %q", m3b9dSaid(err), row.want)
				}
				if k := kindOf(classified(err)); k != row.kind || exitCodeOf(err) != 1 {
					t.Errorf("it is kind %s, exit %d; want %s, 1", k, exitCodeOf(err), row.kind)
				}
				r.writerIdle(t, "a run after its record changed")
				if fp.created != nil || len(fp.ensured) != 0 {
					t.Error("a cluster or a registry was made")
				}
			}
			if got := m3b14fix2Status(t, dir); got != row.status {
				t.Errorf("the record after install is %s; want %s", got, row.status)
			}
		})
	}
}

// resumeAdoption finishes atlas's stopped hand-off, as another farcast does.
func resumeAdoption(t *testing.T, dir config.Dir) {
	t.Helper()
	if err := dir.ResumeAdoption("atlas"); err != nil {
		stepFailed(t, "dir.ResumeAdoption", err)
	}
}

// m3b14fix2HandedOff is atlas's hand-off on route finished as
// finishCertificate and handOffGoogleMadeKey finish it before they call
// provision: a verified entry, handOffMeta's record and AdoptPending, the
// keys or the staged key moved into the instance. It returns the record
// they hand provision.
func m3b14fix2HandedOff(t *testing.T, dir config.Dir, prov string, route config.Route, fed *kubetest.Federation) *config.InstanceMetadata {
	t.Helper()
	e := pendingAtVerified(t, dir, "atlas", prov, route, fed)
	var ends map[string]time.Time
	if route == config.RouteCertificate {
		idDir, err := dir.PendingIdentityDir("atlas")
		if err != nil {
			stepFailed(t, "dir.PendingIdentityDir", err)
		}
		store, err := devicekey.Open(idDir)
		if err != nil {
			stepFailed(t, "devicekey.Open", err)
		}
		if ends, err = pendingAnchorEnds("atlas", store); err != nil {
			stepFailed(t, "pendingAnchorEnds", err)
		}
	}
	meta, err := handOffMeta(e.p, ends, time.Now().UTC())
	if err != nil {
		stepFailed(t, "handOffMeta", err)
	}
	if err := dir.AdoptPending("atlas", meta); err != nil {
		stepFailed(t, "dir.AdoptPending", err)
	}
	return meta
}

// provision, as every caller calls it (a fresh install's and a resume's
// finishCertificate, fallback 3's hand-off, a stopped hand-off's resume),
// on the certificate route and on fallback 3, holds the record to a
// release's mark before the writer opens: the record handed at deleting;
// the record on disk at deleting, gone, or one that no longer loads. Each
// is refused, msgReleaseUnfinished (internal), not_found or
// record_unreadable, with nothing opened or made, and the record on disk
// left as it was; so is one another farcast moved on, install_state; an
// untouched record is provisioned.
func TestProvisionRechecksTheRecordOnDisk(t *testing.T) {
	for _, route := range []config.Route{config.RouteCertificate, config.RouteGoogleMadeKey} {
		for _, row := range []struct {
			name   string
			act    func(t *testing.T, dir config.Dir, meta *config.InstanceMetadata)
			want   string // the error's text; "" for none
			kind   string
			status string
		}{
			{"the record handed at deleting", func(_ *testing.T, _ config.Dir, meta *config.InstanceMetadata) { meta.Status = config.InstanceDeleting },
				fmt.Sprintf(msgReleaseUnfinished, "atlas", "atlas"), kindInternal, config.InstanceProvisioning},
			{"the record on disk at deleting", func(t *testing.T, dir config.Dir, _ *config.InstanceMetadata) {
				m3b14fix2Mark(t, dir, config.InstanceDeleting)
			}, fmt.Sprintf(msgReleaseUnfinished, "atlas", "atlas"), kindInternal, config.InstanceDeleting},
			{"the record gone", func(t *testing.T, dir config.Dir, _ *config.InstanceMetadata) { m3b14fix2Gone(t, dir) },
				`no instance named "atlas" on this machine; 'farcast instances' lists them`, kindNotFound, "gone"},
			{"a record that no longer loads", func(t *testing.T, dir config.Dir, _ *config.InstanceMetadata) {
				if err := os.WriteFile(filepath.Join(dir.InstancePath("atlas"), "metadata.yaml"), []byte("name: [\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}, "", kindRecordUnreadable, "unreadable"},
			{"the record on disk at running", func(t *testing.T, dir config.Dir, _ *config.InstanceMetadata) {
				m3b14fix2Mark(t, dir, config.InstanceRunning)
			}, fmt.Sprintf(msgCreateMoved, "atlas"), kindInstallState, config.InstanceRunning},
			{"the record on disk at error", func(t *testing.T, dir config.Dir, _ *config.InstanceMetadata) {
				m3b14fix2Mark(t, dir, config.InstanceError)
			}, fmt.Sprintf(msgCreateMoved, "atlas"), kindInstallState, config.InstanceError},
			{"untouched", func(*testing.T, config.Dir, *config.InstanceMetadata) {}, "", "", config.InstanceRunning},
		} {
			t.Run(string(route)+" "+row.name, func(t *testing.T) {
				setInteractive(t, false)
				dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
				fed := kubetest.NewFederation(t)
				log := useCertificateSeams(t, fed)
				fp := &fakeProvider{}
				var opens atomic.Int64
				prov := m3b14fix2Provider(t, fp, &opens)
				meta := m3b14fix2HandedOff(t, dir, prov, route, fed)
				row.act(t, dir, meta)
				env, _, _ := installEnvAt(dir, output.ModeHuman, nil)
				err := provision(t.Context(), env, false, meta, writerConsent(consentYes, false), printInstalled(env))
				if row.kind == "" {
					if err != nil {
						t.Fatalf("provision: %s", m3b9dSaid(err))
					}
					if fp.created == nil || opens.Load() != 1 {
						t.Errorf("provision created %t and opened the provider %d times; want one each", fp.created != nil, opens.Load())
					}
					if route == config.RouteCertificate && len(m3b13bLogOps(log, "OpenForWrite")) != 1 {
						t.Errorf("the writer was opened %d times; want once", len(m3b13bLogOps(log, "OpenForWrite")))
					}
				} else {
					if err == nil || (row.want != "" && err.Error() != row.want) {
						t.Fatalf("provision = %s; want %q", m3b9dSaid(err), row.want)
					}
					if k := kindOf(classified(err)); k != row.kind {
						t.Errorf("it is kind %s; want %s", k, row.kind)
					}
					m3b14fix2NothingMade(t, log, &opens, fp)
				}
				if got := m3b14fix2Status(t, dir); got != row.status {
					t.Errorf("the record after provision is %s; want %s", got, row.status)
				}
			})
		}
	}
}
