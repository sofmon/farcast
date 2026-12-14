package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/storage"
	"github.com/sofmon/farcast/planck"
)

// ADR 0024 M3b.9, decision 1 and decision 8's split: the role sources a
// planck provider is opened as, their eager refusals, their lazy
// resolution in the real opener, and the call sites that hand the opener
// the plan's source or the writer's. No failure message here quotes a path,
// an email, a key or a drawn ID: what a command said is shown through
// printable.

// The certificate route's two Google refusals, in full, for "atlas": a
// plan's reads and, since ADR 0024 M3b.10, storage's reads.
const (
	m3b9aPlanFromM3b11        = `instance "atlas"'s Google API reads in a plan on the certificate route are made as the reader from M3b.11; the installer's key was not read`
	m3b9aStorageReadFromM3b11 = `instance "atlas"'s Google API reads of storage on the certificate route are made as the reader from M3b.11; the installer's key was not read`
)

// m3b9aInstallerKey writes a service-account key of Google's shape, with
// an email GenerateAccessTokenPath's shape admits, into dir's credentials.yaml
// for "atlas", as an install on the Google-made-key route records it.
func m3b9aInstallerKey(t *testing.T, dir config.Dir) {
	t.Helper()
	b, err := installKeyJSON()
	if err != nil {
		t.Fatal("the test key could not be made")
	}
	if err := dir.SaveInstanceCredentials("atlas", &config.InstanceCredentials{Provider: "gke", ServiceAccountKey: string(b)}); err != nil {
		t.Fatal("credentials.yaml could not be saved")
	}
}

// m3b9aRecord is googleRouteRecord's "atlas", with the writer on writer's
// route, and its record as loaded.
func m3b9aRecord(t *testing.T, writer config.Route) (config.Dir, *config.InstanceMetadata) {
	t.Helper()
	dir := googleRouteRecord(t, writer)
	meta, err := dir.LoadInstanceMetadata("atlas")
	if err != nil {
		t.Fatal("the record could not be loaded")
	}
	return dir, meta
}

// m3b9aRefused fails t unless err is want, kind credential_missing.
func m3b9aRefused(t *testing.T, what string, err error, want string) {
	t.Helper()
	switch {
	case err == nil:
		t.Errorf("%s was not refused", what)
	case err.Error() != want:
		t.Errorf("%s refused in other words\n got %q\nwant %q", what, printable(err.Error()), printable(want))
	case !errors.Is(err, errCredentialMissing) || kindOf(classified(err)) != kindCredentialMissing:
		t.Errorf("%s refused with kind %s; want %s", what, kindOf(classified(err)), kindCredentialMissing)
	}
}

