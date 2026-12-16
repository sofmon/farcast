package config

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// ADR 0024 M3b.11, builder A, test 18: the reader's record carries the
// registry and the bucket 'reader grant' granted it, through a save and a
// load, each under its own key, and a reader granted neither writes
// neither key, so a record with no grant reads as it did before M3b.11.
func TestReaderRecordsItsResourceGrants(t *testing.T) {
	granted := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	const (
		repository = "us-central1-docker.pkg.dev/proj-1/farcast-atlas"
		bucket     = "farcast-atlas-5f3a9c21"
	)
	for _, row := range []struct {
		name               string
		repository, bucket string
	}{
		{"both granted", repository, bucket},
		{"the registry alone", repository, ""},
		{"the bucket alone", "", bucket},
		{"neither", "", ""},
	} {
		t.Run(row.name, func(t *testing.T) {
			d := readerDir(t)
			path := filepath.Join(d.InstancePath("atlas"), "metadata.yaml")
			want := Reader{
				Email: "farcast-reader-0123abcd@proj-1.iam.gserviceaccount.com", KeyID: "c7b74879da78e4cdcbe7e1bf5e129375c0bfa8d0",
				GrantedAt: granted, Scope: "metered", Repository: row.repository, Bucket: row.bucket,
			}
			if err := d.SaveInstanceMetadata("atlas", &InstanceMetadata{Name: "atlas", Project: "proj-1", Reader: &want}); err != nil {
				t.Fatal(err)
			}
			got, err := d.LoadInstanceMetadata("atlas")
			if err != nil {
				t.Fatal(err)
			}
			if got.Reader == nil || got.Reader.Repository != want.Repository || got.Reader.Bucket != want.Bucket ||
				!got.Reader.GrantedAt.Equal(want.GrantedAt) || got.Reader.Email != want.Email {
				t.Errorf("the reader read back is %+v; want %+v", got.Reader, want)
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			for key, value := range map[string]string{"repository:": row.repository, "bucket:": row.bucket} {
				if present := bytes.Contains(raw, []byte(key)); present != (value != "") {
					t.Errorf("the record holds %s %t; want %t", key, present, value != "")
				}
			}
		})
	}
}
