package storage

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
)

// ADR 0024 M3b.13, fix round 2 (K-1, the operator's decision of
// 2026-12-18, "Re-check on disk"): a release that stopped after it saved
// the cloud_deleted mark leaves the record at deleting, and its finish
// removes the record with no cloud call. Open reads the record from disk
// at the point of creation, and a mint of a record at deleting, marked or
// not, is ErrReleasing, before this machine's keyring is stat'ed or
// created, the provider opened or anything ensured. An open with no mint,
// release's own among them, opens as before. No failure message here quotes
// a path.

// m3b13fix2Deleting puts prod's record on disk at status, marked
// cloud_deleted when marked.
func m3b13fix2Deleting(t *testing.T, dir config.Dir, status string, marked bool) {
	t.Helper()
	if _, err := dir.UpdateInstanceMetadata("prod", func(m *config.InstanceMetadata) error {
		m.Status, m.CloudDeleted = status, marked
		return nil
	}); err != nil {
		t.Fatalf("the record could not be updated: %s", pathless(err))
	}
}

// m3b13fix2MarkName names a row's record.
func m3b13fix2MarkName(marked bool) string {
	if marked {
		return "marked cloud_deleted"
	}
	return "not marked"
}

// A mint of a record at deleting, marked and not, is ErrReleasing itself,
// whose text names no value, and nothing else happens: on a created bucket
// with a keyring here, on a record that names no bucket with none here,
// whose mint would make the keyring and then the bucket, and on a created
// bucket whose keyring's directory cannot be searched, so a stat of the
// keyring would fail in its own words. The provider's factory is handed
// no Config, nothing is ensured or validated, no keys.yaml is made, the
// record's bytes are as they were and the record is the one file read.
func TestOpenRefusesAMintOfARecordAtDeleting(t *testing.T) {
	created := func() *config.Storage { return ensuredBucket("farcast-prod-0badc0de", "") }
	for _, marked := range []bool{true, false} {
		for _, row := range []struct {
			name         string
			store        func() *config.Storage
			keyring      bool
			unsearchable bool
		}{
			{"a created bucket, a keyring here", created, true, false},
			{"no bucket recorded, no keyring here", func() *config.Storage { return nil }, false, false},
			{"a created bucket, the keyring's directory unsearchable", created, false, true},
		} {
			t.Run(m3b13fix2MarkName(marked)+" "+row.name, func(t *testing.T) {
				if row.unsearchable && os.Geteuid() == 0 {
					t.Skip("root searches a directory of mode 000, so a stat would not fail")
				}
				r := newM3b10xRig(t, row.store())
				if row.keyring {
					mintKeyring(t, r.dir, "prod")
				}
				if row.unsearchable {
					ds := filepath.Dir(r.dir.InstanceKeyringPath("prod"))
					if err := os.MkdirAll(ds, 0o700); err != nil {
						t.Fatal("the datasphere directory could not be made")
					}
					if err := os.Chmod(ds, 0); err != nil {
						t.Fatal("the datasphere directory could not be made unsearchable")
					}
					t.Cleanup(func() { _ = os.Chmod(ds, 0o700) })
				}
				m3b13fix2Deleting(t, r.dir, config.InstanceDeleting, marked)
				before := r.recordBytes(t)
				var keys []byte
				if !row.unsearchable {
					keys = r.keyring(t)
				}
				reads := observeReads(t)
				session, err := r.open(context.Background(), m3b10xMint)
				if session != nil || err != ErrReleasing {
					t.Errorf("the mint = %t, %q; want ErrReleasing itself", session != nil, pathless(err))
				}
				if err != nil && strings.Contains(err.Error(), "prod") {
					t.Error("the refusal names the instance; ErrReleasing names no value")
				}
				if len(r.heldAtConfig) != 0 || len(r.p.ensured) != 0 || len(r.p.validated) != 0 {
					t.Errorf("the provider was handed %d Configs, ensured %d and validated %d; want none",
						len(r.heldAtConfig), len(r.p.ensured), len(r.p.validated))
				}
				if !row.unsearchable && !bytes.Equal(r.keyring(t), keys) {
					t.Error("the keyring changed, or a keys.yaml was made")
				}
				if !bytes.Equal(r.recordBytes(t), before) {
					t.Error("the record changed")
				}
				for _, p := range reads() {
					if p != r.record {
						rel, _ := filepath.Rel(string(r.dir), p)
						t.Errorf("it read %s, beyond the record", rel)
					}
				}
			})
		}
	}
}

// Without a mint the same record at deleting, marked and not, opens as
// before: the writer and a read, each with the keyring, and the writer
// without it, as release opens its bucket, hand the factory one Config and
// validate once, ensure nothing and leave the record as it was; with the
// keyring a session carries its Store. A mint of the same record at every
// other status a release does not leave (running, error) ensures the
// bucket, as before.
func TestOpenWithoutAMintIsNotRefusedAtDeleting(t *testing.T) {
	for _, marked := range []bool{true, false} {
		for _, row := range []struct {
			name string
			opt  Options
		}{
			{"the writer", Options{Role: RoleWriter}},
			{"a read", Options{Role: RoleRead}},
			{"the writer without the keyring", Options{Role: RoleWriter, WithoutKeyring: true}},
		} {
			t.Run(m3b13fix2MarkName(marked)+" "+row.name, func(t *testing.T) {
				r := newM3b10xRig(t, ensuredBucket("farcast-prod-0badc0de", ""))
				mintKeyring(t, r.dir, "prod")
				m3b13fix2Deleting(t, r.dir, config.InstanceDeleting, marked)
				before := r.recordBytes(t)
				session, err := r.open(context.Background(), row.opt)
				if err != nil {
					t.Fatalf("%s at deleting = %s; want a session", row.name, pathless(err))
				}
				if (session.Store != nil) == row.opt.WithoutKeyring {
					t.Errorf("%s: Store %t; want one exactly when the keyring is asked for", row.name, session.Store != nil)
				}
				if session.KeyringMinted || session.BucketCreated {
					t.Errorf("%s: keyring minted %t, bucket created %t; want nothing new", row.name, session.KeyringMinted, session.BucketCreated)
				}
				if len(r.heldAtConfig) != 1 || len(r.p.validated) != 1 || len(r.p.ensured) != 0 {
					t.Errorf("%s handed the provider %d Configs, validated %d and ensured %d; want one, one, none",
						row.name, len(r.heldAtConfig), len(r.p.validated), len(r.p.ensured))
				}
				if !bytes.Equal(r.recordBytes(t), before) {
					t.Errorf("%s changed the record", row.name)
				}
			})
		}
	}
	for _, status := range []string{config.InstanceRunning, config.InstanceError} {
		t.Run("a mint at "+status, func(t *testing.T) {
			r := newM3b10xRig(t, ensuredBucket("farcast-prod-0badc0de", ""))
			mintKeyring(t, r.dir, "prod")
			m3b13fix2Deleting(t, r.dir, status, false)
			session, err := r.open(context.Background(), m3b10xMint)
			if err != nil {
				t.Fatalf("a mint at %s = %s; want a session", status, pathless(err))
			}
			if errors.Is(err, ErrReleasing) || session.Store == nil || len(r.p.ensured) != 1 {
				t.Errorf("a mint at %s: Store %t, ensured %d; want a Store and one ensure", status, session.Store != nil, len(r.p.ensured))
			}
		})
	}
}
