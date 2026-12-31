package plan

// The fact types of ADR 0023 M2.6 (§9.4, as A23-33 amends it). Every one is a
// struct whose first field is Type, holding its FactType word; none has a map,
// a float or an omitempty field, so every field is always printed and always
// covered by the digest. An optional object is a pointer, printed as null.
// Money is integer cents, but in CostLimitFact, whose amounts are exact, CPU
// integer millicores, memory integer MiB, and a time a string written by Time.
//
// M2.7 added MigrateFact (A30-12), which M2.9a removed; M2.8 added GrantFact
// (design §33, A33-11) and GitCredentialFact (A33-29); ADR 0024 M3b.8 added
// IdentityRouteFact, and M3b.11 ReaderGrantFact; the install wizard's step W4
// (its design, §5.6 and §5.7) added SetupFact and RegionFact, for install's
// plan, and TeardownFact and EraseFact, for install --abandon's. UnsealFact is
// the plan of a whole FarCast's, whose one yes opens the storage too.
// ADR 0026 P2 added PublicCostFact, CorrectionFact and CostLimitFact. Each is
// bound only where it says something, so the plan of an instance that never
// published, never corrects a figure and never changes its limit holds none of
// them.

// The type words, one per fact type.
const (
	TypeCost             = "cost"
	TypeImage            = "image"
	TypeWrite            = "write"
	TypeMint             = "mint"
	TypeRestart          = "restart"
	TypeCloud            = "cloud"
	TypeKernelSettings   = "kernel_settings"
	TypeMeter            = "meter"
	TypeConfirmation     = "confirmation"
	TypePin              = "pin"
	TypeRotation         = "rotation"
	TypeFetch            = "fetch"
	TypeRun              = "run"
	TypeBuild            = "build"
	TypeApplicationReset = "application_reset"
	TypeReader           = "reader"
	TypeNotice           = "notice"
	TypeGrant            = "grant"
	TypeGitCredential    = "git_credential"
	TypeIdentityRoute    = "identity_route"
	TypeReaderGrant      = "reader_grant"
	TypeSetup            = "setup"
	TypeRegion           = "region"
	TypeTeardown         = "teardown"
	TypeErase            = "erase"
	TypePublicCost       = "public_cost"
	TypeCorrection       = "correction"
	TypeCostLimit        = "cost_limit"
	TypeUnseal           = "unseal"

	TypePublicRoute          = "public_route"
	TypePublicBudget         = "public_budget"
	TypeCertificateAuthority = "certificate_authority"
	TypeDNSRecord            = "dns_record"
)

// ------------------------------------------------------------------ cost

// CostFact is what the command would cost against the instance's limit: the
// standing workloads it leaves running, its one-off Jobs, and the instance's
// floor.
type CostFact struct {
	Type       string `json:"type"`
	Currency   string `json:"currency"`
	Period     string `json:"period"`
	LimitCents int64  `json:"limit_cents"`
	// Standing and OneOff come in the order the command presents them.
	Standing []StandingCost `json:"standing"`
	OneOff   []OneOffCost   `json:"one_off"`
	// StandingMonthCents is what Standing comes to a month together: what
	// this plan's own workloads cost, where FloorMonthCents is the
	// instance's. It is rounded once, from the amounts before rounding, and
	// the lines add up to it, so a line can be a cent beside what the same
	// workload costs in another plan.
	StandingMonthCents int64 `json:"standing_month_cents"`
	// StandingMaxMonthCents is the most that Standing comes to a month
	// together: each line's MaxMonthCents, or its MonthCents where it has
	// none, and these add up to it too. It is null where no line has a
	// maximum. An app that shows it need not add money up itself.
	StandingMaxMonthCents *int64 `json:"standing_max_month_cents"`
	// FloorMonthCents and BelowFloor come from the command's own floor.
	// BelowFloor is consented to by confirming the plan; it is never a block.
	FloorMonthCents int64   `json:"floor_month_cents"`
	BelowFloor      bool    `json:"below_floor"`
	Pricing         Pricing `json:"pricing"`
}

