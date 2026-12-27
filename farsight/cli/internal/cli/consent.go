package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
)

// The consent protocol (ADR 0023 decision 8, M2.6; design §9.2, as A23-16 and
// A23-17 amend it).
//
// A command that writes to a cluster computes everything it would do as a
// plan.Bound. --plan prints it and changes nothing. --confirm <digest>
// computes it again from live state and executes only when the new digest is
// the one given, so what runs is exactly what the operator read. An
// interactive run, and --yes, keep today's gates.
//
// The three answers are exclusive: --plan, --confirm and --yes each say what
// the operator decided, and two of them together say two things.

// The usage texts of design §9.2.
const (
	msgConsentExclusive = "--plan, --confirm and --yes are three different answers; give one"
	msgConsentMalformed = "--confirm takes the digest a plan printed: sha256: and 64 lowercase hex characters"
)

// consentSuffix ends every non-interactive refusal of a command that has a
// plan, after its "pass --yes …" clause where it has one: the route that
// needs no terminal and no --yes (A23-16). It has no exception since ADR
// 0024 M3b.9: a record that names no registry, whose plan M3b.8 refused, is
// planned with a registry to be created, so the route works there too, and
// the refusals that named --yes or the terminal alone on such a record are
// gone. install --coordinates' refusal does not carry it
// (msgProvisionNeedsYes): --plan takes no line.
const consentSuffix = ", or --plan and then --confirm <digest>"

// The help of the two flags.
const (
	planUsage    = "print the plan of what this would do, and change nothing in the cloud or the cluster (on the certificate route the reader's leaf may be renewed on this machine)"
	confirmUsage = "do exactly what the plan with this digest said, refusing if it has changed"
)

// msgPlanAgain ends every plan_changed refusal raised after the comparison
// (A23-16, A24-2): what changed was found only once the confirmed plan ran,
// so the way on is a new plan.
const msgPlanAgain = "run the same command with --plan instead of --confirm"

// consentFlags is --plan and --confirm <digest> on one command.
type consentFlags struct {
	plan bool
	// confirm is --confirm's value, kept as given; confirmGiven says the flag
	// was given at all, so --confirm= and --confirm '' are a malformed digest
	// rather than no answer.
	confirm      string
	confirmGiven bool
	// registered says register ran: the command has a plan, so a refusal
	// for want of a terminal that it shares with commands that have none
	// yet (confirmBuild's) names the plan's route on it alone (suffix).
	registered bool
}

// register adds --plan and --confirm to fs. --confirm's callback only stores
// what it was given and never fails, so a malformed digest is refused by
// mode, with design §9.2's text, rather than by the flag package with its
// own. A bare --confirm with no value is still the flag package's usage error.
// Like BoolVar, it starts both flags from their defaults: no answer.
func (f *consentFlags) register(fs *flag.FlagSet) {
	fs.BoolVar(&f.plan, "plan", false, planUsage)
	f.confirm, f.confirmGiven, f.registered = "", false, true
	fs.Func("confirm", confirmUsage, func(v string) error {
		f.confirm, f.confirmGiven = v, true
		return nil
	})
}

// suffix is consentSuffix on a command that has a plan, and "" on one that
// has none yet: the end of a non-interactive refusal shared by both kinds
// (A23-16: each part adds the suffix only for the commands it wires).
func (f *consentFlags) suffix() string {
	if f.registered {
		return consentSuffix
	}
	return ""
}

// consentMode is the answer a command was given (ADR 0024 M3b.8 split
// the one "no --plan and no --confirm" mode in two, so the writer's consent
// can say which: writerConsent).
type consentMode int

const (
	// consentAsk: no --plan, --confirm or --yes; the command asks its
	// question in a terminal, and refuses without one.
	consentAsk consentMode = iota
	// consentYes: --yes, the writer's consent given on the command line.
	consentYes
	// consentPlan: --plan, which prints the plan and writes nothing.
	consentPlan
	// consentConfirm: --confirm <digest>, which executes the plan only if
	// its digest is still the one given.
	consentConfirm
)

