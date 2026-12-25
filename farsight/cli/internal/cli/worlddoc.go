package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	dsdeploy "github.com/sofmon/farcast/datasphere/deploy"
	"github.com/sofmon/farcast/farsight/cli/internal/buildinfo"
	"github.com/sofmon/farcast/farsight/cli/internal/cluster"
	"github.com/sofmon/farcast/farsight/cli/internal/components"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/keyholder"
	fldeploy "github.com/sofmon/farcast/fatline/deploy"
	"github.com/sofmon/farcast/fatline/policy"
	"github.com/sofmon/farcast/shrike"
	"github.com/sofmon/farcast/technocore/cost"
	tcdeploy "github.com/sofmon/farcast/technocore/deploy"
	"github.com/sofmon/farcast/technocore/kernel"
	"github.com/sofmon/farcast/technocore/pricing"
)

// The world document, schema 3: one instance, map-ready (farsight/cli/README.md,
// "farcast world"). Everything here is a pure function of what was gathered
// plus the clock — no I/O, no time.Now — so the golden vectors under
// testdata/world are byte-stable and the read route can later serve the very
// same document from inside the instance.

// worldSchema is the schema of both documents the FarCast app reads, this one
// and 'instances'. Schema 3 (ADR 0024 M3b.12) carries the in-process
// client's error kinds, credential_expired among them, and never the six
// retired; each group's apps_error; six sections, identity the sixth, which
// may be skipped not_federated; the instance's identity, its routes, its
// anchor's grade and its pool's providers counted; the alerts anchor_expiring,
// anchor_expired and unknown_provider; and in 'instances' each entry's
// identity, its reader's state and the pending installs and device adds.
const worldSchema = 3

const (
	// checkpointStaleAfter is three default checkpoint intervals.
	checkpointStaleAfter = 15 * time.Minute
	// lineStaleAfter is how long since a line was last observed before it
	// is drawn as stale; it is also the window a refusal or a drift must
	// fall in to raise an alert.
	lineStaleAfter = time.Hour
	// keeperSeenWithin is how recently a keeper's tunnel row must have been
	// seen for the keeper to read as healthy.
	keeperSeenWithin = 24 * time.Hour
	// hostCap is how many hosts a document draws.
	hostCap = 200
	// managedSelector discovers the namespaces Planck created.
	managedSelector = "app.kubernetes.io/managed-by=farcast"
)

// Evidence, strongest first. "planned" is never emitted: nothing in a live
// world is decided and unbuilt.
const (
	evidenceObserved = "observed"
	evidenceDenied   = "denied"
	evidenceDeclared = "declared"
)

func evidenceRank(e string) int {
	switch e {
	case evidenceObserved:
		return 0
	case evidenceDenied:
		return 1
	default:
		return 2
	}
}

// Component and application states.
const (
	stateRunning     = "running"
	stateStarting    = "starting"
	stateStopped     = "stopped"
	stateNotDeployed = "not_deployed"
	stateUnknown     = "unknown"
	// stateNotFederated is the identity section skipped because the
	// record's reader is not on the certificate route (ADR 0024 M3b.12):
	// only that route's reader lists the pool's providers.
	stateNotFederated = "not_federated"
)

// Component roles.
const (
	roleBoundary = "boundary"
	roleMonitor  = "monitor"
	roleKernel   = "kernel"
	roleStorage  = "storage"
)

// ------------------------------------------------------------ wire types

// buildStamp is the CLI that wrote a document: an input, like the clock, so a
// vector does not change with the build that checks it.
type buildStamp struct {
	Version string `json:"version"`
	Commit  string `json:"commit"`
}

func currentStamp() buildStamp {
	info := buildinfo.Get()
	return buildStamp{Version: info.Version, Commit: info.Commit}
}

// wireTime is a time on the wire: UTC, whole seconds, RFC 3339 — never Go's
// default RFC3339Nano, whose fractional seconds a strict ISO 8601 decoder
// refuses.
type wireTime time.Time

func (t wireTime) MarshalJSON() ([]byte, error) {
	return json.Marshal(time.Time(t).UTC().Truncate(time.Second).Format(time.RFC3339))
}

// UnmarshalJSON reads a time back, so a document round-trips in tests.
func (t *wireTime) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	v, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return err
	}
	*t = wireTime(v)
	return nil
}

// optTime is t on the wire, or null when it is the zero time.
func optTime(t time.Time) *wireTime {
	if t.IsZero() {
		return nil
	}
	w := wireTime(t)
	return &w
}

// cents is the one rounding rule for money on the wire.
func cents(usd float64) int64 { return int64(math.Round(usd * 100)) }

func ptr[T any](v T) *T { return &v }

// marshalJSON is json.Marshal without HTML escaping, for a MarshalJSON method:
// the printer writes documents unescaped, and a part encoded on its own must
// read the same as the whole.
func marshalJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// notRead is a part of the document that could not be read.
type notRead struct {
	Read bool `json:"read"`
}

// sectionProblem is why a section could not be read: a kind from the closed
// set and the message that explains it.
type sectionProblem struct {
	Kind    string `json:"kind"`
	Message string `json:"message"`
}

// sectionStatus is one section's outcome: read, failed, or skipped because
// there is nothing to read (a seal with no keyholder recorded).
type sectionStatus struct {
	Read    bool            `json:"read"`
	Skipped string          `json:"skipped,omitempty"`
	Error   *sectionProblem `json:"error,omitempty"`
}

type worldSections struct {
	Spend   sectionStatus `json:"spend"`
	Apps    sectionStatus `json:"apps"`
	Policy  sectionStatus `json:"policy"`
	Network sectionStatus `json:"network"`
	Seal    sectionStatus `json:"seal"`
	// Identity is the instance's pool's providers, read at IAM's API as the
	// reader on the certificate route, and skipped on every other route
	// (ADR 0024 M3b.12).
	Identity sectionStatus `json:"identity"`
}

type worldDoc struct {
	Schema      int           `json:"schema"`
	GeneratedAt wireTime      `json:"generated_at"`
	FarCast     buildStamp    `json:"farcast"`
	Instance    worldInstance `json:"instance"`
	Groups      []worldGroup  `json:"groups"`
	Hosts       []worldHost   `json:"hosts"`
	Lines       []any         `json:"lines"`
	Devices     []worldDevice `json:"devices"`
	Alerts      []worldAlert  `json:"alerts"`
	Sections    worldSections `json:"sections"`
}

