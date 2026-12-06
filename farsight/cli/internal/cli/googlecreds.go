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

// roleSourceKind is which Google identity a planck provider is opened as
// (ADR 0024 M3b.9): the plan's reads or the writer's calls.
type roleSourceKind int

const (
	// sourcePlan is the identity of a plan's Google reads (design D5): the
	// registry's lookups, the project's number, and the repository's and
	// the bucket's IAM policies, whenever they are made, under --plan,
	// under --confirm, in a terminal before the question, and after
	// consent under --yes or on the summary path. On the Google-made-key
	// route it is the installer's key, read as loadGoogleKey always read
	// it, never through openRole, which refuses a writer with no consent,
	// and never counted by installerKeyRead, which is the writer's; on the
	// certificate route it is refused (googlePlanRefused) until M3b.11,
	// whose reads are the reader's.
	sourcePlan roleSourceKind = iota + 1
	// sourceWriter is the identity of planck's writes and of the pushes
	// (the registry ensure, its pull grant and the push token): the
	// instance's writer, through openRole with the command's consent, which
	// is never zero: the installer's key on the Google-made-key route and
	// the federated writer on the certificate route.
	sourceWriter
)

// String is the kind's name in a test's log.
func (k roleSourceKind) String() string {
	switch k {
	case sourcePlan:
		return "plan"
	case sourceWriter:
		return "writer"
	}
	return "none"
}

// roleSource names the Google identity a planck provider is opened as (ADR
// 0024 M3b.9): the instance's record and its directory, the kind, the
// writer's consent (zero for sourcePlan) and the consumer's scopes
// (kube.ScopesRegistry, N9). It carries no key material: it is built only
// by planSource and writerSource, which make every refusal the record or
// this machine decides, eagerly, at the call site and before the opener,
// so a test's opener meets each of them as the real one does; the token
// source is built only when the real opener resolves it (tokens), which
// reads credentials.yaml again, or opens the writer's keys, then. A test's
// opener never resolves it, so the fixture keys kube.TokenSourceFor refuses
// never reach it. The eager checks, the refusals' texts and the resolution
// all name the instance the record names (meta.Name), so the key the eager
// check passed is the one the resolution reads.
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

// planSource is the role source of a plan's Google reads (sourcePlan) for
// the instance meta names, refused, before anything is opened, exactly where
// loadGoogleKey refused them, in its order: on the certificate route in
// googlePlanRefused's words, on every other route but the Google-made-key
// route in googleAPIRefused's, and then a credentials.yaml that is missing,
// unreadable, holds a blank key or does not parse, in loadInstallerKey's
// words. The key it read is only checked, never kept.
func planSource(dir config.Dir, meta *config.InstanceMetadata) (roleSource, error) {
	if meta == nil {
		return roleSource{}, errNoRoleSourceRecord
	}
	if err := googlePlanRefused(meta.Name, meta); err != nil {
		return roleSource{}, err
	}
	if _, err := loadInstallerKey(dir, meta.Name); err != nil {
		return roleSource{}, err
	}
	return roleSource{&roleSourceData{dir: dir, meta: meta, kind: sourcePlan, scopes: kube.ScopesRegistry}}, nil
}

// writerSource is the role source of the writer's Google calls
// (sourceWriter) for the instance meta names, with the command's consent c,
// refused before anything is opened where the record's writer route is one
// whose Google calls farcast does not make (googleWriterRefused). Everything
// else the writer's open checks, c among it, is checked when the real opener
// resolves it, by openRole, after the command's consent.
func writerSource(dir config.Dir, meta *config.InstanceMetadata, c roleConsent) (roleSource, error) {
	if meta == nil {
		return roleSource{}, errNoRoleSourceRecord
	}
	if err := googleWriterRefused(meta.Name, meta); err != nil {
		return roleSource{}, err
	}
	return roleSource{&roleSourceData{dir: dir, meta: meta, kind: sourceWriter, consent: c, scopes: kube.ScopesRegistry}}, nil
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

// credential is the source's credential, resolved now: for sourcePlan the
// installer's key, read again through loadInstallerKey after the plan's
// gate is checked again, and parsed (a key that is not a service-account
// key keeps kube's text, which names the field and never its value); for
// sourceWriter the writer, through openRole with the source's consent, on
// the route the record names, after the writer's gate is checked again.
// Every refusal of the key matches errCredentialMissing.
func (s roleSource) credential() (kube.Credential, error) {
	if s.p == nil || s.p.meta == nil {
		return kube.Credential{}, errNoRoleSourceRecord
	}
	d := s.p
	name := d.meta.Name
	switch d.kind {
	case sourcePlan:
		if err := googlePlanRefused(name, d.meta); err != nil {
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
// 5). Only defaultProviderOpener calls it.
//
// A refusal of the resolution says nothing of what was sent: it is reached
// at a command's registry step, after the command may have sent requests
// (the writer's cluster reads under --yes, a plan's reads as the reader), so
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
