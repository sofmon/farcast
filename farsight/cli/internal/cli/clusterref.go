package cli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/sofmon/farcast/farsight/cli/internal/cluster"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	tkube "github.com/sofmon/farcast/technocore/kube"
)

// errCredentialMissing marks a refusal for want of a credential the call
// can use: no installer key (an instance installed with Application Default
// Credentials), a credentials.yaml that is missing, unreadable or does not
// parse, a stored key that is not a service-account key, no reader recorded
// or uploaded, a reader not yet verified read-only, a reader email that is
// not the derived one, a missing key file, or a record whose values farcast
// does not accept (checkedReader, a writer's unsafe name, or a record that
// names another instance). It is the kind credential_missing.
var errCredentialMissing = errors.New("no usable stored credential")

// clusterRef is what every command hands its cluster seam (ADR 0023 M2,
// design §2.6).
type clusterRef struct {
	Dir      config.Dir
	Meta     *config.InstanceMetadata
	Identity kube.Identity
	Warn     io.Writer // env.Err
	// Verifying lets a reader that is not yet verified read-only open (§3.5).
	// Only readerGrantCommand.newReader's default sets it, for reader grant's
	// own verifying read and reviews (§7.2).
	Verifying bool
	// Purpose is what a reader is opened for, when it is neither a read
	// command's read nor reader grant's verification: openReader sets
	// purposePlan. It is recorded by the identity seam's log in tests and
	// decides nothing else (ADR 0024 M3b.7, purposeOf).
	Purpose rolePurpose
	// Consent is the writer's consent, from writerConsent (ADR 0024 M3b.8):
	// openRole opens the writer, on any route, only with one given, and
	// refuses before anything of it is opened otherwise. A reader ignores it.
	Consent roleConsent
}

// refusal is an error whose text is exactly its message and which matches
// its sentinel with errors.Is: openCluster's refusals keep the words §3.5
// gives them, and a caller still tells them apart by sentinel.
type refusal struct {
	msg      string
	sentinel error
}

func (r *refusal) Error() string { return r.msg }
func (r *refusal) Unwrap() error { return r.sentinel }

func refuse(sentinel error, format string, a ...any) error {
	return &refusal{msg: fmt.Sprintf(format, a...), sentinel: sentinel}
}

// recordNamed refuses a record whose name is not the one the command was
// given (ADR 0023 M2.4, A18-8). Every file a command touches is under the name
// given, and openCluster builds its paths and its messages from the recorded
// one, so the two must be the same before either is used.
//
// Since ADR 0024 M3b.7 it is also where a loaded record's identity is
// gated (checkRecordIdentity): a record that names no identity route, or
// whose identity config refuses, is refused before the command uses it.
func recordNamed(meta *config.InstanceMetadata, name string) error {
	if meta.Name != name {
		return refuse(errCredentialMissing, "instance %q's record names the instance %q; farcast renders nothing from it", name, meta.Name)
	}
	return checkRecordIdentity(name, meta)
}

