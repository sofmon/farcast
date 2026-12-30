# Calls between applications: what changed in ADR 0022, and how to build phase A

Status: **the operator accepted [ADR 0022](../adr/0022-app-to-app-through-fatline.md) on 2026-12-25, so that phase A can be built.** With it came the answers to questions 1, 2 and 3 below, which are part of that ADR's text. Question 6 was answered the same day: steps A1 to A6 may land before the first paid walk. Questions 4 and 5 are open. On a cluster only FatLine's check at start (A1) was tried, on 2026-12-27. **Steps A1 to A6 are built, offline** (A1 to A3 on 2026-12-25, A4 to A6 on 2026-12-26); nothing else is, and no application can call another yet. The parts before the ten steps were written from the code at `7198e4c`, by reading, and their line numbers are of that commit. [inf] marks a conclusion that nobody has tested, [guess] a first number.

## In short

- **farcast.one opens as two applications,** a public website and a private one that keeps the conversations. The website has to call the other. That is phase A of ADR 0022, and nothing in FarCast can do it today.
- **The decisions of 2026-11-11 hold.** All ten stand. Parts of seven had to be rewritten, because the code moved and because four later decisions touch them. Only one is a real collision: an application cannot be public and called at the same time. farcast.one does not need that.
- **Phase A is ten steps,** all of which can be built and tested offline. The first makes FatLine stronger and is worth having without any calls. The first six are built.
- **The largest part nobody had counted is the SDK.** It has no way through FatLine at all today.
- **Six questions went to the operator, and two are still open** (4 and 5). They are at the end, each with a recommendation and its price.

## Where ADR 0022 no longer matched

"Decision" means that what is decided changes. "Sentence" means that the text was wrong and the decision was not.

### It changes a decision

| # | What the ADR said | What is true now | Where | What the amended text does |
|---|---|---|---|---|
| 1 | A callee serves TLS on its one port, 8080 (decision 4) | The app's door of a public application passes visitors to 8080 in **plain HTTP** | [`planck/translate/door.go`](../../planck/translate/door.go), ADR 0026 decision 5 | One application cannot be both, in phase A. `run` refuses it |
| 2 | `run` writes version 2 "only to a FatLine that reports it understands it" (decision 5) | FatLine reports no such thing, on any way | [`fatline/types.go:15`](../../fatline/types.go) | FatLine's Deployment says it in an annotation, and `run` reads that |
| 3 | Version 1 stays readable (decision 5) | The parser takes exactly one version. No instance exists that has the old one | [`fatline/policy/policy.go:33,143`](../../fatline/policy/policy.go) | Version 2 replaces version 1 |
| 4 | A FatLine that cannot read its policy at start exits, and the ADR lived with it (decision 5) | Still so. The operator's way in goes with it | [`fatline/cmd/fatline/main.go:122`](../../fatline/cmd/fatline/main.go) | It starts closed with the tunnel up, and keeps trying |
| 5 | FatLine is given the cluster's address ranges at deploy (decision 6) | Nothing in farcast knows them. Google's default range for Services, `34.118.224.0/20`, is not a private one, so a check for private addresses would miss it | no place in `planck` reads them; Google's page is in the ADR's *Sources* | FatLine knows the range itself, and checks at start that it is the right one |
| 6 | The operator reviews calls in `run`'s review (decision 1) | Since ADR 0023 an operator can confirm by digest and never see the review | [`farsight/cli/internal/cli/run.go:1369`](../../farsight/cli/internal/cli/run.go), [`plan/facts.go:527`](../../farsight/cli/internal/plan/facts.go) | The calls are a fact of the plan |
| 7 | Caps on calls are enough until the walk (decision 10) | The listener that calls arrive on has no limits at all, and the first caller is a public website | `Serve` in [`fatline/fatline.go`](../../fatline/fatline.go), [`fatline/README.md:348`](../../fatline/README.md) | Limits on the listener, first numbers for the caps, and a speed limit from the start |
| 8 | Nothing about when FatLine says *yes* to the caller | It says yes, then dials. A callee that is stopped looks like a cut line | [`fatline/internal/proxy/proxy.go:155,173`](../../fatline/internal/proxy/proxy.go) | For calls it dials first, and answers 403, 502 or 503 |
| 9 | TechnoCore is untouched (*Phasing*) | It never resizes a public application, because its Pod has two containers. A private one that a public one calls has one, so with `--adapt` on, strangers could make it grow | [`technocore/kernel/adapt.go:108`](../../technocore/kernel/adapt.go), ADR 0026 decision 10 | TechnoCore resizes nothing in a namespace that has a public application (decision 10). Found by the Concourse session, checked in the code |

