package cli

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"sync"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
)

// The one role opener (ADR 0024, the M3b plan's M3b.7 and M3b.8). Every
// cluster client a command builds takes its credential from openRole, on the
// route the instance's record names for the role (config.Identity.Roles):
//
//   - the reader on the certificate route: this machine's reader keys in the
//     instance's identity store (devicekey, opened for a read), exchanged at
//     Google's STS for a federated token, then impersonating the reader's
//     service account (kube.NewFederatedCredential);
//   - the reader on fallback 2, uploaded_key: reader.key, as since ADR 0023
//     M2.3;
//   - the writer, only with the command's consent (clusterRef.Consent, from
//     writerConsent; M3b.8): refused before anything of it is opened
//     without one; then on the certificate route this machine's writer keys,
//     opened for a write (OpenForWrite, which may renew the writer's leaf),
//     exchanged and impersonating the writer's service account as the
//     reader's are; and on fallback 3, google_made_key, the installer's key
//     in credentials.yaml, as since ADR 0023 M2.5, read only then;
//   - every other route of either role is refused, and each refusal says
//     what is so: the writer on the uploaded-key route opens from M3b.17 and
//     on the public-key route from M3b.18, as the reader on the public-key
//     route does; the reader on none names 'reader init'; the writer on none
//     says this machine's record names no writer, and that 'device add'
//     adds it, from M3b.16; and any other route is one farcast does not
//     open. The reader's refusals of a route farcast does not open
//     (public_key, or any other) and the certificate route's refusals of the
//     reader's record and store add that nothing was sent; the reader on
//     none keeps its text from before M3b.7, which names 'reader init', and
//     a reader not yet verified, on either route it opens, is told what
//     'reader grant' does for it (grantRemedy), neither adding it; the
//     writer's refusals, on either route it opens, say nothing of what was
//     sent, since a plan's --confirm and an interactive run open the writer
//     after the reader's reads; and the installer key's refusals
//     (loadInstallerKey), the writer's on fallback 3 and Google's calls'
//     alike, say nothing of it either, since a plan's reader may have read
//     the cluster before them.
//
// This file and cli/enrolverify.go are the only cli files that import
// devicekey (devicekey/custody_scan_test.go's custodyImporters). It opens
// the reader's keys through the store's Open, RoleState (the reader's, a
// stat) and OpenForRead. Before a command's question it opens the store
// and asks RoleState for the writer's state too (writerReadyHere), a stat
// that opens no key; the writer's keys it opens only through OpenForWrite,
// after consent. It names two of devicekey's watched functions, each at
// one site the custody scan lists (custodyCallers): GiveConsent in
// writerConsent, the one place a command's answer becomes the writer's
// consent, and OpenForWrite in certificateWriterCredential.

// rolePurpose is what a role is opened for. The test seam's log records it;
// it decides nothing else.
type rolePurpose string

// The purposes.
const (
	purposeRead   rolePurpose = "read"   // a read command's reads (world, ps, costs, usage, logs)
	purposePlan   rolePurpose = "plan"   // a plan's reads as the reader, before its answer
	purposeVerify rolePurpose = "verify" // reader grant's verifying read and reviews
	purposeWrite  rolePurpose = "write"  // a writing command's cluster calls
	purposeState  rolePurpose = "state"  // either role's state, told by a stat (instances, a plan's gate, writerReadyHere)
)

// identityStore is the part of devicekey's Store the certificate route
// uses: RoleState, which stats one role's directories and opens no key, and
// is asked for the reader's state (certificateReaderState) and, before a
// command's question, for the writer's (writerReadyHere; ADR 0024 M3b.8),
// the writer's store being opened for that stat before consent;
// OpenForRead, which opens the reader's keys and may renew its leaf
// (openRole); and OpenForWrite, which opens the writer's keys, only with a
// consent given, and may renew the writer's leaf (ADR 0024 M3b.8,
// certificateWriterCredential), the only way the writer's keys are opened.
// The reader's RoleState and OpenForRead judge the reader role by the same
// check, and neither looks at the writer's directories beyond the store's
// open; OpenForWrite refuses a zero consent before it opens or stats
// anything.
type identityStore interface {
	RoleState(r devicekey.Role) error
	OpenForRead(rnd io.Reader, now time.Time) (devicekey.Identity, error)
	OpenForWrite(c devicekey.Consent, rnd io.Reader, now time.Time) (devicekey.Identity, error)
}

// roleConsent is the consent a command gave its writer (ADR 0024 M3b.8):
// devicekey's own Consent, whose zero value is none, carried by
// clusterRef.Consent to openRole. The alias keeps devicekey's import in this
// file alone.
type roleConsent = devicekey.Consent

// writerConsent is the one place a command's answer becomes its writer's
// consent (ADR 0024 M3b.8, Q24): --confirm (consentConfirm), called only
// once the recomputed plan matched the digest given, is ConsentConfirmed; a
// terminal's yes (consentAsk and answered) is ConsentAnswered; --yes
// (consentYes) is ConsentYes; anything else, --plan and an unanswered or
// declined question among it, is no consent, under which openRole refuses
// the writer before anything of it is opened. It maps the mode only:
// --yes's own limits (ADR 0023 Choices 6, --yes widens nothing) stay in
// each command's --yes refusals. reader grant, git-credential set and rm
// and storage deploy --grant-bucket refuse --yes before anything is
// opened; run at the spending limit refuses it after the writer has
// applied and read the fetch Job and computed the deploy plan, before any
// deploy write; and --embedded's skew refusal comes after the plan's reads
// (the writer's, under --yes), before anything is pushed or written. "--yes
// never selects fallback 3" is install's choice of route (M3b.14), and
// opening a recorded Google-made-key writer under --yes widens nothing. It
// is the only devicekey.GiveConsent site (devicekey/custody_scan_test.go's
// custodyCallers).
func writerConsent(m consentMode, answered bool) roleConsent {
	var k devicekey.ConsentKind
	switch {
	case m == consentConfirm:
		k = devicekey.ConsentConfirmed
	case m == consentAsk && answered:
		k = devicekey.ConsentAnswered
	case m == consentYes:
		k = devicekey.ConsentYes
	}
	return devicekey.GiveConsent(k)
}