type worldInstance struct {
	Name         string           `json:"name"`
	Status       string           `json:"status"`
	CloudLogging string           `json:"cloud_logging"`
	Spend        any              `json:"spend"`   // notRead or worldSpend
	Network      any              `json:"network"` // notRead or worldNetwork
	Components   []worldComponent `json:"components"`
	HostsOmitted int              `json:"hosts_omitted"`
	Caveats      []string         `json:"caveats"`
	// Identity is the record's identity (ADR 0024 M3b.12), or null for a
	// record whose identity farcast refuses, or that names another
	// instance.
	Identity *worldIdentity `json:"identity"`
}

// worldIdentity is what the document says of the instance's identity: the
// routes, the worst grade of this machine's anchors (anchorGrade), and the
// pool's providers, notRead or providerCounts. No ID, number, pool,
// provider, account or project is in it.
type worldIdentity struct {
	Routes    identityRoutes `json:"routes"`
	Anchor    string         `json:"anchor"`
	Providers any            `json:"providers"` // notRead or providerCounts
}

// providerCounts is the pool's providers as the identity section counted
// them: how many this machine knows and how many it does not.
type providerCounts struct {
	Read    bool `json:"read"`
	Known   int  `json:"known"`
	Unknown int  `json:"unknown"`
}

type worldSpend struct {
	Read               bool      `json:"read"`
	Currency           string    `json:"currency"`
	Period             string    `json:"period"`
	PeriodStart        *wireTime `json:"period_start"`
	PeriodEnd          *wireTime `json:"period_end"`
	TotalCents         int64     `json:"total_cents"`
	ExpectedCents      int64     `json:"expected_cents"`
	ConfirmedCents     *int64    `json:"confirmed_cents"`
	HasConfirmation    bool      `json:"has_confirmation"`
	ConfirmedThrough   *wireTime `json:"confirmed_through"`
	LimitCents         *int64    `json:"limit_cents"`
	RecordedLimitCents *int64    `json:"recorded_limit_cents"`
	Level              string    `json:"level"`
	ObservedAt         *wireTime `json:"observed_at"`
	CheckpointStale    bool      `json:"checkpoint_stale"`
	// AtFloor is whether the kernel recorded the instance floor, and null
	// when the kernel that wrote the checkpoint records no such thing.
	AtFloor    *bool       `json:"at_floor"`
	Floor      *worldFloor `json:"floor"`
	NotMetered []string    `json:"not_metered"`
	Caveats    []string    `json:"caveats"`
}

// worldFloor is the kernel's floor record (ADR 0009 decision 8): since when,
// what still burns, and the levers it names and takes neither of.
type worldFloor struct {
	Since *wireTime `json:"since"`
	// StillBurningMonthCents is the kernel's hourly figure for what still
	// burns, at the billing convention's 730 hours a month — the unit every
	// floor in this project is stated in.
	StillBurningMonthCents int64 `json:"still_burning_month_cents"`
	// Levers are the kernel's ids, in its order: "drop_carrier",
	// "release_instance".
	Levers []string `json:"levers"`
}

type worldNetwork struct {
	Read            bool      `json:"read"`
	Replica         *string   `json:"replica"`
	Since           *wireTime `json:"since"`
	FatLineReplicas *int      `json:"fatline_replicas"`
}

type worldComponent struct {
	Role    string  `json:"role"`
	Name    string  `json:"name"`
	State   string  `json:"state"`
	Ready   *int    `json:"ready"`
	Desired *int    `json:"desired"`
	Version *string `json:"version"`
	// Go is the Go release that compiled the component's image, from this
	// machine's record of where that image came from (ADR 0023 decision 6).
	// It is set exactly when Version is and that record names the same
	// image; otherwise null, never guessed.
	Go *string `json:"go"`
}

type worldGroup struct {
	Namespace  string           `json:"namespace"`
	Metered    *bool            `json:"metered"`
	Provenance *worldProvenance `json:"provenance"`
	Apps       []worldApp       `json:"apps"`
	// AppsError is why this namespace's workloads were not read while the
	// rest were (P5, A18-1): the reader may not read it. It is null when they
	// were read, and when the apps section failed as a whole, whose own error
	// says why. With it set, the group holds no workload: an application a
	// line names there is drawn with its state unknown.
	AppsError *sectionProblem `json:"apps_error"`
}

type worldProvenance struct {
	Repository     string    `json:"repository"`
	Ref            string    `json:"ref"`
	Commit         string    `json:"commit"`
	ManifestDigest string    `json:"manifest_digest"`
	DeployedAt     *wireTime `json:"deployed_at"`
	StorageWired   bool      `json:"storage_wired"`
}

type worldApp struct {
	Name       string  `json:"name"`
	State      string  `json:"state"`
	Ready      *int    `json:"ready"`
	Desired    *int    `json:"desired"`
	StoppedBy  *string `json:"stopped_by"`
	MonthCents *int64  `json:"month_cents"`
}

type worldHost struct {
	Name   string   `json:"name"`
	SeenAs []string `json:"seen_as"`
}

type lineEnd struct {
	App       string `json:"app,omitempty"`
	Host      string `json:"host,omitempty"`
	Device    string `json:"device,omitempty"`
	Component string `json:"component,omitempty"`
}

type linePort struct {
	Port             *int      `json:"port"`
	Evidence         string    `json:"evidence"`
	Count            *int64    `json:"count"`
	Fails            *int64    `json:"fails"`
	Reason           *string   `json:"reason"`
	LastSeen         *wireTime `json:"last_seen"`
	NoLongerDeclared bool      `json:"no_longer_declared"`
}

type egressLine struct {
	Kind     string     `json:"kind"`
	From     lineEnd    `json:"from"`
	To       lineEnd    `json:"to"`
	Evidence string     `json:"evidence"`
	Ports    []linePort `json:"ports"`
	Stale    bool       `json:"stale"`
	Drift    *bool      `json:"drift"`
	LastSeen *wireTime  `json:"last_seen"`
	Since    *wireTime  `json:"since"`
}

type tunnelLine struct {
	Kind      string  `json:"kind"`
	From      lineEnd `json:"from"`
	To        lineEnd `json:"to"`
	Evidence  string  `json:"evidence"`
	LabelHint string  `json:"label_hint"`
}

type keeperLine struct {
	Kind     string    `json:"kind"`
	From     lineEnd   `json:"from"`
	To       lineEnd   `json:"to"`
	Evidence string    `json:"evidence"`
	LastSeen *wireTime `json:"last_seen"`
	Stale    bool      `json:"stale"`
}

