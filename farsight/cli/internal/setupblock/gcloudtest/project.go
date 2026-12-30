package gcloudtest

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// A project that is not made yet, and its billing (2026-12-24). The answers
// are read from gcloud's own source, 581.0.0, from Google's pages and from
// public reports, all on 2026-12-24; none was run. What was only inferred is
// marked [inf].

// DeleteRequested is World.Lifecycle of a project its owner shut down. It
// can still be described, by its owner, for reservedDays; its ID is never
// free again. A project in use is Active.
const DeleteRequested = "DELETE_REQUESTED"

// BillingAccount is a billing account, which a project may be linked to.
type BillingAccount struct {
	// ID is what a list prints of its name, billingAccounts/ left out: three
	// groups of six of [0-9A-Z]. Nothing checks it, so that a test can have a
	// list print something else.
	ID string `json:"id"`
	// Name is its display name, which a list prints as it is: a tab, a line
	// break and a control byte stand in it raw. "" is no name.
	Name string `json:"name,omitempty"`
	// Open is whether it pays: a closed or a suspended one can be linked, and
	// the project's billing is then not enabled.
	Open bool `json:"open,omitempty"`
	// Hidden is one the caller may not see: a list leaves it out, and a link
	// to it is refused as one that Refuses.
	Hidden bool `json:"hidden,omitempty"`
	// Refuses is one the caller may see and not use: a list names it, and a
	// link to it is refused.
	Refuses bool `json:"refuses,omitempty"`
	// Full is one that pays for as many projects as it may: a link to it is
	// refused, for a project that is linked to it already too.
	Full bool `json:"full,omitempty"`
	// FillsAtLink is one with a last place: the next link to it is done, and
	// leaves it Full.
	FillsAtLink bool `json:"fillsAtLink,omitempty"`
	// ClosesAtLink is one that closes between the list and the link: the next
	// link to it is done, and finds it closed.
	ClosesAtLink bool `json:"closesAtLink,omitempty"`
}

// NewUnmadeWorld is NewWorld before the project is made: its ID is free, and
// number is the one its create will give it. accounts are the billing
// accounts there are, in the order a list names them.
func NewUnmadeWorld(project, number string, accounts ...BillingAccount) World {
	w := NewWorld(project, number)
	w.Unmade, w.Policy = true, nil
	w.BillingAccounts = slices.Clone(accounts)
	return w
}

// CreateProject makes the project as gcloud does with no API: active, with
// Caller its one Owner, linked to no billing account, and holding nothing. It
// reports false when its ID is not free.
func (w *World) CreateProject() bool {
	if !w.Unmade || w.Taken {
		return false
	}
	w.clear()
	w.Unmade = false
	w.Policy = []Binding{{Role: "roles/owner", Members: []string{"user:" + Caller}}}
	return true
}

// ShutDownProject shuts an active project down, as its owner does in the
// console: it is DeleteRequested, its billing is disconnected at once, and
// after reservedDays it is gone, its ID still taken. It reports whether it
// did.
func (w *World) ShutDownProject() bool {
	if w.Unmade || w.lifecycle() != Active {
		return false
	}
	w.Lifecycle, w.ShutDownDay, w.Billing = DeleteRequested, w.Day, ""
	return true
}

// purgeProject forgets a project shut down reservedDays or more ago: the
// caller finds none, and nobody can use its ID again.
func (w *World) purgeProject() {
	if !w.Unmade && w.lifecycle() == DeleteRequested && w.Day-w.ShutDownDay >= reservedDays {
		w.clear()
		w.Unmade, w.Taken = true, true
	}
}

// clear empties the project.
func (w *World) clear() {
	w.Lifecycle, w.ShutDownDay, w.Billing = "", 0, ""
	w.APIs, w.Policy = nil, nil
	w.Pools, w.Accounts = map[string]Pool{}, map[string]Account{}
}

// lifecycle is the project's state, as a describe words it.
func (w World) lifecycle() string {
	if w.Lifecycle == "" {
		return Active
	}
	return w.Lifecycle
}

// billingAccount is the index of the billing account whose ID is id, or -1.
func (w World) billingAccount(id string) int {
	return slices.IndexFunc(w.BillingAccounts, func(a BillingAccount) bool { return a.ID == id })
}

