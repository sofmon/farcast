package setupblock

// R16, run: Abandon's, Release's and DeviceRm's blocks, and
// AbandonDeviceAdd's, against every prefix of the setup they undo, then
// against every prefix of themselves, under both ways Google may describe a
// soft-deleted object. Each completes, and leaves the project as one whole
// run does: DELETED pools and providers left as Google leaves them, and
// nothing else of the project's touched.

import (
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/setupblock/gcloudtest"
)

// teardownCase is one teardown, the setup it undoes, and what it leaves.
type teardownCase struct {
	name string
	// pre is what the project holds before the setup runs.
	pre func(t *testing.T, tb *testBlocks) gcloudtest.World
	// setup is the block whose every prefix the teardown runs after.
	setup string
	// teardown is the teardown's block, by its name in testBlocks, or
	// rendered by render when that is set.
	teardown string
	render   func(t *testing.T, tb *testBlocks) string
	// expect is what the teardown leaves of a world.
	expect func(t *testing.T, tb *testBlocks, w gcloudtest.World) gcloudtest.World
}

// noPool is tb's instance on a route with no pool.
func noPool(tb *testBlocks) Instance {
	inst := tb.inst
	inst.Pool = ""
	return inst
}

// teardownCases are R16's.
func teardownCases() []teardownCase {
	base := func(t *testing.T, tb *testBlocks) gcloudtest.World { return baseWorld(t, tb.inst.Project) }
	// installed is the base world after the whole setup of tb.dev.
	installed := func(t *testing.T, tb *testBlocks) gcloudtest.World {
		return expectSetup(t, baseWorld(t, tb.inst.Project), tb.inst, tb.dev)
	}
	return []teardownCase{
		{name: "abandon", pre: base, setup: "setup", teardown: "abandon",
			expect: func(t *testing.T, tb *testBlocks, w gcloudtest.World) gcloudtest.World {
				return expectAbandon(t, w, tb.inst, tb.dev)
			}},
		{name: "abandon-no-pool", pre: base, setup: "google-made-key", teardown: "abandon-no-pool",
			expect: func(t *testing.T, tb *testBlocks, w gcloudtest.World) gcloudtest.World {
				return expectAbandon(t, w, noPool(tb), Device{})
			}},
		{name: "release", pre: base, setup: "setup", teardown: "release",
			expect: func(t *testing.T, tb *testBlocks, w gcloudtest.World) gcloudtest.World {
				return expectRelease(t, w, tb.inst)
			}},
		{name: "release-after-a-device-addition", pre: installed, setup: "add-device", teardown: "release",
			expect: func(t *testing.T, tb *testBlocks, w gcloudtest.World) gcloudtest.World {
				return expectRelease(t, w, tb.inst)
			}},
		// The record names the installing device's providers alone: Release
		// deletes the other device's as it lists them.
		{name: "release-naming-a-subset", pre: installed, setup: "add-device", teardown: "release",
			render: func(t *testing.T, tb *testBlocks) string {
				b, err := Release(tb.inst, providerIDs(tb.dev))
				if err != nil {
					t.Fatal(err)
				}
				return b.Text
			},
			expect: func(t *testing.T, tb *testBlocks, w gcloudtest.World) gcloudtest.World {
				return expectRelease(t, w, tb.inst)
			}},
		{name: "release-no-pool", pre: base, setup: "google-made-key", teardown: "release-no-pool",
			expect: func(t *testing.T, tb *testBlocks, w gcloudtest.World) gcloudtest.World {
				return expectRelease(t, w, noPool(tb))
			}},
		{name: "device-rm-of-the-installing-device", pre: base, setup: "setup", teardown: "device-rm",
			render: func(t *testing.T, tb *testBlocks) string {
				b, err := DeviceRm(tb.inst, providersOf(tb.dev))
				if err != nil {
					t.Fatal(err)
				}
				return b.Text
			},
			expect: func(t *testing.T, tb *testBlocks, w gcloudtest.World) gcloudtest.World {
				return expectDeviceRm(t, w, tb.inst, providersOf(tb.dev))
			}},
		{name: "device-rm", pre: installed, setup: "add-device", teardown: "device-rm",
			expect: func(t *testing.T, tb *testBlocks, w gcloudtest.World) gcloudtest.World {
				return expectDeviceRm(t, w, tb.inst, providersOf(tb.other))
			}},
		{name: "abandon-device-add", pre: installed, setup: "add-device", teardown: "abandon-device-add",
			expect: func(t *testing.T, tb *testBlocks, w gcloudtest.World) gcloudtest.World {
				return expectDeviceRm(t, w, tb.inst, providersOf(tb.other))
			}},
	}
}

