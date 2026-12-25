package cli

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/storage"
)

// roleSourceKind is which Google identity a planck provider or a storage
// session is opened as (ADR 0024 M3b.9, M3b.10, M3b.11): the plan's reads,
// the writer's calls, or a storage read made before any consent.
type roleSourceKind int

const (
	// sourcePlan is the identity of a plan's Google reads made before any
	// consent (design D5): the registry's lookups and the repository's and
	// the bucket's IAM policies (the bucket's, and its labels, through
	// storagePlanSource, a storage call and not a planck one, since M3b.10),
	// under --plan, under --confirm before the comparison, and in a
	// terminal before the question. Since ADR 0024 M3b.11 it is the
	// instance's reader, through openRole for kube.Reader, on the route the
	// record names for the reader, once 'farcast reader grant' has verified
	// it and granted it the resource (readerMayRead); where it may not, the
	// plan reads nothing there (planGoogleFor's unread). It never reads
	// credentials.yaml. The same reads made after consent, under --yes and
	// on the summary path, are the writer's (sourceWriter, planGoogleFor),
	// and the project's number is the record's (recordedProjectNumber).
	sourcePlan roleSourceKind = iota + 1
	// sourceWriter is the identity of planck's writes, of the pushes (the
	// registry ensure, its pull grant and the push token) and, since
	// M3b.10, of storage's writes: the instance's writer, through openRole
	// with the command's consent, which is never zero: the installer's key
	// on the Google-made-key route and the federated writer on the
	// certificate route.
	sourceWriter
	// sourceStorageRead is the identity of a storage read made before any
	// consent (ADR 0024 M3b.10, M3b.11): storage ls, storage usage, storage
	// cp's download, secret ls, storage rm's bucket check and -r listing,
	// secret rm's existence check, storage key rekey's listing, and
	// release's gate. Since M3b.11 it is the instance's reader (design D5),
	// through openRole for kube.Reader, on the route the record names for
	// the reader: reader.key on the uploaded-key route and the federated
	// reader on the certificate route, once 'farcast reader grant' has
	// verified it and granted it the bucket (readerMayRead). It never reads
	// credentials.yaml, and is never the writer, whatever the writer's
	// route.
	sourceStorageRead
)

// String is the kind's name in a test's log.
func (k roleSourceKind) String() string {
	switch k {
	case sourcePlan:
		return "plan"
	case sourceWriter:
		return "writer"
	case sourceStorageRead:
		return "storage read"
	}
	return "none"
}

// reads reports whether the kind is one of the reader's (ADR 0024 M3b.11):
// a plan's reads or a storage read, each made before any consent.
func (k roleSourceKind) reads() bool {
	return k == sourcePlan || k == sourceStorageRead
}

// purpose is what the kind opens the reader for, as openRole's identity seam
// records it: a plan's reads (purposePlan) or a storage read (purposeRead).
func (k roleSourceKind) purpose() rolePurpose {
	if k == sourcePlan {
		return purposePlan
	}
	return purposeRead
}

// readerResource is which of the instance's Google resources a read as the
// reader reads (ADR 0024 M3b.11): its image registry (resourceRepository)
// or its storage bucket (resourceBucket), which 'farcast reader grant'
// grants the reader and records (config.Reader's Repository and Bucket);
// or neither (resourceNone), which only reader grant's probes read, before
// the record shows the grant. The zero value names none of the three, and a
// read source holding it is farcast's bug.
type readerResource int

const (
	resourceRepository readerResource = iota + 1
	resourceBucket
	resourceNone
)

// stateGrantedNotOn begins the state readerMayRead gives a reader 'reader
// grant' verified that the record does not show granted the resource it
// names; the resource's target follows.
const stateGrantedNotOn = "granted, but not on "

// msgReaderResourceUngranted is a reader verified read-only whose record
// does not show it granted the resource a read reads (ADR 0024 M3b.11): the
// instance, the resource's target (its image-path prefix, or gs:// and the
// bucket) and grantRemedy's remedy. It says nothing of what was sent.
const msgReaderResourceUngranted = "instance %q's reader is verified, and not yet granted %s; %s"

