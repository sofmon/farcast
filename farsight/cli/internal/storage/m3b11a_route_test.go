package storage

import (
	"bytes"
	"context"
	"errors"
	"os"
	"slices"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
)

// ADR 0024 M3b.11, builder A, test 16: Open gates each session on its own
// role's route, from the record alone. A read (RoleRead) goes on with the
// reader on the uploaded-key or the certificate route, whatever the
// writer's, a writer on none or no writer entry among them; with the reader
// on any other route, none, the public-key route, the Google-made-key route
// (the writer's), a route farcast does not know, no reader entry or no
// identity at all, it is ErrReaderRoute, never ErrWriterRoute, in its words
// for the instance. The writer (RoleWriter, with or without its mint) goes
// on with the writer on the Google-made-key or the certificate route,
// whatever the reader's, none among them, and is ErrWriterRoute, never
// ErrReaderRoute, on any other. A refusal reaches no provider, mints no
// keyring, changes no record and reads no credentials.yaml, which sits
// beside the record.
func TestOpenGatesEachRoleOnItsOwnRoute(t *testing.T) {
	const (
		readRefusal   = `instance "atlas"'s reader is on no route farcast reads storage as; nothing was read`
		writerRefusal = `instance "atlas"'s writer is on a route whose Google API calls farcast does not make; nothing was read`
	)
	roles := func(writer, reader config.Route) *config.Identity {
		var id config.Identity
		if writer != "" {
			id.Roles = append(id.Roles, config.DeviceRole{Role: config.RoleWriter, Route: writer})
		}
		if reader != "" {
			id.Roles = append(id.Roles, config.DeviceRole{Role: config.RoleReader, Route: reader})
		}
		return &id
	}
	type row struct {
		name   string
		id     *config.Identity
		passes bool
	}
	reads := []row{
		{"the reader on the uploaded-key route", roles(config.RouteGoogleMadeKey, config.RouteUploadedKey), true},
		{"the reader on the certificate route", roles(config.RouteGoogleMadeKey, config.RouteCertificate), true},
		{"the reader on the uploaded-key route and the writer on none", roles(config.RouteNone, config.RouteUploadedKey), true},
		{"the reader on the certificate route and no writer entry", roles("", config.RouteCertificate), true},
		{"the reader on the certificate route and the writer on the public-key route", roles(config.RoutePublicKey, config.RouteCertificate), true},
		{"the reader on none", roles(config.RouteGoogleMadeKey, config.RouteNone), false},
		{"the reader on the public-key route", roles(config.RouteCertificate, config.RoutePublicKey), false},
		{"the reader on the google-made-key route", roles(config.RouteGoogleMadeKey, config.RouteGoogleMadeKey), false},
		{"the reader on a route farcast does not know", roles(config.RouteGoogleMadeKey, "made_up"), false},
		{"no reader entry", roles(config.RouteGoogleMadeKey, ""), false},
		{"no identity", nil, false},
	}
	writes := []row{
		{"the writer on the google-made-key route", roles(config.RouteGoogleMadeKey, config.RouteUploadedKey), true},
		{"the writer on the certificate route", roles(config.RouteCertificate, config.RouteCertificate), true},
		{"the writer on the google-made-key route and the reader on none", roles(config.RouteGoogleMadeKey, config.RouteNone), true},
		{"the writer on the certificate route and no reader entry", roles(config.RouteCertificate, ""), true},
		{"the writer on none", roles(config.RouteNone, config.RouteCertificate), false},
		{"the writer on the uploaded-key route", roles(config.RouteUploadedKey, config.RouteUploadedKey), false},
		{"the writer on the public-key route", roles(config.RoutePublicKey, config.RouteCertificate), false},
		{"the writer on a route farcast does not know", roles("made_up", config.RouteCertificate), false},
		{"no writer entry", roles("", config.RouteCertificate), false},
		{"no identity", nil, false},
	}
	for _, kind := range []struct {
		name string
		opt  Options
		rows []row
		want string
		is   error
		not  error
	}{
		{"a read", Options{Role: RoleRead}, reads, readRefusal, ErrReaderRoute, ErrWriterRoute},
		{"a read without the keyring", Options{Role: RoleRead, WithoutKeyring: true}, reads, readRefusal, ErrReaderRoute, ErrWriterRoute},
		{"the writer", Options{Role: RoleWriter}, writes, writerRefusal, ErrWriterRoute, ErrReaderRoute},
		{"the writer's mint", Options{Role: RoleWriter, Mint: true}, writes, writerRefusal, ErrWriterRoute, ErrReaderRoute},
	} {
		for _, r := range kind.rows {
			t.Run(kind.name+"; "+r.name, func(t *testing.T) {
				dir := newTestDir(t)
				f := newFakeProvider(dir, "atlas")
				record := identityRecord(t, dir, "atlas", registerFake(t, f), r.id)
				if err := dir.SaveInstanceCredentials("atlas", &config.InstanceCredentials{Provider: "gke", ServiceAccountKey: standInKey}); err != nil {
					t.Fatal("credentials.yaml could not be saved")
				}
				if !kind.opt.Mint {
					// An open that does not mint needs a recorded bucket and
					// this machine's keyring past the gate; a mint makes both.
					if _, err := dir.UpdateInstanceMetadata("atlas", func(m *config.InstanceMetadata) error {
						m.Storage = ensuredBucket("farcast-atlas-0badc0de", "")
						return nil
					}); err != nil {
						t.Fatal("the bucket could not be recorded")
					}
					mintKeyring(t, dir, "atlas")
				}
				before, err := os.ReadFile(record)
				if err != nil {
					t.Fatal("the record could not be read back")
				}
				keyringBefore, err := dir.InstanceKeyringExists("atlas")
				if err != nil {
					t.Fatal("the keyring's presence could not be told")
				}
				reads := observeReads(t)

				opt := kind.opt
				opt.Dir, opt.Instance, opt.Tokens = dir, "atlas", standInTokens{}
				session, err := Open(context.Background(), opt)
				if slices.Contains(reads(), credentialsPath(dir, "atlas")) {
					t.Errorf("Open read credentials.yaml for %s", r.name)
				}
				if r.passes {
					if session == nil || err != nil {
						t.Fatalf("Open of %s with %s = %v, %q; want a session", kind.name, r.name, session != nil, pathless(err))
					}
					if len(f.validated) == 0 {
						t.Errorf("Open of %s with %s did not reach the provider", kind.name, r.name)
					}
					return
				}
				switch {
				case session != nil:
					t.Errorf("Open opened %s with %s", kind.name, r.name)
				case !errors.Is(err, kind.is) || errors.Is(err, kind.not):
					t.Errorf("Open's refusal of %s with %s is not %v alone: %q", kind.name, r.name, kind.is, pathless(err))
				case err.Error() != kind.want:
					t.Errorf("Open refused %s with %s in other words\n got %q\nwant %q", kind.name, r.name, pathless(err), kind.want)
				}
				if after, err := os.ReadFile(record); err != nil || !bytes.Equal(after, before) {
					t.Errorf("a refused Open changed the record for %s", r.name)
				}
				if exists, err := dir.InstanceKeyringExists("atlas"); err != nil || exists != keyringBefore {
					t.Errorf("a refused Open changed this machine's keyring for %s (%v)", r.name, err != nil)
				}
				if len(f.validated) != 0 || len(f.ensured) != 0 {
					t.Errorf("a refused Open reached the provider for %s", r.name)
				}
			})
		}
	}
}
