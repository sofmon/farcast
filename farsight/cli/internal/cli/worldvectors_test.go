package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/cluster"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/keyholder"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/fatline/event"
	"github.com/sofmon/farcast/fatline/policy"
	"github.com/sofmon/farcast/manifest/parser"
	"github.com/sofmon/farcast/shrike"
	"github.com/sofmon/farcast/technocore/cost"
	"github.com/sofmon/farcast/technocore/kernel"
)

// The golden vectors: the CLI's JSON, byte for byte, for every case the map
// has to draw. They are the contract between this CLI and the FarCast app —
// the app's tests decode them — so a change that alters a byte fails here
// first, and is made deliberately:
//
//	FARCAST_UPDATE_VECTORS=1 go test ./farsight/cli/internal/cli/ -run Vector
//
// rewrites them. World vectors come only from the pure builder fed literal
// inputs, so they never depend on a clock, a hostname or a temp directory.

const updateVectorsEnv = "FARCAST_UPDATE_VECTORS"

var (
	vectorNow   = time.Date(2026, 11, 12, 10, 0, 0, 0, time.UTC)
	vectorStamp = buildStamp{Version: "v0.0.0-vector", Commit: "0e54eb1"}
)

func digestOf(c string) string { return "@sha256:" + strings.Repeat(c, 64) }

const vecRegistry = "europe-west4-docker.pkg.dev/proj-atlas/farcast-atlas"

var (
	vecFatLineImage   = vecRegistry + "/fatline" + digestOf("1")
	vecShrikeImage    = vecRegistry + "/shrike" + digestOf("2")
	vecKernelImage    = vecRegistry + "/technocore" + digestOf("3")
	vecKeyholderImage = vecRegistry + "/datasphered" + digestOf("4")
)

func wl(kind, ns, name string, ready, desired int, images ...string) cluster.Workload {
	return cluster.Workload{Kind: kind, Namespace: ns, Name: name, Ready: ready, Desired: desired, Images: images}
}

func credentialOf(c string) string { return strings.Repeat(c, 64) }

// vectorRates are what the vector kernel accrued, per application, keyed as
// a version 2 kernel keys them: namespace and name.
func vectorRates() map[string]float64 {
	return map[string]float64{
		"shop/api": 0.0625, "shop/web": 0.03125, "farcast-system/technocore": 0.015625,
		"farcast-system/fatline": 0.03125, "farcast-system/datasphered": 0.03125,
	}
}

// vectorCheckpoint is a real kernel checkpoint, built through the real ledger.
//
// Every rate is a binary fraction and every interval a whole number of hours,
// so the sums are exact whatever order the ledger adds its buckets in: a
// vector that changed with map iteration order would be no vector at all.
func vectorCheckpoint(t *testing.T, mutate func(*kernel.Checkpoint)) string {
	t.Helper()
	return vectorCheckpointOf(t, vectorRates(), mutate)
}

