package cli

import (
	"crypto/rand"
	"crypto/x509"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
)

// The package's record fixture (ADR 0024 M3b.7): every record a test writes
// names its routes, as every record farcast writes does from M3b.7, through
// setTestRoutes. The root fixtures (readerInstance, installedInstance,
// writeRecord, recordInstance, keyholderInstance, newKeyringEnv,
// newStorageEnv, newSharedStreamEnv, newDataEnv, reproSession, vectorMeta and
// the vectors' lab) are thin wrappers over it, on the fallback routes: the
// writer on google_made_key, the reader on uploaded_key, whether a reader is
// recorded or not (the opener refuses a reader route with no reader recorded
// as it refused no reader before M3b.7). A record built inline takes the same
// routes through fallbackIdentity.

// testProjectNumber is the certificate route's project number in the
// fixtures: 12 digits, as Google's are, so a scrub that took a shorter run of
// digits for it would show.
const testProjectNumber = "482615930274"

// testRoutes is a record's routes in a fixture. A zero route is the
// fallback: google_made_key for the writer, uploaded_key for the reader.
type testRoutes struct {
	Writer config.Route
	Reader config.Route
	// Fed, when set, is told of each certificate-route role's provider and
	// the account it impersonates (AddProvider, Bind).
	Fed *kubetest.Federation
	// Now is when the certificate route's store is enrolled; zero is now,
	// so its leaves are fresh and a plan renews nothing.
	Now time.Time
	// Granted records the certificate route's reader as verified
	// read-only, as 'reader grant' does.
	Granted bool
	// PoolViewer, with Fed and the reader on the certificate route, grants
	// the reader's account the pool viewer role at the fake (ADR 0024
	// M3b.12), as the setup's N3 grant does: only then does IAM's API list
	// the pool's providers to it. It is opt-in, so no other federation
	// changes.
	PoolViewer bool
}

// routes is r with its zero routes made the fallbacks.
func (r testRoutes) routes() (writer, reader config.Route) {
	writer, reader = r.Writer, r.Reader
	if writer == "" {
		writer = config.RouteGoogleMadeKey
	}
	if reader == "" {
		reader = config.RouteUploadedKey
	}
	return writer, reader
}

// fallbackIdentity is the identity a record on the fallback routes names: the
// writer on google_made_key, the reader on uploaded_key, each the route alone.
func fallbackIdentity() *config.Identity {
	return &config.Identity{Roles: []config.DeviceRole{
		{Role: config.RoleWriter, Route: config.RouteGoogleMadeKey},
		{Role: config.RoleReader, Route: config.RouteUploadedKey},
	}}
}

// withFallbackRoutes gives meta the fallback routes unless it names some
// already, and returns it.
func withFallbackRoutes(meta *config.InstanceMetadata) *config.InstanceMetadata {
	if meta.Identity == nil {
		meta.Identity = fallbackIdentity()
	}
	return meta
}

// certificateFixture is what setTestRoutes enrolled for the certificate
// route: the store, each role's identity as Enrol made it (nil-valued for a
// role not enrolled), and each certificate-route role's email and audience.
type certificateFixture struct {
	Dir                      string // the instance's identity directory
	Store                    *devicekey.Store
	Reader, Writer           devicekey.Identity
	ReaderEmail, WriterEmail string
	ReaderAudience           string
	WriterAudience           string
}

