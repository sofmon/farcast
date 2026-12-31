package config

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/goccy/go-yaml"
)

// ErrMetadataConflict is returned when metadata.yaml changed on disk between
// the moment a command read it and the moment it tried to write it back.
//
// It exists because this file is an instance's only local record — the bucket
// holding its data, the carrier's endpoint, the keyring generation, the image
// registry. Every command used to read it whole, mutate a field and write the
// whole thing back, so two commands overlapping meant the slower one silently
// erased whatever the faster one had recorded. That was observed on the Phase
// 4.4 walk: `farcast toolchain` recorded a mirrored builder and fetcher while
// `farcast connect` was still finishing, and connect's write — from a copy
// loaded before toolchain ran — dropped the record entirely. There is no
// second copy of this file, and a dropped `storage.bucket` is the name of a
// bucket that keeps billing after nothing remembers it.
//
// Refusing is the point. The command that would have overwritten stops and
// says so, rather than reporting success over a loss nobody can see.
var ErrMetadataConflict = errors.New("instance metadata changed on disk since it was read")

// ErrNoInstanceRecord marks a metadata read that found no record at all: no
// instance by that name on this machine. The error that carries it reads
// exactly as the underlying file error did, and still matches fs.ErrNotExist.
var ErrNoInstanceRecord = errors.New("no instance record on this machine")

// recordMissing is a missing metadata.yaml, marked as ErrNoInstanceRecord.
type recordMissing struct{ err error }

func (e *recordMissing) Error() string   { return e.err.Error() }
func (e *recordMissing) Unwrap() []error { return []error{e.err, ErrNoInstanceRecord} }

// readObserver, when set, is told the path of every file this package reads.
var readObserver atomic.Pointer[func(path string)]

// ObserveReads tells f the path of every file this package reads from now on,
// until stop is called. It exists so a test can show what a command never
// opened — the CA key and the storage keyring above all — rather than infer
// it from the command succeeding.
func ObserveReads(f func(path string)) (stop func()) {
	readObserver.Store(&f)
	return func() { readObserver.Store(nil) }
}

// readFile is os.ReadFile, told to the observer first.
func readFile(path string) ([]byte, error) {
	if f := readObserver.Load(); f != nil {
		(*f)(path)
	}
	return os.ReadFile(path)
}

const (
	instancesSubdir = "instances"
	// keepersSubdir holds what this device needs to act as a keeper. It sits
	// beside instances rather than inside one: keeping an instance is a role a
	// device plays, and a keeper device is usually not the machine that holds
	// that instance's keyring.
	keepersSubdir   = "keepers"
	metadataFile    = "metadata.yaml"
	credentialsFile = "credentials.yaml"
	fatlineSubdir   = "fatline"
	// datasphereSubdir holds the instance's storage keyring. It sits beside
	// the FatLine material because the two are the instance's crown jewels and
	// the operator's backup gesture — copy the instance directory offline —
	// has to cover both in one motion.
	datasphereSubdir = "datasphere"
	keyringFile      = "keys.yaml"
)

// Data-plane mTLS material file names (under <instance>/fatline/). The CA
// private key (ca.key) is the crown jewel: it stays here and is never shipped
// to the cluster.
const (
	caCertFile     = "ca.crt"
	caKeyFile      = "ca.key"
	clientCertFile = "client.crt"
	clientKeyFile  = "client.key"
	serverCertFile = "server.crt"
	serverKeyFile  = "server.key"
)

// Instance lifecycle states recorded in metadata.yaml.
const (
	InstanceProvisioning = "provisioning"
	InstanceRunning      = "running"
	InstanceUnreachable  = "unreachable"
	InstanceDeleting     = "deleting"
	InstanceError        = "error"
)

// CloudLoggingSystem is InstanceMetadata.CloudLogging for a cluster that
// read back as sending the provider's logging its system logs only (ADR 0019).
const CloudLoggingSystem = "system"

// CostLimit is the mandatory spend ceiling captured at install. For phase 1.3
// it is a monthly USD amount; enforcement is TechnoCore's job (4.1).
type CostLimit struct {
	Amount   float64 `yaml:"amount"`
	Currency string  `yaml:"currency"`
	Period   string  `yaml:"period"`
}

// Carrier records how the operator's tunnel reaches FatLine's data plane,
// bound by `farcast connect` (2.3, ADR 0005). Type is e.g. "nlb".
type Carrier struct {
	Type       string `yaml:"type"`
	Endpoint   string `yaml:"endpoint"`    // host:port the tunnel client dials
	ServerName string `yaml:"server_name"` // pinned TLS server identity (SAN)
}

// Registry records the instance-owned container image registry (ADR 0007) and
// what was last deployed out of it. The instance owning its registry is what
// keeps a third party out of the runtime path: every image the cluster runs was
// built on the operator's machine, from Git, and pushed here.
//
// Nothing secret lives in this record — the push credential is minted in-process
// per command and never stored (that is the whole point of ADR 0007 decision 5).
// Prefix is what every image reference is derived from; Puller is kept so the
// grant that lets the cluster pull is auditable from local state alone, without
// opening a cloud console.
type Registry struct {
	Prefix     string `yaml:"prefix,omitempty"`     // image-path prefix, e.g. us-central1-docker.pkg.dev/proj/farcast-prod
	Repository string `yaml:"repository,omitempty"` // the cloud repository's own name, e.g. farcast-prod
	Location   string `yaml:"location,omitempty"`   // region the repository lives in
	Puller     string `yaml:"puller,omitempty"`     // principal granted pull access on it

	// FatLineDigest is the digest-pinned reference (host/repo@sha256:…) the
	// cluster was last told to run. Deploys pin digests rather than tags, so
	// this records exactly what is running — a tag could be rewritten under it.
	FatLineDigest string `yaml:"fatline_digest,omitempty"`
}

// Storage records the instance's DataSphere bucket (phase 3.3).
//
// It is a pointer so metadata written before instances had storage still
// loads; such an instance converges the next time a storage command runs,
// which mints a name, records it here, and only then creates the bucket.
//
// Bucket carries 32 bits of randomness that exist NOWHERE else once minted,
// and the name is deliberately not derivable from the instance name — its
// instance segment may have been truncated to fit the cloud's length cap. That
// is why this record is written BEFORE the call that creates the bucket: a
// record with no bucket behind it is converged by the next ensure, while a
// bucket with no record is billable storage nobody is watching, under a name
// nobody can reconstruct.
//
// Nothing secret lives here. The keyring is a separate 0600 file in the
// instance directory, and it is the file whose loss is the permanent loss of
// everything the bucket holds.
type Storage struct {
	Bucket   string `yaml:"bucket"`
	Location string `yaml:"location,omitempty"`

	// Provider is the STORAGE provider ("gcs"), a different registry from
	// InstanceMetadata.Provider, the compute provider ("gke"). It is recorded
	// rather than re-derived so a later change to the compute-to-storage
	// default table cannot silently repoint an existing instance at a
	// different cloud's storage.
	Provider string `yaml:"provider,omitempty"`

	// RecordedAt is when the name was minted and written — before any create
	// call. CreatedAt is when the bucket was first confirmed to exist.
	//
	// The two differ exactly in the window the ordering exists to survive, and
	// the distinction is load-bearing beyond bookkeeping: while CreatedAt is
	// empty the recorded name is only an intent, so a name conflict may safely
	// be resolved by minting another. Once CreatedAt is set the name has held
	// real data, and minting past a conflict would abandon it.
	RecordedAt time.Time `yaml:"recorded_at,omitempty"`
	CreatedAt  time.Time `yaml:"created_at,omitempty"`
}

