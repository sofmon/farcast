package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/sofmon/farcast/concourse/authority"
	"github.com/sofmon/farcast/concourse/certstatus"
	"github.com/sofmon/farcast/concourse/deploy"
	"github.com/sofmon/farcast/concourse/doorrules"
	"github.com/sofmon/farcast/concourse/lease"
	"github.com/sofmon/farcast/concourse/order"
	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/farsight/cli/internal/cluster"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	fldeploy "github.com/sofmon/farcast/fatline/deploy"
	"github.com/sofmon/farcast/planck/translate"
	tkube "github.com/sofmon/farcast/technocore/kube"
)

// How a hostname is opened (ADR 0026 decision 1,
// docs/design/concourse-publish-design.md, "After the yes").

// ---------------------------------------------------------------- the account

// ---------------------------------------------------------------- the writes

// The words of an opening that did not get through.
const (
	msgAddMoved     = "something that the command had read is no longer so"
	msgAddRunCame   = "%s is not as farcast left it a moment ago, so somebody deployed or stopped it in the meantime. Nothing leads visitors to it"
	msgAddKeyMoved  = "the Secret %s/%s is there again. Another command made it in the meantime, or this one did and the answer got lost"
	msgAddRulesBusy = "somebody else changed the rules of the app's door of %s each time that farcast wrote them"
	msgAddWayBusy   = "somebody else changed FatLine's policy each time that farcast wrote it"

	msgAddNoAnswer = "%s runs, but nothing in it answers on port %d at its Pod's own address. It may listen on another port, or on 127.0.0.1 alone"
	msgAddEnds     = "%s ends again and again (%s), so nothing answers on port %d"
	msgAddPodWaits = "the Pod of %s with the app's door did not start within %d minutes%s"
	msgAddWaits    = "the container %s in the Pod of %s was not ready within %d minutes%s"

	msgAddNoBalancer = "the load balancer got no address within %d minutes. The reserved address may not be there any more. " +
		"The next 'farcast publish add' shows the block again, and the block prints the same address if it is still held"
	msgAddOtherAddress = "the load balancer has the address %s, and %s was reserved. The reserved address may not be there any more. " +
		"The next 'farcast publish add' shows the block again, and the block prints the same address if it is still held"
	msgAddTakenBack    = "What was started for it was taken away again"
	msgAddNotTakenBack = "What was started for it could not all be taken away (%w)"

	msgAddNotOpen  = "https://%s is not open: %w. "
	msgAddUnknown  = "nobody knows whether https://%s is open: %w. "
	msgAddGoesOn   = "The same command goes on from here, and 'farcast publish rm %s https://%s' takes away what is there"
	msgAddTryAgain = "The same command tries again"
	msgAddRunning  = ". The visitors' entrance and the certificate renewer may run by now, and cost about %s a month until then"
	msgAddCosts    = "The reserved address %s costs " + addressCost + " until a site uses it. 'farcast publish check %s' prints the block that gives it back"
	msgAddRecorded = "https://%s is in the route record"
	msgAddByOther  = "%w. https://%s leads to %s all the same, because another command opened it. 'farcast publish check %s' says how it stands"
	msgAddNotByUs  = "this command did not open https://%s: %w. 'farcast publish check %s' says whether it is open, and what runs. If it is not open, the same command goes on from here"
	msgAddNotAny   = "https://%s was opened, and another command has changed that since. 'farcast publish check %s' says what is open now"
)

// addressCost is what a reserved address costs while nothing uses it.
const addressCost = "about $0.24 a day"

// opener does what an opening says, in the order of the design's table. A write
// is made only while the route record is still the one that this command wrote.
type opener struct {
	opening
	cl   publicWriter
	work *closing // the record as this command wrote it last, the waits, and the way back

	recorded  func() error  // called once the record of a first site is written
	interval  time.Duration // between two looks of TechnoCore
	wasClosed bool
	replaced  *cluster.DeploymentState // the application with its door, as it was written
	announced bool                     // the first record is written
	started   bool                     // the parts that every site needs may run
	open      bool                     // the route is
	clean     bool                     // what was started is taken away again
}