// readerTarget is what meta records for res: the value the record names
// (the registry's image-path prefix, or the bucket), the value the reader's
// record shows granted, and the target as a refusal shows it; all "" for
// resourceNone or a record that names no such resource.
func readerTarget(meta *config.InstanceMetadata, res readerResource) (recorded, granted, shown string) {
	switch res {
	case resourceRepository:
		recorded = registryPrefix(meta)
		shown = recorded
		if meta.Reader != nil {
			granted = meta.Reader.Repository
		}
	case resourceBucket:
		if meta.Storage != nil {
			recorded = meta.Storage.Bucket
		}
		if recorded != "" {
			shown = "gs://" + recorded
		}
		if meta.Reader != nil {
			granted = meta.Reader.Bucket
		}
	}
	return recorded, granted, shown
}

// readerMayRead is "" when the instance's reader may read res (ADR 0024
// M3b.11, design D5), and otherwise the state to show, told from the
// record and stat-only, opening no key and sending nothing:
//   - a record whose reader route is none: readerNone;
//   - readerStateOf's state (certificateReaderState's on the certificate
//     route) when it is not granted, as it is;
//   - a refusal of readerStateOf that matches errCredentialMissing (a
//     reader on a route openRole refuses, such as the public-key route):
//     its text, no usable reader either;
//   - granted, where the record names res's resource and the reader's
//     record does not show it granted that value: stateGrantedNotOn and the
//     target;
//   - granted otherwise, the record naming no such resource among it: "",
//     since there is nothing the reader may not read.
//
// Any other error telling the state, a stat that fails among them, is
// returned as it is.
func readerMayRead(dir config.Dir, meta *config.InstanceMetadata, res readerResource) (string, error) {
	if meta == nil {
		return "", errNoRoleSourceRecord
	}
	if routeOf(meta, config.RoleReader) == config.RouteNone {
		return readerNone, nil
	}
	state, err := readerStateOf(dir, meta.Name, meta)
	switch {
	case errors.Is(err, errCredentialMissing):
		return err.Error(), nil
	case err != nil:
		return "", err
	case state != readerGranted:
		return state, nil
	}
	if recorded, granted, shown := readerTarget(meta, res); recorded != "" && granted != recorded {
		return stateGrantedNotOn + shown, nil
	}
	return "", nil
}

// readerResourceRefused refuses a read of res by a reader whose record does
// not show it granted the resource meta names (msgReaderResourceUngranted,
// kind credential_missing), from the record alone; nil for resourceNone, a
// record that names no such resource, and a reader the record shows granted
// it. A read source that names no resource is farcast's bug (internal).
func readerResourceRefused(meta *config.InstanceMetadata, res readerResource) error {
	switch res {
	case resourceRepository, resourceBucket:
	case resourceNone:
		return nil
	default:
		return errors.New("cli: a read's role source names no resource")
	}
	if recorded, granted, shown := readerTarget(meta, res); recorded != "" && granted != recorded {
		return refuse(errCredentialMissing, msgReaderResourceUngranted, meta.Name, shown, grantRemedy(meta))
	}
	return nil
}

// readerOpens is a read as the reader checked before anything is read
// (ADR 0024 M3b.11): openRole for kube.Reader, opened for kind's purpose
// eagerly and its credential discarded, so every refusal of the reader is
// openRole's own words, which never say what was sent (sentNothingUnsaid,
// as tokens drops it; design §22, departure 27); then the resource
// (readerResourceRefused). On the certificate route the credential is
// cached per process (roleCredentials), and opening it may renew the
// reader's leaf in this machine's identity store.
func readerOpens(dir config.Dir, meta *config.InstanceMetadata, kind roleSourceKind, res readerResource) error {
	if _, err := openRole(clusterRef{Dir: dir, Meta: meta, Identity: kube.Reader}, kind.purpose()); err != nil {
		return sentNothingUnsaid(err)
	}
	return readerResourceRefused(meta, res)
}

// msgReaderBucketGrantDue tells an operator, after a command that serves or
// created the instance's bucket, that the instance's verified reader is not
// yet granted it (ADR 0024 M3b.11, E3): the instance, the bucket and
// grantRemedy's remedy. It names no email.
const msgReaderBucketGrantDue = "Instance %q's reader is not yet granted gs://%s; %s."

