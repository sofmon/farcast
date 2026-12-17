package cli

import (
	"crypto/rand"
	"errors"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
)

// TestScrubMessageReplacesEveryValueInAnyCase (ADR 0024 M3b.12, F8): every
// value of the record scrubMessage replaces, the identity's (the pool, the
// three accounts, the condition's title, each provider of this device's
// roles and of the others it knows), the project, the bucket, the cluster,
// the carrier's endpoint and host and the control plane's endpoint, is
// replaced in any case it is echoed in, upper-cased and with only its first
// letter upper-cased, as it is replaced as the record holds it. A value is
// a literal, never a pattern: one holding a regexp's metacharacters is
// replaced as itself alone.
func TestScrubMessageReplacesEveryValueInAnyCase(t *testing.T) {
	dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
	if err := dir.CreateInstance("atlas"); err != nil {
		stepFailed(t, "dir.CreateInstance", err)
	}
	meta := &config.InstanceMetadata{Name: "atlas", Provider: "gke", Project: "proj-test1", Region: "us-central1",
		Cluster: "farcast-atlas", Endpoint: "gke-0a1b.us-central1.gke.goog",
		Carrier: &config.Carrier{Endpoint: "fatline.example.net:9443"}, Storage: &config.Storage{Bucket: "farcast-atlas-bkt7"}}
	setTestRoutes(t, dir, meta, testRoutes{Writer: config.RouteCertificate, Reader: config.RouteCertificate, Granted: true})
	known, err := devicekey.NewObjectID(devicekey.ProviderID, rand.Reader)
	if err != nil {
		stepFailed(t, "devicekey.NewObjectID", err)
	}
	meta.Identity.Known = []config.KnownProvider{{Provider: known, Role: config.RoleReader}}
	if _, err := config.CheckedIdentity(meta); err != nil {
		stepFailed(t, "config.CheckedIdentity", err)
	}
	id := meta.Identity
	values := []struct{ name, value, to string }{
		{"the pool", id.Pool, "<pool>"},
		{"the reader's account", id.ReaderAccount, "<account>"},
		{"the writer's account", id.WriterAccount, "<account>"},
		{"the nodes' account", id.NodeAccount, "<account>"},
		{"the condition's title", id.ConditionTitle, "<condition>"},
		{"the reader's provider", roleProvider(id, config.RoleReader), "<provider>"},
		{"the writer's provider", roleProvider(id, config.RoleWriter), "<provider>"},
		{"a known provider", known, "<provider>"},
		{"the project", meta.Project, "<project>"},
		{"the bucket", meta.Storage.Bucket, "<bucket>"},
		{"the cluster", meta.Cluster, "<cluster>"},
		{"the carrier's endpoint", meta.Carrier.Endpoint, "<carrier>"},
		{"the carrier's host", "fatline.example.net", "<carrier>"},
		{"the control plane", meta.Endpoint, "<control plane>"},
	}
	all := make([]string, 0, len(values))
	for _, v := range values {
		all = append(all, v.value)
	}
	show := func(s string) string { return printable(redactValues(s, append(all, id.ProjectNumber)...)) }
	for _, v := range values {
		if v.value == "" || strings.ToUpper(v.value) == v.value {
			t.Fatalf("%s has no letter to change the case of; the row tests nothing", v.name)
		}
		for form, echoed := range map[string]string{
			"as the record holds it": v.value,
			"upper-cased":            strings.ToUpper(v.value),
			"title-cased":            strings.ToUpper(v.value[:1]) + v.value[1:],
		} {
			if got := scrubMessage("refused: "+echoed+" (403)", meta); got != "refused: "+v.to+" (403)" {
				t.Errorf("%s %s: scrubbed %q, want %q", v.name, form, show(got), "refused: "+v.to+" (403)")
			}
		}
	}

	// A value holding regexp metacharacters is replaced as itself, and
	// nothing its pattern would match is.
	odd := &config.InstanceMetadata{Project: "proj.a+b"}
	if got := scrubMessage("PROJ.A+B and projXa+b and proj.aab", odd); got != "<project> and projXa+b and proj.aab" {
		t.Errorf("a value with metacharacters: scrubbed %q", got)
	}
}

