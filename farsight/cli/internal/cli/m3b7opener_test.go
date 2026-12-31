package cli

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
)

// ADR 0024 M3b.7's one role opener, openRole, on each route a record names,
// and every refusal it makes: its words, fixed and naming the step, its one
// sentinel and kind, and no path, email, number or ID in any of them. The
// certificate route's reader is built once per role per identity store per
// process, and the two seams of that route refuse in this package's tests
// unless a test sets them.

// Patterns of what no refusal, and no failure message of these tests, may
// carry: an absolute path, an email, a run of digits a project number could
// be, and an ID drawn for the certificate route (a pool's, a provider's, an
// account's, a condition's title or a role's).
//
// The two ID patterns take a run wherever it stands, with no word boundary
// asked of either side: an ID after a percent-encoded slash (%2F<id>) or
// inside a longer word has none, and a run longer than an ID is taken whole.
// They take lower-case runs only, as the IDs are drawn; a test that
// upper-cases a drawn value redacts it by value (redactValues).
var (
	m3b7AbsPath = regexp.MustCompile(`(?:^|[\s"'(=:,])/[^\s"'(),]+`)
	m3b7Email   = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+`)
	m3b7Digits  = regexp.MustCompile(`[0-9]{9,}`)
	m3b7LongID  = regexp.MustCompile(`[a-z][a-z0-9]{29,}`)
	m3b7HexID   = regexp.MustCompile(`[0-9a-f]{32,}`)
)

// printable is s with every absolute path, email, drawn ID and long run of
// digits replaced, so a failure message may quote what a refusal said
// without quoting any of them. A role ID's run goes first, the other IDs
// next and the digits last: a role ID that starts with a digit, taken first
// from its first letter, would keep the digits before it, and one holding a
// run of nine digits or more, taken first as digits, would be left in pieces
// too short to be taken for an ID.
func printable(s string) string {
	s = m3b7AbsPath.ReplaceAllString(s, " <path>")
	s = m3b7Email.ReplaceAllString(s, "<email>")
	s = m3b7HexID.ReplaceAllString(s, "<id>")
	s = m3b7LongID.ReplaceAllString(s, "<id>")
	return m3b7Digits.ReplaceAllString(s, "<digits>")
}

// redactValues is s with every one of values replaced, whatever its case,
// longest first, so a value inside another is not left half replaced. A test
// whose failure message may quote a drawn value in a form printable's
// patterns do not take, upper-cased among them, passes the values here
// first.
func redactValues(s string, values ...string) string {
	vs := slices.Clone(values)
	slices.SortStableFunc(vs, func(a, b string) int { return len(b) - len(a) })
	for _, v := range vs {
		if v == "" {
			continue
		}
		s = regexp.MustCompile(`(?i)`+regexp.QuoteMeta(v)).ReplaceAllLiteralString(s, "<value>")
	}
	return s
}

// printable and holdsSecretShape take an ID of a drawn kind's shape
// wherever it stands: after a percent-encoded slash, between two, after an
// underscore; printable takes a role ID whole when it starts with a digit,
// and when it holds a run of nine digits or more, which is not first taken
// for a project number with the rest of the ID left in pieces. The IDs are
// fixed, each of a drawn kind's shape, and no failure message quotes one.
func TestPrintableTakesAnIDWhereverItStands(t *testing.T) {
	roleID := "0a1b2c3d4e5f60718293a4b5c6d7e8f9"                 // a role ID's shape: 32 lower-case hex
	poolID := "p" + strings.Repeat("q7", 15) + "r"               // a pool's or a provider's: 32, a letter first, no hex letter
	accountID := "s" + strings.Repeat("t8", 14) + "u"            // an account's or a condition title's: 30
	digitsInside := "abcdef" + "01234567890123456789" + "abcdef" // a role ID's shape, twenty digits inside
	if len(roleID) != 32 || len(poolID) != 32 || len(accountID) != 30 || len(digitsInside) != 32 {
		t.Fatal("an ID here is not of its kind's length; the rows test nothing")
	}
	for _, row := range []struct{ name, id, in, want string }{
		{"a role ID after a percent-encoded slash", roleID, "subject%2F" + roleID + " refused", "subject%2F<id> refused"},
		{"a pool's ID between percent-encoded slashes", poolID, "workloadIdentityPools%2F" + poolID + "%2Fsubject", "workloadIdentityPools%2F<id>%2Fsubject"},
		{"an account's ID after an underscore", accountID, "member_" + accountID + ".", "member_<id>."},
		{"a role ID holding a run of digits", digitsInside, "role " + digitsInside + " refused", "role <id> refused"},
	} {
		if got := printable(row.in); got != row.want {
			t.Errorf("printable of %s: the ID left whole %v, the message otherwise as it was %v; want the ID replaced by <id>",
				row.name, strings.Contains(got, row.id), got == row.in)
		}
		if !holdsSecretShape(row.in) {
			t.Errorf("holdsSecretShape does not see %s", row.name)
		}
	}
}

// holdsSecretShape reports whether msg names an absolute path, an email, a
// long run of digits or a drawn ID, or any of the values given.
func holdsSecretShape(msg string, values ...string) bool {
	for _, v := range values {
		if v != "" && strings.Contains(msg, v) {
			return true
		}
	}
	return m3b7AbsPath.MatchString(msg) || m3b7Email.MatchString(msg) || m3b7Digits.MatchString(msg) ||
		m3b7LongID.MatchString(msg) || m3b7HexID.MatchString(msg)
}

// certInstanceAt is certificateReaderInstance on r's routes, its store
// enrolled at r.Now: the reader on the certificate route, the writer on
// r.Writer's (zero is google_made_key), fake told of each certificate-route
// role, and a cluster fake started with opts, the federation and the
// reader's RBAC for namespaces, which records the reader's requests as
// "reader" and a federated writer's as fedWriterLabel. credentials.yaml sits
// beside it, and the seams are set (useCertificateSeams).
func certInstanceAt(t *testing.T, name string, r testRoutes, namespaces []string, opts ...kubetest.Option) (
	*kubetest.Server, *kubetest.Federation, config.Dir, *config.InstanceMetadata, *certificateFixture, *identityLog) {
	t.Helper()
	dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
	if err := dir.CreateInstance(name); err != nil {
		stepFailed(t, "dir.CreateInstance", err)
	}
	meta := &config.InstanceMetadata{
		Name: name, Provider: "gke", Project: "proj-test1", Region: "us-central1",
		Cluster: "farcast-" + name, Status: config.InstanceRunning,
	}
	fake := kubetest.NewFederation(t)
	r.Reader, r.Fed = config.RouteCertificate, fake
	f := setTestRoutes(t, dir, meta, r)
	rbac, err := renderReaderRBAC(f.ReaderEmail, namespaces)
	if err != nil {
		stepFailed(t, "renderReaderRBAC", err)
	}
	opts = append(append([]kubetest.Option{kubetest.WithFederation(fake), kubetest.WithRBAC(f.ReaderEmail, rbac)}, federatedIdentities(f)...), opts...)
	s := kubetest.New(t, opts...)
	meta.Endpoint = s.Endpoint()
	if err := dir.SaveInstanceMetadata(name, meta); err != nil {
		stepFailed(t, "dir.SaveInstanceMetadata", err)
	}
	if err := os.WriteFile(filepath.Join(dir.InstancePath(name), "cluster-ca.crt"), s.CAPEM(), 0o600); err != nil {
		stepFailed(t, "os.WriteFile", err)
	}
	saveWriterKey(t, dir, name, s)
	loaded, err := dir.LoadInstanceMetadata(name)
	if err != nil {
		stepFailed(t, "dir.LoadInstanceMetadata", err)
	}
	return s, fake, dir, loaded, f, useCertificateSeams(t, fake)
}

// cachedRoles is how many credentials openRole's cache holds.
func cachedRoles() int {
	roleCredentials.mu.Lock()
	defer roleCredentials.mu.Unlock()
	return len(roleCredentials.m)
}

// treeOf is every file under root and its bytes, and every directory and
// its mode, so a test can show an open changed nothing in a store. A FIFO is
// recorded by its mode, never opened.
func treeOf(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		if !info.Mode().IsRegular() {
			out[rel] = info.Mode().String()
			return nil
		}
		// The lock of a run at work is no part of what is kept, but one that a
		// run left behind is told as any other file.
		if name, lock := strings.CutPrefix(rel, "run-"); lock && config.Dir(root).RunInProgress(strings.TrimSuffix(name, ".lock")) {
			return nil
		}
		b, err := os.ReadFile(p)
		if errors.Is(err, fs.ErrPermission) {
			// A file the test made unreadable is told by its mode.
			out[rel] = info.Mode().String()
			return nil
		}
		if err != nil {
			return err
		}
		out[rel] = info.Mode().String() + " " + string(b)
		return nil
	})
	if err != nil {
		t.Fatalf("walk the store: %s", printable(err.Error()))
	}
	return out
}

// sameTree reports whether two treeOf results are the same, naming only
// the relative paths that differ.
func sameTree(t *testing.T, what string, before, after map[string]string) {
	t.Helper()
	for p, b := range before {
		if a, ok := after[p]; !ok || a != b {
			t.Errorf("%s changed or removed %s in the store", what, p)
		}
	}
	for p := range after {
		if _, ok := before[p]; !ok {
			t.Errorf("%s wrote %s in the store", what, p)
		}
	}
}

// The fallback routes open as before M3b.7, and never through either of
// the certificate route's seams: the writer's Google-made key from
// credentials.yaml, the reader's uploaded key from reader.key. The
// certificate route's reader is a federated credential for the reader's
// account, from this machine's identity store opened for the purpose given,
// and opening it sends nothing and reads neither key file.
func TestOpenRoleOnEachRoute(t *testing.T) {
	t.Run("fallback routes", func(t *testing.T) {
		s := kubetest.New(t)
		dir, meta := readerInstance(t, s, "atlas", true)
		var mu sync.Mutex
		var seamCalls int
		prevOpener, prevFed := identityOpener, newFederation
		t.Cleanup(func() { identityOpener, newFederation = prevOpener, prevFed })
		identityOpener = func(string, kube.Identity, rolePurpose) (identityStore, error) {
			mu.Lock()
			defer mu.Unlock()
			seamCalls++
			return nil, errors.New("test: the fallback routes reached the identity store")
		}
		newFederation = func() (*kube.Federation, error) {
			mu.Lock()
			defer mu.Unlock()
			seamCalls++
			return nil, errors.New("test: the fallback routes reached the federation")
		}

		creds, err := dir.LoadInstanceCredentials("atlas")
		if err != nil {
			stepFailed(t, "dir.LoadInstanceCredentials", err)
		}
		writer, err := kube.ParseServiceAccountJSON([]byte(creds.ServiceAccountKey))
		if err != nil {
			stepFailed(t, "kube.ParseServiceAccountJSON", err)
		}
		reads := observeConfigReads(t)
		w, err := openRole(clusterRef{Dir: dir, Meta: meta, Identity: kube.Writer, Consent: writerConsent(consentYes, true)}, purposeWrite)
		if err != nil || w.Federated() || w.Email != writer.Email || w.PrivateKeyID != writer.PrivateKeyID || !bytes.Equal(w.PrivateKeyPEM, writer.PrivateKeyPEM) {
			t.Errorf("the writer on google_made_key: federated %v, the installer's key %v (kind %s); want the installer's key",
				w.Federated(), w.Email == writer.Email, kindOf(classified(err)))
		}
		r, err := openRole(clusterRef{Dir: dir, Meta: meta, Identity: kube.Reader}, purposeRead)
		if err != nil || r.Federated() || r.Email != meta.Reader.Email || r.PrivateKeyID != meta.Reader.KeyID || len(r.PrivateKeyPEM) == 0 {
			t.Errorf("the reader on uploaded_key: federated %v, the recorded reader %v (kind %s); want reader.key under its key id",
				r.Federated(), r.Email == meta.Reader.Email, kindOf(classified(err)))
		}
		got := reads()
		for _, file := range []string{"credentials.yaml", "reader.key"} {
			if !slices.Contains(got, filepath.Join(dir.InstancePath("atlas"), file)) {
				t.Errorf("the fallback routes never read %s", file)
			}
		}
		if seamCalls != 0 {
			t.Errorf("the fallback routes called the certificate route's seams %d times; want none", seamCalls)
		}
		if n := cachedRoles(); n != 0 {
			t.Errorf("the key routes left %d credentials in the cache; they are not cached", n)
		}
		if n := len(s.Requests()); n != 0 {
			t.Errorf("opening the roles sent %d requests", n)
		}
	})

	t.Run("the certificate reader", func(t *testing.T) {
		s, fake, dir, meta, f, log := certificateReaderInstance(t, "atlas", "", true, nil)
		reads := observeConfigReads(t)
		cred, err := openRole(clusterRef{Dir: dir, Meta: meta, Identity: kube.Reader}, purposePlan)
		if err != nil {
			t.Fatalf("the certificate reader refused (kind %s): %s", kindOf(classified(err)), printable(err.Error()))
		}
		if !cred.Federated() || cred.Role() != kube.Reader || cred.Email != f.ReaderEmail || cred.PrivateKeyID != "" || cred.PrivateKeyPEM != nil {
			t.Errorf("the certificate reader: federated %v, role %q, the reader's account %v, a key id %v, a key %v; want the reader's federated credential alone",
				cred.Federated(), cred.Role(), cred.Email == f.ReaderEmail, cred.PrivateKeyID != "", cred.PrivateKeyPEM != nil)
		}
		want := []identityCall{{Op: "Open", Role: kube.Reader, Purpose: purposePlan}, {Op: "OpenForRead", Role: kube.Reader, Purpose: purposePlan}}
		if calls := log.Calls(); !slices.Equal(calls, want) {
			t.Errorf("the identity store saw %+v; want %+v", calls, want)
		}
		for _, file := range []string{"credentials.yaml", "reader.key"} {
			if slices.Contains(reads(), filepath.Join(dir.InstancePath("atlas"), file)) {
				t.Errorf("the certificate reader read %s", file)
			}
		}
		if n := len(fake.Requests()) + len(s.Requests()); n != 0 {
			t.Errorf("opening the certificate reader sent %d requests; a credential sends nothing until it is used", n)
		}
	})

	t.Run("routes M3b.7 does not open", func(t *testing.T) {
		fake := kubetest.NewFederation(t)
		log := useCertificateSeams(t, fake)
		for _, row := range []struct {
			name           string
			writer, reader config.Route
			recorded       bool // a reader is recorded
			edit           func(*config.InstanceMetadata)
			as             kube.Identity
			want           string
		}{
			{"no writer", config.RouteNone, config.RouteUploadedKey, true, nil, kube.Writer,
				`instance "atlas"'s record names no writer on this machine; 'farcast device add atlas --role writer' adds it, from M3b.16`},
			{"the public-key writer", config.RoutePublicKey, config.RouteUploadedKey, true, nil, kube.Writer,
				`instance "atlas"'s writer on the public-key route opens from M3b.18`},
			{"the public-key reader", config.RouteGoogleMadeKey, config.RoutePublicKey, true, nil, kube.Reader,
				`instance "atlas"'s reader on the public-key route opens from M3b.18; nothing was sent`},
			{"an uploaded-key writer", config.RouteUploadedKey, config.RouteUploadedKey, true, nil, kube.Writer,
				`instance "atlas"'s writer on the uploaded-key route opens from M3b.17`},
			{"a Google-made-key reader", config.RouteGoogleMadeKey, config.RouteGoogleMadeKey, true, nil, kube.Reader,
				`instance "atlas"'s reader on the google_made_key route is not one farcast opens; nothing was sent`},
			{"no reader, a reader recorded", config.RouteGoogleMadeKey, config.RouteNone, true, nil, kube.Reader,
				`instance "atlas" has no reader identity; run 'farcast reader init atlas'`},
			{"no identity, the reader", "", "", true, func(m *config.InstanceMetadata) { m.Identity = nil }, kube.Reader,
				`instance "atlas"'s record names no identity route; a farcast before M3b.7 wrote it, and that is not supported`},
			{"no identity, the writer", "", "", true, func(m *config.InstanceMetadata) { m.Identity = nil }, kube.Writer,
				`instance "atlas"'s record names no identity route; a farcast before M3b.7 wrote it, and that is not supported`},
			{"no roles, the writer", "", "", true, func(m *config.InstanceMetadata) { m.Identity = &config.Identity{} }, kube.Writer,
				`instance "atlas"'s record names no identity route; a farcast before M3b.7 wrote it, and that is not supported`},
			{"an identity config refuses", "", "", true, func(m *config.InstanceMetadata) { m.Identity.Pool = "Not-A-Pool-0001" }, kube.Reader,
				`instance "atlas"'s record of its identity is refused (%s)`},
			{"a route config does not know", "", "", true, func(m *config.InstanceMetadata) { m.Identity.Roles[0].Route = "keyless" }, kube.Writer,
				`instance "atlas"'s record of its identity is refused (%s)`},
		} {
			t.Run(row.name, func(t *testing.T) {
				dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
				if err := dir.CreateInstance("atlas"); err != nil {
					stepFailed(t, "dir.CreateInstance", err)
				}
				meta := &config.InstanceMetadata{Name: "atlas", Provider: "gke", Project: "proj-test1", Region: "us-central1", Endpoint: "uid.us-central1.gke.goog"}
				if row.recorded {
					meta.Reader = &config.Reader{Email: readerEmail("atlas", "proj-test1"), KeyID: strings.Repeat("ab", 20), GrantedAt: readerGrantedAt}
				}
				setTestRoutes(t, dir, meta, testRoutes{Writer: row.writer, Reader: row.reader, Fed: fake, Granted: true})
				if err := dir.SaveInstanceCredentials("atlas", &config.InstanceCredentials{Provider: "gke", ServiceAccountKey: standInKey}); err != nil {
					stepFailed(t, "dir.SaveInstanceCredentials", err)
				}
				if err := os.WriteFile(filepath.Join(dir.InstancePath("atlas"), "reader.key"), []byte("KEY"), 0o600); err != nil {
					stepFailed(t, "os.WriteFile", err)
				}
				want := row.want
				if row.edit != nil {
					row.edit(meta)
					if strings.Contains(want, "%s") {
						_, cerr := config.CheckedIdentity(meta)
						if cerr == nil || !errors.Is(cerr, config.ErrIdentityRecord) {
							t.Fatalf("config accepts the edited identity (%v); the row tests nothing", cerr != nil)
						}
						if strings.Contains(cerr.Error(), "Not-A-Pool") || strings.Contains(cerr.Error(), "keyless") {
							t.Fatal("config's refusal quotes the value; the row cannot show the opener keeps it out")
						}
						want = fmt.Sprintf(want, cerr)
					}
				}
				before := len(log.Calls())
				reads := observeConfigReads(t)
				// The writer with a consent (ADR 0024 M3b.8), so its route is
				// what refuses it; the certificate route's writer opens from
				// M3b.8 (TestTheWriterOpensOnlyWithConsent).
				cred, err := openRole(clusterRef{Dir: dir, Meta: meta, Identity: row.as, Consent: writerConsent(consentYes, true)}, purposeRead)
				if err == nil {
					t.Fatalf("opened %s (federated %v); want a refusal", row.as, cred.Federated())
				}
				if err.Error() != want {
					t.Errorf("refused\n got %q\nwant %q", printable(err.Error()), want)
				}
				if !errors.Is(err, errCredentialMissing) || errors.Is(err, errCredentialExpired) || kindOf(classified(err)) != kindCredentialMissing {
					t.Errorf("refused as kind %s; want credential_missing alone", kindOf(classified(err)))
				}
				if holdsSecretShape(err.Error(), dir.Path()) {
					t.Errorf("the refusal names a path, an email, a number or an ID: %q", printable(err.Error()))
				}
				if calls := log.Calls()[before:]; len(calls) != 0 {
					t.Errorf("a refused route reached the identity store: %+v", calls)
				}
				for _, file := range []string{"credentials.yaml", "reader.key"} {
					if slices.Contains(reads(), filepath.Join(dir.InstancePath("atlas"), file)) {
						t.Errorf("a refused route read %s", file)
					}
				}
			})
		}
		if n := len(fake.Requests()); n != 0 {
			t.Errorf("the refusals sent %d requests to the federation", n)
		}
	})
}

