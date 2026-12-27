# TechnoCore

> Kernel — orchestration, instance lifecycle, adaptive resource management.

> **GKE Autopilot constraints ([ADR 0003](../docs/adr/0003-gke-autopilot.md)):** TechnoCore runs as an **in-cluster Kubernetes controller** (least-privilege ServiceAccount + RBAC) operating in app namespaces — never `kube-system`. It scales apps by adjusting Pod replicas/requests (Autopilot provisions compute automatically — no node-pool management, no GKE-API calls to add capacity), and every workload it deploys must be Autopilot-admission-compliant (resource **requests on every container**, no privileged/host-network). Applications get the SDK contract as environment from Planck's per-app ConfigMap and egress Secret, FatLine's proxy address among it, with no sidecar and no mutating admission webhook ([PLAN.md](../PLAN.md) 4.2). The control plane it drives is **private** (no public IP), but in-cluster access is over the internal endpoint regardless — TechnoCore needs no public endpoint ([ADR 0004](../docs/adr/0004-private-control-plane.md)).

## Design

[ADR 0009](../docs/adr/0009-technocore-kernel-and-cost-metering.md) settles the three questions Phase 4.1 turns on, and is the specification until this README catches up with the code:

- **TechnoCore is a stateless reconciler and the cluster is its registry.** Declared intent lives as labels and annotations on the workloads themselves, so a restart-sealed instance still has a kernel — the thing that must stay alive to say *why* it is sealed and what it costs while sealed. Its one piece of persisted state is the cost ledger, and that is a ConfigMap because the provider computed every number in it first.
- **It reaches the API server through a hand-rolled, standard-library client, and polls rather than watches.** `client-go` would roughly triple a vendored tree this repository audits as a security property. For a kernel, a loop that cannot silently stop reconciling is worth more than freshness measured in seconds. Every write names the kernel as its field manager, `technocore` *(since ADR 0023 M2.7, built 2026-11-18, walked 2026-11-24: GKE recorded the kernel's resizes under `technocore`)*: its scale and resize patches, and its ConfigMap writes.
- **Spending is two figures, not one.** `expected` is metered locally and continuously — Autopilot bills a Pod's *requests*, so spending is a pure function of numbers FarCast itself writes, computed by [`pricing`](pricing/) from the rate card in [ADR 0003](../docs/adr/0003-gke-autopilot.md). It needs no credential. One charge is not a Pod: the load-balancer carrier ([ADR 0005](../docs/adr/0005-fatline-data-plane-ingress.md)) bills by the hour whatever runs behind it, so since 2026-10-08 the kernel reads FatLine's one Service each tick and meters it as **instance overhead** — counted against the limit, shown on its own by `farcast costs`, never inside an application's share, because no application can be stopped to remove it. A Service it cannot read is billed as present. What it still cannot see from inside the cluster — data through the operator's carrier, bucket storage and operations, registry storage — is named by `farcast costs` every time, and `confirmed` is what catches it. `confirmed` is the provider's own number for a window that has closed; it arrives about a day late, and exists to correct `expected` and calibrate the model behind it. A bill the operator enters counts toward the total that is compared with the limit, so it can stop applications. Its part for data that strangers sent to the public address can only close the public side *(since ADR 0026 P2)*. A bill for days with visitors corrects the model too, for as long as those days last, and below what the other bills say only as far as it shows itself *(since 2026-12-25, built offline)*. The correction is clamped, and a missing `confirmed` is a named state rather than a zero — so a billing feed that lies, breaks or never arrives can make the estimate wrong but cannot switch the guard off.
- **No billing credential enters the cluster.** `confirmed` is pulled by the operator's machine, which already holds the credential, and pushed in. Reading it in-cluster would mean a grant scoped to a *billing account* — every project the operator owns, not just FarCast's.

### What a cost shutdown may not stop

Workloads carry `farcast.sofmon.com/tier`: `kernel`, `system`, `app` or `public`. A cost shutdown scales down `public` workloads first and then `app` workloads, within each the most expensive first, and never anything else. *(`public` is the visitors' entrance of [ADR 0026](../docs/adr/0026-publishing-an-application.md) P2, built 2026-12-24 to 2026-12-25, offline; no entrance exists yet.)* *(2026-12-22, not built: [ADR 0012](../docs/adr/0012-allthing-private-inference-first.md) decision 14 adds `elective`, for AllThing's GPU workloads, stopped before any `app`.)* `datasphered` and FatLine are `system` and are never stopped by one: at ADR 0003's rates the whole system tier — FatLine with its Shrike sidecar, and the keyholder — is about $18.50/month against an instance floor near $77, so stopping it saves a fifth of the bill and makes the instance unsealable while the rest keeps billing ([ADR 0008](../docs/adr/0008-in-cluster-key-delivery.md)'s recovery-floor finding). When every application is stopped and spending is still over the limit, TechnoCore reports the floor and names the levers that remain — releasing the load-balancer carrier, taking away the public load balancer of an instance that has one *(since ADR 0026 P2)*, or releasing the instance. Each destroys operator-visible capability; a kernel does not take them on its own.

