package cli

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/sofmon/farcast/concourse/lease"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/technocore/kernel"
)

// How the public side stands at the end of a command that opened something.
// TechnoCore says it. The Deployment alone would not: the visitors' entrance
// calls itself ready after a while also when nobody gave it a lease.

// siteState is that, in a command's result.
type siteState struct {
	// State is TechnoCore's word: "open", "resting" until OpensAt, or "closed"
	// for Reason. It is "unknown" when TechnoCore had not said anything in time.
	State   string `json:"state"`
	Reason  string `json:"reason,omitempty"`
	OpensAt string `json:"opens_at,omitempty"`
}

// servedWait is how long a command waits until visitors can be let in: the
// entrance starts, TechnoCore sees it and gives it a lease. A first guess.
const servedWait = 8 * time.Minute

const (
	msgStateNobody = "%s, and nobody is served yet after %d minutes%s. 'farcast publish check %s' says how it goes on"
	msgStateShut   = "%s, but TechnoCore keeps the public side closed (%s). %s"
	msgStateClosed = "TechnoCore keeps the public side of the instance closed (%s), so nothing was started"
	msgStateNoLook = "TechnoCore has not looked at the route record after %d minutes, so nothing was started. 'farcast world %s' shows whether it runs"
)

// ends waits until TechnoCore says how the site stands with the record that this
// command wrote. wrong is what is not as it should be, after what is.
func (c *closing) ends(ctx context.Context, what string) (state siteState, wrong error) {
	state.State = "unknown"
	var last *kernel.PublicObservation
	done, err := c.until(ctx, servedWait, func() bool {
		g, err := readGuard(ctx, c.cl, c.now())
		if err != nil || !g.found || g.unread != nil || g.cp.Observed.Public == nil {
			return false
		}
		p := g.cp.Observed.Public
		if p.Revision < c.record.Revision {
			return false
		}
		last = p
		return p.State == string(lease.Closed) || p.State == string(lease.Resting) ||
			p.State == string(lease.Open) && p.Leased > 0 && p.EntranceRevision >= uint64(c.record.Revision)
	})
	switch {
	case err != nil:
		return state, err
	case !done:
		return state, withKind(kindTimeout, fmt.Errorf(msgStateNobody, what, minutes(servedWait), saidProblems(last), c.meta.Name))
	}
	state.State, state.Reason = last.State, last.Reason
	switch state.State {
	case string(lease.Resting):
		state.OpensAt = plan.Time(nextDay(c.now()))
	case string(lease.Closed):
		wrong = withKind(kindClusterRejected, fmt.Errorf(msgStateShut, what, terminalText(kernel.StopReasonText(state.Reason)), reopening(c.meta.Name, state.Reason)))
	}
	return state, wrong
}

// saidProblems are TechnoCore's own problems with the public side, as the end of
// a sentence.
func saidProblems(p *kernel.PublicObservation) string {
	if p == nil || len(p.Problems) == 0 {
		return ""
	}
	lines := slices.Clone(p.Problems)
	for i := range lines {
		lines[i] = terminalText(lines[i])
	}
	return ". TechnoCore says: " + strings.Join(lines, " ")
}

// weighed waits until TechnoCore has seen the budget that this command wrote. It
// opens a closed site at that same look or not at all, and then this is an error.
func (c *closing) weighed(ctx context.Context, interval time.Duration) error {
	var state lease.State
	var reason string
	wait := interval + time.Minute
	seen, err := c.until(ctx, wait, func() bool {
		g, err := readGuard(ctx, c.cl, c.now())
		if err != nil || g.unread != nil || g.cp.Public == nil || g.cp.Public.Raised < c.record.Budget.Raised {
			return false
		}
		state, reason = g.site()
		return true
	})
	switch {
	case err != nil:
		return err
	case !seen:
		return withKind(kindTimeout, fmt.Errorf(msgStateNoLook, minutes(wait), c.meta.Name))
	case state == lease.Closed:
		return withKind(kindClusterRejected, fmt.Errorf(msgStateClosed, terminalText(kernel.StopReasonText(reason))))
	}
	return nil
}

// nextDay is the next midnight UTC, when a new day's part of the budget begins.
func nextDay(now time.Time) time.Time {
	return now.UTC().Truncate(24 * time.Hour).Add(24 * time.Hour)
}
