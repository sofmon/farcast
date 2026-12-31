// Package storage resolves an instance into usable DataSphere storage: the
// cloud provider, opened with the token source of the session's role, which
// the caller resolved (ADR 0024 M3b.10), the bucket from the recorded name,
// and the encrypting Store from the local keyring.
//
// It exists as its own package because the order of those steps is a safety
// property rather than plumbing. The bucket's name is recorded before it is
// created, the recorded bucket is validated before a Store can write through
// it, and the keyring is never created by accident. Spreading that across the
// command implementations would make it four opportunities to get wrong
// instead of one place to get right.
package storage

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/sofmon/farcast/datasphere"
	_ "github.com/sofmon/farcast/datasphere/providers" // register cloud adapters (gcs)
	"github.com/sofmon/farcast/farsight/cli/internal/config"
)

// maxMintAttempts bounds the mint/record/retry loop. A collision in a
// 32-bit random suffix is already improbable; three of them in a row is a
// signal to stop and let a human look, not to keep minting.
const maxMintAttempts = 3

// storageProviders maps a compute provider to the storage provider that
// belongs with it. It is a table rather than a derivation so that adding a
// cloud is one line and so an instance's recorded choice can be compared
// against it.
var storageProviders = map[string]string{"gke": "gcs"}

// AddProviderForTest gives the compute provider compute, which a test
// registered, the storage provider provider, which it registered too, until
// remove is called. It is for the tests of the packages that open storage,
// which cannot reach the table: only they call it, and it panics on a compute
// provider the table already names, so it can point no real one elsewhere.
func AddProviderForTest(compute, provider string) (remove func()) {
	if _, ok := storageProviders[compute]; ok {
		panic(fmt.Sprintf("storage: the compute provider %q has its storage provider", compute))
	}
	storageProviders[compute] = provider
	return func() { delete(storageProviders, compute) }
}

// Session is an instance's storage, resolved and ready.
type Session struct {
	Instance string
	Bucket   string
	Location string

	Provider datasphere.Provider
	// Store is nil when the session was opened without a keyring.
	Store   *datasphere.Store
	Keyring datasphere.Keyring

	// Notices are things that did not fail the call but that the operator must
	// be told — a forced retention window, a freshly created bucket and its
	// price model.
	Notices []string
	// provider and scopes back StoreFor: a scoped Store is built on demand
	// and reused, because an ls of a large prefix would otherwise rebuild one
	// per object.
	provider datasphere.Provider
	scopes   map[string]*datasphere.Store

	// KeyringMinted and BucketCreated report what this call brought into
	// existence, so a caller can say so exactly once.
	KeyringMinted bool
	BucketCreated bool
}

// Options controls how much an Open is allowed to bring into existence.
type Options struct {
	Dir      config.Dir
	Instance string

	// WithoutKeyring resolves the provider and the bucket but builds no Store.
	//
	// This is what `release`'s teardown gate and a totals-only usage report
	// use, and it is not a convenience: an operator who has lost keys.yaml can
	// no longer read a byte of their data, but they can still be billed for
	// it, and they must still be able to see that and stop it.
	WithoutKeyring bool

	// Mint permits this call to create what is missing — the keyring, the
	// bucket, or both. The keyring comes first: with none on this machine,
	// it is created and saved before the provider is opened and before
	// anything is sent (D9), so a call that fails after it leaves a keyring
	// the retry uses (CreatedThenFailedError). It never creates a keyring
	// for a bucket the record names as created when the call begins
	// (KeyringNotHereError). Read-only commands leave it false so that a
	// typo in an instance name cannot quietly provision anything. Only the
	// writer mints (ErrMintNeedsWriter), and nothing is minted for a record
	// at status deleting (ErrReleasing).
	Mint bool

	// Role is who the session is opened as (ADR 0024 M3b.10): RoleRead or
	// RoleWriter, and nothing else (ErrNoRole). It is a label: the credential
	// is Tokens, which the caller resolved for the role.
	Role Role

	// Tokens is the role's token source, the session's one credential
	// (ErrNoTokens when nil). Open reads no credentials.yaml: the caller
	// resolves the role's source and hands it here, so this package imports
	// neither the cluster client nor the cli.
	Tokens datasphere.TokenSource
}

