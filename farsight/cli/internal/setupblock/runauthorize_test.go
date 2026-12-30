package setupblock

// The wait for the account (authorizedFunc), run: a Cloud Shell that nobody
// has authorized yet fails every gcloud call, and the block then says so,
// waits, and goes on by itself.

import (
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/setupblock/gcloudtest"
)

// wasAuthorized is the line a block prints once its wait is over.
const wasAuthorized = "Cloud Shell: authorized"

// waitingRuns are the setup, in a project that is there and in one it makes, a
// device added, a renewal and the two teardowns, each with a project it
// completes in.
func waitingRuns(t *testing.T, tb *testBlocks) map[string]gcloudtest.State {
	t.Helper()
	base := baseWorld(t, tb.inst.Project)
	installed := expectSetup(t, base, tb.inst, tb.dev)
	state := func(w gcloudtest.World) gcloudtest.State { return deletedModes[0].state(w) }
	return map[string]gcloudtest.State{
		"setup":      state(base),
		"setup-new":  state(gcloudtest.NewUnmadeWorld(tb.inst.Project, testNumber, homeAccount)),
		"add-device": state(installed),
		"renew":      state(installed),
		"abandon":    state(installed),
		"release":    state(installed),
	}
}

// Every block has the wait before its first other call, and says why it waits
// before it does.
func TestEveryBlockWaitsForAuthorize(t *testing.T) {
	tb := newTestBlocks(t)
	for _, name := range shellBlockNames {
		head, _, waits := strings.Cut(tb.blocks[name].Text, "\n}\nif ! authorized; then\n  echo '"+notAuthorized+"'\n  exit 1\nfi\n")
		if !waits || strings.Count(head, "gcloud ") != 2 {
			t.Errorf("%s does not wait before its first other call", name)
		} else if says, sleeps := strings.Index(head, askAuthorize), strings.Index(head, "    sleep 5\n"); says < 0 || sleeps < says {
			t.Errorf("%s waits before it says why", name)
		}
	}
}

// A block that Google answers says nothing of it. One that Google does not
// answer yet asks the human to press Authorize, once, tries again every 5
// seconds, and then does what it does at any other time. One that is never
// answered stops after 39 waits, having changed nothing, and its last line
// says why.
func TestBlocksWaitForAuthorize(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	for name, st := range waitingRuns(t, tb) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			run := func(refused int) (gcloudtest.Result, gcloudtest.State) {
				st := st
				st.World = st.World.Clone()
				st.Unauthorized = refused
				f := gcloudtest.New(t, st)
				res := f.Run(tb.blocks[name].Text, "y")
				return res, f.State()
			}
			plain, done := run(0)
			if plain.Code != 0 || strings.Contains(plain.Stdout, "uthorize") {
				t.Fatalf("answered at once: exit %d\n%s%s", plain.Code, plain.Stdout, plain.Stderr)
			}
			// Two calls make one try. An odd count is answered at a try's
			// second call, which reads the project, or, where there is none
			// yet, at the next try.
			for _, refused := range []int{2, 5, 36, 78} {
				res, after := run(refused)
				waits := refused / 2
				if name == "setup-new" {
					waits = (refused + 1) / 2
				}
				want := askAuthorize + "\n" + wasAuthorized + "\n" + plain.Stdout
				if res.Code != 0 || res.Stdout != want || res.Prompts != plain.Prompts {
					t.Errorf("%d calls refused: exit %d, %d questions\n%s", refused, res.Code, res.Prompts, res.Stdout)
				}
				if !slices.Equal(res.Sleeps, append(slices.Repeat([]string{"5"}, waits), plain.Sleeps...)) {
					t.Errorf("%d calls refused: the waits are %v", refused, res.Sleeps)
				}
				sameWorld(t, "after the wait", after.World, done.World)
			}
			res, after := run(1000)
			if res.Code != 1 || res.Stdout != askAuthorize+"\n"+notAuthorized+"\n" {
				t.Errorf("never answered: exit %d\n%s", res.Code, res.Stdout)
			}
			if !slices.Equal(res.Sleeps, slices.Repeat([]string{"5"}, 39)) || len(after.Log) != 80 {
				t.Errorf("never answered: %d waits, %d calls", len(res.Sleeps), len(after.Log))
			}
			sameWorld(t, "never answered", after.World, st.World)
		})
	}
}

