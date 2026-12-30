package cli

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sofmon/farcast/concourse/deploy"
	"github.com/sofmon/farcast/concourse/lease"
	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/farsight/cli/internal/cluster"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/planck/translate"
	"github.com/sofmon/farcast/technocore/kernel"
	tkube "github.com/sofmon/farcast/technocore/kube"
)

// How 'farcast redeploy' starts everything public anew
// (docs/design/concourse-p310-design.md, "redeploy", the order of the writes).

const (
	// keysWait is how long the command waits for TechnoCore each time that it
	// needs its answer. TechnoCore writes down how it stands at least every five
	// minutes and a half, and Kubernetes may take two to bring a Pod its new files.
	// So one that writes nothing in this time does not look any more.
	keysWait = 6 * time.Minute
	// statusWait is how long the old certificate renewer has to write down what
	// it knows.
	statusWait = 2 * time.Minute
	// entranceWait is how long the visitors' entrance may take to start. The one
	// that goes gives its visitors time to finish. A first guess. It is less than
	// the ten minutes in one day after which TechnoCore closes a site for a meter
	// that does not answer.
	entranceWait = 8 * time.Minute
	// putBackWait is how long the old one may take to be alone again. Its copy
	// runs, so Kubernetes has nothing to start.
	putBackWait = 2 * time.Minute
	// lastRead is how long the last look at TechnoCore may take, from which the
	// command says how it stands.
	lastRead = 10 * time.Second
	// leaseEnds is how long the visitors' entrance may serve after TechnoCore has
	// last looked at the instance.
	leaseEnds = 5 * time.Minute
)

const (
	msgAnewStatus = "waiting until the certificate renewer has written down which certificates it still has to revoke (up to %d minutes)"
	msgAnewForgot = "the certificate renewer has not written down in time which certificates it still had to revoke. " +
		"Certificates of hostnames that were closed before may stay good until they end"
	msgAnewNoAccount = "the Secret %s/%s with the instance's account at the certificate authority is not there, so a new certificate renewer cannot start. " +
		"Run 'farcast publish rekey %s --account', and then run the same command again"
	msgAnewRenewer = "the new certificate renewer did not start: %w. No certificate is renewed until it runs. 'farcast logs %s %s --namespace %s' shows what it writes"
	msgAnewApp     = "%s restarts with the new door (up to %d minutes)"
	msgAnewAppLate = "%w. Its old copy goes on serving visitors, and its new one costs money beside it. Kubernetes may still finish that, and the next 'farcast run' or 'farcast redeploy' ends it"
	msgAnewAppRun  = "%s was deployed by somebody else at the same moment, and it has the old door. 'farcast redeploy' gives it the new one"
	msgAnewUnseen  = "waiting until TechnoCore has seen the change (up to %d minutes)"
	msgAnewNoLook  = "TechnoCore has not seen the change after %d minutes%s. No new keys were made. " + msgAnewNoLease +
		"Run the same command again when 'farcast world %s' shows that TechnoCore looks at the instance. " + msgAnewBring
	msgAnewNotTaken = "TechnoCore looks at the instance, and has not taken the change over after %d minutes%s. No new keys were made. " + msgAnewNoLease +
		"'farcast publish check %s' says what is in its way. Run the same command again after that"
	msgAnewKeys = "waiting until TechnoCore works with the new keys (up to %d minutes)"

	msgAnewNoLease = "The visitors' entrance serves only as long as TechnoCore goes on allowing it, so visitors probably cannot come in now. "
	msgAnewBring   = "'farcast kernel deploy %s' brings back a TechnoCore that is not there"

	// After the keys are written, the old entrance lives on what TechnoCore still
	// remembers.
	msgAnewOldGoesOn = "The old visitors' entrance goes on with the old keys. Run the same command again, and do not restart TechnoCore before that"
	msgAnewNobodyIn  = "Visitors cannot come in now. Run the same command again"
	msgAnewUnreached = "At its last look TechnoCore did not let the old visitors' entrance go on, so visitors probably cannot come in now. Run the same command again"
	// msgAnewUnread is a wait for TechnoCore in which this machine lost the
	// cluster. That says nothing about TechnoCore.
	msgAnewUnread  = "nobody knows how TechnoCore stands: %w. "
	msgAnewNoKeys  = "No new keys were made. Run the same command again when the cluster answers"
	msgAnewHasKeys = "TechnoCore may have the new keys already. Run the same command again when the cluster answers, and do not restart TechnoCore before that"
	msgAnewOldKeys = "TechnoCore looks at the instance, and does not work with the new keys after %d minutes%s. %s"
	msgAnewAway    = "TechnoCore does not look at the instance any more. " + msgAnewNoLease + "Once it looks again, it may know only the new keys, and the old visitors' entrance does not have them. " +
		"So run the same command again as soon as 'farcast world %s' shows that it looks. " + msgAnewBring
	msgAnewNever = "TechnoCore had no keys for the visitors' entrance, and does not work with the new ones after %d minutes%s. Visitors cannot come in until it does. Run the same command again"

	msgAnewEntrance = "the visitors' entrance is replaced (up to %d minutes)"
	msgAnewNotReady = "the new visitors' entrance did not start: %w. %s"
	msgAnewUnsure   = "nobody knows whether %s has started: %w. 'farcast publish check %s' says how it stands. Then run the same command again"
	msgAnewPutBack  = "The old one was put back, and goes on with the old keys. Do not restart TechnoCore before you run the same command again. "
	msgAnewStays    = "The old one goes on, but it is not sure that the new one is gone (%v). Run the same command again. "
	msgAnewNotBack  = "The old one was not put back (%v), and the new one is still there. Run the same command again. "
	msgAnewNoOld    = "no copy of the old one was ready"
	msgAnewNoBetter = "visitors could not come in with it either"
	msgAnewSilence  = "TechnoCore closes the site when a copy has not answered for ten minutes in one day"
	msgAnewSilent   = ". At its last look it had counted %d of them"
	msgAnewShut     = "TechnoCore has closed the site meanwhile (%s). The old one was put back without a copy. %s. " +
		"Run 'farcast redeploy' again only when visitors can come in, because before that it takes the old one away again"
	msgAnewShutStays = "TechnoCore has closed the site meanwhile (%s), and the old one was not put back (%v). %s"
	msgAnewShutNext  = "Opening the site now would start the new one. So first run 'farcast redeploy %s' with a farcast whose visitors' entrance starts, for example the one from before. After that: %s"
	msgAnewShutEarly = "TechnoCore has closed the site (%s) before the new visitors' entrance had started, so nobody knows whether it starts. %s. " +
		"If visitors cannot come in after that, run 'farcast redeploy %s' with the farcast from before"
	msgAnewOldOpens  = "'farcast publish budget %s <USD a month>' opens the site again with the old one"
	msgAnewQuiet     = "it did not answer TechnoCore"
	msgAnewNobody    = "the new visitors' entrance runs, and TechnoCore has not let everybody in after %d minutes%s. 'farcast publish check %s' says how it goes on"
	msgAnewRuns      = "the new visitors' entrance runs, and " + msgAnewUnread + "'farcast publish check %s' says how it goes on"
	msgAnewAddress   = "the load balancer for visitors has the address %s, and not the reserved one, %s, to which the hostnames lead. " + msgAnewReserved
	msgAnewNoAddress = "the load balancer for visitors has no address after %d minutes, and the hostnames lead to the reserved one, %s. " + msgAnewReserved
	msgAnewReserved  = "So visitors cannot come in. Nothing was closed. The project's list of addresses in the console shows the reserved one. " +
		"If something else uses it, free it there, and run the same command again. No DNS record has to change then. " +
		"If it is not in the list any more, the hostnames need another one: run 'farcast publish rm %s --everything', and then open them again with 'farcast publish add'"
	msgAnewStopped = "it has no copy. 'farcast publish budget %s <USD a month>' starts it"
)

