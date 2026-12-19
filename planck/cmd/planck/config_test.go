package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/sofmon/farcast/planck"
)

// ADR 0024 M3b.4: the harness runs as the machine's Application Default
// Credentials only when it is given no key, and says so with Ambient, which
// the provider requires before it reaches them. Given a key, it carries the
// key and not Ambient.
func TestHarnessConfigIsAmbientOnlyWithoutAKey(t *testing.T) {
	cfg, err := harnessConfig("proj", "us-central1", "")
	if err != nil || !cfg.Ambient || cfg.Credentials != nil || cfg.Tokens != nil {
		t.Fatalf("without a key: %v, %v; want Ambient alone", cfg, err)
	}
	if err := cfg.Check(); err != nil {
		t.Errorf("without a key the config does not pass Check: %v", err)
	}

	key := filepath.Join(t.TempDir(), "key.json")
	if err := os.WriteFile(key, []byte(`{"type":"service_account"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err = harnessConfig("proj", "us-central1", key)
	if err != nil || cfg.Ambient || string(cfg.Credentials) != `{"type":"service_account"}` {
		t.Fatalf("with a key: %v, %v; want the key and not Ambient", cfg, err)
	}
	if cfg.Project != "proj" || cfg.Location != "us-central1" {
		t.Errorf("with a key: %v; want the project and the location", cfg)
	}

	if _, err := harnessConfig("proj", "", filepath.Join(t.TempDir(), "absent.json")); err == nil {
		t.Error("an unreadable key file did not fail")
	}
}

// harnessProvider is a planck.Provider for the harness's own tests: it
// records the config it was opened with and the spec CreateCluster was given.
type harnessProvider struct {
	cfg  planck.Config
	spec *planck.ClusterSpec
}

func (*harnessProvider) Name() string                   { return "harness-fake" }
func (*harnessProvider) Validate(context.Context) error { return nil }
func (h *harnessProvider) CreateCluster(_ context.Context, spec planck.ClusterSpec) (*planck.Cluster, error) {
	h.spec = &spec
	return &planck.Cluster{Ref: planck.ClusterRef{Name: spec.Name, Location: spec.Location}, Status: planck.StatusRunning}, nil
}
func (*harnessProvider) ClusterStatus(context.Context, planck.ClusterRef) (planck.ClusterStatus, error) {
	return planck.StatusRunning, nil
}
func (*harnessProvider) DeleteCluster(context.Context, planck.ClusterRef) error { return nil }

// ADR 0024 M3b.4 (review): create names the node account --node-service-account
// gives as the nodes' account, and opens the provider as Ambient when it is
// given no key. Since M3b.14 (R15) the flag is required for create: without
// it create exits 2 before any provider opens, and before a key file it
// names is read, so an absent one is not what refuses it.
func TestHarnessCreateNamesTheNodeAccount(t *testing.T) {
	fake := &harnessProvider{}
	name := "harness-fake-" + t.Name()
	opened := 0
	planck.Register(name, func(cfg planck.Config) (planck.Provider, error) {
		opened++
		fake.cfg = cfg
		return fake, nil
	})
	for row, args := range map[string][]string{
		"no key":        nil,
		"an absent key": {"--credentials", filepath.Join(t.TempDir(), "absent.json")},
	} {
		code := run(append([]string{"planck", "create", "--provider", name, "--project", "proj", "--location", "us-central1", "--name", "demo"}, args...))
		if code != 2 || opened != 0 || fake.spec != nil {
			t.Fatalf("create without --node-service-account, %s: run = %d, %d opens, spec %+v; want 2 and no provider opened", row, code, opened, fake.spec)
		}
	}
	const account = "node-account@proj.iam.gserviceaccount.com"
	if code := run([]string{"planck", "create", "--provider", name, "--project", "proj", "--location", "us-central1",
		"--name", "demo", "--node-service-account", account}); code != 0 {
		t.Fatalf("run = %d, want 0", code)
	}
	if fake.spec == nil || fake.spec.NodeServiceAccount != account || fake.spec.Name != "demo" {
		t.Errorf("CreateCluster was given %+v, want the node account %q", fake.spec, account)
	}
	if !fake.cfg.Ambient || fake.cfg.Credentials != nil {
		t.Errorf("the provider was opened with %v, want Ambient and no key", fake.cfg)
	}
}
