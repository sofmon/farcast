# The macOS install wizard: design

Status: proposed 2026-12-21. Its first step, W1, a prototype that plays against fixtures, was built 2026-12-22 (§11), and W2, farcast's documents, kinds and `install --check`, 2026-12-23 to 2026-12-24, offline, W2b, the block that makes the project, W3, the line on stdin and `--verify-only`, W4, install's and the abandon's plans, and W5, progress events, 2026-12-24, W6, a record resumed, 2026-12-25, W7, release's plan, 2026-12-24 to 2026-12-25, and W5b, one plan for the whole FarCast, and W5c, the one yes that also opens the storage and a terminal's yes to the whole, 2026-12-25, offline, and W9, the records that let the app run the install, 2026-12-25, and W10, the app's core, 2026-12-30, offline, not walked; W8 has not been walked on its own, W11 and W12 are not built, and of W13's terminal part an install by a terminal's yes and its `release` by plan and confirm were walked 2026-12-27, in a project that was there before; install's `--plan`, `--confirm` and `--events` and a create gone on with were not (§11). All thirteen of its questions (§12) are answered, each with the recommended answer: Q1 to Q10 on 2026-12-21, when the operator added a rule, and Q11 to Q13, which the amendments for that rule raised, on 2026-12-22. The rule: the wizard is user first, so the user chooses what the app can offer, the region on a map among them, and never types it (§3).

On 2026-12-22 and 2026-12-23, having tried W1, the operator decided three more things: one yes installs the whole FarCast; the wizard is one window that shows the install and nothing else, a few panes at a time; and it asks first which cloud, so that FarCast is not taken for Google's. W1's screens were made again for the three on 2026-12-23. **§4's *The screens since 2026-12-23* says how they are, and governs wherever another part of this document still tells of the first ones.** The yes needs one plan for the whole, which farcast has since W5b, built 2026-12-25, offline (§5.14, §11), and the app's core reads since W10; no window of the app asks for it yet. Since W5c, built the same day, offline, that yes also opens the storage, and a yes at a terminal is to the same whole. On 2026-12-30 the operator answered two questions more: a quit of the app lets a running confirm finish (§12, Q8), and the app may also ask for the deletion of stored data that only the confirm found (§9).

*Kept in the repository 2026-12-21. Read at 64899e3. Every cited file that origin/main changed or added was read at bbbe4b5, and its line numbers are bbbe4b5's: `check.sh`, `docs/backlog.md`, `farsight/client/apple/README.md`, `UI/HUD/Minimap.swift`, `UI/WorldModel.swift`, and `HitTestTests.swift` and `WidgetFoldTests.swift` under `farsight/client/apple/FarSightKit/Tests/FarSightUITests/`. Paths are relative to the repository root. Nothing was run, built or tested for this document. [inferred] marks reasoning, as against something read in a file. [platform report] marks a fact about Apple or Google that came from one of the platform reports and could not be checked here, since nothing here reached the network.*

This design merges two proposals:
- Proposal A, the CLI contract first;
- Proposal B, the operator's experience first.

