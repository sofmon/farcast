package storage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/sofmon/farcast/datasphere"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
)

// ADR 0024 M3b.10: Open takes the session's role and its token source, and
// reads no credentials.yaml; OpenBucketGrants takes a token source alone.
// Every record a row opens past the route names a registerFake compute
// provider, so the row reaches the fake's factory and stops there: no test
// here reaches the GCS adapter.

// standInTokens is a token source no test resolves: a fixed value, an hour
// ahead. Its id gives it a size, so two of them are two addresses and a
// check of which one a provider was handed can fail (Q-5, fix round 1).
type standInTokens struct{ id int }

func (standInTokens) Token(context.Context) (string, time.Time, error) {
	return "stand-in", time.Now().Add(time.Hour), nil
}

// m3b10Record records name with its writer on writer's route, its reader on
// the certificate route, provider as its compute provider and a recorded,
// created bucket, and, beside it, a credentials.yaml holding a key, which
// Open must never read. It returns the path of metadata.yaml.
func m3b10Record(t *testing.T, dir config.Dir, name, provider string, writer config.Route) string {
	t.Helper()
	if err := dir.CreateInstance(name); err != nil {
		t.Fatal("the instance's directory could not be made")
	}
	meta := &config.InstanceMetadata{
		Name: name, Provider: provider, Project: "proj-1", Region: "us-central1",
		Cluster: "farcast-" + name, Status: config.InstanceRunning,
		Storage: ensuredBucket("farcast-"+name+"-0badc0de", ""),
		Identity: &config.Identity{Roles: []config.DeviceRole{
			{Role: config.RoleWriter, Route: writer},
			{Role: config.RoleReader, Route: config.RouteCertificate},
		}},
	}
	if err := dir.SaveInstanceMetadata(name, meta); err != nil {
		t.Fatal("the record could not be saved")
	}
	if err := dir.SaveInstanceCredentials(name, &config.InstanceCredentials{Provider: "gke", ServiceAccountKey: standInKey}); err != nil {
		t.Fatal("credentials.yaml could not be saved")
	}
	return filepath.Join(dir.InstancePath(name), "metadata.yaml")
}

// credentialsPath is name's credentials.yaml in dir.
func credentialsPath(dir config.Dir, name string) string {
	return filepath.Join(dir.InstancePath(name), "credentials.yaml")
}

// A session with no token source is refused, ErrNoTokens, before the record
// is read, in every role: Open never falls back to a key or to Application
// Default Credentials.
func TestOpenRefusesWithoutATokenSource(t *testing.T) {
	for _, role := range []Role{RoleRead, RoleWriter} {
		t.Run(fmt.Sprint(role), func(t *testing.T) {
			dir := newTestDir(t)
			f := newFakeProvider(dir, "prod")
			m3b10Record(t, dir, "prod", registerFake(t, f), config.RouteGoogleMadeKey)
			reads := observeReads(t)
			session, err := Open(context.Background(), Options{Dir: dir, Instance: "prod", Role: role})
			if session != nil || !errors.Is(err, ErrNoTokens) {
				t.Errorf("Open with no token source, role %d = %v, %q; want ErrNoTokens", role, session != nil, pathless(err))
			}
			if got := reads(); len(got) != 0 {
				t.Errorf("Open with no token source read %d files", len(got))
			}
			if len(f.validated) != 0 || len(f.ensured) != 0 {
				t.Error("Open with no token source reached the provider")
			}
		})
	}
}

