package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/components"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/fatline/deploy"
	"github.com/sofmon/farcast/fatline/identity"
)

// redeployCommand re-renders and re-applies FatLine's workload for an instance
// that is already connected.
//
// It exists because the alternative was destroying the instance. FatLine is the
// instance's network boundary, so a security fix in it — or in the workload that
// runs it — has to be rollable-out on its own; before this command the only
// supported way to change either was `release` plus a reinstall, which takes the
// whole instance with it. That is not a price anyone should pay to fix the thing
// guarding their data, so the operator reaches for the reinstall late, which is
// precisely the wrong incentive on a security boundary.
//
// What it deliberately does *not* touch is the carrier and the per-instance CA.
// Those are `connect`'s: the load balancer is the standing cost (ADR 0005) and
// the CA is the sovereign trust root, and neither should move because someone
// rolled a new image.
//
// After the tunnel it starts everything public anew, where something is
// (redeploypublic.go, redeployparts.go): a fix in the entrance, the door or the
// renewer has to reach a running site too.
//
// The two certificates of the tunnel it makes new every time, from that CA:
// FatLine's and the operator's. They last 90 days, and nothing else renews them.
// Every time, and not only near an end, so that a plan does not depend on the
// date (docs/design/instance-certificates-design.md).
type redeployCommand struct {
	// The same image-resolution and cluster-apply machinery connect uses. Shared
	// rather than copied so the two commands cannot drift on where the
	// instance's network boundary gets its code from (ADR 0007).
	fatlineDeployer

	newReader func(clusterRef) (publicReader, error)     // default: publishReaderDefault
	sleep     func(context.Context, time.Duration) error // default: sleepContext
	readWait  time.Duration                              // default: publicReadWait
}

func newRedeployCommand() *redeployCommand {
	c := &redeployCommand{}
	c.ensureDefaults()
	return c
}

func (c *redeployCommand) ensureDefaults() {
	c.fatlineDeployer.ensureDefaults()
	if c.newReader == nil {
		c.newReader = publishReaderDefault
	}
	if c.sleep == nil {
		c.sleep = sleepContext
	}
	if c.readWait == 0 {
		c.readWait = publicReadWait
	}
}

func (*redeployCommand) Name() string { return "redeploy" }
func (*redeployCommand) Synopsis() string {
	return "Re-apply FatLine's workload, and start everything public anew"
}

