package planck

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// ErrRegistryUnsupported is returned when a provider has no instance registry.
//
// RegistryProvider is optional, so callers type-assert a Provider and return
// this when the assertion fails. Failing here — at install, on the operator's
// machine — is far better than the alternative: a cluster that only reveals it
// has nowhere to pull images from when the first Pod hits ImagePullBackOff.
var ErrRegistryUnsupported = errors.New("planck: provider does not support an instance registry")

// RegistryProvider is an optional Provider capability: the per-instance
// container image registry the instance owns (ADR 0007).
//
// It exists because zero-central-dependency forbids the instance from pulling
// its own system images out of a feed a third party controls — that would make
// FarCast's security boundary depend on someone else's artifact server. Instead
// each instance owns a registry inside its own cloud project, the operator's
// machine builds from Git and pushes to it, and only the instance's own cluster
// pulls from it.
//
// The surface is deliberately three methods wide, and what it promises is an
// image-path *prefix* plus a credential — not "one repository object". That is
// what lets a future ECR adapter (repo-per-image, no single container resource)
// realize the same contract without changing any caller.
//
// A cloud whose adapter cannot host images stays a perfectly valid Provider;
// callers degrade with ErrRegistryUnsupported rather than losing the cluster
// lifecycle.
type RegistryProvider interface {
	// EnsureRegistry idempotently creates the instance's registry and grants
	// the cluster's nodes read access to it. Safe to call repeatedly.
	//
	// Repeatable by design: `farcast install` ensures the registry once, and
	// every later deploying command re-ensures it after its consent (ADR 0024
	// M3b.9), so an instance whose record names no registry converges on its
	// next consented deploy instead of breaking; a reconnect does not ensure
	// it.
	EnsureRegistry(ctx context.Context, spec RegistrySpec) (*Registry, error)

	// DeleteRegistry removes the registry and everything in it. Deleting an
	// absent registry is not an error (idempotent teardown).
	//
	// Nothing sovereign is lost: every image in it is derivable from Git. What
	// would be lost by *keeping* it is money — a registry that outlives its
	// instance is billable storage nobody is watching, which the cost pillar
	// does not tolerate.
	DeleteRegistry(ctx context.Context, ref RegistryRef) error

	// RegistryToken mints a short-lived credential for pushing to and pulling
	// from the instance's registry.
	//
	// Short-lived and in-process is the contract, not an implementation
	// detail: the caller pushes with it and drops it. It is never written to a
	// container engine's credential store, a temp file, or a command line —
	// a push credential for the instance's registry is a supply-chain foothold
	// on everything the cluster runs.
	RegistryToken(ctx context.Context) (RegistryToken, error)
}

// RegistrySpec describes the registry to ensure.
type RegistrySpec struct {
	Name     string            // instance name; the registry is named for it
	Location string            // region; the provider default applies if empty
	Cluster  ClusterRef        // the cluster whose nodes must be able to pull
	Labels   map[string]string // optional cloud resource labels
	// NodeServiceAccount is the email of the account the cluster's nodes run
	// as, as ClusterSpec names it: the instance's dedicated node account,
	// required. The pull grant names it, and the provider looks up nothing
	// to find the nodes' identity. Empty is refused, before anything is
	// sent (ClusterSpec.NodeServiceAccount).
	NodeServiceAccount string
}

// RegistryRef identifies a registry for teardown.
type RegistryRef struct {
	Name     string
	Location string
}

// Registry is an ensured instance registry.
type Registry struct {
	Ref    RegistryRef
	Prefix string // image-path prefix, e.g. us-central1-docker.pkg.dev/proj/farcast-x
	Puller string // principal granted pull access, recorded for transparency
}

// RegistryToken is a short-lived registry credential. Password is sensitive.
type RegistryToken struct {
	Username string
	Password string
	Expiry   time.Time
}