// LinkBilling links the project to the billing account id, in place of any
// other, and reports false when there is no such account or no active
// project. Who may link, and whether the account is full, is the link verb's
// to refuse.
func (w *World) LinkBilling(id string) bool {
	i := w.billingAccount(id)
	if i < 0 || w.Unmade || w.lifecycle() != Active {
		return false
	}
	w.Billing = id
	w.BillingAccounts = slices.Clone(w.BillingAccounts)
	a := &w.BillingAccounts[i]
	if a.FillsAtLink {
		a.FillsAtLink, a.Full = false, true
	}
	if a.ClosesAtLink {
		a.ClosesAtLink, a.Open = false, false
	}
	return true
}

// BillingEnabled is whether the project is linked to an open billing
// account. A State may still answer that it is not (State.BillingReads).
func (w World) BillingEnabled() bool {
	i := w.billingAccount(w.Billing)
	return !w.Unmade && w.lifecycle() == Active && w.Billing != "" && i >= 0 && w.BillingAccounts[i].Open
}

// ---- Refusals, in gcloud's words ----

// What gcloud prints after "ERROR: (gcloud.<verb>) " when Google refuses to
// make a project or to list the billing accounts, for a Refusal's Message.
// The world has no field for these: they are of the caller or the
// organization, not of the project.
const (
	// CreateTaken is every refusal of a create whose ID is not free, the
	// caller's own project of that ID included, and what gcloud answers when
	// it sends a dropped request again and meets the project its first one
	// made (Refusal.Applied): the fake's own answer for a taken ID.
	CreateTaken = "Project creation failed. The project ID you specified is already in use by another project. Please try an alternative ID."
	// Denied is a caller who may not make projects, or whose organization's
	// policy stops it without being named; and a refused list of the billing
	// accounts [inf: its words there].
	Denied = "PERMISSION_DENIED: " + callerDenied
	// CreateOverQuota is a caller with as many projects as they may have
	// [inf: public reports hold the sentence and its code, not gcloud's line].
	CreateOverQuota = "Operation [cp.1111111111111111111] failed: 8: The project cannot be created because you have exceeded your allotted project quota."
	// CreateNoTerms is a caller who never accepted Google Cloud's terms.
	CreateNoTerms = "Operation [cp.1111111111111111111] failed: 9: Callers must accept Terms of Service"
	// CreateTimedOut is gcloud giving up its wait of 5 minutes, which it
	// reports as a crash. The project may be made (Refusal.Applied).
	CreateTimedOut = crashed + "WaitException): last_result=<Operation>, last_retrial=19, time_passed_ms=299999,time_to_wait=20000"
)

// crashed begins an error gcloud does not know, which it prints with no name
// of the command before it.
const crashed = "gcloud crashed ("

// callerDenied is Google's sentence for a 403, and the one gcloud adds to it,
// which names the account.
const callerDenied = "The caller does not have permission. This command is authenticated as " + Caller +
	" which is the active account specified by the [core/account] property"

// errInstance is gcloud's refusal, for a 403, of a call whose path is
// projects/<instance> or one step below it: in place of the status it says
// the caller has no permission for the instance, or that there is none.
func errInstance(instance string) *apiError {
	return &apiError{text: "[" + Caller + "] does not have permission to access projects instance [" + instance + "] (or it may not exist): " + callerDenied}
}

// errNoProject is the refusal of c, which names a project that is not there
// or not the caller's, the two in the same words. gcloud's client says which
// by the call's path (errInstance); a policy's verbs read the policy first;
// for a longer path it gives the status [inf: Google's sentence for these].
func (st *State) errNoProject(c command) *apiError {
	switch c.verb {
	case "projects describe", "billing projects describe", "billing projects link", "services list", "iam service-accounts list":
		return errInstance(st.World.Project)
	case "projects get-iam-policy", "projects add-iam-policy-binding", "projects remove-iam-policy-binding":
		return errInstance(st.World.Project + ":getIamPolicy")
	}
	return &apiError{status: "PERMISSION_DENIED", text: callerDenied}
}

