package cli

import (
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
)

// ADR 0024 M3b.11, builder A, test 18 (the cli's half; config's round-trip
// is config's TestReaderRecordsItsResourceGrants): withdrawReaderGrant
// clears the registry and the bucket the record shows granted to the reader,
// with GrantedAt and Scope, and keeps the reader's email and key ID; and
// 'reader init', on an instance whose record holds no reader, records one
// granted neither.
func TestReaderRecordsItsResourceGrants(t *testing.T) {
	t.Run("withdrawReaderGrant clears them", func(t *testing.T) {
		_, _, _, dir, _ := newDataEnv(t, output.ModeHuman)
		grantReaderOn(t, dir, "prod", resourceRepository, resourceBucket)
		m3b10cRecordEdit(t, dir, "prod", func(m *config.InstanceMetadata) {
			m.Reader.Repository = "us-central1-docker.pkg.dev/proj-1/farcast-prod"
		})
		if err := withdrawReaderGrant(dir, "prod"); err != nil {
			t.Fatalf("withdrawReaderGrant: %s", m3b9dSaid(err))
		}
		meta, err := dir.LoadInstanceMetadata("prod")
		if err != nil {
			stepFailed(t, "dir.LoadInstanceMetadata", err)
		}
		switch r := meta.Reader; {
		case r == nil:
			t.Fatal("withdrawReaderGrant removed the reader")
		case r.Repository != "" || r.Bucket != "" || !r.GrantedAt.IsZero() || r.Scope != "":
			t.Errorf("withdrawReaderGrant left repository %t, bucket %t, granted %t, scope %q",
				r.Repository != "", r.Bucket != "", !r.GrantedAt.IsZero(), r.Scope)
		case r.Email != readerEmail("prod", meta.Project) || r.KeyID != readerTestKeyID:
			t.Error("withdrawReaderGrant changed the reader's email or key ID")
		}
	})

	t.Run("reader init records a reader granted neither", func(t *testing.T) {
		dir, _ := installedRoutes(t, "atlas", testRoutes{})
		if _, errOut, code := farcastIn(t, dir, "reader", "init", "atlas"); code != 0 {
			t.Fatalf("reader init: exit %d: %s", code, printable(errOut))
		}
		meta, err := dir.LoadInstanceMetadata("atlas")
		if err != nil {
			stepFailed(t, "dir.LoadInstanceMetadata", err)
		}
		if meta.Reader == nil || meta.Reader.Repository != "" || meta.Reader.Bucket != "" {
			t.Errorf("reader init recorded a reader %t; want one granted neither the registry nor the bucket", meta.Reader != nil)
		}
	})
}