// String renders the token without leaking the password, so accidental logging
// (%v/%s) cannot expose a credential that can push images into the instance's
// registry — the one place from which the cluster runs code.
func (t RegistryToken) String() string {
	pw := "<none>"
	if t.Password != "" {
		pw = fmt.Sprintf("<redacted %d bytes>", len(t.Password))
	}
	return fmt.Sprintf("RegistryToken{Username:%s Password:%s Expiry:%s}",
		t.Username, pw, t.Expiry.Format(time.RFC3339))
}

// GrantState is what a read of an IAM policy says about one principal's
// grant (design §33, A33-12).
type GrantState string

// The grant states. GrantUnknown is a policy the credential may not read.
const (
	GrantPresent GrantState = "present"
	GrantMissing GrantState = "missing"
	GrantUnknown GrantState = "unknown"
)

// GrantReader is an optional, read-only capability (design §33): what the
// instance's registry grants. Callers type-assert it on a Provider, as they
// assert RegistryProvider, and a provider without it leaves every grant
// unknown. RegistryProvider stays three methods wide.
//
// It reads and never writes. The builder's push grant is printed for a human
// to run and never applied: push access to the one registry the instance runs
// from is a decision for a human, once.
type GrantReader interface {
	// ProjectNumber is the number of the provider's project, which the
	// principals of its workload identities are named by, read on each call
	// and never recorded. Since ADR 0024 M3b.11 farcast's plans no longer
	// call it: the plans name principals by the number the instance's record
	// holds, which on the certificate route every exchange's audience embeds
	// [inf]. Since M3b.14 its one caller in farcast is install on fallback 3,
	// which reads it once as the Google-made key's writer and holds the
	// setup line's number to it before it records the number. EnsureRegistry
	// does not read it: the pull grant names the node account's email.
	ProjectNumber(ctx context.Context) (int64, error)

	// RegistryGrant reads the IAM policy of the registry ref names, as
	// DeleteRegistry resolves it, once. state is member's: GrantPresent when
	// a binding of role with no condition holds it. sharedState is the same
	// observation of shared, the principal every instance in the project
	// shares. A binding with a condition never counts. A policy the
	// credential may not read is GrantUnknown for both, with no error.
	RegistryGrant(ctx context.Context, ref RegistryRef, role, member, shared string) (state, sharedState GrantState, err error)
}

// ErrRegistryRefused reports that the cloud refused this credential a read
// of the registry itself (RegistryReaderAccess.RegistryReadable): a 401 or
// a 403, the credential's answer and not the registry's state, such as a
// grant not yet in effect while IAM propagates.
var ErrRegistryRefused = errors.New("planck: the cloud refused this credential the instance's registry")

// RegistryReaderAccess is an optional capability (ADR 0024 M3b.11): the
// grant that lets the instance's reader read its registry, and a read that
// shows the reader can. Callers type-assert it on a Provider, as they
// assert GrantReader, and a provider without it grants nothing.
//
// Only 'farcast reader grant' calls it, after it has verified the reader
// read-only: GrantRegistryRole as the instance's writer, RegistryReadable
// as the reader. EnsureRegistry calls neither, and grants the reader
// nothing.
type RegistryReaderAccess interface {
	// GrantRegistryRole makes an unconditional binding of role hold member
	// on the registry ref names, resolved as DeleteRegistry resolves it, in
	// one read-modify-write of its IAM policy carrying the read's etag. It
	// writes only when the policy does not hold the grant yet, keeps every
	// other binding, and reports whether it wrote. An empty role, and a
	// member that is not "serviceAccount:<email>", are refused before
	// anything is sent.
	GrantRegistryRole(ctx context.Context, ref RegistryRef, role, member string) (changed bool, err error)

	// RegistryReadable reads the registry ref names, as DeleteRegistry
	// resolves it, once, and changes nothing. A 401 or a 403 wraps
	// ErrRegistryRefused; a registry that does not exist is an error of its
	// own.
	RegistryReadable(ctx context.Context, ref RegistryRef) error
}
