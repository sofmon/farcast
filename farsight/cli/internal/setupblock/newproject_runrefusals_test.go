package setupblock

// The block that makes its project (SetupNewProject), run where Google
// refuses something, or answers late: a refused create or link, either that
// worked and said it did not, billing that is not enabled yet or never, and
// what a project just made is not ready for. The helpers are
// newproject_run_test.go's.

import (
	"slices"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/setupblock/gcloudtest"
)

// A refused create stops the block: it names the policy when the message does,
// says what is known of the cause and never the message, looks for the project
// as retry bounds it, and touches nothing more. Pasted again once the cause is
// gone, it completes. An ID that is taken stays so, on every paste.
func TestNewProjectRefusedCreateMakesNothing(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	text := tb.blocks["setup-new"].Text
	const (
		terms = "project: refused; the terms of Google Cloud are not accepted yet. Open the console once with this account, accept them, then paste this block again"
		taken = "project: refused; the ID is taken. It may be this project, still being made, or made while Cloud Shell was signed in with another account of yours. Check the account, and paste this block again in a few minutes. If it stops here again, remove this install and start another, which draws another ID"
	)
	for _, c := range []struct {
		name, msg string // no message: the ID is taken
		line      string // the one line that says why
	}{
		{"policy", "FAILED_PRECONDITION: One or more users named in the policy cannot be granted a role. constraints/iam.managed.allowedPolicyMembers",
			"project: refused by policy: iam.managed.allowedPolicyMembers\nAsk an administrator about that policy, or remove this install and start another in a project you already have."},
		{"permission", gcloudtest.Denied,
			"project: refused; this account may not make a project where Google puts a new one, or a policy stops it. Ask an administrator to allow it, or remove this install and start another in a project you already have"},
		{"quota", gcloudtest.CreateOverQuota,
			"project: refused; this account has as many projects as Google allows it; one that is shut down still counts for about 30 days. Ask Google for more, or remove this install and start another in a project you already have"},
		{"terms", gcloudtest.CreateNoTerms,
			terms},
		{"terms-in-a-detail", "PERMISSION_DENIED: The caller does not have permission\n- reason: UREQ_TOS_NOT_ACCEPTED",
			terms},
		{"a-word-in-the-id", "INVALID_ARGUMENT: Request contains an invalid argument.",
			"project: refused; Google does not accept this ID. Remove this install and start another, which draws another ID"},
		{"unknown", "INTERNAL: owner@example.com met an error", "project: its create failed, and the message names no cause this block knows. Google may still be making it: paste this block again in a few minutes"},
		{"taken", "", taken},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			st := unmadeState(tb, homeAccount)
			if c.msg == "" {
				st.World.Taken = true
			} else {
				st.Refusals = []gcloudtest.Refusal{{Verb: "projects create", Times: 1, Message: c.msg}}
			}
			f := gcloudtest.New(t, st)
			r := runNew(t, f, text, "y")
			stopped(t, f, r, stopNoProject, st.World)
			want := "project: being created\nproject: its create reported a failure; looking for it, for about a minute\n" + c.line + "\n" + stopNoProject + "\n"
			if !strings.HasSuffix(r.Stdout, "("+homeBilling+")\n"+want) || r.slept() != retryWaits {
				t.Errorf("waited %q; want it to end\n%s\ngot\n%s", r.slept(), want, r.Stdout)
			}
			at := slices.IndexFunc(r.calls, func(c gcloudtest.Call) bool { return c.Verb == "projects create" })
			for _, call := range r.calls[at+1:] {
				if call.Verb != "projects describe" {
					t.Errorf("after the refusal the block calls %s", call.Verb)
				}
			}
			again := runNew(t, f, text, "y")
			if c.msg == "" {
				stopped(t, f, again, stopNoProject, st.World)
				return
			}
			finished(t, tb, f, again, tb.dev, expectNew(t, st.World, tb.inst, tb.dev, homeBilling))
		})
	}
}

