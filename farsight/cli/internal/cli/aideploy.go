package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	aldeploy "github.com/sofmon/farcast/allthing/deploy"
	"github.com/sofmon/farcast/datasphere"
	"github.com/sofmon/farcast/farsight/cli/internal/components"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/fatline/identity"
)

// aiDeployCommand is 'farcast ai deploy': AllThing's gateway, its two leaves and
// its storage scope. It is built as kernel deploy is, plan, question, writer,
// and mints and hands over the scope as run does an application's.
type aiDeployCommand struct {
	deployer fatlineDeployer
	image    string

	// newPlanReader opens what a plan made before the consent reads the key pin
	// and farcast-system's uid through: the instance's reader, and never the
	// writer. openPinPlanReader when unset.
	newPlanReader func(clusterRef) (pinPlanReader, error)
	// newKeyholder opens the keyholder's replicas, which the new scope is
	// handed to; openKeyholderDefault when unset.
	newKeyholder keyholderOpener
	// newPinStore reaches the key pin; nil reaches it through the writer.
	newPinStore pinStoreOpener
}

func (c *aiDeployCommand) ensureDefaults() {
	c.deployer.ensureDefaults()
	if c.newPlanReader == nil {
		c.newPlanReader = openPinPlanReader
	}
	if c.newKeyholder == nil {
		c.newKeyholder = openKeyholderDefault
	}
}

func (*aiDeployCommand) Name() string { return "deploy" }
func (*aiDeployCommand) Synopsis() string {
	return "Deploy AllThing's gateway, with an identity and a storage scope of its own"
}

func (*aiDeployCommand) Usage() string {
	return strings.TrimSpace(`
Usage: farcast ai deploy <instance> [--allthing-image REF@sha256:… | --source DIR | --embedded] [-y]
                          [--plan | --confirm <digest>]

Deploy AllThing's gateway into an instance: the one small workload that
applications and these commands ask, and that plans when a model runs. It
starts no GPU and deploys no model.

It needs an instance that is connected, with its keyholder and its kernel
deployed, the kernel metering farcast-system, and this machine must hold the
instance's CA key and its keys.yaml: 'farcast connect', 'farcast storage
deploy' and 'farcast kernel deploy' come first.

The first deploy mints a storage scope for AllThing in keys.yaml, raises the
instance's key pin to require it, and hands it to the keyholder replicas that
serve. It unseals none that is sealed: it says so, deploys the gateway all the
same, and names the 'farcast storage unseal' that hands the scope over. Every
keeper enrolled before it must be enrolled again, and the lines that do it are
printed. Back keys.yaml up again. A later deploy mints no scope. Where an
earlier one was cut short, it raises the pin and hands the scope over; a tunnel
that is down is a warning then, and the gateway is deployed all the same.

It mints nothing with a keyring that is behind the instance's key pin, or where
the keyholder serves a scope for AllThing that keys.yaml lacks, because a second
one could never be joined with the first. 'farcast storage key export' on the
machine that has it, and 'farcast storage key import' here, bring it over.

Every deploy gives the gateway new certificates, which restarts it. They last
90 days and nothing else renews them; 'farcast ai status' says when they are
about to lapse.

Its image is the one this farcast carries, pushed into the instance's own
registry when the version tag does not already hold it. --allthing-image
deploys a digest-pinned image as given; --source builds one from a farcast
checkout with this machine's Go and records it as operator-built, which later
deploys keep until --embedded or --source. A release farcast replaces an image
another farcast version deployed only with --embedded.

It reads the cluster and decides the image before it asks anything with a
reader route, and after the yes on an instance with none (install's record).
It reads the instance's recorded registry as the instance's reader, once
'farcast reader grant' has verified it and granted it the registry; where no
reader may, the plan looks nothing up there, keeps a recorded build as
recorded and pushes the image this farcast carries, and the writer looks them
up after the yes, stopping before anything is pushed if a kept build is gone.
--yes, and the yes on an instance with no reader route, read it as the writer.
On an instance that records no registry, its plan names one to be created:
nothing is looked up, the image is pushed or built, and the registry is
created only once the deploy is confirmed, in every run, before anything is
pushed.

` + askUsage + `
` + googleRouteUsage + `

` + writerUsage + `

--plan prints what the deploy would do, and changes nothing: the gateway's
cost against the cost limit and the instance's floor with it, the image and
where it comes from, the registry calls, the scope it would mint, the key pin
where it does not require that scope yet, the certificates, each document it
would apply, and what it would print, with the plan's digest. It reads the
cluster as the instance's reader, which 'farcast reader grant' must have
verified read-only (there is no fallback to the writer), and it opens neither
the writer nor the CA key. Which keyholder replicas take the scope is decided
when the deploy runs, outside the plan.

--confirm <digest> does exactly the plan with that digest, asking nothing,
and refuses, having written nothing, if anything it binds has changed since.
It recomputes the plan as the reader, and opens the writer only after the
comparison, refusing if the writer reaches another cluster than the one the
plan read. Its plan is the consent to replacing an image another farcast
version deployed; --yes never is, and never implies --embedded.`)
}

func (c *aiDeployCommand) SetFlags(fs *flag.FlagSet) {
	fs.StringVar(&c.image, "allthing-image", "", imageFlagUsage("AllThing", components.AllThing))
	fs.StringVar(&c.deployer.sourceDir, "source", "", "farcast checkout to build AllThing's image from with this machine's Go; recorded as operator-built")
	c.deployer.setEmbeddedFlag(fs)
	c.deployer.setYesFlag(fs, "the writer's consent: skip the cost confirmation and, for --source or a source build, the build confirmation; never implies --embedded")
	c.deployer.consent.register(fs)
}

// aiName is AllThing as the lines of its deploy name it.
const aiName = "AllThing"