func (*redeployCommand) Usage() string {
	return strings.TrimSpace(`
Usage: farcast redeploy <instance> [flags] [--plan | --confirm <digest>]

Re-render and re-apply FatLine's workload for an instance that is already
connected: resolve FatLine's and Shrike's images exactly as connect does (the
images this farcast carries, pushed into the instance's own registry when the
version tag does not already hold them), render the workload for the carrier
the instance is already bound to, apply it, and wait for the rollout. Use it to
roll out a FatLine fix without destroying the instance.

It decides both images before it asks anything, reading the instance's
recorded registry as the instance's reader, once 'farcast reader grant' has
verified it and granted it the registry; where no reader may, it looks
nothing up there, keeps a recorded build as recorded and pushes the image
this farcast carries, which the writer looks up only after the yes,
stopping before anything is pushed if a kept build is gone. --yes reads it
as the writer. It ensures the registry, pushes and builds only once the
change is confirmed, as the writer. On an instance
that records no registry it plans one to be created: nothing is looked up,
the images are pushed or built, and the registry is created only once the
change is confirmed, before anything is pushed.

In a terminal the instance's writer opens only once the change is confirmed;
--yes is the writer's consent, given up front. The writer applies the
workload as the route the instance's record names: on fallback 3 the
installer's key in credentials.yaml (the Google-made key 'farcast install
--google-made-key' stored); on the certificate route this machine's writer
certificate, an mTLS exchange at Google's STS and then generateAccessToken
as the writer's account. The registry's ensure and the pushes are the writer's, so on a
record whose writer is on neither of those two routes a redeploy is refused
before the writer opens.

A release farcast keeps an operator-built image (--source) recorded for this
instance until --embedded or --source is passed, and an image another farcast
version deployed too: replacing either is said, and needs --embedded. A farcast
built from source carries no images. With no --source, it keeps an operator or
development build recorded for this instance, and compiles any image it does
not keep from a farcast checkout on this machine with its Go, after its build
confirmation (which --yes answers), recording it as a development build.

--fatline-image deploys FatLine's image exactly as given, with nothing looked
up or pushed for it. When the registry the instance records cannot be read
(its reader refused, or the provider not opened), Shrike is then
not deployed, and the command says so. That is a break-glass step, taken
interactively or with --yes only: --plan and --confirm never deploy FatLine
without Shrike, and on an instance that records no registry it is no step
at all, since that registry is created only once the change is confirmed.
A registry whose ensure fails after the change is confirmed, recorded or
to be created, refuses the redeploy, with nothing pushed or deployed.
Otherwise Shrike's image, and those of the public parts, are still resolved as
above, so --embedded beside it replaces these alone, and needs the registry.

Every redeploy makes the tunnel's two certificates new, FatLine's and this
machine's own. They last 90 days, and nothing else renews them. FatLine
restarts for it, so connections that are open through it end once. The new
ones are saved on this machine only after FatLine runs with them. Until then
the old ones work, and if the command stops halfway, running it again repairs
the rest. A redeploy does not use the tunnel, so it also works after the
certificates have ended.

It never provisions a carrier and never makes a new certificate authority —
those stay 'farcast connect's job — so the public endpoint does not change, and
nothing new becomes billable but a public part that somebody deleted, whose
price is in the question. The instance must already be connected.

When something is public on the instance ('farcast publish'), the command then
starts everything public anew with the images this farcast has: the certificate
renewer, the app's door in every public application, the keys between
TechnoCore and the visitors' entrance, and the entrance itself. The old copy of
an application or of the entrance serves visitors until the new one is ready.
What is stopped stays stopped. A part that somebody deleted comes back. When
the new entrance does not start, the old one is put back. This can take half an
hour or more, and when it is stopped on the way, the same command does
everything again.

The instance's reader looks at the public side before the question, so 'farcast
reader grant' must have verified it. --yes covers the private tunnel alone, and
the command then says that the public side was left as it is. It is left alone
too when TechnoCore does not look at the instance, or when the record of what
is public cannot be used. The tunnel is redeployed all the same, and the
command ends with an error that says why. ` + warnsOfPublic + `

It re-applies even when the image digest is unchanged, because a fix can live
in the workload template rather than in the image; it says so plainly when that
is what happened.

Flags:
  -y, --yes         The writer's consent: skip the confirmation of what will
                    change and, for --source or a source build, the build
                    confirmation (required non-interactively, unless --plan
                    and then --confirm). It never implies --embedded, and it
                    leaves everything public as it is
  --fatline-image   FatLine image to deploy, digest-pinned
                    (repository@sha256:…) (default: the image this farcast
                    carries, pushed to the instance registry's system/fatline)
  --source <dir>    farcast checkout to build the images from with this
                    machine's Go (a release farcast needs none); recorded as
                    operator-built
  --embedded        Deploy the images this farcast carries, replacing an
                    operator-built image or one another farcast version
                    deployed (never implied by --yes). Beside --fatline-image
                    it governs every other image, and not FatLine's
  --plan            Print what this redeploy would do, and change nothing:
                    each image and where it comes from, its registry calls,
                    each document it would apply, and what it would print,
                    with the plan's digest. It reads the instance's recorded
                    registry as the instance's reader, where 'farcast reader
                    grant' granted it the registry, and otherwise nothing
                    there, the CA certificate on this machine (never its key),
                    and what is public in the cluster, as the instance's
                    reader too; on a record that names no registry it
                    plans the registry's creation and reads none. It never
                    plans FatLine without Shrike
  --confirm <digest>
                    Do exactly the plan with that digest, asking nothing, and
                    refuse, having written nothing, if anything it binds has
                    changed since. Its plan is the consent: one that lists the
                    replacement of an image another farcast version deployed
                    replaces it, with or without --embedded

A plan binds a source build's checkout directory and Go, not what the checkout
holds when --confirm runs.

With --output json the command prints one JSON result and never prompts.`)
}