// publicRun starts everything public anew. Each write is made only while the
// route record is still the one that this command wrote. What it does can be done
// again after a stop at any place.
type publicRun struct {
	work   *publicWork
	c      *closing // the record as this command wrote it, the waits, and what failed
	images struct{ door, entrance, renewer string }

	old     oldEntrance // the copy that serves until the new one does
	serves  bool        // TechnoCore let it serve before there were new keys
	unread  error       // why TechnoCore's last look could not be read
	keys    string      // the fingerprint of the new ones
	done    []string
	state   siteState
	stopped string // what brings visitors back when they cannot come in
}

// run does all of it. What fails before the keys does not keep the rest from
// being done, unless somebody else changed the route record or the command was
// stopped.
func (r *publicRun) run(ctx context.Context) error {
	c := r.c
	r.state.State = "unknown"
	next, err := r.work.record.Next(routes.Replace(r.images.door))
	if err != nil {
		return err
	}
	if err := c.writeRecord(ctx, next, r.work.version); err != nil {
		return err
	}
	steps := []func(context.Context) error{r.statusAgain, r.wayOut, r.renewer}
	for _, a := range r.work.apps {
		if a.skip == nil {
			steps = append(steps, func(ctx context.Context) error { return r.application(ctx, a.at) })
		}
	}
	for _, step := range steps {
		err := step(ctx)
		if err == nil {
			err = ctx.Err() // stopped right after the step
		}
		if ctx.Err() != nil || errors.Is(err, errRecordMoved) {
			return errors.Join(append(c.failed, err)...)
		}
		c.fail(err)
	}
	if err = r.keysAnew(ctx); err == nil {
		err = r.entrance(ctx)
	}
	return errors.Join(append(c.failed, err)...)
}

// statusAgain makes the renewer's record again when it is gone. The renewer that
// runs knows which certificates it has to revoke, and the next one knows only
// what stands there. So this one gets the time to write it down, also when an
// earlier run has made the record.
func (r *publicRun) statusAgain(ctx context.Context) (err error) {
	c := r.c
	knows := func() bool {
		d, there, err := lookAtCertificates(ctx, c.cl)
		return err == nil && there && !d.Looked.IsZero()
	}
	if knows() {
		return nil
	}
	written := false
	defer func() {
		if !written && ctx.Err() == nil {
			c.say(msgAnewForgot)
		}
	}()
	if _, err := c.makeStatus(ctx); err != nil {
		return err
	}
	st, err := c.cl.DeploymentState(ctx, routes.Namespace, deploy.Renewer)
	if err != nil {
		return fmt.Errorf("read the certificate renewer: %w", err)
	}
	if !wantsCopy(st) {
		written = true // nobody is there who could know more
		return nil
	}
	c.say(msgAnewStatus, minutes(statusWait))
	written, err = c.until(ctx, statusWait, knows)
	return err
}