// Keyholder records the in-cluster DataSphere keyholder.
//
// Nothing secret lives here either. The scope's key material is in the keyring
// beside it; this block records only what was deployed and how far the seal
// state has advanced, so an operator can tell what SHOULD be running from what
// the cluster reports is running.
type Keyholder struct {
	// Deployed records that a keyholder may exist and must be torn down; it is
	// written before the apply. Applied records that the apply succeeded, and
	// is false again from a redeploy's record until its own apply, as the
	// kernel's two are.
	Deployed bool   `yaml:"deployed,omitempty"`
	Applied  bool   `yaml:"applied,omitempty"`
	Image    string `yaml:"image,omitempty"` // digest-pinned
	Replicas int    `yaml:"replicas,omitempty"`

	// Scope and ScopePrefix name the slice of storage the keyholder serves.
	// They are recorded before the scope's keys are ever pushed: material
	// handed to a cluster and not written down here is material whose data
	// nobody can find again.
	Scope       string `yaml:"scope,omitempty"`
	ScopePrefix string `yaml:"scope_prefix,omitempty"`

	// Generation is the highest bundle generation this machine has pushed. A
	// keyholder refuses anything older, so this is what an operator compares
	// against when a replica reports an unexpected number.
	Generation uint64 `yaml:"generation,omitempty"`

	RecordedAt time.Time `yaml:"recorded_at,omitempty"`
}

// Keeper records one enrolled keeper device, from the operator's side.
//
// Nothing secret is here: the device's leaf went to the device, and its private
// key was never on this machine (ADR 0020 decision 3: the device made it, and
// sent a request for it). What this records is the fleet
// — who is enrolled, since when, and until when their credential is valid —
// because a fleet nobody wrote down cannot be audited or revoked.
type Keeper struct {
	Device     string    `yaml:"device"`
	EnrolledAt time.Time `yaml:"enrolled_at"`
	// Expires is the leaf's own NotAfter. It is the fleet's only automatic
	// revocation, so it is recorded where an operator will see it before it
	// arrives rather than after a keeper has silently stopped keeping.
	Expires    time.Time `yaml:"expires,omitzero"`
	Generation uint64    `yaml:"generation,omitempty"`
	Budget     int       `yaml:"budget,omitempty"`
	// Window is the period Budget counts over. Budgets add across the fleet
	// (ADR 0008 finding 6), and a sum is only meaningful within one window,
	// so the window is recorded beside the budget. Zero on a record written
	// before 2026-11-09, which status reports as unrecorded.
	Window time.Duration `yaml:"window,omitempty"`
	// Revoked marks a device the operator has withdrawn. The row stays, so an
	// audit of old ledger entries can still attribute them.
	Revoked   bool      `yaml:"revoked,omitempty"`
	RevokedAt time.Time `yaml:"revoked_at,omitzero"`
	// LeafTokens are the opaque tokens (identity.LeafToken, v2: over the
	// leaf's signed body, ADR 0020 decision 4) of every leaf this machine
	// issued to the device, oldest first. Shrike's tunnel table
	// attributes a stream by token and only this list turns one back into a
	// device name, on this machine. Every leaf is kept, not just the newest:
	// an older leaf stays valid in the cluster until its NotAfter, after a
	// re-enrolment or a revocation, and those are the streams an operator
	// most needs named. Empty on a device enrolled before 2026-11-10, which
	// the report shows as not enrolled from this machine until re-enrolled.
	LeafTokens []string `yaml:"leaf_tokens,omitempty"`
	// KeySHA256 are the SPKI fingerprints (identity.KeyFingerprint) of every
	// key this machine certified for the device, oldest first. Enroll refuses
	// a key recorded under another device or instance, or on a revoked
	// device, and re-issues only to the device's newest key (ADR 0020
	// decision 3: a key is never reused across devices, instances or a
	// revoke).
	KeySHA256 []string `yaml:"key_sha256,omitempty"`
	// RevokedKeySHA256 is every fingerprint this device held when it was
	// revoked, copied here by 'keeper revoke' and never cleared. Re-enrolment
	// clears Revoked, deliberately; this list is what stops it readmitting a
	// key certified before the revoke.
	RevokedKeySHA256 []string `yaml:"revoked_key_sha256,omitempty"`
}

// Kernel records the in-cluster TechnoCore.
//
// Nothing secret lives here. It exists for the same reason the Keyholder block
// does: a workload running in a cluster that local state does not know about
// is one nobody will think to tear down — and for the kernel there is a second
// reason, which is that its cost limit is the one the cluster is enforcing.
// When the recorded limit and the instance's limit diverge, the cluster is
// still acting on the old one until it is redeployed.
type Kernel struct {
	// Deployed records that a kernel may exist and must be torn down; it is
	// written before the apply, like every billable thing this CLI creates.
	// Applied records that the apply succeeded — what 'farcast run' and
	// 'farcast build' require before they spend anything.
	Deployed bool   `yaml:"deployed,omitempty"`
	Applied  bool   `yaml:"applied,omitempty"`
	Image    string `yaml:"image,omitempty"` // digest-pinned
	Replicas int    `yaml:"replicas,omitempty"`

	// Namespaces is what the deployed kernel meters and may act in. It is
	// recorded because the RoleBindings that grant it were rendered from this
	// list: a namespace added later is one the kernel cannot see until the
	// next deploy.
	Namespaces []string `yaml:"namespaces,omitempty"`

	// Limit is the cost limit the deployed kernel is enforcing, which is not
	// necessarily the instance's current limit.
	Limit    float64 `yaml:"limit,omitempty"`
	Currency string  `yaml:"currency,omitempty"`
	Period   string  `yaml:"period,omitempty"`

	// Confirmations are the provider figures this machine has pushed into the
	// instance, kept locally because the operator's machine is the author.
	// The kernel is granted read-only access to them in the cluster, so this
	// record — not the cluster's copy — is what a later push appends to.
	Confirmations []KernelConfirmation `yaml:"confirmations,omitempty"`

	// Adapt, Interval and AdaptCooldown are what the kernel was deployed
	// with, so a redeploy that does not name them keeps them. Zero durations
	// are the kernel's defaults.
	Adapt         bool          `yaml:"adapt,omitempty"`
	Interval      time.Duration `yaml:"interval,omitempty"`
	AdaptCooldown time.Duration `yaml:"adapt_cooldown,omitempty"`

	RecordedAt time.Time `yaml:"recorded_at,omitempty"`
}

// KernelConfirmation is one closed window's confirmed cost, as pushed.
//
// Nothing secret is here either: the provider computed every number in it
// before FarCast did.
type KernelConfirmation struct {
	Start time.Time `yaml:"start"`
	End   time.Time `yaml:"end"`
	USD   float64   `yaml:"usd"`
	AsOf  time.Time `yaml:"as_of,omitempty"`

	// PublicUSD is the part of USD that is for data strangers sent to the
	// public address (ADR 0026 decision 10). It counts in the total and never
	// toward stopping an application.
	PublicUSD float64 `yaml:"public_usd,omitempty"`
	// EnteredAt is when the figure was entered, by the clock of the machine it
	// was entered on. The same days entered again later replace this entry.
	// Zero in an entry from before ADR 0026, which is older than any other.
	EnteredAt time.Time `yaml:"entered_at,omitzero"`
}

// SystemImage is where one of FarCast's own components' deployed image came
// from (ADR 0023 decision 4). It is valid only while Image equals the
// component's deploy record: Registry.FatLineDigest for fatline, Kernel.Image
// for technocore and Keyholder.Image for datasphered. Shrike has no deploy
// record of its own, so this is its only one.
//
// Nothing secret lives here. Source is a local path, in a local 0600 file, and
// never leaves this machine.
type SystemImage struct {
	Image   string    `yaml:"image"`             // digest-pinned reference
	Origin  string    `yaml:"origin"`            // OriginEmbedded, OriginOperator, OriginDevelopment or OriginNamed
	Go      string    `yaml:"go,omitempty"`      // Go release that compiled it; "" for named
	Farcast string    `yaml:"farcast,omitempty"` // version of the farcast that pushed, built or named it
	BuiltAt time.Time `yaml:"built_at,omitzero"` // operator and development builds only
	Source  string    `yaml:"source,omitempty"`  // absolute checkout path; operator and development builds only
}

// The origins a SystemImage can record.
const (
	// OriginEmbedded is the image the deploying farcast carried and pushed.
	OriginEmbedded = "embedded"
	// OriginOperator is an image built from an explicit --source checkout. It
	// is kept by later commands until --embedded or --source.
	OriginOperator = "operator"
	// OriginDevelopment is an image a farcast that carries no components (a
	// source build) compiled on its own, with no --source. A release farcast
	// replaces it.
	OriginDevelopment = "development"
	// OriginNamed is an image the operator named with --<component>-image and
	// that was deployed as given.
	OriginNamed = "named"
)