// Role is the identity a session is opened as (ADR 0024 M3b.10).
type Role int

const (
	// RoleRead is a read made before any consent: the instance's reader
	// (ADR 0024 M3b.11, design D5), on the uploaded-key route or the
	// certificate route, whatever the writer's route; Open refuses a reader
	// on any other route, none among them (ErrReaderRoute).
	RoleRead Role = iota + 1
	// RoleWriter is the instance's writer, opened after the command's
	// consent: the installer's key on the Google-made-key route, and the
	// federated writer on the certificate route.
	RoleWriter
)

// Open's refusals of its options, each farcast's own bug and none a kind of
// the operator's (ADR 0024 M3b.10), made before anything is read.
var (
	// ErrNoTokens is a session given no token source.
	ErrNoTokens = errors.New("storage: a session needs its role's token source, and none was given; " +
		"farcast hands storage a role's token source, never a key's bytes, and never opens it as Application Default Credentials")
	// ErrNoRole is a session that names no role.
	ErrNoRole = errors.New("storage: a session needs its role, the reads' or the writer's")
	// ErrMintNeedsWriter is a mint asked of a session that is not the
	// writer's.
	ErrMintNeedsWriter = errors.New("storage: only the writer creates a bucket or a keyring")
)

// ErrReaderRoute is Open's refusal of a read (RoleRead) of an instance
// whose reader is on no route farcast reads storage as (ADR 0024 M3b.11):
// any route but the uploaded-key route and the certificate route, a record
// that names no reader route, none, among them. Open returns it as
// "instance %q's " and this text, before the provider is opened. The cli
// opens its reads as the reader only on those two routes, and kinds this
// credential_missing.
var ErrReaderRoute = errors.New("reader is on no route farcast reads storage as; nothing was read")

// ErrWriterRoute is Open's refusal of a writer's session (RoleWriter) of an
// instance whose writer is on any route but the certificate route and the
// Google-made-key route, a record that names no writer, or no identity at
// all, among them (ADR 0024 M3b.7, M3b.11): its Google calls are not ones
// farcast makes. Open returns it as "instance %q's " and this text, before
// the provider is opened. The cli refuses such a record first, in words
// naming the route (its googleWriterRefused), and kinds this
// credential_missing.
var ErrWriterRoute = errors.New("writer is on a route whose Google API calls farcast does not make; nothing was read")

// KeyringNotHereError is Open's refusal, for a mint and for a read alike,
// of a session that needs this machine's storage keyring for an instance
// whose recorded bucket was created (its CreatedAt is set) when this
// machine holds none (ADR 0024 M3b.10, the operator's decision D8). That
// bucket's name has held real data, and a keyring made here would hide
// every object it already holds, so nothing makes a fresh one: the
// instance's keyring is copied here with 'farcast storage key import'.
// Open returns it before anything is sent when the record names the
// bucket as created when the call begins. It returns it later in the call
// only when this machine's keys.yaml went away during the call, or on a
// read of a bucket recorded without CreatedAt that another writer
// confirmed meanwhile (openKeyring), under a CreatedThenFailedError when
// the call had created the bucket.
type KeyringNotHereError struct {
	Instance string
}

func (e *KeyringNotHereError) Error() string {
	return fmt.Sprintf("this machine holds no storage keyring for instance %q, whose storage bucket was created; "+
		"copy the instance's keyring here with 'farcast storage key import'", e.Instance)
}

// CreatedThenFailedError is Open's error when the call created this
// machine's keyring, the bucket or both, and then failed: what it created
// stays, and a retry uses it. It carries no key material.
type CreatedThenFailedError struct {
	Instance, Bucket, Location   string
	KeyringMinted, BucketCreated bool
	Notices                      []string
	Err                          error
}

func (e *CreatedThenFailedError) Error() string { return e.Err.Error() }
func (e *CreatedThenFailedError) Unwrap() error { return e.Err }