// The seams of the certificate route, package variables so the package's
// tests refuse them (refusingdefaults_test.go) and a test that drives the
// route sets its own. The fallback routes never call either, so no test of
// theirs, and no rehearsal, which runs cli.Main without the refusing init,
// reaches them.
//
// identityOpener opens an instance's identity store, dir, for role and
// purpose; the default is devicekey.Open, which stats only, and ignores the
// two, which a test's replacement logs. newFederation is the federation every
// certificate-route credential exchanges through: Google's hosts
// (kube.NewFederation); a test sets kube.NewLoopbackFederation over
// kubetest's fakes, never a shipped file (kube's
// TestOnlyTheRehearsalCallsNewLoopbackFederation).
var (
	identityOpener = openDeviceStore
	newFederation  = kube.NewFederation
)

// installerKeyRead is nil outside the package's tests, which set it to count
// the writer's opens on fallback 3 (ADR 0024 M3b.8): installerKeyCredential
// tells it of each, after the command's consent and before credentials.yaml
// is read, so a test shows the writer's key is never reached before
// consent.
var installerKeyRead func(clusterRef)

// openDeviceStore is identityOpener's default: devicekey.Open, which checks
// the store's and each role directory's mode by a stat and reads no file.
func openDeviceStore(dir string, _ kube.Identity, _ rolePurpose) (identityStore, error) {
	s, err := devicekey.Open(dir)
	if err != nil {
		return nil, err
	}
	return s, nil
}

// roleCacheKey names one federated credential: the identity store's
// directory and the role.
type roleCacheKey struct {
	dir  string
	role kube.Identity
}

// roleCredentials holds each certificate-route credential openRole built,
// one per role per identity store per process (design D5.1): every consumer
// of a role in one process is handed the same credential, whose copies share
// one exchange cache, so the role's leaf is exchanged once. The key routes
// are not cached: a key mints per client, as it did before M3b.7. mu is held
// across an open, so two callers at once open the store once.
var roleCredentials = struct {
	mu sync.Mutex
	m  map[roleCacheKey]kube.Credential
}{m: map[roleCacheKey]kube.Credential{}}

// configRole is a kube identity's name in the record (config.RoleReader or
// config.RoleWriter), and false for anything else.
func configRole(id kube.Identity) (string, bool) {
	switch id {
	case kube.Reader:
		return config.RoleReader, true
	case kube.Writer:
		return config.RoleWriter, true
	}
	return "", false
}

// routeOf is the route meta's identity names for role, config.RouteNone
// when it names none: a role left out is one this machine cannot act as.
func routeOf(meta *config.InstanceMetadata, role string) config.Route {
	if meta == nil {
		return config.RouteNone
	}
	if route, ok := meta.Identity.RouteOf(role); ok {
		return route
	}
	return config.RouteNone
}

// roleProvider is the provider id names for role, "" when it names none.
func roleProvider(id *config.Identity, role string) string {
	for _, r := range id.Roles {
		if r.Role == role {
			return r.Provider
		}
	}
	return ""
}

// purposeOf is what r opens its role for: the writer writes; a verifying
// reader verifies; a reader is otherwise opened for r.Purpose, or for a read
// when r names none.
func purposeOf(r clusterRef) rolePurpose {
	switch {
	case r.Identity == kube.Writer:
		return purposeWrite
	case r.Verifying:
		return purposeVerify
	case r.Purpose != "":
		return r.Purpose
	}
	return purposeRead
}

// The writer's refusals on a route this step does not open, of a record that
// names no writer this machine can act as, and of a writer asked for before
// the command's consent. They say nothing of what was sent: under --confirm
// every plan that reads the cluster is recomputed as the reader, an STS
// exchange, an IAM Credentials call and the API server's GETs among it,
// before the writer is opened. A record that names no writer is told that
// 'device add' adds it (deviceAddWriter), which works from M3b.16.
const (
	msgNoWriterRecorded     = "instance %q's record names no writer on this machine; %s"
	msgWriterPublicKey      = "instance %q's writer on the public-key route opens from M3b.18"
	msgWriterUploadedKey    = "instance %q's writer on the uploaded-key route opens from M3b.17"
	msgWriterRouteNotOpened = "instance %q's writer on the %s route is not one farcast opens"
	// msgWriterNoConsent is a writer asked for with no consent: farcast's
	// own bug, kind internal, never an answer the operator gave.
	msgWriterNoConsent = "instance %q's writer was asked for before the command's consent; nothing of it was opened"
)

// deviceAddWriter is the remedy of a machine that holds no writer for
// instance name (the plan's §11 gap 13): 'device add' adds the writer role,
// from M3b.16, when it is built. "it" is the writer.
func deviceAddWriter(name string) string {
	return fmt.Sprintf("'farcast device add %s --role writer' adds it, from M3b.16", name)
}

