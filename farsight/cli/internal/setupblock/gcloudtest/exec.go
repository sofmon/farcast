package gcloudtest

import (
	"bytes"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/goccy/go-yaml"
)

// State is the fake's state file: the world, how the fake answers, and what
// it was asked.
type State struct {
	World World `json:"world"`
	// DeletedDescribe is how a describe, and a providers list, answer for
	// a soft-deleted pool or provider; "" is DescribeDeleted.
	DeletedDescribe Describe `json:"deletedDescribe,omitempty"`
	// ListShowsDeleted has a providers list name DELETED providers too, with
	// their state, as a list with --show-deleted would [inf: without it, a
	// list leaves them out].
	ListShowsDeleted bool `json:"listShowsDeleted,omitempty"`
	// ListLag is how many of the providers deleted last a providers list
	// still names, as ACTIVE, while their pool is there [inf: the paid walk
	// of 2026-12-27 met it once, for one provider]. JustDeleted is every
	// provider the fake deleted, as pool/provider, in order.
	ListLag     int      `json:"listLag,omitempty"`
	JustDeleted []string `json:"justDeleted,omitempty"`
	// MissingAccount is how an invocation naming an account the project
	// does not hold answers; "" is AccountDenied, as gcloud answered in the
	// install walk of 2026-12-21. A service-accounts list never names such
	// an account; a Refusal of "iam service-accounts list" makes the list
	// fail.
	MissingAccount Missing `json:"missingAccount,omitempty"`
	// Refusals are the refusals to inject, checked in order.
	Refusals []Refusal `json:"refusals,omitempty"`
	// IAMNeedsItsAPI refuses every iam invocation that reads or changes the
	// world's project (needsIAMAPI) while World.APIs does not name
	// iam.googleapis.com, as Google does [inf]: PERMISSION_DENIED, in the
	// words it uses for an API not enabled [inf], which name no NOT_FOUND.
	// gcloud with --quiet does not offer to enable it.
	IAMNeedsItsAPI bool `json:"iamNeedsItsAPI,omitempty"`
	// ProjectReads is how many reads of the project, its policy or its
	// billing are refused after its create, as if it were not there [inf: how
	// soon Google answers them is not known]. ProjectReadsLeft is how many
	// still are; a create sets it.
	ProjectReads     int `json:"projectReads,omitempty"`
	ProjectReadsLeft int `json:"projectReadsLeft,omitempty"`
	// BillingReads is how many reads of the project's billing name the
	// billing account and say that billing is not enabled, after a link that
	// changed the account; a number no block reaches is billing that never is.
	// Until then an API that needs billing is refused. BillingReadsLeft is how
	// many still do; a link sets it, and a test may, for a project whose link
	// is not settled when the block starts.
	BillingReads     int `json:"billingReads,omitempty"`
	BillingReadsLeft int `json:"billingReadsLeft,omitempty"`
	// ProjectMade is that the fake made the project: its billing is then
	// modelled even in a world with no billing account.
	ProjectMade bool `json:"projectMade,omitempty"`
	// DefaultAccounts has the enabling of compute.googleapis.com, or of
	// container.googleapis.com, which is believed to bring it, make the
	// accounts Google makes with it (addDefaultAccounts).
	DefaultAccounts bool `json:"defaultAccounts,omitempty"`
	// Unauthorized is how many invocations from now fail for want of an
	// account, whatever they name, as they do in a Cloud Shell nobody has
	// authorized; a number no block reaches is one nobody ever does. The
	// words are gcloud's for a machine with no account [inf: nobody has seen
	// them in such a Cloud Shell].
	Unauthorized int `json:"unauthorized,omitempty"`
	// Snapshots has every invocation that changes the world append the
	// world after it to History.
	Snapshots bool    `json:"snapshots,omitempty"`
	History   []World `json:"history,omitempty"`
	// Log is every invocation, in order.
	Log []Call `json:"log,omitempty"`
	// Unmodelled is every invocation the fake does not model, and why.
	Unmodelled []string `json:"unmodelled,omitempty"`
}

// Describe is how a soft-deleted pool or provider is described.
type Describe string

const (
	// DescribeDeleted: found, in the state DELETED.
	DescribeDeleted Describe = "DELETED"
	// DescribeNotFound: NOT_FOUND, as if it were gone, though its ID stays
	// taken.
	DescribeNotFound Describe = "NOT_FOUND"
)

// Missing is how an invocation naming an account the project does not hold
// answers.
type Missing string

const (
	// AccountDenied: PERMISSION_DENIED, in the words that say the account
	// may not exist, then the ErrorInfo's detail lines (errAccountDenied).
	// The install walk of 2026-12-21 (gcloud 595.0.0 in Cloud Shell, as the
	// project's Owner) met it for a describe and a get-iam-policy of an
	// account deleted minutes earlier, never NOT_FOUND; for the account's
	// delete and its policy's changes it is [inf].
	AccountDenied Missing = "PERMISSION_DENIED"
	// AccountNotFound: gcloud's NOT_FOUND line, which the fake answered
	// before that walk [inf]; an account never created may still meet it
	// [unverified].
	AccountNotFound Missing = "NOT_FOUND"
)

