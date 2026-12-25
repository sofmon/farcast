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

	"github.com/sofmon/farcast/datasphere"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/farsight/cli/internal/storage"
	"github.com/sofmon/farcast/planck"
	tcdeploy "github.com/sofmon/farcast/technocore/deploy"
	tkube "github.com/sofmon/farcast/technocore/kube"
)

// readerVerifier is what 'reader grant' needs of a client opened as the
// reader: one read, and the reviews that prove it cannot write (design §0,
// M2.3's seams).
type readerVerifier interface {
	NamespacesLabelled(ctx context.Context, selector string) ([]string, error)
	CanI(ctx context.Context, a kube.ResourceAttributes) (bool, error)
}

// The verifying read's selector: the namespaces farcast manages, the same
// list world reads.
const readerGrantSelector = "app.kubernetes.io/managed-by=farcast"

// How long 'reader grant' waits for the reader's first read to be allowed.
// Google gives IAM changes "typically 2 minutes, potentially 7 minutes or
// longer"; the read is retried on a 401 or a 403 after 5, 10, 20 and 40
// seconds, then every 60, until 8 minutes have passed.
const (
	readerPropagation   = 8 * time.Minute
	readerSteadyBackoff = 60 * time.Second
)

var readerBackoff = []time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second, 40 * time.Second}

// readerBackoffAt is the wait after the attempt numbered attempt, from 0.
func readerBackoffAt(attempt int) time.Duration {
	if attempt < len(readerBackoff) {
		return readerBackoff[attempt]
	}
	return readerSteadyBackoff
}

// The texts design §7.2 pins for 'reader grant', the prompt as §33 (A33-16)
// amends it: its fifth %s is readerServiceAccounts, and its last the
// reader's Google grants (msgReaderGrantPromptGoogle; ADR 0024 M3b.11), ""
// on a record that names no registry and no bucket.
const (
	msgReaderGrantPrompt = "Grant %s, which the Cloud Shell script gave " + readerIAMRole + ", read access in %q's cluster: " +
		"namespaces (list); in farcast-system and every namespace the kernel meters, now and later (today %s): " +
		"deployments, statefulsets, jobs, pods and their logs, and the ConfigMaps %s; " +
		"in farcast-system alone, the ServiceAccounts %s (their uid, which a grant names)%s?"
	// msgReaderGrantPromptGoogle is the prompt's clause for the reader's
	// Google grants (ADR 0024 M3b.11, E3): each grant's roles and target,
	// joined by ", and ".
	msgReaderGrantPromptGoogle = "; then, once it is verified read-only, grant it at Google %s"
	// msgReaderGrantYes names the instance, or <instance> for a name that
	// is not one (A23-41).
	msgReaderGrantYes      = "reader grant cannot be run with --yes: it gives a Google identity read access to the cluster; confirm it in a terminal, or review 'farcast reader grant %s --plan' and pass --confirm <digest>"
	msgReaderGrantTerminal = "reader grant needs a terminal to confirm" + consentSuffix
	// msgReaderGrantNoWriter is msgReaderGrantTerminal's place on a record
	// whose writer this machine does not open: the instance, and when
	// (writerStep).
	msgReaderGrantNoWriter = "'farcast reader grant %s' verifies the reader%s"
	msgReaderPropagating   = "IAM changes typically take 2 minutes, and can take 7 minutes or longer; checking again until %s"
	// The second %s of these two is the review's why: "it is not read-only"
	// for the four write and Secret reviews, which are design §7.2's text.
	// The first names the reader after "the reader" (readerInRefusals).
	msgReaderNotReadOnly = "the reader %s may %s; %s, so nothing was recorded; " +
		"check the role the Cloud Shell script granted (roles/container.clusterViewer only)"
	msgReaderWithdrawn = "the reader %s may %s; %s, so its earlier verification was withdrawn and reads refuse until a clean grant; " +
		"check the role the Cloud Shell script granted (roles/container.clusterViewer only)"
)

// The reader's Google grants (ADR 0024 M3b.11, E3; N3's roles): its read
// of the instance's image registry, and of its storage bucket, each on that
// resource alone. Only 'reader grant' makes them, as the instance's writer,
// once it has verified the reader read-only.
const readerRepositoryRole = "roles/artifactregistry.reader"

var readerBucketRoles = []string{"roles/storage.objectViewer", "roles/storage.legacyBucketReader"}

// The failures of the reader's Google grants and of its probes (ADR 0024
// M3b.11, E3, E9), each returned once the record says what read: the
// instance, the resource's target, the cause, and, for the timeout, how long
// it waited. grantAgain adds the remedy. A cause in Google's words quotes
// no email: since ADR 0024 M3b.12 (F8) the adapters withhold every account
// at the source, on every route (readerInRefusals).
const (
	msgReaderGoogleGrantFailed = "instance %q's reader is verified and its RBAC applied, and its grant on %s failed: %w"
	msgReaderProbeTimedOut     = "instance %q's reader was granted %s and still cannot read it after %s: %w"
	msgReaderProbeFailed       = "instance %q's reader was granted %s, and its read of it failed: %w"
)

// grantAgain is cause, which 'reader grant' says with its own way on after
// join: to run it again for the instance name.
func grantAgain(cause error, join, name string) error {
	return withRemedy(cause, fmt.Sprintf("%srun 'farcast reader grant %s' again", join, name))
}

// The two reasons a review that answers yes refuses the grant.
const (
	readerCanWrite      = "it is not read-only"
	readerReadsBeyondIt = "it reads beyond the RBAC farcast applied"
)

// readerReview is one thing the reader must not be allowed to do.
type readerReview struct {
	what  string // as the refusal names it, after "may"
	why   string // what a yes shows, readerCanWrite or readerReadsBeyondIt
	attrs kube.ResourceAttributes
}