func (c *redeployCommand) SetFlags(fs *flag.FlagSet) {
	c.setYesFlag(fs, "the writer's consent: skip the change confirmation and, for --source or a source build, the build confirmation")
	c.setImageFlags(fs)
	c.consent.register(fs)
}

// msgInspectFatline is redeploy's hint after a rollout that did not complete:
// the instance. The crashed container is the one --previous reads.
const msgInspectFatline = "Inspect it with: farcast logs %s fatline --previous"

// msgRedeployYes is redeploy's refusal without a terminal and without --yes:
// the change it would make (describeRedeploy), and the two routes that need
// no terminal. Since ADR 0024 M3b.9 a record that names no registry has a
// plan too (a registry to be created), so it is refused in the same words.
const msgRedeployYes = "%s; pass --yes to confirm" + consentSuffix

// preparedRedeploy is every decision a redeploy executes, made once by its
// plan (ADR 0023 M2.6, A23-36): interactive runs, --yes and --confirm all
// execute from it. A redeploy never mints a CA: its identity decision only
// loads, and the two leaves are made new from what it loads (renewLeaves).
type preparedRedeploy struct {
	identity identityDecision
	// carrier is the carrier the instance is bound to, which the workload is
	// rendered for, and previous the image the record says FatLine runs.
	carrier  deploy.Carrier
	previous string
	workloadImages
	// public is the public side, which is started anew after the tunnel.
	public publicPart
}