// planAnswer reports whether m is one of the plan's own answers, --plan or
// --confirm: a run whose plan is read as the reader and printed, or
// compared, never asked.
func planAnswer(m consentMode) bool {
	return m == consentPlan || m == consentConfirm
}

// planAnswerFlag is the flag that gave m, one of the plan's own answers:
// "plan" or "confirm", and "" for any other.
func planAnswerFlag(m consentMode) string {
	switch m {
	case consentPlan:
		return "plan"
	case consentConfirm:
		return "confirm"
	}
	return ""
}

// mode is the answer the parsed flags give, with --confirm's digest. yes is
// the command's own --yes, as parsed: the count is of values, not of flags
// given, so --yes=false --plan is one answer, a plan, and --yes -y is one,
// consentYes; no answer at all is consentAsk.
// Every command with a plan calls it right after its argument-count check,
// before it reads anything. Two answers or more, or a digest that is not
// sha256: and 64 lowercase hex characters, are usage errors; the count is
// checked first, so an empty --confirm beside --yes is two answers.
func (f *consentFlags) mode(yes bool) (consentMode, string, error) {
	answers := 0
	for _, given := range []bool{f.plan, f.confirmGiven, yes} {
		if given {
			answers++
		}
	}
	if answers > 1 {
		return consentAsk, "", usagef(msgConsentExclusive)
	}
	switch {
	case f.confirmGiven:
		digest, err := plan.ParseDigest(f.confirm)
		if err != nil {
			return consentAsk, "", usagef(msgConsentMalformed)
		}
		return consentConfirm, digest, nil
	case f.plan:
		return consentPlan, "", nil
	case yes:
		return consentYes, "", nil
	}
	return consentAsk, "", nil
}

// msgPlanNeedsReader is a plan's refusal when it would read the cluster and
// the instance has no reader 'reader grant' has verified (design §7.3, as
// A23-21 words it): the command, the answer (--plan or --confirm), the
// instance, the reader's state as 'instances' prints it, what to do from
// that state (readerRemedy), and the clause naming the other runs that get
// past it, where they do (readerGateClause, ADR 0024 M3b.8).
//
// msgAskNeedsReader is the same refusal of an interactive run (ADR 0024
// M3b.8, N1): its plan is read as the reader before its question, so a
// reader present and not verified is refused in a terminal too, before
// anything is opened; the command, the instance, the state, the remedy and
// the --yes clause.
const (
	msgPlanNeedsReader = "'farcast %s %s' reads the cluster as instance %q's reader, whose state is %s; %s%s"
	msgAskNeedsReader  = "'farcast %s' reads the cluster as instance %q's reader before it asks, and that reader's state is %s; %s%s"
)

// The Usage paragraphs of the commands whose plans read the cluster (ADR
// 0024 M3b.8, decision 9): writerUsage names the writer by its route,
// askUsage says what an interactive run does (N1), and googleRouteUsage
// what every run but --plan and --confirm does on a record whose writer may
// not make the plan's Google calls, for the commands that make them.
//
// askUsage's first refusals are writerReadyHere's. It names the installer
// key, the Google-made-key route's writer, as the stat that tells it; on
// the certificate route writerReadyHere stats this machine's writer keys
// instead. For the three commands that carry it (build, kernel deploy and
// storage deploy) googleWriterRefused refuses every route but those two
// first (googleRouteUsage).
const (
	writerUsage = `The writer is opened in-process, and only after the command's consent: on
the Google-made-key route, the installer's key in credentials.yaml (the
Google-made key 'farcast install --google-made-key' stored, fallback 3); on
the certificate route, this machine's writer certificate, an mTLS exchange
at Google's STS and then generateAccessToken as the writer's account, which
may renew its leaf in this machine's identity store.`
	askUsage = `In a terminal, without --plan, --confirm or --yes, it first refuses a writer
this machine could not open: the recorded endpoint, the record and
cluster-ca.crt, as the writer's open checks them, then the installer key,
told by a stat of credentials.yaml, which reads no key. All of this comes
before the reader is opened or anything is asked. Then it reads its plan as
--plan does, as the instance's reader, which 'farcast reader grant' must
have verified, prints its usual lines and asks; then it opens the writer,
and does the plan as --confirm does, refusing if the writer reaches another
cluster than the one the plan read. On an instance with no reader route it
shows what it will do from the record and this machine's files instead,
says that the cluster was not read, asks, and reads as the writer after the
yes. Without a terminal it is refused before anything is opened. --yes is
the writer's consent: it opens the writer first and reads as it.`
	googleRouteUsage = `Unless the writer is on the Google-made-key or the certificate route, every
run but --plan and --confirm is refused before anything is opened, in a
terminal or not and with --yes alike.`
)

