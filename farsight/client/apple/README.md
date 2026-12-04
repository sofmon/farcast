# FarSight for Apple devices

One Swift/SwiftUI codebase for macOS, iPadOS, iOS and visionOS ([ADR 0021](../../../docs/adr/0021-farsight-native-client.md)). It draws the **app world map**: every app on one freeform map, FarCast's own components included, grouped by namespace and labelled with the repository it came from, with its connections drawn and graded by evidence. Nothing is hidden; the camera flies to an app instead of switching to it. The HUD over the map is Liquid Glass, and under everything lies a wallpaper the glass picks its colour up from: FarCast's own, or, on macOS, the operator's own images from a folder, each setting the map's environment colours.

**State:** the prototype step (ADR 0021 decision 9, step 1). On macOS this includes the read-only Connected view (decision 9, amended 2026-11-12).
- On iPhone, iPad and Vision Pro the map runs against an illustrative fixture, and the app reaches nothing.
- On macOS the app itself opens no network connection and holds no key. It runs the operator's own `farcast`, at a path the operator confirmed in Settings, and only as three commands:
  - `farcast version` and `farcast instances`, at launch, which read only files on the Mac;
  - `farcast world <instance>`, only when the operator presses Refresh.
- That `farcast` reaches an instance as a terminal `farcast` does:
  - its API server in-process, as the instance's own read-only service account (its reader, [ADR 0023](../../../docs/adr/0023-one-download-farcast.md) M2.4), with a token it first mints in memory at Google's token endpoint, so Google can time each read (inferred), and the API server sees and may log each one. None of it is walked against Google yet *(2026-11-16: ADR 0023's [probe walk](../../../docs/runbooks/adr-0023-m2-probe-walk.md) found that GKE's DNS endpoint refuses that token as built at 2482810, scoped to `userinfo.email` alone, so there a Refresh reads no cluster section from GKE. A fix built later that day, and not walked, mints it with `cloud-platform` and `userinfo.email`, so a leaked token works for every Google API the reader's IAM allows, not only the cluster.)*;
  - through the instance's FatLine tunnel, which shows the provider its source address, timing, sizes and server name and none of its content.
- No tile shows a real app yet. Tiles wait for the bridge (decision 5) and the tile-ingress ADR.

## Layout

- `FarSightKit/` — a SwiftPM package that builds and tests headlessly.
  - `FarSightCore` — values only: the world snapshot and its validation, the standard arrangement, where everything is drawn, how each line that crosses a wall finds its way to its gate (`LinePlanner`) and where the hosts and devices stand by it, the camera and its flights, the live-panel budget. The wallpaper's rules (`Wallpaper/`): the colour maths, the cap and its curve, the analysis and the palette's derivation, the rotation's order, the folder's rules and the setting. Also the Connected view's contract: the `WorldReader` protocol a reader of instances implements; `Display`, which makes text from an instance safe to draw; the Connected view's adapter (`CLIDocuments`), which turns `farcast`'s JSON into a world; and its reader (`CLIReader`), which runs `farcast` through an executor the app supplies. It runs no process itself.
  - `FarSightUI` — the map and its HUD: panels at three levels of detail (marker, glance, full), the connection layers, the minimap, the app strip, the ⌘K jump palette, and the wallpaper under them (`Wallpaper/`): FarCast's own (`default.heic`), the library that reads and rotates the operator's (`WallpaperLibrary`), and the palette it sets (`Palette`). Also `WorldFeed`, which holds what was read from each instance, and `ConnectedWorldScreen`, a window's map of it.
  - `FarSightFixtures` — `world.json`, two illustrative instances, and `FixtureReader`, which reads them as a reader of instances would.
  - `Tests/FarSightCoreTests/Vectors/` — the CLI's golden vectors, copied byte for byte from `farsight/cli/internal/cli/testdata/`; `./check.sh` refuses a copy that differs. They are test data and never ship in the app.
  - `Tests/FarSightTLSTests/` — ADR 0020's Apple regression ([ADR 0021](../../../docs/adr/0021-farsight-native-client.md) Verification 1), a test target with no dependency that no product links: mutual TLS from URLSession and `NWConnection` to Go servers on 127.0.0.1, the Ed25519 negative, and the enrolment request template against Go's request vectors (below). Its `Vectors/pki/` is a copy of FatLine's PKI vectors, `fatline/internal/crypto/testdata/pki/`, byte for byte; `./check.sh` refuses a copy that differs. Test data, never shipped: the keys in it are trusted nowhere else.
- `FarSight.xcodeproj` — the `FarCast` app target, one target for every platform, with folder-synchronized sources in `FarCast/`. No project generator.
  - `FarCast/FarCastApp.swift` — the app's scenes, on every platform.
  - `FarCast/ConnectedApp.swift`, `ProcessExecutor.swift`, `SettingsView.swift`, `WallpaperSettingsView.swift`, `SetupView.swift` — macOS only: the confirmed paths and the feed, the executor that starts `farcast` (Foundation `Process`, no shell), Settings' two tabs (Command line and Wallpapers), and the window shown before any paths are confirmed.
- `FarCast-Info.plist` — the build's commit only (`FarCastCommit = $(FARCAST_COMMIT)`); Xcode merges it with the keys it generates. It sits outside `FarCast/`, so it is never copied into the app as a resource.
- `unsafe-allowlist.txt` — the lines the source gate in `./check.sh` lets through. Empty.

## Run it

On macOS, build `farcast` and the app from one commit. Run this from the checkout's root, with a clean tree:

```bash
test -z "$(git status --porcelain)" || echo "commit first: the check compares HEAD, not the working tree"
COMMIT=$(git rev-parse HEAD | cut -c1-7)
go build -o ./bin/farcast ./farsight/cli/cmd/farcast
(cd farsight/client/apple && xcodebuild -project FarSight.xcodeproj -scheme FarCast \
  -destination 'platform=macOS' -derivedDataPath .build/DerivedData build FARCAST_COMMIT="$COMMIT")
./bin/farcast version          # commit: $COMMIT
plutil -extract FarCastCommit raw farsight/client/apple/.build/DerivedData/Build/Products/Debug/FarCast.app/Contents/Info.plist   # $COMMIT
open farsight/client/apple/.build/DerivedData/Build/Products/Debug/FarCast.app
```

A build without `FARCAST_COMMIT` (Xcode's Run button) draws the setup and the illustrative world, but reads no instance. `./check.sh` builds this same `FarCast.app` again, in the same `.build/DerivedData`, without the commit, so run it before this build, never after. On an iPad simulator, run the `FarCast` scheme from Xcode; it draws the illustrative fixture.

On the map:
- **Move around.** Drag anywhere that is not a handle to pan. Pinch or ⌘-scroll to zoom; a trackpad scroll pans. The camera stops at its limits (`CameraBounds`): it zooms out no further than half the scale the whole world is shown at, and pans no further than leaves the world filling a quarter of the part of the screen the HUD leaves free, so the screen never shows nothing. On macOS the green button takes a map window full screen; Option-click zooms it.
- **Rearrange.** Drag a repo by its title, or an app by its title bar. A drop that would put two panels, two repos or two instances' rows on top of each other is refused, and the item goes back.
- **Jump.** Tap an app to fly to it. ⌘K jumps by name. Esc goes out one level: from an app to its repo, then to its instance, then to the whole world. A level the screen already shows whole is skipped, no press zooms in but to frame the whole world again, and presses quicker than the flights go on from where the last one is going. 0 shows the whole world, and Space goes to the next alert.
- **Lines through the walls.** Each instance's wall has two gates, drawn as see-through bands along it, over the lines that cross it and under their ends: IN on the left, where the operator's tunnel and the keepers' lines come in, and OUT on the right, where egress leaves. A band runs from the foot of the instance's name (`Metrics.territoryInset.top` below the wall's top) to 60 units above the wall's foot, so it grows with the instance, and its label stands above its top end. Every line that crosses a wall crosses its own band once, level, at its own height, and no other wall (`LinePlanner`):
  - it runs level at its app's height, and where a panel or a group's name stands in its way, it bends in the gap before it into the street above or below whose way on to the wall is cheapest, then runs level again. The street above costs half a panel's height more than the one below, the strip along the wall's foot a panel's height more, and each line its way would cross, inside the walls or on a device's climb, a panel's height more;
  - an app that stands flush against what is in its way, nearer than 40 units, is left through its top or bottom edge with a quarter turn, and a device's line can arrive there the same way, its arrowhead pointing into the edge;
  - where it can reach no street and cannot leave through its app's top or bottom edge, it runs over what is in its way. None does in the fixture's standard arrangement; some dragged arrangements cause it. The quarter turn out of an app's top or bottom edge is kept clear only of what stands between the app and its wall, so it can cross a panel that stands directly above or below the app, as it does in some dragged arrangements;
  - lines that share a band keep the order they arrive in, 70 units apart in their own street, and closer where more share a street than it holds;
  - each host stands outside the right wall level with where its lines cross, as near as the hosts beside it allow, 70 units apart, and each device left of every wall level with its lines' crossings, 120 apart, as near as the others allow. A device's line climbs across the corridor between the devices and the walls to the height it crosses at, and runs level in. Its label stands at the middle of that climb; where another line passes under it there, at the nearest place along the climb where none does, else on a level stretch of its own line inside the wall, else where fewest do;
  - a refused line stops at its wall, inside the band, with a cross.

  Lines inside a wall (storage, app to app, Shrike's watch) run between their panels' facing edges.

Arrangements are kept on the device until the FarSight server exists to keep them. The fixture and live instances keep theirs under separate keys, so a real instance named like a fixture instance never inherits the fixture's places.

## The world it draws

A world says where it came from: the fixture, or live. A live world is read from the operator's instances by the Connected view (ADR 0021 decision 9, amended 2026-11-12), and validation refuses anything illustrative in it: no sketch groups or apps, no planned lines, no app-to-app lines. On macOS, `CLIReader` lists and reads instances by running the confirmed `farcast` with fixed arguments. It refuses to read when that `farcast` names a different commit from this build. A counted line is labelled as a floor, and the boundary's panel names the one FatLine replica that counted it, and since when (ADR 0022 decision 9).

- **A group is a namespace,** labelled with the repository `run` recorded for it on this Mac.
- **A group the reader may not read says so** (ADR 0023 M2.4). A namespace the instance's reader is not bound in — one labelled as FarCast's that is not metered — answers its workload list with a refusal. The rest of the apps section is still read, and that group alone is drawn with a dashed frame and "applications not read · forbidden" (the kind's label) on its header, and where it holds no app, inside it; its applications are never drawn as none. The CLI's `unmetered_namespace` alert for it is drawn as before.
- **What could not be read says so.** An instance carries its status as its record holds it, when it was read, and every section of the read that failed. Apps, FarCast's own components among them, can be `starting`, `not deployed` or `unknown` as well as running or stopped; only a running app is drawn in the running colour, and an unknown one is drawn with a dashed outline. An instance listed but never read is drawn with its four components in an unknown state, and its chip says "not read yet". A component's panel says "not read" for every figure whose section was not read, never 0. An app or a keeper built without a state or a health has none: unknown, never running or healthy. A record whose cost limit is missing or not one is drawn with that said, as a problem with the record, and keeps no other instance off the map.
- **Spending is the kernel's, in two parts.** `confirmed`, with the UTC day it runs to, as the CLI prints it, and `expected`, against the kernel's own limit and coloured by the kernel's level. The two are never drawn as one total: the bar has a solid part and a lighter part, and the text names both; the HUD's chip labels its share "total". Not read, it says so, and shows the recorded limit as the recorded one.
- **Why an app is stopped, and the floor, only as the kernel records them** (2026-11-12). An app is "stopped by the cost guard" when the CLI says `stopped_by: cost_guard` — the kernel recorded stopping it, and it is still at zero — and plainly "stopped" otherwise. When the kernel records the instance floor, TechnoCore's panel says what still burns a month and names the levers it leaves to the operator (dropping the load-balancer carrier, releasing the instance), the spending line says "at the floor", and the `at_floor` alert is drawn critical on TechnoCore. Where the kernel keeps no such record, the panel says "not recorded", never "no".
- **A failed section is one plain sentence, never farcast's message** (after the Phase 7 rehearsal, 2026-11-12). Each panel says, for each section of its own that failed, what was not read, why, and the remedy where there is one, made from the CLI's stable error kinds (`ProblemText`): "spending not read · cluster unreachable — check the network", "the read was refused · version skew — build farcast and FarCast from one commit", "network not read · tunnel unreachable". The instance's chip says it in brief — "3 sections not read · credential missing", "read refused · version skew", "read timed out" — counted, never listed one by one. Only version skew refuses the read as a whole; since ADR 0023 M2.4 a missing or refused reader is said by each cluster section, and the tunnel's sections still read. Since ADR 0024 M3b.7 (2026-12-01 to 2026-12-02) a record that names no identity route, which a farcast before M3b.7 wrote, or whose identity the CLI's config refuses, is refused by every other CLI command that loads it, and by `world` section by section, not as a whole: `world` says `credential_missing` in each section, the tunnel's and spending's included, the seal's only where a keyholder is deployed (otherwise `skipped`, `not_deployed`), and dials nothing. For that record, and for a reader on the certificate route, which only the CLI's test fixtures make until M3b.14, the remedies `ProblemText` gives for a missing or refused credential name `farcast reader init`, which refuses both; they change at M3b.12. A spending figure a read section gave and the map cannot draw (out of the range it draws a sum in) is no section not read: it says "spending figure not drawn · out of range" in TechnoCore's panel, and is counted apart on the chip. farcast's own message, which can run to a whole API server error, is shown once per instance, behind the chip's info button, whole, through `Display.message`; a message several sections share is shown once under their sentences.
- **The chip never runs past its band, nor off the screen.** Where all of it does not fit, it says less: the spending's share for both parts, then what failed without when, then what failed without the share, then what failed at its shortest ("read refused", "3 sections not read"), then the name alone, cut short to the band. What failed outlives the spending, because a share from a snapshot the latest read could not renew would pass for current; and a share at the floor or from a stale checkpoint says so ("total 145% · at the floor", "· stale"), here and on the HUD's chip. The one exception is an instance drawn smaller than the chip's least — its padding, an ellipsis and the info button, about 40 points at the smallest type — where that least stands wider than the band.
- **A component's panel is a fixed layout, never a scroll view,** because a drag on it pans the map. Its figures stand at the top, whole, at their own height; a smaller panel takes a tighter arrangement of them (closer, then three columns, then smaller type) before it would cut one, and `PanelWordingTests` holds the tightest to fit, with room for the notes, on the smallest panel drawn whole: a phone on its side, 280 points wide. No screen draws a panel whole narrower than that (`WorldModel.leastFullPanelWidth`); smaller, it is a glance, which draws no figure to cut. A Mac window is never smaller than `WorldScreen.minimumWindow` (667 × 460), where a focused app is still drawn whole. What the read could not say stands whole under the figures where an arrangement leaves room, and otherwise heads the notes. The notes take the space left, and when they do not fit, "more" opens all of it, every figure and every word — TechnoCore's list of what the meter does not see among them (ADR 0009). VoiceOver hears the same: a panel is one element, and its value is every figure and every word under them. A count of one is singular ("1 app stopped"), every other plural, by one rule (`Plural`).
- **Shrike's watch is read from its evidence.** A current watch on FatLine that the read observed means Shrike watches, whatever the apps section could say of its state. Without one, Shrike is "not watching" only where its state was read, and "not read" where it was not.
- **A declared line is "unused" only where the network was read.** Where it was not, the line says "declared · use not read" and its host "declared by …, use not read": nobody saw either way. FatLine's figure is labelled the same way, whether or not the policy was read.
- **A figure is a claim only where it was read.** TechnoCore's "apps stopped" counts applications, never FarCast's own components — TechnoCore stops applications only, and Shrike's state is what the tunnel read says — and says "not read" where any application's state was not read. DataSphere's "keepers needing attention" says "not read" where no keeper's health was read, and is "of those read" where only some were.
- **Tolerant where a newer CLI may add a word.** An unknown state, level, health, status, problem or alert kind decodes as `unknown`. A connection's kind or evidence, a role, an endpoint or an alert's subject does not: the read fails, and the instance keeps its last good snapshot.
- **Alerts are about an app, an instance or a device.** Opening one focuses the app, or frames the instance or device. Space walks them by id.
- **Text from an instance is escaped where it is drawn,** by the CLI's own rule: anything Go's `unicode.IsPrint` refuses is written as its Go escape. Ids are never escaped.

`WorldFeed` lists the instances at launch, from files on the Mac, and reads them only when the operator presses Refresh, one at a time, each with a deadline that holds even against a reader that ignores cancellation. A failed read keeps the instance's last good snapshot, faded, with its read time and the failure, and what the newer listing says of the record (a release started since, say) is drawn over it. A live feed never shows the fixture.

## The Connected view on macOS

The app reads the operator's instances with the operator's own `farcast` (ADR 0021 decision 9, amended 2026-11-12). Before it reads a live instance, it is walked with [the Phase 7 runbook](../../../docs/runbooks/phase-7-connected-view.md): a rehearsal from Finder that costs nothing, then the first live read.

**Settings (⌘,), in its Command line tab, records two absolute paths, confirmed once:** `farcast` and the farcast configuration directory (`--config`). Since [ADR 0023](../../../docs/adr/0023-one-download-farcast.md) M2.4, of the three commands the app runs, only `world` reads a cluster, in-process, and none runs another program, so there is no `kubectl`, `gke-gcloud-auth-plugin`, `gcloud` or gcloud configuration directory to record; Settings a build before M2.4 saved, with those four too, load as the two, and the next Confirm drops the rest. That rests on the reader below, whose key is an upload: in an organization that forbids service-account key upload there is no reader, and `world` reads no cluster section. The `farcast` field starts empty, because a guessed tool path is a place to plant one (decision 6). The directory starts at its standard place, and is still used only once confirmed. Each path is refused unless:
- it is absolute, with no `~`, `.`, `..`, empty part or trailing `/`, and holds no `:` and no character that does not print, so what Settings shows, and the terminal command carries, is the path itself;
- it is not inside FarCast.app, with symlinks resolved;
- `farcast` is a file you can execute, of any name, which is not writable by everyone on the Mac, in a directory that is not either, both where the path is typed and, for a link, where it leads;
- the directory is a directory that is not writable by everyone on the Mac.

Group-writable is allowed, since Homebrew's own directories are.

Check runs `farcast version` and `farcast instances` with exactly the form's paths, and shows the CLI's version and commit, which must be this build's, and each instance's reader: "reader granted", or where it stands and the next command for a terminal (`farcast reader init`, `record` or `grant`). Confirm keeps the form only after a Check of that same form succeeded, and Forget clears it, after which nothing is read until paths are confirmed again. After a Check, "Copy terminal command" copies the exact command a Refresh runs for one instance, environment included. It is for this Mac's terminal only, since it holds home-directory paths. *(2026-12-02, ADR 0024 M3b.7: for a reader on the certificate route, which only the CLI's test fixtures make until M3b.14, Settings' step for `key_missing` names `farcast reader init --rotate`, which refuses that route, and its step for `not_granted` names `farcast reader grant`, which stops at the writer's M3b.8 refusal where the writer is on the certificate route too; both are carried to M3b.12.)*

**The child's environment is built, never inherited.** It holds exactly these keys:

| Key | Value |
|---|---|
| `HOME` | the app's; without an absolute one, nothing runs |
| `TMPDIR` | the app's, when it is absolute |
| `LANG`, and each `LC_` variable | the app's, when set |
| `PATH` | `/usr/bin:/bin:/usr/sbin:/sbin`, the system's own directories |

Everything else the app was started with is dropped: its `PATH`, `FARCAST_CONFIG_HOME`, `KUBECONFIG`, the proxy variables, every `CLOUDSDK_*` variable, `GOOGLE_APPLICATION_CREDENTIALS`, `GODEBUG` and every other `GO*` variable, `DYLD_*` and the rest. Nothing of gcloud's is set: since ADR 0023 M2.4 `farcast` runs no tool for the three commands, and reads each cluster with the reader's key from its own configuration directory. `farcast`'s own directory is not on `PATH`: it is run by its absolute path, and nothing looks it up by name. The system directories sit on the sealed system volume, so nothing can be planted in them, and no directory Settings records is on `PATH`.

**The reader identity.** Every `world` reads its instance's cluster as that instance's own read-only service account, its reader, set up once from a terminal: `farcast reader init <instance>`, the Cloud Shell script it prints, `farcast reader record` and `farcast reader grant` ([`farsight/cli/README.md`](../../cli/README.md#farcast-reader--the-reader-identity-adr-0023-m23)). Until it is granted, `world` reads no cluster section and says so in each ("credential missing"), while the sections through the tunnel still read. Settings' Check shows each instance's reader state, never its email, which the instances document does not carry.

**When it runs.**
- At launch the app lists the instances, with `version` and `instances`. It runs `world` for each listed instance only on Refresh (⌘R), one at a time. Nothing runs on a timer.
- Each command has its own timeout (5, 10 and 75 seconds), each under the feed's deadline. One that prints more than 8 MiB is stopped, and nothing it printed is read.
- Every document's commit is checked, not only `version`'s, so a `farcast` of another commit swapped in between a listing and a read is refused too. A binary reports its own commit, so a replacement that reports this build's commit is not caught (ADR 0021 decision 9, *What it gives up*). A build without its own commit runs nothing.
- A command that times out, or whose read is cancelled, gets SIGTERM, which makes `farcast` cancel its own reads, and SIGKILL 3 seconds later. Quitting the app stops a running read the same way, waiting at most half a second before SIGKILL. Closing a window stops nothing.

## The wallpaper

Under the map lies one image, the wallpaper. It is the one thing the operator customises on the map: which images, and how often they change. Each image gives the map its own look, because the map's environment colours are taken from it. Nothing else changes: there is no theme and nothing 3D, and a state reads the same on every wallpaper.

- **What is drawn.** The wallpaper is aspect-filled and drawn 1.06 times that size, a reserve of 3% on every side, and it moves a little within the reserve as the camera does (`WallpaperParallax`): across, the way the map moves on screen, by up to 3% of its filled width or height each way, 6% from one pan limit to the other, and up to 3% larger from the zoom-out limit to the closest zoom, as distant ground does. Where the camera is within its limits sets the move, so the wallpaper also moves a little under a still camera when the world's extent changes: a repo dragged past its edge, or an instance a live read adds or removes. The move is held within the reserve, so no edge of the image shows. Under Reduce Motion it does not move: it is drawn grown and centred. The reserve stays, so the crop keeps its size; turning the setting on puts it back to the centre at once, by up to 3% of its fill each way, without its growth for depth. Inside every instance's wall the app draws its frosted form (a quarter of its side, blurred) in the same rectangle, so it lines up with the image behind it and the wall reads as a pane laid over it. The instance's and groups' surfaces are tinted on top. Before the wallpaper is ready, and wherever it is not drawn, the palette's ground shows. The dot grid still pans with the map, outside the walls.
- **FarCast's own wallpaper** is `Wallpaper/default.heic` (1536 × 1024), the one image the source gate allows. Its palette is written out as `Palette.standard`, so the first frame needs no analysis, and `WallpaperTests` holds it to what the derivation makes of the file, within one 8-bit level a channel.
- **The operator's own** come from a folder on the Mac, chosen in Settings' Wallpapers tab (below). iPhone, iPad and Vision Pro show FarCast's own only.

**Readability rests on one number and a casing.**
- **The cap.** No wallpaper pixel is shown brighter than relative luminance 0.32, in linear Display P3 (`WallpaperCap.luminance`). Every wallpaper, FarCast's own included, is brought under it when it is prepared, by one curve on luminance alone: L′ = 0.32 · (1 − e^(−L/0.32)). Each pixel's linear colour is scaled by L′/L, and where a channel would pass 1, all three are scaled down together. The curve is below the cap for every input, rising, and near the identity for dark pixels, so a dark image is barely touched and a bright one is compressed, not crushed. It runs over the image's 8-bit bytes through a 256-entry table, in plain Swift. A transparent image is first drawn opaque over the ground. The frosted form is made from the capped image, each pixel a weighted mean of capped ones, so it is under the cap too.
- **The casing.** Every connection line is drawn over an opaque stroke in the ground's colour, 3 points wider than the line, solid where the line is dashed, and faded with the line. Arrowheads, the refused cross and the legend's swatches have one too. Every casing is drawn before the line, so none cuts the line it lies under, and a line stops just inside its arrowhead, so its round cap never shows past the tip. A line's contrast is held against its casing, not against the wallpaper. The lines drawn over the panels, those that cross a wall or, with an app focused, that app's alone, pass under the map's names there, as a road passes under a map's label: within 2 points of an app's name (under its marker, or at the top of its glance; on a panel, the whole title bar), a group's header or an instance's label, neither the line, its casing nor its end is drawn, and a line that starts or ends under one, or just past one, starts or ends there, with no cap of its casing beside it. An arrowhead or a refusal's cross whose line runs under such a name itself at its end, its middle inside the name's own frame at its tip or within the end's own length of line behind it, is drawn where its line comes out from under the names: back along the line, at the nearest place where neither it, its casing nor the round cap of its line's casing comes within 2 points of any such name, whole, pointing along the line as it runs there, and the line ends there. That holds when there is such a place, at least the end's own length of line is left behind it, the line there turns the end no more than 45 degrees from the way it points at its tip, and the line, once out from under the names and the 2 points round them, or from the end's tip if that lies under none, runs under none again on the way there. Otherwise the end is drawn at its tip, and the name cuts what lies under it. So is an end that only grazes a name beside its line, and one whose line at its end passes only through the 2 points round a name, where it is cut, and not under the name itself. A name's frame is where the map lays the name out, on the screen's pixels, so where a line runs within a pixel of a name's own edge, a pan or a zoom by less than a pixel can move its end from its tip to where its line comes out from under the names, and back. A gate's label is a name too, but it yields to a line's end: it lies outside the wall, above its band's top end, under the hosts' and the devices' cards, where lines end, so within 2 points of it the line and its casing are cut, a line that starts under one, or just past one, starts there, with no cap of its casing beside it, and the line's arrowhead or refusal's cross, with its casing, is drawn whole over it. Since a device stands level with its lines' crossings, This Mac's card can lie over an IN gate's label: it does on the iPad's narrowest split, and in some dragged arrangements at ordinary scales. A line's own label stays on top, whole, even where it lies over a name: at the iPad's opening camera atlas's keeper line's label, on its level stretch inside the wall, lies over FatLine's name under its marker.

**The palette comes from the wallpaper, in two kinds of colour.**
- **The environment colours** are the ground, the fills of instances, groups and panels, the walls, the groups' strokes and the text. Each image is measured once (`WallpaperAnalysis`):
  - from a thumbnail of at most 256 pixels, every opaque pixel goes to OKLab;
  - k-means with six clusters, seeded by lightness quantiles, runs 14 rounds, with nothing random, and the clusters are sorted by lightness;
  - two clusters are chosen (`WallpaperRoles.choose`): the shadow, the darkest with at least 6% of the image (else the darkest), and the light, the one with the largest chroma × √share among those with lightness at least 0.55 (else among all);
  - a cluster with chroma under 0.012 is neutral, and gives grey.

  Each colour then has a fixed lightness and a low chroma, at the shadow's hue or the light's (`EnvironmentToken`):

  | Colour | Hue | Lightness (OKLCh) | Chroma |
  |---|---|---|---|
  | ground, territory, group fill, panel, panel bar, panel stroke | shadow | 0.19, 0.24, 0.215, 0.22, 0.25, 0.37 | min(shadow's, 0.03) |
  | wall | light | 0.74 | min(1.15 × light's, 0.10) |
  | group stroke, FarCast's group stroke | light | 0.50, 0.58 | min(light's, 0.045), min(light's, 0.05) |
  | text, secondary text, tertiary text | light | 0.94, 0.74, 0.62 | min(0.3 × light's, 0.02), min(0.45 × light's, 0.032), min(0.4 × light's, 0.028) |

  So the derivation's whole output is a shadow hue with a chroma in [0, 0.03] and a light hue with a chroma in [0, 0.10], and every colour fits sRGB without moving its lightness or hue. The surfaces are built on them: a chip is the ground at 0.945, the inside of a wall the territory at 0.62 over the frosted wallpaper, a group's surface its fill at 0.68 over that, and the casing the ground, opaque.
- **The meaning colours** are fixed, whatever the wallpaper:
  - states: running #5ED3B2, stopped #8A93A0, focus #7FB8F2, warning #FF9F43, critical #FF6A55, illustrative #B7A4FF, money #E8C98A;
  - lines: observed #7FB8F2, declared #B4B9BF, refused #FF6A55, storage #5ED3B2, keeper #C9CFD6, planned #B7A4FF, watch #8A93A0;
  - an app's page #F3F1EC, with its ink #D9D4CA and #BEB6A8, and the dot grid, white at 6%.

  A wall can come out close to one of them. Its chroma, up to 0.10, is not below every meaning colour's, and the neutral ones (declared, keeper, stopped) have almost none. The nearest, in OKLab: a blue wallpaper's wall to focus and the observed line (ΔE 0.025), a violet one's to illustrative and planned (0.041), a grey one's to the declared line (0.044), a teal one's to running and storage (0.052). A wall is an outline, and says no state.

No AI chooses the palette. It is measurement and rules, so it can be tested. `WallpaperRoles.choose` is the one place a later on-device model could step in, and there it could only choose among the clusters.

`WallpaperTests` checks the surfaces over every colour under the cap (a 1/20 grid of Display P3 colours, more than 2,000), in each of three ways a renderer might blend a surface over it, for every palette on a grid of the derivation's space: every hue a degree apart on each side, at shadow chromas 0, 0.015 and 0.03 and light chromas 0, 0.05 and 0.10, 1,166,400 palettes. Each surface depends on the shadow side alone and each foreground on the light side alone, so the test takes each surface at its brightest over the shadow side and each foreground at its darkest over the light side: the worst pairing, without walking every pair. It holds these to WCAG contrast, 4.5:1 for text and 3:1 for lines:
- every connection line's colour, the keeper line's by its device's health among them, against its casing, inside walls and out;
- their labels, and the gates' and instances' labels, on chips over the wallpaper;
- a group's text, what could not be read of it among it, on its surface over the instance's surface over the frosted wallpaper;
- the app strip's repo names, on chips over anything the map shows;
- a host's or device's card border against its card, by health and by alert, and an app's state colour on its card;
- every spending level's colour on an instance's chip;
- the text on a FarCast component's panel, opaque, and in what its "more" and the instance chip's info button open, and an app's cost on its card;
- an app panel's title bar: its name, its group and its cost.

The chip's 0.945 and the group surface's 0.68 are the least that hold: at 0.94 the watch line's label falls to 4.44:1, and at 0.67 a group's secondary text to 4.46:1. The tests also check the curve over its whole input, FarCast's own wallpaper prepared, in both forms, against the cap, that the derivation's output for random clusters stays in its space, and that the meaning colours are the ones above on palettes across it. And, drawn: every line over its casing, a dimmed line's casing faded with it, an arrowhead's casing under the line it ends, a gate's band over the lines that cross its wall, its outline unbroken where they cross, and under their ends, a line over the panels cut where it passes under a name, and nowhere else, with its label over it, an arrowhead or a cross whose line runs under a name itself at its end, half a point inside it, with only its tip a twentieth of a point inside, from 0.3 points within the end's own length of line behind its tip, or across a name's corner for 0.13 points, drawn whole at the nearest place along its line where it clears every name and the 2 points round it, pointing along the line, even where that place lies between two names, where the end fits along less than a fifth of a point of line, where it lies a twentieth of a point from its tip, or round a bend of up to 45 degrees, 45 itself included, on a curve too, at 44.98 degrees where a tenth of a point of curve back it runs at more, with nothing cut where its tip was, and drawn at its tip, cut by the name with no cap beside it, where less than its own length of line is left there, at the end of a line's last subpath too, where the bend there is more than 45 degrees, a hairpin included, or where the 2 points round a name whose own frame lies beyond the end's reach of its line keep it from a place before the bend, where its line, once out from under the names and the 2 points round them, runs under one or its 2 points again before it, a head beside a name 2 points wide drawn there as with no name, and where it points no way at its tip; an end that only grazes a name, its line's middle half a point clear of the 2 points round it, and one whose line passes only through those 2 points, half a point clear of the name, or under the name only beyond the end's own length behind its tip, 0.03 points beyond it or within it only as the crow flies, drawn at its tip and cut by the name, its line along those 2 points drawn wherever the name leaves it, though a place clear of the name lies a hundred points back; at cameras the app reaches (the iPad zooms out no further than 0.053, the iPhone upright 0.0174, a Mac window of 1440 by 900 0.043, the smallest Mac window 0.012), every end on screen where the test places it: none reaching a name at the iPad's opening and glance cameras; at the iPhone's opening the tunnels' heads only grazing the name under TechnoCore's marker, and the keepers' heads, whose lines bend up into DataSphere's side through the names under FatLine's and DataSphere's markers, left at their tips, since walked back they would pass through a name; pinched to 0.0285, the tunnel to atlas running through the margin round TechnoCore's name, the tunnel to borealis coming out from under it only where its line runs more than 45 degrees from the way its head points, and forge's refused cross grazing photos' name; focused at 0.0293, borealis's renderer's storage line running through the margin round wiki's name; in the smallest Mac window, forge's cross with too little line behind where it would clear the names; and no end moved back along its line, at any camera the app reaches in the fixture, which a line of the test's own checks on the map (at the iPad's panels cameras, and with photos focused, no end is on screen); the tunnel to borealis cut where it passes under borealis's IN gate's label at the iPhone's and the iPad's opening cameras, where no line's end reaches a gate's label, and an arrowhead or a cross drawn whole over a label that yields to it, and a line that leaves one with no cap beside it, with lines of the test's own; the gates' labels where they stand, above their bands, on their chips, saying their text, over the ground and under the hosts' and the devices' cards, as This Mac's card lies over borealis's IN gate's label on the iPad's narrowest split, and none where the map is drawn at a scale of 0.025 or less; and a line under the panels never cut (`NameKnockoutTests`).

Some things are not held to that contrast, and the test names them:
- outlines (an instance's wall, a group's frame, an app card's plain border);
- faded lines and labels (stale, or dimmed by another app's focus);
- a stopped app's faded marker and glance card;
- the decorative dot grid;
- the map's lines and label chips where they cross a panel's light page;
- the expected part of the spending bar, lighter than the confirmed part on purpose, whose figure is also written out;
- the HUD's Liquid Glass, which adapts to what is under it and was checked by eye on the iPad simulator;
- the casing itself, against the wallpaper: it is what a line is held against, and it is no brighter than the ground.

**The folder (macOS).** Settings records one absolute folder path, or none, in the app's defaults (`WallpaperSettings`).
- Only its top level is read. A file is taken when it is a regular file, not a link (a link could lead out of the folder), not hidden, named `.jpg`, `.jpeg`, `.png`, `.heic`, `.heif`, `.webp`, `.tif` or `.tiff` in any case, and at most 64 MiB. Of those, the first 500 by name are taken.
- The name is not trusted for what the file holds. ImageIO tells a format from the file's bytes, and a file is decoded only when it is JPEG, PNG, HEIC, HEIF, WebP or TIFF; one of any other format ImageIO reads (Photoshop, camera raw, OpenEXR, GIF and dozens more), whatever it is called, is counted unreadable, so those decoders are never reached from the folder.
- The listing is not trusted for later either. Just before a file is decoded, at every turn of the rotation, and again once it is, it must still be the regular file the scan listed, not a link, with the same size and modification date; one that is not is counted unreadable until the next scan.
- Hidden files, and files with other names, are passed over without a word. A link, a folder or package named as an image, a file over 64 MiB, one past the first 500 and one ImageIO cannot read are counted, by reason, in the status line. The folder itself may be reached through a link, because the operator chose it: the link is followed once, at each scan, and the files are read in the folder it led to then.
- Images are decoded only through ImageIO's thumbnail API, always with a maximum size and the file's orientation applied, and never at their own full size, so a huge image cannot take the memory.
- Nothing is written into the folder, and no image leaves the Mac.
- A folder that is not there, is not a folder, that macOS will not let FarCast read (Privacy & Security, Files & Folders), or that holds no image that can be shown, falls back to FarCast's own wallpaper, and the status line says why.

**Registration and display.**
- Each image is measured once when it is found, off the main actor: a thumbnail of at most 192 pixels for Settings' grid, its clusters and its palette. These are kept in memory by path, size and modification date, so a rescan measures only new or changed files.
- Measuring runs beside everything else. Each image joins the grid as soon as it is measured, and while the rest are measured a click on one already measured shows it, and "Show next" steps through those in the folder's order. The shuffled order is made once all are measured, starting at the one shown.
- The wallpaper shown is prepared off the main actor at the largest size the largest window draws it, the reserve it moves in and its growth at the closest zoom included, so it is never drawn larger than it was prepared. It is aspect-filled, so an image whose proportions differ from the window's, a portrait photo in a landscape window most of all, is prepared at the larger size it is drawn, not at the window's long side. It is 2048 pixels on its long side before any window has said, never above 4096, and never larger than the image. It is prepared again, sharper, when a window grows.
- The next one is prepared ahead, so a change is instant, and at most two prepared wallpapers are held. One no longer wanted stops being prepared at its next step. A change asked for while the one shown is still fading in, and not prepared ahead, starts when that fade ends: the one going is let go only then, or the ground would show through.
- One library serves the process (`WallpaperLibrary`), so every window shows the same wallpaper and decodes it once. FarCast's own shows first while a folder is read and measured.
- Image work never runs on Swift's shared pool. Decoding, drawing, the cap, the frost, the analysis and the folder's scan run on serial dispatch queues the library owns (`WallpaperLanes`): one for the wallpaper about to be shown, one for the one prepared ahead, one for the folder, and half the cores, at most four, for measuring. A decoder can wait on its own work. On a device or simulator that decodes HEIC in software, decodes that held the shared pool's threads deadlocked, because the work they waited for had no thread left to run on. Some of this work is called off: the images being measured, when a rescan or a change of folder overtakes them, and the one prepared ahead, when a change of wallpaper does. A flag the library sets tells that work, and it stops at its next step.

**Rotation.** The wallpaper changes every 1, 5 (the default), 15, 30 or 60 minutes, or never. The order is shuffled: it shows every image once before any repeats, and never the same one twice in a row, across rounds too (`WallpaperRotation`, with a seeded generator in tests). "Show next" and a click on a wallpaper act at once, and the one chosen counts as shown in its round. Each change starts the interval again, and so does a change of folder or interval. Nothing is scheduled while there is one image, or while the interval is never. A change crossfades the image and the palette together over 1.2 s, eased in and out, or swaps both at once with Reduce Motion on.

**Settings' Wallpapers tab (⌘,)** shows:
- the folder's path, Choose… (folders only), "Use FarCast's own wallpaper" and Rescan;
- the status line: how many wallpapers, how many skipped and why, or why FarCast's own is shown;
- "Change every" and "Show next";
- a grid of the registered wallpapers, each a thumbnail with its ground, wall, text and secondary text beneath, and the one shown now marked. A click shows one now.

## Check it

`./check.sh` at the repository root runs the guardrails ADR 0021 decision 4 requires:
- Swift 6 with strict concurrency, strict memory safety and warnings as errors;
- the source gate;
- `swift test`;
- the app built for macOS, the iOS simulator and the visionOS simulator;
- `xcodebuild test` on macOS and an iOS simulator;
- in each of the three test runs, ADR 0020's Apple regression against its Go servers, every live test passed by name (below).

The source gate holds the client to allowlists, not denylists:
- file types (Swift, the manifests and project, JSON and text), the one image, FarCast's own wallpaper, by its path, and no links;
- the CLI's golden vectors: each of `app`, `instances`, `kinds`, `version` and `world` under `Tests/FarSightCoreTests/Vectors/` is byte for byte the directory Go's tests hold to the CLI, with nothing added or missing (Finder's `.DS_Store` aside);
- FatLine's PKI vectors: `pki` under `Tests/FarSightTLSTests/Vectors/` is byte for byte `fatline/internal/crypto/testdata/pki/`, which Go's tests hold to what `crypto.go` issues, with nothing added or missing;
- Swift attributes, with `unsafe` and `unsafeFlags` refused outside `unsafe-allowlist.txt`;
- a static package manifest, with each target's settings drawn from a fixed set, and its resources, by exact path and rule, from another;
- the project's exact objects and fields, its build-setting keys, one Info.plist file holding only the build's commit, and one scheme with no actions;
- the guardrails as `xcodebuild` resolves them, for every configuration and SDK.

Adding any of these — a new attribute, setting, resource, file type or project object — is a reviewed change to `check.sh`. The gate was mutation-tested against each bypass that review found. It is a regex and allowlist gate, not a Swift parser.

### ADR 0020's Apple regression

ADR 0020 moved the instance PKI to ECDSA P-256 because Apple's TLS can neither present nor accept Ed25519. `FarSightTLSTests` holds that to the code (ADR 0021 Verification 1). Its seven live tests, each named `ADR 0020 live: …`, run against three Go servers from `fatline/internal/crypto/applefixture_test.go`. Each runs FatLine's own `ServerTLSConfig`, admitting only the fixture's operator leaf, and presents a different certificate: the P-256 fixture's server leaf, a leaf from another CA with the same subject, and an Ed25519 leaf. The tests check:
- URLSession completes TLS 1.3 mutual authentication over HTTP/2, with an identity formed in memory (no keychain item, no prompt) and trust pinned to the fixture CA and server name;
- `NWConnection` does the same over HTTP/1.1, pinning the server's key;
- neither reaches an Ed25519 server: the handshake fails before any trust callback runs, and a pass there would mean Apple's TLS changed, so ADR 0020 is revisited;
- the pinned trust refuses another name and another CA, and FatLine refuses a client with no certificate.

The offline tests need no server: the copied vectors decode, the identity forms in memory, Swift fingerprints a key as Go does, and the enrolment request template (ADR 0021 decision 3) rebuilds each of Go's six request vectors byte for byte, with CryptoKit verifying each signature.

`./check.sh` starts the servers after `swift build` and stops them after `xcodebuild test`. It names their addresses to the tests as `FARSIGHT_TLS_P256`, `FARSIGHT_TLS_FOREIGN` and `FARSIGHT_TLS_ED25519`, and to `xcodebuild test` with a `TEST_RUNNER_` prefix, which xcodebuild strips on the way to the runner. Without them, as in a plain `swift test` or Xcode's Test button, the live tests are skipped with a reason. A skipped test still counts in "Test run with N tests", so the check also requires all seven to report passed, by name, in each of its three runs. The scheme stays free of actions and variables, which its shape check requires, so Xcode's Test button always skips them.

To run the regression by hand, start the servers in one terminal, from the repository root:

```bash
go test -mod=vendor -c -o /tmp/applefixture.test ./fatline/internal/crypto/ \
  && (cd fatline/internal/crypto && FARCAST_APPLE_FIXTURE=/tmp/a.json /tmp/applefixture.test -test.run '^TestServeAppleFixture$')
```

They serve until their stdin closes: here stdin is the terminal, so Ctrl-D stops them. Two things make it this form rather than a plain `go test -run TestServeAppleFixture`:
- `go test` hands a test binary an empty stdin, so the servers would stop at once, and it applies a 10-minute timeout. A binary run directly has neither.
- The binary reads its vectors from `testdata/` relative to the directory it runs in, so it runs from `fatline/internal/crypto`.

Then, in a second terminal, from `FarSightKit/`:

```bash
export FARSIGHT_TLS_P256=$(plutil -extract p256 raw -o - /tmp/a.json) \
  FARSIGHT_TLS_FOREIGN=$(plutil -extract foreign raw -o - /tmp/a.json) \
  FARSIGHT_TLS_ED25519=$(plutil -extract ed25519 raw -o - /tmp/a.json)
swift test --filter FarSightTLSTests
```

When Go's PKI vectors change (`FARCAST_UPDATE_VECTORS=1 go test -mod=vendor ./fatline/internal/crypto/ -run Vector`, then reviewed), copy them again, from the repository root:

```bash
rm -rf farsight/client/apple/FarSightKit/Tests/FarSightTLSTests/Vectors/pki \
  && cp -R fatline/internal/crypto/testdata/pki farsight/client/apple/FarSightKit/Tests/FarSightTLSTests/Vectors/
```

### Snapshots and renders

`FARSIGHT_SNAPSHOTS=<dir> swift test` in `FarSightKit/` also writes the snapshot test's frames as PNGs. They are drawn offscreen, so they show layout, not the glass.

`FARSIGHT_RENDERS=<dir> swift test --filter RenderHarness` draws FarCast's own panels, the instances' chips, what their disclosures open and a host card, from the CLI's vectors through the real adapter and feed, healthy, with no reader, refused (a farcast of another schema), at the floor and with the tunnel down, and a group the reader may not read beside one it read, and writes them to `<dir>` as PNGs. `FARSIGHT_RENDER_DOCS=<dir>` may name world documents a rehearsal printed (`reader-missing.json`), read in place of the nearest vector. Keep `<dir>` outside the repository: nothing under `farsight/` may hold an image but FarCast's own wallpaper.