// The texts of ai deploy's gates, notices and refusals.
const (
	// msgAINoGPU is the end of the question, a notice of the plan and a line of
	// the result: what is agreed to here is the gateway alone.
	msgAINoGPU = "It starts no GPU and deploys no model."
	// msgAINoWindow is a notice of the plan where its cost fact does not say it:
	// the limit clears the floor, and what AllThing may plan with does not.
	msgAINoWindow = "the cost limit leaves AllThing nothing to open a window with: it keeps a part of the limit back, and the rest is below what the instance costs standing still"
	// msgAICostYes is the gateway's monthly cost; msgAIBelowFloorYes the
	// limit, its period and the floor with the gateway in it.
	msgAICostYes       = "deploying AllThing's gateway adds ~$%s/month of standing compute; pass --yes to confirm" + consentSuffix
	msgAIBelowFloorYes = "the cost limit %s/%s is below this instance's floor of ~%s/mo with AllThing; pass --yes to deploy it anyway" + consentSuffix
	// msgAIKeepers is said before the question: the scope makes every enrolled
	// keeper stand down.
	msgAIKeepers = "AllThing's storage scope is new, so every keeper refuses to re-seed a replica that restarts until it is enrolled again; " +
		"the lines that do it are printed once the scope is minted"
	// msgAIKeepersBefore is the same for a scope an earlier deploy minted and
	// the pin does not require yet.
	msgAIKeepersBefore = "the instance's key pin does not require AllThing's storage scope yet. Once it does, every keeper enrolled before this machine " +
		"held that scope refuses to re-seed a replica that restarts until it is enrolled again; the lines that do it are printed with the hand-over"

	// msgAIScopeAsked is the notice of a plan that mints no scope: a replica
	// can still lack the one there is.
	msgAIScopeAsked = "a keyholder replica that serves without AllThing's storage scope is handed it; which replicas answer is decided when the deploy runs, outside this plan"
	// msgAIPinLeft is the notice of a pin that cannot be raised, and why.
	msgAIPinLeft = "the instance's key pin does not require AllThing's storage scope, and is left as it is: %v"
	// msgAIBehindPin refuses to mint with a keyring that lacks keys the pin
	// requires: how it is behind, and what lowers the pin. AllThing's scope has
	// one name in every instance, so a second one, minted here, would keep this
	// keyring from ever taking in the first (datasphere.Keyring.Merge).
	msgAIBehindPin = "%v. AllThing's storage keys may be among them, and a second set minted here could never be joined with the first, " +
		"so nothing was minted and nothing was deployed. Bring this keyring up to date: 'farcast storage key export' on the machine that changed the keys, " +
		"then 'farcast storage key import' here; or deploy from that machine. If those keys are gone from every machine, %s"
	// msgAIRetiredKey refuses it with one that has every key and writes under
	// one the pin retired: how, and the remedy.
	msgAIRetiredKey = "%v, so nothing was minted and nothing was deployed. %s"

	// msgAISecondScope refuses to mint a scope where the first one is, or may
	// be, in use and the pin does not say so: what shows it, and what makes the
	// keyholder serve this keyring when the first one's keys are gone.
	msgAISecondScope = "%s. A second set of AllThing's storage keys, minted here, could never be joined with the first, " +
		"so nothing was minted and nothing was deployed. Bring this keyring up to date: 'farcast storage key export' on the machine that has them, " +
		"then 'farcast storage key import' here; or deploy from that machine. If those keys are gone from every machine, so is what AllThing stored under them: " +
		"%s 'farcast storage unseal %s' makes the keyholder serve this keyring, and this command mints then"

	msgAIScopeChanged = "whether AllThing has a storage scope in keys.yaml changed since the plan was made; nothing was minted and nothing was deployed"
	// msgAIPinChanged is the instance.
	msgAIPinChanged = "the instance's key pin changed since the plan was made; nothing was written over it and nothing was deployed; " +
		"AllThing's storage scope is saved in keys.yaml and was not handed to the keyholder: 'farcast storage unseal %s' hands it over"
)

