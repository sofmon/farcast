# Runbook — Phase 2 Validation: The Networking & Security Boundary

**Goal.** Prove the Phase 2 deliverable: FatLine is the deny-by-default boundary
([2.1](../../fatline/README.md)), Shrike monitors and alerts on it
([2.2](../../shrike/README.md)), and the operator can `farcast connect` to an
instance through the mutually-authenticated tunnel ([2.3](../../farsight/cli/README.md),
[ADR 0005](../adr/0005-fatline-data-plane-ingress.md) / [ADR 0006](../adr/0006-connect-bootstrap-kubectl.md)).

It is in **two tiers**:

- **Part A — Local (free, no cloud).** Validates the FatLine egress proxy + the
  Shrike sidecar wire end-to-end over loopback, plus the tunnel/crypto via the
  test suite. Run this first — it needs nothing but the repo and `curl`.
- **Part B — End-to-end on a real GKE instance (billable).** Validates the
  `farcast connect` bootstrap for real: mint identity → deploy FatLine → provision
  the public mTLS load balancer → dial the tunnel. **This provisions a standing
  ~$18/mo load balancer**; Step B6 tears it all down.

**What Part B exercises that unit tests cannot:** a real FatLine container image,
`kubectl apply` over the IAM-gated kubeconfig, a real `Service{type:LoadBalancer}`
getting a public IP, and the mTLS handshake across the open internet.

**Cost & time.** Part A: free, ~5 min. Part B: the instance itself (empty
Autopilot) is cheap, but the **load balancer bills ~$18/mo while it exists** —
budget the test to a single session and run Step B6 to delete it. The instance's
image registry is storage-only and rounds to $0. Time: ~3–5 min for `connect`
(including the image build and push it performs itself), ~3–5 min for the
`release` teardown to finish (the command itself returns once the deletion is
accepted; the cluster shows `STOPPING` while it completes).

> **Status.** Part A passes and **Part B was executed end-to-end against real GCP on
> 2026-08-25** — install → registry → engine-free image build/push → digest-pinned
> deploy → public mTLS carrier → tunnel → reconnect → teardown, finishing with zero
> billable resources left in the project. Three defects were found and fixed in the
> process (an invalid image tag derived from a dev build's `+dirty` version; the mTLS
> Secret mounted root-only so the non-root container crash-looped; and the Part B
> `curl` check below, which cannot work on macOS). Two behaviours are normal rather
> than faults and are noted in Troubleshooting: a transient GKE `Internal` error, and
> `release` refusing while Autopilot has an operation in flight.

---

# Part A — Local validation (free)

> **Shortcut.** [`phase-2-part-a.sh`](phase-2-part-a.sh) runs everything in Part A
> automatically and stops with a clear message on the first failure (macOS bash):
> `bash docs/runbooks/phase-2-part-a.sh`. The steps below are what it does, for
> when you want to run them by hand.

## A0. Build everything and run the guardrails

From the repo root:

```bash
./check.sh   # both Go modules: gofmt, vendor, build, vet, golangci-lint (mandatory), go test -race

# Build into ./bin/ — `go build -o fatline …` at the root would land the binary
# *inside* the fatline/ source dir (Go writes -o <existing-dir> as dir/<name>).
mkdir -p bin
go build -o ./bin/farcast ./farsight/cli/cmd/farcast
go build -o ./bin/fatline ./fatline/cmd/fatline
go build -o ./bin/shrike  ./shrike/cmd/shrike
```

✅ Expect: `./check.sh` passes, three binaries in `./bin/`. Its `go test`
step alone already proves the FatLine mTLS tunnel handshake, the per-instance CA
mint/verify, the deny-by-default allowlist (under `-race`), and Shrike's
violation table + wire round-trip.

## A1. FatLine egress + Shrike sidecar, end-to-end over loopback

This is the visible proof of 2.1 (deny-by-default egress) + 2.2 (Shrike monitors
and alerts) wired together — no cloud, no mTLS tunnel, just the egress plane and
the sidecar event wire.

Since [Phase 4.4](phase-4-4-validation.md), FatLine is identified **per
application** ([ADR 0013](../adr/0013-per-application-egress-identity.md)): it
reads a policy document rather than a manifest, and an application is whoever
holds the credential whose SHA-256 that document names. So this section runs
**two** applications — `web`, which declares a host, and `worker`, which
declares none — because the property worth showing is that one cannot use the
other's declaration.