type watchLine struct {
	Kind     string    `json:"kind"`
	From     lineEnd   `json:"from"`
	To       lineEnd   `json:"to"`
	Evidence string    `json:"evidence"`
	Since    *wireTime `json:"since"`
}

type storageLine struct {
	Kind      string  `json:"kind"`
	From      lineEnd `json:"from"`
	To        lineEnd `json:"to"`
	Evidence  string  `json:"evidence"`
	LabelHint string  `json:"label_hint"`
}

type worldDevice struct {
	ID     string `json:"id"`
	Role   string `json:"role"`
	Name   string `json:"name,omitempty"`
	Health string `json:"health,omitempty"`
}

type alertSubject struct {
	App       string `json:"app,omitempty"`
	Component string `json:"component,omitempty"`
	Device    string `json:"device,omitempty"`
	Instance  bool   `json:"instance,omitempty"`
}

func (s alertSubject) key() string {
	switch {
	case s.App != "":
		return "app:" + s.App
	case s.Component != "":
		return "component:" + s.Component
	case s.Device != "":
		return "device:" + s.Device
	default:
		return "instance"
	}
}

type worldAlert struct {
	ID       string       `json:"id"`
	Kind     string       `json:"kind"`
	Severity string       `json:"severity"`
	Subject  alertSubject `json:"subject"`
	Title    string       `json:"title"`
}

const (
	severityCritical = "critical"
	severityWarning  = "warning"
)

// ------------------------------------------------------------ inputs

// worldInputs is everything a world document is built from. The gather layer
// fills it by reading; a vector fills it with literals.
type worldInputs struct {
	Now   time.Time
	Stamp buildStamp
	Name  string
	Meta  *config.InstanceMetadata

	Apps    appsInput
	Spend   spendInput
	Policy  policyInput
	Network networkInput
	Seal    sealInput
	// Identity is the identity section's reading (readIdentity). A zero
	// input reads as not read, or as skipped on a record whose reader is
	// not on the certificate route.
	Identity identityInput
}

// identityInput is the identity section (ADR 0024 M3b.12): why the
// instance's pool's providers were not read, or, with Read, how many of
// them this machine knows and how many it does not. Only readIdentity's
// success sets Read, so a zero input never reads as read with no providers.
type identityInput struct {
	Problem        *sectionProblem
	Read           bool
	Known, Unknown int
}

// appsInput is the apps section: FarCast's own workloads, the namespaces the
// cluster lists as FarCast's, each one's workloads, and the kernel's metered
// list.
type appsInput struct {
	// Problem is a workload or namespace read that failed. Every workload
	// state is then unknown.
	Problem    *sectionProblem
	System     []cluster.Workload
	Namespaces []string
	Workloads  map[string][]cluster.Workload
	// Unread are the namespaces whose workloads the reader may not read, and
	// why (P5): each is still a group, marked, while the rest are read.
	Unread map[string]*sectionProblem
	// Meter is the technocore-namespaces document.
	Meter meterInput
}

type meterInput struct {
	Problem    *sectionProblem
	Namespaces []string
}

// spendInput is the kernel's checkpoint, as the ConfigMap holds it.
type spendInput struct {
	Problem *sectionProblem
	Found   bool
	Raw     string
}

type policyInput struct {
	Problem *sectionProblem
	Doc     *policy.Document
}

type networkInput struct {
	Problem *sectionProblem
	// Tunnel is true when the tunnel opened: that read is the tunnel line's
	// evidence, whether or not the monitor then answered.
	Tunnel   bool
	Snapshot shrike.Snapshot
	// OperatorToken is this machine's own leaf's token, which tells the
	// operator's tunnel rows from another leaf's.
	OperatorToken string
}

type sealInput struct {
	Problem  *sectionProblem
	Skipped  bool
	Replicas []replicaRead
}

type replicaRead struct {
	Ordinal int
	State   *keyholder.State
	Problem *sectionProblem
}

// ------------------------------------------------------------ the builder

// worldBuilder holds the document while it is built.
type worldBuilder struct {
	in   worldInputs
	meta *config.InstanceMetadata
	now  time.Time
	doc  worldDoc

	spendRead bool
	spendBody *worldSpend
	byApp     map[string]float64
	// costStops is every namespace/deployment the checkpoint records the
	// cost guard as having stopped.
	costStops map[string]bool

	groups map[string]*worldGroup
	// The kernel's metered list, whether it was read, and the namespaces
	// this machine's record says the kernel was deployed to meter: a group
	// is metered by the same rule whenever it is first named.
	meterRead     bool
	metered       map[string]bool
	recordMetered map[string]bool
	// undrawn counts, per namespace, the policy and monitor rows that name an
	// application no group can hold — farcast-system's — so they are said
	// rather than lost.
	undrawn map[string]int
	// declared is every (tenant, host key) the policy declares.
	declared map[string]bool
	// hostSeen is every raw spelling of each host key.
	hostSeen map[string]map[string]bool
	egress   map[string]*egressAcc

	lines  []lineEntry
	alerts []worldAlert

	caveats        []string
	spendCaveats   []string
	fatlineDesired *int
}

type egressAcc struct {
	tenant, host string
	ports        []linePort
	drift        bool
}

// buildWorld is the whole document from its inputs. Pure: the same inputs
// give the same bytes.
func buildWorld(in worldInputs) worldDoc {
	b := &worldBuilder{
		in:       in,
		meta:     in.Meta,
		now:      in.Now.UTC().Truncate(time.Second),
		groups:   map[string]*worldGroup{},
		undrawn:  map[string]int{},
		declared: map[string]bool{},
		hostSeen: map[string]map[string]bool{},
		egress:   map[string]*egressAcc{},
	}
	if b.meta == nil {
		b.meta = &config.InstanceMetadata{}
	}
	b.doc = worldDoc{
		Schema:      worldSchema,
		GeneratedAt: wireTime(b.now),
		FarCast:     in.Stamp,
		Instance: worldInstance{
			Name:         in.Name,
			Status:       b.meta.Status,
			CloudLogging: cloudLoggingOf(b.meta.CloudLogging),
			Spend:        notRead{},
			Network:      notRead{},
		},
	}
	b.components()
	b.spend()
	b.groupsAndApps()
	b.monthCents()
	b.policyLines()
	b.networkLines()
	b.storageLines()
	b.hostsAndEgress()
	b.devicesAndKeepers()
	b.identity()
	b.raiseAlerts()
	b.sections()
	b.finish()
	return b.doc
}