// Refusal refuses invocations of Verb (as Call.Verb names it, such as
// "projects add-iam-policy-binding"): those with an argument holding Arg
// when Arg is not "", the first Times of them when Times is not 0. A refused
// invocation changes nothing, and its error line holds Message, whose further
// lines are the error's detail lines.
//
// With Applied the invocation is carried out, and only then reported as
// failed, with Message: a create or a link that worked and said it did not,
// as gcloud reports one whose wait ends, or whose answer is lost. One that
// cannot be carried out gives its own answer.
type Refusal struct {
	Verb    string `json:"verb"`
	Arg     string `json:"arg,omitempty"`
	Times   int    `json:"times,omitempty"`
	Message string `json:"message"`
	Applied bool   `json:"applied,omitempty"`
	Used    int    `json:"used,omitempty"`
}

// line is r's error, as gcloud prints it for verb.
func (r *Refusal) line(verb string) string {
	ls := strings.Split(r.Message, "\n")
	return errorLine(verb, &apiError{text: ls[0], detail: ls[1:]})
}

// Call is one invocation: its verb ("" when none was recognised), its
// arguments, its exit code, and whether it was refused by a Refusal or
// changed the world; one refused by a Refusal that is Applied may be both.
type Call struct {
	Verb    string   `json:"verb,omitempty"`
	Args    []string `json:"args"`
	Code    int      `json:"code"`
	Refused bool     `json:"refused,omitempty"`
	Mutated bool     `json:"mutated,omitempty"`
}

// Marker ends every line the fake writes to standard error, its errors and
// its acknowledgements: a block that printed one of gcloud's own lines would
// print it, and Run fails a test on it. The blocks print fixed words and
// policy names only.
const Marker = "[gcloudtest]"

// Exec runs one invocation, args without "gcloud", against st, and gives
// what gcloud would print and its exit code: 0, 1 for an error Google or
// gcloud would answer, 2 for an invocation the fake does not model, which is
// also appended to st.Unmodelled. readFile reads a file a flag names.
func (st *State) Exec(args []string, readFile func(string) ([]byte, error)) (stdout, stderr string, code int) {
	st.World.purge()
	if st.World.Pools == nil {
		st.World.Pools = map[string]Pool{}
	}
	if st.World.Accounts == nil {
		st.World.Accounts = map[string]Account{}
	}
	call := Call{Args: slices.Clone(args)}
	c, err := parse(args)
	if err == nil {
		call.Verb = c.verb
		err = st.checkProject(c)
	}
	if err != nil {
		return st.notModelled(call, err.Error())
	}
	if st.Unauthorized > 0 {
		st.Unauthorized--
		return st.failed(call, &apiError{text: "You do not currently have an active account selected.", detail: []string{"Please run:", "", "  $ gcloud auth login", "", "to obtain new credentials."}})
	}
	r := st.refusal(c)
	if r != nil && !r.Applied {
		call.Code, call.Refused = 1, true
		st.Log = append(st.Log, call)
		return "", r.line(c.verb), 1
	}
	if err := st.checkMade(c); err != nil {
		return st.failed(call, err)
	}
	if st.IAMNeedsItsAPI && st.needsIAMAPI(c) && !slices.Contains(st.World.APIs, iamAPI) {
		return st.failed(call, errAPIOff(st.World.Number))
	}
	st.World.normalize()
	before := st.World.marshal()
	out, err := st.run(c, readFile)
	if err != nil {
		return st.failed(call, err)
	}
	st.World.normalize()
	if st.World.marshal() != before {
		call.Mutated = true
		if st.Snapshots {
			st.History = append(st.History, st.World.Clone())
		}
		stderr = "Done. " + Marker + "\n"
	}
	if r != nil {
		call.Code, call.Refused = 1, true
		st.Log = append(st.Log, call)
		return "", r.line(c.verb), 1
	}
	if c.verb == "billing accounts list" && !st.World.seesBilling() {
		stderr = filterWarning
	}
	st.Log = append(st.Log, call)
	return out, stderr, 0
}

// failed is call's answer when err is what came of it: exit 1 and gcloud's
// error line, or, for an invocation the fake has no answer for, what
// notModelled gives.
func (st *State) failed(call Call, err error) (string, string, int) {
	var nm notModelledError
	if errors.As(err, &nm) {
		return st.notModelled(call, string(nm))
	}
	var ae *apiError
	if !errors.As(err, &ae) {
		ae = &apiError{text: err.Error()}
	}
	call.Code = 1
	st.Log = append(st.Log, call)
	return "", errorLine(call.Verb, ae), 1
}

// notModelled records an invocation the fake does not model.
func (st *State) notModelled(call Call, why string) (string, string, int) {
	call.Code = 2
	st.Log = append(st.Log, call)
	st.Unmodelled = append(st.Unmodelled, why+": gcloud "+strings.Join(call.Args, " "))
	return "", "gcloudtest: not modelled: " + why + " " + Marker + "\n", 2
}

// refusal is the first refusal that applies to c, counted as used.
func (st *State) refusal(c command) *Refusal {
	for i := range st.Refusals {
		r := &st.Refusals[i]
		if r.Verb != c.verb || (r.Times > 0 && r.Used >= r.Times) {
			continue
		}
		if r.Arg != "" && !slices.ContainsFunc(c.args, func(a string) bool { return strings.Contains(a, r.Arg) }) {
			continue
		}
		r.Used++
		return r
	}
	return nil
}

