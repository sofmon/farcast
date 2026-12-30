package gcloudtest

import (
	"slices"
	"strings"
	"testing"
)

const (
	firstBilling  = "010101-F0FFF0-10XX01"
	secondBilling = "0A0B0C-0D0E0F-1A1B1C"
)

// The invocations a block makes for its project and its billing.
const (
	describeState   = "projects describe " + testProject + " --format=value(lifecycleState) --quiet"
	describeNumber  = "projects describe " + testProject + " --format=value(projectNumber) --quiet"
	describeBilling = "billing projects describe " + testProject + " --format=value(billingEnabled,billingAccountName) --quiet"
	listBilling     = "billing accounts list --filter=open=true --format=value(name.basename(),displayName) --quiet"
	createProject   = "projects create " + testProject + " --no-enable-cloud-apis --quiet"
	linkFirst       = "billing projects link " + testProject + " --billing-account=" + firstBilling + " --quiet"
	linkSecond      = "billing projects link " + testProject + " --billing-account=" + secondBilling + " --quiet"
)

// enable is the enabling of api.
func enable(api string) string {
	return "services enable " + api + " --project=" + testProject + " --quiet"
}

// refusedWith runs line, failing t unless it exits 1, prints nothing, changes
// nothing, and its error line is gcloud's for verb with want after it.
func refusedWith(t *testing.T, st *State, line, verb, want string) string {
	t.Helper()
	before := st.World.Key()
	out, errOut, code := do(st, line, nil)
	if code != 1 || out != "" || !strings.HasPrefix(errOut, "ERROR: (gcloud."+strings.ReplaceAll(verb, " ", ".")+") "+want) {
		t.Errorf("%s: exit %d %q %q, want %q", line, code, out, errOut, want)
	}
	for l := range strings.Lines(errOut) {
		if !strings.HasSuffix(l, " "+Marker+"\n") {
			t.Errorf("%s: a line does not end with the marker: %q", line, l)
		}
	}
	if st.World.Key() != before {
		t.Errorf("%s: a refusal changed the world", line)
	}
	return errOut
}

// billed is a state of a project linked to no billing account, in a world
// that names accounts.
func billed(accounts ...BillingAccount) State {
	w := NewWorld(testProject, testNumber)
	w.BillingAccounts = accounts
	return State{World: w}
}

