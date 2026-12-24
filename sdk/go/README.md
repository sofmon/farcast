# FarCast SDK — Go

> The syscall surface for applications running on a FarCast instance.

The Go SDK is the library an application imports to talk to the FarCast environment instead of talking to the cloud directly. Where a traditional program calls `open()`, `write()`, or `connect()` and the kernel brokers the hardware, a FarCast application calls `farcast.Storage()`, `farcast.Log()`, or `farcast.Net()` and the FarCast modules broker the cloud. The application never learns which cloud it runs on, never holds a cloud credential, and never reaches the network except through the boundary FarCast controls.

This document is the specification for the Go SDK. It describes the full capability surface, the way each capability reaches its backing module, and — in detail — the logging capability that is implemented first.

> **Status.** [`PLAN.md`](../../PLAN.md) phases **0.2** (core interfaces) and **0.3** (logging implementation) are done: the package, interface types, capability accessors, context helpers, and error sentinels are in place, and logging is a working structured logger (`go test -race`, `go vet`, and `golangci-lint` all clean). **Storage is wired** as of phase 3.2: `farcast.Storage()` talks to the instance's DataSphere keyholder, with `ErrStorageSealed` as a first-class application state. **Config and Secrets are wired** as of phase 5.3: `farcast.Config()` reads the process environment (refusing the platform's own namespace), and `farcast.Secrets()` reads operator-provisioned secrets that are encrypted at rest in DataSphere and never placed in a Kubernetes Secret — read [Secrets](#secrets--farcastsecrets) for what that boundary is: since [ADR 0018](../../docs/adr/0018-thin-device-storage.md) it is the **application**, where [ADR 0017](../../docs/adr/0017-application-secrets.md) recorded the instance. **AI has its contract and its client** as of phase 6.0: `farcast.AI()` speaks [AllThing's wire contract](../../allthing/docs/wire.md) wherever the platform wires it. **No gateway exists yet and no instance wires it,** so today it returns the stub, as `Net()` does; see the [roadmap](#roadmap).

---

## What the SDK is — and isn't

**It is** a thin, stable, language-level contract. Applications compile against it the way a Unix program compiles against `unistd.h`. The contract is the same across the Go, Node.js, and Python SDKs (see [`../README.md`](../README.md)); only the idioms differ. The Go SDK is the reference implementation that the others mirror.

**It is not** an infrastructure library. There are no cloud SDKs, no Kubernetes clients, no storage drivers, and no AI provider libraries behind this import. Those live inside the FarCast modules — Planck, DataSphere, FatLine, AllThing — on the other side of the boundary. The application sees only the syscall.

This separation is why `sdk/go/` is its **own Go module** (`github.com/sofmon/farcast/sdk/go`), independent from the repository's root module. An external application pulls the SDK without dragging in the rest of FarCast, and its dependency graph stays small and auditable. See [`../../AGENTS.md`](../../AGENTS.md) ("Conventions") and [`../../README.md`](../../README.md#repository-structure) ("Repository Structure") for the module layout.

---

## Design principles

1. **Zero-ceremony accessors.** A capability is one function call — `farcast.Log()`, `farcast.Storage()` — that returns a ready-to-use value. There is no client to construct, no connection to open, no `Init()` to remember. The SDK configures itself from the environment on first use.
2. **`context.Context` first.** Every method that does I/O or that participates in a request takes a `ctx` as its first argument. This is how cancellation, deadlines, and the per-request identity (the request ID) propagate.
3. **Interface-typed for testability.** Each accessor returns an interface, not a concrete struct. Application tests can substitute a fake without touching the network.
4. **Graceful off-instance behaviour.** The SDK works when run outside a FarCast instance — on a developer's laptop, in CI, in a unit test. Identity degrades to sensible defaults and logging still writes to stdout. Code paths do not branch on "am I in production."
5. **The boundary is deny-by-default.** Outbound access (`farcast.Net()`) only reaches hosts the application declared in its `./farcast` manifest. The SDK surfaces that contract; it never widens it.
6. **Dependency-light.** The logging implementation depends only on the Go standard library. Later capabilities add the minimum needed to speak to their module, never a cloud SDK.

---

## Module & import

```go
import "github.com/sofmon/farcast/sdk/go"
```

The package is named **`farcast`** even though the import path ends in `/go`. Reference it as `farcast.Log()`, `farcast.Storage()`, and so on. If your linter prefers an explicit name for the path-vs-package mismatch, alias it — both are equivalent:

```go
import farcast "github.com/sofmon/farcast/sdk/go"
```

Minimum Go version: **1.26** (the `go` line of `sdk/go/go.mod`; the logger is built on the standard library's `log/slog`).

---

## Quick start

```go
package main

import (
	"context"

	"github.com/sofmon/farcast/sdk/go"
)

func main() {
	// Establish a request scope. The request ID rides on the context and
	// is stamped onto every log record produced with it.
	ctx := farcast.WithRequestID(context.Background(), farcast.NewRequestID())

	log := farcast.Log()
	log.Info(ctx, "service starting", "version", "1.4.2")

	if err := run(ctx); err != nil {
		log.Error(ctx, "startup failed", "err", err)
	}
}
```

Run this anywhere — inside an instance or on a laptop — and it writes structured JSON to stdout. Inside an instance, the platform collects that stdout and the operator sees it in `farcast logs`. On a laptop, it just prints.

---

## The capability surface

Five accessors form the syscall surface. Each returns an interface backed by a FarCast module.

| Capability | Accessor | Backed by | Reaches its backend via |
|---|---|---|---|
| **Logging** | `farcast.Log()` | the platform (TechnoCore/Planck) | **stdout** — no network call |
| **Config** | `farcast.Config()` | environment + app configuration | process environment |
| **Secrets** | `farcast.Secrets()` | [DataSphere](../../datasphere/README.md) | in-instance module endpoint |
| **Storage** | `farcast.Storage()` | [DataSphere](../../datasphere/README.md) | in-instance module endpoint |
| **Net** | `farcast.Net()` | [FatLine](../../fatline/README.md) | in-instance proxy |
| **AI** | `farcast.AI()` | [AllThing](../../allthing/README.md) | in-instance module endpoint |

### The boundary, and why logging is first

Logging is the only capability that needs **no round-trip to a module**. A FarCast application is a container; its stdout is captured by the node it runs on, kept there and read on demand by `farcast logs`. The cluster is configured not to ship it to the cloud provider's logging, the node itself is the provider's, and ADR 0023's M2 walk checked that the provider honours that configuration ([ADR 0019](../../docs/adr/0019-what-the-cluster-tells-its-provider.md)). So "log" means *write one JSON object per line to stdout* — nothing more. That is why logging is the first concrete capability: it has zero dependencies, behaves identically in production and on a laptop, and every later phase can rely on it. *(2026-11-24, ADR 0023's M2 walked: it does: Cloud Logging held no container entry from FarCast's namespaces or the application's from install on. `farcast logs` needs the reader, which was not walked; `kubectl logs` read the lines from the nodes.)*

The other capabilities are thin clients to modules running **inside the same instance**. `Storage()` calls DataSphere, which encrypts before writing to object storage. `Net()` hands back an HTTP client whose traffic is forced through FatLine, which permits only declared `external` hosts and lets Shrike watch every connection. `AI()` calls AllThing, which answers with an open model the instance runs itself, or with a public one only where the application and the operator both allow it. In every case the application talks to a local FarCast endpoint — never to the cloud, never holding a credential. The module endpoints are injected into the environment by the platform when the app is deployed (from the application's ConfigMap and egress Secret, with no sidecar or init container; see [`PLAN.md`](../../PLAN.md) phase 4.2).

---

## Environment & identity

The SDK reads ambient identity and behaviour from environment variables on first use. The platform sets these when it runs the application; off-instance they fall back to safe defaults so nothing has to be configured for local development.

| Variable | Meaning | Default off-instance |
|---|---|---|
| `FARCAST_INSTANCE_ID` | Instance identity; appears as `instance` on every log record. | `local` |
| `FARCAST_APP_NAME` | Application name from the manifest; appears as `app`. | the executable's base name, else `unknown` |
| `FARCAST_LOG_LEVEL` | Minimum level to emit: `debug`, `info`, `warn`, `error`. | `info` |
| `FARCAST_LOG_SOURCE` | When `true`, add caller `source` (file:line) to each record. Has a cost; off by default. | `false` |

Every variable in the `FARCAST_` namespace belongs to the platform, and **`farcast.Config()` refuses to return any of them** — one of them (`FARCAST_FATLINE_PROXY`) is this application's egress credential, and a capability documented as *non-secret configuration* that hands it back is one that will eventually log it. Identity is reached through accessors instead:

```go
farcast.AppName()    // FARCAST_APP_NAME, else the executable's base name
farcast.InstanceID() // FARCAST_INSTANCE_ID, else "local"
farcast.Reserved(k)  // true if k belongs to the platform's namespace
```

`Reserved` is exported so an application that builds its own configuration layer over `os.Environ` can exclude the same set — a "dump my configuration" endpoint is the classic way an injected credential reaches a log. It is a guard rail on this SDK's surface, not a sandbox: `os.Getenv` still works, and pretending otherwise would make a reader trust the wrong thing.

The remaining capabilities' endpoint variables are documented in their own sections below.

`instance` and `app` are **ambient**: read once, attached to every record automatically. The per-request identity — the request ID — is not ambient; it travels on the `context.Context` (see [Context propagation](#context-propagation)).

---

## Logging — `farcast.Log()`

The first real implementation (phase 0.3). Structured JSON to stdout, four levels, automatic identity, and request-scoped context propagation. It is also the **intended standard logging mechanism for FarCast's own modules** — TechnoCore, Planck, FatLine, and the rest are to emit the same record shape, so an operator reads one consistent log stream across the whole instance. (Today the modules that log at all — FatLine, Shrike, and the FarSight CLI — use bare `slog`, and the rest are still scaffolds; they adopt this record shape as they are wired into an instance.)

### The interface

```go
// Log returns the process-wide structured logger. It is always safe to
// call and never returns nil; outside an instance it writes to stdout
// with best-effort identity.
func Log() Logger

// Logger is FarCast's structured logging capability. Each call emits one
// JSON object per line to stdout.
type Logger interface {
	Debug(ctx context.Context, msg string, args ...any)
	Info(ctx context.Context, msg string, args ...any)
	Warn(ctx context.Context, msg string, args ...any)
	Error(ctx context.Context, msg string, args ...any)

	// With returns a child logger that adds the given key/value pairs to
	// every record it emits. Children inherit their parent's fields.
	With(args ...any) Logger
}
```

`args` are alternating key/value pairs following the same convention as the standard library's [`log/slog`](https://pkg.go.dev/log/slog) — `log.Info(ctx, "msg", "key1", value1, "key2", value2)`. The logger is implemented on top of `slog` with a JSON handler writing to stdout, so slog's value handling, grouping, and `slog.Attr` values work as expected.

### Levels

Four levels, ordered `debug < info < warn < error`. The active threshold comes from `FARCAST_LOG_LEVEL` (default `info`), so `Debug` calls are essentially free in production — they are filtered before formatting.

### Record shape

One JSON object per line. Example for `log.Info(ctx, "service starting", "version", "1.4.2")` with a request ID on the context:

```json
{"time":"2026-06-01T09:24:05.123456789Z","level":"info","msg":"service starting","instance":"farcast-one","app":"api","request_id":"7f3a9c1d2e4b6a80f1e2d3c4b5a69788","version":"1.4.2"}
```

| Field | Always present | Source |
|---|---|---|
| `time` | yes | RFC 3339 nanosecond timestamp, UTC, set by the SDK |
| `level` | yes | `debug` / `info` / `warn` / `error` (lowercase) |
| `msg` | yes | the `msg` argument |
| `instance` | yes | `FARCAST_INSTANCE_ID` (or `local`) |
| `app` | yes | `FARCAST_APP_NAME` (or best-effort) |
| `request_id` | when the context carries one | [`WithRequestID`](#context-propagation) |
| `source` | when `FARCAST_LOG_SOURCE=true` | caller file:line |
| *(custom)* | as passed | `args` / `With` key/value pairs |

`time`, `level`, `msg`, `instance`, `app`, `request_id`, and `source` are **reserved keys**. An application should not pass them as custom `args`; the SDK owns them.

### Context propagation

Three identities ride along, by three different mechanisms:

- **`instance` and `app`** are ambient — attached to every record without the caller doing anything.
- **`request_id`** is request-scoped — it travels on the `context.Context`. Set it once where a unit of work begins (an HTTP handler, a queue consumer, a CLI invocation) and every downstream `log.*(ctx, ...)` call carries it, even across package and goroutine boundaries, without threading a logger through every signature.
- **Stable per-component fields** use `With` — a child logger that bakes in fields like a subsystem name.

```go
// WithRequestID returns a copy of ctx that carries id. Every log record
// emitted with that ctx (or a descendant) includes "request_id": id.
func WithRequestID(ctx context.Context, id string) context.Context

// RequestID returns the request ID carried by ctx, or "" if none.
func RequestID(ctx context.Context) string

// NewRequestID returns a new collision-resistant request ID. It uses only
// the standard library — no external dependency.
func NewRequestID() string
```

A typical HTTP middleware adopts an inbound request ID or mints one, then puts it on the context for the rest of the stack:

```go
func RequestScope(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Request-ID")
		if id == "" {
			id = farcast.NewRequestID()
		}
		ctx := farcast.WithRequestID(r.Context(), id)
		farcast.Log().Info(ctx, "request received",
			"method", r.Method, "path", r.URL.Path)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
```

A subsystem that always wants its own tag uses `With`:

```go
log := farcast.Log().With("component", "scheduler")
log.Warn(ctx, "queue backpressure", "depth", depth)
```

### Logging errors

Log an `error` value under the conventional `err` key so it lands in a predictable field:

```go
if err := store.Write(ctx, key, data); err != nil {
	log.Error(ctx, "write failed", "key", key, "err", err)
}
```

### Privacy

Logs go to stdout, and nothing in FarCast collects or forwards them. Each line stays in the container's log file on the node that ran it, and `farcast logs` reads it on demand through the provider-run Kubernetes API server. The node and its disk are the provider's. The cluster is configured not to send stdout to the provider's logging, and ADR 0023's M2 walk checked that the provider honours that ([ADR 0019](../../docs/adr/0019-what-the-cluster-tells-its-provider.md)). So a log line is protected by the provider not looking, not hidden from it: do not log what you would not show the provider. An application that wants logs to reach an external service must route them through `farcast.Net()` to a host it declared in its manifest — at which point FatLine and Shrike govern that traffic like any other outbound connection. *(2026-11-24, ADR 0023's M2 walked: the provider honoured it: 0 `k8s_container` entries from FarCast's namespaces or the application's since install ([its Results](../../docs/runbooks/adr-0023-m2-walk.md#results)).)*

### Testing the logger

The default writer is `os.Stdout`. For tests that need to assert on output, the implementation exposes a seam to redirect it:

```go
// SetLogWriter redirects log output. Intended for tests; the production
// default is os.Stdout. Returns a function that restores the previous
// writer.
func SetLogWriter(w io.Writer) (restore func())
```

This keeps the zero-ceremony singleton usable while still allowing a test to capture and decode the JSON it produces.

---

## Core capability interfaces (the 0.2 contract)

Phase 0.2 defines the following interfaces so applications can compile against the whole surface immediately. Their accessors exist from 0.2 but return stubs whose methods yield [`ErrNotImplemented`](#errors--conventions) until the implementation phase lands (error-less getters, such as `Config().GetString`, fall back to their supplied defaults instead). The shapes below are the contract's starting point; each owning phase refines its own signatures.

Each interface takes an `API` suffix — `Storage()` returns `StorageAPI`, `Config()` returns `ConfigAPI`, and so on — because Go does not permit a function and a type to share a name, and the ergonomic call surface (`farcast.Storage()`) takes priority. Logging is the exception: `Log()` returns the idiomatically named `Logger`.

### Config — `farcast.Config()`

Non-secret configuration: the process environment, which is where the platform puts an application's configuration (Planck renders a ConfigMap per application and hands it to the container wholesale). Secrets are a separate capability ([`farcast.Secrets()`](#secrets--farcastsecrets)) and never flow through `Config`.

```go
func Config() ConfigAPI

type ConfigAPI interface {
	Get(key string) (string, bool)
	GetString(key, def string) string
	GetInt(key string, def int) int
	GetBool(key string, def bool) bool
	Require(key string) (string, error) // ErrConfigMissing if key is absent
}
```

Three behaviours are worth knowing, because each is a decision rather than an accident:

- **An empty value counts as absent.** `PORT=` is what a mis-rendered template, an unset shell variable, or a ConfigMap key with nothing after the colon produces — essentially never what someone meant to configure. Reading it as present would make `Require`, whose entire job is to catch configuration that did not arrive, hand back `""` and let the application start on an empty database URL.
- **The platform's namespace is refused.** `FARCAST_*` reads return the default; `Require` reports `ErrConfigReserved`, which is deliberately *not* `ErrConfigMissing` — the variable is very likely set, and an operator told "not set" would go and set it again.
- **A present-but-unparseable value warns once.** `GetInt`/`GetBool` fall back to their defaults, as the interface requires, and log one warning naming the **key**. The value is never logged: an application's own configuration is its own business, and a warning is not the place to decide that somebody's connection string is safe to print. One warning per key, not one per call — a bad value is a fact about the deployment.

The environment is read live on every call rather than snapshotted, which is what lets an application's own tests set a variable and see it.

Implementation: ✅ phase 5.3.

### Storage — `farcast.Storage()`

Object storage through [DataSphere](../../datasphere/README.md). Reads and writes are encrypted transparently — the application sees plaintext, the cloud sees only encrypted blobs. The application addresses objects by key and never knows whether the backend is S3, GCS, or anything else.

#### What the cloud can still infer about your data

The cloud sees only encrypted blobs — but not *only* blobs. It also sees how many objects your application stores, how large each one is (to within a constant), how deep and how branched your key namespace is, which keys share a prefix, and when each object is read and written. **Names and contents are hidden; shape, size and timing are not.**

One consequence is worth spelling out, because it is the case where size *is* content: an object whose value is drawn from a small set of differing lengths — a flag, an enum, a short token — is effectively identified by its stored size alone. `"true"` and `"false"` differ by one byte and stay distinguishable forever.

If that matters for your data, pad it yourself before writing — deterministically, to a fixed length, in your own layer where you know the shape of what you are storing:

```go
const slot = 64 // every value in this namespace is stored at one size

func put(ctx context.Context, key string, v []byte) error {
    if len(v) > slot {
        return fmt.Errorf("value exceeds the %d-byte slot", slot)
    }
    padded := make([]byte, slot)
    copy(padded, v)                       // deterministic, not random
    return farcast.Storage().Write(ctx, key, padded)
}
```

Pad deterministically rather than randomly. A random pad redrawn on each write is recovered by an observer who watches the same key over time — the stored name is stable, so repeated writes are repeated samples of the same value plus noise, and the minimum converges on the truth. A fixed slot leaks the slot and nothing more, however many times you write it.

See DataSphere's [*What the cloud still sees*](../../datasphere/README.md#what-the-cloud-still-sees) for the full list.

```go
func Storage() StorageAPI

type StorageAPI interface {
	Read(ctx context.Context, key string) ([]byte, error)
	Write(ctx context.Context, key string, data []byte) error
	List(ctx context.Context, prefix string) ([]string, error)
	Delete(ctx context.Context, key string) error
}
```

**These four methods are frozen.** Applications implement `StorageAPI` to fake storage in their own tests, so a fifth method would break every one of them. Capabilities that are not universal arrive as *separate optional interfaces* discovered with a type assertion — which is why the streaming variants once sketched here are not folded into this interface, and why `Status` is not either.

#### Where your own keys begin

A key is always written in full, and an application owns one part of storage: `app/<namespace>/<name>/` on an instance. Everything it stores lies inside that part, its secrets included, and its identity opens nothing outside it. `StoragePrefix` says where that part begins, so that no application has to work it out:

```go
func StoragePrefix() (string, error)
```

```go
own, err := farcast.StoragePrefix()
if err != nil {
    return err // off-instance: errors.Is(err, farcast.ErrNotImplemented)
}
err = farcast.Storage().Write(ctx, own+"notes/today", data)
keys, err := farcast.Storage().List(ctx, own+"notes/") // full names come back
```

- **It is not guessed from names.** The platform states where this application's secrets are (`FARCAST_SECRETS_PREFIX`), and that subtree lies directly inside the application's own part. The prefix is that statement without its last segment. A statement of any other shape is refused with `ErrStorageUnavailable`, never repaired: a prefix that is one segment off would address somebody else's subtree, where the keyholder refuses every call.
- **Off-instance it reports `ErrNotImplemented`,** as the methods of `Storage()` do there. A fake `StorageAPI` in a test can be given any prefix.
- **It is a function beside the interface, not a fifth method,** so every fake keeps compiling.
- **Do not write below `secrets/`.** That subtree is the operator's to fill, with `farcast secret set`, and the keyholder refuses an application's writes there.

The [site example](examples/site) keeps a discussion board below its own prefix.

#### Storage can be sealed, and every application must expect it

DataSphere's keys never rest on cloud infrastructure, so the in-cluster keyholder holds them **in memory only**. Any restart — a node upgrade, an eviction, a rollout — leaves storage *sealed* until an operator unseals it ([ADR 0008](../../docs/adr/0008-in-cluster-key-delivery.md)). This is a normal state of a healthy instance, not a failure, and it can last as long as it takes a human to respond.

```go
data, err := farcast.Storage().Read(ctx, key)
switch {
case errors.Is(err, farcast.ErrStorageSealed):
    // Intact but unreadable right now. Wait and retry, or fail upward.
    // Never answer a seal by writing.
case errors.Is(err, farcast.ErrObjectNotFound):
    // There is genuinely no such object.
}
```

`ErrStorageSealed` is deliberately distinct from `ErrNotImplemented` (which means *this build never can*) and from `ErrObjectNotFound` (which means *there is no such object*). An application that read a seal as absence and started over would be silent data loss by a second route; the distinction is fixed now, before any application exists, because every application ever written inherits it.

The optional pre-attempt seam lets a long-running job check once rather than discovering a seal on its first write:

```go
type StorageStatusAPI interface {
	StorageAPI
	Status(ctx context.Context) (StorageStatus, error)
}

// Reports ErrNotImplemented when s has no status seam — e.g. a fake in your tests.
func StorageStatusOf(ctx context.Context, s StorageAPI) (StorageStatus, error)
```

Checking is never *required*: every method reports a seal on its own, and a status that says ready can be stale by the time the next call runs, so code must still classify the error from the operation itself.

#### Configuration

The platform injects these when it runs an application; absent them the capability is the stub and every method reports `ErrNotImplemented`.

| Variable | Meaning |
|---|---|
| `FARCAST_STORAGE_ENDPOINT` | the keyholder's data path (https) |
| `FARCAST_STORAGE_STATUS_ENDPOINT` | its status endpoint, used only to tell a seal from an outage |
| `FARCAST_STORAGE_SCOPE` | the scope this application may address |
| `FARCAST_STORAGE_CA` | the instance CA, in PEM, used to verify the keyholder |
| `FARCAST_STORAGE_SERVER_NAME` | the identity the keyholder must present, when it differs from the endpoint host |
| `FARCAST_STORAGE_CLIENT_CERT` | this application's leaf, naming it `farcast://<instance>/app/<namespace>/<name>` |
| `FARCAST_STORAGE_CLIENT_KEY` | the key that proves it |

**The keyholder admits only callers it can identify** ([ADR 0018](../../docs/adr/0018-thin-device-storage.md) decision 1), and **every application has its own scope** (decision 5). The leaf is issued by the instance CA at `farcast run` and delivered beside the egress credential; the keyholder derives from the name on it which scope this application may reach — `app/<namespace>/<name>/`, and nothing else. `FARCAST_STORAGE_SCOPE` is still sent, as a cross-check the keyholder refuses on mismatch; it no longer decides anything. A configuration with the endpoint set and no leaf is reported as `ErrStorageUnavailable` naming both variables, rather than as the handshake failure it would otherwise become — an operator told "do not form a valid pair" would go looking for a corrupt file rather than a missing variable.

A configuration that is *present but unusable* — an unreadable CA, a plain-`http` endpoint — is neither the stub nor a seal. It reports `ErrStorageUnavailable`, because telling an application "this build never supports storage" would make it stop trying, and telling it "sealed" would make it wait for an operator who has nothing to unseal.

Without a usable CA the SDK refuses to talk to the keyholder at all rather than falling back to the system roots: system roots would accept anything that answers on that address.

Implementation: phase 3.2.

### Secrets — `farcast.Secrets()`

The values an application must not carry in its image: database passwords, API tokens, signing keys. An operator provisions them with `farcast secret set`; the application reads them.

```go
func Secrets() SecretsAPI

type SecretsAPI interface {
	Get(ctx context.Context, name string) (Secret, error)
}
```

```go
token, err := farcast.Secrets().Get(ctx, "API_TOKEN")
switch {
case errors.Is(err, farcast.ErrSecretNotFound):
	// nobody has set it
case errors.Is(err, farcast.ErrStorageSealed):
	// the instance is sealed — wait, do not proceed without it
case err != nil:
	return err
}
req.Header.Set("Authorization", "Bearer "+token.Reveal())
```

**Where they live.** Each secret is an object in the instance's encrypted storage under `app/<namespace>/<app>/secrets/<name>` — inside that application's own scope — served by the same keyholder as `Storage()`. It is encrypted before the cloud sees it, stored under an opaque name, and it is **never** a Kubernetes Secret — which is base64 in etcd, encrypted at rest under a key the cloud provider holds.

**What the boundary is.** The **application**. Each one has its own scope with its own keys, so a neighbour cannot compute the stored name of your objects — secrets or otherwise — and its leaf does not reach your scope to ask. That was not true before [ADR 0018](../../docs/adr/0018-thin-device-storage.md): every application shared one scope, and [ADR 0017](../../docs/adr/0017-application-secrets.md) records the boundary as the instance, which is what it was at the time. Against the **cloud provider** the guarantee is unchanged and is the one ADR 0008 states plainly: your data is encrypted under keys the provider does not hold, and the keyholder holds them in memory while it serves you.

**What is enforced beyond that:** an application may read its secrets and may **not** create or delete one. The keyholder refuses `PUT` and `DELETE` under the subtree with `ErrPermission`. So a compromised application cannot plant a credential for itself to find later, or delete one to force a fallback.

**`Secret` refuses to print itself.** The common way a secret escapes is not an attacker — it is a log line, an error message, or a struct that got marshalled into a response.

```go
type Secret struct{ /* … */ }

func NewSecret(value string) Secret       // for fakes in your own tests
func (s Secret) Reveal() string           // the one way out
func (s Secret) Equal(want string) bool   // constant-time
func (s Secret) Empty() bool
```

`fmt` (every verb, `%#v` included), `slog`, and `String()` all yield `[redacted]`. `MarshalJSON` and `MarshalText` **fail** with `ErrSecretSerialization` rather than emitting a placeholder: a well-formed document containing `[redacted]` where a working value was meant is discovered at the far end of whatever consumed it.

**Reading is a round trip; there is no cache.** Read a secret at start-up and hold it. The SDK does not cache, because a cache's TTL is a security policy — how long a revoked secret keeps working — and the SDK is not the place to pick one on your behalf.

**A sealed instance has no secrets.** `Get` reports `ErrStorageSealed` until an operator (or, from 5.4, a keeper device) unseals. An application that needs a secret at start-up will not start until then. That is the correct behaviour and the same contract [`Storage()`](#storage--farcaststorage) has.

**What the cloud still sees.** The same list as storage, and one entry matters more here: a stored object's **size** is visible to within a constant, so a secret drawn from a small set of differing lengths is identified by its size alone. Pad to a fixed slot deterministically if that matters for yours.

#### Configuration

| Variable | Meaning |
|---|---|
| `FARCAST_SECRETS_PREFIX` | this application's secrets subtree, fully qualified, ending in `/` |

The platform sets it; the SDK never derives it. A prefix guessed from the scope name and the application name would land one segment away from the subtree the keyholder protects, and the capability would still call itself Secrets while reading ordinary storage. The SDK refuses any prefix that does not name the reserved `secrets/` segment, and reports `ErrStorageUnavailable` — not `ErrNotImplemented` — when a prefix is set but no keyholder is configured, so an operator is sent to the missing variable rather than to this roadmap.

Implementation: ✅ phase 5.3.

### Net — `farcast.Net()`

Outbound networking through [FatLine](../../fatline/README.md). The returned HTTP client routes every request through FatLine, which permits only the `external` hosts the application declared in its manifest; everything else is denied by default and flagged by Shrike. The application makes ordinary HTTP calls and the boundary is enforced underneath.

```go
func Net() NetAPI

type NetAPI interface {
	// HTTPClient returns an *http.Client whose transport is forced through
	// FatLine. Requests to undeclared hosts are denied.
	HTTPClient() *http.Client

	// Status reports the health of the instance's network boundary.
	Status(ctx context.Context) (ConnStatus, error)
}
```

Implementation: FatLine's core proxy shipped in phase 2, and since [`PLAN.md`](../../PLAN.md) phases 4.2 and 4.4 every application reaches it through `FARCAST_FATLINE_PROXY`, which carries its own egress credential, with no sidecar; `Net()` itself is still a stub, and no phase yet names its wiring.

### AI — `farcast.AI()`

AI through [AllThing](../../allthing/README.md). The application asks, and AllThing answers with an open model the instance runs itself, or with a public one only where the request, the application's manifest and the operator all allow it. The application never names a model or a provider, and never holds a key. It says two things about its request: how much thought it needs (`Casual`, `Focused`, `Deep`), and whether its content may leave the instance. The zero value of the second is `Private`.

```go
func AI() AIAPI

type AIAPI interface { // frozen: a two-method fake in your tests keeps compiling
	Chat(ctx context.Context, req ChatRequest) (ChatResponse, error)
	ChatStream(ctx context.Context, req ChatRequest) (Stream, error)
}

res, err := farcast.AI().Chat(ctx, farcast.ChatRequest{
	Depth:    farcast.Casual,
	Messages: []farcast.Message{{Role: farcast.RoleUser, Content: question}},
})
```

**Expect `ErrAIAsleep`.** `Chat` never starts a GPU: it is answered while a model of the stated depth or deeper happens to be up. Work that can wait goes to a **task** the manifest declares, and is collected later:

```go
tasks := farcast.AITasksOf(farcast.AI())
id, err := tasks.Submit(ctx, farcast.WorkRequest{Task: "triage", Messages: messages})
// store id; later:
res, err := tasks.Result(ctx, id) // ErrAIPending until it is answered
```

`AIRetryAfter(err)` gives the time until it is worth asking again, when AllThing knows it. `AIStatusOf(ctx, ai)` explains a failed call and is never needed before one. `StreamSummaryOf(stream)` says where a streamed answer's content went, once it is complete. That is what `Served` means everywhere: `ExternalAllowed` if any of the content was, or may have been, sent to a public model, also when a private one answered in the end.

| Error | What to do |
|---|---|
| `ErrAIAsleep` | submit the work to a task |
| `ErrAIStarting` | ask again in a while |
| `ErrAIPending` | ask for the result later |
| `ErrAIHeld` | wait: the cost limit, sealed storage, a broken model, the operator or this application's own allowance is in the way. Work can still be submitted, unless storage is sealed |
| `ErrAIRefused` | give up. Do **not** ask again with `ExternalAllowed` |
| `ErrAIFailed` | stop: the model could not or would not finish this, and the same again will most likely fail again |
| `ErrAIGone` | stop waiting for this work: it was cancelled, collected some time ago, or has expired |
| `ErrAIBadRequest`, `ErrPermission`, `ErrTooLarge` | fix the request, the manifest, or the length |
| `ErrStorageSealed` | wait: work and answers rest in storage |
| `ErrAIUnavailable` | ask again later. It says nothing about submitted work |

**What private means.** The text stays inside the instance. While it is answered it is in plain memory on the cloud provider's hardware, protected by the provider not looking. See [AllThing, *What the cloud still sees*](../../allthing/README.md#what-the-cloud-still-sees).

The platform sets these for an application that is given AI. With no endpoint the capability is the stub (`ErrNotImplemented`); with an endpoint and anything unusable beside it, every call reports `ErrAIUnavailable` and names the variable.

| Variable | Meaning |
|---|---|
| `FARCAST_AI_ENDPOINT` | AllThing's address (https) |
| `FARCAST_AI_CA` | the instance CA, in PEM, used to verify it |
| `FARCAST_AI_SERVER_NAME` | the identity it must present, which is not its address |
| `FARCAST_AI_CLIENT_CERT` | this application's leaf. AllThing takes the application's name from it and from nowhere else |
| `FARCAST_AI_CLIENT_KEY` | the key that proves it |

Implementation: the client in phase 6.0; the gateway in 6.1; wired into applications in 6.3.

---

## Errors & conventions

- **`ErrNotImplemented`.** Until a capability's implementation phase lands, its methods return this sentinel (error-less getters fall back to their supplied defaults instead). Application code can compile and run against the full contract early; capabilities light up as their phases complete.

  ```go
  var ErrNotImplemented = errors.New("farcast: capability not implemented")
  ```

- **Configuration sentinels.** `ErrConfigMissing` (not set, or set to the empty string) and `ErrConfigReserved` (the platform's namespace, which `Config` refuses). They are distinct because "not set" and "set, and not yours to read" send an operator to different places.
- **Secrets sentinels.** `ErrSecretNotFound` means absence and only absence — not a malformed name, and not a seal. A sealed instance reports `ErrStorageSealed` through `Secrets()` as well, because it is the same keyholder and the same condition, and the correct response is to wait rather than to proceed without the secret. `ErrSecretSerialization` is what a `Secret` returns instead of marshalling itself.
- **Storage sentinels.** `ErrStorageSealed`, `ErrObjectNotFound`, `ErrIntegrity`, `ErrInvalidKey`, `ErrTooLarge`, `ErrPermission`, and `ErrStorageUnavailable`. The set is deliberately small: each is inherited by every application ever written against this SDK, so one added carelessly can never be withdrawn. DataSphere's own vocabulary is wider — sentinels describing an *operator's* problem (a bucket proved to belong to another instance, a retention policy still billing for deleted objects) do not cross into this module, because an application cannot act on them and an error it cannot act on is one it may branch on wrongly. `ErrStorageUnavailable` is the total-mapping catch-all: an answer this build does not understand must never collapse into "no such object" or "never will work", since both are wrong in ways that cost data.
- **AI sentinels.** The table in [AI](#ai--farcastai). `ErrAIUnavailable` is its catch-all, for the same reason: an answer this build does not understand must never read as "refused", "gone" or "never will work". AI shares `ErrPermission`, `ErrTooLarge` and `ErrStorageSealed` with storage, because an application does the same about them.
- **Sentinel errors with `errors.Is`.** Following the same pattern as the manifest parser (see [`manifest/parser/parser.go`](../../manifest/parser/parser.go)), the SDK exposes sentinel errors and supports `errors.Is` for classification rather than string matching.
- **`context.Context` is the first argument** of every I/O method. Cancellation and deadlines are honoured; the request ID propagates. `farcast.Log()` and `farcast.Config()` accessors themselves never fail — only their I/O-performing methods (and only Config's `Require`) return errors.
- **Accessors never return nil.** `farcast.Log()` and the others always return a usable value, so call sites need no nil checks.

---

## Versioning & stability

The SDK is pre-1.0 (`v0.x`). The contract may change between minor versions while the capability surface settles. Because the SDK is its own module, an application pins an exact version in its `go.mod` and upgrades deliberately. Once the surface stabilises the module adopts semantic-import versioning for any `v2+` break. The interface set defined in phase 0.2 is the baseline the rest of the project builds against, so changes to it are made cautiously and noted in the module's [changelog](CHANGELOG.md).

---

## Testing & guardrails

Per [`../../AGENTS.md`](../../AGENTS.md) ("Language guardrails") and [ADR 0002](../../docs/adr/0002-backend-language-strategy.md), the SDK is held to the same Go safety bar as every module:

- `go test -race` — Go's memory safety is conditional on the absence of data races; `-race` defends it. The logger is a process-wide singleton reached from many goroutines, so its concurrency is covered explicitly.
- `go vet` and `golangci-lint`, run against this module by the repository's `./check.sh` — separately from the root module, whose `./...` does not reach a nested module.
- Tests sit beside the code they cover (`farcast_test.go` alongside `farcast.go`).
- The off-instance behaviour (graceful identity defaults, stdout logging, the `SetLogWriter` seam) is what makes the SDK unit-testable without a live instance, and is itself tested.

---

## Roadmap

| Capability | Interface defined | Implementation |
|---|---|---|
| Logging — `Log()` | phase 0.2 | **phase 0.3** |
| Config — `Config()` | phase 0.2 | ✅ phase 5.3 |
| Storage — `Storage()` | phase 0.2 | ✅ phase 3.2 |
| Net — `Net()` | phase 0.2 | not yet named (the app data path it waited on shipped at 4.2/4.4; FatLine core in phase 2) |
| AI — `AI()` | phase 6.0 | client in phase 6.0; wired in 6.3 |
| Secrets — `Secrets()` | phase 5.3 | ✅ phase 5.3 |

Node.js and Python SDKs mirror this contract in phase 8.4; for AI they are written against [`allthing/docs/wire.md`](../../allthing/docs/wire.md) and its fixtures.

---

## References

- SDK overview (all languages) — [`../README.md`](../README.md)
- Project overview — [`../../README.md`](../../README.md)
- Agent/architecture context — [`../../AGENTS.md`](../../AGENTS.md)
- Execution plan — [`../../PLAN.md`](../../PLAN.md)
- Manifest specification — [`../../manifest/README.md`](../../manifest/README.md)
- Backing modules — [DataSphere](../../datasphere/README.md), [FatLine](../../fatline/README.md), [AllThing](../../allthing/README.md), [TechnoCore](../../technocore/README.md)
- Backend language strategy — [ADR 0002](../../docs/adr/0002-backend-language-strategy.md)