## Packages

| Package | What it is |
|---|---|
| [`pricing`](pricing/) | The Autopilot rate card from [ADR 0003](../docs/adr/0003-gke-autopilot.md), and the arithmetic that turns declared Pod requests into money. No dependencies, no cluster access — the sums only. |
| [`kube`](kube/) | A hand-rolled, standard-library Kubernetes client scoped to what a kernel needs: list pods and deployments, read requests and conditions, patch the scale subresource. Polls; does not watch. Its writes name `technocore` as their field manager *(since ADR 0023 M2.7)*. |
| [`tier`](tier/) | The `farcast.sofmon.com/tier` classification and the rule that only applications and the public side are stoppable by a cost shutdown. |
| [`cost`](cost/) | The `expected`/`confirmed` ledger, the calibration clamp, and threshold assessment against the limit. |
| [`usage`](usage/) | What workloads actually consume, as a bounded rolling distribution per application. Advisory: nothing in the cost path reads it. |
| [`adapt`](adapt/) | What an application's reservation *should* be, given what it used. Pure arithmetic — no cluster, no clock, no side effects. |
| [`kernel`](kernel/) | The reconcile loop that joins them: observe, meter, assess, act — plus the ConfigMap checkpoint that makes the accounting survive a restart. |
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
| `configmaps` (named `farcast-routes`) | `get` | To read what the operator has published and the month's public budget. The kernel can neither change nor delete it, and cannot make one, because `kernel deploy` makes it first (below) *(since ADR 0026 P2)*. |
| `services` (named `fatline`, and since ADR 0026 P2 `concourse-entrance`) | `get` | To see whether each load balancer exists and is billed. |

There is no `watch` (the loop polls), no `delete`, and no `get` on anything it does not own. Those absences are each a design decision rather than an oversight, and a test fails if any of them appears.

**It mounts one Secret, `technocore-concourse`, and may not read it through the API** *(since ADR 0026 P2, built 2026-12-24 to 2026-12-25, offline; without the Secret walked 2026-12-27)*. The Secret holds the kernel's one key, for its talk with the visitors' entrance, and the two certificates it accepts there. It opens no data. The volume is optional: an instance that never published has no such Secret, and its kernel starts without it. When the Secret is made later, the running kernel gets it without a new `kernel deploy`.

**The rights are applied before the kernel.** `kernel deploy` sends both in one stream and stops at the first failure. A kernel that may not read the entrance's Service counts a second load balancer as there, about $18 a month, on an instance that publishes nothing.

**The rules are a ClusterRole that is never bound cluster-wide.** A ClusterRole is a rule set, not a grant; binding it with a *RoleBinding* grants it in one namespace only. That is how the kernel reads pods in the namespaces FarCast owns and nowhere else — a `ClusterRoleBinding` would hand it every pod in the cluster, including the managed ones [ADR 0003](../docs/adr/0003-gke-autopilot.md) puts out of bounds.

**Create cannot be restricted by name.** Kubernetes does not know an object's name at authorization time, so `create` is namespace-scoped and every verb afterwards is pinned to the single ledger object. Without that pin the kernel could read and rewrite any ConfigMap in the namespace it shares with FatLine and `datasphered`. It can still make an object of any name that does not exist yet. Two names are the operator's own: `farcast-routes`, the route record, and `technocore-confirmed`, the confirmed figures. So `farcast kernel deploy` makes both, empty, before it applies these rights, and leaves one that is there as it is *(since 2026-12-25, built offline; the making walked 2026-12-27)*. From then on the kernel can only read them.