// The reader's refusals on a route M3b.7 does not open, and of a record that
// names no reader or one not yet verified. Each is met where the reader is
// opened, and every command opens it before it sends anything: a read
// command and a plan (under --plan and --confirm) open it before any read,
// and reader grant after its plan's checks of the record (grantableReader),
// which read nothing remote, and before it opens the writer. The two route
// refusals are also given before the reader is opened (readerRouteRefused):
// by the reader's state, by reader grant's plan and in meteredReaderNote's
// warning.
const (
	msgReaderPublicKey      = "instance %q's reader on the public-key route opens from M3b.18; nothing was sent"
	msgReaderRouteNotOpened = "instance %q's reader on the %s route is not one farcast opens; nothing was sent"
	msgNoReaderIdentity     = "instance %q has no reader identity; run 'farcast reader init %s'"
	// msgReaderUngranted is a reader not yet verified read-only, with the
	// remedy grantRemedy names for the record.
	msgReaderUngranted = "instance %q's reader has not been verified read-only; %s"
)

// readerRouteRefused is openRole's own refusal of meta's reader on a route
// it does not open other than none, met before anything is opened or sent:
// the public-key route (msgReaderPublicKey) and any route but the
// certificate, uploaded-key and none routes (msgReaderRouteNotOpened), the
// Google-made-key route, which is the writer's, among them. It is nil for
// those three. Such a reader is no uploaded-key reader: the reader's state
// (readerStateOf), 'reader grant' (grantableReader) and meteredReaderNote
// give this refusal in openRole's words, and name no 'reader init', 'reader
// record' or 'reader grant', each of which refuses it.
func readerRouteRefused(name string, meta *config.InstanceMetadata) error {
	switch route := routeOf(meta, config.RoleReader); route {
	case config.RouteCertificate, config.RouteUploadedKey, config.RouteNone:
		return nil
	case config.RoutePublicKey:
		return refuse(errCredentialMissing, msgReaderPublicKey, name)
	default:
		return refuse(errCredentialMissing, msgReaderRouteNotOpened, name, route)
	}
}

// writerOpensHere reports whether this machine opens meta's writer: on the
// Google-made-key route, since M3b.7, and on the certificate route, since
// M3b.8. writerOpensHere reads the record only. writerReadyHere also
// checks, before the question, what the writer's open checks on this
// machine: the recorded endpoint, the record, cluster-ca.crt and the
// endpoint's shape, the writer's route, and, by a stat, the writer's key. It
// does so at the top of every interactive path that will open the writer;
// in kernel meter, kernel confirm, storage key pin and storage key rotate
// with a keyholder deployed, in every run but --plan and --confirm, --yes
// included; and before the no-terminal refusals of reader grant,
// git-credential and redeploy. A key present but unusable is found after
// the yes. So a certificate-route record on a machine that holds no writer
// keys (none before M3b.16) is told to run the command, which then refuses
// before its question (writerReadyHere), naming 'device add' as the
// remedy. The
// remedies of the reader's own flow that name a command opening
// the writer are keyed on it: where it is false they say what the command
// does and when it will work (writerStep), instead of naming it as a step
// to run. They are 'reader grant' wherever a reader's refusal names it
// (grantRemedy and readerRemedy, readerRefused, a plan's
// msgReaderLacksServiceAccounts, reader grant's own refusal without a
// terminal, meteredReaderNote's warning), 'kernel meter' for a namespace the
// reader cannot read (namespaceRefused), and the plan gates' clause
// offering a run in a terminal (requireGrantedReader, requireRunReader).
// run's block of a namespace the kernel does not meter
// (msgUnmeteredNamespace) is not keyed on it: since M3b.8 run's deploy plan
// is computed only with the writer on the Google-made-key route
// (googleAPIRefused, and since M3b.9 googlePlanRefused), where this machine
// opens it. The remedies of the writer's own workflows (kernel deploy,
// connect, storage deploy, redeploy, release, storage key pin and rekey,
// toolchain, and the break-glass refusal's run interactively or with --yes,
// msgPlanNeedsShrike) are not keyed on it: such a record is made only by a
// fixture or a hand edit until M3b.14, and the steps at which each of those
// commands works with the writer on the certificate route rewrite those
// paths and key their remedies on the route: M3b.8 for the cluster alone,
// and M3b.11 for the deploys, whose plans read Google as the reader.
// toolchain works there from M3b.9, its Google calls being the writer's
// alone. Storage's and secrets' writes and release work there from M3b.10
// as the writer, after consent (storage cp's upload, secret set, and
// release of a record that names no bucket), and their reads made before
// consent from M3b.11, as the reader (storage rm's, secret rm's and
// storage key rekey's, and release's gate on a record that names a
// bucket). The remedies that name those commands are not keyed on the
// route either (ADR 0024 M3b.10, departure 18): toolchain's for a record
// that names no registry (registryRemedy), which build's and run's share,
// names the deploys that create the registry, and the remedies naming
// release, storage key rekey and the keeper's rotate-with-rekey name
// commands whose reads are refused there until M3b.11; no
// certificate-route record exists before M3b.14, by which time M3b.11 has
// opened those deploys and reads there.
func writerOpensHere(meta *config.InstanceMetadata) bool {
	switch routeOf(meta, config.RoleWriter) {
	case config.RouteGoogleMadeKey, config.RouteCertificate:
		return true
	}
	return false
}

// writerRouteRefused is openRole's own refusal of meta's writer on a route
// this machine does not open (writerOpensHere is false), kind
// credential_missing: the uploaded-key route (msgWriterUploadedKey), the
// public-key route (msgWriterPublicKey), none (msgNoWriterRecorded, with
// deviceAddWriter's remedy) and any other (msgWriterRouteNotOpened). It is
// nil where this machine opens the writer, on the Google-made-key and the
// certificate routes. It reads the record only; writerReadyHere gives it
// first, before a command's question.
func writerRouteRefused(meta *config.InstanceMetadata) error {
	name := meta.Name
	switch route := routeOf(meta, config.RoleWriter); route {
	case config.RouteGoogleMadeKey, config.RouteCertificate:
		return nil
	case config.RouteUploadedKey:
		return refuse(errCredentialMissing, msgWriterUploadedKey, name)
	case config.RoutePublicKey:
		return refuse(errCredentialMissing, msgWriterPublicKey, name)
	case config.RouteNone:
		return refuse(errCredentialMissing, msgNoWriterRecorded, name, deviceAddWriter(name))
	default:
		return refuse(errCredentialMissing, msgWriterRouteNotOpened, name, route)
	}
}

