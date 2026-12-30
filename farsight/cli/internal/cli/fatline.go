package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"go/version"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	dsdeploy "github.com/sofmon/farcast/datasphere/deploy"
	"github.com/sofmon/farcast/farsight/cli/internal/buildinfo"
	"github.com/sofmon/farcast/farsight/cli/internal/cluster"
	"github.com/sofmon/farcast/farsight/cli/internal/components"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/image"
	"github.com/sofmon/farcast/farsight/cli/internal/keyholder"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/oci"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/fatline/deploy"
	"github.com/sofmon/farcast/planck"
	_ "github.com/sofmon/farcast/planck/providers" // register cloud adapters (gke)
)

// fatlineRolloutTimeout bounds the wait for FatLine's Pods to become ready.
// Both the first deploy and a redeploy use it, so an operator never has to
// learn two different patience budgets for the same workload. A variable, so
// a test of Pods that never become ready need not wait it out.
var fatlineRolloutTimeout = 3 * time.Minute

// clusterApplier is the slice of the cluster client the deploying commands need
// (injectable). WaitExternalIP belongs to the first deploy only — a redeploy
// never re-provisions the carrier — but it stays on the one seam so tests can
// assert that it was *not* called.
type clusterApplier interface {
	Apply(ctx context.Context, manifests []byte) error
	// ApplyAt is Apply of one document over the version that was read, which
	// 'kernel confirm' needs so that two machines at once cannot drop each
	// other's figure (ADR 0026 decision 10).
	ApplyAt(ctx context.Context, manifest []byte, resourceVersion string) error
	// CreateMissingConfigMap leaves one that is there as it is, which is no
	// error: made is then false. kernel deploy makes its two records with it.
	CreateMissingConfigMap(ctx context.Context, manifest []byte) (made bool, err error)
	RolloutStatus(ctx context.Context, namespace, name string, timeout time.Duration) error
	// StatefulSetSettled is asked of a keyholder that was deployed again, whose
	// replicas are replaced one after another.
	StatefulSetSettled(ctx context.Context, namespace, name string) (bool, error)
	WaitExternalIP(ctx context.Context, namespace, name string, timeout time.Duration) (string, error)
	// Namespaces is here so a command can check what it is about to render
	// into before it builds anything (see kernel deploy).
	Namespaces(ctx context.Context) ([]string, error)
	preflighter
	// serviceAccountReader reads a ServiceAccount's uid as the writer, which
	// a grant names (ADR 0023 M2.8, design §33 A33-18).
	serviceAccountReader
	// kernelStateReader reads what the instance has published and what its
	// kernel counted, which 'kernel confirm' and a changed cost limit are
	// checked against (ADR 0026 decision 10).
	kernelStateReader
	// kernelArgsReader reads the cost limit the kernel was given, as the
	// writer (kernel deploy, readKernelLimit).
	kernelArgsReader
	// publicWriter is everything public, which redeploy replaces too
	// (redeployparts.go).
	publicWriter
}

// kernelStateReader is the slice of the cluster client that reads TechnoCore's
// checkpoint (ConfigMapValue) and the route record (ConfigMapData).
type kernelStateReader interface {
	configMapReader
	configMapDataReader
}

// preflighter is the one read a writing command makes as the writer before
// anything it does costs, is asked or is applied (ADR 0023 M2.5, A20-11).
type preflighter interface {
	NamespaceUID(ctx context.Context, name string) (string, error)
}

// preflightUID is that read: farcast-system's uid, as the writer reads it
// (ADR 0023 M2.6, A23-23). It makes the first in-process call as the writer,
// on its route's credential, before anything is applied, so an endpoint or a
// cluster that refuses the writer refuses it before anything was written,
// minted or pushed. "" (no farcast-system yet, a first connect) is no
// failure. A plan that read the cluster as the reader compares it with the
// uid it bound (openConfirmed).
func preflightUID(ctx context.Context, cl preflighter) (string, error) {
	uid, err := cl.NamespaceUID(ctx, deploy.DefaultNamespace)
	if err != nil {
		return "", fmt.Errorf("before changing anything, read the instance's cluster as its writer: %w", err)
	}
	return uid, nil
}

// openWriter is every writing seam's default: openCluster as the instance's
// writer, with the consent r carries (ADR 0024 M3b.8), on the route the
// record names: the installer's service-account key on fallback 3 (ADR 0023
// M2.5), the writer's federated credential on the certificate route. Its
// reads, and the storage key pin's create and replace, run in-process as
// that credential, and since ADR 0023 M2.7 so does its Apply.
func openWriter(r clusterRef) (*cluster.Client, error) {
	r.Identity, r.Verifying = kube.Writer, false
	return openCluster(r)
}

// openReader is what a plan that reads the cluster reads it as (ADR 0023
// M2.6, A23-20): openCluster as the instance's reader, which 'reader grant'
// has verified read-only. It is the default of every plan's reader seam,
// through openReaderDefault, and never the writer: a plan mints no token
// that can write to the cluster. --plan, --confirm and an interactive run
// with a reader 'reader grant' verified read as it (ADR 0024 M3b.8, N1);
// --yes, and an interactive run on the summary path after its yes
// (askSummary), read as the writer they opened instead (design §7.3).
func openReader(r clusterRef) (*cluster.Client, error) {
	r.Identity, r.Verifying, r.Purpose = kube.Reader, false, purposePlan
	return openCluster(r)
}

// The cluster client is what every writing seam opens by default, so the
// check that finds a method by its interface (the pin store) never silently
// stops finding it.
var _ pinStore = (*cluster.Client)(nil)

// msgPinWriterOnly is pinStoreFor's refusal of a ref that is not the
// writer's (ADR 0023 M2.6, A23-20).
const msgPinWriterOnly = "cli: the key pin is written only as the instance's writer"

// pinStoreFor is the pin a writing command reads and writes: its own seam
// when a test set one; otherwise the writer it already opened, when that
// writer reaches the pin too (the cluster client does), so one writer, one
// read of credentials.yaml and one token serve the whole command (A20-10);
// otherwise the default opener. It opens only the writer: a ref of any
// other identity is refused before anything is opened, so no plan reaches
// the pin through it (A23-20); a plan reads the pin through its own reader
// seam, a pinPlanReader.
func pinStoreFor(seam pinStoreOpener, ref clusterRef, cl any) (pinStore, error) {
	if ref.Identity != kube.Writer {
		return nil, errors.New(msgPinWriterOnly)
	}
	if seam != nil {
		return seam(ref)
	}
	if ps, ok := cl.(pinStore); ok {
		return ps, nil
	}
	return defaultPinStore(ref)
}

// imageBuilder is the slice of *image.Builder these commands need (injectable):
// look a reference up, push the image this farcast carries, and — for --source
// or a source build — compile one and push it.
type imageBuilder interface {
	Resolve(ctx context.Context, ref, user, pass string) (string, error)
	BuildAndPush(ctx context.Context, opts image.Options, user, pass string) (image.Pushed, error)
	PushEmbedded(ctx context.Context, opts image.EmbeddedOptions, user, pass string) (image.Pushed, error)
}

// carriedComponents is what this farcast carries (ADR 0023 decision 4): the
// components package, behind a seam so every resolution rule is tested by an
// untagged test binary, which carries nothing.
type carriedComponents interface {
	Embedded() bool
	Lookup(string) (components.Artifact, bool)
	Layer(string) ([]byte, error)
	Base() string
	Revision() string
	Modified() bool
}

// packageCarried adapts the components package's functions.
type packageCarried struct{}

func (packageCarried) Embedded() bool                              { return components.Embedded() }
func (packageCarried) Lookup(n string) (components.Artifact, bool) { return components.Lookup(n) }
func (packageCarried) Layer(n string) ([]byte, error)              { return components.Layer(n) }
func (packageCarried) Base() string                                { return components.Base() }
func (packageCarried) Revision() string                            { return components.Revision() }
func (packageCarried) Modified() bool                              { return components.Modified() }

// providerOpener opens the cloud provider for an instance as the Google
// identity src names (ADR 0024 M3b.9): the plan's reads (sourcePlan) or the
// writer's calls (sourceWriter). It is a named type so the seam is the same
// one in every command that needs it. Every refusal of the record and of
// this machine was made when src was built, before the opener; only the
// real opener resolves it into a token source, and a test's opener never
// does.
type providerOpener func(meta *config.InstanceMetadata, src roleSource) (planck.Provider, error)

// defaultProviderOpener opens the real provider from the instance's recorded
// project and region, with src resolved now into a token source (ADR 0024
// M3b.9, S8d): planck is never handed a service-account key or an empty
// credential by it. A provider's clients fix its identity when first used,
// so a command that plans and then writes opens one provider for each.
func defaultProviderOpener(meta *config.InstanceMetadata, src roleSource) (planck.Provider, error) {
	tokens, err := src.tokens()
	if err != nil {
		return nil, err
	}
	return planck.Open(meta.Provider, planck.Config{
		Project:  meta.Project,
		Location: meta.Region,
		Tokens:   tokens,
	})
}

// The defaults of the provider and image-builder seams, as package variables
// (ADR 0023 M2.6, A23-49): a command whose seam is unset takes these, and the
// package's tests replace them with fakes that refuse, so no test reaches a
// real cloud provider or registry through these seams by leaving one unset.
// Other seams keep defaults that are real, but for connect's dial
// (connectDialDefault) and the three below.
//
// deployerNowDefault is the deployer's clock, a variable for the same
// reason: a test that runs a command through the router, where it cannot
// set the command's own clock, fixes it here, so a plan bound to the UTC
// day (kernel confirm's) is not made on one day and confirmed on the next.
//
// findSourceDefault and findToolchainDefault are the search for a farcast
// checkout and the question to its Go (`go env`, a process from PATH),
// which deciding a build makes in every mode since M2.6. They are variables
// so the package's tests refuse them too: no test runs this machine's Go,
// or binds the checkout it happens to run in, by leaving either unset.
//
// openReaderDefault is what a plan's reader seam opens when a command's own
// is unset (ADR 0023 M2.6c, A23-20): openReader, the instance's cluster as
// its reader. It is a variable so the package's tests refuse it too: no test
// reaches a cluster through a plan by leaving its reader seam unset.
var (
	openProviderDefault providerOpener = defaultProviderOpener
	newBuilderDefault                  = func(progress func(string)) imageBuilder {
		return &image.Builder{Progress: progress}
	}
	deployerNowDefault   = time.Now
	findSourceDefault    = image.FindSource
	findToolchainDefault = image.FindToolchain
	openReaderDefault    = openReader
)

// registryAccess is the instance's ensured registry plus the ability to mint a
// credential for it.
//
// The credential is minted on demand rather than up front, and only by the paths
// that actually push or pull: it lives in memory for one registry call and is
// never written anywhere (ADR 0007 decision 5), because a push credential for
// the instance's registry is a supply-chain foothold on everything the cluster
// runs.
//
// A plan's access to a record that names no registry yet is a registry to
// be created (ADR 0024 M3b.9): create is set, registry is nil, and base is
// the location and name the plan states its ensure for (registryTarget),
// which its images are decided under, with nothing minted or looked up; the
// ensure after consent creates the registry, and the planned decisions are
// rebased onto the prefix it answers (realizeRegistry). No provider is
// opened for it (ADR 0024 M3b.11): nothing is read.
//
// A plan's access to a registry the record names that the plan may not
// read (ADR 0024 M3b.11, E4) is unread: unread is set, with the reader's
// state that makes it so (unreadState), registry is the recorded one, and
// no provider is opened; nothing is minted or looked up, a recorded build
// is kept as recorded and the image this farcast carries is pushed, and the
// writer looks them up after consent (verifyUnread).
type registryAccess struct {
	provider    planck.RegistryProvider
	registry    *planck.Registry
	create      bool
	base        string
	unread      bool
	unreadState string
}

// credentials mints the short-lived push/pull credential. For Artifact Registry
// the username is a fixed literal and the password is a ~60-minute OAuth2 token
// of the identity the provider was opened as (ADR 0024 M3b.9, M3b.11): the
// reader's for a plan's lookups before consent, the writer's for a push and
// for a plan's lookups after consent. An access with no provider (a
// registry to be created, or one unread) mints nothing: farcast's bug.
func (a *registryAccess) credentials(ctx context.Context) (user, pass string, err error) {
	if a.provider == nil {
		return "", "", errors.New("cli: a registry credential was asked of a plan that opened no provider")
	}
	tok, err := a.provider.RegistryToken(ctx)
	if err != nil {
		return "", "", fmt.Errorf("mint a registry credential: %w", err)
	}
	return tok.Username, tok.Password, nil
}

// fatlineDeployer is what every command that deploys one of FarCast's own
// components has in common: the flags and the seams that decide *which* image
// a component runs and how it gets into the cluster. connect and redeploy
// embed it for FatLine and Shrike; kernel deploy and storage deploy hold one
// for TechnoCore and the keyholder.
//
// It is one shared type rather than four copies because those commands must
// never drift on image resolution. That path is the supply chain for the
// instance's network boundary and its key holder — which registry is
// consulted, what counts as a miss rather than a failure, what may be pushed or
// built, and the rule that a deploy is always pinned by digest (ADR 0007
// decision 4). A second, subtly different copy of those rules is exactly how a
// tag-pinned deploy or an unconfirmed build would eventually sneak in.
type fatlineDeployer struct {
	// component is which system workload this deployer resolves. Zero means
	// FatLine, so every existing caller is unchanged.
	component components.Component

	assumeYes bool
	// consent is --plan and --confirm <digest> (ADR 0023 M2.6), registered
	// by each command that has a plan, in its own SetFlags, and never by
	// setYesFlag: a command that registers them must also call consent.mode.
	consent consentFlags
	// fatlineImage is the command's own image flag (--fatline-image,
	// --technocore-image or --datasphered-image): an image deployed as given.
	fatlineImage string
	sourceDir    string
	// embedded is --embedded: deploy the image this farcast carries over an
	// operator-built one, or over one another farcast version deployed.
	embedded bool

	// events is the run's log in the commands that tell the steps below as
	// phases, connect and kernel deploy. The others share the steps and tell
	// none, so there it is nil.
	events *eventLog

	// Seams, overridable in tests; defaulted by ensureDefaults.
	newCluster   func(clusterRef) (clusterApplier, error)
	openProvider providerOpener
	newBuilder   func(progress func(string)) imageBuilder
	findSource   func(dir string) (string, error)
	// findToolchain is image.FindToolchain: the Go a source build compiles
	// with, found when the image is decided (decideBuild), so a build's
	// prompt and its plan name it without either reading the terminal.
	findToolchain func(ctx context.Context, parent []string, dir string) (image.Toolchain, error)
	carried       carriedComponents
	build         func() buildinfo.Info
	now           func() time.Time
}