### How `confirmed` arrives

The operator's machine already holds the cloud credential, so it reads the bill and pushes the number: `farcast kernel confirm` writes a `technocore-confirmed` ConfigMap and the kernel picks it up on its next reconcile. Reading billing in-cluster would need a grant scoped to a *billing account*, which spans every project the operator owns and not just FarCast's.

**The kernel is granted `get` on that object and nothing else**, and the asymmetry is the security property: the kernel cannot change that object, which `kernel deploy` makes empty before the kernel has any right, so it cannot fabricate the one input that corrects its own estimate. Together with [ADR 0009](../docs/adr/0009-technocore-kernel-and-cost-metering.md) decision 5's clamp, a confirmed figure is untrusted input twice over: the kernel cannot write it, and it cannot move the estimate more than a factor of two in either direction.

**An entry counts before the checkpoint shows it.** The kernel reads the document at every look, and writes its checkpoint every few minutes. So `farcast kernel confirm` reads both before it writes *(since ADR 0026 P2)*: the checkpoint for what the kernel holds, and the document for what it reads next.

**Figures the kernel cannot use never stop its metering** *(since ADR 0026 P2)*. That covers a document it cannot read, one of another version, an entry the ledger refuses, an entry dated later than now, and a figure in the kernel's own checkpoint that the ledger refuses after a restart. The kernel applies the entries it can use, keeps its own figure for the rest, and publishes the reason as `confirmations_error`. Before that phase the first three made the tick fail, and with it every threshold and every stop. A refused figure in the checkpoint kept the kernel from starting at all.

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

### What it stopped, and the floor, outlive the kernel

*(Checkpoint version 2, 2026-11-12.)* Spending is accrued per application under `<namespace>/<app>` (`kernel.AppKey`), not the bare name: two namespaces may each run a `web`, and a ledger keyed by name adds them together so that neither share can be told apart. The usage profiles are keyed the same way, so a resize is never sized on another namespace's readings. A version 1 checkpoint is still read, and restores every figure exactly; its bare-named entries are kept as written rather than re-keyed to a namespace the kernel would have to guess, and they read as accrued before namespaces were recorded until the period ends.

The checkpoint also records **each workload a cost shutdown stopped** — namespace, Deployment, when, `cost_guard`, the hourly figure it was saving — until the kernel sees it running again, sees its namespace without it, or stops metering its namespace, and **the instance floor** ([ADR 0009](../docs/adr/0009-technocore-kernel-and-cost-metering.md) decision 8) while it holds: since when, what still burns, and the levers left, `drop_carrier` while the carrier is billed, `drop_public_carrier` while the public load balancer is *(since ADR 0026 P2)*, and `release_instance`, which the kernel names and never takes. Without them a restarted kernel, and every report read from it, could say an application is stopped but never why. A stop, or the floor newly reached, is checkpointed at once rather than on the five-minute schedule — the ledger's ConfigMap alone, retried on every tick until a write succeeds; the usage profiles wait for the schedule, which does not move. Nothing is written to the workload itself: an annotation would be a second write the provider keeps with its full body for 400 days ([ADR 0019](../docs/adr/0019-what-the-cluster-tells-its-provider.md)), and outside the verb set ADR 0009 decision 3 grants. The records pass decision 2's test because the provider very likely already holds each scale-down's full body in Admin Activity — ADR 0019 infers it from the documented audit policy, and it has not yet been seen in a walk — with the requests that price the saving in the same body. The off-schedule ledger write is logged at Metadata level, without its content: beside a stop it dates the stop a second time, and the floor's first one has a time the provider can already work out from the scale-downs, the limit in the kernel's Deployment arguments, and its own bill.

**The upgrade is one way.** A kernel built before version 2 refuses a version 2 checkpoint, so rolling the kernel's image back past this change leaves it failing to start ("restore the ledger") and the instance without cost enforcement until a kernel that reads version 2 is deployed again. Roll forward, not back.

### What visitors may cost

*Built 2026-12-24 to 2026-12-25, offline ([ADR 0026](../docs/adr/0026-publishing-an-application.md) P2). The visitors' entrance is built since 2026-12-25, and `farcast publish`, which starts it, since 2026-12-26, both offline. On 2026-12-27 a kernel with P2's code ran for some minutes on a real instance that publishes nothing: it counted one load balancer, not two, and logged no problem of the public side. TechnoCore never guarded a public site on a real instance.*

