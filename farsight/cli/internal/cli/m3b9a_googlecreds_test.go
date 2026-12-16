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
	"github.com/sofmon/farcast/planck"
)

// ADR 0024 M3b.9, decision 1 and decision 8's split: the role sources a
// planck provider is opened as, their eager refusals, their lazy
// resolution in the real opener, and the call sites that hand the opener
// the plan's source or the writer's. No failure message here quotes a path,
// an email, a key or a drawn ID: what a command said is shown through
// printable.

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

// The plan's role source (sourcePlan) is the instance's reader since ADR
// 0024 M3b.11 (design D5), whatever the writer's route: on every writer
// route, with the reader on the certificate route granted the registry,
// planSource gives a source of the plan's kind, presenting the reader, with
// no consent, having opened the reader for a plan, never the writer, and
// read no credentials.yaml, which may be missing, blank or unparsable. A
// reader the record does not show granted the registry is refused in
// msgReaderResourceUngranted's words, and a reader on no route in
// openRole's, each credential_missing.
func TestPlanSourceIsTheReaderOnEveryWriterRoute(t *testing.T) {
	routes := []config.Route{config.RouteGoogleMadeKey, config.RouteCertificate}
	for _, w := range otherWriterRoutes() {
		routes = append(routes, w.route)
	}
	for _, route := range routes {
		t.Run(string(route), func(t *testing.T) {
			dir, meta := m3b9aRecord(t, route)
			log := useCertificateSeams(t, kubetest.NewFederation(t))
			installedBlank(t, dir, "atlas", "")
			reads := observeConfigReads(t)
			src, err := planSource(dir, meta)
			if err != nil {
				t.Fatalf("planSource with the writer on %s: %s", route, printable(err.Error()))
			}
			if src.Kind() != sourcePlan || src.Identity() != kube.Reader || src.Consent().Given() {
				t.Errorf("planSource gave a source of kind %s presenting %q, consent given %t; want the plan's, the reader's, with none",
					src.Kind(), src.Identity(), src.Consent().Given())
			}
			if slices.Contains(reads(), installerKeyPath(dir, "atlas")) {
				t.Errorf("planSource read credentials.yaml with the writer on %s", route)
			}
			for _, c := range log.Calls() {
				if c.Role != kube.Reader {
					t.Errorf("planSource opened the identity store as the %s", c.Role)
				}
			}
			if !slices.ContainsFunc(log.Calls(), func(c identityCall) bool { return c.Op == "OpenForRead" && c.Purpose == purposePlan }) {
				t.Errorf("planSource did not open the reader for a plan: %v", log.Calls())
			}
		})
	}
	t.Run("a reader not granted the registry", func(t *testing.T) {
		dir, meta := m3b9aRecord(t, config.RouteGoogleMadeKey)
		useCertificateSeams(t, kubetest.NewFederation(t))
		meta.Reader.Repository = ""
		_, err := planSource(dir, meta)
		m3b9aRefused(t, "planSource for a reader not granted the registry", err,
			fmt.Sprintf(msgReaderResourceUngranted, "atlas", registryPrefix(meta), grantRemedy(meta)))
	})
	t.Run("no reader route", func(t *testing.T) {
		dir, meta := m3b9aRecord(t, config.RouteGoogleMadeKey)
		meta.Identity.SetRoute(config.RoleReader, config.RouteNone)
		_, err := planSource(dir, meta)
		want := sentNothingUnsaid(refuse(errCredentialMissing, msgNoReaderIdentity, "atlas", "atlas"))
		m3b9aRefused(t, "planSource with no reader route", err, want.Error())
	})
}

// The writer's role source (sourceWriter) refuses, from the record alone,
// a writer route whose Google calls farcast does not make, in
// googleWriterRefused's words; on the Google-made-key route and the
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