// While the project is not made, every verb that names it is refused, and
// changes nothing: in gcloud's words for an instance that may not exist,
// which hold no PERMISSION_DENIED, where gcloud's client words a 403 so, and
// PERMISSION_DENIED for the others. What names nothing of the project's is
// answered. Every verb has a row here, or its own answer.
func TestAProjectThatIsNotMadeRefusesWhatNamesIt(t *testing.T) {
	const (
		sa     = " x0000001@probe-project-1.iam.gserviceaccount.com --project=probe-project-1"
		policy = " --flatten=bindings[].members --format=value(bindings.role,bindings.members) --quiet"
		bind   = " --member=user:a@example.com --role=roles/viewer --condition=None --quiet"
		pool   = " pool1234 --location=global --project=probe-project-1"
		prov   = " prov1234 --workload-identity-pool=pool1234 --location=global --project=probe-project-1"
	)
	instance := func(of string) string {
		return "[" + Caller + "] does not have permission to access projects instance [" + of + "] (or it may not exist): The caller does not have permission"
	}
	const denied = "PERMISSION_DENIED: The caller does not have permission"
	rows := map[string]struct{ line, want string }{
		"projects describe":                                 {describeState, instance(testProject)},
		"billing projects describe":                         {describeBilling, instance(testProject)},
		"billing projects link":                             {linkFirst, instance(testProject)},
		"projects get-iam-policy":                           {"projects get-iam-policy probe-project-1" + policy, instance(testProject + ":getIamPolicy")},
		"projects add-iam-policy-binding":                   {"projects add-iam-policy-binding probe-project-1" + bind, instance(testProject + ":getIamPolicy")},
		"projects remove-iam-policy-binding":                {"projects remove-iam-policy-binding probe-project-1" + bind, instance(testProject + ":getIamPolicy")},
		"services list":                                     {"services list --enabled --project=probe-project-1 --format=value(config.name) --quiet", instance(testProject)},
		"services enable":                                   {enable("iam.googleapis.com"), denied},
		"compute addresses describe":                        {"compute addresses describe a --region=europe-west4 --format=value(networkTier,addressType,status,address) --project=probe-project-1 --quiet", denied},
		"compute addresses create":                          {"compute addresses create a --region=europe-west4 --network-tier=STANDARD --project=probe-project-1 --quiet", denied},
		"compute addresses delete":                          {"compute addresses delete a --region=europe-west4 --project=probe-project-1 --quiet", denied},
		"iam roles describe":                                {"iam roles describe mine --project=probe-project-1 --flatten=includedPermissions --format=value(includedPermissions) --quiet", denied},
		"iam service-accounts list":                         {"iam service-accounts list --project=probe-project-1 --format=value(email) --quiet", instance(testProject)},
		"iam service-accounts describe":                     {"iam service-accounts describe" + sa + " --quiet", denied},
		"iam service-accounts create":                       {"iam service-accounts create x0000001 --project=probe-project-1 --quiet", denied},
		"iam service-accounts delete":                       {"iam service-accounts delete" + sa + " --quiet", denied},
		"iam service-accounts get-iam-policy":               {"iam service-accounts get-iam-policy" + sa + policy, denied},
		"iam service-accounts add-iam-policy-binding":       {"iam service-accounts add-iam-policy-binding" + sa + bind, denied},
		"iam service-accounts remove-iam-policy-binding":    {"iam service-accounts remove-iam-policy-binding" + sa + bind, denied},
		"iam workload-identity-pools describe":              {"iam workload-identity-pools describe" + pool + " --format=value(state) --quiet", denied},
		"iam workload-identity-pools create":                {"iam workload-identity-pools create" + pool + " --quiet", denied},
		"iam workload-identity-pools delete":                {"iam workload-identity-pools delete" + pool + " --quiet", denied},
		"iam workload-identity-pools providers describe":    {"iam workload-identity-pools providers describe" + prov + " --format=value(state) --quiet", denied},
		"iam workload-identity-pools providers create-x509": {"iam workload-identity-pools providers create-x509" + prov + " --trust-store-config-path=t --attribute-mapping=google.subject=a --attribute-condition=true --quiet", denied},
		"iam workload-identity-pools providers update-x509": {"iam workload-identity-pools providers update-x509" + prov + " --trust-store-config-path=t --quiet", denied},
		"iam workload-identity-pools providers delete":      {"iam workload-identity-pools providers delete" + prov + " --quiet", denied},
		"iam workload-identity-pools providers list":        {"iam workload-identity-pools providers list --workload-identity-pool=pool1234 --location=global --project=probe-project-1 --format=value(name.basename(),state) --quiet", denied},
	}
	for _, taken := range []bool{false, true} {
		st := State{World: NewUnmadeWorld(testProject, testNumber, BillingAccount{ID: firstBilling, Open: true}), IAMNeedsItsAPI: true}
		st.World.Taken = taken
		for _, verb := range Verbs() {
			row, ok := rows[verb]
			switch {
			case ok:
				refusedWith(t, &st, row.line, verb, row.want)
			case verb != "projects create" && verb != "projects list" && verb != "billing accounts list":
				t.Errorf("%s has no row", verb)
			}
		}
		if len(st.Unmodelled) != 0 {
			t.Errorf("not modelled: %v", st.Unmodelled)
		}
		if got := mustDo(t, &st, listBilling, nil, 0); got != firstBilling+"\t\n" {
			t.Errorf("the billing accounts, with no project: %q", got)
		}
		if got := mustDo(t, &st, "projects list --limit=1 --format=value(projectId) --quiet", nil, 0); got != "" {
			t.Errorf("the projects, with none made: %q", got)
		}
		mustDo(t, &st, "iam roles describe roles/viewer --flatten=includedPermissions --format=value(includedPermissions) --quiet", nil, 0)
	}
}