func (c *aiDeployCommand) Run(ctx context.Context, env *Env, args []string) (err error) {
	var meta *config.InstanceMetadata
	defer func() { err = writerRefused(err, meta) }()
	if len(args) != 1 {
		return usagef("ai deploy takes one instance argument")
	}
	mode, digest, err := c.deployer.consent.mode(c.deployer.assumeYes)
	if err != nil {
		return err
	}
	name := args[0]
	c.deployer.component = components.AllThing
	c.deployer.fatlineImage = c.image
	c.ensureDefaults()
	if err := c.deployer.checkImageFlags(); err != nil {
		return err
	}
	if err := c.deployer.precheck(); err != nil {
		return err
	}

	meta, err = env.ConfigDir.LoadInstanceMetadata(name)
	if err != nil {
		return fmt.Errorf("load instance %q: %w", name, err)
	}
	if err := recordNamed(meta, name); err != nil {
		return err
	}
	// Before anything else of the record: the deploy ensures the registry, which
	// an unfinished release deleted or is to delete.
	if err := releasingRefused(name, meta); err != nil {
		return err
	}
	if err := aiNeeds(env.ConfigDir, name, meta); err != nil {
		return err
	}

	// Who reads the plan, and when the writer opens, is kernel deploy's order
	// (ADR 0024 M3b.8): the instance's reader makes the plan, the operator
	// answers it, and only then is the writer opened. --yes is the writer's
	// consent, given beforehand, and a record that names no reader route is
	// asked from a summary of the record. No question is asked that its yes
	// could not carry out.
	if !planAnswer(mode) {
		if err := googleWriterRefused(name, meta); err != nil {
			return err
		}
	}
	if mode == consentAsk && isInteractive(env) {
		if err := writerReadyHere(env, meta); err != nil {
			return err
		}
	}
	ref := clusterRef{Dir: env.ConfigDir, Meta: meta, Warn: env.Err}
	var cl clusterApplier
	var uids preflighter
	// pins is what the plan reads the key pin through: whoever reads the rest.
	var pins pinPlanReader
	as := kube.Reader
	switch {
	case mode == consentAsk && !isInteractive(env):
		return c.costRefusal(env, meta, aiCost(meta))
	case mode == consentYes:
		ref.Identity, ref.Consent = kube.Writer, writerConsent(mode, true)
		if cl, err = c.deployer.newCluster(ref); err != nil {
			return err
		}
		uids, as = cl, kube.Writer
	case mode == consentAsk && askSummary(meta):
		if cl, err = c.summarized(env, meta); err != nil || cl == nil {
			return err
		}
		uids, as = cl, kube.Writer
		ref.Identity, ref.Consent = kube.Writer, writerConsent(mode, true)
	default:
		if err := requireGrantedReader(env.ConfigDir, meta, "ai deploy", mode); err != nil {
			return err
		}
		ref.Identity = kube.Reader
		if pins, err = c.newPlanReader(ref); err != nil {
			return err
		}
		uids = pins
	}
	if as == kube.Writer {
		if pins, err = pinStoreFor(c.newPinStore, ref, cl); err != nil {
			return fmt.Errorf("the key pin could not be reached, so nothing was deployed: %w", err)
		}
	}

	g, err := planGoogleFor(env.ConfigDir, meta, as, planConsent(mode, as), resourceRepository)
	if err != nil {
		return err
	}
	p, b, err := c.plan(ctx, env, meta, uids, pins, as, g)
	if err != nil {
		if !planAnswer(mode) {
			return p.refusal(env, c.deployer.embedded, err)
		}
		return err
	}
	switch mode {
	case consentPlan:
		return printPlan(env, b, c.deployer.now())
	case consentConfirm:
		if err := confirmPlan(b, digest); err != nil {
			return err
		}
	default:
		if len(b.Blocked) > 0 {
			return refuseBlocked(b)
		}
	}
	if err := p.say(env, c.deployer.embedded || mode == consentConfirm); err != nil {
		return err
	}
	switch {
	case mode == consentYes:
		if proceed, err := c.consented(env, meta, p); err != nil || !proceed {
			return err
		}
	case cl != nil:
		// The summary path, whose cost was asked before the writer opened.
		if err := c.deployer.buildConsent(env, p.image); err != nil {
			return err
		}
	default:
		if mode == consentAsk {
			if proceed, err := c.consented(env, meta, p); err != nil || !proceed {
				return err
			}
		}
		if cl, err = openConfirmed(ctx, env, meta, b, mode, writerConsent(mode, true), c.deployer.newCluster); err != nil {
			return err
		}
		if err := c.recheckPin(ctx, env, meta, cl, p, mode); err != nil {
			return err
		}
	}
	return c.deploy(ctx, env, meta, cl, p, mode, as)
}

// aiNeeds refuses an instance AllThing cannot run in, from the record and this
// machine's files, naming the command that puts right the first thing missing.
func aiNeeds(dir config.Dir, name string, meta *config.InstanceMetadata) error {
	if !meta.FatLineDeployed {
		return fmt.Errorf("instance %q is not connected; run 'farcast connect %s' first — "+
			"AllThing is reached only through FatLine", name, name)
	}
	if !wiresStorage(meta) || meta.Storage == nil || meta.Storage.Bucket == "" {
		return fmt.Errorf("instance %q has no storage, which AllThing keeps its tasks and answers in; "+
			"run 'farcast storage deploy %s' first", name, name)
	}
	if err := requireKernel(name, meta, "AllThing"); err != nil {
		return err
	}
	if !slices.Contains(meta.Kernel.Namespaces, aldeploy.DefaultNamespace) {
		return fmt.Errorf("the kernel of %q does not meter %s, where AllThing runs, so nothing would count it against the cost limit; "+
			"run 'farcast kernel deploy %s' first", name, aldeploy.DefaultNamespace, name)
	}
	noKey, err := lacksCAKey(dir, name, fmt.Errorf("this machine holds no CA key for %q, so it cannot give AllThing its identities; "+
		"deploy from the machine that installed the instance", name))
	if err != nil {
		return err
	}
	return noKey
}

// preparedAIDeploy is every decision ai deploy executes, made once by its plan:
// interactive runs, --yes and --confirm all execute from it.
type preparedAIDeploy struct {
	// cost is the plan's cost fact, which the question is asked from.
	cost plan.CostFact
	// reg is the registry the plan read; image is AllThing's image as it
	// decided it.
	reg   *registryAccess
	image imageDecision
	// mints says the keyring holds no scope for AllThing yet. scopeKeys are the
	// ids of the keys of one it holds.
	mints     bool
	scopeKeys []datasphere.KeyID
	// pin is the key pin that requires the scope, and pinned says that the one
	// there does already.
	pin    scopePinPlan
	pinned bool
	// identity is the instance's CA, read as its certificate alone.
	identity identityDecision
	// notices are the lines said before anything is asked.
	notices []string
}