// The certificate route's reader is checked against its record before the
// store is opened: a reader recorded (it holds the grant), under its
// account's email in the record's project, and verified read-only unless
// reader grant's own verification opens it. Each refusal is in fixed words
// that quote no email, opens no store and sends nothing.
func TestOpenRoleHoldsTheCertificateReaderToItsRecord(t *testing.T) {
	s, fake, dir, meta, f, log := certificateReaderInstance(t, "atlas", "", true, nil)
	for _, row := range []struct {
		name string
		edit func(m *config.InstanceMetadata)
		want string
	}{
		{"no reader recorded", func(m *config.InstanceMetadata) { m.Reader = nil },
			`instance "atlas"'s reader on the certificate route is not recorded on this machine; 'farcast device add atlas' records it, from M3b.16; nothing was sent`},
		{"the writer's account recorded as the reader", func(m *config.InstanceMetadata) {
			email, err := config.ServiceAccountEmail(m.Identity.WriterAccount, m.Project)
			if err != nil {
				stepFailed(t, "config.ServiceAccountEmail", err)
			}
			m.Reader = &config.Reader{Email: email, GrantedAt: readerGrantedAt}
		}, `instance "atlas" records a reader email that is not its reader account's on the certificate route; nothing was sent`},
		{"the reader's account in another project", func(m *config.InstanceMetadata) {
			m.Project = "proj-test2"
		}, `instance "atlas" records a reader email that is not its reader account's on the certificate route; nothing was sent`},
		{"the uploaded-key reader's email", func(m *config.InstanceMetadata) {
			m.Reader = &config.Reader{Email: readerEmail("atlas", m.Project), GrantedAt: readerGrantedAt}
		}, `instance "atlas" records a reader email that is not its reader account's on the certificate route; nothing was sent`},
		{"not verified read-only", func(m *config.InstanceMetadata) {
			m.Reader = &config.Reader{Email: m.Reader.Email}
		}, `instance "atlas"'s reader has not been verified read-only; run 'farcast reader grant atlas'`},
	} {
		t.Run(row.name, func(t *testing.T) {
			m := *meta
			row.edit(&m)
			_, err := openRole(clusterRef{Dir: dir, Meta: &m, Identity: kube.Reader}, purposeRead)
			if err == nil {
				t.Fatal("opened; want a refusal")
			}
			if err.Error() != row.want {
				t.Errorf("refused\n got %q\nwant %q", printable(err.Error()), row.want)
			}
			if kindOf(classified(err)) != kindCredentialMissing {
				t.Errorf("refused as kind %s; want credential_missing", kindOf(classified(err)))
			}
			if holdsSecretShape(err.Error(), dir.Path(), f.ReaderEmail, f.WriterEmail) {
				t.Errorf("the refusal names a path, an email, a number or an ID: %q", printable(err.Error()))
			}
		})
	}
	if calls := log.Calls(); len(calls) != 0 {
		t.Errorf("a refused record reached the identity store: %+v", calls)
	}

	// reader grant's verification opens a reader not yet verified, and the
	// store's log records that purpose.
	m := *meta
	m.Reader = &config.Reader{Email: meta.Reader.Email}
	cred, err := openRole(clusterRef{Dir: dir, Meta: &m, Identity: kube.Reader, Verifying: true}, purposeOf(clusterRef{Identity: kube.Reader, Verifying: true}))
	if err != nil || !cred.Federated() || cred.Email != f.ReaderEmail {
		t.Errorf("reader grant's verification of an unverified reader: federated %v (kind %s); want the reader's federated credential",
			cred.Federated(), kindOf(classified(err)))
	}
	want := []identityCall{{Op: "Open", Role: kube.Reader, Purpose: purposeVerify}, {Op: "OpenForRead", Role: kube.Reader, Purpose: purposeVerify}}
	if calls := log.Calls(); !slices.Equal(calls, want) {
		t.Errorf("the identity store saw %+v; want %+v", calls, want)
	}
	if n := len(fake.Requests()) + len(s.Requests()); n != 0 {
		t.Errorf("the refusals and the open sent %d requests", n)
	}
}