// The plan's role source (sourcePlan) is refused where loadGoogleKey,
// which M3b.10 removed, refused the plan's Google reads, and in its order:
// on the certificate route in the M3b.11 words of a plan's reads, on every
// other route but the Google-made-key route in googleAPIRefused's words,
// each before credentials.yaml is read; and on the Google-made-key route a
// key that is missing, blank or does not parse, in loadInstallerKey's
// words. A key that loads gives a source of the plan's kind with no
// consent.
func TestPlanSourceRefusesWhereLoadGoogleKeyRefused(t *testing.T) {
	t.Run("the certificate route", func(t *testing.T) {
		dir, meta := m3b9aRecord(t, config.RouteCertificate)
		reads := observeConfigReads(t)
		_, err := planSource(dir, meta)
		m3b9aRefused(t, "planSource on the certificate route", err, m3b9aPlanFromM3b11)
		if slices.Contains(reads(), installerKeyPath(dir, "atlas")) {
			t.Error("planSource read credentials.yaml on the certificate route")
		}
	})
	for _, w := range otherWriterRoutes() {
		t.Run(w.String(), func(t *testing.T) {
			dir, meta := m3b9aRecord(t, w.route)
			reads := observeConfigReads(t)
			_, err := planSource(dir, meta)
			m3b9aRefused(t, "planSource with "+w.String(), err, w.refusalOf("atlas"))
			if slices.Contains(reads(), installerKeyPath(dir, "atlas")) {
				t.Errorf("planSource read credentials.yaml with %s", w)
			}
		})
	}
	// A key that does not parse is refused by its fault and position,
	// which config names; the test holds the lead and the kind.
	const unparsable = `instance "atlas"'s credentials.yaml does not parse (`
	for _, row := range []struct {
		name  string
		write func(t *testing.T, dir config.Dir)
		want  string
	}{
		{"a blank key", func(t *testing.T, dir config.Dir) { installedBlank(t, dir, "atlas", "") }, fmt.Sprintf(msgInstallerKeyNone, "atlas")},
		{"no key", func(t *testing.T, dir config.Dir) {
			if err := os.Remove(installerKeyPath(dir, "atlas")); err != nil {
				t.Fatal("credentials.yaml could not be removed")
			}
		}, fmt.Sprintf(msgInstallerKeyMissing, "atlas", "atlas")},
		{"a key that does not parse", func(t *testing.T, dir config.Dir) {
			if err := os.WriteFile(installerKeyPath(dir, "atlas"), []byte("provider: gke\nservice_account_key: [\n"), 0o600); err != nil {
				t.Fatal("credentials.yaml could not be written")
			}
		}, unparsable},
	} {
		t.Run("the Google-made-key route, "+row.name, func(t *testing.T) {
			dir, meta := m3b9aRecord(t, config.RouteGoogleMadeKey)
			row.write(t, dir)
			_, err := planSource(dir, meta)
			if row.want == unparsable && err != nil && strings.HasPrefix(err.Error(), unparsable) {
				m3b9aRefused(t, "planSource with "+row.name, err, err.Error())
				return
			}
			m3b9aRefused(t, "planSource with "+row.name, err, row.want)
		})
	}
	t.Run("the Google-made-key route, a key", func(t *testing.T) {
		dir, meta := m3b9aRecord(t, config.RouteGoogleMadeKey)
		src, err := planSource(dir, meta)
		if err != nil {
			t.Fatalf("planSource on the Google-made-key route: %s", printable(err.Error()))
		}
		if src.Kind() != sourcePlan || src.Consent().Given() {
			t.Errorf("planSource gave a source of kind %s, consent given %t; want the plan's, with none", src.Kind(), src.Consent().Given())
		}
	})
}

// The writer's role source (sourceWriter) refuses, from the record alone,
// a writer route whose Google calls farcast does not make, in
// googleAPIRefused's words; on the Google-made-key route and the
// certificate route it is built with the consent given, and nothing is read
// or opened: neither credentials.yaml nor the identity store, which only
// its resolution opens.
func TestWriterSourceGatesTheRouteAlone(t *testing.T) {
	for _, route := range []config.Route{config.RouteGoogleMadeKey, config.RouteCertificate} {
		t.Run(string(route), func(t *testing.T) {
			dir, meta := m3b9aRecord(t, route)
			log := useCertificateSeams(t, kubetest.NewFederation(t))
			reads := observeConfigReads(t)
			src, err := writerSource(dir, meta, writerConsent(consentConfirm, true))
			if err != nil {
				t.Fatalf("writerSource on %s: %s", route, printable(err.Error()))
			}
			if src.Kind() != sourceWriter || src.Consent().Kind() != devicekey.ConsentConfirmed {
				t.Errorf("writerSource gave a source of kind %s, consent %d; want the writer's, with --confirm's", src.Kind(), src.Consent().Kind())
			}
			if got := reads(); len(got) != 0 {
				t.Errorf("writerSource read %d files", len(got))
			}
			if calls := log.Calls(); len(calls) != 0 {
				t.Errorf("writerSource opened the identity store: %v", calls)
			}
		})
	}
	for _, w := range otherWriterRoutes() {
		t.Run(w.String(), func(t *testing.T) {
			dir, meta := m3b9aRecord(t, w.route)
			reads := observeConfigReads(t)
			_, err := writerSource(dir, meta, writerConsent(consentYes, true))
			m3b9aRefused(t, "writerSource with "+w.String(), err, w.refusalOf("atlas"))
			if slices.Contains(reads(), installerKeyPath(dir, "atlas")) {
				t.Errorf("writerSource read credentials.yaml with %s", w)
			}
		})
	}
}