// Decision 8's split, per route, since ADR 0024 M3b.11 (E6): the writer's
// Google calls (googleWriterRefused) pass the Google-made-key route and the
// certificate route, and refuse every other in its words for that route; a
// plan's Google reads are the reader's, and meet no writer route's gate.
func TestTheWritersGoogleGatePassesItsTwoRoutes(t *testing.T) {
	for _, route := range []config.Route{config.RouteGoogleMadeKey, config.RouteCertificate} {
		_, meta := m3b9aRecord(t, route)
		if err := googleWriterRefused("atlas", meta); err != nil {
			t.Errorf("googleWriterRefused refused the %s route: %s", route, printable(err.Error()))
		}
	}
	for _, w := range otherWriterRoutes() {
		_, meta := m3b9aRecord(t, w.route)
		m3b9aRefused(t, "googleWriterRefused with "+w.String(), googleWriterRefused("atlas", meta), w.refusalOf("atlas"))
	}
}

// The role sources resolve, in the real opener only, into the token source
// planck is handed (ADR 0024 M3b.9, M3b.11), for Artifact Registry's scopes
// (N9). With the writer on the Google-made-key route and the reader on the
// certificate route, the plan's is the federated reader's (M3b.11): it
// never goes through the writer's open, so installerKeyRead does not see
// it, and it resolves the same over a blanked installer's key. The
// writer's is a key's, not federated: it opens the writer through openRole,
// which installerKeyRead sees once, with the source's consent, and which
// refuses a zero consent. A key that is not a service-account key is
// refused at the writer's resolution, credential_missing, quoting nothing
// of the file.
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

	readerTokens := func(t *testing.T, what string, rt *kube.RoleTokens, err error) {
		t.Helper()
		switch {
		case err != nil:
			t.Errorf("%s did not resolve: %s", what, printable(err.Error()))
		case rt == nil || !rt.Federated() || rt.Role() != kube.Reader || rt.Scopes() != kube.ScopesRegistry:
			t.Errorf("%s resolved to %v; want the federated reader's token source for Artifact Registry's scopes", what, rt)
		}
	}

	dir, meta := m3b9aRecord(t, config.RouteGoogleMadeKey)
	m3b9aInstallerKey(t, dir)
	useCertificateSeams(t, kubetest.NewFederation(t))
	plan, err := planSource(dir, meta)
	if err != nil {
		t.Fatalf("planSource: %s", printable(err.Error()))
	}
	rt, err := plan.tokens()
	readerTokens(t, "the plan's source", rt, err)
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

	// The plan's source reads nothing of the installer's key: over a key
	// blanked after it was built it resolves as before, and the writer's is
	// refused in loadInstallerKey's words.
	installedBlank(t, dir, "atlas", "")
	rt, err = plan.tokens()
	readerTokens(t, "the plan's source over a blanked installer's key", rt, err)
	_, err = writer.tokens()
	m3b9aRefused(t, "the writer's source over a key blanked after its check", err, fmt.Sprintf(msgInstallerKeyNone, "atlas"))

	if err := dir.SaveInstanceCredentials("atlas", &config.InstanceCredentials{Provider: "gke", ServiceAccountKey: standInKey}); err != nil {
		t.Fatal("credentials.yaml could not be saved")
	}
	if _, err := writer.tokens(); err == nil || !errors.Is(err, errCredentialMissing) || strings.Contains(err.Error(), "service_account") {
		t.Errorf("the writer's source over a key that is not a service account's resolved to %v; want a refusal, credential_missing, quoting none of it", m3b9dSaid(err))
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
	useCertificateSeams(t, kubetest.NewFederation(t))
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
	_, err = defaultProviderOpener(meta, writer)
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
	useCertificateSeams(t, kubetest.NewFederation(t))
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
	// A storage read's source (ADR 0024 M3b.10) prints its own kind alone;
	// since M3b.11 it is the reader's, here on the certificate route.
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
// kind, consent and identity (ADR 0024 M3b.11) are zero, it prints as a
// source of no kind, and its resolution is refused, internal, naming no
// path (ADR 0024 M3b.9 fix round 1, K-3). The real opener refuses it before planck is opened: a
// provider registered for the test counts its opens, and sees none.
func TestTheZeroRoleSourceNamesNoIdentity(t *testing.T) {
	var src roleSource
	if src.Kind() != 0 || src.Consent().Given() || src.Consent().Kind() != 0 || src.Identity() != "" {
		t.Errorf("the zero role source is of kind %s, consent given %t, presenting %q", src.Kind(), src.Consent().Given(), src.Identity())
	}
	if got := fmt.Sprint(src); got != "role source (none)" {
		t.Errorf("the zero role source prints %q", printable(got))
	}
	_, err := src.tokens()
	if err == nil || kindOf(classified(err)) != kindInternal || strings.Contains(err.Error(), string(os.PathSeparator)) {
		t.Errorf("the zero role source resolved to %s; want a refusal, internal, naming no path", m3b9dSaid(err))
	}
	// The storage resolver (ADR 0024 M3b.10) refuses it too, and so does a
	// source of a kind that names no identity over a record (its
	// credential), and readKindSource handed a kind that is no read; the
	// storage read's kind has its own name.
	if ts, err := resolveStorageTokens(src); ts != nil || err == nil || kindOf(classified(err)) != kindInternal {
		t.Errorf("the storage resolver resolved the zero role source to %s; want a refusal, internal, and no token source", m3b9dSaid(err))
	}
	record := &config.InstanceMetadata{Name: "atlas"}
	if _, err := (roleSource{p: &roleSourceData{meta: record}}).credential(); err == nil || kindOf(classified(err)) != kindInternal {
		t.Errorf("a kind that names no identity resolved: %s", m3b9dSaid(err))
	}
	for _, kind := range []roleSourceKind{0, sourceWriter} {
		if _, err := readKindSource("", record, kind, kube.ScopesRegistry, resourceRepository); err == nil || kindOf(classified(err)) != kindInternal {
			t.Errorf("readKindSource built a read of kind %s: %s", kind, m3b9dSaid(err))
		}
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
// Google reads made before consent and the writer's, with the consent its
// writer opened with, at the registry ensure and its pushes (ADR 0024
// M3b.9), and since M3b.11 at the plan's Google reads made after consent
// (E5): connect's first deploy and redeploy under --confirm and a
// terminal's yes, the plan's then the writer's, and under --yes the
// writer's twice; kernel deploy on the summary path, the writer's twice,
// with the terminal's yes, though its changes are refused in --yes's words;
// the push grant's read before consent, the plan's alone; and toolchain's
// ensure, the writer's.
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
			{"--yes", []string{"--yes"}, false, false, []m3b9aOpen{writer(devicekey.ConsentYes), writer(devicekey.ConsentYes)}},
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
		if want := []m3b9aOpen{writer(devicekey.ConsentAnswered), writer(devicekey.ConsentAnswered)}; !slices.Equal(log.got(), want) {
			t.Errorf("kernel deploy on the summary path opened %v; want %v", log.got(), want)
		}
	})

	t.Run("the push grant's read", func(t *testing.T) {
		dir, meta := m3b9aRecord(t, config.RouteGoogleMadeKey)
		useCertificateSeams(t, kubetest.NewFederation(t))
		env, _ := testEnv(dir, output.ModeJSON)
		log := &m3b9aOpens{}
		open := log.wrap(func(*config.InstanceMetadata, roleSource) (planck.Provider, error) { return &fakeProvider{}, nil })
		g, err := planGoogleFor(dir, meta, kube.Reader, roleConsent{}, resourceRepository)
		if err != nil || g.who != googleReader {
			t.Fatalf("guard: the plan does not read the registry as the reader (%v)", err)
		}
		if _, _, err := readPushGrant(context.Background(), env, meta, open, "", g); err != nil {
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
