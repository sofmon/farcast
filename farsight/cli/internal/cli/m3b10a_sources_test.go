package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sofmon/farcast/datasphere"
	dsdeploy "github.com/sofmon/farcast/datasphere/deploy"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/farsight/cli/internal/storage"
)

// ADR 0024 M3b.10, builder A: the storage role sources, their scopes and
// their refusals, the token seam every storage open resolves through, and
// storage.Open's two layers. No failure message here quotes a path, an
// email, a key or a drawn ID: what a command said is shown through
// printable. No test here reaches the GCS adapter: a record an open passes
// names a recording fake registered for the test.

// standInTokens is the token source a test's storage sessions are opened
// with: a fixed value an hour ahead, which no fake checks and nothing
// sends. Its id gives it a size, so two of them are two addresses and a
// check of which one a provider was handed can fail (Q-5, fix round 1).
type standInTokens struct{ id int }

func (standInTokens) Token(context.Context) (string, time.Time, error) {
	return "stand-in", time.Now().Add(time.Hour), nil
}

// storageResolution is one resolution the storage token seam saw: the role
// source's kind, its consent's kind, its scopes, and how many answers had
// been read when it was resolved (0 unless the journal counts them).
type storageResolution struct {
	Kind     roleSourceKind
	Consent  devicekey.ConsentKind
	Scopes   kube.Scopes
	Answered int
}

func (r storageResolution) String() string {
	return fmt.Sprintf("%s/%d/%d after %d", r.Kind, r.Consent, r.Scopes, r.Answered)
}

// storageTokenJournal is every resolution of the storage token seam a test
// installed with recordStorageTokens or recordStorageTokensCounting.
type storageTokenJournal struct {
	mu      sync.Mutex
	seen    []storageResolution
	answers func() int
}

// Resolutions is a copy of what the seam saw, in order.
func (j *storageTokenJournal) Resolutions() []storageResolution {
	j.mu.Lock()
	defer j.mu.Unlock()
	return slices.Clone(j.seen)
}

// recordStorageTokens sets storageTokensDefault, for the rest of the test,
// to journal each resolution and answer it with standInTokens; nothing is
// resolved for real, so no fixture key reaches kube.TokenSourceFor. A
// writer's source whose consent is not given is journaled and refused, as
// registeredOpener refuses it for planck (C-1, fix round 1).
func recordStorageTokens(t *testing.T) *storageTokenJournal {
	t.Helper()
	return recordStorageTokensCounting(t, nil)
}

// recordStorageTokensCounting is recordStorageTokens whose journal records,
// with each resolution, how many answers answers says had been read then
// (none when it is nil).
func recordStorageTokensCounting(t *testing.T, answers func() int) *storageTokenJournal {
	t.Helper()
	j := &storageTokenJournal{answers: answers}
	prev := storageTokensDefault
	storageTokensDefault = func(src roleSource) (datasphere.TokenSource, error) {
		j.mu.Lock()
		defer j.mu.Unlock()
		r := storageResolution{Kind: src.Kind(), Consent: src.Consent().Kind(), Scopes: src.scopes()}
		if j.answers != nil {
			r.Answered = j.answers()
		}
		j.seen = append(j.seen, r)
		if r.Kind == sourceWriter && !src.Consent().Given() {
			return nil, fmt.Errorf("test: the storage writer was resolved as %s, with no consent given", r)
		}
		return standInTokens{}, nil
	}
	t.Cleanup(func() { storageTokensDefault = prev })
	return j
}

// standInStorageTokens is recordStorageTokens for a test that reads nothing
// of the journal.
func standInStorageTokens(t *testing.T) {
	t.Helper()
	recordStorageTokens(t)
}

// m3b10aSources is each storage source, built for meta in dir, with --yes's
// consent for the writer's.
func m3b10aSources(dir config.Dir, meta *config.InstanceMetadata) map[string]func() (roleSource, error) {
	return map[string]func() (roleSource, error){
		"storagePlanSource":   func() (roleSource, error) { return storagePlanSource(dir, meta) },
		"storageReadSource":   func() (roleSource, error) { return storageReadSource(dir, meta) },
		"storageWriterSource": func() (roleSource, error) { return storageWriterSource(dir, meta, writerConsent(consentYes, true)) },
	}
}

// Test 1 (PLAN:686's risk): every storage source carries Cloud Storage's
// scopes, and planck's keep Artifact Registry's; resolved on the
// Google-made-key route over a key of Google's shape, the writer's storage
// source is a key's token source for Cloud Storage's scopes, not federated,
// and the storage read's and the plan's (since ADR 0024 M3b.11) the
// reader's, here the federated reader, for the same scopes.
func TestM3b10aStorageSourcesCarryCloudStoragesScopes(t *testing.T) {
	dir, meta := m3b9aRecord(t, config.RouteGoogleMadeKey)
	m3b9aInstallerKey(t, dir)
	useCertificateSeams(t, kubetest.NewFederation(t))
	for name, build := range m3b10aSources(dir, meta) {
		src, err := build()
		if err != nil {
			t.Fatalf("%s: %s", name, printable(err.Error()))
		}
		if src.scopes() != kube.ScopesStorage {
			t.Errorf("%s holds scopes %d; want Cloud Storage's (%d)", name, src.scopes(), kube.ScopesStorage)
		}
		ts, err := resolveStorageTokens(src)
		rt, ok := ts.(*kube.RoleTokens)
		switch {
		case err != nil:
			t.Errorf("%s did not resolve: %s", name, printable(err.Error()))
		case name != "storageWriterSource" && (!ok || rt == nil || !rt.Federated() || rt.Role() != kube.Reader || rt.Scopes() != kube.ScopesStorage):
			// Since ADR 0024 M3b.11 the storage read and the plan's reads
			// are the reader's, here the federated reader on the
			// certificate route.
			t.Errorf("%s resolved to %T; want the federated reader's token source for Cloud Storage's scopes", name, ts)
		case name == "storageWriterSource" && (!ok || rt == nil || rt.Federated() || rt.Role() != "" || rt.Scopes() != kube.ScopesStorage):
			t.Errorf("%s resolved to %T; want a key's token source for Cloud Storage's scopes", name, ts)
		}
	}
	plan, err := planSource(dir, meta)
	if err != nil {
		t.Fatalf("planSource: %s", printable(err.Error()))
	}
	writer, err := writerSource(dir, meta, writerConsent(consentYes, true))
	if err != nil {
		t.Fatalf("writerSource: %s", printable(err.Error()))
	}
	for _, src := range []roleSource{plan, writer} {
		if src.scopes() != kube.ScopesRegistry {
			t.Errorf("planck's %s source holds scopes %d; want Artifact Registry's (%d)", src.Kind(), src.scopes(), kube.ScopesRegistry)
		}
	}
}

// Test 2 (ADR 0024 M3b.11): the storage read's source is the reader's,
// whatever the writer's route: with the reader granted on the certificate
// route, it passes with the writer on the certificate route and on every
// other route, opening the identity store for the reader alone, eagerly
// (openRole), and reading no credentials.yaml; on the Google-made-key route
// a key that is missing, unreadable, blank or does not parse refuses
// nothing, since the read never reads it.
func TestM3b10aTheStorageReadSourceIsTheReaderOnEveryWriterRoute(t *testing.T) {
	readerOnly := []identityCall{{Op: "Open", Role: kube.Reader, Purpose: purposeRead}, {Op: "OpenForRead", Role: kube.Reader, Purpose: purposeRead}}
	routes := []googleWriterRoute{{route: config.RouteCertificate}}
	routes = append(routes, otherWriterRoutes()...)
	for _, w := range routes {
		name := "the writer on the certificate route"
		if w.route != config.RouteCertificate {
			name = w.String()
		}
		t.Run(name, func(t *testing.T) {
			dir, meta := m3b9aRecord(t, w.route)
			log := useCertificateSeams(t, kubetest.NewFederation(t))
			reads := observeConfigReads(t)
			src, err := storageReadSource(dir, meta)
			if err != nil {
				t.Fatalf("storageReadSource with %s: %s", name, m3b9dSaid(err))
			}
			if src.Kind() != sourceStorageRead || src.Identity() != kube.Reader || src.Consent().Given() {
				t.Errorf("storageReadSource gave a source of kind %s presenting %q, consent given %t; want the reader's, with none", src.Kind(), src.Identity(), src.Consent().Given())
			}
			if slices.Contains(reads(), installerKeyPath(dir, "atlas")) {
				t.Errorf("storageReadSource read credentials.yaml with %s", name)
			}
			if got := log.Calls(); !slices.Equal(got, readerOnly) {
				t.Errorf("storageReadSource saw %v of the identity store; want %v", got, readerOnly)
			}
		})
	}
	unreadable := func(t *testing.T, dir config.Dir) {
		t.Helper()
		if err := os.Remove(installerKeyPath(dir, "atlas")); err != nil {
			t.Fatal("credentials.yaml could not be removed")
		}
		if err := os.Mkdir(installerKeyPath(dir, "atlas"), 0o700); err != nil {
			t.Fatal("a directory could not be made in credentials.yaml's place")
		}
	}
	for _, row := range []struct {
		name  string
		write func(t *testing.T, dir config.Dir)
	}{
		{"a blank key", func(t *testing.T, dir config.Dir) { installedBlank(t, dir, "atlas", "") }},
		{"no key", func(t *testing.T, dir config.Dir) {
			if err := os.Remove(installerKeyPath(dir, "atlas")); err != nil {
				t.Fatal("credentials.yaml could not be removed")
			}
		}},
		{"a key that cannot be read", unreadable},
		{"a key that does not parse", func(t *testing.T, dir config.Dir) {
			if err := os.WriteFile(installerKeyPath(dir, "atlas"), []byte("provider: gke\nservice_account_key: [\n"), 0o600); err != nil {
				t.Fatal("credentials.yaml could not be written")
			}
		}},
	} {
		t.Run("the Google-made-key route; "+row.name, func(t *testing.T) {
			dir, meta := m3b9aRecord(t, config.RouteGoogleMadeKey)
			useCertificateSeams(t, kubetest.NewFederation(t))
			row.write(t, dir)
			if _, err := storageReadSource(dir, meta); err != nil {
				t.Errorf("storageReadSource with %s: %s", row.name, m3b9dSaid(err))
			}
		})
	}
}

// Test 3: the storage read's source, resolved with the writer on the
// Google-made-key route, never opens the writer: installerKeyRead, which the
// writer's open tells of each read of its key, sees none, and the identity
// store is opened as the reader alone (ADR 0024 M3b.11); its consent is
// none and its kind the storage read's.
func TestM3b10aTheStorageReadSourceNeverOpensTheWriter(t *testing.T) {
	var writerReads atomic.Int64
	prev := installerKeyRead
	installerKeyRead = func(clusterRef) { writerReads.Add(1) }
	t.Cleanup(func() { installerKeyRead = prev })

	dir, meta := m3b9aRecord(t, config.RouteGoogleMadeKey)
	m3b9aInstallerKey(t, dir)
	log := useCertificateSeams(t, kubetest.NewFederation(t))
	src, err := storageReadSource(dir, meta)
	if err != nil {
		t.Fatalf("storageReadSource: %s", printable(err.Error()))
	}
	if src.Kind() != sourceStorageRead || src.Consent().Given() || src.Consent().Kind() != 0 {
		t.Errorf("storageReadSource gave a source of kind %s, consent %d; want the storage read's, with none", src.Kind(), src.Consent().Kind())
	}
	if _, err := resolveStorageTokens(src); err != nil {
		t.Errorf("the storage read's source did not resolve: %s", m3b9dSaid(err))
	}
	if n := writerReads.Load(); n != 0 {
		t.Errorf("the storage read's source opened the writer's key %d times; want none", n)
	}
	for _, c := range log.Calls() {
		if c.Role != kube.Reader {
			t.Errorf("the storage read's source opened the identity store as %q", c.Role)
		}
	}
}

