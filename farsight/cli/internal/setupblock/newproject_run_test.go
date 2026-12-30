package setupblock

// The block that makes its project (SetupNewProject), run under sh against
// the fake gcloud: end to end, after every prefix of itself, by the number of
// a billing account, with none to show, with names meant to deceive, where the
// project is shut down or its account closed, and undone by the teardowns.
// newproject_runrefusals_test.go holds its runs under refusals. runNew holds
// every run of either to what no run of the block may break.

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/sofmon/farcast/farsight/cli/internal/setupblock/gcloudtest"
)

// The billing accounts of these tests. No name holds an @, which runNew takes
// for an email's.
const (
	homeBilling = "0A0B0C-0D0E0F-1A1B1C"
	workBilling = "010101-F0FFF0-10XX01"
	shutBilling = "222222-333333-444444"
)

var (
	homeAccount = gcloudtest.BillingAccount{ID: homeBilling, Name: "Home", Open: true}
	workAccount = gcloudtest.BillingAccount{ID: workBilling, Name: "Work", Open: true}
	shutAccount = gcloudtest.BillingAccount{ID: shutBilling, Name: "Closed last year"}
)

// The first line of every run, and the last lines of one that stops in the
// new head.
const (
	reading       = "Reading the project and its billing. Type nothing until a question is asked.\n"
	stopNoProject = "Stopped: this account does not find the project. This paste linked nothing to billing and set nothing up."
	stopNoLink    = "Stopped: the project stays, and this paste put nothing of the setup in it. Paste this block again once that is put right, or to pick another billing account where several are listed."
	stopNoBilling = "Stopped: the project stays, and this paste put nothing of the setup in it. Paste this block again in a few minutes."
)

// The waits, in seconds, of a retry and of a retry_slow that never settle.
const (
	retryWaits     = "5 10 15 20"
	retrySlowWaits = "10 20 30 40 50 60"
)

// unsettled is more reads than any run makes.
const unsettled = 1000

// unmadeState is a fake's state where tb's project is not made yet and
// accounts are the billing accounts.
func unmadeState(tb *testBlocks, accounts ...gcloudtest.BillingAccount) gcloudtest.State {
	return deletedModes[0].state(gcloudtest.NewUnmadeWorld(tb.inst.Project, testNumber, accounts...))
}

// madeState is unmadeState once the project is made, linked to billing or,
// for "", to none, and holding nothing.
func madeState(t *testing.T, tb *testBlocks, billing string, accounts ...gcloudtest.BillingAccount) gcloudtest.State {
	t.Helper()
	st := unmadeState(tb, accounts...)
	if !st.World.CreateProject() || billing != "" && !st.World.LinkBilling(billing) {
		t.Fatal("the test's project is not made, or not linked")
	}
	return st
}

// expectNew is what a run of SetupNewProject(inst, dev) that ends leaves of w,
// which holds none of the instance's objects: the project made if it was not,
// linked to billing, with defaultAPIs on, and everything Setup leaves.
func expectNew(t *testing.T, w gcloudtest.World, inst Instance, dev Device, billing string) gcloudtest.World {
	t.Helper()
	e := w.Clone()
	if e.Unmade && !e.CreateProject() {
		t.Fatal("the test's project cannot be made")
	}
	if e.Billing != billing && !e.LinkBilling(billing) {
		t.Fatal("the test's project cannot be linked")
	}
	e.APIs = append(e.APIs, defaultAPIs)
	return expectSetup(t, e, inst, dev)
}

// newRun is one run of the block: its result, the gcloud calls it made, and
// the billing accounts it showed, by ID, in the order of their numbers.
type newRun struct {
	gcloudtest.Result
	calls []gcloudtest.Call
	shown []string
}

// count is how many times the run called verb.
func (r newRun) count(verb string) int {
	n := 0
	for _, c := range r.calls {
		if c.Verb == verb {
			n++
		}
	}
	return n
}

// asked reports whether the run asked question, for project.
func (r newRun) asked(question, project string) bool {
	return strings.Contains(r.Stderr, question+" (project "+project+") [")
}

