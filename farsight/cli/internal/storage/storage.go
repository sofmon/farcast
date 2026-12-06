// Package storage resolves an instance into usable DataSphere storage: the
// cloud provider from the recorded credentials, the bucket from the recorded
// name, and the encrypting Store from the local keyring.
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
	"strings"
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
	// bucket, or both. Read-only commands leave it false so that a typo in an
	// instance name cannot quietly provision anything.
	Mint bool
}

// ErrCertificateRoute is Open's refusal of an instance whose writer is on the
// certificate route (ADR 0024 M3b.7): there storage's writes are made as the
// writer from M3b.10 and its reads as the reader from M3b.11 (design D5),
// and credentials.yaml is not read. Open returns it as "instance %q's " and
// this text, which is the cli's own refusal of the same instance word for
// word (its msgGoogleFromM3b10, since ADR 0024 M3b.9), so either layer
// refusing reads the same. The cli kinds it credential_missing.
var ErrCertificateRoute = errors.New("Google API calls for storage, secrets and release on the certificate route are not made before M3b.10; the installer's key was not read")

// ErrWriterRoute is Open's refusal of an instance whose writer is on any
// route but the certificate route and the Google-made-key route, a record
// that names no writer, or no identity at all, among them (ADR 0024 M3b.7):
// the installer's key in credentials.yaml serves the writer on the
// Google-made-key route alone, and is not read. Open returns it as
// "instance %q's " and this text. The cli refuses such a record first, in
// words naming the route (its googleAPIRefused), and kinds this
// credential_missing.
var ErrWriterRoute = errors.New("writer is not on the google_made_key route, so its Google API calls are not made with the installer's key; the installer's key was not read")

// Open resolves an instance's storage. Only a record whose writer is on the
// Google-made-key route reaches credentials.yaml: the certificate route is
// refused with ErrCertificateRoute, and every other writer route, or none,
// with ErrWriterRoute.
func Open(ctx context.Context, opt Options) (*Session, error) {
	meta, err := opt.Dir.LoadInstanceMetadata(opt.Instance)
	if err != nil {
		return nil, fmt.Errorf("load instance %q: %w", opt.Instance, err)
	}
	switch route, _ := meta.Identity.RouteOf(config.RoleWriter); route {
	case config.RouteGoogleMadeKey:
		// The one route the installer's key serves: go on to credentials.yaml.
	case config.RouteCertificate:
		return nil, fmt.Errorf("instance %q's %w", opt.Instance, ErrCertificateRoute)
	default:
		return nil, fmt.Errorf("instance %q's %w", opt.Instance, ErrWriterRoute)
	}
	creds, err := opt.Dir.LoadInstanceCredentials(opt.Instance)
	if err != nil {
		return nil, fmt.Errorf("load credentials for %q: %w", opt.Instance, err)
	}

	providerName, err := ProviderFor(meta)
	if err != nil {
		return nil, err
	}
	provider, err := datasphere.Open(providerName, datasphere.Config{
		Credentials: []byte(creds.ServiceAccountKey),
		Project:     meta.Project,
		Location:    meta.Region,
	})
	if err != nil {
		return nil, err
	}

	session := &Session{Instance: opt.Instance, Location: meta.Region, Provider: provider}
	if err := ensureBucket(ctx, opt, meta, provider, providerName, session); err != nil {
		return nil, err
	}

	// The enforcement point, and the reason it is here rather than in each
	// command: the recorded bucket is proved to be this instance's before any
	// Store exists to write through it, so tampered local metadata cannot
	// point writes at a stranger's bucket.
	ref := datasphere.BucketRef{Name: session.Bucket, Location: session.Location, Instance: opt.Instance}
	if err := provider.Validate(ctx, ref); err != nil {
		return nil, fmt.Errorf("the recorded storage bucket for %q did not validate: %w", opt.Instance, err)
	}

	if opt.WithoutKeyring {
		return session, nil
	}
	if err := openKeyring(opt, session); err != nil {
		return nil, err
	}
	store, err := datasphere.NewStore(provider, session.Bucket, session.Keyring)
	if err != nil {
		return nil, err
	}
	session.Store = store
	session.provider = provider
	session.scopes = map[string]*datasphere.Store{}
	return session, nil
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
// it. It holds the storage provider alone, opened with the installer's key:
// no keyring, no Store, nothing minted.
type Grants struct {
	provider datasphere.Provider
	grants   datasphere.BucketGrants
	instance string
	location string
}

// OpenBucketGrants opens meta's storage provider with serviceAccountKey for
// its bucket IAM. A blank key is refused here, before the adapter, which
// since ADR 0024 M3b.4 refuses one too and has no fallback to Application
// Default Credentials but under Ambient, which farcast never sets; a provider
// without datasphere.BucketGrants is ErrNoBucketGrants. It reads nothing and sends
// nothing: the adapter resolves its credential on its first call.
func OpenBucketGrants(meta *config.InstanceMetadata, serviceAccountKey string) (*Grants, error) {
	if meta == nil {
		return nil, errors.New("storage: OpenBucketGrants needs the instance's record")
	}
	if strings.TrimSpace(serviceAccountKey) == "" {
		return nil, fmt.Errorf("storage: instance %q's bucket IAM needs the installer's service-account key, and none was given; "+
			"farcast never reads or changes it as Application Default Credentials", meta.Name)
	}
	providerName, err := ProviderFor(meta)
	if err != nil {
		return nil, err
	}
	provider, err := datasphere.Open(providerName, datasphere.Config{
		Credentials: []byte(serviceAccountKey),
		Project:     meta.Project,
		Location:    meta.Region,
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
func ensureBucket(ctx context.Context, opt Options, meta *config.InstanceMetadata, provider datasphere.Provider, providerName string, session *Session) error {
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
// name nobody can reconstruct.
func mintAndRecord(opt Options, meta *config.InstanceMetadata, providerName string) error {
	name, err := datasphere.MintBucketName(opt.Instance)
	if err != nil {
		return err
	}
	meta.Storage = &config.Storage{
		Bucket:     name,
		Location:   meta.Region,
		Provider:   providerName,
		RecordedAt: time.Now().UTC().Truncate(time.Second),
	}
	if err := opt.Dir.SaveInstanceMetadata(opt.Instance, meta); err != nil {
		return fmt.Errorf("record the storage bucket for %q: %w", opt.Instance, err)
	}
	return nil
}

// openKeyring loads the instance's keyring, minting one when permitted.
func openKeyring(opt Options, session *Session) error {
	exists, err := opt.Dir.InstanceKeyringExists(opt.Instance)
	if err != nil {
		return err
	}
	if !exists {
		if !opt.Mint {
			return fmt.Errorf("instance %q has no storage keyring yet; a command that writes will create it", opt.Instance)
		}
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
