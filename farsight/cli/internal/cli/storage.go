package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"iter"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/sofmon/farcast/datasphere"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/storage"
)

// `farcast storage` — the instance's encrypted disk.
//
// Everything written here is encrypted before the cloud sees it and stored
// under an opaque name; the CLI gets no say in that, because DataSphere's
// encrypting Store is the only path there is.
//
// The group runs entirely on the operator's machine — the recorded bucket, the
// instance's role credentials (ADR 0024 M3b.10), the local keyring — so it
// works on an instance that has never been connected, and it needs no tunnel
// and no cluster.

// group is a two-level command: it parses a subcommand name and delegates.
// `storage` and `storage key` are the same type instantiated twice, so the
// third level costs a value rather than a pattern.
type group struct {
	name     string
	synopsis string
	usage    string
	subs     *Registry
	// flagged is the subcommand whose flags SetSubFlags gave the router's
	// flag set ("" when no word named one), and lined says SetSubFlags ran
	// for this line: Run refuses a line whose subcommand is another.
	flagged string
	lined   bool
}

// msgGroupFlagsMismatch refuses a line whose first word naming a subcommand
// was not its subcommand but a global flag's value (`kernel --config confirm
// meter …`, with a config directory named confirm): the line's flags were
// read as that sibling's, so a flag of the subcommand's own, --plan or
// --confirm among them, could be read into the sibling and ignored. Its
// values are the subcommand, the sibling (twice), and the group.
const msgGroupFlagsMismatch = "the subcommand is %q, but %q came before it, so the line was read with %q's flags; " +
	"put global flags before %q or after the subcommand"

func (g *group) Name() string     { return g.name }
func (g *group) Synopsis() string { return g.synopsis }
func (g *group) Usage() string    { return strings.TrimSpace(g.usage) }

// SetFlags registers nothing: a group's flags belong to its subcommands, and
// claiming them here would silently swallow a subcommand's own.
func (g *group) SetFlags(*flag.FlagSet) {}

// SetSubFlags contributes the named subcommand's flags to the router's flag
// set, so one parse handles the whole line — global flags, the subcommand's
// own, and operands, in any order — exactly as it does for a one-level
// command. See subFlagged.
//
// The subcommand is found by name rather than by position, so a global flag
// placed before it (`farcast storage --output json ls prod:`) still resolves.
// The first match is taken for the subcommand: an operand that happens to
// share a subcommand's name can only appear after it. A global flag's value
// can come before it, though, before the line is parsed and the two can be
// told apart (`kernel --config confirm meter`, with a config directory named
// confirm). The match is recorded, and Run refuses a line whose subcommand
// is not it, rather than run one subcommand with another's flags.
func (g *group) SetSubFlags(fs *flag.FlagSet, args []string) {
	g.lined, g.flagged = true, ""
	for i, arg := range args {
		sub, ok := g.subs.Lookup(arg)
		if !ok {
			continue
		}
		g.flagged = arg
		sub.SetFlags(fs)
		// `storage key export --out …` is three levels; the middle one has no
		// flags of its own but still owns the level that does.
		if nested, ok := sub.(subFlagged); ok {
			nested.SetSubFlags(fs, args[i+1:])
		}
		return
	}
}

// Run dispatches to the subcommand. The router has already parsed this line's
// flags — the subcommand's included, via SetSubFlags — so what arrives here is
// operands, and re-parsing them would reset every flag it just set.
func (g *group) Run(ctx context.Context, env *Env, args []string) error {
	if len(args) == 0 {
		return usagef("%s requires a subcommand (%s)", g.name, strings.Join(g.subNames(), ", "))
	}
	sub, ok := g.subs.Lookup(args[0])
	if !ok {
		return usagef("unknown %s subcommand %q (want %s)", g.name, args[0], strings.Join(g.subNames(), ", "))
	}
	if g.lined && args[0] != g.flagged {
		// Its flags are not the ones the line was parsed with: a flag of its
		// own may sit unread in the sibling's, --plan among them.
		return usagef(msgGroupFlagsMismatch, args[0], g.flagged, g.flagged, g.name)
	}
	return sub.Run(ctx, env, args[1:])
}

func (g *group) subNames() []string {
	names := make([]string, 0)
	for _, c := range g.subs.Commands() {
		names = append(names, c.Name())
	}
	sort.Strings(names)
	return names
}

// newStorageCommand builds the `farcast storage` group.
func newStorageCommand() Command {
	subs := NewRegistry()
	subs.Register(&storageLsCommand{})
	subs.Register(&storageCpCommand{})
	subs.Register(&storageRmCommand{})
	subs.Register(&storageUsageCommand{})
	subs.Register(&storageDeployCommand{})
	subs.Register(&storageStateCommand{})
	subs.Register(&storageSealCommand{})
	subs.Register(&storageUnsealCommand{})
	subs.Register(newStorageKeyCommand())
	return &group{
		name:     "storage",
		synopsis: "The instance's encrypted disk (ls, cp, rm, usage, deploy, state, unseal, seal, key)",
		subs:     subs,
		usage: `
Usage: farcast storage <ls|cp|rm|usage|deploy|state|unseal|seal|key> [flags] [arguments]

The instance's encrypted disk. Everything stored is encrypted before the cloud
sees it, under an opaque name; the provider holds ciphertext and nothing else.

Objects are addressed scp-style as <instance>:<key>:

  prod:app/reports/q3.csv    one object
  prod:app/reports/          a /-aligned prefix
  prod:                      the whole bucket
  ./q3.csv                   a local file

Subcommands:
  ls      List the objects under a prefix
  cp      Copy between local files and an instance, in either direction
  rm      Delete objects
  usage   Report what storage holds and what it costs
  deploy  Deploy the in-cluster keyholder
  state   Report each keyholder replica's seal state
  unseal  Hand the keyholder its key material
  seal    Make the keyholder forget its key material
  key     Manage the instance's storage keyring

ls, usage, cp and rm run on this machine against the recorded bucket, so they
need no tunnel and no running cluster. Provider, project and region come from
the recorded instance: there are no cloud flags and no --bucket. ls, usage,
cp's downloads and rm's listing read the bucket as the instance's reader, once
'farcast reader grant' has verified it and granted it the bucket; where no
reader may read it, ls, usage and cp's downloads are refused, naming what
remains, and with --yes read as the instance's writer instead, and rm reads
as the writer only after its consent. cp's uploads and rm's deletes are the
instance's writer's, after each command's consent. deploy writes the
keyholder into the running cluster; state, unseal and seal reach it through
FatLine. key list, export and import manage this machine's keyring; key rotate
and key pin write the in-cluster key pin as the instance's writer and reach the
keyholder through FatLine; key rekey reads the bucket as rm reads it and
rewrites it as the instance's writer.`,
	}
}

// locator is an operand: either a local path or a remote <instance>:<key>.
type locator struct {
	Remote   bool
	Instance string
	Key      string
	Path     string
}

