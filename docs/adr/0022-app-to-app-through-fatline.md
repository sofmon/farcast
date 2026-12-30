# ADR 0022 — Application-to-Application Traffic Goes Through FatLine

**Status:** Accepted (2026-12-25) by the operator, as amended that day, so that phase A can be built. Proposed 2026-11-11. Phase B is not to be built yet. **One part is still a proposal:** that `run --yes` does not cover a new call from a public application (decision 1), because it narrows an earlier answer of the operator. **Built so far, offline and not walked,** by the steps of [the phase A plan](../design/app-to-app-phase-a-design.md) (A1 to A3 on 2026-12-25): A1, which is decision 6, the limits on the egress listener in decision 10, and the start on an unreadable policy in decision 5; A2, the `calls` list of decision 1 in the parser, which `run` refuses until calls work; and A3, decision 4's one leaf for both directions. *(2026-12-26:)* A4, decision 5's policy document; A5, the way of a call through FatLine, which is decisions 3, 5 and 10 and the checks of decision 4, with the contract for callers in [`fatline/docs/call.md`](../../fatline/docs/call.md); and A6, decision 8 but for `call_not_accepted`, which is phase B's. No application can call another yet. *(2026-12-27, [the install's terminal walk](../runbooks/install-wizard-terminal-walk.md): of these, decision 6's check at FatLine's start passed on a real cluster. Nothing else was walked.)*

**Date:** 2026-11-11, amended and accepted 2026-12-25

**What changed on 2026-12-25.** All ten decisions stand. The code and four later ADRs moved under them, so parts of seven were rewritten. Every change is marked with that date. Where old text was replaced and not only added to, the mark says *rewritten* or the table names it. [inf] marks this ADR's own conclusion, which nobody has tested. The full list of mismatches, the steps of phase A and the questions for the operator are in [the phase A plan](../design/app-to-app-phase-a-design.md).

| Decision | What is different | Why |
|---|---|---|
| 1 | The calls are part of `run`'s plan, and `--confirm` holds to them. A new call from a public application is asked about by itself | `--plan` and `--confirm` did not exist (ADR 0023), nor did public applications (ADR 0026) |
| 4 | An application cannot be public and called at once, for now. The listener knows what kind of caller it has | The public door speaks plain HTTP to the same port (ADR 0026) |
| 5 | No reader for version 1. FatLine no longer dies on a policy it cannot read. The answer *yes* comes after the dial. A call ends when its declaration does | No instance exists. The version check had nothing to read. Callers keep their connections |
| 6 | FatLine knows the internal ranges itself | Google's default range for Services looks like a public one |
| 7 | How "admit nobody" is written, and what stands beside it | A finding of 2026-11-18 against a real API server, and ADR 0026 |
| 8 | Two more reasons, and what the log shows | Nothing said what happens when a called application stays silent |
| 10 | Limits on the egress listener itself, first numbers, and a speed limit from the start. TechnoCore resizes nothing beside a public application | The first caller will be a public website |

**Why now.** On 2026-12-25 the operator decided that farcast.one opens as two applications of one `farcast` file: a public website, and a private one that keeps its conversations. The website must call the other. So phase A comes before that site opens.

**Relates to:**
- **Extends** [ADR 0005](0005-fatline-data-plane-ingress.md)'s deny-by-default boundary from traffic that enters or leaves an instance to traffic between the applications inside it.
- **Uses**:
  - [ADR 0013](0013-per-application-egress-identity.md)'s per-application credential, which says who is calling;
  - [ADR 0018](0018-thin-device-storage.md)'s per-application leaf, which says who is answering;
  - [ADR 0015](0015-what-the-boundary-can-measure.md)'s account of what a proxy that does not read its traffic can measure.
- **Constrained by:**
  - [ADR 0016](0016-adaptive-resources.md) decision 2: the kernel never resizes FatLine;
  - [ADR 0009](0009-technocore-kernel-and-cost-metering.md): FatLine is last-to-die;
  - [ADR 0019](0019-what-the-cluster-tells-its-provider.md): what the provider's audit log keeps, and for how long.
- **Meets** [ADR 0021](0021-farsight-native-client.md) decision 5, whose tile-ingress ADR also routes FatLine to an application's port. Decisions 4 and 7 below are the parts of this ADR that ADR inherits.
- **Meets** *(2026-12-25)* [ADR 0026](0026-publishing-an-application.md), which lets visitors reach an application through Concourse and not through FatLine. The two share one port of the application (decision 4) and its incoming rules (decision 7).
- **Uses** [ADR 0020](0020-instance-pki-ecdsa-p256.md)'s leaves. *(2026-12-25: since 2026-11-13 every key of the instance PKI is ECDSA P-256. An application's leaf gets a new shape here, so that ADR's conformance vectors gain one.)*
- **Follows** *(2026-12-25)* [ADR 0023](0023-one-download-farcast.md) and [ADR 0024](0024-paste-the-certificate.md) in how `run` asks: a plan, a digest, and the writer only after the yes.

---

## Context

On 2026-11-11 FarSight's app-first world map was being prototyped. Every application is a placed panel, and the connections between applications, and to the outside, are drawn graded by evidence: observed by FatLine, declared, or denied. Drawing an edge between two applications showed that **such an edge cannot exist today.** The operator decided on the spot that application-to-application traffic goes through FatLine, so that every connection between applications is declared, denied by default, counted, and drawable.

Reading the code to ground that decision turned up three things.

**1. The comment and the behaviour disagree.** Planck gives every application one NetworkPolicy ([`planck/translate/workload.go:274`](../../planck/translate/workload.go)). Its ingress rule admits `from: - podSelector: {}`, which is every pod in the same namespace. The comment above it says *"Apps in one manifest are one system and may talk."* The egress rules of the same policy allow DNS, FatLine's egress port (3128) and, when storage is wired, the keyholder. Nothing else. *(2026-12-25: and AllThing's port, for an application that is given AI. None is before Phase 6.3, [ADR 0025](0025-allthing-depths-and-scheduled-windows.md).)* Kubernetes admits a pod-to-pod connection only when the source's egress **and** the destination's ingress both allow it. So a direct call from one application to another is dropped by the **caller's** egress policy before the callee's ingress rule is ever consulted. Apps in one manifest may not talk, whatever the comment says.

**2. The ingress rule therefore admits nothing FarCast renders, and it admits everything FarCast does not.** Every pod FarCast places in an application namespace carries that egress policy. Builds and fetches run in `farcast-system` ([`planck/build/build.go`](../../planck/build/build.go)). So the rule's only effect is on a pod someone else puts in the namespace: a `kubectl run` by hand, or a workload a later change forgets to police. Such a pod reaches every application in the namespace. A rule that only works for pods FarCast did not create is not doing the job its comment describes.

**3. FatLine's egress path can already dial inside the cluster. Its destinations' own ingress policies are what stop it, and this decision would remove one of them.** FatLine dials whatever the cluster resolver returns for an allowed host ([`fatline/internal/proxy/proxy.go`](../../fatline/internal/proxy/proxy.go); *closed by step A1, 2026-12-25*). The manifest parser accepts any syntactically valid hostname, including a single label (`datasphered`) and a cluster name (`api.shop.svc.cluster.local`), and the resolver's search path completes a single label into `farcast-system`. Today an application's ingress admits its own namespace only, so FatLine, in `farcast-system`, is dropped at the destination. The README already names the general hazard as the "DNS-rebinding split" ([`fatline/README.md`](../../fatline/README.md), until step A1): FatLine allowlists a name and dials an address. Decision 7 below makes every called application admit FatLine. Without decision 6, any declared `external` host that resolves to a callee would reach it through the egress path, uncounted as a call and without the callee's consent. Closing that is part of this decision, not a follow-up.