// A create makes the project with the caller its one Owner and the world's
// number, linked to no billing account, with no API and holding nothing. A
// second create of the ID, the caller's own, is refused in the words for an
// ID another project has, as is a create of one that is taken.
func TestProjectsCreate(t *testing.T) {
	st := State{World: NewUnmadeWorld(testProject, testNumber, BillingAccount{ID: firstBilling, Open: true}), Snapshots: true}
	if out := mustDo(t, &st, createProject, nil, 0); out != "" {
		t.Errorf("a create prints %q", out)
	}
	want := NewWorld(testProject, testNumber)
	want.BillingAccounts = []BillingAccount{{ID: firstBilling, Open: true}}
	if st.World.Key() != want.Key() {
		t.Errorf("the world after a create:\n%s\nwant\n%s", st.World.Key(), want.Key())
	}
	if len(st.History) != 1 || !st.Log[0].Mutated {
		t.Errorf("a create is not a change: %d snapshots", len(st.History))
	}
	for line, answer := range map[string]string{describeState: "ACTIVE\n", describeNumber: testNumber + "\n", describeBilling: "False\t\n",
		"services list --enabled --project=probe-project-1 --format=value(config.name) --quiet": ""} {
		if got := mustDo(t, &st, line, nil, 0); got != answer {
			t.Errorf("%s: %q, want %q", line, got, answer)
		}
	}
	refusedWith(t, &st, createProject, "projects create", CreateTaken+" "+Marker)

	taken := State{World: NewUnmadeWorld(testProject, testNumber)}
	taken.World.Taken = true
	refusedWith(t, &taken, createProject, "projects create", CreateTaken+" "+Marker)
	refusedWith(t, &taken, describeState, "projects describe", "["+Caller+"] does not have permission")

	// What the world held before the create is not the project's.
	st = State{World: NewWorld(testProject, testNumber)}
	st.World.APIs = []string{"iam.googleapis.com"}
	st.World.Unmade = true
	mustDo(t, &st, "projects create probe-project-1 --no-enable-cloud-apis --quiet", nil, 0)
	if len(st.World.APIs) != 0 {
		t.Errorf("a new project has %v on", st.World.APIs)
	}
}

// Google refuses an ID that ends in a hyphen or holds a word its pages name;
// one that gcloud itself refuses is not modelled.
func TestProjectsCreateRefusesABadID(t *testing.T) {
	for id, want := range map[string]int{"abcdef-": 1, "a0google": 1, "wwwssl00": 1, "nullable": 1, "isundefined": 1, "abcde": 2, "Abcdefg": 2, "0abcdef": 2,
		"a123456789012345678901234567890": 2, "abcdef": 0, "a12345678901234567890123456789": 0} {
		st := State{World: NewUnmadeWorld(id, testNumber)}
		_, errOut, code := do(&st, "projects create "+id+" --no-enable-cloud-apis --quiet", nil)
		if code != want || (code == 1 && !strings.HasPrefix(errOut, "ERROR: (gcloud.projects.create) INVALID_ARGUMENT: ")) || st.World.Unmade != (want != 0) {
			t.Errorf("%q: exit %d %q, want %d", id, code, errOut, want)
		}
	}
}

// A project shut down is still described, as DELETE_REQUESTED, with its
// number, its billing disconnected and its ID taken; the fake has no answer
// for another verb there. After 30 days it is gone: the caller finds none,
// and its ID is taken for good.
func TestAProjectShutDown(t *testing.T) {
	st := billed(BillingAccount{ID: firstBilling, Open: true})
	mustDo(t, &st, linkFirst, nil, 0)
	if !st.World.ShutDownProject() || st.World.ShutDownProject() || st.World.Billing != "" {
		t.Fatal("an active project shuts down once, and is linked to no billing account then")
	}
	for line, want := range map[string]string{describeState: "DELETE_REQUESTED\n", describeNumber: testNumber + "\n", describeBilling: "False\t\n"} {
		if got := mustDo(t, &st, line, nil, 0); got != want {
			t.Errorf("%s: %q, want %q", line, got, want)
		}
	}
	refusedWith(t, &st, createProject, "projects create", CreateTaken)
	for _, line := range []string{linkFirst, enable("iam.googleapis.com"), "iam service-accounts list --project=probe-project-1 --format=value(email) --quiet"} {
		mustDo(t, &st, line, nil, 2)
	}
	st.World.Advance(29)
	mustDo(t, &st, describeState, nil, 0)
	st.World.Advance(1)
	refusedWith(t, &st, describeState, "projects describe", "["+Caller+"] does not have permission")
	refusedWith(t, &st, createProject, "projects create", CreateTaken)
	st.World.Advance(400)
	refusedWith(t, &st, createProject, "projects create", CreateTaken)
	if len(st.World.Policy) != 0 || len(st.World.BillingAccounts) != 1 {
		t.Errorf("the project is not gone, or its billing account is: %s", st.World.Key())
	}
}

