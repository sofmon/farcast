package gcloudtest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	testProject = "probe-project-1"
	testNumber  = "123456789012"
)

// files is a readFile over a map.
func files(m map[string]string) func(string) ([]byte, error) {
	return func(p string) ([]byte, error) {
		s, ok := m[p]
		if !ok {
			return nil, errors.New("no such file")
		}
		return []byte(s), nil
	}
}

// do runs one invocation, written as a block writes it (words split on
// spaces, no quoting), against st.
func do(st *State, line string, fs map[string]string) (string, string, int) {
	return st.Exec(strings.Fields(line), files(fs))
}

// mustDo is do, failing t unless the exit code is want.
func mustDo(t *testing.T, st *State, line string, fs map[string]string, want int) string {
	t.Helper()
	out, errOut, code := do(st, line, fs)
	if code != want {
		t.Fatalf("%s: exit %d, want %d: %s", line, code, want, errOut)
	}
	return out
}

// testAnchorPEM is a self-signed CA certificate's PEM; its key is dropped.
func testAnchorPEM(t *testing.T) ([]byte, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "anchor"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), BasicConstraintsValid: true, IsCA: true,
		KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return der, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

// trustStore is a trust store document holding the PEMs as anchors, in
// Google's one-line form.
func trustStore(pems ...string) string {
	s := "trustStore:\n  trustAnchors:\n"
	for _, p := range pems {
		s += "  - pemCertificate: \"" + strings.ReplaceAll(strings.TrimSuffix(p, "\n"), "\n", `\n`) + "\"\n"
	}
	return s
}

// Invocations the blocks never make are not modelled: each exits 2, is
// recorded in Unmodelled, and changes nothing.
func TestInvocationsTheBlocksDoNotMakeAreNotModelled(t *testing.T) {
	for _, line := range []string{
		"iam service-accounts keys create k.json --iam-account=a@probe-project-1.iam.gserviceaccount.com --quiet",
		"iam service-accounts create abcdef1 --project=probe-project-1 --display-name=x --quiet",
		"iam service-accounts create abcdef1 --project=probe-project-1",
		"iam service-accounts create abcdef1 --project probe-project-1 --quiet",
		"iam service-accounts create --project=probe-project-1 --quiet",
		"iam service-accounts create abcdef1 --project=probe-project-1 --quiet --quiet",
		"iam service-accounts create abcdef1 --project=other-project --quiet",
		"iam service-accounts describe 110000000000000001 --project=probe-project-1 --quiet",
		"projects describe probe-project-1 --format=json --quiet",
		"projects describe other-project --format=value(projectNumber) --quiet",
		"projects get-iam-policy probe-project-1 --format=value(bindings.role,bindings.members) --quiet",
		"projects add-iam-policy-binding probe-project-1 --member=user:a@example.com --role=roles/owner --quiet",
		"projects add-iam-policy-binding probe-project-1 --member=user:a@example.com --role=roles/owner --condition=None --condition-from-file=c --quiet",
		"projects add-iam-policy-binding probe-project-1 --member=user:a@example.com --role=roles/unknown --condition=None --quiet",
		"projects remove-iam-policy-binding probe-project-1 --member=user:a@example.com --role=roles/owner --quiet",
		"projects remove-iam-policy-binding probe-project-1 --member=user:a@example.com --role=roles/owner --all=yes --quiet",
		"iam roles describe roles/owner --project=probe-project-1 --flatten=includedPermissions --format=value(includedPermissions) --quiet",
		"iam roles describe projects/probe-project-1/roles/x --flatten=includedPermissions --format=value(includedPermissions) --quiet",
		"iam roles describe roles/notInTheCatalog --flatten=includedPermissions --format=value(includedPermissions) --quiet",
		"iam workload-identity-pools create poolx --location=europe-west1 --project=probe-project-1 --quiet",
		"iam workload-identity-pools create poolx --location=global --project=probe-project-1 --display-name=x --quiet",
		"iam workload-identity-pools providers create-oidc p1234 --location=global --workload-identity-pool=poolx --project=probe-project-1 --quiet",
		"iam workload-identity-pools providers list --workload-identity-pool=poolx --location=global --project=probe-project-1 --quiet",
		"services enable a.googleapis.com b.googleapis.com --project=probe-project-1 --quiet",
		"services disable iam.googleapis.com --project=probe-project-1 --quiet",
		"projects describe probe-project-1 --format=value(projectNumber,lifecycleState) --quiet",
		"projects create probe-project-1 --quiet",
		"projects create probe-project-1 --no-enable-cloud-apis=true --quiet",
		"projects create probe-project-1 --no-enable-cloud-apis --organization=1234 --quiet",
		"projects create other-project --no-enable-cloud-apis --quiet",
		"projects delete probe-project-1 --quiet",
		"billing accounts list --format=value(name.basename(),displayName) --quiet",
		"billing accounts list --filter=open=true --limit=1 --format=value(name.basename(),displayName) --quiet",
		"billing accounts list --filter=open=false --format=value(name.basename(),displayName) --quiet",
		"billing accounts list --filter=open=true --format=value(name,displayName) --quiet",
		"beta billing accounts list --filter=open=true --format=value(name.basename(),displayName) --quiet",
		"billing projects describe probe-project-1 --format=value(billingAccountName,billingEnabled) --quiet",
		"billing projects describe other-project --format=value(billingEnabled,billingAccountName) --quiet",
		"billing projects link other-project --billing-account=010101-F0FFF0-10XX01 --quiet",
		"billing projects link probe-project-1 --account-id=010101-F0FFF0-10XX01 --quiet",
		"billing projects link probe-project-1 --billing-account=010101-F0FFF0-10XX01 --quiet",
		"billing projects link probe-project-1 --quiet",
		"billing projects unlink probe-project-1 --quiet",
		"",
	} {
		st := State{World: NewWorld(testProject, testNumber)}
		before := st.World.Key()
		_, errOut, code := do(&st, line, nil)
		if code != 2 || len(st.Unmodelled) != 1 || !strings.Contains(errOut, Marker) {
			t.Errorf("%q: exit %d, %d recorded", line, code, len(st.Unmodelled))
		}
		if st.World.Key() != before {
			t.Errorf("%q changed the world", line)
		}
	}
}

