//go:build unix

package cli

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/planck"
)

// The events of install's --confirm and --yes, and of its abandon (the
// wizard's step W5, docs/design/install-wizard-design.md §5.8), each a whole
// run through the router.

// createSays is what the provider tells of a create under way: asked for,
// then read three times and not ready, each 15 seconds apart.
var createSays = []planck.CreateProgress{
	{Step: planck.CreateAsked},
	{Step: planck.CreateWaiting, Polls: 1, RetryIn: 15 * time.Second},
	{Step: planck.CreateWaiting, Polls: 2, RetryIn: 15 * time.Second},
	{Step: planck.CreateWaiting, Polls: 3, RetryIn: 15 * time.Second},
}

// installEvents is the events of r's install run with flags, held to say
// nothing of the install's values, its exit code and its stdout.
func (r *planRig) installEvents(t *testing.T, flags ...string) (lines []eventLine, stdout, stderr string, code int) {
	t.Helper()
	setRouterNow(t, eventsAt)
	stdout, stderr, code = r.run(t, append([]string{"--events"}, flags...)...)
	quotesNoneOf(t, "stderr", stderr, append(m3b14cValues(r.e), "atlas", "proj-", "farcast-", "docker.pkg.dev", "test:", "@"))
	lines = eventLines(t, stderr)
	for _, l := range lines {
		if l.Command != "install" || l.Instance+l.Role+l.Entry+l.Part != "" {
			t.Errorf("a line of install says %+v", l)
		}
	}
	return lines, stdout, stderr, code
}

// createdEvents are the lines from the hand-off to the end of a first
// install that ends well.
var createdEvents = []string{
	"hand_off begin", "hand_off end", "writer.open begin", "writer.open end",
	"cluster.create begin", "cluster.create end",
	"cluster.wait begin", "cluster.wait wait 1 15", "cluster.wait wait 2 15", "cluster.wait wait 3 15", "cluster.wait end",
	"registry begin", "registry end", "health begin", "health end",
}

// eventsPlanRig is newPlanRig with a cost limit above the floor, so that no
// line is about that.
func eventsPlanRig(t *testing.T) *planRig {
	t.Helper()
	r := newPlanRig(t)
	r.edit(t, func(p *config.Pending) { p.CostLimit.Amount = 500 })
	return r
}

func TestInstallEventsVector(t *testing.T) {
	r := eventsPlanRig(t)
	_, digest := r.plan(t)
	r.fp.createSays = createSays
	lines, stdout, stderr, code := r.installEvents(t, "--confirm", digest)
	if code != 0 {
		t.Fatalf("--confirm exited %d: %s", code, printable(stdout))
	}
	if got, want := told(lines), append([]string{"plan.check begin", "plan.check end"}, createdEvents...); !slices.Equal(got, want) {
		t.Errorf("said\n%q\nwant\n%q", got, want)
	}
	for _, l := range lines {
		if (l.Until != nil) != (l.Phase == phaseClusterWait && l.State == eventWait) {
			t.Errorf("%s %s says until: %t", l.Phase, l.State, l.Until != nil)
		} else if l.Until != nil && !time.Time(*l.Until).Equal(eventsAt.Add(30*time.Minute)) {
			t.Errorf("the wait ends at %v; want 30 minutes after it began", time.Time(*l.Until))
		}
	}
	checkEventsVector(t, "install", stderr)
}