// writerReadyHere refuses, before a command's question, a writer whose yes
// this machine could not carry out (ADR 0024 M3b.8), by checking what the
// writer's open checks on this machine, in its order and words, without
// opening anything of the writer before consent:
//  1. openCluster's steps 1 to 3 for the writer (clusterEndpoint): a record
//     that names no endpoint, a name the writer refuses, a record whose
//     identity checkRecordIdentity refuses, a cluster-ca.crt that exists and
//     cannot be read, and an endpoint kube.ParseEndpoint refuses, each in
//     the writer's own text and kind (endpoint_refused for the endpoint and
//     cluster-ca.crt, credential_missing for the record);
//  2. the writer's route: one this machine does not open
//     (writerRouteRefused), kind credential_missing;
//  3. the writer's key, told by a stat alone, never by reading or opening
//     it, kind credential_missing. On the Google-made-key route
//     credentials.yaml is stat'ed, never read (config's
//     InstanceCredentialsExist): a missing file is refused in
//     loadInstallerKey's own words (msgInstallerKeyMissing), which say
//     nothing of what was sent. On the certificate route the instance's
//     identity store is opened as certificateReaderState opens it
//     (identityOpener for the state, which stats only), and the writer
//     role's RoleState is asked, which stats its directories and opens no
//     key: a missing identity directory or store, no writer role
//     (devicekey.ErrNoRole, with deviceAddWriter's remedy), an interrupted
//     renewal or an unsafe mode is refused in identityStoreRefused's words
//     for the writer, at the step the writer's open would refuse it.
//
// It reads the record and the public cluster-ca.crt only: it opens no key,
// reads no credentials.yaml, makes no request, caches nothing and takes no
// lock. What only the writer's open finds, after the yes, is a key present
// and unusable: a credentials.yaml that cannot be read, does not parse or
// holds a blank key, or whose stat fails for another reason than its
// absence; writer keys that do not hold together; and an anchor that has
// expired. Its call sites, none of them under --plan or --confirm:
//   - kernel meter and kernel confirm (but for a report, a no-op or an
//     empty window), storage key pin, and storage key rotate with a
//     keyholder deployed, in every other run, --yes included, before the
//     reader's gate, the question and the refusal with no terminal;
//   - reader grant and git-credential set and rm, which refuse --yes: in a
//     terminal before the question, and with no terminal before their usage
//     refusal (A33-30's step 4), reader grant once its record's writer
//     opens here (writerOpensHere), after it has made this function's first
//     step (clusterEndpoint) itself, so its refusals come in this order
//     with a terminal and without;
//   - kernel deploy, storage deploy and build in a terminal, before the
//     reader's gate and reads, the summary and the question, on the
//     granted path and the summary path alike;
//   - run at the top of its interactive path (asked), before the reader's
//     gate and reads, the summary and the fetch question;
//   - connect's first deploy and resume, in a terminal, and redeploy, in a
//     terminal or not, before the registry is read, so no question comes
//     before the refusal, nor, with no terminal, redeploy's usage refusal of
//     the change (msgRedeployYes). connect's --status and reconnect open no
//     writer, and never call it.
//
// kernel deploy, storage deploy, build, run, connect and redeploy do not
// call it under --yes, where the writer opens at once and refuses in the
// same words. kernel deploy, storage deploy, build, run and connect do not
// call it with no terminal either, where their usage refusals stand.
//
// toolchain, which reaches no cluster, makes its third step alone
// (writerKeyHere), in a terminal and under --yes alike, after its refusal
// with neither (ADR 0024 M3b.9): its first two are the cluster's, and its
// writer's route it has refused before, in Google's words
// (googleWriterRefused).
func writerReadyHere(env *Env, meta *config.InstanceMetadata) error {
	if _, err := clusterEndpoint(env.ConfigDir, meta, kube.Writer); err != nil {
		return err
	}
	if err := writerRouteRefused(meta); err != nil {
		return err
	}
	return writerKeyHere(env.ConfigDir, meta.Name, meta)
}

// writerKeyHere is writerReadyHere's third step, the writer's key told by a
// stat alone (ADR 0024 M3b.8, factored at M3b.9 so toolchain shares its
// texts): on the Google-made-key route credentials.yaml is stat'ed, never
// read, and a missing one refused in loadInstallerKey's own words
// (msgInstallerKeyMissing); on the certificate route the instance's
// identity store is opened for the state (identityOpener, purposeState,
// which stats only) and the writer role's RoleState asked, which opens no
// key, each refusal in identityStoreRefused's words for the writer. Every
// other route passes it: its callers have refused those first. name is the
// instance the command was given, whose files it stats.
func writerKeyHere(dir config.Dir, name string, meta *config.InstanceMetadata) error {
	switch routeOf(meta, config.RoleWriter) {
	case config.RouteGoogleMadeKey:
		ok, err := dir.InstanceCredentialsExist(name)
		if err == nil && !ok {
			return refuse(errCredentialMissing, msgInstallerKeyMissing, name, name)
		}
	case config.RouteCertificate:
		idDir, err := dir.InstanceIdentityDir(name)
		if err != nil {
			return identityStoreRefused(name, config.RoleWriter, stepIdentityDir, err)
		}
		store, err := identityOpener(idDir, kube.Writer, purposeState)
		if err != nil {
			return identityStoreRefused(name, config.RoleWriter, stepStoreOpen, err)
		}
		if err := store.RoleState(devicekey.Writer); err != nil {
			return identityStoreRefused(name, config.RoleWriter, stepKeysOpen, err)
		}
	}
	return nil
}