func (r *publicRun) wayOut(ctx context.Context) error {
	credential, err := madeCredential()
	if err != nil {
		return err
	}
	return r.c.openWayOut(ctx, credential, r.work.to)
}

// renewer starts the certificate renewer anew, with one copy also when it had
// none. Without its account a new one could not start, so one that runs stays: it
// may still have the account in its memory.
func (r *publicRun) renewer(ctx context.Context) error {
	c := r.c
	_, err := c.cl.GetMeta(ctx, secretKind, routes.Namespace, deploy.AccountSecret)
	noAccount := errors.Is(err, tkube.ErrNotFound)
	if err != nil && !noAccount {
		return fmt.Errorf("look for the Secret with the instance's account at the certificate authority: %w", err)
	}
	if noAccount {
		c.fail(withKind(kindNotFound, fmt.Errorf(msgAnewNoAccount, routes.Namespace, deploy.AccountSecret, c.meta.Name)))
		st, err := c.cl.DeploymentState(ctx, routes.Namespace, deploy.Renewer)
		if err != nil {
			return fmt.Errorf("read the certificate renewer: %w", err)
		}
		if wantsCopy(st) {
			return nil
		}
	}
	if err := c.apply(ctx, "start the certificate renewer anew", func() ([]byte, error) {
		return deploy.RenderRenewer(deploy.RenewerConfig{Image: r.images.renewer, Copies: 1, Replaced: c.record.Replaced})
	}); err != nil || noAccount {
		return err
	}
	switch err := c.cl.RolloutStatus(ctx, routes.Namespace, deploy.Renewer, rolloutTimeout); {
	case didNotStart(err):
		return fmt.Errorf(msgAnewRenewer, c.because(ctx, deploy.Renewer, err), c.meta.Name, deploy.Renewer, routes.Namespace)
	case err != nil:
		return fmt.Errorf(msgAnewUnsure, "the new certificate renewer", err, c.meta.Name)
	}
	return nil
}

// didNotStart reports whether a wait ended because the new copy did not get
// ready. Any other end says nothing about that.
func didNotStart(err error) bool {
	return errors.Is(err, kube.ErrTimedOut) || errors.Is(err, kube.ErrRolloutStalled)
}

// because adds what Kubernetes says about the newest copy of a public part.
func (c *closing) because(ctx context.Context, part string, err error) error {
	why, found, unread := c.cl.WhyNotReady(ctx, routes.Namespace, part)
	if unread != nil || !found || why.Reason == "" {
		return err
	}
	return fmt.Errorf("%w%s", err, notReadyText(why))
}

// application gives one application the new door, and changes nothing else in
// it. A 'farcast run' that came in between has done it already, because it takes
// the door from the route record.
func (r *publicRun) application(ctx context.Context, at appAt) error {
	c := r.c
	read := func() (cluster.DeploymentState, translate.Workload, error) {
		st, err := c.cl.DeploymentState(ctx, at.namespace, at.app)
		if err != nil {
			return st, translate.Workload{}, fmt.Errorf("read the application %s: %w", at, err)
		}
		w, err := withNewDoor(c.record, at, st)
		return st, w, err
	}
	_, w, err := read()
	if err != nil {
		return err
	}
	if err := c.apply(ctx, "make the empty Secret for the certificate of "+at.String(), func() ([]byte, error) {
		return deploy.RenderCertificate(at.namespace, at.app, w.Deployment)
	}); err != nil {
		return err
	}
	// Read again right before the write: this makes the moment short in which a
	// 'farcast run' could be overwritten. Nothing can take it away.
	st, w, err := read()
	if err != nil {
		return err
	}
	if !r.hasNewDoor(st) {
		if !stoppedApplication(st) {
			c.say(msgAnewApp, at, minutes(rolloutTimeout))
		}
		if err := c.apply(ctx, "put the new door into "+at.String(), func() ([]byte, error) { return translate.RenderWorkload(w) }); err != nil {
			return err
		}
	}
	if err := c.apply(ctx, "make the name under which the visitors' entrance finds "+at.String(), func() ([]byte, error) {
		return translate.RenderDoorService(at.namespace, at.app, w.Deployment)
	}); err != nil {
		return err
	}
	if !stoppedApplication(st) {
		switch err := c.cl.RolloutStatus(ctx, at.namespace, at.app, rolloutTimeout); {
		case err != nil && !didNotStart(err):
			return fmt.Errorf(msgAnewUnsure, at, err, c.meta.Name)
		case err != nil:
			return inBothWords(c.whyNot(ctx, at, err), func(err error) error { return fmt.Errorf(msgAnewAppLate, err) })
		}
	}
	if st, _, err = read(); err != nil {
		return err
	}
	if !r.hasNewDoor(st) {
		return withKind(kindClusterRejected, fmt.Errorf(msgAnewAppRun, at))
	}
	r.done = append(r.done, at.String())
	return nil
}

