package cli

import (
	"crypto/rand"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
)

// ADR 0024 M3b.7's route-aware reader helpers, and world's scrubbing of the
// record's identity values. On the certificate route the reader is the
// record's reader account in its project, in either mode (a federated
// credential impersonates a Google service account even against a test
// cluster), no key id is required of it, and no refusal quotes its email;
// the uploaded-key route's rules are as they were.

// certRecord records name on the certificate route in a fresh config
// directory, its store enrolled, granted, with the endpoint given; a
// loopback endpoint gets a cluster CA beside it, as a test cluster's does.
func certRecord(t *testing.T, name, endpoint string) (config.Dir, *config.InstanceMetadata, *certificateFixture) {
	t.Helper()
	dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
	if err := dir.CreateInstance(name); err != nil {
		stepFailed(t, "dir.CreateInstance", err)
	}
	meta := &config.InstanceMetadata{Name: name, Provider: "gke", Project: "proj-test1", Region: "us-central1", Endpoint: endpoint}
	f := setTestRoutes(t, dir, meta, testRoutes{Reader: config.RouteCertificate, Granted: true})
	if err := dir.SaveInstanceMetadata(name, meta); err != nil {
		stepFailed(t, "dir.SaveInstanceMetadata", err)
	}
	return dir, meta, f
}

// loopbackCA writes a cluster CA beside name's record, so its loopback
// endpoint classifies as loopback.
func loopbackCA(t *testing.T, dir config.Dir, name string, ca []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir.InstancePath(name), "cluster-ca.crt"), ca, 0o600); err != nil {
		stepFailed(t, "os.WriteFile", err)
	}
}