// run writes everything up to the route itself.
func (o *opener) run(ctx context.Context) error {
	if err := o.announce(ctx); err != nil {
		return err
	}
	at, app := o.at(), o.decision.workload
	if o.decision.first {
		if err := o.shared(ctx); err != nil {
			return err
		}
	}
	if app.firstOfApp {
		if err := o.apply(ctx, "make the empty Secret for its certificate", func() ([]byte, error) { return deploy.RenderCertificate(at.namespace, at.app, o.part()) }); err != nil {
			return err
		}
		names, err := translate.NamesOfPublished(at.app)
		if err != nil {
			return err
		}
		if err := o.fresh(ctx, at.namespace, names.DoorKeySecret, func() ([]byte, error) {
			return translate.RenderDoorKeySecret(at.namespace, at.app, o.part(), o.keys.door)
		}); err != nil {
			return err
		}
	}
	if err := o.tellDoor(ctx); err != nil {
		return err
	}
	if app.firstOfApp {
		if err := o.placeDoor(ctx); err != nil {
			return err
		}
	}
	if err := o.apply(ctx, "admit the visitors' entrance to "+at.String(), o.admits); err != nil {
		return err
	}
	if o.decision.first {
		if err := o.start(ctx); err != nil {
			return err
		}
	}
	return o.lead(ctx)
}

func (o *opener) apply(ctx context.Context, what string, render func() ([]byte, error)) error {
	return o.work.apply(ctx, what, render)
}

// apply writes one stream while the route record is still the one that this
// command goes by.
func (c *closing) apply(ctx context.Context, what string, render func() ([]byte, error)) error {
	raw, err := render()
	if err == nil {
		err = c.ours(ctx)
	}
	if err == nil {
		err = c.cl.Apply(ctx, raw)
	}
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	return nil
}

// fresh creates a Secret with a key that was made for it a moment ago. One that
// is there goes first: an earlier command made it, nobody can read whether it
// belongs to what the route record says, and nothing uses it while no hostname
// leads there. It is deleted by its uid, and the create replaces nothing. So a
// key that somebody else makes in between is never lost.
func (o *opener) fresh(ctx context.Context, namespace, name string, render func() ([]byte, error)) error {
	raw, err := render()
	if err == nil {
		err = o.work.ours(ctx)
	}
	if err == nil {
		err = o.work.deleteSecret(ctx, namespace, name)
	}
	if err != nil {
		return fmt.Errorf("make the Secret %s/%s: %w", namespace, name, err)
	}
	switch made, err := o.cl.CreateMissing(ctx, raw); {
	case err != nil:
		return fmt.Errorf("make the Secret %s/%s: %w", namespace, name, err)
	case !made:
		return withKind(kindClusterRejected, refuse(errRecordMoved, msgAddKeyMoved, namespace, name))
	}
	return nil
}

// announce writes the record that names the hostname among the former ones, and
// at a first site everything that all sites share.
func (o *opener) announce(ctx context.Context) error {
	next, err := o.announcement()
	if err != nil {
		return err
	}
	if err := o.work.writeRecord(ctx, next, o.version); err != nil {
		return err
	}
	o.announced = true
	if !o.decision.first {
		return nil
	}
	if err := o.recorded(); err != nil {
		return err
	}
	if !o.wasClosed {
		return nil
	}

	// TechnoCore holds the public side closed since the last site went. It would
	// stop the entrance at once.
	return o.work.weighed(ctx, o.interval)
}

// writeRecord writes the route record at the version at which it was read. From
// then on it is the one that this command goes by.
func (c *closing) writeRecord(ctx context.Context, next *routes.Document, version string) error {
	raw, err := routes.RenderConfigMap(next, version)
	if err != nil {
		return err
	}
	switch err := c.recorded(ctx, next, version, c.cl.ApplyAt(ctx, raw, version)); {
	case errors.Is(err, tkube.ErrConflict) && !unknownRecord(err):
		return withKind(kindClusterRejected, refuse(errRecordMoved, msgRecordMoved, c.meta.Name))
	case err != nil:
		return err
	}
	c.record = next
	return nil
}

// recordWait is how long a command looks for a write whose answer it did not
// get, also after somebody has stopped it. The cluster may still be at work with
// the write, so it looks again after recordAgain.
const (
	recordWait  = 20 * time.Second
	recordAgain = 3 * time.Second
)