// plan is ai deploy's plan. It reads farcast-system's uid through uids, as as,
// then keys.yaml and the key pin through pins (planPin), whoever makes it: a
// keyring behind the pin mints nothing in any mode. Then it checks this
// machine's mTLS files without opening the CA key, reads the registry as g
// says, and decides the image.
//
// Its facts follow the order the deploy writes in: the cost, the image and the
// registry's calls; the scope and its key, and the pin where it is raised; the
// two leaves and, for a gateway that runs already, its restart; each document;
// and the notices.
//
// It writes nothing, and mints nothing: the scope's key and the leaves are
// placeholders.
func (c *aiDeployCommand) plan(ctx context.Context, env *Env, meta *config.InstanceMetadata, uids preflighter, pins pinPlanReader, as kube.Identity,
	g planGoogle) (preparedAIDeploy, plan.Bound, error) {
	name := meta.Name
	p := preparedAIDeploy{cost: aiCost(meta)}
	uid, err := uids.NamespaceUID(ctx, aldeploy.DefaultNamespace)
	if err != nil {
		return p, plan.Bound{}, planRead(as, fmt.Errorf("read the uid of the instance's %s namespace: %w", aldeploy.DefaultNamespace, err), meta)
	}
	b := newBound("ai deploy", meta, "reader", uid)
	b.Options = sortedOptions(c.deployer.imageOptions())

	keys, _, err := scopeKeyring(env, name, aiName+"'s")
	if err != nil {
		return p, plan.Bound{}, err
	}
	pinWrites, refused, err := p.planPin(ctx, pins, as, meta, keys)
	if err != nil {
		return p, plan.Bound{}, err
	}
	if refused != nil {
		b.Blocked = []plan.Block{blockOf(refused)}
		return p, b, nil
	}

	if p.identity, err = decideIdentity(env, name, true); err != nil {
		return p, plan.Bound{}, err
	}
	if p.reg, err = c.deployer.planRegistry(ctx, env, name, meta, g); err != nil {
		return p, plan.Bound{}, err
	}
	if p.image, err = c.deployer.decideImage(ctx, env, p.reg, meta); err != nil {
		return p, plan.Bound{}, err
	}
	switch {
	case len(keepersToReenrol(meta)) == 0:
	case p.mints:
		p.notices = append(p.notices, msgAIKeepers)
	case p.pin.writes:
		p.notices = append(p.notices, msgAIKeepersBefore)
	}
	if notice := p.reg.registryNotice(meta); notice != "" {
		p.notices = append(p.notices, notice)
	}
	manifests, err := aldeploy.Render(placeholderAIConfig(name, p.image.planTarget(), p.identity.caCertPEM))
	if err != nil {
		return p, plan.Bound{}, err
	}
	writes, err := applyFacts(manifests)
	if err != nil {
		return p, plan.Bound{}, err
	}

	facts := []plan.Fact{p.cost, p.image.imageFact(meta)}
	facts = append(facts, registryFacts(meta, p.image)...)
	facts = append(facts, aiScopeMints(p.mints)...)
	facts = append(facts, pinWrites...)
	facts = append(facts, aiLeafFacts(meta)...)
	facts = append(facts, writes...)
	facts = append(facts, noticeFact(msgAINoGPU))
	if !p.cost.BelowFloor && noWindowFits(meta.CostLimit, aiFloor(meta)) {
		facts = append(facts, noticeFact(msgAINoWindow))
	}
	for _, line := range p.notices {
		facts = append(facts, noticeFact(line))
	}
	for _, line := range p.image.said() {
		facts = append(facts, noticeFact(line))
	}
	b.Facts = append(facts, sourceNotices(p.image)...)
	return p, withIdentityRoute(b, meta), nil
}

// planPin decides whether the deploy mints AllThing's scope into keys, and what
// it does about the key pin, which it reads through rd, as as.
//
// A scope to mint raises the pin, and a keyring behind the pin is refused: what
// it lacks may be the scope itself, minted on another machine, and a second one
// of the same name could never be joined with it.
//
// A scope the keyring holds is minted already, and whether the pin requires it
// is read rather than assumed: a deploy cut short after the mint left it so.
// Nothing about the pin refuses that deploy, which renews the gateway's
// certificates.
func (p *preparedAIDeploy) planPin(ctx context.Context, rd pinPlanReader, as kube.Identity, meta *config.InstanceMetadata, keys datasphere.Keyring) (facts []plan.Fact, refused, err error) {
	name, lists := datasphere.SystemScopeName(datasphere.AllThing), kekLists(keys)
	scope, has := keys.ScopeNamed(name)
	if p.mints = !has; p.mints {
		lists = append(lists, scopeKEKs{Name: name, KEKs: []datasphere.KeyEntry{placeholderEntry(name, 1, nil)}})
	}
	pin, facts, refused, err := planScopePin(ctx, rd, as, meta, lists)
	if err != nil {
		return nil, nil, err
	}
	p.pin = pin
	if p.mints {
		if pin.behind != nil {
			refused = aiBehindPin(pin.behind, meta)
		}
		return facts, refused, nil
	}

	p.pinned = pin.present && pin.invalid == nil
	for _, k := range scope.Keyring().KEKs() {
		p.scopeKeys = append(p.scopeKeys, k.ID)
		p.pinned = p.pinned && slices.Contains(pin.cur.Require, k.ID)
	}
	switch {
	case p.pinned:
		// Other keys of this keyring may still be missing in the pin. They are
		// not this deploy's, and it writes nothing for them.
		p.pin = scopePinPlan{}
		return []plan.Fact{noticeFact(msgAIScopeAsked)}, nil, nil
	case refused != nil:
		p.pin.refused = refused
		return []plan.Fact{noticeFact(msgAIScopeAsked), noticeFact(fmt.Sprintf(msgAIPinLeft, refused))}, nil, nil
	}
	return facts, nil, nil
}

// aiBehindPin refuses to mint AllThing's scope with a keyring behind the pin,
// naming what brings it up to date: an import, for keys it lacks.
func aiBehindPin(b *pinBehind, meta *config.InstanceMetadata) error {
	if len(b.Missing) == 0 {
		return fmt.Errorf(msgAIRetiredKey, b, behindRemedyFor(b, meta))
	}
	return fmt.Errorf(msgAIBehindPin, b, pinReplaceStep(meta, "lowers the pin to this keyring, and this command mints then"))
}

// aiScopeMints are the facts of the scope a deploy mints, none without one.
func aiScopeMints(mints bool) []plan.Fact {
	if !mints {
		return nil
	}
	scope := datasphere.SystemScopeName(datasphere.AllThing)
	return []plan.Fact{
		plan.MintFact{Type: plan.TypeMint, What: plan.MintSystemScope, Subject: scope},
		plan.MintFact{Type: plan.TypeMint, What: plan.MintKey, Subject: scope},
	}
}