// A reader not yet verified read-only, on either route M3b.7 opens for it
// (uploaded_key and the certificate route), is told what verifies it by
// whether this machine opens the writer (writerOpensHere): with the writer
// on google_made_key, run 'reader grant'; on any other writer route, where
// 'reader grant' opens the writer first and so refuses, that the grant
// verifies it and when (writerStep): M3b.17 on the uploaded-key route and
// M3b.18 on the public-key route, and, with the record naming no writer
// (route none, or no writer entry), that it opens the writer, which this
// machine's record names none of, and that 'device add' adds it, from
// M3b.16. Since M3b.8 the certificate route's writer opens here, and its
// remedy is google_made_key's (ADR 0024 M3b.8). Each refusal
// is credential_missing, opens no store, reads neither key file and sends
// nothing.
func TestOpenRoleNamesTheGrantRemedyByTheWritersRoute(t *testing.T) {
	const head = `instance "atlas"'s reader has not been verified read-only; `
	writers := []struct {
		name   string
		writer config.Route
		drop   bool // the record has no writer entry at all
		want   string
	}{
		{"google_made_key", config.RouteGoogleMadeKey, false, head + `run 'farcast reader grant atlas'`},
		{"certificate", config.RouteCertificate, false, head + `run 'farcast reader grant atlas'`},
		{"uploaded_key", config.RouteUploadedKey, false,
			head + `'farcast reader grant atlas' verifies it from M3b.17, when the writer on the uploaded-key route opens`},
		{"public_key", config.RoutePublicKey, false,
			head + `'farcast reader grant atlas' verifies it from M3b.18, when the writer on the public-key route opens`},
		{"none", config.RouteNone, false,
			head + `'farcast reader grant atlas' verifies it; it opens the instance's writer, and this machine's record names none; ` +
				`'farcast device add atlas --role writer' adds it, from M3b.16`},
		{"no writer entry", config.RouteNone, true,
			head + `'farcast reader grant atlas' verifies it; it opens the instance's writer, and this machine's record names none; ` +
				`'farcast device add atlas --role writer' adds it, from M3b.16`},
	}
	// fixture holds meta to the row: the writer's entry dropped when the row
	// says so (and only then), the writer and the reader on their routes, and
	// an identity config accepts.
	fixture := func(t *testing.T, meta *config.InstanceMetadata, writer, reader config.Route, drop bool) {
		t.Helper()
		if drop {
			meta.Identity.Roles = slices.DeleteFunc(meta.Identity.Roles, func(r config.DeviceRole) bool { return r.Role == config.RoleWriter })
		}
		if _, named := meta.Identity.RouteOf(config.RoleWriter); named == drop {
			t.Fatalf("the record names a writer: %v; the row wants one named: %v", named, !drop)
		}
		if routeOf(meta, config.RoleWriter) != writer || routeOf(meta, config.RoleReader) != reader {
			t.Fatal("the fixture's routes are not the row's; the row tests nothing")
		}
		if _, err := config.CheckedIdentity(meta); err != nil {
			stepFailed(t, "the row's identity is refused", err)
		}
	}
	// refused checks one ungranted reader's refusal, of a reader recorded and
	// not verified: its exact words, its kind, nothing secret in it, and
	// neither key file read.
	refused := func(t *testing.T, dir config.Dir, meta *config.InstanceMetadata, want string, secrets ...string) {
		t.Helper()
		if meta.Reader == nil || !meta.Reader.GrantedAt.IsZero() {
			t.Fatal("the fixture's reader is not recorded, or is verified; the row tests nothing")
		}
		reads := observeConfigReads(t)
		cred, err := openRole(clusterRef{Dir: dir, Meta: meta, Identity: kube.Reader}, purposeRead)
		if err == nil {
			t.Fatalf("opened the reader (federated %v); want a refusal", cred.Federated())
		}
		if err.Error() != want {
			t.Errorf("refused\n got %q\nwant %q", printable(err.Error()), want)
		}
		if !errors.Is(err, errCredentialMissing) || errors.Is(err, errCredentialExpired) || kindOf(classified(err)) != kindCredentialMissing {
			t.Errorf("refused as kind %s; want credential_missing alone", kindOf(classified(err)))
		}
		if holdsSecretShape(err.Error(), append([]string{dir.Path()}, secrets...)...) {
			t.Errorf("the refusal names a path, an email, a number or an ID: %q", printable(err.Error()))
		}
		for _, file := range []string{"credentials.yaml", "reader.key"} {
			if slices.Contains(reads(), filepath.Join(dir.InstancePath("atlas"), file)) {
				t.Errorf("a reader not verified read %s", file)
			}
		}
	}

	t.Run("the certificate reader", func(t *testing.T) {
		for _, w := range writers {
			t.Run(w.name, func(t *testing.T) {
				s, fake, dir, meta, f, log := certificateReaderInstance(t, "atlas", w.writer, false, nil)
				fixture(t, meta, w.writer, config.RouteCertificate, w.drop)
				refused(t, dir, meta, w.want, f.ReaderEmail, f.WriterEmail)
				if calls := log.Calls(); len(calls) != 0 {
					t.Errorf("a reader not verified reached the identity store: %+v", calls)
				}
				if n := cachedRoles(); n != 0 {
					t.Errorf("a refusal left %d credentials in the cache", n)
				}
				if n := len(fake.Requests()) + len(s.Requests()); n != 0 {
					t.Errorf("the refusal sent %d requests", n)
				}
			})
		}
	})

	t.Run("the uploaded-key reader", func(t *testing.T) {
		fake := kubetest.NewFederation(t)
		log := useCertificateSeams(t, fake)
		for _, w := range writers {
			t.Run(w.name, func(t *testing.T) {
				dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
				if err := dir.CreateInstance("atlas"); err != nil {
					stepFailed(t, "dir.CreateInstance", err)
				}
				// A Google endpoint, so the reader recorded is the one
				// farcast derives there, with its key uploaded.
				meta := &config.InstanceMetadata{
					Name: "atlas", Provider: "gke", Project: "proj-test1", Region: "us-central1", Endpoint: "uid.us-central1.gke.goog",
					Reader: &config.Reader{Email: readerEmail("atlas", "proj-test1"), KeyID: strings.Repeat("ab", 20)},
				}
				setTestRoutes(t, dir, meta, testRoutes{Writer: w.writer, Reader: config.RouteUploadedKey, Fed: fake})
				fixture(t, meta, w.writer, config.RouteUploadedKey, w.drop)
				if err := dir.SaveInstanceCredentials("atlas", &config.InstanceCredentials{Provider: "gke", ServiceAccountKey: standInKey}); err != nil {
					stepFailed(t, "dir.SaveInstanceCredentials", err)
				}
				if err := os.WriteFile(filepath.Join(dir.InstancePath("atlas"), "reader.key"), []byte("KEY"), 0o600); err != nil {
					stepFailed(t, "os.WriteFile", err)
				}
				before := len(log.Calls())
				refused(t, dir, meta, w.want, meta.Reader.Email)
				if calls := log.Calls()[before:]; len(calls) != 0 {
					t.Errorf("an uploaded-key reader reached the identity store: %+v", calls)
				}
			})
		}
		if n := len(fake.Requests()); n != 0 {
			t.Errorf("the refusals sent %d requests to the federation", n)
		}
	})
}