// StandingCost is one workload that keeps running, and bills, after the
// command.
type StandingCost struct {
	// Name is the floor's word for the workload ("cluster", "carrier",
	// "fatline", "keyholder", "technocore"), so a reader can match a line
	// without reading What; "" for an application, which is no part of the
	// floor.
	Name       string `json:"name"`
	What       string `json:"what"`
	Replicas   int    `json:"replicas"`
	CPUMilli   int64  `json:"cpu_milli"`
	MemMiB     int64  `json:"mem_mib"`
	MonthCents int64  `json:"month_cents"`
	// MaxMonthCents is what the workload costs on a cluster where Autopilot
	// raises small Pods to a higher floor. install's plan has it for each part
	// that runs Pods, storage deploy's for the keyholder; it is null elsewhere.
	MaxMonthCents *int64 `json:"max_month_cents"`
}

// OneOffCost is a Job the command runs once.
type OneOffCost struct {
	What      string `json:"what"`
	Jobs      int    `json:"jobs"`
	CPUMilli  int64  `json:"cpu_milli"`
	MemMiB    int64  `json:"mem_mib"`
	DeadlineS int64  `json:"deadline_s"`
}

// Pricing dates the rate card a cost was computed from: the rate card's own
// region and date, not the instance's region.
type Pricing struct {
	Region string `json:"region"`
	AsOf   string `json:"as_of"`
}

func (CostFact) FactType() string { return TypeCost }

// ------------------------------------------------------------------ image

// ImageFact is how the command gets one component's image, by rules 1–6 of
// the image decision.
type ImageFact struct {
	Type      string `json:"type"`
	Component string `json:"component"`
	// Action is one of the Image* constants.
	Action string `json:"action"`
	// Target is the image the command deploys: the flag's or the recorded
	// reference (named, recorded, keep_*), <repo>@<compiled manifest digest>
	// (reuse, push, push_over_foreign), or a build placeholder (build_*).
	Target string `json:"target"`
	Go     string `json:"go"`
	// Current is the image deployed today, or null when none is recorded.
	Current *ImageCurrent `json:"current"`
	// ReplacesOtherVersion is true when the image replaces a component another
	// farcast version deployed. Under --confirm it is the consent to that.
	ReplacesOtherVersion bool `json:"replaces_other_version"`
	// Source is the checkout and Go a source build uses, or null. It binds
	// the directory, not its content.
	Source *ImageSource `json:"source"`
}

// ImageCurrent is the image a component runs today, as the record has it.
type ImageCurrent struct {
	Image   string `json:"image"`
	Origin  string `json:"origin"`
	FarCast string `json:"farcast"`
	Go      string `json:"go"`
}

// ImageSource is a source build's checkout directory and Go toolchain.
type ImageSource struct {
	Dir       string `json:"dir"`
	GoPath    string `json:"go_path"`
	GoVersion string `json:"go_version"`
}

// The image actions. There is no "omitted": no plan deploys FatLine without
// Shrike (A23-5).
const (
	ImageNamed            = "named"             // rule 1: the flag's image, or a toolchain image's flag
	ImageRecorded         = "recorded"          // a toolchain image from the record
	ImageBuildSource      = "build_source"      // rule 3: --source
	ImageKeepOperator     = "keep_operator"     // rule 4: an operator-built image, kept
	ImageKeepDevelopment  = "keep_development"  // rule 4: a development build, kept
	ImageReuse            = "reuse"             // rule 5c: the carried image's tag is already there
	ImagePush             = "push"              // rule 5c: the tag is absent
	ImagePushOverForeign  = "push_over_foreign" // rule 5c: the tag holds another image
	ImageBuildDevelopment = "build_development" // rule 6
)

func (ImageFact) FactType() string { return TypeImage }

// ------------------------------------------------------------------ write

// WriteFact is one document the command writes to the cluster.
type WriteFact struct {
	Type      string `json:"type"`
	API       string `json:"api"`
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	// Method is one of the Write* constants. WriteDelete is the delete of a
	// Secret, git-credential rm's (ADR 0023 M2.8, design §33, A33-31) and
	// publish's: it writes no document, so its SHA256 and its ResourceVersion
	// are "", and it is preconditioned on the uid its read finds after consent,
	// which no plan binds. WriteCreateMissing is the create of something that
	// the instance may have already, kernel deploy's two records and publish's
	// keys (ADR 0026): one that is there stays as it is, and the command goes on.
	Method string `json:"method"`
	// Force is true for every apply since ADR 0023 M2.7; false for the pin's
	// create and replace, the creates of what is missing and the deletes, which
	// are not applies.
	Force bool `json:"force"`
	// ResourceVersion is "" except for a replace, and for the documents whose
	// content depends on what the cluster holds.
	ResourceVersion string `json:"resource_version"`
	// SHA256 is the lowercase hex SHA-256 of the document as the plan renders
	// it, placeholders included; "" for a delete.
	SHA256 string `json:"sha256"`
}