Strangers decide how much a published application sends. So the public side has a monthly budget of its own inside the one cost limit, and it serves only under a lease from the kernel. On an instance that publishes nothing there is no public side to guard, and the kernel reads one ConfigMap and one Service more at each look.

**One look.** At least every 30 seconds while something is published, the kernel:

1. reads the route record, after it has listed the workloads, so an entrance the operator has just reopened is not stopped again;
2. asks every Pod of the visitors' entrance (four at most) and its separate meter what they sent;
3. charges the higher of the two numbers to the budget and to the cost ledger;
4. decides whether the site is open, resting or closed;
5. writes the checkpoint, and only then allows the next bytes. If the write fails, nothing is allowed.

A lease is good for five minutes at the record's speed, and never for more than is left of the day and the month. If the kernel dies, the site closes by itself.

**When a Pod ends.** A Pod that is gone is charged for everything it was still allowed, because nobody can ask it any more. So a Pod that is about to end gets one lower grant, enough for a minute, and replacing an idle entrance costs a minute and not a whole lease. While one Pod may still send what is left of the budget, another gets no lease, and the report says so. A Pod that is still listed after the time it had to stop is on a machine that is gone. It gets no lease, and its silence is not counted.

**What it believes.** The numbers come from a program that strangers write to. So the entrance's count is believed only up to what it was allowed, and the meter's only up to what a machine can send in the time that passed (7 Gbps, a first guess). A number above that closes the site, and only the believable part is charged.

The meter counts more than the leases do, because the system answers by itself: health checks, lease calls, acknowledgements. So each Pod may send 1 GiB, plus a tenth of what its leases explain, more than its leases in one UTC day. What was left unexplained is excused when the day turns. Everything the meter counts is charged all the same. Both numbers are first guesses.

**Three states.**

- **open:** visitors are served.
- **resting:** a tenth of the month's budget was used in one UTC day. The site opens again after midnight UTC, and its entrance keeps running.
- **closed:** the entrance is scaled to zero. Only `farcast publish budget` opens the site again, also after the month has turned. The reasons are:

| Reason | What happened |
|---|---|
| `public_limit` | the whole instance reached 90% of its cost limit |
| `public_budget` | the month's budget for public traffic was used |
| `public_meter` | a Pod sent more than its leases and the day's tolerance allow, or gave a number that cannot be true |
| `public_meter_silent` | the separate meter did not answer for 10 minutes of one day |

The kernel never starts anything. If the site is open or resting and its entrance has no copy, the report says so and names `farcast publish budget`, which starts it. While the kernel cannot read the route record, it leaves alone an entrance that it had stopped and that runs again, because the operator may just have opened the site. That entrance has no lease. The kernel does not wait like this after a `public_meter` stop or at 90% of the limit.

**Two levels.** `level` is the whole total against the limit. At 90% it closes the public side. `apps_level` alone stops applications. It leaves out two things: the part of a bill for data that strangers sent to the public address, and traffic above the month's public budget. The kernel decides at the moment it charges how much of a charge the budget still covers, and keeps the two kinds apart from then on. So whatever number a meter gives, at most the month's public budget counts toward stopping an application, and the total can pass the limit while applications keep running. The price is on the other side: a meter that was taken over can hide what a bill holds above the kernel's own estimate from `apps_level`. The total still shows it, and above the day's tolerance the site is closed. `apps_level` is published only where it differs, and `month_over` says how much was above the budget.

**What the kernel cannot end** is data sent to the address while the site is closed. Only taking the public load balancer away ends that. The kernel names that lever (`drop_public_carrier`) and does not pull it. One charge covers both load balancers.

**Two more rules.** While the month's public budget is not used up, the rest of it counts as spent before any application is enlarged. And a published application is never resized, because its door is a second container and the kernel resizes no Pod with two.

**When the clock is wrong.** Days and months are UTC. A clock that goes back by less than a day changes nothing. If the stored day is more than one day ahead of the clock, the kernel goes on with the clock's date, keeps every amount of the public budget and says so once. Two cases can still fill that budget once before its time: one look with a clock that is ahead, and one with a clock that was more than a day behind. The cost ledger itself is not protected: after one look with a clock in a later month it counts nothing until that month begins ([`docs/backlog.md`](../docs/backlog.md), B232).

