# Sofmon FarCast

> *"Just farcast it."*

FarCast is a cloud-native operating system by [Sofmon](https://sofmon.com). It treats cloud infrastructure as its hardware — no dedicated machines, no fixed location. A FarCast instance is a **private sovereign space** that lives within the public cloud universe, owned and controlled exclusively by its operator.

**[www.sofmon.com](https://www.sofmon.com)** · **[farcast.one](https://farcast.one)** *(the first FarCast instance — pending)*

### Build progress

Phases 0–5 of 8 complete · **22 of 37 sections**

```
Phase 0  Foundation                     ████████████████████  3/3 ✅
Phase 1  Install                        ████████████████████  4/4 ✅
Phase 2  Networking & security boundary ████████████████████  3/3 ✅
Phase 3  Storage                        ████████████████████  3/3 ✅
Phase 4  Run applications               ████████████████████  4/4 ✅
Phase 5  Intelligent resources          ████████████████████  4/4 ✅
Phase 6  AI layer                       ███·················  1/6  (begun: the contract, offline)
Phase 7  FarSight GUI                   ····················  0/5  (begun; ADR 0021)
Phase 8  Multi-provider & hardening     ····················  0/5
```

Phases 1–5 are **validated live against real cloud infrastructure**, not only unit-tested. Each was walked against a [runbook](docs/runbooks/), and every defect a walk found is recorded in it. Phase 5 was closed on 2026-11-10 by [one consolidated walk](docs/runbooks/phase-5-session-a.md#results--walked-2026-11-10). That walk had a second machine as the keeper, holding the keeper binary and nothing else.

Four things are deliberately not claimed:
- **Section 3.2's node-upgrade path** is not walked.
- **One 5.3 re-walk criterion, a pre-upgrade application,** is retired rather than walked. Since 2026-10-08 no install can reach it.
- **No cost figure has yet been reconciled against a real invoice.**
- **A few built branches are unit-tested but not walked.** They are listed with [the closing walk's results](docs/runbooks/phase-5-session-a.md#not-walked) and include the keeper's long-running mode and `release` timing out.

The 2026-10-06 walk found that **`farcast storage key rekey` rotated no key an application wrote**, so the remedy `farcast keeper revoke` named for a lost device retired nothing — 0 of 4 objects rewritten, no key ID changed ([recorded in full](docs/runbooks/phase-5-3-validation.md#5-storage-key-rekey-cannot-retire-what-a-keeper-device-holds--fixed-walked-2026-11-10)). Fixing it found worse: the keyholder obeyed whatever a keeper claimed to be, and a push to a serving keyholder could leave an in-flight write unreadable to its owner and readable to anyone. Verifying the fix found that its first version could itself split a keyholder fleet mid-rotation, and a second review found the same split reachable through `storage unseal` and `farcast run`; every hand-over now gives each new key of an application's scope to every replica to hold before any replica — or the operator's own machine — writes under it. All of it is fixed. On 2026-10-08 the in-cluster key pin that makes revocation bind a modified keeper was built, with keeper leaves bound to their bundle, alongside cost and tunnel fixes and one repository gate (`./check.sh`). **On 2026-11-10 [the consolidated walk](docs/runbooks/phase-5-session-a.md#results--walked-2026-11-10) walked their main paths and closed Phase 5.** Some branches it did not walk, such as concurrent keyring writers and a keeper beside a silent replica, are listed with its results. Some examples of what it did walk:
- a 16 MiB write in flight across a key rotation kept the key it started under;
- a revoked device's bundle was refused once the keys had rotated;
- a keeper's leaf could push only its own bundle;
- the kernel stopped every application and then reported the instance floor.

The walk also recorded findings that no criterion asked about. All of them were addressed on 2026-11-10; of those changes, only system-only logging (finding 7) and `run -y`'s review on stderr (finding 5) have since been walked, in ADR 0023's M2 walk of 2026-11-24. Two examples: FatLine recorded no peer identity on its tunnel decisions, and its logs now carry the peer's role; and an Autopilot eviction left both keyholder replicas on one node, which is now reported, not fixed. See [PLAN.md](PLAN.md) for what each section contains and where it stands.

---

## Core Concept

Traditional operating systems run on hardware. FarCast runs on cloud primitives. Rather than reinventing compute, storage, or networking, FarCast provides a sovereign abstraction layer over mature cloud services — managed Kubernetes for compute (Planck), object storage for persistence (DataSphere), and encrypted networking over cloud infrastructure (FatLine). The unit of execution is not a binary — it is a **Git repository**. A repository may contain one or more applications, declared together in a single `./farcast` manifest, and Planck translates them into a namespace of workloads on the underlying cloud provider.

Every instance is private by default. No external party can connect to or control a FarCast instance without explicit permission from the operator. Every instance has a mandatory cost limit — FarCast protects the operator's wallet as fiercely as their data.

---

## Repository Structure

FarCast is organised as a single Go module rooted at `github.com/sofmon/farcast`, with one `go.mod`, one `go.sum`, and one shared `vendor/` directory at the repo root. Each top-level folder is a logical module — its `README.md` serves as the specification, source code lives alongside it, detailed specs and API documentation go in a `docs/` subfolder, and tests sit next to the code they cover. Dependencies are vendored: `go mod vendor` is the source of truth and builds run in vendor mode.

The one exception is `sdk/go/`, which is its own Go module. The SDK is the public import surface for external applications, so it has an independent dependency graph that end users can pull without dragging in the rest of FarCast.

```
farcast/
│
├── README.md                       ← you are here
├── go.mod                          ← single module: github.com/sofmon/farcast
├── go.sum
├── vendor/                         ← shared vendored dependencies
├── check.sh                        ← the repository gate: ./check.sh [--model]
│
├── technocore/                     ← Kernel & core runtime
│   ├── README.md                   ← Module spec & overview
│   ├── docs/                       ← Detailed specs, architecture, API
│   ├── cmd/                        ← Entry point
│   │   └── technocore/
│   │       └── main.go
│   ├── internal/                   ← Private packages
│   │   ├── scheduler/
│   │   ├── monitor/
│   │   └── costs/                  ← placeholder; the ledger is technocore/cost, the guard technocore/kernel
│   └── pkg/                        ← Public packages (if any)
│
├── planck/                         ← Compute abstraction over managed K8s
│   ├── README.md
│   ├── docs/
│   ├── cmd/
│   │   └── planck/
│   │       └── main.go
│   ├── planck.go                   ← Package doc & provider registry
│   ├── types.go                    ← Provider interface & lifecycle types
│   ├── registry.go                 ← Optional instance-registry capability
│   ├── providers/                  ← Bundled adapter registration
│   └── internal/
│       ├── providers/              ← Cloud adapters (GKE implemented; EKS, AKS planned)
│       └── translator/             ← placeholder; the translator is planck/translate
│
├── fatline/                        ← Networking, routing, proxy & encryption
│   ├── README.md
│   ├── docs/
│   ├── cmd/
│   │   └── fatline/
│   │       └── main.go
│   ├── identity/                   ← Per-instance CA & certificate minting
│   ├── tunnel/                     ← mTLS tunnel
│   ├── deploy/                     ← Bootstrap deployment manifests
│   ├── event/                      ← Wire events
│   └── internal/
│       ├── allowlist/
│       ├── proxy/
│       ├── router/
│       └── crypto/
│
├── concourse/                      ← The public side: how visitors reach what the operator publishes
│   ├── README.md
│   ├── lease/                      ← What TechnoCore and the entrance say to each other about money
│   └── routes/                     ← The record of what is open
│
├── datasphere/                     ← Storage abstraction & encryption-at-rest
│   ├── README.md
│   ├── docs/
│   ├── cmd/
│   │   └── datasphere/
│   │       └── main.go
│   └── internal/
│       ├── providers/              ← S3, GCS adapters
│       └── crypto/                 ← Encryption-at-rest
│
├── allthing/                       ← Private AI on scheduled GPUs
│   ├── README.md
│   ├── docs/                       ← The wire contract and its fixtures
│   ├── cmd/
│   │   └── allthing/
│   │       └── main.go
│   ├── backend/                    ← Depth, privacy and role words
│   └── gateway/                    ← Reads a request, names every refusal
│
├── shrike/                         ← Security monitor & policy enforcement
│   ├── README.md
│   ├── docs/
│   ├── cmd/
│   │   └── shrike/
│   │       └── main.go
│   └── internal/
│       ├── policy/                 ← Manifest-based rule engine
│       └── inspector/              ← Traffic analysis
│
├── farsight/                       ← The "farcast" app (GUI + CLI + server)
│   ├── README.md
│   ├── docs/
│   ├── server/                     ← Go — tile registry, sessions & layout state
│   │   ├── cmd/
│   │   │   └── farsight-server/
│   │   │       └── main.go
│   │   └── internal/
│   ├── client/                     ← Native GUI shells (ADR 0021)
│   │   └── apple/                  ← Swift/SwiftUI — macOS, iPadOS, iOS, visionOS
│   └── cli/                        ← Go — command line interface
│       ├── cmd/
│       │   └── farcast/
│       │       └── main.go
│       └── internal/
│           ├── image/              ← Image build & push, no container engine
│           └── oci/                ← Stdlib OCI distribution client
│
├── sdk/                            ← FarCast libraries (syscall-like APIs)
│   ├── README.md
│   ├── go/                         ← Go SDK — separate Go module
│   │   ├── farcast.go
│   │   ├── go.mod
│   │   └── README.md               ← no go.sum: the module has no dependencies
│   ├── node/                       ← Node.js SDK
│   │   ├── src/
│   │   └── package.json
│   └── python/                     ← Python SDK
│       ├── farcast/
│       └── pyproject.toml
│
├── manifest/                       ← ./farcast manifest spec & parser
│   ├── README.md
│   ├── docs/                       ← none yet; the spec is README.md
│   ├── parser/                     ← Go — manifest parser library
│   │   ├── parser.go
│   │   └── parser_test.go
│   └── examples/                   ← Example manifests
│
└── docs/                           ← Project-wide docs
    ├── hyperion-reference.md       ← Naming lore
    ├── adr/                        ← Architecture Decision Records
    └── runbooks/                   ← Live validation runbooks
```

---

## Technology Stack

| Component | Language | Role |
|---|---|---|
| **TechnoCore** | Go | Kernel — orchestration, instance lifecycle, adaptive resource management, cost enforcement |
| **Planck** | Go | Compute abstraction — cloud-agnostic layer over managed Kubernetes (EKS, GKE, AKS) |
| **FatLine** | Go | Networking layer — routing, proxy, encryption, application traffic in/out |
| **Concourse** | Go | The public side — how visitors will reach an application the operator publishes; built offline up to `farcast publish`, and never used on a real instance |
| **DataSphere** | Go | Storage abstraction layer — cloud-agnostic proxy with encryption-at-rest |
| **AllThing** | Go | Private AI — open models on GPUs the instance rents only while there is work; public models only by permission |
| **Shrike** | Go | Security monitor — validates traffic against manifest declarations and raises attributed alerts; blocking is FatLine's, inline and fail-closed |
| **FarSight** | Go + Swift (Apple client) | The "farcast" app — native GUI (the app world map), CLI, and an in-instance server for tile registry, sessions and layout state |

See each module's `README.md` for language specifics, architecture detail, and implementation notes.

---

## The ./farcast Manifest

Any Git repository can run on FarCast by adding a `./farcast` file to its root. The manifest is intentionally minimal — it describes *what* to run, not *how* to run it. There are no resource declarations, no port mappings, no infrastructure details. Build instructions and startup commands live in each application's Containerfile; the manifest only declares identity and the security contract.

TechnoCore monitors every running application and adapts resources automatically — scaling CPU, memory, and replicas based on observed behaviour. The operator never needs to guess at resource requirements or tune infrastructure.

A manifest can describe one or more applications grouped as a single deployment. Planck translates it into a Kubernetes namespace with one workload per application — so a monorepo can deploy its full set of services from a single file.

```yaml
# ./farcast — single application
name: my-application
apps:
  - name: server
    containerfile: ./Containerfile
```

If an application needs to connect to external services, it must declare them explicitly. All outbound connections are denied by default — only declared endpoints are allowed. Declarations are scoped per-application: each app sees only its own allowlist. This ensures the operator knows exactly what each application will access before running it, and gives FatLine a clear contract to enforce at runtime — and Shrike one to watch against.

```yaml
# ./farcast — with external access
name: my-application
apps:
  - name: server
    containerfile: ./Containerfile
    external:
      - host: api.stripe.com
        reason: Payment processing
      - host: smtp.mailgun.org
        reason: Transactional emails
```

A monorepo with multiple services uses multiple entries under `apps`. Each service points to its own Containerfile and carries its own `external` declarations.

```yaml
# ./farcast — monorepo with multiple services
name: my-platform
apps:
  - name: api
    containerfile: ./services/api/Containerfile
    context: .
    external:
      - host: api.stripe.com
        reason: Payment processing

  - name: worker
    containerfile: ./services/worker/Containerfile
    context: .

  - name: web
    containerfile: ./services/web/Containerfile
```

FarCast provides sensible defaults for everything else. Applications that need to interact with the FarCast environment (storage, networking, configuration, secrets) do so through the **farcast SDK** — a language-level library analogous to syscalls in a traditional OS kernel.

Full manifest specification → [`manifest/README.md`](manifest/README.md)

---

## Key Concepts

### Instances
A FarCast instance is the fundamental unit — analogous to a running OS on a physical machine. Instances are installed from base images, live in cloud infrastructure, and are terminated when no longer needed.

### Sovereignty
Every instance is private by default. All connections, inbound and outbound, are denied. Outbound ones are allowed only where the manifest declares them. Inbound ones cannot be declared. Only the operator opens an application to the internet, with `farcast publish`, which is built offline and was never used on a real instance ([ADR 0026](docs/adr/0026-publishing-an-application.md)). Each application must list the external services it needs in its `./farcast` manifest, including a human-readable reason. The operator reviews these declarations before running the app. FatLine enforces the boundary, allowing only declared endpoints — inline and fail-closed, so a refusal never depends on anything else being up. Shrike watches the decision stream and raises alerts naming the application that caused each violation; it never sits in the data path and fails open, so it can tell the operator what happened but cannot itself stop it. The cloud provider carries and stores encrypted data; what it still sees is written in [DataSphere's README](datasphere/README.md#what-the-cloud-still-sees).

### Cost Control
Cloud costs are unpredictable by nature. FarCast treats cost control as a mandatory safeguard, not an optional dashboard. When installing an instance, the operator **must** set a cost limit — there is no default, no "unlimited", no way to skip it. TechnoCore continuously meters what the instance reserves: its applications, its own components, and the tunnel's load balancer. It does not meter what applications send through FatLine, nor what storage holds. Those appear in the bill, which the operator enters with `farcast kernel confirm`. What a published application sends to its visitors is to be metered and to have a monthly budget of its own; that is built offline, and no application was ever published on a real instance ([ADR 0026](docs/adr/0026-publishing-an-application.md) P2). It breaks costs down per application, warns the operator as spending approaches the threshold, and takes protective action when the limit is reached — stopping the highest-cost applications first, then the rest of them, but never FatLine or the keyholder; with every application stopped and spending still over, TechnoCore stays up, reports the instance floor, names the levers that remain (drop the load-balancer carrier, take away the public load balancer if there is one, or release the instance) and takes none.

### Git-Native Execution
Repositories are first-class executables. `farcast run <instance> github.com/user/repo` fetches the repository, reads its minimal manifest, and Planck translates it into a namespace containing one or more workloads on the underlying managed Kubernetes. TechnoCore monitors the applications and adapts resources automatically — no build pipeline, no deployment tooling, no capacity planning required.

### DataSphere
DataSphere is the storage abstraction layer. It proxies all file storage and retrieval, hiding the underlying cloud provider (S3, GCS, or any object store) behind a uniform interface. Before any data leaves the instance, DataSphere encrypts it — the cloud provider only ever sees encrypted blobs. Combined with FatLine's encryption in transit, the cloud provider never sees a plaintext byte or a logical name of what is stored or carried. It is blind to *content*, not to everything: object counts, individual object sizes, the shape of your key namespace, and access timing all remain visible. So does what the cluster reports about itself. Its audit log (through the Pods the cluster creates and its endpoint updates), system logs and events, and metrics carry application names and images, the repository and commit each build came from, Pod states and addresses, and resource use, and the audit log and the metrics both outlive the instance. Applications' own output is kept on the cluster's nodes, which are the provider's machines. The cluster is configured not to send that output to the provider's logging, and a walk on 2026-11-24 found that the provider honours it ([ADR 0019](docs/adr/0019-what-the-cluster-tells-its-provider.md)). [What the cloud still sees](datasphere/README.md#what-the-cloud-still-sees) states exactly what is and is not hidden.

### FatLine
FatLine is the networking layer for a FarCast instance's applications. Instance-to-instance and instance-to-internet traffic, and the operator's tunnel, flow through it. It acts as router, proxy, and encryption boundary in one. By default, all connections are denied. FatLine only permits outbound traffic to external endpoints that are explicitly declared in an application's `./farcast` manifest. Nothing an application sends leaves the instance without passing through it.

Three things do not pass through FatLine ([ADR 0019](docs/adr/0019-what-the-cluster-tells-its-provider.md)):
- the operator's control-plane calls, which go to the provider's API server. Since [ADR 0023](docs/adr/0023-one-download-farcast.md)'s M2.7 (built 2026-11-18 to 2026-11-19, walked 2026-11-24) every one is in-process, and farcast starts no kubectl, auth plugin or gcloud. The cluster reads of `farcast world`, `ps`, `costs`, `usage` and `logs`, `farcast reader grant`'s check, and, under `--plan` and `--confirm` and, since [ADR 0024](docs/adr/0024-paste-the-certificate.md)'s M3b.8, in a terminal where the instance's record names a reader, the reads of the plans that read the cluster run as the instance's own read-only service account; a `--yes` run makes a plan's reads as the instance's writer, and so does a terminal run where the record names no reader, after its yes. Where service-account key upload is blocked there is no uploaded-key reader, and the certificate-route reader `farcast install` records since ADR 0024's M3b.14 reads nothing until `farcast reader grant` grants it, so until then those reads read nothing and those plans are refused. Since ADR 0024's M3b.11 the instance's read-only service account also makes a plan's reads of Google and the storage and secret reads made before consent, once `farcast reader grant` has granted it the instance's image registry and storage bucket; where it may not, a plan reads nothing there, and a storage read is refused or made as the writer after consent. Since ADR 0024's M3b.12, on the certificate route alone, `farcast world` also lists the instance's pool's providers at Google's IAM API as that read-only service account, which tells Google that it read them, when and from where; on every other route that read is skipped and sends nothing. Every other cluster call, every write included, runs as the instance's writer, which since M3b.8 opens only after the command's consent: the stored key's account on the Google-made-key route, the one `farcast install --google-made-key` records, and, on the certificate route, the one `farcast install` records by default since M3b.14, the federated writer, whose certificate is exchanged at Google for a token. A probe walk on 2026-11-16 found that GKE's DNS endpoint refuses a cluster token scoped to `userinfo.email` alone. farcast's cluster tokens have carried `cloud-platform` and `userinfo.email` since a fix that day, walked for the writer 2026-11-24 and for both certificate-route roles 2026-12-21, so a leaked token works for every Google API the account's IAM allows, not only the cluster;
- what the cluster reports about itself (above);
- image pulls, which are node egress.

A FarSight client's traffic is claimed to go through FatLine only per platform, once that platform's packet-capture gate passes ([ADR 0021](docs/adr/0021-farsight-native-client.md)).

### AllThing
AllThing gives applications and the operator intelligence the instance runs itself. Its contract with applications is built, and nothing answers yet ([ADR 0012](docs/adr/0012-allthing-private-inference-first.md), [ADR 0025](docs/adr/0025-allthing-depths-and-scheduled-windows.md)). Open models are to run on a GPU the instance rents only while there is work. A task says how much thought it needs (casual, focused or deep), how often it runs, how late it may start, and whether its content may leave the instance; it never names a model. AllThing groups the waiting tasks, starts one model, runs them and releases the GPU, inside the instance's one cost limit. Work that may leave can go to a public model, Gemini on Google Cloud first, when the operator allows it. Private work is never sent there: if it cannot run, it waits. While a model runs, prompts and answers are in plain text in memory on the provider's hardware, protected only by the provider not looking. The operator is to chat with it from the terminal first and in FarSight later. FarCast's own components come last: Shrike's traffic review and TechnoCore's advice, which never authorise an action.

### FarCast SDK
The farcast SDK is a set of language-level libraries that let applications interact with the FarCast environment — analogous to syscalls in a traditional OS. Instead of directly calling cloud APIs or managing infrastructure, applications import the farcast library and get access to storage (DataSphere), networking (FatLine), configuration, secrets, and environment defaults. The SDK abstracts the OS boundary so that applications remain cloud-agnostic and portable across any FarCast instance.

### FarSight
FarSight is how users see and interact with FarCast — the entire UX layer. It consists of a client and a server.

The user installs an app called "farcast".
- **On macOS** it carries the **GUI** (the app world map) and the **CLI** (for operators and automation).
- **On iPhone, iPad and Vision Pro** it is a thin client that never holds cloud credentials.
- **A server** runs inside the FarCast instance.

The native clients are accepted, and only their first step is built ([ADR 0021](docs/adr/0021-farsight-native-client.md)): the app world map, against an illustrative fixture on iPhone, iPad and Vision Pro, and on macOS a read-only Connected view that runs the operator's own `farcast`, whose first live read is not walked. Everything that changes an instance is still the CLI's. Even when the clients are built, on macOS the app will not yet be one download. [ADR 0023](docs/adr/0023-one-download-farcast.md), accepted 2026-11-13, is removing in stages what the CLI needed beside it, so that `farcast` alone is enough to install and run FarCast. Its M1 is built (2026-11-13) and walked (2026-11-14) to take Go and the checkout out: a farcast built by the release tool carries FarCast's own components and pushes them, and needs Go and a checkout only for `--source`, an operator's own build of a component. The release tool builds such a farcast, and `./check.sh` checks on the dev Mac that its builds are byte-identical; the same check on a second host has not run. A farcast built from source still compiles each missing image from a checkout with Go. Its M2 is built, 2026-11-14 to 2026-11-22, and was walked 2026-11-24 without a reader. Its M2.7, built 2026-11-18 to 2026-11-19 and walked 2026-11-24, removes `kubectl`, the plugin and `gcloud`: `farcast` starts none of them. It needs keys the organization allows instead. The installer's key, which `farcast install --google-made-key` stores where key creation is allowed (ADR 0024's fallback 3, since its M3b.14), serves every command that writes on that route; by default `farcast install` now makes this machine's own keys instead, a route walked 2026-12-21 from `farcast install` to `farcast release`. The reader's key, an upload, serves `farcast world`, `ps`, `costs`, `usage` and `logs`, which read no cluster where key upload is blocked (by `iam.disableServiceAccountKeyUpload` or `iam.managed.disableServiceAccountKeyUpload`), and since ADR 0024's M3b.11, once `farcast reader grant` has granted it the instance's image registry and storage bucket, the plans' reads of Google and `farcast storage ls`, `farcast storage usage`, downloads and `farcast secret ls`; where the reader may not read the bucket, those four run only with `--yes`, as the writer. M2's probe walk ran 2026-11-16 ([runbook](docs/runbooks/adr-0023-m2-probe-walk.md)). It found that GKE's DNS endpoint refuses farcast's cluster token, scoped to `userinfo.email` alone, so at 2482810 the in-process cluster calls of M2.4 and M2.5 did not work against GKE. The fix was built later that day and walked for the writer 2026-11-24, and for both certificate-route roles 2026-12-21: every cluster token now carries `cloud-platform` and `userinfo.email`, so a leaked one works for every Google API the account's IAM allows, not only the cluster. For the uploaded-key reader it is tested against a local API server only. Both M2 walks' project is in an organization that blocks key upload, as Google does by default in newer organizations, so no uploaded-key reader could be set up there. Its M2.6, built 2026-11-16 to 2026-11-17 and walked 2026-11-24 for `connect` and `redeploy`, and 2026-12-21 for `connect`, `reader grant`, `kernel deploy`, `storage deploy` and `run`, gives every command that writes to a cluster `--plan` and `--confirm <digest>`. Six of their plans read the cluster as the instance's reader: `kernel deploy`'s, `storage deploy`'s, `storage key pin`'s, `storage key rotate`'s with a keyholder deployed, `run`'s deploy plan and, since M2.8, `farcast build`'s. Where no reader is granted, as where key upload is blocked, those plans are refused: `run --plan` still prints its fetch plan, but both forms of `run --confirm` are refused, and those six commands still run only with `--yes` or, where the instance's record names no reader, as `farcast install --google-made-key` records it, in a terminal (`storage key rotate` in a terminal whether or not the record names a reader, without reading the key pin before it asks). Its M2.8, built 2026-11-19 to 2026-11-20 and walked 2026-11-24 but for its reader parts, walked by the federated reader 2026-12-21, and `git-credential`, names each ServiceAccount by its uid in the bucket and push grants (Cloud Storage and Artifact Registry accept and honour it), applies the bucket grant only under `farcast storage deploy --grant-bucket`'s consent (a plan, where a reader is granted, or a terminal's question, never `--yes`), and adds `farcast git-credential set` and `rm`, which take `--plan` and `--confirm` too, for a private repository's Git credential. Its M2.9a, built 2026-11-20 and not walked, removes M2.7's one-time `farcast migrate` and the refusal of an instance an older farcast wrote, because no FarCast instance runs anywhere and none persists until FarSight is finished (except farcast.one, which may stay: the operator's decision of 2026-12-24); such an instance is not supported, and since its M3b.7, below, every command that reads an instance's record refuses, with no migration, one a farcast before M3b.7 wrote. Its M2.9b, built 2026-11-22, swept the records and wrote the runbook of M2's billable walk ([runbook](docs/runbooks/adr-0023-m2-walk.md)); that walk ran 2026-11-24, in a project where key upload is blocked, and passed what such a project can show: a release farcast installed an instance, ran two applications on it and released it, from a shell with no `kubectl`, plugin, `gcloud` or Go, Autopilot converged under its forced applies, and the reader's commands were refused with nothing written. It also found that GKE's audit log keeps no entry of farcast's own applies, which it sends as YAML, but on ConfigMaps and Secrets, while the Pods the cluster creates and its endpoint updates carry the content. Since 2026-11-22 its M3a, the identity probe, came before that walk, which then ran on its own, before M3b ([ADR 0024](docs/adr/0024-paste-the-certificate.md)). Its M3a was built 2026-11-22 to 2026-11-23, offline and used by no command before M3b.7, and walked 2026-11-23 ([runbook](docs/runbooks/adr-0024-m3a-probe.md)): it passes in a project in the operator's own organization, and its run in a project with no organization is deferred. The build of its M3b began 2026-11-26: M3b's first three steps, M3b.1 and M3b.2 that day and M3b.3 2026-11-27, are built, offline, and were used by no command before M3b.7 but for the installer key's load, which now refuses a blank key and quotes nothing of a file that does not parse, and two fixes of the cluster client's token mint, which now keep a token endpoint's unparsable answer out of its errors; a separate fix the same day, outside M3b's plan, keeps an API server's unparsable answer out of the cluster API's errors; its fourth, M3b.4, was built 2026-11-30 in the compute and storage adapters, used by no command but for the compute adapter's token source, which farcast's registry calls use since M3b.9, and the storage adapter's, which farcast's storage calls use since M3b.10, farcast's environment, from which four more variables are now removed, and the stored key the compute adapter's cluster client takes, which must now be a service-account key; its fifth, M3b.5, was built 2026-11-30 to 2026-12-01: new CLI code that renders the Cloud Shell blocks and the console guide, with a fake gcloud its tests run them against, used by no command before M3b.13; its sixth, M3b.6, was built 2026-12-01: CLI code that parses and checks the three lines an operator pastes into `farcast`, waits within a bound for the cloud's changes to apply, and verifies a device's enrolment by exchanging and impersonating per role and reading the device's providers back, used by no command before M3b.14, so until then it changed nothing any command does, though `farcast` then included the device key code of M3a and M3b.1 only through code that opens no key, and it maps IAM's API refusing a read, which no command made until M3b.12, onto its existing error kinds; its seventh, M3b.7, was built 2026-12-01 to 2026-12-02 in the CLI, with its local config, a check of the device key store that opens no key, its storage code and the rehearsal, and walked 2026-12-21 in M3b's install walk ([runbook](docs/runbooks/adr-0024-m3b-install-walk.md)) on the certificate route alone, and is the first M3b step commands use: every instance record now names the route each of its identities opens by, and a record an earlier farcast wrote, which names none, is refused; one route-aware place opens every cluster client's credential; on the certificate route, which only the tests' records used before M3b.14, cluster reads and plans' reads open only the reader's keys and run as the federated reader, whose certificate is exchanged at Google for a token, while the writer, until M3b.8, and the Google API calls made with the installer's key, but for `farcast toolchain`'s since M3b.9, those of `farcast storage cp`'s upload, `farcast secret set` and `farcast release` of a record that names no bucket since M3b.10, and the rest since M3b.11, refuse; the installer's key is used only for a writer on the Google-made-key route, the one `farcast install` recorded before M3b.14, and a blank installer key's refusal reads differently; its eighth, M3b.8, was built 2026-12-02 to 2026-12-04 in the CLI, with its local config and its plans, and was walked 2026-12-21 but for `kernel meter`, `kernel confirm`, `storage key pin`'s raise and `connect`'s resume: every command that writes to a cluster now opens the instance's writer only after its consent (`--confirm` once the plan matched, a terminal's yes, or `--yes`), on the certificate route too, for the cluster, while every command that also calls Google is still refused there, `farcast toolchain` until M3b.9, `farcast storage cp`'s upload, `farcast secret set` and `farcast release` of a record that names no bucket until M3b.10, and the rest until M3b.11; in a terminal a command whose plan reads the cluster reads it as the instance's reader before it asks, or, where the record names no reader, says the cluster was not read and reads as the writer after the yes; every plan of those commands that is not blocked names the writer's route; `farcast kernel meter`, `kernel confirm`, `storage key pin`'s raise and `connect`'s resume now ask, so a scheduled `kernel confirm` passes `--yes`; a writer this machine could not open is refused before the question; its ninth, M3b.9, was built 2026-12-05 to 2026-12-06 in the CLI and was walked 2026-12-21 but for `farcast redeploy`, a resume, a reconnect and `farcast toolchain`'s question: the compute adapter's calls to the instance's image registry now take a token farcast mints for the role, but in `farcast install`, until M3b.14, and `farcast release`, until M3b.10, the plans' reads still, until M3b.11, from the installer's key on the Google-made-key route, and creating or checking the registry and its pull grant, and the pushes, run as the writer, only after the command's consent; on a record that names no registry, the plans of a first `farcast connect` or a resume, `farcast redeploy`, `farcast kernel deploy` and `farcast storage deploy` have it created then, while `farcast build`, `farcast run` and `farcast toolchain` refuse such a record, and no plan creates one before; a reconnect makes no Google call; `farcast toolchain` asks in a terminal, `--yes` being its consent, and on the certificate route runs as the federated writer; its tenth, M3b.10, was built 2026-12-11 to 2026-12-13 in the CLI and was walked 2026-12-21 under `--yes`, not the questions, `farcast storage key rekey` or the Google-made-key route: the storage adapter is handed a token farcast mints for the role, never a key, the storage reads made before a question still, until M3b.11, from the installer's key on the Google-made-key route, and every storage and secret write and `farcast release`'s deletes as the writer, only after the command's consent; `farcast storage cp`'s upload asks in a terminal and `farcast secret set` on the controlling terminal, never on stdin, `--yes` being their consent; every `farcast storage rm` that finds an object asks; `farcast storage rm`, `farcast secret rm`, `farcast storage key rekey` and `farcast release` open the writer only after their question; `farcast install` refuses, before it creates anything, a key the writer could not use; a machine with no keyring for an instance whose bucket was created makes none, and a first write makes the keyring before it sends anything; on the certificate route the upload, `farcast secret set` and `farcast release` of a record that names no bucket run as the federated writer; its eleventh, M3b.11, was built 2026-12-15 to 2026-12-16 in the CLI, with its storage code, its plans, its local config and the compute and storage adapters, and was walked 2026-12-21 for the federated reader, not the uploaded-key reader or the writer's reads where no reader may: a plan's reads of Google and the storage reads made before a question run as the instance's reader, never with the installer's key, once `farcast reader grant` has granted it the instance's image registry and storage bucket, which only that command and, since 2026-12-25 (the install wizard's W5b and W5c, walked 2026-12-27 at a terminal), `farcast install`, under `--confirm` or after a terminal's yes, do, as the writer, after they have verified the reader; where the reader may not read, a plan reads nothing there, `farcast storage ls`, `farcast storage usage`, a download and `farcast secret ls` are refused or, with `--yes`, read as the writer, and `farcast storage rm`, `farcast secret rm`, `farcast storage key rekey` and `farcast release` read as the writer only after their question or `--yes`; under `--yes` a plan's reads are the writer's too; plans take the project number from the instance's record; on the certificate route every command refused there until M3b.11 now runs; its twelfth, M3b.12, was built 2026-12-16 to 2026-12-17 in the CLI, with its local config, its cluster and registry clients, the rehearsal, the compute and storage adapters and the Apple app, and was walked 2026-12-21 but for the warnings, an expired anchor and the app: `farcast instances` and `farcast world` now name each role's route and how near this machine's anchors are to their end, and `farcast instances` lists pending installs and device adds; on the certificate route `farcast world` lists the instance's pool's providers at Google's IAM API as the instance's reader, counting those this machine does not know, never an ID; every command warns of an anchor near or past its end and of a pending install a week old; an expired anchor has its own error kind; every account a cluster's, Google's or a registry's error names is withheld, with the exceptions `docs/backlog.md` B46 and B48 record (B37's ended with M3b.14); the app reads the new documents and holds the pasted lines' parser; its thirteenth, M3b.13, was built 2026-12-18 in the CLI, with its local config, its device key store and its storage client, and was walked 2026-12-21 and 2026-12-27, but not a run again after a failure on this machine: `farcast release` prints, for a project Owner to paste into Cloud Shell, the block that deletes what the instance's setup made in Google, once the instance's cluster, image registry and storage bucket are deleted, and removes the instance's record last, so a failure on this machine keeps it and running `release` again finishes; the commands that would create a bucket or a registry refuse an instance being released; its fourteenth, M3b.14, was built 2026-12-18 to 2026-12-19 in the CLI, with its local config, its device key store and the compute adapter, and was walked 2026-12-21, but not `--google-made-key`, `--coordinates` or the console steps: `farcast install` makes this machine's keys and shows, on stdout alone, a block for a project Owner to paste into Cloud Shell, the same setup as console steps and the keys' public certificates; it takes back the line the block prints, or the project's number, verifies the setup at Google, and records the instance and creates its cluster only after its cost question, making nothing billable before it; a key Google made is taken only with `--google-made-key`, after a question at a terminal, never under `--yes`, and `--credentials` is gone; a pending install can be resumed, shown again or abandoned, and abandoning one prints the block that deletes what its setup made; the compute adapter now requires the instance's own node account. M3b's install walk ran 2026-12-21, in a project in the operator's own organization where key upload is blocked, with a release farcast and no service-account key on the Mac: it installed one instance from the paste, put its reader and writer to work, released it and pasted the teardown blocks, and the cloud was back at its baseline after. It found three defects, fixed the same day: an instance name may not begin with `farcast-`, since `farcast release` stranded such an instance's registry and bucket; `farcast install`'s prompt joins a setup line a terminal broke; and a teardown block reads a deleted account absent by the project's account list, so a second paste ends complete. A free walk the same day walked the last two fixes against Google. On 2026-12-27 [another walk](docs/runbooks/install-wizard-terminal-walk.md) made a whole FarCast with one yes at a terminal, its storage open, and released it by plan and confirm. The rest is not yet built. A Google account, a billing account, a privileged setup in the browser once per instance, since M3b.14 the block or the console steps `farcast install` shows, the once-per-project part folded in, and, under ADR 0024, for each device added, renewed or revoked and to tear an instance's setup down once it is released or its pending install is abandoned, and reading the bill stay outside any app.

When opened, the app provides two functions: (1) **Install** — a guided process to deploy FarCast to a cloud environment, where the app shows certificates it made on the device, and the operator pastes them into their cloud provider's console; nothing secret leaves the device, and a provider-made secret is used only where the certificate route is closed, and then it is named and consented ([ADR 0024](docs/adr/0024-paste-the-certificate.md), accepted in part 2026-11-22; only its M3a probe and offline code, M3b.1's addition to that code and M3b.2's to the CLI's local config (2026-11-26), and M3b.3's to the CLI's cloud credential code, its cluster client's package (2026-11-27), are built and were used by no command before M3b.7 but for the installer key's load, which now refuses a blank key and quotes nothing of a file that does not parse, and two fixes of the cluster client's token mint, which now keep a token endpoint's unparsable answer out of its errors; a separate fix the same day, outside M3b's plan, keeps an API server's unparsable answer out of the cluster API's errors; M3b.4's to the compute and storage adapters (2026-11-30) are built too, used by no command but for the compute adapter's token source, which farcast's registry calls use since M3b.9, and the storage adapter's, which farcast's storage calls use since M3b.10, farcast's environment, from which four more variables are now removed, and the stored key the compute adapter's cluster client takes, which must now be a service-account key; M3b.5's new CLI code that renders the Cloud Shell blocks and the console guide (2026-11-30 to 2026-12-01) is built too, used by no command before M3b.13; M3b.6's CLI code that parses the pasted lines and verifies a device's enrolment (2026-12-01) is built too, used by no command before M3b.14, though `farcast` then included the device key code of M3a and M3b.1 only through code that opens no key; M3b.7's CLI code (2026-12-01 to 2026-12-02), which names each instance record's identity routes, refuses a record an earlier farcast wrote and opens every cluster client's credential in one route-aware place, is built too, the first M3b step commands use, though the certificate route it opens, for the reader alone until M3b.8, served only the tests' records before M3b.14; M3b.8's CLI code (2026-12-02 to 2026-12-04), which opens the instance's writer only after a command's consent, on the certificate route too, for the cluster, is built too; M3b.9's CLI code (2026-12-05 to 2026-12-06), which hands the compute adapter a token farcast mints for the role, but in `farcast install`, until M3b.14, and `farcast release`, until M3b.10, and creates or checks the instance's image registry and its pull grant, and pushes to it, as the writer only after a command's consent, is built too; M3b.10's CLI code (2026-12-11 to 2026-12-13), which hands the storage adapter a token farcast mints for the role, asks before `farcast storage cp` uploads and `farcast secret set` writes, and makes every `farcast storage rm` that finds an object ask, is built too; M3b.11's CLI code (2026-12-15 to 2026-12-16), which makes a plan's reads of Google and the storage reads made before a question the instance's reader's and has `farcast reader grant` grant that reader the instance's image registry and storage bucket, is built too; M3b.12's code (2026-12-16 to 2026-12-17), which lists pending installs in `farcast instances`, warns of a stale one and of a device's anchor near its end, and ports the pasted lines' parser to the app for its install wizard, is built too; M3b.13's code (2026-12-18), which has `farcast release` print the block that deletes what an instance's setup made, once the instance's cloud resources are deleted, is built too; M3b.14's CLI code (2026-12-18 to 2026-12-19), with which `farcast install` shows the setup to paste, takes back the line it prints, verifies the setup and records and creates the instance only after its cost question, is built too; M3a was walked 2026-11-23 and passes in a project in the operator's own organization, and on 2026-11-24 GKE's DNS endpoint accepted a token impersonated from a device's federated reader token; M3b.7 to M3b.14 were walked 2026-12-21 on the certificate route, from `farcast install` to `farcast release`, the fallbacks and the app not), and (2) **Connect** — open a FarSight session towards a running FarCast instance. Install runs on macOS only, from the GUI or the CLI, because among the GUI clients only the Mac app holds the keys of the operator's cloud identity; thin clients hold no cloud credential ([ADR 0018](docs/adr/0018-thin-device-storage.md)). Connect is available from every client.

Once connected via the GUI, FarSight presents the instance as a map. Every running application is a panel in its place, grouped by the namespace it was deployed into and labelled with the repository it came from, with its connections drawn and graded by what FatLine has seen. FarCast's own four components are not panels: the instance's frame is FarCast's, its gates FatLine's and the spending on its label TechnoCore's. A FarCast button in its header carries their state, and where the header is too short for it, as at the farthest zooms, folds into the instance's chip as one dot, drawn only where one of them has an alert or is stopped or starting. On request it lays their four cards over the instance, each drawn at the map's zoom as a panel is, so a card is read by zooming in. Nothing that matters is hidden: to use an application, the camera flies to it. Each panel shows the application's own web interface. The goal is that every request a tile makes is proxied through FatLine. The user's local network would then see an encrypted connection to the instance, with its volume and timing, but not which applications they use, and their point of presence on the internet would be the FarCast instance.

No channel is proven yet. Nothing is claimed for a platform until its packet-capture gate passes ([ADR 0021](docs/adr/0021-farsight-native-client.md)). The 2026-11-11 probe ran on macOS 27 and the iOS 26.0 simulator, with no packet capture and no physical device:
- it saw `fetch`, images, video and WebSocket reach the in-app proxy;
- it saw WebRTC's STUN requests leave directly;
- `dns-prefetch` is believed, from source only, to reach the device resolver.

A channel is listed as proven per platform once that platform's capture gate passes.

The **FarSight server** runs inside the FarCast instance and keeps the tile registry, sessions and layout state. The operator's own surfaces (dashboard, keeper, seal, and on macOS the install wizard) are native views in the client. The clients are native per platform family, with Swift/SwiftUI on Apple first; that is accepted, only the clients' prototype step is built, and the server is not built.

---

## Naming

All component names are drawn from Dan Simmons' *Hyperion Cantos*. Each name reflects the component's role by design, not decoration. Full reference → [`docs/hyperion-reference.md`](docs/hyperion-reference.md)

---

## Instance Lifecycle

```
install → connect → run → release
```

- **Install** — create a new instance from a base image; operator must set a cost limit
- **Connect** — deploy FatLine and bind its mTLS load-balancer carrier; storage is unsealed and sealed through its tunnel
- **Run** — operational state; execute repositories via Planck
- **Release** — terminate the instance

---

## CLI Quick Reference

```bash
# Install an instance (cost limit is mandatory)
farcast install --name my-instance --cost-limit 100   # shows a setup to paste, then waits for the line it prints

# Run a repository on an instance
farcast run my-instance github.com/username/repo

# List the applications running on an instance
farcast ps my-instance

# View cost breakdown
farcast costs my-instance

# View what applications actually use — compute against what they reserve,
# network against what they declared
farcast usage my-instance

# Connect to a FarCast instance via FarSight
farcast connect my-instance

# Re-apply FatLine's workload to a connected instance
farcast redeploy my-instance

# Terminate an instance
farcast release my-instance
```

*Implemented today: `install`, `connect`, `redeploy`, `release`, `instances`, `world`, `storage`, `secret`, `keeper`, `kernel`, `toolchain`, `reader`, `git-credential`, `build`, `run`, `ps`, `logs`, `costs` and `usage` (plus `version` and `help`). Only `chat` is still a stub, waiting on Phase 6.2.*

Full CLI reference → [`farsight/cli/README.md`](farsight/cli/README.md)

---

## Module READMEs

Each module folder contains its own `README.md` with:

- Purpose and responsibilities
- Architecture and internal design
- API and interfaces exposed to other modules
- Configuration reference
- Implementation notes and language specifics

| Module | README |
|---|---|
| TechnoCore | [`technocore/README.md`](technocore/README.md) |
| Planck | [`planck/README.md`](planck/README.md) |
| FatLine | [`fatline/README.md`](fatline/README.md) |
| Concourse | [`concourse/README.md`](concourse/README.md) |
| DataSphere | [`datasphere/README.md`](datasphere/README.md) |
| Shrike | [`shrike/README.md`](shrike/README.md) |
| AllThing | [`allthing/README.md`](allthing/README.md) |
| FarSight | [`farsight/README.md`](farsight/README.md) |
| SDK | [`sdk/README.md`](sdk/README.md) |
| Manifest Spec | [`manifest/README.md`](manifest/README.md) |

---

## Status

> Phases 0 through 5 are complete. The lifecycle works end to end and is **validated against real cloud infrastructure**, not only unit tests.
>
> **Phase 0–1 (foundation and provisioning):** the manifest parser, the Go SDK, and the FarSight CLI driving Planck's GKE Autopilot provider behind a private control plane, with a mandatory cost limit and an image registry of the instance's own.
> **Phase 2 (the boundary):** FatLine's mTLS tunnel and deny-by-default egress, Shrike's policy engine, and `farcast connect`, which compiled FatLine's image locally with the Go toolchain and deploys it pinned by digest — no container engine anywhere. Since [ADR 0023](docs/adr/0023-one-download-farcast.md) M1 (built 2026-11-13, walked 2026-11-14) a farcast built by the release tool pushes the image it carries instead, and compiling is `--source`'s. A farcast built from source still compiles it.
> **Phase 3 (storage):** DataSphere's encrypting store, both blob formats, the operator-held keyring, the GCS adapter, and the in-cluster keyholder that never receives the master key. The provider holds opaque name tokens and ciphertext, confirmed independently with `gcloud`.
> **Phase 4 (running applications):** the kernel meters spending on two signals and enforces the limit; a `./farcast` manifest becomes workloads; `farcast run` reads a repository **inside the instance**, shows the operator what it declares, builds it there and deploys it — so deploying does not depend on the machine you happen to be sitting at; and each application reaches only the hosts it declared, identified by a credential it holds rather than by where it sits.
>
> **Phase 5 (intelligent resources), complete — closed by [one consolidated walk](docs/runbooks/phase-5-session-a.md#results--walked-2026-11-10) on 2026-11-10:** TechnoCore now sees what applications actually *use*, not only what they reserve — CPU and memory from the cluster's own metrics, network traffic from the boundary that carries it — and right-sizes application reservations against it. Two of 5.2's four bullets are answered by a **refusal** rather than an implementation, with the reasoning recorded: request latency cannot be measured without breaking the confidentiality FatLine exists to provide, and replica count cannot be inferred from a resource measurement when the manifest never said whether an application may correctly run twice. Adapting is off by default; the advice is published either way.
>
> Section 5.3 completes the SDK's environment: `farcast.Config()` reads an application's configuration and **refuses the platform's own namespace** — one entry of which is the application's egress credential — and `farcast.Secrets()` reads secrets that live as encrypted objects in the instance's storage, never as a Kubernetes Secret. The boundary that buys was stated plainly rather than implied — at the time, a secret was confidential from the cloud and **not** from a neighbouring application, because every application shared one storage scope. [ADR 0018](docs/adr/0018-thin-device-storage.md) has since closed that: every application has its own scope and its own identity, so the boundary is the application. What the keyholder enforces on top is unchanged — no application creates or destroys a secret.
>
> Section 5.4 puts the first keeper on the operator's own hardware: a device holding a derived bundle and its own leaf — never the keyring, never the CA key — that hands a restarted keyholder its material back without waking anyone. It refuses a deliberate seal, refuses beyond a budget, and writes every push to a local ledger the cloud can neither reach nor erase. Because that budget is a tripwire a patient adversary stays under, the keyholder now labels each of its processes so `keeper status` can ask the sharper question: not how often we re-seeded, but **how many distinct processes** we re-seeded. Two pushes into one live process is what a solicited handover looks like from outside. It is delivered for the desktop and was **walked on 2026-10-06**. The re-seed, both independent refusals of an operator hold, the budget refusal and the solicitation audit were all confirmed against a real cluster, and the audit was seen reporting both a clean fleet and a flagged one. **On 2026-11-10 it was walked with a second machine** that held the keeper binary and nothing else: the device property itself, a ledger that survives a reboot, and two devices whose budgets read as one total. The in-cluster key-id pin was built on 2026-10-08 and walked on 2026-11-10. After a rotation, a restarted replica refuses a lost device's old bundle with nothing left serving to compare against, and a keeper's leaf can push only the bundle it was issued for. So rotating and rekeying now bind a device that is not honest, as well as an honest one. Two limits are stated rather than implied: a desktop cannot bind the material to hardware, and a scope's name key cannot rotate, so a lost bundle can always compute where objects are stored. The section's planned ADR — [thin-device storage through the keyholder](docs/adr/0018-thin-device-storage.md) — found that a tablet reading storage and two applications being unable to read each other's are the *same* missing thing, identity on the keyholder's data path — and that prerequisite is now built, together with the per-application scopes on top of it: the keyholder admits only callers presenting a leaf from the instance CA and refuses them at the handshake rather than in a handler, and every application has its own key space — so a neighbour cannot compute the stored name of its objects, let alone open one. `farcast run` mints each scope and hands it to a serving keyholder before the workloads exist, and **will not unseal a sealed one**, because pushing a bundle to a sealed keyholder *is* an unseal and a deploy must not perform that as a side effect. The shared application scope is gone. This work sits beyond Phase 5's own sections and is not counted in them. It was **walked on 2026-10-06**, and again on 2026-11-10: an unidentified client is refused at the TLS handshake with no HTTP status at all, and a neighbour's objects — ordinary ones as well as secrets — are refused even when the caller claims the neighbour's own scope name.
>
> Phase 7 has begun: its prototype step is built (the app world map, and on macOS the read-only Connected view, whose first live read is not walked), and so are [ADR 0023](docs/adr/0023-one-download-farcast.md)'s M0 to M2, with M1 and M2 walked, M2 without a reader. Phase 6 has begun too: its first step, the contract between applications and AllThing, is built, and nothing answers yet. Phase 8 is in specification.

| Module | Spec | Implementation |
|---|---|---|
| TechnoCore | 🟡 In progress | 🟡 Kernel, two-signal cost ledger, protective shutdown, per-application usage profiles, and right-sizing of application reservations (off by default) |
| Planck | 🟡 In progress | 🟡 GKE Autopilot provider, instance image registry, manifest→workload translator (each application gets its own storage identity and key space), in-instance build and manifest read |
| FatLine | 🟡 In progress | 🟡 Core proxy: mTLS tunnel, deny-by-default egress, per-application egress policy |
| Concourse | 🟡 In progress | 🟡 The route record, the shape of a published application's Pod, and the kernel's cost guard for public traffic ([ADR 0026](docs/adr/0026-publishing-an-application.md) P1 and P2, offline but for the kernel, which ran with nothing published on 2026-12-27). The programs of the visitors' entrance, the app's door and the certificate renewer are built too, and `farcast publish`, which starts them: `add`, `check`, `budget`, `rekey` and `rm` (P3, offline). No application was ever opened on a real instance |
| DataSphere | 🟡 In progress | 🟡 Encrypting store, blob formats v1+v2, keyring, GCS adapter, in-cluster keyholder with a mutually-authenticated data path, one key space per application, operator-only secrets subtree |
| Shrike | 🟡 In progress | 🟡 Policy engine, with violations *and* allowed traffic attributed to the application that caused them; deployed as a sidecar beside FatLine |
| AllThing | 🟡 In progress | 🟡 The contract: the wire format, its fixtures, and the reading of a request. No gateway, no model |
| FarSight | 🟡 In progress | 🟡 CLI: the full `install → connect → run → release` lifecycle, plus `redeploy`, `instances`, `world`, `storage`, `secret`, `keeper`, `kernel`, `toolchain`, `reader`, `git-credential`, `ps`, `logs`, `costs`, `usage`; engine-less image build (`build`); `--plan` and `--confirm` on every command that writes to a cluster (ADR 0023 M2, built; walked 2026-11-24 for `connect` and `redeploy`, without a reader), and on `release` (walked 2026-12-27) (GUI, Phase 7: its prototype step built, the app world map and on macOS the read-only Connected view) |
| SDK | 🟡 In progress | 🟡 Go: logging, storage, config and secrets live — a `Secret` that refuses to print or marshal itself, and a storage client that proves which application it is; an AI client built to AllThing's contract, which no instance answers yet |
| Manifest Spec | ✅ Complete | ✅ Parser + tests |

*Legend: ✅ complete · 🟡 in progress · 🔲 draft / not started.*

---

## Future Concepts

The following components are planned for future implementation phases but are not part of the initial scope.

### TimeTomb — Snapshots & Recovery

*Hyperion origin: Sealed artifacts immune to change (the Time Tombs).*

TimeTomb will provide point-in-time snapshots of an entire FarCast instance — state, configuration, and DataSphere volumes — allowing operators to freeze, restore, and clone instances. This would extend the instance lifecycle with a **Snapshot** step between Run and Release, enabling recovery from failures and migration between cloud providers.

---

*Sofmon FarCast — [www.sofmon.com](https://www.sofmon.com)*