// Decision 8's split, per route: a plan's Google reads (googlePlanRefused)
// and, since ADR 0024 M3b.10, storage's reads (googleAPIRefused) are both
// refused on the certificate route, each in its own words, which
// storage.ErrCertificateRoute repeats for the second; the writer's Google
// calls (googleWriterRefused) pass it. Every other route but the
// Google-made-key route is refused by all three in googleAPIRefused's
// words, and the Google-made-key route by none.
func TestTheCertificateRoutesGoogleRefusalsSplit(t *testing.T) {
	_, cert := m3b9aRecord(t, config.RouteCertificate)
	m3b9aRefused(t, "googlePlanRefused on the certificate route", googlePlanRefused("atlas", cert), m3b9aPlanFromM3b11)
	m3b9aRefused(t, "googleAPIRefused on the certificate route", googleAPIRefused("atlas", cert), m3b9aStorageReadFromM3b11)
	if err := googleWriterRefused("atlas", cert); err != nil {
		t.Errorf("googleWriterRefused refused the certificate route: %s", printable(err.Error()))
	}
	if got := `instance "atlas"'s ` + storage.ErrCertificateRoute.Error(); got != m3b9aStorageReadFromM3b11 {
		t.Errorf("storage.ErrCertificateRoute is not googleAPIRefused's words\n got %q\nwant %q", got, m3b9aStorageReadFromM3b11)
	}
	_, made := m3b9aRecord(t, config.RouteGoogleMadeKey)
	for name, refused := range map[string]func(string, *config.InstanceMetadata) error{
		"googlePlanRefused": googlePlanRefused, "googleAPIRefused": googleAPIRefused, "googleWriterRefused": googleWriterRefused,
	} {
		if err := refused("atlas", made); err != nil {
			t.Errorf("%s refused the Google-made-key route: %s", name, printable(err.Error()))
		}
		for _, w := range otherWriterRoutes() {
			_, meta := m3b9aRecord(t, w.route)
			m3b9aRefused(t, name+" with "+w.String(), refused("atlas", meta), w.refusalOf("atlas"))
		}
	}
}

// The role sources resolve, in the real opener only, into the token source
// planck is handed (ADR 0024 M3b.9): on the Google-made-key route a key's,
// not federated, for Artifact Registry's scopes (N9). The plan's re-reads
// credentials.yaml, carrying nothing from its eager check, and never goes
// through the writer's open, so installerKeyRead does not see it; the
// writer's opens the writer through openRole, which installerKeyRead sees
// once, with the source's consent, and which refuses a zero consent. A key
// that is not a service-account key is refused at the resolution,
// credential_missing, quoting nothing of the file.
func TestRoleSourcesResolveOnTheGoogleMadeKeyRoute(t *testing.T) {
	var mu sync.Mutex
	var seen []clusterRef
	prev := installerKeyRead
	installerKeyRead = func(r clusterRef) {
		mu.Lock()
		defer mu.Unlock()
		seen = append(seen, r)
	}
	t.Cleanup(func() { installerKeyRead = prev })
	takeSeen := func() []clusterRef {
		mu.Lock()
		defer mu.Unlock()
		s := seen
		seen = nil
		return s
	}
	keyTokens := func(t *testing.T, what string, rt *kube.RoleTokens, err error) {
		t.Helper()
		switch {
		case err != nil:
			t.Errorf("%s did not resolve: %s", what, printable(err.Error()))
		case rt == nil || rt.Federated() || rt.Role() != "" || rt.Scopes() != kube.ScopesRegistry:
			t.Errorf("%s resolved to %v; want a key's token source for Artifact Registry's scopes", what, rt)
		}
	}

	dir, meta := m3b9aRecord(t, config.RouteGoogleMadeKey)
	m3b9aInstallerKey(t, dir)
	plan, err := planSource(dir, meta)
	if err != nil {
		t.Fatalf("planSource: %s", printable(err.Error()))
	}
	rt, err := plan.tokens()
	keyTokens(t, "the plan's source", rt, err)
	if got := takeSeen(); len(got) != 0 {
		t.Errorf("the plan's source opened the writer's key %d times; want none", len(got))
	}

	writer, err := writerSource(dir, meta, writerConsent(consentAsk, true))
	if err != nil {
		t.Fatalf("writerSource: %s", printable(err.Error()))
	}
	rt, err = writer.tokens()
	keyTokens(t, "the writer's source", rt, err)
	if got := takeSeen(); len(got) != 1 || got[0].Identity != kube.Writer || got[0].Consent.Kind() != devicekey.ConsentAnswered {
		t.Errorf("the writer's source opened the writer's key %d times; want once, as the writer, with the terminal's yes", len(got))
	}

	_, err = (roleSource{p: &roleSourceData{dir: dir, meta: meta, kind: sourceWriter, scopes: kube.ScopesRegistry}}).tokens()
	if !errors.Is(err, devicekey.ErrNoConsent) || kindOf(classified(err)) != kindInternal {
		t.Errorf("a writer's source with no consent resolved to %v; want openRole's refusal, internal", m3b9dSaid(err))
	}
	if got := takeSeen(); len(got) != 0 {
		t.Errorf("a writer's source with no consent opened the writer's key %d times", len(got))
	}

	// Nothing of the key is carried: the plan's source built over a key
	// that is then blanked is refused when it resolves, in
	// loadInstallerKey's words.
	installedBlank(t, dir, "atlas", "")
	_, err = plan.tokens()
	m3b9aRefused(t, "the plan's source over a key blanked after its check", err, fmt.Sprintf(msgInstallerKeyNone, "atlas"))

	if err := dir.SaveInstanceCredentials("atlas", &config.InstanceCredentials{Provider: "gke", ServiceAccountKey: standInKey}); err != nil {
		t.Fatal("credentials.yaml could not be saved")
	}
	for _, src := range []roleSource{plan, writer} {
		_, err := src.tokens()
		if err == nil || !errors.Is(err, errCredentialMissing) || strings.Contains(err.Error(), "service_account") {
			t.Errorf("the %s source over a key that is not a service account's resolved to %v; want a refusal, credential_missing, quoting none of it", src.Kind(), m3b9dSaid(err))
		}
	}
}