// The record's checks come before openRole's cache of credentials. Once
// reader grant's verifying open has cached the reader's credential for an
// instance's store, an open of that store that is not verifying is refused
// in its own words, and handed nothing from the cache, for the record not
// verified read-only, for a record naming another reader email, and for one
// naming no identity route; the cache still holds the one credential, and
// the store is not asked again.
func TestOpenRoleChecksTheRecordBeforeTheCache(t *testing.T) {
	s, fake, dir, meta, f, log := certificateReaderInstance(t, "atlas", "", false, nil)
	if !meta.Reader.GrantedAt.IsZero() {
		t.Fatal("the fixture's reader is verified; the test needs one that is not")
	}
	cred, err := openRole(clusterRef{Dir: dir, Meta: meta, Identity: kube.Reader, Verifying: true}, purposeVerify)
	if err != nil || !cred.Federated() || cred.Email != f.ReaderEmail {
		t.Fatalf("reader grant's verifying open: federated %v, the reader's account %v (kind %s); want the reader's credential",
			cred.Federated(), cred.Email == f.ReaderEmail, kindOf(classified(err)))
	}
	if n := cachedRoles(); n != 1 {
		t.Fatalf("the verifying open left %d credentials in the cache; want the reader's one", n)
	}
	asked := len(log.Calls())
	writer, err := config.ServiceAccountEmail(meta.Identity.WriterAccount, meta.Project)
	if err != nil {
		stepFailed(t, "config.ServiceAccountEmail", err)
	}
	for _, row := range []struct {
		name string
		edit func(*config.InstanceMetadata)
		want string
	}{
		{"the same record, not verified read-only", func(*config.InstanceMetadata) {},
			`instance "atlas"'s reader has not been verified read-only; run 'farcast reader grant atlas'`},
		{"another reader email, verified", func(m *config.InstanceMetadata) {
			m.Reader = &config.Reader{Email: writer, GrantedAt: readerGrantedAt, Scope: readerScopeMetered}
		}, `instance "atlas" records a reader email that is not its reader account's on the certificate route; nothing was sent`},
		{"no identity route", func(m *config.InstanceMetadata) { m.Identity = nil }, msgNoRoute("atlas")},
	} {
		t.Run(row.name, func(t *testing.T) {
			m := *meta
			row.edit(&m)
			got, err := openRole(clusterRef{Dir: dir, Meta: &m, Identity: kube.Reader}, purposeRead)
			if err == nil {
				t.Fatalf("handed a credential (federated %v, the reader's account %v); want a refusal", got.Federated(), got.Email == f.ReaderEmail)
			}
			if err.Error() != row.want {
				t.Errorf("refused\n got %q\nwant %q", printable(err.Error()), row.want)
			}
			if kindOf(classified(err)) != kindCredentialMissing {
				t.Errorf("refused as kind %s; want credential_missing", kindOf(classified(err)))
			}
			if n := cachedRoles(); n != 1 {
				t.Errorf("the cache holds %d credentials; want the verifying open's one", n)
			}
			if calls := log.Calls()[asked:]; len(calls) != 0 {
				t.Errorf("a refused record reached the identity store: %+v", calls)
			}
		})
	}
	if n := len(fake.Requests()) + len(s.Requests()); n != 0 {
		t.Errorf("the opens sent %d requests", n)
	}
}