**In the checkpoint.** `public_version` says that this kernel knows these rules. `public_ledger` holds the budget and a book for each Pod, and is kept when the ledger's period ends. A kernel that finds it damaged does not start, because from zero the budget would be full again. No hostname is in the checkpoint or in the log.

**Keys.** The kernel reads its key pair and the two certificates it accepts from `/var/run/farcast/concourse`, again at each look. They are `tls.crt`, `tls.key`, `entrance.crt` and `meter.crt`, from the Secret `technocore-concourse`. A kernel that has never read a complete set gives no lease, says so, and goes on metering. One that has goes on with the last one, and says so.

**New keys close no site** *(since ADR 0026 P3, built 2026-12-25, offline)*. `farcast redeploy` is to write new keys here before it replaces the entrance, and the running entrance knows only its old ones. So the kernel keeps the last complete set in memory. A Pod that has answered with an older set is asked with that set, gets new leases and gives its last one back, until it is gone. A Pod that has never answered is asked with the new set alone. While a Pod works with old keys, the kernel says so, because after ten minutes it means that the command did not end. The old set is not in the checkpoint: a kernel that starts again in that time knows only the set that lies there. Then visitors get nothing after two to five minutes, when the running entrance's last lease ends. After ten minutes the site is closed, until `farcast redeploy` has run to its end and `farcast publish budget` opens it.

**What it publishes for `farcast publish` and `world`** *(since the same day)*. It writes its checkpoint at once when the revision of the route record changes, or the lowest revision that the running entrances work with. An entrance that is ending counts until its time is over, because it still has visitors. The counts of visitors' connections, accepted and turned away, stand beside them. They are only shown, and nothing is decided by how high they are. But they may only go up until the entrance starts again: a report with a lower one is treated as no answer.

**What it says about its keys** *(since ADR 0026 P3.10, step a, built 2026-12-27, offline)*. Two fields of the checkpoint are for `farcast redeploy`, which cannot ask the kernel anything. While something is published, `lease_keys` names the set of three certificates that the kernel works with, as one SHA-256 over them, or says `none` when it has no usable set. It is made from certificates only, never from a private key, and a new value is written at once. `old_keys_since` is the time since when a running entrance, or its separate meter, does not have the newest set. It is kept for each Pod and goes with the Pod. It is missing when every entrance that runs has the newest set, when none runs, and while the only ones that could have an older set have never answered. A Pod that was seen with an older set and answers no more keeps its time.

**When the route record is lost** *(since the same day)*. The kernel keeps the last revision it saw and the first day on which something was public (`published_since`), from the first record that says so or the first entrance that runs. When the record is empty or gone after that, somebody deleted it. The kernel says so as a problem, and visitors cannot come in. `farcast kernel confirm` then takes no bill, because it cannot know whether a part of it is for visitors. `farcast publish rm <instance> --everything` writes a new record, with the first day from the kernel. When the checkpoint was deleted too and no entrance runs, nothing in the cluster remembers it, and the instance counts as one that never published.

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

It carries **no PodDisruptionBudget**, deliberately: a single-replica workload behind `minAvailable: 1` only delays each upgrade of a node by up to an hour, and then GKE removes the Pod all the same *(corrected 2026-12-25 from [Google's page](https://docs.cloud.google.com/kubernetes-engine/docs/concepts/cluster-upgrades-autopilot); it said that a drain would hang forever)*. The checkpoint is what makes the kernel's own reschedule survivable — the successor bills the gap it slept through — so it does not need one.

*The operator-side commands are `farcast kernel deploy|meter|confirm` (4.1), `farcast costs` (4.3) and `farcast usage` (5.1). `farcast kernel deploy --adapt` is what lets the kernel act on what `farcast usage` shows; `--adapt-cooldown` (default 6h, 1m–720h) and `--interval` (default 30s, 5s–5m) set the resize cooldown and the reconcile interval, and the kernel refuses values outside those bounds itself. All three are recorded and carried forward by every later `kernel deploy` that does not name them — before 2026-10-08 any redeploy silently switched adapting off.*