### What already exists to build on

- **The caller's identity at FatLine.** Each application presents its own 256-bit credential in `FARCAST_FATLINE_PROXY`, and FatLine names it on every decision ([ADR 0013](0013-per-application-egress-identity.md) decisions 1, 6 and 7).
- **The callee's identity end to end.** `farcast run` already mints a per-application leaf, `farcast://<instance>/app/<namespace>/<name>`, from the operator-held CA, and delivers it in the application's own Secret ([ADR 0018](0018-thin-device-storage.md) decisions 1 and 6; `identity.IssueAppClient`). Today it is a client leaf, and only when storage is wired. *(Since step A3, 2026-12-25, it is a leaf for both directions, `identity.IssueApp`; still only when storage is wired.)*
- **One port per application.** Planck assumes every application serves on `DefaultPort` (8080) and publishes a ClusterIP Service on it ([`DefaultPort`, `planck/translate/translate.go`](../../planck/translate/translate.go)). The manifest names no port and does not need to.
- **A proxy that copies and does not read.** The CONNECT path tunnels opaquely, peeks the ClientHello for SNI, and emits one event per decision with byte counts and connection timings ([ADR 0015](0015-what-the-boundary-can-measure.md)).
- **A monitor that keys by application.** Shrike's tables are per application, and a separate table already exists for traffic that is not egress, the tunnel streams, split off by `Proto` ([ADR 0015](0015-what-the-boundary-can-measure.md) decision 7).

---

## Decisions

**1. A call is declared by the caller, in its manifest, by application name and reason.** A new per-app list, `calls`, sits beside `external`:

```yaml
name: shop
apps:
  - name: web
    containerfile: ./web/Containerfile
    calls:
      - app: api
        reason: Renders pages from the order API
  - name: api
    containerfile: ./api/Containerfile
    external:
      - host: api.stripe.com
        reason: Payment processing
```

It declares *what*: which application, and why. It names no port, protocol, path or address, for the same reasons `external` does not, and an application has one port anyway. The operator reviews `calls` in the same `farcast run` review as `external`. The parser refuses:
- a call to an application the manifest does not declare;
- a call from an application to itself;
- a duplicate entry;
- an empty reason.

*2026-12-25:*
- **The calls are a fact of the plan.** `run`'s deploy plan names each call with its reason, and `--confirm` does the run only if the repository still declares the same ones ([ADR 0023](0023-one-download-farcast.md) M2.6). A line in the review alone would not reach an operator who confirms by digest.
- Two applications may call each other, if both declare it.
- A reason must print, and a YAML tag in the place of the list is refused, as for `external` since 2026-11-14.
- **A new call from a public application is named by itself.** It opens one more application to what strangers send. `run` says so in those words, and `--yes` does not cover it: it takes a terminal's yes or `--confirm`. `run` sees that a call is new by comparing with the policy document it reads anyway. The other way round belongs to ADR 0026: the question of `publish add` should name every application that the one being opened calls. *This narrows ADR 0026 (Choices, 5), by which `run --yes` may update a published application. It is a proposal, and one of the questions to the operator.*
- **Until `run` enforces calls, it refuses a manifest that declares any.** So no step of phase A accepts a declaration that does nothing.

The caller declares rather than the callee because the caller's code is what reaches out, which keeps the rule symmetric with `external`. Within one deployment that is enough: one author wrote both sides, and the operator approved both in the same review.

**2. A call across deployments is allowed only when both sides declare it. Until phase B ships, it is refused.** Deployments are tenants of one instance. That was the existing comment's word, and it is right. A callee's author may have written an internal interface on the assumption that only their own deployment could reach it. One-sided consent would expose that interface without them knowing. So a cross-deployment call needs:
- the caller's `calls` entry, with `deployment:` naming the callee's deployment as deployed (its namespace);
- the callee's `accepts` entry, naming the caller as `deployment` and `app`, with a reason.

Each side lives in its own deployment's record in the policy document (decision 5). Each `run` replaces only its own deployment's record, as it does today ([`farsight/cli/internal/cli/runpolicy.go`](../../farsight/cli/internal/cli/runpolicy.go)). So either author withdraws by redeploying without the declaration, and FatLine allows the call only while both records say so. A call declared by one side alone is *pending*. It is refused and counted, and it does not alert.

*2026-12-25, open for phase B:* a namespace names a place and not a repository. ADR 0026 decision 3 gave every application's Pod an origin label for that reason. An `accepts` entry should probably name the caller's repository too, or other code deployed later under the same namespace would inherit the consent [inf].

Forbidding cross-deployment calls outright was rejected (Alternatives). The parser refuses `deployment:` and `accepts` until phase B, so a manifest cannot declare something the platform would silently not do.

**3. A call is a CONNECT to FatLine that names the callee as an application, never as an address.** The caller uses the proxy it already has: the same `FARCAST_FATLINE_PROXY`, the same credential, the same port. It asks for `CONNECT <app>.<namespace>.app.farcast:443`.
- **The name.** `.app.farcast` is a synthetic suffix, verified against the instance CA and never resolved, in the family of `<instance>.fatline.farcast` and `<instance>.datasphered.farcast` ([`fatline/identity`](../../fatline/identity/identity.go)). FatLine parses exactly two DNS labels before it and treats anything else as unknown.
- **Where FatLine dials.** FatLine identifies the caller first (ADR 0013 decision 6). Then it looks the callee up in the policy document and dials the Service address `farcast run` wrote there (decision 5), `<app>.<namespace>.svc.cluster.local.:8080`. It does not dial anything the caller supplied.
- **The CONNECT port.** It is recorded and selects nothing.
- **The namespace in the name.** Planck renders the application's own namespace into its ConfigMap, so code builds the callee's name without hardcoding a namespace that `farcast run --namespace` may change. The SDK builds the name from the callee's application name. *(2026-12-25: the variable is `FARCAST_APP_NAMESPACE`. No variable carries the namespace today.)*

The listener is shared because a second one would mean a second proxy variable in every application and a second port in every caller's egress policy, and the isolation it would buy is bought by decision 10 instead.