// hasNewDoor reports whether the application runs with the door of the record
// that this command wrote.
func (r *publicRun) hasNewDoor(st cluster.DeploymentState) bool {
	return st.Images[translate.DoorContainer] == r.c.record.DoorImage && st.Replaced == strconv.FormatInt(r.c.record.Replaced, 10)
}

// guard is TechnoCore's last look, when there is one that can be used.
func (r *publicRun) guard(ctx context.Context) (guardLook, *kernel.PublicObservation) {
	g, err := readGuard(ctx, r.c.cl, r.c.now())
	if r.unread = err; err != nil || !g.found || g.unread != nil {
		return guardLook{}, nil
	}
	return g, g.cp.Observed.Public
}

// keysAnew makes the keys between TechnoCore and the visitors' entrance new, and
// waits until TechnoCore works with them. Before it writes them it makes sure
// that TechnoCore looks at the instance, because nobody else tells the entrance
// that it may serve.
func (r *publicRun) keysAnew(ctx context.Context) error {
	c := r.c
	var before guardLook
	var was *kernel.PublicObservation
	said, began := false, c.now()
	seen, err := c.until(ctx, keysWait, func() bool {
		before, was = r.guard(ctx)
		if was != nil && was.Revision >= c.record.Revision && c.now().Sub(before.at) <= keysWait && !before.blind() {
			return true
		}
		if !said {
			said = true
			c.say(msgAnewUnseen, minutes(keysWait))
		}
		return false
	})
	switch {
	case err != nil:
		return err
	case !seen && r.unread != nil:
		return fmt.Errorf(msgAnewUnread+msgAnewNoKeys, r.unread)
	case !seen && before.at.After(began):
		return withKind(kindTimeout, fmt.Errorf(msgAnewNotTaken, minutes(keysWait), saidProblems(was), c.meta.Name))
	case !seen:
		return withKind(kindTimeout, fmt.Errorf(msgAnewNoLook, minutes(keysWait), saidProblems(was), c.meta.Name, c.meta.Name))
	}
	if r.serves = r.work.entrance.copies > 0 && lets(was); r.serves {
		r.old = r.whatServes(ctx)
	}

	keys, err := deploy.NewLeaseKeys()
	if err != nil {
		return err
	}
	if r.keys, err = keysName(keys); err != nil {
		return err
	}
	// From here on TechnoCore's part may be there, also when the write fails.
	if err := c.apply(ctx, "make the keys between TechnoCore and the visitors' entrance", func() ([]byte, error) { return deploy.RenderLeaseKeys(keys) }); err != nil {
		return r.oldGoesOn(ctx, err)
	}
	c.say(msgAnewKeys, minutes(keysWait))
	last, is := before, was
	wrote := c.now()
	taken, err := c.until(ctx, keysWait, func() bool {
		if g, p := r.guard(ctx); p != nil {
			last, is = g, p
		}
		return is.LeaseKeys == r.keys
	})
	switch {
	case err != nil:
		return r.oldGoesOn(ctx, err)
	case taken:
		return nil
	case r.unread != nil:
		return fmt.Errorf(msgAnewUnread+msgAnewHasKeys, r.unread)
	case was.LeaseKeys == kernel.NoLeaseKeys:
		return withKind(kindTimeout, fmt.Errorf(msgAnewNever, minutes(keysWait), saidProblems(is)))
	case last.at.After(wrote) && c.now().Sub(last.at) < lasts(is):
		return withKind(kindTimeout, fmt.Errorf(msgAnewOldKeys, minutes(keysWait), saidProblems(is), r.goesOn(ctx)))
	}
	return withKind(kindTimeout, errors.New(r.away()))
}

func (r *publicRun) away() string { return fmt.Sprintf(msgAnewAway, r.c.meta.Name, r.c.meta.Name) }

// lets reports whether TechnoCore lets an entrance serve, or does so again when
// the day is over.
func lets(p *kernel.PublicObservation) bool {
	return p.LeaseKeys != kernel.NoLeaseKeys && (p.Leased > 0 || p.State == string(lease.Resting))
}

// lasts is how long a look says that TechnoCore still looks. It writes down every
// lease that it gives. Without one it writes only every five minutes and a half.
func lasts(p *kernel.PublicObservation) time.Duration {
	if p.State == string(lease.Open) && p.Leased > 0 {
		return leaseEnds
	}
	return keysWait
}

// reached reports whether TechnoCore reached this Pod at its last look, with the
// keys that it knows. How many leases run says less: after TechnoCore has started
// again, the last one of the old entrance runs on for minutes, and there is no
// next one.
func (g guardLook) reached(uid string) bool {
	return g.cp.Public != nil && slices.ContainsFunc(g.cp.Public.Pods, func(p *kernel.PublicPod) bool { return p.UID == uid && !p.MeterAt.Before(g.at) })
}