// Each way this machine's identity store can fail the reader's open is a
// refusal in fixed words naming the instance, the role and the step, never
// devicekey's or config's text, which names an absolute path; it wraps one
// sentinel of cli's (credential_missing, or credential_expired for an
// expired anchor) and not the store's own, sends nothing, leaves nothing in
// the cache and changes nothing in the store. Each row is a real store on
// disk, through openCluster as a read command opens it.
func TestOpenRoleRefusesAStoreInFixedWords(t *testing.T) {
	const (
		stepDir   = "the instance's identity directory"
		stepStore = "this machine's identity store"
		stepKeys  = "the role's keys"

		wordsMissing     = "the store, or a file in it, is missing"
		wordsPath        = "a directory on its path is not a private directory of its own"
		wordsUnsafe      = "a directory or file of the store is readable by other accounts on this machine, or is not a plain file"
		wordsNoRole      = "this machine holds no keys for the role"
		wordsInterrupted = "an anchor renewal's commit was interrupted"
		wordsInconsist   = "the role's keys and certificates do not belong together"
		wordsPermission  = "the store, or a file in it, cannot be read or written (permission denied)"
		wordsExpired     = "the role's anchor on this machine has expired, and a human paste renews it"
	)
	day := 24 * time.Hour
	for _, row := range []struct {
		name     string
		enrolled time.Duration // how long ago the store was enrolled
		edit     func(t *testing.T, f *certificateFixture)
		root     bool // the row needs a user who cannot read a mode-000 file
		step     string
		words    string
		sentinel error
		theirs   []error // what the store or config said, which the refusal must not match
	}{
		{"no identity directory", 0, func(t *testing.T, f *certificateFixture) {
			if err := os.RemoveAll(f.Dir); err != nil {
				stepFailed(t, "os.RemoveAll", err)
			}
		}, false, stepStore, wordsMissing, errCredentialMissing, []error{fs.ErrNotExist}},
		{"an identity directory others can reach", 0, func(t *testing.T, f *certificateFixture) {
			if err := os.Chmod(f.Dir, 0o755); err != nil {
				stepFailed(t, "os.Chmod", err)
			}
		}, false, stepDir, wordsPath, errCredentialMissing, []error{config.ErrUnsafePath}},
		{"a symbolic link for the identity directory", 0, func(t *testing.T, f *certificateFixture) {
			if err := os.Rename(f.Dir, f.Dir+".real"); err != nil {
				stepFailed(t, "os.Rename", err)
			}
			if err := os.Symlink(f.Dir+".real", f.Dir); err != nil {
				stepFailed(t, "os.Symlink", err)
			}
		}, false, stepDir, wordsPath, errCredentialMissing, []error{config.ErrUnsafePath}},
		{"a reader directory others can reach", 0, func(t *testing.T, f *certificateFixture) {
			if err := os.Chmod(filepath.Join(f.Dir, "reader"), 0o755); err != nil {
				stepFailed(t, "os.Chmod", err)
			}
		}, false, stepStore, wordsUnsafe, errCredentialMissing, []error{devicekey.ErrUnsafeMode}},
		{"no reader keys", 0, func(t *testing.T, f *certificateFixture) {
			if err := os.RemoveAll(filepath.Join(f.Dir, "reader")); err != nil {
				stepFailed(t, "os.RemoveAll", err)
			}
		}, false, stepKeys, wordsNoRole, errCredentialMissing, []error{devicekey.ErrNoRole}},
		{"an anchor renewal interrupted", 0, func(t *testing.T, f *certificateFixture) {
			if err := os.Rename(filepath.Join(f.Dir, "reader"), filepath.Join(f.Dir, "reader.next")); err != nil {
				stepFailed(t, "os.Rename", err)
			}
		}, false, stepKeys, wordsInterrupted, errCredentialMissing, []error{devicekey.ErrRenewalInterrupted}},
		{"a leaf of another store", 0, func(t *testing.T, f *certificateFixture) {
			other := filepath.Join(t.TempDir(), "other")
			if _, _, err := devicekey.Enrol(rand.Reader, other, []devicekey.Role{devicekey.Reader}, time.Now()); err != nil {
				stepFailed(t, "devicekey.Enrol", err)
			}
			b, err := os.ReadFile(filepath.Join(other, "reader", "leaf.crt"))
			if err != nil {
				stepFailed(t, "os.ReadFile", err)
			}
			if err := os.WriteFile(filepath.Join(f.Dir, "reader", "leaf.crt"), b, 0o600); err != nil {
				stepFailed(t, "os.WriteFile", err)
			}
		}, false, stepKeys, wordsInconsist, errCredentialMissing, []error{devicekey.ErrInconsistent}},
		{"a FIFO for the leaf's key", 0, func(t *testing.T, f *certificateFixture) {
			key := filepath.Join(f.Dir, "reader", "leaf.key")
			if err := os.Remove(key); err != nil {
				stepFailed(t, "os.Remove", err)
			}
			if err := syscall.Mkfifo(key, 0o600); err != nil {
				t.Skipf("no FIFO on this system: %s", printable(err.Error()))
			}
		}, false, stepKeys, wordsUnsafe, errCredentialMissing, []error{devicekey.ErrUnsafeMode}},
		{"a leaf key no one may read", 0, func(t *testing.T, f *certificateFixture) {
			if err := os.Chmod(filepath.Join(f.Dir, "reader", "leaf.key"), 0o000); err != nil {
				stepFailed(t, "os.Chmod", err)
			}
		}, true, stepKeys, wordsPermission, errCredentialMissing, []error{fs.ErrPermission}},
		{"a due leaf whose renewal cannot be written", 60 * day, func(t *testing.T, f *certificateFixture) {
			if err := os.Chmod(filepath.Join(f.Dir, "reader"), 0o500); err != nil {
				stepFailed(t, "os.Chmod", err)
			}
		}, true, stepKeys, wordsPermission, errCredentialMissing, []error{fs.ErrPermission}},
		{"an expired anchor", 391 * day, nil, false, stepKeys, wordsExpired, errCredentialExpired, []error{devicekey.ErrAnchorExpired}},
	} {
		t.Run(row.name, func(t *testing.T) {
			s, fake, dir, meta, f, log := certInstanceAt(t, "atlas", testRoutes{Now: time.Now().Add(-row.enrolled), Granted: true}, nil)
			t.Cleanup(func() {
				// Leave the temporary directory removable.
				_ = os.Chmod(f.Dir, 0o700)
				_ = os.Chmod(filepath.Join(f.Dir, "reader"), 0o700)
				_ = os.Chmod(filepath.Join(f.Dir, "reader", "leaf.key"), 0o600)
			})
			if row.edit != nil {
				row.edit(t, f)
			}
			if row.root {
				if _, err := os.ReadFile(filepath.Join(f.Dir, "reader", "leaf.key")); err == nil && row.enrolled == 0 {
					t.Skip("running as a user who can read a mode-000 file; the row would prove nothing")
				}
				if row.enrolled != 0 {
					probe := filepath.Join(f.Dir, "reader", "probe")
					if err := os.WriteFile(probe, nil, 0o600); err == nil {
						_ = os.Remove(probe)
						t.Skip("running as a user who can write a mode-0500 directory; the row would prove nothing")
					}
				}
			}
			var before map[string]string
			if _, err := os.Lstat(f.Dir); err == nil {
				before = treeOf(t, f.Dir)
			}
			want := fmt.Sprintf("instance %q's reader on the certificate route was not opened at %s: %s; nothing was sent", "atlas", row.step, row.words)

			done := make(chan error, 1)
			go func() {
				cl, err := openCluster(clusterRef{Dir: dir, Meta: meta, Identity: kube.Reader, Warn: &bytes.Buffer{}})
				if cl != nil {
					err = errors.New("test: openCluster built a client")
				}
				done <- err
			}()
			var err error
			select {
			case err = <-done:
			case <-time.After(10 * time.Second):
				// What is bounded is this test's wait on the open, 10 s and
				// then 5 s more, not the open itself. A reader blocked on the
				// FIFO is released by a writer's open; one blocked on
				// anything else is reported as still blocked and left
				// running. If it blocks holding the role cache's lock, the
				// cleanup (useCertificateSeams) reports that too and leaves
				// the lock, the cache and the seams as they are, so the test
				// still ends in about 15 s; a later certificate-route open in
				// this process then waits on that lock.
				if w, oerr := os.OpenFile(filepath.Join(f.Dir, "reader", "leaf.key"), os.O_WRONLY|syscall.O_NONBLOCK, 0); oerr == nil {
					_ = w.Close()
				}
				select {
				case err := <-done:
					t.Fatalf("the open blocked on a file of the store (released, it refused: %v)", err != nil)
				case <-time.After(5 * time.Second):
					t.Fatal("the open is still blocked once the FIFO was released: it waits on something else")
				}
			}
			if err == nil {
				t.Fatal("the reader opened; want a refusal")
			}
			if err.Error() != want {
				t.Errorf("refused\n got %q\nwant %q", printable(err.Error()), want)
			}
			if !errors.Is(err, row.sentinel) {
				t.Errorf("the refusal (kind %s) does not match its sentinel", kindOf(classified(err)))
			}
			wantKind := kindCredentialMissing
			if row.sentinel == errCredentialExpired {
				wantKind = kindCredentialExpired
				if errors.Is(err, errCredentialMissing) {
					t.Error("an expired anchor also matches errCredentialMissing")
				}
			}
			if got := kindOf(classified(err)); got != wantKind {
				t.Errorf("kind %s; want %s", got, wantKind)
			}
			for _, theirs := range row.theirs {
				if errors.Is(err, theirs) {
					t.Errorf("the refusal wraps the store's or config's own error (%s); it wraps cli's sentinel alone", printable(theirs.Error()))
				}
			}
			if holdsSecretShape(err.Error(), dir.Path(), f.Dir) {
				t.Errorf("the refusal names a path, an email, a number or an ID: %q", printable(err.Error()))
			}
			if n := len(fake.Requests()) + len(s.Requests()); n != 0 {
				t.Errorf("a refused open sent %d requests", n)
			}
			if n := cachedRoles(); n != 0 {
				t.Errorf("a refused open left %d credentials in the cache", n)
			}
			if before != nil {
				sameTree(t, "a refused open", before, treeOf(t, f.Dir))
			}
			if len(log.Calls()) == 0 && row.step != stepDir {
				t.Error("the store was never asked; the row did not reach the step it names")
			}
		})
	}
}