// A session that names no role is refused, ErrNoRole, before the record is
// read. Fix round 8, N3 (F4): with no role, a mint and no token source, it
// is ErrNoRole too, which Open checks before the mint and the token source.
func TestOpenRefusesAnUnnamedRole(t *testing.T) {
	for _, row := range []struct {
		name string
		opt  Options
	}{
		{fmt.Sprint(Role(0)), Options{Role: 0, Tokens: standInTokens{}}},
		{fmt.Sprint(RoleWriter + 1), Options{Role: RoleWriter + 1, Tokens: standInTokens{}}},
		{"0; a mint; no token source", Options{Role: 0, Mint: true}},
	} {
		t.Run(row.name, func(t *testing.T) {
			dir := newTestDir(t)
			m3b10Record(t, dir, "prod", registerFake(t, newFakeProvider(dir, "prod")), config.RouteGoogleMadeKey)
			reads := observeReads(t)
			opt := row.opt
			opt.Dir, opt.Instance = dir, "prod"
			session, err := Open(context.Background(), opt)
			if session != nil || !errors.Is(err, ErrNoRole) {
				t.Errorf("Open with role %s = %v, %q; want ErrNoRole", row.name, session != nil, pathless(err))
			}
			if got := reads(); len(got) != 0 {
				t.Errorf("Open with role %s read %d files", row.name, len(got))
			}
		})
	}
}

// Only the writer mints: a read with Mint is refused, ErrMintNeedsWriter,
// before anything is read or written, on a record with no storage and no
// keyring, which a mint would otherwise create: no bucket is recorded and no
// keys.yaml is made. Fix round 8, N3 (F4): with no token source it is
// ErrMintNeedsWriter too, which Open checks before the token source.
func TestOpenRefusesAMintThatIsNotTheWriters(t *testing.T) {
	for _, row := range []struct {
		name   string
		tokens datasphere.TokenSource
	}{
		{"a token source", standInTokens{}},
		{"no token source", nil},
	} {
		t.Run(row.name, func(t *testing.T) {
			dir := newTestDir(t)
			f := newFakeProvider(dir, "prod")
			recordInstance(t, dir, "prod", registerFake(t, f), nil)
			before, err := os.ReadFile(filepath.Join(dir.InstancePath("prod"), "metadata.yaml"))
			if err != nil {
				t.Fatal("the record could not be read back")
			}
			reads := observeReads(t)
			session, err := Open(context.Background(), Options{Dir: dir, Instance: "prod", Role: RoleRead, Mint: true, Tokens: row.tokens})
			if session != nil || !errors.Is(err, ErrMintNeedsWriter) {
				t.Errorf("a read's mint with %s = %v, %q; want ErrMintNeedsWriter", row.name, session != nil, pathless(err))
			}
			if got := reads(); len(got) != 0 {
				t.Errorf("a read's mint with %s read %d files", row.name, len(got))
			}
			if after, err := os.ReadFile(filepath.Join(dir.InstancePath("prod"), "metadata.yaml")); err != nil || !bytes.Equal(after, before) {
				t.Errorf("a read's mint with %s changed the record", row.name)
			}
			if exists, err := dir.InstanceKeyringExists("prod"); err != nil || exists {
				t.Errorf("a read's mint with %s made a keyring (%v)", row.name, err != nil)
			}
			if len(f.ensured) != 0 {
				t.Errorf("a read's mint with %s ensured %d buckets", row.name, len(f.ensured))
			}
		})
	}
}

