package datasphere

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"reflect"
	"time"
)

// Provider is one cloud's object storage. Every method honours ctx for
// cancellation and deadlines. All object operations take the bucket name
// recorded in the instance's local metadata; names and data are opaque to the
// adapter — encryption happens above, in Store.
//
// Bucket lifecycle sits in the Provider proper rather than in an optional
// capability the way Planck's registry does: Planck's registry is optional
// because a compute cloud without image hosting is still a complete compute
// provider, whereas no object-storage provider is complete without a bucket.
// A bucket's IAM, by contrast, is optional (BucketGrants): an adapter may
// lack it, and a caller then prints the grant for a human to apply.
//
// The concurrency contract, stated here so a second adapter has something to
// conform to rather than inheriting one cloud's accidents:
//
//   - Put on an existing name atomically replaces object and metadata
//     together.
//   - Concurrent Puts to one name yield some single complete write — no torn
//     or merged state. Which writer wins is deliberately unspecified, because
//     GCS and S3 resolve ordering differently and the contract must not
//     promise applications an ordering adapters cannot deliver.
//   - Get concurrent with Put returns a complete prior or new version, never
//     a mix.
//   - A completed Put is visible to subsequent Get and List (strong
//     read-after-write) — the one-call List and the recovery flows rely on it.
//
// GCS and post-2020 S3 provide all four natively. An adapter for a cloud that
// does not cannot satisfy this interface with whole-request operations and
// must say so.
type Provider interface {
	// Name is the provider's stable identifier, e.g. "gcs".
	Name() string

	// Validate confirms the configured credentials are usable. It creates
	// nothing. A zero-value ref is a credentials-only probe; a populated ref
	// additionally verifies the bucket carries FarCast's full ownership
	// labels, including the instance name.
	Validate(ctx context.Context, ref BucketRef) error

	// EnsureBucket idempotently creates the instance's bucket with FarCast's
	// ownership labels and hardened posture. On a name conflict it inspects:
	// a bucket whose labels prove it is this instance's is adopted; a bucket
	// the inspection PROVES is not is refused with ErrNotOwned; an inspection
	// that merely fails (403, timeout, 5xx after retries) is a plain error —
	// never ErrNotOwned, so the caller keeps its record and retries the same
	// name. The adapter never mints a name and never retries under a new one.
	EnsureBucket(ctx context.Context, spec BucketSpec) (*Bucket, error)

	// DeleteBucket verifies full ownership (both labels, including the
	// instance in ref), deletes every object, then deletes the bucket,
	// blocking until removal completes. An absent bucket is success. With
	// ref.OnlyIfEmpty it deletes no object: a bucket that holds one is
	// refused with ErrBucketNotEmpty, by the cloud's own check at the delete.
	DeleteBucket(ctx context.Context, ref BucketRef) error

	// Put stores an object (ciphertext, opaque name) with its small metadata
	// map, atomically — the metadata must never exist without the data or
	// vice versa. Put on an existing name atomically replaces object and
	// metadata together.
	Put(ctx context.Context, bucket string, obj Object) error

	// Get retrieves an object. A missing object is ErrObjectNotFound.
	Get(ctx context.Context, bucket, name string) (*Object, error)

	// List returns the objects under an opaque name prefix, including each
	// object's metadata map and size, paginating internally.
	List(ctx context.Context, bucket, prefix string) ([]ObjectInfo, error)

	// Delete removes an object. Deleting an absent object is not an error.
	Delete(ctx context.Context, bucket, name string) error

	// PutStream stores an object of unbounded size from a reader, atomically:
	// it becomes visible complete or not at all. An interrupted call must not
	// leave anything an operator would be billed for without being told.
	//
	// Streaming is part of the Provider proper rather than an optional
	// capability because optionality here would be fake — every real object
	// store has it (GCS resumable upload, S3 multipart) — and because
	// GetStream is a correctness requirement of Store.List, not a large-file
	// convenience: the name-recovery fallback would otherwise download a whole
	// object to read its header.
	PutStream(ctx context.Context, bucket string, obj StreamObject) error

	// GetStream returns a reader over a byte range of an object; length -1
	// means "to the end of the object". A missing object is ErrObjectNotFound.
	// The caller closes the reader.
	GetStream(ctx context.Context, bucket, name string, offset, length int64) (io.ReadCloser, error)
}

// BucketSpec describes the bucket to ensure. The caller mints and records the
// bucket name before calling — the bucket's random suffix exists nowhere but
// that record — and the adapter never invents one.
type BucketSpec struct {
	Name     string            // full bucket name, already recorded locally
	Instance string            // instance name; stamped into ownership labels
	Location string            // region; must match the instance's region
	Labels   map[string]string // additional cloud resource labels
}