// setTestRoutes names r's routes in meta.Identity; it does not save meta. A
// fallback route is the route alone. With a role on the certificate route it
// also draws the identity's IDs (devicekey.NewObjectID: the pool, each
// role's provider, the three accounts and the condition's title), takes
// testProjectNumber, enrols this machine's store in the instance's identity
// directory (dir.CreateInstance must have run) for the reader and, with the
// writer there too, the writer, at r.Now, records each role's anchor's
// NotAfter from its certificate, and, for the reader, records meta.Reader
// under the reader account's email in meta.Project, keeping a grant already
// recorded, or making one when r.Granted, with the registry and the bucket
// meta names granted to it (ADR 0024 M3b.11); and, with r.Fed, registers each
// certificate-route role's provider and binds its account. It returns what it
// enrolled, or nil when no role is on the certificate route.
func setTestRoutes(t *testing.T, dir config.Dir, meta *config.InstanceMetadata, r testRoutes) *certificateFixture {
	t.Helper()
	writer, reader := r.routes()
	if writer != config.RouteCertificate && reader != config.RouteCertificate {
		// The project's number a fixture recorded stays (ADR 0024 M3b.11:
		// the plans name their grants' principals by it).
		number := ""
		if meta.Identity != nil {
			number = meta.Identity.ProjectNumber
		}
		meta.Identity = &config.Identity{ProjectNumber: number, Roles: []config.DeviceRole{
			{Role: config.RoleWriter, Route: writer},
			{Role: config.RoleReader, Route: reader},
		}}
		return nil
	}
	draw := func(kind devicekey.ObjectKind) string {
		t.Helper()
		id, err := devicekey.NewObjectID(kind, rand.Reader)
		if err != nil {
			stepFailed(t, "devicekey.NewObjectID", err)
		}
		return id
	}
	id := &config.Identity{
		ProjectNumber: testProjectNumber, Pool: draw(devicekey.PoolID),
		ReaderAccount: draw(devicekey.ServiceAccountID), WriterAccount: draw(devicekey.ServiceAccountID),
		NodeAccount: draw(devicekey.ServiceAccountID), ConditionTitle: draw(devicekey.ConditionTitle),
	}
	roles := []devicekey.Role{devicekey.Reader}
	if writer == config.RouteCertificate {
		roles = append(roles, devicekey.Writer)
	}
	now := r.Now
	if now.IsZero() {
		now = time.Now()
	}
	idDir, err := dir.InstanceIdentityDir(meta.Name)
	if err != nil {
		stepFailed(t, "dir.InstanceIdentityDir", err)
	}
	store, enrolled, err := devicekey.Enrol(rand.Reader, idDir, roles, now)
	if err != nil {
		stepFailed(t, "devicekey.Enrol", err)
	}
	f := &certificateFixture{Dir: idDir, Store: store, Reader: enrolled[0]}
	if len(enrolled) > 1 {
		f.Writer = enrolled[1]
	}
	anchorEnd := func(ident devicekey.Identity) time.Time {
		t.Helper()
		c, err := x509.ParseCertificate(ident.AnchorDER())
		if err != nil {
			stepFailed(t, "x509.ParseCertificate", err)
		}
		return c.NotAfter.UTC()
	}
	// The reader's role is enrolled whatever its route, since a writer is
	// held only beside a reader; it is named on the certificate route only
	// when r puts it there.
	type role struct {
		name    string
		route   config.Route
		ident   devicekey.Identity
		account string
		email   *string
		aud     *string
	}
	for _, ro := range []role{
		{config.RoleWriter, writer, f.Writer, id.WriterAccount, &f.WriterEmail, &f.WriterAudience},
		{config.RoleReader, reader, f.Reader, id.ReaderAccount, &f.ReaderEmail, &f.ReaderAudience},
	} {
		if ro.route != config.RouteCertificate {
			id.Roles = append(id.Roles, config.DeviceRole{Role: ro.name, Route: ro.route})
			continue
		}
		provider := draw(devicekey.ProviderID)
		id.Roles = append(id.Roles, config.DeviceRole{Role: ro.name, Route: config.RouteCertificate, Provider: provider, AnchorNotAfter: anchorEnd(ro.ident)})
		email, err := config.ServiceAccountEmail(ro.account, meta.Project)
		if err != nil {
			stepFailed(t, "config.ServiceAccountEmail", err)
		}
		aud, err := kube.Audience(id.ProjectNumber, id.Pool, provider)
		if err != nil {
			stepFailed(t, "kube.Audience", err)
		}
		*ro.email, *ro.aud = email, aud
		if r.Fed != nil {
			r.Fed.AddProvider(id.ProjectNumber, id.Pool, provider, ro.ident.AnchorDER(), ro.ident.ID().Hex())
			r.Fed.Bind(ro.ident.ID().Hex(), email)
			if r.PoolViewer && ro.name == config.RoleReader {
				r.Fed.GrantPoolViewer(email)
			}
		}
	}
	meta.Identity = id
	if reader == config.RouteCertificate {
		rd := &config.Reader{Email: f.ReaderEmail}
		if meta.Reader != nil {
			rd.GrantedAt, rd.Scope = meta.Reader.GrantedAt, meta.Reader.Scope
			rd.Repository, rd.Bucket = meta.Reader.Repository, meta.Reader.Bucket
		}
		if r.Granted {
			// 'reader grant' verifies the reader and grants it the
			// registry and the bucket the record names (ADR 0024 M3b.11).
			rd.GrantedAt, rd.Scope = readerGrantedAt, readerScopeMetered
			rd.Repository = registryPrefix(meta)
			if meta.Storage != nil {
				rd.Bucket = meta.Storage.Bucket
			}
		}
		meta.Reader = rd
	}
	if _, err := config.CheckedIdentity(meta); err != nil {
		stepFailed(t, "the fixture's identity is refused", err)
	}
	return f
}

// stepFailed fails the test at a step of its setup: the step, and err as
// printable shows it. A raw config or devicekey error can name an absolute
// path, and a failure message of these tests quotes none, nor an email, a
// project number or a drawn ID.
func stepFailed(t testing.TB, step string, err error) {
	t.Helper()
	t.Fatalf("%s: %s", step, printable(err.Error()))
}

// identityCall is one call the logging identity seam saw: the store's open
// (Op "Open"), or one of its methods, with the role and purpose the store
// was opened for, and, for OpenForWrite (ADR 0024 M3b.8), the kind of the
// consent it was given (zero for every other call, and for none).
type identityCall struct {
	Op      string
	Role    kube.Identity
	Purpose rolePurpose
	Consent devicekey.ConsentKind
}