// A list names the open billing accounts the caller may see, in the world's
// order, an ID, a tab and the name on a line, the name as it is: a tab, a
// line break and control bytes in it stand raw. With none open it is empty,
// exit 0; with none to see at all gcloud also warns of the filter.
func TestBillingAccountsList(t *testing.T) {
	odd := "A\tB\nC\x1b[31m\u009b\x7f 100% \\ $(x)"
	st := billed(BillingAccount{ID: secondBilling, Name: odd, Open: true}, BillingAccount{ID: "111111-111111-111111", Name: "closed"},
		BillingAccount{ID: "222222-222222-222222", Open: true, Hidden: true}, BillingAccount{ID: firstBilling, Open: true, Refuses: true, Full: true})
	out, errOut, code := do(&st, listBilling, nil)
	if want := secondBilling + "\t" + odd + "\n" + firstBilling + "\t\n"; code != 0 || out != want || errOut != "" {
		t.Errorf("the list: exit %d %q %q, want %q", code, out, errOut, want)
	}
	for name, c := range map[string]struct {
		accounts []BillingAccount
		warns    bool
	}{
		"none":        {nil, true},
		"none seen":   {[]BillingAccount{{ID: firstBilling, Open: true, Hidden: true}}, true},
		"none open":   {[]BillingAccount{{ID: firstBilling, Name: "closed"}}, false},
		"one is open": {[]BillingAccount{{ID: firstBilling, Name: "closed"}, {ID: secondBilling, Open: true}}, false},
	} {
		st := State{World: NewUnmadeWorld(testProject, testNumber, c.accounts...)}
		out, errOut, code := do(&st, listBilling, nil)
		if code != 0 || (out == "") != (name != "one is open") || (errOut == filterWarning) != c.warns || (!c.warns && errOut != "") {
			t.Errorf("%s: exit %d %q %q", name, code, out, errOut)
		}
	}
}

// A link sets the billing account, in place of another, and prints what
// Google answers; the project's billing then reads True and the account's
// name. To a closed account it is done all the same, exit 0, and reads False
// with the name. A link the world has no account for is not modelled.
func TestBillingLinkAndDescribe(t *testing.T) {
	st := billed(BillingAccount{ID: firstBilling, Open: true}, BillingAccount{ID: secondBilling})
	if got := mustDo(t, &st, describeBilling, nil, 0); got != "False\t\n" {
		t.Errorf("a project with no billing: %q", got)
	}
	if got := mustDo(t, &st, linkFirst, nil, 0); got != "billingAccountName: billingAccounts/"+firstBilling+
		"\nbillingEnabled: true\nname: projects/probe-project-1/billingInfo\nprojectId: probe-project-1\n" {
		t.Errorf("a link prints %q", got)
	}
	if got := mustDo(t, &st, describeBilling, nil, 0); got != "True\tbillingAccounts/"+firstBilling+"\n" {
		t.Errorf("a linked project: %q", got)
	}
	mustDo(t, &st, linkFirst, nil, 0)
	if st.Log[len(st.Log)-1].Mutated {
		t.Error("a link that was there is a change")
	}
	if got := mustDo(t, &st, linkSecond, nil, 0); !strings.Contains(got, "\nbillingEnabled: false\n") {
		t.Errorf("a link to a closed account prints %q", got)
	}
	if got := mustDo(t, &st, describeBilling, nil, 0); got != "False\tbillingAccounts/"+secondBilling+"\n" || st.World.BillingEnabled() {
		t.Errorf("a project linked to a closed account: %q", got)
	}
	mustDo(t, &st, "billing projects link probe-project-1 --billing-account=333333-333333-333333 --quiet", nil, 2)
	st.World.Billing = "333333-333333-333333"
	mustDo(t, &st, describeBilling, nil, 2)
	mustDo(t, &st, enable("compute.googleapis.com"), nil, 2)
}