// namesProject is whether c names the world's project.
func (st *State) namesProject(c command) bool {
	return projectVerb(c.verb) || c.flags["--project"] == st.World.Project
}

// projectVerb is whether verb's positional argument is the project. The list
// of projects takes none.
func projectVerb(verb string) bool {
	return strings.HasPrefix(verb, "projects ") && verb != "projects list" || strings.HasPrefix(verb, "billing projects ")
}

// readsProject is whether c is a read of the project itself, its policy or
// its billing: what State.ProjectReads refuses.
func readsProject(c command) bool {
	return projectVerb(c.verb) && (strings.HasSuffix(c.verb, " describe") || strings.HasSuffix(c.verb, " get-iam-policy"))
}

// checkMade is c's answer, if it is refused because of the project itself:
// there is none, or a read of one just made comes too early. A project being
// deleted answers a describe, a create and a read of its billing alone; what
// Google answers the other verbs there is not known, so they are not
// modelled.
func (st *State) checkMade(c command) error {
	if c.verb == "projects create" || !st.namesProject(c) {
		return nil
	}
	switch {
	case st.World.Unmade:
		return st.errNoProject(c)
	case st.ProjectReadsLeft > 0 && readsProject(c):
		st.ProjectReadsLeft--
		return st.errNoProject(c)
	case st.World.lifecycle() != Active && c.verb != "projects describe" && c.verb != "billing projects describe":
		return notModelledError(c.verb + " names a project that is being deleted, and has no answer for it")
	}
	return nil
}

// ---- The answers ----

var (
	// gcloudProject is gcloud's own check of an ID a project is made with.
	gcloudProject = regexp.MustCompile(`^[a-z][a-z0-9-]{5,29}$`)
	// restrictedWords are the words Google's pages name that a project's ID
	// may not hold. They say there are more.
	restrictedWords = regexp.MustCompile(`google|ssl|undefined|null`)
)

// createProject is projects create.
func (st *State) createProject(c command) error {
	id := c.pos[0]
	switch {
	case !gcloudProject.MatchString(id):
		return notModelledError("gcloud itself refuses the project's ID")
	case strings.HasSuffix(id, "-") || restrictedWords.MatchString(id):
		return errInvalid("Request contains an invalid argument.")
	case !st.World.CreateProject():
		return &apiError{text: CreateTaken}
	}
	st.ProjectMade, st.ProjectReadsLeft = true, st.ProjectReads
	return nil
}

// listBilling is billing accounts list, whose filter gcloud applies itself:
// the accounts the caller sees that are open, a line for each.
func (w World) listBilling() string {
	var out strings.Builder
	for _, a := range w.BillingAccounts {
		if a.Open && !a.Hidden {
			out.WriteString(a.ID + "\t" + a.Name + "\n")
		}
	}
	return out.String()
}

// seesBilling is whether the caller sees any billing account, open or not.
func (w World) seesBilling() bool {
	return slices.ContainsFunc(w.BillingAccounts, func(a BillingAccount) bool { return !a.Hidden })
}

// filterWarning is what gcloud prints on standard error, and exits 0, when no
// item it fetched holds the filter's key, there being none.
const filterWarning = "WARNING: The following filter keys were not present in any resource : open " + Marker + "\n"

// describeBilling is billing projects describe: whether billing is enabled,
// as Python writes a boolean, and the linked account's name, empty for none.
func (st *State) describeBilling() (string, error) {
	w := st.World
	if w.Billing == "" || w.lifecycle() != Active {
		return "False\t\n", nil
	}
	if w.billingAccount(w.Billing) < 0 {
		return "", notModelledError("the project is linked to a billing account the world does not hold")
	}
	enabled := "False"
	switch {
	case st.BillingReadsLeft > 0:
		st.BillingReadsLeft--
	case w.BillingEnabled():
		enabled = "True"
	}
	return enabled + "\tbillingAccounts/" + w.Billing + "\n", nil
}

