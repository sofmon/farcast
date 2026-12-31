// Package gke is the GKE Autopilot adapter for Planck. It implements
// planck.Provider for the lifecycle of a GKE Autopilot cluster and
// self-registers under the name "gke".
//
// See docs/adr/0003-gke-autopilot.md for why FarCast provisions Autopilot
// clusters specifically.
package gke

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/sofmon/farcast/planck"
)

const (
	providerName        = "gke"
	defaultLocation     = "us-central1"
	defaultPollInterval = 15 * time.Second
	maxNameLen          = 40 // GKE cluster name limit
)

func init() {
	planck.Register(providerName, New)
}

// New constructs the GKE provider. Config.Project (GCP project ID) is
// required; Config.Location sets the default region when a ClusterSpec omits
// one; the config names exactly one credential (planck.Config.Check): a
// service-account key JSON, a token source, or, with Ambient alone, the
// machine's Application Default Credentials.
//
// New does not contact GCP or resolve credentials — per the Provider contract
// that is Validate's responsibility. It checks only which credential the
// config names. The underlying client is built lazily on first use (see
// client).
func New(cfg planck.Config) (planck.Provider, error) {
	if cfg.Project == "" {
		return nil, fmt.Errorf("gke: Config.Project (GCP project ID) is required")
	}
	if err := cfg.Check(); err != nil {
		return nil, err
	}
	loc := cfg.Location
	if loc == "" {
		loc = defaultLocation
	}
	return &provider{
		cfg:             cfg,
		defaultLocation: loc,
		pollInterval:    defaultPollInterval,
	}, nil
}

type provider struct {
	cfg             planck.Config
	defaultLocation string
	pollInterval    time.Duration

	mu     sync.Mutex
	api    clusterAPI  // built lazily on first use; see client
	regAPI registryAPI // built lazily on first use; see registry.go (ADR 0007)
}

var (
	_ planck.Provider      = (*provider)(nil)
	_ planck.ClusterReader = (*provider)(nil)
)

func (*provider) Name() string { return providerName }

// client lazily builds the GCP-backed clusterAPI. Construction resolves
// credentials, so — keeping with the Provider contract where Validate owns
// credential checks — it is deferred out of New and first surfaces through
// whichever operation the caller runs. Tests inject a fake api directly,
// bypassing this path.
func (p *provider) client() (clusterAPI, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.api == nil {
		api, err := newClient(p.cfg)
		if err != nil {
			return nil, err
		}
		p.api = api
	}
	return p.api, nil
}

func (p *provider) Validate(ctx context.Context) error {
	api, err := p.client()
	if err != nil {
		return err
	}
	return api.validate(ctx)
}

func (p *provider) CreateCluster(ctx context.Context, spec planck.ClusterSpec) (*planck.Cluster, error) {
	in, err := p.planCreate(spec)
	if err != nil {
		return nil, err
	}
	api, err := p.client()
	if err != nil {
		return nil, err
	}
	ref := planck.ClusterRef{Name: in.Name, Location: in.Location}

	_, exists, err := api.get(ctx, ref)
	if err != nil {
		return nil, fmt.Errorf("gke: look up cluster %q: %w", in.Name, err)
	}
	if !exists {
		if err := api.create(ctx, in); err != nil {
			return nil, fmt.Errorf("gke: create cluster %q: %w", in.Name, err)
		}
		if spec.Progress != nil {
			spec.Progress(planck.CreateProgress{Step: planck.CreateAsked})
		}
	}
	c, err := p.waitReady(ctx, api, ref, in.NodeServiceAccount, exists, spec.Progress)
	if err != nil {
		return nil, err
	}
	// Created only when the look-up found none and this call created it; a
	// cluster found under the name is returned as found (planck.Cluster).
	c.Created = !exists
	return c, nil
}

