//go:build unix

package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/planck"
)

// The record's cluster_asked: a cluster that may have been asked for is
// written down, on the disk, before it is asked for, on every way of install
// that asks for one; and no release then says that none was, whatever a power
// cut or a hand has brought back beside the record. A record that forgot it
// would be removed while its cluster bills.

// asksForACluster are the ways of install that ask for a cluster, each from
// what leaves atlas ready for it: the flags of the run, made after any plan.
var asksForACluster = []struct {
	name  string
	ready func(t *testing.T, r *planRig)
	args  func(t *testing.T, r *planRig) []string
}{
	{"a verified setup, --confirm", verifiedAtlas(config.RouteCertificate), confirmsItsPlan},
	{"a verified setup, a terminal's yes", verifiedAtlas(config.RouteCertificate), nil},
	{"a verified setup, --yes", verifiedAtlas(config.RouteCertificate), saysYes},
	{"a verified setup with a Google-made key, --yes", verifiedAtlas(config.RouteGoogleMadeKey), saysYes},
	{"a hand-off that stopped, --confirm", handOffAtlas("recorded"), confirmsItsPlan},
	{"a hand-off that stopped, --yes", handOffAtlas("moved"), saysYes},
	{"a hand-off that stopped at its last step, --yes", handOffAtlas("unrecorded"), saysYes},
	{"a create that did not finish, --confirm", unfinishedAtlas(config.InstanceProvisioning), confirmsItsPlan},
	{"a create that failed, --yes", unfinishedAtlas(config.InstanceError), saysYes},
}

func verifiedAtlas(route config.Route) func(t *testing.T, r *planRig) {
	return func(t *testing.T, r *planRig) {
		t.Helper()
		r.e = pendingAtVerified(t, r.dir, "atlas", r.prov, route, r.fed)
	}
}

func handOffAtlas(place string) func(t *testing.T, r *planRig) {
	return func(t *testing.T, r *planRig) {
		t.Helper()
		verifiedAtlas(config.RouteCertificate)(t, r)
		r.stop(t, place)
	}
}

func unfinishedAtlas(status string) func(t *testing.T, r *planRig) {
	return func(t *testing.T, r *planRig) {
		t.Helper()
		verifiedAtlas(config.RouteCertificate)(t, r)
		r.unfinished(t, status)
	}
}

func confirmsItsPlan(t *testing.T, r *planRig) []string {
	t.Helper()
	_, digest := r.plan(t)
	return []string{"--confirm", digest}
}

func saysYes(*testing.T, *planRig) []string {
	return []string{"--coordinates", testProjectNumber, "--yes"}
}

// asks runs the install as args says, nil for a terminal's yes.
func (r *planRig) asks(t *testing.T, args []string) (stdout, stderr string, code int) {
	t.Helper()
	if args != nil {
		return r.run(t, args...)
	}
	setInteractive(t, true)
	defer setInteractive(t, false)
	return routerInstall(t, r.dir, strings.NewReader("y\n"), "install", "--name", "atlas")
}

// kept is a copy of all of dir, as a power cut at that moment leaves it, and
// putBack makes dir that copy again.
func kept(t *testing.T, dir config.Dir) (putBack func()) {
	t.Helper()
	copied := filepath.Join(t.TempDir(), "kept")
	if err := os.CopyFS(copied, os.DirFS(dir.Path())); err != nil {
		t.Fatal("the configuration directory could not be copied")
	}
	return func() {
		t.Helper()
		private := func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return os.Chmod(path, 0o700)
			}
			return os.Chmod(path, 0o600)
		}
		if os.RemoveAll(dir.Path()) != nil || os.CopyFS(dir.Path(), os.DirFS(copied)) != nil || filepath.WalkDir(dir.Path(), private) != nil {
			t.Fatal("the configuration directory could not be put back")
		}
	}
}

