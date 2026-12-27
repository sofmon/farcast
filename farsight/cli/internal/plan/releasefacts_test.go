package plan

import (
	"strings"
	"testing"
)

// TestReleaseFactsEncodeAsTheirWords pins the bytes of the facts release's
// plan binds (the install wizard's design, §5.11): its two fact types, its
// cloud actions, its reason for no block, and what it erases, as their
// constants spell them.
func TestReleaseFactsEncodeAsTheirWords(t *testing.T) {
	got, err := Canonical(atlasBound(
		CloudFact{Type: TypeCloud, Service: CloudContainer, Action: CloudDeleteCluster, Target: "farcast-atlas"},
		CloudFact{Type: TypeCloud, Service: CloudArtifactRegistry, Action: CloudDeleteRepository, Target: "prefix"},
		CloudFact{Type: TypeCloud, Service: CloudStorage, Action: CloudDeleteBucket, Target: "gs://b"},
		StoredDataFact{Type: TypeStoredData, State: StoredNone},
		StoredDataFact{Type: TypeStoredData, Bucket: "b", State: StoredEmpty},
		StoredDataFact{Type: TypeStoredData, Bucket: "b", State: StoredHoldsData},
		StoredDataFact{Type: TypeStoredData, Bucket: "b", State: StoredGone},
		StoredDataFact{Type: TypeStoredData, Bucket: "b", State: StoredNotCounted, Reason: UncountedNotGranted},
		StoredDataFact{Type: TypeStoredData, Bucket: "b", State: StoredNotCounted, Reason: UncountedReaderFailed},
		KeepersFact{Type: TypeKeepers, Here: KeeperWipe, Elsewhere: []KeeperDevice{{Device: "nas"}, {Device: "old", Revoked: true}}},
		KeepersFact{Type: TypeKeepers, Here: KeeperKeep},
		KeepersFact{Type: TypeKeepers, Here: KeeperUntouched},
		KeepersFact{Type: TypeKeepers, Here: KeeperNone},
		TeardownFact{Type: TypeTeardown, None: TeardownNotRecorded, ProjectOrigin: "given"},
		EraseFact{Type: TypeErase, Items: []string{EraseReaderKeys, EraseWriterKeys, EraseGoogleMadeKey,
			EraseUploadedReaderKey, EraseStorageKeys, EraseTunnelKeys, EraseAccountKeys, EraseKeeperBundle, EraseInstanceRecord}},
	))
	if err != nil {
		t.Fatalf("Canonical: %v", err)
	}
	want := `"facts":[{"type":"cloud","service":"container","action":"delete_cluster","target":"farcast-atlas"},` +
		`{"type":"cloud","service":"artifactregistry","action":"delete_repository","target":"prefix"},` +
		`{"type":"cloud","service":"storage","action":"delete_bucket","target":"gs://b"},` +
		`{"type":"stored_data","bucket":"","state":"none","reason":""},` +
		`{"type":"stored_data","bucket":"b","state":"empty","reason":""},` +
		`{"type":"stored_data","bucket":"b","state":"holds_data","reason":""},` +
		`{"type":"stored_data","bucket":"b","state":"gone","reason":""},` +
		`{"type":"stored_data","bucket":"b","state":"not_counted","reason":"reader_not_granted"},` +
		`{"type":"stored_data","bucket":"b","state":"not_counted","reason":"reader_failed"},` +
		`{"type":"keepers","here":"wipe","elsewhere":[{"device":"nas","revoked":false},{"device":"old","revoked":true}]},` +
		`{"type":"keepers","here":"keep","elsewhere":[]},` +
		`{"type":"keepers","here":"untouched","elsewhere":[]},` +
		`{"type":"keepers","here":"none","elsewhere":[]},` +
		`{"type":"teardown","sha256":"","block":"","partial":false,"none":"not_recorded","project_origin":"given"},` +
		`{"type":"erase","state":"","items":["reader_keys","writer_keys","google_made_key","uploaded_reader_key",` +
		`"storage_keys","tunnel_keys","account_keys","keeper_bundle","instance_record"]}]`
	if !strings.Contains(string(got), want) {
		t.Errorf("Canonical:\n got %s\nwant it to hold %s", got, want)
	}
}