// writerStep is the clause that says when meta's writer opens, for a writer
// this machine does not open (writerOpensHere): the step that opens its
// route, or that this machine's record names none (and that 'device add'
// adds it), or that this machine does not open it. It is "" for a writer
// this machine opens, on the Google-made-key or the certificate route. It is
// appended to the reader flow's remedies writerOpensHere lists, each of
// which names a command that opens the writer for the cluster alone; a
// writer workflow's command that also calls Google works on the certificate
// route from its own step (toolchain from M3b.9; storage's and secrets'
// writes and release from M3b.10, as the writer after consent, and their
// reads made before consent, release's gate on a recorded bucket among
// them, from M3b.11; the deploys, whose plans read Google, from M3b.11),
// which that step names.
func writerStep(meta *config.InstanceMetadata) string {
	switch routeOf(meta, config.RoleWriter) {
	case config.RouteGoogleMadeKey, config.RouteCertificate:
		return ""
	case config.RouteUploadedKey:
		return " from M3b.17, when the writer on the uploaded-key route opens"
	case config.RoutePublicKey:
		return " from M3b.18, when the writer on the public-key route opens"
	case config.RouteNone:
		return "; it opens the instance's writer, and this machine's record names none; " + deviceAddWriter(meta.Name)
	}
	return "; it opens the instance's writer, which this machine does not open"
}

// grantRemedy is the remedy of a reader not yet verified read-only: run
// 'reader grant' where this machine opens the writer, which reader grant
// opens first; otherwise that reader grant verifies it, and when
// (writerStep).
func grantRemedy(meta *config.InstanceMetadata) string {
	if writerOpensHere(meta) {
		return fmt.Sprintf("run 'farcast reader grant %s'", meta.Name)
	}
	return fmt.Sprintf("'farcast reader grant %s' verifies it", meta.Name) + writerStep(meta)
}

// The certificate route's refusals of the reader's record: they name the
// instance, never the account's email, the project's number, a pool, a
// provider or a role ID.
const (
	msgCertificateReaderUnrecorded = "instance %q's reader on the certificate route is not recorded on this machine; this machine's enrolment records it (from M3b.14); nothing was sent"
	msgCertificateReaderNotOurs    = "instance %q records a reader email that is not its reader account's on the certificate route; nothing was sent"
)

// noReaderRecorded is the refusal of a record that holds no reader: on the
// certificate route, which 'reader init' refuses, the enrolment records it;
// on any other, 'reader init' makes it.
func noReaderRecorded(meta *config.InstanceMetadata) error {
	if routeOf(meta, config.RoleReader) == config.RouteCertificate {
		return refuse(errCredentialMissing, msgCertificateReaderUnrecorded, meta.Name)
	}
	return refuse(errCredentialMissing, msgNoReaderIdentity, meta.Name, meta.Name)
}

// openRole is the credential for r.Identity, kube.Reader or kube.Writer, on
// the route r.Meta names for that role (ADR 0024 M3b.7), opened for
// purpose. It is openCluster's step 4, and every other cluster credential
// comes from it. The writer opens only with r.Consent given (M3b.8): without
// one it is refused first, kind internal, wrapping devicekey.ErrNoConsent,
// before the record's identity is checked and before credentials.yaml, the
// identity store, the federation or the role cache is touched. It refuses a
// record that names no identity route, or whose identity config refuses,
// before anything else (checkRecordIdentity).
//
// The certificate route's credentials are built once per role per identity
// store per process (roleCredentials). Their every refusal before the
// exchange sends nothing, and none carries devicekey's or config's words,
// which can name an absolute path: each is re-refused in fixed words naming
// the step (identityStoreRefused). kube's refusals keep their words and
// kinds.
func openRole(r clusterRef, purpose rolePurpose) (kube.Credential, error) {
	if r.Meta == nil {
		return kube.Credential{}, errors.New("cli: openRole needs the instance's record")
	}
	return openRoleAt(r, recordedMode(r.Dir, r.Meta), purpose)
}

// openRoleAt is openRole with the endpoint's mode already classified, which
// openCluster has from its own steps 2 and 3; the uploaded-key reader is
// held to the derived reader of that mode (derivedReader).
func openRoleAt(r clusterRef, mode kube.Mode, purpose rolePurpose) (kube.Credential, error) {
	meta := r.Meta
	if meta == nil {
		return kube.Credential{}, errors.New("cli: openRole needs the instance's record")
	}
	name := meta.Name
	role, ok := configRole(r.Identity)
	if !ok {
		return kube.Credential{}, fmt.Errorf("cli: %q is not one of an instance's identities", r.Identity)
	}
	// The writer's consent first, before anything of it is touched: a
	// writer asked for without one is farcast's bug (internal).
	if r.Identity == kube.Writer && !r.Consent.Given() {
		return kube.Credential{}, refuse(devicekey.ErrNoConsent, msgWriterNoConsent, name)
	}
	if err := checkRecordIdentity(name, meta); err != nil {
		return kube.Credential{}, err
	}
	route := routeOf(meta, role)
	if r.Identity == kube.Writer {
		switch route {
		case config.RouteGoogleMadeKey:
			return installerKeyCredential(r)
		case config.RouteCertificate:
			return certificateWriterCredential(r, purpose)
		}
		return kube.Credential{}, writerRouteRefused(meta)
	}
	if err := readerRouteRefused(name, meta); err != nil {
		return kube.Credential{}, err
	}
	switch route {
	case config.RouteUploadedKey:
		return uploadedReaderCredential(r, mode)
	case config.RouteCertificate:
		return certificateReaderCredential(r, purpose)
	}
	return kube.Credential{}, refuse(errCredentialMissing, msgNoReaderIdentity, name, name)
}