// parseLocator decides whether an operand names an object or a file.
//
// An operand is remote iff its first ':' falls before any path separator and
// the text before it names an instance that exists in local state. When BOTH
// readings are genuinely available — an instance "prod" exists and a local
// file literally named "prod:x" exists — it refuses rather than guesses,
// because a wrong guess here either uploads the wrong bytes or overwrites the
// wrong file, and neither is recoverable.
func parseLocator(dir config.Dir, operand string) (locator, error) {
	colon := strings.Index(operand, ":")
	slash := strings.IndexAny(operand, `/\`)
	if colon < 0 || (slash >= 0 && slash < colon) {
		return locator{Path: operand}, nil
	}
	instance, key := operand[:colon], operand[colon+1:]
	exists, err := dir.InstanceExists(instance)
	if err != nil {
		return locator{}, err
	}
	_, localErr := os.Lstat(operand)
	switch {
	case exists && localErr == nil:
		// Both readings are real. Refusing beats guessing: one guess uploads
		// the wrong bytes, the other overwrites the wrong file.
		return locator{}, usagef("%q is both instance %q and a local file; write ./%s for the file", operand, instance, operand)
	case exists:
		return locator{Remote: true, Instance: instance, Key: key}, nil
	case localErr == nil:
		return locator{Path: operand}, nil
	default:
		// Instance-shaped, no such instance, and no such file. Saying "that is
		// not a local path" would be technically true and useless; the operator
		// almost certainly mistyped an instance name.
		return locator{}, fmt.Errorf("no such instance %q (and no local file %q)", instance, operand)
	}
}

// instanceLocator resolves an operand for a verb whose operand can only name
// an instance.
//
// `ls` and `usage` have no local reading at all, so a bare "prod" is ambiguous
// with nothing — and both spell the colon as optional in their own usage
// lines (`<instance>[:<prefix>]`, `<instance>`). parseLocator alone cannot
// accept that form, because an operand with no colon is a local path by
// construction, which would leave both commands rejecting the invocation they
// document.
func instanceLocator(dir config.Dir, verb, operand string) (locator, error) {
	if !strings.ContainsAny(operand, `:/\`) {
		exists, err := dir.InstanceExists(operand)
		if err != nil {
			return locator{}, err
		}
		if !exists {
			return locator{}, fmt.Errorf("no such instance %q", operand)
		}
		return locator{Remote: true, Instance: operand}, nil
	}
	loc, err := parseLocator(dir, operand)
	if err != nil {
		return locator{}, err
	}
	if !loc.Remote {
		return locator{}, usagef("%s takes an instance, not a local path: %q", verb, operand)
	}
	return loc, nil
}

// storageTokenSource resolves a role source into the token source a
// storage session is opened with (ADR 0024 M3b.10).
type storageTokenSource func(src roleSource) (datasphere.TokenSource, error)

// storageTokensDefault is what every storage open resolves its role source
// with: resolveStorageTokens. A package seam for the reason providerOpener
// is one: only the real resolver may parse a fixture's key, which
// kube.TokenSourceFor refuses, so the package's tests refuse it
// (refusingdefaults_test.go) and a test that opens storage sets a stand-in.
var storageTokensDefault storageTokenSource = resolveStorageTokens

// resolveStorageTokens is the role source resolved (roleSource.tokens): on
// the Google-made-key route a key's token source, on the certificate route
// the federated writer's, each for the source's scopes. A refusal returns a
// nil interface, never a nil *kube.RoleTokens inside a non-nil one.
func resolveStorageTokens(src roleSource) (datasphere.TokenSource, error) {
	rt, err := src.tokens()
	if err != nil {
		return nil, err
	}
	return rt, nil
}

// storageRecord is the instance's record as a storage or secret command
// loads it (ADR 0024 M3b.10): loaded, in storage.Open's and the secret
// commands' words; its identity checked (checkRecordIdentity); and its name
// the one given (recordNamed), since a role source opens the files of the
// name the record holds (meta.Name) while the command was given its own.
// Nothing of Google is read.
func storageRecord(dir config.Dir, instance string) (*config.InstanceMetadata, error) {
	meta, err := dir.LoadInstanceMetadata(instance)
	if err != nil {
		return nil, fmt.Errorf("load instance %q: %w", instance, err)
	}
	if err := checkRecordIdentity(instance, meta); err != nil {
		return nil, err
	}
	if err := recordNamed(meta, instance); err != nil {
		return nil, err
	}
	return meta, nil
}

// storageOptions is opt with the session's place and identity filled in:
// the config directory, the instance the record names, the token source src
// resolves to (storageTokensDefault), and the role, the writer's for
// sourceWriter and the reads' for every other kind. A refusal of the
// resolution is returned as it is.
func storageOptions(env *Env, meta *config.InstanceMetadata, src roleSource, opt storage.Options) (storage.Options, error) {
	ts, err := storageTokensDefault(src)
	if err != nil {
		return storage.Options{}, err
	}
	opt.Dir, opt.Instance, opt.Tokens = env.ConfigDir, meta.Name, ts
	opt.Role = storage.RoleRead
	if src.Kind() == sourceWriter {
		opt.Role = storage.RoleWriter
	}
	return opt, nil
}

// openStorageAs opens meta's storage as src (storageOptions, then
// storage.Open) and says what the open brought into existence
// (reportSession). An open that created this machine's keyring or the
// bucket and then failed (storage.CreatedThenFailedError, the operator's
// decision D9) says what it created as a successful one does, then
// returns the failure itself, not the wrapper, so its words, kind and exit
// code are the failure's own.
func openStorageAs(ctx context.Context, env *Env, meta *config.InstanceMetadata, src roleSource, opt storage.Options) (*storage.Session, error) {
	opt, err := storageOptions(env, meta, src, opt)
	if err != nil {
		return nil, err
	}
	session, err := storage.Open(ctx, opt)
	if failed, ok := errors.AsType[*storage.CreatedThenFailedError](err); ok {
		reportSession(env, &storage.Session{
			Instance: failed.Instance, Bucket: failed.Bucket, Location: failed.Location,
			KeyringMinted: failed.KeyringMinted, BucketCreated: failed.BucketCreated, Notices: failed.Notices,
		})
		return nil, failed.Err
	}
	if err != nil {
		return nil, err
	}
	reportSession(env, session)
	return session, nil
}

// The pure reads' texts where no reader may read the bucket (ADR 0024
// M3b.11, E1). msgReadWithYes follows the reader's own refusal where this
// machine opens the writer (googleWriterRefused passes the record), and
// names the run that reads past it: its value is the instance.
// msgReaderMayNotRead is the refusal of a reader readerMayRead says may not
// read the bucket that openRole and the record's resource did not refuse,
// which only a role credential cached in this process can be: the instance
// and the state.
const (
	msgReadWithYes      = ", or run it with --yes, which reads the bucket as instance %q's writer"
	msgReaderMayNotRead = "instance %q's reader may not read its storage bucket (%s)"
)

// bucketReadable is "" when meta's reader may read its bucket, and
// otherwise the state to show (readerMayRead, ADR 0024 M3b.11), told from
// the record and by stats alone; an error telling it is returned as it is.
func bucketReadable(env *Env, meta *config.InstanceMetadata) (string, error) {
	return readerMayRead(env.ConfigDir, meta, resourceBucket)
}

// shownState is a reader's state as a refusal or a question shows it: its
// underscores as spaces, as the plans' reader gates show it.
func shownState(state string) string { return strings.ReplaceAll(state, "_", " ") }

// openStorageRead opens meta's storage for a read made before any consent
// (ADR 0024 M3b.10, M3b.11): as the instance's reader where it may read the
// bucket (bucketReadable, storageReadSource); otherwise, under yes, as the
// writer, with --yes's consent and no mint (E1); otherwise refused, in the
// reader's own refusal (readerReadRefused), before anything is read.
func openStorageRead(ctx context.Context, env *Env, meta *config.InstanceMetadata, withoutKeyring, yes bool) (*storage.Session, error) {
	opt := storage.Options{WithoutKeyring: withoutKeyring}
	state, err := bucketReadable(env, meta)
	if err != nil {
		return nil, err
	}
	if state == "" {
		src, err := storageReadSource(env.ConfigDir, meta)
		if err != nil {
			return nil, err
		}
		return openStorageAs(ctx, env, meta, src, opt)
	}
	if yes {
		return openStorageWriter(ctx, env, meta, writerConsent(consentYes, true), opt)
	}
	return nil, readerReadRefused(env, meta, state)
}

// readerReadRefused is a pure read's refusal where its reader may not read
// the bucket (ADR 0024 M3b.11, E1), kind credential_missing: the reader's
// own refusal (storageReadSource, whose words are openRole's or the
// resource's), then msgReadWithYes where this machine opens the writer, so
// a machine that cannot is offered no --yes it would refuse, then that
// nothing was sent. Its sentinels are the reader refusal's.
func readerReadRefused(env *Env, meta *config.InstanceMetadata, state string) error {
	_, err := storageReadSource(env.ConfigDir, meta)
	if err == nil {
		err = refuse(errCredentialMissing, msgReaderMayNotRead, meta.Name, shownState(state))
	}
	clause := ""
	if googleWriterRefused(meta.Name, meta) == nil {
		clause = fmt.Sprintf(msgReadWithYes, meta.Name)
	}
	return refuse(err, "%s%s%s", err.Error(), clause, nothingSent)
}

// msgReaderReadFailed follows the refusal of a delete whose reader, which
// the record shows may read the bucket, failed to read it (ADR 0024 M3b.11,
// E2): the instance twice. Nothing was deleted, and no writer was opened.
const msgReaderReadFailed = "; run 'farcast reader grant %s' again if its grant was lost, or run it with --yes, which reads the bucket as instance %q's writer"

// readerReadFailed is err, a failure of a delete's open as the reader (its
// source, its token source, or the session's open, Validate among it), with
// msgReaderReadFailed after it, its chain and so its kind kept; a bucket
// that is gone and a keyring that is not on this machine are returned as
// they are, since neither a grant nor --yes changes them.
func readerReadFailed(meta *config.InstanceMetadata, err error) error {
	if errors.Is(err, datasphere.ErrBucketNotFound) {
		return err
	}
	if _, ok := errors.AsType[*storage.KeyringNotHereError](err); ok {
		return err
	}
	return fmt.Errorf("%w"+msgReaderReadFailed, err, meta.Name, meta.Name)
}

// readerListingFailed is err, a failure of a delete's listing or check as
// the reader, with msgReaderReadFailed after it where the cloud refused the
// reader (datasphere.ErrPermissionDenied), its chain kept; any other
// failure, an object whose header does not read among them, is returned as
// it is, since neither a grant nor --yes changes it.
func readerListingFailed(meta *config.InstanceMetadata, err error) error {
	if !errors.Is(err, datasphere.ErrPermissionDenied) {
		return err
	}
	return readerReadFailed(meta, err)
}

// The deletes' texts where no reader may read the bucket (ADR 0024 M3b.11,
// E2). msgReadAsWriterQuestion is storage rm's and storage key rekey's
// first question in a terminal: the instance, the reader's state and the
// command. msgDeleteNeedsAnswer refuses the same run with no terminal and no
// --yes, before anything is read: the instance and the state.
// msgDryRunNeedsReader refuses rekey --dry-run, which never opens the
// writer: the instance, the state and the remedy.
const (
	msgReadAsWriterQuestion = "Instance %q's reader may not read its bucket (%s), so the bucket is read as the instance's writer. " +
		"Read it now and list what this %s would change"
	msgDeleteNeedsAnswer = "refusing to read instance %q's bucket as its writer without an answer: its reader may not read it (%s); " +
		"pass --yes, or run it in a terminal"
	msgDryRunNeedsReader = "'farcast storage key rekey --dry-run' reads instance %q's bucket as its reader and never opens the writer, " +
		"and that reader may not read it (%s)"
)

// readerStateRemedy is what the operator does about a reader in state, as
// bucketReadable gives it: readerRemedy's steps for a state readerStateOf
// names, grantRemedy for a verified reader not granted the bucket, and ""
// for a reader refused on its route, which every step of 'farcast reader'
// refuses too.
func readerStateRemedy(state string, meta *config.InstanceMetadata) string {
	switch {
	case state == readerNone, state == readerKeyMissing, state == readerNotUploaded, state == readerNotGranted:
		return readerRemedy(state, meta)
	case strings.HasPrefix(state, stateGrantedNotOn):
		return grantRemedy(meta)
	}
	return ""
}

// dryRunNeedsReader is rekey --dry-run's refusal with no usable reader
// (msgDryRunNeedsReader), kind credential_missing, with the remedy after it
// where there is one.
func dryRunNeedsReader(meta *config.InstanceMetadata, state string) error {
	msg := fmt.Sprintf(msgDryRunNeedsReader, meta.Name, shownState(state))
	if remedy := readerStateRemedy(state, meta); remedy != "" {
		msg += "; " + remedy
	}
	return refuse(errCredentialMissing, "%s", msg)
}

// openStorageWriter opens meta's storage as its writer, with the command's
// consent c (storageWriterSource); opt carries Mint and WithoutKeyring
// alone. A mint on a record a release left at status deleting is refused
// first, before anything is opened (releasingRefused, ADR 0024 M3b.13, fix
// round 1): every command that mints refuses that record when it loads it,
// and this refuses a later caller that does not. Then, at the point of
// creation, the mint checks the record on disk (fix round 2, the
// operator's decision of 2026-12-18, "Re-check on disk"), before the
// writer's source is built or its token source resolved: a record that no
// longer loads is refused as loadRecord refuses it, not_found when it is
// gone, and one at status deleting by releasingRefused, so a command whose
// record a release marked, or removed, after the command loaded it, its
// question waiting, is refused with nothing opened. storage.Open checks the
// record it reads once more (storage.ErrReleasing), which is told here in
// releasingRefused's words, kind internal. An open with no mint, release's
// bucket delete among them, is not refused.
func openStorageWriter(ctx context.Context, env *Env, meta *config.InstanceMetadata, c roleConsent, opt storage.Options) (*storage.Session, error) {
	if opt.Mint && meta != nil {
		if err := releasingRefused(meta.Name, meta); err != nil {
			return nil, err
		}
		onDisk, err := loadRecord(env.ConfigDir, meta.Name)
		if err != nil {
			return nil, err
		}
		if err := releasingRefused(meta.Name, onDisk); err != nil {
			return nil, err
		}
	}
	src, err := storageWriterSource(env.ConfigDir, meta, c)
	if err != nil {
		return nil, err
	}
	session, err := openStorageAs(ctx, env, meta, src, opt)
	if errors.Is(err, storage.ErrReleasing) {
		return nil, fmt.Errorf(msgReleaseUnfinished, meta.Name, meta.Name)
	}
	return session, err
}

// noteCreatedBucket tells the operator, after a writer's session that
// created the instance's bucket (an upload's, or secret set's), that the
// instance's verified reader is not yet granted it (noteReaderBucketGrant,
// ADR 0024 M3b.11, E3), judged on meta with the bucket the session created.
// A session that created nothing says nothing.
func noteCreatedBucket(env *Env, meta *config.InstanceMetadata, session *storage.Session) {
	if session == nil || !session.BucketCreated {
		return
	}
	created := *meta
	// Made by the session, so created, whatever meta held before it. The
	// stamp is the mint's to record; this copy is never saved.
	created.Storage = &config.Storage{Bucket: session.Bucket, Location: session.Location, CreatedAt: time.Now().UTC()}
	noteReaderBucketGrant(env, &created)
}

// warnKeyLoss prints the mandated key-loss sentence on a line of its own. The
// constant starts lowercase and is pinned verbatim by the spec, so it is never
// appended to another sentence: the walk found it run on mid-line at three
// sites, where it read as part of whatever came before.
func warnKeyLoss(w io.Writer) {
	fprintf(w, "WARNING: %s\n", datasphere.KeyLossWarning)
}

// reportSession says, exactly once, what an Open brought into existence. The
// key-loss warning is emitted verbatim and in every output mode, because the
// one moment an operator will act on it is the moment the file appears.
func reportSession(env *Env, session *storage.Session) {
	if session.KeyringMinted {
		fprintf(env.Err, "Created the storage keyring for %q at %s (mode 0600).\n",
			session.Instance, env.ConfigDir.InstanceKeyringPath(session.Instance))
		warnKeyLoss(env.Err)
		fprintf(env.Err, "Back it up the way you back up the instance's CA key: copy %s offline.\n",
			env.ConfigDir.InstancePath(session.Instance))
	}
	if session.BucketCreated {
		fprintf(env.Err, "Created storage bucket %s in %s.\n", session.Bucket, session.Location)
		// Cost is surfaced, never gated: gating cents trains an operator to
		// click through the gates that gu ard real money.
		fprintf(env.Err, "  $0.00 until data is written, then Standard single-region storage per GiB-month plus operations.\n")
		fprintf(env.Err, "  Soft delete is disabled by design: deletes are immediate and final.\n")
	}
	for _, notice := range session.Notices {
		fprintf(env.Err, "Warning: %s\n", notice)
	}
}

// ---------------------------------------------------------------- ls

type storageLsCommand struct {
	long      bool
	tokens    bool
	explain   bool
	assumeYes bool
}

func (*storageLsCommand) Name() string     { return "ls" }
func (*storageLsCommand) Synopsis() string { return "List the objects under a prefix" }

func (*storageLsCommand) Usage() string {
	return strings.TrimSpace(`
Usage: farcast storage ls <instance>[:<prefix>] [flags]

List the logical keys stored under a prefix, sorted. Under an application's
prefix it lists that application's key space alone: an object the instance's
own key space holds there, written before the application's scope existed, is
listed from a prefix above the application's, and storage rm -r and storage
cp -r of the prefix take it too.

Flags:
  -l, --long     Show stored size and age alongside each key
      --tokens   Also show the opaque name each key is stored under
      --explain  Report which key spaces were consulted and what was queried
  -y, --yes      Read as the instance's writer where its reader may not read the bucket

--explain answers the question an empty listing cannot: what did this actually
ask the provider for? An instance's storage is several key spaces — the
operator's own, and one per application scope — and a keyring that does not
address the data written under a prefix produces exactly the same empty output
as a prefix that holds nothing. Printing the queried prefix and the raw object
count under it separates the two.

--tokens is the transparency surface: hold the stored name next to the logical
one and see for yourself that the cloud holds neither the name nor the data.

` + storageReadUsage)
}

// storageReadUsage is the paragraph of each storage and secret read's Usage
// that says who it reads as (ADR 0024 M3b.10, M3b.11): storage ls, storage
// usage and secret ls.
const storageReadUsage = `It reads the bucket as the instance's reader, once 'farcast reader grant' has
verified it and granted it the bucket: reader.key on the uploaded-key route,
and on the certificate route this machine's reader certificate, exchanged at
Google's STS, which may renew its leaf in this machine's identity store.
Where no reader may read the bucket it is refused, naming what remains; with
--yes it reads as the instance's writer instead: the installer's key in
credentials.yaml on the Google-made-key route, this machine's writer
certificate on the certificate route.`

// readYesUsage is the --yes flag's line of the pure reads that take it (ADR
// 0024 M3b.11, E1): storage ls, storage usage and secret ls.
const readYesUsage = "read as the instance's writer where its reader may not read the bucket"

func (c *storageLsCommand) SetFlags(fs *flag.FlagSet) {
	fs.BoolVar(&c.long, "long", false, "show size and age")
	fs.BoolVar(&c.long, "l", false, "show size and age")
	fs.BoolVar(&c.tokens, "tokens", false, "also show the opaque stored name")
	fs.BoolVar(&c.explain, "explain", false, "report which key spaces were consulted and what was queried")
	fs.BoolVar(&c.assumeYes, "yes", false, readYesUsage)
	fs.BoolVar(&c.assumeYes, "y", false, readYesUsage)
}

func (c *storageLsCommand) Run(ctx context.Context, env *Env, args []string) error {
	if len(args) != 1 {
		return usagef("storage ls takes one <instance>[:<prefix>] argument")
	}
	loc, err := instanceLocator(env.ConfigDir, "storage ls", args[0])
	if err != nil {
		return err
	}
	meta, err := storageRecord(env.ConfigDir, loc.Instance)
	if err != nil {
		return err
	}
	session, err := openStorageRead(ctx, env, meta, false, c.assumeYes)
	if err != nil {
		return err
	}

	// A listing spans every key space that can hold the prefix
	// (listAcrossScopes, spaceCanHold): each scope whose prefix and the
	// listed one overlap, and the operator's own unless the listed prefix
	// starts with a scope's. So under an application's prefix the operator's
	// own is not listed, and an object it wrote there before the scope
	// existed is listed only from a prefix above the scope's. It spans more
	// than one because an instance's storage is not a single key space once
	// applications have written to it. Consulting only the master keyring
	// would silently omit everything an application ever wrote, while still
	// billing for it, and would report those objects as integrity failures
	// rather than as somebody else's key space.
	entries, reports, listErr := listAcrossScopes(ctx, session, loc.Key)
	if c.explain {
		explainSpaces(env, loc.Key, reports)
	}
	if listErr != nil {
		// Names that did resolve are still reported: hiding them would turn one
		// unreadable object into an unusable listing. The warning names each
		// object as the bucket's listing does, so it prints as rekey's does:
		// nothing in it acts on the terminal (output.ErrorText).
		fprintf(env.Err, "Warning: %s\n", output.ErrorText(listErr.Error()))
	}
	out := make([]storageObject, 0, len(entries))
	var total int64
	for _, e := range entries {
		total += e.Size
		item := storageObject{Key: e.Key, StoredBytes: e.Size}
		if !e.Created.IsZero() {
			item.Created = e.Created.UTC().Format(time.RFC3339)
		}
		if c.tokens {
			item.StoredName = e.Stored
		}
		out = append(out, item)
	}
	return env.Printer.Print(storageLsResult{
		Instance: loc.Instance, Bucket: session.Bucket, Prefix: loc.Key,
		Objects: out, Count: len(out), StoredBytes: total,
		long: c.long, tokens: c.tokens,
	})
}

type storageObject struct {
	Key         string `json:"key"`
	StoredBytes int64  `json:"stored_bytes"`
	Created     string `json:"created,omitempty"`
	StoredName  string `json:"stored_name,omitempty"`
}

type storageLsResult struct {
	Instance    string          `json:"instance"`
	Bucket      string          `json:"bucket"`
	Prefix      string          `json:"prefix,omitempty"`
	Objects     []storageObject `json:"objects"`
	Count       int             `json:"count"`
	StoredBytes int64           `json:"stored_bytes"`

	long   bool
	tokens bool
}

// Human prints each key as the terminal shows it (terminalText), as rm's
// question and its missing lines do: an application in the instance
// writes keys, and a key's control bytes would otherwise reach the
// operator's terminal raw. A stored name is hex, and the JSON form escapes
// a key as JSON does.
func (r storageLsResult) Human(w io.Writer) error {
	for _, o := range r.Objects {
		switch {
		case r.long && r.tokens:
			fprintf(w, "%10s  %-8s  %s\t%s\n", humanBytes(o.StoredBytes), age(o.Created), o.StoredName, terminalText(o.Key))
		case r.long:
			fprintf(w, "%10s  %-8s  %s\n", humanBytes(o.StoredBytes), age(o.Created), terminalText(o.Key))
		case r.tokens:
			fprintf(w, "%s\t%s\n", o.StoredName, terminalText(o.Key))
		default:
			fprintf(w, "%s\n", terminalText(o.Key))
		}
	}
	if r.Count > 0 {
		fprintf(w, "%d object(s), %s stored\n", r.Count, humanBytes(r.StoredBytes))
	}
	return nil
}

// age renders an RFC 3339 timestamp as an operator-scale age.
func age(stamp string) string {
	if stamp == "" {
		return "-"
	}
	t, err := time.Parse(time.RFC3339, stamp)
	if err != nil {
		return "-"
	}
	d := time.Since(t)
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}

// ---------------------------------------------------------------- usage

type storageUsageCommand struct{ assumeYes bool }

func (*storageUsageCommand) Name() string     { return "usage" }
func (*storageUsageCommand) Synopsis() string { return "Report what storage holds and what it costs" }

func (*storageUsageCommand) Usage() string {
	return strings.TrimSpace(`
Usage: farcast storage usage <instance> [-y]

Report what the instance's bucket physically holds and what it costs.

Flags:
  -y, --yes   Read as the instance's writer where its reader may not read the bucket

The count comes from the provider with no keyring involved, so this works even
for an operator who has lost keys.yaml — they can no longer read their data,
but they can still see what they are paying for and stop paying it.

Cost figures are estimates against a built-in price table and are prefixed ~;
the table's date is printed with them. Verify against the provider's own
pricing before relying on a number.

` + storageReadUsage)
}

func (c *storageUsageCommand) SetFlags(fs *flag.FlagSet) {
	fs.BoolVar(&c.assumeYes, "yes", false, readYesUsage)
	fs.BoolVar(&c.assumeYes, "y", false, readYesUsage)
}

func (c *storageUsageCommand) Run(ctx context.Context, env *Env, args []string) error {
	if len(args) != 1 {
		return usagef("storage usage takes one instance argument")
	}
	loc, err := instanceLocator(env.ConfigDir, "storage usage", args[0])
	if err != nil {
		return err
	}
	if loc.Key != "" {
		// Refused rather than ignored, and refused rather than implemented.
		// Scoping to a prefix means mapping stored names back to logical ones,
		// which needs the keyring — and usage's whole value to an operator who
		// has lost theirs is that it still works. A silently ignored operand
		// would be worse than either.
		return usagef("storage usage reports the whole bucket; it cannot scope to a prefix, because that would need the keyring and usage deliberately runs without one")
	}
	meta, err := storageRecord(env.ConfigDir, loc.Instance)
	if err != nil {
		return err
	}
	session, err := openStorageRead(ctx, env, meta, true, c.assumeYes)
	if err != nil {
		return err
	}
	usage, err := datasphere.BucketUsage(ctx, session.Provider, session.Bucket)
	if err != nil {
		return err
	}
	return env.Printer.Print(storageUsageResult{
		Instance: loc.Instance, Bucket: session.Bucket, Location: session.Location,
		Objects: usage.Objects, StoredBytes: usage.StoredBytes,
		Sizes:      usageSizeBands(usage.Sizes),
		MonthlyUSD: monthlyStorageUSD(usage.StoredBytes), PricesAsOf: priceTableAsOf,
		Oldest: stamp(usage.Oldest), Newest: stamp(usage.Newest),
	})
}

// The built-in price table. Estimates are only as good as this, so it carries
// its own date and every figure derived from it is marked as an estimate. A
// stale price presented as fact is worse than no price at all.
const (
	priceTableAsOf     = "2026-01-15"
	usdPerGiBMonth     = 0.020
	pricingReference   = "https://cloud.google.com/storage/pricing"
	bytesPerGiB        = 1 << 30
	monthlyUSDRounding = 10000
)

func monthlyStorageUSD(storedBytes int64) float64 {
	return float64(storedBytes) / bytesPerGiB * usdPerGiBMonth
}

func stamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

type storageUsageResult struct {
	Instance    string  `json:"instance"`
	Bucket      string  `json:"bucket"`
	Location    string  `json:"location,omitempty"`
	Objects     int64   `json:"objects"`
	StoredBytes int64   `json:"stored_bytes"`
	MonthlyUSD  float64 `json:"monthly_usd_estimate"`
	PricesAsOf  string  `json:"prices_as_of"`
	Oldest      string  `json:"oldest,omitempty"`
	Newest      string  `json:"newest,omitempty"`

	Sizes []usageSizeBand `json:"sizes,omitempty"`
}

func (r storageUsageResult) Human(w io.Writer) error {
	fprintf(w, "storage for %q — %s", r.Instance, r.Bucket)
	if r.Location != "" {
		fprintf(w, " (%s)", r.Location)
	}
	fprintln(w, "")
	fprintf(w, "  objects   %d\n", r.Objects)
	fprintf(w, "  stored    %s   ← what the provider bills\n", humanBytes(r.StoredBytes))
	if r.Oldest != "" {
		fprintf(w, "  written   %s … %s\n", r.Oldest, r.Newest)
	}
	fprintf(w, "  cost      ~$%.4f / month at $%.3f/GiB-month\n", r.MonthlyUSD, usdPerGiBMonth)
	fprintf(w, "  prices as of %s — verify against %s\n", r.PricesAsOf, pricingReference)
	if len(r.Sizes) > 0 {
		// The provider already sees every one of these sizes exactly, so
		// showing their shape gives nothing away — and it answers the question
		// an operator otherwise cannot ask: what does my storage look like from
		// the outside?
		fprintln(w, "\n  object sizes (what the provider can see)")
		widest := int64(0)
		for _, b := range r.Sizes {
			if b.Objects > widest {
				widest = b.Objects
			}
		}
		for _, b := range r.Sizes {
			bar := strings.Repeat("#", int((b.Objects*24+widest-1)/widest))
			fprintf(w, "    %-8s %6d  %s\n", b.Label, b.Objects, bar)
		}
	}
	return nil
}

// ---------------------------------------------------------------- rm

type storageRmCommand struct {
	recursive bool
	assumeYes bool
}

func (*storageRmCommand) Name() string     { return "rm" }
func (*storageRmCommand) Synopsis() string { return "Delete objects" }

func (*storageRmCommand) Usage() string {
	return strings.TrimSpace(`
Usage: farcast storage rm <instance>:<key>… [flags]

Delete stored objects. Deletes are immediate and final: soft delete is
disabled on the bucket by design, so there is no undelete window.

Flags:
  -r, --recursive   Treat the argument as a prefix and delete everything under it
  -y, --yes         Skip the confirmation (required when non-interactive and an object is found)

Every rm that finds an object asks, one key's too: it lists what goes and you
type the number of objects, or pass --yes. It reads each key in every key
space that can hold it, and with -r every object under each prefix, the
instance's own key space included, so an object written before an
application's scope existed is listed and deleted too. A key that holds no
object is named and skipped, and with nothing found rm says so and asks
nothing. Without -r each operand must be a whole key: one that is not, a
prefix ending in / among them, is refused before anything is read. With -r,
rm is refused before it asks if anything under a prefix cannot be listed.

With --yes it reads and deletes as the instance's writer, in one session.
Otherwise, before it asks it reads the bucket as the instance's reader, where
'farcast reader grant' has verified it and granted it the bucket; where no
reader may, the bucket is read as the writer only after a first question,
then listed and counted. A machine that cannot open the writer is refused
before anything is read. The deletes are made as the instance's writer only
after the answer, each in the key space that listed it, and nothing is
deleted if the storage keyring changed since the reader's listing.`)
}

func (c *storageRmCommand) SetFlags(fs *flag.FlagSet) {
	fs.BoolVar(&c.recursive, "recursive", false, "delete everything under a prefix")
	fs.BoolVar(&c.recursive, "r", false, "delete everything under a prefix")
	fs.BoolVar(&c.assumeYes, "yes", false, "skip the confirmation")
	fs.BoolVar(&c.assumeYes, "y", false, "skip the confirmation")
}

// msgRmKeyringChanged refuses an rm whose writer's keyring is not the one
// its read listed the targets with (ADR 0024 M3b.10, fix round 1,
// departure 22): nothing was deleted. Its value is the instance.
const msgRmKeyringChanged = "instance %q's storage keyring changed between the listing and the writer's open; " +
	"nothing was deleted; run the same 'farcast storage rm' again"

// rmKeyringChanged is msgRmKeyringChanged as the command answered in m
// refuses it, mapped as rekeyKeyringChanged maps rekey's: after a
// terminal's answer, whose question the listing answered, plan_changed;
// under --yes the message alone, internal.
func rmKeyringChanged(m consentMode, instance string) error {
	err := fmt.Errorf(msgRmKeyringChanged, instance)
	if m == consentAsk {
		return withKind(kindPlanChanged, err)
	}
	return err
}

// storage rm's refusals of its operands and of its listing (ADR 0024
// M3b.10, fix rounds 2 and 3).
const (
	// msgRmInvalidKey refuses a keyed rm's operand that datasphere would
	// refuse (datasphere.ValidateKey), before anything is read: the operand
	// with its instance, as the terminal shows it, and the rule.
	msgRmInvalidKey = "refusing to delete %s: %v; nothing was read or deleted"
	// msgRmPrefixWithoutR is msgRmInvalidKey for an operand ending in "/":
	// a prefix, given without -r.
	msgRmPrefixWithoutR = "refusing to delete %s: %v; nothing was read or deleted; to delete everything under a prefix, pass -r"
	// msgRmBucketWithoutR refuses a keyed rm of the whole bucket, the operand
	// <instance>: with no key, given without -r, before anything is read. Its
	// value is the operand, as the terminal shows it.
	msgRmBucketWithoutR = "refusing to delete all of %s without -r; nothing was read or deleted"
	// msgRmListingFailed refuses an rm -r whose listing failed in a way no
	// other key space resolved (unnamedOnly), before it asks: an object
	// under the prefix that no key space of this keyring names would be
	// passed over unsaid. Its values are the prefix whose listing failed,
	// with its instance, as the terminal shows it, and the listing's
	// failure, which it wraps.
	msgRmListingFailed = "rm -r of %s could not list every object under it, so nothing was asked or deleted: %w"
)

// rmInvalidKey is the usage error, exit 2, refusing a keyed rm's operand
// key on instance, which datasphere refused with err: msgRmBucketWithoutR
// for the whole bucket, the key "", whatever err says; msgRmPrefixWithoutR
// when the key ends in "/"; msgRmInvalidKey otherwise.
func rmInvalidKey(instance, key string, err error) error {
	if key == "" {
		return usagef(msgRmBucketWithoutR, terminalText(instance+":"))
	}
	msg := msgRmInvalidKey
	if strings.HasSuffix(key, "/") {
		msg = msgRmPrefixWithoutR
	}
	return usagef(msg, terminalText(instance+":"+key), err)
}

// rmListingFailed is msgRmListingFailed's wrap of listUnder's failure on
// instance, naming the prefix whose listing failed (*listingError). The
// failure keeps its kind, internal when it names none.
func rmListingFailed(instance string, err error) error {
	failed, ok := errors.AsType[*listingError](err)
	if !ok {
		// listUnder names the prefix of every failure it returns.
		return err
	}
	return fmt.Errorf(msgRmListingFailed, terminalText(instance+":"+failed.prefix), failed.err)
}

// Run deletes (ADR 0024 M3b.10, D3; M3b.11, E2). Without -r each operand
// must be a whole key, checked as every store checks one
// (datasphere.ValidateKey) before the record is loaded and before anything
// opens: the first that is not, a prefix ending in "/" among them, is
// refused as a usage error (rmInvalidKey; fix round 2, G2), and so is the
// whole bucket, the operand with no key, before datasphere is asked (fix
// round 3, H3). Then the record (storageRecord), and the writer this
// machine opens, from the record and by a stat alone (googleWriterRefused,
// writerKeyHere), before anything is read.
//
// With -r what it lists is every object under each prefix in every key
// space that can hold it, the instance's own included (listUnder), and
// anything under a prefix that cannot be listed refuses the rm before it
// asks (rmListingFailed); without, each key, given once, in every key space
// that can hold it exactly (rmExact), a key held in none named and skipped.
// With nothing found it says so, and asks nothing. Every rm that finds an
// object then asks, one key's too, for the number of objects listed.
//
// Who lists, in three paths (E2):
//   - --yes: one session, the writer's, with --yes's consent, lists and
//     deletes; no reader is opened.
//   - a reader that may read the bucket (bucketReadable): it lists before
//     any consent (openStorageRead), and a read that fails refuses the rm
//     (readerReadFailed, readerListingFailed), nothing deleted and no writer
//     opened; after the
//     typed count the writer is opened, its keyring must be the one the
//     reader listed with, byte for byte, or nothing is deleted (fix round
//     1, departure 22).
//   - no usable reader: with no terminal it is refused before anything is
//     read (msgDeleteNeedsAnswer); in a terminal a first question asks to
//     read the bucket as the writer (msgReadAsWriterQuestion), and only
//     after its yes the writer opens, lists, and the typed count is asked
//     over that listing, the deletes made in the same session.
//
// Each object is deleted through the writer's store of the key space that
// listed it, never routed by its key, which would send an object the
// instance's own key space wrote under an application's prefix to that
// application's scope.
func (c *storageRmCommand) Run(ctx context.Context, env *Env, args []string) error {
	if len(args) == 0 {
		return usagef("storage rm requires at least one <instance>:<key>")
	}
	instance, keys, err := remoteOperands(env.ConfigDir, args)
	if err != nil {
		return err
	}
	if !c.recursive {
		for _, key := range keys {
			if key == "" {
				return rmInvalidKey(instance, key, nil)
			}
			if err := datasphere.ValidateKey(key); err != nil {
				return rmInvalidKey(instance, key, err)
			}
		}
	}
	meta, err := storageRecord(env.ConfigDir, instance)
	if err != nil {
		return err
	}
	if err := googleWriterRefused(instance, meta); err != nil {
		return err
	}
	if err := writerKeyHere(env.ConfigDir, instance, meta); err != nil {
		return err
	}
	if c.assumeYes {
		session, err := openStorageWriter(ctx, env, meta, writerConsent(consentYes, true), storage.Options{})
		if err != nil {
			return err
		}
		targets, missing, err := c.targets(ctx, session, instance, keys)
		if err != nil {
			return err
		}
		return c.deleteListed(ctx, env, instance, session, targets, missing)
	}
	state, err := bucketReadable(env, meta)
	if err != nil {
		return err
	}
	if state != "" {
		return c.rmAsWriter(ctx, env, instance, meta, keys, state)
	}

	read, err := openStorageRead(ctx, env, meta, false, false)
	if err != nil {
		return readerReadFailed(meta, err)
	}
	targets, missing, err := c.targets(ctx, read, instance, keys)
	if err != nil {
		return readerListingFailed(meta, err)
	}
	if len(targets) == 0 {
		return env.Printer.Print(storageRmResult{Instance: instance, Bucket: read.Bucket, Missing: missing, Status: "nothing to delete"})
	}
	ok, err := c.confirm(isInteractive(env), env, newPrompter(env.In, env.Err), instance, targets, missing)
	if err != nil {
		return err
	}
	if !ok {
		fprintln(env.Err, "Aborted.")
		return nil
	}
	session, err := openStorageWriter(ctx, env, meta, writerConsent(consentAsk, true), storage.Options{})
	if err != nil {
		return err
	}
	// The listing, the question and the count were made over the read's
	// keyring. A scope minted or a key rotated since would change which
	// store holds what was listed, so the writer's must be that one.
	same, err := sameKeyring(read.Keyring, session.Keyring)
	if err != nil {
		return err
	}
	if !same {
		return rmKeyringChanged(consentAsk, instance)
	}
	return c.deleteListed(ctx, env, instance, session, targets, missing)
}

// rmAsWriter is rm with no reader that may read the bucket, and no --yes
// (ADR 0024 M3b.11, E2): with no terminal, msgDeleteNeedsAnswer, a usage
// error, before anything is read; in a terminal, msgReadAsWriterQuestion,
// "Aborted." on no; on yes the writer opens with that answer, lists, and the
// typed count is asked over its listing (confirm), with the same prompter,
// so the deletes are made in the session that listed them. Nothing found
// asks nothing more.
func (c *storageRmCommand) rmAsWriter(ctx context.Context, env *Env, instance string, meta *config.InstanceMetadata, keys []string, state string) error {
	interactive := isInteractive(env)
	if !interactive {
		return usagef(msgDeleteNeedsAnswer, instance, shownState(state))
	}
	p := newPrompter(env.In, env.Err)
	ok, err := p.yesNo(fmt.Sprintf(msgReadAsWriterQuestion, instance, shownState(state), "storage rm"))
	if err != nil {
		return err
	}
	if !ok {
		fprintln(env.Err, "Aborted.")
		return nil
	}
	session, err := openStorageWriter(ctx, env, meta, writerConsent(consentAsk, true), storage.Options{})
	if err != nil {
		return err
	}
	targets, missing, err := c.targets(ctx, session, instance, keys)
	if err != nil {
		return err
	}
	if len(targets) == 0 {
		return env.Printer.Print(storageRmResult{Instance: instance, Bucket: session.Bucket, Missing: missing, Status: "nothing to delete"})
	}
	ok, err = c.confirm(interactive, env, p, instance, targets, missing)
	if err != nil {
		return err
	}
	if !ok {
		fprintln(env.Err, "Aborted.")
		return nil
	}
	return c.deleteListed(ctx, env, instance, session, targets, missing)
}

// targets is what rm deletes, read through session: with -r every object
// under each prefix (listUnder), a listing that fails refusing the rm
// (rmListingFailed); without, each key in every key space that can hold it
// exactly (rmExact), and the keys held in none.
func (c *storageRmCommand) targets(ctx context.Context, session *storage.Session, instance string, keys []string) ([]spacedEntry, []string, error) {
	if c.recursive {
		targets, err := listUnder(ctx, session, keys)
		if err != nil {
			return nil, nil, rmListingFailed(instance, err)
		}
		return targets, nil, nil
	}
	return rmExact(ctx, session, keys)
}

// deleteListed deletes targets through session, the writer's, each through
// its store of the key space that listed it, and prints the result: with no
// targets, nothing to delete, and nothing asked or deleted. A key space the
// writer's keyring does not hold refuses before anything is deleted.
func (c *storageRmCommand) deleteListed(ctx context.Context, env *Env, instance string, session *storage.Session, targets []spacedEntry, missing []string) error {
	if len(targets) == 0 {
		return env.Printer.Print(storageRmResult{Instance: instance, Bucket: session.Bucket, Missing: missing, Status: "nothing to delete"})
	}
	byScope, err := storesByScope(session)
	if err != nil {
		return err
	}
	for _, t := range targets {
		if _, ok := byScope[t.Scope]; !ok {
			return fmt.Errorf("rm: the writer's keyring holds no key space %q, which the listing named; nothing was deleted", t.Scope)
		}
	}
	deleted := 0
	for _, t := range targets {
		if err := byScope[t.Scope].Delete(ctx, t.Key); err != nil {
			return fmt.Errorf("rm stopped at %q after %d deleted: %w; the deletes before it are final", t.Key, deleted, err)
		}
		deleted++
	}
	return env.Printer.Print(storageRmResult{
		Instance: instance, Bucket: session.Bucket, Deleted: deleted, Missing: missing, Status: "deleted",
	})
}

// confirm is rm's question, asked of every rm that finds an object, one
// key's too (Run asks nothing when it finds none), on p: --yes passes; with
// no terminal it is refused; otherwise it names each key in missing, which
// holds no object, in the result's words, then lists up to ten of targets
// and asks for their number. When targets span more than one key space
// each line names its space: a key held in the instance's own and in an
// application's scope is two objects, and the count is of objects. Each key
// and each scope's name is shown as the terminal shows it (terminalText):
// with -r the keys come from the bucket's listing, which an application in
// the instance can write, and the list is the writer's consent.
func (c *storageRmCommand) confirm(interactive bool, env *Env, p *prompter, instance string, targets []spacedEntry, missing []string) (bool, error) {
	if c.assumeYes {
		return true, nil
	}
	if !interactive {
		return false, usagef("refusing to delete %d object(s) without confirmation; pass --yes", len(targets))
	}
	for _, key := range missing {
		fprintln(env.Err, rmMissingLine(instance, key))
	}
	spans := false
	for _, t := range targets {
		if t.Scope != targets[0].Scope {
			spans = true
			break
		}
	}
	for i, t := range targets {
		if i == 10 {
			fprintf(env.Err, "  … and %d more\n", len(targets)-10)
			break
		}
		if spans {
			fprintf(env.Err, "  %s  %s\n", terminalText(t.Key), keySpaceLabel(t.Scope))
			continue
		}
		fprintf(env.Err, "  %s\n", terminalText(t.Key))
	}
	fprintln(env.Err, "Deletes are immediate and final — soft delete is disabled on this bucket by design,")
	fprintln(env.Err, "and stored data derives from nothing.")
	answer, err := p.consent(fmt.Sprintf("Type the number of objects to delete (%d)", len(targets)))
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(answer) == fmt.Sprint(len(targets)), nil
}

// keySpaceName names a key space, in rm's list and in a download's
// refusal of a key two key spaces hold: the instance's own for "",
// otherwise the scope, its name as the terminal shows it.
func keySpaceName(scope string) string {
	if scope == "" {
		return "the instance's own key space"
	}
	return "scope " + terminalText(scope)
}

// keySpaceLabel is keySpaceName as rm's list shows it, in parentheses.
func keySpaceLabel(scope string) string {
	return "(" + keySpaceName(scope) + ")"
}

// rmMissingLine is how rm names a key that holds no object in any key space
// that can hold it: in its question and in its result alike.
func rmMissingLine(instance, key string) string {
	return "no object at " + terminalText(instance+":"+key) + ", skipped"
}

type storageRmResult struct {
	Instance string   `json:"instance"`
	Bucket   string   `json:"bucket"`
	Deleted  int      `json:"deleted"`
	Missing  []string `json:"missing,omitempty"`
	Status   string   `json:"status"`
}

func (r storageRmResult) Human(w io.Writer) error {
	for _, key := range r.Missing {
		fprintln(w, rmMissingLine(r.Instance, key))
	}
	if r.Deleted == 0 {
		fprintln(w, "nothing to delete")
		return nil
	}
	fprintf(w, "✓ deleted %d object(s) — immediate and final\n", r.Deleted)
	return nil
}

// listUnder is every object under each prefix in every key space that can
// hold it, the instance's own whatever the prefix (listKeySpaces), each
// once by its key space and key, sorted by key and then by key space, the
// instance's own first: rm -r's targets, and what cp -r downloads. A
// listing failure that no other key space resolved (unnamedOnly) is
// returned as a *listingError naming its prefix, and each caller refuses on
// it before anything is asked, deleted or written, as a listing failure
// always refused rm -r.
func listUnder(ctx context.Context, session *storage.Session, prefixes []string) ([]spacedEntry, error) {
	type spaced struct{ scope, key string }
	seen := map[spaced]bool{}
	var out []spacedEntry
	for _, prefix := range prefixes {
		entries, err := listKeySpaces(ctx, session, prefix)
		if err != nil {
			return nil, &listingError{prefix: prefix, err: err}
		}
		for _, e := range entries {
			if k := (spaced{e.Scope, e.Key}); !seen[k] {
				seen[k] = true
				out = append(out, e)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Key != out[j].Key {
			return out[i].Key < out[j].Key
		}
		return out[i].Scope < out[j].Scope
	})
	return out, nil
}

// listingError is listUnder's failure to list one of its prefixes: the
// prefix, which rm -r's refusal names (rmListingFailed), and the failure.
// Its text is the failure's, and it unwraps to it, so a caller that names
// only its own operand (cp -r's download) reads the failure as it was.
type listingError struct {
	prefix string
	err    error
}

func (e *listingError) Error() string { return e.err.Error() }
func (e *listingError) Unwrap() error { return e.err }

// rmExact is a keyed rm's targets: each key once, in the order given, in
// every key space that holds it of those that can hold it exactly, the
// instance's own always and the scope whose prefix it is under; and the
// keys held in none, missing. The instance's own is asked too because an
// object it wrote under an application's prefix, before that application's
// scope existed, stays there under a name only it computes.
func rmExact(ctx context.Context, session *storage.Session, keys []string) ([]spacedEntry, []string, error) {
	spaces, err := session.KeySpaces()
	if err != nil {
		return nil, nil, err
	}
	seen := map[string]bool{}
	var targets []spacedEntry
	var missing []string
	for _, key := range keys {
		if seen[key] {
			continue
		}
		seen[key] = true
		found := false
		for _, space := range spaces {
			if space.Prefix != "" && !strings.HasPrefix(key, space.Prefix) {
				continue
			}
			held, err := objectExistsIn(ctx, session, space.Store, key)
			if err != nil {
				return nil, nil, err
			}
			if held {
				targets = append(targets, spacedEntry{Entry: datasphere.Entry{Key: key}, Scope: space.Scope})
				found = true
			}
		}
		if !found {
			missing = append(missing, key)
		}
	}
	return targets, missing, nil
}

// storesByScope is session's store of each key space by its scope's name,
// "" for the instance's own.
func storesByScope(session *storage.Session) (map[string]*datasphere.Store, error) {
	spaces, err := session.KeySpaces()
	if err != nil {
		return nil, err
	}
	byScope := make(map[string]*datasphere.Store, len(spaces))
	for _, space := range spaces {
		byScope[space.Scope] = space.Store
	}
	return byScope, nil
}

// remoteOperands requires every operand to be remote and on one instance.
func remoteOperands(dir config.Dir, args []string) (string, []string, error) {
	var instance string
	keys := make([]string, 0, len(args))
	for _, arg := range args {
		loc, err := parseLocator(dir, arg)
		if err != nil {
			return "", nil, err
		}
		if !loc.Remote {
			return "", nil, usagef("%q is not an <instance>:<key>", arg)
		}
		if instance == "" {
			instance = loc.Instance
		} else if instance != loc.Instance {
			return "", nil, usagef("all objects must be on one instance; got %q and %q", instance, loc.Instance)
		}
		keys = append(keys, loc.Key)
	}
	return instance, keys, nil
}

// ---------------------------------------------------------------- cp

type storageCpCommand struct {
	recursive    bool
	force        bool
	skipExisting bool
	// assumeYes is --yes, the writer's consent to an upload (ADR 0024
	// M3b.10, D1): the writes with no question.
	assumeYes bool
}

func (*storageCpCommand) Name() string     { return "cp" }
func (*storageCpCommand) Synopsis() string { return "Copy between local files and an instance" }

func (*storageCpCommand) Usage() string {
	return strings.TrimSpace(`
Usage: farcast storage cp <src> <dst> [flags]

Copy in either direction between local files and an instance's storage.
Exactly one of <src> and <dst> must be an <instance>:<key>.

  farcast storage cp ./q3.csv prod:app/reports/q3.csv
  farcast storage cp prod:app/reports/q3.csv ./q3.csv
  farcast storage cp -r ./exports prod:app/exports/

Flags:
  -r, --recursive       Copy a directory to a prefix, or a prefix to a directory
      --force           Replace an existing destination
      --skip-existing   Leave existing destinations alone
  -y, --yes             The writer's consent to an upload: skip the question, as a script does;
                        a download reads as the writer where the reader may not read the bucket

An upload writes to Google as the instance's writer, and only after its
consent: the question in a terminal, which names how many files and bytes
are uploaded and where, or --yes. With neither, an upload that has a file to
send is refused before anything is opened, and with --output json it never
asks, so such an upload needs --yes; an upload of an empty directory writes
nothing and needs neither. Nothing is opened before the yes: the instance's
bucket, created then if its record names none or it is missing, this
machine's keyring, created then if it holds none and the record names no
bucket that was created, and the check that a destination already exists all
come after it. On a machine that holds no keyring for an instance whose
bucket was created, an upload is refused before anything is opened, since a
keyring made here would hide every object the bucket already holds: copy the
instance's keyring here first with 'farcast storage key import'. The writer
is the installer's key in credentials.yaml on an instance installed with a
Google-made key, and, on the certificate route, this machine's writer
certificate, exchanged only after the yes. A download needs no consent: it
reads the bucket as the instance's reader, once 'farcast reader grant' has
verified it and granted it the bucket: reader.key on the uploaded-key route,
and on the certificate route this machine's reader certificate, exchanged at
Google's STS, which may renew its leaf in this machine's identity store.
Where no reader may read the bucket a download is refused, naming what
remains; with --yes it reads as the instance's writer instead: the
installer's key in credentials.yaml on the Google-made-key route, this
machine's writer certificate on the certificate route.

cp never overwrites silently, in either direction: the remote side has no
undelete, and the local side is somebody's file. Objects stream, so size is
not a consideration. An object whose download fails leaves its target as it
was: each object is staged beside its target and renamed only once its last
byte authenticates. The objects downloaded before it stay, and so does a
directory made on the way to a target.`)
}

func (c *storageCpCommand) SetFlags(fs *flag.FlagSet) {
	fs.BoolVar(&c.recursive, "recursive", false, "copy a directory or prefix")
	fs.BoolVar(&c.recursive, "r", false, "copy a directory or prefix")
	fs.BoolVar(&c.force, "force", false, "replace an existing destination")
	fs.BoolVar(&c.skipExisting, "skip-existing", false, "leave existing destinations alone")
	fs.BoolVar(&c.assumeYes, "yes", false, writerYesUsage)
	fs.BoolVar(&c.assumeYes, "y", false, writerYesUsage)
}

func (c *storageCpCommand) Run(ctx context.Context, env *Env, args []string) error {
	if len(args) != 2 {
		return usagef("storage cp takes a source and a destination")
	}
	if c.force && c.skipExisting {
		return usagef("--force and --skip-existing ask for opposite things")
	}
	src, err := parseLocator(env.ConfigDir, args[0])
	if err != nil {
		return err
	}
	dst, err := parseLocator(env.ConfigDir, args[1])
	if err != nil {
		return err
	}
	switch {
	case src.Remote && dst.Remote:
		return usagef("copying between two instances is not supported; copy out and back in")
	case !src.Remote && !dst.Remote:
		return usagef("neither %q nor %q names an instance; use <instance>:<key> for the remote side", args[0], args[1])
	case !src.Remote:
		return c.upload(ctx, env, src, dst)
	default:
		return c.download(ctx, env, src, dst)
	}
}

// storage cp's upload texts (ADR 0024 M3b.10, D1, and fix round 3).
const (
	// msgStorageCpYes is the refusal of an upload with no terminal and no
	// --yes.
	msgStorageCpYes = "'farcast storage cp' needs a terminal to confirm an upload, or --yes"
	// msgStorageCpQuestion is the question: what is uploaded
	// (uploadSummary), where to, and the instance. The writer opens with a
	// mint, so its bucket is ensured on every upload, and the adapter
	// recreates a recorded bucket that is missing at Google, billable,
	// without reporting it: the question says so.
	msgStorageCpQuestion = "Upload %s to %s, as instance %q's writer? Before the first upload its storage bucket is ensured, " +
		"and created if its record names none or it is missing at Google, and this machine's keyring is created if it holds none."
	// msgForceReplacesObject follows the question under --force: the
	// existence check comes after the yes, so the question is the one
	// place the operator is told what --force may destroy.
	msgForceReplacesObject = " With --force, a destination that already exists is replaced, and what it held cannot be recovered: " +
		"soft delete is disabled on the bucket."
	// msgUploadHeldElsewhere refuses an upload of a key the instance's own key
	// space alone holds under an application's prefix, written before the
	// application's scope existed, before anything is written: the upload
	// writes the scope's key space, so it would leave a second copy, which
	// --force cannot replace and which a download then refuses. Its values are
	// the key with its instance, as the terminal shows it, the key space
	// holding it, the key space the upload writes (keySpaceName), and the
	// command that removes it (rmRemedy).
	msgUploadHeldElsewhere = "refusing to upload to %s: %s holds it already, and this upload would write a second copy in %s, which --force would not replace; nothing was uploaded. Download it if it is wanted, then remove it with %s"
	// msgUploadHeldTwice refuses an upload of a key that both the instance's
	// own key space and the application's scope hold, before anything is
	// written, --force or not. That state arises when an application writes a
	// key the instance's own key space held under its prefix. The upload would
	// write only the scope's copy, the state still blocks a download of the key
	// (msgDownloadHeldTwice), and a keyed rm ends it only by deleting both
	// copies. Its values are the key with its instance, as the terminal shows
	// it, then the two key spaces (keySpaceName), the instance's own first,
	// then the scope's again.
	msgUploadHeldTwice = "refusing to upload to %s: %s and %s both hold it already, and an upload writes only %s's copy; nothing was uploaded. Neither copy can be downloaded or removed apart: storage rm of the key deletes both"
	// msgRmRemedyUntypable is the remedy for a key that does not print as
	// itself: a shell line cannot carry it as the terminal shows it, so
	// the command is named without it, as confirmLine names no argument
	// it cannot print.
	msgRmRemedyUntypable = "farcast storage rm; its key holds a character a shell line cannot show as it is"
	// msgUploadToTheBucket refuses an upload of one file to the operand
	// <instance>: with no key, after the record, its route and the plan
	// (upload's order), and before the question and before anything opens:
	// one file is one object, and its key is named after the colon (fix
	// rounds 4 and 5). Its value is the operand, <instance>:, as the
	// terminal shows it.
	msgUploadToTheBucket = "refusing to upload a file to %s without a key; a file is one object, so name its key after the colon; nothing was opened"
	// msgUploadNoKeyring refuses an upload, before its question and before
	// anything opens, on a machine that holds no storage keyring for an
	// instance whose recorded bucket was created (ADR 0024 M3b.10, the
	// operator's decision D8): a keyring made here would hide every object
	// the bucket already holds, so the instance's keyring is copied here
	// instead. Its value is the instance. It is a plain error, as
	// msgSecretSetNoKeyring is.
	msgUploadNoKeyring = "this machine holds no storage keyring for instance %q, whose storage bucket was created, so nothing was uploaded; " +
		"copy the instance's keyring here with 'farcast storage key import': a keyring made here would hide every object the bucket already holds"
)

// upload's order (ADR 0024 M3b.10, D1), each step before anything the next
// one does: the record, its identity and its name (storageRecord); a record
// a release left at status deleting, refused from the record alone, in
// every mode (releasingRefused, ADR 0024 M3b.13, fix round 1); the
// writer's route, from the record alone (googleWriterRefused); the local
// files to upload (uploadPlan), which reads nothing of the instance and
// refuses what it cannot size as it is streamed; each planned key, the key
// "" of one file to the whole bucket refused first (msgUploadToTheBucket,
// fix round 4), then checked as every store checks it
// (datasphere.ValidateKey), so no one is asked to approve a write a store
// would refuse (fix round 1, departure 24); with nothing to upload, the
// result, with nothing opened and nothing asked; this machine's keyring, by
// a stat, refused in msgUploadNoKeyring's words when it holds none and the
// record's bucket was created; with no terminal and no --yes, the usage
// refusal; the writer's key, by a stat (writerKeyHere); the question; and
// only after the yes, or under --yes, the writer, whose open first mints
// this machine's keyring if it holds none and the record names no bucket
// that was created, before anything is sent (D9), then mints and records a
// bucket the record names none of and ensures the bucket, and, failing
// after it created either, says what it created (openStorageAs); then,
// before the first write, whether the instance's own key space holds a
// planned key under an application's prefix, and, for a key it holds,
// whether the application's scope holds it too (uploadHeldElsewhere, fix
// rounds 3 and 4), each refused, held by both in msgUploadHeldTwice's words
// and by the own space alone in msgUploadHeldElsewhere's, or under
// --skip-existing skipped; and then, for each file, the check that its
// destination exists, the open of the file the plan sized, and the write,
// whose bytes the result counts.
func (c *storageCpCommand) upload(ctx context.Context, env *Env, src, dst locator) error {
	meta, err := storageRecord(env.ConfigDir, dst.Instance)
	if err != nil {
		return err
	}
	if err := releasingRefused(dst.Instance, meta); err != nil {
		return err
	}
	if err := googleWriterRefused(dst.Instance, meta); err != nil {
		return err
	}
	plan, err := uploadPlan(src.Path, dst.Key, c.recursive)
	if err != nil {
		return err
	}
	for _, item := range plan {
		if item.key == "" {
			return usagef(msgUploadToTheBucket, terminalText(dst.Instance+":"))
		}
		if err := datasphere.ValidateKey(item.key); err != nil {
			return usagef(msgUploadInvalidKey, terminalText(dst.Instance+":"+item.key), err)
		}
	}
	if len(plan) == 0 {
		// Nothing is written, so nothing needs the writer or its consent:
		// the bucket named is the record's, "" when it names none.
		bucket := ""
		if meta.Storage != nil {
			bucket = meta.Storage.Bucket
		}
		return env.Printer.Print(storageCpResult{Direction: "upload", Instance: dst.Instance, Bucket: bucket, Status: "copied"})
	}
	// The operator's decision D8: with no keyring here for a bucket the
	// record names as created, the writer's open would refuse to mint one
	// (storage.KeyringNotHereError), so the upload is refused now, in every
	// mode, before anything is asked or opened.
	if meta.Storage != nil && meta.Storage.Bucket != "" && !meta.Storage.CreatedAt.IsZero() {
		held, err := instanceKeyringExists(env, dst.Instance)
		if err != nil {
			return err
		}
		if !held {
			return fmt.Errorf(msgUploadNoKeyring, dst.Instance)
		}
	}
	mode := consentYes
	if !c.assumeYes {
		if !isInteractive(env) {
			return usagef(msgStorageCpYes)
		}
		mode = consentAsk
	}
	if err := writerKeyHere(env.ConfigDir, dst.Instance, meta); err != nil {
		return err
	}
	if mode == consentAsk {
		question := fmt.Sprintf(msgStorageCpQuestion, uploadSummary(plan), terminalText(dst.Instance+":"+dst.Key), dst.Instance)
		if c.force {
			question += msgForceReplacesObject
		}
		ok, err := newPrompter(env.In, env.Err).yesNo(question)
		if err != nil {
			return err
		}
		if !ok {
			fprintln(env.Err, "Aborted.")
			return nil
		}
	}
	session, err := openStorageWriter(ctx, env, meta, writerConsent(mode, true), storage.Options{Mint: true})
	if err != nil {
		return err
	}
	noteCreatedBucket(env, meta, session)
	held, err := uploadHeldElsewhere(ctx, session, dst.Instance, plan, c.skipExisting)
	if err != nil {
		return err
	}
	copied, skipped := 0, 0
	var bytesCopied int64
	for _, item := range plan {
		if held[item.key] {
			skipped++
			continue
		}
		exists, err := objectExists(ctx, session, item.key)
		if err != nil {
			return err
		}
		if exists {
			switch {
			case c.skipExisting:
				skipped++
				continue
			case !c.force:
				return usagef("%s already exists; pass --force to replace it or --skip-existing to leave it", terminalText(dst.Instance+":"+item.key))
			}
		}
		file, err := os.Open(item.path)
		if err != nil {
			return typedPathError(err, item.name)
		}
		store, serr := session.StoreFor(item.key)
		if serr != nil {
			return serr
		}
		streamed := &uploadReader{file: file, name: item.name}
		err = store.WriteStream(ctx, item.key, streamed)
		_ = file.Close()
		if err != nil {
			return fmt.Errorf("upload %s: %w", item.name, err)
		}
		copied++
		bytesCopied += streamed.n
	}
	return env.Printer.Print(storageCpResult{
		Direction: "upload", Instance: dst.Instance, Bucket: session.Bucket,
		Objects: copied, Skipped: skipped, Bytes: bytesCopied, Status: "copied",
	})
}

// storage cp's download texts (ADR 0024 M3b.10, fix rounds 2 and 3).
const (
	// msgCpListingFailed refuses a recursive download whose listing failed
	// in a way no other key space resolved (unnamedOnly): an object under
	// the prefix that no key space of this keyring names would be left out
	// of the download unsaid. Its values are the operand with its instance,
	// as the terminal shows it, and the listing's failure, which it wraps.
	msgCpListingFailed = "cp -r of %s could not list every object under it, so nothing was downloaded: %w"
	// msgDownloadHeldTwice refuses a download of a key two key spaces hold:
	// the instance's own copy, written under an application's prefix before
	// its scope existed, and the scope's own. A download writes one file
	// per key, so one copy would be passed over unsaid. Its values are the
	// key with its instance, as the terminal shows it, and the two key
	// spaces (keySpaceName) in the listing's order, the instance's own
	// first.
	msgDownloadHeldTwice = "%s is held in two key spaces, %s and %s, and a download writes one file per key; nothing was downloaded"
	// msgDownloadInvalidKey refuses a download of one key that datasphere
	// would refuse (datasphere.ValidateKey), before anything is read: the
	// operand with its instance, as the terminal shows it, and the rule.
	msgDownloadInvalidKey = "refusing to download %s: %v; nothing was read"
	// msgDownloadPrefixWithoutR is msgDownloadInvalidKey for a key ending in
	// "/": a prefix, given without -r.
	msgDownloadPrefixWithoutR = "refusing to download %s: %v; nothing was read; to download everything under a prefix, pass -r"
	// msgDownloadOneTarget refuses a recursive download two of whose keys map
	// to one local path, `.` and `..` segments cleaned away, before anything
	// is written. Its values are the two keys with their instance, in the
	// listing's order, and the path, each as the terminal shows it.
	msgDownloadOneTarget = "%s and %s would both be written to %s, and a download writes one file per object; nothing was downloaded. Download one of the two on its own, to another path"
	// msgDownloadSameFile stops a download whose key maps to a local file the
	// same download already wrote or skipped: a file system that folds case
	// or normalizes names, or a link in the destination, a hard link or a
	// linked directory, makes two paths one file. Its values are the earlier
	// key and this one, with their instance, the path, as the terminal shows
	// them, and how many objects were downloaded before it.
	msgDownloadSameFile = "%s and %s are one file on this machine, %s, and a download writes one file per object; it stopped there, after %d object(s) were downloaded. Download one of the two on its own, to another path"
	// msgDownloadFileAndDirectory refuses a recursive download one of whose keys
	// maps to a local path that another key's local path lies under, before
	// anything is written: a local path cannot be a file and a directory at
	// once (notes/x with notes/x/y, or notes/x/y with notes/z/../x). Its values
	// are the key whose file would be at the path, the path, and the key that
	// needs it as a directory, each as the terminal shows it.
	msgDownloadFileAndDirectory = "%s would be written to %s, which %s needs as a directory, and a local path cannot be both; nothing was downloaded. Download one of the two on its own, to another path"
	// msgDownloadOntoADirectory stops a download whose key's local path is a
	// directory, or a link to one, whatever the flags: an object is downloaded
	// to a file, so it was never downloaded there. The directory may be the
	// operator's; one this download made where the file system folds case or
	// normalizes names (notes/X/a, then notes/x); or one it made through a
	// linked directory in the destination (notes -> other; notes/x/y, then
	// other/x). Its values are the key with its instance, the path, as the
	// terminal shows them, and how many objects were downloaded before it.
	msgDownloadOntoADirectory = "%s would be written to %s, which is a directory, and an object is downloaded to a file; it stopped there, after %d object(s) were downloaded. Download it on its own, to another path"
	// msgDownloadUnderAFile stops a download whose key's local path lies under
	// a file, whatever the flags: the directory the download stages the key in
	// could not be made, and walking up from it (fileOnTheWay) the first path
	// that exists is not a directory, so a local path would have to be a file
	// and a directory at once. The file may be the operator's; one this
	// download wrote where the file system folds case or normalizes names
	// (notes/B, then notes/b/c); or one it wrote through a linked directory in
	// the destination (z -> a; a/x, then z/x/y). Its values are the key with
	// its instance, the file's path as localDir spells it, as the terminal
	// shows them, and how many objects were downloaded before it.
	msgDownloadUnderAFile = "%s would be written under %s, which is a file, and a local path cannot be both; it stopped there, after %d object(s) were downloaded. Download it on its own, to another path"
	// msgDownloadClimbsATypedRoot is the warning on which a recursive download
	// skips a key whose path under the prefix, cleaned, still climbs (`../x`),
	// under a destination kept as typed (keptAsTyped): that destination is
	// not cleaned against the key, so the kernel would follow the climb from
	// what the destination resolves to, past a link in it, where the lexical
	// check may find the key inside. Its values are the key, quoted, and the
	// destination, as the terminal shows it.
	msgDownloadClimbsATypedRoot = "skipping %q: its path climbs out of %s, and from a destination named with '..' a climb is not followed"
	// msgDownloadMissingBeforeDotDot refuses a download, with -r or without,
	// to a destination kept as typed (keptAsTyped) whose path through its
	// last '..' (throughLastDotDot) is not an existing directory, before
	// anything is read: the download would make the missing directory, and
	// the '..' after it would climb back out, so what the download checks at
	// a target would not be what its rename replaces. Its values are the
	// destination and that path, each as the terminal shows it.
	msgDownloadMissingBeforeDotDot = "refusing to download to %s: %s does not exist, and a download makes no directory that a '..' after it climbs out of; nothing was read"
	// msgDownloadNoSuchDirectory refuses a download of one key to a
	// destination spelled as a directory, whose last element, split at every
	// separator (typedElems), is "" (a trailing separator) or "." (`/.` at
	// the end), that is not an existing directory, or a link to one, before
	// anything is read: that spelling names a directory, and without the
	// refusal the download would read the bucket, then make the directory
	// and fail to rename the object onto it, or stop at a file on the way
	// (fix rounds 5 and 6). Its value is the destination, as the terminal
	// shows it.
	msgDownloadNoSuchDirectory = "refusing to download to %s: a destination ending in a separator, alone or followed by '.', names a directory, and there is no directory there; nothing was read"
	// msgDownloadEmptyDestination refuses a download, with -r or without, to
	// an empty destination, before anything is read: an empty argument, which
	// an unset shell variable gives, names no place, and the working
	// directory it would be taken for may hold the operator's files, which
	// --force would replace (fix round 6). It takes no value.
	msgDownloadEmptyDestination = "refusing to download to an empty path; name the file or directory to download to, or . for the working directory; nothing was read"
	// msgDownloadBucketWithoutR refuses a download of the whole bucket, the
	// operand <instance>: with no key, given without -r, before anything is
	// read. Its value is the operand, as the terminal shows it.
	msgDownloadBucketWithoutR = "refusing to download all of %s without -r; nothing was read"
)

// downloadItem is one object a download reads: its key, and the store of
// the key space that holds it.
type downloadItem struct {
	key   string
	store *datasphere.Store
}

// download reads as the storage read, before any consent (ADR 0024 M3b.10,
// fix rounds 2 to 6). Its checks before the record come in this order,
// which fix round 6 pins. Without -r the whole bucket, the operand with no
// key, is refused (msgDownloadBucketWithoutR), and any other key is checked
// as every store checks it (datasphere.ValidateKey). Then, in either mode,
// an empty destination is refused (msgDownloadEmptyDestination): it names
// no place, and is never taken for the working directory. Then, in either
// mode, a destination kept as typed (keptAsTyped) that is not an existing
// directory through its last '..' is refused
// (msgDownloadMissingBeforeDotDot). Then, without -r, so is a destination
// spelled as a directory, its last element "" (a trailing separator) or
// "." (`/.` at the end), that is not an existing directory
// (msgDownloadNoSuchDirectory). Each is refused before the record is
// loaded and before anything opens. With -r it reads what rm -r lists
// (listUnder): every object under the prefix in every key space that can
// hold it, the instance's own whatever the prefix, each through the store
// of the key space that listed it, never routed by its key, which would
// send an object the instance's own key space wrote under an application's
// prefix to that application's scope. A listing failure no other key space
// resolved, a key two key spaces hold, two keys that map to one local
// path, and a key whose local path another key needs as a directory
// (oneTargetEach) each refuse the download before anything is written.
// Without -r it reads the key through the one key space that holds it
// (downloadStore). Each local target is localTarget's, and which rule
// makes it depends on the mode. With -r, the target is the destination
// joined with the key's path under the prefix. For a single key into an
// existing directory, the target is the destination joined with the key's
// last element (filepath.Base). Both are joinTyped's: filepath.Join's
// join, or the destination as typed where cleaning it would drop a '..'
// the kernel follows. A single key to any other destination is written
// at, and named as, the destination exactly as typed. With -r, a key
// whose target does not lie strictly inside the destination is warned of
// and skipped. Whether it does is decided lexically between the
// destination and the target (filepath.Rel), never against the working
// directory, which a shell may have reached through a link (r6dl-1);
// under the destination /, a key maps inside as it does under any other.
// Under a destination kept as typed, a key whose path climbs is skipped
// too, with its own warning (msgDownloadClimbsATypedRoot). --force and
// --skip-existing are as they were, but for three things, since a
// download writes one file per object: a key whose local file is one this
// download already wrote or skipped (localFiles) stops it whatever they
// say (msgDownloadSameFile), and so do a key whose local path is a
// directory, or a link to one (msgDownloadOntoADirectory), and a key
// whose local path lies under a file (msgDownloadUnderAFile).
func (c *storageCpCommand) download(ctx context.Context, env *Env, src, dst locator) error {
	if !c.recursive {
		if src.Key == "" {
			return usagef(msgDownloadBucketWithoutR, terminalText(src.Instance+":"))
		}
		if err := datasphere.ValidateKey(src.Key); err != nil {
			msg := msgDownloadInvalidKey
			if strings.HasSuffix(src.Key, "/") {
				msg = msgDownloadPrefixWithoutR
			}
			return usagef(msg, terminalText(src.Instance+":"+src.Key), err)
		}
	}
	// An empty destination names no place; it is not taken for the working
	// directory.
	if dst.Path == "" {
		return usagef(msgDownloadEmptyDestination)
	}
	// os.MkdirAll makes only what follows the last '..' of a destination
	// kept as typed once the path through it exists, and nothing it makes
	// has a '..' after it to climb back out, so the checks at a target see
	// what the rename replaces.
	if keptAsTyped(dst.Path) {
		through := throughLastDotDot(dst.Path)
		if info, err := os.Stat(through); err != nil || !info.IsDir() {
			return usagef(msgDownloadMissingBeforeDotDot, terminalText(dst.Path), terminalText(through))
		}
	}
	// One key's destination spelled as a directory, its last element ""
	// (a trailing separator) or "." (`/.` at the end), must be one. A bare
	// `.` always is; a last element of '..' is left to the check above and
	// to localTarget.
	if !c.recursive {
		last := ""
		for elem := range typedElems(dst.Path) {
			last = elem.name
		}
		if last == "" || last == "." {
			if info, err := os.Stat(dst.Path); err != nil || !info.IsDir() {
				return usagef(msgDownloadNoSuchDirectory, terminalText(dst.Path))
			}
		}
	}
	meta, err := storageRecord(env.ConfigDir, src.Instance)
	if err != nil {
		return err
	}
	session, err := openStorageRead(ctx, env, meta, false, c.assumeYes)
	if err != nil {
		return err
	}
	var items []downloadItem
	if c.recursive {
		entries, err := listUnder(ctx, session, []string{src.Key})
		if err != nil {
			return fmt.Errorf(msgCpListingFailed, terminalText(src.Instance+":"+src.Key), err)
		}
		if err := heldOnce(src.Instance, entries); err != nil {
			return err
		}
		if err := oneTargetEach(src.Instance, dst.Path, src.Key, entries); err != nil {
			return err
		}
		byScope, err := storesByScope(session)
		if err != nil {
			return err
		}
		for _, e := range entries {
			items = append(items, downloadItem{key: e.Key, store: byScope[e.Scope]})
		}
	} else {
		store, err := downloadStore(ctx, session, src.Instance, src.Key)
		if err != nil {
			return err
		}
		items = []downloadItem{{key: src.Key, store: store}}
	}
	copied, skipped := 0, 0
	kept := localFiles{}
	for _, item := range items {
		key := item.key
		target, err := localTarget(dst.Path, src.Key, key, c.recursive)
		if err != nil {
			// A key that will not map to a safe path is named and skipped, not
			// mangled and not written outside the destination: after 3.2 a key
			// may have been written by an application inside the instance, and
			// a recursive download must never be a path-traversal primitive.
			// The warning names the key and the destination as typed, and
			// nothing in it acts on the terminal (output.ErrorText).
			fprintf(env.Err, "Warning: %s\n", output.ErrorText(err.Error()))
			skipped++
			continue
		}
		if info, err := os.Lstat(target); err == nil {
			if earlier, ok := kept.keyOf(info); ok {
				return fmt.Errorf(msgDownloadSameFile, terminalText(src.Instance+":"+earlier), terminalText(src.Instance+":"+key),
					terminalText(target), copied)
			}
			// An object is downloaded to a file, so one whose local path is a
			// directory, or a link to one, was never downloaded there: neither
			// skipped as existing nor replaced, whatever the flags.
			if resolved, err := os.Stat(target); err == nil && resolved.IsDir() {
				return fmt.Errorf(msgDownloadOntoADirectory, terminalText(src.Instance+":"+key), terminalText(target), copied)
			}
			switch {
			case c.skipExisting:
				kept.add(info, key)
				skipped++
				continue
			case !c.force:
				return usagef("%s already exists; pass --force to replace it or --skip-existing to leave it", terminalText(target))
			}
		}
		if err := downloadTo(ctx, item.store, key, target); err != nil {
			if made, ok := errors.AsType[*stagingDirError](err); ok {
				if file, found := fileOnTheWay(target); found {
					return fmt.Errorf(msgDownloadUnderAFile, terminalText(src.Instance+":"+key), terminalText(file), copied)
				}
				return made.err
			}
			return err
		}
		info, err := os.Lstat(target)
		if err != nil {
			return err
		}
		kept.add(info, key)
		copied++
	}
	return env.Printer.Print(storageCpResult{
		Direction: "download", Instance: src.Instance, Bucket: session.Bucket,
		Objects: copied, Skipped: skipped, Status: "copied",
	})
}

// heldOnce refuses a recursive download whose listing holds one key in two
// key spaces (msgDownloadHeldTwice), naming the first two in the listing's
// order: the download writes one file per key.
func heldOnce(instance string, entries []spacedEntry) error {
	first := make(map[string]string, len(entries))
	for _, e := range entries {
		if scope, ok := first[e.Key]; ok {
			return fmt.Errorf(msgDownloadHeldTwice, terminalText(instance+":"+e.Key), keySpaceName(scope), keySpaceName(e.Scope))
		}
		first[e.Key] = e.Scope
	}
	return nil
}

// oneTargetEach refuses a recursive download two of whose keys map to one
// local path under root (msgDownloadOneTarget), naming the first two in
// the listing's order, before anything is written: localTarget's join
// (joinTyped) cleans the key's `.` and `..` away, so notes/a and notes/./a
// are one path, and a download writes one file per object. A second pass,
// in the listing's order, then refuses a key one of whose local path's
// ancestors under root, nearest first, is another key's local path
// (msgDownloadFileAndDirectory): a local path cannot be a file and a
// directory at once. The paths it compares are relative to root, cleaned,
// never the targets, whose filepath.Dir would clean a root kept as typed. A
// key whose local path fails is left to the download, which warns and
// skips it.
func oneTargetEach(instance, root, prefix string, entries []spacedEntry) error {
	first := make(map[string]string, len(entries))
	type mapped struct{ key, target, rel string }
	var each []mapped
	byRel := make(map[string]mapped, len(entries))
	for _, e := range entries {
		target, rel, err := localTargetUnder(root, prefix, e.Key)
		if err != nil {
			continue
		}
		if key, ok := first[target]; ok {
			return fmt.Errorf(msgDownloadOneTarget, terminalText(instance+":"+key), terminalText(instance+":"+e.Key), terminalText(target))
		}
		first[target] = e.Key
		m := mapped{key: e.Key, target: target, rel: rel}
		each = append(each, m)
		byRel[rel] = m
	}
	for _, m := range each {
		for dir := filepath.Dir(m.rel); dir != "." && dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
			if file, ok := byRel[dir]; ok {
				return fmt.Errorf(msgDownloadFileAndDirectory, terminalText(instance+":"+file.key), terminalText(file.target),
					terminalText(instance+":"+m.key))
			}
		}
	}
	return nil
}

// localFiles is every local file a download wrote, by an os.Lstat of its
// target after the rename, or skipped as existing, by the os.Lstat it was
// skipped on, each with the key it was for. Two paths that differ are one
// file where the file system folds case or normalizes names, or where the
// destination holds a link, a hard link or a linked directory, which no
// comparison of the paths can tell: os.SameFile decides. The files are
// indexed by size and modification time only so a lookup asks it of a
// few.
type localFiles map[localStamp][]localFile

// localStamp is what localFiles indexes a file by.
type localStamp struct {
	size  int64
	mtime int64
}

// localFile is one file localFiles keeps, and the key it was for.
type localFile struct {
	info os.FileInfo
	key  string
}

func stampOf(info os.FileInfo) localStamp {
	return localStamp{size: info.Size(), mtime: info.ModTime().UnixNano()}
}

// add keeps info as the local file of key.
func (l localFiles) add(info os.FileInfo, key string) {
	stamp := stampOf(info)
	l[stamp] = append(l[stamp], localFile{info: info, key: key})
}

// keyOf is the key of the kept file that info is (os.SameFile), and
// whether there is one.
func (l localFiles) keyOf(info os.FileInfo) (string, bool) {
	for _, f := range l[stampOf(info)] {
		if os.SameFile(f.info, info) {
			return f.key, true
		}
	}
	return "", false
}

// downloadStore is the store a download of one key reads it through. The
// key is looked up as rm looks it up (rmExact), in every key space that
// can hold it exactly: the instance's own always, and the scope whose
// prefix it is under. Held in one, it is that key space's store. Held in
// none, it is the store the key routes to (StoreFor), whose read refuses
// it in the words a download always gave. Held in two, the download is
// refused (msgDownloadHeldTwice) before the destination is touched.
func downloadStore(ctx context.Context, session *storage.Session, instance, key string) (*datasphere.Store, error) {
	spaces, err := session.KeySpaces()
	if err != nil {
		return nil, err
	}
	var held []storage.KeySpace
	for _, space := range spaces {
		if space.Prefix != "" && !strings.HasPrefix(key, space.Prefix) {
			continue
		}
		ok, err := objectExistsIn(ctx, session, space.Store, key)
		if err != nil {
			return nil, err
		}
		if ok {
			held = append(held, space)
		}
	}
	switch len(held) {
	case 0:
		return session.StoreFor(key)
	case 1:
		return held[0].Store, nil
	default:
		return nil, fmt.Errorf(msgDownloadHeldTwice, terminalText(instance+":"+key), keySpaceName(held[0].Scope), keySpaceName(held[1].Scope))
	}
}

// downloadTo streams one object to a local path through store, staging it
// first.
//
// Staging is load-bearing rather than tidy: the streaming format authenticates
// per frame, so damage is detected only when the reader reaches it — after
// earlier frames have been written. A partial file that looks plausible is
// worse than no file, so nothing appears at the destination unless the whole
// object authenticated.
//
// The directory it makes and stages in is localDir's, the target's own as
// typed, never cleaned, and never "", which os.CreateTemp would take for
// the system's temporary directory. A failure to make it is a
// *stagingDirError, so the download can look for a file on the way
// (fileOnTheWay).
func downloadTo(ctx context.Context, store *datasphere.Store, key, target string) error {
	dir := localDir(target)
	if dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return &stagingDirError{err: err}
		}
	}
	staged, err := os.CreateTemp(dir, ".farcast-download-*")
	if err != nil {
		return err
	}
	defer func() {
		_ = staged.Close()
		_ = os.Remove(staged.Name())
	}()
	// Decrypted plaintext is not something to leave world-readable.
	if err := staged.Chmod(0o600); err != nil {
		return err
	}
	if err := store.ReadStream(ctx, key, staged); err != nil {
		return fmt.Errorf("download %q: %w", key, err)
	}
	if err := staged.Close(); err != nil {
		return err
	}
	return os.Rename(staged.Name(), target)
}