// ErrReleasing is Open's refusal of a mint (Options.Mint) of an instance
// whose record, as Open reads it from disk at the point of creation, is at
// status deleting, marked cloud_deleted or not (ADR 0024 M3b.13, fix round
// 2, the operator's decision of 2026-12-18, "Re-check on disk"): a release
// deleted, or is to delete, the bucket, and its finish removes the record
// with no cloud call, so a bucket made again would be left billing with no
// record that finds it. Open returns it as it is, before this machine's
// keyring is stat'ed or created, the provider opened or anything sent or
// ensured. Its text names no value; the cli tells it in its own words,
// naming the instance (openStorageWriter). An open with no mint, release's
// own among them, is not refused.
//
// A release can mark the record while Open is under way too, so the mint looks
// again where it makes the bucket (ensureBucket). It is then under a
// CreatedThenFailedError where the call had made the keyring by then, or the
// bucket.
var ErrReleasing = errors.New("storage: the instance is being released, so nothing is created for it")

// Open resolves an instance's storage as opt.Role, with the provider opened
// on opt.Tokens alone (ADR 0024 M3b.10). Its options are checked first,
// before anything is read (ErrNoRole, ErrMintNeedsWriter, ErrNoTokens).
// Then the route of the session's role (ADR 0024 M3b.11): a read goes on
// with the record's reader on the uploaded-key or the certificate route
// and is ErrReaderRoute on any other; a writer's session goes on with the
// record's writer on the Google-made-key or the certificate route and is
// ErrWriterRoute on any other, none among them. Then a mint of a record at
// status deleting is ErrReleasing (ADR 0024 M3b.13, fix round 2): the
// record is the one Open reads from disk here, at the point of creation,
// so a caller whose own copy was loaded before a release marked the record
// is refused too. Then, for a session with a keyring whose record names a
// created bucket or that mints, this machine's keyring, by one stat, whose
// error is returned as it is: with none here for a record whose bucket was
// created, a mint and a read alike are KeyringNotHereError (D8); with none
// here on a mint, the keyring is created and saved (D9). Either way nothing
// has been sent, the provider is not opened yet and the record is as it was.
// Only then the provider, the bucket (ensureBucket), its validation and
// the keyring's load (openKeyring). An error after the call created the
// keyring or the bucket is a CreatedThenFailedError saying what it
// created; one before is returned as it is. It reads no credentials.yaml.
func Open(ctx context.Context, opt Options) (*Session, error) {
	switch {
	case opt.Role != RoleRead && opt.Role != RoleWriter:
		return nil, ErrNoRole
	case opt.Mint && opt.Role != RoleWriter:
		return nil, ErrMintNeedsWriter
	case opt.Tokens == nil:
		// A typed nil is left to the adapter's Config.Check, which the cli's
		// resolver never hands it.
		return nil, ErrNoTokens
	}
	meta, err := opt.Dir.LoadInstanceMetadata(opt.Instance)
	if err != nil {
		return nil, fmt.Errorf("load instance %q: %w", opt.Instance, err)
	}
	if err := roleRouteRefused(meta, opt); err != nil {
		return nil, err
	}
	// ADR 0024 M3b.13, fix round 2: a mint of a record a release left at
	// status deleting, read here from disk, creates nothing, before the
	// keyring's stat and before the provider is opened.
	if opt.Mint && meta.Status == config.InstanceDeleting {
		return nil, ErrReleasing
	}

	// The operator's decisions D8 and D9 (ADR 0024 M3b.10), both local, the
	// record and one stat, before the provider is opened, so neither sends
	// anything or changes the record.
	//
	// D8: no keyring is minted for a bucket the record names as created,
	// since that name has held real data and a fresh keyring would hide
	// every object the bucket already holds.
	//
	// D9: a mint with no keyring here, for a record that names no created
	// bucket, creates and saves the keyring first, then records or creates
	// the bucket. A call that fails after that leaves a keyring the retry
	// loads, so a recorded CreatedAt always means the machine that stamped
	// it made the keyring first, and D8's refusal is true wherever it fires.
	// A bucket recorded without CreatedAt is only an intent, so a mint goes
	// on and makes both.
	session := &Session{Instance: opt.Instance, Location: meta.Region}
	created := BucketCreated(meta)
	if !opt.WithoutKeyring && (created || opt.Mint) {
		exists, err := opt.Dir.InstanceKeyringExists(opt.Instance)
		if err != nil {
			return nil, err
		}
		switch {
		case !exists && created:
			return nil, &KeyringNotHereError{Instance: opt.Instance}
		case !exists:
			if err := createKeyring(opt, session); err != nil {
				return nil, err
			}
		}
	}
	if err := openSession(ctx, opt, meta, session); err != nil {
		return nil, session.createdThenFailed(err)
	}
	return session, nil
}