// stillServes looks once more whether the old entrance serves, and if not, how it
// stands. A TechnoCore that has started again meanwhile knows only the new keys,
// and then the old entrance does not get any further.
func (r *publicRun) stillServes(ctx context.Context) (serves bool, says string) {
	if !r.serves {
		return false, msgAnewNobodyIn
	}
	// Also right after somebody has stopped the command.
	ctx, stop := context.WithTimeout(context.WithoutCancel(ctx), lastRead)
	defer stop()
	g, p := r.guard(ctx)
	if r.unread != nil {
		return false, fmt.Errorf(msgAnewUnread+msgAnewHasKeys, r.unread).Error()
	}
	switch {
	case p == nil, r.c.now().Sub(g.at) >= lasts(p):
		return false, r.away()
	case !lets(p), !g.reached(r.old.uid):
		return false, msgAnewUnreached
	}
	return true, ""
}

// goesOn is how it stands for visitors when the new entrance does not come.
func (r *publicRun) goesOn(ctx context.Context) string {
	if serves, says := r.stillServes(ctx); !serves {
		return says
	}
	return msgAnewOldGoesOn
}

// keysName is what TechnoCore calls these keys.
func keysName(k deploy.LeaseKeys) (string, error) {
	technocore, err1 := lease.ParseCertificate(k.TechnoCore.Certificate)
	entrance, err2 := lease.ParseCertificate(k.Entrance.Certificate)
	meter, err3 := lease.ParseCertificate(k.Meter.Certificate)
	return lease.Fingerprint(technocore, entrance, meter), errors.Join(err1, err2, err3)
}

func (r *publicRun) oldGoesOn(ctx context.Context, err error) error {
	says := r.goesOn(ctx)
	return inBothWords(err, func(err error) error { return fmt.Errorf("%w. %s", err, says) })
}

// entrance starts the visitors' entrance and the separate meter anew. One that is
// stopped gets the new image and stays stopped, also when it was stopped a moment
// ago.
func (r *publicRun) entrance(ctx context.Context) error {
	c := r.c
	st, err := c.cl.DeploymentState(ctx, routes.Namespace, deploy.Entrance)
	if err != nil {
		return r.oldGoesOn(ctx, fmt.Errorf("read the visitors' entrance: %w", err))
	}
	g, _ := r.guard(ctx)
	state, reason := g.site()
	copies := r.work.copies()
	if st.Present && !wantsCopy(st) || !st.Present && state != lease.Open && state != lease.Resting {
		copies = 0
	}
	if copies > 0 {
		r.old = r.whatServes(ctx)
		c.say(msgAnewEntrance, minutes(entranceWait))
	}
	if err := c.apply(ctx, "start the visitors' entrance anew", func() ([]byte, error) { return entranceAnew(c.record, r.images.entrance, copies) }); err != nil {
		// The Deployment is the second of three documents.
		now, unread := c.cl.DeploymentState(ctx, routes.Namespace, deploy.Entrance)
		if unread != nil || now.Replaced == strconv.FormatInt(c.record.Replaced, 10) {
			return fmt.Errorf(msgAnewUnsure, theNewEntrance, err, c.meta.Name)
		}
		return r.oldGoesOn(ctx, err)
	}
	if copies == 0 {
		r.state.State, r.stopped = siteStopped, fmt.Sprintf(msgAnewStopped, c.meta.Name)
		if state == lease.Closed {
			r.closed(reason)
		}
		return r.address(ctx)
	}
	switch err := c.cl.RolloutStatus(ctx, routes.Namespace, deploy.Entrance, entranceWait); {
	case didNotStart(err):
		return nextSaid{fmt.Errorf(msgAnewNotReady, c.because(ctx, deploy.Entrance, err), r.putBack(ctx))}
	case err != nil:
		return fmt.Errorf(msgAnewUnsure, theNewEntrance, err, c.meta.Name)
	}
	// To Kubernetes a Deployment without a copy is a finished one. So this one has
	// started only when it wants one now.
	now, err := c.cl.DeploymentState(ctx, routes.Namespace, deploy.Entrance)
	early := err == nil && !wantsCopy(now)
	err = r.served(ctx, copies)
	switch shut := state != lease.Closed && r.state.State == string(lease.Closed); {
	case shut && r.state.Reason == kernel.StopReasonPublicMeterSilent:
		return nextSaid{withKind(kindRolloutStalled, fmt.Errorf(msgAnewNotReady, errors.New(msgAnewQuiet), r.putBack(ctx)))}
	case shut && early:
		return nextSaid{withKind(kindRolloutStalled, fmt.Errorf(msgAnewShutEarly, terminalText(kernel.StopReasonText(r.state.Reason)), r.stopped, c.meta.Name))}
	}
	return errors.Join(err, r.address(ctx))
}

// nextSaid is an error that ends with what to do next, so nothing is added.
type nextSaid struct{ error }

func (e nextSaid) Unwrap() error { return e.error }

const theNewEntrance = "the new visitors' entrance"

// closed is a site that TechnoCore keeps closed, and what opens it again.
func (r *publicRun) closed(reason string) {
	r.state.State, r.state.Reason, r.stopped = string(lease.Closed), reason, reopeningAfter(r.c.meta.Name, reason, false)
}

