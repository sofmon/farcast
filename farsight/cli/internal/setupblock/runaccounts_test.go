package setupblock

// The teardowns' reads of the accounts, run under sh against the fake gcloud
// (the install walk of 2026-12-21): gcloud answered a describe and a
// get-iam-policy of an account deleted minutes earlier with PERMISSION_DENIED
// in the words that say it may not exist, never NOT_FOUND, so a teardown
// pasted again after a complete one never completed. An account is absent
// on gcloud's NOT_FOUND line, or on two answers together: that refusal, and
// a list of the project's accounts, read once a run, that succeeded and does
// not name it. One failed read alone keeps the account, and so does a list
// that failed or that names it.

import (
	"slices"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/setupblock/gcloudtest"
)

// accountsList is the verb account_absent lists the project's accounts with.
const accountsList = "iam service-accounts list"

// walkedDenial is the error line gcloud printed for a describe of a deleted
// account in the install walk of 2026-12-21, as a Refusal's message, with
// the fake's own caller.
const walkedDenial = "PERMISSION_DENIED: Permission 'iam.serviceAccounts.get' denied on resource (or it may not exist). This command is authenticated as " + gcloudtest.Caller + "."

// accountLines are the lines a teardown that met each account absent
// prints of the accounts: a binding line for each account in unbinds, then,
// for a full teardown, the node account's grant and the three accounts.
func accountLines(unbinds []account, full bool) []string {
	var out []string
	for _, a := range unbinds {
		out = append(out, a.word()+" account binding: absent")
	}
	if full {
		out = append(out, grantLabel(nodeGrant())+": absent")
		for _, a := range deleteOrder {
			out = append(out, a.word()+" account: absent")
		}
	}
	return out
}

// nodeGrant is the role table's grant on the node account, whose read is
// that account's policy.
func nodeGrant() grant {
	for _, g := range roleTable {
		if g.on == onNodeAccount {
			return g
		}
	}
	panic("the role table holds no grant on the node account")
}

// runFrom runs text against f, answered y, and gives the run and the calls
// it made, which the fake's log holds after those of the runs before it.
func runFrom(f *gcloudtest.Fake, text string) (gcloudtest.Result, []gcloudtest.Call) {
	before := len(f.State().Log)
	res := f.Run(text, "y")
	return res, f.State().Log[before:]
}

// callsOf counts the calls of verb, and those of them that exited 0.
func callsOf(calls []gcloudtest.Call, verb string) (n, ok int) {
	for _, c := range calls {
		if c.Verb == verb {
			n++
			if c.Code == 0 {
				ok++
			}
		}
	}
	return n, ok
}

// goneCase is a teardown run once its accounts are gone: pre, then first,
// which leaves no account of the instance's, then the teardown.
type goneCase struct {
	name, first, block string
	pre                func(t *testing.T, tb *testBlocks) gcloudtest.World
	unbinds            []account
	full               bool
}

func goneCases() []goneCase {
	installed := func(t *testing.T, tb *testBlocks) gcloudtest.World {
		return expectSetup(t, baseWorld(t, tb.inst.Project), tb.inst, tb.dev)
	}
	part := func(t *testing.T, tb *testBlocks) gcloudtest.World {
		return expectPart(t, baseWorld(t, tb.inst.Project), noPool(tb))
	}
	added := func(t *testing.T, tb *testBlocks) gcloudtest.World {
		return expectAddRoles(t, installed(t, tb), tb.inst, tb.other.Roles)
	}
	operator := []account{readerAccount, writerAccount}
	return []goneCase{
		{name: "release", first: "release", block: "release", pre: installed, unbinds: deleteOrder, full: true},
		{name: "abandon", first: "abandon", block: "abandon", pre: installed, unbinds: operator, full: true},
		{name: "release-no-pool", first: "release-no-pool", block: "release-no-pool", pre: part, full: true},
		{name: "abandon-no-pool", first: "abandon-no-pool", block: "abandon-no-pool", pre: part, full: true},
		{name: "device-rm-after-the-release", first: "release", block: "device-rm", pre: added, unbinds: operator},
		{name: "abandon-device-add-after-the-release", first: "release", block: "abandon-device-add", pre: added, unbinds: operator},
	}
}