// readerReviews are the five SelfSubjectAccessReviews 'reader grant' makes as
// the reader, each of which must answer allowed: false. GKE allows what
// either IAM or RBAC grants, and its reviews consult IAM: in the 2026-11-16
// probe walk an account holding roles/container.developer and no RBAC was
// allowed by its review, "access granted by IAM permissions" (design A22-4).
// No review was run as a reader there. So an IAM role stronger than
// clusterViewer, edited into the Cloud Shell paste, shows here if it can do
// one of these: write a Deployment or its scale, read a Secret, or read
// beyond the reader's RBAC, sampled by listing pods in kube-system, where no
// farcast RBAC ever binds the reader. They sample; a role whose only extra
// powers are others, such as pods/exec or serviceaccounts/token, does not
// show here.
var readerReviews = []readerReview{
	{"create deployments in " + tcdeploy.DefaultNamespace, readerCanWrite,
		kube.ResourceAttributes{Namespace: tcdeploy.DefaultNamespace, Verb: "create", Group: "apps", Resource: "deployments"}},
	{"get secrets in " + tcdeploy.DefaultNamespace, readerCanWrite,
		kube.ResourceAttributes{Namespace: tcdeploy.DefaultNamespace, Verb: "get", Resource: "secrets"}},
	{"patch deployments/scale in " + tcdeploy.DefaultNamespace, readerCanWrite,
		kube.ResourceAttributes{Namespace: tcdeploy.DefaultNamespace, Verb: "patch", Group: "apps", Resource: "deployments", Subresource: "scale"}},
	{"list secrets in every namespace", readerCanWrite,
		kube.ResourceAttributes{Verb: "list", Resource: "secrets"}},
	{"list pods in kube-system", readerReadsBeyondIt,
		kube.ResourceAttributes{Namespace: "kube-system", Verb: "list", Resource: "pods"}},
}

// readerGrantCommand grants the reader its Kubernetes RBAC and verifies, as
// the reader, that it can read and cannot write (design §7.2). It is newly
// automated: nothing else in FarCast grants a Google identity RBAC, so --yes
// never covers it.
//
// Since ADR 0023 M2.7 the RBAC is applied in-process, with server-side
// apply, as the instance's writer through newApplier, its first in-process
// call; the verifying read and reviews follow, as the reader, through
// newReader. Since ADR 0024 M3b.11 (E3, E9) it then grants the reader its
// read of the instance's registry and bucket at Google, as the writer, and
// probes each as the reader before it records it.
type readerGrantCommand struct {
	yes bool
	// consent is --plan and --confirm <digest> (ADR 0023 M2.6): the route
	// that needs no terminal, which --yes never is.
	consent consentFlags

	newApplier func(clusterRef) (clusterApplier, error)
	newReader  func(clusterRef) (readerVerifier, error)
	// openProvider opens planck as a role source (ADR 0024 M3b.11): the
	// writer's, after the consent, to grant the reader its read of the
	// registry, and the reader's probe's, to read it.
	// openProviderDefault when unset.
	openProvider providerOpener
	// openBucketGrants opens the bucket's IAM as the writer's role source,
	// after the consent, to grant the reader its read of the bucket (ADR
	// 0024 M3b.11). openBucketGrantsDefault when unset.
	openBucketGrants func(ctx context.Context, env *Env, meta *config.InstanceMetadata, src roleSource) (bucketGrants, error)
	interactive      func(*Env) bool
	now              func() time.Time
	sleep            func(ctx context.Context, d time.Duration) error
}

func (*readerGrantCommand) Name() string { return "grant" }
func (*readerGrantCommand) Synopsis() string {
	return "Grant the reader read access in the cluster, and verify it read-only"
}

func (*readerGrantCommand) Usage() string {
	return strings.TrimSpace(`
Usage: farcast reader grant <instance> [--plan | --confirm <digest>]

Grant the instance's reader service account read access in its cluster, then
check, as the reader, that it can read and cannot write. Run it once the
reader's key is recorded ('farcast reader record').

It applies the reader's Kubernetes RBAC:
  - namespaces (list), cluster-wide;
  - in farcast-system and in every namespace the kernel meters:
    deployments and statefulsets (get, list), pods (list), their logs (get),
    jobs (get), and the ConfigMaps technocore-namespaces, technocore-ledger,
    technocore-profiles, fatline-egress-policy, datasphered-pin,
    farcast-routes and farcast-certificates (get);
  - in farcast-system alone, the ServiceAccounts datasphered and
    farcast-builder (get), whose uid a grant names.
It binds the reader only in farcast-system and the namespaces the kernel
meters, so never in a kube- namespace such as kube-system, which 'kernel
meter' refuses to meter. GKE's other managed namespaces, such as
gke-managed-system, are not refused: one the kernel meters is bound too. It
grants no Secret, Service, write verb or watch. Once granted, 'kernel meter',
'kernel deploy' and 'run' bind the reader in each namespace they start
metering, as this command's prompt says ("now and later"); 'kernel meter
--remove' leaves that binding in place.

Then, as the reader, it reads the namespaces farcast manages, retrying for up
to 8 minutes while IAM propagates, and asks the API server five questions,
each of which must be no: may it create deployments in farcast-system, get
secrets there, patch deployments/scale there, list secrets anywhere, or list
pods in kube-system, where its RBAC never binds it? A yes means the role the
Cloud Shell script granted is stronger than roles/container.clusterViewer,
and nothing is recorded; run again on a granted reader, it withdraws the
earlier verification, so reads refuse until a clean grant. The questions
sample; a role whose only extra powers are others does not show.

Once the reader is verified and recorded, it grants the reader its reads at
Google, as the instance's writer: roles/artifactregistry.reader on the
instance's image registry, and roles/storage.objectViewer and
roles/storage.legacyBucketReader on its storage bucket, each where the
record names one, never on the project. A failed verification grants
nothing. Then, as the reader, it reads each, retrying for up to 8 more
minutes while IAM propagates, and records each only once the reader has
read it; one it cannot read is left unrecorded, and the run ends naming
'farcast reader grant' again. From then on the plans and the storage reads
read them as the reader. With these grants the reader reads the bucket's
ciphertext under its opaque names, and the instance's images, FarCast's own
and the operator's, in plaintext. Run it again to repair a grant lost at
Google, and to grant a bucket created since its last run, which 'farcast
storage deploy', 'storage cp' and 'secret set' say when they made one. The
bindings at Google stay when a verification is withdrawn, until a human
removes them.

It asks in a terminal: it opens the reader it verifies as before the
question, and the instance's writer only after the yes. --yes never covers
it, and is refused: it gives a Google identity read access to the cluster.
--plan prints the RBAC it would apply and the Google grants it would make,
with the plan's digest. It reads no cluster and no terminal, so it is the same plan in a terminal or not, and it
changes nothing. --confirm <digest> computes the plan again. If anything the
plan binds has changed since, it refuses, having written nothing. Otherwise
it opens the reader and the writer, applies exactly that plan without
asking, verifies it as the reader as above, and records it. A plan for a
reader that is not recorded, not uploaded or not the one farcast derives is
blocked, and its --confirm refuses.

The RBAC is applied in-process, with server-side apply, as the instance's
writer, on the route its record names: on fallback 3 the installer's key in
credentials.yaml (the Google-made key 'farcast install --google-made-key'
stored); on the certificate route this machine's writer certificate, an mTLS
exchange at Google's STS and then generateAccessToken as the writer's
account. The writer opens only after consent, and opening it on the
certificate route may renew its leaf on this machine.`)
}

