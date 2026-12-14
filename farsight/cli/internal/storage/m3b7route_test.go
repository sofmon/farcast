package storage

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sync"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
)

// absolutePath is an absolute path in an error's text, which no failure
// message here quotes.
var absolutePath = regexp.MustCompile(`(?:^|[\s"'(=:,])/[^\s"'(),]+`)

// pathless is err's text with every absolute path replaced. Its pattern
// stops at ',', '(' and ')', which t.TempDir keeps from a subtest's name,
// so no subtest's name in this package holds them (fix round 6, whole6
// F3).
func pathless(err error) string {
	if err == nil {
		return "no error"
	}
	return absolutePath.ReplaceAllString(err.Error(), " <path>")
}

// routeRecord records name with its writer on writer's route and its reader
// on the certificate route, provider as its compute provider, and no
// credentials.yaml: Open reads the writer's route alone of the identity, so
// the record names the routes and nothing else of it. It returns the path of
// the record's metadata.yaml.
func routeRecord(t *testing.T, dir config.Dir, name, provider string, writer config.Route) string {
	t.Helper()
	return identityRecord(t, dir, name, provider, &config.Identity{Roles: []config.DeviceRole{
		{Role: config.RoleWriter, Route: writer},
		{Role: config.RoleReader, Route: config.RouteCertificate},
	}})
}

// identityRecord records name with id as its identity, nil for none,
// provider as its compute provider (a registerFake name for a record an open
// may pass, never "gke", which resolves to the GCS adapter), and no
// credentials.yaml. It returns the path of the record's metadata.yaml.
func identityRecord(t *testing.T, dir config.Dir, name, provider string, id *config.Identity) string {
	t.Helper()
	if err := dir.CreateInstance(name); err != nil {
		t.Fatal("the instance's directory could not be made")
	}
	meta := &config.InstanceMetadata{
		Name: name, Provider: provider, Project: "proj-1", Region: "us-central1",
		Cluster: "farcast-" + name, Status: config.InstanceRunning,
		Identity: id,
	}
	if err := dir.SaveInstanceMetadata(name, meta); err != nil {
		t.Fatal("the record could not be saved")
	}
	return filepath.Join(dir.InstancePath(name), "metadata.yaml")
}

// observeReads records every file the config package reads from now until
// the test ends.
func observeReads(t *testing.T) func() []string {
	t.Helper()
	var mu sync.Mutex
	var read []string
	stop := config.ObserveReads(func(p string) {
		mu.Lock()
		defer mu.Unlock()
		read = append(read, p)
	})
	t.Cleanup(stop)
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(read)
	}
}

// ADR 0024 M3b.7 (C4, F3), M3b.10: Open refuses a read of an instance whose
// writer is on the certificate route, where storage's reads are made as the
// reader from M3b.11: ErrCertificateRoute, in the words the cli's own
// refusal of the same instance uses (its msgStorageReadFromM3b11), for a
// read and one without the keyring; nothing is recorded and no keyring is
// minted. The writer's mint goes through to the provider, a fake, which
// ensures one bucket and creates it, and the keyring is minted; that the
// provider is handed the session's token source alone is
// TestOpenHandsTheProviderTheTokenSourceAlone's. It reads no
// credentials.yaml in any case: none sits beside the record, so a read of it
// would fail, and the read log would show the attempt. On the
// Google-made-key route the writer's mint goes through too.
func TestOpenRefusesTheCertificateRoutesReadsAlone(t *testing.T) {
	const want = `instance "atlas"'s Google API reads of storage on the certificate route are made as the reader from M3b.11; the installer's key was not read`
	for _, row := range []struct {
		name string
		opt  Options
	}{
		{"a read", Options{Role: RoleRead}},
		{"without the keyring", Options{Role: RoleRead, WithoutKeyring: true}},
	} {
		t.Run(row.name, func(t *testing.T) {
			dir := newTestDir(t)
			f := newFakeProvider(dir, "atlas")
			record := routeRecord(t, dir, "atlas", registerFake(t, f), config.RouteCertificate)
			before, err := os.ReadFile(record)
			if err != nil {
				t.Fatal("the record could not be read back")
			}
			reads := observeReads(t)

			opt := row.opt
			opt.Dir, opt.Instance, opt.Tokens = dir, "atlas", standInTokens{}
			session, err := Open(context.Background(), opt)
			switch {
			case session != nil:
				t.Error("Open opened a read for a writer on the certificate route")
			case !errors.Is(err, ErrCertificateRoute):
				t.Errorf("Open's error is not ErrCertificateRoute: %q", pathless(err))
			case err.Error() != want:
				t.Errorf("Open refused in other words\n got %q\nwant %q", pathless(err), want)
			}
			if slices.Contains(reads(), filepath.Join(dir.InstancePath("atlas"), "credentials.yaml")) {
				t.Error("Open tried to read credentials.yaml on the certificate route")
			}
			if after, err := os.ReadFile(record); err != nil || !bytes.Equal(after, before) {
				t.Error("a refused Open changed the record")
			}
			if exists, err := dir.InstanceKeyringExists("atlas"); err != nil || exists {
				t.Errorf("a refused Open minted a keyring (%v)", err != nil)
			}
			if len(f.validated) != 0 || len(f.ensured) != 0 {
				t.Error("a refused Open reached the provider")
			}
		})
	}

	for _, route := range []config.Route{config.RouteCertificate, config.RouteGoogleMadeKey} {
		t.Run(string(route)+"; the writer's mint", func(t *testing.T) {
			dir := newTestDir(t)
			f := newFakeProvider(dir, "atlas")
			routeRecord(t, dir, "atlas", registerFake(t, f), route)
			reads := observeReads(t)
			session, err := Open(context.Background(), Options{Dir: dir, Instance: "atlas", Mint: true, Role: RoleWriter, Tokens: standInTokens{}})
			if session == nil || err != nil {
				t.Fatalf("the writer's mint on %s = %v, %q; want a session", route, session != nil, pathless(err))
			}
			if len(f.ensured) != 1 || !session.BucketCreated || !session.KeyringMinted {
				t.Errorf("the writer's mint on %s ensured %d buckets, created %t, minted %t; want one, both", route, len(f.ensured), session.BucketCreated, session.KeyringMinted)
			}
			if slices.Contains(reads(), filepath.Join(dir.InstancePath("atlas"), "credentials.yaml")) {
				t.Errorf("the writer's mint on %s read credentials.yaml", route)
			}
		})
	}
}