// said reports whether the run printed line, whole.
func (r newRun) said(line string) bool {
	return strings.Contains("\n"+r.Stdout, "\n"+line+"\n")
}

// slept is the run's waits, in seconds and in order.
func (r newRun) slept() string { return strings.Join(r.Sleeps, " ") }

// picks is the billing account answer picks of those shown: y the one, and a
// number, written as it is shown, one of several. sh's read drops the blanks
// around an answer, in this block's questions as in every other's.
func picks(shown []string, answer string) string {
	answer = strings.Trim(answer, " \t")
	if len(shown) == 1 && answer == "y" {
		return shown[0]
	}
	for i, id := range shown {
		if len(shown) > 1 && answer == strconv.Itoa(i+1) {
			return id
		}
	}
	return ""
}

// shownAccount is a line of the head's list.
var shownAccount = regexp.MustCompile(`^  (?:([0-9]+)\. )?.* \(([0-9A-Z]{6}-[0-9A-Z]{6}-[0-9A-Z]{6})\)$`)

// runNew runs text, a block that makes its project, on f, and holds the run to
// what each one must keep, whatever the project, the refusals and the answers:
//
//   - its first call is the wait's read, which every block makes and which is
//     not among the calls it gives;
//   - it changes something only after the question that says so, that it makes
//     this project where it does and links it where it does, and only on y or,
//     with several accounts shown, on the number of one;
//   - it makes the project once at most, and never one its first read found;
//   - it links only the account the answer picks, and never the one that the
//     read just before it says the project is linked to;
//   - it prints no email, the project's number in the setup line alone, and a
//     billing account's ID in its list alone;
//   - the setup line is the last line of a run that exits 0, and no other run
//     prints one.
func runNew(t *testing.T, f *gcloudtest.Fake, text string, answers ...string) newRun {
	t.Helper()
	before := f.State()
	r := newRun{Result: f.Run(text, answers...)}
	r.calls = f.State().Log[len(before.Log):]
	if len(r.calls) == 0 || r.calls[0].Verb != "projects list" {
		t.Fatalf("the block does not begin with the read that waits for the account:\n%s%s", r.Stdout, r.Stderr)
	}
	r.calls = r.calls[1:]
	project := before.World.Project

	for _, l := range strings.Split(r.Stdout+r.Stderr, "\n") {
		if m := shownAccount.FindStringSubmatch(l); m != nil {
			r.shown = append(r.shown, m[2])
			continue
		}
		for _, a := range before.World.BillingAccounts {
			if a.ID != "" && strings.Contains(l, a.ID) {
				t.Errorf("a billing account's ID is printed other than in the list: %q", l)
			}
		}
		if strings.Contains(l, testNumber) && !strings.HasPrefix(l, SetupLineTag+" ") {
			t.Errorf("the project's number is printed other than in the setup line: %q", l)
		}
	}
	if strings.Contains(r.Stdout+r.Stderr, "@") {
		t.Errorf("an email is printed:\n%s%s", r.Stdout, r.Stderr)
	}

	answer := ""
	if len(answers) > 0 {
		answer = answers[0]
	}
	account := picks(r.shown, answer)
	yes := account != "" || len(r.shown) == 0 && strings.Trim(answer, " \t") == "y" && r.asked(setupQuestion, project)
	makes := r.asked(newProjectQuestion, project) || r.asked(newProjectPickQuestion, project)
	links := makes || r.asked(linkQuestion, project) || r.asked(linkPickQuestion, project)
	linked, read := before.World.Billing, false
	for i, c := range r.calls {
		if (act{verb: c.Verb}).changes() && !yes {
			t.Errorf("answered %q, the block calls %s", answers, c.Verb)
		}
		switch c.Verb {
		case "projects create":
			if !makes {
				t.Error("the block makes a project it did not ask to make")
			}
			if r.calls[0].Verb != "projects describe" || r.calls[0].Code == 0 {
				t.Error("the block makes a project that its first read found, or that it did not read")
			}
		case "billing projects describe":
			read = c.Code == 0
		case "billing projects link":
			id, _ := flag(c.Args, "--billing-account")
			if !links || id == "" || id != account {
				t.Errorf("answered %q, the block links the account %q of %q", answers, id, r.shown)
			}
			if i == 0 || r.calls[i-1].Verb != "billing projects describe" {
				t.Error("the block links without reading, just before, the link there is")
			}
			if read && id == linked {
				t.Error("the block links the project again to the account it just read that it is linked to")
			}
			if c.Mutated {
				linked = id
			}
		}
	}
	if n := r.count("projects create"); n > 1 {
		t.Errorf("the block makes the project %d times", n)
	}

	lines := setupLines(r.Stdout)
	switch {
	case r.Code == 0 && (len(lines) != 1 || lastLine(r.Stdout) != lines[0] || !r.said("Setup complete.")):
		t.Errorf("a run that exits 0 does not end in one setup line:\n%s", r.Stdout)
	case r.Code != 0 && (r.Code != 1 || len(lines) != 0 || r.said("Setup complete.")):
		t.Errorf("a run that stopped exits %d, or prints a setup line:\n%s", r.Code, r.Stdout)
	}
	return r
}