// Test 4: on the certificate route the storage writer's source resolves
// into the federated writer for Cloud Storage's scopes alone: its store
// opened for a write, then its keys with the source's consent; nothing is
// sent while it is built, and credentials.yaml is not read.
func TestM3b10aTheStorageWriterOnTheCertificateRouteIsTheFederatedWriter(t *testing.T) {
	dir, meta := m3b9aRecord(t, config.RouteCertificate)
	fake := kubetest.NewFederation(t)
	log := useCertificateSeams(t, fake)
	reads := observeConfigReads(t)
	src, err := storageWriterSource(dir, meta, writerConsent(consentAsk, true))
	if err != nil {
		t.Fatalf("storageWriterSource: %s", printable(err.Error()))
	}
	ts, err := resolveStorageTokens(src)
	rt, ok := ts.(*kube.RoleTokens)
	switch {
	case err != nil:
		t.Fatalf("the storage writer's source did not resolve: %s", printable(err.Error()))
	case !ok || rt == nil || !rt.Federated() || rt.Role() != kube.Writer || rt.Scopes() != kube.ScopesStorage:
		t.Errorf("the storage writer's source resolved to %T; want the federated writer for Cloud Storage's scopes", ts)
	}
	want := []identityCall{
		{Op: "Open", Role: kube.Writer, Purpose: purposeWrite},
		{Op: "OpenForWrite", Role: kube.Writer, Purpose: purposeWrite, Consent: devicekey.ConsentAnswered},
	}
	if got := log.Calls(); !slices.Equal(got, want) {
		t.Errorf("the identity store saw %v; want %v", got, want)
	}
	if got := fake.Requests(); len(got) != 0 {
		t.Errorf("resolving the storage writer's source sent %d requests to the federation", len(got))
	}
	if slices.Contains(reads(), installerKeyPath(dir, "atlas")) {
		t.Error("the storage writer's source read credentials.yaml on the certificate route")
	}
}

// Test 5: a source refused at its resolution resolves to a nil interface
// beside its error, never a nil *kube.RoleTokens inside a non-nil one,
// which storage.Open would take for a token source.
func TestM3b10aResolveStorageTokensNeverHandsATypedNil(t *testing.T) {
	dir, meta := m3b9aRecord(t, config.RouteGoogleMadeKey)
	writer, err := storageWriterSource(dir, meta, writerConsent(consentYes, true))
	if err != nil {
		t.Fatalf("storageWriterSource: %s", printable(err.Error()))
	}
	// googleRouteRecord's key is a stand-in, which kube refuses.
	for name, src := range map[string]roleSource{"the zero source": {}, "a source over a stand-in key": writer} {
		ts, err := resolveStorageTokens(src)
		if err == nil || ts != nil {
			t.Errorf("%s resolved to %T (nil interface %t), %s; want a refusal and a nil interface", name, ts, ts == nil, m3b9dSaid(err))
		}
	}
}

// m3b10aFakeFor registers a datasphere provider under a name unique to the
// test, whose factory records each Config and then stops the open (the
// test stops there), and records meta's storage as that provider's.
func m3b10aFakeFor(t *testing.T, dir config.Dir, name string) func() []datasphere.Config {
	t.Helper()
	var mu sync.Mutex
	var configs []datasphere.Config
	provider := fmt.Sprintf("m3b10a-fake-%d", dataCloudSeq.Add(1))
	datasphere.Register(provider, func(cfg datasphere.Config) (datasphere.Provider, error) {
		mu.Lock()
		defer mu.Unlock()
		configs = append(configs, cfg)
		return nil, errM3b10aStopped
	})
	meta, err := dir.LoadInstanceMetadata(name)
	if err != nil {
		stepFailed(t, "dir.LoadInstanceMetadata", err)
	}
	meta.Storage.Provider = provider
	if err := dir.SaveInstanceMetadata(name, meta); err != nil {
		stepFailed(t, "dir.SaveInstanceMetadata", err)
	}
	return func() []datasphere.Config {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(configs)
	}
}

// errM3b10aStopped is what m3b10aFakeFor's factory answers: the open got as
// far as the provider, and the test stops there.
var errM3b10aStopped = errors.New("test: the provider's factory was reached, and the open stops here")

// Test 6 (replaces M3b.7's both-layers test; ADR 0024 M3b.11): storage's
// reads are the reader's at both layers, each held on its own. On a record
// whose writer and reader are on the certificate route, the reader granted
// the bucket, the storage read's source, the cli's, passes, and
// storage.Open, beneath it, lets a read through to the provider's factory,
// a recording fake, handed the given token source; so does the writer's
// session. On the same record with its reader on none, the source refuses
// with the cli's own sentinel (errCredentialMissing), in openRole's words,
// and storage.Open refuses a read with storage.ErrReaderRoute in its own,
// which classified kinds credential_missing. Neither reads credentials.yaml.
func TestM3b10aStorageReadsAreTheReadersAtBothLayers(t *testing.T) {
	dir, meta := m3b9aRecord(t, config.RouteCertificate)
	useCertificateSeams(t, kubetest.NewFederation(t))
	configs := m3b10aFakeFor(t, dir, "atlas")
	reads := observeConfigReads(t)

	if _, err := storageReadSource(dir, meta); err != nil {
		t.Fatalf("storageReadSource refused a granted reader on the certificate route: %s", m3b9dSaid(err))
	}
	for i, opt := range []storage.Options{{}, {WithoutKeyring: true}} {
		given := &standInTokens{id: i + 1}
		opt.Dir, opt.Instance, opt.Role, opt.Tokens = dir, "atlas", storage.RoleRead, given
		if _, err := storage.Open(t.Context(), opt); !errors.Is(err, errM3b10aStopped) {
			t.Errorf("storage.Open's read on the certificate route = %s; want it past the route, at the provider", m3b9dSaid(err))
		}
		if got := configs(); len(got) != i+1 || got[i].Tokens != given || len(got[i].Credentials) != 0 || got[i].Ambient {
			t.Errorf("the read reached the provider %d times; want %d, with the given token source alone", len(got), i+1)
		}
	}
	given := &standInTokens{id: 9}
	_, err := storage.Open(t.Context(), storage.Options{Dir: dir, Instance: "atlas", Role: storage.RoleWriter, Tokens: given})
	if !errors.Is(err, errM3b10aStopped) {
		t.Errorf("storage.Open as the writer on the certificate route = %s; want it past the route, at the provider", m3b9dSaid(err))
	}

	// The same record, its reader on none.
	meta.Identity.Roles = slices.DeleteFunc(meta.Identity.Roles, func(r config.DeviceRole) bool { return r.Role == config.RoleReader })
	meta.Identity.Roles = append(meta.Identity.Roles, config.DeviceRole{Role: config.RoleReader, Route: config.RouteNone})
	meta.Reader = nil
	if err := dir.SaveInstanceMetadata("atlas", meta); err != nil {
		stepFailed(t, "dir.SaveInstanceMetadata", err)
	}
	opened := len(configs())
	_, first := storageReadSource(dir, meta)
	m3b9aRefused(t, "storageReadSource with the reader on none", first, fmt.Sprintf(msgNoReaderIdentity, "atlas", "atlas"))
	if errors.Is(first, storage.ErrReaderRoute) {
		t.Error("storageReadSource's refusal is not the cli's own (errCredentialMissing)")
	}
	const fromOpen = `instance "atlas"'s reader is on no route farcast reads storage as; nothing was read`
	for _, opt := range []storage.Options{{}, {WithoutKeyring: true}} {
		opt.Dir, opt.Instance, opt.Role, opt.Tokens = dir, "atlas", storage.RoleRead, standInTokens{}
		session, second := storage.Open(t.Context(), opt)
		switch {
		case session != nil || second == nil:
			t.Fatal("storage.Open opened a read of a record whose reader is on none")
		case !errors.Is(second, storage.ErrReaderRoute) || errors.Is(second, storage.ErrWriterRoute):
			t.Errorf("storage.Open refused with another error (kind %s): %q", kindOf(classified(second)), printable(second.Error()))
		case second.Error() != fromOpen:
			t.Errorf("storage.Open refused in other words\n got %q\nwant %q", printable(second.Error()), fromOpen)
		case kindOf(classified(second)) != kindCredentialMissing:
			t.Errorf("storage.Open's refusal is kind %s; want %s", kindOf(classified(second)), kindCredentialMissing)
		}
	}
	if got := configs(); len(got) != opened {
		t.Errorf("a refused read reached the provider's factory %d times", len(got)-opened)
	}
	if slices.Contains(reads(), installerKeyPath(dir, "atlas")) {
		t.Error("a storage open on the certificate route read credentials.yaml")
	}
}

// C-2/K-1/Q-2 (fix round 1): storageOptions labels each session with its
// role: the reads' (storage.RoleRead) for the plan's source and the storage
// read's, the writer's (storage.RoleWriter) for the writer's. Each session
// is also given the configuration directory, the instance the record names
// and a token source, and keeps the options it was handed; the seam
// resolves each source once.
func TestM3b10aStorageOptionsLabelEachSessionWithItsRole(t *testing.T) {
	dir, meta := m3b9aRecord(t, config.RouteGoogleMadeKey)
	m3b9aInstallerKey(t, dir)
	useCertificateSeams(t, kubetest.NewFederation(t))
	journal := recordStorageTokens(t)
	env, _ := testEnv(dir, output.ModeHuman)
	want := map[string]storage.Role{
		"storagePlanSource":   storage.RoleRead,
		"storageReadSource":   storage.RoleRead,
		"storageWriterSource": storage.RoleWriter,
	}
	sources := m3b10aSources(dir, meta)
	for _, name := range slices.Sorted(maps.Keys(sources)) {
		src, err := sources[name]()
		if err != nil {
			t.Fatalf("%s: %s", name, printable(err.Error()))
		}
		opt, err := storageOptions(env, meta, src, storage.Options{WithoutKeyring: true})
		switch {
		case err != nil:
			t.Errorf("storageOptions over %s refused: %s", name, printable(err.Error()))
		case opt.Role != want[name]:
			t.Errorf("storageOptions over %s labelled the session role %d; want %d", name, opt.Role, want[name])
		case opt.Dir != dir || opt.Instance != meta.Name || opt.Tokens == nil || !opt.WithoutKeyring || opt.Mint:
			t.Errorf("storageOptions over %s gave the directory %t, the instance %q, a token source %t, without the keyring %t, a mint %t",
				name, opt.Dir == dir, opt.Instance, opt.Tokens != nil, opt.WithoutKeyring, opt.Mint)
		}
	}
	if got := journal.Resolutions(); len(got) != len(want) {
		t.Errorf("the seam resolved %v; want each source once", got)
	}
}