// msgNoReaderRoute ends the record-only summary an interactive run prints
// before its question where the instance has no reader route (ADR 0024
// M3b.8, N1; askSummary): the instance.
const msgNoReaderRoute = "instance %q has no reader route, so the cluster was not read; the writer reads it after your yes and refuses if anything there blocks"

// requireGrantedReader refuses a plan that reads the cluster as the
// instance's reader when that reader is not one 'reader grant' has verified
// read-only (ADR 0023 M2.6, A23-1, A23-21). Under --plan and --confirm every
// plan whose cluster_identity is reader calls it before its reader seam, and
// before credentials.yaml or any provider is opened, so the refusal reads no
// key and sends nothing; there is no fallback to the writer. command is the
// plan's Bound.Command. A --yes run reads as the writer it opened, and
// needs no reader: consentYes is never refused.
//
// An interactive run (consentAsk, ADR 0024 M3b.8, N1) reads its plan as the
// reader before its question, and is refused alike, in its own words
// (msgAskNeedsReader), unless the instance has no reader route at all: that
// run takes the record-only summary (askSummary), and nothing refuses it
// here.
//
// The reader's state is told from the record and the presence of reader.key
// (readerStateOf), never by opening the key; on the certificate route (ADR
// 0024 M3b.7) from the record and the identity store's open and the reader
// role's RoleState, which stat, and never OpenForRead
// (certificateReaderState). An error telling it is returned as it is: among
// them, for a reader on a route openRole refuses other than none (the
// public-key route), openRole's own refusal, which names no 'reader grant'
// or 'reader init'. A granted reader passes, and openCluster's own refusals
// stand for it: a record that names another reader than the derived one, an
// unsafe record, a reader.key that cannot be read.
func requireGrantedReader(dir config.Dir, meta *config.InstanceMetadata, command string, m consentMode) error {
	switch {
	case m == consentYes:
		return nil
	case m == consentAsk && askSummary(meta):
		return nil
	}
	name := meta.Name
	state, err := ungrantedReader(dir, meta)
	if err != nil || state == "" {
		return err
	}
	shown, remedy := strings.ReplaceAll(state, "_", " "), readerRemedy(state, meta)
	if m == consentAsk {
		return refuse(errCredentialMissing, msgAskNeedsReader, command, name, shown, remedy, readerGateClause(command, meta, false))
	}
	answer := "--plan"
	if m == consentConfirm {
		answer = "--confirm"
	}
	return refuse(errCredentialMissing, msgPlanNeedsReader, command, answer, name, shown, remedy, readerGateClause(command, meta, true))
}

// askSummary reports whether an interactive run of a command whose plan
// reads the cluster takes the record-only summary (ADR 0024 M3b.8, N1): the
// instance's record names no reader route (fallback 3 alone, as install
// records it), so nothing can read the cluster before the question. Such a
// run prints what it will do from the record and the local files, says the
// cluster was not read (msgNoReaderRoute), asks, and reads as the writer
// after the yes.
func askSummary(meta *config.InstanceMetadata) bool {
	return routeOf(meta, config.RoleReader) == config.RouteNone
}

