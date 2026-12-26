package setupblock

// The other blocks, run under sh against the fake gcloud: AddDevice,
// AddWriterRole, Renew, AbandonDeviceAdd, InstancePart and GoogleMadeKey;
// the harness's terminal; and the fake's verbs, each one a block calls.

import (
	"crypto/sha256"
	"encoding/hex"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/setupblock/gcloudtest"
)

// expectAddRoles is what a device addition of roles leaves of w: each
// role's provider, its trust store the role's anchor alone, D3's mapping and
// the role's condition, and each role ID's principal bound on its own
// account.
func expectAddRoles(t *testing.T, w gcloudtest.World, inst Instance, roles []Anchor) gcloudtest.World {
	t.Helper()
	e := w.Clone()
	p := e.Pools[inst.Pool]
	for _, a := range roles {
		p.Providers[a.Provider] = gcloudtest.Provider{State: gcloudtest.Active, Mapping: devicekey.AttributeMapping,
			Condition: devicekey.AttributeCondition(a.RoleID), Anchors: [][]byte{a.AnchorDER}}
	}
	e.Pools[inst.Pool] = p
	for _, a := range roles {
		acct := readerAccount
		if a.Role == devicekey.Writer {
			acct = writerAccount
		}
		e.Grant(email(acct.id(inst), inst.Project), bindingRole, principalOf(t, inst, a.RoleID), nil)
	}
	return e
}

// expectPart is what InstancePart, or GoogleMadeKey, leaves of w: the
// APIs, the three accounts and the role table's grants; no pool.
func expectPart(t *testing.T, w gcloudtest.World, inst Instance) gcloudtest.World {
	t.Helper()
	e := expectSetup(t, w, inst, Device{})
	delete(e.Pools, inst.Pool)
	return e
}

// AddDevice, run after the setup, creates the device's providers and its
// bindings and nothing else; after any prefix of itself it completes again
// and leaves the same; a reader-only device's adds one provider and one
// binding.
func TestAddDeviceRuns(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	installed := expectSetup(t, baseWorld(t, tb.inst.Project), tb.inst, tb.dev)
	text := tb.blocks["add-device"].Text
	res, worlds := chain(t, deletedModes[0], installed, text, "y")
	complete(t, "add-device", res, "Device addition")
	final := worlds[len(worlds)-1]
	sameWorld(t, "add-device", final, expectAddRoles(t, installed, tb.inst, tb.other.Roles))
	prefixes := distinct(worlds, false)
	if len(prefixes) != 5 {
		t.Errorf("add-device made %d changes, want 4: two providers and two bindings", len(prefixes)-1)
	}
	for i, w := range prefixes[1:] {
		t.Run("after-change-"+strconv.Itoa(i+1), func(t *testing.T) {
			t.Parallel()
			f := gcloudtest.New(t, deletedModes[0].state(w))
			complete(t, "add-device again", f.Run(text, "y"), "Device addition")
			sameWorld(t, "add-device again", f.State().World, final)
		})
	}
	t.Run("reader-only", func(t *testing.T) {
		t.Parallel()
		f := gcloudtest.New(t, deletedModes[0].state(installed))
		complete(t, "add-device-reader", f.Run(tb.blocks["add-device-reader"].Text, "y"), "Device addition")
		sameWorld(t, "add-device-reader", f.State().World, expectAddRoles(t, installed, tb.inst, tb.reader.Roles))
	})
}