func (c *readerGrantCommand) SetFlags(fs *flag.FlagSet) {
	const usage = "refused: reader grant gives a Google identity read access to the cluster, so it asks in a terminal, or takes --plan and then --confirm <digest>"
	fs.BoolVar(&c.yes, "yes", false, usage)
	fs.BoolVar(&c.yes, "y", false, usage)
	c.consent.register(fs)
}

func (c *readerGrantCommand) ensureDefaults() {
	if c.newApplier == nil {
		c.newApplier = func(r clusterRef) (clusterApplier, error) {
			// A refusal returns a nil applier, never a nil *cluster.Client
			// inside a non-nil one.
			cl, err := openWriter(r)
			if err != nil {
				return nil, err
			}
			return cl, nil
		}
	}
	if c.newReader == nil {
		c.newReader = openReaderVerifier
	}
	if c.openProvider == nil {
		c.openProvider = openProviderDefault
	}
	if c.openBucketGrants == nil {
		c.openBucketGrants = openBucketGrantsDefault
	}
	if c.interactive == nil {
		c.interactive = isInteractive
	}
	if c.now == nil {
		c.now = time.Now
	}
	if c.sleep == nil {
		c.sleep = sleepContext
	}
}

// openReaderVerifier is newReader's default: openCluster as the reader, with
// Verifying set, so the reader opens whether or not it was verified before (a
// first grant, or a re-run). It is the only place Verifying is set.
func openReaderVerifier(r clusterRef) (readerVerifier, error) {
	r.Identity, r.Verifying = kube.Reader, true
	c, err := openCluster(r)
	if err != nil {
		return nil, err
	}
	return c, nil
}

// sleepContext waits for d, or until ctx ends.
func sleepContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// prepare is what Run sets before it decides anything: the unset seams. Its
// event log is the env's own, which each step asks.
func (c *readerGrantCommand) prepare(_ *Env) { c.ensureDefaults() }

