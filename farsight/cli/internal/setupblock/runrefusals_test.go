package setupblock

// The teardowns under refusals, run under sh against the fake gcloud: each
// read a teardown makes that Google refuses, or cannot answer, keeps its
// object and marks the teardown incomplete, never "absent" (D7: absent is
// not found, or found DELETED); a refused removal does the same; the full
// teardowns then keep the three accounts; a project number that cannot be
// read stops a teardown before it reads or removes anything. The same block
// pasted again once the refusal is gone completes, and leaves what a run
// that met none leaves.

import (
	"slices"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/setupblock/gcloudtest"
)

// The refusals each case is run with: a policy's, with soft-deleted objects
// described as DELETED; an outage's, with them answered as NOT_FOUND, so
// that a paste again meets each way of reading a deleted object; a refusal
// whose words hold gcloud's whole NOT_FOUND line after another status, which
// is not gcloud's NOT_FOUND line, since it does not start the line, and so
// is not read, never absent; and a refusal that says the object may not
// exist, in the words gcloud used for a deleted account in the install walk
// of 2026-12-21, which is a refusal, never absent: the accounts it refuses
// are there, and the list of the project's accounts names them.
var refusalMessages = []struct {
	name, msg string
	mode      deletedMode
}{
	{"permission-denied", "PERMISSION_DENIED: Permission denied by a deny policy.", deletedModes[0]},
	{"unavailable", "UNAVAILABLE: The service is currently unavailable.", deletedModes[1]},
	{"not-found-in-words", "PERMISSION_DENIED: Denied; ERROR: (gcloud.iam.dependency.get) NOT_FOUND: gone.", deletedModes[0]},
	{"may-not-exist", "PERMISSION_DENIED: Permission 'iam.serviceAccounts.get' denied on resource (or it may not exist).", deletedModes[1]},
}

// numberStop is the line a teardown stops on when it cannot read the
// project's number.
const numberStop = "project number: not read. Stopped before creating or removing anything."

// teardownIncomplete is a teardown's last line when something above was
// refused or not read.
const teardownIncomplete = "Teardown not complete: a line above was refused or not read, and a refused line says whether a policy refused it. Unless a policy did, paste this block again."

// teardownRun is one teardown block and what it runs on.
type teardownRun struct {
	text string
	inst Instance
	pre  gcloudtest.World
	// named are the providers its provider lines name, in their order.
	named []string
	// member reports whether a binding's member is one the block removes
	// from the accounts.
	member func(string) bool
	// full: the block deletes the accounts (Abandon, Release).
	full bool
	// end is what a run from pre that meets no refusal leaves.
	end gcloudtest.World
	// iamStop is the line it stops on where the IAM API is not enabled.
	iamStop string
}

// teardownRuns are the teardowns the refusal cases run: Release and Abandon
// after the setup, DeviceRm and AbandonDeviceAdd of a second device after
// its addition, and the no-pool routes' Release and Abandon after the part.
func teardownRuns(t *testing.T, tb *testBlocks) map[string]teardownRun {
	t.Helper()
	installed := expectSetup(t, baseWorld(t, tb.inst.Project), tb.inst, tb.dev)
	added := expectAddRoles(t, installed, tb.inst, tb.other.Roles)
	np := noPool(tb)
	part := expectPart(t, baseWorld(t, tb.inst.Project), np)
	principals := func(d Device) func(string) bool {
		var ps []string
		for _, a := range d.Roles {
			ps = append(ps, principalOf(t, tb.inst, a.RoleID))
		}
		return func(m string) bool { return slices.Contains(ps, m) }
	}
	pools := "iam.googleapis.com/projects/" + testNumber + "/locations/global/workloadIdentityPools/" + tb.inst.Pool + "/"
	ofPool := func(m string) bool {
		return strings.HasPrefix(m, "principal://"+pools) || strings.HasPrefix(m, "principalSet://"+pools)
	}
	none := func(string) bool { return false }
	return map[string]teardownRun{
		"release": {text: tb.blocks["release"].Text, inst: tb.inst, pre: installed, full: true, member: ofPool,
			named: append(providerIDs(tb.dev), providerIDs(tb.other)...), end: expectRelease(t, installed, tb.inst), iamStop: iamOff},
		"abandon": {text: tb.blocks["abandon"].Text, inst: tb.inst, pre: installed, full: true, member: principals(tb.dev),
			named: providerIDs(tb.dev), end: expectAbandon(t, installed, tb.inst, tb.dev), iamStop: iamOff},
		"device-rm": {text: tb.blocks["device-rm"].Text, inst: tb.inst, pre: added, member: principals(tb.other),
			named: providerIDs(tb.other), end: expectDeviceRm(t, added, tb.inst, providersOf(tb.other)), iamStop: iamOffDevice},
		"abandon-device-add": {text: tb.blocks["abandon-device-add"].Text, inst: tb.inst, pre: added, member: principals(tb.other),
			named: providerIDs(tb.other), end: expectDeviceRm(t, added, tb.inst, providersOf(tb.other)), iamStop: iamOffDevice},
		"release-no-pool": {text: tb.blocks["release-no-pool"].Text, inst: np, pre: part, full: true, member: none,
			end: expectRelease(t, part, np), iamStop: iamOff},
		"abandon-no-pool": {text: tb.blocks["abandon-no-pool"].Text, inst: np, pre: part, full: true, member: none,
			end: expectAbandon(t, part, np, Device{}), iamStop: iamOff},
	}
}