### It changes only a sentence, or adds what was missing

| # | What the ADR said | What is true now | Where |
|---|---|---|---|
| 10 | Links to `workload.go:135-206` and `:153-155` | The policy begins at 274, the comment is at 290 | [`planck/translate/workload.go`](../../planck/translate/workload.go) |
| 11 | Links to lines 324 and 327 of FatLine's README, 267 and 294 of Planck's, 321 of the manifest's, 45 of `AGENTS.md`, 280 of the README | Now 344 and 347; 277 and 322; 366; 73; 282 | those files |
| 12 | An application reaches DNS, FatLine and the keyholder | And AllThing's port, once it is given AI | [`workload.go:344`](../../planck/translate/workload.go), ADR 0025 |
| 13 | An application nobody calls has "no ingress rules" | It must be written by leaving `ingress` out. An empty list moved the object at every apply | [`door.go:399`](../../planck/translate/door.go), [`planck/build/build.go:412`](../../planck/build/build.go) |
| 14 | Planck renders no probes | It renders one for a public application. It runs inside the Pod and needs no rule | [`door.go:202`](../../planck/translate/door.go) |
| 15 | One policy for each application | A public one has a second, for the visitors' entrance. The two add up | [`door.go:293`](../../planck/translate/door.go) |
| 16 | The namespace is rendered into the ConfigMap | It is not there today, and needs a name: `FARCAST_APP_NAMESPACE` | [`workload.go:214`](../../planck/translate/workload.go) |
| 17 | The leaf is minted only when storage is wired | Still so, and AI has a second pair of variables for the same leaf | [`run.go:1727`](../../farsight/cli/internal/cli/run.go), [`translate.go:209`](../../planck/translate/translate.go) |
| 18 | The leaf gains the server half | The one template for leaves takes one identity and one use. It needs a second shape and a new conformance vector | [`fatline/internal/crypto/crypto.go:257`](../../fatline/internal/crypto/crypto.go), ADR 0020 |
| 19 | "The build Job already excludes the same ranges" | It excludes the private ones, and not Google's range for Services | [`planck/build/build.go:457`](../../planck/build/build.go) |
| 20 | The SDK "supplies both halves" | `farcast.Net()` refuses everything. There is no client for FatLine to build on, only the shared TLS setup | [`sdk/go/net.go`](../../sdk/go/net.go), [`sdk/go/instancetls.go`](../../sdk/go/instancetls.go) |
| 21 | What the provider still sees | FatLine's own log line would name both applications of a call | `SlogSink` in [`fatline/event/event.go`](../../fatline/event/event.go) |
| 22 | No standing cost | True for calls. The second application costs $3.70 a month | [`technocore/pricing/pricing.go`](../../technocore/pricing/pricing.go) |
| 23 | An application that is not run again loses calls and storage after 90 days | The operator agreed to a renewal with warnings on 2026-12-25. It counts applications on instances with storage only. It must also count those that call or are called | [`instance-certificates-design.md`](instance-certificates-design.md) |

**Checked, and still right:** the caller's direct way is closed by its own outgoing rules; FatLine dials a name and not a checked address (`proxy.go:173`); the keyholder decides from the leaf's URI alone; each FatLine replica keeps its own picture (`shrike/README.md:256`); each `run` replaces only its own deployment's record; the parser accepts single labels and cluster names as external hosts.

## Phase A in ten steps

Every step ends with its tests passing offline, and none needs a cloud. The sizes are lines of code and of tests, all [guess].