It was checked against four reader reports (the CLI's install contract, the Apple app, the records, and the platform) and against the files. Where the proposals disagree, the choice and its reason are given in place, or the disagreement is a question in §12. Where a proposal or a report was wrong, this design follows the file:
- the region shape farcast already holds is the device-coordinates line's, not the setup line's (`setupblock/lines.go:204-207`, `:490`);
- `reader grant`'s refusal of `--yes` is at `cli/readergrant.go:328-334`, with its message at :69.

The user-first amendments of 2026-12-21 were checked against three more reports (the wizard's inputs in farcast, the platform facts on regions, maps and Cloud Shell, and the app's side) and against the files.

One finding is this design's own. A quit guard on ⌘Q and the Quit menu item needs no attribute [inferred], but one that also covers Dock Quit and logout needs an attribute the app's source gate refuses, unless an attribute or allowlist line is added in a reviewed commit (§6).

Path shorthand:
- Go: `cli/`, `setupblock/` and `plan/` are under `farsight/cli/internal/`; `gke/` is `planck/internal/providers/gke/`.
- Swift: `App/` is `farsight/client/apple/FarCast/`; `Core/` and `UI/` are `FarSightCore/` and `FarSightUI/` under `farsight/client/apple/FarSightKit/Sources/`.
- ADRs: `A21`, `A23` and `A24` are `docs/adr/0021-farsight-native-client.md`, `docs/adr/0023-one-download-farcast.md` and `docs/adr/0024-paste-the-certificate.md`.
- Other records: `DES` is `docs/design/adr-0024-design.md`; `M3P` is `docs/design/adr-0024-m3b-plan.md`; `RB` is `docs/runbooks/adr-0024-m3b-install-walk.md`; `BL` is `docs/backlog.md` at bbbe4b5.

---

## 1. What this is and where it sits

- **PLAN 7.4.** The wizard is the "GUI version of `farcast install`, on macOS only" (PLAN.md:491). Its bullets are guided provider setup, the certificates shown beside the provider's console with one non-secret line pasted back, progress from the CLI's progress events, and the instance dashboard (PLAN.md:493-496).
- **PLAN 7.1** names two modes, the install wizard and the Connected view, and says 7.1 "adds what changes an instance and the bundled CLI" (PLAN.md:471).
- **ADR 0021's order.**
  - Step 1, the prototype against fixtures, covers "the wizard, with no backend change", and the wizard is not started (A21:265).
  - Step 3 is the CLI's consent protocol; step 4 is 7.1 (A21:267-268).
  - Decision 6 makes the wizard a native SwiftUI view over JSON. It meets VoiceOver and Dynamic Type from its first build (A21:210). It drives the bundled `farcast` through `--plan`, `--confirm <digest>` and progress events, never a bare `--yes` (A21:214-219).
  - Install has no plan yet. "The gated commands that write only to Google or to this machine, `install` and `release` among them, wait for step 3", and progress events are not built (A21:220).
  - The install wizard is macOS-only, because the thin clients never hold cloud credentials (A21:235).
- **Decision 9's limit.** Until 7.1 the app runs exactly `version`, `instances` and `world`, through the operator's installed `farcast`, and a test proves nothing else can run (A21:277-286). A live wizard before 7.1 needs that amended (Q1).
- **The bundled CLI, and ADR 0023's M5.**
  - 7.1 bundles `farcast` in the app, and the installed CLI ends with it (A21:268, :282; PLAN.md:471).
  - M5's row bundles the helper and the layers, and adds the Secure Enclave broker, and Developer ID signing only if Sofmon enrols with Apple (A23:190, :195, :323; PLAN.md:461). It comes with 7.1 or after it, and is not started (PLAN.md:461).
  - The broker hands the helper writer tokens only for `--confirm` (A23:195).
  - The wizard comes before M5, so the `farcast` it drives keeps its keys in files, and the app holds no key [inferred from A23:195-196].
  - So an instance the wizard installs before M5 has keys the app's broker will not use: a helper started with a broker pipe never opens a device-key file (A23:197). At M5 the app would then need a device add for it [inferred], and the device add is M3b.16, not built. The alternative is a helper run without a broker pipe, which uses the file keys and gives up the broker's rule for that instance [inferred]. No instance persists until FarSight is finished, so no migration is planned (AGENTS.md:48).
  - It must build on nothing M5 removes: no `--yes`, and no answered terminal question.
- **ADR 0024.**
  - The procedure is accepted: the installer, "the `farcast` CLI today, the FarSight app later", makes keys on the device and shows certificates, and a human pastes them (A24:4).
  - The three surfaces are proposed, and "the app never scripts the console page" (A24:92).
  - The guided default, the block with the console form beside it, is proposed (A24:105; Choices 7, :546).
  - The console surface is Choices 10: the system browser if Google refuses sign-in in an embedded web view, checked at no cost before the GUI install is built (A24:549, :575, :633).
- **Sequencing.** By the operator's decision of 2026-12-19 the wizard is next, and M3b.15 to M3b.18 wait behind it (DES:3402). The CLI's install from the paste was walked 2026-12-21. F1, F3 and F4 were fixed in 9d45b75, and F1 and F4 were re-walked the same day (RB:1176-1194, :1218-1230).

---

## 2. What exists to build on

### The CLI's install, as walked

- **The order.**
  1. The name, then its state (cli/install.go:393-405, :451-491).
  2. The inputs (cli/install.go:539-580), then the floor warning on stderr (:603).
  3. The IDs drawn, and a pending entry made at `keys_made` by one exclusive mkdir. A second install of the name is refused as raced (cli/install.go:605-621; farsight/cli/internal/config/pending.go:316-345).
  4. This Mac's reader and writer keys (cli/install.go:622-633).
  5. The setup printed, then `setup_shown` saved (cli/install.go:669-685).
  6. The line taken at the prompt (cli/install.go:711-735), then `coordinates_received` saved (:646-649).
  7. Verification (cli/install.go:740-757), then `verified` saved and the enrolment windows closed (:762-785).
  8. The project's clusters read as the reader (cli/install.go:795-805).
  9. The cost question (cli/install.go:816-822).
  10. The hand-off to a record (cli/install.go:824-830), then the create, the registry and the health check (:967-1068).
- **Nothing reaches Google before the line comes back** (RB:482). Nothing billable is made before the cost question (cli/install.go:117).
- **The writer's leaf is used once before the question,** for verification. Each role's leaf is exchanged at STS and its account impersonated (cli/enrolverify.go:176-194). That credential is not handed on, and the writer opens again after consent (cli/enrolverify.go:104-111). ADR 0024 allows this "at enrolment" (A24:188).
- **Resume paths exist.**
  - `--setup-only` on a pending entry shows the same setup and opens no key (cli/install.go:1070-1083).
  - `--coordinates` resumes before or after verification (cli/install.go:1106-1175), and finishes a stopped hand-off (:1240-1300).
  - `--abandon` prints the teardown block, then erases the keys and removes the entry (cli/installabandon.go:205-264).
- **Time bounds.** Verification retries for 10 minutes from one mark, waiting 5, 10, 20, 40 and 60 seconds, then 60 seconds each (cli/settle.go:21-27). The create polls every 15 seconds with no bound of its own (gke/gke.go:23, :279-314).
- **The paste's length, estimated.** The runbook expected the paste to run 3 to 10 minutes, since a grant after a new account is retried for up to 210 seconds (RB:506). The walk did not record it (RB:1074).
- **Walked durations.**
  - Verification settled in 5 and 7 seconds, and in 3 and 4 in the re-walk (RB:1075, :1226).
  - The create took 6 minutes (RB:1075).
  - `connect` took 4 minutes (RB:1079), and `reader grant` 1 minute at a terminal (RB:1080).

### What a GUI cannot drive today

- **No plan on install.**
  - A fresh run with no terminal is refused unless it is `--setup-only` (cli/install.go:380-383).
  - A resume with no terminal needs `--yes` (cli/install.go:1121-1123), the cost question's only answer without a terminal (:873-890).
  - `--abandon` with no terminal needs `--yes` too (cli/installabandon.go:206-208).
  - The app passes `-o json` (Core/CLI/CLICommand.swift:17), so it is never interactive (cli/connect.go:1134-1139).
- **No line join outside the prompt.**
  - Only the prompt joins a broken line, up to four pieces (cli/installsetup.go:475, :610-634).
  - `--coordinates` checks the answer as given (cli/install.go:1125).
  - The app's port does not join either (BL:811-814, B152). *(2026-12-30: since W10.5, offline, it joins by the rule of stdin, §5.4.)*
  - A line given with `--coordinates` sits in argv and the process list (DES:3306).
- **No machine-readable progress.** The verifying and provisioning lines print only at a terminal or with `-v` (cli/install.go:746-748, :997-999). No command emits progress events (A21:220).
- **Install's documents are bare.**
  - The setup document is `name`, `anchors`, `block`, `sha256` and `guide`, with no schema, stamp, project, route or state (cli/installsetup.go:245-283).
  - The guide's structured steps reach the JSON only (cli/installsetup.go:265-283).
  - No golden vector exists for install's setup, result or abandon: the directories under `cli/testdata/` are `app`, `coordinates`, `instances`, `kinds`, `plan`, `version` and `world`.
- **Refusals carry no kind of their own.**
  - Install's refusals are plain errors, and an error that names no kind is `internal` (cli/kinds.go:84-92).
  - Usage errors exit 2 with prose and no envelope (cli/kinds.go:23-24; cli/cli.go:227-228).
  - F7 left a refused line and a read-back mismatch `internal` until "the GUI install's" step adds their kinds (DES:2911).
- **Unchecked inputs.**
  - The cost limit is checked only to be above 0 (cli/install.go:569-578), so a value that is not finite may pass [inferred].
  - The region is never checked before the yes (cli/install.go:559-568). `Validate` lists clusters in every location (gke/client.go:192-201). §5.12 adds a catalogue to check it against.
  - Every cost figure is modelled on one region's prices, and install says so only after the create (cli/install.go:1612-1614; cli/pricedregion.go:10-22). §5.12 moves that before the yes.
- **Quitting after the yes.** A cancelled create returns the context's error (gke/gke.go:308-311), and `install` records `error` while the cluster bills (cli/install.go:1006-1011; RB:178). Such a record needs `release` and a new setup (BL:433-436, B82).

### The app today

- **Three commands, fixed.** `CLICommand` has `version`, `instances` and `world` (Core/CLI/CLICommand.swift:11-23). `cli/testdata/app/argv.json` pins them, and the Go test requires exactly three (cli/appargv_test.go:34-35). *(2026-12-30: since W10.8, offline, twenty lines are fixed there, §5.10. No window of the app starts any but these three yet.)*
- **No stdin, no streaming.** The child's stdin is the null device (App/ProcessExecutor.swift:145). Output is read once the child exits, and reads time out at 5, 10 and 75 seconds (Core/CLI/CLIReader.swift:28-38). *(2026-12-30: since W10.6 and W10.7, offline, a run can be given its stdin, and its stderr is handed on line by line, §6.)*
- **Quit kills.** Will-terminate sends SIGTERM, waits 500 ms, then sends SIGKILL (App/ProcessExecutor.swift:46-56; App/ConnectedApp.swift:39-50). *(2026-12-30: since W10.6 and W10.7, offline, what a quit does hangs on the kind of the run, and a running confirm is sent nothing, §6 and Q8.)*
- **A commit check.** Every document's commit must equal the app's (Core/CLI/CLIReader.swift:146-161).
- **The paths come first.**
  - Without confirmed paths the window is SetupView (App/ConnectedApp.swift:90-98).
  - The configuration directory must exist to be confirmed (Core/CLI/CLISettings.swift:102). *(2026-12-30: still so in Settings. An install takes one that is not there yet, §4 S0.)*
  - SetupView's step 2 still names `reader init` (App/SetupView.swift:21), which refuses a certificate-route reader (cli/readerinit.go:143-150).
- **Prepared for a wizard.**
  - `SetupLines` ports Go's line parsers and checks, "unused until the wizard" (Core/Setup/SetupLines.swift:1-15).
  - `InstanceName.isReadable` mirrors the name rule, F3's prefix included (Core/CLI/CLIDocuments.swift:497-507).
  - `PendingInstall` decodes `instances`' pending list (Core/World/WorldReader.swift:108).
  - Settings lists pending entries with no command (App/SettingsView.swift:226-241).
- **What the app claims.**
  - "The app itself opens no network connection and holds no key" (farsight/client/apple/README.md:7).
  - "No URL is ever handed to the system", said of the cards' links (UI/Panels/FarCastSurface.swift:1649-1651).
  - There is no web view (farsight/client/apple/README.md:15).
- **What the gate allows.**
  - Only Swift, JSON, Markdown, text, project and plist files, and one wallpaper (check.sh:388-393).
  - Attributes from a fixed list only (check.sh:429-451).
  - The app target has no tests of its own (check.sh:736).
- **Copy.** Both copy helpers use `clearContents()` and `setString` (UI/Panels/FarCastSurface.swift:597-604; App/SettingsView.swift:325-326). Their copies can then reach the operator's other devices through Universal Clipboard [platform report].

### Walk lessons the wizard answers

- **Where the operator got stuck** on 2026-11-16: what Cloud Shell is, where the project ID is, and where the script is. These are the operator's own account, not recorded in the repository. On 2026-12-21 a Cloud Shell block was first pasted on the Mac (RB:1201, deviation 2). Q11's answer removes the project ID from the wizard's path (§5.13).
- **Cloud Shell's habits** (RB:169-174):
  - a session resets when idle;
  - the browser may ask to confirm a large paste;
  - a block is copied to its closing tag;
  - a lone lowercase `y` answers its question (setupblock/shell.go:231-235).
- **The account is checked by eye before each paste** (RB:92).
- **The line came back broken in two** at the window's edge, in the walk and the re-walk (RB:1191, :1225).
- **Cloud Shell's history keeps the pasted blocks** (RB:1103).

---

## 3. Goals and non-goals

Goals:
- A person who has never used Google Cloud's console gets from "install" to a map that reads their instance. The provider's console is beside a guide, and no terminal is needed once `farcast` is found, but for a region newer than farcast's catalogue (§4 S2).
- The app drives the install that was walked, as separate `farcast` runs, and adds no second implementation (A21:213).
- Every act that costs money, writes to Google or erases keys is a plan the app renders and a `--confirm <digest>` the operator presses (A21:214-217). Since 2026-12-22 the install is one such act, for all of FarCast's parts (§5.14).
- Nothing leaves the Mac that the CLI's install does not already send, and nothing FarCast copies reaches the operator's other devices through the pasteboard. The line the operator copies in the browser is the browser's copy (§8).
- Every screen resumes from the pending entry or the record, whatever the app, the Mac or a terminal did in between.
- A pro skips the guide: the block, its digest and the certificates are one disclosure away.
- **User first** (the operator's rule, 2026-12-21). The user chooses, and never types, what the app can offer. Typing stays only where safety asks for it, as release's retyped name does; where ADR 0024's procedure is a paste, the block going out by Copy and the line coming back through the system's paste button; where the operator chooses to, as for another name or another amount; and in Cloud Shell, which the app cannot reach. Each input, and how it is offered:

| Input | How the wizard offers it | Typed |
|---|---|---|
| Where `farcast` is, until 7.1 | what the app finds in a fixed set of places, which the operator picks and checks; Choose… as today, and a dropped file (proposed) (§6, Q12) | never |
| The configuration directory | farcast's default, filled in (Core/CLI/CLISettings.swift:51-55) | never |
| Provider | Google Cloud, the only provider planck registers (gke/gke.go:27-29; cli/install.go:53) | never |
| Region | a world map, and beside it a list grouped by continent, from farcast's region catalogue, one region selected from the Mac's time zone (§5.12, §6) | never; a region missing from the catalogue is a terminal's `--region` |
| Name | farcast's suggestion, editable (§5.2) | only to change it |
| Monthly cost limit | three amounts drawn from farcast's floor, none selected; another amount as the exception (§5.2) | only for another amount |
| Project | a new one, which the block makes (Q11, §5.13); an existing one behind a disclosure, pasted | only as a pro's paste |
| The setup | Copy, then a paste into Cloud Shell (A24:4) | a paste |
| The block's question | a lowercase `y`, or under Q11 a billing account's number, in Cloud Shell (setupblock/shell.go:231-235) | in Cloud Shell |
| The line back | the system's paste button, or ⌘V (§4 S5) | a paste |
| Each plan | Not now or Confirm (§7) | never |
| Release's name | retyped before the confirm (cli/release.go:1192-1195) | yes, for safety |
| A teardown | Copy, then a paste into Cloud Shell | a paste |

Non-goals for v1 (proposed):
- Creating a project or linking billing from the app itself. The OAuth client that would need is "not planned" (A24:556). By Q11's answer the block does both, pasted by the operator in Cloud Shell, as an account that may use the billing account, and the app still holds no Google credential (§5.13).
- A map service or map tiles. The map draws data compiled into the app (§6).
- Fetching the region list. It is compiled into farcast and changes with a release (§5.12).
- Prices per region (Q13).
- Scripting the console page (A24:92).
- Holding or opening a key in Swift before M5's broker (A23:195).
- Fallbacks 1 and 2, which are not built; fallback 3 and the console route, by Q7 and Q6.
- A second device, an export or an import (Q10).
- *(A storage deploy was one until 2026-12-22. By the operator's decision the one yes installs DataSphere's keyholder with the rest, §5.14.)*
- Asking for Cloud Shell's ephemeral mode through a console address. Google documents that it does not work there [platform report]. S4 asks for it on Cloud Shell's own address instead, if W8 shows the block runs in it (Q2).
- Changing a pending install's values. The operator removes it and starts again, as the CLI requires (cli/install.go:145-147).

---

## 4. The flow, screen by screen

### Where the vision meets the platform

The operator's install vision is three surfaces side by side: the provider's console, a step-by-step guide, and a paste-and-drop surface (A24:78-80). That the console sits in an embedded browser, in the app's own layout, is the operator's own account, not recorded in the repository. This design keeps the guide and the paste surface in the app, and opens the console in the operator's own browser (proposed; Q2). The reasons that hold:
- Google blocks Google Account sign-in from embedded browser frameworks, and its OAuth policy names WKWebView among the web views that do not comply. Whether the console's own sign-in fails in a macOS web view is unverified (A24:55).
- A passkey or a security key cannot sign in to a site the app has not associated, so such an account cannot sign in inside the app's view [platform report].
- The app's claim that it opens no network connection would end (farsight/client/apple/README.md:7).

Two other costs can be avoided, so they are not reasons:
- WebKit passes every full address to Apple's Safe Browsing framework unless it is turned off (A21:86). ADR 0021 has tiles turn it off (A21:191), and a console view could too; no tile is built.
- A persistent web store would keep an Owner's Google session. A non-persistent store, as ADR 0021 decides for tiles on the thin clients (A21:175), would keep none once the view closes [inferred for the console].

An embedded console stays possible if the free check passes, but the passkey reason and README:7 hold whatever it finds.

So the three surfaces become two windows: the browser, and the wizard's window with the guide and the paste box.
- The app cannot place another app's window without the Accessibility permission [platform report]. It places its own window on the right of the screen and asks the operator to put the browser beside it.
- On the certificate route nothing is dropped. One line comes back, and the certificates go out by Copy (A24:92).
- For the provider, a file is offered for dropping only with fallback 1, which is not built (A24:121). The one other drop is the `farcast` executable on S0 and in Settings until 7.1, held to Settings' rules (proposed; §6, Q12).

### The process model: one run per step

Both proposals drive install as short, separate runs, not one long-lived child (proposed). The pending entry is the state between runs.
- A long child would still need the pending entry after a quit or a crash: two mechanisms for one state.
- It would turn stdin into a channel that takes requests.
- It could not meet ADR 0021's executing call, which accepts only `--confirm <digest>` (A21:216), or M5's broker, which gives a writer token only to a child started with `--confirm` (A24:190).
- Every resume path that one run per step needs already exists (§2).

### The screens since 2026-12-23

The operator's decisions, on trying W1:
- **One yes** (2026-12-22). Nobody would keep a FarCast without its tunnel, its monitor, its kernel or its storage, so no part is asked about by itself. What each part does and costs is shown, and "Install FarCast" agrees to all of them.
- **Only the install** (2026-12-23). No world map, minimap or container, and no travel between screens: an evaluation of the install on the world map, made the day before, was tried and not taken.
- **A steady ground.** The task stands on glass, blurred and darkened, that stays as it is, and the wallpaper shows between the panes.
- **Several panes a step.** Whoever presses something on the right reads on the left what it is. On a phone that help is behind a (?).
- **The way on is at the bottom centre:** Back, the steps, and Next.
- **Any cloud** (2026-12-23). The first thing chosen is the cloud: Google Cloud, Amazon Web Services or Microsoft Azure. FarCast is made for any cloud, and whoever installs it is to see that from the start.

So the wizard is one window with the wallpaper over all of it, a title pane, a help pane, the panes of what is chosen, and the bar. The next step slides in from the right; under Reduce Motion it is there at once.

| Step | What the user does | Of the first screens |
|---|---|---|
| Welcome | reads what it takes; or, where this Mac holds an install already, picks it to go on with, or a new one; until 7.1, picks the found `farcast` first | S0, S1 |
| Cloud | picks one of three, none picked beforehand: Google Cloud, or presses one of the two in development and reads that it cannot be installed there yet | none |
| Place | picks a region on the map, in the list, or among the four nearest | S2 |
| Limit | picks one of three amounts, none picked beforehand, or types another | S2 |
| Name | takes the suggestion, draws another or types one; a new project, or one they have | S2 |
| Keys | reads that the five choices stay from here on, and presses Make the keys | S3 |
| Connect | five small steps in Google's pages, in the browser, then the line back and Check it | S4, S5, S6 |
| Install | reads the six parts with their costs and five terms, and presses Install FarCast or Not now; watches the parts come up; opens the map | S7, S8, S9, S10 |
| (a removal) | in the same panes, with Remove it in the bar's place, and beside it Keep it, or Not now for a FarCast that was made, whose release may have begun before | SA, release |

- **The cloud.** Welcome and the bar name no provider; Google is named from the Cloud step on, and the step that goes through its pages is called Connect. What FarCast costs a month there is in the help once Google Cloud is picked, and in a smaller window, where the help is behind the (?), on its card. "In development" is the operator's wording: planck has no adapter but GKE's, and none for EKS or AKS is begun. The clouds stand alike, by name in the app's own type and under one drawing. They have no logos, by the operator's decision of 2026-12-23: their owners' pages, read that day, ask for written permission to show the Google Cloud, AWS or Azure logo in another's app, and a cloud added later, beyond these three, then needs no more than its name.
- **The bar.** A step been to can be looked at again, but for the choices of an install gone on with later, which this window does not know. Before the keys are made its choice opens again; after, it shows what was chosen, and the way to remove the install. While the keys are being made no other step opens. A step not yet reached opens by Next alone. Where Next is closed a line over the bar says why. The same line says, on another step, that the install stopped, was planned anew or is ready, or that the check with Google stopped, and where to go. The yes is not in the bar, and Return does not give it.
- **The help** follows what was pressed. A tile that only explains has a (?), so it is not taken for a choice, but for the six parts on a phone and those already up; a choice has a ring once it is picked. In a window narrower than 1060 points or lower than 690 the help lies over the panes and is closed by its X or Escape.
- **What must be known before the yes stands beside it, unpressed:** the total and each part's cost, which for an install gone on with later is what the plan adds for the parts not up yet; that Google's own fee, about $73 a month, comes on top where the billing account already runs a cluster (ADR 0003); that Google bills until it is removed; that the bill can pass the limit; that the master storage keys are only on this Mac, and that losing them loses the data; who the public address lets in; and what this app sees.
- **For whoever wants all of it:** "Read it first…" shows the setup with its SHA-256, both certificates and what Google learns; "Every detail…" shows every fact of the plan and its digest. Each opens over the panes.
- **While it installs** the screen says that the window may be closed and that FarCast must keep running. That sentence is the only guard until W11's. *(2026-12-30, by the operator's second answer to Q8: farcast finishes a running install without the app. So on a Mac the page now says that farcast goes on even if you quit FarCast, and a tablet or phone still says to keep it open. A removal's page asks to keep FarCast open while its teardown is still to come. The quit guard was built in W10.20, offline, and not in W11, §6.)*
- **A stop** keeps what is up and says that it bills, or, with nothing up yet, that the cluster may be there and bill. Look again plans what is missing and asks again; a cluster in an error state can only be removed.
- **At the end** the app offers a copy of the storage keys, as `farcast storage key export` makes one. In the prototype the button saves nothing and says so. *(2026-12-25, the operator's answer: the app may run that line, ADR 0021 decision 9 as added to that day. The operator picks the place in the system's save panel and types a passphrase, twice [proposed], which reaches farcast on stdin alone. W10 and W11 build it.)* *(2026-12-30, offline: farcast's half was built in W10.1, which says that a copy is there only once it is whole, and the app's in W10.21. The button opens a page, "Keep a copy of the storage keys", with the place, the passphrase typed twice, what a copy gives away, and that it has only the keys of that day. In the end the page says that the copy is saved, that none was made, or that FarCast cannot tell. The first screen offers it too, in the help of an instance that is up. The prototype plays the page and saves nothing. The system's save panel is W11's.)*

The process model below the screens is as designed: S0 to S10 and SA stay the states of `InstallFlow`, but for S9's three, which are gone.

### The screens as first designed (2026-12-21)

Every run begins `--config <config> -o json`. "New" marks a CLI form this design proposes (§5).

| # | Screen | What the app runs | What leaves the Mac |
|---|---|---|---|
| S0 | Start | `version` and `instances`, as today; the finder's stat calls, which run nothing (Q12) | nothing |
| S1 | Before you start | nothing | nothing |
| S2 | Basics | `install --check` alone for the offer, then `install --check …` with the inputs (new) | nothing |
| S3 | This Mac's keys | `install --setup-only …` | nothing |
| S4 | Set it up in Google | `install --name $INSTANCE --setup-only` on a resume | the browser, as the Owner; under Q11 the block also makes the project and links its billing |
| S5 | The line back | nothing until Check | nothing |
| S6 | Checking with Google | `install --name $INSTANCE --coordinates - --verify-only` with `--events` (new) | STS, IAM Credentials, IAM's API |
| S7 | The cost question | `install --name $INSTANCE --plan` (new) | STS and IAM Credentials as the reader, then one cluster list and the named cluster's read in the asked region (§5.6, fact 3) |
| S8 | Creating | `install --name $INSTANCE --confirm <digest>` with `--events` (new) | the plan's reads again as the reader (STS, IAM Credentials, the two cluster reads), then the writer's exchange, the create, its polls up to their bound, the registry |
| S9 | Next steps | `connect`, `reader grant` and `kernel deploy`, each `--plan`, then `--confirm` | the cluster's writes, the load balancer, IAM grants, the kernel's image if the registry lacks it |
| S10 | The map | `world $INSTANCE` on Refresh, as today | as today |
| SA | Abandon | `install --name $INSTANCE --abandon --plan`, then `--confirm` (new) | nothing; the teardown goes through the browser |

**S0, Start.**
- Entry points: SetupView, rebuilt (App/SetupView.swift:8-50); the Connected view's empty state (UI/ConnectedWorldScreen.swift:36-44); and a menu command. A control on the map itself would need a HUD region the cameras avoid [inferred from the app report]; a menu command needs none.
- Until 7.1 the first row is "Where is farcast?": Settings' existing paths and Check.
  - The row lists the copies of `farcast` the finder found in a fixed set of places, each with its path and Settings' verdict on it (§6, Q12). None is picked for the operator. A pick fills the path, and Check runs `version` and `instances` on that copy alone, as today. Choose… stays, as today, for a copy kept anywhere else, and a dropped file joins it (proposed).
  - This is a wall for a non-technical person: a `farcast` just saved by a browser is not yet runnable (§6). 7.1 removes it, because the app then bundles `farcast` (A21:268, :282; PLAN.md:471). M5, with 7.1 or after it, adds the broker, and signing only if Sofmon enrols with Apple (PLAN.md:461). The screen says so.
  - Settings refuses a missing configuration directory today (Core/CLI/CLISettings.swift:102). For the install flow it accepts one whose parent exists, and farcast makes it at S3's run (proposed). The pending entry's create calls `Dir.Ensure`, which makes the directory 0700 and refuses one that its group or others can reach (farsight/cli/internal/config/pending.go:326; farsight/cli/internal/config/config.go:47-66). So the app makes no directory. *(2026-12-30, built in W10.18, offline: for an install a directory that is not there yet is no problem, if its parent is there, not everybody on the Mac can write into that parent, and it is not inside the app. Settings itself still asks for one that is there.)*
  - A missing directory reads as the default configuration (farsight/cli/internal/config/config.go:75-82), so `version` and `instances` should still run before S3 [inferred]. *(2026-12-30: they do, `install --check` too, and none of the three makes the directory. A Go test holds it, `TestTheAppsFirstLinesMakeNoDirectory`.)*
- Pending installs, from `instances`' pending list (Core/World/WorldReader.swift:108), each with its state, its age, Continue and Remove.
- One install flow at a time (proposed). While a run of one install is live, Continue and Remove on every other entry are disabled, with the reason given ("another install is running"), and "Install a new instance" with them.
- Two cards: "Install a new instance", and "Add an instance you run elsewhere", shown and disabled (Q10).

**S1, Before you start.**
- A checklist, by Q11's answer: a Google account; billing set up in Google Cloud; a browser; about 20 minutes [inferred from the runbook's estimate of the paste (RB:506), which the walk did not record, and §2's walked durations].
- It says the setup makes a new project for this instance, because one project per instance is the full separation (AGENTS.md:48), and that the account must be allowed to make projects (§5.13).
- "Help me set up billing" opens a guide-only page: sign in; check the account picture, never a work account (RB:92); set up billing.
- For a pro who keeps an existing project (S2's disclosure), "Help me find my project" opens the guide S1 had before Q11: check the account picture; link billing if the project has none; copy the project ID from the picker.
- Its buttons open fixed console addresses in the browser, with no project and no account in them (proposed).

**S2, Basics.** Where it runs, then its name, then its limit. The region comes first because the floor's caveat depends on it [inferred]. The screen opens by running `install --check` alone, which returns the offer: the region catalogue, the floor, the cost choices and a suggested name (§5.2). Nothing on this screen is typed unless the operator wants another name or another amount.
- **Where it runs: a map, with a list beside it** (§5.12; the view in §6).
  - A world map drawn in the app from compiled land data, with a dot at each region in farcast's catalogue. A click selects the nearest region within reach. A click on dots too close to tell apart zooms in on them, and selects nothing.
  - Beside the map, the same regions as a list grouped by continent, places in alphabetical order within each [platform report for the HIG's advice on ordered lists]. A selection in either is the selection in both. The list is also the keyboard's and VoiceOver's way through the map (§6).
  - One region is selected when the screen opens: the one the catalogue gives for this Mac's time zone, read on the Mac with no permission and nothing sent (§8), or `us-central1`, the CLI's default (cli/install.go:54), when the catalogue does not list the time zone. A line says which: "Chosen from this Mac's time zone. Pick another if you like.", or, where the catalogue lacks the time zone, "farcast's default region. Pick the one nearest you."
  - The selected region shows its place, its country and its ID.
  - A region with restricted access, me-central2 today, is drawn apart, with its reason. It can be selected after a check box saying the operator's billing qualifies, since farcast only warns on it (§5.2, §5.12) and Google, not the app, decides who may use it [inferred].
  - Under the list: "Regions as of" the catalogue's date. A disclosure, "My region is not here", says that a region Google added since this `farcast` was built can be used from a terminal with `farcast install --region`, which warns and goes on (§5.12). The app offers only the catalogue's regions and takes no typed region, because a typo there is met only at the create, after the yes (§5.6, fact 3). So a region newer than the catalogue is the one input the wizard leaves to a terminal, until a newer `farcast` lists it.
- **Name:** farcast's suggestion, two plain words drawn at random (§5.2), in an editable field, with "Another" for a new draw. An edited name is checked as typed by `InstanceName.isReadable` (Core/CLI/CLIDocuments.swift:497-507), which refuses F3's prefix.
- **Provider:** Google Cloud, fixed. It is the CLI's default (cli/install.go:53, :1488-1495).
- **Project:** a new one, which the block makes for this instance (Q11, §5.13). One line says so: "Your setup makes a new project for this instance and links it to your billing." Nothing is entered.
  - "Use a project I already have" is a disclosure for pros. Its field takes the project's ID through the system's paste button or ⌘V, and a help pane says where to find it. Digits alone get "that is the project number". Spaces or capitals get "that is the project's name" (proposed).
  - Where `install --check` says that project already holds an instance or a pending install on this Mac (§5.2), the screen warns that one project per instance is the full separation, and Continue still works (proposed).
- **Monthly cost limit in USD:** three amounts from farcast's `cost_choices` (§5.2), USD 100, 200 and 400 at today's floor, and "Another amount…" [inferred from §5.2's rule and cli/floor.go:93-105].
  - None is selected when the screen opens, and Continue stays disabled until one is chosen. A selected amount would be a default, and the limit has none: it is mandatory and chosen (cli/install.go:138, :569-578). VoiceOver reads the group's value as "no limit chosen" until then.
  - "Another amount…" opens a number field, checked by `install --check` (§5.2). It is typed, as an edited name is, and only by choice.
  - Beside the choices is the floor, from farcast's own figures, never the app's arithmetic: the cluster line, modelled and unmetered, then the carrier, the tunnel, the key holder and the kernel (cli/floor.go:93-105).
  - The floor is labelled with the region and date of its prices, us-central1 as of 2026-06 (technocore/pricing/pricing.go:34-35). With any other region selected, farcast's caveat comes under it, before any key is made: the figures are modelled on us-central1's prices, Google's prices in the selected region may differ, and TechnoCore acts on the model until a bill is confirmed (§5.12). The map shows no price per region, because farcast holds none (Q13).
  - A limit below the floor gets farcast's warning, which does not refuse (cli/floor.go:122-133).
- The screen says the install creates only the cluster, and that the carrier and the tunnel come with Connect, which shows its own cost.
- Continue runs `install --check` with the inputs (§5.2). Every verdict on this screen comes from it.

**S3, This Mac's keys.**
- "FarCast now makes two pairs of keys on this Mac. Nothing is sent anywhere." That is true (RB:482).
- The app runs `install --name $INSTANCE --new-project --region <region> --cost-limit <cost_limit> --setup-only` (Q11, §5.13), or `--project $PROJECT` in place of `--new-project` on the pro's path, and keeps the setup document in memory.

**S4, Set it up in Google.**
- **The console:** one button, "Open Cloud Shell in your browser". It hands one fixed address to the system browser, with no project and no account in it. The block sets its own project (setupblock/shell.go:206) and asks about it by name (:231-235), so the address needs none.
  - That address is Cloud Shell's own, asking for its ephemeral mode and its terminal alone (proposed; Q2). Google documents `ephemeral` for Cloud Shell's own address, and says it does not work on a console address [platform report]. `show=terminal` is documented only inside Open-in-Cloud-Shell links, which require a repository, so whether it works without one is unverified, and W8 checks it [platform report].
  - An ephemeral session would keep the pasted block out of the persistent home directory and its shell history, which kept the walk's blocks (RB:1103) [inferred, as the platform report's own inference].
  - Whether an ephemeral session with no repository has the Owner's credentials is unverified [platform report]. So the address holds only if W8's free walk shows the block runs and ends complete in that mode. Otherwise it is Cloud Shell's plain address. *(2026-12-27, the terminal walk: still open. A block pasted at this address could read nothing, and the same block could read nothing at the plain address either, until the operator pressed Authorize there. From then on every block ran. So the authorization was missing, and an ephemeral session that has it was not tried. Both addresses gave a terminal with no repository named. Until a walk shows the setup end complete in the ephemeral mode, S4 takes the plain address, by Q2's answer.)* *(2026-12-30, W10.17, offline: the app has the plain address, with the terminal alone, and nothing opens it yet.)*
  - An ephemeral session ends when it closes, so a second paste starts in a fresh session [inferred]. The blocks need nothing from an earlier session: each sets its own project and makes its own temporary files (setupblock/shell.go:202-213), and the runbook calls them self-contained (RB:170).
- **The guide,** five steps (proposed):
  1. Check the account picture: it must be the account you mean.
  2. "Cloud Shell is a terminal inside your browser, run by Google and signed in as you. It is not Terminal on this Mac." Authorize it if it asks. *(2026-12-27, the terminal walk: by Google's own page the question comes when a command first needs the account, so after the paste and not before it. In the walk it was seen only after a reload, with a block that repeated one read; whether the two pastes before had brought it up unseen is not known. Until it was answered nothing could be read, and nothing said why. Tried offline that day with a stand-in for `gcloud`: in such a window the setup for a named project waits 50 seconds and then says that an API was refused, the setup for a new project stops at once and names the cause in passing, and both teardowns stop at `project number: not read`. So the block has to wait for the answer itself, and W11's guide puts Authorize after the paste [proposed; the runbook's T1].)* *(2026-12-27, both built the same day, offline: every block makes one harmless read before its first other call, and where Google refuses it asks for Authorize, tries again every 5 seconds, 40 times in all, and goes on by itself, or stops and says why, with nothing changed. What is typed while it waits answers none of its questions. In the block that makes its project this comes before the question, in every other block after it. The app's guide has Authorize as its third step, after the paste, and its list of what can go wrong names a block that waits or stopped for it.)*
  3. Copy the setup, paste it into Cloud Shell, and allow a large paste if the browser asks.
  4. The block asks once whether to make the new project, link its billing and create the setup, and names the project (§5.13). If it names one billing account, type a lowercase `y` alone and press Return. If it lists several, type the number of the one this instance should bill to, and press Return. In a new project that is expected to be the block's only question; the counts' question below comes only if a read fails [inferred, §5.13]. On the pro's path the block names your project instead, and takes a lowercase `y` alone; that `y` answers this first question only.
  5. Wait for the block to say its setup is complete. Copy the one line it prints after asking you to paste it back (setupblock/blocks.go:124-125). Copy all of it, even if it wraps.
- **If the block asks a second question,** on either path: "A Workload Identity count is not 0, or was not read in full. Go on?" (setupblock/counts.go:35). Both questions name the project, and this one ends `[y/N]` (setupblock/shell.go:231-235), so the guide shows each one.
  - It means that something already running in this project's Kubernetes could change the project's trust settings or IAM policies, or that the block could not read all of them (setupblock/counts.go:148-152).
  - In a new project it may come if a read fails right after the block enables the APIs (§5.13) [inferred].
  - The recommended answer is no, unless you know why the project grants those rights. On the pro's path, use a fresh project instead, since one project per instance is the full separation. In a new project, paste the same setup again, which reads the counts again [inferred].
  - A no stops the block before it creates anything, and the APIs it enabled stay enabled (setupblock/counts.go:36).
- **Pictures:** drawn landmarks for the Cloud Shell button, the project picker and the account picture, and a picture of each question (Q3).
- **For pros:**
  - the block, monospaced, with its SHA-256 and Copy;
  - the block's own labelled lines, in its words. Not `guide.steps`, which are the console route's steps (cli/installsetup.go:239-244), a route v1 does not offer (Q6);
  - both certificates, each with Copy;
  - a line telling them to paste only what their own FarCast shows (proposed copy, adapted from A24:105).
- **If the block ends not complete:** the guide lists each line it can end with, and what to do about it (proposed). *(2026-12-30, W10.16, offline: the app's list has one entry for each cause that the block names, under the place where it stopped: the start, the new project, its billing, or any other line of the setup. Each has the block's own remedy: paste again, see to the billing first, look in the console first, ask whoever has to allow it, or remove the install and start over. A taken ID and a create that may still be running are answered by another paste. A test holds every quote to the block's own text.)*
  - A refused line that names a policy: this route cannot go on. The wizard leads to Abandon (SA) first, whose teardown paste removes what the partial setup made, and only then names the policy and the terminal's fresh install with `--google-made-key` (Q7). FarCast never asks you to relax a policy (A24:124).
  - "the message names billing": S1's billing page, then paste again.
  - Under Q11, the project's create refused, by a policy, a permission or a quota: the block stopped with nothing made (§5.13). The wizard leads to Abandon (SA), whose "Erase anyway" fits here, since the teardown block stops when the project cannot be described (setupblock/blocks.go:309-313), and then to a fresh start with "Use a project I already have" (S2). *(2026-12-24, W2b: a create that reports a failure may have made the project, so the block looks for it before it says refused. It names the cause where it knows it: a policy, a permission, the quota, the terms, an ID Google does not take, or one that is taken. For the terms, once they are accepted in the console, for a create that may still be running and for a taken ID, the first remedy is to paste again. For a policy or a permission it is to ask an administrator, and for the quota to ask Google, or else Remove. For an ID Google does not take it is Remove.)*
  - Under Q11, the project's ID taken: Remove, and start again, which draws a new one (§5.13). *(2026-12-24, W2b: a drawn ID is almost never another's by chance. It is most likely this very project, still being made, or made while Cloud Shell was signed in with another account. So the block says to check the account and paste again first, and to remove the install only if it stops there again.)*
  - Under Q11, no open billing account: S1's billing page, then paste again. Nothing was made.
  - Under Q11, the billing link refused after the project was made: the billing account's IAM policy does not give the signed-in account Billing Account User, or the billing account holds as many linked projects as its quota allows [platform report]. Paste the same setup again: the block keeps the project, asks the billing question again, and takes another billing account (§5.13). With none the account may link, Abandon (SA), whose "Erase anyway" fits, since nothing but the project, holding none of FarCast's objects, was made [inferred].
  - Under Q11, a stop after the project was made and linked: paste the same setup again. The block keeps what exists, as its other steps do (§5.13).
  - "the message names no policy": check the account picture, and that the account is the project's Owner [inferred: the likeliest cause].
  - "the ID may be a deleted one": Remove, and start again, which draws new IDs (cli/install.go:605-621).
  - "project number: not read" (setupblock/shell.go:242): check the account picture and the project ID. If the project ID is wrong, Remove and start again, since the block sets its own project (setupblock/shell.go:206).
  - Any other refusal, a limit or a validity among them (setupblock/shell.go:107-128): paste it again, as the block itself says (setupblock/shell.go:273). If it ends the same way, Remove.

**S5, The line back.**
- A text area under the guide, always visible.
- The operator pastes with ⌘V or the system's paste button. The app never reads the pasteboard's contents itself; it reads only the change count, in a paste it handles itself and never on typing, to clear the line later (§6, §8).
- `SetupLines`, with B152's join *(2026-12-30: built, W10.5)*, answers before anything runs: the setup line; broken across lines, which FarCast will join; or not this install's line, naming a field and never a value.
- On the certificate route farcast takes a bare project number at every state, the console guide's answer (cli/installsetup.go:405-417). v1 offers no console route (Q6), so until that route is walked the wizard refuses a bare number before anything is spawned, since `SetupLines` checks with bare numbers off. `--verify-only` refuses one too (§5.5).
- Check moves to S6. *(2026-12-30, W10.16, offline: where farcast kept the line of an earlier check, the box may stay empty, and the check goes on with what was kept.)*

**S6, Checking with Google.**
- Each role's token, then each provider read back, retried for up to 10 minutes (cli/settle.go:23).
- "Usually a few seconds; Google can take up to 10 minutes." The next try's time comes from the progress events.
- At the bound: "Google has not accepted the setup yet", with Try again or Remove.
- A refused line names its field. A provider that reads back differently is final, and Remove is the advice.

**S7, The cost question.**
- Drawn from the install plan (§5.6): the name, the project, and whether the block made it for this instance (Q11); the region, with the caveat where farcast's prices are another region's (§5.12); the cluster's name, `farcast-$INSTANCE` (cli/install.go:55); the cost limit and the floor; the route, this Mac's certificates.
- It says: "Google bills the cluster from its create until you release it."
- The buttons are Not now, the default, and Create.
- Not now leaves the install pending and verified, as the CLI's "no" does (cli/install.go:816-822).

**S8, Creating.**
- A list of phases with the elapsed time, and no invented percentage: the hand-off, the writer, the cluster requested, waiting for Google (6 minutes in the walk, RB:1075), the registry, the health check.
- The Mac is kept awake.
- There is no Cancel. Quitting asks first (Q8). *(2026-12-30: once farcast has begun, it only says that farcast goes on.)*
- farcast stops waiting for the cluster at a bound of its own (proposed, §5.6). The screen then says that the cluster may still be created and billing, and offers Check again, which is the record's resume by plan (W6), and Release (Q9). So a stuck create is never a dead end.
- A registry failure is a warning, as on the CLI (cli/install.go:1025-1030).

**S9, Next steps.** Three plan screens, each with its own yes, and each skippable:
- **Connect:** `connect --plan`, then `--confirm`.
  - Its first plan reads no cluster (`cli/testdata/plan/connect_first_unread.json`, `cluster_identity` `none`), so it works before the reader is granted.
  - Its cost is in the plan: about USD 18 a month for the load balancer, and about USD 11 for FatLine and Shrike (farsight/cli/README.md:619).
- **Let this Mac read it:** `reader grant --plan`, then `--confirm`.
  - It never takes `--yes` (cli/readergrant.go:69, :328-334), so its plan is the app's only route.
  - It may wait up to 8 minutes for the cluster read (cli/readergrant.go:36-40).
- **Watch spending:** `kernel deploy --plan`, then `--confirm`.
  - Neither install nor connect deploys TechnoCore (cli/install.go:967-1068; farsight/cli/README.md:619), so until this step runs nothing meters, warns on or acts on the limit typed at S2: `world` shows `spend` `kernel_absent` (RB:1078).
  - TechnoCore meters the instance's cost from its workloads' requests, warns at 50%, 75% and 90% of the limit, and stops applications only (cli/kernel.go:168-173).
  - Its plan reads the cluster as the reader (`cli/testdata/plan/kernel_deploy.json`, `cluster_identity` `reader`), so it comes after reader grant.
  - Its plan's cost fact is the instance's full floor, the kernel's one replica among its lines (cli/connect.go:947-952; cli/floor.go:102-103). It took under a minute from a terminal (RB:1082).
- This is the walk's order, connect, reader grant and then kernel deploy (RB:1079-1082). Install's result names the first two in that order (cli/install.go:306).

**S10, The map.** The Connected view opens on the new instance. A skipped S9 step shows the existing reader guidance. A skipped Watch spending says in plain words that nothing watches spending against the limit until it runs.

**SA, Abandon.**
- The same two-window layout.
- The plan carries the teardown block, its SHA-256, what is erased, and why there is no block where there is none (§5.7).
- The text: "Google keeps the setup (a pool, two providers, three accounts) until a project Owner pastes this teardown into Cloud Shell. FarCast cannot read the result."
- A paste can end "Teardown complete." with the pool kept, when its pool line says the pool still holds a provider (setupblock/blocks.go:340-351; RB:162). The guide says to paste again until the pool's line reads deleted or absent (setupblock/shell.go:847, :852).
- The confirm, which erases this Mac's keys, is offered after "I saw Teardown complete, and the pool's line reads deleted or absent", or "Erase anyway" (proposed). The guide says the pool's line decides, not the last line. *(2026-12-27, the terminal walk: both lines count. The first paste of `release`'s teardown said `pool: deleted` and still ended `Teardown not complete`, with the three accounts kept. A second paste of the same block deleted them and ended `Teardown complete.` So the guide is to say: paste again until the pool's line reads deleted or absent and the last line is `Teardown complete.` [proposed; the app's help says so since 2026-12-27, and that a refusal by a policy, or a stop before anything was removed, is not mended by another paste]. The abandon's own teardown was not part of this walk; an earlier form of it was walked 2026-12-21.)* *(2026-12-27, fixed the same day, offline: neither teardown takes a provider it has just deleted from Google's list any more, so one paste is expected to be enough, and a pool that is kept holds a provider of another device, or one whose delete was refused.)* The digest binds the block's SHA-256, so the block pasted is the block confirmed.
- The confirm removes `pending.yaml`, which holds the only copy of the IDs the block needs (BL:438-441). So after it the block stays shown, with Copy, marked as the last copy, until the operator dismisses it. Once it is dismissed or the app quits, FarCast cannot show it again [inferred]. *(2026-12-30, offline: closing the window loses nothing, since the text belongs to the app, and a quit that would lose it asks first, §6. Another plan prints it again as long as the abandon was not agreed to, and `release` run again as long as the instance's record is there. After an abandon that stopped half way perhaps nothing does, and after a removal that is done nothing does.)*
- Under Q11 the teardown leaves the project the block made, holding none of FarCast's objects but still linked to billing, its APIs enabled (§5.13). The text says so, and that it bills nothing [inferred, as RB:329 infers for a new project], and shows where the console shuts a project down.

---

## 5. What farcast adds: the contract

All of this is proposed. Nothing here changes what an existing path does; every new form sits beside today's. Two texts of a terminal's fresh install change: it warns on a region outside the catalogue, and its cost question gains the region caveat (§5.12).

### 5.1 Rules for every new document

- One JSON document on stdout, with `schema`, `kind`, and the `farcast` version and commit stamp, so the app's commit check applies (Core/CLI/CLIReader.swift:146-161).
- A golden vector for each, under `cli/testdata/install/` and `cli/testdata/events/`, copied byte for byte into the app's vectors.
  - check.sh:417 copies a fixed list of directories, `app coordinates instances kinds version world`, and the gate fails unless the Kit's set equals it (check.sh:403-407).
  - So the list gains `install` (W2), `events` (W5) and `plan` (W10), the last because the app is to decode plans (§6). Each is a reviewed change to `check.sh`, as M3b.12's one line was (M3P:80), and §13 lists them. *(2026-12-30, W10, offline: `plan` is in the list. So are two that this had left out: `storage`, farcast's answer to a copy of the storage keys, and `replay`, the answers that the test of one whole install needs beside the others (§11, W10).)*
- Swift's decoders and the vector copies move in the same step as the Go change (M3P:80). So W2 owns the install documents' and the kinds' decoders, W5 the events', and W10 the plans', whose Go vectors under `cli/testdata/plan/` exist today. *(2026-12-30, W10, offline: a member that is added joins its schema where nothing that was there changes its meaning, as `missing` did in the listing. So `busy`, §5.9, and `cluster_asked` are in the listing's schema 3, and `own_parts`, §5.2, in the check's schema 2. `cluster_asked` says of an instance whether its cluster may have been asked for, and so be there and bill. It is false only where `release` takes the record for an install that asked for none, and a listing without it reads as true.)*
- No document names an account, an email, the project's number or a principal beyond what install already prints on stdout. The setup block already carries every ID (cli/installsetup.go:239-244).
- No document carries anything the number can be recovered from. Every other field of the setup line is in the block, so where a document binds the number it does so by a keyed hash (§5.6).

### 5.2 `install --check` (new)

- It reads local state only, writes nothing and makes no key.
- **Alone,** with no input, it returns `kind: install_check` with the offer S2 opens on:
  - *(2026-12-30, W10.2, offline: before the offer, `own_parts`, whether this `farcast` can install, by the rule the plan uses. Its verdict is `carried`; `not_release`, where it carries FarCast's parts and they are no release's, or one that an install needs is not among them; `from_checkout`, where it carries none and found a checkout to compile them from; or `no_source`, where it carries none and found no checkout.)*
  - the region catalogue (§5.12);
  - the floor: `floorFull`'s lines, its total and its metered part, in cents, and the region and date of its prices (cli/floor.go:93-105; technocore/pricing/pricing.go:34-35); *(2026-12-30, W10.3, offline: the lines add up to the total, and the metered ones to the metered part.)*
  - `cost_choices`: three amounts in cents: the smallest multiple of USD 50 at least USD 20 above the floor's total, so the lowest leaves room for applications, then twice and four times that. At today's floor of USD 77.42 (`floor_month_cents` 7742 in `cli/testdata/plan/kernel_deploy.json`) they are USD 100, 200 and 400 [inferred]. None is marked as a default, since the limit has none (cli/install.go:138);
  - `suggested_name`: two words drawn at random from a word list compiled into farcast, joined by `-`, held to `ValidateInstanceName` (farsight/cli/internal/config/instance.go:537-560), and drawn again while the name is taken on this Mac (cli/install.go:451-491). The words come from nothing on the Mac or in the account, so the name tells Google nothing about the operator [inferred]. None names FarCast or comes from the Hyperion Cantos, so the name adds no mark of its own [inferred]. The instance is marked as FarCast's anyway: its cluster's name begins `farcast-`, and its resources carry the labels `managed-by: farcast` and `farcast-instance` (cli/install.go:55, :918, :1462-1466). AGENTS.md keeps such marks until a separate decision (AGENTS.md:52). "Free" means free on this Mac only, since nothing reaches Google before the line (RB:482); a cluster of that name in the project is the plan's read to find (§5.6, fact 3), and a new project holds none [inferred].
- **With inputs,** the same as a fresh install's, it returns the offer and:
  - a verdict per field: name (`ok`, `shape`, `reserved_prefix`); project (`ok`, `shape`, or `new` under `--new-project`, §5.13); region (`ok`, or the warnings `not_in_catalogue`, `restricted` and `not_region_shaped`, never a refusal); cost limit (`ok`, `not_positive`, `not_finite`);
  - the name's state, as `readNameState` and `dispatch` tell them apart (cli/install.go:451-533): `free`, `pending`, `recorded`, `hand_off_unfinished`, `no_pending_yaml`, `pending_unreadable` or `device_add`;
  - for a pending install, its state and route only, never its values;
  - `project_in_use`, a boolean, with `--project` only: this project already holds an instance or a pending install on this Mac, read from the records and the pending entries. It names neither the project nor the other instance, and S2 warns on it;
  - `below_floor`, for the limit given;
  - `priced_elsewhere`, a boolean: the region is not the one farcast's prices are for, as `pricedElsewhere` decides (cli/pricedregion.go:33-35).
- The region is checked against the catalogue (§5.12). A region outside it is warned on, so a region Google adds after the release still works from a terminal. `not_region_shaped` adds that it also misses the shape setupblock holds for the device-coordinates line (setupblock/lines.go:204-207, :490), as a zone's name does. The code marks that shape [inf] (setupblock/lines.go:204-206), so it too only warns. `restricted` names the catalogue's reason.
- A fresh install then refuses a cost limit that is not finite, as `--check` does. It prints the region's warnings on stderr before any key is made, on every path, as it prints the floor's (cli/install.go:603).

### 5.3 The setup document, version 2

`install --setup-only` and its re-show gain, on stdout only:
- `schema`, `kind: install_setup` and the stamp;
- `provider`, `project`, `project_origin` (`setup` where the block makes it, `given` otherwise, §5.13), `region`, `cost_limit`, `route` and `state`;
- `expect`: the line's fields from the drawn IDs, with the number's place empty, and whether farcast takes a bare number, which on the certificate route it does at every state (cli/installsetup.go:405-417). `SetupLines.checkSetupLine` then has its `want` (Core/Setup/SetupLines.swift:132). The wizard still takes no bare number until the console route is walked (S5).

These expose nothing new. The block names the project and every ID. The region and the cost limit are already in the cost question's summary (cli/install.go:892-899) and in install's result (:1057, :1062). `instances` stays as it is, since it never emits a project (farsight/cli/README.md:1430). For a pending install, the app learns its values from the re-show, which opens no key (cli/install.go:1070-1083). Proposal A had `--check` return a pending entry's values; this design takes them from the re-show instead, so `--check` emits no project at all.

### 5.4 The line on stdin

- `--coordinates -` reads the answer from stdin, at most 4 KiB.
- It applies the prompt's join, the line rebuilt from the drawn IDs and only the number taken from the answer (cli/installsetup.go:610-634), but with no bound on the pieces.
  - The prompt reads up to three more lines without asking (cli/installsetup.go:473-475, :600-602), so its bound limits that wait [inferred]. On stdin the whole copy arrives at once, under the 4 KiB cap [inferred].
  - So a Cloud Shell window narrower than about 57 columns, which breaks the line into five pieces (BL:804-809), is still taken.
- The line never sits in argv or the process list.
- B151's bound refusal stays the prompt's, quoting nothing (BL:804-809).

The app also joins in Swift (B152; BL:811-814), so its local check agrees with farcast's before anything is spawned. It follows the stdin rule, with no bound on the pieces, where B152's fix says up to four. farcast's check is the one that counts. Proposal B judged the Swift join unneeded once farcast joins; this design keeps it, because B152 is recorded "with the wizard", and a local check without it would refuse what farcast takes. *(2026-12-30, built in W10.5, offline: the app takes and refuses what farcast does on stdin, held to every case of `coordinates/joined.json`, and hands on the whole line. The bound of four pieces is not ported, since a paste comes whole.)*

### 5.5 `--verify-only` (new)

- With `--coordinates -`, it runs from `setup_shown` or `coordinates_received` to `verified`, then stops.
- It prints `kind: install_verified`, `state: verified` and the two settle times.
- At `coordinates_received` with no answer, it verifies again from the stored number.
- It sits beside the refusal of a non-terminal resume (cli/install.go:1121-1123), which stays for `--coordinates` alone.
- Until the console route is walked, it refuses a bare project number with a fixed refusal that quotes nothing. `--coordinates` keeps taking one, as today (cli/installsetup.go:405-417).
- It takes no consent. Verification is enrolment, which ADR 0024 lets open the writer's leaf (A24:188). M5's broker then needs the same exception (Q4).
- It opens the pending keys through `openPendingEnrolment` (cli/install.go:1190-1200), so no new `OpenForEnrolment` site is added. devicekey names that function as the one install site, and a test reviews each site (farsight/cli/internal/devicekey/custody.go:452-458). W3 adds `--verify-only` to that comment.
- devicekey's store bounds that open by the enrolment window, not only by its callers (farsight/cli/internal/devicekey/custody.go:444-447).

### 5.6 `install --plan` and `--confirm <digest>` (new)

- **Where:** on a pending install at `verified`, and on a stopped hand-off, whose plan is built from the record (cli/install.go:862-866).
- **Bound:** `command` `install`; the instance; `target` from the entry (provider, project, region, cluster, an empty endpoint, the entry's creation time); `cluster_identity` `none` (plan/plan.go:43-80).
- **Facts, in order:**
  1. `cost`, the existing cost fact (plan/facts.go:44), with the cluster's standing figure, the floor and `below_floor`. It already names the region and date of its prices, "not the instance's region" (plan/facts.go:80-85), and the bound target names the instance's region. So the fact gains no field. The app shows the caveat where the two regions differ, a comparison of two strings and no arithmetic, as `pricedElsewhere` makes it (cli/pricedregion.go:33-35) (§5.12). The cost fact is shared with connect, build, kernel deploy, storage deploy and run (cli/connect.go:938, :950-969; cli/build.go:342; cli/kernel.go:1001; cli/storagedeploy.go:1547; cli/run.go:828, :1299), so a new field would move every existing plan's JSON, its digest and its vector under `cli/testdata/plan/`.
  2. `setup` (new): the block's SHA-256, `project_origin` (§5.13), and an HMAC-SHA-256 of the verified line rebuilt from the entry, under a random secret drawn for the entry, kept in `pending.yaml` (0600, farsight/cli/internal/config/pending.go:21) and never printed. The digest then binds the setup that was pasted and verified.
     - Why keyed: every other field of the line is printed in the block (setupblock/blocks.go:123-128; setupblock/shell.go:206, :218-225), and the number is 1 to 20 digits (setupblock/lines.go:203). An unkeyed SHA-256 could then be reversed by trying every number [inferred], and so could a plan digest over it.
     - The plan's digest covers the HMAC, never the number. With the key, no document prints the number or anything it can be recovered from.
     - The records say the setup never shows the number because the block reads it only when pasted (farsight/cli/README.md:286; A24:11). That reads as a fact of timing, not a secrecy rule [inferred]. This design keeps the plan to it by choice. Proposal A put the number itself in the fact.
  3. `cloud` facts:
     - the container API's create, with nodes running as the instance's node account and logging system-only;
     - whether a cluster of that name already exists in the asked region, read as the reader. `CreateCluster` adopts one only if it reads back running, with system logs only and the asked node account, and refuses one in an error state (gke/gke.go:110-126, :287-305);
     - then the registry's ensure and its pull grant.

     That read names the region, where today's `Validate` lists every location (gke/client.go:192-201). A region Google does not know blocks the plan only if Google answers it with a code other than NOT_FOUND, because `get` reads NOT_FOUND as no cluster (gke/client.go:227-229) [inferred: the API's answer for an unknown region is not verified]. W4 settles the real answer against the fake's contract, and W8 against Google. Until then a mistyped region given from a terminal may be met only at the create, after the yes, and then needs Release and a new paste. In the wizard it cannot happen, since the app offers only the catalogue's regions (§5.12). A location that an organization policy forbids is met only at the create too [inferred; the platform report has Google enforcing it when the cluster's machines are created].
  4. `region` (new): the region and `in_catalogue`, false for a region outside farcast's catalogue (§5.12). A cloud fact's shape is a service, an action and a target (`cli/testdata/plan/storage_deploy.json`), which a boolean has not, so it is a fact of its own. It is never a block, so a region Google adds after the release can still be planned and confirmed.
  5. `identity_route`, through `withIdentityRoute` (cli/consent.go:464).
  6. A notice: billing starts at the create and runs until `release`.
- **Blocks:** an entry not at `verified`; the reader's read refused, with its cause's kind; a record being released; a cluster of that name read in an error state, or running with another node account or other logging, each of which `CreateCluster` refuses (gke/gke.go:287-305).
- **`--confirm`** recomputes the plan from the entry, repeating the reader's read: a new process, it opens the pending reader key again and exchanges it at STS and IAM Credentials before it lists clusters, as a resume does today (cli/install.go:1215-1237). It checks the digest (cli/consent.go:558), then hands off and provisions with the confirm's consent (cli/consent.go:110-112; cli/identity.go:133).
- **No line again.** Today every resume demands the line (cli/install.go:1125). Here the digest binds it (Q4).
- **The create's bound.** `--confirm` stops waiting for the cluster 30 minutes after it asks for the create, five times the walked 6 minutes (RB:1075) [inferred]. Today the wait polls until the cluster runs, reads an error state or the context ends, with no bound of its own (gke/gke.go:279-311).
  - At the bound farcast leaves the record at `provisioning`, since the create may still finish [inferred], and exits with a kind of its own, `create_unfinished` (§5.9). Today a failed or cancelled create records `error` (cli/install.go:1006-1011).
  - The record then waits for W6's resume, which adopts the cluster once it runs with the asked configuration, or for `release` (Q8).
- `--yes` and the terminal question stay as they are, for scripts. *(2026-12-25, W5c: `--yes` alone stays. On the certificate route a terminal's question is of the whole, §5.14.)*

*(2026-12-30, W10.10, offline, for this section, §5.7 and §5.11's release: the app reads a plan more strictly than any other document, since one yes covers all that a plan states. It refuses the whole plan for any of these:)*
- another command, another instance or other options than were asked for, or no digest that a confirm could take;
- a fact of a type it has no place for, or one with a member that it does not know or that is missing;
- a word it does not know for a call at the provider, an image, a write, a thing to erase, a grant, a storage, a keeper, the reader, a route or a project's origin;
- a fact that is no part of what was asked, such as a delete in an install's plan;
- a write that deletes, or a release's plan that shows the teardown's text;
- a cost whose lines do not add up to farcast's two sums, that is paid once, or that is not in dollars a month;
- facts beside a block, neither facts nor a block, or a release that keeps the data and finds some, with nothing that blocks it;
- an install's plan without its cost, an abandon's or a release's without its teardown or without what is erased, or one of these twice.

Notices, a restart's reason and the names of keys and objects stay farcast's own words, and are passed on as they are. Each write is shown with how it is made: applied, created, created if it is missing, or replaced.

### 5.7 `install --abandon --plan` and `--confirm` (new)

- The facts: the teardown block and its SHA-256, or why there is none (the setup never shown, or `pending.yaml` gone), and the keys to be erased. This fixes B103 (BL:551-554).
- `--confirm` re-checks the entry, as today (cli/installabandon.go:221-227), prints the result, then erases and removes (:229-264).
- An entry whose `pending.yaml` cannot be read stays as the operator decided (BL:438-441, B83). The app explains it and offers no action.

### 5.8 Progress events: a global `--events`, only with `-o json` (new)

- With it, farcast writes only newline-delimited JSON to stderr, and stdout keeps its one document.
  - `--events` with `-v` is a usage error, because `-v` sends slog's text to stderr (cli/cli.go:197-201).
  - A Go panic, a runtime fault or a usage error can still write plain text there (cli/cli.go:227-228) [inferred for the first two]. The app shows a line that is not JSON as opaque text and never parses it. A run that then fails ends as `internal`. A vector holds such a line.
- A line holds `schema`, `kind: event`, `command`, `phase`, `state` (`begin`, `wait` or `end`), a timestamp, and, where a wait applies, `attempt`, `retry_in_s` and `until`.
- Warnings become `kind: warning` lines with a code: `below_floor`; the region's `not_in_catalogue`, `restricted` and `not_region_shaped` (§5.2); `registry_not_created` (cli/install.go:1028); `cluster_adopted` (:1046); and the router's `pending_stale`, `anchor_expiring` and `anchor_expired` (cli/cli.go:216-223).
- No event names a project, an account, a number or an ID.
- The phases:
  - verification: `verify.tokens`, `verify.read_back`;
  - install's confirm: `hand_off`, `writer.open`, `cluster.create`, `cluster.wait` (one per poll, with the bound as its `until`), `registry`, `health`;
  - connect: `mint`, `push`, `deploy`, `lb.wait`, `warm_up`;
  - reader grant: `cluster_read.wait`, `grant`, `probe.wait`;
  - kernel deploy: `push`, `deploy`, `rollout.wait`, after its registry ensure and image push, its apply and its rollout wait (cli/kernel.go:516, :561, :572).
  - *(2026-12-25, W5b built, offline: two more parts, `reader` and `datasphered`, and one more phase, `storage.wait`, the wait for DataSphere's replicas to answer, which counts its tries and gives its bound as `until`. In an install every line after the cluster's phases names its part, but for the look at what is there with which a run on an instance that is up begins. A phase can come again for another part, and its tries count anew; the reader's `grant` and `probe.wait` come once for the registry and once for the bucket. For DataSphere `mint` is the bucket and the keyring, `grant` its account and the bucket's policy, and `deploy` its certificate, its key pin, its workload and the record.)*
  - *(2026-12-25, W5c built, offline: a last phase, `storage.unseal`, for the part `datasphered`: the opening of the storage, with its tries and its bound of 5 minutes as `until`. A storage that was not opened gives it no `end` and the new warning code `storage_not_opened`, which says no reason, and the run still ends with exit 0.)*
  - *(2026-12-30, W10.12, offline: the app keeps a phase and its part together. A part is up once its own last phase has ended: the cluster after `health`, FatLine with Shrike after its `rollout.wait`, the address after `warm_up`, TechnoCore after its `rollout.wait`, and DataSphere after `storage.unseal`. A phase that begins ends no other. A line with a word this build does not know is passed over.)*
- Why stderr (Q5): Foundation's `Process` gives three standard streams. A fourth descriptor needs `posix_spawn` with pointer code, which the source gate refuses (check.sh:429-451) [inferred].

### 5.9 Error kinds

- **F7's two,** as decided (DES:2911):
  - `line_refused`, whose envelope names the line kind, the field and the reason codes, and never the line;
  - `setup_mismatch`, which is final.
- **For install's states:**
  - `name_taken`, for a recorded name or a device add;
  - `install_pending`, for a pending install, a raced one included;
  - `install_state`, for an entry not at the state a run needs, an unfinished hand-off, a closed enrolment or a setup never shown.
- **An unreachable new cluster** keeps its error, now given the existing kind `cluster_unreachable` (cli/kinds.go:38). Today that error is a plain one (cli/install.go:1051), so its kind is `internal` (cli/kinds.go:84-92). The wizard reads `instances` after any failure to learn the record's status. Proposal B wanted a result document instead; a kind changes less of the CLI's shape.
- **A create past its bound** is `create_unfinished`, a new kind, so the app can tell it from a failed create (§5.6). Today a deadline inside the create would read as `timeout` through the wrapped error (cli/install.go:269; cli/kinds.go:119, :145-150) [inferred]. *(2026-12-30: a create that Google fails has no kind of its own and is `internal`. `cluster_failed` is a block of the plan made after it.)*
- **A verification at its bound** keeps its cause's kind (cli/settle.go:102-111).
- **Usage errors** stay exit 2 with no envelope (cli/kinds.go:23-24). The app checks every input through `--check`, so an exit 2 with no envelope means a bug in the app, or a farcast panic, which also exits 2 with plain text [inferred]. §5.8's opaque-text rule covers both. Proposal B wanted an envelope for install's usage errors; that would break a CLI-wide rule for one command. *(2026-12-30, W10.13, offline: an exit 2 from the setup's run can also mean that a pending install took the name since the form was checked. So the app checks the form once more after it, and the form says what holds the name.)*
- **Another install's cluster.** *(2026-12-30, W10, offline: `cluster_foreign`, a kind of its own for a cluster under the instance's name that this install did not make. Until then `cluster_failed` stood for that and for the install's own broken cluster, and an app that goes by the kind would have sent the operator to a release, which goes by the name and deletes the other's. Of an install that never asked for a cluster, any it cannot use is foreign. Of one that has asked, only one whose nodes run as another account is. Any other blocks the plan as `cluster_failed`, also where farcast cannot tell whose it is. One that is being deleted, or is in a state farcast does not know, blocks it as `cluster_rejected`, for a later try. farcast never calls a cluster foreign that the same run made.)*
- **A run beside another.** *(2026-12-30, W10.23, offline: a kind too, `run_in_progress`. One `farcast` at a time works on one instance. `install`, its abandon and `release` hold a lock on the instance's name from the human's answer to their end, whoever started them, and a second one is refused so, with nothing changed. A question or a line that is waited for holds nothing, and no plan, check, `--verify-only`, setup shown or read takes the lock. The system frees it however its holder ends. `instances` says of each instance and pending install whether a `farcast` is at work on it now, `busy`. Where the system or the disk has no such lock, as on Windows, the looks at the record are what is left. The other commands that write take none.)*

### 5.10 The argv contract

- `cli/testdata/app/argv.json` gains the wizard's lines: the check alone, which carries the region catalogue to the app (§5.12); the check with inputs and the setup, each in two forms, one with `--new-project` (§5.13) and one with `--project <project>`; the re-show and the verify; install's and the abandon's plans and confirms; the plans and confirms of `connect`, `reader grant` and `kernel deploy`; the record resume's (Q8); and release's (Q9). The Go test runs every pinned line through farcast (cli/appargv_test.go:70), so each line's flags must exist first. So W10, which writes the file, waits for W2b, W6 and W7. *(2026-12-25: since the one yes, §5.14, there are no lines of `connect`, `reader grant` or `kernel deploy`; and there is one of `storage key export`, with `--passphrase-file -`, by the operator's answer of that day.)*
  - *(2026-12-23: install's own plan and confirm carry all six parts (§5.14, W5b). The app's argv has no line for `connect`, `reader grant` or `kernel deploy`, and W10 waits for W5b too.)* *(2026-12-25: farcast has that plan and confirm, W5b, built offline.)*
  - *(2026-12-30, built in W10.8, offline: twenty lines, the three that read among them. `release` has its plan and its confirm with `--delete-data` and without. `--verify-only` is there with the line on stdin, and without it for a check made again with what farcast kept. These two and every `--confirm` carry `--events`, and no plan does. The provider stands as the word `gke` in the lines of the check and of a new setup, so a cloud with no adapter has no line. An amount is written with a point and two digits.)*
- The placeholders are `<name>`, `<project>`, `<region>`, `<cost_limit>` and `<digest>`, beside the file's own `<config>` and `<instance>` (cli/testdata/app/argv.json). *(2026-12-30: and `<path>`, the place of the copy of the storage keys, whose line names an `<instance>`.)*
  - `<name>` is a pending install's name, in install's lines.
  - `<instance>` stays for a recorded instance, in `world` and in the lines of `connect`, `reader grant`, `kernel deploy` and `release`.
- The Go test's "exactly three" (cli/appargv_test.go:34-35) changes in the same commit as Swift's `CLICommand`. *(2026-12-30: it did, in W10.8. The test names the twenty, and a second one refuses any flag outside a list that has no `--yes`.)*

### 5.11 By the questions' answers

- **Q8, a record resumed (B82).** `install --plan` and `--confirm` on a record at `provisioning` or `error` with no pending entry: the floor and the cost, then the writer and `CreateCluster` (BL:436).
  - `CreateCluster` adopts a cluster that a failed, quit or bounded create left only once it reads back running, with system logs only and the asked node account (gke/gke.go:110-126, :287-303).
  - A cluster in an error state is refused (gke/gke.go:304-305). So the plan's read blocks on one, and Release is the advice (proposed).
  - The resume's confirm has the same bound as install's (§5.6).
- **Q9, release.** `release --plan` and `--confirm`: the scope, what becomes unreadable, the keepers on other devices that it cannot reach (A21:215, :220), and the teardown block's SHA-256. Release names those keepers today (cli/release.go:128-131). Release's retyped name stays the operator's, typed into the app's field before the confirm (cli/release.go:1192-1195). *(2026-12-30, W10.4, offline: `release --plan` and `--confirm` also take an install that stopped in its hand-off. No cluster was asked for, so such a release reads and deletes nothing in the cloud, and its plan says so. It goes by the pending entry, which is still there, and by a mark in the record, `cluster_asked`, which is not: an install has the disk keep that mark before it asks for a cluster.)*

### 5.12 The region catalogue (new)

- **Today.** install checks the region against nothing (cli/install.go:559-568), and neither does planck (gke/gke.go:48-51). With no flag and no terminal it takes `us-central1` silently (cli/install.go:566-568). The region shape setupblock holds is used only by the device-coordinates line, which no command reads yet (setupblock/lines.go:204-207, :490). No Go or Swift source outside the tests holds a list of regions [inferred from a search of the tree]. Yet the region decides where the cluster (gke/client.go:183-185), the registry (cli/connect.go:1008-1016; gke/registry.go:575-581) and the bucket (farsight/cli/internal/storage/storage.go:640-650) are made.
- **Where it lives.** Compiled into farcast, as a Go table beside the GKE adapter, registered with planck as the adapter registers itself (gke/gke.go:27-29). One table per provider. The CLI and the app read the same table, and nothing is fetched:
  - Google publishes no list of regions with place names that needs no credential [platform report].
  - Fetching one would add a network dependency to every install, and end the app's claim that it opens no network connection (farsight/client/apple/README.md:7) [inferred].
- **What an entry holds:**
  - `id`, the region's public name, as `europe-west4`;
  - `place`, Google's own name for where it is, and `country`, in English;
  - `continent`, one of Google's six groups: Africa, Asia Pacific, Europe, Middle East, North America and South America [platform report];
  - `lat` and `lon`, the place's public coordinates rounded to whole degrees, about 100 km: an area, never a site [inferred];
  - `services`, of the three an instance uses: Autopilot, regional Artifact Registry repositories and regional Cloud Storage buckets. An entry is offered only with all three;
  - `access`: `open`, or why it is not. Google opens me-central2 only to customers on invoiced billing or buying through its reseller in Saudi Arabia [platform report], so its entry reads `invoiced_billing_only`;
  - `time_zones`: the time zones whose default it is (below).
- **The document's own fields:** `as_of`, the date the table was checked against Google's pages; `default`, `us-central1`, which a test holds equal to install's default (cli/install.go:54) and planck's (gke/gke.go:22); and `pricing`, the region and date of farcast's prices (technocore/pricing/pricing.go:34-35).
- **What it holds, by the platform report.** Google's regions page lists 43 regions, and Autopilot, Artifact Registry and regional Cloud Storage are offered in every one [platform report]. GKE's pricing page names two more, asia-southeast4 and us-west8, which the Artifact Registry and Cloud Storage location pages do not; they stay out until a release finds all three there [platform report]. W2 checks every entry against Google's pages on the day it builds the table.
- **How a release updates it** (proposed). Whoever cuts a release reads Google's public pages again: the regions, Artifact Registry's and Cloud Storage's locations, Autopilot on GKE's pricing page, and Dammam's access page. They edit the table and its `as_of`, regenerate the time-zone defaults, and change the vectors in the same commit. Google has added about two or three regions a year lately [platform report], so a `farcast` a year old may lack some. The app shows `as_of` under the list.
- **The default from the time zone.** Each time zone maps to the nearest region whose access is `open`, by great-circle distance from the zone's principal location as the tz database's `zone.tab` gives it.
  - A Go test computes the mapping again from a copy of `zone.tab` pinned under the table's testdata, and fails when the compiled mapping differs. macOS ships `zone.tab` in `/usr/share/zoneinfo`; on the dev Mac the tz data there is version 2026f, and `zone.tab` lists 418 zones and says it is in the public domain (read there 2026-12-21). So the copy needs no download.
  - The app looks the Mac's time zone up in the document (§6). It reads no system file and does no geometry for it [inferred].
  - *(2026-12-22, found while building W1.)* macOS names time zones `zone.tab` does not. Of Foundation's 443 known names on the dev Mac, India's is only `Asia/Calcutta`, never `Asia/Kolkata`, and `Europe/Kiev`, `America/Montreal` and `Asia/Katmandu` are among the others. Mapped from `zone.tab` alone, a Mac in India would open on us-central1. So the mapping also gives each old name in the tz database's own links (`tzdata.zi`, beside `zone.tab`) the region of the name it links to, when `zone.tab` does not list it. W2's pinned testdata holds both files, and its test covers the old names. A name that is no place, GMT among them, falls to the catalogue's default.
  - Distance is a proxy, not latency, and some time zones are wide: Asia/Kolkata covers all of India, and Asia/Shanghai all of mainland China, which has no region [inferred, as the platform report infers]. The operator moves the selection on the map.
- **Where farcast checks it:**
  - `install --check` and a fresh install's inputs (cli/install.go:559-568): a region outside the catalogue gets a warning, never a refusal, so a region Google adds after the release still works from a terminal. A restricted region gets its reason as a warning (§5.2).
  - At a terminal with no `--region`, the prompt keeps `us-central1` as its default (cli/install.go:559-568), so scripts see no change.
  - `install --plan` states it in its `region` fact, as `in_catalogue`, bound into the digest (§5.6, fact 4).
  - Not the pending entry's check (farsight/cli/internal/config/pending.go:285-295), and not the device-coordinates line, which must keep taking a region a newer `farcast` lists [inferred].
- **How it reaches the app.** In the offer of `install --check` alone (§5.2), whose vector under `cli/testdata/install/` is copied byte for byte into the app's vectors (§5.1). So decision 9's amendment pins one more line, `install --check` with no input, and the argv test holds it (§5.10). The app has no copy of the catalogue of its own. It offers the open regions, and a restricted one only with its reason and an acknowledgement (§4 S2).
- **Prices.** farcast's figures are one region's: Autopilot's rates for us-central1 as of 2026-06 (technocore/pricing/pricing.go:28-35), the carrier's alike (:51), and the cluster's modelled USD 37 (cli/floor.go:21). Install's floor takes no region (cli/install.go:588-592). The kernel prices Pods with the same constants and is never told its region (technocore/cmd/technocore/main.go:169; `kernel deploy` passes it only the limit, technocore/deploy/deploy.go:424). Google's prices differ by region; its own Autopilot example puts Singapore 23.4% above Iowa [platform report].
  - So the map shows one floor for every region, labelled with the region and date of its prices, and no price per region. For any other region it shows farcast's caveat (cli/pricedregion.go:39-50) before any key is made.
  - Protective action fires on the model (technocore/cost/ledger.go:6-8). A confirmed bill moves the model only by a factor between 0.5 and 2.0 (technocore/cost/ledger.go:43-44), and only once `kernel confirm` runs. So in a dearer region the bill can pass the limit by the difference before TechnoCore acts [inferred], and S2 says so in one line.
  - Today the caveat prints only in install's text result, after the create (cli/install.go:1612-1614), and in `costs` (cli/costs.go:326). The comment beside the first says it belongs where the region is chosen (cli/install.go:1612-1613). This design puts it before the yes: in `--check` (`priced_elsewhere`, §5.2), in the plan, from its cost fact's `pricing.region` and its bound region, with no new field (§5.6, fact 1), at the terminal's cost question, in the one-line form (cli/pricedregion.go:52-58; cli/install.go:892-905), and in install's JSON result as a `pricing` object (cli/install.go:1542-1560).
  - Prices per region are Q13.
- **What it settles of §5.6, fact 3.** In the wizard a mistyped region cannot happen. From a terminal, a region outside the catalogue is warned on before any key is made, and stated in the plan. A typo that names another real region, us-east1 for us-east4, is a valid choice no check can catch [inferred]. What Google answers for a region it does not know now matters only for a terminal's region outside the catalogue, and W4 and W8 still settle it.

### 5.13 A project the block makes (new, by Q11's answer)

- **The flag.** `install --new-project`, beside `--project`, which keeps today's walked path. Neither flag at a terminal prompts for the project as today (cli/install.go:546-555). `--new-project` is refused with `--project` and on a resume, as `--project` is (cli/install.go:335-348).
- **The ID.** farcast draws the project's ID with the other IDs (cli/installsetup.go:43-68): a lowercase letter first, then lowercase letters and digits, within config's shape of 6 to 30 characters (farsight/cli/internal/config/identity.go:167, :175). It never contains "google" or "ssl", which Google refuses, nor "undefined" or "null", which Google advises against [platform report]. The block passes no display name and no labels, so the project's name is its random ID [inferred]. It names neither FarCast nor the instance, as no block does (setupblock/input.go:21).
- **The records.** `pending.yaml` keeps the ID as today's project (farsight/cli/internal/config/pending.go:98), with a mark, `project_origin: setup`, and the record carries the mark after the hand-off. The plan and the guide read it.
- **The block's new head,** inside `open`, the head every block has (setupblock/shell.go:202-225), and before today's first step.
  - Today `open` asks its y/N right after it sets the project (setupblock/shell.go:207), and only then defines the retries that step 3 needs (:214). The setup's question names only the pool, the providers, the accounts and their roles (setupblock/blocks.go:24, :94).
  - So under `--new-project` `open` asks no question at :207. The head's read and its question come after the retries (:214), in that question's place, and the block asks one question where it would otherwise ask two.
  1. It reads the open billing accounts the account can use, and makes nothing.
  2. It asks once. The question names the new project, the project's create, the billing link and the setup: "Make this new project, link it to the billing account above, and create a workload identity pool, its providers, three service accounts and their roles in it?" The project's ID follows, as it follows every question (setupblock/shell.go:232). Like every question, it names neither the product nor the instance (setupblock/blocks.go:22). With one billing account the block names that account above the question and takes a lone `y`. With several it lists them, numbered, the question says "the billing account whose number you type" in place of "the billing account above", and it takes a number. Any other answer stops it with nothing made, as its question does today (setupblock/shell.go:231-235). With none it stops, says to set up billing first, and has made nothing.
  3. It makes the project, links the billing account, and waits until the project's billing reads enabled, with the bounded retries its other steps use (setupblock/shell.go:70-76, :214).
  4. Today's setup then runs, its API enables retried, because Google states no delay after a project is made [platform report].
  - A second paste reads what exists first, as the block's other steps do (setupblock/shell.go:364-365), so a project already made and linked is kept. A project that exists without a link is kept too, and the block asks its question again, so another billing account can be chosen.
  - The Workload Identity counts are expected to read 0 in a new project, which runs nothing [inferred]. Their question (setupblock/counts.go:35) still comes when a read fails (setupblock/counts.go:104-121, :150-156). The block reads the counts right after it enables the APIs (setupblock/blocks.go:60-62), so a read that fails then asks it in a new project too [inferred]; M3a saw list calls answer 0 while an API was off (RB:171).
  - The whole setup in a fresh project is unwalked. The walk ran in M2's project, where six of the seven APIs were already on (RB:1068, :1074). That includes the default compute account, which enabling container is believed to create, with Editor on the project (RB:464).
- **What stays as walked:** the block names its project, so its SHA-256 binds it (setupblock/shell.go:206); `CheckSetupLine` compares the line's project with the entry's (setupblock/lines.go:454-472); F4's join finds the number after the known project (cli/installsetup.go:555-596); and both teardown blocks read the project from the entry or the record (cli/installsetup.go:378-380; cli/release.go:556-557).
- **Of Cloud Shell in ephemeral mode, at its own address (Q2),** it needs nothing: the block sets its own project and names it on each call (setupblock/shell.go:206, :365-366, :471-472). It needs the account's credentials there, which W8 checks anyway (S4).
- **What it needs of Google** [platform report]: the Project Creator role, which Google grants by default outside managed organizations, to free-trial users and to the whole domain of a new organization; Billing Account User on the billing account; room in a project quota whose default Google does not publish; and room in the billing account's own quota of linked projects, which Google raises through a form of its own and whose default was not found. An organization policy can forbid the create. Whether the billing reads in Cloud Shell need an API enabled first is not known, and W8 checks it [inferred].
- **A refused create,** by a policy, a permission or a quota, stops the block with nothing made. The guide then leads to Abandon and a fresh start on the pro's path (§4 S4). A taken ID leads to Remove and a fresh start, which draws a new ID. *(2026-12-24, W2b: corrected under §4 S4: some refusals ask for another paste first, and a create that failed may have made the project.)*
- **A refused link,** after the project was made. The block lists the billing accounts the account can see, and an account that can see one may still be refused the link [inferred]. Two causes are known: the billing account's IAM policy does not give the signed-in account Billing Account User, or the billing account already holds as many linked projects as its quota allows [platform report]. The block stops with the project made and unlinked, holding nothing of the setup [inferred]. The guide leads to a second paste, which asks the billing question again, and another billing account. With none the account may link, it leads to Abandon (§4 S4). *(2026-12-24, W2b: a project whose billing is already enabled when the link comes keeps the account that pays, whatever was picked, and the block says so. The head asks for an account only where it saw no billing, and a failed read, or another paste, can make that wrong.)*
- **The console guide.** `renderSetup` renders it on every certificate-route setup (cli/installsetup.go:325-346), so it gains two first steps, make the project with the drawn ID and link billing. v1 does not show it (Q6).
- **Abandon and release** keep their teardown blocks as walked (RB:1176-1194). They remove what the setup made, and leave the project holding none of FarCast's objects, which bills nothing [inferred, as RB:329 infers for a new project]. It keeps its billing link, which may count against the billing account's quota of linked projects [platform report], its enabled APIs, and what enabling container is believed to create, the default network and the default compute account (RB:464). The guide says so, and shows where the console unlinks billing and shuts a project down. Each abandoned try leaves one such project, which counts against the project quota too [platform report]. A teardown that also deletes a project the block made is proposed for after v1, with a walk of its own.
- **The billing account is never recorded,** as the walk recorded none (RB:333).
- It fits AGENTS.md's "one project per instance is still the full separation" (AGENTS.md:48), and its once-per-instance setup that no app can remove (AGENTS.md:55), since the paste is still the human's [inferred]. ADR 0024 keeps an OAuth client for the app "not planned", to be revisited "only if the app is ever to create projects or link billing" (A24:556). Here the block does, not the app, so the client stays not planned [inferred].

### 5.14 One plan for the whole FarCast (new, 2026-12-22)

Today a FarCast is five commands: `install`, which has no plan before W4, and `connect`, `reader grant`, `kernel deploy` and `storage deploy`, each with its own. The operator's one yes needs one plan with one digest, and one `--confirm` that does all of it. The app must not confirm four plans nobody saw, nor pass `--yes` (A21:217), so this is farcast's to add.

- **What it says:** the cluster and the registry; the images and what is pushed; FatLine with Shrike, and the load balancer with its address; the reader's roles and grants, those on the registry and the bucket too; TechnoCore; the bucket, DataSphere's grant on it and its keyholder; every key made on this Mac, the master storage keys among them; each part's cost by the floor's name for it (B185), and their total. *(2026-12-30, offline: the app says its own name for each, by the floor's.)*
- **What cannot be known before the cluster is there:** the uid the bucket's grant names, the address the load balancer is given, and the cluster's own endpoint. The plan names the act, and the run checks that what it finds is what it has just made. [proposed]
- **What it leaves out:** what is up already. On an instance half made it is the plan of the rest, and its costs are the rest's. That is the record's resume of §5.11, which W6 builds, carried past the cluster.
- **A stop** ends the run at the part that failed, with its kind. Nothing is undone, and the next plan starts from what is there.
- **Its progress events** (§5.8) name every part's phases. The prototype's are `InstallPhase`.
- **What it moves:** the gate `connect` puts before the load balancer's standing cost (ADR 0005), and the rule that `--yes` never covers `reader grant` (ADR 0023). Both keep their meaning: each is a fact of the plan whose digest is confirmed, and an install under `--yes` alone keeps to what `--yes` covers today. Each gets a dated note in its ADR when W5b is built, not before.
- **First:** `storage deploy` after a failed first one (B17), since a resumed install meets it. *(Fixed 2026-12-25: a bucket is created unless the record says it was, and `reader grant` leaves out one that was only named.)*

*(2026-12-25, W5b built, offline, never run against Google. `farcast install --name $INSTANCE --plan` is of every part still missing: for a verified pending install, for a hand-off or a create that stopped, and for an instance that runs and lacks parts. `--confirm <digest>` makes them in this order: the cluster with its registry, FatLine with Shrike and the load balancer, the reader with its read of the registry, TechnoCore, DataSphere, and the reader's read of the bucket. Then it waits up to 15 minutes for DataSphere's replicas to answer. Where it departs from the above:)*
- **It does not unseal the storage it has made.** The result says `sealed`, or `starting` where the replicas did not all answer in time, and names `farcast storage unseal $INSTANCE` as the next step. It says `up` only of a keyholder that somebody had unsealed before. *(Since W5c, below, it does.)*
- **The project's number is one more value the plan does not have.** This machine keeps it, the plan shows a placeholder for it and says so, and the run uses the number kept. The bucket's name is another: farcast draws it in the run.
- **The reader's own account is shown,** since the plan grants to it.
- **`storage deploy` says its phases only inside an install.** As a command of its own it still has none.
- **What is not planned.** An instance whose reader or writer is not on the certificate route is refused with the four commands to run. One to which FatLine was deployed, whose record names a kernel, a bucket or a keyholder, and shows no granted reader that could look at them, needs `farcast reader grant $INSTANCE --plan` first. A bucket that `farcast storage cp` made before FatLine was there asks for no reader: nothing of FarCast's can be in that cluster yet. One whose keys this machine lacks, or whose anchor has ended, is refused as before. Where nothing is missing the answer is `name_taken`.
- **Two questions waited for the operator:** whether the one yes also unseals the storage it has just made, and whether a terminal's yes to `farcast install` covers the whole too. Both were answered yes on 2026-12-25, and both are built.

*(2026-12-25, W5c built, offline, never run against Google:)*
- **The one yes opens the storage.** The plan has it as a fact of its own, `unseal`, with the replicas and the applications whose working keys are sent, and in words: where the keys go, that the provider runs the machines they are in, that the master keys stay on this machine, and that a replica that restarts is locked again. A first install has no application, so its keyholder is opened empty. The run opens it last, once every replica answers, for at most 5 minutes.
- **It opens only what is sealed and on no hold.** It sends the keys as a restart's re-seed. So a storage that somebody sealed on purpose stays sealed, and a replica that serves is given no other keys. It sends nothing where the applications in this machine's keyring are not those of the plan. Where the storage was not opened, the run warns, names `farcast storage unseal $INSTANCE`, and is no failure.
- **A yes at a terminal covers the whole.** On the certificate route `farcast install` shows the same plan there as a question in plain words, with what it costs right above the prompt, and `d` shows every detail. Until the yes nothing is written but the reader's renewed leaf, and the writer is not opened. The plan is made again after the yes, and one that has changed is refused, `plan_changed`, with nothing made: `farcast install --name $INSTANCE` shows it as it is now and asks. A yes that was typed before its question was on the screen is dropped on macOS and Linux, at every question that a yes answers.
- **What stays as it was.** `--yes` makes the cluster and its registry alone, for scripts. The route of a Google-made key keeps the cost question of the cluster, since it has no plan.

*(2026-12-27, walked at a terminal against Google, in a project that was there before: one paste, one yes, and a whole FarCast with its storage open, in less than 15 minutes from the yes. `install --plan` and `--confirm` were not run. §11's W13 says the rest.)*

---

## 6. What the app adds

All of this is proposed.

- **The executor** (App/ProcessExecutor.swift):
  - an optional stdin payload, a pipe written once and closed, for the verify alone; *(2026-12-25: and for the copy of the storage keys, whose passphrase it carries)*
  - stderr read line by line and handed on as it comes;
  - limits per command: the reads keep theirs; the verify has a deadline above the 10-minute settle bound; the create's bound is farcast's own (§5.6); the app sets none for the create, connect, reader grant or kernel deploy, and "no word from farcast for 2 minutes" is shown without killing anything;
  - no stdout cap that stops the child of a write run. Today stdout past its limit stops the child (App/ProcessExecutor.swift:13). A write run's stdout past its limit is marked too large, and the child is left to finish.

  The line splitting and the limits live in FarSightCore, where tests run, since the app target has none (check.sh:736). A write run is every run but `version`, `instances`, `world`, `install --check` and the re-show.

  *(2026-12-30, built in W10.6 and W10.7, offline. A run is one of four kinds and not of two, and one table in FarSightCore, `RunRules`, says what may stop it:)*

  | Kind | Its lines | Its time is up | It prints too much | The task that waits is cancelled | The app quits |
  |---|---|---|---|---|---|
  | read | `version`, `instances`, `world`, `install --check`, a setup shown again | stop | stop | stop | stop |
  | step | a new setup, the verification, every plan | stop | let run | let run | stop |
  | copy | the copy of the storage keys | let run | let run | let run | ask |
  | confirm | the confirms of install, of its abandon and of `release` | let run | let run | let run | let run |

  - Stop is SIGTERM, and SIGKILL 3 seconds later, or half a second later at a quit. Ask is SIGTERM and never SIGKILL, since a kill half way leaves half a file. Let run sends nothing: the run ends when farcast does. The last cell is the operator's second answer to Q8.
  - Stdin takes at most 4 KiB, and its pipe is filled and closed before farcast starts. A run that needs no input has `/dev/null`.
  - A run whose output did not arrive whole says so, whatever its exit code.
  - The limits are one table, `CLIDeadlines`: 5 seconds for `version`, 10 for `instances`, 20 for a check, a setup shown again and an abandon's plan, 60 for a new setup and 75 for `world`; 5 minutes for any other plan, and 12 for the verification. A confirm and the copy have none. Those of a check, a setup and the plans are first guesses, for the walks to measure.
  - The words for two minutes with nothing from farcast are the wizard's, and stop nothing.
- **Who owns a run.** The install flow and every run in it are owned by an app-level object, as ConnectedApp owns the feed ("closing a window never does", App/ConnectedApp.swift:15), never by a view's task. *(2026-12-30, built in W10.20, offline: one ledger for the whole app, `AppRuns`, takes one run at a time that makes or sends something. Closing the window stops none, the wizard never cancels one and is not begun anew beside it, and Settings' paths stay as they are meanwhile. A read that the wizard goes on without is stopped, and its answer is not waited for.)*
  - Today a cancelled read sends SIGTERM (App/ProcessExecutor.swift:15-17), and farcast cancels its context on it (cli/cli.go:29). A create so cancelled records `error` while the cluster bills (cli/install.go:1006-1011). *(2026-12-30: since W10.6 a cancelled task stops a read alone.)*
  - So closing the Install window never stops a run, and reopening it rejoins the run.
  - Settings' paths are locked while a write run is live. Confirm and Forget cancel the feed (App/ConnectedApp.swift:67-80), and the flow's runs use those paths [inferred].
  - The ownership rule's decisions are values in FarSightCore, and tested there.
- **A `CLIOperator` actor** beside `CLIReader` (Core/CLI/CLIReader.swift:27). *(2026-12-30, built in W10.19, offline: before each line that names something, a read among them, it runs `version` and `instances`, and so checks the commit and the name. One table, `CLINames`, says what each line may name. A refusal of farcast's carries no commit, and the check just before stands for it. It confirms only the newest plan that nothing blocks, and that one once, and it plans no deletion of stored data that farcast did not find in that sitting. A second write is refused at once, and a read waits for the one at work. It shares one gate with `CLIReader`: the settings, the environment, the commit and the listing.)*
  - It runs only the lines §5.10 pins, and applies the commit check to every document.
  - Immediately before each run that makes keys or sends anything (the setup, the verify, every `--plan` that reads Google or the cluster, and every `--confirm`), it runs `version` and compares the commit. A check after the run comes too late for those: by then `--setup-only` has made keys and `--verify-only` has reached Google. A plan's digest binds farcast's stamp, so a `--confirm` from another build is refused anyway (plan/plan.go:43-47). The check catches skew, not a replaced binary (A21:286).
  - It takes a pending name for the resume and the abandon.
  - It refuses a second write run while one is live: one install flow at a time.
  - `CLIReader` keeps refusing pending names (Core/CLI/CLIReader.swift:119-126).
- **Decoders and a state machine** in FarSightCore:
  - the documents of §5, plans (FarSightKit decodes none today, A21:220), events and kinds;
  - `InstallFlow`, pure values, which maps a document, an event or a kind to a screen (§9). *(2026-12-30: both built, offline, the plans' decoder in W10.10, §5.6.)*
- **The Swift join** in `SetupLines` (B152), with the Go walk cases ported (BL:814). *(2026-12-30, built in W10.5, offline, §5.4.)*
- **The pasteboard writer** [platform report for the APIs]:
  - new contents prepared for this Mac only, so no copy FarCast makes reaches Universal Clipboard;
  - the transient marker other apps read as "do not record";
  - the change count read only in a paste the app handles itself, its Paste command or the system's paste button, never on typing, and never the contents, and the pasteboard cleared after a successful check only if the count is still that one. The platform report infers from the API that reading the change count reads no contents [platform report].

  The two existing copy helpers move to it. The line the operator copies in the browser is the browser's copy. It can reach the operator's other devices before FarCast clears it from this Mac, and no macOS API controls that [platform report]. §8 says so. *(2026-12-30, the writer built in W10.17 and the clearing in W10.20, offline. The marker is a convention among apps and not the system's: a clipboard manager may keep a copy all the same. A line that was pasted and then taken out of the box again is not followed, and stays on the pasteboard.)*
- **The address opener:** a fixed set of console and Cloud Shell addresses behind a protocol, with a test that nothing else can be opened. The cards' "no URL" comment stays true (UI/Panels/FarCastSurface.swift:1649-1651). README:7 gains its one exception (§13). *(2026-12-30, built in W10.17, offline. No window hands it an address before W11.)*
- **The window:** an "Install" window, macOS only, beside today's scenes (App/FarCastApp.swift:23-62). It is a single `Window` scene, as the illustrative world's is (App/FarCastApp.swift:41), not a `WindowGroup`, which opens several (App/FarCastApp.swift:24).
  - VoiceOver and Dynamic Type from the first build (A21:210).
  - A minimum size of its own, chosen for the guide and the paste box (B132, BL:699-702).
- **The quit guard:** while any write run is live, ⌘Q and the Quit menu item ask first (Q8). It covers every live `--confirm` and `--verify-only`, not only the create, and counts every live write. *(2026-12-30, built in W10.20 and not in W11, offline. By the operator's second answer to Q8 a quit lets a confirm go on. So during one the app only says that farcast goes on, finishes and writes down what it did, and Return quits. It asks, and Return keeps the app open, where a quit stops or loses something: during a new setup, a verification or a plan; during the copy of the storage keys; where farcast has not begun the confirm yet; and where the app has, or is about to get, the only copy of the text that takes a setup out of Google, or has a removal's answer that nobody could read. It looks again after the yes, and asks anew where something changed meanwhile. A text that was copied, or that the operator says has run, is not asked about.)*
  - It is SwiftUI's `CommandGroup(replacing: .appTermination)`, which replaces ⌘Q and the Quit item. The macOS SDK's SwiftUI interface declares that placement, and the group is written with no attribute [inferred from the interface]. So the source gate is unchanged. *(2026-12-30: "Quit and Keep Windows" was in the group it replaces, and is gone with it.)*
  - Dock Quit and logout do not pass through that menu item. Only an application delegate's `applicationShouldTerminate`, reached through an application delegate adaptor, sees them [inferred].
  - That adaptor's attribute is refused by the source gate. It passes only as an attribute added to the gate's list (check.sh:429) or as its exact line in the reviewed allowlist, as the gate's failure message says (check.sh:448), either in a reviewed commit. v1 does not add it (Q8).
  - Whatever gets past the guard, Dock Quit, a logout, a force quit or a crash, goes to the record-resume path (Q8, W6) or to release [inferred]. *(2026-12-30: there a step is stopped unasked, a confirm goes on untold, and a teardown that nobody has copied is gone without a word.)*
- **Keeping the Mac awake** during the verify, the create, connect, reader grant and kernel deploy, with a user-initiated activity [platform report].
- **SetupView rewritten** as S0's entry, without `reader init` (App/SetupView.swift:21). Settings' disclosure (App/SettingsView.swift:50) names the wizard's commands.
- **The region map** (W1 against a fixture; fed by `install --check` from W10, live in W11):
  - **Data.** A land mask compiled into FarSightCore as an encoded string in Swift source: 1° cells, 360 by 180, a cell land where Natural Earth's 1:110m land touches any part of it, about 8 KB of bits, fine enough that a zoom to Europe still reads as land [inferred]. Natural Earth's data is in the public domain, and its 1:110m scale is meant for a world map of postcard size [platform report]. The source's comment names the dataset, its version, the lattice and the rule. A standard-library Go generator in the repository, its place chosen at W1, turns a pinned copy of the dataset into that source, and a Go test runs it again and compares, so anyone can rebuild the mask from the public data [proposed]. Fetching the dataset is a download, which the session that builds W1 asks the operator for first, naming the file, its source and its size.
  - **Why dots.** A dot map matches the map's own dot grid (UI/Map/WorldViewport.swift:266-287). It draws land and no borders, so it takes no side where borders are disputed [inferred from the platform report's note on Natural Earth's country borders]. It needs no polygon parsing.
  - **No MapKit.** Apple says Maps sends the bounds of the visible map area to Apple, apps get no offline map content, and the terms forbid caching map data [platform report]. A picker on it would tell Apple which part of the world the operator looked at, and end README:7's claim [inferred].
  - **The gate takes it unchanged.** It is Swift source, so it adds no file type, resource line, attribute or dependency (check.sh:388-393, :429, :477-480). The data is in the public domain, so it needs no notice, and the notices the gate checks cover only vendor/ and Go (check.sh:228-231) [inferred].
  - **Drawing.** A SwiftUI `Canvas`, equirectangular, so x and y are linear in longitude and latitude, as the mask's lattice is [inferred]. The land dots in the palette's grid colour, as the ground's are; a larger dot at each region of the catalogue; the selected one ringed and labelled. Labels are drawn only where they fit, as the map's are (UI/Map/MapLayers.swift:62-70), and in text styles, so they follow Dynamic Type. No glass on the map itself (UI/Glass.swift:3-8).
  - **Zoom and pan** through `Camera`, with bounds of its own (Core/Camera/Camera.swift:54-93; Core/Camera/CameraBounds.swift:18), and the scroll wheel through `ScrollWheelReader` (UI/Map/ScrollWheel.swift:15-20). `CameraGestures` is tied to `WorldModel` (UI/WorldScreen.swift:144), so the region map has small gestures of its own. A continent's heading in the list flies the camera to it, with `Camera.fitting`.
  - **The pick.** A press goes to the canvas, as on the minimap (UI/HUD/Minimap.swift:173). The nearest region within 14 points is selected: a 28-point target, macOS's default control size [platform report]. Where two or more are within reach, the camera zooms to fit them and nothing is selected [proposed]. Europe's 13 regions [platform report] overlap at world scale [inferred].
  - **The time zone.** The app reads the Mac's time zone identifier with Foundation, which needs no permission [platform report] and reads a local setting [inferred], and looks it up in the catalogue's `time_zones` (§5.12). It finds the catalogue's `default` when none matches.
  - **VoiceOver and keyboard.** The list beside the map is the way for both: a SwiftUI list with a section per continent, whose selection is the map's. Over the canvas, which is not in the accessibility tree, each region also has a clear element at its dot, as each line's tip has (UI/Map/ConnectionLayer.swift:248-267). Its label is the place, the country and the ID. It has the button trait, `.isSelected` on the chosen region, as the wallpaper grid does (App/WallpaperSettingsView.swift:207-211), and an action that selects it. A restricted region's element says why, and its action selects it only with the acknowledgement S2 asks for.
  - **Where the code sits.** The projection, the fit, the pick, the mask's decoding and the time-zone lookup are values in FarSightCore, tested there. The view is in FarSightUI, which uses `Theme`, `Format` and the glass helpers, all internal to it (UI/Theme.swift:6, :22; UI/Glass.swift:14), and which compiles for iOS and visionOS too (check.sh:727-733).
- **The other choices on S2.** The cost limit's amounts are a group of buttons with none selected, its value read to VoiceOver as "no limit chosen" until one is. The suggested name sits in an ordinary text field. The pro's project field takes the system's paste button, as S5's line does.
- **The finder** (until 7.1; Q12):
  - When S0 or Settings opens, and on "Look again", the app stats a fixed set of places through `FileProbe` (Core/CLI/FileProbe.swift:12-19): `/opt/homebrew/bin` and `/usr/local/bin`, and the home folder's `bin`, `.local/bin` and `go/bin`. In each it looks for a file named `farcast`, or a release's `farcast-darwin-arm64` or `farcast-darwin-amd64` (farsight/cli/README.md:62). It starts no shell and reads no PATH. It stats no folder macOS protects, such as Desktop, Documents and Downloads, whose reads raise a privacy prompt [inferred]. So the finder helps only a copy already installed. A release just saved by a browser sits in Downloads, and Settings refuses it there anyway: a browser saves it without the executable bit, which Settings requires (Core/CLI/CLISettings.swift:108), and with the quarantine mark Gatekeeper checks [inferred]. Until 7.1, S0 says so in one line, as part of the wall it names (§4 S0).
  - Every candidate is held to `CLISettings.problems` (Core/CLI/CLISettings.swift:57-122) and shown with its path and verdict. A candidate with a problem shows it, and cannot be picked.
  - Nothing is picked for the operator, even when one candidate is found. Nothing runs before their pick and Check, which runs `version` and `instances` on that copy alone (App/SettingsView.swift:173-190). Confirm follows a Check that succeeded on that form (App/SettingsView.swift:167-171).
  - The form's farcast field stays blank until a pick fills it. So `CLISettings.suggested` keeps its empty farcast, and its test holds (Core/CLI/CLISettings.swift:48-55; farsight/client/apple/FarSightKit/Tests/FarSightCoreTests/CLISettingsTests.swift:169-175). The comments that say the path is never guessed are reworded: it is offered from a fixed list, and never chosen or run for the operator (Core/CLI/CLISettings.swift:4-5, :48-50; App/SettingsView.swift:11-13).
  - Choose… stays (App/SettingsView.swift:98-107), and a file dropped on the window is one more candidate, held to the same rules [proposed].
  - The candidate list and its verdicts are values in FarSightCore, tested against a `FileProbe` table as Settings' rules are. *(2026-12-30, built in W10.18, offline: two paths to one file are one line, the first of them, unless only the other may be picked. A file the operator chose joins the list, and is picked by nobody. What one `farcast` answers after another was picked is not taken for the new one's. The buttons are W11's.)*
  - It ends at 7.1, when the app bundles `farcast` (A21:268, :282).
- **No new dependency.** No Swift package, no Go module and no tool on the operator's Mac is added. `./check.sh` already holds the first two: the vendored module count is 31 (check.sh:69, :256-257), and FarSightKit's manifest has no dependency (check.sh:467). So no step needs a check of its own.

---

## 7. Consent and cost

*(2026-12-22: the rows for the cluster, the load balancer and FatLine, the reader's grants, TechnoCore, and the bucket and keyholder this table never had, are one row since: Install FarCast, `install --confirm <digest>` over §5.14's plan, about USD 77 a month by farcast's floor, USD 37 of it the cluster, which the limit does not count. The rest stands, but that "Not now is the default button" now reads: the yes answers to no key but its own press, and Not now stands beside it.)*

| Act | Its consent | Cost |
|---|---|---|
| The inputs check | none; it reads local files | none |
| The keys and the pending entry | Continue on S3; local, sends nothing | none |
| The paste | the operator, in Cloud Shell, typing `y`, or under Q11 a billing account's number | IAM objects, at no charge (A24:54); under Q11 also a project and its billing link, at no charge [inferred, RB:329] |
| Verification | Check on S5; enrolment (A24:188). New: today the CLI verifies without a terminal only under `--yes` (cli/install.go:1121-1123) | none |
| Cluster, registry, pull grant | `install --confirm <digest>` | the cluster, from its create to `release` |
| Load balancer and FatLine | `connect --confirm <digest>` | about USD 29 a month more (farsight/cli/README.md:619) |
| The reader's RBAC and grants | `reader grant --confirm <digest>` | none |
| TechnoCore, which watches spending against the limit | `kernel deploy --confirm <digest>` | the kernel's one replica, a line of the full floor the plan's cost fact shows (cli/connect.go:947-952; cli/floor.go:102-103) |
| Erasing a pending install's keys | `install --abandon --confirm <digest>` | none |
| Release (Q9) | the retyped name, then `release --confirm <digest>` | ends the billing |

- The app never passes `--yes` (A21:217). On the Mac the broker is to keep `--confirm` alone (A24:563).
- The cost limit has no default (cli/install.go:138). The operator chooses one of farcast's amounts, none of them selected beforehand, or types another (S2).
- The floor is shown on S2, before any key is made, and in the plan at S7. So is the caveat, where its prices are another region's (§5.12). Below the floor, farcast warns and the plan says so. Confirming is then the consent, as the floor's comment intends for a deliberate low limit [inferred from cli/floor.go:122-131].
- Every figure comes from a farcast document, never the app's arithmetic.
- Not now is the default button on every plan.
- Pastes and typed confirmations stay the operator's: the block in Cloud Shell, its `y` or, under Q11, the billing account's number, the line, and the release's retyped name.
- Choosing a region or a name, or picking a `farcast` the finder found, is no consent: none costs money, writes to Google or erases keys. The region is bound into the plan (§5.6).

---

## 8. Privacy

### What leaves the Mac, step by step

- **S0 to S5:** nothing. The keys are made in `pending/$INSTANCE/identity` under the configuration directory, mode 0700, kept private by their mode bits alone (cli/install.go:149-152).
  - The finder only stats a fixed set of places on the Mac, and runs nothing (§6).
  - The region catalogue is compiled into `farcast` and reaches the app in a local document; nothing fetches it (§5.12).
  - The map draws data compiled into the app, and fetches no tile (§6).
  - The time zone is read on the Mac, with no permission, and only the region chosen goes into argv (§6) [platform report for the permission].
- **The paste:** through the browser, as the Owner. The block holds public material only. It names neither FarCast nor the instance, but for the `farcast-` storage condition (A24:95). Under Q11 it also makes the project, with a random ID that names neither (§5.13), and links the billing account the operator picks, which farcast never records (RB:333).
- **S6:** STS, IAM Credentials and IAM's API, for both roles (cli/enrolverify.go:176-212).
- **S7:** STS and IAM Credentials as the reader, then one cluster list (gke/client.go:192-201) and the named cluster's read in the asked region (§5.6, fact 3). A separate run cannot reuse the reader that verification minted, which today is handed on in the same process (cli/enrolverify.go:104-111; cli/install.go:795-805), so it opens the pending reader key again, as a resume does (cli/install.go:1215-1237).
- **S8:** the plan's reads again as the reader (STS, IAM Credentials, the two cluster reads), then STS and IAM Credentials as the writer, the container API's create and a poll every 15 seconds (gke/gke.go:23) up to the create's bound (§5.6), and Artifact Registry.
- **S9:** connect's, reader grant's and kernel deploy's own calls, as their plans state. *(2026-12-23: the one yes makes them, and adds DataSphere's: the bucket and its grants at Cloud Storage, and the working storage keys, sent from this Mac to the keyholder in the cluster, which holds them in memory only. The master keys stay on the Mac.)* *(2026-12-25, W5b built, offline: the one yes sends no storage key. The keyholder comes up sealed, and the working keys go to it only with `farcast storage unseal $INSTANCE`. Whether the yes is to cover that too waits for the operator, §5.14.)* *(2026-12-25, W5c built, offline: it covers that too. The working keys of the applications in this Mac's keyring go to the keyholder at the end of the run, and on a first install there are none.)*
- **After it:** *(2026-12-30, W10.14, offline: where an install made every part and its result does not say that the storage is open, and when an install that has all its parts is gone on with, the app runs `world` once by itself. It sends what a Refresh sends. The first screen never does it.)*

### What Google sees

- At each exchange, the leaf, with the Mac's address and the time (A24:436).
- Where Data Access is on, each role's opaque ID as the mapped principal, the caller's address and the user agent `farcast` in STS's and IAM Credentials' entries (A24:444, :553).
- Each role's ID in Artifact Registry's and Cloud Storage's delegation subject (V8; A24:551, :644).
- The cluster's name and labels, which carry the instance name (cli/install.go:918, :1466). A suggested name is two random words, which say less than a name of a person or a company would [inferred].
- The region, as today: the cluster, the registry and the bucket are made there (§5.12). A region chosen near the operator says roughly where they are, as any region they chose would [inferred].
- The Owner's account and session in the browser. The block stays in Cloud Shell's history (RB:1103), unless S4's ephemeral session holds (Q2).
- Under Q11, the project's creation and its billing link, made by the Owner's account in Cloud Shell [inferred].

The guide says so, in plain words.

Which role IDs Google sees, per device or one constant per role, is Choices 12, still open after the walk (A24:551). The wizard shows whatever farcast draws, so it does not depend on that answer. This section's wording follows the answer once it is given.

### What Apple sees

- No web view, so no Safe Browsing call from FarCast (A21:86) [inferred].
- No map tiles. MapKit would send the bounds of the visible map area to Apple [platform report], so the map does not use it (§6).
- No pasteboard content that FarCast copies reaches the operator's other devices (§6).
- The line's copy in the browser can reach them through Universal Clipboard, and no macOS API controls that [platform report]. The line holds the project's number and the setup's IDs (setupblock/blocks.go:124-128).
- The browser's behaviour is the browser's, not FarCast's [inferred].
- Who signs the app stays open (A21:401-404). An operator's own build needs neither Developer ID nor notarization (A21:402), and the walk's build is assumed to be the dev Mac's own [inferred].

### The pasteboard

- FarCast's copies are for this Mac only and transient (§6).
- After a successful check the app clears the pasteboard, if nothing was copied since the operator's paste (§6). The browser's copy of the line may already have reached the operator's other devices [platform report].
- The paste-back is the operator's own ⌘V into a text area. That is a paste the user began, which raises no paste prompt [platform report]. The app never reads the pasteboard's contents by itself, only its change count (§6).

### Logs and memory

- Neither side writes a log of these documents.
- The app keeps them in memory, never in UserDefaults, which today holds the confirmed paths, the wallpaper settings and the map's arrangement (Core/CLI/CLISettings.swift:165; Core/Wallpaper/WallpaperSettings.swift:68; UI/WorldModel.swift:2630).
- argv carries the name, the project on the pro's path (`--new-project` otherwise, §5.13), the region, the limit, the configuration directory and a digest, and never the line or the time zone. *(2026-12-30: and the place of the copy of the storage keys, never its passphrase.)*
- Errors are shown by kind, with farcast's own text, which never quotes a line or names an ID (cli/install.go:187-190). *(2026-12-30, W10.19, offline: the app holds to it by itself too. A digest, an ID that was drawn for the setup's line, or the project's number shows as "(not shown)" in such a text, and a text that has the passphrase, or may have a part of one of these, is not shown at all. No description of a run, a plan or the flow has any of them.)*
- The app holds no key. The keys stay farcast's files until M5 (A23:195-196).

---

## 9. Failure, resume and abandon

*(2026-12-23: with one plan there is no S9 to resume at. An instance that runs without all of its parts, or whose reader is not granted, goes to the Install step, whose plan is what is missing; the four rows from "unreachable" to "no kernel" are that one row. The other rows stand, each on the step §4's table gives its screen.)*

The wizard learns where things stand from `instances`, `install --check` and the re-show, and never from its own memory of a past run.

| Where it stopped | Screen | What the app runs |
|---|---|---|
| no `farcast` confirmed | S0: the finder's candidates with their verdicts, Choose… as today, and a dropped file (proposed) (§6, Q12) | `version` and `instances` on the operator's pick, at Check |
| free | S2 | `install --check` alone, then with the inputs |
| an entry with no `pending.yaml` | Remove only | the abandon's plan and confirm, with no block |
| `keys_made` with no whole keys | Remove only | the same (cli/install.go:1091-1103) |
| `keys_made` or `setup_shown` | S4 | the re-show |
| `coordinates_received` | S6, Check again | `--verify-only` |
| the settle bound reached | S6, with help: pasted whole, ended complete, the same project | `--verify-only` |
| `line_refused` | S5, naming the field | nothing |
| `setup_mismatch` | "Google holds another setup: paste this Mac's block again, or remove" | nothing |
| under Q11, the block stopped before the project was made | Another answer than `y` or a listed number: S4, paste again. No open billing account: S1's billing page, then S4. The create refused: SA, with "Erase anyway", since nothing in Google needs tearing down and the teardown block stops when it cannot describe the project (setupblock/blocks.go:309-313); then S2, with "Use a project I already have" (§5.13) *(2026-12-24, W2b: a create that failed may have made the project, and for some causes the block says to paste again first; §4 S4)* | the re-show, or the abandon's plan and confirm |
| under Q11, the billing link refused after the project was made | S4: paste the same setup again, which keeps the project, asks the billing question again and takes another billing account (§5.13). With none the account may link: SA, with "Erase anyway", since nothing but the project, holding none of FarCast's objects, was made [inferred] | the re-show, or the abandon's plan and confirm |
| under Q11, the block stopped after the project was made and linked | S4: paste the same setup again, which keeps what exists (§5.13) | the re-show |
| a policy refused the block | SA first: the abandon's teardown paste removes what the partial setup made (setupblock/blocks.go:31, :329), though no walk has run it against a partial setup (RB:1152). Only then are the policy and the terminal's fresh install with `--google-made-key` named (Q7) | the abandon's plan and confirm |
| `verified`, or Not now | S7 | `--plan` |
| the reader's read refused | S7, the plan blocked; try again | `--plan` |
| a hand-off unfinished | S7, from the record | `--plan` |
| `plan_changed` at the confirm | S7, planned and shown again | `--plan` |
| a create failed, was quit or reached its bound (`create_unfinished`): a record at `error` or `provisioning`, no entry | "The cluster may still be created and billing"; Check again, the resume (Q8), or Release (Q9). A cluster read in an error state leaves Release alone (§5.11) | the resume's `--plan` on the record |
| unreachable | "Created and billing, not reachable yet"; S9's connect plan, whose confirm reaches the cluster [inferred]. Before reader grant `world` cannot tell: its cluster sections are refused on the Mac, and its network reads `not_connected` (RB:1078). `instances` keeps showing `unreachable`, because only install writes `running` or `unreachable` (cli/install.go:1034-1036) | connect's pair |
| running, not connected | S9 | connect's pair |
| connected, the reader not granted | S9 | reader grant's pair |
| the reader granted, no kernel: `world`'s `spend` `kernel_absent` (RB:1078) | S9, Watch spending | kernel deploy's pair |
| `pending.yaml` unreadable (B83), or a device add | an explanation only | nothing |
| stale, 7 days or more | a badge, with Remove | nothing |

*(2026-12-30, W10.13 to W10.23, offline. How the app finds out where things stand, and where it goes another way than the table or past it:)*
- **One look after whatever went wrong.** After a setup, a check or a confirm that failed, and after a plan that failed or was blocked, the app reads `instances`. What is there, what may bill and the way out come from that listing, never from the steps the run had come to. What went wrong stays on the screen. A refusal such as `not_found` never says by itself that an install is gone.
- **What may be said to bill nothing:** a name that is free, a pending install that nobody agreed to, and a hand-off that stopped before it asked for a cluster. Not a record that asked for one, nor anything that another `farcast` is at work on, an entry that cannot be read, a device add, or what is not listed any more after a yes. Until the look has answered, no page says it.
- **Three refusals keep their own way.** A refused line goes back to the setup. A new setup refused over its name goes back to the form. An entry whose setup cannot be shown, because its keys are not whole or it has no `pending.yaml`, can only be removed.
- **A changed plan** is listed first, then planned and shown again, and the page says that something changed and that nothing was done. Where a step had begun by then, it is a stop like the others, with what is up. An abandon whose plan changed keeps the teardown it had, marked as from before, since the new plan may have none.
- **An unfinished hand-off** is gone on with by the plan or removed by `release`, never by the abandon, which farcast refuses once there is a record. An entry beside a record whose cluster was asked for, by `cluster_asked` (§5.1), is no hand-off but a create that did not finish.
- **Nothing is listed any more.** Of an install that was gone on with or agreed to, the app says that it cannot tell whether the cluster is gone too, and which name to look for. An abandon or a release whose answer was lost is done. The abandon's teardown is still there, from its plan. That of `release` is only in its result: an answer that could not be read is offered as it came, to copy or to read, and where none came the page says what to remove in Google by hand.
- **A release that stopped.** Where the record says `deleting`, it had begun, and what is left may bill. Where it says anything else, nothing was deleted. What is still there is planned again, never with the deletion of its data.
- **The storage holds data** (the operator's answer of 2026-12-30). The first plan of a release never deletes data. The app offers the plan that does in two cases alone, for that instance and in that sitting: a plan without it was blocked with `bucket_holds_data`, or a confirm without it was refused so and the plan made after that could not count. It first says that there is data and that deleting it cannot be undone, and, where only the confirm found it, that it was found after the yes and what may be deleted by then. The release that keeps the data stays on offer there. The operator chooses to go on, reads the second plan, and types the name again for it. Leaving the screen, another instance, or a plan that finds nothing stored ends it.
- **Another install's cluster** (`cluster_foreign`, §5.9). An instance that asked for its own cluster gets Look again and Not now, and none of the install's pages sends the operator to a removal, which would delete the other's. A pending install and a hand-off are removed, which leaves that cluster as it is. The app keeps what farcast said for as long as its wizard lives, until a later plan of that install can be agreed to, all of it is installed, a release has deleted the cluster, or nothing of it is listed. So the start says it too and offers no removal, only to go on, which asks Google again, or a new install under another name. A release that is reached all the same says first, and again over the box for the name, that the cluster it deletes is another install's, and promises no end of a bill. Once it has begun it says that this cluster may be gone already.
- **A part that was not made,** by farcast's result: the install is not finished. The page names what is missing, and the way on is a plan of it.
- **An instance made another way, or without its keys on this Mac,** is not finished in the app. The page says why and what to do instead, and offers the removal where farcast would take one.
- **The storage of an install that is done** is open, not open yet, locked, or not known. The page names `farcast storage unseal $INSTANCE`, and the app can look again.
- **Another `farcast` is at work on it** (§5.9). Every page says so and offers only to look again: no removal, no other try, and no teardown to copy. One that may be the only copy is kept, and the page and a quit say so. A run refused with `run_in_progress` is followed by the listing. Once the other one is done, an install that is whole is opened, the rest of one is planned and asked anew, and one that was removed is shown so.
- **The copy of the storage keys.** Where farcast refused it or could not finish it, the page says that no copy was made, and why. Where its answer was cut off, cannot be read or is of another commit, it says that it cannot tell, and not to count on a file there. The page under it says what it said before.

- **A terminal at the same time.**
  - A terminal `farcast` shares the configuration directory (A21:227).
  - An entry that moves between a plan and its confirm changes the digest, and the confirm is refused `plan_changed` (cli/consent.go:558).
  - The abandon re-checks its entry after its question (cli/installabandon.go:221-227). A few milliseconds of race remain (BL:418-421, B79). *(2026-12-30, offline: not where the system has the lock of §5.9, which the abandon holds from its answer on. It still looks at its entry again.)*
  - The app reads the state again before each step. *(2026-12-30: no page is made anew before each step. The look before each line, §6, only holds the name and the commit. The app reads the state for its pages after whatever went wrong, as the window opens, and on the way back to the start. Before Go on, Remove it and Release it is W11's to read, §11.)*
- **The app quit, or the Mac slept.** Before the hand-off nothing billable exists, and the entry resumes (farsight/cli/README.md:374). After the yes, see Q8: the record may be at `error` or still at `provisioning`.
- **The Install window closed.** Runs belong to an app-level object, never to the window, so closing it stops nothing, and reopening it rejoins the run (§6).
- **The keys.** Nothing erases them by age (A24:104). Only an abandon's confirm or a release does.

---

## 10. Testing offline, and the wizard's walk

### Offline

- **Go:**
  - a vector test for each new document, event stream and kind;
  - an install replayed from the check to the confirm, against the federation fakes `cli/enrolverify_test.go` uses and a fake planck provider, with its events compared to `cli/testdata/events/`;
  - the stdin join against `cli/testdata/coordinates/lines.json` and new broken-line vectors shared with Swift;
  - `--confirm` refused `plan_changed` after the entry is edited;
  - every kind's mapping;
  - every new seam that could reach the network joins the refusing-defaults test (M3P:84);
  - the catalogue's invariants: IDs unique and region-shaped; a place, a country and one of the six continents on each; coordinates whole degrees within range; the `default` listed, open and equal to install's and planck's defaults (cli/install.go:54; gke/gke.go:22); every restricted entry with its reason; and the time-zone mapping equal to the one computed again from the pinned `zone.tab`, every zone mapped to an open region (§5.12);
  - `install --check` alone and with inputs, as vectors: the offer, a region in the catalogue, outside it, restricted and not region-shaped, each warned and never refused; the cost choices at today's floor, and at a floor whose total plus USD 20 falls exactly on a USD 50 step; a non-finite limit refused;
  - the land mask's generator run again on the pinned dataset, its output equal to the Swift source (§6);
  - the suggested name: held to `ValidateInstanceName`, never taken on this Mac, never the reserved prefix, and drawn again from a seeded reader the same way;
  - the region caveat at the terminal's cost question and in install's JSON result, and absent for us-central1; the plan's cost fact with no new field, and every existing plan vector unchanged;
  - under Q11, the block's new head against setupblock's fake `gcloud`: one billing account, several, none, an answer that is neither; the create refused by a policy, a quota and a taken ID, each with nothing made after it; a second paste keeping the project; and the line's check, F4's join and both teardowns unchanged on their existing vectors.
- **Swift:**
  - `ScriptedExecutor` (farsight/client/apple/FarSightKit/Tests/FarSightCoreTests/CLITestSupport.swift:56) gains stdin capture and timed, streamed stderr; *(2026-12-30: it has, W10.6)*
  - `InstallFlow` driven through every row of §9; *(2026-12-30: built, `InstallFailuresTests`. Beside it `InstallSaysTests` holds what the pages say of the bill, of a deletion and of nothing being done, after everything that can go wrong)*
  - the join on the shared vectors;
  - the pasteboard writer and the address opener through fakes;
  - the argv test, on both sides; *(2026-12-30: built, W10.8)*
  - the check document decoded from Go's vector, the catalogue among it; *(2026-12-30: and the map fed from it, `RegionTests`)*
  - the time-zone lookup on a few fixed identifiers, against the vector's own mapping, and the default for one it lacks;
  - the projection, the fit and the pick as values: a press near one dot selects it, a press near two zooms to fit them and selects nothing, a press far from every dot selects nothing, and a restricted region is selected only after its acknowledgement;
  - the land mask decoded: its size, and its count of land cells, pinned so a damaged edit fails;
  - on the Mac, through the accessibility tree as the UI tests read it (farsight/client/apple/FarSightKit/Tests/FarSightUITests/HitTestTests.swift:449-452, at bbbe4b5): one element per region with its label, frame and `.isSelected` on the chosen one; the list's sections in the catalogue's continent order; a selection in the list showing on the map and back;
  - the map, the list and S2's choices laid out at Dynamic Type sizes up to the largest, as the widgets' tests do (farsight/client/apple/FarSightKit/Tests/FarSightUITests/WidgetFoldTests.swift:298, at bbbe4b5);
  - the cost choices with none selected and Continue disabled until one is;
  - the finder against a `FileProbe` table: a candidate in each fixed place, one with each of Settings' problems, several at once listed and none picked, and nothing run.

  All of it runs under `swift test` and `xcodebuild test`.
- **A stand-in for the hand check.** `farcast-rehearsal` gains a mode that answers install's command lines with the vectors' documents and events, at real delays. It makes no key and sends nothing, so the window can be checked by hand. No seam redirects a real farcast's Google endpoints [inferred: such a seam in a release build would be a hole].

### The walks

- **The terminal first** (PLAN.md:576). Every new CLI form is walked from a terminal before the app relies on it.
  - Up to the plan, and the abandon with its teardown paste, it is free, as the re-walk was (RB:1220).
  - The free walk also pastes the block into an ephemeral Cloud Shell session, which settles S4's address (Q2).
  - Under Q11 it pastes the block that makes the project, in that session, and abandons it with its teardown paste. Making a project bills nothing [inferred, RB:329], but its ID stays reserved and it counts against a quota [platform report], so the walk's runbook asks the operator's yes for it first. If the block cannot make the project there, the wizard keeps the pasted project alone (Q11).
  - Install's confirm, and the resume and release forms if built, need the billable session.
- **The app last.** One billable session, which needs the operator's G0a choices and G0b yes in the session that walks it. Its default order:
  1. From the terminal, on one instance: install's confirm with `--events`, and, if W6 is built and G0a chose a quit, a quit during that create followed by the record's resume, its confirm with `--events`; then `connect`, `reader grant` and `kernel deploy`, each by plan and confirm with `--events`; then `release --plan` and `--confirm` if W7 is built, or `release`. On 2026-12-21 connect's and kernel deploy's plans and confirms, and reader grant at a terminal, were walked without `--events` (RB:1079-1082).
  2. Only if step 1 found no defect: the app's own install, by its one plan, and `world`. A defect in step 1 stops the session after its release, and the app's part waits until the fix is walked from the terminal again (PLAN.md:576).
  3. Release from the app (Q9) or from the terminal, and the teardown paste.
- **G0a's choices:** a new project or an existing one (Q11), the region, chosen on the map in the app's part, the cost limit, Data Access for the walk, the optional steps (an abandon with its teardown, a second paste, a quit during the create), and whether the terminal's confirm shares the session.
- **The scrub rule** of the install walk holds for every record (RB:65-84).
- **The console during the walk.** The agent may offer to make a console change in the built-in browser, one explicit yes per change, as at W1.0 (RB:1072). Pastes and typed confirmations stay the operator's. The app itself never scripts the console (A24:92).
- **Cost.** One instance is about USD 0.106 an hour by the floor's model [inferred] (RB:26). The install walk's instance lived 60 minutes (RB:1097).

---

## 11. The step plan

Each step passes `./check.sh` alone and is committed only when the operator asks. Each step's records come last, after the gate passes (M3P:83). What each step depends on is the table's "Needs" column; every question named there is answered (§12). The sizes are [inferred].

| # | Builds | Needs | Size |
|---|---|---|---|
| W1 | App: the fixture prototype, the region map and its land mask among it | Q3, Q11, Q12, Q13 | L |
| W2 | CLI: documents, kinds, `--check` and its offer, the region catalogue | Q13 | L |
| W2b | CLI: the block that makes the project, `--new-project` | W2, Q11 | M |
| W3 | CLI: the line on stdin, `--verify-only` | W2 | S |
| W4 | CLI: install's and the abandon's plans | W3, Q4 | L |
| W5 | CLI: progress events | W4, Q5 | M |
| W5b | CLI: one plan for the whole FarCast (§5.14) | W5, W6, B17 | L |
| W5c | CLI: the one yes also opens the storage, and a terminal's yes covers the whole (§5.14) | W5b, the two answers of 2026-12-25 | L |
| W6 | CLI: a record resumed (B82) | W4, Q8 | M |
| W7 | CLI: release's plan | W4, Q9 | M |
| W8 | The terminal walk, its free part | W2 to W5, W2b, W5b's plan | S |
| W9 | Records: decision 9 amended, the finder's note | Q1, Q12 | S |
| W10 | App: the core | W2b, W5, W5b, W5c, W6, W7, W9 | L |
| W11 | App: the live window | W10, Q2; W8 for S4's address | L |
| W12 | The stand-in and the hand check | W11 | S |
| W13 | The billable walk, its runbook, the records | all; G0a, G0b | M |

**W1, the fixture prototype (app).**
- Builds: the Install window, S0 to S10 and SA, against fixture documents shaped as §5 proposes; the drawn landmarks. No backend change, as ADR 0021's step 1 allows (A21:265).
  - The window runs on a fixture executor in FarSightFixtures, a source target the app already imports (App/FarCastApp.swift:3). `ScriptedExecutor` lives in the test target and cannot be linked into the app (farsight/client/apple/FarSightKit/Tests/FarSightCoreTests/CLITestSupport.swift:54-56).
  - The window is marked illustrative, as the "Illustrative world" window is (App/FarCastApp.swift:41), so it cannot be taken for a real install beside the live Connected view.
  - The region map of §6 in full: the land mask, after the operator's yes to its download; the projection, the fit and the pick; the list beside it; the time-zone default; and the accessibility elements. Its fixture catalogue holds Google's public regions, places and continents as W1 reads them from Google's pages, kept in Swift source in FarSightFixtures, so the gate's resource list is unchanged (check.sh:477-480) [proposed]. W2's vector replaces it in W10.
  - S2's other choices: the cost amounts, none selected; the suggested name; and, by Q11's answer, the new project's line with the pro's disclosure.
  - S0's finder list, against a fixture `FileProbe`; no real place is statted until W11.
- Tests: `InstallFlow` on the fixtures; the map's values, the land mask and the time-zone lookup; the map's accessibility elements and the list.
- For the operator: a window to try with fixtures, a map among it. Nothing runs.

*(2026-12-22, W1 built and reviewed, `./check.sh` passed. Its screens were looked at as its tests draw them; in the running app only the first ones were, up to Basics. This note says where it departs from §4 to §7, for the operator to accept or change, and what the screens need of later steps.)*
- **Opening it.** File > "Try the install wizard (illustrative)…", or the button of the same name in the setup window. The strip over the window picks one of ten courses of events to play.
- **Where it departs:**
  - S1 runs `install --check` alone as it opens, for the cost it shows. §4's table has nothing there. The run reads this Mac's own files.
  - S1 does not say "never a work account", which turns away an operator whose company's account should own the instance. It says to check that the account is the one that should own the instance and pay for it.
  - S2 says in the open, beside the amounts, what the limit does not count: the cluster with its figure, storage and network traffic. Its bars are drawn from the floor's metered part. It also says that the limit does nothing until Watch spending is set up.
  - S2 selects a restricted region at once and then asks for the tick, which Continue waits for. §4 and §6 select it only after the tick.
  - A plain scroll over the map scrolls the page. ⌘-scroll, a pinch and the map's buttons zoom it. The land's dots are white at a fifth, and not the palette's grid colour, which could not be told from the ground.
  - S3 says what is so of the keys' files and no more: they are sent nowhere and their permissions are set for the operator alone, and an administrator, a program the operator runs or a backup could still read them.
  - S7 and S8 say "from the moment it is created until you release it". The total says "estimated"; the parts' figures and the limit stand as they are.
  - SA: a removal refused because the install has become an instance shows no teardown, since pasting it would delete that instance's accounts.
  - The window is at least 393 by 640 points.
- **What the screens need of later steps:**
  - W2: the floor's metered part in the offer (§5.2), and a kind of its own for an entry whose `pending.yaml` is gone. The time-zone mapping leaves out abbreviations such as EST, which fall to the default region.
  - W2b: fixed words for a refused project and a refused billing link, which the operator is asked to recognise. *(2026-12-24: built. The app cannot read Cloud Shell, so its guide should show each line by its first words, such as `project: refused`, `billing link: refused`, `billing accounts: no open one` or `billing: linked, but not seen as enabled`, since `project:`, `billing link:` and `billing:` alone also begin lines that report no trouble. It should hold its quotes to the vector `setup_new_project.json`.)*
  - W4: in the abandon's plan, who made the project; in a plan's cost fact, each line's name as the floor's lines have it, so every screen calls a part by one name (B185), and what the steps after the install add, since an install gone on with has no offer.
  - W6: a kind of its own for a cluster in an error state.
  - W7: release's result with its teardown block, since the prototype's reply to a confirm carries no document.
  - W10: with no `farcast` found, a way on (B180). *(2026-12-30, W10.18, offline: the core is there, its buttons are W11's.)* A run's reply is matched to its command alone, so two like reads are answered in the order they began.
  - W11: keeping the Mac awake, and the quit guard. The screens say to keep FarCast open and promise neither. *(2026-12-30: the guard is W10.20's, and on a Mac the screens no longer say it.)*

*(2026-12-23, W1's screens made again for the operator's decisions; how they are is §4's *The screens since 2026-12-23*. This list replaces the one above where the two differ.)*
- **Built:** `InstallFlow` with one plan and one confirm for all six parts, S9 and its skips gone; the one window, its panes, bar and help; the removal and the finished install in the same look. `InstallJourney` holds what is looked at, and never what is so: that is `InstallFlow`'s.
- **The cloud step**, added last. The draft holds the cloud, and nothing is checked or made without one that is ready. farcast is not told of it yet: W10's command lines carry it as `--provider`, which `install` takes already (`gke` unless said otherwise), and what a second cloud needs of the steps after it is not designed.
- **Opening it.** As before. The strip over the window picks a course of events, eleven now, one of them with no `farcast` picked. *(2026-12-25: twelve, with one where DataSphere does not answer in time.)* *(2026-12-30: twenty-five.)*
- **Where it departs from the first design, for the operator to accept or change:**
  - The four nearest regions stand as cards under the map, and the list is behind a button in the map's corner. The map's one button, "Whole world", undoes a zoom.
  - Nothing says "never a work account", nor that the limit does nothing before the kernel is there, since it is there with the rest.
  - The wizard does not say that the limit can be changed later: no command does it (B175).
  - The removal's tick reads "I saw “Teardown complete.”, and the pool's line says deleted or absent". Under it stands the way past the teardown: "I never pasted the setup, or it made nothing" until the line has come back, and after that "The teardown cannot run any more. Erase it here anyway".
  - Where an erasing failed half way, the screen says that its teardown may be the only copy left, since farcast may have lost it with the rest, and the way out is Leave anyway and not Keep it. Nothing is said to be unchanged once an erasing began.
  - That a removal takes one more paste is said at the yes, under "Google bills you until you remove it.", and no longer at the start.
  - The limit's step says that no message comes as spending nears it: the kernel only logs it, and the map shows it when it is refreshed.
- **Checked.** `./check.sh` passed. Every step and the removal were looked at as the tests draw them, and in the running Mac app the steps from Welcome to Google; Install, the finished install and the removal were not looked at there. The cloud step was looked at as the tests draw it, in four window sizes, and pressed in the running app, where how it looks on glass was not seen.
- **What is not so yet.** The one yes is played by the fixtures: farcast has no such plan before W5b. The copy of the storage keys saves nothing. *(2026-12-25: farcast has the plan since W5b, built offline, and the fixtures' plan was brought in line with it. The app still runs nothing, and the fixtures play the yes.)* *(2026-12-30: the copy has its page, W10.21, and the fixtures play that too.)*

**W2, documents, kinds and the inputs check (CLI).**
- Builds: the schema and stamp on install's setup, result and abandon documents; the setup document version 2, with `expect`; `install --check`, alone and with inputs, with its offer (§5.2); the region catalogue in planck, read from Google's public pages that day, with its time-zone mapping and the pinned `zone.tab` copied from the Mac (§5.12); the region's warnings on every path, never a refusal; the cost choices and the suggested name with its word list; the region caveat at the terminal's cost question and in install's JSON result; a non-finite limit refused; §5.9's kinds but `create_unfinished`, which W4 adds with its producer, its vector and its Swift decoder; their vectors; Swift's decoders of these documents and kinds, the catalogue among them, and the copies, in step, with `install` added to check.sh:417's list, a reviewed change (§5.1).
- Tests: the vectors; each refusal's kind; `--check` on every name state; a non-finite limit; §10's catalogue, cost-choice, name and caveat tests.
- For the operator: `install --check` exists and lists the regions farcast knows; a region outside them is warned on; install's cost question names the region its prices are for; install's JSON gains fields, and its refusals gain kinds.

*(2026-12-24, W2 built and reviewed, offline, `./check.sh` passed. Where the code departs from §5, and what it leaves to later steps:)*
- **The catalogue.** All 43 regions were checked against Google's pages: Compute's, Artifact Registry's and Cloud Storage's locations on 2026-12-23, and Autopilot's price list and Dammam's access page on 2026-12-24. The table's `as_of` is 2026-12-23. The mapping gives 542 time zone names to 40 regions: asia-northeast2 and europe-west3 are no zone's nearest, and me-central2, which is not open to everyone, is given none. `services` is held once for the whole table, since a region that lacks one of the three is not listed, and the prices' region and month are the floor's (`floor.pricing`). `zone.tab` and `tzdata.zi`, version 2026f, are copies of the Mac's own.
- **A region is never refused.** The check's words for a region are the three warnings alone, with no `ok`: an empty list is fine. A restricted region also carries its `access`.
- **`pending_unrecorded`,** a sixth kind, is the one W1 asked for: an entry whose `pending.yaml` is gone, from `install` and in `instances`. Beside an instance's record a stopped hand-off left it, which `--coordinates` finishes, and the app's resume reads the two apart.
- **A refused line's envelope** has a `line` object: which line, which field and why, in the codes `coordinates/lines.json` holds.
- **An abandon overtaken after its print** puts two documents on stdout, its own and then the envelope that says not to paste the block. The app looks for an envelope on the last line, so it stops offering that block. W10's runner must read stdout for a refusal before it reads a document. *(2026-12-30, W10.19, offline: it does, whatever the exit code. An answer that was cut off or cannot be read is told as that, and a confirm that ended so, or that failed with no refusal, as one that may have done what was asked.)*
- **B86 is fixed with it:** a pending install refuses `--project`, `--region`, `--provider` and `--cost-limit` whatever their value.
- **An abandon's `abandoned: true` is printed before anything is erased,** so it never says that all of it went. W10 must read the listing before the app says that the install is gone, which the prototype says at once (B213). *(2026-12-30, W10.12 and W10.13, offline: the app reads the warning `files_left`, which says what stayed, and reads the listing after a removal that failed.)*
- **Not in the verdicts:** `--check` says that a project is in use, and not by whom, and `instances` names no project either.
- **Left to later steps:** B210 to B216 in the backlog. W10 needs B214, the setup run that finds the name taken by a pending install, and B216, the floor's lines, which add up to a cent more than its total. *(2026-12-30: both are done, offline, in W10.13 and W10.3.)*
- **Nothing was run against Google,** and the app runs none of it before W10. *(2026-12-30: nor since W10, before W11.)*

**W2b, the block that makes the project (CLI).**
- Builds: §5.13: `--new-project`; the project's ID in the draw; `project_origin` in `pending.yaml`, the record and the setup document; the block's new head; the console guide's two new steps; `--check`'s `new` verdict.
- Tests: §10's tests of the new head against the fake `gcloud`; the walked checks on their existing vectors, unchanged; `--new-project` refused with `--project` and on a resume.
- For the operator: `farcast install --new-project` shows a block that makes the project and links billing; `--project` is unchanged.

*(2026-12-24, W2b built and reviewed, offline, `./check.sh` passed. Where it departs from §5.13, and what it leaves to later steps:)*
- **Nothing was run against Google.** The block ran in `sh` and `dash` against setupblock's fake `gcloud`, which gained projects and billing accounts. What the real `gcloud` does was read from its source, version 581.0.0, and from Google's pages. Cloud Shell's awk, mawk, is not on the Mac and was not tried.
- **The question stays inside one `if`,** which a shell reads whole before it runs any of it. So this block pasted twice, the second time while the first waits for its answer, changes nothing. Every other block's question has no such cover (B217). *(2026-12-24: it has now. Every other block's question, its read and its check stand in one `{ …; }`, and a test pastes the rest of each block into bash as a second paste would.)*
- **A failure is not believed at once.** `gcloud projects create` can exit non-zero with the project made, and a link can exit 0 with billing not enabled. So the block reads the state after both.
- **The billing link comes only after a read that answered,** or in a project this very paste made.
- **Google's default API,** `cloudapis.googleapis.com`, is left out of the create and enabled with the others, each retried.
- **The app's words are unchanged.** W10 and W11 need: the causes above split out of `.projectRefused` (B171); "Answer y" beside a number; and one line that some runs take several minutes. *(2026-12-30, offline: all three are there, the first since W10.16.)*
- **W4 and W7:** the abandon's plan and release's plan are to name the project that stays and say who made it. Both commands' words say now that a project the setup made stays, without naming it, and neither command's JSON says anything of it.
- **W8 gains checks,** beside those it had: whether a new project has the network `default` and the Compute API on, which the cluster's create needs (B218); whether Google brings its own two accounts, each an Editor; whether Cloud Shell's authorization dialog comes only after the paste; and the block under Cloud Shell's own `sh` and `awk`.
- **Left to later steps:** B171 and B217 to B220 in the backlog. *(2026-12-24: B217 and B220 are fixed, offline: a block pasted twice stops with nothing changed, and a refusal names an organization's own policy too, `customConstraints/`. Both change the bytes of every block, those the walks of 2026-12-21 pasted among them, so W8's walk gains the setup, the abandon's teardown and release's as they are now.)* *(2026-12-30: B171 is done, by W10.16.)*

**W3, the line on stdin and `--verify-only` (CLI).**
- Builds: §5.4 and §5.5, and B151's bound refusal at the prompt. `--verify-only` opens the keys through `openPendingEnrolment`, and devicekey's comment on its callers names it (farsight/cli/internal/devicekey/custody.go:452-458).
- Tests: the join on stdin against the shared vectors, five pieces taken and more than 4 KiB refused among them; a verify from each state against the federation fakes; the custody scan with no new site.
- For the operator: a line can be given without argv, and verification can stop at `verified`.

*(2026-12-24, W3 built and reviewed, offline. Where it departs from §5.4 and §5.5, and what it leaves to later steps:)*
- **Nothing was run against Google.** `--verify-only` ran against the federation fakes, as the resume's own verification does.
- **The flag's own value is joined too,** by the rule of stdin, and not only stdin's (§5.4). The prompt's bound sends the operator to `--coordinates` with the whole copy, which must then take it as it was copied.
- **`--coordinates -` at a terminal is refused.** It would wait there with no word, and the cost question could not be asked after it. On a pipe the resume needs `--yes`, as with no terminal today; `--verify-only` needs neither.
- **The order of the states.** On an entry verified before, `--verify-only` sends nothing, holds an answer to the verified number, and says that it was verified before. An entry at `keys_made` whose keys are whole is taken with a line, as the resume takes it. A stopped hand-off, and an entry on fallback 3, are `install_state`.
- **A run that waited looks again before it saves.** A run can wait minutes for its line or for Google, and another can verify the entry meanwhile, or abandon it and begin the name again. The run that waited then stops, `install_state`, and saves nothing. Before, it would have put its old copy over the entry, which strands a verified setup and loses a new one's IDs. It is a look and not a lock (B79). *(2026-12-30: still so. A run that waits for its line, or only asks Google, does not take the lock of §5.9.)*
- **A line of no more words than the setup line has is not joined,** outside the prompt, since that could move a digit from the project's ID to its number. A break never makes such a line.
- **An interrupted read ends at once,** and takes no line that came by then.
- **For the app (W10):** it writes the line to farcast's stdin and must take a closed pipe, since farcast can refuse a run before it reads anything. `verified()` decodes the document, and `coordinates/joined.json` holds the join's cases for B152. *(2026-12-30, offline: the stdin is W10.6's, the join W10.5's.)*

**W4, install's and the abandon's plans (CLI).**
- Builds: §5.6 and §5.7, the create's bound and the region read among them, and the new facts `setup`, with `project_origin`, and `region`. The cost fact gains no field, so no existing plan vector moves (§5.6, fact 1). B103 is fixed, and its entry deleted.
- Tests: plan vectors for a first install, a stopped hand-off and an abandon; `plan_changed` after an edited entry; each block, a region the fake provider does not know among them; the create's bound against the fake provider, with the record left at `provisioning` and `create_unfinished`; the `--yes` and terminal paths unchanged.
- For the operator: install and its abandon take `--plan` and `--confirm`.

*(2026-12-24, W4 built and reviewed, offline. Where it departs from §5.6 and §5.7, and what it leaves to later steps:)*
- **Nothing was run against Google.** The reader's read of the cluster, its refusals and codes, a region Google does not know, and the create's bound ran against fakes; W8 meets them. *(2026-12-27, the terminal walk met the first of them: the reader's read of a cluster that was not there, before the question and after the yes [inf]. The rest is open.)*
- **The key of the setup's hash** is drawn with the entry's other values and is the one secret `pending.yaml` holds. An entry without one, which only a farcast from before W4 can have made, has no plan: it is abandoned, or finished with `--coordinates`. A plan writes nothing but the reader's renewed leaf.
- **A stopped hand-off whose `pending.yaml` is gone has no hash of the line.** Its record holds what the line gave, and the plan binds that.
- **What the read of the cluster found decides the fact:** none, so one is created; one that runs as asked, or that is still being made, so `--confirm` takes it, and a notice says so. One that failed or runs otherwise is a block, `cluster_failed`, which says that this install did not make it, since no plan of W4 is of a record whose create was asked for (W6). *(2026-12-30: that is `cluster_foreign` now, §5.9.)*
- **What stops a plan, and what only fails it.** Missing or ended keys, a reader Google refuses and a region it refuses are blocks, printed in the plan. A timeout, no way to Google and an answer farcast cannot read are errors, with no plan.
- **`--confirm` looks twice.** It compares the digest before anything else; then, before the hand-off, it reads the entry and the record on disk again, and refuses with `plan_changed` if either moved. It is a look and not a lock (B79). *(2026-12-30, offline: the look stays, and it also holds the lock of §5.9 from its start to its end.)*
- **The bound is `--confirm`'s alone.** `--yes` and the terminal wait as before. At its end the record stays at `provisioning`, and until W6 the way on is `release` and a new install.
- **The abandon's plan prints the block,** and its confirm prints the same block byte for byte. The plan does not hold the cost limit, the project's number or the setup's key, since none changes what an abandon does.
- **B103 is closed:** the result says why there is no teardown (`no_teardown`: `never_shown` or `ids_gone`), and `google_made_key` that a key file may lie elsewhere. An entry whose `pending.yaml` is gone is now always said to be that, in the terminal's question too, where one with nothing else left was said to be never shown (B87, in part).
- **The hand-off's errors quote no record.** Where a record on disk did not parse, the error could hold a line of it.
- **For the app (W10):** the plans are vectors of their own (`testdata/plan/install*.json`), which the app does not decode yet. *(2026-12-30: it does since W10.10, offline.)*

**W5, progress events (CLI).**
- Builds: the global `--events` for install, connect, reader grant and kernel deploy, and the warning codes; `--events` with `-v` refused; Swift's event decoders and the copies in step, with `events` added to check.sh:417's list, a reviewed change (§5.1).
- Tests: event vectors, one with a line that is not JSON; no ID in any event; stdout the same with and without the flag; `-v` refused.
- For the operator: `-o json --events` streams progress on stderr.

*(2026-12-24, W5 built and reviewed, offline. Where it departs from §5.8, and what it leaves to later steps:)*
- **The flag goes with every command,** so the app may pass it always. A command with no phases writes only warnings. Without `-o json` it is a usage error, as it is with `-v`.
- **Text from anywhere else in farcast is dropped, never passed on,** since it can name an account, a registry or a path. The first such text in a run gives one line, the warning `other`.
- **More phases than §5.8 lists.** `plan.check`, which is `--confirm` making the plan again; `registry` in `connect` and `kernel deploy`; `rollout.wait` in `connect`; `deploy` and `read_only.check` in `reader grant`. `part` says whose image or Pods a phase is about: `fatline`, `shrike` or `technocore`. A step a run has no need of is not said.
- **A phase that failed has no `end`.** The document on stdout says why.
- **`writer.open` covers opening the writer's keys, and sends nothing.** Its first token is minted in the call that needs it, which is the create's, so a refusal of it shows in `cluster.create`.
- **`until` stands only where there is a bound:** the create's under `--confirm`, not under `--yes`.
- **More codes:** `rollout_unfinished`, `not_recorded` and `files_left`, whose `left` says what an abandon could not remove (B213, in part), beside those of §5.8. The router's three name their `instance`, which can be another than the run's; no other line names one.
- **Under `--confirm` a plan's notices are not said again,** since the plan held them. A run with no plan, such as `--yes`, gives the warning `other` for them.
- **A line the app does not know does no harm.** Swift reads another schema, phase, state or code as something to pass over, and what is not JSON as text.
- **A phase ends once what it did is recorded,** so no line stands between a load balancer that bills and its record.
- **A reader that goes away does not end farcast.** The lines are dropped, and it does what was confirmed and records it. Without the flag its next text to the closed stderr ends it, as before. A reader that stays and reads nothing holds farcast at its next line once the pipe is full, past any bound, so the app must read until farcast ends (W10).
- **`storage deploy` and `redeploy` have no phases yet.** W5b needs those of `storage deploy`. *(2026-12-25: W5b built those of `storage deploy`, said only inside an install; `redeploy` has none.)*

**W5b, one plan for the whole FarCast (CLI; added 2026-12-22).**
- Builds: §5.14, after W6 for its resume and with B17 fixed first. `connect`, `reader grant`, `kernel deploy` and `storage deploy` stay as commands of their own, for a terminal and for repair.
- Tests: plan vectors for a fresh install, for each stop on the way and for an instance lacking one part; one digest, and `plan_changed` when any part's facts move; a run stopped at each part, planned again and finished; `--yes` covering no more than it does today.
- For the operator: one plan, one yes, and a FarCast that is whole.

*(2026-12-25, W5b built and reviewed, offline. Where it departs from §5.14, and what it leaves to later steps:)*
- **Nothing was run against Google.** The load balancer's warm-up, the time a grant takes to spread, DataSphere's Pods that start again until they may read the bucket, and what a real cluster's admission does to the workloads ran against fakes or not at all; W13, the billable walk, meets them. W8 makes no cluster, and walks only this step's plan. *(2026-12-27, met, by a terminal's yes to the same plan: the load balancer's address was recorded about 3 minutes after FatLine and the reader about 3 minutes after that. DataSphere answered less than a minute after farcast began to wait for it, and no keyholder had died before. Autopilot admitted every workload, among them TechnoCore's, whose Pod names a Secret that is not there. A run that stops at a part and is gone on with was not met.)*
- **§5.14's own note** says that nothing is unsealed, what the plan does not show, what is not planned, and which two questions wait for the operator. *(Both are answered and built, W5c.)*
- **Without a plan nothing widens.** `--yes`, a terminal's yes and `--coordinates` make the cluster and its registry alone, and the result says which parts are missing and how to go on. On an instance that runs and lacks parts they are refused, `name_taken`, in words that name `--plan`. *(Since W5c this is so of `--yes` alone; a terminal is asked about the whole.)*
- **What is missing is read from the record alone,** in six words: `cluster`, `carrier`, `fatline`, `reader`, `technocore` and `keyholder`. The plan, the run, the result and `instances` read it the same way. The record gained `keyholder.applied` for it, written once DataSphere's apply went through.
- **One cost fact.** Each line has the floor's name for its part, and `standing_month_cents` is their sum, rounded once, so it can stand a cent beside the lines (B216). The reader has no line, since it bills nothing. The cost facts of `connect`, `kernel deploy`, `storage deploy`, `build` and `run` have both fields too, so those plans' digests changed. *(2026-12-30, W10.3, offline: the lines add up to the sum now. The cents left over from rounding down go to the lines that lost most by it, so TechnoCore is USD 3.69 here and 3.70 in `kernel deploy`'s own plan. `standing_max_month_cents` is new: the most that the lines come to together. The digest of every plan with a cost changed again.)*
- **A stop is one error, with the kind of its cause.** It names the part, what is up and bills, and one way on: plan again, or `release`. Where Google refused the bucket's policy it also names `farcast storage deploy $INSTANCE --plan`, which prints the commands for a project Owner.
- **Each part begins with the record as it is then.** A run stops with `plan_changed` where the record names another cluster or project than the plan, where the namespace was replaced, and where this machine's CA is not the one FatLine was deployed with.
- **Pods that are late are no failure.** TechnoCore's and DataSphere's give the warning `rollout_unfinished`, and `starting` in the result, with exit 0. That DataSphere's replicas answer does not say which deploy made them.
- **For the app (W10):** Swift decodes the result's `parts`, `address` and `missing`, the listing's `missing`, and the new words of the events, and goes by `missing` for what is up. It decodes no plan yet, and it offers the rest also to an instance that farcast refuses to plan (B167). *(2026-12-30, offline: it decodes them since W10.10, and since W10.14 it no longer offers the rest of an instance that was made another way, or whose keys are not on this Mac.)*
- **What the reviews left** is in `docs/backlog.md`, under W5b.

**W5c, the one yes opens the storage, and covers the whole at a terminal (CLI; added 2026-12-25).**
- Builds: the operator's two answers of that day, §5.14's last note; in the app the words, the fixtures and the decoders that go with them, and nothing that runs.
- Tests: the opening of a sealed, a held, a serving and a partly open keyholder, its bound and its stops; the question's text and its `d`; a no from each state in which it is asked; a yes that makes the whole; a plan that changed while it waited; `--yes` covering no more than it did.
- For the operator: `farcast install --name $INSTANCE --cost-limit <amount>` at a terminal, one paste, one yes, and a FarCast whose storage is open.

*(2026-12-25, W5c built, offline. Where it goes past the two answers, and what it leaves to later steps:)*
- **Nothing was run against Google,** and the question was not seen at a real terminal. W13 meets the opening; W8 can walk the question and a no to it, at no cost [proposed]. *(2026-12-27, both met: the question was shown once at a real terminal, with USD 77.42 a month and at most 104.80, and one `y` was enough. The same run opened the storage and ended with exit 0 and no warning. Both replicas read unsealed, and an object was stored, read back the same and removed. Not met: a no, `d`, a plan that changed while the question waited, and a storage that does not open.)*
- **An install goes on by its name alone at a terminal:** `farcast install --name $INSTANCE`, for a verified setup, a hand-off or a create that stopped, and an instance that runs and lacks parts. The setup's line is not asked for again.
- **A copy that cannot make a FarCast is refused first.** At a terminal `install` looks before it makes a key whether it carries FarCast's parts, or finds a checkout to build them from.
- **The yes to the whole bounds the create too,** at 30 minutes, as `--confirm` does.
- **`release` finishes a hand-off that stopped,** on this machine alone and after its own consent, and then releases the instance. Until now it refused one. `release --plan` and `--confirm` still do. *(2026-12-30: since W10.4, offline, they finish one too, and a release of such an install deletes nothing in the cloud, §5.11.)*
- **Ctrl-C ends a question of `install`,** where it waited for Enter before (B221, in part).
- **What was left** is in `docs/backlog.md`, under W5c.

**W6, a record resumed (CLI).**
- Builds: §5.11's resume. B82 is fixed and deleted. B89's untrue line is fixed with it, since the same path meets it (BL:470-473).
- Tests: a failed create, a quit and a create past its bound, each resumed and adopted against the fake provider, from `error` and from `provisioning`; a cluster in an error state blocking the plan; a running cluster with another node account refused.
- For the operator: a record left by a failed, quit or bounded create can be finished, not only released.

*(2026-12-25, W6 built and reviewed, offline. Where it departs from §5.11, and what it leaves to later steps:)*
- **Two ways, as for a hand-off that stopped:** `--plan` and `--confirm` on the certificate route, and `--coordinates` with the setup's line, which works on the route of a Google-made key too, where there is no plan.
- **The plan says first that the create did not finish,** and at which status, so the plan made before the hand-off never confirms this one. It says that the cluster may be there and bill even where the look found none, since a create may still be under way.
- **`install --check` still answers `recorded`.** Its English says that the create did not finish and names the way on; the app reads the record's `status` from `instances`.
- **The cluster an earlier run asked for is taken without the warning of a foreign one,** and under `--events` without `cluster_adopted`.
- **A run whose instance was released while its cluster was being made stops there,** saves nothing more and does not say that the instance is usable (B89).
- **A cluster of the name whose nodes run as another account is another install's,** since each install has a node account of its own. Neither the plan nor a create that met it names `release` then, which would delete it. planck says it apart, `foreign`, also where a run is stopped while it waits for one that was there before it. What GKE says of the nodes' account while a cluster is still being made is read at W13. *(2026-12-27, read in the terminal walk, with `gcloud` in Cloud Shell: the account of the setup, while the cluster was being made and once it ran, and never another. That is one cluster, seen once in each state. A create that stopped and was gone on with was not met.)* Any other cluster that cannot be used is most likely this install's own, and `release` is the way out. *(2026-12-30, offline: another's has a kind of its own, `cluster_foreign`, §5.9.)*
- **A create ends once the cluster it waited for is deleted,** which until now it waited on without end.
- **Two farcasts can still work on one record.** No lock tells one that waits from one that died (B79). Each reads the record again before its writer opens. W10 runs one `farcast` at a time. *(2026-12-30, offline: no longer two of `install`, its abandon and `release`, where the system has the lock of §5.9, whoever starts them.)*

**W7, release's plan (CLI).**
- Builds: `release --plan` and `--confirm` (§5.11).
- Tests: plan vectors; `plan_changed`; the retype kept for a terminal.
- For the operator: a release can be reviewed and confirmed by digest.

*(2026-12-25, W7 built and reviewed, offline. Where it departs from §5.11, and what it leaves to later steps:)*
- **What the plan says of the bucket is its state, never a count:** `none`, `empty`, `holds_data`, `gone`, or `not_counted` with the reason. A count would change with every write of a running application, and no plan of a live instance could be confirmed. The result has the count.
- **A reader that may not read the bucket never blocks,** because a cluster that bills must be releasable. The writer counts under `--confirm`, before anything is deleted, whatever the plan said. *(2026-12-30, offline: so it does after every answer now, a terminal's and `--yes` among them. At a terminal too a release stops with nothing deleted, with `--delete-data` as well, where the question said that the bucket is empty or gone and the writer finds otherwise. It goes on where the question named what is stored and the writer counts more. Where the writer cannot look into the bucket every release stops there, and the cluster bills on (B28).)*
- **Data without `--delete-data` blocks the plan,** with a new kind, `bucket_holds_data`. With the flag, a confirm stops, `plan_changed`, where the plan said that the bucket was empty or gone and the writer finds data in it, or finds it there.
- **Every release without `--delete-data` counts once more just before the bucket's delete,** the terminal's and `--yes` among them (B16). A bucket that was not there at the first look is looked for once more, with the flag too: an upload under way can have made it meanwhile. *(2026-12-30, offline: the count just before the delete is also made with the flag, where the human was told that nothing is stored. Without an agreed deletion the bucket is then deleted without being emptied, so that Google refuses one that holds an object after all [inferred from its documentation, not walked]. An upload reads the record again once its bucket is there, and writes nothing where the instance is being released by then. A bucket that a first upload recorded meanwhile is counted before the first delete, or stops the release before this machine's keys are erased.)*
- **The block is in no plan,** only its SHA-256: pasted before the deletes it would remove the account that deletes the cluster. It is in the result, whose document names the project and who made it.
- **What a plain release did not check, it checks now:** a record that cannot be saved at `deleting` stops it before the first delete (B51).
- **Under `--events` it says five phases:** `plan.check`, `cluster.delete`, `registry.delete`, `bucket.delete` and `local.erase`. A record that could not be removed is the warning `files_left`, whose `left` is `record`.
- **The names in the plan are the record's.** W10 shows the instance's name for the retype, and nothing of the plan needs typing. *(2026-12-30, offline: the name counts only for the plan it was typed over. The page also says that FarCast looks into the storage again before it deletes anything.)*
- *(2026-12-27, walked against Google: `release --plan` as the instance's reader, with nothing blocked, then `--confirm` with `--events`, in less than 6 minutes, about 5 of them the cluster's. The five phases came in this order, and no hand was needed. The teardown took two pastes: after the setup's two providers were deleted, the first tried one more and was refused, most likely one of the two that Google still listed [inferred; the runbook's T2, fixed offline the same day]. Not met: a bucket that holds data, a reader that may not look, and the name typed again at a terminal.)*

**W8, the terminal walk, its free part.**
- Builds: a short runbook, then a walk from a terminal at no cost: the check, the setup, the paste into an ephemeral Cloud Shell session, the line on stdin, verify-only, the plan, Not now, the abandon's plan and confirm, and the teardown paste. If the block does not run or end complete in the ephemeral session, it is pasted into a plain one, and S4 keeps the plain address (Q2).
  - Under Q11 the setup is `--new-project`'s, after the operator's yes to making a project (§10). The walk records whether the billing reads needed an API, how long the project took to accept the API enables, whether the Workload Identity counts' question came, how the block ends if the billing link is refused, and what the teardown leaves in the project. *(2026-12-24: and W2b's own list, above.)*
  - It also reads the plan's region read for a region Google does not know, from the terminal (§5.6, fact 3).
- Tests: none new offline; it walks what W2 to W5 and W2b tested.
- For the operator: one free session in Cloud Shell.
- *(2026-12-27, not run on its own. The terminal walk (W13) took in, in a project that was there before: the setup with `--project` and `release`'s teardown, as they are now, in Cloud Shell, and the authorization question, which came after the paste. What stays for W8: `install --check`; `--new-project` with all it was to show, the network `default` first (B218); the ephemeral mode; the line on stdin and `--verify-only`; `install --plan` and a no; the abandon's plan, confirm and teardown; and a region Google does not know.)*

**W9, the records that let the app write.**
- Builds: by Q1's answer, a dated amendment to ADR 0021 decision 9, until 7.1, naming §5.10's pinned lines: the check, alone and with inputs, the setup and its re-show, and the verify, which are local or enrolment; and every act that costs money, writes to Google or erases keys, under `--plan` and `--confirm` only. Verification 5's first bullet changes with it (A21:471-472).
  - By Q12's answer, a dated note on decision 9's "absolute path the operator confirms in Settings" (A21:283) and on decision 6's planting surface (A21:223): the app offers what it finds in a fixed set of places, and never chooses or runs one for the operator.
- Tests: none; the argv test that enforces it changes in W10.
- For the operator: the app's limit changes in the record before it changes in code.
- *(2026-12-25, written: ADR 0021 decision 9 has the amendment, with a note on decision 6 and on Verification 5. It pins the lines as they are since the one yes: install's, the abandon's and release's plans and confirms, and none of `connect`, `reader grant` or `kernel deploy`. The app may pass `release --delete-data`, by the operator's answer of that day: only after they have read in the plan that the bucket holds data, and have retyped the instance's name. By another answer of that day it may also save the copy of the storage keys, which the list had left out.)*

**W10, the app's core.**
- Builds: the executor's stdin and streaming; `CLIOperator`, with its commit check before each run that makes keys or sends anything; the plans' decoders; `InstallFlow`; the Swift join (B152, deleted); the pasteboard writer; the address opener; the map fed from W2's check document in place of W1's fixture; the finder's candidates and verdicts as values; `plan` added to check.sh:417's list, a reviewed change (§5.1); `argv.json` and the Go test, in one commit with `CLICommand`.
- *(2026-12-25, four things to add, found by reading and in W5c.)*
  - **The copy of the storage keys:** the line of `storage key export`, its passphrase on stdin, and its result's decoder. Before the app uses it, farcast says so when the copy could not be written whole (B294). *(2026-12-30, offline: since W10.1 farcast says that a copy is there only once the disk has all of it, and removes what a failed one left. A passphrase on stdin is at most 4096 bytes, and a longer one is refused, where it was cut before. The result begins with `schema`, `kind` and the stamp. The app's part was built in W10.21, all but the system's save panel.)*
  - **A storage that was not opened** (W5c). `keyholder` in the result's `parts` says how it ended, `up`, `sealed` or `starting`, and is what the app goes by: the warning `storage_not_opened` says only that it was not opened in this run, and `rollout_unfinished` for `datasphered` can stand beside an open storage. Once the wizard is left, `instances` does not say that a storage is sealed, so the start list calls such an install finished (B285). *(2026-12-30, W10.12 and W10.14, offline: the app goes by `parts`, and where they do not say that the storage is open it asks `world`, §9.)*
  - **A `farcast` that cannot install.** One made with a plain `go build` carries none of FarCast's own parts and compiles them from a checkout, which it looks for from the directory it runs in. The app runs it in `/`, so it finds none, and the plan of the whole is refused, after the paste at Google. So the app refuses such a copy for an install before any key is made, and says how one is built that can. `version` says whether a farcast carries them, in `embedded`. Whether they may be deployed is farcast's own rule, on its version and its commit, so `install --check` is to give that answer, by the rule the plan uses [proposed]. For reading an instance such a copy stays as good as it is today. *(2026-12-30, W10.2 and W10.18, offline: the check gives it, `own_parts`, §5.2. The app installs with `carried` alone. Any other verdict, `from_checkout` and one it does not know among them, it refuses on the first step, before the form is checked or a key is made, and it says why and how one that can install is built. It holds to that answer for as long as that `farcast` is the one picked, and asks for it before it goes on with a pending install too. Three things stay open with any `farcast`: removing a pending install, releasing an instance, and going on with one that may bill already, whose plan says what that `farcast` cannot do.)*
  - **The most a part may cost.** The app has one figure for each part. On a cluster without bursting support the parts that run Pods cost more, USD 104.80 a month in all for the USD 77.42, and the plan says so for each, in `max_month_cents`. *(2026-12-30, W10.3 and W10.9, offline: the plan has their sum too, `standing_max_month_cents`, and the wizard shows both.)*
- Tests: §10's Swift list.
- For the operator: nothing visible yet.

*(2026-12-30, W10 built, offline, not walked, in the steps W10.1 to W10.23 that the notes of this document name. Nothing was run against Google, and no window of the app starts any of it before W11. Where it departs from the above, and what it leaves:)*
- **Some of it is farcast's.** The copy of the keys that is called one only once it is whole (W10.1), `own_parts` (W10.2), cost lines that add up (W10.3), a stopped hand-off released by plan and confirm (W10.4), the lock (W10.23), the kind `cluster_foreign` and the listing's `cluster_asked` (§5.9, §5.1), and what a release counts before it deletes (W7's notes).
- **The lock came with the operator's second answer to Q8.** Since a quit leaves a confirm running, an app opened again, or a terminal, could start a second `farcast` beside the first. farcast itself refuses that now (§5.9).
- **Four kinds of run** in place of two, and one table of what may stop each (§6).
- **The quit guard** is built here and not in W11 (§6).
- **The app reads `world` by itself** once after some installs, to say whether the storage is open (§8).
- **The map** takes its regions from the check's document. The prototype keeps its own copy, which a test holds to farcast's vector.
- **A whole install is replayed** in a test (W10.22), from the empty first screen to the finished install, through `InstallFlow` and `CLIOperator`, on an executor that starts nothing and prints farcast's own documents. Then a pending install is abandoned, and an instance is released, once with nothing stored and once where only the confirm finds data. Every line is held to `argv.json`. The clouds behind the documents are fakes, and the app's window is not in it.
- **The copy of the storage keys** was tried on the dev Mac with a real `farcast` and no network. Of 24 passphrases handed over by the app's own code and then typed into the import, three did not open their copy: two of 1024 bytes or more, and one with a carriage return inside. Each of 120 exports stopped at a random moment left a whole copy or none.
- **What no test shows:** the quit's window, the Quit item, ⌘Q and the locked rows in Settings, which are built and were not pressed; the app quitting while a real `farcast` works, a logout and a force quit; that a copy stays on this device; and that the mark in the record outlives a power cut. The quit is for W8's walk or a try on the Mac: once in each case, with a teardown nobody has copied, during a release, right after a yes, and with a sheet open.
- **Left to W11:** the window itself, the browser's opening, the buttons that find or choose a `farcast`, the save panel, keeping the Mac awake, and reading the listing again when the window comes to the front and before Go on, Remove it and Release from the start, whose lines are as old as the last look.
- **What the reviews left** is in `docs/backlog.md`, under W10.

**W11, the live window.**
- Builds: S0 to S10 and SA on the live CLI, the region map on S2 among them; the finder on S0 and in Settings, statting its fixed places, by Q12's answer, with its comments reworded; the quit guard as a command group, with no `check.sh` change (Q8); keeping the Mac awake; SetupView's and Settings' text; VoiceOver and Dynamic Type.
- *(2026-12-25: also the copy of the storage keys at the end, with the save panel and the passphrase; and on S0, that a `farcast` which cannot install is shown as such and is not picked for one, W10.)* *(2026-12-30: the quit guard was built in W10.20, with its decision, and the copy's page with its passphrase in W10.21, so the save panel is what is left of the copy. New here: the listing read again, as W10's last note says.)*
- Tests: the flow on the scripted executor; the quit guard's decision as a value; the run ownership rule's decisions, a closed window and a second write run among them (§6); the accessibility labels, the map's elements and the list among them.
- For the operator: FarCast can install an instance.

**W12, the stand-in and the hand check.**
- Builds: the rehearsal mode of §10, then a check of the window by hand from Finder, at no cost.
- Tests: the stand-in's own Go test, that it makes no key and opens no connection but loopback.
- For the operator: a free look at the real window.

**W13, the billable walk.**
- Builds: a runbook, written first; G0a and G0b in the session; the terminal's part of §10's step 1, with W5b's one plan in place of the four commands, then the app's walk only if it found no defect (§10); findings fixed by the operator's decisions; the records last.
- Tests: `./check.sh` on the walked tree, before and after any fix.
- For the operator: one billable session, about one instance-hour per instance [inferred from RB:1097].
- *(2026-12-27, the terminal's part prepared: [its runbook](../runbooks/install-wizard-terminal-walk.md) is written and its kit tried offline. The operator chose it as the next walk that day, ahead of W8 on its own; with a new project it takes in most of W8. The operator's yes came that day in the session that walked it, for the project of the last walks and not a new one.)*
- *(2026-12-27, the terminal's part walked in part, at 01f7e2c, by a terminal's yes and not by install's `--confirm`: one paste of the setup, one yes, and the whole FarCast. The cluster was recorded in minute 6 and the last part in minute 14, and the run ended before minute 15. Verification took 38 and 40 seconds. TechnoCore counted the low figure, so the cluster had bursting from its first day. It billed for 21 minutes, USD 0.04 to 0.08 by farcast's model; the real bill was not read. After the teardown nothing was left but one more deleted pool, which Google keeps for a while. Still open: a new project, the ephemeral mode, `install --check`, the line on stdin and `--verify-only`, install's `--plan`, `--confirm` and `--events`, a create that is quit and gone on with, and the abandon's plan and confirm. The app is to run all of these but the ephemeral mode, so by §10 they are walked from a terminal before its part.)*

---

## 12. Questions for the operator

Each gives the recommended answer first.

**Q1. Is the wizard live before 7.1, through your installed `farcast`?**
*(2026-12-21, the operator: the recommended answer, with the user-first rule of §3.)*
- *Recommended:* yes, after the fixture prototype (W1). ADR 0021 decision 9 gains a dated amendment, until 7.1 bundles `farcast`, allowing exactly §5.10's pinned lines:
  - the three runs that are local or enrolment: `install --check`, `install --setup-only` with its re-show, and `install --verify-only`;
  - every act that costs money, writes to Google or erases keys, under `--plan` and `--confirm` only.

  The commit check stays, and runs before each run that makes keys or sends anything (§6). The installed copy is trusted as a terminal's is, which adds no exposure the terminal lacks (A21:286).
- *A prototype only, until 7.1:* no live install from the app until 7.1 bundles `farcast` (A21:268, :282; PLAN.md:471). M5 comes with 7.1 or after it (PLAN.md:461).
- *Live without the plans:* the app would pass `--yes`, which ADR 0021 decision 6 forbids (A21:217).

**Q2. Where does the console open, and at which address?**
*(2026-12-21, the operator: the recommended answer, with the user-first rule of §3.)*
- *Recommended:*
  - In your default browser, always, beside the wizard's window. Verification 6's check is then recorded as not needed, because two reasons hold whatever it finds: passkey and security-key accounts could not sign in, and README:7's claim would end (§4).
  - S4's one address is Cloud Shell's own, in ephemeral mode with the terminal alone, if W8's free walk shows the block runs and ends complete there. Otherwise it is Cloud Shell's plain address (S4). *(2026-12-27: the terminal walk did not settle it. The blocks ran at the plain address, and the ephemeral one was never authorized; the note is at S4.)* *(2026-12-30, W10.17: so the app has the plain address.)*
  - Ephemeral mode would keep the pasted block out of the persistent home directory and its shell history (RB:1103) [inferred, as the platform report's own inference]. Whether `show=terminal` works with no repository is unverified too, and W8 checks both. The trade-off: an ephemeral session ends when it closes, so a second paste starts in a fresh session [inferred].
- *Run the free check first* (A24:575, :633), and embed the console if Google allows it. Safe Browsing can be turned off and a non-persistent store keeps no session (§4). But README:7's claim ends, and passkey and security-key accounts are excluded.
- *The plain address only:* nothing to settle in W8, and the blocks stay in Cloud Shell's history, whose clearing stays your choice (RB:1103).

**Q3. What pictures does the guide carry?**
*(2026-12-21, the operator: the recommended answer, with the user-first rule of §3.)*
- *Recommended:* drawn landmarks in SwiftUI (the Cloud Shell button, the project picker, the account picture), and no bitmaps. They pass the gate, follow Dynamic Type and read under VoiceOver [inferred], and show no real account.
- *Screenshots,* bundled in the app and taken from a walk with identifiers removed. They need a reviewed `check.sh` change (check.sh:391-393), and they go stale when Google's console changes (A24:114).
- *Text only:* the steps quote the console's words. It is the cheapest, and the "where is it" problems stay.

**Q4. What shape does install's consent take?**
*(2026-12-21, the operator: the recommended answer, with the user-first rule of §3.)*
- *Recommended:* verification is its own step, outside the plan, as enrolment (A24:188). Then `install --plan` and `--confirm` run on a verified entry without the line again, the digest binding the block's SHA-256 and the line's keyed hash, which keeps the project's number unprinted (§5.6).
  - M5 then records the broker's enrolment exception for `--verify-only`. The exception is bounded by an enrolment window the broker itself holds, as devicekey's store bounds `OpenForEnrolment` today (farsight/cli/internal/devicekey/custody.go:444-447), and not by argv alone [inferred].
  - An instance the wizard installs before M5 keeps file keys the broker will not use (A23:197), so at M5 the app would need a device add for it, M3b.16, not built, or a helper run without a broker pipe for that instance [inferred]. No instance persists until then, so nothing is migrated (§1).
- *Verification inside `--confirm`:* one consent covers both. But the plan would be shown before Google accepted the setup, and a setup failure would come after the yes.
- *The line again at `--confirm`:* today's resume rule. The app then holds the line in memory between runs.

**Q5. How does progress reach the app?**
*(2026-12-21, the operator: the recommended answer, with the user-first rule of §3.)*
- *Recommended:* newline-delimited JSON on stderr, under a global `--events` flag, only with `-o json`. This reads decision 6's "separate stream" as stderr, separate from stdout's one document (A21:218).
- *A fourth descriptor:* it needs `posix_spawn` and pointer code, which the source gate refuses (check.sh:429-451) [inferred].
- *A progress file* under the configuration directory, which the app reads: one more file to keep private and to remove.

**Q6. Is the console route in v1?**
*(2026-12-21, the operator: the recommended answer, with the user-first rule of §3.)*
- *Recommended:* no. The block is the only route the wizard drives, and the block's own labelled lines show what it makes. The setup document's `guide.steps` are the console route's steps (cli/installsetup.go:239-244), so the wizard does not show them, and it refuses a bare number, which farcast would otherwise take on the certificate route (S5; cli/installsetup.go:405-417). The console route is offered after a walk of it.
- *A secondary tab, marked not walked,* that takes the bare number. It is about 40 console actions (A24:98), never walked against the real console (RB:1151), for the people least able to recover.

**Q7. Fallback 3, and a closed certificate route, in v1?**
*(2026-12-21, the operator: the recommended answer, with the user-first rule of §3.)*
- *Recommended:* not offered. Where the block reports a policy, the wizard names it and leads to Abandon (SA) first: its plan and confirm, and the teardown paste, which removes what the partial setup made (setupblock/blocks.go:31, :329; not walked against a partial setup, RB:1152).
  - The terminal cannot take over the app's pending entry: `--google-made-key` on a pending certificate-route install is refused (cli/install.go:294-295, :1118-1120), and so is a fresh install of a pending name (cli/install.go:203-204, :523).
  - Only after the abandon does the wizard point to the terminal's fresh `farcast install` with `--google-made-key`, where fallback 3 asks its own question (cli/install.go:1344), at a terminal only (:370-379).
- *Fallback 3 in the app:* a plan fact stating that Google made the key and that it does not expire (A24:123), and a key file dropped into the app. B92 comes with it (BL:485).

**Q8. What do quitting and a stuck create do?**
*(2026-12-21, the operator: the recommended answer, with the user-first rule of §3.)*
*(2026-12-30, the operator, for a running confirm alone: let it finish. A quit of the app sends it nothing. farcast goes on without the app, finishes, and records what it did. So what the bullets below say of a quit holds no more for the confirm of an install, an abandon or a release: the app does not ask, but says that farcast goes on, and nothing is sent. It still asks where farcast has not begun the confirm yet, and where the quit would lose the only copy of a teardown. A new setup, a verification and a plan are stopped as before, after the question, and the copy of the storage keys is asked to end and never killed. With this answer comes farcast's own lock, so that an app opened again starts no second `farcast` beside the first (§5.9). Built 2026-12-30, offline, not walked: §6.)*
- *Recommended:*
  - ⌘Q and the Quit menu item ask first while any write run is live, every `--confirm` and `--verify-only` among them. In v1 this is SwiftUI's `CommandGroup(replacing: .appTermination)`, so the source gate is unchanged (§6).
  - Closing the Install window stops nothing, because an app-level object owns the runs.
  - If you quit anyway, farcast gets SIGTERM, and the app sends SIGKILL 500 ms later (App/ProcessExecutor.swift:46-56). farcast records `error` if its save lands first; otherwise the record may stay at `provisioning` [inferred].
  - Dock Quit, a logout, a force quit and a crash get past the guard, and leave one of the same two states [inferred]. A force quit or a crash sends no SIGTERM: under `--events` the orphaned farcast ends at its next write to the closed stderr pipe, leaving `provisioning`, or finishes if it writes nothing more [inferred]. *(2026-12-24, W5: under `--events` a closed stderr no longer ends it; it finishes and records what it did.)*
  - farcast stops waiting for the create at its bound, 30 minutes (§5.6), and leaves the record at `provisioning`.
  - From any of these the wizard offers Check again, which is the record's resume by plan (W6, B82), and Release (Q9). The resume covers both states, and adopts the cluster only once it runs with the asked configuration (§5.11). There is no Cancel.
- *An application delegate adaptor as well:* Dock Quit and logout then ask too. Its attribute needs a reviewed `check.sh` change or an exact allowlist line (check.sh:429, :448), and the system can still end the app [inferred].
- *No resume in v1:* a quit or a stuck create means a release and a new paste.
- *Refuse to quit:* the system can still end the app, and the record is the same [inferred].

**Q9. Is release from the app part of this work?**
*(2026-12-21, the operator: the recommended answer, with the user-first rule of §3.)*
- *Recommended:* yes, as W7. An operator who installed from the app can then stop the billing from it, and the walk ends in the app.
- *Not in v1:* the failure screens name the terminal command, and a non-technical operator needs a terminal to stop the billing.

**Q10. What does "Add an existing instance" do?**
*(2026-12-21, the operator: the recommended answer, with the user-first rule of §3.)*
- *Recommended:* it is shown and disabled, "comes with adding a device". It becomes the `device add` path (M3b.15 and M3b.16), which moves no FatLine PKI and no keyring (M3P:919).
- *An export now:* moving the CA key and the keyring to another Mac.
  - `farcast storage key export` writes a passphrase-armored copy of the keyring alone (cli/storagekey.go:224-230).
  - ADR 0018 keeps `key export` as "the answer for a second *operator* machine", one that will hold the CA key too (docs/adr/0018-thin-device-storage.md:116).
  - The CA key would need a custody ADR first [inferred].
- *Hidden:* the first screen offers one path. That departs from your own account of a first screen offering add or install, which is not recorded in the repository.

**Q11. Where does the project come from?**
*(2026-12-22, the operator: the recommended answer.)*
- *Recommended:* the block makes a new project for each instance and links its billing (§5.13), and an existing project stays a pro's choice behind S2's disclosure, pasted.
  - It is the one option that removes "where is the project ID", where the operator got stuck (§2), and keeps every walked check: the block's SHA-256 binds the project, `CheckSetupLine` compares it, F4's join finds the number after it, and both teardowns read it from the entry or the record (§5.13).
  - One project per instance, which AGENTS.md calls the full separation (AGENTS.md:48), becomes the default rather than advice. The Workload Identity counts are expected to read 0 in a new project, so their question is expected not to come, unless a read fails right after the APIs are enabled [inferred].
  - Of Cloud Shell in ephemeral mode at its own address, Q2's answer, it needs nothing: the block sets its own project (setupblock/shell.go:206).
  - Its cost: setupblock gains a new head, and the whole setup in a fresh project is unwalked, including the default compute account, which enabling container is believed to create with Editor on the project (RB:464). The walk ran in M2's project, where six of the seven APIs were already on (RB:1068, :1074). It also needs the Project Creator role, Billing Account User, room in a project quota Google does not publish, and room in the billing account's quota of linked projects [platform report]. W8 walks it at no charge. Where it fails there, the wizard keeps the pasted project alone.
  - What it leaves: the teardowns stay as walked and leave the project holding none of FarCast's objects, but still linked to billing with its APIs enabled, which bills nothing [inferred, RB:329]. Each abandoned try leaves one, which counts against the quota [platform report]. A teardown that deletes the project is proposed for after v1.
- *The pasted project ID alone,* as S2 had it, with S1's guide to find it. Nothing walked changes, and Cloud Shell needs nothing of its own project either. The operator still finds an ID in the console and pastes it, where the block could have made one, against §3's rule.
- *The block lists your projects and asks for a number.* Cloud Shell needs no project of its own, since the list reads every project the account can see [platform report]. But the block stops naming its project, so its SHA-256, `CheckSetupLine`'s project check (setupblock/lines.go:454-472), F4's join as walked (RB:1191, :1225), the `coordinates` vectors and the Swift port all change, and the line needs a new tag with the number before the project [inferred]. An abandon before the line comes back knows no project: its teardown would ask again, and a wrong pick could end "Teardown complete." with nothing removed, since each line skips what is absent (setupblock/blocks.go:306-308) [inferred]. The list shows neither Owner rights nor billing [platform report].
- *The block reads Cloud Shell's project.* It has the listing's changes and its abandon hazard. And at Cloud Shell's own address, Q2's answer, Google documents no project at all [platform report], so the operator would type a `gcloud` command to set one.

**Q12. May the app propose the `farcast` it finds?**
*(2026-12-22, the operator: the recommended answer.)*
- *Recommended:* yes, until 7.1, as §6's finder: a fixed set of places, stat calls only, every candidate held to Settings' rules, none picked for the operator, and nothing run before their pick and Check.
  - ADR 0021 decision 9 gains a dated note (W9). Its reason still holds: a guessed path is a planting surface (A21:223). So the app never fills the path and never runs a candidate by itself.
  - Check runs only the copy the operator picked, and the commit check catches skew, not a replaced binary (A21:286).
  - The test that the blank form suggests no `farcast` still holds, since a pick fills the field (§6).
- *Choose… as today, and a dropped file (proposed), with no finder:* no rule changes. The operator finds the file in a file dialog, which hides dotfiles (App/SettingsView.swift:64).
- *The finder, with a lone candidate selected:* one click fewer. Check would then run whatever sits in a listed place one press after the operator first sees its path [inferred].

**Q13. Does the map show a different cost for each region, in this work?**
*(2026-12-22, the operator: the recommended answer.)*
- *Recommended:* no. farcast has one set of prices, us-central1's as of 2026-06 (technocore/pricing/pricing.go:28-35), and every figure, the kernel's enforcement included, is modelled on it (cli/pricedregion.go:10-22; technocore/cmd/technocore/main.go:169).
  - The map shows that one floor for every region, labelled with its region and date.
  - For any other region farcast's caveat comes before the yes: on S2, in `--check`, in the plan from its cost fact's region and its bound region, at the terminal's cost question and in install's JSON result (§5.12).
  - S2 says that TechnoCore acts on the model until a bill is confirmed, so the bill can pass the limit by the price difference first (§5.12).
  - Two effects come with it [inferred]. In a dearer region the lowest cost choice can sit below that region's real floor with no `below_floor` warning, since the floor is us-central1's (cli/floor.go:93-105, :132-133). And since S2 selects the region from the time zone, a region priced elsewhere is the common case outside the United States. That is why the caveat comes on S2, before any key is made, and says the choices are us-central1's too.
  - Prices per region would change the cost pillar itself, so they get a design of their own after the wizard.
- *Prices per region now.* Each catalogue entry would carry its region's Autopilot and load-balancer prices, copied by hand from Google's public pricing pages at each release, since Google's price API needs a key [platform report]. They would reach the floor (cli/floor.go:64-105), the plans' cost facts (cli/connect.go:937-969), `costs`, and the kernel, through a new `kernel deploy` argument, since it passes only the limit today (technocore/deploy/deploy.go:424). Google's own example puts Singapore 23.4% above Iowa [platform report].
- *Offer only us-central1 until then.* Every figure would be the instance's own. But one region would serve the whole world, against the map §3's rule asks for and against keeping data near its owner [inferred].

---

## 13. What changes in the records, now the questions are answered

Each answer becomes a dated note here and in the record it bears on. Accepted text is never rewritten, and summaries are rewritten in place. Records come last, after `./check.sh` passes, in a commit made only when the operator asks.

- **This design:** done 2026-12-22. Each answer is a dated note under its question, and §11's conditional steps, W2b, W6 and W7, are kept.
- **For the one yes** (§5.14): done 2026-12-25, with W5b: a dated note on ADR 0005's gate before the load balancer's cost; on ADR 0021 decision 6, that the app confirms one plan for the install; on ADR 0023 decision 8, that `reader grant` and the bucket's grant are facts of that plan; on ADR 0024's phasing of the GUI install; and farsight/cli/README.md's order of commands.
- **ADR 0021:**
  - decision 9's dated amendment, and Verification 5 (Q1);
  - decision 9's note for the finder, and a note on decision 6's planting surface (A21:223, :283), with the comments in `CLISettings.swift` and `SettingsView.swift` reworded in W11 (Q12);
  - decision 6's note on progress, when W5 lands (Q5);
  - a note that decision 5's "nothing is handed to the system browser" (A21:197) stays for tiles, and that the wizard's address opener sits outside it (Q2).
- **ADR 0024:**
  - Choices 10, the Phasing row "GUI install", and Verification 6 (Q2);
  - Choices 7 and decision 1's surfaces (Q2, Q3, Q6);
  - decision 2's fallback 3 in the app (Q7);
  - the key-custody bullet at A24:188, and Choices 24, for the broker's enrolment exception (Q4);
  - Choices 17, a note that a block the operator pastes makes the project, not the app, so the app's OAuth client stays not planned (A24:556), and decision 1's block, which gains its new head (Q11).
- **ADR 0023:** the M5 row, for the broker's exception for `--verify-only`, bounded by an enrolment window the broker holds, and for what an instance the wizard made before M5 needs then, a device add or a helper with no broker pipe [inferred] (Q4).
- **PLAN.md:** 7.4 rewritten in place (Q2, Q3, Q11), the region map among it; step 3's note for install and release (W4, W7).
- **AGENTS.md:** the FarSight client paragraph, once W11 is built; and "What no app can remove", whose once-per-instance setup then also makes the project (Q11).
- **farsight/client/apple/README.md:** the State's command list, and the "no network connection" line, which gains the browser exception (Q1, Q2) and keeps the map inside its claim, since the map fetches nothing (§6).
- **farsight/cli/README.md:** install's modes, `--check` and its offer, the region catalogue and its warnings, the caveat's new places, `--new-project` (Q11), `--coordinates -`, `--verify-only`, the plans, `--events` and the kinds.
- **planck/README.md:** the region catalogue, how a provider registers it and how a release updates it (§5.12).
- **ADR 0003 and ADR 0009:** nothing, by Q13's answer. Prices per region would amend both, since ADR 0003 §1 holds the rate card and ADR 0009 the metering (technocore/pricing/pricing.go:9, :24).
- **docs/backlog.md:** B152 and B103 deleted with their fixes; *(2026-12-30: B152's is W10.5)* B82 and B89 with W6 (Q8); B151 amended with W3, which builds its prompt refusal, while its least-width line in the guide and its wait for a whole line after a first piece stay open.
- **Runbooks:** one for W8 and one for W13, each written before its walk. W8's asks the operator's yes before it makes a project (Q11).

The code outside the app and the CLI that the steps change, each a reviewed change:
- **check.sh:** step 7a's vector list (check.sh:417) gains `install` (W2), `events` (W5) and `plan` (W10). *(2026-12-30: and `storage`, W10.1, and `replay`, W10.22, §5.1.)* The quit guard changes nothing there, by Q8's answer. The adaptor would add an attribute to the list (check.sh:429) or an exact line to the reviewed allowlist. The region map changes nothing there: its land mask and W1's fixture catalogue are Swift source (§6).