// Each verb's answers, as the blocks read them: the number, the enabled
// APIs, the accounts, each one a line.
func TestReadsAnswerAsTheBlocksRead(t *testing.T) {
	st := State{World: NewWorld(testProject, testNumber)}
	if out := mustDo(t, &st, "projects describe probe-project-1 --format=value(projectNumber) --quiet", nil, 0); out != testNumber+"\n" {
		t.Errorf("the number: %q", out)
	}
	mustDo(t, &st, "services enable sts.googleapis.com --project=probe-project-1 --quiet", nil, 0)
	mustDo(t, &st, "services enable iam.googleapis.com --project=probe-project-1 --quiet", nil, 0)
	mustDo(t, &st, "services enable iam.googleapis.com --project=probe-project-1 --quiet", nil, 0)
	mustDo(t, &st, "services enable not-an-api --project=probe-project-1 --quiet", nil, 1)
	if out := mustDo(t, &st, "services list --enabled --project=probe-project-1 --format=value(config.name) --quiet", nil, 0); out != "iam.googleapis.com\nsts.googleapis.com\n" {
		t.Errorf("the APIs: %q", out)
	}
	mustDo(t, &st, "iam service-accounts create bbbbbbbb --project=probe-project-1 --quiet", nil, 0)
	mustDo(t, &st, "iam service-accounts create aaaaaaaa --project=probe-project-1 --quiet", nil, 0)
	if _, errOut, code := do(&st, "iam service-accounts create aaaaaaaa --project=probe-project-1 --quiet", nil); code != 1 || !strings.Contains(errOut, "already exists") {
		t.Errorf("a second create: exit %d %s", code, errOut)
	}
	mustDo(t, &st, "iam service-accounts create Bad --project=probe-project-1 --quiet", nil, 1)
	if out := mustDo(t, &st, "iam service-accounts list --project=probe-project-1 --format=value(email) --quiet", nil, 0); out !=
		"aaaaaaaa@probe-project-1.iam.gserviceaccount.com\nbbbbbbbb@probe-project-1.iam.gserviceaccount.com\n" {
		t.Errorf("the accounts: %q", out)
	}
	if a := st.World.Accounts["aaaaaaaa@probe-project-1.iam.gserviceaccount.com"]; a.DisplayName != "" || a.UID == "" {
		t.Errorf("a created account: %+v", a)
	}
	mustDo(t, &st, "iam service-accounts describe nobody@probe-project-1.iam.gserviceaccount.com --project=probe-project-1 --quiet", nil, 1)
}