| Step | What | Needs | Size |
|---|---|---|---|
| **A1** | FatLine stronger, without calls | nothing | 300 + 500 |
| **A2** | `calls` in the manifest | nothing | 120 + 250 |
| **A3** | A certificate for every application, for both directions | nothing | 120 + 250 |
| **A4** | The policy document, version 2 | A2 | 150 + 300 |
| **A5** | The way of a call through FatLine | A1, A3, A4 | 400 + 800 |
| **A6** | Shrike counts calls, `usage` shows them | A5's event | 300 + 450 |
| **A7** | Planck and the kernel: what an application is given, who may reach it, and that strangers do not make it grow | A3 | 160 + 380 |
| **A8** | `farcast run` | A2, A4, A5, A7 | 300 + 600 |
| **A9** | The SDK: calling and being called | A3's names | 550 + 900 |
| **A10** | All of it together, an example, the documents | all | 200 + 400, and text |

A1, A2, A3 and most of A9 can be built side by side. From A8 on, a manifest may declare calls. Before that `run` refuses one that does.

### A1. FatLine stronger, without calls

*Built 2026-12-25, offline, walked 2026-12-27 for the check at start alone. What follows is the plan; where the building changed it:*

- *A connection stops counting when the policy lets it through, before the lookup. So a flood from one application cuts no lookup of another.*
- *Request headers are limited to 16 KiB as well. Go's own limit is 1 MiB, and 64 of those would be half of the container's memory.*
- *Shrike's alert on `internal_address` is critical. The plan left the level open.*
- *The start and the watcher read the policy once, not twice. Before, a policy that changed between the two reads was missed until the next change.*
- *A host's IPv4 and IPv6 addresses are tried one after another, no longer side by side.*