// On the certificate route the writer's role source resolves into the
// federated writer (ADR 0024 M3b.9): its store opened for a write and its
// keys with the source's consent, impersonating for Artifact Registry's
// scopes alone, and nothing is sent while it is built, nor credentials.yaml
// read.
func TestTheWriterSourceOnTheCertificateRouteIsTheFederatedWriter(t *testing.T) {
	dir, meta := m3b9aRecord(t, config.RouteCertificate)
	fake := kubetest.NewFederation(t)
	log := useCertificateSeams(t, fake)
	reads := observeConfigReads(t)
	src, err := writerSource(dir, meta, writerConsent(consentYes, true))
	if err != nil {
		t.Fatalf("writerSource: %s", printable(err.Error()))
	}
	rt, err := src.tokens()
	switch {
	case err != nil:
		t.Fatalf("the writer's source did not resolve: %s", printable(err.Error()))
	case rt == nil || !rt.Federated() || rt.Role() != kube.Writer || rt.Scopes() != kube.ScopesRegistry:
		t.Errorf("the writer's source resolved to %v; want the federated writer for Artifact Registry's scopes", rt)
	}
	want := []identityCall{
		{Op: "Open", Role: kube.Writer, Purpose: purposeWrite},
		{Op: "OpenForWrite", Role: kube.Writer, Purpose: purposeWrite, Consent: devicekey.ConsentYes},
	}
	if got := log.Calls(); !slices.Equal(got, want) {
		t.Errorf("the identity store saw %v; want %v", got, want)
	}
	if got := fake.Requests(); len(got) != 0 {
		t.Errorf("resolving the writer's source sent %d requests to the federation", len(got))
	}
	if slices.Contains(reads(), installerKeyPath(dir, "atlas")) {
		t.Error("the writer's source read credentials.yaml on the certificate route")
	}
}