// identityLog is every call through the identity seam a test installed with
// useCertificateSeams.
type identityLog struct {
	mu    sync.Mutex
	calls []identityCall
}

func (l *identityLog) add(c identityCall) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.calls = append(l.calls, c)
}

// Calls is a copy of what the seam saw, in order.
func (l *identityLog) Calls() []identityCall {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.calls)
}

// loggedStore is the real store behind the logging seam.
type loggedStore struct {
	s       identityStore
	log     *identityLog
	role    kube.Identity
	purpose rolePurpose
}

// RoleState logs the role it is asked for, not the seam's: anything but
// devicekey's Reader is logged as the writer.
func (s loggedStore) RoleState(r devicekey.Role) error {
	asked := kube.Writer
	if r == devicekey.Reader {
		asked = kube.Reader
	}
	s.log.add(identityCall{Op: "RoleState", Role: asked, Purpose: s.purpose})
	return s.s.RoleState(r)
}

func (s loggedStore) OpenForRead(rnd io.Reader, now time.Time) (devicekey.Identity, error) {
	s.log.add(identityCall{Op: "OpenForRead", Role: s.role, Purpose: s.purpose})
	return s.s.OpenForRead(rnd, now)
}

// OpenForWrite logs the kind of consent it was given (ADR 0024 M3b.8), so a
// test tells --confirm's, a terminal's yes and --yes apart.
func (s loggedStore) OpenForWrite(c devicekey.Consent, rnd io.Reader, now time.Time) (devicekey.Identity, error) {
	s.log.add(identityCall{Op: "OpenForWrite", Role: s.role, Purpose: s.purpose, Consent: c.Kind()})
	return s.s.OpenForWrite(c, rnd, now)
}

// Erase logs release's erase of the store (ADR 0024 M3b.13) with the role
// and purpose the store was opened for, and erases it.
func (s loggedStore) Erase() error {
	s.log.add(identityCall{Op: "Erase", Role: s.role, Purpose: s.purpose})
	return s.s.Erase()
}

// useCertificateSeams sets the certificate route's two seams for the rest of
// the test: the identity store's opener to devicekey's, logged (devicekey's
// reads bypass config.ObserveReads), and the federation to a loopback one
// over fake. It restores both, and empties the opener's cache of
// credentials, when the test ends.
//
// The cleanup cannot wait on an open: it takes the role cache's lock with
// TryLock, under which openRole reads both seams. If an open still holds the
// lock (one blocked inside certificateReaderCredential, which a test's guard
// has given up on), it reports that and leaves the seams and the cache as
// they are, deliberately leaked: restoring the seams under a running open is
// a data race, and waiting on the lock would hang the package until its
// -timeout. A later certificate-route open in the same process then waits on
// that lock.
func useCertificateSeams(t *testing.T, fake *kubetest.Federation) *identityLog {
	t.Helper()
	log := &identityLog{}
	prevOpener, prevFed := identityOpener, newFederation
	identityOpener = func(dir string, role kube.Identity, purpose rolePurpose) (identityStore, error) {
		log.add(identityCall{Op: "Open", Role: role, Purpose: purpose})
		s, err := openDeviceStore(dir, role, purpose)
		if err != nil {
			return nil, err
		}
		return loggedStore{s: s, log: log, role: role, purpose: purpose}, nil
	}
	newFederation = func() (*kube.Federation, error) {
		return kube.NewLoopbackFederation(fake.STSAddr(), fake.IAMAddr(), fake.IAMAPIAddr(), fake.Roots())
	}
	t.Cleanup(func() {
		if !roleCredentials.mu.TryLock() {
			t.Error("openRole still holds the role cache's lock")
			return
		}
		defer roleCredentials.mu.Unlock()
		clear(roleCredentials.m)
		identityOpener, newFederation = prevOpener, prevFed
	})
	return log
}

// forgetRoleCredentials empties openRole's cache of credentials.
func forgetRoleCredentials() {
	roleCredentials.mu.Lock()
	defer roleCredentials.mu.Unlock()
	clear(roleCredentials.m)
}

// certificateReaderInstance records a loopback instance whose reader is on
// the certificate route and whose writer is on writer's route (zero is
// google_made_key), as readerInstance does on the fallback routes: this
// machine's store is enrolled (setTestRoutes), fake knows its providers and
// accounts, and a cluster fake started with opts, the federation and the
// reader's RBAC, as 'reader grant' renders it for the metered namespaces
// (farcast-system and namespaces), records the reader's requests as
// "reader" and, with the writer on the certificate route, the federated
// writer's as fedWriterLabel (ADR 0024 M3b.8). The writer's credentials.yaml,
// registered under id "writer", sits beside it, so a test can show the
// reader path never opens it. The seams are set (useCertificateSeams).
func certificateReaderInstance(t *testing.T, name string, writer config.Route, granted bool, namespaces []string, opts ...kubetest.Option) (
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
	f := setTestRoutes(t, dir, meta, testRoutes{Writer: writer, Reader: config.RouteCertificate, Fed: fake, Granted: granted})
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