// Deployment is what this machine recorded about the last successful 'farcast
// run' into one namespace: the repository it came from and the exact tree that
// was read (ADR 0021 decision 2, amended 2026-11-12).
//
// It lives here, on the operator's machine, and never in the cluster: the
// provider already keeps the repository and commit through the fetch and build
// Job bodies, and a Namespace annotation would add a standing copy. The record
// belongs to the machine that made it — a deploy from another machine is not
// in it.
type Deployment struct {
	Repository     string    `yaml:"repository"`
	Ref            string    `yaml:"ref,omitempty"`
	Commit         string    `yaml:"commit,omitempty"`
	ManifestDigest string    `yaml:"manifest_digest,omitempty"`
	DeployedAt     time.Time `yaml:"deployed_at,omitzero"`
	// StorageWired records that this run gave its applications a storage
	// identity — that the keyholder was deployed when it ran. An application
	// deployed before 'storage deploy' has none, whatever the record says
	// about the keyholder today.
	StorageWired bool `yaml:"storage_wired,omitempty"`
}

// InstanceMetadata is the non-secret record for an installed instance.
type InstanceMetadata struct {
	Name     string `yaml:"name"`
	Provider string `yaml:"provider"`
	Project  string `yaml:"project,omitempty"`
	// ProjectOrigin is where Project came from: ProjectFromSetup, or "" for
	// one the operator named. The hand-off carries it from the pending entry
	// (AdoptPending), and CheckedIdentity checks it.
	ProjectOrigin ProjectOrigin `yaml:"project_origin,omitempty"`
	Region        string        `yaml:"region"`
	Cluster       string        `yaml:"cluster"`
	Endpoint      string        `yaml:"endpoint,omitempty"`
	Status        string        `yaml:"status"`
	CostLimit     CostLimit     `yaml:"cost_limit"`
	Version       string        `yaml:"farcast_version,omitempty"`
	CreatedAt     time.Time     `yaml:"created_at"`
	UpdatedAt     time.Time     `yaml:"updated_at"`

	// CloudDeleted is release's mark that a run of it deleted the instance's
	// cloud resources and stopped before it finished on this machine (ADR
	// 0024 M3b.13). release sets it, with Status deleting, once every cloud
	// delete has returned, and saves it before anything local is erased; it
	// reads it only together with that status. It is not checked at load: a
	// hand edit that sets both only skips cloud deletes the operator then
	// confirms at a question that says so.
	CloudDeleted bool `yaml:"cloud_deleted,omitempty"`

	// ClusterAsked is that the instance's cluster may have been asked for:
	// install saves it before every create, has the disk take it
	// (SyncInstance), and only then asks, and a release that deletes the
	// cluster by its name saves it with Status deleting. Nothing takes it away
	// again. So an entry of a hand-off found beside a record with it is what a
	// power cut or a hand brought back, and never a sign that no cluster is
	// there.
	ClusterAsked bool `yaml:"cluster_asked,omitempty"`

	// ClusterNeverAsked is release's mark, saved together with CloudDeleted,
	// that the instance's install stopped before it asked for a cluster or for
	// anything else that bills. No release has deleted anything in the cloud
	// for it, and every later run of release says so.
	ClusterNeverAsked bool `yaml:"cluster_never_asked,omitempty"`

	// Reader is the instance's read-only identity (ADR 0023 M2.3): a
	// per-instance service account whose key this machine made. Nil until
	// 'farcast reader init'. Pointer-typed like Registry, so a record written
	// before readers existed still loads.
	Reader *Reader `yaml:"reader,omitempty"`

	// Identity is the instance's identity on this machine (ADR 0024): the
	// drawn IDs of its pool and its three service accounts, the project's
	// number, and this device's roles, each with its route. Nil on a record
	// that names no route. Pointer-typed like Reader. It is merged field by
	// field, its Roles per role and its Known per provider (see
	// mergeOntoNewer), and CheckedIdentity checks it before it is used.
	Identity *Identity `yaml:"identity,omitempty"`

	// CloudLogging is the provider's logging configuration for the cluster, as
	// the provider read it back at install (ADR 0019). CloudLoggingSystem means
	// configured to collect its mandatory system logs only — not the
	// applications' stdout and stderr. That is the provider's word about its
	// configuration, not an observation of what it collects; M2's walk found
	// it honoured on Autopilot. Empty means not verified: an instance installed
	// before ADR 0019, whose cluster shipped workload logs.
	CloudLogging string `yaml:"cloud_logging,omitempty"`

	// FatLineDeployed records that connect has applied FatLine into the cluster
	// (and, with Carrier set, provisioned its billable point of presence).
	FatLineDeployed bool     `yaml:"fatline_deployed,omitempty"`
	Carrier         *Carrier `yaml:"carrier,omitempty"`

	// Registry is the instance's own image registry (ADR 0007). It is a pointer
	// so a record that names none still loads: a first `farcast connect`, or
	// on a connected instance the next consented `farcast redeploy`, `kernel
	// deploy` or `storage deploy`, ensures the registry after its consent and
	// fills this in (ADR 0024 M3b.9); a reconnect creates none.
	Registry *Registry `yaml:"registry,omitempty"`

	// Storage is the instance's DataSphere bucket (3.3), pointer-typed for the
	// same reason Registry is.
	Storage *Storage `yaml:"storage,omitempty"`

	// Keepers is the enrolled keeper fleet (phase 5.4).
	Keepers []Keeper `yaml:"keepers,omitempty"`

	// Keyholder is the in-cluster process that serves storage to
	// applications; nil until `farcast storage deploy` has run.
	Keyholder *Keyholder `yaml:"keyholder,omitempty"`

	// Kernel records the in-cluster TechnoCore, if one has been deployed.
	Kernel *Kernel `yaml:"kernel,omitempty"`

	// Public is what this machine keeps about the instance's public side (ADR
	// 0026), nil until the first 'farcast publish add'.
	Public *Public `yaml:"public,omitempty"`

	// Toolchain records the third-party images this instance runs to turn a
	// repository into a deployable image, pointer-typed like the rest.
	Toolchain *Toolchain `yaml:"toolchain,omitempty"`

	// Deployments is, per namespace, the repository and tree this machine's
	// last successful 'farcast run' deployed there. 'run' refuses a namespace
	// recorded under another repository unless told to replace it.
	Deployments map[string]Deployment `yaml:"deployments,omitempty"`

	// SystemImages is, per component name (datasphered, fatline, shrike,
	// technocore), where the image this machine last deployed came from (ADR
	// 0023 decision 4). It is merged per key, so two commands deploying
	// different components at once do not conflict (see mergeOntoNewer).
	SystemImages map[string]SystemImage `yaml:"system_images,omitempty"`

	// loaded and loadedSum are how a write knows it is replacing the record it
	// read rather than one somebody else has since written. Unexported, so
	// they never reach the file; see ErrMetadataConflict for what they are for.
	loaded    bool
	loadedSum [sha256.Size]byte
	loadedRaw []byte
}

// Toolchain is the pair of digest-pinned third-party images an instance uses
// to read and build application source: Kaniko, and something with git in it
// ([ADR 0010] decisions 10 and 11).
//
// It is recorded rather than defaulted. Neither image is FarCast's, both run
// in the instance, and the builder holds a credential that can write to the
// registry — so the digest is the operator's to review, once, and this is
// where that review is written down so the next `farcast run` need not repeat
// it. Shipping a default would be shipping a digest nobody had checked.
//
// [ADR 0010]: ../../../../docs/adr/0010-application-image-builds.md
type Toolchain struct {
	Builder string `yaml:"builder,omitempty"` // Kaniko, digest-pinned
	Fetcher string `yaml:"fetcher,omitempty"` // git, digest-pinned

	RecordedAt time.Time `yaml:"recorded_at,omitempty"`
}