// noteReaderBucketGrant prints msgReaderBucketGrantDue on stderr when meta's
// reader is verified and its record does not show it granted the created
// bucket meta names (readerMayRead's stateGrantedNotOn), and nothing
// otherwise: a bucket only named, which 'reader grant' passes over until it
// is made (storage.BucketCreated), no reader, one not yet verified, one
// granted the bucket, or a state that cannot be told, which the next read
// refuses in its own words. It reads the record and stats; it opens no key
// and sends nothing.
func noteReaderBucketGrant(env *Env, meta *config.InstanceMetadata) {
	if meta == nil || !storage.BucketCreated(meta) {
		return
	}
	state, err := readerMayRead(env.ConfigDir, meta, resourceBucket)
	if err != nil || !strings.HasPrefix(state, stateGrantedNotOn) {
		return
	}
	fprintf(env.Err, msgReaderBucketGrantDue+"\n", meta.Name, meta.Storage.Bucket, grantRemedy(meta))
}

// roleSource names the Google identity a planck provider or a storage
// session is opened as (ADR 0024 M3b.9, M3b.10, M3b.11): the instance's
// record and its directory, the kind, the writer's consent (zero for
// sourcePlan and sourceStorageRead), the resource a read reads, and the
// consumer's scopes (kube.ScopesRegistry for planck, N9; kube.ScopesStorage
// for storage). It carries no key material: it is built only by
// readKindSource and writerKindSource (planSource, writerSource and their
// storage twins), which make every refusal the record or this machine
// decides, eagerly, at the call site and before the opener, so a test's
// opener meets each of them as the real one does; the token source is
// built only when the real opener or the storage resolver resolves it
// (tokens), which opens the reader again for a read's source (ADR 0024
// M3b.11) and the writer's keys for the writer's, then. A test's opener never
// resolves it, so the fixture keys kube.TokenSourceFor refuses never reach
// it. The eager checks, the refusals' texts and the resolution all name the
// instance the record names (meta.Name), so the key the eager check passed
// is the one the resolution reads.
//
// One provider is opened per source resolved, and each resolution is one
// token source: on the certificate route each role's exchange is shared
// per role per process (roleCredentials), and each provider impersonates
// once. Its contents are held behind a pointer, as kube.RoleTokens holds
// its own, so a print that consults none of its methods (%p, or a
// roleSource that is an unexported field of a struct printed with %v or
// %+v) shows an address and nothing of the record's directory; %T prints
// the type's name alone; every other verb, and slog, print
// "role source (<kind>)". The zero roleSource names no identity: its Kind,
// Consent and Identity are zero, and it never resolves.
type roleSource struct{ p *roleSourceData }

// roleSourceData is what a roleSource holds.
type roleSourceData struct {
	dir     config.Dir
	meta    *config.InstanceMetadata
	kind    roleSourceKind
	consent roleConsent
	scopes  kube.Scopes
	res     readerResource
}

// readKindSource is the role source of a read made before any consent, of
// kind (sourcePlan or sourceStorageRead), for the instance meta names, with
// the consumer's scopes s, reading res, refused before anything is opened.
//
// Since ADR 0024 M3b.11 both kinds are the reader's (readerOpens): openRole
// for kube.Reader, for the kind's purpose, opened eagerly, whose every
// refusal is its own, then the resource res, from the record. It reads no
// credentials.yaml, and the writer's route decides nothing of it. A kind
// that is not a read is farcast's bug (internal).
func readKindSource(dir config.Dir, meta *config.InstanceMetadata, kind roleSourceKind, s kube.Scopes, res readerResource) (roleSource, error) {
	if meta == nil {
		return roleSource{}, errNoRoleSourceRecord
	}
	if !kind.reads() {
		return roleSource{}, fmt.Errorf("cli: a role source of kind %s is no read", kind)
	}
	if err := readerOpens(dir, meta, kind, res); err != nil {
		return roleSource{}, err
	}
	return roleSource{&roleSourceData{dir: dir, meta: meta, kind: kind, scopes: s, res: res}}, nil
}

// readerProbeSource is the role source of 'farcast reader grant's probes
// (ADR 0024 M3b.11, E9): a read as the instance's reader, of kind
// (sourcePlan for the registry, sourceStorageRead for the bucket) with the
// consumer's scopes s, that names no resource (resourceNone), since it is
// made before the record shows the reader granted the one it reads, to see
// that Google already lets it read it. Everything else is readKindSource's:
// openRole for kube.Reader, opened eagerly, whose every refusal is its own,
// and never credentials.yaml. Only reader grant calls it.
func readerProbeSource(dir config.Dir, meta *config.InstanceMetadata, kind roleSourceKind, s kube.Scopes) (roleSource, error) {
	return readKindSource(dir, meta, kind, s, resourceNone)
}