// finished fails t unless r ended in the setup line of dev, and left want.
func finished(t *testing.T, tb *testBlocks, f *gcloudtest.Fake, r newRun, dev Device, want gcloudtest.World) {
	t.Helper()
	if r.Code != 0 || lastLine(r.Stdout) != setupLineOf(tb.inst, dev) {
		t.Fatalf("exit %d, or the last line is not the setup line:\n%s%s", r.Code, r.Stdout, r.Stderr)
	}
	sameWorld(t, "after the setup", f.State().World, want)
}

// stopped fails t unless r stopped at the line last, and left want.
func stopped(t *testing.T, f *gcloudtest.Fake, r newRun, last string, want gcloudtest.World) {
	t.Helper()
	if r.Code != 1 || lastLine(r.Stdout) != last {
		t.Fatalf("exit %d; want exit 1 at %q:\n%s%s", r.Code, last, r.Stdout, r.Stderr)
	}
	sameWorld(t, "where it stopped", f.State().World, want)
}

// Run where no project is, the block asks once, naming the billing account,
// makes the project, links it, enables Google's default API and Setup's, and
// makes what Setup makes; it waits for nothing where Google is ready. Pasted
// again it asks Setup's question alone, reads no billing account, changes
// nothing, and prints the same line. For a writer-capable device and for a
// reader-only one. A closed billing account is not shown.
func TestNewProjectRunsEndToEnd(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	for _, c := range []struct {
		block string
		dev   Device
	}{{"setup-new", tb.dev}, {"setup-new-reader", tb.reader}} {
		t.Run(c.block, func(t *testing.T) {
			t.Parallel()
			st := unmadeState(tb, shutAccount, homeAccount)
			f := gcloudtest.New(t, st)
			text := tb.blocks[c.block].Text
			r := runNew(t, f, text, "y")
			finished(t, tb, f, r, c.dev, expectNew(t, st.World, tb.inst, c.dev, homeBilling))
			if r.Prompts != 1 || !r.asked(newProjectQuestion, tb.inst.Project) || !slices.Equal(r.shown, []string{homeBilling}) || len(r.Sleeps) != 0 {
				t.Errorf("%d questions, accounts %q, waits %q:\n%s%s", r.Prompts, r.shown, r.slept(), r.Stdout, r.Stderr)
			}
			if !strings.HasPrefix(r.Stdout, reading+"\nThe billing account:\n  Home ("+homeBilling+")\nproject: being created\nproject: created\n"+
				"billing link: being made\nbilling link: made\nbilling: waiting for Google to enable it, for about 4 minutes at most\nbilling: enabled\n") {
				t.Errorf("the head does not say what it did:\n%s", r.Stdout)
			}
			after := f.State().World
			if !slices.Contains(after.APIs, defaultAPIs) || len(after.APIs) != 8 || after.Billing != homeBilling {
				t.Errorf("%d APIs are enabled, want cloudapis and Setup's seven", len(after.APIs))
			}

			again := runNew(t, f, text, "y")
			finished(t, tb, f, again, c.dev, after)
			if again.Prompts != 1 || !again.asked(setupQuestion, tb.inst.Project) || again.count("billing accounts list") != 0 {
				t.Errorf("pasted again, it asks %d questions, or reads the billing accounts:\n%s", again.Prompts, again.Stderr)
			}
			if !strings.HasPrefix(again.Stdout, reading+"project: exists\nbilling: enabled\n") || !again.said("API "+defaultAPIs+": already enabled") {
				t.Errorf("pasted again, it does not say what is there:\n%s", again.Stdout)
			}
		})
	}
}