// readerGateClause is the clause beside a reader gate's remedy that names
// the other runs of command that get past the gate (ADR 0024 M3b.8): ", or
// run it with --yes" where a --yes run, which reads as the writer, can make
// the command's reads (yesGetsPast), and ", or run it with --yes or in a
// terminal" where, besides, a terminal run takes the record-only summary
// (askSummary) and inTerminal says the refused run was not one; "" where
// neither run gets past.
func readerGateClause(command string, meta *config.InstanceMetadata, inTerminal bool) string {
	if !yesGetsPast(command, meta) {
		return ""
	}
	if inTerminal && askSummary(meta) {
		return ", or run it with --yes or in a terminal"
	}
	return ", or run it with --yes"
}

// yesGetsPast reports whether command's run as the writer, under --yes or
// after a terminal's yes, gets past what its reader gate refused (ADR 0024
// M3b.8): storage key pin's, storage key rotate's and publish rm's, which call the
// cluster alone, where this machine opens the writer (writerOpensHere); and
// the others' (kernel deploy, storage deploy, build and run), whose plans
// also read Google, where googleWriterRefused, which refuses every run but
// --plan and --confirm before anything is opened, does not refuse the
// record: on the Google-made-key route and, since ADR 0024 M3b.11, the
// certificate route, whose writer makes those reads after consent.
func yesGetsPast(command string, meta *config.InstanceMetadata) bool {
	switch command {
	case "storage key pin", "storage key rotate", "publish rm":
		return writerOpensHere(meta)
	}
	return googleWriterRefused(meta.Name, meta) == nil
}

// printFacts writes facts on w in a plan's words (factLines), and nothing
// else: no header, no digest and no confirm line. It is how an interactive
// run shows a plan, or a record-only summary, before its question (ADR 0024
// M3b.8, N1): what it shows is consented to by the answer, never by a
// digest. instance is the plan's.
func printFacts(w io.Writer, instance string, facts []plan.Fact) {
	keys, minted := placeholderKeyLabels(facts)
	for i, f := range facts {
		for _, line := range factLines(f, keys, minted[i], instance) {
			fprintln(w, line)
		}
	}
}

// saySummary prints an interactive run's record-only summary (ADR 0024
// M3b.8, N1; askSummary): facts, what the command will do as the record and
// the local files say it, then the writer the yes opens, as a plan's
// identity_route fact names it, then msgNoReaderRoute. Facts that carry the
// identity_route fact already (run's fetch plan, withIdentityRoute) are
// printed as they are, so the writer is named once.
func saySummary(env *Env, meta *config.InstanceMetadata, facts []plan.Fact) {
	shown := facts
	if !slices.ContainsFunc(facts, func(f plan.Fact) bool { return f.FactType() == plan.TypeIdentityRoute }) {
		route := plan.IdentityRouteFact{Type: plan.TypeIdentityRoute, Writer: string(routeOf(meta, config.RoleWriter))}
		shown = append(slices.Clone(facts), route)
	}
	printFacts(env.Err, meta.Name, shown)
	fprintf(env.Err, msgNoReaderRoute+"\n", meta.Name)
}

// ungrantedReader is the state of the instance's reader when it is not one
// 'reader grant' has verified, as readerStateOf tells it from the record and
// the presence of reader.key, never by opening the key, or on the
// certificate route from the record and the identity store's open and the
// reader role's RoleState, stat-only, never OpenForRead
// (certificateReaderState); "" when it is one. An error telling it is
// returned as it is.
func ungrantedReader(dir config.Dir, meta *config.InstanceMetadata) (string, error) {
	state, err := readerStateOf(dir, meta.Name, meta)
	if err != nil || state == readerGranted {
		return "", err
	}
	return state, nil
}