// The refusals of a record's identity and of the installer's key for
// Google (ADR 0024 M3b.7). None names a command: an instance an earlier
// farcast wrote is not supported, and no command would make its record one
// farcast reads. None says anything of what was sent. The record's own
// refusals (msgNoIdentityRoute, msgIdentityRefused) are given at the
// record's load, before anything is sent, and also on a record re-read
// after writes (sameRecord: storage deploy's after the bucket is minted,
// rotate's under --confirm), where nothing sent would be false (ADR 0024
// M3b.8). The refusals of the installer's key say only that the key was
// not read or not used: they are reached after a plan's reads as the
// reader; in toolchain, the route refusals before its settle and a blank
// key's after its question (its settle resolves only tags, which it
// refuses, so a mirroring run has sent nothing by either); and before
// anything is sent in release and the storage commands.
// msgInstallerKeyNone is reached only with the writer on the
// Google-made-key route: googleAPIRefused refuses every other first.
//
// Since ADR 0024 M3b.9 the certificate route's refusal of Google is two
// texts, and neither says anything of what was sent either: a plan's
// refusal may follow the reader's exchange, and the other keeps its shape.
// msgGooglePlanFromM3b11 is the plans' Google reads'
// (googlePlanRefused): the registry's lookups, the project's number and the
// IAM policies a plan reads, made as the reader from M3b.11.
// msgGoogleFromM3b10 is storage's, secrets' and release's
// (googleAPIRefused), made from M3b.10, which storage.ErrCertificateRoute
// says word for word.
const (
	msgNoIdentityRoute     = "instance %q's record names no identity route; a farcast before M3b.7 wrote it, and that is not supported"
	msgIdentityRefused     = "instance %q's record of its identity is refused (%v)"
	msgGooglePlanFromM3b11 = "instance %q's Google API reads in a plan on the certificate route are made as the reader from M3b.11; the installer's key was not read"
	msgGoogleFromM3b10     = "instance %q's Google API calls for storage, secrets and release on the certificate route are not made before M3b.10; the installer's key was not read"
	msgInstallerKeyNone    = "instance %q's record names a Google-made key for its writer, and credentials.yaml holds none (a blank key, Application Default Credentials), " +
		"which farcast does not use"
	msgGoogleUploadedKey  = "instance %q's Google API calls on the uploaded-key route are not made before M3b.17; the installer's key was not read"
	msgGooglePublicKey    = "instance %q's Google API calls on the public-key route are not made before M3b.18; the installer's key was not read"
	msgGoogleNoWriter     = "instance %q's record names no writer on this machine (%s), so its Google API calls are not made with the installer's key; the installer's key was not read"
	msgGoogleRouteNotMade = "instance %q's Google API calls on the %s route are not ones farcast makes; the installer's key was not read"
)

// checkRecordIdentity refuses a loaded record whose identity farcast does
// not read (ADR 0024 M3b.7): one that names no identity route, which a
// farcast before M3b.7 wrote, and one config.CheckedIdentity refuses, in its
// words, which name the field and never the value. Both are
// errCredentialMissing, and both quote name, the instance the operator
// gave, never the record's own name field, which is not checked here and
// may name another instance. Every command that loads a record calls it,
// through recordNamed or beside it, and so do openCluster's step 1 and
// openRole, which have no name but the recorded one; it is not in
// config.LoadInstanceMetadata, which the record's own writers use.
func checkRecordIdentity(name string, meta *config.InstanceMetadata) error {
	if meta == nil {
		return errors.New("cli: checkRecordIdentity needs the instance's record")
	}
	if _, err := config.CheckedIdentity(meta); err != nil {
		return identityRecordRefused(name, err)
	}
	return nil
}

// identityRecordRefused is err, from config.CheckedIdentity or
// config.ServiceAccountEmail, as the instance's refusal: msgNoIdentityRoute
// for config.ErrNoIdentity, and otherwise msgIdentityRefused with config's
// words, which name the field or the shape and never a value.
func identityRecordRefused(name string, err error) error {
	if errors.Is(err, config.ErrNoIdentity) {
		return refuse(errCredentialMissing, msgNoIdentityRoute, name)
	}
	return refuse(errCredentialMissing, msgIdentityRefused, name, err)
}