func (c *redeployCommand) Run(ctx context.Context, env *Env, args []string) (err error) {
	// A 403 the writer met says whose it was, once (A20-9).
	var meta *config.InstanceMetadata
	defer func() { err = writerRefused(inOwnWords(err), meta) }()
	c.ensureDefaults()
	// The image flags are opposed intents — "deploy exactly this", "build from
	// here and deploy that", "deploy what this farcast carries" — so accepting
	// two for the same image would mean silently honouring one. Naming the
	// conflict beats guessing. --fatline-image and --embedded are not such a
	// pair: the first names FatLine's image, the second then governs Shrike's.
	if err := c.checkImageFlags(); err != nil {
		return err
	}
	if len(args) == 0 {
		return usagef("redeploy requires an instance name")
	}
	if len(args) > 1 {
		return usagef("redeploy takes one instance name; got %d arguments", len(args))
	}
	mode, digest, err := c.consent.mode(c.assumeYes)
	if err != nil {
		return err
	}
	name := args[0]
	// Before the record is read: a farcast whose carried components it must
	// not push is refused before anything is asked or called, in every mode,
	// --plan included, before any plan is computed (A23-10).
	if err := c.precheck(); err != nil {
		return err
	}

	meta, err = env.ConfigDir.LoadInstanceMetadata(name)
	if err != nil {
		return fmt.Errorf("no such instance %q (run 'farcast install' first): %w", name, err)
	}
	if err := recordNamed(meta, name); err != nil {
		return err
	}
	if meta.Status == config.InstanceDeleting {
		return fmt.Errorf("instance %q is being released", name)
	}
	// Redeploy replaces a workload; it does not create one. An instance that was
	// never connected has no carrier and no trust root, and inventing either
	// here would quietly duplicate connect's bootstrap — including its billable
	// half — behind a verb that promises not to.
	if !meta.FatLineDeployed || meta.Carrier == nil {
		return fmt.Errorf("instance %q has no FatLine deployment to replace — run 'farcast connect %s' first", name, name)
	}
	carrier, err := deployCarrier(meta.Carrier)
	if err != nil {
		return err
	}

	// A redeploy calls Google (the registry's ensure and the pushes, and
	// under --yes the plan's reads), so a record whose writer is on a route
	// whose Google calls farcast does not make is refused here, in
	// googleWriterRefused's words, before the writer opens (ADR 0024 M3b.8,
	// M3b.11): --yes opens the writer next, and a run in a terminal would
	// open it after a break-glass question that deploys FatLine alone.
	// --plan reads as the reader, or reads nothing there (planGoogleFor),
	// and --confirm meets the writer's own refusal where it opens, after
	// the comparison.
	if !planAnswer(mode) {
		if err := googleWriterRefused(name, meta); err != nil {
			return err
		}
	}
	// The instance's mTLS material is loaded, never minted: deciding as a
	// connected instance keeps this on the load-or-explain path, so a lost
	// trust root is reported as unrecoverable, before anything is read,
	// instead of being replaced by a CA the running FatLine has
	// never heard of. Deciding reads the CA certificate alone (A23-25), and
	// looks for the other five files without opening them, so material
	// missing one, ca.key or a leaf's key, is refused here too (A26-2).
	id, err := decideIdentity(env, name, true)
	if err != nil {
		return err
	}
	// A CA that ends before a new certificate would cannot make one, and nor can
	// a machine without the CA's key. Both are said here, before anything is
	// read, opened or asked, from the CA's certificate and a stat of the key.
	if err := identity.CheckRenewal(id.caCertPEM, c.now()); err != nil {
		return fmt.Errorf(msgRenewalRefused, name, err, name)
	}
	if held, err := env.ConfigDir.InstanceCAKeyExists(name); err != nil {
		return fmt.Errorf("check for this machine's CA key for %q: %w", name, err)
	} else if !held {
		return fmt.Errorf(msgRenewalNoKey, name)
	}

	// --yes is the writer's consent, given on the command line: it opens the
	// writer, and reads once as it, before the registry is read, or anything
	// ensured, pushed or asked (ADR 0023 M2.5, A20-10 and A20-11): an instance this
	// machine cannot write as is refused with nothing changed, and an
	// endpoint that refuses the writer refuses it before anything is
	// applied. --plan never opens it, --confirm right after the comparison
	// (A23-23), and a run in a terminal only after its questions are
	// answered (ADR 0024 M3b.8).
	var cl clusterApplier
	if mode == consentYes {
		if cl, err = c.readyWriter(ctx, env, meta, writerConsent(mode, true)); err != nil {
			return err
		}
	}

	// In a terminal or not, a writer this machine could not open is refused
	// now (writerReadyHere), before the registry is read: one
	// whose recorded endpoint, record or cluster-ca.crt the writer's open
	// refuses, one on a route this machine does not open, and one whose key
	// this machine does not hold, told by a stat. No Google load, no
	// "Warning:" or "Continuing:" line and no question or usage refusal comes
	// before the refusal, so no question is asked, and no route is offered,
	// that the writer could not carry out for those reasons; a key present
	// but unusable is found only when the writer opens. With no terminal it
	// is refused as reader grant and git-credential refuse it, in the
	// writer's own words, not as a usage error whose --yes would meet the
	// same refusal.
	if mode == consentAsk {
		if err := writerReadyHere(env, meta); err != nil {
			return err
		}
	}
	// The registry the plan reads (A23-24), or, on a record that names
	// none, one to be created, ensured only after consent (ADR 0024 M3b.9).
	// Under --yes the writer reads it, with its consent; otherwise the
	// reader, where 'reader grant' granted it the registry, or nobody, the
	// plan reading nothing there (unread, ADR 0024 M3b.11), as the record
	// alone decides: a run with no terminal too, whose refusal names the
	// change.
	// A failure stops a redeploy that needs it; with an explicit
	// --fatline-image nothing is looked up or pushed for FatLine, so an
	// interactive or --yes run on an instance whose recorded registry cannot
	// be read can still be repaired, FatLine alone. --embedded beside it
	// needs the registry for Shrike's image, and no plan deploys FatLine
	// without Shrike (A23-5).
	as := kube.Reader
	if mode == consentYes {
		as = kube.Writer
	}
	g, err := planGoogleFor(env.ConfigDir, meta, as, planConsent(mode, as), resourceRepository)
	if err != nil {
		return err
	}
	reg, err := c.registryForPlan(ctx, env, name, meta, mode, "redeploy", g)
	if err != nil {
		return err
	}

	// What is public is read as the instance's reader before anything is asked. A
	// run that asks nobody leaves it alone.
	var public publicPart
	if planAnswer(mode) || mode == consentAsk && isInteractive(env) {
		public = c.publicBefore(ctx, env, meta, reg)
	}

	p, b, err := c.plan(ctx, env, meta, carrier, id, reg, public)
	if err != nil {
		if !planAnswer(mode) {
			return p.refusal(env, c.embedded, err)
		}
		return err
	}
	switch mode {
	case consentPlan:
		return printPlanSeen(env, b, c.now(), public.seen())
	case consentConfirm:
		if err := confirmPlan(b, digest); err != nil {
			return err
		}
	}
	// What deciding the images said, once (say): before anything is asked
	// or, under --confirm, right after the comparison (A23-26). An
	// interactive or --yes run refuses a version skew there, before it says
	// the lines of the decision it refuses.
	if err := p.say(env, c.embedded || mode == consentConfirm); err != nil {
		return err
	}

	// The consent gate comes after the images are decided and before any of
	// them is pushed or built: the operator, or the plan, is asked about
	// what the apply will make the boundary run — the digest each image is
	// pinned to, or, for a source build, the checkout it is compiled from —
	// and nothing reaches the registry before the answer: not the ensure,
	// which creates a registry the record does not name (ADR 0024 M3b.9),
	// nor a push. A push changes nothing the instance runs, but it is a write
	// to the one place the instance runs code from, so it waits for consent
	// like the apply. With no terminal and no answer the questions refuse,
	// having read the registry the change's line names, if the record names
	// one, and opened nothing of the writer.
	if mode != consentConfirm {
		if err := c.consented(env, meta, p); err != nil {
			return err
		}
	}
	if mode != consentYes {
		// The writer opens only once every question is answered yes, and
		// reads once as it before anything is pushed or applied (ADR 0024
		// M3b.8).
		if cl, err = openConfirmed(ctx, env, meta, b, mode, writerConsent(mode, true), c.newCluster); err != nil {
			return err
		}
	}
	if p.public.work != nil {
		if p, err = c.again(ctx, meta, cl, p, b, mode); err != nil {
			return err
		}
	}

	// The new certificates are made now, in memory, so a CA key that cannot make
	// them is found before anything is pushed.
	mtls, err := renewLeaves(env, name, p.identity, mode)
	if err != nil {
		return err
	}
	until, err := identity.EndOf(mtls.ClientCertPEM)
	if err != nil {
		return err
	}
	// A redeploy is how an instance connected before the monitor shipped gets
	// one: the sidecar's image is decided the same way FatLine's is, and
	// pushed if the registry does not have it yet.
	resolved, shrike, images, err := c.realizeWorkloadImages(ctx, env, name, meta, p.workloadImages, mode)
	if err != nil {
		return err
	}
	img, previous := resolved.Ref, p.previous

	manifests, err := renderWorkload(img, shrike.Ref, p.carrier, mtls)
	if err != nil {
		return err
	}

	if isInteractive(env) || env.Verbose {
		fprintf(env.Err, "Re-applying FatLine's workload to %q…\n", name)
	}
	if err := cl.Apply(ctx, manifests); err != nil {
		return fmt.Errorf("re-apply FatLine: %w", err)
	}

	// The recorded digest is what the instance is *running*, so it is written
	// only once the rollout has actually succeeded. Connect records its own
	// deploy before waiting, but for the opposite reason: there it is racing to
	// record a billable load balancer. Nothing new becomes billable here, and
	// the Deployment carries two replicas under the default rolling strategy,
	// which at two adds a new pod before it removes an old one
	// (maxUnavailable rounds to 0, maxSurge to 1) — so a rollout that fails
	// leaves the *previous* image still serving. Recording early would name
	// an image that never served a byte, on the exact path this command
	// exists for: a deploy that crash-loops.
	if err := cl.RolloutStatus(ctx, deploy.DefaultNamespace, deploy.DefaultName, fatlineRolloutTimeout); err != nil {
		if previous != "" {
			fprintf(env.Err, "The rollout did not complete; %s is still the image serving traffic.\n", previous)
			fprintf(env.Err, msgInspectFatline+"\n", name)
		}
		return fmt.Errorf("FatLine rollout: %w", err)
	}

	recordDeployedImage(meta, img)
	recordSystemImage(meta, components.FatLine.Name, resolved.Record)
	recordSystemImage(meta, components.Shrike.Name, shrike.Record)
	meta.UpdatedAt = time.Now().UTC()
	if err := env.ConfigDir.SaveInstanceMetadata(name, meta); err != nil {
		fprintf(env.Err, "Warning: %s is running, but recording that locally failed: %v\n", img, err)
		fprintf(env.Err, "Local state still names the previous image; re-run 'farcast redeploy %s' to converge it.\n", name)
	}

	// Only now, when FatLine runs with its new certificate, do the new ones take
	// the place of the old. A failure is an error and no warning: this machine
	// goes on with a certificate that the command was to replace.
	if err := env.ConfigDir.SaveRenewedLeaves(name, mtls); err != nil {
		return fmt.Errorf(msgRenewalUnsaved, name, err, name)
	}

	result := redeployResult{
		Name:              name,
		Carrier:           meta.Carrier.Type,
		Endpoint:          meta.Carrier.Endpoint,
		Registry:          registryPrefix(meta),
		PreviousImage:     previous,
		Image:             img,
		ImageChanged:      previous != "" && previous != img,
		CertificatesUntil: until.UTC().Format(time.DateOnly),
		Status:            "redeployed",
	}
	// The tunnel is done, whatever becomes of the public side.
	var unfinished error
	result.Public, unfinished = c.publicSide(ctx, env, meta, cl, p.public, images, mode)
	if err := env.Printer.Print(result); err != nil && unfinished == nil {
		return err
	}
	return unfinished
}