func (c *readerGrantCommand) Run(ctx context.Context, env *Env, args []string) error {
	if len(args) != 1 {
		return usagef("reader grant takes one instance name")
	}
	name := args[0]
	// The answers are counted first, so --yes beside --plan or --confirm is
	// the three-way usage error, not the --yes refusal (A23-16).
	mode, digest, err := c.consent.mode(c.yes)
	if err != nil {
		return err
	}
	if c.yes {
		shown := name
		if validateInstanceName(name) != nil {
			shown = "<instance>"
		}
		return usagef(msgReaderGrantYes, shown)
	}
	c.prepare(env)

	// 2. The record must be one farcast renders from before anything is
	// rendered, asked or applied; a reader on a route openRole refuses other
	// than none, or that is not recorded, not uploaded or not the one
	// farcast derives, is the plan's block.
	meta, err := loadReaderRecord(env.ConfigDir, name)
	if err != nil {
		return err
	}
	checked := env.Events.checking(mode)
	p, b, err := c.plan(ctx, env, meta)
	if err != nil {
		return err
	}
	switch mode {
	case consentPlan:
		// Read in a terminal or not, the plan is the same: it never asks.
		return printPlan(env, b, c.now())
	case consentConfirm:
		if err := checked(confirmPlan(b, digest)); err != nil {
			return err
		}
	default:
		if p.refused != nil {
			return p.refused
		}
		// 4. Consent, in a terminal only. With no terminal the refusals
		// come in writerReadyHere's order, so a state gives the same kind
		// with a terminal and without (ADR 0024 M3b.8): first the recorded
		// endpoint, the record and cluster-ca.crt as the writer's open checks
		// them (clusterEndpoint, writerReadyHere's first step), in the open's
		// words. Then, where this machine does not open the writer
		// (writerOpensHere, ADR 0024 M3b.7), the terminal and --confirm
		// msgReaderGrantTerminal offers would each refuse at the writer, so
		// the refusal says what reader grant does and when (writerStep)
		// instead. Where it opens the writer and could not (writerReadyHere:
		// its key, told by a stat), both would refuse too, so the refusal is
		// the writer's own, as git-credential's step 4 gives it.
		if !c.interactive(env) {
			if _, err := clusterEndpoint(env.ConfigDir, meta, kube.Writer); err != nil {
				return err
			}
			if !writerOpensHere(meta) {
				return refuse(errCredentialMissing, msgReaderGrantNoWriter, name, writerStep(meta))
			}
			if err := writerReadyHere(env, meta); err != nil {
				return err
			}
			return usagef(msgReaderGrantTerminal)
		}
		// In a terminal, a writer this machine could not open is refused in
		// the words its open would give (writerReadyHere: the recorded
		// endpoint, the record and cluster-ca.crt as the writer's open checks
		// them, the writer's route, and, by a stat, its key), before the
		// question and before the verifying reader is opened (ADR 0024
		// M3b.8): the yes could not be carried out.
		if err := writerReadyHere(env, meta); err != nil {
			return err
		}
	}

	// The reader that step 6 verifies as is opened before anything is asked
	// or applied. Every refusal openCluster makes is local (the endpoint
	// rule, the cluster CA, reader.key) and it sends nothing (design §3.5),
	// so a reader that could never verify the grant is refused before a
	// Google identity is given RBAC. Under --confirm it opens only after the
	// comparison.
	v, err := c.newReader(clusterRef{Dir: env.ConfigDir, Meta: meta, Identity: kube.Reader, Warn: env.Err})
	if err != nil {
		return err
	}
	// --confirm is the consent: the operator read the plan this one is.
	if mode == consentAsk {
		ok, err := newPrompter(env.In, env.Err).yesNo(fmt.Sprintf(msgReaderGrantPrompt,
			p.email, name, strings.Join(p.bound, ", "), strings.Join(readerConfigMaps, ", "),
			strings.Join(readerServiceAccounts, ", "), readerGrantPromptGoogle(meta, p.grants)))
		if err != nil {
			return err
		}
		if !ok {
			fprintln(env.Err, "Aborted.")
			return nil
		}
	}
	// The writer that applies the RBAC opens only now, after the consent
	// (ADR 0024 M3b.8): the answer in a terminal, or --confirm's comparison.
	// Opening it sends nothing (ADR 0023 M2.5, A20-10), so an instance this
	// machine cannot write as is refused before anything is applied; on the
	// certificate route it opens this machine's writer keys, which may renew
	// the writer's leaf.
	applier, err := c.newApplier(clusterRef{Dir: env.ConfigDir, Meta: meta, Identity: kube.Writer, Warn: env.Err, Consent: writerConsent(mode, true)})
	if err != nil {
		return err
	}
	recorded, err := c.grant(ctx, env, name, meta, p, v, applier, writerConsent(mode, true))
	if err != nil {
		return inOwnWords(err)
	}
	now := recorded.Reader.GrantedAt

	// 8 to 10. The reader's Google grants, as the writer, with this run's
	// consent; their probes, as the reader verified above; and the record
	// of each that read (ADR 0024 M3b.11, E3, E9). A failure of either is
	// returned once the record says what read.
	recorded, err = c.grantGoogleReads(ctx, env, recorded, p.email, writerConsent(mode, true), p.grants)
	if err != nil {
		return inOwnWords(err)
	}
	return env.Printer.Print(readerGrantResult{
		Instance: name, Email: p.email, Scope: readerScopeMetered, Namespaces: p.bound, GrantedAt: now,
		Repository: recorded.Reader.Repository, Bucket: recorded.Reader.Bucket,
	})
}

// errReaderGrantUnseen is a grant of the reader that nobody was shown:
// farcast's bug (internal).
var errReaderGrantUnseen = withKind(kindInternal, errors.New("the instance's reader is granted only once a plan or a question was answered, and never by --yes; nothing was applied"))

// grant is steps 5 to 7 of 'reader grant', on meta and the plan p, whose
// reader v verifies as and whose writer, applier, was opened after its
// consent: the RBAC's apply, the verification, and only then the record,
// which it returns as written. Its failures name nothing to run (remedied):
// Run adds reader grant's own. Its phases and grantGoogleReads' name no
// part: a whole install's log gives them the one it is at, partReader.
//
// consent is the one applier was opened with. --yes gives the reader nothing,
// so it is refused here too, whoever calls.
func (c *readerGrantCommand) grant(ctx context.Context, env *Env, name string, meta *config.InstanceMetadata, p preparedReaderGrant,
	v readerVerifier, applier clusterApplier, consent roleConsent) (*config.InstanceMetadata, error) {
	if !answeredConsent(consent) {
		return nil, errReaderGrantUnseen
	}
	email := p.email
	// The verification's refusals name the reader as readerInRefusals says:
	// on the certificate route, never by its email.
	shown := readerInRefusals(meta, email)

	// 5. The apply, in-process as the writer, on the route the record names.
	// A 403 it meets says whose it was (writerRefused); the verification's
	// errors below are the reader's, and do not.
	deployed := env.Events.step(phaseDeploy, "")
	if err := deployed(applier.Apply(ctx, p.stream)); err != nil {
		return nil, fmt.Errorf("apply instance %q's reader RBAC: %w; nothing was recorded", name, writerRefused(err, meta))
	}

	// 6. The verification, as the reader opened above.
	mayRead := env.Events.step(phaseClusterRead, "")
	if err := mayRead(c.verifyRead(ctx, env, v, name, shown)); err != nil {
		return nil, err
	}
	noMore := env.Events.step(phaseReadOnly, "")
	if err := noMore(c.verifyReadOnly(ctx, env, v, name, shown, meta.Reader)); err != nil {
		return nil, err
	}

	// 7. Recorded only now.
	now := c.now().UTC()
	recorded, err := env.ConfigDir.UpdateInstanceMetadata(name, func(m *config.InstanceMetadata) error {
		if m.Reader == nil || m.Reader.Email != email {
			return grantAgain(fmt.Errorf("instance %q's reader was changed by another command while this one ran; nothing was recorded", name), "; ", name)
		}
		m.Reader.GrantedAt = now
		m.Reader.Scope = readerScopeMetered
		m.UpdatedAt = now
		return nil
	})
	if err != nil {
		return nil, inBothWords(err, func(err error) error {
			return fmt.Errorf("record instance %q's reader as verified: %w", name, err)
		})
	}
	return recorded, nil
}