// A create that made the project and reported a failure is no refusal: the
// block looks for the project, finds it, and goes on, whichever way gcloud
// failed. Where the project shows only after the block gave up, the next paste
// finds it, asks to link it alone, and makes no other; and where it shows only
// after that paste asked, that one's create is refused by the project the
// first made, and it goes on too.
func TestNewProjectCreateThatWorkedAndSaidItFailed(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	text := tb.blocks["setup-new"].Text
	for _, c := range []struct {
		name, msg string
		reads     int
		waits     string
		pastes    int
		question  string // the second paste's
	}{
		{"timed-out", gcloudtest.CreateTimedOut, 0, "", 1, ""},
		{"sent-again", gcloudtest.CreateTaken, 0, "", 1, ""},
		{"found-late", gcloudtest.CreateTaken, 4, retryWaits, 1, ""},
		{"found-by-the-next-paste", gcloudtest.CreateTimedOut, 5, retryWaits, 2, linkQuestion},
		{"found-by-the-next-paste-s-create", gcloudtest.CreateTaken, 6, retryWaits, 2, newProjectQuestion},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			st := unmadeState(tb, homeAccount)
			st.ProjectReads = c.reads
			st.Refusals = []gcloudtest.Refusal{{Verb: "projects create", Applied: true, Times: 1, Message: c.msg}}
			f := gcloudtest.New(t, st)
			r := runNew(t, f, text, "y")
			if r.slept() != c.waits {
				t.Errorf("waited %q for the project, want %q", r.slept(), c.waits)
			}
			if c.pastes == 2 {
				made := st.World.Clone()
				made.CreateProject()
				stopped(t, f, r, stopNoProject, made)
				r = runNew(t, f, text, "y")
				if !r.asked(c.question, tb.inst.Project) {
					t.Errorf("pasted again it asks %q", r.Stderr)
				}
			}
			finished(t, tb, f, r, tb.dev, expectNew(t, st.World, tb.inst, tb.dev, homeBilling))
			made := 0
			for _, call := range f.State().Log {
				if call.Verb == "projects create" && call.Mutated {
					made++
				}
			}
			if made != 1 || f.State().Refusals[0].Used != 1 || r.Prompts != 1 {
				t.Errorf("the project was made %d times, and the last paste asked %d questions", made, r.Prompts)
			}
		})
	}
}

// A refused link keeps the project, with nothing in it, and says why where
// that is known. The block pasted again does not make the project again: it
// asks to link it, and with another account's number it completes.
func TestNewProjectRefusedLinkKeepsTheProject(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	text := tb.blocks["setup-new"].Text
	for _, c := range []struct {
		name  string
		first gcloudtest.BillingAccount
		msg   string // a refusal of every link to the first, in place of its own
		line  string
	}{
		{"permission", gcloudtest.BillingAccount{ID: homeBilling, Name: "Home", Open: true, Refuses: true}, "",
			"billing link: refused; most likely this account may not use that billing account. Whoever runs it can give this account the Billing Account User role. A project made a moment ago may also not be known everywhere at Google yet"},
		{"full", gcloudtest.BillingAccount{ID: homeBilling, Name: "Home", Open: true, Full: true}, "",
			"billing link: refused; that billing account holds as many projects as Google allows it. Disable billing on a project you no longer use, or ask Google for more"},
		{"policy", homeAccount, "FAILED_PRECONDITION: Not allowed for owner@example.com by constraints/billing.example",
			"billing link: refused by policy: billing.example"},
		{"policy-and-permission", homeAccount, "PERMISSION_DENIED: Not allowed by constraints/billing.example",
			"billing link: refused by policy: billing.example"},
		// gcloud's error line names its command, gcloud.billing.projects.link,
		// so the block does not say that the message names billing.
		{"unknown", homeAccount, "INTERNAL: An error", "billing link: not seen as made, and Google gave no cause this block knows. It may pass: paste this block again in a few minutes"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			st := unmadeState(tb, c.first, workAccount)
			if c.msg != "" {
				st.Refusals = []gcloudtest.Refusal{{Verb: "billing projects link", Arg: homeBilling, Message: c.msg}}
			}
			f := gcloudtest.New(t, st)
			r := runNew(t, f, text, "1")
			made := st.World.Clone()
			made.CreateProject()
			stopped(t, f, r, stopNoLink, made)
			if !r.said(c.line) || r.slept() != retryWaits || r.count("billing projects link") != 5 {
				t.Errorf("waited %q over %d links; want %q:\n%s", r.slept(), r.count("billing projects link"), c.line, r.Stdout)
			}
			if last := r.calls[len(r.calls)-1].Verb; last != "billing projects describe" {
				t.Errorf("the block's last call is %s", last)
			}

			again := runNew(t, f, text, "2")
			finished(t, tb, f, again, tb.dev, expectNew(t, st.World, tb.inst, tb.dev, workBilling))
			if !again.asked(linkPickQuestion, tb.inst.Project) || again.Prompts != 1 || again.count("projects create") != 0 {
				t.Errorf("pasted again it asks %d questions and makes %d projects:\n%s", again.Prompts, again.count("projects create"), again.Stderr)
			}
		})
	}
}