const (
	// msgRenewalRefused is redeploy's refusal when the instance's CA ends too
	// soon to make a certificate.
	msgRenewalRefused = "instance %q: %w — 'farcast release %s', then 'farcast install'"
	// msgRenewalNoKey is redeploy's refusal on a machine whose ca.key is empty,
	// which is how farcast stores material without that key.
	msgRenewalNoKey = "this machine holds no CA key for %q, so it cannot make the tunnel's certificates new; redeploy from the machine that installed the instance"
	// msgRenewalUnsaved is a redeploy that is done in the cluster and could not
	// save its certificates here.
	msgRenewalUnsaved = "FatLine runs on %q with its new certificate, but the new ones could not be saved on this machine: %w; the old one still works until its own end; run 'farcast redeploy %s' again"
	// msgRenewal is what redeploy says of the certificates before its question.
	msgRenewal = "It also makes the tunnel's two certificates new, which restarts FatLine: connections that are open through it end once."
)

// renewLeaves is the material a redeploy applies: the instance's CA as this
// machine holds it, and FatLine's and the operator's certificates made new from
// it. It saves nothing. The CA's key is used here and goes no further.
func renewLeaves(env *Env, name string, dec identityDecision, m consentMode) (config.MTLSMaterial, error) {
	held, err := realizeIdentity(env, name, dec, m)
	if err != nil {
		return config.MTLSMaterial{}, err
	}
	fresh, err := identity.Renew(held.CACertPEM, held.CAKeyPEM, name)
	if err != nil {
		return config.MTLSMaterial{}, fmt.Errorf("renew the tunnel's certificates of %q: %w", name, err)
	}
	return toConfigMTLS(fresh), nil
}

