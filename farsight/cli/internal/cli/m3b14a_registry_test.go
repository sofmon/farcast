package cli

import (
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/planck"
)

// ADR 0024 M3b.14, builder A (C15, S7b): the registry an ensure asks for
// names the instance's dedicated node account, the one its record names, as
// the account the pull grant names; the registry it answers is recorded only
// when its pull is granted to that account. The cli does not refuse a record
// that names none: planck does (R15), before anything is sent. No failure
// message here quotes an email, a project number or a drawn ID.

// TestRegistrySpecNamesTheNodeAccount: a record on the certificate route,
// whose identity names the drawn node account, asks for the registry with
// that account's email in its project; a record on the fallback routes,
// which names none, and a record with no identity ask for none, and so does
// a record whose account or project config.ServiceAccountEmail refuses.
func TestRegistrySpecNamesTheNodeAccount(t *testing.T) {
	for _, writer := range []config.Route{config.RouteCertificate, config.RouteGoogleMadeKey} {
		t.Run("a certificate reader with the writer on "+string(writer), func(t *testing.T) {
			dir := googleRouteRecord(t, writer)
			meta, err := dir.LoadInstanceMetadata("atlas")
			if err != nil {
				t.Fatal("the record could not be loaded")
			}
			if meta.Identity == nil || meta.Identity.NodeAccount == "" {
				t.Fatal("the fixture's record names no node account; the row shows nothing")
			}
			want, err := config.ServiceAccountEmail(meta.Identity.NodeAccount, meta.Project)
			if err != nil {
				stepFailed(t, "config.ServiceAccountEmail", err)
			}
			spec := registrySpec(meta)
			if spec.NodeServiceAccount != want {
				t.Errorf("the registry spec names a node account %t, and it is the record's %t; want the record's node account's email",
					spec.NodeServiceAccount != "", spec.NodeServiceAccount == want)
			}
			if spec.Name != "atlas" || spec.Location != meta.Region || spec.Cluster.Name != meta.Cluster {
				t.Errorf("the registry spec %q in %q for cluster %q; want the record's", spec.Name, spec.Location, spec.Cluster.Name)
			}
		})
	}

	drawn := func(m *config.InstanceMetadata) {
		m.Identity = &config.Identity{NodeAccount: "n" + strings.Repeat("0", 29)}
	}
	for name, edit := range map[string]func(*config.InstanceMetadata){
		"the fallback routes":   func(m *config.InstanceMetadata) { m.Identity = fallbackIdentity() },
		"no identity":           func(m *config.InstanceMetadata) { m.Identity = nil },
		"a refused account ID":  func(m *config.InstanceMetadata) { m.Identity = &config.Identity{NodeAccount: "Not-An-ID"} },
		"a refused project ID":  func(m *config.InstanceMetadata) { drawn(m); m.Project = "Not A Project" },
		"a drawn ID in project": drawn,
	} {
		t.Run(name, func(t *testing.T) {
			meta := &config.InstanceMetadata{Name: "atlas", Project: "proj-test1", Region: "us-central1", Cluster: "farcast-atlas"}
			edit(meta)
			got := registrySpec(meta).NodeServiceAccount
			if name == "a drawn ID in project" {
				if got != meta.Identity.NodeAccount+"@proj-test1.iam.gserviceaccount.com" {
					t.Errorf("the registry spec names a node account %t; want the drawn account's email", got != "")
				}
				return
			}
			if got != "" {
				t.Error("the registry spec names a node account the record does not name")
			}
		})
	}
}