// refusalCase is one teardown meeting one refusal, on every invocation of
// its verb that names arg.
type refusalCase struct {
	name     string
	block    string // a name of teardownRuns
	verb     string
	arg      func(tb *testBlocks) string
	lines    []string // lines the run prints, saying what it kept or what was refused
	stop     bool     // the project number's refusal: the block stops before it reads or removes anything
	keepsAll bool     // a full teardown keeps all three accounts
}

// refusalCases are the teardowns' reads, removals and deletes, each refused.
func refusalCases() []refusalCase {
	reader := func(tb *testBlocks) string { return email(tb.inst.ReaderAccount, tb.inst.Project) }
	writer := func(tb *testBlocks) string { return email(tb.inst.WriterAccount, tb.inst.Project) }
	node := func(tb *testBlocks) string { return email(tb.inst.NodeAccount, tb.inst.Project) }
	pool := func(tb *testBlocks) string { return tb.inst.Pool }
	anyArg := func(*testBlocks) string { return "" }
	const refusedLine = ": refused; the message names no policy"
	return []refusalCase{
		// The accounts' reads, as the bindings' removal makes them.
		{name: "release/reader-account-read", block: "release", verb: "iam service-accounts describe", arg: reader,
			lines: []string{"reader account: not read; its bindings are kept"}, keepsAll: true},
		{name: "release/writer-account-read", block: "release", verb: "iam service-accounts describe", arg: writer,
			lines: []string{"writer account: not read; its bindings are kept"}, keepsAll: true},
		{name: "release/node-account-read", block: "release", verb: "iam service-accounts describe", arg: node,
			lines: []string{"node account: not read; its bindings are kept"}, keepsAll: true},
		{name: "abandon/reader-account-read", block: "abandon", verb: "iam service-accounts describe", arg: reader,
			lines: []string{"reader account: not read; its bindings are kept"}, keepsAll: true},
		{name: "abandon/writer-account-read", block: "abandon", verb: "iam service-accounts describe", arg: writer,
			lines: []string{"writer account: not read; its bindings are kept"}, keepsAll: true},
		// The revocation of a second, lost device: its writer binding stays
		// while the writer account cannot be read, and the block says so.
		{name: "device-rm/writer-account-read", block: "device-rm", verb: "iam service-accounts describe", arg: writer,
			lines: []string{"writer account: not read; its bindings are kept", "provider: deleted"}},
		{name: "device-rm/reader-account-read", block: "device-rm", verb: "iam service-accounts describe", arg: reader,
			lines: []string{"reader account: not read; its bindings are kept"}},
		{name: "abandon-device-add/writer-account-read", block: "abandon-device-add", verb: "iam service-accounts describe", arg: writer,
			lines: []string{"writer account: not read; its bindings are kept"}},
		// The account reads as the deletes make them: the node account last,
		// once the gate let the others go.
		{name: "abandon/node-account-read", block: "abandon", verb: "iam service-accounts describe", arg: node,
			lines: []string{"node account: not read; kept", "reader account: deleted"}},
		{name: "release-no-pool/writer-account-read", block: "release-no-pool", verb: "iam service-accounts describe", arg: writer,
			lines: []string{"writer account: not read; kept"}},
		// The accounts' policies.
		{name: "release/reader-policy-read", block: "release", verb: "iam service-accounts get-iam-policy", arg: reader,
			lines: []string{"reader account policy: not read; its bindings are kept"}, keepsAll: true},
		{name: "release/node-policy-read", block: "release", verb: "iam service-accounts get-iam-policy", arg: node,
			lines: []string{"node account policy: not read; its bindings are kept", "writer grant roles/iam.serviceAccountUser: not read; kept"}, keepsAll: true},
		{name: "abandon/writer-policy-read", block: "abandon", verb: "iam service-accounts get-iam-policy", arg: writer,
			lines: []string{"writer account policy: not read; its bindings are kept"}, keepsAll: true},
		{name: "abandon/node-policy-read", block: "abandon", verb: "iam service-accounts get-iam-policy", arg: node,
			lines: []string{"writer grant roles/iam.serviceAccountUser: not read; kept"}, keepsAll: true},
		{name: "device-rm/writer-policy-read", block: "device-rm", verb: "iam service-accounts get-iam-policy", arg: writer,
			lines: []string{"writer account policy: not read; its bindings are kept"}},
		// The project's policy: its grants are kept, and so are the
		// accounts they name.
		{name: "release/project-policy-read", block: "release", verb: "projects get-iam-policy", arg: anyArg,
			lines: []string{"project policy: not read; its grants below are kept"}, keepsAll: true},
		{name: "abandon/project-policy-read", block: "abandon", verb: "projects get-iam-policy", arg: anyArg,
			lines: []string{"project policy: not read; its grants below are kept"}, keepsAll: true},
		{name: "release-no-pool/project-policy-read", block: "release-no-pool", verb: "projects get-iam-policy", arg: anyArg,
			lines: []string{"project policy: not read; its grants below are kept"}, keepsAll: true},
		{name: "abandon-no-pool/project-policy-read", block: "abandon-no-pool", verb: "projects get-iam-policy", arg: anyArg,
			lines: []string{"project policy: not read; its grants below are kept"}, keepsAll: true},
		// The pool: no provider is deleted or read as absent, and the pool
		// is kept.
		{name: "release/pool-read", block: "release", verb: "iam workload-identity-pools describe", arg: pool,
			lines: []string{"provider: not read; kept", "pool: not read; kept"}, keepsAll: true},
		{name: "abandon/pool-read", block: "abandon", verb: "iam workload-identity-pools describe", arg: pool,
			lines: []string{"reader provider: not read; kept", "writer provider: not read; kept", "pool: not read; kept"}, keepsAll: true},
		{name: "device-rm/pool-read", block: "device-rm", verb: "iam workload-identity-pools describe", arg: pool,
			lines: []string{"provider: not read; kept"}},
		// A provider.
		{name: "release/provider-read", block: "release", verb: "iam workload-identity-pools providers describe",
			arg: func(tb *testBlocks) string { return tb.dev.Roles[0].Provider }, lines: []string{"provider: not read"}, keepsAll: true},
		{name: "abandon/provider-read", block: "abandon", verb: "iam workload-identity-pools providers describe",
			arg:   func(tb *testBlocks) string { return tb.dev.Roles[0].Provider },
			lines: []string{"reader provider: not read; kept", "pool: kept; it still holds a provider"}, keepsAll: true},
		{name: "device-rm/provider-read", block: "device-rm", verb: "iam workload-identity-pools providers describe",
			arg: func(tb *testBlocks) string { return tb.other.Roles[1].Provider }, lines: []string{"provider: not read; kept"}},
		// The pool's providers' listing.
		{name: "release/providers-list", block: "release", verb: "iam workload-identity-pools providers list", arg: anyArg,
			lines: []string{"providers: not listed; any the record does not name go when the pool is deleted"}, keepsAll: true},
		{name: "abandon/providers-list", block: "abandon", verb: "iam workload-identity-pools providers list", arg: anyArg,
			lines: []string{"pool: kept; its providers could not be listed"}, keepsAll: true},
		// A removal.
		{name: "release/grant-remove", block: "release", verb: "projects remove-iam-policy-binding",
			arg: func(*testBlocks) string { return "--role=roles/container.admin" }, lines: []string{"writer grant roles/container.admin" + refusedLine}, keepsAll: true},
		{name: "abandon/node-grant-remove", block: "abandon", verb: "iam service-accounts remove-iam-policy-binding", arg: node,
			lines: []string{"writer grant roles/iam.serviceAccountUser" + refusedLine}, keepsAll: true},
		{name: "device-rm/binding-remove", block: "device-rm", verb: "iam service-accounts remove-iam-policy-binding", arg: writer,
			lines: []string{"writer account binding" + refusedLine}},
		// A delete.
		{name: "device-rm/provider-delete", block: "device-rm", verb: "iam workload-identity-pools providers delete",
			arg: func(tb *testBlocks) string { return tb.other.Roles[0].Provider }, lines: []string{"provider" + refusedLine}},
		{name: "release/pool-delete", block: "release", verb: "iam workload-identity-pools delete", arg: pool,
			lines: []string{"pool" + refusedLine}, keepsAll: true},
		{name: "release/account-delete", block: "release", verb: "iam service-accounts delete", arg: writer,
			lines: []string{"writer account" + refusedLine, "node account: deleted"}},
		{name: "abandon-no-pool/account-delete", block: "abandon-no-pool", verb: "iam service-accounts delete", arg: reader,
			lines: []string{"reader account" + refusedLine}},
		// The project's number, on the pool and the no-pool routes.
		{name: "release/number", block: "release", verb: "projects describe", arg: anyArg, stop: true},
		{name: "abandon/number", block: "abandon", verb: "projects describe", arg: anyArg, stop: true},
		{name: "device-rm/number", block: "device-rm", verb: "projects describe", arg: anyArg, stop: true},
		{name: "abandon-device-add/number", block: "abandon-device-add", verb: "projects describe", arg: anyArg, stop: true},
		{name: "release-no-pool/number", block: "release-no-pool", verb: "projects describe", arg: anyArg, stop: true},
		{name: "abandon-no-pool/number", block: "abandon-no-pool", verb: "projects describe", arg: anyArg, stop: true},
	}
}

