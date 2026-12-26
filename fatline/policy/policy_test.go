package policy

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/sofmon/farcast/manifest/parser"
)

func doc(t *testing.T) (*Document, map[string]string) {
	t.Helper()
	creds := map[string]string{}
	d := &Document{Version: Version}
	for _, a := range []struct{ ns, name string }{{"my-platform", "api"}, {"my-platform", "web"}, {"other", "api"}} {
		c, err := NewCredential()
		if err != nil {
			t.Fatal(err)
		}
		app := App{Name: a.name, Namespace: a.ns, CredentialSHA256: HashCredential(c)}
		if a.name == "api" && a.ns == "my-platform" {
			app.External = []parser.External{{Host: "api.stripe.com", Reason: "payments"}}
		}
		creds[app.Tenant()] = c
		d.Apps = append(d.Apps, app)
	}
	return d, creds
}

// The property the whole decision turns on: a credential names exactly one
// application, and naming the wrong one would hand it somebody else's
// declarations.
func TestACredentialIdentifiesExactlyItsOwnApp(t *testing.T) {
	d, creds := doc(t)
	for tenant, credential := range creds {
		app, ok := d.Identify(credential)
		if !ok {
			t.Fatalf("%s could not identify itself", tenant)
		}
		if app.Tenant() != tenant {
			t.Errorf("credential for %s identified %s", tenant, app.Tenant())
		}
	}
}

// Two deployments may each have an "api". If the tenant key were the app name
// alone they would share a policy.
func TestTheSameAppNameInTwoDeploymentsStaysSeparate(t *testing.T) {
	d, creds := doc(t)
	mine, _ := d.Identify(creds["my-platform/api"])
	theirs, _ := d.Identify(creds["other/api"])
	if mine.Tenant() == theirs.Tenant() {
		t.Fatalf("both resolved to %q", mine.Tenant())
	}
	if len(theirs.External) != 0 {
		t.Errorf("the other deployment's api inherited %v", theirs.External)
	}
}

func TestAnUnknownOrEmptyCredentialIdentifiesNothing(t *testing.T) {
	d, _ := doc(t)
	for name, credential := range map[string]string{
		"empty":                    "",
		"not a hash":               "hello",
		"wrong value":              strings.Repeat("0", 64),
		"a hash, not a credential": d.Apps[0].CredentialSHA256,
	} {
		t.Run(name, func(t *testing.T) {
			if app, ok := d.Identify(credential); ok {
				t.Fatalf("identified %q", app.Tenant())
			}
		})
	}
}

// The document is what sits in a ConfigMap. A credential appearing in it would
// put secret material somewhere this decision promises there is none.
func TestTheDocumentCarriesNoCredentials(t *testing.T) {
	d, creds := doc(t)
	body, err := d.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	for tenant, credential := range creds {
		if strings.Contains(string(body), credential) {
			t.Fatalf("the policy document contains %s's credential in the clear", tenant)
		}
	}
	if !strings.Contains(string(body), d.Apps[0].CredentialSHA256) {
		t.Error("the document does not carry the hash it is supposed to")
	}
}

// An unchanged policy must produce an unchanged document, or every redeploy
// looks like a change and an operator stops reading the diffs.
func TestMarshalIsStable(t *testing.T) {
	d, _ := doc(t)
	first, err := d.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	// Same apps, different order.
	shuffled := &Document{Version: Version, Apps: []App{d.Apps[2], d.Apps[0], d.Apps[1]}}
	second, err := shuffled.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if string(first) != string(second) {
		t.Errorf("reordering the apps changed the document:\n%s\n---\n%s", first, second)
	}
}

func TestParseRoundTrip(t *testing.T) {
	d, creds := doc(t)
	body, err := d.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	got, err := Parse(body)
	if err != nil {
		t.Fatal(err)
	}
	app, ok := got.Identify(creds["my-platform/api"])
	if !ok || app.Tenant() != "my-platform/api" {
		t.Fatalf("the parsed document does not identify the same app: %v %v", app, ok)
	}
	if len(app.External) != 1 || app.External[0].Host != "api.stripe.com" {
		t.Errorf("declarations did not survive: %v", app.External)
	}
	if by := got.ByTenant(); len(by["my-platform/api"]) != 1 || len(by["other/api"]) != 0 {
		t.Errorf("ByTenant = %v", by)
	}
}