func (d *fatlineDeployer) ensureDefaults() {
	if d.component.Name == "" {
		d.component = components.FatLine
	}
	if d.newCluster == nil {
		d.newCluster = func(r clusterRef) (clusterApplier, error) {
			// A refusal returns a nil applier, never a nil *cluster.Client
			// inside a non-nil one.
			cl, err := openWriter(r)
			if err != nil {
				return nil, err
			}
			return cl, nil
		}
	}
	if d.openProvider == nil {
		d.openProvider = openProviderDefault
	}
	if d.newBuilder == nil {
		d.newBuilder = newBuilderDefault
	}
	if d.findSource == nil {
		d.findSource = findSourceDefault
	}
	if d.findToolchain == nil {
		d.findToolchain = findToolchainDefault
	}
	if d.carried == nil {
		d.carried = packageCarried{}
	}
	if d.build == nil {
		d.build = buildinfo.Get
	}
	if d.now == nil {
		d.now = deployerNowDefault
	}
}

// The help strings of the image flags, shared so the four commands say the
// same thing.
const (
	embeddedUsage = "deploy the image this farcast carries, replacing an operator-built image or one another farcast version deployed (never implied by --yes)"
	// embeddedFatLineUsage is connect's and redeploy's: there --fatline-image
	// names FatLine's image alone, so --embedded beside it governs the others:
	// Shrike's, and for a redeploy those of the public parts.
	embeddedFatLineUsage = embeddedUsage + "; with --fatline-image, every image but FatLine's"
)

// imageFlagUsage is an image flag's help: who it names, that it must carry a
// digest, and what is deployed without it.
func imageFlagUsage(who string, c components.Component) string {
	return who + " image to deploy, digest-pinned (repository@sha256:…) (default: the image this farcast carries, pushed to the instance registry's " + c.ImagePath + ")"
}

// setImageFlags registers connect's and redeploy's image flags. They are
// declared once so their names, defaults and meaning cannot drift between the
// command that first deploys FatLine and the one that replaces it.
func (d *fatlineDeployer) setImageFlags(fs *flag.FlagSet) {
	// The default is empty rather than a ref: it depends on the instance, which
	// is not known until Run loads its metadata (see decideImage).
	fs.StringVar(&d.fatlineImage, "fatline-image", "", imageFlagUsage("FatLine", components.FatLine))
	fs.StringVar(&d.sourceDir, "source", "", "farcast checkout to build FatLine's and Shrike's images from with this machine's Go; recorded as operator-built")
	fs.BoolVar(&d.embedded, "embedded", false, embeddedFatLineUsage)
}

// setEmbeddedFlag registers --embedded on kernel deploy and storage deploy,
// whose image flag names their only component. Connect and redeploy register
// it in setImageFlags, with the help that says what it governs beside
// --fatline-image.
func (d *fatlineDeployer) setEmbeddedFlag(fs *flag.FlagSet) {
	fs.BoolVar(&d.embedded, "embedded", false, embeddedUsage)
}

// setYesFlag registers -y/--yes. The usage string is the caller's, because what
// the flag waives differs: connect's gate is about money, redeploy's is about
// changing what the boundary runs.
func (d *fatlineDeployer) setYesFlag(fs *flag.FlagSet, usage string) {
	fs.BoolVar(&d.assumeYes, "yes", false, usage)
	fs.BoolVar(&d.assumeYes, "y", false, usage)
}

// imageFlag is the name of the command's own image flag for this component.
func (d *fatlineDeployer) imageFlag() string {
	switch d.component.Name {
	case components.TechnoCore.Name:
		return "--technocore-image"
	case components.Datasphered.Name:
		return "--datasphered-image"
	default:
		return "--fatline-image"
	}
}

// checkImageFlags is every rule on the image flags, checked as usage before
// anything is loaded, asked or called.
func (d *fatlineDeployer) checkImageFlags() error {
	switch {
	case d.embedded && d.sourceDir != "":
		return usagef("--embedded deploys the image this farcast carries and --source builds a new one; pass one or the other")
	case d.embedded && d.fatlineImage != "" && d.imageFlagNamesAll():
		// Only where the image flag names everything the command deploys. On
		// connect and redeploy --fatline-image names FatLine's image alone,
		// and --embedded beside it governs Shrike's (ADR 0023 M1, review
		// finding SEC-2): refusing the pair would leave a Shrike record from
		// another farcast version blocking the break-glass redeploy with a
		// refusal whose remedy is itself refused.
		return usagef("--embedded deploys the image this farcast carries and %s deploys an image as given; pass one or the other", d.imageFlag())
	case d.fatlineImage != "" && d.sourceDir != "":
		// Opposed intents — "deploy exactly this" versus "build from here and
		// deploy that". Resolution answers the image flag before it ever
		// considers --source, so accepting both would silently honour one.
		return usagef("%s deploys an image as given and --source builds a new one; pass one or the other", d.imageFlag())
	case d.embedded && !d.carried.Embedded():
		return usagef("this farcast carries no components (a source build), so --embedded has nothing to deploy")
	case d.fatlineImage != "" && !isPinnedImageRef(d.fatlineImage):
		// Rule 1 (ADR 0023 M1). The builder's push grant covers the whole
		// instance repository, so a tag under system/ can be rewritten by an
		// application build; and nothing is looked up here, so the break-glass
		// path keeps working with no registry and never sends this instance's
		// credential to a host the operator typed.
		return usagef("%s must be digest-pinned (repository@sha256:<64 hex>): a tag can be moved by anything that may push to its repository, and %s is deployed exactly as named",
			d.imageFlag(), d.component.Name)
	}
	return nil
}