// Every teardown, refused at each read, removal and delete in turn, by a
// policy and by an outage, under both ways of describing a soft-deleted
// object: it exits 1 with its not-complete line last, or
// with the number's stop line and no other call; says what it kept; reports
// absent nothing the project still holds; deletes no provider of a pool it
// could not read; keeps the three accounts when a line before them was
// incomplete; and, pasted again once the refusal is gone, completes and
// leaves what a run that met no refusal leaves.
func TestTeardownsUnderRefusals(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	runs := teardownRuns(t, tb)
	for _, c := range refusalCases() {
		for _, m := range refusalMessages {
			msg := m.msg
			t.Run(c.name+"/"+m.name, func(t *testing.T) {
				t.Parallel()
				run, ok := runs[c.block]
				if !ok {
					t.Fatalf("no teardown %s", c.block)
				}
				st := m.mode.state(run.pre)
				st.Refusals = []gcloudtest.Refusal{{Verb: c.verb, Arg: c.arg(tb), Message: msg}}
				f := gcloudtest.New(t, st)
				res := f.Run(run.text, "y")
				after := f.State()
				if after.Refusals[0].Used == 0 {
					t.Fatal("the refusal was never met")
				}
				w := after.World
				if strings.Contains(res.Stdout+res.Stderr, msg[strings.Index(msg, ":")+2:]) {
					t.Error("the block printed the refusal's message")
				}
				switch {
				case c.stop:
					if res.Code != 1 || lastLine(res.Stdout) != numberStop {
						t.Fatalf("exit %d, want the number's stop line last:\n%s", res.Code, res.Stdout)
					}
					for _, call := range after.Log {
						if call.Verb != "projects describe" && call.Verb != "projects list" {
							t.Errorf("after the number's refusal, the block called %s", call.Verb)
						}
					}
					sameWorld(t, "after the number's refusal", w, run.pre)
				default:
					if res.Code != 1 || lastLine(res.Stdout) != teardownIncomplete || strings.Contains(res.Stdout, "Teardown complete.") {
						t.Fatalf("exit %d, want the not-complete line last:\n%s", res.Code, res.Stdout)
					}
					for _, l := range c.lines {
						if !containsLine(res.Stdout, l) {
							t.Errorf("the block does not say %q:\n%s", l, res.Stdout)
						}
					}
					checkAbsentClaims(t, run, res.Stdout, w)
					// A pool not read is kept, and so is every provider in
					// it: none is deleted, whether named or listed.
					if c.verb == "iam workload-identity-pools describe" {
						if got, want := w.Pools[run.inst.Pool], run.pre.Pools[run.inst.Pool]; got.State != want.State || len(got.Providers) != len(want.Providers) {
							t.Errorf("the pool not read is %s with %d providers, want %s with %d", got.State, len(got.Providers), want.State, len(want.Providers))
						}
						for id, p := range run.pre.Pools[run.inst.Pool].Providers {
							if s := w.ProviderState(run.inst.Pool, id); s != p.State {
								t.Errorf("a provider of the pool not read is %s, want %s", s, p.State)
							}
						}
					}
					if run.full {
						kept := 0
						for _, e := range accountEmails(run.inst) {
							if _, ok := w.Accounts[e]; ok {
								kept++
							}
						}
						if c.keepsAll && (kept != 3 || !containsLine(res.Stdout, accountsKept)) {
							t.Errorf("%d accounts kept, want all three, and the line that says so:\n%s", kept, res.Stdout)
						}
						if !c.keepsAll && containsLine(res.Stdout, accountsKept) {
							t.Errorf("the accounts were kept though nothing before them was incomplete:\n%s", res.Stdout)
						}
					}
				}
				after.Refusals = nil
				f.SetState(after)
				complete(t, c.block+" again", f.Run(run.text, "y"), "Teardown")
				sameWorld(t, c.block+" pasted again once the refusal is gone", f.State().World, run.end)
			})
		}
	}
}