// AddDevice and AddWriterRole stop before they create anything when the
// pool is absent or DELETED; at a DELETED provider ID they stop with a
// clear line, whichever way Google describes it.
func TestAddingStopsAtAnAbsentOrDeletedObject(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	const poolLine = "pool: absent or DELETED. Stopped: nothing was created."
	for _, m := range deletedModes {
		for _, c := range []struct {
			name  string
			world func(t *testing.T) gcloudtest.World
			want  string
		}{
			{"no-pool", func(t *testing.T) gcloudtest.World { return baseWorld(t, tb.inst.Project) }, poolLine},
			{"deleted-pool", func(t *testing.T) gcloudtest.World {
				w := expectSetup(t, baseWorld(t, tb.inst.Project), tb.inst, tb.dev)
				for _, a := range tb.dev.Roles {
					w.DeleteProvider(tb.inst.Pool, a.Provider)
				}
				w.DeletePool(tb.inst.Pool)
				return w
			}, poolLine},
			{"deleted-provider", func(t *testing.T) gcloudtest.World {
				w := expectAddRoles(t, expectSetup(t, baseWorld(t, tb.inst.Project), tb.inst, tb.dev), tb.inst, tb.other.Roles[:1])
				w = expectDeviceRm(t, w, tb.inst, providersOf(Device{Roles: tb.other.Roles[:1]}))
				return w
			}, ""},
		} {
			t.Run(m.name+"/"+c.name, func(t *testing.T) {
				t.Parallel()
				w := c.world(t)
				f := gcloudtest.New(t, m.state(w))
				res := f.Run(tb.blocks["add-device"].Text, "y")
				want := c.want
				if want == "" {
					want = "reader provider: DELETED. Google keeps a deleted provider for about 30 days, and this block cannot use it. " + stopLine
					if m.describe == gcloudtest.DescribeNotFound {
						want = "reader provider: refused; the message names no policy; the ID may be a deleted one, which Google keeps for about 30 days"
					}
				}
				if res.Code != 1 || !containsLine(res.Stdout, want) {
					t.Fatalf("exit %d, want %q:\n%s", res.Code, want, res.Stdout)
				}
				sameWorld(t, "a stopped addition", f.State().World, w)
				if c.want != "" {
					res := f.Run(tb.blocks["add-writer"].Text, "y")
					if res.Code != 1 || lastLine(res.Stdout) != poolLine {
						t.Errorf("add-writer: exit %d:\n%s", res.Code, res.Stdout)
					}
				}
			})
		}
	}
}

// AddWriterRole, on a reader-only device's instance, creates the writer's
// own provider, its trust store the writer anchor alone and its condition
// the writer ID's, and binds the writer ID's principal on the writer account
// alone; the reader's provider is not touched.
func TestAddWriterRoleRuns(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	installed := expectSetup(t, baseWorld(t, tb.inst.Project), tb.inst, tb.reader)
	f := gcloudtest.New(t, deletedModes[0].state(installed))
	text := tb.blocks["add-writer"].Text
	complete(t, "add-writer", f.Run(text, "y"), "Device addition")
	want := expectAddRoles(t, installed, tb.inst, tb.other.Roles[1:])
	sameWorld(t, "add-writer", f.State().World, want)
	complete(t, "add-writer again", f.Run(text, "y"), "Device addition")
	sameWorld(t, "add-writer again", f.State().World, want)
}