// oldEntrance is what the copy that serves was made from, or why nobody knows.
type oldEntrance struct {
	uid      string
	image    string
	replaced int64
	err      error
}

// whatServes reads the copy that is ready, and not the Deployment: after an
// earlier run that stopped, the Deployment may name one that never started.
func (r *publicRun) whatServes(ctx context.Context) (old oldEntrance) {
	v, found, err := r.c.cl.ReadyPod(ctx, routes.Namespace, deploy.Entrance)
	switch {
	case err != nil:
		old.err = fmt.Errorf("read the old visitors' entrance: %w", err)
	case !found:
		old.err = errors.New(msgAnewNoOld)
	default:
		if old.uid, old.image = v.UID, v.Images[deploy.EntranceContainer]; v.Replaced != "" {
			old.replaced, old.err = strconv.ParseInt(v.Replaced, 10, 64)
		}
	}
	return old
}

// putBack takes a new entrance away that does not start, and says how it stands.
// The old one still serves beside it. But TechnoCore counts the time in which the
// new one's meter does not answer, and closes the site for it. When it has done
// that already, the old one comes back without a copy, so that opening the site
// again does not start the other one.
func (r *publicRun) putBack(ctx context.Context) string {
	c := r.c
	again := func(copies int) error {
		record := *c.record
		record.Replaced = r.old.replaced
		return c.apply(ctx, "put the old visitors' entrance back", func() ([]byte, error) { return entranceAnew(&record, r.old.image, copies) })
	}
	now, err := c.cl.DeploymentState(ctx, routes.Namespace, deploy.Entrance)
	g, _ := r.guard(ctx)
	state, _ := g.site()
	if err == nil && (!wantsCopy(now) || state == lease.Closed) { // it says so before it stops it
		switch {
		case !r.serves:
			err = errors.New(msgAnewNoBetter)
		case r.old.err != nil:
			err = r.old.err
		default:
			err = again(0)
		}
		return r.shutMeanwhile(ctx, err)
	}

	if err == nil {
		err = r.old.err
	}
	if err != nil && r.serves {
		return r.silence(ctx, fmt.Sprintf(msgAnewNotBack, err))
	}
	if serves, says := r.stillServes(ctx); !serves {
		return says // the new one has the keys that TechnoCore knows, so it stays
	}
	if err = again(1); err == nil {
		err = c.cl.RolloutStatus(ctx, routes.Namespace, deploy.Entrance, putBackWait)
	}
	if err != nil {
		return r.silence(ctx, fmt.Sprintf(msgAnewStays, err))
	}
	return r.silence(ctx, msgAnewPutBack)
}

// silence adds what a copy that does not answer leads to.
func (r *publicRun) silence(ctx context.Context, says string) string {
	says += msgAnewSilence
	if _, p := r.guard(ctx); p != nil {
		says += fmt.Sprintf(msgAnewSilent, int(p.SilentSeconds/60))
	}
	return says
}

// shutMeanwhile is a site that TechnoCore has closed while the new entrance did
// not start. err is why the old one was not put back. The command's result names
// the same next step.
func (r *publicRun) shutMeanwhile(ctx context.Context, err error) string {
	name := r.c.meta.Name
	r.closed("")
	if g, _ := r.guard(ctx); g.cp.Public != nil && g.cp.Public.State == lease.Closed {
		r.closed(g.cp.Public.Reason)
	}
	why := "it has not said why yet"
	if r.state.Reason != "" {
		why = terminalText(kernel.StopReasonText(r.state.Reason))
	}
	if err != nil {
		r.stopped = fmt.Sprintf(msgAnewShutNext, name, r.stopped)
		return fmt.Sprintf(msgAnewShutStays, why, err, r.stopped)
	}
	if r.state.Reason == "" || r.state.Reason == kernel.StopReasonPublicMeterSilent {
		r.stopped = fmt.Sprintf(msgAnewOldOpens, name)
	}
	return fmt.Sprintf(msgAnewShut, why, r.stopped)
}

// served waits until TechnoCore says how the site stands with the new entrance.
// A look that began before the old one was gone does not count.
func (r *publicRun) served(ctx context.Context, copies int) error {
	c := r.c
	before, _ := r.guard(ctx)
	var last *kernel.PublicObservation
	done, err := c.until(ctx, keysWait, func() bool {
		g, p := r.guard(ctx)
		if p != nil && p.State == string(lease.Closed) {
			last = p // whoever closed it, no later look says anything else
			return true
		}
		if p == nil || !g.at.After(before.at) || p.Revision < c.record.Revision {
			return false
		}
		last = p
		anew := p.LeaseKeys == r.keys && p.OldKeysSince.IsZero() && p.Meter == "answers" && p.Pods >= copies
		switch p.State {
		case string(lease.Resting):
			return anew
		case string(lease.Open):
			return anew && p.Leased >= p.Pods && p.EntranceRevision >= uint64(c.record.Revision)
		}
		return false
	})
	switch {
	case err != nil:
		return err
	case !done && r.unread != nil:
		return fmt.Errorf(msgAnewRuns, r.unread, c.meta.Name)
	case !done:
		return withKind(kindTimeout, fmt.Errorf(msgAnewNobody, minutes(keysWait), saidProblems(last), c.meta.Name))
	}
	r.state.State, r.state.Reason = last.State, last.Reason
	switch r.state.State {
	case string(lease.Resting):
		r.state.OpensAt = plan.Time(nextDay(c.now()))
	case string(lease.Closed):
		r.closed(last.Reason)
	}
	return nil
}