// vectorCheckpointOf is vectorCheckpoint accruing rates under the keys given:
// namespaced, as a version 2 kernel accrues, or bare, as a version 1 kernel
// did. The total is the same 0.171875 an hour either way, so the confirmed
// window calibrates to exactly 1 whichever is used.
func vectorCheckpointOf(t *testing.T, rates map[string]float64, mutate func(*kernel.Checkpoint)) string {
	t.Helper()
	start := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	ledger, err := cost.NewLedger(start, end)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 11, 12, 9, 0, 0, 0, time.UTC)
	for app, rate := range rates {
		ledger.Accrue(at, app, rate, 132*time.Hour)
	}
	// What the model expected for the window, so calibration stays exactly 1.
	if _, err := ledger.Confirm(cost.Confirmation{
		Start: time.Date(2026, 11, 6, 0, 0, 0, 0, time.UTC), End: time.Date(2026, 11, 8, 0, 0, 0, 0, time.UTC),
		USD: 0.171875 * 27, AsOf: time.Date(2026, 11, 9, 6, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatal(err)
	}
	cp := kernel.Checkpoint{
		Version: kernel.CheckpointVersion, Ledger: ledger.Snapshot(), Last: at.Add(55 * time.Minute),
		Observed: kernel.Observation{
			At: at.Add(55*time.Minute + 123456789), Pods: 7, RateHourlyUSD: 0.171875,
			Carrier: string(kernel.CarrierLoadBalancer), Level: cost.LevelOK.String(), Limit: 50,
		},
	}
	if mutate != nil {
		mutate(&cp)
	}
	raw, err := json.Marshal(cp)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func vectorMeta() *config.InstanceMetadata {
	return &config.InstanceMetadata{
		Name: "atlas", Provider: "gke", Project: "proj-atlas", Region: "europe-west4",
		Cluster: "farcast-atlas", Endpoint: "gke-1a2b3c.europe-west4.gke.goog", Status: config.InstanceRunning,
		CostLimit:       config.CostLimit{Amount: 50, Currency: "USD", Period: "monthly"},
		CloudLogging:    config.CloudLoggingSystem,
		FatLineDeployed: true,
		// The reader 'world' reads as (ADR 0023 M2.4), granted, and since
		// ADR 0024 M3b.11 granted the registry and the bucket below, which
		// the plans read as it.
		Reader: &config.Reader{Email: readerEmail("atlas", "proj-atlas"), KeyID: strings.Repeat("c0", 20),
			GrantedAt: time.Date(2026, 11, 14, 9, 30, 0, 0, time.UTC), Scope: "metered",
			Repository: vecRegistry, Bucket: "farcast-atlas-5f3a9c21"},
		// ADR 0024 M3b.7: the fallback routes, which no document renders;
		// and since M3b.11 the project's number, which the plans' grants
		// name their principals by (E8).
		Identity: vectorIdentity(),
		Carrier:  &config.Carrier{Type: "nlb", Endpoint: "203.0.113.7:443", ServerName: "fatline.atlas.farcast"},
		Registry: &config.Registry{Prefix: vecRegistry, FatLineDigest: vecFatLineImage},
		Storage:  &config.Storage{Bucket: "farcast-atlas-5f3a9c21", CreatedAt: bucketMadeAt},
		Kernel: &config.Kernel{Deployed: true, Applied: true, Image: vecKernelImage,
			Namespaces: []string{"farcast-system", "shop"}, Limit: 50, Currency: "USD", Period: "monthly"},
		Keyholder: &config.Keyholder{Deployed: true, Applied: true, Image: vecKeyholderImage, Replicas: 2, Generation: 7},
		Keepers: []config.Keeper{{
			Device: "phone", EnrolledAt: time.Date(2026, 11, 10, 9, 0, 0, 0, time.UTC),
			Expires: time.Date(2027, 5, 1, 0, 0, 0, 0, time.UTC), LeafTokens: []string{"phone-leaf-1", "phone-leaf-2"},
		}},
		Deployments: map[string]config.Deployment{
			"shop": {Repository: "https://github.com/example/shop", Ref: "refs/heads/main",
				Commit: "4f2a9c1e8b7d6a5f4e3c2b1a0f9e8d7c6b5a4938", ManifestDigest: "sha256:" + strings.Repeat("9", 64),
				DeployedAt: time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC), StorageWired: true},
		},
		// Where each component's image came from (ADR 0023 decision 4): three
		// carried by the release that deployed them, and the kernel an
		// operator build with a newer Go.
		SystemImages: map[string]config.SystemImage{
			"fatline":     {Image: vecFatLineImage, Origin: config.OriginEmbedded, Go: "go1.27.4", Farcast: "v0.0.0-vector"},
			"shrike":      {Image: vecShrikeImage, Origin: config.OriginEmbedded, Go: "go1.27.4", Farcast: "v0.0.0-vector"},
			"datasphered": {Image: vecKeyholderImage, Origin: config.OriginEmbedded, Go: "go1.27.4", Farcast: "v0.0.0-vector"},
			"technocore": {Image: vecKernelImage, Origin: config.OriginOperator, Go: "go1.27.5", Farcast: "v0.0.0-vector",
				BuiltAt: time.Date(2026, 11, 11, 9, 0, 0, 0, time.UTC), Source: "/home/operator/farcast"},
		},
	}
}

// vectorIdentity is the vectors' identity: the fallback routes, and the
// fixture's project number, which the plans name their grants' principals
// by (ADR 0024 M3b.11, E8).
func vectorIdentity() *config.Identity {
	id := fallbackIdentity()
	id.ProjectNumber = strconv.FormatInt(fixtureProjectNumber, 10)
	return id
}

// healthyInputs is an instance where everything was read and nothing is
// wrong. Every other case starts here and changes what it is about.
func healthyInputs(t *testing.T) worldInputs {
	t.Helper()
	since := time.Date(2026, 11, 11, 8, 0, 0, 123456789, time.UTC) // nanoseconds, to prove the truncation
	return worldInputs{
		Now: vectorNow.Add(987654321), Stamp: vectorStamp, Name: "atlas", Meta: vectorMeta(),
		Apps: appsInput{
			System: []cluster.Workload{
				wl("Deployment", "farcast-system", "fatline", 2, 2, vecFatLineImage, vecShrikeImage),
				wl("Deployment", "farcast-system", "technocore", 1, 1, vecKernelImage),
				wl("StatefulSet", "farcast-system", "datasphered", 2, 2, vecKeyholderImage),
			},
			Namespaces: []string{"farcast-system", "shop"},
			Workloads: map[string][]cluster.Workload{
				"shop": {
					wl("Deployment", "shop", "web", 1, 1, vecRegistry+"/app/shop/web"+digestOf("5")),
					wl("Deployment", "shop", "api", 2, 2, vecRegistry+"/app/shop/api"+digestOf("6")),
				},
			},
			Meter: meterInput{Namespaces: []string{"farcast-system", "shop"}},
		},
		Spend: spendInput{Found: true, Raw: vectorCheckpoint(t, nil)},
		Policy: policyInput{Doc: &policy.Document{Version: policy.Version, Apps: []policy.App{
			{Name: "api", Namespace: "shop", CredentialSHA256: credentialOf("a"), External: []parser.External{
				{Host: "api.stripe.com", Reason: "payment processing"},
				{Host: "sentry.io", Reason: "error reporting"},
			}},
			{Name: "web", Namespace: "shop", CredentialSHA256: credentialOf("b")},
		}}},
		Network: networkInput{
			Tunnel: true, OperatorToken: "operator-leaf",
			Snapshot: shrike.Snapshot{
				Replica: "fatline-5d8c7b9f4-x2k7q", Since: since, Events: 4211,
				Declared: []string{"api.stripe.com", "sentry.io"},
				Allowed: []shrike.HostStat{{
					App: "api", Namespace: "shop", Host: "api.stripe.com", Port: "443", Declared: true,
					Allows: 120, Fails: 2, BytesUp: 1 << 20, BytesDown: 4 << 20,
					LastSeen: time.Date(2026, 11, 12, 9, 55, 30, 500000000, time.UTC),
				}},
				Tunnel: []shrike.TunnelStat{
					{Role: event.PeerOperator, Peer: "operator-leaf", Route: "shrike", Relayed: 3,
						LastSeen: time.Date(2026, 11, 12, 9, 59, 0, 0, time.UTC)},
					{Role: event.PeerKeeper, Peer: "phone-leaf-2", Route: "datasphered", Relayed: 2,
						LastSeen: time.Date(2026, 11, 12, 6, 0, 0, 0, time.UTC)},
				},
				TunnelSeparated: true,
			},
		},
		Seal: sealInput{Replicas: []replicaRead{
			{Ordinal: 0, State: &keyholder.State{Phase: "unsealed", Generation: 7, Since: since}},
			{Ordinal: 1, State: &keyholder.State{Phase: "unsealed", Generation: 7, Since: since}},
		}},
	}
}

// sharedWeb adds a blog namespace, metered, running its own web beside
// shop's.
func sharedWeb(in worldInputs) worldInputs {
	in.Apps.Namespaces = append(in.Apps.Namespaces, "blog")
	in.Apps.Meter.Namespaces = append(in.Apps.Meter.Namespaces, "blog")
	in.Meta.Kernel.Namespaces = append(in.Meta.Kernel.Namespaces, "blog")
	in.Apps.Workloads["blog"] = []cluster.Workload{wl("Deployment", "blog", "web", 1, 1, vecRegistry+"/app/blog/web"+digestOf("8"))}
	in.Meta.Deployments["blog"] = config.Deployment{Repository: "https://github.com/example/blog", Ref: "refs/heads/main",
		Commit: "1111111111111111111111111111111111111111", ManifestDigest: "sha256:" + strings.Repeat("8", 64),
		DeployedAt: time.Date(2026, 11, 11, 7, 0, 0, 0, time.UTC)}
	return in
}

type worldVector struct {
	name   string
	inputs func(t *testing.T) worldInputs
}

func worldVectors() []worldVector {
	return append(baseWorldVectors(), certificateVectors()...)
}

func baseWorldVectors() []worldVector {
	return []worldVector{
		{"healthy", healthyInputs},
		{"never_connected", func(t *testing.T) worldInputs {
			in := healthyInputs(t)
			in.Meta.FatLineDeployed, in.Meta.Carrier, in.Meta.Keyholder, in.Meta.Keepers = false, nil, nil, nil
			in.Apps.System = in.Apps.System[1:2] // the kernel alone
			p := &sectionProblem{Kind: kindNotConnected, Message: `instance "atlas" has no tunnel recorded, so its traffic and seal state cannot be read; 'farcast connect atlas' opens one`}
			in.Network = networkInput{Problem: p}
			in.Seal = sealInput{Skipped: true}
			in.Policy = policyInput{Doc: &policy.Document{Version: policy.Version}}
			delete(in.Meta.Deployments, "shop")
			in.Apps.Namespaces, in.Apps.Workloads = []string{"farcast-system"}, map[string][]cluster.Workload{}
			in.Apps.Meter.Namespaces = []string{"farcast-system"}
			in.Meta.Kernel.Namespaces = []string{"farcast-system"}
			return in
		}},
		{"no_kernel", func(t *testing.T) worldInputs {
			in := healthyInputs(t)
			in.Meta.Kernel = nil
			in.Apps.System = []cluster.Workload{in.Apps.System[0], in.Apps.System[2]}
			in.Apps.Meter.Namespaces = []string{}
			in.Spend = spendInput{Problem: &sectionProblem{Kind: kindKernelAbsent,
				Message: `instance "atlas" has no kernel, so nothing is metering it; run 'farcast kernel deploy atlas'`}}
			return in
		}},
		{"tunnel_down", func(t *testing.T) worldInputs {
			in := healthyInputs(t)
			p := &sectionProblem{Kind: kindTunnelUnreachable,
				Message: "the FatLine tunnel did not open: fatline: connect https://203.0.113.7:443: dial tcp 203.0.113.7:443: i/o timeout"}
			in.Network = networkInput{Problem: p}
			in.Seal = sealInput{Problem: p}
			return in
		}},
		{"sealed_replica", func(t *testing.T) worldInputs {
			in := healthyInputs(t)
			in.Seal.Replicas[1].State = &keyholder.State{Phase: "restart-sealed", Since: vectorNow.Add(-20 * time.Minute)}
			return in
		}},
		{"cost_reached_stopped_apps", func(t *testing.T) worldInputs {
			in := healthyInputs(t)
			in.Spend.Raw = vectorCheckpoint(t, func(cp *kernel.Checkpoint) {
				cp.Observed.Level, cp.Observed.Limit = cost.LevelReached.String(), 20
			})
			in.Apps.Workloads["shop"] = []cluster.Workload{
				wl("Deployment", "shop", "api", 0, 0, vecRegistry+"/app/shop/api"+digestOf("6")),
				wl("Deployment", "shop", "web", 0, 0, vecRegistry+"/app/shop/web"+digestOf("5")),
			}
			return in
		}},
		{"stale_checkpoint", func(t *testing.T) worldInputs {
			in := healthyInputs(t)
			in.Spend.Raw = vectorCheckpoint(t, func(cp *kernel.Checkpoint) {
				cp.Observed.At = vectorNow.Add(-40 * time.Minute)
				cp.Last = cp.Observed.At
			})
			return in
		}},
		{"unmetered_namespace", func(t *testing.T) worldInputs {
			in := healthyInputs(t)
			in.Apps.Namespaces = append(in.Apps.Namespaces, "lab")
			in.Apps.Workloads["lab"] = []cluster.Workload{wl("Deployment", "lab", "notebook", 1, 1, vecRegistry+"/app/lab/notebook"+digestOf("7"))}
			return in
		}},
		{"checkpoint_version_skew", func(t *testing.T) worldInputs {
			in := healthyInputs(t)
			in.Spend.Raw = vectorCheckpoint(t, func(cp *kernel.Checkpoint) { cp.Version = kernel.CheckpointVersion + 1 })
			return in
		}},
		{"shared_app_name", func(t *testing.T) worldInputs {
			in := healthyInputs(t)
			// shop's web accrued before the kernel recorded namespaces: a
			// version 1 kernel's bare key, carried into this period. With
			// blog running a web too, that share is one or the other's.
			rates := vectorRates()
			rates["web"] = rates["shop/web"]
			delete(rates, "shop/web")
			in.Spend.Raw = vectorCheckpointOf(t, rates, nil)
			return sharedWeb(in)
		}},
		{"shared_app_name_namespaced", func(t *testing.T) worldInputs {
			// Two namespaces' web, each accrued under its own key: each has
			// its own figure, and no caveat.
			in := sharedWeb(healthyInputs(t))
			rates := vectorRates()
			rates["shop/web"] = 0.015625
			rates["blog/web"] = 0.015625 + 0.0078125
			rates["shop/api"] -= 0.0078125
			in.Spend.Raw = vectorCheckpointOf(t, rates, nil)
			return in
		}},
		{"legacy_bare_keys", func(t *testing.T) worldInputs {
			// A checkpoint as a version 1 kernel wrote it: every key bare, no
			// stops, no floor. Each name runs in one namespace, so each
			// figure is still its application's; the kernel's silence about
			// stops and the floor is said, never read as "none".
			in := healthyInputs(t)
			rates := map[string]float64{}
			for key, rate := range vectorRates() {
				_, name, _ := kernel.SplitAppKey(key)
				rates[name] = rate
			}
			in.Spend.Raw = vectorCheckpointOf(t, rates, func(cp *kernel.Checkpoint) { cp.Version = 1 })
			return in
		}},
		{"cost_guard_stop", func(t *testing.T) worldInputs {
			// The kernel stopped shop/api and recorded it. shop/web is at zero
			// too, with no record: somebody else stopped it, so it gets no
			// reason.
			in := healthyInputs(t)
			in.Spend.Raw = vectorCheckpoint(t, func(cp *kernel.Checkpoint) {
				cp.Observed.Level, cp.Observed.Limit = cost.LevelReached.String(), 20
				cp.Stops = []kernel.Stop{{Namespace: "shop", Deployment: "api", At: vectorNow.Add(-50 * time.Minute),
					Reason: kernel.StopReasonCostGuard, HourlyUSD: 0.0625}}
			})
			in.Apps.Workloads["shop"] = []cluster.Workload{
				wl("Deployment", "shop", "api", 0, 0, vecRegistry+"/app/shop/api"+digestOf("6")),
				wl("Deployment", "shop", "web", 0, 0, vecRegistry+"/app/shop/web"+digestOf("5")),
			}
			return in
		}},
		{"stale_stop_record", func(t *testing.T) worldInputs {
			// The checkpoint still records shop/web's stop, but the operator
			// has brought it back since: a stale record never labels a running
			// application.
			in := healthyInputs(t)
			in.Spend.Raw = vectorCheckpoint(t, func(cp *kernel.Checkpoint) {
				cp.Stops = []kernel.Stop{{Namespace: "shop", Deployment: "web", At: vectorNow.Add(-3 * time.Hour),
					Reason: kernel.StopReasonCostGuard, HourlyUSD: 0.03125}}
			})
			return in
		}},
		{"at_floor", func(t *testing.T) worldInputs {
			// Every application stopped by the kernel, and spending still
			// over: the floor, with what still burns and the levers left.
			in := healthyInputs(t)
			in.Spend.Raw = vectorCheckpoint(t, func(cp *kernel.Checkpoint) {
				cp.Observed.Level, cp.Observed.Limit = cost.LevelReached.String(), 20
				cp.Stops = []kernel.Stop{
					{Namespace: "shop", Deployment: "api", At: vectorNow.Add(-2 * time.Hour), Reason: kernel.StopReasonCostGuard, HourlyUSD: 0.0625},
					{Namespace: "shop", Deployment: "web", At: vectorNow.Add(-2 * time.Hour), Reason: kernel.StopReasonCostGuard, HourlyUSD: 0.03125},
				}
				cp.Floor = &kernel.Floor{Since: vectorNow.Add(-90*time.Minute + 123456789), HourlyUSD: 0.078125,
					Levers: []string{kernel.LeverCarrier, kernel.LeverRelease}}
			})
			in.Apps.Workloads["shop"] = []cluster.Workload{
				wl("Deployment", "shop", "api", 0, 0, vecRegistry+"/app/shop/api"+digestOf("6")),
				wl("Deployment", "shop", "web", 0, 0, vecRegistry+"/app/shop/web"+digestOf("5")),
			}
			return in
		}},
		{"mixed_evidence", func(t *testing.T) worldInputs {
			in := healthyInputs(t)
			in.Network.Snapshot.Violations = []shrike.Violation{{
				Severity: shrike.SeverityWarning, App: "api", Namespace: "shop", Host: "API.Stripe.com.", Port: "80",
				Reason: event.ReasonCleartext, Count: 4,
				FirstSeen: vectorNow.Add(-3 * time.Hour), LastSeen: vectorNow.Add(-10 * time.Minute),
			}}
			return in
		}},
		{"drift", func(t *testing.T) worldInputs {
			in := healthyInputs(t)
			in.Network.Snapshot.Allowed = append(in.Network.Snapshot.Allowed,
				shrike.HostStat{App: "api", Namespace: "shop", Host: "tracker.example", Port: "443", Allows: 9,
					LastSeen: vectorNow.Add(-5 * time.Minute)},
				// Removed by the last redeploy, and last seen before it: the
				// monitor's table outlives the policy, and this is not drift.
				shrike.HostStat{App: "api", Namespace: "shop", Host: "old-cdn.example", Port: "443", Allows: 40,
					LastSeen: time.Date(2026, 11, 10, 11, 0, 0, 0, time.UTC)},
			)
			// This machine's records of where the boundary's and the monitor's
			// images came from name other images than the ones running: their
			// versions are still read from the cluster, and their Go is null,
			// never guessed (ADR 0023 M1).
			in.Meta.SystemImages["fatline"] = config.SystemImage{Image: vecRegistry + "/fatline" + digestOf("a"),
				Origin: config.OriginEmbedded, Go: "go1.27.3", Farcast: "v0.0.0-older"}
			in.Meta.SystemImages["shrike"] = config.SystemImage{Image: vecRegistry + "/shrike" + digestOf("b"),
				Origin: config.OriginEmbedded, Go: "go1.27.3", Farcast: "v0.0.0-older"}
			return in
		}},
		{"unattributed_denial", func(t *testing.T) worldInputs {
			in := healthyInputs(t)
			in.Network.Snapshot.Violations = []shrike.Violation{{
				Severity: shrike.SeverityCritical, Host: "203.0.113.99", Port: "25", Reason: event.ReasonUnknownApp, Count: 12,
				FirstSeen: vectorNow.Add(-50 * time.Minute), LastSeen: vectorNow.Add(-2 * time.Minute),
			}}
			return in
		}},
		{"hostile_host_name", func(t *testing.T) worldInputs {
			in := healthyInputs(t)
			in.Network.Snapshot.Violations = []shrike.Violation{{
				Severity: shrike.SeverityWarning, App: "web", Namespace: "shop",
				Host: "pay\u202epal\u009b.example\u0085", Port: "443", Reason: event.ReasonNotInAllowlist, Count: 1,
				FirstSeen: vectorNow.Add(-5 * time.Minute), LastSeen: vectorNow.Add(-5 * time.Minute),
			}}
			return in
		}},
		{"host_cap_exceeded", func(t *testing.T) worldInputs {
			in := healthyInputs(t)
			var many []parser.External
			for i := range hostCap + 5 {
				many = append(many, parser.External{Host: fmt.Sprintf("h%03d.example", i), Reason: "bulk"})
			}
			in.Policy.Doc.Apps[1].External = many
			return in
		}},
		{"keepers", func(t *testing.T) worldInputs {
			in := healthyInputs(t)
			in.Apps.System[0] = wl("Deployment", "farcast-system", "fatline", 1, 1, vecFatLineImage, vecShrikeImage)
			in.Network.Snapshot.Since = vectorNow.Add(-50 * time.Hour)
			in.Meta.Keepers = append(in.Meta.Keepers,
				config.Keeper{Device: "laptop", EnrolledAt: time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC),
					Expires: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), LeafTokens: []string{"laptop-leaf-1"}},
				config.Keeper{Device: "nas", EnrolledAt: time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC),
					Expires: time.Date(2027, 5, 1, 0, 0, 0, 0, time.UTC), LeafTokens: []string{"nas-leaf-1"}},
			)
			in.Network.Snapshot.Tunnel = append(in.Network.Snapshot.Tunnel,
				shrike.TunnelStat{Role: event.PeerKeeper, Peer: "a-leaf-from-another-machine", Route: "datasphered", Relayed: 1,
					LastSeen: vectorNow.Add(-3 * time.Hour)})
			return in
		}},
		{"release_incomplete", func(t *testing.T) worldInputs {
			in := healthyInputs(t)
			in.Meta.Status = config.InstanceDeleting
			// The control plane's name no longer resolves: the first read
			// says so, and the later ones are not asked.
			p := &sectionProblem{Kind: kindClusterUnreachable, Message: "kube: GET /apis/apps/v1/namespaces/farcast-system/deployments: " +
				"the API server could not be reached: dial tcp: lookup gke-1a2b3c.europe-west4.gke.goog: no such host"}
			in.Apps = appsInput{Problem: p, Meter: meterInput{Problem: p}}
			in.Spend = spendInput{Problem: p}
			in.Policy = policyInput{Problem: p}
			tp := &sectionProblem{Kind: kindTimeout, Message: "the FatLine tunnel did not open: context deadline exceeded"}
			in.Network = networkInput{Problem: tp}
			in.Seal = sealInput{Problem: tp}
			return in
		}},
		{"nothing_read", func(t *testing.T) worldInputs {
			in := healthyInputs(t)
			// Google refused to mint the reader's token (its key deleted,
			// say): no cluster read is asked, and the tunnel refuses too.
			p := &sectionProblem{Kind: kindCredentialRefused,
				Message: "Google refused to mint a token for the proj-atlas.iam.gserviceaccount.com service account (400 Bad Request)"}
			in.Apps = appsInput{Problem: p, Meter: meterInput{Problem: p}}
			in.Spend = spendInput{Problem: p}
			in.Policy = policyInput{Problem: p}
			tp := &sectionProblem{Kind: kindTunnelUnreachable, Message: "the FatLine tunnel did not open: remote error: tls: bad certificate"}
			in.Network = networkInput{Problem: tp}
			in.Seal = sealInput{Problem: tp}
			return in
		}},
		{"system_namespace_rows", func(t *testing.T) worldInputs {
			in := healthyInputs(t)
			// A manifest named farcast-system deploys into the system
			// namespace, which the map draws as components and never as a
			// group. Its policy entry, its allowed row and its refusal are
			// said in a caveat and counted on the boundary — never drawn at,
			// or alerted on, an application the document does not hold.
			in.Policy.Doc.Apps = append(in.Policy.Doc.Apps, policy.App{Name: "sync", Namespace: "farcast-system",
				CredentialSHA256: credentialOf("c"), External: []parser.External{{Host: "mirror.example", Reason: "mirroring"}}})
			in.Network.Snapshot.Allowed = append(in.Network.Snapshot.Allowed, shrike.HostStat{
				App: "sync", Namespace: "farcast-system", Host: "mirror.example", Port: "443", Declared: true, Allows: 5,
				LastSeen: vectorNow.Add(-5 * time.Minute)})
			in.Network.Snapshot.Violations = []shrike.Violation{{
				Severity: shrike.SeverityWarning, App: "sync", Namespace: "farcast-system", Host: "queue.example", Port: "5671",
				Reason: event.ReasonNotInAllowlist, Count: 6,
				FirstSeen: vectorNow.Add(-30 * time.Minute), LastSeen: vectorNow.Add(-10 * time.Minute),
			}}
			return in
		}},
		{"account_in_message", func(t *testing.T) worldInputs {
			in := healthyInputs(t)
			// The endpoint's IAM refusal names the caller as its token spells
			// it; the API server's other errors can name the account they
			// were made as, and a refused token the account it was minted
			// for; a service account's address carries the project. The
			// document names none of them.
			forbidden := &sectionProblem{Kind: kindForbidden, Message: "kube: GET /apis/apps/v1/namespaces/farcast-system/deployments: " +
				"403 Forbidden: Permission 'container.deployments.list' denied for Farcast-Reader-1A2B3C4D@Proj-Atlas.iam.gserviceaccount.com " +
				"on resource projects/proj-atlas/locations/europe-west4/clusters/farcast-atlas; " + msgReaderIAMRefused}
			in.Apps = appsInput{Problem: forbidden, Meter: meterInput{Problem: forbidden}}
			in.Spend = spendInput{Problem: &sectionProblem{Kind: kindClusterRejected, Message: "kube: GET " +
				"/api/v1/namespaces/farcast-system/configmaps/technocore-checkpoint: 500 Internal Server Error: an error on the server " +
				`("unable to authorize ` + readerEmail("atlas", "proj-atlas") + `: context deadline exceeded") has prevented the request from succeeding`}}
			in.Policy = policyInput{Problem: &sectionProblem{Kind: kindUnauthorized, Message: "read the instance's egress policy: " +
				"kube: GET /api/v1/namespaces/farcast-system/configmaps/fatline-policy: 401 Unauthorized: Unauthorized\n" +
				"the token presented for someone@work.example was refused"}}
			return in
		}},
		{"reader_missing", func(t *testing.T) worldInputs {
			// A connected instance with no reader: the cluster is not read,
			// and nothing is sent to it, while the tunnel sections read.
			in := healthyInputs(t)
			in.Meta.Reader = nil
			p := &sectionProblem{Kind: kindCredentialMissing, Message: `instance "atlas" has no reader identity; run 'farcast reader init atlas'`}
			in.Apps = appsInput{Problem: p, Meter: meterInput{Problem: p}}
			in.Spend = spendInput{Problem: p}
			in.Policy = policyInput{Problem: p}
			return in
		}},
		{"namespace_unread", func(t *testing.T) worldInputs {
			// A namespace Planck labelled that the kernel does not meter, so
			// the reader, bound only where the kernel meters (P3), may not
			// read it (P5): its group is marked, still alerted as unmetered,
			// and every other group is read. The mark names the remedy that
			// binds the reader there, metering it (namespaceRefused).
			in := healthyInputs(t)
			in.Apps.Namespaces = append(in.Apps.Namespaces, "lab")
			in.Apps.Unread = map[string]*sectionProblem{"lab": {Kind: kindForbidden, Message: "the workloads in lab: " +
				"kube: GET /apis/apps/v1/namespaces/lab/deployments: 403 Forbidden: deployments.apps is forbidden: User " +
				`"` + readerEmail("atlas", "proj-atlas") + `" cannot list resource "deployments" in API group "apps" in the namespace "lab"; ` +
				"the reader may read only farcast-system and the namespaces this machine records as metered: " +
				"run 'farcast kernel meter atlas lab', which meters lab and binds the reader there"}}
			return in
		}},
		{"removed_app_violation", func(t *testing.T) worldInputs {
			in := healthyInputs(t)
			in.Network.Snapshot.Violations = []shrike.Violation{{
				Severity: shrike.SeverityWarning, App: "worker", Namespace: "shop", Host: "queue.example", Port: "5671",
				Reason: event.ReasonNotInAllowlist, Count: 3,
				FirstSeen: vectorNow.Add(-30 * time.Minute), LastSeen: vectorNow.Add(-20 * time.Minute),
			}}
			return in
		}},
	}
}

