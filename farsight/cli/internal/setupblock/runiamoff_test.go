package setupblock

// The blocks where the project's IAM API is not enabled, run under sh
// against the fake gcloud, which then refuses every iam invocation of the
// project's as Google does [inf]: each teardown, and each block that adds to
// or renews the pool's providers, stops after the API list, says why, and
// changes nothing, so a paste that could never complete is never asked for
// again; once the API is enabled, the same block completes.

import (
	"slices"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/setupblock/gcloudtest"
)

// decoyAPI is an enabled API whose name holds the IAM API's, which the API
// list's test must not take for it.
const decoyAPI = "notiam.googleapis.com"

// withoutIAM is w with the IAM API not enabled, and decoyAPI enabled.
func withoutIAM(w gcloudtest.World) gcloudtest.World {
	out := w.Clone()
	out.APIs = append(slices.DeleteFunc(slices.Clone(out.APIs), func(a string) bool { return a == "iam.googleapis.com" }), decoyAPI)
	return out
}

// withDecoy is w with decoyAPI enabled too.
func withDecoy(w gcloudtest.World) gcloudtest.World {
	out := w.Clone()
	out.APIs = append(slices.Clone(out.APIs), decoyAPI)
	return out
}

// enableIAM enables the IAM API in f's world.
func enableIAM(f *gcloudtest.Fake) {
	st := f.State()
	st.World.APIs = append(st.World.APIs, "iam.googleapis.com")
	f.SetState(st)
}

// verbsOf is the verbs st's log holds, in order.
func verbsOf(st gcloudtest.State) []string {
	var verbs []string
	for _, call := range st.Log {
		verbs = append(verbs, call.Verb)
	}
	return verbs
}

// Every teardown, in a project whose IAM API is not enabled, exits 1 with
// its stop line last, having called nothing but the wait's read, the number's
// and the API list, and changed nothing: where the setup never ran, and where it ran and
// the API was disabled since, an API whose name holds the IAM API's enabled.
// Once the API is enabled, the same block completes: where the setup never
// ran, with nothing to remove; where it ran, leaving what a run that met no
// refusal leaves.
func TestTeardownsWhereIAMIsOff(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	fresh := gcloudtest.NewWorld(tb.inst.Project, testNumber)
	enabled := fresh.Clone()
	enabled.APIs = []string{"iam.googleapis.com"}
	for name, run := range teardownRuns(t, tb) {
		for _, m := range deletedModes {
			for _, c := range []struct {
				name     string
				off, end gcloudtest.World
			}{
				{"never-set-up", fresh, enabled},
				{"disabled-since", withoutIAM(run.pre), withDecoy(run.end)},
			} {
				t.Run(name+"/"+m.name+"/"+c.name, func(t *testing.T) {
					t.Parallel()
					f := gcloudtest.New(t, m.state(c.off))
					res := f.Run(run.text, "y")
					if res.Code != 1 || lastLine(res.Stdout) != run.iamStop || containsLine(res.Stdout, teardownIncomplete) {
						t.Fatalf("exit %d, want the IAM API's stop line last:\n%s", res.Code, res.Stdout)
					}
					if verbs := verbsOf(f.State()); !slices.Equal(verbs, []string{"projects list", "projects describe", "services list"}) {
						t.Errorf("with the IAM API off, the block called %q, want the wait's read, the number and the API list alone", verbs)
					}
					sameWorld(t, "with the IAM API off", f.State().World, c.off)
					enableIAM(f)
					complete(t, name+" once the IAM API is enabled", f.Run(run.text, "y"), "Teardown")
					sameWorld(t, name+" once the IAM API is enabled", f.State().World, c.end)
				})
			}
		}
	}
}

