package cli

import (
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/farsight/cli/internal/storage"
)

// A bucket's name is recorded before the bucket is asked for, so a deploy
// whose create failed leaves a record that names a bucket nobody made. The
// next deploy makes it: its plan says so, reads no policy of a bucket that is
// not there, and every way of doing it goes through the mint, which finishes
// the recorded name (backlog B17).
func TestStorageDeployFinishesABucketAnEarlierOneOnlyNamed(t *testing.T) {
	const named = "farcast-atlas-0a1b2c3d"
	rig := func(t *testing.T) (*storageRig, func(c *storageDeployCommand) *storageDeployCommand) {
		t.Helper()
		r := newStorageRig(t, func(m *config.InstanceMetadata) {
			m.Storage = &config.Storage{Bucket: named, Provider: registerDataCloud(t, newDataCloud(writeName)), Location: m.Region,
				RecordedAt: time.Now().UTC().Truncate(time.Second)}
		})
		recordStorageTokens(t)
		// The mint itself, not the rig's stand-in: the test's own cloud
		// answers it.
		return r, func(c *storageDeployCommand) *storageDeployCommand { c.ensureStorage = mintStorage; return c }
	}
	made := func(t *testing.T, r *storageRig) {
		t.Helper()
		got, err := r.dir.LoadInstanceMetadata(writeName)
		if err != nil {
			t.Fatal(err)
		}
		if !storage.BucketCreated(got) || got.Storage.Bucket != named {
			t.Errorf("after the deploy the record holds %+v; want %s, created", got.Storage, named)
		}
	}

	t.Run("--plan, then --confirm", func(t *testing.T) {
		r, real := rig(t)
		doc := r.plan(t)
		bound := string(doc.Bound)
		for _, want := range []string{`"action":"` + plan.CloudCreateBucket + `"`, `"state":"` + plan.GrantMissing + `"`} {
			if strings.Count(bound, want) != 1 {
				t.Errorf("the plan holds %d of %s; want one:\n%s", strings.Count(bound, want), want, bound)
			}
		}
		env, _, errb := testEnvBoth(r.dir, output.ModeJSON)
		if err := real(r.cmd(t, "--confirm", doc.Digest)).Run(t.Context(), env, []string{writeName}); err != nil {
			t.Fatalf("storage deploy --confirm: %v\n%s", err, errb.String())
		}
		made(t, r)
	})
	t.Run("--yes", func(t *testing.T) {
		r, real := rig(t)
		env, _, errb := testEnvBoth(r.dir, output.ModeJSON)
		if err := real(r.cmd(t, "--yes")).Run(t.Context(), env, []string{writeName}); err != nil {
			t.Fatalf("storage deploy --yes: %v\n%s", err, errb.String())
		}
		made(t, r)
	})
}