// stagingDirError is downloadTo's failure to make the directory it stages
// a target in, as os.MkdirAll returned it.
type stagingDirError struct{ err error }

func (e *stagingDirError) Error() string { return e.err.Error() }
func (e *stagingDirError) Unwrap() error { return e.err }

// fileOnTheWay is the file on the way to target, once the directory a
// download stages target in could not be made, and whether there is one.
// It walks up from localDir(target) through localDir again and again, and
// os.Stat decides at each path: one that is not a directory is the file,
// one that is a directory ends the walk with nothing found, and one that
// fails sends the walk on upward. The walk ends with nothing found at ".",
// at the volume's root, and wherever localDir leaves a path as it is. It
// matches no errno, which each system spells its own way.
func fileOnTheWay(target string) (string, bool) {
	for d := localDir(target); ; {
		info, err := os.Stat(d)
		if err == nil {
			if info.IsDir() {
				return "", false
			}
			return d, true
		}
		up := localDir(d)
		if d == "." || up == d {
			return "", false
		}
		d = up
	}
}

type uploadItem struct {
	// path is the file the plan sized, which the upload opens after the
	// yes.
	path string
	// name is the operator's spelling of it, which every text shows.
	name string
	key  string
	size int64
}

// uploadHeldElsewhere asks, after the writer's open and before an
// upload's first write, whether the instance's own key space holds a
// planned key that lies under an application's prefix: the scope's key
// space is the one the upload writes, so it would leave a second copy of
// the key. Each key a scope routes is asked once of the instance's own key
// space, in the plan's order; a key the own space holds is asked once
// more, of the scope's key space, the one the upload writes, whose copy
// would make the key held twice; a key outside every scope is not asked.
// With skip (--skip-existing) the keys the own space holds, by it alone
// or by both, are returned, to be skipped and counted as skipped;
// otherwise the first is refused, --force or not, before anything is
// written: held by both in msgUploadHeldTwice's words, and by the own
// space alone in msgUploadHeldElsewhere's.
func uploadHeldElsewhere(ctx context.Context, session *storage.Session, instance string, plan []uploadItem, skip bool) (map[string]bool, error) {
	spaces, err := session.KeySpaces()
	if err != nil {
		return nil, err
	}
	held := map[string]bool{}
	for _, item := range plan {
		var routed *storage.KeySpace
		for i := range spaces {
			if spaces[i].Prefix != "" && strings.HasPrefix(item.key, spaces[i].Prefix) {
				routed = &spaces[i]
				break
			}
		}
		if routed == nil {
			continue
		}
		own, err := objectExistsIn(ctx, session, spaces[0].Store, item.key)
		if err != nil {
			return nil, err
		}
		if !own {
			continue
		}
		twice, err := objectExistsIn(ctx, session, routed.Store, item.key)
		if err != nil {
			return nil, err
		}
		switch {
		case skip:
			held[item.key] = true
		case twice:
			return nil, usagef(msgUploadHeldTwice, terminalText(instance+":"+item.key), keySpaceName(""), keySpaceName(routed.Scope),
				keySpaceName(routed.Scope))
		default:
			return nil, usagef(msgUploadHeldElsewhere, terminalText(instance+":"+item.key), keySpaceName(""), keySpaceName(routed.Scope),
				rmRemedy(instance, item.key))
		}
	}
	return held, nil
}