// A link that was made and reported a failure is found by the read before the
// next try, which makes none, or by the one after the last try. So a project
// that took its billing account's last place goes on, though Google refuses to
// link it there again.
func TestNewProjectLinkThatWorkedAndSaidItFailed(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	text := tb.blocks["setup-new"].Text
	const unavailable = "UNAVAILABLE: The service is currently unavailable."
	last := homeAccount
	last.FillsAtLink = true
	for _, c := range []struct {
		name     string
		refusals []gcloudtest.Refusal
		links    int
		waits    string
	}{
		{"at-once", []gcloudtest.Refusal{{Applied: true, Message: unavailable}}, 1, "5"},
		{"at-the-last-try", []gcloudtest.Refusal{{Times: 4, Message: unavailable}, {Applied: true, Message: unavailable}}, 5, retryWaits},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			st := unmadeState(tb, last, workAccount)
			st.Refusals = c.refusals
			for i := range st.Refusals {
				st.Refusals[i].Verb = "billing projects link"
			}
			f := gcloudtest.New(t, st)
			r := runNew(t, f, text, "1")
			finished(t, tb, f, r, tb.dev, expectNew(t, st.World, tb.inst, tb.dev, homeBilling))
			if r.count("billing projects link") != c.links || r.slept() != c.waits {
				t.Errorf("%d links, waits %q; want %d, %q", r.count("billing projects link"), r.slept(), c.links, c.waits)
			}
			if a := f.State().World.BillingAccounts[0]; !a.Full || a.FillsAtLink {
				t.Error("the account did not take its last project")
			}
		})
	}
}

// A project linked to the account that is picked is never linked again, which
// Google refuses where that account is full. Two ways lead there: its billing
// is not enabled yet when the block is pasted again, and a read of the project
// that fails has the block ask for a project that is there, whole.
func TestNewProjectNeverLinksAgain(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	text := tb.blocks["setup-new"].Text
	full := homeAccount
	full.Full = true
	t.Run("not-enabled-yet", func(t *testing.T) {
		t.Parallel()
		st := madeState(t, tb, homeBilling, full, workAccount)
		st.BillingReadsLeft = 4
		f := gcloudtest.New(t, st)
		r := runNew(t, f, text, "1")
		finished(t, tb, f, r, tb.dev, expectNew(t, st.World, tb.inst, tb.dev, homeBilling))
		// The reads: the head's, the link's, and the wait's two before it.
		if !r.asked(linkPickQuestion, tb.inst.Project) || r.count("billing projects link") != 0 || r.slept() != "10 20" {
			t.Errorf("%d links, waits %q:\n%s", r.count("billing projects link"), r.slept(), r.Stderr)
		}
	})
	t.Run("the-project-not-read", func(t *testing.T) {
		t.Parallel()
		st := unmadeState(tb, full)
		st.World.BillingAccounts[0].Full = false
		whole := expectNew(t, st.World, tb.inst, tb.dev, homeBilling)
		whole.BillingAccounts[0].Full = true
		st = deletedModes[0].state(whole)
		st.Refusals = []gcloudtest.Refusal{{Verb: "projects describe", Times: 1, Message: "UNAVAILABLE: The service is currently unavailable."}}
		f := gcloudtest.New(t, st)
		r := runNew(t, f, text, "y")
		finished(t, tb, f, r, tb.dev, whole)
		if !r.asked(newProjectQuestion, tb.inst.Project) || r.count("projects create") != 1 || r.count("billing projects link") != 0 || !r.said("billing link: made") {
			t.Errorf("%d creates, %d links:\n%s%s", r.count("projects create"), r.count("billing projects link"), r.Stdout, r.Stderr)
		}
	})
}