// Before a cluster is asked for, the record on disk says so, and after its
// last save the names it stands under were synced, up to the configuration
// directory. A power cut right after the request, which brings the pending
// entry back, whole or without its pending.yaml, leaves an instance whose
// release deletes the cluster by its name and never says that none was asked
// for.
func TestAnAskedClusterIsWrittenDownFirst(t *testing.T) {
	for _, way := range asksForACluster {
		for _, back := range []string{"nothing", "the entry", "the entry without its pending.yaml"} {
			t.Run(way.name+", "+back+" comes back", func(t *testing.T) {
				r, h := hooked(t)
				way.ready(t, r)
				var args []string
				if way.args != nil {
					args = way.args(t, r)
				}
				entry := filepath.Join(r.dir.PendingDir(), "atlas", "pending.yaml")
				pending, _ := os.ReadFile(entry) // none for a create that did not finish

				// The directories synced since the record last changed.
				var synced []string
				last := ""
				t.Cleanup(config.ObserveSyncs(func(path string) error {
					if now := atlasRecord(r.dir); now != last {
						last, synced = now, nil
					}
					synced = append(synced, path)
					return nil
				}))
				var putBack func()
				h.atCreate = func() {
					if m, err := r.dir.LoadInstanceMetadata("atlas"); err != nil || !m.ClusterAsked || m.Status != config.InstanceProvisioning {
						t.Errorf("the cluster is asked for beside a record that says %+v, %v", m, err)
					}
					want := fmt.Sprint([]string{r.dir.InstancePath("atlas"), filepath.Dir(r.dir.InstancePath("atlas")), r.dir.Path()})
					if last != atlasRecord(r.dir) || fmt.Sprint(synced) != want {
						t.Errorf("%d directories were synced after the record's last save; want its own and the two above it", len(synced))
					}
					putBack = kept(t, r.dir)
				}
				r.fp.createErr = errors.New("test: the power went")
				if stdout, stderr, code := r.asks(t, args); code != 1 || putBack == nil {
					t.Fatalf("install exited %d, a cluster asked for: %t:\n%s", code, putBack != nil, printable(stdout+stderr))
				}

				putBack()
				if back != "nothing" && len(pending) > 0 {
					if os.MkdirAll(filepath.Dir(entry), 0o700) != nil || back == "the entry" && os.WriteFile(entry, pending, 0o600) != nil {
						t.Fatal("the entry could not be put back")
					}
				}
				setInteractive(t, false)
				stdout, stderr, code := r.release(t, "--yes", "-o", "json")
				exists, _ := r.dir.InstanceExists("atlas")
				if code != 0 || r.fp.deleteCalls != 1 || strings.Contains(stdout, "never_asked") || exists {
					t.Errorf("release exited %d after %d deletes, the record there: %t:\n%s", code, r.fp.deleteCalls, exists, printable(stdout+stderr))
				}
			})
		}
	}
}

// atlasRecord is atlas's metadata.yaml, or "" where it cannot be read.
func atlasRecord(dir config.Dir) string {
	b, _ := os.ReadFile(filepath.Join(dir.InstancePath("atlas"), "metadata.yaml"))
	return string(b)
}

// An instance whose cluster was asked for, beside what is left of a pending
// entry that no run removed, is released as any other. A release of it that
// failed at the cluster's delete is followed by one that deletes the cluster
// again, by whichever consent, and never by one that says that there is none
// (W10's R1).
func TestReleaseNeverForgetsThatAClusterMayBeThere(t *testing.T) {
	for _, status := range []string{config.InstanceError, config.InstanceUnreachable} {
		for i, again := range releaseConsents {
			first := releaseConsents[(i+1)%len(releaseConsents)]
			t.Run(fmt.Sprintf("%s, %s, then %s", status, first, again), func(t *testing.T) {
				r := stoppedHandOff(t, config.RouteCertificate, "unrecorded")
				r.saveRecord(t, func(m *config.InstanceMetadata) { m.Status = status })
				r.fp.deleteErr = errors.New("test: refused")
				if stdout, stderr, code := r.release(t, first, "-o", "json"); code != 1 || r.fp.deleteCalls != 1 || r.marks(t) != marksReleasing {
					t.Fatalf("the first release exited %d after %d deletes, and its record says %s:\n%s", code, r.fp.deleteCalls, r.marks(t), printable(stdout+stderr))
				}
				r.fp.deleteErr = nil
				stdout, stderr, code := r.release(t, again, "-o", "json")
				exists, _ := r.dir.InstanceExists("atlas")
				if code != 0 || r.fp.deleteCalls != 2 || strings.Contains(stdout, "never_asked") || strings.Contains(stderr, "never asked") || exists {
					t.Errorf("the second exited %d, after %d deletes in all, the record there: %t:\n%s", code, r.fp.deleteCalls, exists, printable(stdout+stderr))
				}
			})
		}
	}
}