// googleAPIRefused refuses a call to Google's APIs the installer's key
// would make (ADR 0024 M3b.7) unless the record names this machine's writer
// on the Google-made-key route; every other is refused, kind
// credential_missing, before credentials.yaml is read:
//   - the certificate route (msgGoogleFromM3b10): storage's, secrets' and
//     release's calls are made from M3b.10 (design D5). The registry's and
//     planck's writes are the writer's there since M3b.9
//     (googleWriterRefused), and the plans' Google reads are refused in
//     their own words until M3b.11 (googlePlanRefused);
//   - the uploaded-key route, which opens from M3b.17, and the public-key
//     route, from M3b.18;
//   - none, or no writer entry: this machine's record names no writer;
//   - any other route, which CheckedIdentity leaves no record naming.
//
// Its callers since M3b.9 are the storage and secret commands
// (storageRefused), the bucket grant's open (loadGoogleKey) and release;
// toolchain's ensure and pushes are the writer's (googleWriterRefused).
// googlePlanRefused and googleWriterRefused give its words on every route
// they refuse but the certificate route.
func googleAPIRefused(name string, meta *config.InstanceMetadata) error {
	switch route := routeOf(meta, config.RoleWriter); route {
	case config.RouteGoogleMadeKey:
		return nil
	case config.RouteCertificate:
		return refuse(errCredentialMissing, msgGoogleFromM3b10, name)
	case config.RouteUploadedKey:
		return refuse(errCredentialMissing, msgGoogleUploadedKey, name)
	case config.RoutePublicKey:
		return refuse(errCredentialMissing, msgGooglePublicKey, name)
	case config.RouteNone:
		return refuse(errCredentialMissing, msgGoogleNoWriter, name, deviceAddWriter(name))
	default:
		return refuse(errCredentialMissing, msgGoogleRouteNotMade, name, route)
	}
}

// googlePlanRefused refuses a plan's Google reads (ADR 0024 M3b.9, design
// D5; sourcePlan) unless the record names this machine's writer on the
// Google-made-key route, whose installer's key makes them until M3b.11: on
// the certificate route in msgGooglePlanFromM3b11's words, the reader's
// from M3b.11, and on every other route in googleAPIRefused's, kind
// credential_missing, before credentials.yaml is read. It is also the
// top-of-Run check of the commands whose plans read Google (kernel deploy,
// storage deploy, build, run, connect's first deploy and resume, and
// redeploy), so no question is asked that its yes could not carry out.
func googlePlanRefused(name string, meta *config.InstanceMetadata) error {
	if routeOf(meta, config.RoleWriter) == config.RouteCertificate {
		return refuse(errCredentialMissing, msgGooglePlanFromM3b11, name)
	}
	return googleAPIRefused(name, meta)
}

// googleWriterRefused refuses the writer's Google calls (ADR 0024 M3b.9;
// sourceWriter): the registry ensure, its pull grant and the push token,
// made on the Google-made-key route with the installer's key and on the
// certificate route as the federated writer, after the command's consent.
// Every other route is refused in googleAPIRefused's words, kind
// credential_missing, from the record alone: the call is a Google one, so
// its words are Google's, not the writer's cluster texts
// (writerRouteRefused).
func googleWriterRefused(name string, meta *config.InstanceMetadata) error {
	if routeOf(meta, config.RoleWriter) == config.RouteCertificate {
		return nil
	}
	return googleAPIRefused(name, meta)
}

// loadGoogleKey is loadInstallerKey for a call to Google's APIs the
// installer's key makes outside planck, which since ADR 0024 M3b.9 is the
// bucket grant's open alone (storage deploy's, M3b.10's): refused first
// unless the writer is on the Google-made-key route (googleAPIRefused),
// before credentials.yaml is read. planck's reads and writes take a role
// source instead (planSource, writerSource).
func loadGoogleKey(dir config.Dir, name string, meta *config.InstanceMetadata) (*config.InstanceCredentials, error) {
	if err := googleAPIRefused(name, meta); err != nil {
		return nil, err
	}
	return loadInstallerKey(dir, name)
}