// aiLeafFacts are the facts of the gateway's two leaves, new on every deploy,
// and of the restart they cause in a gateway that runs already.
func aiLeafFacts(meta *config.InstanceMetadata) []plan.Fact {
	facts := []plan.Fact{
		plan.MintFact{Type: plan.TypeMint, What: plan.MintAllThingLeaf, Subject: identity.AllThingServerName(meta.Name)},
		plan.MintFact{Type: plan.TypeMint, What: plan.MintAllThingClientLeaf, Subject: identity.SystemURI(meta.Name, identity.AllThing)},
	}
	if meta.AI != nil && meta.AI.Deployed {
		facts = append(facts, plan.RestartFact{Type: plan.TypeRestart, Component: components.AllThing.Name, Because: plan.RestartBecause})
	}
	return facts
}

// say prints, outside a plan, what the plan says before anything is asked: its
// own lines, then the image's, which a version skew it stands for ends.
// msgAINoGPU is left to the question and the result.
func (p preparedAIDeploy) say(env *Env, embedded bool) error {
	for _, line := range p.notices {
		fprintln(env.Err, terminalText(line))
	}
	return p.image.say(env, embedded)
}

// refusal is how an interactive or --yes run refuses a plan it could not make:
// what the plan said up to the error, or a version skew it stands for, then the
// error.
func (p preparedAIDeploy) refusal(env *Env, embedded bool, err error) error {
	if skew := p.say(env, embedded); skew != nil {
		return skew
	}
	return err
}

// recheckPin is the writer's own look at the key pin, before anything is
// written: a plan the reader made that writes the pin needs it where it was.
func (c *aiDeployCommand) recheckPin(ctx context.Context, env *Env, meta *config.InstanceMetadata, cl clusterApplier, p preparedAIDeploy, m consentMode) error {
	if !p.pin.writes {
		return nil
	}
	ps, err := pinStoreFor(c.newPinStore, clusterRef{Dir: env.ConfigDir, Meta: meta, Identity: kube.Writer, Warn: env.Err, Consent: writerConsent(m, true)}, cl)
	if err != nil {
		return fmt.Errorf("the key pin could not be reached, so nothing was deployed: %w", err)
	}
	return inAskWords(m, checkPlannedPin(ctx, ps, p.pin.dec))
}

// deploy executes the plan's decisions, after consent. The scope is minted and
// handed over before the gateway exists, as run does an application's, so that
// it does not start into a keyholder that has never heard of it.
func (c *aiDeployCommand) deploy(ctx context.Context, env *Env, meta *config.InstanceMetadata, cl clusterApplier, p preparedAIDeploy, m consentMode, as kube.Identity) error {
	name, consent := meta.Name, writerConsent(m, true)
	// What changed after the plan is refused in the words of who was shown it.
	said := answeredIn(m, as == kube.Reader)
	reg, decs, err := c.deployer.realizeRegistry(ctx, env, name, meta, p.reg, said, consent, p.image)
	if err != nil {
		return err
	}
	resolved, err := c.deployer.realizeAndNote(ctx, env, reg, decs[0])
	if err != nil {
		return err
	}

	// Asked before the mint, because the pin does not show every scope there is:
	// a deploy whose tunnel was down left it as it was.
	kh := c.askKeyholder(ctx, env, meta)
	defer kh.done()
	if err := ctx.Err(); err != nil {
		return err
	}
	if p.mints {
		if err := refuseSecondScope(meta, kh); err != nil {
			return err
		}
	}
	ids, err := ensureAIScope(env, name, p.mints, said)
	if err != nil {
		return err
	}
	if err := c.handOver(ctx, env, meta, cl, consent, p, ids, as, kh); err != nil {
		return changedAfterPlan(said, fmt.Sprintf(msgAIPinChanged, name))
	}

	mtls, err := realizeIdentity(env, name, p.identity, said)
	if err != nil {
		return err
	}
	cfg, expires, err := issuedAIConfig(name, resolved.Ref, mtls)
	if err != nil {
		return err
	}
	manifests, err := aldeploy.Render(cfg)
	if err != nil {
		return err
	}

	// Recorded BEFORE the apply, like every other billable thing this CLI
	// creates: a workload running in a cluster that local state does not know
	// about is one nobody will think to tear down. Until the apply has landed a
	// gateway that runs has its old certificates, so the record keeps saying
	// when those lapse, which is what the other commands warn by.
	lapse := expires
	if meta.AI != nil && !meta.AI.LeafExpires.IsZero() {
		lapse = meta.AI.LeafExpires
	}
	meta.AI = &config.AI{Deployed: true, Image: resolved.Ref, LeafExpires: lapse, RecordedAt: time.Now().UTC()}
	recordSystemImage(meta, components.AllThing.Name, resolved.Record)
	meta.UpdatedAt = time.Now().UTC()
	if err := env.ConfigDir.SaveInstanceMetadata(name, meta); err != nil {
		return fmt.Errorf("record AllThing before deploying it: %w", err)
	}
	if isInteractive(env) || env.Verbose {
		fprintf(env.Err, "Deploying AllThing to %q…\n", name)
	}
	if err := cl.Apply(ctx, manifests); err != nil {
		return fmt.Errorf("deploy AllThing: %w — once that is fixed, 'farcast ai deploy %s' again", err, name)
	}
	meta.AI.Applied, meta.AI.LeafExpires = true, expires
	meta.UpdatedAt = time.Now().UTC()
	if err := env.ConfigDir.SaveInstanceMetadata(name, meta); err != nil {
		return fmt.Errorf("AllThing was applied but recording it failed: %w", err)
	}
	// Ready says that the gateway serves, whatever storage says, so a sealed
	// keyholder does not hold this up.
	if err := cl.RolloutStatus(ctx, aldeploy.DefaultNamespace, aldeploy.Name, fatlineRolloutTimeout); err != nil {
		fprintf(env.Err, "Warning: AllThing's gateway did not report ready in time: %s\n", terminalText(err.Error()))
	}
	return env.Printer.Print(aiDeployResult{
		Instance: name, Image: resolved.Ref, Replicas: aldeploy.Replicas, Namespace: aldeploy.DefaultNamespace,
		Storage: datasphere.SystemScopePrefix(datasphere.AllThing), ScopeMinted: p.mints, LeafExpires: expires,
	})
}