// The reader helpers on the certificate route, in both modes: checkedReader
// returns the reader account's email and no key id, whatever key id the
// record holds; recordedReaderIsDerived holds the recorded email equal to
// it, and names no email for a refusal; readerSubject returns it, and its
// refusals quote no email; grantableReader requires no key id there. The
// uploaded-key route keeps its rules.
func TestReaderHelpersKnowTheCertificateRoute(t *testing.T) {
	ca := testClusterCA(t)
	for _, mode := range []struct {
		name     string
		endpoint string
		ca       bool
	}{
		{"loopback", "127.0.0.1:6443", true},
		{"Google", "uid.us-central1.gke.goog", false},
	} {
		t.Run(mode.name, func(t *testing.T) {
			dir, meta, f := certRecord(t, "atlas", mode.endpoint)
			if mode.ca {
				loopbackCA(t, dir, "atlas", ca)
			}
			if got := recordedMode(dir, meta); (got == kube.ModeLoopback) != mode.ca {
				t.Fatalf("the record classifies as %s", got)
			}

			project, email, keyID, err := checkedReader(meta)
			if err != nil || project != "proj-test1" || email != f.ReaderEmail || keyID != "" {
				t.Errorf("checkedReader: the reader account %v, key id %q (kind %s); want the reader account's email and no key id",
					email == f.ReaderEmail, keyID, kindOf(classified(err)))
			}
			// A key id is not the certificate route's, and its shape is
			// not asked.
			m := *meta
			m.Reader = &config.Reader{Email: meta.Reader.Email, KeyID: "NOT A KEY ID", GrantedAt: meta.Reader.GrantedAt}
			if _, email, keyID, err := checkedReader(&m); err != nil || email != f.ReaderEmail || keyID != "" {
				t.Errorf("checkedReader with a key id recorded: kind %s, key id %q; want the account and no key id", kindOf(classified(err)), keyID)
			}

			if derived, ok := recordedReaderIsDerived(dir, meta); !ok || strings.Contains(derived, "@") {
				t.Errorf("recordedReaderIsDerived = %v, and names an email %v; want the reader account, named by no email", ok, strings.Contains(derived, "@"))
			}
			subject, err := readerSubject(dir, meta)
			if err != nil || subject != f.ReaderEmail {
				t.Errorf("readerSubject: the reader account %v (kind %s)", subject == f.ReaderEmail, kindOf(classified(err)))
			}
			if got, err := grantableReader(dir, meta); err != nil || got != f.ReaderEmail {
				t.Errorf("grantableReader with no key id: the reader account %v (kind %s); want it, with no key id asked", got == f.ReaderEmail, kindOf(classified(err)))
			}
			if _, err := renderReaderRBAC(subject, []string{"web"}); err != nil {
				t.Errorf("the reader's RBAC does not render for the certificate route's account: %s", printable(err.Error()))
			}

			// Another account recorded as the reader, and the uploaded-key
			// reader's email: refused, quoting neither.
			writer, err := config.ServiceAccountEmail(meta.Identity.WriterAccount, meta.Project)
			if err != nil {
				stepFailed(t, "config.ServiceAccountEmail", err)
			}
			for _, other := range []string{writer, readerEmail("atlas", "proj-test1"), strings.ToUpper(f.ReaderEmail)} {
				m := *meta
				m.Reader = &config.Reader{Email: other, GrantedAt: meta.Reader.GrantedAt}
				if _, ok := recordedReaderIsDerived(dir, &m); ok {
					t.Error("recordedReaderIsDerived accepts another email as the certificate route's reader")
				}
				_, err := readerSubject(dir, &m)
				want := `instance "atlas" records a reader email that is not its reader account's on the certificate route; no RBAC was rendered for it`
				if err == nil || err.Error() != want || kindOf(classified(err)) != kindCredentialMissing {
					t.Errorf("readerSubject of another email:\n got %q\nwant %q", printable(fmt.Sprint(err)), want)
				}
				if err != nil && holdsSecretShape(err.Error(), other, f.ReaderEmail) {
					t.Error("readerSubject's refusal quotes an email")
				}
			}

			// No reader recorded: the enrolment records it, not reader init.
			m = *meta
			m.Reader = nil
			want := `instance "atlas"'s reader on the certificate route is not recorded on this machine; this machine's enrolment records it (from M3b.14); nothing was sent`
			for name, call := range map[string]func() error{
				"readerSubject":   func() error { _, err := readerSubject(dir, &m); return err },
				"grantableReader": func() error { _, err := grantableReader(dir, &m); return err },
			} {
				if err := call(); err == nil || err.Error() != want || kindOf(classified(err)) != kindCredentialMissing {
					t.Errorf("%s with no reader recorded:\n got %q\nwant %q", name, printable(fmt.Sprint(err)), want)
				}
			}

			// A record whose identity config refuses names no email.
			m = *meta
			id := *meta.Identity
			id.ReaderAccount = ""
			m.Identity = &id
			_, cerr := config.CheckedIdentity(&m)
			if cerr == nil {
				t.Fatal("config accepts a certificate-route reader with no account")
			}
			if _, _, _, err := checkedReader(&m); err == nil || err.Error() != fmt.Sprintf(`instance "atlas"'s record of its identity is refused (%s); nothing was sent`, cerr) {
				t.Errorf("checkedReader of a refused identity: %q", printable(fmt.Sprint(err)))
			}
		})
	}

	// The uploaded-key route, as before M3b.7.
	t.Run("uploaded_key", func(t *testing.T) {
		dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
		meta := &config.InstanceMetadata{Name: "atlas", Provider: "gke", Project: "proj-test1", Region: "us-central1",
			Endpoint: "127.0.0.1:6443", Reader: &config.Reader{Email: readerName("atlas") + "@kubetest.invalid"}}
		writeRecord(t, dir, meta)
		loopbackCA(t, dir, "atlas", ca)
		if _, email, keyID, err := checkedReader(meta); err != nil || email != readerEmail("atlas", "proj-test1") || keyID != "" {
			t.Errorf("checkedReader: %q, %q, %q; want the derived email", printable(email), printable(keyID), printable(fmt.Sprint(err)))
		}
		if _, ok := recordedReaderIsDerived(dir, meta); !ok {
			t.Error("recordedReaderIsDerived refuses the derived loopback reader")
		}
		_, err := grantableReader(dir, meta)
		want := `instance "atlas"'s reader key is not yet uploaded; run the printed Cloud Shell script, then 'farcast reader record atlas --key-id <id>'`
		if err == nil || err.Error() != want {
			t.Errorf("grantableReader with no key id: %q; want %q", printable(fmt.Sprint(err)), want)
		}
		meta.Reader = nil
		if _, err := readerSubject(dir, meta); err == nil || err.Error() != `instance "atlas" has no reader identity; run 'farcast reader init atlas'` {
			t.Errorf("readerSubject with no reader: %q", printable(fmt.Sprint(err)))
		}
		// A certificate-route account recorded on the uploaded-key route is
		// not the derived reader.
		account, err := devicekey.NewObjectID(devicekey.ServiceAccountID, rand.Reader)
		if err != nil {
			stepFailed(t, "devicekey.NewObjectID", err)
		}
		meta.Reader = &config.Reader{Email: account + "@proj-test1.iam.gserviceaccount.com"}
		if _, ok := recordedReaderIsDerived(dir, meta); ok {
			t.Error("recordedReaderIsDerived accepts a drawn account on the uploaded-key route")
		}
	})
}