// A project whose billing is enabled keeps the account that pays, whatever was
// picked: the head asks for one only where it saw no billing, and what it saw
// may be wrong, so it links only after a read that answered. Two ways lead
// there: a read of the project that fails, so that
// a whole setup is taken for one to make, and billing that is enabled between
// the head's read and the link, as by another paste of the block. The block
// says that it links nothing, and goes on.
func TestNewProjectKeepsBillingThatIsEnabled(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	text := tb.blocks["setup-new"].Text
	const kept = "billing link: not made. Billing is enabled already, with another billing account, which is kept: change it in the console if another is to pay"
	check := func(t *testing.T, f *gcloudtest.Fake, r newRun, question string, want gcloudtest.World) {
		t.Helper()
		finished(t, tb, f, r, tb.dev, want)
		if !r.asked(question, tb.inst.Project) || r.count("billing projects link") != 0 || !r.said(kept) || r.said("billing link: made") ||
			strings.Contains(r.Stdout, "billing: waiting") || !r.said("billing: enabled") {
			t.Errorf("%d links; want none, and %q:\n%s%s", r.count("billing projects link"), kept, r.Stdout, r.Stderr)
		}
	}
	// The read just before the link may fail too, or every one of them.
	for _, c := range []struct {
		name  string
		fails int
	}{{"billing-not-read-either", 1}, {"billing-read-at-the-fourth-try", 3}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			st := deletedModes[0].state(expectNew(t, unmadeState(tb, workAccount, homeAccount).World, tb.inst, tb.dev, workBilling))
			whole := st.World.Clone()
			st.Refusals = []gcloudtest.Refusal{
				{Verb: "projects describe", Times: 1, Message: "UNAVAILABLE: The service is currently unavailable."},
				{Verb: "billing projects describe", Times: c.fails, Message: "UNAVAILABLE: The service is currently unavailable."},
			}
			f := gcloudtest.New(t, st)
			check(t, f, runNew(t, f, text, "2"), newProjectPickQuestion, whole)
		})
	}
	t.Run("billing-never-read", func(t *testing.T) {
		t.Parallel()
		st := deletedModes[0].state(expectNew(t, unmadeState(tb, workAccount, homeAccount).World, tb.inst, tb.dev, workBilling))
		whole := st.World.Clone()
		st.Refusals = []gcloudtest.Refusal{
			{Verb: "projects describe", Times: 1, Message: "UNAVAILABLE: The service is currently unavailable."},
			{Verb: "projects create", Times: 1, Message: gcloudtest.Denied},
			{Verb: "billing projects describe", Times: 50, Message: "UNAVAILABLE: The service is currently unavailable."},
		}
		f := gcloudtest.New(t, st)
		r := runNew(t, f, text, "2")
		stopped(t, f, r, stopNoLink, whole)
		// No link was tried, so no cause is named, and none of the create's.
		if line := "billing link: not seen as made, and Google gave no cause this block knows. It may pass: paste this block again in a few minutes"; r.count("billing projects link") != 0 || !r.said(line) {
			t.Errorf("%d links; want none, and %q:\n%s", r.count("billing projects link"), line, r.Stdout)
		}
	})
	// A project this paste made has no billing, so its link waits for no read.
	t.Run("just-made-and-not-read", func(t *testing.T) {
		t.Parallel()
		st := unmadeState(tb, homeAccount)
		st.Refusals = []gcloudtest.Refusal{{Verb: "billing projects describe", Times: 1, Message: gcloudtest.Denied}}
		f := gcloudtest.New(t, st)
		r := runNew(t, f, text, "y")
		finished(t, tb, f, r, tb.dev, expectNew(t, st.World, tb.inst, tb.dev, homeBilling))
		if r.count("billing projects link") != 1 || r.slept() != "" {
			t.Errorf("%d links, waits %q:\n%s", r.count("billing projects link"), r.slept(), r.Stdout)
		}
	})
	t.Run("the-project-not-read", func(t *testing.T) {
		t.Parallel()
		// The account that pays is one the human cannot see any more.
		st := unmadeState(tb, workAccount, homeAccount)
		whole := expectNew(t, st.World, tb.inst, tb.dev, workBilling)
		whole.BillingAccounts[0].Hidden = true
		st = deletedModes[0].state(whole)
		st.Refusals = []gcloudtest.Refusal{{Verb: "projects describe", Times: 1, Message: "UNAVAILABLE: The service is currently unavailable."}}
		f := gcloudtest.New(t, st)
		r := runNew(t, f, text, "y")
		if !slices.Equal(r.shown, []string{homeBilling}) {
			t.Errorf("it shows %q", r.shown)
		}
		check(t, f, r, newProjectQuestion, whole)
	})
	t.Run("enabled-since-the-question", func(t *testing.T) {
		t.Parallel()
		st := madeState(t, tb, workBilling, homeAccount, workAccount)
		st.BillingReadsLeft = 1
		f := gcloudtest.New(t, st)
		check(t, f, runNew(t, f, text, "1"), linkPickQuestion, expectNew(t, st.World, tb.inst, tb.dev, workBilling))
	})
}

