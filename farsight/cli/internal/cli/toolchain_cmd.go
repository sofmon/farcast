package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/image"
)

// systemPathFor is where a mirrored third-party image lands in the instance's
// own registry, beside FarCast's own components (ADR 0007 decision 6).
func systemPathFor(prefix, name string) string {
	return fmt.Sprintf("%s/system/%s", prefix, name)
}

type toolchainCommand struct {
	builder string
	fetcher string
	// assumeYes is --yes, the writer's consent (ADR 0024 M3b.9, N2): the
	// pushes and the registry ensure before them, with no question.
	assumeYes bool

	newBuilder   func(progress func(string)) mirroringBuilder
	openProvider providerOpener
}

// mirrorBuilderDefault is what toolchain's builder seam opens when the
// command's own is unset: the real image builder, which resolves tags and
// mirrors images over the network. It is a package variable, as
// newBuilderDefault is, so the package's tests refuse it: no test reaches
// a real registry through toolchain by leaving its builder unset (ADR 0024
// M3b.9).
var mirrorBuilderDefault = func(progress func(string)) mirroringBuilder {
	return &image.Builder{Progress: progress}
}

// toolchain's texts (ADR 0024 M3b.9, N2).
const (
	// msgToolchainYes is the refusal with no terminal and no --yes. It
	// names no plan: toolchain has none.
	msgToolchainYes = "'farcast toolchain' needs a terminal to confirm, or --yes"
	// msgToolchainQuestion is the question: the instance, and the pushes
	// (each image, from and to, toolchainPushes).
	msgToolchainQuestion = "Mirror into instance %q's image registry, as the instance's writer: %s? " +
		"Before the first push its image repository and the pull grant on it are converged, each recreated if missing."
	// msgToolchainRegistryMoved is the ensure after the yes answering with
	// another registry than the one the record named when the question
	// was asked or --yes given: the instance, the registry now, and the
	// recorded one. The ensure recorded the one it answered.
	msgToolchainRegistryMoved = "instance %q's image registry is now %s, not the %s its record named; " +
		"the registry was ensured and recorded, and nothing was mirrored"
	// msgToolchainAskAgain follows msgToolchainRegistryMoved in a
	// terminal, whose question named the registry that moved.
	msgToolchainAskAgain = "run the command again to be asked with the registry recorded now"
)

// mirroringBuilder is the slice of *image.Builder this command needs.
type mirroringBuilder interface {
	Resolve(ctx context.Context, ref, user, pass string) (string, error)
	Mirror(ctx context.Context, src, dst, dstUser, dstPass string) (string, error)
}

func (*toolchainCommand) Name() string { return "toolchain" }
func (*toolchainCommand) Synopsis() string {
	return "Mirror and record the images an instance builds applications with"
}

func (*toolchainCommand) Usage() string {
	return strings.TrimSpace(`
Usage: farcast toolchain <instance> [--builder <ref@sha256:…>] [--fetcher <ref@sha256:…>] [--yes]

Copy the third-party images an instance needs to read and build application
source into the instance's own registry, and record them.

With no --builder or --fetcher, report what is recorded: it reads this
machine's record alone, writes nothing and asks nothing.

An image given by a tag rather than a digest is refused before anything is
written, with the digest the tag resolves to today, read anonymously from
the image's own registry, so a script can pass that digest next. Neither the
report nor that refusal needs a terminal or --yes.

Mirroring writes to Google as the instance's writer, and only after its
consent: the question in a terminal, which names each push, or --yes. --yes
is the writer's consent, as a script gives it. With neither it is refused,
before any key is looked at. With --output json it never asks, so mirroring
needs --yes. After the yes it converges the instance's image repository and
the pull grant on it, recreating either if missing, then pushes each image
under system/ in that repository and records it. The writer is the
installer's key in credentials.yaml on an instance installed with a
Google-made key, and, on the certificate route, this machine's writer
certificate, exchanged only after the yes. toolchain mirrors only into the
registry the record names, which install created (or a deploy, after a
failed install ensure); for a record that names none it creates none, and
is refused.

Two images are involved (ADR 0010): a builder, which executes an application's
Containerfile, and a fetcher, which has git in it and reads the manifest. They
are not FarCast's code, and both run inside the instance.

Mirroring them ends a dependency on somebody else's catalogue policy. The
Phase 4.3 walk found the builder withdrawn from its registry's free tier a week
after it was reviewed, which left the instance unable to build anything. After
mirroring, the instance pulls from its own registry with the grant it already
has, and nothing outside it has to stay available.

The copy keeps the digest of the platform manifest it copied, so a mirrored
image can be checked against the upstream one it came from without trusting
this command.`)
}