// Policies: an unconditional and a conditional binding of one role are two
// bindings; an add that is there changes nothing; a removal with
// --condition=None takes the unconditional one alone, with --all every one;
// a removal that matches nothing is refused in gcloud's words. A policy is
// read one role and member a line, conditional bindings included, and an
// empty one as one line of two empty values. A member of this project that
// is no account, or a principal of another number, is refused.
func TestPolicies(t *testing.T) {
	st := State{World: NewWorld(testProject, testNumber)}
	mustDo(t, &st, "iam service-accounts create writer01 --project=probe-project-1 --quiet", nil, 0)
	sa := "serviceAccount:writer01@probe-project-1.iam.gserviceaccount.com"
	cond := map[string]string{"c.yaml": "expression: 'resource.name.startsWith(\"projects/_/buckets/x-\")'\ntitle: 'drawn'\n"}
	add := "projects add-iam-policy-binding probe-project-1 --member=" + sa + " --role=roles/storage.admin "
	mustDo(t, &st, add+"--condition=None --quiet", nil, 0)
	mustDo(t, &st, add+"--condition-from-file=c.yaml --quiet", cond, 0)
	if n := len(st.Log); !st.Log[n-1].Mutated || !st.Log[n-2].Mutated {
		t.Error("a new binding is not a change")
	}
	mustDo(t, &st, add+"--condition-from-file=c.yaml --quiet", cond, 0)
	if st.Log[len(st.Log)-1].Mutated {
		t.Error("a binding that is there changed the policy")
	}
	got := mustDo(t, &st, "projects get-iam-policy probe-project-1 --flatten=bindings[].members --format=value(bindings.role,bindings.members) --quiet", nil, 0)
	if got != "roles/owner\tuser:owner@example.com\nroles/storage.admin\t"+sa+"\nroles/storage.admin\t"+sa+"\n" {
		t.Errorf("the flattened policy: %q", got)
	}
	var conditional *Condition
	for _, b := range st.World.Policy {
		if b.Condition != nil {
			conditional = b.Condition
		}
	}
	if conditional == nil || conditional.Title != "drawn" || conditional.Description != "" || !strings.Contains(conditional.Expression, `"projects/_/buckets/x-"`) {
		t.Errorf("the condition: %+v", conditional)
	}
	rm := "projects remove-iam-policy-binding probe-project-1 --member=" + sa + " --role=roles/storage.admin "
	mustDo(t, &st, rm+"--condition=None --quiet", nil, 0)
	if !st.World.Holds("", "roles/storage.admin", sa) {
		t.Error("--condition=None removed the conditional binding")
	}
	if _, errOut, code := do(&st, rm+"--condition=None --quiet", nil); code != 1 || !strings.Contains(errOut, "not found!") {
		t.Errorf("a removal that matches nothing: exit %d %s", code, errOut)
	}
	mustDo(t, &st, rm+"--all --quiet", nil, 0)
	if st.World.Holds("", "roles/storage.admin", sa) {
		t.Error("--all left a binding")
	}
	for _, bad := range []map[string]string{
		{"c.yaml": "expression: 'true'\n"},
		{"c.yaml": "expression: 'true'\ntitle: 't'\nextra: 1\n"},
		{},
	} {
		mustDo(t, &st, add+"--condition-from-file=c.yaml --quiet", bad, 1)
	}
	sa2 := "writer01@probe-project-1.iam.gserviceaccount.com"
	if got := mustDo(t, &st, "iam service-accounts get-iam-policy "+sa2+" --project=probe-project-1 --flatten=bindings[].members --format=value(bindings.role,bindings.members) --quiet", nil, 0); got != "\t\n" {
		t.Errorf("an empty policy: %q", got)
	}
	principal := "principal://iam.googleapis.com/projects/" + testNumber + "/locations/global/workloadIdentityPools/pool1234/subject/abc"
	bind := "iam service-accounts add-iam-policy-binding " + sa2 + " --project=probe-project-1 --role=roles/iam.workloadIdentityUser --condition=None --quiet --member="
	mustDo(t, &st, bind+principal, nil, 0)
	for _, m := range []string{
		strings.Replace(principal, testNumber, "999", 1),
		"principal://iam.googleapis.com/projects/" + testNumber + "/locations/global/workloadIdentityPools/pool1234",
		"serviceAccount:nobody@probe-project-1.iam.gserviceaccount.com",
		"robot:x",
	} {
		mustDo(t, &st, bind+m, nil, 1)
	}
	mustDo(t, &st, "iam service-accounts add-iam-policy-binding nobody@probe-project-1.iam.gserviceaccount.com --project=probe-project-1 --role=roles/iam.workloadIdentityUser --condition=None --quiet --member="+principal, nil, 1)
}