// TestEnsureRefusesAnotherPuller: on a record whose identity names the node
// account, an ensure whose answer is the registry asked for but with its
// pull granted to another principal is refused in msgRegistryAnswered's
// words, kind internal, and nothing is recorded; the answer that grants the
// node account is recorded, its puller "serviceAccount:" and the account's
// email. On a record that names no node account the answered puller is not
// held to one: the cli refuses no such record, planck does.
func TestEnsureRefusesAnotherPuller(t *testing.T) {
	certificate := func(t *testing.T) (config.Dir, *config.InstanceMetadata, string) {
		t.Helper()
		dir := googleRouteRecord(t, config.RouteCertificate)
		meta, err := dir.LoadInstanceMetadata("atlas")
		if err != nil {
			t.Fatal("the record could not be loaded")
		}
		meta.Registry = nil
		if err := dir.SaveInstanceMetadata("atlas", meta); err != nil {
			t.Fatal("the record could not be saved")
		}
		email, err := config.ServiceAccountEmail(meta.Identity.NodeAccount, meta.Project)
		if err != nil {
			stepFailed(t, "config.ServiceAccountEmail", err)
		}
		return dir, meta, email
	}
	ensure := func(t *testing.T, dir config.Dir, meta *config.InstanceMetadata, puller string) (*config.InstanceMetadata, []planck.RegistrySpec, error) {
		t.Helper()
		reg := derivedRegistry(registrySpec(meta))
		reg.Puller = puller
		fp := &fakeProvider{registry: reg}
		env, _, _ := testEnvBoth(dir, output.ModeJSON)
		open := func(*config.InstanceMetadata, roleSource) (planck.Provider, error) { return fp, nil }
		_, err := ensureRegistryAs(t.Context(), env, meta.Name, meta, roleSource{}, open)
		after, lerr := dir.LoadInstanceMetadata(meta.Name)
		if lerr != nil {
			t.Fatal("the record could not be loaded after the ensure")
		}
		return after, fp.ensured, err
	}

	for name, puller := range map[string]func(email string) string{
		"the default compute account":    func(string) string { return "serviceAccount:1234-compute@developer.gserviceaccount.com" },
		"another account of the project": func(string) string { return "serviceAccount:other-account@proj-test1.iam.gserviceaccount.com" },
		"the email without its kind":     func(email string) string { return email },
		"the email as a user":            func(email string) string { return "user:" + email },
		"the email with a suffix":        func(email string) string { return "serviceAccount:" + email + ".evil" },
		"no puller":                      func(string) string { return "" },
	} {
		t.Run(name, func(t *testing.T) {
			dir, meta, email := certificate(t)
			after, ensured, err := ensure(t, dir, meta, puller(email))
			const want = `the image registry the ensure answered for "atlas" is not the one asked for (location "us-central1", name "atlas"); nothing was recorded`
			switch {
			case err == nil:
				t.Fatal("an ensure whose pull is granted to another principal was recorded")
			case err.Error() != want || kindOf(classified(err)) != kindInternal:
				t.Errorf("the ensure was refused (kind %s)\n got %q\nwant %q, %s", kindOf(classified(err)), printable(err.Error()), want, kindInternal)
			}
			if after.Registry != nil {
				t.Error("the refused ensure recorded a registry")
			}
			if len(ensured) != 1 || ensured[0].NodeServiceAccount != email {
				t.Errorf("%d ensures; want one, asking for the record's node account", len(ensured))
			}
		})
	}

	t.Run("the node account", func(t *testing.T) {
		dir, meta, email := certificate(t)
		after, ensured, err := ensure(t, dir, meta, "serviceAccount:"+email)
		if err != nil {
			t.Fatalf("the ensure that grants the node account was refused: %s", printable(m3b9dSaid(err)))
		}
		if after.Registry == nil || after.Registry.Puller != "serviceAccount:"+email {
			t.Error("the record's puller is not the node account's member")
		}
		if len(ensured) != 1 || ensured[0].NodeServiceAccount != email {
			t.Errorf("%d ensures; want one, asking for the record's node account", len(ensured))
		}
	})

	t.Run("a record that names no node account", func(t *testing.T) {
		dir := config.Dir(t.TempDir())
		meta := installedInstance(t, dir, "atlas")
		if meta.Identity != nil && meta.Identity.NodeAccount != "" {
			t.Fatal("the fixture's record names a node account; the row shows nothing")
		}
		const compute = "serviceAccount:1234-compute@developer.gserviceaccount.com"
		after, ensured, err := ensure(t, dir, meta, compute)
		if err != nil {
			t.Fatalf("the ensure of a record that names no node account was refused: %s", printable(m3b9dSaid(err)))
		}
		if after.Registry == nil || after.Registry.Puller != compute {
			t.Error("the record's puller is not the answered one")
		}
		if len(ensured) != 1 || ensured[0].NodeServiceAccount != "" {
			t.Errorf("%d ensures; want one, asking for no node account", len(ensured))
		}
	})
}

// derivedRegistry, the fake ensure's answer, grants the node account a spec
// names, as planck's Google adapter does, and so passes answeredAsAsked.
func TestDerivedRegistryGrantsTheNodeAccount(t *testing.T) {
	spec := planck.RegistrySpec{Name: "atlas", Location: "us-central1", NodeServiceAccount: "node-account@proj-test1.iam.gserviceaccount.com"}
	reg := derivedRegistry(spec)
	if reg.Puller != "serviceAccount:"+spec.NodeServiceAccount || !answeredAsAsked(spec, reg) {
		t.Error("the fake ensure's answer does not grant the node account the spec names")
	}
}