// entry writes one application of a document as JSON, with more after its hash.
func entry(namespace, name, more string) string {
	return `{"name":"` + name + `","namespace":"` + namespace + `","credential_sha256":"` + HashCredential(namespace+"/"+name) + `"` + more + `}`
}

// document writes a document of this version holding the applications.
func document(apps ...string) []byte {
	return fmt.Appendf(nil, `{"version":%d,"apps":[%s]}`, Version, strings.Join(apps, ","))
}

func calls(namespace, name string) string {
	return `,"calls":[{"namespace":"` + namespace + `","app":"` + name + `","reason":"r"}]`
}

func service(addr string) string { return `,"service":"` + addr + `"` }

func TestParseRefuses(t *testing.T) {
	valid := HashCredential("x")
	api := entry("shop", "api", service(ServiceAddr("shop", "api")))
	for name, tc := range map[string]struct {
		body []byte
		want string
	}{
		"a version it cannot enforce": {[]byte(`{"version":99,"apps":[]}`), "version 99"},
		"the version before calls":    {[]byte(`{"version":1,"apps":[]}`), "version 1"},
		"not JSON at all":             {[]byte(`{`), "decode"},
		"an app with no name":         {document(`{"namespace":"n","credential_sha256":"` + valid + `"}`), "no name"},
		"an app with no namespace":    {document(`{"name":"a","credential_sha256":"` + valid + `"}`), "no namespace"},
		"no credential hash":          {document(`{"name":"a","namespace":"n"}`), "no usable credential hash"},
		"a truncated hash":            {document(`{"name":"a","namespace":"n","credential_sha256":"abc"}`), "no usable credential hash"},
		"two apps sharing a credential": {document(
			`{"name":"a","namespace":"n","credential_sha256":"`+valid+`"}`,
			`{"name":"b","namespace":"n","credential_sha256":"`+valid+`"}`), "share a credential"},
		"one app twice": {document(entry("n", "a", ""), `{"name":"a","namespace":"n","credential_sha256":"`+valid+`"}`), `"n/a" is there twice`},

		"a call to nobody":                {document(api, entry("shop", "web", calls("shop", "billing"))), `"shop/web" to "shop/billing": there is no such application`},
		"a call to an app of another":     {document(api, entry("blog", "web", calls("shop", "api"))), "between two deployments are not built"},
		"a call to itself":                {document(entry("shop", "api", calls("shop", "api")+service(ServiceAddr("shop", "api")))), "it is the application itself"},
		"a call to an app without a way":  {document(entry("shop", "api", ""), entry("shop", "web", calls("shop", "api"))), "that application has no address"},
		"one call twice":                  {document(api, entry("shop", "web", `,"calls":[{"namespace":"shop","app":"api","reason":"a"},{"namespace":"shop","app":"api","reason":"b"}]`)), "it is there twice"},
		"a call within farcast-system":    {document(entry(SystemNamespace, "api", service(ServiceAddr(SystemNamespace, "api"))), entry(SystemNamespace, "web", calls(SystemNamespace, "api"))), "nothing in farcast-system calls or is called"},
		"a call into farcast-system":      {document(entry("shop", "web", calls(SystemNamespace, "datasphered"))), "nothing in farcast-system calls or is called"},
		"a call out of farcast-system":    {document(api, entry(SystemNamespace, "web", calls("shop", "api"))), "nothing in farcast-system calls or is called"},
		"another application's address":   {document(entry("shop", "api", service(ServiceAddr("shop", "web")))), "not its own address"},
		"another namespace's address":     {document(entry("shop", "api", service(ServiceAddr(SystemNamespace, "api")))), "not its own address"},
		"another port":                    {document(entry("shop", "api", service("api.shop.svc.cluster.local.:9443"))), "not its own address"},
		"an address the search path uses": {document(entry("shop", "api", service("api.shop.svc.cluster.local:8080"))), "not its own address"},
		"an address outside":              {document(entry("shop", "api", service("example.com:8080"))), "not its own address"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Parse(tc.body); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Parse = %v, want a refusal that says %q", err, tc.want)
			}
		})
	}
}