// aiScopeUsers is AllThing in the words of the hand-over of its scope.
var aiScopeUsers = scopeUsers{
	names:  aiName,
	unheld: "AllThing takes no work and opens no window",
	partly: "a replica without the scope\nrefuses AllThing's storage requests, and AllThing takes no work that it cannot store",
	others: "an application's",
}

// handOver gives the replicas that serve AllThing's scope, and raises the key
// pin to require it: a scope just minted always, and one an earlier deploy
// minted where the pin does not require it or a replica serves without it,
// which a deploy that was cut short leaves. With both right it writes, pushes
// and says nothing.
//
// Only a pin that changed since the plan was made is an error (hand). A tunnel
// that is down fails no renewal, and holds it up for aiConnectTimeout at most.
func (c *aiDeployCommand) handOver(ctx context.Context, env *Env, meta *config.InstanceMetadata, cl any, consent roleConsent, p preparedAIDeploy,
	ids map[datasphere.KeyID]datasphere.KeyID, as kube.Identity, kh aiKeyholder) error {
	var planned *scopePinPlan
	if as == kube.Reader {
		pp := p.pin
		pp.ids = ids
		planned = &pp
	}
	h := scopeHandOver{users: aiScopeUsers, newKeyholder: kh.again, newPinStore: c.newPinStore, pinned: p.pinned, earlier: !p.mints}
	if p.mints {
		return h.hand(ctx, env, meta, cl, consent, planned)
	}
	if kh.err != nil {
		fprintf(env.Err, "warning: the keyholder could not be asked whether it holds AllThing's scope: %s\n", output.ErrorText(kh.err.Error()))
		fprintf(env.Err, "If a replica serves without it, %s there. Once the tunnel is back, this hands it over:\n\n  farcast storage unseal %s\n\n",
			aiScopeUsers.unheld, meta.Name)
		if !p.pinned {
			h.notRaised(env, meta.Name)
			h.sayKeepers(env, meta, false)
		}
		return nil
	}
	if p.pinned && !scopeMissing(env, meta, kh, h, p.scopeKeys) {
		return nil
	}
	return h.hand(ctx, env, meta, cl, consent, planned)
}

// aiReplicaTimeout bounds the question to one replica, so that one that hangs
// leaves the next its time.
const aiReplicaTimeout = 10 * time.Second

// aiKeyholder is the keyholder as a deploy found it, or err, why it could not
// be reached.
type aiKeyholder struct {
	client sealStateClient
	done   func()
	err    error
	// held are the keys of AllThing's scope on each replica that serves, which
	// may be none; silent is why a replica did not say.
	held   map[int][]string
	silent map[int]error
}

// askKeyholder opens the keyholder and asks each replica what it holds. Both
// have a limit: the tunnel's own dial has none.
func (c *aiDeployCommand) askKeyholder(ctx context.Context, env *Env, meta *config.InstanceMetadata) aiKeyholder {
	kh := aiKeyholder{done: func() {}, held: map[int][]string{}, silent: map[int]error{}}
	dial, cancel := context.WithTimeout(ctx, aiConnectTimeout)
	defer cancel()
	client, done, err := c.newKeyholder(dial, env, meta.Name)
	if err != nil {
		kh.err = err
		return kh
	}
	kh.client, kh.done = client, done
	for i := range replicaCount(meta) {
		one, cancel := context.WithTimeout(ctx, aiReplicaTimeout)
		st, err := client.State(one, i)
		cancel()
		switch {
		case err != nil:
			kh.silent[i] = err
		case !st.Sealed():
			kh.held[i] = st.Keys[datasphere.SystemScopeName(datasphere.AllThing)]
		}
	}
	return kh
}

// again is the keyholder for the hand-over, which finds what askKeyholder did.
// Closing it is left to the deploy.
func (kh aiKeyholder) again(context.Context, *Env, string) (sealStateClient, func(), error) {
	return kh.client, func() {}, kh.err
}

// refuseSecondScope refuses to mint AllThing's scope where a replica serves one
// that this keyring lacks. Where this machine's record says that AllThing is
// deployed, one was minted, and it takes a replica that serves without it to
// show that it is not in use.
func refuseSecondScope(meta *config.InstanceMetadata, kh aiKeyholder) error {
	name := terminalText(meta.Name)
	for _, keys := range kh.held {
		if len(keys) > 0 {
			return fmt.Errorf(msgAISecondScope, "a keyholder replica serves AllThing's storage keys, and this machine's keys.yaml does not hold them",
				fmt.Sprintf("'farcast storage seal %s' and then", name), name)
		}
	}
	if meta.AI == nil || !meta.AI.Deployed || (len(kh.held) > 0 && len(kh.silent) == 0) {
		return nil
	}
	why := "every replica that answered is sealed"
	if kh.err != nil {
		why = terminalText(kh.err.Error())
	}
	for i, err := range kh.silent {
		why = fmt.Sprintf("replica %d did not answer: %s", i, terminalText(err.Error()))
	}
	return fmt.Errorf(msgAISecondScope, "this machine's record says that AllThing is deployed, and its keys.yaml holds no storage keys for it; "+
		"the keyholder could not say whether it serves them ("+why+")", "once the keyholder answers,", name)
}