// A link to an account the caller may not use, or not see, is refused in the
// words for a project that may not exist, naming the project; to a full one,
// Google's precondition, with the quota in a detail line, for the project
// that is linked to it already too, which stays linked.
func TestBillingLinkRefusals(t *testing.T) {
	const denied = "[" + Caller + "] does not have permission to access projects instance [" + testProject + "] (or it may not exist): The caller does not have permission"
	const full = "FAILED_PRECONDITION: Precondition check failed. " + Marker + "\n- '@type': type.googleapis.com/google.rpc.QuotaFailure " + Marker
	for _, a := range []BillingAccount{{Refuses: true}, {Hidden: true}, {Refuses: true, Full: true}} {
		a.ID, a.Open = firstBilling, true
		st := billed(a)
		refusedWith(t, &st, linkFirst, "billing projects link", denied)
	}
	st := billed(BillingAccount{ID: firstBilling, Open: true, FillsAtLink: true}, BillingAccount{ID: secondBilling, Open: true, Full: true})
	if errOut := refusedWith(t, &st, linkSecond, "billing projects link", full); !strings.Contains(errOut, "Cloud billing quota exceeded: https://support.google.com/code/contact/billing_quota_increase") ||
		!strings.Contains(errOut, "subject: billingAccounts/"+secondBilling+" ") {
		t.Errorf("a full account: %q", errOut)
	}
	// The link that takes an account's last place is done, and no other is.
	mustDo(t, &st, linkFirst, nil, 0)
	refusedWith(t, &st, linkFirst, "billing projects link", full)
	if got := mustDo(t, &st, describeBilling, nil, 0); got != "True\tbillingAccounts/"+firstBilling+"\n" {
		t.Errorf("a project linked to a full account: %q", got)
	}
	// An account that closes between the list and the link.
	st = billed(BillingAccount{ID: firstBilling, Open: true, ClosesAtLink: true})
	before := st.World.BillingAccounts
	if got := mustDo(t, &st, listBilling, nil, 0); got != firstBilling+"\t\n" {
		t.Errorf("the list before it closes: %q", got)
	}
	mustDo(t, &st, linkFirst, nil, 0)
	if got := mustDo(t, &st, describeBilling, nil, 0) + mustDo(t, &st, listBilling, nil, 0); got != "False\tbillingAccounts/"+firstBilling+"\n" {
		t.Errorf("the account after it closed: %q", got)
	}
	if !before[0].Open {
		t.Error("a link changed the slice the test holds")
	}
}

// After a create, ProjectReads reads of the project are refused as if it
// were not there, while its link is not; after a link that changed the
// account, BillingReads reads of its billing name it and say it is not
// enabled, and an API that needs billing is refused with them. A link that
// was there does not start the count again.
func TestReadsThatComeTooEarly(t *testing.T) {
	st := State{World: NewUnmadeWorld(testProject, testNumber, BillingAccount{ID: firstBilling, Open: true}, BillingAccount{ID: secondBilling, Open: true}),
		ProjectReads: 3, BillingReads: 2}
	mustDo(t, &st, createProject, nil, 0)
	refusedWith(t, &st, describeState, "projects describe", "["+Caller+"] does not have permission")
	refusedWith(t, &st, describeBilling, "billing projects describe", "["+Caller+"] does not have permission")
	if got := mustDo(t, &st, linkFirst, nil, 0); !strings.Contains(got, "\nbillingEnabled: false\n") {
		t.Errorf("a link that is not settled prints %q", got)
	}
	refusedWith(t, &st, describeNumber, "projects describe", "["+Caller+"] does not have permission")
	mustDo(t, &st, describeState, nil, 0)
	notYet, settled := "False\tbillingAccounts/"+firstBilling+"\n", "True\tbillingAccounts/"+firstBilling+"\n"
	read := func(want string) {
		t.Helper()
		if got := mustDo(t, &st, describeBilling, nil, 0); got != want {
			t.Errorf("the billing: %q, want %q", got, want)
		}
	}
	read(notYet)
	mustDo(t, &st, linkFirst, nil, 0)
	refusedWith(t, &st, enable("compute.googleapis.com"), "services enable", "FAILED_PRECONDITION: Billing account for project '"+testNumber+"' is not found.")
	read(notYet)
	read(settled)
	mustDo(t, &st, enable("compute.googleapis.com"), nil, 0)
	mustDo(t, &st, linkFirst, nil, 0)
	read(settled)
	mustDo(t, &st, linkSecond, nil, 0)
	read("False\tbillingAccounts/" + secondBilling + "\n")
	if st.Log[len(st.Log)-1].Mutated {
		t.Error("a read is a change")
	}
}