**4. FatLine copies; it never terminates. The caller and the callee run mutual TLS end to end under instance-CA leaves.**
- **Leaves.** The per-application leaf is minted for **every** application on every `run`, whether or not storage is wired. It gains the `serverAuth` usage and a DNS SAN `<app>.<namespace>.app.farcast` beside its existing URI SAN. The keyholder decides from the URI alone, so adding the server half changes nothing it admits. *(2026-12-25: still so, [`datasphere/keyholder/tls.go`](../../datasphere/keyholder/tls.go).)*
- **How an application gets it** *(2026-12-25)*. Storage and AI each have variables of their own for this leaf today, and only when they are wired. Every application now gets it as `FARCAST_APP_CERT`, `FARCAST_APP_KEY` and `FARCAST_INSTANCE_CA`. The older names stay, with the same leaf in them.
- **The callee** serves TLS on its one port with that leaf. It requires a client leaf from the instance CA with an `app` URI, and it learns the caller's identity from the leaf. *(2026-12-25: that is the rule of phase A and not a limit for good. The tile-ingress ADR may add a second kind of caller to this same listener, see below. There is one listener, on one port, for every kind.)* That identity is independent of FatLine. FatLine is the component on hostile bytes, and it holds no application's key, so it cannot forge a caller.
- **The caller** trusts only the instance CA for `.app.farcast` names, pins the callee's URI, and presents its own leaf.
- **The SDK** supplies both halves. An application that does not use the SDK reads the same variables any TLS server or client would.
- **An application that cannot serve TLS cannot be called.** It can still call.
- **Who is calling is a kind and a name, not a text** *(2026-12-25)*. The SDK's listener tells the application: an *application*, with its namespace and its name. It refuses every other kind of leaf in phase A: the operator's, a keeper's, a device's. When the tile-ingress ADR lets the operator's own page in, that becomes a second kind, and code that asked for an application never takes it for one.
- **The listener admits callers of its own namespace only, until phase B** *(2026-12-25)*. FatLine refuses the others already. This second check holds even if FatLine is taken over, because FatLine holds no application's key.
- **An application cannot be public and called at once, in phase A** *(2026-12-25)*. The app's door of [ADR 0026](0026-publishing-an-application.md) decision 5 passes a visitor's request to port 8080 in plain HTTP. A callee speaks only TLS there. `run` refuses a manifest that calls an application the operator has published, and says why. ADR 0026's `publish add` has to refuse the reverse, an application that is already called. A mistake here opens nothing: the door gets no answer it can use, or FatLine cuts the call as `callee_not_tls` [inf]. Lifting the rule means a FarCast container in the callee's Pod that opens calls, and ADR 0026 asks that it be one piece of work with its door. farcast.one does not need it: its public application only calls, and its called application is not public. The same will hold for an application that FarSight shows, if the tile-ingress ADR reaches it over TLS on this port.
- **What FatLine checks on this path, all stricter than on egress.** It never degrades to authority-only matching here:
  - The first record from the caller must be a ClientHello whose SNI equals the requested name. A missing SNI or a non-TLS first record is refused as `cleartext_not_allowed` or `sni_mismatch`.
  - The first record back from the callee must be a TLS handshake or alert record. Anything else is torn down as a `Fail` with `callee_not_tls`, so a callee's cleartext answer never gets past FatLine to the caller.

  This is a check on framing and an extra layer of protection, not a cryptographic guarantee. The guarantee is that both ends verify each other.

Terminating at FatLine, to read requests or to inject a caller header, is refused for the reason [ADR 0015](0015-what-the-boundary-can-measure.md) decision 1 refused it for egress: it would make the component on attacker-controlled bytes a man-in-the-middle on the operator's own traffic.

**5. Deny by default at FatLine, against a policy document that carries the graph.** The policy document becomes version 2.
- **What each application's record gains:**
  - its `calls`, as namespace, app and reason;
  - its `accepts`, from phase B;
  - its Service address, if anything may call it.
- **Version safety.** *2026-12-25: rewritten. Until then this ADR kept version 1 readable, and asked FatLine to report its version, over a way that does not exist.*
  - **Version 2 replaces version 1.** No FarCast instance runs anywhere, so there is no older document to read.
  - **A FatLine that meets a policy it cannot read starts closed, with the tunnel up.** Until step A1 (built 2026-12-25) it exited at start ([`fatline/cmd/fatline/main.go`](../../fatline/cmd/fatline/main.go)), and took the operator's way in with it. It keeps looking at the file and says each time that it cannot read it. A running one keeps its previous policy, as today. This is worth having without calls.
  - **FatLine's Deployment says which version it reads,** in an annotation that [`fatline/deploy`](../../fatline/deploy/deploy.go) writes. `run` reads it before it writes the policy, and tells the operator to `farcast redeploy` when it is too old. This matters from the day an instance stays, which may be farcast.one.
- **Order of checks for a call:**
  1. identify the caller (`unknown_app`);
  2. look up the callee;
  3. check the caller's `calls` (`call_not_declared`);
  4. across deployments, check the callee's `accepts` (`call_not_accepted`);
  5. *(2026-12-25)* take a place under the caps (`capacity`, decision 10);
  6. dial;
  7. *(2026-12-25)* only then answer `200`, and check the first records (decision 4).
- **Dial before the yes** *(2026-12-25)*. On the egress path FatLine answers `200` and then dials ([`fatline/internal/proxy/proxy.go`](../../fatline/internal/proxy/proxy.go)), so a stopped destination looks like a cut line. For a call the caller must be able to tell the two apart: 403 is *you may not*, 503 is *too many at once*, 502 is *it is not there*. A website can then say that its conversations are away for a moment.
- **The caller's view.** A caller gets the same 403 and body for a callee that does not exist and for one it may not call. Otherwise a caller could list another tenant's applications by probing names. The event keeps the two cases apart for the operator.
- **A call ends when its declaration does** *(2026-12-25)*. Callers keep a connection and use it for many requests, so an old one could outlive the declaration it was opened under. When FatLine reads a new policy, it closes every open call that the new one does not allow. It goes by the names of the two applications and not by the credential, so an ordinary `run` cuts nothing here.
- **What the document holds.** Names and reasons, no secret. It stays a ConfigMap, for ADR 0013 decision 3's reason.

**6. The egress path stops reaching inside the cluster.** For an `external` host, FatLine:
1. resolves the name as an absolute name, so the search path never applies;
2. refuses, as `Deny` with `internal_address`, any answer that is:
   - not globally routable;
   - private (RFC 1918, unique-local IPv6, carrier-grade NAT space);
   - loopback or link-local, which includes the metadata server;
   - inside the cluster's own pod and Service ranges;
3. dials the address it checked, not the name.

