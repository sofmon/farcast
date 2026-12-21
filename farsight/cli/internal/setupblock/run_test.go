package setupblock

// The helpers of the tests that run the real blocks under sh against the
// fake gcloud (gcloudtest): the project the blocks start from, the two ways
// a soft-deleted object can be described, each block's chain of worlds, and
// what each teardown is to leave, written with the model's own operations.

import (
	"slices"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/setupblock/gcloudtest"
)

// testNumber is the fake project's number.
const testNumber = "123456789012"

// The bystanders: what the project holds that is not the instance's, which
// no block may change. The default compute account, as Google makes it, an
// account of the project's own with a binding on it, a service agent's
// project grant, and another pool with a provider.
const (
	computeAccount   = testNumber + "-compute@developer.gserviceaccount.com"
	bystanderID      = "bystander-account"
	serviceAgent     = "serviceAccount:service-" + testNumber + "@container-engine-robot.iam.gserviceaccount.com"
	bystanderPool    = "bystander-pool"
	bystanderProvide = "bystander-provider"
)

// baseWorld is the project a setup starts from: no instance object, the
// bystanders, the role table's roles described as Google would, and the IAM
// API enabled, without which the bystander pool and account could not be.
func baseWorld(t *testing.T, project string) gcloudtest.World {
	t.Helper()
	w := gcloudtest.NewWorld(project, testNumber)
	w.APIs = []string{"iam.googleapis.com"}
	w.Accounts = map[string]gcloudtest.Account{computeAccount: {ID: testNumber + "-compute", UID: "100000000000000000001", DisplayName: "Compute Engine default service account"}}
	if _, ok := w.CreateAccount(bystanderID); !ok {
		t.Fatal("the bystander account exists already")
	}
	by := w.AccountEmail(bystanderID)
	w.Grant(by, "roles/iam.serviceAccountUser", "user:owner@example.com", nil)
	w.Grant("", "roles/editor", "serviceAccount:"+computeAccount, nil)
	w.Grant("", "roles/container.serviceAgent", serviceAgent, nil)
	w.Roles["roles/container.serviceAgent"] = gcloudtest.RoleDef{Permissions: []string{"container.clusters.update"}}
	anchor := testCA(t, "bystander", true)
	w.Pools = map[string]gcloudtest.Pool{bystanderPool: {State: gcloudtest.Active, Providers: map[string]gcloudtest.Provider{
		bystanderProvide: {State: gcloudtest.Active, Mapping: devicekey.AttributeMapping, Condition: "true", Anchors: [][]byte{anchor}},
	}}}
	return w
}

// deletedMode is one way Google may answer for what is gone: a soft-deleted
// pool or provider described as DELETED, and listed with it, or NOT_FOUND,
// and left out of a list [unverified]; and an account the project does not
// hold refused PERMISSION_DENIED in the words that say it may not exist, or
// NOT_FOUND. The first mode is what the install walk of 2026-12-21 met for
// both (a deleted pool described as DELETED, a deleted account's describe
// and get-iam-policy refused); the second is the other answer for each.
type deletedMode struct {
	name     string
	describe gcloudtest.Describe
	listed   bool
	account  gcloudtest.Missing
}

var deletedModes = []deletedMode{
	{"deleted-shown", gcloudtest.DescribeDeleted, true, gcloudtest.AccountDenied},
	{"deleted-hidden", gcloudtest.DescribeNotFound, false, gcloudtest.AccountNotFound},
}

// state is a fake's state: w, answered in mode m, with every iam invocation
// of the project's refused while the IAM API is not enabled, as Google does
// [inf].
func (m deletedMode) state(w gcloudtest.World) gcloudtest.State {
	return gcloudtest.State{World: w, DeletedDescribe: m.describe, ListShowsDeleted: m.listed, MissingAccount: m.account, IAMNeedsItsAPI: true}
}

// withSetupAPIs is apis with each of setupAPIs that it does not name added.
func withSetupAPIs(apis []string) []string {
	out := slices.Clone(apis)
	for _, api := range setupAPIs {
		if !slices.Contains(out, api) {
			out = append(out, api)
		}
	}
	return out
}

// lastLine is s's last non-empty line.
func lastLine(s string) string {
	ls := strings.Split(strings.TrimRight(s, "\n"), "\n")
	return ls[len(ls)-1]
}

// complete fails t unless res is a block that ran to its end with nothing
// refused: exit 0, its done line last.
func complete(t *testing.T, name string, res gcloudtest.Result, what string) {
	t.Helper()
	if res.Code != 0 || lastLine(res.Stdout) != what+" complete." {
		t.Fatalf("%s did not complete (exit %d):\n%s%s", name, res.Code, res.Stdout, res.Stderr)
	}
}

// chain runs block from w in mode m, with the fake keeping a snapshot after
// every change, and gives the run and every world it went through: w first,
// then one after each change.
func chain(t *testing.T, m deletedMode, w gcloudtest.World, block string, answers ...string) (gcloudtest.Result, []gcloudtest.World) {
	t.Helper()
	st := m.state(w)
	st.Snapshots = true
	f := gcloudtest.New(t, st)
	res := f.Run(block, answers...)
	return res, append([]gcloudtest.World{w}, f.State().History...)
}

