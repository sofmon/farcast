package setupblock

// Setup's block, run under sh against the fake gcloud (the M3b plan's
// M3b.5): end to end, after every prefix of itself, under refusals, at a
// DELETED pool or provider, and with what Google has not yet settled.

import (
	"strconv"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/setupblock/gcloudtest"
)

// expectSetup is what Setup(inst, dev) leaves of w when nothing is refused:
// the APIs enabled; the pool; one provider per role, its trust store the
// role's anchor alone, D3's mapping and the role's condition; the writer's,
// the reader's and the node's accounts, created in that order, with no
// display name; the role table's grants, the storage grant under the drawn
// title, the instance's expression and no description; and each role ID's
// principal bound on its own account.
func expectSetup(t *testing.T, w gcloudtest.World, inst Instance, dev Device) gcloudtest.World {
	t.Helper()
	e := w.Clone()
	e.APIs = withSetupAPIs(e.APIs)
	pool := gcloudtest.Pool{State: gcloudtest.Active, Providers: map[string]gcloudtest.Provider{}}
	for _, a := range dev.Roles {
		pool.Providers[a.Provider] = gcloudtest.Provider{State: gcloudtest.Active, Mapping: devicekey.AttributeMapping,
			Condition: devicekey.AttributeCondition(a.RoleID), Anchors: [][]byte{a.AnchorDER}}
	}
	if e.Pools == nil {
		e.Pools = map[string]gcloudtest.Pool{}
	}
	e.Pools[inst.Pool] = pool
	for _, a := range accountOrder {
		if _, ok := e.CreateAccount(a.id(inst)); !ok {
			t.Fatal("an account of the instance's is in the base world")
		}
	}
	for _, g := range roleTable {
		member := "serviceAccount:" + email(g.member.id(inst), inst.Project)
		var cond *gcloudtest.Condition
		if g.conditional {
			cond = &gcloudtest.Condition{Title: inst.ConditionTitle, Expression: storageExpression(inst.BucketPrefix)}
		}
		on := ""
		if g.on == onNodeAccount {
			on = email(inst.NodeAccount, inst.Project)
		}
		e.Grant(on, g.role, member, cond)
	}
	for _, a := range dev.Roles {
		acct := readerAccount
		if a.Role == devicekey.Writer {
			acct = writerAccount
		}
		e.Grant(email(acct.id(inst), inst.Project), bindingRole, principalOf(t, inst, a.RoleID), nil)
	}
	return e
}

// setupLineOf is the line Setup prints for inst and dev, with the fake's
// number.
func setupLineOf(inst Instance, dev Device) string {
	reader, writer := "", AbsentField
	for _, a := range dev.Roles {
		if a.Role == devicekey.Writer {
			writer = a.Provider
		} else {
			reader = a.Provider
		}
	}
	return strings.Join([]string{SetupLineTag, inst.Project, testNumber, inst.Pool, reader, writer,
		inst.ReaderAccount, inst.WriterAccount, inst.NodeAccount}, " ")
}

// partLineOf is the setup line InstancePart and GoogleMadeKey print for
// inst, with the fake's number: no pool and no provider.
func partLineOf(inst Instance) string {
	return strings.Join([]string{SetupLineTag, inst.Project, testNumber, AbsentField, AbsentField, AbsentField,
		inst.ReaderAccount, inst.WriterAccount, inst.NodeAccount}, " ")
}

// setupLines are the lines of out that begin with the setup line's tag.
func setupLines(out string) []string {
	var got []string
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, SetupLineTag+" ") {
			got = append(got, l)
		}
	}
	return got
}