// apiError is an error gcloud prints and exits 1 on: Google's status and its
// words, or gcloud's own words with no status, and the lines gcloud prints
// after its error line, if any (detail).
type apiError struct {
	status, text string
	detail       []string
}

func (e *apiError) Error() string { return e.status + ": " + e.text }

// notModelledError is an invocation the fake has no answer for.
type notModelledError string

func (e notModelledError) Error() string { return string(e) }

// errorLine is gcloud's error line for verb, then e's detail lines, each
// ending with Marker. A crash's line names no verb.
func errorLine(verb string, e *apiError) string {
	msg := e.text
	if e.status != "" {
		msg = e.status + ": " + msg
	}
	name := "(gcloud." + strings.ReplaceAll(verb, " ", ".") + ") "
	if strings.HasPrefix(msg, crashed) {
		name = ""
	}
	out := "ERROR: " + name + msg + " " + Marker + "\n"
	for _, d := range e.detail {
		out += d + " " + Marker + "\n"
	}
	return out
}

// iamAPI is the API the project's iam invocations need (IAMNeedsItsAPI,
// needsIAMAPI).
const iamAPI = "iam.googleapis.com"

// needsIAMAPI is whether c needs the world's IAM API: every iam invocation
// but a roles describe of a predefined or basic role, or of an
// organization's or another project's custom role, which names nothing of
// the world's project [inf].
func (st *State) needsIAMAPI(c command) bool {
	if !strings.HasPrefix(c.verb, "iam ") {
		return false
	}
	if c.verb == "iam roles describe" {
		p, ok := c.flags["--project"]
		return ok && p == st.World.Project
	}
	return true
}

// errAPIOff is Google's refusal of an iam invocation while the IAM API is not
// enabled in the project numbered number [inf: its words].
func errAPIOff(number string) *apiError {
	return &apiError{status: "PERMISSION_DENIED", text: "Identity and Access Management (IAM) API has not been used in project " + number +
		" before or it is disabled. Enable it by visiting the API library, then retry."}
}

func errNotFound() error {
	return &apiError{status: "NOT_FOUND", text: "Requested entity was not found."}
}

// Caller is the account the fake's gcloud is authenticated as: the Owner
// NewWorld's policy names.
const Caller = "owner@example.com"

// accountPermissions are the permissions a refusal of each verb naming an
// account names: the walk's for describe and get-iam-policy; [inf] for the
// delete, and for a binding's add or removal, which gcloud makes by reading
// the account's policy first.
var accountPermissions = map[string]string{
	"iam service-accounts describe":                  "iam.serviceAccounts.get",
	"iam service-accounts get-iam-policy":            "iam.serviceAccounts.getIamPolicy",
	"iam service-accounts delete":                    "iam.serviceAccounts.delete",
	"iam service-accounts add-iam-policy-binding":    "iam.serviceAccounts.getIamPolicy",
	"iam service-accounts remove-iam-policy-binding": "iam.serviceAccounts.getIamPolicy",
}

// errAccountDenied is how gcloud answered for an account deleted minutes
// earlier in the install walk of 2026-12-21 (AccountDenied): exit 1 and six
// lines, the error line PERMISSION_DENIED naming the permission, then
// "denied on resource (or it may not exist)" and the account gcloud is
// authenticated as, then the ErrorInfo's detail lines, which begin
// "- '@type': type.googleapis.com/google.rpc.ErrorInfo" [inf: the rest of
// them, as gcloud prints an ErrorInfo's fields].
func errAccountDenied(permission string) *apiError {
	return &apiError{status: "PERMISSION_DENIED",
		text: "Permission '" + permission + "' denied on resource (or it may not exist). This command is authenticated as " + Caller + ".",
		detail: []string{
			"- '@type': type.googleapis.com/google.rpc.ErrorInfo",
			"  domain: iam.googleapis.com",
			"  metadata:",
			"    permission: " + permission,
			"  reason: IAM_PERMISSION_DENIED",
		}}
}

// missingAccount is the answer to c, which names an account the project
// does not hold, in st's MissingAccount.
func (st *State) missingAccount(c command) error {
	if st.MissingAccount == AccountNotFound {
		return &apiError{status: "NOT_FOUND", text: "Unknown service account"}
	}
	p, ok := accountPermissions[c.verb]
	if !ok {
		return notModelledError(c.verb + " names an account the project does not hold, and has no answer for it")
	}
	return errAccountDenied(p)
}

func errAlreadyExists() error {
	return &apiError{status: "ALREADY_EXISTS", text: "Requested entity already exists"}
}

func errInvalid(text string) error { return &apiError{status: "INVALID_ARGUMENT", text: text} }

func errPrecondition(text string) error { return &apiError{status: "FAILED_PRECONDITION", text: text} }

// errBindingNotFound is gcloud's own refusal of a removal that matches no
// binding [inf: its words].
var errBindingNotFound = &apiError{text: "Policy binding with the specified principal, role, and condition not found!"}

// ---- The invocations the blocks make ----

// flagKind is how a flag may be given.
type flagKind int

const (
	need     flagKind = iota + 1 // --name=value, always
	may                          // --name=value, or absent
	needBare                     // --name, always
	mayBare                      // --name, or absent
)