// distinct is worlds without repeats, in their first order; with noAPIs,
// two worlds that differ only in their enabled APIs are one: no teardown
// changes the APIs, and the one it reads, the IAM API, is enabled in
// baseWorld and so in every world a setup from it passes through.
func distinct(worlds []gcloudtest.World, noAPIs bool) []gcloudtest.World {
	seen := map[string]bool{}
	var out []gcloudtest.World
	for _, w := range worlds {
		k := w
		if noAPIs {
			k = w.Clone()
			k.APIs = nil
		}
		if key := k.Key(); !seen[key] {
			seen[key] = true
			out = append(out, w)
		}
	}
	return out
}

// principalOf is the principal of a role ID in inst's pool, as devicekey
// writes it with the fake's number.
func principalOf(t *testing.T, inst Instance, id devicekey.RoleID) string {
	t.Helper()
	p, err := devicekey.Principal(testNumber, inst.Pool, id)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// accountEmails are inst's three accounts' emails, in deleteOrder.
func accountEmails(inst Instance) []string {
	var out []string
	for _, a := range deleteOrder {
		out = append(out, email(a.id(inst), inst.Project))
	}
	return out
}

// removeRoleTableGrants removes, as the teardowns do, every grant of the
// role table: a project grant unconditional, the storage grant whatever its
// condition, the node account's grant on that account.
func removeRoleTableGrants(w *gcloudtest.World, inst Instance) {
	for _, g := range roleTable {
		member := "serviceAccount:" + email(g.member.id(inst), inst.Project)
		switch g.on {
		case onProject:
			w.Revoke("", g.role, member, g.conditional)
		case onNodeAccount:
			if node := email(inst.NodeAccount, inst.Project); w.Accounts[node].ID != "" {
				w.Revoke(node, g.role, member, false)
			}
		}
	}
}

// revokeOnOperatorAccounts removes every binding of member on the reader's
// and the writer's accounts that exist.
func revokeOnOperatorAccounts(w *gcloudtest.World, inst Instance, member string) {
	for _, a := range []account{readerAccount, writerAccount} {
		if e := email(a.id(inst), inst.Project); w.Accounts[e].ID != "" {
			w.RevokeMember(e, member)
		}
	}
}

// deleteAccounts deletes inst's three accounts, the node account last.
func deleteAccounts(w *gcloudtest.World, inst Instance) {
	for _, e := range accountEmails(inst) {
		w.DeleteAccount(e)
	}
}

// expectAbandon is what Abandon(inst, dev) leaves of w: the device's
// principals' bindings and the role table's grants removed; the device's
// providers deleted, then the pool if it holds no provider that is not
// DELETED; the three accounts deleted. A deleted pool or provider stays
// DELETED, as Google leaves it.
func expectAbandon(t *testing.T, w gcloudtest.World, inst Instance, dev Device) gcloudtest.World {
	t.Helper()
	e := w.Clone()
	for _, a := range dev.Roles {
		revokeOnOperatorAccounts(&e, inst, principalOf(t, inst, a.RoleID))
	}
	removeRoleTableGrants(&e, inst)
	if inst.Pool != "" && e.PoolState(inst.Pool) == gcloudtest.Active {
		for _, a := range dev.Roles {
			e.DeleteProvider(inst.Pool, a.Provider)
		}
		left := false
		for _, p := range e.Pools[inst.Pool].Providers {
			left = left || p.State == gcloudtest.Active
		}
		if !left {
			e.DeletePool(inst.Pool)
		}
	}
	deleteAccounts(&e, inst)
	return e
}

// expectRelease is what Release(inst, …) leaves of w: every binding of a
// principal of the pool on the three accounts and the role table's grants
// removed; every provider of the pool, then the pool, deleted; the three
// accounts deleted.
func expectRelease(t *testing.T, w gcloudtest.World, inst Instance) gcloudtest.World {
	t.Helper()
	e := w.Clone()
	if inst.Pool != "" {
		prefix := "/iam.googleapis.com/projects/" + testNumber + "/locations/global/workloadIdentityPools/" + inst.Pool + "/"
		for _, em := range accountEmails(inst) {
			for _, b := range e.PolicyOf(em) {
				for _, m := range b.Members {
					if strings.HasPrefix(m, "principal:/"+prefix) || strings.HasPrefix(m, "principalSet:/"+prefix) {
						e.RevokeMember(em, m)
					}
				}
			}
		}
	}
	removeRoleTableGrants(&e, inst)
	if inst.Pool != "" && e.PoolState(inst.Pool) == gcloudtest.Active {
		for id := range e.Pools[inst.Pool].Providers {
			e.DeleteProvider(inst.Pool, id)
		}
		e.DeletePool(inst.Pool)
	}
	deleteAccounts(&e, inst)
	return e
}

// expectDeviceRm is what DeviceRm(inst, ps), or AbandonDeviceAdd for the
// device with those providers, leaves of w: the principals' bindings on the
// reader's and the writer's accounts removed, whatever their role, and the
// providers deleted. Nothing of the instance's but those is touched.
func expectDeviceRm(t *testing.T, w gcloudtest.World, inst Instance, ps []Provider) gcloudtest.World {
	t.Helper()
	e := w.Clone()
	for _, p := range ps {
		revokeOnOperatorAccounts(&e, inst, principalOf(t, inst, p.RoleID))
	}
	if e.PoolState(inst.Pool) == gcloudtest.Active {
		for _, p := range ps {
			e.DeleteProvider(inst.Pool, p.ID)
		}
	}
	return e
}

// sameWorld fails t unless got is want.
func sameWorld(t *testing.T, what string, got, want gcloudtest.World) {
	t.Helper()
	if g, w := got.Key(), want.Key(); g != w {
		t.Errorf("%s: the project is not what it should be\n got %s\nwant %s", what, g, w)
	}
}
