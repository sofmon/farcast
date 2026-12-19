package gke

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	container "cloud.google.com/go/container/apiv1"
	"cloud.google.com/go/container/apiv1/containerpb"
	"google.golang.org/api/option"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/sofmon/farcast/planck"
)

// clusterAPI is the narrow seam over the cloud's cluster-management API,
// expressed in neutral terms so the adapter's logic (defaults, status mapping,
// readiness polling, idempotency) stays unit testable without the cloud SDK.
// The real implementation, gkeClient, wraps cloud.google.com/go/container's
// ClusterManagerClient; the unit tests use a fake (see gke_test.go).
type clusterAPI interface {
	// validate performs a cheap, side-effect-free permission probe.
	validate(ctx context.Context) error
	// get returns the current state of a cluster and whether it exists.
	get(ctx context.Context, ref planck.ClusterRef) (clusterState, bool, error)
	// create requests creation of a cluster. It returns once the create
	// operation is accepted (not necessarily ready).
	create(ctx context.Context, in createInput) error
	// delete requests deletion and returns the long-running operation to wait
	// on ("projects/P/locations/L/operations/OP"), or "" when there is
	// nothing to wait on (cluster absent, or the cloud finished inline). A
	// terminal operation error is returned as an error.
	delete(ctx context.Context, ref planck.ClusterRef) (string, error)
	// operationDone reports whether a cluster operation has finished,
	// surfacing its terminal error if it failed.
	operationDone(ctx context.Context, op string) (bool, error)
}

// createInput is the neutral, defaults-resolved description of the cluster to
// create. The adapter builds it from a planck.ClusterSpec.
type createInput struct {
	Name      string
	Location  string
	Version   string // empty = provider default
	Labels    map[string]string
	Autopilot bool // always true for FarCast (ADR 0003)
	// PrivateControlPlane applies FarCast's control-plane network isolation
	// (ADR 0004): public IP endpoint off, internal endpoint on, IAM-gated DNS
	// endpoint on. Always true for FarCast.
	PrivateControlPlane bool
	// NodeServiceAccount is the email of the account the nodes run as, the
	// instance's dedicated node account (ADR 0024, D4), which planCreate
	// requires and shape checks.
	NodeServiceAccount string
}

// clusterState is the neutral snapshot the seam returns for a cluster.
type clusterState struct {
	RawStatus string // cloud-native status string, e.g. "RUNNING"
	Endpoint  string // control-plane DNS endpoint, e.g. uid.us-central1.gke.goog (ADR 0004)
	// SystemLogsOnly is true only when the cluster, as read back, sends the
	// provider's logging nothing but GKE's mandatory system logs (ADR 0019).
	// Its zero value is "not verified", so a snapshot that never looked — or
	// a config the cloud did not return — reads as workload logs on.
	SystemLogsOnly bool
	// Logging and Monitoring are the read-back configs, rendered for an error
	// message or a walk record. They decide nothing.
	Logging    string
	Monitoring string
	// NodeServiceAccount is the account the cluster's auto-provisioned nodes
	// read back as running as, from its autoprovisioning defaults; empty when
	// the cluster reports none. waitReady compares it with the one asked for.
	NodeServiceAccount string
}

// gkeClient is the real clusterAPI, backed by the GKE cluster-management API.
// One client is scoped to a single GCP project; each call supplies the
// cluster's location and name via a ClusterRef/createInput.
type gkeClient struct {
	svc     *container.ClusterManagerClient
	project string
}

var _ clusterAPI = (*gkeClient)(nil)

// newClient builds a GCP-backed clusterAPI from cfg, authenticated by the one
// credential cfg names (clusterCredentials). The gRPC connection lives for the
// life of the process — FarCast's callers (the planck harness and `farcast
// install`) are short-lived — so the client is not explicitly closed.
//
// It is a package variable so tests can substitute a fake and exercise the
// provider's lazy-construction path without real credentials.
var newClient = func(cfg planck.Config) (clusterAPI, error) {
	c, err := dialCluster(cfg)
	if err != nil {
		return nil, err // never a nil *gkeClient in the interface
	}
	return c, nil
}

// dialCluster is newClient's body. extra is for the tests alone, which point
// the client at a loopback server; farcast passes none.
func dialCluster(cfg planck.Config, extra ...option.ClientOption) (*gkeClient, error) {
	opts, err := clusterCredentials(cfg)
	if err != nil {
		return nil, err
	}
	svc, err := container.NewClusterManagerClient(context.Background(), append(opts, extra...)...)
	if err != nil {
		return nil, fmt.Errorf("gke: build cluster-manager client: %w", err)
	}
	return &gkeClient{svc: svc, project: cfg.Project}, nil
}