// defaultProviderOpener hands planck a token source and never a key (S8d):
// the instance's project and region, Tokens the role source resolved, no
// Credentials and no Ambient. A source refused at its resolution never
// reaches planck.Open.
func TestDefaultProviderOpenerHandsPlanckTokens(t *testing.T) {
	var mu sync.Mutex
	var configs []planck.Config
	name := fmt.Sprintf("fake-%s-%d", strings.ReplaceAll(t.Name(), "/", "-"), providerSeq.Add(1))
	planck.Register(name, func(cfg planck.Config) (planck.Provider, error) {
		mu.Lock()
		defer mu.Unlock()
		configs = append(configs, cfg)
		return &fakeProvider{}, nil
	})
	opened := func() []planck.Config {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(configs)
	}

	dir, meta := m3b9aRecord(t, config.RouteGoogleMadeKey)
	m3b9aInstallerKey(t, dir)
	meta.Provider = name
	plan, err := planSource(dir, meta)
	if err != nil {
		t.Fatalf("planSource: %s", printable(err.Error()))
	}
	writer, err := writerSource(dir, meta, writerConsent(consentConfirm, true))
	if err != nil {
		t.Fatalf("writerSource: %s", printable(err.Error()))
	}
	for i, src := range []roleSource{plan, writer} {
		if _, err := defaultProviderOpener(meta, src); err != nil {
			t.Fatalf("defaultProviderOpener with the %s source: %s", src.Kind(), printable(err.Error()))
		}
		got := opened()
		if len(got) != i+1 {
			t.Fatalf("planck.Open was called %d times; want %d", len(got), i+1)
		}
		cfg := got[i]
		rt, ok := cfg.Tokens.(*kube.RoleTokens)
		switch {
		case len(cfg.Credentials) != 0 || cfg.Ambient:
			t.Errorf("the %s source opened planck with a key (%d bytes) or ambient (%t)", src.Kind(), len(cfg.Credentials), cfg.Ambient)
		case !ok || rt == nil || rt.Scopes() != kube.ScopesRegistry:
			t.Errorf("the %s source opened planck with %v; want its role tokens for Artifact Registry's scopes", src.Kind(), cfg.Tokens)
		case cfg.Project != meta.Project || cfg.Location != meta.Region:
			t.Errorf("the %s source opened planck in another project or location", src.Kind())
		}
	}

	installedBlank(t, dir, "atlas", "")
	_, err = defaultProviderOpener(meta, plan)
	m3b9aRefused(t, "defaultProviderOpener over a blank key", err, fmt.Sprintf(msgInstallerKeyNone, "atlas"))
	if got := opened(); len(got) != 2 {
		t.Errorf("a source refused at its resolution reached planck.Open (%d opens)", len(got))
	}
}

// A role source prints its kind alone, under every verb and slog: no path
// of the record's directory, nothing of the record. A print that consults
// none of its methods (%p, and a role source that is an unexported field of
// a struct printed with %v or %+v) shows an address (ADR 0024 M3b.9 fix
// round 1, K-3): neither the directory nor any element of its path longer
// than three characters, nor the record's project.
func TestARoleSourcePrintsItsKindAlone(t *testing.T) {
	dir, meta := m3b9aRecord(t, config.RouteGoogleMadeKey)
	src, err := planSource(dir, meta)
	if err != nil {
		t.Fatalf("planSource: %s", printable(err.Error()))
	}
	var logged bytes.Buffer
	slog.New(slog.NewJSONHandler(&logged, nil)).Info("opened", "source", src)
	printed := []string{fmt.Sprint(src), fmt.Sprintln(src), src.String(), logged.String()}
	// The verbs come from a list, so vet does not judge them: %d is one a
	// String method does not answer for, and %p one fmt answers before it
	// consults any method.
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%d"} {
		printed = append(printed, fmt.Sprintf(verb, src))
	}
	for _, got := range printed {
		if !strings.Contains(got, "role source (plan)") || strings.Contains(got, string(dir)) || strings.Contains(got, meta.Project) {
			t.Errorf("a role source printed %q", printable(got))
		}
	}
	// A storage read's source (ADR 0024 M3b.10) prints its own kind alone.
	read, err := storageReadSource(dir, meta)
	if err != nil {
		t.Fatalf("storageReadSource: %s", printable(err.Error()))
	}
	for _, got := range []string{fmt.Sprint(read), fmt.Sprintf("%#v", read), read.String()} {
		if got != "role source (storage read)" {
			t.Errorf("a storage read's source printed %q", printable(got))
		}
	}
	type holder struct{ s roleSource }
	raw := map[string]string{}
	for _, verb := range []string{"%p"} {
		raw[verb] = fmt.Sprintf(verb, src)
	}
	for _, verb := range []string{"%v", "%+v"} {
		raw["a field, "+verb] = fmt.Sprintf(verb, holder{src})
	}
	for how, got := range raw {
		if strings.Contains(got, string(dir)) || strings.Contains(got, meta.Project) {
			t.Errorf("a role source printed with %s shows the record's directory or project: %q", how, printable(got))
		}
		for el := range strings.SplitSeq(string(dir), string(os.PathSeparator)) {
			if len(el) > 3 && strings.Contains(got, el) {
				t.Errorf("a role source printed with %s shows an element of the directory's path: %q", how, printable(got))
			}
		}
	}
}