// recorded is what became of a write of the route record that ended with err. A
// lost answer says nothing: the record may be written all the same. After a 503
// the write is even sent again, and then the cluster refuses the second one
// because of the first. So the record is read again, and nil says that it is
// next.
//
// The refusal of a write that was sent once is certain. The record may still be
// the same as next: two commands that open the same hostname announce it with the
// same words. Nothing else is certain. A server that gave up, or a command that
// somebody stopped, says nothing about a write that is on its way, and the record
// at the old version says only that it is not there yet.
func (c *closing) recorded(ctx context.Context, next *routes.Document, version string, err error) error {
	if err == nil {
		return nil
	}
	var refusal *kube.APIError
	if errors.As(err, &refusal) && !refusal.Resent && refusal.Status.Code >= 400 && refusal.Status.Code < 500 {
		return fmt.Errorf("write the instance's route record: %w", err)
	}
	ctx, stop := context.WithTimeout(context.WithoutCancel(ctx), recordWait)
	defer stop()
	wanted, _ := next.Marshal()
	text := msgRecordUnknown
	for try := range 2 {
		data, at, _, unread := readRoutesData(ctx, c.cl)
		if unread != nil {
			break
		}
		if now, damaged := decodeRoutes(data); damaged == nil {
			if is, err := now.Marshal(); err == nil && bytes.Equal(is, wanted) {
				return nil
			}
		}
		if at != version {
			text = msgRecordCovered
			break
		}
		if text = msgRecordLate; try == 0 && c.sleep(ctx, recordAgain) != nil {
			break
		}
	}
	return &recordUnknown{inBothWords(err, func(err error) error { return fmt.Errorf(text, err, c.meta.Name) })}
}

// recordUnknown is a write of the route record of which nobody knows whether it
// happened.
type recordUnknown struct{ error }

func (e *recordUnknown) Unwrap() error { return e.error }

func unknownRecord(err error) bool {
	var u *recordUnknown
	return errors.As(err, &u)
}

// minutes is d in whole minutes, a part of one counted as one.
func minutes(d time.Duration) int { return int((d + time.Minute - 1) / time.Minute) }

// shared makes what all sites of the instance share and nobody reaches yet.
func (o *opener) shared(ctx context.Context) error {
	if err := o.fresh(ctx, routes.Namespace, deploy.LineSecret, func() ([]byte, error) { return deploy.RenderLineKey(o.keys.line) }); err != nil {
		return err
	}
	if err := o.work.giveAccount(ctx, o.keys.account); err != nil {
		return err
	}
	if err := o.work.openWayOut(ctx, o.credible, o.decision.authority); err != nil {
		return err
	}
	return o.work.makeStatus(ctx)
}

// giveAccount gives the certificate renewer the account that the route record
// names.
func (c *closing) giveAccount(ctx context.Context, account order.Account) error {
	return c.apply(ctx, "give the certificate renewer the account", func() ([]byte, error) {
		return deploy.RenderAccount(order.Account{Address: c.record.ACMEAccount, Key: account.Key})
	})
}

// makeStatus makes the renewer's empty record where there is none. Without one
// the renewer orders nothing.
func (c *closing) makeStatus(ctx context.Context) error {
	raw, err := certstatus.EmptyConfigMap()
	if err == nil {
		_, err = c.cl.CreateMissingConfigMap(ctx, raw)
	}
	if err != nil {
		return fmt.Errorf("make the certificate renewer's record: %w", err)
	}
	return nil
}

// openWayOut lets the certificate renewer reach its authority through FatLine,
// with a new credential: first FatLine's policy, and then the renewer's own half.
// Both are written every time, because nobody can see whether they belong
// together. A 'farcast run' may write the policy at the same time, and only the
// renewer's own entry changes here.
func (c *closing) openWayOut(ctx context.Context, credential string, to authority.Authority) error {
	if err := c.admitRenewer(ctx, credential, to); err != nil {
		return err
	}
	return c.apply(ctx, "give the certificate renewer its way out", func() ([]byte, error) { return deploy.RenderEgress(credential) })
}

func (c *closing) admitRenewer(ctx context.Context, credential string, to authority.Authority) error {
	for range recordTries {
		doc, version, err := readEgressPolicyAt(ctx, c.cl)
		if err != nil {
			return err
		}
		raw, err := fldeploy.RenderPolicyConfigMap(fldeploy.DefaultNamespace, withRenewer(doc, credential, to), version)
		if err == nil {
			err = c.ours(ctx)
		}
		if err != nil {
			return err
		}
		if err := c.cl.ApplyAt(ctx, raw, version); !errors.Is(err, tkube.ErrConflict) {
			if err != nil {
				return fmt.Errorf("let the certificate renewer reach the certificate authority through FatLine: %w", err)
			}
			return nil
		}
	}
	return withKind(kindClusterRejected, errors.New(msgAddWayBusy))
}

