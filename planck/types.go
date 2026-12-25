package planck

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"reflect"
	"time"
)

// Provider manages the lifecycle of a managed Kubernetes cluster on one
// cloud. Every method honours ctx for cancellation and deadlines; cluster
// operations are minutes-long, so callers pass a ctx with a generous timeout.
type Provider interface {
	// Name is the provider's stable identifier, e.g. "gke".
	Name() string

	// Validate confirms the configured credential's token is usable and that
	// it may read the project's clusters: on GKE, one project-level list of
	// them. It does not prove that the credential may create or delete
	// anything, and it creates nothing.
	Validate(ctx context.Context) error

	// CreateCluster provisions a cluster from spec and blocks until it is
	// ready to accept workloads. If a cluster with the same name and location
	// already exists, it returns that cluster rather than failing, with
	// Created false. A provider
	// that cannot hold a cluster to FarCast's isolation — the GKE adapter's
	// system-only logging (ADR 0019) — returns an error, not the cluster.
	CreateCluster(ctx context.Context, spec ClusterSpec) (*Cluster, error)

	// ClusterStatus reports the current state of the referenced cluster, or
	// ErrClusterNotFound if it does not exist.
	ClusterStatus(ctx context.Context, ref ClusterRef) (ClusterStatus, error)

	// DeleteCluster tears the cluster down and blocks until removal completes.
	// Deleting an absent cluster is not an error (idempotent cleanup).
	DeleteCluster(ctx context.Context, ref ClusterRef) error
}

// ClusterSpec is a cloud-neutral description of the cluster to create. Most
// fields are optional; the adapter fills sensible defaults.
//
// There is no node-count or machine-size field: FarCast provisions GKE
// Autopilot clusters (see docs/adr/0003-gke-autopilot.md), where the platform
// manages nodes and compute is auto-provisioned from Pod requests.
type ClusterSpec struct {
	Name     string            // DNS-label, required
	Location string            // provider-specific (GKE region); default applied if empty
	Version  string            // optional Kubernetes version; provider default if empty
	Labels   map[string]string // optional cloud resource labels
	// NodeServiceAccount is the email of the service account the cluster's
	// nodes run as: the instance's dedicated node account (ADR 0024, D4),
	// required. Empty is refused, before anything is sent, and so is one
	// that is not an account of the configured project, and a cluster, made
	// or found, whose nodes read back as another. The provider's default
	// node identity, the project's default compute account on GKE, is never
	// used.
	NodeServiceAccount string
	// Progress, when it is set, is told of a CreateCluster under way, from
	// the goroutine that called it, which waits for it to return. It decides
	// nothing, and only CreateCluster calls it. A provider may tell nothing.
	Progress func(CreateProgress)
}

// ClusterRef identifies a cluster for status and delete operations.
type ClusterRef struct {
	Name     string
	Location string
}

// Cluster is a provisioned cluster and where to reach it. It carries no
// credential: the caller reaches the endpoint with its own.
type Cluster struct {
	Ref      ClusterRef
	Status   ClusterStatus
	Endpoint string // Kubernetes API server endpoint
	// SystemLogsOnly is set by a provider that has read the cluster back and
	// found it configured to send the cloud's logging service only the
	// provider's mandatory system logs — not applications' stdout and stderr.
	// That is the provider's word about its configuration, not an observation
	// of what it sends; M2's walk found it honoured on Autopilot (ADR 0019). False
	// means not verified, not merely "off".
	SystemLogsOnly bool
	// Created is set by a provider whose CreateCluster created the cluster in
	// that call. It is false when the provider found a cluster already under
	// the name and returned it, which another machine may have created and
	// written to. Its zero value fails closed: a caller treats a cluster as
	// new only on the provider's word (farcast install warns when it is not
	// set; ADR 0023 M2.7, M2.9a).
	Created bool
}

// String renders the cluster's Ref, Status and Endpoint. It redacts
// nothing: a Cluster carries no credential.
func (c Cluster) String() string {
	return fmt.Sprintf("Cluster{Ref:%s/%s Status:%s Endpoint:%s}",
		c.Ref.Location, c.Ref.Name, c.Status, c.Endpoint)
}

// ClusterStatus is the FarCast-normalised lifecycle state of a cluster.
type ClusterStatus string

const (
	StatusProvisioning ClusterStatus = "provisioning"
	StatusRunning      ClusterStatus = "running"
	StatusDeleting     ClusterStatus = "deleting"
	StatusError        ClusterStatus = "error"
	StatusUnknown      ClusterStatus = "unknown"
)

// TokenSource is a source of OAuth 2.0 access tokens, in neutral terms so
// that planck imports no authentication library (ADR 0024, D6's wiring).
// Token returns a token's value and its expiry on the wall clock. It never
// returns an empty value or a zero expiry but with an error. It is safe for
// concurrent use: a provider may call it from a background refresh, with a
// context that carries no deadline, so it bounds its own calls.
type TokenSource interface {
	Token(ctx context.Context) (string, time.Time, error)
}

// Config carries credentials and account scoping for a provider. Fields are
// interpreted per provider — see each adapter.
//
// It names exactly one credential: a service-account key (Credentials), a
// token source (Tokens), or, with Ambient, the provider library's own default
// credentials. Check refuses any other combination, so a blank key fails
// closed instead of reaching the machine's Application Default Credentials
// (ADR 0024 M3b.4). farcast never sets Ambient (TestCLINeverSetsAmbient).
type Config struct {
	Credentials []byte      // a service-account key JSON
	Tokens      TokenSource // a source of access tokens, such as a role's
	// Ambient is the provider library's own default credentials: Application
	// Default Credentials on GCP. Only a process meant to run as its
	// environment's identity sets it, such as a harness given no key.
	Ambient  bool
	Project  string            // GCP project ID / AWS account context
	Location string            // default region or zone
	Extra    map[string]string // provider-specific options
}

// ErrConfigCredentials is a Config that names no credential, or more than
// one. Check wraps it.
var ErrConfigCredentials = errors.New("planck: the config's credentials")

// Check refuses a Config that does not name exactly one credential: a key
// and a token source both; Ambient beside either; neither without Ambient; a
// key that is blank; or a token source that is a nil pointer, map, slice,
// channel or function in its interface. It reads nothing and sends nothing.
func (c Config) Check() error {
	return checkCredentials(c.Credentials, c.Tokens, c.Ambient)
}

// checkCredentials is Check's rule, over the three fields alone.
func checkCredentials(key []byte, tokens TokenSource, ambient bool) error {
	hasKey := len(key) > 0
	hasTokens := tokens != nil
	switch {
	case hasKey && len(bytes.TrimSpace(key)) == 0:
		return fmt.Errorf("%w: the service-account key is blank", ErrConfigCredentials)
	case hasTokens && nilInInterface(tokens):
		return fmt.Errorf("%w: the token source is nil", ErrConfigCredentials)
	case hasKey && hasTokens:
		return fmt.Errorf("%w: both a service-account key and a token source are given; give one", ErrConfigCredentials)
	case ambient && (hasKey || hasTokens):
		return fmt.Errorf("%w: Ambient is set beside a credential; Ambient is for a process given none", ErrConfigCredentials)
	case !hasKey && !hasTokens && !ambient:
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

// String renders the config without leaking the credential material: a key
// by its length, a token source by its presence alone, never formatted.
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
