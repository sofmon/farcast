package gcloudtest

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
)

// The two states a pool or a provider is in. A delete leaves it DELETED, its
// ID still taken, until World.Day is reservedDays past the day it was
// deleted; then it is gone, and its ID free again.
const (
	Active  = "ACTIVE"
	Deleted = "DELETED"
)

// reservedDays is how long a deleted pool's or provider's ID stays taken
// [doc: MGMT, PROV: about 30 days].
const reservedDays = 30

// World is the one project the blocks touch, as Google would hold it.
type World struct {
	Project string `json:"project"`
	Number  string `json:"number"`
	// Unmade is a project the caller finds nowhere: every invocation that
	// names it is refused, but its create, which makes it with Number and
	// holding nothing, whatever the fields below held (CreateProject).
	Unmade bool `json:"unmade,omitempty"`
	// Taken, of an Unmade project, is an ID its create is refused too: a
	// project of someone else's has it, or a deleted one had it.
	Taken bool `json:"taken,omitempty"`
	// Lifecycle is the state a describe answers, "" for Active: a project
	// shut down is DeleteRequested, since ShutDownDay (ShutDownProject).
	Lifecycle   string `json:"lifecycle,omitempty"`
	ShutDownDay int    `json:"shutDownDay,omitempty"`
	// BillingAccounts are the billing accounts there are, in a list's order.
	// A world with none models no billing: its APIs enable without
	// (checkBilling).
	BillingAccounts []BillingAccount `json:"billingAccounts,omitempty"`
	// Billing is the ID of the billing account the project is linked to, one
	// of BillingAccounts, or "" for none.
	Billing string `json:"billing,omitempty"`
	// Day is the model's clock, in days; only Advance moves it.
	Day int `json:"day"`
	// APIs are the enabled services, sorted.
	APIs []string `json:"apis,omitempty"`
	// Pools are the workload identity pools, by ID.
	Pools map[string]Pool `json:"pools,omitempty"`
	// Accounts are the project's service accounts, by email.
	Accounts map[string]Account `json:"accounts,omitempty"`
	// Policy is the project's IAM policy.
	Policy []Binding `json:"policy,omitempty"`
	// Addresses are the regional addresses, by region and name with a / between
	// them. NextAddress is the last number of the next one.
	Addresses   map[string]Address `json:"addresses,omitempty"`
	NextAddress int                `json:"nextAddress,omitempty"`
	// Roles are the roles a describe can answer for, by full name: roles/X,
	// projects/P/roles/X or organizations/O/roles/X.
	Roles map[string]RoleDef `json:"roles,omitempty"`
	// NextUID is the unique ID the next account created gets.
	NextUID int `json:"nextUid"`
}

// Pool is a workload identity pool.
type Pool struct {
	State      string              `json:"state"`
	DeletedDay int                 `json:"deletedDay,omitempty"`
	Providers  map[string]Provider `json:"providers,omitempty"`
}

// Provider is an X.509 provider, as create-x509 and update-x509 leave it.
type Provider struct {
	State      string `json:"state"`
	DeletedDay int    `json:"deletedDay,omitempty"`
	// Mapping and Condition are the flags' values, as given.
	Mapping   string `json:"mapping"`
	Condition string `json:"condition"`
	// Anchors are the trust store's anchors, each a certificate's DER, in
	// the file's order; Intermediates counts its intermediate CAs.
	Anchors       [][]byte `json:"anchors"`
	Intermediates int      `json:"intermediates,omitempty"`
}

// Account is a service account.
type Account struct {
	ID          string    `json:"id"`
	UID         string    `json:"uid"`
	DisplayName string    `json:"displayName,omitempty"`
	Policy      []Binding `json:"policy,omitempty"`
}

// Address is a regional address at Compute Engine.
type Address struct {
	Address string `json:"address,omitempty"` // "" while it is being reserved
	Tier    string `json:"tier"`              // STANDARD or PREMIUM
	Type    string `json:"type"`              // EXTERNAL or INTERNAL
	Status  string `json:"status"`            // RESERVING, RESERVED or IN_USE
}

// Binding is one binding of a policy: a role, its members, sorted, and a
// condition or none. A policy holds at most one binding per role and
// condition.
type Binding struct {
	Role      string     `json:"role"`
	Members   []string   `json:"members"`
	Condition *Condition `json:"condition,omitempty"`
}