// ReadCluster is planck.ClusterReader: CreateCluster's checks of the spec and
// its look-up, and then judge, the decision CreateCluster's wait makes, so
// what a plan says of a cluster is what a create would do with it. It makes
// one get, and nothing else is asked of the cloud.
func (p *provider) ReadCluster(ctx context.Context, spec planck.ClusterSpec) (planck.ClusterFinding, error) {
	in, err := p.planCreate(spec)
	if err != nil {
		return planck.ClusterFinding{}, err
	}
	api, err := p.client()
	if err != nil {
		return planck.ClusterFinding{}, err
	}
	ref := planck.ClusterRef{Name: in.Name, Location: in.Location}
	st, exists, err := api.get(ctx, ref)
	if err != nil {
		return planck.ClusterFinding{}, asRefusedRead(fmt.Errorf("gke: look up cluster %q: %w", in.Name, err))
	}
	found, _ := judge(ref.Name, st, exists, in.NodeServiceAccount)
	return found, nil
}

// marked is err with one of planck's sentinels, which it matches and does not
// say: its words are err's alone. Of a read the cloud refused the credential
// they are the client's own, with every account withheld (withheldStatus).
type marked struct{ sentinel, err error }

func (e *marked) Error() string   { return e.err.Error() }
func (e *marked) Unwrap() []error { return []error{e.sentinel, e.err} }

// asRefusedRead gives a failed read's error planck's sentinel where its gRPC
// code says the cloud refused the credential. Any other error is returned as
// it is, its code with it.
func asRefusedRead(err error) error {
	switch status.Code(err) {
	case codes.PermissionDenied:
		return &marked{sentinel: planck.ErrReadForbidden, err: err}
	case codes.Unauthenticated:
		return &marked{sentinel: planck.ErrReadUnauthorized, err: err}
	}
	return err
}

func (p *provider) ClusterStatus(ctx context.Context, ref planck.ClusterRef) (planck.ClusterStatus, error) {
	api, err := p.client()
	if err != nil {
		return planck.StatusUnknown, err
	}
	st, exists, err := api.get(ctx, ref)
	if err != nil {
		return planck.StatusUnknown, err
	}
	if !exists {
		return planck.StatusUnknown, planck.ErrClusterNotFound
	}
	return mapStatus(st.RawStatus), nil
}

// DeleteCluster returns once the cluster is gone, not once the delete is
// accepted. 'farcast release' reported "(deleted)" on acceptance and dropped
// the instance record while GKE was still deleting — about 200 seconds on the
// 5.3 walk — so a delete that then failed left a cluster billing with nothing
// tracking it.
func (p *provider) DeleteCluster(ctx context.Context, ref planck.ClusterRef) error {
	if ref.Location == "" {
		ref.Location = p.defaultLocation
	}
	api, err := p.client()
	if err != nil {
		return err
	}
	st, exists, err := api.get(ctx, ref)
	if err != nil {
		return fmt.Errorf("gke: look up cluster %q: %w", ref.Name, err)
	}
	if !exists {
		return nil // idempotent: nothing to delete or wait for
	}
	op := ""
	if mapStatus(st.RawStatus) != planck.StatusDeleting {
		if op, err = api.delete(ctx, ref); err != nil {
			return fmt.Errorf("gke: delete cluster %q: %w", ref.Name, err)
		}
	}
	// A delete already running — an earlier release that timed out or was
	// interrupted — is waited on rather than requested again: GKE refuses a
	// second operation while one is in flight.
	return p.waitDeleted(ctx, api, ref, op)
}

// waitDeleted polls until the cluster no longer exists. That absence is the
// only success: an operation reported done says the cloud stopped working on
// it, not that nothing is left to bill.
func (p *provider) waitDeleted(ctx context.Context, api clusterAPI, ref planck.ClusterRef, op string) error {
	stillDeleting := func(err error) error {
		return fmt.Errorf("gke: cluster %q: %w (%w)", ref.Name, planck.ErrDeleteInProgress, err)
	}
	sawStopping := false
	for {
		if op != "" {
			done, err := api.operationDone(ctx, op)
			switch {
			case ctx.Err() != nil:
				// gRPC reports an expired context as its own status, not as
				// the context's error: ask the context first.
				return stillDeleting(ctx.Err())
			case err != nil:
				return fmt.Errorf("gke: delete cluster %q: %w", ref.Name, err)
			case done:
				op = ""
			}
		}
		st, exists, err := api.get(ctx, ref)
		switch {
		case ctx.Err() != nil:
			return stillDeleting(ctx.Err())
		case err != nil:
			return fmt.Errorf("gke: poll cluster %q: %w", ref.Name, err)
		case !exists:
			return nil
		}
		switch mapStatus(st.RawStatus) {
		case planck.StatusDeleting:
			sawStopping = true
		case planck.StatusError, planck.StatusRunning:
			// Before STOPPING has been seen this may be the state from before
			// the request — and deleting a cluster a failed install left in
			// ERROR is an ordinary path.
			if sawStopping {
				return fmt.Errorf("gke: cluster %q is %s again after deletion began; the delete did not complete",
					ref.Name, mapStatus(st.RawStatus))
			}
		}
		select {
		case <-ctx.Done():
			return stillDeleting(ctx.Err())
		case <-time.After(p.pollInterval):
		}
	}
}