// Test 7 (replaces M3b.7's other-routes test; ADR 0024 M3b.11): every
// writer route but the Google-made-key route and the certificate route is
// refused by the writer's storage source in googleWriterRefused's words,
// and by storage.Open with storage.ErrWriterRoute in its own, for the
// writer, before credentials.yaml is read. The storage read's and the
// plan's sources and storage.Open's read are the reader's, granted here on
// the certificate route, and pass whatever the writer's route, to the
// provider's factory, a recording fake. A record that names no identity is
// refused by storageRecord as one a farcast before M3b.7 wrote, and by
// storage.Open with ErrWriterRoute for the writer and ErrReaderRoute for a
// read; a route farcast does not know, which CheckedIdentity leaves no
// record naming, is refused by the writer's source in googleWriterRefused's
// words.
func TestM3b10aStorageRefusesEveryOtherWriterRouteAtBothLayers(t *testing.T) {
	const fromOpen = `instance "atlas"'s writer is on a route whose Google API calls farcast does not make; nothing was read`
	open := func(t *testing.T, dir config.Dir, what string) {
		t.Helper()
		for _, role := range []storage.Role{storage.RoleWriter} {
			session, err := storage.Open(t.Context(), storage.Options{Dir: dir, Instance: "atlas", Role: role, Tokens: standInTokens{}})
			switch {
			case session != nil || err == nil:
				t.Fatalf("storage.Open opened a record with %s", what)
			case !errors.Is(err, storage.ErrWriterRoute) || errors.Is(err, storage.ErrReaderRoute):
				t.Errorf("storage.Open refused a record with %s with another error (kind %s): %q", what, kindOf(classified(err)), printable(err.Error()))
			case err.Error() != fromOpen:
				t.Errorf("storage.Open refused a record with %s in other words\n got %q\nwant %q", what, printable(err.Error()), fromOpen)
			case kindOf(classified(err)) != kindCredentialMissing:
				t.Errorf("storage.Open's refusal of a record with %s is kind %s; want %s", what, kindOf(classified(err)), kindCredentialMissing)
			}
		}
	}
	for _, w := range otherWriterRoutes() {
		t.Run(w.String(), func(t *testing.T) {
			dir, _ := m3b9aRecord(t, w.route)
			useCertificateSeams(t, kubetest.NewFederation(t))
			configs := m3b10aFakeFor(t, dir, "atlas")
			meta, err := dir.LoadInstanceMetadata("atlas")
			if err != nil {
				stepFailed(t, "dir.LoadInstanceMetadata", err)
			}
			reads := observeConfigReads(t)
			for name, build := range m3b10aSources(dir, meta) {
				_, err := build()
				if name != "storageWriterSource" {
					if err != nil {
						t.Errorf("%s with %s refused the granted reader: %s", name, w, m3b9dSaid(err))
					}
					continue
				}
				m3b9aRefused(t, name+" with "+w.String(), err, w.refusalOf("atlas"))
			}
			open(t, dir, w.String())
			if _, err := storage.Open(t.Context(), storage.Options{Dir: dir, Instance: "atlas", Role: storage.RoleRead, Tokens: standInTokens{}}); !errors.Is(err, errM3b10aStopped) {
				t.Errorf("storage.Open's read with %s = %s; want it past the route, at the provider", w, m3b9dSaid(err))
			}
			if got := configs(); len(got) != 1 {
				t.Errorf("the provider's factory was reached %d times with %s; want once, by the read", len(got), w)
			}
			if slices.Contains(reads(), installerKeyPath(dir, "atlas")) {
				t.Errorf("a refusal of %s read credentials.yaml", w)
			}
		})
	}

	t.Run("no identity", func(t *testing.T) {
		dir, meta := m3b9aRecord(t, config.RouteGoogleMadeKey)
		meta.Identity = nil
		if err := dir.SaveInstanceMetadata("atlas", meta); err != nil {
			stepFailed(t, "dir.SaveInstanceMetadata", err)
		}
		reads := observeConfigReads(t)
		const want = `instance "atlas"'s record names no identity route; a farcast before M3b.7 wrote it, and that is not supported`
		_, err := storageRecord(dir, "atlas")
		m3b9aRefused(t, "storageRecord of a record that names no identity", err, want)
		open(t, dir, "no identity")
		_, err = storage.Open(t.Context(), storage.Options{Dir: dir, Instance: "atlas", Role: storage.RoleRead, Tokens: standInTokens{}})
		if !errors.Is(err, storage.ErrReaderRoute) || errors.Is(err, storage.ErrWriterRoute) {
			t.Errorf("storage.Open's read of a record that names no identity = %s; want storage.ErrReaderRoute alone", m3b9dSaid(err))
		}
		if slices.Contains(reads(), installerKeyPath(dir, "atlas")) {
			t.Error("a refusal of a record that names no identity read credentials.yaml")
		}
	})

	t.Run("a route farcast does not know", func(t *testing.T) {
		meta := &config.InstanceMetadata{Name: "atlas", Identity: &config.Identity{Roles: []config.DeviceRole{
			{Role: config.RoleWriter, Route: "made_up"},
			{Role: config.RoleReader, Route: config.RouteCertificate},
		}}}
		const want = `instance "atlas"'s Google API calls on the made_up route are not ones farcast makes; the installer's key was not read`
		for name, build := range m3b10aSources(config.Dir(t.TempDir()), meta) {
			if name != "storageWriterSource" {
				// The reader's, refused in openRole's words for its record.
				continue
			}
			_, err := build()
			m3b9aRefused(t, name+" with a route farcast does not know", err, want)
		}
	})
}

// m3b10aMisnamed records, in a fresh config directory, "staging", an
// installed instance whose storage is a recording fake registered for the
// test, and under "prod" a copy of its record, which names the instance
// "staging", with a valid identity on the Google-made-key route, so that
// only the name's check can refuse it. Both hold a credentials.yaml and a
// keyring. It returns the directory and the fake's open count.
func m3b10aMisnamed(t *testing.T) (config.Dir, *atomic.Int64) {
	t.Helper()
	dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
	var opened atomic.Int64
	provider := fmt.Sprintf("m3b10a-staging-%d", dataCloudSeq.Add(1))
	datasphere.Register(provider, func(datasphere.Config) (datasphere.Provider, error) {
		opened.Add(1)
		return nil, errM3b10aStopped
	})
	stamp := time.Now().UTC().Truncate(time.Second)
	for _, under := range []string{"staging", "prod"} {
		if err := dir.CreateInstance(under); err != nil {
			stepFailed(t, "dir.CreateInstance", err)
		}
		meta := &config.InstanceMetadata{
			Name: "staging", Provider: "gke", Project: "proj-1", Region: "us-central1",
			Cluster: "farcast-staging", Status: config.InstanceRunning,
			Storage: &config.Storage{Bucket: "farcast-staging-0b0b0b0b", Location: "us-central1", Provider: provider, RecordedAt: stamp, CreatedAt: stamp},
		}
		setTestRoutes(t, dir, meta, testRoutes{})
		if err := dir.SaveInstanceMetadata(under, meta); err != nil {
			stepFailed(t, "dir.SaveInstanceMetadata", err)
		}
		if err := dir.SaveInstanceCredentials(under, &config.InstanceCredentials{Provider: "gke", ServiceAccountKey: standInKey}); err != nil {
			stepFailed(t, "dir.SaveInstanceCredentials", err)
		}
		mintKeyring(t, dir, under)
	}
	meta, err := dir.LoadInstanceMetadata("prod")
	if err != nil {
		stepFailed(t, "dir.LoadInstanceMetadata", err)
	}
	if meta.Name != "staging" || checkRecordIdentity("prod", meta) != nil {
		t.Fatal("prod's record does not name staging, or its identity is refused; the test shows nothing")
	}
	return dir, &opened
}

// Test 8a (departure 19): every storage and secret command refuses a
// record kept under the name given that names another instance,
// credential_missing, before any role source is resolved: a role source
// opens the files of the instance the record names, and the commands their
// own. Nothing is resolved, the other instance's storage is never opened,
// and neither instance's files change. Builder A's rows are the commands it
// opens; builder C's are storage cp's upload and secret set under --yes,
// whose writer would open the other instance's storage after the consent:
// for secret set the record's own keyring holds the application's scope, so
// that only the name's check can refuse it before the writer.
//
// Fix round 8, N3 (F3): each command that writes or deletes is also run,
// its Run called directly, in the other consent modes: in a terminal
// (setInteractive) whose answer would consent, read from stdin, or for
// secret set from its controlling terminal; and with neither a terminal
// nor --yes, in human output and under -o json, secret set with no
// controlling terminal. These are storage cp's upload, secret set, storage
// rm of one key and with -r, secret rm, storage key rekey, and rekey's
// --dry-run in the same three modes. Each is refused in recordNamed's
// words, as the rows above are, credential_missing, exit 1, with nothing
// printed on stdout or stderr, no byte of the answer read and the
// controlling terminal opened 0 times; nothing is resolved, staging's
// bucket's provider is opened 0 times, and the tree is as it was.
func TestM3b10aStorageCommandsCheckTheRecordNamesTheInstance(t *testing.T) {
	const want = `instance "prod"'s record names the instance "staging"; farcast renders nothing from it`
	value := func(t *testing.T) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "value")
		if err := os.WriteFile(path, []byte("v"), 0o600); err != nil {
			t.Fatal("the value file could not be written")
		}
		return path
	}
	for _, row := range []struct {
		name    string
		args    func(t *testing.T) []string
		prepare func(t *testing.T, dir config.Dir)
	}{
		{"storage ls", func(*testing.T) []string { return []string{"storage", "ls", "prod:"} }, nil},
		{"storage usage", func(*testing.T) []string { return []string{"storage", "usage", "prod"} }, nil},
		{"storage cp; a download", func(t *testing.T) []string {
			return []string{"storage", "cp", "prod:key", filepath.Join(t.TempDir(), "out")}
		}, nil},
		{"secret ls", func(*testing.T) []string { return []string{"secret", "ls", "prod"} }, nil},
		{"storage rm -y", func(*testing.T) []string { return []string{"storage", "rm", "-y", "prod:key"} }, nil},
		{"secret rm -y", func(*testing.T) []string { return []string{"secret", "rm", "prod", "ns/app", "NAME", "-y"} }, nil},
		{"storage key rekey -y", func(*testing.T) []string { return []string{"storage", "key", "rekey", "prod", "-y"} }, nil},
		{"storage cp --yes; an upload", func(t *testing.T) []string {
			return []string{"storage", "cp", value(t), "prod:key", "--yes"}
		}, nil},
		{"secret set --yes", func(t *testing.T) []string {
			return []string{"secret", "set", "prod", "ns/app", "NAME", "--yes", "--from-file", value(t)}
		}, func(t *testing.T, dir config.Dir) { m3b10cAddScope(t, dir, "prod", "ns", "app") }},
	} {
		t.Run(row.name, func(t *testing.T) {
			dir, opened := m3b10aMisnamed(t)
			if row.prepare != nil {
				row.prepare(t, dir)
			}
			journal := recordStorageTokens(t)
			args := row.args(t)
			before := treeOf(t, dir.Path())
			out, errOut, code := farcastIn(t, dir, append([]string{"-o", "json"}, args...)...)
			if envelope := credentialMissingEnvelope(t, want); code != 1 || strings.TrimSpace(out) != envelope {
				t.Errorf("%s: exit %d\n got %s\nwant %s", row.name, code, printable(out), envelope)
			}
			if errOut != "" {
				t.Errorf("%s printed on stderr: %q", row.name, printable(errOut))
			}
			if got := journal.Resolutions(); len(got) != 0 {
				t.Errorf("%s resolved %v; want nothing", row.name, got)
			}
			if n := opened.Load(); n != 0 {
				t.Errorf("%s opened staging's storage %d times", row.name, n)
			}
			sameTree(t, row.name, before, treeOf(t, dir.Path()))
		})
	}

	// The other consent modes (F3, fix round 8).
	for _, row := range []struct {
		name    string
		command func(t *testing.T) (Command, []string)
		prepare func(t *testing.T, dir config.Dir)
		answer  string
		tty     bool
	}{
		{"storage cp; an upload", func(t *testing.T) (Command, []string) {
			return withFlags(t, &storageCpCommand{}), []string{value(t), "prod:key"}
		}, nil, "y\n", false},
		{"secret set", func(t *testing.T) (Command, []string) {
			return withFlags(t, &secretSetCommand{}, "--from-file", value(t)), []string{"prod", "ns/app", "NAME"}
		}, func(t *testing.T, dir config.Dir) { m3b10cAddScope(t, dir, "prod", "ns", "app") }, "y\n", true},
		{"storage rm", func(t *testing.T) (Command, []string) {
			return withFlags(t, &storageRmCommand{}), []string{"prod:key"}
		}, nil, "1\n", false},
		{"storage rm -r", func(t *testing.T) (Command, []string) {
			return withFlags(t, &storageRmCommand{}, "-r"), []string{"prod:app/"}
		}, nil, "1\n", false},
		{"secret rm", func(t *testing.T) (Command, []string) {
			return withFlags(t, &secretRmCommand{}), []string{"prod", "ns/app", "NAME"}
		}, nil, "NAME\n", false},
		{"storage key rekey", func(t *testing.T) (Command, []string) {
			return withFlags(t, &keyRekeyCommand{}), []string{"prod"}
		}, nil, "y\n", false},
		{"storage key rekey --dry-run", func(t *testing.T) (Command, []string) {
			return withFlags(t, &keyRekeyCommand{}, "--dry-run"), []string{"prod"}
		}, nil, "y\n", false},
	} {
		for _, mode := range []struct {
			name           string
			terminal, json bool
		}{
			{"a terminal", true, false},
			{"neither a terminal nor --yes", false, false},
			{"neither a terminal nor --yes; -o json", false, true},
		} {
			t.Run(row.name+"; "+mode.name, func(t *testing.T) {
				setInteractive(t, mode.terminal)
				dir, opened := m3b10aMisnamed(t)
				if row.prepare != nil {
					row.prepare(t, dir)
				}
				answers := newM3b10cAnswers(row.answer)
				var term *m3b10cTerminal
				if row.tty && mode.terminal {
					term = controllingTerminalFor(t, answers, nil)
				} else {
					term = controllingTerminalFor(t, nil, errNoControllingTerminal)
				}
				journal := recordStorageTokens(t)
				outMode := output.ModeHuman
				if mode.json {
					outMode = output.ModeJSON
				}
				env, out, errb := testEnvBoth(dir, outMode)
				if !row.tty {
					env.In = answers
				}
				cmd, args := row.command(t)
				before := treeOf(t, dir.Path())
				err := cmd.Run(t.Context(), env, args)
				switch {
				case err == nil:
					t.Fatalf("%s was not refused", row.name)
				case err.Error() != want || kindOf(classified(err)) != kindCredentialMissing || exitCodeOf(err) != 1:
					t.Errorf("%s refused (kind %s, exit %d)\n got %q\nwant %q", row.name, kindOf(classified(err)), exitCodeOf(err), printable(err.Error()), want)
				}
				if out.Len() != 0 || errb.Len() != 0 {
					t.Errorf("%s printed %q on stdout and %q on stderr; want nothing", row.name, printable(out.String()), printable(errb.String()))
				}
				if n := answers.bytesRead(); n != 0 {
					t.Errorf("%s read %d bytes of the answer", row.name, n)
				}
				if n := term.opened.Load(); n != 0 {
					t.Errorf("%s opened the controlling terminal %d times", row.name, n)
				}
				if got := journal.Resolutions(); len(got) != 0 {
					t.Errorf("%s resolved %v; want nothing", row.name, got)
				}
				if n := opened.Load(); n != 0 {
					t.Errorf("%s opened staging's storage %d times", row.name, n)
				}
				sameTree(t, row.name, before, treeOf(t, dir.Path()))
			})
		}
	}
}