// Where billing is modelled, Google refuses to enable container, compute and
// artifactregistry until the project's billing is enabled: "is not found"
// with no billing account, "is not open" with one that is closed. Another
// API, and one that is on already, enables without; and a world that names no
// billing account models none, unless the fake made its project.
func TestAPIsThatNeedBilling(t *testing.T) {
	needs := []string{"container.googleapis.com", "compute.googleapis.com", "artifactregistry.googleapis.com"}
	unmade := State{World: NewUnmadeWorld(testProject, testNumber)}
	mustDo(t, &unmade, createProject, nil, 0)
	for name, st := range map[string]State{"an account it is not linked to": billed(BillingAccount{ID: firstBilling, Open: true}), "a made project with no account to see": unmade} {
		t.Run(name, func(t *testing.T) {
			for _, api := range needs {
				errOut := refusedWith(t, &st, enable(api), "services enable", "FAILED_PRECONDITION: Billing account for project '"+testNumber+
					"' is not found. Billing must be enabled for activation of service(s) '"+api+"' to proceed.")
				if !strings.Contains(errOut, "reason: UREQ_PROJECT_BILLING_NOT_FOUND ") || !strings.Contains(errOut, "error_code=390001&") {
					t.Errorf("%s: %q", api, errOut)
				}
			}
			mustDo(t, &st, enable("cloudapis.googleapis.com"), nil, 0)
			mustDo(t, &st, enable("storage.googleapis.com"), nil, 0)
		})
	}
	st := billed(BillingAccount{ID: firstBilling, Open: true}, BillingAccount{ID: secondBilling})
	mustDo(t, &st, linkFirst, nil, 0)
	mustDo(t, &st, enable(needs[0]), nil, 0)
	mustDo(t, &st, linkSecond, nil, 0)
	mustDo(t, &st, enable(needs[0]), nil, 0)
	if errOut := refusedWith(t, &st, enable(needs[1]), "services enable", "FAILED_PRECONDITION: Billing account for project '"+testNumber+"' is not open."); !strings.Contains(errOut, "reason: UREQ_PROJECT_BILLING_NOT_OPEN ") {
		t.Errorf("a closed account: %q", errOut)
	}
	st = State{World: NewWorld(testProject, testNumber)}
	for _, api := range needs {
		mustDo(t, &st, enable(api), nil, 0)
	}
	if len(st.World.Accounts) != 0 {
		t.Errorf("an API enabled made accounts: %v", st.World.Accounts)
	}
}

// With DefaultAccounts, enabling the Compute or the Kubernetes Engine API
// makes the default compute account, and grants it and Google's own API account
// Editor, once.
func TestDefaultAccounts(t *testing.T) {
	st := State{World: NewWorld(testProject, testNumber), DefaultAccounts: true}
	mustDo(t, &st, enable("storage.googleapis.com"), nil, 0)
	if len(st.World.Accounts) != 0 {
		t.Error("another API made an account")
	}
	mustDo(t, &st, enable("container.googleapis.com"), nil, 0)
	const email = testNumber + "-compute@developer.gserviceaccount.com"
	if a, ok := st.World.Accounts[email]; !ok || a.UID == "" || !st.World.Holds("", "roles/editor", "serviceAccount:"+email) ||
		!st.World.Holds("", "roles/editor", "serviceAccount:"+testNumber+"@cloudservices.gserviceaccount.com") {
		t.Errorf("the default accounts: %s", st.World.Key())
	}
	other, _ := st.World.CreateAccount("other001")
	if st.World.Accounts[other].UID == st.World.Accounts[email].UID {
		t.Error("two accounts have one unique ID")
	}
	before := st.World.Clone()
	mustDo(t, &st, enable("container.googleapis.com"), nil, 0)
	if st.World.Key() != before.Key() {
		t.Error("an API that is on made something")
	}
	mustDo(t, &st, enable("compute.googleapis.com"), nil, 0)
	if !slices.Equal(sortedKeys(st.World.Accounts), sortedKeys(before.Accounts)) || flatten(st.World.Policy) != flatten(before.Policy) {
		t.Error("the second of the two APIs made the accounts again")
	}
}