// roleRouteRefused is Open's gate on the route of the session's role, from
// the record alone (ADR 0024 M3b.11): a read (RoleRead) passes with the
// reader on the uploaded-key or the certificate route, and is
// ErrReaderRoute otherwise; the writer (RoleWriter) passes with the writer
// on the Google-made-key or the certificate route, and is ErrWriterRoute
// otherwise. Each refusal is "instance %q's " and the error's text.
func roleRouteRefused(meta *config.InstanceMetadata, opt Options) error {
	if opt.Role == RoleRead {
		switch route, _ := meta.Identity.RouteOf(config.RoleReader); route {
		case config.RouteUploadedKey, config.RouteCertificate:
			return nil
		}
		return fmt.Errorf("instance %q's %w", opt.Instance, ErrReaderRoute)
	}
	switch route, _ := meta.Identity.RouteOf(config.RoleWriter); route {
	case config.RouteGoogleMadeKey, config.RouteCertificate:
		return nil
	}
	return fmt.Errorf("instance %q's %w", opt.Instance, ErrWriterRoute)
}

// BucketCreated reports whether meta names a bucket that was created: a name
// with its CreatedAt set, which per config.Storage has held real data.
func BucketCreated(meta *config.InstanceMetadata) bool {
	return meta.Storage != nil && meta.Storage.Bucket != "" && !meta.Storage.CreatedAt.IsZero()
}

// openSession is Open from the provider on: the provider, opened on
// opt.Tokens; the bucket (ensureBucket); its validation; and, for a session
// with a keyring, the keyring (openKeyring) and the Store.
func openSession(ctx context.Context, opt Options, meta *config.InstanceMetadata, session *Session) error {
	providerName, err := ProviderFor(meta)
	if err != nil {
		return err
	}
	provider, err := datasphere.Open(providerName, datasphere.Config{
		Tokens:   opt.Tokens,
		Project:  meta.Project,
		Location: meta.Region,
	})
	if err != nil {
		return err
	}
	session.Provider = provider
	if err := ensureBucket(ctx, opt, meta, provider, providerName, session); err != nil {
		return err
	}

	// The enforcement point, and the reason it is here rather than in each
	// command: the recorded bucket is proved to be this instance's before any
	// Store exists to write through it, so tampered local metadata cannot
	// point writes at a stranger's bucket.
	ref := datasphere.BucketRef{Name: session.Bucket, Location: session.Location, Instance: opt.Instance}
	if err := provider.Validate(ctx, ref); err != nil {
		return fmt.Errorf("the recorded storage bucket for %q did not validate: %w", opt.Instance, err)
	}

	if opt.WithoutKeyring {
		return nil
	}
	if err := openKeyring(opt, meta, session); err != nil {
		return err
	}
	store, err := datasphere.NewStore(provider, session.Bucket, session.Keyring)
	if err != nil {
		return err
	}
	session.Store = store
	session.provider = provider
	session.scopes = map[string]*datasphere.Store{}
	return nil
}

// createdThenFailed is err as Open returns it: under a
// CreatedThenFailedError saying what the call created, when it created this
// machine's keyring or the bucket, and as it is otherwise. The keyring is
// never copied into it.
func (s *Session) createdThenFailed(err error) error {
	if !s.KeyringMinted && !s.BucketCreated {
		return err
	}
	return &CreatedThenFailedError{
		Instance: s.Instance, Bucket: s.Bucket, Location: s.Location,
		KeyringMinted: s.KeyringMinted, BucketCreated: s.BucketCreated,
		Notices: slices.Clone(s.Notices), Err: err,
	}
}