// m3b10aOrderRow is one storage or secret command line of fix round 7's
// order rows (M3): its name, its arguments against an instance, what is
// prepared in the configuration directory first, if anything, for that
// instance.
type m3b10aOrderRow struct {
	name    string
	args    func(t *testing.T, instance string) []string
	prepare func(t *testing.T, dir config.Dir, instance string)
}

// m3b10aPureRead reports whether the order row named name is a pure read,
// which reads as the reader and never as the writer (ADR 0024 M3b.11, E1).
func m3b10aPureRead(name string) bool {
	return slices.Contains([]string{"storage ls", "storage usage", "storage cp; a download", "secret ls"}, name)
}

// m3b10aOrderRows is test 8a's command lines, against any instance: the
// reads made before any consent, then storage cp's upload and secret set
// under --yes, secret set's keyring holding the application's scope.
func m3b10aOrderRows() []m3b10aOrderRow {
	value := func(t *testing.T) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "value")
		if err := os.WriteFile(path, []byte("v"), 0o600); err != nil {
			t.Fatal("the value file could not be written")
		}
		return path
	}
	return []m3b10aOrderRow{
		{"storage ls", func(_ *testing.T, i string) []string { return []string{"storage", "ls", i + ":"} }, nil},
		{"storage usage", func(_ *testing.T, i string) []string { return []string{"storage", "usage", i} }, nil},
		{"storage cp; a download", func(t *testing.T, i string) []string {
			return []string{"storage", "cp", i + ":key", filepath.Join(t.TempDir(), "out")}
		}, nil},
		{"secret ls", func(_ *testing.T, i string) []string { return []string{"secret", "ls", i} }, nil},
		{"storage rm -y", func(_ *testing.T, i string) []string { return []string{"storage", "rm", "-y", i + ":key"} }, nil},
		{"secret rm -y", func(_ *testing.T, i string) []string { return []string{"secret", "rm", i, "ns/app", "NAME", "-y"} }, nil},
		{"storage key rekey -y", func(_ *testing.T, i string) []string { return []string{"storage", "key", "rekey", i, "-y"} }, nil},
		{"storage cp --yes; an upload", func(t *testing.T, i string) []string {
			return []string{"storage", "cp", value(t), i + ":key", "--yes"}
		}, nil},
		{"secret set --yes", func(t *testing.T, i string) []string {
			return []string{"secret", "set", i, "ns/app", "NAME", "--yes", "--from-file", value(t)}
		}, func(t *testing.T, dir config.Dir, i string) { m3b10cAddScope(t, dir, i, "ns", "app") }},
	}
}

// Fix round 7, M3 (the order sweep): each storage and secret command checks
// the record's identity before its name, its name before the route of the
// Google calls it makes, and the installer's key before anything is
// resolved; a pure read, which since ADR 0024 M3b.11 is the reader's and
// reads no installer key, checks the reader instead (m3b10aPureRead). Through the router in JSON mode, on m3b10aMisnamed's records:
// prod's record, which names "staging", with no identity route, is refused
// in msgNoRoute's words; prod's, with its writer on the uploaded-key route,
// in recordNamed's; and staging's, with its credentials.yaml removed, in
// msgInstallerKeyMissing's. Each is credential_missing, exit 1, the
// envelope alone on stdout and nothing on stderr; nothing is resolved,
// staging's bucket's provider is opened 0 times, and the tree is as it was.
func TestM3b10aStorageCommandsCheckTheRecordThenTheKey(t *testing.T) {
	for _, rec := range []struct {
		label, instance string
		edit            func(t *testing.T, dir config.Dir)
		want            string
	}{
		{"prod's record names staging and no identity route", "prod", func(t *testing.T, dir config.Dir) {
			if _, err := dir.UpdateInstanceMetadata("prod", func(m *config.InstanceMetadata) error {
				m.Identity = nil
				return nil
			}); err != nil {
				stepFailed(t, "dir.UpdateInstanceMetadata", err)
			}
		}, msgNoRoute("prod")},
		{"prod's record names staging; its writer on the uploaded-key route", "prod", m3b10bWriterOnUploadedKey,
			`instance "prod"'s record names the instance "staging"; farcast renders nothing from it`},
		{"staging's credentials.yaml removed", "staging", func(t *testing.T, dir config.Dir) {
			if err := os.Remove(installerKeyPath(dir, "staging")); err != nil {
				stepFailed(t, "os.Remove", err)
			}
		}, fmt.Sprintf(msgInstallerKeyMissing, "staging", "staging")},
	} {
		for _, row := range m3b10aOrderRows() {
			t.Run(rec.label+"; "+row.name, func(t *testing.T) {
				dir, opened := m3b10aMisnamed(t)
				if row.prepare != nil {
					row.prepare(t, dir, rec.instance)
				}
				rec.edit(t, dir)
				meta, err := dir.LoadInstanceMetadata("prod")
				if err != nil {
					stepFailed(t, "dir.LoadInstanceMetadata", err)
				}
				if meta.Name != "staging" {
					t.Fatal("prod's record does not name staging; the row shows nothing")
				}
				journal := recordStorageTokens(t)
				args := row.args(t, rec.instance)
				before := treeOf(t, dir.Path())
				out, errOut, code := farcastIn(t, dir, append([]string{"-o", "json"}, args...)...)
				want := rec.want
				if rec.instance == "staging" && m3b10aPureRead(row.name) {
					// Since ADR 0024 M3b.11 a pure read is the reader's, and reads no
					// installer key: staging, which records no reader, is refused in
					// the reader's words, with --yes offered, its writer opening on
					// this machine's record.
					want = fmt.Sprintf(msgNoReaderIdentity, "staging", "staging") + fmt.Sprintf(msgReadWithYes, "staging") + nothingSent
				}
				if envelope := credentialMissingEnvelope(t, want); code != 1 || strings.TrimSpace(out) != envelope {
					t.Errorf("%s: exit %d\n got %s\nwant %s", row.name, code, printable(out), envelope)
				}
				if errOut != "" {
					t.Errorf("%s printed on stderr: %q", row.name, printable(errOut))
				}
				if got := journal.Resolutions(); len(got) != 0 {
					t.Errorf("%s resolved %v; want nothing", row.name, got)
				}
				if n := opened.Load(); n != 0 {
					t.Errorf("%s opened staging's storage %d times", row.name, n)
				}
				sameTree(t, row.name, before, treeOf(t, dir.Path()))
			})
		}
	}
}

// m3b10aRouted is a command line refused through the router, in JSON mode,
// before any storage source is resolved: its name, its arguments, what is
// prepared first, and exactly what it prints on stdout and on stderr, and
// its exit code.
type m3b10aRouted struct {
	name           string
	args           func(t *testing.T) []string
	prepare        func(t *testing.T, dir config.Dir)
	stdout, stderr string
	code           int
}

// m3b10aUsage is the router's usage error of group's command: msg and its
// help hint on stderr, nothing on stdout, exit 2.
func m3b10aUsage(group, msg string) (stdout, stderr string, code int) {
	return "", "farcast " + group + ": " + msg + "\nRun 'farcast help " + group + "' for usage.\n", 2
}

// m3b10aEnvelope is the envelope JSON mode prints, alone on stdout, for a
// refusal whose text is msg, of kind, exit 1.
func m3b10aEnvelope(t *testing.T, msg, kind string) string {
	t.Helper()
	quoted, err := json.Marshal(msg)
	if err != nil {
		t.Fatal("the refusal's text did not encode")
	}
	return `{"error":{"message":` + string(quoted) + `,"code":1,"kind":"` + kind + `"}}` + "\n"
}

// m3b10aRefusedThroughTheRouter runs each row's command line, in JSON mode,
// from an empty working directory, against a fresh m3b10aMisnamed
// directory (prod's record names "staging"), after the row's preparation,
// and fails t unless it printed exactly the row's stdout and stderr and
// exited with its code; no file of the configuration directory named
// credentials.yaml was read, nothing was resolved, staging's bucket's
// provider was opened 0 times, and the tree is as it was.
func m3b10aRefusedThroughTheRouter(t *testing.T, rows []m3b10aRouted) {
	t.Helper()
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			dir, opened := m3b10aMisnamed(t)
			if row.prepare != nil {
				row.prepare(t, dir)
			}
			journal := recordStorageTokens(t)
			reads := observeConfigReads(t)
			args := row.args(t)
			before := treeOf(t, dir.Path())
			out, errOut, code := farcastIn(t, dir, append([]string{"-o", "json"}, args...)...)
			if code != row.code || out != row.stdout || errOut != row.stderr {
				t.Errorf("%s: exit %d, stdout %s, stderr %s\nwant exit %d, stdout %s, stderr %s", row.name, code,
					printable(fmt.Sprintf("%q", out)), printable(fmt.Sprintf("%q", errOut)),
					row.code, printable(fmt.Sprintf("%q", row.stdout)), printable(fmt.Sprintf("%q", row.stderr)))
			}
			for _, p := range reads() {
				if filepath.Base(p) == "credentials.yaml" {
					t.Errorf("%s read a credentials.yaml", row.name)
				}
			}
			if got := journal.Resolutions(); len(got) != 0 {
				t.Errorf("%s resolved %v; want nothing", row.name, got)
			}
			if n := opened.Load(); n != 0 {
				t.Errorf("%s opened staging's storage %d times", row.name, n)
			}
			sameTree(t, row.name, before, treeOf(t, dir.Path()))
		})
	}
}

// m3b10aArgs is a row's fixed command line.
func m3b10aArgs(args ...string) func(*testing.T) []string {
	return func(*testing.T) []string { return args }
}

// m3b10aRow is the row name whose fixed command line args prints exactly
// stdout and stderr and exits with code.
func m3b10aRow(name string, args []string, stdout, stderr string, code int) m3b10aRouted {
	return m3b10aRouted{name: name, args: m3b10aArgs(args...), stdout: stdout, stderr: stderr, code: code}
}

// m3b10aUsageRow is the row name whose fixed command line args is refused
// as group's usage error msg (m3b10aUsage).
func m3b10aUsageRow(name string, args []string, group, msg string) m3b10aRouted {
	stdout, stderr, code := m3b10aUsage(group, msg)
	return m3b10aRow(name, args, stdout, stderr, code)
}

