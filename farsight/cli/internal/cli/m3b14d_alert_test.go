package cli

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
)

// fallback3Identity is the identity 'farcast install --google-made-key'
// records (ADR 0024 M3b.14, §3.6), with the certificate-route vectors'
// drawn values, which no document may carry (vecCertSecrets): the
// project's number, the three accounts and the condition's title, the
// writer on google_made_key and the reader on none (N14), and no pool,
// provider, anchor or enrolment time.
func fallback3Identity(number string) *config.Identity {
	return &config.Identity{
		ProjectNumber: number,
		ReaderAccount: vecCertReaderAcc, WriterAccount: vecCertWriterAcc, NodeAccount: vecCertNodeAcc,
		ConditionTitle: vecCertCondition,
		Roles: []config.DeviceRole{
			{Role: config.RoleWriter, Route: config.RouteGoogleMadeKey},
			{Role: config.RoleReader, Route: config.RouteNone},
		},
	}
}

// wantFallbackRoute is world's fallback_route alert (H3): a warning, the
// instance its subject and the writer its discriminator, in words that
// name no ID.
var wantFallbackRoute = worldAlert{
	ID: "fallback_route:instance:writer", Kind: "fallback_route", Severity: severityWarning,
	Subject: alertSubject{Instance: true},
	Title:   "This instance's writer is a key Google made, which does not expire until it is deleted",
}

// TestFallbackRouteAlert is T-D1 (ADR 0024 M3b.14, H3, the operator's F9):
// world raises fallback_route exactly once for a record whose writer is on
// google_made_key and whose identity names the drawn writer account, which
// only 'farcast install --google-made-key' writes: the record a fallback-3
// install leaves on disk, and the vector's. It raises none for a record
// that names the route alone (fallbackIdentity, an M2-shape record), the
// route and the number alone (the vectors' identity), the rehearsal's
// record (rehearsal/layout.go: the writer on google_made_key, the reader on
// uploaded_key, the routes alone), a certificate record, which names the
// drawn writer account too, or a fallback-3 record that names another
// instance, whose identity world does not read.
func TestFallbackRouteAlert(t *testing.T) {
	alertsOf := func(t *testing.T, meta *config.InstanceMetadata, name string) []worldAlert {
		t.Helper()
		in := healthyInputs(t)
		in.Meta, in.Name = meta, name
		doc := buildWorld(in)
		raised := 0
		for _, a := range doc.Alerts {
			if a.Kind == "fallback_route" {
				raised++
			}
		}
		if raised > 1 {
			t.Errorf("fallback_route raised %d times", raised)
		}
		return identityAlertsOf(doc)
	}
	withIdentity := func(t *testing.T, id *config.Identity, reader bool) *config.InstanceMetadata {
		t.Helper()
		meta := healthyInputs(t).Meta
		meta.Identity = id
		if !reader {
			meta.Reader = nil
		}
		return meta
	}
	number := vectorIdentity().ProjectNumber
	want := []worldAlert{wantFallbackRoute}

	t.Run("the record install writes", func(t *testing.T) {
		dir := config.Dir(filepath.Join(t.TempDir(), "cfg"))
		useCertificateSeams(t, kubetest.NewFederation(t))
		prov := registerFake(t, &fakeProvider{})
		pendingAtVerified(t, dir, "atlas", prov, config.RouteGoogleMadeKey, nil)
		env, _, _ := installEnvAt(dir, output.ModeHuman, nil)
		cmd := &installCommand{name: "atlas", coordinates: testProjectNumber, assumeYes: true}
		if err := cmd.Run(t.Context(), env, nil); err != nil {
			t.Fatalf("install: %s", m3b9dSaid(err))
		}
		meta, err := dir.LoadInstanceMetadata("atlas")
		if err != nil {
			stepFailed(t, "dir.LoadInstanceMetadata", err)
		}
		if routeOf(meta, config.RoleWriter) != config.RouteGoogleMadeKey || meta.Identity.WriterAccount == "" {
			t.Fatalf("install's fallback-3 record names the writer on %q, with a writer account %t",
				routeOf(meta, config.RoleWriter), meta.Identity.WriterAccount != "")
		}
		if got := alertsOf(t, meta, "atlas"); !slices.Equal(got, want) {
			t.Errorf("alerts %+v; want %+v", got, want)
		}
	})
	t.Run("the vector's record", func(t *testing.T) {
		if got := alertsOf(t, withIdentity(t, fallback3Identity(number), false), "atlas"); !slices.Equal(got, want) {
			t.Errorf("alerts %+v; want %+v", got, want)
		}
	})
	for _, row := range []struct {
		name string
		meta func(t *testing.T) *config.InstanceMetadata
		as   string
	}{
		{"the routes alone", func(t *testing.T) *config.InstanceMetadata {
			return withIdentity(t, fallbackIdentity(), true)
		}, "atlas"},
		{"the routes and the number", func(t *testing.T) *config.InstanceMetadata {
			return withIdentity(t, vectorIdentity(), true)
		}, "atlas"},
		{"the rehearsal's record", func(t *testing.T) *config.InstanceMetadata {
			return withIdentity(t, &config.Identity{Roles: []config.DeviceRole{
				{Role: config.RoleReader, Route: config.RouteUploadedKey},
				{Role: config.RoleWriter, Route: config.RouteGoogleMadeKey},
			}}, true)
		}, "atlas"},
		{"a certificate record", func(t *testing.T) *config.InstanceMetadata {
			return vectorCertMeta(t, vectorCertIdentity(config.RouteCertificate, vecAnchorOK, vecAnchorOK))
		}, "atlas"},
		{"a record that names another instance", func(t *testing.T) *config.InstanceMetadata {
			return withIdentity(t, fallback3Identity(number), false)
		}, "other"},
	} {
		t.Run(row.name, func(t *testing.T) {
			if got := alertsOf(t, row.meta(t), row.as); len(got) != 0 {
				t.Errorf("alerts %+v; want none", got)
			}
		})
	}
}