// clusterCredentials is the client option that authenticates the cluster
// client, from the one credential cfg names. Only Ambient leaves the client to
// the library's Application Default Credentials, and cfg.Check refuses a
// Config that names none, so a blank key never reaches them.
//
// A token source is wrapped as the vendored Credentials (tokenCredentials).
// The library honours those only on its newer auth path: with
// GOOGLE_API_GO_EXPERIMENTAL_DISABLE_NEW_AUTH_LIB true it dials the older one,
// which ignores them and falls back to Application Default Credentials without
// a word. So a token source is refused while that variable is true (farcast's
// hardenEnvironment unsets it).
//
// A key must be a service-account key, checked here by its type field, which
// the library reads the same way. option.WithAuthCredentialsJSON's
// ServiceAccount restricts nothing on the gRPC path, whose dial drops the
// type and loads any credential; an external-account file would otherwise
// send a token exchange to a URL of its author's choosing.
func clusterCredentials(cfg planck.Config) ([]option.ClientOption, error) {
	if err := cfg.Check(); err != nil {
		return nil, err
	}
	switch {
	case cfg.Tokens != nil:
		if newAuthDisabled() {
			return nil, errNewAuthDisabled
		}
		return []option.ClientOption{option.WithAuthCredentials(tokenCredentials(cfg.Tokens))}, nil
	case len(cfg.Credentials) > 0:
		if !isServiceAccountKey(cfg.Credentials) {
			return nil, fmt.Errorf("%w: the key is not a service-account key", planck.ErrConfigCredentials)
		}
		return []option.ClientOption{option.WithAuthCredentialsJSON(option.ServiceAccount, cfg.Credentials)}, nil
	default: // Ambient, which Check admits only alone
		return nil, nil
	}
}

// newAuthLibDisabledEnv is the variable that turns the library's newer auth
// path off (google.golang.org/api/internal's newAuthLibDisabledEnVar).
const newAuthLibDisabledEnv = "GOOGLE_API_GO_EXPERIMENTAL_DISABLE_NEW_AUTH_LIB"

// errNewAuthDisabled is clusterCredentials' refusal of a token source while
// newAuthLibDisabledEnv is true.
var errNewAuthDisabled = errors.New("gke: " + newAuthLibDisabledEnv + " is set, under which the cluster client would ignore " +
	"the token source and run as the machine's Application Default Credentials; unset it")

// newAuthDisabled reads newAuthLibDisabledEnv as the library does.
func newAuthDisabled() bool {
	b, err := strconv.ParseBool(os.Getenv(newAuthLibDisabledEnv))
	return err == nil && b
}

// isServiceAccountKey reports whether key's type field is service_account,
// read as the library's own file-type check reads it.
func isServiceAccountKey(key []byte) bool {
	var f struct {
		Type string `json:"type"`
	}
	return json.Unmarshal(key, &f) == nil && f.Type == "service_account"
}

// locationPath is the GKE "projects/P/locations/L" parent path. Pass "-" as
// location to address every location in the project.
func (c *gkeClient) locationPath(location string) string {
	return fmt.Sprintf("projects/%s/locations/%s", c.project, location)
}

// clusterPath is the fully-qualified "projects/P/locations/L/clusters/N" name.
func (c *gkeClient) clusterPath(ref planck.ClusterRef) string {
	return fmt.Sprintf("%s/clusters/%s", c.locationPath(ref.Location), ref.Name)
}

func (c *gkeClient) validate(ctx context.Context) error {
	// Listing clusters across every location is a cheap, read-only probe that
	// exercises the credentials and the container.clusters.list permission.
	if _, err := c.svc.ListClusters(ctx, &containerpb.ListClustersRequest{
		Parent: c.locationPath("-"),
	}); err != nil {
		return fmt.Errorf("gke: validate credentials: %w", withheldStatus(err))
	}
	return nil
}

// withheldStatus is an error the container API's client returned, with every
// account in its words withheld (ADR 0024 M3b.12, F8). An error that carries
// a gRPC status, as the client's calls return them, wrapped by gax with the
// status's details, is rebuilt from its code and its message alone, the
// message's accounts withheld: the code stays, so status.Code still reads
// it, and the details, whose ErrorInfo and help lines follow the message in
// gax's text and may name the project or the resource, are dropped. A status
// whose code is OK, which no failed call carries, is rebuilt as Unknown, so
// an error never becomes nil. Any other error, a context's or a transport's
// own, is returned as it is. nil is nil.
func withheldStatus(err error) error {
	st, ok := status.FromError(err)
	if err == nil || !ok {
		return err
	}
	code := st.Code()
	if code == codes.OK {
		code = codes.Unknown
	}
	return status.Error(code, withholdAccounts(st.Message()))
}

