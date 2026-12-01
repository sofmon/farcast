package setupblock

// R14, run: the two Workload Identity counts of Setup's block (D4's "How it
// holds") against the fake's policies, for each member form of the
// project's Kubernetes pool, basic, predefined and custom roles, and a
// binding on the project or on an account; a count other than 0, or
// anything not read, asks y/N, and a no stops the block before it creates
// anything.

import (
	"strconv"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/setupblock/gcloudtest"
)

// countCase is one project the counts are run on: what it holds beyond the
// base world, the refusals it answers with, and the five numbers the block is
// to print: the two counts, the bindings and accounts that rest on a role
// that could not be described, and the policies that could not be read.
type countCase struct {
	name                     string
	seed                     func(t *testing.T, w *gcloudtest.World)
	refusals                 func(w gcloudtest.World) []gcloudtest.Refusal
	n1, u1, n2, u2, unreadNo int
}

// countCases are R14's cases.
func countCases(project string) []countCase {
	pool := "iam.googleapis.com/projects/" + testNumber + "/locations/global/workloadIdentityPools/"
	gke := project + ".svc.id.goog"
	principal := "principal://" + pool + gke + "/subject/ns/apps/sa/worker"
	principalSet := "principalSet://" + pool + gke + "/namespace/apps"
	ksa := "serviceAccount:" + gke + "[apps/worker]"
	const holderID = "holder-account"
	holder := func(w *gcloudtest.World) string {
		e, _ := w.CreateAccount(holderID)
		return e
	}
	by := func(w *gcloudtest.World) string { return w.AccountEmail(bystanderID) }
	custom := func(w *gcloudtest.World, name string, def gcloudtest.RoleDef) string {
		w.Roles[name] = def
		return name
	}
	return []countCase{
		{name: "clean", seed: func(*testing.T, *gcloudtest.World) {}},
		{name: "principal-on-the-project", n1: 1, seed: func(_ *testing.T, w *gcloudtest.World) {
			w.Grant("", "roles/resourcemanager.projectIamAdmin", principal, nil)
		}},
		{name: "principal-set-on-the-project", n1: 1, seed: func(_ *testing.T, w *gcloudtest.World) {
			w.Grant("", "roles/iam.workloadIdentityPoolAdmin", principalSet, nil)
		}},
		{name: "kubernetes-service-account-on-the-project", n1: 1, seed: func(_ *testing.T, w *gcloudtest.World) {
			w.Grant("", "roles/iam.serviceAccountAdmin", ksa, nil)
		}},
		{name: "on-an-account", n1: 1, seed: func(_ *testing.T, w *gcloudtest.World) {
			w.Grant(by(w), "roles/iam.serviceAccountAdmin", ksa, nil)
		}},
		{name: "conditional-binding", n1: 1, seed: func(_ *testing.T, w *gcloudtest.World) {
			w.Grant("", "roles/resourcemanager.projectIamAdmin", ksa, &gcloudtest.Condition{Title: "anything", Expression: "true"})
		}},
		{name: "basic-owner", n1: 1, seed: func(_ *testing.T, w *gcloudtest.World) {
			w.Grant("", "roles/owner", principalSet, nil)
		}},
		{name: "basic-editor-acts-and-no-account-holds-rights", seed: func(_ *testing.T, w *gcloudtest.World) {
			w.Grant("", "roles/editor", ksa, nil)
		}},
		{name: "count-2-bound-on-the-account", n2: 1, seed: func(_ *testing.T, w *gcloudtest.World) {
			h := holder(w)
			w.Grant("", "roles/resourcemanager.projectIamAdmin", "serviceAccount:"+h, nil)
			w.Grant(h, "roles/iam.workloadIdentityUser", ksa, nil)
		}},
		{name: "count-2-bound-on-the-project", n2: 1, seed: func(_ *testing.T, w *gcloudtest.World) {
			h := holder(w)
			w.Grant("", "roles/owner", "serviceAccount:"+h, nil)
			w.Grant("", "roles/iam.serviceAccountTokenCreator", principal, nil)
		}},
		{name: "count-2-rights-held-on-another-account", n2: 1, seed: func(_ *testing.T, w *gcloudtest.World) {
			h := holder(w)
			w.Grant(by(w), "roles/iam.serviceAccountAdmin", "serviceAccount:"+h, nil)
			w.Grant(h, "roles/iam.serviceAccountUser", principalSet, nil)
		}},
		{name: "count-2-basic-role-acts", n2: 1, seed: func(_ *testing.T, w *gcloudtest.World) {
			h := holder(w)
			w.Grant("", "roles/resourcemanager.projectIamAdmin", "serviceAccount:"+h, nil)
			w.Grant(h, "roles/editor", principal, nil)
		}},
		// A key made for the account acts as it: the key admin role, bound
		// to a member of the pool on an account that holds project IAM
		// rights.
		{name: "count-2-key-admin-on-the-account", n2: 1, seed: func(_ *testing.T, w *gcloudtest.World) {
			h := holder(w)
			w.Grant("", "roles/resourcemanager.projectIamAdmin", "serviceAccount:"+h, nil)
			w.Grant(h, "roles/iam.serviceAccountKeyAdmin", ksa, nil)
		}},
		// So does a JWT signed as the account, by a custom role that holds
		// nothing else.
		{name: "count-2-sign-jwt-only", n2: 1, seed: func(_ *testing.T, w *gcloudtest.World) {
			h := holder(w)
			signer := custom(w, "projects/"+project+"/roles/jwtSigner", gcloudtest.RoleDef{Permissions: []string{"iam.serviceAccounts.signJwt"}})
			w.Grant("", "roles/resourcemanager.projectIamAdmin", "serviceAccount:"+h, nil)
			w.Grant(h, signer, principal, nil)
		}},
		// And a blob signed as it, by a role bound on the project.
		{name: "count-2-sign-blob-on-the-project", n2: 1, seed: func(_ *testing.T, w *gcloudtest.World) {
			h := holder(w)
			signer := custom(w, "projects/"+project+"/roles/blobSigner", gcloudtest.RoleDef{Permissions: []string{"iam.serviceAccounts.signBlob"}})
			w.Grant("", "roles/resourcemanager.projectIamAdmin", "serviceAccount:"+h, nil)
			w.Grant("", signer, principalSet, nil)
		}},
		{name: "custom-project-role", n1: 1, seed: func(_ *testing.T, w *gcloudtest.World) {
			r := custom(w, "projects/"+project+"/roles/poolEditor", gcloudtest.RoleDef{Permissions: []string{"iam.workloadIdentityPoolProviders.update"}})
			w.Grant("", r, principal, nil)
		}},
		{name: "custom-roles-for-count-2", n2: 1, seed: func(_ *testing.T, w *gcloudtest.World) {
			h := holder(w)
			setter := custom(w, "projects/"+project+"/roles/iamSetter", gcloudtest.RoleDef{Permissions: []string{"resourcemanager.projects.setIamPolicy"}})
			actor := custom(w, "organizations/1234/roles/actor", gcloudtest.RoleDef{Permissions: []string{"iam.serviceAccounts.getAccessToken"}})
			w.Grant("", setter, "serviceAccount:"+h, nil)
			w.Grant(h, actor, ksa, nil)
		}},
		{name: "unreadable-custom-role", u1: 1, seed: func(_ *testing.T, w *gcloudtest.World) {
			r := custom(w, "organizations/1234/roles/secret", gcloudtest.RoleDef{Unreadable: true})
			w.Grant("", r, principalSet, nil)
		}},
		{name: "unreadable-role-decides-an-account", u1: 1, u2: 1, seed: func(_ *testing.T, w *gcloudtest.World) {
			h := holder(w)
			r := custom(w, "organizations/1234/roles/secret", gcloudtest.RoleDef{Unreadable: true})
			w.Grant("", "roles/resourcemanager.projectIamAdmin", "serviceAccount:"+h, nil)
			w.Grant(h, r, ksa, nil)
		}},
		{name: "unreadable-role-on-the-project-for-an-account-with-rights", u1: 1, u2: 1, seed: func(_ *testing.T, w *gcloudtest.World) {
			h := holder(w)
			r := custom(w, "organizations/1234/roles/secret", gcloudtest.RoleDef{Unreadable: true})
			w.Grant("", "roles/resourcemanager.projectIamAdmin", "serviceAccount:"+h, nil)
			w.Grant("", r, principal, nil)
		}},
		{name: "unreadable-role-held-by-an-account", u2: 1, seed: func(_ *testing.T, w *gcloudtest.World) {
			h := holder(w)
			r := custom(w, "organizations/1234/roles/secret", gcloudtest.RoleDef{Unreadable: true})
			w.Grant("", r, "serviceAccount:"+h, nil)
			w.Grant(h, "roles/iam.workloadIdentityUser", ksa, nil)
		}},
		{name: "custom-role-gone", u1: 1, seed: func(_ *testing.T, w *gcloudtest.World) {
			// A custom role deleted while still bound: its describe answers
			// NOT_FOUND.
			w.Grant("", "projects/"+project+"/roles/gone", principal, nil)
		}},
		{name: "account-policy-unread", unreadNo: 1, seed: func(*testing.T, *gcloudtest.World) {},
			refusals: func(w gcloudtest.World) []gcloudtest.Refusal {
				return []gcloudtest.Refusal{{Verb: "iam service-accounts get-iam-policy", Arg: w.AccountEmail(bystanderID), Message: "PERMISSION_DENIED: no"}}
			}},
		{name: "project-policy-unread", unreadNo: 1, seed: func(*testing.T, *gcloudtest.World) {},
			refusals: func(gcloudtest.World) []gcloudtest.Refusal {
				return []gcloudtest.Refusal{{Verb: "projects get-iam-policy", Message: "PERMISSION_DENIED: no"}}
			}},
		{name: "account-list-unread", unreadNo: 1, seed: func(*testing.T, *gcloudtest.World) {},
			refusals: func(gcloudtest.World) []gcloudtest.Refusal {
				return []gcloudtest.Refusal{{Verb: "iam service-accounts list", Message: "PERMISSION_DENIED: no"}}
			}},
		{name: "pool-member-without-rights", seed: func(_ *testing.T, w *gcloudtest.World) {
			w.Grant("", "roles/viewer", principal, nil)
		}},
		{name: "another-pool-of-the-project", seed: func(_ *testing.T, w *gcloudtest.World) {
			w.Grant("", "roles/resourcemanager.projectIamAdmin", "principal://"+pool+bystanderPool+"/subject/someone", nil)
		}},
		{name: "another-projects-kubernetes-pool", seed: func(_ *testing.T, w *gcloudtest.World) {
			w.Grant("", "roles/resourcemanager.projectIamAdmin", "serviceAccount:other-project.svc.id.goog[apps/worker]", nil)
		}},
	}
}