// Fix round 7, M3 (the order sweep): storage ls, storage usage and secret
// ls check their operands in their order before the record: the operand
// count before the instance's, storage usage's instance before its prefix
// refusal, and that refusal before the record. Through the router in JSON
// mode, on m3b10aMisnamed's records: storage ls of nope: and prod: and
// storage usage of nope and prod are refused in their count's words;
// storage usage of nope:x and of nope as no such instance, internal; storage
// usage of prod:x, prod's record naming staging, in its prefix refusal's
// words; and secret ls of prod, a and b in its count's words. Each prints
// exactly that, reads no credentials.yaml, resolves nothing, opens
// staging's bucket's provider 0 times and leaves the tree as it was.
func TestM3b10aReadCommandsCheckTheirOperandsFirst(t *testing.T) {
	usage, row := m3b10aUsageRow, m3b10aRow
	m3b10aRefusedThroughTheRouter(t, []m3b10aRouted{
		usage("storage ls of two operands", []string{"storage", "ls", "nope:", "prod:"}, "storage",
			"storage ls takes one <instance>[:<prefix>] argument"),
		usage("storage usage of two operands", []string{"storage", "usage", "nope", "prod"}, "storage",
			"storage usage takes one instance argument"),
		row("storage usage of a prefix of no instance", []string{"storage", "usage", "nope:x"},
			m3b10aEnvelope(t, `no such instance "nope" (and no local file "nope:x")`, kindInternal), "", 1),
		row("storage usage of no instance", []string{"storage", "usage", "nope"},
			m3b10aEnvelope(t, `no such instance "nope"`, kindInternal), "", 1),
		usage("storage usage of a prefix of a record naming another instance", []string{"storage", "usage", "prod:x"}, "storage",
			"storage usage reports the whole bucket; it cannot scope to a prefix, because that would need the keyring and usage deliberately runs without one"),
		usage("secret ls of three operands", []string{"secret", "ls", "prod", "a", "b"}, "secret",
			"secret ls takes an instance and an optional <namespace>/<application>"),
	})
}

// Fix round 7, M3 (the order sweep), since ADR 0024 M3b.11 (design D5):
// storage deploy's plan builds its bucket grant's storage source, the
// reader's, only where it opens the bucket's IAM, and reads no installer's
// key. On newStorageRig's instance, --plan reads credentials.yaml 0 times
// and opens the bucket IAM 0 times on a first deploy without --grant-bucket;
// and once, handed the plan's storage source (sourcePlan, no consent, Cloud
// Storage's scopes), on a first deploy with --grant-bucket and on a
// recorded bucket without and with it. It counts reads and opens only: that
// the source is checked before the bucket's IAM is opened is pinned by
// TestM3b10aStorageDeploysGrantStepsCheckTheirSourceBeforeTheyOpen (fix
// round 8, N3, t8-2).
func TestM3b10aStorageDeploysPlanReadsTheKeyForTheGrantItOpens(t *testing.T) {
	for _, row := range []struct {
		name          string
		first, grant  bool
		reads, opened int
	}{
		{"a first deploy", true, false, 0, 0},
		{"a first deploy; --grant-bucket", true, true, 0, 1},
		{"a recorded bucket", false, false, 0, 1},
		{"a recorded bucket; --grant-bucket", false, true, 0, 1},
	} {
		t.Run(row.name, func(t *testing.T) {
			var edit func(m *config.InstanceMetadata)
			if row.first {
				edit = func(m *config.InstanceMetadata) { m.Storage = nil }
			}
			r := newStorageRig(t, edit)
			var flags []string
			if row.grant {
				flags = []string{"--grant-bucket"}
			}
			reads := observeConfigReads(t)
			r.plan(t, flags...)
			n := 0
			for _, p := range reads() {
				if filepath.Base(p) == "credentials.yaml" {
					n++
				}
			}
			if n != row.reads {
				t.Errorf("%s: --plan read credentials.yaml %d times; want %d", row.name, n, row.reads)
			}
			want := []bucketGrantSource{{Kind: sourcePlan, Scopes: kube.ScopesStorage}}
			if opened, _, _ := r.bg.counts(); opened != row.opened || (row.opened == 1 && !slices.Equal(r.bg.sources, want)) {
				t.Errorf("%s: --plan opened the bucket IAM %d times, handed %v; want %d", row.name, opened, r.bg.sources, row.opened)
			}
		})
	}
}

// Fix round 7, M3 (the order sweep): storage deploy's storage steps, called
// directly, each refuse what their source refuses before they open
// anything. readBucketGrant (since ADR 0024 M3b.11), on a first deploy
// under --grant-bucket and on a recorded bucket, read as a reader the
// record does not show granted the bucket, is refused in
// msgReaderResourceUngranted's words, and read as the writer on the
// uploaded-key route in googleWriterRefused's, with the bucket IAM opened 0
// times. applyBucketGrant, with the writer on the
// uploaded-key route, is refused in googleAPIRefused's words,
// credential_missing, and, with a uid the API server does not issue, in
// workloadUIDPrincipal's, internal; each with "nothing was written", the
// bucket IAM opened 0 times and nothing resolved.
func TestM3b10aStorageDeploysGrantStepsCheckTheirSourceBeforeTheyOpen(t *testing.T) {
	const ungranted = "" // msgReaderResourceUngranted, for the record's remedy
	for _, row := range []struct {
		name  string
		route config.Route
		gb    planGoogle
		first bool
		want  string
	}{
		{"a reader not granted the bucket; a first deploy", config.RouteGoogleMadeKey, planGoogle{who: googleReader}, true, ungranted},
		{"a reader not granted the bucket; a recorded bucket", config.RouteGoogleMadeKey, planGoogle{who: googleReader}, false, ungranted},
		{"the writer on the uploaded-key route; a first deploy", config.RouteUploadedKey,
			planGoogle{who: googleWriter, consent: writerConsent(consentYes, true)}, true, `instance "atlas"'s Google API calls on the uploaded-key route are not made before M3b.17; the installer's key was not read`},
		{"the writer on the uploaded-key route; a recorded bucket", config.RouteUploadedKey,
			planGoogle{who: googleWriter, consent: writerConsent(consentYes, true)}, false, `instance "atlas"'s Google API calls on the uploaded-key route are not made before M3b.17; the installer's key was not read`},
	} {
		t.Run("readBucketGrant; "+row.name, func(t *testing.T) {
			dir, meta := m3b9aRecord(t, row.route)
			useCertificateSeams(t, kubetest.NewFederation(t))
			meta.Reader.Bucket = ""
			env, _, _, _ := newInstallEnv(t, output.ModeHuman)
			env.ConfigDir = dir
			bg := &fakeBucketGrants{}
			c := &storageDeployCommand{grantBucket: true, openBucketGrants: bg.open}
			p := preparedStorageDeploy{mintsStorage: row.first, bucket: "farcast-atlas-0b0b0b0b"}
			_, err := c.readBucketGrant(t.Context(), env, meta, p, fixtureKeyholderUID, row.gb)
			want := row.want
			if want == ungranted {
				want = fmt.Sprintf(msgReaderResourceUngranted, "atlas", "gs://farcast-atlas-0b0b0b0b", grantRemedy(meta))
			}
			m3b9aRefused(t, "readBucketGrant on "+row.name, err, want)
			if opened, _, _ := bg.counts(); opened != 0 {
				t.Errorf("readBucketGrant on %s opened the bucket IAM %d times; want none", row.name, opened)
			}
		})
	}
	for _, row := range []struct {
		name, uid, want, kind string
	}{
		{"the uploaded-key route", fixtureKeyholderUID,
			`instance "atlas"'s Google API calls on the uploaded-key route are not made before M3b.17; the installer's key was not read; nothing was written`, kindCredentialMissing},
		{"the uploaded-key route; a uid the API server does not issue", "not a uid",
			"a ServiceAccount uid that is not one the API server issues reached a grant; farcast renders nothing from it; nothing was written", kindInternal},
	} {
		t.Run("applyBucketGrant; "+row.name, func(t *testing.T) {
			dir, meta := m3b9aRecord(t, config.RouteUploadedKey)
			env, _, _, _ := newInstallEnv(t, output.ModeHuman)
			env.ConfigDir = dir
			bg := &fakeBucketGrants{}
			journal := recordStorageTokens(t)
			c := &storageDeployCommand{openBucketGrants: bg.open}
			_, err := c.applyBucketGrant(t.Context(), env, meta, fixtureBucketGrant(plan.GrantMissing, plan.GrantMissing), "farcast-atlas-0b0b0b0b", row.uid,
				"the printed commands\n", nil, consentYes, writerConsent(consentYes, true))
			switch {
			case err == nil:
				t.Fatalf("applyBucketGrant on %s was not refused", row.name)
			case err.Error() != row.want || kindOf(classified(err)) != row.kind:
				t.Errorf("applyBucketGrant on %s refused (kind %s)\n got %q\nwant %q", row.name, kindOf(classified(err)), printable(err.Error()), row.want)
			}
			if opened, reads, sets := bg.counts(); opened+reads+sets != 0 {
				t.Errorf("applyBucketGrant on %s opened the bucket IAM %d times, read its policy %d and wrote it %d; want none", row.name, opened, reads, sets)
			}
			if got := journal.Resolutions(); len(got) != 0 {
				t.Errorf("applyBucketGrant on %s resolved %v; want nothing", row.name, got)
			}
		})
	}
}

// Fix round 7, M3 (the order sweep): storage deploy's mint (mintStorage),
// called directly with --yes's consent on m3b10aMisnamed's records, checks
// the record's identity, then its name, then the writer's route, before it
// resolves or opens anything: prod's record, which names "staging", is
// refused in recordNamed's words, with no identity route in msgNoRoute's,
// and with its writer on the uploaded-key route in recordNamed's; staging's,
// with its writer on the uploaded-key route, in googleAPIRefused's. Each is
// credential_missing; nothing is resolved and staging's bucket's provider is
// opened 0 times.
func TestM3b10aStorageDeploysMintChecksTheRecordThenTheRoute(t *testing.T) {
	const misnamed = `instance "prod"'s record names the instance "staging"; farcast renders nothing from it`
	for _, row := range []struct {
		name, instance, want string
		edit                 func(t *testing.T, dir config.Dir)
	}{
		{"prod's record names staging", "prod", misnamed, nil},
		{"prod's record names staging and no identity route", "prod", msgNoRoute("prod"), func(t *testing.T, dir config.Dir) {
			if _, err := dir.UpdateInstanceMetadata("prod", func(m *config.InstanceMetadata) error {
				m.Identity = nil
				return nil
			}); err != nil {
				stepFailed(t, "dir.UpdateInstanceMetadata", err)
			}
		}},
		{"prod's record names staging; its writer on the uploaded-key route", "prod", misnamed, m3b10bWriterOnUploadedKey},
		{"staging's writer on the uploaded-key route", "staging",
			`instance "staging"'s Google API calls on the uploaded-key route are not made before M3b.17; the installer's key was not read`,
			func(t *testing.T, dir config.Dir) {
				meta, err := dir.LoadInstanceMetadata("staging")
				if err != nil {
					stepFailed(t, "dir.LoadInstanceMetadata", err)
				}
				setTestRoutes(t, dir, meta, testRoutes{Writer: config.RouteUploadedKey})
				if err := dir.SaveInstanceMetadata("staging", meta); err != nil {
					stepFailed(t, "dir.SaveInstanceMetadata", err)
				}
			}},
	} {
		t.Run(row.name, func(t *testing.T) {
			dir, opened := m3b10aMisnamed(t)
			if row.edit != nil {
				row.edit(t, dir)
			}
			env, _, _, _ := newInstallEnv(t, output.ModeHuman)
			env.ConfigDir = dir
			journal := recordStorageTokens(t)
			err := mintStorage(t.Context(), env, row.instance, writerConsent(consentYes, true))
			m3b9aRefused(t, "the mint of "+row.name, err, row.want)
			if got := journal.Resolutions(); len(got) != 0 {
				t.Errorf("the mint of %s resolved %v; want nothing", row.name, got)
			}
			if n := opened.Load(); n != 0 {
				t.Errorf("the mint of %s opened staging's storage %d times", row.name, n)
			}
		})
	}
}