// registryHostPattern is a registry host as an image reference names it: DNS
// labels, optionally with a port.
var registryHostPattern = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?)*(?::[0-9]+)?$`)

// isPinnedImageRef reports whether ref is an image flag's value that may be
// deployed exactly as given: host/repository@sha256:<64 hex>, a tag before
// the digest allowed, in the canonical form oci.ParseReference reads it back
// to, and nothing else. A check of the text after '@' alone is not enough:
// the value is written into the workload's YAML as it stands
// (fatline/deploy renders it with text/template, and stays unchanged so no
// component's digest moves), so an empty repository, a host with a space or
// a newline in it, or anything a parser would trim must be refused here.
func isPinnedImageRef(ref string) bool {
	r, err := oci.ParseReference(ref)
	if err != nil || r.String() != ref {
		return false
	}
	return r.Repository != "" && isSHA256(r.Digest) && registryHostPattern.MatchString(r.Registry)
}

// imageFlagNamesAll reports whether the command's own image flag names every
// image the command deploys. It does on kernel deploy and storage deploy,
// which deploy one component each. It does not on connect and redeploy (this
// deployer's FatLine component): --fatline-image names FatLine's image alone,
// and Shrike's is still resolved by the rules, from the carried components
// unless a record keeps another.
func (d *fatlineDeployer) imageFlagNamesAll() bool {
	return d.component.Name != components.FatLine.Name
}

// prechecks reports whether this run may deploy an image this farcast carries
// unless a record keeps another: it carries components, --source was not
// given, and the command's own image flag does not name every image it
// deploys. On connect and redeploy --fatline-image therefore exempts nothing.
func (d *fatlineDeployer) prechecks() bool {
	if !d.carried.Embedded() || d.sourceDir != "" {
		return false
	}
	return d.fatlineImage == "" || !d.imageFlagNamesAll()
}

// precheck refuses a farcast whose carried components it must not push, before
// any prompt, any registry ensure and (outside connect) before the instance's
// record is read. It is a no-op where prechecks is false. On connect and
// redeploy it refuses under --fatline-image too, registry or none: such a
// farcast is not meant to touch an instance.
func (d *fatlineDeployer) precheck() error {
	if !d.prechecks() {
		return nil
	}
	return checkCarried(d.carried, d.build)
}

// notReleaseError is a refusal with its own text that wraps
// buildinfo.ErrNotRelease.
type notReleaseError struct{ msg string }

func (e *notReleaseError) Error() string { return e.msg }
func (e *notReleaseError) Unwrap() error { return buildinfo.ErrNotRelease }

// msgOrSource ends checkCarried's refusal of a version that is no release
// with the flag that goes around it, which install does not take.
const msgOrSource = ", or pass --source <dir> to build the components from a checkout"

// checkCarried refuses carried components that this farcast must not push
// (ADR 0023 decision 4): a version that is not a release, components assembled
// against another base, or components built at another revision than the
// farcast that carries them. Each refusal wraps buildinfo.ErrNotRelease.
func checkCarried(carried carriedComponents, build func() buildinfo.Info) error {
	info := build()
	// The raw version, never imageTag's fold of it: "+dirty" is a valid tag
	// once folded to "-dirty", and that is exactly what must be refused.
	if err := info.CheckRelease(); err != nil {
		reason := err.Error()
		var nr *buildinfo.NotReleaseError
		if errors.As(err, &nr) {
			reason = nr.Reason
		}
		return &notReleaseError{fmt.Sprintf("this farcast is version %s, which is not a release (%s): its components are only pushed under a release's tag. "+
			"Build farcast with farcast-release from a clean commit"+msgOrSource, info.Version, reason)}
	}
	if base := carried.Base(); base != image.BaseImage {
		return &notReleaseError{fmt.Sprintf("this farcast's components were assembled against %s, but it pulls %s; it was not built by farcast-release", base, image.BaseImage)}
	}
	if rev := carried.Revision(); carried.Modified() || rev == "" || rev != info.Revision {
		built, carriedAt := info.Revision, rev
		if built == "" {
			built = "an unrecorded revision"
		}
		if carriedAt == "" {
			carriedAt = "an unrecorded revision"
		}
		if carried.Modified() {
			carriedAt += ", with uncommitted changes"
		}
		return &notReleaseError{fmt.Sprintf("this farcast was built at %s but carries components built at %s; it was not built by farcast-release, and its components are not pushed", built, carriedAt)}
	}
	return nil
}

// ensureRegistry ensures the instance's image registry and returns a handle able
// to mint a credential for it, recording the result locally.
//
// Every deploying command re-ensures on every deploy instead of trusting
// install to have done it (ADR 0007 decision 1): an instance installed before
// instances had registries converges here, rather than failing later as an
// unexplained ImagePullBackOff inside the cluster. The ensure is idempotent,
// and it is not cost-gated — the registry is cents at most (decision 8),
// unlike connect's load balancer. Since ADR 0024 M3b.9 it is a Google write
// made only after the command's consent (realizeRegistry), once per run,
// and a reconnect, which asks nothing, makes none.
//
// It ensures as the instance's writer with the consent c (ADR 0024 M3b.9,
// writerSource): a writer route whose Google calls farcast does not make is
// refused from the record before the provider opens, and the writer itself,
// the installer's key on the Google-made-key route or the federated writer
// on the certificate route, is opened only when the provider is (openRole):
// a key that is missing, unreadable, does not parse or is blank, an
// instance installed with Application Default Credentials, is refused with
// errCredentialMissing in loadInstallerKey's words, and the provider is
// never opened with it (ADR 0023 M2.6c, A26-1). So no deploying command
// ensures a registry as this machine's ADC.
func (d *fatlineDeployer) ensureRegistry(ctx context.Context, env *Env, name string, meta *config.InstanceMetadata, c roleConsent) (*registryAccess, error) {
	src, err := writerSource(env.ConfigDir, meta, c)
	if err != nil {
		return nil, err
	}
	return ensureRegistryAs(ctx, env, name, meta, src, d.openProvider)
}

// registryRequired reports whether this deploy cannot go on without the
// instance's registry. Every rule but rule 1 needs it (rule 2). --fatline-image
// alone does not; --embedded beside it does, because it governs Shrike's image,
// which rules 4 and 5 take from the registry. Deploying FatLine alone instead
// would quietly drop the one thing the operator's --embedded asked for.
func (d *fatlineDeployer) registryRequired() bool {
	return d.fatlineImage == "" || d.embedded
}

// registryFailed is a registry the plan could not read, as the command
// reports it when registryRequired holds: beside --fatline-image it names
// --embedded as what needed the registry, and the way to deploy FatLine
// alone. Since ADR 0024 M3b.9 no plan ensures a registry, so what failed is
// always a read (planRegistry); the ensure after consent fails in
// realizeRegistry's own words.
func (d *fatlineDeployer) registryFailed(err error) error {
	if d.fatlineImage != "" && d.embedded {
		return embeddedNeedsRegistry(err)
	}
	return err
}

// embeddedNeedsRegistry is the refusal when --embedded is given beside
// --fatline-image and there is no registry to take Shrike's image from: the
// instance's registry could not be read, as msgPlanNeedsShrike says it.
func embeddedNeedsRegistry(err error) error {
	return fmt.Errorf("--embedded governs Shrike's image, which is pushed to the instance registry, and the instance's registry could not be read; "+
		"drop --embedded to deploy FatLine alone: %w", err)
}

// ensureRegistryAs is the ensure's body, lifted out so a command that only
// needs to push into the instance's registry — mirroring a toolchain image,
// say — does not have to construct a FatLine deployer to get at it: it opens
// the provider as src, the writer's role source (writerSource), ensures the
// registry and records it.
//
// The registry the ensure answered is checked before it is recorded
// (answeredAsAsked): one that is not the registry the ensure asked for, in
// its location, under its name, with its pull granted to the node account
// it asked for (since ADR 0024 M3b.14), or whose prefix is not an image path
// a push can name, is refused, kind internal, nothing recorded, in
// msgRegistryAnswered's words, which name what was asked and nothing of the
// answer. Every caller refuses before its first push, with what its own
// wrap says was not pushed or deployed.
//
// A record a release left at status deleting is refused first, before the
// provider is opened (releasingRefused, ADR 0024 M3b.13, fix round 1):
// every command that ensures refuses that record when it loads it, and this
// refuses a later caller that does not. Then, at the point of creation,
// the record on disk is checked (fix round 2, the operator's decision of
// 2026-12-18, "Re-check on disk"), before the provider, and so the writer,
// is opened: a record that no longer loads is refused as loadRecord
// refuses it, not_found when it is gone, and one at status deleting by
// releasingRefused, so a command whose record a release marked, or
// removed, after the command loaded it, its question waiting, ensures
// nothing.
func ensureRegistryAs(ctx context.Context, env *Env, name string, meta *config.InstanceMetadata,
	src roleSource, open providerOpener) (*registryAccess, error) {
	if err := releasingRefused(name, meta); err != nil {
		return nil, err
	}
	onDisk, err := loadRecord(env.ConfigDir, name)
	if err != nil {
		return nil, err
	}
	if err := releasingRefused(name, onDisk); err != nil {
		return nil, err
	}
	p, err := open(meta, src)
	if err != nil {
		return nil, err
	}
	rp, ok := p.(planck.RegistryProvider)
	if !ok {
		return nil, fmt.Errorf("provider %q has no image registry: %w", meta.Provider, planck.ErrRegistryUnsupported)
	}
	spec := registrySpec(meta)
	reg, err := rp.EnsureRegistry(ctx, spec)
	if err != nil {
		return nil, fmt.Errorf("ensure the image registry for %q: %w", name, err)
	}
	if !answeredAsAsked(spec, reg) {
		return nil, withKind(kindInternal, fmt.Errorf(msgRegistryAnswered, name, spec.Location, spec.Name))
	}
	recordRegistry(meta, reg)
	meta.UpdatedAt = time.Now().UTC()
	if err := env.ConfigDir.SaveInstanceMetadata(name, meta); err != nil {
		return nil, fmt.Errorf("record the image registry: %w", err)
	}
	return &registryAccess{provider: rp, registry: reg}, nil
}

// msgRegistryAnswered is ensureRegistryAs's refusal of a registry the
// ensure answered that is not the one it asked for: the instance, and the
// location and name asked for (registrySpec), never the answered prefix,
// project or host.
const msgRegistryAnswered = "the image registry the ensure answered for %q is not the one asked for (location %q, name %q); nothing was recorded"

// registryNamePrefix is the prefix planck's Google adapter names an
// instance's repository with (gke's repositoryName: farcast-<instance>, or
// an instance name that already carries it, as it is). The registry an
// ensure asks for is named for the instance (planck.RegistrySpec.Name),
// and registryRefFor relies on the provider deriving the same repository
// from either form.
const registryNamePrefix = "farcast-"

// answeredAsAsked reports whether reg, the registry an ensure of spec
// answered, is the one spec asked for: named for the instance (spec.Name,
// or it under registryNamePrefix); in spec.Location, where spec names one;
// with its pull granted to spec's node account, "serviceAccount:" and its
// email, where spec names one (ADR 0024 M3b.14), so the puller
// recordRegistry records is the account the ensure asked to grant; and
// under a prefix that is an image path a push can name: not empty, not
// ending in "/", with no "//", and with prefix+"/x" an image reference that
// names a registry host and reads back as itself (oci.ParseReference).
func answeredAsAsked(spec planck.RegistrySpec, reg *planck.Registry) bool {
	switch {
	case reg == nil:
		return false
	case reg.Ref.Name != spec.Name && reg.Ref.Name != registryNamePrefix+spec.Name:
		return false
	case spec.Location != "" && reg.Ref.Location != spec.Location:
		return false
	case spec.NodeServiceAccount != "" && reg.Puller != "serviceAccount:"+spec.NodeServiceAccount:
		return false
	case reg.Prefix == "" || strings.HasSuffix(reg.Prefix, "/") || strings.Contains(reg.Prefix, "//"):
		return false
	}
	path := reg.Prefix + "/x"
	ref, err := oci.ParseReference(path)
	return err == nil && ref.Registry+"/"+ref.Repository == path
}

// The texts of the registry a plan reads (A23-5, A23-24).
const (
	// msgRegistryToCreate is the plan's notice on a record that names no
	// image registry (ADR 0024 M3b.9): the instance, and the location and
	// name its images are planned under (registryTarget). Every run prints
	// it before its question, or with the summary an instance with no
	// reader route asks from, and a plan carries it.
	msgRegistryToCreate = "Instance %q's record names no image registry: it is created, with its pull grant for the instance's cluster, and any image this deploy pushes is pushed to it, " +
		"only after the yes, or under --confirm after the comparison; until then the plan names its images under %s, the registry's location and the instance's name."
	// msgRegistryUnread is the plan's notice on a registry the record names
	// that the plan may not read (ADR 0024 M3b.11, E4): the instance, the
	// registry's prefix and the reader's state, then msgRegistryUnreadRemedy
	// with the remedy for that state, where there is one (unreadRemedy).
	// Every run prints it before its question, and a plan carries it.
	msgRegistryUnread = "Instance %q's reader may not read its image registry %s yet (%s), so this plan looked nothing up there: " +
		"a recorded build is kept as recorded and the image this farcast carries is pushed. The writer looks them up only after the yes, " +
		"or under --confirm after the comparison, and stops, pushing and deploying nothing, if a kept build is gone."
	msgRegistryUnreadRemedy = " For later plans to read it as the reader: %s."
	// msgRegistryRebase is the refusal of a planned decision that is not
	// under the registry its plan said it would create, found once the
	// registry was (realizeRegistry): the component, and what of it.
	msgRegistryRebase = "cli: %s's planned image %s is not under the registry this command planned to create; " +
		"the registry was ensured, and nothing was pushed or deployed"
	// msgPlanNeedsShrike is connect's and redeploy's refusal, under --plan
	// and --confirm, of a plan that would deploy FatLine without its Shrike
	// monitor (A23-5): with the instance, and the registry's failure.
	msgPlanNeedsShrike = "--plan and --confirm never deploy FatLine without its Shrike monitor, and instance %q's image registry could not be read (%w); " +
		"deploying FatLine alone is a break-glass step: run the command without --plan or --confirm, interactively or with --yes"
	// msgRegistryMoved is the ensure after consent answering with another
	// registry than the plan's: the instance, the registry now, and the
	// planned one.
	msgRegistryMoved = "instance %q's image registry is now %s, not the %s this command planned with; the registry was ensured, and nothing was pushed or deployed"
)

// planRegistry is the instance's registry as a plan reads it (ADR 0023 M2.6,
// A23-24), as g says who reads it (ADR 0024 M3b.11, planGoogleFor). It
// reads, and writes nothing: it never ensures the registry, records it or
// saves the record. In order:
//   - a record that names no registry: a registry to be created (ADR 0024
//     M3b.9), with no provider opened, its images decided under
//     registryTarget's location and name; the ensure that creates it comes
//     after consent (realizeRegistry);
//   - unread (g's reader may not read it): the registry the record names,
//     with no provider opened and nothing read (msgRegistryUnread);
//   - otherwise a provider opened as g's source, the reader's before
//     consent (planSource) or the writer's after it, with g's consent
//     (writerSource), which must have a registry, whose registry token the
//     lookups use.
func (d *fatlineDeployer) planRegistry(_ context.Context, env *Env, _ string, meta *config.InstanceMetadata, g planGoogle) (*registryAccess, error) {
	prefix := registryPrefix(meta)
	if prefix == "" {
		return &registryAccess{create: true, base: registryTarget(meta)}, nil
	}
	recorded := &planck.Registry{Ref: registryRefFor(meta), Prefix: prefix, Puller: meta.Registry.Puller}
	if g.unread() {
		return &registryAccess{registry: recorded, unread: true, unreadState: g.state}, nil
	}
	src, err := g.source(env.ConfigDir, meta)
	if err != nil {
		return nil, err
	}
	p, err := d.openProvider(meta, src)
	if err != nil {
		return nil, err
	}
	rp, ok := p.(planck.RegistryProvider)
	if !ok {
		return nil, fmt.Errorf("provider %q has no image registry: %w", meta.Provider, planck.ErrRegistryUnsupported)
	}
	return &registryAccess{provider: rp, registry: recorded}, nil
}

// registryForPlan is the registry connect's and redeploy's plans read
// (A23-24), or nil when FatLine deploys alone. command names the command in
// the break-glass line.
//
// It never ensures (ADR 0024 M3b.9): a record that names no registry is
// planned with a registry to be created (planRegistry), which the ensure
// after consent creates, in every mode. A run with no terminal and no --yes
// on connect's first deploy or resume is refused before this is called
// (unansweredConnect), from the record alone. Before this is called,
// connect's first deploy and resume in a terminal, and redeploy in a
// terminal or not, refuse a writer this machine could not open
// (writerReadyHere: the endpoint, the record and cluster-ca.crt as the
// writer's open checks them, the writer's route, and the writer's key by a
// stat), so no break-glass line comes before that refusal. A redeploy with
// no terminal on a record that names a registry then reads it as the
// reader, or reads nothing there (unread), for the change its refusal
// names, and writes nothing.
//
// A registry that cannot be read refuses the command when it needs the
// registry (registryRequired), and on a record that names none whatever
// its flags: the break-glass path, which deploys FatLine alone, covers only
// a registry the record names (ADR 0024 M3b.9), since the ensure of one to
// be created runs after consent and its failure stops the command before
// anything is pushed or deployed. Under --plan and --confirm it refuses too
// when FatLine would deploy alone (A23-5), so no plan deploys the boundary
// without its monitor. Otherwise, in an interactive or --yes run, it says
// why and returns nil: the break-glass path. So does a redeploy
// --fatline-image, without --embedded, with no terminal, on a record that
// names a registry that cannot be had for another reason than a missing
// key (a key present and unusable, or the provider's refusal): it prints
// withoutRegistry's lines, then gives its usage refusal (msgRedeployYes),
// which deploys nothing. That case is recorded, and not changed.
func (d *fatlineDeployer) registryForPlan(ctx context.Context, env *Env, name string, meta *config.InstanceMetadata, m consentMode, command string,
	g planGoogle) (*registryAccess, error) {
	reg, err := d.planRegistry(ctx, env, name, meta, g)
	switch {
	case err == nil:
		return reg, nil
	case registryPrefix(meta) == "":
		return nil, err
	case planAnswer(m) && !d.registryRequired():
		return nil, fmt.Errorf(msgPlanNeedsShrike, name, err)
	}
	return nil, d.withoutRegistry(env, err, command)
}

// withoutRegistry is a registry that could not be had, outside --plan and
// --confirm: the command's refusal when it needs the registry, and
// otherwise nil, once it has said so in the words connect and redeploy
// always used.
func (d *fatlineDeployer) withoutRegistry(env *Env, err error, command string) error {
	if d.registryRequired() {
		return d.registryFailed(err)
	}
	fprintf(env.Err, "Warning: %v\n", err)
	fprintf(env.Err, "Continuing: --fatline-image names an image this %s neither looks up nor pushes.\n", command)
	return nil
}

// realizeRegistry is the registry ensure as a realize step (ADR 0023 M2.6,
// A23-24): after consent, in every mode, given the registry the plan was
// made with and the decisions it made, decs. It ensures and records the
// registry, as ensureRegistry always has, as the writer with the consent c
// the command's writer was opened with (ADR 0024 M3b.9), and refuses before
// anything is pushed: an ensure that failed, with its own error and kind;
// one whose answer is not the registry it asked for (ensureRegistryAs's
// check), internal, nothing recorded; and one that answered with another
// registry than the planned one (plan_changed under --confirm), in the
// words of m. It never drops an image the plan listed. With no planned
// registry, a break-glass plan that deploys FatLine alone, it ensures
// nothing, and returns decs as they are. The
// registry it returns is the writer's, and every push mints from it; the
// planned access is never used after consent.
//
// It returns the decisions the caller realizes: decs as planned, or, on a
// plan made with a registry to be created (ADR 0024 M3b.9), each rebased
// onto the prefix the ensure answered (imageDecision.rebased), so every
// push and every image deployed names the registry that now exists. A
// decision whose image is not under the registry the plan said it would
// create is refused, the registry ensured and nothing pushed or deployed.
// On a plan whose registry was unread (ADR 0024 M3b.11, E4), the writer
// then looks up what the plan could not (verifyUnread), before anything is
// pushed or deployed.
func (d *fatlineDeployer) realizeRegistry(ctx context.Context, env *Env, name string, meta *config.InstanceMetadata, planned *registryAccess, m consentMode, c roleConsent,
	decs ...imageDecision) (*registryAccess, []imageDecision, error) {
	if planned == nil {
		return nil, decs, nil
	}
	ended := d.events.step(phaseRegistry, "")
	reg, decs, err := d.ensurePlanned(ctx, env, name, meta, planned, m, c, decs)
	return reg, decs, ended(err)
}

// ensurePlanned is realizeRegistry's work, for a plan that has a registry.
func (d *fatlineDeployer) ensurePlanned(ctx context.Context, env *Env, name string, meta *config.InstanceMetadata, planned *registryAccess, m consentMode, c roleConsent,
	decs []imageDecision) (*registryAccess, []imageDecision, error) {
	reg, err := d.ensureRegistry(ctx, env, name, meta, c)
	if err != nil {
		return nil, nil, fmt.Errorf("%w; nothing was pushed or deployed", err)
	}
	if !planned.create {
		if now, want := reg.registry.Prefix, planned.registry.Prefix; now != want {
			return nil, nil, changedAfterPlan(m, fmt.Sprintf(msgRegistryMoved, name, now, want))
		}
		if err := d.verifyUnread(ctx, env, name, reg, m, decs); err != nil {
			return nil, nil, err
		}
		return reg, decs, nil
	}
	rebased := make([]imageDecision, len(decs))
	for i, dec := range decs {
		if rebased[i], err = dec.rebased(planned.base, reg.registry.Prefix); err != nil {
			return nil, nil, err
		}
	}
	return reg, rebased, nil
}

// msgKeptBuildGone is verifyUnread's refusal of a build a plan made under
// an unread registry kept as recorded, and the writer, after consent, found
// gone (ADR 0024 M3b.11, E4): its kind (operator-built or development), the
// image, the instance, rule 4's own remedy for its origin, and then the
// instance again, in msgKeptBuildGoneElse's words. msgKeptBuildGoneHead is
// it without the remedy.
const (
	msgKeptBuildGoneHead = "the %s build %s this plan kept is no longer in instance %q's registry; the registry was ensured, and nothing was pushed or deployed"
	msgKeptBuildGone     = msgKeptBuildGoneHead + "; %s"
	msgKeptBuildGoneElse = ", or run 'farcast reader grant %s' so plans read the registry, or plan with --yes, which reads it as the writer"
)

// verifyUnread is what the writer looks up after consent, as the registry
// reg the ensure answered (ADR 0024 M3b.11, E4), of decisions a plan made
// under a registry it may not read, each before anything is pushed or
// deployed, in decs' order:
//   - a build rule 4 kept as recorded (verifyKept): looked up, and one that
//     is gone refused in m's words (changedAfterPlan, msgKeptBuildGone),
//     naming rule 4's remedy for its origin; a development build is not
//     built again, which is not what the plan said;
//   - the version tag rule 5c pushes the carried image under (verifyTag):
//     looked up, and a tag that holds another image said in rule 5c's
//     warning (foreignTagWarning) before the push, which stays a push.
//
// Any other failure of a lookup refuses, the registry ensured and nothing
// pushed or deployed. Decisions with neither mark look up nothing, and so
// does a plan with none: no registry credential is minted then.
func (d *fatlineDeployer) verifyUnread(ctx context.Context, env *Env, name string, reg *registryAccess, m consentMode, decs []imageDecision) error {
	if !slices.ContainsFunc(decs, func(dec imageDecision) bool { return dec.verifyKept || dec.verifyTag }) {
		return nil
	}
	user, pass, err := reg.credentials(ctx)
	if err != nil {
		return fmt.Errorf("%w; the registry was ensured, and nothing was pushed or deployed", err)
	}
	b := d.newBuilder(nil)
	for _, dec := range decs {
		switch {
		case dec.verifyKept:
			_, err := b.Resolve(ctx, dec.target, user, pass)
			switch {
			case errors.Is(err, image.ErrNotFound):
				return &remedied{
					cause: changedAfterPlan(m, fmt.Sprintf(msgKeptBuildGoneHead, keptKind(dec.prov), dec.target, name)),
					whole: changedAfterPlan(m, fmt.Sprintf(msgKeptBuildGone, keptKind(dec.prov), dec.target, name, d.keptRemedy(name, dec))),
				}
			case err != nil:
				return fmt.Errorf("look up %s: %w; the registry was ensured, and nothing was pushed or deployed", dec.target, err)
			}
		case dec.verifyTag:
			t, err := b.Resolve(ctx, dec.tagRef, user, pass)
			switch {
			case errors.Is(err, image.ErrNotFound):
			case err != nil:
				return fmt.Errorf("look up %s: %w; the registry was ensured, and nothing was pushed or deployed", dec.tagRef, err)
			case t != dec.target:
				fprintln(env.Err, terminalText(dec.foreignTagWarning(t)))
			}
		}
	}
	return nil
}

// keptKind is a kept build's kind as msgKeptBuildGone names it.
func keptKind(prov config.SystemImage) string {
	if prov.Origin == config.OriginDevelopment {
		return "development"
	}
	return "operator-built"
}

// keptRemedy is msgKeptBuildGone's remedy for dec's kept build: rule 4's own
// for its origin (operatorBuildGone; --source <dir> for a development
// build), then msgKeptBuildGoneElse.
func (d *fatlineDeployer) keptRemedy(name string, dec imageDecision) string {
	own := "pass --source <dir> to rebuild it"
	if dec.prov.Origin == config.OriginOperator {
		own = d.operatorBuildGone()
	}
	return own + fmt.Sprintf(msgKeptBuildGoneElse, name)
}

// rebased is a decision planned under a registry to be created, base (the
// location and name registryTarget gave it), with its registry part
// replaced by prefix, the registry the ensure answered (ADR 0024 M3b.9): its
// repository, the version tag it pushes and the image it deploys, and the
// image its record names. Only the registry part may change: each of them
// must be the planned repository, base and the component's image path, or
// that repository followed by its tag or its digest, or the decision is
// refused, kind internal (msgRegistryRebase). A decision that names no
// image in the registry (a named image, or Shrike's when FatLine deploys
// alone) is returned as it is.
func (dec imageDecision) rebased(base, prefix string) (imageDecision, error) {
	if dec.repo == "" {
		return dec, nil
	}
	refuse := func(what string) (imageDecision, error) {
		return imageDecision{}, withKind(kindInternal, fmt.Errorf(msgRegistryRebase, dec.component.Name, terminalText(what)))
	}
	planned := base + "/" + dec.component.ImagePath
	if base == "" || prefix == "" || dec.repo != planned {
		return refuse(dec.repo)
	}
	repo := prefix + "/" + dec.component.ImagePath
	move := func(ref string) (string, bool) {
		if ref == "" {
			return "", true
		}
		rest, ok := strings.CutPrefix(ref, planned)
		if !ok || len(rest) < 2 || (rest[0] != ':' && rest[0] != '@') {
			return "", false
		}
		return repo + rest, true
	}
	out := dec
	out.repo = repo
	var ok bool
	if out.tagRef, ok = move(dec.tagRef); !ok {
		return refuse(dec.tagRef)
	}
	if out.target, ok = move(dec.target); !ok {
		return refuse(dec.target)
	}
	if out.record.Image, ok = move(dec.record.Image); !ok {
		return refuse(dec.record.Image)
	}
	out.unregistered = false
	return out, nil
}

// readyWriter is openReady through the deployer's writing seam.
func (d *fatlineDeployer) readyWriter(ctx context.Context, env *Env, meta *config.InstanceMetadata, c roleConsent) (clusterApplier, error) {
	return openReady(ctx, env, meta, c, d.newCluster)
}

// openReady opens the instance's writer through open, the command's writing
// seam, with the consent c (ADR 0024 M3b.8), and reads once as it, before
// anything is minted, ensured, pushed or applied (ADR 0023 M2.5, A20-10,
// A20-11): opening sends nothing, so an instance this machine cannot write
// as is refused first, and the read makes the writer's first in-process
// call before anything is applied. The uid it reads is discarded: the plans
// of the commands that open it here bind none (cluster_identity none). The
// writer opens only with a consent given: openRole refuses a zero c before
// anything of it is opened.
func openReady[W preflighter](ctx context.Context, env *Env, meta *config.InstanceMetadata, c roleConsent, open func(clusterRef) (W, error)) (W, error) {
	cl, _, err := openReadyAt(ctx, env, meta, c, open)
	return cl, err
}

// openReadyAt is openReady with the uid its preflight read.
func openReadyAt[W preflighter](ctx context.Context, env *Env, meta *config.InstanceMetadata, c roleConsent, open func(clusterRef) (W, error)) (W, string, error) {
	var none W
	cl, err := open(clusterRef{Dir: env.ConfigDir, Meta: meta, Identity: kube.Writer, Warn: env.Err, Consent: c})
	if err != nil {
		return none, "", err
	}
	uid, err := preflightUID(ctx, cl)
	if err != nil {
		return none, "", err
	}
	return cl, uid, nil
}

// msgOtherClusterHead is the refusal when the cluster the writer reaches is
// not the one its plan read as the reader (A23-23): the instance, the uid of
// farcast-system the writer read, and the one the plan bound, each "absent"
// for none. msgOtherCluster is --confirm's, ending with msgPlanAgain; an
// interactive run's ends with msgAskAgain (ADR 0024 M3b.8).
const (
	msgOtherClusterHead = "instance %q's cluster is not the one its plan read: farcast-system's uid is %s, not %s; nothing was written"
	msgOtherCluster     = msgOtherClusterHead + "; " + msgPlanAgain
)

// openConfirmed is openReady once the plan b was answered, right after the
// comparison and the block check under --confirm, or after the question in
// a terminal, before anything is minted, ensured, pushed or saved (ADR 0023
// M2.6, A23-23; ADR 0024 M3b.8): the writer opens through open with the
// consent c, and its preflight reads farcast-system's uid. A plan that read
// the cluster as the reader bound that uid, and the writer must read the
// same one: the reader and the writer are two credentials, and the cluster
// the writer reaches must be the cluster the plan was made from. Otherwise
// it refuses, plan_changed, with nothing written, in m's words
// (confirmedCluster). A plan that read no cluster (cluster_identity none)
// bound no uid, and the one read is discarded, as openReady discards it.
func openConfirmed[W preflighter](ctx context.Context, env *Env, meta *config.InstanceMetadata, b plan.Bound, m consentMode, c roleConsent,
	open func(clusterRef) (W, error)) (W, error) {
	var none W
	cl, uid, err := openReadyAt(ctx, env, meta, c, open)
	if err != nil {
		return none, err
	}
	if err := confirmedCluster(m, meta, b, uid); err != nil {
		return none, err
	}
	return cl, nil
}

// confirmedCluster is openConfirmed's check of the uid of farcast-system
// the writer read, uid, against the plan b that was answered in mode m, as
// answeredIn gives it: a plan that read the cluster as the reader bound one,
// and the writer must read the same, or the command refuses, with nothing
// written. Under --confirm it is plan_changed, ending with msgPlanAgain;
// under consentAsk, a plan the reader read before the question and shown
// with it (ADR 0024 M3b.8, N1), plan_changed ending with msgAskAgain. A plan
// no one was shown, --yes's or the summary path's (askSummary), whose
// writer made its reads, is internal with the refusal alone, as
// changedAfterPlan says it; neither reaches this today, for the writer that
// made its reads is the one that writes. A plan that read no cluster bound none, and nothing is
// compared. storage key pin and storage key rotate, which apply nothing and
// so open their writer without openConfirmed, check it here too.
func confirmedCluster(m consentMode, meta *config.InstanceMetadata, b plan.Bound, uid string) error {
	if b.ClusterIdentity != "reader" || uid == b.Target.SystemNamespaceUID {
		return nil
	}
	head := fmt.Sprintf(msgOtherClusterHead, meta.Name, uidText(uid), uidText(b.Target.SystemNamespaceUID))
	switch m {
	case consentConfirm:
		return withKind(kindPlanChanged, errors.New(head+"; "+msgPlanAgain))
	case consentAsk:
		return withKind(kindPlanChanged, errors.New(head+"; "+msgAskAgain))
	}
	return errors.New(head)
}

// uidText is a namespace uid as a refusal names it: "absent" for none.
func uidText(uid string) string {
	if uid == "" {
		return "absent"
	}
	return terminalText(uid)
}

// registryTarget is the instance's registry as a plan's cloud facts name it:
// the recorded image-path prefix, which names its location, project and
// repository; or, for a record that names none, the registry the ensure
// after consent creates, by location and name, which the plan's images are
// decided under too (ADR 0024 M3b.9: a registry to be created).
func registryTarget(meta *config.InstanceMetadata) string {
	if p := registryPrefix(meta); p != "" {
		return p
	}
	ref := registryRefFor(meta)
	return ref.Location + "/" + ref.Name
}

// registryFacts are a plan's cloud facts for the registry (A23-24): the
// ensure, unconditionally, as its two writes (the repository, then the
// cluster's pull grant on it, whose target is the repository: the pull
// principal is recorded as Registry.Puller, design §33 A33-23), then a push
// for each decision that puts an image in the registry, in the order given.
func registryFacts(meta *config.InstanceMetadata, decs ...imageDecision) []plan.Fact {
	target := registryTarget(meta)
	facts := []plan.Fact{
		plan.CloudFact{Type: plan.TypeCloud, Service: plan.CloudArtifactRegistry, Action: plan.CloudCreateRepository, Target: target},
		plan.CloudFact{Type: plan.TypeCloud, Service: plan.CloudArtifactRegistry, Action: plan.CloudSetPullGrant, Target: target},
	}
	for _, dec := range decs {
		if dec.pushes() {
			facts = append(facts, plan.CloudFact{Type: plan.TypeCloud, Service: plan.CloudArtifactRegistry, Action: plan.CloudPushImage, Target: dec.planTarget()})
		}
	}
	return facts
}

// imageOptions are the deployer's image flags as a plan binds them (A23-28):
// --embedded, the command's own image flag and --source, each its parsed
// value. The command adds its other flags and sorts them (sortedOptions).
func (d *fatlineDeployer) imageOptions() []plan.Option {
	return []plan.Option{
		{Flag: "embedded", Value: strconv.FormatBool(d.embedded)},
		{Flag: strings.TrimPrefix(d.imageFlag(), "--"), Value: d.fatlineImage},
		{Flag: "source", Value: d.sourceDir},
	}
}

// sortedOptions is opts in the order a plan binds them: ascending by flag.
func sortedOptions(opts []plan.Option) []plan.Option {
	slices.SortFunc(opts, func(a, b plan.Option) int { return strings.Compare(a.Flag, b.Flag) })
	return opts
}

// resolvedImage is what a resolution decided: the reference the cluster is
// told to run, and where it came from.
type resolvedImage struct {
	Ref    string             // what the cluster is told to run: always digest-pinned
	Record config.SystemImage // written by the caller exactly where it writes the deploy record
}

// imageDecision is what deciding a component's image found, before anything
// is pushed, built, asked or printed (ADR 0023 M2.6, A23-34): which of
// rules 1–6 applies, as a plan's image action, and everything realizing it
// needs. Deciding only reads — the registry token, Resolve, the carried
// components, the checkout and its Go — and realizing writes: a push or a
// build. Every command that deploys one of FarCast's own components decides
// in its plan, before anything is asked, and realizes after consent; a plan
// binds the decision.
type imageDecision struct {
	component components.Component
	// action is a plan.Image* constant. It is "" only in Shrike's decision
	// when FatLine deploys alone (decideSidecarImage's break-glass path),
	// which no plan holds.
	action string
	// repo is the component's repository in the instance's registry, "" for
	// a named image.
	repo string
	// unregistered is a decision made under a registry to be created (ADR
	// 0024 M3b.9): repo, target and tagRef name it by the location and name
	// the ensure after consent creates it with (registryTarget), none of
	// them an image reference, until realizeRegistry rebases them onto the
	// prefix it answers. Nothing was looked up for it.
	unregistered bool
	// verifyKept and verifyTag are what a decision made under an unread
	// registry (ADR 0024 M3b.11, E4) could not look up, and the writer looks
	// up after consent (verifyUnread): the kept build rule 4 kept as
	// recorded, and the version tag rule 5c pushes the carried image under.
	verifyKept bool
	verifyTag  bool
	// target is the image the cluster is told to run: the flag's (named),
	// the kept one (keep_*), or repo@<the carried manifest> (reuse, push,
	// push_over_foreign). A build's is known once it is pushed, so it is "".
	target string
	// tagRef is the version tag the carried image is pushed under (rule 5).
	tagRef string
	// art is the carried artifact (rule 5).
	art components.Artifact
	// prov is the component's recorded provenance, valid when hasProv.
	prov    config.SystemImage
	hasProv bool
	// previous is the image rule 5 replaces, which its replacement note
	// names: the deploy record, or for Shrike its valid provenance.
	previous string
	// replacesOther is rule 5b: the carried image replaces one another
	// farcast version deployed. skew is the version_skew refusal that stands
	// for it while --embedded is not given (skewRefusal).
	replacesOther bool
	skew          error
	// source is a build's checkout and Go (build_source, build_development).
	source imageSource
	// record is the provenance recorded once the image is deployed. A
	// build's Image, Go and BuiltAt are filled in when it is pushed.
	record config.SystemImage
	// notices are the lines the resolution prints before it pushes or
	// builds, in their order (say); replacing is rule 5's replacement note,
	// which kernel deploy and storage deploy print once the image is in the
	// registry (realizeAndNote), and connect and redeploy before they ask.
	notices   []string
	replacing string
}

// imageSource is a source build's checkout and the Go it compiles with.
type imageSource struct {
	dir       string
	goPath    string
	goVersion string
	// goErr is findToolchain's failure. It is no refusal: the build prompt
	// names it in place of the Go, as it did before the split.
	goErr error
}

// builds reports whether realizing the decision compiles the image (rules 3
// and 6), which confirmBuild asks about first.
func (dec imageDecision) builds() bool {
	return dec.action == plan.ImageBuildSource || dec.action == plan.ImageBuildDevelopment
}

// skewRefusal is the version-skew refusal when it stands: the decision
// replaces a component another farcast version deployed, and --embedded was
// not given (ADR 0021 decision 6, kept by ADR 0023 decision 4). Interactive
// and --yes runs return it before anything is asked or pushed; nil otherwise.
func (dec imageDecision) skewRefusal(embedded bool) error {
	if dec.replacesOther && !embedded {
		return dec.skew
	}
	return nil
}

// say prints, outside a plan, what deciding the image said (A23-26): a
// version-skew refusal that stands (skewRefusal; embedded is --embedded, or
// true under --confirm, whose plan is the consent) is returned before any of
// its lines, as the resolution refused it before it said anything (A25-23);
// otherwise each notice, once, through terminalText. kernel deploy and
// storage deploy say it before they ask anything.
func (dec imageDecision) say(env *Env, embedded bool) error {
	if skew := dec.skewRefusal(embedded); skew != nil {
		return skew
	}
	for _, line := range dec.notices {
		planNotice(env.Err, terminalText(line))
	}
	return nil
}

// pushes reports whether realizing the decision puts an image in the
// registry: the carried image pushed (rule 5c), or a build (rules 3 and 6).
func (dec imageDecision) pushes() bool {
	return dec.action == plan.ImagePush || dec.action == plan.ImagePushOverForeign || dec.builds()
}

// planTarget is the image a plan names for the decision: its target, or for
// a build, whose digest exists only once it is built, the build placeholder
// (A23-30).
func (dec imageDecision) planTarget() string {
	if dec.builds() {
		return buildPlaceholder(dec.repo, dec.component.Name)
	}
	return dec.target
}

// buildPlaceholder is the image reference a plan renders for a component
// built from source (A23-30): the repository, @sha256:, and the hex SHA-256
// of farcast-placeholder:build:<component>. It is digest-shaped, so every
// renderer takes it, and it is the one part of a rendering that may differ
// from the real one by its digest alone (A23-31, item 4).
func buildPlaceholder(repo, component string) string {
	sum := sha256.Sum256([]byte("farcast-placeholder:build:" + component))
	return repo + "@sha256:" + hex.EncodeToString(sum[:])
}

// said is what resolving the decision says, in its order: its notices, then
// the replacement note. Outside a plan they print once each, before the
// command asks anything; in a plan they are notice facts (A23-26).
func (dec imageDecision) said() []string {
	lines := slices.Clone(dec.notices)
	if dec.replacing != "" {
		lines = append(lines, dec.replacing)
	}
	return lines
}

// msgSourceBuildNotice is a source build's plan notice (A23-13): the plan
// binds the checkout's directory and Go, not what the checkout holds.
const msgSourceBuildNotice = "the build compiles whatever %s holds when it runs; this plan binds the directory, not its content"

// sourceNotices are a plan's notices for its source builds (A23-13): one
// per checkout the decisions build from, in their order.
func sourceNotices(decs ...imageDecision) []plan.Fact {
	var facts []plan.Fact
	var dirs []string
	for _, dec := range decs {
		if dec.builds() && !slices.Contains(dirs, dec.source.dir) {
			dirs = append(dirs, dec.source.dir)
			facts = append(facts, noticeFact(fmt.Sprintf(msgSourceBuildNotice, dec.source.dir)))
		}
	}
	return facts
}

// imageFact is the decision as a plan binds it (A23-33): the component, the
// action and the image it deploys (planTarget), that image's Go as recorded
// once deployed ("" for a named image and a build), the image the record
// says is deployed today, whether it replaces a component another farcast
// version deployed, and for a build the checkout and the Go it compiles
// with.
func (dec imageDecision) imageFact(meta *config.InstanceMetadata) plan.ImageFact {
	f := plan.ImageFact{
		Type: plan.TypeImage, Component: dec.component.Name, Action: dec.action, Target: dec.planTarget(),
		Go: dec.record.Go, Current: currentImage(meta, dec.component.Name), ReplacesOtherVersion: dec.replacesOther,
	}
	if dec.builds() {
		f.Source = &plan.ImageSource{Dir: dec.source.dir, GoPath: dec.source.goPath, GoVersion: dec.source.goVersion}
	}
	return f
}

// currentImage is the image the record says a component runs, with its
// recorded provenance when that names the same image, or nil when the
// record names none.
func currentImage(meta *config.InstanceMetadata, name string) *plan.ImageCurrent {
	img := deployRecordOf(meta, name)
	if img == "" {
		return nil
	}
	cur := &plan.ImageCurrent{Image: img}
	if rec, ok := meta.SystemImages[name]; ok && rec.Image == img {
		cur.Origin, cur.FarCast, cur.Go = rec.Origin, rec.Farcast, rec.Go
	}
	return cur
}

// decideImage decides what the cluster will be told to run for d.component,
// and where that image came from (ADR 0023 decision 4), without pushing,
// building, asking or printing anything (M2.6, A23-34). The rules, in order:
//
//  1. An explicit image flag is deployed exactly as given. It is digest-pinned
//     (checkImageFlags), and nothing is looked up or pushed. --embedded beside
//     --fatline-image does not change that: it governs Shrike's image alone.
//  2. Every other rule needs the instance's registry.
//  3. --source is an operator build: compiled with this machine's Go, pushed
//     under source-<digest>, and recorded with its source directory.
//  4. An operator build recorded for this instance is kept until --embedded
//     or --source; a development build is kept only by a farcast that carries
//     no components. Either is first checked to still be in the registry.
//  5. A farcast that carries components deploys the image it carries: reused
//     when the version tag already holds exactly it, pushed otherwise. One
//     another farcast version deployed is replaced only with --embedded.
//  6. A farcast that carries nothing (a source build) compiles the image from
//     the checkout it finds, and records it as a development build.
//
// It mints the registry token and makes the Resolve calls, finds a build's
// checkout and Go, and checks the carried components; realizeImage makes the
// push or the build. What the resolution says on the way is in the
// decision's notices, never printed here. On an error the decision holds
// what was decided before it, its notices and a skew refusal among them, so
// a caller that prints them first says what it always said.
//
// Under a registry to be created (reg.create, ADR 0024 M3b.9) there is
// nothing to look up: no token is minted and nothing is resolved. A named
// image (rule 1) stays named; --source and a farcast that carries nothing
// build (rules 3 and 6); a farcast that carries the image pushes it (rule
// 5, never reused or pushed over a tag it read); and rule 4 keeps nothing,
// since no image recorded as pushed or built can be in a registry the
// record does not name (provenance). The decision names the registry by the
// location and name it is created with (unregistered), and is rebased onto
// its prefix after the ensure (realizeRegistry).
//
// Under a registry the plan may not read (reg.unread, ADR 0024 M3b.11, E4)
// nothing is looked up either, and the decision names the recorded
// registry: rule 4 keeps a recorded build as recorded (verifyKept), rule 5c
// pushes the carried image (verifyTag), and the skew guard is unchanged;
// the writer looks both up after consent (verifyUnread).
//
// Every deploy is pinned by digest: a Deployment that names a tag can be
// redirected by whoever can write that tag (ADR 0007 decision 4).
func (d *fatlineDeployer) decideImage(ctx context.Context, env *Env, reg *registryAccess, meta *config.InstanceMetadata) (imageDecision, error) {
	c := d.component
	info := d.build()
	dec := imageDecision{component: c}

	// Rule 1: the operator named it; deploy exactly that.
	if d.fatlineImage != "" {
		if !isPinnedImageRef(d.fatlineImage) { // checked as usage already; belt and braces
			return dec, d.checkImageFlags()
		}
		dec.action, dec.target = plan.ImageNamed, d.fatlineImage
		dec.record = config.SystemImage{Image: d.fatlineImage, Origin: config.OriginNamed, Farcast: info.Version}
		return dec, nil
	}
	// Rule 2.
	if reg == nil { // guarded by each command's needs-the-registry rule; belt and braces
		return dec, fmt.Errorf("no image registry for this instance and no %s given", d.imageFlag())
	}
	var user, pass string
	switch {
	case reg.create:
		dec.repo, dec.unregistered = reg.base+"/"+c.ImagePath, true
	case reg.unread:
		dec.repo = reg.registry.Prefix + "/" + c.ImagePath
	default:
		dec.repo = reg.registry.Prefix + "/" + c.ImagePath
		var err error
		if user, pass, err = reg.credentials(ctx); err != nil {
			return dec, err
		}
	}
	// Lookups only: progress belongs to the push or the build.
	b := d.newBuilder(nil)

	// Rule 3: an explicit --source always builds. An operator build is its own
	// image, under its own tag and record, so there is nothing to look up first.
	if d.sourceDir != "" {
		return d.decideBuild(ctx, dec, config.OriginOperator)
	}

	prov, hasProv, ignored := d.provenance(meta, dec.repo, dec.unregistered)
	if ignored != "" {
		dec.notices = append(dec.notices, ignored)
	}

	// Rule 4: a kept build. Under an unread registry it is kept as
	// recorded, and the writer looks it up after consent (verifyUnread).
	if hasProv && ((prov.Origin == config.OriginOperator && !d.embedded) ||
		(prov.Origin == config.OriginDevelopment && !d.carried.Embedded())) {
		var err error
		if reg.unread {
			dec.verifyKept = true
		} else {
			_, err = b.Resolve(ctx, prov.Image, user, pass)
		}
		switch {
		case err == nil:
			dec.action = plan.ImageKeepOperator
			if prov.Origin == config.OriginDevelopment {
				dec.action = plan.ImageKeepDevelopment
			}
			dec.target, dec.record, dec.prov, dec.hasProv = prov.Image, prov, prov, true
			dec.notices = append(dec.notices, d.keepingNote(prov))
			return dec, nil
		case !errors.Is(err, image.ErrNotFound):
			return dec, fmt.Errorf("look up %s: %w", prov.Image, err)
		case prov.Origin == config.OriginOperator:
			return dec, fmt.Errorf("the operator-built %s image %s recorded for this instance is no longer in its registry; %s",
				c.Name, prov.Image, d.operatorBuildGone())
		default:
			dec.notices = append(dec.notices, fmt.Sprintf("%s: the development image %s is no longer in the registry; building it again.", c.Name, prov.Image))
			hasProv = false
		}
	}
	dec.prov, dec.hasProv = prov, hasProv

	// Rule 5: the image this farcast carries. Under an unread registry its
	// version tag is looked up by the writer after consent (verifyUnread).
	if d.carried.Embedded() {
		dec.verifyTag = reg.unread
		old := deployRecordOf(meta, c.Name)
		if onlySystemImage(c.Name) {
			old = "" // its record is its provenance, which may have been ignored
			if hasProv {
				old = prov.Image
			}
		}
		return d.decideCarried(ctx, dec, b, user, pass, info, old)
	}

	// Rule 6: a source build of farcast, with nothing kept.
	return d.decideBuild(ctx, dec, config.OriginDevelopment)
}

// operatorBuildGone is rule 4's remedy for an operator build that is no
// longer in the instance's registry. --embedded is named only where
// checkImageFlags accepts it, as in keepingNote: a refusal must not offer a
// remedy that is itself refused (review finding RCK2-2-2, the pattern SEC-2
// removed).
func (d *fatlineDeployer) operatorBuildGone() string {
	if d.carried.Embedded() {
		return "pass --source <dir> to rebuild it, or --embedded to deploy the image this farcast carries"
	}
	return "pass --source <dir> to rebuild it; this farcast is a source build and carries no image to deploy instead"
}

// decideCarried is rule 5: deploy the image this farcast carries.
//
// old is the image the component is recorded as running, which a replacement
// note names: the deploy record, or for Shrike its valid provenance.
func (d *fatlineDeployer) decideCarried(ctx context.Context, dec imageDecision, b imageBuilder, user, pass string,
	info buildinfo.Info, old string) (imageDecision, error) {
	c := d.component

	// a. The precheck again. The commands run it before anything is asked or
	// called; this is the same check where the image is decided.
	if err := checkCarried(d.carried, d.build); err != nil {
		return dec, err
	}
	art, ok := d.carried.Lookup(c.Name)
	if !ok {
		return dec, fmt.Errorf("this farcast carries no %s component", c.Name)
	}
	want := dec.repo + "@" + art.Manifest
	dec.art, dec.target, dec.previous = art, want, old
	dec.record = config.SystemImage{Image: want, Origin: config.OriginEmbedded, Go: art.GoVersion, Farcast: info.Version}

	// b. The version-skew guard (ADR 0021 decision 6, kept by ADR 0023
	// decision 4): an image another farcast version deployed is replaced only
	// when the operator says so, because two farcasts of different versions
	// would otherwise keep redeploying each other's components, and an older
	// one would silently put back an older Go. The refusal is kept in the
	// decision: interactive and --yes runs return it (skewRefusal), and a
	// plan binds the replacement, which --confirm then executes.
	prov := dec.prov
	if dec.hasProv && (prov.Origin == config.OriginEmbedded || prov.Origin == config.OriginNamed) &&
		prov.Image != want && prov.Farcast != "" && prov.Farcast != info.Version {
		goOld := prov.Go
		if goOld == "" {
			goOld = "its Go is not recorded"
		}
		msg := fmt.Sprintf("%s runs %s, deployed by farcast %s (%s); this farcast is %s and carries %s (%s). Pass --embedded to replace it.",
			c.Name, prov.Image, prov.Farcast, goOld, info.Version, art.Manifest, art.GoVersion)
		if prov.Go != "" && goOlder(art.GoVersion, prov.Go) {
			msg += fmt.Sprintf(" That replaces %s with an older Go, %s.", prov.Go, art.GoVersion)
		}
		dec.replacesOther, dec.skew = true, withKind(kindVersionSkew, errors.New(msg))
	}

	// c. The version tag holds only the image this farcast carries. A
	// registry to be created holds nothing to look up (ADR 0024 M3b.9), and
	// one the plan may not read is looked up by the writer after consent
	// (verifyTag, ADR 0024 M3b.11): the carried image is pushed.
	dec.tagRef = dec.repo + ":" + imageTag(info.Version)
	var t string
	err := image.ErrNotFound
	if !dec.unregistered && !dec.verifyTag {
		t, err = b.Resolve(ctx, dec.tagRef, user, pass)
	}
	switch {
	case errors.Is(err, image.ErrNotFound):
		dec.action = plan.ImagePush
	case err != nil:
		return dec, fmt.Errorf("look up %s: %w", dec.tagRef, err)
	case t == want:
		dec.action = plan.ImageReuse
	default:
		// Never deployed, and said whatever the output mode: a tag that moved
		// under a release is something the operator has to hear about.
		dec.action = plan.ImagePushOverForeign
		dec.notices = append(dec.notices, dec.foreignTagWarning(t))
	}

	// e and f. A replacement is said, whatever replaced it.
	if old != "" && old != want {
		dec.replacing = d.replacingNote(old, prov, dec.hasProv, art)
	}
	return dec, nil
}

// foreignTagWarning is rule 5c's line for a version tag that holds t, an
// image that is not the one this farcast carries: it will not be deployed,
// and the carried image is pushed over the tag.
func (dec imageDecision) foreignTagWarning(t string) string {
	_, found, _ := strings.Cut(t, "@")
	return fmt.Sprintf("warning: %s points at %s, which is not the %s image this farcast carries (%s); it will not be deployed. Pushing the carried image over that tag.",
		dec.tagRef, found, dec.component.Name, dec.art.Manifest)
}

// noCheckoutError is decideBuild's refusal where no checkout was found and
// none was named. Its text names --source, so install, which does not take
// that flag, says it in words of its own.
type noCheckoutError struct{ error }

func (e noCheckoutError) Unwrap() error { return e.error }

// decideBuild is rules 3 and 6: the checkout to compile the component from,
// and the Go this machine compiles it with.
func (d *fatlineDeployer) decideBuild(ctx context.Context, dec imageDecision, origin string) (imageDecision, error) {
	c := d.component
	source, err := d.findSource(d.sourceDir)
	if err != nil {
		if origin == config.OriginOperator {
			return dec, fmt.Errorf("--source %s is not a farcast checkout to build %s's image from: %w", d.sourceDir, c.Name, err)
		}
		// On a record that names no registry the image is in none yet: the
		// registry it would be pushed to is created after the yes (ADR 0024
		// M3b.9), and dec.repo names it relative to that registry.
		where := "is not in the instance's registry " + dec.repo + " yet"
		if dec.unregistered {
			where = "is in no registry yet (the instance's registry is created after the yes),"
		}
		return dec, noCheckoutError{fmt.Errorf("%s's image %s and there is no farcast checkout to build it from "+
			"(run the command from a farcast checkout, or pass --source <dir>; a release farcast needs no checkout: it carries its components): %w", c.Name, where, err)}
	}
	dec.action = plan.ImageBuildDevelopment
	if origin == config.OriginOperator {
		dec.action = plan.ImageBuildSource
	}
	dec.source.dir = source
	if tc, err := d.findToolchain(ctx, os.Environ(), source); err == nil {
		dec.source.goPath, dec.source.goVersion = tc.Go, tc.Version
	} else {
		dec.source.goErr = err
	}
	abs, err := filepath.Abs(source)
	if err != nil {
		abs = source
	}
	dec.record = config.SystemImage{Origin: origin, Farcast: d.build().Version, Source: abs}
	return dec, nil
}

// realizeImage puts a decided image where the cluster can pull it (ADR 0023
// M2.6, A23-34): it pushes the image this farcast carries (push,
// push_over_foreign), or compiles and pushes a build (build_*), and returns
// what the caller deploys and records. A named, kept or reused image is
// already there, so for those it makes no registry call and looks nothing up
// again. It asks nothing: a build's consent (confirmBuild) is the caller's,
// given before this runs. Its progress lines, and their terminal check, are
// here and nowhere in decideImage.
func (d *fatlineDeployer) realizeImage(ctx context.Context, env *Env, reg *registryAccess, dec imageDecision) (resolvedImage, error) {
	c := dec.component
	say := d.progressTo(env)
	switch dec.action {
	case plan.ImageNamed, plan.ImageKeepOperator, plan.ImageKeepDevelopment:
		return resolvedImage{Ref: dec.target, Record: dec.record}, nil
	case plan.ImageReuse:
		if say != nil {
			say(fmt.Sprintf("%s: %s already holds the image this farcast carries", c.Name, dec.tagRef))
		}
		return resolvedImage{Ref: dec.target, Record: dec.record}, nil
	case plan.ImagePush, plan.ImagePushOverForeign, plan.ImageBuildSource, plan.ImageBuildDevelopment:
	default:
		return resolvedImage{}, fmt.Errorf("cli: no image was decided for %s", c.Name)
	}
	if reg == nil { // decided with a registry, so realized with one; belt and braces
		return resolvedImage{}, fmt.Errorf("no image registry for this instance to push %s's image to", c.Name)
	}
	// Only an image that goes into the registry is told of. The builder's own
	// lines name the registry, so a beat says it is still at work.
	ended := d.events.beating(phasePush, c.Name, 0)
	r, err := d.pushImage(ctx, reg, dec, say)
	return r, ended(err)
}

// pushImage is realizeImage's work for an image that goes into the registry:
// the image this farcast carries pushed, or a build compiled and pushed. say
// takes its progress lines, or is nil.
func (d *fatlineDeployer) pushImage(ctx context.Context, reg *registryAccess, dec imageDecision, say func(string)) (resolvedImage, error) {
	c := dec.component
	// A credential of its own, minted where the push uses it (registryAccess)
	// rather than kept in the decision: a decision holds no secret, and one
	// made before a prompt may be answered after the token it read with has
	// expired.
	user, pass, err := reg.credentials(ctx)
	if err != nil {
		return resolvedImage{}, err
	}
	b := d.newBuilder(say)

	if dec.builds() {
		pushed, err := b.BuildAndPush(ctx, image.Options{
			SourceDir:  dec.source.dir,
			Package:    c.Package,
			Repository: dec.repo,
			BinaryPath: c.BinaryPath,
		}, user, pass)
		if err != nil {
			return resolvedImage{}, err
		}
		rec := dec.record
		rec.Image, rec.Go, rec.BuiltAt = pushed.Ref, pushed.GoVersion, d.now().UTC()
		return resolvedImage{Ref: pushed.Ref, Record: rec}, nil
	}

	// d. The push. No build confirmation: the image is part of the executable
	// the operator chose to run, and pushing it changes nothing that runs. The
	// command's own gate still applies to the deploy.
	art := dec.art
	layer, err := d.carried.Layer(c.Name)
	if err != nil {
		return resolvedImage{}, err
	}
	if say != nil {
		say(fmt.Sprintf("%s: pushing the image this farcast carries (%s, %s)", c.Name, art.GoVersion, art.Manifest))
	}
	pushed, err := b.PushEmbedded(ctx, image.EmbeddedOptions{
		Ref: dec.tagRef, Package: c.Package, BinaryPath: c.BinaryPath,
		Layer: layer, LayerDigest: art.Layer, LayerSize: art.LayerSize,
		DiffID: art.DiffID, Manifest: art.Manifest, GoVersion: art.GoVersion,
	}, user, pass)
	if err != nil {
		return resolvedImage{}, err
	}
	if pushed.Ref != dec.target {
		return resolvedImage{}, fmt.Errorf("pushed %s as %s, not the %s this farcast carries", dec.tagRef, pushed.Ref, dec.target)
	}
	return resolvedImage{Ref: dec.target, Record: dec.record}, nil
}

// realizeAndNote is realizeImage, then the decision's replacement note once
// the image is in the registry, through terminalText: kernel deploy's and
// storage deploy's image after consent, which say the rest of what their
// decision says before anything is asked (imageDecision.say).
func (d *fatlineDeployer) realizeAndNote(ctx context.Context, env *Env, reg *registryAccess, dec imageDecision) (resolvedImage, error) {
	resolved, err := d.realizeImage(ctx, env, reg, dec)
	if err != nil {
		return resolvedImage{}, err
	}
	if dec.replacing != "" {
		planNotice(env.Err, terminalText(dec.replacing))
	}
	return resolved, nil
}

// provenance is this instance's recorded origin of the component's deployed
// image, when it still describes what is deployed.
//
// It is valid only while its Image equals the component's deploy record (for
// one that has none, it is used as is: onlySystemImage). An image FarCast pushed or built
// — embedded, operator or development — is valid only as repo@sha256:<64 hex>
// in this instance's registry: those are only ever pushed there, and rule 4
// hands the registry credential to whatever host a reference names, so a
// record naming another host must never reach it. A record that fails is
// ignored, and the command continues as if there were none; ignored is the
// line that says so, which the caller prints (a notice, never printed here).
//
// Under a registry to be created (unregistered, ADR 0024 M3b.9) no image
// FarCast pushed or built can be in this instance's registry, which the
// record does not name: such a record is ignored, and said to be, whatever
// the image it names. A named image's record is used as it is.
func (d *fatlineDeployer) provenance(meta *config.InstanceMetadata, repo string, unregistered bool) (rec config.SystemImage, ok bool, ignored string) {
	c := d.component
	rec, ok = meta.SystemImages[c.Name]
	if !ok || rec.Image == "" {
		return config.SystemImage{}, false, ""
	}
	if !onlySystemImage(c.Name) && rec.Image != deployRecordOf(meta, c.Name) {
		return config.SystemImage{}, false, ""
	}
	switch rec.Origin {
	case config.OriginEmbedded, config.OriginOperator, config.OriginDevelopment:
		if unregistered {
			return config.SystemImage{}, false, fmt.Sprintf("%s: ignoring the recorded origin of %s: this instance's record names no image registry", c.Name, rec.Image)
		}
		digest, found := strings.CutPrefix(rec.Image, repo+"@")
		if !found || !isSHA256(digest) {
			return config.SystemImage{}, false, fmt.Sprintf("%s: ignoring the recorded origin of %s: it is not in this instance's registry %s", c.Name, rec.Image, repo)
		}
	case config.OriginNamed:
	default:
		// An origin this build does not know is no origin it can act on.
		return config.SystemImage{}, false, ""
	}
	return rec, true, ""
}

// onlySystemImage reports a component that has no deploy record beside its
// SystemImages entry: Shrike, and the three parts of the public side, whose
// images stand in the cluster and in nothing else that this machine keeps.
func onlySystemImage(name string) bool {
	switch name {
	case components.Shrike.Name, components.ConcourseDoor.Name, components.ConcourseEntrance.Name, components.ConcourseRenewer.Name:
		return true
	}
	return false
}

// deployRecordOf is the component's deploy record: the image the cluster was
// last told to run, as each command already records it. One that has none of
// its own (onlySystemImage) has its SystemImages entry.
func deployRecordOf(meta *config.InstanceMetadata, name string) string {
	switch name {
	case components.FatLine.Name:
		return deployedImage(meta)
	case components.TechnoCore.Name:
		if meta.Kernel != nil {
			return meta.Kernel.Image
		}
	case components.Datasphered.Name:
		if meta.Keyholder != nil {
			return meta.Keyholder.Image
		}
	default:
		if onlySystemImage(name) {
			return meta.SystemImages[name].Image
		}
	}
	return ""
}

// keepingNote is rule 4's line when a kept build is reused.
func (d *fatlineDeployer) keepingNote(prov config.SystemImage) string {
	kind := "operator-built"
	if prov.Origin == config.OriginDevelopment {
		kind = "development"
	}
	goV := prov.Go
	if goV == "" {
		goV = "its Go is not recorded"
	}
	carries := "no components"
	if art, ok := d.carried.Lookup(d.component.Name); ok && d.carried.Embedded() {
		carries = art.GoVersion
	}
	next := "Pass --source to rebuild it."
	if prov.Origin == config.OriginOperator && d.carried.Embedded() {
		next = "Pass --embedded to replace it, or --source to rebuild it."
	}
	return fmt.Sprintf("%s: keeping the %s image %s (%s, built %s by farcast %s from %s). This farcast carries %s. %s",
		d.component.Name, kind, prov.Image, goV, prov.BuiltAt.UTC().Format(time.RFC3339), prov.Farcast, prov.Source, carries, next)
}

// replacingNote is rule 5's line when the image this farcast carries replaces
// another one.
func (d *fatlineDeployer) replacingNote(old string, prov config.SystemImage, hasProv bool, art components.Artifact) string {
	c := d.component.Name
	if !hasProv {
		return fmt.Sprintf("%s: replacing %s (its origin is not recorded on this machine).", c, old)
	}
	goOld := prov.Go
	if goOld == "" {
		goOld = "its Go is not recorded"
	}
	switch prov.Origin {
	case config.OriginOperator:
		return fmt.Sprintf("%s: replacing the operator-built image %s (%s) with the image this farcast carries (%s).", c, old, goOld, art.GoVersion)
	case config.OriginDevelopment:
		return fmt.Sprintf("%s: replacing the development image %s (built from %s) with the image this farcast carries (%s).", c, old, prov.Source, art.GoVersion)
	case config.OriginNamed:
		return fmt.Sprintf("%s: replacing the named image %s with the image this farcast carries.", c, old)
	default:
		return fmt.Sprintf("%s: replacing %s, deployed by farcast %s (%s), with the image this farcast carries (%s).", c, old, prov.Farcast, goOld, art.GoVersion)
	}
}

// goOlder reports whether Go release a is older than b ("go1.27.3" against
// "go1.27.4"). A name go/version does not accept is never called older.
func goOlder(a, b string) bool {
	if !version.IsValid(a) || !version.IsValid(b) {
		return false
	}
	return version.Compare(a, b) < 0
}

// recordSystemImage writes a component's provenance beside its deploy record,
// in the same save. An empty record removes it: Shrike's, when FatLine is
// deployed alone.
func recordSystemImage(meta *config.InstanceMetadata, name string, rec config.SystemImage) {
	if rec.Image == "" {
		delete(meta.SystemImages, name)
		return
	}
	if meta.SystemImages == nil {
		meta.SystemImages = map[string]config.SystemImage{}
	}
	meta.SystemImages[name] = rec
}

// sidecar is this deployer with Shrike's image in FatLine's place.
//
// It is this deployer with the component swapped, deliberately: the push, the
// consent gate, the provenance and the version-skew guard must behave
// identically for both images, and a second implementation is exactly how the
// two would drift. --fatline-image is cleared because it names FatLine's image
// and nothing else — an operator pinning the boundary's image is not pinning
// the monitor's. --embedded is kept, deliberately: beside --fatline-image it
// is the flag that governs Shrike (ADR 0023 M1, review finding SEC-2), so the
// monitor follows rules 4 and 5 with it given, past the version-skew guard and
// over an operator build.
func (d *fatlineDeployer) sidecar() *fatlineDeployer { return d.of(components.Shrike) }

// of is d for another component, with no image named for it.
func (d *fatlineDeployer) of(c components.Component) *fatlineDeployer {
	s := *d
	s.component = c
	s.fatlineImage = ""
	return &s
}

// decideSidecarImage decides Shrike's image in the same instance registry
// the FatLine image comes from, as decideImage does (sidecar), with one path
// of its own: the break-glass one, where there is no image to decide.
func (d *fatlineDeployer) decideSidecarImage(ctx context.Context, env *Env, reg *registryAccess, meta *config.InstanceMetadata) (imageDecision, error) {
	// --embedded asked for Shrike's carried image, which only the registry can
	// supply: refused rather than dropped. Each command refuses it at the
	// plan's read of the registry (registryForPlan), before anything is
	// resolved; this is belt and braces.
	if d.fatlineImage != "" && reg == nil && d.embedded {
		return imageDecision{component: components.Shrike}, embeddedNeedsRegistry(errors.New("no image registry for this instance"))
	}
	// The break-glass path: --fatline-image names an image directly and needs
	// no registry at all, which is what makes it usable when the registry is
	// the thing that is broken. There is nowhere to get a monitor image from
	// in that case, so FatLine deploys alone — said out loud, because a
	// security component that quietly stops being deployed is worse than one
	// that was never there. The decision has no action, and its notices are
	// those two lines. No plan holds it: --plan and --confirm never deploy
	// FatLine without Shrike (A23-5).
	if d.fatlineImage != "" && reg == nil {
		return imageDecision{component: components.Shrike, notices: []string{
			"No image registry for this instance, so the Shrike monitor cannot be deployed: deploying FatLine alone.",
			"Egress is still enforced and every decision is still logged by FatLine. What is missing is alerting.",
		}}, nil
	}
	return d.sidecar().decideImage(ctx, env, reg, meta)
}

// realizeSidecarImage is realizeImage for Shrike's decision, where a
// decision with no action is FatLine deployed alone: no image, and an empty
// record, which removes Shrike's (recordSystemImage).
func (d *fatlineDeployer) realizeSidecarImage(ctx context.Context, env *Env, reg *registryAccess, dec imageDecision) (resolvedImage, error) {
	if dec.action == "" {
		return resolvedImage{}, nil
	}
	return d.sidecar().realizeImage(ctx, env, reg, dec)
}

// workloadImages are FatLine's and Shrike's images as connect's and
// redeploy's plans decide them (ADR 0023 M2.6, A23-34 to A23-36): the
// registry the plan read, nil for a break-glass plan that deploys FatLine
// alone; the two decisions; and what deciding them said, in today's words,
// which a plan carries as notices and every other run prints once, before
// anything is asked or, under --confirm, right after the comparison
// (A23-26). Both commands decide, consent to and realize them through the
// methods below, so they cannot drift on what FatLine's workload runs, and
// both realize them only after consent: nothing is ensured, pushed or built
// before the operator, or the plan, said so.
type workloadImages struct {
	reg             *registryAccess
	fatline, shrike imageDecision
	// more are the images of everything public, which a redeploy brings to the
	// registry after FatLine's part, and none for any other plan. They are asked
	// about and said with the two, before anything is written.
	more    []imageDecision
	printed []string
	// notice is msgRegistryToCreate when the plan's registry is one to be
	// created (ADR 0024 M3b.9), msgRegistryUnread when the plan may not
	// read it (ADR 0024 M3b.11), said and carried after the decisions'
	// lines, and "" otherwise. A reconnect, which decides no image, carries
	// msgReconnectNoRegistry here instead, on a record that names none.
	notice string
}

// decideWorkloadImages decides FatLine's image, then Shrike's, which ships
// with the boundary, not after it. On an error the images hold what was
// decided, and said, before it (refusal). Once both are decided under a
// registry to be created, or one the plan may not read, the plan's notice
// says so (registryNotice).
func (d *fatlineDeployer) decideWorkloadImages(ctx context.Context, env *Env, reg *registryAccess, meta *config.InstanceMetadata) (workloadImages, error) {
	im := workloadImages{reg: reg}
	var err error
	im.fatline, err = d.decideImage(ctx, env, reg, meta)
	im.printed = append(im.printed, im.fatline.said()...)
	if err != nil {
		return im, err
	}
	im.shrike, err = d.decideSidecarImage(ctx, env, reg, meta)
	im.printed = append(im.printed, im.shrike.said()...)
	if err == nil {
		im.notice = reg.registryNotice(meta)
	}
	return im, err
}

// toCreateNotice is the plan's notice on a registry to be created
// (msgRegistryToCreate, ADR 0024 M3b.9), and "" for any other, nil
// included.
func (a *registryAccess) toCreateNotice(meta *config.InstanceMetadata) string {
	if a == nil || !a.create {
		return ""
	}
	return fmt.Sprintf(msgRegistryToCreate, meta.Name, a.base)
}

// unreadNotice is the plan's notice on an unread registry
// (msgRegistryUnread, ADR 0024 M3b.11), and "" for any other, nil
// included.
func (a *registryAccess) unreadNotice(meta *config.InstanceMetadata) string {
	if a == nil || !a.unread {
		return ""
	}
	notice := fmt.Sprintf(msgRegistryUnread, meta.Name, a.registry.Prefix, shownReaderState(a.unreadState))
	if remedy := unreadRemedy(a.unreadState, meta); remedy != "" {
		notice += fmt.Sprintf(msgRegistryUnreadRemedy, remedy)
	}
	return notice
}

// registryNotice is the plan's notice of the registry it read: on a
// registry to be created msgRegistryToCreate's (toCreateNotice), on one it
// may not read msgRegistryUnread's (unreadNotice), and "" otherwise.
func (a *registryAccess) registryNotice(meta *config.InstanceMetadata) string {
	if notice := a.toCreateNotice(meta); notice != "" {
		return notice
	}
	return a.unreadNotice(meta)
}

// shownReaderState is a state readerMayRead gave, as a notice shows it: one
// of the reader's states with its underscores as spaces, and any other,
// openRole's own refusal of the reader's route, without a trailing
// nothingSent, since a plan may have sent requests before it.
func shownReaderState(state string) string {
	switch state {
	case readerNone, readerKeyMissing, readerNotUploaded, readerNotGranted:
		return strings.ReplaceAll(state, "_", " ")
	}
	return strings.TrimSuffix(state, nothingSent)
}

// unreadRemedy is what makes the reader read a resource it may not, for
// the state readerMayRead gave (ADR 0024 M3b.11): readerRemedy's for a
// state the reader's flow names, grantRemedy's for a reader granted, but
// not that resource, and "" for openRole's own refusal of the reader's
// route, which 'reader grant' refuses too.
func unreadRemedy(state string, meta *config.InstanceMetadata) string {
	switch {
	case strings.HasPrefix(state, stateGrantedNotOn):
		return grantRemedy(meta)
	case state == readerNone, state == readerKeyMissing, state == readerNotUploaded, state == readerNotGranted:
		return readerRemedy(state, meta)
	}
	return ""
}

// summaryRegistryNotice is msgRegistryToCreate as a record-only summary
// says it before its question (ADR 0024 M3b.9; askSummary), from the record
// alone: one notice fact on a record that names no registry, which the plan
// the writer makes after the yes plans to create, and none otherwise.
func summaryRegistryNotice(meta *config.InstanceMetadata) []plan.Fact {
	if registryPrefix(meta) != "" {
		return nil
	}
	return []plan.Fact{noticeFact(fmt.Sprintf(msgRegistryToCreate, meta.Name, registryTarget(meta)))}
}

// writeFacts are FatLine's workload as a plan binds it: rendered for carrier
// over the images the plan names (a build's placeholder among them) and over
// mtls, placeholderMTLS's material, so no key is opened (A23-25, A23-30).
func (im workloadImages) writeFacts(carrier deploy.Carrier, mtls config.MTLSMaterial) ([]plan.Fact, error) {
	stream, err := renderWorkload(im.fatline.planTarget(), im.shrike.planTarget(), carrier, mtls)
	if err != nil {
		return nil, err
	}
	return applyFacts(stream)
}

// imageFacts are the two image facts: FatLine's, then Shrike's. A Shrike
// decision with no action, FatLine deployed alone, is in no plan that is
// printed (A23-5).
func (im workloadImages) imageFacts(meta *config.InstanceMetadata) []plan.Fact {
	facts := []plan.Fact{im.fatline.imageFact(meta)}
	if im.shrike.action != "" {
		facts = append(facts, im.shrike.imageFact(meta))
	}
	return facts
}

// cloudFacts are the registry's cloud facts when the plan read the registry
// (A23-24): the ensure, then a push for each image that goes into it.
func (im workloadImages) cloudFacts(meta *config.InstanceMetadata) []plan.Fact {
	if im.reg == nil {
		return nil
	}
	return registryFacts(meta, im.decisions()...)
}

// decisions are every image of the plan, FatLine's first.
func (im workloadImages) decisions() []imageDecision {
	return append([]imageDecision{im.fatline, im.shrike}, im.more...)
}

// noticeFacts are what deciding the images said, then the registry's
// notice when the plan has one (notice), as say prints them, then the
// source builds' notices, which only a plan carries (A23-13).
func (im workloadImages) noticeFacts() []plan.Fact {
	var facts []plan.Fact
	for _, line := range im.printed {
		facts = append(facts, noticeFact(line))
	}
	if im.notice != "" {
		facts = append(facts, noticeFact(im.notice))
	}
	return append(facts, sourceNotices(im.decisions()...)...)
}

// skewRefusal is the version-skew refusal any image stands for while
// --embedded is not given, FatLine's first: an interactive or --yes run
// returns it before anything is asked (ADR 0023 decision 4; --yes never
// implies --embedded). Under --confirm the plan's replaces_other_version is
// the consent, and nothing refuses it (§9.5).
func (im workloadImages) skewRefusal(embedded bool) error {
	for _, dec := range im.decisions() {
		if skew := dec.skewRefusal(embedded); skew != nil {
			return skew
		}
	}
	return nil
}

// say prints, outside a plan, what deciding the images said: FatLine's
// lines, then Shrike's, each through terminalText, since they carry values
// from the record and from argv (A23-26). A decision whose version-skew
// refusal stands ends it with that refusal, its own lines unsaid, as when
// resolving an image refused the skew before it looked the version tag up:
// an interactive or --yes run never announces a replacement, or a push over
// a foreign tag, that it then refuses (ADR 0023 decision 4; --yes never
// implies --embedded). embedded is --embedded, or true under --confirm,
// whose plan is the consent to the replacement (§9.5), so there every line
// prints, right after the comparison. The registry's notice (notice), when
// the plan has one, comes last, so it is said before any question (ADR 0024
// M3b.9).
func (im workloadImages) say(env *Env, embedded bool) error {
	for _, dec := range im.decisions() {
		if skew := dec.skewRefusal(embedded); skew != nil {
			return skew
		}
		for _, line := range dec.said() {
			planNotice(env.Err, terminalText(line))
		}
	}
	if im.notice != "" {
		planNotice(env.Err, terminalText(im.notice))
	}
	return nil
}

// refusal is how an interactive or --yes run refuses a plan it could not
// make, in the order it always has: what resolving the images said up to a
// version-skew refusal the decisions hold, which it returns (say); then the
// error.
func (im workloadImages) refusal(env *Env, embedded bool, err error) error {
	if skew := im.say(env, embedded); skew != nil {
		return skew
	}
	return err
}

// buildConsents asks, in an interactive or --yes run, for each image the
// plan builds, FatLine's first (confirmBuild). --confirm asks nothing.
func (d *fatlineDeployer) buildConsents(env *Env, im workloadImages) error {
	for _, dec := range im.decisions() {
		if err := d.buildConsent(env, dec); err != nil {
			return err
		}
	}
	return nil
}

// realizeWorkloadImages makes the decisions real, after consent: the
// registry ensure the plan bound, as the writer with the consent the
// command's writer opened with (writerConsent(m, true)), refused before any
// push when it fails or answers with another registry (realizeRegistry);
// then FatLine's image, then Shrike's, as realizeRegistry returned them
// (rebased onto a registry the plan created, ADR 0024 M3b.9), pushed or
// built where the plan said so, and nothing looked up again. It returns
// what the cluster is told to run and records, and the images of everything
// public, which are not in the registry yet (push).
func (d *fatlineDeployer) realizeWorkloadImages(ctx context.Context, env *Env, name string, meta *config.InstanceMetadata,
	im workloadImages, m consentMode) (fl, sh resolvedImage, public imagesToPush, err error) {
	reg, decs, err := d.realizeRegistry(ctx, env, name, meta, im.reg, m, writerConsent(m, true), im.decisions()...)
	if err != nil {
		return resolvedImage{}, resolvedImage{}, imagesToPush{}, err
	}
	if fl, err = d.realizeImage(ctx, env, reg, decs[0]); err != nil {
		return resolvedImage{}, resolvedImage{}, imagesToPush{}, err
	}
	if sh, err = d.realizeSidecarImage(ctx, env, reg, decs[1]); err != nil {
		return resolvedImage{}, resolvedImage{}, imagesToPush{}, err
	}
	public = imagesToPush{reg, slices.Clone(decs[2:])}
	for i := range public.decs {
		public.decs[i].replacing = "" // say has said it
	}
	return fl, sh, public, nil
}

// imagesToPush are decided images and the ensured registry that they go to.
type imagesToPush struct {
	reg  *registryAccess
	decs []imageDecision
}

// push brings them there, and notes on this machine which they are.
func (d *fatlineDeployer) push(ctx context.Context, env *Env, meta *config.InstanceMetadata, i imagesToPush) ([]resolvedImage, error) {
	out := make([]resolvedImage, len(i.decs))
	for n, dec := range i.decs {
		var err error
		if out[n], err = d.of(dec.component).realizeAndNote(ctx, env, i.reg, dec); err != nil {
			return nil, err
		}
	}
	return out, updateRecord(env, meta, d.now(), func(m *config.InstanceMetadata) {
		for n, dec := range i.decs {
			recordSystemImage(m, dec.component.Name, out[n].Record)
		}
	})
}

// msgBuildYes is confirmBuild's refusal without a terminal and without
// --yes: the component, the checkout, and where the build is pushed
// (buildDestination). A command that has a plan adds consentSuffix
// (consentFlags.suffix).
const msgBuildYes = "%s's image would be compiled from %s with this machine's Go and pushed to %s; pass --yes to build it"

// msgBuildToCreate is where a build is pushed under a registry to be
// created (ADR 0024 M3b.9), in place of its repository, which no registry
// has yet.
const msgBuildToCreate = "the instance's registry, created after the yes"

// buildDestination is where confirmBuild says a build is pushed: its
// repository under its source tag, or, under a registry to be created,
// msgBuildToCreate (ADR 0024 M3b.9).
func (dec imageDecision) buildDestination() string {
	if dec.unregistered {
		return msgBuildToCreate
	}
	return dec.repo + ":source-…"
}

// confirmBuild gates compiling a component's image from source. It is not a
// cost gate — registry storage is ~$0 (ADR 0007 decision 8) — it is a consent
// gate: the build compiles *this* checkout with this machine's Go and pushes
// the result into the one place the instance runs code from, so the operator
// should know it is happening, from where, with which Go, and how it is
// recorded.
//
// It is asked only for --source and a source build's fallback, from the
// decision's source: the checkout and the Go that decideBuild found. A
// release farcast pushing the image it carries asks nothing here: that image
// is part of the executable the operator chose to run.
func (d *fatlineDeployer) confirmBuild(env *Env, dec imageDecision) (bool, error) {
	if d.assumeYes {
		return true, nil
	}
	c, source := dec.component.Name, dec.source.dir
	if !isInteractive(env) {
		return false, usagef(msgBuildYes+d.consent.suffix(), c, source, dec.buildDestination())
	}
	goLine := fmt.Sprintf("%s (%s)", dec.source.goPath, dec.source.goVersion)
	if dec.source.goErr != nil {
		goLine = fmt.Sprintf("the Go on PATH, which could not be asked (%v)", dec.source.goErr)
	}
	recorded := "recorded as operator-built: later commands keep it until --embedded or --source"
	if dec.record.Origin == config.OriginDevelopment {
		fprintf(env.Err, "This farcast carries no components (a source build), so %s's image is compiled here.\n", c)
		recorded = "recorded as a development build, which a release farcast replaces"
	}
	fprintf(env.Err, "%s's image would be compiled from %s by %s, with no container engine,\n", c, source, goLine)
	if dec.unregistered {
		fprintf(env.Err, "pushed to %s, and %s.\n", msgBuildToCreate, recorded)
	} else {
		fprintf(env.Err, "pushed to the instance's registry as %s, and %s.\n", dec.buildDestination(), recorded)
	}
	return newPrompter(env.In, env.Err).yesNo("Build and push it now?")
}

// buildConsent is confirmBuild for a decision that builds, and nil for one
// that does not: a declined build prints "Aborted." and is refused.
func (d *fatlineDeployer) buildConsent(env *Env, dec imageDecision) error {
	if !dec.builds() {
		return nil
	}
	ok, err := d.confirmBuild(env, dec)
	if err != nil {
		return err
	}
	if !ok {
		fprintln(env.Err, "Aborted.")
		return fmt.Errorf("building %s's image from %s was declined", dec.component.Name, dec.source.dir)
	}
	return nil
}

// progressTo returns the sink for build progress: stderr while the operator is
// watching, nothing otherwise — stdout carries only the command's result.
func (d *fatlineDeployer) progressTo(env *Env) func(string) {
	if !isInteractive(env) && !env.Verbose {
		return nil
	}
	return func(line string) { fprintf(env.Err, "  %s\n", line) }
}

// imageTag renders a build version as a valid OCI tag: the version tag a
// release pushes the images it carries under.
//
// A tag is [A-Za-z0-9_][A-Za-z0-9._-]{0,127}, which a Go build version does not
// always satisfy: "+dirty" carries a '+' no registry will accept. Folding the
// unrepresentable characters is safe because a version is checked raw before
// it ever reaches here — checkCarried refuses "dev", "+dirty" and a modified
// tree, and the fold would otherwise pass "+dirty" as "-dirty" — and because
// the tag is never trusted: what it holds is compared with the digest this
// farcast was released with, and the digest is what is deployed and recorded
// (ADR 0007 decision 4; ADR 0023 decision 4).
func imageTag(version string) string {
	var b strings.Builder
	for _, r := range version {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	tag := b.String()
	if tag == "" {
		return "unknown"
	}
	// The first character may not be '.' or '-'.
	if c := tag[0]; c == '.' || c == '-' {
		tag = "v" + tag
	}
	if len(tag) > 128 {
		tag = tag[:128]
	}
	return tag
}

// deployCarrier maps the carrier recorded for an instance onto the workload
// shape that realizes it.
//
// A redeploy renders with the carrier the instance already has, never with a
// default: re-rendering a bound instance with a different Service type would
// tear down the point of presence the operator reaches it through, and — for the
// load balancer — replace a standing billable resource and its public IP as a
// side effect of a workload change nobody asked to be one.
func deployCarrier(c *config.Carrier) (deploy.Carrier, error) {
	switch c.Type {
	case "nlb":
		return deploy.CarrierLoadBalancer, nil
	default:
		return "", fmt.Errorf("instance is bound to carrier %q, which this build cannot render", c.Type)
	}
}

// renderWorkload renders FatLine's Kubernetes workload — the boundary and its
// co-scheduled monitor — for a carrier. Both commands render through it, so a redeploy cannot produce a
// workload shaped differently from the one connect bootstrapped — and the CA
// *certificate* plus the server leaf go to the cluster while the CA key, which
// is not part of Config at all, stays on this machine.
func renderWorkload(img, shrikeImg string, carrier deploy.Carrier, mtls config.MTLSMaterial) ([]byte, error) {
	return deploy.Render(deploy.Config{
		Image:        img,
		ShrikeImage:  shrikeImg,
		Carrier:      carrier,
		StreamRoutes: systemStreamRoutes(),
		// A keeper re-seeds a restarted keyholder replica and does nothing
		// else: Shrike's route, and any later one, is the operator's alone.
		KeeperRoutes:  []string{keyholder.StreamRoute},
		CACertPEM:     mtls.CACertPEM,
		ServerCertPEM: mtls.ServerCertPEM,
		ServerKeyPEM:  mtls.ServerKeyPEM,
	})
}

// systemStreamRoutes is the closed set of in-instance services the operator may
// reach through the tunnel.
//
// The keyholder's route is configured whether or not a keyholder is deployed
// yet: FatLine is deployed by `connect`, long before `storage deploy` runs, and
// a route to something absent fails as an honest "cannot reach the service"
// rather than as an unknown route — which would send an operator looking for a
// misconfiguration in the wrong component.
//
// Each replica is addressed through the headless Service, so an unseal reaches
// one specific pod rather than whichever the load balancer picks.
func systemStreamRoutes() []string {
	return []string{
		fmt.Sprintf("%s=%s-{ordinal}.%s-unseal.%s.svc.cluster.local:%d=%d",
			keyholder.StreamRoute,
			dsdeploy.DefaultName, dsdeploy.DefaultName, dsdeploy.DefaultNamespace,
			dsdeploy.DefaultUnsealPort, keyholderReplicas),
		// Shrike's status, on the Pod's own loopback. FatLine's relay runs in
		// that same Pod, so this reaches the monitor without the monitor ever
		// listening anywhere the cluster can dial — and like the keyholder's,
		// the route is configured whether or not a Shrike is deployed, so an
		// instance running FatLine alone fails as an honest "cannot reach the
		// service" rather than as an unknown route.
		fmt.Sprintf("%s=127.0.0.1:%d", deploy.ShrikeStreamRoute, deploy.ShrikeStatusPort),
	}
}