// cloudLoggingOf maps the record's logging setting onto the wire: what the
// provider read back as system-only, never verified, or something else.
func cloudLoggingOf(v string) string {
	switch v {
	case config.CloudLoggingSystem:
		return "system_only"
	case "":
		return "unverified"
	default:
		return stateUnknown
	}
}

// problem is a section problem with every address, cloud name and account in
// its message replaced by what it is. A cluster error can name the control
// plane, a tunnel error the carrier, and an API server's refusal the account
// it ran as, the instance's reader: the document never carries any of them.
func (b *worldBuilder) problem(p *sectionProblem) *sectionProblem {
	if p == nil {
		return nil
	}
	return &sectionProblem{Kind: p.Kind, Message: scrubMessage(p.Message, b.meta)}
}

// emailLike is anything shaped like an account: a person's, or a service
// account's, the instance's reader in either of its forms among them
// (…@<project>.iam.gserviceaccount.com, or …@<name>.invalid on a test
// cluster).
var emailLike = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)

// recordedReader matches the reader email meta records, whatever its case,
// as it is written and as %q writes it, or is nil when no reader with an @ is
// recorded. openCluster's refusal of a reader that is not the derived one
// prints the recorded email, quoted (A18-8), and one emailLike does not take
// for an account — a dotless domain, an internationalized one, one holding a
// character that does not print — is still one. A value with no @ is no
// account, and nothing is replaced for it.
func recordedReader(meta *config.InstanceMetadata) *regexp.Regexp {
	if meta.Reader == nil || !strings.Contains(meta.Reader.Email, "@") {
		return nil
	}
	email := meta.Reader.Email
	quoted := strconv.Quote(email)
	quoted = quoted[1 : len(quoted)-1]
	forms := regexp.QuoteMeta(quoted)
	if quoted != email {
		forms += "|" + regexp.QuoteMeta(email)
	}
	return regexp.MustCompile("(?i)(?:" + forms + ")")
}

// principalSubject is a Workload Identity principal's subject (ADR 0024
// M3b.7):
// principal://iam.googleapis.com/projects/<n>/locations/global/workloadIdentityPools/<pool>/subject/<x>.
// On the certificate route the subject is a role's ID, the anchor's subject
// in this machine's identity store, which the record does not hold, so no
// value of the record finds it: it is replaced by its place in the
// principal. It is found after the pool's .../workloadIdentityPools/<pool>/subject/,
// whose three separators are each matched in any of these forms: literal
// (/); percent-encoded (%2F), at any depth of %25 (%252F, %25252F, and so
// on); JSON-escaped with any number of backslashes before the / (\/, and
// a JSON-in-JSON \\\/); a JSON-escaped one that was then percent-encoded,
// its backslashes each at any depth of %25 and its / either percent-encoded
// at any depth of %25 (%5C%2F, %255C%252F, %5C%5C%2F; ADR 0024 M3b.12, F8b)
// or left as it is (%5C/, %5C%5C/: what Go's URL path encoder, url.URL's
// EscapedPath and String, and so net/http's *url.Error, make of it); and in
// any case (an upper-case PRINCIPAL:// or path, a %2f, a %5c). A %5C/ that
// is no separator of a principal's is left as it is. The pool's segment
// runs up to the next /, %, backslash, white space, quote, < or >. The
// subject is taken only in the role ID's alphabet (a role ID is 32
// lowercase hex digits, devicekey's RoleID; letters, digits, _ and - are
// taken, to cover an ID in any case or of another shape), so a ',', '.',
// ')', '%', '?' or '/' that follows it is kept. The project's number and
// the pool are left to their own replacements.
var principalSubject = regexp.MustCompile(`(?i)(workloadIdentityPools(?:/|%(?:25)*2F|\\+/|(?:%(?:25)*5C)+(?:%(?:25)*2F|/))[^/\s"'<>\\%]+(?:/|%(?:25)*2F|\\+/|(?:%(?:25)*5C)+(?:%(?:25)*2F|/))subject(?:/|%(?:25)*2F|\\+/|(?:%(?:25)*5C)+(?:%(?:25)*2F|/)))[A-Za-z0-9_-]+`)

// identityValues are the values of meta's identity (ADR 0024 M3b.7) a
// message may carry, each with what it is: the pool's, the three accounts'
// and every provider's ID, this device's and the others' it knows, and the
// condition's title. The project's number is replaceNumber's.
func identityValues(meta *config.InstanceMetadata) [][2]string {
	id := meta.Identity
	if id == nil {
		return nil
	}
	out := [][2]string{
		{id.Pool, "<pool>"},
		{id.ReaderAccount, "<account>"}, {id.WriterAccount, "<account>"}, {id.NodeAccount, "<account>"},
		{id.ConditionTitle, "<condition>"},
	}
	for _, r := range id.Roles {
		out = append(out, [2]string{r.Provider, "<provider>"})
	}
	for _, k := range id.Known {
		out = append(out, [2]string{k.Provider, "<provider>"})
	}
	return out
}

// replaceNumber replaces each number in msg that no digit stands beside, so a
// status code, a count or a time that holds the same digits inside a longer
// run is left as it is. number is not empty.
//
// A digit before the number that is the second hex digit of a URL's %XX
// escape is no digit beside it: in projects%20<number> the 0 is the escape's
// (a space), not the number's, so the number is replaced. Only one escape is
// undone: in a twice-escaped projects%2520<number> the 0 is taken for a
// digit beside the number, which is kept (a known limit, docs/backlog.md
// B34).
func replaceNumber(msg, number, to string) string {
	var b strings.Builder
	last := 0
	for from := 0; ; {
		i := strings.Index(msg[from:], number)
		if i < 0 {
			break
		}
		i += from
		end := i + len(number)
		escape := i >= 3 && msg[i-3] == '%' && isHex(msg[i-2])
		before := i > 0 && isDigit(msg[i-1]) && !escape
		if before || (end < len(msg) && isDigit(msg[end])) {
			from = i + 1
			continue
		}
		b.WriteString(msg[last:i])
		b.WriteString(to)
		last, from = end, end
	}
	b.WriteString(msg[last:])
	return b.String()
}