// After any prefix of itself, the block pasted again completes, prints the
// same line and leaves the project as one whole run does: until the project is
// made it asks what it asked, until it is linked it asks to link it, and from
// then on it asks Setup's question alone, and a billing account no more.
func TestNewProjectResumesAfterEveryPrefix(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	text := tb.blocks["setup-new"].Text
	st := unmadeState(tb, homeAccount)
	st.Snapshots = true
	f := gcloudtest.New(t, st)
	r := runNew(t, f, text, "y")
	final := expectNew(t, st.World, tb.inst, tb.dev, homeBilling)
	finished(t, tb, f, r, tb.dev, final)
	prefixes := distinct(append([]gcloudtest.World{st.World}, f.State().History...), false)
	if len(prefixes) < 25 || prefixes[1].Unmade || prefixes[1].Billing != "" || prefixes[2].Billing != homeBilling || len(prefixes[2].APIs) != 0 {
		t.Fatalf("the block changed the project %d times, or not first by its create, then by its link", len(prefixes)-1)
	}
	for i, w := range prefixes[1 : len(prefixes)-1] {
		t.Run("after-change-"+strconv.Itoa(i+1), func(t *testing.T) {
			t.Parallel()
			f := gcloudtest.New(t, deletedModes[0].state(w))
			r := runNew(t, f, text, "y")
			finished(t, tb, f, r, tb.dev, final)
			question := setupQuestion
			if i == 0 {
				question = linkQuestion
			}
			if r.Prompts != 1 || !r.asked(question, tb.inst.Project) {
				t.Errorf("resumed, it asks %d questions: %s", r.Prompts, r.Stderr)
			}
		})
	}
}

// Of several accounts, the one whose number is typed is linked, and no other
// answer is one: not y, not a number that is not shown, not one written
// another way, not nothing. Of one account, y alone is a yes, and not its
// number. An answer that is not a yes calls nothing that changes anything,
// where there is no project, where there is one with no billing, and where all
// that is left is Setup's own question.
func TestNewProjectTakesNoOtherAnswer(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	text := tb.blocks["setup-new"].Text
	three := []gcloudtest.BillingAccount{homeAccount, workAccount, {ID: "AAAAAA-BBBBBB-CCCCCC", Open: true}}
	numbers := []string{"y", "", "0", "01", "4", "2x", "x2", "n", "N", "yes", "-1", "+1", "1.0", "1e0", "0x1", "1 2", "1,2", "#1", "1.",
		"[1]", "*", ".*", `\1`, "'1'", "$COUNT", "$(echo 1)", homeBilling, "Home"}
	yesno := []string{"n", "", "1", "Y", "yes", "yy", "0", homeBilling}
	for _, c := range []struct {
		name, question string
		st             gcloudtest.State
		answers        []string
	}{
		{"new-several", newProjectPickQuestion, unmadeState(tb, three...), numbers},
		{"new-one", newProjectQuestion, unmadeState(tb, homeAccount), yesno},
		{"unlinked-several", linkPickQuestion, madeState(t, tb, "", three...), numbers[:7]},
		{"unlinked-one", linkQuestion, madeState(t, tb, "", homeAccount), yesno[:4]},
		{"linked", setupQuestion, madeState(t, tb, homeBilling, three...), yesno[:4]},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := gcloudtest.New(t, c.st)
			for _, answer := range append(slices.Clone(c.answers), "no answer at all") {
				given := []string{answer}
				if answer == "no answer at all" {
					given = nil
				}
				r := runNew(t, f, text, given...)
				if r.Code != 1 || r.Prompts != 1 || !r.asked(c.question, tb.inst.Project) {
					t.Errorf("answered %q: exit %d, %d questions:\n%s", given, r.Code, r.Prompts, r.Stderr)
				}
				if given != nil && !strings.HasSuffix(r.Stderr, "] "+nothingChanged+"\n") {
					t.Errorf("answered %q, it does not say that nothing was changed: %q", given, r.Stderr)
				}
			}
			sameWorld(t, "after every answer but a yes", f.State().World, c.st.World)
			if c.question == newProjectPickQuestion {
				r := runNew(t, f, text)
				if !strings.HasPrefix(r.Stdout, reading+"\nThe billing accounts:\n  1. Home ("+homeBilling+")\n  2. Work ("+workBilling+")\n  3. no name (AAAAAA-BBBBBB-CCCCCC)\n") ||
					!strings.HasSuffix(r.Stderr, " (project "+tb.inst.Project+") [1-3/N] ") {
					t.Errorf("the accounts are not listed by number:\n%s%s", r.Stdout, r.Stderr)
				}
			}
		})
	}
}