// openCluster is the one place an instance's cluster client is built (ADR
// 0023 M2, design §3.5). Its steps, in order:
//
//  1. the record must name an endpoint; for the reader, the record's values
//     must then pass checkedReader, and for the writer its name must pass
//     validateInstanceName, before any path is built from them or any of
//     them is printed (A18-8, A20-8); and the record must name its identity
//     routes, in a shape config accepts (checkRecordIdentity, ADR 0024
//     M3b.7);
//  2. cluster-ca.crt is read, if it exists; one that exists and cannot be
//     read is refused as the endpoint;
//  3. the endpoint is classified against the region and that CA
//     (kube.ParseEndpoint), refusing anything the endpoint rule does not
//     accept;
//  4. the identity's credential comes from openRole, on the route the
//     record names for the role (ADR 0024 M3b.7): for the reader on the
//     uploaded-key route, only once the record names the reader farcast
//     derives for this instance, its key is uploaded, and 'reader grant'
//     has verified it read-only (unless r.Verifying), and then reader.key;
//     on the certificate route, once the record names the reader's account
//     and 'reader grant' has verified it, this machine's reader keys, as a
//     federated credential; for the writer, only with r.Consent given (ADR
//     0024 M3b.8), on the Google-made-key route the installer's
//     service-account key in credentials.yaml, and on the certificate route
//     this machine's writer keys, as a federated credential;
//  5. cluster.Open pairs the endpoint and the credential and builds the
//     client. Nothing is sent before a method is called.
//
// Steps 1 to 3 are clusterEndpoint's, which writerReadyHere also makes for
// the writer before a command's question (ADR 0024 M3b.8), so the two
// refuse in one text and kind.
//
// Every refusal before step 5 sends nothing, but the writer's texts at steps
// 1 to 3 do not say so (ADR 0024 M3b.8), as identityStoreRefused's do not
// for the writer, since what the command sent before the writer's open
// depends on the mode:
//   - in an interactive run, a plan's reads as the reader and its
//     registry reads come before the question, and so before the writer's
//     open; since ADR 0024 M3b.9 the registry's ensure, a Google write,
//     comes only after the consent and the writer's open (realizeRegistry);
//   - under --confirm, the plan's reads and the registry's lookups precede
//     the writer's open, and nothing is ensured;
//   - under --yes, the writer opens first.
//
// The reader's keep "; nothing was sent", since the reader's open comes
// before any request. checkRecordIdentity's refusals at step 1 say nothing
// of what was sent, for either role (ADR 0024 M3b.8): they are the record's
// own refusals, which every command gives first at the record's load
// (recordNamed), before anything is sent, but recordNamed also runs on a
// record re-read after writes (sameRecord: storage deploy's after the
// bucket is minted, rotate's under --confirm), where that would be false.
//
// Everything the writer does, its Apply included, runs in-process as the
// credential of its route: the installer's key on fallback 3, the writer's
// federated credential on the certificate route. On the certificate route
// each role's first call exchanges its leaf at Google's STS, then
// impersonates its account at IAM Credentials, before the API server.
func openCluster(r clusterRef) (*cluster.Client, error) {
	if r.Meta == nil {
		return nil, errors.New("cli: openCluster needs the instance's record")
	}
	// 1 to 3.
	ep, err := clusterEndpoint(r.Dir, r.Meta, r.Identity)
	if err != nil {
		return nil, err
	}
	// 4.
	cred, err := openRoleAt(r, ep.Mode, purposeOf(r))
	if err != nil {
		return nil, err
	}
	// 5.
	return cluster.Open(kube.Config{Endpoint: ep, Credential: cred, Identity: r.Identity}, r.Warn)
}