func TestInstallEvents(t *testing.T) {
	const checked, unchecked = true, false
	refusal := errors.New("test: a cause in words, naming proj-secret")
	for _, row := range []struct {
		name string
		edit func(t *testing.T, r *planRig)
		// checked is a run under --confirm; the others are the resume's
		// --yes, whose line is checked with no phase of its own.
		checked bool
		want    []string
		code    int
	}{
		{"--yes", nil, unchecked, createdEvents, 0},
		{"a hand-off that stopped", func(t *testing.T, r *planRig) {
			r.stop(t, "moved")
			r.saveRecord(t, func(m *config.InstanceMetadata) { m.CostLimit.Amount = 500 })
		}, checked, createdEvents, 0},
		{"a create that failed, gone on with", func(t *testing.T, r *planRig) {
			r.unfinished(t, config.InstanceError)
			r.saveRecord(t, func(m *config.InstanceMetadata) { m.CostLimit.Amount = 500 })
		}, checked, createdEvents[2:], 0},
		{"a create that did not end, gone on with under --yes", func(t *testing.T, r *planRig) {
			r.unfinished(t, config.InstanceProvisioning)
			r.saveRecord(t, func(m *config.InstanceMetadata) { m.CostLimit.Amount = 500 })
			r.fp.createSays = nil
			r.fp.cluster = &planck.Cluster{Ref: planck.ClusterRef{Name: "farcast-atlas", Location: "us-central1"}, Endpoint: "gke-x.example", SystemLogsOnly: true}
		}, unchecked, slices.Concat([]string{"! other"}, createdEvents[2:6], createdEvents[11:]), 0}, // that the create did not end, which no plan held
		{"a cluster there already, and running", func(_ *testing.T, r *planRig) {
			r.fp.createSays = nil
			r.fp.cluster = &planck.Cluster{Ref: planck.ClusterRef{Name: "farcast-atlas", Location: "us-central1"}, Endpoint: "gke-x.example", SystemLogsOnly: true}
		}, checked, slices.Concat(createdEvents[:6], createdEvents[11:], []string{"! cluster_adopted"}), 0},
		{"a cluster there already, and not ready", func(_ *testing.T, r *planRig) {
			r.fp.createSays = createSays[1:2]
			r.fp.cluster = &planck.Cluster{Ref: planck.ClusterRef{Name: "farcast-atlas", Location: "us-central1"}, Endpoint: "gke-x.example", SystemLogsOnly: true}
		}, checked, slices.Concat(createdEvents[:8], createdEvents[10:], []string{"! cluster_adopted"}), 0},
		{"no registry", func(_ *testing.T, r *planRig) { r.fp.ensureErr = refusal }, checked,
			slices.Concat(createdEvents[:12], []string{"! registry_not_created"}, createdEvents[13:]), 0},
		{"a provider with no registries", func(_ *testing.T, r *planRig) { r.fp.ensureErr = planck.ErrRegistryUnsupported }, checked, createdEvents, 0},
		{"a create refused before it was asked for", func(_ *testing.T, r *planRig) { r.fp.createSays, r.fp.createErr = nil, refusal }, checked, createdEvents[:5], 1},
		{"a create that failed at the cloud", func(_ *testing.T, r *planRig) { r.fp.createErr = refusal }, checked, createdEvents[:10], 1},
		{"a create that reached its bound", func(t *testing.T, r *planRig) {
			boundCreate(t, 50*time.Millisecond)
			r.fp.createWaits = func() {}
		}, checked, createdEvents[:10], 1},
		{"a cluster that does not answer", func(_ *testing.T, r *planRig) { r.fp.statusErr = refusal }, checked, createdEvents[:14], 1},
	} {
		t.Run(row.name, func(t *testing.T) {
			r := eventsPlanRig(t)
			r.fp.createSays = createSays
			if row.edit != nil {
				row.edit(t, r)
			}
			flags, want := []string{"--coordinates", m3b14cLine(t, r.e.p, testProjectNumber), "--yes"}, row.want
			if row.checked {
				_, digest := r.plan(t)
				flags, want = []string{"--confirm", digest}, append([]string{"plan.check begin", "plan.check end"}, want...)
			}
			lines, stdout, _, code := r.installEvents(t, flags...)
			if code != row.code {
				t.Errorf("exit %d, want %d: %s", code, row.code, printable(stdout))
			}
			if got := told(lines); !slices.Equal(got, want) {
				t.Errorf("said\n%q\nwant\n%q", got, want)
			}
		})
	}

	t.Run("a plan says nothing", func(t *testing.T) {
		if lines, _, _, code := newPlanRig(t).installEvents(t, "--plan"); code != 0 || len(lines) != 0 {
			t.Errorf("--plan exited %d and said %d lines", code, len(lines))
		}
	})
	t.Run("another plan's digest", func(t *testing.T) {
		r := newPlanRig(t)
		lines, _, _, code := r.installEvents(t, "--confirm", "sha256:"+string(slices.Repeat([]byte("0"), 64)))
		if got := told(lines); code != 1 || !slices.Equal(got, []string{"plan.check begin"}) {
			t.Errorf("exit %d, said %q", code, got)
		}
	})
	t.Run("a limit below the floor", func(t *testing.T) {
		r := newPlanRig(t)
		r.edit(t, func(p *config.Pending) { p.CostLimit.Amount = 1 })
		_, digest := r.plan(t)
		lines, _, _, code := r.installEvents(t, "--confirm", digest)
		if got := told(lines); code != 0 || !slices.Equal(got[:4], []string{"plan.check begin", "plan.check end", "! below_floor", "hand_off begin"}) {
			t.Errorf("exit %d, said %q", code, got)
		}
	})
}

// An abandon that printed its block and could not remove the rest says by a
// code what is still here: the keys with their entry, or the entry alone
// (B213). Its exit and its document are as without --events.
func TestAbandonEventsTellWhatIsLeft(t *testing.T) {
	m3b13bNotRoot(t)
	for _, row := range []struct {
		left  string
		stuck func(t *testing.T, entry string) string
	}{
		{leftKeysAndEntry, func(_ *testing.T, entry string) string { return filepath.Join(entry, "identity") }},
		{leftEntry, func(t *testing.T, entry string) string {
			junk := filepath.Join(entry, "junk")
			if err := os.Mkdir(junk, 0o700); err != nil || os.WriteFile(filepath.Join(junk, "f"), []byte("x"), 0o600) != nil {
				t.Fatal("the junk could not be made")
			}
			return junk
		}},
	} {
		t.Run(row.left, func(t *testing.T) {
			r := newPlanRig(t)
			m3b13bChmod(t, row.stuck(t, filepath.Join(r.dir.PendingDir(), "atlas")), 0o500)
			lines, _, _, code := r.installEvents(t, "--abandon", "--yes")
			if code != 0 || len(lines) != 1 || lines[0].Kind != "warning" || lines[0].Code != warnFilesLeft || lines[0].Left != row.left {
				t.Errorf("exit %d, said %+v; want %s, %s", code, lines, warnFilesLeft, row.left)
			}
		})
	}
}