// linkBilling is billing projects link. It prints the project's billing as
// Google answers it, and is done, exit 0, whether or not billing is enabled:
// gcloud does not look.
func (st *State) linkBilling(c command) (string, error) {
	w := &st.World
	id := c.flags["--billing-account"]
	i := w.billingAccount(id)
	if i < 0 {
		return "", notModelledError("the link names a billing account the world does not hold")
	}
	switch a := w.BillingAccounts[i]; {
	case a.Refuses || a.Hidden:
		// The account is what refuses, and the project is what it names.
		return "", errInstance(w.Project)
	case a.Full:
		return "", &apiError{status: "FAILED_PRECONDITION", text: "Precondition check failed.", detail: []string{
			"- '@type': type.googleapis.com/google.rpc.QuotaFailure",
			"  violations:",
			"  - description: 'Cloud billing quota exceeded: https://support.google.com/code/contact/billing_quota_increase'",
			"    subject: billingAccounts/" + id,
		}}
	}
	if w.Billing != id {
		st.BillingReadsLeft = st.BillingReads
	}
	w.LinkBilling(id)
	enabled := "false"
	if st.BillingReadsLeft == 0 && w.BillingEnabled() {
		enabled = "true"
	}
	return "billingAccountName: billingAccounts/" + id + "\nbillingEnabled: " + enabled +
		"\nname: projects/" + w.Project + "/billingInfo\nprojectId: " + w.Project + "\n", nil
}

// billedAPIs are the services the blocks enable that Google refuses to
// enable without billing, by public reports: it publishes no list.
var billedAPIs = []string{"artifactregistry.googleapis.com", "compute.googleapis.com", "container.googleapis.com"}

// checkBilling refuses to enable api where that needs billing and the
// project's is not enabled: "is not found" with no link, or one that is not
// settled, and "is not open" with a link to an account that is closed. A
// world that names no billing account, whose project the fake did not make,
// models no billing, and enables every API.
func (st *State) checkBilling(api string) error {
	w := st.World
	if !st.ProjectMade && len(w.BillingAccounts) == 0 && w.Billing == "" || !slices.Contains(billedAPIs, api) {
		return nil
	}
	why, code, reason := "found", "390001", "UREQ_PROJECT_BILLING_NOT_FOUND"
	switch i := w.billingAccount(w.Billing); {
	case w.Billing != "" && i < 0:
		return notModelledError("the project is linked to a billing account the world does not hold")
	case w.Billing != "" && !w.BillingAccounts[i].Open:
		why, code, reason = "open", "390002", "UREQ_PROJECT_BILLING_NOT_OPEN"
	case w.Billing != "" && st.BillingReadsLeft == 0:
		return nil
	}
	return &apiError{status: "FAILED_PRECONDITION",
		text: "Billing account for project '" + w.Number + "' is not " + why + ". Billing must be enabled for activation of service(s) '" + api + "' to proceed.",
		detail: []string{
			"- '@type': type.googleapis.com/google.rpc.PreconditionFailure",
			"  violations:",
			"  - subject: ?error_code=" + code + "&project=" + w.Number + "&services=" + api,
			"    type: googleapis.com/billing-enabled",
			"- '@type': type.googleapis.com/google.rpc.ErrorInfo",
			"  domain: serviceusage.googleapis.com/billing-enabled",
			"  metadata:",
			"    project: '" + w.Number + "'",
			"    services: " + api,
			"  reason: " + reason,
		}}
}

// addDefaultAccounts is what enabling compute.googleapis.com, or
// container.googleapis.com, which brings it, leaves in a project whose
// organization, if it has one, does not stop it: the default compute account
// and Google's own API account, each an Editor (State.DefaultAccounts).
func (w *World) addDefaultAccounts() {
	email := w.Number + "-compute@developer.gserviceaccount.com"
	if _, ok := w.Accounts[email]; !ok {
		if w.Accounts == nil {
			w.Accounts = map[string]Account{}
		}
		w.Accounts[email] = Account{ID: w.Number + "-compute", UID: strconv.Itoa(w.NextUID), DisplayName: "Compute Engine default service account"}
		w.NextUID++
	}
	w.Grant("", "roles/editor", "serviceAccount:"+email, nil)
	w.Grant("", "roles/editor", "serviceAccount:"+w.Number+"@cloudservices.gserviceaccount.com", nil)
}