// tellDoor writes the rules of the app's door, with the hostname in them.
func (o *opener) tellDoor(ctx context.Context) error {
	at := o.at()
	names, err := translate.NamesOfPublished(at.app)
	if err != nil {
		return err
	}
	failed := func(err error) error { return fmt.Errorf("write the rules of the app's door of %s: %w", at, err) }
	for range recordTries {
		data, version, found, err := o.cl.ConfigMapData(ctx, at.namespace, names.DoorConfigMap)
		if err != nil {
			return failed(err)
		}
		var now *doorrules.Rules
		if found {
			// Rules that cannot be read are made new. What they have to say stands
			// in the route record.
			now, _ = doorrules.Parse([]byte(data[doorrules.RulesFile]))
		}
		raw, err := translate.RenderDoorRules(at.namespace, at.app, o.part(), o.rules(o.work.record, now), version)
		if err == nil {
			err = o.work.ours(ctx)
		}
		if err != nil {
			return failed(err)
		}
		if !found {
			switch made, err := o.cl.CreateMissing(ctx, raw); {
			case err != nil:
				return failed(err)
			case made:
				return nil
			}
			continue
		}
		if err := o.cl.ApplyAt(ctx, raw, version); !errors.Is(err, tkube.ErrConflict) {
			if err != nil {
				return failed(err)
			}
			return nil
		}
	}
	return withKind(kindClusterRejected, fmt.Errorf(msgAddRulesBusy, at))
}

// placeDoor puts the app's door into the application's Pod and waits until the
// door reaches the application.
func (o *opener) placeDoor(ctx context.Context) error {
	at := o.at()
	if err := o.apply(ctx, "make the name under which the visitors' entrance finds "+at.String(), func() ([]byte, error) {
		return translate.RenderDoorService(at.namespace, at.app, o.part())
	}); err != nil {
		return err
	}
	// This makes the moment short in which a 'farcast run' could be overwritten.
	// Nothing can take it away.
	if err := o.still(ctx, o.decision.workload.state); err != nil {
		return err
	}
	o.work.say("%s restarts with the app's door (up to %d minutes)", at, minutes(rolloutTimeout))
	if err := o.apply(ctx, "put the app's door into "+at.String(), func() ([]byte, error) { return o.withDoor(o.work.record) }); err != nil {
		return err
	}
	if err := o.cl.RolloutStatus(ctx, at.namespace, at.app, rolloutTimeout); err != nil {
		return o.takeBack(ctx, o.whyNot(ctx, err))
	}
	st, err := o.cl.DeploymentState(ctx, at.namespace, at.app)
	if err != nil {
		return fmt.Errorf("read the application %s: %w", at, err)
	}
	was := o.decision.workload.state
	was.Images = map[string]string{at.app: was.Images[at.app], translate.DoorContainer: o.work.record.DoorImage}
	if !sameApplication(was, st, at.app) {
		return withKind(kindClusterRejected, refuse(errRecordMoved, msgAddRunCame, at))
	}
	o.replaced = &st
	return nil
}

// still ends the command when the application is no longer as it was.
func (o *opener) still(ctx context.Context, was cluster.DeploymentState) error {
	at := o.at()
	now, err := o.cl.DeploymentState(ctx, at.namespace, at.app)
	if err != nil {
		return fmt.Errorf("read the application %s: %w", at, err)
	}
	if !sameApplication(was, now, at.app) {
		return withKind(kindClusterRejected, refuse(errRecordMoved, msgAddRunCame, at))
	}
	return nil
}

// sameApplication reports whether nobody deployed or stopped the application
// between two looks. TechnoCore may have given it another size, or more copies.
func sameApplication(a, b cluster.DeploymentState, app string) bool {
	return a.Present == b.Present && a.Origin == b.Origin && a.PartOf == b.PartOf && a.Images[app] == b.Images[app] &&
		a.Images[translate.DoorContainer] == b.Images[translate.DoorContainer] && stoppedApplication(a) == stoppedApplication(b)
}

