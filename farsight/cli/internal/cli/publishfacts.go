package cli

import (
	"fmt"

	"github.com/sofmon/farcast/concourse/lease"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/technocore/kernel"
)

// The facts of `farcast publish` as a plan shows them.

func publicRouteLines(f plan.PublicRouteFact) []string {
	at := terminalText(f.Namespace) + "/" + terminalText(f.Application)
	host := terminalText(f.Hostname)
	first := fmt.Sprintf("public route: %s %s, which leads to %s", terminalText(f.Action), host, at)
	restarts := "  the application restarts"
	of := "is"
	switch f.Action {
	case plan.PublicOpen:
		first = fmt.Sprintf("public route: open %s to everybody on the internet; it leads to %s", host, at)
		restarts += " once, because the app's door goes into its Pod"
	case plan.PublicClose:
		first = fmt.Sprintf("public route: close %s, which leads to %s", host, at)
		restarts += " once, because the app's door leaves its Pod"
		of = "was"
	}
	if !f.Restarts {
		restarts = "  the application does not restart"
	}
	repository := "this machine cannot tell which repository runs there"
	if f.Repository != "" {
		repository = "deployed from " + terminalText(f.Repository)
	}
	only := "the application has other public hostnames"
	switch {
	case f.OnlyOfInstance:
		only = "it " + of + " the only public hostname of the instance"
	case f.OnlyOfApplication:
		only = "it " + of + " the only public hostname of the application, and the instance has others"
	}
	runs := "it runs " + terminalText(f.Image)
	if f.Image == "" {
		runs = "what runs there now is not known"
	}
	return []string{
		first,
		fmt.Sprintf("  %s, %s (origin %s)", runs, repository, terminalText(f.Origin)),
		restarts + "; " + only,
	}
}

func publicBudgetLines(f plan.PublicBudgetFact) []string {
	first := fmt.Sprintf("public budget: %s a month for what visitors download, at most %d megabits a second for all of them together",
		money("USD", f.AfterCents), f.AfterMbps)
	was := fmt.Sprintf("  before: %s a month and %d megabits a second", money("USD", f.BeforeCents), f.BeforeMbps)
	if f.BeforeCents == 0 && f.BeforeMbps == 0 {
		was = "  before: none"
	}
	limit := "  TechnoCore's cost limit is USD " + terminalText(f.Limit) + " a month; "
	if f.Fits {
		limit += "everything standing and this budget stay within 90% of it"
	} else {
		limit += "the budget does not go up, so nothing was added up against it"
	}
	return []string{first, was, limit, "  " + publicStateText(f.State, f.Reason)}
}

// publicStateText is how the site stands, in TechnoCore's words for why it is
// closed. On a closed site only the command that raises the budget has this
// fact.
func publicStateText(state, reason string) string {
	const again = ". This command asks TechnoCore to open it again"
	switch {
	case state == "":
		return "nothing is public now"
	case state == string(lease.Open):
		return "the site is open"
	case state == string(lease.Resting):
		return "the site rests until midnight UTC, because the day's part of the budget is used"
	case state == string(lease.Closed) && reason != "":
		return "the site is closed: " + terminalText(kernel.StopReasonText(reason)) + " (" + terminalText(reason) + ")" + again
	case state == string(lease.Closed):
		return "the site is closed" + again
	}
	return "the site is " + terminalText(state)
}

func certificateAuthorityLines(f plan.CertificateAuthorityFact) []string {
	first := "certificate authority: " + terminalText(f.Name) + ", whose certificates every browser accepts"
	if !f.Browsers {
		first = "certificate authority: " + terminalText(f.Name) + ", which is for tests: no browser accepts its certificates"
	}
	address := terminalText(f.Address)
	account := "  the instance's account there: " + terminalText(f.Account)
	switch f.Account {
	case plan.AccountOpened:
		account = "  the instance gets an account there (opened)"
	case plan.AccountKept:
		account = "  the instance's account there stays (kept): " + address
	case plan.AccountReplaced:
		account = "  the instance gets a new account there (replaced), and farcast then closes the one it has: " + address
	case plan.AccountLeft:
		account = "  the instance gets a new account there (replaced_not_closed). The one it has stays open, because this machine does not have its key: " +
			address + ". Only the CAA record then keeps it from getting certificates"
	}
	lines := []string{first, account}
	if f.Terms != "" {
		lines = append(lines, "  a new account accepts this agreement: "+terminalText(f.Terms))
	}
	return lines
}

func dnsRecordLine(f plan.DNSRecordFact) string {
	what := "DNS record that has to be there, and that you set"
	if f.Remove {
		what = "DNS record that you should remove"
	}
	return fmt.Sprintf("%s: %s %s %s", what, terminalText(f.Name), terminalText(f.Record), terminalText(f.Value))
}