// creating are the verbs that create or grant.
var creating = []string{
	"iam workload-identity-pools create", "iam workload-identity-pools providers create-x509", "iam service-accounts create",
	"projects add-iam-policy-binding", "iam service-accounts add-iam-policy-binding",
}

// R14: each case prints its two counts exactly, and what was not read in
// full; describes each role it needs once; asks y/N when anything is not 0,
// and then a no stops the block with nothing created (the APIs, enabled
// before the counts, stay enabled); when everything is 0, it asks nothing
// and the setup completes.
func TestCountsCountWhatD4Counts(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	text := tb.blocks["setup"].Text
	for _, c := range countCases(tb.inst.Project) {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			w := baseWorld(t, tb.inst.Project)
			c.seed(t, &w)
			st := deletedModes[0].state(w)
			if c.refusals != nil {
				st.Refusals = c.refusals(w)
			}
			asks := c.n1+c.u1+c.n2+c.u2+c.unreadNo != 0
			answers := []string{"y"}
			if asks {
				answers = append(answers, "n")
			}
			f := gcloudtest.New(t, st)
			res := f.Run(text, answers...)

			for _, want := range []string{
				"Workload Identity count 1, bindings that give a Kubernetes workload of this project rights over providers or IAM policies: " + strconv.Itoa(c.n1),
				"Workload Identity count 2, accounts of this project holding such rights that a Kubernetes workload can act as: " + strconv.Itoa(c.n2),
			} {
				if !strings.Contains(res.Stdout, "\n"+want+"\n") {
					t.Errorf("want %q:\n%s", want, res.Stdout)
				}
			}
			partial := "Workload Identity counts, not read in full: " + strconv.Itoa(c.u1) + " bindings and " + strconv.Itoa(c.u2) +
				" accounts rest on a role that could not be described, and " + strconv.Itoa(c.unreadNo) + " policies could not be read"
			if got := strings.Contains(res.Stdout, "\n"+partial+"\n"); got != (c.u1+c.u2+c.unreadNo != 0) || (!got && strings.Contains(res.Stdout, "not read in full")) {
				t.Errorf("want %q only when something was not read:\n%s", partial, res.Stdout)
			}
			if strings.Contains(res.Stdout, "Workload Identity counts: both 0") == asks {
				t.Errorf("the both-0 line, asked %v:\n%s", asks, res.Stdout)
			}

			log := f.State().Log
			described := map[string]int{}
			for _, call := range log {
				if call.Verb == "iam roles describe" {
					described[strings.Join(call.Args, " ")]++
				}
			}
			for args, n := range described {
				if n > 1 {
					t.Errorf("a role is described %d times: %s", n, args)
				}
			}

			if !asks {
				if res.Code != 0 || res.Prompts != 1 || lastLine(res.Stdout) != setupLineOf(tb.inst, tb.dev) {
					t.Fatalf("all 0: exit %d, %d questions:\n%s", res.Code, res.Prompts, res.Stdout)
				}
				return
			}
			if res.Code != 1 || res.Prompts != 2 || !strings.Contains(res.Stderr, countsStop) {
				t.Fatalf("a no at the counts: exit %d, %d questions:\n%s%s", res.Code, res.Prompts, res.Stdout, res.Stderr)
			}
			for _, call := range log {
				for _, v := range creating {
					if call.Verb == v {
						t.Errorf("after a no at the counts, the block called %s", v)
					}
				}
			}
			want := w.Clone()
			want.APIs = withSetupAPIs(want.APIs)
			sameWorld(t, "after a no at the counts", f.State().World, want)
		})
	}
}