// A refusal that is Applied carries the invocation out and reports it as
// failed: the world changes, with its snapshot, and the log says both. A
// message's further lines are detail lines, each with the marker, and a crash
// of gcloud's is printed with no command's name. One that cannot be carried
// out gives its own answer, and one that is not Applied changes nothing.
func TestARefusalThatIsApplied(t *testing.T) {
	st := State{World: NewUnmadeWorld(testProject, testNumber, BillingAccount{ID: firstBilling, Open: true, FillsAtLink: true}), Snapshots: true, Refusals: []Refusal{
		{Verb: "projects create", Times: 1, Message: Denied},
		{Verb: "projects create", Message: CreateTimedOut, Applied: true},
		{Verb: "billing projects link", Message: "UNAVAILABLE: try again\n  more: 1", Applied: true},
	}}
	refusedWith(t, &st, createProject, "projects create", "PERMISSION_DENIED: The caller does not have permission. This command is authenticated as "+Caller+" ")
	if out, errOut, code := do(&st, createProject, nil); code != 1 || out != "" || errOut != "ERROR: "+CreateTimedOut+" "+Marker+"\n" {
		t.Errorf("a create that timed out: exit %d %q %q", code, out, errOut)
	}
	if last := st.Log[1]; st.World.Unmade || !last.Refused || !last.Mutated || last.Code != 1 || len(st.History) != 1 || st.History[0].Key() != st.World.Key() {
		t.Errorf("a create that is applied: %+v, %d snapshots", last, len(st.History))
	}
	refusedWith(t, &st, createProject, "projects create", CreateTaken)
	if out, errOut, code := do(&st, linkFirst, nil); code != 1 || out != "" || errOut != "ERROR: (gcloud.billing.projects.link) UNAVAILABLE: try again "+Marker+"\n  more: 1 "+Marker+"\n" {
		t.Errorf("a link that is applied: exit %d %q %q", code, out, errOut)
	}
	if got := mustDo(t, &st, describeBilling, nil, 0); got != "True\tbillingAccounts/"+firstBilling+"\n" {
		t.Errorf("the billing after it: %q", got)
	}
	refusedWith(t, &st, linkFirst, "billing projects link", "FAILED_PRECONDITION: Precondition check failed.")
	if used := []int{st.Refusals[0].Used, st.Refusals[1].Used, st.Refusals[2].Used}; !slices.Equal(used, []int{1, 2, 2}) {
		t.Errorf("the refusals were used %v times", used)
	}
}

// What a world and a state say of a project not made, its billing and early
// reads is absent from one that says none of it, so that a world's key is
// what it was before; an active project's key does not depend on how its
// state is written; and a clone shares nothing with its world.
func TestTheNewFieldsKeepWorldsAsTheyAre(t *testing.T) {
	w := NewWorld(testProject, testNumber)
	key := w.Key()
	for _, name := range []string{"unmade", "taken", "lifecycle", "shutDownDay", "billing"} {
		if strings.Contains(key, `"`+name) {
			t.Errorf("a world with none names %s: %s", name, key)
		}
	}
	w.Lifecycle = Active
	if w.Key() != key {
		t.Error("ACTIVE is not the default state")
	}
	w.BillingAccounts = []BillingAccount{{ID: firstBilling, Open: true}, {ID: secondBilling}}
	c := w.Clone()
	c.BillingAccounts[0].Open = false
	if !w.BillingAccounts[0].Open || w.Key() == key || !strings.Contains(w.Key(), firstBilling) {
		t.Errorf("the clone shares the accounts, or the key does not hold them: %s", w.Key())
	}
}