// After a due leaf's renewal fails for want of a writable directory, which
// is refused in fixed words, caches nothing and leaves nothing behind in the
// store, the next open, with the directory writable, renews it (N10's
// default: a read may renew the reader's leaf in identity/reader/), exchanges
// the new leaf, and changes nothing else in the store. As a user who can
// write a mode-0500 directory (root) the failing half is skipped, and the
// renewal is shown alone.
func TestOpenRoleRenewsADueReaderLeaf(t *testing.T) {
	_, fake, dir, meta, f, log := certInstanceAt(t, "atlas", testRoutes{Now: time.Now().Add(-60 * 24 * time.Hour), Granted: true}, nil)
	ref := clusterRef{Dir: dir, Meta: meta, Identity: kube.Reader}
	readerDir := filepath.Join(f.Dir, "reader")
	t.Cleanup(func() { _ = os.Chmod(readerDir, 0o700) })
	before := treeOf(t, f.Dir)

	if err := os.Chmod(readerDir, 0o500); err != nil {
		stepFailed(t, "make the reader's directory read-only", err)
	}
	probe := filepath.Join(readerDir, "probe")
	if err := os.WriteFile(probe, nil, 0o600); err == nil {
		_ = os.Remove(probe)
		t.Log("running as a user who can write a mode-0500 directory; the failed renewal is skipped")
	} else {
		_, err := openRole(ref, purposeRead)
		want := `instance "atlas"'s reader on the certificate route was not opened at the role's keys: ` +
			`the store, or a file in it, cannot be read or written (permission denied); nothing was sent`
		if err == nil || err.Error() != want || kindOf(classified(err)) != kindCredentialMissing {
			t.Errorf("a renewal that cannot be written (kind %s):\n got %q\nwant %q", kindOf(classified(err)), printable(fmt.Sprint(err)), want)
		}
		if n := cachedRoles(); n != 0 {
			t.Errorf("a failed renewal left %d credentials in the cache", n)
		}
	}
	if err := os.Chmod(readerDir, 0o700); err != nil {
		stepFailed(t, "make the reader's directory writable again", err)
	}
	sameTree(t, "a failed renewal", before, treeOf(t, f.Dir))
	if n := len(fake.Requests()); n != 0 {
		t.Errorf("a failed renewal sent %d requests", n)
	}

	opens := len(log.Calls())
	cred, err := openRole(ref, purposeRead)
	if err != nil {
		t.Fatalf("a due leaf refused (kind %s): %s", kindOf(classified(err)), printable(err.Error()))
	}
	after := treeOf(t, f.Dir)
	for p := range after {
		if _, ok := before[p]; !ok {
			t.Errorf("the renewal left %s in the store", p)
		}
	}
	for p, b := range before {
		changed := after[p] != b
		renewed := p == filepath.Join("reader", "leaf.key") || p == filepath.Join("reader", "leaf.crt")
		if changed != renewed {
			t.Errorf("%s changed %v; want only the reader's leaf and its key renewed", p, changed)
		}
	}
	if calls := log.Calls()[opens:]; len(calls) != 2 {
		t.Errorf("the identity store saw %+v; want one open and one open for a read", calls)
	}
	// The exchange presents the renewed leaf, not the enrolled one.
	tok, err := kube.TokenSourceFor(cred, kube.ScopesCluster)
	if err != nil {
		t.Fatalf("no token source (kind %s)", kindOf(classified(err)))
	}
	if _, _, err := tok.Token(t.Context()); err != nil {
		t.Fatalf("no token (kind %s): %s", kindOf(classified(err)), printable(err.Error()))
	}
	for _, r := range fake.Requests() {
		if r.Server == "sts" && (len(r.PeerCertificates) != 1 || bytes.Equal(r.PeerCertificates[0], f.Reader.LeafDER())) {
			t.Error("the exchange presented the enrolled leaf, not the renewed one")
		}
	}
}