func (c *gkeClient) get(ctx context.Context, ref planck.ClusterRef) (clusterState, bool, error) {
	cl, err := c.svc.GetCluster(ctx, &containerpb.GetClusterRequest{Name: c.clusterPath(ref)})
	if status.Code(err) == codes.NotFound {
		return clusterState{}, false, nil
	}
	if err != nil {
		return clusterState{}, false, withheldStatus(err)
	}
	// FarCast clusters expose only the DNS endpoint to operators (ADR 0004); the
	// public IP endpoint is disabled, so cl.GetEndpoint() is not used.
	return clusterState{
		RawStatus:          cl.GetStatus().String(),
		Endpoint:           cl.GetControlPlaneEndpointsConfig().GetDnsEndpointConfig().GetEndpoint(),
		SystemLogsOnly:     systemLogsOnly(cl.GetLoggingConfig()),
		Logging:            describeLogging(cl.GetLoggingConfig()),
		Monitoring:         describeMonitoring(cl.GetMonitoringConfig()),
		NodeServiceAccount: cl.GetAutoscaling().GetAutoprovisioningNodePoolDefaults().GetServiceAccount(),
	}, true, nil
}

func (c *gkeClient) create(ctx context.Context, in createInput) error {
	// CreateCluster returns once the long-running operation is accepted; the
	// adapter polls get() until the cluster reports Running.
	_, err := c.svc.CreateCluster(ctx, &containerpb.CreateClusterRequest{
		Parent:  c.locationPath(in.Location),
		Cluster: buildCluster(in),
	})
	return withheldStatus(err)
}

// buildCluster is the cluster FarCast asks GKE for. It is pure so a test can
// prove every isolation setting reaches the request — a config that exists
// but is never wired in is the defect ADR 0019 records.
//
// Logging is set unconditionally: there is no FarCast cluster that ships its
// applications' output to the provider, so there is no knob. So is the nodes'
// account (nodeAccountAutoscaling): planCreate refuses a createInput that
// names none, so there is no FarCast cluster whose nodes run as the
// project's default compute account (ADR 0024, D4).
func buildCluster(in createInput) *containerpb.Cluster {
	cluster := &containerpb.Cluster{
		Name:           in.Name,
		ResourceLabels: in.Labels,
		Autopilot:      &containerpb.Autopilot{Enabled: in.Autopilot},
		LoggingConfig:  systemOnlyLogging(),
		Autoscaling:    nodeAccountAutoscaling(in.NodeServiceAccount),
	}
	if in.Version != "" {
		cluster.InitialClusterVersion = in.Version
	}
	if in.PrivateControlPlane {
		cluster.ControlPlaneEndpointsConfig = privateControlPlaneConfig()
	}
	return cluster
}

// nodeAccountAutoscaling names the account Autopilot's auto-provisioned nodes
// run as (ADR 0024, D4): the dedicated node account, which holds the node
// role and the pull grant and nothing else, in place of the project's default
// compute account. It sets the account alone. OauthScopes is left unset, so
// the account's IAM roles, not an access scope, bound what the nodes can do;
// that Autopilot takes the account at creation is [inf] until a walk shows it,
// and get reads it back either way.
func nodeAccountAutoscaling(account string) *containerpb.ClusterAutoscaling {
	return &containerpb.ClusterAutoscaling{
		AutoprovisioningNodePoolDefaults: &containerpb.AutoprovisioningNodePoolDefaults{
			ServiceAccount: account,
		},
	}
}

// systemOnlyLogging keeps applications' stdout and stderr on the node (ADR
// 0019). GKE's default is SYSTEM plus WORKLOADS, and FarCast's own namespaces
// are not GKE "system" namespaces, so the default ships every FarCast and
// application log line to the provider's logging.
//
// SYSTEM_COMPONENTS is the floor: Autopilot requires it, and an empty list
// means "disable all", which Autopilot rejects.
func systemOnlyLogging() *containerpb.LoggingConfig {
	return &containerpb.LoggingConfig{
		ComponentConfig: &containerpb.LoggingComponentConfig{
			EnableComponents: []containerpb.LoggingComponentConfig_Component{
				containerpb.LoggingComponentConfig_SYSTEM_COMPONENTS,
			},
		},
	}
}

// systemLogsOnly reports whether a read-back logging config sends nothing but
// system logs. It fails closed: an absent config or component list is the
// provider default (workloads on), and any component other than
// SYSTEM_COMPONENTS — WORKLOADS, a control-plane stream we did not ask for, a
// value this client does not know — is not "system only".
func systemLogsOnly(cfg *containerpb.LoggingConfig) bool {
	got := cfg.GetComponentConfig().GetEnableComponents()
	if len(got) == 0 {
		return false
	}
	for _, c := range got {
		if c != containerpb.LoggingComponentConfig_SYSTEM_COMPONENTS {
			return false
		}
	}
	return true
}

