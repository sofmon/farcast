package storage

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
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

// pathless is err's text with every absolute path replaced.
func pathless(err error) string {
	if err == nil {
		return "no error"
	}
	return absolutePath.ReplaceAllString(err.Error(), " <path>")
}

// routeRecord records name with its writer on writer's route and its reader
// on the certificate route, and no credentials.yaml: Open reads the writer's
// route alone of the identity, so the record names the routes and nothing
// else of it. It returns the path of the record's metadata.yaml.
func routeRecord(t *testing.T, dir config.Dir, name string, writer config.Route) string {
	t.Helper()
	return identityRecord(t, dir, name, &config.Identity{Roles: []config.DeviceRole{
		{Role: config.RoleWriter, Route: writer},
		{Role: config.RoleReader, Route: config.RouteCertificate},
	}})
}

// identityRecord records name with id as its identity, nil for none, and no
// credentials.yaml. It returns the path of the record's metadata.yaml.
func identityRecord(t *testing.T, dir config.Dir, name string, id *config.Identity) string {
	t.Helper()
	if err := dir.CreateInstance(name); err != nil {
		t.Fatal("the instance's directory could not be made")
	}
	meta := &config.InstanceMetadata{
		Name: name, Provider: "gke", Project: "proj-1", Region: "us-central1",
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

// ADR 0024 M3b.7 (C4, F3): Open refuses an instance whose writer is on the
// certificate route, where storage's writes are made as the writer from
// M3b.10 and its reads as the reader from M3b.11: ErrCertificateRoute, in
// the words the cli's own refusal of the same instance uses (its
// msgGoogleFromM3b10, since ADR 0024 M3b.9), for every kind of open, a read, one without the
// keyring, and a mint, before credentials.yaml is read. The record holds no credentials.yaml, so an Open
// that went past the route would fail at the credentials' load instead, and
// the read log would show the attempt; nothing is recorded and no keyring is
// minted. On the Google-made-key route the same record goes on to that load.
func TestOpenRefusesTheCertificateRouteBeforeTheCredentials(t *testing.T) {
	const want = `instance "atlas"'s Google API calls for storage, secrets and release on the certificate route are not made before M3b.10; the installer's key was not read`
	for _, row := range []struct {
		name string
		opt  Options
	}{
		{"a read", Options{}},
		{"without the keyring", Options{WithoutKeyring: true}},
		{"a mint", Options{Mint: true}},
	} {
		t.Run(row.name, func(t *testing.T) {
			dir := newTestDir(t)
			record := routeRecord(t, dir, "atlas", config.RouteCertificate)
			before, err := os.ReadFile(record)
			if err != nil {
				t.Fatal("the record could not be read back")
			}
			reads := observeReads(t)

			opt := row.opt
			opt.Dir, opt.Instance = dir, "atlas"
			session, err := Open(context.Background(), opt)
			switch {
			case session != nil:
				t.Error("Open opened a session for a writer on the certificate route")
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
		})
	}

	t.Run("the Google-made-key route", func(t *testing.T) {
		dir := newTestDir(t)
		routeRecord(t, dir, "atlas", config.RouteGoogleMadeKey)
		reads := observeReads(t)
		session, err := Open(context.Background(), Options{Dir: dir, Instance: "atlas", Mint: true})
		if session != nil || errors.Is(err, ErrCertificateRoute) || errors.Is(err, ErrWriterRoute) || !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Open on the Google-made-key route = %v, %q; want the missing credentials.yaml", session != nil, pathless(err))
		}
		if !slices.Contains(reads(), filepath.Join(dir.InstancePath("atlas"), "credentials.yaml")) {
			t.Error("Open on the Google-made-key route did not go on to credentials.yaml")
		}
	})
}

// ADR 0024 M3b.7, Q1: Open reaches credentials.yaml for a writer on the
// Google-made-key route alone. A record whose writer is on none, on the
// public-key route or on the uploaded-key route, one that leaves the
// writer's entry out, one whose writer is on a route farcast does not know,
// and one that names no identity at all are each refused with
// ErrWriterRoute, never ErrCertificateRoute, in its words for the instance,
// for every kind of open, before credentials.yaml is read, though one sits
// beside the record: nothing is recorded and no keyring is minted.
func TestOpenRefusesEveryOtherWriterRouteBeforeTheCredentials(t *testing.T) {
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
			{"a read", Options{}},
			{"without the keyring", Options{WithoutKeyring: true}},
			{"a mint", Options{Mint: true}},
		} {
			t.Run(row.name+", "+kind.name, func(t *testing.T) {
				dir := newTestDir(t)
				record := identityRecord(t, dir, "atlas", row.id)
				if err := dir.SaveInstanceCredentials("atlas", &config.InstanceCredentials{Provider: "gke", ServiceAccountKey: `{"type":"service_account"}`}); err != nil {
					t.Fatal("credentials.yaml could not be saved")
				}
				before, err := os.ReadFile(record)
				if err != nil {
					t.Fatal("the record could not be read back")
				}
				reads := observeReads(t)

				opt := kind.opt
				opt.Dir, opt.Instance = dir, "atlas"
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
			})
		}
	}
}