// clusterEndpoint is openCluster's steps 1 to 3 for the identity id (ADR
// 0024 M3b.8): what of the record and this machine's files the open of
// meta's cluster client checks before any credential is opened. It reads
// the record and the public cluster-ca.crt only: it opens no key, reads no
// credentials.yaml, makes no request, caches nothing and takes no lock.
// writerReadyHere makes it for the writer before a command's question, so
// a refusal here comes before the question there, in the open's own words
// and kind. Its refusals, in order:
//
//  1. a record that names no endpoint (msgNoEndpoint), kind
//     endpoint_refused, never not_connected, which means no FatLine is
//     recorded; for the reader, a record whose values checkedReader
//     refuses, and for the writer a name validateInstanceName refuses
//     (msgUnsafeRecord), each before any path is built from it or it is
//     printed but quoted (A18-8, A20-8); and a record whose identity
//     checkRecordIdentity refuses;
//  2. a cluster-ca.crt that exists and cannot be read (msgClusterCAUnread),
//     refused as the endpoint, never read as absent: named relative to the
//     instance, with the system's error alone (errors.As to *fs.PathError,
//     then its Err), never the read's own text, which quotes the absolute
//     path and with it this machine's home directory;
//  3. an endpoint kube.ParseEndpoint refuses against the region and that
//     CA, kind endpoint_refused.
//
// The reader's refusals at the no-endpoint and cluster-ca.crt steps end
// "; nothing was sent", as kube's endpoint refusals do; the writer's do not
// (openCluster's doc says why): for the writer that tail is trimmed from
// kube's text, as meteredReaderNote trims it, with the kind unchanged.
func clusterEndpoint(dir config.Dir, meta *config.InstanceMetadata, id kube.Identity) (kube.Endpoint, error) {
	if meta == nil {
		return kube.Endpoint{}, errors.New("cli: clusterEndpoint needs the instance's record")
	}
	name := meta.Name
	tail := nothingSent
	if id == kube.Writer {
		tail = ""
	}

	// 1. This is endpoint_refused, never not_connected, which means no
	// FatLine is recorded.
	if meta.Endpoint == "" {
		return kube.Endpoint{}, refuse(kube.ErrEndpointRefused, msgNoEndpoint+tail, name)
	}
	// A read command calls this with the record as it was read, so a hostile
	// name, project or key id is refused here, quoted, before the name
	// becomes a path or anything recorded is printed.
	switch id {
	case kube.Reader:
		if _, _, _, err := checkedReader(meta); err != nil {
			return kube.Endpoint{}, err
		}
	case kube.Writer:
		// The writer reads credentials.yaml under the recorded name: one
		// that is not a name install accepts ("../other", a control
		// character) never becomes a path, and is printed only quoted.
		if validateInstanceName(name) != nil {
			return kube.Endpoint{}, refuse(errCredentialMissing, msgUnsafeRecord, name, "name", name)
		}
	}
	if err := checkRecordIdentity(name, meta); err != nil {
		return kube.Endpoint{}, err
	}
	// 2.
	ca, ok, err := dir.LoadClusterCA(name)
	if err != nil {
		var pe *fs.PathError
		if !errors.As(err, &pe) {
			return kube.Endpoint{}, refuse(kube.ErrEndpointRefused, msgClusterCAUnread+tail, name, "an error that names no file")
		}
		return kube.Endpoint{}, refuse(kube.ErrEndpointRefused, msgClusterCAUnread+tail, name, pe.Err)
	}
	if !ok {
		ca = nil
	}
	// 3.
	ep, err := kube.ParseEndpoint(meta.Endpoint, meta.Region, ca)
	if err != nil {
		if id == kube.Writer && errors.Is(err, kube.ErrEndpointRefused) {
			return kube.Endpoint{}, refuse(kube.ErrEndpointRefused, "%s", strings.TrimSuffix(err.Error(), nothingSent))
		}
		return kube.Endpoint{}, err
	}
	return ep, nil
}

// clusterEndpoint's own refusals, each the instance and, for the reader,
// nothingSent after it: msgNoEndpoint, a record that names no endpoint;
// msgClusterCAUnread, a cluster-ca.crt that exists and cannot be read, and
// the system's error.
const (
	msgNoEndpoint      = "instance %q records no cluster endpoint; 'farcast install' records one"
	msgClusterCAUnread = "instance %q's cluster-ca.crt exists and cannot be read (%v)"
	nothingSent        = "; nothing was sent"
)

// writerCredential is the writer's credential, as openCluster's step 4
// opens it: openRole for kube.Writer, with r.Consent as given, so a ref
// with none is refused (ADR 0024 M3b.8). The walk probes call it.
func writerCredential(r clusterRef) (kube.Credential, error) {
	r.Identity, r.Verifying = kube.Writer, false
	return openRole(r, purposeWrite)
}