Shrike still takes the manifest. Its job is to know what was *declared*, which
is a different question from who is *asking*.

```bash
TMP=$(mktemp -d)
SOCK="$TMP/shrike.sock"
cat > "$TMP/sample-manifest.yaml" <<'EOF'
name: validate
apps:
  - name: web
    containerfile: Containerfile
    external:
      - host: localhost
        reason: payments
EOF

# A credential per application, and the policy that names their hashes.
sha256_hex() { if command -v shasum >/dev/null 2>&1; then shasum -a 256 | cut -d' ' -f1; else sha256sum | cut -d' ' -f1; fi; }
WEB_CRED=$(openssl rand -hex 32)
WORKER_CRED=$(openssl rand -hex 32)
cat > "$TMP/policy.json" <<EOF
{
  "version": 1,
  "apps": [
    { "name": "web", "namespace": "validate",
      "credential_sha256": "$(printf '%s' "$WEB_CRED" | sha256_hex)",
      "external": [ { "host": "localhost", "reason": "payments" } ] },
    { "name": "worker", "namespace": "validate",
      "credential_sha256": "$(printf '%s' "$WORKER_CRED" | sha256_hex)" }
  ]
}
EOF

# Start Shrike (declared policy from the manifest; status on :18132):
./bin/shrike --socket "$SOCK" --manifest "$TMP/sample-manifest.yaml" --status-listen 127.0.0.1:18132 &
SHRIKE_PID=$!

# Start FatLine's egress proxy, shipping decisions to the Shrike socket:
./bin/fatline --egress-listen 127.0.0.1:18131 --policy "$TMP/policy.json" --shrike-socket "$SOCK" &
FATLINE_PID=$!
sleep 1
```

Drive traffic through the proxy and watch the boundary act. The credential rides
as proxy userinfo, which every standard client turns into a
`Proxy-Authorization` header on its own — that is what lets identity change
without the application changing:

```bash
WEB="http://web:$WEB_CRED@127.0.0.1:18131"
WORKER="http://worker:$WORKER_CRED@127.0.0.1:18131"
ANON="http://127.0.0.1:18131"

# DENIED — undeclared host (deny-by-default), repeated to exercise de-dup:
for i in 1 2 3; do curl -s -o /dev/null -x "$WEB" https://evil.example.com --max-time 3; done
# DENIED — cleartext http to a declared host (confidentiality is part of deny-by-default):
curl -s -o /dev/null -x "$WEB" http://localhost:18133 --max-time 3
# ALLOWED — a declared host. FatLine allows the CONNECT and dials localhost:18133,
# where nothing listens: the refused dial shows as `fails: 1` under `allowed`, and
# nothing leaves the machine.
curl -s -o /dev/null -x "$WEB" https://localhost:18133 --max-time 3
# DENIED — no credential at all: FatLine cannot say who is asking, so there is
# nothing to check the request against. Distinct from "you may not go there".
curl -s -o /dev/null -x "$ANON" https://localhost:18133 --max-time 3
# DENIED — worker asking for the host WEB declared, under its own identity.
# This is the property 4.4 exists for, and it is visible without a cluster.
curl -s -o /dev/null -x "$WORKER" https://localhost:18133 --max-time 3
sleep 1

echo "=== Shrike security picture ==="
curl -s http://127.0.0.1:18132/_shrike/status   # | python3 -m json.tool
```

✅ Expect the Shrike status JSON to show:
- `declared: ["localhost"]`,
- a **`warning`** violation for `evil.example.com` with **`count: 3`** and
  **`"app": "web"`** (the three denials de-duplicated into one class),
- an **`info`** violation for the cleartext attempt (`cleartext_not_allowed`),
  also attributed to `web`,
- `localhost` under `allowed` for `web`, with `allows: 1` and `fails: 1` (it was
  permitted, and the dial was refused on loopback),
- a **`warning`** violation with reason **`unknown_app`** and **no** `app` field
  — an unidentified caller has no application to name,
- a **`warning`** violation with reason `not_in_allowlist` and **`"app": "worker"`**
  for `localhost` — the same host `web` is allowed to reach.

The last two are what per-application enforcement looks like from the outside:
two applications denied the same host are two entries, not one.