// A yes at the counts' question goes on: the setup completes with the
// counts not 0.
func TestCountsYesGoesOn(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	w := baseWorld(t, tb.inst.Project)
	cs := countCases(tb.inst.Project)
	for _, c := range cs {
		if c.name == "kubernetes-service-account-on-the-project" {
			c.seed(t, &w)
		}
	}
	f := gcloudtest.New(t, deletedModes[0].state(w))
	res := f.Run(tb.blocks["setup"].Text, "y", "y")
	if res.Code != 0 || res.Prompts != 2 || lastLine(res.Stdout) != setupLineOf(tb.inst, tb.dev) {
		t.Fatalf("a yes at the counts: exit %d, %d questions:\n%s", res.Code, res.Prompts, res.Stdout)
	}
	sameWorld(t, "after a yes at the counts", f.State().World, expectSetup(t, w, tb.inst, tb.dev))
}

// The parts that share the counts ask the same question: InstancePart and
// GoogleMadeKey stop at a no with nothing created.
func TestCountsStopThePartsToo(t *testing.T) {
	t.Parallel()
	tb := newTestBlocks(t)
	for _, name := range []string{"part", "google-made-key"} {
		w := baseWorld(t, tb.inst.Project)
		w.Grant("", "roles/iam.serviceAccountAdmin", "serviceAccount:"+tb.inst.Project+".svc.id.goog[apps/worker]", nil)
		f := gcloudtest.New(t, deletedModes[0].state(w))
		res := f.Run(tb.blocks[name].Text, "y", "n")
		if res.Code != 1 || res.Prompts != 2 || !strings.Contains(res.Stderr, countsStop) || strings.Contains(res.Stdout, "Next, in the console:") {
			t.Errorf("%s: exit %d, %d questions:\n%s%s", name, res.Code, res.Prompts, res.Stdout, res.Stderr)
		}
		want := w.Clone()
		want.APIs = withSetupAPIs(want.APIs)
		sameWorld(t, name+" after a no at the counts", f.State().World, want)
	}
}