// loadInstallerKey reads the installer's service-account key from the
// instance's credentials.yaml, for the writer on fallback 3
// (installerKeyCredential) and for what a command reads from Google with it
// (ADR 0023 M2.6, A23-24), so the two refuse with one text. That file holds
// the private key and nothing else of note, so no refusal quotes it: a file
// that does not parse is named by config.ParseFault's fault and position,
// never by the YAML library's text, which can echo the source lines. A
// missing, unreadable or unparsable file, and a blank key (an instance
// installed with Application Default Credentials, which
// config.LoadInstanceCredentials refuses as config.ErrNoServiceAccountKey),
// are each refused with errCredentialMissing, before anything is opened
// with the key.
//
// Since ADR 0024 M3b.7 the blank key's refusal names no command: the
// 'farcast release' it named until then refuses such an instance at the
// same load (msgInstallerKeyNone).
//
// Since M3b.8 none of its refusals says anything of what was sent, for the
// writer or for Google: a plan's reader may have read the cluster before
// this load (build's, kernel deploy's and storage deploy's, under --plan,
// --confirm and an interactive run with a granted reader), and the writer
// may be opened after the reader's reads.
func loadInstallerKey(dir config.Dir, name string) (*config.InstanceCredentials, error) {
	creds, err := dir.LoadInstanceCredentials(name)
	if err != nil {
		var pe *fs.PathError
		switch {
		case errors.Is(err, config.ErrNoServiceAccountKey):
			return nil, refuse(errCredentialMissing, msgInstallerKeyNone, name)
		case errors.Is(err, fs.ErrNotExist):
			return nil, refuse(errCredentialMissing, msgInstallerKeyMissing, name, name)
		case errors.As(err, &pe):
			// The system's error alone: the path is the instance's own.
			return nil, refuse(errCredentialMissing, msgInstallerKeyUnreadable, name, pe.Err)
		}
		fault, ok := config.ParseFault(err)
		if !ok {
			fault = "a YAML error"
		}
		return nil, refuse(errCredentialMissing, msgInstallerKeyUnparsable, name, fault)
	}
	return creds, nil
}

// The installer's key refusals (loadInstallerKey). msgInstallerKeyMissing is
// also writerReadyHere's, before a question, from a stat (ADR 0024 M3b.8).
const (
	msgInstallerKeyMissing    = "instances/%s/credentials.yaml is missing; this machine holds no installer key for instance %q"
	msgInstallerKeyUnreadable = "instance %q's credentials.yaml cannot be read (%v)"
	msgInstallerKeyUnparsable = "instance %q's credentials.yaml does not parse (%s)"
)

// readerCredential is the reader's credential, as openCluster's step 4
// opens it against ep: openRole for kube.Reader, on the route the record
// names. The walk probes call it.
func readerCredential(r clusterRef, ep kube.Endpoint) (kube.Credential, error) {
	r.Identity = kube.Reader
	return openRoleAt(r, ep.Mode, purposeOf(r))
}

// loopbackReaderDomain is the pattern of a loopback (test) reader's email
// domain: one or more DNS labels (lowercase letters, digits and interior
// hyphens) under .invalid, where kube's pairing rule puts every loopback
// identity. It is the same pattern the reader's RBAC renderers accept
// (readerSubjectShape), so a recorded domain holding a quote, a $( or a
// space is never the derived reader, and nothing is printed from it.
const loopbackReaderDomain = `(?:[a-z0-9](?:[a-z0-9-]*[a-z0-9])?\.)+invalid`

var loopbackReaderDomainShape = regexp.MustCompile(`^` + loopbackReaderDomain + `$`)

// derivedReader reports whether email is the reader farcast derives for the
// instance, and names that reader for a refusal. In Google mode it is exactly
// readerEmail(name, project). In loopback mode, a test cluster's, it is
// readerName(name) at a name under .invalid (loopbackReaderDomain), the only
// emails a loopback endpoint pairs with.
func derivedReader(email, name, project string, mode kube.Mode) (derived string, ok bool) {
	if mode != kube.ModeLoopback {
		derived = readerEmail(name, project)
		return derived, email == derived
	}
	derived = readerName(name) + "@<a name under .invalid>"
	local, domain, found := strings.Cut(email, "@")
	return derived, found && local == readerName(name) && loopbackReaderDomainShape.MatchString(domain)
}

