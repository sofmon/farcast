# Planck

> Compute abstraction — a cloud-agnostic layer over managed Kubernetes (GKE, EKS, AKS).

Planck is the module that turns "a cloud account" into "a running Kubernetes cluster," and later "a `./farcast` manifest" into "running workloads." It is FarCast's compute substrate: the only module that talks to a cloud's compute-control APIs, hidden behind one interface so the rest of FarCast never names a cloud.

This document specifies **Phase 1.2 — the first cloud provider adapter**: the `Provider` interface and one concrete implementation that can validate credentials, create a managed Kubernetes cluster with sensible defaults, wait for it to be ready, and destroy it. It also specifies the **optional capabilities** that have since joined that interface, the instance's own image registry ([ADR 0007](../docs/adr/0007-instance-owned-image-registry.md)) first among them. The manifest-to-workload translator (4.2), and the build and fetch Jobs beside it (4.2, 4.3), came later; each has its own section below.

> **Status.** Phase 1.2 — **implemented**. The cloud-agnostic `Provider` interface, the provider registry, and the **GKE Autopilot** adapter ([ADR 0003](../docs/adr/0003-gke-autopilot.md)) are built and green (`gofmt`, `go vet`, `go test -race`, `golangci-lint` all clean). The adapter is wired to the real Google Cloud SDK (`cloud.google.com/go/container/apiv1`, vendored): credential validation, cluster create (with readiness waiting) / status / delete (waits until the cloud reports the cluster gone — since 2026-10-08; it used to return on acceptance), all driveable through the `cmd/planck` harness. Client construction is lazy — `Open`/`New` is creds-free and credential resolution surfaces through `Validate` — and accepts only a service-account key (`option.WithAuthCredentialsJSON(option.ServiceAccount, …)`). The adapter provisions a **private control plane** (no public IP; IAM-gated DNS-based endpoint — [ADR 0004](../docs/adr/0004-private-control-plane.md)): it sets `ControlPlaneEndpointsConfig` (public off / internal on / DNS on) at create and returns the DNS endpoint, and whether this call created the cluster (`Created`). *(Since ADR 0023 M2.7, built 2026-11-18 to 2026-11-19, walked 2026-11-24. Until then it also returned a DNS-endpoint kubeconfig, with no embedded CA, which authenticated through a `gke-gcloud-auth-plugin` exec hook.)* Live cluster create/delete is covered by an opt-in integration test (`//go:build integration`, never run by `./check.sh`). The adapter also realizes the optional **`RegistryProvider`** capability ([ADR 0007](../docs/adr/0007-instance-owned-image-registry.md)) — the *instance's own image registry*: `EnsureRegistry` / `DeleteRegistry` / `RegistryToken` on **Artifact Registry**, a `farcast-<instance>` Docker repository in the instance's own project and region, with a repository-scoped `roles/artifactregistry.reader` grant for the cluster's node service account (since ADR 0024 M3b.11 the same role on the same repository is also granted to the instance's reader service account, through a third optional capability, `RegistryReaderAccess`, which only `farcast reader grant` and, since 2026-12-25, `farcast install`, under `--confirm` or after a terminal's yes, call) and short-lived push/pull tokens minted in-process. Its six admin calls are issued directly (`net/http` + `encoding/json`) while token minting and refresh stay inside the vendored `cloud.google.com/go/auth` for a key it is handed (since ADR 0024 M3b.9 farcast hands it, for its registry calls, a token source farcast's `kube` mints, which that library wraps and refreshes from, and since M3b.10 a key only in `install`), so the capability added **zero modules** — 31 vendored before and after. It is unit-tested over both of its seams (a fake `registryAPI`, a fake `http.RoundTripper`) plus an opt-in live ensure→grant→delete lifecycle behind the same `integration` tag. **Out of 1.2's scope, since shipped:** the manifest→K8s **translator** (4.2), wiring into `farcast install` (1.3), and cost monitoring/enforcement (TechnoCore, 4.1). **Still later:** the second/third providers (8.1).

---

## What Planck is — and isn't

**It is** the compute boundary. Planck wraps each cloud's managed-Kubernetes control API (GKE's `container`, EKS, AKS) behind a single `Provider` interface. Give it credentials and a cluster spec; it gives you back a ready cluster and the credentials to reach it. Every cloud-specific quirk — auth, regions, the shape of a "create cluster" call — lives inside an adapter and nowhere else. Cloud infrastructure an instance owns *around* its cluster — today the instance's own image registry ([ADR 0007](../docs/adr/0007-instance-owned-image-registry.md)) — arrives on the same boundary as an **optional capability**, so the rest of FarCast still never names a cloud.

**It is not** a Kubernetes reimplementation, an autoscaler, or a cost controller. Planck *provisions and tears down* clusters and (later) *translates* manifests into workloads. Watching resource usage, adapting CPU/memory/replicas, and enforcing the cost limit are **TechnoCore's** job ([`../technocore/README.md`](../technocore/README.md)). Planck provisions a low-cost cluster and then gets out of the way.

**It is not** where credentials live. Planck receives credentials, uses them, and returns cluster-access credentials to its caller. It never persists either. The `farcast` CLI is responsible for storing them locally under strict permissions ([`../farsight/cli/README.md`](../farsight/cli/README.md), phase 1.3). The same holds for the image-registry credential the optional capability mints: short-lived, handed back, used in-process, written down nowhere.

This single-responsibility framing follows directly from the [backend language strategy](../docs/adr/0002-backend-language-strategy.md): Planck's value *is* the cloud/K8s SDK it wraps, so it stays Go (first-party `client-go` and cloud SDKs), and it stays thin.

---

## Architecture & package layout

```
planck/
├── README.md                       ← this file
├── docs/                           ← deeper provider notes
├── planck.go (+ types.go)          ← PUBLIC: Provider interface, types, provider registry (Open/Register)
├── clusterreader.go                ← PUBLIC: optional ClusterReader capability: whether a create could take a cluster
├── registry.go                     ← PUBLIC: optional RegistryProvider capability — the instance's image registry
├── regions.go                      ← PUBLIC: a provider's catalogue of regions (RegisterRegions/RegionsOf), optional
├── providers/                      ← PUBLIC: blank-import to register the bundled adapters
│   └── providers.go
├── cmd/
│   └── planck/
│       └── main.go                 ← thin manual harness: validate / create / delete a cluster
└── internal/
    ├── providers/                  ← cloud adapters (one per cloud)
    │   └── gke/                    ← GKE adapter (first); EKS, AKS later
    └── translator/                 ← empty: the translator shipped public, as translate/ (4.2), beside build/ (4.2) and fetch/ (4.3)
```