// Renew replaces each provider's trust store with the device's new anchor
// alone and changes nothing else: the principals, the mapping, the
// conditions and the bindings stay. Pasted again it leaves the same. A
// provider that cannot be updated is refused, the other still updated, and
// the renewal is marked incomplete.
func TestRenewRuns(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	installed := expectSetup(t, baseWorld(t, tb.inst.Project), tb.inst, tb.dev)
	renewed := installed.Clone()
	for _, a := range tb.renewed.Roles {
		p := renewed.Pools[tb.inst.Pool]
		pr := p.Providers[a.Provider]
		pr.Anchors = [][]byte{a.AnchorDER}
		p.Providers[a.Provider] = pr
	}
	text := tb.blocks["renew"].Text
	f := gcloudtest.New(t, deletedModes[0].state(installed))
	complete(t, "renew", f.Run(text, "y"), "Renewal")
	sameWorld(t, "renew", f.State().World, renewed)
	complete(t, "renew again", f.Run(text, "y"), "Renewal")
	sameWorld(t, "renew again", f.State().World, renewed)

	for _, m := range deletedModes {
		w := installed.Clone()
		w.DeleteProvider(tb.inst.Pool, tb.dev.Roles[0].Provider)
		f := gcloudtest.New(t, m.state(w))
		res := f.Run(text, "y")
		if res.Code != 1 || !containsLine(res.Stdout, "reader provider: refused; the message names no policy") ||
			!strings.HasPrefix(lastLine(res.Stdout), "Renewal not complete") || !containsLine(res.Stdout, "writer provider: updated") {
			t.Errorf("%s: a renewal with a deleted provider: exit %d\n%s", m.name, res.Code, res.Stdout)
		}
		if got := f.State().World.Pools[tb.inst.Pool].Providers[tb.dev.Roles[1].Provider].Anchors; len(got) != 1 || !slices.Equal(got[0], tb.renewed.Roles[1].AnchorDER) {
			t.Errorf("%s: the writer's provider was not renewed beside the refusal", m.name)
		}
	}

	// A renewal Google refuses for the anchor's validity names that, as
	// M3a's updateTrust did, and never prints the message.
	st := deletedModes[0].state(installed)
	st.Refusals = []gcloudtest.Refusal{{Verb: "iam workload-identity-pools providers update-x509", Arg: tb.dev.Roles[1].Provider,
		Message: "INVALID_ARGUMENT: the certificate's lifetime exceeds the maximum limit allowed for a trust anchor"}}
	f = gcloudtest.New(t, st)
	res := f.Run(text, "y")
	if res.Code != 1 || !containsLine(res.Stdout, "writer provider: refused; the message names no policy; the message names a limit; the message names a validity or lifetime") ||
		!containsLine(res.Stdout, "reader provider: updated") || !strings.HasPrefix(lastLine(res.Stdout), "Renewal not complete") {
		t.Errorf("a renewal refused for its anchor's lifetime: exit %d\n%s", res.Code, res.Stdout)
	}
	if strings.Contains(res.Stdout+res.Stderr, "maximum") {
		t.Error("the block printed the refusal's message")
	}
}

// AbandonDeviceAdd, run after a device's addition, deletes that device's
// providers and removes its principals' bindings, and touches nothing of
// the instance's: the pool, the accounts, the grants, and the first
// device's providers and bindings stay (the plan's §11, gap 7).
func TestAbandonDeviceAddTouchesOnlyItsDevice(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	installed := expectSetup(t, baseWorld(t, tb.inst.Project), tb.inst, tb.dev)
	added := expectAddRoles(t, installed, tb.inst, tb.other.Roles)
	f := gcloudtest.New(t, deletedModes[0].state(added))
	complete(t, "abandon-device-add", f.Run(tb.blocks["abandon-device-add"].Text, "y"), "Teardown")
	w := f.State().World
	if w.PoolState(tb.inst.Pool) != gcloudtest.Active {
		t.Error("the pool is not ACTIVE")
	}
	for _, a := range tb.dev.Roles {
		if w.ProviderState(tb.inst.Pool, a.Provider) != gcloudtest.Active {
			t.Errorf("the first device's %s provider is not ACTIVE", a.Role)
		}
	}
	for _, a := range tb.other.Roles {
		if w.ProviderState(tb.inst.Pool, a.Provider) != gcloudtest.Deleted {
			t.Errorf("the added device's %s provider is not DELETED", a.Role)
		}
	}
	for _, e := range accountEmails(tb.inst) {
		if _, ok := w.Accounts[e]; !ok {
			t.Error("an account of the instance's is gone")
		}
	}
	// What is left is the instance as the first device installed it, but
	// for the added device's DELETED providers.
	want := installed.Clone()
	for id, pr := range w.Pools[tb.inst.Pool].Providers {
		if pr.State == gcloudtest.Deleted {
			p := want.Pools[tb.inst.Pool]
			p.Providers[id] = pr
			want.Pools[tb.inst.Pool] = p
		}
	}
	sameWorld(t, "abandon-device-add", w, want)
}