// MTLSMaterial is a per-instance data-plane mTLS identity, PEM-encoded. It is a
// plain byte holder so the config store stays independent of FatLine's crypto.
type MTLSMaterial struct {
	CACertPEM     []byte
	CAKeyPEM      []byte
	ClientCertPEM []byte
	ClientKeyPEM  []byte
	ServerCertPEM []byte
	ServerKeyPEM  []byte
}

// InstanceCredentials is the secret credential material for an instance:
// the installer's service-account key. LoadInstanceCredentials refuses a
// blank key (ErrNoServiceAccountKey): farcast never falls back to the
// machine's Application Default Credentials.
type InstanceCredentials struct {
	Provider          string `yaml:"provider"`
	ServiceAccountKey string `yaml:"service_account_key,omitempty"`
}

func (d Dir) instancesDir() string        { return filepath.Join(string(d), instancesSubdir) }
func (d Dir) instanceDir(n string) string { return filepath.Join(d.instancesDir(), n) }

// InstancePath returns an instance's on-disk directory (for display).
func (d Dir) InstancePath(name string) string { return d.instanceDir(name) }

// MaxInstanceName is the longest instance name 'farcast install' accepts,
// so the cluster's name, farcast- and the name, stays within GKE's 40.
const MaxInstanceName = 32

// ReservedInstancePrefix is what no instance name begins with: FarCast puts
// it on the instance's cluster (cli's clusterPrefix) and image registry
// (planck's repository prefix) names itself. planck keeps a name that already
// begins with it as the registry's whole name, then reads the instance back
// from the registry by trimming it, so release's ownership check expected a
// shorter name than the registry's label and refused to delete it, stranding
// the registry and the bucket (the install walk of 2026-12-21).
const ReservedInstancePrefix = "farcast-"

// ValidateInstanceName is the rule 'farcast install' names an instance by,
// config's own copy (cli's validateInstanceName; a cli test holds the two to
// agree): a lowercase letter first, then lowercase letters, digits and
// hyphens, not ending with a hyphen, at most MaxInstanceName characters, and
// not beginning with ReservedInstancePrefix. A name that passes it is one
// path segment, with no separator, no dot and no control character, so the
// pending store and the identity paths check it before they build any path
// from it.
func ValidateInstanceName(name string) error {
	switch {
	case name == "":
		return errors.New("instance name is required")
	case len(name) > MaxInstanceName:
		return fmt.Errorf("instance name %q is too long (max %d characters)", name, MaxInstanceName)
	case name[0] < 'a' || name[0] > 'z':
		return fmt.Errorf("instance name %q must start with a lowercase letter", name)
	case name[len(name)-1] == '-':
		return fmt.Errorf("instance name %q must not end with a hyphen", name)
	}
	for i := range len(name) {
		switch ch := name[i]; {
		case ch >= 'a' && ch <= 'z', ch >= '0' && ch <= '9', ch == '-':
		default:
			return fmt.Errorf("instance name %q has an invalid character %q (use lowercase letters, digits, hyphens)", name, string(ch))
		}
	}
	if strings.HasPrefix(name, ReservedInstancePrefix) {
		return fmt.Errorf("instance name %q must not begin with %q: FarCast puts that prefix on the instance's cluster and image registry names itself",
			name, ReservedInstancePrefix)
	}
	return nil
}

// InstanceIdentityDir is the directory an instance's device keys live in,
// <config>/instances/<name>/identity, devicekey's store. It refuses a name
// 'farcast install' would refuse before it builds the path, and a symbolic
// link, a non-directory or a directory other accounts can reach in place of
// instances/, instances/<name>/ or identity/, where each is there
// (ErrUnsafePath). It needs none of them to be there.
func (d Dir) InstanceIdentityDir(name string) (string, error) {
	if err := ValidateInstanceName(name); err != nil {
		return "", err
	}
	if err := d.checkTree(d.instancesDir(), name, identitySubdir, true); err != nil {
		return "", err
	}
	return filepath.Join(d.instanceDir(name), identitySubdir), nil
}

// InstanceIdentityDirToRemove is InstanceIdentityDir for a removal, which
// opens no key: release's erase of an instance's device keys (ADR 0024
// M3b.13). It refuses a name 'farcast install' would refuse before it builds
// the path, and a symbolic link or a non-directory in place of instances/,
// instances/<name>/ or identity/, where each is there (ErrUnsafePath); a
// directory other accounts can reach it accepts, as config's removals do,
// because a widened mode is when the keys are exposed, and it must not keep
// them on disk. It needs none of them to be there.
func (d Dir) InstanceIdentityDirToRemove(name string) (string, error) {
	if err := ValidateInstanceName(name); err != nil {
		return "", err
	}
	if err := d.checkTree(d.instancesDir(), name, identitySubdir, false); err != nil {
		return "", err
	}
	return filepath.Join(d.instanceDir(name), identitySubdir), nil
}

// InstanceExists reports whether an instance directory already exists.
func (d Dir) InstanceExists(name string) (bool, error) {
	_, err := os.Stat(d.instanceDir(name))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, d.relPath(err)
	}
	return true, nil
}

// CreateInstance reserves a fresh instance directory (0700). It fails if one
// already exists, so install never clobbers an existing instance.
func (d Dir) CreateInstance(name string) error {
	if err := d.Ensure(); err != nil {
		return err
	}
	if err := os.MkdirAll(d.instancesDir(), 0o700); err != nil {
		return d.fileErr("create %s", d.instancesDir(), err)
	}
	if err := os.Mkdir(d.instanceDir(name), 0o700); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("instance %q already exists at %s", name, d.rel(d.instanceDir(name)))
		}
		return d.fileErr("create %s", d.instanceDir(name), err)
	}
	return nil
}

// RemoveInstance deletes an instance directory and all of its state.
func (d Dir) RemoveInstance(name string) error {
	return d.relPath(os.RemoveAll(d.instanceDir(name)))
}

// RemoveInstanceState removes everything in an instance's directory but its
// record, metadata.yaml, which it never touches: release removes the rest
// before it writes its result, and the record only after (ADR 0024 M3b.13),
// so a failure here leaves a record that still loads. A temporary file of a
// record whose write did not finish goes with the rest.
//
// It refuses a name 'farcast install' would refuse before it builds a path,
// and a symbolic link or a non-directory in place of instances/ or
// instances/<name>/, read by Lstat so neither is followed (ErrUnsafePath); a
// widened mode does not stop it, as it does not stop RemoveInstance. An
// instance directory that is not there holds nothing to remove. Each entry
// is removed with os.RemoveAll, which unlinks a symbolic link and does not
// follow it; a failing entry does not stop the others, and the first error
// is returned, naming its file relative to the config directory.
func (d Dir) RemoveInstanceState(name string) error {
	if err := ValidateInstanceName(name); err != nil {
		return err
	}
	for _, p := range []string{d.instancesDir(), d.instanceDir(name)} {
		present, err := d.checkDir(p, false)
		if err != nil {
			return err
		}
		if !present {
			return nil
		}
	}
	entries, err := os.ReadDir(d.instanceDir(name))
	if err != nil {
		return fmt.Errorf("remove instance %q's local state: %w", name, d.relPath(err))
	}
	var first error
	for _, e := range entries {
		if e.Name() == metadataFile {
			continue
		}
		if err := os.RemoveAll(filepath.Join(d.instanceDir(name), e.Name())); err != nil && first == nil {
			first = fmt.Errorf("remove instance %q's local state: %w", name, d.relPath(err))
		}
	}
	return first
}