// StoreFor returns the Store that owns a logical key.
//
// An instance's storage is not one key space. Objects an application writes
// live under a scope with its OWN name key and KEK, so the master Store cannot
// even compute their stored names — a scoped object read through it comes back
// as "not found", and a listing of it as an integrity failure. Choosing the
// right keyring per key is what makes the module's promise true once scopes
// exist: the bucket plus the keys file reconstruct every logical name.
//
// Keys outside every scope belong to the operator's own master keyring.
func (s *Session) StoreFor(key string) (*datasphere.Store, error) {
	scope, ok := s.Keyring.ScopeOwning(key)
	if !ok {
		return s.Store, nil
	}
	if cached, ok := s.scopes[scope.Name]; ok {
		return cached, nil
	}
	store, err := datasphere.NewStore(s.provider, s.Bucket, scope.Keyring())
	if err != nil {
		return nil, fmt.Errorf("open scope %q: %w", scope.Name, err)
	}
	s.scopes[scope.Name] = store
	return store, nil
}

// KeySpaces returns every (prefix, Store) an instance holds: the master's whole
// key space first, then one per scope.
//
// A listing that consulted only the master would silently omit everything an
// application ever wrote — the objects would be there, billed and irrecoverable
// from the operator's own tooling.
func (s *Session) KeySpaces() ([]KeySpace, error) {
	spaces := []KeySpace{{Prefix: "", Store: s.Store}}
	for _, scope := range s.Keyring.Scopes() {
		store, err := s.StoreFor(scope.Prefix)
		if err != nil {
			return nil, err
		}
		spaces = append(spaces, KeySpace{Prefix: scope.Prefix, Scope: scope.Name, Store: store})
	}
	return spaces, nil
}

// KeySpace is one keyring's view of the bucket.
type KeySpace struct {
	Prefix string
	Scope  string
	Store  *datasphere.Store
}

// ErrNoBucketGrants is OpenBucketGrants' refusal of a storage provider that
// does not implement datasphere.BucketGrants.
var ErrNoBucketGrants = errors.New("storage: the instance's storage provider cannot read or change a bucket's IAM")

// ErrBucketUnproven is matched by State's and Ensure's refusal of a bucket
// whose ownership labels did not prove it the instance's (or could not be
// read): nothing of its policy was read or written. It adds nothing to the
// refusal's text.
var ErrBucketUnproven = errors.New("storage: the bucket's ownership labels did not prove it the instance's")

// unprovenError is that refusal: Validate's error, under its sentence.
type unprovenError struct {
	instance string
	err      error
}

func (e *unprovenError) Error() string {
	return fmt.Sprintf("the recorded storage bucket for %q did not validate: %v", e.instance, e.err)
}

func (e *unprovenError) Unwrap() []error { return []error{e.err, ErrBucketUnproven} }

// Grants is an instance's bucket IAM (ADR 0023 M2.8, design §33, A33-14): the
// read a plan states the keyholder's grant from, and the write that applies
// it; and, since ADR 0024 M3b.11, the write that grants the instance's
// reader its read (EnsureMember). It holds the storage provider alone,
// opened with the token source of whichever role the caller resolved (ADR
// 0024 M3b.10): the plan's for State and the capability check, the
// writer's for Ensure and EnsureMember. No keyring, no Store, nothing
// minted.
type Grants struct {
	provider datasphere.Provider
	grants   datasphere.BucketGrants
	instance string
	location string
}

// OpenBucketGrants opens meta's storage provider with tokens, a role's token
// source (ADR 0024 M3b.10), for its bucket IAM. No token source is
// ErrNoTokens, before the adapter, which has no fallback to Application
// Default Credentials but under Ambient, which farcast never sets; a
// provider without datasphere.BucketGrants is ErrNoBucketGrants. It reads
// nothing and sends nothing: the adapter asks the source for a token on its
// first call.
func OpenBucketGrants(meta *config.InstanceMetadata, tokens datasphere.TokenSource) (*Grants, error) {
	if meta == nil {
		return nil, errors.New("storage: OpenBucketGrants needs the instance's record")
	}
	if tokens == nil {
		return nil, ErrNoTokens
	}
	providerName, err := ProviderFor(meta)
	if err != nil {
		return nil, err
	}
	provider, err := datasphere.Open(providerName, datasphere.Config{
		Tokens:   tokens,
		Project:  meta.Project,
		Location: meta.Region,
	})
	if err != nil {
		return nil, err
	}
	grants, ok := provider.(datasphere.BucketGrants)
	if !ok {
		return nil, ErrNoBucketGrants
	}
	location := meta.Region
	if meta.Storage != nil && meta.Storage.Location != "" {
		location = meta.Storage.Location
	}
	return &Grants{provider: provider, grants: grants, instance: meta.Name, location: location}, nil
}