// rmRemedy is the command that removes key from instance, as a shell line
// a paste runs as the command it names: "farcast storage rm" and the key
// with its instance as one shell word (shellWord), when that operand
// prints as itself (terminalText); otherwise msgRmRemedyUntypable, which
// names the command without it.
func rmRemedy(instance, key string) string {
	operand := instance + ":" + key
	if terminalText(operand) != operand {
		return msgRmRemedyUntypable
	}
	return "farcast storage rm " + shellWord(operand)
}

// uploadReader streams one planned file: it counts the bytes it returns,
// which the result reports, and names the file in a read's error as the
// operator typed it.
type uploadReader struct {
	file *os.File
	name string
	n    int64
}

func (r *uploadReader) Read(p []byte) (int, error) {
	n, err := r.file.Read(p)
	r.n += int64(n)
	return n, typedPathError(err, r.name)
}

// typedPathError is err with a *fs.PathError's Path set to name, on a
// copy, so a file opened by the path the plan sized is named as the
// operator typed it; any other error, io.EOF among them, is err.
func typedPathError(err error, name string) error {
	pe, ok := errors.AsType[*fs.PathError](err)
	if !ok {
		return err
	}
	named := *pe
	named.Path = name
	return &named
}

// uploadSummary is what an upload's question names of plan: how many files,
// and how many bytes in all.
func uploadSummary(plan []uploadItem) string {
	var total int64
	for _, item := range plan {
		total += item.size
	}
	return fmt.Sprintf("%d file(s), %s", len(plan), humanBytes(total))
}