// readerRemedy is what the operator does about a reader in state, for the
// instance meta records: the steps of 'farcast reader' that remain from there
// (A23-21). A state that is not one of the four (granted needs none) is
// given the last step's.
//
// On the certificate route (ADR 0024 M3b.7) key_missing names no command
// of 'farcast reader': 'reader init', 'reader record' and --rotate each
// refuse that route. install records the reader at its hand-off (ADR 0024
// M3b.14, C11), and cannot enrol this machine for a recorded instance, so a
// record that holds no reader, whatever keys the store holds, and a machine
// that holds no reader keys for a recorded one, are each answered by 'device
// add', from M3b.16 (C20). And where this machine does not open the writer
// (writerOpensHere), the last step, 'reader grant', which opens the writer
// first, is not named as a step to run: the remedy says when it verifies
// the reader (grantRemedy).
func readerRemedy(state string, meta *config.InstanceMetadata) string {
	name := meta.Name
	if state == readerKeyMissing && routeOf(meta, config.RoleReader) == config.RouteCertificate {
		if meta.Reader == nil {
			return fmt.Sprintf("its reader on the certificate route is not recorded on this machine; 'farcast device add %s' records it, from M3b.16", name)
		}
		return fmt.Sprintf("this machine holds no reader keys for it on the certificate route; 'farcast device add %s' makes them, from M3b.16", name)
	}
	opens := writerOpensHere(meta)
	switch {
	case state == readerNone && opens:
		return fmt.Sprintf("run 'farcast reader init %s', the printed Cloud Shell script, 'farcast reader record' and 'farcast reader grant'", name)
	case state == readerNone:
		return fmt.Sprintf("run 'farcast reader init %s', the printed Cloud Shell script and 'farcast reader record'; ", name) + grantRemedy(meta)
	case state == readerKeyMissing:
		return fmt.Sprintf("copy reader.key from the machine that made it, or run 'farcast reader init %s --rotate'", name)
	case state == readerNotUploaded && opens:
		return fmt.Sprintf("run the printed Cloud Shell script, then 'farcast reader record %s --key-id <id>' and 'farcast reader grant %s'", name, name)
	case state == readerNotUploaded:
		return fmt.Sprintf("run the printed Cloud Shell script, then 'farcast reader record %s --key-id <id>'; ", name) + grantRemedy(meta)
	}
	return grantRemedy(meta)
}

// planStamp is the farcast a plan binds (design §9.3): a bundled and a
// terminal farcast cannot confirm each other's plans. A variable, so the plan
// vectors bind a fixed stamp.
var planStamp = func() plan.Stamp { return plan.Stamp(currentStamp()) }

// planTarget is the instance a plan is about, as its record names it, with
// the uid of farcast-system the plan read: "" for a plan that reads no
// cluster. The values are the record's own, unscrubbed (A23-4).
func planTarget(meta *config.InstanceMetadata, systemNamespaceUID string) plan.Target {
	return plan.Target{
		Provider:           meta.Provider,
		Project:            meta.Project,
		Region:             meta.Region,
		Cluster:            meta.Cluster,
		Endpoint:           meta.Endpoint,
		CreatedAt:          plan.Time(meta.CreatedAt),
		SystemNamespaceUID: systemNamespaceUID,
	}
}

// newBound opens command's plan for the instance meta records: the protocol,
// this farcast's stamp, and the target. identity is who the plan reads the
// cluster as ("reader" or "none"), and systemNamespaceUID the uid of
// farcast-system it read ("" for none). The command adds its stage, options,
// facts and blocks.
func newBound(command string, meta *config.InstanceMetadata, identity, systemNamespaceUID string) plan.Bound {
	return plan.Bound{
		Protocol:        plan.Protocol,
		FarCast:         planStamp(),
		Command:         command,
		Instance:        meta.Name,
		Target:          planTarget(meta, systemNamespaceUID),
		ClusterIdentity: identity,
	}
}

// applyFacts is a write fact for each document of an apply stream, in the
// stream's order: what it is and where it goes, as the stream's own check
// identifies it (kube.SplitStream), and the SHA-256 of the document's bytes
// as rendered. Every one is an apply, forced (§5.3, Choice 6 (c)) and at no
// resourceVersion.
func applyFacts(stream []byte) ([]plan.Fact, error) {
	return applyFactsAt(stream, "")
}