// A deleted account goes with its policy; a binding elsewhere that names it
// stays, as Google's deleted member form.
func TestADeletedAccountLeavesItsDeletedMember(t *testing.T) {
	w := NewWorld(testProject, testNumber)
	e, _ := w.CreateAccount("gone0001")
	other, _ := w.CreateAccount("kept0001")
	w.Grant("", "roles/viewer", "serviceAccount:"+e, nil)
	w.Grant(other, "roles/iam.serviceAccountUser", "serviceAccount:"+e, nil)
	w.Grant(e, "roles/iam.workloadIdentityUser", "user:owner@example.com", nil)
	uid := w.Accounts[e].UID
	st := State{World: w}
	mustDo(t, &st, "iam service-accounts delete "+e+" --project=probe-project-1 --quiet", nil, 0)
	mustDo(t, &st, "iam service-accounts delete "+e+" --project=probe-project-1 --quiet", nil, 1)
	want := "deleted:serviceAccount:" + e + "?uid=" + uid
	if !st.World.Holds("", "roles/viewer", want) || !st.World.Holds(other, "roles/iam.serviceAccountUser", want) {
		t.Errorf("the deleted account's members: %+v", st.World.Policy)
	}
}

// A deleted pool or provider is DELETED, its ID taken for 30 days: described
// as DELETED or NOT_FOUND by the mode, listed only when the list shows
// deleted ones, refused a second delete, and refused a create of its ID;
// after 30 days it is gone, and its ID free.
func TestSoftDeletedObjects(t *testing.T) {
	der, p := testAnchorPEM(t)
	ts := map[string]string{"ts.yaml": trustStore(p)}
	const (
		pool     = "--workload-identity-pool=pool1234 --location=global --project=probe-project-1 "
		describe = "iam workload-identity-pools providers describe prov1234 " + pool + "--format=value(state) --quiet"
		list     = "iam workload-identity-pools providers list " + pool + "--format=value(name.basename(),state) --quiet"
		poolDesc = "iam workload-identity-pools describe pool1234 --location=global --project=probe-project-1 --format=value(state) --quiet"
		create   = "iam workload-identity-pools providers create-x509 prov1234 --location=global --workload-identity-pool=pool1234 --project=probe-project-1 " +
			"--trust-store-config-path=ts.yaml --attribute-mapping=google.subject=assertion.issuer.dn.cn --attribute-condition=true --quiet"
	)
	for _, mode := range []Describe{DescribeDeleted, DescribeNotFound} {
		for _, shows := range []bool{false, true} {
			st := State{World: NewWorld(testProject, testNumber), DeletedDescribe: mode, ListShowsDeleted: shows}
			mustDo(t, &st, "iam workload-identity-pools create pool1234 --location=global --project=probe-project-1 --quiet", nil, 0)
			mustDo(t, &st, create, ts, 0)
			mustDo(t, &st, "iam workload-identity-pools providers create-x509 prov5678 --location=global --workload-identity-pool=pool1234 --project=probe-project-1 "+
				"--trust-store-config-path=ts.yaml --attribute-mapping=google.subject=assertion.issuer.dn.cn --attribute-condition=true --quiet", ts, 0)
			if got := st.World.Pools["pool1234"].Providers["prov1234"]; got.State != Active || !slices.Equal(got.Anchors[0], der) || got.Condition != "true" {
				t.Fatalf("the provider: %+v", got)
			}
			mustDo(t, &st, "iam workload-identity-pools providers delete prov1234 "+pool+"--quiet", nil, 0)
			out, _, code := do(&st, describe, nil)
			if mode == DescribeDeleted && (code != 0 || out != "DELETED\n") || mode == DescribeNotFound && code != 1 {
				t.Errorf("%s: a deleted provider's describe: exit %d %q", mode, code, out)
			}
			wantList := "prov5678\tACTIVE\n"
			if shows {
				wantList = "prov1234\tDELETED\n" + wantList
			}
			if got := mustDo(t, &st, list, nil, 0); got != wantList {
				t.Errorf("%s: the list %q, want %q", mode, got, wantList)
			}
			// A list that lags still names it as it was; without the lag it
			// does not, whatever was deleted.
			st.ListLag = 1
			if got := mustDo(t, &st, list, nil, 0); got != "prov1234\tACTIVE\nprov5678\tACTIVE\n" {
				t.Errorf("%s: the lagging list %q", mode, got)
			}
			st.ListLag = 0
			if got := mustDo(t, &st, list, nil, 0); got != wantList {
				t.Errorf("%s: the list after the lag %q, want %q", mode, got, wantList)
			}
			mustDo(t, &st, "iam workload-identity-pools providers delete prov1234 "+pool+"--quiet", nil, 1)
			if _, errOut, code := do(&st, create, ts); code != 1 || !strings.Contains(errOut, "already exists") {
				t.Errorf("%s: a deleted provider's ID created again: exit %d", mode, code)
			}
			mustDo(t, &st, "iam workload-identity-pools delete pool1234 --location=global --project=probe-project-1 --quiet", nil, 0)
			out, _, code = do(&st, poolDesc, nil)
			if mode == DescribeDeleted && (code != 0 || out != "DELETED\n") || mode == DescribeNotFound && code != 1 {
				t.Errorf("%s: a deleted pool's describe: exit %d %q", mode, code, out)
			}
			mustDo(t, &st, "iam workload-identity-pools create pool1234 --location=global --project=probe-project-1 --quiet", nil, 1)
			mustDo(t, &st, create, ts, 1)
			st.World.Advance(29)
			mustDo(t, &st, "iam workload-identity-pools create pool1234 --location=global --project=probe-project-1 --quiet", nil, 1)
			st.World.Advance(1)
			mustDo(t, &st, poolDesc, nil, 1)
			mustDo(t, &st, "iam workload-identity-pools create pool1234 --location=global --project=probe-project-1 --quiet", nil, 0)
			mustDo(t, &st, create, ts, 0)
		}
	}
}