// flagSpec is one flag a verb takes: how, and, when fixed is not empty, the
// values it may have.
type flagSpec struct {
	kind  flagKind
	fixed []string
}

// spec is one verb's invocation: its positional arguments, which come right
// after the verb, its flags, and the flags of which exactly one is given.
type spec struct {
	pos   int
	flags map[string]flagSpec
	oneOf []string
}

func req() flagSpec              { return flagSpec{kind: need} }
func opt() flagSpec              { return flagSpec{kind: may} }
func fixed(v ...string) flagSpec { return flagSpec{kind: need, fixed: v} }
func optFixed(v string) flagSpec { return flagSpec{kind: may, fixed: []string{v}} }

// The fixed formats the blocks read.
const (
	flattenPolicy = "bindings[].members"
	formatPolicy  = "value(bindings.role,bindings.members)"
	formatState   = "value(state)"

	formatNumber    = "value(projectNumber)"
	formatLifecycle = "value(lifecycleState)"
	formatBilling   = "value(billingEnabled,billingAccountName)"
	formatAccounts  = "value(name.basename(),displayName)"
	filterOpen      = "open=true"
)

// specs are every verb the blocks call, each with exactly the flags they
// give it. Every verb also takes --quiet, always.
var specs = map[string]spec{
	"services list":   {flags: map[string]flagSpec{"--enabled": {kind: needBare}, "--project": req(), "--format": fixed("value(config.name)")}},
	"services enable": {pos: 1, flags: map[string]flagSpec{"--project": req()}},

	"billing accounts list":     {flags: map[string]flagSpec{"--filter": fixed(filterOpen), "--format": fixed(formatAccounts)}},
	"billing projects describe": {pos: 1, flags: map[string]flagSpec{"--format": fixed(formatBilling)}},
	"billing projects link":     {pos: 1, flags: map[string]flagSpec{"--billing-account": req()}},

	"projects list":           {flags: map[string]flagSpec{"--limit": fixed("1"), "--format": fixed("value(projectId)")}},
	"projects create":         {pos: 1, flags: map[string]flagSpec{"--no-enable-cloud-apis": {kind: needBare}}},
	"projects describe":       {pos: 1, flags: map[string]flagSpec{"--format": fixed(formatNumber, formatLifecycle)}},
	"projects get-iam-policy": {pos: 1, flags: map[string]flagSpec{"--flatten": fixed(flattenPolicy), "--format": fixed(formatPolicy)}},
	"projects add-iam-policy-binding": {pos: 1, flags: map[string]flagSpec{"--member": req(), "--role": req(),
		"--condition": optFixed("None"), "--condition-from-file": opt()}, oneOf: []string{"--condition", "--condition-from-file"}},
	"projects remove-iam-policy-binding": {pos: 1, flags: map[string]flagSpec{"--member": req(), "--role": req(),
		"--condition": optFixed("None"), "--all": {kind: mayBare}}, oneOf: []string{"--condition", "--all"}},

	"compute addresses describe": {pos: 1, flags: map[string]flagSpec{"--region": req(), "--project": req(),
		"--format": fixed("value(networkTier,addressType,status,address)")}},
	"compute addresses create": {pos: 1, flags: map[string]flagSpec{"--region": req(), "--network-tier": fixed("STANDARD"), "--project": req()}},
	"compute addresses delete": {pos: 1, flags: map[string]flagSpec{"--region": req(), "--project": req()}},

	"iam service-accounts list":           {flags: map[string]flagSpec{"--project": req(), "--format": fixed("value(email)")}},
	"iam service-accounts describe":       {pos: 1, flags: map[string]flagSpec{"--project": req()}},
	"iam service-accounts create":         {pos: 1, flags: map[string]flagSpec{"--project": req()}},
	"iam service-accounts delete":         {pos: 1, flags: map[string]flagSpec{"--project": req()}},
	"iam service-accounts get-iam-policy": {pos: 1, flags: map[string]flagSpec{"--project": req(), "--flatten": fixed(flattenPolicy), "--format": fixed(formatPolicy)}},
	"iam service-accounts add-iam-policy-binding": {pos: 1, flags: map[string]flagSpec{"--project": req(), "--member": req(), "--role": req(),
		"--condition": fixed("None")}},
	"iam service-accounts remove-iam-policy-binding": {pos: 1, flags: map[string]flagSpec{"--project": req(), "--member": req(), "--role": req(),
		"--condition": optFixed("None"), "--all": {kind: mayBare}}, oneOf: []string{"--condition", "--all"}},

	"iam roles describe": {pos: 1, flags: map[string]flagSpec{"--project": opt(), "--organization": opt(),
		"--flatten": fixed("includedPermissions"), "--format": fixed("value(includedPermissions)")}},

	"iam workload-identity-pools describe": {pos: 1, flags: map[string]flagSpec{"--location": fixed("global"), "--project": req(), "--format": fixed(formatState)}},
	"iam workload-identity-pools create":   {pos: 1, flags: map[string]flagSpec{"--location": fixed("global"), "--project": req()}},
	"iam workload-identity-pools delete":   {pos: 1, flags: map[string]flagSpec{"--location": fixed("global"), "--project": req()}},

	"iam workload-identity-pools providers describe": {pos: 1, flags: map[string]flagSpec{"--workload-identity-pool": req(), "--location": fixed("global"),
		"--project": req(), "--format": fixed(formatState)}},
	"iam workload-identity-pools providers create-x509": {pos: 1, flags: map[string]flagSpec{"--location": fixed("global"), "--workload-identity-pool": req(),
		"--project": req(), "--trust-store-config-path": req(), "--attribute-mapping": req(), "--attribute-condition": req()}},
	"iam workload-identity-pools providers update-x509": {pos: 1, flags: map[string]flagSpec{"--location": fixed("global"), "--workload-identity-pool": req(),
		"--project": req(), "--trust-store-config-path": req()}},
	"iam workload-identity-pools providers delete": {pos: 1, flags: map[string]flagSpec{"--workload-identity-pool": req(), "--location": fixed("global"),
		"--project": req()}},
	"iam workload-identity-pools providers list": {flags: map[string]flagSpec{"--workload-identity-pool": req(), "--location": fixed("global"),
		"--project": req(), "--format": fixed("value(name.basename(),state)")}},
}

