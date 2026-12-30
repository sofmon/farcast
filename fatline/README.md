# FatLine

> Networking layer — routing, proxy, encryption, application traffic in/out.

> **GKE Autopilot constraint ([ADR 0003](../docs/adr/0003-gke-autopilot.md)):** FatLine runs as a **userspace** L4/L7 proxy (a normal container — no privileged or host-network access). The deny-by-default egress boundary is enforced by always-on Kubernetes NetworkPolicy, not kernel interception. A future kernel/eBPF data plane (the Rust option in [ADR 0002](../docs/adr/0002-backend-language-strategy.md)) would require a GKE Standard/hybrid node pool. **Private nodes** (no external IPs) plus controlled egress — Cloud NAT vs. proxy-only — is a FatLine-phase decision, deferred in [ADR 0004](../docs/adr/0004-private-control-plane.md).

FatLine is the **sole networking layer** of a FarCast instance. Everything that enters or leaves an instance passes through it: the operator (and later the FarSight GUI) reaches the instance *inbound* over an encrypted tunnel, and applications reach the internet *outbound* through a deny-by-default proxy. It is router, proxy, and encryption boundary in one — and it is the first thing Phase 2 builds, because the security boundary must exist before anything runs on the instance.

This document specifies **Phase 2.1 — the core proxy**: the FatLine *artifact*. The actual point of presence (how an operator's laptop reaches FatLine across the internet) and the `farcast connect` command are wired in **2.3**; Shrike (the inspector) is **2.2**; the per-app NetworkPolicy and the proxy-address environment (no sidecar, as it shipped) that make FatLine unbypassable are **Planck 4.2**. 2.1 builds the proxy and defines clean seams for the rest.

> **Status.** **Phase 2.1 (core proxy) — implemented** (`go test -race`, `go vet`, `golangci-lint` all clean). It delivers the FatLine artifact: the **mTLS tunnel server** (ingress), a stdlib-only **client tunnel library** (the import surface `farcast connect` consumes in 2.3), the **per-instance-CA crypto/identity** package, the **deny-by-default egress proxy** + concurrency-safe **allowlist engine** (fed from parsed manifest `external` declarations), the **connection lifecycle**, and the **Shrike event seam**. The two shared-mutable-state paths ([ADR 0002](../docs/adr/0002-backend-language-strategy.md)) — the allowlist and the session table — carry `-race` tests; mTLS and the egress proxy are exercised over loopback/`httptest` with an in-test ephemeral CA (no cloud, protecting the cost pillar). It ships **no public data-plane ingress** — the carrier (point of presence) is bound at 2.3 ([ADR 0005](../docs/adr/0005-fatline-data-plane-ingress.md), *deferred-hybrid*), so 2.1 adds **zero** new cloud spend. **Out of 2.1 scope, since shipped:** [`farcast connect`](../farsight/cli/README.md) (2.3), [Shrike](../shrike/README.md) (2.2), FatLine in-cluster deploy + mTLS-Secret provisioning (the 2.3 `connect` bootstrap — the `identity`/`deploy` packages below), and FatLine's **image**, which `connect` now pushes to the instance's own registry with no container engine anywhere in the loop ([ADR 0007](../docs/adr/0007-instance-owned-image-registry.md)): since [ADR 0023](../docs/adr/0023-one-download-farcast.md) M1 the image a release farcast carries, compiled only for `--source` or by a farcast built from source. **Since shipped too:** the per-app deny-egress NetworkPolicy (Planck 4.2, the proxy address delivered as environment with no sidecar), and the per-app egress policy ([4.4](#per-application-egress-phase-44)).

---

## What FatLine is — and isn't (2.1 scope)

**It is** the data-plane networking layer, built as an ordinary userspace Pod:

- the **ingress tunnel** — an mTLS server the operator/SDK dials *into* the instance, multiplexing many concurrent streams over one mutually-authenticated session, sized for the Phase-7 GUI, not a thin CLI RPC;
- the **egress proxy** — a deny-by-default forward proxy that lets an in-instance app reach *only* the external hosts its `./farcast` manifest declares, and nothing else.

**It is not** the control plane. FatLine does **not** proxy `kubectl`/`client-go`; that is the private Kubernetes API server, a separate trust domain reached over Google IAM ([ADR 0004](../docs/adr/0004-private-control-plane.md)). FatLine's tunnel runs on FarCast's *own* per-instance CA, not Google IAM, keeping the sovereign data path free of any central dependency.

**It is not** `farcast connect` (the CLI client is 2.3 — 2.1 ships the library it imports), **not** Shrike (the inspector is 2.2 — 2.1 ships only the event seam it consumes), **not** the thing that makes itself unbypassable (the always-on NetworkPolicy + sidecar are Planck's translator, 4.2), and **not** multi-tenant per-app policy (live per-app allowlist population is 4.4 — 2.1 fixes the tenant-keyed seam).

Throughout, the framing is strict: 2.1 either **delivers** a thing or **defines a seam** for it. The [deferred seams](#deferred-seams) table draws every line.

---

## Architecture & package layout

```
fatline/
├── README.md                       ← this file
├── docs/                           ← call.md, how one application calls another, and its fixtures
├── fatline.go (+ types.go, limits.go) ← PUBLIC: Server, Config, New, Serve, Status, ReloadAllowlist, ConnStatus, Egress, ErrDenied
├── event/                          ← PUBLIC leaf: Event, Kind, Sink, SlogSink, BufferedSink (the Shrike seam)
├── tunnel/                         ← PUBLIC: client tunnel library (the 2.3 `connect` import surface)
│   └── tunnel.go                   ←   Connect(ctx, endpoint, ClientIdentity) → *Conn; Conn; ClientIdentity
├── identity/                       ← PUBLIC: operator-side mTLS mint/load for `connect`  (2.3)
│   └── identity.go                 ←   Mint(instance) → Material; (*Material).DialTLS; OperatorURI/ServerName
├── deploy/                         ← PUBLIC: renders FatLine's own K8s workload YAML      (2.3)
│   └── deploy.go                   ←   Render(Config) → apply stream (Namespace/Secret/Deployment/Service)
├── cmd/
│   └── fatline/
│       └── main.go                 ← thin server entry: load mTLS + allowlist, Serve until SIGINT
└── internal/
    ├── proxy/                      ← egress forward/CONNECT proxy; hot loop behind the Egress seam.
    │                                 call.go carries the calls between applications
    ├── router/                     ← session table + connection lifecycle, and the gate on
    │                                 connections that have not authenticated           (race-tested)
    ├── crypto/                     ← mTLS *tls.Config builders + per-instance CA mint/load helpers
    └── allowlist/                  ← concurrency-safe, manifest-fed allowlist          (race-tested)
```

The wiring mirrors [Planck](../planck/README.md)'s [`database/sql`](https://pkg.go.dev/database/sql) shape — a dependency-light **public root** plus **internal** implementation, with a public surface *only* where another module imports it:

- **`fatline`** (root, public) declares `Server`, `Config`, `New`, `Serve`, `Status`, `ReloadAllowlist`, `ConnStatus`, and the `Egress` seam. TechnoCore and tests import it for the types.
- **`fatline/event`** (public leaf) holds the `Event`/`Sink` Shrike seam. It is a separate leaf because Shrike lives *outside* `fatline/` yet `internal/proxy` also depends on it — a leaf keeps that shared dependency cycle-free.
- **`fatline/tunnel`** (public) is the **client** side — the dialer that presents the operator's certificate and returns an `*http.Client` routed through the instance. It is public, not internal, because the Go clients consume it: `farcast connect` (2.3), and the CLI the macOS app bundles. Native FarSight clients implement the same wire contract themselves ([ADR 0021](../docs/adr/0021-farsight-native-client.md) decisions 1 and 7).
- **`fatline/identity`** and **`fatline/deploy`** (public, added 2.3) are the operator-side bootstrap surface `farcast connect` consumes: `identity` mints the per-instance CA + operator/server leaves, makes the two leaves new from that CA at every `redeploy` (since 2026-12-25), and assembles the dial credential (wrapping `internal/crypto` so it stays internal); `deploy` renders FatLine's own Autopilot-compliant workload YAML — the same render [`farcast redeploy`](../farsight/cli/README.md) re-applies to an already-connected instance, so a replacement workload can never be shaped differently from the one the bootstrap laid down. That rendered pod template carries a `farcast.sofmon.com/mtls-hash` annotation fingerprinting the mounted mTLS material: Kubernetes updates a mounted `Secret` in place and FatLine reads its certificate once at start-up, so without the fingerprint a rotation would leave the Deployment spec byte-identical — restarting nothing, while `kubectl rollout status` reports success against a Pod still serving the old certificate. Neither depends on a Kubernetes client ([ADR 0006](../docs/adr/0006-connect-bootstrap-kubectl.md)).
- **`fatline/internal/allowlist`** and **`fatline/internal/router`** hold the two shared-mutable-state paths [ADR 0002](../docs/adr/0002-backend-language-strategy.md) singles out for race tests — the dynamic allowlist and the session table — so they are first-class packages, not buried in `proxy`.
- **`fatline/internal/proxy`** is the egress hot loop, behind a language-neutral `Egress` interface so the benchmark-gated Rust data plane ([ADR 0002](../docs/adr/0002-backend-language-strategy.md)) can drop in later without caller churn.

**Where the deployed image comes from.** `deploy` renders the workload; it does not build the image — and neither does an operator with a container engine. The [FarSight CLI](../farsight/cli/README.md) puts it into the instance's **own** registry ([ADR 0007](../docs/adr/0007-instance-owned-image-registry.md)). Since [ADR 0023](../docs/adr/0023-one-download-farcast.md) M1 (built 2026-11-13; walked 2026-11-14), a release farcast pushes the layer it carries — `./fatline/cmd/fatline` compiled for `linux/amd64` by the release tool, `farcast-release`, with the pinned Go and one recipe (`CGO_ENABLED=0`, `-mod=vendor`, `-trimpath`, `-buildvcs=false`, `-s -w`), laid onto a digest-pinned distroless base — to `<instance-registry>/system/fatline:<version>`, after checking that the image it assembles is the digest compiled into it. With `--source <dir>` it instead compiles that checkout with the Go on the operator's machine and pushes under `source-<digest>`, recorded as operator-built; a farcast built from source does the same for a missing image, recorded as a development build. Either way the push goes through a standard-library OCI client: no docker, no podman, no daemon, and no Sofmon-published feed in the runtime path. What the CLI then hands `deploy.Config.Image` is the digest (`image@sha256:…`), not the tag, so whoever can later write that tag cannot swap FatLine under a running instance — and an explicitly passed `--fatline-image` must itself be digest-pinned, and is deployed exactly as the operator named it. The independent check of a release's FatLine is a rebuild with `farcast-release` at the same commit, giving the same binary, layer and manifest digest; `./check.sh` makes that check on the dev Mac, and the second-host gate has not run; the earlier `fatline/Containerfile` reference build, which could reproduce at best the binary, is retired.

Two commands walk that path, and they walk *the same code*: `farcast connect` on the first deploy, and `farcast redeploy` for an instance that is already connected — how a fix to the boundary reaches a running instance without destroying it. Image resolution, the build confirmation and the digest pin are shared rather than copied, so the bootstrap and the fix that follows it cannot drift on where the instance's network boundary gets its code from. Intent differs in exactly one place: on a redeploy an explicit `--source` **forces** a rebuild. Since ADR 0023 M1 the reason is that an operator build is its own image, under its own `source-…` tag and its own record, while the version tag holds only the image the farcast carries — so `--source` always builds and nothing else does in a release farcast (a farcast built from source carries no image and compiles one), and later commands keep that build until `--embedded` replaces it.

FatLine lives in the **root module** (single `go.mod`, per [AGENTS.md](../AGENTS.md)) and must **not** import `sdk/go` (a separate module). `ConnStatus` is defined here; the SDK keeps its own copy and maps over the wire.

---

## The two planes

### Ingress — the mTLS tunnel

The operator (CLI now, GUI in Phase 7) opens **one** mutually-authenticated TLS session and multiplexes many concurrent proxied streams over it, with per-stream flow control. The default framing is **HTTP/2-over-mTLS** — native multiplexing, stdlib, GUI-sized — kept behind the `fatline/tunnel` package so it is a swappable internal detail, not a wire contract callers depend on. *(2026-11-11: under [ADR 0021](../docs/adr/0021-farsight-native-client.md) decision 1, the tunnel's HTTP/2 over mutual TLS 1.3 is the wire contract native clients implement, held to it by conformance vectors. Changing it is a contract change.)*

Both ends authenticate (see [the mTLS model](#the-mtls-model)). The server is configured with `tls.RequireAndVerifyClientCert` against the per-instance CA, so an unauthenticated peer is dropped at the TLS handshake — **deny-by-default at the front door**, before any stream is routed or any allowlist consulted. This is a non-relaxable invariant: a future carrier may change *how* bytes arrive, never *whether* the client cert is verified.

In **2.1 there is no public carrier.** The server listens on a ClusterIP Service and is exercised loopback / in-process (`net.Pipe`, `httptest`) and optionally in-cluster. *How the operator reaches it across the internet* — the point of presence — is bound at **2.3** ([ADR 0005](../docs/adr/0005-fatline-data-plane-ingress.md)): the pre-committed default is a single mTLS-gated L4 passthrough load balancer (TLS terminated in FatLine, so the cloud carries only ciphertext); a control-plane port-forward path is the documented fallback. 2.1 commits to the *tunnel*, not the *carrier*.

#### What a stranger may hold

*(Built 2026-12-23, tested offline, not walked.)* The tunnel's listener sits behind a public load balancer, so anyone can open a connection to it. Until a peer has proved its certificate, this is all it gets. The limits are constants in [`limits.go`](limits.go), not flags: none depends on the deployment, and a flag could only loosen the boundary.

| Limit | Value | What it cuts |
|---|---|---|
| TLS handshake | 10 s for the whole handshake | a silent client, a hello sent a byte at a time, a client that never answers the certificate request. Sending a byte does not extend it |
| Connections that have not authenticated | 64 per replica | the **oldest** waiting connection, when one more arrives |
| Request headers | 10 s on HTTP/1. On HTTP/2, Go's own 10 s for the client's preface and 2 s for its first frame, then the idle limit | an admitted peer that starts a request and does not finish its headers |
| Idle connection | 2 min with no request open | an authenticated connection nobody is using. `fatline/tunnel` lets go first, at 90 s, so a client never starts a request on a connection the server is closing. A client in another language must also let go before 2 min, or retry |

- **No limit reaches an open stream.** The listener sets no `ReadTimeout` and no `WriteTimeout`: on HTTP/2 both are deadlines on a stream's whole life, so either would cut a long transfer. HTTP/2 stops the idle clock while any stream is open, however quiet. A peer that vanishes mid-stream is found by TCP itself, by keep-alive or by data it never acknowledges.
- **At the cap the oldest goes, not the newcomer.** Refusing the newcomer would let 64 silent connections, renewed every 10 s, keep the operator out. A healthy peer authenticates in a few round trips and is among the newest, so pushing it out takes 64 more connections within those round trips.
- **64 is sized by memory.** Measured with Go 1.27.4 on the dev Mac, a stranger's connection costs about 11 KiB when silent and about 320 KiB when it sends as much of a handshake as Go will buffer: about 20 MiB for 64, in a container that requests 128. That is Go's own memory; the kernel's socket buffers come on top and were not measured.
- **There is no cap per source address, because FatLine cannot rely on seeing the client's.** The Service sets no `externalTrafficPolicy`, so it is `Cluster`. On GKE's Dataplane V2, which Autopilot uses, a node that forwards a connection to a Pod on another node [replaces the client's address with its own](https://docs.cloud.google.com/kubernetes-engine/docs/concepts/service-load-balancer). A cap per address would count the operator together with every stranger who arrived through the same node. `Local` would keep the address, and would also show it to FatLine and its log on every connection; that is a separate decision.
- **Cuts are logged sparingly:** one line on the first, then at most one a minute with the total since start, and with no address.

What this does not stop is a flood. Each handshake a stranger starts still costs CPU, and each that fails still writes one line to FatLine's log, with the address it came from as FatLine sees it (`net/http`'s own line, as before). A stranger fast enough to open 64 connections within the operator's handshake can still push it out. An admitted peer is not capped.

### Egress — the deny-by-default forward proxy

An in-instance app's outbound traffic is a standard forward-proxy flow. FatLine is what the SDK's `farcast.Net().HTTPClient()` points at; the proxy URL is discovered from a Pod env var (`FARCAST_FATLINE_PROXY`) that **Planck injects in 4.2** — 2.1 fixes the contract, not the injection.

- **HTTPS (the normal case): `CONNECT host:443`.** FatLine checks the authority host against the app's allowlist, looks the host up and checks [where it leads](#where-an-approved-name-may-lead), returns `200`, dials the address it checked, then does an **opaque** bidirectional `io.Copy`. It **never terminates TLS to the upstream** — end-to-end encryption to e.g. `api.stripe.com` is preserved and FatLine (and the cloud) see ciphertext only. This is what keeps the cloud *blind to content* on the egress path.
- **Plain `http://` is denied by default** (reason `cleartext_not_allowed`). FatLine refuses to silently proxy cleartext it would itself see and that would cross cloud-carried network in the clear — confidentiality is part of deny-by-default, not just the hostname. The manifest declares a bare hostname with no scheme, so FarCast cannot infer `https` intent; cleartext is therefore a documented, opt-in-only exception, never the default.
- **SNI defense-in-depth.** On an allowed `CONNECT`, FatLine peeks the TLS ClientHello to read `server_name` *without* terminating, and asserts `SNI == CONNECT authority` (case-folded); a mismatch tears the connection down (`sni_mismatch`). The peek is precise: read and **buffer** the leading record bytes, parse the ClientHello from the buffer, then `io.MultiReader(buffer, conn)` into the upstream copy so consumed bytes are replayed unchanged. The only degraded mode is authority-only matching — it **never fails open** to no check. (This is defense-in-depth, not a cryptographic guarantee — see [Known limitations](#known-limitations).)

**Deny behavior.** A denied request gets a `403` (a policy denial, not a `407` proxy-auth challenge); `CONNECT`-level denials surface a sentinel `ErrDenied` so app code can `errors.Is` it. The denied host is **never dialed** — the cloud sees no connection attempt. Exactly **one** structured `Event` is emitted *before* the caller is answered, so Shrike's *block-and-alert* (2.2) is satisfiable. This mirrors the SDK's existing `deniedTransport` posture in [`sdk/go/net.go`](../sdk/go/net.go).

#### Where an approved name may lead

*(Built 2026-12-25, tested offline, walked 2026-12-27 for the check at start alone: step A1 of [ADR 0022](../docs/adr/0022-app-to-app-through-fatline.md), decision 6.)* The operator approves a **name** on the internet. FatLine makes sure that the name leads there.

- **It looks the host up itself, once, as an absolute name,** and dials the address it checked. A name server that answers differently a moment later changes nothing.
- **An address that is not on the internet refuses the name,** as one `Deny` with `internal_address`, before the caller hears a yes and with nothing dialed. Private, shared, loopback, link-local, documentation, multicast and reserved ranges count, their IPv6 kinds too, and an IPv4 address written inside an IPv6 one counts as itself. One such answer among public ones is enough. The list is in [`address.go`](internal/proxy/address.go).
- **Google's range for Services is on the list** (`34.118.224.0/20`). It looks public and is not.
- **At start FatLine compares the list with its cluster.** Kubernetes tells every Pod the address of its own API's Service. If the list does not hold that address, it does not fit the cluster. FatLine then refuses every external host with `internal_address`, and its log says why. The GKE cluster of the walk of 2026-12-27 passed: FatLine logged no such misfit.
- **A name that is not found** is an `Allow` and then a `Fail` with `dial_failed`, as a host that is down is. The caller gets a `502`.
- **The addresses of one host are tried one after another,** each with an equal share of 30 seconds. IPv4 and IPv6 are no longer tried side by side, so a dead first address costs more time than it did.

#### What an application may hold

*(Built 2026-12-25, tested offline, not walked.)* Only Pods of the instance reach the egress listener. But it shares its process with the operator's tunnel, and an application can be taken over. These are constants in [`limits.go`](limits.go) too.

| Limit | Value | What it cuts |
|---|---|---|
| Request headers | 10 s from the connection's start; for a later request on it, from that request's first bytes | a silent client, and one that sends a byte at a time |
| Size of the headers | 16 KiB, and the 4 KiB Go adds | a client that would fill the memory. It gets a `431` |
| Connections the policy has not let through | 64 per replica, a first guess | the **oldest** waiting connection, when one more arrives |
| Idle connection | 2 min | a client refused for plain HTTP that stays. After a refused `CONNECT` Go closes the connection itself |

- **A connection stops counting when the policy lets it through,** before the host is looked up. So a flood from one application cuts nobody's lookup and nobody's open connection.
- **Measured with Go 1.27.5 on the dev Mac,** both ends in one process: about 15 KiB for a silent connection, and about 35 KiB for one that sends as many headers as it may. So 64 hold about 2 MiB.
- **What stays open:** connections that were let through are not capped, and neither are lookups that wait for a slow name server. [Calls](#calls-between-applications) are.

*(2026-12-26:)* FatLine reads at most one TLS record, 16 KiB, to find the server name in a client's first bytes. And what a client sends together with its `CONNECT` now reaches the host. Before, those bytes were lost.

### Calls between applications

*(Built 2026-12-26, tested offline, not walked: steps A4 and A5 of [ADR 0022](../docs/adr/0022-app-to-app-through-fatline.md)'s phase A. Nothing uses it yet, because `farcast run` still refuses a manifest with `calls`.)*

One application calls another with a `CONNECT` to `<app>.<namespace>.app.farcast`, on the same listener and with the same credential. [`docs/call.md`](docs/call.md) is the contract with callers. This is how FatLine decides:

1. **Who asks,** from the credential.
2. **Whom,** from the policy document, never from a name server.
3. **Whether the caller declares it.**
4. **Whether there is room.**
5. It connects to the address in the policy.
6. Only then it says yes.

After that it looks at how each side begins, which has to be TLS, and the caller's for the name it asked for. Then it copies. It holds no application's key, so it can neither read a call nor pretend to be a caller.

**Every call is one `Allow` or one `Deny`, and an allowed one ends with exactly one more event.** All carry `Proto` `call` and both applications.

| Event | Reason | What happened | The caller got |
|---|---|---|---|
| `Deny` | `call_not_declared` | the application exists, and the caller does not declare the call | `403` |
| `Deny` | `unknown_callee` | no application has the name. The name is the caller's own text, so it is cut to 64 bytes | the same `403` |
| `Deny` | `cleartext_not_allowed`, `sni_mismatch` | the caller did not begin TLS, or began it for another name | a closed connection |
| `Fail` | `capacity` | too many open calls | `503` |
| `Fail` | `dial_failed` | the application was not reached | `502` |
| `Fail` | `callee_silent`, `callee_not_tls` | it took the connection and said nothing, or something that is not TLS | a closed connection |
| `Close` | none | one of the two ended the call | |
| `Close` | `not_begun` | the caller opened the call and said nothing, or went away | a closed connection |
| `Close` | `idle` | nothing moved for 5 minutes | a closed connection |
| `Close` | `policy_changed` | a new policy does not allow it any more | a closed connection |

- **A new policy ends the open calls that it does not allow,** at once. It goes by the names of the two applications and not by the credential, so an ordinary `farcast run` ends none. An open connection to an external host is left alone, as before.
- **The limits** are constants in [`limits.go`](limits.go), and [`docs/call.md`](docs/call.md#while-it-is-open) lists them. The tunnel is under none of them. One application's calls share its speed, however many it opens.
- **Measured with Go 1.27.5 on the dev Mac,** both ends in one process: 256 open calls hold 16 to 19 MiB, of the container's 128. With 64 calls sending as fast as they may, the operator's status request through the tunnel took under 1 ms at the median and 7 ms at the longest. Processor time on a real machine is not measured, and an application that opens and closes calls as fast as it can is held back by nothing.

---

### The inward stream relay (3.2)

The operator sometimes has to reach a service *inside* the instance that must not be reachable from outside it — today the DataSphere keyholder, which is handed key material and must never expose that path to the internet. `POST /_fatline/dial/{route}` relays an opaque, full-duplex byte stream to such a service.

Three properties make it safe to carry the crown jewels over a process whose day job is parsing hostile bytes:

- **FatLine copies; it never terminates.** The caller runs its own TLS session end-to-end with the service, so what crosses this address space is ciphertext under keys FatLine does not hold. There is no code path here that interprets the payload — the relay shares one `netcopy.Duplex` with the egress `CONNECT` path, so there is a single implementation to audit for that property.
- **A caller names a ROUTE, never an address.** Routes are a closed list fixed at deploy time and validated at construction; ordinals address one StatefulSet replica within a configured range, in canonical decimal only. An operator leaf is a credential for reaching what FarCast deployed, not a general port-forward into the cluster's network.
- **It is HTTP/2, not `CONNECT` with a hijack.** This listener negotiates h2, and Go's HTTP/2 server does not implement `http.Hijacker` — so a hijacking design would fail at run time as a *hang* rather than an error. The client refuses a relay that fell back to HTTP/1.1 for the same reason.

Shrike still witnesses that a relay happened: the event carries the route name and byte counts, and never a payload byte.

**Every stream decision names its peer — by role in the log, by token only in Shrike's picture.** *(Since 2026-11-10, [ADR 0015](../docs/adr/0015-what-the-boundary-can-measure.md) decision 7.)* A stream event (`Proto` `stream`) carries `PeerRole` — `operator` or `keeper`, from the same check that makes the `role_refused` decision — and `PeerToken`, an opaque 16-hex token of the verified leaf (`identity.LeafToken`: SHA-256 over a domain label (`farcast-leaf-token-v2`) and the leaf's signed body (`RawTBSCertificate`), truncated — v2 since 2026-11-13, because an ECDSA signature has two valid encodings and hashing the whole DER let one leaf present two tokens, [ADR 0020](../docs/adr/0020-instance-pki-ecdsa-p256.md) decision 4). FatLine's log line gains `peer_role` and **never the token**: the log is provider-readable, and a token is a stable name for one device's leaf for 90 days. The token goes only to Shrike over the in-Pod socket; the operator's machine, which recorded it at `keeper enroll`, is the only place that maps it to a device. Outcomes: `relayed` is an `Allow` carrying the byte counts, `dial_failed` is a `Fail` (it was a `Deny`, against `event.ReasonDialFailed`'s own rule), and `unknown_route`, `role_refused` and `bad_ordinal` are `Deny`s.

**An unknown route's name is recorded cut to a bound.** It is the peer's own text, percent-decoded, so an admitted leaf could otherwise write text of any length, control bytes included, into every log line that records the refusal. The `unknown_route` event carries at most its first 64 bytes, cut on a character boundary and marked `...(cut)` when longer; the log line quotes control and format characters, as slog's text form does for any value (`TestSlogSinkQuotesControlBytesOnTheDefaultLogger` pins it on the default logger the binary uses). The 404 answers `unknown route` and echoes nothing. Shrike keeps none of the name: it folds every unknown route into one `(unknown route)` row per peer ([Shrike](../shrike/README.md#the-tunnel-picture-2026-11-10)).

## The interfaces

The public server root:

```go
// Server is the FatLine data plane: the ingress mTLS tunnel and the
// deny-by-default egress proxy. One per instance.
type Server struct { /* … */ }

// Config is everything FatLine needs to run. mTLS material is minted by
// internal/crypto; the allowlist is built from parsed manifest declarations
// (public types only, so the composition root needs no internal packages).
type Config struct {
	TunnelListen        string              // ingress mTLS tunnel address (ClusterIP in 2.1)
	EgressListen        string              // forward-proxy address (FARCAST_FATLINE_PROXY)
	ServerCert          tls.Certificate     // this listener's server leaf + key
	ClientCA            *x509.CertPool      // the per-instance CA — verifies operator clients
	Instance            string              // which instance this is; required with TunnelListen
	KeeperRoutes        []string            // the stream routes a keeper leaf may open (the keyholder's)
	Allowlist           []parser.External   // egress policy, deny-by-default
	Events              event.Sink          // egress decisions; Shrike implements this in 2.2
	Endpoint            string              // advertised endpoint, reported in status
	Node                string              // this replica's node (FATLINE_NODE), reported in status
}

func New(cfg Config) (*Server, error)
func (s *Server) Serve(ctx context.Context) error    // runs both planes until ctx is done; graceful drain
func (s *Server) Status() ConnStatus
func (s *Server) ReloadAllowlist(decls []parser.External) // atomic egress-policy hot-swap

// ConnStatus reports the boundary's health. The SDK (sdk/go/net.go) keeps its
// own ConnStatus and maps onto Connected over the wire.
type ConnStatus struct {
	Connected bool
	Endpoint  string
	Since     time.Time
	Active    int      // live tunnel streams
	Allowlist []string // declared hosts, for `farcast connect` status (2.3)
	Node      string   // the node of the replica that answered; "" when unknown
}
```

`Node` comes from the Pod's `spec.nodeName`, which the deploy hands the process as a Downward API `fieldRef` env value (`FATLINE_NODE`). It names only the replica that answered — the load balancer hands a connection to one of them — and is served on the mTLS tunnel only.

The public client tunnel (`fatline/tunnel`) — the 2.3 `connect` import surface:

```go
// ClientIdentity is the operator's data-plane credential: a client leaf + key,
// the per-instance CA to verify the server, and the SAN to pin.
type ClientIdentity struct {
	Cert       tls.Certificate
	CA         *x509.CertPool
	ServerName string
}

// Connect mTLS-dials endpoint and establishes the multiplexed session.
func Connect(ctx context.Context, endpoint string, id ClientIdentity) (*Conn, error)

type Conn struct { /* … */ }
func (c *Conn) HTTPClient() *http.Client            // requests route through the instance
func (c *Conn) Status(ctx context.Context) (ConnStatus, error)
func (c *Conn) Close() error
```

The allowlist (`fatline/internal/allowlist`) — built straight from the manifest parser's type:

```go
// New builds an allowlist from parsed manifest `external` declarations
// (github.com/sofmon/farcast/manifest/parser .External{Host, Reason}).
func New(decls []parser.External) *List

func (l *List) Allowed(host string) Decision         // single-tenant convenience
func (l *List) Allow(tenant, host string) Decision   // tenant-keyed seam (4.4)
func (l *List) Reload(decls []parser.External)        // atomic hot-swap
func (l *List) Snapshot() []parser.External

type Decision struct {
	Allowed bool
	Host    string
	Reason  string // allow → the manifest reason; deny → not_in_allowlist | cleartext_not_allowed | sni_mismatch
}
```

The egress seam (the Rust/benchmark boundary, in the `fatline` package) and the
Shrike seam (the public `fatline/event` leaf — see the note below):

```go
// Egress is the deny-by-default outbound proxy: an http.Handler (CONNECT for
// HTTPS, absolute-URI for HTTP). The hot path sits behind this seam so a future
// Rust data plane (ADR 0002) can replace it.
type Egress interface {
	http.Handler
}

// Sink receives one Event per egress decision, emitted before the caller is
// answered. Shrike (2.2) is a Sink; the 2.1 default is event.SlogSink. A
// BufferedSink decouples a slow consumer from the hot path (it drops + counts
// rather than block, so a decision is never stalled for observability).
type Sink interface{ Emit(Event) }

type Event struct {
	Kind               Kind   // allow | deny | close | fail
	Tenant, App        string // app identity — filled since 4.4; empty on a tunnel stream
	CalleeTenant, CalleeApp string // a call only: the application that is called
	PeerRole           string // tunnel stream only: "operator" | "keeper" (logged)
	PeerToken          string // tunnel stream only: opaque leaf token (to Shrike only; never logged)
	Host, Port, Proto  string // proto: "connect" | "http" | "stream" | "call"
	SNI                string
	Reason             string // deny reason: not_in_allowlist | cleartext_not_allowed | sni_mismatch | internal_address; a call's are above
	BytesUp, BytesDown int64
}
```

> **Note (package boundary).** The `Event`/`Sink` seam lives in a small **public
> `fatline/event` leaf**, not the root package. Shrike (which lives *outside*
> `fatline/`) and FatLine's `internal/proxy` both depend on it, so a leaf package
> is what keeps that shared dependency free of an import cycle through the server
> package.

---

## The mTLS model

FatLine's tunnel is mutually authenticated against **one per-instance Root CA** — the instance's sovereign root of trust, with **no public CA, ACME, or cert-manager** in the path (zero central dependency).

- **The CA is the crown jewel and is operator-held — it never enters the cluster.** FatLine is shipped the CA *certificate* (to verify clients) plus its own *server leaf + key*; it is never given the CA private key. So a cloud compromise of the in-cluster Secret can read only the rotatable server leaf (which authenticates *this listener*), never mint new identities.
- **Leg 1 — client verifies server.** The client trusts **only** the instance CA (`RootCAs`, no system-root fallback) and pins the server's `ServerName`/SAN.
- **Leg 2 — server verifies client.** `tls.RequireAndVerifyClientCert` against the instance CA, plus a `VerifyConnection` SAN-identity check, so *"a valid cert from our CA"* is necessary but not sufficient. That SAN hook is the seam the 4.4 per-app identity and multi-operator models build on.
- **Who the public tunnel admits — a fixed rule, not configuration.** *(Since 2026-10-08.)* This instance's operator leaf (`farcast://<instance>/operator`) and named keeper leaves (`farcast://<instance>/keeper/<device>`), and nothing else the CA issues. An application's leaf rests in a Kubernetes Secret, readable by whatever reads that namespace and by the cloud; before this rule any instance-CA leaf opened the public carrier, so one application's leaf could reach every stream route from anywhere. Thin-device leaves join only with the data route [ADR 0018](../docs/adr/0018-thin-device-storage.md) decision 7 specifies. The instance is read from FatLine's own server leaf (`<instance>.fatline.farcast`), the rule is applied at the handshake and re-checked on every request, and a keeper may open only `KeeperRoutes` — the keyholder's route; any other route answers `403` and is logged as `role_refused` with `peer_role=keeper` (never the device: see [the inward stream relay](#the-inward-stream-relay-32)).
- **Choices.** TLS 1.3 only (a closed FarCast-to-FarCast channel — no 1.2 fallback to misconfigure), **ECDSA P-256 (SHA-256)** CA and leaves, as built since 2026-11-13 — the fallback ADR 0005 left open, taken by [ADR 0020](../docs/adr/0020-instance-pki-ecdsa-p256.md) because Apple's TLS stack can neither present nor accept ed25519; an ed25519 key is refused at load, and a non-P-256 client leaf at the handshake. `crypto/rand` serials, CA validity 1–2 y, leaves 90 d. A keeper's leaf certifies a key its device made: the device sends a PKCS#10 request, and the CA certifies the request's key and honours nothing else in it. All stdlib: `crypto/tls`, `crypto/x509`, `crypto/ecdsa`, `encoding/pem`.
- **Identity SAN.** Operator identity is a SPIFFE-style URI SAN — `farcast://<instance>/operator` — so it composes with the per-app identities (`farcast://<instance>/app/<namespace>/<name>`, which [ADR 0018](../docs/adr/0018-thin-device-storage.md) gave applications for the keyholder; at FatLine, Phase 4.4 identifies applications by a credential instead, [ADR 0013](../docs/adr/0013-per-application-egress-identity.md)). The server-leaf SAN is a single `serverIdentity` input, so the *same* issuance code serves whichever carrier 2.3 binds (a public DNS/IP, an in-cluster service name, or a URI identity).
- **An application's leaf serves too.** *(Since 2026-12-25, tested offline; [ADR 0022](../docs/adr/0022-app-to-app-through-fatline.md), decision 4.)* It is a client's under its URI and a server's under the one name `<app>.<namespace>.app.farcast`, so that applications can call each other end to end. No call is carried yet. The tunnel refuses this leaf as before, and it cannot stand in for FatLine or the keyholder: their clients pin other names.
- **Storage.** Operator side: `ca.crt`, `ca.key`, `client.crt`, `client.key` (plus the rotatable `server.crt`/`server.key`) at `0600` under the instance's `fatline/` subdirectory in the [CLI instance store](../farsight/cli/README.md#configuration--credential-storage). Server side: the `fatline-mtls` Kubernetes `Secret` (`ca.crt`/`server.crt`/`server.key` — never `ca.key`).
- **Rotation & revocation.** Rotation is re-issuing a leaf from the held CA and re-applying the workload — the pod template's `mtls-hash` annotation ([above](#architecture--package-layout)) is what makes changed material a *spec* change, so the new leaf reaches the running process instead of landing in an updated `Secret` behind a Pod that never restarted. There is no CRL/OCSP — revocation is short leaf lifetimes plus a FatLine-side allowed-SAN/serial set, correct for a single sovereign instance (with a documented revocation latency — see [Known limitations](#known-limitations)).

**2.1 ships only the mint/load library** (`internal/crypto`): mint a per-instance CA, issue server/client leaves (`serverIdentity` SAN as one parameter), and build the pinned `*tls.Config` for both legs. Creating the in-cluster `Secret`, and the actual mint-and-persist call from `farcast install`/`connect`, are **2.3/4.2** work — 2.1 does not touch the CLI or provision anything in the cluster.

---

## Cost & security posture

The two non-negotiable pillars ([AGENTS.md](../AGENTS.md)) shape even this early module:

- **Cost.** *Deferred-hybrid* ([ADR 0005](../docs/adr/0005-fatline-data-plane-ingress.md)) adds **zero** new cloud spend in 2.1: a ClusterIP Service and loopback/in-cluster testing, no forwarding rule, on the ~$37–51/mo Autopilot baseline ([ADR 0003](../docs/adr/0003-gke-autopilot.md)). The standing load-balancer cost (~$18/mo — a real 30–50% bump on the floor) lands only at **2.3**, when `farcast connect` makes the carrier *usable*; it must be surfaced at connect time so the mandatory cost limit accounts for it. The instance's image registry — where the deployed image lives ([ADR 0007](../docs/adr/0007-instance-owned-image-registry.md)) — joins that same connect-time cost line as a line item rather than a gate: it rounds to $0 at FatLine's image size, and same-region pulls are free. The test suite uses an in-test ephemeral CA + `httptest`, so CI never touches billable cloud.
- **Security / privacy.** FatLine is a normal userspace Pod — no privileged/`hostNetwork`/`NET_ADMIN` ([ADR 0003](../docs/adr/0003-gke-autopilot.md)); the *enforcement* that an app cannot bypass FatLine is the always-on NetworkPolicy (Planck 4.2), while FatLine does the userspace manifest allowlisting. The SDK's proxy-pinned transport and that NetworkPolicy agree: even a bypass attempt reaches nothing but FatLine + DNS. Deny-by-default is the **only** egress mode (an empty allowlist denies everything); client-cert verification is non-relaxable; and FatLine's own CA — not Google IAM — keeps the data path off any central authority, preserving the [ADR 0004](../docs/adr/0004-private-control-plane.md) control-plane/data-plane separation.

The honest boundary (same as [Planck](../planck/README.md#cost--security-posture)): the cloud runs the managed control plane and the node that terminates TLS, so it can read the in-cluster *server leaf* key — but never the operator-held CA signing key, and never the plaintext of client↔instance traffic. Hardening (CMEK / memory-only key delivery) is a flagged, deferred seam.

---

## Deferred seams

2.1 builds the artifact and exposes a clean attachment point for everything else:

| Deferred | Phase | What 2.1 exposes |
|---|---|---|
| Shrike inspector | 2.2 | `EventSink`/`Event` seam (default slog sink) |
| `farcast connect` command | 2.3 | the `fatline/tunnel` library + `ConnStatus` it consumes |
| Point-of-presence **carrier** (public mTLS NLB; control-plane fallback) | 2.3 | a thin carrier abstraction; the tunnel binds to either without touching crypto/allowlist |
| FatLine in-cluster deploy + mTLS `Secret` + mint material | 2.3 (connect-time bootstrap) | the `internal/crypto` mint/load library |
| Per-app deny-egress **NetworkPolicy** + the proxy env-var (shipped with no sidecar) | Planck 4.2 | a userspace proxy that the policy + SDK env-var (`FARCAST_FATLINE_PROXY`) point at |
| Live per-app identity → allowlist population & attribution | 4.4 (+ 4.2) | the tenant-keyed `Allow(tenant, host)` + empty `Event.App` |
| Optional Rust hot-loop data plane | post-2.1, benchmark-gated | the language-neutral `Egress` interface + `EventSink` |
| Private nodes / Cloud-NAT-vs-proxy egress | FatLine-phase design note | resolve-after-allowlisting hook (see limitations) |

---

## Testing & guardrails

Per [AGENTS.md](../AGENTS.md) and [ADR 0002](../docs/adr/0002-backend-language-strategy.md), FatLine is held to `go test -race`, `go vet`, and `golangci-lint` — and `-race` is **load-bearing here**, because ADR 0002 singles FatLine out for race tests on its shared mutable state:

- **Race tests on the two named paths** — the **allowlist** (concurrent `Allowed()` reads interleaved with `Reload()` atomic swaps, asserting no torn read and deny-by-default *during and after* a swap) and the **session table** (concurrent establish/lookup/teardown under `Serve`), plus race-clean `GetCertificate`/`GetConfigForClient` during cert/SAN-set rotation.
- **mTLS** over `net.Pipe` with an in-test ephemeral CA: a good client connects; a wrong-CA or no-client-cert peer is rejected at the handshake.
- **Egress** against `httptest`: a declared host is proxied; an undeclared host and an empty allowlist are denied; table-driven coverage of case-fold / trailing-dot / IP-literal-deny, `CONNECT` vs absolute-URI, the **fragmented-ClientHello SNI buffer/replay**, the `403`/`ErrDenied` deny behavior, and exactly-one-event-per-decision.
- **Calls** — every refusal and every failure with its one event; the two `403`s byte for byte the same; a caller with no TLS, another name or half a greeting; a callee that answers in cleartext, or not at all; the caps, the speed, the silence; a policy that changes at the worst moment, under `-race`; fuzzed first records; the memory of 256 open calls; and the tunnel under a caller at full speed.
- **Tunnel limits** — with the limits shortened: silent, slow and unfinished handshakes are cut at the limit; the cap holds, with the oldest cut and the operator let in while strangers hold every place; and one open stream survives past every limit, both busy and silent.
- **Lifecycle** — `ctx`-cancellation drains cleanly (the Go-side analogue of the cancellation-safety tests ADR 0002 mandates for any future Rust data plane).
- **Secret-safety** — TLS keys never appear in any log or `String()` output (the same guard Planck applies to its registry token).
- **Integration** — a real-cluster end-to-end test sits behind `//go:build integration` and is **never run by `./check.sh`** (cost pillar), mirroring [Planck](../planck/README.md#testing-strategy).

---

## Decisions

1. **Deferred-hybrid ingress** ([ADR 0005](../docs/adr/0005-fatline-data-plane-ingress.md)). Build and egress-test the artifact in 2.1 with **no public ingress**; bind the paid point-of-presence carrier at 2.3. Standing up an ~$18/mo load balancer to front a tunnel that cannot yet be called (`connect` is 2.3, no apps until Phase 4) would burn money for zero deliverable value — a cost-pillar violation — and ADR 0004 explicitly deferred this question "to the FatLine phase."
2. **Four protocol-shaping invariants locked now** (so the deferral is sequencing, not a dodge): a multiplexed, GUI-sized tunnel framing; **non-relaxable** `RequireAndVerifyClientCert`; the per-instance CA trust root; and a thin, swappable carrier abstraction. With these fixed, the 2.3 carrier is a binding swap that never touches the tunnel/crypto/allowlist core.
3. **HTTPS/CONNECT preferred; plain `http://` denied by default.** FatLine tunnels TLS opaquely (never sees plaintext, holds no upstream key) and refuses cleartext egress unless explicitly opted in per host — confidentiality is part of deny-by-default.
4. **SNI is defense-in-depth with a precise buffer/replay** (`io.MultiReader`), never failing open. It catches the "CONNECT to an allowed host, then TLS to a different one" lie; it is not a cryptographic guarantee (see limitations).
5. **Tenant-keyed allowlist seam, not a deployment topology.** 2.1 commits to `Allow(tenant, host)` + an empty `Event.App`; whether 4.2 runs a shared multi-tenant FatLine or a per-app sidecar is a Planck/cost decision left to 4.2. The "App A can't use App B's list" guarantee comes from keyed selection, which holds under either topology.
6. **Per-instance, operator-held CA; mutual auth with SAN pinning; TLS 1.3 / ECDSA P-256 / stdlib-only.** The CA private key never enters the cluster; identity is a SPIFFE-style URI SAN that composes with the 4.4 per-app model. *(ECDSA P-256 since 2026-11-13, [ADR 0020](../docs/adr/0020-instance-pki-ecdsa-p256.md); ed25519 before.)*
7. **Shrike event seam with a drop counter.** One structured event per decision, emitted before the caller is answered; the sink is non-blocking (the *block* always happens even if the event is dropped) but counts drops and emits a periodic summary, so a deny flood under attack is never a silent alert blind spot.
8. **SDK contract fixed, injection deferred.** 2.1 fixes the `http.Transport{Proxy: …}` shape `sdk/go/net.go` will adopt (proxy-pinned, no direct-dial fallback); the `FARCAST_FATLINE_PROXY` env-var injection is Planck 4.2's, delivered as environment from each application's egress Secret, with no sidecar.
9. **Go for 2.1; Rust gated behind the `Egress` seam** ([ADR 0002](../docs/adr/0002-backend-language-strategy.md)). "Build FatLine in Go first — it is needed early in Phase 2 regardless." The optional Rust hot loop is benchmark-gated and attaches at the language-neutral `Egress`/`EventSink` boundary.

---

## Roadmap

| Phase | Adds |
|---|---|
| **2.1** (this) | FatLine core artifact: mTLS tunnel server + client library, deny-by-default egress proxy + allowlist, per-instance-CA crypto, lifecycle, Shrike event seam |
| 2.2 | [Shrike](../shrike/README.md) sidecar implements `EventSink` — compares live egress against declared endpoints, block + alert on violations |
| 2.3 | [`farcast connect`](../farsight/cli/README.md) binds the carrier (default: public mTLS L4 NLB; control-plane fallback) and bootstraps FatLine into the instance (build + push the image to the instance's own registry — [ADR 0007](../docs/adr/0007-instance-owned-image-registry.md) — deploy it by digest, mint/inject mTLS material) |
| 4.1 | [TechnoCore](../technocore/README.md) classifies FatLine last-to-die, so a cost-limit shutdown can never stop the tunnel ([ADR 0009](../docs/adr/0009-technocore-kernel-and-cost-metering.md)) |
| 4.2 | [Planck](../planck/README.md) translator emits the per-app deny-egress NetworkPolicy and the FatLine proxy address as environment (no sidecar) |
| 4.4 | Shrike per-app allowlist population + per-app attribution |
| post-2.1 | Optional benchmark-gated Rust data plane behind the `Egress` seam ([ADR 0002](../docs/adr/0002-backend-language-strategy.md)) |

---

## Known limitations

**Recovery of in-cluster storage runs through the FatLine tunnel, and only half of that floor is now fixed.** [ADR 0008](../docs/adr/0008-in-cluster-key-delivery.md) makes the operator's unseal push travel over this tunnel. FatLine now runs **two replicas behind a PodDisruptionBudget** ([ADR 0009](../docs/adr/0009-technocore-kernel-and-cost-metering.md) decision 11), matching `datasphered`, so the node-upgrade window that seals storage no longer drains the tunnel with it. One thing remains open: the budget constrains *voluntary* disruption only — a full node-pool walk or a zonal loss still takes both replicas, exactly as [ADR 0008](../docs/adr/0008-in-cluster-key-delivery.md) decision 6 records for storage. The **last-to-die classification** is implemented: since TechnoCore 4.1 a cost-limit shutdown stops applications only, never FatLine ([TechnoCore](../technocore/README.md#what-a-cost-shutdown-may-not-stop)). The keeper fleet the same ADR plans makes the replica count a prerequisite rather than an improvement: no keeper, however many devices are enrolled, can re-seed through a drained tunnel.

These are deliberately accepted-and-documented in 2.1, not oversights:

- **SNI allowlisting is defense-in-depth, not a cryptographic guarantee.** It is bypassable under Encrypted ClientHello (ECH hides `server_name`), no-SNI connections, and domain-fronting (the `CONNECT` host and SNI match an allowed name while the HTTP `Host` header *inside* the TLS targets a different origin on a shared frontend — invisible because FatLine never decrypts). IP-literal `CONNECT` authority is hard-denied (the manifest forbids IPs, so no IP can ever be a member).
- **The server leaf key is readable by the GKE managed control plane** (a K8s Secret, Google-managed KMS by default). The cloud being *blind to content* holds for client↔instance traffic confidentiality and for the operator-held CA signing key (never in-cluster), but **not** for the live leaf key on the host that terminates TLS — the cloud already runs that compute. Hardening (CMEK / memory-only delivery) is deferred, and sharpens if the threat model formally adopts process-memory-disclosure / co-tenant attacks (an open [ADR 0002](../docs/adr/0002-backend-language-strategy.md) input).
- **Port is not matched.** The manifest declares host only (ports reserved as not-yet-specified), so any port on an allowed host is permitted; the port is recorded on the event but not enforced.
- **No CRL/OCSP.** Revocation is short leaf lifetimes + a FatLine-side allowed-SAN/serial set + CA rotation; a leaked operator client cert stays valid until its TTL expires or the operator removes its SAN/serial.
- **Plain-HTTP egress cannot be made confidential** — the host-only manifest carries no scheme, so cleartext is a deny-by-default exception (`cleartext_not_allowed`), a limitation of the host-only model rather than a feature.
- **Egress connections that were let through are not capped.** An application can open any number to a host it declares, and each holds memory in the process that also carries the tunnel. What it may hold *before* that is [limited](#what-an-application-may-hold).
- **No public-path proof in 2.1.** The artifact is exercised loopback/in-process and optionally in-cluster; the end-to-end paid point of presence is validated only at 2.3 — the deliberate cost-pillar tradeoff.

---

## References

- Project overview ([FatLine](../README.md#fatline), [Sovereignty](../README.md#sovereignty), point of presence) — [`../README.md`](../README.md)
- Agent/architecture context (pillars, Go-vs-Rust, guardrails) — [`../AGENTS.md`](../AGENTS.md)
- Execution plan (2.1/2.2/2.3, 4.2/4.4, Phase 7) — [`../PLAN.md`](../PLAN.md)
- Manifest spec (the `external` allowlist source) — [`../manifest/README.md`](../manifest/README.md)
- SDK networking contract — [`../sdk/go/net.go`](../sdk/go/net.go), [`../sdk/go/README.md`](../sdk/go/README.md)
- Operator CLI (`connect`, instance store) — [`../farsight/cli/README.md`](../farsight/cli/README.md)
- Compute layer (Provider, translator 4.2) — [`../planck/README.md`](../planck/README.md)
- Security monitor (the inspector, 2.2) — [`../shrike/README.md`](../shrike/README.md)
- Backend language strategy + FatLine guardrails — [ADR 0002](../docs/adr/0002-backend-language-strategy.md)
- GKE Autopilot (userspace proxy) — [ADR 0003](../docs/adr/0003-gke-autopilot.md)
- Private control plane (deferred egress/PoP) — [ADR 0004](../docs/adr/0004-private-control-plane.md)
- FatLine data-plane ingress — [ADR 0005](../docs/adr/0005-fatline-data-plane-ingress.md)
- Instance-owned image registry (where FatLine's image is built, pushed, and pulled from) — [ADR 0007](../docs/adr/0007-instance-owned-image-registry.md)

## Per-application egress (Phase 4.4)

An instance's egress policy is **one allowlist per application**, not one per instance. [ADR 0013](../docs/adr/0013-per-application-egress-identity.md) settles how FatLine tells applications apart: each holds a **credential**, delivered in its `FARCAST_FATLINE_PROXY` address as userinfo, which every standard HTTP client turns into `Proxy-Authorization` on its own — so an application does exactly what it did before, which is read one variable.

Identity is something an application **holds**, not somewhere it **sits**. The alternative was a port per application with the NetworkPolicy enforcing it, and it was rejected on portability: NetworkPolicy is always on under GKE Autopilot, **off by default on EKS**, and fixed at cluster creation on AKS. Where it is not enforced, a position-based identity fails *silently* — the wrong application is named in every log and alert — while a credential fails closed.

- **[`policy`](policy/)** is the document both sides share: `farcast run` writes it, FatLine reads it from a mounted ConfigMap and reloads on change, so deploying an application does not restart the network boundary. It carries **SHA-256 of each credential and never a credential**, which is what lets it be a ConfigMap. *(2026-12-26: version 2. An application's record also holds the [calls](#calls-between-applications) it declares and, if another one calls it, the address FatLine reaches it at. A document is refused whole if a call in it leads nowhere, to another deployment, or to `farcast-system`, or if an address is not the application's own. FatLine's Deployment says in the annotation `farcast.sofmon.com/policy-version` which version its FatLine reads. Version 1 is not read any more: no instance has one.)*
- **There is no shared allowlist to fall back on.** A caller FatLine cannot identify is refused as `unknown_app`, deliberately distinct from `not_in_allowlist`: "I do not know who is asking" and "you may not go there" have different fixes.
- **A FatLine with no policy denies everything.** That is the state of a freshly connected instance, and it is the correct reading of "policy has not arrived".
- **A policy FatLine cannot read never takes the tunnel down.** *(Since 2026-12-25, tested offline.)* At start it denies everything, with the tunnel up; before, it exited, and the operator's way in went with it. A running one keeps the policy it has. Either way it tries again every 10 seconds, and its log says each time that the policy is refused.

What the network still does is unchanged and still load-bearing: the per-app NetworkPolicy forces every outbound byte through FatLine. It just no longer *also* separates applications from each other.

## What the boundary can measure (Phase 5.1b)

Every event now carries how long the upstream connection took to establish, and a closed one carries how long it stayed open ([ADR 0015](../docs/adr/0015-what-the-boundary-can-measure.md)).

**Connection latency, not request latency, and that is a refusal rather than a gap.** FatLine tunnels CONNECT opaquely and never terminates TLS to the upstream — that is the property [ADR 0005](../docs/adr/0005-fatline-data-plane-ingress.md) exists to keep, and it means the requests inside a connection are bytes this process cannot read. Measuring per-request timing would mean terminating the application's TLS here: a man-in-the-middle on the operator's own traffic, run by the one component this project treats as living on attacker-controlled bytes. An application that needs per-request timing has to measure it where the plaintext already is.

**A failed dial is now an event.** An allowed CONNECT whose upstream could not be reached used to emit an `Allow` and then nothing at all — a bare `return` — so "reached its declared host" and "never got there" were indistinguishable in the log and absent from the monitor. It is `Fail` with `dial_failed`, carrying how long FatLine waited before giving up, which is what separates a refused connection from a timeout. Since 2026-12-25 a host whose name is not found is one too.

It is deliberately **not** a `Deny`. The policy was satisfied and the network was not, and reporting an outage as a policy violation would send an operator to edit a manifest that is already correct.
