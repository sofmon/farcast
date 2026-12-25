package cli

import (
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
)

// install --abandon's plan (the install wizard's W4,
// docs/design/install-wizard-design.md §5.7): the teardown block, whole, or
// why there is none, and what is erased from this machine. runAbandon
// computes it from what it has just read, through the handle it holds, and
// prints the block out of that same result, so the block --confirm prints is
// the one its digest covers, byte for byte.

// msgAbandonPlanProject is the plan's notice where the setup makes the
// project, which msgAbandonProject says beside the block. Under --confirm it
// is not said again on stderr: the result says it.
const msgAbandonPlanProject = "the setup makes its own project, and no block removes it: it stays, linked to billing if the setup linked it, " +
	"until you shut it down in the console, after you paste the block (IAM and admin, Settings, Shut down), which deletes it and everything in it after about 30 days"

// abandonNow is the abandon plan's clock. It is a variable so that the
// package's vectors do not change with the time they are made at.
var abandonNow = time.Now

// abandonPlan is the plan of name's abandon: p its pending.yaml, nil where
// that is gone; res the result the abandon would print; and erases what it
// erases (abandonErases). Its target is the entry's, with the name of the
// cluster its install would have made, and empty where pending.yaml is gone:
// a zero time would read as a time the entry gave (begunAt). It has no
// identity_route fact, because an abandon opens no writer.
func abandonPlan(name string, p *config.Pending, res installAbandonResult, erases []string) plan.Bound {
	b := plan.Bound{
		Protocol: plan.Protocol, FarCast: planStamp(), Command: installPlanCommand, Instance: name,
		Options:         []plan.Option{{Flag: "abandon", Value: "true"}},
		ClusterIdentity: "none",
	}
	teardown := plan.TeardownFact{Type: plan.TypeTeardown, Partial: res.Partial, None: res.NoTeardown}
	erase := plan.EraseFact{Type: plan.TypeErase, Items: erases}
	if res.Teardown != nil {
		teardown.SHA256, teardown.Block = res.Teardown.SHA256, res.Teardown.Block
	}
	if p != nil {
		b.Target = plan.Target{Provider: p.Provider, Project: p.Project, Region: p.Region, Cluster: clusterPrefix + p.Name, CreatedAt: begunAt(p.CreatedAt)}
		teardown.ProjectOrigin, erase.State = projectOriginOf(p), string(p.State)
	}
	b.Facts = []plan.Fact{teardown, erase}
	if res.Teardown != nil && res.Teardown.ownProject {
		b.Facts = append(b.Facts, noticeFact(msgAbandonPlanProject))
	}
	return b
}