// A setup refused at its first API, the IAM API, stops before creating
// anything, and Abandon, pasted then, stops on the IAM API's line rather
// than on a not-complete line no paste would clear. The same setup pasted
// once the refusal is gone, in a project with no API enabled, enables the
// IAM API before its first iam call and completes; Abandon then completes.
func TestAbandonAfterASetupStoppedAtTheIAMAPI(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	fresh := gcloudtest.NewWorld(tb.inst.Project, testNumber)
	st := deletedModes[0].state(fresh)
	st.Refusals = []gcloudtest.Refusal{{Verb: "services enable", Arg: "iam.googleapis.com", Message: "PERMISSION_DENIED: Permission denied by a deny policy."}}
	f := gcloudtest.New(t, st)
	res := f.Run(tb.blocks["setup"].Text, "y")
	if res.Code != 1 || lastLine(res.Stdout) != "Stopped before creating anything." {
		t.Fatalf("the setup refused at the IAM API: exit %d:\n%s", res.Code, res.Stdout)
	}
	sameWorld(t, "the setup refused at the IAM API", f.State().World, fresh)
	for _, name := range []string{"abandon", "abandon-no-pool"} {
		res := f.Run(tb.blocks[name].Text, "y")
		if res.Code != 1 || lastLine(res.Stdout) != iamOff {
			t.Errorf("%s after it: exit %d, want the IAM API's stop line last:\n%s", name, res.Code, res.Stdout)
		}
	}
	sameWorld(t, "abandon after the setup refused at the IAM API", f.State().World, fresh)
	st = f.State()
	st.Refusals = nil
	f.SetState(st)
	res = f.Run(tb.blocks["setup"].Text, "y")
	if res.Code != 0 || lastLine(res.Stdout) != setupLineOf(tb.inst, tb.dev) {
		t.Fatalf("the setup in a project with no API enabled: exit %d:\n%s", res.Code, res.Stdout)
	}
	installed := f.State().World
	sameWorld(t, "the setup in a project with no API enabled", installed, expectSetup(t, fresh, tb.inst, tb.dev))
	complete(t, "abandon of it", f.Run(tb.blocks["abandon"].Text, "y"), "Teardown")
	sameWorld(t, "abandon of it", f.State().World, expectAbandon(t, installed, tb.inst, tb.dev))
}

// An API list that cannot be read stops nothing: every teardown goes on,
// its reads answering for themselves, and completes, leaving what a run
// that met no refusal leaves.
func TestTeardownsGoOnWithoutTheAPIList(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	for name, run := range teardownRuns(t, tb) {
		for _, msg := range refusalMessages {
			t.Run(name+"/"+msg.name, func(t *testing.T) {
				t.Parallel()
				st := msg.mode.state(run.pre)
				st.Refusals = []gcloudtest.Refusal{{Verb: "services list", Message: msg.msg}}
				f := gcloudtest.New(t, st)
				complete(t, name+" without the API list", f.Run(run.text, "y"), "Teardown")
				if f.State().Refusals[0].Used != 1 {
					t.Errorf("the API list was read %d times, want once", f.State().Refusals[0].Used)
				}
				sameWorld(t, name+" without the API list", f.State().World, run.end)
			})
		}
	}
}

// With the IAM API off and the API list unread, a teardown cannot tell why
// its reads fail: it goes on, says absent of nothing the project holds, and
// ends not complete on every paste; once the API is enabled, it completes,
// leaving what a run that met no refusal leaves.
func TestTeardownsWhereIAMIsOffAndTheListUnread(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	for name, run := range teardownRuns(t, tb) {
		for _, m := range deletedModes {
			t.Run(name+"/"+m.name, func(t *testing.T) {
				t.Parallel()
				st := m.state(withoutIAM(run.pre))
				st.Refusals = []gcloudtest.Refusal{{Verb: "services list", Message: "UNAVAILABLE: The service is currently unavailable."}}
				f := gcloudtest.New(t, st)
				for range 2 {
					res := f.Run(run.text, "y")
					if res.Code != 1 || lastLine(res.Stdout) != teardownIncomplete || containsLine(res.Stdout, run.iamStop) {
						t.Fatalf("exit %d, want the not-complete line last:\n%s", res.Code, res.Stdout)
					}
					checkAbsentClaims(t, run, res.Stdout, f.State().World)
				}
				enableIAM(f)
				complete(t, name+" once the IAM API is enabled", f.Run(run.text, "y"), "Teardown")
				sameWorld(t, name+" once the IAM API is enabled", f.State().World, withDecoy(run.end))
			})
		}
	}
}

// changeRun is a block that adds to or renews the pool's providers, and what
// it runs on.
type changeRun struct {
	text, what string
	pre, end   gcloudtest.World
	// verbs are the calls it makes before it stops where the IAM API is off.
	verbs []string
}

