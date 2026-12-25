package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
)

// releaseEvents is a release of atlas as the router runs it, its bucket
// empty.
func releaseEvents(t *testing.T) (*releaseRig, eventsRig) {
	t.Helper()
	setRouterNow(t, eventsAt)
	r := newReleaseRig(t)
	routeTo(t, "", func() Command {
		return &releaseCommand{openProvider: r.opener(), now: routerNow}
	})
	return r, eventsRig{dir: r.dir, line: []string{"release", "atlas"}}
}

// TestReleaseEventsVector: a confirmed release says its phases in the order
// of its deletes, the cluster's beating while the cloud works, with the
// bound farcast gives it, and prints what the same run without the flag does.
func TestReleaseEventsVector(t *testing.T) {
	tick := handTicks(t)
	r, line := releaseEvents(t)
	r.deleting = tick
	stdout, stderr, code := line.confirm(t, true)
	if code != 0 {
		t.Fatalf("exit %d: %s\n%s", code, printable(stdout), printable(stderr))
	}
	want := []string{"plan.check begin", "plan.check end", "cluster.delete begin", "cluster.delete wait", "cluster.delete end",
		"registry.delete begin", "registry.delete end", "bucket.delete begin", "bucket.delete end", "local.erase begin", "local.erase end"}
	if got := told(onlyEventWords(t, "release", stderr)); !slices.Equal(got, want) {
		t.Errorf("said\n%q\nwant\n%q", got, want)
	}
	checkEventsVector(t, "release", stderr)

	_, plain := releaseEvents(t)
	// Another rig has other keys, and with them another block: the document
	// without its teardown is what is compared.
	without, _, code := plain.confirm(t, false)
	if a, b := withoutTeardown(t, without), withoutTeardown(t, stdout); code != 0 || a != b {
		t.Errorf("without --events: exit %d, stdout\n%s\nwith it\n%s", code, printable(a), printable(b))
	}
}

// TestReleaseEventsOfAFinishAndOfFailures: a finish says it erases this
// machine's part and nothing else, a release without a bucket says none of
// it, and a phase that failed has no end.
func TestReleaseEventsOfAFinishAndOfFailures(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setUp func(r *releaseRig)
		want  []string
		code  int
	}{
		{"a finish", func(r *releaseRig) {
			r.edit(func(m *config.InstanceMetadata) { m.Status, m.CloudDeleted = config.InstanceDeleting, true })
		}, []string{"plan.check begin", "plan.check end", "local.erase begin", "local.erase end"}, 0},
		{"no bucket", func(r *releaseRig) { r.edit(func(m *config.InstanceMetadata) { m.Storage = nil }) },
			[]string{"plan.check begin", "plan.check end", "cluster.delete begin", "cluster.delete end",
				"registry.delete begin", "registry.delete end", "local.erase begin", "local.erase end"}, 0},
		{"the cluster's delete fails", func(r *releaseRig) { r.fp.deleteErr = errors.New("test: refused") },
			[]string{"plan.check begin", "plan.check end", "cluster.delete begin"}, 1},
		{"the keys are not erased", func(r *releaseRig) { r.eraseErr = errors.New("test: refused") },
			[]string{"plan.check begin", "plan.check end", "cluster.delete begin", "cluster.delete end",
				"registry.delete begin", "registry.delete end", "bucket.delete begin", "bucket.delete end", "local.erase begin"}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, line := releaseEvents(t)
			tc.setUp(r)
			stdout, stderr, code := line.confirm(t, true)
			if code != tc.code {
				t.Fatalf("exit %d; want %d: %s\n%s", code, tc.code, printable(stdout), printable(stderr))
			}
			if got := told(onlyEventWords(t, "release", stderr)); !slices.Equal(got, tc.want) {
				t.Errorf("said\n%q\nwant\n%q", got, tc.want)
			}
		})
	}
}

// TestReleaseEventsRecordLeft: a record that could not be removed is told of
// by its code, without the path a run without the flag names, and the run
// has done its work.
func TestReleaseEventsRecordLeft(t *testing.T) {
	m3b13bNotRoot(t)
	r, line := releaseEvents(t)
	digest := line.plan(t)
	instances := filepath.Dir(r.dir.InstancePath("atlas"))
	out := &m3b13bOut{at: func() { m3b13bChmod(t, instances, 0o500) }}
	var errb bytes.Buffer
	if code := run(t.Context(), []string{"farcast", "--config", r.dir.Path(), "-o", "json", "--events", "release", "atlas", "--confirm", digest}, noRead{t}, out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, printable(errb.String()))
	}
	lines := eventLines(t, errb.String())
	var left []eventLine
	for _, l := range lines {
		if l.Kind == "warning" {
			left = append(left, l)
		}
	}
	if len(left) != 1 || left[0].Code != warnFilesLeft || left[0].Left != leftRecord || left[0].Command != "release" {
		t.Errorf("a record that stayed is told of by %+v; want files_left, record", left)
	}
	if last := lines[len(lines)-1]; last.Phase != phaseLocalErase || last.State != eventEnd {
		t.Errorf("the last line is %+v; want the end of local.erase", last)
	}
}

// withoutTeardown is a release's result without its teardown.
func withoutTeardown(t *testing.T, stdout string) string {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil || doc["teardown"] == nil {
		t.Fatalf("not a release's result with its teardown: %v, %d bytes", err, len(stdout))
	}
	delete(doc, "teardown")
	b, err := json.Marshal(doc)
	if err != nil {
		stepFailed(t, "json.Marshal", err)
	}
	return string(b)
}