// A Cloud Shell nobody has authorized fails its first calls, whatever they
// ask, and changes nothing with them; an invocation that is not modelled is
// not one of them.
func TestUnauthorized(t *testing.T) {
	const (
		projects = "projects list --limit=1 --format=value(projectId) --quiet"
		create   = "iam workload-identity-pools create pool1234 --location=global --project=probe-project-1 --quiet"
	)
	st := State{World: NewWorld(testProject, testNumber), Unauthorized: 2}
	if _, _, code := do(&st, "projects list --quiet", nil); code != 2 || st.Unauthorized != 2 {
		t.Errorf("an invocation that is not modelled: exit %d, %d left", code, st.Unauthorized)
	}
	for _, line := range []string{projects, create} {
		if out, errOut, code := do(&st, line, nil); code != 1 || out != "" || !strings.Contains(errOut, "active account") {
			t.Errorf("%s: exit %d %q %q", line, code, out, errOut)
		}
	}
	if len(st.World.Pools) != 0 {
		t.Error("a call with no account made a pool")
	}
	if got := mustDo(t, &st, projects, nil, 0); got != testProject+"\n" {
		t.Errorf("the projects: %q", got)
	}
	mustDo(t, &st, create, nil, 0)
}

// A trust store is Google's YAML with one to three anchors, each one PEM
// certificate and nothing else; anything else is refused. An update
// replaces the anchors.
func TestTrustStores(t *testing.T) {
	_, p1 := testAnchorPEM(t)
	der2, p2 := testAnchorPEM(t)
	create := "iam workload-identity-pools providers create-x509 prov1234 --location=global --workload-identity-pool=pool1234 --project=probe-project-1 " +
		"--trust-store-config-path=ts.yaml --attribute-mapping=google.subject=assertion.issuer.dn.cn --attribute-condition=true --quiet"
	for name, doc := range map[string]string{
		"no anchor":     "trustStore:\n  trustAnchors: []\n",
		"four anchors":  trustStore(p1, p1, p1, p1),
		"an extra key":  trustStore(p1) + "  other: 1\n",
		"not YAML":      "trustStore: [\n",
		"two PEMs":      trustStore(p1 + p2),
		"not a PEM":     "trustStore:\n  trustAnchors:\n  - pemCertificate: \"abc\"\n",
		"folded PEM":    "trustStore:\n  trustAnchors:\n  - pemCertificate: \"" + p1 + "\"\n",
		"no trustStore": "trustAnchors: []\n",
	} {
		st := State{World: NewWorld(testProject, testNumber)}
		st.World.Pools = map[string]Pool{"pool1234": {State: Active}}
		if _, _, code := do(&st, create, map[string]string{"ts.yaml": doc}); code != 1 {
			t.Errorf("%s: exit %d", name, code)
		}
	}
	st := State{World: NewWorld(testProject, testNumber)}
	st.World.Pools = map[string]Pool{"pool1234": {State: Active}}
	mustDo(t, &st, create, map[string]string{"ts.yaml": trustStore(p1)}, 0)
	mustDo(t, &st, "iam workload-identity-pools providers update-x509 prov1234 --location=global --workload-identity-pool=pool1234 --project=probe-project-1 --trust-store-config-path=ts.yaml --quiet",
		map[string]string{"ts.yaml": trustStore(p2)}, 0)
	if got := st.World.Pools["pool1234"].Providers["prov1234"].Anchors; len(got) != 1 || !slices.Equal(got[0], der2) {
		t.Error("the update did not replace the anchor")
	}
	mustDo(t, &st, "iam workload-identity-pools providers update-x509 prov9999 --location=global --workload-identity-pool=pool1234 --project=probe-project-1 --trust-store-config-path=ts.yaml --quiet",
		map[string]string{"ts.yaml": trustStore(p2)}, 1)
}