// BucketRef identifies a bucket for teardown or validation. Instance is
// required for the ownership check: the bucket name is NOT invertible to the
// instance name (the name's instance segment may be truncated to fit the
// cloud's length cap), so the caller supplies it from the local record.
//
// OnlyIfEmpty is read by DeleteBucket alone, for a caller that nobody told to
// destroy data. A count made before the delete cannot stand in for it: an
// object written between the two would be destroyed.
type BucketRef struct {
	Name        string
	Location    string
	Instance    string
	OnlyIfEmpty bool
}

// Bucket is an ensured instance bucket.
type Bucket struct {
	Ref BucketRef
}

// Object is a stored blob: ciphertext under an opaque tokenized name, plus a
// small metadata map. The map carries the sealed logical-name mirror, which is
// what lets one list call per page satisfy Store.List without per-object
// fetches. Both GCS custom metadata and S3 user metadata realize the map.
type Object struct {
	Name string
	Data []byte
	Meta map[string]string
}

// StreamObject is an object supplied as a stream. Size is -1 when the length
// is not known up front, which is the normal case for a pipe; an adapter that
// needs a total length is responsible for discovering it.
type StreamObject struct {
	Name string
	Data io.Reader
	Size int64
	Meta map[string]string
}

// ObjectInfo is one listing entry. Size is the stored (ciphertext) size; it
// feeds `storage ls` and usage reporting without new adapter surface.
//
// Created is when the cloud recorded the object. It rides the same listing
// projection at no extra cost and leaks nothing new — creation and access
// timestamps were already among the things the provider observes and this
// module has always said so. It is what makes `storage ls` show an age and
// `storage usage` report a growth rate on its first run rather than its
// second. A provider that does not report one leaves it zero.
type ObjectInfo struct {
	Name    string
	Size    int64
	Created time.Time
	Meta    map[string]string
}

// TokenSource is a source of OAuth 2.0 access tokens, in neutral terms so
// that datasphere imports no authentication library (ADR 0024, D6's wiring);
// planck.TokenSource's twin, mirrored rather than imported. Token returns a
// token's value and its expiry on the wall clock. It never returns an empty
// value or a zero expiry but with an error. It is safe for concurrent use: a
// provider may call it from a background refresh, with a context that carries
// no deadline, so it bounds its own calls.
type TokenSource interface {
	Token(ctx context.Context) (string, time.Time, error)
}

// Config carries credentials and account scoping — the same neutral shape as
// planck.Config, mirrored rather than imported: the storage module must not
// couple to the compute module.
//
// It names exactly one credential: a service-account key (Credentials), a
// token source (Tokens), or, with Ambient, the provider library's own default
// credentials. Check refuses any other combination, so a blank key fails
// closed instead of reaching the machine's Application Default Credentials
// (ADR 0024 M3b.4). farcast never sets Ambient; the in-cluster datasphered
// does, when it is given no key, and runs as its workload identity.
type Config struct {
	Credentials []byte      // a service-account key JSON
	Tokens      TokenSource // a source of access tokens, such as a role's
	// Ambient is the provider library's own default credentials: Application
	// Default Credentials on GCP. Only a process meant to run as its
	// environment's identity sets it.
	Ambient  bool
	Project  string            // GCP project ID / AWS account context
	Location string            // default region
	Extra    map[string]string // provider-specific options
}

// ErrConfigCredentials is a Config that names no credential, or more than
// one. Check wraps it.
var ErrConfigCredentials = errors.New("datasphere: the config's credentials")

// Check refuses a Config that does not name exactly one credential: a key
// and a token source both; Ambient beside either; neither without Ambient; a
// key that is blank; or a token source that is a nil pointer, map, slice,
// channel or function in its interface. It reads nothing and sends nothing.
func (c Config) Check() error {
	hasKey := len(c.Credentials) > 0
	hasTokens := c.Tokens != nil
	switch {
	case hasKey && len(bytes.TrimSpace(c.Credentials)) == 0:
		return fmt.Errorf("%w: the service-account key is blank", ErrConfigCredentials)
	case hasTokens && nilInInterface(c.Tokens):
		return fmt.Errorf("%w: the token source is nil", ErrConfigCredentials)
	case hasKey && hasTokens:
		return fmt.Errorf("%w: both a service-account key and a token source are given; give one", ErrConfigCredentials)
	case c.Ambient && (hasKey || hasTokens):
		return fmt.Errorf("%w: Ambient is set beside a credential; Ambient is for a process given none", ErrConfigCredentials)
	case !hasKey && !hasTokens && !c.Ambient:
		return fmt.Errorf("%w: none is given; give a service-account key or a token source "+
			"(the default credentials are used only under Ambient)", ErrConfigCredentials)
	}
	return nil
}