// writerKindSource is the role source of the writer's Google calls
// (sourceWriter) for the instance meta names, with the command's consent c
// and the consumer's scopes s, refused before anything is opened where the
// record's writer route is one whose Google calls farcast does not make
// (googleWriterRefused). Everything else the writer's open checks, c among
// it, is checked when the source is resolved, by openRole, after the
// command's consent.
func writerKindSource(dir config.Dir, meta *config.InstanceMetadata, c roleConsent, s kube.Scopes) (roleSource, error) {
	if meta == nil {
		return roleSource{}, errNoRoleSourceRecord
	}
	if err := googleWriterRefused(meta.Name, meta); err != nil {
		return roleSource{}, err
	}
	return roleSource{&roleSourceData{dir: dir, meta: meta, kind: sourceWriter, consent: c, scopes: s}}, nil
}

// planSource is the role source of a plan's Google reads through planck
// (sourcePlan, kube.ScopesRegistry) for the instance meta names, the
// instance's reader reading its registry since ADR 0024 M3b.11
// (readKindSource).
func planSource(dir config.Dir, meta *config.InstanceMetadata) (roleSource, error) {
	return readKindSource(dir, meta, sourcePlan, kube.ScopesRegistry, resourceRepository)
}

// writerSource is the role source of the writer's Google calls through
// planck and the registry (sourceWriter, kube.ScopesRegistry) for the
// instance meta names, with the command's consent c (writerKindSource).
func writerSource(dir config.Dir, meta *config.InstanceMetadata, c roleConsent) (roleSource, error) {
	return writerKindSource(dir, meta, c, kube.ScopesRegistry)
}

// storagePlanSource is the role source of a plan's reads of the instance's
// bucket, its labels and its IAM policy (sourcePlan, kube.ScopesStorage;
// ADR 0024 M3b.10): storage deploy's, through storage.OpenBucketGrants, the
// instance's reader reading its bucket since M3b.11 (readKindSource).
func storagePlanSource(dir config.Dir, meta *config.InstanceMetadata) (roleSource, error) {
	return readKindSource(dir, meta, sourcePlan, kube.ScopesStorage, resourceBucket)
}

// storageReadSource is the role source of a storage read made before any
// consent (sourceStorageRead, kube.ScopesStorage; ADR 0024 M3b.10), the
// instance's reader reading its bucket since M3b.11 (readKindSource).
func storageReadSource(dir config.Dir, meta *config.InstanceMetadata) (roleSource, error) {
	return readKindSource(dir, meta, sourceStorageRead, kube.ScopesStorage, resourceBucket)
}

// storageWriterSource is the role source of storage's writes (sourceWriter,
// kube.ScopesStorage; ADR 0024 M3b.10), with the command's consent c.
func storageWriterSource(dir config.Dir, meta *config.InstanceMetadata, c roleConsent) (roleSource, error) {
	return writerKindSource(dir, meta, c, kube.ScopesStorage)
}

// planGoogleWho is who makes a plan's Google reads of one resource (ADR
// 0024 M3b.11, E4, E5): the instance's reader, before any consent; the
// writer, with the run's consent, under --yes and on the summary path; or
// nobody, the read unread. The zero value names none of the three, and a
// plan handed it refuses (internal).
type planGoogleWho int

const (
	googleReader planGoogleWho = iota + 1
	googleWriter
	googleUnread
)

// planGoogle is who makes a plan's Google reads of res (planGoogleFor): the
// reader, the writer with consent, or nobody (unread), with the reader's
// state, as readerMayRead tells it, that makes it so.
type planGoogle struct {
	who     planGoogleWho
	consent roleConsent
	state   string
	res     readerResource
}

// planConsent is the consent a plan's Google reads are handed
// (planGoogleFor): the writer's, from the command's answer m
// (writerConsent), where the plan's cluster reads are the writer's (as),
// which is so only under --yes and on the summary path after its yes, so
// the question it stands for has been answered; and none otherwise, the
// reader's and an unread plan's reads, made before any consent. It gives
// none under --plan and --confirm, whose plans the writer never reads, so
// no consent exists before --confirm's comparison or before a terminal's
// question: openRole's refusal of a zero consent stays the guard against a
// writer opened before either (ADR 0024 M3b.11, fix round 1).
func planConsent(m consentMode, as kube.Identity) roleConsent {
	if as != kube.Writer || (m != consentYes && m != consentAsk) {
		return roleConsent{}
	}
	return writerConsent(m, true)
}