*2026-12-25: FatLine knows those ranges itself, and is not given them at deploy.*
- **The Service range is the trap.** On an Autopilot cluster Google gives Services addresses from `34.118.224.0/20` unless told otherwise (Sources). It is not one of the private ranges, and FarCast asks for no range of its own. A check for private addresses alone would let every Service of the instance through.
- **So the range is written into FatLine,** beside the special-purpose ranges. Google keeps it for private use and publishes no route to it on the internet, so no real external host is lost.
- **FatLine checks that at start.** Kubernetes tells every Pod the address of its API's Service, which lies in the Service range. If FatLine's list does not cover that address, it refuses every external host with `internal_address`, and its log says why. *(2026-12-27, [the install's terminal walk](../runbooks/install-wizard-terminal-walk.md): on a new Autopilot cluster in `us-central1` FatLine's list covered it. No call and no application was tried.)*
- Giving FatLine the ranges at deploy would mean another read at Google in `connect`, `redeploy` and `install`, and one more fact in each of their plans. It is the way back if a cluster is ever made with ranges of its own, or on a second provider.
- **One internal answer refuses the name,** also when others of its answers are public.

The dial by address is the DNS-rebinding mitigation that [`fatline/README.md`](../../fatline/README.md) recommended until step A1 built it. Its interaction with the deferred Cloud-NAT question in [ADR 0004](0004-private-control-plane.md) does not arise here: the check is on the destination, whatever carries the packet. The build Job already excludes the private and link-local ranges with a NetworkPolicy ([`planck/README.md:322`](../../planck/README.md)), though not Google's range for Services. FatLine cannot, because it must reach callees and the keyholder, so it checks in code.

The parser also refuses `external` hosts with a single label or under `.local`, `.internal` or `.farcast`. That is a usability guard that tells an author early. The check in FatLine is the one that matters, because a public name can resolve anywhere.

**7. Planck's NetworkPolicy: a called application admits FatLine on its one port, and nothing else. An application nobody calls admits nothing.**
- **Callee ingress.** A callee's ingress rule becomes `from:` the `farcast-system` namespace and the `app.kubernetes.io/name: fatline` pods, TCP on `DefaultPort`. An application is a callee when another application in its manifest calls it, or, from phase B, when it `accepts` a caller. Whether to render the rule therefore depends only on the deployment's own manifest. No other deployment's `run` ever re-renders it.
- **No callers.** An application with no callers keeps `policyTypes: [Ingress, Egress]` with no ingress rules, which Kubernetes reads as deny all. *(2026-12-25: written by leaving `ingress` out. An empty list means the same and moved the object's generation at every apply, on a real API server on 2026-11-18.)*
- **Public applications** *(2026-12-25)*. The policy that admits the visitors' entrance to the app's door is a separate object (`RenderEntrancePolicy` in [`planck/translate/door.go`](../../planck/translate/door.go)), and this decision leaves it alone. Two policies on one Pod add up. Removing the same-namespace rule closes a gap ADR 0026 decision 3 names: until then, a Pod in the namespace that farcast did not write could reach the app's door past the entrance.
- **The same-namespace rule is removed, not justified.** It admits nothing FarCast renders (Context, point 2). It admits whatever FarCast does not render. Kept, it would also be the bypass the day anyone widens a caller's egress.
- **Caller egress is unchanged.** Callers already reach FatLine on 3128.
- **What the network enforces, and what FatLine enforces.** The NetworkPolicy cannot tell which caller FatLine is acting for, and it does not try. "Which callers" is FatLine's check. "Only FatLine, and only to an application someone is allowed to call" is the network's. That is the same split ADR 0013 decision 4 made: the network decides whether traffic passes FatLine at all, and FatLine decides what it may do.
- **The policy body names no caller.** Planck's NetworkPolicy bodies go to the provider's Admin Activity log in full for 400 days ([ADR 0019](0019-what-the-cluster-tells-its-provider.md)). The graph itself stays in the policy ConfigMap, whose writes that log records at Metadata level. The policy body does reveal one bit per application: whether anything may call it (*What the provider still sees*). *(2026-11-24, ADR 0023's M2 walked: on GKE 1.36.4 no NetworkPolicy of FarCast's had an Admin Activity entry: farcast's server-side applies, sent as YAML, left none there, but on ConfigMaps and Secrets, at the metadata level ([ADR 0019](0019-what-the-cluster-tells-its-provider.md)'s Verification).)*
- **Probes.** Planck renders no probes, so there is no kubelet traffic to admit. *(2026-12-25: a published application has one since ADR 0026's P1. The app's door runs it inside the Pod, so it still needs no rule.)* If TechnoCore ever adds probes, the node-sourced rule the keyholder needs ([`datasphere/deploy`](../../datasphere/deploy/deploy.go)) is the precedent, and that is that change's work.
- **The comment** at [`workload.go:290-292`](../../planck/translate/workload.go) is replaced by one that says the above (*Sentences this ADR corrects*).

**8. Shrike counts each edge, caller → callee, in its own table.**
- **The event.** A call is an event with `Proto` `call`. It names the caller (from the credential), the callee (from the policy), and the name the caller asked for. An unknown name is cut to 64 bytes, as an unknown route is.
- **The table.** Shrike keeps calls apart from egress and tunnel streams, the way it already separates streams ([ADR 0015](0015-what-the-boundary-can-measure.md) decision 7), in a `Calls` table keyed by `(caller namespace/app, callee namespace/app)`. Each row has:
  - connections allowed and closed;
  - bytes each way;
  - the distributions of dial time and connection duration;
  - refusals by reason;
  - failures by reason: `dial_failed`, `callee_not_tls`, `capacity`, and *(2026-12-25)* `callee_silent`, for a callee that takes the connection and sends nothing for 10 seconds;
  - *(2026-12-26)* a call that FatLine itself ends is a `Close` with a reason: `not_begun`, `idle` or `policy_changed`. Shrike counts it as closed, and the reason is in FatLine's log;
  - first and last seen;
  - the `declared` cross-check against Shrike's own copy of the policy.

  Names that match no application fold into one `(unknown app)` row per caller. The text is the caller's, and kept per name it would let one application grow the picture without bound.
- **Alerts.**
  - `call_not_declared` is a violation and alerts per caller, reason and callee, as `not_in_allowlist` does.
  - `call_not_accepted` is a pending edge (decision 2). It is counted at info level and raises nothing.
  - `internal_address` on the egress path alerts. The operator approved a name, and it now points inside the instance.
  - A `Fail` never alerts. A callee that is down, or stopped by the cost guard, is an outage, not a violation.
- **What the log shows** *(2026-12-25)*. FatLine also writes each decision to its own output (`SlogSink` in [`fatline/event/event.go`](../../fatline/event/event.go)). For a call, that line holds the caller's and the callee's name (*What the provider still sees*).
- **Who reads it.** The table is served where the rest of the picture is: `127.0.0.1` inside the Pod, read over the operator's `shrike` route (ADR 0015 decision 4). `farcast usage` gains the edges.

**9. The map draws what the boundary saw, and says how much of it that is.** FarSight builds edges from two sources:
- the declared graph, from the policy document the operator's machine writes;
- the observed graph, from Shrike's `Calls` table.

Each edge is in one of four grades:
- **observed**: FatLine carried a connection;
- **declared**: in the policy, not seen;
- **denied**: attempted and refused;
- **pending**: across deployments, declared by one side.

External edges come from the existing per-application `Allowed` and `Denied` tables, graded the same way. *Declared but not observed* must never be drawn as *unused*. Each FatLine replica keeps its own picture in memory since it started, and a read lands on one replica ([`shrike/README.md:256`](../../shrike/README.md)), so an edge the other replica carried is invisible from this one. The map names the replica it read and says the counts are that replica's share, as `farcast usage` already does.

*2026-12-25: phase A does not touch the map.* `farcast world` gets no new field, and the Mac app goes on refusing a line between two applications in a live world ([its README](../../farsight/client/apple/README.md)). Until the map draws them, `farcast usage` shows the calls.

**10. Calls must not starve the tunnel.** FatLine is now on the path of every application conversation, and it is also the operator's only way in. It is fixed at 100m/128Mi per replica. The kernel never resizes it (ADR 0016 decision 2), and a cost shutdown never stops it (ADR 0009). So:
- **Caps.** The call path gets its own concurrency caps, per caller and in total. They are separate from egress, and the tunnel listener is never subject to them. A call refused at a cap is a `Fail` with `capacity`, never a `Deny`.
- **The first caller will be a public website** *(2026-12-25)*. On farcast.one, the application that calls is the one strangers talk to. If it is taken over, it sits one line away from the operator's way in. So three things are built with the call path and do not wait for the walk:
  - **Limits on the egress listener itself.** Calls arrive there, and it had none until step A1: no time limit for a request's first line, no limit on idle or waiting connections. The tunnel's listener got its own on 2026-12-23, and this one on 2026-12-25 ([`fatline/limits.go`](../../fatline/limits.go)).
  - **First numbers for the caps**, for each replica, all guesses: 64 open calls for each caller, 256 in all, 5 seconds to reach a callee, 10 seconds for each side's first record. A call that is silent for 5 minutes is closed. That number is part of the contract with callers, and the SDK's client gives up an unused connection after 4, so the two never meet over a request. 256 calls should need less than 20 MiB of FatLine's 128 [inf]. A test measures it, as one did for the tunnel. *(2026-12-26: 16 to 19 MiB on the dev Mac, with both ends of every call in the same process.)*
  - **A speed limit for each caller,** 10 MiB a second for each replica, also a guess.
- **What the limits do not bound.** They bound connections, memory and bytes. A caller that opens and closes connections as fast as it can still costs processor time, and so does one whose calls are all refused. The walk measures how much the tunnel feels. The lever beyond them is the separate east-west deployment in *Alternatives*.
- **Strangers must not choose what a called application costs** *(2026-12-25, found by the session that builds ADR 0026)*. TechnoCore never resizes a public application, because its Pod has two containers ([`technocore/kernel/adapt.go:108`](../../technocore/kernel/adapt.go)). A private application that it calls has one, so with `--adapt` on, visitors could make it grow, up to the cost limit. So **TechnoCore resizes no application in a namespace that has a public one,** and none anywhere while it cannot read the route record. In phase A a call never leaves its namespace, so this covers every application behind a public one, also at the second step. The kernel already reads the route record and needs no new right. `--adapt` is off unless the operator turns it on.
- **Sizing stays the operator's.** `farcast usage` shows call bytes against FatLine's fixed requests. Resizing FatLine stays the operator's act, through `redeploy`, for ADR 0016's reason: a kernel that could resize the tunnel could remove the means of fixing its own mistake.

---

## What stays unmeasured

Stated so the map does not overclaim:

- **Requests.** The boundary sees no request counts, methods, paths, status codes or per-request latency, because each call is a TLS session FatLine does not hold a key to (ADR 0015 decision 1, applied to this path). One connection may carry thousands of requests over HTTP/2. **Connection counts are not request counts.**
- **Payload.** Nothing inside a call is visible. Exfiltration *to a declared callee* is as invisible as exfiltration to a declared external host. Reviewing declarations is the control. *(2026-12-25: with a public caller this has a plain consequence, stated under* Consequences*.)*
- **Direct attempts.** An application that dials a callee's ClusterIP directly is dropped by its own egress policy in the dataplane, and FatLine never sees it. GKE can log policy drops, but that log is delivered to the provider's Cloud Logging, and keeping application traffic out of Cloud Logging is why [ADR 0019](0019-what-the-cluster-tells-its-provider.md) exists. Refused here: **a direct attempt is blocked and not counted.**
- **The whole instance at once.** Counts are one replica's share, since that replica started, and a floor rather than a total, because `BufferedSink` drops under flood ([ADR 0015](0015-what-the-boundary-can-measure.md) *Consequences*).
- **Who inside the callee.** The callee learns the caller's identity from the leaf. Neither FatLine nor Shrike learns what the callee did with it.

---

## What the provider still sees

The provider remains **blind to content** on this path, and not to anything more:

- **Content.** Each call is TLS 1.3 between two application leaves, so the provider carries ciphertext between pods, as it does on egress. Every application's leaf key rests in that application's Secret, which a provider that reads etcd or node memory can read. That class of exposure was already conceded, not created here: the provider could impersonate one application to another, or read either endpoint's memory. In [ADR 0008](0008-in-cluster-key-delivery.md)'s terms, call content is *protected by the provider not looking* against an active provider, and protected outright against passive capture, because TLS 1.3's ephemeral key exchange means a key read later does not open traffic recorded earlier. The leaf binds neighbours, tenants and thieves, not the provider ([ADR 0018](0018-thin-device-storage.md) decision 6).
- **The declared graph.** It sits in FatLine's policy ConfigMap in etcd. The audit log records each write at Metadata level only (name, time and caller, no body), so it dates every `run` that changed the graph without carrying the graph.
- **Which applications are callees.** One NetworkPolicy body per application, kept in full in Admin Activity for 400 days, shows whether it admits FatLine. It does not show who calls it. *(2026-11-24, ADR 0023's M2 walked: on GKE 1.36.4 no NetworkPolicy body of FarCast's was in Admin Activity: farcast's server-side applies, sent as YAML, left no entry there ([ADR 0019](0019-what-the-cluster-tells-its-provider.md)'s Verification).)*
- **The live graph, by inference.** The provider runs the pod network. The caller's CONNECT line, which carries the callee's name and the caller's credential, crosses it in cleartext, as egress CONNECTs do today (ADR 0013 *Consequences*). The ClientHello's SNI names the callee. Even without either, timing and sizes correlate caller → FatLine with FatLine → callee. GKE's per-Pod network metrics, kept up to 24 months (ADR 0019), now show FatLine carrying the call volume. **FarCast does not claim to hide which applications talk to which, or how much.** It claims the provider cannot read what they say.
- **FatLine's own log** *(2026-12-25)*. Its line for a call names both applications. The cluster is configured not to send it to the provider's logging, and M2's walk found none there ([ADR 0019](0019-what-the-cluster-tells-its-provider.md)). It rests on the machine FatLine runs on, which belongs to the provider.
- **With a public website in front** *(2026-12-25)*. On farcast.one a visitor's form causes a call, and the call causes a new object in storage. ADR 0026 already says that Google can probably tell from sizes and times which internet address wrote a text that is later shown. A call in the middle hides none of that, and adds one more pair of times to compare [inf].