// scopeMissing reports whether a replica serves without all of keys, AllThing's.
// Otherwise it says what is not as it should be: a replica that did not answer,
// and a keyholder of which none serves.
func scopeMissing(env *Env, meta *config.InstanceMetadata, kh aiKeyholder, h scopeHandOver, keys []datasphere.KeyID) bool {
	for _, held := range kh.held {
		if slices.ContainsFunc(keys, func(id datasphere.KeyID) bool { return !slices.Contains(held, id.String()) }) {
			return true
		}
	}
	total := replicaCount(meta)
	var silent []string
	for i := range total {
		if err := kh.silent[i]; err != nil {
			silent = append(silent, fmt.Sprintf("warning: keyholder replica %d did not say whether it holds AllThing's scope: %s", i, terminalText(err.Error())))
		}
	}
	switch {
	case len(silent) > 0:
		for _, line := range silent {
			fprintln(env.Err, line)
		}
		fprintf(env.Err, "'farcast storage state %s' shows each replica, and 'farcast storage unseal %s' hands the scope to one without it.\n", meta.Name, meta.Name)
	case len(kh.held) == 0:
		h.notHeld(env, meta.Name, fmt.Sprintf("%d of %d keyholder replicas are sealed", total, total))
	}
	return false
}

// ensureAIScope gives this machine's keyring AllThing's storage scope, when it
// holds none, and returns the new key's id with the placeholder its plan listed
// it as. mints is what the plan said: a keyring that says otherwise by now is
// refused, with nothing saved, in the words of m.
func ensureAIScope(env *Env, instance string, mints bool, m consentMode) (map[datasphere.KeyID]datasphere.KeyID, error) {
	keys, raw, err := scopeKeyring(env, instance, aiName+"'s")
	if err != nil {
		return nil, err
	}
	grown, _, minted, ids, err := mintScopes(keys, []wantedScope{{
		user: aiName, name: datasphere.SystemScopeName(datasphere.AllThing),
		mint: func() (datasphere.Scope, error) { return datasphere.NewSystemScope(datasphere.AllThing) },
	}})
	if err != nil {
		return nil, err
	}
	if mints != (len(minted) > 0) {
		return nil, changedAfterPlan(m, msgAIScopeChanged)
	}
	if !mints {
		return nil, nil
	}
	return ids, saveMintedScopes(env, instance, raw, grown, aiName)
}

// placeholderAIConfig is the gateway's workload as a plan renders it: over the
// CA's certificate, and leaves that are placeholders, since a plan issues none
// and opens no CA key.
func placeholderAIConfig(instance, img string, caCertPEM []byte) aldeploy.Config {
	leaf := func(what, subject, part string) []byte {
		return []byte("farcast-placeholder:" + what + ":" + subject + ":" + part)
	}
	server, client := identity.AllThingServerName(instance), identity.SystemURI(instance, identity.AllThing)
	return aldeploy.Config{
		Instance: instance, Image: img, CACertPEM: caCertPEM,
		ServerCertPEM: leaf(plan.MintAllThingLeaf, server, "cert"), ServerKeyPEM: leaf(plan.MintAllThingLeaf, server, "key"),
		ClientCertPEM: leaf(plan.MintAllThingClientLeaf, client, "cert"), ClientKeyPEM: leaf(plan.MintAllThingClientLeaf, client, "key"),
	}
}

// issuedAIConfig is the same workload over two new leaves, issued here because
// this machine holds the CA key, which goes no further, and when the first of
// them lapses.
func issuedAIConfig(instance, img string, mtls config.MTLSMaterial) (cfg aldeploy.Config, expires time.Time, err error) {
	cfg = aldeploy.Config{Instance: instance, Image: img, CACertPEM: mtls.CACertPEM}
	if cfg.ServerCertPEM, cfg.ServerKeyPEM, err = identity.IssueAllThingServer(mtls.CACertPEM, mtls.CAKeyPEM, instance); err != nil {
		return aldeploy.Config{}, time.Time{}, fmt.Errorf("issue AllThing's server identity: %w", err)
	}
	if cfg.ClientCertPEM, cfg.ClientKeyPEM, err = identity.IssueSystemClient(mtls.CACertPEM, mtls.CAKeyPEM, instance, identity.AllThing); err != nil {
		return aldeploy.Config{}, time.Time{}, fmt.Errorf("issue AllThing's storage identity: %w", err)
	}
	expires = leafExpiry(cfg.ServerCertPEM)
	if client := leafExpiry(cfg.ClientCertPEM); client.Before(expires) {
		expires = client
	}
	if expires.IsZero() {
		return aldeploy.Config{}, time.Time{}, errors.New("issue AllThing's identities: a certificate just issued does not say when it lapses")
	}
	return cfg, expires, nil
}

// costWhatAllThing is the gateway's standing cost, as its cost fact names it.
const costWhatAllThing = "AllThing's gateway"

// aiFloor is what the instance costs standing still once it runs AllThing: its
// floor fully provisioned, which leaves AllThing out, and the gateway.
func aiFloor(meta *config.InstanceMetadata) instanceFloor {
	f := floorFull(meta)
	f.addAllThing()
	return f
}

// aiCost is ai deploy's cost fact: the gateway's replica, standing, against the
// instance's cost limit and its floor with the gateway (aiFloor). The question
// and the refusals are asked from it, so they say what the plan binds.
func aiCost(meta *config.InstanceMetadata) plan.CostFact {
	f := floorCost(meta, aiFloor(meta))
	f.Standing = []plan.StandingCost{{What: costWhatAllThing, Replicas: aldeploy.Replicas,
		CPUMilli: aldeploy.RequestCPUMilli, MemMiB: aldeploy.RequestMemMiB, MonthCents: cents(allThingMonthlyUSD)}}
	return f
}