// whyNot is the operator's words for a Pod that did not get ready.
func (o *opener) whyNot(ctx context.Context, cause error) error {
	at, limit := o.at(), minutes(rolloutTimeout)
	if ctx.Err() != nil || !errors.Is(cause, kube.ErrRolloutStalled) && !errors.Is(cause, kube.ErrTimedOut) {
		return fmt.Errorf("wait for %s with the app's door: %w", at, cause)
	}
	why, found, err := o.cl.WhyNotReady(ctx, at.namespace, at.app)
	word := ""
	if why.Reason != "" {
		word = ": " + why.Reason
	}
	if why.Last != "" {
		word += ", and before that: " + why.Last
	}
	var text error
	switch {
	case err != nil || !found:
		text = fmt.Errorf(msgAddPodWaits, at, limit, "")
	case why.DoorAlone && why.AppLast != "":
		text = fmt.Errorf(msgAddEnds, at, why.AppLast, applicationPort)
	case why.DoorAlone:
		text = fmt.Errorf(msgAddNoAnswer, at, applicationPort)
	case why.Container == "":
		text = fmt.Errorf(msgAddPodWaits, at, limit, word)
	default:
		text = fmt.Errorf(msgAddWaits, terminalText(why.Container), at, limit, word)
	}
	return withKind(kindRolloutStalled, text)
}

// start brings the parts that run for all sites: the certificate renewer, and
// the visitors' entrance with its load balancer.
func (o *opener) start(ctx context.Context) error {
	if o.newLease {
		if err := o.apply(ctx, "make the keys between TechnoCore and the visitors' entrance", func() ([]byte, error) { return deploy.RenderLeaseKeys(o.keys.lease) }); err != nil {
			return err
		}
	}
	o.started = true
	if err := o.apply(ctx, "start the certificate renewer", func() ([]byte, error) { return o.renewer(o.work.record) }); err != nil {
		return err
	}
	if err := o.apply(ctx, "start the visitors' entrance", func() ([]byte, error) { return o.entrance(o.work.record) }); err != nil {
		return err
	}
	o.work.say("waiting until the load balancer has the address %s (up to %d minutes)", o.address, minutes(publicWait))
	switch got, err := o.cl.WaitExternalIP(ctx, routes.Namespace, deploy.Entrance, publicWait); {
	case err != nil && ctx.Err() == nil && errors.Is(err, kube.ErrTimedOut):
		return o.takeBack(ctx, &wrongAddress{withKind(kindTimeout, fmt.Errorf(msgAddNoBalancer, minutes(publicWait)))})
	case err != nil:
		return fmt.Errorf("wait for the load balancer's address: %w", err)
	case got != o.address:
		return o.takeBack(ctx, &wrongAddress{withKind(kindClusterRejected, fmt.Errorf(msgAddOtherAddress, terminalText(got), o.address))})
	}
	return nil
}

// wrongAddress ends an opening whose reserved address may be gone.
type wrongAddress struct{ error }

func (e *wrongAddress) Unwrap() error { return e.error }

// lead writes the route: from here on visitors come.
func (o *opener) lead(ctx context.Context) error {
	at := o.at()
	app := o.decision.workload.state
	if o.replaced != nil {
		app = *o.replaced
	}
	if err := o.still(ctx, app); err != nil {
		return err
	}
	record, version, err := readRoutes(ctx, o.cl)
	if err != nil {
		return err
	}
	if record.Revision != o.work.record.Revision {
		return withKind(kindClusterRejected, refuse(errRecordMoved, msgRecordMoved, o.work.meta.Name))
	}
	next, err := record.Next(routes.Open(o.request.hostname, o.path()))
	if err != nil {
		return err
	}
	if err := o.work.writeRecord(ctx, next, version); err != nil {
		return err
	}
	o.open = true
	o.work.say("https://%s leads to %s now. Waiting until the visitors' entrance lets somebody in (up to %d minutes)", o.request.hostname, at, minutes(servedWait))
	return nil
}

// takeBack takes away what a failed opening started, as 'publish rm' does it, and
// gives back the failure. When the record is no longer this command's, another
// one may have opened a site in those minutes, and nothing is touched.
func (o *opener) takeBack(ctx context.Context, why error) error {
	if ctx.Err() != nil {
		return why
	}
	hostname := o.request.hostname
	left := o.work.ours(ctx)
	if left == nil {
		o.work.say("https://%s does not open. Taking away what was started for it", hostname)
		o.work.shut, o.work.failed = map[appAt]shutting{}, nil
		o.work.was = closed{paths: []openPath{{hostname, o.path()}}}
		o.work.lookAtEntrance(ctx)
		left = o.work.finish(ctx, hostname)
		left = errors.Join(append(o.work.failed, left)...)
	}
	if left != nil {
		return inBothWords(why, func(err error) error {
			return fmt.Errorf("%w. "+msgAddNotTakenBack, err, left)
		})
	}
	o.clean = true
	return inBothWords(why, func(err error) error { return fmt.Errorf("%w. "+msgAddTakenBack, err) })
}