// msgReaderIAMRefused is what a 403 the reader met at the cluster's endpoint,
// rather than in Kubernetes' RBAC, says to do (design §8.1). The 2026-11-16
// probe walk saw the endpoint's IAM refusal as a 403 whose body is an HTML
// page, not a Kubernetes Status, as forbiddenByRBAC tells it (design A22-4).
// That was for an account holding no role; no reader could be set up there.
const msgReaderIAMRefused = "the cluster's endpoint refused the identity (IAM); if the reader was just set up, IAM changes can take 7 minutes or longer, otherwise check the Cloud Shell step"

// readerRefused is err with one sentence appended when the cluster refused
// the reader of the instance meta records (403, tkube.ErrForbidden; design
// §8.1, A18-10): an RBAC refusal, a 403 whose body is a Kubernetes Status,
// says what 'farcast reader grant' does for it: run it, where this machine
// opens the writer, which it opens first; otherwise that it binds the
// reader again, and when (writerStep, ADR 0024 M3b.7). The reader that met
// the 403 was verified already (openRole refuses one that was not), so it
// is the reader's binding that reader grant applies again. Any other 403 is
// the endpoint's IAM. Every other error, nil included, is returned as it
// is, and the result still matches everything err did. Only the read
// commands and readerPhase, for a plan's reads, call it, which read as the
// reader and hold the instance's record; a writer's 403 is writerRefused's.
func readerRefused(err error, meta *config.InstanceMetadata) error {
	if !errors.Is(err, tkube.ErrForbidden) {
		return err
	}
	if forbiddenByRBAC(err) {
		if !writerOpensHere(meta) {
			return fmt.Errorf("%w; 'farcast reader grant %s' binds the reader again%s", err, meta.Name, writerStep(meta))
		}
		return fmt.Errorf("%w; run 'farcast reader grant %s'", err, meta.Name)
	}
	return fmt.Errorf("%w; %s", err, msgReaderIAMRefused)
}

// readerPhaseError is an error a plan's reader read returned, under --plan
// or in --confirm's recomputation (ADR 0023 M2.6, A23-22): readerPhase made
// it, and its text already says what the reader's refusal needs. Its Error
// and Unwrap are its error's, so it is matched and kinded as that error is;
// it only tells writerRefused that the writer did not meet it.
type readerPhaseError struct{ err error }

func (e *readerPhaseError) Error() string { return e.err.Error() }
func (e *readerPhaseError) Unwrap() error { return e.err }

// readerPhase is err, an error a plan's read as the reader of the instance
// meta records returned, marked as the reader's (A23-22): readerRefused's
// sentence for a 403, which names 'farcast reader grant' or the endpoint's
// IAM, and never the installer's account, which writerRefused would
// otherwise append. nil is returned as nil.
func readerPhase(err error, meta *config.InstanceMetadata) error {
	if err == nil {
		return nil
	}
	return &readerPhaseError{readerRefused(err, meta)}
}

// planRead is the error a plan's read returned, as its command reports it
// (A23-22), keyed on who made the read, as, which each command threads from
// where it opened the reader or the writer (ADR 0024 M3b.8): a read as the
// reader of the instance meta records, under --plan and --confirm and in an
// interactive run with a reader 'reader grant' verified (N1), is
// readerPhase's; a read as the writer, under --yes or on an interactive
// run's summary path after its yes (askSummary), is returned as it is, for
// writerRefused to say whose it was. meta is not used then, and a writer's
// best-effort read may pass nil.
func planRead(as kube.Identity, err error, meta *config.InstanceMetadata) error {
	if as == kube.Writer {
		return err
	}
	return readerPhase(err, meta)
}