// Fix round 7, M3 (the order sweep): toolchain checks its operand count
// before the record, and the record's name before whether it names a
// registry. Through the router in JSON mode (m3b10aRefusedThroughTheRouter),
// from an empty working directory, on m3b10aMisnamed's records, whose
// records name no registry: toolchain of nope and prod is refused in its
// count's words, a usage error, exit 2; and toolchain of prod with
// --builder, prod's record naming staging, in recordNamed's,
// credential_missing, exit 1. Each prints exactly that, reads no
// credentials.yaml, resolves nothing, opens staging's bucket's provider 0
// times and leaves the tree as it was.
func TestM3b10aToolchainChecksItsOperandAndTheRecordsNameFirst(t *testing.T) {
	m3b10aRefusedThroughTheRouter(t, []m3b10aRouted{
		m3b10aUsageRow("toolchain of nope and prod", []string{"toolchain", "nope", "prod"}, "toolchain",
			"toolchain takes one instance argument"),
		m3b10aRow("toolchain of prod with --builder; prod's record names staging", []string{"toolchain", "prod", "--builder", "x"},
			credentialMissingEnvelope(t, `instance "prod"'s record names the instance "staging"; farcast renders nothing from it`)+"\n", "", 1),
	})
}

// m3b10aDeployModes are the modes fix round 8's mode sweep (N4) runs
// storage deploy in: --plan, --confirm with the plan's digest (a
// well-formed digest of zeros when the plan is refused), --yes, a terminal
// whose answers would consent and one whose answer would decline, and
// neither a terminal nor an answer, in human output and under -o json.
var m3b10aDeployModes = []string{"--plan", "--confirm", "--yes", "a terminal that would consent", "a terminal that would decline",
	"neither a terminal nor an answer", "neither a terminal nor an answer; -o json"}

// m3b10aDeployRun is one storage deploy run of a mode: its error, what it
// printed, what it had printed on stderr at the first read of the
// terminal's answers, how many bytes of them it read, and how many times it
// opened the bucket IAM.
type m3b10aDeployRun struct {
	err            error
	stdout, stderr string
	atRead         string
	read           int
	opened         int
}

// m3b10aSummaryMode names, to a row's want, the summary path, whose plan
// the writer reads after the yes (ADR 0024 M3b.11).
const m3b10aSummaryMode = "the summary path"

// m3b10aDeployLines is the mode of fix round 9's summary-path rows (P3;
// R9-C1): a terminal whose answers, a yes to each question, are handed one
// line per read (m3b10aLines), so the bytes read are those of the questions
// asked.
const m3b10aDeployLines = "a terminal that would consent; a line per read"

// m3b10aLines hands a's bytes one line per read, as a terminal in canonical
// mode does: it reads a byte at a time and stops after a newline.
type m3b10aLines struct{ a *m3b10cAnswers }

func (l m3b10aLines) Read(p []byte) (int, error) {
	n := 0
	for n < len(p) {
		m, err := l.a.Read(p[n : n+1])
		n += m
		if err != nil {
			if n > 0 {
				return n, nil
			}
			return 0, err
		}
		if m == 1 && p[n-1] == '\n' {
			break
		}
	}
	return n, nil
}

// m3b10aDeploy runs storage deploy on r in mode with flags. In
// m3b10aDeployLines the terminal's answers are handed one line per read.
func m3b10aDeploy(t *testing.T, r *storageRig, mode string, flags ...string) m3b10aDeployRun {
	t.Helper()
	digest := ""
	if mode == "--confirm" {
		digest = "sha256:" + strings.Repeat("0", 64)
		if out, _, err := r.run(t, append([]string{"--plan"}, flags...)...); err == nil {
			digest = printedDocument(t, []byte(out)).Digest
		}
	}
	before, _, _ := r.bg.counts()
	out, errb := &strings.Builder{}, &strings.Builder{}
	var run m3b10aDeployRun
	answers := newM3b10cAnswers("")
	switch mode {
	case "--plan", "--confirm", "--yes", "neither a terminal nor an answer; -o json":
		env, o, e := testEnvBoth(r.dir, output.ModeJSON)
		f := flags
		switch mode {
		case "--plan":
			f = append([]string{"--plan"}, flags...)
		case "--confirm":
			f = append([]string{"--confirm", digest}, flags...)
		case "--yes":
			f = append([]string{"--yes"}, flags...)
		}
		c := r.cmd(t, f...)
		c.interactive = func(*Env) bool { return false }
		run.err = c.Run(t.Context(), env, []string{writeName})
		out.WriteString(o.String())
		errb.WriteString(e.String())
	default:
		env, o, e := testEnvBoth(r.dir, output.ModeHuman)
		terminal := mode != "neither a terminal nor an answer"
		if mode == "a terminal that would consent" || mode == m3b10aDeployLines {
			answers = newM3b10cAnswers("y\ny\ny\n")
		} else if terminal {
			answers = newM3b10cAnswers("n\n")
		}
		answers.at = func() { run.atRead = e.String() }
		env.In = answers
		// One line per read, as a terminal hands them, so a run that asks
		// more than one question (since ADR 0024 M3b.11, --grant-bucket
		// over a policy its plan could not read) reads each its own.
		if mode == m3b10aDeployLines || mode == "a terminal that would consent" {
			env.In = m3b10aLines{answers}
		}
		c := r.cmd(t, flags...)
		c.interactive = func(*Env) bool { return terminal }
		run.err = c.Run(t.Context(), env, []string{writeName})
		out.WriteString(o.String())
		errb.WriteString(e.String())
	}
	after, _, _ := r.bg.counts()
	run.stdout, run.stderr, run.read, run.opened = out.String(), errb.String(), answers.bytesRead(), after-before
	return run
}