// applyFactsAt is applyFacts for a stream rendered at the resourceVersion
// rv it was read at, "" for none: the stream is split as cluster.ApplyAt
// splits it (kube.AllowResourceVersion(rv)), so its one document may carry
// rv, and each fact binds rv (ADR 0023 M2.7, A30-40). run's egress policy is
// the one such stream.
func applyFactsAt(stream []byte, rv string) ([]plan.Fact, error) {
	docs, err := kube.SplitStream(stream, kube.AllowResourceVersion(rv))
	if err != nil {
		return nil, err
	}
	facts := make([]plan.Fact, 0, len(docs))
	for _, d := range docs {
		sum := sha256.Sum256(d.Raw)
		facts = append(facts, plan.WriteFact{
			Type: plan.TypeWrite, API: d.Kind.APIVersion, Kind: d.Kind.Kind, Namespace: d.Namespace, Name: d.Name,
			Method: plan.WriteApply, Force: true, ResourceVersion: rv, SHA256: hex.EncodeToString(sum[:]),
		})
	}
	return facts, nil
}

// withIdentityRoute is b with its identity_route fact (ADR 0024 M3b.8,
// S10d): the route the record meta names for the writer, the identity the
// plan's consent opens, so a record edited to another route changes the
// digest. It goes after the command's own facts and before the notices that
// end them, which stay last (run's rule, A28-8). A blocked plan carries no
// facts, and is returned as it is. Every plan of the commands that write to
// a cluster calls it as its last step.
func withIdentityRoute(b plan.Bound, meta *config.InstanceMetadata) plan.Bound {
	if len(b.Blocked) > 0 {
		return b
	}
	at := len(b.Facts)
	for at > 0 {
		if _, ok := factValue(b.Facts[at-1]).(plan.NoticeFact); !ok {
			break
		}
		at--
	}
	route := plan.IdentityRouteFact{Type: plan.TypeIdentityRoute, Writer: string(routeOf(meta, config.RoleWriter))}
	b.Facts = slices.Insert(slices.Clone(b.Facts), at, plan.Fact(route))
	return b
}

// noticeFact is a line a command prints, as a plan carries it: under --plan
// only the plan shows it (A23-26).
func noticeFact(text string) plan.NoticeFact {
	return plan.NoticeFact{Type: plan.TypeNotice, Text: text}
}

// blockOf is a refusal carried in a plan (A23-18): the plan prints it, and
// --confirm refuses with it. Its kind is the one the router would give the
// error, so it is always one of the closed set; its message is the error's
// own text.
func blockOf(err error) plan.Block {
	return plan.Block{Kind: kindOf(classified(err)), Message: err.Error()}
}

// planChanged is --confirm's refusal when the recomputed plan is not the one
// confirmed: kind plan_changed, naming both digests.
func planChanged(now, given string) error {
	return withKind(kindPlanChanged, fmt.Errorf("the plan for this command is now %s, not the %s given to --confirm: "+
		"something it binds has changed since the plan was made; run it with --plan to review the new one. Nothing was written.",
		now, given))
}

// msgAskAgain ends the plan_changed refusal of an interactive run (ADR 0024
// M3b.8): its plan was shown and answered in a terminal, so the way on is
// to run it again and answer the new one.
const msgAskAgain = "run the command again to review the new plan"

// changedAfterPlan is the refusal of a command that finds, after its plan
// was decided and before it writes what the plan said, that something the
// plan relied on is no longer so. m is the mode in whose words it is said,
// which a command whose interactive run may take the record-only summary
// threads as answeredIn gives it. Under --confirm the plan changed: kind
// plan_changed, ending with msgPlanAgain. Under consentAsk it changed too
// (ADR 0024 M3b.8, N1): the plan was made before the question and shown with
// it, the reader's or one that read no cluster, the operator read it, and the
// writer acts after a human pause, so what the writer finds is plan_changed,
// ending with msgAskAgain. A --yes run made its plan a moment before as the
// writer, and consented to no plan shown: internal, with msg alone. So does
// an interactive run on the summary path (askSummary), whose plan the writer
// made after the yes and which showed none to review again: its command
// passes consentYes in its place (answeredIn).
func changedAfterPlan(m consentMode, msg string) error {
	switch m {
	case consentConfirm:
		return withKind(kindPlanChanged, errors.New(msg+"; "+msgPlanAgain))
	case consentAsk:
		return withKind(kindPlanChanged, errors.New(msg+"; "+msgAskAgain))
	}
	return errors.New(msg)
}