// Setup, run on a project holding none of the instance's objects, asks once,
// creates exactly what D7 lists, prints the setup line last, and once;
// pasted again, it changes nothing and prints the same line. For a
// writer-capable device and for a reader-only one, whose line names no
// writer provider.
func TestSetupRunsEndToEnd(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	for _, c := range []struct {
		block string
		dev   Device
	}{{"setup", tb.dev}, {"setup-reader", tb.reader}} {
		t.Run(c.block, func(t *testing.T) {
			base := baseWorld(t, tb.inst.Project)
			f := gcloudtest.New(t, deletedModes[0].state(base))
			text := tb.blocks[c.block].Text
			res := f.Run(text, "y")
			want := setupLineOf(tb.inst, c.dev)
			if res.Code != 0 || lastLine(res.Stdout) != want || res.Prompts != 1 {
				t.Fatalf("exit %d, %d questions, last line not the setup line:\n%s%s", res.Code, res.Prompts, res.Stdout, res.Stderr)
			}
			if got := setupLines(res.Stdout); len(got) != 1 || !strings.Contains(res.Stdout, "\nSetup complete.\n") {
				t.Errorf("the setup line is printed %d times, or with no done line before it", len(got))
			}
			sameWorld(t, "after the setup", f.State().World, expectSetup(t, base, tb.inst, c.dev))

			after := f.State().World
			again := f.Run(text, "y")
			if again.Code != 0 || lastLine(again.Stdout) != want {
				t.Fatalf("pasted again: exit %d\n%s", again.Code, again.Stdout)
			}
			sameWorld(t, "after the setup pasted again", f.State().World, after)
			for _, l := range []string{"pool: exists", "reader provider: exists", "writer account: exists", "API iam.googleapis.com: already enabled"} {
				if !strings.Contains(again.Stdout, l+"\n") {
					t.Errorf("pasted again, it does not say %q", l)
				}
			}
		})
	}
}

// After any prefix of itself, the setup pasted again completes, prints the
// same line, and leaves the project as one whole run does: it can be pasted
// again after a failure that stopped it part way (D7).
func TestSetupResumesAfterEveryPrefix(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	base := baseWorld(t, tb.inst.Project)
	text := tb.blocks["setup"].Text
	res, worlds := chain(t, deletedModes[0], base, text, "y")
	if res.Code != 0 {
		t.Fatalf("the setup did not complete:\n%s", res.Stdout)
	}
	final := worlds[len(worlds)-1]
	sameWorld(t, "the whole run", final, expectSetup(t, base, tb.inst, tb.dev))
	prefixes := distinct(worlds, false)
	if len(prefixes) < 20 {
		t.Fatalf("the setup changed the project %d times; the chain is not recording", len(prefixes)-1)
	}
	for i, w := range prefixes[1 : len(prefixes)-1] {
		t.Run("after-change-"+strconv.Itoa(i+1), func(t *testing.T) {
			t.Parallel()
			f := gcloudtest.New(t, deletedModes[0].state(w))
			res := f.Run(text, "y")
			if res.Code != 0 || lastLine(res.Stdout) != setupLineOf(tb.inst, tb.dev) {
				t.Fatalf("resumed: exit %d\n%s%s", res.Code, res.Stdout, res.Stderr)
			}
			sameWorld(t, "resumed", f.State().World, final)
		})
	}
}