// address looks whether the load balancer has the reserved address, to which the
// hostnames lead. TechnoCore does not look at that, so without it an entrance
// that nobody can reach would count as open.
func (r *publicRun) address(ctx context.Context) error {
	c := r.c
	got, err := c.cl.WaitExternalIP(ctx, routes.Namespace, deploy.Entrance, publicWait)
	switch {
	case err != nil && ctx.Err() == nil && errors.Is(err, kube.ErrTimedOut):
		err = withKind(kindTimeout, fmt.Errorf(msgAnewNoAddress, minutes(publicWait), c.record.Address, c.meta.Name))
	case err != nil:
		return fmt.Errorf("read the address of the load balancer for visitors: %w", err)
	case got != c.record.Address:
		err = withKind(kindClusterRejected, fmt.Errorf(msgAnewAddress, terminalText(got), c.record.Address, c.meta.Name))
	default:
		return nil
	}
	if r.state.State == string(lease.Open) || r.state.State == string(lease.Resting) {
		r.state = siteState{State: siteUnreachable}
	}
	return err
}

// ---------------------------------------------------------------- the command's public half

const (
	msgPublicYes = "--yes covers the private tunnel alone. The same command without --yes starts everything public anew too"
	// msgPublicUnasked is an open site that nobody had looked at before the
	// question: why, and what helps.
	msgPublicUnasked = "nobody was asked about it, because %s%s. %s"
	msgTunnelDone    = "the private tunnel of instance %q runs with its new certificates. %w"
	msgPublicHalf    = "Not everything public started anew: %w"
	msgPublicAgain   = ". The same command does everything again"
)

// halfDone is what stopped the public part, and that the same command goes on.
// Several of the texts say that themselves, because something else comes first.
func halfDone(err error) error {
	said := strings.ToLower(err.Error())
	if errors.As(err, new(nextSaid)) || strings.Contains(said, "the same command again") || strings.Contains(said, "run this command again") {
		return fmt.Errorf(msgPublicHalf, err)
	}
	return fmt.Errorf(msgPublicHalf+msgPublicAgain, err)
}

// again reads everything public once more, as the writer and after the yes, and
// refuses when the command would no longer do what the plan says.
func (c *redeployCommand) again(ctx context.Context, meta *config.InstanceMetadata, cl clusterApplier, p preparedRedeploy, shown plan.Bound, mode consentMode) (preparedRedeploy, error) {
	was := p.public
	p.public = c.readPublic(ctx, cl, kube.Writer, meta)
	p.public.uid, p.public.images = was.uid, was.images
	switch left := p.public.left; {
	case left != nil && left.err != nil:
		return p, withKind(left.kind, fmt.Errorf("nothing was written, because everything public is read once more before that, and this time it could not be: %w", left.err))
	case p.public.work == nil:
		return p, changedAfterPlan(mode, strings.TrimSuffix(msgAddMoved+". "+p.public.sentence(meta), ". "))
	}
	now, err := p.bound(c, meta)
	if err != nil {
		return p, err
	}
	return p, samePlan(shown, now, mode)
}

// publicSide does everything after the tunnel's part. The result is nil when
// there is nothing to say about a public side.
func (c *redeployCommand) publicSide(ctx context.Context, env *Env, meta *config.InstanceMetadata, cl clusterApplier, p publicPart, images imagesToPush, mode consentMode) (*redeployedPublic, error) {
	out, err := c.publicHalf(ctx, env, meta, cl, p, images, mode)
	if err != nil {
		err = inBothWords(err, func(err error) error { return fmt.Errorf(msgTunnelDone, meta.Name, err) })
	}
	return out, err
}

func (c *redeployCommand) publicHalf(ctx context.Context, env *Env, meta *config.InstanceMetadata, cl clusterApplier, p publicPart, images imagesToPush, mode consentMode) (*redeployedPublic, error) {
	switch {
	case p.look == nil:
		left := c.unasked(ctx, env, meta, cl, p.unlooked)
		if left == nil {
			return nil, nil
		}
		left.fine = left.fine || mode == consentYes
		return leaves(env, meta, left)
	case p.left != nil:
		return leaves(env, meta, p.left)
	case p.work == nil:
		return nil, nil
	}

	untouched := func(err error) (*redeployedPublic, error) {
		return &redeployedPublic{Status: publicUntouched, Says: err.Error()}, halfDone(err)
	}
	pushed, err := c.push(ctx, env, meta, images)
	if err != nil {
		return untouched(err)
	}
	// The tunnel's part and the images take minutes, and without TechnoCore the
	// new keys would close the site.
	g, err := readGuard(ctx, cl, c.now())
	if left := unguarded(meta, kube.Writer, p.work.record, g, err); left != nil {
		return leaves(env, meta, left)
	}
	r := &publicRun{work: p.work,
		c: &closing{cl: cl, meta: meta, now: c.now, sleep: c.sleep, record: p.work.record,
			say: func(format string, a ...any) { fprintf(env.Err, format+"\n", a...) }}}
	r.images.door, r.images.entrance, r.images.renewer = pushed[0].Ref, pushed[1].Ref, pushed[2].Ref
	if err := r.run(ctx); err != nil {
		return r.result(err), halfDone(err)
	}
	return r.result(nil), nil
}