// roles describe answers a predefined or basic role by its name, a custom
// one by its ID and its project's or organization's flag, one permission a
// line; an unreadable one is refused PERMISSION_DENIED, an absent custom
// one NOT_FOUND.
func TestRolesDescribe(t *testing.T) {
	st := State{World: NewWorld(testProject, testNumber)}
	st.World.Roles["projects/other-project/roles/mine"] = RoleDef{Permissions: []string{"a.b.c", "d.e.f"}}
	st.World.Roles["organizations/1234/roles/secret"] = RoleDef{Unreadable: true}
	const tail = " --flatten=includedPermissions --format=value(includedPermissions) --quiet"
	if got := mustDo(t, &st, "iam roles describe roles/iam.serviceAccountUser"+tail, nil, 0); got != "iam.serviceAccounts.actAs\niam.serviceAccounts.get\niam.serviceAccounts.list\n" {
		t.Errorf("a predefined role: %q", got)
	}
	if got := mustDo(t, &st, "iam roles describe mine --project=other-project"+tail, nil, 0); got != "a.b.c\nd.e.f\n" {
		t.Errorf("a custom role: %q", got)
	}
	if _, errOut, code := do(&st, "iam roles describe secret --organization=1234"+tail, nil); code != 1 || !strings.Contains(errOut, "PERMISSION_DENIED") {
		t.Errorf("an unreadable role: exit %d %s", code, errOut)
	}
	if _, errOut, code := do(&st, "iam roles describe gone --project=probe-project-1"+tail, nil); code != 1 || !strings.Contains(errOut, "NOT_FOUND") {
		t.Errorf("an absent custom role: exit %d %s", code, errOut)
	}
}

// A refusal applies to its verb, to the invocations holding its argument,
// the first Times of them, and changes nothing; its message is in the error
// line, with the marker.
func TestRefusalsPerVerb(t *testing.T) {
	st := State{World: NewWorld(testProject, testNumber), Refusals: []Refusal{
		{Verb: "iam service-accounts create", Arg: "second01", Times: 1, Message: "FAILED_PRECONDITION: constraints/iam.disableServiceAccountCreation"},
	}}
	mustDo(t, &st, "iam service-accounts create first001 --project=probe-project-1 --quiet", nil, 0)
	_, errOut, code := do(&st, "iam service-accounts create second01 --project=probe-project-1 --quiet", nil)
	if code != 1 || !strings.Contains(errOut, "constraints/iam.disableServiceAccountCreation") || !strings.Contains(errOut, Marker) ||
		!strings.HasPrefix(errOut, "ERROR: (gcloud.iam.service-accounts.create) ") {
		t.Errorf("the refusal: exit %d %q", code, errOut)
	}
	if _, ok := st.World.Accounts["second01@probe-project-1.iam.gserviceaccount.com"]; ok || !st.Log[1].Refused || st.Refusals[0].Used != 1 {
		t.Error("a refused create created, or was not logged as refused")
	}
	mustDo(t, &st, "iam service-accounts create second01 --project=probe-project-1 --quiet", nil, 0)
}