// The number typed links the account shown beside it: the second of two, in a
// whole run, and any of a dozen, where a number has two digits. Blanks around
// a number are no part of it, as around a y. The dozen's billing never
// settles, so that each of those runs ends at the link.
func TestNewProjectLinksTheAccountOfTheNumber(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	text := tb.blocks["setup-new"].Text
	t.Run("whole", func(t *testing.T) {
		t.Parallel()
		st := unmadeState(tb, homeAccount, shutAccount, workAccount)
		f := gcloudtest.New(t, st)
		r := runNew(t, f, text, "2")
		finished(t, tb, f, r, tb.dev, expectNew(t, st.World, tb.inst, tb.dev, workBilling))
		if r.Prompts != 1 || !slices.Equal(r.shown, []string{homeBilling, workBilling}) || r.count("billing projects link") != 1 {
			t.Errorf("%d questions, accounts %q, %d links", r.Prompts, r.shown, r.count("billing projects link"))
		}
	})
	var dozen []gcloudtest.BillingAccount
	for i := range 12 {
		n := strconv.Itoa(100001 + i)
		dozen = append(dozen, gcloudtest.BillingAccount{ID: n + "-" + n + "-" + n, Name: "Account " + n, Open: true})
	}
	for answer, i := range map[string]int{"1": 0, "2": 1, "10": 9, "12": 11, " 3 ": 2} {
		t.Run("of-twelve-"+strings.TrimSpace(answer), func(t *testing.T) {
			t.Parallel()
			st := unmadeState(tb, dozen...)
			st.BillingReads = unsettled
			f := gcloudtest.New(t, st)
			want := st.World.Clone()
			want.CreateProject()
			want.LinkBilling(dozen[i].ID)
			stopped(t, f, runNew(t, f, text, answer), stopNoBilling, want)
		})
	}
}

