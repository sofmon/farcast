package cli

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/planck"
)

// What follows an install's cluster is handed in (the wizard's W5b): each way
// to a cluster calls it once, with the result, when the cluster answers and the
// record says so, and returns its error as the run's.

// clusterWays are the ways to an instance's cluster that take what follows
// it, each from a rig of its own.
var clusterWays = []struct {
	name string
	to   func(*testing.T, *planRig, context.Context, *Env, afterCluster) error
}{
	{"handOff", func(_ *testing.T, r *planRig, ctx context.Context, env *Env, next afterCluster) error {
		return handOff(ctx, env, false, r.e.p, nil, writerConsent(consentYes, false), next)
	}},
	{"provisionRecorded", func(t *testing.T, r *planRig, ctx context.Context, env *Env, next afterCluster) error {
		handedOver(t, r)
		return provisionRecorded(ctx, env, false, "atlas", writerConsent(consentYes, false), next)
	}},
	{"provision", func(t *testing.T, r *planRig, ctx context.Context, env *Env, next afterCluster) error {
		return provision(ctx, env, false, handedOver(t, r), writerConsent(consentYes, false), next)
	}},
	{"provisionAsked", func(t *testing.T, r *planRig, ctx context.Context, env *Env, next afterCluster) error {
		return provisionAsked(ctx, env, false, handedOver(t, r), writerConsent(consentYes, false), true, next)
	}},
}

// handedOver hands r's entry off, and is the record it left.
func handedOver(t *testing.T, r *planRig) *config.InstanceMetadata {
	t.Helper()
	meta, err := handOffMeta(r.e.p, nil, vectorNow)
	if err != nil {
		stepFailed(t, "handOffMeta", err)
	}
	if err := r.dir.AdoptPending("atlas", meta); err != nil {
		stepFailed(t, "dir.AdoptPending", err)
	}
	return meta
}

// keyRig is a planRig whose install is verified on fallback 3, so that no
// anchor's end has to be read.
func keyRig(t *testing.T) *planRig {
	t.Helper()
	r := emptyPlanRig(t)
	r.e = pendingAtVerified(t, r.dir, "atlas", r.prov, config.RouteGoogleMadeKey, r.fed)
	return r
}

func TestWhatFollowsTheClusterIsHandedIn(t *testing.T) {
	type key struct{}
	failed := errors.New("what follows failed")
	for _, way := range clusterWays {
		t.Run(way.name, func(t *testing.T) {
			// What the way prints when it is handed printInstalled.
			r := keyRig(t)
			env, printed, _ := installEnvAt(r.dir, output.ModeJSON, nil)
			if err := way.to(t, r, t.Context(), env, printInstalled(env)); err != nil {
				t.Fatal(err)
			}

			// The same result is handed on, once, printed by nobody.
			r = keyRig(t)
			env, out, errb := installEnvAt(r.dir, output.ModeJSON, nil)
			env.Events = newEventLog(errb, "install", vectorClock)
			ctx := context.WithValue(t.Context(), key{}, "the run's")
			var results []installResult
			err := way.to(t, r, ctx, env, afterCluster{do: func(ctx context.Context, got installResult) error {
				if ctx.Value(key{}) != "the run's" {
					t.Error("what follows is not handed the run's context")
				}
				if meta, err := r.dir.LoadInstanceMetadata("atlas"); err != nil || meta.Status != config.InstanceRunning {
					t.Errorf("what follows began before the record said running: %v", err)
				}
				lines := told(eventLines(t, errb.String()))
				if len(lines) == 0 || lines[len(lines)-1] != "health end" {
					t.Errorf("what follows began after %q; want the health check's end", lines)
				}
				results = append(results, got)
				return failed
			}})
			if err != failed {
				t.Errorf("the run's error is %v; want what followed's, as it is", err)
			}
			if len(results) != 1 || out.Len() != 0 {
				t.Fatalf("called %d times, stdout %q; want once and nothing printed", len(results), out.String())
			}
			// Each rig has a config directory and a cluster of its own.
			var want installResult
			if err := json.Unmarshal(printed.Bytes(), &want); err != nil {
				t.Fatal(err)
			}
			if want.ConfigPath == "" || results[0].ConfigPath != r.dir.InstancePath("atlas") {
				t.Errorf("config paths %q and %q", want.ConfigPath, results[0].ConfigPath)
			}
			if meta, err := r.dir.LoadInstanceMetadata("atlas"); err != nil || results[0].Endpoint == "" || results[0].Endpoint != meta.Endpoint {
				t.Errorf("the endpoint handed on is not the record's: %v", err)
			}
			want.ConfigPath, want.Provider, want.Endpoint = results[0].ConfigPath, results[0].Provider, results[0].Endpoint
			if got, wanted := jsonOf(t, results[0]), jsonOf(t, want); got != wanted {
				t.Errorf("handed on\n%s\nand printed\n%s", got, wanted)
			}

			// A run that ends before its cluster answers never gets there.
			for _, row := range []struct {
				name string
				fail func(*fakeProvider)
			}{
				{"the create fails", func(p *fakeProvider) { p.createErr = errors.New("no quota") }},
				{"the cluster does not answer", func(p *fakeProvider) { p.statusErr = errors.New("no answer") }},
			} {
				r := keyRig(t)
				row.fail(r.fp)
				env, out, _ := installEnvAt(r.dir, output.ModeJSON, nil)
				err := way.to(t, r, t.Context(), env, afterCluster{do: func(context.Context, installResult) error {
					t.Errorf("%s: what follows was called", row.name)
					return nil
				}})
				if err == nil || out.Len() != 0 {
					t.Errorf("%s: error %v, stdout %q", row.name, err, out.String())
				}
			}
		})
	}
}