// ListInstances returns the names of installed instances, sorted.
func (d Dir) ListInstances() ([]string, error) {
	entries, err := os.ReadDir(d.instancesDir())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, d.relPath(err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	return names, nil
}

// SaveInstanceMetadata writes metadata.yaml (0600) for an instance.
//
// It refuses with ErrMetadataConflict when the file on disk is not the one the
// caller read, because writing would erase whatever changed it. A metadata
// this process never read is refused too: overwriting a file nobody looked at
// is the same loss with less evidence.
//
// The write itself goes through a temporary file and a rename, so a process
// that dies mid-write leaves the previous record intact rather than a
// truncated one.
func (d Dir) SaveInstanceMetadata(name string, m *InstanceMetadata) error {
	data, err := yaml.Marshal(m)
	if err != nil {
		return fmt.Errorf("encode instance metadata: %w", err)
	}
	path := filepath.Join(d.instanceDir(name), metadataFile)

	switch current, readErr := readFile(path); {
	case readErr == nil:
		if !m.loaded {
			return fmt.Errorf("%w: %s already exists and this command never read it", ErrMetadataConflict, d.rel(path))
		}
		if sha256.Sum256(current) != m.loadedSum {
			// Something wrote between our read and now. Commands touch
			// different parts of this record — connect the carrier, storage
			// deploy the bucket, toolchain the mirrored images — so the two
			// writes are usually not in conflict at all, and refusing would
			// leave a resource that already exists unrecorded. Replay our own
			// changes onto theirs instead, and refuse only if we both moved
			// the same field somewhere different.
			merged, err := mergeOntoNewer(m.loadedRaw, m, current)
			if err != nil {
				return fmt.Errorf("%s: %w", d.rel(path), err)
			}
			data, err = yaml.Marshal(merged)
			if err != nil {
				return fmt.Errorf("encode instance metadata: %w", err)
			}
			*m = *merged
		}
	case errors.Is(readErr, fs.ErrNotExist):
		// A first write, from install. Nothing to conflict with.
	default:
		return d.fileErr("read %s", path, readErr)
	}

	if err := d.writeFileAtomic(path, data); err != nil {
		return err
	}
	// The saved bytes are now what a later read returns, so a command that
	// saves twice does not conflict with itself; and they are what its next
	// save is merged against, so what this one wrote is not taken for a change
	// of the next.
	m.loaded = true
	m.loadedSum = sha256.Sum256(data)
	m.loadedRaw = data
	return nil
}

// mergeOntoNewer replays the caller's changes onto a record somebody else has
// written since the caller read it.
//
// It is an ordinary three-way merge over the top-level fields: base is what
// the caller read, mine is what it now wants, newer is what is on disk. A
// field the caller did not touch keeps the newer value; a field only the
// caller touched takes the caller's. Only a field both moved, and moved
// somewhere different, is a real conflict — and that is refused rather than
// guessed, because this record names cloud resources that cost money.
//
// Top-level granularity is the right grain here: each command owns a distinct
// subtree of this struct, so two commands writing the same field at once means
// two commands doing the same job. SystemImages, Identity and Keyholder are
// the exceptions. SystemImages is a map that every deploying command writes its
// own key of, so 'redeploy' and 'kernel deploy' running at once would collide
// on the whole field while each touched only its own component. It is merged
// per key instead, with the same three-way rule (a missing key counts as a
// value). Identity is merged field by field, its Roles per role and its Known
// per provider, with the same rule (mergeIdentity): a 'device known' and a
// 'device renew' running at once each touch their own entry. Keyholder's
// Generation is merged apart from the rest of it (mergeKeyholder): a
// hand-over of keys writes that alone, while a deploy writes the rest.
func mergeOntoNewer(baseRaw []byte, mine *InstanceMetadata, newerRaw []byte) (*InstanceMetadata, error) {
	var base, newer InstanceMetadata
	if err := yaml.Unmarshal(baseRaw, &base); err != nil {
		return nil, fmt.Errorf("parse the record this command read: %w", err)
	}
	if err := yaml.Unmarshal(newerRaw, &newer); err != nil {
		return nil, fmt.Errorf("parse the record on disk: %w", err)
	}

	out := newer
	bv, mv, ov := reflect.ValueOf(base), reflect.ValueOf(*mine), reflect.ValueOf(&out).Elem()
	t := ov.Type()
	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		if f.Name == "UpdatedAt" {
			// Every write moves this, so it differs on both sides of every
			// real merge and would report a conflict on all of them. The
			// later of the two stamps is the honest answer.
			if mine.UpdatedAt.After(out.UpdatedAt) {
				out.UpdatedAt = mine.UpdatedAt
			}
			continue
		}
		if f.Name == "SystemImages" {
			merged, err := mergeSystemImages(base.SystemImages, mine.SystemImages, newer.SystemImages)
			if err != nil {
				return nil, err
			}
			out.SystemImages = merged
			continue
		}
		if f.Name == "Identity" {
			merged, err := mergeIdentity(base.Identity, mine.Identity, newer.Identity)
			if err != nil {
				return nil, err
			}
			out.Identity = merged
			continue
		}
		if f.Name == "Keyholder" && base.Keyholder != nil && mine.Keyholder != nil && newer.Keyholder != nil {
			merged, err := mergeKeyholder(*base.Keyholder, *mine.Keyholder, *newer.Keyholder)
			if err != nil {
				return nil, err
			}
			out.Keyholder = &merged
			continue
		}
		baseF, mineF, newerF := bv.Field(i).Interface(), mv.Field(i).Interface(), ov.Field(i).Interface()
		switch {
		case reflect.DeepEqual(mineF, baseF):
			// Untouched here; whatever is on disk stands.
		case reflect.DeepEqual(newerF, baseF), reflect.DeepEqual(newerF, mineF):
			ov.Field(i).Set(mv.Field(i))
		default:
			return nil, fmt.Errorf("%w: field %s was changed by this command and by something else at the same time", ErrMetadataConflict, f.Name)
		}
	}

	return &out, nil
}

// mergeKeyholder is mergeOntoNewer's three-way rule applied to the keyholder's
// Generation and to everything else it records, each by itself. Everything
// else stays one value: what one deploy says of its workload, Applied among
// it, is never joined to what another says. Where both sides moved the
// Generation the higher one stands, since it is the highest that was pushed.
func mergeKeyholder(base, mine, newer Keyholder) (Keyholder, error) {
	generation := newer.Generation
	if mine.Generation != base.Generation && (newer.Generation == base.Generation || mine.Generation > newer.Generation) {
		generation = mine.Generation
	}
	base.Generation, mine.Generation, newer.Generation = 0, 0, 0
	out := newer
	switch {
	case reflect.DeepEqual(mine, base):
		// Untouched here; whatever is on disk stands.
	case reflect.DeepEqual(newer, base), reflect.DeepEqual(newer, mine):
		out = mine
	default:
		return Keyholder{}, fmt.Errorf("%w: field Keyholder was changed by this command and by something else at the same time", ErrMetadataConflict)
	}
	out.Generation = generation
	return out, nil
}

// mergeSystemImages is mergeOntoNewer's three-way rule applied to each key of
// SystemImages rather than to the map as a whole. A key absent on one side is
// a value like any other, so a component one side recorded and the other
// never touched survives, and one that only the caller removed is removed.
func mergeSystemImages(base, mine, newer map[string]SystemImage) (map[string]SystemImage, error) {
	keys := map[string]bool{}
	for _, m := range []map[string]SystemImage{base, mine, newer} {
		for k := range m {
			keys[k] = true
		}
	}
	names := make([]string, 0, len(keys))
	for k := range keys {
		names = append(names, k)
	}
	sort.Strings(names)

	out := map[string]SystemImage{}
	for _, k := range names {
		b, bok := base[k]
		m, mok := mine[k]
		n, nok := newer[k]
		same := func(x SystemImage, xok bool, y SystemImage, yok bool) bool {
			return xok == yok && (!xok || reflect.DeepEqual(x, y))
		}
		take, tok := n, nok
		switch {
		case same(m, mok, b, bok):
			// Untouched here; whatever is on disk stands.
		case same(n, nok, b, bok), same(n, nok, m, mok):
			take, tok = m, mok
		default:
			return nil, fmt.Errorf("%w: field SystemImages[%s] was changed by this command and by something else at the same time", ErrMetadataConflict, k)
		}
		if tok {
			out[k] = take
		}
	}
	if len(out) == 0 {
		// Nothing left is no map, as a record that never had the field reads.
		return nil, nil
	}
	return out, nil
}