// ---------------------------------------------------------------- the command's second half

// asks shows the plan and asks. The agreement is a question of its own.
func (c *publishAddCommand) asks(env *Env, meta *config.InstanceMetadata, p preparedAdd, b plan.Bound, images publicImages, seen []string) (bool, error) {
	printFacts(env.Err, meta.Name, b.Facts)
	for _, s := range seen {
		fprintln(env.Err, terminalText(s))
	}
	for _, dec := range images.all() {
		if err := c.deployer.of(dec.component).buildConsent(env, dec); err != nil {
			return false, err
		}
	}
	questions := []string{fmt.Sprintf(msgAddQuestion, p.request.hostname, p.request.at())}
	if p.newAccount() && p.agreement != "" {
		questions = []string{fmt.Sprintf(msgAddAgreement, p.decision.authority.Name, p.agreement), questions[0]}
	}
	return asksAll(env, questions)
}

// applicationPort is where an application answers (the README's Containerfile
// contract). concourse/cmd/concourse-door has the same number.
const applicationPort = 8080

const (
	msgAddAgreement = "The certificate authority %s makes certificates only for somebody who accepts its agreement: %s\nDo you accept it?"
	msgAddQuestion  = "Open https://%s to everybody on the internet, leading to %s?"
)

// again reads the instance as the writer and refuses when the command would no
// longer do what the operator answered.
func (c *publishAddCommand) again(ctx context.Context, env *Env, meta *config.InstanceMetadata, cl publicWriter, r addRequest, options []plan.Option,
	images publicImages, shown plan.Bound, mode consentMode) (preparedAdd, error) {
	if err := reloaded(env, meta); err != nil {
		return preparedAdd{}, err
	}
	p, err := c.prepare(ctx, env, cl, kube.Writer, meta, r)
	if err != nil {
		return p, err
	}
	if len(p.refused) == 0 && p.decision.first != (images.all() != nil) {
		// Another command closed the last hostname, or opened a first one. The
		// images were chosen for the other case, so there is no plan with them.
		return p, changedAfterPlan(mode, msgAddMoved)
	}
	now, err := p.plan(meta, options, images)
	if err != nil {
		return p, err
	}
	return p, samePlan(shown, now, mode)
}

// push brings the images of the public parts into the instance's registry, and
// notes on this machine which they are.
func (c *publishAddCommand) push(ctx context.Context, env *Env, meta *config.InstanceMetadata, images publicImages, mode consentMode) ([]resolvedImage, error) {
	decs := images.all()
	if decs == nil {
		return nil, nil
	}
	reg, decs, err := c.deployer.realizeRegistry(ctx, env, meta.Name, meta, images.reg, mode, writerConsent(mode, true), decs...)
	if err != nil {
		return nil, err
	}
	out := make([]resolvedImage, len(decs))
	for i, dec := range decs {
		if out[i], err = c.deployer.of(dec.component).realizeAndNote(ctx, env, reg, dec); err != nil {
			return nil, err
		}
	}
	return out, updateRecord(env, meta, c.deployer.now(), func(m *config.InstanceMetadata) {
		for i, dec := range decs {
			recordSystemImage(m, dec.component.Name, out[i].Record)
		}
	})
}

// stillCosts is what a first opening that came to nothing leaves behind, and ""
// when the operator reserved no address for it.
func (p preparedAdd) stillCosts(meta *config.InstanceMetadata) string {
	name, _ := addressName(p.side.record, meta.Public)
	known, _ := meta.Public.Of(name)
	if !p.decision.first || known.Address == "" {
		return ""
	}
	return fmt.Sprintf(msgAddCosts, known.Address, meta.Name)
}