// refCheckingProvider is a fakeProvider that records which cluster it was asked
// about.
type refCheckingProvider struct {
	*fakeProvider
	asked []planck.ClusterRef
}

func (p *refCheckingProvider) ClusterStatus(ctx context.Context, ref planck.ClusterRef) (planck.ClusterStatus, error) {
	p.asked = append(p.asked, ref)
	return p.fakeProvider.ClusterStatus(ctx, ref)
}

// recordHealth asks for the cluster the record names, whatever the record
// said of it, and leaves what it found in the record, on disk too: the one way
// from unreachable back to running. A cluster that is not healthy is no error,
// and its phase does not end.
func TestRecordHealth(t *testing.T) {
	ref := []planck.ClusterRef{{Name: "farcast-atlas", Location: "europe-west4"}}
	for _, row := range []struct {
		name     string
		was      string
		endpoint string
		provider fakeProvider
		asked    []planck.ClusterRef
		healthy  bool
	}{
		{"unreachable, and it answers", config.InstanceUnreachable, "gke-x.example", fakeProvider{}, ref, true},
		{"running, and it answers", config.InstanceRunning, "gke-x.example", fakeProvider{}, ref, true},
		{"running, and no answer", config.InstanceRunning, "gke-x.example", fakeProvider{statusErr: errors.New("no answer")}, ref, false},
		{"running, and it does not run", config.InstanceRunning, "gke-x.example", fakeProvider{status: planck.StatusProvisioning}, ref, false},
		{"unreachable, and still no answer", config.InstanceUnreachable, "gke-x.example", fakeProvider{statusErr: errors.New("no answer")}, ref, false},
		{"no endpoint", config.InstanceRunning, "", fakeProvider{}, nil, false},
	} {
		t.Run(row.name, func(t *testing.T) {
			dir := vectorConfigDir(t)
			meta := vectorMeta()
			meta.Status, meta.Endpoint = row.was, row.endpoint
			writeRecord(t, dir, meta)
			meta, err := dir.LoadInstanceMetadata("atlas")
			if err != nil {
				t.Fatal(err)
			}
			env, out, errb := installEnvAt(dir, output.ModeJSON, nil)
			env.Events = newEventLog(errb, "install", vectorClock)
			p := &refCheckingProvider{fakeProvider: &row.provider}
			before := time.Now().UTC().Add(-time.Second)
			healthy, err := recordHealth(t.Context(), env, p, meta)
			if err != nil || healthy != row.healthy {
				t.Fatalf("healthy %t, error %v; want %t", healthy, err, row.healthy)
			}
			status, lines := config.InstanceUnreachable, []string{"health begin"}
			if row.healthy {
				status, lines = config.InstanceRunning, []string{"health begin", "health end"}
			}
			disk, err := dir.LoadInstanceMetadata("atlas")
			if err != nil || disk.Status != status || meta.Status != status || disk.UpdatedAt.Before(before) {
				t.Errorf("the record says %q on disk and %q in hand, updated %v, %v; want %q now", disk.Status, meta.Status, disk.UpdatedAt, err, status)
			}
			if got := told(eventLines(t, errb.String())); !slices.Equal(got, lines) || out.Len() != 0 {
				t.Errorf("lines %q, stdout %q; want %q", got, out.String(), lines)
			}
			if !slices.Equal(p.asked, row.asked) {
				t.Errorf("asked about %v; want %v", p.asked, row.asked)
			}
		})
	}

	// A release that began while the cluster was asked: an error, whether the
	// check found the cluster as recorded or not, and the mark stays.
	for _, row := range []struct{ found, want error }{
		{nil, errReleasing},
		{errors.New("no answer"), config.ErrMetadataConflict},
	} {
		dir := vectorConfigDir(t)
		writeRecord(t, dir, vectorMeta())
		meta, err := dir.LoadInstanceMetadata("atlas")
		if err != nil {
			t.Fatal(err)
		}
		p := &hookedProvider{fakeProvider: &fakeProvider{statusErr: row.found}, atStatus: func() {
			if _, err := dir.UpdateInstanceMetadata("atlas", func(m *config.InstanceMetadata) error {
				m.Status = config.InstanceDeleting
				return nil
			}); err != nil {
				t.Error(err)
			}
		}}
		env, _, _ := installEnvAt(dir, output.ModeHuman, nil)
		_, err = recordHealth(t.Context(), env, p, meta)
		if !errors.Is(err, row.want) {
			t.Errorf("found %v: error %v; want %v", row.found, err, row.want)
		}
		if disk, err := dir.LoadInstanceMetadata("atlas"); err != nil || disk.Status != config.InstanceDeleting {
			t.Errorf("found %v: the release's mark is gone (%v)", row.found, err)
		}
	}
}
