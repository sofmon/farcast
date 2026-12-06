# Phase 5.1 — Live Validation

Phase 5.1 asks whether TechnoCore can see what applications actually use, and whether the boundary can say what crossed it. Both halves were written against fixtures. This walk asks the two questions no fixture can answer: **does GKE's managed metrics-server answer FarCast's own client**, and **is the monitor reachable through the tunnel on the Pod's own loopback**.

Designed by [ADR 0014](../adr/0014-observed-usage.md) (compute) and [ADR 0015](../adr/0015-what-the-boundary-can-measure.md) (network).

**Walked 2026-09-09** against instance `p51b` on GKE Autopilot in `us-central1`, released the same day. About 60 minutes of billing against a ~$77.17/month floor — roughly **$0.11**. Teardown verified independently: no clusters, forwarding rules, target pools, registries, buckets or disks remained.

---

## Prerequisites

An instance installed and connected, with the kernel deployed and the build toolchain mirrored — the state [the 4.3 runbook](phase-4-3-validation.md) leaves behind. "Mirrored" means [the 4.3 runbook's step 1a](phase-4-3-validation.md#1a-mirror-the-toolchain): `farcast toolchain "$INSTANCE" --builder gcr.io/kaniko-project/executor:v1.23.2 --fetcher cgr.dev/chainguard/git:latest-dev`, refused with the digests, then re-run with the `@sha256:` references it printed. The kernel has to be deployed before the first `farcast run`, which since 2026-10-08 refuses an instance without one. *(2026-12-06, ADR 0024's M3b.9, built offline, not walked: that re-run now asks before it mirrors, or takes `--yes` where stdin is not a terminal or the output is JSON.)*