// A refusal names the policy that refused it, or says the message names
// none, and never prints the message (fallback 4). A grant's or a binding's
// refusal marks the setup incomplete and the rest is still tried; any other
// stops it where it is. Either way the setup line is not printed, and the
// same block pasted once the refusal is gone completes. A refusal that never
// settles is tried as its retry bounds it: retry 5 times, waiting 5, 10, 15
// and 20 s between; retry_slow 7 times, waiting 10 to 60 s.
func TestSetupRefusalsNameThePolicy(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	const incomplete = "Setup not complete: a line above was refused or not read, and a refused line says whether a policy refused it. Unless a policy did, paste this block again."
	// The waits of a retry that never settles: retry's and retry_slow's.
	const fast, slow = "5 10 15 20", "10 20 30 40 50 60"
	for _, c := range []struct {
		name, verb, arg, msg, secret string
		line, last                   string
		sleeps                       string // each sleep's seconds, in order
	}{
		{name: "domain-restricted-sharing", verb: "projects add-iam-policy-binding", arg: "--role=roles/storage.admin",
			msg:    "FAILED_PRECONDITION: One or more users named in the policy do not belong to a permitted customer, perhaps due to an organization policy.",
			secret: "users named in the policy",
			line:   "writer grant roles/storage.admin: refused by policy: iam.allowedPolicyMemberDomains", last: incomplete, sleeps: slow},
		{name: "two-constraints-on-a-binding", verb: "iam service-accounts add-iam-policy-binding", arg: "--role=roles/iam.workloadIdentityUser",
			msg:    "FAILED_PRECONDITION: Operation denied by org policy: [constraints/iam.managed.allowedPolicyMembers, constraints/iam.allowedPolicyMemberDomains]",
			secret: "Operation denied",
			line:   "reader binding: refused by policy: iam.allowedPolicyMemberDomains iam.managed.allowedPolicyMembers", last: incomplete,
			sleeps: slow + " " + slow}, // the reader's binding and the writer's
		{name: "an-organizations-own-constraint", verb: "projects add-iam-policy-binding", arg: "--role=roles/container.admin",
			msg:    "FAILED_PRECONDITION: Operation denied by custom org policies: [\"customConstraints/custom.noOutsiders\": \"No outsiders in this company.\"]",
			secret: "outsiders in this",
			line:   "writer grant roles/container.admin: refused by policy: custom.noOutsiders", last: incomplete, sleeps: slow},
		{name: "no-policy-named", verb: "projects add-iam-policy-binding", arg: "--role=roles/container.admin",
			msg: "PERMISSION_DENIED: Policy update access denied.", secret: "access denied",
			line: "writer grant roles/container.admin: refused; the message names no policy", last: incomplete, sleeps: slow},
		{name: "account-creation-disabled", verb: "iam service-accounts create",
			msg:    "FAILED_PRECONDITION: Service account creation is not allowed on this project. constraints/iam.disableServiceAccountCreation",
			secret: "creation is not allowed",
			line:   "writer account: refused by policy: iam.disableServiceAccountCreation", last: stopLine, sleeps: fast},
		{name: "pool-refused", verb: "iam workload-identity-pools create",
			msg: "FAILED_PRECONDITION: violates constraint constraints/iam.workloadIdentityPoolProviders", secret: "violates",
			line: "pool: refused by policy: iam.workloadIdentityPoolProviders", last: "Stopped: nothing was created.", sleeps: fast},
		{name: "provider-refused", verb: "iam workload-identity-pools providers create-x509",
			msg: "INVALID_ARGUMENT: the trust anchor violates constraints/iam.workloadIdentityPoolProviders", secret: "trust anchor",
			line: "reader provider: refused by policy: iam.workloadIdentityPoolProviders", last: stopLine, sleeps: fast},
		{name: "billing", verb: "services enable", arg: "sts.googleapis.com",
			msg: "FAILED_PRECONDITION: Billing account for project is not found. Billing must be enabled.", secret: "Billing account",
			line: "API sts.googleapis.com: refused; the message names no policy; the message names billing", last: "Stopped before creating anything.", sleeps: fast},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			base := baseWorld(t, tb.inst.Project)
			st := deletedModes[0].state(base)
			st.Refusals = []gcloudtest.Refusal{{Verb: c.verb, Arg: c.arg, Message: c.msg}}
			f := gcloudtest.New(t, st)
			text := tb.blocks["setup"].Text
			res := f.Run(text, "y")
			if res.Code != 1 || len(setupLines(res.Stdout)) != 0 {
				t.Fatalf("a refused setup exits %d, or prints the setup line:\n%s", res.Code, res.Stdout)
			}
			if !strings.Contains(res.Stdout, "\n"+c.line+"\n") || lastLine(res.Stdout) != c.last {
				t.Errorf("want %q, then %q last:\n%s", c.line, c.last, res.Stdout)
			}
			if strings.Contains(res.Stdout+res.Stderr, c.secret) {
				t.Error("the block printed the refusal's message")
			}
			if got := strings.Join(res.Sleeps, " "); got != c.sleeps {
				t.Errorf("the retries slept %q, want %q", got, c.sleeps)
			}
			got := f.State()
			if got.Refusals[0].Used == 0 {
				t.Fatal("the refusal was never met")
			}
			got.Refusals = nil
			f.SetState(got)
			again := f.Run(text, "y")
			if again.Code != 0 || lastLine(again.Stdout) != setupLineOf(tb.inst, tb.dev) {
				t.Fatalf("pasted again once the refusal is gone: exit %d\n%s", again.Code, again.Stdout)
			}
			sameWorld(t, "pasted again", f.State().World, expectSetup(t, base, tb.inst, tb.dev))
		})
	}
}