// Nothing is enabled before the project's billing reads True, however long
// Google takes within the wait. Billing that never does stops the block, with
// the project and its link kept. Pasted again while it still does not, it asks
// for the account and waits again; once it does, Setup's question is all.
func TestNewProjectWaitsForItsBilling(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	text := tb.blocks["setup-new"].Text
	t.Run("late", func(t *testing.T) {
		t.Parallel()
		st := unmadeState(tb, homeAccount)
		st.BillingReads = 6
		f := gcloudtest.New(t, st)
		r := runNew(t, f, text, "y")
		finished(t, tb, f, r, tb.dev, expectNew(t, st.World, tb.inst, tb.dev, homeBilling))
		if r.slept() != retrySlowWaits {
			t.Errorf("waited %q, want %q", r.slept(), retrySlowWaits)
		}
	})
	t.Run("never", func(t *testing.T) {
		t.Parallel()
		st := unmadeState(tb, homeAccount)
		st.BillingReads = unsettled
		f := gcloudtest.New(t, st)
		linked := st.World.Clone()
		linked.CreateProject()
		linked.LinkBilling(homeBilling)
		for i, question := range []string{newProjectQuestion, linkQuestion} {
			r := runNew(t, f, text, "y")
			stopped(t, f, r, stopNoBilling, linked)
			if !r.asked(question, tb.inst.Project) || r.slept() != retrySlowWaits || r.count("services enable") != 0 || r.count("billing projects link") != 1-i {
				t.Errorf("paste %d: waited %q, enabled %d APIs, linked %d times:\n%s", i+1, r.slept(), r.count("services enable"), r.count("billing projects link"), r.Stderr)
			}
			if !r.said("billing: linked, but not seen as enabled. Google may need longer, or that billing account is closed or suspended.") || r.said("billing: enabled") {
				t.Errorf("paste %d does not say that the billing is not enabled:\n%s", i+1, r.Stdout)
			}
		}
		f.Update(func(st *gcloudtest.State) { st.BillingReadsLeft = 0 })
		r := runNew(t, f, text, "y")
		finished(t, tb, f, r, tb.dev, expectNew(t, st.World, tb.inst, tb.dev, homeBilling))
		if !r.asked(setupQuestion, tb.inst.Project) || r.Prompts != 1 || len(r.Sleeps) != 0 {
			t.Errorf("once enabled, it asks %d questions and waits %q", r.Prompts, r.slept())
		}
	})
}

// What a project just made may refuse for a while is waited for, with one
// question in all: the first reads of its billing, its link, the enabling of
// its APIs, the read of the project before its number, the list of its
// accounts, whose failure would otherwise have the counts ask, and its pool.
func TestNewProjectWaitsForWhatIsNotReady(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	st := unmadeState(tb, homeAccount)
	st.ProjectReads = 3
	st.Refusals = []gcloudtest.Refusal{
		{Verb: "billing projects link", Times: 1, Message: "NOT_FOUND: Requested entity was not found."},
		{Verb: "services enable", Arg: defaultAPIs, Times: 6, Message: "PERMISSION_DENIED: Not found or permission denied for service(s)."},
		{Verb: "services enable", Arg: "container.googleapis.com", Times: 2, Message: "FAILED_PRECONDITION: Billing must be enabled for activation of service(s)."},
		// The head's own read, which finds no project, is the first of these.
		{Verb: "projects describe", Arg: "lifecycleState", Times: 3, Message: "UNAVAILABLE: The service is currently unavailable."},
		{Verb: "iam service-accounts list", Times: 4, Message: "PERMISSION_DENIED: Identity and Access Management (IAM) API has not been used in this project before."},
		{Verb: "iam workload-identity-pools create", Times: 5, Message: "PERMISSION_DENIED: Permission denied on resource."},
	}
	f := gcloudtest.New(t, st)
	r := runNew(t, f, tb.blocks["setup-new"].Text, "y")
	finished(t, tb, f, r, tb.dev, expectNew(t, st.World, tb.inst, tb.dev, homeBilling))
	// The link; its billing, the last early read; the two APIs; the project;
	// the accounts; the pool.
	want := strings.Join([]string{"5", "10", retrySlowWaits, "10 20", "5 10", retryWaits, "10 20 30 40 50"}, " ")
	if r.Prompts != 1 || r.slept() != want {
		t.Errorf("%d questions, waited\n%s\nwant\n%s\n%s", r.Prompts, r.slept(), want, r.Stdout)
	}
}