// The write methods.
const (
	WriteApply   = "apply"
	WriteCreate  = "create"
	WriteReplace = "replace"
	WriteDelete  = "delete"

	WriteCreateMissing = "create_if_missing"
)

func (WriteFact) FactType() string { return TypeWrite }

// ------------------------------------------------------------------ mint

// MintFact is secret material, a key or a keyring the command would make.
// The plan names it; its bytes are never in a plan.
type MintFact struct {
	Type string `json:"type"`
	// What is one of the Mint* constants.
	What    string `json:"what"`
	Subject string `json:"subject"`
}

// What a command mints.
const (
	MintInstanceCA       = "instance_ca"
	MintFatLineLeaf      = "fatline_leaf"
	MintOperatorLeaf     = "operator_leaf" // the operator's client leaf, client.crt
	MintKeyholderLeaf    = "keyholder_leaf"
	MintKeyring          = "keyring"
	MintKey              = "key"
	MintAppLeaf          = "app_leaf"
	MintEgressCredential = "egress_credential"
	MintAppScope         = "app_scope"
	MintDoorKey          = "door_key"
	MintLineKey          = "line_key" // the entrance's, for what it says about a visitor's connection
	MintLeaseKeys        = "lease_keys"
	MintAccountKey       = "certificate_account_key"
)

func (MintFact) FactType() string { return TypeMint }

// ------------------------------------------------------------------ restart

// RestartFact is a component whose pods roll because the command re-mints
// their mTLS material, or because it replaces everything public.
type RestartFact struct {
	Type      string `json:"type"`
	Component string `json:"component"`
	// Because is RestartBecause or RestartReplaced.
	Because string `json:"because"`
}

const (
	// RestartBecause is why a re-mint restarts a component.
	RestartBecause = "new mTLS material: the pod template's farcast.sofmon.com/mtls-hash changes"
	// RestartReplaced is why everything public restarts, also with the same image.
	RestartReplaced = "redeployed: the pod template's farcast.sofmon.com/replaced changes"
)

func (RestartFact) FactType() string { return TypeRestart }

// ------------------------------------------------------------------ cloud

// CloudFact is one thing the command does in the cloud provider, outside the
// cluster.
type CloudFact struct {
	Type string `json:"type"`
	// Service is one of the Cloud* service constants.
	Service string `json:"service"`
	// Action is one of the Cloud* action constants.
	Action string `json:"action"`
	// Target is what the action is on; CloudContainer's is the cluster's
	// name.
	Target string `json:"target"`
}

// The cloud services.
const (
	CloudArtifactRegistry = "artifactregistry"
	CloudStorage          = "storage"
	CloudContainer        = "container"
	// CloudPublicCA is the provider's own public certificate authority.
	CloudPublicCA = "publicca"
)

// The cloud actions.
const (
	CloudCreateRepository = "create_repository"
	CloudSetPullGrant     = "set_pull_grant"
	CloudPushImage        = "push_image"
	CloudCreateBucket     = "create_bucket"
	CloudSetBucketGrant   = "set_bucket_grant"
	// The reader's read of the registry and of the bucket (ADR 0024
	// M3b.11), which only 'farcast reader grant' sets.
	CloudSetReaderRepositoryGrant = "set_reader_repository_grant"
	CloudSetReaderBucketGrant     = "set_reader_bucket_grant"
	// The instance's cluster, which only 'farcast install' makes: created,
	// or, where one of its name that install can take is already there or
	// still being created, adopted. The fact does not say how the cluster
	// was found: a notice does.
	CloudCreateCluster = "create_cluster"
	CloudAdoptCluster  = "adopt_cluster"
	// The one-time secret that opens an account at the certificate authority,
	// which only 'farcast publish' asks for (ADR 0026 decision 8).
	CloudCreateAccountSecret = "create_account_secret"
)

func (CloudFact) FactType() string { return TypeCloud }