// Condition is an IAM condition.
type Condition struct {
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	Expression  string `json:"expression"`
}

// RoleDef is what a roles describe answers: the role's permissions, or a
// refusal when the caller cannot read it.
type RoleDef struct {
	Permissions []string `json:"permissions,omitempty"`
	Unreadable  bool     `json:"unreadable,omitempty"`
}

// NewWorld is a project with nothing of an instance's in it: no API enabled,
// no pool and no service account, the roles of Catalog, and one Owner, a
// user, on the project.
func NewWorld(project, number string) World {
	return World{
		Project: project,
		Number:  number,
		Roles:   Catalog(),
		Policy:  []Binding{{Role: "roles/owner", Members: []string{"user:owner@example.com"}}},
		NextUID: 110000000000000001,
	}
}

// Catalog is the predefined and basic roles the fake can describe, each
// with an abbreviated permission list [inf]: the permissions the setup
// block's counts look for, where Google's role holds them, and a few others.
// Every role the role table grants is here, the roles D4's allowlist
// excludes, and the key admin role, whose key creation the second count
// reads as acting as an account.
func Catalog() map[string]RoleDef {
	p := func(perms ...string) RoleDef { return RoleDef{Permissions: perms} }
	return map[string]RoleDef{
		"roles/owner": p("iam.serviceAccounts.actAs", "iam.serviceAccounts.getAccessToken", "iam.serviceAccounts.setIamPolicy",
			"iam.workloadIdentityPoolProviders.create", "iam.workloadIdentityPoolProviders.update", "resourcemanager.projects.get",
			"resourcemanager.projects.setIamPolicy"),
		"roles/editor":                              p("iam.serviceAccounts.actAs", "iam.serviceAccounts.get", "resourcemanager.projects.get"),
		"roles/viewer":                              p("iam.serviceAccounts.get", "resourcemanager.projects.get"),
		"roles/iam.workloadIdentityUser":            p("iam.serviceAccounts.get", "iam.serviceAccounts.getAccessToken", "iam.serviceAccounts.getOpenIdToken", "iam.serviceAccounts.list"),
		"roles/iam.serviceAccountTokenCreator":      p("iam.serviceAccounts.getAccessToken", "iam.serviceAccounts.getOpenIdToken", "iam.serviceAccounts.signBlob", "iam.serviceAccounts.signJwt"),
		"roles/iam.serviceAccountUser":              p("iam.serviceAccounts.actAs", "iam.serviceAccounts.get", "iam.serviceAccounts.list"),
		"roles/iam.serviceAccountAdmin":             p("iam.serviceAccounts.create", "iam.serviceAccounts.delete", "iam.serviceAccounts.getIamPolicy", "iam.serviceAccounts.setIamPolicy"),
		"roles/iam.serviceAccountKeyAdmin":          p("iam.serviceAccountKeys.create", "iam.serviceAccountKeys.delete", "iam.serviceAccountKeys.get", "iam.serviceAccountKeys.list"),
		"roles/resourcemanager.projectIamAdmin":     p("resourcemanager.projects.getIamPolicy", "resourcemanager.projects.setIamPolicy"),
		"roles/iam.workloadIdentityPoolAdmin":       p("iam.workloadIdentityPoolProviders.create", "iam.workloadIdentityPoolProviders.delete", "iam.workloadIdentityPoolProviders.update", "iam.workloadIdentityPools.create"),
		"roles/iam.workloadIdentityPoolViewer":      p("iam.workloadIdentityPoolProviders.get", "iam.workloadIdentityPoolProviders.list", "iam.workloadIdentityPools.get", "iam.workloadIdentityPools.list"),
		"roles/container.admin":                     p("container.clusters.create", "container.clusters.delete", "container.clusters.get", "container.clusters.update"),
		"roles/container.clusterViewer":             p("container.clusters.get", "container.clusters.list"),
		"roles/container.defaultNodeServiceAccount": p("logging.logEntries.create", "monitoring.metricDescriptors.create", "monitoring.timeSeries.create"),
		"roles/artifactregistry.admin":              p("artifactregistry.repositories.create", "artifactregistry.repositories.setIamPolicy"),
		"roles/storage.admin":                       p("storage.buckets.create", "storage.buckets.setIamPolicy", "storage.objects.get"),
		"roles/publicca.externalAccountKeyCreator":  p("publicca.externalAccountKeys.create"),
	}
}