// A teardown pasted again after a complete one, or a device's after the
// instance's release, completes, and says each account it reads is absent:
// with the accounts refused as the walk met them, on the list of the
// project's accounts, read once; with them answered NOT_FOUND, on that line
// alone, with no list read. It changes nothing.
func TestTeardownsCompleteOnceTheAccountsAreGone(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	for _, c := range goneCases() {
		for _, m := range deletedModes {
			t.Run(c.name+"/"+m.name, func(t *testing.T) {
				t.Parallel()
				f := gcloudtest.New(t, m.state(c.pre(t, tb)))
				complete(t, c.first, f.Run(tb.blocks[c.first].Text, "y"), "Teardown")
				gone := f.State().World
				for _, e := range accountEmails(tb.inst) {
					if _, ok := gone.Accounts[e]; ok {
						t.Fatalf("%s left an account of the instance's", c.first)
					}
				}
				res, calls := runFrom(f, tb.blocks[c.block].Text)
				complete(t, c.block+" with the accounts gone", res, "Teardown")
				for _, l := range accountLines(c.unbinds, c.full) {
					if !containsLine(res.Stdout, l) {
						t.Errorf("the block does not say %q:\n%s", l, res.Stdout)
					}
				}
				if strings.Contains(res.Stdout, "not read") || containsLine(res.Stdout, accountsKept) {
					t.Errorf("the block kept what it could not read:\n%s", res.Stdout)
				}
				reads, found := callsOf(calls, "iam service-accounts describe")
				policies, readPolicies := callsOf(calls, "iam service-accounts get-iam-policy")
				if reads+policies == 0 || found+readPolicies != 0 {
					t.Errorf("%d reads of the accounts, %d of them answered; want them all refused", reads+policies, found+readPolicies)
				}
				lists, listed := callsOf(calls, accountsList)
				want := 1
				if m.account == gcloudtest.AccountNotFound {
					want = 0
				}
				if lists != want || listed != want {
					t.Errorf("the accounts were listed %d times (%d answered); want %d", lists, listed, want)
				}
				sameWorld(t, c.block+" with the accounts gone", f.State().World, gone)
			})
		}
	}
}

// An abandon after a setup that stopped before it made any account
// completes, under either answer for an account that is not there, and says
// each account is absent: the setup's own block stopped at the first
// account's create or at the pool's, and the part's at its first account's.
func TestAbandonAfterASetupThatMadeNoAccountCompletes(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	operator := []account{readerAccount, writerAccount}
	for _, c := range []struct {
		name, setup, abandon string
		refuse               string // the verb whose refusal stops the setup
		unbinds              []account
	}{
		{"at-the-first-account", "setup", "abandon", "iam service-accounts create", operator},
		{"at-the-pool", "setup", "abandon", "iam workload-identity-pools create", operator},
		{"no-pool-at-the-first-account", "google-made-key", "abandon-no-pool", "iam service-accounts create", nil},
	} {
		for _, m := range deletedModes {
			t.Run(c.name+"/"+m.name, func(t *testing.T) {
				t.Parallel()
				st := m.state(baseWorld(t, tb.inst.Project))
				st.Refusals = []gcloudtest.Refusal{{Verb: c.refuse, Message: "FAILED_PRECONDITION: no"}}
				f := gcloudtest.New(t, st)
				if res := f.Run(tb.blocks[c.setup].Text, "y"); res.Code != 1 || !strings.HasPrefix(lastLine(res.Stdout), "Stopped") {
					t.Fatalf("the setup did not stop: exit %d\n%s", res.Code, res.Stdout)
				}
				st = f.State()
				st.Refusals = nil
				f.SetState(st)
				for _, e := range accountEmails(tb.inst) {
					if _, ok := st.World.Accounts[e]; ok {
						t.Fatal("the stopped setup made an account")
					}
				}
				res, calls := runFrom(f, tb.blocks[c.abandon].Text)
				complete(t, c.abandon, res, "Teardown")
				for _, l := range accountLines(c.unbinds, true) {
					if !containsLine(res.Stdout, l) {
						t.Errorf("the block does not say %q:\n%s", l, res.Stdout)
					}
				}
				if lists, _ := callsOf(calls, accountsList); (lists == 1) != (m.account == gcloudtest.AccountDenied) || lists > 1 {
					t.Errorf("the accounts were listed %d times", lists)
				}
				inst, dev := tb.inst, tb.dev
				if c.abandon == "abandon-no-pool" {
					inst, dev = noPool(tb), Device{}
				}
				sameWorld(t, c.abandon, f.State().World, expectAbandon(t, st.World, inst, dev))
			})
		}
	}
}