// checkAbsentClaims fails t for each "absent" line of out whose object w,
// the project after the run, still holds: an account, a binding of the
// block's members on an account, a grant of the role table, the pool, or a
// provider the block names, which is held while it and its pool are
// ACTIVE.
func checkAbsentClaims(t *testing.T, run teardownRun, out string, w gcloudtest.World) {
	t.Helper()
	var providerLines []string
	for _, l := range strings.Split(out, "\n") {
		label, what, ok := strings.Cut(l, ": ")
		if !ok {
			continue
		}
		if label == "provider" || label == "reader provider" || label == "writer provider" {
			providerLines = append(providerLines, l)
		}
		if what != "absent" {
			continue
		}
		held := false
		known := true
		switch {
		case label == "pool":
			held = w.PoolState(run.inst.Pool) == gcloudtest.Active
		case strings.HasSuffix(label, " account binding"):
			a := accountByWord(strings.TrimSuffix(label, " account binding"))
			e := email(a.id(run.inst), run.inst.Project)
			for _, b := range w.PolicyOf(e) {
				held = held || w.Accounts[e].ID != "" && slices.ContainsFunc(b.Members, run.member)
			}
		case strings.HasSuffix(label, " account"):
			_, held = w.Accounts[email(accountByWord(strings.TrimSuffix(label, " account")).id(run.inst), run.inst.Project)]
		case strings.Contains(label, " grant "):
			known = false
			for _, g := range roleTable {
				if grantLabel(g) != label {
					continue
				}
				known = true
				member := "serviceAccount:" + email(g.member.id(run.inst), run.inst.Project)
				on := ""
				if g.on == onNodeAccount {
					on = email(run.inst.NodeAccount, run.inst.Project)
				}
				held = w.Holds(on, g.role, member)
			}
		case label == "provider" || label == "reader provider" || label == "writer provider":
			// Checked below, by its place among the provider lines.
		default:
			known = false
		}
		if !known {
			t.Errorf("an absent line the check does not know: %q", l)
		}
		if held {
			t.Errorf("%q, and the project still holds it", l)
		}
	}
	for i, l := range providerLines {
		if i >= len(run.named) {
			break
		}
		if strings.HasSuffix(l, ": absent") && w.PoolState(run.inst.Pool) == gcloudtest.Active &&
			w.ProviderState(run.inst.Pool, run.named[i]) == gcloudtest.Active {
			t.Errorf("%q, and the project still holds that provider", l)
		}
	}
}

// accountByWord is the account whose word is word.
func accountByWord(word string) account {
	for _, a := range []account{readerAccount, writerAccount, nodeAccount} {
		if a.word() == word {
			return a
		}
	}
	return 0
}