// writerRefused is err with one sentence appended when the cluster refused
// the instance's writer service account (403, tkube.ErrForbidden; ADR 0023
// M2.5, A20-9; ADR 0024 M3b.8 names it by its role, the installer's key on
// fallback 3 and the writer's account on the certificate route alike): an
// RBAC refusal, a 403 whose body is a Kubernetes Status, or any other 403,
// which is the endpoint's IAM.
// Each writing command applies it once, to the error its Run returns; nothing
// else does, and classified never appends it. Every other error, nil
// included, is returned as it is, and so is any error when meta is nil (a
// command that failed before it read the record reached no cluster), and any
// a plan's reader met (readerPhaseError), which says whose it was already.
// The 2026-11-16 probe walk saw the endpoint's IAM refusal, for an account
// holding no role, as a 403 whose body is an HTML page, not a Status (design
// A22-4); the installer's own IAM refusal was not seen. Since ADR 0023 M2.7
// an apply's 403 carries tkube.ErrForbidden, so the writer's sentence applies
// to applies too.
func writerRefused(err error, meta *config.InstanceMetadata) error {
	// A plan's reader met it, and readerPhase already said whose it was.
	var reader *readerPhaseError
	if meta == nil || errors.As(err, &reader) || !errors.Is(err, tkube.ErrForbidden) {
		return err
	}
	if forbiddenByRBAC(err) {
		return fmt.Errorf("%w; the cluster refused instance %q's writer service account (RBAC); check that it still holds roles/container.admin in project %q", err, meta.Name, meta.Project)
	}
	return fmt.Errorf("%w; the cluster's endpoint refused instance %q's writer service account (IAM); check that it still holds roles/container.admin in project %q", err, meta.Name, meta.Project)
}

// namespaceRefused is readerRefused for a namespace world marks as one the
// reader may not read (P5, A18-1), with the remedy that works for it. The
// reader is bound in farcast-system and the namespaces this machine records
// as metered only (P3), so for an RBAC 403 in any other namespace 'reader
// grant' binds nothing; 'kernel meter', which meters it and binds the reader
// beside the kernel once 'reader grant' recorded its scope, does. 'kernel
// meter' opens the writer, so where this machine does not open it
// (writerOpensHere, ADR 0024 M3b.7) the sentence says what it does and when
// (writerStep) instead of naming it as a step to run. A recorded namespace
// refused by RBAC lost or never got its binding, which 'reader grant'
// applies again, and any other 403 is the endpoint's IAM, whatever the
// namespace: both are readerRefused's.
func namespaceRefused(err error, name, ns string, meta *config.InstanceMetadata) error {
	if forbiddenByRBAC(err) && (meta.Kernel == nil || !slices.Contains(meta.Kernel.Namespaces, ns)) {
		if !writerOpensHere(meta) {
			return fmt.Errorf("%w; the reader may read only farcast-system and the namespaces this machine records as metered: "+
				"'farcast kernel meter %s %s' meters %s and binds the reader there%s", err, name, ns, ns, writerStep(meta))
		}
		return fmt.Errorf("%w; the reader may read only farcast-system and the namespaces this machine records as metered: "+
			"run 'farcast kernel meter %s %s', which meters %s and binds the reader there", err, name, ns, ns)
	}
	return readerRefused(err, meta)
}

// forbiddenByRBAC reports whether any error in err's tree is a 403 whose body
// was a Kubernetes Status (kube.APIError.KubernetesStatus): the API server's
// RBAC refused it, not the endpoint in front of it. It walks the whole tree,
// so a 403 among several namespaces' failures is found whatever came first.
func forbiddenByRBAC(err error) bool {
	if ae, ok := err.(*kube.APIError); ok && ae.Status.Code == http.StatusForbidden && ae.KubernetesStatus {
		return true
	}
	switch u := err.(type) {
	case interface{ Unwrap() error }:
		if inner := u.Unwrap(); inner != nil {
			return forbiddenByRBAC(inner)
		}
	case interface{ Unwrap() []error }:
		for _, inner := range u.Unwrap() {
			if forbiddenByRBAC(inner) {
				return true
			}
		}
	}
	return false
}