// changeRuns are AddDevice, a reader-only device's, and Renew after the
// setup, and AddWriterRole after a reader-only device's setup.
func changeRuns(t *testing.T, tb *testBlocks) map[string]changeRun {
	t.Helper()
	installed := expectSetup(t, baseWorld(t, tb.inst.Project), tb.inst, tb.dev)
	readerOnly := expectSetup(t, baseWorld(t, tb.inst.Project), tb.inst, tb.reader)
	renewed := installed.Clone()
	for _, a := range tb.renewed.Roles {
		p := renewed.Pools[tb.inst.Pool]
		pr := p.Providers[a.Provider]
		pr.Anchors = [][]byte{a.AnchorDER}
		p.Providers[a.Provider] = pr
	}
	add := []string{"projects list", "projects describe", "services list"}
	return map[string]changeRun{
		"add-device":        {tb.blocks["add-device"].Text, "Device addition", installed, expectAddRoles(t, installed, tb.inst, tb.other.Roles), add},
		"add-device-reader": {tb.blocks["add-device-reader"].Text, "Device addition", installed, expectAddRoles(t, installed, tb.inst, tb.reader.Roles), add},
		"add-writer":        {tb.blocks["add-writer"].Text, "Device addition", readerOnly, expectAddRoles(t, readerOnly, tb.inst, tb.other.Roles[1:]), add},
		"renew":             {tb.blocks["renew"].Text, "Renewal", installed, renewed, []string{"projects list", "services list"}},
	}
}

// A block that adds to or renews the pool's providers, in a project whose
// IAM API was disabled since the setup, an API whose name holds the IAM
// API's enabled, exits 1 with iamOffChange last, having called nothing but
// the wait's read, the number's, where it reads it, and the API list, and changed
// nothing; once the API is enabled, it completes.
func TestChangesWhereIAMIsOff(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	for name, run := range changeRuns(t, tb) {
		for _, m := range deletedModes {
			t.Run(name+"/"+m.name, func(t *testing.T) {
				t.Parallel()
				off := withoutIAM(run.pre)
				f := gcloudtest.New(t, m.state(off))
				res := f.Run(run.text, "y")
				if res.Code != 1 || lastLine(res.Stdout) != iamOffChange {
					t.Fatalf("exit %d, want the IAM API's stop line last:\n%s", res.Code, res.Stdout)
				}
				if verbs := verbsOf(f.State()); !slices.Equal(verbs, run.verbs) {
					t.Errorf("with the IAM API off, the block called %q, want %q", verbs, run.verbs)
				}
				sameWorld(t, "with the IAM API off", f.State().World, off)
				enableIAM(f)
				complete(t, name+" once the IAM API is enabled", f.Run(run.text, "y"), run.what)
				sameWorld(t, name+" once the IAM API is enabled", f.State().World, withDecoy(run.end))
			})
		}
	}
}

// An API list that cannot be read stops no block that adds to or renews the
// pool's providers: each goes on and completes, having read the list once.
func TestChangesGoOnWithoutTheAPIList(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	for name, run := range changeRuns(t, tb) {
		for _, msg := range refusalMessages {
			t.Run(name+"/"+msg.name, func(t *testing.T) {
				t.Parallel()
				st := msg.mode.state(run.pre)
				st.Refusals = []gcloudtest.Refusal{{Verb: "services list", Message: msg.msg}}
				f := gcloudtest.New(t, st)
				complete(t, name+" without the API list", f.Run(run.text, "y"), run.what)
				if f.State().Refusals[0].Used != 1 {
					t.Errorf("the API list was read %d times, want once", f.State().Refusals[0].Used)
				}
				sameWorld(t, name+" without the API list", f.State().World, run.end)
			})
		}
	}
}

// A block that adds to the pool stops when the pool's read is refused, with
// what refused says of that read's message and the stop line, and never says
// the pool is absent, whatever the refusal's words; it changes nothing, and
// pasted once the refusal is gone, it completes.
func TestAddingStopsWhereThePoolIsNotRead(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	runs := changeRuns(t, tb)
	type refusal struct {
		name, msg, line string
		mode            deletedMode
	}
	var refusals []refusal
	for _, msg := range refusalMessages {
		refusals = append(refusals, refusal{msg.name, msg.msg, "pool: refused; the message names no policy", msg.mode})
	}
	refusals = append(refusals, refusal{"policy", "FAILED_PRECONDITION: Constraint constraints/iam.workloadIdentityPoolProviders violated for this project.",
		"pool: refused by policy: iam.workloadIdentityPoolProviders", deletedModes[1]})
	for _, name := range []string{"add-device", "add-device-reader", "add-writer"} {
		run := runs[name]
		for _, msg := range refusals {
			t.Run(name+"/"+msg.name, func(t *testing.T) {
				t.Parallel()
				st := msg.mode.state(run.pre)
				st.Refusals = []gcloudtest.Refusal{{Verb: "iam workload-identity-pools describe", Message: msg.msg}}
				f := gcloudtest.New(t, st)
				res := f.Run(run.text, "y")
				if res.Code != 1 || !containsLine(res.Stdout, msg.line) ||
					lastLine(res.Stdout) != "Stopped: nothing was created." || strings.Contains(res.Stdout, "absent") {
					t.Fatalf("exit %d, want the pool refused and the stop line, and no absent:\n%s", res.Code, res.Stdout)
				}
				sameWorld(t, "a pool not read", f.State().World, run.pre)
				st = f.State()
				st.Refusals = nil
				f.SetState(st)
				complete(t, name+" once the pool is read", f.Run(run.text, "y"), run.what)
				sameWorld(t, name+" once the pool is read", f.State().World, run.end)
			})
		}
	}
}