func (c *toolchainCommand) SetFlags(fs *flag.FlagSet) {
	fs.StringVar(&c.builder, "builder", "", "digest-pinned builder image to mirror (Kaniko)")
	fs.StringVar(&c.fetcher, "fetcher", "", "digest-pinned fetcher image to mirror (git)")
	fs.BoolVar(&c.assumeYes, "yes", false, writerYesUsage)
	fs.BoolVar(&c.assumeYes, "y", false, writerYesUsage)
}

// writerYesUsage is the usage of --yes where it is the writer's consent to
// a command with no plan (ADR 0024 M3b.10): toolchain's, storage cp's and
// secret set's.
const writerYesUsage = "the writer's consent: skip the question, as a script does"

func (c *toolchainCommand) ensureDefaults() {
	if c.newBuilder == nil {
		c.newBuilder = mirrorBuilderDefault
	}
	if c.openProvider == nil {
		c.openProvider = openProviderDefault
	}
}

// Run's order (ADR 0024 M3b.9, N2), each step before anything the next
// one does: the record and its identity; the report, with no flags, which
// writes nothing; the record naming the instance given, a record a release
// left at status deleting refused (releasingRefused, ADR 0024 M3b.13, fix
// round 1), and a recorded registry; the writer's route, from the record
// alone; settle, the anonymous upstream resolve and its refusal of tags;
// with no terminal and no --yes, the usage refusal; the writer's key, by a
// stat; the question; and only after the yes, or under --yes, the writer's
// provider, the ensure, the pushes and the record.
func (c *toolchainCommand) Run(ctx context.Context, env *Env, args []string) error {
	if len(args) != 1 {
		return usagef("toolchain takes one instance argument")
	}
	name := args[0]
	c.ensureDefaults()

	// 1. The record, and its identity (ADR 0024 M3b.7).
	meta, err := env.ConfigDir.LoadInstanceMetadata(name)
	if err != nil {
		return fmt.Errorf("load instance %q: %w", name, err)
	}
	if err := checkRecordIdentity(name, meta); err != nil {
		return err
	}
	// 2. The report reads the record alone, writes nothing and asks
	// nothing.
	if c.builder == "" && c.fetcher == "" {
		return env.Printer.Print(toolchainResult{Instance: name, Toolchain: meta.Toolchain})
	}
	// 3. The writer's role source opens the files of the instance its
	// record names, so the record must name the one given (recordNamed), as
	// a deploy's must. toolchain mirrors only into the registry the record
	// names, which install created (or a deploy, after a failed install
	// ensure), and creates none: a record that names none is refused, with
	// what creates it (registryRemedy), from the record alone.
	if err := recordNamed(meta, name); err != nil {
		return err
	}
	// A record a release left at status deleting is refused next, from the
	// record alone, before an image is resolved, a key looked at, anything
	// opened or a question asked (ADR 0024 M3b.13, fix round 1): the ensure
	// would create the registry that release deleted. The report above
	// reads the record alone and is not refused.
	if err := releasingRefused(name, meta); err != nil {
		return err
	}
	if meta.Registry == nil || meta.Registry.Prefix == "" {
		return fmt.Errorf("instance %q has no image registry recorded; %s", name, registryRemedy(name, meta))
	}
	// 4. The ensure and the pushes are Google calls the writer makes
	// (googleWriterRefused): on the Google-made-key route the installer's
	// key, and on the certificate route the federated writer, after the
	// consent. A writer on any other route is refused now, in Google's
	// words, from the record alone, before an image is resolved, a key
	// looked at or anything opened.
	if err := googleWriterRefused(name, meta); err != nil {
		return err
	}

	b := c.newBuilder(func(msg string) { fprintf(env.Err, "  %s\n", msg) })

	// 5. Settle every image before copying any of them.
	//
	// This used to check and mirror in one pass, so a digest-pinned builder
	// beside a tagged fetcher mirrored the builder and *then* refused. The
	// Phase 4.4 walk caught it: the command exited 2 and the instance's
	// registry held one image more than before it ran. A refusal that leaves
	// a third-party image in the one registry the instance runs code from is
	// not a refusal.
	//
	// It writes nothing, so it needs no consent: a script resolves a tag to
	// its digest here with no terminal and no --yes.
	plan, err := c.settle(ctx, b)
	if err != nil {
		return err
	}

	// 6. The writer's consent: --yes, or a terminal's yes. With neither
	// the command is refused now, a usage error, before the writer's key
	// is looked at and before any Google call.
	mode := consentYes
	if !c.assumeYes {
		if !isInteractive(env) {
			return usagef(msgToolchainYes)
		}
		mode = consentAsk
	}
	// 7. A writer whose key this machine does not hold, told by a stat
	// (writerKeyHere, writerReadyHere's key step), is refused before the
	// question and before anything is opened: its yes could not be carried
	// out. A key present and unusable is found when the writer opens,
	// after the yes.
	if err := writerKeyHere(env.ConfigDir, name, meta); err != nil {
		return err
	}
	// 8. The question, naming each push and the ensure before them.
	if mode == consentAsk {
		ok, err := newPrompter(env.In, env.Err).yesNo(fmt.Sprintf(msgToolchainQuestion, name, toolchainPushes(meta.Registry.Prefix, plan)))
		if err != nil {
			return err
		}
		if !ok {
			fprintln(env.Err, "Aborted.")
			return nil
		}
	}

	// 9. Only now the writer, with the consent given (writerSource:
	// ConsentAnswered for a terminal's yes, ConsentYes for --yes), opened
	// with the provider; its ensure converges the repository and its pull
	// grant and records the registry. A registry other than the recorded
	// one, which the question named, is refused before the first push.
	//
	// The credential is minted once, from the writer's provider, held for
	// these pushes, and never written anywhere — a push credential for the
	// instance's registry is a foothold on everything the cluster runs (ADR
	// 0007 decision 5).
	src, err := writerSource(env.ConfigDir, meta, writerConsent(mode, true))
	if err != nil {
		return err
	}
	recorded := meta.Registry.Prefix
	access, err := ensureRegistryAs(ctx, env, name, meta, src, c.openProvider)
	if err != nil {
		return err
	}
	if now := access.registry.Prefix; now != recorded {
		return toolchainMoved(mode, fmt.Sprintf(msgToolchainRegistryMoved, name, terminalText(now), terminalText(recorded)))
	}
	user, pass, err := access.credentials(ctx)
	if err != nil {
		return err
	}

	res := toolchainResult{Instance: name}
	for _, m := range plan {
		mirrored, merr := b.Mirror(ctx, m.src, m.dst(recorded), user, pass)
		if merr != nil {
			return merr
		}
		recordToolchainImage(meta, m.kind, mirrored, time.Now().UTC())
		res.Mirrored = append(res.Mirrored, mirroredImage{Kind: m.kind.what, From: m.src, To: mirrored})
	}

	meta.UpdatedAt = time.Now().UTC()
	if err := env.ConfigDir.SaveInstanceMetadata(name, meta); err != nil {
		return fmt.Errorf("record the mirrored images for %q: %w", name, err)
	}
	res.Toolchain = meta.Toolchain
	return env.Printer.Print(res)
}