// installerKeyCredential is the writer on fallback 3, google_made_key: the
// installer's service-account key from credentials.yaml (design §3.5,
// A20-8), read only once openRoleAt has the command's consent (ADR 0024
// M3b.8), by loadInstallerKey, whose refusals are the Google calls' own,
// in one kind and one text, and say nothing of what was sent, since the
// writer may be opened after the reader's reads, as the certificate
// writer's refusals say nothing of it either. A key that is not a
// service-account key keeps kube's text, which names the field and never
// its value. Each refusal matches errCredentialMissing, and nothing is
// sent with the key. installerKeyRead, a test hook, is told of each call
// before the file is read.
func installerKeyCredential(r clusterRef) (kube.Credential, error) {
	if installerKeyRead != nil {
		installerKeyRead(r)
	}
	creds, err := loadInstallerKey(r.Dir, r.Meta.Name)
	if err != nil {
		return kube.Credential{}, err
	}
	cred, err := kube.ParseServiceAccountJSON([]byte(creds.ServiceAccountKey))
	if err != nil {
		return kube.Credential{}, refuse(errCredentialMissing, "%s", err)
	}
	return cred, nil
}

// uploadedReaderCredential is the reader on fallback 2, uploaded_key:
// reader.key under its recorded key id, once the record names the reader
// farcast derives for the instance in mode, its key is uploaded, and 'reader
// grant' has verified it read-only (unless r.Verifying).
func uploadedReaderCredential(r clusterRef, mode kube.Mode) (kube.Credential, error) {
	meta := r.Meta
	name := meta.Name
	if meta.Reader == nil {
		return kube.Credential{}, refuse(errCredentialMissing, msgNoReaderIdentity, name, name)
	}
	// A certificate uploaded to the installer's account, or a hand-edited
	// email, never makes a "reader" read an admin read.
	if derived, ok := derivedReader(meta.Reader.Email, name, meta.Project, mode); !ok {
		return kube.Credential{}, refuse(errCredentialMissing, "instance %q records the reader %q, which is not the reader farcast derives for it (%s); nothing was sent", name, meta.Reader.Email, derived)
	}
	if meta.Reader.KeyID == "" {
		return kube.Credential{}, refuse(errCredentialMissing, "instance %q's reader key is not yet uploaded; run the printed Cloud Shell script, then 'farcast reader record %s --key-id <id>'", name, name)
	}
	// A reader whose read-only check failed, or never ran, reads nothing: an
	// IAM role stronger than clusterViewer, edited into the paste, would
	// otherwise read with write rights. Only reader grant's own verifying
	// read and reviews open it unverified.
	if meta.Reader.GrantedAt.IsZero() && !r.Verifying {
		return kube.Credential{}, refuse(errCredentialMissing, msgReaderUngranted, name, grantRemedy(meta))
	}
	key, err := r.Dir.LoadReaderKey(name)
	if errors.Is(err, fs.ErrNotExist) {
		return kube.Credential{}, refuse(errCredentialMissing, "instances/%s/reader.key is missing; run 'farcast reader init %s --rotate'", name, name)
	}
	if err != nil {
		return kube.Credential{}, err
	}
	return kube.Credential{Email: meta.Reader.Email, PrivateKeyID: meta.Reader.KeyID, PrivateKeyPEM: key}, nil
}

// certificateReaderEmail is the reader's email on the certificate route:
// the record's reader account in its project
// (config.ServiceAccountEmail), in either mode, since a federated credential
// impersonates a Google service account even against a test cluster. A
// record whose identity config refuses, or from which no email can be
// built, is refused as the record's identity.
func certificateReaderEmail(meta *config.InstanceMetadata) (string, error) {
	id, err := config.CheckedIdentity(meta)
	if err != nil {
		return "", identityRecordRefused(meta.Name, err)
	}
	email, err := config.ServiceAccountEmail(id.ReaderAccount, meta.Project)
	if err != nil {
		return "", identityRecordRefused(meta.Name, err)
	}
	return email, nil
}

// certificateReaderCredential is the reader on the certificate route: the
// record's checks (the reader recorded under its account's email, verified
// read-only unless r.Verifying), then the instance's identity store, opened
// for a read, which may renew the reader's leaf in identity/reader/, and the
// reader's federated credential: its leaf and signer as kube's client
// identity, at its provider's audience, impersonating its account. It is
// built once per role per store per process (roleCredentials); every
// refusal sends nothing.
func certificateReaderCredential(r clusterRef, purpose rolePurpose) (kube.Credential, error) {
	meta := r.Meta
	name := meta.Name
	id, err := config.CheckedIdentity(meta)
	if err != nil {
		return kube.Credential{}, identityRecordRefused(name, err)
	}
	if meta.Reader == nil {
		return kube.Credential{}, refuse(errCredentialMissing, msgCertificateReaderUnrecorded, name)
	}
	email, err := certificateReaderEmail(meta)
	if err != nil {
		return kube.Credential{}, err
	}
	if meta.Reader.Email != email {
		return kube.Credential{}, refuse(errCredentialMissing, msgCertificateReaderNotOurs, name)
	}
	if meta.Reader.GrantedAt.IsZero() && !r.Verifying {
		return kube.Credential{}, refuse(errCredentialMissing, msgReaderUngranted, name, grantRemedy(meta))
	}
	aud, err := kube.Audience(id.ProjectNumber, id.Pool, roleProvider(id, config.RoleReader))
	if err != nil {
		return kube.Credential{}, err
	}
	dir, err := r.Dir.InstanceIdentityDir(name)
	if err != nil {
		return kube.Credential{}, identityStoreRefused(name, config.RoleReader, stepIdentityDir, err)
	}

	key := roleCacheKey{dir: dir, role: kube.Reader}
	roleCredentials.mu.Lock()
	defer roleCredentials.mu.Unlock()
	if cred, ok := roleCredentials.m[key]; ok {
		return cred, nil
	}
	// The environment is checked before any key is opened: under
	// http2debug the federation refuses, and no leaf is renewed for it.
	fed, err := newFederation()
	if err != nil {
		return kube.Credential{}, err
	}
	store, err := identityOpener(dir, kube.Reader, purpose)
	if err != nil {
		return kube.Credential{}, identityStoreRefused(name, config.RoleReader, stepStoreOpen, err)
	}
	ident, err := store.OpenForRead(rand.Reader, time.Now())
	if err != nil {
		return kube.Credential{}, identityStoreRefused(name, config.RoleReader, stepKeysOpen, err)
	}
	cred, err := kube.NewFederatedCredential(fed, aud, kube.NewClientIdentity([][]byte{ident.LeafDER()}, ident.Signer()), email, kube.Reader)
	if err != nil {
		return kube.Credential{}, err
	}
	roleCredentials.m[key] = cred
	return cred, nil
}