// An API that is not enabled within the wait stops the block before it makes
// anything in the project. A count that is not read in full asks a second
// question, whose no says that the project stays; the next paste completes.
func TestNewProjectStopsBeforeItMakesAnythingInTheProject(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	text := tb.blocks["setup-new"].Text
	for _, c := range []struct {
		name    string
		refusal gcloudtest.Refusal
		waits   string
		out     string // the last line of standard output, or the end of standard error
	}{
		{"an-api-refused", gcloudtest.Refusal{Verb: "services enable", Arg: "container.googleapis.com", Message: "FAILED_PRECONDITION: constraints/gcp.example"},
			retrySlowWaits, "Stopped before creating anything in the project."},
		{"a-count-not-read", gcloudtest.Refusal{Verb: "projects get-iam-policy", Message: gcloudtest.Denied}, "", countsStopMade},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			st := unmadeState(tb, homeAccount)
			st.Refusals = []gcloudtest.Refusal{c.refusal}
			f := gcloudtest.New(t, st)
			r := runNew(t, f, text, "y", "n")
			if r.Code != 1 || lastLine(r.Stdout) != c.out && !strings.HasSuffix(r.Stderr, "] "+c.out+"\n") || r.slept() != c.waits {
				t.Fatalf("exit %d, waited %q; want it to end %q:\n%s%s", r.Code, r.slept(), c.out, r.Stdout, r.Stderr)
			}
			w := f.State().World
			if len(w.Pools) != 0 || len(w.Accounts) != 0 || w.Billing != homeBilling || len(w.Policy) != 1 {
				t.Errorf("where it stopped the project is linked to %q and holds %d pools, %d accounts and %d bindings", w.Billing, len(w.Pools), len(w.Accounts), len(w.Policy))
			}
			f.Update(func(st *gcloudtest.State) { st.Refusals = nil })
			finished(t, tb, f, runNew(t, f, text, "y"), tb.dev, expectNew(t, st.World, tb.inst, tb.dev, homeBilling))
		})
	}
}

// The billing of a project that is there is read as retry bounds it, before
// the question. Not read, the block stops: it never asks for a billing account
// of a project that may have one.
func TestNewProjectBillingNotRead(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	text := tb.blocks["setup-new"].Text
	st := madeState(t, tb, homeBilling, homeAccount, workAccount)
	st.Refusals = []gcloudtest.Refusal{{Verb: "billing projects describe", Message: gcloudtest.Denied}}
	f := gcloudtest.New(t, st)
	r := runNew(t, f, text, "2")
	stopped(t, f, r, "billing: not read. Nothing was changed: paste this block again.", st.World)
	if r.Prompts != 0 || r.slept() != retryWaits || len(r.shown) != 0 {
		t.Errorf("it asks %d questions, waits %q, shows %q", r.Prompts, r.slept(), r.shown)
	}
	st.Refusals[0].Times = 4
	f.SetState(st)
	r = runNew(t, f, text, "n")
	if !r.asked(setupQuestion, tb.inst.Project) || r.slept() != retryWaits {
		t.Errorf("billing read at the last try: waits %q:\n%s", r.slept(), r.Stderr)
	}
}

// Google may refuse an account that has not accepted its terms only at the
// project's first API, once the project is made and linked. The block names
// the terms there too, and has made nothing in the project; pasted again once
// they are accepted, it completes.
func TestNewProjectTermsRefusedAtTheFirstAPI(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	text := tb.blocks["setup-new"].Text
	st := unmadeState(tb, homeAccount)
	st.Refusals = []gcloudtest.Refusal{{Verb: "services enable", Times: 7, Message: "FAILED_PRECONDITION: Not allowed.\n- reason: UREQ_TOS_NOT_ACCEPTED"}}
	f := gcloudtest.New(t, st)
	r := runNew(t, f, text, "y")
	want := st.World.Clone()
	want.CreateProject()
	want.LinkBilling(homeBilling)
	stopped(t, f, r, "Stopped before creating anything in the project.", want)
	if line := "API " + defaultAPIs + ": " + termsRefusal.says; !r.said(line) || r.slept() != retrySlowWaits {
		t.Errorf("waited %q; want %q:\n%s", r.slept(), line, r.Stdout)
	}
	finished(t, tb, f, runNew(t, f, text, "y"), tb.dev, expectNew(t, st.World, tb.inst, tb.dev, homeBilling))
}
