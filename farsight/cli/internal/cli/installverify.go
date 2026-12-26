package cli

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
)

// install --verify-only (docs/design/install-wizard-design.md §5.5): a
// pending install's setup verified at Google, and nothing after it. It is
// the resume's own verification (verifyAnswered) with the cost question and
// the hand-off left to a later run, so that the FarSight app can say that
// Google took the setup before it asks what the instance may cost. It asks
// nothing, creates nothing and gives no consent: opening the writer's
// enrolling key to verify it is the enrolment itself (ADR 0024 D2), which
// devicekey allows only until the verification is recorded.

const (
	msgVerifyNeedsLine = "instance %q's setup line has not come back yet, so there is nothing to verify; nothing was sent: " +
		"run it again with --coordinates and the line the block printed"
	// msgVerifyKeyRoute is a pending install on fallback 3, whose writer is
	// a key Google made and not a certificate to verify.
	msgVerifyKeyRoute = "instance %q's pending install takes its writer from a Google-made key, which --verify-only does not verify; nothing was sent: " +
		"'farcast install --name %s --coordinates <line>' goes on with it"
	msgVerifiedNotPrinted = "instance %q's setup is verified, and that could not be written to standard output: " +
		"'farcast install --name %s --verify-only' says it again"

	msgVerifiedNow    = "✓ instance %q's setup is verified"
	msgVerifiedBefore = "✓ instance %q's setup was verified before; nothing was sent"
	msgVerifiedNext   = "  Nothing is created yet. Next: 'farcast install --name %s' at a terminal shows the whole FarCast and what it costs, and asks; without one, --plan and --confirm"
)

// verifySetup is --verify-only on p, a pending install: with --coordinates
// its answer first, which is the block's line and never a bare number
// (setupWant.lineOnly), or else the number a line gave in an earlier run.
// An entry already verified sends nothing, whatever it is given: its answer
// is still held to the number it was verified with, and its enrolment
// windows are closed again, in case the run that verified it ended between
// the two.
func (c *installCommand) verifySetup(ctx context.Context, env *Env, p *config.Pending) error {
	name := p.Name
	switch p.Route {
	case config.RouteCertificate:
	case config.RouteGoogleMadeKey:
		return withKind(kindInstallState, fmt.Errorf(msgVerifyKeyRoute, name, name))
	default:
		return withKind(kindInstallState, fmt.Errorf(msgPendingRouteNotResumed, name, p.Route, name))
	}
	number := p.ProjectNumber
	switch {
	case c.hasCoordinates():
		var err error
		if number, err = c.checkCoordinates(ctx, env, wantOfPending(p).lineOnly()); err != nil {
			return err
		}
	case p.State == config.PendingKeysMade:
		// A setup that was never shown is that, before it lacks a line.
		if _, err := wholeRoles(env.ConfigDir, name); err != nil {
			return err
		}
		fallthrough
	case p.State == config.PendingSetupShown:
		return withKind(kindInstallState, fmt.Errorf(msgVerifyNeedsLine, name))
	}
	doc := installVerified{installDocument: installDocumentOf(installVerifiedKind), Name: name, State: config.PendingVerified}
	if p.State == config.PendingVerified {
		store, err := openStoreOf(env.ConfigDir, name)
		if err != nil {
			return err
		}
		if err := closeEnrolment(name, store); err != nil {
			return err
		}
	} else {
		// Said with or without a terminal: the wait can be minutes, and a
		// line on stdin leaves none. The document says how it ended.
		_, v, err := verifyAnswered(ctx, env, env.Printer.Mode == output.ModeHuman, false, p, number)
		if err != nil {
			return err
		}
		doc.Settled = &verifiedSettled{TokensSeconds: wholeSeconds(v.tokens), ReadBackSeconds: wholeSeconds(v.readBack)}
	}
	if err := env.Printer.Print(doc); err != nil {
		return fmt.Errorf(msgVerifiedNotPrinted, name, name)
	}
	return nil
}

// installVerified is --verify-only's document. It names no ID and not the
// project's number.
type installVerified struct {
	installDocument
	Name string `json:"name"`
	// State is the pending entry's, always verified: any other is an error.
	State config.PendingState `json:"state"`
	// Settled is left out where the entry was verified by an earlier run,
	// which kept no times.
	Settled *verifiedSettled `json:"settled,omitempty"`
}

// verifiedSettled is how long after this run began to verify Google took
// both roles' tokens, and both providers read back (enrolmentVerified).
type verifiedSettled struct {
	TokensSeconds   int `json:"tokens_seconds"`
	ReadBackSeconds int `json:"read_back_seconds"`
}

// wholeSeconds is d to the nearest second.
func wholeSeconds(d time.Duration) int { return int(d.Round(time.Second) / time.Second) }

func (v installVerified) Human(w io.Writer) error {
	if v.Settled == nil {
		fprintf(w, msgVerifiedBefore+"\n", v.Name)
	} else {
		fprintf(w, msgVerifiedNow+"\n", v.Name)
		fprintf(w, "  keys:        both taken after %s\n", time.Duration(v.Settled.TokensSeconds)*time.Second)
		fprintf(w, "  providers:   both read back after %s\n", time.Duration(v.Settled.ReadBackSeconds)*time.Second)
	}
	fprintf(w, msgVerifiedNext+"\n", v.Name)
	return nil
}