// storage cp's refusals of an upload's plan, each a usage error before the
// question, with nothing opened (ADR 0024 M3b.10, fix round 1, departure
// 24).
const (
	// msgNotARegularFile refuses what is not a regular file, a named pipe,
	// a socket or a device, or a link to one: its size says nothing of
	// what would be streamed, and a named pipe blocks the upload until
	// something writes to it.
	msgNotARegularFile = "%s is not a regular file; storage cp uploads regular files only"
	// msgLinkToADirectory refuses a recursive upload's link to a directory
	// inside the tree, more plainly than msgNotARegularFile would: the walk
	// does not follow it, and reading it would fail partway through the
	// upload, after the earlier files and after the writer's open.
	msgLinkToADirectory = "%s is a link to a directory; storage cp -r does not follow it"
	// msgUploadInvalidKey refuses a planned key datasphere would refuse
	// (datasphere.ValidateKey), naming the destination and the rule.
	msgUploadInvalidKey = "refusing to upload to %s: %v; nothing was opened"
)

// uploadPlan resolves what a copy will write, every size the size of the
// file that is opened (ADR 0024 M3b.10, fix round 1, departure 24): the
// question an upload asks names the plan's files and bytes. A source that
// is not a directory is taken by os.Stat, which follows a link, and must be
// a regular file; the plan holds the file it resolves to
// (filepath.EvalSymlinks). With -r the walk runs on the source resolved
// (filepath.EvalSymlinks), keys relative to it; in the walk a link is
// followed to a regular file and sized there, a link to a directory is
// refused, and so is anything, or any link's target, that is not a regular
// file.
//
// After the yes each file is opened by the path the walk sized (fix round
// 3, H2), so a ".." spelled through a link, or a link the source is, or
// passes through, repointed while the question is open, changes nothing
// that is streamed. A link in the tree is opened through that link, so a
// link in the tree repointed while the question is open is streamed as it
// then leads. Every name shown, by a refusal, the walk's own error or what
// fails after the yes, is the operator's spelling: where the source
// resolves to itself, the walk's own path, the source joined with the
// entry's path under it, so a source of "." names the entry alone;
// otherwise the source as typed followed by the entry's path under it,
// concatenated and never cleaned (fix round 2, N2; fix round 3, H2):
// filepath.Join would clean "lnk/../d" to "d", another directory, and the
// resolved root is absolute and canonical when a link's target is
// absolute. A file whose bytes change while the question is open is
// streamed as it then is, and the result counts what was streamed.
func uploadPlan(source, key string, recursive bool) ([]uploadItem, error) {
	info, err := os.Stat(source)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		if recursive {
			return nil, usagef("%s is not a directory", source)
		}
		if !info.Mode().IsRegular() {
			return nil, usagef(msgNotARegularFile, terminalText(source))
		}
		path, err := filepath.EvalSymlinks(source)
		if err != nil {
			return nil, err
		}
		return []uploadItem{{path: path, name: source, key: key, size: info.Size()}}, nil
	}
	if !recursive {
		return nil, usagef("%s is a directory; pass --recursive", source)
	}
	root, err := filepath.EvalSymlinks(source)
	if err != nil {
		return nil, err
	}
	// typed is the operator's spelling of a path the walk met under root:
	// the source as typed, its trailing separators trimmed, a separator,
	// and the path's place under root; root itself is the source as typed.
	typed := func(path string) string {
		if root == source {
			return path
		}
		rel, err := filepath.Rel(root, path)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return path
		}
		if rel == "." {
			return source
		}
		trimmed := source
		for trimmed != "" && os.IsPathSeparator(trimmed[len(trimmed)-1]) {
			trimmed = trimmed[:len(trimmed)-1]
		}
		return trimmed + string(filepath.Separator) + rel
	}
	prefix := strings.TrimSuffix(key, "/")
	var plan []uploadItem
	err = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		name := typed(path)
		var stat fs.FileInfo
		if d.Type()&fs.ModeSymlink != 0 {
			if stat, err = os.Stat(path); err != nil {
				return err
			}
			if stat.IsDir() {
				return usagef(msgLinkToADirectory, terminalText(name))
			}
		} else if stat, err = d.Info(); err != nil {
			return err
		}
		if !stat.Mode().IsRegular() {
			return usagef(msgNotARegularFile, terminalText(name))
		}
		remote := filepath.ToSlash(rel)
		if prefix != "" {
			remote = prefix + "/" + remote
		}
		plan = append(plan, uploadItem{path: path, name: name, key: remote, size: stat.Size()})
		return nil
	})
	// The walk's own errors, a link that leads nowhere or a directory it
	// may not read, name the path the walk met; the operator is told it
	// in their spelling too.
	if pe, ok := errors.AsType[*fs.PathError](err); ok {
		pe.Path = typed(pe.Path)
	}
	return plan, err
}

