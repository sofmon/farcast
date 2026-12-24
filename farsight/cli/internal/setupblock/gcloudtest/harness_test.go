package gcloudtest

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
)

// TestMain answers as the fake gcloud when the wrapper started this binary
// as gcloud.
func TestMain(m *testing.M) {
	IfInvoked()
	os.Exit(m.Run())
}

// recorder is a testing.TB that records Errorf instead of failing, so a
// test can check what Run reports.
type recorder struct {
	testing.TB
	mu   sync.Mutex
	errs []string
}

func (r *recorder) Helper() {}

func (r *recorder) Errorf(format string, args ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.errs = append(r.errs, fmt.Sprintf(format, args...))
}

// newRecorded is a fake whose Run reports to a recorder.
func newRecorded(t *testing.T) (*Fake, *recorder) {
	f := New(t, State{World: NewWorld(testProject, testNumber)})
	r := &recorder{TB: t}
	f.t = r
	return f, r
}

// A block's question goes to standard error and its answer comes from the
// answers Run is given, a line each; the copy names no /dev/tty; gcloud,
// read from /dev/null, answers from the state; sleep records its argument
// and returns at once.
func TestRunAnswersTheBlocksQuestions(t *testing.T) {
	f, r := newRecorded(t)
	block := "sh -s <<'END'\nset -eu\n" +
		"printf 'First? [y/N] ' >/dev/tty\nread -r A </dev/tty\n" +
		"printf 'Second? [y/N] ' >/dev/tty\nread -r B </dev/tty\n" +
		"N=\"$(gcloud projects describe probe-project-1 --format='value(projectNumber)' --quiet </dev/null)\"\n" +
		"sleep 5\nsleep 10\n" +
		"echo \"$A $B $N\"\nEND\n"
	res := f.Run(block, "y", "n")
	if res.Code != 0 || res.Stdout != "y n "+testNumber+"\n" || res.Prompts != 2 || strings.Join(res.Sleeps, ",") != "5,10" {
		t.Errorf("exit %d, %d questions, sleeps %v:\n%s%s", res.Code, res.Prompts, res.Sleeps, res.Stdout, res.Stderr)
	}
	if strings.Contains(res.Copy, "/dev/tty") || !strings.Contains(res.Copy, "printf 'First? [y/N] ' >&2\nread -r A <&3\n") {
		t.Errorf("the copy:\n%s", res.Copy)
	}
	if len(r.errs) != 0 || len(f.State().Log) != 1 {
		t.Errorf("reported %v, logged %d calls", r.errs, len(f.State().Log))
	}
}

// Run reports, as a test failure, each of the faults it watches: a gcloud
// line the fake does not model, one whose standard input is not /dev/null
// (it would read the block), a line of gcloud's own printed by the block,
// and a temporary file the block left.
func TestRunReportsWhatABlockGetsWrong(t *testing.T) {
	for _, c := range []struct {
		name, body, want string
	}{
		{"not modelled", "gcloud iam service-accounts keys create k.json --quiet </dev/null >/dev/null 2>&1 || :\n", "does not model"},
		{"stdin", "gcloud projects describe probe-project-1 --format='value(projectNumber)' --quiet >/dev/null 2>&1 || :\n", "standard input is not /dev/null"},
		{"gcloud's words", "gcloud iam service-accounts describe x@probe-project-1.iam.gserviceaccount.com --project=probe-project-1 --quiet </dev/null || :\n", "gcloud's own"},
		{"a temporary file", "T=\"$(mktemp)\"\n", "left 1 files"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, r := newRecorded(t)
			f.Run("sh -s <<'END'\nset -eu\n" + c.body + "END\n")
			if len(r.errs) != 1 || !strings.Contains(r.errs[0], c.want) {
				t.Errorf("reported %q, want one report of %q", r.errs, c.want)
			}
			if len(f.State().Unmodelled) != 0 {
				t.Error("Run did not clear what it reported")
			}
		})
	}
}

// The state survives the invocations: what one gcloud line creates, the
// next reads, and the state file holds it after the block.
func TestTheStateCarriesBetweenInvocations(t *testing.T) {
	f, r := newRecorded(t)
	res := f.Run("sh -s <<'END'\nset -eu\n" +
		"gcloud iam service-accounts create first001 --project=probe-project-1 --quiet </dev/null 2>/dev/null\n" +
		"gcloud iam service-accounts list --project=probe-project-1 --format='value(email)' --quiet </dev/null\n" +
		"END\n")
	if res.Code != 0 || res.Stdout != "first001@probe-project-1.iam.gserviceaccount.com\n" || len(r.errs) != 0 {
		t.Errorf("exit %d %q %v", res.Code, res.Stdout, r.errs)
	}
	if _, ok := f.State().World.Accounts["first001@probe-project-1.iam.gserviceaccount.com"]; !ok {
		t.Error("the state file does not hold the account")
	}
}

// A block may ask for the number of a list's line too, and Run counts that
// question with the y/N ones: the fake's billing accounts, printed on
// standard output with every byte of a name as it is, are no question.
func TestRunCountsAQuestionForANumber(t *testing.T) {
	const odd = "A [1-3/N] \x1b\u009b% \\"
	f := New(t, State{World: NewUnmadeWorld(testProject, testNumber, BillingAccount{ID: firstBilling, Name: odd, Open: true})})
	res := f.Run("sh -s <<'END'\nset -eu\n"+
		"gcloud billing accounts list --filter=open=true --format='value(name.basename(),displayName)' --quiet </dev/null\n"+
		"printf 'Which? [1-%s/N] ' 12 >/dev/tty\nread -r A </dev/tty\n"+
		"printf 'Sure? [y/N] ' >/dev/tty\nread -r B </dev/tty\n"+
		"echo \"$A $B\"\nEND\n", "7", "y")
	if res.Code != 0 || res.Prompts != 2 || res.Stdout != firstBilling+"\t"+odd+"\n7 y\n" {
		t.Errorf("exit %d, %d questions:\n%q\n%q", res.Code, res.Prompts, res.Stdout, res.Stderr)
	}
}

// New's check of the wrapper needs a project that answers, and the state it
// then holds is the test's own: a project that is not made, taken or shut
// down, with its refusals unused and nothing in its log.
func TestNewHoldsAProjectThatIsNotMade(t *testing.T) {
	taken := NewUnmadeWorld(testProject, testNumber)
	taken.Taken = true
	down := NewWorld(testProject, testNumber)
	down.ShutDownProject()
	for name, w := range map[string]World{"unmade": NewUnmadeWorld(testProject, testNumber), "taken": taken, "shut down": down} {
		f := New(t, State{World: w, ProjectReads: 1, BillingReads: 1, Refusals: []Refusal{{Verb: "projects describe", Times: 1, Message: Denied}}})
		if st := f.State(); st.World.Key() != w.Key() || len(st.Log) != 0 || st.Refusals[0].Used != 0 || st.ProjectReads != 1 || st.BillingReads != 1 {
			t.Errorf("%s: New holds %+v", name, st)
		}
	}
}

// The wrapper started other than by Run's PATH, with no wrapper arguments, is
// refused rather than answered.
func TestServeRefusesAnInvocationNotFromItsWrapper(t *testing.T) {
	if code := serve("/nonexistent", []string{"projects", "describe"}); code != 3 {
		t.Errorf("exit %d", code)
	}
}