// With no account to show, the block stops before its question, says why, and
// has changed nothing, whether or not the project is there: every account
// closed, none that the caller can see, a list that Google refuses, and one in
// a shape the block does not know. An account in another shape beside one it
// knows is left out of the list.
func TestNewProjectStopsWithNoAccountToShow(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	text := tb.blocks["setup-new"].Text
	const (
		none   = "billing accounts: no open one that this account can see. Nothing was changed: check the account Cloud Shell is signed in with. If it is the right one, set up billing in the console, or in a company ask whoever runs its billing. Then paste this block again."
		unread = "billing accounts: not read. Nothing was changed: check the account Cloud Shell is signed in with, then paste this block again."
		odd    = "billing accounts: the list was not understood. Nothing was changed: remove this install and start another in a project you already have."
	)
	shaped := func(id string) gcloudtest.BillingAccount {
		return gcloudtest.BillingAccount{ID: id, Name: "Odd", Open: true}
	}
	for _, c := range []struct {
		name     string
		accounts []gcloudtest.BillingAccount
		refused  bool
		last     string
	}{
		{"none", nil, false, none},
		{"closed", []gcloudtest.BillingAccount{shutAccount}, false, none},
		{"hidden", []gcloudtest.BillingAccount{{ID: homeBilling, Name: "Home", Open: true, Hidden: true}}, false, none},
		{"refused", []gcloudtest.BillingAccount{homeAccount}, true, unread},
		{"a-resource-name", []gcloudtest.BillingAccount{shaped("billingAccounts/" + homeBilling)}, false, odd},
		{"lower-case", []gcloudtest.BillingAccount{shaped("0a0b0c-0d0e0f-1a1b1c")}, false, odd},
		{"a-longer-id", []gcloudtest.BillingAccount{shaped(homeBilling + "-2A2B2C")}, false, odd},
		{"a-shorter-id", []gcloudtest.BillingAccount{shaped("0A0B0C-0D0E0F")}, false, odd},
		{"no-id", []gcloudtest.BillingAccount{shaped("")}, false, odd},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			for _, st := range []gcloudtest.State{unmadeState(tb, c.accounts...), madeState(t, tb, "", c.accounts...)} {
				if c.refused {
					st.Refusals = []gcloudtest.Refusal{{Verb: "billing accounts list", Message: gcloudtest.Denied}}
				}
				f := gcloudtest.New(t, st)
				r := runNew(t, f, text, "y")
				stopped(t, f, r, c.last, st.World)
				if r.Prompts != 0 || len(r.shown) != 0 {
					t.Errorf("it asks %d questions, or shows %q", r.Prompts, r.shown)
				}
			}
		})
	}
	st := unmadeState(tb, shaped("0a0b0c-0d0e0f-1a1b1c"), homeAccount, shaped("Odd"))
	st.BillingReads = unsettled
	f := gcloudtest.New(t, st)
	if r := runNew(t, f, text, "y"); !slices.Equal(r.shown, []string{homeBilling}) || f.State().World.Billing != homeBilling {
		t.Errorf("beside lines of another shape it shows %q:\n%s", r.shown, r.Stdout)
	}
}

// A billing account's name is another human's words. The block prints it with
// no control byte, C1's in UTF-8 included, and no character that reorders or
// hides the others, runs and expands none of it, keeps
// the letters of every language, and links the ID shown beside it. A name's
// line break ends what is shown of it; a second line that itself reads as an
// account is shown as one, with its own ID, which is the one its number links.
func TestNewProjectAccountNames(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	text := tb.blocks["setup-new"].Text
	const (
		hostile = "\x1b[31mA\u009b2J\x7f\tB\r\x07 % %s %d \\ \\n \\033[1m $(id) `id` $HOME ${PROJECT} ' \" ; | & * ~ #\u0085C\u202eD\u2066\u200b\u2028\u2069E\nsecond line"
		clean   = "[31mA2JB % %s %d \\ \\n \\033[1m $(id) `id` $HOME ${PROJECT} ' \" ; | & * ~ #CDE"
		letters = "K\u00fcche \u00a3 \u00a0 \u00c2 \u53f0\u6240 \U0001f3e0"
	)
	named := func(id, name string) gcloudtest.BillingAccount {
		return gcloudtest.BillingAccount{ID: id, Name: name, Open: true}
	}
	for _, c := range []struct {
		name     string
		accounts []gcloudtest.BillingAccount
		answer   string
		list     string
		linked   string
	}{
		{"one", []gcloudtest.BillingAccount{named(homeBilling, hostile)}, "y", "The billing account:\n  " + clean + " (" + homeBilling + ")\n", homeBilling},
		{"several", []gcloudtest.BillingAccount{named(homeBilling, hostile), named(workBilling, letters)}, "2",
			"The billing accounts:\n  1. " + clean + " (" + homeBilling + ")\n  2. " + letters + " (" + workBilling + ")\n", workBilling},
		{"no-name-left", []gcloudtest.BillingAccount{named(homeBilling, "\x1b\u009b\n"), named(workBilling, "")}, "1",
			"The billing accounts:\n  1. no name (" + homeBilling + ")\n  2. no name (" + workBilling + ")\n", homeBilling},
		{"a-second-line-that-reads-as-an-account", []gcloudtest.BillingAccount{named(homeBilling, "Home\n"+workBilling+"\tYours"), named(workBilling, "Work")}, "2",
			"The billing accounts:\n  1. Home (" + homeBilling + ")\n  2. Yours (" + workBilling + ")\n  3. Work (" + workBilling + ")\n", workBilling},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			st := unmadeState(tb, c.accounts...)
			st.BillingReads = unsettled
			f := gcloudtest.New(t, st)
			r := runNew(t, f, text, c.answer)
			want := st.World.Clone()
			want.CreateProject()
			want.LinkBilling(c.linked)
			stopped(t, f, r, stopNoBilling, want)
			if !strings.HasPrefix(r.Stdout, reading+"\n"+c.list+"project: being created\n") {
				t.Errorf("the list is\n%q\nwant\n%q", r.Stdout, c.list)
			}
			out := r.Stdout + r.Stderr
			if !utf8.ValidString(out) {
				t.Error("what the block prints is not UTF-8")
			}
			for _, b := range out {
				if (unicode.IsControl(b) || unicode.Is(unicode.Cf, b) || b == '\u2028') && b != '\n' {
					t.Errorf("the block prints the character %U", b)
				}
			}
		})
	}
}