// certificateWriterCredential is the writer on the certificate route (ADR
// 0024 M3b.8): the record's identity, the writer's account and its
// provider's audience, then the instance's identity store, opened for a
// write, and the writer's keys, opened with r.Consent (OpenForWrite), which
// may renew the writer's leaf in identity/writer/ and only now, after
// consent; then the writer's federated credential: its leaf and signer as
// kube's client identity, at its provider's audience, impersonating its
// account. openRoleAt refused a zero consent before this is reached, and
// OpenForWrite refuses one again. It needs none of the reader's checks of
// meta.Reader or a grant. It is built once per store per process
// (roleCredentials), beside the reader's; every refusal before the exchange
// sends nothing, and none says so (the writer's refusals never do).
func certificateWriterCredential(r clusterRef, purpose rolePurpose) (kube.Credential, error) {
	meta := r.Meta
	name := meta.Name
	id, err := config.CheckedIdentity(meta)
	if err != nil {
		return kube.Credential{}, identityRecordRefused(name, err)
	}
	email, err := config.ServiceAccountEmail(id.WriterAccount, meta.Project)
	if err != nil {
		return kube.Credential{}, identityRecordRefused(name, err)
	}
	aud, err := kube.Audience(id.ProjectNumber, id.Pool, roleProvider(id, config.RoleWriter))
	if err != nil {
		return kube.Credential{}, err
	}
	dir, err := r.Dir.InstanceIdentityDir(name)
	if err != nil {
		return kube.Credential{}, identityStoreRefused(name, config.RoleWriter, stepIdentityDir, err)
	}

	key := roleCacheKey{dir: dir, role: kube.Writer}
	roleCredentials.mu.Lock()
	defer roleCredentials.mu.Unlock()
	if cred, ok := roleCredentials.m[key]; ok {
		return cred, nil
	}
	// The environment is checked before any key is opened: under
	// http2debug the federation refuses, and no leaf is renewed for it.
	fed, err := newFederation()
	if err != nil {
		return kube.Credential{}, err
	}
	store, err := identityOpener(dir, kube.Writer, purpose)
	if err != nil {
		return kube.Credential{}, identityStoreRefused(name, config.RoleWriter, stepStoreOpen, err)
	}
	ident, err := store.OpenForWrite(r.Consent, rand.Reader, time.Now())
	if err != nil {
		return kube.Credential{}, identityStoreRefused(name, config.RoleWriter, stepKeysOpen, err)
	}
	cred, err := kube.NewFederatedCredential(fed, aud, kube.NewClientIdentity([][]byte{ident.LeafDER()}, ident.Signer()), email, kube.Writer)
	if err != nil {
		return kube.Credential{}, err
	}
	roleCredentials.m[key] = cred
	return cred, nil
}

// The steps of the certificate route's open, as a refusal names them.
const (
	stepIdentityDir = "the instance's identity directory"
	stepStoreOpen   = "this machine's identity store"
	stepKeysOpen    = "the role's keys"
)

// errCredentialRefused is a credential this machine holds that is no longer
// valid: on the certificate route, a role's anchor that has expired
// (devicekey.ErrAnchorExpired), which a human paste renews. It is the kind
// credential_refused, until M3b.12 gives an expired anchor its own kind.
var errCredentialRefused = errors.New("a stored credential is no longer valid")