// A list of projects that is refused for another cause keeps no block
// waiting: not where the project reads, and not where Google wants its terms
// accepted, which no wait cures.
func TestOnlyAMissingAccountWaits(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	for name, message := range map[string]string{
		"refused": "PERMISSION_DENIED: Denied.",
		"terms":   "PERMISSION_DENIED: Callers must accept the Terms of Service.",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			st := waitingRuns(t, tb)["setup"]
			st.Refusals = []gcloudtest.Refusal{{Verb: "projects list", Message: message}}
			f := gcloudtest.New(t, st)
			res := f.Run(tb.blocks["setup"].Text, "y")
			if res.Code != 0 || len(res.Sleeps) != 0 || strings.Contains(res.Stdout, "uthorize") {
				t.Errorf("exit %d, waits %v\n%s", res.Code, res.Sleeps, res.Stdout)
			}
			verbs := verbsOf(f.State())
			if again := len(verbs) > 1 && verbs[1] == "projects describe"; again != (name == "refused") {
				t.Errorf("the calls begin %v", verbs[:min(3, len(verbs))])
			}
		})
	}
	// Where the project does not read either, only the terms are an answer.
	st := waitingRuns(t, tb)["setup-new"]
	st.Refusals = []gcloudtest.Refusal{{Verb: "projects list", Message: "PERMISSION_DENIED: Callers must accept the Terms of Service."}}
	f := gcloudtest.New(t, st)
	if res := f.Run(tb.blocks["setup-new"].Text, "y"); res.Code != 0 || strings.Contains(res.Stdout, "uthorize") {
		t.Errorf("the terms, with no project: exit %d\n%s", res.Code, res.Stdout)
	}
}

// What is typed while a block waits is no answer to what it asks after the
// wait: the question of a block that makes its project, and the counts' in one
// that was already told y. A paste is left where it is, and a question takes
// its first line for a no.
func TestWhatIsTypedWhileItWaits(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	const refused = 6
	counted := waitingRuns(t, tb)["setup"]
	counted.World.Grant("", "roles/resourcemanager.projectIamAdmin",
		"serviceAccount:"+tb.inst.Project+".svc.id.goog[apps/worker]", nil)
	for _, c := range []struct {
		name, block, typed string
		st                 gcloudtest.State
		answers            []string
		prompts            int
		makes              bool
	}{
		{"a y, then no", "setup-new", "y\n", waitingRuns(t, tb)["setup-new"], []string{"n"}, 1, false},
		{"a y, then y", "setup-new", "y\n\ny\n", waitingRuns(t, tb)["setup-new"], []string{"y"}, 1, true},
		{"Return, then y", "setup-new", "\n", waitingRuns(t, tb)["setup-new"], []string{"y"}, 1, true},
		{"a second paste", "setup-new", tb.blocks["setup-new"].Text, waitingRuns(t, tb)["setup-new"], []string{"y"}, 1, false},
		{"a y before the counts, then no", "setup", "y\n", counted, []string{"y", "n"}, 2, false},
		{"a y before the counts, then y", "setup", "y\n", counted, []string{"y", "y"}, 2, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			st := c.st
			st.World = st.World.Clone()
			st.Unauthorized = refused
			f := gcloudtest.New(t, st)
			f.TypeAhead(len(c.answers)-1, c.typed)
			res := f.Run(tb.blocks[c.block].Text, c.answers...)
			made := f.State().World.PoolState(tb.inst.Pool) == gcloudtest.Active
			if res.Prompts != c.prompts || made != c.makes || (res.Code == 0) != c.makes {
				t.Errorf("exit %d after %d questions, the setup made: %v\n%s%s", res.Code, res.Prompts, made, res.Stdout, res.Stderr)
			}
			if !c.makes && st.World.Unmade && !f.State().World.Unmade {
				t.Error("the project was made")
			}
		})
	}
}

// The program that drops it, in a real Python on a terminal of the test's own.
func TestTheProgramThatDropsWhatWasTyped(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("no python3 here")
	}
	// It types its argument into a new terminal, runs the program there, and
	// prints what is still there to read, up to one line.
	const drive = `import os, pty, select, subprocess, sys
master, slave = pty.openpty()
os.write(master, sys.argv[2].encode())
select.select([slave], [], [], 5 if sys.argv[2].endswith("\n") else 0.2)
code = subprocess.run([sys.executable, "-I", "-c", sys.argv[1]], stdin=slave).returncode
left = os.read(slave, 4096) if select.select([slave], [], [], 0)[0] else b""
sys.stdout.write(left.decode())
sys.exit(code)
`
	first := "sh -s <<'" + tagStep + "'\n"
	for typed, left := range map[string]string{
		"": "", "\n": "", "y\n": "", "y\n\ny\n\n": "", "y": "",
		first:                           first,
		first + "set -eu\nPROJECT=''\n": first,
	} {
		out, err := exec.Command(python, "-I", "-c", drive, dropTyped, typed).Output()
		if err != nil || string(out) != left {
			t.Errorf("%q typed: %q is left (%v), want %q", typed, out, err, left)
		}
	}
	// Every block's first line is long enough to be left.
	tb := newTestBlocks(t)
	for _, name := range shellBlockNames {
		if line, _, _ := strings.Cut(tb.blocks[name].Text, "\n"); len(line) < 20 {
			t.Errorf("%s begins with %q, which would be dropped", name, line)
		}
	}
}