// localTarget maps a logical key to its local target for the destination
// root. Which rule makes the target depends on the mode. With recursive, the
// target is the destination joined with the key's path under the prefix. For
// a single key into an existing directory, the target is the destination
// joined with the key's last element (filepath.Base). Both are joinTyped's:
// filepath.Join's join, or the destination as typed where cleaning it would
// drop a '..' the kernel follows, so a destination spelled through a link
// and `..` names what the kernel resolves it to, and every text that names
// the target names it so. A single key to any other destination is written
// at, and named as, the destination exactly as typed. With recursive it
// refuses (localTargetUnder) a key whose path does not lie strictly inside
// root, decided lexically and never against the working directory, and,
// under a root kept as typed (keptAsTyped), a key whose path climbs
// (msgDownloadClimbsATypedRoot), which the kernel would follow from what
// root resolves to. Without recursive it refuses nothing: a last element of
// '.' or '..' names a directory, where the download stops
// (msgDownloadOntoADirectory).
func localTarget(root, prefix, key string, recursive bool) (string, error) {
	if !recursive {
		if info, err := os.Stat(root); err == nil && info.IsDir() {
			return joinTyped(root, filepath.Base(filepath.FromSlash(key))), nil
		}
		return root, nil
	}
	target, _, err := localTargetUnder(root, prefix, key)
	return target, err
}