// msgNodeAccountRequired refuses a spec that names no node account (ADR
// 0024, D4; R15), before anything is sent: %s is the spec's field. It names
// no value. Since ADR 0024 M3b.14 the nodes never run as the project's
// default compute account, which every workload in the project shares.
const msgNodeAccountRequired = "gke: %s is required: the instance's dedicated node account (ADR 0024, D4); " +
	"the project's default compute account is not used"

// planCreate resolves a ClusterSpec into a defaults-filled createInput. It is
// the cost/shape decision point: Autopilot is always enabled. A spec that
// names no node account is refused (msgNodeAccountRequired), and one that
// names an account that is not the project's (checkNodeServiceAccount),
// before anything is sent.
func (p *provider) planCreate(spec planck.ClusterSpec) (createInput, error) {
	if err := validateName(spec.Name); err != nil {
		return createInput{}, err
	}
	if spec.NodeServiceAccount == "" {
		return createInput{}, fmt.Errorf(msgNodeAccountRequired, "ClusterSpec.NodeServiceAccount")
	}
	if err := checkNodeServiceAccount("ClusterSpec.NodeServiceAccount", spec.NodeServiceAccount, p.cfg.Project); err != nil {
		return createInput{}, err
	}
	loc := spec.Location
	if loc == "" {
		loc = p.defaultLocation
	}
	return createInput{
		Name:                spec.Name,
		Location:            loc,
		Version:             spec.Version,
		Labels:              spec.Labels,
		Autopilot:           true,
		PrivateControlPlane: true,
		NodeServiceAccount:  spec.NodeServiceAccount,
	}, nil
}

// waitReady polls until the cluster is one judge would adopt (returning it
// with its DNS endpoint) or one it refuses, or ctx expires. seen is whether
// the cluster was there before the wait: one that was, or that a poll has
// found, and is gone will not come up, so that ends the wait. progress, when
// it is not nil, is told of each poll that another follows.
//
// The refusal of a cluster that was there before the wait matches
// planck.ErrClusterFound, and planck.ErrClusterForeign where it is a
// ClusterForeign one. So does, of the second alone, a wait that ctx or a
// failed poll ends over a cluster that was there before it and that the last
// poll found to be a ClusterForeign one, and it says so: its caller must not
// take it for its own because it did not come to the refusal. One this call
// asked for is its own, whatever it reads back as, while it is made and once
// it runs: it gets no mark, since its caller would leave it to bill.
func (p *provider) waitReady(ctx context.Context, api clusterAPI, ref planck.ClusterRef, nodeAccount string, seen bool,
	progress func(planck.CreateProgress)) (*planck.Cluster, error) {
	found, before := planck.ClusterFinding{}, seen
	ended := func(err error) error {
		if before && found.State == planck.ClusterForeign {
			return &marked{planck.ErrClusterForeign, fmt.Errorf("gke: cluster %q was waited for, and %s: %w", ref.Name, found.Why, err)}
		}
		return err
	}
	for polls := 1; ; polls++ {
		st, exists, err := api.get(ctx, ref)
		if err != nil {
			return nil, ended(fmt.Errorf("gke: poll cluster %q: %w", ref.Name, err))
		}
		if seen && !exists {
			return nil, fmt.Errorf("gke: cluster %q was deleted while this run waited for it", ref.Name)
		}
		seen = seen || exists
		var refused error
		found, refused = judge(ref.Name, st, exists, nodeAccount)
		if refused != nil {
			if before {
				refused = &marked{planck.ErrClusterFound, refused}
				if found.State == planck.ClusterForeign {
					refused = &marked{planck.ErrClusterForeign, refused}
				}
			}
			return nil, refused
		}
		if found.State == planck.ClusterAdoptable {
			return &planck.Cluster{
				Ref:            ref,
				Status:         planck.StatusRunning,
				Endpoint:       st.Endpoint,
				SystemLogsOnly: true,
			}, nil
		}
		if progress != nil {
			progress(planck.CreateProgress{Step: planck.CreateWaiting, Polls: polls, RetryIn: p.pollInterval})
		}
		select {
		case <-ctx.Done():
			return nil, ended(ctx.Err())
		case <-time.After(p.pollInterval):
		}
	}
}