// ADR 0024 M3b.7, Q1, M3b.10: Open goes on for a writer on the
// Google-made-key route, and on the certificate route for the writer alone.
// A record whose writer is on none, on the public-key route or on the
// uploaded-key route, one that leaves the writer's entry out, one whose
// writer is on a route farcast does not know, and one that names no
// identity at all are each refused with ErrWriterRoute, never
// ErrCertificateRoute, in its words for the instance, in both roles and for
// every kind of open, though a credentials.yaml sits beside the record:
// nothing is recorded, no keyring is minted, and credentials.yaml is not
// read.
func TestOpenRefusesEveryOtherWriterRouteInBothRoles(t *testing.T) {
	const want = `instance "atlas"'s writer is not on the google_made_key route, so its Google API calls are not made with the installer's key; ` +
		`the installer's key was not read`
	reader := config.DeviceRole{Role: config.RoleReader, Route: config.RouteCertificate}
	writerOn := func(route config.Route) *config.Identity {
		return &config.Identity{Roles: []config.DeviceRole{{Role: config.RoleWriter, Route: route}, reader}}
	}
	for _, row := range []struct {
		name string
		id   *config.Identity
	}{
		{"the writer on none", writerOn(config.RouteNone)},
		{"the writer on the public-key route", writerOn(config.RoutePublicKey)},
		{"the writer on the uploaded-key route", writerOn(config.RouteUploadedKey)},
		{"the writer on a route farcast does not know", writerOn("made_up")},
		{"no writer entry", &config.Identity{Roles: []config.DeviceRole{reader}}},
		{"no identity", nil},
	} {
		for _, kind := range []struct {
			name string
			opt  Options
		}{
			{"a read", Options{Role: RoleRead}},
			{"a read without the keyring", Options{Role: RoleRead, WithoutKeyring: true}},
			{"the writer", Options{Role: RoleWriter}},
			{"the writer's mint", Options{Role: RoleWriter, Mint: true}},
		} {
			t.Run(row.name+"; "+kind.name, func(t *testing.T) {
				dir := newTestDir(t)
				f := newFakeProvider(dir, "atlas")
				record := identityRecord(t, dir, "atlas", registerFake(t, f), row.id)
				if err := dir.SaveInstanceCredentials("atlas", &config.InstanceCredentials{Provider: "gke", ServiceAccountKey: `{"type":"service_account"}`}); err != nil {
					t.Fatal("credentials.yaml could not be saved")
				}
				before, err := os.ReadFile(record)
				if err != nil {
					t.Fatal("the record could not be read back")
				}
				reads := observeReads(t)

				opt := kind.opt
				opt.Dir, opt.Instance, opt.Tokens = dir, "atlas", standInTokens{}
				session, err := Open(context.Background(), opt)
				switch {
				case session != nil:
					t.Errorf("Open opened a session for %s", row.name)
				case !errors.Is(err, ErrWriterRoute) || errors.Is(err, ErrCertificateRoute):
					t.Errorf("Open's error for %s is not ErrWriterRoute alone: %q", row.name, pathless(err))
				case err.Error() != want:
					t.Errorf("Open refused %s in other words\n got %q\nwant %q", row.name, pathless(err), want)
				}
				if slices.Contains(reads(), filepath.Join(dir.InstancePath("atlas"), "credentials.yaml")) {
					t.Errorf("Open read credentials.yaml for %s", row.name)
				}
				if after, err := os.ReadFile(record); err != nil || !bytes.Equal(after, before) {
					t.Errorf("a refused Open changed the record for %s", row.name)
				}
				if exists, err := dir.InstanceKeyringExists("atlas"); err != nil || exists {
					t.Errorf("a refused Open minted a keyring for %s (%v)", row.name, err != nil)
				}
				if len(f.validated) != 0 || len(f.ensured) != 0 {
					t.Errorf("a refused Open reached the provider for %s", row.name)
				}
			})
		}
	}
}