// testClusterCA is a cluster CA in PEM, for a record whose loopback
// endpoint must classify as loopback: the one a test cluster serves.
func testClusterCA(t *testing.T) []byte {
	t.Helper()
	return kubetest.New(t).CAPEM()
}

// The reader's RBAC may name the certificate route's reader account, a
// letter and 29 of [a-z0-9] at a project's iam.gserviceaccount.com, in
// either mode, besides the uploaded-key reader's two forms; nothing else,
// and nothing that would not stay one plain YAML scalar.
func TestReaderSubjectShapeTakesTheCertificateRoutesAccount(t *testing.T) {
	account := "a" + strings.Repeat("b1", 14) + "c" // 30
	for _, email := range []string{
		account + "@proj-test1.iam.gserviceaccount.com",
		"farcast-reader-0123abcd@proj-test1.iam.gserviceaccount.com",
		"farcast-reader-0123abcd@kubetest.invalid",
		"farcast-reader-0123abcd@a.b.invalid",
	} {
		if err := checkReaderSubject(email); err != nil {
			t.Errorf("refused %q: %s", printable(email), printable(err.Error()))
		}
		if _, err := renderReaderRBAC(email, []string{"web"}); err != nil {
			t.Errorf("no RBAC rendered for %q: %s", printable(email), printable(err.Error()))
		}
	}
	for _, email := range []string{
		account[:29] + "@proj-test1.iam.gserviceaccount.com", // 29
		account + "d@proj-test1.iam.gserviceaccount.com",     // 31
		strings.ToUpper(account) + "@proj-test1.iam.gserviceaccount.com",
		"1" + account[1:] + "@proj-test1.iam.gserviceaccount.com", // a digit first
		account[:29] + "-@proj-test1.iam.gserviceaccount.com",     // a hyphen
		account + "@kubetest.invalid",                             // the account at a test name
		account + "@proj.iam.gserviceaccount.com",                 // a project too short
		account + "@proj-test1.iam.gserviceaccount.com\n",
		account + "@proj-test1.iam.gserviceaccount.com x",
		"'" + account + "'@proj-test1.iam.gserviceaccount.com",
		account + "@proj-test1.iam.gserviceaccount.com.evil",
		"farcast-reader-0123abcd@proj-test1.iam.gserviceaccount.co",
	} {
		err := checkReaderSubject(email)
		if err == nil {
			t.Errorf("accepted %q", printable(email))
			continue
		}
		want := fmt.Sprintf("the reader %q is not an account farcast derives for a reader (farcast-reader- and 8 hex characters, "+
			"at a project's iam.gserviceaccount.com or at a test name under .invalid, or a reader account of 30 letters and digits "+
			"at a project's iam.gserviceaccount.com); no RBAC was rendered for it", email)
		if err.Error() != want {
			t.Errorf("refused %q in other words: %q", printable(email), printable(err.Error()))
		}
		if _, err := renderReaderRBAC(email, nil); err == nil {
			t.Errorf("RBAC rendered for %q", printable(email))
		}
	}
}