// What stands in the way of a cluster judge does not adopt, in
// planck.ClusterFinding.Why's words. whyNodes, whyOthers and whyFailedAs take
// describeNodeAccount's, which are fixed too.
const (
	whyStopping = "it is being deleted"
	whyFailed   = "it is in an error state"
	whyLogging  = "it is running, but its logging config reads back as something other than system logs only"
	whyNodes    = "it is running, but its nodes read back as running as %s, not the node account asked for"
	whyOthers   = "it is being created or changed, and its nodes run as %s, not the node account asked for"
	whyFailedAs = "it is in an error state, and its nodes run as %s, not the node account asked for"
	whyUnknown  = "it is in a state FarCast does not know"
)

// judge is the one decision over a cluster read back under name: what it is
// to a create that asked for nodeAccount, and the error a create refuses it
// with. waitReady acts on it and ReadCluster reports it, so a plan and a
// create cannot disagree. refused is set for a ClusterFailed and a
// ClusterOther one, and for a ClusterForeign one that runs or failed: a create
// takes a ClusterAdoptable one and waits on every other. It reads and sends
// nothing.
//
// Running is not enough: the cluster must also read back as sending the
// provider's logging nothing but system logs (ADR 0019). That holds for the
// cluster just created and for one that already existed under this name: one
// an earlier run of the same install asked for and did not see finished, or
// one FarCast lost track of. Neither is adopted as private on trust. A
// cluster that fails the check is reported as an error and left for
// 'farcast release'; FarCast does not reconfigure it.
//
// The nodes must also read back as running as the node account asked for,
// by the same rule: a cluster found under the name whose nodes hold another
// identity, or none, is not adopted (ADR 0024, D4). planCreate has refused a
// spec that names no account, so the comparison is made every time.
// Another account comes before the logging: whose the cluster is matters more
// to who reads this than how it is set up. A cluster that reports none says
// nothing of whose it is, so it is ClusterOther: an install that asked for a
// cluster is then not told that this one is another's.
//
// One still being created or changed, which is what GKE calls a running
// cluster under maintenance too, is ClusterForeign already where it reports
// another node account. A create waits on it all the same and refuses it once
// it runs, since what a cluster of its own reads back as while it is made is
// not known. One in an error state may report no account, and is then only
// ClusterFailed.
func judge(name string, st clusterState, exists bool, nodeAccount string) (found planck.ClusterFinding, refused error) {
	if !exists {
		return planck.ClusterFinding{State: planck.ClusterAbsent}, nil
	}
	foreign := st.NodeServiceAccount != "" && st.NodeServiceAccount != nodeAccount
	nodes := describeNodeAccount(st.NodeServiceAccount)
	otherNodes := func() error {
		return fmt.Errorf("gke: cluster %q is running but its nodes read back as running as %s, not the node account asked for: "+
			"FarCast refuses a cluster whose nodes hold another identity (ADR 0024, D4)", name, nodes)
	}
	switch mapStatus(st.RawStatus) {
	case planck.StatusRunning:
		if foreign {
			return planck.ClusterFinding{State: planck.ClusterForeign, Why: fmt.Sprintf(whyNodes, nodes)}, otherNodes()
		}
		if !st.SystemLogsOnly {
			return planck.ClusterFinding{State: planck.ClusterOther, Why: whyLogging},
				fmt.Errorf("gke: cluster %q is running but its logging config reads back as %s, not system logs only: "+
					"its applications' output would be sent to the provider's logging, which FarCast refuses (ADR 0019)",
					name, st.Logging)
		}
		if st.NodeServiceAccount != nodeAccount { // none is reported
			return planck.ClusterFinding{State: planck.ClusterOther, Why: fmt.Sprintf(whyNodes, nodes)}, otherNodes()
		}
		return planck.ClusterFinding{State: planck.ClusterAdoptable}, nil
	case planck.StatusError:
		if foreign {
			return planck.ClusterFinding{State: planck.ClusterForeign, Why: fmt.Sprintf(whyFailedAs, nodes)},
				fmt.Errorf("gke: cluster %q is in an error state, and its nodes run as %s, not the node account asked for", name, nodes)
		}
		return planck.ClusterFinding{State: planck.ClusterFailed, Why: whyFailed},
			fmt.Errorf("gke: cluster %q entered an error state", name)
	case planck.StatusProvisioning:
		if foreign {
			return planck.ClusterFinding{State: planck.ClusterForeign, Why: fmt.Sprintf(whyOthers, nodes)}, nil
		}
		return planck.ClusterFinding{State: planck.ClusterStarting}, nil
	case planck.StatusDeleting:
		return planck.ClusterFinding{State: planck.ClusterStopping, Why: whyStopping}, nil
	default:
		return planck.ClusterFinding{State: planck.ClusterUnknown, Why: whyUnknown}, nil
	}
}