// The zero role source names no identity, and no method of it panics: its
// kind and consent are zero, it prints as a source of no kind, and its
// resolution is refused, internal, naming no path (ADR 0024 M3b.9 fix
// round 1, K-3). The real opener refuses it before planck is opened: a
// provider registered for the test counts its opens, and sees none.
func TestTheZeroRoleSourceNamesNoIdentity(t *testing.T) {
	var src roleSource
	if src.Kind() != 0 || src.Consent().Given() || src.Consent().Kind() != 0 {
		t.Errorf("the zero role source is of kind %s, consent given %t", src.Kind(), src.Consent().Given())
	}
	if got := fmt.Sprint(src); got != "role source (none)" {
		t.Errorf("the zero role source prints %q", printable(got))
	}
	_, err := src.tokens()
	if err == nil || kindOf(classified(err)) != kindInternal || strings.Contains(err.Error(), string(os.PathSeparator)) {
		t.Errorf("the zero role source resolved to %s; want a refusal, internal, naming no path", m3b9dSaid(err))
	}
	// The storage resolver (ADR 0024 M3b.10) refuses it too, and so does a
	// kind that names no identity at its gate; the storage read's kind has
	// its own name.
	if ts, err := resolveStorageTokens(src); ts != nil || err == nil || kindOf(classified(err)) != kindInternal {
		t.Errorf("the storage resolver resolved the zero role source to %s; want a refusal, internal, and no token source", m3b9dSaid(err))
	}
	if err := roleSourceKind(0).refused("atlas", &config.InstanceMetadata{Name: "atlas"}); err == nil || kindOf(classified(err)) != kindInternal {
		t.Errorf("a kind that names no identity passed its gate: %s", m3b9dSaid(err))
	}
	if got := sourceStorageRead.String(); got != "storage read" {
		t.Errorf("the storage read's kind is named %q", got)
	}
	var opens atomic.Int64
	provider := fmt.Sprintf("m3b9a-zero-%d", providerSeq.Add(1))
	planck.Register(provider, func(planck.Config) (planck.Provider, error) {
		opens.Add(1)
		return nil, errors.New("test: planck was opened")
	})
	if _, err := defaultProviderOpener(&config.InstanceMetadata{Name: "atlas", Provider: provider}, src); err == nil || kindOf(classified(err)) != kindInternal || opens.Load() != 0 {
		t.Errorf("the real opener opened planck %d times for the zero role source: %s; want none, refused, internal", opens.Load(), m3b9dSaid(err))
	}
}

// m3b9aOpen is one provider open a recording opener saw: the role source's
// kind and its consent's.
type m3b9aOpen struct {
	kind    roleSourceKind
	consent devicekey.ConsentKind
}

func (o m3b9aOpen) String() string { return fmt.Sprintf("%s/%d", o.kind, o.consent) }

// m3b9aOpens wraps open to record each open's source.
type m3b9aOpens struct {
	mu   sync.Mutex
	seen []m3b9aOpen
}

func (l *m3b9aOpens) wrap(open providerOpener) providerOpener {
	return func(meta *config.InstanceMetadata, src roleSource) (planck.Provider, error) {
		l.mu.Lock()
		l.seen = append(l.seen, m3b9aOpen{src.Kind(), src.Consent().Kind()})
		l.mu.Unlock()
		return open(meta, src)
	}
}

func (l *m3b9aOpens) got() []m3b9aOpen {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.seen)
}