// An install that goes on from an entry a power cut brought back, beside a
// record whose cluster was asked for, takes the cluster it finds for that
// request's, and does not warn of it as one farcast knows nothing of. Beside
// a record that was never asked for, it does.
func TestAnAskedClusterIsTakenForTheInstallsOwn(t *testing.T) {
	for _, asked := range []bool{true, false} {
		t.Run(fmt.Sprintf("asked for %t", asked), func(t *testing.T) {
			r := stoppedHandOff(t, config.RouteCertificate, "moved")
			r.saveRecord(t, func(m *config.InstanceMetadata) { m.ClusterAsked = asked })
			r.fp.finding = planck.ClusterFinding{State: planck.ClusterAdoptable}
			r.fp.cluster = &planck.Cluster{Ref: planck.ClusterRef{Name: "farcast-atlas", Location: "us-central1"}, Endpoint: "gke-x.example", SystemLogsOnly: true}
			stdout, stderr, code := routerInstall(t, r.dir, nil, "install", "--name", "atlas", "--coordinates", testProjectNumber, "--yes")
			if code != 0 {
				t.Fatalf("install exited %d:\n%s", code, printable(stdout+stderr))
			}
			own, foreign := fmt.Sprintf(msgAskedCluster, "farcast-atlas"), fmt.Sprintf(msgAdoptedCluster, "farcast-atlas")
			if strings.Contains(stderr, own) != asked || strings.Contains(stderr, foreign) == asked {
				t.Errorf("of the cluster it finds the install says\n%s", printable(stderr))
			}
		})
	}
}