Shrike's stderr should carry matching alert lines, each naming the application
(`WARN … policy violation … app=web …`). Curl exits non-zero on the denied
calls by design — the proof is the Shrike picture, not curl's exit code.

Clean up:

```bash
kill $FATLINE_PID $SHRIKE_PID 2>/dev/null; rm -rf "$TMP"
```

## A2. The mTLS tunnel & per-instance CA

The tunnel server, the client dialer, and the per-instance-CA crypto are exercised
by the test suite (the tunnel Connect e2e lives in the root `fatline` package,
plus `fatline/internal/crypto` and `fatline/identity`): a good client connects, a
foreign-CA or no-cert peer is rejected at the handshake, and the operator URI-SAN
identity is enforced. Re-run just those if you want to see them in isolation:

```bash
go test ./fatline ./fatline/internal/crypto/... ./fatline/identity/... -v 2>&1 | grep -E '^(=== RUN|--- (PASS|FAIL))' | head -40
```

The *public-path* tunnel (across a real load balancer) is what Part B validates.

## A3. `farcast connect` — the no-cloud surface

```bash
./bin/farcast help connect                 # usage renders; no "not yet implemented"
./bin/farcast connect                      # → usage error, exit 2
echo "exit=$?"
./bin/farcast connect --carrier cp-forward foo   # → unsupported carrier, exit 2
./bin/farcast connect ghost                # → "no such instance" (run install first), exit 1
```

✅ Expect the exit codes above. The full `connect` bootstrap needs a real cluster
— that is Part B.

---

# Part B — End-to-end on a real GKE instance (billable)

> **Cost gate.** Step B2 provisions a **public load balancer (~$18/mo)**. Do the
> whole of Part B in one session and run **Step B6** to delete it. The instance's
> cost limit is only *recorded* until TechnoCore (4.1), so nothing auto-stops it.

## B0. Prerequisites

- **An installed, running instance** — complete the [Phase 1 runbook](phase-1-validation.md)
  (`farcast install`) and keep its `FARCAST_CONFIG_HOME`. Reuse those variables:

  ```bash
  export PROJECT_ID="your-gcp-project-id"
  export REGION="us-central1"
  export INSTANCE="validate"
  export FARCAST_CONFIG_HOME="$HOME/.farcast-validation"
  ```

- **kubectl + the GKE auth plugin** on your PATH (the kubeconfig drives the
  control plane through them — [ADR 0006](../adr/0006-connect-bootstrap-kubectl.md)):

  ```bash
  gcloud components install kubectl gke-gcloud-auth-plugin   # or your distro's packages
  kubectl version --client && gke-gcloud-auth-plugin --version
  ```

  *(2026-11-18, ADR 0023 M2.7, built, not walked: farcast needs neither. They serve only
  this runbook's own kubectl observation, which a re-walk runs from Cloud Shell.)* *(2026-11-24, ADR 0023's M2 walked: a release farcast installed, connected, ran and released an instance from a walk shell where neither resolved, and every `kubectl` observation ran in Cloud Shell.)*

## B1. Have a checkout and a Go toolchain (no image step)

There is nothing to build by hand and no container engine to install. `connect`
compiles FatLine from *this* checkout with the local Go toolchain and pushes it
into the instance's own registry through an in-process OCI client
([ADR 0007](../adr/0007-instance-owned-image-registry.md)). All you need is what
you already have to build `./bin/farcast`:

```bash
go version          # the toolchain connect will compile with
git -C . rev-parse --show-toplevel   # the checkout it will build from
```