// An account is absent only on gcloud's NOT_FOUND line, or on the refusal
// that says it may not exist together with a list that succeeded and does
// not name it: a list that fails keeps every account it would have decided,
// and is not read again; another refusal of an account that is gone keeps
// it; the refusal that says it may not exist, of an account the list names,
// keeps it, a permission problem and not its absence; and NOT_FOUND needs no
// list. Each kept account marks the block incomplete and keeps the three
// accounts; pasted again once the refusal is gone, the block completes.
func TestAnAccountIsAbsentOnlyOnTwoAnswers(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	reader := email(tb.inst.ReaderAccount, tb.inst.Project)
	node := email(tb.inst.NodeAccount, tb.inst.Project)
	installed := func(t *testing.T) gcloudtest.World {
		return expectSetup(t, baseWorld(t, tb.inst.Project), tb.inst, tb.dev)
	}
	gone := func(t *testing.T) gcloudtest.World { return expectRelease(t, installed(t), tb.inst) }
	notRead := func(a account) string { return a.word() + " account: not read; its bindings are kept" }
	nodeGrantKept := grantLabel(nodeGrant()) + ": not read; kept"
	for _, c := range []struct {
		name     string
		block    string
		world    func(t *testing.T) gcloudtest.World
		refusals []gcloudtest.Refusal
		lines    []string // the lines the run prints, all kept when not complete
		complete bool
		lists    int // the times the accounts are listed
	}{
		{name: "the-list-fails", block: "release", world: gone,
			refusals: []gcloudtest.Refusal{{Verb: accountsList, Message: "UNAVAILABLE: The service is currently unavailable."}},
			lines:    []string{notRead(readerAccount), notRead(writerAccount), notRead(nodeAccount), nodeGrantKept, accountsKept}, lists: 1},
		{name: "the-list-fails-no-pool", block: "abandon-no-pool", world: func(t *testing.T) gcloudtest.World {
			return expectAbandon(t, expectPart(t, baseWorld(t, tb.inst.Project), noPool(tb)), noPool(tb), Device{})
		},
			refusals: []gcloudtest.Refusal{{Verb: accountsList, Message: "PERMISSION_DENIED: Permission 'iam.serviceAccounts.list' denied on resource."}},
			lines:    []string{nodeGrantKept, accountsKept}, lists: 1},
		{name: "another-refusal-of-an-account-gone", block: "release", world: gone,
			refusals: []gcloudtest.Refusal{{Verb: "iam service-accounts describe", Arg: reader, Message: "PERMISSION_DENIED: Permission denied by a deny policy."}},
			lines:    []string{notRead(readerAccount), "writer account binding: absent", "node account binding: absent", accountsKept}, lists: 1},
		{name: "may-not-exist-of-an-account-listed", block: "release", world: installed,
			refusals: []gcloudtest.Refusal{{Verb: "iam service-accounts describe", Arg: reader, Message: walkedDenial}},
			lines:    []string{notRead(readerAccount), accountsKept}, lists: 1},
		{name: "may-not-exist-of-a-policy-listed", block: "abandon-no-pool", world: func(t *testing.T) gcloudtest.World {
			return expectPart(t, baseWorld(t, tb.inst.Project), noPool(tb))
		},
			refusals: []gcloudtest.Refusal{{Verb: "iam service-accounts get-iam-policy", Arg: node,
				Message: strings.Replace(walkedDenial, "iam.serviceAccounts.get'", "iam.serviceAccounts.getIamPolicy'", 1)}},
			lines: []string{nodeGrantKept, accountsKept}, lists: 1},
		{name: "not-found-needs-no-list", block: "release", world: gone,
			refusals: []gcloudtest.Refusal{
				{Verb: "iam service-accounts describe", Message: "NOT_FOUND: Unknown service account"},
				{Verb: "iam service-accounts get-iam-policy", Message: "NOT_FOUND: Unknown service account"},
				{Verb: accountsList, Message: "UNAVAILABLE: The service is currently unavailable."},
			},
			lines: accountLines(deleteOrder, true), complete: true, lists: 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			pre := c.world(t)
			st := deletedModes[0].state(pre)
			st.Refusals = c.refusals
			f := gcloudtest.New(t, st)
			text := tb.blocks[c.block].Text
			res, calls := runFrom(f, text)
			if c.complete {
				complete(t, c.name, res, "Teardown")
			} else if res.Code != 1 || lastLine(res.Stdout) != teardownIncomplete {
				t.Fatalf("exit %d, want the not-complete line last:\n%s", res.Code, res.Stdout)
			}
			for _, l := range c.lines {
				if !containsLine(res.Stdout, l) {
					t.Errorf("the block does not say %q:\n%s", l, res.Stdout)
				}
			}
			if lists, _ := callsOf(calls, accountsList); lists != c.lists {
				t.Errorf("the accounts were listed %d times, want %d", lists, c.lists)
			}
			after := f.State()
			end := expectRelease(t, pre, tb.inst)
			if c.block == "abandon-no-pool" {
				end = expectAbandon(t, pre, noPool(tb), Device{})
			}
			if c.complete {
				sameWorld(t, c.name, after.World, end)
			}
			for _, e := range accountEmails(tb.inst) {
				if _, ok := pre.Accounts[e]; ok && !c.complete && after.World.Accounts[e].ID == "" {
					t.Error("an account was deleted by a teardown that did not complete")
				}
			}
			if slices.ContainsFunc(after.Refusals, func(r gcloudtest.Refusal) bool { return r.Used == 0 && r.Verb != accountsList }) {
				t.Error("a refusal was never met")
			}
			after.Refusals = nil
			f.SetState(after)
			complete(t, c.name+" again", f.Run(text, "y"), "Teardown")
			sameWorld(t, c.name+" again", f.State().World, end)
		})
	}
}