// errPlanGoogleNoConsent and errPlanGoogleReaderConsent are planGoogleFor
// handed a consent that does not match who reads (planConsent): the
// writer with none, or the reader with one, made before the command's
// consent existed. Each is farcast's bug (internal), refused before
// anything is stat'ed, opened or sent.
var (
	errPlanGoogleNoConsent     = errors.New("cli: a plan's Google read as the writer was handed no consent")
	errPlanGoogleReaderConsent = errors.New("cli: a plan's Google read as the reader was handed the writer's consent")
)

// planGoogleFor is who makes a plan's Google reads of res (ADR 0024
// M3b.11), decided from the record and by stats alone, opening no key and
// sending nothing, so a --plan's digest recomputes under --confirm: the
// writer, with c, when the plan's cluster reads are the writer's (as, under
// --yes and on the summary path, after consent; E5); otherwise the reader
// where it may read res (readerMayRead); otherwise unread, with the
// reader's state (E4). c is planConsent's: the writer's consent where as is
// the writer, and none otherwise; the writer with no consent, and anything
// else with one, is refused (internal), so neither the reader's nor an
// unread plan's decision carries a consent. An error telling the reader's
// state is returned as it is.
func planGoogleFor(dir config.Dir, meta *config.InstanceMetadata, as kube.Identity, c roleConsent, res readerResource) (planGoogle, error) {
	if as == kube.Writer {
		if !c.Given() {
			return planGoogle{}, errPlanGoogleNoConsent
		}
		return planGoogle{who: googleWriter, consent: c, res: res}, nil
	}
	if c.Given() {
		return planGoogle{}, errPlanGoogleReaderConsent
	}
	state, err := readerMayRead(dir, meta, res)
	if err != nil {
		return planGoogle{}, err
	}
	if state != "" {
		return planGoogle{who: googleUnread, state: state, res: res}, nil
	}
	return planGoogle{who: googleReader, res: res}, nil
}

// unread reports whether the plan reads nothing of its resource.
func (g planGoogle) unread() bool { return g.who == googleUnread }

// errNoPlanGoogle is a plan's Google read handed no decision of who makes
// it, or one that makes none: farcast's bug (internal).
var errNoPlanGoogle = errors.New("cli: a plan's Google read names no identity to read as")

// source is the role source a plan's Google reads of g's resource are made
// as, through planck (kube.ScopesRegistry): the reader's (planSource) or
// the writer's, with g's consent (writerSource). An unread g has none.
func (g planGoogle) source(dir config.Dir, meta *config.InstanceMetadata) (roleSource, error) {
	switch g.who {
	case googleReader:
		return planSource(dir, meta)
	case googleWriter:
		return writerSource(dir, meta, g.consent)
	}
	return roleSource{}, errNoPlanGoogle
}

// storageSource is source's storage twin (kube.ScopesStorage): the
// reader's (storagePlanSource) or the writer's, with g's consent
// (storageWriterSource). An unread g has none.
func (g planGoogle) storageSource(dir config.Dir, meta *config.InstanceMetadata) (roleSource, error) {
	switch g.who {
	case googleReader:
		return storagePlanSource(dir, meta)
	case googleWriter:
		return storageWriterSource(dir, meta, g.consent)
	}
	return roleSource{}, errNoPlanGoogle
}

// identity is the identity g's reads are made as, as a text names it:
// "reader" or "writer".
func (g planGoogle) identity() string {
	if g.who == googleWriter {
		return string(kube.Writer)
	}
	return string(kube.Reader)
}

// errNoRoleSourceRecord is a role source asked for, or resolved, with no
// instance's record: farcast's bug (internal), and it names no path.
var errNoRoleSourceRecord = errors.New("cli: a role source needs the instance's record")

// Kind is the identity the source names, so a test's opener can record
// which identity each provider was opened as; zero for the zero source.
func (s roleSource) Kind() roleSourceKind {
	if s.p == nil {
		return 0
	}
	return s.p.kind
}

// Consent is the writer's consent the source carries: zero for sourcePlan,
// sourceStorageRead and the zero source.
func (s roleSource) Consent() roleConsent {
	if s.p == nil {
		return roleConsent{}
	}
	return s.p.consent
}