The package wiring is the [`database/sql`](https://pkg.go.dev/database/sql) pattern, which is exactly what "make the second provider easy to add" calls for:

- **`planck`** (root, public) declares the `Provider` interface, the shared types, the optional `RegistryProvider` capability, and a small provider registry: `Register(name, factory)`, `Open(name, cfg)`, `Providers()`. It imports **no** adapter, so it stays a dependency-light leaf that any module (the CLI, TechnoCore) can import for the types.
- **`planck/internal/providers/gke`** implements the adapter and self-registers in its `init()`. It imports `planck` for the interface and types. Keeping adapters `internal` means no other module can construct a cloud client directly — everyone goes through `planck.Open`.
- **`planck/providers`** (public) does nothing but blank-import the bundled adapters so they register:

  ```go
  package providers

  import _ "github.com/sofmon/farcast/planck/internal/providers/gke"
  ```

  A composition root (the `cmd/planck` harness now, the `farcast` CLI in 1.3) imports `planck` for the API and blank-imports `planck/providers` to light up the bundled clouds. Adding a provider = one new `internal/providers/<cloud>` package + one line here.

---

## The Provider interface

The centerpiece. Cloud-agnostic, context-first, and small enough that a second cloud is a focused implementation effort.

```go
// Provider manages the lifecycle of a managed Kubernetes cluster on one
// cloud. Every method honours ctx for cancellation and deadlines; cluster
// operations are minutes-long, so callers pass a ctx with a generous timeout.
type Provider interface {
	// Name is the provider's stable identifier, e.g. "gke".
	Name() string

	// Validate confirms the configured credentials are usable and carry the
	// permissions Planck needs. It creates nothing.
	Validate(ctx context.Context) error

	// CreateCluster provisions a cluster from spec and blocks until it is
	// ready to accept workloads. If a cluster with the same name and location
	// already exists, it returns that cluster rather than failing. A provider
	// that cannot hold a cluster to FarCast's isolation — the GKE adapter's
	// system-only logging (ADR 0019) — returns an error, not the cluster.
	CreateCluster(ctx context.Context, spec ClusterSpec) (*Cluster, error)

	// ClusterStatus reports the current state of the referenced cluster.
	ClusterStatus(ctx context.Context, ref ClusterRef) (ClusterStatus, error)

	// DeleteCluster tears the cluster down and blocks until the cloud reports
	// it gone, or the context ends — then it says the delete is still running.
	// Deleting an absent cluster is not an error (idempotent cleanup).
	DeleteCluster(ctx context.Context, ref ClusterRef) error
}
```

### Supporting types

```go
// ClusterSpec is a cloud-neutral description of the cluster to create. Most
// fields are optional; Planck fills sensible defaults.
type ClusterSpec struct {
	Name     string            // DNS-label, required
	Location string            // provider-specific (GKE region); default applied if empty
	Version  string            // optional Kubernetes version; provider default if empty
	Labels   map[string]string // optional cloud resource labels
	NodeServiceAccount string // required: the instance's dedicated node account (ADR 0024, D4); empty is refused
}
// Note: there is no node-count or machine-size field. FarCast provisions GKE
// Autopilot clusters (ADR 0003), where Google manages nodes and compute is
// auto-provisioned from Pod requests. A future Standard or EKS adapter would
// introduce an optional node-pool spec behind the same Factory.

// ClusterRef identifies a cluster for status/delete.
type ClusterRef struct {
	Name     string
	Location string
}

// Cluster is a provisioned cluster and where to reach it. It carries no
// credential: the caller reaches the endpoint with its own.
type Cluster struct {
	Ref      ClusterRef
	Status   ClusterStatus
	Endpoint string // Kubernetes API server endpoint
	// SystemLogsOnly is set by a provider that has read the cluster back and
	// found it configured to send the cloud's logging service only the
	// provider's mandatory system logs — not applications' stdout and stderr.
	// That is the provider's word about its configuration, not an observation
	// of what it sends; M2's walk found it honoured on Autopilot (ADR 0019). False
	// means not verified, not merely "off".
	SystemLogsOnly bool
	// Created is set by a provider whose CreateCluster created the cluster in
	// that call, and false when it found one already under the name (ADR 0023
	// M2.7). Its zero value fails closed.
	Created bool
}

type ClusterStatus string

const (
	StatusProvisioning ClusterStatus = "provisioning"
	StatusRunning      ClusterStatus = "running"
	StatusDeleting     ClusterStatus = "deleting"
	StatusError        ClusterStatus = "error"
	StatusUnknown      ClusterStatus = "unknown"
)
```

### Provider registry & configuration

```go
// Factory builds a Provider from its configuration.
type Factory func(cfg Config) (Provider, error)

// Config carries credentials and account scoping. Fields are interpreted per
// provider — see each adapter's section.
type Config struct {
	Credentials []byte            // a service-account key JSON; beside it Tokens TokenSource and Ambient bool (ADR 0024 M3b.4): exactly one is given, which Check holds
	Project     string            // GCP project ID / AWS account context
	Location    string            // default region or zone
	Extra       map[string]string // provider-specific options
}

func Register(name string, f Factory)                // called by adapters' init()
func Open(name string, cfg Config) (Provider, error) // construct a registered provider
func Providers() []string                            // registered provider names
```

`Open` returns a clear error listing the registered providers when `name` is unknown — and a reminder to blank-import `planck/providers` if the list is empty.

---

## Lifecycle

**Validate** — a cheap, side-effect-free permission probe (e.g. list clusters in the project/region). It runs before any create so the operator learns about bad credentials or missing IAM permissions immediately, not three minutes into a provisioning attempt. In the install flow this is what fails fast. *(2026-12-19, ADR 0024 M3b.14, built offline, not walked: `farcast install` runs it before its cost question, on the certificate route as the instance's reader once the setup has verified, and on fallback 3 as the Google-made key's writer once that key has read the project's number, so nothing billable is made before it passes.)* *(2026-12-21, M3b's install walk: walked on the certificate route: `farcast install` listed the project's clusters as the instance's reader, once the setup had verified, before its cost question. Fallback 3 was not walked.)* *(2026-12-25, the install wizard's W5c, walked 2026-12-27 at a terminal: on the certificate route only an `install` under `--yes` still runs it. One that asks at a terminal makes a plan first, whose `ReadCluster`, below, takes its place.)*

**CreateCluster** — fills defaults, issues the create call for an **Autopilot** cluster, then polls until the control plane reports `RUNNING` (or `ctx` expires); with Autopilot there is no node pool to size or wait for — compute is provisioned later from workload requests. It is effectively idempotent: an existing cluster with the same `Ref` is returned rather than duplicated — but only if it passes the same read-back as a new one ([ADR 0019](../docs/adr/0019-what-the-cluster-tells-its-provider.md)): a cluster that does not read back as system-only logging is an error, never a returned cluster, and is left for `farcast release`. A cluster that passes is returned with `SystemLogsOnly` set; an adapter that does not do the read-back leaves it false, which install records as *not verified*. On success it returns the control plane's **DNS endpoint** ([ADR 0004](../docs/adr/0004-private-control-plane.md)), with `Created` true only when this call created the cluster. When it is not set, `farcast install` warns that it did not create the cluster and cannot tell what else wrote to it *(since ADR 0023 M2.9a, built 2026-11-20, not walked; from M2.7 the warning named `farcast migrate`, and install recorded only a cluster it created as written with server-side apply)*. *(Until ADR 0023 M2.7 it also returned a kubeconfig that targets the endpoint.)*

**ClusterStatus** — maps the cloud's native status enum onto `ClusterStatus`, so callers (and TechnoCore later) reason in FarCast terms.

**DeleteCluster** — issues the delete and **waits until the cluster is gone**: it polls the delete operation to completion and then confirms the cluster is absent, the counterpart of create's readiness wait. A cluster already `STOPPING` is waited on rather than deleted twice, and a context that ends first returns an error saying the delete is still running rather than claiming success. *(Until 2026-10-08 it returned on the cloud's acceptance, and `farcast release` removed the local record while GKE still reported `STOPPING` — and billed — for minutes.)* Deleting an already-absent cluster succeeds silently, so `farcast release` (1.4) and failed-install cleanup are safe to re-run; `release` bounds the wait at 15 minutes and keeps the instance record if it runs out.

All four honour `ctx` for cancellation and deadlines (create's readiness polling is minutes-long): a cancelled install or a `farcast` Ctrl-C propagates down and aborts the cloud operation's polling promptly.

**ReadCluster** is an optional capability beside those four, `ClusterReader`, which callers type-assert. *(2026-12-24, the install wizard's W4, [design](../docs/design/install-wizard-design.md) 5.6, built offline, walked 2026-12-27 at a terminal with no cluster there.)* It takes the spec a create would take, refuses what `CreateCluster` refuses in the same words, and makes one read of the cluster under that name in the spec's region. It says what a create would do with it: make one (`absent`), take it as it is (`adoptable`), wait for it and then check it (`starting`), refuse it (`failed`, `other` for other logging, or, since 2026-12-30, for a running cluster that reports no node account, which says nothing of whose it is, or, since 2026-12-25, `foreign` for a cluster whose nodes run as another account than asked: while it is still being created or changed a create waits before it refuses), or wait on a cluster that is being deleted (`stopping`; a create ends with an error once it is gone) or whose status the adapter does not know (`unknown`), with fixed words for the last five that quote nothing the cloud sent. `CreateCluster`'s refusal of a foreign one that was there before the call matches `ErrClusterForeign`, and so does the end of its wait for one, since a caller must not advise to delete it as its own. The refusal of any cluster that was there before the call matches `ErrClusterFound` *(since 2026-12-30, built offline)*: it says only that this call did not make it. One that the call itself made gets neither, whatever it reads back as, since its caller would leave it to bill. In the gke adapter one function decides this for `CreateCluster`'s readiness wait and for `ReadCluster`, so a plan and a create cannot disagree about the same reading; the cluster can still change between the two. A refused read keeps the client's words and gRPC code, and matches `ErrReadForbidden` or `ErrReadUnauthorized`. `farcast install --plan` and `--confirm`, and since 2026-12-25 an `install` that asks at a terminal on the certificate route, make this read as the instance's reader, where one under `--yes`, or with a Google-made key, runs `Validate`. *(2026-12-27, the terminal walk: read twice, before the question and after the yes, with no cluster there [inf]. The new cluster, seen from Cloud Shell, named the setup's node account while it was `PROVISIONING` and when it was `RUNNING`, and never another.)*

---

## The instance image registry — an optional capability

Kubernetes has exactly one native way to get code into a Pod: the kubelet pulls an image from a registry. [ADR 0007](../docs/adr/0007-instance-owned-image-registry.md) settles *which* registry — **the instance's own, in the instance's own cloud project** — so nothing the cluster runs comes from a feed a third party controls. Creating and destroying that registry is cloud-control work, which is exactly Planck's boundary; building the images that go into it is not, and stays in the CLI ([`../farsight/cli/README.md`](../farsight/cli/README.md)).

**A word on the name.** "Registry" is overloaded in this package. `Register`/`Open` above are the **provider registry** — which adapters exist. This section is about the **instance image registry** — where one instance's container images live. The two never meet, and the code and these documents say "instance registry" or "image registry" whenever they mean the second.

It is an **optional capability**, not a fifth `Provider` method: callers type-assert it.

```go
// RegistryProvider is an optional Provider capability: the per-instance
// container image registry the instance owns (ADR 0007).
type RegistryProvider interface {
	// EnsureRegistry idempotently creates the instance's registry and grants
	// the cluster's nodes read access to it. Safe to call repeatedly.
	EnsureRegistry(ctx context.Context, spec RegistrySpec) (*Registry, error)

	// DeleteRegistry removes the registry and everything in it. Deleting an
	// absent registry is not an error (idempotent teardown).
	DeleteRegistry(ctx context.Context, ref RegistryRef) error

	// RegistryToken mints a short-lived credential for pushing to and pulling
	// from the instance's registry.
	RegistryToken(ctx context.Context) (RegistryToken, error)
}

// ErrRegistryUnsupported is what a caller reports when the assertion fails.
var ErrRegistryUnsupported = errors.New("planck: provider does not support an instance registry")
```

And the supporting types:

```go
// RegistrySpec describes the registry to ensure.
type RegistrySpec struct {
	Name     string            // instance name; the registry is named for it
	Location string            // region; the provider default applies if empty
	Cluster  ClusterRef        // the cluster whose nodes must be able to pull
	Labels   map[string]string // optional cloud resource labels
	NodeServiceAccount string // required: the nodes' account, which the pull grant names; empty is refused
}
// RegistryRef identifies a registry for teardown.
type RegistryRef struct {
	Name     string
	Location string
}

// Registry is an ensured instance registry.
type Registry struct {
	Ref    RegistryRef
	Prefix string // image-path prefix, e.g. us-central1-docker.pkg.dev/proj/farcast-x
	Puller string // principal granted pull access, recorded for transparency
}

// RegistryToken is a short-lived registry credential. Password is sensitive —
// String() renders it redacted.
type RegistryToken struct {
	Username string
	Password string
	Expiry   time.Time
}
```

Why this shape:

- **Optional, so a cloud that cannot host images is still a perfectly good `Provider`.** A caller that needs the registry asserts `p.(RegistryProvider)` and reports `ErrRegistryUnsupported` when the assertion fails; a caller that merely *would have used* one skips it. Making it a fifth `Provider` method instead would have made every future adapter owe an image registry before it could compile a cluster.
- **Three methods, and the contract is a *prefix*.** What `EnsureRegistry` hands back is `Registry.Prefix` — a per-instance image-path prefix — plus, on demand, a credential for it. Deliberately *not* "one Artifact Registry repository object": ECR is repo-per-image with no single container resource, so the second provider (8.1) can realize the same prefix differently and no caller changes a line. Everything *below* the prefix is convention rather than interface (`system/<component>` for FarCast's own images, `app/<deployment>/<app>` for Phase 4 apps), and everything to do with the images themselves — resolving a digest, building, pushing — belongs to the CLI's OCI client, not here. *(2026-11-20, ADR 0023 M2.8, built 2026-11-19 to 2026-11-20, walked 2026-11-24: still three. What the registry grants is read through a second optional capability, `GrantReader` ([decision 5](#decisions)).)* *(2026-12-16, ADR 0024 M3b.11, built offline, not walked: still three. The instance's reader is granted its read of the repository, and that read checked, through a third optional capability, `RegistryReaderAccess`, whose `GrantRegistryRole` binds a role for one service account and whose `RegistryReadable` reads the repository itself; `EnsureRegistry` calls neither.)* *(2026-12-21, M3b's install walk: walked: `farcast reader grant` granted the reader its read of the repository as the writer, and read the repository back as the reader, by a terminal yes and by `--confirm`.)*
- **Idempotent at both ends, because the callers repeat.** `farcast install` ensures once, after the cluster; every later command that deploys or mirrors a system image re-ensures, since ADR 0024 M3b.9 only after its consent, and a reconnect, or a `connect` or `redeploy` with `--fatline-image` that deploys FatLine alone when the registry its record names cannot be read, not at all, so an instance whose record names no registry converges on its next consented first `connect` or resume, `redeploy`, `kernel deploy` or `storage deploy` instead of failing later as an unexplained `ImagePullBackOff`; `farcast release` deletes the registry before removing local state — the same destroy-the-cloud-resource-before-the-record discipline the cluster gets. An already-present registry is success on ensure; an absent one is success on delete. *(2026-12-18, ADR 0024 M3b.13, built offline, not walked: no command ensures the registry of an instance being released: `toolchain`'s mirror, `kernel deploy` and `storage deploy` refuse a record at status `deleting`, as `connect` and `redeploy` already did, and the ensure itself reads the record from disk once more before the adapter opens, refusing one being released or gone.)* *(2026-12-21, M3b's install walk: once the walk's repository was deleted by hand (F3, below), `farcast release`'s rerun found it absent and went on, an absent one being success on delete. The refusal of an ensure at `deleting` was not walked.)*
- **The token is a credential, not a config value.** It is minted per call, short-lived, and never persisted by Planck; `RegistryToken.String()` renders the password as `<redacted N bytes>`, the same treatment `Cluster.Kubeconfig` got until ADR 0023 M2.7, and for a sharper reason — a push credential for the instance's registry is a foothold on everything the cluster runs.

---

## The translator — `./farcast` → workloads (Phase 4.2)

[`translate.Render`](translate/) turns a parsed manifest into an apply stream: one Namespace, then a Secret, ConfigMap, NetworkPolicy, Deployment and Service for each app. Each policy comes before the workload it guards, so a stream stopped part-way never leaves pods running without their policy. It renders plain YAML, like every other module's deploy package, and knows nothing about how the images were built — [ADR 0010](../docs/adr/0010-application-image-builds.md) settles that separately, and the translator simply refuses anything that is not digest-pinned.

### What it refuses

A translation that guessed would deploy something other than what was built, so the refusals are the load-bearing part: an app with no image, an image carrying a tag rather than a digest, a duplicate app name, a name that is not a DNS label, a name that YAML does not read as text (`on`, `no`, `true`, `12`), an application name that begins with `farcast-`, a missing origin, and a namespace that is `farcast-system` or `kube-*` — FarCast's own components live in one and [ADR 0003](../docs/adr/0003-gke-autopilot.md) puts the others out of bounds. The manifest parser refuses such words and the `farcast-` prefix too; a deployment and its namespace may begin with `farcast-`.

### Three labels that are not decoration

Every workload **and every pod template** carries `app.kubernetes.io/managed-by: farcast` and `farcast.sofmon.com/tier: app`.

Both halves matter, and the pod half is the one that is easy to miss: a controller does not copy its own labels onto the pods it creates, and TechnoCore meters *pods*. The 4.1 validation walk found exactly this failure on a live cluster — the kernel reconciled cleanly, reported `pods=0`, and would have metered `$0` for the life of the instance while every log line looked healthy. The tier label matters for the opposite reason: an unclassified workload is *protected* from a cost shutdown, so an app missing it cannot be stopped by the mechanism deployed to stop it.

The third is on the pod template **alone**: `farcast.sofmon.com/origin`, a digest that says which repository the application came from ([ADR 0026](../docs/adr/0026-publishing-an-application.md) decision 3, [`concourse/routes`](../concourse/routes/)). The policy that will admit visitors to a published application selects pods by it, so different code under the same name gets none. It is never in the Deployment's selector, which cannot change once it exists, nor in a Service's.

### Deny-by-default, made real

Each app gets a NetworkPolicy with both `Ingress` and `Egress` types. Ingress is its own deployment only. For an application the operator publishes, a second policy will add the visitors' entrance, on the port of the app's door only (below). Whatever answers on port 8080 may then be made public by the operator. Egress is DNS, FatLine's forward proxy, and — when storage is wired up — the keyholder, and nothing else. An application that is given AI also gets AllThing's data port and the five `FARCAST_AI_*` variables that go with it; one that is not gets neither. Nothing gives an application AI before phase 6.3.

That is what turns [ADR 0005](../docs/adr/0005-fatline-data-plane-ingress.md)'s boundary from advisory into structural: an application that ignores `FARCAST_FATLINE_PROXY` does not reach the internet by another route, it fails. Services are `ClusterIP` and never `LoadBalancer` for the same reason — an instance has one point of presence for the operator, and will have one for the public if something is published, and a translator that published apps directly would hand each one a way around the boundary and a standing bill nobody approved.

### Where translated apps differ from FarCast's own workloads

Deliberately, in three places. Applications get **no `runAsNonRoot`** (Autopilot permits root, and requiring otherwise would reject a large share of ordinary images for a property FarCast cannot supply on the operator's behalf) and **no `readOnlyRootFilesystem`** (applications write to `/tmp`). What is *not* relaxed is `allowPrivilegeEscalation: false`, dropping all capabilities, and the `RuntimeDefault` seccomp profile — none of which stops an ordinary application from running.

They also get **no Kubernetes identity at all**: `automountServiceAccountToken: false` and no ServiceAccount. An app talks to FarCast's services over the network with what is in its ConfigMap; a projected token would be the difference between an application compromise and a cluster compromise.

Every application is expected on **port 8080**, at every address of its Pod. Its Service leads to that port and to no other of the application's; nothing maps a low port to it.

### The app's door in a published application's Pod

*Built offline for [ADR 0026](../docs/adr/0026-publishing-an-application.md) P1, and only the rendering. The door's program and its image do not exist yet, the visitors' entrance does not either, and no command publishes an application. So nothing here can open an application to the internet.*

`Config.Doors` names the applications that are published. Such an application is rendered as before, and gets:

- **a second container, `farcast-door`,** after its own: 25m and 64 MiB, with a memory limit of 128 MiB, on port 10443. It is to end the visitor's TLS session and pass the request on to port 8080 inside the Pod. It is an ordinary container and not an init container that restarts, because the kernel would miss the cost of one;
- **its own keys, and nobody else's.** The door alone mounts the site's certificate, its own key and its rules. It is given no egress credential, no storage identity and no Kubernetes token, and the application cannot read what it mounts. All three are required: a new Pod does not start while one is missing, so an update then leaves the old Pod serving;
- **a readiness check,** which the door runs. No other application has one;
- **an orderly stop:** the door waits 5 seconds and the application 20;
- **a second port on its Service.**

An application's Deployment and Service come from one template, so `run` renders the same bytes as `publish` and `redeploy` will but for the number of copies: [`translate.RenderWorkload`](translate/) renders these two alone, and can leave that number out. An application the kernel stopped should then stay stopped, which no test against a real API server has shown yet. One whose number nobody but farcast set goes to 1, which is Kubernetes' default.

A published application also has objects of its own beside it. This package renders three and names all five: the policy that admits the visitors' entrance (`RenderEntrancePolicy`), a second Service that also lists Pods that are not ready (`RenderDoorService`), and the empty Secret that the certificate renewer is to fill (`RenderCertificateSecret`). The Secret with the door's key and the ConfigMap with its rules come with `publish`. Nothing applies any of them yet. Their names begin with `farcast-`, so they cannot meet an application's, and a published application's own name may have at most 50 characters.

---

## The build Job — Containerfile → image, inside the instance (Phase 4.2)

[ADR 0010](../docs/adr/0010-application-image-builds.md) chose to build applications *inside* the instance rather than on the operator's machine, so that running and updating software is not tied to one prepared laptop. [`build.Render`](build/) is that decision's workload: a ServiceAccount, a NetworkPolicy, and an ephemeral Job.

### The one place FarCast cannot copy its own hardening

Every other FarCast container gets `readOnlyRootFilesystem: true` and drops all capabilities. The builder gets neither, and both exceptions are load-bearing rather than lax:

- **No read-only root.** Kaniko builds by extracting image layers into its *own* root filesystem and running the Containerfile's steps against them. A read-only root does not make it safer; it makes it non-functional.
- **Capabilities dropped, then added back one at a time** — `CHOWN`, `DAC_OVERRIDE`, `FOWNER`, `FSETID`, `SETGID`, `SETUID`, `MKNOD`, `SYS_CHROOT`. Every one is in Autopilot's permitted set ([ADR 0003](../docs/adr/0003-gke-autopilot.md)); a capability outside it makes the Pod inadmissible, so the test checks membership rather than trusting the list.

**Kaniko never asks for privileged mode.** That is the whole reason an in-cluster builder is possible on Autopilot at all, and it is what ADR 0010's first draft got wrong.

### What a build may reach — and why it is coarser than an application's

A build is the one FarCast workload that runs code the *operator* wrote rather than code FarCast compiled, so its egress is what an untrusted Containerfile can reach. It is denied all ingress — it serves nothing — and allowed DNS plus outbound TLS, with the cluster's own ranges and link-local excluded so a Containerfile cannot reach another pod, a Service, or the cloud metadata server.

**This is a bound, not a boundary, and the difference matters.** Kubernetes NetworkPolicy cannot express a hostname, so a build can reach any public address on 443 — where an *application* is confined to FatLine's proxy and its manifest's declared hosts. A build is therefore less contained than the thing it produces. Narrowing it needs a hostname-aware path (routing the build's egress through FatLine), which is not what 4.2 does.

### Bounded, one-shot, and reported back

`backoffLimit: 0` — a Containerfile that does not compile does not compile twice, and retrying spends money to reach the same error. `activeDeadlineSeconds` bounds a hung build, which is a cost control first: Autopilot charges the whole request whether it is used or not. `ttlSecondsAfterFinished` deletes the Job once its logs have had time to be read.

The digest Kaniko pushed comes back through `--digest-file=/dev/termination-log`, which Kubernetes surfaces in the Pod's status — so the caller reads it from the API server without parsing logs or mounting a volume. It is then resolved and pinned before deployment ([ADR 0007](../docs/adr/0007-instance-owned-image-registry.md) decision 4).

### What the caller still has to supply

- **A digest-pinned builder image.** There is deliberately no default: Kaniko was archived by Google in June 2025 and continues as a Chainguard fork, so the pinned reference is a recorded constant to be reviewed rather than a digest this package invented.
- **The push grant.** The `farcast-builder` ServiceAccount needs `roles/artifactregistry.writer` on the instance's repository, through Workload Identity — the same shape [ADR 0008](../docs/adr/0008-in-cluster-key-delivery.md) decision 8 uses for the keyholder's bucket. It is printed for the operator and never applied by FarCast. The CLI could apply it, since it already changes that repository's policy for the nodes' pull access; the reason is what the grant is for. The builder runs the operator's own Containerfile, so push access lets code FarCast did not write put images into the one registry the instance runs from, a decision for a human, once. *(2026-11-20, ADR 0023 M2.8, built 2026-11-19 to 2026-11-20, not walked: the grant names the builder's ServiceAccount by the uid the API server gave it, not by its namespace and name, a principal every FarCast instance in the project shares. `farcast build`'s and `farcast run`'s deploy plans state its state, read from the repository's own IAM policy with the installer's key, and never apply it; the printed commands add the uid binding, then remove the shared one. The uid member is [unverified] until the M2 walk.)* *(2026-11-24, ADR 0023's M2 walked: Artifact Registry honours the uid member for a push. With the add run in Cloud Shell, the repository's policy held the uid member and no shared one, both runs' builds pushed by digest, and a build started before the grant settled was refused at Kaniko's push-permission check ([its Results](../docs/runbooks/adr-0023-m2-walk.md#results)).)* *(2026-12-16, ADR 0024 M3b.11, built offline, not walked: the plans now read that policy as the instance's reader, where `farcast reader grant` has granted it the registry, as the writer under `--yes` or after the yes of a terminal run on a record that names no reader, and otherwise not at all, the state then unknown; with no project number in the instance's record, which `farcast install` records since M3b.14, nothing is read and the printed commands read the number into `PROJNUM`.)* *(2026-12-21, M3b's install walk: the reader, granted the registry, was refused the repository's IAM policy, status 7 (N3), so `build`'s plan and `run`'s deploy plan read the push grant `unknown`; the grant was added by hand, and `run`'s builds pushed by digest under the builder's uid member.)*
- **A repository-scoped, read-only Git credential**, when the repository is private. It reaches the builder as environment from a Secret and never as an argument — arguments are visible in `kubectl describe`. A public repository needs no credential and none is rendered.

---

## The fetch Job — reading the manifest, inside the instance (Phase 4.3)

[ADR 0010](../docs/adr/0010-application-image-builds.md) decision 6 puts the manifest read inside the instance too, and decision 11 explains why it needs a workload of its own: Kaniko's executor image is built from `scratch` — no shell, no `git` — and it clones only *as part of* building, which is after the moment the operator has to approve. [`fetch.Render`](fetch/) is that read: a ServiceAccount, a NetworkPolicy, and an ephemeral Job that clones at a ref, prints the manifest on stdout, and reports the resolved commit and a digest of the file it parsed through the Pod's termination message.

### It is deliberately weaker than the build next door

The two Jobs sit in the same namespace and differ in exactly the ways that matter:

| | build | fetch |
|---|---|---|
| ServiceAccount | `farcast-builder`, with a Workload Identity grant that writes to the registry; since ADR 0023 M2.8 (built 2026-11-19 to 2026-11-20, not walked) made by `farcast kernel deploy` and by each build, and granted by its uid ([unverified] until the M2 walk) *(2026-11-24, ADR 0023's M2 walked: `kernel deploy` made it before any build, and the registry honoured the uid grant for each push.)* | `farcast-fetcher`, with no grant at all |
| Metadata server (`169.254.169.254`) | allowed on port 80 — it must mint a push token | **blocked**; link-local is excluded with no carve-out |
| Root filesystem | writable, because Kaniko unpacks layers into it | read-only; the clone lands on an `emptyDir` |
| Capabilities | eight, added back one at a time | all dropped, none added |

A fetch pushes nothing, so the one concession the builder needs is one this workload does not get.

### Two channels, so truncation is detectable

The manifest travels on the Job's stdout and its digest travels in the Pod's status. The caller hashes what arrived and compares. That catches a log that was truncated or rotated — bytes that parse perfectly and are not what the instance read. It is **not** a defence against a dishonest instance, and [ADR 0010](../docs/adr/0010-application-image-builds.md) decision 6 says plainly that the gate never was one.

### The commit closes the gap the split opens

Reading and building are two clones, so a branch that moves between them would mean the operator approving one tree and the instance building another. The fetch reports the **resolved commit SHA**, and `farcast run` passes that to the build instead of the branch name.

### What the caller still has to supply

- **A digest-pinned, git-capable image**, for the same reason the builder has no default. The fetcher decides which bytes the approval gate shows, so a tag resolved fresh on every run is a reviewer nobody reviewed.
- **The same Git credential the build uses**, when the repository is private. One Secret, read through a `GIT_ASKPASS` helper rather than a URL — a token in the URL would need encoding to survive its own punctuation, would appear in git's error output, and would be visible in the process table. *(2026-11-20, ADR 0023 M2.8, built that day, not walked: `farcast git-credential set` writes that Secret into `farcast-system`, under the keys both Jobs read, and `git-credential rm` deletes it.)*

Nothing the operator typed is ever rendered *into* the read script: the repository, the ref and the manifest path reach the shell as environment variables, and `Render` refuses values carrying quotes, backslashes, `$`, backticks or control characters.

---

## First adapter: GKE Autopilot

The first cloud is **Google Kubernetes Engine in Autopilot mode** — decided in [ADR 0003](../docs/adr/0003-gke-autopilot.md) after a cost, egress-security, and in-cluster-control analysis. Google manages the nodes; FarCast pays per running Pod request; and the deny-by-default network boundary is enforced by always-on NetworkPolicy rather than privileged containers. Cluster creation is a single call against one mature first-party Go SDK, with no VPC/IAM/node-group scaffolding to stand up first.

- **Auth.** A `Config` names exactly one credential, which `Config.Check` holds and `New` checks before anything is sent (ADR 0024 M3b.4, built 2026-11-30): `Credentials`, a service-account key JSON, which every client loads as a service account and nothing else; `Tokens`, a neutral `TokenSource` (`Token(ctx) (string, time.Time, error)`), which gke wraps as the vendored `auth.Credentials` for the cluster client's gRPC calls and the registry's HTTP transport, refusing an empty token or a zero expiry; or `Ambient`, the machine's Application Default Credentials (ADC), the `gcloud` login or `GOOGLE_APPLICATION_CREDENTIALS`, which only the planck harness without `--credentials` sets: farcast never does, and a blank key is refused rather than taken as ADC. Since ADR 0024 M3b.9 farcast opens planck with `Tokens`, a role's token source, in `release` since ADR 0024 M3b.10 and in `install` since M3b.14, so no farcast open passes `Credentials`. The cluster client also refuses a token source while `GOOGLE_API_GO_EXPERIMENTAL_DISABLE_NEW_AUTH_LIB` reads true, under which the library would ignore it for ADC. `ClusterSpec.NodeServiceAccount` and `RegistrySpec.NodeServiceAccount` name the nodes' dedicated account: the create request carries it in the autoprovisioning defaults, a cluster whose nodes read back as another is refused, and the pull grant names it; since M3b.14 an empty one is refused before anything is sent, and the project's default compute account is never used. `Config.Project` is the GCP project ID.
- **What Planck creates.** A regional **Autopilot** cluster (`Autopilot{Enabled: true}` on the GKE `Cluster` resource), which comes with GKE Dataplane V2 and Kubernetes NetworkPolicy **always on and undisablable** — the substrate FarCast's egress boundary relies on. No node count, machine type, or node pool is specified; Autopilot provisions compute from Pod requests at deploy time.
- **Control-plane network isolation ([ADR 0004](../docs/adr/0004-private-control-plane.md)).** The control plane is **private**: the public IP endpoint is **off**, the internal (VPC) endpoint is **on**, master authorized networks **on with an empty allowlist** (GKE requires it whenever the public endpoint is off, and it does not gate the DNS endpoint), and the IAM-gated **DNS-based endpoint** is **on** for external operator access — set via `Cluster.ControlPlaneEndpointsConfig` (`IpEndpointsConfig{EnablePublicEndpoint:false, Enabled:true, AuthorizedNetworksConfig:{Enabled:true}}`, `DnsEndpointConfig{AllowExternalTraffic:true}`). There is no internet-facing control-plane IP; `farcast` reaches the cluster through the DNS endpoint + IAM (`container.clusters.connect`), and in-cluster components (TechnoCore) use the internal endpoint.
- **System-only logging ([ADR 0019](../docs/adr/0019-what-the-cluster-tells-its-provider.md)).** Every cluster is created with `LoggingConfig{ComponentConfig{EnableComponents: [SYSTEM_COMPONENTS]}}`, set unconditionally in `buildCluster`. GKE's default also collects WORKLOADS, and FarCast's own namespaces are not GKE "system" namespaces, so the default shipped every FarCast and application log line to the provider's Cloud Logging. Once the cluster is Running, the adapter reads the logging config back. Anything other than exactly SYSTEM_COMPONENTS — WORKLOADS, an unset config, an empty list, an unknown component — fails `CreateCluster`, and install records the instance as `error`. A cluster that passes is returned with `Cluster.SystemLogsOnly` set, and install records `cloud_logging: system`. There is no update path for an existing cluster. **Walked 2026-11-24 (the note at the end):** Google's documentation contradicts itself on whether Autopilot lets workload logs be left out, so a walk's install was the test. If Autopilot refuses, every install fails closed and the fallback is an operator decision (ADR 0019 decision 1). The read-back is the provider's word about its configuration; only the walk's count of container log entries shows its behaviour. *(2026-11-24, ADR 0023's M2 walked: Autopilot accepted it. Install succeeded and read back SYSTEM_COMPONENTS only, and Cloud Logging held 0 `k8s_container` entries from `farcast-system` and the application namespace from install on ([its Results](../docs/runbooks/adr-0023-m2-walk.md#results)).)*
- **Defaults.** GKE's default Kubernetes version and a default region; everything else is Autopilot-managed. The cost floor is low by construction (per-Pod billing, ~$37–51/mo at FarCast's baseline — see ADR 0003).
- **The catalogue of regions** *(built 2026-12-23 to 2026-12-24, offline)*. An adapter may register, beside itself, the regions a release of FarCast knows: each with its public name, place, country, continent, whole-degree coordinates, who the provider opens it to, and the time zones it is the nearest open region to. GKE's lists the 43 that offer Autopilot, Artifact Registry and Cloud Storage alike. It is compiled in and nothing fetches it, so a caller warns on a region outside it and never refuses one, and `CreateCluster` does not read it.
  - **A release updates it by hand:** read Google's pages again (Compute's regions, Artifact Registry's and Cloud Storage's locations, Autopilot on GKE's price list, Dammam's access page), edit `internal/providers/gke/regions.go` and its `AsOf`, with the count and the restricted list its tests hold, run the package's `TestRegionTimeZones` with `FARCAST_UPDATE_VECTORS=1` for the time zones, then the CLI's `install` vectors, and in FarSightKit their copy, the prototype's `InstallRegions.swift` and its tests' count.
  - The time zones are computed from the tz database's `zone.tab` and `tzdata.zi`, pinned under `testdata/tz`, and a test computes them again.
- **The instance's image registry ([ADR 0007](../docs/adr/0007-instance-owned-image-registry.md)).** The adapter realizes `RegistryProvider` on **Artifact Registry**. `EnsureRegistry` creates `farcast-<instance>` — Docker format, in the instance's region and project, carrying the instance's labels — and waits for the create operation to finish before touching IAM (a `setIamPolicy` on a repository the cloud has accepted but not yet materialised fails with a confusing `NotFound`); a repository that already exists is success, not a conflict. It then grants pull on that repository and returns the image-path prefix `<region>-docker.pkg.dev/<project>/farcast-<instance>` together with the principal it granted. `DeleteRegistry` blocks until the cloud has actually removed the repository — teardown that reports success on a merely *accepted* delete leaves billable storage behind with nobody watching it — and an absent repository is success. `RegistryToken` mints a ~60-minute OAuth2 access token from the same service-account key and returns it under the fixed username `oauth2accesstoken`: no `docker login`, no credential helper, no file on disk.
- **The pull grant is repository-scoped, and names the instance's own node account.** The role is `roles/artifactregistry.reader`, bound **on the one repository** and never on the project. Since ADR 0024 M3b.14 the member is `RegistrySpec.NodeServiceAccount`, the dedicated node account `farcast install` draws and its setup creates; an empty one, or one not of the configured project, is refused before anything is sent, and the adapter looks nothing up to find it. Until then the nodes ran as the *shared* Compute Engine default service account, so a project-level grant would have handed every workload in the project the instance's images. The binding is a read-modify-write of the repository's IAM policy at version 3 that preserves the etag and any conditional bindings, and skips the write entirely when the member is already there — so the ensure each consented command that deploys or mirrors a system image repeats (on every `connect`, a reconnect included, until ADR 0024 M3b.9) causes no policy churn. Nothing leaned on that default account's automatic project `Editor` grant either: it is org-policy-conditional and Google recommends disabling it, so a pull that depends on it works by accident and breaks on a hardened project. Deriving that account's email needed the project *number* (the cluster object reported its service account as the literal `default`), which the adapter looked up through Cloud Resource Manager (`projects.get`) until M3b.14.
- **Extra IAM and APIs.** Beyond the cluster pair (`roles/container.admin` + `roles/iam.serviceAccountUser`), the installer service account gains exactly one role: **`roles/artifactregistry.admin`** — the narrowest predefined role that can create a repository (`repoAdmin` cannot), and one that also carries the repository-level `setIamPolicy` the pull grant needs, so the stored credential never holds project-IAM power. The project-number lookup needs no new role; `container.admin` already carries project-get. The project must have `artifactregistry.googleapis.com` and `cloudresourcemanager.googleapis.com` enabled alongside `container.googleapis.com` — both are in the [Phase 1 runbook](../docs/runbooks/phase-1-validation.md). *(2026-12-19, ADR 0024 M3b.14, built offline, not walked: the setup `farcast install` shows makes these grants to the instance's own writer account, in place of an installer service account, `roles/iam.serviceAccountUser` on the instance's node account alone and never on the project, and enables those three APIs itself; fallback 3's Google-made key is a key of that writer account. The pull grant no longer looks the number up: only `install --google-made-key` reads it, once, as the writer.)* *(2026-12-21, M3b's install walk: walked: the setup's block, pasted in Cloud Shell, made these grants and enabled the APIs that were off, and the writer then created the cluster and the repository. `install --google-made-key` was not walked.)*
- **Dependency.** This introduces the Google Cloud Go SDK (`cloud.google.com/go/container/apiv1` and auth), vendored via `go mod vendor`. Its `Cluster` type supports Autopilot via the `autopilot` field and the private control-plane posture via `ControlPlaneEndpointsConfig` ([ADR 0004](../docs/adr/0004-private-control-plane.md)). It is the first non-stdlib dependency in the root module beyond the YAML parser, and exactly the kind of first-party cloud SDK ADR 0002 says Planck should ride.
- **The registry's admin calls are hand-issued REST; its auth is vendored.** Seven calls carry the whole capability — create the repository, get it, delete it, poll the resulting long-running operation, get and set the repository's IAM policy, and look up the project number — and each is issued with `net/http` + `encoding/json` against the versioned REST endpoint. Riding a client instead was measured, not assumed: the gRPC `apiv1` client adds thirteen modules, and Google's *generated* REST client (`google.golang.org/api/artifactregistry/v1`) — expected to be free, since that module is already vendored — adds one, because every generated client imports `internal/gensupport`, which imports `github.com/google/uuid` in non-test code. The budget for this feature was zero new modules in a binary that holds the operator's cloud credentials, and it held: 31 vendored modules before and after. What is deliberately *not* re-owned is auth. Credential resolution, token minting and refresh all stay inside the vendored `cloud.google.com/go/auth` — `httptransport.NewClient` owns the `Authorization` header, and `RegistryToken` hands out what that stack minted — which is precisely the part [ADR 0006](../docs/adr/0006-connect-bootstrap-kubectl.md) refused to hand-roll. A configured key is loaded as a service account *and nothing else*, so a credential file that is really an external-account configuration cannot redirect token minting at a URL of its author's choosing. Since ADR 0024 M3b.9 farcast hands the adapter a token source for its registry calls, and, from M3b.10, only `install` a key, until M3b.14, since when it hands none: the source is wrapped as the vendored `auth.Credentials`, so `httptransport` still owns the header and the refresh, but the minting is farcast's `kube` package's, the vendored 2LO over `kube`'s own client on the Google-made-key route and `kube`'s own exchange on the certificate route.

---

- **The repository must prove it is FarCast's, in both directions.** The registry is named after the instance, so the name could collide with a repository FarCast never created — and `farcast release` deletes this repository *and every image in it*. So a create that comes back `ALREADY_EXISTS` is followed by an inspect, and the delete path runs the same check first: the repository is adopted or removed only when its format is `DOCKER` and it carries the identifying labels install stamps on it (`managed-by: farcast`, `farcast-instance: <name>`). Anything else is refused with a message naming what does not match. An absent repository stays a success on the delete path, because teardown has to be idempotent. *(2026-12-21, M3b's install walk: the walk's instance name began with `farcast-`, so the repository was named as the instance, whole, and labelled with the whole name; the delete path read the instance back by trimming the prefix, expected the shorter name and refused, after `farcast release` had deleted the cluster, stranding the registry and the bucket (F3). The repository was deleted by hand in Cloud Shell after its label checks, and `release`'s rerun finished. planck is unchanged: since 9d45b75 `farcast install` refuses a name beginning `farcast-`, and every command refuses a record under one.)* *(2026-12-27: under a name that does not begin so, `farcast release` deleted the cluster, the repository and the bucket in one run, nothing by hand.)*

### What the cloud still sees: the cluster's own telemetry

Encryption in transit and at rest covers what FarCast's components *carry*. It does not cover what the cluster reports about itself to the provider that runs it. With system-only logging configured, this is what remains ([ADR 0019](../docs/adr/0019-what-the-cluster-tells-its-provider.md) has the sources):

- **System logs and Kubernetes Events**, in Cloud Logging's `_Default` bucket for 30 days unless the project changed it. They carry application names, image references, scheduling and scaling, OOM kills, probe failures and restarts. A keyholder replica passes its readiness probe only while unsealed, so a sealed replica's failed probes date the seal here.
- **The Admin Activity audit log**, in `_Required` for **400 days**, fixed, undeletable, and outliving `farcast release`.
  - Writes to **ConfigMaps and Secrets** are logged at *Metadata* level: name, namespace, time, caller and source, never the body. That covers FatLine's egress policy, the key pin, TechnoCore's cost ledger (`technocore-ledger`) and each `<app>-egress` Secret. So the provider can date every `run`, key rotation, pin change and keyholder deploy, and tell the operator from in-cluster callers, but it cannot read the content. `storage unseal`, a keeper's re-seed and the opening at the end of a whole `farcast install` write no Kubernetes object themselves. When one brings a sealed replica back to serving, its timing shows in readiness: the Events above, the metrics below and, very likely, this audit log's endpoint updates, which last longest. *(2026-11-24, ADR 0023's M2 walked: so they were: the ConfigMap writes, the key pin's create and update among them, and the Secret patches were in Admin Activity with no request or response body, each under its caller.)*
  - Writes to the built-in API groups (**Deployments, StatefulSets, Jobs, Pods, Namespaces, Services and NetworkPolicies**) are logged with the full object: application names, images, resource requests, and very likely every resize and cost stop. That includes literal values in two Jobs and their Pods: the fetch Job's `FARCAST_REPO`, `FARCAST_REF` and `FARCAST_MANIFEST` env, and the [build](build/) Job's Kaniko arguments, `--context=git://<repository>#<commit>`, `--context-sub-path`, `--dockerfile` and `--destination`. Until the follow-up ADR 0019 records moves both into Secret-backed values, the repository URL and the exact commit stay in every build Job's body for 400 days. *(2026-11-24, ADR 0023's M2 walked: not as written for farcast's own writes. Admin Activity kept no entry of farcast's server-side applies to these kinds, and no Job create: a probe kept the same apply sent as JSON and dropped it sent as YAML, which is what farcast sends (`kube/apply.go`). The content is kept all the same, in the controllers' entries: each Pod's create carries its spec, the applications' images by digest and the build Pods' `--context=git://…#<commit>`, and the kernel's resizes are patches kept with their body.)*
  - **Endpoint updates, very likely.** The `datasphered` data Service gates on readiness, so each readiness transition (a seal, a keeper re-seed, or an unseal of a sealed replica) makes the control plane update that Service's Endpoints and EndpointSlice in `farcast-system`. GKE's policy leaves such updates unlogged only in `kube-system`. The Endpoints update is in the core group, so its full body is kept, naming the replica's Pod. The EndpointSlice's group is not among the policy's listed ones, so its entry would be at Metadata level, which still carries the time. Either way each transition is kept for 400 days, per replica, at the moment it happened. An unseal pushed to a replica that is already serving changes no readiness, and no update is written for it. This is inferred from the documented policy; ADR 0019's Verification step 8 checks it. *(2026-11-24, ADR 0023's M2 walked: shown, and fuller than inferred. After one seal and unseal, Admin Activity held updates of the keyholder's Endpoints and EndpointSlices, each with a request and a response body, the EndpointSlices' included, carrying each replica's Pod name, address, node, zone and uid and its ready and serving conditions.)*
- **Pod status, only if Data Access audit is on.** By GKE's audit policy, the kubelet's `pods/status` updates go to Data Access (ADR 0023's M2 walk checked where one lands), which is off unless the project or a parent organization or folder turned it on. They would carry the keyholder's readiness transitions and the fetch and build Pods' termination messages: commit, manifest digest and image digest. *(2026-11-24, ADR 0023's M2 walked: Admin Activity held no `pods/status` entry in `farcast-system` or the application namespace, by any principal, and Data Access was off at the project and its organization.)*
- **Metrics, for up to 24 months.** System metrics cannot be disabled on Autopilot: per-container CPU, memory and restarts and per-Pod network bytes, by namespace, Pod and container. **Managed Service for Prometheus** runs and cannot be turned off. It is not idle: by GKE's documentation its default packages ride it and report on FarCast's namespaces, sampled every 30 seconds, and ADR 0023's M2 walk recorded them. Kube state metrics record each Pod's phase, each container's readiness and waiting reason, and replica counts. cAdvisor/Kubelet record per-container CPU, memory, network and filesystem use. A keyholder replica's readiness series is therefore a record of when it was sealed. What the translator keeps out is an application's own metrics endpoint. It renders no `PodMonitoring` or `ClusterPodMonitoring`, and a test pins the kinds it renders. The monitoring config is read back rather than set, and the opt-in integration test logs it. Pinning the packages off is documented by GKE but untried, and is an open decision. *(2026-11-24, ADR 0023's M2 walked: the monitoring config read back SYSTEM_COMPONENTS, STORAGE, HPA, POD, DAEMONSET, DEPLOYMENT, STATEFULSET, CADVISOR, KUBELET, DCGM and JOBSET, with Managed Prometheus and advanced datapath observability metrics on. Kube state readiness series existed for both `datasphered` replicas, each named by its Pod. `farcast-system` and the application namespace held no `PodMonitoring`, and the only `ClusterPodMonitoring` were GKE's own.)*
- **Container logs on the node's disk**, rotated at about 10 MiB × 5 files per container and removed with the Pod. The node is the provider's: this is *trusted not to look*, not *hidden*.
- **`farcast logs`** reads them through the provider-run API server, which terminates TLS. The read is not recorded unless Data Access audit is on.

What the cluster is **configured** not to send to the provider's logging is the stdout and stderr of FarCast's components and of every application. Install reads that back, and ADR 0023's M2 walk checked that Autopilot honours it. `farcast release` names the audit-log, system-log and metrics dates that outlive the instance, and deletes nothing project-wide. *(2026-11-24, ADR 0023's M2 walked: Autopilot honours it: 0 `k8s_container` entries from FarCast's namespaces since install. `release` named that log as the audit log "of this instance's API writes", which overstated what it kept of farcast's own writes; after the walk it names writes to the cluster's API, every Pod's spec among them.)*

## Cost & security posture

The two non-negotiable pillars shape even this early module (full analysis in [ADR 0003](../docs/adr/0003-gke-autopilot.md)):

- **Cost.** Autopilot's per-Pod billing gives a low, linear floor (~$37/mo empty, ~$45–51/mo with a few apps) with no idle-node waste and no charge for system overhead. Planck does **not** enforce the cost limit — that is mandatory at `farcast install` (1.3) and continuously monitored by TechnoCore (4.1) — but per-Pod pricing makes spending directly attributable per app, which is exactly what TechnoCore's cost breakdown needs. The instance's image registry adds a second billable resource and no gate: the capability creates and deletes it, and the CLI names its storage as a line item ([ADR 0007](../docs/adr/0007-instance-owned-image-registry.md) decision 8). Teardown is what keeps that honest — `DeleteRegistry` waits for the removal to actually happen, so `farcast release` cannot leave storage billing behind an instance nobody is watching.
- **Egress boundary.** Provisioning Autopilot is what gives FarCast its boundary substrate: **NetworkPolicy is always on and cannot be disabled**. The deny-by-default egress contract — every app Pod may reach only the FatLine proxy and DNS, nothing else — is generated per app by the translator (4.2); FatLine (a userspace proxy) does the manifest allowlisting. A Pod cannot bypass FatLine to reach the internet, by construction.
- **Security / privacy.** The control plane is **private** — no public IP — reachable only through the IAM-authenticated DNS-based endpoint ([ADR 0004](../docs/adr/0004-private-control-plane.md)), so there is no internet-facing API-server attack surface. `Cluster` carries no credential since ADR 0023 M2.7: the kubeconfig it held until then, which was secret, is gone, and the CLI mints its own token for the endpoint. `RegistryToken.Password` is secret — minted short-lived, redacted by `String()`, never persisted by Planck — and the pull grant it complements is scoped to the instance's one repository rather than the project. The honest boundary: the cloud provider runs and can see the *managed control plane* and cluster metadata, and keeps what the cluster logs and measures about itself — [listed above](#what-the-cloud-still-sees-the-clusters-own-telemetry). FarCast's privacy guarantees (FatLine encrypting traffic, DataSphere encrypting data at rest) operate **above** the cluster. A freshly created cluster is "empty but alive" until later phases deploy onto it.

---

## The `cmd/planck` harness

Long term, `cmd/planck` is the Planck service that runs inside an instance and manages workloads (translator-driven, later phases). For **1.2** it is a thin, operator-facing harness whose only job is to exercise the provider lifecycle against real credentials — because automated tests cannot (cheaply) create real clusters:

```
planck validate  --provider gke --project P --location REGION [--credentials key.json]
planck create    --provider gke --project P --location REGION --name demo --node-service-account EMAIL
planck status    --provider gke --project P --location REGION --name demo
planck delete    --provider gke --project P --location REGION --name demo
```

It is **not** the user-facing CLI (that is `farcast`); it is a developer/operator tool for validating the adapter before 1.3 wires Planck into `farcast install`. Kept intentionally minimal.

---

## Testing strategy

Cluster creation costs real money and takes minutes, so the test pyramid is split:

- **Unit tests (run by `./check.sh`, before every commit).** The adapter depends on a small interface that wraps the cloud client (e.g. a `gkeClient` seam), so tests inject a fake and exercise the logic that does *not* touch the network: spec→API-request mapping (including the Autopilot flag), default-filling, native-status→`ClusterStatus` mapping, error classification, and idempotent create/delete behaviour. The provider registry (`Open`/`Register`/unknown-provider error) is unit-tested with a fake provider, and a fake `Provider` that does *not* satisfy `RegistryProvider` pins the image-registry capability's optional shape. That capability has two seams of its own: a fake `registryAPI` covers name derivation, defaults, operation waiting, the IAM read-modify-write (including leaving other and conditional bindings untouched) and error classification, while a fake `http.RoundTripper` drives the wire protocol itself — request URLs and bodies, `NOT_FOUND` treated as success, `ALREADY_EXISTS` followed by the ownership check (adopted when the repository is FarCast's, refused when it is not), a hostile operation name refused rather than fetched — with no listener and no network. *(2026-12-17, ADR 0024 M3b.12, built offline, not walked: every error the adapter makes from Google's words now withholds each account they name, as `(account withheld)`, on every route: the registry's REST errors, a failed operation's message, the registry's and the cluster's, and every container client call's error, which is rebuilt from its gRPC code and its withheld message, gax's details dropped, so `status.Code` still reads it and a NotFound is still absence. A refused token mint on a key, which farcast handed the adapter only in `install`, carried the token endpoint's answer as Google's auth library gives it until M3b.14, since when farcast hands it no key (B37, which `docs/backlog.md` dropped then), and an account written `%40` or `&#64;` is not withheld (B48). `TestGoogleRESTErrorsWithholdAccounts`, `TestTheContainerClientsErrorsWithholdAccounts` and `TestWithheldStatusRebuildsOnlyAStatus` hold it against fakes.)*
- **Integration tests (gated, never run by `./check.sh`).** Behind a `//go:build integration` tag and reading credentials + project from `FARCAST_GKE_TEST_*` env vars: a cheap, read-only test validates credentials against the project, and a second test — further gated behind `FARCAST_GKE_TEST_CREATE=1` — creates a cluster, asserts readiness, and deletes it, with teardown registered up front so a failed run still cleans up. The image-registry capability is gated the same way: minting a token creates nothing and runs with the cheap tests, while the full ensure→grant→delete lifecycle — which mutates IAM on a real resource — needs `FARCAST_GKE_TEST_REGISTRY=1` and re-ensures before deleting to prove idempotence, again with teardown registered up front, because a leaked repository is billable storage nobody is watching. Documented in the test files' headers, run manually, and explicitly excluded from `./check.sh` — which type-checks them (`go vet -tags=integration`) but never runs them — to protect the cost pillar.
- **Guardrails.** `go test -race`, `go vet`, and `golangci-lint`, per [AGENTS.md](../AGENTS.md). `RegistryToken` is covered by a test asserting its password is never included in any log/`String()` output: its `String()` must render neither a minted password nor a plausible-looking one for the zero value (`TestRegistryTokenStringRedactsPassword`, `TestRegistryTokenStringEmpty`). `Cluster` carries no credential since ADR 0023 M2.7, and its `String()` names only the ref, the status and the endpoint (`TestClusterStringNamesRefStatusAndEndpoint`); until then a test held its kubeconfig out of every log and `String()` output.

---

## Decisions

1. **First cloud provider: GKE** (decided). PLAN 1.2 ties this to whichever cloud is easiest to test against. The `Provider` interface and the provider registry are designed so the second provider (8.1) is an additive `internal/providers/<cloud>` package plus one blank-import line; nothing else in FarCast changes.
2. **GKE Autopilot, not Standard** (decided — [ADR 0003](../docs/adr/0003-gke-autopilot.md)). A cost, egress-security, and in-cluster-control analysis found Autopilot competitive at FarCast's baseline (~$37–51/mo), operationally simpler (no node management), more resilient (regional), and a *stronger* boundary (undisablable NetworkPolicy) — while imposing constraints FarCast meets anyway (resource requests on every container, no privileged/host-network workloads, operate outside `kube-system`). A Standard/Spot hybrid is a Phase 5+ optimization, and would also be required if FatLine ever becomes a kernel/eBPF data plane (ADR 0002).
3. **`Config` shape.** A single neutral `Config` (credentials + project + location + `Extra`) keeps `Open` uniform across clouds; provider-specific needs ride in `Extra`. If this gets unwieldy with the second cloud, switch to per-provider config structs behind the same `Factory`.
4. **Private control plane by default** (decided — [ADR 0004](../docs/adr/0004-private-control-plane.md)). The adapter provisions clusters with no public control-plane IP — internal IP endpoint on, IAM-gated DNS-based endpoint on for the operator. In-cluster access (TechnoCore) is internal regardless; the operator CLI reaches the API server from anywhere via the DNS endpoint + IAM, with no bastion or VPN. The posture is mutable, so a constrained environment can fall back to an authorized-networks public IP without recreating the cluster.
5. **The instance's image registry is an optional capability, not a core `Provider` method** (decided — [ADR 0007](../docs/adr/0007-instance-owned-image-registry.md)). Callers type-assert `RegistryProvider` and get `ErrRegistryUnsupported` when a provider has none, so a cloud adapter can be complete without hosting images. The surface stays three methods wide and promises a per-instance image-path *prefix* plus a short-lived credential, not "one Artifact Registry repository object" — the shape ECR (repo-per-image) has to be able to realize at 8.1 without any caller changing. Everything image-shaped beyond that — digests, layers, pushes — is the CLI's, not Planck's.

   *(2026-11-20, ADR 0023 M2.8, built 2026-11-19 to 2026-11-20, not walked.)* What the registry grants is a second optional capability, `GrantReader`, and it only reads. Callers type-assert it as they assert `RegistryProvider`, and a provider without it leaves every grant unknown. `ProjectNumber` reads the project's number on each call and never records it, so a hand-edited record cannot steer it. `RegistryGrant` reads the repository's IAM policy once, resolving its name as `DeleteRegistry` does, and says whether a binding of the role with no condition holds a member, and the same of the principal every instance in the project shares. A policy the credential may not read is unknown for both, with no error. It never writes: the builder's push grant is printed for a human. The gke adapter implements it over the policy read and the project-number lookup it already makes, so it adds no REST call: its seven stay seven. *(2026-11-24, ADR 0023's M2 walked: before the grant, `build`'s review printed its add and no remove; after it, `run`'s printed no push commands.)* *(2026-12-16, ADR 0024 M3b.11, built offline, not walked: farcast's plans no longer call `ProjectNumber`, and nothing in farcast did until M3b.14, whose `install --google-made-key` calls it once, as the writer; they name both principals by the number the instance's record holds, so a hand-edited number would steer the principal `--grant-bucket` writes, a trade that started at M3b.14, when `farcast install` began to record one. `EnsureRegistry`'s pull grant looked the number up inside the adapter until M3b.14, and since then names the node account and looks nothing up. A plan's `RegistryGrant` read is now made as the instance's reader, or as the writer after consent, or not at all. A third optional capability, `RegistryReaderAccess`, binds a role for the instance's reader on the repository (`GrantRegistryRole`) and reads the repository as it (`RegistryReadable`); only `farcast reader grant` and, since 2026-12-25 (the install wizard's W5b and W5c, walked 2026-12-27 at a terminal), `farcast install`, under `--confirm` or after a terminal's yes, call it. The gke adapter implements it over the policy read and write and the repository inspect it already makes, so its seven calls stay seven.)*
6. **The registry's admin calls are hand-issued REST; its auth is vendored** (decided at implementation — [ADR 0007](../docs/adr/0007-instance-owned-image-registry.md) decision 2). Both client options were measured rather than assumed: gRPC `apiv1` costs thirteen modules and the generated REST client costs one (`internal/gensupport` → `github.com/google/uuid`), against a zero-new-module budget for a binary holding the operator's cloud credentials. So seven REST calls ride `net/http` + `encoding/json` — and credential resolution, token minting and refresh stay entirely inside `cloud.google.com/go/auth`, which is the half [ADR 0006](../docs/adr/0006-connect-bootstrap-kubectl.md) refused to re-own. Revisit if a second registry flavour makes the hand-issued half wide enough to matter. *(2026-12-06, ADR 0024 M3b.9, built offline, not walked: for farcast's registry calls the token source is farcast's own, which the adapter wraps for `httptransport`: on the Google-made-key route the vendored auth's 2LO provider over `kube`'s own client, and on the certificate route `kube`'s own exchange. That mint ignores the environment's proxy, which `kube`'s tests hold, while the adapter's calls and farcast's image push honour it, as read from the code. Only `install` and `release` still hand the adapter a key.)* *(2026-12-14, ADR 0024 M3b.10, built offline, not walked: only `install` still hands the adapter a key; `release`'s registry delete takes the writer's token source, minted the same way.)* *(2026-12-19, ADR 0024 M3b.14, built offline, not walked: `install` no longer hands the adapter a key either: each of its opens takes a role's token source, the reader's before the cost question, the Google-made key's on fallback 3, and the writer's after it, and `TestEveryPlanckOpenHandsATokenSource` now allows no file an exception.)* *(2026-12-21, M3b's install walk: walked on the certificate route: `install`'s, the deploying commands' and `release`'s opens took a role's token source, the reader's before each question and the writer's after it. Fallback 3 was not walked.)*
7. **System-only logging, read back, with no update path** (decided — [ADR 0019](../docs/adr/0019-what-the-cluster-tells-its-provider.md)). Clusters are created without GKE's workload logging and read back before they are returned. A cluster that does not read back as system-only is an install failure, not a warning. Autopilot accepted it in ADR 0023's M2 walk of 2026-11-24; were it to refuse, every install would fail closed until the operator chose a fallback. Monitoring is not pinned. The opt-in integration test reads it back and logs it. Autopilot's system metrics and managed collection cannot be turned off, and turning GKE's metric packages off is documented but untried, so it is left as an open decision. The mandatory remainder is disclosed, never fought with project-level exclusions that would outlive the instance.

---

## Roadmap

| Phase | Adds |
|---|---|
| **1.2** (this) | `Provider` interface + provider registry; first adapter (validate / create / wait / delete); `cmd/planck` harness |
| 1.3 | `farcast install` wires the CLI to `planck.Open` + `CreateCluster`, with the mandatory cost limit |
| 1.4 | `farcast release` → `DeleteCluster` |
| 2.3 (ADR 0007) | optional `RegistryProvider` — the instance's own image registry (GKE: Artifact Registry), ensured at `install`, re-ensured by each command that deploys or mirrors a system image, after its consent (at every `connect`, a reconnect included, until ADR 0024 M3b.9; not by a `connect` or `redeploy` with `--fatline-image` that deploys FatLine alone when the registry its record names cannot be read), deleted at `release` |
| 4.2 | [`translate`](translate/) — `./farcast` manifest → K8s namespace + ConfigMap/Deployment/Service/NetworkPolicy per app. Exported, not `internal/translator` as this row first said: the operator CLI has to render these workloads and Go's internal rule would put them out of its reach. Every other module's deploy package settled on the same shape. |
| 4.2 | [`build`](build/) — the ephemeral Kaniko Job that turns an application's Containerfile into an image in the instance's own registry ([ADR 0010](../docs/adr/0010-application-image-builds.md)) |
| 4.3 | [`fetch`](fetch/) — the ephemeral Job that reads a repository's `./farcast` inside the instance and reports the commit and manifest digest the operator approves ([ADR 0010](../docs/adr/0010-application-image-builds.md) decision 11) |
| ADR 0026 P1 | [`translate`](translate/) — the origin label on every application's Pods, one template for an application's Deployment and Service, and the rendering of the app's door and its objects. Offline: no door image exists and nothing publishes |
| 5+ | Optional Standard/Spot hybrid node pool as a TechnoCore cost optimization (ADR 0003) |
| 8.1 | Second cloud provider adapter behind the same interface — including the image-registry contract on ECR |

---

## References

- Project overview — [`../README.md`](../README.md)
- Agent/architecture context — [`../AGENTS.md`](../AGENTS.md)
- Execution plan — [`../PLAN.md`](../PLAN.md)
- Manifest spec (translator input, 4.2) — [`../manifest/README.md`](../manifest/README.md)
- Kernel & cost enforcement — [`../technocore/README.md`](../technocore/README.md)
- Operator CLI (wires Planck in 1.3) — [`../farsight/cli/README.md`](../farsight/cli/README.md)
- Backend language strategy — [ADR 0002](../docs/adr/0002-backend-language-strategy.md)
- GKE Autopilot decision & cost analysis — [ADR 0003](../docs/adr/0003-gke-autopilot.md)
- Private control plane (DNS-based endpoint) — [ADR 0004](../docs/adr/0004-private-control-plane.md)
- The instance owns its image registry (the optional capability) — [ADR 0007](../docs/adr/0007-instance-owned-image-registry.md)
- Installer service-account roles & API enablement — [Phase 1 runbook](../docs/runbooks/phase-1-validation.md)