// plan is redeploy's plan (design §9.4, A23-36): FatLine's and Shrike's
// images, the registry's cloud facts (the ensure, then the pushes), each
// document of FatLine's workload rendered for the instance's carrier over
// placeholder leaves and the instance's real CA certificate, the two
// certificates it makes new with the restart that this brings, everything
// public that is started anew, and its notices. It reads the record, the CA
// certificate (never ca.key, never a server key) and, through reg, the
// registry; it writes nothing, and reads no terminal. The public side was read
// before it (publicBefore). redeploy has no block.
//
// On an error the prepared decisions hold what was decided before it, so an
// interactive or --yes run says what it always said first (refusal).
func (c *redeployCommand) plan(ctx context.Context, env *Env, meta *config.InstanceMetadata, carrier deploy.Carrier,
	id identityDecision, reg *registryAccess, public publicPart) (preparedRedeploy, plan.Bound, error) {
	p := preparedRedeploy{identity: id, carrier: carrier, previous: deployedImage(meta), public: public}
	var err error
	if p.workloadImages, err = c.decideWorkloadImages(ctx, env, reg, meta); err != nil {
		return p, plan.Bound{}, err
	}
	if public.work != nil {
		if p.public.images, err = c.decidePublicImages(ctx, env, reg, meta); err != nil {
			return p, plan.Bound{}, err
		}
		p.more = p.public.images.all()
		for _, dec := range p.more {
			p.printed = append(p.printed, dec.said()...)
		}
	}
	b, err := p.bound(c, meta)
	return p, b, err
}

