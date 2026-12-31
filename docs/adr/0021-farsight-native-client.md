# ADR 0021 — FarSight's Client: Native Shells, Apple First

**Status:** Accepted (2026-11-11). Decision 2 amended the same day: the app world map replaces tiling as the base layout. Decision 9's first step has begun — `farsight/client/apple/` holds FarSightKit and the FarCast app target, drawing the map against an illustrative fixture. Decision 9's Connected view is built on macOS (2026-11-12) and awaits its no-cost rehearsal and first live read; nothing else below is built, apart from Verification 1's ADR 0020 regression (2026-11-13). Decisions 2 and 9 amended, and decision 6 corrected, 2026-11-12: a group is a namespace labelled with its repository; a read-only Connected view on macOS comes before 7.1; tile ingress and device leaves are decided together; cluster calls also need `gcloud`, and every one runs under a pinned gcloud account. *(2026-11-15: [ADR 0023](0023-one-download-farcast.md) M2.4 retired that pin. `world` now reads the cluster as the instance's own read-only service account, and the app records `farcast` and its configuration directory alone. Not yet walked against Google.)* *(2026-11-17: "nothing else below is built" no longer holds. ADR 0023 M1 built decision 6's version-skew guard for FarCast's own components on 2026-11-13 (decision 6's rider). ADR 0023 M2.6, built 2026-11-16 to 2026-11-17 and not walked, built decision 6's `--plan` and `--confirm <digest>` for every command that writes to a cluster, which is part of step 3. The rest of step 3, and every later step, are not built.)* *(2026-11-18: ADR 0023 M2.7, built 2026-11-18 to 2026-11-19 and not walked, gives `farcast migrate` the same two answers, and its cluster calls need no `kubectl`, auth plugin or `gcloud`.)* *(2026-11-22: ADR 0023 M2.9a, built 2026-11-20 and not walked, removed `farcast migrate`. Since M2.7 `farcast` starts no `kubectl`, auth plugin or `gcloud`; the reader's cluster reads still need a key upload the organization allows, and the writes the installer's key.)* This ADR depends on [ADR 0020](0020-instance-pki-ecdsa-p256.md): without it, no Apple client can reach FatLine on stock APIs. The tile-path evidence below comes from a probe on macOS 27 and the iOS 26.0 simulator, with no packet capture and no physical device. visionOS was not probed. *(2026-11-24, ADR 0023's M2 walked: M2's billable walk ran 2026-11-24 ([its Results](../runbooks/adr-0023-m2-walk.md#results)). `world` as the reader is still not walked against Google, because key upload is blocked in the project it ran in.)* *(2026-11-24: the Connected view's no-cost rehearsal, Part R of [the Phase 7 runbook](../runbooks/phase-7-connected-view.md), was walked 2026-11-12 against the old rig; Part R as rewritten for ADR 0023 M2.4, and Part L, the first live read, are not walked.)* *(2026-12-10: decision 2 amended, below.)* *(2026-12-30: two answers of the operator's add to what decision 9 lets the app run, below. The app's core for the install wizard was built that day, offline, not walked; no window of the app starts it yet.)*

**Date:** 2026-11-11

**Relates to:**
- **Supersedes** the client half of [ADR 0002](0002-backend-language-strategy.md) decision 1 (*"FarSight's GUI client remains Electron + TypeScript"*) and [`AGENTS.md:78`](../../AGENTS.md).
- **Re-sequences** [PLAN](../../PLAN.md) Phase 7 ahead of Phase 6.
- **Consumes** ADR 0020's P-256 identities and its enrolment by request.
- **Constrained by:**
  - [ADR 0005](0005-fatline-data-plane-ingress.md): the tunnel is the only way in;
  - [ADR 0006](0006-connect-bootstrap-kubectl.md): kubectl;
  - [ADR 0007](0007-instance-owned-image-registry.md): images derived from Git on the operator's machine;
  - [ADR 0008](0008-in-cluster-key-delivery.md): the keeper;
  - [ADR 0009](0009-technocore-kernel-and-cost-metering.md): tiers, the floor, what survives a cost shutdown;
  - [ADR 0018](0018-thin-device-storage.md): the thin device;
  - [ADR 0019](0019-what-the-cluster-tells-its-provider.md): what the provider logs.
- **Names three follow-up ADRs it does not decide:**
  - tile ingress through FatLine;
  - a read route for instance state;
  - device leaves (ADR 0018 decision 2).

---

## Context

The operator's brief, 2026-11-11: build FarSight before AllThing *"so that FarCast will get a face"*, and reconsider Electron. *"Farcast could have one client app for Mac OS, iOS, VisionOS, Android and Windows … I may want to consider using the native languages for those platforms giving me the best integration with the host platforms. I would start with the Apple ecosystem so maybe Swift?"*

Electron exists only on paper. [`farsight/client/`](../../farsight/client/) is a `package.json`, a `tsconfig.json` and an empty `src/`. The choice is written into `AGENTS.md:78`, `README.md:147,198`, `farsight/README.md:7,11`, `farsight/cli/README.md:19`, ADR 0002 (lines 13 and 67) and `PLAN.md:430-435,526,537`. Changing it costs edits, not code.

### Nothing in Phase 7 needs AllThing

The only Phase 7 line that names AllThing is 7.3's *"AllThing chat as a built-in tile"* (`PLAN.md:450`). [`allthing/README.md:9`](../../allthing/README.md) lists the FarSight GUI tile as out of scope. [ADR 0012](0012-allthing-private-inference-first.md) defers *"a chat endpoint on a FarSight server that does not yet exist"* (line 164). So the reorder is feasible, and the one dependency runs the other way: AllThing's chat waits for 7.2. Phases 1–5 are closed and walked (PLAN, 2026-11-10).

### Electron, re-assessed (2026-11-11)

**Against:**
- **It can't reach the targets.** v45.3.0 (Chromium 156) ships for macOS, Windows and Linux only, with no iOS, iPadOS, visionOS or Android build.
- **Its patch cadence clashes with having no update server.** Six v45 releases came out between 2026-10-27 and 2026-11-10. Four of them backported Chromium and V8 fixes, and the other two updated Chromium. Chrome has been on a two-week stable cycle since M153. FarCast has no update server to deliver any of them.
- **Its toolchain is a large npm surface on the credential machine.**
  - *Size:* resolving the lockfile, Electron Forge with TypeScript and Vite lists 279 packages, of which about 234 install on an Apple-silicon Mac. electron-builder with electron-updater lists 351 (about 307).
  - *Outside the lockfile:* Electron's own binary is then fetched from GitHub, outside the lockfile's integrity hashes.
  - *Why it matters:* all of that would sit on the machine holding cloud admin credentials and the CA key, while self-propagating npm worms that harvest cloud credentials have been active since 2025. FarCast counts its 31 vendored Go modules ([`check.sh`](../../check.sh)) because that surface is a security property (ADR 0006).
- **Its native access is thin.** `safeStorage` keeps a key in the Keychain and offers no Secure Enclave or access-control option. WidgetKit and App Intents need separate Swift targets anyway.

**What Electron does better, stated rather than buried:**
- `protocol.handle` can capture `https`.
- `setWebRTCIPHandlingPolicy('disable_non_proxied_udp')` keeps WebRTC inside a proxy.
- Its browser process returns no Safe Browsing service, component updater, variations or metrics service. Its one default call home is the spellchecker's Hunspell download from a Google CDN on Windows and Linux, which can be disabled or redirected.

**Tauri 2** (2.12.5) adds iOS and Android but not visionOS. On mobile it has no multi-webview, proxy configuration or TLS hooks.

### What reaches the five targets

- **No cross-platform toolkit has a native visionOS target.**
  - Flutter runs there only as an iPad-compatible app.
  - Kotlin/Native and Compose Multiplatform have no visionOS target.
  - .NET MAUI, Avalonia 12 and Tauri do not list it.
  - React Native's visionOS fork stalled at 0.79 in September 2025.
- **SwiftUI covers the Apple platforms.** It targets macOS, iOS, iPadOS and visionOS, and from OS 26 WebKit ships a SwiftUI `WebView`/`WebPage` on all four.
- **Swift beyond Apple:**
  - *Android:* an official Swift SDK since Swift 6.3 (2026-03-24), with no UI layer. Skip has been free and Apache-2.0 since 2026-01-21 and renders SwiftUI as Jetpack Compose, but its WebView module is immature.
  - *Windows:* the toolchain is supported, but no mature UI path exists.
    - `swift-winui` was archived in October 2025.
    - Arc for Windows, a shipped Swift/WinUI app, stops working on 2026-12-22.
    - SwiftCrossUI has a work-in-progress WinUI backend with no WebView.
- **Every option needs per-platform native code to force a web view's traffic through the tunnel:** `WKWebsiteDataStore.proxyConfigurations` on Apple, androidx `ProxyController` on Android, `WebResourceRequested` or proxy arguments in WebView2. A cross-platform UI framework therefore removes less native code than it appears to.

### The tile path on Apple — probed

**Setup:**
- *Platforms:* macOS 27 and the iOS 26.0 simulator.
- *Proxy:* each page's data store had `proxyConfigurations` pointing at an HTTP CONNECT listener on 127.0.0.1 that required credentials, with failover off.

**Findings:**
- **Everything HTTP-shaped went through the listener as CONNECT.** That covered `fetch`, images, `<video>` and WebSocket, to any hostname, plain `http://` included. Basic proxy credentials arrived after a 407.
- **`http://<app>.localhost` gets a per-app secure context without TLS.** It was sent to the proxy, and the page saw `isSecureContext`, `serviceWorker` and `crypto.subtle`. WebKit treats `*.localhost` as potentially trustworthy. `http://app.internal.test` was proxied but was not a secure context.
- **`127.0.0.1` origins bypassed the proxy.** Cookies are not isolated by port either, so loopback-IP origins are out.
- **WebRTC leaked.** STUN binding requests left directly over UDP, 18 packets from the simulator, and no public `WKPreferences` or `WKWebpagePreferences` switch stops it.

**What the documentation and source add:**
- **WKWebView cannot do FatLine's mutual TLS through a proxy.** It never runs the TLS verify or challenge blocks for the proxy hop (WebKit bug 293611, open, last changed 2026-03-04; Apple DTS forum thread 751750). So an in-app bridge must do the mutual TLS.
- **Set a store's proxy before its first load and never change it.** Changing it on a live store was unreliable until a WebKit trunk fix on 2026-10-19 (bug 316948), and which OS ships that fix is unknown.
- **`WKURLSchemeHandler` cannot carry tiles.** It refuses `http`, `https`, `ws` and `wss`, and WebSocket cannot run over a custom scheme.
- **Safe Browsing is on by default and must be turned off.** `WKPreferences.isFraudulentWebsiteWarningEnabled` defaults to true, and WebKit passes the full URL to Apple's Safe Browsing framework with no scheme filter.
- **`<link rel=dns-prefetch>` probably reaches the device resolver despite a per-store proxy.** That conclusion comes from source only. A content-rule block suppresses it.

### What a face needs from the backend, whatever the language

1. **Most dashboard data does not travel through FatLine today.** *(2026-11-22, ADR 0023 M2.9b: this section describes the code at acceptance, 2026-11-11, and its line numbers are that tree's. Since ADR 0023 M2.4 `costs`, `usage`, `ps` and `logs` read in-process as the instance's reader; since M2.6 every command that writes to a cluster takes `--plan` and `--confirm`; since M2.7 farcast starts no `kubectl`, plugin or `gcloud`. Built, not walked.)* *(2026-11-24, ADR 0023's M2 walked: M2.6's plans for `connect` and `redeploy`, and M2.7's in-process client, were walked against Google; the reader's reads of `costs`, `usage`, `ps` and `logs` were not, key upload being blocked there.)*
   - *Reached through kubectl:* `costs`, `usage`, `ps` and `logs` read ConfigMaps and workloads through a `kubectl` subprocess authenticated by `gke-gcloud-auth-plugin` ([`costs.go:82`](../../farsight/cli/internal/cli/costs.go), [`usage.go:116`](../../farsight/cli/internal/cli/usage.go), [`ps.go:79`](../../farsight/cli/internal/cli/ps.go), [`logs.go:91`](../../farsight/cli/internal/cli/logs.go)). Each read is an IAM-authenticated request to the provider-run API server, which the provider can log (ADR 0019).
   - *Reached through the tunnel:* only storage state, FatLine status and Shrike's network picture.
   - *Missing entirely:* TechnoCore serves no HTTP, and keeper-fleet state lives only on each device.
2. **No inbound route reaches an application.**
   - FatLine mounts its status probe and one stream handler ([`fatline.go:218-225`](../../fatline/fatline.go)).
   - Behind that handler is a closed, deploy-time list of routes, today `datasphered` and `shrike` ([`fatline/stream.go:28-73`](../../fatline/stream.go)).
   - Application Services are ClusterIP on an assumed port 8080, and their NetworkPolicy admits only same-namespace pods ([`planck/translate/workload.go:285-289`](../../planck/translate/workload.go) and [`:152-157`](../../planck/translate/workload.go)).
3. **No second device can connect.**
   - The public tunnel admits only the operator leaf and keeper leaves ([`fatline/admit.go`](../../fatline/admit.go)).
   - A keeper may open only the routes in `KeeperRoutes`, today the keyholder's ([`fatline.go:59-61`](../../fatline/fatline.go), enforced at [`stream.go:136-141`](../../fatline/stream.go)).
   - `DeviceURI` exists, but nothing issues a device leaf (ADR 0018, line 96).
4. **The CLI is not a GUI back end yet.**
   - *Flows need more than the binary.* `connect`, `kernel deploy`, `storage deploy` and `redeploy` build FarCast's system images from a farcast checkout with the local Go toolchain whenever the instance's registry lacks them ([`fatline.go:262-310`](../../farsight/cli/internal/cli/fatline.go), [`image/compile.go`](../../farsight/cli/internal/image/compile.go); ADR 0007), unless `--fatline-image` names a prebuilt image. Every cluster call also execs `kubectl` and, through it, `gke-gcloud-auth-plugin` from PATH ([`cluster/cluster.go:30-43`](../../farsight/cli/internal/cluster/cluster.go)).
   - *Gates need a terminal.* Under `-o json`, or with stdin not a terminal, every operator gate refuses unless `--yes` is passed, and `--yes` skips it. That covers connect's carrier cost, run's external-access review, release's scope summary and secret deletion ([`connect.go:413-420`](../../farsight/cli/internal/cli/connect.go), [`run.go:713-732`](../../farsight/cli/internal/cli/run.go), [`release.go:416-433`](../../farsight/cli/internal/cli/release.go)). With `--yes`, release returns before it prints what becomes unreadable. Install prints progress only to an interactive or verbose terminal, as prose.

## Decisions

**1. FarSight is one product with one wire contract and a native shell per platform family. Electron is retired as the planned client.**
- *The contract:*
  - FatLine's tunnel: HTTP/2 over mutual TLS 1.3 with ADR 0020's P-256 identities;
  - its stream routes;
  - the read route (follow-up ADR);
  - ADR 0020's enrolment request;
  - the keeper protocol;
  - on macOS, the bundled CLI's JSON (decision 6).
- *The reference implementation:* Go, for every part.
- *The clients:* implementations of the contract, held to it by conformance vectors (decision 7), not by a shared runtime.

**2. Apple first: one Swift/SwiftUI codebase for macOS, iPadOS, iOS and visionOS.**
- *Location:* the code lives in `farsight/client/apple/`, and the Electron scaffold is removed.
- *Package:* logic sits in a local SwiftPM package that builds and tests headlessly.
- *Project:* app targets live in an Xcode project that uses folder-synchronized groups (Xcode 16 and later), so adding a file does not churn the project file. No project generator such as XcodeGen or Tuist is used; a generator would be a tool dependency.
- *Platform-specific code stays in scenes and windows:*
  - The app world map inside one window is the common base (amended below).
  - Where a platform supports several windows (macOS, iPadOS, visionOS), detaching a tile into its own window uses `WindowGroup` and `openWindow`.
  - The iPhone shows one app at a time, and swipes to the neighbour the map places beside it.
  - macOS adds `MenuBarExtra` and `Settings`, and visionOS adds ornaments. Those are confined to their platforms because their availability is (`Window` is macOS 13 and visionOS 26, not iOS; `defaultWindowPlacement` is not available on iPadOS).

*Amended 2026-11-11: the app world map.* The operator chose the base layout from the prototype canvas, over tiling:
- **Nothing is hidden.** Every app, FarCast's own components included, is a panel on one freeform two-dimensional map. The operator never switches apps; the camera flies to where an app is, and a stopped app keeps its place. *(Amended 2026-12-10, below.)*
- **Repos are places.** One Git repository is one namespace and one group, which the operator moves as a unit (amended 2026-11-12, below: a group is a namespace, labelled with its repository). Each instance is its own walled territory, with nothing drawn between instances because nothing runs between them.
- **Connections are drawn and graded by evidence:** counted by FatLine, declared only, refused at the wall, or decided but not built. Lines that cross a wall pass through its gate, so no line suggests a path FatLine does not see.
- **A few panels are live.** Only panels drawn large enough to use are live, a handful at a time; the rest show a last frame, marked as such.
- **FarCast's own components are panels like any app.** Their surfaces are decision 6's native operator surfaces, not web tiles. *(Amended 2026-12-10, below.)*
- **The HUD is Liquid Glass, the map is not.** Instances, alerts, the connection legend, the minimap, the app strip where there is room for it and the jump palette float over the map in glass; the map is content. visionOS has no `glassEffect`, so the HUD falls back to `glassBackgroundEffect` there.
- **App-to-app traffic goes through FatLine** (operator decision, 2026-11-11, to be recorded in its own ADR). Until it is built, the map draws such lines only on an illustrative group, labelled "decided, not built". *(2026-11-24: recorded in [ADR 0022](0022-app-to-app-through-fatline.md), proposed 2026-11-11; nothing of it is built.)*

*Amended 2026-11-12: a group is a namespace, labelled with its repository.* "One Git repository is one namespace and one group" is not what `run` does.
- **Why the old sentence fails.**
  - A namespace is the manifest's name, or `--namespace` ([`run.go:202-205`](../../farsight/cli/internal/cli/run.go)). A repository with several manifests is therefore several namespaces.
  - Two repositories whose manifests share a name land in one namespace. The second run then replaces the first one's egress entries ([`runpolicy.go:35-43`](../../farsight/cli/internal/cli/runpolicy.go)). An application of the same name also reuses the first one's storage scope, and so reads that application's data ([`run.go:449-456`](../../farsight/cli/internal/cli/run.go)).
- **One group per namespace.** The map draws a group for each namespace and labels it with the repository `run` recorded for it.
  - This departs from "repos are places": a repository with several manifests becomes several groups, which the map does not yet move as one unit.
  - Whether groups that share a repository move together is the operator's call.
- **The record stays on the operator's machine.** `run` records the repository, ref, commit and manifest digest on the operator's machine, never in the cluster.
  - The provider already keeps the repository and commit for 400 days, through the fetch and build Job bodies (ADR 0019). A Namespace annotation would add a standing copy, plus another full-body entry in that log. *(2026-11-24, ADR 0023's M2 walked: on GKE 1.36.4 no Job create was in Admin Activity: farcast's server-side applies, sent as YAML, left no entry there. The repository and commit were kept through the build Pods' creates instead: 4 of the 5, the two runs' four builds, each with a body carrying `--context=git://…#<commit>` ([ADR 0019](0019-what-the-cluster-tells-its-provider.md)'s Verification).)*
- **`run` refuses a namespace recorded under another repository.** It refuses unless the operator explicitly says to replace it, and it names both repositories.
- **What this does not catch.** The record belongs to the machine that made it.
  - A deploy from another machine is not caught, and this Mac's map may then label the group with a repository that no longer runs there.
  - A namespace with no record here is accepted by the first `run` from any repository. That covers every namespace deployed before this change, and any whose record was lost with the config directory. Such a group is drawn with its namespace and "repository not recorded on this Mac".
  - The iPhone, iPad and Vision Pro clients never hold the record, so they label groups by namespace only.

*Amended 2026-12-10.* **Nothing that matters is hidden.** Every application is a panel on one freeform map; the camera flies to it, and a stopped one keeps its place. FarCast's own components are not panels. On the map FarCast is each instance's frame: its gates are FatLine's, the spending on its label is TechnoCore's, and one FarCast button in its header carries all four components' states and their most urgent problem at every zoom down to the fold, where the most urgent problem's colour stays in the chip if it is an alert or a component stopped or starting, and lays everything they report over the instance, on the map, as cards as wide as an app's panel that pan and zoom with it, without moving anything. Lines that cross a wall pass through its gate, so no line suggests a path FatLine does not see; a line coming in that FatLine admitted ends just past its IN gate. Shrike's watch and the apps' storage lines are not drawn; their cards say them. *Considered:* the four as panels shown on request in a column along the IN wall, rejected for the resize; a popover or a phone sheet, rejected so the cards keep the map's zoom.

**3. System frameworks only.**
- *Allowed:* SwiftUI, WebKit, Network, Security, CryptoKit, BackgroundTasks, UserNotifications, and WidgetKit or App Intents where used. ADR 0020's enrolment request is a template built with these.
- *Third-party Swift packages:* none. The first one needs an ADR, as the vendored-module count does for Go. That rule covers an update framework such as Sparkle too.
- *Offline check:* with nothing to resolve, the Swift build stays offline, as `check.sh` is today (`GOPROXY=off`).
- *Telemetry:* the app ships no crash reporter and does not use MetricKit.

**4. The guardrails are part of `./check.sh`.**
- *Language settings:*
  - Swift 6 language mode with complete strict concurrency.
  - `-strict-memory-safety`, with its diagnostics promoted to errors.
- *Source gate:* refuses `@unchecked Sendable`, `nonisolated(unsafe)` and `unsafe` outside a reviewed allowlist. Strict memory safety did not flag `@unchecked Sendable` in a test on 2026-11-11, so the gate does that part.
- *Full builds, never `-typecheck`:* Swift reports region-isolation races during SIL, which `-typecheck` never reaches.
- *Tests:* Swift Testing under `swift test` for the package, and `xcodebuild test` for the app on a macOS destination and an iOS simulator.
- *A missing toolchain fails the check,* as a missing `golangci-lint` already does. `./check.sh` therefore requires a Mac with Xcode.

**5. Tiles are WebKit behind an in-app loopback bridge** (the probed path), and each tile reaches only its own application.

- **One store per application.**
  - Each application gets its own `WKWebsiteDataStore`. Its proxy is set before the first load and never changed on a live store.
  - On iPhone, iPad and Vision Pro the store is non-persistent, one per application per launch, unless the operator opts that application in.
  - A persistent store (`forIdentifier:`, macOS 14, iOS 17, visionOS 1) has its directory excluded from backup on every platform, with the exclusion read back. Otherwise application plaintext in cookies, storage and caches would reach a backup.
  - `farcast release` and device removal call `removeDataStore(forIdentifier:)` for every store of that instance.
- **The bridge.**
  - `proxyConfigurations` points at a Network.framework HTTP CONNECT listener on 127.0.0.1, with failover off.
  - Each store gets its own proxy credential (random, at least 128 bits, compared in constant time).
  - The bridge binds that credential to exactly one authority, `<app>.localhost`, and refuses any other CONNECT on it with 403.
- **Where authorities come from.**
  - They come from the tile registry, never from page input.
  - No authority maps to a system route (`datasphered`, `shrike`, the planned `allthing`, the keyholder), and an application name that collides with a system route name is refused.
- **Origins.** An application's origin is `http://<app>.localhost`, never `127.0.0.1`.
- **The hop to FatLine.**
  - The bridge carries each CONNECT over one mutual-TLS session, using URLSession or Network.framework with a P-256 identity (ADR 0020).
  - The application's name rides inside the tunnel as the CONNECT authority, never as SNI. Per-app SNI would show the network and the provider which applications exist and which tile is in use.
  - The bridge never presents the operator leaf or a keeper leaf. It presents a leaf that FatLine admits to tile routes only, which the device-leaf ADR defines. Until that leaf exists, the bridge reaches only local test servers (decision 9).
- **Hardening.**
  - `isFraudulentWebsiteWarningEnabled = false`.
  - Each store's content rule list blocks every load except to its own `<app>.localhost`, which also stops DNS prefetch.
  - WebRTC is removed at document start in every frame by a user script. That is best effort: a page can try to reach a fresh realm, which the tile gate attacks (Verification). It stays only until WebKit gains a public switch.
  - No `WKURLSchemeHandler` for application content.
- **Navigation and UI delegates deny by default.**
  - No popup web views are created.
  - Nothing is handed to the system browser or `openURL`.
  - A navigation to anything but the tile's own `<app>.localhost` is cancelled. That also keeps app and universal links from opening.
  - Non-http schemes are refused.
  - Downloads are refused.
  - Camera, microphone, location and file-picker requests need an explicit operator grant per application.
- **No "all traffic goes through FatLine" claim** until each platform family's packet capture shows zero direct egress (Verification). Until then, FarSight's documentation lists which channels are proven.
- **FatLine's half,** how a route reaches an application, is the tile-ingress ADR. That ADR must:
  - carry the tile's application identity to FatLine, so admission does not rest on the client's whole authority;
  - keep FatLine copy-only on hostile bytes ([`fatline/stream.go:97-103`](../../fatline/stream.go));
  - amend ADR 0005's closed route list and Planck's NetworkPolicy.

**6. Operator surfaces are native SwiftUI; application UIs are web tiles.**

The dashboard, the install wizard, connect and release, keeper custody, and seal/unseal are SwiftUI views over JSON. The dashboard covers expected, confirmed and limit cost, applications, seal state and the keeper fleet. Native views are also what can feed a menu-bar status, a widget or a cost notification, which is the host integration the brief asks for. Native operator surfaces meet VoiceOver and Dynamic Type from the first build. Localisation is deferred.

**On macOS, the app bundles the Go `farcast` binary and drives it.**
- *What goes through it:* every flow that holds cloud credentials, the CA key or the keyring. That covers install, connect, release, run, redeploy, storage deploy and key operations, secrets, keeper enrolment and kernel deploy. Those flows keep one implementation, the one already walked, once the CLI has the three things below.
- **The CLI gains a consent protocol.**
  - *The plan step:* every command with an operator gate gains a `--plan` step. It emits, as JSON, the same facts the interactive prompt prints, and changes nothing. The facts are: cost and carrier figures, declared egress, release scope with what becomes unreadable, and the keepers it cannot reach.
  - *The digest:* the plan carries a digest, and the executing call accepts only `--confirm <digest>`. The CLI refuses if the facts changed, so what the operator saw is what runs. Run's plan binds the commit and manifest digest the in-instance fetch read.
  - *No bare `--yes`:* the shell renders the plan natively and never passes `--yes` on the operator's behalf.
  - *Progress:* long-running commands emit progress as newline-delimited JSON events on a separate stream.
  - *Vectors:* plan, progress and error shapes get golden vectors (Verification).
  - *(2026-11-17: [ADR 0023](0023-one-download-farcast.md) M2.6, built 2026-11-16 to 2026-11-17 and not walked, built the plan step and the digest for the eleven commands that write to a cluster, a scope ADR 0023 decision 8 widened to `kernel confirm` and `kernel meter`, which have no gate. `run`'s plan binds the commit and the manifest digest the in-instance read reported, through two plans: confirming the first runs the read and prints the second. The gated commands that write only to Google or to this machine, `install` and `release` among them, wait for step 3, so a release's scope and the keepers it cannot reach are not yet plan facts. Progress events are not built. Plan and error vectors exist in Go, `farsight/cli/internal/cli/testdata/plan/`, and FarSightKit decodes none of them until step 7.1.)* *(2026-11-24, ADR 0023's M2 walked: `connect`'s and `redeploy`'s plan and `--confirm` were walked from a terminal against Google; there the reader plans were refused `credential_missing`, and no reader plan's `--confirm` is walked.)* *(2026-12-04, ADR 0024's M3b.8, built offline, not walked: `kernel confirm` and `kernel meter` now ask in a terminal and open the writer only after the yes; `--yes` is their consent, so a scheduled `kernel confirm` passes it, and with neither a terminal nor an answer (`--yes`, or `--plan` and then `--confirm`) they are refused; `kernel meter`'s report and no-op and `kernel confirm`'s empty window ask nothing.)* *(2026-12-06, ADR 0024's M3b.9, built offline, not walked: `toolchain`, which writes only to Google and this machine's record, now asks in a terminal before it mirrors, and `--yes` is its consent; with neither it is refused, and its report and its refusal of a tag, with the tag's digest, ask nothing. It has no `--plan` or `--confirm`, so it joins the gated commands above that wait for step 3 [inf]. On a record that names no image registry, the plans of a first `connect` and a resume, of `redeploy`, of `kernel deploy` and of `storage deploy` now plan the registry's creation, after consent, where `--plan` refused them, and a reconnect's plan binds no registry facts; one plan vector was added, for the first.)* *(2026-12-14, ADR 0024's M3b.10, built offline, not walked: `storage cp`'s upload and `secret set`, which write only to Google and this machine, now ask, `secret set` on the controlling terminal, and `--yes` is their consent; with neither they are refused. They have no `--plan` or `--confirm`, so they join the gated commands above that wait for step 3 [inf]. Every `storage rm` that finds an object now asks too, and `storage rm`, `secret rm`, `storage key rekey` and `release` open the writer only after their question or `--yes`; no plan vector changed.)* *(2026-12-16, ADR 0024's M3b.11, built offline, not walked: `storage ls`, `storage usage` and `secret ls` now take `--yes`, and `storage cp`'s `--yes` covers a download, which reads the bucket as the instance's writer where its reader may not read it; with no reader that may, they are refused without it. They have no `--plan` or `--confirm`, so a shell that never passes `--yes` reads storage as the reader alone [inf]. Where no reader may read the bucket, `storage rm` and `storage key rekey` ask a first question before the writer reads it. `reader grant`'s plan gains the reader's grants at Google as facts, bound into its digest and never covered by `--yes`; one plan vector was added, for a first `connect` whose reader is not yet verified, and `reader grant`'s was regenerated.)* *(2026-12-21, ADR 0024's M3b install walk: walked on the certificate route: `toolchain`, `storage cp`'s upload, `secret set`, `storage rm` and `secret rm` under `--yes`, `storage ls`, `storage usage` and `secret ls` as the reader without it, and `reader grant`'s plan, its grants applied under `--confirm`; `kernel confirm`, `kernel meter` and the questions of `storage rm` and `secret rm` were not walked.)* *(2026-12-25, W5b built, offline: for an install the app is to confirm one plan with one digest, not a plan for each command. `farcast install --plan` is of every part of a FarCast that is still missing, the load balancer, the reader's grants and the keyholder's grant on the bucket among them, and `install --confirm <digest>` makes them all ([the install wizard's design](../design/install-wizard-design.md), §5.14). The app does not do it yet: it decodes an install's result and progress events and the listing's missing parts, reads no plan and does not run `install`.)* *(2026-12-25, W5c built, offline, by the operator's answer of that day: that one plan also holds the opening of the storage, as the fact `unseal`, so the one yes sends the working keys from the machine to the keyholder too. A yes to the same plan at a terminal does the same.)* *(2026-12-30, the wizard's W10.10, offline: the app's core reads the plans of `install`, of its abandon and of `release`. It refuses a plan that states anything it does not know, or anything that was not asked for, since one yes covers all of it. The window that shows them is W11's.)*
- **The CLI's environment is explicit.**
  - *What the flows need:* image builds need a farcast checkout and the Go toolchain (Context, item 4), and cluster calls need `kubectl` and `gke-gcloud-auth-plugin`, which authenticates through `gcloud`'s user session as whichever gcloud configuration is active (corrected 2026-11-12). A Finder- or Dock-launched app inherits launchd's minimal PATH. *(2026-11-18: since [ADR 0023](0023-one-download-farcast.md) M2.7, built 2026-11-18 to 2026-11-19 and not walked, cluster calls need none of `kubectl`, the plugin or `gcloud`: `farcast` starts none of them.)* *(2026-11-24, ADR 0023's M2 walked: walked from a shell with none of them, nor Go.)*
  - *How the shell provides it:* it records the operator's checkout and each tool's absolute path once, confirmed in Settings, and passes `--source` and an explicit PATH to every invocation. Any PATH it guessed would be a binary-planting surface in a credential-holding process. *(2026-12-25: until 7.1 the app may offer the copies of `farcast` it finds in a fixed list of places, decision 9 as amended that day. It only looks whether they are there. It picks none, and runs none before the operator picks it and presses Check, so it still guesses nothing.)* *(Amended 2026-11-12:* every invocation, writes included, runs `kubectl` as the instance's pinned gcloud account, under the identity rules of the Connected-view amendment in decision 9. A work identity does more harm in a write than in a read.) *(2026-11-15: [ADR 0023](0023-one-download-farcast.md) M2.4 retired the pin before it reached the writes, which still run kubectl as the active gcloud configuration. ADR 0023 is to move them to the stored installer service account, one per project, from M2.5 for their reads and M2.7 for their applies, and to an identity bound to the instance only at M3b.)* *(2026-11-15: ADR 0023 M2.5, built that day, did so for their reads and for the storage key pin's create and replace: they run in-process as the installer service account, whose token is project-wide. Every apply still runs kubectl as the active gcloud configuration until M2.7. Not yet walked against Google.)* *(2026-11-18: ADR 0023 M2.7, built 2026-11-18 to 2026-11-19 and not walked, moved the applies too: every apply runs in-process, a forced server-side apply as the installer service account. No command runs kubectl or acts as a gcloud configuration, so the explicit environment needs no tool path for them.)* *(2026-11-24, ADR 0023's M2 walked: the writes' reads and forced applies ran in-process as the installer service account against Google, from a shell with no `kubectl`, plugin or `gcloud`.)* *(2026-12-21, ADR 0024's M3b install walk: on the certificate route the writes ran as the instance's own writer account, impersonated by this machine's federated writer.)*
  - *What remains untrue:* "one app, one download" (AGENTS.md:33) is not yet true on macOS. Shipping prebuilt, signed system images instead would amend ADR 0007 and needs its own ADR. *(2026-11-13: that ADR is [ADR 0023](0023-one-download-farcast.md), accepted that day. It changes this decision as its milestones land: M0 builds the environment of every `kubectl` call, with `KUBERC=off`; M1 takes the checkout and Go out of the explicit environment, which changes Verification 4's no-checkout case, and the skew guard stays; M2 gives every command that writes to a cluster `--plan` and `--confirm`, and takes `kubectl`, the plugin and `gcloud` out where service-account keys are allowed; M5 is to make macOS one download, once ADR 0023's probes pass. Until each lands, this decision describes the code. M0 and M1 were built 2026-11-13, and M1 was walked 2026-11-14. With M1 the skew guard was built for FarCast's own components: a farcast that carries them replaces an image another farcast version deployed only with an explicit `--embedded`, never implied by `--yes`, and the refusal names both farcast versions and both Go versions. A farcast built from source carries none, so the guard does not apply to it: it compiles after its build confirmation, which `--yes` answers. M2 and M5 are not yet built.)* *(2026-11-17: M2 is begun. Its M2.1 to M2.6 are built, 2026-11-14 to 2026-11-17, and not walked, M2.6 giving every command that writes to a cluster `--plan` and `--confirm`; the rest of M2 and all of M5 are not built.)* *(2026-11-18: M2.1 to M2.7 are built, 2026-11-14 to 2026-11-19, and not walked. M2.7 takes `kubectl`, the plugin and `gcloud` out: `farcast` starts none of them. The reader's cluster reads still need a key upload the organization allows, and the writes the installer's key. M2.8, M2.9 and all of M5 are not built.)* *(2026-11-20: M2.1 to M2.8 are built, 2026-11-14 to 2026-11-20, and not walked. M2.8 gives `git-credential set` and `rm` `--plan` and `--confirm`, so all fourteen commands that write to a cluster take them, and `build`'s plan reads the cluster as the reader. The bucket and push grants name the ServiceAccount's uid, [unverified] until the M2 walk; `storage deploy --grant-bucket` applies the bucket grant under consent, and the push grant stays printed. M2.9 and all of M5 are not built.)* *(2026-11-22: ADR 0023's M2 is built, M2.1 to M2.8 2026-11-14 to 2026-11-20, M2.9a 2026-11-20 and M2.9b 2026-11-22, and not walked beyond the probe walk of 2026-11-16. M2.9a removed `farcast migrate`, so thirteen commands that write to a cluster take `--plan` and `--confirm`. M2.9b swept the records and wrote the runbook of M2's billable walk, [adr-0023-m2-walk.md](../runbooks/adr-0023-m2-walk.md), which has not run. All of M5 is not built.)* *(2026-11-24, ADR 0023's M2 walked: M2's billable walk ran 2026-11-24: a release farcast installed, ran and released an instance from a shell with no `kubectl`, plugin, `gcloud` or Go, its writes as the installer; the reader's cluster reads are not walked, key upload being blocked there. The bucket and push grants' uid member is accepted and honoured. All of M5 is not built.)*
- **One CLI, one state.**
  - *Sandbox and distribution:* the app is not App Sandboxed. It is distributed with Developer ID, outside the Mac App Store.
  - *Shared state:* its bundled CLI resolves the same config directory and keyring lock as a terminal `farcast`, and the app offers to put that binary on PATH so there is one. *(2026-12-30, built offline: `farcast` also keeps a lock of its own for each instance's name. `install`, its abandon and `release` hold it from the human's answer to their end, whichever program started them, and a second one is refused with `run_in_progress`. `farcast instances` says of each instance and pending install whether one is at work, `busy`. On a system without such a lock, as on Windows, only the looks at the record are left.)*
  - *Version skew:*
    - System images are tagged with the deploying CLI's version ([`fatline.go:155`](../../farsight/cli/internal/cli/fatline.go)), so a bundled CLI and a terminal CLI would redeploy each other's components.
    - A system-component deploy therefore records the deploying CLI version in instance metadata.
    - The CLI refuses to redeploy over a different version without an explicit flag, and names both versions.
- **Background surfaces wait for the read route.** The menu bar, widgets and notifications read only the read route through FatLine, and do not exist until it does. They never poll through the bundled CLI. CLI-backed reads happen on operator action only, because each one is a provider-loggable API-server request (Context, item 1). (`farcast instances`, which reads only files on the Mac, also runs at launch: decision 9, amended 2026-11-12.)

**iPhone, iPad and Vision Pro are thin clients.**
- They never hold cloud credentials, the CA key or the keyring (ADR 0018's thin device), so the install wizard is macOS-only.
- They reach the instance through FatLine with a device leaf and read the read route. Until both exist, they run against fixtures.

**The read route must survive a cost shutdown.** It must be served from a tier a cost shutdown spares: kernel or system, ADR 0009 decision 6. The follow-up ADR chooses and justifies which, weighing that ADR 0009 decision 3 keeps the kernel deliberately small. Otherwise the dashboard vanishes exactly when the operator needs it. The follow-up ADRs also:
- name the tier of the 7.2 server and of the read route;
- add each standing Pod as a line in the instance floor ([`floor.go`](../../farsight/cli/internal/cli/floor.go)) and in the kernel's meter;
- state the change to the floor before anything is deployed.

**7. There is no shared runtime core; there is a shared contract with conformance vectors.**
- *What the Go tests emit:* golden vectors. That covers ADR 0020's P-256 PKI fixture and enrolment requests, the wire JSON of every read surface, the CLI's plan, progress, result and error shapes, and keeper ledger and budget cases.
- *Who consumes them:* each client's tests. That is how independent implementations stay in step without a Go runtime in every app.
- *Two questions are left open for 7.5.*
  - **How the iOS keeper's device side is built.**
    - *Preferred:* Swift against the vectors. That keeps one language under Swift 6's checks, signing directly with the Secure Enclave.
    - *Fallback:* the Go keeper as a c-archive. Probed on 2026-11-11, it builds and links for iOS. For visionOS it links only unofficially, with the `xros` clang as the C compiler, and was never run.
    - *gomobile is not an option:* it has no visionOS target.
  - **Whether the keeper and the viewer are one app or two.** If they are one, the tile bridge shares a process with the keeper leaf, and decision 5's rule that the bridge never presents a keeper leaf is enforced in code and tested.

**8. Android and Windows are decided when they start, from evidence already recorded.**
- **Android:** Kotlin/Compose, or Skip Fuse to reuse the SwiftUI code. Either way, the WebView is configured to opt out of Safe Browsing and metrics.
  - *Google's developer-verification rule:* since 2026-09-30 it is enforced for installs from seven listed stores in Brazil, Indonesia, Singapore and Thailand, and sideloads and ADB are not affected.
  - *2027:* Google plans to extend it to all apps on certified devices. After that, an unregistered app cannot be updated without the advanced flow or ADB.
- **Windows:** WinUI 3 with WebView2, or a bundled-Chromium shell. Privacy argues both ways:
  - *Against WebView2:* it collects "required" diagnostic data regardless of the Windows setting, and its Evergreen runtime updates itself from Microsoft unless the app ships a Fixed Version runtime.
  - *For Electron:* its browser process returns no Safe Browsing service, component updater, variations or metrics service. Its Hunspell download must be disabled or redirected.

  Swift on Windows is not a UI option today.
- **Either way,** whatever is chosen implements the same contract and passes the same vectors.

**9. FarSight moves ahead of AllThing.** The order:
1. **The Apple shell prototype, against fixtures.** Fixtures come from `farcast … -o json`. It covers the app world map, the dashboard and the wizard, with no backend change. *Begun 2026-11-11:* the map, its HUD and the core apps' first surfaces run on macOS and the iPad simulator. Their fixture is the prototype canvas's illustrative world, because no CLI command yet reports apps by namespace with the repository `run` recorded, or graded connections; fixtures move to CLI output as commands gain those fields. The wizard is not started. A read-only Connected view on macOS follows it (amended below).
2. **ADR 0020 implemented,** and Phase 5 Session A walked again. *Implemented 2026-11-13; the re-walk is owed.*
3. **The CLI's consent protocol and explicit environment** (decision 6), walked from a terminal. *(2026-11-17: partly built, not walked. [ADR 0023](0023-one-download-farcast.md) M2.6 gives the eleven commands that write to a cluster `--plan` and `--confirm <digest>`. The commands that write only to Google or to this machine, and the progress events, are not built.)* *(2026-11-24, ADR 0023's M2 walked: `connect`'s and `redeploy`'s `--plan` and `--confirm` were walked from a terminal against Google, with the reader plans' refusals on [B] and `storage deploy --grant-bucket`'s terminal question; no reader plan's `--confirm` is walked.)* *(2026-12-24, [the install wizard's design](../design/install-wizard-design.md), its W4 and W5, built offline: `install` and `install --abandon` take `--plan` and `--confirm <digest>`, and `--events`, with `-o json`, writes the phases of a run to stderr as lines of JSON. Nothing of it has run against Google.)* *(2026-12-25, its W7, built offline: `release` takes `--plan` and `--confirm <digest>` too, and its scope and the keepers it cannot reach are plan facts.)* *(2026-12-27, [the install's terminal walk](../runbooks/install-wizard-terminal-walk.md): `release --plan`, and its `--confirm` with `--events`, ran against Google. The plans and confirms of `install` and of its abandon, and their events, did not.)*
4. **7.1, the macOS shell** driving the bundled CLI, with the tile bridge tested against local servers.
5. **The tile-ingress ADR, with the device-leaf ADR or after it** (amended below), then 7.3: tiles reach real applications, behind the packet-capture gate. Device-leaf enrolment first gains a CLI consumer that is walked end to end before a GUI depends on it, per PLAN principle 3.
6. **The read-route ADR** (amended below), then 7.2. The read route first gains a CLI consumer that is walked end to end before a GUI depends on it, per PLAN principle 3. The FarSight server keeps the tile registry, sessions and layout state.
7. **The iPadOS, iOS and visionOS thin clients,** then the 7.5 keeper.
8. **Phase 6, AllThing.** Its chat endpoint lands on the 7.2 server, and its chat is an ordinary web tile.

*Amended 2026-12-22: AllThing starts beside FarSight.* By the operator's choice, the steps of Phase 6 that need nothing from FarSight may be built while the install wizard is. The first two, 6.0 and 6.1 ([ADR 0025](0025-allthing-depths-and-scheduled-windows.md), accepted 2026-12-22), start no GPU. AllThing's chat tile keeps its place, after the server of step 6.

*Amended 2026-11-12: a read-only Connected view on macOS comes before 7.1.* The operator brought it forward, after a review of what the map needs against what an instance holds.
- **What it is.** When the operator presses Refresh, the macOS app runs the operator's own `farcast` and draws what comes back. Anything that changes an instance still waits for step 3 and 7.1. On iPhone, iPad and Vision Pro the app keeps the fixture until those devices have a device leaf and the read route (decision 6).
- **Two new read-only commands.** `farcast instances` and `farcast world <instance>` were added on 2026-11-12, with their golden vectors, before the app used them. They are the one CLI change ahead of step 3.
- **Reads only. Nothing the provider can see happens except on the operator's action.**
  - The app runs exactly three commands: `farcast version`, `farcast instances` and `farcast world <instance>`.
  - Their flags are fixed in code. The one argument, an instance name, must be a name `instances` returned, and a test proves nothing else can be run.
  - `version` and `instances` read only files on the Mac and run at launch. `world` runs only when the operator asks. *(2026-12-30, the wizard's W10.14, offline, not in a window yet: once also by itself, after an install the operator confirmed that made every part and whose result does not say that the storage is open, and when they go on with an install that has all its parts. The operator's own act stands before each, and it sends what a Refresh sends.)*
  - Nothing runs on a timer. The menu bar, widgets and notifications still wait for the read route (decision 6).
- **The installed CLI, until 7.1.** This is a temporary departure from decision 6's bundled `farcast`, and it ends with 7.1.
  - Until the app bundles `farcast`, it runs the copy at an absolute path the operator confirms in Settings.
  - It refuses to read when `farcast version` names a different commit from the app's own build.
  - The app's own commit is written into its Info.plist at build time (`FARCAST_COMMIT`). A build without it, such as one from Xcode's Run button, reads nothing.
  - *What it gives up.* The bundled binary is covered by the app's signature. The installed one is whatever sits at that path, and a binary reports its own commit, so the check catches version skew, not a replaced binary. The installed copy is trusted exactly as a terminal `farcast` is: that adds no exposure the terminal does not already have, and removes none.
- **An explicit environment.**
  - The app records the absolute paths of `farcast`, `kubectl`, `gke-gcloud-auth-plugin` and `gcloud`, and the farcast and gcloud configuration directories, confirmed once in Settings.
  - The child process gets an environment built from an allowlist:
    - `HOME`, `TMPDIR` and the locale (`LANG`, `LC_*`) from the app;
    - `PATH`, made of the recorded tools' directories followed by the system's own read-only directories (`/usr/bin:/bin:/usr/sbin:/sbin`, on the sealed system volume). The CLI runs `kubectl` by bare name; the instance kubeconfig names the plugin by bare name; the plugin runs `gcloud` by bare name; and `gcloud` is a shell script that needs the system's utilities and finds its Python on `PATH`;
    - `CLOUDSDK_CONFIG`, set to the confirmed gcloud directory: the directory the CLI's identity guard reads and hands to `kubectl`.

    `--config` names the config directory, and stdin is closed. *(2026-12-30: stdin is the null device, which is open and at its end.)*
  - It inherits nothing else from the app: not its `PATH`, and none of its `CLOUDSDK_*` variables, `KUBECONFIG`, `FARCAST_CONFIG_HOME`, proxy settings or `GOOGLE_APPLICATION_CREDENTIALS`.
  - *(2026-11-15: [ADR 0023](0023-one-download-farcast.md) M2.4 shrank it. The three commands the app runs start no other program, so Settings record two paths, `farcast` and the farcast configuration directory. The child's environment is `HOME`, `TMPDIR`, `LANG` and `LC_*`, and `PATH` of the system's own directories alone, `/usr/bin:/bin:/usr/sbin:/sbin`. No `CLOUDSDK_*` variable is set, and `GODEBUG` is dropped with the rest. Settings saved by an earlier build load as the two paths.)*
- **The cloud identity is pinned.** *(2026-11-13: [ADR 0023](0023-one-download-farcast.md), accepted that day, retires this at its M2. `farcast` then mints the cluster token itself and `world` reads as a read-only service account. `instances pin-gcloud` and the `auth_tool_missing`, `gcloud_signed_out` and `gcloud_mismatch` kinds go, and "reads never open the CA key" below is extended to "reads never mint an admin token". From M3b the device key impersonates the reader. Verification 5's gcloud, plugin and `kubectl` cases change with it. Until M2 lands, every read runs as described here.)* *(2026-11-15: retired by ADR 0023 M2.4. `world` reads the cluster in-process as the instance's reader service account, and so do `ps`, `costs`, `usage` and `logs`; `instances pin-gcloud` is a usage error; and the `kubectl_missing`, `kubectl_failed`, `auth_tool_missing`, `gcloud_signed_out` and `gcloud_mismatch` kinds are retired, never to be reused. "Reads never mint an admin token" holds for the cluster reads of those five commands, tested by `TestWorldNeverOpensAWriterCredential` and `TestReadCommandsPresentOnlyTheReaderToken`. It does not yet hold for the commands that write, whose reads run kubectl as the active gcloud configuration until ADR 0023 M2.5 and as the installer key from then, nor for `storage ls`, `storage usage`, `storage cp`'s downloads and `secret ls`, which use the installer key until M3b. That GKE's DNS endpoint accepts the reader's token is not walked. The bullets below describe the code until M2.4.)* *(2026-11-15: since ADR 0023 M2.5, built that day, the commands that write read the cluster as the installer key, in-process, as the M2.4 note foresaw, and so mint its token; the app runs none of them. Their applies still run kubectl as the active gcloud configuration until M2.7. Not walked.)* *(2026-11-16: ADR 0023's [probe walk](../runbooks/adr-0023-m2-probe-walk.md) found that GKE's DNS endpoint refuses farcast's cluster token, scoped to `userinfo.email` alone. So at 2482810 `world`'s cluster reads, and the writing commands', are refused against GKE. A fix built later that day, and not walked, mints with `cloud-platform` and `userinfo.email`, so a leaked cluster token works for every Google API the account's IAM allows, not only the cluster. The reader itself was not walked: the walk's organization blocked key upload.)* *(2026-11-18, ADR 0023 M2.7, built, not walked: the applies run in-process as the installer key too, so no command runs kubectl. "Reads never mint an admin token" gains one more exception: `migrate --plan` reads as the writer, because it lists Secrets' metadata, which the reader is never granted. ADR 0023 M5's broker is to keep `migrate` terminal-only, or issue a writer token to that one plan.)* *(2026-11-22: ADR 0023 M2.9a, built 2026-11-20 and not walked, removed `migrate`, and with it the M2.7 note's exception. Under `--plan` and `--confirm` no plan reads the cluster as the installer, and no `--plan` mints the installer's cluster token; an interactive or `--yes` run still makes a plan's reads as the installer, and the plans' Google reads (the registry lookups, and since M2.8 the project number and the bucket's or repository's IAM policy) keep the installer's key until M3b. M5's broker has no `migrate` to keep terminal-only.)* *(2026-11-24, ADR 0023's M2 walked: the writing commands' in-process reads and applies as the installer's key, with `cloud-platform` and `userinfo.email`, were walked against Google; `world`'s cluster reads as the reader were refused `credential_missing`, key upload being blocked there.)* *(2026-12-16, [ADR 0024](0024-paste-the-certificate.md)'s M3b.11, built offline, not walked: the plans' Google reads, and `storage ls`, `storage usage`, `storage cp`'s downloads and `secret ls`, now run as the instance's reader, once `farcast reader grant` has granted it the instance's registry and bucket, and are otherwise not made or refused, so before consent no plan and no read command mints the installer's key; under `--yes`, and after the yes of a run whose plan the writer reads, they are the writer's. A plan's project number is the record's.)* *(2026-12-21, ADR 0024's M3b install walk: walked so on the certificate route from the CLI, the reader federated; the app was not walked.)*
  - *How the plugin chooses an identity.* The auth plugin authenticates as whichever gcloud configuration is active (*Sentences corrected*, below). Before it asks gcloud, it returns `CLOUDSDK_AUTH_ACCESS_TOKEN` if that is set, or an unexpired token from its cache. That cache is keyed by the current context of the kubeconfig in `KUBECONFIG` (or `~/.kube/config`), not by account. It is not keyed by the `--kubeconfig` that kubectl was given either.
  - *What the instance records.* Each instance records the gcloud account it is read as.
    - The operator pins it once from a terminal, with `farcast instances pin-gcloud`, which refuses an account that no gcloud configuration pairs with the instance's project. The app shows only whether an account is pinned. The account itself stays in the instance's record and the terminal, so it never reaches the app's output or a captured listing.
    - It is never taken from whatever happens to be active.
  - *How every read runs.*
    - The CLI chooses a gcloud configuration whose account is the recorded one and whose project is the instance's. It never consults the active configuration. It reads gcloud's configuration files to choose, without running gcloud (ADR 0007).
    - `kubectl` runs with `KUBECONFIG` naming the instance's own kubeconfig, so the plugin's cache is keyed by the instance's own context.
    - It runs with `CLOUDSDK_ACTIVE_CONFIG_NAME` naming the chosen configuration, and with `CLOUDSDK_CONFIG` naming the directory the CLI read.
  - *Variables that never reach it:* `CLOUDSDK_AUTH_ACCESS_TOKEN`, `CLOUDSDK_CORE_ACCOUNT`, every other `CLOUDSDK_*` variable except the two the CLI sets, and `GOOGLE_APPLICATION_CREDENTIALS`.
  - *Refusal.* A read is refused before `kubectl` runs in three cases: the instance has no recorded account, no configuration matches, or the project is unrecorded. A Refresh never reads as a work identity that happens to be active.
  - *What remains.* A token the plugin cached within the hour for this instance's own context is reused, whichever account minted it. That needs `kubectl` to have run against this instance's kubeconfig under another account.
- **Reads never open the CA key or the storage keyring.** `instances` and `world` open neither. A test runs them against a config directory where both are unreadable.
  - Today `storage state` and the tunnel reads open the CA key, and `storage state` also opens the keyring. Those commands keep their behaviour.
  - `world` therefore cannot use today's tunnel opener (`usagenet.go:36-45`), which loads every mTLS file, `ca.key` included, through `LoadInstanceMTLS` (`config/instance.go:862-880`).
  - It gets an opener that reads only the CA certificate and the operator's client certificate and key, which is all `clientIdentity` uses (`connect.go:514-526`).
- **The contract has vectors.**
  - Every JSON shape the app decodes has a golden vector, errors included (decision 7, Verification 4). `go test` checks the vector against the CLI, and FarSightKit's tests decode it.
  - Errors carry a stable kind, so the map can tell "no tunnel", "no kernel", "version skew" and "signed out of gcloud" apart without parsing prose. *(2026-11-15: since ADR 0023 M2.4 the cluster's kinds are the reader's, such as "credential missing", "credential refused" and "forbidden"; "signed out of gcloud" is retired.)*
- **Walked before it is relied on.**
  - `farcast world` is walked end to end from a terminal before the app depends on it (PLAN principle 3).
  - The app's first read of a live instance follows a rehearsal that costs nothing, against a local FatLine and Shrike and a fake `kubectl`. *(2026-11-15: since ADR 0023 M2.4 the rehearsal's cluster is a local API server and token endpoint, with no fake tool. Its Part R was walked 2026-11-12 against the old rig, and is not yet walked against this one.)*
- **No standing cost.** A Refresh adds no standing cost and never runs `connect`. Its tunnel reads ride the carrier the instance already pays for. Without one, the counted lines are drawn as "no tunnel".
- **Honest drawing.**
  - A live map never shows the fixture's illustrative groups, apps or planned lines.
  - Spending is drawn as the kernel reports it, and is never recomputed in the app.
    - The accrued figure that enforcement compares against the kernel's own limit, at the kernel's level, is shown split. `confirmed` covers each closed window, with its date, or says "no confirmation yet". `expected` covers the open window.
    - The two are never shown as one undifferentiated total (ADR 0009 decision 4).
    - Beside them is what the meter does not see.
  - A counted line is labelled as a floor (ADR 0015), counted by one FatLine replica since it started, and the map names that replica (ADR 0022 decision 9).
  - Each instance shows when it was read. A section that could not be read says so instead of disappearing.
- **What a Refresh tells the provider and the network.**
  - Before `kubectl` runs, gcloud may refresh the account's access token at Google's OAuth endpoint. That tells Google the account, the time and the source address. gcloud may also run its own daily update check.
  - The `kubectl` reads go to the provider's API server, which terminates TLS. Data Access audit is off by default, but any parent folder or organisation can force it on. Where it is on, it records each get and list: caller, object, namespace, source address, user agent and time (ADR 0019). The objects read are in the provider's etcd already.
  - The Mac's resolver sees the control plane's `*.gke.goog` name (ADR 0004).
  - The tunnel reads show the provider the source address, the timing, the sizes and the SNI that names the instance, and nothing of their content.
  - That is why a read happens only when the operator asks for one.
  - *(2026-11-15: since ADR 0023 M2.4 no gcloud runs. Instead `farcast` mints the reader's token in memory at Google's token endpoint, `oauth2.googleapis.com`, on every Refresh, since each command is one process. That tells Google the reader's account, the time and the source address, so Google can time each Refresh and records each key's last use (inferred). The cluster reads go to the API server as before, as the reader, with the user agent `farcast`. None of it is walked.)* *(2026-11-16: at 2482810 GKE's DNS endpoint refuses the token farcast minted, scoped to `userinfo.email` alone (ADR 0023's [probe walk](../runbooks/adr-0023-m2-probe-walk.md)), so there a Refresh reads no cluster section from GKE. A fix built later that day mints the reader's token with `cloud-platform` and `userinfo.email`. Each mint's assertion now names both scopes, and a leaked token works for every Google API the reader's IAM allows, not only the cluster. It is not walked.)* *(2026-12-17, [ADR 0024](0024-paste-the-certificate.md)'s M3b.12, built offline, not walked: on the certificate route, whose records only tests make until M3b.14, a Refresh mints nothing at Google's token endpoint: since M3b.7 it makes one mTLS exchange at Google's STS, presenting the reader's leaf, and impersonates the reader at IAM Credentials, and since M3b.12 it impersonates the reader once more and lists the instance's pool's providers at IAM's API. So Google learns the leaf, the reader's account, the Mac's address and the time of each Refresh, and that the reader read its pool's providers [inf]; the document keeps only counts. On the uploaded-key route nothing is new. The app's Settings say so, but name neither the leaf's stable ID nor, on the uploaded-key route, that Google can time each Refresh (`docs/backlog.md` B40).)* *(2026-12-19, [ADR 0024](0024-paste-the-certificate.md)'s M3b.14, built offline, not walked: `install` now writes certificate-route records, so a Refresh of an instance it makes is the one this note describes [inf].)* *(2026-12-21, ADR 0024's M3b install walk: the `world` a Refresh runs was walked from the CLI on the certificate route, its identity section listing the pool's providers as the federated reader; the app's Refresh was not walked.)*

*Amended 2026-12-25: until 7.1 the app may also run the install and `release`.* The operator answered the two questions behind it on 2026-12-21 and 2026-12-22, Q1 and Q12 of [the install wizard's design](../design/install-wizard-design.md). None of it is built in the app: the runs come with the design's W10, the window with its W11. *(2026-12-30: W10 is built, offline, not walked. No window of the app starts any of these runs before W11.)*
- **Why now.** The Connected view could only read, and everything that changes an instance waited for step 3 and 7.1. The wizard is worth having before `farcast` ships inside the app, and on a Mac it runs the same `farcast` a terminal does.
- **What it may run beside the three reading commands.** Each line is fixed in code, and a test is to prove that nothing else can be run. *(2026-12-30, W10.8, offline: the lines stand in one file, `farsight/cli/internal/cli/testdata/app/argv.json`. A Go test runs each against pretended services, and another refuses any flag outside a list that has no `--yes`. The app's own list is held to the same file. Since W10.19 one part of the app, `CLIOperator`, holds the rules below whatever a screen asks for, with one table of what each line may name.)*
  - Local, or enrolment: `install --check`, alone and with the operator's choices; `install --setup-only`, for a project the operator names or a new one, and the same again to show the setup once more; and `install --verify-only`.
  - What costs money, writes to Google or erases keys, only as `--plan` and then `--confirm <digest>`: `install`, an install gone on with after its create did not finish among them, `install --abandon` and `release`. The digest is that of the plan the operator was shown. Before `release --confirm` the operator also types the instance's name.
  - The app may pass `release --delete-data`, which destroys what the instance has stored, by the operator's answer of 2026-12-25: only after they have read in the plan that the bucket holds data, and have retyped the instance's name.
    - *(2026-12-30, the operator: the app may also ask for it where only the confirm found the data. A release's plan counts what the bucket holds, and one that finds data is refused with `bucket_holds_data`; that refusal is what "read in the plan" means. But the reader may not be able to count, and then the plan says so, and the confirm counts as the writer. If that one finds data, it deletes no data and stops, with the cluster and the image registry perhaps deleted by then. So there are two cases and no third: the plan was refused so, or the confirm was and the plan made after it could not count.)*
    - *(In both the app first says that there is data and that deleting it cannot be undone, and in the second also that it was found only after the yes, and what may be deleted by then. The operator chooses to go on, reads the second plan, the one with the deletion, and types the instance's name again for it. The digest that is confirmed is that second plan's. A plan that finds nothing stored ends it, and so does leaving it or turning to another instance. Built in W10.15, offline, not walked. Since W10.19 the app plans no such release by any way unless farcast found data in that sitting.)*
  - It never passes `--yes` (decision 6). It runs no other command that writes: `connect`, `reader grant`, `kernel deploy` and `storage deploy` stay a terminal's. One confirmed plan is to install all of FarCast, TechnoCore among it, once the design's W5b is built, and the app runs no install before that.
- **The terminal comes first.** Each of these forms is walked from a terminal before the app's first live run of it (step 3). The plans and their confirms, `--verify-only` and the setup for a new project are not walked yet. *(2026-12-27: `release --plan`, and `--confirm` with `--events`, were walked from the command line, with no terminal attached ([runbook](../runbooks/install-wizard-terminal-walk.md)). Those of `install` and of its abandon, `--verify-only` and the setup for a new project were not.)*
- **What a run may be given.**
  - `install --check` and a new install's `--setup-only`: a name and a cost limit that the operator chose or typed, a region chosen from those `install --check` lists, and a new project or the ID of one the operator has.
  - Every other line: only a name that `instances` returned, a pending install's or an instance's for `install`, an instance's alone for `release`, and never a device add's.
  - A confirm: also the digest of the plan the operator was shown.
    - *(2026-12-30, the operator: if the app quits while a confirm runs, it sends that run nothing. `farcast` goes on without the app, finishes, and records what it did. This replaces their answer of 2026-12-21, Q8 of the design, for the confirms alone. By that one a quit stopped the run after a question. A quit still stops a new setup, a verification and a plan, after the question. It only asks the copy of the storage keys, added below, to end, and never kills it. The app also asks first where farcast has not begun the confirm yet, and where the quit would lose the only copy of the text that takes a setup out of Google. The Dock's Quit and a logout pass no question.)*
    - *(With that answer comes the lock of decision 6's shared state: an app opened again, or a terminal, cannot start a second `farcast` on that instance beside the first. Built 2026-12-30, offline, not walked.)*
  - `install --verify-only`: also the line the setup's block printed, on stdin. Every other run's stdin stays closed. *(2026-12-30: at its end, not closed: it is the null device. One more run has an open one, the copy of the storage keys, below. Its input is written whole and closed before `farcast` starts.)*
- **The commit check runs again just before each run that makes keys, erases keys or sends anything:** a new setup, the verification, every plan that reads Google or the cluster, and every confirm. The commit in every document that comes back is checked too. *(2026-12-30, W10.19, offline: it runs before every line that names something, and `instances` with it, so the name is checked just before as well. A refusal carries no commit, and the check before the run stands for it. A confirm whose document is of another commit is told as one that may have done what was asked.)*
- **Finding `farcast`.** The app may look in a fixed list of places whether a `farcast` is there, and offer what it finds with its path and with what Settings says of it. It picks none, not even when there is only one, and it runs none before the operator picks it and presses Check. One that Settings refuses cannot be picked. Check runs `version` and `instances` on that copy alone, and nothing else runs until the operator confirms it in Settings, as before. The app starts no shell and reads no `PATH`.
- **What it gives up** is what the Connected view gives up, with more at stake. The app's signature does not cover the installed copy, and the commit check finds a different version, not a replaced binary. That copy is now also handed the operator's yes. It is trusted exactly as a terminal's `farcast` is: this adds no exposure the terminal does not already have, and removes none.
- **It ends with 7.1,** when the app bundles `farcast`.

*Added 2026-12-25: until 7.1 the app may also save a copy of the storage keys.* The master storage keys are only on the Mac that made them, and losing them loses the data. The wizard's design offers a copy at the end of an install, and the list above had no line for it. The operator answered it that day: the app may. It is not built. *(2026-12-30, offline, not walked: `farcast`'s half was built in the wizard's W10.1 and the app's in W10.21, all but the system's save panel, which comes with W11 as the live window does.)*
- **The line** is `storage key export`, for the instance just installed, by the name `instances` returned. It sends nothing and changes nothing in the instance. *(2026-12-30, W10.21, offline: the app offers it at the end of an install, and on its first screen for any instance that `instances` lists with DataSphere, but for one whose record cannot be read, that has a pending entry beside it, that is being released, or that another `farcast` is at work on.)*
- **What it is given:** the place, which the operator picks in the system's save panel, and the passphrase they choose, on stdin alone. The app puts the passphrase in no argument, environment, file or log, and keeps it no longer than the run. So this run's stdin is open too, beside `install --verify-only`'s. *(2026-12-30, W10.21, offline: the screen forgets it as it hands it over, so after a copy that failed it is typed again.)*
- **What farcast holds to:** a passphrase of at least 12 characters, a file only its owner can read, and never writing over a file that is there. Where the operator picks an existing file, the app asks for another place and deletes nothing. *(2026-12-30, W10.1, offline: `farcast` says that the copy is there only once the disk has all of it, and removes what a failed one left. A kill or a power cut half way can still leave a part of a file, which the import refuses. A passphrase of more than 4096 bytes is refused.)*
- **The commit check runs before it,** though it sends nothing, because the copy of `farcast` is handed the passphrase. The form is walked from a terminal first, as the others are.
- **What the operator is told:** nobody can recover the passphrase; whoever has both the file and the passphrase can read everything the instance has stored; and the file holds the storage keys alone, so it does not replace the Mac's other keys for the instance. *(2026-12-30, W10.21, offline: and that it has the keys of that day. `farcast` makes an application's keys at its first `run`, so a later application's are in no earlier copy.)*
- **Bringing a copy back** (`storage key import`) stays a terminal's.
- It ends with 7.1, as the amendment above does.

*Amended 2026-11-12: tile ingress and device leaves are decided together.*
- **The conflict.** Decision 5's bridge presents "a leaf that FatLine admits to tile routes only, which the device-leaf ADR defines", and takes its authorities from the tile registry that 7.2 keeps. Step 5 put tiles before both.
- **Leaves move to step 5.** The device-leaf half of step 6 moves into step 5. It is written with the tile-ingress ADR, or before it, ahead of 7.3.
- **The registry, until 7.2.** The tile-ingress ADR decides where the macOS shell's tile registry comes from until 7.2's server exists. One candidate is the instance's `world` read, which takes nothing from page input.
- **What stays in step 6.** The read route and 7.2.

## What Apple still sees

Stated because *"blind to content"* is FarCast's standard, and installing a client on Apple hardware is not covered by it.

- **Installing.**
  - *macOS:* a published build is Developer ID-signed and notarized by Apple, so Apple sees each published build, and Gatekeeper may check online. A build the operator makes from source on their own Mac needs neither.
  - *iPhone, iPad and Vision Pro:* every route goes through Apple: the App Store, TestFlight, or ad hoc and development builds under a developer team. App Store downloads are logged against the Apple Account with hardware ID and IP, and kept at least as long as the account exists.
  - *So:* "zero central dependency" describes instances, not putting the client on an Apple device.
- **Running.**
  - The shell calls no Apple service itself, and WebKit's Safe Browsing is switched off.
  - If the user enabled OS diagnostics sharing, crash logs go to Apple. On App Store and TestFlight builds they also go to the publisher.
  - What else WebKit or the OS sends is not assumed. The capture gate proves or disproves it.
- **Waking a keeper.**
  - *What a push reveals:* an APNs push, even an empty one, shows Apple the device token, the app's bundle ID and the timing.
  - *What sending one requires:* the app publisher's credential. That means a copy on every instance or a central relay, and AGENTS.md rules out both.
  - *So:* the keeper never depends on push. Background refresh on iOS is heuristic, and a force-quit stops it. A keeper also cannot run after a reboot until the device has been unlocked once. PLAN 7.5 already calls a phone an odds-improver, not an SLO, and that stands.
- **Backing up.**
  - *Keychain items:* `…ThisDeviceOnly` items are backed up wrapped to the device's UID, not excluded. The exception is `WhenPasscodeSetThisDeviceOnly`, which needs an unlocked device and so cannot serve a background keeper.
  - *Keys and files:* a Secure Enclave key is device-bound. Files need `isExcludedFromBackup`.
  - *So:* 7.5's "excluded from backup by construction" means a Secure Enclave key plus excluded files, and nothing else.
- **Tile data.** A persistent tile store that is not excluded from backup would carry application plaintext into iCloud Backup, unless Advanced Data Protection is on. Decision 5 excludes them.

## Alternatives considered

- **Electron + TypeScript (the status quo).** Rejected for the reasons in Context: two of five targets, the npm surface on the credential machine, a patch cadence with no update server, and thin native access. It is kept as a candidate Windows shell (decision 8).
- **Tauri 2.** It has no visionOS target, its mobile builds lack multi-webview, proxy and TLS hooks, and its core is Rust, which ADR 0002 confines to the data plane.
- **Flutter, Compose Multiplatform, React Native, .NET MAUI, Avalonia.** None has a native visionOS target. Flutter's desktop platform views are weak, and web-view interception would still be per-platform native code.
- **Skip for everything.** It reaches only Android beyond Apple, and its WebView module is immature. Reconsider for Android (decision 8).
- **A server-composed web dashboard in a tile, with thin native shells.** It would be written once for every platform and would reuse the tile bridge. Rejected for Apple:
  - it cannot feed a menu bar, a widget or a notification;
  - it exists only while an in-cluster server runs, which a cost shutdown may stop;
  - the wizard and the keeper must be native regardless.

  The data API is shared either way. Reconsider if three native dashboards prove costly once Android and Windows start.
- **A Go core in every client, as a c-archive or c-shared library.** It would give one implementation of the protocol. Rejected as the default:
  - it puts a Go runtime and a second TLS stack in every app, outside Swift's checks;
  - gomobile has no visionOS target;
  - after ADR 0020, stock APIs suffice.

  It stays the 7.5 fallback (decision 7).
- **swift-nio-ssl to keep Ed25519.** A third-party package, made unnecessary by ADR 0020.

## Consequences

**Positive**
- One Swift codebase reaches every Apple device, visionOS included, with no third-party code and with compile-time data-race checks.
- The credential-holding Mac gains no package manager surface.
- Tiles use the platform's own engine with per-application isolation. WebKit's security fixes arrive with OS updates, so the tile engine does not depend on FarCast shipping anything. That is the direct answer to Electron's patch cadence.
- The operator's surfaces integrate with the host (menu bar, widgets, notifications, the Secure Enclave), which is the point of going native.
- The CLI's consent protocol makes the walked gates usable by any front end, not just a terminal.
- FarCast gets a face before AllThing, and AllThing's chat gets a home when it arrives.

**Negative**
- **Separate codebases.** Each platform family is its own codebase, so Android and Windows are new code when they come. The cost is verification more than typing, which is what the conformance vectors are for.
- **The CLI must change before the macOS shell can drive it:** the consent protocol, the explicit environment and the version record (decision 6). Until then the shell drives only read commands and fixtures. *(2026-11-17: the consent protocol is built for the commands that write to a cluster, by ADR 0023 M2.6, and not walked. The shell still drives only read commands.)* *(2026-11-24, ADR 0023's M2 walked: `connect`'s and `redeploy`'s `--plan` and `--confirm` were walked from a terminal; the shell still drives only read commands.)*
- **"One app, one download" is not yet true on macOS.** The operator still installs `kubectl`, `gke-gcloud-auth-plugin`, `gcloud` and Go, and keeps a checkout. *(2026-11-18: since [ADR 0023](0023-one-download-farcast.md) M1 a release farcast needs no Go or checkout (built 2026-11-13, walked 2026-11-14), and since M2.7 `farcast` starts no `kubectl`, plugin or `gcloud` (built 2026-11-18 to 2026-11-19, not walked). One download still waits for M5.)* *(2026-11-24, ADR 0023's M2 walked: walked 2026-11-24 from a shell with none of `kubectl`, the plugin, `gcloud` or Go. One download still waits for M5.)*
- **The gate needs a Mac.** Since the first Swift code landed (2026-11-11), `./check.sh` requires a Mac with Xcode.
- **A Chromium-only web app can misbehave in a tile.** Tiles inherit Safari's web platform, not Chromium's.
- **The dev Mac is missing runtimes.** It has no visionOS simulator runtime and no iOS 27 runtime (installed: iOS 17.5, 18.1 and 26.0). visionOS work needs the runtime installed first, which is the operator's download to make.
- **Who signs and publishes the app is open, on every Apple platform.**
  - *macOS:* a Sofmon-published build needs Developer ID and notarization, and one an operator builds from source on their own Mac needs neither.
  - *iPhone, iPad and Vision Pro:* shipping needs a paid Apple Developer team. Ad hoc profiles last a year and free development profiles last 7 days.
  - *Why it matters:* the choice changes what Apple learns and who could ever send a push. It must be decided before the first build leaves the dev Mac.
- **No in-app updater.**
  - *How the operator updates:* by re-downloading or rebuilding a tagged release.
  - *Pinning the CLI:* the bundled `farcast` is built from the same commit, shown in About, and checked against `farcast version`.

**Sentences this ADR corrected on acceptance (2026-11-11).** Where a document describes something not yet built, the correction says "accepted, not yet built" rather than describing it as done.
- AGENTS.md:
  - `:78`;
  - `:79-81` gains a Swift guardrails bullet (decision 4);
  - `:33` says that on macOS one app is to carry the GUI and the CLI and the other Apple devices a thin client, and that on macOS this is not yet one download (decision 6);
  - the Key Design Decisions section gains a paragraph on this ADR.
- README:
  - `README.md:147,198`, and the Phase 7 row at `:21`;
  - `README.md:295`: "all traffic" becomes a goal, gated on the tile capture, with the proven channels listed;
  - `README.md:297`: the FarSight server keeps the tile registry, sessions and layout, and operator surfaces are native.
- `farsight/README.md:7,11`.
- `farsight/cli/README.md:19`.
- ADR 0002: a dated note at lines 13 and 67 (superseded for the client by this ADR), and at line 105 (Swift guardrails, decision 4).
- The `check.sh` header (lines 3–5): the Apple client's Swift guardrails join the gate with the first client code.
- **Found by the acceptance review and corrected the same day.** These sentences contradicted this ADR's rule on traffic claims, or the server's narrowed role:
  - *Traffic claims:*
    - AGENTS.md's FatLine and FarSight module bullets;
    - the README's FatLine section and module-table rows;
    - `docs/hyperion-reference.md:39`;
    - `fatline/README.md:3`;
    - the README's FarSight section (what each device runs; install is macOS-only; no channel proven yet).
  - *The server's role:* the "UX composition" wording in the README tree, `farsight/README.md` and `farsight/cli/README.md:5`.
  - *The tunnel:* `fatline/README.md:59,76` (the tunnel is a wire contract native clients implement).
  - *PLAN:* `PLAN.md:3` (phase order); 7.5's push and backup-exclusion bullets.
- PLAN:
  - 7.1 becomes the Apple shell (`PLAN.md:430-435`);
  - the Phase 7 deliverable's "all traffic proxied through FatLine" (`:468`) gains the same gate;
  - the dependency graph (`:526`);
  - principle 3's *"before the Electron app adds complexity"* (`:537`);
  - the Phase 6 and Phase 7 order, per decision 9.
- `farsight/client/package.json` and `tsconfig.json` are removed.

**Sentences corrected by the 2026-11-12 amendments.**
- **gcloud.** Decision 6's list of what cluster calls need, the "one download" consequence, `AGENTS.md:33` and `README.md:301` gain `gcloud`.
  - The auth plugin runs through gcloud's user session ([`phase-4-1-validation.md`](../runbooks/phase-4-1-validation.md), *The walk stalled on an expired gcloud user credential*; ADR 0006 already named gcloud beside it). So gcloud is a third tool, and the account it acts as is part of the environment.
  - Decision 6's environment now records that account for every invocation.
- **Repositories as groups.** Decision 2's "Repos are places" and the sentences that group the map by repository: `README.md:305`, PLAN 7.3, `farsight/client/apple/README.md:3`, and step 1 here and in PLAN. A group is a namespace labelled with its repository. `AppGroup`'s doc comment (`World.swift:65`) changes with the Connected view's code.
- **PLAN Phase 7:**
  - the status line said "not started" while step 1 had begun;
  - the order gains the Connected view and the moved device-leaf ADR;
  - the Connected view's read-only half comes before 7.1;
  - step 3's environment gains the pinned gcloud account.
- **The "no network" sentences** change when the Connected view's code lands, not before. These are the sentences that say the client reaches no network (`farsight/client/apple/README.md:5`), or that the map draws fixtures until the read route exists (`World.swift:7-8`, `FarCastApp.swift:6-7`) (changed 2026-11-12, with the Connected view's code).

**Sentences the decision 2 amendment corrected (2026-11-11).** "Tiling browser" and "tiling window manager" become the app world map in `README.md:196,297,305`, `PLAN.md:430,438,464-468,490,546`, `docs/hyperion-reference.md:63`, `farsight/README.md:3,7` and `farsight/cli/README.md:5`, and the `check.sh` header describes the Swift steps it now runs.

## Verification

1. **The ADR 0020 regression lives in this package.** Mutual TLS from URLSession and `NWConnection` to a Go test server built from the vectors, plus the negative test against Ed25519. *(Built 2026-11-13: `FarSightTLSTests`, run by `./check.sh` on macOS and the iOS simulator.)*
2. **The tile gate, per platform family,** recorded in a runbook.
   - *When:* it is passed on each platform family (Mac, iPhone, iPad, Vision Pro) before that family's client renders tiles.
   - *Setup:* a physical device and a packet capture on the uplink.
   - *The test page exercises:* `fetch`, images, video, WebSocket, a service worker, `dns-prefetch`, a popup, an external link, a custom scheme, a universal link and a download.
   - *WebRTC:* the page actively tries to obtain an `RTCPeerConnection` from a fresh `about:blank`, `srcdoc` or `javascript:` iframe and after `document.open`.
   - *Cross-tile:* a second tile on the same device names another application's authority and must get 403 from the bridge.
   - *Pass:* zero packets to any destination other than the FatLine carrier.
   - *Until it passes:* the "all traffic" sentence is not written for that family.
3. **The guardrails, shown by mutation.** A data race, an `@unchecked Sendable`, an unsafe pointer and a third-party package dependency must each fail `./check.sh`.
4. **The bundled-CLI contract.**
   - Each JSON shape the macOS shell parses has a golden vector: result, plan, progress and error. A CLI change that breaks the GUI then fails `go test`.
   - A plan whose facts change before `--confirm` is refused. *(2026-11-17, ADR 0023 M2.6, built, not walked: this holds in Go for the eleven commands that write to a cluster (`TestConfirmRefusesAChangedPlan`), with their plan vectors rebuilt byte for byte (`TestPlanVectors`). There is no progress vector, because progress events are not built.)*
   - A run with no checkout and launchd's PATH fails with the CLI's named error, and never hangs or misreports.
5. **The Connected view** (decision 9, amended 2026-11-12). Each of these is a test that needs no cloud:
   - nothing but `version`, `instances` and `world` can be run, and `world` takes only a name `instances` returned; *(2026-12-25, decision 9 amended: from the install wizard's W10 on, nothing but these and the fixed lines that amendment names, each with only the values it names)* *(2026-12-30: built so in W10.8 and W10.19, offline: the lines on both sides, and in the app what each may name, `CLINamesTests` and `CLIOperatorTests`)*
   - the child environment drops what the parent set: `PATH`, `FARCAST_CONFIG_HOME`, `KUBECONFIG`, proxy variables, every `CLOUDSDK_*` variable and `GOOGLE_APPLICATION_CREDENTIALS` among it; the one `CLOUDSDK_*` variable the child has, `CLOUDSDK_CONFIG`, is the gcloud directory confirmed in Settings, never the parent's;
   - the `kubectl` that `world` runs gets `KUBECONFIG` naming the instance's own kubeconfig;
   - `instances` and `world` succeed with the CA key and the keyring unreadable;
   - a read under a gcloud account or project other than the instance's record is refused before `kubectl` runs;
   - with a token planted in the auth plugin's cache under another context, and `CLOUDSDK_AUTH_ACCESS_TOKEN` set in the parent, the bearer token a local fake API server receives is never either of them;
   - a live map refuses illustrative groups and planned lines.

   Then a rehearsal, from Finder, against a local FatLine and Shrike and a fake `kubectl`, before the first read of a live instance.

   *(2026-11-15: [ADR 0023](0023-one-download-farcast.md) M2.4 changes four of these, each still a test that needs no cloud. The child has no `CLOUDSDK_*` variable at all, and its `PATH` is the system's own directories. `world` runs no kubectl and never opens `credentials.yaml` (`TestWorldNeverOpensAWriterCredential`). A reader that is not the one farcast derives for the instance, or that `reader grant` has not verified, is refused before anything is sent (`TestReaderEmailMustBeTheDerivedOne`, `TestReadCommandsRefuseAnUnverifiedReader`). With `CLOUDSDK_AUTH_ACCESS_TOKEN` set in the parent, a token planted in the auth plugin's old cache files, and the installer's key as `GOOGLE_APPLICATION_CREDENTIALS`, a local API server receives only the reader's token (`TestWorldPresentsOnlyTheReaderToken`). A proxy is never used for loopback, so `TestTransportsHaveNoProxy` holds that one. The rehearsal's cluster is a local API server and token endpoint that refuses a writer's token, not a fake `kubectl`; its Part R is not yet walked against it.)*

## Revisit triggers

- **WebKit fixes bug 293611,** or gains a public switch for WebRTC proxying. WKWebView might then do mutual TLS to FatLine itself, and the bridge could shrink.
- **A cross-platform toolkit gains a native visionOS target.**
- **Android or Windows work starts** (decision 8).
- **Three native dashboards prove costly.** That reopens the server-composed alternative.
- **Prebuilt, signed system images are proposed** (amending ADR 0007). The macOS app could then be one download.
- **Apple's distribution rules change,** in the EU or in notarization, or **Android's developer verification goes global** (2027).

## Sources

- Local probes on macOS 27 / SDK 27.2, Swift 6.4.2, Go 1.27.3 and the iOS 26.0 simulator, 2026-11-11: the TLS results in ADR 0020; the WKWebView loopback-CONNECT tile path; the Go c-archive for iOS and visionOS; the Swift 6 strict-memory-safety test. Verification step 1 and the tile-gate runbook replace them.
- WebKit — bug 293611 (proxy client auth): https://bugs.webkit.org/show_bug.cgi?id=293611 · bug 316948 (proxy change on a live store): https://bugs.webkit.org/show_bug.cgi?id=316948 · Apple DTS, forum thread 751750: https://developer.apple.com/forums/thread/751750 · `SecurityOrigin.cpp`, `NetworkRTCUDPSocketCocoa.mm`, `SafeBrowsingUtilities.mm`, main branch.
- Apple — `WKPreferences.isFraudulentWebsiteWarningEnabled`: https://developer.apple.com/documentation/webkit/wkpreferences/isfraudulentwebsitewarningenabled · SwiftUI `WebView`: https://developer.apple.com/documentation/webkit/webview-swift.struct · App Store & Privacy: https://www.apple.com/legal/privacy/data/en/app-store/ · APNs token-based connection: https://developer.apple.com/documentation/usernotifications/establishing-a-token-based-connection-to-apns · Keychain data protection: https://support.apple.com/guide/security/keychain-data-protection-secb0694df1a/web · SE-0458, strict memory safety: https://github.com/swiftlang/swift-evolution/blob/main/proposals/0458-strict-memory-safety.md
- Electron — releases: https://github.com/electron/electron/releases · timelines: https://github.com/electron/electron/blob/main/docs/tutorial/electron-timelines.md · `safeStorage`: https://github.com/electron/electron/blob/main/docs/api/safe-storage.md · `browser_process_impl.cc`: https://github.com/electron/electron/blob/main/shell/browser/browser_process_impl.cc · spellchecker: https://www.electronjs.org/docs/latest/tutorial/spellchecker · Chrome's two-week cycle: https://developer.chrome.com/blog/chrome-two-week-release
- Tauri — https://github.com/tauri-apps/tauri (README, issue 9969) · wry proxy: https://github.com/tauri-apps/wry/blob/dev/src/wkwebview/proxy.rs
- Cross-platform coverage — Kotlin/Native targets: https://kotlinlang.org/docs/native-target-support.html · .NET MAUI platforms: https://learn.microsoft.com/en-us/dotnet/maui/supported-platforms · Flutter visionOS issue 128313: https://github.com/flutter/flutter/issues/128313 · react-native-visionos releases: https://github.com/callstack/react-native-visionos/releases · Avalonia 12: https://avaloniaui.net/blog/avalonia-12
- Swift beyond Apple — Swift 6.3: https://swift.org/blog/swift-6.3-released/ · Skip is free: https://skip.dev/blog/skip-is-free/ · Windows workgroup: https://www.swift.org/blog/announcing-windows-workgroup/ · swift-winui (archived): https://github.com/thebrowsercompany/swift-winui
- Android and Windows web views — WebView privacy: https://developer.android.com/develop/ui/views/layout/webapps/webview-privacy · androidx `ProxyController`: https://developer.android.com/reference/androidx/webkit/ProxyController · developer verification: https://developer.android.com/developer-verification · WebView2 data privacy: https://learn.microsoft.com/en-us/microsoft-edge/webview2/concepts/data-privacy · Windows App SDK 2.0: https://learn.microsoft.com/en-us/windows/apps/windows-app-sdk/release-notes/windows-app-sdk-2-0

---

*This ADR is a living record. Revisit it on any trigger above, and when the first non-Apple shell starts.*