// isDigit reports whether c is an ASCII digit.
func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// isHex reports whether c is an ASCII hex digit.
func isHex(c byte) bool { return isDigit(c) || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') }

func scrubMessage(msg string, meta *config.InstanceMetadata) string {
	// A principal's subject first, while the principal around it is still
	// whole: it is a role's ID, which no value of the record names.
	msg = principalSubject.ReplaceAllString(msg, "${1}<subject>")
	// Accounts next, before a project inside a service account's address
	// is replaced and leaves the rest of the address behind. The recorded
	// reader by name, then anything else shaped like an account. emailLike
	// takes the certificate route's reader email by its shape: the account
	// and the project config.ServiceAccountEmail builds it from are inside
	// emailLike's classes, in either case.
	if re := recordedReader(meta); re != nil {
		msg = re.ReplaceAllLiteralString(msg, "<account>")
	}
	msg = emailLike.ReplaceAllLiteralString(msg, "<account>")

	type sub struct{ from, to string }
	var subs []sub
	add := func(from, to string) {
		if strings.TrimSpace(from) != "" {
			subs = append(subs, sub{from, to})
		}
	}
	if meta.Carrier != nil {
		add(meta.Carrier.Endpoint, "<carrier>")
		if host, _, ok := strings.Cut(meta.Carrier.Endpoint, ":"); ok {
			add(host, "<carrier>")
		}
	}
	add(meta.Endpoint, "<control plane>")
	if meta.Storage != nil {
		add(meta.Storage.Bucket, "<bucket>")
	}
	add(meta.Cluster, "<cluster>")
	add(meta.Project, "<project>")
	for _, v := range identityValues(meta) {
		add(v[0], v[1])
	}
	// Longest first, so a host:port is replaced whole before its host is.
	// Each in any case (ADR 0024 M3b.12, F8): a message may echo a value in
	// another case than the record holds it, a pool inside an upper-cased
	// principal, a host a TLS or proxy message upper-cases. The values are
	// literals, never patterns.
	sort.SliceStable(subs, func(i, j int) bool { return len(subs[i].from) > len(subs[j].from) })
	for _, s := range subs {
		msg = regexp.MustCompile("(?i)"+regexp.QuoteMeta(s.from)).ReplaceAllLiteralString(msg, s.to)
	}
	// The project's number last, once every name that may hold its digits
	// has been replaced whole (ADR 0024 M3b.7).
	if meta.Identity != nil && meta.Identity.ProjectNumber != "" {
		msg = replaceNumber(msg, meta.Identity.ProjectNumber, "<project number>")
	}
	return msg
}

func (b *worldBuilder) appsRead() bool { return b.in.Apps.Problem == nil }

func (b *worldBuilder) networkRead() bool { return b.in.Network.Problem == nil }

func (b *worldBuilder) policyRead() bool { return b.in.Policy.Problem == nil }

// workloadState is a workload's state from its counts.
func workloadState(ready, desired int) string {
	switch {
	case desired == 0:
		return stateStopped
	case ready < desired:
		return stateStarting
	default:
		return stateRunning
	}
}

// digestVersion is an image's digest, shortened: "sha256:" and its first 12
// hex characters. Empty when the reference is not digest-pinned.
func digestVersion(image string) string {
	_, digest, ok := strings.Cut(image, "@sha256:")
	if !ok || len(digest) < 12 {
		return ""
	}
	return "sha256:" + digest[:12]
}

// matchedGo is the Go release recorded for a component's image, when the
// record names exactly that image and says which Go compiled it.
func matchedGo(meta *config.InstanceMetadata, name, image string) *string {
	rec, ok := meta.SystemImages[name]
	if !ok || image == "" || rec.Image != image || rec.Go == "" {
		return nil
	}
	v := rec.Go
	return &v
}

// matchedVersion is the version of the image the record says was deployed,
// when the cluster runs exactly that image. A cluster running something else
// gets no version: it is reported, never guessed.
func matchedVersion(images []string, recorded string) *string {
	if recorded == "" || !slices.Contains(images, recorded) {
		return nil
	}
	if v := digestVersion(recorded); v != "" {
		return &v
	}
	return nil
}

func (b *worldBuilder) systemWorkload(name string) *cluster.Workload {
	for i := range b.in.Apps.System {
		if b.in.Apps.System[i].Name == name {
			return &b.in.Apps.System[i]
		}
	}
	return nil
}

// components are FarCast's own four, sorted by role.
func (b *worldBuilder) components() {
	meta := b.meta
	recorded := func(r *config.Registry) string {
		if r == nil {
			return ""
		}
		return r.FatLineDigest
	}
	kernelImage, keyholderImage := "", ""
	if meta.Kernel != nil {
		kernelImage = meta.Kernel.Image
	}
	if meta.Keyholder != nil {
		keyholderImage = meta.Keyholder.Image
	}
	component := func(role, name, image string) worldComponent {
		c := worldComponent{Role: role, Name: name, State: stateUnknown}
		if !b.appsRead() {
			return c
		}
		w := b.systemWorkload(name)
		if w == nil {
			c.State = stateNotDeployed
			return c
		}
		c.State = workloadState(w.Ready, w.Desired)
		c.Ready, c.Desired = ptr(w.Ready), ptr(w.Desired)
		c.Version = matchedVersion(w.Images, image)
		if c.Version != nil {
			c.Go = matchedGo(meta, name, image)
		}
		return c
	}
	boundary := component(roleBoundary, fldeploy.DefaultName, recorded(meta.Registry))
	if b.appsRead() {
		if w := b.systemWorkload(fldeploy.DefaultName); w != nil {
			b.fatlineDesired = ptr(w.Desired)
		}
	}

	// The monitor is a container in FatLine's Pod, not a workload of its
	// own: its counts are FatLine's, when the workloads were read. Whether it
	// is running is what the tunnel read says first: a monitor that answered
	// through the tunnel is running, whatever else failed to read. Only
	// when it did not answer does FatLine's workload say what it can — no
	// second container, or none desired — and anything else is unknown.
	monitor := worldComponent{Role: roleMonitor, Name: "shrike", State: stateUnknown}
	var fatline *cluster.Workload
	if b.appsRead() {
		fatline = b.systemWorkload(fldeploy.DefaultName)
	}
	deployed := fatline != nil && len(fatline.Images) >= 2
	if deployed {
		monitor.Ready, monitor.Desired = ptr(fatline.Ready), ptr(fatline.Desired)
		if v := digestVersion(fatline.Images[1]); v != "" {
			monitor.Version = &v
			monitor.Go = matchedGo(meta, components.Shrike.Name, fatline.Images[1])
		}
	}
	switch {
	case b.networkRead():
		monitor.State = stateRunning
	case !b.appsRead():
		monitor.State = stateUnknown
	case !deployed:
		monitor.State = stateNotDeployed
	case fatline.Desired == 0:
		monitor.State = stateStopped
	}
	kernelC := component(roleKernel, tcdeploy.DefaultName, kernelImage)
	storage := component(roleStorage, dsdeploy.DefaultName, keyholderImage)
	b.doc.Instance.Components = []worldComponent{boundary, kernelC, monitor, storage}
	sort.Slice(b.doc.Instance.Components, func(i, j int) bool {
		return b.doc.Instance.Components[i].Role < b.doc.Instance.Components[j].Role
	})
}

func (b *worldBuilder) component(role string) *worldComponent {
	for i := range b.doc.Instance.Components {
		if b.doc.Instance.Components[i].Role == role {
			return &b.doc.Instance.Components[i]
		}
	}
	return nil
}

// notMeteredFacts are the charges the kernel cannot see from inside the
// cluster: 'costs' prints them, 'world' carries them as data, and both read
// this one list. The first is the load balancer's, which 'costs' says in other
// words where something was published.
func notMeteredFacts() []string {
	return []string{
		"data through the carrier (egress and load-balancer processing)",
		"bucket storage and operations",
		"registry storage",
		fmt.Sprintf("the cluster's own managed workloads (modelled at about $%d/month in the floor, unverified)", emptyClusterMonthlyUSD),
		"the GKE cluster fee, if the free credit is spent on another cluster",
	}
}

// levelOf maps the kernel's own level onto the wire. The level comes from the
// checkpoint and only from there: it is never recomputed here, because the
// level an operator is shown must be the one enforcement acts on.
func levelOf(s string) string {
	switch s {
	case cost.LevelOK.String():
		return "ok"
	case cost.LevelWarn50.String():
		return "warn50"
	case cost.LevelWarn75.String():
		return "warn75"
	case cost.LevelWarn90.String():
		return "warn90"
	case cost.LevelReached.String():
		return "reached"
	default:
		return stateUnknown
	}
}

// spendProblem is the spend section's own failure, from what was gathered.
func (b *worldBuilder) spendProblem() (*sectionProblem, kernel.Checkpoint, *cost.Ledger) {
	in := b.in.Spend
	if in.Problem != nil {
		return in.Problem, kernel.Checkpoint{}, nil
	}
	if !in.Found || strings.TrimSpace(in.Raw) == "" {
		return &sectionProblem{Kind: kindNotCheckpointed, Message: fmt.Sprintf(
			"the kernel in %q has not checkpointed yet; it writes one within a few minutes of starting", b.in.Name)}, kernel.Checkpoint{}, nil
	}
	cp, ledger, err := decodeCheckpoint(in.Raw)
	if err != nil {
		return &sectionProblem{Kind: kindOf(err), Message: err.Error()}, cp, nil
	}
	return nil, cp, ledger
}

func (b *worldBuilder) spend() {
	p, cp, ledger := b.spendProblem()
	if p != nil {
		b.doc.Sections.Spend = sectionStatus{Error: b.problem(p)}
		return
	}
	b.doc.Sections.Spend = sectionStatus{Read: true}
	b.spendRead = true
	b.byApp = ledger.ByApp()
	b.costStops = costGuardStops(cp)

	accrual := ledger.Accrued()
	start, end := ledger.Period()
	obs := cp.Observed
	s := worldSpend{
		Read:            true,
		Currency:        currencyOf(b.meta),
		Period:          b.meta.CostLimit.Period,
		PeriodStart:     optTime(start),
		PeriodEnd:       optTime(end),
		TotalCents:      cents(accrual.Total),
		ExpectedCents:   cents(accrual.Expected),
		HasConfirmation: accrual.HasConfirmation,
		Level:           levelOf(obs.Level),
		NotMetered:      notMeteredFacts(),
	}
	if accrual.HasConfirmation {
		s.ConfirmedCents = ptr(cents(accrual.Confirmed))
		s.ConfirmedThrough = optTime(accrual.ConfirmedThrough)
	}
	var caveats []string
	if obs.Limit > 0 {
		s.LimitCents = ptr(cents(obs.Limit))
	} else {
		caveats = append(caveats, "the kernel published no limit")
	}
	if b.meta.CostLimit.Amount > 0 {
		s.RecordedLimitCents = ptr(cents(b.meta.CostLimit.Amount))
	}
	if s.LimitCents != nil && s.RecordedLimitCents != nil && *s.LimitCents != *s.RecordedLimitCents {
		caveats = append(caveats, fmt.Sprintf(
			"the kernel is enforcing %s %.2f and this machine has %s %.2f recorded; the cluster acts on its own until 'farcast kernel deploy %s' redeploys it",
			s.Currency, obs.Limit, s.Currency, b.meta.CostLimit.Amount, b.in.Name))
	}
	observed, stale := checkpointFreshness(cp, b.now)
	s.ObservedAt = optTime(observed)
	s.CheckpointStale = stale
	for _, d := range accrual.Discrepancies {
		caveats = append(caveats, "billing disagrees with the model beyond the clamp, so the kernel uses the higher figure and does not correct the model: "+d.String())
	}
	if obs.Incomplete {
		for _, u := range obs.Unreachable {
			caveats = append(caveats, "the kernel could not read a namespace it meters, so these figures are a floor: "+u)
		}
		if len(obs.Unreachable) == 0 {
			caveats = append(caveats, "the kernel could not read every namespace it meters, so these figures are a floor")
		}
	}
	if obs.Unclassified > 0 {
		caveats = append(caveats, fmt.Sprintf("%s carry no tier label and are protected from a cost shutdown as a result",
			plural(obs.Unclassified, "pod", "pods")))
	}
	if obs.Carrier == string(kernel.CarrierUnobserved) {
		caveats = append(caveats, "the kernel could not read the carrier's Service, so it is billing it as present")
	}
	if cp.RecordsStops() {
		s.AtFloor = ptr(cp.Floor != nil)
		if f := cp.Floor; f != nil {
			s.Floor = &worldFloor{
				Since:                  optTime(f.Since),
				StillBurningMonthCents: cents(f.HourlyUSD * pricing.HoursPerMonth),
				Levers:                 append([]string{}, f.Levers...),
			}
		}
	} else {
		caveats = append(caveats, "the kernel keeps no record of what it stops, so why an application is stopped, and whether the instance is at its floor, are not known")
	}
	b.spendCaveats = caveats
	b.spendBody = &s
}

// tenantOf is an application's id on the wire: namespace/app.
func tenantOf(ns, app string) string { return ns + "/" + app }

// group is the group for a namespace, created when it is first named —
// whoever names it, the cluster or the policy or the monitor — with its
// provenance and whether it is metered. The system namespace is never a
// group: its workloads are the components.
func (b *worldBuilder) group(ns string) *worldGroup {
	if ns == "" || ns == tcdeploy.DefaultNamespace {
		return nil
	}
	g := b.groups[ns]
	if g == nil {
		g = &worldGroup{Namespace: ns, Apps: []worldApp{}, Metered: b.meteredOf(ns)}
		if dep, ok := b.meta.Deployments[ns]; ok {
			g.Provenance = &worldProvenance{
				Repository: withoutUserinfo(dep.Repository), Ref: dep.Ref, Commit: dep.Commit,
				ManifestDigest: dep.ManifestDigest, DeployedAt: optTime(dep.DeployedAt),
				StorageWired: dep.StorageWired,
			}
		}
		b.groups[ns] = g
	}
	return g
}

// meteredOf is whether the kernel meters a namespace: true when its list or
// this machine's record names it, false when the list was read and neither
// does, and unknown when the list could not be read.
func (b *worldBuilder) meteredOf(ns string) *bool {
	switch {
	case b.metered[ns] || b.recordMetered[ns]:
		return ptr(true)
	case b.meterRead:
		return ptr(false)
	}
	return nil
}

func (b *worldBuilder) app(ns, name string) *worldApp {
	g := b.groups[ns]
	if g == nil {
		return nil
	}
	for i := range g.Apps {
		if g.Apps[i].Name == name {
			return &g.Apps[i]
		}
	}
	return nil
}

// ensureApp makes sure an application a line or an alert names is in its
// group. An application the policy or the monitor names that the cluster does
// not run is added as not deployed — or unknown, when the workloads could not
// be read — so nothing on the map points at nothing.
func (b *worldBuilder) ensureApp(ns, name, namedBy string) bool {
	g := b.group(ns)
	if g == nil || name == "" {
		b.undrawn[ns]++
		return false
	}
	if b.app(ns, name) != nil {
		return true
	}
	state := stateUnknown
	if b.appsRead() && g.AppsError == nil {
		state = stateNotDeployed
		b.caveats = append(b.caveats, fmt.Sprintf("%s is named by %s but not running in the cluster", tenantOf(ns, name), namedBy))
	}
	g.Apps = append(g.Apps, worldApp{Name: name, State: state})
	return true
}

func (b *worldBuilder) groupsAndApps() {
	meta := b.meta
	apps := b.in.Apps
	b.meterRead = apps.Meter.Problem == nil
	b.metered = map[string]bool{}
	if b.meterRead {
		for _, ns := range apps.Meter.Namespaces {
			b.metered[strings.TrimSpace(ns)] = true
		}
	}
	b.recordMetered = map[string]bool{}
	if meta.Kernel != nil {
		for _, ns := range meta.Kernel.Namespaces {
			b.recordMetered[ns] = true
		}
	}

	// Discovery: the cluster's own list, the kernel's metered list and this
	// machine's record. The policy and the monitor may name more, later.
	if b.appsRead() {
		for _, ns := range apps.Namespaces {
			b.group(ns)
		}
	}
	for ns := range b.metered {
		b.group(ns)
	}
	for ns := range b.recordMetered {
		b.group(ns)
	}
	for ns := range meta.Deployments {
		b.group(ns)
	}
	if b.appsRead() {
		// A namespace the reader may not read is a group still, marked, so
		// whatever is said of it (that it is not metered among them) is said.
		for ns, p := range apps.Unread {
			if g := b.group(ns); g != nil {
				g.AppsError = b.problem(p)
			}
		}
		for ns, ws := range apps.Workloads {
			g := b.group(ns)
			if g == nil {
				continue
			}
			for _, w := range ws {
				a := worldApp{
					Name: w.Name, State: workloadState(w.Ready, w.Desired),
					Ready: ptr(w.Ready), Desired: ptr(w.Desired),
				}
				// The record says what the kernel did; the cluster says it
				// still holds. A record for an application running again is
				// stale, and never labels it.
				if w.Kind == "Deployment" && w.Desired == 0 && b.costStops[tenantOf(ns, w.Name)] {
					a.StoppedBy = ptr(kernel.StopReasonCostGuard)
				}
				g.Apps = append(g.Apps, a)
			}
		}
	}
}

// monthCents gives each application its accrual this period, where the
// kernel's ledger can tell it apart.
//
// The ledger keys spending by namespace and name (kernel.AppKey), so each
// application has its own figure. A key with no namespace was accrued before
// the kernel recorded namespaces, and is carried until the period ends; it
// is added to an application's figure only where one namespace — the system
// one included — runs that name. Where two do, it belongs to one or the other
// or both, so neither has a figure, and a caveat says why.
func (b *worldBuilder) monthCents() {
	if !b.spendRead {
		return
	}
	qualified, legacy := map[string]float64{}, map[string]float64{}
	for key, usd := range b.byApp {
		if ns, name, ok := kernel.SplitAppKey(key); ok {
			qualified[tenantOf(ns, name)] += usd
		} else {
			legacy[name] += usd
		}
	}
	where := map[string][]string{}
	if b.appsRead() {
		for _, w := range b.in.Apps.System {
			where[w.Name] = append(where[w.Name], tcdeploy.DefaultNamespace)
		}
	}
	for ns, g := range b.groups {
		for _, a := range g.Apps {
			where[a.Name] = append(where[a.Name], ns)
		}
	}
	if len(legacy) > 0 {
		b.spendCaveats = append(b.spendCaveats,
			"part of this period's spending was accrued before the kernel recorded namespaces; an application's figure includes it only where one namespace runs that name")
	}
	for name, nss := range where {
		if _, old := legacy[name]; !old || len(nss) < 2 {
			continue
		}
		sort.Strings(nss)
		b.spendCaveats = append(b.spendCaveats, fmt.Sprintf(
			"%s runs in more than one namespace (%s); what the kernel accrued for it before it recorded namespaces cannot be told apart, so neither has a figure",
			name, strings.Join(nss, ", ")))
	}
	for ns, g := range b.groups {
		if g.Metered == nil || !*g.Metered {
			// Not metered, or not known to be: the ledger holds nothing
			// for it, and nothing is not a zero.
			continue
		}
		for i := range g.Apps {
			a := &g.Apps[i]
			usd := qualified[tenantOf(ns, a.Name)]
			if old, ok := legacy[a.Name]; ok {
				if len(where[a.Name]) > 1 {
					continue
				}
				usd += old
			}
			a.MonthCents = ptr(cents(usd))
		}
	}
}

// hostKey is how two spellings of a host are found to be one: lower case, no
// surrounding space, no trailing dot — the rule Shrike and FatLine compare by.
func hostKey(h string) string {
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(h), "."))
}