// Fix round 8, N4 (the mode sweep): storage deploy's plan reads the bucket
// grant (readBucketGrant) in every mode that reaches its plan, and says the
// plan's lines before its question, each step in each mode. On
// newStorageRig's "atlas", without and with --grant-bucket, in each of
// m3b10aDeployModes. With neither a terminal nor an answer the run is
// refused before its plan in the cost gate's words, or with --grant-bucket
// in msgGrantBucketTerminal's; with --grant-bucket --yes is refused in
// msgGrantBucketYes's; each a usage error, exit 2, with no credentials.yaml
// read, nothing printed and the bucket IAM opened 0 times. Otherwise: a
// first deploy without --grant-bucket opens the bucket IAM 0 times and is
// not refused; with --grant-bucket and a provider without bucket IAM its
// plan is blocked, printed under --plan, refused in
// msgBucketGrantIncapable's words otherwise, and a bucket IAM that does not
// open refuses it in that error's words. On a recorded bucket a provider
// without bucket IAM, opened once, does not refuse the deploy without
// --grant-bucket and blocks it with; a bucket IAM that does not open, a
// bucket its labels do not prove the instance's and a policy that does not
// read each refuse it in their words. A refusal prints nothing, reads no
// answer, and opens the bucket IAM once. On a record naming no image
// registry the registry's notice is the first thing said: on stderr at the
// first read of a terminal's answer, and under --yes and --confirm at the
// head of stderr. On a record with no reader route a terminal's first read
// follows the summary, which ends saying the cluster was not read, then the
// cost question. Fix round 9, P3 (R9-C1): every row runs on the summary path
// too, a terminal on a record with no reader route whose answers, a yes to
// each question, are handed one line per read, and opens the bucket IAM as
// it does in a terminal; so do a first deploy without --grant-bucket over a
// provider without bucket IAM and over a bucket IAM that does not open,
// which open it 0 times. A row not refused there goes through. A refusal is
// said in its words, exit 1, with the cost question's answer alone read,
// nothing said after the summary and the cost question, so no grant
// question asked, nothing printed on stdout, and nothing minted, ensured,
// pushed, built, applied or set (wroteNothing).
func TestM3b10aStorageDeployChecksItsGrantStepsAndLinesInEveryMode(t *testing.T) {
	errOpen := errors.New("the bucket IAM does not open")
	errPolicy := errors.New("the policy does not read")
	// policyUnreadAs is a policy read's refusal in mode (ADR 0024 M3b.11):
	// the reader's before consent, the writer's under --yes and on the
	// summary path.
	policyUnreadAs := func(mode string) string {
		as := "reader"
		if mode == "--yes" || mode == m3b10aSummaryMode {
			as = "writer"
		}
		return `read the IAM policy of gs://` + rigBucket + ` as instance "atlas"'s ` + as + `: ` + errPolicy.Error()
	}
	first := func(r *storageRig) {
		delete(r.accounts, dsdeploy.DefaultName)
		r.mintsBucket(nil)
	}
	type want struct {
		err     string
		code    int
		opened  int
		blocked string
	}
	ok := func(opened int) want { return want{opened: opened} }
	refused := func(msg string) want { return want{err: msg, code: 1, opened: 1} }
	type deployRow struct {
		name    string
		gb      bool
		first   bool
		prepare func(r *storageRig)
		want    func(mode string) want
	}
	rows := []deployRow{
		{"a first deploy", false, true, nil, func(string) want { return ok(0) }},
		{"a first deploy; no bucket IAM", true, true, func(r *storageRig) { r.bg.openErr = storage.ErrNoBucketGrants }, func(mode string) want {
			if mode == "--plan" {
				return want{opened: 1, blocked: msgBucketGrantIncapable}
			}
			return refused(msgBucketGrantIncapable)
		}},
		{"a first deploy; a bucket IAM that does not open", true, true, func(r *storageRig) { r.bg.openErr = errOpen },
			func(string) want { return refused(errOpen.Error()) }},
		{"a recorded bucket; no bucket IAM", false, false, func(r *storageRig) { r.bg.openErr = storage.ErrNoBucketGrants },
			func(string) want { return ok(1) }},
		{"a recorded bucket; no bucket IAM", true, false, func(r *storageRig) { r.bg.openErr = storage.ErrNoBucketGrants }, func(mode string) want {
			if mode == "--plan" {
				return want{opened: 1, blocked: msgBucketGrantIncapable}
			}
			return refused(msgBucketGrantIncapable)
		}},
		{"a recorded bucket; a bucket IAM that does not open", false, false, func(r *storageRig) { r.bg.openErr = errOpen },
			func(string) want { return refused(errOpen.Error()) }},
		{"a recorded bucket; a bucket IAM that does not open", true, false, func(r *storageRig) { r.bg.openErr = errOpen },
			func(string) want { return refused(errOpen.Error()) }},
		{"a recorded bucket its labels do not prove", false, false, func(r *storageRig) { r.bg.stateErr = storage.ErrBucketUnproven },
			func(string) want { return refused(storage.ErrBucketUnproven.Error()) }},
		{"a recorded bucket its labels do not prove", true, false, func(r *storageRig) { r.bg.stateErr = storage.ErrBucketUnproven },
			func(string) want { return refused(storage.ErrBucketUnproven.Error()) }},
		{"a recorded bucket whose policy does not read", false, false, func(r *storageRig) { r.bg.stateErr = errPolicy },
			func(mode string) want { return refused(policyUnreadAs(mode)) }},
		{"a recorded bucket whose policy does not read", true, false, func(r *storageRig) { r.bg.stateErr = errPolicy },
			func(mode string) want { return refused(policyUnreadAs(mode)) }},
	}
	for _, row := range rows {
		for _, mode := range m3b10aDeployModes {
			name := row.name
			var flags []string
			if row.gb {
				name, flags = name+"; --grant-bucket", []string{"--grant-bucket"}
			}
			t.Run(name+"; "+mode, func(t *testing.T) {
				var edit func(m *config.InstanceMetadata)
				if row.first {
					edit = func(m *config.InstanceMetadata) { m.Storage = nil }
				}
				r := newStorageRig(t, edit)
				if row.first {
					first(r)
				}
				if row.prepare != nil {
					row.prepare(r)
				}
				meta, err := r.dir.LoadInstanceMetadata(writeName)
				if err != nil {
					stepFailed(t, "dir.LoadInstanceMetadata", err)
				}
				w := row.want(mode)
				switch {
				case strings.HasPrefix(mode, "neither") && row.gb:
					w = want{err: msgGrantBucketTerminal, code: 2}
				case strings.HasPrefix(mode, "neither"):
					w = want{err: keyholderCostUsage(keyholderCost(meta, floorFull(meta))).Error(), code: 2}
				case mode == "--yes" && row.gb:
					w = want{err: fmt.Sprintf(msgGrantBucketYes, writeName, writeName), code: 2}
				}
				reads := observeConfigReads(t)
				run := m3b10aDeploy(t, r, mode, flags...)
				if w.code == 2 {
					for _, p := range reads() {
						if filepath.Base(p) == "credentials.yaml" {
							t.Errorf("%s read a credentials.yaml before it was refused", name)
						}
					}
				}
				switch {
				case w.err == "" && run.err != nil:
					t.Errorf("%s = %s; want it through", name, m3b9dSaid(run.err))
				case w.err != "" && (run.err == nil || run.err.Error() != w.err || exitCodeOf(run.err) != w.code):
					t.Errorf("%s = %s (exit %d); want %q, exit %d", name, m3b9dSaid(run.err), exitCodeOf(run.err), printable(w.err), w.code)
				}
				if w.err != "" && (run.stdout != "" || run.stderr != "" || run.read != 0) {
					t.Errorf("%s printed %q and %q and read %d bytes of the answers; want nothing", name, printable(run.stdout), printable(run.stderr), run.read)
				}
				if run.opened != w.opened {
					t.Errorf("%s opened the bucket IAM %d times; want %d", name, run.opened, w.opened)
				}
				if w.blocked != "" {
					b := decodedBound(t, printedDocument(t, []byte(run.stdout)))
					if len(b.Blocked) != 1 || b.Blocked[0].Message != w.blocked {
						t.Errorf("%s blocked %+v; want %q alone", name, b.Blocked, w.blocked)
					}
				}
			})
		}
	}
	// The summary path (fix round 9, P3; R9-C1): each row in a terminal on a
	// record with no reader route, install's record, its answers handed one
	// line per read; and, on a first deploy without --grant-bucket, a
	// provider without bucket IAM and a bucket IAM that does not open, which
	// it never opens.
	summary := append(slices.Clone(rows),
		deployRow{"a first deploy; no bucket IAM", false, true, func(r *storageRig) { r.bg.openErr = storage.ErrNoBucketGrants },
			func(string) want { return ok(0) }},
		deployRow{"a first deploy; a bucket IAM that does not open", false, true, func(r *storageRig) { r.bg.openErr = errOpen },
			func(string) want { return ok(0) }})
	for _, row := range summary {
		name := "the summary path; " + row.name
		var flags []string
		if row.gb {
			name, flags = name+"; --grant-bucket", []string{"--grant-bucket"}
		}
		t.Run(name, func(t *testing.T) {
			r := newStorageRig(t, func(m *config.InstanceMetadata) {
				setTestRoutes(t, "", m, testRoutes{Reader: config.RouteNone})
				if row.first {
					m.Storage = nil
				}
			})
			if row.first {
				first(r)
			}
			if row.prepare != nil {
				row.prepare(r)
			}
			meta, err := r.dir.LoadInstanceMetadata(writeName)
			if err != nil {
				stepFailed(t, "dir.LoadInstanceMetadata", err)
			}
			w := row.want(m3b10aSummaryMode)
			run := m3b10aDeploy(t, r, m3b10aDeployLines, flags...)
			if run.opened != w.opened {
				t.Errorf("%s opened the bucket IAM %d times; want %d", name, run.opened, w.opened)
			}
			if w.err == "" {
				if run.err != nil {
					t.Errorf("%s = %s; want it through", name, m3b9dSaid(run.err))
				}
				return
			}
			if run.err == nil || run.err.Error() != w.err || exitCodeOf(run.err) != w.code {
				t.Errorf("%s = %s (exit %d); want %q, exit %d", name, m3b9dSaid(run.err), exitCodeOf(run.err), printable(w.err), w.code)
			}
			costAsked := fmt.Sprintf(msgNoReaderRoute, writeName) + "\n" + keyholderCostQuestion(writeName, keyholderCost(meta, floorFull(meta))) + "\nDeploy it? [y/N]: "
			if run.read != len("y\n") || !strings.HasSuffix(run.atRead, costAsked) || run.stderr != run.atRead || run.stdout != "" {
				t.Errorf("%s read %d bytes of the answers, said %q at the first read and %q in all, and printed %q\nwant the cost's answer alone read, after the summary ending\n%q, nothing said after it and nothing printed",
					name, run.read, printable(run.atRead), printable(run.stderr), printable(run.stdout), printable(costAsked))
			}
			r.wroteNothing(t)
		})
	}
	for _, gb := range []bool{false, true} {
		var flags []string
		suffix := ""
		if gb {
			flags, suffix = []string{"--grant-bucket"}, "; --grant-bucket"
		}
		for _, mode := range []string{"--confirm", "--yes", "a terminal that would consent", "a terminal that would decline"} {
			if gb && mode == "--yes" {
				continue
			}
			t.Run("a record naming no registry"+suffix+"; "+mode, func(t *testing.T) {
				r := newStorageRig(t, func(m *config.InstanceMetadata) { m.Registry = nil })
				meta, err := r.dir.LoadInstanceMetadata(writeName)
				if err != nil {
					stepFailed(t, "dir.LoadInstanceMetadata", err)
				}
				notice := terminalText(fmt.Sprintf(msgRegistryToCreate, writeName, registryTarget(meta))) + "\n"
				run := m3b10aDeploy(t, r, mode, flags...)
				said := run.stderr
				if strings.HasPrefix(mode, "a terminal") {
					said = run.atRead
				}
				if !strings.HasPrefix(said, notice) {
					t.Errorf("%s said first\n%q\nwant it to begin with the registry's notice\n%q", mode, printable(said), printable(notice))
				}
			})
		}
		for _, mode := range []string{"a terminal that would consent", "a terminal that would decline"} {
			t.Run("a record with no reader route"+suffix+"; "+mode, func(t *testing.T) {
				r := newStorageRig(t, func(m *config.InstanceMetadata) { setTestRoutes(t, "", m, testRoutes{Reader: config.RouteNone}) })
				run := m3b10aDeploy(t, r, mode, flags...)
				meta, err := r.dir.LoadInstanceMetadata(writeName)
				if err != nil {
					stepFailed(t, "dir.LoadInstanceMetadata", err)
				}
				summaryEnd := fmt.Sprintf(msgNoReaderRoute, writeName) + "\n" + keyholderCostQuestion(writeName, keyholderCost(meta, floorFull(meta))) + "\nDeploy it? [y/N]: "
				if !strings.HasPrefix(run.atRead, "cost, against the cost limit") || !strings.HasSuffix(run.atRead, summaryEnd) {
					t.Errorf("%s said at the first read\n%q\nwant the summary, ending\n%q", mode, printable(run.atRead), printable(summaryEnd))
				}
			})
		}
	}
}