// scrubMessage, which every world section's message passes through, also
// replaces the record's identity values (ADR 0024 M3b.7): the pool, the
// three accounts, the condition's title, every provider this device's roles
// and the others it knows name, and the certificate route's reader email,
// whatever its case; a Workload Identity principal's subject, a role's ID
// the record does not hold, in any of the principal's encodings (literal,
// percent-encoded at any depth, held here from one to five encodings,
// JSON-escaped with any number of backslashes, held here from one to seven,
// any case, the path's words included), each of two principals
// back to back, up to the first character outside a role ID's alphabet; and
// the project's number only where no digit stands beside it, a URL escape's
// own digits aside, so a status code, a time, or a longer number holding the
// same digits is left as it is. A record that names no identity values
// scrubs as before. No failure message quotes a value the fixture drew.
func TestScrubMessageReplacesTheIdentityValues(t *testing.T) {
	dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
	if err := dir.CreateInstance("atlas"); err != nil {
		stepFailed(t, "dir.CreateInstance", err)
	}
	meta := &config.InstanceMetadata{Name: "atlas", Provider: "gke", Project: "proj-test1", Region: "us-central1"}
	f := setTestRoutes(t, dir, meta, testRoutes{Writer: config.RouteCertificate, Reader: config.RouteCertificate, Granted: true})
	known, err := devicekey.NewObjectID(devicekey.ProviderID, rand.Reader)
	if err != nil {
		stepFailed(t, "devicekey.NewObjectID", err)
	}
	meta.Identity.Known = []config.KnownProvider{{Provider: known, Role: config.RoleReader}}
	if _, err := config.CheckedIdentity(meta); err != nil {
		stepFailed(t, "config.CheckedIdentity", err)
	}
	id := meta.Identity
	provider := func(role string) string { return roleProvider(id, role) }
	n := id.ProjectNumber
	if len(n) != 12 {
		t.Fatalf("the fixture's project number has %d digits; a realistic one has 12", len(n))
	}

	// The reader's principal as Google names it: its subject is the reader
	// role's ID in this machine's store, which the record does not hold.
	principal, err := devicekey.Principal(n, id.Pool, f.Reader.ID())
	if err != nil {
		stepFailed(t, "devicekey.Principal", err)
	}
	roleID := f.Reader.ID().Hex()
	if !strings.HasSuffix(principal, "/subject/"+roleID) {
		t.Fatal("the principal's subject is not the reader's role ID; the case tests nothing")
	}
	// The writer's principal, a second subject in the same pool.
	writerPrincipal, err := devicekey.Principal(n, id.Pool, f.Writer.ID())
	if err != nil {
		stepFailed(t, "devicekey.Principal", err)
	}
	writerRoleID := f.Writer.ID().Hex()
	if writerRoleID == roleID || !strings.HasSuffix(writerPrincipal, "/subject/"+writerRoleID) {
		t.Fatal("the writer's principal is not a second subject; the case tests nothing")
	}
	// show is what a failure message of this test may quote of s: every
	// value the fixture drew, and its project number, redacted by value in
	// any case, before printable takes what is left; a percent-encoded or
	// upper-cased ID is one printable's patterns alone would not take.
	show := func(s string) string {
		return printable(redactValues(s, roleID, writerRoleID, id.Pool, provider(config.RoleReader), provider(config.RoleWriter),
			known, id.ReaderAccount, id.WriterAccount, id.NodeAccount, id.ConditionTitle, n))
	}
	in := fmt.Sprintf(`403 Forbidden: User %q cannot list resource "pods" in project %s; `+
		`principal %s refused, "%s"; `+
		`writer %s, node %s, reader %s, condition %s, reader's provider %s, writer's provider %s, known %s; `+
		`at 2026-12-01T10:20:30Z after 500 ms; serial 1%s and %s%s; account #%s; at /v1/projects%%20%s/x.`,
		strings.ToUpper(f.ReaderEmail), meta.Project,
		principal, principal,
		id.WriterAccount, id.NodeAccount, id.ReaderAccount, id.ConditionTitle, provider(config.RoleReader), provider(config.RoleWriter), known,
		n, n, n, n, n)
	scrubbedPrincipal := `principal://iam.googleapis.com/projects/<project number>/locations/global/workloadIdentityPools/<pool>/subject/<subject>`
	want := `403 Forbidden: User "<account>" cannot list resource "pods" in project <project>; ` +
		`principal ` + scrubbedPrincipal + ` refused, "` + scrubbedPrincipal + `"; ` +
		`writer <account>, node <account>, reader <account>, condition <condition>, reader's provider <provider>, writer's provider <provider>, known <provider>; ` +
		`at 2026-12-01T10:20:30Z after 500 ms; serial 1` + n + ` and ` + n + n + `; account #<project number>; at /v1/projects%20<project number>/x.`
	got := scrubMessage(in, meta)
	if got != want {
		t.Errorf("scrubbed\n got %q\nwant %q", show(got), show(want))
	}
	for name, v := range map[string]string{
		"the pool": id.Pool, "the reader's account": id.ReaderAccount, "the writer's account": id.WriterAccount,
		"the nodes' account": id.NodeAccount, "the condition's title": id.ConditionTitle,
		"the reader's provider": provider(config.RoleReader), "the writer's provider": provider(config.RoleWriter),
		"a known provider": known, "the reader's email": f.ReaderEmail, "the reader's role ID": roleID,
		"the project's number in a URL escape": "projects%20" + n,
	} {
		if strings.Contains(strings.ToLower(got), strings.ToLower(v)) {
			t.Errorf("the scrubbed message still holds %s", name)
		}
	}

	// The principal in each of its encodings, the subject found after the
	// pool's .../subject/ whatever the case of the scheme or of an escape:
	// percent-encoded (%3A, %2F), with lower-case escapes, JSON-escaped (a
	// backslash before each slash) and JSON-escaped inside JSON (\\\/), and
	// with an upper-case scheme, which shows the scheme's case is not asked;
	// the depths of percent-encoding and the runs of backslashes are the
	// loops' below. Two
	// percent-encoded principals back to back in a query, each subject
	// replaced: the pool's segment stops at a '%', so the first principal's
	// pool does not run on into the second's. A subject of another shape
	// than a role ID's, letters of either case, digits, '_' and '-', taken
	// whole. And the subject taken in that alphabet alone: a '/', ',', '.'
	// or '?' after it is kept.
	encoded := url.QueryEscape(principal)
	if !strings.Contains(encoded, "%2Fsubject%2F"+roleID) || !strings.HasPrefix(encoded, "principal%3A%2F%2F") {
		t.Fatal("the percent-encoded principal is not escaped as the row says; the row tests nothing")
	}
	lowerEscapes := strings.NewReplacer("%2F", "%2f", "%3A", "%3a").Replace(encoded)
	jsonEscaped := strings.ReplaceAll(principal, "/", `\/`)
	jsonInJSON := strings.ReplaceAll(principal, "/", `\\\/`)
	upperScheme := "PRINCIPAL" + strings.TrimPrefix(principal, "principal")
	const otherShape = "ab_cd-EF12"
	otherSubject := strings.TrimSuffix(principal, roleID) + otherShape
	scrubbedEncoded := `principal%3A%2F%2Fiam.googleapis.com%2Fprojects%2F<project number>%2Flocations%2Fglobal%2FworkloadIdentityPools%2F<pool>%2Fsubject%2F<subject>`
	// scrubbedAs holds that in, the principal in one of its forms, scrubs
	// to want, its <subject> in place of the ID, and that the scrubbed
	// message holds neither role's ID in any case.
	scrubbedAs := func(name, in, want string) {
		t.Helper()
		got := scrubMessage(in, meta)
		if got != want {
			t.Errorf("the principal %s: scrubbed\n got %q\nwant %q", name, show(got), show(want))
		}
		if !strings.Contains(got, "<subject>") {
			t.Errorf("the principal %s: the scrubbed message names no <subject>", name)
		}
		for whose, v := range map[string]string{"the reader's role ID": roleID, "the writer's role ID": writerRoleID} {
			if strings.Contains(strings.ToLower(got), v) {
				t.Errorf("the principal %s: the scrubbed message still holds %s", name, whose)
			}
		}
	}
	for _, row := range []struct{ name, in, want string }{
		{"percent-encoded", "member " + encoded + " refused", "member " + scrubbedEncoded + " refused"},
		{"percent-encoded, lower-case escapes", "member " + lowerEscapes + " refused",
			"member " + strings.NewReplacer("%2F", "%2f", "%3A", "%3a").Replace(scrubbedEncoded) + " refused"},
		{"two percent-encoded, back to back", "GET /v1/x?members=" + encoded + "&members=" + url.QueryEscape(writerPrincipal) + " refused",
			"GET /v1/x?members=" + scrubbedEncoded + "&members=" + scrubbedEncoded + " refused"},
		{"JSON-escaped", `{"member":"` + jsonEscaped + `"}`, `{"member":"` + strings.ReplaceAll(scrubbedPrincipal, "/", `\/`) + `"}`},
		{"JSON-escaped inside JSON", `{"error":"{\"member\":\"` + jsonInJSON + `\"}"}`,
			`{"error":"{\"member\":\"` + strings.ReplaceAll(scrubbedPrincipal, "/", `\\\/`) + `\"}"}`},
		{"with an upper-case scheme", "member " + upperScheme + " refused", "member PRINCIPAL" + strings.TrimPrefix(scrubbedPrincipal, "principal") + " refused"},
		{"with a subject of another shape", "member " + otherSubject + " refused", "member " + scrubbedPrincipal + " refused"},
		{"followed by a path", principal + "/rest", scrubbedPrincipal + "/rest"},
		{"followed by a comma", principal + ", nothing was sent", scrubbedPrincipal + ", nothing was sent"},
		{"followed by a full stop", "refused " + principal + ".", "refused " + scrubbedPrincipal + "."},
		{"followed by a query", principal + "?alt=json", scrubbedPrincipal + "?alt=json"},
	} {
		scrubbedAs(row.name, row.in, row.want)
	}

	// Each depth of percent-encoding from one to five, url.QueryEscape
	// applied once more each time, so each escape's % is escaped once more
	// (%2F, %252F, … %252525252F); and each run of backslashes before every
	// slash from one to seven (\/ … \\\\\\\/). The deepest rows hold four
	// %25s and seven backslashes, which a separator whose repeat is bounded
	// below those counts does not take.
	for depth := 1; depth <= 5; depth++ {
		in := principal
		for range depth {
			in = url.QueryEscape(in)
		}
		pct := "%" + strings.Repeat("25", depth-1)
		if in != strings.ReplaceAll(encoded, "%", pct) || !strings.Contains(in, pct+"2Fsubject"+pct+"2F"+roleID) {
			t.Fatalf("the principal percent-encoded %d times is not the once-encoded one with each %% escaped %d times more; the row tests nothing", depth, depth-1)
		}
		scrubbedAs(fmt.Sprintf("percent-encoded %d times", depth), "member "+in+" refused",
			"member "+strings.ReplaceAll(scrubbedEncoded, "%", pct)+" refused")
	}
	for backslashes := 1; backslashes <= 7; backslashes++ {
		slash := strings.Repeat(`\`, backslashes) + "/"
		in := strings.ReplaceAll(principal, "/", slash)
		if strings.Count(in, slash) != strings.Count(principal, "/") || !strings.HasSuffix(in, "subject"+slash+roleID) {
			t.Fatalf("the principal with %d backslashes before each slash is not escaped as the row says; the row tests nothing", backslashes)
		}
		scrubbedAs(fmt.Sprintf("with %d backslashes before each slash", backslashes), "member "+in+" refused",
			"member "+strings.ReplaceAll(scrubbedPrincipal, "/", slash)+" refused")
	}

	// The whole principal upper-cased, its path's words included: the
	// subject is still found and replaced, and the role ID, upper-cased, is
	// gone. The rest is compared in any case, the pool by its value: a
	// value of the record is replaced as the record holds it, and this row
	// asks nothing of an upper-cased pool.
	upper := strings.ToUpper(principal)
	if strings.Contains(upper, roleID) || !strings.Contains(upper, "/WORKLOADIDENTITYPOOLS/") {
		t.Fatal("the upper-cased principal is not upper-cased; the row tests nothing")
	}
	got = scrubMessage("member "+upper+" refused", meta)
	if !strings.HasSuffix(got, "/SUBJECT/<subject> refused") ||
		strings.ReplaceAll(strings.ToLower(got), id.Pool, "<pool>") != strings.ToLower("member "+scrubbedPrincipal+" refused") {
		t.Errorf("the principal upper-cased: scrubbed\n got %q\nwant, in any case, %q", show(got), "member "+scrubbedPrincipal+" refused")
	}
	if strings.Contains(strings.ToLower(got), roleID) {
		t.Error("the principal upper-cased: the scrubbed message still holds the reader's role ID")
	}

	// replaceNumber alone: bounded by digits only, every occurrence, and
	// back to back; a URL escape's second digit is the escape's, not a digit
	// beside the number, and only an escape's is: a '%' and a hex digit, in
	// either case, before it; a letter past f, of either case, is none.
	for _, row := range []struct{ in, want string }{
		{n, "<n>"},
		{n + " " + n, "<n> <n>"},
		{"a" + n + "b" + n + "c", "a<n>b<n>c"},
		{n + n, n + n},
		{"0" + n, "0" + n},
		{n + "9", n + "9"},
		{"x" + n[:11] + " " + n[1:], "x" + n[:11] + " " + n[1:]},
		{"projects%20" + n, "projects%20<n>"},
		{"%2F%30" + n, "%2F%30<n>"},
		{"%A0" + n, "%A0<n>"},
		{"%a0" + n, "%a0<n>"},
		{"%G0" + n, "%G0" + n},
		{"%g0" + n, "%g0" + n},
		{"%z0" + n, "%z0" + n},
		{"x20" + n, "x20" + n},
		{"%2" + n, "%2" + n},
		{"", ""},
	} {
		if got := replaceNumber(row.in, n, "<n>"); got != row.want {
			t.Errorf("replaceNumber(%q) = %q; want %q", show(row.in), show(got), show(row.want))
		}
	}

	// No identity values: as before M3b.7, digits and all.
	plain := &config.InstanceMetadata{Name: "atlas", Project: "proj-test1", Identity: fallbackIdentity()}
	msg := "project 482615930274 refused proj-test1's request: 403"
	if got := scrubMessage(msg, plain); got != "project 482615930274 refused <project>'s request: 403" {
		t.Errorf("a record with no identity values scrubbed %q", show(got))
	}
	// The certificate route's reader email, with no reader recorded, so no
	// recorded value names it: emailLike takes it by its shape, which holds
	// every email config.ServiceAccountEmail builds for a drawn account.
	m := *meta
	m.Reader = nil
	if got := scrubMessage("as "+f.ReaderEmail+".", &m); got != "as <account>." {
		t.Errorf("the reader account's email with no reader recorded: %q", show(got))
	}
}