// InstancePart and GoogleMadeKey create the three accounts and their grants,
// and no pool, provider or binding; each then prints the setup line once,
// with the fake's number and no pool or provider, and GoogleMadeKey after it
// the console steps that make the writer account's key; neither line nor
// steps print unless nothing was refused. Neither calls gcloud about a key.
func TestThePartsRun(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	inst := noPool(tb)
	line := partLineOf(inst)
	for _, name := range []string{"part", "google-made-key"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			base := baseWorld(t, tb.inst.Project)
			f := gcloudtest.New(t, deletedModes[0].state(base))
			text := tb.blocks[name].Text
			res := f.Run(text, "y")
			steps := strings.Contains(res.Stdout, "\nNext, in the console:\n")
			if res.Code != 0 || !containsLine(res.Stdout, "Setup complete.") || steps != (name == "google-made-key") {
				t.Fatalf("exit %d, console steps %v:\n%s", res.Code, steps, res.Stdout)
			}
			if got := setupLines(res.Stdout); len(got) != 1 || got[0] != line {
				t.Errorf("the setup lines are %q, want %q once", got, line)
			}
			done, at := strings.Index(res.Stdout, "Setup complete.\n"), strings.Index(res.Stdout, "\n"+line+"\n")
			if done < 0 || at < done {
				t.Errorf("the setup line does not follow the done line:\n%s", res.Stdout)
			}
			if name == "google-made-key" {
				after := res.Stdout[strings.Index(res.Stdout, "Setup complete."):]
				for _, want := range []string{email(inst.WriterAccount, inst.Project), "Google made this key: it does not expire"} {
					if !strings.Contains(after, want) {
						t.Errorf("the console steps lack %q", want)
					}
				}
				if next := strings.Index(res.Stdout, "\nNext, in the console:\n"); next < at {
					t.Errorf("the console steps come before the setup line:\n%s", res.Stdout)
				}
			} else if lastLine(res.Stdout) != line {
				t.Errorf("the part's last line is %q, want the setup line", lastLine(res.Stdout))
			}
			sameWorld(t, name, f.State().World, expectPart(t, base, inst))
			for _, c := range f.State().Log {
				if strings.Contains(c.Verb, "key") || strings.Contains(c.Verb, "workload-identity-pools") {
					t.Errorf("%s calls %s", name, c.Verb)
				}
			}

			st := deletedModes[0].state(base)
			st.Refusals = []gcloudtest.Refusal{{Verb: "projects add-iam-policy-binding", Arg: "--role=roles/storage.admin", Message: "FAILED_PRECONDITION: no"}}
			f = gcloudtest.New(t, st)
			res = f.Run(text, "y")
			if res.Code != 1 || strings.Contains(res.Stdout, "Next, in the console:") || len(setupLines(res.Stdout)) != 0 ||
				!strings.HasPrefix(lastLine(res.Stdout), "Setup not complete") {
				t.Errorf("refused: exit %d:\n%s", res.Code, res.Stdout)
			}
		})
	}
}