// readerGrantResources are the resources 'reader grant' grants the reader
// its read of at Google (ADR 0024 M3b.11, E3): the image registry the
// record names, then its bucket, each only where the record names it. A
// bucket that was only named is left out: nobody made it, or a stranger holds
// that name (config.Storage).
func readerGrantResources(meta *config.InstanceMetadata) []readerResource {
	var out []readerResource
	for _, r := range []readerResource{resourceRepository, resourceBucket} {
		if r == resourceBucket && !storage.BucketCreated(meta) {
			continue
		}
		if recorded, _, _ := readerTarget(meta, r); recorded != "" {
			out = append(out, r)
		}
	}
	return out
}

// readerMember is the principal the reader's Google grants name: its
// service account, by the email grantableReader returned (on the
// uploaded-key route the derived reader, on the certificate route the
// record's account), never the writer and never a pool principal.
func readerMember(email string) string { return "serviceAccount:" + email }

// readerGrantFacts are the plan's facts of the reader's Google grants (ADR
// 0024 M3b.11, E3), in readerGrantResources' order: for each, the grant
// (plan.ReaderGrantFact) and the cloud change it is (plan.CloudFact).
func readerGrantFacts(meta *config.InstanceMetadata, email string, res []readerResource) []plan.Fact {
	var facts []plan.Fact
	member := readerMember(email)
	for _, r := range res {
		_, _, target := readerTarget(meta, r)
		switch r {
		case resourceRepository:
			facts = append(facts,
				plan.ReaderGrantFact{Type: plan.TypeReaderGrant, Resource: plan.ReaderGrantRepository, Target: target, Member: member,
					Roles: []string{readerRepositoryRole}},
				plan.CloudFact{Type: plan.TypeCloud, Service: plan.CloudArtifactRegistry, Action: plan.CloudSetReaderRepositoryGrant, Target: target})
		case resourceBucket:
			facts = append(facts,
				plan.ReaderGrantFact{Type: plan.TypeReaderGrant, Resource: plan.ReaderGrantBucket, Target: target, Member: member,
					Roles: slices.Clone(readerBucketRoles)},
				plan.CloudFact{Type: plan.TypeCloud, Service: plan.CloudStorage, Action: plan.CloudSetReaderBucketGrant, Target: target})
		}
	}
	return facts
}