// Verbs is every verb the fake models, as Call.Verb and Refusal.Verb name
// them.
func Verbs() []string {
	out := make([]string, 0, len(specs))
	for v := range specs {
		out = append(out, v)
	}
	slices.Sort(out)
	return out
}

// command is one parsed invocation.
type command struct {
	verb  string
	args  []string // after the verb
	pos   []string
	flags map[string]string // a bare flag's value is ""
}

// parse reads an invocation strictly: a verb of specs, its positional
// arguments, then only its flags, each once, as its spec says.
func parse(args []string) (command, error) {
	verb, n := "", 0
	for i := min(len(args), 5); i >= 1; i-- {
		if _, ok := specs[strings.Join(args[:i], " ")]; ok {
			verb, n = strings.Join(args[:i], " "), i
			break
		}
	}
	if verb == "" {
		return command{}, errors.New("no verb the blocks use")
	}
	sp := specs[verb]
	c := command{verb: verb, args: args[n:], flags: map[string]string{}}
	rest := args[n:]
	for i := 0; i < sp.pos; i++ {
		if i >= len(rest) || strings.HasPrefix(rest[i], "-") || rest[i] == "" {
			return command{}, errors.New(verb + " takes a positional argument the invocation does not give")
		}
		c.pos = append(c.pos, rest[i])
	}
	for _, a := range rest[sp.pos:] {
		name, value, hasValue := strings.Cut(a, "=")
		if !strings.HasPrefix(name, "--") {
			return command{}, errors.New(verb + " is given a word that is not one of its flags")
		}
		fs, ok := sp.flags[name]
		if name == "--quiet" {
			fs, ok = flagSpec{kind: needBare}, true
		}
		switch {
		case !ok:
			return command{}, errors.New(verb + " is given " + name + ", which the blocks do not give it")
		case hasDuplicate(c.flags, name):
			return command{}, errors.New(verb + " is given " + name + " twice")
		case (fs.kind == need || fs.kind == may) && (!hasValue || value == ""):
			return command{}, errors.New(verb + "'s " + name + " is not given as " + name + "=value")
		case (fs.kind == needBare || fs.kind == mayBare) && hasValue:
			return command{}, errors.New(verb + "'s " + name + " is given a value")
		case len(fs.fixed) > 0 && !slices.Contains(fs.fixed, value):
			return command{}, errors.New(verb + "'s " + name + " is not the value the blocks give it")
		}
		c.flags[name] = value
	}
	if _, ok := c.flags["--quiet"]; !ok {
		return command{}, errors.New(verb + " is not given --quiet")
	}
	for name, fs := range sp.flags {
		if _, ok := c.flags[name]; !ok && (fs.kind == need || fs.kind == needBare) {
			return command{}, errors.New(verb + " is not given " + name)
		}
	}
	if len(sp.oneOf) > 0 {
		given := 0
		for _, name := range sp.oneOf {
			if _, ok := c.flags[name]; ok {
				given++
			}
		}
		if given != 1 {
			return command{}, errors.New(verb + " is not given exactly one of " + strings.Join(sp.oneOf, " and "))
		}
	}
	return c, nil
}

func hasDuplicate(flags map[string]string, name string) bool {
	_, ok := flags[name]
	return ok
}

// checkProject refuses an invocation that names another project than the
// world's: the positional of a projects or a billing projects verb, every
// other verb's --project but roles describe's, whose --project is a custom
// role's.
func (st *State) checkProject(c command) error {
	switch {
	case projectVerb(c.verb):
		if c.pos[0] != st.World.Project {
			return errors.New(c.verb + " names another project")
		}
	case c.verb == "iam roles describe":
	default:
		if p, ok := c.flags["--project"]; ok && p != st.World.Project {
			return errors.New(c.verb + " names another project")
		}
	}
	return nil
}

// ---- The answers ----