func (b *worldBuilder) seeHost(raw string) string {
	k := hostKey(raw)
	if k == "" {
		return ""
	}
	if b.hostSeen[k] == nil {
		b.hostSeen[k] = map[string]bool{}
	}
	b.hostSeen[k][raw] = true
	return k
}

func (b *worldBuilder) egressFor(tenant, host string) *egressAcc {
	key := tenant + "\x00" + host
	e := b.egress[key]
	if e == nil {
		e = &egressAcc{tenant: tenant, host: host}
		b.egress[key] = e
	}
	return e
}

// portOf reads a port as a number, or nothing.
func portOf(s string) *int {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n <= 0 || n > 65535 {
		return nil
	}
	return &n
}

// policyLines is the declared half: every host each application's policy
// entry names.
func (b *worldBuilder) policyLines() {
	if !b.policyRead() || b.in.Policy.Doc == nil {
		return
	}
	for _, app := range b.in.Policy.Doc.Apps {
		if !b.ensureApp(app.Namespace, app.Name, "the egress policy") {
			continue
		}
		tenant := tenantOf(app.Namespace, app.Name)
		for _, ext := range app.External {
			k := b.seeHost(ext.Host)
			if k == "" {
				continue
			}
			b.declared[tenant+"\x00"+k] = true
			e := b.egressFor(tenant, k)
			e.ports = append(e.ports, linePort{Evidence: evidenceDeclared, Reason: ptr(ext.Reason)})
		}
	}
}