// Three deployments in one document, two of them with calls: what was written
// is what comes back, and it answers who may call whom.
func TestCallsRoundTrip(t *testing.T) {
	app := func(namespace, name string) App {
		return App{Name: name, Namespace: namespace, CredentialSHA256: HashCredential(namespace + "/" + name)}
	}
	called := func(a App) App { a.Service = ServiceAddr(a.Namespace, a.Name); return a }
	calling := func(a App, names ...string) App {
		for _, n := range names {
			a.Calls = append(a.Calls, Call{Namespace: a.Namespace, App: n, Reason: "why " + n})
		}
		return a
	}
	renewer := app(SystemNamespace, "concourse-renewer")
	renewer.External = []parser.External{{Host: "dv.acme-v02.api.pki.goog", Reason: "certificates"}}
	d := &Document{Version: Version, Apps: []App{
		calling(app("shop", "web"), "api", "mail"),
		calling(called(app("shop", "api")), "mail"),
		calling(called(app("shop", "mail")), "api"), // each calls the other
		calling(app("blog", "web"), "api"),
		called(app("blog", "api")),
		app("tools", "cron"),
		renewer, // ADR 0026 decision 8: an ordinary entry, one host and no calls
	}}
	body, err := d.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	got, err := Parse(body)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range d.Apps {
		if have, ok := got.Find(want.Namespace, want.Name); !ok || !reflect.DeepEqual(have, want) {
			t.Errorf("%s came back as %+v, want %+v", want.Tenant(), have, want)
		}
	}
	if _, ok := got.Find("tools", "web"); ok {
		t.Error("found an application that is not there")
	}
	for _, tc := range []struct {
		from, namespace, name string
		want                  bool
	}{
		{"shop/web", "shop", "api", true},
		{"shop/web", "shop", "mail", true},
		{"shop/web", "blog", "api", false}, // the same name, in another deployment
		{"shop/web", "shop", "web", false},
		{"shop/api", "shop", "web", false}, // a call is one way
		{"blog/web", "blog", "api", true},
		{"blog/web", "shop", "api", false},
		{"tools/cron", "shop", "api", false},
	} {
		namespace, name, _ := strings.Cut(tc.from, "/")
		from, _ := got.Find(namespace, name)
		if from.MayCall(tc.namespace, tc.name) != tc.want {
			t.Errorf("%s may call %s/%s = %v, want %v", tc.from, tc.namespace, tc.name, !tc.want, tc.want)
		}
	}
}

// Every credential must be unique. Two identical ones would be the sharing case
// Parse refuses, arrived at by accident instead of by editing.
func TestCredentialsAreDistinctAndLongEnough(t *testing.T) {
	seen := map[string]bool{}
	for range 64 {
		c, err := NewCredential()
		if err != nil {
			t.Fatal(err)
		}
		if len(c) != CredentialBytes*2 {
			t.Fatalf("credential is %d characters, want %d", len(c), CredentialBytes*2)
		}
		if seen[c] {
			t.Fatal("NewCredential repeated itself")
		}
		seen[c] = true
	}
}

// The credential rides in the proxy URL, which is what makes an application
// need no change at all.
func TestProxyURLCarriesTheCredentialAsUserinfo(t *testing.T) {
	got := ProxyURL("http", "fatline-egress.farcast-system.svc.cluster.local", 3128, "api", "deadbeef")
	want := "http://api:deadbeef@fatline-egress.farcast-system.svc.cluster.local:3128"
	if got != want {
		t.Errorf("ProxyURL = %q, want %q", got, want)
	}
	// A name needing percent-encoding must not produce a malformed URL.
	if got := ProxyURL("http", "h", 1, "we ird/name", "c"); strings.ContainsAny(got, " /") == false {
		t.Log(got) // fine either way; the assertion below is the real one
	}
	if strings.Contains(ProxyURL("http", "h", 1, "we ird", "c"), " ") {
		t.Error("a space reached the userinfo")
	}
}