// identityStoreRefused is err, from config's InstanceIdentityDir or
// devicekey's store at step, re-refused in fixed words: neither package's
// text is kept, since each can name an absolute path. The words name the
// instance, the role and the step, and what devicekey's or config's
// sentinel means. The reader's end with "; nothing was sent"; the writer's
// do not, since under --confirm it is opened after the plan's reads as the
// reader (ADR 0024 M3b.8), and a machine holding no writer keys is told
// that 'device add' adds them (deviceAddWriter). The refusal wraps one
// sentinel of cli's and nothing else:
//   - a store that holds no keys for the role, is not private, does not
//     hold together, has an anchor renewal interrupted, is missing or cannot
//     be read, and an identity directory that is not private, are
//     errCredentialMissing (credential_missing);
//   - an anchor that has expired is errCredentialRefused
//     (credential_refused);
//   - anything else, a refusal without consent and a renewal that could not
//     be written among them, wraps none (internal), naming the step.
//
// A renewal's write that fails for want of permission is matched as
// fs.ErrPermission, and so is credential_missing: devicekey's sentinels do
// not tell it from a read that failed so.
func identityStoreRefused(name, role, step string, err error) error {
	tail := "; nothing was sent"
	noRole := "this machine holds no keys for the role"
	if role == config.RoleWriter {
		tail = ""
		noRole += "; " + deviceAddWriter(name)
	}
	head := fmt.Sprintf("instance %q's %s on the certificate route was not opened at %s: ", name, role, step)
	switch {
	case errors.Is(err, devicekey.ErrAnchorExpired):
		return refuse(errCredentialRefused, "%s", head+"the role's anchor on this machine has expired, and a human paste renews it"+tail)
	case errors.Is(err, devicekey.ErrNoRole):
		return refuse(errCredentialMissing, "%s", head+noRole+tail)
	case errors.Is(err, devicekey.ErrUnsafeMode):
		return refuse(errCredentialMissing, "%s", head+"a directory or file of the store is readable by other accounts on this machine, or is not a plain file"+tail)
	case errors.Is(err, devicekey.ErrInconsistent):
		return refuse(errCredentialMissing, "%s", head+"the role's keys and certificates do not belong together"+tail)
	case errors.Is(err, devicekey.ErrRenewalInterrupted):
		return refuse(errCredentialMissing, "%s", head+"an anchor renewal's commit was interrupted"+tail)
	case errors.Is(err, config.ErrUnsafePath):
		return refuse(errCredentialMissing, "%s", head+"a directory on its path is not a private directory of its own"+tail)
	case errors.Is(err, fs.ErrNotExist):
		return refuse(errCredentialMissing, "%s", head+"the store, or a file in it, is missing"+tail)
	case errors.Is(err, fs.ErrPermission):
		return refuse(errCredentialMissing, "%s", head+"the store, or a file in it, cannot be read or written (permission denied)"+tail)
	case errors.Is(err, devicekey.ErrNoConsent):
		return errors.New(head + "the role's keys open only after the command's consent" + tail)
	}
	return errors.New(head + "the store could not be opened, or the role's leaf could not be renewed" + tail)
}

// certificateReaderState is how far the reader is set up on the certificate
// route (ADR 0024 M3b.7), told by the identity store's open and the reader
// role's RoleState, which stat, and never by OpenForRead, which opens a key:
// the reader role present is not_granted or granted from
// meta.Reader.GrantedAt; no meta.Reader, no identity directory or no reader
// role is key_missing; a store whose mode is unsafe, whose reader's anchor
// renewal was interrupted, or that cannot be told, is an error in fixed
// words naming no path (stateRefused). It judges the reader role alone, as
// openRole's OpenForRead does: the writer's directories are looked at only
// by the store's open, which openRole makes too, so a writer's interrupted
// renewal blocks neither. not_uploaded cannot be: nothing is uploaded on
// this route.
func certificateReaderState(dir config.Dir, name string, meta *config.InstanceMetadata) (string, error) {
	if meta.Reader == nil {
		return readerKeyMissing, nil
	}
	idDir, err := dir.InstanceIdentityDir(name)
	if err != nil {
		return "", stateRefused(name, err)
	}
	store, err := identityOpener(idDir, kube.Reader, purposeState)
	if errors.Is(err, fs.ErrNotExist) {
		return readerKeyMissing, nil
	}
	if err != nil {
		return "", stateRefused(name, err)
	}
	err = store.RoleState(devicekey.Reader)
	switch {
	case errors.Is(err, devicekey.ErrNoRole):
		return readerKeyMissing, nil
	case err != nil:
		return "", stateRefused(name, err)
	case meta.Reader.GrantedAt.IsZero():
		return readerNotGranted, nil
	}
	return readerGranted, nil
}

// stateRefused is why certificateReaderState could not tell the reader's
// state, in fixed words: the store's own text names an absolute path. A
// store that is not private, has the reader's anchor renewal interrupted or
// cannot be read is errCredentialMissing (credential_missing), as openRole
// refuses the same store (identityStoreRefused), so a plan's gate and a read
// say one kind: both make the store's open, and both judge the reader role
// alone, by the same check (RoleState here, OpenForRead there), so neither
// refuses a store whose writer's anchor renewal was interrupted. Anything
// else is a plain error (internal), as the uploaded-key route's stat
// failure is. instances shows either as the entry's error,
// record_unreadable.
func stateRefused(name string, err error) error {
	const msg = "instance %q's identity store on this machine %s"
	switch {
	case errors.Is(err, devicekey.ErrUnsafeMode), errors.Is(err, config.ErrUnsafePath):
		return refuse(errCredentialMissing, msg, name, "is readable by other accounts on this machine, or is not a private directory or plain file of its own")
	case errors.Is(err, devicekey.ErrRenewalInterrupted):
		return refuse(errCredentialMissing, msg, name, "holds an anchor renewal whose commit was interrupted")
	case errors.Is(err, fs.ErrPermission):
		return refuse(errCredentialMissing, msg, name, "could not be checked (permission denied)")
	}
	return fmt.Errorf(msg, name, "could not be checked")
}

// recordedMode is the mode of meta's endpoint, classified as openCluster
// classifies it, without opening anything but cluster-ca.crt: loopback only
// for an endpoint kube.ParseEndpoint accepts as loopback with its cluster
// CA; anything else, an endpoint that is missing or refused among it, is
// held to Google's, the stricter rule.
func recordedMode(dir config.Dir, meta *config.InstanceMetadata) kube.Mode {
	mode := kube.ModeGoogle
	if meta.Endpoint != "" {
		if ca, present, err := dir.LoadClusterCA(meta.Name); err == nil {
			if !present {
				ca = nil
			}
			if ep, err := kube.ParseEndpoint(meta.Endpoint, meta.Region, ca); err == nil {
				mode = ep.Mode
			}
		}
	}
	return mode
}