// answeredIn is the mode in whose words a command answered in m refuses
// what it finds changed after its plan (changedAfterPlan, confirmedCluster,
// inAskWords), given whether that plan was the reader's, read before the
// question and shown with it (byReader; ADR 0024 M3b.8, N1): m itself, but
// consentYes for an interactive run whose plan the writer made after its
// yes, on an instance with no reader route (the summary path, askSummary),
// which showed no plan, and so is refused as --yes is: internal, with the
// message alone. The commands that take the summary path thread byReader
// from who made their plan's reads (kernel deploy's and run's as, storage
// deploy's planned).
func answeredIn(m consentMode, byReader bool) consentMode {
	if m == consentAsk && !byReader {
		return consentYes
	}
	return m
}

// refuseBlocked is --confirm's refusal of a plan that carries blocks: the
// first one's kind and message.
func refuseBlocked(b plan.Bound) error {
	return withKind(b.Blocked[0].Kind, errors.New(b.Blocked[0].Message))
}

// confirmPlan is --confirm's check of the plan it recomputed: its digest must
// be the one given (planChanged otherwise), and then it must carry no block
// (refuseBlocked). The digest is compared first, so a blocked plan that
// changed says it changed.
func confirmPlan(b plan.Bound, given string) error {
	now, err := boundDigest(b)
	if err != nil {
		return err
	}
	if now != given {
		return planChanged(now, given)
	}
	if len(b.Blocked) > 0 {
		return refuseBlocked(b)
	}
	return nil
}

// boundDigest is the digest of the plan b: of its canonical bytes.
func boundDigest(b plan.Bound) (string, error) {
	c, err := plan.Canonical(b)
	if err != nil {
		return "", err
	}
	return plan.DigestOf(c), nil
}

// printPlan is --plan's output: the document in JSON, the rendering in human
// mode. now is the command's own clock, for generated_at. A blocked plan is
// printed too, and is not an error: --plan exits 0 (A23-7).
func printPlan(env *Env, b plan.Bound, now time.Time) error {
	return printPlanSeen(env, b, now, nil)
}

// printPlanSeen is printPlan with what the command found out beside the plan
// (plan.Document.Seen).
func printPlanSeen(env *Env, b plan.Bound, now time.Time, seen []string) error {
	r, err := newPlanResult(env, b, now, seen...)
	if err != nil {
		return err
	}
	return env.Printer.Print(r)
}

// newPlanResult is b printed at now, with the line that confirms it.
func newPlanResult(env *Env, b plan.Bound, now time.Time, seen ...string) (planResult, error) {
	doc, err := plan.NewDocument(b, now, seen...)
	if err != nil {
		return planResult{}, err
	}
	return planResult{Document: doc, typed: b, confirm: confirmLine(env, doc.Digest)}, nil
}

// printNotices prints the plan's notices in an interactive, --yes or
// --confirm run (A23-26): once each, in the command's own words, on stderr,
// before the prompt or, under --confirm, right after the comparison. Under
// --plan they are facts and nothing prints them but the plan. Under --events
// nothing is printed (planNotice).
func printNotices(w io.Writer, b plan.Bound) {
	for _, f := range b.Facts {
		if n, ok := factValue(f).(plan.NoticeFact); ok {
			planNotice(w, n.Text)
		}
	}
}