// The listing says of an instance that no cluster was asked for only where a
// release says so too, whatever the record's status, its mark and what stands
// beside it are. Where release refuses the record, nobody knows, and the
// listing says that one may have been.
func TestInstancesSaysWhetherAClusterMayBeThere(t *testing.T) {
	nothing := func(*testing.T, *planRig) {}
	entry := func(r *planRig, more ...string) string {
		return filepath.Join(append([]string{r.dir.PendingDir(), "atlas"}, more...)...)
	}
	stopped := func(at string, then func(t *testing.T, r *planRig)) func(t *testing.T, r *planRig) {
		return func(t *testing.T, r *planRig) { t.Helper(); handOffAtlas(at)(t, r); then(t, r) }
	}
	places := []struct {
		name  string
		ready func(t *testing.T, r *planRig)
	}{
		{"nothing", unfinishedAtlas(config.InstanceProvisioning)},
		{"an entry with the keys", stopped("recorded", nothing)},
		{"an entry whose keys have moved", stopped("moved", nothing)},
		{"an entry with no pending.yaml", stopped("unrecorded", nothing)},
		{"an entry nobody can read", stopped("recorded", func(t *testing.T, r *planRig) {
			if err := os.WriteFile(entry(r, "pending.yaml"), []byte("kind: [broken\n"), 0o600); err != nil {
				t.Fatal("pending.yaml could not be written")
			}
		})},
		{"an entry that was not verified", stopped("recorded", func(t *testing.T, r *planRig) {
			r.edit(t, func(p *config.Pending) { p.State = config.PendingSetupShown })
		})},
		{"keys in both places", stopped("recorded", func(t *testing.T, r *planRig) {
			if err := os.Mkdir(filepath.Join(r.dir.InstancePath("atlas"), "identity"), 0o700); err != nil {
				t.Fatal("the instance's identity/ could not be made")
			}
		})},
		{"a device add", stopped("recorded", func(t *testing.T, r *planRig) {
			r.edit(t, func(p *config.Pending) { p.Kind = config.PendingDeviceAdd })
		})},
	}
	marks := []struct {
		name string
		set  func(m *config.InstanceMetadata)
	}{
		{"", func(*config.InstanceMetadata) {}},
		{"asked for", func(m *config.InstanceMetadata) { m.ClusterAsked = true }},
		{"with a bucket", func(m *config.InstanceMetadata) { m.Storage = &config.Storage{Bucket: "farcast-atlas-0badc0de"} }},
		{"its cloud part done", func(m *config.InstanceMetadata) { m.ClusterAsked, m.CloudDeleted = true, true }},
		{"never asked for", func(m *config.InstanceMetadata) { m.CloudDeleted, m.ClusterNeverAsked = true, true }},
		{"another's name", func(m *config.InstanceMetadata) { m.CloudDeleted, m.ClusterNeverAsked, m.Name = true, true, "beacon" }},
	}
	never := map[string]bool{}
	for _, place := range places {
		r := emptyPlanRig(t)
		place.ready(t, r)
		saved, err := r.dir.LoadInstanceMetadata("atlas")
		if err != nil {
			stepFailed(t, "dir.LoadInstanceMetadata", err)
		}
		record, err := os.ReadFile(filepath.Join(r.dir.InstancePath("atlas"), "metadata.yaml"))
		if err != nil || saved.ClusterAsked {
			t.Fatal("the record was not read")
		}
		for _, status := range []string{config.InstanceProvisioning, config.InstanceDeleting, config.InstanceError, config.InstanceRunning} {
			for _, mark := range marks {
				what := fmt.Sprintf("%s, %s, beside %s", status, mark.name, place.name)
				if err := os.WriteFile(filepath.Join(r.dir.InstancePath("atlas"), "metadata.yaml"), record, 0o600); err != nil {
					t.Fatal("the record could not be put back")
				}
				r.saveRecord(t, func(m *config.InstanceMetadata) { m.Status = status; mark.set(m) })

				// What release makes of it: its plan alone says so, in every
				// text it has for it, and a refusal says nothing.
				plan, _, code := routerInstall(t, r.dir, nil, "-o", "json", "release", "atlas", "--plan")
				says := code == 0 && strings.Contains(plan, "asked for a cluster")
				never[what] = says

				var doc struct {
					Instances []map[string]any `json:"instances"`
				}
				if err := json.Unmarshal(runInstancesJSON(t, r.dir), &doc); err != nil || len(doc.Instances) != 1 {
					t.Fatalf("%s: the listing has %d instances, %v", what, len(doc.Instances), err)
				}
				if asked, ok := doc.Instances[0]["cluster_asked"].(bool); !ok || asked == says {
					t.Errorf("%s: the listing says cluster_asked %v; release says that none was asked for: %t", what, doc.Instances[0]["cluster_asked"], says)
				}
			}
		}
	}
	// The premise: release takes some of them for one that asked for none, and
	// not the ones that this is about.
	for what, want := range map[string]bool{
		"provisioning, , beside an entry with the keys":              true,
		"deleting, , beside an entry with no pending.yaml":           true,
		"deleting, never asked for, beside nothing":                  true,
		"deleting, asked for, beside an entry nobody can read":       false,
		"deleting, asked for, beside an entry with no pending.yaml":  false,
		"provisioning, asked for, beside an entry with the keys":     false,
		"provisioning, , beside nothing":                             false,
		"deleting, its cloud part done, beside nothing":              false,
		"deleting, another's name, beside nothing":                   false,
		"provisioning, , beside an entry that was not verified":      false,
		"deleting, asked for, beside an entry whose keys have moved": false,
	} {
		if got, ok := never[what]; !ok || got != want {
			t.Errorf("%s: release says that none was asked for: %t; want %t", what, got, want)
		}
	}
}