// TestScrubMessageTakesAPrincipalJSONEscapedThenPercentEncoded (ADR 0024
// M3b.12, F8b): a principal JSON-escaped, a backslash before each slash, and
// then percent-encoded (%5C%2F) keeps no subject, nor at any depth of %25
// (%255C%252F), with two backslashes before each slash (%5C%5C%2F), or in
// lower-case escapes (%5c%2f); nor when Go's URL path encoder leaves each /
// as it is (%5C/, %255C/, %5C%5C/), in url.URL's EscapedPath or in
// net/http's *url.Error (review round 1, P-1): each subject, a role's ID the
// record does not hold, is replaced by its place, the pool and the number by
// theirs, and a %5C/ that is no principal's separator is left as it is.
func TestScrubMessageTakesAPrincipalJSONEscapedThenPercentEncoded(t *testing.T) {
	dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
	if err := dir.CreateInstance("atlas"); err != nil {
		stepFailed(t, "dir.CreateInstance", err)
	}
	meta := &config.InstanceMetadata{Name: "atlas", Provider: "gke", Project: "proj-test1", Region: "us-central1"}
	f := setTestRoutes(t, dir, meta, testRoutes{Writer: config.RouteCertificate, Reader: config.RouteCertificate, Granted: true})
	id := meta.Identity
	n := id.ProjectNumber
	principal, err := devicekey.Principal(n, id.Pool, f.Reader.ID())
	if err != nil {
		stepFailed(t, "devicekey.Principal", err)
	}
	roleID := f.Reader.ID().Hex()
	show := func(s string) string { return printable(redactValues(s, roleID, id.Pool, n)) }
	// placed is s with the number, the pool and the role's ID by their
	// places: each is in the role ID's or a URL's unreserved alphabet, so
	// every encoding below keeps it as it is.
	placed := strings.NewReplacer(roleID, "<subject>", id.Pool, "<pool>", n, "<project number>").Replace
	jsonEscaped := strings.ReplaceAll(principal, "/", `\/`)
	once := url.QueryEscape(jsonEscaped)
	if !strings.Contains(once, "workloadIdentityPools%5C%2F"+id.Pool+"%5C%2Fsubject%5C%2F"+roleID) {
		t.Fatal("the JSON-escaped principal percent-encoded is not %5C%2F as the row says; the row tests nothing")
	}
	twice := url.QueryEscape(once)
	if !strings.Contains(twice, "%255C%252Fsubject%255C%252F"+roleID) {
		t.Fatal("the principal encoded twice is not %255C%252F as the row says; the row tests nothing")
	}
	twoBackslashes := url.QueryEscape(strings.ReplaceAll(principal, "/", `\\/`))
	if !strings.Contains(twoBackslashes, "%5C%5C%2Fsubject%5C%5C%2F"+roleID) {
		t.Fatal("the principal with two backslashes is not %5C%5C%2F as the row says; the row tests nothing")
	}
	lower := strings.NewReplacer("%5C", "%5c", "%2F", "%2f", "%3A", "%3a").Replace(once)
	// Go's URL path encoder escapes each backslash and leaves each / as it
	// is (%5C/): url.URL's EscapedPath, and its String, which net/http's
	// *url.Error quotes (review round 1, P-1).
	pathEscaped := (&url.URL{Path: "/v1/" + jsonEscaped}).EscapedPath()
	if !strings.Contains(pathEscaped, "workloadIdentityPools%5C/"+id.Pool+"%5C/subject%5C/"+roleID) {
		t.Fatal("the JSON-escaped principal path-escaped is not %5C/ as the row says; the row tests nothing")
	}
	pathTwice := (&url.URL{Path: pathEscaped}).EscapedPath()
	if !strings.Contains(pathTwice, "%255C/subject%255C/"+roleID) {
		t.Fatal("the principal path-escaped twice is not %255C/ as the row says; the row tests nothing")
	}
	pathTwoBackslashes := (&url.URL{Path: "/v1/" + strings.ReplaceAll(principal, "/", `\\/`)}).EscapedPath()
	if !strings.Contains(pathTwoBackslashes, "%5C%5C/subject%5C%5C/"+roleID) {
		t.Fatal("the principal with two backslashes path-escaped is not %5C%5C/ as the row says; the row tests nothing")
	}
	u := &url.URL{Scheme: "https", Host: "registry.invalid", Path: "/v1/" + jsonEscaped}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, u.String(), nil)
	if err != nil {
		stepFailed(t, "http.NewRequestWithContext", err)
	}
	refusing := &http.Client{Transport: m3aRoundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("connection refused")
	})}
	resp, err := refusing.Do(req)
	if resp != nil {
		_ = resp.Body.Close()
	}
	var urlErr *url.Error
	if !errors.As(err, &urlErr) || !strings.Contains(urlErr.Error(), "%5C/subject%5C/"+roleID) {
		t.Fatal("net/http's refusal is not a *url.Error quoting the principal as %5C/; the row tests nothing")
	}
	for _, row := range []struct{ name, in string }{
		{"JSON-escaped then percent-encoded", once},
		{"JSON-escaped then percent-encoded twice", twice},
		{"with two backslashes then percent-encoded", twoBackslashes},
		{"JSON-escaped then percent-encoded in lower case", lower},
		{"in a query", "GET /v1/x?member=" + once + "&alt=json"},
		{"JSON-escaped then path-escaped (url.URL's EscapedPath)", "GET " + pathEscaped},
		{"JSON-escaped then path-escaped twice", "GET " + pathTwice},
		{"with two backslashes then path-escaped", "GET " + pathTwoBackslashes},
		{"JSON-escaped then path-escaped in lower case", "GET " + strings.ReplaceAll(pathEscaped, "%5C", "%5c")},
		{"in net/http's *url.Error (url.URL's String)", urlErr.Error()},
		{"path-escaped, with a %5C/ after it", "GET " + pathEscaped + "%5C/after a%5C/b%5C/subject%5C/c"},
	} {
		in := "member " + row.in + " refused"
		want := placed(in)
		got := scrubMessage(in, meta)
		if got != want {
			t.Errorf("%s: scrubbed\n got %q\nwant %q", row.name, show(got), show(want))
		}
		if strings.Contains(strings.ToLower(got), roleID) || !strings.Contains(got, "<subject>") {
			t.Errorf("%s: the role's ID is kept: %q", row.name, show(got))
		}
	}
	// A %5C that is no separator's, a backslash percent-encoded beside a
	// word, is left as it is.
	if got := scrubMessage(`path a%5Cb%2Fc refused`, meta); got != `path a%5Cb%2Fc refused` {
		t.Errorf("a %%5C outside a principal: scrubbed %q", got)
	}
	// A %5C/ in a path that names no principal, or a pool's other segment
	// than its subject, is left as it is.
	for _, in := range []string{
		`path a%5C/b%5C/subject%5C/c refused`,
		`GET /v1/workloadIdentityPools%5C/p%5C/providers%5C/x refused`,
	} {
		if got := scrubMessage(in, meta); got != in {
			t.Errorf("a %%5C/ outside a principal's subject: scrubbed %q, want it as it is", got)
		}
	}
}