// run answers c.
func (st *State) run(c command, readFile func(string) ([]byte, error)) (string, error) {
	w := &st.World
	switch c.verb {
	case "services list":
		return lines(w.APIs), nil
	case "services enable":
		if !apiShape.MatchString(c.pos[0]) {
			return "", errInvalid("Invalid service name.")
		}
		if !slices.Contains(w.APIs, c.pos[0]) {
			if err := st.checkBilling(c.pos[0]); err != nil {
				return "", err
			}
			w.APIs = append(w.APIs, c.pos[0])
			if st.DefaultAccounts && (c.pos[0] == "compute.googleapis.com" || c.pos[0] == "container.googleapis.com") {
				w.addDefaultAccounts()
			}
		}
		return "", nil
	case "billing accounts list":
		return w.listBilling(), nil
	case "billing projects describe":
		return st.describeBilling()
	case "billing projects link":
		return st.linkBilling(c)
	case "projects create":
		return "", st.createProject(c)
	case "projects list":
		if w.Unmade || w.lifecycle() != Active {
			return "", nil
		}
		return lines([]string{w.Project}), nil
	case "projects describe":
		if c.flags["--format"] == formatLifecycle {
			return w.lifecycle() + "\n", nil
		}
		return w.Number + "\n", nil
	case "projects get-iam-policy":
		return flatten(w.Policy), nil
	case "projects add-iam-policy-binding":
		return "", st.addBinding("", c, readFile)
	case "projects remove-iam-policy-binding":
		return "", st.removeBinding("", c)
	case "iam service-accounts list":
		return lines(sortedKeys(w.Accounts)), nil
	case "iam roles describe":
		return st.describeRole(c)
	}
	if strings.HasPrefix(c.verb, "iam service-accounts ") {
		return st.account(c, readFile)
	}
	if strings.HasPrefix(c.verb, "compute addresses ") {
		return st.address(c)
	}
	if strings.HasPrefix(c.verb, "iam workload-identity-pools providers ") {
		return st.provider(c, readFile)
	}
	return st.pool(c)
}

var (
	apiShape     = regexp.MustCompile(`^[a-z0-9-]+(\.[a-z0-9-]+)*\.googleapis\.com$`)
	emailShape   = regexp.MustCompile(`^[^@\s]+@[^@\s]+$`)
	accountShape = regexp.MustCompile(`^[a-z][a-z0-9-]{4,28}[a-z0-9]$`)
	// poolShape is a pool's or a provider's ID [doc: MGMT]: 4 to 32 of
	// [a-z0-9-], never starting gcp-.
	poolShape = regexp.MustCompile(`^[a-z0-9-]{4,32}$`)
)