// toolchainMoved is msg, the ensure answering with another registry than
// the recorded one, as the command answered in m refuses it: in a
// terminal, whose question named the recorded registry, plan_changed with
// msgToolchainAskAgain; under --yes the message alone, as a deploy's
// changedAfterPlan refuses one.
func toolchainMoved(m consentMode, msg string) error {
	if m == consentAsk {
		return withKind(kindPlanChanged, errors.New(msg+"; "+msgToolchainAskAgain))
	}
	return errors.New(msg)
}

// toolchainPushes names each push the question asks for, in plan's order:
// the image's kind, its source and its destination under prefix.
func toolchainPushes(prefix string, plan []mirrorRequest) string {
	pushes := make([]string, 0, len(plan))
	for _, m := range plan {
		pushes = append(pushes, fmt.Sprintf("the %s %s to %s", m.kind.what, terminalText(m.src), terminalText(m.dst(prefix))))
	}
	return strings.Join(pushes, " and ")
}

// mirrorRequest is one image this invocation was asked to mirror, once it has
// been checked and is safe to copy.
type mirrorRequest struct {
	kind toolchainKind
	src  string
	path string
}

// dst is where m is pushed in the registry whose prefix is prefix: under
// system/, tagged with the start of its digest (digestTag).
func (m mirrorRequest) dst(prefix string) string {
	return systemPathFor(prefix, m.path) + ":" + imageTag(digestTag(m.src))
}