// validate proves bucket is this instance's, by its ownership labels, before
// its policy is read or written: the installer's role on the project's
// farcast-* buckets would otherwise reach another instance's.
func (g *Grants) validate(ctx context.Context, bucket string) error {
	if bucket == "" {
		// Validate reads no bucket for an empty name, so it would prove
		// nothing.
		return fmt.Errorf("storage: instance %q's bucket IAM needs the bucket's name", g.instance)
	}
	ref := datasphere.BucketRef{Name: bucket, Location: g.location, Instance: g.instance}
	if err := g.provider.Validate(ctx, ref); err != nil {
		return &unprovenError{instance: g.instance, err: err}
	}
	return nil
}

// State proves bucket is the instance's, then reads its policy once
// (datasphere.BucketGrants.GrantState).
func (g *Grants) State(ctx context.Context, bucket string, roles []string, member, shared string) (state, sharedState datasphere.GrantState, sharedRoles []string, err error) {
	if err := g.validate(ctx, bucket); err != nil {
		return "", "", nil, err
	}
	return g.grants.GrantState(ctx, bucket, roles, member, shared)
}

// Ensure proves bucket is the instance's, then grants member the roles and
// removes shared from them (datasphere.BucketGrants.EnsureGrant).
func (g *Grants) Ensure(ctx context.Context, bucket string, roles []string, member, shared string) (bool, error) {
	if err := g.validate(ctx, bucket); err != nil {
		return false, err
	}
	return g.grants.EnsureGrant(ctx, bucket, roles, member, shared)
}

// EnsureMember proves bucket is the instance's, then grants member the
// roles and removes nobody (datasphere.BucketGrants.EnsureMemberGrant; ADR
// 0024 M3b.11): the instance's reader's read of its bucket, which 'farcast
// reader grant' gives as the writer. It opens nothing more than Ensure.
func (g *Grants) EnsureMember(ctx context.Context, bucket string, roles []string, member string) (bool, error) {
	if err := g.validate(ctx, bucket); err != nil {
		return false, err
	}
	return g.grants.EnsureMemberGrant(ctx, bucket, roles, member)
}

// ProviderFor picks the storage provider for an instance, preferring what
// was recorded so a change to the table below cannot repoint an existing
// instance at a different cloud. It is exported for storage deploy's plan
// (ADR 0023 M2.6, A23-43), which renders a first deploy's keyholder with the
// provider the mint will record before anything is minted.
func ProviderFor(meta *config.InstanceMetadata) (string, error) {
	if meta.Storage != nil && meta.Storage.Provider != "" {
		return meta.Storage.Provider, nil
	}
	name, ok := storageProviders[meta.Provider]
	if !ok {
		return "", fmt.Errorf("no storage provider is known for compute provider %q", meta.Provider)
	}
	return name, nil
}