The registry itself is created by `farcast install` (and re-ensured by
`connect`) as `farcast-$INSTANCE` in `$REGION`, inside your own project — the
cluster pulls only from it, and `release` deletes it. Confirm the installer SA
carries `roles/artifactregistry.admin` and that `artifactregistry.googleapis.com`
+ `cloudresourcemanager.googleapis.com` are enabled (Phase 1 runbook steps 1–2);
without them `install`/`connect` will say so plainly. *(2026-12-06, ADR 0024's M3b.9, built offline, not walked: `connect` re-ensures it only on a first deploy or a resume, after its consent, and creates it there if `install` could not; a reconnect makes no Google call. On a connected instance the next consented `redeploy`, `kernel deploy` or `storage deploy` ensures it again.)*

## B2. Connect — bootstrap FatLine + provision the carrier

```bash
./bin/farcast connect "$INSTANCE" --yes
```

This mints the per-instance mTLS identity (the **CA key stays local**), ensures
the instance's registry, finds no FatLine image there yet and so compiles one
from this checkout and pushes it (`--yes` covers that confirmation too), applies
the FatLine workload via kubectl — pinned to the digest it just pushed — waits
for the load balancer's public IP, then dials the tunnel. It **blocks a few
minutes** while the LB is assigned. ✅ Expect:

```
✓ connected to "validate"
  carrier:     public mTLS NLB  34.x.x.x:8443
  identity:    farcast://validate/operator
  active:      0 streams
  allowlist:   0 hosts (deny-by-default)
  registry:    us-central1-docker.pkg.dev/<project>/farcast-validate
  image:       …/system/fatline@sha256:…        ← a digest, not a tag
  cost:        load balancer ~$18/mo + registry ~$0/mo (limit: USD 50/monthly)
```

> The allowlist is **empty by design** in 2.3 — `connect` deploys FatLine with no
> manifest, so egress denies by default; per-app allowlists arrive in 4.4. The
> tunnel and status are what 2.3 proves.

> **Rolling out a FatLine fix — `redeploy`, not `release`.** Once an instance is
> connected, `connect` skips its bootstrap, so a change to FatLine (a patched
> binary, a corrected workload template) reaches it through
> [`farcast redeploy`](../../farsight/cli/README.md):
> `./bin/farcast redeploy "$INSTANCE" --source . --yes` rebuilds the image from
> this checkout and rolls it out; without `--source` it deploys the image already
> in the instance's registry — and re-applies the workload **even when the digest
> has not moved**, which is what fixes a workload-*template* defect. `--source` is
> what *forces* the rebuild: the image tag tracks the CLI's version, not FatLine's,
> so a preflight would otherwise resolve the image already there. The carrier and
> the mTLS identity are never touched — same endpoint, same trust root, nothing new
> billable, and so no cost prompt (only a confirmation of what will change, waived
> by `--yes`). If `connect` never got as far as binding the carrier there is
> nothing to replace: re-run `connect`, which resumes the bootstrap without
> re-charging for the load balancer.

## B3. Verify the deployment independently (kubectl)

```bash
export KUBECONFIG="$FARCAST_CONFIG_HOME/instances/$INSTANCE/kubeconfig.yaml"
# (2026-11-18, ADR 0023 M2.7, built, not walked) Neither install nor connect writes kubeconfig.yaml any more. (2026-11-20, M2.9a, built, not walked: farcast migrate, which deleted one an older farcast left, is removed; only release deletes it now, with the instance's directory.) A re-walk observes with kubectl from Cloud Shell (ADR 0023 Phasing), not over a file farcast wrote; an exported KUBECONFIG naming the absent file fails rather than falling back to ~/.kube/config [inf]. (2026-11-24, ADR 0023's M2 walked: M2.7 is walked; that walk ran every kubectl observation in Cloud Shell, and its walk shell had no KUBECONFIG.)
kubectl get all -n farcast-system
kubectl get secret fatline-mtls -n farcast-system -o jsonpath='{.data}' | tr ',' '\n'
```

✅ Expect: a `fatline` Deployment (1/1 ready), a `fatline` Service of type
**LoadBalancer** with an external IP, and the `fatline-mtls` Secret carrying
**`ca.crt`, `server.crt`, `server.key`** — and crucially **no `ca.key`** (the CA
private key never leaves your machine).

Confirm the cluster runs a **digest-pinned image from the instance's own
registry** — no third-party feed, and a reference nobody can re-point:

```bash
kubectl get deploy fatline -n farcast-system -o jsonpath='{.spec.template.spec.containers[0].image}'; echo
gcloud artifacts docker images list "${REGION}-docker.pkg.dev/${PROJECT_ID}/farcast-${INSTANCE}" --project "$PROJECT_ID"
```

✅ Expect the Deployment's image to be `…/farcast-$INSTANCE/system/fatline@sha256:…`
(a digest, not a tag), and the registry listing to show that image.

Confirm the CA key is local-only:

```bash
ls -la "$FARCAST_CONFIG_HOME/instances/$INSTANCE/fatline/"   # ca.key present here (0600)…
kubectl get secret fatline-mtls -n farcast-system -o jsonpath='{.data.ca\.key}'; echo "  ← must be EMPTY"
```

## B3a. The Shrike sidecar — co-scheduled, alerting, and not the only witness

Shrike is deployed as a second container in FatLine's Pod, wired by a Unix
socket on a shared `emptyDir`. Walked live for the first time on 2026-09-09.

```bash
kubectl -n farcast-system get pods -l app.kubernetes.io/name=fatline \
  -o jsonpath='{range .items[*]}{.metadata.name}{"  "}{range .spec.containers[*]}{.name}{" "}{end}{"ready="}{.status.containerStatuses[*].ready}{"\n"}{end}'
```

✅ Expect **`2/2`** on every replica, containers `fatline` and `shrike`, zero
restarts. This is the step that answers the only question a cluster can:
whether Autopilot admits a two-container Pod with these requests.

**Check what Autopilot actually charges**, because the cost estimate is derived
from the manifest and Autopilot is free to disagree:

```bash
kubectl -n farcast-system get pods -l app.kubernetes.io/name=fatline \
  -o jsonpath='{range .items[0].spec.containers[*]}{.name}{": "}{.resources.requests}{"\n"}{end}'
```

✅ Expect the requests as written — `fatline` 100m/128Mi, `shrike` 50m/64Mi. On
the 2026-09-09 walk Autopilot took them unchanged, so the sidecar's marginal
cost is real rather than absorbed by a per-Pod floor, and `connect`'s
`FatLine and Shrike ~$11/mo` is the number that bills.

Now deploy an application that declares a host (`farcast run`, phase 4.3) and
drive a refusal through the proxy. Then read **both** containers:

```bash
kubectl -n farcast-system logs -l app.kubernetes.io/name=fatline -c shrike  --prefix --tail=50 | grep -i violation
kubectl -n farcast-system logs -l app.kubernetes.io/name=fatline -c fatline --prefix --tail=50 | grep 'egress kind='
```

✅ Expect Shrike to raise a violation **naming the application**, and — this is
the part worth checking rather than assuming — FatLine's own log to still hold
**every** decision, including the `allow` and the `close` with its byte counts.
Shrike only alerts on violations, so the two logs are not the same log: on the
2026-09-09 walk Shrike raised 3 alerts while FatLine recorded 5 events.
Attaching a monitor must never be what deletes the boundary's own record.

The status picture is on loopback inside the Pod — no Service, no tunnel route
— so reach it with a port-forward:

```bash
POD=$(kubectl -n farcast-system get pods -l app.kubernetes.io/name=fatline -o jsonpath='{.items[0].metadata.name}')
kubectl -n farcast-system port-forward "$POD" 19090:9090 &
curl -fsS http://127.0.0.1:19090/_shrike/status | jq '{declared, violations}'
```

✅ Expect `declared` to list the hosts the deployed applications declared. **Wait
for the port-forward to be ready** before curling — a one-second sleep is not
enough, and an empty answer reads exactly like a broken feature.

Finally, change the policy while it runs and confirm the monitor follows it:

```bash
kubectl -n farcast-system get configmap fatline-egress-policy -o json \
  | jq '.data["policy.json"] |= (fromjson | (.apps[] | select(.name=="hermit") | .external) |= [{"host":"api.stripe.com","reason":"reload check"}] | tojson)' \
  | kubectl apply -f -
# (2026-11-18, ADR 0023 M2.7; 2026-11-20, M2.9a, built, not walked) A kubectl apply here leaves kubectl's client-side apply on the object: a managed-fields entry and a last-applied annotation, which for a Secret holds its keys. From M2.7 until M2.9a farcast's next write warned and cleared the record, and every write then refused until farcast migrate ran again. farcast migrate is removed, and farcast neither warns nor refuses: its next forced server-side apply takes the fields it applies and leaves that entry and annotation in place [inf].
kubectl -n farcast-system logs -l app.kubernetes.io/name=fatline -c shrike --tail=20 | grep -i reload
```

✅ Expect a timestamped `INFO shrike: declared contract reloaded applications=… hosts=…`
on the **already-running** pod, with no restart, and the status endpoint serving
the new host. *(Before 2026-11-10 the line was untimestamped and read
`shrike: declared contract reloaded (…)`.)*

## B4. Verify the mTLS boundary — the "locked door"

Read back the carrier endpoint and the pinned server name, then prove the tunnel
admits only a holder of an operator cert signed by the per-instance CA.

```bash
CERTS="$FARCAST_CONFIG_HOME/instances/$INSTANCE/fatline"
# The carrier endpoint (IP:8443) straight from connect's own status JSON:
LB=$(./bin/farcast connect "$INSTANCE" --status --output json | sed -n 's/.*"endpoint":"\([^"]*\)".*/\1/p')
NAME="$INSTANCE.fatline.farcast"
echo "LB=$LB  server-name=$NAME"

# POSITIVE — the operator's own client, which is what actually holds the
# identity. (Do NOT use curl for this half on macOS: the system curl is built
# against LibreSSL, which cannot load FatLine's ed25519 client certificate and
# fails with "unsupported algorithm" — a client limitation that looks alarmingly
# like a server problem. A curl linked against OpenSSL 3 works if you have one.)
# (2026-11-11: ADR 0020 moves the instance PKI to ECDSA P-256. Once that is
# implemented, LibreSSL curl is expected to load the leaf; the next walk confirms it.) (2026-11-24: still unconfirmed. ADR 0020 was built 2026-11-13, and no walk since has run curl against FatLine.)
./bin/farcast connect "$INSTANCE" --status

# NEGATIVE — no client certificate → dropped at the handshake:
curl -sS --cacert "$CERTS/ca.crt" \
  --connect-to "$NAME:8443:$LB" "https://$NAME:8443/_fatline/status"; echo "  ← expect a TLS error"
```

✅ Expect: the **positive** call reports `connected` against the carrier; the
**negative** call fails at the TLS layer (`sslv3 alert handshake failure` — the
server demanding a certificate the caller cannot produce). That asymmetry is the
whole boundary: an unauthenticated peer holding the public IP gets nothing.

## B5. Reconnect & scripted status

```bash
./bin/farcast connect "$INSTANCE" --status                 # re-dials the stored carrier; no re-deploy, no cost prompt
./bin/farcast connect "$INSTANCE" --status --output json   # one JSON object for automation
```

✅ Expect: both report `connected: true` against the same endpoint, and `--status`
neither re-deploys nor re-prompts for cost (idempotent reconnect).

## B6. Teardown — delete the load balancer (cost!)

`release` destroys the whole cluster, which deletes the FatLine Service and its
load balancer:

```bash
./bin/farcast release "$INSTANCE" --yes
```

`release` returns once GCP has **accepted** the deletion — the cluster keeps
showing `STOPPING` for a few more minutes while it (and the LB's forwarding rule)
are actually removed. Then **confirm no billable forwarding rule lingers** (re-run
until both checks come back empty):

```bash
gcloud compute forwarding-rules list --project "$PROJECT_ID"   # expect: none from this instance
gcloud container clusters list --project "$PROJECT_ID"          # STOPPING at first, then gone
gcloud artifacts repositories list --project "$PROJECT_ID"      # 'farcast-validate' gone
```

✅ Expect: no cluster, no forwarding rules, no registry → nothing of this instance
left billing.

---

## Troubleshooting

| Symptom | Cause & fix |
|---|---|
| `release` fails `CLUSTER_ALREADY_HAS_OPERATION` | Normal, not a fault: Autopilot runs `RESIZE_CLUSTER` for several minutes after a deploy, and GKE refuses a delete while any operation is in flight. `release` keeps the local record and says to re-run — wait for `gcloud container operations list --filter="status!=DONE"` to come back empty (this took ~9 min in the live run), then re-run `release`. |
| `install` fails `code = Internal` from `container.googleapis.com` | A transient Google 5xx during credential validation. Nothing is created (validation precedes every write), so simply re-run. FarCast does not yet retry these automatically. |
| `kubectl not found on PATH` | Install `kubectl` + `gke-gcloud-auth-plugin` (B0). The CLI shells to kubectl by design ([ADR 0006](../adr/0006-connect-bootstrap-kubectl.md)). *(2026-11-18: gone since ADR 0023 M2.7, built, not walked: farcast starts no kubectl.)* *(2026-11-24, ADR 0023's M2 walked: a release farcast installed, ran and released an instance from a walk shell with no `kubectl` on its `PATH`.)* |
| `connect` prompts for cost / refuses non-interactively | The LB is billable. Pass `--yes` (required when not a TTY or in `--output json`). |
| Deployment stuck `ImagePullBackOff` | The node SA can't pull from the instance registry. `connect` grants `roles/artifactregistry.reader` on that one repository automatically, so this means the grant did not happen: check the installer SA has `roles/artifactregistry.admin` (Phase 1 step 2) and re-run `connect` — the ensure is idempotent. Inspect with `gcloud artifacts repositories get-iam-policy "farcast-$INSTANCE" --location "$REGION" --project "$PROJECT_ID"`. *(2026-12-06, ADR 0024's M3b.9, built offline, not walked: re-running `connect` ensures, and so grants again, only while the carrier is not yet recorded, as a resume, after its question or `--yes`; on a connected instance it is a reconnect, which makes no ensure, so run `redeploy` instead, whose ensure applies the grant again after its consent.)* |
| `connect` says the image is not in the registry and there is no checkout | It builds FatLine from a farcast checkout; run it from one, or pass `--source <dir>`. Non-interactively it also needs `--yes` to build. |
| `ensure the image registry … permission denied` | The stored installer credential predates [ADR 0007](../adr/0007-instance-owned-image-registry.md). Add `roles/artifactregistry.admin` (Phase 1 step 2). A *reconnect* only warns and continues; a first connect needs it. *(2026-12-06, ADR 0024's M3b.9, built offline, not walked: a reconnect no longer ensures, so it neither warns nor needs the role. A first connect, a resume, `redeploy`, `kernel deploy` and `storage deploy` ensure after their consent, and each stops on this error before its first push, as `toolchain` does before its first mirror.)* |
| `FatLine rollout` times out | `kubectl get pods -n farcast-system` then `kubectl describe`/`logs`. Usually the image (above) or Autopilot scheduling (give it a minute). Once you have a fix, roll it out with `./bin/farcast redeploy "$INSTANCE" --source . --yes` (see B2) — `--source` forces the rebuild, and the workload is re-applied even if the digest has not moved. A `redeploy` whose own rollout fails leaves the **previous** image serving (one replica, default strategy); it says which image that is and does not record the new digest, so local state still names what is actually serving. If the first `connect` never bound the carrier there is no deployment to replace yet: re-run `connect`. |
| Load balancer IP never assigned | LB quota/region capacity; `kubectl describe svc fatline -n farcast-system` for events. Re-run `connect` — it is idempotent (won't re-prompt cost once `fatline_deployed` is recorded). |
| Positive curl in B4 fails TLS | Wrong server name (must be `$INSTANCE.fatline.farcast`) or you skipped `--connect-to`. The cert's SAN is the synthetic name, pinned independently of the IP. |
| Interrupted `connect` after the LB was created | The LB is recorded (`fatline_deployed: true`) before the IP wait, so re-running `connect` resumes without re-charging — and `release` always cleans it up. |

## Success criteria

**Part A (local, free):**
- [ ] `./check.sh` passes (both modules, lint included); three binaries build.
- [ ] Shrike status shows the undeclared host as a `warning` with `count: 3`, the cleartext attempt as `info`, and the declared host under `allowed`.
- [ ] `connect`'s no-cloud surface returns the right exit codes.

**Part B (end-to-end, billable):**
- [ ] `farcast install` creates the instance's registry (`farcast-<instance>`) and `connect` finds no image, builds one from the checkout with no container engine, and pushes it there.
- [ ] The deployed Deployment image is a **digest** in the instance's own registry — no `ghcr.io`, no third-party feed.
- [ ] `farcast connect` reports `connected` with a public NLB endpoint.
- [ ] kubectl shows the FatLine Deployment/Service/Secret; the Secret has **no `ca.key`**; `ca.key` exists only locally at `0600`.
- [ ] mTLS boundary: the operator cert gets status JSON; no-cert is rejected at the handshake.
- [ ] `connect --status` reconnects idempotently (no re-deploy, no cost prompt).
- [ ] Every FatLine Pod is **2/2** — Autopilot admits the two-container Pod and takes the declared requests unchanged.
- [ ] A refusal reaches Shrike's alert stream **naming the application**, and FatLine's own log still records every decision beside it.
- [ ] Shrike's picture lists the declared hosts, and follows a policy change without a restart.
- [ ] `release` removes the cluster and the registry, leaving **no forwarding rule** (no lingering LB charge).

If Part A passes you've validated the security boundary itself; if Part B passes
the operator can reach a real instance through it — the Phase 2 deliverable.