Wrapping the CONNECT itself in TLS to FatLine would hide the credential and the name on the wire. It would not hide the graph, for the reason under *The live graph*. That is a revisit trigger, not part of this decision.

---

## Cost

- **No new Pod, Service or load balancer.** Calls ride FatLine's two existing replicas and its existing ClusterIP `fatline-egress` Service. Nothing here has a standing cost.
- **The second application has one** *(2026-12-25)*. Splitting farcast.one in two adds one Pod of the ordinary size, $3.70 a month by the repository's rates ([`technocore/pricing/pricing.go`](../../technocore/pricing/pricing.go)). ADR 0026's $86.25 a month before traffic becomes $89.95, and the limit its site needs about $111 instead of $107. Each `run` builds two images instead of one.
- **FatLine's requests are unchanged, and that has a price.** Calls spend CPU that is already reserved and billed, so they cost nothing extra until they saturate it (decision 10). If the operator raises FatLine's request, each extra 100m is about $3.25 a month per replica, $6.50 for two, at [ADR 0003](0003-gke-autopilot.md)'s Autopilot price of $0.0445 per vCPU-hour.
- **The hop can double inter-zone transfer.** VPC pricing bills traffic between zones in one region at about $0.01/GiB and same-zone internal traffic at nothing (Sources). A direct call crosses at most one zone boundary. A call through FatLine can cross two, caller → FatLine → callee. In the worst case, 1 TiB of calls a month costs about $20 instead of about $10. Two things are open:
  - whether Autopilot bills pod traffic exactly as VPC bills VM traffic. The documentation read for this ADR did not say, so the walk checks;
  - the kernel's `expected` meter, which models Pod requests and **does not model network transfer**. This cost joins the unmodelled list [ADR 0019](0019-what-the-cluster-tells-its-provider.md) *Consequences* started. Shrike's edge bytes are the input a future model would need. Until then the cost guard cannot see this spend.