// localTargetUnder is a recursive download's localTarget, and the target's
// path relative to root, cleaned, which oneTargetEach compares.
//
// Containment is decided lexically between root and the target, by
// filepath.Rel, which cleans both, and never against the working
// directory, which a shell may have reached through a link (r6dl-1, fix
// round 6). filepath.Rel replaces a comparison of filepath.Abs(root) with
// filepath.Abs(target): filepath.Abs builds on os.Getwd, which reports the
// working directory by the link it was entered through, while the kernel
// resolves a relative path's '..' from the directory itself. So a key that
// climbed above the working directory and came back down by the link's
// names passed that check, and was written outside root. Cleaning a root
// not kept as typed (keptAsTyped) drops no '..' the kernel follows, so the
// cleaned root resolves where root does, and a target that filepath.Rel
// finds strictly inside it is the cleaned root followed by names alone.
// Under a root kept as typed, filepath.Rel cannot see a climb that comes
// back in by the cleaned root's own names (lnk/../out with notes/../out/x),
// which the kernel would follow from what root resolves to; it does see a
// climb that does not come back. The climb refusal comes first, and leaves
// only keys whose cleaned path holds no '..'.
func localTargetUnder(root, prefix, key string) (target, rel string, err error) {
	rel = strings.TrimPrefix(key, prefix)
	rel = strings.TrimPrefix(rel, "/")
	if rel == "" {
		return "", "", fmt.Errorf("skipping %q: it does not name a file under the prefix", key)
	}
	target = joinTyped(root, rel)
	// A root kept as typed is not cleaned against the key, so a key whose own
	// path climbs once cleaned (`../out/x`, `sub/../../out/x`) would climb
	// from the root as the kernel resolves it, past a link in it, where the
	// lexical check below, which cleans root and target alike, may find it
	// inside: it is refused first, in its own words.
	if keptAsTyped(root) && climbs(cleanRel(rel)) {
		return "", "", fmt.Errorf(msgDownloadClimbsATypedRoot, key, terminalText(root))
	}
	// Strictly inside, and never the root itself: a key of "." maps to the
	// destination directory, and writing an object there would replace the
	// directory being copied into with a file (or, when it does not exist yet,
	// stage the temporary beside it rather than within it). Both are outcomes
	// an application inside the instance must not be able to cause by choosing
	// a key.
	inside, err := filepath.Rel(root, target)
	if err != nil || inside == "." || climbs(inside) {
		return "", "", fmt.Errorf("skipping %q: it does not map to a path inside %s", key, root)
	}
	return target, inside, nil
}

