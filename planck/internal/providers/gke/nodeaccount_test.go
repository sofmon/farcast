package gke

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/planck"
)

const testNodeAccount = "node0account0abcdefghijklmnopq@proj.iam.gserviceaccount.com"

// newNodeAccountProvider is newTestProvider for the configured project "proj",
// which a node account must belong to.
func newNodeAccountProvider(api clusterAPI) *provider {
	return &provider{cfg: planck.Config{Project: "proj", Tokens: unusedTokens{}}, api: api,
		defaultLocation: "us-central1", pollInterval: time.Millisecond}
}

// ADR 0024 M3b.4, R15 (S7a): the create request names the dedicated node
// account as the auto-provisioned nodes' account, and sets nothing else of
// the autoscaling config: no access scopes, so the account's IAM roles bound
// the nodes. With no account named the request carries no autoscaling
// config, and the nodes keep the default compute account.
func TestBuildClusterNamesTheNodeAccount(t *testing.T) {
	c := buildCluster(createInput{Name: "demo", Autopilot: true, PrivateControlPlane: true, NodeServiceAccount: testNodeAccount})
	defaults := c.GetAutoscaling().GetAutoprovisioningNodePoolDefaults()
	if got := defaults.GetServiceAccount(); got != testNodeAccount {
		t.Fatalf("the create request names %q as the nodes' account, want the node account", got)
	}
	if len(defaults.GetOauthScopes()) != 0 {
		t.Errorf("the create request sets access scopes %v, want none", defaults.GetOauthScopes())
	}
	if a := c.GetAutoscaling(); a.GetEnableNodeAutoprovisioning() || len(a.GetResourceLimits()) != 0 ||
		a.GetAutoscalingProfile() != 0 || len(a.GetAutoprovisioningLocations()) != 0 {
		t.Errorf("the create request sets more of the autoscaling config than the account: %v", a)
	}
	if !c.GetAutopilot().GetEnabled() || c.GetLoggingConfig() == nil || c.GetControlPlaneEndpointsConfig() == nil {
		t.Error("naming the node account dropped another of the request's settings")
	}

	if a := buildCluster(createInput{Name: "demo", Autopilot: true}).GetAutoscaling(); a != nil {
		t.Errorf("with no node account the request sets an autoscaling config: %v", a)
	}
}

// ADR 0024 M3b.4: a node account is checked before anything is sent. It is
// an account of the configured project: an ID of 6 to 30 characters in
// Google's shape at <project>.iam.gserviceaccount.com. The refusal names the
// field and never the value. CreateCluster carries an accepted one into the
// create request.
func TestPlanCreateChecksTheNodeAccount(t *testing.T) {
	for name, email := range map[string]string{
		"another project's":          "node-account@other.iam.gserviceaccount.com",
		"the default compute":        "123456789012-compute@developer.gserviceaccount.com",
		"no @":                       "node-account.proj.iam.gserviceaccount.com",
		"two @":                      "node@account@proj.iam.gserviceaccount.com",
		"an ID of 5":                 "nodea@proj.iam.gserviceaccount.com",
		"an ID of 31":                "n234567890123456789012345678901@proj.iam.gserviceaccount.com",
		"an ID ending in -":          "node-account-@proj.iam.gserviceaccount.com",
		"an ID starting with digit":  "1node-account@proj.iam.gserviceaccount.com",
		"an upper-case ID":           "Node-account@proj.iam.gserviceaccount.com",
		"a suffix after the domain":  "node-account@proj.iam.gserviceaccount.com.evil",
		"a prefix before the domain": "node-account@xproj.iam.gserviceaccount.com",
		"spaces":                     " node-account@proj.iam.gserviceaccount.com",
		"just the domain":            "@proj.iam.gserviceaccount.com",
	} {
		t.Run(name, func(t *testing.T) {
			// A first get that fails: were the check to let the account
			// through, CreateCluster would stop at once with this, rather than
			// wait for a cluster that never comes.
			api := &fakeClient{states: []stateResult{{err: errors.New("the cloud was asked")}}}
			p := newNodeAccountProvider(api)
			_, err := p.CreateCluster(context.Background(), planck.ClusterSpec{Name: "demo", NodeServiceAccount: email})
			if err == nil || !strings.Contains(err.Error(), "ClusterSpec.NodeServiceAccount is not a service account of project \"proj\"") {
				t.Fatalf("CreateCluster = %v, want the node account refused", err)
			}
			if local, _, _ := strings.Cut(strings.TrimSpace(email), "@"); local != "" && strings.Contains(err.Error(), local) {
				t.Errorf("the refusal quotes the value: %v", err)
			}
			if api.getCalls != 0 || api.created != nil {
				t.Errorf("the refusal came after the cloud was asked: %d gets, create %v", api.getCalls, api.created != nil)
			}
		})
	}

	for name, email := range map[string]string{
		"an ID of 6":           "abcdef@proj.iam.gserviceaccount.com",
		"an ID of 30":          "a23456789012345678901234567890@proj.iam.gserviceaccount.com",
		"a drawn ID":           testNodeAccount,
		"an ID with a hyphen ": "node-account@proj.iam.gserviceaccount.com",
	} {
		t.Run(name, func(t *testing.T) {
			api := &fakeClient{states: []stateResult{
				{exists: false},
				{state: clusterState{RawStatus: "RUNNING", SystemLogsOnly: true, NodeServiceAccount: email}, exists: true},
			}}
			p := newNodeAccountProvider(api)
			if _, err := p.CreateCluster(context.Background(), planck.ClusterSpec{Name: "demo", NodeServiceAccount: email}); err != nil {
				t.Fatalf("CreateCluster: %v", err)
			}
			if api.created == nil || api.created.NodeServiceAccount != email {
				t.Errorf("the create request's node account = %v, want %q", api.created, email)
			}
		})
	}
}