// Clone is a deep copy of w.
func (w World) Clone() World {
	raw, err := json.Marshal(w)
	if err != nil {
		panic("gcloudtest: a world does not marshal: " + err.Error())
	}
	var out World
	if err := json.Unmarshal(raw, &out); err != nil {
		panic("gcloudtest: a world does not unmarshal: " + err.Error())
	}
	return out
}

// Key is w's canonical JSON: two worlds with the same key are the same
// project. Maps are written in key order, and every list the fake keeps is
// sorted, so the key does not depend on the order of the calls that made it.
func (w World) Key() string {
	c := w.Clone()
	c.normalize()
	return c.marshal()
}

// marshal is w's JSON as it is.
func (w World) marshal() string {
	raw, err := json.Marshal(w)
	if err != nil {
		panic("gcloudtest: a world does not marshal: " + err.Error())
	}
	return string(raw)
}

// Advance moves the clock days forward, and forgets every pool and provider
// whose ID's reservation has ended, and a project shut down as long ago.
func (w *World) Advance(days int) {
	w.Day += days
	w.purge()
}

// purge forgets every pool and provider deleted reservedDays or more ago,
// and a project shut down then.
func (w *World) purge() {
	w.purgeProject()
	for id, p := range w.Pools {
		if p.State == Deleted && w.Day-p.DeletedDay >= reservedDays {
			delete(w.Pools, id)
			continue
		}
		for pid, pr := range p.Providers {
			if pr.State == Deleted && w.Day-pr.DeletedDay >= reservedDays {
				delete(p.Providers, pid)
			}
		}
	}
}

// normalize sorts every list the key holds but the billing accounts, whose
// order is the list's own and no call changes, and drops empty bindings.
func (w *World) normalize() {
	if w.Lifecycle == Active {
		w.Lifecycle = ""
	}
	slices.Sort(w.APIs)
	w.Policy = normalizePolicy(w.Policy)
	for e, a := range w.Accounts {
		a.Policy = normalizePolicy(a.Policy)
		w.Accounts[e] = a
	}
}

// normalizePolicy sorts a policy's members and bindings, and drops a binding
// with no member, as IAM does.
func normalizePolicy(p []Binding) []Binding {
	var out []Binding
	for _, b := range p {
		if len(b.Members) == 0 {
			continue
		}
		b.Members = slices.Clone(b.Members)
		slices.Sort(b.Members)
		b.Members = slices.Compact(b.Members)
		out = append(out, b)
	}
	slices.SortFunc(out, func(a, b Binding) int {
		if c := strings.Compare(a.Role, b.Role); c != 0 {
			return c
		}
		return strings.Compare(conditionKey(a.Condition), conditionKey(b.Condition))
	})
	return out
}

// conditionKey orders and compares conditions; "" is no condition.
func conditionKey(c *Condition) string {
	if c == nil {
		return ""
	}
	return "\x01" + c.Title + "\x00" + c.Description + "\x00" + c.Expression
}

// AccountEmail is the email of the project's account whose ID is id.
func (w World) AccountEmail(id string) string {
	return id + "@" + w.Project + ".iam.gserviceaccount.com"
}

// PolicyOf is the policy of resource: the project's for "", else the
// account's whose email it is (nil for no such account).
func (w World) PolicyOf(resource string) []Binding {
	if resource == "" {
		return w.Policy
	}
	return w.Accounts[resource].Policy
}

// setPolicy replaces resource's policy; the account must exist.
func (w *World) setPolicy(resource string, p []Binding) {
	p = normalizePolicy(p)
	if resource == "" {
		w.Policy = p
		return
	}
	a := w.Accounts[resource]
	a.Policy = p
	w.Accounts[resource] = a
}

// Holds reports whether resource's policy binds member to role, under any
// condition.
func (w World) Holds(resource, role, member string) bool {
	for _, b := range w.PolicyOf(resource) {
		if b.Role == role && slices.Contains(b.Members, member) {
			return true
		}
	}
	return false
}