// bound is the plan of what was decided. It reads nothing.
func (p preparedRedeploy) bound(c *redeployCommand, meta *config.InstanceMetadata) (plan.Bound, error) {
	identity, uid := p.public.identity()
	b := newBound("redeploy", meta, identity, uid)
	b.Options = sortedOptions(c.imageOptions())
	writes, err := p.writeFacts(p.carrier, placeholderMTLS(meta.Name, p.identity))
	if err != nil {
		return plan.Bound{}, err
	}
	public, err := p.public.facts(meta)
	if err != nil {
		return plan.Bound{}, err
	}
	facts := append(p.imageFacts(meta), leafMints(meta.Name)...)
	facts = append(facts, plan.RestartFact{Type: plan.TypeRestart, Component: components.FatLine.Name, Because: plan.RestartBecause})
	facts = append(facts, p.cloudFacts(meta)...)
	facts = append(facts, writes...)
	notices := p.noticeFacts()
	for _, f := range public {
		if _, ok := f.(plan.NoticeFact); ok {
			notices = append(notices, f)
		} else {
			facts = append(facts, f)
		}
	}
	b.Facts = append(facts, notices...)
	return withIdentityRoute(b, meta), nil
}

// consented is an interactive or --yes run's consent to its plan, asked from
// it: a component another farcast version deployed is refused unless
// --embedded was given, before anything is asked (ADR 0023 decision 4; --yes
// never implies it), as say already refused it, before its lines; then each
// build, and then the change, in the order the questions came before the
// decisions were split from the pushes. Nothing is built or pushed until
// every answer is in.
func (c *redeployCommand) consented(env *Env, meta *config.InstanceMetadata, p preparedRedeploy) error {
	if err := p.skewRefusal(c.embedded); err != nil {
		return err
	}
	if err := c.buildConsents(env, p.workloadImages); err != nil {
		return err
	}
	ok, err := c.confirm(env, meta, p)
	if err != nil {
		return err
	}
	if !ok {
		fprintln(env.Err, "Aborted.")
		return errors.New("redeploy not confirmed")
	}
	return nil
}

// confirm is redeploy's consent gate.
//
// It is deliberately *not* a cost gate. The load balancer already exists and a
// redeploy makes nothing new billable, but for a part of the public side that is
// gone and comes back, which has its price in the question
// (docs/design/concourse-p310-design.md). So re-asking the ~$18/mo question here
// would spend the credibility of the one prompt that guards real money (ADR
// 0005) on an answer that is always "yes, nothing changes". What it asks about
// instead is the change itself: which image the instance's network boundary is
// about to be told to run, as the plan decided it. --yes waives it; a
// non-interactive session without --yes is a usage error, the same shape as
// connect's gates, which names the plan's route too.
func (c *redeployCommand) confirm(env *Env, meta *config.InstanceMetadata, p preparedRedeploy) (bool, error) {
	if c.assumeYes {
		return true, nil
	}
	change := describeRedeploy(meta.Name, p.previous, p.fatline)
	if !isInteractive(env) {
		return false, usagef(msgRedeployYes, change)
	}
	fprintf(env.Err, "%s.\n%s\n", change, msgRenewal)
	question, err := p.public.asks(env.Err, meta)
	if err != nil {
		return false, err
	}
	return newPrompter(env.In, env.Err).yesNo(question)
}

