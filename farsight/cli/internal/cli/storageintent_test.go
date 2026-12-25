package cli

import (
	"fmt"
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

// What a storage read says of such a bucket has not moved: a reader that is
// not granted it is refused, with nothing sent. The notice that asks for
// 'reader grant' waits for a bucket that is there, since 'reader grant'
// passes over one that is only named.
func TestABucketOnlyNamedIsNeitherReadNorNoticed(t *testing.T) {
	named := func(t *testing.T, dir config.Dir) {
		t.Helper()
		m3b10cRecordEdit(t, dir, "prod", func(m *config.InstanceMetadata) {
			m.Storage.CreatedAt, m.Reader.Bucket = time.Time{}, ""
		})
	}
	for _, read := range m3b11aReads() {
		t.Run(read.name, func(t *testing.T) {
			r := newM3b11aReadRig(t, output.ModeHuman)
			named(t, r.dir)
			err := read.run(t, r.env, false)
			m3b9aRefused(t, read.name, err, fmt.Sprintf(msgReaderResourceUngranted, "prod", "gs://"+dataBucket, "run 'farcast reader grant prod'")+
				fmt.Sprintf(msgReadWithYes, "prod")+nothingSent)
			if got := r.tokens.Resolutions(); len(got) != 0 {
				t.Errorf("%s resolved %v; want nothing", read.name, got)
			}
			if got := r.cloud.sessions(); len(got) != 0 {
				t.Errorf("%s reached the bucket's factory %v", read.name, got)
			}
		})
	}
	for _, row := range []struct {
		name string
		edit func(t *testing.T, dir config.Dir)
		want string
	}{
		{"a bucket only named", named, ""},
		{"the same bucket, made", func(t *testing.T, dir config.Dir) { grantReaderOn(t, dir, "prod") },
			fmt.Sprintf(msgReaderBucketGrantDue, "prod", dataBucket, "run 'farcast reader grant prod'") + "\n"},
	} {
		t.Run("the notice; "+row.name, func(t *testing.T) {
			env, _, errb, dir, _ := newDataEnv(t, output.ModeHuman)
			row.edit(t, dir)
			meta, err := dir.LoadInstanceMetadata("prod")
			if err != nil {
				t.Fatal(err)
			}
			noteReaderBucketGrant(env, meta)
			if got := errb.String(); got != row.want {
				t.Errorf("the notice is %q; want %q", got, row.want)
			}
		})
	}
}
