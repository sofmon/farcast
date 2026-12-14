package cli

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
)

// roleSourceKind is which Google identity a planck provider or a storage
// session is opened as (ADR 0024 M3b.9, M3b.10): the plan's reads, the
// writer's calls, or a storage read made before any consent.
type roleSourceKind int

const (
	// sourcePlan is the identity of a plan's Google reads (design D5): the
	// registry's lookups, the project's number, and the repository's and
	// the bucket's IAM policies (the bucket's, and its labels, through
	// storagePlanSource, a storage call and not a planck one, since M3b.10),
	// whenever they are made, under --plan, under --confirm, in a terminal
	// before the question, and after consent under --yes or on the summary
	// path. On the Google-made-key route it is the installer's key, read
	// through loadInstallerKey, never through openRole, which refuses a
	// writer with no consent, and never counted by installerKeyRead, which
	// is the writer's; on the certificate route it is refused
	// (googlePlanRefused) until M3b.11, whose reads are the reader's.
	sourcePlan roleSourceKind = iota + 1
	// sourceWriter is the identity of planck's writes, of the pushes (the
	// registry ensure, its pull grant and the push token) and, since
	// M3b.10, of storage's writes: the instance's writer, through openRole
	// with the command's consent, which is never zero: the installer's key
	// on the Google-made-key route and the federated writer on the
	// certificate route.
	sourceWriter
	// sourceStorageRead is the identity of a storage read made before any
	// consent (ADR 0024 M3b.10): storage ls, storage usage, storage cp's
	// download, secret ls, storage rm's bucket check and -r listing, secret
	// rm's existence check, storage key rekey's listing, and release's
	// gate. On the Google-made-key route it is the installer's key, read as
	// sourcePlan reads it, never through openRole and never counted by
	// installerKeyRead; on the certificate route it is refused
	// (googleAPIRefused, msgStorageReadFromM3b11) until M3b.11, whose reads
	// are the reader's.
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

// refused is the kind's refusal of meta's route, from the record alone and
// before anything is read: a plan's reads in googlePlanRefused's words, a
// storage read in googleAPIRefused's, and the writer's calls in
// googleWriterRefused's. A kind that names no identity is farcast's bug
// (internal).
func (k roleSourceKind) refused(name string, meta *config.InstanceMetadata) error {
	switch k {
	case sourcePlan:
		return googlePlanRefused(name, meta)
	case sourceStorageRead:
		return googleAPIRefused(name, meta)
	case sourceWriter:
		return googleWriterRefused(name, meta)
	}
	return fmt.Errorf("cli: a role source of kind %s names no identity", k)
}

// roleSource names the Google identity a planck provider or a storage
// session is opened as (ADR 0024 M3b.9, M3b.10): the instance's record and
// its directory, the kind, the writer's consent (zero for sourcePlan and
// sourceStorageRead) and the consumer's scopes (kube.ScopesRegistry for
// planck, N9; kube.ScopesStorage for storage). It carries no key material:
// it is built only by readKindSource and writerKindSource (planSource,
// writerSource and their storage twins), which make every refusal the
// record or this machine decides, eagerly, at the call site and before the
// opener, so a test's opener meets each of them as the real one does; the
// token source is built only when the real opener or the storage resolver
// resolves it (tokens), which reads credentials.yaml again, or opens the
// writer's keys, then. A test's opener never resolves it, so the fixture
// keys kube.TokenSourceFor refuses never reach it. The eager checks, the
// refusals' texts and the resolution all name the instance the record names
// (meta.Name), so the key the eager check passed is the one the resolution
// reads.
//
// One provider is opened per source resolved, and each resolution is one
// token source: on the certificate route the writer's exchange is shared
// per role per process (roleCredentials), and each provider impersonates
// once. Its contents are held behind a pointer, as kube.RoleTokens holds
// its own, so a print that consults none of its methods (%p, or a
// roleSource that is an unexported field of a struct printed with %v or
// %+v) shows an address and nothing of the record's directory; %T prints
// the type's name alone; every other verb, and slog, print
// "role source (<kind>)". The zero roleSource
// names no identity: its Kind and Consent are zero, and it never resolves.
type roleSource struct{ p *roleSourceData }

// roleSourceData is what a roleSource holds.
type roleSourceData struct {
	dir     config.Dir
	meta    *config.InstanceMetadata
	kind    roleSourceKind
	consent roleConsent
	scopes  kube.Scopes
}

// readKindSource is the role source of a read made before any consent, of
// kind (sourcePlan or sourceStorageRead), for the instance meta names, with
// the consumer's scopes s, refused before anything is opened in the kind's
// order: the record's route (the kind's refused, so on the certificate route
// a plan's reads in googlePlanRefused's words and a storage read in
// googleAPIRefused's, and on every other route but the Google-made-key route
// in googleAPIRefused's), each before credentials.yaml is read, and then a
// credentials.yaml that is missing, unreadable, holds a blank key or does
// not parse, in loadInstallerKey's words. The key it read is only checked,
// never kept.
func readKindSource(dir config.Dir, meta *config.InstanceMetadata, kind roleSourceKind, s kube.Scopes) (roleSource, error) {
	if meta == nil {
		return roleSource{}, errNoRoleSourceRecord
	}
	if err := kind.refused(meta.Name, meta); err != nil {
		return roleSource{}, err
	}
	if _, err := loadInstallerKey(dir, meta.Name); err != nil {
		return roleSource{}, err
	}
	return roleSource{&roleSourceData{dir: dir, meta: meta, kind: kind, scopes: s}}, nil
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
// (sourcePlan, kube.ScopesRegistry) for the instance meta names
// (readKindSource).
func planSource(dir config.Dir, meta *config.InstanceMetadata) (roleSource, error) {
	return readKindSource(dir, meta, sourcePlan, kube.ScopesRegistry)
}

// writerSource is the role source of the writer's Google calls through
// planck and the registry (sourceWriter, kube.ScopesRegistry) for the
// instance meta names, with the command's consent c (writerKindSource).
func writerSource(dir config.Dir, meta *config.InstanceMetadata, c roleConsent) (roleSource, error) {
	return writerKindSource(dir, meta, c, kube.ScopesRegistry)
}

// storagePlanSource is the role source of a plan's reads of the instance's
// bucket, its labels and its IAM policy (sourcePlan, kube.ScopesStorage;
// ADR 0024 M3b.10): storage deploy's, through storage.OpenBucketGrants.
func storagePlanSource(dir config.Dir, meta *config.InstanceMetadata) (roleSource, error) {
	return readKindSource(dir, meta, sourcePlan, kube.ScopesStorage)
}

// storageReadSource is the role source of a storage read made before any
// consent (sourceStorageRead, kube.ScopesStorage; ADR 0024 M3b.10).
func storageReadSource(dir config.Dir, meta *config.InstanceMetadata) (roleSource, error) {
	return readKindSource(dir, meta, sourceStorageRead, kube.ScopesStorage)
}

// storageWriterSource is the role source of storage's writes (sourceWriter,
// kube.ScopesStorage; ADR 0024 M3b.10), with the command's consent c.
func storageWriterSource(dir config.Dir, meta *config.InstanceMetadata, c roleConsent) (roleSource, error) {
	return writerKindSource(dir, meta, c, kube.ScopesStorage)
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

// Consent is the writer's consent the source carries: zero for sourcePlan
// and for the zero source.
func (s roleSource) Consent() roleConsent {
	if s.p == nil {
		return roleConsent{}
	}
	return s.p.consent
}

// credential is the source's credential, resolved now: for sourcePlan and
// sourceStorageRead the installer's key, read again through
// loadInstallerKey after the kind's gate is checked again, and parsed (a key
// that is not a service-account key keeps kube's text, which names the
// field and never its value); for sourceWriter the writer, through openRole
// with the source's consent, on the route the record names, after the
// writer's gate is checked again. Every refusal of the key matches
// errCredentialMissing.
func (s roleSource) credential() (kube.Credential, error) {
	if s.p == nil || s.p.meta == nil {
		return kube.Credential{}, errNoRoleSourceRecord
	}
	d := s.p
	name := d.meta.Name
	switch d.kind {
	case sourcePlan, sourceStorageRead:
		if err := d.kind.refused(name, d.meta); err != nil {
			return kube.Credential{}, err
		}
		creds, err := loadInstallerKey(d.dir, name)
		if err != nil {
			return kube.Credential{}, err
		}
		cred, err := kube.ParseServiceAccountJSON([]byte(creds.ServiceAccountKey))
		if err != nil {
			return kube.Credential{}, refuse(errCredentialMissing, "%s", err)
		}
		return cred, nil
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
