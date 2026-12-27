package cli

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/sofmon/farcast/concourse/deploy"
	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/technocore/kernel"
	"github.com/sofmon/farcast/technocore/pricing"
)

// What the public side of an instance costs standing still, and whether it
// stays within the cost limit together with everything else (ADR 0026
// decision 10).

// The public parts' words for their lines.
const (
	floorEntrance   = "entrance"
	floorRenewer    = "renewer"
	floorPublicData = "public data"
)

// publicFloor is what the public side adds to the instance, whatever it
// publishes. The entrance's load balancer is no line of it: the provider's price
// for one covers the tunnel's and this one, and TechnoCore counts them once too.
func publicFloor() instanceFloor {
	var f instanceFloor
	f.add(floorEntrance, pricing.PodMonthlyUSD(
		deploy.EntranceRequestCPUMilli+deploy.MeterRequestCPUMilli, deploy.EntranceRequestMemMiB+deploy.MeterRequestMemMiB),
		"the visitors' entrance and its separate meter, one replica")
	f.add(floorRenewer, pricing.PodMonthlyUSD(deploy.RenewerRequestCPUMilli, deploy.RenewerRequestMemMiB),
		"the certificate renewer, one replica")
	return f
}

// publicShare is the part of the limit that everything standing and the public
// budget may come to together. TechnoCore closes the site when the spending
// reaches it. A budget that does not fit in it could never be used up.
const publicShare = 0.9

// publicSum is that addition. It is made in USD and not rounded.
type publicSum struct {
	standing    instanceFloor // everything but the budget
	budgetCents int64
	limit       float64 // the one that TechnoCore enforces, USD a month
}

// sumSlack is far below a cent. It takes the place of the last digits that two
// ways of adding the same amounts do not share.
const sumSlack = 1e-9

func (s publicSum) total() float64 { return s.standing.Total + float64(s.budgetCents)/100 }

// fits reports whether the sum stays within publicShare of the limit. Exactly
// that much is allowed.
func (s publicSum) fits() bool { return s.total() <= s.limit*publicShare+sumSlack }

// smallestLimit is the lowest limit in whole cents that is enough for the sum.
func (s publicSum) smallestLimit() float64 {
	return math.Ceil((s.total()/publicShare-sumSlack/2)*100) / 100
}

// largestBudget is the highest budget in cents that fits below the limit, and 0
// when none does.
func (s publicSum) largestBudget() int64 {
	return max(0, int64(math.Floor((s.limit*publicShare-s.standing.Total+sumSlack/2)*100)))
}

// parts are the lines of the sum, the budget among them.
func (s publicSum) parts() instanceFloor {
	f := instanceFloor{Items: slices.Clone(s.standing.Items), Total: s.standing.Total, Metered: s.standing.Metered}
	f.add(floorPublicData, float64(s.budgetCents)/100, "the month's budget for public traffic")
	return f
}

const msgSeenSum = "the instance costs about %s a month standing still with its public side, and %s with the whole budget, of a limit of %s"

// said is the sum as a question shows it.
func (s publicSum) said() []string {
	var parts strings.Builder
	s.parts().print(&parts, costCurrency)
	return append([]string{fmt.Sprintf(msgSeenSum, usdText(s.standing.Total), usdText(s.total()), usdText(s.limit))},
		strings.Split(strings.TrimRight(parts.String(), "\n"), "\n")...)
}

// standingReader is what standingWithPublic reads: which namespaces there are,
// and what runs in them.
type standingReader interface {
	lister
	Namespaces(context.Context) ([]string, error)
}

// standingWithPublic is what the instance costs standing still with a public
// side: every part that an instance can have, also one that it does not have
// yet, the public parts, and every application.
//
// deployed is the application that the command deploys anew, as
// <namespace>/<application>. It is counted at the size that farcast gives it,
// with the app's door. It is "" for a command that deploys none.
//
// A namespace that the cluster does not have costs nothing. The machine that
// deployed into it still names it, because nothing takes it out of the record.
func standingWithPublic(ctx context.Context, rd standingReader, meta *config.InstanceMetadata, namespaces []string, deployed string, as kube.Identity) (instanceFloor, error) {
	f := floorFull(meta)
	for _, it := range publicFloor().Items {
		f.add(it.Name, it.MonthlyUSD, it.Why)
	}
	if deployed != "" {
		f.add(deployed, appMonthlyUSD(true), "this application, with the app's door")
	}
	present, err := existingNamespaces(ctx, rd)
	if err != nil {
		return instanceFloor{}, planRead(as, err, meta)
	}
	there, _ := partitionByExistence(present, namespaces)
	for _, ns := range there {
		listed, err := rd.Workloads(ctx, ns)
		if err != nil {
			err = fmt.Errorf("list the workloads in %q: %w", ns, err)
			if as == kube.Reader {
				err = &readerPhaseError{namespaceRefused(err, meta.Name, ns, meta)}
			}
			return instanceFloor{}, err
		}
		for _, w := range listed {
			at := w.Namespace + "/" + w.Name
			if at == deployed && w.Kind == "Deployment" {
				continue
			}
			why := plural(w.Desired, "replica", "replicas")
			if w.Desired <= 0 {
				// It may be started again tomorrow, and nobody asks then
				// whether the budget still fits.
				w.Desired, why = 1, "stopped, counted as one replica"
			}
			usd, whole := workloadMonthlyUSD(w)
			if !whole {
				return instanceFloor{}, fmt.Errorf("%s does not say how much processor and memory it asks for, "+
					"so nobody can tell whether the budget fits below the cost limit", at)
			}
			f.add(at, usd, why)
		}
	}
	return f, nil
}

// meteredWith are the namespaces whose applications count toward the instance's
// cost: those that TechnoCore meters, by its own arguments and by the list that
// it reads (listed), and those that this machine knows. FarCast's own is not
// among them, because the floor has its parts.
func meteredWith(meta *config.InstanceMetadata, kernelArgs, listed []string) []string {
	all := slices.Clone(listed)
	if meta.Kernel != nil {
		all = append(all, meta.Kernel.Namespaces...)
	}
	for ns := range meta.Deployments {
		all = append(all, ns)
	}
	for ns := range strings.SplitSeq(argValue(kernelArgs, "namespaces"), ",") {
		all = append(all, strings.TrimSpace(ns))
	}
	slices.Sort(all)
	return slices.DeleteFunc(slices.Compact(all), func(ns string) bool { return ns == "" || ns == routes.Namespace })
}

// kernelNamespaces is the list that TechnoCore reads at each look.
func kernelNamespaces(ctx context.Context, rd configMapReader) ([]string, error) {
	raw, found, err := rd.ConfigMapValue(ctx, kernel.DefaultCheckpointNamespace, kernel.DefaultNamespacesName, kernel.NamespacesKey())
	if err != nil {
		if found {
			return nil, nil // the object without the entry: nothing asked for, as the kernel reads it
		}
		return nil, err
	}
	return kernel.ParseNamespaces(raw)
}