// ADR 0024 M3b.4: a cluster whose nodes read back as running as another
// account than the one asked for is refused once it is running, whether this
// call created it or found it under the name, and the refusal never quotes
// the account it read. With no account asked for, nothing is compared, until
// M3b.14 makes the dedicated account required.
func TestCreateClusterRefusesNodesThatReadBackAsAnotherAccount(t *testing.T) {
	running := func(account string) stateResult {
		return stateResult{state: clusterState{RawStatus: "RUNNING", Endpoint: "uid.us-central1.gke.goog", SystemLogsOnly: true, NodeServiceAccount: account}, exists: true}
	}
	for name, row := range map[string]struct {
		asked   string
		read    string
		found   bool // the cluster existed before the call
		refused string
	}{
		"made, read back as another":         {asked: testNodeAccount, read: "other-account@proj.iam.gserviceaccount.com", refused: "another account"},
		"made, read back as the default":     {asked: testNodeAccount, read: "default", refused: "the project's default compute account"},
		"made, read back as none":            {asked: testNodeAccount, read: "", refused: "no account"},
		"found, read back as another":        {asked: testNodeAccount, read: "other-account@proj.iam.gserviceaccount.com", found: true, refused: "another account"},
		"made, read back as asked":           {asked: testNodeAccount, read: testNodeAccount},
		"found, read back as asked":          {asked: testNodeAccount, read: testNodeAccount, found: true},
		"none asked, read back as another":   {asked: "", read: "other-account@proj.iam.gserviceaccount.com"},
		"none asked, read back as a default": {asked: "", read: "default", found: true},
	} {
		t.Run(name, func(t *testing.T) {
			first := stateResult{exists: false}
			if row.found {
				first = running(row.read)
			}
			api := &fakeClient{states: []stateResult{first, running(row.read)}}
			p := newNodeAccountProvider(api)
			c, err := p.CreateCluster(context.Background(), planck.ClusterSpec{Name: "demo", NodeServiceAccount: row.asked})
			if row.refused == "" {
				if err != nil || c == nil {
					t.Fatalf("CreateCluster = %v, %v; want the cluster", c, err)
				}
				return
			}
			if err == nil || c != nil {
				t.Fatalf("CreateCluster = %v, %v; want a refusal", c, err)
			}
			if !strings.Contains(err.Error(), "read back as running as "+row.refused) || !strings.Contains(err.Error(), "ADR 0024, D4") {
				t.Errorf("CreateCluster refused with %q, want it to say the nodes read back as %s", err, row.refused)
			}
			if row.read != "" && row.read != "default" && strings.Contains(err.Error(), row.read) {
				t.Errorf("the refusal quotes the account it read: %v", err)
			}
			if row.found && api.created != nil {
				t.Error("a cluster found under the name was created again")
			}
		})
	}
}

// ADR 0024 M3b.4: with a node account named, the pull grant names it and
// nothing looks up the project's number; with none named, the default compute
// account is granted as before, from the number. A node account that is not
// the project's is refused before anything is sent.
func TestEnsureRegistryGrantsTheNamedNodeAccount(t *testing.T) {
	fastRegistryPolling(t)
	api := &fakeRegistryClient{numberErr: errors.New("the project number was looked up")}
	p := newTestRegistryProvider(api)
	reg, err := p.EnsureRegistry(context.Background(), planck.RegistrySpec{Name: "demo", NodeServiceAccount: "node-account@proj.iam.gserviceaccount.com"})
	if err != nil {
		t.Fatalf("EnsureRegistry: %v", err)
	}
	const member = "serviceAccount:node-account@proj.iam.gserviceaccount.com"
	if reg.Puller != member {
		t.Errorf("Puller = %q, want %q", reg.Puller, member)
	}
	if len(api.setPolicies) != 1 {
		t.Fatalf("setPolicy called %d times, want 1", len(api.setPolicies))
	}
	var granted []string
	for _, b := range api.setPolicies[0].Bindings {
		if b.Role == pullRole {
			granted = b.Members
		}
	}
	if !slices.Equal(granted, []string{member}) {
		t.Errorf("the pull role's members = %v, want only the node account", granted)
	}

	api = &fakeRegistryClient{number: 42}
	p = newTestRegistryProvider(api)
	if reg, err = p.EnsureRegistry(context.Background(), planck.RegistrySpec{Name: "demo"}); err != nil {
		t.Fatalf("EnsureRegistry: %v", err)
	}
	if reg.Puller != "serviceAccount:42-compute@developer.gserviceaccount.com" {
		t.Errorf("with no node account Puller = %q, want the default compute account", reg.Puller)
	}

	api = &fakeRegistryClient{}
	p = newTestRegistryProvider(api)
	_, err = p.EnsureRegistry(context.Background(), planck.RegistrySpec{Name: "demo", NodeServiceAccount: "node-account@other.iam.gserviceaccount.com"})
	if err == nil || !strings.Contains(err.Error(), "RegistrySpec.NodeServiceAccount is not a service account of project \"proj\"") {
		t.Fatalf("EnsureRegistry = %v, want the node account refused", err)
	}
	if api.created != nil || len(api.policyRefs) != 0 || len(api.setPolicies) != 0 {
		t.Error("the refusal came after the registry was asked")
	}
}