// confirmLine is the rendering's last line: the command line that confirms
// the plan whose digest is digest (design §9.6, A23-17). It is the command
// line the plan was printed for, with every token that sets --plan or
// --confirm dropped, then --confirm <digest>; so the deploy plan that
// 'run --confirm <fetch digest>' prints carries its own digest only.
//
// The tokens are read as the router read them: the global flags up to the
// command name are kept as they were, and after it each token is classified
// by the command's own flag set, so a value-taking flag's value is never read
// as a flag (--source --plan sets source), and the one token after a bare --
// is an operand (-- --plan). With no command line (a test that calls Run
// directly), or a token that would not print as itself, it is the fallback,
// which names no argument.
func confirmLine(env *Env, digest string) string {
	words, ok := confirmWords(env.Argv, env.Flags)
	if !ok {
		return "To do exactly this: run the same command with --confirm " + digest
	}
	quoted := make([]string, 0, len(words)+3)
	quoted = append(quoted, "farcast")
	for _, w := range words {
		quoted = append(quoted, shellWord(w))
	}
	quoted = append(quoted, "--confirm", digest)
	return "To do exactly this: " + strings.Join(quoted, " ")
}

// confirmWords is argv with every token that sets plan or confirm dropped,
// classified by fs as the router's parse classifies it; false when it cannot
// be rebuilt.
func confirmWords(argv []string, fs *flag.FlagSet) ([]string, bool) {
	if argv == nil || fs == nil {
		return nil, false
	}
	for _, a := range argv {
		if !output.Printable(a) {
			return nil, false
		}
	}

	// The global flags before the command name, parsed as run parses them.
	var opts globalOpts
	gfs := flag.NewFlagSet("farcast", flag.ContinueOnError)
	gfs.SetOutput(io.Discard)
	opts.registerRoot(gfs)
	if err := gfs.Parse(argv); err != nil {
		return nil, false
	}
	rest := gfs.Args()
	if len(rest) == 0 {
		return nil, false
	}
	at := len(argv) - len(rest)
	words := append([]string(nil), argv[:at+1]...)

	for i := at + 1; i < len(argv); {
		t := argv[i]
		if t == "--" {
			// parseInterspersed: the flag package stops at --, the next token
			// is an operand, and parsing resumes after it. A -- with nothing
			// after it changes nothing, and is dropped so it cannot make the
			// appended --confirm an operand.
			if i+1 < len(argv) {
				words = append(words, t, argv[i+1])
			}
			i += 2
			continue
		}
		if len(t) < 2 || t[0] != '-' {
			words = append(words, t)
			i++
			continue
		}
		name := strings.TrimPrefix(t[1:], "-")
		if name == "" || name[0] == '-' || name[0] == '=' {
			return nil, false
		}
		hasValue := false
		if eq := strings.IndexByte(name, '='); eq >= 0 {
			name, hasValue = name[:eq], true
		}
		f := fs.Lookup(name)
		if f == nil {
			return nil, false
		}
		takesNext := !hasValue && !isBoolFlag(f)
		if takesNext && i+1 >= len(argv) {
			return nil, false
		}
		if name != "plan" && name != "confirm" {
			words = append(words, t)
			if takesNext {
				words = append(words, argv[i+1])
			}
		}
		i++
		if takesNext {
			i++
		}
	}
	return words, true
}

// isBoolFlag is the flag package's own test of a flag that takes no value
// after it.
func isBoolFlag(f *flag.Flag) bool {
	b, ok := f.Value.(interface{ IsBoolFlag() bool })
	return ok && b.IsBoolFlag()
}

// shellSafe is a word every POSIX shell, and zsh, reads as itself, unquoted.
// An = may not begin it: zsh, macOS's default shell, reads an unquoted word
// that begins with = as the path of the command it names (its EQUALS
// option, on by default), so `--config =ls` would run with /bin/ls.
var shellSafe = regexp.MustCompile(`^[A-Za-z0-9_@%+:,./-][A-Za-z0-9_@%+=:,./-]*$`)

// shellWord is s as a POSIX shell word: bare when it is safe, single-quoted
// otherwise, with each single quote written as a closing quote, an
// escaped quote, and an opening quote.
func shellWord(s string) string {
	if shellSafe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