// recent reports whether t falls within the stale window of now.
func (b *worldBuilder) recent(t time.Time) bool { return b.within(t, lineStaleAfter) }

// within reports whether t falls within d of now, to the second.
func (b *worldBuilder) within(t time.Time, d time.Duration) bool {
	return !t.IsZero() && !t.UTC().Truncate(time.Second).Before(b.now.Add(-d))
}

// networkLines is the counted half: what FatLine allowed and refused, as the
// monitor's picture holds it.
func (b *worldBuilder) networkLines() {
	if !b.networkRead() {
		return
	}
	snap := b.in.Network.Snapshot
	unattributed := 0
	for _, row := range snap.Allowed {
		if row.App == "" || row.Namespace == "" {
			unattributed++
			continue
		}
		if !b.ensureApp(row.Namespace, row.App, "the monitor") {
			continue
		}
		k := b.seeHost(row.Host)
		if k == "" {
			continue
		}
		tenant := tenantOf(row.Namespace, row.App)
		e := b.egressFor(tenant, k)
		port := linePort{
			Port: portOf(row.Port), Evidence: evidenceObserved,
			Count: ptr(row.Allows), Fails: ptr(row.Fails), LastSeen: optTime(row.LastSeen),
		}
		if b.policyRead() && !b.declared[tenant+"\x00"+k] {
			if b.isDrift(row.Namespace, row.LastSeen) {
				e.drift = true
			} else {
				port.NoLongerDeclared = true
			}
		}
		e.ports = append(e.ports, port)
	}
	if unattributed > 0 {
		b.caveats = append(b.caveats, fmt.Sprintf("%s allowed by FatLine name no application and are not drawn",
			plural(unattributed, "monitor row", "monitor rows")))
	}
	for _, v := range snap.Violations {
		if v.App == "" || v.Namespace == "" {
			continue // unattributed: an alert on the boundary, not a line
		}
		if !b.ensureApp(v.Namespace, v.App, "the monitor") {
			continue
		}
		k := b.seeHost(v.Host)
		if k == "" {
			continue
		}
		e := b.egressFor(tenantOf(v.Namespace, v.App), k)
		e.ports = append(e.ports, linePort{
			Port: portOf(v.Port), Evidence: evidenceDenied,
			Count: ptr(v.Count), Reason: ptr(v.Reason), LastSeen: optTime(v.LastSeen),
		})
	}
}

