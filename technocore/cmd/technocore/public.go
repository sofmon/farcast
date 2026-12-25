package main

import (
	"context"
	"errors"
	"log/slog"
	"slices"

	"github.com/sofmon/farcast/technocore/kernel"
	"github.com/sofmon/farcast/technocore/tier"
)

// publicSeen is what the log said last about the public side and the bill, so
// that a state that stays the same is one line and not one every 30 seconds.
type publicSeen struct {
	confirmationsErr string
	state, reason    string
	problems         []string
	carrier          kernel.CarrierState
	overButServing   bool
	leftRunning      bool
}

// run looks at the instance until ctx ends. Before it begins it gives the kernel
// what it needs for the public side (ADR 0026 decision 10): where the route
// record is, and how the checkpoint is written before a grant. On an instance
// that publishes nothing that is one ConfigMap which is not there.
func (s *supervisor) run(ctx context.Context, records kernel.RecordReader) error {
	s.reconciler.Public = &kernel.PublicSide{Records: records, Save: s.saveForPublic}
	return s.reconciler.Run(ctx, s.observe)
}

// saveForPublic writes the checkpoint before a grant leaves the kernel
// (ADR 0026 decision 10).
func (s *supervisor) saveForPublic(ctx context.Context) error {
	if !s.saveLedger(ctx) {
		return errors.New("the checkpoint was not written") // saveLedger logged why
	}
	return nil
}

// observePublic logs what changed on the public side, and stops it when it has
// to stop. It stops no application.
func (s *supervisor) observePublic(ctx context.Context, rep kernel.Report) {
	seen := &s.public
	if rep.ConfirmationsErr != seen.confirmationsErr {
		if rep.ConfirmationsErr != "" {
			s.log.Warn("the provider's figures are not all in use", "why", rep.ConfirmationsErr)
		}
		seen.confirmationsErr = rep.ConfirmationsErr
	}
	if rep.PublicCarrier != seen.carrier {
		switch rep.PublicCarrier {
		case kernel.CarrierUnobserved:
			s.log.Warn("could not read the Service of the visitors' entrance; its load balancer is billed as present", "err", rep.PublicCarrierErr)
		case kernel.CarrierLoadBalancer, kernel.CarrierInternal:
			s.log.Info("public carrier", "state", string(rep.PublicCarrier))
		}
		seen.carrier = rep.PublicCarrier
	}

	over := rep.Assessment.Level.Acts() && !rep.AppsAssessment.Level.Acts()
	if over && !seen.overButServing {
		s.log.Warn("spending is over the limit because of public traffic: data strangers sent to the public address, or answers beyond the month's budget; no application is stopped for that",
			"spent", round(rep.Assessment.Total), "counts_for_applications", round(rep.AppsAssessment.Total),
			"limit", round(rep.Assessment.Limit), "remaining_lever", kernel.LeverText(kernel.LeverPublicCarrier))
	}
	seen.overButServing = over

	if o := rep.Public; o != nil {
		if o.State != seen.state || o.Reason != seen.reason {
			level := slog.LevelInfo
			if o.Reason != "" {
				level = slog.LevelWarn
			}
			s.log.Log(ctx, level, "the public side changed", "state", o.State, "why", kernel.StopReasonText(o.Reason),
				"month_spent", round(o.MonthUSD), "month_budget", round(o.BudgetUSD), "day_spent", round(o.DayUSD),
				"sent_bytes", o.StopSentBytes, "allowed_bytes", o.StopAllowedBytes)
			seen.state, seen.reason = o.State, o.Reason
		}
		if !slices.Equal(o.Problems, seen.problems) {
			for _, p := range o.Problems {
				s.log.Warn("the public side", "problem", p)
			}
			seen.problems = o.Problems
		}
	}
	if rep.PublicChanged {
		s.unsaved = true
	}

	if s.reconciler.PublicMustStop(rep) {
		s.stopPublic(ctx, rep)
	} else {
		seen.leftRunning = false
	}
}

// stopPublic scales the public side to zero. Without --enforce it only says so.
// The site is closed all the same, because it gets no lease.
func (s *supervisor) stopPublic(ctx context.Context, rep kernel.Report) {
	if !slices.ContainsFunc(rep.Targets, func(t kernel.Target) bool { return t.Tier == tier.Public && t.Replicas > 0 }) {
		return
	}
	if !s.enforce {
		if !s.public.leftRunning {
			s.log.Warn("the public side must stop but enforcement is off; its workloads were left running, without a lease")
		}
		s.public.leftRunning = true
		return
	}
	res, err := s.reconciler.StopPublic(ctx, rep, rep.At)
	if err != nil {
		s.log.Error("stopping the public side failed", "err", err)
		return
	}
	s.logFailedStops(res)
	for _, t := range res.Stopped {
		s.log.Warn("stopped the public side", "namespace", t.Namespace, "name", t.Name)
	}
	if res.Recorded {
		s.unsaved = true
	}
}

func (s *supervisor) logFailedStops(res kernel.ShutdownResult) {
	for _, f := range res.Failed {
		s.log.Error("could not stop a workload", "namespace", f.Target.Namespace, "name", f.Target.Name, "err", f.Err)
	}
}