// The provider is handed the session's token source alone: no key, and not
// Ambient; the project and the region are the record's. The record's bucket
// was created, so this machine holds its keyring in every row: since the
// operator's decision D8 (fix round 9) a mint opens none for such a bucket
// (KeyringNotHereError).
func TestOpenHandsTheProviderTheTokenSourceAlone(t *testing.T) {
	for _, row := range []struct {
		name string
		opt  Options
	}{
		{"a read", Options{Role: RoleRead}},
		{"a read without the keyring", Options{Role: RoleRead, WithoutKeyring: true}},
		{"the writer's mint", Options{Role: RoleWriter, Mint: true}},
	} {
		t.Run(row.name, func(t *testing.T) {
			dir := newTestDir(t)
			var configs []datasphere.Config
			provider := registerProvider(t, newFakeProvider(dir, "prod"), &configs)
			m3b10Record(t, dir, "prod", provider, config.RouteGoogleMadeKey)
			mintKeyring(t, dir, "prod")
			given := &standInTokens{id: 1}
			opt := row.opt
			opt.Dir, opt.Instance, opt.Tokens = dir, "prod", given
			if _, err := Open(context.Background(), opt); err != nil {
				t.Fatalf("Open: %s", pathless(err))
			}
			if len(configs) != 1 {
				t.Fatalf("the provider was opened %d times; want once", len(configs))
			}
			c := configs[0]
			if ts, ok := c.Tokens.(*standInTokens); !ok || ts != given {
				t.Errorf("the provider was handed %T; want the session's token source", c.Tokens)
			}
			if len(c.Credentials) != 0 || c.Ambient {
				t.Errorf("the provider was handed a key (%d bytes) or Ambient (%t) beside the token source", len(c.Credentials), c.Ambient)
			}
			if c.Project != "proj-1" || c.Location != "us-central1" {
				t.Errorf("the provider was opened in %q, %q; want the record's project and region", c.Project, c.Location)
			}
			if err := c.Check(); err != nil {
				t.Errorf("the provider's config does not name exactly one credential: %s", pathless(err))
			}
		})
	}
}

// Open reads no credentials.yaml, in any role, on any route: a refused route
// and an open that passes it alike. A read, whose reader is on the
// certificate route here whatever the writer's route (ADR 0024 M3b.11), and
// the writer on the Google-made-key route or the certificate route, reach
// the provider, a fake, with credentials.yaml unread beside them.
func TestOpenReadsNoCredentialsFile(t *testing.T) {
	for _, route := range []config.Route{config.RouteGoogleMadeKey, config.RouteCertificate, config.RouteUploadedKey, config.RoutePublicKey, config.RouteNone} {
		for _, row := range []struct {
			name string
			opt  Options
		}{
			{"a read", Options{Role: RoleRead}},
			{"a read without the keyring", Options{Role: RoleRead, WithoutKeyring: true}},
			{"the writer", Options{Role: RoleWriter}},
			{"the writer's mint", Options{Role: RoleWriter, Mint: true}},
		} {
			t.Run(string(route)+"; "+row.name, func(t *testing.T) {
				dir := newTestDir(t)
				f := newFakeProvider(dir, "prod")
				m3b10Record(t, dir, "prod", registerFake(t, f), route)
				mintKeyring(t, dir, "prod")
				reads := observeReads(t)
				opt := row.opt
				opt.Dir, opt.Instance, opt.Tokens = dir, "prod", standInTokens{}
				_, err := Open(context.Background(), opt)
				passes := row.opt.Role == RoleRead || route == config.RouteGoogleMadeKey || route == config.RouteCertificate
				switch {
				case passes && err != nil:
					t.Errorf("Open refused: %s", pathless(err))
				case passes && len(f.validated) == 0:
					t.Error("Open did not reach the provider")
				case !passes && err == nil:
					t.Error("Open passed a route it refuses")
				}
				if slices.Contains(reads(), credentialsPath(dir, "prod")) {
					t.Error("Open read credentials.yaml")
				}
			})
		}
	}
}

// mintKeyring writes a fresh keyring for name, so an open past the route has
// one to load.
func mintKeyring(t *testing.T, dir config.Dir, name string) {
	t.Helper()
	k, err := datasphere.NewKeyring()
	if err != nil {
		t.Fatal(pathless(err))
	}
	b, err := k.Marshal()
	if err != nil {
		t.Fatal(pathless(err))
	}
	if err := dir.CreateInstanceKeyring(name, b); err != nil {
		t.Fatal("the keyring could not be written")
	}
}