// ------------------------------------------------------------------ kernel_settings

// KernelSettingsFact is how kernel deploy configures the kernel.
type KernelSettingsFact struct {
	Type  string `json:"type"`
	Adapt bool   `json:"adapt"`
	// AdaptCooldownS and IntervalS are the knobs as the record stores them,
	// in seconds; 0 means the kernel's default. kernel deploy refuses a
	// flag that is not a whole number of seconds, and its plan a recorded
	// knob that is not, so the seconds are exact.
	AdaptCooldownS int64 `json:"adapt_cooldown_s"`
	IntervalS      int64 `json:"interval_s"`
	// Namespaces come in the command's order.
	Namespaces []string `json:"namespaces"`
	// Reader is the reader whose bindings follow the metered namespaces, or "".
	Reader                string   `json:"reader"`
	ReaderBindingsCreated []string `json:"reader_bindings_created"`
}

func (KernelSettingsFact) FactType() string { return TypeKernelSettings }

// ------------------------------------------------------------------ meter

// MeterFact is the change kernel meter makes to what the kernel counts.
type MeterFact struct {
	Type string `json:"type"`
	// Add or Remove holds the arguments in argument order; the other is [].
	Add             []string `json:"add"`
	Remove          []string `json:"remove"`
	BindingsCreated []string `json:"bindings_created"`
	BindingsLeft    []string `json:"bindings_left"`
	// Reader is the reader whose bindings follow the metered namespaces, or "".
	Reader                string   `json:"reader"`
	ReaderBindingsCreated []string `json:"reader_bindings_created"`
	MeteredAfter          []string `json:"metered_after"`
}

func (MeterFact) FactType() string { return TypeMeter }

// ------------------------------------------------------------------ confirmation

// ConfirmationFact is the billed window kernel confirm records, and the
// windows the record holds after it.
type ConfirmationFact struct {
	Type        string `json:"type"`
	From        string `json:"from"`
	To          string `json:"to"`
	AmountCents int64  `json:"amount_cents"`
	// AsOfDay is the UTC day the confirmation is made.
	AsOfDay      string               `json:"as_of_day"`
	WindowsAfter []ConfirmationWindow `json:"windows_after"`
}

// ConfirmationWindow is one confirmed window.
type ConfirmationWindow struct {
	From        string `json:"from"`
	To          string `json:"to"`
	AmountCents int64  `json:"amount_cents"`
}

func (ConfirmationFact) FactType() string { return TypeConfirmation }

// PublicCostFact divides the confirmation's bill in two (ADR 0026 decision 10):
// the part for data strangers sent to the public address, which counts in the
// total and never toward stopping an application, and the rest, which counts
// for both. The two are the confirmation's amount_cents together.
type PublicCostFact struct {
	Type        string `json:"type"`
	PublicCents int64  `json:"public_cents"`
	RestCents   int64  `json:"rest_cents"`
}

func (PublicCostFact) FactType() string { return TypePublicCost }

// CorrectionFact is the entry that the confirmation replaces, for the same days
// (ADR 0026 decision 10): what it said, and when it was entered. It is this
// machine's own. The plan reads no cluster, so an entry of another machine is
// in no plan.
type CorrectionFact struct {
	Type           string `json:"type"`
	From           string `json:"from"`
	To             string `json:"to"`
	OldAmountCents int64  `json:"old_amount_cents"`
	OldPublicCents int64  `json:"old_public_cents"`
	// OldEnteredAt is "" for an entry from before ADR 0026, which recorded no
	// time.
	OldEnteredAt string `json:"old_entered_at"`
}

func (CorrectionFact) FactType() string { return TypeCorrection }

// ------------------------------------------------------------------ cost limit

// The words of CostLimitFact.Kernel: what is known of the limit that the kernel
// in the cluster has, read from the arguments of its Deployment.
const (
	KernelLimitRead    = "read"
	KernelLimitNone    = "none"    // the instance has no kernel
	KernelLimitUnknown = "unknown" // the arguments state no limit that farcast can read
)

// The words of CostLimitFact.Counted: whether the plan knows what TechnoCore
// has counted against the limit.
const (
	CountedRead    = "read"    // from TechnoCore's checkpoint, for the period it is in, and the newest bills in this machine's record
	CountedNothing = "nothing" // there is no kernel and no checkpoint, or a fresh one is of an earlier period
	CountedStale   = "stale"   // TechnoCore last looked too long ago, at LookedAt
	CountedUnread  = "unread"  // the checkpoint is missing, could not be read, or was not
)