// With Snapshots, every invocation that changes the world appends the world
// after it, and no other does.
func TestSnapshotsFollowEveryChange(t *testing.T) {
	st := State{World: NewWorld(testProject, testNumber), Snapshots: true}
	mustDo(t, &st, "services enable iam.googleapis.com --project=probe-project-1 --quiet", nil, 0)
	mustDo(t, &st, "services enable iam.googleapis.com --project=probe-project-1 --quiet", nil, 0)
	mustDo(t, &st, "iam service-accounts create first001 --project=probe-project-1 --quiet", nil, 0)
	mustDo(t, &st, "iam service-accounts list --project=probe-project-1 --format=value(email) --quiet", nil, 0)
	if len(st.History) != 2 || st.History[1].Key() != st.World.Key() || len(st.History[0].Accounts) != 0 {
		t.Errorf("%d snapshots", len(st.History))
	}
}

// Verbs is every modelled verb, and every one parses with its required
// flags.
func TestVerbsAreTheSpecs(t *testing.T) {
	if len(Verbs()) != len(specs) || !slices.IsSorted(Verbs()) {
		t.Fatal("Verbs is not every spec, sorted")
	}
	for _, v := range Verbs() {
		if _, ok := specs[v].flags["--quiet"]; ok {
			t.Errorf("%s lists --quiet, which every verb takes", v)
		}
	}
}

// With IAMNeedsItsAPI, every iam invocation of the project's is refused
// PERMISSION_DENIED, in words that name no NOT_FOUND, while the IAM API is
// not enabled, and changes nothing; a roles describe that names nothing of
// the project's is answered; once the API is enabled, the same invocation is
// answered. Without it, the API's state does not matter.
func TestIAMNeedsItsAPI(t *testing.T) {
	const create = "iam service-accounts create first001 --project=probe-project-1 --quiet"
	const roleTail = " --flatten=includedPermissions --format=value(includedPermissions) --quiet"
	st := State{World: NewWorld(testProject, testNumber), IAMNeedsItsAPI: true}
	st.World.APIs = []string{"sts.googleapis.com"}
	st.World.Roles["projects/other-project/roles/mine"] = RoleDef{Permissions: []string{"a.b.c"}}
	before := st.World.Key()
	if got := mustDo(t, &st, "iam roles describe roles/iam.serviceAccountUser"+roleTail, nil, 0); got != "iam.serviceAccounts.actAs\niam.serviceAccounts.get\niam.serviceAccounts.list\n" {
		t.Errorf("a predefined role's describe with the IAM API off: %q", got)
	}
	if got := mustDo(t, &st, "iam roles describe mine --project=other-project"+roleTail, nil, 0); got != "a.b.c\n" {
		t.Errorf("another project's custom role's describe with the IAM API off: %q", got)
	}
	for _, line := range []string{create, "iam service-accounts list --project=probe-project-1 --format=value(email) --quiet",
		"iam workload-identity-pools describe pool1234 --location=global --project=probe-project-1 --format=value(state) --quiet",
		"iam roles describe custom1 --project=probe-project-1" + roleTail} {
		_, errOut, code := do(&st, line, nil)
		if code != 1 || !strings.Contains(errOut, "PERMISSION_DENIED: Identity and Access Management (IAM) API has not been used") ||
			strings.Contains(errOut, "NOT_FOUND") || !strings.HasPrefix(errOut, "ERROR: (gcloud.iam.") {
			t.Errorf("%q with the IAM API off: exit %d %q", line, code, errOut)
		}
	}
	if st.World.Key() != before {
		t.Error("an iam invocation changed the world with the IAM API off")
	}
	if out := mustDo(t, &st, "projects describe probe-project-1 --format=value(projectNumber) --quiet", nil, 0); out != testNumber+"\n" {
		t.Errorf("the number with the IAM API off: %q", out)
	}
	mustDo(t, &st, "services enable iam.googleapis.com --project=probe-project-1 --quiet", nil, 0)
	mustDo(t, &st, create, nil, 0)
	off := State{World: NewWorld(testProject, testNumber)}
	mustDo(t, &off, create, nil, 0)
}