// A refusal that stops the setup before the accounts leaves no account and
// no grant: what comes after the stop line is not created.
func TestSetupStopsBeforeWhatComesAfter(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	base := baseWorld(t, tb.inst.Project)
	st := deletedModes[0].state(base)
	st.Refusals = []gcloudtest.Refusal{{Verb: "iam workload-identity-pools providers create-x509", Message: "INVALID_ARGUMENT: no"}}
	f := gcloudtest.New(t, st)
	res := f.Run(tb.blocks["setup"].Text, "y")
	if res.Code != 1 || lastLine(res.Stdout) != stopLine {
		t.Fatalf("exit %d:\n%s", res.Code, res.Stdout)
	}
	w := f.State().World
	for _, e := range accountEmails(tb.inst) {
		if _, ok := w.Accounts[e]; ok {
			t.Error("an account was created after the stop")
		}
	}
	if len(w.Pools[tb.inst.Pool].Providers) != 0 {
		t.Error("a provider was created")
	}
	for _, c := range f.State().Log {
		if strings.Contains(c.Verb, "add-iam-policy-binding") || c.Verb == "iam service-accounts create" {
			t.Errorf("after the stop, the setup called %s", c.Verb)
		}
	}
}

// A pool or a provider whose ID is DELETED stops the setup with a clear line
// before it creates anything after it, whichever way Google describes a
// soft-deleted object; once the reservation ends, the same block completes.
func TestSetupStopsAtADeletedPoolOrProvider(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	reader := tb.dev.Roles[0]
	for _, m := range deletedModes {
		for _, c := range []struct {
			what string
			// deleted makes the world hold the deleted object.
			deleted func(*gcloudtest.World)
			shown   string // the line, last, when a describe shows DELETED
			hidden  string // the line when it answers NOT_FOUND
			last    string // the last line then
		}{
			{"pool", func(w *gcloudtest.World) {
				w.Pools[tb.inst.Pool] = gcloudtest.Pool{State: gcloudtest.Active}
				w.DeletePool(tb.inst.Pool)
			},
				"pool: DELETED. Google keeps a deleted pool for about 30 days, and this setup cannot use it. Stopped: nothing was created.",
				"pool: refused; the message names no policy; the ID may be a deleted one, which Google keeps for about 30 days",
				"Stopped: nothing was created."},
			{"provider", func(w *gcloudtest.World) {
				w.Pools[tb.inst.Pool] = gcloudtest.Pool{State: gcloudtest.Active, Providers: map[string]gcloudtest.Provider{
					reader.Provider: {State: gcloudtest.Active, Mapping: devicekey.AttributeMapping, Condition: devicekey.AttributeCondition(reader.RoleID), Anchors: [][]byte{reader.AnchorDER}}}}
				w.DeleteProvider(tb.inst.Pool, reader.Provider)
			},
				"reader provider: DELETED. Google keeps a deleted provider for about 30 days, and this block cannot use it. " + stopLine,
				"reader provider: refused; the message names no policy; the ID may be a deleted one, which Google keeps for about 30 days",
				stopLine},
		} {
			t.Run(m.name+"/"+c.what, func(t *testing.T) {
				t.Parallel()
				base := baseWorld(t, tb.inst.Project)
				c.deleted(&base)
				f := gcloudtest.New(t, m.state(base))
				text := tb.blocks["setup"].Text
				res := f.Run(text, "y")
				want, last := c.shown, c.shown
				if m.describe == gcloudtest.DescribeNotFound {
					want, last = c.hidden, c.last
				}
				if res.Code != 1 || !strings.Contains(res.Stdout, "\n"+want+"\n") || lastLine(res.Stdout) != last || len(setupLines(res.Stdout)) != 0 {
					t.Fatalf("exit %d; want %q:\n%s", res.Code, want, res.Stdout)
				}
				w := f.State().World
				for _, e := range accountEmails(tb.inst) {
					if _, ok := w.Accounts[e]; ok {
						t.Error("an account was created")
					}
				}
				w.Advance(30)
				st := f.State()
				st.World = w
				f.SetState(st)
				again := f.Run(text, "y")
				if again.Code != 0 || lastLine(again.Stdout) != setupLineOf(tb.inst, tb.dev) {
					t.Fatalf("after the reservation: exit %d\n%s", again.Code, again.Stdout)
				}
			})
		}
	}
}