// Fix round 9, P4 (the dimension sweep): storage deploy's plan reads the
// bucket grant (readBucketGrant) on each record its order depends on, in
// each of m3b10aDeployModes, without and with --grant-bucket, on
// newStorageRig's "atlas": its bucket recorded with CreatedAt; no keyring
// here; a record naming no image registry; its reader on the certificate
// route (granted, its store opened through useCertificateSeams); and its
// writer on the certificate route. A first deploy without --grant-bucket
// opens the bucket IAM 0 times and is not refused; with --grant-bucket a
// provider without bucket IAM blocks its plan, printed under --plan and
// refused in msgBucketGrantIncapable's words otherwise, and a bucket IAM
// that does not open refuses it in that error's words. On a recorded
// bucket a provider without bucket IAM, opened once, does not refuse the
// deploy without --grant-bucket and blocks it with; a bucket IAM that does
// not open, a bucket its labels do not prove the instance's and a policy
// that does not read each refuse it in their words, opening the bucket IAM
// once, the policy's refusal naming the identity it read as (the reader,
// and under --yes the writer); a grant that reads unknown with
// --grant-bucket is no block since ADR 0024 M3b.11 (E7): the plan states it
// and the writer's grant writes it, opening the bucket IAM once more, and
// on the summary path (no reader route) it is asked and written after the
// cost question's answer. With neither a terminal nor an answer the run is
// refused before its plan, and with --grant-bucket --yes is refused first,
// each a usage error. A refusal reads no answer and prints nothing but, on
// a record naming no registry, the registry's notice, which is all a
// refusal of the plan's grant read prints under --yes and in a terminal (a
// blocked plan's refusal prints nothing). With the writer on the
// certificate route every run is as on the Google-made-key route (ADR 0024
// M3b.11): the plan's Google reads are the reader's, and the writer's after
// consent.
func TestM3b10aStorageDeployReadsItsGrantInEveryRecord(t *testing.T) {
	errOpen := errors.New("the bucket IAM does not open")
	errPolicy := errors.New("the policy does not read")
	// policyUnread is a policy read's refusal in mode: the reader's, but
	// under --yes the writer's (ADR 0024 M3b.11).
	policyUnread := func(mode string) string {
		as := "reader"
		if mode == "--yes" {
			as = "writer"
		}
		return `read the IAM policy of gs://` + rigBucket + ` as instance "atlas"'s ` + as + `: ` + errPolicy.Error()
	}
	type want struct {
		err      string
		code     int
		opened   int
		blocked  string
		viaBlock bool
	}
	ok := func(opened int) want { return want{opened: opened} }
	refused := func(msg string) want { return want{err: msg, code: 1, opened: 1} }
	type row struct {
		name    string
		gb      bool
		first   bool
		prepare func(r *storageRig)
		want    func(mode string) want
	}
	blockedOr := func(mode string) want {
		if mode == "--plan" {
			return want{opened: 1, blocked: msgBucketGrantIncapable}
		}
		w := refused(msgBucketGrantIncapable)
		w.viaBlock = true
		return w
	}
	rows := []row{
		{"a first deploy", false, true, nil, func(string) want { return ok(0) }},
		{"a first deploy; no bucket IAM", true, true, func(r *storageRig) { r.bg.openErr = storage.ErrNoBucketGrants }, blockedOr},
		{"a first deploy; a bucket IAM that does not open", true, true, func(r *storageRig) { r.bg.openErr = errOpen },
			func(string) want { return refused(errOpen.Error()) }},
		{"a recorded bucket; no bucket IAM", false, false, func(r *storageRig) { r.bg.openErr = storage.ErrNoBucketGrants },
			func(string) want { return ok(1) }},
		{"a recorded bucket; no bucket IAM", true, false, func(r *storageRig) { r.bg.openErr = storage.ErrNoBucketGrants }, blockedOr},
		{"a recorded bucket; a bucket IAM that does not open", false, false, func(r *storageRig) { r.bg.openErr = errOpen },
			func(string) want { return refused(errOpen.Error()) }},
		{"a recorded bucket; a bucket IAM that does not open", true, false, func(r *storageRig) { r.bg.openErr = errOpen },
			func(string) want { return refused(errOpen.Error()) }},
		{"a recorded bucket its labels do not prove", false, false, func(r *storageRig) { r.bg.stateErr = storage.ErrBucketUnproven },
			func(string) want { return refused(storage.ErrBucketUnproven.Error()) }},
		{"a recorded bucket its labels do not prove", true, false, func(r *storageRig) { r.bg.stateErr = storage.ErrBucketUnproven },
			func(string) want { return refused(storage.ErrBucketUnproven.Error()) }},
		{"a recorded bucket whose policy does not read", false, false, func(r *storageRig) { r.bg.stateErr = errPolicy },
			func(mode string) want { return refused(policyUnread(mode)) }},
		{"a recorded bucket whose policy does not read", true, false, func(r *storageRig) { r.bg.stateErr = errPolicy },
			func(mode string) want { return refused(policyUnread(mode)) }},
		{"a recorded bucket whose grant reads unknown", true, false, func(r *storageRig) {
			r.bg.state, r.bg.shared = datasphere.GrantUnknown, datasphere.GrantUnknown
		}, func(mode string) want {
			// No block (E7): the plan's read, and, once consented, the
			// writer's grant.
			if mode == "--confirm" || mode == "a terminal that would consent" {
				return ok(2)
			}
			return ok(1)
		}},
	}
	type cell struct {
		name     string
		edit     func(t *testing.T, m *config.InstanceMetadata)
		after    func(t *testing.T, r *storageRig)
		recorded bool
		notice   bool
	}
	cells := []cell{
		{name: "a bucket recorded with CreatedAt", recorded: true, edit: func(_ *testing.T, m *config.InstanceMetadata) {
			if m.Storage != nil {
				m.Storage.CreatedAt = time.Now().UTC().Truncate(time.Second)
			}
		}},
		{name: "no keyring here", after: func(t *testing.T, r *storageRig) {
			if err := os.Remove(r.dir.InstanceKeyringPath(writeName)); err != nil {
				stepFailed(t, "os.Remove", err)
			}
		}},
		{name: "a record naming no registry", notice: true, edit: func(_ *testing.T, m *config.InstanceMetadata) { m.Registry = nil }},
		// The certificate route's records name the drawn node account, so
		// the ensure's answer grants its pull to it (ADR 0024 M3b.14).
		{name: "a reader on the certificate route", after: func(t *testing.T, r *storageRig) {
			useCertificateSeams(t, kubetest.NewFederation(t))
			m3b10cRecordEdit(t, r.dir, writeName, func(m *config.InstanceMetadata) {
				setTestRoutes(t, r.dir, m, testRoutes{Reader: config.RouteCertificate, Granted: true})
			})
			grantsPullOf(t, r.fp, r.dir, writeName)
		}},
		{name: "a writer on the certificate route", after: func(t *testing.T, r *storageRig) {
			useCertificateSeams(t, kubetest.NewFederation(t))
			m3b10cRecordEdit(t, r.dir, writeName, func(m *config.InstanceMetadata) {
				setTestRoutes(t, r.dir, m, testRoutes{Writer: config.RouteCertificate})
			})
			grantsPullOf(t, r.fp, r.dir, writeName)
		}},
	}
	// The summary path (no reader route, install's record), in a terminal
	// whose answers are handed one line per read: a recorded bucket whose
	// grant reads unknown, with --grant-bucket, is no block since ADR 0024
	// M3b.11 (E7): after the cost question's yes the writer reads the
	// policy, with the terminal's yes, asks the grant's own question, and
	// writes the policy once.
	t.Run("a recorded bucket whose grant reads unknown; --grant-bucket; the summary path", func(t *testing.T) {
		r := newStorageRig(t, func(m *config.InstanceMetadata) { setTestRoutes(t, "", m, testRoutes{Reader: config.RouteNone}) })
		r.bg.state, r.bg.shared = datasphere.GrantUnknown, datasphere.GrantUnknown
		run := m3b10aDeploy(t, r, m3b10aDeployLines, "--grant-bucket")
		if run.err != nil {
			t.Fatalf("the summary path = %s; want it through", m3b9dSaid(run.err))
		}
		if _, _, sets := r.bg.counts(); sets != 1 || run.read != len("y\ny\n") {
			t.Errorf("the summary path wrote the policy %d times and read %d bytes of answers; want once, after the cost's and the grant's answers", sets, run.read)
		}
		for _, src := range r.bg.sources {
			if src.Kind != sourceWriter || src.Consent != devicekey.ConsentAnswered {
				t.Errorf("the summary path opened the bucket IAM as %v; want the writer, with the terminal's yes, alone", r.bg.sources)
				break
			}
		}
	})
	for _, c := range cells {
		for _, row := range rows {
			if c.recorded && row.first {
				continue
			}
			for _, mode := range m3b10aDeployModes {
				name := row.name
				var flags []string
				if row.gb {
					name, flags = name+"; --grant-bucket", []string{"--grant-bucket"}
				}
				t.Run(name+"; "+c.name+"; "+mode, func(t *testing.T) {
					r := newStorageRig(t, func(m *config.InstanceMetadata) {
						if row.first {
							m.Storage = nil
						}
						if c.edit != nil {
							c.edit(t, m)
						}
					})
					if row.first {
						delete(r.accounts, dsdeploy.DefaultName)
						r.mintsBucket(nil)
					}
					if c.after != nil {
						c.after(t, r)
					}
					if row.prepare != nil {
						row.prepare(r)
					}
					meta, err := r.dir.LoadInstanceMetadata(writeName)
					if err != nil {
						stepFailed(t, "dir.LoadInstanceMetadata", err)
					}
					w := row.want(mode)
					switch {
					case strings.HasPrefix(mode, "neither") && row.gb:
						w = want{err: msgGrantBucketTerminal, code: 2}
					case mode == "--yes" && row.gb:
						w = want{err: fmt.Sprintf(msgGrantBucketYes, writeName, writeName), code: 2}
					case strings.HasPrefix(mode, "neither"):
						w = want{err: keyholderCostUsage(keyholderCost(meta, floorFull(meta))).Error(), code: 2}
					}
					run := m3b10aDeploy(t, r, mode, flags...)
					switch {
					case w.err == "" && run.err != nil:
						t.Errorf("%s = %s; want it through", name, m3b9dSaid(run.err))
					case w.err != "" && (run.err == nil || run.err.Error() != w.err || exitCodeOf(run.err) != w.code):
						t.Errorf("%s = %s (exit %d); want %q, exit %d", name, m3b9dSaid(run.err), exitCodeOf(run.err), printable(w.err), w.code)
					}
					said := ""
					if c.notice && w.code == 1 && !w.viaBlock && (mode == "--yes" || strings.HasPrefix(mode, "a terminal")) {
						said = terminalText(fmt.Sprintf(msgRegistryToCreate, writeName, registryTarget(meta))) + "\n"
					}
					if w.err != "" && (run.stdout != "" || run.stderr != said || run.read != 0) {
						t.Errorf("%s printed %q and %q and read %d bytes of the answers; want %q on stderr alone", name, printable(run.stdout),
							printable(run.stderr), run.read, printable(said))
					}
					if run.opened != w.opened && w.code != 2 {
						t.Errorf("%s opened the bucket IAM %d times; want %d", name, run.opened, w.opened)
					}
					if w.blocked != "" {
						b := decodedBound(t, printedDocument(t, []byte(run.stdout)))
						if len(b.Blocked) != 1 || b.Blocked[0].Message != w.blocked {
							t.Errorf("%s blocked %+v; want %q alone", name, b.Blocked, w.blocked)
						}
					}
				})
			}
		}
	}
}

// m3b10aSaidAtReads hands r's bytes one line per read and records what was
// said on stderr (said) at the start of each read.
type m3b10aSaidAtReads struct {
	r    io.Reader
	said *bytes.Buffer
	at   []string
}

func (s *m3b10aSaidAtReads) Read(p []byte) (int, error) {
	s.at = append(s.at, s.said.String())
	n := 0
	for n < len(p) {
		m, err := s.r.Read(p[n : n+1])
		n += m
		if err != nil {
			if n > 0 {
				return n, nil
			}
			return 0, err
		}
		if m == 1 && p[n-1] == '\n' {
			break
		}
	}
	return n, nil
}

// Fix round 9, P4 (the dimension sweep, disclosures): in a terminal,
// --grant-bucket's question on newStorageRig's "atlas", its recorded bucket
// granting neither principal, is said word for word before its answer is
// read: at the second read stderr ends with it and "[y/N]: ", after the
// cost question's yes; answered no, nothing is minted, applied or set.
func TestM3b10aStorageDeployAsksItsGrantBeforeTheAnswer(t *testing.T) {
	r := newStorageRig(t, nil)
	r.bg.state, r.bg.shared = datasphere.GrantMissing, datasphere.GrantMissing
	env, _, errb := testEnvBoth(r.dir, output.ModeHuman)
	in := &m3b10aSaidAtReads{r: strings.NewReader("y\nn\n"), said: errb}
	env.In = in
	c := r.cmd(t, "--grant-bucket")
	c.interactive = func(*Env) bool { return true }
	if err := c.Run(t.Context(), env, []string{writeName}); err != nil {
		t.Fatalf("storage deploy: %s", m3b9dSaid(err))
	}
	question := "Grant roles/storage.objectAdmin and roles/storage.legacyBucketReader on gs://" + rigBucket + " to " + rigMember + "? [y/N]: "
	if len(in.at) < 2 || !strings.HasSuffix(in.at[1], "Deploy it? [y/N]: "+question) {
		t.Errorf("said %q at the reads of the answers; want the grant's question at the second", printable(strings.Join(in.at, " | ")))
	}
	r.wroteNothing(t)
}

// Fix round 9, P5 (review 9's r9-sd-gb-say-skip-S): on the summary path, a
// terminal on a record with no reader route, storage deploy --grant-bucket
// over an image another farcast version deployed is refused version_skew
// after the cost question's yes and the writer's plan, in the words the
// same run without --grant-bucket refuses in, naming --embedded: the
// grant's question is not asked, its answer is not read, and nothing is
// minted, ensured, pushed, built, applied or set. With --embedded the
// grant's question is asked after the writer, and the carried image is
// deployed and recorded.
func TestM3b10aStorageDeploySummaryPathRefusesAnotherVersionsImageUnderGrantBucket(t *testing.T) {
	run := func(t *testing.T, embedded bool, flags ...string) (*storageRig, *m3b8bLog, string, error) {
		t.Helper()
		r := newStorageRig(t, m3b8t1fOtherVersion("datasphered"))
		m3b8bNoReaderRoute(t, r.dir, writeName)
		log := &m3b8bLog{}
		env, _, errb := m3b8bAsk(t, r.dir, log, "y", "y")
		c := m3b8bStorage(t, r, log, flags...)
		c.deployer.embedded = embedded
		err := c.Run(t.Context(), env, []string{writeName})
		return r, log, errb.String(), err
	}
	t.Run("--grant-bucket without --embedded", func(t *testing.T) {
		_, _, _, without := run(t, false)
		if kindOf(without) != kindVersionSkew {
			t.Fatalf("storage deploy on the summary path over another version's image = %s (kind %s); want version_skew", m3b9dSaid(without), kindOf(without))
		}
		r, log, said, err := run(t, false, "--grant-bucket")
		if kindOf(err) != kindVersionSkew || err.Error() != without.Error() ||
			!strings.HasPrefix(err.Error(), "datasphered runs ") || !strings.Contains(err.Error(), "Pass --embedded to replace it.") {
			t.Fatalf("storage deploy --grant-bucket on the summary path over another version's image = %s (kind %s); want version_skew in the words without --grant-bucket, %s",
				m3b9dSaid(err), kindOf(err), m3b9dSaid(without))
		}
		if got := log.Events(); !slices.Equal(got, []string{"asked", m3b8bWriter}) {
			t.Errorf("storage deploy --grant-bucket reached %q; want the cost asked, then the writer, and nothing asked after it", got)
		}
		if strings.Contains(said, "Grant roles/storage.objectAdmin") {
			t.Errorf("the grant's question was asked before the refusal:\n%s", printable(said))
		}
		r.wroteNothing(t)
	})
	t.Run("--grant-bucket with --embedded", func(t *testing.T) {
		r, log, said, err := run(t, true, "--grant-bucket")
		if err != nil {
			t.Fatalf("storage deploy --grant-bucket --embedded on the summary path: %s", m3b9dSaid(err))
		}
		if got := log.Events(); !slices.Equal(got, []string{"asked", m3b8bWriter, "asked"}) {
			t.Errorf("storage deploy --grant-bucket --embedded reached %q; want the cost asked, the writer, then the grant asked", got)
		}
		if !strings.Contains(said, "Grant roles/storage.objectAdmin") {
			t.Errorf("the grant's question was not asked:\n%s", printable(said))
		}
		after, err := r.dir.LoadInstanceMetadata(writeName)
		if err != nil {
			stepFailed(t, "dir.LoadInstanceMetadata", err)
		}
		if img := after.SystemImages["datasphered"]; len(r.fb.embedded) != 1 || img.Origin != config.OriginEmbedded || img.Farcast != testVersion || len(r.fc.applied) != 2 {
			t.Errorf("--embedded pushed %d, applied %d and recorded %+v; want the carried image deployed", len(r.fb.embedded), len(r.fc.applied), img)
		}
	})
}