// An invocation naming an account the project does not hold, a deleted one
// among them, answers by the mode: AccountDenied, the default, as gcloud
// answered a describe and a get-iam-policy of a deleted account in the
// install walk of 2026-12-21: exit 1 and six lines, the first gcloud's
// PERMISSION_DENIED line naming the verb's permission and saying the account
// may not exist, then the ErrorInfo's detail lines, every line ending with
// the marker, and no NOT_FOUND; AccountNotFound, gcloud's NOT_FOUND line
// alone. A list of the project's accounts leaves a deleted one out, and a
// refusal of the list fails it and changes nothing.
func TestAMissingAccountAnswersByTheMode(t *testing.T) {
	const gone = "gone0001@probe-project-1.iam.gserviceaccount.com"
	const tail = " --project=probe-project-1 --quiet"
	const policyTail = " --project=probe-project-1 --flatten=bindings[].members --format=value(bindings.role,bindings.members) --quiet"
	const list = "iam service-accounts list --project=probe-project-1 --format=value(email) --quiet"
	for _, c := range []struct {
		verb, line, permission string
	}{
		{"describe", "iam service-accounts describe " + gone + tail, "iam.serviceAccounts.get"},
		{"get-iam-policy", "iam service-accounts get-iam-policy " + gone + policyTail, "iam.serviceAccounts.getIamPolicy"},
		{"delete", "iam service-accounts delete " + gone + tail, "iam.serviceAccounts.delete"},
		{"add-iam-policy-binding", "iam service-accounts add-iam-policy-binding " + gone + " --project=probe-project-1 --member=user:owner@example.com --role=roles/iam.workloadIdentityUser --condition=None --quiet", "iam.serviceAccounts.getIamPolicy"},
		{"remove-iam-policy-binding", "iam service-accounts remove-iam-policy-binding " + gone + " --project=probe-project-1 --member=user:owner@example.com --role=roles/iam.workloadIdentityUser --all --quiet", "iam.serviceAccounts.getIamPolicy"},
	} {
		for _, mode := range []Missing{"", AccountDenied, AccountNotFound} {
			st := State{World: NewWorld(testProject, testNumber), MissingAccount: mode}
			mustDo(t, &st, "iam service-accounts create gone0001"+tail, nil, 0)
			mustDo(t, &st, "iam service-accounts create kept0001"+tail, nil, 0)
			mustDo(t, &st, "iam service-accounts delete "+gone+tail, nil, 0)
			before := st.World.Key()
			out, errOut, code := do(&st, c.line, nil)
			lines := strings.Split(strings.TrimSuffix(errOut, "\n"), "\n")
			for _, l := range lines {
				if !strings.HasSuffix(l, " "+Marker) {
					t.Errorf("%s, %q: a line does not end with the marker: %q", c.verb, mode, l)
				}
			}
			switch mode {
			case AccountNotFound:
				if code != 1 || out != "" || len(lines) != 1 || !strings.HasPrefix(lines[0], "ERROR: (gcloud.iam.service-accounts."+c.verb+") NOT_FOUND: ") {
					t.Errorf("%s, %q: exit %d %q", c.verb, mode, code, errOut)
				}
			default:
				first := "ERROR: (gcloud.iam.service-accounts." + c.verb + ") PERMISSION_DENIED: Permission '" + c.permission +
					"' denied on resource (or it may not exist). This command is authenticated as " + Caller + ". " + Marker
				if code != 1 || out != "" || len(lines) != 6 || lines[0] != first || strings.Contains(errOut, "NOT_FOUND") ||
					lines[1] != "- '@type': type.googleapis.com/google.rpc.ErrorInfo "+Marker || !strings.Contains(errOut, "permission: "+c.permission+" ") {
					t.Errorf("%s, %q: exit %d %q", c.verb, mode, code, errOut)
				}
			}
			if st.World.Key() != before {
				t.Errorf("%s, %q changed the world", c.verb, mode)
			}
			if got := mustDo(t, &st, list, nil, 0); got != "kept0001@probe-project-1.iam.gserviceaccount.com\n" {
				t.Errorf("%q: the list after a delete: %q", mode, got)
			}
		}
	}
	st := State{World: NewWorld(testProject, testNumber), Refusals: []Refusal{{Verb: "iam service-accounts list", Message: "UNAVAILABLE: try again"}}}
	mustDo(t, &st, "iam service-accounts create kept0001"+tail, nil, 0)
	before := st.World.Key()
	if out, errOut, code := do(&st, list, nil); code != 1 || out != "" || !strings.HasPrefix(errOut, "ERROR: (gcloud.iam.service-accounts.list) UNAVAILABLE: ") {
		t.Errorf("a refused list: exit %d %q %q", code, out, errOut)
	}
	if st.World.Key() != before || st.Refusals[0].Used != 1 {
		t.Error("a refused list changed the world, or was not counted")
	}
}