// R16: for each teardown and each way of describing a soft-deleted object,
// the setup is run once, keeping the project after each of its changes.
// From each distinct one (the APIs aside, which no teardown touches), the
// teardown runs whole, keeping the project after each of its own changes; it
// must complete and leave what expect says. Then from each distinct project
// any of those runs passed through, it runs again, and must complete and
// leave what the whole runs through it left. A project two runs pass through
// is run from once, and both runs must have ended alike.
func TestTeardownsCompleteAfterEveryPrefix(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	for _, c := range teardownCases() {
		for _, m := range deletedModes {
			t.Run(c.name+"/"+m.name, func(t *testing.T) {
				t.Parallel()
				res, setups := chain(t, m, c.pre(t, tb), tb.blocks[c.setup].Text, "y")
				if res.Code != 0 {
					t.Fatalf("the setup %s did not complete:\n%s", c.setup, res.Stdout)
				}
				setups = distinct(setups, true)
				if len(setups) < 3 {
					t.Fatalf("the setup %s changed the project %d times; the chain is not recording", c.setup, len(setups)-1)
				}
				text := tb.blocks[c.teardown].Text
				if c.render != nil {
					text = c.render(t, tb)
				}
				var mu sync.Mutex
				ends := map[string]string{}              // a project a whole run passed through: the key of where it ended
				through := map[string]gcloudtest.World{} // that project
				t.Run("whole", func(t *testing.T) {
					for i, sw := range setups {
						t.Run("after-setup-change-"+strconv.Itoa(i), func(t *testing.T) {
							t.Parallel()
							res, steps := chain(t, m, sw, text, "y")
							complete(t, c.teardown, res, "Teardown")
							final := steps[len(steps)-1]
							sameWorld(t, c.teardown+" whole", final, c.expect(t, tb, sw))
							end := final.Key()
							mu.Lock()
							defer mu.Unlock()
							for _, tw := range steps[1:] {
								k := tw.Key()
								if prev, ok := ends[k]; ok && prev != end {
									t.Errorf("two whole runs of %s pass through one project and end apart", c.teardown)
								}
								ends[k], through[k] = end, tw
							}
						})
					}
				})
				keys := sortedKeys(through)
				t.Logf("%d setup prefixes, %d distinct projects the whole runs passed through", len(setups), len(keys))
				t.Run("again", func(t *testing.T) {
					for i, k := range keys {
						t.Run("from-"+strconv.Itoa(i), func(t *testing.T) {
							t.Parallel()
							f := gcloudtest.New(t, m.state(through[k]))
							complete(t, c.teardown+" again", f.Run(text, "y"), "Teardown")
							if f.State().World.Key() != ends[k] {
								t.Errorf("%s again ends other than the whole run through the same project", c.teardown)
							}
						})
					}
				})
			})
		}
	}
}

// The teardowns leave what Google leaves: after a whole run, the instance's
// pool and its providers are DELETED, not gone, and the IDs stay taken, so
// the same setup pasted the next day stops at the pool; 30 days on, it
// completes.
func TestTeardownLeavesDeletedObjects(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	for _, m := range deletedModes {
		t.Run(m.name, func(t *testing.T) {
			t.Parallel()
			w := expectSetup(t, baseWorld(t, tb.inst.Project), tb.inst, tb.dev)
			f := gcloudtest.New(t, m.state(w))
			complete(t, "release", f.Run(tb.blocks["release"].Text, "y"), "Teardown")
			after := f.State().World
			if after.PoolState(tb.inst.Pool) != gcloudtest.Deleted {
				t.Errorf("the pool is %q, want DELETED", after.PoolState(tb.inst.Pool))
			}
			for _, a := range tb.dev.Roles {
				if s := after.ProviderState(tb.inst.Pool, a.Provider); s != gcloudtest.Deleted {
					t.Errorf("the %s's provider is %q, want DELETED", a.Role, s)
				}
			}
			if after.PoolState(bystanderPool) != gcloudtest.Active || after.ProviderState(bystanderPool, bystanderProvide) != gcloudtest.Active {
				t.Error("the release touched another pool of the project")
			}
			after.Advance(1)
			st := f.State()
			st.World = after
			f.SetState(st)
			if res := f.Run(tb.blocks["setup"].Text, "y"); res.Code != 1 || len(setupLines(res.Stdout)) != 0 {
				t.Errorf("a setup the next day: exit %d\n%s", res.Code, res.Stdout)
			}
			after = f.State().World
			after.Advance(29)
			st = f.State()
			st.World = after
			f.SetState(st)
			if res := f.Run(tb.blocks["setup"].Text, "y"); res.Code != 0 || lastLine(res.Stdout) != setupLineOf(tb.inst, tb.dev) {
				t.Errorf("a setup 30 days on: exit %d\n%s", res.Code, res.Stdout)
			}
		})
	}
}