// Grant binds member to role on resource (the project for ""), under cond or
// none, and reports whether the policy changed. The account must exist.
func (w *World) Grant(resource, role, member string, cond *Condition) bool {
	p := slices.Clone(w.PolicyOf(resource))
	for i, b := range p {
		if b.Role == role && conditionKey(b.Condition) == conditionKey(cond) {
			if slices.Contains(b.Members, member) {
				return false
			}
			b.Members = append(slices.Clone(b.Members), member)
			p[i] = b
			w.setPolicy(resource, p)
			return true
		}
	}
	var c *Condition
	if cond != nil {
		cc := *cond
		c = &cc
	}
	w.setPolicy(resource, append(p, Binding{Role: role, Members: []string{member}, Condition: c}))
	return true
}

// Revoke removes member from resource's bindings of role: from the
// unconditional binding alone, or with all from every binding of the role
// whatever its condition. It reports whether anything was removed.
func (w *World) Revoke(resource, role, member string, all bool) bool {
	p := slices.Clone(w.PolicyOf(resource))
	removed := false
	for i, b := range p {
		if b.Role != role || (!all && b.Condition != nil) || !slices.Contains(b.Members, member) {
			continue
		}
		b.Members = slices.DeleteFunc(slices.Clone(b.Members), func(m string) bool { return m == member })
		p[i] = b
		removed = true
	}
	if removed {
		w.setPolicy(resource, p)
	}
	return removed
}

// RevokeMember removes member from every binding on resource, whatever its
// role and condition, and reports whether anything was removed.
func (w *World) RevokeMember(resource, member string) bool {
	removed := false
	for _, b := range slices.Clone(w.PolicyOf(resource)) {
		if slices.Contains(b.Members, member) && w.Revoke(resource, b.Role, member, true) {
			removed = true
		}
	}
	return removed
}

// CreateAccount creates the project's account id, with no display name, and
// gives its email; it reports false if the email is taken.
func (w *World) CreateAccount(id string) (string, bool) {
	email := w.AccountEmail(id)
	if _, ok := w.Accounts[email]; ok {
		return email, false
	}
	if w.Accounts == nil {
		w.Accounts = map[string]Account{}
	}
	w.Accounts[email] = Account{ID: id, UID: strconv.Itoa(w.NextUID)}
	w.NextUID++
	return email, true
}

// DeleteAccount deletes an account, its own policy with it. Every binding
// elsewhere that names it keeps it, rewritten as Google rewrites it:
// deleted:serviceAccount:<email>?uid=<its unique ID> [inf: Google's deleted
// principal form]. It reports false if there was no such account.
func (w *World) DeleteAccount(email string) bool {
	a, ok := w.Accounts[email]
	if !ok {
		return false
	}
	delete(w.Accounts, email)
	from, to := "serviceAccount:"+email, "deleted:serviceAccount:"+email+"?uid="+a.UID
	rewrite := func(p []Binding) []Binding {
		p = slices.Clone(p)
		for i, b := range p {
			if slices.Contains(b.Members, from) {
				b.Members = slices.Clone(b.Members)
				for j, m := range b.Members {
					if m == from {
						b.Members[j] = to
					}
				}
				p[i] = b
			}
		}
		return normalizePolicy(p)
	}
	w.Policy = rewrite(w.Policy)
	for e, other := range w.Accounts {
		other.Policy = rewrite(other.Policy)
		w.Accounts[e] = other
	}
	return true
}

// PoolState is the pool's state, "" when there is none.
func (w World) PoolState(pool string) string {
	return w.Pools[pool].State
}

// ProviderState is the provider's state, "" when there is none.
func (w World) ProviderState(pool, provider string) string {
	return w.Pools[pool].Providers[provider].State
}

// DeletePool soft-deletes an ACTIVE pool, and reports whether it did.
func (w *World) DeletePool(pool string) bool {
	p, ok := w.Pools[pool]
	if !ok || p.State != Active {
		return false
	}
	p.State, p.DeletedDay = Deleted, w.Day
	w.Pools[pool] = p
	return true
}

// DeleteProvider soft-deletes an ACTIVE provider of an ACTIVE pool, and
// reports whether it did.
func (w *World) DeleteProvider(pool, provider string) bool {
	p, ok := w.Pools[pool]
	if !ok || p.State != Active {
		return false
	}
	pr, ok := p.Providers[provider]
	if !ok || pr.State != Active {
		return false
	}
	pr.State, pr.DeletedDay = Deleted, w.Day
	p.Providers[provider] = pr
	return true
}