// With the IAM API off and the API list unread, a block that adds to or
// renews the pool's providers cannot tell why: AddDevice and AddWriterRole
// stop at the pool's read, which they say was refused, never absent; Renew
// ends not complete. Each changes nothing, on every paste; once the API is
// enabled, each completes.
func TestChangesWhereIAMIsOffAndTheListUnread(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	for name, run := range changeRuns(t, tb) {
		for _, m := range deletedModes {
			t.Run(name+"/"+m.name, func(t *testing.T) {
				t.Parallel()
				off := withoutIAM(run.pre)
				st := m.state(off)
				st.Refusals = []gcloudtest.Refusal{{Verb: "services list", Message: "UNAVAILABLE: The service is currently unavailable."}}
				f := gcloudtest.New(t, st)
				want := "Stopped: nothing was created."
				if name == "renew" {
					want = "Renewal not complete: a line above was refused or not read, and a refused line says whether a policy refused it. Unless a policy did, paste this block again."
				}
				for range 2 {
					res := f.Run(run.text, "y")
					if res.Code != 1 || lastLine(res.Stdout) != want || strings.Contains(res.Stdout, "absent") || containsLine(res.Stdout, iamOffChange) {
						t.Fatalf("exit %d, want %q last and no absent:\n%s", res.Code, want, res.Stdout)
					}
					if name != "renew" && !containsLine(res.Stdout, "pool: refused; the message names no policy") {
						t.Errorf("the pool's read is not said to be refused:\n%s", res.Stdout)
					}
					sameWorld(t, "with the IAM API off and the list unread", f.State().World, off)
				}
				enableIAM(f)
				complete(t, name+" once the IAM API is enabled", f.Run(run.text, "y"), run.what)
				sameWorld(t, name+" once the IAM API is enabled", f.State().World, withDecoy(run.end))
			})
		}
	}
}

// A device's addition, where the IAM API was disabled since the setup, stops
// having changed nothing, and its abandon, pasted then, stops on the line
// that says so rather than on the setup's; once the API is enabled, the
// abandon completes with nothing to remove, and the addition pasted again
// completes.
func TestAbandonDeviceAddAfterAnAdditionStoppedAtTheIAMAPI(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	installed := expectSetup(t, baseWorld(t, tb.inst.Project), tb.inst, tb.dev)
	off := withoutIAM(installed)
	for _, m := range deletedModes {
		t.Run(m.name, func(t *testing.T) {
			t.Parallel()
			f := gcloudtest.New(t, m.state(off))
			res := f.Run(tb.blocks["add-device"].Text, "y")
			if res.Code != 1 || lastLine(res.Stdout) != iamOffChange {
				t.Fatalf("the addition with the IAM API off: exit %d:\n%s", res.Code, res.Stdout)
			}
			res = f.Run(tb.blocks["abandon-device-add"].Text, "y")
			if res.Code != 1 || lastLine(res.Stdout) != iamOffDevice {
				t.Fatalf("its abandon: exit %d, want the device's IAM stop line last:\n%s", res.Code, res.Stdout)
			}
			sameWorld(t, "the addition and its abandon with the IAM API off", f.State().World, off)
			enableIAM(f)
			complete(t, "its abandon once the IAM API is enabled", f.Run(tb.blocks["abandon-device-add"].Text, "y"), "Teardown")
			sameWorld(t, "its abandon once the IAM API is enabled", f.State().World, withDecoy(installed))
			complete(t, "the addition pasted again", f.Run(tb.blocks["add-device"].Text, "y"), "Device addition")
			sameWorld(t, "the addition pasted again", f.State().World, withDecoy(expectAddRoles(t, installed, tb.inst, tb.other.Roles)))
		})
	}
}