// Abandon deletes the pool only when it holds no other provider that is not
// DELETED: with another device's providers in it, the pool and those
// providers stay, and the block says so.
func TestAbandonKeepsAPoolThatHoldsAnotherProvider(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	for _, m := range deletedModes {
		w := expectSetup(t, baseWorld(t, tb.inst.Project), tb.inst, tb.dev)
		f := gcloudtest.New(t, m.state(w))
		complete(t, "add-device", f.Run(tb.blocks["add-device"].Text, "y"), "Device addition")
		added := f.State().World
		res := f.Run(tb.blocks["abandon"].Text, "y")
		complete(t, "abandon", res, "Teardown")
		if !containsLine(res.Stdout, "pool: kept; it still holds a provider") {
			t.Errorf("%s: abandon does not say it kept the pool:\n%s", m.name, res.Stdout)
		}
		after := f.State().World
		sameWorld(t, m.name+": abandon beside another device", after, expectAbandon(t, added, tb.inst, tb.dev))
		if after.PoolState(tb.inst.Pool) != gcloudtest.Active {
			t.Errorf("%s: the pool is %q", m.name, after.PoolState(tb.inst.Pool))
		}
		for _, a := range tb.other.Roles {
			if after.ProviderState(tb.inst.Pool, a.Provider) != gcloudtest.Active {
				t.Errorf("%s: abandon deleted another device's provider", m.name)
			}
		}
	}
}

// Release removes, from each of the three accounts, a principal set of the
// instance's pool as it does a principal of it, and nothing of another
// pool's: the removal is in the fake's log, before the account's delete.
func TestReleaseRemovesThePoolsPrincipalSets(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	w := expectSetup(t, baseWorld(t, tb.inst.Project), tb.inst, tb.dev)
	pools := "iam.googleapis.com/projects/" + testNumber + "/locations/global/workloadIdentityPools/"
	set := "principalSet://" + pools + tb.inst.Pool + "/*"
	other := "principalSet://" + pools + bystanderPool + "/*"
	for _, e := range accountEmails(tb.inst) {
		w.Grant(e, "roles/iam.serviceAccountTokenCreator", set, nil)
		w.Grant(e, "roles/iam.serviceAccountTokenCreator", other, nil)
	}
	f := gcloudtest.New(t, deletedModes[0].state(w))
	complete(t, "release", f.Run(tb.blocks["release"].Text, "y"), "Teardown")
	removed := map[string]string{} // account: the member set removed from it
	deleted := map[string]bool{}
	for _, c := range f.State().Log {
		if len(c.Args) < 4 || c.Code != 0 {
			continue
		}
		account := c.Args[3]
		switch c.Verb {
		case "iam service-accounts remove-iam-policy-binding":
			if m, _ := flag(c.Args, "--member"); strings.HasPrefix(m, "principalSet://") {
				if deleted[account] {
					t.Errorf("a principal set is removed from an account after its delete")
				}
				removed[account] += m + " "
			}
		case "iam service-accounts delete":
			deleted[account] = true
		}
	}
	for _, e := range accountEmails(tb.inst) {
		if removed[e] != set+" " {
			t.Errorf("release removed the principal sets %q from an instance account, want the instance pool's alone", removed[e])
		}
	}
}

// containsLine reports whether out holds line as a whole line.
func containsLine(out, line string) bool {
	return slices.Contains(strings.Split(out, "\n"), line)
}