// identityStoreRefused is the whole mapping from what the store or config
// said to what a command says, for each sentinel the open can meet, each
// wrapped here with an absolute path as devicekey and config wrap theirs:
// the text is fixed (instance, role, step, meaning), the path is gone, and
// the refusal matches one of cli's sentinels, or none (kind internal), and
// never the error it was made from.
func TestIdentityStoreRefusedMapsEveryError(t *testing.T) {
	const abs = "/Users/someone/Library/farcast/instances/atlas/identity/reader/leaf.key"
	head := `instance "atlas"'s reader on the certificate route was not opened at the role's keys: `
	tail := "; nothing was sent"
	pathErr := func(e error) error { return &fs.PathError{Op: "open", Path: abs, Err: e} }
	for _, row := range []struct {
		name     string
		err      error
		sentinel error // nil: kind internal
		words    string
	}{
		{"an expired anchor", fmt.Errorf("devicekey: %s: %w", abs, devicekey.ErrAnchorExpired), errCredentialExpired,
			"the role's anchor on this machine has expired, and a human paste renews it"},
		{"no role", fmt.Errorf("devicekey: %s: %w", abs, devicekey.ErrNoRole), errCredentialMissing,
			"this machine holds no keys for the role"},
		{"an unsafe mode", fmt.Errorf("devicekey: %s: %w", abs, devicekey.ErrUnsafeMode), errCredentialMissing,
			"a directory or file of the store is readable by other accounts on this machine, or is not a plain file"},
		{"inconsistent", fmt.Errorf("devicekey: reader/leaf.crt: %w", devicekey.ErrInconsistent), errCredentialMissing,
			"the role's keys and certificates do not belong together"},
		{"a renewal interrupted", fmt.Errorf("devicekey: the reader role: %w", devicekey.ErrRenewalInterrupted), errCredentialMissing,
			"an anchor renewal's commit was interrupted"},
		{"an unsafe path", fmt.Errorf("%s is mode 0755, which other accounts on this machine can reach: %w", abs, config.ErrUnsafePath), errCredentialMissing,
			"a directory on its path is not a private directory of its own"},
		{"missing", fmt.Errorf("devicekey: %w", pathErr(syscall.ENOENT)), errCredentialMissing,
			"the store, or a file in it, is missing"},
		{"permission", fmt.Errorf("devicekey: %w", pathErr(syscall.EACCES)), errCredentialMissing,
			"the store, or a file in it, cannot be read or written (permission denied)"},
		{"a renewal's write without permission", fmt.Errorf("devicekey: write %s: %w", abs, pathErr(syscall.EACCES)), errCredentialMissing,
			"the store, or a file in it, cannot be read or written (permission denied)"},
		{"no consent", devicekey.ErrNoConsent, nil,
			"the role's keys open only after the command's consent"},
		{"a renewal's write that fails otherwise", fmt.Errorf("devicekey: write %s: %w", abs, pathErr(syscall.ENOSPC)), nil,
			"the store could not be opened, or the role's leaf could not be renewed"},
		{"anything else", fmt.Errorf("devicekey: %s is larger than 65536 bytes; a key or certificate is not", abs), nil,
			"the store could not be opened, or the role's leaf could not be renewed"},
	} {
		t.Run(row.name, func(t *testing.T) {
			err := identityStoreRefused("atlas", config.RoleReader, stepKeysOpen, row.err)
			if want := head + row.words + tail; err.Error() != want {
				t.Errorf("\n got %q\nwant %q", printable(err.Error()), want)
			}
			if strings.Contains(err.Error(), "/") {
				t.Errorf("the refusal names a path: %q", printable(err.Error()))
			}
			if errors.Is(err, row.err) || errors.Unwrap(row.err) != nil && errors.Is(err, errors.Unwrap(row.err)) {
				t.Error("the refusal wraps the error it was made from")
			}
			for _, s := range []error{errCredentialMissing, errCredentialExpired} {
				if errors.Is(err, s) != (s == row.sentinel) {
					t.Errorf("matches %v: %v; want only %v", s, errors.Is(err, s), row.sentinel)
				}
			}
			wantKind := kindInternal
			switch row.sentinel {
			case errCredentialMissing:
				wantKind = kindCredentialMissing
			case errCredentialExpired:
				wantKind = kindCredentialExpired
			}
			if got := kindOf(classified(err)); got != wantKind {
				t.Errorf("kind %s; want %s", got, wantKind)
			}
		})
	}
	// The other two steps name themselves.
	for step, at := range map[string]string{stepIdentityDir: "the instance's identity directory", stepStoreOpen: "this machine's identity store"} {
		err := identityStoreRefused("atlas", config.RoleReader, step, devicekey.ErrNoRole)
		if want := `instance "atlas"'s reader on the certificate route was not opened at ` + at + ": this machine holds no keys for the role" + tail; err.Error() != want {
			t.Errorf("at %s:\n got %q\nwant %q", at, printable(err.Error()), want)
		}
	}
}

// m3b7Store is an identity store whose answers a test sets.
type m3b7Store struct {
	stateErr error
	ident    devicekey.Identity
	openErr  error
	opened   *int
}

func (s m3b7Store) RoleState(devicekey.Role) error { return s.stateErr }

func (s m3b7Store) OpenForRead(io.Reader, time.Time) (devicekey.Identity, error) {
	if s.opened != nil {
		*s.opened++
	}
	return s.ident, s.openErr
}

// OpenForWrite answers as the real store does without a consent
// (devicekey.ErrNoConsent, nothing counted), and as OpenForRead otherwise.
func (s m3b7Store) OpenForWrite(c devicekey.Consent, _ io.Reader, _ time.Time) (devicekey.Identity, error) {
	if !c.Given() {
		return devicekey.Identity{}, devicekey.ErrNoConsent
	}
	if s.opened != nil {
		*s.opened++
	}
	return s.ident, s.openErr
}

// Erase erases nothing (ADR 0024 M3b.13): no test of this store releases.
func (s m3b7Store) Erase() error { return nil }

// openRole names the step at which the store failed it, the store's open or
// its keys'; the federation is built before any key is opened, so an
// environment kube refuses renews no leaf, and its refusal, like every
// other of kube's, passes through as kube made it, with its kind.
func TestOpenRoleNamesTheStepAndPassesKubesRefusals(t *testing.T) {
	_, fake, dir, meta, _, _ := certificateReaderInstance(t, "atlas", "", true, nil)
	ref := clusterRef{Dir: dir, Meta: meta, Identity: kube.Reader}
	abs := filepath.Join(dir.Path(), "instances", "atlas", "identity")
	loopback := func() (*kube.Federation, error) {
		return kube.NewLoopbackFederation(fake.STSAddr(), fake.IAMAddr(), fake.IAMAPIAddr(), fake.Roots())
	}
	var opened int
	// kube's refusal of this process's environment, as NewFederation makes
	// it: passed through as it is, the same error.
	errUnsafeHere := fmt.Errorf("kube: GODEBUG asks for HTTP/2 frame logging: %w", kube.ErrUnsafeEnvironment)
	for _, row := range []struct {
		name   string
		fed    func() (*kube.Federation, error)
		opener func(string, kube.Identity, rolePurpose) (identityStore, error)
		want   string // the refusal's text; "" checks kind alone
		kind   string
		is     error
	}{
		{"the store's open", loopback, func(string, kube.Identity, rolePurpose) (identityStore, error) {
			return nil, fmt.Errorf("devicekey: %s: %w", abs, devicekey.ErrUnsafeMode)
		}, `instance "atlas"'s reader on the certificate route was not opened at this machine's identity store: a directory or file of the store is readable by other accounts on this machine, or is not a plain file; nothing was sent`,
			kindCredentialMissing, errCredentialMissing},
		{"the keys' open", loopback, func(string, kube.Identity, rolePurpose) (identityStore, error) {
			return m3b7Store{openErr: fmt.Errorf("devicekey: %s: %w", abs, devicekey.ErrAnchorExpired), opened: &opened}, nil
		}, `instance "atlas"'s reader on the certificate route was not opened at the role's keys: the role's anchor on this machine has expired, and a human paste renews it; nothing was sent`,
			kindCredentialExpired, errCredentialExpired},
		{"an environment kube refuses", func() (*kube.Federation, error) {
			return nil, errUnsafeHere
		}, func(string, kube.Identity, rolePurpose) (identityStore, error) {
			return m3b7Store{ident: devicekey.Identity{}, opened: &opened}, nil
		}, errUnsafeHere.Error(), kindUnsafeEnvironment, errUnsafeHere},
		{"keys kube cannot use", loopback, func(string, kube.Identity, rolePurpose) (identityStore, error) {
			return m3b7Store{ident: devicekey.Identity{}, opened: &opened}, nil
		}, "kube: the federated credential has no usable client certificate; nothing was sent", kindCredentialMissing, kube.ErrCredentialInvalid},
	} {
		t.Run(row.name, func(t *testing.T) {
			forgetRoleCredentials()
			opened = 0
			prevOpener, prevFed := identityOpener, newFederation
			t.Cleanup(func() { identityOpener, newFederation = prevOpener, prevFed })
			identityOpener, newFederation = row.opener, row.fed
			_, err := openRole(ref, purposeRead)
			if err == nil {
				t.Fatal("opened; want a refusal")
			}
			if err.Error() != row.want {
				t.Errorf("\n got %q\nwant %q", printable(err.Error()), row.want)
			}
			if !errors.Is(err, row.is) || kindOf(classified(err)) != row.kind {
				t.Errorf("kind %s; want %s", kindOf(classified(err)), row.kind)
			}
			if row.kind == kindUnsafeEnvironment && opened != 0 {
				t.Error("the reader's keys were opened in an environment kube refuses")
			}
			if n := cachedRoles(); n != 0 {
				t.Errorf("a refusal left %d credentials in the cache", n)
			}
		})
	}
	if n := len(fake.Requests()); n != 0 {
		t.Errorf("the refusals sent %d requests", n)
	}
}