// describeRedeploy states what the redeploy will do, from FatLine's image as
// the plan decided it, in one line used both by the prompt and by the usage
// error that stands in for it when nobody is there to answer.
//
// An unchanged digest is stated plainly rather than treated as a no-op: the
// failure this command was built for was a change to the workload *template* —
// an mTLS Secret the container could not read — with the image byte-identical,
// so a redeploy that stopped at "nothing to do" would be useless for the exact
// case it exists for.
//
// A source build's digest exists only once it is built, which is after the
// question, so the line names the checkout it is compiled from instead
// (A23-36).
//
// The images and the checkout are the record's and argv's, so each goes
// through terminalText: printable text is unchanged.
//
// Under a registry to be created (ADR 0024 M3b.9) the image has no
// reference yet: the line names it by its path and digest, in the
// instance's registry created after the yes (msgBuildToCreate).
func describeRedeploy(name, previous string, fl imageDecision) string {
	was := terminalText(previous)
	if fl.builds() {
		dir := terminalText(fl.source.dir)
		if previous == "" {
			return fmt.Sprintf("this redeploys %q with a source build of %s; local state does not record what it runs today", name, dir)
		}
		return fmt.Sprintf("this replaces the image %q runs: %s → a source build of %s, pushed once it is built", name, was, dir)
	}
	img, shown := fl.target, terminalText(fl.target)
	if fl.unregistered {
		img, shown = "", fmt.Sprintf("%s@%s in %s", fl.component.ImagePath, terminalText(fl.art.Manifest), msgBuildToCreate)
	}
	switch previous {
	case "":
		return fmt.Sprintf("this redeploys %q with %s; local state does not record what it runs today", name, shown)
	case img:
		return fmt.Sprintf("%q already runs %s — image unchanged; re-applying the workload template", name, shown)
	default:
		return fmt.Sprintf("this replaces the image %q runs: %s → %s", name, was, shown)
	}
}

type redeployResult struct {
	Name          string `json:"name"`
	Carrier       string `json:"carrier"`
	Endpoint      string `json:"endpoint"`
	Registry      string `json:"registry,omitempty"`
	PreviousImage string `json:"previous_image,omitempty"`
	Image         string `json:"image"`
	ImageChanged  bool   `json:"image_changed"`
	// CertificatesUntil is the day on which the tunnel's two new certificates end.
	CertificatesUntil string `json:"certificates_until"`
	Status            string `json:"status"`
	// Public is there when something is or was public on the instance.
	Public *redeployedPublic `json:"public,omitempty"`
}

func (r redeployResult) Human(w io.Writer) error {
	fprintf(w, "✓ redeployed FatLine to %q\n", r.Name)
	fprintf(w, "  carrier:     public mTLS NLB  %s (unchanged)\n", r.Endpoint)
	if r.Registry != "" {
		fprintf(w, "  registry:    %s\n", r.Registry)
	}
	switch {
	case r.PreviousImage == "":
		// Nothing recorded to compare against, so claiming "unchanged" would be
		// a guess dressed as a fact.
		fprintf(w, "  image:       %s\n", r.Image)
	case r.ImageChanged:
		fprintf(w, "  previous:    %s\n", r.PreviousImage)
		fprintf(w, "  image:       %s\n", r.Image)
	default:
		fprintf(w, "  image:       %s (unchanged; the workload template was re-applied)\n", r.Image)
	}
	fprintf(w, "  tunnel:      both certificates are new, until %s\n", r.CertificatesUntil)
	fprintln(w, "  rollout:     complete")
	if r.Public != nil {
		r.Public.human(func(format string, a ...any) { fprintf(w, format+"\n", a...) })
	}
	return nil
}