// A project linked to a billing account that is closed, before the block or by
// it, reads as linked and not enabled: the block does not go on under it, and
// moves the project to the open account that is picked.
func TestNewProjectLeavesAClosedAccount(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	text := tb.blocks["setup-new"].Text
	t.Run("closed-before", func(t *testing.T) {
		t.Parallel()
		st := madeState(t, tb, shutBilling, shutAccount, homeAccount)
		f := gcloudtest.New(t, st)
		r := runNew(t, f, text, "y")
		finished(t, tb, f, r, tb.dev, expectNew(t, st.World, tb.inst, tb.dev, homeBilling))
		if !r.asked(linkQuestion, tb.inst.Project) || !slices.Equal(r.shown, []string{homeBilling}) || r.said("billing: linked, but not seen as enabled.") {
			t.Errorf("accounts %q:\n%s%s", r.shown, r.Stdout, r.Stderr)
		}
	})
	t.Run("closed-at-the-link", func(t *testing.T) {
		t.Parallel()
		closes := homeAccount
		closes.ClosesAtLink = true
		st := unmadeState(tb, closes, workAccount)
		f := gcloudtest.New(t, st)
		want := st.World.Clone()
		want.CreateProject()
		want.LinkBilling(homeBilling)
		stopped(t, f, runNew(t, f, text, "1"), stopNoBilling, want)
		r := runNew(t, f, text, "y")
		finished(t, tb, f, r, tb.dev, expectNew(t, want, tb.inst, tb.dev, workBilling))
		if !r.asked(linkQuestion, tb.inst.Project) || !slices.Equal(r.shown, []string{workBilling}) {
			t.Errorf("accounts %q:\n%s", r.shown, r.Stderr)
		}
	})
}

// A project that its owner shut down is said to be, and stops the block before
// its question. Once Google has deleted it, its ID is taken for good.
func TestNewProjectShutDown(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	text := tb.blocks["setup-new"].Text
	st := madeState(t, tb, homeBilling, homeAccount)
	if !st.World.ShutDownProject() {
		t.Fatal("the project is not shut down")
	}
	f := gcloudtest.New(t, st)
	r := runNew(t, f, text, "y")
	stopped(t, f, r, "project: shut down. For about 30 days its owner can restore it in the console, then paste this block again; otherwise remove this install and start another, which draws another ID. Nothing was changed.", st.World)
	if r.Prompts != 0 || len(r.calls) != 1 {
		t.Errorf("it asks %d questions and calls gcloud %d times", r.Prompts, len(r.calls))
	}
	f.Update(func(st *gcloudtest.State) { st.World.Advance(30) })
	stopped(t, f, runNew(t, f, text, "y"), stopNoProject, f.State().World)
}