// CheckInstanceRecordFile refuses, with ErrUnsafePath, anything at
// instance name's metadata.yaml but a regular file, read by Lstat, so a FIFO
// or a symbolic link in its place is refused before anything opens it
// (ADR 0024 M3b.12: the router reads every record before each command, and
// LoadInstanceMetadata reads with no such check, so a FIFO there would hang
// every command). Nothing there is no refusal. name is one directory
// ListInstances listed, whatever its name, so only a name that is not one
// path segment is refused; the error names the file relative to the config
// directory.
func (d Dir) CheckInstanceRecordFile(name string) error {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		return fmt.Errorf("instance name %q is not one directory under instances/", name)
	}
	return d.checkFile(filepath.Join(d.instanceDir(name), metadataFile))
}

// LoadInstanceMetadata reads metadata.yaml for an instance.
//
// No record at all is an error marked ErrNoInstanceRecord, with the file
// error's own text, its path relative to the config directory, as every
// error of this one's names its file (patherr.go).
func (d Dir) LoadInstanceMetadata(name string) (*InstanceMetadata, error) {
	path := filepath.Join(d.instanceDir(name), metadataFile)
	data, err := readFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, &recordMissing{err: d.relPath(err)}
	}
	if err != nil {
		return nil, d.relPath(err)
	}
	var m InstanceMetadata
	if err := yaml.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("parse %s: %w", d.rel(path), err)
	}
	m.loaded = true
	m.loadedSum = sha256.Sum256(data)
	m.loadedRaw = data
	return &m, nil
}

// QuotesRecord reports whether err carries the YAML library's own error,
// whose text quotes the lines around the fault: a record's hold the
// project's number and the accounts, so whoever prints err says ParseFault's
// words in its place. What LoadPending returns never carries it.
func QuotesRecord(err error) bool {
	var ye yaml.Error
	return errors.As(err, &ye)
}

// ParseFault says why a record did not parse — the kind of fault and where it
// is — without a word of the record itself. ok is false when err is not a
// parse failure of a record.
//
// It exists for a reader whose output travels further than the operator's
// terminal ('instances' and 'world', which the FarCast app runs). The YAML
// parser's own text quotes the lines around the fault, and some of its
// messages quote a value; a record holds the project, the endpoints and the
// reader's account. The error LoadInstanceMetadata returns still reads
// as it always has: the operator at a terminal gets the whole of it. The one
// LoadPending returns holds the fault alone (pendingParseError).
func ParseFault(err error) (fault string, ok bool) {
	var pending *pendingParseError
	if errors.As(err, &pending) {
		return pending.fault, pending.fault != ""
	}
	var ye yaml.Error
	if !errors.As(err, &ye) {
		return "", false
	}
	var (
		syntax   *yaml.SyntaxError
		typ      *yaml.TypeError
		overflow *yaml.OverflowError
		dup      *yaml.DuplicateKeyError
		unknown  *yaml.UnknownFieldError
		node     *yaml.UnexpectedNodeTypeError
	)
	switch {
	case errors.As(err, &syntax):
		fault = "a YAML syntax error"
	case errors.As(err, &typ), errors.As(err, &node):
		fault = "a value of the wrong type"
	case errors.As(err, &overflow):
		fault = "a number out of range"
	case errors.As(err, &dup):
		fault = "a key given twice"
	case errors.As(err, &unknown):
		fault = "a field this build does not know"
	default:
		fault = "a YAML error"
	}
	if tk := ye.GetToken(); tk != nil && tk.Position != nil {
		fault += fmt.Sprintf(" at line %d, column %d", tk.Position.Line, tk.Position.Column)
	}
	return fault, true
}

// UpdateInstanceMetadata reads the current metadata, applies mutate and writes
// the result back, retrying once if something else wrote in between.
//
// Prefer it over Load/mutate/Save for a change that does not need the metadata
// held across a long cloud operation: the read-modify-write is narrow, so the
// window in which a conflict is even possible is a few syscalls wide rather
// than the length of the command.
func (d Dir) UpdateInstanceMetadata(name string, mutate func(*InstanceMetadata) error) (*InstanceMetadata, error) {
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		m, err := d.LoadInstanceMetadata(name)
		if err != nil {
			return nil, err
		}
		if err := mutate(m); err != nil {
			return nil, err
		}
		if err := d.SaveInstanceMetadata(name, m); err != nil {
			if errors.Is(err, ErrMetadataConflict) {
				lastErr = err
				continue
			}
			return nil, err
		}
		return m, nil
	}
	return nil, lastErr
}

// SaveInstanceCredentials writes credentials.yaml (0600) for an instance.
func (d Dir) SaveInstanceCredentials(name string, c *InstanceCredentials) error {
	data, err := yaml.Marshal(c)
	if err != nil {
		return fmt.Errorf("encode instance credentials: %w", err)
	}
	return d.writeInstanceFile(name, credentialsFile, data)
}

// ErrNoServiceAccountKey is a credentials.yaml that holds no service-account
// key, or one of white space alone: an instance installed with the machine's
// Application Default Credentials, which farcast no longer reaches for.
var ErrNoServiceAccountKey = errors.New("no service-account key; farcast never uses Application Default Credentials")

// credentialsParseError is a credentials.yaml that does not parse. Its text
// is the file's path, relative to the config directory, and ParseFault's
// fault and position alone, never the
// YAML library's own text, which quotes the lines around the fault, and
// those can hold the installer's private key; every caller of
// LoadInstanceCredentials prints what it returns. It unwraps to the
// library's error, so ParseFault and errors.As still read it.
type credentialsParseError struct {
	path string
	err  error
}

func (e *credentialsParseError) Error() string {
	fault, ok := ParseFault(e.err)
	if !ok {
		fault = "a YAML error"
	}
	return fmt.Sprintf("parse %s: %s", e.path, fault)
}

func (e *credentialsParseError) Unwrap() error { return e.err }

// LoadInstanceCredentials reads credentials.yaml for an instance. A blank
// key, or one of white space alone, is refused with ErrNoServiceAccountKey,
// so no caller hands an adapter an empty credential; the adapters refuse one
// too since ADR 0024 M3b.4 (planck.Config.Check, datasphere.Config.Check),
// where they once read it as "use the machine's Application Default
// Credentials". A file that does not parse is refused in words that quote
// none of it (credentialsParseError).
func (d Dir) LoadInstanceCredentials(name string) (*InstanceCredentials, error) {
	path := filepath.Join(d.instanceDir(name), credentialsFile)
	data, err := readFile(path)
	if err != nil {
		return nil, d.relPath(err)
	}
	var c InstanceCredentials
	if err := yaml.Unmarshal(data, &c); err != nil {
		return nil, &credentialsParseError{path: d.rel(path), err: err}
	}
	if strings.TrimSpace(c.ServiceAccountKey) == "" {
		return nil, fmt.Errorf("%s: %w", d.rel(path), ErrNoServiceAccountKey)
	}
	return &c, nil
}

// datasphereDir is where an instance's storage keyring lives.
func (d Dir) datasphereDir(name string) string {
	return filepath.Join(d.instanceDir(name), datasphereSubdir)
}

// InstanceKeyringPath is the path to an instance's DataSphere keyring. It is
// returned rather than read because losing this file is unrecoverable, so the
// caller that owns the operation owns the read, the write, and the warning.
// InstanceUnsealLedgerPath is the append-only record of every unseal this
// machine has performed.
//
// It is deliberately local and deliberately append-only. Every push of key
// material into a cluster leaves a mark on hardware the cloud cannot reach or
// erase, so a fleet's ledgers can be reconciled against what the cluster says
// it restarted. Phase 5.4 reads it; 3.2 only writes it, so that when a keeper
// arrives the history is already there.
// KeeperDir is where THIS device keeps what it needs to act as a keeper for an
// instance: its own leaf, the scope bundle it re-seeds with, and its ledger.
//
// It is deliberately outside the instance directory. An instance directory is
// the operator's crown-jewel store — the CA key and the keyring — and a keeper
// is a different role that a different machine plays; keeping them apart is
// what lets a device be a keeper for an instance it does not otherwise hold.
func (d Dir) KeeperDir(instance string) string {
	return filepath.Join(string(d), keepersSubdir, instance)
}

// KeepersPath is the root of every keeper this device is enrolled as.
func (d Dir) KeepersPath() string { return filepath.Join(string(d), keepersSubdir) }