// mapStatus normalises a GKE native status string to a planck.ClusterStatus.
func mapStatus(raw string) planck.ClusterStatus {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "PROVISIONING", "RECONCILING":
		return planck.StatusProvisioning
	case "RUNNING":
		return planck.StatusRunning
	case "STOPPING":
		return planck.StatusDeleting
	case "ERROR", "DEGRADED":
		return planck.StatusError
	default:
		return planck.StatusUnknown
	}
}

// accountIDShape is Google's service-account ID shape: 6 to 30 characters,
// lowercase letters, digits and hyphens, starting with a letter and not
// ending with a hyphen.
var accountIDShape = regexp.MustCompile(`^[a-z][a-z0-9-]{4,28}[a-z0-9]$`)

// checkNodeServiceAccount refuses a node account that is not a service
// account of project: an account ID in accountIDShape at
// <project>.iam.gserviceaccount.com. It names the field and never the value,
// which can come from a hand-edited record.
func checkNodeServiceAccount(field, email, project string) error {
	local, domain, ok := strings.Cut(email, "@")
	if !ok || !accountIDShape.MatchString(local) || domain != project+".iam.gserviceaccount.com" {
		return fmt.Errorf("gke: %s is not a service account of project %q: an ID of 6 to 30 of a-z, 0-9 and -, "+
			"starting with a letter and not ending with -, at %s.iam.gserviceaccount.com", field, project, project)
	}
	return nil
}

// describeNodeAccount words a node account read back from a cluster for an
// error, never quoting it.
func describeNodeAccount(account string) string {
	switch account {
	case "":
		return "no account (the cluster reports none)"
	case "default":
		return "the project's default compute account"
	default:
		return "another account"
	}
}

// validateName enforces GKE's cluster-name rules: 1–40 chars, lowercase
// letters/digits/hyphens, starting with a letter and not ending with a hyphen.
func validateName(name string) error {
	if name == "" {
		return fmt.Errorf("gke: cluster name is required")
	}
	if len(name) > maxNameLen {
		return fmt.Errorf("gke: cluster name %q is longer than %d characters", name, maxNameLen)
	}
	if name[0] < 'a' || name[0] > 'z' {
		return fmt.Errorf("gke: cluster name %q must start with a lowercase letter", name)
	}
	if name[len(name)-1] == '-' {
		return fmt.Errorf("gke: cluster name %q must not end with a hyphen", name)
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case c >= 'a' && c <= 'z':
		case c >= '0' && c <= '9':
		case c == '-':
		default:
			return fmt.Errorf("gke: cluster name %q contains invalid character %q", name, string(c))
		}
	}
	return nil
}