// aiCostQuestion is the cost gate's question, from the cost fact, in exact
// cents.
func aiCostQuestion(name string, f plan.CostFact) string {
	k := f.Standing[0]
	return fmt.Sprintf("\nDeploying AllThing to %q runs its gateway continuously, %d replica (~$%s/month estimated),\n"+
		"against the cost limit %s/%s. With it, the instance costs ~%s/month standing still.\n%s",
		name, k.Replicas, amount(k.MonthCents), money(f.Currency, f.LimitCents), terminalText(f.Period), money(f.Currency, f.FloorMonthCents), msgAINoGPU)
}

// confirmCost is ai deploy's cost gate, asked from the cost fact f. --yes
// proceeds.
func (c *aiDeployCommand) confirmCost(env *Env, meta *config.InstanceMetadata, f plan.CostFact) (bool, error) {
	warnIfAIBelowFloor(env, meta)
	if c.deployer.assumeYes {
		return true, nil
	}
	fprintln(env.Err, aiCostQuestion(meta.Name, f))
	return newPrompter(env.In, env.Err).yesNo("Deploy it?")
}

// aiKeepBack is the share of the cost limit AllThing never plans with: keepBack
// in allthing/runtime, which decides whether a window may open.
const aiKeepBack = 0.05

// warnIfAIBelowFloor says that the limit does not cover the instance with
// AllThing in it, and, already where what AllThing may plan with does not, what
// follows: the gateway runs and no window ever opens.
func warnIfAIBelowFloor(env *Env, meta *config.InstanceMetadata) {
	limit, f := meta.CostLimit, aiFloor(meta)
	if !noWindowFits(limit, f) {
		return
	}
	if !warnIfBelowFloor(env.Err, limit, f, "this instance fully provisioned, with AllThing,") {
		fprintf(env.Err, "\nThe cost limit leaves AllThing nothing to open a window with.\n")
		fprintf(env.Err, "  limit          %s %.2f/%s\n", limit.Currency, limit.Amount, limit.Period)
		f.print(env.Err, limit.Currency)
	}
	fprintf(env.Err, "\nAllThing leaves %.0f%% of the limit untouched, so it plans with %s %.2f, and this\n"+
		"instance costs ~%s %.2f standing still with it. No window would ever fit: the gateway\n"+
		"would run, and never start a model.\n", aiKeepBack*100, limit.Currency, limit.Amount*(1-aiKeepBack), limit.Currency, f.Total)
}

// noWindowFits says that what AllThing may plan with is below what the instance
// costs with it and without a window.
func noWindowFits(limit config.CostLimit, f instanceFloor) bool {
	return limit.Amount > 0 && limit.Amount*(1-aiKeepBack) < f.Total
}

// costRefusal is the refusal of a run with no terminal and no --yes, from the
// record alone, before anything is opened, read or sent.
func (c *aiDeployCommand) costRefusal(env *Env, meta *config.InstanceMetadata, f plan.CostFact) error {
	warnIfAIBelowFloor(env, meta)
	if f.BelowFloor {
		return usagef(msgAIBelowFloorYes, money(f.Currency, f.LimitCents), terminalText(f.Period), money(f.Currency, f.FloorMonthCents))
	}
	return usagef(msgAICostYes, amount(f.Standing[0].MonthCents))
}

// consented is an interactive or --yes run's consent to its plan: the cost, then
// the build question when the image is built from source. A declined cost is no
// error; a declined build is.
func (c *aiDeployCommand) consented(env *Env, meta *config.InstanceMetadata, p preparedAIDeploy) (bool, error) {
	ok, err := c.confirmCost(env, meta, p.cost)
	if err != nil {
		return false, err
	}
	if !ok {
		fprintln(env.Err, "Aborted.")
		return false, nil
	}
	return true, c.deployer.buildConsent(env, p.image)
}

// summarized is an interactive run on an instance with no reader route: it
// prints what the deploy will do from the record and this machine's files alone,
// asks the cost question, and opens the writer only after the yes, returning it.
// A no returns no writer, having opened and sent nothing.
func (c *aiDeployCommand) summarized(env *Env, meta *config.InstanceMetadata) (clusterApplier, error) {
	keys, _, err := scopeKeyring(env, meta.Name, aiName+"'s")
	if err != nil {
		return nil, err
	}
	_, has := keys.ScopeNamed(datasphere.SystemScopeName(datasphere.AllThing))
	cost := aiCost(meta)
	facts := append([]plan.Fact{cost}, aiScopeMints(!has)...)
	facts = append(facts, aiLeafFacts(meta)...)
	saySummary(env, meta, append(facts, summaryRegistryNotice(meta)...))
	ok, err := c.confirmCost(env, meta, cost)
	if err != nil {
		return nil, err
	}
	if !ok {
		fprintln(env.Err, "Aborted.")
		return nil, nil
	}
	return c.deployer.newCluster(clusterRef{Dir: env.ConfigDir, Meta: meta, Identity: kube.Writer, Warn: env.Err, Consent: writerConsent(consentAsk, true)})
}

type aiDeployResult struct {
	Instance  string `json:"instance"`
	Image     string `json:"image"`
	Replicas  int    `json:"replicas"`
	Namespace string `json:"namespace"`
	// Storage is the part of the instance's storage AllThing alone reads, and
	// ScopeMinted says this deploy minted the keys to it.
	Storage     string    `json:"storage_prefix"`
	ScopeMinted bool      `json:"storage_scope_minted"`
	LeafExpires time.Time `json:"leaf_expires"`
}

func (r aiDeployResult) Human(w io.Writer) error {
	fprintf(w, "AllThing deployed to %q (%d replica)\n", r.Instance, r.Replicas)
	fprintf(w, "  image         %s\n", r.Image)
	fprintf(w, "  storage       %s, under keys of its own\n", r.Storage)
	fprintf(w, "  certificates  lapse on %s; 'farcast ai deploy %s' renews them\n", r.LeafExpires.UTC().Format("2006-01-02"), r.Instance)
	fprintf(w, "\n%s Every depth is absent until a model serves it. Next:\n\n  farcast ai status %s\n", msgAINoGPU, r.Instance)
	return nil
}