// opens does everything after the yes. open says that the route is there, so
// what is wrong then is no opening that came to nothing.
func (c *publishAddCommand) opens(ctx context.Context, env *Env, meta *config.InstanceMetadata, cl publicWriter, p preparedAdd, images publicImages, mode consentMode) (open bool, err error) {
	pushed, err := c.push(ctx, env, meta, images, mode)
	if err != nil {
		return false, err
	}
	o, err := p.opening(meta, images)
	if err != nil {
		return false, err
	}
	if o.keys, err = madeKeys(); err != nil {
		return false, err
	}
	if pushed != nil {
		o.doorImage, o.entranceImage, o.renewerImage = pushed[0].Ref, pushed[1].Ref, pushed[2].Ref
	}
	if o.decision.first {
		if o.credible, err = madeCredential(); err != nil {
			return false, err
		}
		if o.keys.account, err = c.account(ctx, env, meta, p, writerConsent(mode, true)); err != nil {
			return false, err
		}
	} else if err := c.takeOver(env, meta, p); err != nil {
		return false, err
	}

	state, _ := p.side.guard.site()
	w := &opener{opening: o, cl: cl, interval: p.side.interval, wasClosed: state == lease.Closed,
		work: &closing{cl: cl, meta: meta, now: c.deployer.now, sleep: c.sleep,
			say: func(format string, a ...any) { fprintf(env.Err, format+"\n", a...) }}}
	w.recorded = func() error {
		// The record names the account now, so its key gets its lasting name. A
		// command that is stopped before this leaves it to the next one.
		return settleAccount(env.ConfigDir, meta.Name, w.work.record.ACMEAccount)
	}
	err = w.run(ctx)
	var lost *wrongAddress
	gone := errors.As(err, &lost)
	if err != nil {
		err = w.notOpen(ctx, err)
	}
	if w.open || gone {
		// A line is good for one opening, and for none when its address may be
		// gone.
		if err := c.updatePublic(env, meta, func(public *config.Public) { public.ForgetLine(o.addressName) }); err != nil && w.open {
			fprintf(env.Err, "%v\n", err)
		}
	}
	if err != nil {
		return w.open, err
	}
	err = c.result(ctx, env, meta, w)
	c.accounts().closeOthers(ctx, env, w.work)
	return true, err
}

// settleAccount is accountKeys.settle for the files as they are now.
func settleAccount(dir config.Dir, name, recorded string) error {
	keys, err := readAccountKeys(dir, name, recorded)
	if err != nil {
		return err
	}
	return keys.settle(dir, name)
}

// account gives the instance's account at the certificate authority, and opens
// one when there is none. This machine notes it before the route record names it.
func (c *publishAddCommand) account(ctx context.Context, env *Env, meta *config.InstanceMetadata, p preparedAdd, consent roleConsent) (order.Account, error) {
	keys := p.keys
	if p.side.record.ACMEAccount != "" {
		if keys.own == nil {
			return order.Account{}, withKind(kindCredentialMissing, fmt.Errorf(msgPublicNoAccountKey, meta.Name, meta.Name))
		}
		return keys.own.account, c.updatePublic(env, meta, func(public *config.Public) { public.Account = keys.own.account.Address })
	}
	key, err := c.accounts().open(ctx, env, meta, &keys, p.decision.authority, p.agreement, consent)
	if err == nil {
		err = keys.offer(env.ConfigDir, meta.Name, key)
	}
	if err != nil {
		return order.Account{}, err
	}
	return key.account, c.updatePublic(env, meta, func(public *config.Public) { public.Account = key.account.Address })
}

func (c *publishAddCommand) accounts() accountWork {
	return accountWork{authorityAt: c.authorityAt, openProvider: c.deployer.openProvider, now: c.deployer.now, sleep: c.sleep}
}

// takeOver notes on this machine the account and the address of a record that
// another machine wrote. The operator was told of both and said yes.
func (c *publishAddCommand) takeOver(env *Env, meta *config.InstanceMetadata, p preparedAdd) error {
	d := p.side.record
	if !strangeRecord(d, meta.Public, meta.Public.AccountHere()) {
		return nil
	}
	return c.updatePublic(env, meta, func(public *config.Public) {
		public.Account = d.ACMEAccount
		public.Learn(d.AddressName, d.Address)
	})
}