*(2026-11-15, [ADR 0023](../adr/0023-one-download-farcast.md) M2.4: `farcast usage` (steps 4 and 6) now reads the cluster in-process as the instance's reader, and read nothing until [phase 1's step 7b](phase-1-validation.md#7b-the-instances-reader-identity--not-yet-walked) has set one up and `farcast reader grant` has verified it. Step 7b is not yet walked, so a re-walk runs it first, once the instance is connected. The results below were walked with kubectl, and are not rewritten.)*

*(2026-11-16: ADR 0023's [M2 probe walk](adr-0023-m2-probe-walk.md) found that GKE's DNS endpoint refuses farcast's cluster token, scoped to `userinfo.email` alone. So at 2482810 `usage` is refused against GKE, and so is every in-process cluster call `run` and `kernel deploy` make since M2.5. A re-walk could not pass until `cloud-platform` came back. That fix was built later on 2026-11-16 and is not walked: every cluster token now carries `cloud-platform` and `userinfo.email`, so a leaked one works for every Google API the account's IAM allows, not only the cluster.)* *(2026-11-24, ADR 0023's M2 walked: the fix is walked for the writer: `kernel deploy`'s and `run`'s cluster calls worked with it. `usage` reads as the reader, which is still not walked.)*

---

## 1. Does the cluster serve the metrics API at all?

This is the assumption most likely to be wrong, and it is one command:

```bash
kubectl get --raw /apis/metrics.k8s.io/v1beta1
kubectl top pods -n farcast-system
```

Expected: `PodMetrics`, `namespaced: true`, with `list` among its verbs.

**Result: ✅.** GKE Autopilot serves it with nothing installed. The raw list also confirmed the wire shape the hand-rolled client parses — `timestamp`, `window: "30.323s"`, and per-container `usage` in **nanocores** (`335718n`) and **kibibytes** (`1984Ki`), neither of which the request path ever sees. `labelSelector` works on the aggregated API, so the kernel's `managed-by=farcast` selector narrows it exactly as it does for pods.

## 2. Does the kernel's grant work?

```bash
kubectl logs -n farcast-system deploy/technocore | grep "observed usage"
```

Expected: `sampled=N unrefreshed=0 unavailable=[]`.

**Result: ✅.** Sampling from the first tick, `unavailable=[]` throughout 42 ticks. The `metrics.k8s.io` rule, bound namespace-scoped like every other rule, is sufficient.

## 3. Is the profile document the shape and size it was designed to be?

```bash
kubectl get configmap technocore-profiles -n farcast-system -o jsonpath='{.data.profiles\.json}'
```

**Result: ✅, and one detail earned its keep.** 728 bytes for two applications after one hour; 1007 bytes for three after thirty-five minutes of a busier instance. Nothing was trimmed and no window was shortened, so the byte budget was never approached.

The bucket scheme showed exactly why its bottom is linear rather than logarithmic: `technocore` recorded `{"1": 9, "11": 1}` — a steady 1 millicore with its own start-up spike at 11 in a **separate exact bucket**. A purely logarithmic scheme would have merged the two, and the p95 an eventual resize reads would have been the spike.

## 4. Is Shrike reachable through the tunnel, on loopback?

```bash
kubectl get deploy fatline -n farcast-system -o jsonpath='{.spec.template.spec.containers[0].args}'
farcast usage "$INSTANCE"
```

Expected: `--stream-route=shrike=127.0.0.1:9090` among the args, and a `Network` section in the report.

**Result: ✅.** The route deployed, resolved, and returned Shrike's picture. **No new cluster exposure was needed**: the listener still binds loopback with no Service, and FatLine's relay reaches it because it shares the Pod. An instance with no traffic reported *"No application has made an outbound connection"* rather than a row of zeros or an error.

## 5. Do the new events fire on real traffic?

With an application whose manifest declares one host, from inside its pod:

```bash
curl https://example.com/          # declared      → allow, then close
curl https://example.com:81/       # declared host, closed port → allow, then FAIL
curl https://www.wikipedia.org/    # undeclared    → deny
curl -x http://fatline-egress…     # no credential → deny, unknown_app
```

**Result: ✅, all four.** FatLine's own log:

```
kind=close … app=reacher host=example.com bytes_up=1916 bytes_down=6410 dial_ms=25 duration_ms=70
kind=fail  … app=reacher host=example.com port=81 reason=dial_failed dial_ms=30002
kind=deny  … app=reacher host=www.wikipedia.org reason=not_in_allowlist
kind=deny  … app="" host=example.com reason=unknown_app
```

The `kind=fail` line **did not exist before this phase**: an allowed connection whose upstream could not be reached emitted an `Allow` and then nothing at all. Here it carries the dialer's full 30-second wait, which is what distinguishes a hung dial from a refused one. Connection times across the successful calls ranged 24–105 ms.

## 6. What does the report actually say?

```bash
farcast usage "$INSTANCE"
```

**Result: ✅ for the shape, and it surfaced one defect — see below.** Both halves render together, each naming what it could not measure. The unidentified caller appears as `(unidentified)` rather than an empty cell.

---

## What the walk found

### 1. The network picture is one replica's, and the report presented it as the instance's

**The defect this walk existed to find.** FatLine runs two replicas ([ADR 0005](../adr/0005-fatline-data-plane-ingress.md)); since [ADR 0013](../adr/0013-per-application-egress-identity.md) each carries its own Shrike, and therefore its own picture. A read through the tunnel lands on whichever replica terminated the stream — so four consecutive reports alternated between two different partial counts:

```
reacher{hosts=1 allows=4 fails=0 denies=1 up=7664 down=25663}
reacher{hosts=2 allows=4 fails=1 denies=0 up=5748 down=19276}
reacher{hosts=1 allows=4 fails=0 denies=1 up=7664 down=25663}
reacher{hosts=2 allows=4 fails=1 denies=0 up=5748 down=19276}
```

Neither is the instance's traffic, and both `since` timestamps were identical, so nothing in the output hinted that the picture had changed pods. This is the recurring shape: correct components, wrong at the layer where the number reaches a human.

**Fixed and re-verified live.** The report now reads the replica count from the cluster and says whose picture it is:

```
Seen by one FatLine replica, of 2. Each keeps its own picture, so these
are that replica's share of the instance's traffic, not the total.
```

The warning turns on the **replica count**, not on the monitor naming itself, so a sidecar older than the reader still triggers it — verified live against exactly that combination. Shrike also now reports its own pod name; that half is unit-tested only, because deploying it needed a new image tag and the walk was mid-teardown. *(Walked 2026-11-10: see [Session A](#session-a-2026-11-10).)*

**Aggregating across replicas is not solved here.** The route resolves to `127.0.0.1`, which is by construction whichever pod answered; the keyholder addresses replicas through a headless Service with `{ordinal}`, which a Deployment does not have. Saying the count is a share is the honest floor, not the end state.

### 2. The reading-dedupe never fired, and that is worth knowing

All 42 ticks reported `unrefreshed=0`. metrics-server's window measured **30.323 s** against the kernel's 30 s tick, so a reading had always advanced by the time it was read. The guard against counting one measurement twice is therefore **defensive rather than load-bearing at the default interval** — it is unit-tested, and it was not exercised live. A shorter `--interval` would exercise it.

*(Added 2026-10-08: the interval can now be set from the CLI, and it is recorded. To walk criterion 12:*

```bash
farcast kernel deploy "$INSTANCE" --interval=10s
kubectl -n farcast-system logs deploy/technocore --since=5m | grep "observed usage"
```

*At a 10-second tick against a ~30-second refresh, about two ticks in three read a reading that has not moved. Expect `observed usage` lines with `unrefreshed=N` above zero, including ticks whose readings were **all** unrefreshed, logged as `sampled=0 unrefreshed=N`. Before 2026-10-08 such a tick logged nothing, so the dedupe could not be seen working. Record those lines as the evidence, then restore the default with `farcast kernel deploy "$INSTANCE" --interval=0`. The deploy warns that 10s is a validation value below the default. Like `--adapt` and `--adapt-cooldown`, the interval is carried forward by later deploys that do not name it.)*

*(Walked 2026-11-10, and the dedupe fired: see [Session A](#session-a-2026-11-10).)*

### 3. The 5.2 case, in three numbers

| workload | CPU peak observed | CPU reserved | memory peak | memory reserved |
|---|---|---|---|---|
| fatline (2 containers) | 2m | 150m | 10Mi | 192Mi |
| technocore | 11m | 100m | 10Mi | 128Mi |
| reacher | 27m | 100m | 10Mi | 128Mi |

Every workload on the instance reserves between roughly **4× and 75×** what it used. That is the whole argument for Phase 5.2, measured rather than asserted.

### 4. The in-cluster build could not push, and it is not FarCast's defect

`farcast run` failed at Kaniko's push check with `DENIED: Permission 'artifactregistry.repositories.uploadArtifacts'`, despite the repository-level grant [the 4.2 runbook](phase-4-2-validation.md) prescribes being present and correct, the cluster's workload pool matching, and a pod running as `farcast-builder` **successfully reading** the same repository through the Artifact Registry API. Reads were honoured and writes were refused on the Docker token endpoint, across four attempts over twelve minutes.

**Diagnosed afterwards, and it was mostly FarCast's fault after all.** The first push happened *before* any grant existed — correct behaviour from Artifact Registry, and the walk had no way to know: the instruction that fixes it was printed only on `build`'s success path, and `run` did not print it at all. Earlier walks applied the grant before their first build because [the 4.2 runbook](phase-4-2-validation.md) tells them to; this one reached `run` first and was handed a raw permission string. That is fixed — both commands now recognise a refused push and print the grant on the failure.

What is **not** explained is the rest: after the grant was applied, the Artifact Registry API honoured it within about three minutes while the Docker registry endpoint kept refusing for at least nine, across four attempts. That is most likely the registry endpoint's own IAM cache, and it is recorded as an observation rather than a conclusion — it was not reproduced. The advice printed on failure now says a retry is worth repeating once for exactly this reason.

Two things were checked and ruled out: the project carries **no IAM deny policy**, and the workload identity pool has **no project-level grant** that could have made earlier walks work by another route.

This blocked `farcast run`, so **the walk did not exercise it**. The policy document `run` would have written was constructed by hand instead, through the product's own `fatline/policy` package so the format could not drift, and applied as the same ConfigMap FatLine watches. Everything in section 5 is therefore real traffic through a real boundary under a real per-application credential — but the path that *produces* that policy was not walked here. It was walked on 2026-09-08 for 4.4, and again on 2026-11-10 for this criterion: see [Session A](#session-a-2026-11-10).

### 5. A false finding, caught before it was recorded

The first round of probes showed an **undeclared host returning 200**, which would have been a catastrophic enforcement failure. It was not one: `FARCAST_FATLINE_PROXY` is FarCast's variable, not curl's, and the hand-made probe pod carried none of the NetworkPolicy Planck renders — so the requests went straight out to the internet without touching FatLine at all. Re-running with `https_proxy` set produced `CONNECT tunnel failed, response 403` from the boundary, as it should.

Worth recording because the mistake is instructive: the NetworkPolicy is what makes the boundary unavoidable, and a pod built by hand does not have it. Every claim about enforcement in section 5 is from the second round.

---

## Session A, 2026-11-10

Phase 5's consolidated walk, [Session A](phase-5-session-a.md#results--walked-2026-11-10), ran against instance `p5a` at commit `554d4df`. It walked the two criteria this runbook left open and the half of finding 1 it left unit-tested. Its results are the record; this is what they say about 5.1.

- **The reading-dedupe fired (criterion 12; its S8).** After `farcast kernel deploy "$INSTANCE" --interval=10s`, the kernel logged ticks whose readings were all unrefreshed, `sampled=0 unrefreshed=7` and `unrefreshed=9`, between its sampled ones. Over 10.3 minutes the sample counts in `farcast usage -o json` grew about 2.0 a minute per Pod, not the 6 a 10-second tick would add if every tick counted. That is finding 2's two ticks in three, with each reading counted once.
- **`farcast run` produced the policy the boundary enforced (criterion 13; its S11).** `run` of the egress-demo manifest wrote the egress policy, and 4.4 steps 2–8 passed against it. The policy holds credential hashes only, by a corrected check (Session A's deviation 3). reacher reached its declared host. The undeclared host, and hermit, which declares none, got `403`, logged `not_in_allowlist`. No credential got `407` and `unknown_app`. A grant took effect live in 34 s and a revocation in 58 s. Finding 4's refused push did not recur, because the grant was applied before the first build; the registry delay it records was not reproduced.
- **Shrike names its replica (finding 1).** `farcast usage` printed "Seen by one FatLine replica of 2," followed by the name of the FatLine Pod whose Shrike answered. The counts are still that replica's share, and aggregating across replicas is still not solved.
- **Found, and not fixed: `(unidentified)` also counts the operator's own traffic.** In S11's report that row (2 hosts, 30 connections) was the operator's and keepers' mTLS tunnel streams to `datasphered` and `shrike`. FatLine records those with `tenant="" app=""`, the same as an anonymous in-cluster caller, so authenticated operator traffic reads as unidentified application egress. FatLine has the peer's leaf at admission, since it decides the route from the leaf's role, but it does not record it. It is the first of Session A's findings.

---

## Criteria

| # | Criterion | Result |
|---|---|---|
| 1 | GKE Autopilot serves `metrics.k8s.io` to FarCast's hand-rolled client | ✅ |
| 2 | The kernel's new RBAC grant suffices, in every metered namespace | ✅ |
| 3 | Usage is collected without affecting metering or cost enforcement | ✅ — rate and ledger unchanged throughout |
| 4 | The profile document persists, restores, and stays small | ✅ — 1007 bytes for three applications |
| 5 | The bucket scheme separates a start-up spike from a steady state | ✅ |
| 6 | Shrike is reachable through the tunnel with no new cluster exposure | ✅ |
| 7 | An allowed connection that cannot be established is recorded | ✅ — `kind=fail`, `dial_ms=30002` |
| 8 | Bytes and connection latency are attributed per application | ✅ |
| 9 | An unidentified caller appears, named as such | ✅ — and, found 2026-11-10 and not fixed, so do the operator's own tunnel streams; see [Session A](#session-a-2026-11-10) |
| 10 | The report distinguishes "not measured" from "measured as zero" | ✅ — both states seen |
| 11 | The network counts are not presented as more than they are | ✅ **after a fix** — see finding 1 |
| 12 | The reading-dedupe is exercised | ✅ **walked 2026-11-10** in [Session A](phase-5-session-a.md#results--walked-2026-11-10) — `sampled=0 unrefreshed=7` at a 10 s tick; about 2 samples a minute per Pod, not 6. Not exercised on 2026-09-09; see finding 2 |
| 13 | `farcast run` produces the policy the boundary enforces | ✅ **walked 2026-11-10** in [Session A](phase-5-session-a.md#results--walked-2026-11-10) — `run` wrote the policy, and 4.4 steps 2–8 passed against it. Not walked on 2026-09-09; see finding 4 |