// CostLimitFact is a change of the instance's cost limit, and what the new one
// does to what runs now (ADR 0026 decision 10): of the limit the kernel in the
// cluster has, of the one this machine records, or of both. It holds the levels
// and never the figure they come from: that one moves at every checkpoint, and
// no plan that bound it could be confirmed.
//
// Its amounts are decimal text with every digit they have, "50.00" and
// "50.004": install accepts a limit with a part of a cent, and a rounded one
// would name a limit that nobody set.
type CostLimitFact struct {
	Type     string `json:"type"`
	Currency string `json:"currency"`
	Period   string `json:"period"`
	// Kernel says what is known of the kernel's own limit, and OldAmount is
	// that limit, "" unless Kernel is "read".
	Kernel    string `json:"kernel"`
	OldAmount string `json:"old_amount"`
	// NewAmount is the limit the deploy sets, and RecordedAmount the one this
	// machine's record says until then.
	NewAmount      string `json:"new_amount"`
	RecordedAmount string `json:"recorded_amount"`
	// Counted is "unread" when the kernel has the new limit already: nothing
	// about what it stops changes then. LookedAt is when TechnoCore last
	// looked, "" unless Counted is "stale", and then too when its checkpoint
	// does not say it.
	Counted  string `json:"counted"`
	LookedAt string `json:"looked_at"`
	// Level is everything counted against the new limit, and AppsLevel what
	// counts for the applications: "ok", "50%", "75%", "90%" or "limit
	// reached", and "" unless Counted is "read".
	Level     string `json:"level"`
	AppsLevel string `json:"apps_level"`
	// ClosesPublic is a public side that is open now and that the new limit
	// closes, and StopsApplications applications that it stops: neither says
	// anything unless Counted is "read". PublicStaysClosed is a public side that
	// is closed by the kernel's checkpoint, however old that is: no limit opens
	// it again.
	ClosesPublic      bool `json:"closes_public"`
	PublicStaysClosed bool `json:"public_stays_closed"`
	StopsApplications bool `json:"stops_applications"`
}

func (CostLimitFact) FactType() string { return TypeCostLimit }

// ------------------------------------------------------------------ pin

// PinFact is the key pin the command would write. Key ids are 16 hex
// characters each.
type PinFact struct {
	Type    string   `json:"type"`
	Require []string `json:"require"`
	Retired []string `json:"retired"`
	// Lowering holds the ids the current pin requires or retires that this
	// one does not; [] when the pin only rises.
	Lowering []string `json:"lowering"`
	// Repairing is true when the pin replaces one that could not be read.
	Repairing bool `json:"repairing"`
}

func (PinFact) FactType() string { return TypePin }

// ------------------------------------------------------------------ rotation

// RotationFact is the size of storage key rotate: how many keys it mints, and
// how many keyholder replicas it hands them to.
type RotationFact struct {
	Type             string `json:"type"`
	NewKeys          int    `json:"new_keys"`
	HandoverReplicas int    `json:"handover_replicas"`
}

func (RotationFact) FactType() string { return TypeRotation }

// ------------------------------------------------------------------ unseal

// UnsealFact is the opening of the instance's storage: the applications'
// working keys go from this machine into the memory of the keyholder's
// replicas. It names no key and no key's ID.
type UnsealFact struct {
	Type      string `json:"type"`
	Component string `json:"component"`
	Replicas  int    `json:"replicas"`
	// Applications are those whose keys go, as <namespace>/<application>,
	// sorted; [] where the instance has none, whose keyholder is opened empty.
	Applications []string `json:"applications"`
}

func (UnsealFact) FactType() string { return TypeUnseal }

// ------------------------------------------------------------------ fetch

// FetchFact is the in-instance read of a repository's manifest, run's fetch
// stage.
type FetchFact struct {
	Type       string `json:"type"`
	Repository string `json:"repository"`
	Ref        string `json:"ref"`
	Manifest   string `json:"manifest"`
	Job        string `json:"job"`
	Fetcher    string `json:"fetcher"`
}

func (FetchFact) FactType() string { return TypeFetch }