// lines is each string on a line of its own.
func lines(ss []string) string {
	var b strings.Builder
	for _, s := range ss {
		b.WriteString(s + "\n")
	}
	return b.String()
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// flatten is a policy as --flatten='bindings[].members'
// --format='value(bindings.role,bindings.members)' prints it: a role and a
// member, tab-separated, a line for each member of each binding, conditional
// ones included; an empty policy is one line of two empty values [inf].
func flatten(p []Binding) string {
	if len(p) == 0 {
		return "\t\n"
	}
	var b strings.Builder
	for _, bd := range normalizePolicy(p) {
		for _, m := range bd.Members {
			b.WriteString(bd.Role + "\t" + m + "\n")
		}
	}
	return b.String()
}

// addBinding is an add-iam-policy-binding on resource.
func (st *State) addBinding(resource string, c command, readFile func(string) ([]byte, error)) error {
	role, member := c.flags["--role"], c.flags["--member"]
	if err := st.checkRole(role); err != nil {
		return err
	}
	if err := st.checkMember(member); err != nil {
		return err
	}
	var cond *Condition
	if path, ok := c.flags["--condition-from-file"]; ok {
		var err error
		if cond, err = readCondition(readFile, path); err != nil {
			return err
		}
	}
	st.World.Grant(resource, role, member, cond)
	return nil
}

// removeBinding is a remove-iam-policy-binding on resource.
func (st *State) removeBinding(resource string, c command) error {
	_, all := c.flags["--all"]
	if !st.World.Revoke(resource, c.flags["--role"], c.flags["--member"], all) {
		return errBindingNotFound
	}
	return nil
}

// checkRole refuses a role a policy cannot name; a predefined role the
// catalog lacks is the fake's gap, not Google's answer.
func (st *State) checkRole(role string) error {
	_, ok := st.World.Roles[role]
	switch {
	case strings.HasPrefix(role, "roles/"):
		if !ok {
			return notModelledError("the role " + role + " is not in the fake's catalog")
		}
	case ok && (strings.HasPrefix(role, "projects/"+st.World.Project+"/roles/") || strings.HasPrefix(role, "organizations/")):
	default:
		return errInvalid("Role " + role + " is not supported for this resource.")
	}
	return nil
}

// checkMember refuses a member IAM would: a serviceAccount: of this project
// that does not exist, a principal:// or principalSet:// of another
// project's number, or a member of no known type.
func (st *State) checkMember(member string) error {
	w := st.World
	poolPrefix := "iam.googleapis.com/projects/" + w.Number + "/locations/global/workloadIdentityPools/"
	switch {
	case strings.HasPrefix(member, "serviceAccount:"):
		email := strings.TrimPrefix(member, "serviceAccount:")
		if _, ok := w.Accounts[email]; !ok && strings.HasSuffix(email, "@"+w.Project+".iam.gserviceaccount.com") {
			return errInvalid("Service account " + email + " does not exist.")
		}
	case strings.HasPrefix(member, "principal://"):
		rest, ok := strings.CutPrefix(member, "principal://"+poolPrefix)
		pool, subject, ok2 := strings.Cut(rest, "/subject/")
		if !ok || !ok2 || pool == "" || subject == "" {
			return errInvalid("Invalid principal.")
		}
	case strings.HasPrefix(member, "principalSet://"):
		if !strings.HasPrefix(member, "principalSet://"+poolPrefix) {
			return errInvalid("Invalid principal set.")
		}
	case strings.HasPrefix(member, "user:"), strings.HasPrefix(member, "group:"), strings.HasPrefix(member, "domain:"):
	default:
		return errInvalid("Invalid member type.")
	}
	return nil
}

// conditionFile is the file --condition-from-file reads: YAML (JSON is
// YAML) with these keys only.
type conditionFile struct {
	Expression  string `yaml:"expression"`
	Title       string `yaml:"title"`
	Description string `yaml:"description"`
}

// readCondition reads and parses a condition file.
func readCondition(readFile func(string) ([]byte, error), path string) (*Condition, error) {
	raw, err := readFile(path)
	if err != nil {
		return nil, errInvalid("The condition file cannot be read.")
	}
	var f conditionFile
	if err := yaml.UnmarshalWithOptions(raw, &f, yaml.DisallowUnknownField()); err != nil {
		return nil, errInvalid("The condition file is not a condition.")
	}
	if f.Expression == "" || f.Title == "" {
		return nil, errInvalid("A condition needs an expression and a title.")
	}
	return &Condition{Title: f.Title, Description: f.Description, Expression: f.Expression}, nil
}

// describeRole answers a roles describe: a predefined or basic role by its
// name, a custom one by its ID and its project's or organization's flag.
func (st *State) describeRole(c command) (string, error) {
	name := c.pos[0]
	project, hasProject := c.flags["--project"]
	org, hasOrg := c.flags["--organization"]
	full := name
	switch {
	case strings.HasPrefix(name, "roles/"):
		if hasProject || hasOrg {
			return "", notModelledError("a predefined role is described with a project or an organization")
		}
	case strings.Contains(name, "/") || hasProject == hasOrg:
		return "", notModelledError("a custom role is described other than by its ID and one of --project and --organization")
	case hasProject:
		full = "projects/" + project + "/roles/" + name
	default:
		full = "organizations/" + org + "/roles/" + name
	}
	def, ok := st.World.Roles[full]
	switch {
	case !ok && strings.HasPrefix(full, "roles/"):
		return "", notModelledError("the role " + full + " is not in the fake's catalog")
	case !ok:
		return "", errNotFound()
	case def.Unreadable:
		return "", &apiError{status: "PERMISSION_DENIED", text: "Permission 'iam.roles.get' denied on resource (or it may not exist)."}
	}
	return lines(def.Permissions), nil
}

// account answers the service-account verbs but list.
func (st *State) account(c command, readFile func(string) ([]byte, error)) (string, error) {
	w := &st.World
	if c.verb == "iam service-accounts create" {
		if !accountShape.MatchString(c.pos[0]) {
			return "", errInvalid("The account ID is not valid.")
		}
		if _, ok := w.CreateAccount(c.pos[0]); !ok {
			return "", &apiError{status: "ALREADY_EXISTS", text: "Service account " + c.pos[0] + " already exists within project projects/" + w.Project + "."}
		}
		return "", nil
	}
	email := c.pos[0]
	if !emailShape.MatchString(email) {
		return "", notModelledError(c.verb + " names an account other than by its email")
	}
	a, ok := w.Accounts[email]
	if !ok {
		return "", st.missingAccount(c)
	}
	switch c.verb {
	case "iam service-accounts describe":
		return "email: " + email + "\nuniqueId: '" + a.UID + "'\n", nil
	case "iam service-accounts delete":
		w.DeleteAccount(email)
		return "", nil
	case "iam service-accounts get-iam-policy":
		return flatten(a.Policy), nil
	case "iam service-accounts add-iam-policy-binding":
		return "", st.addBinding(email, c, readFile)
	case "iam service-accounts remove-iam-policy-binding":
		return "", st.removeBinding(email, c)
	}
	return "", notModelledError(c.verb + " has no answer")
}

// pool answers the pool verbs.
func (st *State) pool(c command) (string, error) {
	w := &st.World
	id := c.pos[0]
	p, ok := w.Pools[id]
	hidden := !ok || (p.State == Deleted && st.DeletedDescribe == DescribeNotFound)
	switch c.verb {
	case "iam workload-identity-pools describe":
		if hidden {
			return "", errNotFound()
		}
		return p.State + "\n", nil
	case "iam workload-identity-pools create":
		if !poolShape.MatchString(id) || strings.HasPrefix(id, "gcp-") {
			return "", errInvalid("The pool ID is not valid.")
		}
		if ok {
			return "", errAlreadyExists()
		}
		w.Pools[id] = Pool{State: Active}
		return "", nil
	case "iam workload-identity-pools delete":
		switch {
		case hidden:
			return "", errNotFound()
		case p.State == Deleted:
			return "", errPrecondition("The pool is already deleted.")
		}
		w.DeletePool(id)
		return "", nil
	}
	return "", notModelledError(c.verb + " has no answer")
}

// provider answers the provider verbs.
func (st *State) provider(c command, readFile func(string) ([]byte, error)) (string, error) {
	w := &st.World
	poolID := c.flags["--workload-identity-pool"]
	p, ok := w.Pools[poolID]
	if !ok || (p.State == Deleted && st.DeletedDescribe == DescribeNotFound) {
		return "", errNotFound()
	}
	if c.verb == "iam workload-identity-pools providers list" {
		var out strings.Builder
		for _, id := range sortedKeys(p.Providers) {
			switch pr := p.Providers[id]; {
			case pr.State == Deleted && p.State != Deleted && slices.Contains(st.JustDeleted[max(0, len(st.JustDeleted)-st.ListLag):], poolID+"/"+id):
				out.WriteString(id + "\t" + Active + "\n")
			case pr.State != Deleted || st.ListShowsDeleted:
				out.WriteString(id + "\t" + pr.State + "\n")
			}
		}
		return out.String(), nil
	}
	id := c.pos[0]
	pr, found := p.Providers[id]
	hidden := !found || (pr.State == Deleted && st.DeletedDescribe == DescribeNotFound)
	if c.verb == "iam workload-identity-pools providers describe" {
		if hidden {
			return "", errNotFound()
		}
		return pr.State + "\n", nil
	}
	if p.State == Deleted {
		return "", errPrecondition("The pool is deleted.")
	}
	switch c.verb {
	case "iam workload-identity-pools providers create-x509":
		if !poolShape.MatchString(id) || strings.HasPrefix(id, "gcp-") {
			return "", errInvalid("The provider ID is not valid.")
		}
		if found {
			return "", errAlreadyExists()
		}
		anchors, inter, err := readTrustStore(readFile, c.flags["--trust-store-config-path"])
		if err != nil {
			return "", err
		}
		if !mappingShape.MatchString(c.flags["--attribute-mapping"]) {
			return "", errInvalid("The attribute mapping is not valid.")
		}
		if p.Providers == nil {
			p.Providers = map[string]Provider{}
		}
		p.Providers[id] = Provider{State: Active, Mapping: c.flags["--attribute-mapping"], Condition: c.flags["--attribute-condition"],
			Anchors: anchors, Intermediates: inter}
		w.Pools[poolID] = p
		return "", nil
	case "iam workload-identity-pools providers update-x509":
		switch {
		case hidden:
			return "", errNotFound()
		case pr.State == Deleted:
			return "", errPrecondition("The provider is deleted.")
		}
		anchors, inter, err := readTrustStore(readFile, c.flags["--trust-store-config-path"])
		if err != nil {
			return "", err
		}
		pr.Anchors, pr.Intermediates = anchors, inter
		p.Providers[id] = pr
		return "", nil
	case "iam workload-identity-pools providers delete":
		switch {
		case hidden:
			return "", errNotFound()
		case pr.State == Deleted:
			return "", errPrecondition("The provider is already deleted.")
		}
		w.DeleteProvider(poolID, id)
		st.JustDeleted = append(st.JustDeleted, poolID+"/"+id)
		return "", nil
	}
	return "", notModelledError(c.verb + " has no answer")
}

// mappingShape is an attribute mapping: google.* or attribute.* keys, each
// with an expression, comma-separated.
var mappingShape = regexp.MustCompile(`^(google|attribute)\.[a-z_]+=[^,=]+(,(google|attribute)\.[a-z_]+=[^,=]+)*$`)

// trustStoreFile is the trust store file Google's X.509 provider reads
// [doc: X509], with these keys only.
type trustStoreFile struct {
	TrustStore struct {
		TrustAnchors    []pemEntry `yaml:"trustAnchors"`
		IntermediateCas []pemEntry `yaml:"intermediateCas"`
	} `yaml:"trustStore"`
}

type pemEntry struct {
	PemCertificate string `yaml:"pemCertificate"`
}

// maxAnchors is the most trust anchors a trust store holds [doc: X509].
const maxAnchors = 3

// readTrustStore reads a trust store file: one to three anchors, each one
// PEM certificate and nothing else but whitespace, and its intermediates'
// count.
func readTrustStore(readFile func(string) ([]byte, error), path string) ([][]byte, int, error) {
	raw, err := readFile(path)
	if err != nil {
		return nil, 0, errInvalid("The trust store file cannot be read.")
	}
	var f trustStoreFile
	if err := yaml.UnmarshalWithOptions(raw, &f, yaml.DisallowUnknownField()); err != nil {
		return nil, 0, errInvalid("The trust store file is not a trust store.")
	}
	ts := f.TrustStore
	if len(ts.TrustAnchors) == 0 || len(ts.TrustAnchors) > maxAnchors {
		return nil, 0, errInvalid("A trust store holds one to three trust anchors.")
	}
	var out [][]byte
	for _, e := range append(slices.Clone(ts.TrustAnchors), ts.IntermediateCas...) {
		blk, rest := pem.Decode([]byte(e.PemCertificate))
		if blk == nil || blk.Type != "CERTIFICATE" || len(bytes.TrimSpace(rest)) != 0 {
			return nil, 0, errInvalid("A pemCertificate is not one PEM certificate.")
		}
		if _, err := x509.ParseCertificate(blk.Bytes); err != nil {
			return nil, 0, errInvalid("A pemCertificate is not a certificate.")
		}
		out = append(out, blk.Bytes)
	}
	return out[:len(ts.TrustAnchors)], len(ts.IntermediateCas), nil
}