// joinTyped is rel under root: with -r, the key's path under the prefix; for
// a single key into an existing directory, the key's last element
// (localTarget). rel is cleaned (cleanRel). A root not kept as typed
// (keptAsTyped), "" among them, is joined as filepath.Join joins it, so
// out/, ./out and out// name out/rel, and ../out names ../out/rel. A root
// kept as typed keeps the operator's spelling, its trailing separators
// trimmed, and rel follows it after one separator, so `lnk/../out` stays
// `lnk/../out` and names what the kernel resolves it to, where filepath.Join
// would clean it to `out`.
func joinTyped(root, rel string) string {
	rel = cleanRel(rel)
	if !keptAsTyped(root) {
		return filepath.Join(root, rel)
	}
	return trimSeparators(root) + string(filepath.Separator) + rel
}

// keptAsTyped reports whether a download keeps root as the operator typed
// it: whether cleaning it would drop a '..' that the kernel follows. Split
// at every separator, it holds when some element is exactly '..' and an
// earlier one is a name, neither "", "." nor '..', since the kernel follows
// that '..' from what the name resolves to, a link's target among them,
// where cleaning drops the two. So lnk/../out, a/../ and out/missing/.. are
// kept as typed, while out/, ./out, out//, ../out, ./../out and /../out
// are not: cleaning them drops no '..' the kernel follows.
func keptAsTyped(root string) bool {
	named := false
	for elem := range typedElems(root) {
		switch elem.name {
		case "..":
			if named {
				return true
			}
		case "", ".":
		default:
			named = true
		}
	}
	return false
}

// throughLastDotDot is path up to and including its last '..' element,
// split at every separator, as typed and never cleaned; "" when no element
// is '..'.
func throughLastDotDot(path string) string {
	through := ""
	for elem := range typedElems(path) {
		if elem.name == ".." {
			through = path[:elem.end]
		}
	}
	return through
}

// typedElem is one element of a path split at every separator, and the
// index just past it in the path.
type typedElem struct {
	name string
	end  int
}

// typedElems yields path's elements, split at every separator
// (os.IsPathSeparator), in order, empty ones included.
func typedElems(path string) iter.Seq[typedElem] {
	return func(yield func(typedElem) bool) {
		start := 0
		for i := 0; i <= len(path); i++ {
			if i < len(path) && !os.IsPathSeparator(path[i]) {
				continue
			}
			if !yield(typedElem{name: path[start:i], end: i}) {
				return
			}
			start = i + 1
		}
	}
}

// cleanRel is joinTyped's rel, its `.` and `..` cleaned away and its leading
// separators trimmed, which filepath.Join would have absorbed: a key never
// names the file system's root, and a leading `..` it keeps.
func cleanRel(rel string) string {
	rel = filepath.FromSlash(rel)
	for rel != "" && os.IsPathSeparator(rel[0]) {
		rel = rel[1:]
	}
	return filepath.Clean(rel)
}

// climbs reports whether a cleaned relative path climbs out of the
// directory it is relative to.
func climbs(rel string) bool {
	return rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// trimSeparators is path with its trailing separators trimmed.
func trimSeparators(path string) string {
	for path != "" && os.IsPathSeparator(path[len(path)-1]) {
		path = path[:len(path)-1]
	}
	return path
}

// localDir is the directory a download makes and stages target in: target
// up to its last separator, never cleaned, since filepath.Dir would clean
// `lnk/../out/a` to `out`. With no separator it is ".", after the volume
// name if there is one, and when the last separator is the first character
// after the volume name, it is the volume name and that separator, the
// root.
func localDir(target string) string {
	vol := len(filepath.VolumeName(target))
	i := len(target) - 1
	for i >= vol && !os.IsPathSeparator(target[i]) {
		i--
	}
	switch {
	case i < vol:
		return target[:vol] + "."
	case i == vol:
		return target[:i+1]
	}
	return target[:i]
}

// objectExists reports whether a logical key already holds an object.
//
// It asks the provider for that one stored name rather than reading the object.
// Reading it would download and decrypt every byte — up to the buffered cap —
// purely to decide whether to refuse, and a recursive upload would pay that per
// file. The listing carries no plaintext, so the keyring is not involved beyond
// deriving the name.
func objectExists(ctx context.Context, session *storage.Session, key string) (bool, error) {
	nameStore, nerr := session.StoreFor(key)
	if nerr != nil {
		return false, nerr
	}
	return objectExistsIn(ctx, session, nameStore, key)
}

// objectExistsIn is objectExists over one key space's store: whether store
// holds an object under the logical key, by the same exact-name match.
func objectExistsIn(ctx context.Context, session *storage.Session, store *datasphere.Store, key string) (bool, error) {
	stored, err := store.StoredName(key)
	if err != nil {
		return false, err
	}
	infos, err := session.Provider.List(ctx, session.Bucket, stored)
	if err != nil {
		return false, err
	}
	for _, info := range infos {
		// A prefix listing can return neighbours whose stored name merely
		// starts with this one, so the match has to be exact.
		if info.Name == stored {
			return true, nil
		}
	}
	return false, nil
}

type storageCpResult struct {
	Direction string `json:"direction"`
	Instance  string `json:"instance"`
	Bucket    string `json:"bucket"`
	Objects   int    `json:"objects"`
	Skipped   int    `json:"skipped,omitempty"`
	Bytes     int64  `json:"bytes,omitempty"`
	Status    string `json:"status"`
}

func (r storageCpResult) Human(w io.Writer) error {
	fprintf(w, "✓ %sed %d object(s)", r.Direction, r.Objects)
	if r.Bytes > 0 {
		fprintf(w, " (%s)", humanBytes(r.Bytes))
	}
	if r.Skipped > 0 {
		fprintf(w, ", skipped %d", r.Skipped)
	}
	fprintln(w, "")
	return nil
}

// spacedEntry is one stored object and the key space that named it.
type spacedEntry struct {
	datasphere.Entry
	Scope string // empty for the instance's own key space
}

// listKeySpaces lists every object under prefix across every key space,
// keeping the key space that named each one. storage key rekey lists with
// it, and so do storage rm -r and storage cp -r's download (listUnder).
//
// The key space has to come from the listing, not from the object's key.
// Routing by key picks the scope whose prefix covers it — and an object the
// master wrote before that scope existed (a `storage cp` into app/, ahead of
// the `farcast run` that minted the scope) sits under that prefix with a name
// only the master's name key computes. Re-deriving its store sent rekey to the
// scope, which found nothing there, and the whole sweep stopped; it sent rm's
// delete to the scope too, which deleted the scope's object of that key, or
// nothing, and left the listed one. Each caller acts through a store of the
// space the listing named: rekey and rm -r through the writer's, cp -r's
// download through the storage read's.
func listKeySpaces(ctx context.Context, session *storage.Session, prefix string) ([]spacedEntry, error) {
	spaces, err := session.KeySpaces()
	if err != nil {
		return nil, err
	}
	var out []spacedEntry
	var errs []error
	named := map[string]bool{}
	scoped := scopePrefixes(session)
	for _, space := range spaces {
		// The instance's own space is listed whatever the prefix. A listing
		// skips it inside a scope, but an object the master wrote before the
		// scope existed lives exactly there, and only the master names it —
		// so a rekey of that prefix would pass it over, count nothing, and
		// leave it under the retired key, and an rm of it would never list it.
		if space.Prefix != "" && !spaceCanHold(space.Prefix, prefix, scoped) {
			continue
		}
		found, err := space.Store.ListEntries(ctx, prefix)
		if err != nil {
			errs = append(errs, err)
		}
		for _, e := range found {
			named[e.Stored] = true
			out = append(out, spacedEntry{Entry: e, Scope: space.Scope})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, unnamedOnly(errs, named)
}

// listAcrossScopes lists a prefix in whichever key spaces can contain it.
//
// A prefix inside a scope is listed with that scope's keyring alone. A prefix
// that contains scopes — the bucket root, most often — is listed once per key
// space, so nothing an application wrote is invisible to the operator who owns
// the keys to it.
func listAcrossScopes(ctx context.Context, session *storage.Session, prefix string) ([]datasphere.Entry, []spaceReport, error) {
	spaces, err := session.KeySpaces()
	if err != nil {
		return nil, nil, err
	}
	var reports []spaceReport
	var entries []datasphere.Entry
	var errs []error
	named := map[string]bool{}
	scoped := scopePrefixes(session)
	for _, space := range spaces {
		if !spaceCanHold(space.Prefix, prefix, scoped) {
			continue
		}
		found, err := space.Store.ListEntries(ctx, prefix)
		if err != nil {
			errs = append(errs, err)
		}
		for _, e := range found {
			named[e.Stored] = true
		}
		entries = append(entries, found...)

		report := spaceReport{Space: space.Scope, Prefix: space.Prefix, Recovered: len(found)}
		if report.Space == "" {
			report.Space = "master"
		}
		report.Queried = space.Store.StoredPrefix(prefix)
		// The raw provider count separates "nothing is stored under the prefix
		// this keyring computes" from "objects are there and their names could
		// not be recovered". Those look identical in a listing and have
		// opposite remedies.
		if infos, perr := session.Provider.List(ctx, session.Bucket, report.Queried); perr == nil {
			report.Objects = len(infos)
		}
		reports = append(reports, report)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Key < entries[j].Key })
	return entries, reports, unnamedOnly(errs, named)
}

// unnamedOnly drops the failures that another key space went on to resolve.
//
// Every key space is asked for a prefix that spans them, and each is expected
// to fail on the others' objects — that is what a scope IS. Reporting those
// failures made a healthy instance warn about objects nothing was wrong with,
// which is how the Phase 4.3 walk spent its time looking for corruption that
// did not exist.
//
// What survives is the case that genuinely deserves attention: a stored object
// that NO key space in this keyring could name. That is either a damaged
// header or an object whose keys the operator does not hold, and both are
// worth saying out loud.
func unnamedOnly(errs []error, named map[string]bool) error {
	var kept []error
	for _, err := range errs {
		for _, one := range flattenJoined(err) {
			var ne *datasphere.NameError
			if errors.As(one, &ne) && named[ne.Stored] {
				continue
			}
			kept = append(kept, one)
		}
	}
	return errors.Join(kept...)
}

// flattenJoined unwraps errors.Join's tree into its leaves, so a per-object
// failure can be judged on its own rather than as part of a blob of text.
func flattenJoined(err error) []error {
	if err == nil {
		return nil
	}
	joined, ok := err.(interface{ Unwrap() []error })
	if !ok {
		return []error{err}
	}
	var out []error
	for _, e := range joined.Unwrap() {
		out = append(out, flattenJoined(e)...)
	}
	return out
}

// spaceReport is what --explain shows for one key space.
type spaceReport struct {
	Space     string
	Prefix    string
	Queried   string
	Objects   int
	Recovered int
}

// explainSpaces reports what a listing actually asked the provider.
//
// An empty listing is otherwise unreadable: it could mean the prefix holds
// nothing, or that this keyring tokenizes it to a place nothing was ever
// written — which is what a scope mismatch looks like from the outside. The
// queried prefix is the one fact that separates them, and until now nothing
// printed it.
func explainSpaces(env *Env, prefix string, reports []spaceReport) {
	fprintf(env.Err, "Listing %q across %d key space(s):\n", prefix, len(reports))
	for _, r := range reports {
		owns := r.Prefix
		if owns == "" {
			owns = "(everything outside every scope)"
		}
		fprintf(env.Err, "  %-12s owns %-14s queried %-34s %d object(s) under it, %d name(s) recovered\n",
			r.Space, owns, quotedOrEmpty(r.Queried), r.Objects, r.Recovered)
	}
	fprintf(env.Err, "\nIf a key space queried a prefix with 0 objects under it, that keyring does not\n"+
		"address the data written there — compare its key ids against the writer's.\n")
}

func quotedOrEmpty(s string) string {
	if s == "" {
		return "(whole bucket)"
	}
	return s
}

// scopePrefixes lists the prefixes that belong to a scope rather than to the
// operator's own key space.
func scopePrefixes(session *storage.Session) []string {
	scopes := session.Keyring.Scopes()
	out := make([]string, 0, len(scopes))
	for _, s := range scopes {
		out = append(out, s.Prefix)
	}
	return out
}

// spaceCanHold reports whether a key space could hold objects under a
// requested prefix.
//
// Three cases, and getting any of them wrong loses data from a listing:
//
//   - A SCOPE's space is consulted when its prefix and the request overlap in
//     either direction — the request may sit inside the scope ("app/x" under
//     "app/") or contain it ("" or "a" containing "app/").
//   - The MASTER's space is consulted unless the request sits entirely inside
//     some scope, where the master keyring could only produce name-recovery
//     failures for objects that are not its own.
//   - A scope whose prefix diverges from the request entirely is skipped, so
//     an ls of one scope does not report another's objects as corrupt.
func spaceCanHold(spacePrefix, requested string, scopes []string) bool {
	if spacePrefix != "" {
		return strings.HasPrefix(spacePrefix, requested) || strings.HasPrefix(requested, spacePrefix)
	}
	for _, scope := range scopes {
		if strings.HasPrefix(requested, scope) {
			return false
		}
	}
	return true
}

// usageSizeBand is one band of the stored-size distribution.
//
// It is reported so that a future decision about size-hiding is made on a
// measured distribution rather than an assumed one: a padding lattice cannot
// be chosen without knowing where objects actually cluster, and the first real
// workload is the only place that answer exists.
type usageSizeBand struct {
	Label   string `json:"label"`
	Objects int64  `json:"objects"`
	Bytes   int64  `json:"bytes"`
}

func usageSizeBands(sizes []datasphere.SizeBucket) []usageSizeBand {
	out := make([]usageSizeBand, len(sizes))
	for i, b := range sizes {
		out[i] = usageSizeBand{Label: b.Label(), Objects: b.Objects, Bytes: b.Bytes}
	}
	return out
}