// ------------------------------------------------------------------ run

// RunFact is what run's deploy stage deploys, from the manifest its fetch
// stage read.
type RunFact struct {
	Type string `json:"type"`
	// JobUID is the fetch Job's uid, and FetchPlanDigest the fetch stage's
	// digest: a Job made by another run changes the deploy plan.
	JobUID          string `json:"job_uid"`
	FetchPlanDigest string `json:"fetch_plan_digest"`
	Commit          string `json:"commit"`
	ManifestDigest  string `json:"manifest_digest"`
	Namespace       string `json:"namespace"`
	// ReplacesRepository is the repository the namespace was recorded under
	// that this run replaces, or "" when it replaces none.
	ReplacesRepository string `json:"replaces_repository"`
	// Apps come in manifest order.
	Apps                 []RunApp `json:"apps"`
	OtherDeploymentsKept []string `json:"other_deployments_kept"`
	// MeteringAdded is true when the run adds its namespace to what the
	// kernel counts.
	MeteringAdded bool `json:"metering_added"`
	// LimitReached is true when the kernel's ledger reads the instance's
	// spending at its limit as the plan is made: its level says so, or is
	// one the plan cannot place, or the ledger cannot be read or is stale. A
	// deploy plan that binds it true is the consent to deploying at the
	// limit (ADR 0023 Choices 6, widened 2026-11-17).
	LimitReached bool `json:"limit_reached"`
	// LimitReason is "" when LimitReached is false, and otherwise one of
	// "limit reached", "limit reached by the total alone", which stops no
	// application (ADR 0026 decision 10), "level unknown", "ledger unreadable"
	// or "ledger stale".
	LimitReason string `json:"limit_reason"`
}

// RunApp is one application of a run's manifest.
type RunApp struct {
	Name          string `json:"name"`
	Containerfile string `json:"containerfile"`
	Context       string `json:"context"`
	// External comes in manifest order.
	External []RunHost `json:"external"`
	// Public is the addresses that lead to it from the internet, sorted; none
	// for an application that is not public (ADR 0026 decision 3).
	Public []string `json:"public"`
}

// RunHost is one external host an application declares, with its reason.
type RunHost struct {
	Host   string `json:"host"`
	Reason string `json:"reason"`
}

func (RunFact) FactType() string { return TypeRun }

// ------------------------------------------------------------------ build

// BuildFact is the one-off image build farcast build runs in the instance.
type BuildFact struct {
	Type          string `json:"type"`
	Repository    string `json:"repository"`
	Ref           string `json:"ref"`
	App           string `json:"app"`
	Containerfile string `json:"containerfile"`
	Context       string `json:"context"`
	Tag           string `json:"tag"`
	Destination   string `json:"destination"`
}

func (BuildFact) FactType() string { return TypeBuild }

// ------------------------------------------------------------------ application_reset

// ApplicationResetFact is a live application a run deploy resets: one the
// cost guard or a scale stopped, one the kernel adapted, or one whose state
// could not be read.
type ApplicationResetFact struct {
	Type      string `json:"type"`
	Namespace string `json:"namespace"`
	App       string `json:"app"`
	// State is one of the Reset* constants.
	State string `json:"state"`
	// StoppedByCostGuard is true when the kernel's checkpoint names the app
	// among its stops.
	StoppedByCostGuard bool `json:"stopped_by_cost_guard"`
	// LimitReached is true when the kernel's ledger reads the limit reached,
	// reads a level it cannot place, or cannot be read.
	LimitReached bool `json:"limit_reached"`
	// ReplicasLive and RequestsLive are null when State is unknown.
	ReplicasLive  *int32    `json:"replicas_live"`
	ReplicasAfter int32     `json:"replicas_after"`
	RequestsLive  *Requests `json:"requests_live"`
	RequestsAfter Requests  `json:"requests_after"`
}

// Requests are an application's resource requests.
type Requests struct {
	CPUMilli int64 `json:"cpu_milli"`
	MemMiB   int64 `json:"mem_mib"`
}

// The states an application reset is found in.
const (
	ResetStopped = "stopped"
	ResetAdapted = "adapted"
	ResetUnknown = "unknown"
)

func (ApplicationResetFact) FactType() string { return TypeApplicationReset }

// ------------------------------------------------------------------ reader

