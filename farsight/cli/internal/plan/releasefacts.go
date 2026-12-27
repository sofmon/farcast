package plan

// The facts of 'farcast release' (the install wizard's design, §5.11, its
// step W7): StoredDataFact and KeepersFact, and release's words for the
// cloud, teardown and erase facts, which it shares.

// The type words of release's own facts.
const (
	TypeStoredData = "stored_data"
	TypeKeepers    = "keepers"
)

// The cloud actions release alone makes: the instance's cluster, its image
// registry and its storage bucket, each deleted with all it holds.
const (
	CloudDeleteCluster    = "delete_cluster"
	CloudDeleteRepository = "delete_repository"
	CloudDeleteBucket     = "delete_bucket"
)

// ------------------------------------------------------------------ stored_data

// StoredDataFact is what a release found in the instance's storage bucket. It
// says whether the bucket holds data and never how much: a live instance
// writes, so a plan that bound a count could never be confirmed.
type StoredDataFact struct {
	Type string `json:"type"`
	// Bucket is the recorded bucket, or "" for a record that names none.
	Bucket string `json:"bucket"`
	// State is one of the Stored* constants.
	State string `json:"state"`
	// Reason is why the bucket was not counted, one of the Uncounted*
	// constants, and "" in every other state.
	Reason string `json:"reason"`
}

func (StoredDataFact) FactType() string { return TypeStoredData }

// What a release found in the bucket. Every state but StoredNone is the
// answer of the instance's reader, and StoredNotCounted says it gave none.
const (
	StoredNone       = "none"        // the record names no bucket
	StoredEmpty      = "empty"       // counted, and it holds nothing
	StoredHoldsData  = "holds_data"  // counted, and it holds objects
	StoredNotCounted = "not_counted" // Reason says why; the writer counts it before anything is deleted
	StoredGone       = "gone"        // the recorded bucket is no longer there
)

// Why a bucket was not counted. Neither ever blocks a release: a reader's
// state must not keep a cluster billing.
const (
	UncountedNotGranted   = "reader_not_granted" // no reader that may read the bucket
	UncountedReaderFailed = "reader_failed"      // its reader may read it, and its count failed
)

// ------------------------------------------------------------------ keepers

// KeepersFact is what a release does with the instance's keepers: the one on
// this machine, and the other devices the record names, which it cannot reach.
type KeepersFact struct {
	Type string `json:"type"`
	// Here is one of the Keeper* constants.
	Here string `json:"here"`
	// Elsewhere are the other devices, in the record's order.
	Elsewhere []KeeperDevice `json:"elsewhere"`
}

// KeeperDevice is a device that holds the instance's bundle. A revoked one is
// named too: a revocation does not reach the device.
type KeeperDevice struct {
	Device  string `json:"device"`
	Revoked bool   `json:"revoked"`
}

func (KeepersFact) FactType() string { return TypeKeepers }

// What becomes of a keeper on this machine.
const (
	KeeperWipe      = "wipe"      // its bundle and leaf key are wiped, its ledger kept
	KeeperKeep      = "keep"      // kept: a bucket release cannot find may hold data only its bundle opens
	KeeperUntouched = "untouched" // nothing proves that it is this instance's
	KeeperNone      = "none"      // no keeper is here
)

// ------------------------------------------------------------------ teardown, erase

// TeardownNotRecorded is a release's reason for no teardown block: the record
// names nothing a setup made in Google. A release's teardown fact never
// carries the block, only its SHA-256: a block pasted before the deletes
// removes the account that deletes the billing cluster. release prints it
// once every cloud delete has returned.
const TeardownNotRecorded = "not_recorded"

// What a release erases from this machine, beside EraseReaderKeys,
// EraseWriterKeys and EraseGoogleMadeKey, in this order after them. Its erase
// fact has no state: that is a pending install's.
const (
	EraseUploadedReaderKey = "uploaded_reader_key" // reader.key, and a rotation's next one
	EraseStorageKeys       = "storage_keys"        // the storage keyring, which alone opens the instance's stored data
	EraseTunnelKeys        = "tunnel_keys"         // the instance's certificate authority and this machine's tunnel keys
	EraseAccountKeys       = "account_keys"        // the keys of the account at the certificate authority
	EraseKeeperBundle      = "keeper_bundle"       // this machine's keeper's bundle and leaf key
	EraseInstanceRecord    = "instance_record"     // the instance's record, always the last
)