// The teardowns undo what the setup made in a project it made, whichever way
// Google describes what is deleted, and leave the project as a project: its
// APIs, its Owner and its billing link stay.
func TestTeardownsLeaveTheProjectTheSetupMade(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	st := unmadeState(tb, homeAccount)
	st.BillingReads = 2
	f := gcloudtest.New(t, st)
	r := runNew(t, f, tb.blocks["setup-new"].Text, "y")
	made := expectNew(t, st.World, tb.inst, tb.dev, homeBilling)
	finished(t, tb, f, r, tb.dev, made)
	for _, m := range deletedModes {
		for name, want := range map[string]gcloudtest.World{
			"abandon": expectAbandon(t, made, tb.inst, tb.dev),
			"release": expectRelease(t, made, tb.inst),
		} {
			t.Run(name+"/"+m.name, func(t *testing.T) {
				t.Parallel()
				f := gcloudtest.New(t, m.state(made))
				res := f.Run(tb.blocks[name].Text, "y")
				complete(t, name, res, "Teardown")
				w := f.State().World
				sameWorld(t, "after "+name, w, want)
				if w.Unmade || !w.BillingEnabled() || w.Billing != homeBilling || len(w.APIs) != len(made.APIs) || len(w.Accounts) != 0 ||
					len(w.Policy) != 1 || !w.Holds("", "roles/owner", "user:"+gcloudtest.Caller) {
					t.Errorf("%s leaves billing %q, %d APIs, %d accounts and %d bindings", name, w.Billing, len(w.APIs), len(w.Accounts), len(w.Policy))
				}
				if out := res.Stdout + res.Stderr; strings.Contains(out, "@") || strings.Contains(out, testNumber) || strings.Contains(out, homeBilling) {
					t.Errorf("%s prints an email, the number or the billing account:\n%s", name, out)
				}
			})
		}
	}
}

// The teardown of a setup that never made its project stops at the project's
// number, complete of nothing. Where the setup stopped with the project made
// and nothing in it, linked or not, it stops at the IAM API, which is not on,
// and says that nothing is there to remove. Neither changes anything.
func TestAbandonWhereTheSetupMadeNothingInTheProject(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	for _, c := range []struct {
		name string
		st   gcloudtest.State
		last string
	}{
		{"never-made", unmadeState(tb, homeAccount), "project number: not read. Stopped before creating or removing anything."},
		{"made", madeState(t, tb, "", homeAccount), iamOff},
		{"linked", madeState(t, tb, homeBilling, homeAccount), iamOff},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := gcloudtest.New(t, c.st)
			res := f.Run(tb.blocks["abandon"].Text, "y")
			if res.Code != 1 || lastLine(res.Stdout) != c.last || strings.Contains(res.Stdout, "Teardown complete.") {
				t.Fatalf("exit %d; want %q:\n%s", res.Code, c.last, res.Stdout)
			}
			sameWorld(t, "after the abandon", f.State().World, c.st.World)
		})
	}
}

// Google's own accounts, which enabling an API is believed to bring to a new
// project with Editor on it, change nothing of the setup: it completes with
// its one question, pasted again it changes nothing, and each teardown ends
// complete and leaves them.
func TestNewProjectWithGooglesOwnAccounts(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	text := tb.blocks["setup-new"].Text
	for _, name := range []string{"abandon", "release"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			st := unmadeState(tb, homeAccount)
			st.DefaultAccounts = true
			f := gcloudtest.New(t, st)
			for paste := range 2 {
				before := f.State().World
				r := runNew(t, f, text, "y")
				if r.Code != 0 || r.Prompts != 1 || lastLine(r.Stdout) != setupLineOf(tb.inst, tb.dev) {
					t.Fatalf("paste %d: exit %d, %d questions:\n%s%s", paste+1, r.Code, r.Prompts, r.Stdout, r.Stderr)
				}
				if paste == 1 {
					sameWorld(t, "pasted again", f.State().World, before)
				}
			}
			if w := f.State().World; len(w.Accounts) != 4 {
				t.Fatalf("the setup leaves %d accounts, want its three and Google's one", len(w.Accounts))
			}
			complete(t, name, f.Run(tb.blocks[name].Text, "y"), "Teardown")
			google := "serviceAccount:" + testNumber + "-compute@developer.gserviceaccount.com"
			if w := f.State().World; len(w.Accounts) != 1 || len(w.Policy) != 2 || !w.Holds("", "roles/editor", google) || !w.BillingEnabled() {
				t.Errorf("%s leaves %d accounts and %d bindings", name, len(w.Accounts), len(w.Policy))
			}
		})
	}
}