// OpenBucketGrants takes a token source alone: a nil one is ErrNoTokens
// before the provider's factory, and the factory is handed the given source,
// no key and not Ambient. It reads no file, opens no keyring, ensures no
// bucket and changes no record.
func TestOpenBucketGrantsTakesATokenSourceAlone(t *testing.T) {
	dir := newTestDir(t)
	g := &grantsProvider{fakeProvider: newFakeProvider(dir, "prod")}
	var configs []datasphere.Config
	provider := registerProvider(t, g, &configs)
	store := ensuredBucket("farcast-prod-0badc0de", "")
	store.Location = "europe-west1"
	recordInstance(t, dir, "prod", provider, store)
	meta, err := dir.LoadInstanceMetadata("prod")
	if err != nil {
		t.Fatal(pathless(err))
	}
	before, err := os.ReadFile(filepath.Join(dir.InstancePath("prod"), "metadata.yaml"))
	if err != nil {
		t.Fatal(pathless(err))
	}
	reads := observeReads(t)

	if grants, err := OpenBucketGrants(meta, nil); grants != nil || !errors.Is(err, ErrNoTokens) {
		t.Errorf("OpenBucketGrants with no token source = %v, %q; want ErrNoTokens", grants != nil, pathless(err))
	}
	if len(configs) != 0 {
		t.Fatalf("no token source opened the provider %d times", len(configs))
	}

	given := &standInTokens{id: 1}
	grants, err := OpenBucketGrants(meta, given)
	if err != nil {
		t.Fatalf("OpenBucketGrants: %s", pathless(err))
	}
	if len(configs) != 1 {
		t.Fatalf("the provider was opened %d times, want once", len(configs))
	}
	c := configs[0]
	if ts, ok := c.Tokens.(*standInTokens); !ok || ts != given || len(c.Credentials) != 0 || c.Ambient {
		t.Errorf("the provider was opened with %s; want the given token source alone", c)
	}
	if c.Project != "proj-1" || c.Location != "us-central1" {
		t.Errorf("the provider was opened in %q, %q; want the project and the region", c.Project, c.Location)
	}
	if _, _, _, err := grants.State(context.Background(), "farcast-prod-0badc0de", []string{"r"}, "m", "s"); err != nil {
		t.Fatal(pathless(err))
	}
	if want := "Validate farcast-prod-0badc0de prod europe-west1"; len(g.log) == 0 || g.log[0] != want {
		t.Errorf("the first call is %q, want %q: the bucket's recorded location", g.log, want)
	}
	if got := reads(); len(got) != 0 {
		t.Errorf("OpenBucketGrants read %d files", len(got))
	}
	if exists, _ := dir.InstanceKeyringExists("prod"); exists {
		t.Error("OpenBucketGrants made a keyring")
	}
	if len(g.ensured) != 0 {
		t.Errorf("OpenBucketGrants ensured a bucket: %+v", g.ensured)
	}
	after, err := os.ReadFile(filepath.Join(dir.InstancePath("prod"), "metadata.yaml"))
	if err != nil || !bytes.Equal(before, after) {
		t.Errorf("OpenBucketGrants changed the record (%s)", pathless(err))
	}
}

// The three refusals Open makes of its options are its own, and their texts
// are exact (ADR 0024 M3b.10), as are its two refusals of a role's route
// (M3b.11).
func TestOpenOptionRefusalsSayWhatIsMissing(t *testing.T) {
	for _, row := range []struct {
		err  error
		want string
	}{
		{ErrNoTokens, "storage: a session needs its role's token source, and none was given; farcast hands storage a role's token source, " +
			"never a key's bytes, and never opens it as Application Default Credentials"},
		{ErrNoRole, "storage: a session needs its role, the reads' or the writer's"},
		{ErrMintNeedsWriter, "storage: only the writer creates a bucket or a keyring"},
		{ErrReaderRoute, "reader is on no route farcast reads storage as; nothing was read"},
		{ErrWriterRoute, "writer is on a route whose Google API calls farcast does not make; nothing was read"},
	} {
		if row.err.Error() != row.want {
			t.Errorf("got %q\nwant %q", row.err.Error(), row.want)
		}
	}
}