// unasked looks at everything public as the writer, where nobody looked before
// the question: under --yes, and where the instance's reader could not. nil says
// that there is nothing to tell.
func (c *redeployCommand) unasked(ctx context.Context, env *Env, meta *config.InstanceMetadata, cl clusterApplier, why *unlooked) *leftAlone {
	in, stop := context.WithTimeout(ctx, c.readWait)
	defer stop()
	k := lookAtPublic(in, cl, kube.Writer, meta, c.now())
	switch k.stands() {
	case publicNever:
		return nil
	case publicNothingOpen:
		return k.leftOver(in, cl)
	case publicLost, publicNotRead:
		return k.leftRecord()
	}
	k.warn(env.Err)
	if why == nil {
		return &leftAlone{says: msgPublicYes}
	}
	kind, cause := kindCredentialMissing, ""
	if why.err != nil {
		kind, cause = kindOf(classified(why.err)), ": "+why.err.Error()
	}
	return &leftAlone{says: fmt.Sprintf(msgPublicUnasked, why.because, cause, why.remedy), kind: kind}
}

// leaves says why everything public stays as it is. Only one that is not fine
// ends the command with an error.
func leaves(env *Env, meta *config.InstanceMetadata, left *leftAlone) (*redeployedPublic, error) {
	says := left.says
	if says != left.because || !left.fine {
		says = fmt.Sprintf(msgPublicLeft, meta.Name, says)
	}
	out := &redeployedPublic{Status: publicUntouched, Says: says}
	if !left.fine {
		return out, withKind(left.kind, errors.New(says))
	}
	fprintf(env.Err, "%s.\n", terminalText(says))
	return out, nil
}

// ---------------------------------------------------------------- the result

const (
	// siteStopped is a visitors' entrance without a copy that TechnoCore does not
	// keep closed.
	siteStopped = "stopped"
	// siteUnreachable is one whose load balancer does not have the address that the
	// hostnames lead to.
	siteUnreachable = "unreachable"
)

// redeployedPublic is what a redeploy did about everything public. It is in the
// result only when something is public, or was once and still runs.
type redeployedPublic struct {
	// Status is "redeployed", "unfinished" or "untouched", and then Says is why.
	Status string `json:"status"`
	Says   string `json:"says,omitempty"`
	// Applications are those that run with the new door, and LeftOut those that
	// were not touched.
	Applications []string `json:"applications,omitempty"`
	LeftOut      []string `json:"left_out,omitempty"`
	// Site is how it stands now: TechnoCore's word, "stopped", "unreachable", or
	// "unknown" when the command ended before TechnoCore had said it.
	Site *siteState `json:"site,omitempty"`

	next string // what opens a closed one
}

const (
	publicDone       = "redeployed"
	publicUnfinished = "unfinished"
	publicUntouched  = "untouched"
)

func (r *publicRun) result(err error) *redeployedPublic {
	out := &redeployedPublic{Status: publicDone, Applications: r.done, Site: &r.state, next: r.stopped}
	if err != nil {
		out.Status, out.Says = publicUnfinished, err.Error()
	}
	if r.state.State == "unknown" {
		out.next = fmt.Sprintf("'farcast publish check %s' says how it stands", r.c.meta.Name)
	}
	for _, a := range r.work.apps {
		if a.skip != nil {
			out.LeftOut = append(out.LeftOut, a.at.String())
		}
	}
	return out
}

func (p *redeployedPublic) human(line func(format string, a ...any)) {
	switch p.Status {
	case publicUntouched:
		line("  public side: stays as it was")
		return
	case publicUnfinished:
		line("  public side: not finished")
	default:
		line("  public side: started anew")
	}
	if len(p.Applications) > 0 {
		line("    new door:  %s", strings.Join(p.Applications, ", "))
	}
	if len(p.LeftOut) > 0 {
		line("    left out:  %s", strings.Join(p.LeftOut, ", "))
	}
	switch p.Site.State {
	case string(lease.Open):
		line("    visitors:  can come in")
	case string(lease.Resting):
		line("    visitors:  can come in again at %s, because today's part of the budget is used", p.Site.OpensAt)
	case string(lease.Closed), siteStopped:
		why := ""
		if p.Site.Reason != "" {
			why = " (" + terminalText(kernel.StopReasonText(p.Site.Reason)) + ")"
		}
		line("    visitors:  cannot come in%s: %s", why, p.next)
	case siteUnreachable:
		line("    visitors:  cannot come in: the load balancer does not have the address that the hostnames lead to")
	default:
		line("    visitors:  not known. %s", p.next)
	}
}