- **Latency.** Each new connection pays one extra in-cluster hop and the CONNECT exchange. Connection reuse amortises both. FatLine measures dial time per edge, so the walk records the cost rather than this ADR guessing it.

---

## Alternatives considered

**How a call is declared**
- **Implicit within a deployment**, which is what the old comment intended. Rejected. An undeclared edge cannot be reviewed, Shrike cannot call an attempt a violation, and the map has no declared layer to compare against. AGENTS.md's deny-by-default covers *all* connections.
- **Callee-side declaration only.** Rejected within a deployment, because the caller's code is what reaches out. It is the second key across deployments (decision 2).
- **Ports or protocols in the declaration.** Rejected. Manifests describe what, not how, and an application has one port.
- **Cross-deployment wiring by the operator alone**, as a CLI link. Rejected. The callee's author never consents, and their interface may assume it is internal.
- **No cross-deployment calls ever.** Rejected. A service shared across deployments would have to be duplicated, or merged into one manifest. Two-sided consent gives the protection without the prohibition.

**How a call is carried**
- **Direct pod-to-pod, with NetworkPolicy admitting declared pairs.** Rejected. Nothing counts it, so there is no Shrike row and no observed edge. It fails silently where NetworkPolicy is not enforced, which is [ADR 0013](0013-per-application-egress-identity.md)'s portability argument. And it writes the whole graph into NetworkPolicy bodies, which the audit log keeps in full for 400 days.
- **FatLine terminates TLS**, which would give request metrics and a caller header. Refused, for ADR 0015 decision 1's reason (decision 4).
- **Cleartext through FatLine.** Rejected. It puts plaintext on a provider-carried network, against `cleartext_not_allowed` and AGENTS.md's "blind to content".
- **A managed service mesh** (Cloud Service Mesh, or Istio on Autopilot). Rejected. Its control plane and mesh CA would be the provider's: the central dependency AGENTS.md forbids, and a second network boundary beside FatLine. Its sidecars add a billed container to every Pod. Extending FatLine's route table is the smaller change, and it is not inventing infrastructure. FatLine already is the instance's proxy.
- **A separate east-west FatLine Deployment.** Deferred. It would isolate calls from the tunnel completely, at the cost of more always-on Pods (ADR 0003's per-Pod minimum, twice). Decision 10's caps come first. A walk that shows contention is the trigger.
- **A second listener and port on FatLine.** Rejected. It would mean a second proxy variable and a second egress rule in every application, for isolation the caps provide.
- **A TLS-terminating sidecar inside the callee's Pod**, so plain-HTTP applications could be called with plaintext staying inside the Pod. Deferred. It costs a billed container per callee, and the SDK covers the common case. Applications that cannot use the SDK are the trigger. *(2026-12-25: such a container exists since ADR 0026, for visitors: the app's door, about $1.04 a month. A second one for calls would let an application be public and called at once, and would carry the operator's page to an ordinary web application later. The three belong in one design.)*
- **A second port for calls** *(2026-12-25)*, so that port 8080 stays plain HTTP and an application can be public and called. Not chosen for phase A. The port would have to be in the application's Service, which ADR 0026's `publish` and `redeploy` will render again without the manifest ([`RenderWorkload`](../../planck/translate/translate.go), built, not used by a command yet). Either they learn who is called, or an update of the public side takes the port away. With one port, calls change only the application's Secret, ConfigMap and NetworkPolicy, and `RenderWorkload` renders none of the three.

**The NetworkPolicy**
- **Keep the same-namespace ingress rule.** Rejected (decision 7).
- **Admit FatLine on every application's port.** Rejected for now, because deny by default means an uncalled application is unreachable. The tile-ingress ADR (ADR 0021 decision 5) may widen this to every application with a tile. That is its decision to make, and it would remove the one bit *What the provider still sees* names.

---

## Consequences

- **Calls work, and nothing else changes for an application that makes none.** No application can call another today (Context, point 1), so removing the same-namespace rule breaks nothing FarCast runs.
- **A callee must speak TLS on its port.** This is the price of keeping FatLine copy-only, and it is real. An application that does not use the SDK has to load a certificate. The tile path that ADR 0021 decision 5 leaves to its own ADR reaches the same port, so that ADR inherits the requirement. Its natural shape is the device-side bridge running TLS end to end to the application inside the tunnel stream.
- **A call is a way in for whoever takes over the caller** *(2026-12-25)*. Without calls, a flaw in one application reaches that application's files, secrets and approved services, and nothing of any other. With a declared call it also reaches **whatever the called application answers to that caller.** It does not reach the callee's files, secrets or services directly. On farcast.one the caller is the public website, which strangers talk to. So the conversations application must answer the website only what the website needs, and must refuse it everything that belongs to the operator, such as reading posts that wait and deleting them. FatLine cannot do this for it, because it does not read what a call says.
- **Every application gets a leaf, and leaves expire.** A leaf lives 90 days and is reminted on every `run`. An application not redeployed within that window loses its calls on the same day it loses its storage (ADR 0018), and the remedy for one is the remedy for both. *(2026-12-25: the operator agreed that day to [a way to renew certificates](../design/instance-certificates-design.md), with warnings 21 days before. It counts an application's certificate only on an instance with storage. With this ADR every application has one. Its end harms an application that uses storage, calls, or is called, and no other. So the warnings must cover those three, and both ends of a call must be renewed.)*
- **Each `run` interrupts the calls of its own deployment for about a minute or two** *(2026-12-25)* [inf]. `run` gives every application a new credential, and FatLine learns it from a mounted file that arrives late. The same is true of `external` today. On farcast.one the pages stay up and the conversations are away for that time. The plan document says what closing the gap would cost.
- **An application may be there and its callee not** *(2026-12-25)*. The cost guard stops applications one by one, a callee has one copy, and FatLine may be away for a moment. So a caller needs an answer of its own for that case.
- **FatLine carries more, and stays the same size.** Decision 10 bounds the harm. The walk measures what is left.
- **The egress path refuses destinations it allowed before.** An approved host that resolves to a private address now fails `internal_address`. No known deployment does this. The first operator who needs a VPC-private service is a revisit trigger, not a quiet exception.
- **The policy document's version moves.** *(2026-12-25: rewritten.)* A FatLine from before phase A does not start on version 2, and the tunnel goes with it. No such FatLine runs anywhere, and phase A removes that failure for every later version (decision 5).
- **`run` needs the CA key for every deployment.** It already does once storage is wired (`run.go`'s storage-identity check). Minting a leaf for every application extends that requirement to deployments that use no storage. *(2026-12-25: a machine without the CA key can still deploy to an instance that has no storage today. After phase A it cannot.)*
- **The map can draw an edge for the first time, and the edge carries a caveat.** The caveat is decision 9's replica share. It is the same caveat `farcast usage` already prints, now in a picture.

---

## Phasing and per-module implications

*2026-12-25: phase A as ten steps, each built and tested offline, with its files and tests, is in [the phase A plan](../design/app-to-app-phase-a-design.md). Phase A comes before farcast.one opens.*

- **Phase A: calls within one deployment.** Everything in decisions 1, 3–8 and 10, plus decision 9's data:
  - **manifest**: `calls`, its parser rules, and the `external` usability guard;
  - **fatline/policy**: version 2, with calls and Service addresses;
  - **fatline/identity**: the app leaf gains `serverAuth` and its `.app.farcast` DNS SAN, minted for every app;
  - **fatline/internal/proxy**: the call branch, strict SNI and record checks, the egress address check with the pinned dial, and the caps;
  - **fatline/event**: `Proto` `call`, callee fields, and the new reasons;
  - **shrike**: the `Calls` table, the alerts, and the policy copy;
  - **planck/translate**: the callee ingress rule, the same-namespace rule removed, the comment corrected, the namespace rendered into the ConfigMap, the leaf rendered whether or not storage is wired;
  - **farsight/cli**: `run` reviews calls and checks FatLine's version; `usage` shows edges;
  - **sdk/go**: a call client and a TLS listener that exposes the caller. *(2026-12-25: this half is larger than it looks, and what its first user needs from it is in the phase A plan. The SDK has no way through FatLine at all today: `farcast.Net()` refuses everything ([`sdk/go/net.go`](../../sdk/go/net.go)).)*
- **Phase B: across deployments.** Decision 2: `deployment:`, `accepts`, `call_not_accepted`, and the pending grade.
  - *Open for phase B:* how a caller refers to a callee deployed under a namespace other than its manifest name, without writing an instance-specific namespace into a repository.
- **Phase 7: the map draws edges** (decision 9). It is FarSight's consumer, re-sequenced by ADR 0021, and it needs no further boundary work.
- **After phase A: the operator's own page** *(2026-12-25)*. Opening a private application's page in FarSight is the tile-ingress ADR's work, not this one's. Phase A leaves it four things: a callee that already speaks TLS under the instance's CA, a name for it that a device can check, a listener that knows kinds of callers, and in FatLine one piece of code that reaches a callee, which a route of the tunnel can use too.
- **Untouched:**
  - **TechnoCore.** It neither meters nor resizes the path. The unmodelled transfer is named in *Cost*. *(2026-12-25: no longer untouched. It gets the one rule of decision 10 about namespaces with a public application.)*
  - **DataSphere.** The keyholder decides from the leaf's URI, and the server half changes nothing it admits.

---

## Sentences this ADR corrects

To be changed when phase A lands, not before. Each still describes the code as built. *(2026-12-25: line numbers are those of `main` at 7198e4c. Look for the sentence, not for the line.)*

- [`AGENTS.md:73`](../../AGENTS.md): *"FatLine is the network boundary. All traffic flows through it. Nothing else touches the network."* This already overstates. An application reaches DNS and the keyholder directly. The keyholder reaches its bucket, and a build its Git host and registry, without FatLine. → *"**FatLine** is the network boundary for applications: every connection an application makes — to the internet or to another application — and every connection into the instance passes through it. The paths that do not are named where they are rendered: DNS and an application's storage, which NetworkPolicy and the keyholder's mutual TLS admit directly, and FarCast's own components' calls to their provider (Planck's README)."* *(2026-11-24: that sentence is no longer in AGENTS.md. Since ADR 0021's acceptance, 2026-11-11, its FatLine bullet says that application egress and the operator's tunnel pass through FatLine, and that FatLine is not the only path. Phase A still has to add application-to-application traffic there.)*
- [`README.md:282`](../../README.md): *"All traffic — instance-to-instance, instance-to-internet, and client-to-instance — flows through FatLine."* → add application-to-application, and name the same exceptions. *(2026-11-24: that sentence is no longer in README.md. Since ADR 0021's acceptance, 2026-11-11, the README says that instance-to-instance and instance-to-internet traffic and the operator's tunnel flow through FatLine, and names three things that do not. Phase A still has to add application-to-application traffic there.)*
- [`fatline/README.md:7`](../../fatline/README.md): *"Everything that enters or leaves an instance passes through it"* → add the call path. *(2026-12-25: visitors of a published application will not pass through it either, ADR 0026.)* *(Corrected 2026-12-25, with step A1:)* the *Known limitations* entry on the DNS-rebinding split, closed by decision 6, and the one on the egress listener's missing limits, closed by decision 10 but for open egress connections. *"Port is not matched"* (`:344`) gains: on the call path, the port selects nothing.
- [`planck/README.md:277`](../../planck/README.md): *"Ingress is its own deployment only."* → *"Ingress is FatLine only, on the application's port, and only for an application something may call; otherwise none."* *(2026-12-25: beside the entrance's own policy, which that README describes.)*
- [`planck/translate/workload.go:290-292`](../../planck/translate/workload.go): *"Reachable from its own deployment and nowhere else. Apps in one manifest are one system and may talk…"* → a comment that says calls go through FatLine, that this rule admits FatLine for declared callers only because FatLine checks which caller, and that the caller's egress was never the place this was decided.
- [`manifest/README.md:366`](../../manifest/README.md): *"Inbound / ingress declarations. How applications are exposed to users is handled by FarSight and FatLine, not the manifest."* → exposure to users stays FarSight's and FatLine's. Exposure to another deployment's application is `accepts`. *(2026-12-25: ADR 0026 reworded that entry. It now says that the manifest will never have a key for public exposure. Phase B still has to add `accepts` beside it.)*
- [`shrike/README.md:3`](../../shrike/README.md): *"validates live traffic against the manifest's `external` declarations"* → and its `calls`.
- [ADR 0019](0019-what-the-cluster-tells-its-provider.md) *What the provider still sees* gains this ADR's section by reference.
- *(2026-12-25)* [ADR 0026](0026-publishing-an-application.md) decision 3 says that the incoming rule of a published application admits its whole namespace, and decision 15 guards the app's door against a neighbour for that reason. → *since phase A it admits nobody but the entrance; the guards stay.*
- *(2026-12-25)* [ADR 0025](0025-allthing-depths-and-scheduled-windows.md) decision 2 and [`allthing/README.md:64`](../../allthing/README.md): nothing can call an application back yet. → *an application of the same deployment can. AllThing cannot, and collecting stays the way.*
- *(2026-12-25)* [ADR 0021](0021-farsight-native-client.md) *Context*: an application's policy admits only Pods of its own namespace.
- *(2026-12-25)* The website: *"Your apps cannot talk to each other yet"* (`website/pages/how-it-works/in-and-out.html`), and the marks *Planned* and *Not yet* in `today.html`, `apps.html` and `how-it-works/running-an-app.html`. Two promises need the exception of a declared call: *"Not what your other apps have"* (`trouble.html`) and *"no way to your other apps"* (`apps/publishing.html`). And the 90 days hold for an application that calls or is called, not only for one that stores files (`how-it-works/running-an-app.html`, `how-it-works/files-and-keys.html`).

---

## Verification

**Unit tests pin:**
- the parser's `calls` rules and the `external` guard;
- version 2's round trip;
- *(2026-12-25)* a FatLine that starts on a policy it cannot read: the tunnel answers, every application is refused, and it takes the policy once it can be read;
- *(2026-12-25)* that `run` writes no policy to a FatLine whose annotation names an older version, or none;
- the call branch's decisions, for each reason, with one event each;
- the caller's identical answer for an unknown and an undeclared callee;
- strict SNI and the first-record checks;
- the egress address check against an injected resolver, covering each refused range, *(2026-12-25)* Google's range for Services among them, and a name that resolves to both a public and a private address;
- the rendered NetworkPolicy for a callee, a non-callee and a two-app manifest;
- Shrike's `Calls` rows, the unknown-name fold, and that a `Fail` never alerts;
- that the caps never apply to the tunnel listener;
- *(2026-12-25)* that the tunnel answers while one caller holds every place it may, sends at full speed, or opens connections and says nothing;
- *(2026-12-25)* 403, 502 and 503, each before any `200`;
- *(2026-12-25)* that an open call is closed when a new policy no longer allows it, and stays open when only the credentials changed;
- *(2026-12-25)* that an application's leaf is accepted as a server for its own name alone, never for FatLine's, the keyholder's or AllThing's, and that the keyholder admits it exactly as before;
- *(2026-12-25)* that the listener refuses an operator's, a keeper's and a device's leaf, and an application's of another namespace;
- *(2026-12-25)* that an application both public and called is refused, and that `publish` and `redeploy` leave a deployment's calls as they were;
- *(2026-12-25)* that the calls are in the plan, and that a changed reason changes its digest;
- *(2026-12-25)* that `run --yes` refuses a new call from a public application, and goes on when the call is not new;
- *(2026-12-25)* that TechnoCore holds the size of every application in a namespace with a public one, and of all while the route record cannot be read.

**The walk** deploys a three-app manifest: `web` calls `api`, and `stray` declares nothing. *(2026-12-25: it is billable and asked for first. It fits into ADR 0026's second walk, which installs an instance with storage and the site's two applications anyway.)*
1. Read back each NetworkPolicy. `api` admits only `farcast-system`/`fatline` on 8080. `web` and `stray` admit nothing.
2. From `web`, dial `api`'s ClusterIP directly. It must time out (dropped), and Shrike must show nothing.
3. From `web`, call `api` through the SDK. It must succeed, and `api` must see `web`'s identity.
4. From `stray`, call `api`. It must get a 403. Shrike shows `call_not_declared` for `stray → api`, and one alert.
5. Declare an `external` host, chosen by the walker, whose public DNS answer is a private address. FatLine must refuse it with `internal_address`. Confirm the parser refuses `api.<ns>.svc.cluster.local` and `datasphered`.
6. Serve plain HTTP from a test callee. The call must fail, and Shrike must record `callee_not_tls` as a failure, not an alert.
7. Run `farcast usage` several times. Record the `web → api` row and each replica's share.
8. Push a measured volume through `web → api`. Record:
   - FatLine's CPU;
   - the tunnel's latency during the transfer;
   - each Pod's zone;
   - whether the billing export shows inter-zone transfer for pod traffic.
9. In Admin Activity, confirm `api`'s NetworkPolicy body names no caller, and the policy ConfigMap's entry has no body. *(2026-11-24, ADR 0023's M2 walked: on GKE 1.36.4 this step would find no NetworkPolicy entry at all [inf]: farcast's server-side applies, sent as YAML, left none in Admin Activity, and the egress policy ConfigMap's entries carried no body ([ADR 0019](0019-what-the-cluster-tells-its-provider.md)'s Verification).)*
10. Scale `api` to zero, as the cost guard would. `web`'s calls must `Fail` with `dial_failed`, with no alert.
11. *(2026-12-25)* Read the cluster's Service range, and confirm that FatLine's list covers it.
12. *(2026-12-25)* Run the deployment again while `web` calls `api` once a second. Record for how long the calls fail, and with what.
13. *(2026-12-25)* During step 8, unseal storage and open the operator's tunnel anew. Both must work.

---

## Revisit triggers

- **The walk shows calls contending with the tunnel.** *(2026-12-25: rewritten, because the speed limit for each caller now comes with the call path.)* Lower the limits of decision 10 first, then consider a separate east-west deployment (*Alternatives*).
- **East-west transfer becomes a visible share of the cost limit.** At that point the meter needs to model it, from Shrike's edge bytes and Pod zones.
- **An operator needs an application to reach a VPC-private service.** Decision 6 then needs a declared, reviewed exception, not a removed check.
- **An application that cannot serve TLS needs to be called,** or *(2026-12-25)* one that is public. That revisits the callee-side sidecar, together with ADR 0026's door.
- **The tile-ingress ADR widens callee ingress.** This ADR's NetworkPolicy and disclosure sections are amended with it.
- **The graph becomes something to hide from the provider's network view.** TLS to FatLine for the CONNECT itself is the start, and the inference in *What the provider still sees* is the limit.
- **A second provider (8.1).** Decision 7's NetworkPolicy is again a provider feature ([ADR 0013](0013-per-application-egress-identity.md)'s table). Where NetworkPolicy is not enforced, FatLine's checks still hold for calls that go through it, but nothing then forces calls to go through it. That is the bypass concern ADR 0013's third trigger already gives to 8.1.

---

## Sources

- The code as read on 2026-11-11:
  - [`planck/translate/workload.go`](../../planck/translate/workload.go) and [`translate.go`](../../planck/translate/translate.go): the NetworkPolicy, `DefaultPort`, the egress rules;
  - [`fatline/internal/proxy/proxy.go`](../../fatline/internal/proxy/proxy.go): the CONNECT path and its dial;
  - [`fatline/policy/policy.go`](../../fatline/policy/policy.go): the document and its version rule;
  - [`fatline/identity/identity.go`](../../fatline/identity/identity.go): the leaf names;
  - [`manifest/parser/parser.go`](../../manifest/parser/parser.go): the hostname rules, which accept single labels and cluster names;
  - [`farsight/cli/internal/cli/runpolicy.go`](../../farsight/cli/internal/cli/runpolicy.go): the per-deployment merge;
  - [`datasphere/deploy/deploy.go`](../../datasphere/deploy/deploy.go): the keyholder's ingress, which admits FatLine;
  - [`planck/build/build.go`](../../planck/build/build.go): the excluded ranges.
- The same files, and those named beside each change, as read on 2026-12-25 at 7198e4c.
- Google Cloud, VPC-native clusters, read 2026-12-25 as a search extract: Autopilot clusters from version 1.27 take Service addresses from `34.118.224.0/20` by default, a range Google keeps for private use and does not route on the internet — https://docs.cloud.google.com/kubernetes-engine/docs/concepts/alias-ips
- Kubernetes, Network Policies: a connection needs both the source's egress and the destination's ingress to allow it — https://kubernetes.io/docs/concepts/services-networking/network-policies/
- Google Cloud, VPC network pricing: same-zone internal traffic free, inter-zone traffic in one region about $0.01/GiB — https://cloud.google.com/vpc/pricing
- IANA IPv4 and IPv6 special-purpose address registries, for the ranges decision 6 refuses — https://www.iana.org/assignments/iana-ipv4-special-registry/ and https://www.iana.org/assignments/iana-ipv6-special-registry/

---

*This ADR is a living record. Revisit it on any trigger above.*