// The product's opener call sites hand it the plan's source at the plan's
// Google reads and the writer's, with the consent its writer opened with,
// at the registry ensure and its pushes (ADR 0024 M3b.9): connect's first
// deploy and redeploy under --confirm, --yes and a terminal's yes; kernel
// deploy on the summary path, whose writer was opened with the terminal's
// yes though its changes are refused in --yes's words; the push grant's
// read, the plan's alone; and toolchain's ensure, the writer's.
func TestOpenersAreHandedThePlanThenTheWriter(t *testing.T) {
	plan := m3b9aOpen{sourcePlan, 0}
	writer := func(k devicekey.ConsentKind) m3b9aOpen { return m3b9aOpen{sourceWriter, k} }
	for _, rig := range deployRigs() {
		for _, row := range []struct {
			name    string
			flags   []string
			confirm bool
			asked   bool
			want    []m3b9aOpen
		}{
			{"--confirm", nil, true, false, []m3b9aOpen{plan, writer(devicekey.ConsentConfirmed)}},
			{"--yes", []string{"--yes"}, false, false, []m3b9aOpen{plan, writer(devicekey.ConsentYes)}},
			{"a terminal's yes", nil, false, true, []m3b9aOpen{plan, writer(devicekey.ConsentAnswered)}},
		} {
			t.Run(rig.name+" "+row.name, func(t *testing.T) {
				r := rig.rig(t)
				flags := row.flags
				if row.confirm {
					flags = []string{"--confirm", r.plan(t).Digest}
				}
				if row.asked {
					setInteractive(t, true)
					r.in = func(*testing.T) io.Reader { return strings.NewReader("y\ny\ny\n") }
				}
				log := &m3b9aOpens{}
				r.configure = func(d *fatlineDeployer) { d.openProvider = log.wrap(d.openProvider) }
				if _, errb, err := r.run(t, output.ModeJSON, flags...); err != nil {
					t.Fatalf("%s %s: %s\n%s", rig.name, row.name, printable(err.Error()), printable(errb))
				}
				if got := log.got(); !slices.Equal(got, row.want) {
					t.Errorf("%s %s opened %v; want %v", rig.name, row.name, got, row.want)
				}
			})
		}
	}

	t.Run("kernel deploy on the summary path", func(t *testing.T) {
		r := newKernelRig(t, nil)
		m3b8bNoReaderRoute(t, r.dir, writeName)
		env, _, errb := m3b8bAsk(t, r.dir, &m3b8bLog{}, "y")
		c := m3b8bKernel(t, r, &m3b8bLog{})
		log := &m3b9aOpens{}
		c.deployer.openProvider = log.wrap(c.deployer.openProvider)
		if err := c.Run(t.Context(), env, []string{writeName}); err != nil {
			t.Fatalf("kernel deploy, answered y: %s\n%s", printable(err.Error()), printable(errb.String()))
		}
		if want := []m3b9aOpen{plan, writer(devicekey.ConsentAnswered)}; !slices.Equal(log.got(), want) {
			t.Errorf("kernel deploy on the summary path opened %v; want %v", log.got(), want)
		}
	})

	t.Run("the push grant's read", func(t *testing.T) {
		dir, meta := m3b9aRecord(t, config.RouteGoogleMadeKey)
		env, _ := testEnv(dir, output.ModeJSON)
		log := &m3b9aOpens{}
		open := log.wrap(func(*config.InstanceMetadata, roleSource) (planck.Provider, error) { return &fakeProvider{}, nil })
		if _, _, err := readPushGrant(context.Background(), env, meta, open, ""); err != nil {
			t.Fatalf("readPushGrant: %s", printable(err.Error()))
		}
		if want := []m3b9aOpen{plan}; !slices.Equal(log.got(), want) {
			t.Errorf("the push grant's read opened %v; want %v", log.got(), want)
		}
	})

	t.Run("toolchain", func(t *testing.T) {
		dir := config.Dir(t.TempDir())
		buildableInstance(t, dir, "p43")
		env, _ := testEnv(dir, output.ModeJSON)
		c := withFlags(t, toolchainCmd(&fakeMirror{}), "--builder", kanikoRef, "--yes")
		log := &m3b9aOpens{}
		c.openProvider = log.wrap(c.openProvider)
		if err := c.Run(t.Context(), env, []string{"p43"}); err != nil {
			t.Fatalf("toolchain: %s", printable(err.Error()))
		}
		if want := []m3b9aOpen{writer(devicekey.ConsentYes)}; !slices.Equal(log.got(), want) {
			t.Errorf("toolchain opened %v; want %v", log.got(), want)
		}
	})
}