// Identity is the instance's identity the source presents (ADR 0024
// M3b.11): kube.Reader for a plan's reads and a storage read, kube.Writer
// for the writer's calls, and "" for the zero source. The kinds keep their
// names, so a journal keyed on the kind keeps its shape.
func (s roleSource) Identity() kube.Identity {
	switch s.Kind() {
	case sourcePlan, sourceStorageRead:
		return kube.Reader
	case sourceWriter:
		return kube.Writer
	}
	return ""
}

// credential is the source's credential, resolved now: for sourcePlan and
// sourceStorageRead the reader (ADR 0024 M3b.11), its resource checked
// again from the record (readerResourceRefused), then openRole for
// kube.Reader, for the kind's purpose, on the route the record names for the
// reader; for sourceWriter the writer, through openRole with the source's
// consent, on the route the record names, after the writer's gate is
// checked again (googleWriterRefused). A kind that names no identity is
// farcast's bug (internal). Every refusal of a key or of a role matches
// errCredentialMissing.
func (s roleSource) credential() (kube.Credential, error) {
	if s.p == nil || s.p.meta == nil {
		return kube.Credential{}, errNoRoleSourceRecord
	}
	d := s.p
	name := d.meta.Name
	switch d.kind {
	case sourcePlan, sourceStorageRead:
		if err := readerResourceRefused(d.meta, d.res); err != nil {
			return kube.Credential{}, err
		}
		return openRole(clusterRef{Dir: d.dir, Meta: d.meta, Identity: kube.Reader}, d.kind.purpose())
	case sourceWriter:
		if err := googleWriterRefused(name, d.meta); err != nil {
			return kube.Credential{}, err
		}
		return openRole(clusterRef{Dir: d.dir, Meta: d.meta, Identity: kube.Writer, Consent: d.consent}, purposeWrite)
	}
	return kube.Credential{}, fmt.Errorf("cli: a role source of kind %s names no identity", d.kind)
}

// tokens is the source resolved (ADR 0024 M3b.9): its credential, then
// kube.TokenSourceFor with the source's scopes, which refuses a key whose
// email is not GenerateAccessTokenPath's shape (the design's §14 departure
// 5). Only defaultProviderOpener and, since M3b.10, resolveStorageTokens
// call it.
//
// A refusal of the resolution says nothing of what was sent: it is reached
// at a command's registry step or, since M3b.10, at a storage open, after
// the command may have sent requests (the writer's cluster reads under
// --yes, a plan's reads as the reader, a storage read before a write), so
// kube's "; nothing was sent", true of kube's own call alone, is dropped
// from it (sentNothingUnsaid), as clusterEndpoint drops it from the
// writer's, and the refusal keeps its sentinels, and so its kind.
func (s roleSource) tokens() (*kube.RoleTokens, error) {
	cred, err := s.credential()
	if err != nil {
		return nil, sentNothingUnsaid(err)
	}
	rt, err := kube.TokenSourceFor(cred, s.scopes())
	if err != nil {
		return nil, sentNothingUnsaid(err)
	}
	return rt, nil
}

// scopes is the consumer's scopes the source was built for; the zero
// Scopes, which kube.TokenSourceFor refuses, for the zero source.
func (s roleSource) scopes() kube.Scopes {
	if s.p == nil {
		return 0
	}
	return s.p.scopes
}

// sentNothingUnsaid is err with a trailing nothingSent dropped from its text
// and every sentinel it matches kept (it wraps err), or err itself when its
// text does not end so.
func sentNothingUnsaid(err error) error {
	msg := err.Error()
	if !strings.HasSuffix(msg, nothingSent) {
		return err
	}
	return refuse(err, "%s", strings.TrimSuffix(msg, nothingSent))
}

// roleSourceText is what a role source formats as, but for its kind.
const roleSourceText = "role source (%s)"

// String is the source's kind alone.
func (s roleSource) String() string { return fmt.Sprintf(roleSourceText, s.Kind()) }

// GoString is String, for %#v.
func (s roleSource) GoString() string { return s.String() }

// Format is String under every verb fmt hands it (all but %T and %p).
func (s roleSource) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, s.String()) }

// LogValue is String for slog.
func (s roleSource) LogValue() slog.Value { return slog.StringValue(s.String()) }