// isDrift is an allowed host the application's current policy does not
// declare, seen recently, and after this namespace was last deployed from
// here. Anything older is a host a redeploy removed: the monitor's tables
// live as long as its Pod, and a removed host is not drift.
func (b *worldBuilder) isDrift(ns string, lastSeen time.Time) bool {
	if !b.recent(lastSeen) {
		return false
	}
	if dep, ok := b.meta.Deployments[ns]; ok && !dep.DeployedAt.IsZero() {
		return lastSeen.After(dep.DeployedAt)
	}
	return true
}

// storageLines are declared lines from each application to storage, where
// this machine's record says its run wired storage and the keyholder is
// there. The keyholder keeps no per-application counters, so these are never
// observed.
func (b *worldBuilder) storageLines() {
	st := b.component(roleStorage)
	if st == nil || st.State == stateNotDeployed {
		return
	}
	for _, ns := range keysSorted(b.groups) {
		g := b.groups[ns]
		if g.Provenance == nil {
			b.caveats = append(b.caveats, "storage wiring unknown for "+ns)
			continue
		}
		if !g.Provenance.StorageWired {
			continue
		}
		for _, a := range g.Apps {
			if a.State == stateNotDeployed {
				continue
			}
			b.lines = append(b.lines, lineEntry{
				key: lineKey("storage", tenantOf(ns, a.Name), roleStorage),
				body: storageLine{Kind: "storage", From: lineEnd{App: tenantOf(ns, a.Name)},
					To: lineEnd{Component: roleStorage}, Evidence: evidenceDeclared, LabelHint: "wired_not_counted"},
			})
		}
	}
}

type lineEntry struct {
	key  string
	body any
}

func lineKey(kind, from, to string) string { return kind + "\x00" + from + "\x00" + to }

func keysSorted[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
