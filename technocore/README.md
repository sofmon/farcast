# TechnoCore

> Kernel — orchestration, instance lifecycle, adaptive resource management.

> **GKE Autopilot constraints ([ADR 0003](../docs/adr/0003-gke-autopilot.md)):** TechnoCore runs as an **in-cluster Kubernetes controller** (least-privilege ServiceAccount + RBAC) operating in app namespaces — never `kube-system`. It scales apps by adjusting Pod replicas/requests (Autopilot provisions compute automatically — no node-pool management, no GKE-API calls to add capacity), and every workload it deploys must be Autopilot-admission-compliant (resource **requests on every container**, no privileged/host-network). Applications get the SDK contract as environment from Planck's per-app ConfigMap and egress Secret, FatLine's proxy address among it, with no sidecar and no mutating admission webhook ([PLAN.md](../PLAN.md) 4.2). The control plane it drives is **private** (no public IP), but in-cluster access is over the internal endpoint regardless — TechnoCore needs no public endpoint ([ADR 0004](../docs/adr/0004-private-control-plane.md)).

## Design

[ADR 0009](../docs/adr/0009-technocore-kernel-and-cost-metering.md) settles the three questions Phase 4.1 turns on, and is the specification until this README catches up with the code:

- **TechnoCore is a stateless reconciler and the cluster is its registry.** Declared intent lives as labels and annotations on the workloads themselves, so a restart-sealed instance still has a kernel — the thing that must stay alive to say *why* it is sealed and what it costs while sealed. Its one piece of persisted state that it reads back is the cost ledger, and that is a ConfigMap because the provider computed every number in it first.
- **It reaches the API server through a hand-rolled, standard-library client, and polls rather than watches.** `client-go` would roughly triple a vendored tree this repository audits as a security property. For a kernel, a loop that cannot silently stop reconciling is worth more than freshness measured in seconds. Every write names the kernel as its field manager, `technocore` *(since ADR 0023 M2.7, built 2026-11-18, walked 2026-11-24: GKE recorded the kernel's resizes under `technocore`)*: its scale and resize patches, and its ConfigMap writes.
- **Spending is two figures, not one.** `expected` is metered locally and continuously — Autopilot bills a Pod's *requests*, so spending is a pure function of numbers FarCast itself writes, computed by [`pricing`](pricing/) from the rate card in [ADR 0003](../docs/adr/0003-gke-autopilot.md). It needs no credential and is what every warning and every protective action fires on. One charge is not a Pod: the load-balancer carrier ([ADR 0005](../docs/adr/0005-fatline-data-plane-ingress.md)) bills by the hour whatever runs behind it, so since 2026-10-08 the kernel reads FatLine's one Service each tick and meters it as **instance overhead** — counted against the limit, shown on its own by `farcast costs`, never inside an application's share, because no application can be stopped to remove it. A Service it cannot read is billed as present. What it still cannot see from inside the cluster — data through the carrier, bucket storage and operations, registry storage — is named by `farcast costs` every time, and `confirmed` is what catches it. `confirmed` is the provider's own number for a window that has closed; it arrives about a day late, never drives an action, and exists to correct `expected` and calibrate the model behind it. The correction is clamped, and a missing `confirmed` is a named state rather than a zero — so a billing feed that lies, breaks or never arrives can make the estimate wrong but cannot switch the guard off.
- **No billing credential enters the cluster.** `confirmed` is pulled by the operator's machine, which already holds the credential, and pushed in. Reading it in-cluster would mean a grant scoped to a *billing account* — every project the operator owns, not just FarCast's.

### What a cost shutdown may not stop

Workloads carry `farcast.sofmon.com/tier` — `kernel`, `system`, `app` or, since 2026-12-23, `elective`. A cost shutdown scales down `elective` workloads first, which are AllThing's GPU models ([below](#gpu-windows)), and then `app` ones, most expensive first, and nothing else. `datasphered` and FatLine are `system` and are never stopped by one: at ADR 0003's rates the whole system tier — FatLine with its Shrike sidecar, and the keyholder — is about $18.50/month against an instance floor near $77, so stopping it saves a fifth of the bill and makes the instance unsealable while the rest keeps billing ([ADR 0008](../docs/adr/0008-in-cluster-key-delivery.md)'s recovery-floor finding). When every application is stopped and spending is still over the limit, TechnoCore reports the floor and names the levers that remain — releasing the load-balancer carrier, or releasing the instance. Both destroy operator-visible capability; a kernel does not take them on its own.

## Packages

| Package | What it is |
|---|---|
| [`pricing`](pricing/) | The Autopilot rate card from [ADR 0003](../docs/adr/0003-gke-autopilot.md), the GPU machines a GPU Pod is billed as, and the arithmetic that turns declared Pod requests into money. No dependencies, no cluster access — the sums only. |
| [`kube`](kube/) | A hand-rolled, standard-library Kubernetes client scoped to what a kernel needs: list pods and deployments, read requests and conditions, patch the scale subresource. Polls; does not watch. Its writes name `technocore` as their field manager *(since ADR 0023 M2.7)*. |
| [`tier`](tier/) | The `farcast.sofmon.com/tier` classification and the rule that only applications and GPU windows are stoppable by a cost shutdown. |
| [`cost`](cost/) | The `expected`/`confirmed` ledger, the calibration clamp, and threshold assessment against the limit. |
| [`usage`](usage/) | What workloads actually consume, as a bounded rolling distribution per application. Advisory: nothing in the cost path reads it. |
| [`adapt`](adapt/) | What an application's reservation *should* be, given what it used. Pure arithmetic — no cluster, no clock, no side effects. |
| [`kernel`](kernel/) | The reconcile loop that joins them: observe, meter, assess, act — plus the ConfigMap checkpoint that makes the accounting survive a restart, and the status document AllThing reads. |
| [`deploy`](deploy/) | The kernel's own Namespace, ServiceAccount, RBAC and Deployment, rendered as a YAML apply stream. |
| [`cmd/technocore`](cmd/technocore/) | The in-cluster entrypoint: `technocore serve`. |

### Two things in here that look like details and are not

**The ServiceAccount token is re-read on every request.** A projected token is rotated by the kubelet while the pod runs, so a client that reads it once works perfectly until it abruptly does not — 401s an hour in, from a process that has been healthy since start-up.

**An unlabelled workload is protected, not stopped.** It could be a mislabelled application, where stopping it saves money, or a system component whose label was lost, where stopping it costs an instance nobody can unseal while it carries on billing. Those two mistakes are not equally bad, so the tie goes to not stopping — and the kernel reports what it could not classify rather than guessing. The cost is real and stated: on an instance whose workloads carry no labels, a cost shutdown does nothing but say so.

**A cost shutdown stops Deployments, not Pods.** Deleting a pod only makes its controller create another one, so the meter reads pods — which is what Autopilot bills — and the shutdown scales deployments, which is what can actually be stopped. The two are attributed to each other through the deployment's own selector.

**Everything the kernel writes to STOP something is a zero.** There is no code path that scales replicas up. Bringing an application back after a cost shutdown is an operator decision, and a `confirmed` correction that dropped accrued spend below the limit leaves the applications stopped and the operator informed — which is the right way round.

Since [ADR 0016](../docs/adr/0016-adaptive-resources.md) that is no longer the *whole* story: the kernel can also change an application's resource **requests**, which is the one write it makes that can add capacity and cost money. It is off by default, it touches applications only, and every bound on it is in [What the kernel may resize](#what-the-kernel-may-resize) below.

**The floor means "nothing left to stop", not "nothing was stopped".** An instance whose every scale call was refused has a permissions problem and plenty left to stop; reporting that as the floor would tell the operator the kernel had done all it could when it had done nothing.

### What the kernel is allowed to do

The grants are exactly the verbs [`kube`](kube/) calls, and the shape is as important as the list:

| Resource | Verbs | Why |
|---|---|---|
| `pods` | `list` | The meter reads what Autopilot bills. |
| `pods.metrics.k8s.io` | `list` | The profile reads what a pod actually uses. |
| `deployments` | `list`, `patch` | The shutdown reads what can be stopped; the resize changes what one reserves. |
| `deployments/scale` | `patch` | The only thing the kernel ever writes to a workload. |
| `configmaps` | `create` | To make its ledger the first time. |
| `configmaps` (named `technocore-ledger`) | `get`, `update`, `patch` | To maintain it, and nothing else in the namespace. |
| `configmaps` (named `technocore-confirmed`) | `get` | To read the provider figures the operator pushes — and never to write one. |
| `configmaps` (named `technocore-namespaces`) | `get` | To read the namespaces the operator asked to meter — and never to widen or narrow its own scope. |
| `configmaps` (named `technocore-profiles`) | `get`, `update`, `patch` | To maintain the usage profiles, in their own object so they can never make the ledger unwritable. |
| `configmaps` (named `technocore-status`) | `update` | To say on every tick what it sees, for AllThing. It never reads it back. |

There is no `watch` (the loop polls), no `delete`, and no `get` on anything it does not own. Those absences are each a design decision rather than an oversight, and a test fails if any of them appears.

**The rules are a ClusterRole that is never bound cluster-wide.** A ClusterRole is a rule set, not a grant; binding it with a *RoleBinding* grants it in one namespace only. That is how the kernel reads pods in the namespaces FarCast owns and nowhere else — a `ClusterRoleBinding` would hand it every pod in the cluster, including the managed ones [ADR 0003](../docs/adr/0003-gke-autopilot.md) puts out of bounds.

**Create cannot be restricted by name.** Kubernetes does not know an object's name at authorization time, so `create` is namespace-scoped and every verb afterwards is pinned to the single ledger object. Without that pin the kernel could read and rewrite any ConfigMap in the namespace it shares with FatLine and `datasphered`.

### How `confirmed` arrives

The operator's machine already holds the cloud credential, so it reads the bill and pushes the number: `farcast kernel confirm` writes a `technocore-confirmed` ConfigMap and the kernel picks it up on its next reconcile. Reading billing in-cluster would need a grant scoped to a *billing account*, which spans every project the operator owns and not just FarCast's.

**The kernel is granted `get` on that object and nothing else**, and the asymmetry is the security property: it cannot author a confirmation, so it cannot fabricate the one input that corrects its own estimate. Together with [ADR 0009](../docs/adr/0009-technocore-kernel-and-cost-metering.md) decision 5's clamp, a confirmed figure is untrusted input twice over — the kernel did not write it, and it cannot move the estimate more than a factor of two in either direction.

Confirmations are applied *before* anything is metered on each tick, so the assessment already reflects them. Re-reading the same document every tick is a no-op: a window already in the ledger comes back as an overlap and is skipped, and one belonging to a period that has rolled away is skipped too. Neither is a fault — both happen on every tick once the operator has pushed anything at all.

### How a new application namespace becomes metered

Two things have to happen when Planck creates an application namespace, and doing only one is worse than doing neither.

**Permission.** [`deploy.RenderNamespaceBinding`](deploy/) emits a RoleBinding granting the kernel's ClusterRole inside that namespace. It lives in TechnoCore's package rather than the translator that creates the namespace: a translator writing its own version would be a second copy of the kernel's permission model, free to drift from the ClusterRole it references.

**Configuration.** The kernel reads a `technocore-namespaces` ConfigMap on every tick and adds what it names to the configured set. This exists so that deploying an application does not restart the kernel — it is single-replica and `Recreate`, so re-rendering the workload with a longer `--namespaces` argument would tear down the meter at exactly the moment new spending starts. The kernel is granted `get` and never `update`: a kernel that could edit its own metering scope could narrow it, and a narrowed scope looks identical to an instance that is not spending anything.

Discovery only ever **adds**. A document that omitted `farcast-system` would otherwise stop the instance's own components being metered, and under-reporting is the direction this package exists to avoid.

### When the kernel cannot see a namespace

A namespace the operator asked for but the kernel cannot list is almost always a missing RoleBinding — and it means the workloads there are running, billing, and counted nowhere. The response is graded:

- **One namespace refusing is a finding.** It is recorded in `Report.Unreachable`, the tick continues, and the rest of the instance is still metered — a single misconfigured application must not disable cost enforcement everywhere.
- **Every namespace refusing is a fault.** The tick fails. Carrying on would report `$0` for an instance that is still spending, which is the failure this component exists to prevent.
- **An incomplete tick never claims the instance floor.** `Report.Complete()` gates it, in both `Report.AtFloor()` and the shutdown's own result: a namespace the kernel could not read may hold the very workloads it would be saying it has run out of ways to stop.

### The kernel publishes what it saw, so nothing models it twice

`farcast costs` reports spending by reading the kernel's own checkpoint — the rate, the pod count, the level, and the limit **the cluster is actually enforcing**, all written as an `Observation` alongside the ledger.

It would be easy for the CLI to list pods and price them itself. That is the mistake: two implementations of the same arithmetic eventually quote two different numbers, and the one an operator reads would not be the one enforcement acts on. The same reasoning is why the observation carries the kernel's limit rather than the operator's recorded one — when a limit has been changed locally and not redeployed, the cluster is still acting on its own, and a report that quietly showed the local figure would be describing an enforcement that is not happening.

The observation rides the checkpoint's schedule rather than adding a write per tick, so it is as stale as the last checkpoint and carries the timestamp that says so. It also carries `Incomplete` and the unreadable namespaces, because a figure built on a partial picture is a floor and not a total.

That report is for the operator. **What the kernel sees now is a second document,** the ConfigMap `technocore-status`, written whole on every tick since 2026-12-23 *(built, not walked)*. It holds the level, the limit, what is spent, the rates, what the cluster itself will still add, and what was stopped, each with its name and what it was costing an hour. It names no other application. AllThing reads it before it opens a GPU window, and opens none when it is old, missing, incomplete or of another version. A write that fails is logged and stops nothing.

### GPU windows

*(2026-12-23, [ADR 0025](../docs/adr/0025-allthing-depths-and-scheduled-windows.md) decisions 6 and 7: built and tested over fakes. No GPU workload exists before AllThing's phase 6.2.)*

AllThing raises a model's Deployment for scheduled work and sets it to zero again. The kernel starts none. What it does with one:

- **It prices the whole machine.** A GPU Pod is billed as the smallest machine of its class that holds it, from a dated table, by the class in its node selector. A class or a size nobody has priced costs as much as the dearest one known, and is counted and reported as such.
- **It charges each start,** once for each Pod: 8 minutes of the machine, for the boot and the removal it cannot see. That is an assumption until 6.2 measures it. Which Pods were charged is in the checkpoint, beside the ledger.
- **It stops one that is up too long.** The longest window the operator accepted is an annotation on the Deployment, `farcast.sofmon.com/longest-window`: two hours where it is missing or cannot be read, and `none` on a model accepted as always on. This needs no limit reached, and is recorded with the reason `longest_window`.
- **It keeps windows out of the projection.** A window that burns a dollar an hour for ten minutes would otherwise read as a month of it. What windows have cost is reported beside the total, and is inside it.

### What it stopped, and the floor, outlive the kernel

*(Checkpoint version 2, 2026-11-12.)* Spending is accrued per application under `<namespace>/<app>` (`kernel.AppKey`), not the bare name: two namespaces may each run a `web`, and a ledger keyed by name adds them together so that neither share can be told apart. The usage profiles are keyed the same way, so a resize is never sized on another namespace's readings. A version 1 checkpoint is still read, and restores every figure exactly; its bare-named entries are kept as written rather than re-keyed to a namespace the kernel would have to guess, and they read as accrued before namespaces were recorded until the period ends.

The checkpoint also records **each workload a cost shutdown stopped** — namespace, Deployment, when, `cost_guard`, the hourly figure it was saving — until the kernel sees it running again, sees its namespace without it, or stops metering its namespace, and **the instance floor** ([ADR 0009](../docs/adr/0009-technocore-kernel-and-cost-metering.md) decision 8) while it holds: since when, what still burns, and the levers left, `drop_carrier` while the carrier is billed and `release_instance`, which the kernel names and never takes. Without them a restarted kernel, and every report read from it, could say an application is stopped but never why. A stop, or the floor newly reached, is checkpointed at once rather than on the five-minute schedule — the ledger's ConfigMap alone, retried on every tick until a write succeeds; the usage profiles wait for the schedule, which does not move. Nothing is written to the workload itself: an annotation would be a second write the provider keeps with its full body for 400 days ([ADR 0019](../docs/adr/0019-what-the-cluster-tells-its-provider.md)), and outside the verb set ADR 0009 decision 3 grants. The records pass decision 2's test because the provider very likely already holds each scale-down's full body in Admin Activity — ADR 0019 infers it from the documented audit policy, and it has not yet been seen in a walk — with the requests that price the saving in the same body. The off-schedule ledger write is logged at Metadata level, without its content: beside a stop it dates the stop a second time, and the floor's first one has a time the provider can already work out from the scale-downs, the limit in the kernel's Deployment arguments, and its own bill.

**The upgrade is one way.** A kernel built before version 2 refuses a version 2 checkpoint, so rolling the kernel's image back past this change leaves it failing to start ("restore the ledger") and the instance without cost enforcement until a kernel that reads version 2 is deployed again. Roll forward, not back.

### What a pod uses, as opposed to what it reserves

Everything above is about **requests**, because requests are what Autopilot bills. [ADR 0014](../docs/adr/0014-observed-usage.md) adds the other half: what a pod actually consumes, read from the aggregated `metrics.k8s.io` API on the same tick, by the same client, and surfaced as `farcast usage`.

Four things about it are decisions rather than details.

**It never enforces.** The cost meter reads requests and only requests. A namespace whose metrics cannot be read is a named state on the report — and unlike metering, *every* namespace failing is still not a fault. The asymmetry is the point: metering that reads nothing would report `$0` for an instance that is spending, so it must fail loudly; a profile that reads nothing means a future resize declines, which is the safe direction.

**A profile describes one pod, not one application.** Summing three replicas and recommending the total as a request would be wrong by the replica count. Each pod contributes its own sample, so the distribution is across pods and time together, and the replica count is recorded beside it as the separate question it is.

**History is a bounded distribution, never a sample log.** Twenty-four hourly slots per application, each an exponential-bucket histogram with an exact count, sum and peak. The stored size is fixed by the window rather than by uptime, so an instance up for a year holds what one up for a day holds. Keeping samples instead would have grown until a 1 MiB ConfigMap started refusing writes — months after it worked in testing — and a thirty-second series of per-application CPU is a timeline of when the operator is awake. Trend is the last hour compared against the day, not a chart.

**The profiles are their own ConfigMap.** Not a section of the ledger's: the ledger must always be writable, and an advisory document must never be able to make the cost checkpoint fail. It is trimmed to a byte budget by shortening the retained window for everybody first, and only then dropping the least recently seen — degrade uniformly before degrading anybody to nothing. Both are published, because a window that is short because the budget shortened it looks exactly like an instance that has only just started.

Storing these numbers discloses nothing new, by [ADR 0009](../docs/adr/0009-technocore-kernel-and-cost-metering.md) decision 2's own test: they come from the provider's kubelet by way of the provider's metrics-server, so the cloud measured every one of them first.

**Network I/O is not here, and that is a decision.** It is measured at the boundary, by [FatLine and Shrike](../shrike/README.md), and `farcast usage` joins the two halves in its report rather than routing one through the kernel ([ADR 0015](../docs/adr/0015-what-the-boundary-can-measure.md) decision 5). Autopilot bills CPU and memory, so network counters are not an input to the resize these profiles exist to feed — and carrying them here would mean either giving FatLine a cluster credential or giving the kernel a scrape path to a pod, both bought for a number nothing enforces on.

### What the kernel may resize

[ADR 0016](../docs/adr/0016-adaptive-resources.md). The 5.1 walk measured every workload on a live instance reserving **four to seventy-five times** what it used; this is what corrects that, and it is the first thing TechnoCore writes to a workload that is not a zero.

**CPU is a rate; memory is a level.** A process at the 95th percentile of its CPU is briefly throttled — a delay, and it recovers. A process at the 95th percentile of its memory is killed one time in twenty. So CPU is sized from the observed **p95** and memory from the observed **peak**, with more headroom on memory because a day's peak is a lower bound on a week's. Using one statistic for both would be tidier and wrong in the direction that kills things.

**Applications only, and off by default.** The tunnel and the key holder are what an operator recovers an instance *through*, and a kernel that could resize them could take away the means of fixing its own mistake; resizing itself is the same hazard with a shorter loop. And because every other guard here is a judgement about numbers, the operator gets to see what the kernel would have done to *their* instance before it may do it — `farcast usage` prints the advice whether acting is on or off, and `--adapt` is rendered as a visible argument on the workload.

**Four bounds, each a refusal rather than an approximation.** Nothing is sized from too few readings; a target within a quarter of the current reservation is not worth a rollout; one adjustment moves by at most a factor of two, so neither a quiet hour nor a spike can be acted on in one leap; and nothing goes below a floor, because a reservation too small to start with turns an over-provisioned application into a broken one.

**The cooldown lives on the workload.** A resized Deployment carries `farcast.sofmon.com/adapted-at` and `adapted-from`, in the same patch as the resize — a stamp written separately could be lost while the change landed. A restarted kernel reads its own last change off the object, because the cluster is the registry. A stamp nobody can parse counts as never resized: a typo must not freeze a reservation forever.

**An increase may spend up to the limit and not past it.** The operator approved a limit, not an open budget. A decrease is never gated on cost — on an instance already over its limit it is the only thing that helps.

**Two of the phase's bullets are refused.** A pod with more than one container is not resized at all: the profile is per pod, so nothing in it says which container's reservation the measurement justifies. And replica count is not adjusted, because the manifest says nothing about whether an application may correctly run twice — inferring that from a CPU measurement is inferring a correctness property from a resource one, and being wrong corrupts data rather than costing money.

**`patch` on deployments cannot be narrowed to fields.** Kubernetes has no way to say "may change requests but not the image". The narrowing that is available is applied — the binding is namespaced, and the code refuses anything that is not application-tier — and a test asserts the grant so it cannot widen without somebody deciding to.

### One replica, replaced rather than overlapped

The kernel is a meter with a single ledger, so its Deployment is `replicas: 1` with `strategy: Recreate`. A rolling update would run two kernels for a few seconds; both would meter the same instance into their own in-memory ledgers and race to write the same checkpoint, and the period's spending would become whichever wrote last.

It carries **no PodDisruptionBudget**, deliberately: a single-replica workload behind `minAvailable: 1` makes every node drain hang forever, which would block the auto-upgrades ADR 0003 accepts. The checkpoint is what makes the kernel's own reschedule survivable — the successor bills the gap it slept through — so it does not need one.

*The operator-side commands are `farcast kernel deploy|meter|confirm` (4.1), `farcast costs` (4.3) and `farcast usage` (5.1). `farcast kernel deploy --adapt` is what lets the kernel act on what `farcast usage` shows; `--adapt-cooldown` (default 6h, 1m–720h) and `--interval` (default 30s, 5s–5m) set the resize cooldown and the reconcile interval, and the kernel refuses values outside those bounds itself. All three are recorded and carried forward by every later `kernel deploy` that does not name them — before 2026-10-08 any redeploy silently switched adapting off.*