// ensureBucket records a bucket name before creating it, and converges a name
// conflict by minting another — but only while the record is still just an
// intent.
//
// It makes nothing for an instance that a release marked since Open read the
// record (ErrReleasing). A release counts and deletes the bucket its record
// names, and then erases the keys to it, so one made behind its back would
// keep data that nothing can read. The two hold no common lock: the record is
// what each leaves the other. So it is read from disk before anything is made,
// and once the bucket is there: a release that began meanwhile may have deleted
// the bucket, and this request made it anew under the same name.
func ensureBucket(ctx context.Context, opt Options, meta *config.InstanceMetadata, provider datasphere.Provider, providerName string, session *Session) error {
	if opt.Mint {
		now, err := opt.Dir.LoadInstanceMetadata(opt.Instance)
		if err != nil {
			return fmt.Errorf("load instance %q: %w", opt.Instance, err)
		}
		if now.Status == config.InstanceDeleting {
			return ErrReleasing
		}
	}

	// An empty bucket name counts as no storage. mintAndRecord always sets
	// both, so a half-written record should not exist — but treating it as
	// present would hand every Store an empty bucket name and push the failure
	// out to the provider, where it reads as a cloud problem.
	if meta.Storage == nil || meta.Storage.Bucket == "" {
		if !opt.Mint {
			return fmt.Errorf("instance %q has no storage yet; a command that writes will create it", opt.Instance)
		}
		if err := mintAndRecord(opt, meta, providerName); err != nil {
			return err
		}
	}
	session.Bucket = meta.Storage.Bucket
	if meta.Storage.Location != "" {
		session.Location = meta.Storage.Location
	}

	// A command that was not permitted to create anything does not get to
	// create a bucket, whatever the record says — including when the record
	// shows an earlier attempt that never finished. A typo in an instance name
	// must not be able to quietly provision one, and a read-only command
	// against a bucket that does not exist should say so at the ownership
	// check rather than bring it into being.
	//
	// A write command re-ensures even when the bucket is known to exist. That
	// is the defensive ensure the module specifies: it is what converges an
	// instance created before it had storage, and it is where an ownership
	// refusal on a recorded bucket surfaces.
	if !opt.Mint {
		return nil
	}

	for attempt := 1; ; attempt++ {
		bucket, err := provider.EnsureBucket(ctx, datasphere.BucketSpec{
			Name:     meta.Storage.Bucket,
			Instance: opt.Instance,
			Location: session.Location,
		})
		switch {
		case err == nil || errors.Is(err, datasphere.ErrRetentionForced):
			if err != nil {
				session.Notices = append(session.Notices, err.Error())
			}
			if meta.Storage.CreatedAt.IsZero() {
				session.BucketCreated = true
				meta.Storage.CreatedAt = time.Now().UTC().Truncate(time.Second)
				if saveErr := opt.Dir.SaveInstanceMetadata(opt.Instance, meta); saveErr != nil {
					return fmt.Errorf("record the storage bucket for %q: %w", opt.Instance, saveErr)
				}
				// The bucket is there and the record names it, so the release
				// finds it. Nothing is written into it.
				if meta.Status == config.InstanceDeleting {
					return ErrReleasing
				}
			} else if now, err := opt.Dir.LoadInstanceMetadata(opt.Instance); err != nil {
				return fmt.Errorf("load instance %q: %w", opt.Instance, err)
			} else if now.Status == config.InstanceDeleting {
				return ErrReleasing
			}
			session.Bucket = bucket.Ref.Name
			return nil

		case errors.Is(err, datasphere.ErrNotOwned):
			// The distinction this branch turns on. While CreatedAt is empty
			// the recorded name is only an intent, so a global-namespace
			// collision is resolved by minting another. Once it is set, the
			// name has held real data — minting past the refusal would abandon
			// that data under a name nothing points at any more, which is a
			// far worse outcome than stopping.
			if !meta.Storage.CreatedAt.IsZero() {
				return fmt.Errorf("the recorded storage bucket %q for instance %q is refusing this instance's ownership (%w).\n"+
					"This bucket has held data, so FarCast will not mint a replacement and leave it behind. Inspect it in the cloud console before doing anything else",
					meta.Storage.Bucket, opt.Instance, err)
			}
			if !opt.Mint || attempt >= maxMintAttempts {
				return fmt.Errorf("could not claim a storage bucket name for %q after %d attempts: %w", opt.Instance, attempt, err)
			}
			if err := mintAndRecord(opt, meta, providerName); err != nil {
				return err
			}
			session.Bucket = meta.Storage.Bucket

		default:
			// Every other failure keeps the record, so a re-run converges.
			return fmt.Errorf("ensure storage for %q: %w", opt.Instance, err)
		}
	}
}