// vectorBytes is a value exactly as the CLI prints it with -o json.
func vectorBytes(t *testing.T, r output.Result) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := (&output.Printer{Mode: output.ModeJSON, Out: &out, Err: &out}).Print(r); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// checkVector compares got against the committed vector, or rewrites it.
func checkVector(t *testing.T, dir, name string, got []byte) {
	t.Helper()
	checkVectorFile(t, dir, name+".json", got)
}

// checkVectorFile is checkVector for a file named whole.
func checkVectorFile(t *testing.T, dir, file string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", dir, file)
	if os.Getenv(updateVectorsEnv) != "" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v (run with %s=1 to write it)", path, err, updateVectorsEnv)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s differs from what the CLI now prints.\n got: %s\nwant: %s\nIf the change is deliberate, rerun with %s=1 and review the diff.",
			path, got, want, updateVectorsEnv)
	}
}

func TestWorldVectors(t *testing.T) {
	seen := map[string]bool{}
	for _, v := range worldVectors() {
		t.Run(v.name, func(t *testing.T) {
			if seen[v.name] {
				t.Fatalf("two vectors are named %q", v.name)
			}
			seen[v.name] = true
			doc := buildWorld(v.inputs(t))
			got := vectorBytes(t, doc)
			// The same inputs, built again, are the same bytes.
			if again := vectorBytes(t, buildWorld(v.inputs(t))); !bytes.Equal(got, again) {
				t.Fatalf("two builds from the same inputs differ:\n%s\n%s", got, again)
			}
			checkVector(t, "world", v.name, got)
		})
	}
}