// settle checks every requested image and copies none of them. It reports
// everything wrong at once: an operator who passed two tags should learn that
// from one run rather than fix the builder, run again, and be told about the
// fetcher.
func (c *toolchainCommand) settle(ctx context.Context, b mirroringBuilder) ([]mirrorRequest, error) {
	var plan []mirrorRequest
	var problems []string
	for _, m := range []mirrorRequest{
		{builderKind, c.builder, "kaniko"},
		{fetcherKind, c.fetcher, "git"},
	} {
		if m.src == "" {
			continue
		}
		if isDigestPinned(m.src) {
			plan = append(plan, m)
			continue
		}
		// Resolving is a read against the source registry: it tells the
		// operator what the tag means today without copying anything.
		pinned, err := b.Resolve(ctx, m.src, "", "")
		if err != nil {
			return nil, fmt.Errorf("resolve the %s image %q: %w", m.kind.what, m.src, err)
		}
		problems = append(problems, fmt.Sprintf(
			"--%s %q is a tag, not a digest.\nIt resolves today to:\n\n  %s\n",
			m.kind.what, m.src, pinned))
	}
	if len(problems) == 0 {
		return plan, nil
	}
	pass := "Pass that."
	if len(problems) > 1 {
		pass = "Pass those."
	}
	return nil, usagef("%s\n%s Mirroring an unreviewed tag would copy whatever it points at today "+
		"into the one registry your instance runs code from.", strings.Join(problems, "\n"), pass)
}

// digestTag turns a digest-pinned reference into a short, human-readable tag
// for the mirrored copy. The digest is what pins it; the tag is so a console
// listing is legible.
func digestTag(ref string) string {
	_, digest, ok := strings.Cut(ref, "@sha256:")
	if !ok || len(digest) < 12 {
		return "mirrored"
	}
	return digest[:12]
}

type mirroredImage struct {
	Kind string `json:"kind"`
	From string `json:"from"`
	To   string `json:"to"`
}

type toolchainResult struct {
	Instance  string            `json:"instance"`
	Mirrored  []mirroredImage   `json:"mirrored,omitempty"`
	Toolchain *config.Toolchain `json:"toolchain,omitempty"`
}

func (r toolchainResult) Human(w io.Writer) error {
	for _, m := range r.Mirrored {
		fprintf(w, "Mirrored the %s into %q\n", m.Kind, r.Instance)
		fprintf(w, "  from  %s\n", m.From)
		fprintf(w, "  to    %s\n", m.To)
	}
	if r.Toolchain == nil || (r.Toolchain.Builder == "" && r.Toolchain.Fetcher == "") {
		fprintf(w, "\nNothing recorded for %q yet. 'farcast run' will ask for both images.\n", r.Instance)
		return nil
	}
	if len(r.Mirrored) > 0 {
		fprintln(w)
	}
	fprintf(w, "Recorded for %q:\n", r.Instance)
	if r.Toolchain.Builder != "" {
		fprintf(w, "  builder  %s\n", r.Toolchain.Builder)
	}
	if r.Toolchain.Fetcher != "" {
		fprintf(w, "  fetcher  %s\n", r.Toolchain.Fetcher)
	}
	if len(r.Mirrored) > 0 {
		// The mirror keeps the digest of the platform manifest it copied, and
		// saying how to check that is the difference between a verifiable
		// claim and a request for trust.
		fprintf(w, "\nEach digest above is the upstream image's own, for linux/amd64. To check one\n")
		fprintf(w, "against where it came from, resolve the upstream reference for that platform\n")
		fprintf(w, "and compare — nothing here has to be believed.\n")
	}
	return nil
}
