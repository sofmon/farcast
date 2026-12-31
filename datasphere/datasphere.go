// Package datasphere is FarCast's storage abstraction over cloud object
// storage. It exposes a single cloud-agnostic Provider interface for bucket
// and object lifecycle, a small registry so adapters (GCS first; S3 later)
// self-register and are reached through Open, and — above both — the
// encrypting Store, which is the only code in FarCast that holds storage
// plaintext or logical object names together with the ability to reach a
// cloud.
//
// The layering is the security boundary, not a convenience: every Provider
// receives ciphertext under opaque tokenized names, so "the cloud provider
// sees only encrypted blobs" is a structural fact no adapter can violate
// rather than a promise each adapter must keep.
//
// See README.md in this directory for the specification.
package datasphere

import (
	"errors"
	"fmt"
	"sort"
	"sync"

	"github.com/sofmon/farcast/datasphere/internal/crypto"
)

// Error sentinels callers branch on. The SDK's storage errors (3.2) map onto
// these rather than inventing a parallel vocabulary.
var (
	// ErrObjectNotFound reports that no object is stored under that logical
	// key.
	ErrObjectNotFound = errors.New("datasphere: object not found")

	// ErrIntegrity reports that a stored blob failed authentication — it was
	// modified, corrupted, truncated, or swapped. No plaintext is returned
	// with it, ever.
	ErrIntegrity = crypto.ErrIntegrity

	// ErrForeignObject reports that an object's sealed name could not be
	// opened with this keyring's name key.
	//
	// It is deliberately NOT ErrIntegrity, which is what this path used to
	// return. Opening a sealed name is an AEAD open, so a wrong key and a
	// damaged header are cryptographically indistinguishable — but they are
	// not equally likely, and they have opposite remedies. An instance holds
	// several key spaces (the master keyring and one per scope), every
	// listing that spans them asks each in turn, and each is expected to fail
	// on the others' objects. Reporting that routine, by-design outcome as
	// "stored data failed integrity check" sends an operator hunting for
	// corruption in a system whose entire premise is that the cloud cannot
	// tamper with their data.
	//
	// Found on the Phase 4.3 walk, where exactly one object triggered it and
	// nothing whatsoever was wrong.
	ErrForeignObject = errors.New("datasphere: this keyring did not write that object")

	// ErrUnknownKey reports that a blob names a key ID absent from the
	// keyring. Two causes are indistinguishable from here: the header was
	// tampered with (the key ID is cloud-writable bytes, read before any
	// authentication can run) or the keyring is stale.
	//
	// Because the adversary picks which of the two an operator sees — one bit
	// of the key ID converts either into the other — no message on this path
	// may instruct a destructive recovery. Restoring a keys file is
	// merge-only (see Keyring.Merge): a stale keyring written over the live
	// one destroys every key appended since the backup, which is precisely
	// the key-loss catastrophe a tampering cloud would be steering towards.
	ErrUnknownKey = crypto.ErrUnknownKey

	// ErrTooLarge reports that a plaintext exceeds the object cap. Streaming
	// for large objects arrives with 3.3's `storage cp` as a chunked v2 blob
	// format behind the version byte.
	ErrTooLarge = crypto.ErrTooLarge

	// ErrInvalidKey reports a malformed logical key: empty, over the byte
	// cap, over the segment cap, carrying an empty segment, or ending in "/".
	ErrInvalidKey = crypto.ErrInvalidKey

	// ErrNotOwned reports that a bucket was inspected and the inspection
	// PROVED it is not this instance's — refused for both adoption and
	// deletion.
	//
	// An inspection that merely fails (403, or 429/5xx/timeout after the
	// adapter's retries) is a plain error, never this: conflating "proven
	// foreign" with "could not inspect" is how an ensure orphans its own
	// billable bucket behind a freshly minted name.
	ErrNotOwned = errors.New("datasphere: bucket is not this instance's")

	// ErrBucketNotFound reports that a bucket was inspected and PROVEN absent,
	// as distinct from an inspection that merely failed — the same distinction
	// ErrNotOwned draws, for the same reason.
	//
	// It exists because teardown needs it. DeleteBucket treats an absent bucket
	// as success, but a caller that validates first would never reach that: a
	// free, already-deleted bucket would permanently block the teardown of the
	// billable cluster beside it, and "re-run once it can be reached" would
	// name a condition that never arrives. A proven-absent bucket is nothing to
	// gate on and nothing to delete; an unreachable one is still a reason to
	// stop.
	ErrBucketNotFound = errors.New("datasphere: bucket does not exist")

	// ErrBucketNotEmpty reports that the cloud refused to delete a bucket that
	// was to be deleted only if it is empty (BucketRef.OnlyIfEmpty). The bucket
	// and what it holds are there as before.
	ErrBucketNotEmpty = errors.New("datasphere: bucket is not empty")

	// ErrRetentionForced reports that the cloud is holding — and billing for —
	// copies of objects the operator ordered destroyed, because a policy
	// outside FarCast's control forces a soft-delete retention window that the
	// adapter could not reset.
	//
	// It is deliberately delivered as an error accompanying a SUCCESSFUL
	// operation: EnsureBucket returns a usable Bucket with it, and DeleteBucket
	// returns it once the bucket is genuinely gone. A caller that classifies it
	// warns the operator and proceeds; a caller that does not treats it as a
	// failure and retries, which is harmless because every operation it
	// accompanies is idempotent. Both behaviours are safe, and neither reports
	// "nothing left billing" while retained copies bill for days.
	//
	//	if err := p.DeleteBucket(ctx, ref); err != nil {
	//		if !errors.Is(err, datasphere.ErrRetentionForced) {
	//			return err // the bucket may still exist; keep the record
	//		}
	//		warn(err) // deleted, but the cloud is still holding ciphertext
	//	}
	ErrRetentionForced = errors.New("datasphere: the cloud retains deleted objects")

	// ErrPermissionDenied reports that the cloud refused this credential a
	// read or a change of a bucket's IAM policy (BucketGrants): a 403, which
	// is the credential's answer and not the bucket's state.
	ErrPermissionDenied = errors.New("datasphere: the cloud refused this credential")

	// ErrPolicyChanged reports that a bucket's IAM policy changed between its
	// read and each of the writes built from it, and that a read after the
	// last write found the grant not done (BucketGrants.EnsureGrant): the
	// policy does not hold the grant.
	ErrPolicyChanged = errors.New("datasphere: the bucket's IAM policy changed while it was written")

	// ErrPolicyRejected reports that the cloud answered a write of a
	// bucket's IAM policy with a refusal that is neither the credential's
	// (ErrPermissionDenied) nor a stale read's (ErrPolicyChanged), such as
	// a member it does not accept, or a redirect
	// (BucketGrants.EnsureGrant). It is reported only when none of the
	// write's earlier attempts failed in transport, failed reading its
	// body, or got a 5xx, so the refused write did not change the policy;
	// after one, the refusal is ErrPolicyUnconfirmed.
	ErrPolicyRejected = errors.New("datasphere: the cloud refused the new IAM policy")

	// ErrPolicyUnconfirmed reports that a write of a bucket's IAM policy was
	// sent and may have taken effect unseen (BucketGrants.EnsureGrant): a
	// write no answer settles (it was cancelled in flight, failed in
	// transport, was answered only with 429s or 5xxs until the retries gave
	// up, or got a response over the cap); a refusal other than a 409 or a
	// 412 of a write one of whose earlier attempts failed in transport,
	// failed reading its body, or got a 5xx; or, after any write was sent,
	// a read that failed, or a read it would write from that came without
	// an etag or held a policy it could not build. The read after the
	// second stale write writes nothing, so its etag is not needed: done
	// there is a change, not done is ErrPolicyChanged. It wraps the later
	// failure's or the refusal's own error, ErrPermissionDenied included
	// for a read, so it is checked first. A read of the policy says whether
	// the write took effect.
	ErrPolicyUnconfirmed = errors.New("datasphere: a write of the bucket's IAM policy was sent, and whether it took effect is not known")
)

// Factory builds a Provider from its configuration.
type Factory func(cfg Config) (Provider, error)

var (
	registryMu sync.RWMutex
	registry   = map[string]Factory{}
)

// Register adds a provider factory under name. Adapters call it from their
// init(). It panics on an empty name, a nil factory, or a duplicate — all
// programmer errors.
func Register(name string, f Factory) {
	if name == "" || f == nil {
		panic("datasphere: Register requires a non-empty name and non-nil factory")
	}
	registryMu.Lock()
	defer registryMu.Unlock()
	if _, dup := registry[name]; dup {
		panic("datasphere: duplicate provider " + name)
	}
	registry[name] = f
}

// Open constructs the registered provider named name with cfg.
func Open(name string, cfg Config) (Provider, error) {
	registryMu.RLock()
	f, ok := registry[name]
	registryMu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("datasphere: unknown provider %q (registered: %v); did you blank-import datasphere/providers?", name, Providers())
	}
	return f(cfg)
}

// Providers returns the registered provider names, sorted.
func Providers() []string {
	registryMu.RLock()
	defer registryMu.RUnlock()
	names := make([]string, 0, len(registry))
	for n := range registry {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}