// ReaderFact is the read access reader grant gives the instance's reader.
type ReaderFact struct {
	Type    string `json:"type"`
	Email   string `json:"email"`
	IAMRole string `json:"iam_role"`
	// Scope is where the reader reads: "metered" is farcast-system and every
	// namespace the kernel meters, now and later.
	Scope string `json:"scope"`
	// Namespaces are today's.
	Namespaces []string `json:"namespaces"`
	// Resources are the role's per-namespace grant, in its rule order.
	Resources  []string `json:"resources"`
	ConfigMaps []string `json:"configmaps"`
	// ServiceAccounts are the ServiceAccounts the reader may get, by name,
	// in farcast-system alone, for the uid a grant names (ADR 0023 M2.8,
	// design §33, A33-16).
	ServiceAccounts []string `json:"service_accounts"`
}

func (ReaderFact) FactType() string { return TypeReader }

// ------------------------------------------------------------------ notice

// NoticeFact is a line the command prints, in its exact words. Under --plan a
// notice is only a fact; elsewhere the command prints it once.
type NoticeFact struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

func (NoticeFact) FactType() string { return TypeNotice }

// ------------------------------------------------------------------ grant

// GrantFact is one cloud IAM grant a ServiceAccount's own cloud identity
// needs (design §33, A33-11): the keyholder's on its bucket, or the builder's
// push on the instance's registry. It names the ServiceAccount by its uid,
// the principal Google documents for one ServiceAccount object, and states
// the principal every FarCast instance in the project shares, which the
// grant removes. Both observations come from one read of the target's IAM
// policy, in which a binding with a condition never counts.
type GrantFact struct {
	Type string `json:"type"`
	// Name is GrantBucket or GrantPush.
	Name string `json:"name"`
	// Target is gs://<bucket>, or the registry's image-path prefix.
	Target string `json:"target"`
	// ServiceAccount is <namespace>/<name>.
	ServiceAccount string `json:"service_account"`
	// Principal is the uid principal; "" when no project number is known.
	Principal string   `json:"principal"`
	Roles     []string `json:"roles"`
	// State is Principal's: GrantPresent when every role has a binding with
	// no condition that holds it, GrantUnknown when the policy could not be
	// read, GrantMissing otherwise.
	State string `json:"state"`
	// SharedPrincipal is the name principal every instance in the project
	// shares; "" when no project number is known.
	SharedPrincipal string `json:"shared_principal"`
	// Shared is SharedPrincipal's: GrantPresent when a binding of any of the
	// roles with no condition holds it, GrantUnknown when the policy could not
	// be read, GrantMissing otherwise.
	Shared string `json:"shared"`
	// Apply is true when the command writes the grant itself.
	Apply bool `json:"apply"`
}

func (GrantFact) FactType() string { return TypeGrant }

// The grants, and the states of each observation.
const (
	GrantBucket  = "bucket"
	GrantPush    = "push"
	GrantPresent = "present"
	GrantMissing = "missing"
	GrantUnknown = "unknown"
)

// ------------------------------------------------------------------ git_credential

