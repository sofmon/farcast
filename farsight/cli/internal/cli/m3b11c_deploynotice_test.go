package cli

import (
	"fmt"
	"strings"
	"testing"
	"time"

	dsdeploy "github.com/sofmon/farcast/datasphere/deploy"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
)

// ADR 0024 M3b.11, builder C, test 13 (E3): storage deploy grants the
// instance's reader nothing at Google, in any mode, and says so. After a
// deploy whose bucket a verified reader is not recorded on, it prints on
// stderr that the reader is not yet granted the bucket, naming 'reader
// grant' and no email (msgReaderBucketGrantDue); it prints nothing of it
// in a plan, nothing for a reader granted the bucket, and nothing for a
// reader not yet verified. storage cp's upload and secret set, after a
// session that created the bucket, are builder A's
// TestM3b11UploadAndSecretSetNoteTheReadersBucketGrant. No failure message
// here quotes a path, an email, a key or a drawn ID.
func TestM3b11StorageDeployLeavesTheReadersGrantToReaderGrant(t *testing.T) {
	type mode struct {
		name string
		// first is a first deploy, whose storage the deploy mints.
		first bool
		run   func(t *testing.T, r *storageRig) (stdout, stderr string, err error)
		// deploys: the run deploys the keyholder, so it may print the
		// notice; a plan never does.
		deploys bool
		// yes: the run is --yes's, which reads no cluster as the reader.
		yes bool
	}
	modes := []mode{
		{"--yes", false, func(t *testing.T, r *storageRig) (string, string, error) { return r.run(t, "--yes") }, true, true},
		{"a terminal answering yes", false, func(t *testing.T, r *storageRig) (string, string, error) { return r.ask(t, "y\n") }, true, false},
		{"--plan", false, func(t *testing.T, r *storageRig) (string, string, error) { return r.run(t, "--plan") }, false, false},
		{"--confirm", false, func(t *testing.T, r *storageRig) (string, string, error) {
			doc := r.plan(t)
			return r.run(t, "--confirm", doc.Digest)
		}, true, false},
		{"a first deploy under --yes", true, func(t *testing.T, r *storageRig) (string, string, error) { return r.run(t, "--yes") }, true, true},
		{"a first deploy in a terminal answering yes", true, func(t *testing.T, r *storageRig) (string, string, error) {
			return r.ask(t, "y\n")
		}, true, false},
	}
	type state struct {
		name string
		edit func(m *config.InstanceMetadata)
		// says: a deploy prints the notice.
		says bool
		// yesOnly: only --yes runs on it; every other mode reads the
		// cluster as the reader first, which refuses a reader not verified
		// (N1's gate), before anything is deployed.
		yesOnly bool
	}
	states := []state{
		{"a verified reader not granted the bucket", func(m *config.InstanceMetadata) { m.Reader.Bucket = "" }, true, false},
		{"a verified reader granted another bucket", func(m *config.InstanceMetadata) { m.Reader.Bucket = "farcast-atlas-ffffffff" }, true, false},
		{"a verified reader granted the bucket", nil, false, false},
		{"a reader not yet verified", func(m *config.InstanceMetadata) {
			m.Reader.GrantedAt, m.Reader.Scope, m.Reader.Bucket = time.Time{}, "", ""
		}, false, true},
	}
	for _, md := range modes {
		for _, st := range states {
			if st.yesOnly && !md.yes {
				continue
			}
			t.Run(md.name+"; "+st.name, func(t *testing.T) {
				var r *storageRig
				var email string
				r = newStorageRig(t, func(m *config.InstanceMetadata) {
					email = m.Reader.Email
					if st.edit != nil {
						st.edit(m)
					}
					if md.first {
						m.Storage = nil
					}
				})
				if md.first {
					delete(r.accounts, dsdeploy.DefaultName)
					r.mintsBucket(func(m *config.InstanceMetadata) {
						// The reader's record stays as the state left it: a
						// granted reader's bucket is the new one.
						if st.edit == nil && m.Reader != nil {
							m.Reader.Bucket = m.Storage.Bucket
						}
					})
				}
				stdout, stderr, err := md.run(t, r)
				if err != nil {
					t.Fatalf("storage deploy: %s\n%s", m3b9dSaid(err), printable(stderr))
				}
				meta, err := r.dir.LoadInstanceMetadata(writeName)
				if err != nil || meta.Storage == nil {
					t.Fatal("the instance's record did not load, or names no bucket")
				}
				note := fmt.Sprintf(msgReaderBucketGrantDue, writeName, meta.Storage.Bucket, "run 'farcast reader grant "+writeName+"'") + "\n"
				want := 0
				if md.deploys && st.says {
					want = 1
				}
				if got := strings.Count(stderr, note); got != want {
					t.Errorf("storage deploy printed the reader's bucket notice %d times; want %d:\n%s", got, want, printable(stderr))
				}
				if strings.Contains(stdout, "is not yet granted gs://") {
					t.Error("storage deploy's output, a plan's included, holds the reader's bucket notice")
				}
				if email == "" || strings.Contains(stdout+stderr, email) {
					t.Error("storage deploy named the reader's email, or the fixture has none")
				}
				if len(r.fp.roleGrants)+len(r.fp.readableRefs) != 0 || r.bg.memberSets != 0 {
					t.Errorf("storage deploy granted the reader at Google: %d registry grants, %d registry probes, %d bucket grants",
						len(r.fp.roleGrants), len(r.fp.readableRefs), r.bg.memberSets)
				}
			})
		}
	}
}