// nilInInterface reports whether v holds a nil pointer, map, slice, channel,
// function or interface: a typed nil, which an interface's own nil check does
// not see, and which would panic at its first Token.
func nilInInterface(v any) bool {
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Chan, reflect.Func, reflect.Interface:
		return rv.IsNil()
	}
	return false
}

// String renders the config without leaking the credential material, so
// accidental logging (%v/%s) cannot expose the operator's cloud credentials:
// a key by its length, a token source by its presence alone, never formatted.
func (c Config) String() string {
	cred := "<none>"
	if len(c.Credentials) > 0 {
		cred = fmt.Sprintf("<redacted %d bytes>", len(c.Credentials))
	}
	tokens := "<none>"
	if c.Tokens != nil {
		tokens = "<token source>"
	}
	return fmt.Sprintf("Config{Project:%s Location:%s Credentials:%s Tokens:%s Ambient:%t Extra:%v}",
		c.Project, c.Location, cred, tokens, c.Ambient, c.Extra)
}

// GrantState is what a read of a bucket's IAM policy says about one
// principal's grant (ADR 0023 M2.8, design §33, A33-13).
type GrantState string

// The grant states. GrantUnknown is a policy the credential may not read.
const (
	GrantPresent GrantState = "present"
	GrantMissing GrantState = "missing"
	GrantUnknown GrantState = "unknown"
)

// BucketGrants is an optional capability: unlike bucket lifecycle, an
// adapter may lack it. It reads and changes the IAM policy of one bucket, for
// the grant the keyholder's own cloud identity needs.
//
// A grant is held when, for each role, a binding with no condition holds the
// member exactly. A binding with a condition never counts and is never
// rewritten. member is the principal the grant names; shared is the
// principal it replaces, which every instance in the project shares.
//
// Neither method proves the bucket is the instance's: the caller validates
// its ownership labels first (Provider.Validate).
type BucketGrants interface {
	// GrantState reads the policy once. state is member's: GrantPresent when
	// every role holds it. sharedRoles are the roles, in roles' order, whose
	// binding with no condition holds shared, and sharedState is
	// GrantPresent exactly when there is one. A policy the credential may not
	// read is GrantUnknown for both, with no error.
	GrantState(ctx context.Context, bucket string, roles []string, member, shared string) (state, sharedState GrantState, sharedRoles []string, err error)

	// EnsureGrant makes every role hold member, and no role's binding with
	// no condition hold shared, in at most two policy writes, each carrying
	// the etag of the read it was built from. After a second write refused
	// as stale it reads once more and writes nothing. It reports changed
	// when it sent a write and the policy holds the grant: a write refused
	// as stale may be its own, landed with its answer lost, so a grant a
	// read after one finds done is reported as a change too; a grant found
	// done before any write is not.
	//
	// Its errors:
	//   - ErrPolicyUnconfirmed, when a write may have landed unseen: a write
	//     no answer settles (cancelled in flight, a transport failure,
	//     retries of a 429 or a 5xx given up, a response over the cap), a
	//     refusal other than a 409 or a 412 of a write one of whose earlier
	//     attempts failed in transport, failed reading its body, or got a
	//     5xx, or, after any write was sent, a read that failed, or a read
	//     it would write from that came without an etag or held a policy it
	//     could not build. A failed read's own error stays wrapped too,
	//     ErrPermissionDenied included, so a caller checks
	//     ErrPolicyUnconfirmed first. The read after the second stale write
	//     writes nothing, so its etag is not needed: done there is a change,
	//     not done is ErrPolicyChanged;
	//   - ErrPermissionDenied, for the credential's refusal of a read, or
	//     of a write none of whose earlier attempts failed in transport,
	//     failed reading its body, or got a 5xx;
	//   - ErrPolicyChanged, when both writes were refused as stale and the
	//     read after them finds the grant not done;
	//   - ErrPolicyRejected, for any other refusal of such a write.
	//
	// A refusal other than a 409 or a 412 settles a write, as one that did
	// not change the policy, only when none of its earlier attempts failed
	// in transport, failed reading its body, or got a 5xx. One case is not
	// detected: a write of its own that landed with its answer lost and
	// that another writer then undid before a read found the grant not
	// done. A later refusal, or ErrPolicyChanged, then keeps its own
	// sentinel.
	EnsureGrant(ctx context.Context, bucket string, roles []string, member, shared string) (changed bool, err error)

	// EnsureMemberGrant is EnsureGrant with no shared principal (ADR 0024
	// M3b.11): it makes every role hold member and removes nobody, with
	// EnsureGrant's writes, etags, retries and errors. It is the grant
	// 'farcast reader grant' gives the instance's reader, which replaces no
	// principal every instance shares.
	EnsureMemberGrant(ctx context.Context, bucket string, roles []string, member string) (changed bool, err error)
}