// One federated credential per role per process (design D5.1): every
// consumer of the certificate route's reader in one process is handed the
// same credential, so its leaf is exchanged at STS once, however many
// clients use it and however many callers open it at once. The cache is
// keyed by the identity store and the role: another instance's store is
// another credential. A refusal is not cached, and the key routes are not
// cached at all: each open reads its key.
func TestOpenRoleExchangesOncePerRolePerProcess(t *testing.T) {
	s, fake, dir, meta, f, log := certificateReaderInstance(t, "atlas", "", true, nil)
	ref := clusterRef{Dir: dir, Meta: meta, Identity: kube.Reader, Warn: &bytes.Buffer{}}

	// Two consumers, each its own cluster client, each reading.
	for i := range 2 {
		cl, err := openCluster(ref)
		if err != nil {
			t.Fatalf("consumer %d refused (kind %s)", i, kindOf(classified(err)))
		}
		if _, err := cl.Namespaces(t.Context()); err != nil {
			t.Fatalf("consumer %d's read failed (kind %s): %s", i, kindOf(classified(err)), printable(err.Error()))
		}
	}
	want := []identityCall{{Op: "Open", Role: kube.Reader, Purpose: purposeRead}, {Op: "OpenForRead", Role: kube.Reader, Purpose: purposeRead}}
	if calls := log.Calls(); !slices.Equal(calls, want) {
		t.Errorf("two consumers made the identity store see %+v; want one open, once", calls)
	}
	exchanges := func() (sts, iam int) {
		for _, r := range fake.Requests() {
			switch r.Server {
			case "sts":
				sts++
			case "iam":
				iam++
				if path, err := url.PathUnescape(r.Path); err != nil || !strings.Contains(path, "/serviceAccounts/"+f.ReaderEmail+":generateAccessToken") {
					t.Error("an impersonation named an account other than the reader's")
				}
			}
		}
		return sts, iam
	}
	if sts, iam := exchanges(); sts != 1 || iam < 1 {
		t.Errorf("two consumers made %d exchanges and %d impersonations; want one exchange", sts, iam)
	}
	for _, r := range s.Requests() {
		if r.As != "reader" {
			t.Errorf("the cluster saw %s %s as someone other than the reader", r.Method, r.Path)
		}
	}

	// Callers at once, after the cache is emptied: one open of the store.
	forgetRoleCredentials()
	var wg sync.WaitGroup
	emails := make([]string, 8)
	for i := range emails {
		wg.Go(func() {
			cred, err := openRole(ref, purposeRead)
			if err != nil {
				t.Errorf("caller %d refused (kind %s)", i, kindOf(classified(err)))
				return
			}
			emails[i] = cred.Email
		})
	}
	wg.Wait()
	if calls := log.Calls(); len(calls) != 4 {
		t.Errorf("eight callers at once made the store see %d calls in all; want one more open and one more open for a read", len(calls))
	}
	for i, e := range emails {
		if e != f.ReaderEmail {
			t.Errorf("caller %d was handed another account's credential", i)
		}
	}
	if n := cachedRoles(); n != 1 {
		t.Errorf("the cache holds %d credentials; want the reader's one", n)
	}

	// Another instance's store is another credential.
	other := &config.InstanceMetadata{Name: "lab", Provider: "gke", Project: "proj-test1", Region: "us-central1", Endpoint: meta.Endpoint}
	if err := dir.CreateInstance("lab"); err != nil {
		stepFailed(t, "dir.CreateInstance", err)
	}
	lab := setTestRoutes(t, dir, other, testRoutes{Reader: config.RouteCertificate, Fed: fake, Granted: true})
	cred, err := openRole(clusterRef{Dir: dir, Meta: other, Identity: kube.Reader}, purposeRead)
	if err != nil || cred.Email != lab.ReaderEmail || cred.Email == f.ReaderEmail {
		t.Errorf("another instance's reader: its own account %v (kind %s); want its own credential", cred.Email == lab.ReaderEmail, kindOf(classified(err)))
	}
	if n := cachedRoles(); n != 2 {
		t.Errorf("the cache holds %d credentials; want one per store", n)
	}

	// A refusal is not cached: the store opened again once it is fixed.
	forgetRoleCredentials()
	reader := filepath.Join(f.Dir, "reader")
	if err := os.Chmod(reader, 0o755); err != nil {
		stepFailed(t, "os.Chmod", err)
	}
	if _, err := openRole(ref, purposeRead); err == nil {
		t.Fatal("a store others can reach opened")
	}
	if err := os.Chmod(reader, 0o700); err != nil {
		stepFailed(t, "os.Chmod", err)
	}
	opens := len(log.Calls())
	if _, err := openRole(ref, purposeRead); err != nil {
		t.Fatalf("the fixed store refused (kind %s)", kindOf(classified(err)))
	}
	if n := len(log.Calls()) - opens; n != 2 {
		t.Errorf("after a refusal the store saw %d more calls; want it opened again", n)
	}

	// The key routes: each open reads reader.key.
	ks := kubetest.New(t)
	kdir, kmeta := readerInstance(t, ks, "atlas", true)
	reads := observeConfigReads(t)
	for range 2 {
		if _, err := openRole(clusterRef{Dir: kdir, Meta: kmeta, Identity: kube.Reader}, purposeRead); err != nil {
			t.Fatalf("the uploaded-key reader refused (kind %s)", kindOf(classified(err)))
		}
	}
	key := filepath.Join(kdir.InstancePath("atlas"), "reader.key")
	n := 0
	for _, p := range reads() {
		if p == key {
			n++
		}
	}
	if n != 2 {
		t.Errorf("two opens of the uploaded-key reader read reader.key %d times; want each to read it", n)
	}
}

// The certificate route's seams refuse in this package's tests unless a
// test sets them (refusingdefaults_test.go): a certificate-route record
// opened with neither set is refused at the federation, before the store,
// and with only the federation set, at the store's open, in fixed words;
// either way nothing is sent and nothing is cached. A Google federation, the
// product default, never pairs with a loopback test cluster: a test that
// forgot both would still send nothing.
func TestCertificateRouteSeamsRefuseInTests(t *testing.T) {
	refusingOpener, refusingFed := identityOpener, newFederation
	s, fake, dir, meta, _, _ := certificateReaderInstance(t, "atlas", "", true, nil)
	loopbackFed := newFederation
	ref := clusterRef{Dir: dir, Meta: meta, Identity: kube.Reader, Warn: &bytes.Buffer{}}

	identityOpener, newFederation = refusingOpener, refusingFed
	if _, err := openCluster(ref); !errors.Is(err, errRefusingDefault) {
		t.Errorf("with neither seam set: kind %s; want the refusing default", kindOf(classified(err)))
	}

	newFederation = loopbackFed
	_, err := openCluster(ref)
	want := `instance "atlas"'s reader on the certificate route was not opened at this machine's identity store: the store could not be opened, or the role's leaf could not be renewed; nothing was sent`
	if err == nil || err.Error() != want || kindOf(classified(err)) != kindInternal {
		t.Errorf("with the store's seam unset: kind %s; want %q", kindOf(classified(err)), want)
	}

	identityOpener, newFederation = openDeviceStore, kube.NewFederation
	cl, err := openCluster(ref)
	if cl != nil || !errors.Is(err, kube.ErrEndpointRefused) {
		t.Errorf("a Google federation against a loopback cluster: client %v, kind %s; want endpoint_refused", cl != nil, kindOf(classified(err)))
	}
	if n := len(fake.Requests()) + len(s.Requests()); n != 0 {
		t.Errorf("the refusals sent %d requests", n)
	}
}