// describeLogging renders a read-back logging config for a message.
func describeLogging(cfg *containerpb.LoggingConfig) string {
	if cfg.GetComponentConfig() == nil {
		return "unset (provider default: system and workloads)"
	}
	return fmt.Sprint(cfg.GetComponentConfig().GetEnableComponents())
}

// describeMonitoring renders a read-back monitoring config. FarCast does not
// set one (ADR 0019): Autopilot's system metrics and managed Prometheus
// cannot be turned off. The rendering is carried on clusterState.Monitoring,
// which only the opt-in integration test (build tag integration) logs, for
// the walk; nothing in the adapter reads it or acts on it.
func describeMonitoring(cfg *containerpb.MonitoringConfig) string {
	if cfg == nil {
		return "unset"
	}
	comps := "unset"
	if cc := cfg.GetComponentConfig(); cc != nil {
		comps = fmt.Sprint(cc.GetEnableComponents())
	}
	gmp := "unset"
	if mp := cfg.GetManagedPrometheusConfig(); mp != nil {
		gmp = fmt.Sprintf("enabled=%t", mp.GetEnabled())
		if am := mp.GetAutoMonitoringConfig(); am != nil {
			gmp += " auto-monitoring=" + am.GetScope().String()
		}
	}
	return fmt.Sprintf("components=%s managed-prometheus=%s", comps, gmp)
}

// privateControlPlaneConfig is FarCast's control-plane network isolation
// (ADR 0004): no public IP; the internal endpoint on for in-cluster/VPC access;
// the IAM-gated DNS endpoint on for external operator access.
//
// GKE rejects a disabled public endpoint unless master authorized networks is
// enabled, so we enable it with an empty CIDR list. That locks the IP endpoint
// to the cluster's own VPC/node ranges (which stay always-allowed) while
// leaving the operator's DNS-endpoint path — governed by IAM and
// AllowExternalTraffic, not by authorized networks — fully open.
// PrivateEndpointEnforcementEnabled is left unset, and the cluster-level
// Cluster.MasterAuthorizedNetworksConfig is deliberately not set (the SDK
// forbids specifying both it and this nested config).
func privateControlPlaneConfig() *containerpb.ControlPlaneEndpointsConfig {
	return &containerpb.ControlPlaneEndpointsConfig{
		IpEndpointsConfig: &containerpb.ControlPlaneEndpointsConfig_IPEndpointsConfig{
			Enabled:              new(true),
			EnablePublicEndpoint: new(false),
			AuthorizedNetworksConfig: &containerpb.MasterAuthorizedNetworksConfig{
				Enabled: true,
			},
		},
		DnsEndpointConfig: &containerpb.ControlPlaneEndpointsConfig_DNSEndpointConfig{
			AllowExternalTraffic: new(true),
		},
	}
}

func (c *gkeClient) delete(ctx context.Context, ref planck.ClusterRef) (string, error) {
	op, err := c.svc.DeleteCluster(ctx, &containerpb.DeleteClusterRequest{Name: c.clusterPath(ref)})
	if status.Code(err) == codes.NotFound {
		return "", nil // already gone — deletion is idempotent
	}
	if err != nil {
		return "", withheldStatus(err)
	}
	if op.GetStatus() == containerpb.Operation_DONE {
		if e := op.GetError(); e != nil && e.GetCode() != 0 {
			return "", fmt.Errorf("operation %s failed: %s (code %d)", op.GetName(), withholdAccounts(e.GetMessage()), e.GetCode())
		}
		return "", nil
	}
	return c.operationPath(ref.Location, op.GetName()), nil
}

// operationPath is a cluster operation's full name. The project id, not the
// operation's self link, which carries the project NUMBER.
func (c *gkeClient) operationPath(location, op string) string {
	switch {
	case op == "":
		return ""
	case strings.HasPrefix(op, "projects/"):
		return op
	default:
		return c.locationPath(location) + "/operations/" + op
	}
}

func (c *gkeClient) operationDone(ctx context.Context, op string) (bool, error) {
	got, err := c.svc.GetOperation(ctx, &containerpb.GetOperationRequest{Name: op})
	if err != nil {
		return false, withheldStatus(err)
	}
	if e := got.GetError(); e != nil && e.GetCode() != 0 {
		return true, fmt.Errorf("operation %s failed: %s (code %d)", op, withholdAccounts(e.GetMessage()), e.GetCode())
	}
	return got.GetStatus() == containerpb.Operation_DONE, nil
}