// ListKeepers returns the instances this device is enrolled to keep.
func (d Dir) ListKeepers() ([]string, error) {
	entries, err := os.ReadDir(d.KeepersPath())
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, d.relPath(err)
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			out = append(out, e.Name())
		}
	}
	return out, nil
}

func (d Dir) InstanceUnsealLedgerPath(name string) string {
	return filepath.Join(d.datasphereDir(name), "unseal-ledger.jsonl")
}

func (d Dir) InstanceKeyringPath(name string) string {
	return filepath.Join(d.datasphereDir(name), keyringFile)
}

// InstanceCredentialsExist reports whether an instance's credentials.yaml,
// which holds the installer's key, exists. It stats the file and never
// opens it, so a command can tell, before it asks anything, that this
// machine holds no installer key, while reading no credential.
func (d Dir) InstanceCredentialsExist(name string) (bool, error) {
	return d.statExists(filepath.Join(d.instanceDir(name), credentialsFile))
}

// InstanceKeyringExists reports whether an instance has a storage keyring yet.
func (d Dir) InstanceKeyringExists(name string) (bool, error) {
	return d.statExists(d.InstanceKeyringPath(name))
}

// LoadInstanceKeyring reads an instance's keyring bytes, refusing a file that
// is readable by anyone else on the machine — the same permission discipline
// the credential store applies, on a file that is strictly more dangerous to
// lose control of.
func (d Dir) LoadInstanceKeyring(name string) ([]byte, error) {
	path := d.InstanceKeyringPath(name)
	info, err := os.Stat(path)
	if err != nil {
		return nil, d.relPath(err)
	}
	if perm := info.Mode().Perm(); perm&0o077 != 0 {
		return nil, fmt.Errorf("keyring %s is mode %04o; it must not be readable by other accounts on this machine", d.rel(path), perm)
	}
	data, err := readFile(path)
	if err != nil {
		return nil, d.relPath(err)
	}
	return data, nil
}

// CreateInstanceKeyring writes a new keyring, refusing to overwrite an
// existing one. The refusal is the point: overwriting this file is the
// key-loss catastrophe in one command.
func (d Dir) CreateInstanceKeyring(name string, data []byte) error {
	dir := d.datasphereDir(name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return d.fileErr("create %s", dir, err)
	}
	path := d.InstanceKeyringPath(name)
	unlock, err := lockFile(path + ".lock")
	if err != nil {
		return d.fileErr("lock %s", path, err)
	}
	defer unlock()
	// Written whole to a temporary name, then linked into place: a link
	// never replaces an existing file, and a write that failed half way
	// leaves no keys.yaml at all rather than a truncated one the next
	// attempt refuses to overwrite.
	f, err := os.CreateTemp(dir, ".tmp-keys-")
	if err != nil {
		return d.fileErr("write %s", path, err)
	}
	tmp := f.Name()
	defer func() { _ = os.Remove(tmp) }()
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return d.fileErr("write %s", path, err)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return d.fileErr("write %s", path, err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return d.fileErr("write %s", path, err)
	}
	if err := f.Close(); err != nil {
		return d.fileErr("write %s", path, err)
	}
	// A keyring already there is this link's fs.ErrExist, which the error
	// still matches.
	if err := os.Link(tmp, path); err != nil {
		return d.fileErr("write %s", path, err)
	}
	return nil
}

// ErrKeyringChanged is a keyring write refused because the file is no longer
// what the writer read: another command wrote it in between.
//
// A keyring written over another loses every key the other held, and some of
// those keys may exist nowhere else — a scope 'farcast run' minted a moment
// ago, already handed to the keyholder. So the second writer stops, and the
// operator runs it again against the file as it now is.
var ErrKeyringChanged = errors.New("the keyring changed on disk since it was read")

// SaveInstanceKeyring replaces an instance's keyring, provided it still holds
// exactly expected — the bytes the caller read and built data from. Every
// caller must have merged rather than replaced what it read — see
// datasphere.Keyring.Merge — because a keyring written over another loses
// every key the other held.
//
// The write is atomic. A write that truncated the file and then failed —
// a full disk, a crash — would leave the most dangerous file in the system
// unparseable, and with it every key this machine holds.
//
// The compare and the replace are one critical section, under a lock every
// farcast process takes: two writers that both read the same file would
// otherwise both pass the compare, and the second rename would drop what the
// first wrote.
//
// It refuses a keys.yaml that is a symlink or has another hard link. The
// replace is a rename of a new file over the name, so the link's other end
// would keep the old contents and silently stop receiving keys — a backup
// copy that goes stale without a word.
func (d Dir) SaveInstanceKeyring(name string, expected, data []byte) error {
	if err := os.MkdirAll(d.datasphereDir(name), 0o700); err != nil {
		return d.fileErr("create %s", d.datasphereDir(name), err)
	}
	path := d.InstanceKeyringPath(name)
	unlock, err := lockFile(path + ".lock")
	if err != nil {
		return d.fileErr("lock %s", path, err)
	}
	defer unlock()
	info, err := os.Lstat(path)
	if err != nil {
		return d.fileErr("read %s before replacing it", path, err)
	}
	if !info.Mode().IsRegular() || linkCount(info) > 1 {
		return fmt.Errorf("%s is a link, not a file of its own: replacing it would leave the link's other end behind, "+
			"silently missing every key added from now on. Keep the keyring itself at this path, and back the directory up instead", d.rel(path))
	}
	current, err := readFile(path)
	if err != nil {
		return d.fileErr("read %s before replacing it", path, err)
	}
	if !bytes.Equal(current, expected) {
		return fmt.Errorf("%w: %s", ErrKeyringChanged, d.rel(path))
	}
	return d.writeFileAtomic(path, data)
}

func (d Dir) fatlineDir(name string) string {
	return filepath.Join(d.instanceDir(name), fatlineSubdir)
}

// InstanceMTLSExists reports whether the data-plane mTLS identity has been
// minted for an instance (keyed on the CA certificate's presence).
func (d Dir) InstanceMTLSExists(name string) (bool, error) {
	return d.statExists(filepath.Join(d.fatlineDir(name), caCertFile))
}

// InstanceCAKeyExists reports whether this machine holds the instance CA's
// private key, which is what minting an application's storage leaf needs
// (ADR 0023 M2.6d, A23-47, A28-9): whether ca.key is a regular file with
// something in it. It stats the file and never opens it, as
// CheckInstanceMTLS does, so a plan can find the key missing without
// bringing it into memory (A23-25). An empty file is no key: SaveInstanceMTLS
// writes one for material that holds no CA key. A directory, a device or a
// pipe in its place is no key either. A key it reports can still fail the
// load: one this process may not read, or one removed after the check.
func (d Dir) InstanceCAKeyExists(name string) (bool, error) {
	info, err := os.Stat(filepath.Join(d.fatlineDir(name), caKeyFile))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, d.relPath(err)
	}
	return info.Mode().IsRegular() && info.Size() > 0, nil
}

// SaveInstanceMTLS writes the per-instance mTLS material under <instance>/fatline/
// (dir 0700, files 0600). The CA private key is included here — on the operator's
// machine — but the caller must never push it to the cluster.
//
// The CA certificate, by which InstanceMTLSExists tells that there is an
// identity, is written last and in one step. So a save cut short leaves an
// instance with none, which is minted again, and never one with half of it.
func (d Dir) SaveInstanceMTLS(name string, m MTLSMaterial) error {
	dir := d.fatlineDir(name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return d.fileErr("create %s", dir, err)
	}
	for _, f := range mtlsFiles(&m) {
		if f.name == caCertFile {
			continue
		}
		path := filepath.Join(dir, f.name)
		if err := os.WriteFile(path, *f.data, 0o600); err != nil {
			return d.fileErr("write %s", path, err)
		}
	}
	return d.writeFileAtomic(filepath.Join(dir, caCertFile), m.CACertPEM)
}