// notOpen is the failure of an opening, with the way on. When another command has
// written the record, that one may have opened the same hostname, or may be about
// to. This command's 'publish rm' would close the site then.
func (o *opener) notOpen(ctx context.Context, err error) error {
	if !o.announced {
		return err
	}
	name, hostname := o.work.meta.Name, o.request.hostname
	unknown := unknownRecord(err)
	if errors.Is(err, errRecordMoved) && !o.clean {
		now, unread := o.work.present(ctx)
		if unread != nil || now.Revision != o.work.record.Revision {
			var to routes.Path
			if unread == nil {
				to, o.open = pathOf(now, hostname)
			}
			return inBothWords(err, func(err error) error {
				if o.open {
					return fmt.Errorf(msgAddByOther, err, hostname, openPath{hostname, to}.at(), name)
				}
				return fmt.Errorf(msgAddNotByUs, hostname, err, name)
			})
		}
	}
	return inBothWords(err, func(err error) error {
		text, args := msgAddNotOpen+msgAddGoesOn, []any{hostname, err, name, hostname}
		switch {
		case o.clean:
			text, args = msgAddNotOpen+msgAddTryAgain, []any{hostname, err}
		case unknown:
			text = msgAddUnknown + msgAddGoesOn
		}
		if o.started && !o.clean {
			text += msgAddRunning
			args = append(args, usdText(publicFloor().Total))
		}
		return fmt.Errorf(text, args...)
	})
}

// result waits until visitors are served and says how the site stands. In those
// minutes another command may have closed the hostname, or replaced the account.
// So the DNS records are those of the route record as it is then.
func (c *publishAddCommand) result(ctx context.Context, env *Env, meta *config.InstanceMetadata, o *opener) error {
	state, wrong := o.work.ends(ctx, fmt.Sprintf(msgAddRecorded, o.request.hostname))
	record, at := o.work.record, o.decision.authority
	if now, err := o.work.present(ctx); err == nil {
		if to, open := pathOf(now, o.request.hostname); !open || (openPath{to: to}).at() != o.at() {
			return withKind(kindClusterRejected, refuse(errRecordMoved, msgAddNotAny, o.request.hostname, meta.Name))
		}
		if a, err := authority.ByAccount(now.ACMEAccount); err == nil {
			record, at = now, a
		}
	}
	r := publishAddResult{Instance: meta.Name, Hostname: o.request.hostname, Application: o.request.at(), siteState: state,
		Address: record.Address, Authority: at.Name, Browsers: at.Browsers}
	for _, d := range recordsFor(o.request.hostname, r.Address, at, record.ACMEAccount) {
		r.DNS = append(r.DNS, dnsRecord{Name: d.Name, Record: d.Record, Value: d.Value})
	}
	if err := env.Printer.Print(r); err != nil {
		return err
	}
	return wrong
}

// publishAddResult is a hostname that was opened.
type publishAddResult struct {
	Instance    string `json:"instance"`
	Hostname    string `json:"hostname"`
	Application string `json:"application"`
	Address     string `json:"address"`
	siteState
	// Authority makes the certificates. Browsers is false for the one that is for
	// tests.
	Authority string `json:"authority"`
	Browsers  bool   `json:"browsers"`
	// DNS are the records that the operator sets now.
	DNS []dnsRecord `json:"dns"`
}

func (r publishAddResult) Human(w io.Writer) error {
	b := &strings.Builder{}
	line := func(format string, a ...any) { fprintf(b, format+"\n", a...) }
	switch r.State {
	case string(lease.Open):
		line("✓ https://%s is open on instance %q and leads to %s.", r.Hostname, r.Instance, r.Application)
	case string(lease.Resting):
		line("✓ https://%s leads to %s on instance %q. Today's part of the public budget is used, so it opens at %s.", r.Hostname, r.Application, r.Instance, r.OpensAt)
	default:
		line("https://%s leads to %s on instance %q, and nobody is served yet.", r.Hostname, r.Application, r.Instance)
	}
	line("")
	line("Set these DNS records where the name is managed, and remove an AAAA record that is there:")
	for _, d := range r.DNS {
		value := d.Value
		if d.Record == "TXT" {
			value = `"` + value + `"`
		}
		line("  %s  %s  %s", d.Name, d.Record, value)
	}
	line("")
	line(msgBelowToo, r.Hostname)
	line("Visitors get no page before the certificate is there. The certificate renewer looks every minute, and orders it when the CAA and TXT records are right.")
	if !r.Browsers {
		line("The certificates come from %s, which is for tests. Every browser warns of them.", r.Authority)
	}
	line("'farcast publish check %s' says how far it is.", r.Instance)
	_, err := io.WriteString(w, b.String())
	return err
}