// mintAndRecord writes a freshly minted bucket name into local state BEFORE
// anything creates it. The suffix exists nowhere else, so a bucket created
// without this record would be billable storage nobody is watching under a
// name nobody can reconstruct. Where the save meets a release's mark, the name
// is taken back, since no bucket is made under it, and it is ErrReleasing.
func mintAndRecord(opt Options, meta *config.InstanceMetadata, providerName string) error {
	name, err := datasphere.MintBucketName(opt.Instance)
	if err != nil {
		return err
	}
	was := meta.Storage
	meta.Storage = &config.Storage{
		Bucket:     name,
		Location:   meta.Region,
		Provider:   providerName,
		RecordedAt: time.Now().UTC().Truncate(time.Second),
	}
	if err := opt.Dir.SaveInstanceMetadata(opt.Instance, meta); err != nil {
		return fmt.Errorf("record the storage bucket for %q: %w", opt.Instance, err)
	}
	if meta.Status == config.InstanceDeleting {
		meta.Storage = was
		_ = opt.Dir.SaveInstanceMetadata(opt.Instance, meta) // a name that stays is one the release finds no bucket under
		return ErrReleasing
	}
	return nil
}

// createKeyring creates this machine's keyring for opt.Instance and saves
// it, for Open's mint (D9): before the provider is opened and before
// anything is sent. The session carries it, with KeyringMinted. A failure
// sends nothing and changes no record.
func createKeyring(opt Options, session *Session) error {
	keyring, err := datasphere.NewKeyring()
	if err != nil {
		return err
	}
	// No application scope is minted here.
	//
	// An instance used to get one shared "app" scope with its keyring, so
	// that "app/" had an owner before anything could be written to it
	// (ADR 0008 decision 9). ADR 0018 decision 5 replaced that with one
	// scope per application, minted by `farcast run` when the application
	// is deployed — which closes the same window for the same reason, and
	// closes it per application: nothing can write into an application's
	// subtree before that application exists.
	//
	// A fresh keyring therefore carries no scopes, and that is a real
	// state rather than an incomplete one: an instance with no
	// applications has no application keys.
	data, err := keyring.Marshal()
	if err != nil {
		return err
	}
	if err := opt.Dir.CreateInstanceKeyring(opt.Instance, data); err != nil {
		return fmt.Errorf("create the storage keyring for %q: %w", opt.Instance, err)
	}
	session.Keyring, session.KeyringMinted = keyring, true
	return nil
}

// openKeyring gives the session the instance's keyring. It never mints: a
// keyring Open minted earlier in this call (createKeyring) is used as it
// is, and otherwise this machine's is loaded.
//
// With none here it refuses. When the record names a created bucket, as
// Open now holds it or as it now stands on disk, the refusal is
// KeyringNotHereError: reachable only when keys.yaml went away during the
// call, or on a read of a bucket recorded without CreatedAt that another
// writer confirmed meanwhile, since Open's own check refuses a record
// that names a created bucket on entry. Otherwise it is the case that
// check leaves: a read, or the writer's open without a mint, of a record
// whose bucket was recorded without CreatedAt, where a write mints the
// keyring and then the bucket.
func openKeyring(opt Options, meta *config.InstanceMetadata, session *Session) error {
	if session.KeyringMinted {
		return nil
	}
	exists, err := opt.Dir.InstanceKeyringExists(opt.Instance)
	if err != nil {
		return err
	}
	if !exists {
		if BucketCreated(meta) || recordNowNamesACreatedBucket(opt) {
			return &KeyringNotHereError{Instance: opt.Instance}
		}
		return fmt.Errorf("instance %q has no storage keyring yet; a command that writes will create it", opt.Instance)
	}

	data, err := opt.Dir.LoadInstanceKeyring(opt.Instance)
	if err != nil {
		return fmt.Errorf("read the storage keyring for %q: %w\n%s", opt.Instance, err, datasphere.KeyLossWarning)
	}
	keyring, err := datasphere.ParseKeyring(data)
	if err != nil {
		return err
	}
	session.Keyring = keyring
	return nil
}

// recordNowNamesACreatedBucket reports whether opt.Instance's record, read
// again from disk, names a created bucket: another writer may have
// confirmed a bucket the call read as an intent. A record that cannot be
// read again names none here, so the refusal keeps its other words.
func recordNowNamesACreatedBucket(opt Options) bool {
	now, err := opt.Dir.LoadInstanceMetadata(opt.Instance)
	return err == nil && BucketCreated(now)
}