// readerGrantPromptGoogle is the prompt's clause for the reader's Google
// grants (msgReaderGrantPromptGoogle): "" for none.
func readerGrantPromptGoogle(meta *config.InstanceMetadata, res []readerResource) string {
	var parts []string
	for _, r := range res {
		_, _, target := readerTarget(meta, r)
		switch r {
		case resourceRepository:
			parts = append(parts, readerRepositoryRole+" on the image registry "+target)
		case resourceBucket:
			parts = append(parts, strings.Join(readerBucketRoles, " and ")+" on "+target)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return fmt.Sprintf(msgReaderGrantPromptGoogle, strings.Join(parts, ", and "))
}

// grantGoogleReads is steps 8 to 10 of 'reader grant' (ADR 0024 M3b.11, E3,
// E9), on meta, the record as step 7 left it, its reader verified: the
// reader's Google grants on res, as the writer with consent
// (grantReaderResources); then a probe of each grant whose write returned,
// as the reader (probeReaderResources); then one record write, which
// refuses a reader whose email changed meanwhile, as step 7's does, and
// records each probed resource that read and clears each that did not. A
// resource whose grant failed keeps what the record held. It returns the
// record as written, and then the grants' failure, or else the probes',
// which name nothing to run (remedied). With nothing in res it does nothing.
func (c *readerGrantCommand) grantGoogleReads(ctx context.Context, env *Env, meta *config.InstanceMetadata, email string, consent roleConsent,
	res []readerResource) (*config.InstanceMetadata, error) {
	if len(res) == 0 {
		return meta, nil
	}
	name := meta.Name
	done := env.Events.step(phaseGrant, "")
	granted, grantErr := grantReaderResources(ctx, env, meta, email, consent, res, c.openProvider, c.openBucketGrants)
	_ = done(grantErr)
	read, probeErr := c.probeReaderResources(ctx, env, meta, granted)
	now := c.now().UTC()
	recorded, err := env.ConfigDir.UpdateInstanceMetadata(name, func(m *config.InstanceMetadata) error {
		if m.Reader == nil || m.Reader.Email != email {
			return grantAgain(fmt.Errorf("instance %q's reader was changed by another command while this one ran, so what it reads at Google was not recorded", name), "; ", name)
		}
		for _, r := range granted {
			value, _, _ := readerTarget(meta, r)
			if !slices.Contains(read, r) {
				value = ""
			}
			switch r {
			case resourceRepository:
				m.Reader.Repository = value
			case resourceBucket:
				m.Reader.Bucket = value
			}
		}
		m.UpdatedAt = now
		return nil
	})
	if err != nil {
		return nil, inBothWords(err, func(err error) error {
			return fmt.Errorf("record what instance %q's reader reads at Google: %w", name, err)
		})
	}
	if grantErr != nil {
		return nil, grantErr
	}
	if probeErr != nil {
		return nil, probeErr
	}
	return recorded, nil
}

// grantReaderResources grants the reader, by email, its read of each
// resource in res at Google (ADR 0024 M3b.11, E3), as the instance's writer
// with consent: the registry through writerSource, open and planck's
// RegistryReaderAccess (readerRepositoryRole), the bucket through
// storageWriterSource, openGrants and EnsureMember (readerBucketRoles),
// which proves the bucket's labels first. It writes no record. It returns
// the resources whose write returned, and the first failure, in
// msgReaderGoogleGrantFailed's words; a provider without the capability is
// refused internal, with nothing written there. A failure on one resource
// does not stop the next.
func grantReaderResources(ctx context.Context, env *Env, meta *config.InstanceMetadata, email string, consent roleConsent, res []readerResource,
	open providerOpener, openGrants func(ctx context.Context, env *Env, meta *config.InstanceMetadata, src roleSource) (bucketGrants, error)) ([]readerResource, error) {
	member := readerMember(email)
	var done []readerResource
	var first error
	for _, r := range res {
		err := grantReaderResource(ctx, env, meta, member, consent, r, open, openGrants)
		if err != nil {
			if first == nil {
				_, _, target := readerTarget(meta, r)
				first = grantAgain(fmt.Errorf(msgReaderGoogleGrantFailed, meta.Name, target, err), "; ", meta.Name)
			}
			continue
		}
		done = append(done, r)
	}
	return done, first
}

// errNoReaderGrantCapability is a provider that cannot grant the reader
// its read of a resource: farcast's bug, or a provider no adapter of this
// step grants on (internal).
var errNoReaderGrantCapability = withKind(kindInternal, errors.New("the instance's provider cannot grant the reader its read; nothing was granted there"))

// grantReaderResource is one of grantReaderResources' grants.
func grantReaderResource(ctx context.Context, env *Env, meta *config.InstanceMetadata, member string, consent roleConsent, r readerResource,
	open providerOpener, openGrants func(ctx context.Context, env *Env, meta *config.InstanceMetadata, src roleSource) (bucketGrants, error)) error {
	switch r {
	case resourceRepository:
		src, err := writerSource(env.ConfigDir, meta, consent)
		if err != nil {
			return err
		}
		p, err := open(meta, src)
		if err != nil {
			return err
		}
		access, ok := p.(planck.RegistryReaderAccess)
		if !ok {
			return errNoReaderGrantCapability
		}
		_, err = access.GrantRegistryRole(ctx, registryRefFor(meta), readerRepositoryRole, member)
		return err
	case resourceBucket:
		src, err := storageWriterSource(env.ConfigDir, meta, consent)
		if err != nil {
			return err
		}
		g, err := openGrants(ctx, env, meta, src)
		if errors.Is(err, storage.ErrNoBucketGrants) {
			return errNoReaderGrantCapability
		}
		if err != nil {
			return err
		}
		_, err = g.EnsureMember(ctx, meta.Storage.Bucket, readerBucketRoles, member)
		return err
	}
	return errors.New("cli: a reader grant names no resource")
}

// probeReaderResources is E9's probe (ADR 0024 M3b.11): each resource in
// res, which the writer has just granted the reader, read as the reader
// (readerProbeSource), the registry through open and RegistryReadable, the
// bucket through storage's open with no keyring, whose Validate reads the
// bucket's labels. A refusal of the reader's credential at Google (a 401
// or a 403: planck.ErrRegistryRefused, datasphere.ErrPermissionDenied) is
// retried on verifyRead's schedule, after 5, 10, 20 and 40 seconds, then
// every 60, until 8 minutes have passed, each attempt reading every
// resource not yet read; the first retry says why it waits. The attempts
// are counted from 1 in each call: a whole install probes the registry, and
// once there is one the bucket. It returns the resources that read, and the
// first failure in res' order: a refusal that outlasted the wait
// (msgReaderProbeTimedOut) or any other failure, which is not retried
// (msgReaderProbeFailed).
func (c *readerGrantCommand) probeReaderResources(ctx context.Context, env *Env, meta *config.InstanceMetadata, res []readerResource) ([]readerResource, error) {
	if len(res) == 0 {
		return nil, nil
	}
	probed := env.Events.step(phaseProbe, "")
	deadline := c.now().Add(readerPropagation)
	pending := slices.Clone(res)
	failed := map[readerResource]error{}
	var read []readerResource
	var registry planck.RegistryReaderAccess
	for attempt := 0; ; attempt++ {
		var refused []readerResource
		for _, r := range pending {
			err := c.probeReaderResource(ctx, env, meta, r, &registry)
			_, _, target := readerTarget(meta, r)
			switch {
			case err == nil:
				read = append(read, r)
			case errors.Is(err, planck.ErrRegistryRefused), errors.Is(err, datasphere.ErrPermissionDenied):
				refused = append(refused, r)
				failed[r] = grantAgain(fmt.Errorf(msgReaderProbeTimedOut, meta.Name, target, readerPropagation, err), "; ", meta.Name)
			default:
				failed[r] = grantAgain(fmt.Errorf(msgReaderProbeFailed, meta.Name, target, err), "; ", meta.Name)
			}
		}
		pending = refused
		left := deadline.Sub(c.now())
		if len(pending) == 0 || left <= 0 {
			break
		}
		wait := min(readerBackoffAt(attempt), left)
		sayPropagating(env, phaseProbe, attempt+1, wait, deadline)
		if err := c.sleep(ctx, wait); err != nil {
			return read, err
		}
	}
	for _, r := range res {
		if err, ok := failed[r]; ok && !slices.Contains(read, r) {
			return read, err
		}
	}
	return read, probed(nil)
}

// probeReaderResource is one probe of probeReaderResources, as the reader:
// the registry's read through the provider registry holds, opened once and
// kept there, or the bucket's labels through a storage session with no
// keyring.
func (c *readerGrantCommand) probeReaderResource(ctx context.Context, env *Env, meta *config.InstanceMetadata, r readerResource, registry *planck.RegistryReaderAccess) error {
	switch r {
	case resourceRepository:
		if *registry == nil {
			src, err := readerProbeSource(env.ConfigDir, meta, sourcePlan, kube.ScopesRegistry)
			if err != nil {
				return err
			}
			p, err := c.openProvider(meta, src)
			if err != nil {
				return err
			}
			access, ok := p.(planck.RegistryReaderAccess)
			if !ok {
				return errNoReaderGrantCapability
			}
			*registry = access
		}
		return (*registry).RegistryReadable(ctx, registryRefFor(meta))
	case resourceBucket:
		src, err := readerProbeSource(env.ConfigDir, meta, sourceStorageRead, kube.ScopesStorage)
		if err != nil {
			return err
		}
		_, err = openStorageAs(ctx, env, meta, src, storage.Options{WithoutKeyring: true})
		return err
	}
	return errors.New("cli: a reader probe names no resource")
}

// preparedReaderGrant is every decision reader grant executes, made once by
// its plan: an interactive run and --confirm both execute from it.
type preparedReaderGrant struct {
	// email is the reader the RBAC binds, and bound the namespaces it is
	// bound in: farcast-system, then each the kernel meters.
	email  string
	bound  []string
	stream []byte
	// refused is grantableReader's refusal, which the plan carries as its
	// block; an interactive run returns it as it is.
	refused error
	// grants are the resources the reader is granted its read of at Google
	// once verified (ADR 0024 M3b.11, E3): readerGrantResources.
	grants []readerResource
}

// plan is reader grant's plan (design §9.4, A23-41): it reads the record
// alone, never the cluster or the terminal. Its facts are the reader fact,
// then a write for each document of the RBAC: the cluster-wide namespaces
// grant and its binding, the rule set, the ServiceAccounts' Role and its
// RoleBinding in farcast-system (A33-16), and one binding per bound
// namespace, 5 writes and 1 more per namespace; then, since ADR 0024 M3b.11
// (E3), for the registry and the bucket the record names, the reader's
// Google grant and the cloud change it is. A reader on a route openRole
// refuses other than none, or that is not recorded, not uploaded, or not the
// one farcast derives, blocks it, with no fact (A23-18, grantableReader).
func (c *readerGrantCommand) plan(_ context.Context, env *Env, meta *config.InstanceMetadata) (preparedReaderGrant, plan.Bound, error) {
	b := newBound("reader grant", meta, "none", "")
	var p preparedReaderGrant
	email, err := grantableReader(env.ConfigDir, meta)
	if err != nil {
		if !errors.Is(err, errCredentialMissing) {
			return p, plan.Bound{}, err
		}
		p.refused = err
		b.Blocked = []plan.Block{blockOf(err)}
		return p, b, nil
	}

	// 3. The RBAC, with farcast-system and every namespace the kernel meters.
	var metered []string
	if meta.Kernel != nil {
		metered = meta.Kernel.Namespaces
	}
	if p.stream, err = renderReaderRBAC(email, metered); err != nil {
		return p, plan.Bound{}, err
	}
	if p.bound, err = readerBoundNamespaces(metered); err != nil {
		return p, plan.Bound{}, err
	}
	writes, err := applyFacts(p.stream)
	if err != nil {
		return p, plan.Bound{}, err
	}
	p.email = email
	reader := plan.ReaderFact{
		Type: plan.TypeReader, Email: email, IAMRole: readerIAMRole, Scope: readerScopeMetered,
		Namespaces: slices.Clone(p.bound), Resources: slices.Clone(readerResources), ConfigMaps: slices.Clone(readerConfigMaps),
		ServiceAccounts: slices.Clone(readerServiceAccounts),
	}
	b.Facts = append([]plan.Fact{reader}, writes...)
	// The reader's Google grants (ADR 0024 M3b.11, E3), from the record
	// alone: the registry and the bucket it names, each granted whether or
	// not the record shows it granted, so a run repairs a lost grant.
	p.grants = readerGrantResources(meta)
	b.Facts = append(b.Facts, readerGrantFacts(meta, email, p.grants)...)
	return p, withIdentityRoute(b, meta), nil
}

// grantableReader is step 2 of 'reader grant': the record must hold a reader
// with an uploaded key, whose email is the one farcast derives for the
// instance. It returns the email the RBAC binds. On the certificate route
// (ADR 0024 M3b.7) nothing is uploaded, and no key id is required.
//
// A reader on a route openRole refuses other than none (the public-key
// route, the Google-made-key route, which is the writer's, or any other) is
// refused first, in openRole's own words (readerRouteRefused), whatever the
// record holds: reader grant's verifying open would refuse it, and 'reader
// init' and 'reader record' refuse it too, so neither is named. It is the
// plan's block, so --plan, --confirm, a terminal run and a run with no
// terminal each meet it before anything is asked, opened or sent.
func grantableReader(dir config.Dir, meta *config.InstanceMetadata) (string, error) {
	name := meta.Name
	if err := readerRouteRefused(name, meta); err != nil {
		return "", err
	}
	if meta.Reader == nil {
		return "", noReaderRecorded(meta)
	}
	if meta.Reader.KeyID == "" && routeOf(meta, config.RoleReader) != config.RouteCertificate {
		return "", refuse(errCredentialMissing, "instance %q's reader key is not yet uploaded; run the printed Cloud Shell script, then 'farcast reader record %s --key-id <id>'", name, name)
	}
	return readerSubject(dir, meta)
}

// readerInRefusals is how reader grant's refusals name the reader, after
// the words "the reader": by its email on every route but the certificate
// route, and there (ADR 0024 M3b.7) as the "account the record names", since
// no error quotes an email of the certificate route. The plan's reader
// fact, the prompt and the result line keep the email on every route: the
// RBAC binding the operator consents to names that account, and the plan's
// digest covers it. Only the errors leave it out. A remote party's words in
// them hold none either, on any route (ADR 0024 M3b.12, F8): kube withholds
// every account from the API server's Status words and Warnings, and the
// Cloud Storage, Artifact Registry, IAM, container API and registry clients
// from Google's and the registry's messages, before an error is made. Those
// sources are what a search of the code found, not a proof that there are no
// others.
func readerInRefusals(meta *config.InstanceMetadata, email string) string {
	if routeOf(meta, config.RoleReader) == config.RouteCertificate {
		return "account the record names"
	}
	return email
}

// verifyRead is one read as the reader, retried on a 401 or a 403 while IAM
// propagates: after 5, 10, 20 and 40 seconds, then every 60, until 8 minutes
// have passed, the last wait cut short so the last attempt is at 8 minutes.
// The first retry says why it waits. Any other failure is not retried. Its
// refusals name the reader as reader, readerInRefusals' words.
func (c *readerGrantCommand) verifyRead(ctx context.Context, env *Env, v readerVerifier, name, reader string) error {
	deadline := c.now().Add(readerPropagation)
	for attempt := 0; ; attempt++ {
		_, err := v.NamespacesLabelled(ctx, readerGrantSelector)
		if err == nil {
			return nil
		}
		if !errors.Is(err, tkube.ErrUnauthorized) && !errors.Is(err, tkube.ErrForbidden) {
			return fmt.Errorf("read instance %q's cluster as the reader %s: %w; nothing was recorded", name, reader, err)
		}
		now := c.now()
		left := deadline.Sub(now)
		if left <= 0 {
			return grantAgain(fmt.Errorf("the reader %s still cannot read instance %q's cluster after %s: %w; its RBAC is applied and nothing was recorded. "+
				"Check that the Cloud Shell script granted it roles/container.clusterViewer",
				reader, name, readerPropagation, err), ", then ", name)
		}
		wait := min(readerBackoffAt(attempt), left)
		sayPropagating(env, phaseClusterRead, attempt+1, wait, deadline)
		if err := c.sleep(ctx, wait); err != nil {
			return err
		}
	}
}

// sayPropagating says that phase's try, from 1, was refused and is made
// again after wait, until deadline: why, once, after the first, or, under
// --events, a wait for each.
func sayPropagating(env *Env, phase string, try int, wait time.Duration, deadline time.Time) {
	if env.Events != nil {
		env.Events.wait(phase, "", eventWaited{attempt: try, retryIn: wait, until: deadline})
		return
	}
	if try == 1 {
		fprintf(env.Err, msgReaderPropagating+"\n", deadline.Format(time.TimeOnly))
	}
}

// verifyReadOnly makes the five reviews as the reader. The first that is
// allowed refuses the grant; on a reader verified before, it first withdraws
// that verification, so reads refuse until a clean grant. A review that fails,
// or whose "no" proves nothing (an evaluationError, kube.ErrUnreadable),
// records nothing and leaves an earlier verification as it was. Its
// refusals name the reader as reader, readerInRefusals' words.
func (c *readerGrantCommand) verifyReadOnly(ctx context.Context, env *Env, v readerVerifier, name, reader string, before *config.Reader) error {
	for _, r := range readerReviews {
		allowed, err := v.CanI(ctx, r.attrs)
		if err != nil {
			return fmt.Errorf("ask, as the reader %s, whether it may %s: %w; nothing was recorded", reader, r.what, err)
		}
		if !allowed {
			continue
		}
		if before == nil || (before.GrantedAt.IsZero() && before.Scope == "") {
			return fmt.Errorf(msgReaderNotReadOnly, reader, r.what, r.why)
		}
		if err := withdrawReaderGrant(env.ConfigDir, name); err != nil {
			return grantAgain(fmt.Errorf("the reader %s may %s; %s, and its earlier verification could not be withdrawn (%v), "+
				"so reads may still open it", reader, r.what, r.why, err), ": ", name)
		}
		return fmt.Errorf(msgReaderWithdrawn, reader, r.what, r.why)
	}
	return nil
}

// withdrawReaderGrant clears the reader's GrantedAt and Scope, so openCluster
// refuses the reader and no later command binds it in a namespace it meters,
// and the registry and bucket its record shows granted (ADR 0024 M3b.11), so
// no plan or storage read reads as it. The bindings at Google stay, until a
// human removes them or the account.
func withdrawReaderGrant(dir config.Dir, name string) error {
	_, err := dir.UpdateInstanceMetadata(name, func(m *config.InstanceMetadata) error {
		if m.Reader == nil {
			return nil
		}
		m.Reader.GrantedAt = time.Time{}
		m.Reader.Scope = ""
		m.Reader.Repository = ""
		m.Reader.Bucket = ""
		m.UpdatedAt = time.Now().UTC()
		return nil
	})
	return err
}

// readerGrantResult is what 'reader grant' recorded: since ADR 0024 M3b.11
// also the registry's image-path prefix and the bucket the reader was
// granted and read at Google, "" for none.
type readerGrantResult struct {
	Instance   string    `json:"instance"`
	Email      string    `json:"email"`
	Scope      string    `json:"scope"`
	Namespaces []string  `json:"namespaces"`
	GrantedAt  time.Time `json:"granted_at"`
	Repository string    `json:"repository"`
	Bucket     string    `json:"bucket"`
}

func (r readerGrantResult) Human(w io.Writer) error {
	fprintf(w, "✓ instance %q's reader %s reads the cluster, and was verified read-only\n", r.Instance, r.Email)
	for _, ns := range r.Namespaces {
		fprintf(w, "  "+msgReaderBinding+"\n", r.Email, ns)
	}
	if r.Repository != "" {
		fprintf(w, "  the reader %s may now read the image registry %s (%s)\n", r.Email, r.Repository, readerRepositoryRole)
	}
	if r.Bucket != "" {
		fprintf(w, "  the reader %s may now read gs://%s (%s)\n", r.Email, r.Bucket, strings.Join(readerBucketRoles, ", "))
	}
	fprintf(w, "Every namespace the kernel meters from now on is bound too, by 'kernel meter', 'kernel deploy' and 'run'.\n")
	return nil
}