- **An external host is looked up and checked before the dial.** The name is taken as absolute. If any answer is internal, the host is refused with `internal_address`. FatLine then dials the address it checked. The lookup comes before the *allowed* event, so there is still one event for each decision.
- **FatLine knows the internal ranges:** private, shared, loopback, link-local, their IPv6 kinds, IPv4 addresses written inside IPv6 ones, and Google's range for Services. At start it checks its list against `KUBERNETES_SERVICE_HOST`. If the list does not cover that address, it refuses every external host and says so.
- **The egress listener gets limits:** 10 seconds for a request's first lines, 2 minutes idle, and at most 64 connections that have not been let through [guess].
- **A policy that cannot be read no longer ends the process.** The loop that watches the file must change too: it takes the file it finds at start as already seen (`main.go:209` at `7198e4c`), so a bad one would never be named again.
- **Files:** `fatline/internal/proxy/proxy.go` and a new `address.go`, `fatline/fatline.go`, `fatline/limits.go`, `fatline/cmd/fatline/main.go`, `fatline/event/event.go`, `shrike/internal/inspector/inspector.go` (the severity of the new reason).
- **Tests:** each range; a name with a public and a private answer; a name whose answer changes between two lookups; IPv4 inside IPv6; the start on a broken policy, with the tunnel answering, and the recovery; silent and slow connections; the tunnel answering while the egress listener is full.
- **Left for a paid walk:** whether the range is the one a real cluster uses. *(2026-12-27, [the install's terminal walk](../runbooks/install-wizard-terminal-walk.md): on a new Autopilot cluster in `us-central1` FatLine's list covered the address. Which of its ranges held it was not read.)*

### A2. `calls` in the manifest

*Built 2026-12-25, offline, not walked. `accepts` and `deployment` stay unknown keys to the parser, and the refusal gains a sentence. So nothing about them can be accepted by accident. `localhost` was a good `external` host until now and is refused too.*

- The list, its four refusals, the printing rule and the YAML tag rule. The guard on `external`: no single label, nothing under `.local`, `.internal` or `.farcast`.
- `accepts` and `deployment:` are refused with a sentence that says they come later.
- `run` refuses a manifest with `calls`, in one place that A8 removes.
- **Files:** `manifest/parser/parser.go`, `manifest/README.md`, one line in `farsight/cli/internal/cli/run.go`.
- **Tests:** each rule; two applications that call each other; every example in `manifest/examples` still parses.

### A3. A certificate for every application, for both directions

*Built 2026-12-25, offline, not walked. Where the building changed the plan:*

- *`identity.IssueAppClient` is now `identity.IssueApp`, because the leaf is no longer only a client's. AllThing's branch calls the old name in three test files, which need the new one when it takes `main` in.*
- *It refuses a namespace or a name that is more than one DNS label. With a dot in one of them, a leaf could answer for an application of another namespace.*
- *The conformance vectors did not change, and that is the check that no other leaf did. A vector for the new leaf comes with the first client outside Go that meets one, which is FarSight's tile. Adding it now would have changed files of the Apple client.*
- *`run` still gives the leaf only to applications that are wired to storage. Giving it to every one is A7 and A8.*

- One leaf, usable as client and as server, with the URI it has today and the name `<app>.<namespace>.app.farcast`.
- **Files:** `fatline/internal/crypto/crypto.go`, `fatline/identity/identity.go`, the conformance vectors in `fatline/internal/crypto`.
- **Tests:** the keyholder admits the new leaf exactly as the old one; the leaf is no server for FatLine's, the keyholder's or AllThing's name; the vectors, and the regression on Apple's TLS that `./check.sh` already runs.

### A4. The policy document, version 2

*Built 2026-12-26, offline, not walked. Where the building changed the plan:*

- *The parser refuses more: a call to another deployment, which phase A does not have; a call of an application to itself; the same call twice; a call to an application that has no address; and the same application twice, because a call is looked up by name.*
- *An application has an address in the document only if another one calls it. So the document shows who can be called, which `publish add` needs.*
- *The golden plans of `run` moved too, because the policy they bind says version 2.*

- Each application's `calls`, and a callee's Service address. The parser of the document refuses a call to an application that is not in it, an address that is not the callee's own, and `farcast-system` on either end.
- The annotation on FatLine's Deployment.
- The record of Concourse's certificate renewer (ADR 0026 decision 8) is an ordinary entry with one external host and no calls. A test holds that.
- **Files:** `fatline/policy/policy.go`, `fatline/deploy/deploy.go`, `farsight/cli/internal/cli/runpolicy.go`.
- **Tests:** round trip; every refusal; a document with entries of three deployments; merging one of them.
- **Moves golden files:** FatLine's Deployment is bound by its hash in the plans of `connect`, `redeploy` and `install` (`connect_first*`, `redeploy*`, `install_whole*` under `farsight/cli/internal/cli/testdata/plan/`).

### A5. The way of a call through FatLine

*Built 2026-12-26, offline, not walked. Where the building changed the plan:*

- *A call that FatLine ends by itself is a `Close` with a reason, `not_begun`, `idle` or `policy_changed`. The plan had no words for these.*
- *FatLine reads at most one TLS record of a caller's greeting. Go's own code would collect up to some hundred KiB of one that is sent in crumbs, and 256 of those would fill the container. This holds on the way out too.*
- *What a client sends together with its `CONNECT` was lost until now, on the way out as well. It no longer is.*
- *A caller that uses its whole speed delays its own next calls with it. Another caller's are not touched.*
- *Measured on the dev Mac: 256 open calls hold 16 to 19 MiB with both ends in the process. The tunnel's answer under 64 calls at full speed took under 1 ms at the median.*

- A name under `.app.farcast` never reaches the resolver and never the list of external hosts.
- The order: who is calling, whom, is it declared, is there room, dial, then `200`, then the first record of each side. The dial goes to the address in the policy.
- 403 for *not declared* and *no such application*, the same bytes for both. 502 for a callee that is not there. 503 for no room.
- The caps, the speed limit, the end of a silent call, and the end of a call that a new policy no longer allows.
- One function reaches a callee, and it knows nothing about who asked for it, so a route of the tunnel can use it later.
- **Files:** a new `fatline/internal/proxy/call.go`, `fatline/internal/netcopy`, `fatline/fatline.go`, `fatline/limits.go`, `fatline/event/event.go`. The contract with callers goes into a new `fatline/docs/call.md` with fixtures, as AllThing did it.
- **Tests:** each refusal and each failure with exactly one event; the same answer for the two kinds of 403; a caller that sends no TLS, the wrong name, or half a greeting; a callee that answers in plain HTTP, or not at all; caps for each caller and in all; the memory of 256 open calls; the tunnel under a caller at full speed; fuzzing of the first records; `-race` over a policy that changes during calls.
- **Left for a paid walk:** processor time on a real machine, and what the tunnel feels.

### A6. Shrike counts calls, and `usage` shows them

*Built 2026-12-26, offline, not walked. Where the building changed the plan:*

- *Shrike no longer ends on a policy it cannot read. Step A1 kept FatLine up in that case, so that the operator can come in. But Shrike sits in the same Pod, and a Pod with a container that keeps ending is taken out of the tunnel's Service. A1 had missed that.*
- *An unknown name's alert does not repeat the name.*

- The `Calls` table, one row for each caller and callee, unknown names in one row for each caller. Shrike's copy of the policy keeps the graph and not only a flat list of hosts.
- `not declared` raises an alert, a failure never does.
- **Files:** `shrike/shrike.go`, `shrike/internal/inspector/inspector.go`, `shrike/internal/policy/policy.go`, `shrike/cmd/shrike/main.go`, `farsight/cli/internal/cli/usage.go`, `usagenet.go`.
- **Tests:** the rows; the fold of unknown names under a flood; that a call never lands in the table of hosts; `usage` as text and as JSON, against an older monitor too.
- `farcast world` and the Mac app do not change.

### A7. Planck and the kernel

- Every application gets `FARCAST_APP_NAMESPACE`, `FARCAST_INSTANCE_CA`, `FARCAST_APP_CERT` and `FARCAST_APP_KEY`, with storage or without. The key goes into the Secret.
- A callee admits FatLine on 8080. Every other application has no `ingress`. The rule for the whole namespace goes.
- TechnoCore resizes nothing in a namespace that has a public application, and nothing at all while it cannot read the route record. It reads that record already.
- **Files:** `planck/translate/translate.go`, `planck/translate/workload.go` outside its part `workload`, `technocore/kernel/adapt.go`.
- **Tests:** the three kinds of policy; an application that is public and calls; **that the Deployment and the Service are byte for byte what they were,** which is what keeps `publish` and `redeploy` out of this; the kernel's hold with a public neighbour, without one, and with a record it cannot read.

### A8. `farcast run`

- The review prints each call with its reason, and no longer says that the external hosts are all an application may reach. The plan carries the calls.
- A new call from a public application is named by itself: *strangers' text now also reaches this application*. `--yes` does not cover it (question 5).
- A leaf for every application, so every `run` needs the machine that holds the CA key. It says so before anything is built.
- The refusals: a public application that is called; a FatLine that is too old, before the policy is written.
- **Files:** `farsight/cli/internal/cli/run.go`, `runreview.go`, `runpolicy.go`, `runpublic.go`, `farsight/cli/internal/plan/facts.go`, `farsight/cli/README.md`.
- **Tests:** the review; the golden plans `run_deploy.json` and `run_deploy_public.json`; a changed reason changes the digest; each refusal comes before the builds, but for FatLine's version, which is read again after them; `run` for a deployment without calls.

### A9. The SDK

The session of the site program, its first user, said on 2026-12-25 what it needs. This step was rewritten for it.

**Calling**
- A client for one application of the same deployment, by its name alone. It uses the proxy, trusts the instance's CA alone, pins the callee's identity and shows its own leaf.
- **It is an interface of one method, `Do`, and not an `*http.Client`.** Go's client writes the full address into every error it returns, and nothing inside it can prevent that. An `*http.Client` still fits the interface, so a test or a Mac without a FarCast can put one in its place.
- **It never sends a request with a body twice.** Go's client does so in two cases that need a rule of ours: it follows a 307 or 308 answer with the same body, and it repeats after a broken line if the request has an `Idempotency-Key` header. So the SDK follows no redirect and refuses that header. Go also begins again when nothing was written yet, and that is harmless.
- It keeps connections, may use HTTP/2, and gives up an unused one after 4 minutes. FatLine closes a silent call after 5.
- **No error and no log line holds a word of the request:** no path, no query, no header, no body.

**Errors that a program can act on.** Each says what happened, and `MayHaveArrived` answers the question a form needs:

| What happened | Can the request have arrived? |
|---|---|
| No FarCast here | no |
| Refused: not declared, or no such application (403) | no |
| FatLine does not know this application yet, just after a `run` (407) | no |
| The other application does not answer (502, or no TLS from it) | no |
| FatLine is at its limit (503) | no |
| A certificate has run out, the own one or the other's | no: the own one is looked at before anything is sent |
| The time limit passed, or the line broke | no before the first byte of the request, **perhaps** after it |

**Being called**
- **A listener, and not a server.** The program gives it to its own `http.Server`, with its own time limits. Go speaks HTTP/2 over it if the listener hands out TLS connections that offer it, so it must.
- **Who is calling is read for each request:** a kind, a namespace and a name. Phase A admits one kind, an application of the same deployment. The operator becomes a second kind when the tile-ingress ADR says so, **on the same listener and the same port.** A program must answer a kind it does not know with a refusal, and the example does.
- A program can ask for the name of its own deployment.

A sketch, to be settled in the step:

```go
peer, err := farcast.Calls().To("conversations") // has only Do(*http.Request)
res, err := peer.Do(req)
farcast.MayHaveArrived(err)

ln, err := farcast.Calls().Listen()              // for your own http.Server
who, ok := farcast.CallerOf(r)                   // who.Kind, who.Deployment, who.App
farcast.Deployment()                             // this application's own
```

- **Files:** new files in `sdk/go`, `sdk/go/errors.go`, `sdk/go/identity.go`, `sdk/go/README.md`. `farcast.Net()` stays as it is: it is for outside hosts, and farcast.one needs none.
- **Tests:** against the fixtures of A5; each row of the table, with a callee that counts what reached it; a 307, a 308 and the header; a line that breaks at each point of a request; a search for the words of a request in every error and log line; HTTP/2 through the listener; every kind of leaf that must be refused; another namespace; a deadline that ends a call; many requests at once under `-race`.
- What is in the SDK can never be taken back ([its README](../../sdk/go/README.md)). So this surface stays small, and the site program tries it before it lands.

### A10. All of it together

- An example with three applications, `web` calls `api`, and `stray` declares nothing. It is the one the walk uses.
- **One test runs the whole way on one machine:** the real FatLine and Shrike, and two real programs built with the SDK, each started with exactly the variables that Planck renders for it.
- The documents named in the ADR's *Sentences this ADR corrects*, and the runbook of the walk.
- **Left for a paid walk:** the thirteen steps in the ADR's *Verification*.

## What the first caller needs

The site program ([`sdk/go/examples/site`](../../sdk/go/examples/site/README.md)) is split in two by its own session. That session read its needs off the code on 2026-12-25; nothing of the split is built. **The website asks the private application for five things: read, write, take back, block and check.** The private one decides everything again, as if a stranger had sent it. No call approves a post, reads what waits, or lists writers.

| What it needs | Where it is answered |
|---|---|
| A client by name, that a test can replace | A9 |
| Never a body sent twice by itself | A9, with two rules of ours |
| Errors told apart, and whether a form can have arrived | A9, the table |
| Connections kept, HTTP/2, a stated idle time | A9, and 5 minutes at FatLine (ADR 0022 decision 10) |
| No word of a request in an error or a log line | A9. FatLine and Shrike cannot see any |
| A listener, not a server | A9 |
| Who is calling, for each request, and the own deployment's name | A9, `FARCAST_APP_NAMESPACE` from A7 |
| The operator told apart from an application on the same port | Kept open: one listener, and kinds of callers (decision 4). The tile-ingress ADR adds the kind |

And from the rest of phase A:

1. **An answer in time.** The public door waits 30 seconds for the answer to a form, and the program plans with about 26 of them today. The call must fit inside.
2. **Few calls.** The website keeps in memory what the board shows to everybody. So any number of readers cost one call in five minutes, and only a form costs one of its own.
3. **A form can arrive twice, and only the private application can notice it.** A visitor's browser can send one again by itself, and during an update two copies of the website run side by side. So the check that is in [`write.go`](../../sdk/go/examples/site/write.go) today moves there.
4. **To tell *away* from *forbidden* and from *empty*.** When the private application or FatLine is away, the pages stay up and the board says that it is away.
5. **Not to believe headers.** The app's door marks a form with `Farcast-Too-Many`. Behind the website that mark is only something the website says, so it belongs in the content of the call.
6. **To refuse the website what is the operator's.** A flaw in the website reaches whatever the website is answered. The operator goes on with the helper, which uses storage and no call.

**Open in the site program, and not solved here:** the answer to a new writer's first form carries the password the site made. With a call in between, there is one more place where that answer can be lost. `MayHaveArrived` lets the website say that it does not know. It does not bring the password back.

**What a call does not change:** the storage of the private application is its own. The board's files move from the part of `farcast-one/web` to the part of the new application, and the helper must look there. That is the site program's work. It can build and try the split on a Mac before phase A exists, with two programs that find each other by a flag.

**The operator's page in FarSight is not designed here.** What phase A leaves for it is in the ADR's *Phasing*.

## Files that other tracks use too

| Track | Files | Which step |
|---|---|---|
| **Concourse** (P3 is being built) | `planck/translate/workload.go`, `translate.go` | A7. Not `door.go`, and not the part of the template that `publish` and `redeploy` will use |
| | `farsight/cli/internal/cli/run.go`, `runreview.go`, `runpublic.go`, `run_deploy_public.json` | A8 |
| | `fatline/policy` (the renewer's entry), `fatline/deploy`, the plans of `redeploy` | A4 |
| | The question of `publish add` should name every application that the one being opened calls | that track's, after A4 |
| | `publish add` must refuse an application that is already called. The policy document shows it. If it is forgotten, nothing opens, but the page does not work [inf] | that track's, after A4 |
| | `fatline/README.md`, ADR 0026 decisions 3 and 15 | A10 |
| **Install** | the golden plans `connect_first*`, `redeploy*`, `install_whole*` | A4, by one annotation |
| | `farsight/cli/internal/plan/facts.go`, `farsight/cli/README.md` | A8 |
| | the Mac app and its fixtures | none: neither `world` nor `instances` changes |
| **Site program** | `sdk/go/errors.go`, `sdk/go/README.md`, new files in `sdk/go` | A9 |
| | The manifest gets the second application, and `calls` in the entry of the website. Today it is `website/one/farcast`. By the operator's decision of 2026-12-25, passed on by the coordination session, it moves to one file `farcast` at the repository's root | that track's, after A8 |
| **Website** | four places that say applications cannot talk to each other yet; two promises that need the exception of a declared call; two places that tie the 90 days to storage alone. The ADR lists them | that track's, when phase A lands |
| **AllThing** (its branch waits) | `planck/translate`, `shrike`, `technocore/kernel/adapt.go` | A7, beside its variables, and one rule in the kernel |
| **All** | `AGENTS.md`, `PLAN.md`, `README.md`, `docs/backlog.md` | A10. `check.sh` needs no new step [inf] |

**A proposed order for `main`.** The operator decides it (question 6). The coordination session only puts landings one after the other, by what the operator has approved:

1. **A1 alone, soon.** It touches nothing of another track. If it is on `main` before ADR 0026's first walk, that walk tries it on a real cluster at no extra cost.
2. **A2 and A3.** Neither changes what is deployed.
3. **A4, A5 and A6** in one landing, between two landings of Concourse. Whoever lands second makes the golden files again.
4. **A7 and A8** after Concourse's P3 has landed, because P3 still changes `run` and Planck. The kernel's rule in A7 has to be there before the public site takes its first form.
5. **A9**, then the split of the site program, then **A10**.

The Concourse session proposes its P3, the first walk, then phase A with the kind `form` and a limit on storage, then the second walk with both applications, then the opening. The two orders agree that `run` and Planck wait for P3. They differ in one point: A1 to A6 touch little of P3 and need not wait for the first walk. What comes near it is `run`'s refusal in A2, and in A4 the policy document, `runpolicy.go` and the golden plans.

## What the operator must answer

**1. Do you accept ADR 0022 as it now reads, so that phase A can be built?** *Answered 2026-12-25: accepted.*
- *Recommended: yes.* farcast.one as two applications cannot open without it.
- *What it costs:* nothing billable to build. FatLine, your only way in, then also carries what a public website sends. The limits are there for that, and how well they hold is known only after a walk. Every application that wants to be called must speak TLS, which the SDK does for it. And each `run` needs the Mac that holds the instance's main key.

**2. May an application be public or called, but not both, for now?** *Accepted 2026-12-25 with the ADR (decision 4).*
- *Recommended: yes, for now.* farcast.one does not need both.
- *What the other way costs:* a second FarCast container in the called application's Pod, about $1.04 a month for each, built together with the public door. It would delay the opening. It comes back anyway when you want to see ordinary web applications in FarSight.

**3. May the conversations be away for a minute or two each time you update the site?** [inf] *Accepted 2026-12-25 with the ADR (*Consequences*). The walk measures it.*
- *Why:* each `farcast run` gives both applications new secrets, and FatLine learns them from a file that arrives late. The pages stay up. The conversations show the page that says they are away.
- *Recommended: yes for the opening, and measure it in the walk.*
- *What the other way costs:* about 60 lines, each `run` about two minutes longer [guess], and an old secret that stays valid until the next `run`.

**4. When does this meet a real cluster?**
- *Recommended: in the second walk of ADR 0026,* which installs an instance with storage and the site anyway. It adds a third small application for some hours, a few cents [guess]. A1 can be tried in the first walk already.
- *The other way:* a walk of its own before that, about $3 for a day [guess]. It finds mistakes earlier. You are asked before either.

**5. When an update makes the public website call one more private application, must you say yes to that by itself?**
- *Why:* you decided that `run --yes` may update a published application without asking. A new call is more than an update, because strangers' text then reaches one more application.
- *Recommended: yes.* `--yes` is refused for that one case, and only the first time.
- *What it costs:* a script that updates the site stops once, until you confirm. Without it, whoever can push to the repository could open a private application to strangers at your next `run --yes`.

**6. May steps A1 to A6 go ahead, or do they wait for the first paid walk of ADR 0026?** *Answered 2026-12-25: they go ahead, and may land on `main` before that walk.*
- *Recommended: go ahead.* They touch little of what the Concourse session is building. The first walk then also tries the stronger FatLine, at no extra cost.
- *What it costs:* that walk then tests two new things at once, so a fault takes longer to place. And the two sessions have to land by turns.
- *The other way,* which the Concourse session proposes: all of phase A after the first walk. Nothing is lost but time.
- Either way A7 and A8 wait until its P3 is on `main`.

**Already decided, and only its price is new:** the second application adds $3.70 a month. farcast.one then costs about $89.95 a month before traffic instead of $86.25, and needs a limit of about $111 instead of $107 (us-central1 prices, as in ADR 0026).

## Seen on the way, and not part of this

- **A build and a fetch may reach any address but the private and link-local ones, on port 443.** Google's range for Services is not among the exceptions ([`planck/build/build.go:457`](../../planck/build/build.go), [`planck/fetch/workload.go:89`](../../planck/fetch/workload.go)). It is probably harmless, because the cluster judges such a connection by the Pod behind the Service, and those addresses are excluded [inf]. One line in each would settle it.
- **An application whose image did not change is not restarted by `run`,** and would keep a secret that FatLine no longer takes. Today every build gives a new image [inf], so it does not happen. [The certificate design](instance-certificates-design.md) plans that restart in its step 3, and calls need it too.
- **Open egress connections have no cap.** A1 limits the ones that wait, not the ones that were let through. farcast.one's website has no outside host, so it can open none.