// GitCredentialFact is the Git credential farcast git-credential writes or
// deletes (ADR 0023 M2.8, design §33, A33-29): the Secret, by its namespace
// and name alone. It never holds the username or the token, nor any hash of
// either.
type GitCredentialFact struct {
	Type string `json:"type"`
	// Action is GitCredentialSet or GitCredentialRm.
	Action    string `json:"action"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
}

func (GitCredentialFact) FactType() string { return TypeGitCredential }

// The git-credential actions.
const (
	GitCredentialSet = "set"
	GitCredentialRm  = "rm"
)

// ------------------------------------------------------------------ identity_route

// IdentityRouteFact is the route the command's writer opens on (ADR 0024
// M3b.8, S10d): the writer's route as the instance's record names it, a
// config.Route word ("certificate", "google_made_key", and so on, "none" for
// a record that names no writer). It names the writer alone, since the
// consent a plan gives is to the writer; the reader's route is in the read
// documents, 'instances' and 'world', as identity.routes.reader (since ADR
// 0024 M3b.12). A record edited to another route changes the digest.
type IdentityRouteFact struct {
	Type   string `json:"type"`
	Writer string `json:"writer"`
}

func (IdentityRouteFact) FactType() string { return TypeIdentityRoute }

// ------------------------------------------------------------------ reader_grant

// ReaderGrantFact is one Google grant 'farcast reader grant' gives the
// instance's reader once it has verified it read-only (ADR 0024 M3b.11,
// E3): its read of the instance's image registry, or of its storage
// bucket. It has no Apply: it is present only in the plan of the command
// that makes the grant, and --yes never covers that command.
type ReaderGrantFact struct {
	Type string `json:"type"`
	// Resource is ReaderGrantRepository or ReaderGrantBucket.
	Resource string `json:"resource"`
	// Target is the registry's image-path prefix, or gs://<bucket>.
	Target string `json:"target"`
	// Member is the principal the grant names: serviceAccount:<email>, the
	// instance's reader.
	Member string   `json:"member"`
	Roles  []string `json:"roles"`
}

func (ReaderGrantFact) FactType() string { return TypeReaderGrant }

// The resources a reader grant names.
const (
	ReaderGrantRepository = "repository"
	ReaderGrantBucket     = "bucket"
)

// ------------------------------------------------------------------ setup

// SetupFact is the setup an install was verified with (the install wizard's
// design, §5.6), so that a plan's consent holds for that setup alone.
type SetupFact struct {
	Type string `json:"type"`
	// SHA256 is the setup block's, as 'install --setup-only' prints it.
	SHA256 string `json:"sha256"`
	// LineHMAC is the lowercase hex HMAC-SHA-256 of the line the setup
	// printed, under a key that never leaves the pending install; "" where
	// the pending install's pending.yaml is gone, and the key with it. The
	// line holds the project's number. A plain hash of it could be reversed
	// by trying each number, since the block prints all the rest; the key
	// lets a plan bind the number and show nothing it can be found from.
	LineHMAC string `json:"line_hmac"`
	// ProjectOrigin is the setup document's word for where the project
	// comes from: "given", or "setup" for one the setup makes.
	ProjectOrigin string `json:"project_origin"`
}

func (SetupFact) FactType() string { return TypeSetup }

// ------------------------------------------------------------------ region

// RegionFact is the region an install creates its cluster in, and whether it
// is in this farcast's catalogue of the provider's regions. One outside it is
// never a block: the provider may have added it since this farcast was built.
type RegionFact struct {
	Type        string `json:"type"`
	Region      string `json:"region"`
	InCatalogue bool   `json:"in_catalogue"`
}

func (RegionFact) FactType() string { return TypeRegion }

// ------------------------------------------------------------------ teardown

// TeardownFact is what 'install --abandon' prints for a project Owner to
// paste (the install wizard's design, §5.7): the block that removes what the
// setup made, or why there is none.
type TeardownFact struct {
	Type string `json:"type"`
	// SHA256 is Block's, and Block the block, byte for byte as the abandon
	// prints it; both "" where None says there is none.
	SHA256 string `json:"sha256"`
	Block  string `json:"block"`
	// Partial is true when a role's keys on this machine were not whole, so
	// the block may leave the pool and some of its providers in the cloud.
	Partial bool `json:"partial"`
	// None is "" with a block, and otherwise one of the Teardown* constants.
	None string `json:"none"`
	// ProjectOrigin is SetupFact's, or "" where pending.yaml is gone.
	ProjectOrigin string `json:"project_origin"`
}

func (TeardownFact) FactType() string { return TypeTeardown }

// Why an abandon has no teardown block.
const (
	TeardownNeverShown = "never_shown" // the setup was never shown
	TeardownIDsGone    = "ids_gone"    // pending.yaml is gone, and the IDs a block needs with it
)

// ------------------------------------------------------------------ erase

// EraseFact is what 'install --abandon' erases from this machine.
type EraseFact struct {
	Type string `json:"type"`
	// State is the pending install's, or "" where pending.yaml is gone. It
	// is bound so that an install that moved on since its plan is not
	// abandoned by it.
	State string `json:"state"`
	// Items are the Erase* constants of what is there, in their order below.
	Items []string `json:"items"`
}

func (EraseFact) FactType() string { return TypeErase }

// What an abandon erases.
const (
	EraseReaderKeys     = "reader_keys"
	EraseWriterKeys     = "writer_keys"
	EraseGoogleMadeKey  = "google_made_key" // farcast's copy of it, never the file it was read from
	ErasePendingInstall = "pending_install"
)