// SaveRenewedLeaves replaces the operator's and FatLine's certificates and keys
// under <instance>/fatline/, and neither file of the CA.
//
// A machine that stops while the files take their places, or two renewals that
// save at the same moment, can leave a certificate beside the key of another.
// The tunnel then does not open. The next renewal repairs it, because it needs
// the CA alone, and whoever dials says so.
func (d Dir) SaveRenewedLeaves(name string, m MTLSMaterial) error {
	files := map[string][]byte{}
	for _, f := range mtlsFiles(&m) {
		if f.name != caCertFile && f.name != caKeyFile {
			files[filepath.Join(d.fatlineDir(name), f.name)] = *f.data
		}
	}
	return d.replaceFiles(files)
}

// replaceFiles writes all of the files beside the old ones first, and only then
// do they take their places. So a full disk changes nothing.
func (d Dir) replaceFiles(files map[string][]byte) error {
	var staged []*stagedFile
	defer func() {
		for _, f := range staged {
			f.drop()
		}
	}()
	for _, path := range slices.Sorted(maps.Keys(files)) {
		s, err := d.stageFile(path, files[path])
		if err != nil {
			return err
		}
		staged = append(staged, s)
	}
	for _, f := range staged {
		if err := f.place(); err != nil {
			return err
		}
	}
	return nil
}

// TunnelLeaves reads the operator's certificate and FatLine's, both public, and
// opens no key. Files that are missing, or are no regular files, are an error,
// and then none is opened.
func (d Dir) TunnelLeaves(name string) (client, server []byte, err error) {
	if err := d.CheckInstanceMTLS(name); err != nil {
		return nil, nil, err
	}
	if client, err = d.LoadOperatorLeaf(name); err != nil {
		return nil, nil, err
	}
	server, err = d.readFile(filepath.Join(d.fatlineDir(name), serverCertFile))
	return client, server, err
}

// mtlsFile is one file of an instance's mTLS material: its name under
// <instance>/fatline/, and the field of the material it holds.
type mtlsFile struct {
	name string
	data *[]byte
}

// mtlsFiles is m file by file, in the one order LoadInstanceMTLS reads it and
// CheckInstanceMTLS checks it: ca.crt, ca.key, client.crt, client.key,
// server.crt, server.key. SaveInstanceMTLS writes ca.crt last.
func mtlsFiles(m *MTLSMaterial) []mtlsFile {
	return []mtlsFile{
		{caCertFile, &m.CACertPEM},
		{caKeyFile, &m.CAKeyPEM},
		{clientCertFile, &m.ClientCertPEM},
		{clientKeyFile, &m.ClientKeyPEM},
		{serverCertFile, &m.ServerCertPEM},
		{serverKeyFile, &m.ServerKeyPEM},
	}
}

// LoadInstanceCACert reads only the instance CA's certificate — public, and
// enough to prove what was enrolled under it, without bringing the CA's
// private key into memory.
func (d Dir) LoadInstanceCACert(name string) ([]byte, error) {
	return d.readFile(filepath.Join(d.fatlineDir(name), caCertFile))
}

// LoadOperatorLeaf reads only the operator's client certificate — public, and
// enough to compute the token the tunnel attributes the operator's streams
// by, without bringing the CA's private key into memory.
func (d Dir) LoadOperatorLeaf(name string) ([]byte, error) {
	return d.readFile(filepath.Join(d.fatlineDir(name), clientCertFile))
}

// DialIdentity is what dialling an instance's tunnel needs, and nothing more:
// the CA certificate the server is verified against, and the operator's leaf
// and its key. The CA's private key is not a field, so no reader built on this
// can be handed it by mistake.
type DialIdentity struct {
	CACertPEM     []byte
	ClientCertPEM []byte
	ClientKeyPEM  []byte
}

// LoadDialIdentity reads the three files a tunnel dial uses. It never opens
// ca.key — the reads 'farcast instances' and 'farcast world' make must
// succeed with it unreadable (ADR 0021 decision 9, amended 2026-11-12).
func (d Dir) LoadDialIdentity(name string) (DialIdentity, error) {
	dir := d.fatlineDir(name)
	var id DialIdentity
	for _, f := range []struct {
		file string
		into *[]byte
	}{
		{caCertFile, &id.CACertPEM},
		{clientCertFile, &id.ClientCertPEM},
		{clientKeyFile, &id.ClientKeyPEM},
	} {
		path := filepath.Join(dir, f.file)
		b, err := readFile(path)
		if err != nil {
			return DialIdentity{}, d.fileErr("read %s", path, err)
		}
		*f.into = b
	}
	return id, nil
}

// LoadInstanceMTLS reads the per-instance mTLS material.
func (d Dir) LoadInstanceMTLS(name string) (MTLSMaterial, error) {
	dir := d.fatlineDir(name)
	var m MTLSMaterial
	for _, f := range mtlsFiles(&m) {
		path := filepath.Join(dir, f.name)
		b, err := readFile(path)
		if err != nil {
			return MTLSMaterial{}, d.fileErr("read %s", path, err)
		}
		*f.data = b
	}
	return m, nil
}

// errNotAFile is a material file's path naming something other than a
// regular file: a directory, a device, a socket or a pipe.
var errNotAFile = errors.New("not a regular file")

// CheckInstanceMTLS reports whether LoadInstanceMTLS would find each of the
// instance's six mTLS files, without opening any of them (ADR 0023 M2.6c,
// A26-2): it stats each, in LoadInstanceMTLS's order, and returns for the
// first that is missing, or is not a regular file, the "read <file>: …"
// error LoadInstanceMTLS gives that file. The cause names stat, since
// nothing was opened. It reads no file, so it never brings ca.key or a
// leaf's key into memory, and a plan can find a missing key before it asks
// or writes anything. A file it passes can still fail the load: one this
// process may not read, or one removed after the check.
func (d Dir) CheckInstanceMTLS(name string) error {
	dir := d.fatlineDir(name)
	for _, f := range mtlsFiles(new(MTLSMaterial)) {
		path := filepath.Join(dir, f.name)
		info, err := os.Stat(path)
		if err != nil {
			return d.fileErr("read %s", path, err)
		}
		if !info.Mode().IsRegular() {
			return d.fileErr("read %s", path, &fs.PathError{Op: "stat", Path: path, Err: errNotAFile})
		}
	}
	return nil
}

// writeInstanceFile writes data to <instance>/<file> at 0600. The instance
// directory must already exist (reserved via CreateInstance).
func (d Dir) writeInstanceFile(name, file string, data []byte) error {
	path := filepath.Join(d.instanceDir(name), file)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return d.fileErr("write %s", path, err)
	}
	return nil
}

// writeFileAtomic writes data to path, under d, at 0600 by way of a
// temporary file in the same directory and a rename, so a reader sees either the whole previous
// file or the whole new one and never a half-written record.
//
// The temporary file is created at 0600 rather than created and chmod-ed,
// because the gap between the two is a window in which the instance's record
// is world-readable.
func (d Dir) writeFileAtomic(path string, data []byte) error {
	f, err := d.stageFile(path, data)
	if err != nil {
		return err
	}
	defer f.drop()
	return f.place()
}

// stagedFile is a file written and flushed beside the place it is meant for.
type stagedFile struct {
	d         Dir
	tmp, path string
}

func (d Dir) stageFile(path string, data []byte) (_ *stagedFile, err error) {
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-"+filepath.Base(path)+"-")
	if err != nil {
		return nil, d.fileErr("write %s", path, err)
	}
	s := &stagedFile{d: d, tmp: f.Name(), path: path}
	defer func() {
		if err != nil {
			_ = f.Close() // a second close is an error that says nothing
			s.drop()
			err = d.fileErr("write %s", path, err)
		}
	}()
	if err := f.Chmod(0o600); err != nil {
		return nil, err
	}
	if _, err := f.Write(data); err != nil {
		return nil, err
	}
	// Durability before visibility: a rename that beats its own contents to
	// disk is how a crash produces an empty file with a valid name.
	if err := f.Sync(); err != nil {
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	return s, nil
}

// place gives the file its name, in one step.
func (s *stagedFile) place() error {
	if err := os.Rename(s.tmp, s.path); err != nil {
		return s.d.fileErr("write %s", s.path, err)
	}
	return nil
}

// drop removes the staged file. Once place has given it its name, there is none.
func (s *stagedFile) drop() { _ = os.Remove(s.tmp) }