// The harness replaces the terminal in its copy only: its two forms are the
// product's, the copy names /dev/tty nowhere, differs from the block only
// there, and the block itself keeps its text and its digest
// (TestProductTextNamesTheTerminal pins the product's /dev/tty).
func TestTheHarnessReplacesTheTerminalInItsCopyOnly(t *testing.T) {
	t.Parallel()
	if gcloudtest.TTYOut != TerminalOut || gcloudtest.TTYIn != TerminalIn {
		t.Fatal("the harness's terminal is not the product's")
	}
	tb := newTestBlocks(t)
	b := tb.blocks["setup"]
	f := gcloudtest.New(t, deletedModes[0].state(baseWorld(t, tb.inst.Project)))
	res := f.Run(b.Text, "n")
	if strings.Contains(res.Copy, "/dev/tty") || !strings.Contains(b.Text, TerminalOut) || !strings.Contains(b.Text, TerminalIn) {
		t.Error("the copy names /dev/tty, or the block does not")
	}
	if strings.ReplaceAll(strings.ReplaceAll(b.Text, TerminalOut, ">&2"), TerminalIn, "<&3") != res.Copy {
		t.Error("the copy differs from the block other than at the terminal")
	}
	sum := sha256.Sum256([]byte(b.Text))
	if hex.EncodeToString(sum[:]) != b.SHA256 || res.Prompts != 1 {
		t.Errorf("the block changed under the harness, or asked %d questions", res.Prompts)
	}
}

// Every verb the fake models is one a block calls: run in turn, the blocks
// call each, and none other (the fake refuses any other as not modelled). The
// setup that makes its project runs first, on a project that is not made yet;
// the others go on from what it leaves.
func TestEveryModelledVerbIsOneABlockCalls(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	f := gcloudtest.New(t, deletedModes[0].state(gcloudtest.NewUnmadeWorld(tb.inst.Project, testNumber,
		gcloudtest.BillingAccount{ID: "01ABCD-2EF345-6789AB", Name: "One", Open: true})))
	called := map[string]bool{}
	for _, name := range []string{"setup-new", "setup", "add-device", "renew", "device-rm", "reserve-address", "return-address", "release"} {
		if res := f.Run(tb.blocks[name].Text, "y"); res.Code != 0 {
			t.Fatalf("%s: exit %d\n%s", name, res.Code, res.Stdout)
		}
		for _, c := range f.State().Log {
			called[c.Verb] = true
		}
	}
	got := sortedKeys(called)
	if want := gcloudtest.Verbs(); !slices.Equal(got, want) {
		t.Errorf("the blocks call %v\nthe fake models %v", got, want)
	}
}

// A block pasted a second time while the first paste waits at its question
// changes nothing: the first line answers that question, and the shell runs
// the rest line by line, whose own question then takes the line after it for
// its answer. The shell stops there, whichever block it is, on the project a
// setup starts from and on the one a setup left.
func TestABlockPastedTwiceChangesNothing(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	home := gcloudtest.BillingAccount{ID: "01ABCD-2EF345-6789AB", Name: "One", Open: true}
	for _, name := range shellBlockNames {
		for _, on := range []string{"unmade", "made", "set-up"} {
			if on == "unmade" && !strings.HasPrefix(name, "setup-new") {
				continue
			}
			t.Run(name+"/"+on, func(t *testing.T) {
				t.Parallel()
				world := gcloudtest.NewUnmadeWorld(tb.inst.Project, testNumber, home)
				if on != "unmade" {
					world = baseWorld(t, tb.inst.Project)
					world.BillingAccounts = []gcloudtest.BillingAccount{home}
					if !world.LinkBilling(home.ID) {
						t.Fatal("the project's billing was not linked")
					}
				}
				f := gcloudtest.New(t, deletedModes[0].state(world))
				if on == "set-up" {
					if res := f.Run(tb.blocks["setup"].Text, "y"); res.Code != 0 {
						t.Fatalf("the setup: exit %d\n%s", res.Code, res.Stdout)
					}
				}
				before := f.State().World
				res := f.RunRest(tb.blocks[name].Text)
				if res.Code != 1 || res.Prompts != 1 {
					t.Errorf("exit %d after %d questions, want 1 after 1:\n%s%s", res.Code, res.Prompts, res.Stdout, res.Stderr)
				}
				if after := f.State().World; !reflect.DeepEqual(after, before) {
					t.Errorf("the second paste changed the project:\n%s", res.Stdout)
				}
			})
		}
	}
}