// What Google has not settled yet is retried: an API's enabling with retry
// (5 s, then 10 s, ...), a grant or a binding that names an account the block
// just created with retry_slow (10 s, then 20 s, ...), which waits 210 s in
// all before it gives up and marks the setup incomplete.
func TestSetupRetriesWhatGoogleHasNotSettled(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	text := tb.blocks["setup"].Text
	base := baseWorld(t, tb.inst.Project)
	st := deletedModes[0].state(base)
	st.Refusals = []gcloudtest.Refusal{
		{Verb: "services enable", Arg: "sts.googleapis.com", Times: 1, Message: "UNAVAILABLE: try again"},
		{Verb: "iam service-accounts add-iam-policy-binding", Arg: "--role=roles/iam.workloadIdentityUser", Times: 2,
			Message: "NOT_FOUND: Service account does not exist."},
	}
	f := gcloudtest.New(t, st)
	res := f.Run(text, "y")
	if res.Code != 0 || lastLine(res.Stdout) != setupLineOf(tb.inst, tb.dev) {
		t.Fatalf("exit %d\n%s", res.Code, res.Stdout)
	}
	if strings.Join(res.Sleeps, " ") != "5 10 20" {
		t.Errorf("the retries slept %v, want 5, then 10 and 20", res.Sleeps)
	}
	sameWorld(t, "after the retries", f.State().World, expectSetup(t, base, tb.inst, tb.dev))

	st = deletedModes[0].state(base)
	st.Refusals = []gcloudtest.Refusal{{Verb: "iam service-accounts add-iam-policy-binding", Arg: "--role=roles/iam.workloadIdentityUser",
		Message: "NOT_FOUND: Service account does not exist."}}
	f = gcloudtest.New(t, st)
	res = f.Run(text, "y")
	total := 0
	for _, s := range res.Sleeps {
		n, err := strconv.Atoi(s)
		if err != nil {
			t.Fatal(err)
		}
		total += n
	}
	if res.Code != 1 || len(setupLines(res.Stdout)) != 0 || total != 2*210 || !strings.Contains(res.Stdout, "\nwriter binding: refused; the message names no policy\n") {
		t.Errorf("a binding never settled: exit %d, slept %d s in all, want 420 over two bindings:\n%s", res.Code, total, res.Stdout)
	}
}

// A no to the project's question, or no answer, stops the block before it
// calls gcloud at all; so does a project number that cannot be read, before
// it creates anything.
func TestSetupChangesNothingWithoutAYesOrANumber(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	text := tb.blocks["setup"].Text
	for _, answers := range [][]string{{"n"}, {""}, {"yes"}, nil} {
		base := baseWorld(t, tb.inst.Project)
		f := gcloudtest.New(t, deletedModes[0].state(base))
		res := f.Run(text, answers...)
		if res.Code == 0 || len(f.State().Log) != 0 {
			t.Errorf("answered %q: exit %d, %d gcloud calls", answers, res.Code, len(f.State().Log))
		}
		if answers != nil && !strings.Contains(res.Stderr, "Nothing was changed.") {
			t.Errorf("answered %q: it does not say nothing was changed", answers)
		}
		sameWorld(t, "after a no", f.State().World, base)
	}
	base := baseWorld(t, tb.inst.Project)
	st := deletedModes[0].state(base)
	st.Refusals = []gcloudtest.Refusal{{Verb: "projects describe", Message: "PERMISSION_DENIED: no"}}
	f := gcloudtest.New(t, st)
	res := f.Run(text, "y")
	if res.Code != 1 || lastLine(res.Stdout) != "project number: not read. Stopped before creating or removing anything." {
		t.Fatalf("an unread number: exit %d\n%s", res.Code, res.Stdout)
	}
	for _, c := range f.State().Log {
		if c.Mutated && c.Verb != "services enable" {
			t.Errorf("with no number, the setup called %s", c.Verb)
		}
	}
}
